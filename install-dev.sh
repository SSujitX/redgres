#!/usr/bin/env bash
# Installs Redgres from code that no release has yet, for a test server (ADR-022).
#
#   curl -fsSL https://raw.githubusercontent.com/SSujitX/redgres/master/install-dev.sh | sudo bash
#   curl -fsSL .../install-dev.sh | sudo bash -s -- --help
#
# It takes the newest commit of master, builds the same archive as a release on this server,
# and goes on exactly like install.sh. An installed Redgres moves to that commit. Go and
# Bun come along for the build and leave no trace. Releases come with install.sh.
#
# The blocks between BEGIN and END are copies: ./scripts/sync-install-summary-embed.sh
# shellcheck disable=SC2034 # the blocks have more in them than this script uses
set -euo pipefail

SCRIPT='install-dev.sh'
SCRIPT_FILE="${BASH_SOURCE[0]:-}"
WANTED_OPTION=--commit

# What builds Redgres: the version of go.mod, which a test compares, and the SHA-256 sum that
# https://go.dev/dl/ names.
GO_VERSION=1.27.5
GO_SHA256=174b28eaedab04ef98bf14ee72d24122d14f66fcde618c76028b61d9f88fff91
# A commit names its Bun itself, in scripts/bun.sha256. One from before Bun has no such file, and
# needs the last Node that Redgres used (https://nodejs.org/dist/v24.19.0/SHASUMS256.txt).
NODE_VERSION=24.19.0
NODE_SHA256=f625d97cd707df4ff96254916fbc5ff014f09c09effe5a1e0ca8f6d41a8789d4
# In MB, for the time of the build. Measured: 1400 of memory with two processors and 1800 with
# four, nearly all of it for Go, and 1900 of disk.
BUILD_MEMORY=2000
BUILD_DISK=3000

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

# REDGRES_UI_BEGIN
#!/usr/bin/env bash
# Questions in the terminal: a list to choose from, a line to type (ADR-022).
# install.sh at the root of the repository carries a copy, because it runs alone:
# after a change run ./scripts/sync-install-summary-embed.sh
#
#   ui_open                              finds the terminal; fails when there is none
#   ui_banner NOTE                       the name in large letters, where an installation begins
#   ui_title TEXT NOTE                   the first line of a screen
#   ui_box_edge top|bottom               a box of ui_box_row between two of these
#   ui_box_row TEXT COLOUR NOTE [MARK COLOUR]
#   ui_headline TEXT NOTE [MARK COLOUR]  a box of one row; fails when it does not fit
#   ui_select VAR LABEL DEFAULT ROW...   ROW is VALUE|TEXT|NOTE; arrows or a number, and Enter.
#                                        UI_HINT is a line below the rows. With UI_BACK=1, Escape and
#                                        the left arrow leave it: nothing stays, and it returns 2
#   ui_ask VAR LABEL DEFAULT [CHECK]     a line to type; CHECK VALUE says whether it will do. With
#                                        UI_BACK=1, Escape takes away what was typed, then leaves it
#   ui_answer LABEL TEXT                 the line that stays when a question is answered
#   ui_line TEXT                         a line of plain text
#   ui_forget                            before the first question after some work
#   ui_close                             gives the terminal back; safe to call at any time.
#                                        Whoever calls ui_open calls it in a trap, too
#
# Between the two, what is typed does not show and disturbs nothing.
#
# Everything goes to the terminal itself, so it also works in `curl … | sudo bash`,
# where standard input is the script.
# shellcheck disable=SC2034 # the marks and colours are for whoever loads this
set -euo pipefail

UI_OPEN=0
UI_COLS=80
UI_ROWS=24
UI_LABEL_WIDTH=18
# How wide a screen is where there is room for it, and how wide it is here.
UI_WIDE=65
UI_WIDTH=65
UI_SETTINGS=''
UI_HINT=''
UI_BACK=0

# The size comes from bash itself, which asks again after each program that ran.
ui_size() {
  local cols=''
  shopt -s checkwinsize
  (:)
  cols="${COLUMNS:-}"
  [[ "${cols}" =~ ^[1-9][0-9]{0,3}$ ]] || cols="$(tput cols 2>/dev/null </dev/tty || true)"
  [[ "${cols}" =~ ^[1-9][0-9]{0,3}$ ]] || cols=80
  ((cols >= 40)) || cols=40
  UI_COLS="${cols}"
  UI_ROWS="${LINES:-}"
  [[ "${UI_ROWS}" =~ ^[1-9][0-9]{0,3}$ ]] || UI_ROWS=24
}

ui_width() {
  UI_WIDTH=$((UI_COLS < UI_WIDE + 4 ? UI_COLS - 4 : UI_WIDE))
}

ui_open() {
  [[ "${UI_OPEN}" -eq 0 ]] || return 0
  [[ "${TERM:-dumb}" != dumb ]] || return 1
  { exec {UI_IN}</dev/tty; } 2>/dev/null || return 1
  { exec {UI_OUT}>/dev/tty; } 2>/dev/null || return 1
  UI_OPEN=1
  UI_BOLD=$'\033[1m' UI_DIM=$'\033[2m' UI_OFF=$'\033[0m'
  UI_ACCENT=$'\033[36m' UI_GOOD=$'\033[32m' UI_BAD=$'\033[31m' UI_WARN=$'\033[33m'
  UI_LINK=$'\033[1;4;36m'
  if [[ -n "${NO_COLOR:-}" ]]; then
    UI_ACCENT='' UI_GOOD='' UI_BAD='' UI_WARN='' UI_LINK=$'\033[1;4m'
  fi
  # A letter of several bytes counts as one only where bash knows the encoding.
  # The console of a server itself has few signs.
  local probe='›'
  if [[ "${#probe}" -eq 1 && "${TERM}" != linux ]]; then
    UI_BOX=(╭ ╮ ╰ ╯ ─ │) UI_RULE='━'
    UI_POINT='›' UI_OK='✓' UI_NO='✗' UI_FULL='█' UI_EMPTY='░' UI_DOTS='…'
    UI_SPIN=(⠋ ⠙ ⠹ ⠸ ⠼ ⠴ ⠦ ⠧ ⠇ ⠏)
  else
    UI_BOX=(+ + + + - '|') UI_RULE='='
    UI_POINT='>' UI_OK='+' UI_NO='x' UI_FULL='#' UI_EMPTY='-' UI_DOTS='...'
    UI_SPIN=('-' "\\" '|' '/')
  fi
  UI_SETTINGS="$(ui_stty -g || true)"
  # Without the lines of the terminal itself: it would take a backspace that comes while no
  # read is waiting.
  ui_stty -echo -icanon || true
  ui_forget
  ui_size
}

