#!/usr/bin/env bash
# Redgres public application installer (control-plane binary + systemd only).
# Does NOT install PostgreSQL, Redis, PgBouncer, Docker, or extensions.
#
#   curl -fsSL https://raw.githubusercontent.com/SSujitX/redgres/master/install.sh | sudo bash
#   curl -fsSL .../install.sh | sudo bash -s -- v=1.0.0
#   curl -fsSL .../install.sh | sudo bash -s -- --non-interactive
#
# Full stack (PostgreSQL + Redis + application) on a fresh Ubuntu, Debian or AlmaLinux server:
#   sudo -i; git clone https://github.com/SSujitX/redgres.git && cd redgres && ./deploy/install.sh
# --force replaces the release of an existing install through the same transaction as
# upgrade.sh (snapshot, health check, restore on failure). Prefer upgrade.sh to move forward.

set -euo pipefail

RED='\033[0;31m'; GREEN='\033[0;32m'; CYAN='\033[0;36m'; YELLOW='\033[0;33m'
BOLD='\033[1m'; DIM='\033[2m'; NC='\033[0m'

REPO="SSujitX/redgres"
OPT_ROOT="/opt/redgres"
ETC_ROOT="/etc/redgres"
VAR_ROOT="/var/lib/redgres"
UNIT_PATH="/etc/systemd/system/redgres.service"
API="https://api.github.com/repos/${REPO}"
HEALTHZ="http://127.0.0.1:8790/api/v1/healthz"

die() { printf '%b\n' "${RED}Error: $*${NC}" >&2; exit 1; }
log() { printf '%b\n' "$*"; }

