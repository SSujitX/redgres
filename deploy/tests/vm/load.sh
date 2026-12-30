#!/usr/bin/env bash
# The load of ADR-033 on the PostgreSQL and the PgBouncer of a finished installation, as root:
# 20 websites with 40 clients each ask at the same time, one more comes late, and the console
# gets in when the websites have used up what is theirs. And one website that takes what it can
# get leaves the others their part. Makes databases, so never on a server
# that has any. usage: load.sh [SECONDS]
# Prints one line "ok ..." or "not ok ..." for each check, and never a password.
set -uo pipefail
# They have to work for longer than it takes until the last one is in.
seconds="${1:-40}"
sites=20 clients=40
work="$(mktemp -d)"
trap 'rm -rf -- "${work}"' EXIT
# shellcheck disable=SC2012
PATH="${PATH}:$(ls -d /usr/lib/postgresql/*/bin /usr/pgsql-*/bin 2>/dev/null | tail -n 1)"
export PATH PGSSLMODE=require PGCONNECT_TIMEOUT=60
PGPASSWORD="$(head -c 18 /dev/urandom | base64 | tr -d '+/=')"
export PGPASSWORD

is() {
  if [[ "$3" == "$2" ]]; then echo "ok     $1"; else echo "not ok $1: $(head -c 600 <<<"$3" | tr '\n' ' ')"; fi
}

root_sql() {
  runuser -u postgres -- psql -XAtq -d "${2:-postgres}" -v ON_ERROR_STOP=1 -c "$1" 2>&1
}

# As the console, which can sign in only with its own password.
console_sql() {
  PGPASSWORD="$(cat /etc/redgres/postgres.pass)" psql -XAtq -h 127.0.0.1 -p "${2:-5432}" -U redgres_admin -d "${3:-postgres}" -c "$1" 2>&1
}

name() { printf 'load_%02d' "$1"; }

for i in $(seq $((sites + 1))); do
  site="$(name "${i}")"
  # A password in the arguments of a program would be seen by everyone here.
  runuser -u postgres -- psql -Xq -d postgres -v ON_ERROR_STOP=1 >>"${work}/make" 2>&1 <<SQL || { echo "not ok make the databases: $(tail -n 2 "${work}/make")"; exit 1; }
CREATE ROLE ${site} LOGIN CONNECTION LIMIT 20 PASSWORD '${PGPASSWORD}';
CREATE DATABASE ${site} OWNER ${site};
\connect ${site}
SET ROLE ${site};
CREATE TABLE visits (id int PRIMARY KEY, count int NOT NULL);
INSERT INTO visits SELECT i, 0 FROM generate_series(1, 1000) i;
SQL
done
echo "       PostgreSQL takes $(root_sql 'SHOW max_connections'), $(root_sql 'SHOW reserved_connections') of them for the console; $(nproc) processors"

# A page of a website: two questions and a change in one transaction, with a pause in it.
cat >"${work}/page.sql" <<'SQL'
\set id random(1, 1000)
BEGIN;
SELECT count FROM visits WHERE id = :id;
SELECT pg_sleep(0.005);
UPDATE visits SET count = count + 1 WHERE id = :id;
COMMIT;
SQL
# One thread for each client: pgbench waits with the whole thread while it prepares a statement,
# so the clients of one thread would wait for a connection that another of them holds.
began="$(date +%s%3N)"
for i in $(seq "${sites}"); do
  pgbench -n -h 127.0.0.1 -p 6432 -U "$(name "${i}")" -c "${clients}" -j "${clients}" -T "${seconds}" -M prepared -f "${work}/page.sql" "$(name "${i}")" >"${work}/out.${i}" 2>&1 &
done
# PgBouncer lets one after the other in, with one processor: each sign-in is some milliseconds of
# work for it, and as much for pgbench, which has to share the processors with it here.
seen=0 after=never
while (($(date +%s%3N) - began < (seconds - 5) * 1000)); do
  now="$(console_sql 'SHOW CLIENTS' 6432 pgbouncer | grep -c '|load_')"
  ((now <= seen)) || seen="${now}"
  if ((seen >= sites * clients)); then after="$(($(date +%s%3N) - began)) ms"; break; fi
  sleep 0.5
