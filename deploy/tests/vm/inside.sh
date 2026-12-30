#!/usr/bin/env bash
# The part of run.sh that runs on the virtual machine, as root, from /root/vm.
# usage: inside.sh prepare REPOSITORY COMMIT | clone | install VERSION | host | kernel | selinux |
#                  limits [updated] | comes-back | older | update VERSION | rollback VERSION | remove | move VERSION FILE | later DATABASE |
#                  artifacts | trouble
# Prints one line "ok ..." or "not ok ..." for each check, and never a password.
# Another script of this folder can take the functions with ". ./inside.sh".
set -uo pipefail
cd /root/vm || exit 1
# shellcheck disable=SC1091
. /etc/os-release
# The oldest system of each kind begins with the versions of before, and the new server that
# gets its backup has the newest. So both are installed for real, and the way between them.
[[ "${1:-}" != move ]] || touch newest
pg=19 redis=8.12 pgbouncer=fresh
case "${ID}-${VERSION_ID}" in
  ubuntu-22.04 | debian-12 | almalinux-9.*) [[ -e newest ]] || pg=18 redis=8.2 ;;
esac
# Another cycle can ask for others, with one line such as "17 8.2 disabled".
[[ ! -s wanted ]] || read -r pg redis pgbouncer <wanted
pooler=pgbouncer
[[ "${pgbouncer}" != disabled ]] || pooler=''
if [[ "${ID}" == almalinux ]]; then
  pg_unit="postgresql-${pg}" pg_boot="postgresql-${pg}" firewall=firewalld
else
  pg_unit="postgresql@${pg}-main" pg_boot=postgresql firewall=ufw
fi
limits_file="/etc/postgresql/${pg}/main/conf.d/redgres-limits.conf"
# This machine has enough memory. The swap file of a small one is a part of the rehearsal.
export REDGRES_SWAP_BELOW_KB=99999999

# is NAME WANT GOT
is() {
  if [[ "$3" == "$2" ]]; then echo "ok     $1"; else echo "not ok $1: $(head -c 600 <<<"$3" | tr '\n' ' ')"; fi
}

# try NAME COMMAND...: how it ended and how long it took; what it said only when it failed.
try() {
  local name="$1" start="${SECONDS}" rc=0
  shift
  "$@" >last.log 2>&1 </dev/null || rc=$?
  if [[ "${rc}" -eq 0 ]]; then
    echo "ok     ${name}, $((SECONDS - start)) s"
  else
    echo "not ok ${name}: ended with ${rc} after $((SECONDS - start)) s"
    tail -n 40 last.log | ./console.py hide
  fi
  return "${rc}"
}

# UFW ends its unit after it has set the rules on some systems, so ask UFW itself.
firewall_is_on() {
  if [[ "${firewall}" == ufw ]]; then
    ufw status | head -n 1
  else
    firewall-cmd --state 2>/dev/null
  fi | sed 's/^Status: active$/on/; s/^running$/on/'
}

firewall_rules() {
  if [[ "${firewall}" == ufw ]]; then
    ufw show added
  else
    firewall-cmd --list-all-zones
    firewall-cmd --permanent --list-all-zones
  fi
}

# What this machine is, for the comparison after the uninstall: without the tools of this test.
state() {
  HOST_STATE_SKIP='/root/vm /root/release /home/offsite' ./host_state.sh "$@"
}

release() {
  echo "/root/release/redgres_$1_linux_amd64.tar.gz"
}

prepare() {
  cloud-init status --wait >/dev/null 2>&1
  echo "       ${PRETTY_NAME}, kernel $(uname -r), systemd $(systemctl --version | awk 'NR == 1 { print $2 }'), $(nproc) processors, $(free -m | awk '/^Mem:/ { print $2 }') MB"
  is 'a machine with its own kernel' kvm "$(systemd-detect-virt)"
  if [[ "${ID}" == almalinux ]]; then
    is 'SELinux is enforcing' Enforcing "$(getenforce)"
    is 'and stays so after a restart' SELINUX=enforcing "$(grep '^SELINUX=' /etc/selinux/config)"
    try 'the firewall of the system' dnf -y install firewalld audit git
    systemctl enable --now firewalld auditd >/dev/null 2>&1
    is 'firewalld is on' on "$(firewall_is_on)"
    is 'auditd records' active "$(systemctl is-active auditd)"
    denials >denials.before
    echo "       kinds of denials before Redgres: $(wc -l <denials.before)"
    sed 's/^/       | /' denials.before
  else
    try 'the firewall of the system' bash -c 'export DEBIAN_FRONTEND=noninteractive
      apt-get -o DPkg::Lock::Timeout=600 update && apt-get -o DPkg::Lock::Timeout=600 -y install ufw git'
    ufw allow 22/tcp >/dev/null
    ufw --force enable >/dev/null
    is 'UFW is on' on "$(firewall_is_on)"
  fi
  # This machine is the other server as well, to which the copies of the backups go.
  try 'an account for the copies' bash -c 'useradd -m offsite && install -d -m 700 -o offsite -g offsite /home/offsite/.ssh'
  try 'the state of the machine before Redgres' state save before
  printf '%s\n' "$1" "$2" >source
  clone
}

