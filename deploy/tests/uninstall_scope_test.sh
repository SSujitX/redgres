#!/usr/bin/env bash
# What uninstall.sh may delete. Runs the whole real script with every absolute
# path moved below a temporary root and system commands replaced by fakes that
# keep a small model of the host (clusters, packages, containers).
set -euo pipefail

repo="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
work="$(mktemp -d "${TMPDIR:-/tmp}/redgres-uninstall-scope.XXXXXX")"
trap 'rm -rf -- "${work}"' EXIT
failures=0
check() {
  local name="$1"
  shift
  if "$@"; then
    printf 'ok - %s\n' "${name}"
  else
    printf 'not ok - %s\n%s\n' "${name}" "$(tail -n 12 "${R}/out" | sed 's/^/   /')"
    failures=$((failures + 1))
  fi
}
gone() { local p; for p in "$@"; do [[ ! -e "${R}${p}" ]] || return 1; done; }
kept() { local p; for p in "$@"; do [[ -e "${R}${p}" ]] || return 1; done; }
called() { grep -Eq -- "$1" "${R}/calls"; }
not_called() { ! grep -Eq -- "$1" "${R}/calls"; }
printed() { grep -Fq -- "$1" "${R}/out"; }
not_printed() { ! printed "$1"; }

fake="${work}/bin"
mkdir -p "${fake}"
cat >"${fake}/fake" <<'FAKE'
#!/usr/bin/env bash
me="$(basename "$0")"
echo "${me} $*" >>"${R}/calls"
case "${me}" in
  pg_lsclusters) cat "${R}/clusters" ;;
  pg_dropcluster)
    [[ ! -e "${R}/drop-fails" ]] || exit 1
    [[ "$1" != --stop ]] || shift
    awk -v v="$1" -v n="$2" '!($1 == v && $2 == n)' "${R}/clusters" >"${R}/clusters.next"
    mv "${R}/clusters.next" "${R}/clusters"
    rm -rf "${R}/var/lib/postgresql/$1/$2" "${R}/etc/postgresql/$1/$2"
    ;;
  setsid) exec "${@:2}" ;;
  setpriv)
    while [[ "$1" == --* ]]; do shift; done
    [[ " $* " != *' psql '* ]] || { cat "${R}/databases" 2>/dev/null || printf 'orders\0postgres\0'; exit 0; }
    # A folder of root is closed to the account.
    for word in "$@"; do [[ ! -e "${word%/*}/.root-only" ]] || exit 1; done
    exec "$@"
    ;;
  pgrep)
    [[ "$*" != *postgres* || ! -e "${R}/running" ]] || cat "${R}/running"
    [[ ! -e "${R}/ends" ]] || rm -f "${R}/running"
    ;;
  dpkg-query)
    case "$*" in
      *'${Package}'*) awk '{ print $1 "\tinstall ok installed" }' "${R}/packages" ;;
      *'binary:Package'*) awk '{ print $1 " installed" }' "${R}/packages" ;;
      *) grep -Fxq -- "${!#}" "${R}/packages" && printf 'install ok installed' ;;
    esac
    ;;
  apt-get)
    if [[ " $* " == *' purge '* ]]; then
      for word in "$@"; do grep -Fxv -- "${word}" "${R}/packages" >"${R}/packages.next"; mv "${R}/packages.next" "${R}/packages"; done
      [[ " $* " != *' postgresql-common '* ]] || rm -rf "${R}/usr/share/postgresql-common"
    fi
    ;;
  rpm)
    case "$*" in
      -qa*)
        while IFS= read -r pkg; do
          # shellcheck disable=SC2053 # names with a star, as rpm takes them
          for word in "${@:4}"; do [[ "${pkg}" != ${word} ]] || { echo "${pkg}"; break; }; done
        done <"${R}/packages"
        ;;
      *) grep -Fxq -- "${!#}" "${R}/packages" || exit 1 ;;
    esac
    ;;
  dnf)
    [[ "$*" != *--whatrequires* ]] || cat "${R}/needs-libpq" 2>/dev/null
    [[ "$*" != *--userinstalled* ]] || cat "${R}/user-installed" 2>/dev/null
    if [[ " $* " == *' remove '* ]]; then
      for word in "$@"; do grep -Fxv -- "${word}" "${R}/packages" >"${R}/packages.next"; mv "${R}/packages.next" "${R}/packages"; done
    fi
    ;;
  docker) [[ "$1 $2" != 'ps -a' ]] || cat "${R}/containers" ;;
  systemctl)
    unit="${!#}"
    case "$1" in
      show) cat "${R}/show/${unit}" 2>/dev/null ;;
      disable)
        rm -f "${R}/enabled/${unit}" "${R}/active/${unit}"
        [[ ! -e "${R}/on-disable" ]] || bash "${R}/on-disable"
        ;;
      is-enabled) [[ -e "${R}/enabled/${unit}" ]] || exit 1 ;;
      is-active) [[ -e "${R}/active/${unit}" ]] || exit 3 ;;
    esac
    ;;
  id | getent) [[ -e "${R}/user" ]] || exit 2 ;;
  userdel) rm -f "${R}/user" ;;
  ufw) echo 'Status: inactive' ;;
  firewall-cmd | firewall-offline-cmd)
    [[ "${me}" == firewall-offline-cmd || ! -e "${R}/firewalld-stopped" ]] || exit 252
    [[ "$*" != *--list-all-zones ]] || cat "${R}/zones"
    ;;
  curl) cp "${R}/download" "${!#}" 2>/dev/null || exit 1 ;;
esac
exit 0
FAKE
chmod +x "${fake}/fake"
for name in pg_lsclusters pg_dropcluster pg_ctlcluster setsid setpriv pgrep dpkg-query dpkg apt-get docker systemctl id getent userdel groupdel ufw firewall-cmd firewall-offline-cmd ss curl certbot; do
  ln -s fake "${fake}/${name}"
done
ln -s fake "${fake}/rpm"
ln -s fake "${fake}/dnf"

