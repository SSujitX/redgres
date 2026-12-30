#!/usr/bin/env bash
# What the live tests need, on a machine that nobody needs afterwards: the ones of GitHub, or a
# container with systemd (docs/TESTING.md). The functions of the installer set it up, so
# PgBouncer has the settings that a server has, and PostgreSQL its certificate.
#   live-services.sh pair POSTGRES REDIS_IMAGE FOLDER   beside the containers of a pair of versions:
#       gives the container POSTGRES a certificate and lets it count its queries, puts PgBouncer in
#       front of it, starts a Redis that encrypts, and leaves the variables of the tests in
#       FOLDER/env
#   live-services.sh postgres MAJOR                     PostgreSQL as a package and the accounts of
#       Redgres, for the tests of a backup and of the extensions
#   live-services.sh extensions MAJOR                   and the packages of all extensions that the
#       console offers and PostgreSQL does not bring
#   live-services.sh server MAJOR                       the same with the vault and PgBouncer, for
#       the tests of a restore
#   live-services.sh versions [POSTGRES REDIS_IMAGE]    the exact versions of all of it as a table
# Ubuntu or Debian, as root. It removes the PostgreSQL that the machines of GitHub bring.
set -euo pipefail
export DEBIAN_FRONTEND=noninteractive

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
[[ "${EUID}" -eq 0 ]] || { echo 'live-services.sh has to be root' >&2; exit 2; }

mode=fresh-postgres postgres_version='' pgbouncer_mode=fresh redis_mode=fresh redis_version=''
script_dir="${root}/deploy"
for library in common ui progress release pins state questions redis_acl platform platform_rhel mutate limits app_install; do
  # shellcheck disable=SC1090
  source "${root}/deploy/lib/${library}.sh"
done
redgres_read_os
redgres_require_amd64

say() { printf '== %s\n' "$*"; }

# Until COMMAND works, a minute at most.
until_it_works() {
  local try
  for ((try = 0; try < 120; try++)); do
    ! "$@" >/dev/null 2>&1 || return 0
    sleep 0.5
  done
  echo "no answer: $*" >&2
  return 1
}

packages() {
  # Its cluster would have the port, and its programs would be the ones that are found.
  if compgen -G '/usr/lib/postgresql/*/bin/postgres' >/dev/null; then
    apt-get purge -y -qq 'postgresql*' >/dev/null
    rm -rf /etc/postgresql /var/lib/postgresql /var/log/postgresql
  fi
  redgres_package_refresh
  redgres_install_base_packages
  redgres_enable_postgres_repository
  redgres_package_refresh
  redgres_newest_postgres_common
}

# A maker of certificates that only these tests know, and one for this machine. ARG: FOLDER
certificates() {
  (
    cd "$1"
    openssl req -x509 -newkey rsa:2048 -nodes -days 2 -subj '/CN=Redgres live tests' -keyout ca.key -out ca.pem \
      -addext basicConstraints=critical,CA:TRUE
    openssl req -newkey rsa:2048 -nodes -subj /CN=localhost -keyout server.key -out server.csr
    openssl x509 -req -in server.csr -CA ca.pem -CAkey ca.key -CAcreateserial -days 2 -out server.pem \
      -extfile <(printf 'subjectAltName=IP:127.0.0.1,DNS:localhost\n')
    chmod 644 ca.pem server.pem server.key
  ) 2>/dev/null
}