# As the guide says: as root, with umask 022, in /root/redgres.
clone() {
  local from
  mapfile -t from <source
  try 'a clone of the repository' bash -c "umask 022; mkdir /root/redgres && cd /root/redgres && git init -q &&
    git fetch -q --depth 1 '${from[0]}' '${from[1]}' && git -c advice.detachedHead=false checkout -q FETCH_HEAD"
}

# Ubuntu and Debian, right after the installation. What the image of the system had before is some
# weeks old and may wait, but nothing that Redgres brought.
nothing_waits() {
  [[ "${ID}" != almalinux ]] || return 0
  is 'postgresql-common comes from the PostgreSQL project' yes "$([[ "$(dpkg-query -W -f '${Version}' postgresql-common)" == *.pgdg* ]] && echo yes)"
  is 'nothing that came with Redgres waits as an update' '' "$(LC_ALL=C apt-get -s --with-new-pkgs upgrade 2>/dev/null |
    awk 'NR == FNR { ours[$1]; next } $1 == "Inst" && ($2 in ours) { print $2 }' /var/lib/redgres-install/brought - || echo 'apt-get did not answer')"
  # The postgresql-common of Debian 13 brought the first one. A newer one of it brings the second.
  is 'no programs to build with came along' '' "$(dpkg-query -W -f '${db:Status-Status} ${Package}\n' postgresql-common-dev make-guile 2>/dev/null |
    awk 'NR == FNR { ours[$1]; next } $1 == "installed" && ($2 in ours) { print $2 }' /var/lib/redgres-install/brought -)"
}

# On a terminal, because the installer shows the link for the account only there. A release
# from before the link has its password there.
installer() {
  script -qec "cd /root/redgres && ./deploy/install.sh --non-interactive --mode fresh-postgres --postgres-version ${pg} \
    --redis-mode fresh --redis-version ${redis} --pgbouncer-mode ${pgbouncer} --release-tarball $(release "$1")" typescript >/dev/null </dev/null
}

install_it() {
  local start="${SECONDS}"
  installer "$1"
  local rc=$?
  tr -d '\r' <typescript | sed 's/\x1b\[[0-9;?]*[a-zA-Z]//g' >install.log
  (umask 077 && sed -n 's/^  Password  *\([^ ]*\)$/\1/p' install.log | head -n 1 >owner.pass)
  if [[ "${rc}" -ne 0 || ! -s owner.pass ]] && ! grep -q '^  http://.*/setup#' install.log; then
    echo "not ok the installation: ended with ${rc} after $((SECONDS - start)) s"
    { tail -n 30 install.log; tail -n 60 /var/lib/redgres-install/install.log; } | ./console.py hide
    return 1
  fi
  echo "ok     the installation, $((SECONDS - start)) s"
  is 'the log of the installation is only for root' 'root:root 600' "$(stat -c '%U:%G %a' /var/lib/redgres-install/install.log)"
  is 'no link in the log' 0 "$(grep -c 'setup#' /var/lib/redgres-install/install.log)"
  nothing_waits
  [[ "${2:-}" != empty ]] || return 0
  [[ -s owner.pass ]] || sed -n 's/^  http:.*\/setup#//p' install.log | ./console.py account || return 1
  /opt/redgres/current/redgres terminal on --password-stdin <owner.pass >last.log 2>&1
  is 'turn on the terminal' 0 "$?"
}

# Nothing but an owner moves the databases to another version.
versions() {
  is "PostgreSQL ${pg} and Redis ${redis} run" "${pg} ${redis}" \
    "$(runuser -u postgres -- psql -XAtc 'show server_version' 2>/dev/null | cut -d. -f1) $(docker exec redgres-redis redis-server --version | sed -E 's/.* v=([0-9]+\.[0-9]+).*/\1/')"
}