# App-only host unless the caller adds more. R is the fake root.
new_host() {
  R="${work}/$1"
  export R
  mkdir -p "${R}"/{opt/redgres/releases,etc/redgres/secrets,var/lib/redgres/secrets,var/lib/redgres-tls,usr/libexec/redgres,etc/systemd/system,root}
  : >"${R}/calls"
  : >"${R}/clusters"
  : >"${R}/packages"
  : >"${R}/user"
  : >"${R}/zones"
  printf 'c1|redisinsight|\nc2|redgres-redis|redgres\n' >"${R}/containers"
  echo 'REDGRES_ENVIRONMENT=production' >"${R}/etc/redgres/redgres.env"
  local name
  for name in cloudflare-api-token cloudflared-tunnel-token certbot-dns.ini cloudflare-oauth-token.json; do
    echo secret >"${R}/var/lib/redgres/secrets/${name}"
  done
  echo db >"${R}/var/lib/redgres/redgres.db"
  for name in redgres.service cloudflared-redgres.service cloudflared-redgres.path redgres-tls-issue.path redgres-bootstrap-ufw-remove.path redgres-backup.service redgres-backup.timer redgres-terminal.socket redgres-terminal.service redgres-logs.socket redgres-logs@.service redgres-logs-tidy.service redgres-logs-tidy.timer redgres-logs-tidy.path redgres-care.service redgres-care.timer redgres-care.path redgres-access.path redgres-access.timer redgres-access.service redgres-access-again.service; do
    : >"${R}/etc/systemd/system/${name}"
  done
  mkdir -p "${R}/var/lib/redgres-terminal" "${R}/var/lib/redgres-care"
  echo '{}' | tee "${R}/var/lib/redgres-care/state.json" >"${R}/var/lib/redgres/server-care.request"
  mkdir -p "${R}/var/lib/redgres-access"
  echo '{"open":false}' >"${R}/var/lib/redgres-access/postgres.result"
  : >"${R}/var/lib/redgres/postgres-access.request"
  echo hash >"${R}/var/lib/redgres-terminal/password.json"
  mkdir -p "${R}/var/log/postgresql" "${R}/var/log/journal/0123456789abcdef0123456789abcdef.redgres" "${R}/var/log/journal/0123456789abcdef0123456789abcdef.other"
  : >"${R}/etc/systemd/journald@redgres.conf"
  mkdir -p "${R}/var/lib/systemd/timers"
  : | tee "${R}/var/lib/systemd/timers/stamp-redgres-care.timer" >"${R}/var/lib/systemd/timers/stamp-certbot.timer"
  echo line | tee "${R}/var/log/syslog" "${R}/var/log/syslog.1" "${R}/var/log/postgresql/postgresql.log" >"${R}/var/log/journal/system.journal"
  : >"${R}/usr/libexec/redgres/cloudflared-run.sh"
  : >"${R}/usr/libexec/redgres/bootstrap-ufw-remove.sh"
}
cluster() { # VERSION NAME PORT
  echo "$1 $2 $3 online postgres" >>"${R}/clusters"
  mkdir -p "${R}/var/lib/postgresql/$1/$2" "${R}/etc/postgresql/$1/$2"
  echo "$1" >"${R}/var/lib/postgresql/$1/$2/PG_VERSION"
  : >"${R}/etc/postgresql/$1/$2/postgresql.conf"
  printf 'postgresql-%s\npostgresql-common\n' "$1" >>"${R}/packages"
}
# What an install from before the manifest leaves behind.
full_stack_files() {
  local name
  for name in postgres.pass redis.pass redis.conf redis-compose.yml expert-tools-compose.yml tls-lineage secrets/legacy-vault-secret; do
    echo x >"${R}/etc/redgres/${name}"
  done
  echo "REDGRES_POSTGRES_EXPECTED_MAJOR=$1" >>"${R}/etc/redgres/redgres.env"
  printf 'postgres_cluster=%s/main\npgbouncer=1\n' "$1" >"${R}/etc/redgres/tls-targets"
  chmod 600 "${R}/etc/redgres/tls-targets"
  mkdir -p "${R}/var/lib/redgres/redis/data" "${R}/var/lib/redgres/pgadmin"
  echo aof >"${R}/var/lib/redgres/redis/data/users.acl"
  echo p >"${R}/var/lib/redgres/secrets/pgadmin.master"
  mkdir -p "${R}/etc/redgres/pgadmin"
  echo p >"${R}/etc/redgres/pgadmin/pgadmin.master"
}
# As the console left it: PostgreSQL is open, next to a rule of the owner.
open_database() {
  mkdir -p "${R}/etc/postgresql/18/main/conf.d" "${R}/etc/pgbouncer" "${R}/etc/ufw"
  echo "listen_addresses = '*'" >"${R}/etc/postgresql/18/main/conf.d/redgres-listen.conf"
  echo 'local all all scram-sha-256' >"${R}/etc/pgbouncer/redgres-hba.conf"
  printf '%s\n' '### tuple ### allow tcp 22 0.0.0.0/0 any 0.0.0.0/0 in' \
    '### tuple ### allow tcp 5432 0.0.0.0/0 any 192.0.2.8 in comment=6d696e65' \
    '### tuple ### allow tcp 5432,6432 0.0.0.0/0 any 203.0.113.7 in comment=726564677265732d6461746162617365' \
    '### tuple ### allow tcp 5432,6432 0.0.0.0/0 any 192.0.2.0/24 in comment=726564677265732d6461746162617365' >"${R}/etc/ufw/user.rules"
  echo '### tuple ### allow tcp 5432,6432 ::/0 any 2001:db8::/48 in comment=726564677265732d6461746162617365' >"${R}/etc/ufw/user6.rules"
}
manifest() {
  mkdir -p "${R}/var/lib/redgres-install"
  printf '%s\n' "$@" >"${R}/var/lib/redgres-install/manifest"
  chmod 600 "${R}/var/lib/redgres-install/manifest"
}
# Set by a case that needs another way to start the script.
prepare() {
  sed -e "s#^PATH=.*#PATH=${fake}:/usr/bin:/bin#" \
    -e "s#0:600#$(id -u):600#g" \
    -e 's#\[\[ "${EUID}" -eq 0 \]\]#true#' -e 's#"${EUID}" -ne 0#1 -ne 1#' \
    -e "s#/usr/bin/certbot#${fake}/certbot#g" \
    -e "s#\([\"' ]\|^\|}\)/\(opt\|etc\|var\|root\)/#\1${R}/\2/#g" -e "s#\"/proc/\\\${pid}/#\"${R}/proc/\\\${pid}/#g" \
    -e "s#\([\"' ]\|=\)/usr/\(libexec/redgres\|local/bin/redgres\|share/postgresql-common\|share/keyrings\)#\1${R}/usr/\2#g" \
    "${repo}/uninstall.sh" >"${R}/uninstall.sh"
  [[ -z "${alma:-}" ]] || sed -i '/^redgres_uninstall_is_rhel() {/,/^}/s/^  .*/  true/' "${R}/uninstall.sh"
}
uninstall() {
  prepare
  rc=0
  HOME="${R}/home" SUDO_USER='' REDGRES_UNINSTALL_FROM_FILE=1 bash "${R}/uninstall.sh" "$@" </dev/null >"${R}/out" 2>&1 || rc=$?
}

