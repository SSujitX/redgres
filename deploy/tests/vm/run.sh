#!/usr/bin/env bash
# Installs Redgres on a real virtual machine and tries what a release promises: the whole
# installation, the console, access from another computer, restores, a restart of the
# machine, an update, a rollback, the uninstall, and then a new server that gets everything
# from a copy at another server or from the downloaded backup (docs/TESTING.md, "Rehearsal of a system").
# Runs on a GitHub runner with KVM, see .github/workflows/systems.yml. Never on a server.
# usage: run.sh SYSTEM RELEASES [CYCLE]
#   SYSTEM    ubuntu-22.04, ubuntu-24.04, ubuntu-26.04, debian-12, debian-13, almalinux-9 or almalinux-10
#   RELEASES  folder with two releases and their SHA256SUMS; the older one is installed first
#   CYCLE     whole (the default) is the cycle below. Another name runs rehearse_NAME of cycle-NAME.sh
#             beside this file, on a machine of its own, for what would not fit into the hour of that one
set -euo pipefail

system="$1"
releases="$(cd "$2" && pwd)"
cycle="${3:-whole}"
here="$(cd "$(dirname "$0")" && pwd)"
work="${RUNNER_TEMP:?runs on a GitHub runner only}/vm"
# The machine. A file of a cycle can ask for a larger one.
memory=6144 disk=25G
mapfile -t versions < <(sed -n 's/.*redgres_\(.*\)_linux_amd64\.tar\.gz$/\1/p' "${releases}/SHA256SUMS" | sort -V)

# The network of the other computers. The runner is 192.0.2.1 there and hands the ports of
# the machine on, and the machine sees who really asks.
server=192.0.2.1
declare -A computers=([friend]=192.0.2.10 [stranger]=192.0.2.20)

say() { echo "== $* (${SECONDS} s)"; }

# is NAME WANT GOT
is() {
  if [[ "$3" == "$2" ]]; then echo "ok     $1"; else echo "not ok $1: ${3:0:400}"; fi
}

vm() {
  ssh -q -i "${work}/key" -p 2222 -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null \
    -o ConnectTimeout=5 -o ServerAliveInterval=10 -o ServerAliveCountMax=3 root@127.0.0.1 "$@"
}

# step NAME COMMAND...: one part on the machine.
step() {
  say "$1"
  shift
  vm "$@" </dev/null || { echo "not ok this step ended with $?"; return 1; }
}

# The official image of the system, checked against the checksum published with it.
download() {
  local url image sums tool=sha256sum
  case "${system}" in
    ubuntu-*)
      url="https://cloud-images.ubuntu.com/releases/${system#ubuntu-}/release" sums=SHA256SUMS
      image="${system}-server-cloudimg-amd64.img"
      ;;
    debian-12) url=https://cloud.debian.org/images/cloud/bookworm/latest ;;&
    debian-13) url=https://cloud.debian.org/images/cloud/trixie/latest ;;&
    debian-*)
      sums=SHA512SUMS tool=sha512sum
      image="${system}-genericcloud-amd64.qcow2"
      ;;
    almalinux-*)
      url="https://repo.almalinux.org/almalinux/${system#almalinux-}/cloud/x86_64/images" sums=CHECKSUM
      image="AlmaLinux-${system#almalinux-}-GenericCloud-latest.x86_64.qcow2"
      ;;
    *) echo "unknown system ${system}" >&2; return 1 ;;
  esac
  curl -fsSL --proto '=https' --retry 5 --retry-all-errors -o sums "${url}/${sums}" &&
    curl -fsSL --proto '=https' --retry 5 --retry-all-errors -o "${image}" "${url}/${image}" &&
    awk -v name="${image}" '$2 == name || $2 == "*" name' sums | "${tool}" --check --strict - &&
    qemu-img create -q -f qcow2 -b "${image}" -F qcow2 disk.qcow2 "${disk}"
}