# The state that a finished installation promises, also after a restart.
host() {
  local unit bad='' secret found
  for _ in $(seq 60); do
    curl -fsS -o /dev/null http://127.0.0.1:8790/api/v1/healthz 2>/dev/null && break
    sleep 1
  done
  is 'healthz answers 200' 200 "$(curl -s -o /dev/null -w '%{http_code}' http://127.0.0.1:8790/api/v1/healthz)"
  no_request
  for unit in redgres "${pg_unit}" ${pooler} docker cloudflared-redgres.path redgres-tls-issue.path \
    redgres-bootstrap-ufw-remove.path redgres-backup.timer redgres-logs.socket redgres-terminal.socket redgres-logs-tidy.timer \
    redgres-logs-tidy.path redgres-access.path redgres-access.timer redgres-care.path redgres-care.timer systemd-journald@redgres; do
    [[ "$(systemctl is-active "${unit}")" == active ]] || bad+="${unit} $(systemctl is-active "${unit}"), "
  done
  # Only with a version that takes the requests they wait for.
  found=inactive
  [[ "$(/opt/redgres/current/redgres help 2>&1)" != *'backup restore-job'* ]] || found=active
  for unit in redgres-backup.path redgres-restore.path; do
    [[ "$(systemctl is-active "${unit}")" == "${found}" ]] || bad+="${unit} $(systemctl is-active "${unit}"), "
  done
  # It comes and goes with its path unit, from the version on that has it.
  found=inactive
  ! systemctl cat redgres-tls-issue.path | grep -qx 'Wants=redgres-tls-issue.timer' || found=active
  [[ "$(systemctl is-active redgres-tls-issue.timer)" == "${found}" ]] || bad+="redgres-tls-issue.timer $(systemctl is-active redgres-tls-issue.timer), "
  # What the timer starts every hour. Without a domain it has nothing to do, and that is no failure.
  systemctl start redgres-tls-issue.service || bad+="redgres-tls-issue.service failed, "
  found=inactive
  [[ "$(/opt/redgres/current/redgres help 2>&1)" != *'backup copies'* ]] || found=active
  [[ "$(systemctl is-active redgres-copies.socket)" == "${found}" ]] || bad+="redgres-copies.socket $(systemctl is-active redgres-copies.socket), "
  found=inactive
  [[ "$(/opt/redgres/current/redgres help 2>&1)" != *LISTEN_FDS* ]] || found=active
  for unit in redgres-console.socket redgres-pgadmin.socket redgres-redisinsight.socket redgres-setup.socket; do
    [[ "$(systemctl is-active "${unit}")" == "${found}" ]] || bad+="${unit} $(systemctl is-active "${unit}"), "
  done
  is 'every unit is active' '' "${bad}"
  versions
  is 'the firewall is on' on "$(firewall_is_on)"
  is 'they start with the system' enabled "$(systemctl is-enabled redgres docker "${pg_boot}" ${pooler} "${firewall}" 2>&1 | sort -u)"
  is 'no failed unit' '' "$(systemctl --failed --no-legend --plain | awk '{ print $1 }')"
  swap_file
  is 'the containers run' 'redgres-pgadmin redgres-redis redgres-redisinsight' "$(docker ps --format '{{.Names}}' | sort | xargs)"
  is 'databases and console listen on this machine only' '' \
    "$(ss -Hlnt | awk '{ print $4 }' | grep -E ':(5432|6432|6380|8790|5052|5542)$' | grep -v '^127\.0\.0\.1:\|^\[::1\]:')"
  # With a version that knows its socket, nothing but the console reaches Redis Insight.
  found=5542
  ! grep -aqF REDGRES_TOOL_GATE_REDISINSIGHT_SOCKET /opt/redgres/current/redgres || found=''
  is 'the port of Redis Insight' "${found}" "$(docker port redgres-redisinsight | grep -oE '[0-9]+$')"
  # Whole numbers: the name of a bridge of Docker can have 8790 in it.
  is 'the firewall opens none of them' '' "$(firewall_rules | grep -wE '5432|6432|6380|8790')"
  guests
  for secret in /etc/redgres/postgres.pass /etc/redgres/redis.pass /etc/redgres/pgadmin/pgadmin.gate; do
    found="$(journalctl --namespace=+redgres --no-pager -o cat | cat - install.log /var/lib/redgres-install/install.log | grep -cF -- "$(cat "${secret}")")"
    is "${secret##*/} is in no log" 0 "${found}"
  done
  echo "       $(free -m | awk '/^Mem:/ { print "memory: " $3 " MB used, " $7 " MB available" }'), $(df -h --output=used / | tail -n 1 | xargs) on the disk"
}

swap_file() {
  is 'the swap file is on, also after a restart' '/var/lib/redgres.swap 600 enabled' \
    "$(awk '$1 ~ /redgres/ { print $1 }' /proc/swaps) $(stat -c %a /var/lib/redgres.swap) $(systemctl is-enabled var-lib-redgres.swap.swap)"
}