new_host app-only-host
cluster 16 main 5432
cluster 17 other 5433
printf 'redis-server\npgbouncer\n' >>"${R}/packages"
uninstall -y
check 'app-only host: full uninstall drops no cluster' not_called '^pg_dropcluster'
check 'app-only host: no database package is purged' not_called '^apt-get .*purge.*(postgres|redis|pgbouncer)'
check 'app-only host: apt autoremove cannot take a kept cluster' not_called '^apt-get .*autoremove'
check 'app-only host: Redgres itself is gone' gone /opt/redgres /etc/redgres /var/lib/redgres /etc/systemd/system/redgres.service
check 'app-only host: says which clusters it kept' printed 'kept (not created by Redgres): 16/main'

new_host legacy-with-foreign
full_stack_files 18
cluster 18 main 5432
cluster 16 main 5433
printf 'pgbouncer\nredis-server\n' >>"${R}/packages"
mkdir -p "${R}/etc/pgbouncer"
echo 'auth_user = redgres_admin' >"${R}/etc/pgbouncer/pgbouncer.ini"
uninstall -y
check 'before-manifest install: only its own cluster is dropped' test "$(grep '^pg_dropcluster' "${R}/calls")" == 'pg_dropcluster --stop 18 main'
check 'before-manifest install: the other cluster keeps data and packages' kept /var/lib/postgresql/16/main/PG_VERSION /etc/postgresql/16/main/postgresql.conf
check 'before-manifest install: PostgreSQL packages stay while a foreign cluster exists' not_called '^apt-get .*purge.*postgres'
check 'before-manifest install: its PgBouncer is purged' called '^apt-get .*purge.*pgbouncer'
check 'a Redis installed on the host by someone else stays' not_called '^apt-get .*purge.*redis'
check 'the databases are named before anything is deleted' printed 'databases: orders, postgres'
check "an operator's own redisinsight container stays" not_called '^docker (rm|stop).* c1'
check 'the Redgres Redis container is removed' called '^docker rm .*c2'

new_host prompt-no
full_stack_files 18
cluster 18 main 5432
uninstall
check 'without an answer nothing is deleted' not_called '^(pg_dropcluster|apt-get|docker rm|userdel|systemctl stop)'
check 'the plan is shown before the question' test "$(grep -n 'cluster to DELETE: 18/main' "${R}/out" | cut -d: -f1)" -lt "$(grep -n 'Uninstall this server' "${R}/out" | cut -d: -f1)"
check 'without an answer the files stay' kept /etc/redgres/redgres.env /var/lib/redgres/redgres.db

new_host manifest-only-cluster
full_stack_files 18
manifest postgres_cluster=18/main postgres_packages=installed pgbouncer=1
cluster 18 main 5432
echo pgbouncer >>"${R}/packages"
uninstall -y
check 'sole Redgres cluster: dropped and packages purged' called '^apt-get .*purge.*postgresql-18'
check 'sole Redgres cluster: data directories and records are gone' gone /var/lib/postgresql /etc/postgresql /var/lib/redgres-install

new_host packages-were-here
full_stack_files 18
manifest postgres_cluster=18/main postgres_packages=preexisting
cluster 18 main 5432
mkdir -p "${R}/var/lib/postgresql/dumps"
echo dump >"${R}/var/lib/postgresql/dumps/nightly.sql"
uninstall -y
check 'packages that were installed before Redgres stay' not_called '^apt-get .*purge.*postgres'
check 'operator files below /var/lib/postgresql stay' kept /var/lib/postgresql/dumps/nightly.sql

new_host unregistered-data
full_stack_files 18
manifest postgres_cluster=18/main postgres_packages=installed
cluster 18 main 5432
mkdir -p "${R}/var/lib/postgresql/18/restored"
echo 18 >"${R}/var/lib/postgresql/18/restored/PG_VERSION"
uninstall -y
check 'a data directory unknown to pg_lsclusters blocks the package purge' not_called '^apt-get .*purge.*postgres'
check 'and is left in place' kept /var/lib/postgresql/18/restored/PG_VERSION

new_host records-disagree
full_stack_files 18
sed -i 's/=18$/=17/' "${R}/etc/redgres/redgres.env"
cluster 17 main 5432
cluster 18 main 5433
uninstall -y
check 'contradicting records: no cluster is dropped' not_called '^pg_dropcluster'

new_host drop-fails
full_stack_files 18
cluster 18 main 5432
: >"${R}/drop-fails"
uninstall -y
check 'a failed drop is reported, not called a clean host' printed 'could not be deleted. Run this script again'
check 'a failed drop keeps the PostgreSQL packages' not_called '^apt-get .*purge.*postgres'
rm "${R}/drop-fails"
uninstall -y
check 'and the next run still knows its cluster' called '^pg_dropcluster --stop 18 main'
check 'and finishes' gone /var/lib/postgresql/18/main /var/lib/redgres-install

new_host drop-fails-with-manifest
manifest postgres_cluster=18/main postgres_packages=preexisting cloudflared_package=preexisting
cp "${R}/var/lib/redgres-install/manifest" "${R}/manifest.before"
cluster 16 main 5432
cluster 18 main 5433
: >"${R}/drop-fails"
uninstall -y --purge-all-databases
check 'a failed drop leaves the manifest of the installer untouched' cmp -s "${R}/manifest.before" "${R}/var/lib/redgres-install/manifest"

new_host drop-fails-not-ours
cluster 16 main 5432
cluster 17 other 5433
: >"${R}/drop-fails"
uninstall -y --purge-all-databases
check 'a failed drop never records a cluster Redgres did not create' gone /var/lib/redgres-install/manifest
check 'and says how to finish' printed 'Run this script again with --purge-all-databases'

new_host drop-fails-legacy-all
full_stack_files 18
cluster 16 main 5432
cluster 18 main 5433
: >"${R}/drop-fails"
uninstall -y --purge-all-databases
check 'an install from before the manifest records its own cluster only' grep -qx 'postgres_cluster=18/main' "${R}/var/lib/redgres-install/manifest"

