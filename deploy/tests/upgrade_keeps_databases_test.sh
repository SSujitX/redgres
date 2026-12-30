#!/usr/bin/env bash
# An update of Redgres must not touch PostgreSQL, PgBouncer or Redis. This proves it on an
# installed server: the same processes and the same container before and after, connections
# that stay open, and the same rows, keys, roles and settings. Three times: with a new
# version that does not start, with the real one, and on the way back by hand.
#
#   upgrade_keeps_databases_test.sh --throwaway NEW_RELEASE.tar.gz
#
# As root, on a server that may be thrown away, with a full installation of the former
# release (docs/TESTING.md). SHA256SUMS has to lie beside the archive.
set -Eeuo pipefail

[[ $# -eq 2 && "$1" == '--throwaway' && -f "$2" && "$(id -u)" -eq 0 ]] || { sed -n '2,12s/^# \{0,1\}//p' "$0" >&2; exit 2; }
new="$(readlink -f "$2")"
opt=/opt/redgres
db=redgres_upgrade_proof
umask 077
work="$(mktemp -d /root/upgrade-proof.XXXXXX)"
failures=0
helpers=()

check() { # NAME GOT WANTED
  if [[ "$2" == "$3" ]]; then printf 'ok - %s\n' "$1"; else printf 'not ok - %s\n   got:  %s\n   want: %s\n' "$1" "${2:0:400}" "${3:0:400}"; failures=$((failures + 1)); fi
}
sql() { runuser -u postgres -- psql -XAtq -v ON_ERROR_STOP=1 -d "${2:-postgres}" -c "$1"; }
current() { basename "$(readlink -f "${opt}/current")"; }
redis_password="$(cat /etc/redgres/redis.pass)"
redis() { printf 'AUTH %s\n%s\n' "${redis_password}" "$1" | docker exec -i redgres-redis redis-cli --no-auth-warning | tail -n +2; }

finish() {
  rm -f "${work}/beat"
  for pid in "${helpers[@]}"; do kill "${pid}" 2>/dev/null || true; done
  wait 2>/dev/null || true
  sql "drop database if exists ${db} with (force)" >/dev/null 2>&1 || true
  redis 'DEL proof:text proof:hash proof:list proof:ttl proof:beat' >/dev/null 2>&1 || true
  rm -rf -- "${work}"
}
trap finish EXIT
trap 'echo "the test itself stopped at line ${LINENO}" >&2' ERR

# ---------------------------------------------------------------- What must stay the same

services() {
  local unit
  sql 'select pg_postmaster_start_time(), (select system_identifier from pg_control_system())'
  for unit in $(systemctl list-units --plain --no-legend 'postgresql*.service' 'pgbouncer*.service' docker.service containerd.service | awk '{print $1}'); do
    printf '%s %s\n' "${unit}" "$(systemctl show -p MainPID,ActiveEnterTimestampMonotonic,NRestarts --value "${unit}" | tr '\n' ' ')"
  done
  docker inspect -f 'redis {{.Id}} {{.State.StartedAt}} {{.State.Pid}} {{.RestartCount}}' redgres-redis
  redis 'INFO server' | tr -d '\r' | grep '^run_id:'
}

# Newer versions of pg_dump put a random word on two lines. The table that is written meanwhile is left out.
rows() {
  local name
  for name in $(sql "select datname from pg_database where datallowconn order by 1"); do
    printf '%s %s\n' "${name}" "$(runuser -u postgres -- pg_dump --exclude-table-data=beat -d "${name}" | grep -v '^\\\(un\)\{0,1\}restrict ' | sha256sum | cut -c1-32)"
  done
  runuser -u postgres -- pg_dumpall --globals-only | grep -v '^\\\(un\)\{0,1\}restrict ' | sha256sum
}

keys() {
  redis 'GET proof:text'
  redis 'HGETALL proof:hash'
  redis 'LRANGE proof:list 0 -1' | sha256sum
  redis 'EXPIRETIME proof:ttl'
  # Only names. The count that is written meanwhile is left out.
  redis 'KEYS *' | grep -vx 'proof:beat' | sort | sha256sum
  redis 'ACL LIST' | sha256sum
}

settings() {
  local file
  # Not every system has all of these places. The lines with which PgBouncer asks for passwords
  # over the socket are new for a server of 1.6.2 or older (ADR-003).
  { find /etc/postgresql /etc/pgbouncer /var/lib/pgsql/*/data/*.conf /etc/redgres/postgres.pass /etc/redgres/redis.pass /etc/redgres/redis.url \
    -type f 2>/dev/null || true; } | sort | while read -r file; do
    printf '%s %s\n' "$(sed -e '/^[#;] For Redgres: here PgBouncer asks/d' -e '/^local postgres redgres_admin scram-sha-256$/d' \
      -e '/^redgres-lookup = /d' -e 's/^auth_dbname = redgres-lookup$/auth_dbname = postgres/' "${file}" | sha256sum)" "${file}"
  done
}

# An update may add a line of its own to this file. It must not change or remove one.
own_settings() { grep -v '^#' /etc/redgres/redgres.env | sort; }

# ------------------------------------------------------- Connections that stay open meanwhile

open_line() { # NAME COMMAND...: a program that reads from and writes to pipes
  local name="$1" to from
  shift
  mkfifo "${work}/${name}.in" "${work}/${name}.out"
  "$@" <"${work}/${name}.in" >"${work}/${name}.out" 2>"${work}/${name}.err" &
  helpers+=("$!")
  exec {to}>"${work}/${name}.in" {from}<"${work}/${name}.out"
  printf -v "${name}_to" '%s' "${to}"
  printf -v "${name}_from" '%s' "${from}"
}
ask() { # NAME QUESTION
  local to="$1_to" from="$1_from" answer='no answer'
  printf '%s\n' "$2" >&"${!to}" 2>/dev/null || true
  read -r -t 20 answer <&"${!from}" || true
  printf '%s' "${answer%$'\r'}"
}
connections() {
  printf 'direct %s\n' "$(ask direct 'select pg_backend_pid(), backend_start from pg_stat_activity where pid = pg_backend_pid();')"
  printf 'pooled %s\n' "$(ask pooled "select 'answers';")"
  printf 'redis %s\n' "$(ask cache 'CLIENT ID')"
}

# One row and one count every tenth of a second, over two connections that are never made again.
start_beat() {
  : >"${work}/beat"
  (
    while [[ -e "${work}/beat" ]]; do
      printf 'insert into beat default values;\n'
      sleep 0.1
    done | PGOPTIONS='-c synchronous_commit=on' runuser -u postgres -- psql -Xq -v ON_ERROR_STOP=1 -d "${db}" >"${work}/beat.sql" 2>&1
    echo "${PIPESTATUS[1]}" >"${work}/beat.rc"
  ) &
  beat_pid="$!"
  (
    { printf 'AUTH %s\n' "${redis_password}"; while [[ -e "${work}/beat" ]]; do printf 'INCR proof:beat\n'; sleep 0.1; done; } |
      docker exec -i redgres-redis redis-cli --no-auth-warning >"${work}/beat.redis" 2>&1
    echo "${PIPESTATUS[1]}" >"${work}/beat.redis.rc"
  ) &
  beat_redis_pid="$!"
}
stop_beat() { # NAME
  local rows gap
  rm -f "${work}/beat"
  wait "${beat_pid}" "${beat_redis_pid}" || true
  check "$1: a program that wrote all the time lost no connection to PostgreSQL" "$(cat "${work}/beat.rc") $(cat "${work}/beat.sql")" '0 '
  check "$1: and none to Redis" "$(cat "${work}/beat.redis.rc") $(grep -vc '^[0-9]*$\|^OK$' "${work}/beat.redis" || true)" '0 0'
  rows="$(sql 'select count(*) from beat' "${db}")"
  gap="$(sql "select coalesce(round(extract(epoch from max(gap))::numeric, 2), 0) from (select at - lag(at) over (order by at) as gap from beat) g" "${db}")"
  check "$1: it wrote the whole time" "$([[ "${rows}" -ge 10 ]] && echo yes)" yes
  printf '   %s rows, the longest wait between two of them %s s\n' "${rows}" "${gap}"
  sql 'truncate beat' "${db}"
}

# ------------------------------------------------------------------------------- The runs

release() { # DIRECTORY VERSION: an archive of what lies in the directory
  local file="${work}/$2/redgres_$2_linux_amd64.tar.gz"
  mkdir -p "${work}/$2"
  tar -C "$1" --owner=0 --group=0 -czf "${file}" redgres VERSION installer
  (cd "${work}/$2" && sha256sum "${file##*/}" >SHA256SUMS)
  printf '%s' "${file}"
}
remember() {
  services >"${work}/services"
  rows >"${work}/rows"
  keys >"${work}/keys"
  settings >"${work}/settings"
  own_settings >"${work}/own"
  connections >"${work}/connections"
}
compare() { # NAME
  check "$1: PostgreSQL, PgBouncer, Docker and Redis run since before, in the same processes" "$(services)" "$(cat "${work}/services")"
  check "$1: the connections from before still answer" "$(connections)" "$(cat "${work}/connections")"
  check "$1: the same rows and roles in every database" "$(rows)" "$(cat "${work}/rows")"
  check "$1: the same keys and ACL users in Redis" "$(keys)" "$(cat "${work}/keys")"
  check "$1: the same settings and passwords of PostgreSQL, PgBouncer and Redis" "$(settings)" "$(cat "${work}/settings")"
  check "$1: no line of redgres.env was changed or removed" "$(comm -13 <(own_settings) "${work}/own")" ''
}
run() { # INSTALLER ARGS...
  local rc=0 from="${EPOCHSECONDS}"
  /bin/bash -p "$@" >"${work}/run.log" 2>&1 || rc=$?
  took=$((EPOCHSECONDS - from))
  return "${rc}"
}

former="$(current)"
mkdir "${work}/new"
tar -C "${work}/new" --no-same-owner -xzf "${new}"
version="$(tr -d '[:space:]' <"${work}/new/VERSION")"
[[ "${former}" != "${version}" ]] || { echo "${version} is installed already; the test begins with the former release" >&2; exit 2; }
installer="${work}/new/installer/install.sh"

sql "create database ${db}"
sql "create table kept as select g as id, md5(g::text) as text from generate_series(1, 50000) g; create table beat (at timestamptz not null default clock_timestamp())" "${db}"
redis $'SET proof:text "a value"\nHSET proof:hash a 1 b 2\nRPUSH proof:list 3 2 1\nSET proof:ttl x EX 86400' >/dev/null
pooler=(env "PGPASSWORD=$(cat /etc/redgres/postgres.pass)" psql -XAtq -h 127.0.0.1 -p 6432 -U redgres_admin -d postgres)
open_line direct runuser -u postgres -- psql -XAtq -d "${db}"
open_line pooled "${pooler[@]}"
open_line cache docker exec -i redgres-redis redis-cli --no-auth-warning
check 'the connection to Redis is signed in' "$(ask cache "AUTH ${redis_password}")" OK
remember
check 'all three connections are open' "$(grep -c 'no answer' "${work}/connections" || true)" 0
printf '   from %s to %s\n' "${former}" "${version}"

# A version that cannot serve. Everything else of it works, so the update gets as far as it can.
cp -r "${work}/new" "${work}/broken"
printf '99.0.0\n' >"${work}/broken/VERSION"
mv "${work}/broken/redgres" "${work}/program"
cat >"${work}/broken/redgres" <<EOF
#!/bin/sh
[ "\$1" != serve ] || { echo 'this version is broken on purpose' >&2; exit 1; }
exec ${opt}/releases/${former}/redgres "\$@"
EOF
chmod 755 "${work}/broken/redgres"
broken="$(release "${work}/broken" 99.0.0)"
start_beat
rc=0
run "${installer}" update --non-interactive --release "${broken}" || rc=$?
check 'broken version: the update fails' "$([[ "${rc}" -ne 0 ]] && echo yes)" yes
check 'broken version: the former release runs again' "$(current) $(systemctl is-active redgres.service)" "${former} active"
printf '   it took %s s\n' "${took}"
stop_beat 'broken version'
compare 'broken version'

start_beat
rc=0
run "${installer}" update --non-interactive --release "${new}" || rc=$?
[[ "${rc}" -eq 0 ]] || tail -n 30 "${work}/run.log"
check 'new version: the update works' "${rc} $(current) $(systemctl is-active redgres.service)" "0 ${version} active"
printf '   it took %s s\n' "${took}"
stop_beat 'new version'
compare 'new version'

start_beat
rc=0
run "$(readlink -f "${opt}/current")/installer/install.sh" rollback --non-interactive --to "${former}" || rc=$?
[[ "${rc}" -eq 0 ]] || tail -n 30 "${work}/run.log"
check 'the way back: it works' "${rc} $(current) $(systemctl is-active redgres.service)" "0 ${former} active"
stop_beat 'the way back'
compare 'the way back'

printf 'upgrade_databases_failures=%s\n' "${failures}"
[[ "${failures}" -eq 0 ]] || exit 1