# What was typed while nothing was asked is no answer to the next question.
# ARGS: [DESCRIPTOR], for a question without ui_open. That one fails when the input has ended,
# which shows as an empty byte, once: who takes it and reads on waits for ever.
ui_forget() {
  local from="${1:-${UI_IN:-}}" key
  [[ -n "${from}" && -t "${from}" ]] || return 0
  while IFS= read -rsn1 -d '' -t 0.01 key <&"${from}"; do
    [[ -n "${key}" || $# -eq 0 ]] || return 1
  done
}

# Behind `curl … | sudo` this script is a background job of its terminal, and a job
# that changes the settings is stopped, unless it ignores the signal for that.
ui_stty() {
  (trap '' TTOU && exec stty "$@" <&"${UI_IN}" 2>/dev/null)
}

ui_close() {
  [[ "${UI_OPEN}" -eq 1 ]] || return 0
  [[ -z "${UI_SETTINGS}" ]] || ui_stty "${UI_SETTINGS}" || true
  { printf '\033[?25h%s' "${UI_OFF}" >&"${UI_OUT}"; } 2>/dev/null || true
}

ui_put() {
  printf '%b' "$*" >&"${UI_OUT}"
}

# ARGS: TEXT WIDTH. Sets UI_CUT, so that no line ever wraps: a wrapped line would
# make the next redraw start one line too low.
ui_cut() {
  UI_CUT="$1"
  (($2 > 0)) || { UI_CUT='' && return 0; }
  if ((${#UI_CUT} > $2)); then
    UI_CUT="${UI_CUT:0:$(($2 > ${#UI_DOTS} ? $2 - ${#UI_DOTS} : $2))}"
    (($2 <= ${#UI_DOTS})) || UI_CUT+="${UI_DOTS}"
  fi
}

ui_line() {
  ui_cut "$1" "$((UI_COLS - 3))"
  printf '  %s\033[K\n' "${UI_CUT}" >&"${UI_OUT}"
}

ui_title() {
  local gap
  ui_width
  ui_cut "$2" "$((UI_WIDTH - ${#1} - 2))"
  gap=$((UI_WIDTH - ${#1} - ${#UI_CUT}))
  printf '\n  %s%s%s%*s%s%s%s\033[K\n\n' "${UI_BOLD}" "$1" "${UI_OFF}" "${gap}" '' "${UI_DIM}" "${UI_CUT}" "${UI_OFF}" >&"${UI_OUT}"
}

# As wide as ui_width says. ARGS: top|bottom
ui_box_edge() {
  local line left="${UI_BOX[0]}" right="${UI_BOX[1]}"
  [[ "$1" == top ]] || left="${UI_BOX[2]}" right="${UI_BOX[3]}"
  printf -v line '%*s' "$((UI_WIDTH - 2))" ''
  printf '  %s%s%s%s%s\033[K\n' "${UI_DIM}" "${left}" "${line// /${UI_BOX[4]}}" "${right}" "${UI_OFF}" >&"${UI_OUT}"
}

# The text and the note have to fit into the width without 8. ARGS: TEXT COLOUR NOTE [MARK COLOUR]
ui_box_row() {
  local side="${UI_DIM}${UI_BOX[5]}${UI_OFF}" mark="${4:-}"
  local gap=$((UI_WIDTH - 8 - ${#1} - ${#3} - (${#mark} > 0 ? ${#mark} + 1 : 0)))
  printf '  %s   %s%s%s%s%*s%s%s%s   %s\033[K\n' "${side}" "${mark:+${5:-}${mark}${UI_OFF} }" "$2" "$1" "${UI_OFF}" \
    "${gap}" '' "${UI_DIM}" "$3" "${UI_OFF}" "${side}" >&"${UI_OUT}"
}

# ARGS: TEXT NOTE [MARK COLOUR]
ui_headline() {
  ui_width
  ((${#1} + ${#2} + 12 <= UI_WIDTH)) || return 1
  ui_box_edge top
  ui_box_row "$1" "${UI_BOLD}" "$2" "${3:-}" "${4:-}"
  ui_box_edge bottom
}

# Where it does not fit, the title stands alone. ARGS: NOTE
ui_banner() {
  local text='PostgreSQL and Redis on your own server' row
  local -a rows=()
  ui_width
  if ((UI_WIDTH < UI_WIDE)); then
    ui_title Redgres "$1"
    return 0
  fi
  if [[ "${UI_FULL}" == '#' ]]; then
    rows=('     ####   #####  ####    ####  ####   #####   ####'
      '     #   #  #      #   #  #      #   #  #      #'
      '     ####   ###    #   #  #  ##  ####   ###     ###'
      '     #  #   #      #   #  #   #  #  #   #          #'
      '     #   #  #####  ####    ####  #   #  #####  ####')
  else
    rows=('██████╗ ███████╗██████╗  ██████╗ ██████╗ ███████╗███████╗'
      '██╔══██╗██╔════╝██╔══██╗██╔════╝ ██╔══██╗██╔════╝██╔════╝'
      '██████╔╝█████╗  ██║  ██║██║  ███╗██████╔╝█████╗  ███████╗'
      '██╔══██╗██╔══╝  ██║  ██║██║   ██║██╔══██╗██╔══╝  ╚════██║'
      '██║  ██║███████╗██████╔╝╚██████╔╝██║  ██║███████╗███████║'
      '╚═╝  ╚═╝╚══════╝╚═════╝  ╚═════╝ ╚═╝  ╚═╝╚══════╝╚══════╝')
  fi
  printf '\n' >&"${UI_OUT}"
  ui_box_edge top
  for row in '' "${rows[@]}" ''; do
    ui_box_row "${row}" "${UI_ACCENT}" ''
  done
  ui_cut "$1" "$((UI_WIDTH - 10 - ${#text}))"
  ui_box_row "${text}" '' "${UI_CUT}"
  ui_box_row '' '' ''
  ui_box_edge bottom
  printf '\n' >&"${UI_OUT}"
}

ui_answer() {
  ui_cut "$2" "$((UI_COLS - UI_LABEL_WIDTH - 3))"
  printf '  %s%-*s%s%s\033[K\n' "${UI_DIM}" "${UI_LABEL_WIDTH}" "$1" "${UI_OFF}" "${UI_CUT}" >&"${UI_OUT}"
}

# ARGS: VARIABLE. One key, however long it takes. A signal that arrives just before a read
# begins only counts when that read ends, so none of them lasts longer than a second.
ui_read() {
  local ui_rc
  while :; do
    ui_rc=0
    IFS= read -rsn1 -t 1 "$1" <&"${UI_IN}" || ui_rc=$?
    ((ui_rc > 128)) || return "${ui_rc}"
  done
}

# After an Escape: reads the rest of its key into UI_REST, however long it is. It follows at
# once, and a lone Escape has none.
ui_escape() {
  local key=''
  UI_REST=''
  IFS= read -rsn1 -t 0.05 UI_REST <&"${UI_IN}" || return 0
  [[ "${UI_REST}" == '[' || "${UI_REST}" == O ]] || return 0
  while IFS= read -rsn1 -t 0.05 key <&"${UI_IN}"; do
    UI_REST+="${key}"
    [[ "${key}" != [@-~] ]] || return 0
  done
}

# Sets UI_KEY to up, down, left, enter, back, escape, a digit, a point or a small letter, or nothing
# for every other key.
ui_key() {
  local key=''
  UI_KEY=''
  ui_read key || return 1
  case "${key}" in
    '') UI_KEY=enter ;;
    $'\033')
      ui_escape
      case "${UI_REST}" in
        '[A' | 'OA') UI_KEY=up ;;
        '[B' | 'OB') UI_KEY=down ;;
        '[D' | 'OD') UI_KEY=left ;;
        '') UI_KEY=escape ;;
      esac
      ;;
    k) UI_KEY=up ;;
    j) UI_KEY=down ;;
    $'\177' | $'\b') UI_KEY=back ;;
    [0-9.a-zA-Z]) UI_KEY="${key,,}" ;;
  esac
}

ui_select_rows() {
  local -n ui_rows="$1"
  local at="$2" i text note width=0 mark
  for i in "${!ui_rows[@]}"; do
    text="${ui_rows[i]#*|}"
    text="${text%%|*}"
    ((${#text} <= width)) || width="${#text}"
  done
  ((width <= UI_COLS - 8)) || width=$((UI_COLS - 8))
  for i in "${!ui_rows[@]}"; do
    text="${ui_rows[i]#*|}"
    note="${text#*|}"
    text="${text%%|*}"
    ui_cut "${text}" "${width}"
    text="${UI_CUT}"
    ui_cut "${note}" "$((UI_COLS - 9 - width))"
    if [[ "${i}" -eq "${at}" ]]; then
      mark="${UI_ACCENT}${UI_POINT} ${UI_BOLD}"
    else
      mark='  '
    fi
    printf '  %s%-*s%s   %s%s%s\033[K\n' "${mark}" "${width}" "${text}" "${UI_OFF}" "${UI_DIM}" "${UI_CUT}" "${UI_OFF}" >&"${UI_OUT}"
  done
}

# ARGS: LABEL NOTE
ui_select_label() {
  ui_cut "$2" "$((UI_COLS - ${#1} - 6))"
  printf '  %s%s%s   %s%s%s\033[K\n' "${UI_BOLD}" "$1" "${UI_OFF}" "${UI_DIM}" "${UI_CUT}" "${UI_OFF}" >&"${UI_OUT}"
}

ui_select_hint() {
  [[ -n "${UI_HINT}" ]] || return 0
  ui_cut "${UI_HINT}" "$((UI_COLS - 3))"
  printf '  %s%s%s\033[K\n' "${UI_DIM}" "${UI_CUT}" "${UI_OFF}" >&"${UI_OUT}"
}

# Only Enter answers. Where the rows are numbers themselves, which the first one shows, such as versions, the mark goes
# to the one that is typed; elsewhere a digit counts the rows, and a letter is the first one of
# a row, such as n of No.
ui_select() {
  local ui_name="$1" label="$2" default="$3" at=0 i count text note typed='' found numbers=0 height
  shift 3
  # shellcheck disable=SC2034
  local -a ui_choices=("$@")
  count="$#"
  height=$((count + 1 + (${#UI_HINT} > 0)))
  for i in "${!ui_choices[@]}"; do
    [[ "${ui_choices[i]%%|*}" != "${default}" ]] || at="${i}"
  done
  [[ "${ui_choices[0]#*|}" != [0-9]* ]] || numbers=1
  ui_size
  printf '\033[?25l' >&"${UI_OUT}"
  ui_select_label "${label}" ''
  ui_select_rows ui_choices "${at}"
  ui_select_hint
  while :; do
    ui_key || { ui_close && return 1; }
    case "${UI_KEY}" in
      up) typed='' at=$(((at + count - 1) % count)) ;;
      down) typed='' at=$(((at + 1) % count)) ;;
      enter)
        [[ -n "${typed}" && "${found}" -lt 0 ]] || break
        continue
        ;;
      escape | left)
        if [[ "${UI_BACK}" -eq 1 && -z "${typed}" ]]; then
          printf '\033[%dA\033[J\033[?25h' "${height}" >&"${UI_OUT}"
          return 2
        fi
        [[ "${UI_KEY}" == left ]] || typed=''
        ;;
      back) typed="${typed%?}" ;;
      [0-9.])
        if [[ "${numbers}" -eq 1 ]]; then
          ((${#typed} == 12)) || typed+="${UI_KEY}"
        elif [[ "${UI_KEY}" == [1-9] ]] && ((UI_KEY <= count)); then
          at=$((UI_KEY - 1))
        fi
        ;;
      [a-z])
        [[ "${numbers}" -eq 0 ]] || continue
        found=-1
        for i in "${!ui_choices[@]}"; do
          text="${ui_choices[i]#*|}"
          [[ "${text,,}" == "${UI_KEY}"* ]] || continue
          if ((found == -1)); then found="${i}"; else found=-2; fi
        done
        ((found < 0)) || at="${found}"
        ;;
      *) continue ;;
    esac
    found=-1 note="${typed}"
    if [[ -n "${typed}" ]]; then
      for i in "${!ui_choices[@]}"; do
        text="${ui_choices[i]#*|}"
        text="${text%%|*}"
        [[ "${text}" != "${typed}" ]] || { found="${i}" && break; }
        [[ "${found}" -ge 0 || "${text}" != "${typed}"* ]] || found="${i}"
      done
      if ((found >= 0)); then at="${found}"; else note="${typed} is not one of these"; fi
    fi
    printf '\033[%dA' "${height}" >&"${UI_OUT}"
    ui_select_label "${label}" "${note}"
    ui_select_rows ui_choices "${at}"
    ui_select_hint
  done
  printf '\033[%dA\033[J\033[?25h' "${height}" >&"${UI_OUT}"
  text="${ui_choices[at]#*|}"
  ui_answer "${label}" "${text%%|*}"
  printf -v "${ui_name}" '%s' "${ui_choices[at]%%|*}"
}

ui_ask() {
  local ui_name="$1" label="$2" default="$3" check="${4:-}" typed key room
  ui_size
  room=$((UI_COLS - ${#label} - ${#default} - 10))
  while :; do
    typed=''
    printf '\033[?25h' >&"${UI_OUT}"
    while :; do
      # The end of a long line is what somebody who types wants to see.
      printf '\r  %s%s%s%s  %s\033[K' "${UI_BOLD}" "${label}" "${UI_OFF}" "${default:+ ${UI_DIM}[${default}]${UI_OFF}}" \
        "${typed:$((${#typed} > room ? ${#typed} - room : 0))}" >&"${UI_OUT}"
      ui_read key || return 1
      case "${key}" in
        '') break ;;
        $'\177' | $'\b') typed="${typed%?}" ;;
        $'\033')
          ui_escape
          [[ -z "${UI_REST}" && "${UI_BACK}" -eq 1 ]] || continue
          [[ -z "${typed}" ]] || { typed='' && continue; }
          printf '\r\033[J' >&"${UI_OUT}"
          return 2
          ;;
        [[:graph:]]) typed+="${key}" ;;
      esac
    done
    printf '\r\033[J' >&"${UI_OUT}"
    typed="${typed:-${default}}"
    if [[ -z "${check}" ]] || "${check}" "${typed}"; then
      break
    fi
    ui_line "${UI_CHECK_SAYS:-That will not do.}"
  done
  ui_answer "${label}" "${typed:-none}"
  printf -v "${ui_name}" '%s' "${typed}"
}
# REDGRES_UI_END

# REDGRES_INSTALL_COMMON_BEGIN
# shellcheck shell=bash disable=SC2034 # the script around it uses the rest
# What install.sh (releases) and install-dev.sh (unreleased code) share: the options, the
# checks of the server, the screen, downloads, and the start of the installer that every
# archive carries (ADR-022). Both run through curl | bash, so each has a copy.
# Edit here, then run ./scripts/sync-install-summary-embed.sh
#
# Only functions and fixed values: nothing may happen before the whole script has arrived.
# Needs scripts/install-summary.sh and deploy/lib/ui.sh. The script around it sets SCRIPT
# and SCRIPT_FILE and has redgres_usage and redgres_own_option.

REPO="SSujitX/redgres"
RAW="https://raw.githubusercontent.com/${REPO}/master"
API="https://api.github.com/repos/${REPO}"
OPT_ROOT="/opt/redgres"
ETC_ROOT="/etc/redgres"
UNIT_PATH="/etc/systemd/system/redgres.service"
JOURNAL="/var/lib/redgres-install/journal"
RELEASE_FOLDER="/var/lib/redgres-release"
VERSION_PATTERN='^(0|[1-9][0-9]{0,5})\.(0|[1-9][0-9]{0,5})\.(0|[1-9][0-9]{0,5})$'
# The same as in deploy/lib/platform.sh, which checks again.
REDGRES_SYSTEMS='Ubuntu 22.04, 24.04 or 26.04, Debian 12 or 13, or AlmaLinux 9 or 10'

WORKDIR='' WORKER='' UNIT='' HANDED_OVER=0 SCREEN=0 SYSTEM=''
# Programs that this script needs and did not find: some images of AlmaLinux have no tar.
LACKS=()
# 1 while the title is the last thing on the screen: it brought the empty line along.
TITLED=0

# --- messages ---

# ARGS: COLOUR LINE... On the error output, after the terminal is as it was.
redgres_say() {
  local colour="$1" off='' line brought
  shift
  # A package that this script brought along is a change.
  brought="$(redgres_packages here)"
  [[ -z "${brought}" ]] || set -- "${@//othing was changed/othing but ${brought// / and } was installed}"
  if [[ "${UI_OPEN}" -eq 1 ]]; then
    { printf '\r\033[J' >&"${UI_OUT}"; } 2>/dev/null || true
    ui_close
  fi
  if [[ -t 2 && -z "${NO_COLOR:-}" && "${TERM:-dumb}" != dumb ]]; then off=$'\033[0m'; else colour=''; fi
  {
    [[ "${TITLED}" -eq 1 && -t 1 ]] || printf '\n'
    printf '  %s%s%s\n' "${colour}" "$1" "${off}"
    for line in "${@:2}"; do printf '%s\n' "${line:+  ${line}}"; done
    printf '\n'
  } >&2 2>/dev/null || true
}

# For what went wrong, and for what is simply so. Both end the script with 1.
die() {
  redgres_say $'\033[31m' "$@"
  exit 1
}
redgres_stop() {
  redgres_say $'\033[1m' "$@"
  exit 1
}
log() { printf '%b\n' "$*"; }

# A line that stays: on the screen, or in the plain output.
redgres_settled() {
  TITLED=0
  if [[ "${SCREEN}" -eq 1 ]]; then ui_answer "$1" "$2"; else printf '  %-18s%s\n' "$1" "$2"; fi
}
redgres_line() {
  TITLED=0
  if [[ "${SCREEN}" -eq 1 ]]; then ui_line "$1"; else printf '  %s\n' "$1"; fi
}

# 2026-12-24 is 24 Dec 2026.
redgres_day() {
  local -a months=(x Jan Feb Mar Apr May Jun Jul Aug Sep Oct Nov Dec)
  [[ "$1" =~ ^([0-9]{4})-([01][0-9])-([0-3][0-9])$ ]] || return 0
  printf '%d %s %s' "$((10#${BASH_REMATCH[3]}))" "${months[$((10#${BASH_REMATCH[2]}))]:-}" "${BASH_REMATCH[1]}"
}

# --- options ---

redgres_shared_usage() {
  cat <<'EOF'
  --yes, -y                 take the recommended answers, ask nothing
  --postgres 19|18|17       the version of PostgreSQL
  --redis 8.12|8.2          the version of Redis
  --pgbouncer yes|no        many programs share a few connections
  --terminal yes|no         a root shell in the console
  --system-update yes|no    first install the waiting updates of the system
  --verbose                 show all output instead of one screen
  --app-only                Redgres alone, for a server with its own databases
  --force                   with --app-only: replace the installed version
EOF
}

# ARGS: VARIABLE OPTION VALUE ALLOWED...
redgres_take() {
  local allowed
  for allowed in "${@:4}"; do
    if [[ "$3" == "${allowed}" ]]; then
      printf -v "$1" '%s' "$3"
      return 0
    fi
  done
  printf -v allowed ', %s' "${@:4}"
  allowed="${allowed#, }"
  die "$2 takes ${allowed%, *} or ${allowed##*, }." 'Nothing was changed.'
}

# Sets one variable for each option. WANTED is what --version or --commit names.
redgres_options() {
  YES=0 POSTGRES='' REDIS='' PGBOUNCER='' TERMINAL='' SYSTEM_UPDATE='' VERBOSE=0 APP_ONLY=0 FORCE=0 WANTED=''
  local taken
  [[ "${REDGRES_NONINTERACTIVE:-}" != 1 ]] || YES=1
  while (($# > 0)); do
    [[ "$1" != --?*=* ]] || set -- "${1%%=*}" "${1#*=}" "${@:2}"
    taken=2
    case "$1" in
      --postgres) redgres_take POSTGRES "$1" "${2:-}" 19 18 17 ;;
      # 8.8 still works, for whoever names it. The installer says what speaks against it.
      --redis) if [[ "${2:-}" == 8.8 ]]; then REDIS=8.8; else redgres_take REDIS "$1" "${2:-}" 8.12 8.2; fi ;;
      --pgbouncer) redgres_take PGBOUNCER "$1" "${2:-}" yes no ;;
      --terminal) redgres_take TERMINAL "$1" "${2:-}" yes no ;;
      --system-update) redgres_take SYSTEM_UPDATE "$1" "${2:-}" yes no ;;
      *)
        taken=1
        case "$1" in
          --yes | -y | --non-interactive) YES=1 ;;
          --verbose) VERBOSE=1 ;;
          --app-only) APP_ONLY=1 ;;
          # It has always meant the application, and nothing else.
          --force) FORCE=1 APP_ONLY=1 ;;
          --help | -h)
            redgres_usage
            exit 0
            ;;
          *)
            redgres_own_option "$@" ||
              die "${SCRIPT} does not know $(redgres_plain "$1")." "All options: curl -fsSL ${RAW}/${SCRIPT} | bash -s -- --help"
            ;;
        esac
        ;;
    esac
    shift "${taken}"
  done
  if [[ "${APP_ONLY}" -eq 1 && -n "${POSTGRES}${REDIS}${PGBOUNCER}${TERMINAL}${SYSTEM_UPDATE}" ]]; then
    die '--app-only installs Redgres alone, so it takes no option for the rest.' 'Nothing was changed.'
  fi
}