# Containers of the owner reach Redis over the network "redgres" and sign in there as anybody else
# has to. The guest is the image of Redis, which is here already.
guests() {
  local image address pass=only-for-this-check
  # Not with a version from before that network.
  grep -qs redgres_redis_join_network /opt/redgres/current/installer/lib/mutate.sh || return 0
  image="$(docker inspect -f '{{ .Config.Image }}' redgres-redis)"
  address="$(docker inspect -f '{{ (index .NetworkSettings.Networks "redgres").IPAddress }}' redgres-redis)"
  is 'the console knows the address for containers' 1 "$(grep -cFx 'REDGRES_REDIS_CONTAINER_ADDRESS=redgres-redis:6379' /etc/redgres/redgres.env)"
  is 'the network for containers has no way out' true "$(docker network inspect -f '{{ .Internal }}' redgres)"
  as_admin() { { printf 'AUTH %s\n' "$(cat /etc/redgres/redis.pass)"; printf '%s\n' "$@"; } | docker exec -i redgres-redis redis-cli 2>&1 | xargs; }
  guest() { docker run --rm -i --network "$1" --entrypoint timeout "${image}" 10 redis-cli -h "$2" 2>&1 | cut -d' ' -f1 | xargs; }
  is 'a Redis user for a container' 'OK OK' "$(as_admin "ACL SETUSER vm_guest reset on >${pass} ~vm:* -@all +set +get")"
  is 'a container on the network signs in and stays below its prefix' 'OK OK NOPERM NOPERM' \
    "$(printf 'AUTH vm_guest %s\nSET vm:a 1\nSET other:a 1\nCONFIG GET dir\n' "${pass}" | guest redgres redgres-redis)"
  is 'without a password Redis refuses it' NOAUTH "$(echo 'GET vm:a' | guest redgres redgres-redis)"
  is 'a container that did not join has no way there' '' "$(echo PING | guest bridge "${address}" | grep -oE 'PONG|NOAUTH')"
  is 'the Redis user is gone again' 'OK 1 1' "$(as_admin 'DEL vm:a' 'ACL DELUSER vm_guest')"
}

# What the web process puts in the place of its request for certificates cannot keep the root
# job busy: it is removed at once, and the path unit still waits for the next request.
no_request() {
  local request=/var/lib/redgres/tls-issue.request since
  # Not with a version from before that.
  grep -qs redgres_tls_drop_request /usr/libexec/redgres/issue-tls.sh || return 0
  since="$(date '+%F %T')"
  runuser -u redgres -- mkdir "${request}"
  runuser -u redgres -- touch "${request}/x"
  for _ in $(seq 30); do
    [[ -e "${request}" ]] || break
    sleep 1
  done
  sleep 5
  is 'a folder in the place of a request for certificates is moved away' '' "$(ls -d "${request}" 2>/dev/null)"
  is 'the log says so once' 1 \
    "$(journalctl --namespace=+redgres --no-pager -o cat -u redgres-tls-issue.service --since "${since}" | grep -c 'was no request, so it was removed')"
  is 'and the next request finds its job' active "$(systemctl is-active redgres-tls-issue.path)"
  rm -rf "${request}".not-a-file.*
}

# After a restart: the machine runs the kernel that the updates brought.
kernel() {
  # shellcheck disable=SC2012
  is 'the newest kernel runs' "$(ls /boot/vmlinuz-* | sed 's/^.*vmlinuz-//' | grep -v rescue | sort -V | tail -n 1)" "$(uname -r)"
}

# Every kind of denial since this system started. What comes before auditd is in the journal.
denials() {
  {
    LC_ALL=C ausearch --input-logs -m avc,user_avc,selinux_err -ts boot -i 2>/dev/null
    journalctl -b -k -o cat --no-pager 2>/dev/null
  } | grep -E 'avc: +denied|SELINUX_ERR|invalid_context' |
    sed -E 's/^.*(avc: +denied|SELINUX_ERR)/\1/; s/ msg=audit\([^)]*\)//; s/ (pid|ppid|ino|dev|path)=[^ ]*//g' | sort -u
}

