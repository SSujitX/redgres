#!/usr/bin/env bash
# Fail-closed update/rollback (OPS-005 Partial → live application binary path).
# Never source, eval, or print operator --release contents.
# Never print --to VERSION. Never reverse PostgreSQL/Redis/vault/credentials/DNS/schema.
# Live update extracts only the application binary under /opt/redgres (or REDGRES_OPT_ROOT).
set -euo pipefail

REDGRES_OPT_ROOT="${REDGRES_OPT_ROOT:-/opt/redgres}"
REDGRES_UNIT_PATH="${REDGRES_UNIT_PATH:-/etc/systemd/system/redgres.service}"

redgres_update_print_skip_matrix() {
  cat <<'EOF'
Update (read-only --dry-run; not Complete):
release: checksum-verified (not extracted)
checksum: verified (adjacent SHA256SUMS; signature/provenance not verified)
extract: skipped (/opt/redgres/releases not written)
symlink: skipped (current not switched)
sqlite_migrate: skipped
systemd: skipped (unit/credentials not written)
health_gate: skipped (GET /api/v1/healthz not probed; curl not invoked)
postgres_packages: skipped (not part of application update)
result=partial
EOF
}

redgres_rollback_print_skip_matrix() {
  cat <<'EOF'
Rollback (read-only --dry-run; not Complete):
target: accepted (unread; symlink not switched)
schema_compat: skipped (SQLite schema compatibility not checked)
symlink: skipped (current not switched)
config_restore: skipped
systemd: skipped (unit not restarted)
health_gate: skipped (GET /api/v1/healthz not probed; curl not invoked)
data_reversal: skipped (rollback never reverses PostgreSQL/Redis/vault/credentials/DNS/schema automatically)
result=partial
EOF
}

redgres_update_verify_checksum() {
  local release_path="$1"
  local release_dir release_name checksum_path
  local release_fd release_size checksum_fd checksum_size
  local checksum_snapshot checksum_raw line expected='' actual='' name digest matches=0
  local sha256_bin
  local -a sha256_prefix

  release_dir="${release_path%/*}"
  [[ -n "${release_dir}" ]] || release_dir='/'
  release_name="${release_path##*/}"
  checksum_path="${release_dir%/}/SHA256SUMS"

  redgres_open_trusted_readonly '--release' "${release_path}" release_fd release_size
  redgres_open_trusted_readonly 'SHA256SUMS' "${checksum_path}" checksum_fd checksum_size
  if [[ "${checksum_size}" -gt 65536 ]]; then
    redgres_close_trusted_fd "${checksum_fd}"
    redgres_close_trusted_fd "${release_fd}"
    redgres_die 'SHA256SUMS is too large'
  fi

  checksum_snapshot="$(/usr/bin/head -c "${checksum_size}" <&"${checksum_fd}"; builtin printf 'x')" || redgres_die 'SHA256SUMS is not readable'
  redgres_close_trusted_fd "${checksum_fd}"
  checksum_raw="${checksum_snapshot%x}"
  [[ "${#checksum_raw}" -eq "${checksum_size}" ]] || redgres_die 'SHA256SUMS contains NUL'

  while IFS= read -r line || [[ -n "${line}" ]]; do
    line="${line%$'\r'}"
    [[ -n "${line}" ]] || continue
    if [[ ! "${line}" =~ ^([0-9a-f]{64})\ \ ([A-Za-z0-9._-]+)$ ]]; then
      redgres_close_trusted_fd "${release_fd}"
      redgres_die 'SHA256SUMS has invalid syntax'
    fi
    digest="${BASH_REMATCH[1]}"
    name="${BASH_REMATCH[2]}"
    [[ "${name}" != '.' && "${name}" != '..' ]] || redgres_die 'SHA256SUMS has an unsafe member name'
    if [[ "${name}" == "${release_name}" ]]; then
      expected="${digest}"
      matches=$((matches + 1))
    fi
  done <<< "${checksum_raw}"
  [[ "${matches}" -eq 1 ]] || redgres_die 'SHA256SUMS must contain exactly one release entry'

  redgres_ensure_trusted_sha256sum || redgres_die 'trusted sha256sum is unavailable'
  sha256_bin="${REDGRES_SHA256SUM_BIN}"
  sha256_prefix=("${REDGRES_SHA256SUM_PREFIX_ARGS[@]}")
  redgres_validate_trusted_path 'sha256sum' "${sha256_bin}" executable
  actual="$("${sha256_bin}" "${sha256_prefix[@]}" <&"${release_fd}")" || redgres_die 'release checksum could not be computed'
  redgres_close_trusted_fd "${release_fd}"
  actual="${actual%% *}"
  [[ "${actual}" =~ ^[0-9a-f]{64}$ && "${actual}" == "${expected}" ]] || redgres_die 'release checksum verification failed'
}

# PATH is validated again and read only for SHA-256 verification. It is never
# extracted or printed in this Partial dry-run.
redgres_update_dry_run() {
  local release_path="$1"
  redgres_update_verify_checksum "${release_path}"
  redgres_update_print_skip_matrix
}

# VERSION already validated as path-safe; do not print it.
redgres_rollback_dry_run() {
  redgres_rollback_print_skip_matrix
}

# Reject empty, slash, or '.' / '..' as a path component. Do not echo VERSION.
# bash parameters cannot contain NUL; a $'\0' glob would match every string.
redgres_rollback_version_ok() {
  local version="$1"
  if [[ -z "${version}" ]]; then
    return 1
  fi
  case "${version}" in
    */*) return 1 ;;
    .|..) return 1 ;;
  esac
  return 0
}

redgres_opt_releases_dir() {
  printf '%s/releases' "${REDGRES_OPT_ROOT}"
}

# Installer umask is 077, so mkdir would be 0700 and User=redgres could not exec.
redgres_chmod_opt_layout() {
  local dest="$1"
  local root="${REDGRES_OPT_ROOT}"
  local releases
  releases="$(redgres_opt_releases_dir)"
  /usr/bin/mkdir -p "${releases}" "${dest}"
  /usr/bin/chmod 755 "${root}" "${releases}" "${dest}"
  if [[ "${EUID}" -eq 0 ]]; then
    /usr/bin/chown root:root "${root}" "${releases}" "${dest}"
  fi
}

redgres_opt_current_link() {
  printf '%s/current' "${REDGRES_OPT_ROOT}"
}

redgres_version_from_release_basename() {
  local base="$1"
  # redgres_0.1.0_linux_amd64.tar.gz or redgres_v0.1.0_linux_amd64.tar.gz
  if [[ "${base}" =~ ^redgres_(v?[0-9][A-Za-z0-9._-]*)_linux_amd64\.tar\.gz$ ]]; then
    printf '%s' "${BASH_REMATCH[1]}"
    return 0
  fi
  return 1
}

redgres_read_version_file() {
  local version_path="$1"
  local raw
  [[ -f "${version_path}" && ! -L "${version_path}" ]] || redgres_die 'VERSION file is missing'
  raw="$(/usr/bin/tr -d '\r\n' <"${version_path}")" || redgres_die 'VERSION file is not readable'
  redgres_rollback_version_ok "${raw}" || redgres_die 'VERSION file is not a path-safe token'
  printf '%s' "${raw}"
}

redgres_extract_release_staging() {
  local release_path="$1"
  local staging="$2"
  local tar_bin='/usr/bin/tar'
  redgres_validate_trusted_path 'tar' "${tar_bin}" executable
  /usr/bin/mkdir -p "${staging}"
  # Extract only expected member names; refuse absolute/parent paths via --restrict if available.
  if /usr/bin/grep -q -- '--restrict' <<<"$("${tar_bin}" --help 2>&1)"; then
    "${tar_bin}" --restrict --no-same-owner -xzf "${release_path}" -C "${staging}"
  else
    "${tar_bin}" --no-same-owner -xzf "${release_path}" -C "${staging}"
  fi
}

# A release is unpacked twice, for a moment: in the temporary folder and below /opt/redgres.
# PostgreSQL stops when the disk is full, so it has to fit before that, with some room left.
# ARGS: ARCHIVE STAGING
REDGRES_UPDATE_SPARE_MB=100
redgres_need_update_room() {
  local below size need
  declare -F redgres_free_mb >/dev/null 2>&1 || return 0
  below="$(redgres_opt_releases_dir)"
  # An archive that cannot be read is told by tar.
  size="$(/usr/bin/gzip -dc -- "$1" 2>/dev/null | /usr/bin/wc -c)" || return 0
  size=$((size / 1048576 + 1))
  need=$((size + REDGRES_UPDATE_SPARE_MB))
  if [[ "$(/usr/bin/stat -c %d "$2")" == "$(/usr/bin/stat -c %d "${below}")" ]]; then
    need=$((need + size))
  else
    redgres_need_free "$2" "${size}"
  fi
  redgres_need_free "${below}" "${need}"
}

# ARGS: FOLDER MB
redgres_need_free() {
  local free
  free="$(redgres_free_mb "$1")"
  [[ ! "${free}" =~ ^[0-9]+$ ]] || ((free >= $2)) ||
    redgres_die "The disk is too full for this version of Redgres: $1 has ${free} MB free, and $2 MB are needed. Nothing was changed. Make room first"
}

# Without -x: that says no to every program where /tmp is mounted noexec. Nothing is started
# here, and redgres_stage_release_dir gives it the right.
redgres_locate_extracted_binary() {
  local staging="$1"
  if [[ -f "${staging}/redgres" && ! -L "${staging}/redgres" ]]; then
    printf '%s' "${staging}/redgres"
    return 0
  fi
  local nested
  nested="$(/usr/bin/find "${staging}" -maxdepth 2 -type f -name redgres 2>/dev/null | /usr/bin/head -n 1 || true)"
  [[ -n "${nested}" && ! -L "${nested}" ]] || redgres_die 'release archive is missing redgres binary'
  printf '%s' "${nested}"
}

redgres_locate_extracted_version() {
  local staging="$1"
  local bin_dir version_path
  if [[ -f "${staging}/VERSION" && ! -L "${staging}/VERSION" ]]; then
    printf '%s' "${staging}/VERSION"
    return 0
  fi
  bin_dir="$(/usr/bin/dirname "$(redgres_locate_extracted_binary "${staging}")")"
  version_path="${bin_dir}/VERSION"
  [[ -f "${version_path}" && ! -L "${version_path}" ]] || redgres_die 'release archive is missing VERSION'
  printf '%s' "${version_path}"
}

redgres_write_unit_file() {
  local binary_path="$1"
  local unit_path="${REDGRES_UNIT_PATH}"
  /usr/bin/mkdir -p "$(/usr/bin/dirname "${unit_path}")"
  if declare -F redgres_app_unit_body >/dev/null 2>&1; then
    redgres_app_unit_body "${binary_path}" >"${unit_path}.next" || return 1
    redgres_unit_file_ready "${unit_path}"
    return $?
  fi
  cat >"${unit_path}.next" <<EOF || return 1
[Unit]
Description=Redgres control plane
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
User=redgres
Group=redgres
UMask=0077
EnvironmentFile=-/etc/redgres/redgres.env
ExecStart=${binary_path} serve
Restart=on-failure
RestartSec=3
NoNewPrivileges=true
ProtectSystem=strict
ProtectHome=true
PrivateTmp=true
ReadWritePaths=/var/lib/redgres /etc/redgres

[Install]
WantedBy=multi-user.target
EOF
  redgres_unit_file_ready "${unit_path}"
}

# Beside, then renamed: a power failure must not leave an empty unit.
redgres_unit_file_ready() {
  /usr/bin/sync "$1.next" && /usr/bin/mv -fT -- "$1.next" "$1"
}

redgres_healthz_url() {
  local address
  if [[ -n "${REDGRES_HEALTHZ_URL:-}" ]]; then
    printf '%s' "${REDGRES_HEALTHZ_URL}"
    return 0
  fi
  address="$(redgres_env_value REDGRES_ADDRESS "$(redgres_settings_file)")"
  # The web process can write to that file. The name could lead to ::1, which nobody holds.
  [[ "${address}" =~ ^(127(\.[0-9]{1,3}){3}|localhost|\[::1\]):[0-9]{1,5}$ ]] || address=127.0.0.1:8790
  printf 'http://%s/api/v1/healthz' "${address/#localhost/127.0.0.1}"
}

# ARGS: URL. Whether an answer from there can come from the console. While root holds the port and
# no console runs, a question only waits (ADR-038). And a program of another account that has the
# port answers whatever it likes.
redgres_console_has_port() {
  local at="${1#http://}" own uid
  at="${at%%/*}"
  { ! systemctl is-active --quiet redgres-console.socket || systemctl is-active --quiet redgres.service; } 2>/dev/null || return 1
  own="$(id -u redgres 2>/dev/null || true)"
  while read -r uid; do
    [[ "${uid}" == 0 || "${uid}" == "${own}" ]] || return 1
  done < <(ss -Hltne "sport = :${at##*:}" 2>/dev/null | awk -v at="${at}" '
    { port = at; sub(/^.*:/, ":", port); all = at ~ /^\[/ ? "[::]" : "0.0.0.0"; sub(/%[^:\]]*/, "", $4) }
    $4 == at || $4 == all port || $4 == "*" port { print match($0, / uid:[0-9]+/) ? substr($0, RSTART + 5, RLENGTH - 5) : 0 }')
}