for case in manifest custom-unit user-unit drop-in ours; do
  new_host "cloudflared-${case}"
  full_stack_files 18
  echo cloudflared >>"${R}/packages"
  printf '[Unit]\nDescription=connector\n[Service]\nExecStart=/usr/libexec/redgres/cloudflared-run.sh\n' >"${R}/etc/systemd/system/cloudflared-redgres.service"
  case "${case}" in
    manifest) manifest postgres_cluster=18/main cloudflared_package=preexisting ;;
    custom-unit) printf '[Service]\nExecStart=/usr/bin/cloudflared tunnel run shop\n' >"${R}/etc/systemd/system/shop-tunnel.service" ;;
    user-unit) mkdir -p "${R}/etc/systemd/user"; printf '[Service]\nExecStart=/usr/bin/cloudflared tunnel run\n' >"${R}/etc/systemd/user/t.service" ;;
    drop-in) mkdir -p "${R}/etc/systemd/system/web.service.d"; printf '[Service]\nExecStartPost=cloudflared tunnel run\n' >"${R}/etc/systemd/system/web.service.d/x.conf" ;;
    ours) printf '[Unit]\n# not cloudflared\n[Service]\nExecStart=/bin/true\n' >"${R}/etc/systemd/system/other.service" ;;
  esac
  uninstall -y
  if [[ "${case}" == ours ]]; then
    check 'cloudflared is purged when only Redgres uses it' called '^apt-get .*purge.*cloudflared'
  else
    check "cloudflared that Redgres did not bring stays (${case})" not_called '^apt-get .*purge.*cloudflared'
    check "and the plan says so (${case})" printed 'cloudflared package: kept'
  fi
done

new_host no-autoremove
full_stack_files 18
manifest postgres_cluster=18/main postgres_packages=installed pgbouncer=1 docker_engine=installed
printf 'pgbouncer\ndocker.io\ndocker-ce\n' >>"${R}/packages"
cluster 18 main 5432
uninstall -y
check 'a full uninstall never runs apt autoremove' not_called '^apt-get .*autoremove'
check 'and names the command instead' printed 'sudo apt-get autoremove'
check 'a Docker engine is never removed' not_called '^apt-get .*(docker|containerd)'

# How the script was started decides whether a fresh copy is downloaded.
new_host from-file-without-tty
prepare
rc=0
bash "${R}/uninstall.sh" -y </dev/null >"${R}/out" 2>&1 || rc=$?
check 'a local file without a terminal runs itself, not a download' not_called '^curl .*uninstall\.sh'
check 'and finishes' gone /opt/redgres /etc/redgres
new_host from-redirect
prepare
bash -s -- -y <"${R}/uninstall.sh" >"${R}/out" 2>&1 || true
check 'bash < uninstall.sh runs that file, not a download' not_called '^curl .*uninstall\.sh'
check 'and finishes too' gone /opt/redgres /etc/redgres
new_host from-pipe
prepare
copies() { compgen -G '/tmp/redgres-uninstall.*.sh' || true; }
before="$(copies)"
cat "${R}/uninstall.sh" | bash -s -- -y >"${R}/out" 2>&1 || true
check 'curl | bash downloads a real file first' called '^curl .*uninstall\.sh'
check 'and leaves nothing when that download fails' test "$(copies)" == "${before}"
check 'and nothing is removed when that fails' kept /opt/redgres /etc/redgres

new_host everything
cluster 16 main 5432
cluster 17 other 5433
printf 'redis-server\npgbouncer\n' >>"${R}/packages"
uninstall -y --purge-all-databases
check '--purge-all-databases drops every cluster' test "$(grep -c '^pg_dropcluster' "${R}/calls")" -eq 2
check '--purge-all-databases purges the packages' called '^apt-get .*purge.*postgresql-16'

new_host keep-everything
full_stack_files 18
cluster 18 main 5432
uninstall -y --app-only
check '--app-only removes the application' gone /opt/redgres /etc/systemd/system/redgres.service
check '--app-only keeps every secret' kept /var/lib/redgres/secrets/{cloudflare-api-token,cloudflared-tunnel-token,certbot-dns.ini,cloudflare-oauth-token.json}
check '--app-only keeps config, state, and the vault key' kept /etc/redgres/redgres.env /var/lib/redgres/redgres.db /etc/redgres/secrets/legacy-vault-secret
check '--app-only does not touch the tunnel' not_called '^systemctl (stop|disable).*cloudflared'
check '--app-only keeps the tunnel unit and its script' kept /etc/systemd/system/cloudflared-redgres.service /usr/libexec/redgres/cloudflared-run.sh
check '--app-only keeps the redgres user' not_called '^userdel redgres$'
check '--app-only removes the daily backup' gone /etc/systemd/system/redgres-backup.service /etc/systemd/system/redgres-backup.timer
check '--app-only removes the helpers of Terminal and Logs' gone /etc/systemd/system/redgres-terminal.{socket,service} /etc/systemd/system/redgres-logs.socket /etc/systemd/system/redgres-logs@.service
check '--app-only removes the job that limits the logs' gone /etc/systemd/system/redgres-logs-tidy.{service,timer,path}
check 'and stops its timer and path before it' test "$(grep -E '^systemctl stop redgres-logs-tidy' "${R}/calls" | head -2 | grep -c service)" -eq 0
check '--app-only removes the job for updates and restarts' gone /etc/systemd/system/redgres-care.{service,timer,path} /var/lib/redgres-care /var/lib/redgres/server-care.request
check 'and stops its timer and path before it, too' test "$(grep -E '^systemctl stop redgres-care' "${R}/calls" | head -2 | grep -c service)" -eq 0
check 'and the limit for the journal of Redgres' gone /etc/systemd/journald@redgres.conf
check 'whose journald stops after redgres.service' test "$(grep -E '^systemctl stop (redgres.service|systemd-journald@redgres.socket)' "${R}/calls" | head -1)" == 'systemctl stop redgres.service'
check 'and leaves the logs' kept /var/log/journal/0123456789abcdef0123456789abcdef.{redgres,other} /var/log/syslog /var/log/syslog.1 /var/log/postgresql/postgresql.log /var/log/journal/system.journal
check 'and stops each socket before its service' test "$(grep -nE '^systemctl stop redgres-terminal' "${R}/calls" | head -1 | grep -c 'redgres-terminal.socket')" -eq 1
check '--app-only keeps the terminal password like the other secrets' kept /var/lib/redgres-terminal/password.json
check 'and its restore-test account' called '^userdel redgres-restore$'
check 'and stops it before anything else' test "$(grep -E '^systemctl (stop|disable)' "${R}/calls" | head -1 | grep -c redgres-backup)" -eq 1
check '--app-only touches no database, package, or container' not_called '^(pg_dropcluster|apt-get|docker (rm|stop|compose))'

new_host app-only-open
full_stack_files 18
cluster 18 main 5432
open_database
uninstall -y --app-only
check '--app-only leaves an open PostgreSQL open' grep -q "'\*'" "${R}/etc/postgresql/18/main/conf.d/redgres-listen.conf"
check 'and its firewall rules' not_called '^ufw delete'
check 'and the rules of PgBouncer' kept /etc/pgbouncer/redgres-hba.conf
check 'and says so, before and after' test "$(grep -c 'Other computers can' "${R}/out")" -eq 2
check 'and says how to close it first' printed '/opt/redgres/current/redgres access close'
check 'a later install finds no old request and no old answer' gone /var/lib/redgres/postgres-access.request /var/lib/redgres-access
check 'the job behind it is gone' gone /etc/systemd/system/redgres-access{.path,.timer,.service,-again.service}
check 'and was stopped, its timer and path first' test "$(grep -E '^systemctl stop redgres-access' "${R}/calls" | head -2 | grep -c service)" -eq 0