_redgres_load_install_summary() {
  local _self="${BASH_SOURCE[0]}" _dir
  # curl | bash: BASH_SOURCE is not a real file. dirname becomes "." and would
  # source a stale checkout scripts/install-summary.sh from cwd (e.g. ~/redgres).
  if [[ -n "${_self}" && -f "${_self}" ]]; then
    _dir="$(cd "$(dirname "${_self}")" 2>/dev/null && pwd || true)"
    if [[ -n "${_dir}" && -f "${_dir}/scripts/install-summary.sh" ]]; then
      # shellcheck source=/dev/null
      source "${_dir}/scripts/install-summary.sh"
      if declare -F redgres_ensure_domain_secret_env >/dev/null 2>&1; then
        return 0
      fi
    fi
  fi
  # shellcheck source=/dev/null
  source /dev/stdin <<'REDGRES_INSTALL_SUMMARY'
# REDGRES_INSTALL_SUMMARY_BEGIN
# Shared install/upgrade finish summary.
# Canonical source: edit here, then run: ./scripts/sync-install-summary-embed.sh
# Public scripts embed this block between REDGRES_INSTALL_SUMMARY_BEGIN/END markers.

redgres_summary_env_value() {
  redgres_env_value "$1" "${2:-/etc/redgres/redgres.env}"
}

# REDGRES_FOREIGN_FOLDER_BEGIN
# For folders that another account can write to: the web process, postgres. It can
# exchange a file or folder for a link at any moment, also between a check and the
# use, so root opens nothing there. The account itself does, and a link it planted
# leads only where it could go anyway. The source is deploy/lib/common.sh; after a
# change run ./scripts/sync-install-summary-embed.sh

# ARGS: FOLDER. Prints the first account on the way to it that can exchange what
# follows, and root when only root can.
redgres_folder_account() {
  local at='' rest="${1#/}/" kind owner group
  [[ "$1" == /* ]] || return 1
  while :; do
    read -r kind owner group < <(/usr/bin/stat -c '%A %U %G' -- "${at:-/}" 2>/dev/null) || return 1
    if [[ "${owner}" != root ]]; then
      printf '%s' "${owner}"
      return 0
    fi
    if [[ "${kind}" == l* ]]; then
      redgres_folder_account "$(/usr/bin/readlink -f -- "${at}")/${rest%/}"
      return
    fi
    [[ "${kind}" == d* ]] || return 1
    while [[ "${rest}" == /* ]]; do rest="${rest#/}"; done
    # In a sticky folder nobody else can exchange a folder of root.
    if [[ "${kind}" != *[tT] || -z "${rest}" ]]; then
      [[ "${kind}" != d???????w? ]] || return 1
      if [[ "${kind}" == d????w* && "${group}" != root ]]; then
        printf '%s' "${group}"
        return 0
      fi
    fi
    [[ -n "${rest}" ]] || break
    at+="/${rest%%/*}"
    rest="${rest#*/}"
  done
  printf 'root'
}

# ARGS: ACCOUNT COMMAND [ARG...]. No environment of root and, in a session of its
# own, no way to type into the terminal. Give it an input: other programs of that
# account can read from the terminal through it.
redgres_run_as() {
  local account="$1" group
  shift
  if [[ "${EUID}" -ne 0 || "${account}" == root ]]; then
    "$@"
    return
  fi
  group="$(/usr/bin/id -g -- "${account}" 2>/dev/null)" || return 1
  (cd / && exec /usr/bin/setsid -w /usr/bin/setpriv --reuid="${account}" --regid="${group}" --clear-groups \
    /usr/bin/env -i PATH=/usr/bin:/bin "$@")
}

# ARGS: FILE. Prints a regular file, 1 MB at most. Does not wait for the other end of a pipe.
redgres_read_file() {
  local account
  account="$(redgres_folder_account "${1%/*}")" || return 1
  redgres_run_as "${account}" /usr/bin/dd "if=$1" bs=64K count=16 iflag=nofollow,nonblock,fullblock status=none </dev/null 2>/dev/null
}

# ARGS: FILE MODE OWNER[:GROUP]. Stdin becomes FILE, whole or not at all. The owner
# counts where only root can write; elsewhere the file belongs to who can.
redgres_write_file() {
  local file="$1" mode="$2" owner="$3" account why
  if ! account="$(redgres_folder_account "${file%/*}")"; then
    printf '%s\n' "${file} was not written: its folder is missing, or anyone can write to it." >&2
    return 1
  fi
  [[ "${EUID}" -eq 0 && "${account}" == root ]] || owner=''
  # shellcheck disable=SC2016
  why="$(redgres_run_as "${account}" /bin/bash -c '
    umask 077
    next="$(/usr/bin/mktemp "$1.XXXXXX")" || exit 1
    /usr/bin/cat >"${next}" && { [[ -z "$3" ]] || /usr/bin/chown "$3" "${next}"; } &&
      /usr/bin/chmod "$2" "${next}" && /usr/bin/mv -fT -- "${next}" "$1" && exit 0
    /usr/bin/rm -f -- "${next}"
    exit 1' redgres-write "${file}" "${mode}" "${owner}" 2>&1)" && return 0
  # In a folder of the web process, it can also write to this output.
  printf '%s\n' "${file} was not written: $(redgres_plain "${why}")" >&2
  [[ "${account}" == root ]] ||
    printf '%s\n' "Its folder is in the hands of ${account}: look there for a folder or a link that does not belong." >&2
  return 1
}

# ARGS: TEXT. For everything that another account wrote and root's terminal shows: no
# control characters, nothing that turns the direction of the text, 300 letters.
redgres_plain() {
  printf '%s' "${1:0:300}" | /usr/bin/iconv -c -f UTF-8 -t UTF-8 2>/dev/null | LC_ALL=C /usr/bin/tr -d '\000-\037\177' |
    LC_ALL=C /usr/bin/sed 's/\xc2[\x80-\x9f]//g; s/\xe2\x80[\xa8-\xae]//g; s/\xe2\x81[\xa6-\xa9]//g' || true
}

# ARGS: KEY [FILE]. A setting as the service gets it: the last line counts. The web
# process can write to the file.
redgres_env_value() {
  local file="${2:-${REDGRES_ENV_FILE:-/etc/redgres/redgres.env}}" value
  [[ -f "${file}" ]] || return 0
  value="$(/usr/bin/head -c 262144 -- "${file}" | /usr/bin/tr -d '\000' | LC_ALL=C grep -a "^$1=" | /usr/bin/tail -n1 || true)"
  value="$(redgres_plain "${value#*=}")"
  value="${value#"${value%%[! ]*}"}"
  value="${value%"${value##*[! ]}"}"
  if [[ "${value}" == \"*\" || "${value}" == \'*\' ]] && [[ "${#value}" -gt 1 ]]; then
    value="${value:1:${#value}-2}"
  fi
  printf '%s' "${value}"
}
# REDGRES_FOREIGN_FOLDER_END

# Domain wizard secret *paths* only. Files are created later by the UI/API.
redgres_domain_secret_env_defaults() {
  cat <<'EOF'
REDGRES_CLOUDFLARE_TOKEN_FILE=/var/lib/redgres/secrets/cloudflare-api-token
REDGRES_TUNNEL_TOKEN_FILE=/var/lib/redgres/secrets/cloudflared-tunnel-token
REDGRES_CLOUDFLARE_OAUTH_CLIENT_FILE=/var/lib/redgres/secrets/cloudflare-oauth-client.json
REDGRES_CLOUDFLARE_OAUTH_TOKEN_FILE=/var/lib/redgres/secrets/cloudflare-oauth-token.json
REDGRES_CERTBOT_DNS_TOKEN_FILE=/var/lib/redgres/secrets/certbot-dns.ini
EOF
  if redgres_tls_helper_installed; then
    redgres_tls_helper_env_lines
  fi
}

# Only the full-stack installer puts the root helper on a host. Without it the
# app must not queue requests that nothing will ever pick up.
redgres_tls_helper_env_lines() {
  cat <<'EOF'
REDGRES_TLS_ISSUE_REQUEST_FILE=/var/lib/redgres/tls-issue.request
REDGRES_TLS_ISSUE_RESULT_FILE=/var/lib/redgres-tls/issue.result
EOF
}

redgres_tls_helper_installed() {
  [[ -e "${REDGRES_SYSTEMD_UNIT_DIR:-/etc/systemd/system}/redgres-tls-issue.path" ]]
}

# An older app-only install wrote the helper paths anyway. Removes only the exact
# lines Redgres wrote. Returns 0 when it changed the file.
redgres_drop_tls_helper_env() {
  local env_file="$1" tmp
  ! redgres_tls_helper_installed || return 1
  redgres_tls_helper_env_lines | grep -aFxqf - "${env_file}" || return 1
  tmp="$(/usr/bin/mktemp "${env_file}.XXXXXX")" || return 1
  redgres_tls_helper_env_lines | grep -aFxvf - "${env_file}" >"${tmp}" || true
  /usr/bin/chmod --reference="${env_file}" "${tmp}" 2>/dev/null || /usr/bin/chmod 600 "${tmp}"
  /usr/bin/chown --reference="${env_file}" "${tmp}" 2>/dev/null || true
  /usr/bin/mv -fT "${tmp}" "${env_file}"
}

redgres_env_ensure_lines() {
  local env_file="$1"
  local line key added=0
  [[ -f "${env_file}" ]] || return 1
  if [[ -s "${env_file}" && "$(tail -c 1 "${env_file}" | wc -l)" -eq 0 ]]; then
    printf '\n' >>"${env_file}"
  fi
  while IFS= read -r line || [[ -n "${line}" ]]; do
    [[ -n "${line}" ]] || continue
    key="${line%%=*}"
    [[ -n "${key}" && "${key}" != "${line}" ]] || continue
    if grep -aqE "^${key}=" "${env_file}"; then
      continue
    fi
    printf '%s\n' "${line}" >>"${env_file}"
    added=1
  done
  [[ "${added}" -eq 1 ]]
}

redgres_migrate_tls_result_path() {
  local env_file="$1" tmp
  grep -aq '^REDGRES_TLS_ISSUE_RESULT_FILE=/var/lib/redgres/tls-issue.result$' "${env_file}" || return 1
  tmp="$(mktemp "${env_file}.XXXXXX")" || return 1
  awk '{
    if ($0 == "REDGRES_TLS_ISSUE_RESULT_FILE=/var/lib/redgres/tls-issue.result") {
      print "REDGRES_TLS_ISSUE_RESULT_FILE=/var/lib/redgres-tls/issue.result"
    } else {
      print
    }
  }' "${env_file}" >"${tmp}"
  chmod --reference="${env_file}" "${tmp}" 2>/dev/null || chmod 600 "${tmp}"
  chown --reference="${env_file}" "${tmp}" 2>/dev/null || true
  mv -fT "${tmp}" "${env_file}"
}

redgres_ensure_secrets_dir() {
  local dir="${REDGRES_SECRETS_DIR:-/var/lib/redgres/secrets}" account
  if [[ -L "${dir}" ]]; then
    printf '%s\n' "${dir} is a link, and Redgres does not make one. Nothing was changed there." >&2
    return 1
  fi
  mkdir -p "${dir%/*}"
  account="$(redgres_folder_account "${dir%/*}")" || return 1
  # Not through a link, whatever stands there by now.
  chown -h redgres:redgres "${dir}" 2>/dev/null || true
  # shellcheck disable=SC2016
  if ! redgres_run_as "${account}" /bin/bash -c '/usr/bin/mkdir -p -m 700 "$1" && /usr/bin/chmod 700 "$1"' redgres-secrets "${dir}" </dev/null; then
    printf '%s\n' "${dir} is not a folder that the user ${account} can use." >&2
    return 1
  fi
  if [[ "${account}" == root ]]; then
    chown -h redgres:redgres "${dir}" 2>/dev/null || true
  fi
}

redgres_ensure_domain_secret_env() {
  local env_file="${1:-/etc/redgres/redgres.env}" changed=0
  redgres_ensure_secrets_dir || true
  [[ -f "${env_file}" ]] || return 1
  redgres_migrate_tls_result_path "${env_file}" && changed=1
  redgres_drop_tls_helper_env "${env_file}" && changed=1
  redgres_domain_secret_env_defaults | redgres_env_ensure_lines "${env_file}" && changed=1
  [[ "${changed}" -eq 1 ]]
}

redgres_public_ipv4() {
  local ip candidate
  for candidate in $(hostname -I 2>/dev/null); do
    candidate="${candidate// /}"
    [[ -n "${candidate}" ]] || continue
    case "${candidate}" in
      127.*|10.*|192.168.*|172.1[6-9].*|172.2[0-9].*|172.3[0-1].*|169.254.*) continue ;;
    esac
    printf '%s' "${candidate}"
    return 0
  done
  ip="$(curl -fsS --max-time 3 https://api.ipify.org 2>/dev/null || true)"
  printf '%s' "${ip}"
}

# Origin the browser will send. Must match REDGRES_BASE_URL or login is 403.
redgres_bootstrap_login_origin() {
  local pub port="${1:-8989}"
  pub="$(redgres_public_ipv4)"
  if [[ "${pub}" =~ ^[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
    printf 'http://%s:%s' "${pub}" "${port}"
  else
    printf 'http://127.0.0.1:%s' "${port}"
  fi
}

# Root-only work directory: the installer refuses an archive below /tmp.
redgres_new_release_workdir() {
  local RELEASE_JAIL='/var/lib/redgres-release'
  [[ ! -L "${RELEASE_JAIL}" ]] || die "release jail must not be a symlink"
  install -d -m 0700 -o root -g root "${RELEASE_JAIL}"
  mktemp -d "${RELEASE_JAIL}/public.XXXXXX"
}

redgres_remove_release_workdir() {
  case "$1" in
    /var/lib/redgres-release/public.*) rm -rf -- "$1" ;;
    *) printf '%s\n' 'refusing unsafe release cleanup target' >&2 ;;
  esac
}

# Replaces an installed release through the installer packaged in the release:
# snapshot, health gate, and restore on failure. Public scripts never swap an
# installed release themselves. The archive must already match SHA256SUMS.
# ARGS: WORKDIR ASSET REPAIR(0|1)
redgres_apply_release_transaction() {
  local workdir="$1" asset="$2" repair="$3" INSTALLER
  INSTALLER="$(find "${workdir}/extract" -type f -path '*/installer/install.sh' | head -n1)"
  [[ -n "${INSTALLER}" && -f "${INSTALLER}" ]] || die "release lacks its transactional installer"
  # The installer subtree is covered by SHA256SUMS. It checks that its own tree
  # is root-owned and not writable by anyone else.
  chown -R root:root "${workdir}/extract"
  chmod -R go-w "${workdir}/extract"
  REDGRES_DOMAIN_RUNTIME_IF_MANAGED=1 REDGRES_DOMAIN_PACKAGES_OPTIONAL=1 \
    REDGRES_EXPERT_TOOLS_IF_MANAGED=1 REDGRES_EXPERT_TOOLS_OPTIONAL=1 \
    REDGRES_UPDATE_REPAIR="${repair}" \
    /bin/bash -p "${INSTALLER}" update \
    --non-interactive --release "${workdir}/${asset}"
}

redgres_assert_github_download_url() {
  local url="$1" name="$2" tag="$3"
  [[ -n "${tag}" && "${tag}" != */* && "${tag}" != *..* ]] || return 1
  [[ "${url}" == "https://github.com/SSujitX/redgres/releases/download/${tag}/${name}" ]] || return 1
}

redgres_bootstrap_port() {
  local baddr="${1:-$(redgres_summary_env_value REDGRES_BOOTSTRAP_ADDRESS)}"
  local port="${baddr##*:}"
  if [[ -n "${port}" && "${port}" != "${baddr}" ]]; then
    printf '%s' "${port}"
  else
    printf '8989'
  fi
}

redgres_wait_for_healthz() {
  local healthz="${1:-http://127.0.0.1:8790/api/v1/healthz}" tries="${2:-20}"
  local ok=0 n
  for ((n = 0; n < tries; n++)); do
    if curl -fsS --connect-timeout 2 --max-time 5 "${healthz}" >/dev/null 2>&1; then
      ok=1
      break
    fi
    sleep 1
  done
  (( ok == 1 ))
}

redgres_bootstrap_port_open() {
  local addr port env_file="/etc/redgres/redgres.env"
  addr="${1:-$(redgres_summary_env_value REDGRES_BOOTSTRAP_ADDRESS "${env_file}")}"
  port="$(redgres_bootstrap_port "${addr}")"
  if command -v ss >/dev/null; then
    grep -qE ":${port}\\b" <<<"$(ss -ltn 2>/dev/null)"
    return $?
  fi
  if command -v netstat >/dev/null; then
    grep -qE ":${port}\\b" <<<"$(netstat -ltn 2>/dev/null)"
    return $?
  fi
  return 1
}

redgres_bootstrap_public_url() {
  local addr pub host port env_file="/etc/redgres/redgres.env"
  addr="$(redgres_summary_env_value REDGRES_BOOTSTRAP_ADDRESS "${env_file}")"
  pub="$(redgres_public_ipv4)"
  [[ -n "${addr}" && -n "${pub}" ]] || return 0
  host="${addr%%:*}"
  port="$(redgres_bootstrap_port "${addr}")"
  if [[ "${host}" == "0.0.0.0" || "${host}" == "::" || "${host}" == "[::]" ]]; then
    printf 'http://%s:%s' "${pub}" "${port}"
  else
    printf 'http://%s:%s' "${host}" "${port}"
  fi
}

# ARGS: DATABASE QUERY. Prints the first value the query finds in the control state.
# The web process controls that file, so what this prints is not to be trusted.
redgres_state_value() {
  local account
  [[ -x /usr/bin/python3 ]] || return 1
  account="$(redgres_folder_account "${1%/*}")" || return 1
  redgres_run_as "${account}" /usr/bin/timeout 20 /usr/bin/python3 -I - "$1" "$2" 2>/dev/null <<'PY'
import sqlite3, sys

row = sqlite3.connect(f"file:{sys.argv[1]}?mode=ro", uri=True).execute(sys.argv[2]).fetchone()
print(row[0] if row else "")
PY
}

redgres_load_console_url() {
  local sqlite env_file="/etc/redgres/redgres.env" url
  sqlite="$(redgres_summary_env_value REDGRES_SQLITE_PATH "${env_file}")"
  [[ -n "${sqlite}" ]] || sqlite="/var/lib/redgres/redgres.db"
  [[ -f "${sqlite}" ]] || return 0
  url="$(redgres_state_value "${sqlite}" 'SELECT payload FROM domain_deployment WHERE id = 1' |
    /usr/bin/python3 -I -c '
import json, sys

try:
    d = json.load(sys.stdin)
    zone = (d.get("zone_name") or "").strip()
    console = (d.get("console_hostname") or d.get("hostname") or "").strip()
except Exception:
    raise SystemExit(0)
if not console and zone:
    console = f"console.{zone}"
if console:
    print(f"https://{console}")
' 2>/dev/null)" || return 0
  if [[ "${url}" =~ ^https://[A-Za-z0-9.-]+$ ]]; then
    printf '%s' "${url}"
  fi
}

# ARGS: OPT_ROOT OWNER(1 yes, 0 no, -1 unknown)
redgres_summary_terminal() {
  if [[ -e "${REDGRES_TERMINAL_DIR:-/var/lib/redgres-terminal}/password.json" ]]; then
    printf '%s' 'on. It opens with your Redgres password.'
  elif [[ "$2" -eq 0 ]]; then
    printf 'off. To use it in the console, create the owner first, then: sudo %s/current/redgres terminal on' "$1"
  else
    printf 'off. To use it in the console: sudo %s/current/redgres terminal on' "$1"
  fi
}

redgres_owner_configured() {
  local sqlite env_file="/etc/redgres/redgres.env" count
  sqlite="$(redgres_summary_env_value REDGRES_SQLITE_PATH "${env_file}")"
  [[ -n "${sqlite}" ]] || sqlite="/var/lib/redgres/redgres.db"
  [[ -f "${sqlite}" ]] || return 1
  [[ -x /usr/bin/python3 ]] || return 2
  count="$(redgres_state_value "${sqlite}" 'SELECT COUNT(*) FROM owners')" || return 1
  # Compared as text: bash would run a command that stands in a number.
  [[ "${count}" =~ ^[1-9][0-9]*$ ]]
}

redgres_fw_note() {
  if declare -F redgres_log >/dev/null 2>&1; then
    redgres_log "$*"
  elif declare -F log >/dev/null 2>&1; then
    log "  $*"
  else
    printf '%s\n' "$*"
  fi
}

# Single operator IP only (no CIDR). Loopback/unspecified rejected.
redgres_assert_bootstrap_allow_ip() {
  local ip="$1"
  [[ -n "${ip}" ]] || return 1
  case "${ip}" in
    */*|*' '*|0.0.0.0|::|::1) return 1 ;;
  esac
  if [[ "${ip}" == *:* ]]; then
    [[ "${ip}" =~ ^[0-9a-fA-F:]+$ ]] || return 1
    return 0
  fi
  [[ "${ip}" =~ ^([0-9]{1,3}\.){3}[0-9]{1,3}$ ]] || return 1
  case "${ip}" in
    127.*) return 1 ;;
  esac
  return 0
}

redgres_ip_from_who_line() {
  local line="$1" host
  [[ -n "${line}" ]] || return 1
  case "${line}" in
    *'('*')') ;;
    *) return 1 ;;
  esac
  host="${line##*(}"
  host="${host%)}"
  host="${host#[}"
  host="${host%]}"
  redgres_assert_bootstrap_allow_ip "${host}" || return 1
  printf '%s' "${host}"
}

redgres_ssh_client_ip_from_environ_stream() {
  local key raw conn="" client=""
  while IFS= read -r -d '' key; do
    case "${key}" in
      SSH_CONNECTION=*)
        raw="${key#SSH_CONNECTION=}"
        conn="${raw%% *}"
        ;;
      SSH_CLIENT=*)
        raw="${key#SSH_CLIENT=}"
        client="${raw%% *}"
        ;;
    esac
  done
  if redgres_assert_bootstrap_allow_ip "${conn}"; then
    printf '%s' "${conn}"
    return 0
  fi
  if redgres_assert_bootstrap_allow_ip "${client}"; then
    printf '%s' "${client}"
    return 0
  fi
  return 1
}

