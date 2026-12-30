#!/usr/bin/env bash
# For the tests that change the packages of their system, or empty the memory of its files:
#   CGO_ENABLED=0 go test -exec "bash $PWD/scripts/test-in-container.sh debian:13" -run TestRealApt ./internal/carejob
# "go test" builds them here, and they run in a container of that image, which is gone afterwards.
set -euo pipefail
image="$1" program="$2"
shift 2
exec docker run --rm --privileged -e REDGRES_REAL_APT=1 -v "${program}:/test:ro" "${image}" /test "$@"
