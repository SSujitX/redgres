#!/usr/bin/env bash
# The ports of the console that root holds (ADR-038): the root script that keeps the sockets,
# what an update, a rollback and a removal do with them, and that a port which only waits is
# never taken for a console that works. Runs the real files with a fake systemctl, and with
# every path below a temporary folder. deploy/tests/vm/ports.py does it with a real systemd.
set -euo pipefail
export LC_ALL=C

repo="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
base="${HOME:-${repo}}"
[[ "${EUID}" -ne 0 ]] || base=/var/lib
work="$(mktemp -d "${base}/redgres-ports-test.XXXXXX")"
trap 'rm -rf -- "${work}"' EXIT
export work repo
failures=0

mkdir -p "${work}/bin"
# W is the folder of the case. "on" are the units that run, "taken" the ports of others.
cat >"${work}/bin/systemctl" <<'FAKE'
#!/usr/bin/env bash
echo "$*" >>"${W}/calls"
units="${W}/units" wants="${W}/units/sockets.target.wants"
case "$*" in *--now*) now=1 ;; *) now=0 ;; esac
unit="${*: -1}"
case "$1" in
  is-active) [[ -e "${W}/on/${unit}" ]] ;;
  daemon-reload) ;;
  enable) mkdir -p "${wants}"; ln -sfn "${units}/${unit}" "${wants}/${unit}" ;;
  disable) rm -f "${wants}/${unit}"; [[ "${now}" -eq 0 ]] || rm -f "${W}/on/${unit}" ;;
  stop) rm -f "${W}/on/${unit}" ;;
  start | restart)
    port="$(sed -n 's/^ListenStream=\(.*:\)\{0,1\}//p' "${units}/${unit}" 2>/dev/null)"
    [[ -z "${port}" ]] || ! grep -qx "${port}" "${W}/taken" 2>/dev/null || exit 1
    : >"${W}/on/${unit}"
    ;;
esac
FAKE
# A program chooses its own name, so this one looks like another line.
cat >"${work}/bin/ss" <<'FAKE'
#!/bin/sh
[ ! -e "${W}/listens" ] || { cat "${W}/listens"; exit 0; }
echo 'LISTEN 0 5 127.0.0.1:8790 0.0.0.0:* users:(("sshd",pid=1,",pid=4242,fd=3)) '
FAKE
cat >"${work}/bin/ps" <<'FAKE'
#!/bin/sh
case "$*" in *comm=*4242) echo thief ;; *user=*4242) echo nobody ;; *) echo root ;; esac
FAKE
chmod +x "${work}/bin/"*
program() { printf '#!/bin/sh\necho "usage: redgres [%s]" >&2; exit 2\n' "$2" >"$1"; chmod +x "$1"; }
export -f program
sed -e "s#^PATH=.*#PATH=${work}/bin:/usr/bin:/bin#" -e "s#/etc/redgres/redgres.env#\${W}/etc/redgres.env#" \
  -e "s#/var/lib/redgres/bootstrap.closed#\${W}/closed#" -e "s#^units=.*#units=\${W}/units#" "${repo}/deploy/systemd/ports.sh" >"${work}/ports.sh"