redgres_proc_ppid() {
  local line pid=""
  [[ -r "$1" ]] || return 1
  while IFS= read -r line; do
    case "${line}" in
      PPid:*)
        pid="${line#PPid:}"
        pid="${pid#"${pid%%[![:space:]]*}"}"
        printf '%s' "${pid}"
        return 0
        ;;
    esac
  done <"$1"
  return 1
}

redgres_ssh_client_ip_from_ancestors() {
  local envf pid i found
  if [[ -n "${REDGRES_BOOTSTRAP_PROC_ENVIRON+x}" ]]; then
    envf="${REDGRES_BOOTSTRAP_PROC_ENVIRON}"
    [[ -n "${envf}" && -r "${envf}" ]] || return 1
    redgres_ssh_client_ip_from_environ_stream <"${envf}"
    return
  fi
  pid="${PPID:-}"
  i=0
  while [[ "${i}" -lt 8 && "${pid}" =~ ^[1-9][0-9]*$ ]]; do
    envf="/proc/${pid}/environ"
    if [[ -r "${envf}" ]]; then
      found="$(redgres_ssh_client_ip_from_environ_stream <"${envf}" || true)"
      if redgres_assert_bootstrap_allow_ip "${found}"; then
        printf '%s' "${found}"
        return 0
      fi
    fi
    pid="$(redgres_proc_ppid "/proc/${pid}/status" || true)"
    i=$((i + 1))
  done
  return 1
}

redgres_ssh_client_ip_from_who() {
  local line
  if [[ -n "${REDGRES_BOOTSTRAP_WHO_LINE+x}" ]]; then
    line="${REDGRES_BOOTSTRAP_WHO_LINE}"
  else
    line="$(who -m 2>/dev/null || true)"
    [[ -n "${line}" ]] || line="$(who am i 2>/dev/null || true)"
  fi
  redgres_ip_from_who_line "${line}"
}

redgres_bootstrap_allow_from() {
  local raw="${REDGRES_BOOTSTRAP_ALLOW_FROM:-}"
  if redgres_assert_bootstrap_allow_ip "${raw}"; then
    printf '%s' "${raw}"
    return 0
  fi
  raw=""
  if [[ -n "${SSH_CONNECTION:-}" ]]; then
    raw="${SSH_CONNECTION%% *}"
  fi
  if redgres_assert_bootstrap_allow_ip "${raw}"; then
    printf '%s' "${raw}"
    return 0
  fi
  raw=""
  if [[ -n "${SSH_CLIENT:-}" ]]; then
    raw="${SSH_CLIENT%% *}"
  fi
  if redgres_assert_bootstrap_allow_ip "${raw}"; then
    printf '%s' "${raw}"
    return 0
  fi
  raw="$(redgres_ssh_client_ip_from_ancestors || true)"
  if redgres_assert_bootstrap_allow_ip "${raw}"; then
    printf '%s' "${raw}"
    return 0
  fi
  raw="$(redgres_ssh_client_ip_from_who || true)"
  if redgres_assert_bootstrap_allow_ip "${raw}"; then
    printf '%s' "${raw}"
    return 0
  fi
  return 1
}

redgres_prompt_say() {
  if [[ -w /dev/tty ]]; then
    printf '%s\n' "$1" >/dev/tty
  else
    printf '%s\n' "$1" >&2
  fi
}

redgres_prompt_bootstrap_allow_ip() {
  local input="${REDGRES_BOOTSTRAP_ALLOW_TTY:-/dev/tty}" answer i
  [[ -r "${input}" ]] || return 1
  for i in 1 2 3; do
    redgres_prompt_say 'First-run console (port 8989) is limited to the public IP you enter.'
    redgres_prompt_say 'It closes after Domain & Network confirm. Leave blank three times to skip the limit.'
    if [[ -w /dev/tty ]]; then
      printf '%s' 'Public IP you will browse from: ' >/dev/tty
    else
      printf '%s' 'Public IP you will browse from: ' >&2
    fi
    IFS= read -r answer <"${input}" || return 1
    answer="${answer//[$' \t\r\n']/}"
    if redgres_assert_bootstrap_allow_ip "${answer}"; then
      printf '%s' "${answer}"
      return 0
    fi
    redgres_prompt_say 'That is not a single operator IP (no 0.0.0.0, no CIDR).'
  done
  return 1
}

redgres_resolve_bootstrap_allow_from() {
  local from
  from="$(redgres_bootstrap_allow_from || true)"
  if [[ -n "${from}" ]]; then
    printf '%s' "${from}"
    return 0
  fi
  from="$(redgres_prompt_bootstrap_allow_ip || true)"
  if redgres_assert_bootstrap_allow_ip "${from}"; then
    REDGRES_BOOTSTRAP_ALLOW_FROM="${from}"
    printf '%s' "${from}"
    return 0
  fi
  return 1
}

# Resolves the operator IP once, before anything is written, so the env file and
# UFW agree and the operator is asked at most once. Empty means unknown.
redgres_remember_bootstrap_source() {
  local requested="${REDGRES_BOOTSTRAP_ALLOW_FROM:-}" from
  [[ "${REDGRES_BOOTSTRAP_SOURCE_RESOLVED:-}" != "1" ]] || return 0
  from="$(redgres_resolve_bootstrap_allow_from || true)"
  if [[ -n "${requested}" && "${requested}" != "${from}" ]]; then
    redgres_fw_note 'REDGRES_BOOTSTRAP_ALLOW_FROM ignored: the installer takes one IP address (no list or CIDR)'
  fi
  REDGRES_BOOTSTRAP_ALLOW_FROM="${from}"
  REDGRES_BOOTSTRAP_SOURCE_RESOLVED=1
}

# An older release ignores REDGRES_BOOTSTRAP_ALLOW_FROM, so ask the installed
# binary instead of assuming it checks the source.
redgres_app_checks_bootstrap_source() {
  local bin="${1:-/opt/redgres/current/redgres}"
  [[ -f "${bin}" ]] && grep -aq 'REDGRES_BOOTSTRAP_ALLOW_FROM' "${bin}"
}