network() {
  local name
  sudo ip link add others type bridge &&
    sudo ip addr add "${server}/24" dev others &&
    sudo ip link set others up || return 1
  for name in "${!computers[@]}"; do
    sudo ip netns add "${name}" &&
      sudo ip link add "to-${name}" type veth peer name eth0 netns "${name}" &&
      sudo ip link set "to-${name}" master others up &&
      sudo ip -n "${name}" addr add "${computers[${name}]}/24" dev eth0 &&
      sudo ip -n "${name}" link set eth0 up || return 1
  done
}

boot() {
  local forward='hostfwd=tcp:127.0.0.1:2222-:22,hostfwd=tcp:127.0.0.1:8989-:8989' port
  for port in 5432 6432 6380 8790 8989; do forward+=",hostfwd=tcp:${server}:${port}-:${port}"; done
  ssh-keygen -q -t ed25519 -N '' -C vm -f key || return 1
  printf '%s\n' '#cloud-config' 'disable_root: false' 'ssh_pwauth: false' 'ssh_authorized_keys:' "  - $(cat key.pub)" >user-data
  printf '%s\n' "instance-id: ${system}" "local-hostname: ${system//./-}" >meta-data
  cloud-localds seed.img user-data meta-data || return 1
  qemu-system-x86_64 -machine q35,accel=kvm -cpu host -smp 4 -m "${memory}" -display none -daemonize -serial file:serial.log -monitor unix:monitor,server=on,wait=off \
    -drive file=disk.qcow2,if=virtio,cache=unsafe -drive file=seed.img,if=virtio,format=raw \
    -netdev "user,id=net,ipv6=off,${forward}" -device virtio-net-pci,netdev=net -device virtio-rng-pci
}

# Waits until the machine lets root in. With an argument: until it is another start than this one.
wait_for_vm() {
  local id
  for _ in $(seq 100); do
    id="$(vm cat /proc/sys/kernel/random/boot_id </dev/null 2>/dev/null)" || id=''
    [[ -z "${id}" || "${id}" == "${1:-}" ]] || return 0
    sleep 3
  done
  echo 'not ok the machine did not come up; the end of its screen:'
  tail -n 40 serial.log | tr -cd '\11\12\40-\176'
  return 1
}

# from COMPUTER ADDRESS [SQL]: what psql gets on another computer. The address is a secret.
from() {
  TARGET="$2" SQL="${3:-select 1}" PGCONNECT_TIMEOUT=6 sudo --preserve-env=TARGET,SQL,PGCONNECT_TIMEOUT ip netns exec "$1" \
    sh -c 'psql -w -XAtq "$TARGET" -c "$SQL" 2>&1' | sed -E 's#[a-z]+://[^ ]*#[address]#g' || true
}

# Whether what psql got came from the server itself, as an answer or a refusal.
answered() {
  if [[ "$1" == *FATAL* || "$1" == *ERROR* || "$1" == 1 ]]; then echo "yes: $1"; else echo no; fi
}

first_setup() {
  local got
  say 'the first setup, from outside'
  is 'port 8989 answers the computer that installed' 200 "$(curl -s -m 10 -o /dev/null -w '%{http_code}' http://127.0.0.1:8989/api/v1/healthz || true)"
  got="$(sudo ip netns exec stranger curl -s -m 6 -o /dev/null -w '%{http_code}' "http://${server}:8989/api/v1/healthz" || true)"
  is 'and nobody else' 000 "${got}"
  got="$(sudo ip netns exec friend curl -s -m 6 -o /dev/null -w '%{http_code}' "http://${server}:8790/api/v1/healthz" || true)"
  is 'the console itself does not answer from outside' 000 "${got}"
}

