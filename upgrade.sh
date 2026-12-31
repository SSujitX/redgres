#!/usr/bin/env bash
# Redgres upgrade (DockLift-parity UX). Always targets GitHub latest release.
# Preserves /etc/redgres and /var/lib/redgres (SQLite). PostgreSQL/Redis only if installed separately.
#
#   curl -fsSL https://raw.githubusercontent.com/SSujitX/redgres/master/upgrade.sh | sudo bash
#   curl -fsSL .../upgrade.sh | sudo bash -s -- --repair    # reinstall the version already installed
set -euo pipefail

RED='\033[0;31m'; GREEN='\033[0;32m'; CYAN='\033[0;36m'; YELLOW='\033[0;33m'
BOLD='\033[1m'; DIM='\033[2m'; NC='\033[0m'

REPO="SSujitX/redgres"
OPT_ROOT="/opt/redgres"
UNIT_PATH="/etc/systemd/system/redgres.service"

die() { printf '%b\n' "${RED}Error: $*${NC}" >&2; exit 1; }
log() { printf '%b\n' "$*"; }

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
      return $?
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
    return $?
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

# ARGS: FILE MODE OWNER[:GROUP]. Stdin becomes FILE, whole or not at all, also when the
# power goes: without the sync a power cut leaves the new name with nothing in it. The owner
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
    # A run that is killed leaves this file, in folders such as /etc/logrotate.d, too. There
    # nobody reads one that ends in ~, and the uninstaller finds it by this name.
    next="$(/usr/bin/mktemp "$1.redgres.XXXXXX~")" || exit 1
    /usr/bin/cat >"${next}" && { [[ -z "$3" ]] || /usr/bin/chown "$3" "${next}"; } &&
      /usr/bin/chmod "$2" "${next}" && /usr/bin/sync -- "${next}" && /usr/bin/mv -fT -- "${next}" "$1" && exit 0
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

# ARGS: FILE FILE. Whether both are there and say the same. Not cmp: a small AlmaLinux has
# none, and the application alone installs no packages.
redgres_same_file() {
  local one two
  one="$(/usr/bin/sha256sum 2>/dev/null <"$1")" && two="$(/usr/bin/sha256sum 2>/dev/null <"$2")" && [[ "${one}" == "${two}" ]]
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

# ARGS: PACKAGE... From the repositories of the system, for a script that runs before the
# installer is there. When it does not work, WHY is the reason in one line.
redgres_add_packages() {
  local said rc=0
  said="$(
    exec 2>&1 </dev/null
    export LC_ALL=C DEBIAN_FRONTEND=noninteractive NEEDRESTART_SUSPEND=1
    if command -v apt-get >/dev/null; then
      # A new server can have no lists yet. When they do not come, the next line fails and says so.
      apt-get -o DPkg::Lock::Timeout=300 update || true
      apt-get -o DPkg::Lock::Timeout=300 -o Dpkg::Use-Pty=0 install -y --no-install-recommends "$@"
    else
      dnf -y --setopt=install_weak_deps=False install "$@"
    fi
  )" || rc=$?
  WHY=''
  [[ "${rc}" -ne 0 ]] || return 0
  # Some errors are only a heading, and the reason stands indented below it.
  WHY="$(LC_ALL=C awk '
    why != "" && !/^[ \t]/ { exit }
    why != "" || /^(E:|Error:|dpkg: error|W: Failed to fetch)/ { gsub(/^[ \t]+|[ \t]+$/, ""); why = why (why == "" ? "" : " ") $0 }
    NF { last = $0 }
    END { print why == "" ? last : why }' <<<"${said}")"
  # The address of a repository or a proxy can have a password or a token in it.
  WHY="$(LC_ALL=C sed -E -e 's#://[^/[:space:]]*@#://#g' -e 's#(://[^?[:space:]]*\?)[^[:space:]]+#\1[hidden]#g' \
    -e 's#(token|secret|password)=[^[:space:]]+#\1=[hidden]#Ig' <<<"${WHY}")"
  WHY="$(redgres_plain "${WHY}")"
  return "${rc}"
}

