#!/usr/bin/env bash
# Bootstrap firewall helper (contract C8) against a fake ufw that renumbers after
# every deletion. Runs the real helper text; only its root check, PATH, and state
# directory are rewritten for the test.
set -euo pipefail

repo="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
work="$(mktemp -d "${TMPDIR:-/tmp}/redgres-ufw-test.XXXXXX")"
trap 'rm -rf -- "${work}"' EXIT
failures=0
ok() { printf 'ok - %s\n' "$1"; }
bad() { printf 'not ok - %s\n' "$1"; failures=$((failures + 1)); }
check() { local name="$1"; shift; if "$@"; then ok "${name}"; else bad "${name}"; fi; }

mkdir -p "${work}/bin" "${work}/state"
# As on a full server: sticky, and of the one who runs the helper.
chmod 1770 "${work}/state"
export FAKE_UFW="${work}/fake"
mkdir -p "${FAKE_UFW}"
cat >"${work}/bin/ufw" <<'FAKE'
#!/usr/bin/env bash
# Rules file: "TO|FROM|COMMENT|SAVED FORM", v4 rules first like the real ufw.
set -euo pipefail
rules="${FAKE_UFW}/rules"
printf '%s\n' "$*" >>"${FAKE_UFW}/calls"
[[ "${1:-}" != --force ]] || shift
case "$1 ${2:-}" in
  'status '*)
    [[ ! -e "${FAKE_UFW}/status-fails" ]] || exit 1
    if [[ -e "${FAKE_UFW}/inactive" ]]; then printf 'Status: inactive\n'; exit 0; fi
    printf 'Status: active\n\n     To                         Action      From\n     --                         ------      ----\n'
    n=0
    while IFS='|' read -r to from comment _; do
      n=$((n + 1))
      printf '[%2d] %-26s %-11s %-26s%s\n' "${n}" "${to}" 'ALLOW IN' "${from}" "${comment:+ # ${comment}}"
    done <"${rules}"
    ;;
  'show added')
    printf "Added user rules (see 'ufw status' for running firewall):\n"
    while IFS='|' read -r _ _ comment saved; do
      printf 'ufw %s%s\n' "${saved}" "${comment:+ comment '${comment}'}"
    done <"${rules}"
    ;;
  'delete '*)
    [[ ! -e "${FAKE_UFW}/delete-fails" ]] || exit 1
    shift
    if [[ "$1" =~ ^[0-9]+$ ]]; then
      (( $1 >= 1 && $1 <= $(wc -l <"${rules}") )) || { echo "ERROR: Could not find rule '$1'" >&2; exit 1; }
      sed -i "${1}d" "${rules}"
    else
      awk -F'|' -v spec="$*" '$4 != spec' "${rules}" >"${rules}.next"
      cmp -s "${rules}" "${rules}.next" && { echo 'Could not delete non-existent rule'; exit 0; }
      mv "${rules}.next" "${rules}"
    fi
    ;;
  *) exit 2 ;;
esac
FAKE
chmod +x "${work}/bin/ufw"