# Bash asks itself where the owner has removed curl: an update that nobody looked at is
# never called done. ARGS: [SERVICE]. With one, whether the console gets into it.
redgres_healthz_answers() {
  local url
  url="$(redgres_healthz_url)${1:+?service=$1}"
  [[ -n "${REDGRES_HEALTHZ_URL:-}" ]] || redgres_console_has_port "${url}" || return 1
  if [[ -x /usr/bin/curl ]]; then
    /usr/bin/curl -fsS --connect-timeout 2 --max-time 8 "${url}" >/dev/null 2>&1
    return $?
  fi
  [[ "${url}" =~ ^http://([^/:]+):([0-9]+)(/.*)$ ]] || return 1
  # shellcheck disable=SC2016 # for the other bash
  /usr/bin/timeout 8 /usr/bin/bash -c 'exec 3<>"/dev/tcp/$1/$2" && printf "GET %s HTTP/1.0\r\nHost: %s:%s\r\n\r\n" "$3" "$1" "$2" >&3 &&
    IFS= read -r line <&3 && [[ "${line}" == HTTP/1.?" 200"* ]]' _ "${BASH_REMATCH[@]:1}" >/dev/null 2>&1
}

# ARGS: [TRIES [SERVICE...]]. Since 1.6.1 the console runs also while PostgreSQL or Redis do
# not answer, so whoever wants to know whether it gets into them has to name them.
redgres_probe_healthz() {
  local i service missing started="${SECONDS}"
  if [[ "${REDGRES_SKIP_HEALTHZ:-}" == "1" ]]; then
    redgres_log 'health_gate: skipped (REDGRES_SKIP_HEALTHZ=1)'
    return 0
  fi
  for ((i = 0; i < ${1:-30}; i++)); do
    missing=''
    for service in '' "${@:2}"; do
      redgres_healthz_answers "${service}" || { missing="${service:-healthz}"; break; }
    done
    if [[ -z "${missing}" ]]; then
      redgres_log 'health_gate: ok'
      return 0
    fi
    # One that starts and hangs, or ends at once, keeps every question waiting.
    [[ "${missing}" != healthz ]] || ((SECONDS - started < 3 * ${1:-30})) || break
    /usr/bin/sleep 1
  done
  case "${missing}" in
    postgres) redgres_log 'health_gate: the console does not get into PostgreSQL' ;;
    redis) redgres_log 'health_gate: the console does not get into Redis' ;;
    *) redgres_log 'health_gate: GET /api/v1/healthz failed' ;;
  esac
  return 1
}

# ARGS: HOST PORT
redgres_listens() {
  # shellcheck disable=SC2016 # for the other bash
  /usr/bin/timeout 3 /usr/bin/bash -c 'exec 3<>"/dev/tcp/$1/$2"' _ "$1" "$2" 2>/dev/null
}

# The next two ask for a console that cannot say it itself. An open port is not enough: a Redis
# that hangs, or a PostgreSQL without a free connection, keeps one before 1.6.1 from starting.
# The console can still run here, and whoever took it over could stop every process of its
# account for good. So root asks, and signs in only where everything is as the installer made it.
redgres_postgres_lets_in() {
  local at port
  port="$(redgres_env_value REDGRES_POSTGRES_PORT)"
  at="$(redgres_env_value REDGRES_POSTGRES_HOST):${port:-5432}"
  # Neither the folder of a socket nor a list of servers.
  [[ "${at}" =~ ^([^/,]+):([0-9]+)$ ]] || return 0
  redgres_listens "${BASH_REMATCH[@]:1}" || return 1
  [[ "${at} $(redgres_env_value REDGRES_POSTGRES_USER)" != '127.0.0.1:5432 redgres_admin' ]] || redgres_postgres_signs_in
}

# While PostgreSQL is down, any account of the server can listen on its port, and ask for the
# password in clear. With SCRAM it does not learn it, and bound to the certificate it cannot
# hand the sign-in on.
redgres_postgres_signs_in() {
  local password
  password="$(redgres_first_line "$(redgres_etc_dir)/postgres.pass")"
  [[ -n "${password}" ]] || return 0
  PGPASSWORD="${password}" PGREQUIREAUTH=scram-sha-256 PGCHANNELBINDING=require PGCONNECT_TIMEOUT=5 PGOPTIONS='-c search_path=pg_catalog' /usr/bin/timeout 10 \
    /usr/bin/psql -wXAtq -h 127.0.0.1 -p 5432 -U redgres_admin -d postgres -c 'SELECT 1' </dev/null >/dev/null 2>&1 ||
    [[ $? -eq 127 ]] # without psql nobody can ask
}

