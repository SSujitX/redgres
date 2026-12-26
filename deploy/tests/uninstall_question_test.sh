#!/usr/bin/env bash
# What the owner sees of uninstall.sh: the question, the steps and the end, in a real
# terminal. The servers are the fake ones of uninstall_host.sh, the keys and the checks are
# in uninstall_question_test.py. REDGRES_TEST_SCREENS is a folder for the screens as pages.
# shellcheck disable=SC2154 # names of that file
source "$(dirname "${BASH_SOURCE[0]}")/uninstall_host.sh"
if ! command -v python3 >/dev/null 2>&1; then
  echo 'uninstall_question_test.sh needs python3' >&2
  exit 1
fi

# All of Redgres 1.4 on a server that has a PostgreSQL of its own.
server() {
  local set
  new_host "$1"
  full_stack_files 18
  # Without a domain; uninstall_cloudflare_test.sh has one.
  rm "${R}/etc/redgres/tls-lineage" "${R}/var/lib/redgres/secrets/"*
  manifest postgres_cluster=18/main postgres_packages=installed pgbouncer=1 docker_engine=installed
  record "$(printf 'package bash\nhostname web1\nip_forward 0\nuser root\ngroup root')" \
    docker.io containerd runc postgresql-18 pgbouncer python3 libfoo libbar 'asked python3' 'asked docker.io' 'asked pgbouncer' 'asked postgresql-18'
  printf '%s\n' bash docker.io containerd runc pgbouncer python3 libfoo libbar >>"${R}/packages"
  cluster 18 main 5432
  cluster 16 main 5433
  printf '%s\0' '9000000 orders' '7500000 postgres' '8000000 database_console_vault' '51000000 shop' '7000000 '{blog,wiki,crm,mail,stats,forum,photos,notes,metrics,tickets,invoices,archive,staging} >"${R}/databases"
  printf 'c1|redgres-pgadmin|redgres\nc2|redgres-redis|redgres\nc3|redgres-redisinsight|redgres\n' >"${R}/containers"
  for set in 0123456789abcdef0123456789abcdef fedcba9876543210fedcba9876543210; do
    mkdir -p "${R}/var/lib/redgres/backups/sets/${set}"
    echo data >"${R}/var/lib/redgres/backups/sets/${set}/orders.dump"
  done
  prepare
}
for name in cancel wrong-name no-name interrupt-list interrupt-name everything console cut fails plain early; do
  server "${name}"
done
: >"${work}/cut/slow"
: >"${work}/early/slow-look"
# A clone of the repository in the home of whoever runs it.
for name in everything console; do
  mkdir -p "${work}/${name}/home/redgres/.git" "${work}/${name}/home/redgres/deploy"
  touch "${work}/${name}/home/redgres/"{uninstall.sh,deploy/install.sh}
done
printf '%s\n' 'postgresql://postgres:secret-canary@127.0.0.1/ is closed' 'E: Sub-process /usr/bin/dpkg returned an error code (1)' >"${work}/fails/purge-fails"
empty_host nothing
prepare
mkdir -p "${R}/home/redgres/.git" "${R}/home/redgres/deploy"
touch "${R}/home/redgres/"{uninstall.sh,deploy/install.sh}

python3 "${repo}/deploy/tests/uninstall_question_test.py" "${work}" "${repo}/deploy/tests" ${REDGRES_TEST_SCREENS:+"${REDGRES_TEST_SCREENS}"}