# AlmaLinux: nothing was denied, and every file has the label of the policy. What Redis makes
# in its folder gets a label for containers from the policy itself, which restorecon does not know.
selinux() {
  [[ "${ID}" == almalinux ]] || return 0
  is 'SELinux is enforcing' Enforcing "$(getenforce)"
  is 'auditd records' active "$(systemctl is-active auditd)"
  is 'SELinux denied nothing since the start of this system' '' "$(denials | grep -vxFf denials.before)"
  is 'no domain was made permissive' '' "$(semanage permissive -l 2>/dev/null | sed -n '/[Cc]ustomized/,$p' | grep -v '[Cc]ustomized' | grep .)"
  is 'every file has the label of the policy' '' "$(restorecon -Rnv -e /var/lib/redgres/redis/data /opt/redgres /etc/redgres /usr/libexec/redgres /usr/local/sbin \
    /etc/postgresql /etc/pgbouncer /etc/yum.repos.d /etc/pki/rpm-gpg /etc/pki/tls /etc/logrotate.d /etc/systemd /etc/letsencrypt /etc/docker \
    /var/lib/pgsql /var/lib/redgres /var/lib/redgres-* /var/log/postgresql /var/log/pgbouncer 2>/dev/null)"
  echo '       what runs in which domain:'
  ps -eo label=,comm= | awk '{ split($1, l, ":"); print l[3], $2 }' |
    grep -E 'redgres|postgres|pgbouncer|dockerd|containerd|redis|cloudflared' | sort | uniq -c | sed 's/^/       /'
}

# What 1.5.1 left on a server. Both releases of this rehearsal are built from the same commit,
# so without this the update would have nothing to bring.
older() {
  local file=/etc/redgres/expert-tools-compose.yml
  sed -i -E '/WEBSERVER_(REMOTE_USER_FROM_HEADER|TRUSTED_PROXIES|SHARED_SECRET)|pgadmin\.gate/d' "${file}"
  sed -i '/^REDGRES_PGADMIN_GATE_SECRET_FILE=/d' /etc/redgres/redgres.env
  rm -f /etc/redgres/pgadmin/pgadmin.gate /var/lib/redgres/secrets/pgadmin.gate
  if grep -q redgres-door.js "${file}"; then
    sed -i -E '/^  redisinsight:/,$ {
      /^    (user|init|labels|environment):|^      (RI_APP_HOST|NODE_OPTIONS):|redisinsight-door|redgres-door/d
      s/^    restart: .*/&\n    ports: ["127.0.0.1:5542:5540"]/
    }' "${file}"
    sed -i '/^REDGRES_TOOL_GATE_REDISINSIGHT_SOCKET=/d' /etc/redgres/redgres.env
    chown -R 1000:1000 /var/lib/redgres/redisinsight
  fi
  try 'pgAdmin and Redis Insight as 1.5.1 started them' docker compose -f "${file}" up -d
  ./insight.py before
  rm -f "${limits_file}" /etc/systemd/system/{pgbouncer,"${pg_unit}"}.service.d/redgres.conf
  sed -i -E '/^; (Redgres chose|update nor)/d; /^(max_(db|user)_client_connections|max_db_connections|listen_backlog|postgres) = /d
    s/^max_client_conn = .*/max_client_conn = 200/; s/^default_pool_size = .*/default_pool_size = 20/' /etc/pgbouncer/pgbouncer.ini
  root_sql 'REVOKE pg_use_reserved_connections FROM redgres_admin'
  sed -i -E '/For Redgres: here PgBouncer asks|^redgres-lookup = |^local postgres redgres_admin /d; s/^auth_dbname = .*/auth_dbname = postgres/' \
    /etc/pgbouncer/pgbouncer.ini "${limits_file%/conf.d/*}/pg_hba.conf"
  # The two commands that an update names, for a server that never had a swap file.
  try 'without the swap file' systemctl disable --now var-lib-redgres.swap.swap
  rm /var/lib/redgres.swap /etc/systemd/system/var-lib-redgres.swap.swap
  sed -i '/^swap/d' /var/lib/redgres-install/manifest
  is 'as before' '' "$(awk 'NR > 1' /proc/swaps)"
  systemctl disable -q --now redgres-console.socket redgres-pgadmin.socket redgres-redisinsight.socket redgres-setup.socket
  rm -r /etc/systemd/system/redgres-{console,pgadmin,redisinsight,setup}.socket /etc/systemd/system/redgres-ports{,-idle@}.service \
    /etc/systemd/system/redgres.service.d /usr/libexec/redgres/ports.sh
  sed -i '/corrupt-tail\|after a power cut/d' /etc/redgres/redis.conf
  systemctl daemon-reload
  try 'the console opens its ports itself' systemctl restart redgres
  sleep 3
  is 'and nobody else has them' 'redgres redgres redgres redgres' "$(who_listens)"
  try 'PostgreSQL and PgBouncer with the limits of 1.5.1' systemctl restart "${pg_unit}" pgbouncer
  is 'which are 100 connections, and none for the console' '100 0' "$(root_sql "SELECT current_setting('max_connections'), current_setting('reserved_connections')")"
  runs >runs.before
}