seed() {
  rm -rf "${FAKE_UFW:?}"/* "${work}/state"/*
  cat >"${FAKE_UFW}/rules" <<'RULES'
22/tcp|Anywhere||allow 22/tcp
18989/tcp|Anywhere||allow 18989/tcp
8989/tcp|198.51.100.2|redgres-bootstrap|allow from 198.51.100.2 to any port 8989 proto tcp
443/tcp|10.0.89.89|8989 note|allow from 10.0.89.89 to any port 443 proto tcp
8989/tcp|Anywhere||allow 8989/tcp
8989|10.1.1.1||allow from 10.1.1.1 to any port 8989
80,8989/tcp|Anywhere||allow 80,8989/tcp
53/udp|10.1.1.1 8989/udp||allow from 10.1.1.1 port 8989 to any port 53 proto udp
18989/tcp (v6)|Anywhere (v6)||allow 18989/tcp #v6
8989/tcp (v6)|Anywhere (v6)||allow 8989/tcp #v6
8989/tcp|2001:db8::8989||allow from 2001:db8::8989 to any port 8989 proto tcp
RULES
  : >"${work}/state/bootstrap-ufw-remove.requested"
}
kept='18989/tcp 18989/tcp (v6) 22/tcp 443/tcp 53/udp 80,8989/tcp '
remaining() { cut -d'|' -f1 "${FAKE_UFW}/rules" | LC_ALL=C sort | tr '\n' ' '; }
state() { find "${work}/state" -mindepth 1 -printf '%f ' ; }

# Extract the helper a script would install on a host.
helper_from() {
  case "$1" in
    canonical) cat "${repo}/deploy/systemd/bootstrap-ufw-remove.sh" ;;
    *) awk '/^#!\/bin\/bash$/ && !done { on = 1 } on && /^(EOF|REDGRES_BOOTSTRAP_UFW_HELPER)$/ { on = 0; done = 1 } on' "${repo}/$1" ;;
  esac
}
prepare() {
  sed -e "s#^PATH=.*#PATH=${work}/bin:/usr/bin:/bin#" \
    -e "s#/var/lib/redgres#${work}/state#g" -e "s#/etc/systemd/system#${work}/units#g" \
    -e 's#"${EUID}" -ne 0#"${TEST_UID:-0}" -ne 0#' <(helper_from "$1") >"${work}/helper.sh"
}

for source in canonical install.sh upgrade.sh install-dev.sh scripts/install-summary.sh uninstall.sh; do
  prepare "${source}"
  seed
  rc=0
  bash "${work}/helper.sh" >/dev/null 2>&1 || rc=$?
  if [[ "${rc}" -eq 0 && "$(remaining)" == "${kept}" && "$(state)" == 'bootstrap.closed ' ]]; then
    ok "${source}: active ufw loses exactly the 8989 rules and the request file"
  else
    bad "${source}: active ufw (rc=${rc} left='$(remaining)' state='$(state)')"
  fi
done

# Root holds the port, too (ADR-038), and lets go of it once no rule leads there any more.
cat >"${work}/bin/systemctl" <<'FAKE'
#!/bin/sh
echo "systemctl $*" >>"${FAKE_UFW}/calls"
case "$1" in disable) cut -d'|' -f1 "${FAKE_UFW}/rules" | LC_ALL=C sort | tr '\n' ' ' >"${FAKE_UFW}/rules-then"; [ -e "${FAKE_UFW}/socket-stays" ] || rm -f "${FAKE_UFW}/listens" ;; is-active) [ -e "${FAKE_UFW}/listens" ] ;; esac
FAKE
chmod +x "${work}/bin/systemctl"
for source in canonical install.sh uninstall.sh; do
  prepare "${source}"
  seed
  mkdir -p "${work}/units"
  : >"${FAKE_UFW}/listens"
  : >"${work}/units/redgres-setup.socket"
  bash "${work}/helper.sh" >/dev/null 2>&1 || true
  check "${source}: the socket of root goes after the rules" test ! -e "${FAKE_UFW}/listens" -a ! -e "${work}/units/redgres-setup.socket" -a "$(cat "${FAKE_UFW}/rules-then")" == "${kept}" -a "$(state)" == 'bootstrap.closed '
done
prepare canonical
seed
bash "${work}/helper.sh" >/dev/null 2>&1
check 'a server where root holds nothing is not asked about it' test "$(grep -c systemctl "${FAKE_UFW}/calls")" -eq 0
seed
: | tee "${FAKE_UFW}/listens" "${FAKE_UFW}/socket-stays" >"${work}/units/redgres-setup.socket"
rc=0
bash "${work}/helper.sh" >/dev/null 2>&1 || rc=$?
check 'a socket that stays open is a failure, not success' test "${rc}:$(state)" == '1:bootstrap-ufw-remove.failed '
seed
: | tee "${FAKE_UFW}/listens" "${FAKE_UFW}/delete-fails" >"${work}/units/redgres-setup.socket"
bash "${work}/helper.sh" >/dev/null 2>&1 || true
check 'and with a rule that stays root keeps the port' test -e "${FAKE_UFW}/listens" -a "$(state)" == 'bootstrap-ufw-remove.failed '
rm -rf "${work}/units" "${work}/bin/systemctl"

prepare canonical
seed
sed -i '/#v6$/d' "${FAKE_UFW}/rules"
: >"${FAKE_UFW}/inactive"
: >"${work}/state/bootstrap-ufw-remove.failed"
check 'inactive ufw: helper succeeds' bash "${work}/helper.sh"
check 'inactive ufw: saved 8989 rules are gone, others stay' test "$(remaining)" == '18989/tcp 22/tcp 443/tcp 53/udp 80,8989/tcp '
check 'success also clears an old .failed file' test "$(state)" == 'bootstrap.closed '
check 'the closed marker is written' test -f "${work}/state/bootstrap.closed"

# A taken-over web process can plant a directory or a symlink at the marker name in the
# group-writable state directory (the name does not exist yet). The close must replace it with the
# root-owned regular file, or the web process could later remove its own object and have the setup
# socket made again at the next start (ADR-038, invariant 18).
seed
: >"${FAKE_UFW}/inactive"
mkdir -p "${work}/state/bootstrap.closed/sub"
: >"${work}/state/bootstrap.closed/sub/planted"
check 'a planted directory at the marker: helper still succeeds' bash "${work}/helper.sh"
check 'a planted directory became the regular marker file' test -f "${work}/state/bootstrap.closed" -a ! -d "${work}/state/bootstrap.closed"
seed
: >"${FAKE_UFW}/inactive"
ln -s /nowhere "${work}/state/bootstrap.closed"
bash "${work}/helper.sh" >/dev/null 2>&1
check 'a planted symlink at the marker became the regular marker file' test -f "${work}/state/bootstrap.closed" -a ! -L "${work}/state/bootstrap.closed"

# The web process can ask for this job again whenever it likes. The marker of root stays the same
# file then: taking it away first would leave a moment in which the web process puts its own there.
seed
: >"${FAKE_UFW}/inactive"
echo 'the same file' >"${work}/state/bootstrap.closed"
bash "${work}/helper.sh" >/dev/null 2>&1
check 'a marker of root is left alone' test "$(cat "${work}/state/bootstrap.closed"):$(state)" == 'the same file:bootstrap.closed '
if [[ "${EUID}" -eq 0 ]]; then
  seed
  : >"${FAKE_UFW}/inactive"
  printf '1\n' >"${work}/state/bootstrap.closed"
  chown 12345:12345 "${work}/state/bootstrap.closed"
  inode="$(stat -c %i "${work}/state/bootstrap.closed")"
  bash "${work}/helper.sh" >/dev/null 2>&1
  check 'one of the web process becomes a new file of root' test "$(stat -c '%u %a' "${work}/state/bootstrap.closed")" == '0 640' -a "$(stat -c %i "${work}/state/bootstrap.closed")" != "${inode}"
fi
# In a directory of the web process root makes no file, so there is none that a link could replace.
seed
: >"${FAKE_UFW}/inactive"
chmod 750 "${work}/state"
[[ "${EUID}" -ne 0 ]] || chown 12345:12345 "${work}/state"
printf '#!/bin/sh\necho "$*" >>"%s"\nexit 1\n' "${work}/mktemp-calls" >"${work}/bin/mktemp"
chmod +x "${work}/bin/mktemp"
rc=0
bash "${work}/helper.sh" >/dev/null 2>&1 || rc=$?
check 'in a directory of the web process root writes no marker' test "${rc}:$(state)" == '0:' -a ! -e "${work}/mktemp-calls"
if [[ "${EUID}" -eq 0 ]]; then
  # Sticky alone is not enough: its owner can take that away.
  seed
  chmod 1770 "${work}/state"
  : >"${FAKE_UFW}/inactive"
  rc=0
  bash "${work}/helper.sh" >/dev/null 2>&1 || rc=$?
  check 'nor in a sticky one of the web process' test "${rc}:$(state)" == '0:' -a ! -e "${work}/mktemp-calls"
  chown 0:0 "${work}/state"
fi
chmod 1770 "${work}/state"
# Nor when the directory is only a link to one.
seed
: >"${FAKE_UFW}/inactive"
mv "${work}/state" "${work}/behind"
ln -s "${work}/behind" "${work}/state"
rc=0
bash "${work}/helper.sh" >/dev/null 2>&1 || rc=$?
check 'nor behind a link' test "${rc}:$(ls "${work}/behind")" == '0:' -a ! -e "${work}/mktemp-calls"
rm -f "${work}/state"
mv "${work}/behind" "${work}/state"
rm -f "${work}/bin/mktemp"
# The web process makes the directory again as fast as it can. Root wins, or the job says no and the
# request stays, so that it runs again.
seed
: >"${FAKE_UFW}/inactive"
( while [[ ! -e "${work}/race-ends" ]]; do mkdir "${work}/state/bootstrap.closed" 2>/dev/null || true; done ) &
racer="$!"
rc=0
bash "${work}/helper.sh" >/dev/null 2>&1 || rc=$?
: >"${work}/race-ends"
wait "${racer}" || true
check 'a race for the marker never ends as a false success' test "${rc}:$(find "${work}/state/bootstrap.closed" -maxdepth 0 -printf %y)" == 0:f -o "${rc}:$(find "${work}/state" -name bootstrap-ufw-remove.requested -printf %f)" == 1:bootstrap-ufw-remove.requested
# With a marker of root there is nothing to win.
seed
: >"${FAKE_UFW}/inactive"
echo 'the same file' >"${work}/state/bootstrap.closed"
rm -f "${work}/race-ends"
( while [[ ! -e "${work}/race-ends" ]]; do mkdir "${work}/state/bootstrap.closed" 2>/dev/null || true; done ) &
racer="$!"
rc=0
bash "${work}/helper.sh" >/dev/null 2>&1 || rc=$?
: >"${work}/race-ends"
wait "${racer}" || true
check 'nobody gets the name of a marker of root' test "${rc}:$(cat "${work}/state/bootstrap.closed" 2>&1)" == '0:the same file'

# The scratch file the marker is built through must have an unpredictable name. A fixed name (the
# old .next) let a taken-over web process plant a symlink there in the window before root's write,
# so root's write would follow the link and land on an arbitrary path it does not own (ADR-038).
# A symlink at the old fixed scratch name must never be written through.
seed
: >"${FAKE_UFW}/inactive"
printf 'target-must-survive\n' >"${work}/state/race-sentinel"
ln -s "${work}/state/race-sentinel" "${work}/state/bootstrap.closed.next"
bash "${work}/helper.sh" >/dev/null 2>&1
check 'a symlink planted at the fixed scratch name is not written through' test "$(cat "${work}/state/race-sentinel")" == 'target-must-survive'
check 'the marker is a root regular file despite a planted scratch symlink' test -f "${work}/state/bootstrap.closed" -a ! -L "${work}/state/bootstrap.closed"

seed
: >"${FAKE_UFW}/delete-fails"
rc=0
bash "${work}/helper.sh" >/dev/null 2>&1 || rc=$?
check 'a refused deletion exits 1' test "${rc}" -eq 1
check 'a refused deletion renames the request to .failed' test "$(state)" == 'bootstrap-ufw-remove.failed '

seed
: >"${FAKE_UFW}/status-fails"
rc=0
bash "${work}/helper.sh" >/dev/null 2>&1 || rc=$?
check 'an unreadable ufw is a failure, not success' test "${rc}:$(state)" == '1:bootstrap-ufw-remove.failed '

seed
rc=0
TEST_UID=1000 bash "${work}/helper.sh" >/dev/null 2>&1 || rc=$?
check 'without root: exit 1' test "${rc}" -eq 1
check 'without root: request file and rules untouched' test "$(state)$(wc -l <"${FAKE_UFW}/rules")" == 'bootstrap-ufw-remove.requested 11'
check 'without root: ufw is not called' test ! -e "${FAKE_UFW}/calls"

seed
mv "${work}/bin/ufw" "${work}/ufw.away"
check 'a host without ufw counts as success' bash "${work}/helper.sh"
check 'a host without ufw: request file is cleared' test "$(state)" == 'bootstrap.closed '

# firewalld: one file per set of rules, "ZONE|KIND|VALUE". The helper finds only it now.
cat >"${work}/bin/firewall-cmd" <<'FAKE'
#!/usr/bin/env bash
set -euo pipefail
set="${FAKE_UFW}/now"
[[ "${0##*/}" != firewall-offline-cmd ]] || set="${FAKE_UFW}/saved"
printf '%s %s\n' "${0##*/}" "$*" >>"${FAKE_UFW}/calls"
[[ "${1:-}" != --permanent ]] || { set="${FAKE_UFW}/saved"; shift; }
case "$1" in
  --state) [[ ! -e "${FAKE_UFW}/inactive" ]] ;;
  --list-all-zones)
    for zone in public work; do
      printf '%s\n  target: default\n  ports: %s\n  source-ports: 8989/tcp\n  rich rules: \n' "${zone}" "$(awk -F'|' -v z="${zone}" '$1 == z && $2 == "port" { printf "%s ", $3 }' "${set}")"
      awk -F'|' -v z="${zone}" '$1 == z && $2 == "rule" { print "\t" $3 }' "${set}"
    done
    ;;
  --zone=*)
    [[ ! -e "${FAKE_UFW}/delete-fails" ]] || exit 1
    value="${2#*=}" zone="${1#*=}"
    [[ -e "${FAKE_UFW}/keeps" ]] || { awk -F'|' -v z="${zone}" -v v="${value}" '!($1 == z && $3 == v)' "${set}" >"${set}.next"; mv "${set}.next" "${set}"; }
    ;;
  *) exit 2 ;;
