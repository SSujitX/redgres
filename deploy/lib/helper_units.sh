#!/usr/bin/env bash
# The two root helpers behind Terminal and Logs in the console (ADR-016), and the one that
# sends the backups away (ADR-030). systemd listens on their sockets and starts them on
# demand, so nothing runs while nobody uses them. The terminal stays off until
# `redgres terminal on` turns it on.
# Also the root jobs that keep the logs of this server within their limit, look after
# its updates and open its databases to other computers, and the limit for the journal
# that only redgres.service writes to (ADR-018).
# Needs common.sh and app_install.sh to be sourced first, and backup_units.sh before a
# function is called.
set -euo pipefail

# The policy of SELinux lets nobody mount over the files with the passwords of the
# accounts, also not systemd to hide them, and a unit that asks for it does not start.
# So that one line stays out where SELinux is, on or off. ARGS: SOURCE DESTINATION
redgres_install_unit() {
  redgres_install_file "$1" "$2" 0644 || return 1
  [[ ! -x "${REDGRES_SELINUX_ENABLED:-/usr/sbin/selinuxenabled}" ]] ||
    /usr/bin/sed -i '/^InaccessiblePaths=-\/etc\/shadow -\/etc\/gshadow$/d' "$2"
}

# Called with the running binary after every install, update and rollback. Never
# stops a helper that this very run hangs on: it may be typed in the web terminal.
redgres_sync_helper_units() {
  local binary="$1" usage failed=0
  usage="$("${binary}" help 2>&1 || true)"
  redgres_sync_access_units "${usage}" || failed=1
  redgres_sync_helper "${usage}" 'terminal on' redgres-terminal.socket redgres-terminal.service || failed=1
  redgres_sync_helper "${usage}" 'logs serve' redgres-logs.socket 'redgres-logs@.service' || failed=1
  # Said here, because the callers only speak of Terminal and Logs.
  redgres_sync_log_tidy_units "${usage}" ||
    redgres_log 'limit for the server logs: NOT set up, so they can still grow. Run upgrade.sh with --repair to try again'
  redgres_sync_care_units "${usage}" ||
    redgres_log 'updates and restarts in the console: NOT set up. Run upgrade.sh with --repair to try again'
  redgres_sync_own_journal "${usage}" ||
    redgres_log 'limit for the journal of Redgres: NOT set up, so it can still grow. Run upgrade.sh with --repair to try again'
  redgres_sync_copies_units "${usage}" ||
    redgres_log 'copies of the backups away from this server: NOT set up. Run upgrade.sh with --repair to try again'
  return "${failed}"
}

# ARGS: USAGE. The helper that sends the backups away (ADR-030). A server that makes none
# has nothing to send. What the owner chose stays in /etc/redgres/copies also when the
# units go, so an update after a rollback sends copies again.
redgres_sync_copies_units() {
  local usage="$1"
  redgres_backup_host_supported || usage=''
  redgres_sync_helper "${usage}" 'backup copies' redgres-copies.socket redgres-copies.service
}

# ARGS: USAGE. The unit of the running version is in place already, so journald is
# only told the limit, or that nobody writes to that journal any more. Its lines
# stay for the next update.
redgres_sync_own_journal() {
  local usage="$1" src conf
  src="$(redgres_domain_unit_src)/journald@redgres.conf"
  conf="${REDGRES_JOURNALD_CONF_DIR:-/etc/systemd}/journald@redgres.conf"
  if [[ "${usage}" != *'logs tidy'* ]]; then
    [[ -f "${conf}" ]] || return 0
    /usr/bin/rm -f "${conf}"
    systemctl stop systemd-journald@redgres.socket systemd-journald-varlink@redgres.socket systemd-journald@redgres.service >/dev/null 2>&1 || true
    redgres_log 'log of Redgres: in the journal of the system again. What the version before wrote: journalctl --namespace=redgres'
    return 0
  fi
  [[ -f "${src}" ]] || return 1
  if ! /usr/bin/cmp -s "${src}" "${conf}"; then
    redgres_install_file "${src}" "${conf}" 0644 || return 1
    # It keeps the connections of its writers over a restart.
    systemctl try-restart systemd-journald@redgres.service >/dev/null 2>&1 || true
  fi
}