# Runs BODY in a fresh shell, so a failed step anywhere in it fails the test.
t() {
  local name="$1" body="$2" out rc=0
  out="$(W="${work}/case" bash -c '
    set -euo pipefail
    export W; mkdir -p "${W}/etc" "${W}/units" "${W}/on"; : >"${W}/calls"; : >"${W}/taken"
    env="${W}/etc/redgres.env"
    cat >"${env}" <<SETTINGS
REDGRES_ADDRESS=127.0.0.1:8790
REDGRES_BOOTSTRAP_ADDRESS=0.0.0.0:8989
REDGRES_TOOL_GATE_PGADMIN_LISTEN=127.0.0.1:5050
REDGRES_TOOL_GATE_PGADMIN_UPSTREAM=http://127.0.0.1:5052
REDGRES_TOOL_GATE_REDISINSIGHT_LISTEN=127.0.0.1:5540
REDGRES_TOOL_GATE_REDISINSIGHT_UPSTREAM=http://127.0.0.1:5542
SETTINGS
    program "${W}/new" "serve LISTEN_FDS"; program "${W}/old" serve
    ports() { bash -p "${work}/ports.sh" "$@"; }
    listens() { sed -n "s/^ListenStream=//p" "${W}/units/redgres-$1.socket" 2>/dev/null || true; }
    running() { ls "${W}/on" | tr "\n" " "; }
    all="redgres-console.socket redgres-pgadmin.socket redgres-redisinsight.socket redgres-setup.socket "
    same() { [[ "$1" == "$2" ]] || { echo "want: $1"; echo "got:  $2"; return 1; }; }
    called() { grep -qx -- "$1" "${W}/calls" || { cat "${W}/calls"; return 1; }; }
    before() { [[ "$(grep -nx -m1 -- "$1" "${W}/calls" | cut -d: -f1)" -lt "$(grep -nx -- "$2" "${W}/calls" | tail -n 1 | cut -d: -f1)" ]] || { cat "${W}/calls"; return 1; }; }
    fails() { local rc=0; ( set -e; "$@" ) >"${W}/fails.out" 2>&1 || rc=$?; [[ "${rc}" -ne 0 ]]; }
    trap "echo \"failed: \${BASH_COMMAND}\"" ERR
    '"${body}" 2>&1)" || rc=$?
  if [[ "${rc}" -eq 0 ]]; then
    printf 'ok - %s\n' "${name}"
  else
    printf 'not ok - %s (rc=%s)\n%s\n' "${name}" "${rc}" "$(printf '%s\n' "${out}" | tail -n 12 | sed 's/^/   /')"
    failures=$((failures + 1))
  fi
  rm -rf -- "${work}/case"
}

# --- deploy/systemd/ports.sh ---
t 'root holds every port of the settings' '
  ports "${W}/new" >"${W}/out"; same "${all}" "$(running)"
  same "127.0.0.1:8790 127.0.0.1:5050 127.0.0.1:5540 8989" "$(listens console) $(listens pgadmin) $(listens redisinsight) $(listens setup)"
  for name in console pgadmin redisinsight setup; do
    unit="${W}/units/redgres-${name}.socket"
    # A request must not start the console, and no number of requests may close the port.
    for line in "Service=redgres-ports-idle@${name}.service" "FileDescriptorName=${name}" TriggerLimitIntervalSec=0 StartLimitIntervalSec=0 WantedBy=sockets.target; do
      grep -qx "${line}" "${unit}" || { echo "${name}: ${line}"; exit 1; }
    done
    [[ -L "${W}/units/sockets.target.wants/redgres-${name}.socket" ]]
  done
  grep -q "^ConditionPathExists=!.*closed$" "${W}/units/redgres-setup.socket"
  before daemon-reload "start redgres-console.socket"; [[ -z "$(find "${W}/units" -name "*.next")" ]]'
t 'and leaves a socket alone that is as it should be' '
  ports "${W}/new" >/dev/null; : >"${W}/calls"; ports "${W}/new" >"${W}/out"; [[ ! -s "${W}/out" ]]
  if grep -v "^is-active" "${W}/calls"; then exit 1; fi'
t 'another address: the old socket closes first, and the others stay open' '
  ports "${W}/new" >/dev/null; : >"${W}/calls"; echo "REDGRES_ADDRESS=127.0.0.1:8791" >>"${env}"; ports "${W}/new" >/dev/null
  same 127.0.0.1:8791 "$(listens console)"; same "${all}" "$(running)"; before "stop redgres-console.socket" daemon-reload; before daemon-reload "start redgres-console.socket"
  same 1 "$(grep -c "^stop" "${W}/calls")"; same 1 "$(grep -c "^start" "${W}/calls")"'
t 'the settings can be written by the web process, so root opens only what that process could open too' '
  while read -r address want; do
    echo "REDGRES_ADDRESS=${address}" >"${env}"; rm -rf "${W}/units" "${W}/on"; mkdir "${W}/units" "${W}/on"; ports "${W}/new" >/dev/null
    same "${address} ${want:-}" "${address} $(listens console)"
  done <<LIST
