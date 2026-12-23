#!/usr/bin/env bash
# The two root helpers behind Terminal and Logs in the console (ADR-016). systemd
# listens on their sockets and starts them on demand, so nothing runs while nobody
# uses them. The terminal stays off until `redgres terminal on` sets its password.
# Also the root job that keeps the logs of this server within their limit, and the
# limit for the journal that only redgres.service writes to (ADR-018).
# Needs common.sh and app_install.sh to be sourced first.
set -euo pipefail

# Called with the running binary after every install, update and rollback. Never
# stops a helper that this very run hangs on: it may be typed in the web terminal.
redgres_sync_helper_units() {
  local binary="$1" usage failed=0
  usage="$("${binary}" help 2>&1 || true)"
  redgres_sync_helper "${usage}" 'terminal on' redgres-terminal.socket redgres-terminal.service || failed=1
  redgres_sync_helper "${usage}" 'logs serve' redgres-logs.socket 'redgres-logs@.service' || failed=1
  # Said here, because the callers only speak of Terminal and Logs.
  redgres_sync_log_tidy_units "${usage}" ||
    redgres_log 'limit for the server logs: NOT set up, so they can still grow. Run upgrade.sh with --repair to try again'
  redgres_sync_own_journal "${usage}" ||
    redgres_log 'limit for the journal of Redgres: NOT set up, so it can still grow. Run upgrade.sh with --repair to try again'
  return "${failed}"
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
    redgres_install_file "${src}/${unit}" "${dest_sys}/${unit}" 0644 || return 1
  done
  command -v systemctl >/dev/null 2>&1 || return 0
  systemctl daemon-reload || return 1
  for unit in redgres-logs-tidy.timer redgres-logs-tidy.path; do
    if [[ " ${off} " == *" ${unit} "* ]]; then
      redgres_log "limit for the server logs: ${unit} left OFF, because it was disabled on this host. Turn it on: systemctl enable --now ${unit}"
    elif ! redgres_enable_start "${unit}"; then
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
    [[ "${new}" -eq 0 ]] || redgres_log 'limit for the server logs: on (redgres-logs-tidy.timer). Older entries go when the logs need more space than the console allows under System'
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
  redgres_install_file "${src}/${service}" "${dest_sys}/${service}" 0644 || return 1
  redgres_install_file "${src}/${socket}" "${dest_sys}/${socket}" 0644 || return 1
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
    redgres_log "${socket%.socket}: renewed. A shell that was still open in it is closed"
    systemctl stop "${service}" >/dev/null 2>&1 || true
  fi
  if ! redgres_enable_start "${socket}"; then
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
