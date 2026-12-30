#!/usr/bin/env bash
# Failure propagation, install journal/resume, Redis user file, and the
# bootstrap source restriction. No host mutation: system commands are functions.
set -euo pipefail

repo="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
base="${HOME:-${repo}}"
# As root some cases write as redgres, which cannot enter /root.
[[ "${EUID}" -ne 0 ]] || base=/var/lib
work="$(mktemp -d "${base}/redgres-state-test.XXXXXX")"
chmod 755 "${work}"
trap 'rm -rf -- "${work}"' EXIT
failures=0

# Runs BODY in a fresh `set -e` shell with the installer libraries loaded, so a
# failed step anywhere in the body fails the test.
# REDGRES_TEST_ONLY=TEXT runs the cases with TEXT in their name.
t() {
  local name="$1" body="$2" out rc=0
  [[ "${name}" == *"${REDGRES_TEST_ONLY:-}"* ]] || return 0
  mkdir -p "${work}/case"
  out="$(REPO="${repo}" W="${work}/case" bash -c '
    set -euo pipefail
    script_dir="${REPO}/deploy"
    for lib in common ui progress pins state questions redis_acl platform platform_rhel mutate limits swap app_install finish backup_units helper_units port_units release; do
      [[ ! -f "${REPO}/deploy/lib/${lib}.sh" ]] || source "${REPO}/deploy/lib/${lib}.sh"
    done
    export REDGRES_INSTALL_STATE_DIR="${W}/state" REDGRES_ETC_DIR="${W}/etc" REDGRES_VAR_DIR="${W}/var" REDGRES_PG_ROOT="${W}/pg"
    export REDGRES_ENV_FILE="${W}/etc/redgres.env" REDGRES_SECRETS_DIR="${W}/var/secrets"
    export REDGRES_INSTALL_LOG="${W}/install.log" REDGRES_RUN_DIR="${W}/run"
    # The SSH connection and the name of whoever runs this count for no case. "-" is no address, and
    # with nothing at all the installer looks at the programs above.
    unset SUDO_USER; export SSH_CONNECTION=-
    # Some cases run the real installation, which would give a small machine a real swap file.
    export REDGRES_SWAP_FILE="${W}/redgres.swap" REDGRES_SYSTEMD_UNIT_DIR="${W}/units" REDGRES_MEMINFO="${W}/meminfo"
    echo "MemTotal: 8000000 kB" >"${W}/meminfo"
    mkdir -p "${W}/etc" "${W}/var/redis/data" "${W}/pg" "${W}/run"
    REDGRES_OS_FAMILY=debian mode=fresh-postgres postgres_version=18 redis_mode=fresh redis_version=8.2 pgbouncer_mode=fresh
    expect_postgres_major= expect_redis_series= terminal_choice=no system_update=no non_interactive=1 assume_yes=0
    fails() { local rc=0; ( set -e; "$@" ) >"${W}/fails.out" 2>&1 || rc=$?; [[ "${rc}" -ne 0 ]]; }
    # Not "COMMAND | grep -q": grep leaves at the first match, and what comes after it ends COMMAND.
    prints() { local want="$1" text; shift; text="$("$@")"; grep -q -- "${want}" <<<"${text}"; }
    # Root cannot give a file to an account that this host does not have.
    accounts=1; { id redgres && id postgres; } >/dev/null 2>&1 || accounts=0
    if [[ "${EUID}" -eq 0 && "${accounts}" -eq 0 ]]; then
      eval "as_installed_$(declare -f redgres_write_file)"
      redgres_write_file() { as_installed_redgres_write_file "$1" "$2" root; }
    fi
    belongs() { [[ "${EUID}" -ne 0 || "${accounts}" -eq 0 || "$(stat -c %U:%G "$2")" == "$1" ]]; }
    trap "echo \"failed: \${BASH_COMMAND}\"" ERR
    said() { grep -Fq -- "$1" "${W}/fails.out" || { cat "${W}/fails.out"; return 1; }; }
    '"${body}" 2>&1)" || rc=$?
  if [[ "${rc}" -eq 0 ]]; then
    printf 'ok - %s\n' "${name}"
  else
    printf 'not ok - %s (rc=%s)\n%s\n' "${name}" "${rc}" "$(printf '%s\n' "${out}" | tail -n 6 | sed 's/^/   /')"
    failures=$((failures + 1))
  fi
  rm -rf -- "${work}/case"
}

t 'no case reaches the swap file, the units or the memory of this machine' '
  for path in "$(redgres_swap_file)" "$(redgres_systemd_unit_dir)" "${REDGRES_MEMINFO}"; do [[ "${path}" == "${W}/"* ]]; done
  redgres_memory_share; ((REDGRES_MEMORY_KB >= REDGRES_SWAP_BELOW_KB)); redgres_make_swap; [[ ! -e "$(redgres_swap_file)" ]]'

# --- failures must reach the caller ---
t 'no two functions of the installer have the same name' '
  # The later one would replace the other without a word.
  twice="$(cat "${REPO}"/deploy/install.sh "${REPO}"/deploy/lib/*.sh | sed -nE "s/^([a-z_][a-z0-9_]*)\(\) .*/\1/p" | sort | uniq -d)"
  [[ -z "${twice}" ]] || { echo "${twice}"; exit 1; }'
t 'redgres_run_quiet returns the exit status of the failed command' '
  rc=0; redgres_run_quiet demo bash -c "exit 7" >/dev/null 2>&1 || rc=$?
  [[ "${rc}" -eq 7 ]]'
t 'redgres_apt_get fails when apt-get fails' '
  printf "#!/bin/sh\necho E: broken; exit 100\n" >"${W}/apt"; chmod +x "${W}/apt"
  rc=0; REDGRES_APT_GET="${W}/apt" redgres_apt_get update >/dev/null 2>&1 || rc=$?
  [[ "${rc}" -ne 0 ]]'
t 'redgres_apt_get waits for another apt run instead of failing' '
  printf "#!/bin/sh\nif [ ! -e %s/second ]; then : >%s/second; echo \"E: Could not get lock /var/lib/dpkg/lock-frontend\"; exit 100; fi\n: >%s/third\n" "${W}" "${W}" "${W}" >"${W}/apt"
  chmod +x "${W}/apt"
  REDGRES_APT_LOCK_SLEEP=0 REDGRES_APT_GET="${W}/apt" redgres_apt_get update
  [[ -e "${W}/third" ]]'
t 'a package that arrives damaged is loaded again, twice at most' '
  printf "#!/bin/sh\necho run >>%s/runs\n[ \"\$(wc -l <%s/runs)\" -gt \"\$BAD\" ] && exit 0\necho \"E: Failed to fetch http://x/y.deb  Hash Sum mismatch\"; echo \"E: Unable to fetch some archives\"; exit 100\n" "${W}" "${W}" >"${W}/apt"
  chmod +x "${W}/apt"; export REDGRES_APT_FETCH_SLEEP=0 REDGRES_APT_GET="${W}/apt" BAD=2
  redgres_apt_get install -y x >"${W}/out"; [[ "$(wc -l <"${W}/runs")" == 3 ]]; grep -q "trying it again (2 of 2)" "${W}/out"
  rm "${W}/runs"; BAD=9; fails redgres_apt_get install -y x; [[ "$(wc -l <"${W}/runs")" == 3 ]]; said "Hash Sum mismatch"
  # Any other failure is not tried again.
  printf "#!/bin/sh\necho run >>%s/runs\necho \"E: Unable to locate package x\"; exit 100\n" "${W}" >"${W}/apt"; rm "${W}/runs"
  fails redgres_apt_get install -y x; [[ "$(wc -l <"${W}/runs")" == 1 ]]'
t 'apt never stops at a conffile prompt' '
  printf "#!/bin/sh\nprintf \"%%s\\\\n\" \"\$@\" >%s/args\n" "${W}" >"${W}/apt"; chmod +x "${W}/apt"
  REDGRES_APT_GET="${W}/apt" redgres_apt_get install -y x
  grep -qx -- "Dpkg::Options::=--force-confold" "${W}/args"'
t 'command output drops password lines in any letter case' '
  out="$(redgres_cmd_log_safe "$(printf "LINE 4: ALTER ROLE x PASSWORD canary\nRequirePass canary\nkeep this")")"
  [[ "${out}" == "keep this" ]]'
t 'a failed expert-tools compose is reported to an update, not fatal to it' '
  redgres_prepare_expert_tools_files() { :; }
  redgres_docker() { return 1; }; redgres_free_mb() { printf 9000; }
  REDGRES_COMPOSE_RETRY_SLEEP=0
  redgres_ensure_expert_tools >/dev/null 2>&1 || survived=1
  [[ "${survived}" -eq 1 ]]'
t 'an update loads no expert tools that do not fit, and says so at its end' '
  redgres_docker() { return 1; }; redgres_free_mb() { printf 2099; }; redgres_prepare_expert_tools_files() { : >"${W}/written"; }
  redgres_update_expert_tools "${W}/opt/releases/1.4.0" >"${W}/out" 2>&1; [[ ! -e "${W}/written" ]]
  source <(sed -n "/^redgres_upgrade_notes() {/,/^}/p" "${REPO}/upgrade.sh"); redgres_upgrade_notes "${W}/out" >"${W}/notes"
  [[ "$(<"${W}/notes")" == "pgAdmin and Redis Insight were not updated, because the new ones do not fit on the disk: /var/lib has 2099 MB free, and 2100 MB are needed. What runs now stays. Make room, then run this on the server:"$'"'\n'"'"  ${REDGRES_REPAIR_COMMAND}" ]] || { cat "${W}/notes"; exit 1; }
  redgres_free_mb() { printf 2100; }; redgres_expert_tools_compose_up() { :; }
  redgres_update_expert_tools "${W}/opt/releases/1.4.0" >"${W}/out"; [[ -e "${W}/written" && ! -s "${W}/out" ]]'
t 'only what is not there is loaded before an update, and what does not come leaves both as they are' '
  pgadmin="$(redgres_pgadmin_image_pin)"; insight="$(redgres_redisinsight_image_pin)"
  redgres_docker() { echo "$*" >>"${W}/calls"; case "$1 $2" in "image inspect") [[ "$3" == "${HAS:-}" ]] ;; pull*) return "${PULL:-0}" ;; esac; }
  redgres_free_mb() { printf 9000; }; redgres_image_folder() { printf /docker; }; /usr/bin/sync() { echo "pull is on the disk: $*" >>"${W}/calls"; }
  redgres_fetch_expert_tools >"${W}/out"; [[ "$(grep "^pull" "${W}/calls")" == "$(printf "pull --quiet %s\npull is on the disk: -f /docker\n" "${pgadmin}" "${insight}")" ]]
  [[ "$(grep -c "before the console is stopped" "${W}/out")" -eq 2 ]]; ! grep sha256 "${W}/out" || exit 1
  rm "${W}/calls"; HAS="${pgadmin}"; redgres_fetch_expert_tools >"${W}/out"; [[ "$(grep "^pull --" "${W}/calls")" == "pull --quiet ${insight}" ]]
  rm "${W}/calls"; PULL=1 REDGRES_COMPOSE_RETRY_SLEEP=0; HAS=""; fails redgres_fetch_expert_tools; [[ "$(grep -c "^pull" "${W}/calls")" -eq 3 ]]
  source <(sed -n "/^redgres_upgrade_notes() {/,/^}/p" "${REPO}/upgrade.sh"); redgres_upgrade_notes "${W}/fails.out" >"${W}/notes"
  [[ "$(<"${W}/notes")" == "pgAdmin and Redis Insight were not updated, because ${pgadmin%%@*} could not be downloaded. What runs now stays. To try it again later, run this on the server:"$'"'\n'"'"  ${REDGRES_REPAIR_COMMAND}" ]] || { cat "${W}/notes"; exit 1; }
  rm "${W}/calls"; HAS=""; redgres_free_mb() { printf 2099; }; redgres_fetch_expert_tools >"${W}/out"; ! grep "^pull" "${W}/calls" || exit 1; [[ ! -s "${W}/out" ]]'

# --- Redis Insight, which asks nobody for a password ---
insight='
  file="${W}/etc/expert-tools-compose.yml"; door="${W}/var/redisinsight-door"; mkdir -p "${door}"
  redgres_docker() { echo "$*" >>"${W}/calls"; case "$*" in inspect*) echo "${at:-}" ;; port*) echo "${published:-}" ;; esac; }
  redgres_give_tree_no_follow() { echo "give $*" >>"${W}/calls"; }
  redgres_prepare_owned_dir_no_follow() { echo "folder $*" >>"${W}/calls"; }
  # What listens at the socket of Redis Insight, and at its port on an address.
  tool() { python3 -c "
import socket, sys, threading
def serve(s):
    while True:
        c, _ = s.accept()
        c.recv(999)
        c.sendall(b\"HTTP/1.1 200 OK\\r\\n\\r\\n\")
        c.close()
s = socket.socket(socket.AF_UNIX); s.bind(sys.argv[1]); s.listen(); threading.Thread(target=serve, args=(s,), daemon=True).start()
if len(sys.argv) > 2:
    t = socket.create_server((sys.argv[2], 5540)); threading.Thread(target=serve, args=(t,), daemon=True).start()
print(\"up\", flush=True); sys.stdin.read()" "${door}/http.sock" "$@"; }
'
t 'Redis Insight has no port, and the console the only way in' "${insight}"'
  redgres_write_expert_tools_compose; redgres_redisinsight_closed; ! grep -E "ports:|5542" "${file}" || exit 1
  # Another script means another container: Compose looks at the settings and not into the file.
  label="$(grep redisinsight.door "${file}")"; [[ "${label}" =~ \"[0-9a-f]{16}\" ]]
  redgres_redisinsight_door() { echo other; }; redgres_write_expert_tools_compose; [[ "$(grep redisinsight.door "${file}")" != "${label}" ]]
  grep -qx "folder /var/lib/redgres redisinsight 5540 1000 700" "${W}/calls"; grep -qx "give /var/lib/redgres/redisinsight 5540 1000" "${W}/calls"
  # What 1.6.2 had, also the account: with a log of 5540 its own installer could not start it again.
  : >"${W}/calls"; redgres_write_expert_tools_compose open; ! redgres_redisinsight_closed || exit 1; ! grep -E "RI_APP|NODE_OPT|door|user:|init:" "${file}" || exit 1
  grep -Fxq "      - \"127.0.0.1:5542:5540\"" "${file}"
  grep -qx "folder /var/lib/redgres redisinsight 1000 1000 700" "${W}/calls"; grep -qx "give /var/lib/redgres/redisinsight 1000 1000" "${W}/calls"'
t 'its script and the folder of its socket are made before it starts' '
  redgres_prepare_owned_dir_no_follow() { echo "$*" >>"${W}/made"; }
  getent() { :; }; /usr/bin/getent group redgres >/dev/null || { fails redgres_write_redisinsight_files; said "the group redgres is missing"; exit 0; }
  redgres_write_redisinsight_files; [[ "$(stat -c %a "${W}/etc/redisinsight/door.js")" == 644 ]]
  cmp <(redgres_redisinsight_door) "${W}/etc/redisinsight/door.js"
  [[ "$(<"${W}/made")" == "/var/lib/redgres redisinsight-door 5540 $(/usr/bin/getent group redgres | cut -d: -f3) 750" ]]'
t 'its script hands on every byte, also to a console that reads slowly' '
  # Redis Insight runs with Node, and most computers do not have it. The runners of GitHub do.
  command -v node >/dev/null || { [[ -z "${GITHUB_ACTIONS:-}" ]]; exit; }
  port="$(python3 -c "import socket; print(socket.create_server((\"127.0.0.1\", 0)).getsockname()[1])")"
  redgres_redisinsight_door | sed "s#/run/redgres/http.sock#${W}/http.sock#; s/5540/${port}/; s/process.pid === 1/true/" >"${W}/door.js"; echo "of the last start" >"${W}/http.sock"
  node --require="${W}/door.js" -e "setInterval(() => {}, 1000)" & trap "kill $!" EXIT
  python3 - "${W}/http.sock" "${port}" <<\PY
import os, socket, sys, threading, time
tool = socket.create_server(("127.0.0.1", int(sys.argv[2])))
def serve():
    while True:
        c, _ = tool.accept()
        c.sendall(b"x" * int(c.recv(99)))
        c.close()
threading.Thread(target=serve, daemon=True).start()
def ask(size):
    for _ in range(100):
        s = socket.socket(socket.AF_UNIX)
        try:
            s.connect(sys.argv[1])
            break
        except OSError:
            time.sleep(0.1)
    s.sendall(b"%d" % size)
    # Until then it has sent everything and closed. The end of some sizes waits in the script.
    time.sleep(0.3)
    got = 0
    while part := s.recv(65536):
        got += len(part)
    return got
sizes = [n * 30000 for n in range(1, 25)]
got = [ask(size) for size in sizes]
assert got == sizes, got
# The console is in no group of the container. The folder keeps everybody else out.
assert os.stat(sys.argv[1]).st_mode & 0o006 == 0o006, "the console cannot open it"
PY'
t 'its data goes to its account, and no link leads out of it' '
  top="${W}/var/redisinsight"; mkdir -p "${top}/logs/old" "${W}/outside"; echo x >"${top}/redisinsight.db"; echo x >"${top}/logs/old/a"; echo x >"${W}/outside/file"; echo x >"${W}/outside/named"
  chmod 640 "${top}/redisinsight.db"; chmod 4755 "${top}/logs/old/a"; chmod 700 "${top}" "${top}/logs"; chmod 600 "${W}/outside/"*; chmod 755 "${W}/outside"
  ln -s "${W}/outside" "${top}/folder"; ln -s "${W}/outside/file" "${top}/link"; ln "${W}/outside/named" "${top}/logs/second"; mkfifo "${top}/pipe"
  redgres_give_tree_no_follow "${top}" "$(id -u)" "$(id -g)"
  [[ "$(stat -c %a "${top}" "${top}/redisinsight.db" "${top}/logs" "${top}/logs/old" "${top}/logs/old/a" | xargs)" == "700 660 770 770 770" ]]
  [[ "$(stat -c %a "${W}/outside" "${W}/outside/file" "${W}/outside/named" | xargs)" == "755 600 600" ]]
  # Folders in folders without end do not stop it, and what lies beside them is still done.
  python3 -c "import os, sys
os.chdir(sys.argv[1])
for _ in range(1500): os.mkdir(\"d\"); os.chdir(\"d\")" "${top}"
  for limit in 40 4096; do
    : >"${top}/z-last"; chmod 600 "${top}/z-last"; (ulimit -n "${limit}"; redgres_give_tree_no_follow "${top}" "$(id -u)" "$(id -g)"); [[ "$(stat -c %a "${top}/z-last")" == 660 ]]
  done
  mv "${top}" "${top}.real"; ln -s "${top}.real" "${top}"; fails redgres_give_tree_no_follow "${top}" "$(id -u)" "$(id -g)"'
t 'one that starts open is stopped, and the owner is told' "${insight}"'
  redgres_write_expert_tools_compose; : >"${W}/calls"; export REDGRES_REDISINSIGHT_WAIT=1
  # Nobody there yet. The console says it when that stays so.
  redgres_check_redisinsight >"${W}/out"; grep -q "does not answer yet" "${W}/out"; ! grep "^stop\|^give" "${W}/calls" || exit 1
  coproc tool; read -r up <&"${COPROC[0]}"; [[ "${up}" == up ]]
  at=127.0.0.1; redgres_check_redisinsight >"${W}/out"; [[ ! -s "${W}/out" ]]; ! grep "^stop" "${W}/calls" || exit 1; grep -qx "give /var/lib/redgres/redisinsight 5540 1000" "${W}/calls"
  published="5540/tcp -> 127.0.0.1:5542"; redgres_check_redisinsight >"${W}/out"; grep -qx "stop redgres-redisinsight" "${W}/calls"
  source <(sed -n "/^redgres_upgrade_notes() {/,/^}/p" "${REPO}/upgrade.sh"); redgres_upgrade_notes "${W}/out" >"${W}/notes"; [[ "$(<"${W}/notes")" == "Redis Insight was stopped, because every program of this server could reach it"*"${REDGRES_REPAIR_COMMAND}" ]]
  eval "exec ${COPROC[1]}>&-"; wait || true; rm "${door}/http.sock"; published=""
  # Its port at the address of the container, with its socket or without.
  coproc tool 127.0.0.1; read -r up <&"${COPROC[0]}"; : >"${W}/calls"; redgres_check_redisinsight >"${W}/out"; grep -qx "stop redgres-redisinsight" "${W}/calls"
  rm "${door}/http.sock"; : >"${W}/calls"; redgres_check_redisinsight >"${W}/out"; grep -qx "stop redgres-redisinsight" "${W}/calls"
  # One that an update could not change yet.
  redgres_write_expert_tools_compose open; : >"${W}/calls"; redgres_check_redisinsight; [[ ! -s "${W}/calls" ]]; eval "exec ${COPROC[1]}>&-"'
t 'on the way back to an older version it gets its port again, and the owner is told' "${insight}"'
  echo "old program" >"${W}/old"; echo "new program REDGRES_TOOL_GATE_REDISINSIGHT_SOCKET" >"${W}/new"
  redgres_write_expert_tools_compose; cp "${file}" "${W}/closed"; : >"${W}/calls"
  redgres_redisinsight_for_older "${W}/new"; cmp "${file}" "${W}/closed"; [[ ! -s "${W}/calls" ]]
  redgres_redisinsight_for_older "${W}/old" >"${W}/out"; grep -q "127.0.0.1:5542:5540" "${file}"; grep -q "^compose .* up -d --quiet-pull redisinsight$" "${W}/calls"
  grep -q "Every program of this server can open it there" "${W}/out"; : >"${W}/calls"
  redgres_redisinsight_for_older "${W}/old" >"${W}/out"; [[ ! -s "${W}/out" && ! -s "${W}/calls" ]]
  # Both ways back do it, and neither ends for it.
  for f in redgres_rollback_apply redgres_restore_previous_release; do [[ "$(declare -f "${f}")" == *redgres_redisinsight_fits_release* ]] || { echo "${f}"; exit 1; }; done
  redgres_redisinsight_for_older() { redgres_die "limit ${REDGRES_DOCKER_LIMIT}"; }; REDGRES_OPT_ROOT=/opt/redgres redgres_redisinsight_fits_release "${W}/old" >"${W}/out" 2>&1; grep -q "was not changed for this version" "${W}/out"; grep -qx "limit 60" "${W}/out"'
t 'an update that leaves it open says so' "${insight}"'
  redgres_images_fit() { REDGRES_ROOM="no room"; return 1; }; open="So every program of this server can still open Redis Insight"
  redgres_ensure_expert_tools >"${W}/out"; ! grep "${open}" "${W}/out" || exit 1
  redgres_write_expert_tools_compose open; redgres_ensure_expert_tools >"${W}/out"; grep -q "${open}" "${W}/out"
  redgres_write_expert_tools_compose; redgres_ensure_expert_tools >"${W}/out"; ! grep "${open}" "${W}/out" || exit 1
  redgres_images_fit() { :; }; redgres_fetch_image() { return 1; }; redgres_write_expert_tools_compose open; fails redgres_fetch_expert_tools; said "${open}"'

# --- journal and resume ---
t 'a first run records its selections and is not a resume' '
  redgres_journal_begin; [[ "${REDGRES_INSTALL_RESUME}" -eq 0 ]]
  redgres_journal_start
  redgres_journal_begin; [[ "${REDGRES_INSTALL_RESUME}" -eq 1 ]]
  [[ "$(stat -c %a "${W}/state/journal")" == 600 && "$(stat -c %a "${W}/state")" == 700 ]]'
t 'resuming with another selection stops and names the recorded one' '
  redgres_journal_begin; redgres_journal_start
  postgres_version=17
  fails redgres_journal_begin; said "postgres_version=18"'
t 'a completed install is not restarted' '
  redgres_journal_begin; redgres_journal_start; redgres_journal_set state complete
  fails redgres_journal_begin; said "already installed"
  # It was killed before it could show the link for the account.
  said "/opt/redgres/current/redgres setup-link"'
t 'the choices are written in one go, so a run that is stopped leaves all of them or none' '
  redgres_journal_begin; writes=0
  eval "as_written_$(declare -f redgres_state_set)"
  redgres_state_set() { writes=$((writes + 1)); as_written_redgres_state_set "$@"; }
  redgres_journal_start; [[ "${writes}" -eq 1 && "$(redgres_journal_get release)" == "${REDGRES_RELEASE:-}" ]]
  redgres_journal_set state again stage packages
  [[ "$(redgres_journal_get state)" == again && "$(redgres_journal_get stage)" == packages && "$(grep -c "^state=" "${W}/state/journal")" -eq 1 && "$(redgres_journal_get postgres_version)" == 18 ]]
  cp "${W}/state/journal" "${W}/before"; fails redgres_journal_set state other stage "two words"; cmp "${W}/before" "${W}/state/journal"'
t 'a journal others can write is refused' '
  redgres_journal_begin; redgres_journal_start; chmod 666 "${W}/state/journal"
  fails redgres_journal_begin; said "not trusted"'
t 'a foreign cluster of any version is refused before anything changes' '
  redgres_pg_lsclusters() { echo "16 main 5433 online postgres /x /y"; }
  redgres_journal_begin
  fails redgres_refuse_foreign_postgres; said "16/main"'
t 'an unregistered data directory counts as a foreign cluster' '
  redgres_pg_lsclusters() { :; }
  mkdir -p "${W}/pg/var/lib/postgresql/16/old"; : >"${W}/pg/var/lib/postgresql/16/old/PG_VERSION"
  redgres_journal_begin
  fails redgres_refuse_foreign_postgres; said "16/old"'
t 'the data folder of every version to choose is refused before the question' '
  redgres_pg_lsclusters() { :; }; redgres_journal_begin; postgres_version=; redgres_refuse_foreign_postgres
  for version in 19 18 17; do
    mkdir -p "${W}/pg/var/lib/postgresql/${version}/main"
    fails redgres_refuse_foreign_postgres; said "postgresql/${version}/main already exists"
    rm -r "${W}/pg/var/lib/postgresql/${version}"
  done'
t 'an existing 18/main without journal evidence is refused, even on resume' '
  redgres_pg_lsclusters() { echo "18 main 5432 online postgres /x /y"; }
  redgres_journal_begin; redgres_journal_start; redgres_journal_begin
  fails redgres_refuse_foreign_postgres; said "18/main"
  fails redgres_ensure_postgres_cluster; said "already exists"'
t 'a new cluster has UTF-8, whatever the language of the installer is' '
  redgres_run_quiet() { shift; printf "%s\n" "$*" >>"${W}/log"; }
  redgres_as_postgres() { :; }
  redgres_rhel_startcluster() { :; }
  for family in debian rhel; do REDGRES_OS_FAMILY="${family}" redgres_pg_createcluster; done
  [[ "$(grep -c -- "--encoding=UTF8 --locale=C.UTF-8" "${W}/log")" == 2 ]]'
t 'the cluster this install created is reused, never created again' '
  : >"${W}/clusters"
  redgres_pg_lsclusters() { cat "${W}/clusters"; }
  redgres_pg_createcluster() { [[ "$(redgres_journal_get cluster_state)" == creating ]]; echo "18 main 5432 down postgres /x /y" >"${W}/clusters"; echo create >>"${W}/log"; return 1; }
  redgres_pg_startcluster() { echo start >>"${W}/log"; }
  redgres_journal_begin; redgres_journal_start
  fails redgres_ensure_postgres_cluster
  redgres_journal_begin; redgres_refuse_foreign_postgres
  redgres_ensure_postgres_cluster
  [[ "$(tr "\n" " " <"${W}/log")" == "create start " ]]
  [[ "$(redgres_journal_get cluster_state)" == created && "$(redgres_manifest_get postgres_cluster)" == 18/main ]]'
t 'a cluster whose making was cut off is made again, and one that ran is not' '
  redgres_as_postgres() { "$@"; }; redgres_pg_startcluster() { echo start >>"${W}/log"; return 1; }
  redgres_journal_begin; redgres_journal_start
  for REDGRES_OS_FAMILY in debian rhel; do
    dir="$(redgres_postgres_datadir 18)" conf="${W}/pg/etc/postgresql/18/main"
    # What initdb and pg_createcluster leave when they are killed. The list has it on AlmaLinux only.
    mkdir -p "${dir}/base" "${conf}"; echo 18 >"${dir}/PG_VERSION"; : >"${conf}/pg_hba.conf"
    redgres_pg_lsclusters() { [[ "${REDGRES_OS_FAMILY}" != rhel || ! -e "${dir}/PG_VERSION" ]] || echo "18 main 5432 down"; }
    redgres_pg_createcluster() { [[ ! -e "${dir}/PG_VERSION" && ! -e "${dir}/base" ]]; echo create >>"${W}/log"; : >"${dir}.made"; }
    : >"${W}/log"; redgres_journal_set cluster_state creating
    redgres_ensure_postgres_cluster
    [[ "$(<"${W}/log")" == create && "$(redgres_journal_get cluster_state)" == created ]]
    [[ "${REDGRES_OS_FAMILY}" != debian || ! -e "${conf}" ]]
    # A PostgreSQL has run here: nothing is removed, whatever the record says.
    mkdir -p "${dir}/base"; echo 18 >"${dir}/PG_VERSION"; : >"${dir}/postmaster.opts"
    : >"${W}/log"; redgres_journal_set cluster_state creating
    fails redgres_ensure_postgres_cluster; [[ -e "${dir}/PG_VERSION" && -d "${dir}/base" && "$(<"${W}/log")" != *create* ]]
    # Nor without the record that this installer began it.
    rm "${dir}/postmaster.opts"; redgres_journal_set cluster_state created
    fails redgres_ensure_postgres_cluster; [[ -e "${dir}/PG_VERSION" ]]
  done'
t 'resume accepts the ports its own finished steps hold' '
  redgres_port_free() { echo "$1" >>"${W}/ports"; }
  redgres_journal_begin; redgres_journal_start
  redgres_live_preflight_ports; [[ "$(tr "\n" " " <"${W}/ports")" == "5432 6380 6432 " ]]
  redgres_journal_stage packages; redgres_journal_stage redis; redgres_journal_set cluster_state created
  redgres_journal_begin; : >"${W}/ports"
  redgres_live_preflight_ports; [[ ! -s "${W}/ports" ]]'
t 'a pgbouncer that was here first is not overwritten' '
  redgres_package_installed() { [[ "$1" == pgbouncer ]]; }
  redgres_journal_begin
  fails redgres_refuse_foreign_pgbouncer; said "already installed"
  redgres_journal_start; redgres_journal_stage packages; redgres_journal_begin
  redgres_refuse_foreign_pgbouncer'
t 'PostgreSQL packages that were here first are recorded as such, once' '
  redgres_package_installed() { return 0; }; redgres_record_postgres_packages
  redgres_package_installed() { return 1; }; redgres_record_postgres_packages
  [[ "$(redgres_manifest_get postgres_packages)" == preexisting ]]'
t 'a failed live install keeps its place and prints the exact resume command' '
  release_tarball=/root/rel/redgres_1.2.3_linux_amd64.tar.gz
  REDGRES_BOOTSTRAP_ALLOW_FROM=198.51.100.20
  redgres_require_root() { :; }; redgres_assert_fresh_vault_env_path() { :; }; redgres_require_amd64() { :; }
  redgres_read_os() { REDGRES_OS_ID=ubuntu REDGRES_OS_VERSION_ID=24.04 REDGRES_OS_CODENAME=noble; }
  redgres_update_verify_checksum() { :; }
  redgres_pg_lsclusters() { :; }; redgres_package_installed() { return 1; }; redgres_port_free() { :; }
  redgres_maybe_set_hostname() { :; }; redgres_refuse_small_server() { :; }; redgres_package_candidate() { echo 1.26.2-1; }
  redgres_apt_get() { [[ "$1" == update ]]; }; redgres_package_finish_interrupted() { :; }; redgres_sudo() { printf "sudo "; }
  redgres_package_install() { :; }; redgres_install_base_packages() { :; }; redgres_enable_postgres_repository() { return 1; }
  fails redgres_live_install
  said "the repository of the PostgreSQL project could not be set up"
  said "sudo ${script_dir}/install.sh --yes --release-tarball ${release_tarball}"
  [[ "$(redgres_journal_get state)/$(redgres_journal_get stage)" == incomplete/packages ]]
  # That command has no answers, because the journal has them.
  [[ "$(redgres_journal_get bootstrap_from)/$(redgres_journal_get release)" == 198.51.100.20/1.2.3 ]]
  REDGRES_BOOTSTRAP_ALLOW_FROM="" mode="" redis_mode="" postgres_version="" redis_version="" pgbouncer_mode="" terminal_choice="" system_update="" non_interactive=0 assume_yes=1
  redgres_assume_fresh; redgres_journal_begin; redgres_recommended_answers
  [[ "${postgres_version} ${redis_version} ${pgbouncer_mode} ${terminal_choice} ${system_update} ${REDGRES_BOOTSTRAP_ALLOW_FROM} ${REDGRES_RELEASE}" == "18 8.2 fresh no no 198.51.100.20 1.2.3" ]]'
t 'lists of packages that cannot be loaded stop it before the first change' '
  redgres_require_root() { :; }; redgres_assert_fresh_vault_env_path() { :; }; redgres_require_amd64() { :; }
  redgres_read_os() { REDGRES_OS_ID=ubuntu REDGRES_OS_VERSION_ID=24.04 REDGRES_OS_CODENAME=noble; }
  redgres_pg_lsclusters() { :; }; redgres_package_installed() { return 1; }; redgres_port_free() { :; }; redgres_refuse_small_server() { :; }
  redgres_name_release() { :; }; redgres_apt_get() { return 1; }
  fails redgres_live_install; said "apt-get update failed, so nothing can be installed"
  [[ ! -e "${W}/state" ]]; ! grep -q "continue where it stopped" "${W}/fails.out"'
t 'a server that is too small is refused with the numbers' '
  eval "$(declare -f redgres_refuse_small_server | sed "s#/proc/meminfo#${W}/meminfo#")"
  eval "$(declare -f redgres_free_mb | sed "s#/usr/bin/df#fake_df#")"
  fake_df() { printf "%s\n" "Filesystem 1048576-blocks Used Available Capacity Mounted" "/dev/vda1 25000 1000 ${FREE} 5% /"; }
  redgres_docker() { return 1; }
  echo "MemTotal: 2000000 kB" >"${W}/meminfo"
  FREE=4000; redgres_refuse_small_server
  FREE=3999; fails redgres_refuse_small_server; said "/usr has 3999 MB free, and Redgres needs 4 GB"; said "Nothing was changed"
  FREE=20000; echo "MemTotal: 480000 kB" >"${W}/meminfo"; fails redgres_refuse_small_server; said "468 MB of memory"'
t 'a disk that Docker has for itself needs room for the images' '
  redgres_docker() { [[ "$1" == info ]] && echo "/srv/docker [[driver-type overlay2]]"; }
  redgres_free_mb() { if [[ "$1" == /srv/docker ]]; then printf "${FREE}"; else printf 4000; fi; }
  FREE=2340; redgres_refuse_small_server
  FREE=2339; fails redgres_refuse_small_server
  said "The disk is too full for the images of Docker: /srv/docker has 2339 MB free, and 2340 MB are needed. Nothing was changed"'
t 'who passes the first look has room for every image, after 1600 MB of packages and updates' '
  redgres_docker() { return 1; }; redgres_free_mb() { printf "$((REDGRES_MIN_DISK_MB - 1600))"; }
  for series in 8.12 8.8 8.2; do
    redgres_images_fit "$(redgres_redis_image_pin "${series}")" "$(redgres_redisinsight_image_pin)" "$(redgres_pgadmin_image_pin)"
  done'
t 'a refused host is not journaled and gets no resume command' '
  redgres_require_root() { :; }; redgres_assert_fresh_vault_env_path() { :; }; redgres_require_amd64() { :; }; redgres_read_os() { :; }
  redgres_name_release() { :; }; redgres_pg_lsclusters() { echo "17 main 5432 online"; }
  fails redgres_live_install; said "17/main"
  [[ ! -e "${W}/state" ]]
  ! grep -q "install.sh --yes" "${W}/fails.out"'

# --- Redis users in a file ---
fixture_redis='
  redgres_apply_redis_conf_perms() { :; }
  redgres_redis_own_file() { chmod 600 "$1"; }
  echo "MemTotal: 8000000 kB" >"${W}/meminfo"; REDGRES_MEMINFO="${W}/meminfo"
  REDGRES_REDIS_UID="$(id -u)" REDGRES_REDIS_GID="$(id -g)"
'
t 'a fresh Redis starts from an ACL file holding only the hashed default user' "${fixture_redis}"'
  redgres_write_redis_conf 8.12
  pass="$(cat "${W}/etc/redis.pass")"; [[ "${#pass}" -eq 32 ]]
  hash="$(printf %s "${pass}" | sha256sum | cut -d" " -f1)"
  [[ "$(cat "${W}/var/redis/data/users.acl")" == "user default on #${hash} ~* &* +@all" ]]
  [[ "$(stat -c %a "${W}/var/redis/data/users.acl")" == 600 ]]
  grep -qx "aclfile /data/users.acl" "${W}/etc/redis.conf"
  grep -qx "maxmemory 1953mb" "${W}/etc/redis.conf"; grep -qx "maxmemory-policy noeviction" "${W}/etc/redis.conf"
  # A plain number: with "16mb" Redis does not start.
  grep -qx "aof-load-corrupt-tail-max-size 16777216" "${W}/etc/redis.conf"
  if grep -Fq -e requirepass -e "${pass}" "${W}/etc/redis.conf"; then exit 1; fi'
t 'the line for a damaged end of the data is only there when this Redis knows it' "${fixture_redis}"'
  redgres_write_file() { cat >"$1.next"; chmod "$2" "$1.next"; mv "$1.next" "$1"; echo "$3" >"${W}/owner"; }
  conf="${W}/etc/redis.conf"
  redgres_write_redis_conf 8.2; ! grep -Eq "corrupt-tail|power cut" "${conf}" || exit 1; cp "${conf}" "${W}/8.2"
  # The installer runs again, with a newer series and back.
  redgres_write_redis_conf 8.12 >"${W}/out"; [[ "$(grep -c corrupt-tail "${conf}")" -eq 1 && "$(<"${W}/owner")" == 999:999 && "$(stat -c %a "${conf}")" == 600 ]]
  [[ "$(head -n -2 "${conf}")" == "$(<"${W}/8.2")" ]]; cp "${conf}" "${W}/8.12"
  redgres_write_redis_conf 8.12; cmp "${conf}" "${W}/8.12"
  redgres_write_redis_conf 8.2; cmp "${conf}" "${W}/8.2"
  # What the owner wrote stays where Redis knows it.
  echo "AOF-load-corrupt-tail-max-size 0" >>"${conf}"; cp "${conf}" "${W}/own"
  redgres_write_redis_conf 8.8; cmp "${conf}" "${W}/own"; redgres_write_redis_conf 8.2; cmp "${conf}" "${W}/8.2"'
t 'an update adds the line for a damaged end of the data once, for the Redis that runs' "${fixture_redis}"'
  redgres_write_file() { [[ ! -e "${W}/refuses" ]] || return 1; cat >"$1.next"; chmod "$2" "$1.next"; mv "$1.next" "$1"; }
  redgres_docker() { echo "$*" >>"${W}/calls"; [[ "$*" != *State.Status* ]] || { echo "${state:-running}"; return; }; [[ -s "${W}/runs" ]] || return 1; cat "${W}/runs"; }
  conf="${W}/etc/redis.conf" file="${W}/etc/redis-compose.yml"
  # A server without the Redis of Redgres.
  redgres_update_redis_conf; [[ ! -e "${conf}" && ! -e "${W}/calls" ]]
  redgres_write_redis_conf 8.2; cp "${conf}" "${W}/before"
  sets() { printf "services:\n  redis:\n    image: %s\n" "$1" >"${file}"; echo "$2" >"${W}/runs"; cp "${W}/before" "${conf}"; redgres_update_redis_conf >"${W}/out"; }
  has() { [[ "$(grep -c "^aof-load-corrupt-tail-max-size 16777216$" "${conf}")" -eq 1 ]]; }
  sets redis:8.12.2@sha256:aa redis:8.12.2@sha256:aa; has; grep -q "from its next start" "${W}/out"
  redgres_update_redis_conf >"${W}/out"; has; [[ ! -s "${W}/out" ]]; ! grep -Ev "^inspect " "${W}/calls" || exit 1
  sets redis:8.8.6@sha256:aa redis:8.8.2@sha256:bb; has
  : >"${W}/runs"; cp "${W}/before" "${conf}"; redgres_update_redis_conf >/dev/null; has
  # 8.2 does not start with it, and of two series nobody knows which one starts next.
  sets redis:8.2.13@sha256:aa redis:8.2.13@sha256:aa; cmp "${conf}" "${W}/before"
  sets redis:8.12.2@sha256:aa redis:8.2.13@sha256:aa; cmp "${conf}" "${W}/before"
  sets example/own:1 example/own:1; cmp "${conf}" "${W}/before"
  # One that a power cut has stopped for good starts at once, and no other.
  ! grep restart "${W}/calls" || exit 1; state=restarting; sets redis:8.12.2@sha256:aa redis:8.12.2@sha256:aa; has; [[ "$(grep -c "^restart redgres-redis$" "${W}/calls")" -eq 1 ]]
  : >"${W}/refuses"; sets redis:8.12.2@sha256:aa redis:8.12.2@sha256:aa && exit 1; cmp "${conf}" "${W}/before"'
t 'the way back to a version that does not repair the file of Redis takes the line out' "${fixture_redis}"'
  redgres_write_file() { cat >"$1.next"; chmod "$2" "$1.next"; mv "$1.next" "$1"; }; redgres_redis_write_anew() { :; }
  redgres_docker() { [[ -n "${says}" ]] && echo "${says}"; }
  conf="${W}/etc/redis.conf"; redgres_write_redis_conf 8.2; cp "${conf}" "${W}/without"; redgres_redis_fit_conf 8.12; cp "${conf}" "${W}/with"
  echo "old program" >"${W}/old"; echo "new program BGREWRITEAOF" >"${W}/new"; says=running
  redgres_redis_for_older "${W}/new"; cmp "${conf}" "${W}/with"
  redgres_redis_for_older "${W}/old" >"${W}/out"; cmp "${conf}" "${W}/without"; grep -q "without aof-load-corrupt-tail-max-size" "${W}/out"
  redgres_redis_for_older "${W}/old" >"${W}/out"; cmp "${conf}" "${W}/without"; [[ ! -s "${W}/out" ]]
  # It is still on its way up, and needs the line for that. One of the owner is his.
  cp "${W}/with" "${conf}"; says=restarting; redgres_redis_for_older "${W}/old"; cmp "${conf}" "${W}/with"
  # Docker does not say how it is.
  says=""; fails redgres_redis_for_older "${W}/old"; cmp "${conf}" "${W}/with"; says=running
  { cat "${W}/without"; echo "aof-load-corrupt-tail-max-size 0"; } >"${conf}"; cp "${conf}" "${W}/own"; redgres_redis_for_older "${W}/old"; cmp "${conf}" "${W}/own"
  # Both ways back do it, and neither ends for it.
  for f in redgres_rollback_apply redgres_restore_previous_release; do [[ "$(declare -f "${f}")" == *redgres_redis_fits_release* ]] || { echo "${f}"; exit 1; }; done
  redgres_redis_for_older() { redgres_die "limit ${REDGRES_DOCKER_LIMIT}"; }; REDGRES_OPT_ROOT=/opt/redgres redgres_redis_fits_release "${W}/old" >"${W}/out" 2>&1; grep -q "were not changed" "${W}/out"; grep -qx "limit 20" "${W}/out"'
t 'the way back has Redis write its file anew when it left out a damaged end' "${fixture_redis}"'
  redgres_write_file() { cat >"$1.next"; mv "$1.next" "$1"; }; echo "old program" >"${W}/old"; echo pw >"${W}/etc/redis.pass"
  redgres_docker() {
    case "$*" in
      *State.Status*) echo running ;; *State.StartedAt*) echo 2026-12-30T01:02:03.4Z ;; "logs --since 2026-12-30T01:02:03.4Z redgres-redis") printf "%s\n" "${wrote}" >&2 ;;
      *" df "*) printf "     Avail\n%s\n" "${room}" ;;
      "exec -i"*) while read -r line; do case "${line}" in AUTH*) echo OK ;; INFO) printf "%s\r\n" "${knows[@]}" ;; *) echo "${line}" >>"${W}/asked"; echo "${says}" ;; esac; done ;;
    esac
  }
  back() { printf "%s\n" "appendonly yes" "${REDGRES_REDIS_TAIL_NOTE}" "aof-load-corrupt-tail-max-size 16777216" >"${W}/etc/redis.conf"; : >"${W}/asked"; redgres_redis_for_older "${W}/old" >"${W}/out"; ! grep corrupt "${W}/etc/redis.conf" || exit 1; }
  asked() { [[ "$(<"${W}/asked")" == BGREWRITEAOF ]]; }; helps() { grep -Fq "redis-cli BGREWRITEAOF" "${W}/out"; }
  ready="* Ready to accept connections tcp"; damaged="# AOF loaded anyway because aof-load-corrupt-tail-max-size is enabled"; says="Background append only file rewriting started"
  knows=(loading:0 aof_last_rewrite_time_sec:-1 aof_last_bgrewrite_status:ok used_memory:1000 used_memory_human:1K) room=268436457
  wrote="${ready}"; back; [[ ! -s "${W}/asked" ]]; ! helps || exit 1
  wrote="${damaged}"$'"'\n'"'"${ready}"; back; asked; ! helps || exit 1; grep -q "writes its file anew now" "${W}/out"
  # A power cut damages this log as well.
  wrote=""; back; asked; wrote="${damaged}"
  # It did so already, or tried in vain.
  knows[1]=aof_last_rewrite_time_sec:2; back; [[ ! -s "${W}/asked" ]]; ! helps || exit 1; knows[2]=aof_last_bgrewrite_status:err; back; asked
  # Where it does not begin, the owner reads what to do. PostgreSQL stops on a full disk.
  room=268436456; back; [[ ! -s "${W}/asked" ]]; helps; room=268436457 says="LOADING Redis is loading the dataset in memory"; back; asked; helps; knows=(); back; [[ ! -s "${W}/asked" ]]; helps'
t 'PostgreSQL and Redis get a share of the memory of the server, once' '
  redgres_write_file() { cat >"$1"; }; postgres_version=18; export REDGRES_MEMINFO="${W}/meminfo" REDGRES_POSTGRES_CONF_ROOT="${W}/pg"
  redgres_ensure_postgres_confdir() { mkdir -p "$1"; }; f="${W}/pg/18/main/conf.d/redgres-memory.conf"
  shares() { echo "MemTotal: $1 kB" >"${W}/meminfo"; rm -f "${f}"; redgres_postgres_memory >/dev/null; echo "$(redgres_redis_memory_conf | tr "\n" " ")$(grep -v "^#" "${f}" | tr -d " " | tr "\n" " ")"; }
  is() { [[ "$1" == "$2" ]] || { printf "%s\n" "$1"; exit 1; }; }
  is "$(shares 980000)" "maxmemory 119mb maxmemory-policy noeviction shared_buffers=119MB effective_cache_size=478MB work_mem=1MB "
  is "$(shares 2000000)" "maxmemory 488mb maxmemory-policy noeviction shared_buffers=488MB effective_cache_size=976MB "
  is "$(shares 65800000)" "maxmemory 16064mb maxmemory-policy noeviction shared_buffers=16064MB effective_cache_size=32128MB "
  shares 8000000 >/dev/null; echo "shared_buffers = 3GB" >"${f}"; redgres_postgres_memory; is "$(cat "${f}")" "shared_buffers = 3GB"
  echo nothing >"${W}/meminfo"; rm "${f}"; redgres_postgres_memory; [[ ! -e "${f}" && -z "$(redgres_redis_memory_conf)" ]]'
t 'an interrupted Redis step continues with the same password and users' "${fixture_redis}"'
  redgres_write_redis_conf 8.12; pass="$(cat "${W}/etc/redis.pass")"
  rm "${W}/etc/redis.conf"; echo "user kept off" >>"${W}/var/redis/data/users.acl"
  redgres_write_redis_conf 8.12
  [[ "$(cat "${W}/etc/redis.pass")" == "${pass}" ]]; grep -qx "user kept off" "${W}/var/redis/data/users.acl"'
t 'the user file is never written through a symlink' "${fixture_redis}"'
  mkdir "${W}/elsewhere"; rm -r "${W}/var/redis/data"; ln -s "${W}/elsewhere" "${W}/var/redis/data"
  fails redgres_write_redis_conf 8.12; [[ -z "$(ls -A "${W}/elsewhere")" ]]'

# A small Redis: live users in ${W}/live, restart reloads from the ACL file when
# redis.conf names one and otherwise starts with only the default user.
fake_redis="${fixture_redis}"'
  command() { [[ "$*" != "-v systemctl" ]] || return 0; builtin command "$@"; }
  systemctl() { echo "systemctl $*" >>"${W}/log"; }
  redgres_wait_redis_container() { :; }; redgres_redis_health() { :; }
  D="user default on sanitize-payload #aa ~* &* +@all"
  A="user app on sanitize-payload #bb ~app:* resetchannels -@all +get (~x\"y:* resetchannels -@all +get)"
  printf "%s\n%s\n" "${A}" "${D}" >"${W}/live"
  echo pw >"${W}/etc/redis.pass"; echo "services:" >"${W}/etc/redis-compose.yml"
  printf "appendonly yes\nrequirepass \"pw\"\nmaxmemory 64mb\n" >"${W}/etc/redis.conf"
  cp "${W}/etc/redis.conf" "${W}/conf.old"; echo "redgres redgres_default shop-redis" >"${W}/in"
  redgres_docker() {
    local line
    case "$1 $*" in
      "inspect "*NetworkSettings*) cat "${W}/in" ;;
      "inspect "*) echo image ;;
      "network "*) ! grep -qw -- "$3" "${W}/in" && echo "$(cat "${W}/in") $3" >"${W}/in" ;;
      "rm "*) : ;;
      "run "*) echo run >>"${W}/log"; [[ ! -e "${W}/check-loses-users" ]] || : >"${W}/check-empty" ;;
      "compose "*)
        echo recreate >>"${W}/log"; echo "redgres redgres_default" >"${W}/in"
        if grep -q "^aclfile " "${W}/etc/redis.conf"; then
          cp "${W}/users.acl" "${W}/live"
          if [[ -e "${W}/restart-loses-users" ]]; then echo "${D}" >"${W}/live"; fi
        else
          echo "${D}" >"${W}/live"
        fi ;;
      *" sh -c "*) cat >"${W}/users.acl" ;;
      "exec "*)
        while IFS= read -r line; do
          case "${line}" in
            AUTH*) echo OK ;;
            "ACL LIST") if [[ "$*" == *aclcheck* && -e "${W}/check-empty" ]]; then echo "${D}"; else cat "${W}/live"; fi ;;
            "ACL SAVE") if grep -q "^aclfile " "${W}/etc/redis.conf"; then echo OK; else echo "ERR no file"; fi ;;
            "CONFIG GET aclfile") echo aclfile; sed -n "s/^aclfile //p" "${W}/etc/redis.conf" | grep . || echo ;;
            "ACL SETUSER \"app\" \"reset\""*) echo "${line}" >>"${W}/setuser"; echo "${A}" >>"${W}/live"; echo OK ;;
          esac
        done ;;
    esac
  }
'
t 'redis-acl-persist moves live users into the file and keeps every one' "${fake_redis}"'
  sorted="$(sort "${W}/live")"
  ( redgres_redis_acl_persist ) >"${W}/out"
  [[ "$(sort "${W}/live")" == "${sorted}" ]]; grep -qx "aclfile /data/users.acl" "${W}/etc/redis.conf"
  grep -qx "maxmemory 64mb" "${W}/etc/redis.conf"
  if grep -q requirepass "${W}/etc/redis.conf" || grep -q "#bb" "${W}/out"; then exit 1; fi
  [[ ! -e "${W}/etc/redis.conf.before-acl" ]]; [[ -z "$(find "${W}/state" -mindepth 1)" ]]
  grep -q "1 user(s) verified" "${W}/out"; [[ "$(cat "${W}/in")" == "redgres redgres_default shop-redis" ]]
  [[ "$(tr "\n" ";" <"${W}/log")" == *"stop redgres.service;run;recreate;systemctl start redgres.service;" ]]'
t 'redis-acl-persist is idempotent and does not restart Redis again' "${fake_redis}"'
  ( redgres_redis_acl_persist ) >/dev/null; : >"${W}/log"
  ( redgres_redis_acl_persist ) >"${W}/out"; grep -q "already kept" "${W}/out"; [[ ! -s "${W}/log" ]]'
t 'when users are lost in the switch, config and users are put back' "${fake_redis}"'
  sorted="$(sort "${W}/live")"; : >"${W}/restart-loses-users"
  fails redgres_redis_acl_persist; said "every Redis user are back"
  cmp "${W}/etc/redis.conf" "${W}/conf.old"; [[ "$(sort "${W}/live")" == "${sorted}" && "$(cat "${W}/in")" == "redgres redgres_default shop-redis" ]]
  grep -Fq "\"(~x\\\"y:*\"" "${W}/setuser"; grep -q "start redgres.service" "${W}/log"
  if grep -q "#bb" "${W}/fails.out"; then exit 1; fi'
t 'when the test copy loses users, the real Redis is not touched' "${fake_redis}"'
  : >"${W}/check-loses-users"
  fails redgres_redis_acl_persist; said "nothing was changed"
  cmp "${W}/etc/redis.conf" "${W}/conf.old"; grep -q "start redgres.service" "${W}/log"
  if grep -q recreate "${W}/log"; then exit 1; fi'
t 'an update prints how to keep Redis users only on a host that lacks it' "${fake_redis}"'
  [[ "$(redgres_redis_acl_notice /nope)" == *"${script_dir}/install.sh redis-acl-persist"* ]]
  ( redgres_redis_acl_persist ) >/dev/null
  [[ -z "$(redgres_redis_acl_notice /nope)" ]]'

# --- a Docker engine that was here first ---
# PKGS holds installed packages; the live install runs with everything else stubbed.
docker_host='
  : >"${W}/log"; PKGS=" "
  redgres_package_installed() { [[ "${PKGS}" == *" $1 "* ]]; }
  redgres_docker_binary_present() { [[ -e "${W}/binary" ]]; }
  redgres_docker_service_exists() { [[ -e "${W}/service" ]]; }
  redgres_docker() { case "$1" in info) [[ -e "${W}/running" ]] ;; compose) [[ -e "${W}/compose" ]] ;; version) echo 29.1.0 ;; esac; }
  for name in require_root assert_fresh_vault_env_path read_os require_amd64 refuse_foreign_postgres refuse_foreign_pgbouncer \
    live_preflight_ports remember_bootstrap_source live_install_traps maybe_set_hostname dpkg_finish_interrupted \
    disable_auto_cluster enable_pgdg newest_postgres_common name_release refuse_small_server package_refresh; do eval "redgres_${name}() { :; }"; done
  redgres_apt_candidate() { echo 1.26.2-1; }
  redgres_apt_get() { echo "apt $*" >>"${W}/log"; }
  redgres_apt_install() { echo "install $1" >>"${W}/log"; PKGS+="$1 "; }
  redgres_ensure_identity() { exit 0; }
  REDGRES_OS_ID=ubuntu REDGRES_OS_VERSION_ID=24.04 REDGRES_OS_CODENAME=noble
  engine() { touch "${W}/binary" "${W}/service" "${W}/running" "${W}/compose"; }
'
t 'a working docker-ce is used and no Docker package is installed' "${docker_host}"'
  PKGS=" docker-ce containerd.io "; engine
  ( redgres_live_install ) >"${W}/out"
  grep -qx "install postgresql-18" "${W}/log"
  if grep "docker" "${W}/log"; then exit 1; fi
  [[ "$(redgres_manifest_get docker_engine)" == preexisting ]]
  ( redgres_live_install ) >"${W}/out"
  if grep "docker" "${W}/log"; then exit 1; fi'
t 'a Docker engine Redgres cannot use is refused before the first change' "${docker_host}"'
  for case in "docker-ce:info" "containerd.io:compose" "podman-docker:service" ":info"; do
    engine; PKGS=" ${case%%:*} "
    case "${case#*:}" in info) rm "${W}/running" ;; compose) rm "${W}/compose" ;; service) rm "${W}/service" ;; esac
    fails redgres_live_install; said "Nothing was changed"
    [[ ! -s "${W}/log" && ! -e "${W}/state" ]]
  done'
t 'a host without Docker gets the Ubuntu packages, also after an interruption' "${docker_host}"'
  ( redgres_live_install ) >/dev/null
  grep -qx "install docker.io" "${W}/log"; grep -qx "install docker-compose-v2" "${W}/log"
  [[ "$(redgres_manifest_get docker_engine)" == installed ]]
  : >"${W}/log"; touch "${W}/binary"
  ( redgres_live_install ) >/dev/null
  grep -qx "install docker.io" "${W}/log"'
t 'docker.io that was here before Redgres is kept and recorded as such' "${docker_host}"'
  PKGS=" docker.io "; engine
  ( redgres_live_install ) >/dev/null
  [[ "$(redgres_manifest_get docker_engine)" == preexisting ]]
  if grep "docker-compose-v2" "${W}/log"; then exit 1; fi'
t 'a slow list of packages does not end the installation' "${docker_host}"'
  engine; redgres_postgres_packages() { echo postgresql-18; sleep 0.3; echo postgresql-client-18; }
  ( redgres_live_install ) >"${W}/out"; grep -qx "install postgresql-18" "${W}/log"'
t 'Debian 13 gets the client and the Compose plugin of its own' "${docker_host}"'
  REDGRES_OS_ID=debian REDGRES_OS_VERSION_ID=13 REDGRES_OS_CODENAME=trixie
  ( redgres_live_install ) >/dev/null
  [[ "$(grep -o "install docker.*" "${W}/log" | tr "\n" ";")" == "install docker.io;install docker-cli;install docker-compose;" ]]'
debian_12='
  REDGRES_OS_ID=debian REDGRES_OS_VERSION_ID=12 REDGRES_OS_CODENAME=bookworm REDGRES_OS_ARCH=amd64
  redgres_enable_docker_repository() { echo repository >>"${W}/log"; }
'
t 'Debian 12 gets the engine from Docker itself, also after an interruption' "${docker_host}${debian_12}"'
  want="repository;install docker-ce;install docker-ce-cli;install containerd.io;repository;install docker-compose-plugin;"
  ( redgres_live_install ) >/dev/null
  [[ "$(grep -E "repository|docker|containerd" "${W}/log" | tr "\n" ";")" == "${want}" ]]
  [[ "$(redgres_manifest_get docker_engine)" == installed ]]
  : >"${W}/log"; touch "${W}/binary"; PKGS=" docker-ce "
  ( redgres_live_install ) >/dev/null
  grep -qx "install containerd.io" "${W}/log"'
t 'Debian 12 keeps a docker.io that was here first and adds only the Compose plugin' "${docker_host}${debian_12}"'
  PKGS=" docker.io "; touch "${W}/binary" "${W}/service" "${W}/running"
  ( redgres_live_install ) >/dev/null
  [[ "$(redgres_manifest_get docker_engine)" == preexisting ]]
  [[ "$(grep -E "docker|containerd" "${W}/log" | tr "\n" ";")" == "install docker-compose-plugin;" ]]'
t 'the repository of Docker is added only where it is used and not there yet' '
  redgres_install_signing_key() { echo "key $*" >>"${W}/log"; return 1; }
  redgres_apt_candidate() { [[ -e "${W}/configured" ]]; }
  REDGRES_OS_ID=ubuntu REDGRES_OS_VERSION_ID=22.04; redgres_enable_docker_repository
  REDGRES_OS_ID=debian REDGRES_OS_VERSION_ID=13; redgres_enable_docker_repository
  REDGRES_OS_VERSION_ID=12; : >"${W}/configured"; redgres_enable_docker_repository
  [[ ! -e "${W}/log" ]]
  rm "${W}/configured"; fails redgres_enable_docker_repository
  grep -q "9DC858229FC7DD38854AE2D88D81803C0EBFCD88" "${W}/log"'
t 'the PGDG key is the file of the package, or on Ubuntu 22.04 the one inside its script' '
  mkdir "${W}/pgdg"; f="${W}/pgdg/apt.postgresql.org"
  fails redgres_pgdg_key "${W}/pgdg" "${W}/keys/p.asc"
  printf "%s\n" "apt-key add - <<EOF" "-----BEGIN PGP PUBLIC KEY BLOCK-----" "" "abc" >"${f}.sh"
  fails redgres_pgdg_key "${W}/pgdg" "${W}/keys/p.asc"
  [[ ! -e "${W}/keys/p.asc" ]]
  printf "%s\n" "-----END PGP PUBLIC KEY BLOCK-----" "EOF" "echo done" >>"${f}.sh"
  [[ "$(redgres_pgdg_key "${W}/pgdg" "${W}/keys/p.asc")" == "${W}/keys/p.asc" ]]
  [[ "$(tr "\n" "|" <"${W}/keys/p.asc")" == "-----BEGIN PGP PUBLIC KEY BLOCK-----||abc|-----END PGP PUBLIC KEY BLOCK-----|" ]]
  : >"${f}.asc"
  [[ "$(redgres_pgdg_key "${W}/pgdg" "${W}/keys/p.asc")" == "${f}.asc" ]]'
t 'the entry that an older uninstall left without its key is removed, any other stays' '
  f="${W}/pgdg.sources"; k="${W}/apt.postgresql.org.asc"; redgres_drop_dead_pgdg "${f}"
  echo "Signed-By: ${k}" >"${f}"; : >"${k}"; redgres_drop_dead_pgdg "${f}"; [[ -e "${f}" ]]
  rm "${k}"; redgres_drop_dead_pgdg "${f}"; [[ ! -e "${f}" ]]
  echo "Signed-By: ${W}/own.asc" >"${f}"; redgres_drop_dead_pgdg "${f}"; [[ -e "${f}" ]]'
t 'a repository that was there before is recorded, and stays as it is' '
  redgres_pgdg_key() { echo /shipped.asc; }; REDGRES_OS_CODENAME=noble REDGRES_OS_ARCH=amd64; f="${W}/pgdg.sources"
  redgres_record_repository postgres_repository "${f}"; [[ "$(redgres_manifest_get postgres_repository)" == installed ]]
  redgres_enable_pgdg "${f}"; redgres_record_repository postgres_repository "${f}"; [[ "$(redgres_manifest_get postgres_repository)" == installed ]]
  : >"${W}/own.asc"; rm "$(redgres_manifest_file)"
  printf "%s\n" "Types: deb" "URIs: https://apt.postgresql.org/pub/repos/apt" "Suites: noble-pgdg noble-pgdg-testing" "Components: main" "Signed-By: ${W}/own.asc" >"${f}"; cp "${f}" "${W}/before"
  redgres_record_repository postgres_repository "${f}"; [[ "$(redgres_manifest_get postgres_repository)" == preexisting ]]
  redgres_enable_pgdg "${f}"; cmp "${f}" "${W}/before"
  sed -i "s/noble/jammy/g" "${f}"; redgres_enable_pgdg "${f}"; grep -qx "Suites: noble-pgdg" "${f}"'
t 'postgresql-common is renewed when the lists are there, and before the first PostgreSQL' "${docker_host}"'
  redgres_disable_auto_cluster() { echo "no cluster" >>"${W}/log"; }; redgres_enable_pgdg() { echo repository >>"${W}/log"; }
  redgres_package_refresh() { echo lists >>"${W}/log"; }; redgres_newest_postgres_common() { echo newest >>"${W}/log"; return "${RC:-0}"; }
  ( redgres_live_install ) >/dev/null
  [[ "$(sed -n "/^install postgresql-common/,/^install postgresql-18/p" "${W}/log" | tr "\n" ";")" == "install postgresql-common;no cluster;repository;lists;newest;install postgresql-client-18;install postgresql-18;" ]]
  : >"${W}/log"; PKGS=" "; RC=1; fails redgres_live_install; said "apt-get failed"
  if grep "postgresql.*18" "${W}/log"; then exit 1; fi'
t 'a PgBouncer older than the tested ones is refused before the first package of the server' "${docker_host}"'
  redgres_apt_candidate() { [[ "$1" == pgbouncer ]] || { echo 1; return; }; [[ -n "${OLD}" ]] && echo "${OLD}"; }
  for OLD in 1.22.0-1build4 1.26.1-1.pgdg24.04+1 ""; do
    : >"${W}/log"; PKGS=" "; fails redgres_live_install
    if [[ -n "${OLD}" ]]; then said "have PgBouncer ${OLD}, and Redgres needs 1.26.2 or newer"; else said "have no PgBouncer"; fi
    if grep "18\|docker\|pgbouncer" "${W}/log"; then exit 1; fi
  done
  rm -r "${W}/state"; OLD=1.22.0-1build4 pgbouncer_mode=disabled; ( redgres_live_install ) >/dev/null
  grep -qx "install postgresql-18" "${W}/log"; if grep pgbouncer "${W}/log"; then exit 1; fi'
# Debian 13. HERE has the installed packages with their versions, HELD those that the owner holds back.
# OFFER is what the lists have, and FROM is where they are from.
postgres_common='
  : >"${W}/log"; HERE="${W}/here" HELD=" "; OFFER=297.pgdg13+1 FROM="https://apt.postgresql.org/pub/repos/apt trixie-pgdg/main amd64 Packages"
  old() { printf "%s\n" postgresql{,-client}-common" 278+deb13u1" "postgresql-common-dev 278+deb13u1" "libipc-run-perl 20231003.0-2" "libio-pty-perl 1:1.20-1+b3" >"${HERE}"; }
  old; mkdir "${W}/state"; echo end >"${W}/state/before"
  printf "%s\n" libio-pty-perl libipc-run-perl postgresql{,-client}-common postgresql-common-dev "asked postgresql-common" >"${W}/state/brought"
  /usr/bin/apt-cache() {
    echo "policy $2" >>"${W}/asked"; local ver; ver="$(sed -n "s/^$2 //p" "${HERE}")"
    printf "%s:\n  Installed: %s\n  Candidate: %s\n  Version table:\n" "$2" "${ver}" "${OFFER}"
    [[ "${ver}" == "${OFFER}" ]] || printf "     %s 500\n        500 %s\n" "${OFFER}" "${FROM}"
    printf " *** %s 100\n" "${ver}"; [[ "${ver}" != "${OFFER}" || -z "${FROM}" ]] || printf "        500 %s\n" "${FROM}"
    printf "        100 /var/lib/dpkg/status\n     278+deb13u1 500\n        500 http://deb.debian.org/debian trixie/main amd64 Packages\n"
  }
  /usr/bin/dpkg-query() {
    local ver want=install; ver="$(sed -n "s/^${!#} //p" "${HERE}")"; [[ -n "${ver}" ]] || return 1
    [[ "${HELD}" != *" ${!#} "* ]] || want=hold
    if [[ "$3" == *Status* ]]; then printf "%s ok installed" "${want}"; else printf "%s" "${ver}"; fi
  }
  /usr/bin/dpkg() { [[ "$1 $3" == "--compare-versions gt" && "$2" != "$4" && "$(printf "%s\n" "$2" "$4" | sort -V | tail -n1)" == "$2" ]]; }
  # As apt does it: the one for the client has to have the same version and comes along, and what is held back does not change.
  redgres_apt_get() {
    local pkg="${!#}" name; echo "$*" >>"${W}/log"; [[ -z "${APT_CONFIG:-}" ]] || echo recorded >>"${W}/log"
    [[ -z "${BROKEN:-}" ]] || return 1
    if [[ "$1" == purge ]]; then for name in "${@:3}"; do sed -i "/^${name} /d" "${HERE}"; done; return; fi
    for name in "${pkg%%=*}" postgresql-client-common; do
      [[ "${HELD}" != *" ${name} "* ]] || return 1
      sed -i "s/^${name} .*/${name} ${pkg#*=}/" "${HERE}"
      [[ "${pkg}" == postgresql-common=* ]] || break
    done
  }
  # What apt would remove: 278 needs the other three, and NEEDED is what something else needs or somebody asked for.
  cat >"${W}/apt" <<EOF
#!/bin/sh
[ "\$*" = "-s autoremove" ] || exit 9
echo "Remv gone-too [1.0]"
grep -qx "postgresql-common 278+deb13u1" "${HERE}" || grep -E "^(postgresql-common-dev|lib)" "${HERE}" | grep -vwE "\${NEEDED:-none}" | sed "s/\(.*\) \(.*\)/Remv \1 [\2]/"
EOF
  chmod +x "${W}/apt"; export REDGRES_APT_GET="${W}/apt"
  renew="install -y --no-install-recommends -o APT::Get::Upgrade-By-Source-Package=false postgresql-common=297.pgdg13+1"
  drop="purge -y postgresql-common-dev libipc-run-perl libio-pty-perl"
  ran() { printf "%s\n" "$@" | cmp - "${W}/log" || { cat "${W}/log"; return 1; }; }
'
t 'nothing of the postgresql-common of the system is left to wait as an update' "${postgres_common}"'
  # An uninstall needs the names of what comes along.
  redgres_newest_postgres_common >"${W}/out"; ran "${renew}" recorded "${drop}"
  printf "postgresql%s-common 297.pgdg13+1\n" "" -client | cmp - "${HERE}"; grep -q "removed postgresql-common-dev libipc-run-perl libio-pty-perl" "${W}/out"
  # Again, as after an interruption.
  : >"${W}/log"; redgres_newest_postgres_common >"${W}/out"; [[ ! -s "${W}/log" ]]; grep -q "already-correct postgresql-common=${OFFER}" "${W}/out"
  # Cut off between the two.
  old; sed -i "s/^\(postgresql.*common\) .*/\1 ${OFFER}/" "${HERE}"; redgres_newest_postgres_common >/dev/null; ran "${drop}"
  : >"${W}/log"; old; BROKEN=1; fails redgres_newest_postgres_common'
t 'the postgresql-common-dev of the owner stays as it is' "${postgres_common}"'
  # It was here before, as with postgresql-server-dev-all.
  cp "${W}/state/brought" "${W}/all"; sed -i "/-dev$/d; /^lib/d" "${W}/state/brought"
  redgres_newest_postgres_common >/dev/null; ran "${renew}" recorded; grep -qx "postgresql-common-dev 278+deb13u1" "${HERE}"
  # Without a record nobody knows.
  : >"${W}/log"; old; rm "${W}/state/brought" "${W}/state/before"; redgres_newest_postgres_common >/dev/null; ran "${renew}"
  # Somebody needs it since then, or only a part of what came with it.
  cp "${W}/all" "${W}/state/brought"
  : >"${W}/log"; old; NEEDED="postgresql-common-dev|libipc-run-perl|libio-pty-perl" redgres_newest_postgres_common >/dev/null; ran "${renew}"
  : >"${W}/log"; old; NEEDED="libipc-run-perl|libio-pty-perl" redgres_newest_postgres_common >/dev/null; ran "${renew}" "purge -y postgresql-common-dev"'
t 'what the owner holds back stays, and the installation goes on' "${postgres_common}"'
  # Each with the others beside it: apt can renew none of them alone.
  for HELD in " postgresql-common " " postgresql-client-common " " postgresql-common postgresql-client-common "; do
    redgres_newest_postgres_common >"${W}/out"; [[ ! -s "${W}/log" ]]; grep -q "postgresql-common is held back" "${W}/out"
  done
  # A second run finds the lists there already.
  redgres_package_install postgresql-common >"${W}/out"; [[ ! -s "${W}/log" ]]; grep -q "already-correct postgresql-common=278+deb13u1" "${W}/out"
  HELD=" postgresql-common-dev "; NEEDED=postgresql-common-dev redgres_newest_postgres_common >/dev/null; grep -qx "${renew}" "${W}/log"; grep -qx "postgresql-common-dev 278+deb13u1" "${HERE}"'
t 'only an older postgresql-common is renewed, and any other package that is there stays' "${postgres_common}"'
  printf "postgresql%s-common 278ubuntu1\n" "" -client >"${HERE}"; redgres_package_install postgresql-common >"${W}/out"; [[ ! -s "${W}/log" ]]; grep -q "already-correct postgresql-common=278ubuntu1" "${W}/out"
  redgres_newest_postgres_common >/dev/null; ran "${renew}" recorded
  : >"${W}/log"; printf "postgresql%s-common 298.pgdg13+1\n" "" -client >"${HERE}"; redgres_newest_postgres_common >/dev/null; [[ ! -s "${W}/log" ]]'
t 'without the lists of the PostgreSQL project no PostgreSQL of the system comes in its place' "${postgres_common}"'
  FROM="http://deb.debian.org/debian trixie/main amd64 Packages" OFFER=278+deb13u1
  fails redgres_newest_postgres_common; said "Does this server reach apt.postgresql.org?"
  # The one that is installed is no list.
  OFFER=297.pgdg13+1 FROM=; sed -i "s/278+deb13u1/${OFFER}/" "${HERE}"; fails redgres_newest_postgres_common; said "Does this server reach apt.postgresql.org?"; [[ ! -s "${W}/log" ]]
  # A mirror of the owner has them as well.
  old; FROM="https://mirror.example/postgresql/repos/apt trixie-pgdg/main amd64 Packages"; redgres_newest_postgres_common >/dev/null; ran "${renew}" recorded "${drop}"
  : >"${W}/log"; redgres_newest_postgres_common >/dev/null; [[ ! -s "${W}/log" ]]'
t 'AlmaLinux has no postgresql-common, and nobody asks for it' "${postgres_common}"'
  REDGRES_OS_FAMILY=rhel; redgres_newest_postgres_common; [[ ! -s "${W}/log" && ! -e "${W}/asked" ]]'
t 'a signing key is saved only when it is exactly the expected one' '
  eval "$(declare -f redgres_install_signing_key | sed "s#/usr/bin/curl#fake_curl#")"
  redgres_apt_install() { :; }; fake_curl() { : >"${W}/downloaded"; }
  redgres_key_fingerprints() { printf "%s" "${SERVED}"; }
  SERVED=$(printf "AAAA\nBBBB"); fails redgres_install_signing_key https://x.test/gpg AAAA "${W}/keys/k.asc"; said "not the expected one"
  SERVED=CCCC; fails redgres_install_signing_key https://x.test/gpg AAAA "${W}/keys/k.asc"
  [[ -z "$(ls -A "${W}/keys")" ]]
  # What a run leaves that is killed during the download is gone after the next one.
  fake_curl() { : >"${@: -2:1}"; exit 9; }; ! (redgres_install_signing_key https://x.test/gpg AAAA "${W}/keys/k.asc")
  [[ "$(ls -A "${W}/keys")" == k.asc.new ]]
  fake_curl() { : >"${W}/downloaded"; : >"${@: -2:1}"; }
  SERVED=AAAA; redgres_install_signing_key https://x.test/gpg AAAA "${W}/keys/k.asc"
  [[ "$(ls -A "${W}/keys")" == k.asc && "$(stat -c %a "${W}/keys/k.asc")" == 644 ]]
  rm "${W}/downloaded"; redgres_install_signing_key https://x.test/gpg AAAA "${W}/keys/k.asc"; [[ ! -e "${W}/downloaded" ]]'
t 'printed commands leave sudo out where there is none' '
  redgres_sudo() { :; }
  [[ "$(redgres_live_resume_command)" == "${script_dir}/install.sh --yes" ]]
  redgres_sudo() { printf "sudo "; }; release_tarball="/root/my release"
  [[ "$(redgres_live_resume_command)" == "sudo ${script_dir}/install.sh --yes --release-tarball /root/my\\ release" ]]
  REDGRES_INSTALL_AGAIN="$(printf "curl x | sudo bash\033[2J")"; [[ "$(redgres_continue_command)" == "curl x | sudo bash[2J" ]]'
t 'the version records tolerate missing Docker packages' "${docker_host}"'
  PKGS=" docker-ce "; engine; redgres_docker_preflight
  eval "$(declare -f redgres_package_version | sed "s#/usr/bin/dpkg-query#fake_query#")"
  fake_query() { [[ "${!#}" != docker* ]] || return 1; echo 1.0; }
  pgbouncer_mode=disabled; out="$(redgres_record_resolved_packages)"
  [[ "${out}" == *"postgresql-18=1.0"* && "${out}" == *"docker.io=not installed"* ]]
  redgres_pkg_version() { echo not-installed; }; redgres_installed_app_version() { echo x; }; redgres_ufw_on_off() { echo off; }
  [[ "$(redgres_finish_facts http://203.0.113.9:8989)" == *"29.1.0  (already on this host"* ]]'
t 'the install records whether cloudflared was here first' "${docker_host}"'
  ( redgres_live_install ) >/dev/null
  [[ "$(redgres_manifest_get cloudflared_package)" == installed ]]
  PKGS=" cloudflared "; ( redgres_live_install ) >/dev/null
  [[ "$(redgres_manifest_get cloudflared_package)" == installed ]]
  rm -r "${W}/state"; ( redgres_live_install ) >/dev/null
  [[ "$(redgres_manifest_get cloudflared_package)" == preexisting ]]'

# --- AlmaLinux ---
# INSTALLED holds the packages; dnf and rpm are functions that keep it.
alma='
  REDGRES_OS_FAMILY=rhel REDGRES_OS_ID=almalinux REDGRES_OS_VERSION_ID=9.9 REDGRES_OS_CODENAME=el9
  export REDGRES_YUM_DIR="${W}/yum" REDGRES_RPM_KEY_DIR="${W}/keys"; mkdir "${W}/yum"
  INSTALLED=" "; : >"${W}/log"
  redgres_package_installed() { [[ "${INSTALLED}" == *" $1 "* ]]; }
  redgres_rpm_version() { redgres_package_installed "$1" && printf 1.0; }
  redgres_dnf() { echo "dnf $*" >>"${W}/log"; [[ "$1" != install ]] || INSTALLED+="$2 "; }
'
t 'a Docker engine that labels its containers for SELinux is refused before the first change' "${docker_host}${alma}"'
  redgres_package_installed() { [[ "$1" == docker-ce ]]; }
  redgres_docker_service_exists() { :; }
  redgres_docker() { [[ "$*" != *SecurityOptions* ]] || echo "${OPTIONS}"; }
  OPTIONS="[name=seccomp,profile=builtin name=selinux name=cgroupns]"; fails redgres_docker_preflight; said "SELinux labels"
  OPTIONS="[name=seccomp,profile=builtin name=cgroupns]"; redgres_docker_preflight
  [[ "${REDGRES_DOCKER_ENGINE}" == preexisting ]]'
t 'AlmaLinux gets the packages of the PostgreSQL project and of Docker' "${docker_host}${alma}"'
  redgres_package_installed() { [[ "${PKGS}" == *" $1 "* ]]; }
  redgres_dnf_install() { echo "install $1" >>"${W}/log"; PKGS+="$1 "; }
  redgres_dnf_candidate() { case "$1" in python3) ;; pgbouncer) echo 1.26.2-42PGDG.rhel9 ;; *) return 1 ;; esac; }
  redgres_rhel_base_packages() { :; }; redgres_rhel_enable_pgdg() { echo pgdg >>"${W}/log"; }; redgres_rhel_enable_docker() { echo docker >>"${W}/log"; }
  ( redgres_live_install ) >"${W}/out"
  [[ "$(grep -v "^dnf" "${W}/log" | tr "\n" ";")" == "install python3;pgdg;install postgresql18;install postgresql18-contrib;install postgresql18-server;docker;install iptables-nft;install docker-ce;install docker-ce-cli;install containerd.io;docker;install docker-compose-plugin;install pgbouncer;" ]]
  [[ "$(redgres_manifest_get postgres_packages)" == installed && "$(redgres_manifest_get docker_engine)" == installed ]]
  if grep apt "${W}/log"; then exit 1; fi
  [[ "$(redgres_postgres_packages 19 | tr "\n" " ")" == "postgresql19-server postgresql19-contrib postgresql19 " ]]'
t 'an update brings the extensions of PostgreSQL to AlmaLinux, in the version of the server' "${alma}"'
  printf "postgres_cluster=18/main\npgbouncer=1\n" >"${W}/etc/tls-targets"
  mkdir "${W}/state"; echo "package bash" >"${W}/state/before"; INSTALLED=" postgresql18-server "
  redgres_rpm_version() { printf 18.6-1PGDG.rhel9; }
  redgres_record_names() { printf "%s\n" bash ${INSTALLED} | LC_ALL=C sort -u; }
  redgres_dnf() { echo "dnf $*" >>"${W}/log"; [[ ! -e "${W}/offline" ]] || return 1; INSTALLED+="$2 postgresql18-contrib "; }
  : >"${W}/offline"; fails redgres_ensure_postgres_extensions; said "dnf install postgresql18-contrib-18.6-1PGDG.rhel9"
  rm "${W}/offline"; : >"${W}/log"; redgres_ensure_postgres_extensions >/dev/null
  [[ "$(cat "${W}/log")" == "dnf install postgresql18-contrib-18.6-1PGDG.rhel9" ]]
  # For the uninstaller.
  grep -qx "postgresql18-contrib" "${W}/state/brought"; grep -qx "asked postgresql18-contrib" "${W}/state/brought"
  redgres_ensure_postgres_extensions; [[ "$(wc -l <"${W}/log")" -eq 1 ]]
  # Not where PostgreSQL is not ours, and not on Debian, where the server has them.
  INSTALLED=" postgresql18-server "; rm "${W}/etc/tls-targets"; redgres_ensure_postgres_extensions
  echo "postgres_cluster=18/main" >"${W}/etc/tls-targets"; REDGRES_OS_FAMILY=debian; redgres_ensure_postgres_extensions
  [[ "$(wc -l <"${W}/log")" -eq 1 ]]'
t 'the console may see all sessions, in the PostgreSQL of the installer and nowhere else' '
  redgres_activity_exec() { echo "major $1" >>"${W}/log"; redgres_activity_sql >>"${W}/log"; [[ ! -e "${W}/refuses" ]] || { echo "ERROR: canary"; return 3; }; }
  redgres_ensure_activity_rights; [[ ! -e "${W}/log" ]]
  mkdir -p "${W}/etc"; printf "postgres_cluster=18/main\npgbouncer=1\n" >"${W}/etc/tls-targets"
  prints "" redgres_ensure_activity_rights
  [[ "$(head -n1 "${W}/log")" == "major 18" && "$(grep -c "^major" "${W}/log")" -eq 1 ]]
  # Reading, and no more: nothing that ends a session, writes or makes a superuser.
  [[ "$(grep -o "GRANT pg_[a-z_]* TO [a-z_]*" "${W}/log")" == "GRANT pg_read_all_stats TO redgres_admin" ]]
  if grep -Ei "signal|superuser|pg_write|pg_monitor|ADMIN OPTION|shared_preload" "${W}/log"; then exit 1; fi
  : >"${W}/refuses"; fails redgres_ensure_activity_rights; said "run the same command with --repair"'
t 'a repository of AlmaLinux is written only with the right key, and packages are checked' "${alma}"'
  redgres_install_signing_key() { echo "key $2 $3" >>"${W}/log"; [[ ! -e "${W}/wrong-key" ]]; }
  redgres_rhel_enable_pgdg; redgres_rhel_enable_docker
  grep -qx "key D4BF08AE67A0B4C7A1DBCCD240BCA2B408B40D20 ${W}/keys/redgres-pgdg.asc" "${W}/log"
  grep -qx "key 060A61C51B558A7F742B77AAC52FEB6B621E9F35 ${W}/keys/redgres-docker.asc" "${W}/log"
  grep -qx "dnf -q module disable postgresql" "${W}/log"
  for file in redgres-postgresql docker-ce; do
    [[ "$(grep -c "^\[" "${W}/yum/${file}.repo")" == "$(grep -c "^gpgcheck=1$" "${W}/yum/${file}.repo")" ]]
    if grep "^baseurl=" "${W}/yum/${file}.repo" | grep -v "=https://"; then exit 1; fi
  done
  grep -Fq "yum/18/redhat/rhel-\$releasever-\$basearch" "${W}/yum/redgres-postgresql.repo"
  rm "${W}/yum/redgres-postgresql.repo"; postgres_version=19 redgres_rhel_enable_pgdg
  grep -Fq "yum/19/redhat/rhel-\$releasever-\$basearch" "${W}/yum/redgres-postgresql.repo"
  rm -r "${W}/yum"; mkdir "${W}/yum"; : >"${W}/log"; : >"${W}/wrong-key"; REDGRES_OS_VERSION_ID=10.3
  fails redgres_rhel_enable_pgdg; fails redgres_rhel_enable_docker
  [[ -z "$(ls -A "${W}/yum")" ]]
  rm "${W}/wrong-key"; redgres_rhel_enable_pgdg
  if grep module "${W}/log"; then exit 1; fi'
t 'Docker gets iptables, its kernel modules, and a firewalld that knows it' "${alma}"'
  uname() { echo 6.12.0-1.el10.x86_64; }
  rpm() { printf "%s\n" "200 6.12.0-9.el10.x86_64" "100 6.12.0-1.el10.x86_64"; }
  modinfo() { [[ -e "${W}/has-modules" ]]; }
  UNSAVED=
  firewall-cmd() {
    echo "$*" >>"${W}/firewall"
    case "$*" in
      --state) [[ ! -e "${W}/stopped" ]] ;;
      "--direct --passthrough ipv4 -S") [[ -e "${W}/knows" ]] ;;
      --reload) : >"${W}/knows" ;;
      --list-all-zones) [[ ! -e "${W}/mute" ]] && printf "%s\n" "public (default, active)" "  interfaces: eth0" "  ports: ${UNSAVED}" ;;
      "--permanent --list-all-zones") printf "%s\n" "public (default)" "  interfaces: " "  ports: " ;;
    esac
  }
  # A kernel from elsewhere
  redgres_rhel_enable_iptables; [[ "${INSTALLED}" == " iptables-nft " ]]
  [[ "$(grep -c -- --reload "${W}/firewall")" == 1 ]]
  redgres_rhel_enable_iptables; [[ "$(grep -c -- --reload "${W}/firewall")" == 1 ]]
  # Both kernels of AlmaLinux: the one that runs and the newest
  INSTALLED=" kernel-modules-core-6.12.0-1.el10.x86_64 kernel-modules-core-6.12.0-9.el10.x86_64 "; : >"${W}/has-modules"
  redgres_rhel_enable_iptables; [[ "${INSTALLED}" != *extra* ]]
  rm "${W}/has-modules"; redgres_rhel_enable_iptables
  [[ "${INSTALLED}" == *" kernel-modules-extra-6.12.0-1.el10.x86_64 "* && "${INSTALLED}" == *" kernel-modules-extra-6.12.0-9.el10.x86_64 "* ]]
  # Rules that are not saved
  rm "${W}/knows"; : >"${W}/firewall"; UNSAVED=2222/tcp; fails redgres_rhel_enable_iptables; said "not saved"
  if grep -e --reload "${W}/firewall"; then exit 1; fi
  UNSAVED=; : >"${W}/mute"; fails redgres_rhel_enable_iptables; said "not saved"
  : >"${W}/stopped"; redgres_rhel_enable_iptables
  rm "${W}/stopped"; redgres_dnf() { return 1; }; INSTALLED=" iptables-nft kernel-modules-core-6.12.0-1.el10.x86_64 "
  fails redgres_rhel_enable_iptables; said "Update the server"'
t 'dnf removes nothing on its own, and its failure reaches the installer' '
  REDGRES_OS_FAMILY=rhel
  printf "#!/bin/sh\numask >%s/umask\nprintf \"%%s\\\\n\" \"\$@\" >%s/args\n[ ! -e %s/broken ] || { echo Error: broken; exit 1; }\n" "${W}" "${W}" "${W}" >"${W}/dnf"; chmod +x "${W}/dnf"
  export REDGRES_DNF="${W}/dnf"; umask 077
  redgres_package_refresh; grep -qx makecache "${W}/args"; grep -qx -- "--setopt=clean_requirements_on_remove=False" "${W}/args"
  [[ "$(cat "${W}/umask")" == 0022 && "$(umask)" == 0077 ]]
  : >"${W}/broken"; fails redgres_package_refresh; said "Error: broken"
  redgres_package_installed() { return 1; }; fails redgres_package_install x; fails redgres_package_install "x y"; said "invalid package name"'
t 'the empty data folder of the package is no cluster, a used one is' "${alma}"'
  systemctl() { return 3; }
  redgres_journal_begin
  mkdir -p "${W}/pg/var/lib/pgsql/18/data"; redgres_refuse_foreign_postgres
  : >"${W}/pg/var/lib/pgsql/18/data/x"; fails redgres_refuse_foreign_postgres; said "already exists"
  echo 18 >"${W}/pg/var/lib/pgsql/18/data/PG_VERSION"; fails redgres_refuse_foreign_postgres; said "18/main"
  rm -r "${W}/pg/var/lib/pgsql/18"; mkdir "${W}/pg/var/lib/pgsql/data"; echo 16 >"${W}/pg/var/lib/pgsql/data/PG_VERSION"
  fails redgres_refuse_foreign_postgres; said "16/data"'
t 'a cluster whose data a unit or a drop-in put elsewhere is one, too' "${alma}"'
  redgres_journal_begin
  mkdir -p "${W}/pg/usr/lib/systemd/system" "${W}/pg/etc/systemd/system/postgresql-18.service.d"
  printf "Environment=PGDATA=/var/lib/pgsql/%s\n" 18/data/ data >"${W}/pg/usr/lib/systemd/system/postgresql-18.service"
  echo "# PGDATA=/srv/old" >"${W}/pg/etc/systemd/system/postgresql-18.service.d/data.conf"; redgres_refuse_foreign_postgres
  echo "Environment=\"PGDATA=/data/pg18/\"" >>"${W}/pg/etc/systemd/system/postgresql-18.service.d/data.conf"
  fails redgres_refuse_foreign_postgres; said "cluster /data/pg18,"'
t 'a cluster of AlmaLinux gets the layout of Debian, once' "${alma}"'
  data="${W}/pg/var/lib/pgsql/18/data" dir="${W}/pg/etc/postgresql/18/main"; mkdir -p "${data}" "${W}/pg/etc/logrotate.d"
  echo "max_connections = 100" >"${data}/postgresql.conf"; echo "local all all peer" >"${data}/pg_hba.conf"; echo "# none" >"${data}/pg_ident.conf"
  eval "$(declare -f redgres_rhel_lay_out_cluster | sed -E "s#-o (postgres|root) -g postgres##")"
  redgres_run_as() { shift; "$@"; }
  redgres_rhel_lay_out_cluster 18
  grep -qx "max_connections = 100" "${data}/postgresql.conf"; grep -qx "local all all peer" "${dir}/pg_hba.conf"; [[ -d "${dir}/conf.d" ]]
  [[ "$(tail -n 4 "${data}/postgresql.conf" | tr "\n" ";")" == "include '"'/etc/postgresql/18/main/postgresql.conf'"';hba_file = '"'/etc/postgresql/18/main/pg_hba.conf'"';ident_file = '"'/etc/postgresql/18/main/pg_ident.conf'"';include_dir '"'/etc/postgresql/18/main/conf.d'"';" ]]
  grep -qx "log_filename = '"'postgresql-18-main.log'"'" "${dir}/postgresql.conf"; grep -qx "log_rotation_age = 0" "${dir}/postgresql.conf"
  echo "# of the owner" >>"${dir}/pg_hba.conf"; echo "# of the owner" >>"${dir}/postgresql.conf"; cp "${data}/postgresql.conf" "${W}/before"
  redgres_rhel_lay_out_cluster 18
  cmp "${data}/postgresql.conf" "${W}/before"; grep -qx "# of the owner" "${dir}/pg_hba.conf"; grep -qx "# of the owner" "${dir}/postgresql.conf"'
t 'PgBouncer of AlmaLinux runs as its own account, and the manifest says so' "${alma}"'
  redgres_write_tls_targets 18 fresh; grep -qx "pgbouncer_user=pgbouncer" "${W}/etc/tls-targets"; grep -qx "postgres_cluster=18/main" "${W}/etc/tls-targets"
  redgres_pgbouncer_ini | grep -qx "client_tls_key_file = /etc/pki/tls/private/ssl-cert-snakeoil.key"
  redgres_pgbouncer_ini | grep -qx "unix_socket_dir = /var/run/pgbouncer"
  REDGRES_OS_FAMILY=debian; redgres_write_tls_targets 18 fresh; grep -qx "pgbouncer_user=postgres" "${W}/etc/tls-targets"
  redgres_pgbouncer_ini | grep -qx "client_tls_key_file = /etc/ssl/private/ssl-cert-snakeoil.key"
  # Otherwise nobody gets a connection for 15 seconds after PostgreSQL is back.
  redgres_pgbouncer_ini | grep -qx "server_login_retry = 1"'
# Both copies of the firewall functions.
for lib in deploy/lib/app_install.sh scripts/install-summary.sh; do
  t "firewalld opens port 8989 for one address, saved and at once (${lib})" '
    source "${REPO}/'"${lib}"'"
    redgres_firewall_name() { printf firewalld; }
    firewall-cmd() {
      echo "$*" >>"${W}/log"
      case "$*" in
        --state) [[ ! -e "${W}/stopped" ]] ;;
        --get-zone-of-interface=eth1) echo office ;;
        --get-zone-of-interface=*) return 2 ;;
        --get-default-zone) echo public ;;
        *) [[ ! -e "${W}/refuses" ]] ;;
      esac
    }
    firewall-offline-cmd() { echo "offline $*" >>"${W}/log"; }
    ip() { echo "203.0.113.7 via 10.0.0.1 dev ${DEVICE} src 10.0.0.2 uid 0"; }
    REDGRES_BOOTSTRAP_SOURCE_RESOLVED=1 REDGRES_BOOTSTRAP_ALLOW_FROM=203.0.113.7
    rule="--add-rich-rule=rule priority=\"8989\" family=\"ipv4\" source address=\"203.0.113.7\" port port=\"8989\" protocol=\"tcp\" accept"
    DEVICE=eth1; [[ "$(redgres_ufw_restrict_bootstrap)" == *"203.0.113.7 only (zone office)"* ]]
    grep -Fqx -- "--permanent --zone=office ${rule}" "${W}/log"; grep -Fqx -- "--zone=office ${rule}" "${W}/log"
    DEVICE=eth0; [[ "$(redgres_ufw_restrict_bootstrap)" == *"(zone public)"* ]]
    if grep -e "--reload" -e "add-port" "${W}/log"; then exit 1; fi
    [[ "$(redgres_ufw_state)" == on && "$(redgres_bootstrap_exposure 1.2.3.4 on 0)" == "8989/tcp from 1.2.3.4 only (firewalld)" ]]
    : >"${W}/refuses"; fails redgres_ufw_restrict_bootstrap; said "failed to add"
    : >"${W}/stopped"; [[ "$(redgres_ufw_restrict_bootstrap)" == *"not running, so it limits nothing"* && "$(redgres_ufw_state)" == off ]]
    grep -Fqx -- "offline ${rule}" "${W}/log"
    : >"${W}/log"; REDGRES_BOOTSTRAP_ALLOW_FROM=; [[ "$(redgres_ufw_restrict_bootstrap)" == *"no 8989 rule added"* && ! -s "${W}/log" ]]
    [[ "$(redgres_firewalld_bootstrap_rule 2001:db8::7)" == *"family=\"ipv6\" source address=\"2001:db8::7\" "* ]]'
  t "port 8989 that has closed for good gets no new rule (${lib})" '
    source "${REPO}/'"${lib}"'"
    redgres_install_bootstrap_ufw_helper() { echo helper >>"${W}/log"; }
    redgres_ufw_restrict_bootstrap() { echo rule >>"${W}/log"; }
    REDGRES_STATE_DIR="${W}/state"; mkdir "${W}/state"
    redgres_install_bootstrap_firewall; [[ "$(<"${W}/log")" == "helper"$'"'\\n'"'"rule" ]]
    : >"${W}/state/bootstrap.closed"; : >"${W}/log"; redgres_install_bootstrap_firewall; [[ "$(<"${W}/log")" == helper ]]'
done

# --- tunnel connector ---
t 'an update gives a running connector the unprivileged unit, once' '
  export REDGRES_DOMAIN_UNIT_SRC="${REPO}/deploy/systemd" REDGRES_LIBEXEC_DIR="${W}/libexec" REDGRES_SYSTEMD_UNIT_DIR="${W}/units" \
    REDGRES_CERTBOT_DEPLOY_HOOK_DIR="${W}/hooks" REDGRES_SKIP_DOMAIN_PACKAGES=1 PATH="${W}/bin:${PATH}"
  mkdir "${W}/bin" "${W}/units"; umask 077; mkdir "${W}/libexec"
  printf "#!/bin/sh\necho \"\$*\" >>%s/log\n" "${W}" >"${W}/bin/systemctl"; chmod +x "${W}/bin/systemctl"
  echo "[Service]" >"${W}/units/cloudflared-redgres.service"
  redgres_install_domain_runtime
  [[ "$(grep -c "^restart cloudflared-redgres.service" "${W}/log")" -eq 1 && "$(stat -c %a "${W}/libexec")" == 755 ]]
  grep -qx "DynamicUser=yes" "${W}/units/cloudflared-redgres.service"; grep -qx "CapabilityBoundingSet=" "${W}/units/cloudflared-redgres.service"
  redgres_install_domain_runtime
  [[ "$(grep -c "^restart cloudflared-redgres.service" "${W}/log")" -eq 1 ]]'

t 'an update asks the package servers while the console runs, and does without them' '
  # For the accounts that are not root, too.
  eval "$(declare -f redgres_refresh_domain_packages | sed "s/\${EUID}/0/; s#-x /usr/bin/apt-get#1 -eq 1#")"
  redgres_install_domain_packages() { echo asked >>"${W}/log"; return 1; }
  redgres_package_installed() { [[ " ${HERE} " == *" $1 "* ]]; }
  HERE="cloudflared certbot python3-certbot-dns-cloudflare"; prints "package refresh not applied" redgres_refresh_domain_packages; [[ "$(<"${W}/log")" == asked ]]
  HERE="cloudflared certbot"; fails redgres_refresh_domain_packages; REDGRES_DOMAIN_PACKAGES_OPTIONAL=1 redgres_refresh_domain_packages
  : >"${W}/log"; REDGRES_SKIP_DOMAIN_PACKAGES=1 redgres_refresh_domain_packages; [[ ! -s "${W}/log" ]]'

# --- bootstrap source ---
env_stubs='
  redgres_bootstrap_base_url() { echo http://203.0.113.9:8989; }
  eval "$(declare -f redgres_write_default_env | sed -e "s#/usr/bin/chown#:#; s#/usr/bin/getent group redgres#:#")"
'
t 'a new env file carries the operator IP and all database settings' "${env_stubs}"'
  REDGRES_BOOTSTRAP_ALLOW_FROM=198.51.100.20 redgres_write_default_env
  grep -qx "REDGRES_BOOTSTRAP_ALLOW_FROM=198.51.100.20" "${W}/etc/redgres.env"
  grep -qx "REDGRES_POSTGRES_EXPECTED_MAJOR=18" "${W}/etc/redgres.env"; [[ "$(stat -c %a "${W}/etc/redgres.env")" == 660 ]]
  [[ -z "$(cut -d= -f1 "${W}/etc/redgres.env" | sort | uniq -d)" ]]'
t 'an app-only env file gains the database settings and keeps its values' "${env_stubs}"'
  printf "REDGRES_BASE_URL=https://keep.example" >"${W}/etc/redgres.env"
  redgres_write_default_env
  grep -qx "REDGRES_BASE_URL=https://keep.example" "${W}/etc/redgres.env"; grep -qx "REDGRES_REDIS_ADMIN_URL_FILE=/etc/redgres/redis.url" "${W}/etc/redgres.env"'
t 'a full-stack env file names the TLS helper before its unit is installed' "${env_stubs}"'
  export REDGRES_SYSTEMD_UNIT_DIR="${W}/units"
  redgres_write_default_env
  grep -qx "REDGRES_TLS_ISSUE_REQUEST_FILE=/var/lib/redgres/tls-issue.request" "${W}/etc/redgres.env"
  grep -qx "REDGRES_TLS_ISSUE_RESULT_FILE=/var/lib/redgres-tls/issue.result" "${W}/etc/redgres.env"
  mkdir "${W}/units"; : >"${W}/units/redgres-tls-issue.path"; rm "${W}/etc/redgres.env"
  redgres_write_default_env
  [[ -z "$(cut -d= -f1 "${W}/etc/redgres.env" | sort | uniq -d)" ]]
  printf "REDGRES_BASE_URL=https://keep.example\n" >"${W}/etc/redgres.env"; rm -r "${W}/units"
  redgres_write_default_env
  grep -qx "REDGRES_TLS_ISSUE_REQUEST_FILE=/var/lib/redgres/tls-issue.request" "${W}/etc/redgres.env"'
# The app-only scripts and an update both run on hosts without the root helper.
for lib in deploy/lib/app_install.sh scripts/install-summary.sh; do
  t "without the TLS helper the app is not told to use it (${lib})" '
    source "${REPO}/'"${lib}"'"
    export REDGRES_SYSTEMD_UNIT_DIR="${W}/units"
    env="${W}/etc/redgres.env"
    echo "REDGRES_ENVIRONMENT=production" >"${env}"
    redgres_domain_secret_env_defaults >>"${env}"
    redgres_ensure_domain_secret_env "${env}" || true
    grep -q "^REDGRES_CLOUDFLARE_TOKEN_FILE=" "${env}"
    if grep "^REDGRES_TLS_ISSUE" "${env}"; then exit 1; fi
    # What an older app-only install wrote goes; an operator value stays.
    printf "REDGRES_TLS_ISSUE_REQUEST_FILE=/var/lib/redgres/tls-issue.request\nREDGRES_TLS_ISSUE_RESULT_FILE=/mine\n" >>"${env}"
    chmod 640 "${env}"
    redgres_ensure_domain_secret_env "${env}"
    [[ "$(grep "^REDGRES_TLS_ISSUE" "${env}")" == "REDGRES_TLS_ISSUE_RESULT_FILE=/mine" && "$(stat -c %a "${env}")" == 640 ]]
    grep -qx "REDGRES_ENVIRONMENT=production" "${env}"
    # With the helper installed the lines come back.
    mkdir "${W}/units"; : >"${W}/units/redgres-tls-issue.path"
    redgres_ensure_domain_secret_env "${env}"
    grep -qx "REDGRES_TLS_ISSUE_REQUEST_FILE=/var/lib/redgres/tls-issue.request" "${env}"'
  t "the closing time follows the service start and the configured limit (${lib})" '
    source "${REPO}/'"${lib}"'"
    export TZ=UTC
    [[ "$(redgres_bootstrap_closes 30m "Tue 2026-12-22 16:02:10 UTC")" == "at 16:32 UTC, 30 minutes after the service started" ]]
    [[ "$(redgres_bootstrap_closes 1h30m "Tue 2026-12-22 23:02:10 UTC")" == "at 00:32 UTC, 90 minutes after the service started" ]]
    [[ "$(redgres_bootstrap_closes 08m "")" == "8 minutes after the service started" ]]
    [[ "$(redgres_bootstrap_closes 1.5h "Tue 2026-12-22 23:02:10 UTC")" == "1.5h after the service started" ]]'
  t "the setup address has a time limit only where the program sets one (${lib})" '
    source "${REPO}/'"${lib}"'"
    echo "the setup address stays open until the console is used over its domain" >"${W}/new"; echo REDGRES_BOOTSTRAP_ALLOW_FROM >"${W}/old"
    limit() { local got; got="$(redgres_bootstrap_limit "$1" "$2" "${W}/$3")"; [[ "${got}" == "$4" ]] || { echo "$1/$2/$3: ${got}"; exit 1; }; }
    for from in 198.51.100.20 2001:db8::7 127.0.0.1 "198.51.100.20, 2001:db8::7" 198.51.100.0/24 198.51.100.7/32 2001:db8:0:1::/64; do
      limit "" "${from}" new ""; limit "" "${from}" old 30m; limit "" "${from}" none 30m; limit 45m "${from}" new 45m; limit 45m "${from}" old 45m
    done
    for from in "" "," 0.0.0.0/0 198.51.100.0/23 2001:db8::/63 "198.51.100.20,::/0" "198.51.100.20 0.0.0.0/08" no-address; do limit "" "${from}" new 30m; limit 2h "${from}" new 2h; done'
done
t 'the program says what the installers look for in it' '
  text="$(sed -n "/^redgres_app_keeps_setup_address() {/,/^}/s/.*grep -aq .\([a-z ]*\).*/\1/p" "${REPO}/deploy/lib/app_install.sh")"
  [[ "${text}" == "the setup address stays open until"* ]] || { echo "looks for: ${text}"; exit 1; }
  grep -rqF --include="*.go" --exclude="*_test.go" -- "\"${text}" "${REPO}/cmd" "${REPO}/internal" || { echo "not in the program: ${text}"; exit 1; }'
summary_stubs='
  source "${REPO}/scripts/install-summary.sh"
  export TZ=UTC REDGRES_SYSTEMD_UNIT_DIR="${W}/units"
  redgres_summary_env_value() {
    case "$1" in
      REDGRES_BOOTSTRAP_ADDRESS) echo 0.0.0.0:8989 ;;
      REDGRES_SQLITE_PATH) echo "${W}/redgres.db" ;;
      REDGRES_BASE_URL) echo http://203.0.113.9:8989 ;;
      REDGRES_BOOTSTRAP_ALLOW_FROM) echo "${allowed:-}" ;;
      REDGRES_BOOTSTRAP_TTL) echo "${ttl:-}" ;;
    esac
  }
  redgres_public_ipv4() { echo 203.0.113.9; }
  redgres_bootstrap_port_open() { [[ ! -e "${W}/bootstrap.closed" ]]; }
  redgres_service_started_at() { echo "Tue 2026-12-22 16:02:10 UTC"; }
  redgres_ufw_state() { echo off; }
  curl() { :; }
'
t 'the end of --app-only names one way in, and what limits it' "${summary_stubs}"'
  redgres_owner_configured() { return "${missing:-1}"; }; redgres_app_makes_setup_link() { :; }
  end() { redgres_print_install_summary 1.0.0 >"${W}/end"; tr "\n" " " <"${W}/end" | tr -s " " >"${W}/words"; }
  has() { grep -Fq -- "$1" "${W}/end" || grep -Fq -- "$1" "${W}/words" || { cat "${W}/end"; echo "missing: $1"; exit 1; }; }
  hasnt() { if grep -Fq -- "$1" "${W}/end"; then cat "${W}/end"; echo "there: $1"; exit 1; fi; }
  # No terminal, no colours. The first address answers while the port is open.
  end >/dev/null; has "+ Redgres 1.0.0 runs"; hasnt "$(printf "\\033")"
  has "This command shows the link that creates it:"; has "sudo /opt/redgres/current/redgres setup-link"
  has "closes for good at 16:32 UTC, 30 minutes after"; has "is OPEN to every source"; has "ssh -L 8790:127.0.0.1:8790 root@203.0.113.9"; hasnt "through SSH only"
  # For one address there is no limit, unless one was set, or the program is an older one.
  allowed=198.51.100.7; redgres_app_checks_bootstrap_source() { :; }; redgres_app_keeps_setup_address() { :; }
  end >/dev/null; has "This address stays open until you sign in at your domain through a Cloudflare tunnel. Who can reach it: 8989/tcp from 198.51.100.7 only"; hasnt "closes for good"; hasnt "minutes"
  ttl=45m; end >/dev/null; has "closes for good at 16:47 UTC, 45 minutes after"; hasnt "stays open"
  ttl=; redgres_app_keeps_setup_address() { return 1; }; end >/dev/null; has "closes for good at 16:32 UTC, 30 minutes after"; hasnt "stays open"; allowed=
  missing=0; end >/dev/null; has "Sign in:"; has "  http://203.0.113.9:8989"; hasnt setup-link
  # Closed for good: only SSH.
  : >"${W}/bootstrap.closed"; end >/dev/null
  has "The console opens through SSH only."; has "ssh -L 8790:127.0.0.1:8790 root@203.0.113.9"; has "  http://127.0.0.1:8790"; hasnt "http://203.0.113.9"; hasnt "16:32"; hasnt "is OPEN"
  # An older release makes no link.
  missing=1; redgres_app_makes_setup_link() { return 1; }; end >/dev/null; has "redgres create-owner --username admin"; hasnt setup-link
  [[ "$(grep -v "sudo /opt" "${W}/end" | wc -L)" -le 78 ]]'
t 'when nobody may use port 8989, the end of --app-only names only the way through SSH' "${summary_stubs}"'
  eval "$(declare -f redgres_summary_env_value | sed "1s/redgres_summary_env_value/former/")"
  redgres_summary_env_value() { if [[ "$1" == REDGRES_BOOTSTRAP_ALLOW_FROM ]]; then echo 127.0.0.1; else former "$1"; fi; }
  out="$(redgres_print_install_summary 1.0.0)"
  [[ "${out}" != *"http://203.0.113.9"* && "${out}" != *"8989"* && "${out}" == *"ssh -L 8790:127.0.0.1:8790 root@203.0.113.9"* ]]'
t 'the end of --app-only does not promise a working domain' "${summary_stubs}"'
  out="$(redgres_print_install_summary 1.0.0 | tr "\n" " " | tr -s " ")"
  [[ "${out}" == *"will not reach this server"* && "${out}" == *"cannot issue or renew certificates"* ]]
  mkdir "${W}/units"; : >"${W}/units/redgres-tls-issue.path"
  out="$(redgres_print_install_summary 1.0.0)"; [[ "${out}" != *"will not reach this server"* ]]'
t 'an app without its databases is no finished installation' '
  source "${REPO}/scripts/install-summary.sh"; env="${W}/etc/redgres.env"; echo "REDGRES_POSTGRES_HOST=" >"${env}"
  [[ "$(redgres_missing_connections "${env}")" == "REDGRES_POSTGRES_HOST REDGRES_POSTGRES_DATABASE REDGRES_POSTGRES_USER REDGRES_POSTGRES_PASSWORD_FILE REDGRES_REDIS_ADMIN_URL_FILE" ]]
  out="$(redgres_print_missing_connections 1.0.0 "${env}")"
  # The full installer sets up the password vault, this one does not: say so.
  grep -q "password vault" <<<"${out}"
  for word in "does NOT run yet" "master/install.sh | sudo bash" REDGRES_POSTGRES_HOST= REDGRES_REDIS_ADMIN_URL_FILE= "systemctl enable --now redgres" "redgres create-owner" "--createrole redgres_admin" REDGRES_POSTGRES_USER=redgres_admin; do
    [[ "${out}" == *"${word}"* ]] || { echo "not said: ${word}"; exit 1; }
  done
  # An older release does not take the newest versions.
  for version in 1.0.0 1.4.0; do [[ "$(redgres_needed_servers "${version}")" == "a PostgreSQL 17 or 18 and a Redis 8.2 or 8.8" ]]; done
  for version in 1.4.1 1.5.0 1.10.0 0.0.0-dev.8401892c; do [[ "$(redgres_needed_servers "${version}")" == *"17, 18 or 19 and"*"or 8.12" && -z "$(redgres_does_not_know "${version}" 19 8.12)" ]]; done
  [[ "$(redgres_does_not_know 1.4.0 19 "")" == "Redgres 1.4.0 does not know PostgreSQL 19. It takes PostgreSQL 18 or 17, and Redis 8.2." && "$(redgres_does_not_know 1.4.0 18 8.12)" == *"not know Redis 8.12."* ]]
  [[ "$(redgres_does_not_know 1.3.0 19 8.12)" == *"not know PostgreSQL 19 and Redis 8.12."* && -z "$(redgres_does_not_know 1.4.0 18 8.2)$(redgres_does_not_know 1.4.0 "" "")" ]]
  # Port 8989 is only named when somebody may use it.
  redgres_public_ipv4() { echo 203.0.113.9; }
  for from in 198.51.100.20 127.0.0.1; do
    printf "%s\n" REDGRES_BASE_URL=http://203.0.113.9:8989 "REDGRES_BOOTSTRAP_ALLOW_FROM=${from}" >"${env}"
    out="$(redgres_print_missing_connections 1.0.0 "${env}" | tail -n 3)"
    if [[ "${from}" == 127.0.0.1 ]]; then
      [[ "${out}" != *:8989* && "${out}" == *"ssh -L 8790:127.0.0.1:8790 root@203.0.113.9"* && "${out}" == *"http://127.0.0.1:8790"* ]]
    else
      [[ "${out}" == *"Then open http://203.0.113.9:8989 within 30 minutes after the start."* ]]
      redgres_app_keeps_setup_address() { :; }; out="$(redgres_print_missing_connections 1.0.0 "${env}" | tail -n 3)"
      [[ "${out}" == *"Then open http://203.0.113.9:8989"*"This address stays open until you sign in at your domain through a Cloudflare tunnel."* && "${out}" != *minutes* ]]
      echo REDGRES_BOOTSTRAP_TTL=2h >>"${env}"; [[ "$(redgres_print_missing_connections 1.0.0 "${env}")" == *"Then open http://203.0.113.9:8989 within 120 minutes after the start."* ]]
    fi
  done
  printf "%s\n" REDGRES_POSTGRES_HOST=a REDGRES_POSTGRES_DATABASE=b REDGRES_POSTGRES_USER=c REDGRES_POSTGRES_PASSWORD_FILE=/d REDGRES_REDIS_ADMIN_URL_FILE=/e >"${env}"
  [[ -z "$(redgres_missing_connections "${env}")" ]]
  # Both installers end with an error then, and when Redgres does not answer.
  for f in install.sh install-dev.sh; do
    main="$(sed "1,/^# REDGRES_INSTALL_SUMMARY_END/d" "${REPO}/${f}")"
    grep -A3 "redgres_print_missing_connections" <<<"${main}" | grep -q "exit 1" || { echo "${f}"; exit 1; }
    grep -A1 "redgres_wait_for_healthz" <<<"${main}" | grep -q "die" || { echo "${f} health"; exit 1; }
  done'
t 'the log says when the port closes, and the end how to get in through SSH' '
  export TZ=UTC
  redgres_service_started_at() { echo "Tue 2026-12-22 16:02:10 UTC"; }
  redgres_pkg_version() { echo x; }; redgres_installed_app_version() { echo x; }; redgres_ufw_on_off() { echo off; }
  echo "REDGRES_BOOTSTRAP_TTL=45m" >"${W}/etc/redgres.env"
  out="$(redgres_finish_facts http://203.0.113.9:8989)"
  [[ "${out}" == *"Closes         at 16:47 UTC, 45 minutes after the service started"* && "${out}" != *"or before that"* ]]
  # The link ends after 30 minutes, and before that only when the setup address does.
  redgres_opt_current_link() { echo "${W}/current"; }; mkdir "${W}/current"
  redgres_service_started_at() { date -d "@$((EPOCHSECONDS - 600))"; }; REDGRES_WAY=public
  ends() { local left=$(($(redgres_link_end) - EPOCHSECONDS)); ((left <= $1 && left > $1 - 30)) || { echo "${left}, not $1: $(cat "${W}/etc/redgres.env")"; exit 1; }; }
  echo "REDGRES_BOOTSTRAP_ALLOW_FROM=198.51.100.7" >"${W}/etc/redgres.env"
  echo old >"${W}/current/redgres"; ends 1200; out="$(redgres_finish_facts x)"
  # A program from before ADR-024 closes by its time or the button only.
  [[ "${out}" == *"30 minutes after the service started"* && "${out}$(redgres_finish_warnings)" != *"or before that"* ]]
  echo "the setup address stays open until the console is used over its domain" >"${W}/current/redgres"; ends 1800
  out="$(redgres_finish_facts x)"; [[ "${out}" == *"Closes         when the console is used over its domain"* && "${out}" != *minutes* ]]
  echo "REDGRES_BOOTSTRAP_TTL=15m" >>"${W}/etc/redgres.env"; ends 300
  [[ "$(redgres_finish_facts x)" == *", 15 minutes after the service started, or before that when the console is used over its domain"* ]]; REDGRES_WAY=ssh; ends 1800; REDGRES_WAY=public
  echo "REDGRES_BOOTSTRAP_TTL=2h" >"${W}/etc/redgres.env"; ends 1800; [[ "$(redgres_finish_warnings)" == *"open to everyone"*"It closes at "*", 120 minutes after the service started, or before that when you sign in at your domain."* ]]
  : >"${W}/etc/redgres.env"; ends 1200
  # Where a broken pipe is ignored, as below cloud-init, the shell must not complain.
  ( trap "" PIPE; redgres_pkg_version() { echo "version of $1"; }
    redgres_postgres_packages() { echo first; sleep 0.2; echo second; }; redgres_docker_packages() { redgres_postgres_packages; }
    redgres_finish_facts http://203.0.113.9:8989 2>"${W}/complaints" >"${W}/facts" )
  [[ ! -s "${W}/complaints" ]] || { cat "${W}/complaints"; exit 1; }; [[ "$(grep -c "version of first" "${W}/facts")" == 2 ]]
  busy() { redgres_port_used() { :; }; }; busy
  way() { printf "REDGRES_BASE_URL=%s\nREDGRES_BOOTSTRAP_ALLOW_FROM=%s\n" "$1" "$2" >"${W}/etc/redgres.env"; redgres_console_way; echo "${REDGRES_WAY} ${REDGRES_ORIGIN} $(redgres_ssh_command)"; }
  redgres_bootstrap_base_url() { echo http://127.0.0.1:8989; }
  [[ "$(way http://203.0.113.9:8989 198.51.100.7)" == "public http://203.0.113.9:8989 ssh -L 8790:127.0.0.1:8790 root@203.0.113.9" ]]
  # Nobody was allowed, or the port has closed: only SSH.
  [[ "$(way http://203.0.113.9:8989 127.0.0.1)" == "ssh http://127.0.0.1:8790 ssh -L 8790:127.0.0.1:8790 root@203.0.113.9" ]]
  redgres_port_used() { return 1; }; [[ "$(way http://203.0.113.9:8989 198.51.100.7)" == "ssh http://127.0.0.1:8790 "* ]]; busy
  # The web process can write that file: anything but an address of ours is not used.
  for base in https://203.0.113.9:8989 http://203.0.113.9:8989/x "http://a.example.org:8989" "http://203.0.113.9:8989;id"; do
    [[ "$(way "${base}" 198.51.100.7)" == "ssh http://127.0.0.1:8790 ssh -L 8790:127.0.0.1:8790 root@SERVER" ]] || { echo "${base}"; exit 1; }
  done
  # Then the address that the SSH connection goes to is as good, and the name that sudo knows.
  export SSH_CONNECTION="198.51.100.7 51000 203.0.113.44 22" SUDO_USER=ubuntu
  [[ "$(way "" 198.51.100.7)" == "ssh http://127.0.0.1:8790 ssh -L 8790:127.0.0.1:8790 ubuntu@203.0.113.44" ]]
  [[ "$(way http://203.0.113.9:8989 198.51.100.7)" == *" ubuntu@203.0.113.9" ]]
  # sudo takes it away: a program above still has it.
  [[ "$(redgres_ssh_server_ip)" == 203.0.113.44 ]]
  { declare -f redgres_ssh_server_ip redgres_proc_ppid redgres_assert_bootstrap_allow_ip; echo redgres_ssh_server_ip; } >"${W}/ask.sh"
  [[ "$(bash -c "env -u SSH_CONNECTION bash \"${W}/ask.sh\"; :")" == 203.0.113.44 ]]
  for connection in "1.2.3.4 5 \$(id) 22" "1.2.3.4 5 127.0.0.1 22" "1.2.3.4" "a b c;id d"; do
    [[ "$(SSH_CONNECTION="${connection}" way "" 198.51.100.7)" == *" ubuntu@SERVER" ]] || { echo "${connection}"; exit 1; }
  done
  SUDO_USER="x;id"; [[ "$(way "" 198.51.100.7)" == *" root@203.0.113.44" ]]; unset SSH_CONNECTION SUDO_USER
  out="$(redgres_finish_facts http://203.0.113.9:8989)"
  [[ "${out}" == *"Public DB      ports not opened"* ]]
  export REDGRES_ACCESS_RESULT="${W}/result"; echo "{\"open\":true}" >"${W}/result"
  [[ "$(redgres_finish_facts http://203.0.113.9:8989)" == *"Public DB      open, as set in the console"* ]]'
t 'the exposure text matches what really limits port 8989' '
  redgres_firewall_name() { printf "%s" "${FIREWALL}"; }; FIREWALL=UFW
  [[ "$(redgres_bootstrap_exposure "" off 1)" == *"OPEN to every source (no allowed IP is set"* ]]
  [[ "$(redgres_bootstrap_exposure "" "not installed" 0)" == *"OPEN to every source (no allowed IP is set"* ]]
  [[ "$(redgres_bootstrap_exposure "" on 1)" == *"UFW is on and decides"* ]]
  [[ "$(redgres_bootstrap_exposure 1.2.3.4 off 1)" == "8989/tcp from 1.2.3.4 only (checked by Redgres; UFW off)" ]]
  [[ "$(redgres_bootstrap_exposure 1.2.3.4 on 0)" == "8989/tcp from 1.2.3.4 only (UFW)" ]]
  [[ "$(redgres_bootstrap_exposure 1.2.3.4 off 0)" == *"OPEN to every source"* ]]
  FIREWALL=firewalld; [[ "$(redgres_bootstrap_exposure 1.2.3.4 on 0)" == "8989/tcp from 1.2.3.4 only (firewalld)" ]]'
t 'the report does not claim a source check an older release lacks' '
  redgres_opt_current_link() { echo "${W}/current"; }; mkdir "${W}/current"
  redgres_ufw_state() { echo off; }
  echo "REDGRES_BOOTSTRAP_ALLOW_FROM=1.2.3.4" >"${W}/etc/redgres.env"
  echo old >"${W}/current/redgres"; [[ "$(redgres_ufw_bootstrap_note)" == *OPEN* ]]
  echo REDGRES_BOOTSTRAP_ALLOW_FROM >"${W}/current/redgres"; [[ "$(redgres_ufw_bootstrap_note)" == *"1.2.3.4 only (checked by Redgres"* ]]'
t 'an existing owner is kept on resume' '
  export REDGRES_SQLITE_FILE="${W}/redgres.db"
  python3 -c "import sqlite3,sys; c=sqlite3.connect(sys.argv[1]); c.execute(\"create table owners(id)\"); c.execute(\"insert into owners values(1)\"); c.commit()" "${W}/redgres.db"
  redgres_owner_bootstrap /bin/false >"${W}/out"; [[ "${REDGRES_OWNER_KEPT}" -eq 1 ]]; grep -q -- "--generate --replace" "${W}/out"'
t 'what the state database answers never becomes a command' '
  python3 -c "import sqlite3,sys; c=sqlite3.connect(sys.argv[1]); c.execute(\"create table owners(id)\"); c.commit()" "${W}/redgres.db"
  fails redgres_owner_exists "${W}/redgres.db"; fails redgres_owner_exists "${W}/none.db"
  redgres_state_value() { printf "%s\n" "x[\$(touch ${W}/ran)]"; }
  fails redgres_owner_exists "${W}/redgres.db"
  source "${REPO}/scripts/install-summary.sh"
  redgres_state_value() { printf "%s\n" "x[\$(touch ${W}/ran)]"; }
  redgres_summary_env_value() { echo "${W}/redgres.db"; }
  fails redgres_owner_configured; [[ ! -e "${W}/ran" ]]
  redgres_state_value() { printf "%s\n" "{\"zone_name\":\"example.test\"}"; }
  [[ "$(redgres_load_console_url)" == https://console.example.test ]]
  redgres_state_value() { printf "%s\n" "{\"zone_name\":\"example.test\\u001b[2J\"}"; }
  [[ -z "$(redgres_load_console_url)" ]]
  redgres_state_value() { return 1; }
  [[ -z "$(redgres_load_console_url)" ]]; fails redgres_owner_configured'
t 'a link in place of the secrets folder is refused, in every installer' '
  mkdir "${W}/victim"; chmod 755 "${W}/victim"; ln -s "${W}/victim" "${W}/var/secrets"
  fails redgres_ensure_secrets_dir; said "is a link"
  source "${REPO}/scripts/install-summary.sh"
  fails redgres_ensure_secrets_dir; said "is a link"
  [[ "$(stat -c %a "${W}/victim")" == 755 ]]
  rm "${W}/var/secrets"; redgres_ensure_secrets_dir; [[ "$(stat -c %a "${W}/var/secrets")" == 700 ]]'

t 'a file is written whole, and never through a link, in every script' '
  for part in common.sh ../systemd/issue-tls.sh ../../scripts/install-summary.sh; do
    sed -n "/^# REDGRES_FOREIGN_FOLDER_BEGIN/,/^# REDGRES_FOREIGN_FOLDER_END/p" "${REPO}/deploy/lib/${part}" >"${W}/${part##*/}.part"
    cmp "${W}/common.sh.part" "${W}/${part##*/}.part"
  done
  [[ "$(wc -l <"${W}/common.sh.part")" -gt 50 ]]
  mkdir "${W}/victim"; echo keep >"${W}/victim/f"; ln -s "${W}/victim/f" "${W}/var/x"
  echo new | redgres_write_file "${W}/var/x" 640 "$(id -un)"
  [[ "$(cat "${W}/victim/f") $(cat "${W}/var/x") $(stat -c %a "${W}/var/x")" == "keep new 640" && ! -L "${W}/var/x" ]]
  mkdir "${W}/var/d"
  into() { echo new | redgres_write_file "$1" 600 "$(id -un)"; }
  # Killed in the middle: logrotate and systemd read no file that ends in ~.
  { echo half; sleep 3; } | redgres_write_file "${W}/var/d/x" 600 "$(id -un)" & sleep 1
  [[ "$(ls "${W}/var/d")" == x.redgres.??????~ ]]; wait; [[ "$(ls "${W}/var/d")" == x ]]; rm "${W}/var/d/x"
  fails into "${W}/var/d"; said "was not written"; [[ -z "$(ls "${W}/var/d")" ]]
  fails into "${W}/none/x"; said "was not written"
  chmod 777 "${W}/var/d"; [[ "${EUID}" -ne 0 ]] || fails into "${W}/var/d/x"
  [[ "$(ls "${W}/var")" == $'"'d\nredis\nx'"' ]]'
t 'reading a planted link or pipe neither follows nor waits' '
  echo secret >"${W}/etc/s"; ln -s "${W}/etc/s" "${W}/var/l"; mkfifo "${W}/var/p"
  fails redgres_read_file "${W}/var/l"; SECONDS=0; [[ -z "$(redgres_read_file "${W}/var/p")" && "${SECONDS}" -lt 5 ]]
  [[ "$(redgres_read_file "${W}/etc/s")" == secret ]]'
t 'root works in a foreign folder as its owner, and in its own as root' '
  [[ "${EUID}" -eq 0 ]] || { [[ "$(redgres_folder_account "${W}/var")" == "$(id -un)" ]]; exit 0; }
  id nobody >/dev/null; group="$(id -gn nobody)"
  [[ "$(redgres_folder_account "${W}/var")" == root ]]
  chown "root:${group}" "${W}/var"; chmod 1770 "${W}/var"; mkdir "${W}/var/own"; chown nobody "${W}/var/own"
  [[ "$(redgres_folder_account "${W}/var/")" == "${group}" ]]
  [[ "$(redgres_folder_account "${W}/var/redis/data")" == root ]]
  [[ "$(redgres_folder_account "${W}/var/own")" == nobody ]]
  chmod 770 "${W}/var"; [[ "$(redgres_folder_account "${W}/var/redis/data")" == "${group}" ]]
  ln -s "${W}/var/own" "${W}/etc/link"; [[ "$(redgres_folder_account "${W}/etc/link")" != root ]]
  [[ "$(redgres_run_as nobody /usr/bin/id -un </dev/null)" == nobody ]]
  SECRET=canary; export SECRET; ! redgres_run_as nobody /usr/bin/env </dev/null | grep canary || exit 1
  fails redgres_run_as no-such-account /usr/bin/id'
t 'what root and Docker read for pgAdmin never comes from the web process' '
  redgres_write_pgadmin_files
  dir="${W}/etc/pgadmin"; copies="${W}/var/secrets"
  pass="$(cat "${dir}/pgadmin.pass")"; master="$(cat "${dir}/pgadmin.master")"
  [[ "${#pass}" -eq 32 && "${#master}" -eq 32 && "$(cat "${copies}/pgadmin.pass") $(cat "${copies}/pgadmin.master")" == "${pass} ${master}" ]]
  [[ "$(stat -c %a "${dir}") $(stat -c %a "${dir}/pgadmin-compose.env")" == "700 600" ]]
  belongs redgres:redgres "${copies}/pgadmin.pass"; belongs root:root "${dir}/pgadmin.pass"
  echo "x; touch /tmp/ran" >"${copies}/pgadmin.pass"; ln -sf "${W}/victim" "${copies}/pgadmin.master"
  redgres_write_pgadmin_files
  [[ "$(cat "${dir}/pgadmin-compose.env")" == "PGADMIN_DEFAULT_EMAIL=admin@redgres.com"$'"'\n'"'"PGADMIN_DEFAULT_PASSWORD=${pass}" ]]
  [[ "$(cat "${copies}/pgadmin.pass") $(cat "${copies}/pgadmin.master")" == "${pass} ${master}" && ! -e "${W}/victim" ]]
  ! redgres_expert_tools_compose_yaml | grep /var/lib/redgres/secrets'
t 'the secret between the console and pgAdmin is in two files and nowhere else' '
  redgres_write_pgadmin_files >"${W}/out"
  secret="$(cat "${W}/etc/pgadmin/pgadmin.gate")"; [[ "${#secret}" -eq 32 ]]
  [[ "$(cat "${W}/var/secrets/pgadmin.gate")" == "${secret}" ]]
  [[ "$(stat -c %a "${W}/etc/pgadmin/pgadmin.gate") $(stat -c %a "${W}/var/secrets/pgadmin.gate")" == "400 600" ]]
  [[ "${EUID}" -ne 0 || "$(stat -c %u "${W}/etc/pgadmin/pgadmin.gate")" == 5050 ]]; belongs redgres:redgres "${W}/var/secrets/pgadmin.gate"
  [[ "$(grep -rlF "${secret}" "${W}" | sort | tr "\n" " ")" == "${W}/etc/pgadmin/pgadmin.gate ${W}/var/secrets/pgadmin.gate " ]]
  redgres_expert_tools_compose_yaml >"${W}/one.yml"; ! grep -F "${secret}" "${W}/one.yml" || exit 1
  echo changed >"${W}/var/secrets/pgadmin.gate"; redgres_write_pgadmin_files >"${W}/out"
  [[ "$(cat "${W}/etc/pgadmin/pgadmin.gate") $(cat "${W}/var/secrets/pgadmin.gate")" == "${secret} ${secret}" ]]
  redgres_expert_tools_compose_yaml | cmp - "${W}/one.yml"
  # pgAdmin reads it at its start only. So a new one changes the settings of its container, which
  # Compose makes again then. Otherwise a secret that somebody saw would go on signing in.
  rm "${W}/etc/pgadmin/pgadmin.gate" "${W}/var/secrets/pgadmin.gate"; redgres_write_pgadmin_files >"${W}/out"
  [[ "$(cat "${W}/etc/pgadmin/pgadmin.gate")" != "${secret}" ]]
  [[ "$(redgres_expert_tools_compose_yaml | diff "${W}/one.yml" - | grep -c "^> .*labels: { com.redgres.pgadmin.gate: \"[0-9a-f]\{16\}\" }$")" == 1 ]]'
t 'an older server keeps its pgAdmin passwords, unless they are not from the installer' '
  mkdir "${W}/var/secrets"; old=AAAABBBBCCCCDDDDEEEEFFFFGGGG+/12
  echo "${old}" >"${W}/var/secrets/pgadmin.master"; printf "%s\n" "\${HOME}\$(id)" >"${W}/var/secrets/pgadmin.pass"
  redgres_write_pgadmin_files >"${W}/out"
  [[ "$(cat "${W}/etc/pgadmin/pgadmin.master")" == "${old}" ]]
  ! grep -q HOME "${W}/etc/pgadmin/pgadmin-compose.env" || exit 1; grep -q "pgadmin.pass does not hold" "${W}/out"'
t 'the web process cannot exchange the folders of the containers' '
  new="sqlite directory of root must be closed to others"
  echo "${new}" >"${W}/new"; echo old >"${W}/old"
  redgres_set_state_folder "${W}/new"; [[ "$(stat -c %a "${W}/var")" == 1770 ]]
  redgres_set_state_folder "${W}/old"; [[ "$(stat -c %a "${W}/var")" == 750 ]]
  redgres_set_state_folder "${W}/none"; [[ "$(stat -c %a "${W}/var")" == 750 ]]
  grep -rqF "${new}" "${REPO}/internal/database/database.go"
  rm -r "${W}/var/redis"; redgres_set_state_folder "${W}/new"; [[ "$(stat -c %a "${W}/var")" == 750 ]]
  ln -s /etc "${W}/var/redis"; redgres_set_state_folder "${W}/new" 2>"${W}/err"; grep -q "not the folder the installer made" "${W}/err"
  source "${REPO}/scripts/install-summary.sh"
  redgres_set_state_folder "${W}/old"; [[ "$(stat -c %a "${W}/var")" == 750 ]]
  redgres_set_state_folder "${W}/new" 2>/dev/null; [[ "$(stat -c %a "${W}/var")" == 1770 ]]'
t 'every start of a release gives the marker of the closed setup address to root (ADR-038)' '
  marker="${REDGRES_VAR_DIR}/bootstrap.closed"
  echo "sqlite directory of root must be closed to others" >"${W}/new"; echo old >"${W}/old"
  is_roots() {
    [[ -f "${marker}" && ! -L "${marker}" && "$(stat -c "%u %a" "${marker}")" == "${EUID} 640" ]]; belongs root:redgres "${marker}"
    [[ -z "$(find "${REDGRES_VAR_DIR}" -name "bootstrap.closed.*")" ]]
  }
  # Any account but root will do for the web process, so this also counts where redgres is missing.
  as_console() { [[ "${EUID}" -ne 0 ]] || chown -h 12345:12345 "$1"; }
  # Both copies: the one of the installer, and the one in the scripts that run by themselves.
  for copy in deploy/lib/app_install.sh scripts/install-summary.sh; do
    source "${REPO}/${copy}"
    # An open setup address stays open.
    rm -rf "${marker}"; redgres_set_state_folder "${W}/new"; [[ ! -e "${marker}" ]]
    # What 1.6.2 left: a file of the web process.
    echo 1 >"${marker}"; chmod 600 "${marker}"; as_console "${marker}"
    was="$(stat -c %i "${marker}")"; redgres_set_state_folder "${W}/new"; is_roots
    # A new file, not the old one with another owner: that one could be a link by then.
    [[ "$(stat -c %i "${marker}")" != "${was}" ]]
    # A second start changes nothing, and in the folder of an older release it stays as it is.
    if [[ "${EUID}" -eq 0 ]]; then
      was="$(stat -c %i "${marker}")"; redgres_set_state_folder "${W}/new"; [[ "$(stat -c %i "${marker}")" == "${was}" ]]
    fi
    redgres_set_state_folder "${W}/old"; [[ -f "${marker}" ]]
    # A link: replaced, and what it leads to keeps its owner, mode and text.
    rm -f "${marker}"; echo keep >"${W}/outside"; chmod 600 "${W}/outside"; as_console "${W}/outside"; was="$(stat -c "%u %g %a" "${W}/outside")"
    ln -s "${W}/outside" "${marker}"; as_console "${marker}"; redgres_set_state_folder "${W}/new"; is_roots
    [[ "$(cat "${W}/outside") $(stat -c "%u %g %a" "${W}/outside")" == "keep ${was}" ]]
    # A link to nothing, and a folder.
    ln -sfn "${W}/nothing" "${marker}"; redgres_set_state_folder "${W}/new"; is_roots; [[ ! -e "${W}/nothing" ]]
    rm -f "${marker}"; mkdir -p "${marker}/sub"; as_console "${marker}"; redgres_set_state_folder "${W}/new"; is_roots
  done
  # The update, the way back and a rollback all come through this one.
  [[ "$(declare -f redgres_update_apply redgres_restore_previous_release redgres_rollback_apply | grep -c redgres_release_state_folder)" == 3 ]]'

# --- backups follow the installed version ---
t 'automatic backups are set up only next to PostgreSQL and the Redgres Redis' '
  export REDGRES_SYSTEMD_UNIT_DIR="${W}/units" REDGRES_REDIS_COMPOSE_FILE="${W}/etc/redis-compose.yml" REDGRES_POSTGRES_BIN_ROOT="${W}/pg"
  mkdir -p "${W}/units"; : >"${W}/etc/redgres.env"
  redgres_ensure_restore_account() { :; }
  systemctl() { printf "%s\n" "$*" >>"${W}/systemctl.log"; }
  redgres_install_backup_units "backup run | backup due" >/dev/null
  [[ -z "$(ls "${W}/units")" && ! -e "${W}/systemctl.log" ]]
  fails redgres_ensure_backup_env "${W}/etc/redgres.env"
  : >"${W}/etc/redis-compose.yml"
  redgres_ensure_backup_env "${W}/etc/redgres.env"
  fails redgres_ensure_backup_env "${W}/etc/redgres.env"
  [[ "$(grep -c "^REDGRES_BACKUP_CATALOG=/var/lib/redgres/backups$" "${W}/etc/redgres.env")" -eq 1 ]]
  redgres_install_backup_units "backup run | backup due" >/dev/null
  [[ -f "${W}/units/redgres-backup.service" && -f "${W}/units/redgres-backup.timer" ]]
  grep -qx "enable redgres-backup.timer" "${W}/systemctl.log"
  grep -qx "start redgres-backup.timer" "${W}/systemctl.log"'
t 'a host from before the cluster record gets one, but only when the cluster is certain' '
  export REDGRES_POSTGRES_CONFIG_ROOT="${W}/pgconf" REDGRES_PGBOUNCER_INI="${W}/pgbouncer.ini"
  cluster() { mkdir -p "${W}/pgconf/$1"; : >"${W}/pgconf/$1/postgresql.conf"; }
  cluster 17/main; cluster 18/other
  redgres_ensure_cluster_record; [[ ! -e "${W}/etc/tls-targets" ]]
  : >"${W}/etc/postgres.pass"; : >"${W}/etc/redis-compose.yml"
  cluster 18/main
  prints "2 PostgreSQL clusters named main" redgres_ensure_cluster_record
  [[ ! -e "${W}/etc/tls-targets" ]]; rm -r "${W}/pgconf/18/main"
  redgres_ensure_cluster_record
  [[ "$(cat "${W}/etc/tls-targets")" == "postgres_cluster=17/main
pgbouncer=0
pgbouncer_user=postgres" ]]
  [[ "$(ls "${W}/etc" | grep -c tls-targets)" -eq 1 && "$(stat -c %a "${W}/etc/tls-targets")" == 600 ]]
  rm "${W}/etc/tls-targets"; printf "auth_user = redgres_admin\n" >"${W}/pgbouncer.ini"
  redgres_ensure_cluster_record; grep -qx "pgbouncer=1" "${W}/etc/tls-targets"
  echo "postgres_cluster=18/main" >"${W}/etc/tls-targets"
  redgres_ensure_cluster_record; [[ "$(cat "${W}/etc/tls-targets")" == "postgres_cluster=18/main" ]]'
t 'an owner setting for the backup folder is kept' '
  export REDGRES_REDIS_COMPOSE_FILE="${W}/etc/redis-compose.yml" REDGRES_POSTGRES_BIN_ROOT="${W}/pg"
  : >"${W}/etc/redis-compose.yml"; printf "REDGRES_BACKUP_CATALOG=/srv/sets\n" >"${W}/etc/redgres.env"
  fails redgres_ensure_backup_env "${W}/etc/redgres.env"
  [[ "$(cat "${W}/etc/redgres.env")" == "REDGRES_BACKUP_CATALOG=/srv/sets" ]]'
t 'the automatic backups follow the installed version, and stay off when the owner disabled it' '
  export REDGRES_SYSTEMD_UNIT_DIR="${W}/units" REDGRES_REDIS_COMPOSE_FILE="${W}/etc/redis-compose.yml" REDGRES_POSTGRES_BIN_ROOT="${W}/pg"
  mkdir -p "${W}/units"; : >"${W}/etc/redis-compose.yml"
  redgres_ensure_restore_account() { :; }
  systemctl() { case "$1" in is-enabled) [[ -e "${W}/on" ]] ;; enable) : >"${W}/on" ;; disable) rm -f "${W}/on" ;; esac; }
  printf "#!/bin/sh\necho usage: redgres [serve, backup run] >&2; exit 2\n" >"${W}/new"
  printf "#!/bin/sh\necho usage: redgres [serve, backup] >&2; exit 2\n" >"${W}/old"; chmod +x "${W}/new" "${W}/old"
  prints "automatic backups: OFF" redgres_sync_backup_units "${W}/old"
  [[ -z "$(ls "${W}/units")" && ! -e "${W}/on" ]]
  redgres_sync_backup_units "${W}/new" >/dev/null
  [[ -e "${W}/on" && -f "${W}/units/redgres-backup.timer" ]]
  redgres_sync_backup_units "${W}/old" >/dev/null
  [[ -z "$(ls "${W}/units")" && ! -e "${W}/on" ]]
  redgres_sync_backup_units "${W}/new" >/dev/null
  [[ -e "${W}/on" ]]; rm "${W}/on"
  prints "left OFF" redgres_sync_backup_units "${W}/new"
  [[ ! -e "${W}/on" && -f "${W}/units/redgres-backup.service" ]]'
t 'backups and restores that the console asks for follow the installed version' '
  export REDGRES_SYSTEMD_UNIT_DIR="${W}/units" REDGRES_REDIS_COMPOSE_FILE="${W}/etc/redis-compose.yml" REDGRES_POSTGRES_BIN_ROOT="${W}/pg"
  mkdir -p "${W}/units" "${W}/on" "${W}/var/backup"; echo kept >"${W}/var/backup/kept.json"
  redgres_ensure_restore_account() { :; }
  systemctl() {
    printf "%s\n" "$*" >>"${W}/calls"
    case "$1" in
      is-enabled) [[ -e "${W}/on/$3" ]] ;;
      enable) : >"${W}/on/$2" ;;
      disable) shift; for unit in "$@"; do rm -f "${W}/on/${unit}"; done ;;
      start) [[ ! -e "${W}/broken" || "$2" != redgres-restore.path ]] ;;
    esac
  }
  printf "#!/bin/sh\necho usage: redgres [serve, backup run, backup due, backup restore-job] >&2; exit 2\n" >"${W}/new"
  printf "#!/bin/sh\necho usage: redgres [serve, backup run] >&2; exit 2\n" >"${W}/old"; chmod +x "${W}/new" "${W}/old"
  # Without PostgreSQL and Redis there is nothing to back up.
  redgres_sync_backup_units "${W}/new" >/dev/null; [[ -z "$(ls "${W}/units")" && ! -e "${W}/calls" ]]
  : >"${W}/etc/redis-compose.yml"
  redgres_sync_backup_units "${W}/new" >"${W}/out"; grep -q "in the console: on" "${W}/out"
  [[ "$(ls "${W}/units" | tr "\n" " ")" == "redgres-backup-due.service redgres-backup.path redgres-backup.service redgres-backup.timer redgres-restore.path redgres-restore.service " ]]
  grep -qx "Unit=redgres-backup-due.service" "${W}/units/redgres-backup.timer"
  [[ "$(ls "${W}/on" | tr "\n" " ")" == "redgres-backup.path redgres-backup.timer redgres-restore.path redgres-restore.service " ]]
  # What was cut off is finished with the new version, and nobody waits for that.
  [[ "$(grep -n "^start redgres-restore.path$" "${W}/calls" | cut -d: -f1)" -lt "$(grep -n "^start --no-block redgres-restore.service$" "${W}/calls" | cut -d: -f1)" ]]
  redgres_sync_backup_units "${W}/new" >"${W}/out"; ! grep "in the console: on" "${W}/out" || exit 1
  # The owner turned one off.
  rm "${W}/on/redgres-restore.path"; prints "redgres-restore.path left OFF" redgres_sync_backup_units "${W}/new"
  [[ ! -e "${W}/on/redgres-restore.path" && -e "${W}/on/redgres-backup.path" ]]; : >"${W}/on/redgres-restore.path"
  # One that did not start is not taken for a choice of the owner by the next run.
  : >"${W}/broken"; prints "restores that the console asks for: NOT set up" redgres_sync_backup_units "${W}/new"
  [[ ! -e "${W}/units/redgres-restore.path" && -e "${W}/units/redgres-backup.path" && -e "${W}/units/redgres-backup.timer" ]]
  rm "${W}/broken" "${W}/on/redgres-restore.path"; redgres_sync_backup_units "${W}/new" >/dev/null; [[ -e "${W}/on/redgres-restore.path" ]]
  # An older version keeps its nightly backup, and nothing that would start it for a request.
  : >"${W}/calls"; prints "OFF, because this version does not have them" redgres_sync_backup_units "${W}/old"
  [[ "$(ls "${W}/units" | tr "\n" " ")" == "redgres-backup.service redgres-backup.timer " && "$(ls "${W}/on")" == redgres-backup.timer ]]
  [[ "$(grep "=" "${W}/units/redgres-backup.timer" | grep -v "^Doc" | tr "\n" " ")" == "Description=Daily Redgres backup OnCalendar=*-*-* 02:30:00 RandomizedDelaySec=30min Persistent=true Unit=redgres-backup.service WantedBy=timers.target " ]]
  grep -qx "reset-failed redgres-backup-due.service" "${W}/calls"; ! grep "every night" "${W}/out" || exit 1
  grep -qx "disable --now redgres-backup.path redgres-restore.path" "${W}/calls"; grep -qx "disable --now redgres-restore.service" "${W}/calls"
  [[ "$(cat "${W}/var/backup/kept.json")" == kept ]]
  # systemd would list one that failed for ever.
  [[ "$(sed -n "/^daemon-reload$/,\$p" "${W}/calls" | grep -c "^reset-failed .*redgres-restore.service$")" -eq 1 ]]
  : >"${W}/calls"; redgres_sync_backup_units "${W}/old" >"${W}/out"; ! grep "restore" "${W}/calls" "${W}/out" || exit 1
  # The choice of the owner stays there and holds again with the next version that knows it.
  export REDGRES_VAR_DIR="${W}/var"; : >"${W}/var/backup-schedule.json"
  prints "every night at 02:30, whatever was chosen" redgres_sync_backup_units "${W}/old"
  prints "automatic backups: on" redgres_sync_backup_units "${W}/new"
  # 1.4.0 deletes by its own number of days.
  printf "#!/bin/sh\necho usage: redgres [serve, backup run, backup restore-job] >&2; exit 2\n" >"${W}/1.4"; chmod +x "${W}/1.4"
  export REDGRES_ENV_FILE="${W}/etc/redgres.env"; : >"${REDGRES_ENV_FILE}"
  chosen="${W}/var/backup-schedule.json"
  echo "{\"enabled\":true,\"days\":[\"sun\"],\"time\":\"14:00\",\"keep_days\":30,\"since\":\"2026-12-27T10:00:00Z\"}" >"${chosen}"
  redgres_sync_backup_units "${W}/1.4" >"${W}/out"; grep -q "keeps 7 days with a backup, and not the 30 that were chosen" "${W}/out"; grep -q "write REDGRES_BACKUP_KEEP=30 into" "${W}/out"
  # Not with 1.3, which has a line of its own, nor when nothing is lost.
  redgres_sync_backup_units "${W}/old" >"${W}/out"; ! grep "^old backups" "${W}/out" || exit 1
  echo "REDGRES_BACKUP_KEEP=30" >"${REDGRES_ENV_FILE}"; redgres_sync_backup_units "${W}/1.4" >"${W}/out"; ! grep "^old backups" "${W}/out" || exit 1
  : >"${REDGRES_ENV_FILE}"; echo "{\"keep_days\":08}" >"${chosen}"; redgres_sync_backup_units "${W}/1.4" >"${W}/out"; grep -q "^old backups" "${W}/out"
  # What is in this file is of the web process.
  rm "${chosen}"; ln -s "${W}/new" "${chosen}"; redgres_sync_backup_units "${W}/1.4" >"${W}/out"; ! grep "^old backups" "${W}/out" || exit 1
  rm "${chosen}"; echo "{\"keep_days\":7}" >"${chosen}"; redgres_sync_backup_units "${W}/new" >/dev/null
  [[ -f "${W}/units/redgres-backup-due.service" && -e "${W}/var/backup-schedule.json" ]]
  # Turned off on the server, it stays off, and still gets what the version needs.
  rm "${W}/on/redgres-backup.timer"; prints "automatic backups: left OFF" redgres_sync_backup_units "${W}/new"
  [[ ! -e "${W}/on/redgres-backup.timer" && -f "${W}/units/redgres-backup-due.service" ]]
  redgres_sync_backup_units "${W}/1.4" >"${W}/out"; grep -q "automatic backups: left OFF" "${W}/out"; ! grep "every night" "${W}/out" || exit 1'
t 'units that a power cut has left empty are written and started again' '
  export REDGRES_SYSTEMD_UNIT_DIR="${W}/units" REDGRES_REDIS_COMPOSE_FILE="${W}/etc/redis-compose.yml" REDGRES_POSTGRES_BIN_ROOT="${W}/pg"
  export REDGRES_JOURNALD_CONF_DIR="${W}/journald" REDGRES_SELINUX_ENABLED="${W}/none"
  mkdir -p "${W}/units" "${W}/on"; : >"${W}/etc/redis-compose.yml"
  redgres_ensure_restore_account() { :; }
  # systemd calls an empty unit masked, although its link is still there.
  systemctl() {
    printf "%s\n" "$*" >>"${W}/calls"
    case "$1" in is-enabled) [[ -s "${W}/units/$3" && -e "${W}/on/$3" ]] ;; enable) : >"${W}/on/$2" ;; disable) rm -f "${W}/on/${*: -1}" ;; esac
  }
  printf "#!/bin/sh\necho usage: redgres [backup run, backup due, backup restore-job, backup copies, terminal on, logs serve, logs tidy, care run, access apply] >&2; exit 2\n" >"${W}/new"; chmod +x "${W}/new"
  everything() { redgres_sync_backup_units "${W}/new"; redgres_sync_helper_units "${W}/new"; }
  everything >/dev/null; triggers="$(ls "${W}/on" | grep -v "service$")"; [[ "$(wc -l <<<"${triggers}")" -eq 12 ]] || { echo "${triggers}"; exit 1; }
  for unit in "${W}/units"/*; do : >"${unit}"; done; : >"${W}/calls"
  everything >"${W}/out"; ! grep "left OFF" "${W}/out" || exit 1
  [[ -z "$(find "${W}/units" -empty)" ]]
  for unit in ${triggers}; do grep -qx "start ${unit}" "${W}/calls" || { echo "not started: ${unit}"; exit 1; }; done
  # One that is whole and turned off stays off.
  rm "${W}/on/redgres-backup.timer"; everything >"${W}/out"; [[ "$(grep -c "left OFF" "${W}/out")" -eq 1 && ! -e "${W}/on/redgres-backup.timer" ]]'
t 'a change of version that is cut off leaves a timer that works' '
  export REDGRES_SYSTEMD_UNIT_DIR="${W}/units"; mkdir "${W}/units"; timer="${W}/units/redgres-backup.timer"
  printf "#!/bin/sh\necho usage: redgres [backup run, backup due, backup restore-job] >&2; exit 2\n" >"${W}/new"
  printf "#!/bin/sh\necho usage: redgres [backup run, backup restore-job] >&2; exit 2\n" >"${W}/1.4"
  printf "#!/bin/sh\necho usage: redgres [serve] >&2; exit 2\n" >"${W}/1.0"; chmod +x "${W}/new" "${W}/1.4" "${W}/1.0"
  starts() { [[ "$(sed -n "s/^Unit=//p" "${timer}")" == "$1" && "$(ls -A "${W}/units" | grep -c "timer")" -eq 1 ]]; }
  # A server without backups gets none by this.
  redgres_fit_backup_timer "${W}/new"; redgres_fit_older_backup_timer "${W}/1.4"; [[ -z "$(ls -A "${W}/units")" ]]
  redgres_write_backup_timer "$("${W}/new" help 2>&1 || true)"; starts redgres-backup-due.service; [[ -f "${W}/units/redgres-backup-due.service" ]]
  # To an older version: its timer first, and the unit of the other one stays until that version runs.
  redgres_fit_older_backup_timer "${W}/1.4"; starts redgres-backup.service; [[ -f "${W}/units/redgres-backup-due.service" ]]
  # The newer one comes back.
  redgres_fit_backup_timer "${W}/new"; starts redgres-backup-due.service
  # To a newer one: the nightly timer stays until that version runs.
  redgres_fit_backup_timer "${W}/1.4"; redgres_fit_older_backup_timer "${W}/new"; starts redgres-backup.service
  # The unit comes before the timer that starts it.
  redgres_install_unit() { return 1; }; fails redgres_write_backup_timer "backup run, backup due"; starts redgres-backup.service
  redgres_fit_older_backup_timer "${W}/1.0"; starts redgres-backup.service'
restore_state='
  export REDGRES_BACKUP_STATE_DIR="${W}/var" REDGRES_RESTORE_WAIT_TRIES=1; run="${W}/var/restore.json"
  systemctl() {
    echo "$*" >>"${W}/calls"
    case "$1" in
      is-active) cat "${W}/state"; [[ "$(cat "${W}/state")" == active ]] ;;
      cat) [[ -e "${W}/unit" ]] ;;
      start) [[ ! -e "${W}/ends" ]] || { mv "${W}/ends" "${run}"; echo inactive >"${W}/state"; } ;;
    esac
  }
  : >"${W}/unit"; echo inactive >"${W}/state"; : >"${W}/calls"
'
t 'an update and a rollback wait for no restore, and never begin while one runs' "${restore_state}"'
  redgres_refuse_while_restoring; redgres_finish_restore; [[ ! -s "${W}/calls" ]]
  echo "{\"id\":\"a\",\"started_at\":\"x\"}" >"${run}"
  for state in active activating deactivating; do
    echo "${state}" >"${W}/state"; fails redgres_refuse_while_restoring; said "A restore is running"; said "nothing was changed"; said "sudo /opt/redgres/current/redgres restore"
  done
  # The service also runs for a moment when the server starts.
  echo active >"${W}/state"; echo "{\"started_at\":\"x\",\"ended_at\":\"y\"}" >"${run}"; redgres_refuse_while_restoring
  # The name of a database cannot end a restore.
  echo "{\"started_at\":\"x\",\"database\":\"\\\"ended_at\\\":\"}" >"${run}"; fails redgres_refuse_while_restoring
  # One that failed and has something left to clean up.
  echo "{\"started_at\":\"x\",\"ended_at\":\"y\"}" >"${run}"; mkdir "${run%/*}/private"; : >"${run%/*}/private/journal.json"; fails redgres_refuse_while_restoring
  for f in redgres_update_apply redgres_rollback_apply; do
    body="$(declare -f "${f}")"; lock="${body%%redgres_lock_releases*}"; look="${body%%redgres_refuse_while_restoring*}"; finish="${body%%redgres_finish_restore*}"
    stop="${body%%systemctl stop redgres.service*}"; drop="${body%%redgres_drop_backup_requests*}"; switch="${body%%/usr/bin/ln -sfn*}"
    [[ "${#lock}" -lt "${#look}" && "${#look}" -lt "${#finish}" && "${#finish}" -lt "${#stop}" && "${#stop}" -lt "${#drop}" && "${#drop}" -lt "${#switch}" && "${#switch}" -lt "${#body}" ]] || { echo "${f}"; exit 1; }
  done'
t 'a restore that was cut off is finished before an older version comes, or that is refused' "${restore_state}"'
  open="{\"started_at\":\"x\"}"; done="{\"started_at\":\"x\",\"ended_at\":\"y\"}"
  echo "${open}" >"${run}"; echo "${done}" >"${W}/ends"
  redgres_finish_restore >"${W}/out"; grep -q "finished or cleaned up first" "${W}/out"; grep -qx "start redgres-restore.service" "${W}/calls"
  # It cannot be finished, or takes longer.
  echo "${open}" >"${run}"; fails redgres_finish_restore; said "journalctl -u redgres-restore"; said "nothing was changed"
  echo active >"${W}/state"; fails redgres_finish_restore; said "A restore is running"
  # A version that has no such job left nothing that it could finish.
  rm "${W}/unit"; redgres_finish_restore'
# Everything an update and a rollback do on a server, written down in the order they do it.
steps='
  releases="${W}/releases"; link="${W}/current"; mkdir -p "${releases}/1.5.0" "${W}/from"; ln -s "${releases}/1.5.0" "${link}"
  program() { printf "#!/bin/sh\necho usage: redgres [serve, %s] >&2; exit 2\n" "$2" >"$1/redgres"; chmod +x "$1/redgres"; }
  program "${releases}/1.5.0" "backup run, backup restore-job"
  redgres_opt_releases_dir() { printf "%s" "${releases}"; }; redgres_opt_current_link() { printf "%s" "${link}"; }
  redgres_extract_release_staging() { cp -r "${W}/from/." "$2/"; }
  redgres_locate_extracted_binary() { printf "%s/redgres" "$1"; }; redgres_locate_extracted_version() { printf "%s/VERSION" "$1"; }
  for step in lock_releases refuse_while_restoring env_sane recover_unfinished update_verify_checksum adopt_legacy_vault_secret chmod_opt_layout \
    finish_restore snapshot_rollback_runtime restore_rollback_runtime clear_requests drop_renewal_requests drop_backup_requests fit_older_backup_timer note_unfinished forget_unfinished \
    write_unit_file release_state_folder ensure_domain_secret_env fetch_expert_tools update_expert_tools refresh_domain_packages install_domain_runtime install_bootstrap_ufw_helper \
    ensure_backup_env answers start_triggers sync_backup_units ensure_postgres_extensions sync_helper_units ensure_activity_rights prune_releases prune_release_downloads \
    redis_acl_notice redis_log_limit update_limits update_redis_conf limits_notice update_swap swap_notice redis_network redis_network_notice; do
    eval "redgres_${step}() { echo ${step} \"\$(basename \"\$(readlink \"\${link}\")\")\" >>\"\${W}/calls\"; }"
  done
  docker() { :; }
  systemctl() { echo "$*" >>"${W}/calls"; [[ "$1" != is-active ]]; }
  at() { local line; line="$(grep -nx "$1" "${W}/calls" | head -n1)"; [[ -n "${line}" ]] || { echo "not there: $1" >&2; return 1; }; echo "${line%%:*}"; }
  before() { local first second; first="$(at "$1")"; second="$(at "$2")"; [[ "${first}" -lt "${second}" ]]; }
  # The restore is finished while the console still runs, and its requests go when it cannot
  # write another one, both while the version that knows them is the current one.
  put_in_order() { before "finish_restore 1.5.0" "stop redgres.service"; before "stop redgres.service" "drop_backup_requests 1.5.0"; at "fit_older_backup_timer 1.5.0" >/dev/null; }
  REDGRES_OPT_ROOT=/opt/redgres REDGRES_UNFINISHED=0
'
t 'a release is taken also where /tmp is mounted noexec' '
  # There -x says no to every file, as to one without the right.
  mkdir -p "${W}/flat" "${W}/deep/redgres_1" "${W}/link"; echo program >"${W}/flat/redgres"; echo program >"${W}/deep/redgres_1/redgres"
  [[ "$(redgres_locate_extracted_binary "${W}/flat")" == "${W}/flat/redgres" && "$(redgres_locate_extracted_binary "${W}/deep")" == "${W}/deep/redgres_1/redgres" ]]
  ln -s /bin/sh "${W}/link/redgres"; fails redgres_locate_extracted_binary "${W}/link"; said "release archive is missing redgres binary"'
t 'files are compared without cmp, which a small AlmaLinux does not have' '
  ! grep -nE "(^|[^[:alnum:]_])cmp " "${REPO}"/{install,upgrade,uninstall,install-dev}.sh "${REPO}"/scripts/install-*.sh "${REPO}/deploy/install.sh" "${REPO}"/deploy/lib/*.sh "${REPO}"/deploy/systemd/*.sh | grep -v ":[0-9]*: *#" || exit 1
  echo a >"${W}/one"; echo a >"${W}/two"; echo b >"${W}/three"; : >"${W}/empty"
  redgres_same_file "${W}/one" "${W}/two"; fails redgres_same_file "${W}/one" "${W}/three"; fails redgres_same_file "${W}/one" "${W}/none"
  fails redgres_same_file "${W}/none" "${W}/one"; fails redgres_same_file "${W}/none" "${W}/none"; fails redgres_same_file "${W}/empty" "${W}/none"; [[ ! -s "${W}/fails.out" ]]'
t 'an update that does not fit on the disk changes nothing, and says what is missing' "${steps}"'
  program "${W}/from" "backup run, backup restore-job"; echo 1.5.1 >"${W}/from/VERSION"
  # 3 MB and a bit in two places, and the room that has to stay.
  head -c 3200000 /dev/zero | gzip >"${W}/any.tar.gz"; export TMPDIR="${W}"
  redgres_free_mb() { printf 107; }; fails redgres_update_apply "${W}/any.tar.gz"
  said "The disk is too full for this version of Redgres: ${releases} has 107 MB free, and 108 MB are needed. Nothing was changed"
  [[ "$(readlink "${link}")" == "${releases}/1.5.0" && ! -e "${releases}/1.5.1" && -z "$(find "${W}" -maxdepth 1 -name "redgres-update.*")" ]]
  ! grep "stop redgres.service" "${W}/calls" || exit 1
  # With a temporary folder of its own disk, each of them has to fit there.
  ( /usr/bin/stat() { [[ "$3" == */redgres-update.* ]] && echo 1 || echo 2; }
    redgres_free_mb() { [[ "$1" == */redgres-update.* ]] && printf 4 || printf 104; }; redgres_need_update_room "${W}/any.tar.gz" "${W}/redgres-update.x"
    redgres_free_mb() { [[ "$1" == */redgres-update.* ]] && printf 3 || printf 104; }; fails redgres_need_update_room "${W}/any.tar.gz" "${W}/redgres-update.x"
    said "3 MB free, and 4 MB are needed" )
  redgres_free_mb() { printf 108; }; ( redgres_update_apply "${W}/any.tar.gz" ) >"${W}/out"; [[ "$(readlink "${link}")" == "${releases}/1.5.1" ]]'
t 'an update asks the package servers before the console stops, and only then' "${steps}"'
  program "${W}/from" "backup run, backup restore-job"; echo 1.5.1 >"${W}/from/VERSION"
  eval "$(declare -f redgres_install_domain_runtime | sed "s/echo install_domain_runtime/echo install_domain_runtime_\${REDGRES_SKIP_DOMAIN_PACKAGES}/")"
  ( redgres_update_apply "${W}/any.tar.gz" ) >"${W}/out"
  before "refresh_domain_packages 1.5.0" "stop redgres.service"; before "stop redgres.service" "install_domain_runtime_1 1.5.1"
  # One of the programs is missing, and there is no network.
  ln -sfn "${releases}/1.5.0" "${link}"; rm "${W}/calls"; redgres_refresh_domain_packages() { return 1; }
  fails redgres_update_apply "${W}/any.tar.gz"; said "The console was not stopped"; ! grep "stop redgres.service" "${W}/calls" || exit 1
  [[ "$(readlink "${link}")" == "${releases}/1.5.0" ]]'
t 'an update to a version without restores finishes the last one, and leaves no request' "${steps}"'
  program "${W}/from" "backup run"; echo 1.4.0 >"${W}/from/VERSION"
  ( redgres_update_apply "${W}/any.tar.gz" ) >"${W}/out"; [[ "$(readlink "${link}")" == "${releases}/1.4.0" ]]; put_in_order
  # One that has them does it itself.
  rm "${W}/calls"; program "${W}/from" "backup run, backup restore-job"; echo 1.5.1 >"${W}/from/VERSION"
  ( redgres_update_apply "${W}/any.tar.gz" ) >"${W}/out"; [[ "$(readlink "${link}")" == "${releases}/1.5.1" ]]
  ! grep -E "^(finish_restore|drop_backup_requests)" "${W}/calls" || exit 1
  # After it runs, and before the units that a restore could begin by.
  before "answers 1.5.1" "ensure_postgres_extensions 1.5.1"; before "answers 1.5.1" "ensure_activity_rights 1.5.1"
  # A Redis that a power cut has stopped works again before the new version asks for it.
  before "update_redis_conf 1.5.1" "redis_network 1.5.1"; before "redis_network 1.5.1" "restart redgres.service"'
t 'an update that is ended leaves no file of its last command' '
  mkdir "${W}/staging"; echo half >"${W}/said"; REDGRES_UPDATE_STAGING="${W}/staging" REDGRES_COMMAND_OUTPUT="${W}/said" rc=0
  ( redgres_update_on_exit 130 ) || rc=$?; [[ "${rc}" -eq 130 && ! -e "${W}/staging" && ! -e "${W}/said" ]]'
t 'an update loads pgAdmin and Redis Insight before the console stops' "${steps}"'
  program "${W}/from" "backup run, backup restore-job"; echo 1.5.1 >"${W}/from/VERSION"
  ( redgres_update_apply "${W}/any.tar.gz" ) >"${W}/out"
  before "fetch_expert_tools 1.5.0" "stop redgres.service"; before "stop redgres.service" "update_expert_tools 1.5.1"
  # The swap file comes before both, because they need the most memory.
  before "update_swap 1.5.0" "fetch_expert_tools 1.5.0"; before "answers 1.5.1" "swap_notice 1.5.1"
  # What did not come is not tried again while the console is away.
  rm "${W}/calls"; echo 1.5.4 >"${W}/from/VERSION"
  ( redgres_fetch_expert_tools() { return 1; }; redgres_update_apply "${W}/any.tar.gz" ) >"${W}/out"
  [[ "$(readlink "${link}")" == "${releases}/1.5.4" ]]; ! grep "expert_tools" "${W}/calls" || exit 1
  # They are not the business of an update where the installer did not bring them, and a first
  # installation has no console that could wait.
  [[ -e /etc/redgres/expert-tools-compose.yml ]] || {
    rm "${W}/calls"; echo 1.5.2 >"${W}/from/VERSION"
    ( REDGRES_EXPERT_TOOLS_IF_MANAGED=1 redgres_update_apply "${W}/any.tar.gz" ) >"${W}/out"; ! grep "expert_tools" "${W}/calls" || exit 1; }
  rm "${W}/calls" "${link}"; echo 1.5.3 >"${W}/from/VERSION"
  ( redgres_update_apply "${W}/any.tar.gz" ) >"${W}/out"; ! grep "^fetch_" "${W}/calls" || exit 1; at "update_expert_tools 1.5.3" >/dev/null'
t 'a rollback to a version without restores does the same' "${steps}"'
  mkdir "${releases}/1.4.0"; program "${releases}/1.4.0" "backup run"
  ( redgres_rollback_apply 1.4.0 ) >"${W}/out"; [[ "$(readlink "${link}")" == "${releases}/1.4.0" ]]; put_in_order
  rm "${W}/calls"; ln -sfn "${releases}/1.4.0" "${link}"; ( redgres_rollback_apply 1.5.0 ) >"${W}/out"
  [[ "$(readlink "${link}")" == "${releases}/1.5.0" ]]; ! grep "^drop_backup_requests" "${W}/calls" || exit 1'
t 'an installation does not begin while a restore runs' "${restore_state}"'
  for look in refuse_foreign_postgres refuse_foreign_pgbouncer docker_preflight live_preflight_ports refuse_small_server package_refresh; do eval "redgres_${look}() { echo ${look} >>\"${W}/calls\"; }"; done
  REDGRES_SCREEN=off REDGRES_INSTALL_RESUME=0
  echo "{\"started_at\":\"x\"}" >"${run}"; echo active >"${W}/state"; fails redgres_look_at_server; said "A restore is running"
  ! grep "refuse_\|package_refresh" "${W}/calls" || exit 1
  echo inactive >"${W}/state"; redgres_look_at_server >/dev/null; grep -q "^package_refresh" "${W}/calls"'
t 'an older version finds no request that it would be started for again and again' '
  export REDGRES_VAR_DIR="${W}/var"; systemctl() { echo "$*" >>"${W}/calls"; }
  rm -r "${W}/var/redis"; touch "${W}/var/"{backup.request,restore.request,backup.stop,server-care.request}
  redgres_drop_backup_requests
  [[ "$(ls "${W}/var")" == server-care.request && "$(cat "${W}/calls")" == "stop redgres-backup.path redgres-restore.path" ]]'
t 'the units of backups and restores say what the jobs rely on' '
  units="${REPO}/deploy/systemd"
  for name in backup restore; do
    for line in StartLimitIntervalSec=0 StateDirectory=redgres-backup StateDirectoryMode=0755 LogLevelMax=notice; do
      grep -qx "${line}" "${units}/redgres-${name}.service" || { echo "${name}: ${line}"; exit 1; }
    done
    # A start that is skipped leaves the request, and the path unit tries without end.
    ! grep "^Condition" "${units}/redgres-${name}.service" || exit 1
    grep -qx "Unit=redgres-${name}.service" "${units}/redgres-${name}.path"
    # A job that leaves its request is not started without end.
    grep -qx "TriggerLimitIntervalSec=1min" "${units}/redgres-${name}.path"; grep -qx "TriggerLimitBurst=30" "${units}/redgres-${name}.path"
  done
  for line in TriggerLimitIntervalSec=1min TriggerLimitBurst=30; do grep -qx "${line}" "${units}/redgres-tls-issue.path"; done
  # A backup takes as long as the databases are large, and a restore needs time to take back
  # what it began. Its secrets and the settings of Redis are in /etc/redgres.
  grep -qx "TimeoutStartSec=infinity" "${units}/redgres-backup.service"; grep -qx "TimeoutStopSec=5min" "${units}/redgres-restore.service"
  grep -qx "ReadWritePaths=/var/lib/redgres -/etc/redgres" "${units}/redgres-restore.service"; grep -qx "ReadWritePaths=/var/lib/redgres" "${units}/redgres-backup.service"
  for line in "ExecStart=/opt/redgres/current/redgres backup restore-job" Type=exec KillMode=mixed Restart=on-abnormal OOMPolicy=continue WantedBy=multi-user.target; do
    grep -qx "${line}" "${units}/redgres-restore.service" || { echo "${line}"; exit 1; }
  done
  # Its own stop would wait for the start of the console, and that start for its stop.
  ! grep "^After=.*redgres\.service" "${units}/redgres-restore.service" || exit 1
  # The same walls: what differs is where the restore may write.
  walls() { grep -E "^(Capability|NoNew|Protect|Private|Restrict|Lock|SystemCall)" "$1"; }
  diff <(walls "${units}/redgres-backup.service") <(walls "${units}/redgres-restore.service")'
t 'the root helpers of the console follow the installed version' '
  export REDGRES_SYSTEMD_UNIT_DIR="${W}/units" REDGRES_DOMAIN_UNIT_SRC="${W}/src"
  mkdir -p "${W}/units" "${W}/src" "${W}/on"
  for unit in redgres-terminal.socket redgres-terminal.service redgres-logs.socket redgres-logs@.service; do echo unit >"${W}/src/${unit}"; done
  systemctl() {
    printf "%s\n" "$*" >>"${W}/calls"
    case "$1" in
      is-enabled) [[ -e "${W}/on/$3" ]] ;;
      enable) : >"${W}/on/$2" ;;
      start) [[ ! -e "${W}/broken" ]] && ! { [[ "$2" == redgres-terminal.socket ]] && [[ -e "${W}/old-helper" ]]; } ;;
      stop) rm -f "${W}/old-helper" ;;
      is-active) [[ -e "${W}/old-helper" && "$3" == redgres-terminal.service ]] ;;
      disable) rm -f "${W}/on/$3" ;;
    esac
  }
  export REDGRES_SELF_CGROUP="${W}/cgroup"
  echo "0::/user.slice/session-1.scope" >"${W}/cgroup"
  printf "#!/bin/sh\necho usage: redgres [serve, terminal on, logs serve] >&2; exit 2\n" >"${W}/new"
  printf "#!/bin/sh\necho usage: redgres [serve] >&2; exit 2\n" >"${W}/old"; chmod +x "${W}/new" "${W}/old"
  redgres_sync_helper_units "${W}/old"
  [[ -z "$(ls "${W}/units")" && ! -e "${W}/calls" ]]
  : >"${W}/broken"
  fails redgres_sync_helper_units "${W}/new"
  [[ ! -e "${W}/units/redgres-terminal.socket" && ! -e "${W}/units/redgres-logs.socket" ]]
  rm "${W}/broken"
  redgres_sync_helper_units "${W}/new"
  [[ "$(ls "${W}/units" | wc -l)" -eq 4 && "$(ls "${W}/on" | wc -l)" -eq 2 ]]
  rm "${W}/on/redgres-terminal.socket"
  prints "redgres-terminal: left OFF" redgres_sync_helper_units "${W}/new"
  [[ ! -e "${W}/on/redgres-terminal.socket" && -e "${W}/on/redgres-logs.socket" ]]
  prints "redgres-logs: removed" redgres_sync_helper_units "${W}/old"
  [[ -z "$(ls "${W}/units")" && -z "$(ls "${W}/on")" ]]
  ! grep -Eq "(stop|restart|disable --now|kill).*\.service" "${W}/calls" || exit 1
  # A helper that outlived a rollback keeps systemd from listening for the next one.
  : >"${W}/old-helper"
  prints "redgres-terminal: renewed" redgres_sync_helper_units "${W}/new"
  [[ ! -e "${W}/old-helper" && -e "${W}/units/redgres-terminal.socket" ]]
  grep -qx "stop redgres-terminal.service" "${W}/calls"
  # An update can run in the shell that the helper serves.
  : >"${W}/calls"; : >"${W}/old-helper"
  echo "0::/system.slice/redgres-terminal.service" >"${W}/cgroup"
  prints "over SSH: systemctl stop redgres-terminal.service; systemctl start redgres-terminal.socket" redgres_sync_helper_units "${W}/new"
  [[ -e "${W}/old-helper" && -e "${W}/units/redgres-terminal.socket" ]]
  ! grep -q "^stop" "${W}/calls"'
t 'the helper for copies away from the server follows the version and needs backups' '
  export REDGRES_SYSTEMD_UNIT_DIR="${W}/units" REDGRES_DOMAIN_UNIT_SRC="${W}/src" REDGRES_REDIS_COMPOSE_FILE="${W}/compose.yml" REDGRES_POSTGRES_BIN_ROOT="${W}/pg"
  export REDGRES_SELINUX_ENABLED="${W}/none"
  mkdir -p "${W}/units" "${W}/src" "${W}/on" "${W}/pg/18/bin"
  cp "${REPO}/deploy/systemd"/redgres-copies.{socket,service} "${W}/src/"
  redgres_postgres_programs_present() { :; }
  systemctl() {
    printf "%s\n" "$*" >>"${W}/calls"
    case "$1" in
      is-enabled) [[ -e "${W}/on/$3" ]] ;;
      enable) : >"${W}/on/$2" ;;
      start) [[ ! -e "${W}/broken" && ! -e "${W}/sending" ]] ;;
      stop) rm -f "${W}/sending" ;;
      is-active) [[ -e "${W}/sending" && "$3" == redgres-copies.service ]] ;;
      disable) rm -f "${W}/on/$3" ;;
    esac
  }
  export REDGRES_SELF_CGROUP="${W}/cgroup"; echo "0::/user.slice/session-1.scope" >"${W}/cgroup"
  usage="usage: redgres [backup run, backup copies, backup fetch]"
  redgres_sync_copies_units "${usage}"; [[ -z "$(ls "${W}/units")" ]]   # this server makes no backups
  : >"${W}/compose.yml"
  : >"${W}/broken"; fails redgres_sync_copies_units "${usage}"; rm "${W}/broken"
  [[ ! -e "${W}/units/redgres-copies.socket" ]]
  redgres_sync_copies_units "${usage}"
  [[ "$(ls "${W}/units" | tr "\n" " ")" == "redgres-copies.service redgres-copies.socket " && -e "${W}/on/redgres-copies.socket" ]]
  # Back to a version without copies: one that is on its way may end, and the next update
  # has to stop it, because systemd listens on no socket whose service runs.
  prints "redgres-copies: removed" redgres_sync_copies_units "usage: redgres [backup run]"
  [[ -z "$(ls "${W}/units")" ]]; ! grep -q "^stop" "${W}/calls" || exit 1
  : >"${W}/sending"
  prints "A copy that was under way begins again" redgres_sync_copies_units "${usage}"
  [[ ! -e "${W}/sending" && -e "${W}/units/redgres-copies.socket" ]]
  rm "${W}/on/redgres-copies.socket"
  prints "redgres-copies: left OFF" redgres_sync_copies_units "${usage}"'
t 'the units of the copies say what the helper relies on' '
  units="${REPO}/deploy/systemd"
  for line in ListenStream=/run/redgres-copies.sock SocketUser=root SocketGroup=redgres SocketMode=0660 RemoveOnStop=true; do
    grep -qx "${line}" "${units}/redgres-copies.socket" || { echo "${line}"; exit 1; }
  done
  for line in "ExecStart=/opt/redgres/current/redgres backup copies serve" ConfigurationDirectory=redgres/copies ConfigurationDirectoryMode=0700 \
    StateDirectory=redgres-backup StateDirectoryMode=0755 CapabilityBoundingSet=CAP_DAC_READ_SEARCH ProtectSystem=strict NoNewPrivileges=true Restart=on-failure \
    LogRateLimitIntervalSec=10min LogRateLimitBurst=200; do
    grep -qx "${line}" "${units}/redgres-copies.service" || { echo "${line}"; exit 1; }
  done
  # The backup job itself has not more to do with the network than before.
  ! grep -q "copies" "${units}/redgres-backup.service" || exit 1
  # No User=root and no Requires=, for the reasons in the units beside it.
  ! grep -E "^(User|Requires)=" "${units}/redgres-copies.service"'
t 'the job that opens PostgreSQL runs once after every install, and follows the version' '
  export REDGRES_SYSTEMD_UNIT_DIR="${W}/units" REDGRES_DOMAIN_UNIT_SRC="${REPO}/deploy/systemd" REDGRES_ACCESS_RESULT="${W}/result"
  export REDGRES_SELINUX_ENABLED="${W}/none"
  mkdir -p "${W}/units" "${W}/on"; : >"${W}/calls"
  systemctl() {
    printf "%s\n" "$*" >>"${W}/calls"
    case "$1" in
      is-enabled) [[ -e "${W}/on/$3" ]] ;;
      enable) : >"${W}/on/$2" ;;
      disable) rm -f "${W}/on"/* ;;
      start) [[ ! -e "${W}/broken" ]] ;;
    esac
  }
  redgres_sync_access_units "usage: redgres [serve]"
  [[ -z "$(ls "${W}/units")" && ! -s "${W}/calls" ]]
  redgres_sync_access_units "usage: redgres [serve | access apply]"
  cmp "${W}/units/redgres-access.service" "${REPO}/deploy/systemd/redgres-access.service"
  [[ "$(ls "${W}/units" | wc -l)" -eq 4 ]]
  # A link in place of a request keeps the path unit from starting until the service ran.
  [[ "$(tail -n 6 "${W}/calls")" == "enable redgres-access.timer
start redgres-access.timer
enable redgres-access.service
start redgres-access.service
enable redgres-access.path
start redgres-access.path" ]]
  : >"${W}/broken"
  fails redgres_sync_access_units "usage: redgres [serve | access apply]"
  said "journalctl -u redgres-access"
  # Not taken for a choice of the owner by the next run.
  [[ "$(ls "${W}/on" | wc -l)" -eq 3 ]]
  # An update brings the timer to a server that had only the path unit.
  rm "${W}/broken" "${W}/on/redgres-access.timer" "${W}/units/redgres-access.timer"
  redgres_sync_access_units "usage: redgres [serve | access apply]"
  [[ -e "${W}/on/redgres-access.timer" ]]
  rm "${W}/on/redgres-access.timer"
  prints "redgres-access.timer left OFF" redgres_sync_access_units "usage: redgres [serve | access apply]"
  [[ ! -e "${W}/on/redgres-access.timer" ]]
  rm "${W}/on"/*; : >"${W}/calls"
  prints "redgres-access: left OFF" redgres_sync_access_units "usage: redgres [serve | access apply]"
  ! grep -Eq "^(enable|start)" "${W}/calls" || exit 1
  printf "{\"id\":\"\",\"open\":true}\n" >"${W}/result"
  out="$(redgres_sync_access_units "usage: redgres [serve]")"
  [[ "${out}" == *"removed, because this version does not have it"* && "${out}" == *"stays OPEN"* ]]
  [[ -z "$(ls "${W}/units")" ]]
  grep -qx "disable --now redgres-access.timer redgres-access.path redgres-access.service" "${W}/calls"'
t 'no request of the console gets lost between two runs of the access job' '
  units="${REPO}/deploy/systemd"
  grep -qx "OnSuccess=redgres-access-again.service" "${units}/redgres-access.service"
  # Without it systemd refuses the sixth start within ten seconds.
  grep -qx "StartLimitIntervalSec=0" "${units}/redgres-access.service"
  grep -qx "StartLimitIntervalSec=0" "${units}/redgres-access-again.service"'
t 'the access job looks every hour, and brings its trigger back' '
  units="${REPO}/deploy/systemd"
  grep -qx "Unit=redgres-access.service" "${units}/redgres-access.timer"
  grep -qx "Wants=redgres-access.path" "${units}/redgres-access-again.service"
  # Whatever keeps the path unit from starting would otherwise start the job without end.
  ! grep -q "^OnFailure=" "${units}"/redgres-access*'
t 'a timer brings back every trigger that the web process can end' '
  units="${REPO}/deploy/systemd"
  for path in "${units}"/*.path; do
    grep -Eqx "Wants=(.* )?$(basename "${path}")( .*)?" "${units}"/redgres-{logs-tidy,care,access-again}.service ||
      grep -qx "WantedBy=multi-user.target redgres-logs-tidy.service" "${path}" || { echo "nothing starts $(basename "${path}") again"; exit 1; }
  done
  for name in logs-tidy care access; do grep -qx "OnCalendar=.*" "${units}/redgres-${name}.timer"; done'
t 'a repeated install leaves an open PostgreSQL open, and a closed one closed' '
  export REDGRES_PGBOUNCER_INI="${W}/pgbouncer.ini" REDGRES_PGBOUNCER_USERLIST="${W}/userlist.txt" REDGRES_POSTGRES_PASSFILE="${W}/pass" REDGRES_PGBOUNCER_SKIP_HOST=1
  echo secret >"${W}/pass"
  run() { redgres_write_postgres_listen "${W}/listen.conf"; redgres_configure_fresh_pgbouncer >/dev/null; }
  run
  [[ "$(cat "${W}/listen.conf")" == "listen_addresses = '"'127.0.0.1'"'" ]]
  belongs postgres:postgres "${W}/listen.conf"
  grep -qx "listen_addr = 127.0.0.1" "${W}/pgbouncer.ini"; grep -qx "auth_type = scram-sha-256" "${W}/pgbouncer.ini"
  cp "${W}/pgbouncer.ini" "${W}/closed.ini"
  run; cmp "${W}/pgbouncer.ini" "${W}/closed.ini"
  # As internal/accessjob writes it.
  echo "listen_addresses = '"'*'"'" >"${W}/listen.conf"
  sed -i -e "s|^listen_addr = .*|listen_addr = *|" -e "s|^auth_type = .*|auth_type = hba\nauth_hba_file = /etc/pgbouncer/redgres-hba.conf|" "${W}/pgbouncer.ini"
  cp "${W}/pgbouncer.ini" "${W}/open.ini"
  run
  [[ "$(cat "${W}/listen.conf")" == "listen_addresses = '"'*'"'" ]]
  cmp "${W}/pgbouncer.ini" "${W}/open.ini"'
# --- the limits for many websites (ADR-033) ---
t 'PgBouncer: a new server and an updated one get the same limits' '
  redgres_pgbouncer_counts_clients() { :; }
  has() { local line; for line in "$@"; do [[ "$(grep -cFx -- "${line}" <<<"${new}")" == 1 ]] || { echo "not once: ${line}"; return 1; }; done; }
  old="$(redgres_pgbouncer_ini)"
  new="$(redgres_pgbouncer_fit 200 <<<"${old}")"
  has "max_client_conn = 1000" "max_db_client_connections = 400" "max_user_client_connections = 400" "default_pool_size = 8" "max_db_connections = 9"
  # Not max_db_connections=2: a website with two queries in postgres would keep all others from signing in.
  has "* = host=127.0.0.1 port=5432" "postgres = host=127.0.0.1 port=5432 pool_size=2 max_db_connections=100" "pool_mode = transaction"
  has "listen_backlog = 1024"
  # The own databases of the file come before the section of the settings.
  [[ "$(grep -nE "^(postgres =|\[pgbouncer\]|max_client_conn)" <<<"${new}" | sed "s/^[0-9]*://; s/ .*//" | xargs)" == "postgres [pgbouncer] max_client_conn" ]]
  # Nothing else changed, and never twice, also when PostgreSQL has another number by then.
  [[ "$(diff <(echo "${old}") <(echo "${new}") | grep -c "^<")" == 2 ]]
  [[ "$(redgres_pgbouncer_fit 200 <<<"${new}")" == "${new}" && "$(redgres_pgbouncer_fit 100 <<<"${new}")" == "${new}" ]]
  new="$(redgres_pgbouncer_fit 100 <<<"${old}")"
  has "max_client_conn = 1000" "default_pool_size = 5" "max_db_connections = 6"
  # A PgBouncer before 1.24 does not start with a setting that it does not know.
  redgres_pgbouncer_counts_clients() { return 1; }
  new="$(redgres_pgbouncer_fit 200 <<<"${old}")"; has "max_client_conn = 1000" "max_db_connections = 9"
  [[ "${new}" != *client_connections* ]]'
t 'a server from before 1.6.3 gets places for clients that all come at once' '
  redgres_pgbouncer_counts_clients() { :; }
  new="$(redgres_pgbouncer_ini | redgres_pgbouncer_fit 200)"
  # What 1.6.0 left, with a number of the owner.
  old="$(sed "/^listen_backlog/d; s/^default_pool_size = .*/default_pool_size = 12/" <<<"${new}")"
  got="$(redgres_pgbouncer_fit 200 <<<"${old}")"
  [[ "${got}" == "$(sed "s/^default_pool_size = .*/default_pool_size = 12/" <<<"${new}")" ]]
  # In the section of the settings, where PgBouncer looks for it.
  [[ "$(grep -A1 -x "listen_port = 6432" <<<"${got}" | tail -n 1)" == "listen_backlog = 1024" ]]'
t 'the pools of all websites fit into PostgreSQL' '
  # Connections, kept for the console, for root, and websites that are all busy, some of them with
  # a second user. PgBouncer has two of its own for the passwords.
  for one in "200 10 3 20 20" "100 10 3 17 0"; do
    read -r all console root sites second <<<"${one}"
    ini="$(redgres_pgbouncer_ini | redgres_pgbouncer_fit "${all}")"
    pool="$(sed -n "s/^default_pool_size = //p" <<<"${ini}")" most="$(sed -n "s/^max_db_connections = //p" <<<"${ini}")"
    ((sites * pool + second * (most - pool) + 2 <= all - console - root)) || { echo "${one}: ${pool} ${most}"; exit 1; }
  done'
t 'what the owner changed in PgBouncer stays' '
  redgres_pgbouncer_counts_clients() { :; }
  ini="$(redgres_pgbouncer_ini)"
  new="$(sed "s/^default_pool_size = 20/default_pool_size = 30/" <<<"${ini}" | redgres_pgbouncer_fit 200)"
  grep -qx "default_pool_size = 30" <<<"${new}"; grep -qx "max_client_conn = 1000" <<<"${new}"; ! grep -q "^max_db_connections" <<<"${new}" || exit 1
  new="$(sed "s/^max_client_conn = 200/max_client_conn = 500/" <<<"${ini}" | redgres_pgbouncer_fit 200)"
  grep -qx "max_client_conn = 500" <<<"${new}"; grep -qx "default_pool_size = 8" <<<"${new}"; ! grep -q "^max_db_client_connections" <<<"${new}" || exit 1
  # With both numbers from the owner only the pool for the passwords is new: without it that one
  # could use up the connections that are kept for the console.
  own="$(sed "s/^max_client_conn = 200/max_client_conn=2000/; s/^default_pool_size = 20/default_pool_size = 21/" <<<"${ini}")"
  new="$(redgres_pgbouncer_fit 200 <<<"${own}")"
  [[ "$(diff <(echo "${own}") <(echo "${new}") | grep "^[<>]")" == "> postgres = host=127.0.0.1 port=5432 pool_size=2 max_db_connections=100"$'"'\n'"'"> listen_backlog = 1024" ]]
  [[ "$(redgres_pgbouncer_fit 200 <<<"${new}")" == "${new}" ]]
  # An entry of the owner for that database stays the only one, and so do the places at the door.
  own="$(sed "s/^\* = .*/&\npostgres = host=127.0.0.1 port=5432 pool_size=4/; s/^listen_port = .*/&\nlisten_backlog = 300/" <<<"${own}")"
  [[ "$(redgres_pgbouncer_fit 200 <<<"${own}")" == "${own}" ]]
  # What the owner wrote for every database counts for the passwords as well, except the numbers.
  new="$(sed "s/^\* = .*/* = host=127.0.0.1 port=5432 pool_size=30 connect_query=x max_db_connections=60/" <<<"${ini}" | redgres_pgbouncer_fit 200)"
  grep -qxF "postgres = host=127.0.0.1 port=5432 connect_query=x pool_size=2 max_db_connections=100" <<<"${new}"; ! grep -q "^max_db_connections" <<<"${new}" || exit 1
  own="$(sed "s/^pool_mode = transaction/&\nmax_db_connections = 40/" <<<"${ini}")"
  new="$(redgres_pgbouncer_fit 200 <<<"${own}")"
  [[ "$(grep "^max_db_connections" <<<"${new}")" == "max_db_connections = 40" ]]'
t 'a website that got a larger pool from the owner keeps it' '
  redgres_pgbouncer_counts_clients() { :; }
  ini="$(redgres_pgbouncer_ini)"
  # The limit for all databases would count for this one, too, and leave it 9 connections.
  for own in "/^\* = /ashop = host=127.0.0.1 port=5432 pool_size=40" "/^\* = /ashop=pool_size = 40 host=127.0.0.1" "\$a[users]\nshop = pool_size=40"; do
    new="$(sed "${own}" <<<"${ini}" | redgres_pgbouncer_fit 200)"
    grep -q "^shop.*pool_size *= *40" <<<"${new}"; grep -qx "default_pool_size = 8" <<<"${new}"
    ! grep -q "^max_db_connections" <<<"${new}" || { echo "${own}"; exit 1; }
  done
  # Another line of the owner, and one that does not count, change nothing about it.
  for own in "/^\* = /ashop = host=127.0.0.1 port=5432 min_pool_size=4" "/^\* = /a;shop = host=127.0.0.1 port=5432 pool_size=40"; do
    new="$(sed "${own}" <<<"${ini}" | redgres_pgbouncer_fit 200)"
    grep -qx "max_db_connections = 9" <<<"${new}" || { echo "${own}"; exit 1; }
  done'
t 'a repeated install keeps the settings of the owner in PgBouncer, and adds what is missing' '
  export REDGRES_PGBOUNCER_INI="${W}/pgbouncer.ini" REDGRES_PGBOUNCER_USERLIST="${W}/userlist.txt" REDGRES_POSTGRES_PASSFILE="${W}/pass" REDGRES_PGBOUNCER_SKIP_HOST=1
  echo secret >"${W}/pass"
  redgres_configure_fresh_pgbouncer >/dev/null; cp "${W}/pgbouncer.ini" "${W}/new.ini"
  # The certificate of a domain, a number of the owner, and a setting that older versions did not have.
  sed -i -e "s|^client_tls_cert_file = .*|client_tls_cert_file = /etc/redgres/tls/pg.pem|" -e "s/^default_pool_size = .*/default_pool_size = 12/" -e "/^server_login_retry/d" "${W}/pgbouncer.ini"
  redgres_configure_fresh_pgbouncer >/dev/null
  grep -qx "client_tls_cert_file = /etc/redgres/tls/pg.pem" "${W}/pgbouncer.ini"; grep -qx "default_pool_size = 12" "${W}/pgbouncer.ini"; grep -qx "server_login_retry = 1" "${W}/pgbouncer.ini"
  [[ "$(cut -d= -f1 "${W}/pgbouncer.ini" | sort)" == "$(cut -d= -f1 "${W}/new.ini" | sort)" ]]
  # A file that is not from Redgres is replaced, as before.
  echo "[pgbouncer]" >"${W}/pgbouncer.ini"; redgres_configure_fresh_pgbouncer >/dev/null; cmp "${W}/pgbouncer.ini" "${W}/new.ini"'
t 'the version of PgBouncer decides about a setting that came with 1.24' '
  version() { printf "#!/bin/sh\necho PgBouncer %s\necho libevent 2.1\n" "$1" >"${W}/pgbouncer"; chmod +x "${W}/pgbouncer"; }
  export REDGRES_PGBOUNCER_BIN="${W}/pgbouncer"
  for one in 1.24.0 1.26.2 2.0.0; do version "${one}"; redgres_pgbouncer_counts_clients || { echo "${one}"; exit 1; }; done
  for one in 1.16.1 1.23.1 0.99 unknown; do version "${one}"; fails redgres_pgbouncer_counts_clients || { echo "${one}"; exit 1; }; done'
# In a cluster that began with PostgreSQL 14 or older a project may put functions into this database.
t 'no question to PostgreSQL as its administrator finds a function of a project' '
  cd "${REPO}/deploy"
  lines="$(cat lib/*.sh | tr -d "\r" | sed -e ":a" -e "/\\\\$/{N;s/\\\\\n//;ba" -e "}" | grep -F "/usr/bin/psql ")"
  [[ "$(wc -l <<<"${lines}")" -ge 4 ]] || { echo "found: ${lines}"; exit 1; }
  # The database pgbouncer is no PostgreSQL. PgBouncer answers there itself.
  ! grep -vF -e "search_path=pg_catalog" -e "-d pgbouncer " <<<"${lines}"'
limits='
  export REDGRES_POSTGRES_CONF_ROOT="${W}/pgconf" REDGRES_MEMINFO="${W}/meminfo" REDGRES_SYSTEMD_UNIT_DIR="${W}/units" REDGRES_ACCESS_LOCK_DIR="${W}/lock" REDGRES_PGBOUNCER_INI="${W}/pgbouncer.ini"
  file="${W}/pgconf/18/main/conf.d/redgres-limits.conf"; mkdir -p "${file%/*}" "${W}/units" "${W}/pg"
  [[ "${accounts}" -eq 0 || "${EUID}" -ne 0 ]] || chown -R postgres:postgres "${W}/pgconf"
  memory() { echo "MemTotal: $1 kB" >"${W}/meminfo"; }
  redgres_postgres_datadir() { echo "${W}"; }
  redgres_pgbouncer_counts_clients() { :; }
  redgres_pgbouncer_lookup() { echo "lookup $1" >>"${W}/calls"; }
  redgres_run_as() { shift; "$@"; }
  pg_free="max_connections reserved_connections idle_in_transaction_session_timeout temp_file_limit" pg_wrong=0 pg_waits="" pg_member=f pg_major=18
  redgres_postgres_ask() {
    case "$1" in
      *server_version_num*) echo "${pg_major}" ;;
      *"source = '"'default'"'"*) echo "${pg_free}" ;;
      *"count(*) FILTER"*) [[ "$1" == *"${file}"* ]] || exit 9; echo "${pg_wrong}" ;;
      *pg_has_role*) echo "${pg_member}" ;;
      GRANT*) echo grant >>"${W}/calls" ;;
      *"name = '"'max_connections'"'"*) sed -n "s/^max_connections = //p" "${file}" | grep . || echo 100 ;;
      *pg_reload_conf*) echo reload >>"${W}/calls"; echo t ;;
      *string_agg*) echo "${pg_waits}" ;;
      *) echo "asked: $1"; exit 9 ;;
    esac
  }
  memory 8000000
'
t 'PostgreSQL gets its limits by the memory of the server' "${limits}"'
  conf() { redgres_memory_share; redgres_postgres_limits_conf 18 "${pg_free}" | grep -v "^#" | xargs; }
  size="$(redgres_temp_file_limit 18)"; [[ "${size}" =~ ^[1-9][0-9]*$ ]]
  rest="reserved_connections = 10 idle_in_transaction_session_timeout = 10min temp_file_limit = ${size}GB"
  for kb in 3500000 4000000 16000000; do memory "${kb}"; [[ "$(conf)" == "max_connections = 200 ${rest}" ]] || { conf; exit 1; }; done
  # What the kernel counts on servers with 1 and 2 GB.
  for kb in 950000 2000000 3499999; do memory "${kb}"; [[ "$(conf)" == "${rest}" ]] || { conf; exit 1; }; done
  # What the owner chose is not in the file.
  memory 8000000; pg_free="reserved_connections"; [[ "$(conf)" == "reserved_connections = 10" ]]'
t 'the limits of PostgreSQL are written once' "${limits}"'
  redgres_postgres_limits 18 >/dev/null; belongs postgres:postgres "${file}"; [[ "$(stat -c %a "${file}")" == 644 ]]
  echo "max_connections = 300" >"${file}"; redgres_postgres_limits 18; [[ "$(cat "${file}")" == "max_connections = 300" ]]
  # Also an empty one, which is how somebody who wants none of them says so.
  : >"${file}"; redgres_postgres_limits 18; [[ ! -s "${file}" ]]'
t 'without a choice left, or with another PostgreSQL, there is no file' "${limits}"'
  pg_free=""; redgres_postgres_limits 18; [[ ! -e "${file}" ]]
  pg_free="temp_file_limit" pg_major=17; fails redgres_postgres_limits 18; [[ ! -e "${file}" ]]'
t 'a file that PostgreSQL does not take is gone again' "${limits}"'
  pg_wrong=1; fails redgres_postgres_limits 18; [[ ! -e "${file}" && -d "${file%/*}" ]]'
t 'an update brings the limits, asks for no restart, and does nothing twice' "${limits}"'
  printf "%s\n" postgres_cluster=18/main pgbouncer=1 >"${W}/etc/tls-targets"
  redgres_pgbouncer_ini >"${W}/pgbouncer.ini"; chmod 640 "${W}/pgbouncer.ini"
  systemctl() { echo "systemctl $*" >>"${W}/calls"; [[ "$1" != show ]] || echo 0; }
  redgres_update_limits >/dev/null
  grep -qx "max_connections = 200" "${file}"; grep -qx "default_pool_size = 8" "${W}/pgbouncer.ini"; [[ "$(stat -c %a "${W}/pgbouncer.ini")" == 640 ]]
  [[ "$(grep -v "^systemctl show\|is-active" "${W}/calls" | xargs)" == "systemctl daemon-reload grant reload systemctl reload pgbouncer.service lookup ${W}/pgbouncer.ini" ]] || { cat "${W}/calls"; exit 1; }
  grep -qx "LimitNOFILE=8192" "${W}/units/pgbouncer.service.d/redgres.conf"
  grep -qx "Restart=on-failure" "${W}/units/postgresql@18-main.service.d/redgres.conf"
  cp "${file}" "${W}/one.conf"; cp "${W}/pgbouncer.ini" "${W}/one.ini"; rm "${W}/calls"; pg_member=t
  redgres_update_limits >"${W}/out"; cmp "${file}" "${W}/one.conf"; cmp "${W}/pgbouncer.ini" "${W}/one.ini"; [[ ! -s "${W}/out" ]]
  ! grep -q "grant\|restart" "${W}/calls"'
t 'when PgBouncer did not read its new limits, the next run asks it again' "${limits}"'
  printf "%s\n" postgres_cluster=18/main pgbouncer=1 >"${W}/etc/tls-targets"
  redgres_pgbouncer_ini >"${W}/pgbouncer.ini"; : >"${W}/refuses"
  systemctl() { echo "systemctl $*" >>"${W}/calls"; case "$1" in show) echo 0 ;; reload) [[ ! -e "${W}/refuses" ]] ;; esac; }
  fails redgres_update_limits; grep -qx "default_pool_size = 8" "${W}/pgbouncer.ini"
  rm "${W}/refuses" "${W}/calls"
  redgres_update_limits >/dev/null; grep -qx "systemctl reload pgbouncer.service" "${W}/calls"'
t 'a file of PgBouncer that a power cut has left empty is written anew' "${limits}"'
  systemctl() { echo "systemctl $*" >>"${W}/calls"; [[ "$1" != show ]] || echo 0; }
  printf "%s\n" postgres_cluster=18/main pgbouncer=1 >"${W}/etc/tls-targets"; export REDGRES_ACCESS_RESULT="${W}/access"
  redgres_pgbouncer_ini | redgres_pgbouncer_fit 200 >"${W}/fresh.ini"
  empty() { : >"${W}/pgbouncer.ini"; chmod 640 "${W}/pgbouncer.ini"; : >"${W}/calls"; redgres_update_limits >"${W}/out"; }
  empty; cmp "${W}/pgbouncer.ini" "${W}/fresh.ini"; [[ "$(stat -c %a "${W}/pgbouncer.ini")" == 640 ]]; grep -q "was empty" "${W}/out"; grep -qxF "lookup ${W}/pgbouncer.ini" "${W}/calls"
  # It does not run, so there is nothing that could read the file again.
  grep -qx "systemctl restart pgbouncer.service" "${W}/calls"; ! grep "reload pgbouncer" "${W}/calls" || exit 1
  redgres_update_limits >"${W}/out"; [[ ! -s "${W}/out" ]]
  # The certificate of the domain, and open to other computers: as it was.
  echo x | tee "${W}/redgres-fullchain.pem" "${W}/redgres-privkey.pem" "${W}/redgres-hba.conf" >/dev/null; echo "{\"open\":true}" >"${W}/access"; empty
  for line in "client_tls_cert_file = ${W}/redgres-fullchain.pem" "client_tls_key_file = ${W}/redgres-privkey.pem" "listen_addr = *" "auth_type = hba" "auth_hba_file = /etc/pgbouncer/redgres-hba.conf"; do
    grep -qxF "${line}" "${W}/pgbouncer.ini" || { echo "not there: ${line}"; exit 1; }
  done
  # The rules of a server that is closed do not open it.
  echo "{\"open\":false}" >"${W}/access"; empty; grep -qx "listen_addr = 127.0.0.1" "${W}/pgbouncer.ini"
  # Not the PgBouncer of Redgres.
  echo postgres_cluster=18/main >"${W}/etc/tls-targets"; empty; [[ ! -s "${W}/pgbouncer.ini" ]]'
t 'an update leaves alone what is not from Redgres' "${limits}"'
  systemctl() { echo "systemctl $*" >>"${W}/calls"; [[ "$1" != show ]] || echo 0; }
  # Without the databases of the installer.
  redgres_update_limits; [[ ! -e "${W}/calls" && ! -e "${file}" ]]
  # A PgBouncer that somebody else set up, and none.
  echo postgres_cluster=18/main >"${W}/etc/tls-targets"; printf "[pgbouncer]\nmax_client_conn = 200\n" >"${W}/pgbouncer.ini"; cp "${W}/pgbouncer.ini" "${W}/one.ini"
  redgres_update_limits >/dev/null; cmp "${W}/pgbouncer.ini" "${W}/one.ini"; [[ -e "${file}" && ! -e "${W}/units/pgbouncer.service.d" ]]
  echo pgbouncer=1 >>"${W}/etc/tls-targets"; redgres_update_limits >/dev/null; cmp "${W}/pgbouncer.ini" "${W}/one.ini"'
lookup="${limits}"'
  source "${REPO}/deploy/lib/limits.sh"; redgres_pgbouncer_counts_clients() { :; }
  hba="${W}/pg/pg_hba.conf"; printf "%s\n" "local all postgres peer" "local all all peer" "host all all 127.0.0.1/32 scram-sha-256" >"${hba}"; chmod 640 "${hba}"; cp "${hba}" "${W}/old.hba"
  redgres_pgbouncer_ini | redgres_pgbouncer_fit 200 >"${W}/pgbouncer.ini"; cp "${W}/pgbouncer.ini" "${W}/old.ini"
  redgres_folder_account() { echo "${hba_account:-postgres}"; }; runs=1
  systemctl() { echo "systemctl $*" >>"${W}/calls"; case "$1" in show) echo 0 ;; is-active) [[ "${runs}" == 1 ]] ;; esac; }
  redgres_postgres_ask() { case "$1" in "SHOW hba_file") echo "${hba}" ;; *pg_reload_conf*) cp "${hba}" "${W}/loaded.hba"; echo t ;; *) exit 9 ;; esac; }
  # The first line that fits decides. PgBouncer reads its file when it is told to.
  redgres_admin_signs_in() {
    echo "in $*" >>"${W}/calls"
    [[ "$(grep -m1 -E "^local (all|postgres) (all|redgres_admin) " "${W}/loaded.hba")" == *" scram-sha-256" && "${broken:-}" != "$2" ]] || return 1
    [[ "$2 $3" == "5432 postgres" || "$2 $3" == "6432 redgres-lookup" ]]
  }
  cp "${hba}" "${W}/loaded.hba"; /usr/bin/sleep() { :; }
'
t 'PgBouncer asks for passwords where nobody else can answer' "${lookup}"'
  redgres_pgbouncer_lookup "${W}/pgbouncer.ini" >"${W}/out"; grep -q "over the socket, where" "${W}/out"
  grep -qx "auth_dbname = redgres-lookup" "${W}/pgbouncer.ini"; grep -qx "redgres-lookup = host=/var/run/postgresql port=5432 dbname=postgres pool_size=2 max_db_connections=100" "${W}/pgbouncer.ini"
  # In the section of the databases, and nothing else changed.
  [[ "$(sed -n "/^\[pgbouncer\]/q; s/^\(redgres-lookup\) .*/\1/p" "${W}/pgbouncer.ini")" == redgres-lookup && "$(diff "${W}/old.ini" "${W}/pgbouncer.ini" | grep -c "^<")" == 1 ]]
  [[ "$(sed 1,2d "${hba}")" == "$(cat "${W}/old.hba")" && "$(stat -c %a "${hba}")" == 640 && "$(sed -n 2p "${hba}")" == "local postgres redgres_admin scram-sha-256" ]]
  # PostgreSQL first: PgBouncer is told when it can get in there.
  [[ "$(grep -n "in /var/run/postgresql 5432 postgres" "${W}/calls" | tail -n1 | cut -d: -f1)" -lt "$(grep -n "systemctl reload" "${W}/calls" | head -n1 | cut -d: -f1)" ]]
  cp "${W}/pgbouncer.ini" "${W}/one.ini"; cp "${hba}" "${W}/one.hba"; rm "${W}/calls"
  redgres_pgbouncer_lookup "${W}/pgbouncer.ini" >"${W}/out"; [[ ! -s "${W}/out" && ! -e "${W}/calls" ]]; cmp "${W}/pgbouncer.ini" "${W}/one.ini"
  # The file of an older version comes back, and the line in the other one is still there.
  cp "${W}/old.ini" "${W}/pgbouncer.ini"; redgres_pgbouncer_lookup "${W}/pgbouncer.ini" >/dev/null; cmp "${W}/pgbouncer.ini" "${W}/one.ini"; cmp "${hba}" "${W}/one.hba"
  # A later installation changes nothing about it.
  [[ "$(redgres_pgbouncer_complete "$(redgres_pgbouncer_ini)" <"${W}/one.ini" | redgres_pgbouncer_fit 200)" == "$(cat "${W}/one.ini")" ]]
  runs=0; cp "${W}/old.ini" "${W}/pgbouncer.ini"; redgres_pgbouncer_lookup "${W}/pgbouncer.ini" >/dev/null; cmp "${W}/pgbouncer.ini" "${W}/one.ini"'
t 'when PgBouncer cannot get in over the socket, everything stays as it was' "${lookup}"'
  same() { cmp "${W}/pgbouncer.ini" "${W}/old.ini"; cmp "${hba}" "${W}/$1.hba"; grep -q "over the socket of PostgreSQL: NOT set up" "${W}/out"; }
  for broken in 5432 6432; do
    cp "${W}/old.hba" "${hba}"; cp "${hba}" "${W}/loaded.hba"; redgres_pgbouncer_lookup "${W}/pgbouncer.ini" >"${W}/out"
    # The line of PostgreSQL does no harm, and the next run finds it.
    if [[ "${broken}" == 5432 ]]; then same old; cmp "${W}/loaded.hba" "${W}/old.hba"; else same loaded; fi
    [[ "$(grep -c "systemctl reload" "${W}/calls" || true)" == "$((broken == 5432 ? 0 : 2))" ]]; rm "${W}/calls"
  done
  # Root writes only what PostgreSQL could write itself.
  broken="" hba_account=root; cp "${W}/old.hba" "${hba}"; cp "${hba}" "${W}/loaded.hba"; redgres_pgbouncer_lookup "${W}/pgbouncer.ini" >"${W}/out"; same old'
t 'a PgBouncer that leads elsewhere on purpose keeps its sign-in' '
  ini="$(redgres_pgbouncer_ini | redgres_pgbouncer_fit 200)"; stays() { [[ "$(redgres_pgbouncer_by_socket <<<"$1")" == "$1" ]] || { echo "changed: $2"; exit 1; }; }
  stays "$(sed "s/^\* = .*/* = host=10.0.0.5 port=5432/" <<<"${ini}")" "every database on another server"
  stays "$(sed "s/^\* = .*/* = host=127.0.0.1 port=54321/" <<<"${ini}")" "another port"
  stays "$(sed "s/^postgres = .*/postgres = host=10.0.0.5 port=5432/" <<<"${ini}")" "this database on another server"
  stays "$(sed "s/^auth_user = .*/auth_user = someone/" <<<"${ini}")" "another role"
  stays "$(sed "s/^auth_dbname = .*/auth_dbname = passwords/" <<<"${ini}")" "another database"
  [[ "$(sed "/^postgres = /d; s/^\* = .*/* = host=127.0.0.1 port=5432 pool_size=30/" <<<"${ini}" | redgres_pgbouncer_by_socket)" == *"auth_dbname = redgres-lookup"* ]]'
t 'PostgreSQL comes back where its package leaves it down' "${limits}"'
  # The unit of AlmaLinux restarts it, but only ten times within two minutes.
  redgres_rhel_restore_labels() { [[ -s "$1/redgres.conf" ]] && echo "${1##*/}" >"${W}/label"; }
  REDGRES_OS_FAMILY=rhel; redgres_postgres_comes_back 18; [[ "$(cat "${W}/label")" == postgresql-18.service.d ]]
  [[ "$(ls "${W}/units")" == postgresql-18.service.d && "$(grep -v "^#" "${W}/units/postgresql-18.service.d/redgres.conf" | xargs)" == "[Unit] StartLimitIntervalSec=0 [Service] OOMPolicy=continue" ]]
  REDGRES_OS_FAMILY=debian; redgres_postgres_comes_back 18
  [[ "$(grep -v "^#" "${W}/units/postgresql@18-main.service.d/redgres.conf" | xargs)" == "[Service] Restart=on-failure RestartSec=30s RestartForceExitStatus=1 2 3 SIGABRT SIGBUS SIGFPE SIGILL SIGKILL SIGSEGV RestartPreventExitStatus=0 OOMPolicy=continue" ]]'
t 'the end of an update names the settings that wait for a restart' "${limits}"'
  echo postgres_cluster=18/main >"${W}/etc/tls-targets"
  [[ -z "$(redgres_limits_notice)" ]]
  pg_waits="max_connections, reserved_connections"
  text="$(redgres_limits_notice)"; [[ "${text}" == "NOTICE: some settings of PostgreSQL count from its next restart: ${pg_waits}."* && "${text}" == *"systemctl restart postgresql@18-main.service" ]]
  rm "${W}/etc/tls-targets"; [[ -z "$(redgres_limits_notice)" ]]'
t 'the end of an update says when PgBouncer waits for a restart, and only then' "${limits}"'
  printf "%s\n" postgres_cluster=18/main pgbouncer=1 >"${W}/etc/tls-targets"; backlog=128
  redgres_pgbouncer_config() { printf "%s\n" "admin_users|redgres_admin||yes" "listen_addr|*||no" "listen_backlog|${backlog}|128|no" "listen_port|6432|6432|no"; }
  redgres_pgbouncer_ini | redgres_pgbouncer_fit 200 >"${W}/pgbouncer.ini"
  text="$(redgres_limits_notice)"; [[ "${text}" == "NOTICE: PgBouncer has room for 1024 clients that connect at the same moment from its next restart, and for 128 until then."* && "${text}" == *"systemctl restart pgbouncer.service" ]]
  # PostgreSQL too, or it does not answer.
  pg_waits=max_connections; [[ "$(redgres_limits_notice | grep -c "^NOTICE: ")" == 2 ]]
  ( redgres_postgres_ask() { return 1; }; [[ "$(redgres_limits_notice)" == "${text}" ]] ); pg_waits=""
  backlog=1024; [[ -z "$(redgres_limits_notice)" ]]
  # A number of the owner, none at all, a PgBouncer that does not answer, and a server without one.
  sed -i "s/^listen_backlog = .*/listen_backlog=300/" "${W}/pgbouncer.ini"; [[ "$(redgres_limits_notice)" == "NOTICE: PgBouncer has room for 300 "*" 1024 until then."* ]]
  sed -i /^listen_backlog/d "${W}/pgbouncer.ini"; [[ -z "$(redgres_limits_notice)" ]]
  redgres_pgbouncer_ini | redgres_pgbouncer_fit 200 >"${W}/pgbouncer.ini"; backlog=128
  ( redgres_pgbouncer_config() { return 1; }; [[ -z "$(redgres_limits_notice)" ]] )
  echo postgres_cluster=18/main >"${W}/etc/tls-targets"; [[ -z "$(redgres_limits_notice)" ]]'
t 'the job for extensions knows the numbers that wait for a restart' '
  job="${REPO}/internal/carejob/extension_database.go"
  if [[ -d "${REPO}/internal" ]]; then
    REDGRES_MEMORY_KB=8000000
    redgres_temp_file_limit() { echo 1; }
    for name in max_connections reserved_connections; do
      value="$(redgres_postgres_limits_conf 18 "${name}" | sed -n "s/^${name} = //p")"
      grep -qF "('"'\${name}', '\${value}'"')" "${job}" || { echo "${name} ${value}"; exit 1; }
    done
    grep -qx "const limitsFile = \"redgres-limits.conf\"" "${job}"
  fi'
# --- the swap file of a server with little memory (ADR-036) ---
# A server without swap, and a systemd that turns the file on.
swap='
  export REDGRES_PROC_SWAPS="${W}/swaps" REDGRES_FSTAB="${W}/fstab"
  room=50000 refused="" unit="${W}/units/${REDGRES_SWAP_UNIT}"
  mkdir "${W}/units"
  memory() { echo "MemTotal: $1 kB" >"${REDGRES_MEMINFO}"; }; memory 954368
  echo "Filename Type Size Used Priority" >"${REDGRES_PROC_SWAPS}"; echo "UUID=1 / ext4 defaults 0 1" >"${REDGRES_FSTAB}"
  redgres_free_mb() { printf "%s" "${room}"; }
  systemd-detect-virt() { return 1; }
  systemctl() {
    echo "$*" >>"${W}/calls"
    case "$1" in
      start) [[ -z "${refused}" ]] || return 1; redgres_swap_is_on || echo "${REDGRES_SWAP_FILE} file 1048572 0 -2" >>"${REDGRES_PROC_SWAPS}" ;;
      disable) sed -i "\#^${REDGRES_SWAP_FILE} #d" "${REDGRES_PROC_SWAPS}" ;;
    esac
  }
  restart() { echo "Filename Type Size Used Priority" >"${REDGRES_PROC_SWAPS}"; [[ ! -e "${unit}" ]] || systemctl start "${REDGRES_SWAP_UNIT}"; }
  nothing() { [[ ! -e "${REDGRES_SWAP_FILE}" && -z "$(ls "${W}/units")" ]]; }
  record() { [[ "$(redgres_manifest_get swap || true)" == "$1" ]] || { echo "recorded: $(redgres_manifest_get swap)"; return 1; }; }
  # What redgres_swap_plan says, without its "This server has little memory and no swap".
  plan() { redgres_swap_plan && echo yes || echo no; echo "${REDGRES_SWAP_SAYS#This server has little memory and no swap}"; }
'
t 'a server with little memory and no swap gets a swap file' "${swap}"'
  redgres_make_swap >"${W}/out"
  [[ "$(stat -c "%a %s" "${REDGRES_SWAP_FILE}")" == "600 1073741824" ]]; record made
  [[ "$(head -c 4096 "${REDGRES_SWAP_FILE}" | tail -c 10)" == SWAPSPACE2 ]]
  [[ "$(grep -v "^#" "${unit}" | xargs)" == "[Unit] Description=Swap file of Redgres After=systemd-remount-fs.service [Swap] What=${REDGRES_SWAP_FILE} [Install] WantedBy=swap.target" ]]
  [[ "$(stat -c %a "${unit}")" == 644 && "$(xargs <"${W}/calls")" == "daemon-reload enable ${REDGRES_SWAP_UNIT} start ${REDGRES_SWAP_UNIT}" ]]
  [[ "$(cat "${W}/out")" == *"swap file: ${REDGRES_SWAP_FILE}, 1 GB, on now and after each restart" ]]
  # Not again, also when the owner removed it.
  rm "${W}/calls" "${unit}" "${REDGRES_SWAP_FILE}"; restart
  redgres_make_swap; redgres_update_swap; nothing; [[ ! -e "${W}/calls" && -z "$(redgres_swap_notice)" ]]; record made'
t 'who gets one: less than 4 GB of memory' "${swap}"'
  for kb in 954368 1966080 3400000; do memory "${kb}"; [[ "$(plan)" == "yes"*"so it gets a swap file of 1 GB for short peaks: ${REDGRES_SWAP_FILE}." ]]; done
  # What Linux counts on servers that are sold with 4 GB.
  for kb in 3644416 3910656 8000000 nothing; do memory "${kb}"; [[ "$(plan)" == no ]]; done
  redgres_make_swap; nothing; record ""'
t 'the swap of the owner is enough, also one that is turned off' "${swap}"'
  for mine in "/swapfile file 1048572 0 -2" "/dev/zram0 partition 1048572 0 100" "/dev/dm-1 partition 1048572 0 -2"; do
    echo "${mine}" >>"${REDGRES_PROC_SWAPS}"; [[ "$(plan)" == no ]]; sed -i 2d "${REDGRES_PROC_SWAPS}"
  done
  echo "#/dev/sdb none swap sw 0 0" >>"${REDGRES_FSTAB}"; [[ "$(plan)" == yes* ]]
  echo "/dev/sdb none swap sw 0 0" >>"${REDGRES_FSTAB}"; [[ "$(plan)" == no ]]
  redgres_make_swap; nothing; [[ ! -e "${W}/calls" ]]; record preexisting
  # Gone some day: that was not ours to replace.
  echo >"${REDGRES_FSTAB}"; [[ "$(plan)" == no ]]; redgres_make_swap; nothing'
t 'swap that the next restart ends is enough until then' "${swap}"'
  # As install-dev.sh asked for it, or anybody by hand: nothing turns it on again.
  redgres_manifest_set postgres_cluster 18/main; echo "/swapfile file 2097148 0 -2" >>"${REDGRES_PROC_SWAPS}"
  redgres_make_swap; redgres_update_swap; nothing; record ""; [[ ! -e "${W}/calls" ]]
  restart; redgres_update_swap >/dev/null; record made; redgres_swap_is_on'
t 'a container and a full disk get none, and hear why' "${swap}"'
  room=5023; [[ "$(plan)" == no*". It gets no swap file, because ${W} has 5023 MB free, and 5024 MB are needed for that." ]]
  room=; [[ "$(plan)" == no*" has ? MB free"* ]]
  room=5024; [[ "$(plan)" == yes* ]]
  # What an uninstall left there is no reason against it, because it goes first.
  room=4000; fallocate -l 1GiB "${REDGRES_SWAP_FILE}"; [[ "$(plan)" == yes* ]]
  room=3999; [[ "$(plan)" == no*"has 5023 MB free"* ]]; rm "${REDGRES_SWAP_FILE}"; [[ "$(plan)" == no*"has 3999 MB free"* ]]
  systemd-detect-virt() { [[ "$*" == "-c -q" ]]; }
  [[ "$(plan)" == no*"because it is a container"* ]]
  # Both can change, so nothing is written down.
  redgres_make_swap; nothing; [[ ! -e "${W}/calls" ]]; record ""'
t 'a disk that Linux takes no swap file from is no failure' "${swap}"'
  refused=1; redgres_make_swap >"${W}/out"
  nothing; record refused; [[ "$(wc -l <"${W}/out")" == 1 && -z "$(redgres_manifest_get swap_notice || true)" ]]
  grep -q "no swap file: Linux takes none from the disk of ${W} (" "${W}/out"
  rm "${W}/calls"; redgres_make_swap; [[ ! -e "${W}/calls" ]]
  # Also when the file itself does not go away.
  rm "${REDGRES_INSTALL_STATE_DIR}/manifest"; mkdir -p "${REDGRES_SWAP_FILE}/x"; redgres_make_swap >"${W}/out" 2>&1; record refused'
t 'a swap file that is on and has no unit gets one again' "${swap}"'
  # What an uninstall leaves when the memory is too full to turn it off.
  redgres_make_swap >/dev/null; rm "${unit}" "${W}/calls" "${REDGRES_INSTALL_STATE_DIR}/manifest"; echo keep >"${REDGRES_SWAP_FILE}"
  redgres_make_swap; record made
  [[ "$(xargs <"${W}/calls")" == "daemon-reload enable ${REDGRES_SWAP_UNIT} start ${REDGRES_SWAP_UNIT}" ]]
  # The one that is in use stays, and is there after the next restart.
  [[ "$(<"${REDGRES_SWAP_FILE}")" == keep ]]; restart; redgres_swap_is_on
  # Without the unit it is not called made, so the next run tries it again.
  rm "${unit}" "${REDGRES_INSTALL_STATE_DIR}/manifest"
  ( redgres_enable_start() { return 1; }; redgres_make_swap ); record ""; redgres_swap_is_on; [[ -e "${REDGRES_SWAP_FILE}" ]]
  redgres_make_swap; record made
  # Linux names it without the link that /var/lib is on some servers.
  rm "${REDGRES_INSTALL_STATE_DIR}/manifest"; ln -s "${W}" "${W}/link"; REDGRES_SWAP_FILE="${W}/link/redgres.swap"
  redgres_make_swap; record made; [[ "$(<"${W}/redgres.swap")" == keep ]]'
t 'a swap file that nobody uses does not stay when there is no new one' "${swap}"'
  gone() { echo old >"${REDGRES_SWAP_FILE}"; redgres_make_swap >"${W}/out"; nothing; record ""; [[ ! -s "${W}/out" ]]; }
  memory 8000000; gone
  memory 954368; room=100; gone
  room=50000; echo "/swapfile file 1048572 0 -2" >>"${REDGRES_PROC_SWAPS}"; gone'
t 'a run that was cut off leaves no half of it' "${swap}"'
  # Before systemd had it.
  echo half >"${REDGRES_SWAP_FILE}"; redgres_make_swap >/dev/null
  [[ "$(stat -c %s "${REDGRES_SWAP_FILE}")" == 1073741824 ]]; record made
  # Right before it was written down.
  rm "${REDGRES_INSTALL_STATE_DIR}/manifest"; redgres_make_swap; [[ -e "${unit}" ]]; record made; redgres_swap_is_on'
t 'an update brings it once, to a server that the installer made' "${swap}"'
  # The application alone, beside programs of somebody else.
  redgres_update_swap; nothing; [[ ! -e "${REDGRES_INSTALL_STATE_DIR}/manifest" ]]
  redgres_manifest_set postgres_cluster 18/main
  # The update inside of an installation, which has decided it.
  REDGRES_LIVE_INSTALL_ACTIVE=1; redgres_update_swap; nothing; record ""
  REDGRES_LIVE_INSTALL_ACTIVE=0 room=100; prints "It gets no swap file" redgres_update_swap; [[ -z "$(redgres_swap_notice)" ]]
  room=50000; redgres_update_swap >/dev/null; record made; [[ -e "${REDGRES_SWAP_FILE}" ]]
  redgres_swap_notice >"${W}/notice"; record made
  grep -q "^NOTICE: this server has little memory and had no swap" "${W}/notice"
  grep -Eq "^  (sudo )?systemctl disable --now ${REDGRES_SWAP_UNIT}$" "${W}/notice"; grep -Eq "^  (sudo )?rm ${REDGRES_SWAP_FILE} ${unit}$" "${W}/notice"
  grep -q "^If the first one fails, .* Then restart the$" "${W}/notice"
  # The next one has nothing to say.
  redgres_update_swap >"${W}/out"; [[ ! -s "${W}/out" && -z "$(redgres_swap_notice)" ]]'
t 'an update that does not get to its end leaves the words to the next one' "${swap}"'
  redgres_manifest_set postgres_cluster 18/main
  # The first one ends here.
  ( redgres_update_swap >/dev/null ); redgres_update_swap; prints "^NOTICE: this server has little memory" redgres_swap_notice
  [[ -z "$(redgres_swap_notice)" ]]
  # Cut off even before it wrote anything down.
  rm "${REDGRES_INSTALL_STATE_DIR}/manifest"; redgres_manifest_set postgres_cluster 18/main; redgres_update_swap
  # Not for somebody who removed the file meanwhile.
  systemctl disable --now "${REDGRES_SWAP_UNIT}"; [[ -z "$(redgres_swap_notice)" ]]
  systemctl start "${REDGRES_SWAP_UNIT}"; prints "^NOTICE: " redgres_swap_notice
  # An installation says it at its beginning.
  rm "${REDGRES_INSTALL_STATE_DIR}/manifest"; REDGRES_LIVE_INSTALL_ACTIVE=1; redgres_make_swap; record made; [[ -z "$(redgres_swap_notice)" ]]
  REDGRES_LIVE_INSTALL_ACTIVE=0; [[ -z "$(redgres_swap_notice)" ]]'
t 'an update goes on when the swap file fails' "${swap}"'
  redgres_manifest_set postgres_cluster 18/main
  redgres_make_swap() { redgres_die "installer state could not be written"; }
  prints "no swap file: it could not be made" redgres_update_swap; [[ -z "$(redgres_swap_notice)" ]]'
t 'the uninstaller knows the names of the swap file' '
  unset REDGRES_SWAP_FILE
  [[ ! -f "${REPO}/uninstall.sh" ]] || {
    grep -qx "SWAP_FILE=\"$(redgres_swap_file)\"" "${REPO}/uninstall.sh"
    grep -qx "SWAP_UNIT=\"/etc/systemd/system/${REDGRES_SWAP_UNIT}\"" "${REPO}/uninstall.sh"
  }
  # The name that systemd wants for this path.
  [[ ! -x /usr/bin/systemd-escape ]] || [[ "$(systemd-escape -p --suffix=swap "$(redgres_swap_file)")" == "${REDGRES_SWAP_UNIT}" ]]'
t 'the certificate job and the access job share one lock' '
  lock=/run/redgres-access/lock job="${REPO}/internal/accessjob/system_linux.go"
  # A copy of the installer alone has no Go files.
  [[ ! -d "${REPO}/internal" ]] || grep -Fqx "const lockFile = \"${lock}\"" "${job}"
  grep -Fq "exec 9>${lock}" "${REPO}/deploy/systemd/issue-tls.sh"
  grep -Eq "flock -w [0-9]+ 9$" "${REPO}/deploy/systemd/issue-tls.sh"'
t 'the log limit follows the installed version, and what the owner disabled stays off' '
  export REDGRES_SYSTEMD_UNIT_DIR="${W}/units" REDGRES_DOMAIN_UNIT_SRC="${W}/src"
  mkdir -p "${W}/units" "${W}/src" "${W}/on"
  redgres_sync_own_journal() { :; } # the next case has it
  for unit in service timer path; do echo unit >"${W}/src/redgres-logs-tidy.${unit}"; done
  systemctl() {
    printf "%s\n" "$*" >>"${W}/calls"
    case "$1" in
      is-enabled) [[ -e "${W}/on/$3" ]] ;;
      enable) : >"${W}/on/$2" ;;
      start) [[ ! -e "${W}/broken" || "$2" != *.path ]] ;;
      disable) rm -f "${W}/on/$3" ;;
    esac
  }
  printf "#!/bin/sh\necho usage: redgres [serve, logs tidy] >&2; exit 2\n" >"${W}/new"
  printf "#!/bin/sh\necho usage: redgres [serve] >&2; exit 2\n" >"${W}/old"; chmod +x "${W}/new" "${W}/old"
  redgres_sync_helper_units "${W}/old"
  [[ -z "$(ls "${W}/units")" && ! -e "${W}/calls" ]]
  # One unit that does not start: said, not fatal, and tried again next time.
  : >"${W}/broken"
  prints "limit for the server logs: NOT set up" redgres_sync_helper_units "${W}/new"
  [[ ! -e "${W}/units/redgres-logs-tidy.path" && -e "${W}/on/redgres-logs-tidy.timer" ]]
  rm "${W}/broken"
  redgres_sync_helper_units "${W}/new" >/dev/null
  [[ "$(ls "${W}/units" | wc -l)" -eq 3 && "$(ls "${W}/on" | wc -l)" -eq 2 ]]
  grep -qx "start --no-block redgres-logs-tidy.service" "${W}/calls"
  rm "${W}/on/redgres-logs-tidy.timer"; : >"${W}/calls"
  prints "redgres-logs-tidy.timer left OFF" redgres_sync_helper_units "${W}/new"
  [[ ! -e "${W}/on/redgres-logs-tidy.timer" && -e "${W}/on/redgres-logs-tidy.path" ]]
  ! grep -q "^start.*tidy.service" "${W}/calls" || exit 1
  prints "limit for the server logs: OFF" redgres_sync_helper_units "${W}/old"
  [[ -z "$(ls "${W}/units")" && -z "$(ls "${W}/on")" ]]
  prints "limit for the server logs: on" redgres_sync_helper_units "${W}/new"
  # A release without the unit files must not end the run either.
  rm "${W}/src/redgres-logs-tidy.path"
  prints "NOT set up" redgres_sync_helper_units "${W}/new"'
t 'only where SELinux is, a unit does not ask to hide the files that nobody may mount over' '
  line="InaccessiblePaths=-/etc/shadow -/etc/gshadow" units=0
  for unit in "${REPO}"/deploy/systemd/*.service; do
    grep -q "^[^#]*shadow" "${unit}" || continue
    units=$((units + 1))
    REDGRES_SELINUX_ENABLED="${W}/none" redgres_install_unit "${unit}" "${W}/unit"
    cmp "${unit}" "${W}/unit"; grep -qxF -- "${line}" "${W}/unit"
    # Also where it is off at the moment: the owner can turn it on later.
    REDGRES_SELINUX_ENABLED=/bin/false redgres_install_unit "${unit}" "${W}/unit"
    ! grep -q "^[^#]*shadow" "${W}/unit" || exit 1
    [[ "$(diff "${unit}" "${W}/unit" | grep -c "^[<>]")" -eq 1 ]]
    grep -q "^InaccessiblePaths=.*/etc/ssl/private" "${W}/unit"
  done
  [[ "${units}" -eq 6 ]]'
t 'a new release has its SELinux labels before anything uses it' '
  export REDGRES_OPT_ROOT="${W}/opt"; mkdir -p "${W}/opt/releases" "${W}/new/installer/lib"
  for file in redgres VERSION installer/install.sh installer/lib/common.sh; do echo x >"${W}/new/${file}"; done
  redgres_rhel_restore_labels() { ls "$1/installer/lib/common.sh" && printf "%s\n" "$@" >>"${W}/labels"; }
  redgres_stage_release_dir "${W}/opt/releases/1.0.0" "${W}/new/redgres" "${W}/new/VERSION" "${W}/new"
  [[ "$(cat "${W}/labels")" == "${W}/opt/releases/1.0.0" ]]'
t 'the job for updates follows the installed version, and what the owner disabled stays off' '
  export REDGRES_SYSTEMD_UNIT_DIR="${W}/units" REDGRES_DOMAIN_UNIT_SRC="${W}/src" REDGRES_CARE_DIR="${W}/care"
  mkdir -p "${W}/units" "${W}/src" "${W}/on" "${W}/care"
  for unit in service timer path; do echo unit >"${W}/src/redgres-care.${unit}"; done
  systemctl() {
    printf "%s\n" "$*" >>"${W}/calls"
    case "$1" in
      is-enabled) [[ -e "${W}/on/$3" ]] ;;
      enable) : >"${W}/on/$2" ;;
      start) [[ ! -e "${W}/broken" || "$2" != *.path ]] ;;
      disable) rm -f "${W}/on/${*: -1}" ;;
    esac
  }
  printf "#!/bin/sh\necho usage: redgres [serve, care run] >&2; exit 2\n" >"${W}/new"
  printf "#!/bin/sh\necho usage: redgres [serve] >&2; exit 2\n" >"${W}/old"; chmod +x "${W}/new" "${W}/old"
  redgres_sync_helper_units "${W}/old"
  [[ -z "$(ls "${W}/units")" && ! -e "${W}/calls" && -d "${W}/care" ]]
  # A unit that does not start: said, not fatal, and tried again next time.
  : >"${W}/broken"
  prints "updates and restarts in the console: NOT set up" redgres_sync_helper_units "${W}/new"
  [[ ! -e "${W}/units/redgres-care.path" ]]
  rm "${W}/broken"; : >"${W}/calls"
  prints "updates and restarts in the console: on" redgres_sync_helper_units "${W}/new"
  [[ "$(ls "${W}/units" | wc -l)" -eq 3 && "$(ls "${W}/on" | wc -l)" -eq 3 ]]
  grep -qx "start --no-block redgres-care.service" "${W}/calls"
  # An update can run inside of the job, so nothing may stop or restart it.
  redgres_sync_helper_units "${W}/new" >/dev/null
  ! grep -Eq "^(stop|restart|try-restart|kill|disable)" "${W}/calls" || exit 1
  rm "${W}/on/redgres-care.path"; : >"${W}/calls"
  prints "redgres-care.path left OFF" redgres_sync_helper_units "${W}/new"
  [[ ! -e "${W}/on/redgres-care.path" && -e "${W}/on/redgres-care.timer" ]]
  ! grep -q "^start.*care.service" "${W}/calls" || exit 1
  # Back to a version that cannot do it. The console must not think that it can.
  prints "updates and restarts in the console: OFF" redgres_sync_helper_units "${W}/old"
  [[ -z "$(ls "${W}/units")" && -z "$(ls "${W}/on")" && ! -e "${W}/care" ]]
  ! grep -Eq "(stop|disable --now) redgres-care.service" "${W}/calls" || exit 1
  prints "updates and restarts in the console: on" redgres_sync_helper_units "${W}/new"
  # A release without the unit files must not end the run either.
  rm "${W}/src/redgres-care.path"
  prints "NOT set up" redgres_sync_helper_units "${W}/new"'
t 'only one update or rollback runs at a time' '
  export REDGRES_OPT_ROOT="${W}/opt"
  mkdir -p "${W}/opt/releases/1.0.0"; printf "#!/bin/sh\n" >"${W}/opt/releases/1.0.0/redgres"; chmod +x "${W}/opt/releases/1.0.0/redgres"
  # Every account can lock a folder that it can open, so that must not count.
  exec 7<"${W}/opt"; flock --shared 7; ( redgres_lock_releases )
  ( redgres_lock_releases; : >"${W}/held"; while [[ -e "${W}/held" ]]; do sleep 0.05; done ) & trap "rm -f ${W}/held" EXIT
  until [[ -e "${W}/held" ]]; do sleep 0.05; done
  before="$(ls -lR "${W}/opt")"
  fails redgres_rollback_apply 1.0.0; said "is running on this server (process $$), so nothing"
  fails redgres_update_apply "${W}/any.tar.gz"; said "another update or rollback of Redgres is running"
  [[ "$(ls -lR "${W}/opt")" == "${before}" ]]
  rm "${W}/held"; wait
  # What an update that was cut off has unpacked goes, before an update and before a rollback.
  export TMPDIR="${W}"; mkdir -p "${W}/redgres-update.aB3dE6/installer"
  # And what it had begun to write in /etc, unless somebody writes it right now.
  eval "$(declare -f redgres_lock_releases | sed "s#find /etc #find ${W}/etc #; s#/etc/redgres/redis#${W}/etc/redgres/redis#")"
  mkdir -p "${W}/etc/pgbouncer" "${W}/etc/redgres"; touch "${W}/etc/pgbouncer/pgbouncer.ini.redgres.aB3dE6~"
  touch -d "2 minutes ago" "${W}/etc/pgbouncer/"{pgbouncer.ini.redgres.S7d3Tb~,pgbouncer.ini,old.ini~} "${W}/etc/redgres/"{redis-compose.yml.7q5lTP,redis-compose.yml,redgres.env.sqlite}
  ( redgres_lock_releases; redgres_lock_releases ); [[ ! -e "${W}/redgres-update.aB3dE6" ]]
  [[ "$(ls "${W}/etc/pgbouncer" "${W}/etc/redgres" | grep "[a-z]$\|~$" | xargs)" == "old.ini~ pgbouncer.ini pgbouncer.ini.redgres.aB3dE6~ redgres.env.sqlite redis-compose.yml" ]]
  lock="$(redgres_release_lock_dir)"; [[ "$(stat -c %a "${lock}")" == 700 ]]
  mkdir "${W}/victim"; chmod 755 "${W}/victim"; rm -r "${lock}"; ln -s "${W}/victim" "${lock}"
  fails redgres_lock_releases; said "not the folder"; [[ "$(stat -c %a "${W}/victim")" == 755 && -z "$(ls "${W}/victim")" ]]
  # The console job asks the same file before a restart.
  file="$(REDGRES_OPT_ROOT=/opt/redgres; redgres_release_lock_dir)/lock"
  [[ "${file}" == /run/redgres-release/lock ]]
  [[ ! -d "${REPO}/internal" ]] || grep -Fq "releaseLock = \"${file}\"" "${REPO}/internal/carejob/services.go"'
t 'a release brings the upgrade script for the console, and it takes the agreed version only' '
  grep -Eq "^cp -a .* upgrade.sh .*installer/\"$" "${REPO}/deploy/build-release.sh"
  body="$(sed -n "/^REPAIR=0$/,/^done$/p;/^\[\[ -z ..{EXPECT}/p" "${REPO}/upgrade.sh")"
  try() { local newest="$1"; shift; bash -c "die() { echo \"\$*\"; exit 1; }; VERSION=${newest}; ${body}"$'"'"'\n'"'"'"echo went on" upgrade "$@"; }
  [[ "$(try 1.5.0)" == "went on" && "$(try 1.5.0 --repair)" == "went on" && "$(try 1.5.0 --expect 1.5.0)" == "went on" ]]
  fails try 1.6.0 --expect 1.5.0; said "the newest release is 1.6.0, not 1.5.0"
  for bad in "" "1.5" "1.5.0; id" "latest"; do fails try 1.5.0 --expect "${bad}"; said "needs a version"; done
  fails try 1.5.0 --other; said "unknown upgrade arg"'
t 'redgres.service has a journal of its own as long as its version reads it' '
  export REDGRES_SYSTEMD_UNIT_DIR="${W}/units" REDGRES_DOMAIN_UNIT_SRC="${W}/src" REDGRES_JOURNALD_CONF_DIR="${W}/systemd"
  export REDGRES_UNIT_PATH="${W}/units/redgres.service"
  mkdir -p "${W}/units" "${W}/src"
  cp "${REPO}/deploy/systemd/journald@redgres.conf" "${W}/src/"
  systemctl() { printf "%s\n" "$*" >>"${W}/calls"; }
  redgres_app_unit_runtime_lines() { echo "ExecStart=$1"; }
  printf "#!/bin/sh\necho usage: redgres [serve, logs tidy] >&2; exit 2\n" >"${W}/new"
  printf "#!/bin/sh\necho usage: redgres [serve] >&2; exit 2\n" >"${W}/old"; chmod +x "${W}/new" "${W}/old"
  conf="${W}/systemd/journald@redgres.conf"
  has() { grep -qx "LogNamespace=redgres" "${W}/units/redgres.service"; }
  # Install of an older version: nothing of it.
  redgres_write_unit_file "${W}/old"; redgres_sync_own_journal "$("${W}/old" 2>&1 || true)"
  fails has
  [[ ! -e "${conf}" && ! -e "${W}/calls" ]]
  # Update, then the same version again.
  redgres_write_unit_file "${W}/new"; redgres_sync_own_journal "$("${W}/new" 2>&1 || true)"
  has
  cmp "${conf}" "${W}/src/journald@redgres.conf"
  grep -qx "try-restart systemd-journald@redgres.service" "${W}/calls"
  : >"${W}/calls"; redgres_sync_own_journal "logs tidy"
  [[ ! -s "${W}/calls" ]]
  # A limit that somebody changed comes back, as the units do.
  echo SystemMaxUse=4G >"${conf}"; redgres_sync_own_journal "logs tidy"
  cmp "${conf}" "${W}/src/journald@redgres.conf"
  # Rollback, also one that puts the previous release back after a failed update.
  redgres_write_unit_file "${W}/old"
  prints "journalctl --namespace=redgres" redgres_sync_own_journal "$("${W}/old" 2>&1 || true)"
  fails has
  [[ ! -e "${conf}" ]]
  grep -q "^stop systemd-journald@redgres.socket" "${W}/calls"
  # A release without the file: said by the caller, and nothing else happens.
  rm "${W}/src/journald@redgres.conf"
  fails redgres_sync_own_journal "logs tidy"
  prints "limit for the journal of Redgres: NOT set up" redgres_sync_helper_units "${W}/new"'
t 'every installer writes the same journal line, and the job sets the same limit aside' '
  printf "#!/bin/sh\necho logs tidy >&2; exit 2\n" >"${W}/new"; chmod +x "${W}/new"
  for script in install.sh install-dev.sh upgrade.sh scripts/install-summary.sh deploy/lib/app_install.sh; do
    body="$(sed -n "/^redgres_app_unit_journal_line()/,/^}/p; /^redgres_app_unit_body()/,/^}/p" "${REPO}/${script}")"
    [[ "$(bash -c "redgres_public_vault_source_ready() { return 1; }; redgres_app_unit_runtime_lines() { :; }; ${body}
      redgres_app_unit_body \"\$1\"" - "${W}/new" | grep -cx "LogNamespace=redgres")" -eq 1 ]] || { echo "${script}"; exit 1; }
  done
  grep -qx "LogNamespace=redgres" "${REPO}/deploy/systemd/redgres.service"
  grep -qx "SystemMaxUse=32M" "${REPO}/deploy/systemd/journald@redgres.conf"
  [[ ! -d "${REPO}/internal" ]] || grep -q "ownJournal = 32 << 20" "${REPO}/internal/logtidy/logtidy.go"'
t 'uninstall stops and removes every unit that the installer brings' '
  for file in "${REPO}"/deploy/systemd/*.{service,socket,timer,path}; do
    unit="${file##*/}"
    [[ "$(grep -Ec "^ *(rm -f )?/etc/systemd/system/${unit}( |$)" "${REPO}/uninstall.sh")" -eq 2 ]] || [[ "${unit}" == redgres.service ]] || { echo "not removed: ${unit}"; exit 1; }
    [[ "${unit}" == *@* ]] || grep -Eq "stop_systemd_unit ${unit}$" "${REPO}/uninstall.sh" || { echo "not stopped: ${unit}"; exit 1; }
  done'

# --- what was here before, for the uninstall ---
t 'what was on the server is written down once, before the first change' '
  here="bash zlib1g"; redgres_record_names() { printf "%s\n" ${here}; }
  redgres_record_before
  grep -qx "package zlib1g" "${W}/state/before"; grep -qx "user root" "${W}/state/before"; grep -qx "group root" "${W}/state/before"
  [[ ! -d /etc/firewalld/zones ]] || [[ "$(grep -c "^path /etc/firewalld/zones/" "${W}/state/before")" == "$(find /etc/firewalld/zones -name "*.xml" | wc -l)" ]]
  grep -Eqx "hostname .+" "${W}/state/before"; grep -Eqx "ip_forward [01]" "${W}/state/before"
  [[ "$(tail -n 1 "${W}/state/before")" == end ]]
  [[ "$(stat -c %a "${W}/state/before")" == 600 && "$(stat -c %a "${W}/state")" == 700 ]]
  here="bash zlib1g docker.io"; touch "${W}/state/"{docker-goes,domain-done,packages-go}; redgres_record_before
  ! grep -q "^package docker" "${W}/state/before" || exit 1
  [[ ! -e "${W}/state/docker-goes" && ! -e "${W}/state/domain-done" && ! -e "${W}/state/packages-go" ]]'
t 'a list that a power cut left empty is written again, but not after the first change' '
  redgres_record_names() { echo bash; }
  mkdir -p -m 700 "${W}/state"; : >"${W}/state/before"
  redgres_record_before
  grep -qx "package bash" "${W}/state/before"
  : >"${W}/state/before"; redgres_journal_stage packages; redgres_record_before
  [[ ! -s "${W}/state/before" ]]'
t 'a run that goes on after changes does not take them for what was here before' '
  redgres_record_names() { echo bash; }
  redgres_journal_stage packages; redgres_record_before
  [[ ! -e "${W}/state/before" ]]
  redgres_apt_install() { [[ -z "${APT_CONFIG:-}" ]]; }
  redgres_package_install docker.io
  [[ ! -e "${W}/state/brought" ]]'
t 'apt writes down what it brings, before it unpacks it' '
  command -v dpkg-query >/dev/null || exit 0
  redgres_record_before
  redgres_apt_install() {
    # A failure alone does not end it here, inside of a function whose answer is looked at.
    grep -qx "DPkg::Pre-Install-Pkgs { \"/bin/sh ${W}/state/apt-hook\"; };" "${APT_CONFIG}" || exit 1
    # dpkg itself has it on the disk, with the marks of apt, before the first file of a package.
    [[ "$(apt-config dump DPkg::Options)" == *"--pre-invoke=/usr/bin/sync ${W}/state/brought /var/lib/apt/extended_states "* ]] || exit 1
    printf "/var/cache/apt/archives/%s\n" redgres-a_1.2_amd64.deb "$(dpkg-query -W -f "\${Package}\n" | head -n1)_5_amd64.deb" redgres-b_2%3a1_all.deb | sh "${W}/state/apt-hook"
    return "${apt_rc}"
  }
  apt_rc=0; redgres_package_install redgres-a
  [[ "$(cat "${W}/state/brought")" == $(printf "asked redgres-a\nredgres-a\nredgres-b") && -z "${APT_CONFIG:-}" ]]
  apt_rc=7; rc=0; redgres_package_install redgres-c || rc=$?
  [[ "${rc}" -eq 7 && -z "${APT_CONFIG:-}" ]]'
t 'AlmaLinux: only what came in the run of our install is written down' '
  redgres_is_rhel() { true; }; redgres_package_installed() { false; }
  here="bash"; redgres_record_names() { printf "%s\n" ${here} | LC_ALL=C sort -u; }
  redgres_record_before
  /usr/bin/rpm() { case "$1" in -q) echo "42 ${4%-1.0-1}" ;; -qa) printf "%s\n" "7 bash" "41 htop" "42 docker-ce" "42 containerd.io" ;; esac; }
  redgres_dnf_install() { [[ -f "${W}/state/coming" ]]; here="bash htop docker-ce containerd.io gpg-pubkey-1-2"; }
  redgres_package_install docker-ce
  [[ "$(cat "${W}/state/brought")" == $(printf "asked docker-ce\ncontainerd.io\ndocker-ce\ngpg-pubkey-1-2") ]]
  [[ ! -e "${W}/state/coming" ]]
  # One with its version, as for the modules of the kernel that runs.
  /usr/bin/rpm() { case "$1" in -q) echo "43 ${4%-1.0-1}" ;; -qa) echo "43 modules-extra" ;; esac; }
  redgres_dnf_install() { here="${here} modules-extra"; }
  redgres_package_install modules-extra-1.0-1
  [[ "$(tail -n 2 "${W}/state/brought")" == $(printf "modules-extra\nasked modules-extra") ]]'
t 'AlmaLinux: the next install finishes the list of one that was interrupted' '
  redgres_is_rhel() { true; }
  here="bash"; redgres_record_names() { printf "%s\n" ${here} | LC_ALL=C sort -u; }
  redgres_record_before
  redgres_record_start; here="bash certbot"
  /usr/bin/rpm() { return 1; }
  redgres_dnf_install() { here="bash certbot python3"; }
  redgres_package_install python3
  [[ "$(cat "${W}/state/brought")" == $(printf "asked python3\ncertbot\npython3") ]]
  # On the disk before the other list goes, which says the same.
  ( /usr/bin/sync() { [[ ! -e "${W}/state/coming" ]] || cp "${W}/state/brought" "${W}/on-disk"; }; redgres_dnf_install() { here+=" libfoo"; }; redgres_package_install foo )
  grep -qx libfoo "${W}/on-disk"; here="bash certbot python3"; sed -i "/foo$/d" "${W}/state/brought"
  # Killed right after it came: it is known as one of ours, and what was here before is not.
  ( redgres_dnf_install() { exit 0; }; redgres_package_install cloudflared )
  redgres_package_installed() { true; }; redgres_dnf_install() { :; }; redgres_package_install bash
  [[ "$(grep ^asked "${W}/state/brought")" == $(printf "asked python3\nasked cloudflared") ]]'
t 'AlmaLinux: what an interrupted run brought is installed once more, so that its scripts run' '
  redgres_is_rhel() { true; }; ran=""
  here="bash"; redgres_record_names() { printf "%s\n" ${here} | LC_ALL=C sort -u; }
  redgres_dnf() { [[ -f "${W}/state/coming" ]]; ran+="$*;"; [[ "$1" != "${broken:-}" && "${broken:-}" != all ]]; }
  redgres_record_before
  redgres_package_finish_interrupted
  redgres_record_start; redgres_package_finish_interrupted
  [[ -z "${ran}" ]]
  here="bash docker-ce containerd.io gpg-pubkey-1-2"
  # Its files have such a name until all of them are there. One was here before.
  mkdir "${W}/usr"; touch "${W}/usr/"{"postgres;6b34ab16","postgres;new",postgres}; touch -d "1 hour" "${W}/state/before"
  eval "$(declare -f redgres_dnf_finish_interrupted | sed "s#find /usr /etc#find ${W}/usr#")"; sleep 1.1; SECONDS=0
  ( redgres_dnf_finish_interrupted ); [[ -e "${W}/usr/postgres;6b34ab16" ]]; touch -d "1 hour ago" "${W}/state/before"
  redgres_package_finish_interrupted; [[ "$(ls "${W}/usr" | tr "\n" " ")" == "postgres postgres;new " ]]
  [[ "${ran}" == "reinstall containerd.io docker-ce;" ]]
  # The servers answer, but no longer have this version.
  broken=reinstall; redgres_package_finish_interrupted
  # They do not answer, so the next run tries it again.
  broken=all; fails redgres_package_finish_interrupted
  [[ -f "${W}/state/coming" ]]
  # rpm would keep a damaged setting, as if the owner had changed it.
  broken=""; echo mine >"${W}/mine.conf"; : >"${W}/empty.conf"; printf "a\0\0" >"${W}/cut.conf"
  /usr/bin/rpm() { [[ "$*" == "-qc containerd.io docker-ce" ]]; printf "%s\n" "${W}/"{mine,empty,cut,no}.conf; }
  redgres_package_finish_interrupted; [[ "$(ls "${W}" | grep "conf$")" == mine.conf ]]
  # container-selinux writes in a list of another package.
  export REDGRES_SELINUX_TYPES="${W}/types"; echo container_file_t >"${W}/types"; ran=""; /usr/bin/rpm() { :; }
  redgres_package_finish_interrupted; [[ "${ran}" == "reinstall containerd.io docker-ce;" && -s "${W}/types" ]]
  : >"${W}/types"; ran=""; redgres_package_finish_interrupted; [[ "${ran}" == "reinstall containerd.io docker-ce selinux-policy-targeted;" && ! -e "${W}/types" ]]'
t 'AlmaLinux: what a killed uninstall was removing is installed once more, for rpm still calls it installed' '
  redgres_is_rhel() { true; }; ran=""
  here="bash"; redgres_record_names() { printf "%s\n" ${here} | LC_ALL=C sort -u; }
  redgres_dnf() { ran+="$*;"; }; /usr/bin/rpm() { :; }
  redgres_record_before; redgres_record_start; here="bash docker-ce postgresql18-server python3"; redgres_record_end
  redgres_record_before; [[ ! -e "${W}/state/coming" ]]
  printf "%s\n" python3 postgresql18-server gone >"${W}/state/packages-go"; redgres_record_before
  [[ ! -e "${W}/state/packages-go" ]]; redgres_package_finish_interrupted; [[ "${ran}" == "reinstall postgresql18-server python3;" ]]
  # The installation before had been cut off as well.
  printf "%s\n" bash python3 >"${W}/state/coming"; echo python3 >"${W}/state/packages-go"; ran=""; redgres_record_before
  redgres_package_finish_interrupted; [[ "${ran}" == "reinstall docker-ce postgresql18-server python3;" ]]'

# --- containers do not fill the disk ---
old_redis_compose='
  redgres_redis_compose_yaml image@sha256:aa | grep -Ev "^    logging:|^      driver:|^      options:|^        max-" >"${W}/etc/redis-compose.yml"
  if grep -q max-size "${W}/etc/redis-compose.yml"; then exit 1; fi
  printf "aclfile /data/users.acl\n" >"${W}/etc/redis.conf"
  redgres_docker() {
    echo "$*" >>"${W}/log"
    case "$1" in
      compose) [[ ! -e "${W}/refuse" ]] ;;
      inspect) if [[ "$*" == *NetworkSettings* ]]; then echo "redgres redgres_default shop-redis"; else cat "${W}/driver"; fi ;;
    esac
  }
  echo "json-file " >"${W}/driver"
'
t 'all three containers get a log limit and a named driver' '
  yaml="$(redgres_redis_compose_yaml image; redgres_expert_tools_compose_yaml)"
  [[ "$(grep -c "^    container_name: " <<<"${yaml}")" -eq 3 ]]
  [[ "$(grep -A4 "^    logging:$" <<<"${yaml}" | grep -v "^--" | sort | uniq -c | sed "s/^ *//")" == "$(redgres_compose_log_limit | sort | sed "s/^/3 /")" ]]'
t 'an update adds the log limit to an older Redis compose file and names the restart' "${old_redis_compose}"'
  redgres_sudo() { printf "sudo "; }
  sed -i "s/restart: unless-stopped/restart: always/" "${W}/etc/redis-compose.yml"
  chmod 640 "${W}/etc/redis-compose.yml"; cp "${W}/etc/redis-compose.yml" "${W}/before"
  redgres_redis_log_limit >"${W}/out"
  [[ "$(diff "${W}/before" "${W}/etc/redis-compose.yml" | grep "^[<>]")" == "$(redgres_compose_log_limit | sed "s/^/> /")" ]]
  [[ "$(stat -c %a "${W}/etc/redis-compose.yml")" == 640 && "$(ls "${W}/etc" | wc -l)" -eq 2 ]]
  [[ "$(grep "^  " "${W}/out")" == "  sudo docker compose -f ${W}/etc/redis-compose.yml up -d redis
  sudo docker network connect shop-redis redgres-redis" && -z "$(tail -n 1 "${W}/out")" ]]
  # Whole words: the log names a temporary file too.
  if grep -Eq " (up|restart)( |$)" "${W}/log"; then exit 1; fi
  echo "json-file <no value>" >"${W}/driver"; prints "up -d redis" redgres_redis_log_limit
  echo "local <no value>" >"${W}/driver"; [[ -z "$(redgres_redis_log_limit)" ]]
  # The next update changes nothing, and is silent once the container has the limit.
  cp "${W}/etc/redis-compose.yml" "${W}/before"; echo "json-file 10m" >"${W}/driver"
  [[ -z "$(redgres_redis_log_limit)" ]]; cmp "${W}/before" "${W}/etc/redis-compose.yml"'
t 'a host whose Redis users are in memory is not told to make the container again' "${old_redis_compose}"'
  printf "requirepass x\n" >"${W}/etc/redis.conf"
  redgres_redis_log_limit >"${W}/out"
  grep -q "redis-acl-persist above" "${W}/out"
  if grep -q "up -d" "${W}/out"; then exit 1; fi'
t 'a Redis compose file that Docker or Redgres does not understand is left alone' "${old_redis_compose}"'
  cp "${W}/etc/redis-compose.yml" "${W}/before"; : >"${W}/refuse"
  prints "was not changed" redgres_redis_log_limit
  cmp "${W}/before" "${W}/etc/redis-compose.yml"; rm "${W}/refuse"
  sed -i "s/redgres-redis/my-redis/" "${W}/etc/redis-compose.yml"; cp "${W}/etc/redis-compose.yml" "${W}/before"
  prints "^        max-size: \"10m\"$" redgres_redis_log_limit
  cmp "${W}/before" "${W}/etc/redis-compose.yml"
  mv "${W}/before" "${W}/real"; ln -sf "${W}/real" "${W}/etc/redis-compose.yml"
  redgres_redis_log_limit >/dev/null; [[ -L "${W}/etc/redis-compose.yml" ]]
  rm "${W}/etc/redis-compose.yml"; [[ -z "$(redgres_redis_log_limit)" ]]
  printf "services:\n  redis:\n    container_name: redgres-redis\n    logging:\n      driver: json-file\n" >"${W}/etc/redis-compose.yml"
  cp "${W}/etc/redis-compose.yml" "${W}/before"
  [[ -z "$(redgres_redis_log_limit)" ]]; cmp "${W}/before" "${W}/etc/redis-compose.yml"'
t 'only an image that the compose file no longer names is removed, and never by force' '
  redgres_docker() {
    echo "$*" >>"${W}/log"
    case "$*" in "image inspect"*gone*) return 1 ;; "image inspect"*) echo "id-${!#}" ;; "image rm id-used"*) return 1 ;; esac
  }
  before="$(printf "%s\n" same:1@sha256:aa old:1@sha256:bb used:1@sha256:cc gone:1@sha256:dd)"
  [[ "$(redgres_remove_replaced_images "${before}" same:1@sha256:aa)" == "removed the replaced image old:1" ]]
  [[ "$(grep "image rm" "${W}/log")" == "image rm id-old:1@sha256:bb
image rm id-used:1@sha256:cc" ]]
  : >"${W}/log"; redgres_remove_replaced_images "" same:1; [[ ! -s "${W}/log" ]]'

# --- Redis for the containers of the owner ---
t 'a question to a Docker or a Redis that says nothing ends by itself' '
  printf "#!/bin/bash\n[[ \"\$1\" != exec ]] || exec sleep 60\necho \"\$#: \$*\"\n" >"${W}/docker"; chmod +x "${W}/docker"
  eval "$(declare -f redgres_docker | sed "s#/usr/bin/docker#${W}/docker#")"; eval "$(declare -f redgres_redis_cli | sed "s/DOCKER_LIMIT=20/DOCKER_LIMIT=1/")"
  printf secret >"${W}/etc/redis.pass"; SECONDS=0; fails redgres_redis_live_users redgres-redis; REDGRES_DOCKER_LIMIT=1 fails redgres_docker exec redgres-redis true; ((SECONDS < 40))
  # Without one it waits as long as it takes, such as for a download.
  [[ "$(redgres_docker compose "a b")" == "2: compose a b" && "$(REDGRES_DOCKER_LIMIT=9 redgres_docker compose "a b")" == "2: compose a b" ]]
  # The console is stopped at these places.
  body="$(declare -f redgres_update_apply)"; for f in redgres_update_redis_conf redgres_redis_network; do [[ "${body}" == *"REDGRES_DOCKER_LIMIT=20 ${f}"* ]] || { echo "${f}"; exit 1; }; done'
redis_network='
  export PATH=/usr/bin:/bin; printf secret >"${W}/etc/redis.pass"; echo REDGRES_ENVIRONMENT=production >"${W}/etc/redgres.env"
  redgres_redis_compose_yaml image@sha256:aa >"${W}/etc/redis-compose.yml"; : >"${W}/networks"; echo redgres_default >"${W}/joined"
  printf "user default on #aa ~* &* +@all\nuser shop on #bb ~shop:* resetchannels -@all +get\nuser old off nopass ~* -@all\n" >"${W}/users"
  redgres_docker() {
    echo "$*" >>"${W}/log"
    case "$1 ${2:-}" in
      "compose "*) [[ ! -e "${W}/refuse" ]] ;;
      "network ls") cat "${W}/networks" ;;
      "network inspect") grep -q "^redgres " "${W}/networks" ;;
      "network create") echo "redgres redgres redgres" >>"${W}/networks" ;;
      "network connect") [[ ! -e "${W}/stuck" ]] && echo redgres >>"${W}/joined" ;;
      "inspect "*) xargs <"${W}/joined" ;;
      "exec "*) cat >/dev/null; [[ -e "${W}/users" ]] && { echo OK; cat "${W}/users"; } ;;
    esac
  }
  env="${W}/etc/redgres.env"; shown() { grep -qx "REDGRES_REDIS_CONTAINER_ADDRESS=redgres-redis:6379" "${env}"; }
  # What the owner reads, and that nothing else changed.
  refused() {
    cp "${W}/etc/redis-compose.yml" "${W}/before"; redgres_redis_network "${env}"; ! shown || exit 1
    prints "$1" redgres_redis_network_notice; cmp "${W}/before" "${W}/etc/redis-compose.yml"
  }
'
t 'an update joins Redis to the network for containers and restarts nothing' "${redis_network}"'
  redgres_redis_network "${env}" >"${W}/out"; shown; [[ ! -s "${W}/out" && -z "$(redgres_redis_network_notice)" ]]
  grep -qx "network create --internal --label com.docker.compose.project=redgres --label com.docker.compose.network=redgres redgres" "${W}/log"
  grep -qx "network connect --alias redgres-redis redgres redgres-redis" "${W}/log"
  ! grep -Eq "^(restart|stop|rm|compose .* (up|down|restart))( |$)" "${W}/log" || exit 1
  file="$(cat "${W}/etc/redis-compose.yml")"
  [[ "${file}" == *"    container_name: redgres-redis
    networks:
      default: {}
      redgres:
        aliases:
          - redgres-redis
    restart: unless-stopped"* && "${file}" == *"
networks:
  redgres:
    name: redgres
    internal: true" ]]
  # The next one has nothing to do.
  : >"${W}/log"; redgres_redis_network "${env}"; [[ "$(cat "${W}/etc/redis-compose.yml")" == "${file}" && "$(grep -c CONTAINER_ADDRESS "${env}")" -eq 1 ]]
  ! grep -Eq "^(network (create|connect)|exec)" "${W}/log" || exit 1'
t 'a network of somebody else with the same name is not used' "${redis_network}"'
  echo "redgres  " >"${W}/networks"; refused "not from Redgres"; ! grep -Eq "^network (create|connect)" "${W}/log" || exit 1
  echo "redgres shop redgres" >"${W}/networks"; refused "not from Redgres"
  # The console no longer shows an address that is gone.
  echo "REDGRES_REDIS_CONTAINER_ADDRESS=redgres-redis:6379" >>"${env}"; refused "not from Redgres"; [[ "$(cat "${env}")" == REDGRES_ENVIRONMENT=production ]]'
t 'Redis with a user that needs no password is not joined to the network' "${redis_network}"'
  echo "user open on nopass ~* -@all +get" >>"${W}/users"; refused "need no password: open\."; ! grep -q "network connect" "${W}/log" || exit 1
  rm "${W}/users"; refused "Redis does not answer"'
t 'a Redis compose file with networks of the owner stays as it is' "${redis_network}"'
  printf "networks:\n  mine:\n" >>"${W}/etc/redis-compose.yml"; refused "not the way Redgres wrote it"; ! grep -q "network connect" "${W}/log" || exit 1'
t 'a network that Docker does not make ends no update' "${redis_network}"': >"${W}/stuck"; redgres_redis_network "${env}" >/dev/null; ! shown || exit 1; prints "Docker did not make it" redgres_redis_network_notice
  # Without Redis on this server there is nothing to say.
  rm "${W}/etc/redis-compose.yml"; redgres_redis_network "${env}"; [[ -z "$(redgres_redis_network_notice)" ]]'

# --- old releases and downloads ---
releases='
  REDGRES_OPT_ROOT="${W}/opt"; rel="${W}/opt/releases"
  release() { # NAME AGE_IN_HOURS [snapshot]
    mkdir -p "${rel}/$1"; echo "$1" >"${rel}/$1/redgres"; echo "$1" >"${rel}/$1/VERSION"
    [[ -z "${3:-}" ]] || mkdir "${rel}/$1/.rollback-runtime"
    touch -d "-$2 hours" "${rel}/$1"
  }
  left() { ls -A "${rel}" | tr "\n" " "; }
'
t 'an update keeps the running release and the two before it' "${releases}"'
  release 1.0.0 50 s; release 1.1.0 40 s; release 1.2.0 30 s; release 1.3.0 20 s; release 1.4.0 10
  ln -s "${rel}/1.4.0" "${W}/opt/current"
  redgres_prune_releases "${rel}/1.3.0" >"${W}/out"
  [[ "$(left)" == "1.2.0 1.3.0 1.4.0 " ]]
  grep -q "removed 1.1.0 1.0.0;" "${W}/out"
  [[ -z "$(redgres_prune_releases "${rel}/1.3.0")" ]]'
t 'the release that was just left stays, however old it is, and a failed one goes first' "${releases}"'
  release 1.0.0 90; release 1.1.0 40 s; release 1.2.0 30 s; release 1.3.0 2; release 1.4.0 1
  ln -s "${rel}/1.4.0" "${W}/opt/current"
  redgres_prune_releases "${rel}/1.0.0" >/dev/null
  [[ "$(left)" == "1.0.0 1.2.0 1.4.0 " ]]'
t 'cleaning up touches only releases, and follows no symlink' "${releases}"'
  release 1.0.0 50 s; release 1.1.0 40 s; release 1.2.0 30 s; release 1.3.0 20
  mkdir -p "${W}/outside" "${rel}/notes"; echo x >"${W}/outside/redgres"; echo x >"${W}/outside/VERSION"; echo x >"${rel}/notes/keep"
  ln -s "${W}/outside" "${rel}/0.9.0"; ln -s "${W}/outside" "${rel}/1.0.0/link"
  touch -d "-50 hours" "${rel}/1.0.0"
  # Longest ago of all, but this run comes from its installer.
  release 0.8.0 99 s; script_dir="${rel}/0.8.0/installer"
  ln -s "${rel}/1.3.0" "${W}/opt/current"
  redgres_prune_releases "${rel}/1.2.0" >/dev/null
  [[ "$(left)" == "0.8.0 0.9.0 1.1.0 1.2.0 1.3.0 notes " && -e "${W}/outside/redgres" && -e "${rel}/notes/keep" ]]'
t 'without a clear running release nothing is removed' "${releases}"'
  release 1.0.0 50 s; release 1.1.0 40 s; release 1.2.0 30 s; release 1.3.0 20
  fails redgres_prune_releases ""
  mkdir "${W}/elsewhere"; ln -s "${W}/elsewhere" "${W}/opt/current"
  fails redgres_prune_releases ""
  [[ "$(left)" == "1.0.0 1.1.0 1.2.0 1.3.0 " ]]'
t 'the date of a release says when it was last left' "${releases}"'
  release 1.0.0 50 s
  redgres_snapshot_rollback_runtime "${rel}/1.0.0"
  [[ -z "$(find "${rel}/1.0.0" -maxdepth 0 -mmin +5)" ]]'
t 'a host without the TLS helper can go back to a former release' "${releases}"'
  export REDGRES_RUNTIME_ROOT_PREFIX="${W}/root"; env="${W}/root/etc/redgres/redgres.env"
  mkdir -p "${env%/*}"; echo "REDGRES_ENVIRONMENT=production" >"${env}"
  release 1.0.0 50; snapshot="${rel}/1.0.0/.rollback-runtime"
  redgres_snapshot_rollback_runtime "${rel}/1.0.0"
  [[ ! -e "${snapshot}/env" && -e "${snapshot}/env.absent" ]]
  echo "REDGRES_TLS_ISSUE_RESULT_FILE=/new" >>"${env}"
  redgres_restore_rollback_runtime "${rel}/1.0.0"
  [[ "$(cat "${env}")" == "REDGRES_ENVIRONMENT=production" ]]
  # A snapshot of an earlier installer.
  : >"${snapshot}/env"
  redgres_restore_rollback_runtime "${rel}/1.0.0"
  [[ "$(cat "${env}")" == "REDGRES_ENVIRONMENT=production" ]]
  echo "REDGRES_TLS_ISSUE_RESULT_FILE=/old" >"${snapshot}/env"
  fails redgres_restore_rollback_runtime "${rel}/1.0.0"'
t 'nothing in redgres.env that the web process can write stops an update or a rollback' "${releases}"'
  export REDGRES_RUNTIME_ROOT_PREFIX="${W}/root"; env="${W}/root/etc/redgres/redgres.env"
  export REDGRES_ENV_FILE="${env}" REDGRES_UNIT_PATH="${W}/unit" REDGRES_SYSTEMD_UNIT_DIR="${W}/units"
  mkdir -p "${env%/*}" "${W}/units"; : >"${W}/units/redgres-tls-issue.path"
  echo "ExecStart=/usr/bin/env REDGRES_LEGACY_VAULT_SECRET_FILE= /opt/redgres/current/redgres serve" >"${W}/unit"
  result=REDGRES_TLS_ISSUE_RESULT_FILE; keep="KEEP=/var/lib/x"
  poison() {
    case "$1" in
      doubled) printf "%s=/bad\n%s\n%s=/good\n" "${result}" "${keep}" "${result}" ;;
      vault) printf "%s\n%s=/good\nREDGRES_LEGACY_VAULT_SECRET_FILE=/a\nREDGRES_LEGACY_VAULT_SECRET_FILE=/b\n" "${keep}" "${result}" ;;
      binary) printf "%s\n\xff\xfe\x80\n\0\0\n%s=/good" "${keep}" "${result}" ;;
      endless) printf "%s\nX=%s\n%s=%s\n" "${keep}" "$(head -c 300000 /dev/zero | tr "\0" a)" "${result}" "$(head -c 200000 /dev/zero | tr "\0" b)" ;;
      huge) printf "%s\n%s=/good\n" "${keep}" "${result}"; head -c 3000000 /dev/zero ;;
      missing) echo "${keep}" ;;
      empty) : ;;
    esac
  }
  n=0
  for kind in doubled vault binary endless huge missing empty; do
    n=$((n + 1)); release "1.0.${n}" 9; dir="${rel}/1.0.${n}"
    poison "${kind}" >"${env}"
    ( set -e; redgres_env_sane; redgres_adopt_legacy_vault_secret "${env}" "${W}/canonical" "${W}/adopt"
      redgres_snapshot_rollback_runtime "${dir}"; redgres_ensure_domain_secret_env "${env}" || true
      redgres_restore_rollback_runtime "${dir}" ) || { echo "stopped by: ${kind}"; exit 1; }
    [[ "${kind}" == empty ]] || grep -aqx "${keep}" "${env}" || { echo "lost: ${kind}"; exit 1; }
    case "${kind}" in doubled|vault|binary|huge) [[ "$(grep -a "^${result}=" "${env}")" == "${result}=/good" ]] || { echo "value: ${kind}"; exit 1; } ;; esac
    grep -aqx "REDGRES_CLOUDFLARE_TOKEN_FILE=.*" "${env}" || { echo "not on a line of its own: ${kind}"; exit 1; }
    [[ "$(stat -c %s "${env}")" -lt 270000 && "$(tr -d "\0" <"${env}" | wc -c)" -eq "$(stat -c %s "${env}")" ]]
    if grep -a "inary file" "${env}"; then exit 1; fi
  done
  # A server from before the unit set it: there the line is in use.
  echo "ExecStart=/opt/redgres/current/redgres serve" >"${W}/unit"; poison vault >"${env}"
  fails redgres_adopt_legacy_vault_secret "${env}" "${W}/canonical" "${W}/adopt"'
t 'an update is looked at also where curl is missing' '
  # The same function, on a server whose owner has removed curl.
  eval "$(declare -f redgres_healthz_answers | sed "s|/usr/bin/curl|/nowhere/curl|g")"
  python3 - "${W}/port" <<"PY" &
import http.server, sys
class H(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        self.send_response(200 if self.path in ("/good", "/good?service=postgres") else 503); self.end_headers()
    def log_message(self, *a): pass
s = http.server.HTTPServer(("127.0.0.1", 0), H); open(sys.argv[1], "w").write(str(s.server_port)); s.serve_forever()
PY
  server=$!; trap "kill ${server}" EXIT
  for _ in {1..300}; do [[ ! -s "${W}/port" ]] || break; sleep 0.1; done; port="$(cat "${W}/port")"
  REDGRES_HEALTHZ_URL="http://127.0.0.1:${port}/good"; prints "health_gate: ok" redgres_probe_healthz 1
  prints "health_gate: ok" redgres_probe_healthz 1 postgres; fails redgres_probe_healthz 1 postgres redis; said "does not get into Redis"
  REDGRES_HEALTHZ_URL="http://127.0.0.1:${port}/bad"; fails redgres_probe_healthz 1 redis; said "healthz failed"
  REDGRES_HEALTHZ_URL="http://127.0.0.1:1/good"; fails redgres_probe_healthz 1
  REDGRES_HEALTHZ_URL="file:///etc/passwd"; fails redgres_probe_healthz 1'
t 'settings that do not start give way to the last ones that did' "${releases}"'
  export REDGRES_ENV_FILE="${W}/etc/redgres.env"; env="${REDGRES_ENV_FILE}"
  mkdir -p "${REDGRES_OPT_ROOT}"
  systemctl() { echo "$*" >>"${W}/calls"; }
  redgres_probe_healthz() { grep -qx "REDGRES_POSTGRES_HOST=127.0.0.1" "${env}"; }
  printf "REDGRES_POSTGRES_HOST=127.0.0.1\nREDGRES_BASE_URL=http://203.0.113.9:8989\n" >"${env}"
  redgres_probe_or_former_settings; [[ ! -e "${W}/calls" ]]; redgres_keep_settings
  [[ "$(stat -c %a "${W}/opt/.last-settings")" == 600 ]]
  kept="REDGRES_PGADMIN_GATE_SECRET_FILE=/var/lib/redgres/secrets/pgadmin.gate REDGRES_TOOL_GATE_REDISINSIGHT_SOCKET=/var/lib/redgres/redisinsight-door/http.sock REDGRES_REDIS_CONTAINER_ADDRESS=redgres-redis:6379"
  printf "%s\n" REDGRES_POSTGRES_HOST=192.0.2.1 REDGRES_BASE_URL=https://db.example.test REDGRES_ODD=1 ${kept} >"${env}"; cp "${env}" "${W}/bad"
  redgres_probe_or_former_settings >"${W}/out"
  # pgAdmin, Redis Insight and Redis were changed with these lines before the restart, so they stay. Nothing else comes along.
  for line in ${kept}; do [[ "$(grep -cFx "${line}" "${env}")" == 1 ]]; done; [[ "$(cat "${env}")" != *REDGRES_ODD* ]]
  grep -qx "REDGRES_POSTGRES_HOST=127.0.0.1" "${env}"; cmp "${env}.refused" "${W}/bad"
  grep -q "redgres.env.refused" "${W}/out"; grep -qx "restart redgres.service" "${W}/calls"
  # What was closed stays closed, also when the older file had it open.
  [[ "$(grep "^REDGRES_BASE_URL=" "${env}")" == "REDGRES_BASE_URL=https://db.example.test" ]]
  grep -qx "REDGRES_BOOTSTRAP_ADDRESS=" "${env}"; grep -qx "REDGRES_COOKIE_SECURE=true" "${env}"
  # Not the fault of the settings: everything as it was.
  redgres_probe_healthz() { return 1; }; rm "${env}.refused"; cp "${W}/bad" "${env}"
  redgres_installer_settings() { echo x >>"${W}/installer"; }
  fails redgres_probe_or_former_settings; cmp "${env}" "${W}/bad"; [[ ! -e "${env}.refused" && ! -e "${env}.tried" && ! -e "${W}/installer" ]]
  # The gate of an update and of a rollback is this one, and it keeps what worked.
  redgres_probe_or_former_settings() { echo former; }; redgres_keep_settings() { echo kept; }
  [[ "$(REDGRES_OPT_ROOT=/opt/redgres; redgres_answers | tr "\n" " ")" == "former kept " ]]'
t 'a run that is cut off while other settings are tried does not cost the owner his own' "${releases}"'
  export REDGRES_ENV_FILE="${W}/etc/redgres.env"; env="${REDGRES_ENV_FILE}"; mkdir -p "${REDGRES_OPT_ROOT}"
  systemctl() { echo "$*" >>"${W}/calls"; }; redgres_healthz_answers() { [[ -e "${W}/console" ]]; }
  printf "%s\n" REDGRES_POSTGRES_HOST=127.0.0.1 REDGRES_POSTGRES_USER=redgres_admin >"${W}/opt/.last-settings"
  printf "%s\n" REDGRES_POSTGRES_HOST=192.0.2.1 REDGRES_POSTGRES_USER=redgres_admin REDGRES_PROXY_ACCOUNT=www-data >"${W}/mine"
  # The run ends during the second check: others stand in the file then, and the own ones beside it.
  asks=0; redgres_probe_healthz() { asks=$((asks + 1)); [[ "${asks}" -lt 2 ]] || exit 129; return 1; }
  cut_off() { cp "${W}/mine" "${env}"; ( redgres_probe_or_former_settings ) || true; ! cmp -s "${env}" "${W}/mine" || exit 1; cmp "${env}.tried" "${W}/mine"; }
  # The way back of the same run finds them, before it does anything else, and so does the next command after a power cut.
  cut_off; fails redgres_restore_previous_release "" "${W}/current"; cmp "${env}" "${W}/mine"; [[ ! -e "${env}.tried" && ! -e "${env}.refused" ]]
  cut_off; : >"${W}/calls"; redgres_recover_unfinished; cmp "${env}" "${W}/mine"; [[ ! -e "${env}.tried" && ! -e "${env}.trial" && "$(<"${W}/calls")" == "restart redgres.service" ]]
  : >"${W}/calls"; redgres_recover_unfinished; [[ ! -s "${W}/calls" ]]
  # Weeks later the owner has corrected the file, or the console has written his domain into it.
  cut_off; echo REDGRES_BASE_URL=https://db.example.test >>"${env}"; cp "${env}" "${W}/newer"; redgres_recover_unfinished >"${W}/out"; cmp "${env}" "${W}/newer"; cmp "${env}.refused" "${W}/mine"
  grep -q "^settings: .*redgres.env.refused" "${W}/out"; [[ ! -e "${env}.tried" && ! -e "${env}.trial" ]]; rm "${env}.refused"
  # Cut off before the others were complete, and beside what an earlier run left.
  cp "${W}/mine" "${env}"; echo old >"${env}.trial"; ( redgres_put_settings() { cat >"$1"; exit 129; }; redgres_probe_or_former_settings ) || true
  ! cmp -s "${env}" "${W}/mine" || exit 1; redgres_recover_unfinished; cmp "${env}" "${W}/mine"
  # The console runs, and PostgreSQL is away: settings that lead to the same one are not tried at all.
  : >"${W}/console"; redgres_probe_healthz() { return 1; }
  # The console goes on with those of the file, and not with the others that it was started with.
  systemctl() { echo "$* $(sed -n "s/^REDGRES_POSTGRES_HOST=//p" "${env}")" >>"${W}/calls"; }; redgres_healthz_answers() { [[ -e "${W}/console" && "${1:-}" != postgres ]]; }; redgres_postgres_lets_in() { return 1; }
  : >"${W}/calls"; cp "${W}/mine" "${env}"; fails redgres_probe_or_former_settings; [[ "$(tr "\n" ";" <"${W}/calls")" == "restart redgres.service 127.0.0.1;restart redgres.service 192.0.2.1;" ]]; cmp "${env}" "${W}/mine"
  sed -i "s/192.0.2.1/127.0.0.1/" "${W}/mine"; cp "${W}/mine" "${env}"; : >"${W}/calls"
  fails redgres_probe_or_former_settings; cmp "${env}" "${W}/mine"; [[ ! -s "${W}/calls" && ! -e "${env}.tried" && ! -e "${env}.trial" ]]
  # What keeps a console from starting can stand in another line.
  rm "${W}/console"; fails redgres_probe_or_former_settings; [[ -s "${W}/calls" ]]; cmp "${env}" "${W}/mine"'
t 'no line that only systemd or the driver reads keeps an update away' "${releases}"'
  export REDGRES_ENV_FILE="${W}/etc/redgres.env"; env="${REDGRES_ENV_FILE}"; mkdir -p "${REDGRES_OPT_ROOT}"; systemctl() { :; }
  printf "%s\n" REDGRES_POSTGRES_HOST=127.0.0.1 REDGRES_POSTGRES_PORT=5432 >"${W}/opt/.last-settings"
  # The console runs, but does not get into PostgreSQL with these. Root does.
  redgres_healthz_answers() { [[ "${1:-}" != postgres ]] || ! grep -Eq "^ |^PG" "${env}"; }; redgres_probe_healthz() { redgres_healthz_answers && redgres_healthz_answers postgres; }; redgres_postgres_lets_in() { :; }
  for line in " REDGRES_POSTGRES_PORT=1" PGTARGETSESSIONATTRS=standby; do
    { cat "${W}/opt/.last-settings"; echo "${line}"; } >"${env}"; redgres_probe_or_former_settings >"${W}/out"; ! grep -Fxq -- "${line}" "${env}" || exit 1
    grep -Fxq -- "${line}" "${env}.refused"; [[ ! -e "${env}.tried" && ! -e "${env}.trial" ]]
  done'
t 'an update is not to blame for what did not answer before' "${releases}"'
  REDGRES_OPT_ROOT=/opt/redgres; systemctl() { echo "$*" >>"${W}/calls"; }
  redgres_probe_or_former_settings() { return 1; }; redgres_keep_settings() { :; }; /usr/bin/sleep() { :; }
  redgres_healthz_answers() { [[ " ${quiet} " != *" ${1:-console} "* && "${1:-}" != none ]]; }
  after() { quiet="$1"; [[ "$(redgres_silent_services)" == "$2" ]] || { echo "$1"; exit 1; }; }
  after "" ""; after "redis" "redis "; after "postgres redis" "postgres redis "
  quiet=redis REDGRES_SILENT_BEFORE="redis "; redgres_answers >"${W}/out"
  grep -qx "NOTICE: Redgres does not get into Redis. That was so before, too." "${W}/out"
  grep -q "^Everything else is done" "${W}/out"
  REDGRES_SILENT_BEFORE="postgres redis "; redgres_answers >"${W}/out"; quiet="postgres redis"; redgres_answers >"${W}/out"
  # Without PostgreSQL a part of the update is missing. A rollback has no such part.
  grep -q "does not get into PostgreSQL and Redis" "${W}/out"; grep -q "run the same command with --repair" "${W}/out"; fails grep "Everything else" "${W}/out"
  REDGRES_ROLLBACK_GUARD=1; redgres_answers >"${W}/out"; unset REDGRES_ROLLBACK_GUARD; grep -q "^Everything else is done" "${W}/out"
  # The old version comes back, or the service did in the meantime: nothing to say.
  going_back=1; redgres_answers >"${W}/out"; if grep NOTICE "${W}/out"; then exit 1; fi; unset going_back
  quiet=""; redgres_answers >"${W}/out"; if grep NOTICE "${W}/out"; then exit 1; fi
  # The update has broken this one, or the console itself.
  quiet="postgres redis" REDGRES_SILENT_BEFORE="redis "; fails redgres_answers
  quiet=redis REDGRES_SILENT_BEFORE="postgres "; fails redgres_answers; REDGRES_SILENT_BEFORE=""; fails redgres_answers
  quiet="redis console" REDGRES_SILENT_BEFORE="postgres redis "; fails redgres_answers
  body="$(declare -f redgres_update_apply)"; ask="${body%%redgres_silent_services*}"; stop="${body%%systemctl stop redgres.service*}"
  [[ "${#ask}" -lt "${#stop}" ]]; [[ "$(declare -f redgres_rollback_apply)" == *redgres_silent_services*"systemctl stop redgres.service"* ]]'
t 'a console that cannot say what it gets into is not believed' '
  export REDGRES_ENV_FILE="${W}/env"; url="${W}/etc/redis.url"
  # Two programs with a port: they take one connection after the other and write down what comes.
  python3 - "${W}/ports" "${W}/heard" <<"PY" &
import os, socket, sys, threading, time
def serve(s):
    while True:
        c, _ = s.accept()
        got = c.recv(99)
        if not got: continue
        with open(sys.argv[2], "ab") as out: out.write(got)
with open(sys.argv[1] + ".next", "w") as out:
    for name in ("open", "redis"):
        s = socket.socket(); s.bind(("127.0.0.1", 0)); s.listen(); out.write("%s=%d\n" % (name, s.getsockname()[1]))
        threading.Thread(target=serve, args=(s,), daemon=True).start()
os.rename(sys.argv[1] + ".next", sys.argv[1]); time.sleep(90)
PY
  server=$!; trap "kill ${server}" EXIT
  for _ in {1..300}; do [[ ! -s "${W}/ports" ]] || break; sleep 0.1; done; source "${W}/ports"
  eval "really_$(declare -f redgres_listens)"; redgres_listens() { really_redgres_listens "$1" "${2/#6380/${redis}}"; }
  # Redis in its container, and each way of not letting anybody in.
  redgres_docker() {
    [[ "$* ${REDGRES_DOCKER_LIMIT}" == "exec -i redgres-redis redis-cli -h 127.0.0.1 --raw --no-auth-warning 8" ]] || { echo "$*" >>"${W}/odd"; return 1; }
    case "${inside}" in
      well) if [[ "$(cat | tr "\n" " ")" == "AUTH \"a+b/c=%\" PING " ]]; then printf "OK\nPONG\n"; else printf "WRONGPASS invalid\n\nNOAUTH Authentication required.\n\n"; fi ;;
      hangs) return 124 ;;
      script) printf "OK\nBUSY Redis is busy running a script.\n\n" ;;
      full) printf "ERR max number of clients reached\n\n"; return 1 ;;
      gone) return 1 ;;
    esac
  }
  settings() { printf "%s\n" REDGRES_POSTGRES_HOST=127.0.0.1 "REDGRES_POSTGRES_PORT=$1" "REDGRES_REDIS_ADMIN_URL_FILE=${3:-${url}}" >"${W}/env"; echo "redis://default:a%2Bb%2Fc%3D%25@127.0.0.1:$2/0" >"${url}"; }
  silent() { local got; got="$(redgres_silent_services)"; [[ "${got}" == "$1" ]] || { echo "instead of <$1> it says <${got}>"; exit 1; }; }
  # The console still runs, and whoever has it could stop what runs as its account for good.
  redgres_run_as() { echo "$1" >>"${W}/accounts"; return 1; }
  # Before 1.6.1 it says 200, whatever the question. One that does not run says nothing.
  for says in 0 1; do
    redgres_healthz_answers() { return "${says}"; }
    inside=well; settings "${open}" 6380; silent ""; settings "${open}" 1; silent "redis "; settings 1 1; silent "postgres redis "
    # An open port is not enough: a console before 1.6.1 does not start with these. While the
    # container is away, another program can have the port.
    for inside in hangs script full gone; do settings "${open}" 6380; silent "redis "; done; inside=well
    echo "redis://default:other@127.0.0.1:6380/0" >"${url}"; silent "redis "
    (redis=1; settings "${open}" 6380; silent "redis ")
    # A Redis of the owner somewhere else is only looked for.
    echo "redis://default:secret@127.0.0.1:${open}/0" >"${url}"; silent ""
    echo "rediss://me:secret@127.0.0.1:${open}/0" >"${url}"; silent ""; echo "rediss://me:secret@127.0.0.1:1/0" >"${url}"; silent "redis "
    # The web process can write to the settings. What they name is not opened, and a pipe is not waited for.
    settings 1 1 "${W}/pipe"; [[ -p "${W}/pipe" ]] || mkfifo "${W}/pipe"; silent "postgres "
    settings 1 1; rm "${url}"; mkfifo "${url}"; silent "postgres "
    rm "${W}/env" "${url}"; silent ""
  done
  # No password went to a port, where anybody can listen. Whoever listens there has heard all once
  # it has heard the end.
  printf . >"/dev/tcp/127.0.0.1/${open}"; printf . >"/dev/tcp/127.0.0.1/${redis}"
  for _ in {1..300}; do [[ "$(cat "${W}/heard" 2>/dev/null)" != *.*. ]] || break; sleep 0.1; done
  [[ "$(cat "${W}/heard")" == .. && ! -e "${W}/odd" ]] || { cat "${W}/heard" "${W}/odd"; exit 1; }
  # Only the PostgreSQL of the installer is asked with the password of the console.
  redgres_listens() { :; }; redgres_postgres_signs_in() { : >"${W}/signs"; return 1; }
  settings 5432 6380; silent ""; [[ ! -e "${W}/signs" ]]
  echo REDGRES_POSTGRES_USER=redgres_admin >>"${W}/env"; silent "postgres "; [[ -e "${W}/signs" && ! -e "${W}/accounts" ]]
  # An owner with servers of his own can leave out both ports, and keep the URL of Redis in another file.
  redgres_listens() { echo "$*" >>"${W}/looks"; return 1; }; looks() { [[ "$(tr "\n" ";" <"${W}/looks")" == "$1" ]] || { cat "${W}/looks"; exit 1; }; rm "${W}/looks"; }
  mkdir "${W}/own"; settings 1 1 "${W}/own/url"; sed -i "/_PORT=/d; s/127.0.0.1/pg.example.test/" "${W}/env"; echo "rediss://:p@ss@cache.example.test/0?a=b@c:1" >"${W}/own/url"
  redgres_folder_account() { [[ "$1" == "${W}/own" ]] && echo root; }; silent "postgres redis "; looks "pg.example.test 5432;cache.example.test 6379;"
  echo "redis://127.0.0.1:7000" >"${W}/own/url"; echo "REDGRES_POSTGRES_HOST=::1" >>"${W}/env"; silent "postgres redis "; looks "::1 5432;127.0.0.1 7000;"
  # Somebody else could exchange this file, or it is none. A socket is no address.
  redgres_folder_account() { echo redgres; }; echo "REDGRES_POSTGRES_HOST=/run/postgresql" >>"${W}/env"; silent ""; redgres_folder_account() { echo root; }; rm "${W}/own/url"; mkfifo "${W}/own/url"; silent ""; [[ ! -e "${W}/looks" ]]
  # PostgreSQL may not ask for the password in clear, and nobody can hand the sign-in on to it:
  # anybody can listen on its port while it is down.
  [[ "$(sed -n "/^redgres_postgres_signs_in() {/,/^}/p" "${REPO}/deploy/lib/release.sh")" == *" PGREQUIREAUTH=scram-sha-256 PGCHANNELBINDING=require "*"/usr/bin/psql "* ]]'
t 'the former release that comes back answers too, whatever the settings are' "${releases}"'
  redgres_restore_rollback_runtime() { :; }; redgres_write_unit_file() { :; }; redgres_release_state_folder() { :; }
  redgres_enable_start() { echo "start $1" >>"${W}/calls"; }; systemctl() { echo "$*" >>"${W}/calls"; }
  redgres_answers() { echo asked >>"${W}/calls"; }
  mkdir -p "${W}/old"; REDGRES_OPT_ROOT=/opt/redgres
  redgres_restore_previous_release "${W}/old" "${W}/current"
  [[ "$(grep -n "^restart redgres.service$" "${W}/calls" | cut -d: -f1)" -lt "$(grep -n "^asked$" "${W}/calls" | cut -d: -f1)" ]]
  # Docker can be what hangs, and the console does not need it.
  redgres_redis_for_older() { echo docker >>"${W}/calls"; }; : >"${W}/calls"; redgres_restore_previous_release "${W}/old" "${W}/current"; [[ "$(tail -n1 "${W}/calls")" == docker ]]
  # When it does not, that is said, and the rest is still put back.
  redgres_answers() { return 1; }; redgres_probe_healthz() { return 1; }; : >"${W}/calls"
  fails redgres_restore_previous_release "${W}/old" "${W}/current"; grep -qx "start redgres-tls-issue.path" "${W}/calls"
  # It runs without PostgreSQL or Redis: there is nothing better to go back to.
  redgres_probe_healthz() { [[ "$*" == 15 ]]; }; redgres_restore_previous_release "${W}/old" "${W}/current"'
t 'the way back knows whether it worked, also while a failed update ends' "${releases}"'
  redgres_restore_rollback_runtime() { :; }; redgres_write_unit_file() { :; }; redgres_release_state_folder() { :; }; redgres_start_triggers() { :; }
  systemctl() { :; }; redgres_probe_or_former_settings() { :; }; redgres_keep_settings() { :; }
  release 1.0.0 1; ( REDGRES_OPT_ROOT=/opt/redgres; trap "redgres_restore_previous_release ${rel}/1.0.0 ${W}/link && : >${W}/works" EXIT; exit 1 ) || true
  [[ -e "${W}/works" ]]
  # In a trap a bare "return" gives the status from before the trap, and not that of the last command.
  if grep -nE "^\s*return$" "${REPO}"/deploy/lib/*.sh; then exit 1; fi'
t 'a trigger that does not start ends neither an update nor the way back' "${releases}"'
  redgres_restore_rollback_runtime() { :; }; redgres_write_unit_file() { :; }; redgres_release_state_folder() { :; }; redgres_answers() { :; }
  systemctl() { echo "$*" >>"${W}/calls"; [[ "$*" != "start "*.path && "$*" != "is-active "* && "$*" != "enable cloudflared"* ]]; }
  export REDGRES_DOMAIN_UNIT_SRC="${REPO}/deploy/systemd" REDGRES_LIBEXEC_DIR="${W}/libexec" REDGRES_SYSTEMD_UNIT_DIR="${W}/units" \
    REDGRES_CERTBOT_DEPLOY_HOOK_DIR="${W}/hooks" REDGRES_SKIP_DOMAIN_PACKAGES=1
  mkdir -p "${W}/units" "${W}/old"
  redgres_install_domain_runtime >"${W}/out"
  # Named, with the file to look at.
  grep "cloudflared-redgres.path did not start" "${W}/out" | grep -q "/var/lib/redgres/secrets/cloudflared-tunnel-token"
  grep "redgres-tls-issue.path did not start" "${W}/out" | grep -q "/var/lib/redgres/tls-issue.request"
  grep -q "cloudflared-redgres.service" "${W}/out"
  redgres_install_bootstrap_ufw_helper >"${W}/out"; grep -q "redgres-bootstrap-ufw-remove.path did not start" "${W}/out"
  REDGRES_OPT_ROOT=/opt/redgres; redgres_restore_previous_release "${W}/old" "${W}/current" >"${W}/out"
  grep -q "redgres-tls-issue.path did not start" "${W}/out"
  ! grep -nE "redgres_(enable_start|start_trigger) [^|]*\|\| (return|redgres_die)" "${REPO}"/deploy/lib/*.sh'
t 'the screen of an upgrade shows everything that was not set up' '
  # In a terminal the rest of what the installer says goes to the log, and nobody reads that.
  eval "$(sed -n "/^redgres_upgrade_notes() {/,/^}/p" "${REPO}/upgrade.sh")"
  grep -ho "redgres_log .*with --repair to try again" "${REPO}"/deploy/lib/*.sh | cut -c14- >"${W}/lines"
  [[ "$(wc -l <"${W}/lines")" -ge 8 ]]; redgres_upgrade_notes "${W}/lines" | diff "${W}/lines" -
  # The console runs without the door of a tool, and this line says who has it.
  echo "ports: root could not take 127.0.0.1:5050 for pgadmin" >"${W}/lines"; redgres_upgrade_notes "${W}/lines" | diff "${W}/lines" -'
t 'what the web process put in the place of a watched file is removed, never followed' '
  export REDGRES_VAR_DIR="${W}/var"; v="${REDGRES_VAR_DIR}"; mkdir -p "${v}/secrets" "${W}/far"; echo mine >"${W}/far/file"
  ln -s "${v}/tls-issue.request" "${v}/tls-issue.request"; ln -s "${W}/far/file" "${v}/postgres-access.request"
  mkdir -p "${v}/server-care.request/full"; mkdir "${v}/bootstrap-ufw-remove.requested"; mkfifo "${v}/log-limit"
  ln -s backup.request "${v}/backup.request"; mkdir "${v}/restore.request" "${v}/backup.stop"
  ln -s cloudflared-tunnel-token "${v}/secrets/cloudflared-tunnel-token"; echo s >"${v}/secrets/certbot-dns.ini"
  # Root does it as the account that owns the folder.
  if [[ "${EUID}" -eq 0 ]] && id redgres >/dev/null 2>&1; then
    chown -hR redgres:redgres "${v}"; eval "$(declare -f redgres_run_as | sed "1s/redgres_run_as/real_run_as/")"
    redgres_run_as() { echo "$1" >>"${W}/accounts"; real_run_as "$@"; }
  fi
  redgres_clear_requests >"${W}/out"
  for f in tls-issue.request postgres-access.request server-care.request backup.request restore.request backup.stop bootstrap-ufw-remove.requested log-limit secrets/cloudflared-tunnel-token; do
    [[ ! -e "${v}/${f}" && ! -L "${v}/${f}" ]] || { echo "still there: ${f}"; exit 1; }
    grep -q "${f}" "${W}/out" || { echo "not said: ${f}"; exit 1; }
  done
  [[ "$(cat "${W}/far/file")" == mine && "$(cat "${v}/secrets/certbot-dns.ini")" == s ]]
  [[ -d "$(echo "${v}"/server-care.request.not-a-file.*)/full" ]]
  [[ ! -e "${W}/accounts" || "$(sort -u "${W}/accounts")" == redgres ]]
  # Regular files are requests and secrets: they stay, and nothing is said.
  for f in tls-issue.request secrets/cloudflared-tunnel-token; do echo keep >"${v}/${f}"; done
  redgres_clear_requests >"${W}/out"; [[ ! -s "${W}/out" && "$(cat "${v}/tls-issue.request" "${v}/secrets/cloudflared-tunnel-token")" == "$(printf "keep\nkeep")" ]]
  # A link in the place of the whole folder.
  mv "${v}/secrets" "${W}/far/secrets"; ln -s "${W}/far/secrets" "${v}/secrets"
  redgres_clear_requests >"${W}/out"; [[ ! -L "${v}/secrets" && "$(cat "${W}/far/secrets/cloudflared-tunnel-token")" == keep ]]'
t 'an update and a rollback look at the watched files while the web process is stopped' '
  for f in redgres_update_apply redgres_rollback_apply; do
    body="$(declare -f "${f}")"; stop="${body%%systemctl stop redgres.service*}"; clear="${body%%redgres_clear_requests*}"; start="${body%%systemctl restart redgres.service*}"
    [[ "${#stop}" -lt "${#clear}" && "${#clear}" -lt "${#start}" && "${#start}" -lt "${#body}" ]] || { echo "${f}"; exit 1; }
  done'
t 'a renewal that was cut off is no request for an older version' '
  export REDGRES_VAR_DIR="${W}/var" REDGRES_TLS_STATE_DIR="${W}/tls"; mkdir -p "${W}/var" "${W}/tls"
  new="${W}/var/tls-issue.request" taken="${W}/tls/active.request"; redgres_drop_renewal_requests
  for first in renew new_token; do
    printf "%s\n" "${first}" 0123456789abcdef0123456789abcdef db.example.com rs.example.com | tee "${new}" >"${taken}"; redgres_drop_renewal_requests
    [[ ! -e "${new}" && ! -e "${taken}" ]] || { echo "${first} stays"; exit 1; }
  done
  # Every version knows these.
  for first in db.example.com cleanup_domain_tls; do
    printf "%s\n" "${first}" rs.example.com | tee "${new}" >"${taken}"; redgres_drop_renewal_requests
    [[ -s "${new}" && -s "${taken}" ]] || { echo "${first} is gone"; exit 1; }
  done
  # What the web process put there is not followed.
  rm "${new}"; echo renew >"${W}/far"; ln -s "${W}/far" "${new}"; redgres_drop_renewal_requests; [[ -L "${new}" && -s "${W}/far" ]]
  for f in redgres_update_apply redgres_rollback_apply; do
    body="$(declare -f "${f}")"; stop="${body%%systemctl stop redgres-tls-issue.service*}"; drop="${body%%redgres_drop_renewal_requests*}"; start="${body%%systemctl restart redgres.service*}"
    [[ "${#stop}" -lt "${#drop}" && "${#drop}" -lt "${#start}" && "${#start}" -lt "${#body}" ]] || { echo "${f}"; exit 1; }
  done
  body="$(declare -f redgres_restore_previous_release)"; drop="${body%%redgres_drop_renewal_requests*}"; back="${body%%redgres_restore_rollback_runtime*}"
  [[ "${#drop}" -lt "${#back}" && "${#back}" -lt "${#body}" ]]'
t 'a way back starts every trigger again, as an update does' "${releases}"'
  redgres_restore_rollback_runtime() { :; }; redgres_write_unit_file() { :; }; redgres_release_state_folder() { :; }; redgres_answers() { :; }
  systemctl() { echo "$*" >>"${W}/calls"; [[ "$*" != "is-enabled"*redgres-care.path && "$*" != "cat redgres-access.path" ]]; }
  mkdir "${W}/old"; REDGRES_OPT_ROOT=/opt/redgres; redgres_restore_previous_release "${W}/old" "${W}/current"
  for unit in cloudflared-redgres redgres-tls-issue redgres-bootstrap-ufw-remove redgres-logs-tidy redgres-backup redgres-restore; do
    grep -qx "start ${unit}.path" "${W}/calls" || { echo "not started: ${unit}.path"; exit 1; }
  done
  # Not here, or turned off by the owner.
  if grep -E "start redgres-(care|access).path" "${W}/calls"; then exit 1; fi
  body="$(declare -f redgres_rollback_apply)"; restart="${body%%systemctl restart redgres.service*}"; start="${body%%redgres_start_triggers*}"
  [[ "${#restart}" -lt "${#start}" && "${#start}" -lt "${#body}" ]]'
t 'an installation goes on after a power cut' '
  /usr/bin/sync() { [[ "$1" == -f ]] || stat -c %i "$1" >>"${W}/safe"; }
  redgres_journal_begin; redgres_journal_start; redgres_journal_stage redis; redgres_manifest_set redis_container redgres-redis
  for file in journal manifest; do grep -qx "$(stat -c %i "${W}/state/${file}")" "${W}/safe" || { echo "${file} would be empty"; exit 1; }; done
  # What a stage has written is safe before the next one is noted.
  /usr/bin/sync() { [[ "$1" != -f ]] || { [[ " $* " == *" /etc "*" /var/lib "* ]] && cp "${W}/state/journal" "${W}/then"; }; }
  redgres_journal_stage postgres; grep -qx stage=redis "${W}/then"; grep -qx stage=postgres "${W}/state/journal"
  # So are the files of a package, which rpm does not wait for.
  redgres_package_installed() { [[ -e "${W}/here" ]]; }; redgres_dnf() { : >"${W}/here"; }; redgres_rpm_version() { echo 1; }
  /usr/bin/sync() { [[ ! -e "${W}/here" ]] || echo "$*" >"${W}/synced"; }; redgres_dnf_install demo; [[ "$(<"${W}/synced")" == "-f /usr" ]]
  # And what the script of a package made, which dpkg does not wait for.
  /usr/bin/dpkg-query() { echo 1; }; redgres_apt_candidate() { echo 1; }; redgres_apt_get() { rm "${W}/synced"; }
  redgres_apt_install demo; [[ "$(<"${W}/synced")" == "-f /etc /usr /var/lib" ]]
  # On a full disk the record from before stays.
  /usr/bin/sync() { return 1; }; fails redgres_journal_stage tools; said "could not be written"; grep -qx stage=postgres "${W}/state/journal"'
t 'after a restart of the server the lists of packages are loaded anew' '
  export REDGRES_BOOT_ID_FILE="${W}/boot"; mkdir -p -m 700 "${W}/state/redis-acl.aB3dE6"; echo half >"${W}/state/brought.aB3dE6"
  mkdir -p "${W}/dnf/baseos-1" "${W}/lists/partial"; touch "${W}/dnf/baseos-1/repomd.xml" "${W}/lists/lock" "${W}/lists/main_Packages"
  eval "$(declare -f redgres_package_forget_lists | sed "s#/var/cache/dnf#${W}/dnf#; s#/var/lib/apt/lists#${W}/lists#")"
  echo one >"${W}/boot"; redgres_journal_begin; [[ "${REDGRES_SERVER_RESTARTED}" -eq 0 ]]; redgres_journal_start
  redgres_journal_begin; [[ "${REDGRES_SERVER_RESTARTED}" -eq 0 && -z "$(ls "${W}/state" | grep -v "^journal$")" ]]
  echo two >"${W}/boot"; redgres_journal_begin; [[ "${REDGRES_SERVER_RESTARTED}" -eq 1 ]]
  body="$(declare -f redgres_live_install)"; [[ "${body%%redgres_look_at_server*}" == *redgres_journal_begin*SERVER_RESTARTED*redgres_package_forget_lists* ]]
  redgres_package_forget_lists; [[ "$(ls -A "${W}/lists" "${W}/dnf" | tr "\n" " ")" == *baseos-1*lock*partial* && ! -e "${W}/lists/main_Packages" ]]
  redgres_is_rhel() { true; }; redgres_package_forget_lists; [[ -z "$(ls -A "${W}/dnf")" ]]'
t 'a certificate that a power cut left empty is made again' '
  mkdir "${W}/ssl"; redgres_run_quiet() { [[ "$1" != make-ssl-cert ]] || { echo "${*:2}" >>"${W}/made"; echo new | tee "${W}/ssl/ssl-cert-snakeoil.pem" >"${W}/ssl/ssl-cert-snakeoil.key"; }; }
  eval "$(declare -f redgres_dpkg_finish_interrupted | sed "s#/etc/ssl/[a-z]*/#${W}/ssl/#g")"
  redgres_dpkg_finish_interrupted; echo here | tee "${W}/ssl/ssl-cert-snakeoil.pem" >"${W}/ssl/ssl-cert-snakeoil.key"
  redgres_dpkg_finish_interrupted; [[ ! -e "${W}/made" ]]
  : >"${W}/ssl/ssl-cert-snakeoil.key"; redgres_dpkg_finish_interrupted
  [[ "$(<"${W}/made")" == "/usr/sbin/make-ssl-cert generate-default-snakeoil --force-overwrite" ]]
  printf "\0\0\0" >"${W}/ssl/ssl-cert-snakeoil.pem"; redgres_dpkg_finish_interrupted; [[ "$(wc -l <"${W}/made")" -eq 2 ]]'
t 'settings of postgresql-common that a power cut took come back before a script of a package reads them' '
  mkdir "${W}/common" "${W}/share"; conf="${W}/common/createcluster.conf"
  printf "%s\n" "# as it comes" "#create_main_cluster = true" "add_include_dir = conf.d" "ssl = on" >"${W}/share/createcluster.conf"
  for name in dpkg_finish_interrupted disable_auto_cluster; do
    eval "$(declare -f "redgres_${name}" | sed "s#/etc/postgresql-common#${W}/common#g; s#/usr/share/postgresql-common#${W}/share#; s#/etc/ssl/#${W}/ssl/#g")"
  done
  want="$(printf "%s\n" "# as it comes" "#create_main_cluster = true" "add_include_dir = conf.d" "ssl = on" "create_main_cluster = false")"
  redgres_run_quiet() { [[ "$2" == redgres_dpkg_run ]]; case "$1" in dpkg\ *) cp "${conf}" "${W}/at-configure" 2>/dev/null || true ;; *) echo "$*" >>"${W}/again" ;; esac; }
  redgres_dpkg_finish_interrupted; [[ ! -e "${conf}" && ! -e "${W}/again" ]]
  cp "${W}/share/createcluster.conf" "${conf}"; redgres_disable_auto_cluster; redgres_disable_auto_cluster; [[ "$(<"${conf}")" == "${want}" && "$(stat -c %a "${conf}")" == 644 ]]
  sed -i "s/ssl = on/ssl = off/" "${conf}"; redgres_dpkg_finish_interrupted; grep -qx "ssl = off" "${conf}"
  : >"${conf}"; redgres_dpkg_finish_interrupted; [[ "$(<"${W}/at-configure")" == "${want}" ]]
  printf "ssl = on\n\0\0\0\0" >"${conf}"; redgres_dpkg_finish_interrupted; [[ "$(<"${W}/at-configure")" == "${want}" && ! -e "${W}/again" ]]
  : >"${W}/common/root.crt"; redgres_dpkg_finish_interrupted; [[ ! -e "${W}/common/root.crt" ]]
  grep -q "dpkg-reconfigure -fnoninteractive postgresql-common$" "${W}/again"
  # The folders that a script makes are open to those who need them, as when apt runs it.
  umask 077; [[ "$(redgres_dpkg_run /bin/sh -c umask)" == 0022 && "$(umask)" == 0077 ]]'
t 'the postgres user keeps its comment when a power cut hit the first run of sysusers' '
  conf="${W}/sysusers.conf"
  printf "%s\n" "u postgres - \"PostgreSQL administrator\" /var/lib/postgresql /bin/bash" "m postgres ssl-cert" >"${conf}"
  eval "$(declare -f redgres_dpkg_fix_postgres_gecos | sed "s#/usr/lib/sysusers.d/postgresql-common.conf#${conf}#")"
  /usr/bin/getent() { [[ "$1 $2" == "passwd postgres" ]] || return 2; grep "^postgres:" "${W}/passwd" || return 2; }
  /usr/sbin/usermod() { [[ "$1" == -c ]] && sed -i "s#^\(postgres:x:[0-9]*:[0-9]*:\)[^:]*#\1$2#" "${W}/passwd"; echo "$*" >>"${W}/umod"; }
  redgres_run_quiet() { shift; "$@"; }
  echo "postgres:x:103:105::/var/lib/postgresql:/bin/bash" >"${W}/passwd"
  redgres_dpkg_fix_postgres_gecos
  [[ "$(grep "^postgres:" "${W}/passwd")" == "postgres:x:103:105:PostgreSQL administrator:/var/lib/postgresql:/bin/bash" ]]
  # Once it is right it is left alone, and a file a power cut emptied is not read.
  rm -f "${W}/umod"; redgres_dpkg_fix_postgres_gecos; [[ ! -e "${W}/umod" ]]
  echo "postgres:x:103:105::/var/lib/postgresql:/bin/bash" >"${W}/passwd"; printf "\0\0" >"${conf}"
  redgres_dpkg_fix_postgres_gecos
  [[ "$(grep "^postgres:" "${W}/passwd")" == "postgres:x:103:105::/var/lib/postgresql:/bin/bash" && ! -e "${W}/umod" ]]
  # No user yet, nothing is done.
  printf "%s\n" "u postgres - \"PostgreSQL administrator\" /var/lib/postgresql /bin/bash" >"${conf}"; : >"${W}/passwd"
  redgres_dpkg_fix_postgres_gecos; [[ ! -e "${W}/umod" ]]'
t 'AlmaLinux: firewalld starts without the zone that a power cut left empty, and keeps those of the owner' '
  mkdir -p "${W}/wall/"{zones,policies}; mkdir -m 700 "${W}/state"; printf "path /etc/firewalld/zones/home.xml\nend\n" >"${W}/state/before"
  eval "$(declare -f redgres_firewalld_finish_interrupted | sed "s#in /etc/firewalld/#in ${W}/wall/#; s#path \${file}#path /etc/firewalld/\${file\#${W}/wall/}#")"
  /usr/bin/systemctl() { [[ "$1" == is-active ]] && { echo "${here:-active}"; return; }; echo "$*" >>"${W}/calls"; }
  echo "<zone/>" | tee "${W}/wall/zones/docker.xml" >"${W}/wall/zones/public.xml"; : >"${W}/wall/zones/home.xml"
  redgres_firewalld_finish_interrupted; [[ ! -e "${W}/calls" && "$(ls "${W}/wall/zones" | wc -l)" -eq 3 ]]
  : >"${W}/wall/zones/docker.xml"; printf "\0\0" >"${W}/wall/policies/docker-forwarding.xml"; redgres_firewalld_finish_interrupted
  [[ "$(ls "${W}/wall/zones" "${W}/wall/policies" | grep -c xml)" -eq 2 && "$(tail -n 1 "${W}/calls")" == "restart firewalld.service" ]]
  rm "${W}/calls"; : >"${W}/wall/zones/docker.xml"; here=inactive redgres_firewalld_finish_interrupted; [[ ! -e "${W}/calls" ]]
  body="$(declare -f redgres_finish_interrupted_packages)"; [[ "${body}" == *redgres_firewalld_finish_interrupted* ]]
  body="$(declare -f redgres_live_redis)"; [[ "${body}" == *redgres_wait_docker*"sync -f /etc"*redgres_live_pull* ]]'
t 'a password or a setting is on the disk before its file has its name' '
  for f in write_generated_secret write_pgadmin_secret write_redis_conf ensure_legacy_vault_secret write_default_env install_signing_key enable_cloudflared_repository; do
    body="$(declare -f "redgres_${f}")"; [[ -n "${body}" ]]
    while [[ "${body}" == *"/usr/bin/mv -fT"* ]]; do
      [[ "${body%%/usr/bin/mv -fT*}" == *"/usr/bin/sync "* ]] || { echo "${f}"; exit 1; }
      body="${body#*/usr/bin/mv -fT}"
    done
  done'
t 'after a restart of the server the images are loaded again, unless Docker has things of others' '
  export REDGRES_BOOT_ID_FILE="${W}/boot" REDGRES_DOCKER_FOLDERS="${W}"; mkdir -p -m 700 "${W}/state"; printf "empty /var/lib/docker 711\nend\n" >"${W}/state/before"
  /usr/bin/systemctl() { echo "$*" >>"${W}/calls"; }; redgres_wait_docker() { :; }
  redgres_docker() { case "$1" in ps) echo "${CONTAINERS}" ;; volume) echo "${VOLUMES}" ;; network) if [[ "$2" == rm ]]; then echo "remove $3" >>"${W}/removed"; else echo "${NETWORKS}"; fi ;; image) echo "${IMAGES}" ;; rm) echo "$*" >>"${W}/removed" ;; esac; }
  CONTAINERS="$(printf "redgres-redis\n0123456789ab_redgres-pgadmin")" VOLUMES="" NETWORKS="$(printf "bridge\nhost\nnone\nredgres\nredgres_default")" IMAGES="$(printf "redis\nredis/redisinsight\ndpage/pgadmin4")"
  runs() { : >"${W}/calls"; mkdir -p "${W}/docker/overlay2/a" "${W}/containerd/b"; redgres_journal_begin; redgres_journal_start; }
  emptied() { [[ -z "$(ls -A "${W}/docker" "${W}/containerd" | grep -v :)" && "$(tail -n 1 "${W}/calls")" == "start docker" ]]; }
  untouched() { [[ -d "${W}/docker/overlay2/a" && -d "${W}/containerd/b" && ! -s "${W}/calls" ]]; }
  echo one >"${W}/boot"; runs; redgres_manifest_set docker_engine installed; redgres_load_images_again; untouched
  runs; redgres_load_images_again; untouched
  echo two >"${W}/boot"; runs; (redgres_load_images_again); emptied
  [[ "$(<"${W}/removed")" == "$(printf "rm -f redgres-redis 0123456789ab_redgres-pgadmin\nremove redgres\nremove redgres_default")" ]]; runs; redgres_load_images_again; untouched
  # A run that was stopped before it came to that does not forget it.
  echo three >"${W}/boot"; runs; runs; (redgres_load_images_again); emptied
  for other in CONTAINERS VOLUMES NETWORKS IMAGES; do
    echo "with-${other}" >"${W}/boot"; runs; ( printf -v "${other}" "%s\nshop" "${!other}"; redgres_load_images_again ); untouched || { echo "${other}"; exit 1; }
  done
  echo four >"${W}/boot"; runs; echo "path /var/lib/containerd" >>"${W}/state/before"; redgres_load_images_again; untouched
  echo five >"${W}/boot"; runs; echo end >"${W}/state/before"; redgres_manifest_set docker_engine preexisting; redgres_load_images_again; untouched
  body="$(declare -f redgres_live_redis)"; [[ "${body%%redgres_load_images_again*}" == *redgres_wait_docker* && "${body#*redgres_load_images_again}" == *redgres_live_pull* ]]'
t 'a power failure leaves the old unit or the new one, never half of it' "${releases}"'
  export REDGRES_UNIT_PATH="${W}/redgres.service"; echo "the old unit" >"${REDGRES_UNIT_PATH}"
  # What a power failure in the middle leaves: whoever writes stops half way.
  redgres_app_unit_body() { echo "half a unit"; return 1; }
  if redgres_write_unit_file "${W}/redgres"; then echo "said it was written"; exit 1; fi
  [[ "$(cat "${REDGRES_UNIT_PATH}")" == "the old unit" ]]
  redgres_app_unit_body() { echo "the new unit"; }; redgres_write_unit_file "${W}/redgres"
  [[ "$(cat "${REDGRES_UNIT_PATH}")" == "the new unit" && ! -e "${REDGRES_UNIT_PATH}.next" ]]
  # No installer writes into the unit itself.
  for f in install.sh install-dev.sh upgrade.sh deploy/lib/release.sh; do
    if grep -nF ">\"\${unit_path}\"" "${REPO}/${f}"; then echo "${f}"; exit 1; fi
  done'
t 'a power cut leaves every file of an update old or new, and never empty' '
  # What it makes of a file that nobody synced on XFS, and on ext4 of a new one: the name is
  # there, and nothing in it.
  /usr/bin/sync() {
    if [[ "$1" == -f ]]; then ls -A "${W}/opt" >"${W}/last"; return 0; fi
    [[ "$1" != -- ]] || shift; stat -c %i "$1" >>"${W}/safe"
  }
  redgres_run_as() { local code="$4"; shift 5; (eval "${code}"); }
  power_cut() {
    find "$@" -type f | while IFS= read -r file; do grep -qx "$(stat -c %i "${file}")" "${W}/safe" || : >"${file}"; done
    [[ "$(find "$@" -type f | wc -l)" -eq "${files}" && -z "$(find "$@" -empty)" ]] || { find "$@" -empty; exit 1; }
  }
  export REDGRES_SYSTEMD_UNIT_DIR="${W}/units"; mkdir "${W}/units" "${W}/conf" "${W}/opt"
  echo x | redgres_write_file "${W}/conf/pgbouncer.ini" 640 "$(id -un)"
  echo A=1 | redgres_put_settings "${W}/conf/redgres.env"
  redgres_install_file "${REPO}/deploy/systemd/cloudflared-redgres.service" "${W}/units/cloudflared-redgres.service" 0644
  # The one that changes a unit on AlmaLinux writes another file for that.
  REDGRES_SELINUX_ENABLED=/bin/false redgres_write_backup_timer "backup run, backup due"
  files=5; power_cut "${W}/conf" "${W}/units"
  redgres_write_backup_timer "backup run"; power_cut "${W}/units" "${W}/conf"; grep -qx "Unit=redgres-backup.service" "${W}/units/redgres-backup.timer"
  # On AlmaLinux it gets the label of its own name, not that of the name before.
  ( redgres_rhel_restore_labels() { [[ -s "$1" ]] && printf "%s\n" "$@" >"${W}/labels"; }
    redgres_install_file "${REPO}/deploy/systemd/journald@redgres.conf" "${W}/conf/journald@redgres.conf" 0644 )
  [[ "$(cat "${W}/labels")" == "${W}/conf/journald@redgres.conf" ]]
  # When a disk is full, the one that is there stays, and nothing half beside it.
  /usr/bin/sync() { return 1; }; cp "${W}/units/redgres-backup.timer" "${W}/one"
  fails redgres_write_backup_timer "backup run, backup due"; cmp "${W}/one" "${W}/units/redgres-backup.timer"; [[ -z "$(find "${W}/units" -name "*~")" ]]'
t 'the note of an update goes when everything is on the disk' "${steps}"'
  program "${W}/from" "backup run, backup restore-job"; echo 1.5.1 >"${W}/from/VERSION"
  ( redgres_update_apply "${W}/any.tar.gz" ) >"${W}/out"
  for step in sync_backup_units update_limits update_redis_conf sync_helper_units ensure_activity_rights; do before "${step} 1.5.1" "forget_unfinished 1.5.1"; done
  rm "${W}/calls"; ( redgres_rollback_apply 1.5.0 ) >"${W}/out"; before "sync_helper_units 1.5.0" "forget_unfinished 1.5.0"'
t 'the note is there until the sync is over' '
  REDGRES_OPT_ROOT="${W}/opt"; mkdir "${W}/opt"; : >"${W}/opt/.unfinished"
  /usr/bin/sync() { [[ "$1 $2" == "-f ${W}/opt" && -e "${W}/opt/.unfinished" ]] && : >"${W}/synced"; return 1; }
  redgres_forget_unfinished; [[ -e "${W}/synced" && ! -e "${W}/opt/.unfinished" ]]'
t 'the next command leads out of an update that was cut off' "${releases}"'
  release 1.0.0 2 s; release 1.1.0 1; cur="${W}/opt/current"; mark="${W}/opt/.unfinished"; REDGRES_UNIT_PATH="${W}/unit"
  works() { [[ "$(cat "${cur}/redgres" 2>/dev/null)" == "${GOOD}" ]]; }; redgres_probe_healthz() { works; }
  # The new release does not start, or there is no link at all.
  for state in switched "no link"; do
    ln -sfn "${rel}/1.1.0" "${cur}"; redgres_note_unfinished "${rel}/1.0.0"; [[ "$(stat -c %a "${mark}")" == 600 ]]
    [[ "${state}" == switched ]] || rm "${cur}"
    GOOD=1.0.0; redgres_recover_unfinished >"${W}/out"
    [[ "$(readlink "${cur}")" == "${rel}/1.0.0" && ! -e "${mark}" ]] || { echo "${state}"; exit 1; }
    grep -q "cut off" "${W}/out"
  done
  # In a repair the release itself was moved away.
  mv "${rel}/1.0.0" "${rel}/1.0.0.before-repair.abc"; mkdir "${rel}/1.0.0"
  mkdir "${rel}/.incoming.half"
  redgres_note_unfinished "${rel}/1.0.0" "${rel}/1.0.0.before-repair.abc" "${rel}/1.0.0"; redgres_recover_unfinished >/dev/null
  [[ ! -e "${rel}/.incoming.half" ]]
  works; [[ "$(left)" == "1.0.0 1.1.0 " ]]
  # The new one runs: it is only finished.
  ln -sfn "${rel}/1.1.0" "${cur}"; redgres_note_unfinished "${rel}/1.0.0"; GOOD=1.1.0; redgres_recover_unfinished >"${W}/out"
  [[ "$(readlink "${cur}")" == "${rel}/1.1.0" && "${REDGRES_UNFINISHED}" == 1 ]]
  # It was cut off before anything changed.
  redgres_note_unfinished "${rel}/1.1.0"; redgres_recover_unfinished >"${W}/out"; [[ "${REDGRES_UNFINISHED}" == 0 && ! -e "${mark}" ]]
  redgres_recover_unfinished >"${W}/out"; [[ ! -s "${W}/out" ]]
  for f in redgres_update_apply redgres_rollback_apply; do
    body="$(declare -f "${f}")"; recover="${body%%redgres_recover_unfinished*}"; note="${body%%redgres_note_unfinished*}"; switch="${body%%/usr/bin/ln -sfn*}"; done_at="${body%redgres_forget_unfinished*}"
    [[ "${#recover}" -lt "${#note}" && "${#note}" -lt "${#switch}" && "${#switch}" -lt "${#done_at}" && "${#done_at}" -lt "${#body}" ]] || { echo "${f}"; exit 1; }
  done'
t 'without settings that started, those of the installer are tried' "${env_stubs}"'
  export REDGRES_ENV_FILE="${W}/etc/redgres.env"; env="${REDGRES_ENV_FILE}"; REDGRES_OPT_ROOT="${W}/opt"; mkdir "${W}/opt"
  systemctl() { :; }; redgres_probe_healthz() { grep -qx "REDGRES_POSTGRES_HOST=127.0.0.1" "${env}"; }
  unset postgres_version redis_version
  echo garbage >"${env}"; fails redgres_probe_or_former_settings; [[ "$(cat "${env}")" == garbage ]]
  echo x >"${W}/etc/postgres.pass"; echo x >"${W}/etc/redis.url"
  # What root wrote down about this server counts. Nobody is asked: an update would wait.
  printf "postgres_cluster=18/main\npgbouncer=1\npgbouncer_user=postgres\n" >"${W}/etc/tls-targets"
  redgres_backup_host_supported() { :; }; echo 203.0.113.50 >"${W}/typed"; unset SSH_CONNECTION SSH_CLIENT
  REDGRES_BOOTSTRAP_ALLOW_TTY="${W}/typed" REDGRES_BOOTSTRAP_PROC_ENVIRON="" REDGRES_BOOTSTRAP_WHO_LINE="" redgres_probe_or_former_settings >"${W}/out" 2>&1
  if grep "Public address" "${W}/out"; then exit 1; fi
  for line in REDGRES_POSTGRES_EXPECTED_MAJOR=18 REDGRES_POSTGRES_POOLED_PORT=6432 REDGRES_BACKUP_CATALOG=/var/lib/redgres/backups; do
    grep -qx "${line}" "${env}" || { echo "missing: ${line}"; exit 1; }
  done
  grep -qx "REDGRES_REDIS_ADMIN_URL_FILE=/etc/redgres/redis.url" "${env}"; [[ "$(cat "${env}.refused")" == garbage ]]
  # Nobody is known who may reach port 8989, so nobody may.
  [[ "$(grep "^REDGRES_BOOTSTRAP_ALLOW_FROM=" "${env}")" == "REDGRES_BOOTSTRAP_ALLOW_FROM=127.0.0.1" ]]'
t 'the expert tools do not stop the update of a server that runs' '
  redgres_ensure_expert_tools() { redgres_die "pgAdmin data path is not trusted"; }
  redgres_update_expert_tools "${W}/opt/releases/1.0.0" >"${W}/out" 2>&1
  grep -q "not fully applied" "${W}/out"; fails redgres_update_expert_tools ""'
t 'what the web process wrote reaches the terminal of root without control characters' '
  esc="$(printf "a\033]52;c;eA==\007b\r\n  One more step\177 \302\233[2J\342\200\256x \233y")"
  clean="$(redgres_plain "${esc} Zoë 数据")"
  [[ "${clean}" == "a]52;c;eA==b  One more step [2Jx y Zoë 数据" ]] || { printf "%s\n" "${clean}" | od -c | head -20; exit 1; }
  long="$(redgres_plain "$(head -c 100000 /dev/zero | tr "\0" z)")"; [[ "${#long}" -le 300 ]]
  export REDGRES_ENV_FILE="${W}/etc/redgres.env"; env="${REDGRES_ENV_FILE}"
  printf "REDGRES_ADDRESS=old\nREDGRES_ADDRESS= \"127.0.0.1:8790%s\" \nREDGRES_BASE_URL=http://x%s:8989\nREDGRES_BOOTSTRAP_TTL=9%s\nREDGRES_BOOTSTRAP_ALLOW_FROM=1%s\n\0" "${esc//$'"'\n'"'/}" "${esc//$'"'\n'"'/}" "${esc//$'"'\n'"'/}" "${esc//$'"'\n'"'/}" >"${env}"
  controls() { LC_ALL=C grep -aP "[\x00-\x08\x0b-\x1f\x7f]|\xc2[\x80-\x9f]|\xe2\x80[\xaa-\xae]" "$1"; }
  controls "${env}" >/dev/null
  redgres_app_checks_bootstrap_source() { return 0; }; redgres_service_started_at() { :; }
  redgres_installed_app_version() { echo 1; }; redgres_ufw_on_off() { echo on; }
  redgres_port_used() { :; }; REDGRES_OWNER_KEPT=0 REDGRES_SETUP_LINK="" REDGRES_FINISH_OWNER_PASSWORD=""
  redgres_have_owner_tty() { return 1; }; redgres_makes_setup_link() { return 0; }; redgres_restart_wanted() { return 1; }; redgres_opt_current_link() { echo /c; }
  UI_COLS=80; UI_BOLD="" UI_DIM="" UI_OFF="" UI_GOOD="" UI_WARN="" UI_OK="+" REDGRES_HAS_TERMINAL=0
  exec {UI_OUT}>"${W}/out"; redgres_console_way; redgres_finish_screen 1s; redgres_finish_facts "${REDGRES_ORIGIN}" >>"${W}/out" 2>&1
  grep -q "is ready" "${W}/out"; grep -q "First console" "${W}/out"; fails controls "${W}/out"
  for script in install.sh install-dev.sh upgrade.sh scripts/install-summary.sh; do
    ( eval "$(sed -n "/^# REDGRES_FOREIGN_FOLDER_BEGIN/,/^# REDGRES_FOREIGN_FOLDER_END/p; /^redgres_summary_env_value() {/,/^}/p" "${REPO}/${script}")"
      redgres_summary_env_value REDGRES_ADDRESS "${env}" ) >"${W}/value"
    fails controls "${W}/value"; [[ "$(cat "${W}/value")" == "127.0.0.1:8790a]52"* ]] || { echo "${script}: $(cat -v "${W}/value")"; exit 1; }
  done'
t 'only downloads that were left behind are removed' '
  redgres_release_download_root() { printf "%s" "${W}/dl"; }
  redgres_prune_release_downloads
  mkdir -p "${W}/dl"/{aB3dE6,public.x1Y2z3,public.fresh1,my-own-archives}; echo x >"${W}/dl/aB3dE6/file"
  touch -d "-2 days" "${W}/dl"/{aB3dE6,public.x1Y2z3,my-own-archives}
  redgres_prune_release_downloads
  [[ "$(ls "${W}/dl" | tr "\n" " ")" == "my-own-archives public.fresh1 " ]]
  mkdir "${W}/real"; mkdir "${W}/real/aB3dE6"; touch -d "-2 days" "${W}/real/aB3dE6"
  rm -r "${W}/dl"; ln -s "${W}/real" "${W}/dl"
  redgres_prune_release_downloads; [[ -d "${W}/real/aB3dE6" ]]'
t 'the report says how to turn the terminal on, and never that it is on by itself' '
  export REDGRES_SYSTEMD_UNIT_DIR="${W}/units" REDGRES_TERMINAL_DIR="${W}/terminal"
  mkdir -p "${W}/units" "${W}/terminal"
  [[ "$(redgres_finish_terminal_line)" == "not set up"* ]]
  : >"${W}/units/redgres-terminal.socket"
  [[ "$(redgres_finish_terminal_line)" == "off."*"redgres terminal on" ]]
  : >"${W}/terminal/password.json"
  [[ "$(redgres_finish_terminal_line)" == "on, behind the login of the owner" ]]'
t 'the terminal goes on only when chosen, and its password only through a pipe' '
  redgres_opt_current_link() { printf "%s/current" "${W}"; }
  mkdir -p "${W}/current"
  printf "%s\n" "#!/bin/bash" "printf \"%s\n\" \"\$*\" >>${W}/args; env >>${W}/env; cat >>${W}/stdin; [[ ! -e ${W}/broken ]]" >"${W}/current/redgres"
  chmod +x "${W}/current/redgres"
  UI_COLS=80; UI_BOLD="" UI_DIM="" UI_OFF=""; exec {UI_OUT}>"${W}/out"
  REDGRES_FINISH_OWNER_PASSWORD=terminal-canary
  redgres_finish_turn_terminal_on
  terminal_choice=no redgres_finish_turn_terminal_on
  [[ ! -e "${W}/args" && ! -s "${W}/out" ]]
  terminal_choice=yes
  redgres_finish_turn_terminal_on
  [[ "$(cat "${W}/args")" == "terminal on --password-stdin" && "$(cat "${W}/stdin")" == terminal-canary ]]
  grep -q "The terminal is on" "${W}/out"
  : >"${W}/broken"
  redgres_finish_turn_terminal_on
  grep -q "could not be turned on" "${W}/out"
  # A kept owner has a password that nobody here knows.
  rm "${W}/args"; REDGRES_FINISH_OWNER_PASSWORD=""
  redgres_finish_turn_terminal_on
  [[ ! -e "${W}/args" ]]
  ! grep -q terminal-canary "${W}/out" "${W}/env"'
t 'the summary of every public script says whether the terminal is on, and what is missing' '
  export REDGRES_TERMINAL_DIR="${W}/terminal"; mkdir -p "${W}/terminal"
  for script in install.sh install-dev.sh upgrade.sh scripts/install-summary.sh; do
    rm -f "${W}/terminal/password.json"
    eval "$(sed -n "/^redgres_summary_terminal() {/,/^}/p" "${REPO}/${script}")"
    [[ "$(redgres_summary_terminal /opt/redgres 1)" == "off. To use it in the console: sudo /opt/redgres/current/redgres terminal on" ]]
    [[ "$(redgres_summary_terminal /opt/redgres 0)" == *"create the owner first"*"redgres terminal on" ]]
    : >"${W}/terminal/password.json"
    [[ "$(redgres_summary_terminal /opt/redgres 1)" == "on."*"your Redgres password."* ]]
    unset -f redgres_summary_terminal
  done'
t 'both units of the terminal say what the helper relies on' '
  units="${REPO}/deploy/systemd"
  grep -qx "ListenStream=/run/redgres-terminal.sock" "${units}/redgres-terminal.socket"
  grep -qx "SocketGroup=redgres" "${units}/redgres-terminal.socket"
  grep -qx "SocketMode=0660" "${units}/redgres-terminal.socket"
  grep -qx "RemoveOnStop=true" "${units}/redgres-terminal.socket"
  grep -qx "ExecStart=/opt/redgres/current/redgres terminal serve" "${units}/redgres-terminal.service"
  grep -qx "StateDirectoryMode=0700" "${units}/redgres-terminal.service"
  grep -qx "KillMode=process" "${units}/redgres-terminal.service"
  # With it, removing the socket in a rollback would end the shell the rollback runs in.
  ! grep -q "^Requires=" "${units}/redgres-terminal.service"'
# systemd follows links in the paths of a unit, as root. The account redgres can put
# one in place of anything directly in /var/lib/redgres: that stops the unit, or hides
# or shows it something else. These are the few that have to stand there.
t 'no unit names a path that the console can replace' '
  allowed="cloudflared-redgres.path PathChanged=/var/lib/redgres/secrets/cloudflared-tunnel-token
cloudflared-redgres.service ConditionPathExists=/var/lib/redgres/secrets/cloudflared-tunnel-token
cloudflared-redgres.service LoadCredential=TUNNEL_TOKEN:/var/lib/redgres/secrets/cloudflared-tunnel-token
redgres-access.path PathChanged=/var/lib/redgres/postgres-access.request
redgres-backup.path PathExists=/var/lib/redgres/backup.request
redgres-bootstrap-ufw-remove.path PathExists=/var/lib/redgres/bootstrap-ufw-remove.requested
redgres-care.path PathExists=/var/lib/redgres/server-care.request
redgres-logs-tidy.path PathChanged=/var/lib/redgres/log-limit
redgres-restore.path PathExists=/var/lib/redgres/restore.request
redgres-tls-issue.path PathChanged=/var/lib/redgres/tls-issue.request
redgres-tls-issue.path PathExists=/var/lib/redgres/tls-issue.request"
  cd "${REPO}/deploy/systemd"
  found="$(grep -HE "^[A-Za-z]+=.*(/var/lib/redgres/|%S/|[= ]redgres/)" -- *.service *.path *.socket *.timer | tr -d "\r" | sed "s/:/ /" | LC_ALL=C sort)"
  [[ "${found}" == "${allowed}" ]] || { diff <(echo "${allowed}") <(echo "${found}"); false; }'
t 'an update sets the backup folder before the restart and the timer after the health check' '
  body="$(declare -f redgres_update_apply)"
  env_at="${body%%redgres_ensure_backup_env \|\|*}"; restart_at="${body%%systemctl restart redgres.service*}"
  health_at="${body%%if ! redgres_answers;*}"; timer_at="${body%%redgres_sync_backup_units \"*}"
  [[ "${#env_at}" -lt "${#restart_at}" && "${#health_at}" -lt "${#timer_at}" && "${#timer_at}" -lt "${#body}" ]]'

printf 'install_state_failures=%s\n' "${failures}"
[[ "${failures}" -eq 0 ]]
