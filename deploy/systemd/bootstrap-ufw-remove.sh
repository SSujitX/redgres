#!/bin/bash
# Closes the first-run console port 8989: removes every UFW or firewalld rule for it, proves that
# none remain, and closes the socket that root holds there. Root only:
# redgres-bootstrap-ufw-remove.path starts it when the app writes the request file. Rules for
# other ports are never touched.
set -euo pipefail
umask 077
PATH=/usr/sbin:/usr/bin:/sbin:/bin
export LC_ALL=C

if [[ "${EUID}" -ne 0 ]]; then
  printf '%s\n' 'bootstrap-ufw-remove: root is required; nothing was changed' >&2
  exit 1
fi

state_dir=/var/lib/redgres
request="${state_dir}/bootstrap-ufw-remove.requested"
failed="${state_dir}/bootstrap-ufw-remove.failed"

fail() {
  printf 'bootstrap-ufw-remove: %s\n' "$1" >&2
  # Renaming the request stops the path unit from retrying in a loop.
  if [[ -e "${request}" || -L "${request}" ]]; then
    rm -rf -- "${failed}"
    mv -fT -- "${request}" "${failed}" || true
  fi
  exit 1
}

# First matching rule number. Only the destination ("To") column counts, so
# 18989, an address, a source port, or a comment containing 8989 is no match.
first_rule_number() {
  awk '
    /^\[ *[0-9]+\] / {
      number = $0
      sub(/^\[ */, "", number)
      sub(/\].*/, "", number)
      to = $0
      sub(/^\[ *[0-9]+\] +/, "", to)
      if (!match(to, / +(ALLOW|DENY|REJECT|LIMIT)( |$)/)) next
      to = substr(to, 1, RSTART - 1)
      count = split(to, word, / +/)
      for (i = 1; i <= count; i++) {
        if (word[i] == "8989" || word[i] == "8989/tcp" || word[i] == "8989/udp") {
          print number
          exit
        }
      }
    }'
}

# An inactive UFW lists no numbered rules but would apply the saved ones as soon
# as it is enabled, so those are removed by their own specification.
first_saved_rule() {
  awk '
    /^ufw / {
      sub(/^ufw /, "")
      if ($1 == "route") next
      sub(/ comment .*$/, "")
      count = split($0, word, / +/)
      after_to = 0
      for (i = 1; i <= count; i++) {
        if (word[i] == "from") after_to = 0
        if (word[i] == "to") after_to = 1
        if ((word[i] == "port" && after_to && word[i + 1] == "8989") ||
            (index($0, " from ") == 0 && index($0, " to ") == 0 && word[i] ~ /^8989(\/(tcp|udp))?$/)) {
          print
          exit
        }
      }
    }'
}

if command -v ufw >/dev/null 2>&1; then
  for ((round = 0; ; round++)); do
    status="$(ufw status numbered 2>/dev/null)" || fail 'ufw status failed'
    if grep -q '^Status: inactive' <<<"${status}"; then
      saved="$(ufw show added 2>/dev/null)" || fail 'ufw show added failed'
      rule="$(first_saved_rule <<<"${saved}")"
      read -r -a spec <<<"${rule}"
      delete=(delete "${spec[@]}")
    else
      rule="$(first_rule_number <<<"${status}")"
      delete=(delete "${rule}")
    fi
    [[ -n "${rule}" ]] || break
    (( round < 200 )) || fail 'port 8989 rules remain after 200 deletions'
    ufw --force "${delete[@]}" >/dev/null 2>&1 || fail 'ufw refused to delete a port 8989 rule'
  done
fi