# Prints "sudo ", or nothing in a root shell: a Debian may have no sudo.
redgres_sudo_word() {
  [[ "${EUID}" -eq 0 && -z "${SUDO_USER:-}" ]] || printf 'sudo '
}

# ARGS: SCRIPT OPTIONS... Prints the command that runs one of the public scripts.
redgres_public_command() {
  printf 'curl -fsSL %s/%s | %s%sbash' "${RAW}" "$1" "$(redgres_sudo_word)" "${ALLOW:-}"
  (($# == 1)) || printf ' -s --'
  (($# == 1)) || printf ' %q' "${@:2}"
}

# Prints the command that starts this script again. ARGS: what to add to the options.
redgres_command() {
  local ALLOW=''
  local -a words=()
  [[ ! "${REDGRES_BOOTSTRAP_ALLOW_FROM:-}" =~ ^[0-9A-Fa-f:.]+$ ]] || ALLOW="REDGRES_BOOTSTRAP_ALLOW_FROM=${REDGRES_BOOTSTRAP_ALLOW_FROM} "
  [[ "${APP_ONLY}" -eq 0 ]] || words+=(--app-only)
  [[ "${FORCE}" -eq 0 ]] || words+=(--force)
  [[ "${YES}" -eq 0 ]] || words+=(--yes)
  [[ -z "${WANTED}" ]] || words+=("${WANTED_OPTION}" "${WANTED}")
  [[ -z "${POSTGRES}" ]] || words+=(--postgres "${POSTGRES}")
  [[ -z "${REDIS}" ]] || words+=(--redis "${REDIS}")
  [[ -z "${PGBOUNCER}" ]] || words+=(--pgbouncer "${PGBOUNCER}")
  [[ -z "${TERMINAL}" ]] || words+=(--terminal "${TERMINAL}")
  [[ -z "${SYSTEM_UPDATE}" ]] || words+=(--system-update "${SYSTEM_UPDATE}")
  [[ "${VERBOSE}" -eq 0 ]] || words+=(--verbose)
  words+=("$@")
  if [[ -n "${SCRIPT_FILE}" && -f "${SCRIPT_FILE}" ]]; then
    printf '%s%sbash %q' "$(redgres_sudo_word)" "${ALLOW}" "$(readlink -f -- "${SCRIPT_FILE}")"
    ((${#words[@]} == 0)) || printf ' %q' "${words[@]}"
  else
    redgres_public_command "${SCRIPT}" "${words[@]}"
  fi
}

# --- the server ---

# ARGS: ID VERSION_ID CODENAME. Prints the name of a system Redgres installs on.
redgres_system_name() {
  case "$1 $2 $3" in
    'ubuntu 22.04 jammy' | 'ubuntu 24.04 noble' | 'ubuntu 26.04 resolute') printf 'Ubuntu %s' "$2" ;;
    'debian 12 bookworm' | 'debian 13 trixie') printf 'Debian %s' "$2" ;;
    'almalinux 9 ' | 'almalinux 9.'[0-9]*' ' | 'almalinux 10 ' | 'almalinux 10.'[0-9]*' ') printf 'AlmaLinux %s' "$2" ;;
    *) return 1 ;;
  esac
}

# What needs no change to find out. The application alone runs on other systems, too.
redgres_check_server() {
  local tool name
  [[ "${EUID}" -eq 0 ]] || die 'This needs root. Put sudo before bash:' '' "  $(redgres_command)"
  [[ "$(uname -m)" == x86_64 ]] || die "Redgres is built for amd64 (x86_64), and this server is $(uname -m)." 'Nothing was changed.'
  # shellcheck disable=SC1091
  if ! SYSTEM="$(. /etc/os-release && redgres_system_name "${ID:-}" "${VERSION_ID:-}" "${VERSION_CODENAME:-}")" 2>/dev/null; then
    # shellcheck disable=SC1091
    name="$(. /etc/os-release && printf '%s' "${PRETTY_NAME:-${ID:-}}")" 2>/dev/null || name=''
    [[ "${APP_ONLY}" -eq 1 ]] ||
      die "Redgres does not install on this system: $(redgres_plain "${name:-unknown}")." "It needs ${REDGRES_SYSTEMS}." 'Nothing was changed.'
  fi
  [[ -d /run/systemd/system ]] || die 'Redgres needs systemd, and this system runs without it.' 'Nothing was changed.'
  for tool in curl tar sha256sum; do
    command -v "${tool}" >/dev/null || LACKS+=("${tool}")
  done
  ((${#LACKS[@]} > 0)) || return 0
  # redgres_bring_packages installs the rest later, right before it is needed: a server that is
  # refused until then stays as it is. But somebody has to agree, now or with --yes.
  [[ "${LACKS[0]}" != curl ]] || redgres_name_packages
  [[ "${YES}" -eq 1 ]] || { [[ "${TERM:-dumb}" != dumb ]] && : <>/dev/tty; } 2>/dev/null || redgres_name_packages
}

# ARGS: here|missing. Prints the packages of what LACKS names, those that are here by now or
# those that are still missing.
redgres_packages() {
  local program is names=''
  for program in "${LACKS[@]}"; do
    is=missing
    ! command -v "${program}" >/dev/null || is=here
    [[ "${is}" != "$1" ]] || names+="${names:+ }${program/sha256sum/coreutils}"
  done
  printf '%s' "${names}"
}

# ARGS: LINE... Ends with the command for what is missing, and these lines below it.
redgres_name_packages() {
  local names install='apt-get install -y'
  names="$(redgres_packages missing)"
  command -v apt-get >/dev/null || install='dnf install -y'
  (($# == 0)) || set -- '' "$@"
  die "This needs ${names}. Install it first:" '' "  ${install} ${names}" "$@"
}

# Installs what is missing. In a terminal somebody is asked, unless --yes is there.
redgres_bring_packages() {
  local names answer=yes WHY=''
  names="$(redgres_packages missing)"
  [[ -n "${names}" ]] || return 0
  if [[ "${YES}" -eq 1 ]]; then
    redgres_line "This server has no ${names// / and }, so it is installed first."
  else
    redgres_line "This server has no ${names// / and }, and Redgres needs it."
    ui_forget
    ui_select answer 'Install it' yes 'yes|Yes|from the packages of the system' 'no|No|nothing is changed' || exit 1
    [[ "${answer}" == yes ]] || redgres_name_packages 'Nothing was changed.'
  fi
  redgres_waiting "Installing ${names// / and }"
  # shellcheck disable=SC2086 # a name has no space
  redgres_add_packages ${names} || true
  redgres_waited
  [[ -z "$(redgres_packages missing)" ]] || redgres_name_packages ${WHY:+"This script tried it, and that did not work: ${WHY}"}
}

# The version of the application that is installed, or nothing.
redgres_installed_version() {
  local version
  [[ -x "${OPT_ROOT}/current/redgres" && -f "${ETC_ROOT}/redgres.env" && -f "${UNIT_PATH}" ]] || return 0
  version="$(head -c 64 "${OPT_ROOT}/current/VERSION" 2>/dev/null | tr -d '[:space:]' || true)"
  [[ "${version}" =~ ^[A-Za-z0-9._-]+$ ]] || version='of an unknown version'
  printf '%s' "${version}"
}

# ARGS: VERSION, as installed. Succeeds when it is a whole Redgres, with its databases.
redgres_is_complete() {
  [[ -n "$1" && ("${STATE}" == complete || -z "$(redgres_missing_connections "${ETC_ROOT}/redgres.env")") ]]
}

redgres_journal_value() {
  awk -v key="$1=" 'index($0, key) == 1 { value = substr($0, length(key) + 1) } END { print value }' "${JOURNAL}"
}

# The record that deploy/lib/state.sh keeps of an installation. Read only when nobody but
# root could have written it, as there. Sets STATE to none, complete or incomplete.
redgres_read_journal() {
  local path="${JOURNAL}" owner mode
  STATE=none
  [[ -e "${JOURNAL}" || -L "${JOURNAL}" ]] || return 0
  while :; do
    read -r owner mode < <(stat -c '%u %a' -- "${path}" 2>/dev/null) || owner=''
    [[ -n "${owner}" && ! -L "${path}" && ("${owner}" == 0 || "${owner}" == "${EUID}") && $((8#${mode} & 8#022)) -eq 0 ]] ||
      die "Somebody other than root could have changed ${path}." 'It is part of the record of an earlier installation. Look at it first.' 'Nothing was changed.'
    [[ "${path}" != / ]] || break
    path="${path%/*}"
    path="${path:-/}"
  done
  [[ -f "${JOURNAL}" ]] || die "${JOURNAL} is not a file. Nothing was changed."
  STATE=incomplete
  [[ "$(redgres_journal_value state)" != complete ]] || STATE=complete
}

# For a record without the release or the commit: it goes on only when that is named.
redgres_stop_unnamed() {
  redgres_stop 'An installation was stopped here, and its record does not say of what.' \
    "The command that it showed when it stopped goes on with it: it has ${WANTED_OPTION}." \
    'Or remove what is there, and start again:' '' "  $(redgres_public_command uninstall.sh)"
}

# In words, where the installation stopped.
redgres_stopped_at() {
  local stage
  stage="$(redgres_journal_value stage)"
  case "${stage}" in
    packages) stage='the packages' ;;
    redis) stage=Redis ;;
    postgres) stage=PostgreSQL ;;
    pgbouncer) stage=PgBouncer ;;
    firewall) stage='the firewall' ;;
    domain) stage='the tools for a domain' ;;
    application) stage='the application' ;;
    *) [[ "${stage}" =~ ^[a-z][a-z_-]{0,24}$ ]] || return 0 ;;
  esac
  printf ' that stopped at %s' "${stage//_/ }"
}

# Succeeds when the full installation would meet a PostgreSQL that is not its own, and sets
# FOUND. The installer itself looks closer; this one can name the way out.
redgres_find_postgres() {
  local path
  for path in /etc/postgresql/*/*/postgresql.conf /var/lib/postgresql/*/*/PG_VERSION /var/lib/pgsql/*/data/PG_VERSION /var/lib/pgsql/data/PG_VERSION; do
    if [[ -e "${path}" ]]; then
      FOUND="${path%/*}"
      return 0
    fi
  done
  (exec 3<>/dev/tcp/127.0.0.1/5432) 2>/dev/null || return 1
  FOUND='port 5432 answers'
}

redgres_refuse_postgres() {
  redgres_find_postgres || return 0
  redgres_stop "This server has a PostgreSQL already (${FOUND})." \
    'The full installation brings its own and never takes over another.' 'Nothing was changed.' '' \
    'To install Redgres alone and connect it to your databases:' '' \
    "  $(redgres_public_command "${SCRIPT}" --app-only)"
}

# ARGS: VERSION, as installed. What is neither a new server nor a whole Redgres has another
# way than the full installation.
redgres_refuse_the_rest() {
  if [[ "${STATE}" == complete ]]; then
    redgres_stop 'The databases of Redgres are here, but the application is not.' 'To bring it back:' '' \
      "  $(redgres_public_command "${SCRIPT}" --app-only)" '' 'Nothing was changed.'
  elif [[ -n "$1" ]] && redgres_find_postgres; then
    # The application alone, not connected yet, next to a PostgreSQL that it can have.
    redgres_print_missing_connections "$1" "${ETC_ROOT}/redgres.env"
    exit 1
  fi
  redgres_refuse_postgres
}

# --- the screen ---

redgres_stopped() {
  trap '' HUP INT TERM
  [[ "${HANDED_OVER}" -eq 1 ]] || redgres_say '' 'Stopped. Nothing was changed.'
  exit "$1"
}

redgres_leave() {
  local rc="$?"
  trap '' HUP INT TERM
  trap - EXIT
  if [[ -n "${WORKER}" ]]; then
    { kill "${WORKER}" && wait "${WORKER}"; } 2>/dev/null || true
  fi
  [[ -z "${UNIT}" ]] || systemctl stop "${UNIT}" >/dev/null 2>&1 || true
  ui_close || true
  if [[ -n "${WORKDIR}" ]]; then
    cd / || true
    redgres_remove_release_workdir "${WORKDIR}" || true
    # The folder around it, unless an update of an installed Redgres uses it.
    rmdir -- "${RELEASE_FOLDER}" 2>/dev/null || true
  fi
  exit "${rc}"
}

redgres_traps() {
  trap redgres_leave EXIT
  trap 'redgres_stopped 129' HUP
  trap 'redgres_stopped 130' INT
  trap 'redgres_stopped 143' TERM
}

# ARGS: 1 when there is something to ask, else 0. Without a terminal nothing is guessed.
redgres_open_screen() {
  redgres_traps
  # With --yes the output may go to a file, and then belongs there.
  if [[ "${YES}" -eq 0 || -t 1 ]] && ui_open; then
    SCREEN=1
  elif [[ "$1" -eq 1 && "${YES}" -eq 0 ]]; then
    die 'There is no terminal to ask in. Add --yes to take the recommended answers:' '' "  $(redgres_command --yes)" '' 'Nothing was changed.'
  fi
}

redgres_title() {
  TITLED=1
  if [[ "${SCREEN}" -eq 1 ]]; then ui_title "$1" "$2"; else printf '\n  %s on %s\n\n' "$1" "$2"; fi
}

# The same for the whole installation, with the name in large letters.
redgres_banner() {
  [[ "${SCREEN}" -eq 1 ]] || { redgres_title Redgres "$1" && return 0; }
  TITLED=1
  ui_banner "$1"
}

# What the script waits for, until redgres_waited. Only on the screen.
redgres_waiting() {
  [[ "${SCREEN}" -eq 1 ]] || return 0
  ui_cut "$1${UI_DOTS}" "$((UI_COLS - 3))"
  printf '\033[?25l\r  %s%s%s\033[K' "${UI_DIM}" "${UI_CUT}" "${UI_OFF}" >&"${UI_OUT}"
}
redgres_waited() {
  [[ "${SCREEN}" -eq 0 ]] || printf '\r\033[K\033[?25h' >&"${UI_OUT}"
}

# --- downloads ---

redgres_new_workdir() {
  # Between the folder and its name in WORKDIR, a Ctrl+C would leave it behind.
  trap '' HUP INT TERM
  WORKDIR="$(redgres_new_release_workdir)"
  redgres_traps
}

CURL=(curl -fsSL --proto '=https' --retry 3 --retry-connrefused --retry-max-time 120 --connect-timeout 20 --speed-limit 1 --speed-time 60)

# ARGS: URL FILE. The headers stay in FILE.headers: they hold the size and the answer.
redgres_get() {
  "${CURL[@]}" -D "$2.headers" -o "$2" "$1" 2>/dev/null
}

redgres_header() {
  awk -v want="$1" '
    want == "status" && /^HTTP\// { value = $2 }
    want == "size" && tolower($1) == "content-length:" { value = $2 }
    END { print value + 0 }' "$2" 2>/dev/null || printf 0
}

redgres_megabytes() {
  printf '%d.%d MB' "$(($1 / 1000000))" "$(($1 % 1000000 / 100000))"
}

# ARGS: URL [HINT...]. Sets ANSWER to what the API of GitHub says. Fails when it does not
# know what was asked for. HINT is for when one address has asked too often.
redgres_ask_github() {
  local status rc=0
  redgres_waiting 'Asking GitHub'
  ANSWER="$(curl -fsSL --proto '=https' --retry 2 --retry-connrefused --retry-max-time 30 --connect-timeout 20 --max-time 60 \
    -H 'Accept: application/vnd.github+json' -w '\n%{http_code}' "$1" 2>/dev/null)" || rc="$?"
  redgres_waited
  status="${ANSWER##*$'\n'}"
  ANSWER="${ANSWER%$'\n'*}"
  case "${rc} ${status}" in
    0\ *) return 0 ;;
    '22 404' | '22 422') return 1 ;;
    '22 403' | '22 429') die 'GitHub limits how often one address may ask, and that is reached now.' "${@:2}" 'Nothing was changed.' ;;
    22\ *) die "GitHub answered with the error $(redgres_plain "${status}")." 'Nothing was changed. Try the same command again later.' ;;
  esac
  die "GitHub cannot be reached from this server (curl error ${rc})." 'Look at its network and its name servers, then run the same command again.' 'Nothing was changed.'
}

# ARGS: LABEL TEXT. A line that is written again and again, until redgres_waited.
redgres_progress() {
  ui_cut "$2" "$((UI_COLS - UI_LABEL_WIDTH - 3))"
  printf '\033[?25l\r  %s%-*s%s%s\033[K' "${UI_DIM}" "${UI_LABEL_WIDTH}" "$1" "${UI_OFF}" "${UI_CUT}" >&"${UI_OUT}"
}

# ARGS: LABEL PERCENT
redgres_bar() {
  local width=$((UI_COLS - UI_LABEL_WIDTH - 9)) full empty
  ((width <= 20)) || width=20
  printf -v full '%*s' "$(($2 * width / 100))" ''
  printf -v empty '%*s' "$((width - $2 * width / 100))" ''
  printf '\033[?25l\r  %s%-*s%s%s%s%s%s%s%s %3d%%\033[K' "${UI_DIM}" "${UI_LABEL_WIDTH}" "$1" "${UI_OFF}" \
    "${UI_ACCENT}" "${full// /${UI_FULL}}" "${UI_OFF}" "${UI_DIM}" "${empty// /${UI_EMPTY}}" "${UI_OFF}" "$2" >&"${UI_OUT}"
}

# ARGS: LABEL URL FILE. Like redgres_get, and shows how much has arrived: in percent, or in
# MB when the other side does not say how much there is.
redgres_get_shown() {
  local label="$1" url="$2" file="$3" percent=-1 now have size rc=0
  if [[ "${SCREEN}" -eq 0 ]]; then
    redgres_get "${url}" "${file}"
    return
  fi
  # Not through redgres_get: this is the process that redgres_leave has to end.
  "${CURL[@]}" -D "${file}.headers" -o "${file}" "${url}" 2>/dev/null &
  WORKER="$!"
  while kill -0 "${WORKER}" 2>/dev/null; do
    size="$(redgres_header size "${file}.headers")"
    have="$(stat -c %s -- "${file}" 2>/dev/null || printf 0)"
    now=0
    ((size == 0)) || now=$((have * 100 / size))
    if ((size == 0 && have > 0)); then
      redgres_progress "${label}" "$(redgres_megabytes "${have}")"
    elif ((now > percent)); then
      percent=$((now > 100 ? 100 : now))
      redgres_bar "${label}" "${percent}"
    fi
    sleep 0.1
  done
  wait "${WORKER}" || rc="$?"
  WORKER=''
  redgres_waited
  return "${rc}"
}

# ARGS: WHAT CURL_STATUS HEADERS
redgres_download_failed() {
  local status
  status="$(redgres_header status "$3")"
  if [[ "$2" -eq 22 && "${status}" -eq 404 ]]; then
    die "There is no $1 to download." "What there is: https://github.com/${REPO}/releases" 'Nothing was changed.'
  elif [[ "$2" -eq 22 ]]; then
    die "$1 could not be downloaded: the answer was error ${status}." 'Nothing was changed. Try the same command again later.'
  fi
  die "$1 could not be downloaded (curl error $2)." "Look at the network$([[ "$2" -ne 23 ]] || printf ' and the space on the disk') of this server," 'then run the same command again. Nothing was changed.'
}

# ARGS: ARCHIVE. Succeeds when SHA256SUMS next to it has exactly one line for it, and it fits.
redgres_archive_matches() {
  local expected actual name="${1##*/}"
  expected="$(awk -v name="${name}" 'length($0) == 66 + length(name) && substr($0, 65) == "  " name { print substr($0, 1, 64) }' "${1%/*}/SHA256SUMS")"
  actual="$(sha256sum <"$1")"
  [[ "${expected}" =~ ^[0-9a-f]{64}$ && "${expected}" == "${actual%% *}" ]]
}

# ARGS: ARCHIVE VERSION. Unpacks into WORKDIR/extract, for root alone to change.
redgres_unpack_archive() {
  local into="${WORKDIR}/extract" version
  mkdir -p -- "${into}"
  tar --no-same-owner -xzf "$1" -C "${into}" || die 'The archive could not be unpacked. Is the disk full? Nothing was changed.'
  chown -R root:root "${into}"
  chmod -R go-w "${into}"
  version="$(tr -d '\r\n' <"${into}/VERSION" 2>/dev/null || true)"
  [[ -f "${into}/redgres" && -x "${into}/redgres" && "${version}" == "$2" ]] ||
    die "The archive does not hold Redgres $2. Nothing was changed."
  # A link could lead what root writes later to another place. No archive of Redgres has one.
  [[ -z "$(find "${into}" ! -type f ! -type d -o -perm /6000)" ]] || die 'The archive holds more than files. Nothing was changed.'
}

# --- the installer inside the archive ---

# ARGS: COMMAND... Runs a program that asks and answers to signals itself. bash holds a signal
# back until the program in front of it ends, and sudo-rs sends one to this script alone: with
# the terminal closed, both would wait for ever. So the program runs beside the script, which
# passes the signal on. Its input is never the pipe that this script came through.
redgres_run_program() {
  local rc=0 last program signal=''
  trap 'signal=HUP' HUP
  trap 'signal=TERM' TERM
  # Ctrl+C reaches both.
  trap 'signal=INT' INT
  # A program beside a script would never see Ctrl+C otherwise.
  env --default-signal=INT,QUIT "$@" </dev/null &
  program="$!"
  while :; do
    last=0
    wait "${program}" || last="$?"
    # bash says -1 when the program ended in the moment the signal came: it told the status
    # already.
    [[ "${last}" -eq 127 || "${last}" -eq -1 ]] || rc="${last}"
    [[ -n "${signal}" ]] || break
    if [[ "${signal}" != INT ]]; then
      # Most send it to all, and then it knows already.
      sleep 1
      kill "-${signal}" "${program}" 2>/dev/null || true
    fi
    signal=''
  done
  redgres_traps
  return "${rc}"
}

# ARGS: VERSION ARCHIVE. Runs it with the answers that were given, and ends as it ends.
redgres_run_installer() {
  local installer="${WORKDIR}/extract/installer/install.sh" rc=0 old=0 again ignored='' refused
  local -a flags=()
  grep -q -e '--release-tarball' "${installer}" 2>/dev/null || die "Redgres $1 brings no installer that this script can start." 'Nothing was changed.'
  again="$(redgres_command)"
  # Up to 1.3.0 it asks its own questions, and stops at an option it does not know.
  grep -q -e '--system-update' "${installer}" || old=1
  if [[ "${old}" -eq 1 ]]; then
    # It wants the answers of an unfinished installation again, and with --non-interactive
    # all of them. Then these are the ones it recommends.
    if [[ "${STATE}" == incomplete ]]; then
      POSTGRES="${POSTGRES:-$(redgres_journal_value postgres_version)}"
      REDIS="${REDIS:-$(redgres_journal_value redis_version)}"
      case "$(redgres_journal_value pgbouncer_mode)" in
        fresh) PGBOUNCER="${PGBOUNCER:-yes}" ;;
        disabled) PGBOUNCER="${PGBOUNCER:-no}" ;;
      esac
    fi
    flags+=(--mode fresh-postgres --redis-mode fresh)
    if [[ "${YES}" -eq 1 ]]; then
      flags+=(--non-interactive)
      POSTGRES="${POSTGRES:-18}" REDIS="${REDIS:-8.2}" PGBOUNCER="${PGBOUNCER:-yes}"
      [[ "${TERMINAL}" != yes ]] || ignored='--terminal'
    fi
    [[ "${SYSTEM_UPDATE}" != yes ]] || ignored+="${ignored:+ and }--system-update"
    [[ -z "${ignored}" ]] || redgres_line "Redgres $1 does not know ${ignored}. It goes on without."
    [[ "${VERBOSE}" -eq 0 ]] || export REDGRES_INSTALL_VERBOSE=1
  else
    [[ "${YES}" -eq 0 ]] || flags+=(--yes)
    [[ -z "${TERMINAL}" ]] || flags+=(--terminal "${TERMINAL}")
    [[ -z "${SYSTEM_UPDATE}" ]] || flags+=(--system-update "${SYSTEM_UPDATE}")
    [[ "${VERBOSE}" -eq 0 ]] || flags+=(--verbose)
  fi
  refused="$(redgres_does_not_know "$1" "${POSTGRES}" "${REDIS}")"
  [[ -z "${refused}" ]] || die "${refused}" 'Nothing was changed.'
  [[ -z "${POSTGRES}" ]] || flags+=(--postgres-version "${POSTGRES}")
  [[ -z "${REDIS}" ]] || flags+=(--redis-version "${REDIS}")
  case "${PGBOUNCER}" in
    yes) flags+=(--pgbouncer-mode fresh) ;;
    no) flags+=(--pgbouncer-mode disabled) ;;
  esac

  # It opens the terminal itself.
  ui_close
  HANDED_OVER=1
  export REDGRES_INSTALL_AGAIN="${again}" REDGRES_INSTALL_TITLE_SHOWN=1
  redgres_run_program /bin/bash -p "${installer}" "${flags[@]}" --release-tarball "$2" || rc="$?"
  if [[ "${old}" -eq 1 && "${rc}" -ne 0 ]]; then
    redgres_read_journal
    # The command it names lies in the folder that goes away now.
    [[ "${STATE}" != incomplete ]] || redgres_say $'\033[1m' 'To continue, use this command instead of the one above:' '' "  ${again}"
  fi
  exit "${rc}"
}

# --- the application alone ---

# Sets ALLOWED to the address that may use port 8989. --yes asks for none. When it is not
# known, the port lets nobody in, and SSH is the way.
redgres_find_address() {
  if [[ "${YES}" -eq 1 ]]; then
    redgres_prompt_bootstrap_allow_ip() { return 1; }
  fi
  redgres_remember_bootstrap_source
  ALLOWED="${REDGRES_BOOTSTRAP_ALLOW_FROM:-127.0.0.1}"
}

# The settings of a new installation.
redgres_write_app_settings() {
  local origin
  origin="$(redgres_bootstrap_login_origin 8989)"
  cat >"${ETC_ROOT}/redgres.env.next" <<EOF
REDGRES_ENVIRONMENT=production
REDGRES_ADDRESS=127.0.0.1:8790
REDGRES_BOOTSTRAP_ADDRESS=0.0.0.0:8989
REDGRES_BASE_URL=${origin}
REDGRES_SQLITE_PATH=/var/lib/redgres/redgres.db
REDGRES_COOKIE_SECURE=false
REDGRES_BOOTSTRAP_ALLOW_FROM=${ALLOWED}
REDGRES_BOOTSTRAP_UFW_REMOVE_CMD=/usr/libexec/redgres/bootstrap-ufw-remove.sh
EOF
  redgres_domain_secret_env_defaults >>"${ETC_ROOT}/redgres.env.next"
  mv -fT "${ETC_ROOT}/redgres.env.next" "${ETC_ROOT}/redgres.env"
}

# ARGS: VERSION ARCHIVE CHANNEL. For a server that has its own databases.
redgres_install_application() {
  local version="$1" DEST MISSING ALLOWED='' service name healthz
  ui_close
  HANDED_OVER=1
  redgres_find_address
  DEST="${OPT_ROOT}/releases/${version}"
  mkdir -p "${ETC_ROOT}"
  redgres_ensure_app_identity
  redgres_public_adopt_legacy_vault_secret || die 'legacy vault migration requires root authorization before changing the current release (docs/CONFIGURATION.md)'
  mkdir -p "${DEST}"
  install -m 0755 "${WORKDIR}/extract/redgres" "${DEST}/redgres"
  install -m 0644 "${WORKDIR}/extract/VERSION" "${DEST}/VERSION"
  # As redgres_stage_release_dir in deploy/lib/release.sh: for a rollback, and for the update
  # from the console.
  rm -rf -- "${DEST}/installer"
  [[ ! -d "${WORKDIR}/extract/installer" ]] || cp -r -- "${WORKDIR}/extract/installer" "${DEST}/installer"
  [[ ! -x /usr/sbin/restorecon ]] || /usr/sbin/restorecon -RF "${DEST}" >/dev/null 2>&1 || true
  ln -sfn "${DEST}" "${OPT_ROOT}/current"

  [[ -f "${ETC_ROOT}/redgres.env" ]] || redgres_write_app_settings
  redgres_ensure_domain_secret_env "${ETC_ROOT}/redgres.env" || true
  chmod 0660 "${ETC_ROOT}/redgres.env"
  chown root:redgres "${ETC_ROOT}/redgres.env"

  redgres_write_app_unit "${OPT_ROOT}/current/redgres" "${UNIT_PATH}"
  redgres_install_bootstrap_firewall
  redgres_chown_app_state
  redgres_install_console_ports "${WORKDIR}/extract/installer" "${OPT_ROOT}/current/redgres" ||
    log '  Root does not hold the ports of the console, so another account of this server can take\n  them while it restarts. Run the same command with --force to try once more.'

  systemctl daemon-reload
  MISSING="$(redgres_missing_connections "${ETC_ROOT}/redgres.env")"
  if [[ -n "${MISSING}" ]]; then
    # It would only fail at every start.
    systemctl disable --now redgres.service >/dev/null 2>&1 || true
  else
    systemctl enable redgres.service >/dev/null
    systemctl restart redgres.service || true
  fi

  redgres_install_console_helpers "${WORKDIR}/extract/installer" ||
    log '  Not everything of the console was set up: backups, Terminal, Logs, Updates or database\n  access. Run the same command with --force to try once more.'

  if [[ -n "${MISSING}" ]]; then
    redgres_print_missing_connections "${version}" "${ETC_ROOT}/redgres.env"
    exit 1
  fi
  healthz="$(redgres_local_healthz)"
  redgres_wait_for_healthz "${healthz}" 30 ||
    die "Redgres ${version} is installed, but it does not answer." 'The reason: journalctl --namespace=+redgres -u redgres -n 20' \
      "Correct the setting it names in ${ETC_ROOT}/redgres.env, then:" 'systemctl restart redgres'
  # It runs also when it does not get into one of them.
  for service in postgres redis; do
    [[ "${service}" == redis ]] && name=Redis || name=PostgreSQL
    redgres_wait_for_healthz "${healthz}?service=${service}" 10 ||
      die "Redgres ${version} runs, but it does not get into ${name}." 'The reason: journalctl --namespace=+redgres -u redgres -n 20' \
        "Correct the setting in ${ETC_ROOT}/redgres.env, then:" 'systemctl restart redgres'
  done
  redgres_print_install_summary "${version}"
  exit 0
}

# ARGS: VERSION ARCHIVE CHANNEL. Replaces the application of an installed Redgres, and
# brings the old one back when the new one is not healthy.
redgres_replace_application() {
  ui_close
  HANDED_OVER=1
  redgres_apply_release_transaction "${WORKDIR}" "${2##*/}" 1 ||
    die 'This did not work, and the version from before is still there.' 'Correct the problem above and run the same command again.'
  redgres_print_install_summary "$1"
  exit 0
}
# REDGRES_INSTALL_COMMON_END

redgres_usage() {
  cat <<EOF
Installs Redgres from code that no release has yet, for a test server.

  curl -fsSL ${RAW}/install-dev.sh | sudo bash
  curl -fsSL ${RAW}/install-dev.sh | sudo bash -s -- OPTIONS

  --commit SHA              this commit of master instead of the newest
$(redgres_shared_usage)
  --help                    this text

It builds Redgres on this server: that takes some minutes, $(redgres_gigabytes "${BUILD_MEMORY}") of memory
and $(redgres_gigabytes "${BUILD_DISK}") of disk, which are free again afterwards. An installed Redgres is
replaced, databases and settings stay. To move to the newest release:

  curl -fsSL ${RAW}/upgrade.sh | sudo bash

A release that is older than the commit may not know its data. Then nothing
changes.
EOF
}

# ARGS: the options from here on. Fails when the first one is none of install-dev.sh.
redgres_own_option() {
  [[ "$1" == --commit ]] || return 1
  taken=2
  [[ "${2:-}" =~ ^[0-9a-f]{40}$ ]] || die '--commit takes the full name of a commit, 40 digits and letters.' "What there is: https://github.com/${REPO}/commits/master"
  WANTED="$2"
}

# ARGS: MB
redgres_gigabytes() {
  printf '%d.%d GB' "$(($1 / 1000))" "$(($1 % 1000 / 100))"
}

# --- before the first change ---

# What the build needs of this server.
redgres_check_build() {
  local memory disk
  command -v systemd-run >/dev/null || die 'The build needs systemd-run, which belongs to systemd. Nothing was changed.'
  memory="$(awk '/^(MemAvailable|SwapFree):/ { sum += $2 } END { print int(sum / 1000) }' /proc/meminfo)"
  ((memory >= BUILD_MEMORY)) ||
    die "The build needs $(redgres_gigabytes "${BUILD_MEMORY}") of free memory, and this server has $(redgres_gigabytes "${memory}")." 'Nothing was changed. Swap is enough, for example:' '' \
      '  fallocate -l 2G /swapfile && chmod 600 /swapfile' '  mkswap /swapfile && swapon /swapfile' \
      '  echo "/swapfile none swap sw 0 0" >>/etc/fstab'
  disk="$(df -Pk /var/tmp | awk 'NR == 2 { print int($4 / 1000) }')"
  ((disk >= BUILD_DISK)) ||
    die "The build needs $(redgres_gigabytes "${BUILD_DISK}") of free disk in /var/tmp, and there are $(redgres_gigabytes "${disk}")." 'Nothing was changed.'
  [[ ",$(findmnt -no OPTIONS -T /var/tmp 2>/dev/null || true)," != *,noexec,* ]] ||
    die 'This server starts no programs in /var/tmp (noexec), and the build has to.' 'Nothing was changed.'
}

# An installation that was stopped goes on with the commit it began with.
redgres_continue_commit() {
  local release
  release="$(redgres_journal_value release)"
  if [[ -z "${release}" ]] && grep -q '^release=' "${JOURNAL}"; then
    [[ -n "${WANTED}" ]] || redgres_stop_unnamed
    return 0
  fi
  if [[ ! "${release}" =~ ^0\.0\.0-dev\.([0-9a-f]{8})$ ]]; then
    redgres_stop "An installation of $([[ "${release}" =~ ${VERSION_PATTERN} ]] && printf 'Redgres %s' "${release}" || printf 'a release') was stopped here." \
      'Continue it with the script that began it:' '' "  $(redgres_public_command install.sh)" '' \
      'Or remove what is there, and start again:' '' "  $(redgres_public_command uninstall.sh)"
  fi
  [[ -z "${WANTED}" || "${WANTED}" == "${BASH_REMATCH[1]}"* ]] ||
    redgres_stop "The installation of commit ${BASH_REMATCH[1]} was stopped here." 'So another cannot begin.' \
      'Continue it without --commit, or remove what is there first:' '' "  $(redgres_public_command uninstall.sh)"
  WANTED="${WANTED:-${BASH_REMATCH[1]}}"
}

# Sets WANTED to the full name of the commit, DAY and VERSION. One answer of GitHub has all:
# which commit it is, of which day, and whether master holds it. That matters: under the
# address of this repository GitHub also hands out the commits of everybody's copy of it.
redgres_find_commit() {
  local sha part
  redgres_ask_github "${API}/compare/${WANTED:-master}...master?per_page=1&page=2" 'Wait an hour, then run the same command again.' ||
    die "GitHub has no commit ${WANTED:0:8}." "What there is: https://github.com/${REPO}/commits/master" 'Nothing was changed.'
  # In a text of the answer every quotation mark has a backslash, so none of these is one.
  ANSWER="$(grep -oE '"(sha|date|status)"[[:space:]]*:[[:space:]]*"[^"\\]*"' <<<"${ANSWER}" | tr -d ' "' || true)"
  sha="$(sed -n 's/^sha://p' <<<"${ANSWER}" | head -n 1)"
  # The first day is that of the author, the second that of the commit.
  DAY="$(sed -n 's/^date://p' <<<"${ANSWER}" | sed -n 2p)"
  DAY="$(redgres_day "${DAY%%T*}")"
  part="$(sed -n 's/^status://p' <<<"${ANSWER}" | head -n 1)"
  [[ "${sha}" =~ ^[0-9a-f]{40}$ && "${sha}" == "${WANTED}"* && -n "${part}" ]] ||
    die 'GitHub did not say which commit this is.' 'Nothing was changed. Try the same command again later.'
  [[ "${part}" == identical || "${part}" == ahead ]] ||
    redgres_stop "The commit ${sha:0:8} is not part of master." 'This script installs nothing else. Nothing was changed.'
  WANTED="${sha}"
  VERSION="0.0.0-dev.${sha:0:8}"
}

# --- the build ---

# ARGS: LABEL URL SHA256 FILE
redgres_fetch_tool() {
  local sum
  redgres_get_shown "$1" "$2" "$4" || redgres_download_failed "$1" "$?" "$4.headers"
  sum="$(sha256sum <"$4")"
  [[ "${sum%% *}" == "$3" ]] || die "The download of $1 is not the expected one." 'Nothing of it was used, and nothing was changed. Run the same command again.'
  redgres_settled "$1" "$(redgres_megabytes "$(stat -c %s -- "$4")"), checked"
}

# Root unpacks what the build needs, for the build to read: the tar of Ubuntu 26.04 cannot
# do it in a unit like the one below, and so no package can change the tools either.
# ARGS: NAME...
redgres_unpack_for_build() {
  local each
  redgres_waiting 'Unpacking'
  for each in "$@"; do
    tar --no-same-owner --no-same-permissions -xzf "${WORKDIR}/build/${each}.tar.gz" -C "${WORKDIR}/build" ||
      die 'The downloads could not be unpacked. Is the disk full?' 'Nothing was changed.'
    rm -f -- "${WORKDIR}/build/${each}.tar.gz"
  done
  chown -R root:root "${WORKDIR}/build"
  chmod -R go=rX "${WORKDIR}/build"
  redgres_waited
}

# Brings what makes the web pages of this commit, and sets WEB_TOOL to its folder.
redgres_fetch_web_tool() {
  local pin="${WORKDIR}/build/redgres-${WANTED}/scripts/bun.sha256" to="${WORKDIR}/build/web.tar.gz" sum='' archive=''
  if [[ ! -e "${pin}" ]]; then
    WEB_TOOL="node-v${NODE_VERSION}-linux-x64"
    redgres_fetch_tool "Node ${NODE_VERSION}" "https://nodejs.org/dist/v${NODE_VERSION}/${WEB_TOOL}.tar.gz" "${NODE_SHA256}" "${to}"
    return
  fi
  read -r sum archive <"${pin}" || true
  [[ "${sum}" =~ ^[0-9a-f]{64}$ && "${archive}" =~ ^bun-linux-x64-([0-9]+\.[0-9]+\.[0-9]+)\.tgz$ ]] ||
    die "Commit ${WANTED:0:8} does not say which Bun builds it." 'Nothing was changed.'
  # The folder in every archive of npm has this name.
  WEB_TOOL=package
  redgres_fetch_tool "Bun ${BASH_REMATCH[1]}" "https://registry.npmjs.org/@oven/bun-linux-x64/-/${archive}" "${sum}" "${to}"
}

# What the account of the build runs. /mnt is the folder that root filled, and /var/tmp is
# its own: systemd deletes it when the unit ends, whatever ends it.
redgres_build_script() {
  cat <<'BUILD'
set -euo pipefail
exec 3>&1 >&2
umask 022
cd /var/tmp
export HOME=/var/tmp/home TMPDIR=/var/tmp/short PATH="/mnt/go/bin:/mnt/$3/bin:/usr/bin:/bin"
# Exactly the versions that came along, and nothing sent that the build does not need.
export GOTOOLCHAIN=local GOTELEMETRY=off DO_NOT_TRACK=1 npm_config_audit=false npm_config_fund=false npm_config_update_notifier=false
mkdir home short
cp -r "/mnt/redgres-$1" source
cd source
bash deploy/build-release.sh "$2" 3>&-
cd dist/release
# The line of the archive, and the archive. A release has more files beside it.
{ grep -F "  redgres_$2_linux_amd64.tar.gz" SHA256SUMS || :; cat "redgres_$2_linux_amd64.tar.gz"; } >&3
BUILD
}

# The name servers of the build. systemd opens an address with all its ports, so none is this
# server itself, or the link-local address where a cloud tells a server its secrets (Azure has
# another one for that). 100.100.100.100 and fd7a:115c:a1e0::53 are Tailscale on this server,
# and answer more than names there. Prints one a line.
redgres_build_name_servers() {
  local file=/etc/resolv.conf server found=0
  # Behind the address of systemd-resolved are the real ones.
  if grep -qs '^nameserver 127\.0\.0\.5[34]' "${file}"; then
    file=/run/systemd/resolve/resolv.conf
  fi
  while read -r server; do
    case "${server,,}" in
      169.254.* | fe[89ab]* | 168.63.129.16 | 100.100.100.100 | fd7a:115c:a1e0:*:53) continue ;;
    esac
    [[ "${server}" =~ ^[0-9]{1,3}(\.[0-9]{1,3}){3}$ || "${server}" =~ ^[0-9A-Fa-f]*:[0-9A-Fa-f:]+$ ]] || continue
    [[ "$(ip route get "${server}" 2>/dev/null)" =~ ^[0-9A-Fa-f] ]] || continue
    printf '%s\n' "${server}"
    found=1
  done < <(awk '$1 == "nameserver" { print $2 }' "${file}" 2>/dev/null)
  ((found == 1)) || printf '%s\n' 1.1.1.1 8.8.8.8
}

# The build works on the code of some hundred packages of npm and Go, and that of a commit from
# before Bun runs some of it. So it gets an account that systemd makes for this one unit,
# without rights, without a way to more, without a view of what belongs to others, and with the
# internet but not the services of this server, of its containers or of a private network. All
# its programs end with the unit. What it says and what it built come out through two files that
# root made: root never opens a folder of that account (ADR-022).
# PrivateTmp has to be named: without it a newer systemd puts /var/tmp into memory.
redgres_start_build() {
  local property server
  local -a properties=()
  for property in DynamicUser=yes PrivateTmp=yes NoNewPrivileges=yes CapabilityBoundingSet= \
    ProtectSystem=strict ProtectHome=yes PrivateDevices=yes ProtectProc=invisible ProtectControlGroups=yes \
    ProtectKernelTunables=yes ProtectKernelModules=yes ProtectKernelLogs=yes ProtectHostname=yes ProtectClock=yes \
    RestrictNamespaces=yes RestrictSUIDSGID=yes RestrictRealtime=yes LockPersonality=yes \
    "RestrictAddressFamilies=AF_INET AF_INET6 AF_NETLINK" SystemCallArchitectures=native \
    "BindReadOnlyPaths=${WORKDIR}/build:/mnt" "BindReadOnlyPaths=${WORKDIR}/resolv.conf:/etc/resolv.conf" WorkingDirectory=/var/tmp \
    IPAddressDeny=localhost IPAddressDeny=link-local IPAddressDeny=10.0.0.0/8 IPAddressDeny=172.16.0.0/12 \
    IPAddressDeny=192.168.0.0/16 IPAddressDeny=100.64.0.0/10 IPAddressDeny=fc00::/7 IPAddressDeny=168.63.129.16 \
    KillSignal=SIGKILL RuntimeMaxSec=3600 LimitFSIZE=2G OOMScoreAdjust=1000; do
    properties+=(-p "${property}")
  done
  while read -r server; do
    properties+=(-p "IPAddressDeny=${server}")
  done < <(ip -o addr show scope global 2>/dev/null | awk '{ sub(/\/.*/, "", $4); print $4 }')
  : >"${WORKDIR}/resolv.conf"
  chmod 644 "${WORKDIR}/resolv.conf"
  while read -r server; do
    properties+=(-p "IPAddressAllow=${server}")
    printf 'nameserver %s\n' "${server}" >>"${WORKDIR}/resolv.conf"
  done < <(redgres_build_name_servers)
  : | tee "${WORKDIR}/built" >"${WORKDIR}/build.log"
  UNIT="redgres-build-$$.service"
  systemd-run --quiet --pipe --wait --collect --unit="${UNIT}" "${properties[@]}" \
    /bin/bash /mnt/build.sh "${WANTED}" "${VERSION}" "${WEB_TOOL}" </dev/null >"${WORKDIR}/built" 2>"${WORKDIR}/build.log" &
  WORKER="$!"
}

# Text of the build for the terminal of root, like redgres_plain, line by line.
redgres_plain_lines() {
  iconv -c -f UTF-8 -t UTF-8 2>/dev/null | LC_ALL=C tr -d '\000-\010\013-\037\177' |
    LC_ALL=C sed 's/\xc2[\x80-\x9f]//g; s/\xe2\x80[\xa8-\xae]//g; s/\xe2\x81[\xa6-\xa9]//g' || true
}

# ARGS: SECONDS
redgres_clock() {
  printf '%d:%02d' "$(($1 / 60))" "$(($1 % 60))"
}

# Sets STEP to what the build is doing, after the lines that build-release.sh prints.
redgres_build_step() {
  STEP='starting'
  ! grep -q '^Building web assets' "${WORKDIR}/build.log" || STEP='the web pages'
  ! grep -q '^Building linux/amd64 binary' "${WORKDIR}/build.log" || STEP='the program'
}

# Until the build has ended. There is no percentage: nobody knows it.
redgres_watch_build() {
  local since="${SECONDS}" now=-1 turn=0 shown='' seen=0 size STEP=''
  while kill -0 "${WORKER}" 2>/dev/null; do
    if ((SECONDS != now)); then
      now="${SECONDS}"
      redgres_build_step
      if [[ "${VERBOSE}" -eq 1 ]]; then
        size="$(stat -c %s -- "${WORKDIR}/build.log")"
        ((size == seen)) || head -c "${size}" "${WORKDIR}/build.log" | tail -c "+$((seen + 1))" | redgres_plain_lines
        seen="${size}"
      elif [[ "${SCREEN}" -eq 0 && "${STEP}" != "${shown}" ]]; then
        redgres_line "Building: ${STEP}"
        shown="${STEP}"
      fi
    fi
    if [[ "${VERBOSE}" -eq 0 && "${SCREEN}" -eq 1 ]]; then
      redgres_progress Build "${UI_SPIN[turn % ${#UI_SPIN[@]}]} ${STEP}, $(redgres_clock "$((SECONDS - since))")"
      turn=$((turn + 1))
    fi
    sleep 0.2
  done
  [[ "${VERBOSE}" -eq 0 ]] || tail -c "+$((seen + 1))" "${WORKDIR}/build.log" | redgres_plain_lines
}

# Builds the archive of WANTED, the same as a release has. Sets ARCHIVE.
redgres_build() {
  local rc=0 since="${SECONDS}" WEB_TOOL=''
  local -a last=()
  redgres_bring_packages
  redgres_new_workdir
  mkdir "${WORKDIR}/build"
  redgres_build_script >"${WORKDIR}/build/build.sh"
  redgres_get_shown Source "https://codeload.github.com/${REPO}/tar.gz/${WANTED}" "${WORKDIR}/build/source.tar.gz" ||
    redgres_download_failed 'The source' "$?" "${WORKDIR}/build/source.tar.gz.headers"
  redgres_settled Source "$(redgres_megabytes "$(stat -c %s -- "${WORKDIR}/build/source.tar.gz")")"
  redgres_unpack_for_build source
  [[ -f "${WORKDIR}/build/redgres-${WANTED}/deploy/build-release.sh" ]] ||
    die "The source is not that of commit ${WANTED:0:8}." 'Nothing of it was used, and nothing was changed. Run the same command again.'
  # Only now it is known whether Bun builds this commit, and the large downloads come next.
  [[ ! -e "${WORKDIR}/build/redgres-${WANTED}/scripts/bun.sha256" ]] || grep -qw sse4_2 /proc/cpuinfo ||
    die 'The build needs a processor with SSE4.2, which this server does not have.' 'Nothing was changed. On a virtual machine, give it the processor of its host.' \
      'A release needs no build:' '' "  $(redgres_public_command install.sh)"
  redgres_fetch_tool "Go ${GO_VERSION}" "https://go.dev/dl/go${GO_VERSION}.linux-amd64.tar.gz" "${GO_SHA256}" "${WORKDIR}/build/go.tar.gz"
  redgres_fetch_web_tool
  since="${SECONDS}"
  redgres_unpack_for_build go web
  redgres_start_build
  redgres_watch_build
  wait "${WORKER}" || rc="$?"
  WORKER=''
  redgres_waited
  if [[ "${rc}" -ne 0 ]]; then
    mapfile -t last < <(tail -n 12 "${WORKDIR}/build.log" | redgres_plain_lines | cut -c 1-150)
    die "The build did not work (it ended with ${rc})." 'Nothing was changed. The last lines it printed:' '' "${last[@]}"
  fi
  UNIT=''
  # The file is one that root made, and the account that wrote into it is gone. From here on
  # it is an archive like one from the network: its sum, its content, and only files in it.
  ARCHIVE="${WORKDIR}/redgres_${VERSION}_linux_amd64.tar.gz"
  head -n 1 "${WORKDIR}/built" >"${WORKDIR}/SHA256SUMS"
  tail -n +2 "${WORKDIR}/built" >"${ARCHIVE}"
  rm -rf -- "${WORKDIR}/built" "${WORKDIR}/build"
  redgres_archive_matches "${ARCHIVE}" || die 'The build brought something else than an archive of Redgres.' 'Nothing of it was used, and nothing was changed.'
  redgres_unpack_archive "${ARCHIVE}" "${VERSION}"
  redgres_settled Build "$(redgres_megabytes "$(stat -c %s -- "${ARCHIVE}")") in $(redgres_clock "$((SECONDS - since))") minutes"
}

# --- the way through ---

# ARGS: NOTE. The answer needs no line of its own: what follows says it.
redgres_agree() {
  local GO=yes
  [[ "${YES}" -eq 0 ]] || return 0
  ui_forget
  ui_select GO 'Build it here and install it?' yes "yes|Continue|$1" 'no|Cancel|nothing is changed' || exit 1
  printf '\033[1A\r\033[J' >&"${UI_OUT}"
  [[ "${GO}" == yes ]] || redgres_stop 'Cancelled. Nothing was changed.'
}

redgres_install_unreleased() {
  local installed='' stopped_at='' ready=0 more='' note='takes some minutes'
  STATE=none
  installed="$(redgres_installed_version)"
  if [[ "${APP_ONLY}" -eq 0 ]]; then redgres_read_journal; fi
  if [[ "${STATE}" == incomplete ]]; then
    redgres_continue_commit
    stopped_at="$(redgres_stopped_at)"
  elif redgres_is_complete "${installed}"; then
    ready=1
  elif [[ "${APP_ONLY}" -eq 0 ]]; then
    redgres_refuse_the_rest "${installed}"
  fi
  redgres_check_build
  redgres_open_screen 1
  [[ "${APP_ONLY}" -eq 0 || "${ready}" -eq 1 ]] || more=', the application alone'
  redgres_title "Redgres, unreleased${more}" "${SYSTEM:-this system}"
  redgres_find_commit
  if [[ "${STATE}" == incomplete ]]; then
    redgres_line "Continuing the installation of Redgres ${VERSION}${stopped_at}."
    redgres_build
    redgres_run_installer "${VERSION}" "${ARCHIVE}"
  fi
  if [[ "${ready}" -eq 1 && "${installed}" == "${VERSION}" && "${FORCE}" -eq 0 ]]; then
    redgres_stop "Redgres ${VERSION} is installed already. Nothing was changed." 'To build and install it once more, add --force.'
  fi
  redgres_line 'This is code that no release has yet. It is for a test server.'
  [[ "${SCREEN}" -eq 0 ]] || printf '\n' >&"${UI_OUT}"
  redgres_settled Commit "${WANTED:0:8}${DAY:+, ${DAY}}"
  if [[ "${ready}" -eq 1 ]]; then
    redgres_settled Installed "${installed}, which it replaces"
    note='databases and settings stay'
  fi
  redgres_agree "${note}"
  redgres_build
  if [[ "${ready}" -eq 1 ]]; then
    redgres_replace_application "${VERSION}" "${ARCHIVE}" dev
  elif [[ "${APP_ONLY}" -eq 1 ]]; then
    redgres_install_application "${VERSION}" "${ARCHIVE}" dev
  fi
  redgres_run_installer "${VERSION}" "${ARCHIVE}"
}

redgres_main() {
  umask 022
  redgres_options "$@"
  redgres_check_server
  redgres_install_unreleased
}

# Nothing ran up to here, and a line that arrives without its end does nothing either.
{ redgres_main "$@"; }