other_computers() {
  local way url
  step 'open PostgreSQL for one other computer' ./vm/console.py open "${server}" "${computers[friend]}" || return 1
  for way in direct pooled; do
    url="$(vm ./vm/console.py url "${way}")"
    is "the ${way} address names this server" 1 "$(grep -c "@${server}:" <<<"${url}")"
    is "it works on that computer as it is, ${way}" "INSERT ${way}" "$(from friend "${url}" "insert into items (way) values ('friend') returning 'INSERT ${way}'")"
    is "without encryption it is refused, ${way}" 1 "$(from friend "${url%%\?*}?sslmode=disable" | grep -ciE 'no pg_hba.conf entry|SSL required|no encryption')"
    is "another computer gets no answer, ${way}" no "$(answered "$(from stranger "${url}")")"
  done
  is 'the connection is encrypted' t "$(from friend "$(vm ./vm/console.py url direct)" 'select ssl from pg_stat_ssl where pid = pg_backend_pid()')"
  is 'an administrator cannot come in from there' 1 "$(from friend "postgres://postgres:x@${server}:5432/postgres?sslmode=require" | grep -cE 'pg_hba.conf (rejects|entry)')"
  url="$(vm ./vm/console.py url direct)"
  step 'close it again' ./vm/console.py close || return 1
  is 'that computer gets no answer any more' no "$(answered "$(from friend "${url}")")"
}

restart() {
  local before kernel asked
  before="$(vm cat /proc/sys/kernel/random/boot_id)"
  kernel="$(vm uname -r)"
  step 'restart the machine from the console' ./vm/console.py reboot || return 1
  asked="${SECONDS}"
  wait_for_vm "${before}" || return 1
  echo "ok     the machine is back $((SECONDS - asked)) s after the console took the restart"
  vm systemctl is-system-running --wait </dev/null || true
  echo "       kernel before: ${kernel}, now: $(vm uname -r </dev/null)"
  vm ./vm/inside.sh kernel </dev/null
  step 'after the restart' ./vm/inside.sh host
  step 'the data' ./vm/console.py data
  vm ./vm/console.py rebooted </dev/null
  step 'SELinux after the restart' ./vm/inside.sh selinux
}

