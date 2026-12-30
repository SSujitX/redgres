#!/usr/bin/env bash
# How far apt-get, dnf, Docker and a download are, read from what they really wrote
# (fixtures/progress, recorded in December 2026), the log, and then the whole screen in a
# terminal with progress_test.py.
set -euo pipefail

repo="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
samples="${repo}/deploy/tests/fixtures/progress"
base="${HOME:-${repo}}"
[[ "${EUID}" -ne 0 ]] || base=/var/lib
work="$(mktemp -d "${base}/redgres-progress-unit.XXXXXX")"
trap 'rm -rf -- "${work}"' EXIT
failures=0

t() {
  local name="$1" body="$2" out rc=0
  mkdir "${work}/case"
  out="$(REPO="${repo}" W="${work}/case" S="${samples}" bash -c '
    set -euo pipefail
    export REDGRES_INSTALL_LOG="${W}/install.log" REDGRES_RUN_DIR="${W}"
    for lib in common ui progress pins state questions redis_acl platform platform_rhel mutate limits swap app_install finish backup_units helper_units port_units release; do
      source "${REPO}/deploy/lib/${lib}.sh"
    done
    trap "echo \"failed: \${BASH_COMMAND}\"" ERR
    fails() { local rc=0; ( set -e; "$@" ) >"${W}/fails.out" 2>&1 || rc=$?; [[ "${rc}" -ne 0 ]]; }
    said() { grep -Fq -- "$1" "${W}/fails.out" || { cat "${W}/fails.out"; return 1; }; }
    # Every step of the progress as "PERMILLE NOTE".
    redgres_work() { printf "%s %s\n" "$1" "$2" >>"${W}/work"; }
    grows() { cut -d" " -f1 "${W}/work" | sort -nc && [[ "$(tail -n1 "${W}/work" | cut -d" " -f1)" -le 1000 ]]; }
    noted() { grep -qx -- "$1" "${W}/work" || { echo "no \"$1\" in:"; tail -n 5 "${W}/work"; return 1; }; }
    '"${body}" 2>&1)" || rc=$?
  if [[ "${rc}" -eq 0 ]]; then
    printf 'ok - %s\n' "${name}"
  else
    printf 'not ok - %s (rc=%s)\n%s\n' "${name}" "${rc}" "$(printf '%s\n' "${out}" | tail -n 60 | sed 's/^/   /')"
    failures=$((failures + 1))
  fi
  rm -rf -- "${work}/case"
}

t 'apt-get update is all download' '
  sed "s/^[0-9.]* //" "${S}/apt-update.txt" | redgres_apt_progress 1000
  grows; [[ "$(wc -l <"${W}/work")" -gt 5 ]]; grep -q "downloading [0-9]* of [0-9]*$" "${W}/work"; ! grep -q installing "${W}/work"'
t 'an upgrade loads its packages first and installs them then' '
  sed "s/^[0-9.]* //" "${S}/apt-upgrade.txt" | redgres_apt_progress 400
  grows; grep -q "^[0-9]* downloading [1-6] of 6$" "${W}/work"; grep -q " installing libc6$" "${W}/work"
  [[ "$(grep downloading "${W}/work" | tail -n1 | cut -d" " -f1)" -le 400 && "$(tail -n1 "${W}/work" | cut -d" " -f1)" -ge 950 ]]'
t 'packages with a colon, triggers and what is no number are no problem' '
  sed "s/^[0-9.]* //" "${S}/apt-install.txt" | redgres_apt_progress 400
  grows; grep -q " installing docker.io$" "${W}/work"
  printf "%s\n" "pmstatus:dpkg-exec:10.0:Running dpkg" "pmerror:x:5:no" "dlstatus:1:abc:x" "pmstatus:\$(id):50:x" "" "pmstatus:libc6:amd64:20.5:Unpacking" >"${W}/odd"
  : >"${W}/work"; redgres_apt_progress 400 <"${W}/odd"; [[ ! -s "${W}/work" ]] || { cat "${W}/work"; exit 1; }'
