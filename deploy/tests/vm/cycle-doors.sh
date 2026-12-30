#!/usr/bin/env bash
# The cycle "doors" of run.sh: who gets in, and what stays secret. The terminal, the setup
# address, PostgreSQL for one other computer, all ports from outside, the passwords and keys in
# logs and files, and who may write or start what Redgres brought. doors.py is its part on the
# machine. usage: run.sh SYSTEM RELEASES doors
# shellcheck disable=SC2154,SC2034

# The machine has a second network card on the network of the other computers, with an address
# of its own there. The first card hands on some ports only, and only of IPv4.
machine=192.0.2.2
machine6=2001:db8:2::2
computers[owner]=192.0.2.30
declare -A computers6=([owner]=2001:db8:2::30 [friend]=2001:db8:2::10 [stranger]=2001:db8:2::20)

qemu-system-x86_64() {
  sudo ip tuntap add to-machine mode tap user "$(id -un)" && sudo ip link set to-machine master others up || return 1
  command qemu-system-x86_64 "$@" -netdev tap,id=street,ifname=to-machine,script=no,downscript=no \
    -device virtio-net-pci,netdev=street,mac=52:54:00:00:02:02
}

street() {
  local name
  # The Docker of the runner refuses what crosses a bridge.
  sudo sysctl -qw net.bridge.bridge-nf-call-iptables=0 net.bridge.bridge-nf-call-ip6tables=0 2>/dev/null || true
  for name in "${!computers6[@]}"; do
    sudo ip -n "${name}" link set lo up && sudo ip -n "${name}" -6 addr add "${computers6[${name}]}/64" dev eth0 nodad || return 1
  done
  sudo apt-get install -y -qq --no-install-recommends nmap >/dev/null || return 1
  step 'the second network card' ./vm/doors.py card "${machine}/24" "${machine6}/64" || return 1
  # From here on root comes from the computer of the owner, also after a restart.
  vm() {
    sudo ip netns exec owner ssh -q -i "${work}/key" -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null \
      -o ConnectTimeout=5 -o ServerAliveInterval=10 -o ServerAliveCountMax=3 "root@${machine}" "$@"
  }
  is 'the owner reaches the machine over it' "${computers[owner]}" "$(vm printenv SSH_CONNECTION </dev/null | cut -d' ' -f1)"
}

# at COMPUTER COMMAND...
at() {
  local name="$1"
  shift
  sudo ip netns exec "${name}" "$@"
}

# answer COMPUTER URL: the number of the answer, 000 without one.
answer() {
  at "$1" curl -gs -m 6 -o /dev/null -w '%{http_code}' "$2" || true
}

# ports COMPUTER ADDRESS: all TCP ports that take a connection.
ports() {
  local six=()
  [[ "$2" != *:* ]] || six=(-6)
  at "$1" nmap ${six[@]+"${six[@]}"} -n -Pn -sS -p- -T4 --min-rate 8000 --max-retries 1 -oG - "$2" 2>&1 | grep -oE '[0-9]+/open/' | tr -dc '0-9\n' | xargs
}

# datagrams COMPUTER ADDRESS: all UDP ports that did not say that they are closed, those asked a second time.
datagrams() {
  local found
  found="$(silent_ports "$1" "$2" -p- --min-rate 3000 --max-retries 2 | paste -sd,)"
  [[ -z "${found}" ]] || silent_ports "$1" "$2" -p "${found}" --max-retries 6
}

# silent_ports COMPUTER ADDRESS OPTION...: one port in a line.
silent_ports() {
  local from="$1" to="$2" out
  shift 2
  [[ "${to}" != *:* ]] || set -- -6 "$@"
  # No port at all is the good answer, so a scan that did not run must not look like it.
  out="$(at "${from}" nmap "$@" -n -Pn -sU -T4 -oG - "${to}" 2>&1)" || { echo "nmap failed after ${SECONDS} s"; return 0; }
  grep -oE '[0-9]+/open(\|filtered)?/' <<<"${out}" | tr -dc '0-9\n' | sort || true
}

# owner_runs COMMAND: a part of doors.py on the computer of the owner, with AT as the address of the console.
owner_runs() {
  vm cat vm/owner.pass </dev/null | at owner env "AT=$2" python3 "${here}/doors.py" "$1" || echo "not ok this step ended with $?"
}