pair() {
  local container="$1" image="$2" folder="$3" settings pass connections
  pass="$(docker exec "${container}" printenv POSTGRES_PASSWORD)"
  mkdir -p "${folder}"
  chmod 755 "${folder}"
  certificates "${folder}"

  say 'PostgreSQL gets its certificate'
  # The page Activity shows the slowest queries only where PostgreSQL loaded the library that counts them.
  docker cp -q "${folder}/server.pem" "${container}:/var/lib/postgresql/server.pem"
  docker cp -q "${folder}/server.key" "${container}:/var/lib/postgresql/server.key"
  docker exec "${container}" sh -c 'cd /var/lib/postgresql && chown postgres:postgres server.pem server.key && chmod 600 server.key'
  docker exec "${container}" psql -q -U postgres -v ON_ERROR_STOP=1 -c "ALTER SYSTEM SET ssl = on" \
    -c "ALTER SYSTEM SET ssl_cert_file = '/var/lib/postgresql/server.pem'" -c "ALTER SYSTEM SET ssl_key_file = '/var/lib/postgresql/server.key'" \
    -c "ALTER SYSTEM SET shared_preload_libraries = 'pg_stat_statements'" -c 'ALTER SYSTEM SET pg_stat_statements.track_utility = off'
  # A forgotten prepared transaction holds its locks without a connection. PostgreSQL allows none
  # unless it is told to, so only the pairs with the newest Redis have them.
  [[ "${image}" != "$(redgres_redis_image_pin 8.12)" ]] ||
    docker exec "${container}" psql -q -U postgres -c 'ALTER SYSTEM SET max_prepared_transactions = 10'
  docker restart "${container}" >/dev/null
  until_it_works docker exec "${container}" pg_isready -q -h 127.0.0.1 -U postgres

  say 'PgBouncer in front of it, with the settings of the installer'
  packages >/dev/null
  redgres_package_install pgbouncer
  redgres_pgbouncer_is_tested "$(redgres_package_version pgbouncer)"
  # The account of the console, which PgBouncer uses to ask for the passwords of all others.
  redgres_postgres_control() { docker exec -i "${container}" psql -q -U postgres -d postgres -v ON_ERROR_STOP=1 "$@"; }
  redgres_postgres_control >/dev/null <<EOF
CREATE ROLE redgres_admin LOGIN CREATEDB CREATEROLE NOSUPERUSER NOREPLICATION PASSWORD '${pass}';
$(redgres_pgbouncer_auth_sql)
EOF
  connections="$(redgres_postgres_control -At -c 'SHOW max_connections')"
  settings="$(redgres_pgbouncer_ini | redgres_pgbouncer_fit "${connections}")"
  # A certificate that the tests can check, where a server without a domain has one of its own.
  sed -e "s|^client_tls_cert_file = .*|client_tls_cert_file = /etc/pgbouncer/server.pem|" \
    -e "s|^client_tls_key_file = .*|client_tls_key_file = /etc/pgbouncer/server.key|" <<<"${settings}" >/etc/pgbouncer/pgbouncer.ini
  redgres_pgbouncer_userlist_line redgres_admin "${pass}" >/etc/pgbouncer/userlist.txt
  install -m 600 "${folder}/server.key" /etc/pgbouncer/server.key
  install -m 644 "${folder}/server.pem" /etc/pgbouncer/server.pem
  chown -R postgres:postgres /etc/pgbouncer
  redgres_pgbouncer_room
  systemctl daemon-reload
  systemctl restart pgbouncer
  until_it_works bash -c ': >/dev/tcp/127.0.0.1/6432'

  say 'a Redis that encrypts'
  docker rm -f -v redgres-live-tls >/dev/null 2>&1 || true
  docker run -d --name redgres-live-tls -p 127.0.0.1:6390:6390 -v "${folder}:/tls:ro" "${image}" redis-server --port 0 --tls-port 6390 \
    --tls-cert-file /tls/server.pem --tls-key-file /tls/server.key --tls-ca-cert-file /tls/ca.pem --tls-auth-clients no >/dev/null
  until_it_works docker exec redgres-live-tls redis-cli -p 6390 --tls --cacert /tls/ca.pem ping

  printf '%s\n' "${pass}" >"${folder}/postgres.pass"
  printf 'redis://127.0.0.1:6379\n' >"${folder}/redis.url"
  printf 'rediss://127.0.0.1:6390\n' >"${folder}/redis-tls.url"
  cat >"${folder}/env" <<EOF
REDGRES_TEST_POSTGRES_HOST=127.0.0.1
REDGRES_TEST_POSTGRES_PORT=5432
REDGRES_TEST_POSTGRES_PASSWORD_FILE=${folder}/postgres.pass
REDGRES_TEST_POSTGRES_COUNTS=1
REDGRES_TEST_TLS_POSTGRES_PORT=5432
REDGRES_TEST_TLS_POSTGRES_CA=${folder}/ca.pem
REDGRES_TEST_PGBOUNCER_PORT=6432
REDGRES_TEST_REDIS_URL_FILE=${folder}/redis.url
REDGRES_TEST_TLS_REDIS_URL_FILE=${folder}/redis-tls.url
EOF
  # The tests run as whoever called sudo.
  chown -R "${SUDO_UID:-0}:${SUDO_GID:-0}" "${folder:?}"
}