new_host full-open
full_stack_files 18
cluster 18 main 5432
open_database
echo 'auth_user = redgres_admin' >"${R}/etc/pgbouncer/pgbouncer.ini"
uninstall -y
check 'a full uninstall removes the firewall rules for PostgreSQL' test "$(grep '^ufw delete' "${R}/calls")" = 'ufw delete allow from 203.0.113.7 to any port 5432,6432 proto tcp
ufw delete allow from 192.0.2.0/24 to any port 5432,6432 proto tcp
ufw delete allow from 2001:db8::/48 to any port 5432,6432 proto tcp'
check 'and stops at no rule of firewalld' not_called '^firewall.*rich-rule'
check 'and says nothing about an open PostgreSQL' test "$(grep -c 'Other computers can' "${R}/out")" -eq 0
check 'and removes its answer and the rules of PgBouncer' gone /var/lib/redgres-access /etc/pgbouncer/redgres-hba.conf

# firewalld: the rules of Redgres have the priority 15432, the others stay.
ours() { echo "rule priority=\"15432\" family=\"ipv4\" source address=\"$1\" port port=\"5432\" protocol=\"tcp\" accept"; }
for state in running stopped; do
  new_host "full-open-firewalld-${state}"
  full_stack_files 18
  cluster 18 main 5432
  printf '%s\n' 'drop' '  target: DROP' '  rich rules: ' '' \
    'internal (active)' '  target: default' '  rich rules: ' $'\t'"$(ours 192.0.2.0/24)" '' \
    'public (default, active)' '  target: default' '  ports: 22/tcp' '  rich rules: ' \
    $'\t''rule priority="7" family="ipv4" source address="192.0.2.8/32" port port="5432" protocol="tcp" accept' \
    $'\t'"$(ours 203.0.113.7/32)" $'\t'"$(ours 192.0.2.0/24)" >"${R}/zones"
  [[ "${state}" == running ]] || : >"${R}/firewalld-stopped"
  uninstall -y
  want="--zone=internal --remove-rich-rule=$(ours 192.0.2.0/24)
--zone=public --remove-rich-rule=$(ours 203.0.113.7/32) --remove-rich-rule=$(ours 192.0.2.0/24)"
  if [[ "${state}" == running ]]; then
    want="$(sed 's/^/firewall-cmd /' <<<"${want}")
$(sed 's/^/firewall-cmd --permanent /' <<<"${want}")"
  else
    want="$(sed 's/^/firewall-offline-cmd /' <<<"${want}")"
  fi
  check "a full uninstall removes the rules from firewalld, ${state}" test "$(grep 'rich-rule' "${R}/calls")" = "${want}"
done

# The names come from others and must not write to the terminal of root.
new_host names
full_stack_files 18
cluster 18 main 5432
printf 'shop\033[2J\0a\nb\0back\\033[0m\0caf\303\251\302\2332J\0' >"${R}/databases"
mkdir -p "${R}/var/lib/postgresql/18/x"$'\e]0;y\n'
: >"${R}/var/lib/postgresql/18/x"$'\e]0;y\n'/PG_VERSION
uninstall -y
check 'the name of a database carries no control characters' printed 'databases: shop?[2J, a?b, back?033[0m, café?2J'
check 'nor does that of a cluster, which still counts' printed 'kept (not created by Redgres): 18/x?]0;y?'
check 'nor the closing words' printed 'it did not create: 18/x?]0;y?'
check 'only the colours of the script are left' test "$(sed 's/\x1b\[[0-9;]*m//g' "${R}/out" | grep -c $'[\x01-\x08\x0b-\x1f\x7f]')" -eq 0

# The repositories. apt-get update fails for an entry whose key went with postgresql-common.
apt_files() {
  mkdir -p "${R}"/{etc/apt/{sources.list.d,keyrings},usr/share/{keyrings,postgresql-common/pgdg}}
  : >"${R}/usr/share/postgresql-common/pgdg/apt.postgresql.org.asc"
  touch "${R}/usr/share/keyrings/cloudflare-main.gpg" "${R}/etc/apt/keyrings/"{docker,apt.postgresql.org}.asc
  echo "Signed-By: ${R}/usr/share/postgresql-common/pgdg/apt.postgresql.org.asc" >"${R}/etc/apt/sources.list.d/pgdg.sources"
  echo "deb [signed-by=${R}/usr/share/keyrings/cloudflare-main.gpg] https://x any main" >"${R}/etc/apt/sources.list.d/cloudflared.list"
  echo "Signed-By: ${R}/etc/apt/keyrings/docker.asc" >"${R}/etc/apt/sources.list.d/docker.sources"
  echo cloudflared >>"${R}/packages"
}
for record in none installed preexisting; do
  new_host "repositories-${record}"
  full_stack_files 18
  cluster 18 main 5432
  apt_files
  [[ "${record}" == none ]] || manifest postgres_cluster=18/main postgres_packages=installed pgbouncer=1 "postgres_repository=${record}" "cloudflared_repository=${record}"
  uninstall -y
  if [[ "${record}" == preexisting ]]; then
    check 'a repository that was there before stays, with its key' kept /etc/apt/sources.list.d/{pgdg.sources,cloudflared.list} /usr/share/postgresql-common/pgdg/apt.postgresql.org.asc /usr/share/keyrings/cloudflare-main.gpg
  else
    check "a full uninstall removes the repositories of Redgres with their keys (record: ${record})" gone /etc/apt/sources.list.d/{pgdg.sources,cloudflared.list} /etc/apt/keyrings/apt.postgresql.org.asc /usr/share/postgresql-common /usr/share/keyrings/cloudflare-main.gpg
  fi
  check "that of Docker stays (${record})" kept /etc/apt/sources.list.d/docker.sources /etc/apt/keyrings/docker.asc