redgres_redis_lets_in() {
  local file url password port answer
  file="$(redgres_env_value REDGRES_REDIS_ADMIN_URL_FILE)"
  url="$(redgres_first_line "${file}")"
  if [[ "${file}" != "$(redgres_etc_dir)/redis.url" || ! "${url}" =~ ^redis://default:([A-Za-z0-9%]+)@127\.0\.0\.1:([0-9]+)/ ]]; then
    # One of the owner. The console takes 6379 where no port stands, too.
    url="${url#*://}" url="${url%%[/?#]*}" url="${url##*@}"
    [[ "${url}" == *:* ]] || url+=:6379
    [[ ! "${url}" =~ ^\[?([^]]+)\]?:([0-9]+)$ ]] || redgres_listens "${BASH_REMATCH[@]:1}"
    return $?
  fi
  password="${BASH_REMATCH[1]}" port="${BASH_REMATCH[2]}"
  # The way back from redgres_redis_url_encode.
  password="${password//%2B/+}" password="${password//%2F//}" password="${password//%3D/=}" password="${password//%25/%}"
  redgres_listens 127.0.0.1 "${port}" || return 1
  [[ "${port}" == 6380 ]] || return 0
  # Asked in the container: on the port anybody can listen while Redis is down, and it wants the
  # password in clear. Through the standard input, because everybody can read arguments.
  answer="$(printf 'AUTH "%s"\nPING\n' "${password}" | REDGRES_DOCKER_LIMIT=8 redgres_docker exec -i redgres-redis redis-cli \
    -h 127.0.0.1 --raw --no-auth-warning 2>/dev/null)" && [[ "${answer}" == $'OK\nPONG' ]]
}

# ARGS: FILE. Its first line, or nothing. The web process can write to the settings that name it, and
# into some files of the installer. So it has to be in a folder, such as that of the installer, in
# which nobody except root can put a link or a pipe in its place.
redgres_first_line() {
  [[ "${1%/*}" == "$(redgres_etc_dir)" || "$(redgres_folder_account "${1%/*}")" == root ]] || return 0
  [[ -f "$1" && ! -L "$1" ]] || return 0
  /usr/bin/dd "if=$1" bs=4K count=1 iflag=nofollow,nonblock status=none 2>/dev/null | /usr/bin/tr -d '\000' | /usr/bin/sed -n 1p || true
}

# Prints those of PostgreSQL and Redis that the console does not get into. One that does not
# run cannot say it. One before 1.6.1 does not know the question and says yes to any, also to
# one after nothing.
redgres_silent_services() {
  local service knows=''
  if redgres_healthz_answers && ! redgres_healthz_answers none; then knows=1; fi
  for service in postgres redis; do
    if [[ -n "${knows}" ]]; then
      ! redgres_healthz_answers "${service}" || continue
    else
      ! "redgres_${service}_lets_in" || continue
    fi
    printf '%s ' "${service}"
  done
}

redgres_settings_file() {
  printf '%s' "${REDGRES_ENV_FILE:-${REDGRES_RUNTIME_ROOT_PREFIX:-}/etc/redgres/redgres.env}"
}

# ARGS: FILE. Stdin becomes the settings, with the owner and mode of the installer.
redgres_put_settings() {
  local file="$1" tmp
  tmp="$(/usr/bin/mktemp "${file}.XXXXXX")" || return 1
  if /usr/bin/cat >"${tmp}" && /usr/bin/chmod 660 "${tmp}"; then
    /usr/bin/chown root:redgres "${tmp}" 2>/dev/null || true
    /usr/bin/sync -- "${tmp}" && /usr/bin/mv -fT -- "${tmp}" "${file}" && return 0
  fi
  /usr/bin/rm -f -- "${tmp}"
  return 1
}

# The web process can write to redgres.env, and nothing it writes may keep root from
# an update. What no setting looks like goes, before any other step reads the file:
# zero bytes, lines above 8 KB, everything after 256 KB. The service could not start
# with it either.
redgres_env_sane() {
  local file size
  file="$(redgres_settings_file)"
  [[ -f "${file}" && ! -L "${file}" ]] || return 0
  size="$(/usr/bin/stat -c %s -- "${file}")" || return 0
  if [[ "${size}" -le 262144 && "$(/usr/bin/tr -d '\000' <"${file}" | /usr/bin/wc -c)" -eq "${size}" ]] &&
    LC_ALL=C /usr/bin/awk 'length($0) > 8192 { bad = 1 } END { exit bad }' "${file}"; then
    return 0
  fi
  /usr/bin/head -c 262144 -- "${file}" | /usr/bin/tr -d '\000' | LC_ALL=C /usr/bin/awk 'length($0) <= 8192' | redgres_put_settings "${file}" || {
    redgres_log "${file} holds more than settings, and that part could not be removed"
    return 0
  }
  redgres_log "${file} held more than settings: zero bytes, or a line or a size no setting has. That part was removed"
}

# The settings this version runs with, for the next update. Only root can change them here.
redgres_keep_settings() {
  local file
  file="$(redgres_settings_file)"
  [[ ! -f "${file}" ]] || /usr/bin/install -m 0600 -- "${file}" "${REDGRES_OPT_ROOT}/.last-settings" || true
}

# What the installer itself writes on a full server, with what root's own record says
# about it. Nobody is asked for an address: the update would wait for the answer.
redgres_installer_settings() (
  targets="${REDGRES_ETC_DIR:-/etc/redgres}/tls-targets"
  [[ -s "${REDGRES_ETC_DIR:-/etc/redgres}/postgres.pass" && -s "${REDGRES_ETC_DIR:-/etc/redgres}/redis.url" ]] || exit 1
  declare -F redgres_write_default_env >/dev/null 2>&1 || exit 1
  dir="$(/usr/bin/mktemp -d "${REDGRES_OPT_ROOT}/.settings.XXXXXX")" || exit 1
  trap '/usr/bin/rm -rf -- "${dir}"' EXIT
  # Where a version is not known the service takes any that it supports.
  postgres_version="$(/usr/bin/sed -n 's#^postgres_cluster=\([0-9]*\)/main$#\1#p' "${targets}" 2>/dev/null || true)"
  redis_version='' REDGRES_ENV_FILE="${dir}/env"
  ! /usr/bin/grep -qsx 'pgbouncer=1' "${targets}" || redgres_pgbouncer_listen=1
  redgres_prompt_bootstrap_allow_ip() { return 1; }
  redgres_write_default_env >/dev/null
  # Empty would let everybody reach port 8989.
  /usr/bin/sed 's/^REDGRES_BOOTSTRAP_ALLOW_FROM=$/&127.0.0.1/' "${dir}/env"
)

# A setting can look right and still keep the service down: a wrong port, another
# server. Then the last settings that worked are tried; those of the installer only
# when there are none, because after them it is the version that does not work.
# Succeeds when the service answers and gets into PostgreSQL and Redis.
redgres_probe_or_former_settings() {
  local file url from
  redgres_probe_healthz 30 postgres redis && return 0
  file="$(redgres_settings_file)"
  [[ -f "${file}" && ! -L "${file}" ]] || return 1
  ! redgres_only_the_service "${file}" "${REDGRES_OPT_ROOT}/.last-settings" || return 1
  url="$(redgres_env_value REDGRES_BASE_URL "${file}")"
  /usr/bin/rm -f -- "${file}.trial"
  # Those of the owner stand here until this is decided, see redgres_settings_back.
  if ! { /usr/bin/cp --preserve=mode,ownership,timestamps -- "${file}" "${file}.tried.next" && /usr/bin/sync -- "${file}.tried.next" &&
    /usr/bin/mv -fT -- "${file}.tried.next" "${file}.tried"; }; then
    /usr/bin/rm -f -- "${file}.tried.next"
    return 1
  fi
  for from in last installer; do
    if [[ "${from}" == last ]]; then
      [[ -f "${REDGRES_OPT_ROOT}/.last-settings" ]] || continue
      ! redgres_same_file "${REDGRES_OPT_ROOT}/.last-settings" "${file}.tried" || continue
      redgres_put_settings "${file}" <"${REDGRES_OPT_ROOT}/.last-settings" || continue
    else
      [[ ! -f "${REDGRES_OPT_ROOT}/.last-settings" ]] || break
      redgres_installer_settings | redgres_put_settings "${file}" || continue
    fi
    if [[ "${url}" =~ ^https://[A-Za-z0-9.-]+$ ]]; then
      # The domain works since then, and port 8989 is closed for good.
      { LC_ALL=C /usr/bin/grep -avE '^REDGRES_(BASE_URL|BOOTSTRAP_ADDRESS|COOKIE_SECURE)=' "${file}"
        printf '%s\n' "REDGRES_BASE_URL=${url}" 'REDGRES_BOOTSTRAP_ADDRESS=' 'REDGRES_COOKIE_SECURE=true'; } | redgres_put_settings "${file}" || continue
    fi
    if declare -F redgres_ensure_domain_secret_env >/dev/null 2>&1; then
      redgres_ensure_domain_secret_env "${file}" || true
    fi
    if declare -F redgres_ensure_backup_env >/dev/null 2>&1; then
      redgres_ensure_backup_env "${file}" || true
    fi
    if declare -F redgres_env_ensure_lines >/dev/null 2>&1; then
      # An update writes these before the restart, and changes pgAdmin, Redis Insight and Redis to match.
      { LC_ALL=C /usr/bin/grep -axF -e 'REDGRES_PGADMIN_GATE_SECRET_FILE=/var/lib/redgres/secrets/pgadmin.gate' \
        -e 'REDGRES_TOOL_GATE_REDISINSIGHT_SOCKET=/var/lib/redgres/redisinsight-door/http.sock' \
        -e 'REDGRES_REDIS_CONTAINER_ADDRESS=redgres-redis:6379' "${file}.tried" || true; } | redgres_env_ensure_lines "${file}" || true
    fi
    redgres_put_settings "${file}.trial" <"${file}" || true
    systemctl restart redgres.service >/dev/null 2>&1 || true
    if redgres_probe_healthz 30 postgres redis; then
      /usr/bin/mv -fT -- "${file}.tried" "${file}.refused" || true
      /usr/bin/rm -f -- "${file}.trial"
      redgres_log "settings: Redgres did not work with ${file}, so it runs with the settings of the ${from/last/last update}. The former file is ${file}.refused: compare the two, and add what you miss"
      return 0
    fi
  done
  # The console has the others in its memory, and would look for a server that no file names.
  ! redgres_settings_back || systemctl restart redgres.service >/dev/null 2>&1 || true
  return 1
}

# Brings the settings of the owner back when others were only tried. A run can be cut off in that
# time, and the next one must not take what it finds for his. That can be weeks later, and what he
# or the console changed since then stays: NAME.trial says what the run itself had put there.
# Fails when there is nothing to do.
redgres_settings_back() {
  local file
  file="$(redgres_settings_file)"
  [[ -f "${file}.tried" ]] || return 1
  if [[ ! -f "${file}.trial" ]] || redgres_same_file "${file}.trial" "${file}"; then
    /usr/bin/mv -fT -- "${file}.tried" "${file}" || return 1
    redgres_log "${file} is again as it was before: other settings were only tried"
  else
    /usr/bin/mv -fT -- "${file}.tried" "${file}.refused" || return 1
    redgres_log "settings: ${file} was changed after a run that was cut off, so it stays. The file from before that run is ${file}.refused: compare the two, and add what you miss"
  fi
  /usr/bin/rm -f -- "${file}.trial"
}

# ARGS: FILE LAST_SETTINGS. Whether the console runs and nothing is missing but a service that both
# name, and that does not let root in either: then other settings do not help. Where root gets in
# and the console does not, a line can be to blame that systemd or the driver reads and nothing here
# does, such as one of PGOPTIONS. The web process could keep every update away with that.
redgres_only_the_service() {
  local service
  redgres_healthz_answers && redgres_same_services "$1" "$2" || return 1
  for service in postgres redis; do
    redgres_healthz_answers "${service}" || ! "redgres_${service}_lets_in" || return 1
  done
}

# ARGS: FILE FILE. Whether both lead to the same PostgreSQL and Redis, in the same way.
redgres_same_services() {
  local lines='^REDGRES_(POSTGRES_(HOST|PORT|DATABASE|USER|PASSWORD_FILE|SSLMODE|SSLROOTCERT|EXPECTED_MAJOR)|REDIS_(ADMIN_URL_FILE|ALLOW_PLAINTEXT|EXPECTED_SERIES))='
  [[ -f "$1" && -f "$2" && "$(LC_ALL=C /usr/bin/grep -aE "${lines}" "$1")" == "$(LC_ALL=C /usr/bin/grep -aE "${lines}" "$2")" ]]
}

redgres_answers() {
  if [[ "${REDGRES_OPT_ROOT}" != "/opt/redgres" ]]; then
    redgres_probe_healthz
    return $?
  fi
  if redgres_probe_or_former_settings; then
    redgres_keep_settings
    return $?
  fi
  redgres_silent_as_before
}

# Whether the console runs and lacks nothing but what it lacked before. An update is not to
# blame for that, and going back would not help. It may be the way to the repair.
redgres_silent_as_before() {
  local service silent names='' rest='Everything else is done. Sign in to the console: Overview says what is wrong.'
  [[ -n "${REDGRES_SILENT_BEFORE:-}" ]] || return 1
  redgres_probe_healthz || return 1
  silent="$(redgres_silent_services)"
  for service in ${silent}; do
    [[ " ${REDGRES_SILENT_BEFORE}" == *" ${service} "* ]] || return 1
    names+="${names:+ and }${service}"
  done
  # After an update that failed "everything else is done" would be wrong.
  [[ -n "${names}" && -z "${going_back:-}" ]] || return 0
  # An update also sets up things in PostgreSQL. A rollback does not.
  if [[ "${names}" == postgres* && "${REDGRES_ROLLBACK_GUARD:-0}" != 1 ]]; then
    rest='Sign in to the console: Overview says what is wrong. When PostgreSQL answers again, run the same command with --repair: the update sets up something there, too.'
  fi
  names="${names/postgres/PostgreSQL}"
  printf '%s\n' '' "NOTICE: Redgres does not get into ${names/redis/Redis}. That was so before, too." "${rest}" ''
}

# ARGS: PREVIOUS_RELEASE. The web process can stand in the way of their folders, which
# must not keep a running server from an update.
redgres_update_expert_tools() {
  if [[ "${REDGRES_EXPERT_TOOLS_OPTIONAL:-}" == "1" || -n "$1" ]]; then
    ( redgres_ensure_expert_tools ) || redgres_log 'expert tools: compose not fully applied'
  else
    redgres_ensure_expert_tools || redgres_die 'expert tools compose failed'
  fi
}

# Whether pgAdmin and Redis Insight of this server are the installer's to update.
redgres_updates_expert_tools() {
  [[ "${REDGRES_OPT_ROOT}" == "/opt/redgres" ]] || return 1
  declare -F redgres_ensure_expert_tools >/dev/null 2>&1 || return 1
  command -v docker >/dev/null 2>&1 || return 1
  if [[ "${REDGRES_EXPERT_TOOLS_IF_MANAGED:-}" == "1" && ! -f /etc/redgres/expert-tools-compose.yml ]]; then
    redgres_log 'expert tools: not managed on this host; skipped'
    return 1
  fi
}

redgres_snapshot_rollback_runtime() {
  local release_dir="$1" snapshot tmp name path
  [[ -n "${release_dir}" && -d "${release_dir}" ]] || return 0
  snapshot="${release_dir}/.rollback-runtime"
  # The date of the directory says when this release was last left, also when its
  # snapshot is older. redgres_prune_releases goes by it.
  /usr/bin/touch -c -- "${release_dir}" || return 1
  [[ ! -e "${snapshot}" ]] || return 0
  tmp="$(/usr/bin/mktemp -d "${release_dir}/.rollback-runtime.XXXXXX")" || return 1
  while IFS='|' read -r name path; do
    path="${REDGRES_RUNTIME_ROOT_PREFIX:-}${path}"
    if [[ "${name}" == "env" && -f "${path}" && ! -L "${path}" ]]; then
      # The last line is the one that counts for the service.
      if /usr/bin/grep -a '^REDGRES_TLS_ISSUE_RESULT_FILE=' "${path}" | /usr/bin/tail -n1 >"${tmp}/${name}"; then
        /usr/bin/chmod 0600 "${tmp}/${name}"
      else
        /usr/bin/rm -f -- "${tmp}/${name}"
        : >"${tmp}/${name}.absent"
      fi
    elif [[ -f "${path}" && ! -L "${path}" ]]; then
      /usr/bin/cp --preserve=mode,ownership,timestamps -- "${path}" "${tmp}/${name}" || return 1
    else
      : >"${tmp}/${name}.absent"
    fi
  done <<'EOF'
env|/etc/redgres/redgres.env
issue-helper|/usr/libexec/redgres/issue-tls.sh
renew-hook|/etc/letsencrypt/renewal-hooks/deploy/redgres-copy-certs.sh
issue-service|/etc/systemd/system/redgres-tls-issue.service
issue-path|/etc/systemd/system/redgres-tls-issue.path
EOF
  /usr/bin/chown -R root:root "${tmp}" 2>/dev/null || true
  /usr/bin/mv -T -- "${tmp}" "${snapshot}"
}

redgres_restore_rollback_runtime() {
  local release_dir="$1" snapshot name path source tmp txn index commit_count=0 fail_after
  local -a restore_paths=() restore_staged=() current_backups=() current_present=()
  snapshot="${release_dir}/.rollback-runtime"
  [[ -d "${snapshot}" && ! -L "${snapshot}" ]] || return 2
  # Validate the complete snapshot before changing any live file. A truncated
  # snapshot must never produce a half-restored root runtime.
  while IFS='|' read -r name path; do
    source="${snapshot}/${name}"
    if [[ -f "${source}" && ! -L "${source}" ]]; then
      # Without the TLS helper, earlier installers left an empty env beside its mark.
      [[ ! -e "${snapshot}/${name}.absent" || ( "${name}" == "env" && ! -s "${source}" ) ]] || return 1
    elif [[ -f "${snapshot}/${name}.absent" && ! -L "${snapshot}/${name}.absent" ]]; then
      :
    else
      return 1
    fi
  done <<'EOF'
env|/etc/redgres/redgres.env
issue-helper|/usr/libexec/redgres/issue-tls.sh
renew-hook|/etc/letsencrypt/renewal-hooks/deploy/redgres-copy-certs.sh
issue-service|/etc/systemd/system/redgres-tls-issue.service
issue-path|/etc/systemd/system/redgres-tls-issue.path
EOF
  txn="$(/usr/bin/mktemp -d "${snapshot}/.restore.XXXXXX")" || return 1
  index=0
  while IFS='|' read -r name path; do
    path="${REDGRES_RUNTIME_ROOT_PREFIX:-}${path}"
    source="${snapshot}/${name}"
    [[ ! -L "${path}" && ( ! -e "${path}" || -f "${path}" ) ]] || { rm -rf -- "${txn}"; return 1; }
    restore_paths+=("${path}")
    if [[ -f "${path}" ]]; then
      if ! /usr/bin/cp --preserve=mode,ownership,timestamps -- "${path}" "${txn}/current-${index}"; then
        rm -rf -- "${txn}"
        return 1
      fi
      current_backups+=("${txn}/current-${index}")
      current_present+=("1")
    else
      current_backups+=("")
      current_present+=("0")
    fi
    if [[ "${name}" == "env" ]]; then
      if [[ -f "${path}" ]]; then
        /usr/bin/mkdir -p "${path%/*}"
        tmp="$(/usr/bin/mktemp "${path}.rollback-stage.XXXXXX")" || { rm -rf -- "${txn}"; return 1; }
        if ! /usr/bin/awk -v replacement="$([[ -f "${source}" ]] && /usr/bin/head -n1 "${source}" | /usr/bin/head -c 8192 || true)" '
          BEGIN { written = 0 }
          /^REDGRES_TLS_ISSUE_RESULT_FILE=/ {
            if (!written && replacement != "") print replacement
            written = 1
            next
          }
          { print }
          END { if (!written && replacement != "") print replacement }
        ' "${path}" >"${tmp}" ||
          ! /usr/bin/chmod --reference="${path}" "${tmp}" ||
          ! /usr/bin/chown --reference="${path}" "${tmp}"; then
          rm -f -- "${tmp}"
          rm -rf -- "${txn}"
          return 1
        fi
        restore_staged+=("${tmp}")
      elif [[ -f "${source}" ]]; then
        rm -rf -- "${txn}"
        return 1
      else
        restore_staged+=("")
      fi
    elif [[ -f "${source}" && ! -L "${source}" ]]; then
      /usr/bin/mkdir -p "${path%/*}"
      tmp="$(/usr/bin/mktemp "${path}.rollback-stage.XXXXXX")" || { rm -rf -- "${txn}"; return 1; }
      if ! /usr/bin/cp --preserve=mode,ownership,timestamps -- "${source}" "${tmp}"; then
        rm -f -- "${tmp}"
        rm -rf -- "${txn}"
        return 1
      fi
      restore_staged+=("${tmp}")
    else
      restore_staged+=("")
    fi
    index=$((index + 1))
  done <<'EOF'
env|/etc/redgres/redgres.env
issue-helper|/usr/libexec/redgres/issue-tls.sh
renew-hook|/etc/letsencrypt/renewal-hooks/deploy/redgres-copy-certs.sh
issue-service|/etc/systemd/system/redgres-tls-issue.service
issue-path|/etc/systemd/system/redgres-tls-issue.path
EOF
  fail_after="${REDGRES_RUNTIME_RESTORE_FAIL_AFTER:-0}"
  [[ "${fail_after}" =~ ^[0-9]+$ ]] || fail_after=0
  [[ -z "${REDGRES_RUNTIME_ROOT_PREFIX:-}" ]] && fail_after=0
  for index in "${!restore_paths[@]}"; do
    path="${restore_paths[$index]}"
    if [[ "${fail_after}" -gt 0 && "${commit_count}" -eq "${fail_after}" ]]; then
      break
    fi
    if [[ -n "${restore_staged[$index]}" ]]; then
      /usr/bin/sync -- "${restore_staged[$index]}" && /usr/bin/mv -fT -- "${restore_staged[$index]}" "${path}" || break
      restore_staged[$index]=""
    else
      rm -f -- "${path}" || break
    fi
    commit_count=$((commit_count + 1))
  done
  if [[ "${commit_count}" -ne "${#restore_paths[@]}" ]]; then
    for index in "${!restore_paths[@]}"; do
      path="${restore_paths[$index]}"
      if [[ "${current_present[$index]}" == "1" ]]; then
        tmp="$(/usr/bin/mktemp "${path}.rollback-current.XXXXXX")" || continue
        if /usr/bin/cp --preserve=mode,ownership,timestamps -- "${current_backups[$index]}" "${tmp}"; then
          /usr/bin/mv -fT -- "${tmp}" "${path}" || rm -f -- "${tmp}"
        else
          rm -f -- "${tmp}"
        fi
      else
        rm -f -- "${path}"
      fi
    done
    for tmp in "${restore_staged[@]}"; do
      [[ -z "${tmp}" ]] || rm -f -- "${tmp}"
    done
    rm -rf -- "${txn}"
    return 1
  fi
  rm -rf -- "${txn}"
}

# Undo a same-version repair: put the release that was running back in place.
redgres_restore_repaired_release() {
  local backup="${REDGRES_UPDATE_REPAIR_BACKUP:-}" dest="${REDGRES_UPDATE_REPAIR_DEST:-}"
  [[ -n "${backup}" && -d "${backup}" && -n "${dest}" ]] || return 0
  /usr/bin/rm -rf -- "${dest}"
  /usr/bin/mv -T -- "${backup}" "${dest}"
  REDGRES_UPDATE_REPAIR_BACKUP=''
}

redgres_release_matches() {
  local dest="$1" binary_src="$2" version_src="$3"
  [[ -f "${dest}/redgres" && -x "${dest}/redgres" && ! -L "${dest}/redgres" && -f "${dest}/VERSION" ]] || return 1
  redgres_same_file "${binary_src}" "${dest}/redgres" && redgres_same_file "${version_src}" "${dest}/VERSION"
}

# Fills a new directory beside the final one and renames it, so an interrupted
# copy never looks like an installed release.
redgres_stage_release_dir() {
  local dest="$1" binary_src="$2" version_src="$3" staging="$4" releases_dir incoming
  releases_dir="$(redgres_opt_releases_dir)"
  incoming="$(/usr/bin/mktemp -d "${releases_dir}/.incoming.XXXXXX")" || redgres_die 'release directory could not be created'
  redgres_chmod_opt_layout "${incoming}"
  /usr/bin/install -m 0755 "${binary_src}" "${incoming}/redgres"
  /usr/bin/install -m 0644 "${version_src}" "${incoming}/VERSION"
  if [[ -f "${staging}/SHA256SUMS" ]]; then
    /usr/bin/install -m 0644 "${staging}/SHA256SUMS" "${incoming}/SHA256SUMS" || true
  fi
  # Kept so rollback and redis-acl-persist work on hosts without a git clone.
  if [[ -f "${staging}/installer/install.sh" ]]; then
    /usr/bin/cp -r --no-preserve=ownership -- "${staging}/installer" "${incoming}/installer"
    /usr/bin/chmod 0755 "${incoming}/installer/install.sh"
  fi
  # On the disk before its name is: a server can lose power at any moment.
  /usr/bin/sync -f "${incoming}" 2>/dev/null || true
  /usr/bin/mv -T -- "${incoming}" "${dest}"
  # The folder installer/lib has a label of its own, which a rename does not give it.
  ! declare -F redgres_rhel_restore_labels >/dev/null || redgres_rhel_restore_labels "${dest}"
}

# Before every start of another release: see redgres_set_state_folder.
redgres_release_state_folder() {
  [[ "${REDGRES_OPT_ROOT}" == "/opt/redgres" ]] && declare -F redgres_set_state_folder >/dev/null 2>&1 || return 0
  redgres_set_state_folder "$1"
}

# See redgres_redis_for_older. Nothing in it may end the way back, and it comes after the start of the
# console, which does not need Docker. ARGS: BINARY
redgres_redis_fits_release() {
  [[ "${REDGRES_OPT_ROOT}" == "/opt/redgres" ]] && declare -F redgres_redis_for_older >/dev/null 2>&1 || return 0
  ( REDGRES_DOCKER_LIMIT=20 redgres_redis_for_older "$1" ) || redgres_log 'the settings of Redis were not changed for this version'
}

# See redgres_redisinsight_for_older, and the function above. ARGS: BINARY
redgres_redisinsight_fits_release() {
  [[ "${REDGRES_OPT_ROOT}" == "/opt/redgres" ]] && declare -F redgres_redisinsight_for_older >/dev/null 2>&1 || return 0
  ( REDGRES_DOCKER_LIMIT=60 redgres_redisinsight_for_older "$1" ) ||
    redgres_log 'Redis Insight was not changed for this version, which does not reach it now. The next update repairs that'
}

# ARGS: [UNIT...]. The web process can have ended them, or the way back stopped them.
# What the owner turned off stays off; the first three belong to every full server.
redgres_start_triggers() {
  local unit
  for unit in cloudflared-redgres.path redgres-tls-issue.path redgres-bootstrap-ufw-remove.path "$@"; do
    systemctl cat "${unit}" >/dev/null 2>&1 || continue
    [[ " $* " != *" ${unit} "* ]] || systemctl is-enabled --quiet "${unit}" 2>/dev/null || continue
    redgres_start_trigger "${unit}" || true
  done
}

# ARGS: PREVIOUS_RELEASE [REPAIR_BACKUP REPAIR_DEST]. Stays when the server loses
# power, or the run is killed, between here and redgres_forget_unfinished.
redgres_note_unfinished() {
  local file="${REDGRES_OPT_ROOT}/.unfinished"
  [[ -n "$1" ]] || return 0
  if (umask 077; printf '%s\n' "$1" "${2:-}" "${3:-}" >"${file}.next") && /usr/bin/mv -fT -- "${file}.next" "${file}"; then
    /usr/bin/sync -f "${file}" 2>/dev/null || true
  fi
}

# Everything has to be on the disk before the note goes: with the note there, the next
# command repairs what a power cut has left.
redgres_forget_unfinished() {
  # Only the disks of these folders. One of the network that does not answer would hold it up.
  /usr/bin/sync -f "${REDGRES_OPT_ROOT}" /etc /usr /var/lib 2>/dev/null || true
  /usr/bin/rm -f -- "${REDGRES_OPT_ROOT}/.unfinished"
}

# First step of an update or rollback. After one that was cut off, `current` can lead to
# a release that does not start, or nowhere: then the one before it comes back.
redgres_recover_unfinished() {
  local file="${REDGRES_OPT_ROOT}/.unfinished" link previous='' backup='' dest=''
  REDGRES_UNFINISHED=0
  ! redgres_settings_back || systemctl restart redgres.service >/dev/null 2>&1 || true
  [[ -f "${file}" ]] || return 0
  /usr/bin/rm -rf -- "${REDGRES_OPT_ROOT}/releases"/.incoming.*
  link="$(redgres_opt_current_link)"
  { IFS= read -r previous; IFS= read -r backup; IFS= read -r dest; } <"${file}" || true
  if redgres_probe_healthz 15 postgres redis; then
    if [[ -z "${backup}" && "$(/usr/bin/readlink -f "${link}" 2>/dev/null || true)" == "${previous}" ]]; then
      redgres_forget_unfinished
      return 0
    fi
    [[ -z "${backup}" ]] || /usr/bin/rm -rf -- "${backup}"
    REDGRES_UNFINISHED=1
    redgres_log 'the last update or rollback was cut off, but the release it brought works'
    return 0
  fi
  redgres_log "the last update or rollback was cut off, and Redgres does not work. First the release before it comes back: ${previous##*/}"
  if [[ "${REDGRES_OPT_ROOT}" == "/opt/redgres" ]]; then
    systemctl stop redgres.service >/dev/null 2>&1 || true
    redgres_clear_requests
  fi
  REDGRES_UPDATE_REPAIR_BACKUP="${backup}" REDGRES_UPDATE_REPAIR_DEST="${dest}"
  redgres_restore_repaired_release || true
  if redgres_restore_previous_release "${previous}" "${link}"; then
    redgres_forget_unfinished
  else
    redgres_log "${previous##*/} does not run either; going on"
  fi
}

# ARGS: BINARY. The version that starts next: root holds the ports for it, or it opens them itself.
redgres_fit_ports() {
  [[ "${REDGRES_OPT_ROOT}" == "/opt/redgres" ]] && declare -F redgres_hold_ports >/dev/null 2>&1 || return 0
  redgres_hold_ports "$1"
}

redgres_restore_previous_release() {
  local previous="$1" current_link="$2" rc=0 going_back=1 taken="${REDGRES_PORT_TAKEN:-}"
  redgres_settings_back || true
  [[ -n "${previous}" && -d "${previous}" ]] || return 1
  if [[ "${REDGRES_OPT_ROOT}" == "/opt/redgres" ]]; then
    redgres_drop_renewal_requests
    redgres_restore_rollback_runtime "${previous}" || return 1
  fi
  /usr/bin/ln -sfn "${previous}" "${current_link}"
  redgres_write_unit_file "${current_link}/redgres"
  redgres_fit_ports "${current_link}/redgres" || true
  redgres_release_state_folder "${current_link}/redgres"
  if [[ "${REDGRES_OPT_ROOT}" == "/opt/redgres" ]] && declare -F redgres_fit_backup_timer >/dev/null 2>&1; then
    redgres_fit_backup_timer "${current_link}/redgres" || true
  fi
  if [[ "${REDGRES_OPT_ROOT}" == "/opt/redgres" ]] && command -v systemctl >/dev/null 2>&1; then
    systemctl daemon-reload || true
    systemctl restart redgres.service || return 1
    # It read its settings long ago: those of today can keep it down as well. There is
    # nothing better to go back to, so it is enough here when the console itself runs.
    # With another program at its port nobody waits for the console. It starts once that one is gone.
    if [[ -n "${taken}" ]]; then rc=1; else redgres_answers || redgres_probe_healthz 15 || rc=1; fi
    redgres_start_triggers redgres-access.path redgres-care.path redgres-logs-tidy.path redgres-backup.path redgres-restore.path
  fi
  redgres_redis_fits_release "${current_link}/redgres"
  redgres_redisinsight_fits_release "${current_link}/redgres"
  return "${rc}"
}

# After a successful update the running release and two before it stay: the one
# that was just left, then the ones a rollback can go to, newest first. Only
# directories that hold a release are touched. ARGS: [PREVIOUS]
redgres_prune_releases() {
  local previous="${1:-}" releases_dir running dir name rank mtime trash left=2 removed=''
  releases_dir="$(/usr/bin/readlink -e "$(redgres_opt_releases_dir)")" || return 1
  running="$(/usr/bin/readlink -e "$(redgres_opt_current_link)")" || return 1
  [[ "${running%/*}" == "${releases_dir}" ]] || return 1
  while IFS=' ' read -r rank mtime name; do
    [[ -n "${name}" ]] || continue
    if [[ "${left}" -gt 0 ]]; then
      left=$((left - 1))
      continue
    fi
    dir="${releases_dir}/${name}"
    # Renamed first: half a release must never look like one.
    trash="$(/usr/bin/mktemp -u "${releases_dir}/.incoming.XXXXXX")" || return 1
    /usr/bin/mv -T -- "${dir}" "${trash}" || return 1
    /usr/bin/rm -rf --one-file-system -- "${trash}" || return 1
    removed+=" ${name}"
  done < <(
    for dir in "${releases_dir}"/*; do
      name="${dir##*/}"
      [[ "${name}" =~ ^[A-Za-z0-9._+-]+$ && -d "${dir}" && ! -L "${dir}" && "${dir}" != "${running}" ]] || continue
      [[ -f "${dir}/redgres" && ! -L "${dir}/redgres" && -f "${dir}/VERSION" ]] || continue
      # This very run can come from the installer kept with a release.
      [[ "${script_dir:-}/" != "${dir}/"* ]] || continue
      rank=2
      [[ ! -d "${dir}/.rollback-runtime" ]] || rank=1
      [[ "${dir}" != "${previous}" ]] || rank=0
      mtime="$(redgres_stat -c '%Y' -- "${dir}")" || continue
      printf '%s %s %s\n' "${rank}" "${mtime}" "${name}"
    done | LC_ALL=C /usr/bin/sort -k1,1n -k2,2nr
  )
  [[ -z "${removed}" ]] || redgres_log "old releases: removed${removed}; the running one and two before it stay"
}

redgres_systemctl_try() {
  if command -v systemctl >/dev/null 2>&1; then
    systemctl "$@" || true
  fi
}

# Runs on every exit while an update is in progress. A caller that installed its
# own EXIT handler (the live full-stack install) still gets it afterwards.
redgres_update_on_exit() {
  local rc="$1"
  # Neither a second Ctrl+C nor a terminal that is gone may stop this half-way.
  trap '' HUP INT TERM PIPE
  trap - EXIT
  if [[ "${REDGRES_UPDATE_GUARD:-0}" == "1" ]]; then
    redgres_log 'update did not finish; restoring the previous release' || true
    redgres_restore_repaired_release || true
    if redgres_restore_previous_release "${REDGRES_UPDATE_PREVIOUS}" "${REDGRES_UPDATE_CURRENT_LINK}"; then
      redgres_forget_unfinished
    else
      redgres_log 'no working previous release could be restored' || true
    fi
  fi
  rm -rf -- "${REDGRES_UPDATE_STAGING}"
  if declare -F redgres_live_install_on_exit >/dev/null 2>&1 && [[ "${REDGRES_LIVE_INSTALL_ACTIVE:-0}" == "1" ]]; then
    redgres_live_install_on_exit "${rc}"
  fi
  # What a command had said until a Ctrl+C ended it, such as a long download.
  [[ -z "${REDGRES_COMMAND_OUTPUT:-}" ]] || /usr/bin/rm -f -- "${REDGRES_COMMAND_OUTPUT}"
  exit "${rc}"
}

redgres_update_release_traps() {
  trap - EXIT HUP INT TERM
  if [[ "${REDGRES_LIVE_INSTALL_ACTIVE:-0}" == "1" ]]; then
    redgres_live_install_traps
  fi
}

# One update or rollback at a time, typed by hand or asked for in the console: the
# second one would take the half-done state of the first for the version to go back
# to. The lock lasts until this process ends.
redgres_lock_releases() {
  local dir holder=''
  [[ -z "${REDGRES_RELEASES_LOCK:-}" ]] || return 0
  dir="$(redgres_release_lock_dir)"
  /usr/bin/mkdir -p -m 0700 "${dir}"
  [[ ! -L "${dir}" && -O "${dir}" ]] || redgres_die "${dir} is not the folder the installer made, so nothing was changed. Look at it, then remove it"
  /usr/bin/chmod 700 "${dir}"
  exec {REDGRES_RELEASES_LOCK}<>"${dir}/lock"
  if ! /usr/bin/flock --nonblock "${REDGRES_RELEASES_LOCK}"; then
    IFS= read -r holder <"${dir}/lock" || true
    [[ "${holder}" =~ ^[0-9]+$ && -d "/proc/${holder}" ]] && holder=" (process ${holder})" || holder=''
    redgres_die "another update or rollback of Redgres is running on this server${holder}, so nothing was changed. Try again when it is done"
  fi
  printf '%s\n' "$$" >"${dir}/lock"
  # Of a run that was cut off. No other one is at work now, but a job of the console can be writing.
  /usr/bin/find /etc -xdev -type f \( -name '*.redgres.??????~' -o -path '/etc/redgres/redis-compose.yml.??????' \) -mmin +1 -delete 2>/dev/null || true
  /usr/bin/rm -rf -- "${TMPDIR:-/tmp}"/redgres-update.??????
}

# Whoever can open a file can lock it, so this one is in a folder that only root can
# enter. The console job looks at it before a restart (internal/carejob/services.go).
redgres_release_lock_dir() {
  if [[ "${REDGRES_OPT_ROOT}" == "/opt/redgres" ]]; then
    printf '/run/redgres-release'
  else
    printf '%s/.lock' "${REDGRES_OPT_ROOT}"
  fi
}

# --- restores (ADR-025). Their job is redgres-restore.service ---

# A restore that still works, or was cut off, or left something to clean up: the job
# keeps its journal until nothing is left. The name of a database in restore.json cannot
# look like the word ended_at, because its quotation marks have a backslash.
redgres_restore_open() {
  local dir="${REDGRES_BACKUP_STATE_DIR:-/var/lib/redgres-backup}"
  [[ ! -f "${dir}/private/journal.json" ]] || return 0
  [[ -f "${dir}/restore.json" ]] && ! /usr/bin/grep -q '"ended_at":' "${dir}/restore.json"
}

redgres_restore_works() {
  redgres_restore_open || return 1
  case "$(systemctl is-active redgres-restore.service 2>/dev/null || true)" in
    active | activating | deactivating | reloading) return 0 ;;
    *) return 1 ;;
  esac
}