127.0.0.1:8790 127.0.0.1:8790
localhost:8790 127.0.0.1:8790
[::1]:8790 [::1]:8790
"127.0.0.1:9000"  127.0.0.1:9000
127.0.0.1:0443
127.0.0.1:1023
127.0.0.1:1024 127.0.0.1:1024
127.0.0.1:65536
127.0.0.1:99999999999999999999
0.0.0.0:8790
192.0.2.1:8790
[::]:8790
example.com:8790
/run/some.sock
127.0.0.1:8790\nExecStart=/bin/sh
127.0.0.1:x[\$(id)]
LIST
  # The setup address is for other computers.
  while read -r address want; do
    echo "REDGRES_BOOTSTRAP_ADDRESS=${address}" >"${env}"; rm -rf "${W}/units" "${W}/on"; mkdir "${W}/units" "${W}/on"; ports "${W}/new" >/dev/null
    same "${address} ${want:-}" "${address} $(listens setup)"
  done <<LIST
0.0.0.0:8989 8989
[::]:9898 9898
192.0.2.1:8989 192.0.2.1:8989
[2001:db8::1]:8989 [2001:db8::1]:8989
0.0.0.0:443

LIST'
t 'the last line counts, as for the console' '
  printf "REDGRES_ADDRESS=127.0.0.1:1111\n#REDGRES_ADDRESS=127.0.0.1:2222\nREDGRES_ADDRESS= \"127.0.0.1:3333\" \r\n" >"${env}"; ports "${W}/new" >/dev/null; same 127.0.0.1:3333 "$(listens console)"'
t 'without settings there is the console alone, and a door without a tool stays closed' '
  rm "${env}"; ports "${W}/new" >/dev/null; same "redgres-console.socket " "$(running)"; same 127.0.0.1:8790 "$(listens console)"
  echo "REDGRES_TOOL_GATE_PGADMIN_LISTEN=127.0.0.1:5050" >"${env}"; ports "${W}/new" >/dev/null; same "redgres-console.socket " "$(running)"'
t 'after the setup address closed for good nothing holds it' '
  ports "${W}/new" >/dev/null; : >"${W}/closed"; ports "${W}/new" >/dev/null
  [[ ! -e "${W}/units/redgres-setup.socket" && ! -e "${W}/on/redgres-setup.socket" && ! -L "${W}/units/sockets.target.wants/redgres-setup.socket" && -e "${W}/on/redgres-console.socket" ]]
  # A link in the folder of the web process counts, too.
  rm "${W}/closed"; ln -s /nowhere "${W}/closed"; ports "${W}/new" >/dev/null; [[ ! -e "${W}/units/redgres-setup.socket" ]]
  # An installation that begins again opens it again.
  rm "${W}/closed"; ports "${W}/new" >/dev/null; same "${all}" "$(running)"'
t 'an older version finds every port free, whoever put it in place' '
  ports "${W}/new" >/dev/null; ports "${W}/old" >/dev/null; same "" "$(running)"; same "" "$(ls "${W}/units" | grep socket$ || true)"
  : >"${W}/calls"; ports "${W}/old"; [[ ! -s "${W}/calls" ]]
  # One that is not there at all.
  ports "${W}/none"; ports "${W}/new" >/dev/null; same "${all}" "$(running)"'
t 'a program that was faster is named' '
  echo 8790 >"${W}/taken"; rc=0; ports "${W}/new" >"${W}/out" 2>&1 || rc=$?; same 3 "${rc}"
  grep -qx "ports: root could not take 127.0.0.1:8790 for console, because another program has it: thief, process 4242 of the account nobody. Do not sign in there. End that program, then run: systemctl restart redgres" "${W}/out" || { cat "${W}/out"; exit 1; }
  same "redgres-pgadmin.socket redgres-redisinsight.socket redgres-setup.socket " "$(running)"
  # The console can do without the door of a tool.
  echo 5050 >"${W}/taken"; rm "${W}/on/redgres-pgadmin.socket"; ports "${W}/new" >"${W}/out" 2>&1; grep -q "could not take 127.0.0.1:5050 for pgadmin" "${W}/out"; [[ -e "${W}/on/redgres-console.socket" ]]
  # But not without the setup address, as long as that is in the settings.
  echo 8989 >"${W}/taken"; rm "${W}/on/redgres-setup.socket"; rc=0; ports "${W}/new" >"${W}/out" 2>&1 || rc=$?; same 3 "${rc}"; grep -q "could not take 8989 for setup, because another program has it: thief" "${W}/out"
  # The next start tries it again.
  : >"${W}/taken"; ports "${W}/new" >/dev/null; same "${all}" "$(running)"'

