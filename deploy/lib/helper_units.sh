#!/usr/bin/env bash
# The two root helpers behind Terminal and Logs in the console (ADR-016). systemd
# listens on their sockets and starts them on demand, so nothing runs while nobody
# uses them. The terminal stays off until `redgres terminal on` sets its password.
# Needs common.sh and app_install.sh to be sourced first.
set -euo pipefail

# Called with the running binary after every install, update and rollback. Never
# stops a helper that this very run hangs on: it may be typed in the web terminal.
redgres_sync_helper_units() {
  local binary="$1" usage failed=0
  usage="$("${binary}" help 2>&1 || true)"
  redgres_sync_helper "${usage}" 'terminal on' redgres-terminal.socket redgres-terminal.service || failed=1
  redgres_sync_helper "${usage}" 'logs serve' redgres-logs.socket 'redgres-logs@.service' || failed=1
  return "${failed}"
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