postgres() {
  local package
  postgres_version="$1" redis_version=8.12
  redgres_state_prepare_dir
  say "PostgreSQL ${postgres_version}, as the installer sets it up"
  packages >/dev/null
  for package in $(redgres_postgres_packages "${postgres_version}" | tac); do redgres_package_install "${package}"; done
  redgres_ensure_identity
  redgres_ensure_postgres_cluster
  redgres_postgres_memory
  redgres_postgres_limits "${postgres_version}"
  redgres_enable_postgres_loopback_ssl
  redgres_postgres_health
  redgres_write_tls_targets "${postgres_version}" disabled
  # What the tests need beside it: the account that tries a backup, and prepared
  # transactions, which nobody has by default.
  getent passwd redgres-restore >/dev/null || useradd --system --user-group --no-create-home --shell /usr/sbin/nologin redgres-restore
  redgres_write_file "/etc/postgresql/${postgres_version}/main/conf.d/zz-live-tests.conf" 644 postgres:postgres <<<'max_prepared_transactions = 10'
  systemctl restart "postgresql@${postgres_version}-main"
  redgres_postgres_health
}

extensions() {
  local package
  for package in pgvector postgis-3 postgis-3-scripts h3 ip4r hypopg; do redgres_package_install "postgresql-$1-${package}"; done
}

server() {
  postgres "$1"
  say 'the vault, and PgBouncer in front'
  redgres_package_install pgbouncer
  redgres_create_postgres_admin
  redgres_write_tls_targets "$1" fresh
  redgres_configure_fresh_pgbouncer
  # The tests look for the password here.
  install -m 600 -o redgres -g redgres /etc/redgres/postgres.pass /etc/redgres/secrets/postgres-password
}

versions() {
  local container="${1:-}" image="${2:-}" package ask=(runuser -u postgres -- psql -d postgres)
  [[ -z "${container}" ]] || ask=(docker exec "${container}" psql -U postgres)
  printf '| Part | Version |\n|---|---|\n'
  printf '| System | %s, kernel %s, %s |\n' "$(redgres_system_title)" "$(uname -r)" "$(uname -m)"
  if [[ -n "${container}" ]] || compgen -G '/usr/lib/postgresql/*/bin/postgres' >/dev/null; then
    "${ask[@]}" -XAtqc "SELECT '| PostgreSQL | ' || current_setting('server_version') || ' |'"
    [[ -z "${container}" ]] || printf '| Image of PostgreSQL | %s |\n' "$(docker inspect -f '{{.Config.Image}}' "${container}")"
    "${ask[@]}" -XAtqc "SELECT '| Extensions of PostgreSQL | ' || string_agg(name || ' ' || default_version, ', ' ORDER BY name) || ' |' FROM pg_available_extensions"
  fi
  while read -r package; do
    printf '| Package %s | %s |\n' "${package}" "$(dpkg-query -W -f '${Version}' "${package}")"
  done < <(dpkg-query -W -f '${db:Status-Status} ${Package}\n' 'postgresql*' pgbouncer 'docker*' openssh-server 2>/dev/null | awk '$1 == "installed" { print $2 }')
  # Without a pair: the images that the tests fetched.
  for image in ${image:-$(docker image ls --format '{{.Repository}} {{.ID}}' 2>/dev/null | awk '$1 == "redis" { print $2 }' | sort -u)}; do
    printf '| Redis | %s |\n| Image of Redis | %s |\n' "$(docker run --rm --entrypoint redis-server "${image}" --version)" \
      "$(docker image inspect -f '{{index .RepoDigests 0}}' "${image}")"
  done
}

command="${1:-}"
[[ "$#" -eq 0 ]] || shift
case "${command}" in
  pair) [[ "$#" -eq 3 ]] && pair "$@" ;;
  postgres | extensions | server) [[ "$#" -eq 1 ]] && "${command}" "$@" ;;
  versions) versions "$@" ;;
  *)
    sed -n '2,/^set /{/^#/p}' "$0"
    exit 2
    ;;
esac