# Every open port and rich rule for 8989 as "ZONE<tab>OPTION<tab>VALUE".
firewalld_rules() {
  awk '
    /^[^ \t]/ { zone = $1 }
    $1 == "ports:" { for (i = 2; i <= NF; i++) if ($i ~ /^8989\//) print zone "\t--remove-port\t" $i }
    $1 == "rule" && / port port="8989" protocol=/ { sub(/^[ \t]+/, ""); print zone "\t--remove-rich-rule\t" $0 }'
}

# ARGS: COMMAND [OPTION]
close_in_firewalld() {
  local all rules zone option value
  all="$("$@" --list-all-zones 2>/dev/null)" || fail 'firewalld did not list its zones'
  rules="$(firewalld_rules <<<"${all}")"
  [[ -n "${rules}" ]] || return 0
  while IFS=$'\t' read -r zone option value; do
    "$@" --zone="${zone}" "${option}=${value}" >/dev/null 2>&1 || fail 'firewalld refused to delete a port 8989 rule'
  done <<<"${rules}"
  all="$("$@" --list-all-zones 2>/dev/null)" || fail 'firewalld did not list its zones'
  [[ -z "$(firewalld_rules <<<"${all}")" ]] || fail 'port 8989 rules remain in firewalld'
}

if command -v firewall-cmd >/dev/null 2>&1; then
  if firewall-cmd --state >/dev/null 2>&1; then
    close_in_firewalld firewall-cmd
    close_in_firewalld firewall-cmd --permanent
  else
    close_in_firewalld firewall-offline-cmd
  fi
fi

# The console has let go of the port, and root still holds it (ADR-038). Last, because from now on
# any account can take it, and with a rule left other computers would reach that one.
socket=/etc/systemd/system/redgres-setup.socket
if [[ -e "${socket}" ]]; then
  systemctl disable --now redgres-setup.socket >/dev/null 2>&1 || true
  ! systemctl is-active --quiet redgres-setup.socket || fail 'systemd did not close the port'
  rm -f -- "${socket}"
  systemctl daemon-reload >/dev/null 2>&1 || true
fi

# The setup port is closed for good, and the marker that says so belongs to root: the web process
# (account redgres) can write to the sticky state directory, but cannot delete a file of root there
# to have redgres-setup.socket made again at the next start (ADR-024, ADR-038, invariant 18).
# One of root stays as it is. The web process can ask for this job at any time, so taking it away
# and making it again would give it a moment without any.
# What the web process made there counts as closed, too, and is replaced: through a mktemp name that
# it cannot guess, so that no write of root follows a link of it, and with one mv, so that a file or
# a link is never gone. Only a directory has to go first; it is tried again when the web process
# makes the next one meanwhile. All this is before the request is cleared: when it fails, the .path
# unit starts the job again, a few times. Keep the literal path; the unit test rewrites /var/lib/redgres.
closed=/var/lib/redgres/bootstrap.closed
roots_marker() { [[ -f "${closed}" && ! -L "${closed}" && "$(stat -c %u -- "${closed}")" == "${EUID}" ]]; }
# Only where the directory belongs to root and is sticky, as on a full server. In one of the web
# process (the application alone, or an older version) it could put a link in the place of the mktemp
# file, and chown and chmod would follow it to any file of the server. A marker of root protects
# nothing there either; the one of the web process itself stays. No directory, after an uninstall,
# needs no marker.
if [[ ! -L "${state_dir}" && -k "${state_dir}" && "$(stat -c %u -- "${state_dir}")" == "${EUID}" ]] && ! roots_marker; then
  marker_tmp="$(mktemp -- "${closed}.XXXXXXXX")"
  printf '%s\n' 1 >"${marker_tmp}"
  chown root:redgres "${marker_tmp}" 2>/dev/null || true
  chmod 0640 "${marker_tmp}"
  for _ in 1 2 3 4 5 6 7 8 9 10; do
    [[ ! -d "${closed}" || -L "${closed}" ]] || rm -rf -- "${closed}" || true
    ! mv -fT -- "${marker_tmp}" "${closed}" 2>/dev/null || break
  done
  if ! roots_marker; then
    rm -f -- "${marker_tmp}"
    printf '%s\n' 'bootstrap-ufw-remove: the marker of the closed port could not be written' >&2
    exit 1
  fi
fi

rm -rf -- "${request}" "${failed}"