# After redgres_lock_releases. The job writes its file before it looks at that lock,
# so one of the two always sees the other.
redgres_refuse_while_restoring() {
  ! redgres_restore_works ||
    redgres_die 'A restore is running on this server, so nothing was changed. Try again when it is done. The console shows it, and a restore of everything is also shown by: sudo /opt/redgres/current/redgres restore'
}

# Before a version comes that may not know how to finish a restore that was cut off.
redgres_finish_restore() {
  local tries
  redgres_restore_open && systemctl cat redgres-restore.service >/dev/null 2>&1 || return 0
  redgres_log 'the last restore was cut off, so it is finished or cleaned up first'
  systemctl start redgres-restore.service >/dev/null 2>&1 || true
  for ((tries = 0; tries < ${REDGRES_RESTORE_WAIT_TRIES:-150}; tries++)); do
    redgres_restore_works || break
    /usr/bin/sleep 2
  done
  redgres_refuse_while_restoring
  ! redgres_restore_open ||
    redgres_die 'The last restore was cut off and could not be finished, so nothing was changed. See why: journalctl -u redgres-restore. Then: systemctl start redgres-restore'
}

redgres_has_restore_job() { # BINARY
  [[ "$("$1" help 2>&1 || true)" == *'backup restore-job'* ]]
}