for system in 9 10; do
  t "dnf of AlmaLinux ${system} counts its downloads and then its steps" '
    cut -d" " -f2- "${S}/dnf'"${system}"'-upgrade.txt" >"${W}/in"
    REDGRES_DNF_CACHE="${W}/none"
    redgres_dnf_progress 400 <"${W}/in" >"${W}/out"; cmp "${W}/in" "${W}/out"
    grows; grep -q " downloading [0-9]* of [0-9]*$" "${W}/work"; grep -q " installing [a-z]" "${W}/work"; noted "950 removing the versions before"
    # Only the older one checks them again.
    [[ "'"${system}"'" == 10 ]] || noted "1000 checking the packages"
    ! grep "installing.*\.el" "${W}/work"'
done
t 'one big package of dnf is measured while it is loaded' '
  REDGRES_DNF_CACHE="${W}/cache"; mkdir -p "${W}/cache/base-1/packages" "${W}/cache/base-1/repodata"
  # What was there before the download does not count.
  head -c 5000000 /dev/zero >"${W}/cache/base-1/packages/old.rpm"; head -c 9000000 /dev/zero >"${W}/cache/base-1/repodata/list"
  feed() {
    printf "Total download size: 40 M\nInstalled size: 90 M\nDownloading Packages:\n"; sleep 1.5
    head -c 10485760 /dev/zero >"${W}/cache/base-1/packages/big.rpm.part"; printf "(1/2): "; sleep 2.5
    printf "small.rpm  1.0 MB/s | 9 kB 00:01\n"; head -c 41943040 /dev/zero >"${W}/cache/base-1/packages/big.rpm.part"; sleep 1.5
    printf -- "-----\nTotal    9 MB/s | 40 MB 00:04\nRunning transaction\n"
    printf "  Installing       : big-1.2-3.el9.x86_64      1/2 \n  Installing       : small-1.2-3.el9.x86_64      2/2 \nComplete!"
  }
  feed | redgres_dnf_progress 400 >"${W}/out"
  noted "0 downloading 0 of 40 MB"; noted "100 downloading 10 of 40 MB"; noted "400 downloading 40 of 40 MB"; noted "675 installing big"; grows
  # A line that came in two parts is still one line.
  grep -qx "(1/2): small.rpm  1.0 MB/s | 9 kB 00:01" "${W}/out"; [[ "$(wc -l <"${W}/out")" == 10 && "$(tail -n1 "${W}/out")" == "Complete!" ]]
  ! grep -q waiting "${W}/out"'
t 'dnf that waits for another one says so' '
  redgres_dnf_progress 400 <<<"Waiting for process with pid 4711 to finish." >/dev/null; noted "0 ${REDGRES_LOCK_NOTE}"'
t 'waiting updates are counted, and which are for security' '
  printf "#!/bin/sh\ncat %s/apt-simulate.txt\n" "${S}" >"${W}/apt"; chmod +x "${W}/apt"; REDGRES_APT_GET="${W}/apt" REDGRES_OS_FAMILY=debian
  redgres_count_updates; [[ "${REDGRES_UPDATES}/${REDGRES_UPDATES_SECURITY}" == "$(grep -c ^Inst "${S}/apt-simulate.txt")/$(grep -c "^Inst.*-security" "${S}/apt-simulate.txt")" ]]
  redgres_dnf_run() { case "$*" in *--security*) echo a.x86_64 ;; *) printf "a.x86_64\nb.noarch\na.x86_64\n" ;; esac; }; REDGRES_OS_FAMILY=rhel
  redgres_count_updates; [[ "${REDGRES_UPDATES}/${REDGRES_UPDATES_SECURITY}" == 2/1 ]]'
t 'a download is measured against the size after the last redirection' '
  printf "HTTP/2 302\r\ncontent-length: 0\r\n\r\nHTTP/2 200\r\nContent-Length: 8000000\r\n\r\n" >"${W}/headers"
  head -c 2000000 /dev/zero >"${W}/file"; sleep 1 & redgres_file_progress $! "${W}/file" "${W}/headers"; noted "250 downloading 2 of 8 MB"
  : >"${W}/work"; rm "${W}/headers"; sleep 0.5 & redgres_file_progress $! "${W}/file" "${W}/headers"; [[ ! -s "${W}/work" ]]'
t 'every pinned image has its size' '
  for image in "$(redgres_redis_image_pin 8.2)" "$(redgres_redis_image_pin 8.8)" "$(redgres_redis_image_pin 8.12)" "$(redgres_pgadmin_image_pin)" "$(redgres_redisinsight_image_pin)"; do
    bytes="$(redgres_image_bytes "${image}")"
    [[ "${bytes}" -gt 10000000 ]] || { echo "${image}"; exit 1; }
    # Docker keeps what it loaded and what that becomes, which is never less.
    [[ "$(redgres_image_room "${image}")" -gt "$((bytes * 2 / 1000000))" ]] || { echo "${image} takes more room"; exit 1; }
  done
  [[ "$(redgres_image_bytes redis:9@sha256:0)" == 0 ]]'