# When the first-run port closes for good. ARGS: TTL (a Go duration, empty for the
# 30m default) SERVICE_START (as systemd prints it, or empty)
redgres_bootstrap_closes() {
  local ttl="${1:-30m}" started="$2" seconds=0 since at='' limit
  if [[ "${ttl}" =~ ^(([0-9]{1,6})h)?(([0-9]{1,6})m)?(([0-9]{1,6})s)?$ ]]; then
    seconds=$((10#${BASH_REMATCH[2]:-0} * 3600 + 10#${BASH_REMATCH[4]:-0} * 60 + 10#${BASH_REMATCH[6]:-0}))
  fi
  limit="${ttl}"
  if ((seconds > 0 && seconds % 60 == 0)); then
    limit="$((seconds / 60)) minutes"
  fi
  if ((seconds > 0)) && [[ -n "${started}" ]] && since="$(date -d "${started}" +%s 2>/dev/null)"; then
    at="$(date -d "@$((since + seconds))" '+%H:%M %Z' 2>/dev/null)" || at=''
  fi
  if [[ -n "${at}" ]]; then
    printf 'at %s, %s after the service started' "${at}" "${limit}"
  else
    printf '%s after the service started' "${limit}"
  fi
}

redgres_service_started_at() {
  command -v systemctl >/dev/null 2>&1 || return 0
  systemctl show redgres.service -p ActiveEnterTimestamp --value 2>/dev/null || true
}

# The firewall of this host, for messages.
redgres_firewall_name() {
  if ! command -v ufw >/dev/null 2>&1 && command -v dnf >/dev/null 2>&1; then
    printf 'firewalld'
  else
    printf 'UFW'
  fi
}

# What really limits port 8989 right now. ARGS: ALLOWED_IP FIREWALL(on|off|not installed) APP_CHECKS(0|1)
redgres_bootstrap_exposure() {
  local from="$1" state="$2" app_checks="$3" firewall
  firewall="$(redgres_firewall_name)"
  if [[ -z "${from}" ]]; then
    if [[ "${state}" == "on" ]]; then
      printf 'no allowed IP is set in Redgres; %s is on and decides who can reach port 8989' "${firewall}"
    else
      printf 'port 8989 is OPEN to every source until the domain is confirmed (no allowed IP is set, %s %s)' "${firewall}" "${state}"
    fi
    return 0
  fi
  if [[ "${app_checks}" == "1" ]]; then
    printf '8989/tcp from %s only (checked by Redgres; %s %s)' "${from}" "${firewall}" "${state}"
  elif [[ "${state}" == "on" ]]; then
    printf '8989/tcp from %s only (%s)' "${from}" "${firewall}"
  else
    printf 'port 8989 is OPEN to every source until the domain is confirmed (%s %s, and Redgres is not checking for %s)' "${firewall}" "${state}" "${from}"
  fi
}

redgres_ufw_state() {
  if [[ "$(redgres_firewall_name)" == firewalld ]]; then
    if ! command -v firewall-cmd >/dev/null 2>&1; then
      printf '%s' 'not installed'
    elif firewall-cmd --state >/dev/null 2>&1; then
      printf '%s' 'on'
    else
      printf '%s' 'off'
    fi
  elif ! command -v ufw >/dev/null 2>&1; then
    printf '%s' 'not installed'
  elif grep -q '^Status: active' <<<"$(ufw status 2>/dev/null)"; then
    printf '%s' 'on'
  else
    printf '%s' 'off'
  fi
}

redgres_ufw_bootstrap_allow_argv() {
  local from="$1"
  printf 'allow from %s to any port 8989 proto tcp comment redgres-bootstrap' "${from}"
}

redgres_ensure_app_identity() {
  local getent='/usr/bin/getent' groupadd='/usr/sbin/groupadd' useradd='/usr/sbin/useradd'
  [[ -x "${getent}" ]] || getent="$(command -v getent || true)"
  [[ -n "${getent}" ]] || return 1
  "${getent}" group redgres >/dev/null || "${groupadd}" --system redgres
  "${getent}" passwd redgres >/dev/null || "${useradd}" --system --gid redgres --home-dir /var/lib/redgres --shell /usr/sbin/nologin redgres
  mkdir -p /var/lib/redgres /etc/redgres
  redgres_set_state_folder /opt/redgres/current/redgres
  redgres_ensure_secrets_dir || true
  chown root:redgres /etc/redgres
  chmod 750 /etc/redgres
}

# ARGS: BINARY. The containers have their folders inside the one of the web process,
# and Docker looks the paths up at every start. In a sticky folder of root the web
# process keeps its own files, but can put nothing else in the place of theirs. A
# release that does not know this cannot start with it, so it gets its folder back.
redgres_set_state_folder() {
  local dir="${REDGRES_VAR_DIR:-/var/lib/redgres}" name
  [[ -d "${dir}" && ! -L "${dir}" ]] || return 0
  if ! grep -aq 'sqlite directory of root must be closed to others' "$1" 2>/dev/null ||
    [[ ! -e "${dir}/redis" && ! -e "${dir}/pgadmin" && ! -e "${dir}/redisinsight" ]]; then
    chown redgres:redgres "${dir}" 2>/dev/null || true
    chmod 750 "${dir}"
    return 0
  fi
  # In this order: until it belongs to root, the web process can change the mode.
  chown root:redgres "${dir}" 2>/dev/null || true
  chmod 1770 "${dir}"
  # From here on nobody can exchange them, so this look is not too early.
  for name in redis pgadmin redisinsight; do
    [[ -e "${dir}/${name}" || -L "${dir}/${name}" ]] || continue
    if [[ -L "${dir}/${name}" || "$(stat -c '%U' -- "${dir}/${name}")" == redgres ]]; then
      printf '%s\n' "${dir}/${name} is not the folder the installer made: the web process put it there. Look at it before the containers start again." >&2
    fi
  done
}

redgres_chown_app_state() {
  local db='/var/lib/redgres/redgres.db'
  redgres_set_state_folder /opt/redgres/current/redgres
  if [[ -e "${db}" ]]; then
    # Not through a link: the web process can put one here.
    chown -h redgres:redgres "${db}" 2>/dev/null || true
    chown -h redgres:redgres "${db}-wal" "${db}-shm" 2>/dev/null || true
  fi
  # What root left there. Never what belongs to a container.
  find "${REDGRES_SECRETS_DIR:-/var/lib/redgres/secrets}" -mindepth 1 -maxdepth 1 ! -user redgres ! -user 5050 -execdir chown -h redgres:redgres '{}' + 2>/dev/null || true
  if [[ -f /etc/redgres/redgres.env ]]; then
    chown root:redgres /etc/redgres/redgres.env
    chmod 660 /etc/redgres/redgres.env
  fi
}

redgres_public_vault_source_ready() {
  local source="${1:-/etc/redgres/secrets/legacy-vault-secret}"
  local marker="${2:-/etc/redgres/secrets/legacy-vault-secret.managed}"
  [[ -f "${source}" && ! -L "${source}" && -s "${source}" ]] || return 1
  [[ -f "${marker}" && ! -L "${marker}" ]] || return 1
  [[ "$(/usr/bin/cat "${marker}" 2>/dev/null || true)" == 'managed-by-redgres-installer-v1' ]] || return 1
  [[ "$(/usr/bin/stat -Lc '%u:%g:%a' "${source}" 2>/dev/null || true)" == '0:0:600' ]] || return 1
  [[ "$(/usr/bin/stat -Lc '%u:%g:%a' "${marker}" 2>/dev/null || true)" == '0:0:600' ]]
}

redgres_public_binary_supports_systemd_vault_credential() {
  local binary_path="$1" version_file version major minor patch
  version_file="${binary_path%/*}/VERSION"
  [[ -f "${version_file}" && ! -L "${version_file}" ]] || return 1
  version="$(/usr/bin/tr -d '[:space:]' <"${version_file}")"
  [[ "${version}" =~ ^([0-9]+)\.([0-9]+)\.([0-9]+)$ ]] || return 1
  major="${BASH_REMATCH[1]}"
  minor="${BASH_REMATCH[2]}"
  patch="${BASH_REMATCH[3]}"
  ((10#${major} > 1)) && return 0
  ((10#${major} < 1)) && return 1
  ((10#${minor} > 1)) && return 0
  ((10#${minor} < 1)) && return 1
  ((10#${patch} >= 9))
}

redgres_public_open_trusted_vault_source() {
  local source="$1" dir meta uid gid mode fd shell_pid path_id size device inode
  [[ "${source}" == /* && -f "${source}" && ! -L "${source}" ]] || return 1
  dir="${source%/*}"
  [[ -n "${dir}" ]] || dir='/'
  while :; do
    [[ -d "${dir}" && ! -L "${dir}" ]] || return 1
    meta="$(/usr/bin/stat -Lc '%u:%a' "${dir}" 2>/dev/null || true)"
    uid="${meta%%:*}"
    mode="${meta#*:}"
    [[ "${uid}" == '0' && "${mode}" =~ ^[0-7]{3,4}$ ]] || return 1
    (( (8#${mode} & 8#022) == 0 )) || return 1
    [[ "${dir}" == '/' ]] && break
    dir="${dir%/*}"
    [[ -n "${dir}" ]] || dir='/'
  done
  exec {fd}<"${source}" || return 1
  shell_pid="${BASHPID}"
  path_id="$(/usr/bin/stat -Lc '%d:%i' "${source}" 2>/dev/null || true)"
  meta="$(/usr/bin/stat -Lc '%u:%g:%a:%s:%d:%i' "/proc/${shell_pid}/fd/${fd}" 2>/dev/null || true)"
  IFS=: read -r uid gid mode size device inode <<<"${meta}"
  if [[ "${uid}:${gid}:${mode}" != '0:0:600' || "${path_id}" != "${device}:${inode}" || ! "${size}" =~ ^[0-9]+$ ]] ||
    ((size < 1 || size > 4096)); then
    exec {fd}<&-
    return 1
  fi
  REDGRES_PUBLIC_VAULT_FD="${fd}"
  REDGRES_PUBLIC_VAULT_PID="${shell_pid}"
}

redgres_public_open_legacy_vault_source_for_comparison() {
  local source="$1" dir meta uid gid mode fd shell_pid path_id size device inode redgres_uid
  [[ "${source}" == /* && -f "${source}" && ! -L "${source}" ]] || return 1
  redgres_uid="$(/usr/bin/id -u redgres 2>/dev/null || true)"
  [[ "${redgres_uid}" =~ ^[0-9]+$ ]] || return 1
  dir="${source%/*}"
  [[ -n "${dir}" ]] || dir='/'
  while :; do
    [[ -d "${dir}" && ! -L "${dir}" ]] || return 1
    meta="$(/usr/bin/stat -Lc '%u:%a' "${dir}" 2>/dev/null || true)"
    uid="${meta%%:*}"
    mode="${meta#*:}"
    [[ ( "${uid}" == '0' || "${uid}" == "${redgres_uid}" ) && "${mode}" =~ ^[0-7]{3,4}$ ]] || return 1
    (( (8#${mode} & 8#022) == 0 )) || return 1
    [[ "${dir}" == '/' ]] && break
    dir="${dir%/*}"
    [[ -n "${dir}" ]] || dir='/'
  done
  exec {fd}<"${source}" || return 1
  shell_pid="${BASHPID}"
  path_id="$(/usr/bin/stat -Lc '%d:%i' "${source}" 2>/dev/null || true)"
  meta="$(/usr/bin/stat -Lc '%u:%g:%a:%s:%d:%i' "/proc/${shell_pid}/fd/${fd}" 2>/dev/null || true)"
  IFS=: read -r uid gid mode size device inode <<<"${meta}"
  if [[ ( "${uid}" != '0' && "${uid}" != "${redgres_uid}" ) || "${mode}" != '600' ||
    "${path_id}" != "${device}:${inode}" || ! "${size}" =~ ^[0-9]+$ ]] ||
    ((size < 1 || size > 4096)); then
    exec {fd}<&-
    return 1
  fi
  REDGRES_PUBLIC_LEGACY_COMPARE_FD="${fd}"
  REDGRES_PUBLIC_LEGACY_COMPARE_PID="${shell_pid}"
}

redgres_public_adopt_legacy_vault_secret() {
  local env_file="${1:-/etc/redgres/redgres.env}"
  local dir='/etc/redgres/secrets' source marker manifest
  local configured configured_source candidate manifest_fd manifest_path fd fd_path compare_fd compare_path tmp marker_tmp
  source="${dir}/legacy-vault-secret"
  marker="${dir}/legacy-vault-secret.managed"
  manifest="${dir}/legacy-vault-secret.adopt"
  redgres_public_vault_source_ready "${source}" "${marker}" && return 0
  [[ ! -e "${marker}" && ! -L "${marker}" ]] || return 1
  configured=''
  if [[ -e "${env_file}" || -L "${env_file}" ]]; then
    [[ -f "${env_file}" && ! -L "${env_file}" ]] || return 1
    configured="$(/usr/bin/grep -a '^REDGRES_LEGACY_VAULT_SECRET_FILE=' "${env_file}" 2>/dev/null | /usr/bin/tail -n1 || true)"
    # The unit of a newer version sets it itself, so the line does nothing.
    ! /usr/bin/grep -qs 'REDGRES_LEGACY_VAULT_SECRET_FILE=' "${REDGRES_UNIT_PATH:-/etc/systemd/system/redgres.service}" || configured=''
  fi
  if [[ ! -e "${manifest}" && ! -L "${manifest}" ]]; then
    [[ -z "${configured}" ]] && return 0
    return 1
  fi
  redgres_public_open_trusted_vault_source "${manifest}" || return 1
  manifest_fd="${REDGRES_PUBLIC_VAULT_FD}"
  manifest_path="/proc/${REDGRES_PUBLIC_VAULT_PID}/fd/${manifest_fd}"
  candidate="$(/usr/bin/cat "${manifest_path}" 2>/dev/null || true)"
  exec {manifest_fd}<&-
  [[ -n "${candidate}" && "${candidate}" == /* && "${candidate}" != *$'\n'* ]] || return 1
  redgres_public_open_trusted_vault_source "${candidate}" || return 1
  fd="${REDGRES_PUBLIC_VAULT_FD}"
  fd_path="/proc/${REDGRES_PUBLIC_VAULT_PID}/fd/${fd}"
  configured_source="${configured#REDGRES_LEGACY_VAULT_SECRET_FILE=}"
  if [[ -n "${configured}" && "${configured_source}" != "${candidate}" ]]; then
    if ! redgres_public_open_legacy_vault_source_for_comparison "${configured_source}"; then
      exec {fd}<&-
      return 1
    fi
    compare_fd="${REDGRES_PUBLIC_LEGACY_COMPARE_FD}"
    compare_path="/proc/${REDGRES_PUBLIC_LEGACY_COMPARE_PID}/fd/${compare_fd}"
    if ! /usr/bin/cmp -s "${fd_path}" "${compare_path}"; then
      exec {compare_fd}<&-
      exec {fd}<&-
      return 1
    fi
    exec {compare_fd}<&-
  fi
  [[ ! -L "${dir}" ]] || { exec {fd}<&-; return 1; }
  /usr/bin/mkdir -p "${dir}" || { exec {fd}<&-; return 1; }
  /usr/bin/chown root:redgres "${dir}" || { exec {fd}<&-; return 1; }
  /usr/bin/chmod 750 "${dir}" || { exec {fd}<&-; return 1; }
  if [[ -e "${source}" || -L "${source}" ]]; then
    redgres_public_vault_source_ready "${source}" "${marker}" && { exec {fd}<&-; return 0; }
    [[ -f "${source}" && ! -L "${source}" ]] || { exec {fd}<&-; return 1; }
    [[ "$(/usr/bin/stat -Lc '%u:%g:%a' "${source}" 2>/dev/null || true)" == '0:0:600' ]] || { exec {fd}<&-; return 1; }
    /usr/bin/cmp -s "${fd_path}" "${source}" || { exec {fd}<&-; return 1; }
  else
    tmp="$(/usr/bin/mktemp "${dir}/legacy-vault-secret.XXXXXX")" || { exec {fd}<&-; return 1; }
    if ! /usr/bin/cat "${fd_path}" >"${tmp}" || ! /usr/bin/chown root:root "${tmp}" ||
      ! /usr/bin/chmod 600 "${tmp}" || ! /usr/bin/mv -fT "${tmp}" "${source}"; then
      /usr/bin/rm -f "${tmp}"
      exec {fd}<&-
      return 1
    fi
  fi
  exec {fd}<&-
  marker_tmp="$(/usr/bin/mktemp "${dir}/legacy-vault-secret.managed.XXXXXX")" || return 1
  if ! printf '%s\n' 'managed-by-redgres-installer-v1' >"${marker_tmp}" ||
    ! /usr/bin/chown root:root "${marker_tmp}" || ! /usr/bin/chmod 600 "${marker_tmp}" ||
    ! /usr/bin/mv -fT "${marker_tmp}" "${marker}"; then
    /usr/bin/rm -f "${marker_tmp}"
    return 1
  fi
  redgres_public_vault_source_ready "${source}" "${marker}" || return 1
  /usr/bin/rm -f "${manifest}" || return 1
}

# A journal of its own for redgres.service (ADR-018), for a version that reads it.
# No release has the one without the other. ARGS: BINARY
redgres_app_unit_journal_line() {
  [[ -x "$1" && "$("$1" help 2>&1 || true)" == *'logs tidy'* ]] || return 0
  printf 'LogNamespace=redgres\n'
}

redgres_app_unit_body() {
  local binary_path="$1"
  local vault_credential='' runtime_prelude='' exec_start="ExecStart=/usr/bin/env REDGRES_ENVIRONMENT=production REDGRES_LEGACY_VAULT_SECRET_FILE= ${binary_path} serve"
  local vault_source='/etc/redgres/secrets/legacy-vault-secret'
  local vault_marker='/etc/redgres/secrets/legacy-vault-secret.managed'
  if redgres_public_vault_source_ready "${vault_source}" "${vault_marker}"; then
    vault_credential='LoadCredential=legacy-vault-secret:/etc/redgres/secrets/legacy-vault-secret'
    # Not %d here: Ubuntu 22.04 has systemd 249, which does not know it.
    if redgres_public_binary_supports_systemd_vault_credential "${binary_path}"; then
      exec_start="ExecStart=/usr/bin/env REDGRES_ENVIRONMENT=production REDGRES_LEGACY_VAULT_SECRET_FILE=\${CREDENTIALS_DIRECTORY}/legacy-vault-secret ${binary_path} serve"
    else
      runtime_prelude=$'RuntimeDirectory=redgres-vault\nRuntimeDirectoryMode=0700\nExecStartPre=/usr/bin/install -m 0600 %d/legacy-vault-secret /run/redgres-vault/legacy-vault-secret'
      exec_start="ExecStart=/usr/bin/env REDGRES_ENVIRONMENT=production REDGRES_LEGACY_VAULT_SECRET_FILE=/run/redgres-vault/legacy-vault-secret ${binary_path} serve"
    fi
  fi
  cat <<EOF
[Unit]
Description=Redgres control plane
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
User=redgres
Group=redgres
UMask=0077
$(redgres_app_unit_journal_line "${binary_path}")
EnvironmentFile=-/etc/redgres/redgres.env
${vault_credential}
${runtime_prelude}
${exec_start}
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
}

redgres_write_app_unit() {
  local binary_path="$1" unit_path="${2:-/etc/systemd/system/redgres.service}"
  redgres_public_adopt_legacy_vault_secret || die 'legacy vault migration requires root authorization: stage the exact existing bytes as root:root 0600 under trusted ancestors, point legacy-vault-secret.adopt at that copy, and retry (docs/CONFIGURATION.md). If this server never had one, delete the line REDGRES_LEGACY_VAULT_SECRET_FILE from /etc/redgres/redgres.env instead'
  mkdir -p "$(dirname "${unit_path}")"
  # Beside, then renamed: a power failure must not leave an empty unit.
  redgres_app_unit_body "${binary_path}" >"${unit_path}.next" &&
    /usr/bin/sync "${unit_path}.next" && /usr/bin/mv -fT -- "${unit_path}.next" "${unit_path}"
}

# REDGRES_BOOTSTRAP_UFW_HELPER_BEGIN
# Copy of deploy/systemd/bootstrap-ufw-remove.sh. Edit that file, then run
# ./scripts/sync-install-summary-embed.sh
redgres_bootstrap_ufw_helper_body() {
  cat <<'REDGRES_BOOTSTRAP_UFW_HELPER'
#!/bin/bash
# Removes every UFW or firewalld rule for the first-run console port 8989, then proves
# none remain. Root only: redgres-bootstrap-ufw-remove.path starts it when the app
# writes the request file. Rules for other ports are never touched.
set -euo pipefail
umask 077
PATH=/usr/sbin:/usr/bin:/sbin:/bin
export LC_ALL=C

if [[ "${EUID}" -ne 0 ]]; then
  printf '%s\n' 'bootstrap-ufw-remove: root is required; nothing was changed' >&2
  exit 1
fi

state_dir=/var/lib/redgres
request="${state_dir}/bootstrap-ufw-remove.requested"
failed="${state_dir}/bootstrap-ufw-remove.failed"

fail() {
  printf 'bootstrap-ufw-remove: %s\n' "$1" >&2
  # Renaming the request stops the path unit from retrying in a loop.
  if [[ -e "${request}" || -L "${request}" ]]; then
    rm -rf -- "${failed}"
    mv -fT -- "${request}" "${failed}" || true
  fi
  exit 1
}

# First matching rule number. Only the destination ("To") column counts, so
# 18989, an address, a source port, or a comment containing 8989 is no match.
first_rule_number() {
  awk '
    /^\[ *[0-9]+\] / {
      number = $0
      sub(/^\[ */, "", number)
      sub(/\].*/, "", number)
      to = $0
      sub(/^\[ *[0-9]+\] +/, "", to)
      if (!match(to, / +(ALLOW|DENY|REJECT|LIMIT)( |$)/)) next
      to = substr(to, 1, RSTART - 1)
      count = split(to, word, / +/)
      for (i = 1; i <= count; i++) {
        if (word[i] == "8989" || word[i] == "8989/tcp" || word[i] == "8989/udp") {
          print number
          exit
        }
      }
    }'
}

# An inactive UFW lists no numbered rules but would apply the saved ones as soon
# as it is enabled, so those are removed by their own specification.
first_saved_rule() {
  awk '
    /^ufw / {
      sub(/^ufw /, "")
      if ($1 == "route") next
      sub(/ comment .*$/, "")
      count = split($0, word, / +/)
      after_to = 0
      for (i = 1; i <= count; i++) {
        if (word[i] == "from") after_to = 0
        if (word[i] == "to") after_to = 1
        if ((word[i] == "port" && after_to && word[i + 1] == "8989") ||
            (index($0, " from ") == 0 && index($0, " to ") == 0 && word[i] ~ /^8989(\/(tcp|udp))?$/)) {
          print
          exit
        }
      }
    }'
}

if command -v ufw >/dev/null 2>&1; then
  for ((round = 0; ; round++)); do
    status="$(ufw status numbered 2>/dev/null)" || fail 'ufw status failed'
    if grep -q '^Status: inactive' <<<"${status}"; then
      saved="$(ufw show added 2>/dev/null)" || fail 'ufw show added failed'
      rule="$(first_saved_rule <<<"${saved}")"
      read -r -a spec <<<"${rule}"
      delete=(delete "${spec[@]}")
    else
      rule="$(first_rule_number <<<"${status}")"
      delete=(delete "${rule}")
    fi
    [[ -n "${rule}" ]] || break
    (( round < 200 )) || fail 'port 8989 rules remain after 200 deletions'
    ufw --force "${delete[@]}" >/dev/null 2>&1 || fail 'ufw refused to delete a port 8989 rule'
  done
fi

# Every open port and rich rule for 8989 as "ZONE<tab>OPTION<tab>VALUE".
firewalld_rules() {
  awk '
    /^[^ \t]/ { zone = $1 }
    $1 == "ports:" { for (i = 2; i <= NF; i++) if ($i ~ /^8989\//) print zone "\t--remove-port\t" $i }
    $1 == "rule" && / port port="8989" protocol=/ { sub(/^[ \t]+/, ""); print zone "\t--remove-rich-rule\t" $0 }'
}

# ARGS: COMMAND [OPTION]
close_in_firewalld() {
  local all rules zone option value
  all="$("$@" --list-all-zones 2>/dev/null)" || fail 'firewalld did not list its zones'
  rules="$(firewalld_rules <<<"${all}")"
  [[ -n "${rules}" ]] || return 0
  while IFS=$'\t' read -r zone option value; do
    "$@" --zone="${zone}" "${option}=${value}" >/dev/null 2>&1 || fail 'firewalld refused to delete a port 8989 rule'
  done <<<"${rules}"
  all="$("$@" --list-all-zones 2>/dev/null)" || fail 'firewalld did not list its zones'
  [[ -z "$(firewalld_rules <<<"${all}")" ]] || fail 'port 8989 rules remain in firewalld'
}

if command -v firewall-cmd >/dev/null 2>&1; then
  if firewall-cmd --state >/dev/null 2>&1; then
    close_in_firewalld firewall-cmd
    close_in_firewalld firewall-cmd --permanent
  else
    close_in_firewalld firewall-offline-cmd
  fi
fi

rm -rf -- "${request}" "${failed}"
REDGRES_BOOTSTRAP_UFW_HELPER
}
# REDGRES_BOOTSTRAP_UFW_HELPER_END

redgres_install_bootstrap_ufw_helper() {
  mkdir -p /usr/libexec/redgres /etc/systemd/system
  redgres_bootstrap_ufw_helper_body >/usr/libexec/redgres/bootstrap-ufw-remove.sh
  chmod 0755 /usr/libexec/redgres/bootstrap-ufw-remove.sh
  chown root:root /usr/libexec/redgres/bootstrap-ufw-remove.sh 2>/dev/null || true
  cat >/etc/systemd/system/redgres-bootstrap-ufw-remove.service <<'EOF'
[Unit]
Description=Remove Redgres bootstrap :8989 UFW rule

[Service]
Type=oneshot
User=root
ExecStart=/usr/libexec/redgres/bootstrap-ufw-remove.sh
EOF
  cat >/etc/systemd/system/redgres-bootstrap-ufw-remove.path <<'EOF'
[Unit]
Description=Remove Redgres bootstrap UFW rule when requested

[Path]
PathExists=/var/lib/redgres/bootstrap-ufw-remove.requested
Unit=redgres-bootstrap-ufw-remove.service

[Install]
WantedBy=multi-user.target
EOF
  if command -v systemctl >/dev/null 2>&1; then
    systemctl daemon-reload || true
    systemctl enable --now redgres-bootstrap-ufw-remove.path >/dev/null 2>&1 ||
      printf '%s\n' 'redgres-bootstrap-ufw-remove.path did not start; see: systemctl status redgres-bootstrap-ufw-remove.path' >&2
  fi
}

# The number marks the rule as ours: firewalld has no comments. ARGS: IP
redgres_firewalld_bootstrap_rule() {
  local family=ipv4
  [[ "$1" != *:* ]] || family=ipv6
  printf 'rule priority="8989" family="%s" source address="%s" port port="8989" protocol="tcp" accept' "${family}" "$1"
}

# In the zone that the connection of this address comes in by. ARGS: IP
redgres_firewalld_restrict_bootstrap() {
  local from="$1" rule device zone=''
  if ! command -v firewall-cmd >/dev/null 2>&1; then
    redgres_fw_note 'firewalld: not installed; no firewall rule limits port 8989'
    return 0
  fi
  if [[ -z "${from}" ]]; then
    redgres_fw_note 'firewalld: operator source IP unknown; no 8989 rule added'
    return 0
  fi
  rule="$(redgres_firewalld_bootstrap_rule "${from}")"
  if ! firewall-cmd --state >/dev/null 2>&1; then
    if firewall-offline-cmd --add-rich-rule="${rule}" >/dev/null 2>&1; then
      redgres_fw_note "firewalld: not running, so it limits nothing; saved an allow rule for ${from} to 8989 for when it is"
      return 0
    fi
  else
    device="$(ip -o route get "${from}" 2>/dev/null | sed -n 's/.* dev \([^ ]*\).*/\1/p')"
    [[ -z "${device}" ]] || zone="$(firewall-cmd --get-zone-of-interface="${device}" 2>/dev/null)" || zone=''
    [[ -n "${zone}" ]] || zone="$(firewall-cmd --get-default-zone 2>/dev/null)" || zone=''
    # No --reload: it would drop what others set only for now.
    if [[ -n "${zone}" ]] && firewall-cmd --permanent --zone="${zone}" --add-rich-rule="${rule}" >/dev/null 2>&1 &&
      firewall-cmd --zone="${zone}" --add-rich-rule="${rule}" >/dev/null 2>&1; then
      redgres_fw_note "firewalld: allow 8989/tcp from ${from} only (zone ${zone})"
      return 0
    fi
  fi
  redgres_fw_note 'firewalld: failed to add source-restricted 8989 rule'
  return 1
}

redgres_ufw_restrict_bootstrap() {
  local from
  redgres_remember_bootstrap_source
  from="${REDGRES_BOOTSTRAP_ALLOW_FROM}"
  if [[ "$(redgres_firewall_name)" == firewalld ]]; then
    redgres_firewalld_restrict_bootstrap "${from}"
    return
  fi
  if ! command -v ufw >/dev/null 2>&1; then
    redgres_fw_note 'ufw: not installed; no firewall rule limits port 8989'
    return 0
  fi
  if [[ -z "${from}" ]]; then
    redgres_fw_note 'ufw: operator source IP unknown; no 8989 rule added'
    return 0
  fi
  # Never `ufw allow 8989/tcp` (that is 0.0.0.0/0).
  if ufw allow from "${from}" to any port 8989 proto tcp comment 'redgres-bootstrap' >/dev/null 2>&1; then
    if grep -q '^Status: active' <<<"$(ufw status 2>/dev/null)"; then
      redgres_fw_note "ufw: allow 8989/tcp from ${from} only"
    else
      redgres_fw_note "ufw: inactive, so it limits nothing; saved an allow rule for ${from} to 8989 for when it is enabled"
    fi
  else
    redgres_fw_note 'ufw: failed to add source-restricted 8989 rule'
    return 1
  fi
}

redgres_install_bootstrap_firewall() {
  redgres_install_bootstrap_ufw_helper
  redgres_ufw_restrict_bootstrap || true
}

# Terminal and Logs of the console need two root helpers. Their units come with
# the release; an older release has none. ARGS: DEPLOY_DIR
redgres_install_console_helpers() {
  local dir="$1"
  [[ -f "${dir}/lib/helper_units.sh" ]] || return 0
  (
    script_dir="${dir}"
    # shellcheck disable=SC1091
    source "${dir}/lib/common.sh"
    # shellcheck disable=SC1091
    source "${dir}/lib/app_install.sh"
    # shellcheck disable=SC1091
    source "${dir}/lib/helper_units.sh"
    redgres_sync_helper_units /opt/redgres/current/redgres
  )
}

# print_install_summary VERSION CHANNEL [MODE]
# CHANNEL: stable | dev | upgrade
# MODE: unchanged (dev only — already on this version, restarted)
redgres_missing_connections() {
  local key missing=''
  for key in REDGRES_POSTGRES_HOST REDGRES_POSTGRES_DATABASE REDGRES_POSTGRES_USER REDGRES_POSTGRES_PASSWORD_FILE REDGRES_REDIS_ADMIN_URL_FILE; do
    [[ -n "$(redgres_env_value "${key}" "${1:-/etc/redgres/redgres.env}")" ]] || missing+=" ${key}"
  done
  printf '%s' "${missing# }"
}

# ARGS: VERSION [ENV_FILE]. In place of the summary: nothing here is finished yet.
redgres_print_missing_connections() {
  local env_file="${2:-/etc/redgres/redgres.env}"
  printf '\n  \033[0;33m\033[1mRedgres %s is installed, but it does NOT run yet.\033[0m\n' "$1"
  printf '  It needs a PostgreSQL 17 or 18 and a Redis 8.2 or 8.8, and this installer brings neither.\n'
  printf '  Not set in %s: %s\n\n' "${env_file}" "$(redgres_missing_connections "${env_file}")"
  cat <<EOF
  You have no PostgreSQL and Redis for it? Install everything, as root (sudo -i). That takes over what is here:

    umask 022; cd && git clone https://github.com/SSujitX/redgres.git && cd redgres && ./deploy/install.sh

  You have both? PostgreSQL must accept TLS.
  This way has a limit: only the command above sets up the password vault. Without it the console shows
  your databases, but cannot create or copy one, nor show or change its password.

  1. A PostgreSQL user for the console. It may create databases and users, and is not a superuser.
     This asks for its new password:

    sudo -u postgres createuser --pwprompt --createdb --createrole redgres_admin

  2. Two files that only Redgres can read. The first holds that password, the second one line
     like redis://default:PASSWORD@127.0.0.1:6379/0 (rediss:// when Redis is on another server):

    sudo install -o redgres -g redgres -m 600 /dev/null /etc/redgres/postgres.pass
    sudo install -o redgres -g redgres -m 600 /dev/null /etc/redgres/redis.url
    sudo nano /etc/redgres/postgres.pass
    sudo nano /etc/redgres/redis.url

  3. These lines in ${env_file}, with your values:

    REDGRES_POSTGRES_HOST=127.0.0.1
    REDGRES_POSTGRES_PORT=5432
    REDGRES_POSTGRES_DATABASE=postgres
    REDGRES_POSTGRES_USER=redgres_admin
    REDGRES_POSTGRES_PASSWORD_FILE=/etc/redgres/postgres.pass
    REDGRES_REDIS_ADMIN_URL_FILE=/etc/redgres/redis.url

  4. The owner of the console, then the start. The last command answers "status":"ok" when it runs:

    sudo /opt/redgres/current/redgres create-owner --username admin --sqlite-path /var/lib/redgres/redgres.db
    sudo systemctl enable --now redgres
    curl -fsS http://127.0.0.1:8790/api/v1/healthz

  It does not answer? The reason: sudo journalctl --namespace=+redgres -u redgres -n 20
  Then open $(redgres_env_value REDGRES_BASE_URL "${env_file}") within 30 minutes after the start.

EOF
}

redgres_print_install_summary() {
  local version="$1" channel="${2:-stable}" mode="${3:-}"
  local listen pub boot_url console_url health_ok="" svc="" owner_ok=0 bport
  local opt="/opt/redgres" etc_dir="/etc/redgres" env_file="/etc/redgres/redgres.env"
  local healthz="http://127.0.0.1:8790/api/v1/healthz" domain_step=' → Domain & Network for hostnames' sqlite

  sqlite="$(redgres_summary_env_value REDGRES_SQLITE_PATH "${env_file}")"
  listen="$(redgres_summary_env_value REDGRES_ADDRESS "${env_file}")"
  [[ -n "${listen}" ]] || listen="127.0.0.1:8790"
  pub="$(redgres_public_ipv4)"
  console_url="$(redgres_load_console_url || true)"
  local base_url baddr
  base_url="$(redgres_summary_env_value REDGRES_BASE_URL "${env_file}")"
  if [[ -z "${console_url}" && "${base_url}" == https://* ]]; then
    console_url="${base_url}"
  fi
  baddr="$(redgres_summary_env_value REDGRES_BOOTSTRAP_ADDRESS "${env_file}")"
  bport="$(redgres_bootstrap_port "${baddr}")"

  if curl -fsS --max-time 3 "${healthz}" >/dev/null 2>&1; then
    health_ok="yes"
  fi
  if redgres_owner_configured; then
    owner_ok=1
  else
    case "$?" in
      2) owner_ok=-1 ;;
    esac
  fi
  if command -v systemctl >/dev/null 2>&1 && systemctl is-active --quiet redgres.service 2>/dev/null; then
    svc="active"
  else
    svc="inactive"
  fi

  printf '\n'
  case "${channel}" in
    dev)
      if [[ "${mode}" == "unchanged" ]]; then
        printf '  \033[0;32m\033[1mAlready on %s\033[0m \033[2m(restarted; config preserved)\033[0m\n' "${version}"
      else
        printf '  \033[0;32m\033[1mDevelopment install complete\033[0m \033[2m→ %s\033[0m\n' "${version}"
      fi
      ;;
    upgrade) printf '  \033[0;32m\033[1mUpgrade complete\033[0m \033[2m→ %s\033[0m\n' "${version}" ;;
    *) printf '  \033[0;32m\033[1mRedgres application installed\033[0m \033[2m→ %s\033[0m\n' "${version}" ;;
  esac
  printf '  \033[1mBinary\033[0m     %s/current/redgres\n' "${opt}"
  printf '  \033[1mConfig\033[0m     %s/redgres.env\n' "${etc_dir}"
  if [[ "${health_ok}" == "yes" ]]; then
    if [[ "${owner_ok}" -eq 1 ]]; then
      printf '  \033[1mService\033[0m    redgres.service → %s  ·  \033[1mAPI\033[0m  \033[0;32mup\033[0m  \033[2m(owner configured)\033[0m\n' "${svc}"
    elif [[ "${owner_ok}" -eq -1 ]]; then
      printf '  \033[1mService\033[0m    redgres.service → %s  ·  \033[1mAPI\033[0m  \033[0;32mup\033[0m\n' "${svc}"
    else
      printf '  \033[1mService\033[0m    redgres.service → %s  ·  \033[1mAPI\033[0m  \033[0;32mup\033[0m  \033[2m(create owner before login)\033[0m\n' "${svc}"
    fi
  else
    printf '  \033[1mService\033[0m    redgres.service → %s  ·  \033[1mAPI\033[0m  \033[0;33mnot ready\033[0m\n' "${svc}"
  fi
  printf '\n'

  if [[ "${channel}" == "stable" ]]; then
    printf '  \033[2mScope:\033[0m control-plane binary only — PostgreSQL, Redis, PgBouncer, and Docker are \033[1mnot\033[0m installed by this script.\n'
    printf '  \033[2mFull stack:\033[0m on a fresh Ubuntu, Debian or AlmaLinux server, \033[1mgit clone\033[0m as root and run \033[1m./deploy/install.sh\033[0m to also install PostgreSQL and Redis (add --dry-run to preview).\n'
    printf '\n'
  elif [[ "${channel}" == "upgrade" ]]; then
    printf '  \033[2mScope:\033[0m application binary upgraded — config and SQLite preserved; PostgreSQL/Redis data only if installed separately.\n'
    printf '  \033[2mRollback:\033[0m app only, as root: "$(readlink -f %s/current)/installer/install.sh" rollback --non-interactive --to PRIOR_VERSION\n' "${opt}"
    printf '\n'
  elif [[ "${channel}" == "dev" ]]; then
    printf '  \033[2mScope:\033[0m control-plane binary only — PostgreSQL, Redis, PgBouncer, and Docker are \033[1mnot\033[0m installed by this script.\n'
    printf '\n'
  fi

  # Once closed, port 8989 never opens again, so nothing below may send anybody there.
  local printed_open=0 closed=0 sign_in='sign in at bootstrap URL'
  if ! redgres_bootstrap_port_open && [[ -e "$(dirname "${sqlite:-/var/lib/redgres/redgres.db}")/bootstrap.closed" ]]; then
    closed=1
    sign_in="sign in at ${console_url:-http://127.0.0.1:8790 through SSH}"
  fi
  if redgres_bootstrap_port_open; then
    if [[ -n "${base_url}" ]]; then
      printf '  \033[1mOpen\033[0m       %s\n' "${base_url}"
      printed_open=1
    else
      boot_url="$(redgres_bootstrap_public_url || true)"
      if [[ -n "${boot_url}" ]]; then
        printf '  \033[1mOpen\033[0m       %s\n' "${boot_url}"
        printed_open=1
      fi
    fi
    if [[ -n "${console_url}" ]]; then
      printf '  \033[1mConsole\033[0m    %s  \033[2m(Cloudflare Access)\033[0m\n' "${console_url}"
    fi
  elif [[ -n "${console_url}" ]]; then
    printf '  \033[1mConsole\033[0m    %s\n' "${console_url}"
  fi

  if [[ "${printed_open}" -eq 0 && -n "${pub}" && ( "${baddr}" == 0.0.0.0:* || "${baddr}" == [::]:* ) ]]; then
    if redgres_bootstrap_port_open; then
      printf '  \033[1mOpen\033[0m       http://%s:%s\n' "${pub}" "${bport}"
      printed_open=1
    elif [[ "${closed}" -eq 0 ]]; then
      printf '  \033[2mExpected\033[0m  http://%s:%s  \033[2m(when bootstrap is listening)\033[0m\n' "${pub}" "${bport}"
    fi
  fi

  if [[ "${baddr}" == 0.0.0.0:* || "${baddr}" == [::]:* ]]; then
    local allow_from app_checks=0
    allow_from="$(redgres_summary_env_value REDGRES_BOOTSTRAP_ALLOW_FROM "${env_file}")"
    if redgres_app_checks_bootstrap_source "${opt}/current/redgres"; then
      app_checks=1
    fi
    if redgres_bootstrap_port_open; then
      printf '  \033[0;33mBootstrap\033[0m  Open the printed URL now. Port %s closes for good %s.\n' "${bport}" \
        "$(redgres_bootstrap_closes "$(redgres_summary_env_value REDGRES_BOOTSTRAP_TTL "${env_file}")" "$(redgres_service_started_at)")"
    elif [[ "${closed}" -eq 1 ]]; then
      printf '  \033[0;33mBootstrap\033[0m  Port %s is closed for good.\n' "${bport}"
    fi
    printf '  \033[0;33mWay back in\033[0m ssh -L 8790:127.0.0.1:8790 root@%s  then open http://127.0.0.1:8790 on your own computer\n' "${pub:-SERVER}"
    if [[ "${closed}" -eq 0 ]]; then
      printf '  \033[0;33mAccess\033[0m     %s\n' "$(redgres_bootstrap_exposure "${allow_from}" "$(redgres_ufw_state)" "${app_checks}")"
      printf '             Change the IP: REDGRES_BOOTSTRAP_ALLOW_FROM in %s, then systemctl restart redgres (and allow it in %s if on).\n' "${env_file}" "$(redgres_firewall_name)"
    fi
  fi

  if redgres_tls_helper_installed; then
    printf '  \033[2mDomain & TLS:\033[0m Server → Domain & Network in the console.\n'
  else
    domain_step=''
    printf '  \033[0;33mDomain\033[0m     This install has no tunnel connector (cloudflared) and no certificate helper.\n'
    printf '             Domain & Network can create the DNS records, tunnel, and Access apps at Cloudflare, but the\n'
    printf '             hostnames will not reach this server and it cannot issue or renew certificates.\n'
    printf '             For a working domain use the full stack: git clone, then ./deploy/install.sh as root.\n'
  fi
  printf '\n'
  if [[ "${owner_ok}" -eq 1 ]]; then
    printf '  \033[1mNext\033[0m       %s → change password if prompted%s.\n' "${sign_in}" "${domain_step}"
  elif [[ "${owner_ok}" -eq -1 ]]; then
    printf '  \033[1mNext\033[0m       %s (or create owner if this is a fresh host).\n' "${sign_in}"
  else
    printf '  \033[1mNext\033[0m       create owner:\n'
    printf '    %s/current/redgres create-owner --username admin --sqlite-path /var/lib/redgres/redgres.db\n' "${opt}"
    printf '  \033[2mThen\033[0m       %s%s.\n' "${sign_in}" "${domain_step}"
  fi
  printf '\n'
  if [[ -f /etc/systemd/system/redgres-terminal.socket ]]; then
    printf '  \033[1mTerminal\033[0m   %s\n\n' "$(redgres_summary_terminal "${opt}" "${owner_ok}")"
  fi
  printf '  \033[2mLoopback:\033[0m http://%s  (tunnel origin — not public)\n' "${listen}"
  case "${channel}" in
    dev) printf '  \033[2mChannel:\033[0m install-dev.sh  ·  stable: install.sh / upgrade.sh\n' ;;
    upgrade) printf '  \033[2mChannel:\033[0m upgrade.sh  ·  dev: install-dev.sh\n' ;;
    *) printf '  \033[2mChannel:\033[0m install.sh / upgrade.sh  ·  dev: install-dev.sh\n' ;;
  esac
  printf '\n'
}
# REDGRES_INSTALL_SUMMARY_END
REDGRES_INSTALL_SUMMARY
}
_redgres_load_install_summary

[[ "${EUID}" -eq 0 ]] || die "Run with sudo"

REQUESTED_VERSION="${REDGRES_VERSION:-}"
NONINTERACTIVE=0
RELEASE_JSON=""
while [[ $# -gt 0 ]]; do
  case "$1" in
    v=*|version=*|--version=*) REQUESTED_VERSION="${1#*=}" ;;
    --version|-v) shift; REQUESTED_VERSION="${1:-}" ;;
    latest|LATEST) REQUESTED_VERSION="" ;;
    v[0-9]*|[0-9]*.[0-9]*) REQUESTED_VERSION="$1" ;;
    --force) FORCE=1 ;;
    --non-interactive|-y) NONINTERACTIVE=1 ;;
    *) die "unknown install arg: $1 (use v=1.0.0, --non-interactive, or REDGRES_VERSION=1.0.0)" ;;
  esac
  shift || true
done
FORCE="${FORCE:-0}"
[[ "${REDGRES_NONINTERACTIVE:-}" == "1" ]] && NONINTERACTIVE=1

normalize_tag() {
  local raw="$1"
  raw="$(printf '%s' "${raw}" | tr -d '[:space:]')"
  [[ -z "${raw}" || "${raw}" == "latest" || "${raw}" == "LATEST" ]] && { printf ''; return 0; }
  case "${raw}" in
    v*) printf '%s' "${raw}" ;;
    *) printf 'v%s' "${raw}" ;;
  esac
}