# ARGS: USAGE. The timer runs the job every hour, the path unit when the owner
# chooses another limit. Each one stays off when the owner disabled it.
redgres_sync_log_tidy_units() {
  local usage="$1" src dest_sys unit new=1 failed=0 off=''
  src="$(redgres_domain_unit_src)"
  dest_sys="$(redgres_systemd_unit_dir)"
  if [[ "${usage}" != *'logs tidy'* ]]; then
    [[ -f "${dest_sys}/redgres-logs-tidy.service" ]] || return 0
    if command -v systemctl >/dev/null 2>&1; then
      systemctl disable --now redgres-logs-tidy.timer >/dev/null 2>&1 || true
      systemctl disable --now redgres-logs-tidy.path >/dev/null 2>&1 || true
    fi
    /usr/bin/rm -f "${dest_sys:?}"/redgres-logs-tidy.{timer,path,service}
    systemctl daemon-reload >/dev/null 2>&1 || true
    redgres_log 'limit for the server logs: OFF, because this version does not have it. Updating brings it back'
    return 0
  fi
  [[ ! -f "${dest_sys}/redgres-logs-tidy.timer" ]] || new=0
  for unit in redgres-logs-tidy.timer redgres-logs-tidy.path; do
    if [[ -f "${dest_sys}/${unit}" ]] && ! systemctl is-enabled --quiet "${unit}" 2>/dev/null; then
      off+=" ${unit}"
    fi
  done
  for unit in redgres-logs-tidy.service redgres-logs-tidy.timer redgres-logs-tidy.path; do
    redgres_install_unit "${src}/${unit}" "${dest_sys}/${unit}" || return 1
  done
  command -v systemctl >/dev/null 2>&1 || return 0
  systemctl daemon-reload || return 1
  for unit in redgres-logs-tidy.timer redgres-logs-tidy.path; do
    if [[ " ${off} " == *" ${unit} "* ]]; then
      redgres_log "limit for the server logs: ${unit} left OFF, because it was disabled on this host. Turn it on: systemctl enable --now ${unit}"
    elif ! redgres_start_trigger "${unit}"; then
      # Without this file the next run tries again instead of taking it for an
      # owner's choice.
      /usr/bin/rm -f "${dest_sys:?}/${unit}"
      failed=1
    fi
  done
  [[ "${failed}" -eq 0 ]] || return 1
  # In the background: the first run on an old server can have much to do. When it
  # does not start, the timer does it.
  if [[ "${off}" != *.timer* ]]; then
    systemctl start --no-block redgres-logs-tidy.service >/dev/null 2>&1 || true
    [[ "${new}" -eq 0 ]] || redgres_log 'limit for the server logs: on (redgres-logs-tidy.timer). Older entries go when the logs need more space than the console allows under Settings'
  fi
}