t 'an image is loaded only when it fits' '
  insight="$(redgres_redisinsight_image_pin)" admin="$(redgres_pgadmin_image_pin)"
  redgres_docker() {
    case "$1" in
      info) [[ ! -e "${W}/no-docker" ]] && echo "/srv/docker [[driver-type ${DRIVER}]]" ;;
      image) [[ -n "${HERE_NOW}" && "$3" == "${HERE_NOW}" ]] ;;
    esac
  }
  redgres_free_mb() { echo "$1" >>"${W}/folders"; printf "%s" "${FREE}"; }
  DRIVER=overlay2 HERE_NOW= FREE=1400; redgres_images_fit "${insight}"; [[ "$(cat "${W}/folders")" == /srv/docker ]]
  FREE=1399; fails redgres_images_fit "${insight}"
  redgres_images_fit "${insight}" || [[ "${REDGRES_ROOM}" == "/srv/docker has 1399 MB free, and 1400 MB are needed" ]]
  # Both together, unless one is there.
  FREE=2099; fails redgres_images_fit "${admin}" "${insight}"; FREE=2100; redgres_images_fit "${admin}" "${insight}"
  FREE=1200; HERE_NOW="${insight}"; redgres_images_fit "${admin}" "${insight}"
  # What is there needs nothing, and what nobody can say stops nobody.
  FREE=0; redgres_images_fit "${insight}"; redgres_images_fit redis/other:1; FREE=; redgres_images_fit "${admin}"
  # Without an answer of Docker it is the folder that everything of it is in.
  : >"${W}/no-docker"; [[ "$(redgres_image_folder)" == /var/lib ]]; rm "${W}/no-docker"
  DRIVER=io.containerd.snapshotter.v1; [[ "$(redgres_image_folder)" == "$([[ -d /var/lib/containerd ]] && echo /var/lib/containerd || echo /srv/docker)" ]]
  # The owner may have moved the folder of containerd. A line behind a section is another setting.
  for line in "root = \"${W}/moved here\"" "  root=\x27${W}/moved here\x27 # larger disk"; do
    printf "version = 2\n#root = \"/no\"\n${line}\n[grpc]\n  root = \"/no\"\n" >"${W}/config.toml"
    [[ "$(redgres_containerd_folder "${W}/config.toml")" == "${W}/moved here" ]]
  done
  printf "#root = \"/no\"\n[plugins]\nroot = \"/no\"\n" >"${W}/config.toml"
  [[ "$(redgres_containerd_folder "${W}/config.toml")" == /var/lib/containerd && "$(redgres_containerd_folder "${W}/none")" == /var/lib/containerd ]]
  redgres_containerd_folder() { mkdir -p "${W}/moved here"; printf "%s" "${W}/moved here"; }; [[ "$(redgres_image_folder)" == "${W}/moved here" ]]'
t 'a clone never installs versions that the newest release does not know' '
  while read -r REDGRES_RELEASE postgres_version redis_version; do
    fails redgres_refuse_unknown_versions || { echo "${REDGRES_RELEASE} ${postgres_version} ${redis_version}"; exit 1; }
    said "Redgres ${REDGRES_RELEASE} does not know PostgreSQL 19 and Redis 8.12. Choose PostgreSQL 18 and Redis 8.2"
  done <<<$'"'"'1.4.0 19 8.12\n1.4.0 19 8.2\n1.3.0 18 8.12'"'"'
  while read -r REDGRES_RELEASE postgres_version redis_version; do redgres_refuse_unknown_versions; done \
    <<<$'"'"'1.4.0 18 8.2\n1.4.1 19 8.12\n1.10.0 19 8.12\n0.0.0-dev.8401892c 19 8.12'"'"'
  REDGRES_RELEASE= postgres_version=19 redis_version=8.12; redgres_refuse_unknown_versions'