root_sql() {
  runuser -u postgres -- psql -XAtq -F ' ' -d postgres -c "$1" 2>&1
}

# Which PostgreSQL and which PgBouncer run.
runs() {
  systemctl show -p MainPID,ExecMainStartTimestamp "${pg_unit}" pgbouncer
}

# The limits for many websites (ADR-033), on this machine with 6 GB. With "updated": before
# the owner restarted PostgreSQL.
limits() {
  local pid
  is 'PgBouncer has the limits for many websites' 'default_pool_size = 8 max_client_conn = 1000 max_db_client_connections = 400 max_db_connections = 9 max_user_client_connections = 400' \
    "$(grep -E '^(default_pool_size|max_client_conn|max_(db|user)_client_connections|max_db_connections) =' /etc/pgbouncer/pgbouncer.ini | sort | xargs)"
  is 'and places for clients that all come at once' 1024 "$(sed -n 's/^listen_backlog = //p' /etc/pgbouncer/pgbouncer.ini)"
  is 'and the one that runs has them, too' '1000 8' "$(PGPASSWORD="$(cat /etc/redgres/postgres.pass)" psql -XAtq -F ' ' -h 127.0.0.1 -p 6432 -U redgres_admin -d pgbouncer -c 'SHOW CONFIG' 2>&1 |
    awk '$1 == "max_client_conn" { clients = $2 } $1 == "default_pool_size" { pool = $2 } END { print clients, pool }')"
  pid="$(systemctl show -p MainPID --value pgbouncer)"
  is 'and a place for each connection' 8192 "$(awk '/^Max open files/ { print $4 }' "/proc/${pid}/limits")"
  is 'it asks for passwords over the socket of PostgreSQL' '1 1' "$(grep -cx 'auth_dbname = redgres-lookup' /etc/pgbouncer/pgbouncer.ini) $(
    sed -n 2p "${limits_file%/conf.d/*}/pg_hba.conf" | grep -cx 'local postgres redgres_admin scram-sha-256')"
  is 'the console can use the connections that are kept for it' t "$(root_sql "SELECT pg_has_role('redgres_admin', 'pg_use_reserved_connections', 'usage')")"
  is 'an end for forgotten transactions, and a limit for temporary files' '10min t' "$(root_sql "SELECT current_setting('idle_in_transaction_session_timeout'), current_setting('temp_file_limit') ~ '^[1-9][0-9]*GB$'")"
  if [[ "${1:-}" == updated ]]; then
    is 'the update restarted neither PostgreSQL nor PgBouncer' "$(<runs.before)" "$(runs)"
    is 'its end names what waits for a restart' 1 "$(grep -c 'from its next restart: max_connections, reserved_connections' last.log)"
    is 'also the room of PgBouncer for clients that all come at once' 1 "$(grep -c 'PgBouncer has room for 1024 clients that connect at the same moment from its next restart, and for 128' last.log)"
    is 'the numbers of connections wait' 'max_connections reserved_connections' "$(root_sql 'SELECT name FROM pg_settings WHERE pending_restart ORDER BY 1' | xargs)"
  else
    is 'PostgreSQL takes 200 connections, 10 of them for the console' '200 10' "$(root_sql "SELECT current_setting('max_connections'), current_setting('reserved_connections')")"
    is 'and nothing waits for a restart' 0 "$(root_sql 'SELECT count(*) FROM pg_settings WHERE pending_restart')"
  fi
}

# PostgreSQL ends by itself, and comes back. Who stops it finds it stopped. Redis comes back
# with the zeros that a power cut leaves at the end of its data, except 8.2, which cannot.
comes_back() {
  local start
  if [[ "${redis}" == 8.2 ]]; then
    is 'Redis 8.2 has no line that it does not know' 0 "$(grep -c '^aof-load-corrupt-tail' /etc/redgres/redis.conf)"
  else
    try 'stop Redis' docker stop redgres-redis
    truncate -s +4096 "$(find /var/lib/redgres/redis/data/appendonlydir -name '*.incr.aof' | sort -V | tail -n 1)"
    try 'start Redis' docker start redgres-redis
    sleep 5
    is 'Redis comes back after a power cut' 'true 0' "$(docker inspect -f '{{.State.Running}} {{.RestartCount}}' redgres-redis)"
  fi
  start="${SECONDS}"
  kill -9 "$(systemctl show -p MainPID --value "${pg_unit}")"
  while ((SECONDS - start < 90)) && [[ "$(root_sql 'SELECT 1')" != 1 ]]; do sleep 1; done
  is "PostgreSQL comes back after it was killed, $((SECONDS - start)) s" 1 "$(root_sql 'SELECT 1')"
  try 'stop PostgreSQL' systemctl stop "${pg_unit}"
  sleep 35
  is 'it stays stopped' inactive "$(systemctl is-active "${pg_unit}")"
  try 'start it' systemctl start "${pg_unit}"
  [[ "${ID}" != almalinux ]] || return 0
  # Not by systemd, which finds nothing left to stop then and calls that a failure.
  try 'stop it as the user postgres' runuser -u postgres -- pg_ctlcluster "${pg}" main stop
  sleep 35
  is 'it stays stopped then, too' failed "$(systemctl is-active "${pg_unit}")"
  try 'start it again' systemctl start "${pg_unit}"
}