# ARGS: USAGE. The job behind updates, clean-up and restarts in the console
# (ADR-020). The path unit runs it when the console asks, the timer once a day, and
# the service itself starts with the server to say how a restart went. It is never
# stopped here: this very run can be the update that it does.
redgres_sync_care_units() {
  local usage="$1" src dest_sys unit new=1 failed=0 off=''
  src="$(redgres_domain_unit_src)"
  dest_sys="$(redgres_systemd_unit_dir)"
  if [[ "${usage}" != *'care run'* ]]; then
    [[ -f "${dest_sys}/redgres-care.service" ]] || return 0
    if command -v systemctl >/dev/null 2>&1; then
      systemctl disable --now redgres-care.timer >/dev/null 2>&1 || true
      systemctl disable --now redgres-care.path >/dev/null 2>&1 || true
      systemctl disable redgres-care.service >/dev/null 2>&1 || true
    fi
    /usr/bin/rm -f "${dest_sys:?}"/redgres-care.{timer,path,service}
    # Only what the job itself wrote: what it found, and what it did last.
    /usr/bin/rm -rf -- "${REDGRES_CARE_DIR:-/var/lib/redgres-care}"
    systemctl daemon-reload >/dev/null 2>&1 || true
    redgres_log 'updates and restarts in the console: OFF, because this version does not have them. Updating brings them back'
    return 0
  fi
  [[ ! -f "${dest_sys}/redgres-care.path" ]] || new=0
  for unit in redgres-care.service redgres-care.timer redgres-care.path; do
    if [[ -f "${dest_sys}/${unit}" ]] && ! systemctl is-enabled --quiet "${unit}" 2>/dev/null; then
      off+=" ${unit}"
    fi
  done
  for unit in redgres-care.service redgres-care.timer redgres-care.path; do
    redgres_install_unit "${src}/${unit}" "${dest_sys}/${unit}" || return 1
  done
  command -v systemctl >/dev/null 2>&1 || return 0
  systemctl daemon-reload || return 1
  for unit in redgres-care.service redgres-care.timer redgres-care.path; do
    if [[ " ${off} " == *" ${unit} "* ]]; then
      redgres_log "updates and restarts in the console: ${unit} left OFF, because it was disabled on this host. Turn it on: systemctl enable --now ${unit}"
    elif [[ "${unit}" == *.service ]]; then
      systemctl enable "${unit}" >/dev/null 2>&1 || failed=1
    elif ! redgres_start_trigger "${unit}"; then
      failed=1
    fi
    if [[ "${failed}" -ne 0 ]]; then
      # Without this file the next run tries again instead of taking it for an
      # owner's choice.
      /usr/bin/rm -f "${dest_sys:?}/${unit}"
      return 1
    fi
  done
  # In the background, because it asks the package servers. When it does not start,
  # the timer does it.
  if [[ -z "${off}" ]]; then
    systemctl start --no-block redgres-care.service >/dev/null 2>&1 || true
    [[ "${new}" -eq 0 ]] || redgres_log 'updates and restarts in the console: on (redgres-care.path and redgres-care.timer). Nothing is installed or restarted unless you ask for it'
  fi
}

# ARGS: USAGE COMMAND SOCKET SERVICE. A version without the command cannot answer
# on the socket, so its units go until an update brings the command.
redgres_sync_helper() {
  local usage="$1" command="$2" socket="$3" service="$4" src dest_sys off=0
  src="$(redgres_domain_unit_src)"
  dest_sys="$(redgres_systemd_unit_dir)"
  if [[ "${usage}" != *"${command}"* ]]; then
    [[ -f "${dest_sys}/${socket}" ]] || return 0
    if command -v systemctl >/dev/null 2>&1; then
      systemctl disable --now "${socket}" >/dev/null 2>&1 || true
    fi
    /usr/bin/rm -f "${dest_sys:?}/${socket}" "${dest_sys:?}/${service}"
    systemctl daemon-reload >/dev/null 2>&1 || true
    redgres_log "${socket%.socket}: removed, because this version does not have it. Updating brings it back"
    return 0
  fi
  # A socket that is installed but disabled was turned off by the owner.
  if [[ -f "${dest_sys}/${socket}" ]] && ! systemctl is-enabled --quiet "${socket}" 2>/dev/null; then
    off=1
  fi
  redgres_install_unit "${src}/${service}" "${dest_sys}/${service}" || return 1
  redgres_install_unit "${src}/${socket}" "${dest_sys}/${socket}" || return 1
  command -v systemctl >/dev/null 2>&1 || return 0
  systemctl daemon-reload || return 1
  if [[ "${off}" -eq 1 ]]; then
    redgres_log "${socket%.socket}: left OFF, because ${socket} was disabled on this host. Turn it on: systemctl enable --now ${socket}"
    return 0
  fi
  if redgres_enable_start "${socket}"; then
    return 0
  fi
  # After a rollback the helper of before can still run, and systemd does not
  # listen on a socket whose service runs without it.
  if systemctl is-active --quiet "${service}" 2>/dev/null; then
    if redgres_inside_service "${service}"; then
      redgres_log "${socket%.socket}: this shell belongs to it, so it could not be renewed. Close the shell, then run over SSH: systemctl stop ${service}; systemctl start ${socket}"
      return 0
    fi
    if [[ "${service}" == redgres-copies.service ]]; then
      redgres_log "${socket%.socket}: renewed. A copy that was under way begins again"
    else
      redgres_log "${socket%.socket}: renewed. A shell that was still open in it is closed"
    fi
    systemctl stop "${service}" >/dev/null 2>&1 || true
  fi
  if ! redgres_start_trigger "${socket}"; then
    # Without this file the next run tries again instead of taking it for an
    # owner's choice.
    /usr/bin/rm -f "${dest_sys:?}/${socket}"
    return 1
  fi
}