# --- the installer ---
libraries='
  script_dir="${repo}/deploy" PATH="${work}/bin:${PATH}"; hash -r
  for lib in common ui progress pins state platform platform_rhel mutate app_install port_units release; do source "${repo}/deploy/lib/${lib}.sh"; done
  export REDGRES_ENV_FILE="${env}" REDGRES_SYSTEMD_UNIT_DIR="${W}/units" REDGRES_LIBEXEC_DIR="${W}/libexec" REDGRES_ETC_DIR="${W}/etc" REDGRES_VAR_DIR="${W}/var" REDGRES_DOMAIN_UNIT_SRC="${W}/src"
  cp -r "${repo}/deploy/systemd" "${W}/src"; cp "${work}/ports.sh" "${W}/src/ports.sh"
  ours() { (cd "${W}" && find units libexec -name "*" -type f 2>/dev/null | sort | tr "\n" " "); }
'
t 'the installer puts the units in, and takes all of them away for an older version' "${libraries}"'
  umask 077; redgres_hold_ports "${W}/new" >"${W}/out"; same "${all}" "$(running)"; grep -q "root holds 127.0.0.1:8790 for console" "${W}/out"
  same "libexec/ports.sh units/redgres-console.socket units/redgres-pgadmin.socket units/redgres-ports-idle@.service units/redgres-ports.service units/redgres-redisinsight.socket units/redgres-setup.socket units/redgres.service.d/redgres.conf " "$(ours)"
  same "755 755 644 644" "$(stat -c %a "${W}/libexec/ports.sh" "${W}/units/redgres.service.d" "${W}/units/redgres.service.d/redgres.conf" "${W}/units/redgres-ports.service" | tr "\n" " " | sed "s/ $//")"
  same "${all% }" "$(sed -n "s/^Sockets=//p" "${W}/units/redgres.service.d/redgres.conf")"
  redgres_hold_ports "${W}/new" >"${W}/out"; [[ ! -s "${W}/out" ]]
  : >"${W}/calls"; redgres_hold_ports "${W}/old" >"${W}/out"; same "" "$(ours)"; same "" "$(running)"; [[ ! -e "${W}/units/redgres.service.d" ]]; grep -q "this version opens them itself" "${W}/out"
  before "disable --now redgres-console.socket" daemon-reload
  # What the owner put beside the unit stays, and a server that never had it hears nothing.
  mkdir "${W}/units/redgres.service.d"; echo "[Service]" >"${W}/units/redgres.service.d/own.conf"; redgres_hold_ports "${W}/new" >/dev/null; redgres_hold_ports "${W}/old" >/dev/null
  same "units/redgres.service.d/own.conf " "$(ours)"; : >"${W}/calls"; redgres_hold_ports "${W}/old" >"${W}/out"; [[ ! -s "${W}/out" && ! -s "${W}/calls" ]]'
t 'the installer says who took the port of the console, and goes on without the rest' "${libraries}"'
  echo 8790 >"${W}/taken"; rc=0; redgres_hold_ports "${W}/new" >"${W}/out" || rc=$?; same 1 "${rc}"
  [[ "${REDGRES_PORT_TAKEN}" == "root could not take 127.0.0.1:8790 for console, because another program has it: thief, process 4242 of the account nobody. Do not sign in there."*"run this command again" ]] || { echo "${REDGRES_PORT_TAKEN}"; exit 1; }
  # Not the ports, but the disk or systemd.
  : >"${W}/taken"; rm "${W}/src/redgres-ports.service"; redgres_hold_ports "${W}/new" >"${W}/out"; grep -q "ports of the console: NOT set up" "${W}/out"
  cp "${repo}/deploy/systemd/redgres-ports.service" "${W}/src/"; printf "#!/bin/sh\necho no; exit 1\n" >"${W}/src/ports.sh"; redgres_hold_ports "${W}/new" >"${W}/out"; grep -q "ports of the console: NOT set up" "${W}/out"'
