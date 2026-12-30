#!/usr/bin/env bash
# Real programs with their real libraries (integration/libraries) against each series of Redis,
# as users that Redgres made: BullMQ, Celery, django-redis, Laravel with Horizon, Rails, Sidekiq,
# and WordPress with Redis Object Cache.
# Needs Docker and Go. The first run builds the programs, which takes some minutes.
#   scripts/redis-libraries-check.sh [regular expression for the names]
set -euo pipefail

cd "$(dirname "$0")/.."
name="${REDGRES_LIBRARIES_NAME:-redgres-libraries-check}"
only="${1:-.}"
work="$(mktemp -d)"
clean() {
  docker rm -f -v "${name}-redis" "${name}-mariadb" >/dev/null 2>&1 || true
  docker network rm "${name}" >/dev/null 2>&1 || true
  rm -rf "${work}"
}
trap clean EXIT
trap 'exit 130' INT TERM

docker network create "${name}" >/dev/null
failed=0
# The images that the documents pin.
for image in $(grep -oE '^redis:[0-9.]+@sha256:[0-9a-f]{64}$' docs/COMPATIBILITY.md); do
  echo "== ${image%@*}"
  docker run -d --name "${name}-redis" --network "${name}" --network-alias redgres-redis -p 127.0.0.1::6379 "${image}" >/dev/null
  printf 'redis://%s\n' "$(docker port "${name}-redis" 6379/tcp)" >"${work}/redis.url"
  for _ in $(seq 50); do
    [[ "$(docker exec "${name}-redis" redis-cli ping 2>/dev/null)" != PONG ]] || break
    sleep 0.2
  done
  REDGRES_TEST_REDIS_URL_FILE="${work}/redis.url" REDGRES_TEST_REDIS_EXPECTED_SERIES="$(cut -d: -f2 <<<"${image%.*@*}")" REDGRES_TEST_LIBRARIES_NETWORK="${name}" \
    go test -count=1 -timeout 12m -v -run "^TestLiveRedisLibraries$/${only}" ./integration >"${work}/out" 2>&1 || failed=1
  grep -v '^{' "${work}/out"
  # A check that skips proves nothing.
  if grep -q -- '--- SKIP' "${work}/out"; then failed=1; fi
  docker rm -f -v "${name}-redis" >/dev/null
done
[[ "${failed}" == 0 ]]
echo 'All of it worked.'