terminal() {
  local ssh=(ssh -q -i "${work}/key" -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -S "${work}/forward")
  step 'the terminal of a new installation' ./vm/doors.py off
  step 'turn it on' ./vm/doors.py on
  step 'another owner password' ./vm/doors.py password
  say 'the terminal through ssh -L'
  if at owner "${ssh[@]}" -M -f -N -o ExitOnForwardFailure=yes -L 18790:127.0.0.1:8790 "root@${machine}" </dev/null; then
    owner_runs way 127.0.0.1:18790
    at owner "${ssh[@]}" -O exit "root@${machine}" </dev/null
  else
    echo 'not ok ssh -L'
  fi
  say 'the terminal on the setup address'
  owner_runs plain "${machine}:8989"
  is 'a stranger gets no answer there' 000 "$(answer stranger "http://${machine}:8989/api/v1/terminal")"
  is 'nor from the console itself' 000 "$(answer stranger "http://${machine}:8790/api/v1/terminal")"
  step 'turn the terminal off' ./vm/doors.py ends
}

setup_address() {
  local name
  is "the setup address answers the owner$1" 200 "$(answer owner "http://${machine}:8989/api/v1/healthz")"
  for name in friend stranger; do
    is "and not the computer ${name}" 000 "$(answer "${name}" "http://${machine}:8989/api/v1/healthz")"
  done
  is 'nor the owner over IPv6, an address that nobody named' 000 "$(answer owner "http://[${machine6}]:8989/api/v1/healthz")"
}

# scan WHEN: what a stranger finds, and what he would find without the firewall.
scan() {
  local to
  for to in "${machine}" "${machine6}"; do
    is "a stranger finds only SSH$1, all TCP ports of ${to}" 22 "$(ports stranger "${to}")"
  done
}

# Without the firewall only Redgres itself keeps others out.
without_firewall() {
  local to from
  say 'a stranger whom no firewall holds'
  for from in "${computers[stranger]}" "${computers6[stranger]}"; do vm ./vm/doors.py wall down "${from}" </dev/null; done
  for to in "${machine}" "${machine6}"; do
    is "he finds SSH and the setup address, all TCP ports of ${to}" '22 8989' "$(ports stranger "${to}")"
    is "and no UDP port that was not there before, ${to}" '' "$(comm -13 "udp-${to}" <(datagrams stranger "${to}"))"
  done
  is 'the setup address tells him nothing' 000 "$(answer stranger "http://${machine}:8989/")"
  is 'nor over IPv6' 000 "$(answer stranger "http://[${machine6}]:8989/")"
  containers
  for from in "${computers[stranger]}" "${computers6[stranger]}"; do vm ./vm/doors.py wall up "${from}" </dev/null; done
}

# Somebody on the same network can send to any address behind the machine.
containers() {
  local name address port
  while read -r name address port; do
    sudo ip -n stranger route replace "${address}/32" via "${machine}"
    is "nor does the container ${name} answer him" no "$(at stranger timeout 5 bash -c "exec 3<>/dev/tcp/${address}/${port}" 2>/dev/null && echo yes || echo no)"
  done < <(vm ./vm/doors.py containers </dev/null)
}

databases() {
  local way url
  local -A urls
  step 'open PostgreSQL for the friend' ./vm/console.py open "${machine}" "${computers[friend]}" || return 1
  for way in direct pooled; do
    urls[${way}]="$(vm ./vm/console.py url "${way}" </dev/null)"
    url="${urls[${way}]}"
    is "the friend gets in, ${way}" "friend ${way}" "$(from friend "${url}" "select 'friend ${way}'")"
    is "not without encryption, ${way}" 1 "$(from friend "${url%%\?*}?sslmode=disable" | grep -ciE 'no pg_hba.conf entry|SSL required|no encryption')"
    is "a stranger gets no answer, ${way}" no "$(answered "$(from stranger "${url}")")"
  done
  is 'the friend finds SSH and these two' '22 5432 6432' "$(ports friend "${machine}")"
  scan ' while PostgreSQL is open'
  vm ./vm/doors.py wall down "${computers[stranger]}" </dev/null
  for way in direct pooled; do
    is "without the firewall the server itself refuses the stranger, ${way}" refused "$(from stranger "${urls[${way}]}" | sed -n '/FATAL/{s/.*/refused/p;q}')"
  done
  vm ./vm/doors.py wall up "${computers[stranger]}" </dev/null
  step 'close it again' ./vm/console.py close || return 1
  vm ./vm/doors.py wall down "${computers[friend]}" </dev/null
  for way in direct pooled; do
    is "the friend gets no answer any more, ${way}" no "$(answered "$(from friend "${urls[${way}]}")")"
  done
  is 'and finds both ports closed, also without the firewall' '22 8989' "$(ports friend "${machine}")"
  vm ./vm/doors.py wall up "${computers[friend]}" </dev/null
}