# Only while the web process is stopped, and before `current` leads to a version
# without the restore job. That one leaves the requests where they are, and the path
# units would start it without end, also after a power cut in the middle.
redgres_drop_backup_requests() {
  local dir="${REDGRES_VAR_DIR:-/var/lib/redgres}" account
  systemctl stop redgres-backup.path redgres-restore.path >/dev/null 2>&1 || true
  account="$(redgres_folder_account "${dir}")" || return 0
  redgres_run_as "${account}" /usr/bin/rm -f -- "${dir}"/{backup.request,restore.request,backup.stop} </dev/null 2>/dev/null || true
}

# Only while the job for the certificate is stopped. A version before 1.6.0 reads a renewal
# or a new token as names that need a certificate, refuses them, and calls the certificate
# that is in use failed from then on. The console that asked is stopped, so nobody waits for
# the answer, and the hourly look of the job does both by itself.
redgres_drop_renewal_requests() {
  local dir="${REDGRES_VAR_DIR:-/var/lib/redgres}" active="${REDGRES_TLS_STATE_DIR:-/var/lib/redgres-tls}/active.request" account
  case "$(/usr/bin/head -n1 -- "${active}" 2>/dev/null)" in
    renew | new_token) /usr/bin/rm -f -- "${active}" || true ;;
  esac
  case "$(redgres_read_file "${dir}/tls-issue.request" | /usr/bin/tr -d '\000' | /usr/bin/head -n1)" in
    renew | new_token)
      account="$(redgres_folder_account "${dir}")" || return 0
      redgres_run_as "${account}" /usr/bin/rm -f -- "${dir}/tls-issue.request" </dev/null 2>/dev/null || true
      ;;
  esac
}

