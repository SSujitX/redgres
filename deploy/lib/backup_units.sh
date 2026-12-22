#!/usr/bin/env bash
# Daily backup units (OPS-004 Partial). Full-stack hosts only: PostgreSQL and the
# redgres-redis container must run here. Never touches existing backup sets.
# Needs common.sh and app_install.sh to be sourced first.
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

# Idempotent. The backup command creates the catalog directory on its first run.
redgres_install_backup_units() {
  local env_file="${1:-/etc/redgres/redgres.env}" src dest_sys
  if ! redgres_backup_host_supported; then
    redgres_log 'backup units: skipped (PostgreSQL and redgres-redis are not on this host)'
    return 0
  fi
  redgres_ensure_restore_account || return 1
  src="$(redgres_domain_unit_src)"
  dest_sys="$(redgres_systemd_unit_dir)"
  redgres_install_file "${src}/redgres-backup.service" "${dest_sys}/redgres-backup.service" 0644 || return 1
  redgres_install_file "${src}/redgres-backup.timer" "${dest_sys}/redgres-backup.timer" 0644 || return 1
  if [[ -f "${env_file}" ]]; then
    redgres_backup_env_defaults | redgres_env_ensure_lines "${env_file}" || true
  fi
  if command -v systemctl >/dev/null 2>&1; then
    systemctl daemon-reload || return 1
    systemctl enable --now redgres-backup.timer >/dev/null 2>&1 || return 1
  fi
  redgres_log 'backup units: daily backup enabled (redgres-backup.timer)'
}

# Leaves the backup sets and the REDGRES_BACKUP_ settings in place.
redgres_remove_backup_units() {
  local dest_sys
  dest_sys="$(redgres_systemd_unit_dir)"
  if command -v systemctl >/dev/null 2>&1; then
    systemctl disable --now redgres-backup.timer >/dev/null 2>&1 || true
    systemctl stop redgres-backup.service >/dev/null 2>&1 || true
  fi
  /usr/bin/rm -f "${dest_sys}/redgres-backup.service" "${dest_sys}/redgres-backup.timer"
  if /usr/bin/getent passwd redgres-restore >/dev/null; then
    /usr/sbin/userdel redgres-restore >/dev/null 2>&1 || redgres_log 'backup units: OS user redgres-restore was not removed'
  fi
  if command -v systemctl >/dev/null 2>&1; then
    systemctl daemon-reload || true
  fi
}