done
late="$(psql -XAtq -h 127.0.0.1 -p 6432 -U "$(name 21)" -d "$(name 21)" -c 'SELECT sum(count) FROM visits' 2>&1)"
console="$(console_sql 'SELECT current_user')"
open="$(root_sql "SELECT count(*) FROM pg_stat_activity WHERE usename LIKE 'load\_%'")"
most="$(root_sql "SELECT max(n) FROM (SELECT count(*) AS n FROM pg_stat_activity WHERE usename LIKE 'load\_%' GROUP BY usename) x")"
wait
failed='' pages=0
for i in $(seq "${sites}"); do
  one="$(sed -n 's/^number of transactions actually processed: \([0-9]*\).*/\1/p' "${work}/out.${i}")"
  grep -q '^number of failed transactions: 0 ' "${work}/out.${i}" && [[ "${one:-0}" -gt 0 ]] && ! grep -qiE 'error|aborted' "${work}/out.${i}" ||
    failed+="$(name "${i}"): $(grep -iE 'error|aborted|fatal' "${work}/out.${i}" | head -n 1) "
  pages=$((pages + ${one:-0}))
done
is "${sites} websites with ${clients} clients each: every request was answered" '' "${failed}"
echo "       ${pages} pages in ${seconds} s; ${seen} clients at PgBouncer, ${open} connections to PostgreSQL, ${most} at most for one website"
is 'all of them were connected at the same time' yes "$([[ "${seen}" -ge $((sites * clients)) ]] && echo yes || echo "${seen}")"
echo "       after ${after}; they all began to sign in at the same moment"
is 'a website that comes late gets its answer' 0 "${late}"
is 'the console signs in meanwhile' redgres_admin "${console}"

# PgBouncer asks for the passwords of all clients in the database postgres, and every website may work there, too.
for _ in 1 2; do
  psql -XAtq -h 127.0.0.1 -p 6432 -U "$(name 1)" -d postgres -c 'SELECT pg_sleep(20)' >/dev/null 2>"${work}/holds" &
done
sleep 3
is 'two long queries of one website in the database postgres are running' 2 "$(root_sql "SELECT count(*) FROM pg_stat_activity WHERE usename = '$(name 1)' AND datname = 'postgres' AND state = 'active'")"
is 'and another website still signs in' 1 "$(psql -XAtq -h 127.0.0.1 -p 6432 -U "$(name 2)" -d "$(name 2)" -c 'SELECT 1' 2>&1)"
# 250 clients in each of two databases, which do nothing. These let every user in, as postgres does.
echo '\sleep 60 s' >"${work}/idle.sql"
idle=()
for database in "$(name 1)" "$(name 3)"; do
  pgbench -n -h 127.0.0.1 -p 6432 -U "$(name 1)" -c 250 -t 1 -f "${work}/idle.sql" "${database}" >"${work}/many.${database}" 2>&1 &
  idle+=($!)
done
for _ in $(seq 45); do
  ! grep -q max_user_client_connections "${work}"/many.* || break
  sleep 1
done
is 'one website gets 400 clients in all databases together' refused "$(grep -qh max_user_client_connections "${work}"/many.* && echo refused || cat "${work}"/many.*)"
kill "${idle[@]}" 2>/dev/null

# Without PgBouncer, until PostgreSQL has nothing left for websites.
echo 'SELECT pg_sleep(25);' >"${work}/sleep.sql"
for i in $(seq "${sites}"); do
  for _ in 1 2; do
    pgbench -n -h 127.0.0.1 -p 5432 -U "$(name "${i}")" -c 5 -t 1 -f "${work}/sleep.sql" "$(name "${i}")" >/dev/null 2>&1 &
  done
done
sleep 5
for i in $(seq 40); do
  (psql -XAtq -h 127.0.0.1 -p 5432 -U "$(name 21)" -d "$(name 21)" -c 'SELECT pg_sleep(18)' >/dev/null 2>"${work}/full.${i}") &
  [[ $((i % 10)) -ne 0 ]] || sleep 1
done
sleep 2
is 'PostgreSQL has none left for another website' yes "$(grep -q 'reserved for roles' "${work}"/full.* && echo yes || echo no)"
is 'and the console still gets in' redgres_admin "$(console_sql 'SELECT current_user')"
is 'and root too' 1 "$(root_sql 'SELECT 1')"
[[ ! -x /root/vm/console.py ]] || /root/vm/console.py reaches
wait
for i in $(seq $((sites + 1))); do
  # PgBouncer keeps its connections for a while.
  root_sql "DROP DATABASE $(name "${i}") WITH (FORCE)" >>"${work}/drop"
  root_sql "DROP ROLE $(name "${i}")" >>"${work}/drop"
done
is 'nothing of this stays' 0 "$(root_sql "SELECT count(*) FROM pg_roles WHERE rolname LIKE 'load\_%'")"