# Live application update: checksum → extract → /opt/redgres/releases/<ver> → current → unit → restart → healthz.
# Does not install PostgreSQL/Redis packages. Does not reverse data.
# The running version is left alone when it is healthy and identical; pass
# REPAIR=1 to reinstall it through the same transaction.
redgres_update_apply() {
  local release_path="$1" repair="${2:-0}"
  local staging version dest binary_src version_src previous='' current_link releases_dir restores=1 expert_tools=0
  local REDGRES_SKIP_DOMAIN_PACKAGES="${REDGRES_SKIP_DOMAIN_PACKAGES:-}"

  redgres_lock_releases
  redgres_refuse_while_restoring
  redgres_env_sane
  redgres_recover_unfinished
  redgres_update_verify_checksum "${release_path}"
  REDGRES_SILENT_BEFORE=''

  releases_dir="$(redgres_opt_releases_dir)"
  current_link="$(redgres_opt_current_link)"
  /usr/bin/mkdir -p "${releases_dir}"

  if [[ -L "${current_link}" ]]; then
    previous="$(/usr/bin/readlink -f "${current_link}" 2>/dev/null || true)"
    [[ -d "${previous}" ]] || previous=''
  fi
  # A new server has to be right, also when its installation goes on after an error.
  [[ -z "${previous}" || "${REDGRES_LIVE_INSTALL_ACTIVE:-0}" == 1 ]] || REDGRES_SILENT_BEFORE="$(redgres_silent_services)"

  staging="$(/usr/bin/mktemp -d "${TMPDIR:-/tmp}/redgres-update.XXXXXX")"
  REDGRES_UPDATE_GUARD=0
  REDGRES_UPDATE_PREVIOUS=""
  REDGRES_UPDATE_CURRENT_LINK=""
  REDGRES_UPDATE_REPAIR_BACKUP=""
  REDGRES_UPDATE_REPAIR_DEST=""
  REDGRES_UPDATE_STAGING="${staging}"
  trap 'redgres_update_on_exit "$?"' EXIT
  # A dropped SSH session must still reach the restore above.
  trap 'exit 129' HUP
  trap 'exit 130' INT
  trap 'exit 143' TERM

  redgres_need_update_room "${release_path}" "${staging}"
  redgres_extract_release_staging "${release_path}" "${staging}"
  binary_src="$(redgres_locate_extracted_binary "${staging}")"
  version_src="$(redgres_locate_extracted_version "${staging}")"
  version="$(redgres_read_version_file "${version_src}")"

  dest="${releases_dir}/${version}"
  [[ ! -L "${dest}" ]] || redgres_die 'release version directory is not trusted'
  if [[ -n "${previous}" && "${previous}" == "$(/usr/bin/readlink -f "${dest}" 2>/dev/null || true)" ]]; then
    # The helpers of the console may be missing yet.
    [[ "${REDGRES_UNFINISHED}" -ne 1 ]] || repair=1
    if [[ "${repair}" -ne 1 ]] && ! redgres_probe_healthz 5 postgres redis; then
      redgres_log 'this version is installed but not healthy; repairing it'
      repair=1
    fi
    if [[ "${repair}" -ne 1 ]]; then
      redgres_release_matches "${dest}" "${binary_src}" "${version_src}" ||
        redgres_die 'this version is already installed, but from a different build. Add --repair to replace it with this archive.'
      rm -rf -- "${staging}"
      redgres_update_release_traps
      cat <<'UNCHANGED'
Update not needed:
release: this version is already installed and healthy (nothing was changed)
repair: rerun with --repair to reinstall the same version
result=unchanged
UNCHANGED
      return 0
    fi
  else
    repair=0
  fi
  if declare -F redgres_adopt_legacy_vault_secret >/dev/null 2>&1 &&
    [[ "${REDGRES_OPT_ROOT}" == "/opt/redgres" || -n "${REDGRES_VAULT_ADOPTION_ENV_FILE:-}" ]]; then
    redgres_adopt_legacy_vault_secret \
      "${REDGRES_VAULT_ADOPTION_ENV_FILE:-/etc/redgres/redgres.env}" \
      "${REDGRES_VAULT_ADOPTION_CANONICAL_DIR:-/etc/redgres/secrets}" \
      "${REDGRES_VAULT_ADOPTION_MANIFEST:-/etc/redgres/secrets/legacy-vault-secret.adopt}" ||
      redgres_die 'legacy vault migration requires root authorization: stage the exact existing bytes as root:root 0600 under trusted ancestors, point legacy-vault-secret.adopt at that copy, and retry (docs/CONFIGURATION.md). If this server never had one, delete the line REDGRES_LEGACY_VAULT_SECRET_FILE from /etc/redgres/redgres.env instead'
  fi
  redgres_chmod_opt_layout "${releases_dir}"
  /usr/bin/rm -rf -- "${releases_dir}"/.incoming.*
  if [[ "${repair}" -ne 1 && -e "${dest}" ]]; then
    # Left by an update that failed, or by a rollback away from this version.
    if redgres_release_matches "${dest}" "${binary_src}" "${version_src}"; then
      redgres_log 'release directory from an earlier attempt matches this archive; reusing it'
    elif [[ -e "${dest}/.rollback-runtime" ]]; then
      # It ran before, so it can still be a rollback target: keep it.
      /usr/bin/mv -T -- "${dest}" "$(/usr/bin/mktemp -u "${dest}.replaced.XXXXXX")"
      redgres_log 'an earlier build of this version was kept next to the new one'
    else
      /usr/bin/rm -rf -- "${dest}"
    fi
  fi
  if [[ "${repair}" -ne 1 && ! -e "${dest}" ]]; then
    redgres_stage_release_dir "${dest}" "${binary_src}" "${version_src}" "${staging}"
  fi
  # This can be an older version too.
  if [[ "${repair}" -ne 1 ]] && ! redgres_has_restore_job "${dest}/redgres"; then
    restores=0
    redgres_finish_restore
  fi

  # Before the parts of an update that need the most memory.
  if [[ "${REDGRES_OPT_ROOT}" == "/opt/redgres" ]] && declare -F redgres_update_swap >/dev/null 2>&1; then
    redgres_update_swap
  fi

  ! redgres_updates_expert_tools || expert_tools=1
  # The longest part of an update, so it comes before the console stops.
  [[ "${expert_tools}" -eq 0 || -z "${previous}" ]] || redgres_fetch_expert_tools || expert_tools=0
  if [[ -n "${previous}" ]] && declare -F redgres_refresh_domain_packages >/dev/null 2>&1; then
    redgres_refresh_domain_packages ||
      redgres_die 'cloudflared or certbot is missing here and could not be installed. The console was not stopped, and the version before runs'
    REDGRES_SKIP_DOMAIN_PACKAGES=1
  fi

  if [[ "${REDGRES_OPT_ROOT}" == "/opt/redgres" && -n "${previous}" ]]; then
    redgres_snapshot_rollback_runtime "${previous}" || redgres_die 'could not snapshot version-matched rollback runtime'
  fi

  if [[ "${REDGRES_OPT_ROOT}" == "/opt/redgres" ]] && command -v systemctl >/dev/null 2>&1; then
    systemctl stop redgres-tls-issue.path >/dev/null 2>&1 || true
    systemctl stop redgres-tls-issue.service >/dev/null 2>&1 || true
    # Fresh install has no unit yet: systemctl stop returns nonzero for missing
    # units. Only require a successful stop when the app is actually active.
    if systemctl is-active --quiet redgres.service; then
      if ! systemctl stop redgres.service >/dev/null 2>&1 || systemctl is-active --quiet redgres.service; then
        systemctl start redgres.service >/dev/null 2>&1 || true
        systemctl cat redgres-tls-issue.path >/dev/null 2>&1 && systemctl start redgres-tls-issue.path >/dev/null 2>&1 || true
        redgres_die 'could not quiesce application and TLS helper before update'
      fi
    else
      systemctl stop redgres.service >/dev/null 2>&1 || true
    fi
    if systemctl is-active --quiet redgres-tls-issue.path || systemctl is-active --quiet redgres-tls-issue.service; then
      systemctl start redgres.service >/dev/null 2>&1 || true
      systemctl cat redgres-tls-issue.path >/dev/null 2>&1 && systemctl start redgres-tls-issue.path >/dev/null 2>&1 || true
      redgres_die 'could not quiesce application and TLS helper before update'
    fi
  fi
  # Again, now that the web process is gone.
  redgres_env_sane
  if [[ "${REDGRES_OPT_ROOT}" == "/opt/redgres" ]]; then
    redgres_clear_requests
    redgres_drop_renewal_requests
    [[ "${restores}" -eq 1 ]] || redgres_drop_backup_requests
    ! declare -F redgres_fit_older_backup_timer >/dev/null 2>&1 || redgres_fit_older_backup_timer "${dest}/redgres" || true
  fi
  REDGRES_UPDATE_PREVIOUS="${previous}"
  REDGRES_UPDATE_CURRENT_LINK="${current_link}"
  REDGRES_UPDATE_GUARD=1
  if [[ "${repair}" -eq 1 ]]; then
    REDGRES_UPDATE_REPAIR_DEST="${dest}"
    REDGRES_UPDATE_REPAIR_BACKUP="$(/usr/bin/mktemp -u "${dest}.before-repair.XXXXXX")"
  fi
  redgres_note_unfinished "${previous}" "${REDGRES_UPDATE_REPAIR_BACKUP}" "${REDGRES_UPDATE_REPAIR_DEST}"
  if [[ "${repair}" -eq 1 ]]; then
    /usr/bin/mv -T -- "${dest}" "${REDGRES_UPDATE_REPAIR_BACKUP}"
    redgres_stage_release_dir "${dest}" "${binary_src}" "${version_src}" "${staging}"
  fi
  redgres_fit_ports "${dest}/redgres" || redgres_die "${REDGRES_PORT_TAKEN:-the port of the console could not be taken}"

  /usr/bin/ln -sfn "${dest}" "${current_link}"
  redgres_write_unit_file "${current_link}/redgres"
  redgres_release_state_folder "${current_link}/redgres"
  if [[ "${REDGRES_OPT_ROOT}" == "/opt/redgres" ]] && declare -F redgres_ensure_domain_secret_env >/dev/null 2>&1; then
    if [[ -f /etc/redgres/redgres.env ]]; then
      redgres_ensure_domain_secret_env /etc/redgres/redgres.env || true
    fi
  fi
  [[ "${expert_tools}" -eq 0 ]] || redgres_update_expert_tools "${previous}"
  if [[ "${REDGRES_OPT_ROOT}" == "/opt/redgres" ]] && declare -F redgres_install_domain_runtime >/dev/null 2>&1; then
    redgres_install_domain_runtime || redgres_die 'domain runtime failed; previous binary, config, and TLS helper restored if available'
  fi
  # Hosts installed before the fix still run a helper that never closed 8989.
  if [[ "${REDGRES_OPT_ROOT}" == "/opt/redgres" && -e "$(redgres_libexec_dir)/bootstrap-ufw-remove.sh" ]]; then
    redgres_install_bootstrap_ufw_helper || redgres_log 'the helper that closes port 8989 was not refreshed'
  fi
  # Before the restart: with it a Redis works again that a power cut has kept from starting, and
  # without Redis this update can fail. The way back takes it out again.
  if [[ "${REDGRES_OPT_ROOT}" == "/opt/redgres" ]] && declare -F redgres_update_redis_conf >/dev/null 2>&1; then
    ( REDGRES_DOCKER_LIMIT=20 redgres_update_redis_conf ) ||
      redgres_log 'the start of Redis after a power cut: NOT set up. Everything runs as before; run the same command with --repair to try again'
  fi
  # Before the restart, so the console shows the address for containers.
  if [[ "${REDGRES_OPT_ROOT}" == "/opt/redgres" ]] && declare -F redgres_redis_network >/dev/null 2>&1; then
    REDGRES_DOCKER_LIMIT=20 redgres_redis_network /etc/redgres/redgres.env || true
  fi
  # Before the restart, so the console knows where the backup sets are.
  if [[ "${REDGRES_OPT_ROOT}" == "/opt/redgres" ]] && declare -F redgres_ensure_backup_env >/dev/null 2>&1; then
    redgres_ensure_backup_env || true
  fi
  if [[ "${REDGRES_OPT_ROOT}" == "/opt/redgres" ]] && command -v systemctl >/dev/null 2>&1; then
    systemctl daemon-reload || true
    systemctl enable redgres.service >/dev/null 2>&1 || true
    systemctl restart redgres.service || {
      redgres_die 'systemd restart failed; previous current restored if available'
    }
  fi

  if ! redgres_answers; then
    redgres_die 'health gate failed; previous binary, config, and TLS helper restored if available. What it wrote: journalctl --namespace=+redgres -u redgres. If it names a REDGRES_ setting, correct that line in /etc/redgres/redgres.env and try again'
  fi
  REDGRES_UPDATE_GUARD=0
  if [[ -n "${REDGRES_UPDATE_REPAIR_BACKUP}" ]]; then
    # Its runtime snapshot goes too: the next update takes a fresh one.
    /usr/bin/rm -rf -- "${REDGRES_UPDATE_REPAIR_BACKUP}"
    REDGRES_UPDATE_REPAIR_BACKUP=""
  fi
  rm -rf "${staging}"
  redgres_update_release_traps
  if [[ "${REDGRES_OPT_ROOT}" == "/opt/redgres" ]] && declare -F redgres_sync_backup_units >/dev/null 2>&1; then
    redgres_sync_backup_units "${REDGRES_OPT_ROOT}/current/redgres" ||
      redgres_log 'automatic backups: NOT set up. The application itself is updated; run the same command with --repair to try again'
    redgres_ensure_postgres_extensions || true
    # In a subshell, because it holds a lock and nothing in it may end the run.
    ( redgres_update_limits ) ||
      redgres_log 'limits for many websites: NOT set up, or not all of them. Everything runs as before; run the same command with --repair to try again'
    redgres_sync_helper_units "${REDGRES_OPT_ROOT}/current/redgres" ||
      redgres_log 'Terminal, Logs, Updates and database access of the console: NOT set up. The application itself is updated; run the same command with --repair to try again'
    redgres_ensure_activity_rights || true
    ! declare -F redgres_check_redisinsight >/dev/null 2>&1 || ( REDGRES_DOCKER_LIMIT=20 redgres_check_redisinsight ) || true
  fi
  redgres_forget_unfinished
  # A subshell, because the update is done: nothing in here may end the run.
  ( redgres_prune_releases "${previous}" ) ||
    redgres_log "old releases: NOT removed; see ${releases_dir}"
  if declare -F redgres_prune_release_downloads >/dev/null 2>&1; then
    redgres_prune_release_downloads || redgres_log "old downloads: NOT removed; see $(redgres_release_download_root)"
  fi
  cat <<EOF
Update applied:
release: extracted
checksum: verified (adjacent SHA256SUMS; signature/provenance not verified)
symlink: switched
sqlite_migrate: deferred to serve startup
systemd: unit written/restarted when managing /opt/redgres
health_gate: probed
postgres_packages: skipped (not part of application update)
data_reversal: skipped (never reverses PostgreSQL/Redis/vault/credentials/DNS/schema)
result=applied
EOF
  if declare -F redgres_redis_acl_notice >/dev/null 2>&1; then
    redgres_redis_acl_notice "${dest}/installer/install.sh"
  fi
  if [[ "${REDGRES_OPT_ROOT}" == "/opt/redgres" ]] && declare -F redgres_limits_notice >/dev/null 2>&1; then
    redgres_limits_notice
  fi
  if [[ "${REDGRES_OPT_ROOT}" == "/opt/redgres" ]] && declare -F redgres_swap_notice >/dev/null 2>&1; then
    redgres_swap_notice
  fi
  if [[ "${REDGRES_OPT_ROOT}" == "/opt/redgres" ]] && declare -F redgres_redis_log_limit >/dev/null 2>&1; then
    redgres_redis_log_limit
    redgres_redis_network_notice
  fi
}