t 'an installation that goes on never starts an older Redis on newer data' '
  export REDGRES_REDIS_COMPOSE_FILE="${W}/redis-compose.yml"
  for now in 8.2 8.8 8.12; do for want in 8.2 8.8 8.12; do
    redgres_redis_compose_yaml "$(redgres_redis_image_pin "${now}")" >"${W}/redis-compose.yml"
    newest="$(printf "%s\n" "${now}" "${want}" | sort -V | tail -n 1)"
    [[ "$(redgres_newer_redis_image "$(redgres_redis_image_pin "${want}")")" == "$(redgres_redis_image_pin "${newest}")" ]] || { echo "${now} and ${want}"; exit 1; }
  done; done
  # Within a series the newer patch counts, and what is no image of Redgres does not.
  pin="$(redgres_redis_image_pin 8.12)"; other="@sha256:$(printf "a%.0s" {1..64})"
  for case in "redis:8.12.1${other} ${pin}" "redis:8.12.99${other} redis:8.12.99${other}" "redis:9 ${pin}" "valkey/valkey:9.0.0${other} ${pin}"; do
    printf "services:\n  redis:\n    image: %s\n" "${case% *}" >"${W}/redis-compose.yml"
    [[ "$(redgres_newer_redis_image "${pin}")" == "${case#* }" ]] || { echo "${case}"; exit 1; }
  done
  rm "${W}/redis-compose.yml"; [[ "$(redgres_newer_redis_image "${pin}")" == "${pin}" ]]'
t 'a download that does not fit does not begin' '
  redgres_images_fit() { REDGRES_ROOM="/x has 7 MB free, and 1400 MB are needed"; return 1; }
  redgres_live() { :; }; redgres_pull_image() { : >"${W}/pulled"; }
  fails redgres_live_pull "$(redgres_redisinsight_image_pin)" 71 "Redis Insight"
  grep -Fq "The disk is too full for Redis Insight: /x has 7 MB free, and 1400 MB are needed. Make room first" "${W}/fails.out"; [[ ! -e "${W}/pulled" ]]
  fails redgres_live_pull "$(redgres_redis_image_pin 8.12)" 100; grep -Fq "too full for Redis: " "${W}/fails.out"'

# Answers like the engine, with what it once answered. FILE holds the lines of a stream.
engine='
  export REDGRES_DOCKER_SOCKET="${W}/docker.sock"
  serve() { # STATUS FILE
    python3 - "$1" "$2" "${REDGRES_DOCKER_SOCKET}" "${W}/request" <<"PY" &
import socket, sys
status, file, path, request = sys.argv[1:]
server = socket.socket(socket.AF_UNIX); server.bind(path); server.listen()
client, _ = server.accept()
with open(request, "wb") as out: out.write(client.recv(65536))
client.sendall(f"HTTP/1.1 {status} X\r\nContent-Type: application/json\r\nTransfer-Encoding: chunked\r\n\r\n".encode())
for line in open(file, "rb"):
    client.sendall(f"{len(line):x}\r\n".encode() + line + b"\r\n")
client.sendall(b"0\r\n\r\n")
PY
    while [[ ! -S "${REDGRES_DOCKER_SOCKET}" ]]; do sleep 0.05; done
  }
  REDGRES_PROGRESS_DIR="${W}" REDGRES_PART=7
  # The file has only the last step. A pipe in its place gives all of them.
  pull() { rm -f "${W}/work"; mkfifo "${W}/work"; { exec 8<>"${W}/work"; } ; redgres_pull_image "$1" >"${W}/out" 2>&1 || rc=$?; }
  # The first one is there before the engine says a word.
  every() { timeout 1 cat <&8 >"${W}/raw" || true; [[ "$(head -n1 "${W}/raw")" == "7|0|connecting|." ]]; tail -n +2 "${W}/raw" >"${W}/all"; }
'
t 'a server without Docker is no reason to stop' "${engine}"'
  rm -f "${W}/work"; rc=0; redgres_pull_image "$(redgres_redis_image_pin 8.2)" >"${W}/out" 2>&1 || rc=$?; [[ "${rc}" -ne 0 ]]; grep -q "was not loaded" "${W}/out"
  fails redgres_pull_image redis:8.2; fails redgres_pull_image "redis:8.2@sha256:short"'