done
new_host repositories-needed
full_stack_files 18
cluster 18 main 5432
cluster 17 other 5433
apt_files
uninstall -y
check 'a PostgreSQL that stays keeps its repository and the key' kept /etc/apt/sources.list.d/pgdg.sources /usr/share/postgresql-common/pgdg/apt.postgresql.org.asc
new_host repositories-shared
full_stack_files 18
cluster 18 main 5432
apt_files
cp "${R}/etc/apt/sources.list.d/"{pgdg,other}.sources
sed 's/any main/any beta/' "${R}/etc/apt/sources.list.d/cloudflared.list" >"${R}/etc/apt/sources.list.d/other.list"
uninstall -y
check 'a key that another entry names stays' kept /usr/share/postgresql-common/pgdg/apt.postgresql.org.asc /usr/share/keyrings/cloudflare-main.gpg
check 'and the entries of Redgres go' gone /etc/apt/sources.list.d/{pgdg.sources,cloudflared.list}
new_host repositories-of-others
apt_files
uninstall -y --purge-all-databases
check 'without the databases of Redgres the repository of PostgreSQL is not its own' kept /etc/apt/sources.list.d/pgdg.sources

new_host links
full_stack_files 18
cluster 18 main 5432
mkdir -p "${R}/srv/of-root" "${R}/var/lib/redgres/redis"
touch "${R}/srv/of-root/"{.root-only,redgres-ssl.conf}
ln -s "${R}/srv/of-root" "${R}/etc/postgresql/18/main/conf.d"
echo 'name: shop' >"${R}/var/lib/redgres/redis/docker-compose.yml"
uninstall -y
check 'a link in place of conf.d does not lead root elsewhere' kept /srv/of-root/redgres-ssl.conf
check 'no compose file from the folder of the web process is run' not_called '^docker compose down'

new_host app-only-purge
full_stack_files 18
cluster 18 main 5432
uninstall -y --app-only --purge-config --purge-state
check 'app-only purge deletes app config, state, and secrets' gone /etc/redgres/redgres.env /var/lib/redgres/redgres.db /var/lib/redgres/secrets/cloudflare-api-token
check 'and the terminal password' gone /var/lib/redgres-terminal
check 'app-only purge keeps what the kept databases need' kept /etc/redgres/redis.conf /etc/redgres/postgres.pass /etc/redgres/pgadmin/pgadmin.master /etc/redgres/secrets/legacy-vault-secret /var/lib/redgres/redis/data/users.acl /var/lib/redgres/secrets/pgadmin.master

new_host from-the-web-terminal
printf '0::/system.slice/redgres-terminal.service\n' >"${R}/cgroup"
REDGRES_UNINSTALL_CGROUP="${R}/cgroup" uninstall -y
check 'the uninstall refuses to run in the terminal of the console' test "${rc}" -eq 1
check 'and says where to run it' grep -q 'Run it over SSH' "${R}/out"
check 'and changes nothing' test -z "$(cat "${R}/calls")"
printf '0::/user.slice/user-0.slice/session-3.scope\n' >"${R}/cgroup"
REDGRES_UNINSTALL_CGROUP="${R}/cgroup" uninstall -y
check 'the same host is removed over SSH, with the terminal password' gone /opt/redgres /var/lib/redgres-terminal
check 'a full uninstall removes the job for updates and restarts' gone /etc/systemd/system/redgres-care.{service,timer,path} /var/lib/redgres-care
check 'a full uninstall removes the job that limits the logs, not the logs' gone /etc/systemd/system/redgres-logs-tidy.{service,timer,path}
check 'and when its timers last ran, not those of others' eval 'gone /var/lib/systemd/timers/stamp-redgres-care.timer && kept /var/lib/systemd/timers/stamp-certbot.timer'
check 'and the journal of Redgres with its limit' gone /etc/systemd/journald@redgres.conf /var/log/journal/0123456789abcdef0123456789abcdef.redgres
check 'and keeps the journal and the logs of the system' kept /var/log/journal/0123456789abcdef0123456789abcdef.other /var/log/syslog /var/log/syslog.1 /var/log/journal/system.journal

# curl ... | sudo bash -s -- -y, as the guide has it.
new_host from-a-pipe
prepare
mv "${R}/uninstall.sh" "${R}/download"
before="$(copies)"
# More than a pipe holds must be left when it starts again, as with a slow reader.
{ head -c 200000 /dev/zero | tr '\0' '#'; echo; } >>"${R}/download"
written=0
{ cat "${R}/download" || echo "$?" >"${R}/not-written"; } | HOME="${R}/home" SUDO_USER='' bash -s -- -y >"${R}/out" 2>&1 || written=$?
check 'an uninstall that comes through a pipe runs' gone /opt/redgres /etc/redgres
check 'and reads the pipe to its end, so that curl reports no error' eval '[[ "${written}" -eq 0 ]] && gone /not-written'
check 'and removes the copy it made of itself' test "$(copies)" == "${before}"

new_host app-only-purge-app-host
uninstall -y --app-only --purge-config --purge-state
check 'app-only purge on an app-only host leaves nothing, so the user goes too' gone /etc/redgres /var/lib/redgres /user

# --- AlmaLinux ---
alma=1
alma_cluster() { # VERSION
  mkdir -p "${R}/var/lib/pgsql/$1/"{data/base,backups} "${R}/etc/postgresql/$1/main/conf.d"
  echo "$1" >"${R}/var/lib/pgsql/$1/data/PG_VERSION"
  : >"${R}/var/lib/pgsql/$1/data/postgresql.conf"
  : >"${R}/etc/postgresql/$1/main/postgresql.conf"
  printf 'postgresql%s\n' "$1" "$1-server" "$1-libs" >>"${R}/packages"
}
alma_files() {
  mkdir -p "${R}"/etc/{yum.repos.d,pki/rpm-gpg,logrotate.d,pgbouncer} "${R}/var/log/pgbouncer" "${R}"/var/cache/dnf/{redgres-postgresql-18-0a1b,baseos-0a1b}
  touch "${R}"/etc/yum.repos.d/{redgres-postgresql,docker-ce,almalinux}.repo "${R}/etc/pki/rpm-gpg/redgres-pgdg.asc" "${R}/etc/logrotate.d/redgres-postgresql" "${R}/var/log/pgbouncer/x.log"
  echo 'auth_user = redgres_admin' >"${R}/etc/pgbouncer/pgbouncer.ini.rpmsave"
  echo pgbouncer >>"${R}/packages"
}

new_host alma-full
full_stack_files 18
manifest postgres_cluster=18/main postgres_packages=installed pgbouncer=1
alma_cluster 18
alma_files
uninstall -y
check 'AlmaLinux: the packages of Redgres go, and nothing that came with them' called '^dnf -y --setopt=clean_requirements_on_remove=False remove .*postgresql18-server'
check 'AlmaLinux: apt removes nothing' not_called '^(apt-get .*(purge|remove)|pg_dropcluster|pg_ctlcluster)'
check 'AlmaLinux: cluster, settings and PgBouncer are gone' gone /var/lib/pgsql /etc/postgresql /etc/pgbouncer /var/log/postgresql /var/log/pgbouncer /var/lib/redgres-install
check 'AlmaLinux: so are the files that no package owns' gone /etc/yum.repos.d/redgres-postgresql.repo /etc/pki/rpm-gpg/redgres-pgdg.asc /etc/logrotate.d/redgres-postgresql
check 'AlmaLinux: and what dnf kept of that repository' gone /var/cache/dnf/redgres-postgresql-18-0a1b
check 'AlmaLinux: the other repositories stay' kept /etc/yum.repos.d/docker-ce.repo /etc/yum.repos.d/almalinux.repo /var/cache/dnf/baseos-0a1b

