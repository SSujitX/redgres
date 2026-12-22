#!/usr/bin/env bash
# Daily backup units (OPS-004 Partial). Full-stack hosts only: PostgreSQL and the
# redgres-redis container must run here. Never touches existing backup sets.
# Needs common.sh, mutate.sh and app_install.sh to be sourced first.
set -euo pipefail

redgres_backup_env_defaults() {
  printf '%s\n' 'REDGRES_BACKUP_CATALOG=/var/lib/redgres/backups'
}

redgres_backup_host_supported() {
  [[ -f "${REDGRES_REDIS_COMPOSE_FILE:-/etc/redgres/redis-compose.yml}" ]] || return 1
  [[ -d "${REDGRES_POSTGRES_BIN_ROOT:-/usr/lib/postgresql}" ]]
}

# The restore test runs code stored in the databases as this account, so it owns
# nothing, belongs to no other group and cannot log in.
redgres_ensure_restore_account() {
  local account='redgres-restore' uid
  if ! /usr/bin/getent passwd "${account}" >/dev/null; then
    /usr/sbin/useradd --system --user-group --no-create-home --home-dir /nonexistent \
      --shell /usr/sbin/nologin "${account}" || return 1
  fi
  uid="$(/usr/bin/id -u "${account}")" || return 1
  if [[ "${uid}" -eq 0 || "$(/usr/bin/id -Gn "${account}")" != "${account}" ]]; then
    redgres_log "backup units: OS user ${account} must be unprivileged and in no other group"
    return 1
  fi
}

# Backups and certificate renewal act on the cluster named in tls-targets, which
# installs older than 1.1.6 never wrote. Those only ever created <major>/main, so
# with one such cluster the answer is certain. The settings file also names the
# major, but the application user can edit it.
redgres_ensure_cluster_record() {
  local etc="${REDGRES_ETC_DIR:-/etc/redgres}" root="${REDGRES_POSTGRES_CONFIG_ROOT:-/etc/postgresql}" dir pgbouncer=''
  local -a found=()
  [[ ! -e "${etc}/tls-targets" && ! -L "${etc}/tls-targets" ]] || return 0
  [[ -f "${etc}/postgres.pass" && -f "${etc}/redis-compose.yml" ]] || return 0
  for dir in "${root}"/*/main; do
    [[ ! -f "${dir}/postgresql.conf" ]] || found+=("${dir}")
  done
  if [[ "${#found[@]}" -ne 1 ]]; then
    redgres_log "backup units: ${#found[@]} PostgreSQL clusters named main, so the one of this install is unknown and backups will fail. As root, write postgres_cluster=<major>/main to ${etc}/tls-targets (mode 600)"
    return 0
  fi
  ! grep -qs '^auth_user = redgres_admin$' "${REDGRES_PGBOUNCER_INI:-/etc/pgbouncer/pgbouncer.ini}" || pgbouncer=fresh
  dir="${found[0]%/main}"
  redgres_write_tls_targets "${dir##*/}" "${pgbouncer}"
}

# Returns 0 when a line was added, like the other env helpers.
redgres_ensure_backup_env() {
  local env_file="${1:-/etc/redgres/redgres.env}"
  redgres_backup_host_supported || return 1
  [[ -f "${env_file}" ]] || return 1
  redgres_backup_env_defaults | redgres_env_ensure_lines "${env_file}"
}

# Idempotent. The backup command creates the catalog directory on its first run.
# A timer that is installed but disabled was turned off by the owner: it stays off.
redgres_install_backup_units() {
  local src dest_sys off=0
  if ! redgres_backup_host_supported; then
    redgres_log 'backup units: skipped (PostgreSQL and redgres-redis are not on this host)'
    return 0
  fi
  redgres_ensure_restore_account || return 1
  redgres_ensure_cluster_record || return 1
  src="$(redgres_domain_unit_src)"
  dest_sys="$(redgres_systemd_unit_dir)"
  if [[ -f "${dest_sys}/redgres-backup.timer" ]] && ! systemctl is-enabled --quiet redgres-backup.timer 2>/dev/null; then
    off=1
  fi
  redgres_install_file "${src}/redgres-backup.service" "${dest_sys}/redgres-backup.service" 0644 || return 1
  redgres_install_file "${src}/redgres-backup.timer" "${dest_sys}/redgres-backup.timer" 0644 || return 1
  command -v systemctl >/dev/null 2>&1 || return 0
  systemctl daemon-reload || return 1
  if [[ "${off}" -eq 1 ]]; then
    redgres_log 'daily backup: left OFF, because redgres-backup.timer was disabled on this host. Turn it on: systemctl enable --now redgres-backup.timer'
    return 0
  fi
  if ! systemctl enable --now redgres-backup.timer >/dev/null 2>&1; then
    /usr/bin/rm -f "${dest_sys}/redgres-backup.timer"
    return 1
  fi
  redgres_log 'daily backup: on (redgres-backup.timer)'
}

# Called with the running binary after every update and rollback. A version
# without `backup run` would only fail every night, so its units are removed
# until an update brings the command.
redgres_sync_backup_units() {
  local binary="$1" usage dest_sys
  usage="$("${binary}" help 2>&1 || true)"
  if [[ "${usage}" == *'backup run'* ]]; then
    redgres_install_backup_units
    return
  fi
  redgres_log 'daily backup: OFF, because this version cannot make backups. Updating turns it on'
  dest_sys="$(redgres_systemd_unit_dir)"
  [[ -f "${dest_sys}/redgres-backup.timer" ]] || return 0
  if command -v systemctl >/dev/null 2>&1; then
    systemctl disable --now redgres-backup.timer >/dev/null 2>&1 || true
  fi
  /usr/bin/rm -f "${dest_sys}/redgres-backup.timer" "${dest_sys}/redgres-backup.service"
  systemctl daemon-reload >/dev/null 2>&1 || true
}
