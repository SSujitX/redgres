#!/usr/bin/env bash
# A server for the tests of uninstall.sh: the whole real script with every absolute path
# moved below a temporary root, and system commands replaced by fakes that keep a small
# model of the host (clusters, packages, containers, accounts). Loaded by
# uninstall_scope_test.sh and uninstall_question_test.sh.
# shellcheck disable=SC2034 # the tests read rc and written
set -euo pipefail

repo="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
work="$(mktemp -d "${TMPDIR:-/tmp}/redgres-uninstall-host.XXXXXX")"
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
  pg_lsclusters)
    [[ ! -e "${R}/slow-look" ]] || sleep 1
    cat "${R}/clusters"
    ;;
  pg_dropcluster)
    [[ ! -e "${R}/drop-fails" ]] || exit 1
    [[ ! -e "${R}/slow" ]] || sleep 30
    [[ "$1" != --stop ]] || shift
    [[ -e "${R}/etc/postgresql/$1/$2/postgresql.conf" ]] || { echo 'Error: specified cluster does not exist' >&2; exit 1; }
    awk -v v="$1" -v n="$2" '!($1 == v && $2 == n)' "${R}/clusters" >"${R}/clusters.next"
    mv "${R}/clusters.next" "${R}/clusters"
    rm -rf "${R}/var/lib/postgresql/$1/$2" "${R}/etc/postgresql/$1/$2"
    ;;
  setsid) exec "${@:2}" ;;
  setpriv)
    while [[ "$1" == --* ]]; do shift; done
    [[ " $* " != *' psql '* ]] || { cat "${R}/databases" 2>/dev/null || printf '9000000 orders\0007500000 postgres\0'; exit 0; }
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
      *'${Depends}'*)
        awk 'FILENAME ~ /needs$/ { needs[$1] = needs[$1] ", " $2 ":any | other"; next } FILENAME ~ /provides$/ { gives[$1] = $2 " (= 1.0)"; next }
          { print $1 "\t, libc6 (>= 2.36)" needs[$1] "\t" gives[$1] }' "${R}/needs" "${R}/provides" "${R}/packages"
        ;;
      *'${Recommends}'*)
        awk -F '\t' 'NR == FNR { likes[$1] = $2; next } { print $1 "\tinstall ok installed\t" likes[$1] "\tamd64" }' "${R}/recommends" "${R}/packages"
        awk -F '\t' 'NR == FNR { likes[$1] = $2; next } { print $1 "\tinstall ok installed\t" likes[$1 ":i386"] "\ti386" }' "${R}/recommends" "${R}/foreign" 2>/dev/null
        ;;
      *'${Architecture}\t${binary:Package}'*) awk 'NR == FNR { twice[$1] = 1; next } { print $1 "\tamd64\t" $1 (($1 in twice) ? ":amd64" : "") }' "${R}/foreign" "${R}/packages" 2>/dev/null ;;
      *'${Package}'*)
        awk -v want="$(cat "${R}/want" 2>/dev/null || echo install)" '{ print $1 "\t" want " ok installed" }' "${R}/packages"
        sed 's/$/\tdeinstall ok config-files/' "${R}/settings-left" 2>/dev/null
        sed 's/$/\tinstall ok installed\ti386/' "${R}/foreign" 2>/dev/null
        sed 's/$/\tpurge ok half-installed/' "${R}/half-gone" 2>/dev/null
        ;;
      *'binary:Package'*) awk '{ print $1 " installed" }' "${R}/packages" ;;
      *) grep -Fxq -- "${!#}" "${R}/packages" && printf '%s ok installed' "$(cat "${R}/want" 2>/dev/null || echo install)" ;;
    esac
    ;;
  dpkg)
    [[ "$*" != --print-architecture ]] || echo amd64
    if [[ "$*" == *--no-act* ]]; then
      rc=0
      while read -r who; do
        [[ " $* " != *" ${who} "* ]] || { echo "dpkg: error: --purge needs a valid package name but '${who}' is not: ambiguous package name" >&2; exit 2; }
      done <"${R}/foreign"
      while read -r who what; do
        [[ " $* " != *" ${what} "* || " $* " == *" ${who} "* ]] || ! grep -Fxq -- "${who}" "${R}/packages" || {
          printf 'dpkg: dependency problems prevent removal of %s:\n %s depends on %s.\n\ndpkg: error processing package %s (--purge):\n dependency problems - not removing\n' "${what}" "${who}" "${what}" "${what}" >&2
          rc=1
        }
      done <"${R}/needs"
      exit "${rc}"
    fi
    ;;
  apt-mark) [[ ! -e "${R}/no-answer" ]] && cat "${R}/by-hand" || exit 1 ;;
  apt-get)
    if [[ " $* " == *' -s '* ]]; then
      for word in "${@:4}"; do printf 'Purg %s [1.0]\n' "${word}"; done
      cat "${R}/more-goes" 2>/dev/null
    elif [[ " $* " == *' purge '* ]]; then
      [[ ! -e "${R}/purge-fails" ]] || { cat "${R}/purge-fails"; exit 100; }
      for word in "$@"; do grep -Fxv -- "${word}" "${R}/packages" >"${R}/packages.next"; mv "${R}/packages.next" "${R}/packages"; done
      [[ " $* " != *' postgresql-common '* ]] || rm -rf "${R}/usr/share/postgresql-common"
    fi
    ;;
  rpm)
    case "$*" in
      *INSTALLTID* | *VENDOR*) ;;
      *RECOMMENDNAME*) awk -F '\t' '{ print $1 "\tlib-of-" $2 }' "${R}/recommends" ;;
      *REQUIRENAME*) for word in "${@:4}"; do sed -n "s/^${word} /lib-of-/p" "${R}/needs"; done ;;
      '-qf '*) exit 1 ;;
      '-qa --qf %{NAME} %{VERSION}'*)
        sed 's/$/ 1.0-1 x86_64/' "${R}/packages"
        sed 's/$/ 1.0-1 i686/' "${R}/foreign" 2>/dev/null
        ;;
      '-e --test --allmatches '*)
        rc=0
        while read -r who what; do
          [[ " $* " != *" ${what} "* || " $* " == *" ${who} "* ]] || ! grep -Fxq -- "${who}" "${R}/packages" || {
            [[ "${rc}" -ne 0 ]] || echo 'error: Failed dependencies:' >&2
            # A rule in brackets, as rpm has them for Python.
            [[ "${who}" != rich* ]] || printf '\t(lib-of-%s(x) < 4~~ with lib-of-%s(x) >= 2.5) is needed by (installed) %s-1.0-1.noarch\n' "${what}" "${what}" "${who}" >&2
            [[ "${who}" == rich* ]] || printf '\tlib-of-%s >= 1 is needed by (installed) %s-1.0-1.x86_64\n' "${what}" "${who}" >&2
            rc=1
          }
        done <"${R}/needs"
        exit "${rc}"
        ;;
      *--whatprovides*)
        rc=0
        for word in "${@:5}"; do [[ "${word}" == lib-of-* && "${word}" != *' '* ]] && { word="${word%(x)}"; echo "${word#lib-of-}"; } || rc=1; done
        exit "${rc}"
        ;;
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
    [[ "$*" != *--userinstalled* ]] || sed 's/^[^ ]*$/user &/' "${R}/user-installed" 2>/dev/null
    if [[ " $* " == *' remove '* ]]; then
      for word in "$@"; do grep -Fxv -- "${word}" "${R}/packages" >"${R}/packages.next"; mv "${R}/packages.next" "${R}/packages"; done
    fi
    ;;
  docker)
    [[ ! -e "${R}/docker-silent" ]] || exit 1
    case "$*" in
      'ps -a --format {{.ID}}'*) cat "${R}/containers" ;;
      'ps -a --format {{.Names}}|'*) cut -d'|' -f2- "${R}/containers" ;;
      'ps -a --filter network=redgres '*) cat "${R}/guests" 2>/dev/null ;;
      'ps -a --format {{.Names}}') cut -d'|' -f2 "${R}/containers" ;;
      'images --format {{.ID}}'*) tr '|' ' ' <"${R}/images" ;;
      'images --format'*) cut -d'|' -f2- "${R}/images" ;;
      'volume ls'*) cat "${R}/volumes" ;;
      'network ls'*) printf 'bridge|\nhost|\nnone|\n'; cat "${R}/networks" ;;
      'info --format'*) echo inactive ;;
      'inspect -f {{.State.Running}}'*) grep -q "|${!#}|" "${R}/containers" && echo true ;;
      'exec -i redgres-redis'*) cat >"${R}/redis-in"; printf 'OK\r\n# Keyspace\r\ndb0:keys=1200,expires=0\r\ndb3:keys=4,expires=0\r\n' ;;
      'rm -f -v '*)
        [[ ! -e "${R}/rm-fails" ]] || exit 1
        for word in "${@:4}"; do
          sed -i "/^${word}|/d" "${R}/containers"
          # The unnamed volumes of a container go with it, and only here.
          while IFS='|' read -r _ mounted; do sed -i "/^${mounted}|/d" "${R}/volumes"; done < <(grep "^${word}|" "${R}/mounts" 2>/dev/null)
        done
        ;;
      'inspect -f {{range .Mounts}}'*) sed -n "s/^${!#}|//p" "${R}/mounts" 2>/dev/null ;;
      'compose '*' down '*) [[ -e "${R}/rm-fails" ]] || sed -i '/|redgres$/d' "${R}/containers" ;;
      'rmi '*) for word in "${@:2}"; do sed -i "/^${word}|/d" "${R}/images"; done ;;
    esac
    ;;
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
      start) [[ ! -e "${R}/on-start" ]] || bash "${R}/on-start" ;;
    esac
    ;;
  id | getent)
    case "${!#}" in
      redgres*) [[ -e "${R}/user" ]] || exit 2 ;;
      *) grep -Fxq -- "${!#}" "${R}/accounts" || exit 2 ;;
    esac
    ;;
  userdel | groupdel)
    case "$1" in
      redgres*) [[ "${me}" == groupdel ]] || rm -f "${R}/user" ;;
      *) sed -i "/^$1\$/d" "${R}/accounts" ;;
    esac
    ;;
  swapoff)
    [[ ! -e "${R}/swap-stays" ]] || exit 1
    sed -i "\\#^$1 #d" "${R}/proc/swaps"
    ;;
  hostnamectl) echo "$2" >"${R}/proc/sys/kernel/hostname" ;;
  iptables) [[ "$*" != *'-t nat -S' ]] || printf '%s\n' '-P PREROUTING ACCEPT' '-N DOCKER' '-N MINE' '-N DOCKER_MINE' '-A PREROUTING -m addrtype --dst-type LOCAL -j DOCKER' '-A PREROUTING -j MINE' '-A OUTPUT -j DOCKER_MINE' '-A DOCKER_MINE -j RETURN' ;;
  ufw) cat "${R}/ufw-status" 2>/dev/null || echo 'Status: inactive' ;;
  firewall-cmd | firewall-offline-cmd)
    [[ "${me}" == firewall-offline-cmd || ! -e "${R}/firewalld-stopped" ]] || exit 252
    case "$*" in
      --reload) : >"${R}/zones-now" ;;
      --get-zones) echo "public $(sed -n 's/^\([a-z]*\) .*/\1/p' "${R}/zones-now" 2>/dev/null | tr '\n' ' ')" ;;
      --list-all-zones) cat "${R}/zones" "${R}/zones-now" 2>/dev/null ;;
      *--list-all-zones) cat "${R}/zones" ;;
    esac
    ;;
  curl) cp "${R}/download" "${!#}" 2>/dev/null || exit 1 ;;