new_host alma-with-foreign
full_stack_files 18
manifest postgres_cluster=18/main postgres_packages=installed pgbouncer=1
alma_cluster 18
alma_cluster 17
alma_files
uninstall -y
check 'AlmaLinux: the cluster of somebody else keeps its data' kept /var/lib/pgsql/17/data/PG_VERSION /etc/postgresql/17/main/postgresql.conf
check 'AlmaLinux: and the packages stay with it' not_called '^dnf .*remove.*postgresql'
check 'AlmaLinux: the cluster of Redgres is gone' gone /var/lib/pgsql/18/data/PG_VERSION /etc/postgresql/18
check 'AlmaLinux: its unit was turned off first' called '^systemctl disable --now postgresql-18.service'

# A server whose data is somewhere else. ARGS: UNIT, what systemd shows of it
alma_unit() {
  mkdir -p "${R}"/{show,enabled,active}
  echo 'ExecStart=/usr/bin/postgres' >"${R}/etc/systemd/system/$1"
  printf '%s\n' "${@:2}" >"${R}/show/$1"
}
alma_data() { # DIRECTORY VERSION
  mkdir -p "${R}$1"
  echo "$2" >"${R}$1/PG_VERSION"
}
alma_host() { # NAME
  new_host "$1"
  full_stack_files 18
  manifest postgres_cluster=18/main postgres_packages=installed pgbouncer=1
  alma_cluster 18
  alma_files
}
alma_process() { # FOLDER it runs in
  mkdir -p "${R}/proc/77/ns"
  ln -s "$(readlink /proc/self/ns/pid)" "${R}/proc/77/ns/pid"
  ln -s "$1" "${R}/proc/77/cwd"
  echo 77 >"${R}/running"
}
# The usual way, a drop-in; the command; a file; a server that is off and one that runs.
for how in environment command file off no-disk running; do
  alma_host "alma-elsewhere-${how}"
  printf 'postgresql17%s\n' '' -server >>"${R}/packages"
  where='/srv/pg 17'
  [[ "${how}" == environment ]] || where=/srv/pg17
  alma_data "${where}" 17
  shown='ExecStart={ path=/usr/pgsql-17/bin/postgres ; argv[]=/usr/pgsql-17/bin/postgres -D ${PGDATA} ; ignore_errors=no ; }'
  case "${how}" in
    environment) alma_unit postgresql-17.service "${shown}" "Environment=PGDATA=/var/lib/pgsql/17/data/ LANG=C \"PGDATA=${R}${where}/\"" ;;
    command) alma_unit shop-db.service "${shown/\$\{PGDATA\}/${R}${where}}" "Environment=PGDATA=/var/lib/pgsql/17/data" ;;
    file)
      echo "PGDATA='${R}${where}'" >"${R}/etc/pg17.env"
      alma_unit postgresql@shop.service "${shown}" "EnvironmentFiles=${R}/etc/pg17.env (ignore_errors=no)" ;;
    off | no-disk) alma_unit postgresql-17.service "${shown}" "Environment=PGDATA=${R}${where}" ;;
    running) alma_process "${R}${where}" ;;
  esac
  [[ "${how}" == @(off|running) ]] || : >"${R}/enabled/$(ls "${R}/show")"
  [[ "${how}" != no-disk ]] || rm "${R}${where}/PG_VERSION"
  uninstall -y
  check "AlmaLinux: a PostgreSQL with its data elsewhere counts as one that stays (${how})" printed "kept (not created by Redgres): ${R}${where}"
  check "AlmaLinux: so all packages stay, and that of Redgres is gone (${how})" test "$(grep -c '^dnf .*remove.*postgresql' "${R}/calls") $(ls "${R}/var/lib/pgsql/18/data" | wc -l)" = '0 0'
  check "AlmaLinux: and its unit was not stopped (${how})" not_called '^systemctl .*(disable|stop).*(17|shop)'
done

alma_host alma-container
mkdir -p "${R}/proc/77/ns"
ln -s 'pid:[1]' "${R}/proc/77/ns/pid"
ln -s /var/lib/postgresql/data "${R}/proc/77/cwd"
echo 77 >"${R}/running"
alma_unit backup.service 'ExecStart={ path=/usr/bin/pg_dump ; argv[]=/usr/bin/pg_dump -Upostgres ; }'
uninstall -y
check 'AlmaLinux: a PostgreSQL in a container holds nothing back' called '^dnf .*remove.*postgresql18-server'

alma_host alma-strange-name
alma_data $'/srv/\e]0;x' 17
alma_process "${R}"$'/srv/\e]0;x'
uninstall -y
check 'AlmaLinux: the name of a folder writes no commands to the terminal' printed "kept (not created by Redgres): ${R}/srv/?]0;x"

# Anybody can start a program called postgres, in a folder with any name, and end it after
# the list is made: a folder that is in use is never emptied.
alma_host alma-chosen
mkdir -p "${R}/tmp/a"$'\n'"${R}/srv/dumps" "${R}/srv/dumps"
touch "${R}/srv/dumps/keep" "${R}/tmp/a"$'\n'"${R}/srv/dumps/PG_VERSION"
alma_process "${R}/tmp/a"$'\n'"${R}/srv/dumps"
: >"${R}/ends"
uninstall -y --purge-all-databases
check 'AlmaLinux: a line break in a folder names no second one' kept /srv/dumps/keep
check 'AlmaLinux: and the list has it on one line' printed "/tmp/a?${R}/srv/dumps"
alma_host alma-no-data
mkdir -p "${R}/srv/dumps"
touch "${R}/srv/dumps/keep"
alma_process "${R}/srv/dumps"
: >"${R}/ends"
uninstall -y --purge-all-databases
check 'AlmaLinux: a folder without PG_VERSION is no data folder' kept /srv/dumps/keep
check 'AlmaLinux: and holds no package back' called '^dnf .*remove.*postgresql18-server'
if [[ "${EUID}" -eq 0 ]]; then
  for what in folder file link; do
    alma_host "alma-not-theirs-${what}"
    alma_data /srv/dumps 17
    touch "${R}/srv/dumps/keep"
    case "${what}" in
      folder) chown 4321 "${R}/srv/dumps" ;;
      file) chown 4321 "${R}/srv/dumps/PG_VERSION" ;;
      link) mv "${R}/srv/dumps/PG_VERSION" "${R}/srv/17"; ln -s ../17 "${R}/srv/dumps/PG_VERSION" ;;
    esac
    alma_unit shop-db.service "Environment=PGDATA=${R}/srv/dumps"
    uninstall -y --purge-all-databases
    check "AlmaLinux: a folder that is not of the account of the server is not emptied (${what})" kept /srv/dumps/keep
    check "AlmaLinux: and the list says why (${what})" printed "kept (not a data folder of the account postgres): ${R}/srv/dumps"
  done
