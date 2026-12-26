#!/usr/bin/env bash
# The units behind backups and restores (OPS-004 Partial, ADR-025). Full-stack hosts
# only: PostgreSQL and the redgres-redis container must run here. Never touches
# existing backups, nor what the jobs wrote down in /var/lib/redgres-backup.
# Needs common.sh, platform.sh, mutate.sh and app_install.sh to be sourced first, and
# helper_units.sh before a function is called.
set -euo pipefail

redgres_backup_env_defaults() {
  printf '%s\n' 'REDGRES_BACKUP_CATALOG=/var/lib/redgres/backups'
}

redgres_backup_host_supported() {
  [[ -f "${REDGRES_REDIS_COMPOSE_FILE:-/etc/redgres/redis-compose.yml}" ]] || return 1
  redgres_postgres_programs_present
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

# ARGS: USAGE. The timer asks the binary every half hour whether the owner wants a backup
# now (ADR-027). A version that does not know the question makes one every night. The file
# comes in one piece, and after the unit that it starts: a power cut leaves a timer that
# works.
redgres_write_backup_timer() {
  local usage="$1" src dest_sys new
  src="$(redgres_domain_unit_src)"
  dest_sys="$(redgres_systemd_unit_dir)"
  new="${dest_sys}/.redgres-backup.timer.new"
  if [[ "${usage}" == *'backup due'* ]]; then
    redgres_install_unit "${src}/redgres-backup-due.service" "${dest_sys}/redgres-backup-due.service" || return 1
  fi
  redgres_install_file "${src}/redgres-backup.timer" "${new}" 0644 || return 1
  if [[ "${usage}" != *'backup due'* ]]; then
    /usr/bin/sed -i -e 's/^Description=.*/Description=Daily Redgres backup/' -e '/^#/d' \
      -e 's/^OnCalendar=.*/OnCalendar=*-*-* 02:30:00\nRandomizedDelaySec=30min\nPersistent=true/' \
      -e 's/^Unit=.*/Unit=redgres-backup.service/' "${new}" || return 1
  fi
  /usr/bin/mv -fT -- "${new}" "${dest_sys}/redgres-backup.timer"
}

# ARGS: BINARY. When the version before comes back after a failed update or rollback.
redgres_fit_backup_timer() {
  local usage
  [[ -f "$(redgres_systemd_unit_dir)/redgres-backup.timer" ]] || return 0
  usage="$("$1" help 2>&1 || true)"
  [[ "${usage}" != *'backup run'* ]] || redgres_write_backup_timer "${usage}"
}

# ARGS: BINARY. Before `current` leads to it. The nightly timer works with every version,
# and the other one only with a version that can look. Cut off in between, the server would
# have no backups.
redgres_fit_older_backup_timer() {
  [[ "$("$1" help 2>&1 || true)" == *'backup due'* ]] || redgres_fit_backup_timer "$1"
}

# ARGS: USAGE OFF. A version that cannot read the choice of the owner goes by its own rules.
redgres_say_backup_choice() {
  local file="${REDGRES_VAR_DIR:-/var/lib/redgres}/backup-schedule.json" chosen keep
  [[ "$1" != *'backup due'* && -f "${file}" ]] || return 0
  [[ "$2" -eq 1 ]] ||
    redgres_log 'automatic backups: this version makes one every night at 02:30, whatever was chosen in the console. Updating brings the choice back'
  # Those without restores count backups instead of days: see redgres_sync_restore_units.
  [[ "$1" == *'backup restore-job'* ]] || return 0
  chosen="$(redgres_read_file "${file}" | LC_ALL=C grep -aoE '"keep_days":[0-9]{1,3}' | /usr/bin/tail -n1 || true)"
  chosen="${chosen##*:}"
  keep="$(redgres_env_value REDGRES_BACKUP_KEEP)"
  [[ "${keep}" =~ ^[0-9]{1,3}$ ]] || keep=7
  [[ -n "${chosen}" && "$((10#${chosen}))" -gt "$((10#${keep}))" ]] || return 0
  redgres_log "old backups: this version keeps ${keep} days with a backup, and not the ${chosen} that were chosen in the console. Its next backup deletes the older ones. To keep them, write REDGRES_BACKUP_KEEP=${chosen} into /etc/redgres/redgres.env before that"
}

# systemd remembers a failure also when the file is gone. The unit fails when the timer
# fires while an older version is being put in place.
redgres_drop_backup_question() {
  local unit
  unit="$(redgres_systemd_unit_dir)/redgres-backup-due.service"
  [[ -f "${unit}" ]] || return 0
  /usr/bin/rm -f "${unit}"
  ! command -v systemctl >/dev/null 2>&1 || systemctl reset-failed redgres-backup-due.service >/dev/null 2>&1 || true
}

# ARGS: USAGE. Idempotent. The backup command creates the catalog directory on its first
# run. A timer that is installed but disabled was turned off by the owner: it stays off.
redgres_install_backup_units() {
  local usage="$1" src dest_sys off=0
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
  redgres_write_backup_timer "${usage}" || return 1
  [[ "${usage}" == *'backup due'* ]] || redgres_drop_backup_question
  redgres_say_backup_choice "${usage}" "${off}"
  command -v systemctl >/dev/null 2>&1 || return 0
  systemctl daemon-reload || return 1
  if [[ "${off}" -eq 1 ]]; then
    redgres_log 'automatic backups: left OFF, because redgres-backup.timer was disabled on this host. Turn it on: systemctl enable --now redgres-backup.timer'
    return 0
  fi
  if ! redgres_start_trigger redgres-backup.timer; then
    /usr/bin/rm -f "${dest_sys}/redgres-backup.timer"
    return 1
  fi
  redgres_log 'automatic backups: on (redgres-backup.timer)'
}

# Called with the running binary after every update and rollback. A version
# without `backup run` would only fail every night, so its units are removed
# until an update brings the command.
redgres_sync_backup_units() {
  local binary="$1" usage dest_sys
  usage="$("${binary}" help 2>&1 || true)"
  # First, because what is left of its path units would start a version that does not
  # take their requests again and again.
  redgres_sync_restore_units "${usage}" ||
    redgres_log 'backups and restores that the console asks for: NOT set up. Run upgrade.sh with --repair to try again'
  if [[ "${usage}" == *'backup run'* ]]; then
    redgres_install_backup_units "${usage}"
    return
  fi
  redgres_log 'automatic backups: OFF, because this version cannot make backups. Updating turns them on'
  dest_sys="$(redgres_systemd_unit_dir)"
  [[ -f "${dest_sys}/redgres-backup.timer" ]] || return 0
  if command -v systemctl >/dev/null 2>&1; then
    systemctl disable --now redgres-backup.timer >/dev/null 2>&1 || true
  fi
  /usr/bin/rm -f "${dest_sys}/redgres-backup.timer" "${dest_sys}/redgres-backup.service"
  redgres_drop_backup_question
  systemctl daemon-reload >/dev/null 2>&1 || true
}

# ARGS: USAGE. The path units start a backup or a restore when the console asks for
# one, and the restore job starts with the server to finish what was cut off. Each one
# stays off when the owner disabled it.
redgres_sync_restore_units() {
  local usage="$1" src dest_sys unit new=1 failed=0 off=''
  src="$(redgres_domain_unit_src)"
  dest_sys="$(redgres_systemd_unit_dir)"
  if [[ "${usage}" != *'backup restore-job'* ]]; then
    [[ -f "${dest_sys}/redgres-restore.service" || -f "${dest_sys}/redgres-restore.path" || -f "${dest_sys}/redgres-backup.path" ]] || return 0
    if command -v systemctl >/dev/null 2>&1; then
      systemctl disable --now redgres-backup.path redgres-restore.path >/dev/null 2>&1 || true
      # redgres_finish_restore came first, so at most it waits for this run to end.
      systemctl disable --now redgres-restore.service >/dev/null 2>&1 || true
    fi
    /usr/bin/rm -f "${dest_sys:?}"/redgres-{backup.path,restore.path,restore.service}
    systemctl daemon-reload >/dev/null 2>&1 || true
    # systemd remembers a failure also when the file is gone. The job fails when a rollback
    # was cut off and the server then started the older version with this unit.
    systemctl reset-failed redgres-backup.path redgres-restore.path redgres-restore.service >/dev/null 2>&1 || true
    redgres_log 'restores and "Back up now" in the console: OFF, because this version does not have them. Updating brings them back. What restores left beside is still there'
    redgres_log 'daily backups: this version keeps only the newest ones by number, also when several are of one day, and none of deleted databases. Copy what you need off this server before the next night, or raise REDGRES_BACKUP_KEEP in /etc/redgres/redgres.env'
    return 0
  fi
  redgres_backup_host_supported || return 0
  redgres_ensure_restore_account || return 1
  [[ ! -f "${dest_sys}/redgres-restore.service" ]] || new=0
  for unit in redgres-restore.service redgres-backup.path redgres-restore.path; do
    if [[ -f "${dest_sys}/${unit}" ]] && ! systemctl is-enabled --quiet "${unit}" 2>/dev/null; then
      off+=" ${unit}"
    fi
  done
  # redgres-backup.service too, which has to know that it can be started any time.
  for unit in redgres-backup.service redgres-restore.service redgres-backup.path redgres-restore.path; do
    redgres_install_file "${src}/${unit}" "${dest_sys}/${unit}" 0644 || return 1
  done
  command -v systemctl >/dev/null 2>&1 || return 0
  systemctl daemon-reload || return 1
  for unit in redgres-restore.service redgres-backup.path redgres-restore.path; do
    if [[ " ${off} " == *" ${unit} "* ]]; then
      redgres_log "backups and restores in the console: ${unit} left OFF, because it was disabled on this host. Turn it on: systemctl enable --now ${unit}"
      continue
    fi
    if [[ "${unit}" == *.service ]]; then
      systemctl enable "${unit}" >/dev/null 2>&1 && continue
    else
      redgres_start_trigger "${unit}" && continue
    fi
    # Without this file the next run tries again instead of taking it for an owner's
    # choice.
    /usr/bin/rm -f "${dest_sys:?}/${unit}"
    failed=1
  done
  [[ "${failed}" -eq 0 ]] || return 1
  if [[ "${off}" != *redgres-restore.service* ]]; then
    # Finishes what an update found cut off, and otherwise ends at once.
    systemctl start --no-block redgres-restore.service >/dev/null 2>&1 || true
  fi
  [[ "${new}" -eq 0 ]] || redgres_log 'restores and "Back up now" in the console: on (redgres-restore.path and redgres-backup.path)'
}