t 'an error of the engine is one' "${engine}"'
  printf "%s\n" "{\"status\":\"Pulling from library/redis\",\"id\":\"x\"}" "{\"error\":\"toomanyrequests: slow down\"}" >"${W}/in"
  serve 200 "${W}/in"; rc=0; redgres_pull_image "$(redgres_redis_image_pin 8.2)" >"${W}/out" 2>&1 || rc=$?
  [[ "${rc}" -ne 0 ]]; grep -q "toomanyrequests: slow down" "${W}/out"
  rm "${W}/docker.sock"; echo "{\"message\":\"no such image\"}" >"${W}/in"; serve 404 "${W}/in"; rc=0; redgres_pull_image "$(redgres_redis_image_pin 8.2)" >"${W}/out" 2>&1 || rc=$?
  [[ "${rc}" -ne 0 ]]; grep -q "answered 404.*no such image" "${W}/out"'
t 'an image that did not come is tried again before Docker Compose gets it' '
  redgres_live() { :; }; redgres_images_fit() { :; }; REDGRES_PULL_RETRY_SLEEP=0; redgres_part() { echo "part $1 $2" >>"${W}/parts"; }
  redgres_pull_image() { echo x >>"${W}/tries"; [[ "$(wc -l <"${W}/tries")" -ge "${good}" ]]; }
  one() { good="$1"; rm -f "${W}/tries" "${W}/parts"; redgres_live_pull redis:8.2@sha256:x 46 "Redis Insight" >"${W}/out"; echo "$(wc -l <"${W}/tries") $(cat "${W}/parts")"; }
  [[ "$(one 1)" == "1 part 46 starting Redis Insight" && "$(one 2)" == "2 part 46 starting Redis Insight" ]]
  # What Docker Compose downloads is not called starting.
  [[ "$(one 9)" == "2 part 46 downloading Redis Insight" ]]; grep -q "Docker Compose tries it now" "${W}/out"'
t 'an image is counted in bytes, and then unpacked' "${engine}"'
  cut -d" " -f2- "${S}/docker-pull.txt" >"${W}/in"; serve 200 "${W}/in"; rc=0; pull "$(redgres_redis_image_pin 8.2)"; [[ "${rc}" -eq 0 ]] || { cat "${W}/out"; exit 1; }
  grep -aq "^POST /images/create?fromImage=redis&tag=sha256%3A$(redgres_redis_image_pin 8.2 | sed "s/.*://") " "${W}/request"
  every
  # Of a layer that comes in one moment the engine does not say the size.
  cut -d"|" -f2 "${W}/all" | sort -nc; [[ "$(tail -n1 "${W}/all" | cut -d"|" -f2)" -ge 950 ]] || { tail -n3 "${W}/all"; exit 1; }
  [[ "$(grep -cx "7|[0-9]*|downloading [0-9]* of 5[25] MB|." "${W}/all")" -gt 9 ]] || { cat "${W}/all"; exit 1; }; grep -qx "7|5[0-9]*|unpacking|." "${W}/all"
  # Nothing but the lines without a layer goes into the log.
  [[ "$(wc -l <"${W}/out")" -le 5 ]] || { cat "${W}/out"; exit 1; }'
# Written by hand from the API: engines with the store of before 29 count what they unpack, too.
t 'an engine with the older store is counted, also when a part is there already' "${engine}"'
  printf "%s\n" "{\"status\":\"Pulling from library/redis\",\"id\":\"8.2.9\"}" "{\"status\":\"Already exists\",\"progressDetail\":{},\"id\":\"a\"}" \
    "{\"status\":\"Pulling fs layer\",\"progressDetail\":{},\"id\":\"b\"}" "{\"status\":\"Waiting\",\"progressDetail\":{},\"id\":\"b\"}" \
    "{\"status\":\"Downloading\",\"progressDetail\":{\"current\":5000000,\"total\":20000000},\"id\":\"b\"}" "{\"status\":\"Verifying Checksum\",\"progressDetail\":{},\"id\":\"b\"}" \
    "{\"status\":\"Extracting\",\"progressDetail\":{\"current\":10000000,\"total\":20000000},\"id\":\"b\"}" "{\"status\":\"Pull complete\",\"progressDetail\":{},\"id\":\"b\"}" >"${W}/in"
  serve 200 "${W}/in"; rc=0; pull "$(redgres_redis_image_pin 8.2)"; [[ "${rc}" -eq 0 ]]; every
  [[ "$(tr "\n" " " <"${W}/all")" == "7|0|downloading 52 MB|. 7|125|downloading 5 of 20 MB|. 7|500|unpacking|. 7|750|unpacking|. 7|1000|unpacking|. " ]] || { cat "${W}/all"; exit 1; }'