fi
# It was a data folder when the list was made, and is none any more after the question.
alma_host alma-later
alma_data /srv/dumps 17
touch "${R}/srv/dumps/keep"
alma_unit shop-db.service "Environment=PGDATA=${R}/srv/dumps"
echo "rm -f '${R}/srv/dumps/PG_VERSION'" >"${R}/on-disable"
uninstall -y --purge-all-databases
check 'AlmaLinux: the look is repeated right before the folder is emptied' kept /srv/dumps/keep

alma_host alma-own
alma_data /var/lib/pgsql/data 13
echo postgresql-server >>"${R}/packages"
uninstall -y
check 'AlmaLinux: the PostgreSQL of AlmaLinux keeps its data' kept /var/lib/pgsql/data/PG_VERSION
check 'AlmaLinux: and every package' not_called '^dnf .*remove.*postgresql'

alma_host alma-other-packages
printf 'postgresql%s\n' -server 17 17-server >>"${R}/packages"
uninstall -y
check 'AlmaLinux: only the packages of the version of Redgres go' test "$(grep postgresql "${R}/packages" | tr '\n' ' ')" = 'postgresql-server postgresql17 postgresql17-server '
check 'AlmaLinux: the home that the others need stays' kept /var/lib/pgsql
check 'AlmaLinux: the folder of the removed version and its repository do not' gone /var/lib/pgsql/18 /etc/postgresql /etc/yum.repos.d/redgres-postgresql.repo

# psycopg2 came with PgBouncer; php is a program of the owner.
for who in ours theirs; do
  alma_host "alma-library-${who}"
  printf '%s\n' python3-psycopg2 pgbouncer postgresql18-server >"${R}/needs-libpq"
  printf '%s\n' bash pgbouncer postgresql18-server >"${R}/user-installed"
  [[ "${who}" == ours ]] || echo php-pgsql | tee -a "${R}/needs-libpq" >>"${R}/user-installed"
  uninstall -y
  check "AlmaLinux: PostgreSQL goes, whoever needs its library (${who})" called '^dnf .*remove postgresql18 .*postgresql18-server'
  if [[ "${who}" == ours ]]; then
    check 'AlmaLinux: the library goes, too, when only PgBouncer of Redgres needs it' called '^dnf .*remove .*postgresql18-libs'
  else
    check 'AlmaLinux: the library stays for a program of the owner, with its repository' kept /etc/yum.repos.d/redgres-postgresql.repo /etc/pki/rpm-gpg/redgres-pgdg.asc
    check 'AlmaLinux: and dnf is not asked to remove it' not_called '^dnf .*remove .*postgresql18-libs'
    check 'AlmaLinux: the list says so' printed 'except the client library, which another program needs'
    check 'AlmaLinux: and nothing is reported as left over' not_printed 'still installed'
  fi
done
alma_host alma-library-pgbouncer
sed -i '/pgbouncer/d' "${R}/var/lib/redgres-install/manifest"
echo pgbouncer | tee "${R}/needs-libpq" >"${R}/user-installed"
uninstall -y
check 'AlmaLinux: a PgBouncer that is not of Redgres keeps its library as well' not_called '^dnf .*remove .*(postgresql18-libs|pgbouncer)'

alma_host alma-moved
alma_unit postgresql-18.service "Environment=PGDATA=${R}/srv/pg18"
alma_data /srv/pg18 18
mkdir -p "${R}/etc/pki/tls/private"
touch "${R}/etc/pki/tls/private/ssl-cert-snakeoil."{key,pem}
uninstall -y
check 'AlmaLinux: a cluster whose unit points elsewhere is left alone, with settings and certificate' kept /etc/pki/tls/private/ssl-cert-snakeoil.key /srv/pg18/PG_VERSION /etc/postgresql/18/main/postgresql.conf /var/lib/pgsql/18/data/PG_VERSION
check 'AlmaLinux: and says why' printed 'kept (its unit uses another data folder): 18/main'
check 'AlmaLinux: and its unit' not_called '^systemctl .*(disable|stop).*postgresql-18'

alma_host alma-link
mkdir -p "${R}/srv/of-root"
touch "${R}/srv/of-root/"{.root-only,keep}
rm -r "${R}/var/lib/pgsql/18/data"
ln -s "${R}/srv/of-root" "${R}/var/lib/pgsql/18/data"
uninstall -y
check 'AlmaLinux: a link in place of the data does not lead root elsewhere' kept /srv/of-root/keep
check 'AlmaLinux: postgres deletes its data itself' called '&& "\$@" _ .*/18/data bash -c find '

alma_host alma-ports
printf '%s\n' 4711 /var/lib/pgsql/18/data 1790000000 5433 /run/postgresql >"${R}/var/lib/pgsql/18/data/postmaster.pid"
uninstall -y
check 'AlmaLinux: the names of the databases come from the cluster that goes' called '^setpriv .* psql .* -p 5433 '
check 'AlmaLinux: and are listed' printed 'databases: orders, postgres'

alma_host alma-everything
alma_unit shop-db.service "Environment=PGDATA=${R}/srv/pg17"
: >"${R}/enabled/shop-db.service"
alma_data /srv/pg17 17
echo postgresql17-server >>"${R}/packages"
uninstall -y --purge-all-databases
check 'AlmaLinux: --purge-all-databases also finds the data elsewhere' gone /srv/pg17/PG_VERSION
check 'AlmaLinux: after it turned off its unit' called '^systemctl disable --now shop-db.service'
check 'AlmaLinux: and removes the packages of every version' called '^dnf .*remove.*postgresql17-server'

new_host alma-app-only
alma_cluster 18
alma_files
uninstall -y
check 'AlmaLinux: a host without the database part of Redgres keeps all of it' kept /var/lib/pgsql/18/data/PG_VERSION /etc/postgresql/18/main/postgresql.conf /etc/pgbouncer/pgbouncer.ini.rpmsave
check 'AlmaLinux: and its packages' not_called '^dnf .*remove'
alma=''

printf 'uninstall_scope_failures=%s\n' "${failures}"
[[ "${failures}" -eq 0 ]]