INSTALLED=0
if [[ -x "${OPT_ROOT}/current/redgres" && -f "${ETC_ROOT}/redgres.env" && -f "${UNIT_PATH}" ]]; then
  INSTALLED=1
  if [[ "${FORCE}" -ne 1 ]]; then
    die "Redgres already installed at ${OPT_ROOT}. Use upgrade.sh to move forward, or re-run with --force (application only)."
  fi
  log "${YELLOW}Existing install detected; --force replaces the application release and restores it if the new one is not healthy.${NC}"
elif [[ -e "${OPT_ROOT}/releases" ]]; then
  log "${YELLOW}Unfinished install detected; continuing it.${NC}"
fi

command -v curl >/dev/null || die "curl is required"
command -v tar >/dev/null || die "tar is required"
command -v sha256sum >/dev/null || die "sha256sum is required"

resolve_release() {
  local tag="$1" url body
  if [[ -n "${RELEASE_JSON}" ]]; then
    printf '%s' "${RELEASE_JSON}"
    return 0
  fi
  if [[ -z "${tag}" ]]; then
    url="${API}/releases/latest"
  else
    url="${API}/releases/tags/${tag}"
  fi
  body="$(curl -fsSL -H 'Accept: application/vnd.github+json' "${url}")" || die "GitHub release not found: ${tag:-latest}"
  RELEASE_JSON="${body}"
  printf '%s' "${body}"
}