t 'after a download that broke off the engine says no bytes, and neither does the screen' "${engine}"'
  cut -d" " -f2- "${S}/docker-pull.txt" | grep -v "Download\|Extract\|complete" >"${W}/in"; serve 200 "${W}/in"; rc=0; pull "$(redgres_redis_image_pin 8.2)"; [[ "${rc}" -eq 0 ]]
  every; [[ "$(cat "${W}/all")" == "7|0|downloading 52 MB|." ]] || { cat "${W}/all"; exit 1; }'
t 'parts that are there do not make a small part the whole image' "${engine}"'
  printf "{\"status\":\"%s\",\"progressDetail\":%s,\"id\":\"%s\"}\n" "Pulling fs layer" {} a "Pulling fs layer" {} b "Pulling fs layer" {} c "Already exists" {} a \
    Downloading "{\"current\":3000000,\"total\":3000000}" b Downloading "{\"current\":1000000,\"total\":40000000}" c >"${W}/in"
  serve 200 "${W}/in"; rc=0; pull "$(redgres_redis_image_pin 8.2)"; [[ "${rc}" -eq 0 ]]; every
  [[ "$(tr "\n" " " <"${W}/all")" == "7|0|downloading 52 MB|. 7|28|downloading 3 of 52 MB|. 7|46|downloading 4 of 43 MB|. " ]] || { cat "${W}/all"; exit 1; }'

t 'the total comes from the weights and never goes over the whole' '
  REDGRES_STEP_WEIGHTS=(60 30 10)
  total() { redgres_total "$@"; [[ "${REDGRES_PERMILLE}" -eq "${want}" ]] || { echo "$* is ${REDGRES_PERMILLE}, not ${want}"; exit 1; }; }
  want=0; total -1 0 0 0; total 0 0 100 0; want=300; total 0 0 100 500; want=600; total 0 0 100 1000; total 1 0 40 0
  want=720; total 1 0 40 1000; want=1000; total 2 40 100 1000
  REDGRES_STEP_WEIGHTS=(); want=0; total -1 0 0 0'
t 'times read like times' '
  for pair in "0 0s" "4199 41s" "6000 1m 00s" "24800 4m 08s" "360000 1h 00m" "446000 1h 14m"; do
    redgres_time "${pair%% *}"; [[ "${REDGRES_TIME}" == "${pair#* }" ]] || { echo "${pair}: ${REDGRES_TIME}"; exit 1; }
  done
  for pair in "30m 1800" "1h30m 5400" "90s 90" "x 0" "- 0"; do [[ "$(redgres_duration_seconds "${pair%% *}")" == "${pair#* }" ]] || { echo "${pair}"; exit 1; }; done
  [[ "$(redgres_duration_seconds "")" == 0 ]]'
t 'the log is new for every run, for its owner alone, and the one before stays' '
  umask 022; redgres_log_open; redgres_log one; redgres_log_close; [[ "$(stat -c %a "${W}/install.log")" == 600 ]]
  redgres_log_open; redgres_log "two and a password=canary"; redgres_log three; redgres_log_close
  grep -q one "${W}/install.log.1"; grep -q three "${W}/install.log"; ! grep -q "one\|canary" "${W}/install.log"'
t 'a link in the place of the log is moved away and never followed' '
  echo keep >"${W}/target"; ln -s "${W}/target" "${W}/install.log"
  redgres_log_open; redgres_log three; redgres_log_close
  [[ "$(cat "${W}/target")" == keep && ! -L "${W}/install.log" && -L "${W}/install.log.1" ]]; grep -q three "${W}/install.log"
  redgres_log_open; redgres_log_close; [[ "$(cat "${W}/target")" == keep && ! -L "${W}/install.log.1" ]]
  rm -r "${W}"/install.log*; mkdir -p "${W}/install.log.1/x"; echo old >"${W}/install.log"; fails redgres_log_open; said "Nothing was changed"'
t 'the folder of the log belongs to its owner alone, and is no link' '
  export REDGRES_INSTALL_LOG="${W}/new/install.log"; redgres_log_open; redgres_log_close; [[ "$(stat -c %a "${W}/new")" == 700 && -s "${W}/new/install.log" ]]
  mkdir "${W}/elsewhere"; ln -s "${W}/elsewhere" "${W}/link"; export REDGRES_INSTALL_LOG="${W}/link/install.log"
  fails redgres_log_open; said "Nothing was changed"; [[ -z "$(ls "${W}/elsewhere")" ]]'
