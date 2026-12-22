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
    -e "s#/var/lib/redgres#${work}/state#g" \
    -e 's#"${EUID}" -ne 0#"${TEST_UID:-0}" -ne 0#' <(helper_from "$1") >"${work}/helper.sh"
}

for source in canonical install.sh upgrade.sh install-dev.sh scripts/install-summary.sh uninstall.sh; do
  prepare "${source}"
  seed
  rc=0
  bash "${work}/helper.sh" >/dev/null 2>&1 || rc=$?
  if [[ "${rc}" -eq 0 && "$(remaining)" == "${kept}" && -z "$(state)" ]]; then
    ok "${source}: active ufw loses exactly the 8989 rules and the request file"
  else
    bad "${source}: active ufw (rc=${rc} left='$(remaining)' state='$(state)')"
  fi
done

prepare canonical
seed
sed -i '/#v6$/d' "${FAKE_UFW}/rules"
: >"${FAKE_UFW}/inactive"
: >"${work}/state/bootstrap-ufw-remove.failed"
check 'inactive ufw: helper succeeds' bash "${work}/helper.sh"
check 'inactive ufw: saved 8989 rules are gone, others stay' test "$(remaining)" == '18989/tcp 22/tcp 443/tcp 53/udp 80,8989/tcp '
check 'success also clears an old .failed file' test -z "$(state)"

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
check 'a host without ufw: request file is cleared' test -z "$(state)"

printf 'ufw_helper_failures=%s\n' "${failures}"
[[ "${failures}" -eq 0 ]]