release_version_from_json() {
  local json="$1" ver
  ver="$(printf '%s' "${json}" | sed -n 's/.*"tag_name"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' | head -n1)"
  ver="${ver#v}"
  [[ -n "${ver}" ]] || return 1
  printf '%s' "${ver}"
}

pick_release_tag() {
  local latest_ver choice pinned json
  if [[ -n "${REQUESTED_VERSION}" ]]; then
    TAG="$(normalize_tag "${REQUESTED_VERSION}")"
    return 0
  fi
  if [[ "${NONINTERACTIVE}" -eq 1 ]]; then
    TAG=""
    return 0
  fi

  json="$(curl -fsSL -H 'Accept: application/vnd.github+json' "${API}/releases/latest")" || die "GitHub did not name the latest release. It may be limiting requests from this address: wait an hour and try again"
  RELEASE_JSON="${json}"
  latest_ver="$(release_version_from_json "${json}" || true)"
  [[ -n "${latest_ver}" ]] || latest_ver="unknown"

  log ""
  log "  ${BOLD}Redgres version${NC}"
  log "    1) Latest release (${latest_ver}) ${DIM}[default]${NC}"
  log "    2) Pin a version (e.g. 1.0.0)"
  if [[ -e /dev/tty ]]; then
    read -r -p "  Choice [1]: " choice </dev/tty || choice="1"
  else
    choice="1"
  fi
  choice="${choice:-1}"
  case "${choice}" in
    2)
      if [[ -e /dev/tty ]]; then
        read -r -p "  Version: " pinned </dev/tty || pinned=""
      else
        pinned=""
      fi
      [[ -n "${pinned}" ]] || die "no version entered"
      TAG="$(normalize_tag "${pinned}")"
      RELEASE_JSON=""
      ;;
    *)
      TAG=""
      ;;
  esac
}