t 'of a failed command the lines that say something are shown' '
  printf "%s\n" "Reading package lists..." "Unpacking x" "E: Failed to fetch http://a/b  404  Not Found" "" "done" >"${W}/f"
  [[ "$(redgres_telling_lines "${W}/f" 4)" == "E: Failed to fetch http://a/b  404  Not Found" ]]
  printf "%s\n" a b "" c d e >"${W}/f"; [[ "$(redgres_telling_lines "${W}/f" 2)" == "$(printf "d\ne")" ]]'
t 'the marks follow the language of the caller' '
  export TERM=xterm; for wanted in "en_US.UTF-8 C.UTF-8" "de_DE.utf8 C.UTF-8" "C C" "POSIX C"; do [[ "$(redgres_ui_locale "${wanted% *}")" == "${wanted#* }" ]]; done
  TERM=linux; [[ "$(redgres_ui_locale en_US.UTF-8)" == C ]]'
t 'the pipe of the link belongs to root alone, and only a link comes out of it' '
  REDGRES_ORIGIN=http://203.0.113.10:8989 REDGRES_SQLITE_FILE="${W}/db"; redgres_finish_app_binary() { echo "${W}/redgres"; }
  program() { printf "%s\n" "#!/bin/bash" "[[ \"\$(stat -c %a \"\$7\")\" == 600 ]] || exit 3" "$1" >"${W}/redgres"; chmod +x "${W}/redgres"; }
  good=http://203.0.113.10:8989/setup#abcdefghijklmnopqrstuvwxyz0123456789-_ABCDE
  program "printf \"%s\\n\" \"${good}\" >\"\$7\""; redgres_make_setup_link; [[ "${REDGRES_SETUP_LINK}" == "${good}" && ! -e "${REDGRES_PROGRESS_DIR}/link" ]]
  for bad in "http://evil.example/setup#abcdefghijklmnopqrstuvwxyz0123456789" "${good}\$(id)" "http://203.0.113.10:8989/setup#short"; do
    program "printf \"%s\\n\" \"${bad//\$/\\\\\$}\" >\"\$7\""; rc=0; redgres_make_setup_link || rc=$?; [[ "${rc}" -ne 0 && -z "${REDGRES_SETUP_LINK}" ]] || { echo "${bad}"; exit 1; }
  done
  SECONDS=0; program "echo there is an account >&2; exit 1"; rc=0; redgres_make_setup_link 2>/dev/null || rc=$?; [[ "${rc}" -ne 0 && "${SECONDS}" -lt 5 ]]'
t 'each warning only where it is true' '
  redgres_env_value() { [[ "$1" != REDGRES_BOOTSTRAP_ALLOW_FROM ]] || printf "%s" "${allowed}"; }
  redgres_firewall_name() { printf UFW; }; redgres_ufw_on_off() { printf "%s" "${firewall_is}"; }; redgres_app_checks_bootstrap_source() { return 0; }
  redgres_restart_wanted() { return "${no_restart}"; }; redgres_service_started_at() { :; }; REDGRES_BOOTSTRAP_SOURCE_RESOLVED=1 REDGRES_BOOTSTRAP_ALLOW_FROM=""
  says() { local out; out="$(redgres_finish_warnings)"; [[ "$(grep -c . <<<"${out}")" -eq "$1" && "${out}" == *"$2"* ]] || { echo "${allowed}/${firewall_is}/${REDGRES_WAY}: ${out}"; exit 1; }; }
  REDGRES_WAY=public no_restart=1 firewall_is=off allowed=198.51.100.7; says 0 ""; firewall_is=on; says 0 ""
  allowed=""; says 1 "UFW is on and was told no address"; firewall_is=off; says 1 "Port 8989 is open to everyone"
  allowed=2001:db8::7; says 1 "Your address is IPv6"; no_restart=0; says 2 "want a restart"
  REDGRES_WAY=ssh allowed=""; says 1 "want a restart"'

python3 -B "${repo}/deploy/tests/progress_test.py" || failures=$((failures + 1))
[[ "${failures}" -eq 0 ]] || { printf '%s failed\n' "${failures}"; exit 1; }