redgres_inside_service() {
  grep -qsF "/$1" "${REDGRES_SELF_CGROUP:-/proc/self/cgroup}"
}

redgres_terminal_password_set() {
  [[ -e "${REDGRES_TERMINAL_DIR:-/var/lib/redgres-terminal}/password.json" ]]
}

# ARGS: USAGE. The root job behind "access from other computers" (ADR-019). It
# runs once here, because the console waits for a first result before it offers
# that. Without a new request the job opens nothing and closes nothing.
redgres_sync_access_units() {
  local usage="$1" src dest_sys unit off='' failed=0
  src="$(redgres_domain_unit_src)"
  dest_sys="$(redgres_systemd_unit_dir)"
  if [[ "${usage}" != *'access apply'* ]]; then
    [[ -f "${dest_sys}/redgres-access.service" ]] || return 0
    if command -v systemctl >/dev/null 2>&1; then
      systemctl disable --now redgres-access.timer redgres-access.path redgres-access.service >/dev/null 2>&1 || true
    fi
    /usr/bin/rm -f "${dest_sys:?}"/redgres-access{.timer,.path,.service,-again.service}
    systemctl daemon-reload >/dev/null 2>&1 || true
    redgres_log 'redgres-access: removed, because this version does not have it. Updating brings it back'
    if redgres_database_open; then
      redgres_log 'PostgreSQL stays OPEN to other computers. This version cannot close it; docs/OPERATIONS.md says how to do it by hand'
    fi
    return 0
  fi
  # Installed but disabled means that the owner turned it off.
  for unit in redgres-access.path redgres-access.timer; do
    if [[ -f "${dest_sys}/${unit}" ]] && ! systemctl is-enabled --quiet "${unit}" 2>/dev/null; then
      off+=" ${unit}"
    fi
  done
  for unit in redgres-access-again.service redgres-access.service redgres-access.timer redgres-access.path; do
    redgres_install_unit "${src}/${unit}" "${dest_sys}/${unit}" || return 1
  done
  command -v systemctl >/dev/null 2>&1 || return 0
  systemctl daemon-reload || return 1
  if [[ "${off}" == *redgres-access.path* ]]; then
    redgres_log 'redgres-access: left OFF, because redgres-access.path was disabled on this host. Turn it on: systemctl enable --now redgres-access.path redgres-access.timer redgres-access.service'
    return 0
  fi
  # The path unit comes last: the service removes what can keep it from starting.
  for unit in redgres-access.timer redgres-access.service redgres-access.path; do
    if [[ "${off}" == *"${unit}"* ]]; then
      redgres_log "redgres-access: ${unit} left OFF, because it was disabled on this host. Turn it on: systemctl enable --now ${unit}"
    elif ! redgres_start_trigger "${unit}"; then
      failed=1
    fi
  done
  if [[ "${failed}" -ne 0 ]]; then
    redgres_log 'redgres-access: did not run; see: journalctl -u redgres-access'
  fi
  return "${failed}"
}
