#!/bin/bash
# Keeps the ports of the console with root (ADR-038), so that no other account of this server can
# take them while the console does not run: one socket unit for each address in the settings, and
# none for a version that opens its ports itself. redgres-ports.service runs it before every start
# of the console, and the installer when the console has just stopped.
# ARGS: [BINARY]. Ends with 3 when another program has a port without which the console does not start.
set -euo pipefail
umask 022
PATH=/usr/sbin:/usr/bin:/sbin:/bin
export LC_ALL=C

binary="${1:-/opt/redgres/current/redgres}"
settings=/etc/redgres/redgres.env
closed=/var/lib/redgres/bootstrap.closed
units=/etc/systemd/system

# ARGS: NAME. The last line counts, as for systemd.
setting() {
  local value
  [[ -f "${settings}" ]] || return 0
  value="$(head -c 262144 -- "${settings}" | tr -d '\000\r' | grep -a "^$1=" | tail -n 1 || true)"
  value="${value#*=}"
  value="${value#"${value%%[! ]*}"}"
  value="${value%"${value##*[! ]}"}"
  if [[ "${value}" == \"*\" || "${value}" == \'*\' ]] && ((${#value} > 1)); then
    value="${value:1:${#value}-2}"
  fi
  printf '%s' "${value}"
}

# ARGS: ADDRESS [anywhere]. Prints what systemd has to listen on, or nothing: then the console opens
# the address itself, and its log says so. The web process can write to the settings, so root opens
# nothing for it that it could not open itself.
listen_on() {
  local host port
  [[ "$1" =~ ^(.+):([0-9]{1,5})$ ]] || return 0
  host="${BASH_REMATCH[1]}" port="$((10#${BASH_REMATCH[2]}))"
  ((port >= 1024 && port <= 65535)) || return 0
  if [[ -n "${2:-}" && ( "${host}" == 0.0.0.0 || "${host}" == '[::]' ) ]]; then
    # IPv4 and IPv6, or IPv4 alone where the system has no IPv6.
    printf '%s' "${port}"
    return 0
  fi
  [[ "${host}" != localhost ]] || host=127.0.0.1
  [[ "${host}" =~ ^([0-9]{1,3}(\.[0-9]{1,3}){3}|\[[0-9a-fA-F:.]+\])$ ]] || return 0
  [[ -n "${2:-}" || "${host}" == 127.* || "${host}" == '[::1]' ]] || return 0
  printf '%s:%s' "${host}" "${port}"
}

# ARGS: NAME. What systemd has to listen on for the settings of today.
wanted() {
  local address
  case "$1" in
    console)
      address="$(setting REDGRES_ADDRESS)"
      listen_on "${address:-127.0.0.1:8790}"
      ;;
    pgadmin | redisinsight)
      [[ -n "$(setting "REDGRES_TOOL_GATE_${1^^}_UPSTREAM")" ]] || return 0
      listen_on "$(setting "REDGRES_TOOL_GATE_${1^^}_LISTEN")"
      ;;
    setup)
      # Closed for good (ADR-024).
      [[ ! -e "${closed}" && ! -L "${closed}" ]] || return 0
      listen_on "$(setting REDGRES_BOOTSTRAP_ADDRESS)" anywhere
      ;;
  esac
}

# ARGS: NAME LISTEN
unit_text() {
  local condition='' what=console
  case "$1" in
    pgadmin) what=pgAdmin ;;
    redisinsight) what='Redis Insight' ;;
    setup) what='the setup address' condition="ConditionPathExists=!${closed}"$'\n' ;;
  esac
  cat <<UNIT
# Written by ${0##*/} for the address in ${settings}.
[Unit]
Description=Port of the Redgres console, held by root (${what})
Documentation=https://github.com/SSujitX/redgres
# However often something fails, the port stays taken: once it is free, any account can have it.
StartLimitIntervalSec=0
${condition}
[Socket]
ListenStream=$2
BindIPv6Only=both
# An address of the network can come later than this.
FreeBind=yes
FileDescriptorName=$1
# Not redgres.service. That one takes the socket with Sockets=, and no request may start it in
# the middle of an update, or after the owner stopped it.
Service=redgres-ports-idle@$1.service
TriggerLimitIntervalSec=0

[Install]
WantedBy=sockets.target
UNIT
}

# ARGS: LISTEN. Which program has the port, for the owner. A program chooses its own name, so that
# can look like the rest of the line, and only the last number is certain.
taken_by() {
  local pid name account
  pid="$(ss -Hltnp "sport = :${1##*:}" 2>/dev/null | sed -n 's/^.*",pid=\([0-9]*\),fd=[0-9]*)) *$/\1/p' | head -n 1 || true)"
  [[ -n "${pid}" ]] || return 0
  name="$(ps -o comm= -p "${pid}" 2>/dev/null | tr -cd '\40-\176' || true)"
  account="$(ps -o user= -p "${pid}" 2>/dev/null || true)"
  printf ', because another program has it: %s, process %s of the account %s. Do not sign in there. End that program, then run: systemctl restart redgres' "${name}" "${pid}" "${account:-unknown}"
}

knows=0
[[ "$("${binary}" help 2>&1 || true)" != *LISTEN_FDS* ]] || knows=1
changed=0 rc=0
declare -A listen=()
for name in console pgadmin redisinsight setup; do
  unit="redgres-${name}.socket"
  listen["${name}"]=''
  [[ "${knows}" -eq 0 ]] || listen["${name}"]="$(wanted "${name}")"
  if [[ -z "${listen["${name}"]}" ]]; then
    [[ -e "${units}/${unit}" ]] || continue
    systemctl disable --now "${unit}" >/dev/null 2>&1 || true
    rm -f -- "${units}/${unit}"
    changed=1
    printf '%s\n' "ports: root does not hold the port of ${name} any more"
    continue
  fi
  text="$(unit_text "${name}" "${listen["${name}"]}")"
  [[ "$(cat -- "${units}/${unit}" 2>/dev/null || true)" != "${text}" ]] || continue
  # Only for another address. A socket that goes on while its unit is read again stays open.
  if [[ -e "${units}/${unit}" ]] && ! grep -qxF "ListenStream=${listen["${name}"]}" "${units}/${unit}"; then
    systemctl stop "${unit}" >/dev/null 2>&1 || true
  fi
  # Beside, then renamed: a power failure must not leave an empty unit.
  printf '%s\n' "${text}" >"${units}/${unit}.next"
  sync "${units}/${unit}.next"
  mv -fT -- "${units}/${unit}.next" "${units}/${unit}"
  changed=1
done
[[ "${changed}" -eq 0 ]] || systemctl daemon-reload

for name in console pgadmin redisinsight setup; do
  unit="redgres-${name}.socket"
  [[ -n "${listen["${name}"]}" ]] || continue
  [[ -L "${units}/sockets.target.wants/${unit}" ]] || systemctl enable "${unit}" >/dev/null 2>&1 || true
  ! systemctl is-active --quiet "${unit}" || continue
  if systemctl start "${unit}" >/dev/null 2>&1; then
    printf '%s\n' "ports: root holds ${listen["${name}"]} for ${name}"
    continue
  fi
  printf '%s\n' "ports: root could not take ${listen["${name}"]} for ${name}$(taken_by "${listen["${name}"]}")" >&2
  [[ "${name}" != console && "${name}" != setup ]] || rc=3
done
exit "${rc}"