# Who has the ports of the console and of the doors to the tools.
who_listens() {
  local port
  for port in 8790 5050 5540 8989; do
    ss -Hltnp "sport = :${port}" | grep -o '"[^"]*"' | tr -d '"' | sort -u | xargs | tr ' ' '+'
  done | xargs
}

update() {
  local watch
  ./ports.py watch >watch.log &
  watch=$!
  try "update to $1" bash -c "cd /root/redgres && ./deploy/install.sh update --non-interactive --release '$(release "$1")'"
  kill "${watch}"
  wait "${watch}"
  cat watch.log
  is 'root holds the ports of the console, and the console has them, too' \
    'redgres+systemd redgres+systemd redgres+systemd redgres+systemd' "$(who_listens)"
  is 'its end says what the swap file is' 1 "$(grep -c '^NOTICE: this server has little memory' last.log)"
  swap_file
  is 'the new version runs' "$1" "$(basename "$(readlink /opt/redgres/current)")"
  versions
}

rollback() {
  try "back to $1" "$(readlink -f /opt/redgres/current)/installer/install.sh" rollback --non-interactive --to "$1"
  is 'the old version runs' "$1" "$(basename "$(readlink /opt/redgres/current)")"
  versions
}

# The whole uninstall as the guide has it, then a look for anything that is left.
remove() {
  local left
  # The script downloads itself again when it comes through a pipe: the one of this commit.
  cp /root/redgres/uninstall.sh uninstall.sh
  try 'the uninstall' env REDGRES_UNINSTALL_URL="file://${PWD}/uninstall.sh" bash -c 'cat uninstall.sh | bash -s -- -y' || return 1
  is 'no unit of Redgres' '' "$(systemctl list-unit-files --all --no-legend --plain | awk '{ print $1 }' | grep -E 'redgres|cloudflared')"
  left="$(find / -xdev \( -path /proc -o -path /sys -o -path /root/vm -o -path /root/release -o -path /home/offsite \) -prune -o -iname '*redgres*' -print 2>/dev/null)"
  is 'no file of Redgres' '' "${left}"
  left="$(ls -d /etc/postgresql /etc/pgbouncer /var/lib/pgsql /var/lib/postgresql /var/log/postgresql /var/log/pgbouncer 2>/dev/null)"
  is 'no file of its databases' '' "${left}"
  is 'no account of Redgres' '' "$(getent passwd | cut -d: -f1 | grep redgres; getent group | cut -d: -f1 | grep redgres)"
  is 'no firewall rule of Redgres' '' "$(firewall_rules | grep -E 'redgres|\b(8989|5432|6432|6380|8790)\b')"
  is 'the firewall is still on' on "$(firewall_is_on)"
  left="$(command -v docker dockerd containerd)"
  is 'no Docker, because it came with Redgres' '' "${left}"
  # It says why Docker stays.
  [[ -z "${left}" ]] || sed 's/^/       | /' last.log
  is 'no port of Redgres' '' "$(ss -Hlnt | awk '{ print $4 }' | grep -E ':(5432|6432|6380|8790|8989|5050|5052|5540|5542)$')"
  if [[ "${ID}" == almalinux ]]; then
    is 'no package of Redgres' '' "$(rpm -qa --qf '%{NAME}\n' 'postgresql*' pgbouncer cloudflared 'docker*' 'containerd*')"
    try 'dnf still works' dnf -q makecache
  else
    is 'no package of Redgres' '' "$(dpkg-query -W -f '${Package} ${db:Status-Status}\n' 'postgresql*' pgbouncer cloudflared 'docker*' 'containerd*' 2>/dev/null | awk '$2 == "installed" { print $1 }')"
    try 'apt still works' apt-get -o DPkg::Lock::Timeout=300 update
  fi
  is 'no failed unit' '' "$(systemctl --failed --no-legend --plain | awk '{ print $1 }')"
  try 'the state of the machine after Redgres' state save after
  state compare before after >compare.log 2>&1
  is 'the machine is what it was before the installation' 0 "$?"
  sed 's/^/       /' compare.log
  # Who brought a package, or marked it.
  ! grep -qE '^  (packages|marks) ' compare.log || [[ ! -f /var/log/apt/history.log ]] ||
    grep -E '^(Commandline|Install|Upgrade|Purge|Remove)' /var/log/apt/history.log | cut -c 1-1500 | sed 's/^/       | /'
}

