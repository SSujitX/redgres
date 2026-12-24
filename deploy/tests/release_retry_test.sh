#!/usr/bin/env bash
# Retry, no-op, repair, and rollback safety of `deploy/install.sh update`.
# Uses the real dispatcher with REDGRES_OPT_ROOT and a health URL that points at
# a file, so health can be switched on and off without a service.
set -euo pipefail
# Only curl can ask a file for its health.
[[ -x /usr/bin/curl ]] || { echo 'this test needs /usr/bin/curl'; exit 1; }

repo="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
base="${HOME:-${repo}}"
work="$(mktemp -d "${base}/redgres-retry-test.XXXXXX")"
trap 'rm -rf -- "${work}"' EXIT
failures=0
check() { local name="$1"; shift; if "$@"; then printf 'ok - %s\n' "${name}"; else printf 'not ok - %s\n   %s\n' "${name}" "${out:-}"; failures=$((failures + 1)); fi; }

archive() { # VERSION CONTENT NAME
  local stage="${work}/stage-$3" dir="${work}/$3"
  mkdir -p "${stage}/installer" "${dir}"
  printf '#!/bin/sh\necho %s\n' "$2" >"${stage}/redgres"
  chmod 755 "${stage}/redgres"
  printf '%s\n' "$1" >"${stage}/VERSION"
  printf '#!/bin/sh\n' >"${stage}/installer/install.sh"
  tar -C "${stage}" -czf "${dir}/redgres_$1_linux_amd64.tar.gz" redgres VERSION installer
  (cd "${dir}" && sha256sum "redgres_$1_linux_amd64.tar.gz" >SHA256SUMS)
}
opt="${work}/opt"
health="${work}/healthy"
update() { # ARCHIVE_NAME VERSION [flags]
  local name="$1" version="$2"
  shift 2
  rc=0
  out="$(REDGRES_OPT_ROOT="${opt}" REDGRES_UNIT_PATH="${work}/redgres.service" REDGRES_HEALTHZ_URL="file://${health}" \
    /bin/bash -p "${repo}/deploy/install.sh" update --non-interactive "$@" \
    --release "${work}/${name}/redgres_${version}_linux_amd64.tar.gz" 2>&1)" || rc=$?
}
current() { basename "$(readlink -f "${opt}/current")"; }
runs() { "${opt}/current/redgres" 2>/dev/null; }
sed_probe() { sed -i 's/for ((i = 0; i < ${1:-30}; i++)); do/for ((i = 0; i < 1; i++)); do/; s/for i in 1 2 3 4 5 6 7 8 9 10; do/for i in 1; do/' "$1"; }

# A private copy of the installer whose health gate tries once, to keep this fast.
cp -r "${repo}/deploy" "${work}/deploy"
chmod -R go-w "${work}/deploy"
sed_probe "${work}/deploy/lib/release.sh"
sed -i "s|^  redgres_log 'health_gate: GET .*failed'\$|  [[ ! -e '${work}/gone' ]] \|\| . '${work}/gone'\n&|" "${work}/deploy/lib/release.sh"
grep -q "gone'$" "${work}/deploy/lib/release.sh"
repo="${work}"

archive 1.0.0 one v1
archive 1.1.0 two v2
archive 1.1.0 two-rebuilt v2b
echo ok >"${health}"

update v1 1.0.0
check 'first install applies' test "${rc}:$(current):$(runs)" == '0:1.0.0:one'

rm -f "${health}"
# The new release is unhealthy; the running one is what the restore must return to.
update v2 1.1.0
check 'an unhealthy update fails' test "${rc}" -eq 1
check 'an unhealthy update goes back to the previous release' test "$(current):$(runs)" == '1.0.0:one'

echo ok >"${health}"
update v2 1.1.0
check 'the same update can be retried after a failure' test "${rc}:$(current):$(runs)" == '0:1.1.0:two'
check 'the previous release is still there for rollback' test -x "${opt}/releases/1.0.0/redgres"

before="$(stat -c '%i %Y' "${opt}/releases/1.1.0/redgres")"
update v2 1.1.0
check 'updating to the running version succeeds and says so' test "${rc}:${out##*result=}" == '0:unchanged'
check 'updating to the running version changes nothing' test "$(stat -c '%i %Y' "${opt}/releases/1.1.0/redgres")" == "${before}"

update v2b 1.1.0
check 'a different build of the running version is not installed silently' test "${rc}:$(runs)" == '1:two'
case "${out}" in *--repair*) check 'and the message names --repair' true ;; *) check 'and the message names --repair' false ;; esac

update v2b 1.1.0 --repair
check '--repair reinstalls the running version' test "${rc}:$(current):$(runs)" == '0:1.1.0:two-rebuilt'
check '--repair leaves no extra directories' test "$(find "${opt}/releases" -mindepth 1 -maxdepth 1 -printf '%f\n' | sort | tr '\n' ' ')" == '1.0.0 1.1.0 '

# The terminal is gone when the health check has failed. Writing to it is an error then, and
# writing to a pipe that nobody reads is a signal.
for how in terminal pipe; do
  archive 1.1.1 never "gone-${how}"
  echo 'exec >/dev/full 2>&1' >"${work}/gone"
  if [[ "${how}" == pipe ]]; then
    mkfifo "${work}/pipe"
    echo "exec 9<>'${work}/pipe' 8>'${work}/pipe'; exec 9>&- >&8 2>&8" >"${work}/gone"
  fi
  rm -f "${health}"
  update "gone-${how}" 1.1.1
  rm -rf -- "${work}/gone" "${opt}/releases/1.1.1"
  check "an update without its ${how} goes back to the previous release" test "$((rc != 0)):$(current):$(runs)" == '1:1.1.0:two-rebuilt'
done

rm -f "${health}"
update v2 1.1.0 --repair
check 'a failed repair puts the running build back' test "${rc}:$(current):$(runs)" == '1:1.1.0:two-rebuilt'
check 'a failed repair leaves no extra directories' test "$(find "${opt}/releases" -mindepth 1 -maxdepth 1 -printf '%f\n' | sort | tr '\n' ' ')" == '1.0.0 1.1.0 '

echo ok >"${health}"
# Another build of a version that already ran and may be a rollback target.
mkdir -p "${opt}/releases/1.0.0/.rollback-runtime"
archive 1.0.0 one-rebuilt v1b
update v1b 1.0.0
check 'a former release is never deleted when its version is reinstalled' test "${rc}:$(runs):$(cat "${opt}"/releases/1.0.0.replaced.*/redgres | tail -n1)" == '0:one-rebuilt:echo one'

archive 1.2.0 three v3
archive 1.3.0 four v4
update v3 1.2.0
update v4 1.3.0
check 'updates keep the running release and two before it' test "${rc}:$(current):$(find "${opt}/releases" -mindepth 1 -maxdepth 1 -printf '%f\n' | wc -l)" == '0:1.3.0:3'
check 'one of them is the release a rollback goes to' test -x "${opt}/releases/1.2.0/redgres"
case "${out}" in *'old releases: removed '*) check 'and the update names what it removed' true ;; *) check 'and the update names what it removed' false ;; esac

check 'the packaged installer is kept with the release' test -x "${opt}/current/installer/install.sh"

printf 'release_retry_failures=%s\n' "${failures}"
[[ "${failures}" -eq 0 ]]