come_back() {
  local before
  before="$(vm cat /proc/sys/kernel/random/boot_id </dev/null)"
  say 'restart the machine'
  vm systemctl reboot </dev/null || true
  wait_for_vm "${before}" || return 1
  vm systemctl is-system-running --wait </dev/null || true
  setup_address ' after a restart of the machine'
  scan ' after the restart'
}

# Asks the setup address again and again, as the owner and as a stranger, while the other steps go on.
look_on() {
  local owner url="http://${machine}:8989/api/v1/healthz"
  while kill -0 $$ 2>/dev/null; do
    owner="$(answer owner "${url}")"
    [[ "${owner}" == 200 ]] || owner="$(answer owner "${url}")"
    echo "${owner} $(answer stranger "${url}")"
    sleep 5
  done
}

# The setup address stays open for longer than the 30 minutes that it has when it answers everybody (ADR-024).
late() {
  local seconds
  seconds="$(vm ./vm/doors.py uptime </dev/null)"
  say "the console runs for ${seconds} s"
  ((seconds > 1860)) || sleep $((1861 - seconds))
  kill "${looking}"
  setup_address ' after more than 30 minutes'
  is "in all that time it answered the owner and no stranger, asked $(wc -l <address.log) times" '' "$(grep -vx '200 000' address.log | sort | uniq -c | xargs)"
}

rehearse_doors() {
  machine || return 1
  street || { echo 'not ok the network'; return 1; }
  say 'the machine from outside, before Redgres'
  vm ./vm/doors.py wall down "${computers[stranger]}" </dev/null
  vm ./vm/doors.py wall down "${computers6[stranger]}" </dev/null
  for to in "${machine}" "${machine6}"; do
    datagrams stranger "${to}" >"udp-${to}"
    echo "       UDP ports of ${to} that did not say that they are closed: $(xargs <"udp-${to}")"
  done
  vm ./vm/doors.py wall up "${computers[stranger]}" </dev/null
  vm ./vm/doors.py wall up "${computers6[stranger]}" </dev/null
  step 'what it had before' ./vm/doors.py before
  step 'install' ./vm/inside.sh install "${versions[0]}" empty || return 1
  step 'the account' "sed -n 's/^  http:.*\/setup#//p' vm/install.log | ./vm/console.py account" || return 1
  setup_address ''
  terminal
  step 'the console crashes' ./vm/doors.py crash
  step 'what stays of the terminal' ./vm/doors.py silent
  look_on >address.log &
  looking=$!
  step 'two projects' ./vm/doors.py projects
  step 'secrets in the logs' ./vm/doors.py planted
  step 'what the page Logs shows of them' ./vm/doors.py hidden
  step 'where a secret may not be' ./vm/doors.py nowhere
  step 'what others can read' ./vm/doors.py closed
  step 'what others can write or start' ./vm/doors.py rights
  step 'the helpers that answer on a socket' ./vm/doors.py sockets
  # Before the next step, whose wrong requests SELinux may well refuse.
  step 'SELinux until now' ./vm/inside.sh selinux
  step 'wrong requests for the jobs of root' ./vm/doors.py requests
  scan ''
  without_firewall
  databases || true
  late
  come_back || return 1
  step 'SELinux after the restart' ./vm/inside.sh selinux
  step 'close the setup address' ./vm/doors.py shut
  is 'then it does not answer the owner either' 000 "$(answer owner "http://${machine}:8989/api/v1/healthz")"
  echo 'ok     every step was run'
}