ASSET_NAME=""
TARBALL_URL=""
SUMS_URL=""
VERSION_FILE=""

pick_assets() {
  local json="$1"
  VERSION_FILE="$(printf '%s' "${json}" | sed -n 's/.*"tag_name"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' | head -n1)"
  VERSION_FILE="${VERSION_FILE#v}"
  [[ -n "${VERSION_FILE}" ]] || die "release tag_name missing"
  ASSET_NAME="redgres_${VERSION_FILE}_linux_amd64.tar.gz"
  TARBALL_URL="$(printf '%s' "${json}" | tr ',' '\n' | sed -n "s/.*\"browser_download_url\"[[:space:]]*:[[:space:]]*\"\\([^\"]*${ASSET_NAME}\\)\".*/\\1/p" | head -n1)"
  SUMS_URL="$(printf '%s' "${json}" | tr ',' '\n' | sed -n 's/.*"browser_download_url"[[:space:]]*:[[:space:]]*"\([^"]*SHA256SUMS\)".*/\1/p' | head -n1)"
  [[ -n "${TARBALL_URL}" ]] || die "release asset ${ASSET_NAME} not found"
  [[ -n "${SUMS_URL}" ]] || die "release asset SHA256SUMS not found"
  redgres_assert_github_download_url "${TARBALL_URL}" "${ASSET_NAME}" "v${VERSION_FILE}" || die "release URL is not the expected GitHub asset"
  redgres_assert_github_download_url "${SUMS_URL}" "SHA256SUMS" "v${VERSION_FILE}" || die "SHA256SUMS URL is not the expected GitHub asset"
}

log ""
log "  ${CYAN}${BOLD}Redgres application installer${NC}"
log "  ${DIM}Control-plane binary only — PostgreSQL/Redis/PgBouncer/Docker are separate${NC}"
[[ "${INSTALLED}" -eq 1 ]] || log "  It needs a PostgreSQL 17 or 18 and a Redis 8.2 or 8.8 that you already have. Without them, use ${BOLD}deploy/install.sh${NC} instead (README, \"Full stack\")."
log ""

pick_release_tag

RELEASE_JSON="$(resolve_release "${TAG:-}")"
pick_assets "${RELEASE_JSON}"

WORKDIR="$(redgres_new_release_workdir)"
trap 'redgres_remove_release_workdir "${WORKDIR}"' EXIT
cd "${WORKDIR}"

log "  Downloading ${ASSET_NAME}..."
curl -fsSL -o "${ASSET_NAME}" "${TARBALL_URL}"
curl -fsSL -o SHA256SUMS "${SUMS_URL}"

grep -E "^[0-9a-f]{64}  ${ASSET_NAME}\$" SHA256SUMS >/dev/null || die "SHA256SUMS missing exact entry for ${ASSET_NAME}"
sha256sum -c SHA256SUMS --ignore-missing >/dev/null 2>&1 || {
  expected="$(awk -v f="${ASSET_NAME}" '$2==f {print $1}' SHA256SUMS)"
  actual="$(sha256sum "${ASSET_NAME}" | awk '{print $1}')"
  [[ "${expected}" == "${actual}" ]] || die "release checksum verification failed"
}

mkdir -p extract
tar --no-same-owner -xzf "${ASSET_NAME}" -C extract
BIN="$(find extract -type f -name redgres | head -n1)"
VERF="$(find extract -type f -name VERSION | head -n1)"
[[ -n "${BIN}" && -x "${BIN}" ]] || die "archive missing redgres binary"
[[ -n "${VERF}" ]] || die "archive missing VERSION"
VERSION_FILE="$(tr -d '\r\n' <"${VERF}")"

if [[ "${INSTALLED}" -eq 1 ]]; then
  redgres_apply_release_transaction "${WORKDIR}" "${ASSET_NAME}" 1 ||
    die "install failed; the previous release was restored. Fix the problem above and run the same command again."
  redgres_print_install_summary "${VERSION_FILE}" stable
  exit 0
fi

DEST="${OPT_ROOT}/releases/${VERSION_FILE}"
mkdir -p "${ETC_ROOT}"
redgres_ensure_app_identity
redgres_public_adopt_legacy_vault_secret || die 'legacy vault migration requires root authorization before changing the current release (docs/CONFIGURATION.md)'
mkdir -p "${DEST}"
install -m 0755 "${BIN}" "${DEST}/redgres"
install -m 0644 "${VERF}" "${DEST}/VERSION"
ln -sfn "${DEST}" "${OPT_ROOT}/current"

if [[ ! -f "${ETC_ROOT}/redgres.env" ]]; then
  ORIGIN="$(redgres_bootstrap_login_origin 8989)"
  redgres_remember_bootstrap_source
  cat >"${ETC_ROOT}/redgres.env.next" <<EOF
REDGRES_ENVIRONMENT=production
REDGRES_ADDRESS=127.0.0.1:8790
REDGRES_BOOTSTRAP_ADDRESS=0.0.0.0:8989
REDGRES_BASE_URL=${ORIGIN}
REDGRES_SQLITE_PATH=/var/lib/redgres/redgres.db
REDGRES_COOKIE_SECURE=false
REDGRES_BOOTSTRAP_ALLOW_FROM=${REDGRES_BOOTSTRAP_ALLOW_FROM}
REDGRES_BOOTSTRAP_UFW_REMOVE_CMD=/usr/libexec/redgres/bootstrap-ufw-remove.sh
EOF
  redgres_domain_secret_env_defaults >>"${ETC_ROOT}/redgres.env.next"
  mv -fT "${ETC_ROOT}/redgres.env.next" "${ETC_ROOT}/redgres.env"
fi
redgres_ensure_domain_secret_env "${ETC_ROOT}/redgres.env" || true
chmod 0660 "${ETC_ROOT}/redgres.env"
chown root:redgres "${ETC_ROOT}/redgres.env"

redgres_write_app_unit "${OPT_ROOT}/current/redgres" "${UNIT_PATH}"
redgres_install_bootstrap_firewall
redgres_chown_app_state

systemctl daemon-reload
MISSING="$(redgres_missing_connections "${ETC_ROOT}/redgres.env")"
if [[ -n "${MISSING}" ]]; then
  # It would only fail at every start.
  systemctl disable --now redgres.service >/dev/null 2>&1 || true
else
  systemctl enable redgres.service >/dev/null
  systemctl restart redgres.service || true
fi

INSTALLER="$(find extract -type f -path '*/installer/install.sh' | head -n1)"
redgres_install_console_helpers "${WORKDIR}/${INSTALLER%/install.sh}" ||
  log "  ${YELLOW}Terminal, Logs, Updates and database access of the console were not set up. Run the installer again with --force to try once more.${NC}"

if [[ -n "${MISSING}" ]]; then
  redgres_print_missing_connections "${VERSION_FILE}" "${ETC_ROOT}/redgres.env"
  exit 1
fi
redgres_wait_for_healthz "${HEALTHZ}" 30 ||
  die "Redgres ${VERSION_FILE} is installed, but it does not answer. The reason: journalctl --namespace=+redgres -u redgres -n 20. Correct the setting it names in ${ETC_ROOT}/redgres.env, then: systemctl restart redgres"
redgres_print_install_summary "${VERSION_FILE}" stable