redgres_rollback_apply() {
  local version="$1"
  local dest current_link current_previous=''

  redgres_rollback_version_ok "${version}" || redgres_die '--to must be a path-safe version token'
  redgres_lock_releases
  redgres_refuse_while_restoring
  redgres_env_sane
  redgres_recover_unfinished
  REDGRES_SILENT_BEFORE="$(redgres_silent_services)"
  dest="$(redgres_opt_releases_dir)/${version}"
  [[ -d "${dest}" && -x "${dest}/redgres" ]] || redgres_die 'rollback target release is missing'
  redgres_finish_restore
  current_link="$(redgres_opt_current_link)"
  if [[ "${REDGRES_OPT_ROOT}" == "/opt/redgres" ]]; then
    current_previous="$(/usr/bin/readlink -f "${current_link}" 2>/dev/null || true)"
    if [[ -n "${current_previous}" && -d "${current_previous}" ]]; then
      redgres_snapshot_rollback_runtime "${current_previous}" || redgres_die 'could not snapshot current runtime before rollback'
    fi
    if command -v systemctl >/dev/null 2>&1; then
      systemctl stop redgres-tls-issue.path >/dev/null 2>&1 || true
      systemctl stop redgres-tls-issue.service >/dev/null 2>&1 || true
      if ! systemctl stop redgres.service >/dev/null 2>&1 || systemctl is-active --quiet redgres.service ||
        systemctl is-active --quiet redgres-tls-issue.path || systemctl is-active --quiet redgres-tls-issue.service; then
        systemctl start redgres.service >/dev/null 2>&1 || true
        systemctl cat redgres-tls-issue.path >/dev/null 2>&1 && systemctl start redgres-tls-issue.path >/dev/null 2>&1 || true
        redgres_die 'could not quiesce application and TLS helper before rollback'
      fi
    fi
    redgres_env_sane
    redgres_clear_requests
    redgres_drop_renewal_requests
    redgres_has_restore_job "${dest}/redgres" || redgres_drop_backup_requests
    ! declare -F redgres_fit_older_backup_timer >/dev/null 2>&1 || redgres_fit_older_backup_timer "${dest}/redgres" || true
    redgres_note_unfinished "${current_previous}"
    REDGRES_ROLLBACK_GUARD=1
    REDGRES_ROLLBACK_PREVIOUS="${current_previous}"
    REDGRES_ROLLBACK_CURRENT_LINK="${current_link}"
    trap 'rc=$?; trap "" HUP INT TERM; if [[ "${REDGRES_ROLLBACK_GUARD:-0}" == "1" ]]; then redgres_restore_previous_release "${REDGRES_ROLLBACK_PREVIOUS}" "${REDGRES_ROLLBACK_CURRENT_LINK}" && redgres_forget_unfinished || true; fi; exit "${rc}"' EXIT
    if ! redgres_restore_rollback_runtime "${dest}"; then
      redgres_die 'rollback target lacks a version-matched config and TLS-helper snapshot'
    fi
    redgres_fit_ports "${dest}/redgres" || redgres_die "${REDGRES_PORT_TAKEN:-the port of the console could not be taken}"
  fi
  /usr/bin/ln -sfn "${dest}" "${current_link}"
  redgres_write_unit_file "${current_link}/redgres"
  redgres_release_state_folder "${current_link}/redgres"
  if [[ "${REDGRES_OPT_ROOT}" == "/opt/redgres" ]] && command -v systemctl >/dev/null 2>&1; then
    systemctl daemon-reload || true
    systemctl restart redgres.service || redgres_die 'systemd restart failed after rollback'
    redgres_start_triggers
  fi
  redgres_answers || redgres_die 'health gate failed after rollback. What it wrote: journalctl --namespace=+redgres -u redgres. If it names a REDGRES_ setting, correct that line in /etc/redgres/redgres.env and try again'
  REDGRES_ROLLBACK_GUARD=0
  trap - EXIT
  redgres_redis_fits_release "${dest}/redgres"
  redgres_redisinsight_fits_release "${dest}/redgres"
  if [[ "${REDGRES_OPT_ROOT}" == "/opt/redgres" ]] && declare -F redgres_sync_backup_units >/dev/null 2>&1; then
    redgres_sync_backup_units "${dest}/redgres" || redgres_log 'automatic backups: NOT set up'
    redgres_sync_helper_units "${dest}/redgres" || redgres_log 'Terminal, Logs, Updates and database access of the console: NOT set up'
  fi
  redgres_forget_unfinished
  cat <<'EOF'
Rollback applied:
symlink: switched
schema_compat: not checked (operator responsibility)
systemd: unit rewritten/restarted when managing /opt/redgres
health_gate: probed
data_reversal: skipped (rollback never reverses PostgreSQL/Redis/vault/credentials/DNS/schema automatically)
result=applied
EOF
}
