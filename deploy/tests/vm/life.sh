#!/usr/bin/env bash
# The part of cycle-life.sh that runs on the virtual machine, as root, from /root/vm:
# installations and updates that do not go smoothly.
# usage: life.sh COMMAND [ARGUMENT...], see the end of this file
# Prints one line "ok ..." or "not ok ..." for each check, and never a password.
# shellcheck disable=SC1091
. /root/vm/inside.sh

app=/opt/redgres
record=/var/lib/redgres-install
scope=redgres-rehearsal.scope
filler=/var/tmp/fills-the-disk

version_here() { basename "$(readlink "${app}/current")"; }
answers() { curl -s -m 5 -o /dev/null -w '%{http_code}' http://127.0.0.1:8790/api/v1/healthz || true; }
data_folder() { if [[ "${ID}" == almalinux ]]; then echo "/var/lib/pgsql/${pg}/data"; else echo "/var/lib/postgresql/${pg}/main"; fi; }

# holds NAME COMMAND...: a check that is a command.
holds() {
  local name="$1"
  shift
  is "${name}" yes "$("$@" >/dev/null 2>&1 && echo yes || echo no)"
}

# What a program wrote on a terminal, as text.
plain() { tr -d '\r' <"$1" | sed 's/\x1b\[[0-9;?]*[a-zA-Z]//g'; }

# --- what has to stay the same ---

sum_of() { sha256sum | cut -c 1-16; }
as_redis() { { printf 'AUTH %s\n' "$(cat /etc/redgres/redis.pass)"; cat; } | docker exec -i redgres-redis redis-cli 2>&1; }

# Everything that belongs to the owner, one line for each with a checksum: databases, roles, keys
# and users of Redis, settings with their passwords, backups, and what Docker has.
holdings() { things | LC_ALL=C sort; }
things() {
  local name
  for name in $(root_sql 'SELECT datname FROM pg_database WHERE datallowconn ORDER BY 1'); do
    # Newer versions of pg_dump put a random word on two lines.
    echo "database ${name} $(runuser -u postgres -- pg_dump -d "${name}" 2>&1 | grep -v '^\\\(un\)\{0,1\}restrict ' | sum_of)"
  done
  echo "roles $(runuser -u postgres -- pg_dumpall --globals-only 2>&1 | grep -v '^\\\(un\)\{0,1\}restrict ' | sum_of)"
  for name in $(echo 'KEYS *' | as_redis | tail -n +2 | sort); do
    echo "key ${name} $(printf 'DUMP %s\nPEXPIRETIME %s\n' "${name}" "${name}" | as_redis | sum_of)"
  done
  echo "users of Redis $(echo 'ACL LIST' | as_redis | sort | sum_of)"
  { find /etc/redgres /etc/pgbouncer /etc/postgresql -type f; find /var/lib/pgsql -name '*.conf' -type f; } 2>/dev/null | sort | xargs -r sha256sum | awk '{ print "file", $2, substr($1, 1, 16) }'
  find /var/lib/redgres/backups -mindepth 2 -type f -printf 'backup %P %s\n' 2>/dev/null
  docker ps -a --format 'container {{.Names}} {{.Image}} {{.State}}' | sort
  docker volume ls --format 'volume {{.Name}}' | sort
  docker network ls --format 'network {{.Name}}' | sort
}

# Which processes run. Whoever restarts one of them gets another line.
processes() {
  echo "PostgreSQL $(root_sql 'SELECT pg_postmaster_start_time(), (SELECT system_identifier FROM pg_control_system())')"
  [[ -z "${pooler}" ]] || echo "PgBouncer $(systemctl show -p MainPID,ExecMainStartTimestampMonotonic --value pgbouncer | xargs)"
  echo "Docker $(systemctl show -p MainPID,ExecMainStartTimestampMonotonic --value docker | xargs)"
  echo "Redis $(docker inspect -f '{{.Id}} {{.State.StartedAt}} {{.RestartCount}}' redgres-redis)"
}

keep() {
  holdings >holdings.before
  processes >processes.before
  echo "       $(grep -c '^database' holdings.before) databases, $(grep -c '^key' holdings.before) keys, $(grep -c '^backup' holdings.before) files of backups, $(grep -c '^file' holdings.before) files of settings"
}

# same NAME [restarted]: what keep wrote down is still true. With an argument something was restarted.
same() {
  holdings >holdings.now
  # The timer can have made another backup meanwhile.
  is "$1: databases, Redis, settings, backups and what is in Docker are the same" '' \
    "$(LC_ALL=C comm -23 holdings.before holdings.now; LC_ALL=C comm -13 holdings.before holdings.now | grep -v '^backup ' | sed 's/^/new: /')"
  [[ -n "${2:-}" ]] || is "$1: PostgreSQL, PgBouncer, Docker and Redis were not restarted" '' "$(processes | diff processes.before -)"
}

# --- how long the console is away ---

# Asks it ten times a second as long as the file "watching" is there, and writes down the longest
# time without an answer.
watch_console() {
  local last="${EPOCHREALTIME/./}" now longest=0
  while [[ -e watching ]]; do
    if [[ "$(curl -s -m 2 -o /dev/null -w '%{http_code}' http://127.0.0.1:8790/api/v1/healthz)" == 200 ]]; then
      now="${EPOCHREALTIME/./}"
      ((now - last <= longest)) || longest=$((now - last))
      last="${now}"
    fi
    sleep 0.1
  done
  now="${EPOCHREALTIME/./}"
  ((now - last <= longest)) || longest=$((now - last))
  echo "$((longest / 1000000)).$((longest / 100000 % 10))" >away
}

watched() {
  local rc=0 watcher
  : >watching
  watch_console &
  watcher=$!
  "$@" || rc=$?
  rm watching
  wait "${watcher}"
  return "${rc}"
}

# back_within SECONDS NAME
back_within() {
  is "$2: the console was away for $(<away) s, and for no more than $1" yes "$(awk -v a="$(<away)" -v most="$1" 'BEGIN { print (a <= most ? "yes" : "no") }')"
}

# --- a second installation ---

# What lies on the disk, without what a running server writes all the time.
picture() {
  HOST_STATE_SKIP='/root/vm /root/release /home/offsite /var/lib/docker /var/lib/containerd /var/lib/redgres/redis/data /var/lib/redgres/redgres.db
    /var/lib/redgres/redgres.db-wal /var/lib/redgres/redgres.db-shm /var/lib/redgres/pgadmin /var/lib/redgres-care /var/lib/redgres.swap
    /var/lib/postgresql /var/lib/pgsql /var/log /root/redgres' ./host_state.sh save "$1" >/dev/null
}

# differs BEFORE AFTER [PATTERN]: the differences that have no known reason, without those of PATTERN.
differs() {
  ./host_state.sh compare "$1" "$2" | sed '1,/^Differences without a reason/d; s/^ *//' | grep -vE "${3:-^$}" || true
}

again() {
  local rc
  keep
  picture now
  installer "$1"
  rc=$?
  holds 'a second installation ends with an error' test "${rc}" -ne 0
  is 'it says that Redgres is here, and what to do' 1 "$(plain typescript | tr '\n' ' ' | grep -c 'already installed on this host.*upgrade.sh to update it, or uninstall.sh to remove it')"
  # With other choices than the first time it says the same, and nothing of a run that has not ended.
  # shellcheck disable=SC2030,SC2034 # for installer
  (pg=17 redis=8.8 pgbouncer=disabled; installer "$1")
  rc=$?
  is 'with other versions it is the same' '1 1' "$((rc != 0)) $(plain typescript | tr '\n' ' ' | grep -c 'already installed on this host.*upgrade.sh to update it')"
  bash /root/redgres/install.sh --yes >last.log 2>&1 </dev/null
  rc=$?
  is 'so does the one command from the README' '1 1' "$((rc != 0)) $(tr '\n' ' ' <last.log | grep -c "Redgres $1 is installed already. Nothing was changed.*upgrade.sh")"
  rc=0
  updater "$(release "$1")" >last.log 2>&1 </dev/null || rc=$?
  is 'an update to the same version has nothing to do' '0 1' "${rc} $(grep -c '^result=unchanged$' last.log)"
  picture later
  is 'no file, package, unit, account or rule of the server is another one' '' "$(differs now later)"
  differs now later | head -n 40 | sed 's/^/       /'
  same 'after three refused installations and an update to the same version'
}

# --- updates ---

# As the guide has it for an archive that lies on the server.
updater() { bash -c "cd /root/redgres && ./deploy/install.sh update --non-interactive --release '$1'"; }

# The former version runs, and nothing is left of the other one.
former() {
  is "$2: Redgres $1 runs" "$1 active 200" "$(version_here) $(systemctl is-active redgres) $(answers)"
  is "$2: nothing of the update is left" '' "$(compgen -G "${app}/releases/.incoming.*"; compgen -G '/tmp/redgres-update.*'; ls "${app}/.unfinished" 2>/dev/null)"
}

# refused NAME WORDS ARCHIVE: an update that must not happen.
refused() {
  local rc=0 here
  here="$(version_here)"
  keep
  watched updater "$3" >last.log 2>&1 </dev/null || rc=$?
  holds "$1: the update is refused" test "${rc}" -ne 0
  is "$1: and says why" 1 "$(grep -ciE "$2" last.log)"
  former "${here}" "$1"
  same "$1"
  back_within 1 "$1"
}

# A release whose checksum is another one, and one in which somebody has changed a file.
tampered() {
  local archive
  archive="$(release "$1")"
  rm -rf wrong && mkdir -m 700 wrong wrong/sum wrong/file
  cp "${archive}" wrong/sum/
  sed -E 's/^.{8}/00000000/' /root/release/SHA256SUMS >wrong/sum/SHA256SUMS
  refused 'a wrong checksum' 'checksum verification failed' "/root/vm/wrong/sum/${archive##*/}"
  cp /root/release/SHA256SUMS wrong/file/
  mkdir wrong/open && tar -C wrong/open -xzf "${archive}" && echo '# one line more' >>wrong/open/installer/install.sh
  tar -C wrong/open --owner=0 --group=0 -czf "wrong/file/${archive##*/}" .
  refused 'a changed file' 'checksum verification failed' "/root/vm/wrong/file/${archive##*/}"
  rm -rf wrong
}

# A release that does not start, the real one and the way back, while programs write all the time.
proof() {
  local rc=0
  watched bash -p /root/redgres/deploy/tests/upgrade_keeps_databases_test.sh --throwaway "$(release "$1")" 2>&1 | tee last.log || rc=$?
  is 'that test came to its end' 1 "$(grep -c '^upgrade_databases_failures=0$' last.log)"
  # The release that does not start gets half a minute, and only then the former one comes back.
  back_within 60 'three updates'
}

# --- a run that is cut off ---

# sudden MOMENT COMMAND...: begins it, and kills it with everything that it has started as soon as
# MOMENT is true. With the file "reset" the machine loses its power instead. Fails when the
# command ended before that, or when the moment was there before the command.
sudden() {
  local moment="$1" pid
  shift
  if "${moment}"; then
    echo "       this moment is over already: ${moment}" >last.log
    return 1
  fi
  systemctl reset-failed "${scope}" 2>/dev/null
  systemd-run -q --scope --unit="${scope}" "$@" >last.log 2>&1 </dev/null &
  pid=$!
  # Without it the shell reports that it was killed.
  disown
  until systemctl is-active -q "${scope}" || ! kill -0 "${pid}" 2>/dev/null; do sleep 0.02; done
  while kill -0 "${pid}" 2>/dev/null; do
    if "${moment}"; then
      if [[ -e reset ]]; then
        echo 'ok     the machine loses its power'
        # So that this line leaves the machine.
        sleep 0.3
        echo b >/proc/sysrq-trigger
        sleep 60
      fi
      systemctl kill -s KILL "${scope}"
      while kill -0 "${pid}" 2>/dev/null; do sleep 0.05; done
      return 0
    fi
    sleep 0.05
  done
  return 1
}

# The moments of an installation, in their order. The first is right after something was made that
# is not on the disk yet, and without which PostgreSQL does not start, or dnf does nothing more.
made() {
  if [[ "${ID}" == almalinux ]]; then
    compgen -G '/var/cache/dnf/redgres-postgresql-*/repodata/repomd.xml' >/dev/null
  else
    [[ -s /etc/ssl/certs/ssl-cert-snakeoil.pem ]]
  fi
}
# shellcheck disable=SC2031
unpacking() { [[ -e "/usr/lib/postgresql/${pg}/bin/initdb" || -e "/usr/pgsql-${pg}/bin/initdb" ]]; }
engine() { grep -Eqs '^installed docker(\.io|-ce)=' "${record}/install.log"; }
cluster() { [[ -e "$(data_folder)/PG_VERSION" ]]; }
images() { grep -qx 'stage=tools' "${record}/journal" && sleep 4; }
program() { [[ -L "${app}/current" ]]; }
# And one of an update: the console is stopped, and the other version is in its place.
switched() { [[ -e "${app}/.unfinished" && "$(version_here)" != "$(<version.before)" ]]; }

# What the installer said last, when it should have gone on.
stuck() {
  echo "not ok $1:"
  { cat last.log; plain typescript | tail -n 25; } 2>/dev/null | ./console.py hide
}

# cut_install MOMENT VERSION: the installation, once more from its beginning or from where it was.
cut_install() {
  if sudden "$1" ./life.sh begin "$2"; then
    echo 'ok     everything that belongs to the installation was killed'
    return 0
  fi
  stuck 'the installation ended by itself and was not cut off'
  # So that the next step has a server to work on.
  cp /root/redgres/uninstall.sh uninstall.sh
  bash uninstall.sh -y >/dev/null 2>&1 </dev/null
  [[ -d /root/redgres ]] || clone
  return 1
}

# AlmaLinux calls what a killed dnf brought chosen by hand, like what the owner installs. He does
# that before the installation goes on, and removes Redgres instead. His package has to stay.
owner_between() {
  local name
  [[ "${ID}" == almalinux ]] || { echo '       only on AlmaLinux: apt has written down what comes'; return 0; }
  name="$(choose_packages | head -n 1)"
  try "the owner installs ${name}" dnf -y install "${name}" || return 1
  cp /root/redgres/uninstall.sh uninstall.sh
  try 'the uninstall' bash uninstall.sh -y || return 1
  [[ -d /root/redgres ]] || clone
  holds "${name} is still there" rpm -q "${name}"
  try "the owner removes ${name}" dnf -y --setopt=clean_requirements_on_remove=False remove "${name}"
}

# After a power cut nobody knows what is whole in the images, so the next run gets them again.
reloaded() { holds 'after the power cut the images were loaded again' grep -q 'the images are loaded once more' "${record}/install.log"; }

# The same command once more goes on to the end, and the server is the one of a smooth installation.
onward() {
  local marks=''
  install_it "$1" || return 1
  picture later
  alike smooth later
  # Passwords, keys, certificates and the notes about the installation are new each time, and
  # Redis Insight fills its folder when it runs for a while. The rest comes and goes: a port that
  # containerd chooses, and the look for updates. A dnf that was killed takes what it brought for
  # chosen by hand; the notes of the installation have it, for the uninstaller.
  [[ "${ID}" != almalinux ]] || marks='|^marks +[^ ]+ is new$'
  differs smooth later '^files +/((etc/(redgres|pgbouncer|postgresql|ssl/(private|certs)|pki/tls/private)|var/lib/redgres(-[a-z]+)?)/[^ ]*|opt/redgres/\.last-settings) has other content|^files +/var/lib/(redgres/redisinsight/|redgres-install/install\.log\.1 )|^ports +tcp 127\.0\.0\.1:[3-6][0-9]{4} |^units +redgres-care\.service active '"${marks}" >differs.log
  is 'the server is the same as after a smooth installation' 0 "$(wc -l <differs.log)"
  head -n 60 differs.log | sed 's/^/       /'
  tools
}

# alike PICTURE...: Docker makes up the names of its network cards, layers and addresses.
alike() {
  local name
  for name in "$@"; do
    sed -E -i 's/br-[0-9a-f]{12}/a network of Docker/g; s/veth[0-9a-f]+/a card of Docker/g; s/172\.[0-9]+\.[0-9]+\.[0-9]+/an address of Docker/g; s#[0-9a-f]{64}|snapshots/[0-9]+#ID#g' "${name}"/{firewall,kernel,settings,units,ports,docker}
    for part in firewall kernel settings units ports docker; do LC_ALL=C sort -u -o "${name}/${part}" "${name}/${part}"; done
  done
}

# Whether what runs in the two containers answers.
tools() {
  local name got='' way=()
  for name in pgAdmin 'Redis Insight'; do
    way=(http://127.0.0.1:5052/)
    # It has no port. The console reaches it through this socket, and so does root.
    [[ "${name}" == pgAdmin ]] || way=(--unix-socket /var/lib/redgres/redisinsight-door/http.sock http://localhost/)
    for _ in $(seq 60); do
      [[ "$(curl -s -m 5 -o /dev/null -w '%{http_code}' "${way[@]}")" == 000 ]] || { got+="${name}, "; break; }
      sleep 2
    done
  done
  is 'pgAdmin and Redis Insight answer' 'pgAdmin, Redis Insight, ' "${got}"
  [[ "${got}" == 'pgAdmin, Redis Insight, ' ]] || docker ps -a --format '{{.Names}} {{.Status}}' | sed 's/^/       /'
}

cut_update() {
  version_here >version.before
  if sudden switched ./life.sh begin-update "$1"; then
    echo 'ok     the update was killed while the versions were exchanged'
    return 0
  fi
  echo 'not ok the update ended by itself and was not cut off:'
  tail -n 30 last.log | ./console.py hide
  return 1
}

# After the power was gone, before anybody has done anything.
woke() {
  for _ in $(seq 60); do
    [[ "$(answers)" != 200 ]] || break
    sleep 1
  done
  is 'the console comes back by itself' 'active 200' "$(systemctl is-active redgres) $(answers)"
}

# The update, also once more after one that was cut off.
updated() {
  local rc=0
  echo "       before it: Redgres $(version_here), $(systemctl is-active redgres), healthz $(answers)"
  watched updater "$(release "$1")" >last.log 2>&1 </dev/null || rc=$?
  is "the update to $1 comes to its end" "0 $1 active 200" "${rc} $(version_here) $(systemctl is-active redgres) $(answers)"
  [[ "${rc}" -eq 0 ]] || tail -n 30 last.log | ./console.py hide
  is 'nothing half done is left' '' "$(compgen -G "${app}/releases/.incoming.*"; compgen -G '/tmp/redgres-update.*'; ls "${app}/.unfinished" 2>/dev/null)"
}

# --- no space, no network ---

# fill MB: takes the whole disk except that much. With 0 not even root can write.
fill() {
  local at step
  rm -f "${filler}"
  if (($1 > 0)); then
    fallocate -l "$(($(df -Pm / | awk 'NR == 2 { print $4 }') - $1))M" "${filler}"
    return
  fi
  at=0
  for step in 1024 64 8 1; do
    while fallocate -o "${at}M" -l "${step}M" "${filler}" 2>/dev/null; do at=$((at + step)); done
  done
}

# Next to nothing is free, and then nearly enough: the update writes nothing.
full() {
  local room
  room=$(($(gzip -dc "$(release "$1")" | wc -c) >> 20))
  for room in 40 $((room + 60)); do
    fill "${room}"
    refused "$(df -Pm / | awk 'NR == 2 { print $4 }') MB free" 'disk is too full.*MB free.*MB are needed' "$(release "$1")"
    rm -f "${filler}"
  done
}

# Something else fills the disk while the versions are exchanged. The same command helps as soon
# as there is room again.
crowded() {
  local rc=0
  keep
  (
    until [[ -e "${app}/.unfinished" ]]; do sleep 0.02; done
    fill 0
  ) &
  updater "$(release "$1")" >last.log 2>&1 </dev/null || rc=$?
  wait
  echo "       $(df -Pm / | awk 'NR == 2 { print $4 }') MB free: it ended with ${rc}, Redgres $(version_here) is $(systemctl is-active redgres), healthz $(answers)"
  grep -i 'no space\|no working\|restor' last.log | head -n 5 | sed 's/^/       /'
  rm -f "${filler}"
  updated "$1"
  same 'a disk that was full'
}

# To the former version, unless it runs.
back() { [[ "$(version_here)" == "$1" ]] || rollback "$1"; }

# The way out of this machine: two routes that count more than the one from DHCP.
unplug() { ip route add prohibit 0.0.0.0/1 && ip route add prohibit 128.0.0.0/1; }
plug() {
  ip route del prohibit 0.0.0.0/1 && ip route del prohibit 128.0.0.0/1
  holds 'the network is back' ip route get 9.9.9.9
}

# The network is gone from the moment on at which the update begins its work.
offline() {
  local rc=0 here
  here="$(version_here)"
  keep
  (
    until compgen -G '/tmp/redgres-update.*' >/dev/null; do sleep 0.05; done
    unplug
  ) &
  watched updater "$(release "$1")" >last.log 2>&1 </dev/null || rc=$?
  wait
  holds 'the network was away' eval '! ip route get 9.9.9.9'
  plug
  is 'without a network the archive is enough for an update' "0 $1 active 200" "${rc} $(version_here) $(systemctl is-active redgres) $(answers)"
  [[ "${rc}" -eq 0 ]] || { tail -n 12 last.log | ./console.py hide; former "${here}" 'without a network'; }
  same 'without a network'
  back_within 30 'without a network'
}

# An installation that loses the network says how it goes on. It is the one after a killed dnf.
unplugged() {
  local rc=0
  (
    until grep -qsx 'stage=redis' "${record}/journal"; do sleep 0.05; done
    unplug
  ) &
  installer "$1" || rc=$?
  wait
  plug
  holds 'an installation that loses the network ends with an error' test "${rc}" -ne 0
  is 'it says how to go on' yes "$(if plain typescript | grep -q 'continue where it stopped with'; then echo yes; fi)"
  plain typescript | tail -n 14 | ./console.py hide
  [[ "${ID}" != almalinux ]] ||
    holds 'what a killed dnf had brought was installed once more' grep -q 'installed once more after the interruption: .*postgresql' "${record}/install.log"
}

# Which files a power cut empties is a matter of seconds. With these an installation did not go on:
# the settings with which PostgreSQL makes a cluster, and on AlmaLinux what Docker gives firewalld.
hollow() {
  local file files=(/etc/postgresql-common/{createcluster.conf,root.crt})
  [[ "${ID}" != almalinux ]] || files=(/etc/firewalld/{zones/docker,policies/docker-forwarding}.xml)
  for file in "${files[@]}"; do
    holds "${file##*/} says something" test -s "${file}"
    head -c "$(stat -c %s "${file}")" /dev/zero >zeros && cat zeros >"${file}"
  done
  [[ "${ID}" == almalinux ]] || return 0
  systemctl stop docker.socket docker.service
  systemctl restart firewalld
  holds 'with that Docker does not start' eval '! systemctl start docker'
}

# --- things of the owner, and things that nobody needs ---

# Four packages that the image of the system may not have: one to forget, one of the owner, one
# that is only downloaded.
choose_packages() {
  local name
  for name in tree bc zip unzip time dos2unix; do
    if [[ "${ID}" == almalinux ]]; then rpm -q "${name}" >/dev/null 2>&1; else dpkg-query -W "${name}" >/dev/null 2>&1; fi || echo "${name}"
  done | head -n 3
}

an_image() { echo "$1" >label && tar -cf - label | docker import - "$1" >/dev/null; }

# Beside the things of the owner lie what Redgres would have left behind: two old images, a
# package that nothing needs any more, a downloaded one and the report of a crash.
clutter() {
  local names
  mapfile -t names < <(choose_packages)
  is 'three packages that are not here' 3 "${#names[@]}"
  printf '%s\n' "${names[@]}" >packages.test
  if [[ "${ID}" == almalinux ]]; then
    try "the owner installs ${names[1]}, and ${names[0]} is left over" bash -c "dnf -y install ${names[0]} ${names[1]} && dnf mark remove ${names[0]}"
    try "${names[2]} is only downloaded" dnf -y --downloadonly install "${names[2]}"
  else
    try "the owner installs ${names[1]}, and ${names[0]} is left over" bash -c "export DEBIAN_FRONTEND=noninteractive
      apt-get -o DPkg::Lock::Timeout=300 -y install ${names[0]} ${names[1]} && apt-mark auto ${names[0]}"
    try "${names[2]} is only downloaded" apt-get -o DPkg::Lock::Timeout=300 -y --download-only install "${names[2]}"
  fi
  [[ -d /var/crash ]] || { mkdir /var/crash; touch crash.test; }
  echo crashed >/var/crash/_usr_bin_test.0.crash
  echo mine >/var/crash/notes.txt
  an_image redis:0.0.1 && an_image dpage/pgadmin4:0.0.1 && an_image redis:0.0.2 && an_image redis:0.0.3 && an_image mine:1
  docker tag redis:0.0.3 mine:3
  docker volume create mine >/dev/null
  docker network create mine >/dev/null
  docker create --name mine -v mine:/data redis:0.0.2 /nothing >/dev/null
  is 'the things of the owner are there' 'mine redis:0.0.2 Created' "$(docker ps -a --filter name='^mine$' --format '{{.Names}} {{.Image}} {{.State}}' | sed 's/created/Created/')"
}

# The owner takes his things away again.
tidy() {
  local names
  mapfile -t names <packages.test
  docker rm mine >/dev/null
  docker volume rm mine >/dev/null
  docker network rm mine >/dev/null
  docker rmi redis:0.0.2 redis:0.0.3 mine:3 mine:1 >/dev/null
  rm -f /var/crash/notes.txt
  [[ ! -e crash.test ]] || rmdir /var/crash
  if [[ "${ID}" == almalinux ]]; then
    try "the owner removes ${names[1]}" dnf -y --setopt=clean_requirements_on_remove=False remove "${names[1]}"
  else
    try "the owner removes ${names[1]}" apt-get -o DPkg::Lock::Timeout=300 -y purge "${names[1]}"
  fi
}

# Redis as Redgres 1.4 installed it, 8.2 on one system and 8.8 on the other. The page offers the
# newer one of the same series.
older_redis() {
  local file=/etc/redgres/redis-compose.yml image='8.2.9@sha256:7d1e4ce8b9395088377ab382d1f6cfdbd13b3690795198a0399ab8d683064d6d'
  [[ "${ID}" != almalinux ]] || image='8.8.2@sha256:c514823c0ec1a40764df434efc2dc4ab5ec669c71c1cb00e4f7b1a694cee9fc3'
  sed -i -E "s#^( *image: ).*#\\1redis:${image}#" "${file}"
  try "Redis ${image%%@*}, as 1.4 installed it" docker compose -f "${file}" up -d redis
  # The console works only with the series that its settings name.
  sed -i "s/^REDGRES_REDIS_EXPECTED_SERIES=.*/REDGRES_REDIS_EXPECTED_SERIES=${image%.*@*}/" /etc/redgres/redgres.env
  systemctl restart redgres
  for _ in $(seq 30); do
    [[ "$(echo PING | as_redis | tail -n 1)" != PONG ]] || break
    sleep 1
  done
  is 'it runs' "${image%%@*}" "$(docker exec redgres-redis redis-server --version | sed -E 's/.* v=([0-9.]+).*/\1/')"
}

# There is no domain here, so a program that only waits stands for cloudflared.
connector() {
  local file=/etc/systemd/system/cloudflared-redgres.service.d/rehearsal.conf token=/var/lib/redgres/secrets/cloudflared-tunnel-token
  if [[ "$1" == here ]]; then
    mkdir -p "${file%/*}"
    printf '[Service]\nType=exec\nExecStart=\nExecStart=/usr/bin/sleep infinity\n' >"${file}"
    install -o redgres -g redgres -m 600 <(echo none) "${token}"
    try 'something runs in place of the tunnel' bash -c 'systemctl daemon-reload && systemctl restart cloudflared-redgres'
  else
    systemctl stop cloudflared-redgres
    rm -r "${token}" "${file%/*}"
    systemctl daemon-reload
  fi
}

# The images that run have the digests that this release names.
pinned() {
  local name image
  for name in $(docker ps --filter name=redgres --format '{{.Names}}' | sort); do
    image="$(docker inspect -f '{{.Config.Image}}' "${name}")"
    is "${name} runs exactly the image of this release" 1 "$(grep -cF -- "'${image}'" "${app}/current/installer/lib/pins.sh")"
  done
}

command="$1"
shift
case "${command}" in
  begin) installer "$1" ;;
  begin-update) updater "$(release "$1")" ;;
  older-redis) older_redis ;;
  tunnel) connector "$1" ;;
  picture | keep | same | again | tampered | proof | cut_install | owner_between | reloaded | onward | cut_update | woke | updated | back | full | crowded | offline | unplugged | hollow | clutter | tidy | pinned) "${command}" "$@" ;;
  *) exit 2 ;;
esac