# A new server after the old one is gone: everything comes out of the copy at the other server,
# with the account and the passwords of before. The oldest system of each kind takes the
# downloaded file, which is of the same kind.
move() {
  local file=/root/vm/copy.age password=copies.pass
  mv owner.pass old.pass
  clone && install_it "$1" empty || return 1
  mv old.pass owner.pass
  ./console.py fetch "${file}"
  case "${ID}-${VERSION_ID}" in
    ubuntu-22.04 | debian-12 | almalinux-9.*) file="$2" password=file.pass ;;
  esac
  # The database that uses pgvector and PostGIS cannot come yet: the new server has no packages
  # for them, and a restore installs none. The command says so before it begins, brings everything
  # else and names all packages at once. It ends with 0, because all that it announced is back.
  bash -c "cat ${password} owner.pass | /opt/redgres/current/redgres restore --yes '${file}'" >last.log 2>&1 </dev/null
  is 'everything from the file, except the database that needs packages' 0 "$?"
  ./console.py hide <last.log
  ./console.py named
  is 'no password in the log of the restore' 0 "$(journalctl --no-pager -o cat -u redgres-restore.service | cat - last.log | grep -cF -f file.pass -f copies.pass -f owner.pass)"
}

# The database that waited for its packages comes from the files that stayed opened.
later() {
  try "the database $1, now that its packages are there" /opt/redgres/current/redgres restore --yes --only "$1"
  ./console.py hide <last.log
  is 'no password in the log of that restore' 0 "$(journalctl --no-pager -o cat -u redgres-restore.service | cat - last.log | grep -cF -f file.pass -f owner.pass)"
}

# Exactly what runs here, for the record of a release: packages, extensions of each database, and
# the images with their digests.
artifacts() {
  local name
  [[ -d /opt/redgres ]] || { echo '       nothing of Redgres is installed'; return 0; }
  echo "       Redgres $(basename "$(readlink /opt/redgres/current)") on ${PRETTY_NAME}, kernel $(uname -r)"
  echo "       $(root_sql 'SELECT version()')"
  if [[ "${ID}" == almalinux ]]; then
    rpm -qa --qf '%{NAME} %{VERSION}-%{RELEASE}\n' "postgresql${pg}*" 'pg*_*' 'postgis*' pgbouncer 'docker-*' containerd.io cloudflared certbot
  else
    dpkg-query -W -f '${db:Status-Status} ${Package} ${Version}\n' "postgresql-${pg}*" pgbouncer 'docker*' 'containerd*' cloudflared certbot 2>/dev/null | sed -n 's/^installed //p'
  fi | sort | sed 's/^/       package /'
  for name in $(root_sql 'SELECT datname FROM pg_database WHERE datallowconn ORDER BY 1'); do
    echo "       extensions in ${name}: $(runuser -u postgres -- psql -XAtq -F ' ' -d "${name}" -c 'SELECT extname, extversion FROM pg_extension ORDER BY 1' 2>&1 | paste -sd, | sed 's/,/, /g')"
  done
  for name in $(docker ps --format '{{.Names}}' | sort); do
    echo "       image $(docker inspect -f '{{.Name}} {{.Config.Image}} {{.Image}}' "${name}" | cut -c 2-)"
  done
}

# For the end of a job that found something.
trouble() {
  local unit
  for unit in $(systemctl --failed --no-legend --plain | awk '{ print $1 }') docker "${pg_unit}" pgbouncer; do
    [[ "$(systemctl is-active "${unit}")" != active ]] || continue
    echo "== ${unit}"
    journalctl --namespace=+redgres -b -u "${unit}" --no-pager -n 60 -o short 2>&1 | ./console.py hide
  done
  [[ ! -d /opt/redgres ]] || { echo '== the console'; journalctl --namespace=+redgres -b -u redgres --no-pager -n 40 -o cat 2>&1 | ./console.py hide; }
}

[[ "${BASH_SOURCE[0]}" == "$0" ]] || return 0
command="$1"
shift
case "${command}" in
  install) install_it "$@" ;;
  comes-back) comes_back ;;
  prepare | clone | host | kernel | selinux | limits | older | update | rollback | remove | move | later | artifacts | trouble) "${command}" "$@" ;;
  *) exit 2 ;;
esac