# Replaces an installed release through the installer packaged in the release:
# snapshot, health gate, and restore on failure. Public scripts never swap an
# installed release themselves. The archive must already match SHA256SUMS.
# ARGS: WORKDIR ASSET REPAIR(0|1)
redgres_apply_release_transaction() {
  local workdir="$1" asset="$2" repair="$3" INSTALLER kept
  INSTALLER="$(find "${workdir}/extract" -type f -path '*/installer/install.sh' | head -n1)"
  [[ -n "${INSTALLER}" && -f "${INSTALLER}" ]] || die "release lacks its transactional installer"
  # An installer from before the restores (ADR-025) leaves their units behind, which would
  # start a program that does not know them, and begins in the middle of a restore. The
  # installed release has kept its own, which takes back what it brought.
  kept="$(readlink -f "${OPT_ROOT}/current" 2>/dev/null || true)/installer"
  if [[ -f "${kept}/systemd/redgres-restore.service" && ! -f "${INSTALLER%/*}/systemd/redgres-restore.service" ]]; then
    INSTALLER="${kept}/install.sh"
  fi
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

# Where the console of this server answers.
redgres_local_healthz() {
  local address
  address="$(redgres_env_value REDGRES_ADDRESS)"
  # The web process can write to the settings. The name could lead to ::1, which nobody holds.
  [[ "${address}" =~ ^(127(\.[0-9]{1,3}){3}|localhost|\[::1\]):[0-9]{1,5}$ ]] || address=127.0.0.1:8790
  printf 'http://%s/api/v1/healthz' "${address/#localhost/127.0.0.1}"
}

# ARGS: URL. As in deploy/lib/release.sh: whether an answer from there can come from the console. While root holds the port and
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

# ARGS: URL [TRIES]
redgres_wait_for_healthz() {
  local healthz="$1" tries="${2:-20}"
  local ok=0 n
  for ((n = 0; n < tries; n++)); do
    if redgres_console_has_port "${healthz}" && curl -fsS --connect-timeout 2 --max-time 5 "${healthz}" >/dev/null 2>&1; then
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
  # What was typed before is no answer to this. Without a person the input has ended, which
  # shows as an empty byte, once: who takes it and reads on waits for ever.
  if [[ -t 0 ]]; then
    while IFS= read -rsn1 -d '' -t 0.01 answer; do
      [[ -n "${answer}" ]] || return 1
    done
  fi <"${input}"
  for i in 1 2 3; do
    redgres_prompt_say 'The first page of the console opens on port 8989 for one address only.'
    redgres_prompt_say 'Leave it empty, and it opens through SSH only.'
    if [[ -w /dev/tty ]]; then
      printf '%s' 'Public address of the computer you browse with: ' >/dev/tty
    else
      printf '%s' 'Public address of the computer you browse with: ' >&2
    fi
    IFS= read -r answer <"${input}" || return 1
    answer="${answer//[$' \t\r\n']/}"
    [[ -n "${answer}" ]] || return 1
    if redgres_assert_bootstrap_allow_ip "${answer}"; then
      printf '%s' "${answer}"
      return 0
    fi
    redgres_prompt_say 'That is not one address, like 198.51.100.24.'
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

# An older release closes the setup address after 30 minutes, whoever may use it. So ask
# the installed binary, as above.
redgres_app_keeps_setup_address() {
  local bin="${1:-/opt/redgres/current/redgres}"
  [[ -f "${bin}" ]] && grep -aq 'the setup address stays open until the console is used over its domain' "${bin}"
}

# How long the setup address stays open, as a Go duration. Prints nothing when there is no
# limit but the first use of the console over its domain (ADR-024). The same rule as
# BootstrapLimit in internal/config: no entry is larger than an IPv4 /24 or an IPv6 /64.
# ARGS: REDGRES_BOOTSTRAP_TTL REDGRES_BOOTSTRAP_ALLOW_FROM [BINARY]
redgres_bootstrap_limit() {
  local entry small
  local -a entries=()
  if [[ -n "$1" ]]; then
    printf '%s' "$1"
    return 0
  fi
  IFS=', ' read -ra entries <<<"$2"
  if ((${#entries[@]} == 0)) || ! redgres_app_keeps_setup_address "${3:-}"; then
    printf '30m'
    return 0
  fi
  for entry in "${entries[@]}"; do
    small=24
    [[ "${entry}" != *:* ]] || small=64
    if [[ ! "${entry}" =~ ^[0-9A-Fa-f:.]+(/([0-9]{1,3}))?$ ]] ||
      [[ -n "${BASH_REMATCH[2]:-}" && "$((10#${BASH_REMATCH[2]:-0}))" -lt "${small}" ]]; then
      printf '30m'
      return 0
    fi
  done
}

# When the setup address closes for good. ARGS: LIMIT (a Go duration) SERVICE_START (as
# systemd prints it, or empty)
redgres_bootstrap_closes() {
  local ttl="$1" started="$2" seconds=0 since at='' limit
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
      printf 'port 8989 is OPEN to every source (no allowed IP is set, %s %s)' "${firewall}" "${state}"
    fi
    return 0
  fi
  if [[ "${app_checks}" == "1" ]]; then
    printf '8989/tcp from %s only (checked by Redgres; %s %s)' "${from}" "${firewall}" "${state}"
  elif [[ "${state}" == "on" ]]; then
    printf '8989/tcp from %s only (%s)' "${from}" "${firewall}"
  else
    printf 'port 8989 is OPEN to every source (%s %s, and Redgres is not checking for %s)' "${firewall}" "${state}" "${from}"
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

# ARGS: MARKER, in the sticky folder of root. The console writes "the setup address is closed for
# good" as its own file, and before 1.6.3 it stayed that way: a console that was taken over could
# delete it and have the port opened again (ADR-038). Whatever is there counts as closed, so a new
# file of root takes its place. Never chown or chmod on the old one: the web process can make a link
# of it between the look and the change.
redgres_own_closed_marker() {
  local marker="$1" next
  [[ -e "${marker}" || -L "${marker}" ]] || return 0
  if [[ -f "${marker}" && ! -L "${marker}" && "$(stat -c '%u' -- "${marker}")" == 0 ]]; then return 0; fi
  if next="$(mktemp -- "${marker}.XXXXXXXX")"; then
    if printf '%s\n' 1 >"${next}" && chmod 0640 "${next}"; then
      chown root:redgres "${next}" 2>/dev/null || true
      # Only a folder has to go first, again when the web process makes the next one meanwhile.
      # Anything else is replaced in one step, so it is never gone.
      for _ in 1 2 3 4 5 6 7 8 9 10; do
        [[ ! -d "${marker}" || -L "${marker}" ]] || rm -rf -- "${marker}" || true
        ! mv -fT -- "${next}" "${marker}" 2>/dev/null || return 0
      done
    fi
    rm -f -- "${next}"
  fi
  printf '%s\n' "${marker} could not be given to root, so the console could have port 8989 opened again. Run upgrade.sh with --repair to try again" >&2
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
  redgres_own_closed_marker "${dir}/bootstrap.closed"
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
    if ! redgres_same_file "${fd_path}" "${compare_path}"; then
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
    redgres_same_file "${fd_path}" "${source}" || { exec {fd}<&-; return 1; }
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
# Closes the first-run console port 8989: removes every UFW or firewalld rule for it, proves that
# none remain, and closes the socket that root holds there. Root only:
# redgres-bootstrap-ufw-remove.path starts it when the app writes the request file. Rules for
# other ports are never touched.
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

# The console has let go of the port, and root still holds it (ADR-038). Last, because from now on
# any account can take it, and with a rule left other computers would reach that one.
socket=/etc/systemd/system/redgres-setup.socket
if [[ -e "${socket}" ]]; then
  systemctl disable --now redgres-setup.socket >/dev/null 2>&1 || true
  ! systemctl is-active --quiet redgres-setup.socket || fail 'systemd did not close the port'
  rm -f -- "${socket}"
  systemctl daemon-reload >/dev/null 2>&1 || true
fi

# The setup port is closed for good, and the marker that says so belongs to root: the web process
# (account redgres) can write to the sticky state directory, but cannot delete a file of root there
# to have redgres-setup.socket made again at the next start (ADR-024, ADR-038, invariant 18).
# One of root stays as it is. The web process can ask for this job at any time, so taking it away
# and making it again would give it a moment without any.
# What the web process made there counts as closed, too, and is replaced: through a mktemp name that
# it cannot guess, so that no write of root follows a link of it, and with one mv, so that a file or
# a link is never gone. Only a directory has to go first; it is tried again when the web process
# makes the next one meanwhile. All this is before the request is cleared: when it fails, the .path
# unit starts the job again, a few times. Keep the literal path; the unit test rewrites /var/lib/redgres.
closed=/var/lib/redgres/bootstrap.closed
roots_marker() { [[ -f "${closed}" && ! -L "${closed}" && "$(stat -c %u -- "${closed}")" == "${EUID}" ]]; }
# Only where the directory belongs to root and is sticky, as on a full server. In one of the web
# process (the application alone, or an older version) it could put a link in the place of the mktemp
# file, and chown and chmod would follow it to any file of the server. A marker of root protects
# nothing there either; the one of the web process itself stays. No directory, after an uninstall,
# needs no marker.
if [[ ! -L "${state_dir}" && -k "${state_dir}" && "$(stat -c %u -- "${state_dir}")" == "${EUID}" ]] && ! roots_marker; then
  marker_tmp="$(mktemp -- "${closed}.XXXXXXXX")"
  printf '%s\n' 1 >"${marker_tmp}"
  chown root:redgres "${marker_tmp}" 2>/dev/null || true
  chmod 0640 "${marker_tmp}"
  for _ in 1 2 3 4 5 6 7 8 9 10; do
    [[ ! -d "${closed}" || -L "${closed}" ]] || rm -rf -- "${closed}" || true
    ! mv -fT -- "${marker_tmp}" "${closed}" 2>/dev/null || break
  done
  if ! roots_marker; then
    rm -f -- "${marker_tmp}"
    printf '%s\n' 'bootstrap-ufw-remove: the marker of the closed port could not be written' >&2
    exit 1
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
  # Closed for good, on an installation that kept its records. It needs no rule again.
  [[ -e "${REDGRES_STATE_DIR:-/var/lib/redgres}/bootstrap.closed" ]] || redgres_ufw_restrict_bootstrap || true
}

# Before the first start: from then on root holds the ports of the console (ADR-038). An older
# release opens them itself. ARGS: DEPLOY_DIR BINARY
redgres_install_console_ports() {
  local dir="$1"
  [[ -f "${dir}/lib/port_units.sh" ]] || return 0
  (
    # shellcheck disable=SC2034 # for the files below
    script_dir="${dir}"
    for lib in common platform platform_rhel app_install port_units; do
      # shellcheck disable=SC1090
      source "${dir}/lib/${lib}.sh"
    done
    redgres_install_port_units "$2"
  )
}

# The root helpers and jobs of the console. Their units come with the release; an older
# release has none. Backups are for a server that has the databases of a full installation,
# which kept them when only the console was removed. ARGS: DEPLOY_DIR
redgres_install_console_helpers() {
  local dir="$1"
  [[ -f "${dir}/lib/helper_units.sh" ]] || return 0
  (
    # shellcheck disable=SC2034 # for the files below
    script_dir="${dir}" failed=0
    for lib in common platform platform_rhel mutate app_install backup_units helper_units; do
      # shellcheck disable=SC1090
      source "${dir}/lib/${lib}.sh"
    done
    if redgres_backup_host_supported; then
      # The console reads its settings when it starts.
      ! redgres_ensure_backup_env || systemctl try-restart redgres.service >/dev/null 2>&1 || true
      redgres_sync_backup_units /opt/redgres/current/redgres || failed=1
    fi
    redgres_sync_helper_units /opt/redgres/current/redgres || failed=1
    exit "${failed}"
  )
}

# --- the short screens of upgrade.sh and --app-only, like that of the installation ---

# Colours and marks for standard output, and none of them in a file.
redgres_look() {
  local probe='✓' cols=80
  LOOK_BOLD='' LOOK_DIM='' LOOK_GOOD='' LOOK_BAD='' LOOK_WARN='' LOOK_ACCENT='' LOOK_OFF='' LOOK_LIVE=0
  LOOK_OK='+' LOOK_NO='x' LOOK_SPIN=('-' "\\" '|' '/')
  LOOK_WIDTH=65 LOOK_TEXT=75 LOOK_BOX=(+ + + + - '|')
  [[ -t 1 && "${TERM:-dumb}" != dumb ]] || return 0
  # The size comes from bash itself, which asks after each program that ran.
  shopt -s checkwinsize
  (:)
  [[ ! "${COLUMNS:-}" =~ ^[1-9][0-9]{1,3}$ ]] || cols="${COLUMNS}"
  ((cols >= 69)) || LOOK_WIDTH=$((cols - 4))
  ((cols >= 80)) || LOOK_TEXT=$((cols - 5))
  LOOK_LIVE=1 LOOK_BOLD=$'\033[1m' LOOK_DIM=$'\033[2m' LOOK_OFF=$'\033[0m'
  [[ -n "${NO_COLOR:-}" ]] || LOOK_GOOD=$'\033[32m' LOOK_BAD=$'\033[31m' LOOK_WARN=$'\033[33m' LOOK_ACCENT=$'\033[36m'
  # A letter of several bytes counts as one only where bash knows the encoding.
  # The console of a server itself has few signs.
  [[ "${#probe}" -ne 1 || "${TERM}" == linux ]] || LOOK_BOX=(╭ ╮ ╰ ╯ ─ │) LOOK_OK='✓' LOOK_NO='✗' LOOK_SPIN=(⠋ ⠙ ⠹ ⠸ ⠼ ⠴ ⠦ ⠧ ⠇ ⠏)
}

# ARGS: MARK COLOUR TEXT NOTE. The note ends where it does on the other screens.
redgres_look_line() {
  local gap=$((LOOK_WIDTH - ${#1} - ${#3} - ${#4} - (${#1} > 0)))
  ((gap > 1)) || gap=2
  printf '  %s%s%s%s%s%s%*s%s%s%s' "$2" "$1" "${LOOK_OFF}${1:+ }" "${LOOK_BOLD}" "$3" "${LOOK_OFF}" "${gap}" '' "${LOOK_DIM}" "$4" "${LOOK_OFF}"
}

# What a screen begins or ends with: a box with an empty line above and below. In a file, and
# where it does not fit, only the line. ARGS: MARK COLOUR TEXT NOTE
redgres_look_headline() {
  local gap=$((LOOK_WIDTH - 8 - ${#1} - ${#3} - ${#4} - (${#1} > 0))) edge side
  if ((LOOK_LIVE == 0 || gap < 2)); then
    printf '\n%s\n\n' "$(redgres_look_line "$@")"
    return 0
  fi
  printf -v edge '%*s' "$((LOOK_WIDTH - 2))" ''
  edge="${edge// /${LOOK_BOX[4]}}" side="${LOOK_DIM}${LOOK_BOX[5]}${LOOK_OFF}"
  printf '\n  %s%s%s%s%s\n' "${LOOK_DIM}" "${LOOK_BOX[0]}" "${edge}" "${LOOK_BOX[1]}" "${LOOK_OFF}"
  printf '  %s   %s%s%s%s%s%s%*s%s%s%s   %s\n' "${side}" "$2" "$1" "${LOOK_OFF}${1:+ }" "${LOOK_BOLD}" "$3" "${LOOK_OFF}" \
    "${gap}" '' "${LOOK_DIM}" "$4" "${LOOK_OFF}" "${side}"
  printf '  %s%s%s%s%s\n\n' "${LOOK_DIM}" "${LOOK_BOX[2]}" "${edge}" "${LOOK_BOX[3]}" "${LOOK_OFF}"
}

# ARGS: LABEL TEXT. What does not fit beside its label stands below it.
redgres_look_row() {
  if ((18 + ${#2} > LOOK_TEXT + 2)); then
    printf '  %s%s%s\n' "${LOOK_DIM}" "$1" "${LOOK_OFF}"
    redgres_look_text "$2"
    return 0
  fi
  printf '  %s%-18s%s%s\n' "${LOOK_DIM}" "$1" "${LOOK_OFF}" "$2"
}

# ARGS: TEXT [MARK [COLOUR]]. Broken only between words. The mark stands before the first line.
redgres_look_text() {
  local word line='' lead="  ${2:+${3:-${LOOK_WARN}}$2${LOOK_OFF} }" indent="  ${2:+  }"
  local -a words=()
  read -r -a words <<<"$1" || true
  for word in "${words[@]+"${words[@]}"}"; do
    if [[ -n "${line}" ]] && ((${#line} + ${#word} + ${#indent} > LOOK_TEXT + 2)); then
      printf '%s%s\n' "${lead}" "${line}"
      line="${word}" lead="${indent}"
    else
      line+="${line:+ }${word}"
    fi
  done
  printf '%s%s\n' "${lead}" "${line}"
}

# ARGS: COMMAND. Alone on its line, to copy it.
redgres_look_command() {
  printf '  %s%s%s\n' "${LOOK_BOLD}" "$1" "${LOOK_OFF}"
}

# Whether the installed release can make the link that creates the account.
redgres_app_makes_setup_link() {
  [[ -f "${1:-/opt/redgres/current/redgres}" ]] && grep -aq 'link-fifo' "${1:-/opt/redgres/current/redgres}"
}

redgres_account_command() {
  if redgres_app_makes_setup_link; then
    printf 'sudo /opt/redgres/current/redgres setup-link'
  else
    printf 'sudo /opt/redgres/current/redgres create-owner --username admin --sqlite-path /var/lib/redgres/redgres.db'
  fi
}

redgres_missing_connections() {
  local key missing=''
  for key in REDGRES_POSTGRES_HOST REDGRES_POSTGRES_DATABASE REDGRES_POSTGRES_USER REDGRES_POSTGRES_PASSWORD_FILE REDGRES_REDIS_ADMIN_URL_FILE; do
    [[ -n "$(redgres_env_value "${key}" "${1:-/etc/redgres/redgres.env}")" ]] || missing+=" ${key}"
  done
  printf '%s' "${missing# }"
}

# Succeeds for a release from before PostgreSQL 19 and Redis 8.12. ARG: VERSION
redgres_knows_no_19() {
  [[ "$1" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ && "$(printf '%s\n' "$1" 1.4.0 | sort -V | tail -n 1)" == 1.4.0 ]]
}

# Says why a release cannot work with these versions, or nothing. It would only find out at
# the end, when they are installed. ARGS: VERSION POSTGRES REDIS
redgres_does_not_know() {
  local what=''
  redgres_knows_no_19 "$1" || return 0
  [[ "$2" != 19 ]] || what='PostgreSQL 19'
  [[ "$3" != 8.12 ]] || what+="${what:+ and }Redis 8.12"
  [[ -z "${what}" ]] || printf 'Redgres %s does not know %s. It takes PostgreSQL 18 or 17, and Redis 8.2.' "$1" "${what}"
}

# What an application alone needs beside it. ARG: VERSION
redgres_needed_servers() {
  if redgres_knows_no_19 "$1"; then
    printf 'a PostgreSQL 17 or 18 and a Redis 8.2 or 8.8'
  else
    printf 'a PostgreSQL 17, 18 or 19 and a Redis 8.2, 8.8 or 8.12'
  fi
}

# ARGS: VERSION [ENV_FILE]. In place of the summary: nothing here is finished yet.
redgres_print_missing_connections() {
  local env_file="${2:-/etc/redgres/redgres.env}" server allow_from limit closes
  printf '\n  \033[0;33m\033[1mRedgres %s is installed, but it does NOT run yet.\033[0m\n' "$1"
  printf '  It needs %s, and this installer brings neither.\n' "$(redgres_needed_servers "$1")"
  printf '  Not set in %s: %s\n\n' "${env_file}" "$(redgres_missing_connections "${env_file}")"
  cat <<EOF
  You have no PostgreSQL and Redis for it? Install everything. That takes over what is here:

    curl -fsSL https://raw.githubusercontent.com/SSujitX/redgres/master/install.sh | sudo bash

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

  4. The start, then your account. The second command answers "status":"ok" when Redgres runs:

    sudo systemctl enable --now redgres
    curl -fsS http://127.0.0.1:8790/api/v1/healthz
    $(redgres_account_command)

  It does not answer? The reason: sudo journalctl --namespace=+redgres -u redgres -n 20
EOF
  # What the installers write when they do not know the address: port 8989 is for nobody.
  allow_from="$(redgres_env_value REDGRES_BOOTSTRAP_ALLOW_FROM "${env_file}")"
  limit="$(redgres_bootstrap_limit "$(redgres_env_value REDGRES_BOOTSTRAP_TTL "${env_file}")" "${allow_from}")"
  if [[ "${allow_from}" == 127.0.0.1 ]]; then
    server="$(redgres_public_ipv4 || true)"
    printf '  Then, on your own computer: ssh -L 8790:127.0.0.1:8790 root@%s\n' "${server:-SERVER}"
    printf '  While that is open: http://127.0.0.1:8790\n\n'
  elif [[ -n "${limit}" ]]; then
    closes="$(redgres_bootstrap_closes "${limit}" '')"
    printf '  Then open %s within %s after the start.\n\n' "$(redgres_env_value REDGRES_BASE_URL "${env_file}")" "${closes% after the service started}"
  else
    printf '  Then open %s\n' "$(redgres_env_value REDGRES_BASE_URL "${env_file}")"
    printf '  This address stays open until you sign in at your domain through a Cloudflare tunnel.\n\n'
  fi
}

# ARGS: VERSION. The end of --app-only: what runs, the way in, and what is left to do.
redgres_print_install_summary() {
  local version="$1" opt=/opt/redgres env_file=/etc/redgres/redgres.env
  local sqlite base console server allow_from way=ssh origin=http://127.0.0.1:8790 account=0
  sqlite="$(redgres_summary_env_value REDGRES_SQLITE_PATH "${env_file}")"
  base="$(redgres_summary_env_value REDGRES_BASE_URL "${env_file}")"
  allow_from="$(redgres_summary_env_value REDGRES_BOOTSTRAP_ALLOW_FROM "${env_file}")"
  console="$(redgres_load_console_url || true)"
  [[ -n "${console}" || "${base}" != https://* ]] || console="${base}"
  server="$(redgres_public_ipv4 || true)"
  redgres_owner_configured || account=$?
  # Once closed, port 8989 never opens again. For 127.0.0.1 it never was open to anybody.
  if [[ -n "${console}" ]]; then
    way=console origin="${console}"
  elif [[ "${allow_from}" != 127.0.0.1 && "${base}" == http://* ]] && redgres_bootstrap_port_open &&
    [[ ! -e "$(dirname "${sqlite:-/var/lib/redgres/redgres.db}")/bootstrap.closed" ]]; then
    way=public origin="${base}"
  fi

  redgres_look
  redgres_look_headline "${LOOK_OK}" "${LOOK_GOOD}" "Redgres ${version} runs" ''
  if [[ "${way}" == ssh ]]; then
    redgres_look_text 'The console opens through SSH only. Run this on your own computer and leave it open:'
    redgres_look_command "ssh -L 8790:127.0.0.1:8790 root@${server:-SERVER}"
    printf '\n'
  fi
  if [[ "${account}" -eq 1 ]]; then
    redgres_look_text 'There is no account yet. This command shows the link that creates it:'
    redgres_look_command "$(redgres_account_command)"
  else
    redgres_look_text 'Sign in:'
    redgres_look_command "${origin}"
    [[ "${account}" -eq 0 ]] || redgres_look_text "If there is no account yet: $(redgres_account_command)"
  fi
  printf '\n'
  if [[ "${way}" == public ]]; then
    local app_checks=0 limit open='stays open until you sign in at your domain through a Cloudflare tunnel'
    limit="$(redgres_bootstrap_limit "$(redgres_summary_env_value REDGRES_BOOTSTRAP_TTL "${env_file}")" "${allow_from}" "${opt}/current/redgres")"
    [[ -z "${limit}" ]] || open="closes for good $(redgres_bootstrap_closes "${limit}" "$(redgres_service_started_at)")"
    ! redgres_app_checks_bootstrap_source "${opt}/current/redgres" || app_checks=1
    redgres_look_text "This address ${open}. Who can reach it: $(redgres_bootstrap_exposure "${allow_from}" "$(redgres_ufw_state)" "${app_checks}")."
    printf '\n'
    redgres_look_row 'Through SSH' "ssh -L 8790:127.0.0.1:8790 root@${server:-SERVER}"
  fi
  redgres_look_row Settings "${env_file}"
  [[ ! -f "${REDGRES_SYSTEMD_UNIT_DIR:-/etc/systemd/system}/redgres-terminal.socket" ]] ||
    redgres_look_row Terminal "$(redgres_summary_terminal "${opt}" "$((account != 1))")"
  if ! redgres_tls_helper_installed; then
    printf '\n'
    redgres_look_text 'Without the tools for a domain: Domain & Network can make the entries at Cloudflare, but they will not reach this server, and it cannot issue or renew certificates. The full installation brings the tools: install.sh without --app-only.'
  fi
  printf '\n'
}
# REDGRES_INSTALL_SUMMARY_END

# Next to the records of the installer: nobody but root can put a file there.
LOG=/var/lib/redgres-install/upgrade.log
LOG_FD='' SPINNER='' STOPPED=0
# 1 when there was no tar at the start.
NO_TAR=0

usage() {
  cat <<'EOF'
Usage: curl -fsSL https://raw.githubusercontent.com/SSujitX/redgres/master/upgrade.sh | sudo bash

Replaces Redgres on this server with the newest release. PostgreSQL, Redis, their data and
the settings stay. When the new version does not start, the old one comes back.

  --repair           install the version that is already here once more
  --expect VERSION   stop unless this version is the newest
  --verbose          show all output instead of a few lines
EOF
}

# ARGS: TEXT. A mark that turns until redgres_spin_end, only on a terminal.
redgres_spin() {
  [[ "${LOOK_LIVE}" -eq 1 && "${VERBOSE}" -eq 0 ]] || return 0
  printf '\033[?25l'
  (
    trap '' INT HUP
    i=0 start="${SECONDS}"
    while kill -0 "$$" 2>/dev/null; do
      printf '\r%s\033[K' "$(redgres_look_line "${LOOK_SPIN[i]}" "${LOOK_ACCENT}" "$1" "$(redgres_took "${start}")")"
      i=$(((i + 1) % ${#LOOK_SPIN[@]}))
      sleep 0.12
    done
  ) 2>/dev/null &
  SPINNER=$!
}

# With -9: a TERM that comes right after the start can be lost in bash, and this would wait for ever.
redgres_spin_end() {
  [[ -n "${SPINNER}" ]] || return 0
  { kill -9 "${SPINNER}" && wait "${SPINNER}"; } 2>/dev/null || true
  SPINNER=''
  printf '\r\033[K\033[?25h'
}

# ARGS: SECONDS at the start
redgres_took() {
  local s=$((SECONDS - $1))
  if ((s < 60)); then printf '%ds' "${s}"; else printf '%dm %02ds' "$((s / 60))" "$((s % 60))"; fi
}

# New for each run, and for root alone. The one before is kept as .1. Not in /var/log: on some
# systems another account can put files there, and this one is read back to the screen. Fails
# when there can be none.
redgres_open_log() {
  local mask rc=0 dir="${LOG%/*}"
  mkdir -p -m 0700 "${dir}" 2>/dev/null && [[ ! -L "${dir}" && -O "${dir}" ]] && chmod 700 "${dir}" || return 1
  [[ ! -e "${LOG}" && ! -L "${LOG}" ]] || mv -fT -- "${LOG}" "${LOG}.1" 2>/dev/null || return 1
  mask="$(umask)"
  umask 077
  { exec {LOG_FD}>"${LOG}"; } 2>/dev/null || rc=1
  umask "${mask}"
  return "${rc}"
}

# ARGS: TEXT, which can say that nothing was changed. A tar that this script brought is a change.
redgres_unchanged() {
  local text="$1"
  [[ "${NO_TAR}" -eq 0 ]] || ! command -v tar >/dev/null || text="${text//othing was changed/othing but tar was installed}"
  printf '%s' "${text}"
}

# Ctrl+C, or a connection that is lost, while there is nothing to put back.
redgres_stop_if_asked() {
  ((STOPPED != 0)) || return 0
  redgres_spin_end
  [[ "${TITLED:-0}" -eq 1 ]] || printf '\n'
  redgres_look_text "$(redgres_unchanged 'Stopped. Nothing was changed.')"
  printf '\n'
  exit "${STOPPED}"
}

redgres_installed_now() {
  tr -d '[:space:]' <"${OPT_ROOT}/current/VERSION" 2>/dev/null || true
}

redgres_leave_upgrade() {
  local rc=$?
  trap '' HUP INT TERM
  redgres_spin_end
  [[ -z "${WORKDIR:-}" ]] || { cd / && redgres_remove_release_workdir "${WORKDIR}"; } || true
  exit "${rc}"
}

# Prints the tag of the newest release, such as v1.5.1. GitHub names it in the address that its
# page leads to. Its API says it too, but answers one address only 60 times an hour.
redgres_newest_tag() {
  local tag
  # --no-location: the owner's .curlrc may follow, and then nothing says where to.
  tag="$(curl -fsS --no-location --proto '=https' --retry 2 --retry-connrefused --retry-max-time 30 --connect-timeout 20 --max-time 60 \
    -o /dev/null -w '%{redirect_url}' "https://github.com/${REPO}/releases/latest")" || return 1
  tag="${tag#"https://github.com/${REPO}/releases/tag/"}"
  [[ "${tag}" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]] || return 1
  printf '%s' "${tag}"
}

# What of the output the owner has to know: the notices, and what was not set up. Each line is
# a text of its own, or a command with two spaces in front.
redgres_upgrade_notes() {
  awk '
    function said() { if (text != "") print text; text = "" }
    /^NOTICE: / { said(); on = 1; sub(/^NOTICE: /, "") }
    on && /^$/ { said(); on = 0 }
    on && /^  / { said(); print; next }
    on { text = text (text == "" ? "" : " ") $0; next }
    /: NOT (set up|removed)|not fully applied|^settings: |^ports: root could not take |^the last update or rollback was cut off/ { print }
    END { said() }' "$1"
}

# With curl | bash nothing may run before the last line has arrived: bash reads a group in
# braces to its end first.
{
REPAIR=0
EXPECT=""
VERBOSE=0
while [[ $# -gt 0 ]]; do
  case "$1" in
    --help | -h)
      usage
      exit 0
      ;;
    --repair) REPAIR=1 ;;
    --verbose) VERBOSE=1 ;;
    # The console names the version that its owner agreed to.
    --expect)
      [[ "${2:-}" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || die "--expect needs a version such as 1.2.3"
      EXPECT="$2"
      shift
      ;;
    *) die "unknown upgrade arg: $1 (only --repair, --verbose and --expect VERSION are accepted)" ;;
  esac
  shift
done
[[ "${EUID}" -eq 0 ]] || die "Run with sudo"
[[ -d "${OPT_ROOT}/releases" || -L "${OPT_ROOT}/current" ]] || die "Redgres not found at ${OPT_ROOT}. Run install.sh first."
command -v curl >/dev/null || die "curl is required"
command -v sha256sum >/dev/null || die "sha256sum is required"

redgres_look
# From here on what went wrong stands on the same screen as the rest.
die() {
  local text
  text="$(redgres_unchanged "${1^}")"
  [[ "${text}" == *[.!?] ]] || text+='.'
  redgres_spin_end
  {
    # Right after the title there is an empty line already.
    [[ "${TITLED:-0}" -eq 1 ]] || printf '\n'
    redgres_look_text "${text}" "${LOOK_NO}" "${LOOK_BAD}"
    printf '\n'
  } >&2
  exit 1
}
trap redgres_leave_upgrade EXIT
# The update puts the old version back itself when it is stopped, so this waits for its end.
trap 'STOPPED=130' INT
trap 'STOPPED=143' TERM
trap 'STOPPED=129' HUP
INSTALLED="$(redgres_installed_now)"
HEALTHZ="$(redgres_local_healthz)"
SYSTEM="$(. /etc/os-release 2>/dev/null && printf '%s %s' "${NAME%% *}" "${VERSION_ID:-}" || true)"
TITLE='Redgres upgrade'
[[ "${LOOK_LIVE}" -eq 0 ]] || TITLE='REDGRES  Upgrade'
redgres_look_headline '' '' "${TITLE}" "${SYSTEM}"
TITLED=1

redgres_spin 'Asking GitHub'
TAG="$(redgres_newest_tag)" || { redgres_stop_if_asked; die "GitHub did not name the newest release. Look at https://github.com/${REPO}/releases and at the network of this server, then run the same command again. Nothing was changed"; }
redgres_spin_end
VERSION="${TAG#v}"
[[ -z "${EXPECT}" || "${EXPECT}" == "${VERSION}" ]] || die "the newest release is ${VERSION}, not ${EXPECT}. Nothing was changed"
TITLED=0
redgres_look_row 'Installed' "$(redgres_plain "${INSTALLED:-unknown}")"
redgres_look_row 'Newest' "${VERSION}"
# The last update or rollback was cut off, by a power failure for example. The
# installer puts it right first, so go on with it.
if [[ -f "${OPT_ROOT}/.unfinished" ]]; then
  redgres_look_text 'The last update or rollback was cut off, so this continues from there.'
  if ! redgres_wait_for_healthz "${HEALTHZ}" 15; then
    INSTALLED=''
  elif [[ "${INSTALLED}" == "${VERSION}" ]]; then
    REPAIR=1
  fi
fi
# An installer from an older clone takes the newest program too, but knows nothing of the
# helpers that the console has had since 1.3.0.
if [[ "${INSTALLED}" == "${VERSION}" && "${REPAIR}" -eq 0 && ! -e "${UNIT_PATH%/*}/redgres-logs.socket" ]]; then
  redgres_look_text "Version ${VERSION} is installed, but not all that belongs to it. This adds the rest."
  REPAIR=1
fi
if [[ "${INSTALLED}" == "${VERSION}" && "${REPAIR}" -eq 0 ]]; then
  if redgres_wait_for_healthz "${HEALTHZ}" 5 && redgres_wait_for_healthz "${HEALTHZ}?service=postgres" 2 &&
    redgres_wait_for_healthz "${HEALTHZ}?service=redis" 2; then
    redgres_look_headline "${LOOK_OK}" "${LOOK_GOOD}" 'Already up to date' ''
    redgres_look_text 'Nothing was changed. To install this version once more, add --repair.'
    printf '\n'
    exit 0
  fi
  redgres_look_text "Version ${VERSION} is installed, but it does not answer, or it does not get into PostgreSQL or Redis. This installs it once more."
  REPAIR=1
fi
if [[ "${INSTALLED}" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ && "${INSTALLED}" != "${VERSION}" ]] &&
  [[ "$(printf '%s\n' "${INSTALLED}" "${VERSION}" | sort -V | tail -n1)" == "${INSTALLED}" ]]; then
  printf '\n'
  redgres_look_text 'The installed version is newer than the newest release. Nothing was changed.'
  printf '\n'
  exit 0
fi
ASSET="redgres_${VERSION}_linux_amd64.tar.gz"
TARBALL_URL="https://github.com/${REPO}/releases/download/${TAG}/${ASSET}"
SUMS_URL="https://github.com/${REPO}/releases/download/${TAG}/SHA256SUMS"

# The installation needed it, too, but somebody may have removed it since.
if ! command -v tar >/dev/null; then
  NO_TAR=1
  redgres_spin 'Installing tar'
  redgres_add_packages tar || { redgres_stop_if_asked; die "this needs tar, and it could not be installed: ${WHY}"; }
  redgres_spin_end
  redgres_look_text 'This server had no tar, so it was installed first.'
  redgres_stop_if_asked
fi

WORKDIR="$(redgres_new_release_workdir)"
cd "${WORKDIR}"
redgres_spin 'Downloading'
curl -fsSL --retry 3 --retry-connrefused --connect-timeout 20 --speed-limit 1 --speed-time 60 -o "${ASSET}" "${TARBALL_URL}" &&
  curl -fsSL --retry 3 --retry-connrefused --connect-timeout 20 -o SHA256SUMS "${SUMS_URL}" || { redgres_stop_if_asked; die "the release could not be downloaded. Nothing was changed"; }
redgres_spin_end
redgres_stop_if_asked
expected="$(awk -v f="${ASSET}" '$2==f {print $1}' SHA256SUMS)"
actual="$(sha256sum "${ASSET}" | awk '{print $1}')"
[[ -n "${expected}" && "${expected}" == "${actual}" ]] || die "the download is not what SHA256SUMS says. Nothing of it was used, and nothing was changed"
size="$(stat -c %s "${ASSET}")"
redgres_look_row 'Download' "$((size / 1000000)).$((size % 1000000 / 100000)) MB, checked"

mkdir -p extract
tar --no-same-owner -xzf "${ASSET}" -C extract
BIN="$(find extract -type f -name redgres | head -n1)"
VERF="$(find extract -type f -name VERSION | head -n1)"
[[ -n "${BIN}" && -x "${BIN}" ]] || die "the archive holds no program. Nothing was changed"
VERSION="$(tr -d '\r\n' <"${VERF}")"
[[ -z "${EXPECT}" || "${EXPECT}" == "${VERSION}" ]] || die "the archive holds version ${VERSION}, not ${EXPECT}. Nothing was changed"
redgres_stop_if_asked

# On a terminal a few lines, and the rest in the log. Everywhere else, such as in the console,
# all of it: that is the log there.
FORMER="${INSTALLED}"
start="${SECONDS}"
rc=0
if [[ "${LOOK_LIVE}" -eq 1 && "${VERBOSE}" -eq 0 ]] && redgres_open_log; then
  redgres_spin "Installing ${VERSION}"
  redgres_apply_release_transaction "${WORKDIR}" "${ASSET}" "${REPAIR}" >&"${LOG_FD}" 2>&1 </dev/null || rc=$?
  redgres_spin_end
else
  LOG=''
  redgres_apply_release_transaction "${WORKDIR}" "${ASSET}" "${REPAIR}" </dev/null || rc=$?
fi
took="$(redgres_took "${start}")"
# What was written, whatever has that name by now.
written="/proc/$$/fd/${LOG_FD}"

if [[ "${rc}" -ne 0 ]]; then
  now="$(redgres_installed_now)"
  answers=1
  redgres_spin 'Asking Redgres whether it runs'
  redgres_wait_for_healthz "${HEALTHZ}" 10 || answers=0
  redgres_spin_end
  # The new version runs already when what comes after it fails, such as the daily backup.
  if [[ "${now}" == "${VERSION}" && "${FORMER}" != "${VERSION}" && "${answers}" -eq 1 ]]; then
    redgres_look_headline '!' "${LOOK_WARN}" "${VERSION} runs, but not everything is set up" "${took}"
    ending='Run the same command again: it adds the rest.'
  elif [[ "${now}" == "${VERSION}" && "${FORMER}" != "${VERSION}" ]]; then
    redgres_look_headline "${LOOK_NO}" "${LOOK_BAD}" "${VERSION} is installed, but it does not answer" "${took}"
  else
    redgres_look_headline "${LOOK_NO}" "${LOOK_BAD}" "${VERSION} was not installed" "${took}"
    ending="Redgres $(redgres_plain "${now:-}") runs, as before. Correct the problem above, then run the same command again."
  fi
  if [[ -n "${LOG}" ]]; then
    { grep -av '^[[:space:]]*$' "${written}" || true; } | tail -n 12 | while IFS= read -r line; do
      printf '    %s%s%s\n' "${LOOK_DIM}" "$(redgres_plain "${line}")" "${LOOK_OFF}"
    done
    printf '\n'
  fi
  if [[ "${answers}" -eq 1 ]]; then
    redgres_look_text "${ending}"
  else
    redgres_look_text 'Redgres does not answer now. Correct the problem above, then run the same command again. PostgreSQL and Redis were not touched.'
  fi
  [[ -z "${LOG}" ]] || { printf '\n' && redgres_look_row 'Full log' "${LOG}"; }
  printf '\n'
  ((STOPPED == 0)) || rc="${STOPPED}"
  exit "${rc}"
fi

redgres_look_headline "${LOOK_OK}" "${LOOK_GOOD}" "Redgres ${VERSION} runs" "${took}"
redgres_look_text 'The upgrade changed no data in PostgreSQL or Redis.'
if [[ -n "${LOG}" ]] && notes="$(redgres_upgrade_notes "${written}")" && [[ -n "${notes}" ]]; then
  while IFS= read -r line; do
    line="$(redgres_plain "${line}")"
    if [[ "${line}" == '  '* ]]; then
      redgres_look_command "  ${line#  }"
    else
      printf '\n'
      [[ "${line}" == *[.!?:] ]] || line+='.'
      redgres_look_text "${line^}" '!'
    fi
  done <<<"${notes}"
fi
printf '\n'
redgres_look_row 'What is new' 'https://redgres.com/changelog/'
[[ -z "${LOG}" ]] || redgres_look_row 'Full log' "${LOG}"
if [[ "${FORMER}" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ && "${FORMER}" != "${VERSION}" ]]; then
  redgres_look_row "Back to ${FORMER}" ''
  redgres_look_command "sudo ${OPT_ROOT}/releases/${VERSION}/installer/install.sh rollback --non-interactive --to ${FORMER}"
fi
printf '\n'
exit 0
}
