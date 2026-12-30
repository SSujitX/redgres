#!/usr/bin/env bash
# Lets root hold the ports of the console (ADR-038), and gives them back to a version that
# opens them itself: that one would find them taken. deploy/systemd/ports.sh does the rest.
# Needs common.sh and app_install.sh to be sourced first.
set -euo pipefail

redgres_console_drop_in() {
  printf '%s' "$(redgres_systemd_unit_dir)/redgres.service.d/redgres.conf"
}

# ARGS: BINARY. The files alone. The sockets follow before the next start of the console.
redgres_install_port_units() {
  local src dest_sys drop_in
  if [[ "$("$1" help 2>&1 || true)" != *LISTEN_FDS* ]]; then
    redgres_remove_port_units
    return 0
  fi
  src="$(redgres_domain_unit_src)"
  dest_sys="$(redgres_systemd_unit_dir)"
  drop_in="$(redgres_console_drop_in)"
  redgres_install_file "${src}/ports.sh" "$(redgres_libexec_dir)/ports.sh" 0755 &&
    redgres_install_file "${src}/redgres-ports-idle@.service" "${dest_sys}/redgres-ports-idle@.service" 0644 &&
    redgres_install_file "${src}/redgres-ports.service" "${dest_sys}/redgres-ports.service" 0644 &&
    redgres_install_file "${src}/redgres-ports.conf" "${drop_in}" 0644 || return 1
  # The installer runs with umask 077.
  /usr/bin/chmod 0755 "${drop_in%/*}" || return 1
  ! command -v systemctl >/dev/null 2>&1 || systemctl daemon-reload
}

redgres_remove_port_units() {
  local dest_sys drop_in name found=0
  dest_sys="$(redgres_systemd_unit_dir)"
  drop_in="$(redgres_console_drop_in)"
  for name in console pgadmin redisinsight setup; do
    [[ -e "${dest_sys}/redgres-${name}.socket" ]] || continue
    found=1
    ! command -v systemctl >/dev/null 2>&1 || systemctl disable --now "redgres-${name}.socket" >/dev/null 2>&1 || true
  done
  [[ "${found}" -eq 1 || -e "${dest_sys}/redgres-ports.service" || -e "${drop_in}" ]] || return 0
  /usr/bin/rm -f -- "${dest_sys:?}"/redgres-{console,pgadmin,redisinsight,setup}.socket "${dest_sys:?}/redgres-ports.service" \
    "${dest_sys:?}/redgres-ports-idle@.service" "${drop_in}" "$(redgres_libexec_dir)/ports.sh"
  /usr/bin/rmdir -- "${drop_in%/*}" 2>/dev/null || true
  ! command -v systemctl >/dev/null 2>&1 || systemctl daemon-reload >/dev/null 2>&1 || true
  redgres_log 'ports of the console: this version opens them itself, so root does not hold them any more. Updating brings that back'
}

# ARGS: BINARY. With the console stopped, and as soon as it is: from here on no other account can
# take its ports. Fails when another program was faster at the port of the console, and says in
# REDGRES_PORT_TAKEN which: whoever asks for the console would talk to that program.
# shellcheck disable=SC2034 # for release.sh
redgres_hold_ports() {
  local helper line said='' rc=0
  REDGRES_PORT_TAKEN=''
  helper="$(redgres_libexec_dir)/ports.sh"
  redgres_install_port_units "$1" || rc=1
  command -v systemctl >/dev/null 2>&1 || return 0
  if [[ "${rc}" -eq 0 && -x "${helper}" ]]; then
    said="$("${helper}" "$1" 2>&1)" || rc=$?
  fi
  while IFS= read -r line; do
    [[ -z "${line}" ]] || redgres_log "${line}"
    [[ "${rc}" -ne 3 || "${line}" != *' for console, '* ]] || REDGRES_PORT_TAKEN="${line#ports: }. If you do not know it, somebody else may be on this server: do not sign in to the console before it is gone. Then run this command again"
  done <<<"${said}"
  [[ "${rc}" -ne 3 ]] || return 1
  [[ "${rc}" -eq 0 ]] ||
    redgres_log 'ports of the console: NOT held by root, so another account of this server can take them while the console restarts. Everything else runs as before; run the same command with --repair to try again'
}