esac
exit 0
FAKE
chmod +x "${fake}/fake"
for name in pg_lsclusters pg_dropcluster pg_ctlcluster setsid setpriv pgrep dpkg-query dpkg apt-get docker systemctl id getent userdel groupdel hostnamectl ip iptables ip6tables ctr apt-mark ufw firewall-cmd firewall-offline-cmd ss curl certbot sudo swapoff; do
  ln -s fake "${fake}/${name}"
done
ln -s fake "${fake}/rpm"
ln -s fake "${fake}/dnf"

# Nothing of Redgres is here. R is the fake root.
empty_host() {
  R="${work}/$1"
  export R
  mkdir -p "${R}/proc/sys/"{kernel,net/ipv4/conf/all} "${R}"/{etc/systemd/system,var/lib,root,tmp}
  : >"${R}/calls"
  touch "${R}/"{clusters,packages,foreign,zones,needs,provides,recommends,by-hand,containers,images,volumes,networks,accounts}
  echo web1 >"${R}/proc/sys/kernel/hostname"
  echo 1 >"${R}/proc/sys/net/ipv4/ip_forward"
  echo 1 >"${R}/proc/sys/net/ipv4/conf/all/accept_redirects"
  printf '127.0.0.1 localhost\n' >"${R}/etc/hosts"
  printf 'MemTotal: 954368 kB\nMemAvailable: 700000 kB\n' >"${R}/proc/meminfo"
  echo 'Filename Type Size Used Priority' >"${R}/proc/swaps"
}
# App-only host unless the caller adds more.
new_host() {
  empty_host "$1"
  mkdir -p "${R}"/{opt/redgres/releases,etc/redgres/secrets,var/lib/redgres/secrets,var/lib/redgres-tls,usr/libexec/redgres,etc/systemd/system,root}
  : >"${R}/user"
  printf 'c1|redisinsight|\nc2|redgres-redis|redgres\n' >"${R}/containers"
  echo 'REDGRES_ENVIRONMENT=production' >"${R}/etc/redgres/redgres.env"
  local name
  for name in cloudflare-api-token cloudflared-tunnel-token certbot-dns.ini cloudflare-oauth-token.json; do
    echo secret >"${R}/var/lib/redgres/secrets/${name}"
  done
  echo db >"${R}/var/lib/redgres/redgres.db"
  for name in redgres.service cloudflared-redgres.service cloudflared-redgres.path redgres-tls-issue.path redgres-tls-issue.timer redgres-bootstrap-ufw-remove.path redgres-backup.service redgres-backup-due.service redgres-backup.timer redgres-backup.path redgres-restore.path redgres-restore.service redgres-copies.socket redgres-copies.service redgres-terminal.socket redgres-terminal.service redgres-logs.socket redgres-logs@.service redgres-logs-tidy.service redgres-logs-tidy.timer redgres-logs-tidy.path redgres-care.service redgres-care.timer redgres-care.path redgres-access.path redgres-access.timer redgres-access.service redgres-access-again.service redgres-console.socket redgres-pgadmin.socket redgres-redisinsight.socket redgres-setup.socket redgres-ports.service redgres-ports-idle@.service; do
    : >"${R}/etc/systemd/system/${name}"
  done
  mkdir -p "${R}/etc/systemd/system/redgres.service.d"
  : | tee "${R}/etc/systemd/system/redgres.service.d/redgres.conf" >"${R}/usr/libexec/redgres/ports.sh"
  mkdir -p "${R}/var/lib/redgres-terminal" "${R}/var/lib/redgres-care"
  echo '{}' | tee "${R}/var/lib/redgres-care/state.json" >"${R}/var/lib/redgres/server-care.request"
  mkdir -p "${R}/var/lib/redgres-backup/private" "${R}/var/lib/redgres/"{incoming,opened/0123456789abcdef0123456789abcdef}
  echo '{"id":"0123456789abcdef0123456789abcdef","started_at":"x","ended_at":"y"}' >"${R}/var/lib/redgres-backup/restore.json"
  touch "${R}/var/lib/redgres/"{backup.request,restore.request,backup.stop,backup-schedule.json} "${R}/var/lib/redgres/opened/0123456789abcdef0123456789abcdef/vault-key"
  mkdir -p "${R}/var/lib/redgres-access"
  echo '{"open":false}' >"${R}/var/lib/redgres-access/postgres.result"
  mkdir -p "${R}/etc/redgres/copies"
  echo secret | tee "${R}/etc/redgres/copies/settings.json" >"${R}/etc/redgres/copies/sftp-key"
  echo '{}' >"${R}/var/lib/redgres-backup/copies.json"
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
  mkdir -p "${R}/var/lib/redgres/redis/data" "${R}/var/lib/redgres/"{pgadmin,redisinsight-door}
  echo aof >"${R}/var/lib/redgres/redis/data/users.acl"
  echo p >"${R}/var/lib/redgres/secrets/pgadmin.master"
  mkdir -p "${R}/etc/redgres/"{pgadmin,redisinsight}
  echo x >"${R}/etc/redgres/redisinsight/door.js"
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
# As the installer leaves it on a server with little memory. ARG: how many kB of it are in use
swap_file() {
  head -c 4096 /dev/zero >"${R}/var/lib/redgres.swap"
  : >"${R}/etc/systemd/system/var-lib-redgres.swap.swap"
  echo "${R}/var/lib/redgres.swap file 1048572 $1 -2" >>"${R}/proc/swaps"
}
manifest() {
  mkdir -p "${R}/var/lib/redgres-install"
  printf '%s\n' "$@" >"${R}/var/lib/redgres-install/manifest"
  chmod 600 "${R}/var/lib/redgres-install/manifest"
}
# What the installer writes down since 1.4. BEFORE is a list of lines, the rest came with us.
record() { # BEFORE PACKAGE...
  mkdir -p "${R}/var/lib/redgres-install"
  local before="${1//path \//path ${R}/}"
  printf '%s\n' "${before//empty \//empty ${R}/}" end >"${R}/var/lib/redgres-install/before"
  printf '%s\n' "${@:2}" >"${R}/var/lib/redgres-install/brought"
  chmod 600 "${R}/var/lib/redgres-install/"{before,brought}
}
# Set by a case that needs another way to start the script.
prepare() {
  sed -e "s#^PATH=.*#PATH=${fake}:/usr/bin:/bin#" \
    -e "s#0:600#$(id -u):600#g" \
    -e 's#\[\[ "${EUID}" -eq 0 \]\]#true#' -e 's#"${EUID}" -ne 0#1 -ne 1#' \
    -e "s#/usr/bin/certbot#${fake}/certbot#g" -e "s#command -v docker#command -v ${fake}/docker#" \
    -e "s#\([<>(\"' =]\|^\|}\)/\(opt\|etc\|var\|root\|run\|home\)/#\1${R}/\2/#g" -e "s#\"/proc/\\\${pid}/#\"${R}/proc/\\\${pid}/#g" \
    -e "s#\([\"' ]\|=\)/usr/\(libexec/redgres\|libexec/docker\|share/docker-ce\|share/containers\|share/zsh\|local/bin/redgres\|local/etc/cloudflared\|share/postgresql-common\|share/keyrings\|lib/firewalld\)#\1${R}/usr/\2#g" \
    -e "s#\([<>]\)/proc/sys/#\1${R}/proc/sys/#g" -e "s# /proc/\(swaps\|meminfo\)# ${R}/proc/\1#g" -e "s#find / #find ${R}/ #" -e "s#find \(/usr \)*/etc -xdev#find ${R}/usr ${R}/etc -xdev#" -e "s#^    /tmp/\*|#    ${R}/tmp/*|#" -e "s#/tmp/redgres-\(cmd\|dev\|update\|uninstall-\(log\|keys\|{\)\)#${R}/tmp/redgres-\1#g" \
    "${repo}/uninstall.sh" >"${R}/uninstall.sh"
  [[ -z "${alma:-}" ]] || sed -i '/^redgres_uninstall_is_rhel() {/,/^}/s/^  .*/  true/' "${R}/uninstall.sh"
}
uninstall() {
  prepare
  rc=0
  HOME="${R}/home" SUDO_USER='' REDGRES_UNINSTALL_FROM_FILE=1 bash "${R}/uninstall.sh" "$@" </dev/null >"${R}/out" 2>&1 || rc=$?
}