# What an update and a rollback do, in their order.
steps="${libraries}"'
  releases="${W}/releases"; link="${W}/current"; mkdir -p "${releases}/1.6.2" "${W}/from"; ln -s "${releases}/1.6.2" "${link}"; program "${releases}/1.6.2/redgres" serve; : >"${W}/on/redgres.service"
  program "${W}/from/redgres" "serve LISTEN_FDS"; echo 1.6.3 >"${W}/from/VERSION"
  redgres_opt_releases_dir() { printf "%s" "${releases}"; }; redgres_opt_current_link() { printf "%s" "${link}"; }
  redgres_extract_release_staging() { cp -r "${W}/from/." "$2/"; }
  redgres_locate_extracted_binary() { printf "%s/redgres" "$1"; }; redgres_locate_extracted_version() { printf "%s/VERSION" "$1"; }
  for step in lock_releases refuse_while_restoring env_sane recover_unfinished update_verify_checksum adopt_legacy_vault_secret chmod_opt_layout \
    finish_restore snapshot_rollback_runtime restore_rollback_runtime clear_requests drop_renewal_requests drop_backup_requests note_unfinished forget_unfinished \
    write_unit_file release_state_folder ensure_domain_secret_env install_domain_runtime install_bootstrap_ufw_helper silent_services \
    ensure_backup_env start_triggers prune_releases prune_release_downloads redis_fits_release update_redis_conf redis_network redis_network_notice redis_log_limit settings_back \
    fetch_expert_tools update_expert_tools refresh_domain_packages; do
    eval "redgres_${step}() { :; }"
  done
  redgres_answers() { echo "ports: $(running)" >>"${W}/calls"; [[ ! -e "${W}/broken" || "$(readlink "${link}")" != *"$(cat "${W}/broken" 2>/dev/null)" ]]; }; redgres_probe_healthz() { redgres_answers; }
  REDGRES_OPT_ROOT=/opt/redgres REDGRES_UNFINISHED=0
'
t 'an update holds the ports as soon as the old console has stopped' "${steps}"'
  ( redgres_update_apply "${W}/any.tar.gz" ) >"${W}/out"; same "${releases}/1.6.3" "$(readlink "${link}")"
  before "stop redgres.service" "start redgres-console.socket"; before "start redgres-console.socket" "restart redgres.service"; called "ports: redgres-console.socket redgres-pgadmin.socket redgres-redisinsight.socket redgres-setup.socket redgres.service "
  # From here on no update lets go of them.
  : >"${W}/calls"; echo 1.6.4 >"${W}/from/VERSION"; ( redgres_update_apply "${W}/any.tar.gz" ) >"${W}/out"; same "${releases}/1.6.4" "$(readlink "${link}")"
  if grep -E "^(stop|disable|restart) .*socket" "${W}/calls"; then exit 1; fi'
t 'a rollback, or a new version that fails, gives them back before the old console starts' "${steps}"'
  ( redgres_update_apply "${W}/any.tar.gz" ) >"${W}/out"; : >"${W}/calls"; ( redgres_rollback_apply 1.6.2 ) >"${W}/out"; same "${releases}/1.6.2" "$(readlink "${link}")"
  before "stop redgres.service" "disable --now redgres-console.socket"; before "disable --now redgres-console.socket" "restart redgres.service"; same "redgres.service " "$(running)"; same "" "$(ours)"
  # Forward again, without a download.
  : >"${W}/calls"; ( redgres_rollback_apply 1.6.3 ) >"${W}/out"; before "start redgres-console.socket" "restart redgres.service"; same "${all}redgres.service " "$(running)"; ( redgres_rollback_apply 1.6.2 ) >"${W}/out"
  : >"${W}/calls"; echo 1.6.4 >"${W}/from/VERSION"; echo 1.6.4 >"${W}/broken"; fails redgres_update_apply "${W}/any.tar.gz"; same "${releases}/1.6.2" "$(readlink "${link}")"
  same "redgres.service " "$(running)"; before "start redgres-console.socket" "disable --now redgres-console.socket"; called "ports: redgres.service "'
