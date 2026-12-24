#!/usr/bin/env bash
# What the owner sees of upgrade.sh in a terminal, and what a program gets that reads it: the
# real script with every path below a temporary root, a pretend GitHub, and releases whose
# installer only prints and switches the version. The cases are in upgrade_screen_test.py.
# REDGRES_TEST_SCREENS is a folder for the screens as pages.
set -euo pipefail

repo="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
# Root unpacks only where nobody else can write, so not in /tmp.
base="${HOME:-${repo}}"
[[ "${EUID}" -ne 0 ]] || base=/var/lib
work="$(mktemp -d "${base}/redgres-upgrade-test.XXXXXX")"
trap 'rm -rf -- "${work}"' EXIT
command -v python3 >/dev/null || { echo 'upgrade_screen_test.sh needs python3' >&2; exit 1; }
python3 "${repo}/deploy/tests/upgrade_screen_test.py" "${work}" "${repo}" ${REDGRES_TEST_SCREENS:+"${REDGRES_TEST_SCREENS}"}
