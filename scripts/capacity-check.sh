#!/usr/bin/env bash
# 500 databases and 5,000 Redis users in a real PostgreSQL and a real Redis, and how long the
# console then takes for its answers (docs/PRD.md, NFR-002 and NFR-003).
# Needs Docker and Go. About a minute, and 1.5 GB of memory.
#   scripts/capacity-check.sh
set -euo pipefail

cd "$(dirname "$0")/.."
name="${REDGRES_CAPACITY_NAME:-redgres-capacity-check}"
work="$(mktemp -d)"
clean() {
  docker rm -f -v "${name}-postgres" "${name}-redis" >/dev/null 2>&1 || true
  rm -rf "${work}"
}
trap clean EXIT
trap 'exit 130' INT TERM

# The images that the documents pin, the newest series of each.
image() { grep -m1 -oE "^$1:[0-9.]+@sha256:[0-9a-f]{64}$" docs/COMPATIBILITY.md; }
postgres="$(image postgres)" redis="$(image redis)"
password=disposable
printf '%s\n' "${password}" >"${work}/postgres.pass"
docker run -d --name "${name}-postgres" -p 127.0.0.1::5432 -e POSTGRES_PASSWORD="${password}" "${postgres}" >/dev/null
# With a file for its users, as the installer makes it.
docker run -d --name "${name}-redis" -p 127.0.0.1::6379 "${redis}" sh -c 'touch /data/users.acl && exec redis-server --aclfile /data/users.acl' >/dev/null
for _ in $(seq 120); do
  ! docker exec "${name}-postgres" pg_isready -q -h 127.0.0.1 -U postgres || break
  sleep 0.5
done
port="$(docker port "${name}-postgres" 5432/tcp)"
printf 'redis://%s\n' "$(docker port "${name}-redis" 6379/tcp)" >"${work}/redis.url"

echo "== ${postgres%@*} and ${redis%@*}"
REDGRES_TEST_CAPACITY=1 REDGRES_TEST_POSTGRES_HOST=127.0.0.1 REDGRES_TEST_POSTGRES_PORT="${port##*:}" \
  REDGRES_TEST_POSTGRES_PASSWORD_FILE="${work}/postgres.pass" REDGRES_TEST_POSTGRES_EXPECTED_MAJOR="$(grep -oE '[0-9]+' <<<"${postgres}" | sed -n 1p)" \
  REDGRES_TEST_REDIS_URL_FILE="${work}/redis.url" REDGRES_TEST_REDIS_EXPECTED_SERIES="$(cut -d: -f2 <<<"${redis%.*@*}")" \
  go test -count=1 -timeout 10m -v -run '^TestLiveCapacity$' ./integration | tee "${work}/out"
# A check that skips proves nothing.
! grep -q -- '--- SKIP' "${work}/out"