esac
FAKE
chmod +x "${work}/bin/firewall-cmd"
cp "${work}/bin/firewall-cmd" "${work}/bin/firewall-offline-cmd"
seed_firewalld() {
  rm -rf "${FAKE_UFW:?}"/* "${work}/state"/*
  tee "${FAKE_UFW}/now" >"${FAKE_UFW}/saved" <<'RULES'
public|port|18989/tcp
public|port|8989/tcp
work|port|8989/udp
public|rule|rule priority="8989" family="ipv4" source address="198.51.100.2" port port="8989" protocol="tcp" accept
work|rule|rule family="ipv6" source address="2001:db8::8989" port port="8989" protocol="tcp" accept
work|rule|rule family="ipv4" source address="10.0.0.0/8" source-port port="8989" protocol="tcp" accept
work|rule|rule family="ipv4" source address="10.0.0.0/8" port port="443" protocol="tcp" accept
RULES
  : >"${work}/state/bootstrap-ufw-remove.requested"
}
left='public|port|18989/tcp work|rule|rule family="ipv4" source address="10.0.0.0/8" source-port port="8989" protocol="tcp" accept work|rule|rule family="ipv4" source address="10.0.0.0/8" port port="443" protocol="tcp" accept '
rules_of() { tr '\n' ' ' <"${FAKE_UFW}/$1"; }

for source in canonical install.sh uninstall.sh; do
  prepare "${source}"
  seed_firewalld
  bash "${work}/helper.sh" >/dev/null 2>&1 || true
  check "${source}: firewalld loses exactly the 8989 rules, running and saved" test "$(rules_of now)$(rules_of saved)$(state)" == "${left}${left}bootstrap.closed "
done
prepare canonical
seed_firewalld
: >"${FAKE_UFW}/inactive"
bash "${work}/helper.sh" >/dev/null 2>&1 || true
check 'stopped firewalld: the saved 8989 rules are gone' test "$(rules_of saved)$(state)" == "${left}bootstrap.closed "
for trouble in delete-fails keeps; do
  seed_firewalld
  : >"${FAKE_UFW}/${trouble}"
  rc=0
  bash "${work}/helper.sh" >/dev/null 2>&1 || rc=$?
  check "firewalld with a rule that stays is a failure (${trouble})" test "${rc}:$(state)" == '1:bootstrap-ufw-remove.failed '
done

printf 'ufw_helper_failures=%s\n' "${failures}"
[[ "${failures}" -eq 0 ]]
