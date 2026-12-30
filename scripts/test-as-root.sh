#!/usr/bin/env bash
# For the tests that need root: go test -exec "bash $PWD/scripts/test-as-root.sh" ./...
# "go test" builds as the user who runs it, and only the tests themselves are root.
# Only for a machine that nobody needs afterwards: one of them makes the account redgres.
set -euo pipefail
program="$1"
# The folder of "go test" is closed to everybody else, and some tests start their own program
# again as the account of the service.
chmod go+x "${program%/*}" "${program%/*/*}"
# The sudo of newer systems does not know -E.
mapfile -d '' -t environment < <(env -0)
exec sudo env "${environment[@]}" "$@"