t 'an update ends when somebody else took the port in that moment, and names him' "${steps}"'
  for port in 8790 8989; do
    echo "${port}" >"${W}/taken"; fails redgres_update_apply "${W}/any.tar.gz"; same "${releases}/1.6.2" "$(readlink "${link}")"; grep -q "another program has it: thief.*Do not sign in there.*run this command again" "${W}/fails.out"
    same "redgres.service " "$(running)"; same "" "$(ours)"
    # Nobody waits for an answer of that program, or believes it.
    if grep "^ports: " "${W}/calls"; then exit 1; fi
  done'
t 'an application in another folder has nothing to do with the ports' "${steps}"'
  REDGRES_OPT_ROOT="${W}/opt"; ( redgres_update_apply "${W}/any.tar.gz" ) >"${W}/out"; same "${releases}/1.6.3" "$(readlink "${link}")"; same "" "$(ours)"'

# --- a port that waits is no console ---
t 'a question that only waits is not asked, and counts as no answer' "${libraries}"'
  eval "$(declare -f redgres_healthz_answers | sed "s|-x /usr/bin/curl|-n 1|; s|/usr/bin/curl|curl|g")"; curl() { echo "curl ${*: -1}" >>"${W}/calls"; }
  : >"${W}/on/redgres-console.socket"; fails redgres_healthz_answers; if grep "^curl" "${W}/calls"; then exit 1; fi
  began="${SECONDS}"; fails redgres_probe_healthz 2; ((SECONDS - began < 8))
  : >"${W}/on/redgres.service"; redgres_healthz_answers postgres; called "curl http://127.0.0.1:8790/api/v1/healthz?service=postgres"
  # An older version, and a server without systemd.
  rm "${W}/on/"*; redgres_healthz_answers; systemctl() { return 127; }; redgres_healthz_answers
  # The address of the settings, and only one of this machine.
  echo "REDGRES_ADDRESS=127.0.0.1:9100" >"${env}"; same http://127.0.0.1:9100/api/v1/healthz "$(redgres_healthz_url)"; echo "REDGRES_ADDRESS=192.0.2.1:9100" >"${env}"; same http://127.0.0.1:8790/api/v1/healthz "$(redgres_healthz_url)"
  # The name could lead to ::1, and there is nobody of ours.
  echo "REDGRES_ADDRESS=localhost:9100" >"${env}"; same http://127.0.0.1:9100/api/v1/healthz "$(redgres_healthz_url)"'
t 'the answer of a program of another account is never that of the console' '
  id() { echo 990; }
  for file in deploy/lib/release.sh scripts/install-summary.sh; do
    unset -f redgres_console_has_port; eval "$(sed -n "/^redgres_console_has_port() {/,/^}/p" "${repo}/${file}")"; PATH="${work}/bin:${PATH}"; hash -r
    while read -r want url at rest; do
      echo "LISTEN 0 4096 ${at} x:* ${rest} ino:7 sk:1 cgroup:/system.slice/uid:1 <->" >"${W}/listens"
      got=yes; redgres_console_has_port "http://${url}/api/v1/healthz" || got=no; same "${file} ${url} ${at} ${rest} ${want}" "${file} ${url} ${at} ${rest} ${got}"
    done <<LIST
yes 127.0.0.1:8790 127.0.0.1:8790 uid:990
yes 127.0.0.1:8790 127.0.0.1:8790
no 127.0.0.1:8790 127.0.0.1:8790 uid:65534
no 127.0.0.1:8790 127.0.0.1%lo:8790 uid:65534
no 127.0.0.1:8790 0.0.0.0:8790 uid:65534
no 127.0.0.1:8790 *:8790 uid:65534
yes 127.0.0.1:8790 [::]:8790 uid:65534
yes 127.0.0.1:8790 127.0.0.2:8790 uid:65534
no [::1]:8790 [::]:8790 uid:65534
no [::1]:8790 [::1]:8790 uid:65534
LIST
    # Nothing there, and a server without ss.
    : >"${W}/listens"; redgres_console_has_port http://127.0.0.1:8790/; ss() { return 127; }; redgres_console_has_port http://127.0.0.1:8790/; unset -f ss
  done'