# The machine with everything on it, before Redgres.
machine() {
  say "${system}, Redgres ${versions[0]} and ${versions[1]}, ${cycle}"
  download || { echo 'not ok the image'; return 1; }
  network && boot && wait_for_vm || return 1
  (cd "${here}" && tar -cf - ./*.sh ./*.py -C .. host_state.sh) | vm 'mkdir -m 700 vm && tar --no-same-owner -xf - -C vm && chmod 755 vm/*' &&
    tar -C "${releases}" -cf - . | vm 'mkdir -m 700 release && tar --no-same-owner --no-overwrite-dir -xf - -C release && chmod 600 release/*' || return 1

  step 'the machine' ./vm/inside.sh prepare "https://github.com/${GITHUB_REPOSITORY}" "${GITHUB_SHA}"
}

rehearse_whole() {
  machine || return 1
  step 'install' ./vm/inside.sh install "${versions[0]}" || return 1
  step 'what the installation promises' ./vm/inside.sh host || true
  first_setup
  step 'a project' ./vm/console.py seed || true
  step 'its data' ./vm/console.py data || true
  step 'the URL of its Redis user' ./vm/console.py redis present || true
  other_computers || true
  step 'pgAdmin' ./vm/console.py pgadmin || true
  step 'terminal' ./vm/console.py terminal || true
  step 'the second step at sign-in' ./vm/console.py twostep || true
  step 'Redis stops, and the owner is told' ./vm/console.py alerts || true
  step 'extensions of PostgreSQL' ./vm/console.py extensions || true
  step 'the data after PostgreSQL restarted for one' ./vm/console.py data || true
  step 'backup' ./vm/console.py backup || true
  step 'a backup without Redis' ./vm/console.py without || true
  step 'Redis is back, and the owner is told' ./vm/console.py calm || true
  step 'another program takes the port of Redis, and of PostgreSQL' ./vm/thief.py || true
  step 'restore a database and Redis' ./vm/console.py restores || true
  step 'the data after the restores' ./vm/console.py data || true
  step 'restore the database with extensions' ./vm/console.py extended restore || true
  step 'backups on chosen days' ./vm/console.py schedule || true
  step 'copies to another server' ./vm/console.py copies || true
  step 'logs' ./vm/console.py logs || true
  step 'memory' ./vm/console.py memory || true
  step 'updates of the system' ./vm/console.py updates || true
  step 'SELinux' ./vm/inside.sh selinux || true
  restart || return 1
  step 'what 1.5.1 left on a server' ./vm/inside.sh older || true
  step 'update' ./vm/inside.sh update "${versions[1]}" || true
  step 'the limits after the update' ./vm/inside.sh limits updated || true
  step 'pgAdmin after the update' ./vm/console.py pgadmin || true
  step 'Redis Insight after the update' ./vm/insight.py || true
  step 'the settings that wait' ./vm/console.py waiting || true
  step 'the limits after the restart' ./vm/inside.sh limits || true
  step 'twenty websites at once' ./vm/load.sh || true
  step 'PostgreSQL ends by itself' ./vm/inside.sh comes-back || true
  step 'the data after the update' ./vm/console.py data || true
  step 'an ordinary account and the ports of the console' ./vm/ports.py || true
  step 'a database that was made by hand' ./vm/console.py by-hand || true
  step 'the page Activity after the update' ./vm/console.py activity on || true
  step 'rollback' ./vm/inside.sh rollback "${versions[0]}" || true
  step 'after the rollback' ./vm/inside.sh host || true
  step 'the data after the rollback' ./vm/console.py data || true
  step 'the extensions after update and rollback' ./vm/console.py extended || true
  step 'SELinux after update and rollback' ./vm/inside.sh selinux || true
  step 'one more backup' ./vm/console.py backup || true
  step 'its copy' ./vm/console.py copied || true
  step 'its file' ./vm/console.py download /root/vm/everything.age || true
  step 'uninstall' ./vm/inside.sh remove || true
  step 'a new server from that copy' ./vm/inside.sh move "${versions[1]}" /root/vm/everything.age || true
  step 'what the new server promises' ./vm/inside.sh host || true
  step 'its limits' ./vm/inside.sh limits || true
  step 'the data of the old server' ./vm/console.py data || true
  step 'the packages of its extensions, from the page' ./vm/console.py packages || true
  step 'the database that waited for them' ./vm/inside.sh later maps || true
  step 'the extensions on the new server' ./vm/console.py extended || true
  step 'its Redis user' ./vm/console.py redis present || true
  step 'the first backup of the new server' ./vm/console.py backup || true
  step 'SELinux on the new server' ./vm/inside.sh selinux || true
  echo 'ok     every step was run'
}

if [[ "${cycle}" != whole ]]; then
  [[ "${cycle}" =~ ^[a-z]+$ && -f "${here}/cycle-${cycle}.sh" ]] || { echo "unknown cycle ${cycle}" >&2; exit 1; }
  # shellcheck source=/dev/null
  . "${here}/cycle-${cycle}.sh"
fi
[[ "${#versions[@]}" -eq 2 ]] || { echo "needs two releases in ${releases}" >&2; exit 1; }
mkdir -p "${work}"
cd "${work}"
"rehearse_${cycle}" 2>&1 | tee result.log || true
# For the record of the release. It checks nothing.
say 'exactly what runs there'
vm ./vm/inside.sh artifacts </dev/null || true
passed="$(grep -c '^ok ' result.log || true)"
failed="$(grep -c '^not ok ' result.log || true)"
if [[ "${failed}" -gt 0 ]] || ! grep -q '^ok     every step was run$' result.log; then
  vm ./vm/inside.sh trouble </dev/null || true
  say "${system}, ${cycle}: ${passed} passed, ${failed} failed"
  grep '^not ok ' result.log || true
  exit 1
fi
say "${system}, ${cycle}: all ${passed} checks passed"