t 'a new version that hangs, or ends again and again, does not keep an update waiting for minutes' "${libraries}"'
  # Three tries of five seconds each would be 15.
  redgres_healthz_answers() { command sleep 4; return 1; }; began="${SECONDS}"; fails redgres_probe_healthz 3; grep -q "healthz failed" "${W}/fails.out"; ((SECONDS - began < 13))
  # One that only lacks its database is asked as often as before.
  asked=0; redgres_healthz_answers() { [[ -z "${1:-}" ]] || { asked=$((asked + 1)); return 1; }; }; redgres_probe_healthz 2 postgres >/dev/null || true; same 2 "${asked}"'
t 'upgrade.sh and the application alone look at the console, too' '
  PATH="${work}/bin:${PATH}"; hash -r; for name in console_has_port wait_for_healthz; do eval "$(sed -n "/^redgres_${name}() {/,/^}/p" "${repo}/scripts/install-summary.sh")"; done; curl() { echo curl >>"${W}/calls"; }; sleep() { :; }
  : >"${W}/on/redgres-console.socket"; fails redgres_wait_for_healthz http://127.0.0.1:1/ 2; if grep "^curl" "${W}/calls"; then exit 1; fi
  : >"${W}/on/redgres.service"; redgres_wait_for_healthz http://127.0.0.1:1/ 2; rm "${W}/on/"*; redgres_wait_for_healthz http://127.0.0.1:1/ 2
  echo "LISTEN 0 5 127.0.0.1:1 0.0.0.0:* uid:65534" >"${W}/listens"; : >"${W}/calls"; fails redgres_wait_for_healthz http://127.0.0.1:1/ 2; if grep "^curl" "${W}/calls"; then exit 1; fi'
t 'and ask where the settings say that the console answers' '
  for name in plain env_value local_healthz; do eval "$(sed -n "/^redgres_${name}() {/,/^}/p" "${repo}/scripts/install-summary.sh")"; done; export REDGRES_ENV_FILE="${env}"
  same http://127.0.0.1:8790/api/v1/healthz "$(redgres_local_healthz)"; echo "REDGRES_ADDRESS=127.0.0.1:9100" >>"${env}"; same http://127.0.0.1:9100/api/v1/healthz "$(redgres_local_healthz)"
  echo "REDGRES_ADDRESS=localhost:9100" >>"${env}"; same http://127.0.0.1:9100/api/v1/healthz "$(redgres_local_healthz)"
  echo "REDGRES_ADDRESS=192.0.2.1:9100" >>"${env}"; same http://127.0.0.1:8790/api/v1/healthz "$(redgres_local_healthz)"; rm "${env}"; same http://127.0.0.1:8790/api/v1/healthz "$(redgres_local_healthz)"
  for file in upgrade.sh scripts/install-common.sh; do grep -q "=\"\$(redgres_local_healthz)\"\$" "${repo}/${file}" || { echo "${file}"; exit 1; }; done'
t 'the application alone gets the units before its first start' '
  PATH="${work}/bin:${PATH}"; hash -r; for name in redgres_install_console_ports; do eval "$(sed -n "/^${name}() {/,/^}/p" "${repo}/scripts/install-summary.sh")"; done
  export REDGRES_SYSTEMD_UNIT_DIR="${W}/units" REDGRES_LIBEXEC_DIR="${W}/libexec"
  redgres_install_console_ports "${repo}/deploy" "${W}/new"; [[ -x "${W}/libexec/ports.sh" && -f "${W}/units/redgres.service.d/redgres.conf" ]]; same "" "$(running)"
  # A release from before that.
  mkdir "${W}/older"; redgres_install_console_ports "${W}/older" "${W}/old"
  body="$(sed -n "/^redgres_install_application() {/,/^}/p" "${repo}/scripts/install-common.sh")"; first="${body%%redgres_install_console_ports*}"; second="${body%%systemctl restart redgres.service*}"; [[ "${#first}" -lt "${#second}" && "${#second}" -lt "${#body}" ]]'

[[ "${failures}" -eq 0 ]] || { printf '%s failed\n' "${failures}"; exit 1; }
