#!/bin/bash
# The root side of the certificate for db and rs (OPS-009): gets it from Let's Encrypt with
# DNS-01, brings it to PostgreSQL and PgBouncer, and looks after it. Never prints
# credential file contents.
#
# The console asks in one file, REQUEST:
#   HOST HOST                      a certificate for a domain that has none yet
#   renew, ID, HOST HOST           renew it now and bring it to both services again
#   new_token, ID                  take over the new Cloudflare token and try it
#   cleanup_domain_tls             forget the Cloudflare token
# Without a request, which is what the timer and certbot's hook do, it looks after the
# certificate that is there. What it finds is in RENEWAL, for the console to show.
set -euo pipefail
umask 077
PATH=/usr/sbin:/usr/bin:/sbin:/bin

REQUEST="${REDGRES_TLS_ISSUE_REQUEST_FILE:-/var/lib/redgres/tls-issue.request}"
RESULT="${REDGRES_TLS_ISSUE_RESULT_FILE:-/var/lib/redgres-tls/issue.result}"
ACTIVE_REQUEST="${REDGRES_TLS_ACTIVE_REQUEST_FILE:-$(/usr/bin/dirname -- "${RESULT}")/active.request}"
CLEANUP_RESULT="${REDGRES_TLS_CLEANUP_RESULT_FILE:-$(/usr/bin/dirname -- "${RESULT}")/cleanup.result}"
RENEWAL="${REDGRES_TLS_RENEWAL_FILE:-$(/usr/bin/dirname -- "${RESULT}")/renewal.result}"
# There while certbot works without a request, so the console waits instead of thinking
# that nobody is here to take its next one.
RUNNING="${RENEWAL%/*}/renewal.running"
CREDS="${REDGRES_CERTBOT_DNS_TOKEN_FILE:-/var/lib/redgres/secrets/certbot-dns.ini}"
LIVE_ROOT="${REDGRES_CERT_LIVE_DIR:-/etc/letsencrypt/live}"
# postgres/pgbouncer are not in group redgres; /etc/redgres is 0750 and unreadable to them.
CERT_DIR="${REDGRES_TLS_CERT_DIR:-/etc/ssl/redgres}"
CERTBOT="${REDGRES_CERTBOT_BIN:-certbot}"
OPENSSL="${REDGRES_OPENSSL_BIN:-openssl}"
PGBOUNCER_INI="${REDGRES_PGBOUNCER_INI:-/etc/pgbouncer/pgbouncer.ini}"
MIN_VALID_SECONDS="${REDGRES_TLS_MIN_VALID_SECONDS:-604800}"
TARGETS_FILE="${REDGRES_TLS_TARGETS_FILE:-/etc/redgres/tls-targets}"
LINEAGE_STATE="${REDGRES_TLS_LINEAGE_FILE:-/etc/redgres/tls-lineage}"
POSTGRES_ROOT="${REDGRES_POSTGRES_CONFIG_ROOT:-/etc/postgresql}"
TLS_POSTGRES_CLUSTER=""
TLS_PGBOUNCER=0
TLS_PGBOUNCER_USER=""
hosts=()
CERTBOT_CREDS="${CREDS}"
CERTBOT_CREDS_SNAPSHOT=""
certbot_output=""
# Which request of the console this run answers, and what it asks for beside the first
# certificate: renew or new_token.
ANSWER=""
action=""
# The path unit starts this job again for as long as a request is there. So every end but a
# stop of the unit answers the claimed one, and waits when a request cannot be removed.
CLAIMED=0
STUCK=0
STOPPED=0
PAUSE="${REDGRES_TLS_PAUSE_SECONDS:-60}"

redgres_tls_cleanup() {
  [[ -z "${certbot_output}" ]] || rm -f -- "${certbot_output}" || true
  rm -f -- "${RUNNING}" || true
  # Stopped in the middle of a copy.
  [[ -z "${TLS_TXN_DIR:-}" ]] || redgres_tls_copy_undo || true
  [[ "${STOPPED}" -eq 0 ]] || return 0
  if [[ "${CLAIMED}" -eq 1 && -e "${ACTIVE_REQUEST}" ]]; then
    redgres_tls_refuse dependency || true
  fi
  if [[ "${STUCK}" -eq 1 || -e "${ACTIVE_REQUEST}" ]]; then
    printf 'A request could not be removed, so this job waits before it can start again.\n' >&2 || true
    /usr/bin/sleep "${PAUSE}" || true
  fi
}
trap redgres_tls_cleanup EXIT
# The next run goes on with a claimed request.
trap 'STOPPED=1; exit 143' HUP INT TERM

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

redgres_tls_load_targets() {
  local key value metadata
  [[ -f "${TARGETS_FILE}" && ! -L "${TARGETS_FILE}" ]] || return 0
  if [[ "${TARGETS_FILE}" == "/etc/redgres/tls-targets" ]]; then
    metadata="$(/usr/bin/stat -c '%U:%G:%a' "${TARGETS_FILE}")" || return 1
    [[ "${metadata}" == "root:root:600" ]] || return 1
  fi
  while IFS='=' read -r key value; do
    case "${key}" in
      postgres_cluster)
        [[ "${value}" =~ ^[0-9]+/[a-z0-9_-]+$ ]] || return 1
        TLS_POSTGRES_CLUSTER="${value}"
        ;;
      pgbouncer)
        [[ "${value}" == "0" || "${value}" == "1" ]] || return 1
        TLS_PGBOUNCER="${value}"
        ;;
      pgbouncer_user)
        [[ "${value}" == "postgres" || "${value}" == "pgbouncer" ]] || return 1
        TLS_PGBOUNCER_USER="${value}"
        ;;
      ''|'#'*) ;;
      *) return 1 ;;
    esac
  done <"${TARGETS_FILE}"
  [[ "${TLS_PGBOUNCER}" == "0" || -n "${TLS_PGBOUNCER_USER}" ]] || return 1
}

redgres_tls_record_lineage() {
  local lineage="$1" dir tmp
  [[ -d "${lineage}" && ! -L "${lineage}" ]] || return 1
  dir="$(/usr/bin/dirname -- "${LINEAGE_STATE}")"
  [[ -d "${dir}" ]] || return 1
  tmp="$(/usr/bin/mktemp "${dir}/.tls-lineage.XXXXXX")" || return 1
  printf '%s\n' "${lineage}" >"${tmp}"
  /usr/bin/chown root:root "${tmp}" 2>/dev/null || true
  /usr/bin/chmod 0600 "${tmp}"
  # Empty after a power cut, it would let the certificate run out: nobody would renew it.
  /usr/bin/sync "${tmp}" && /usr/bin/mv -fT -- "${tmp}" "${LINEAGE_STATE}"
}

redgres_tls_snapshot_credentials() {
  [[ "${CREDS}" == "/var/lib/redgres/secrets/certbot-dns.ini" ]] || return 0
  CERTBOT_CREDS_SNAPSHOT="$(/usr/bin/dirname -- "${RESULT}")/certbot-dns.ini"
  # Without "return" a file that is no token went on with the token of before.
  /usr/bin/python3 - "${CERTBOT_CREDS_SNAPSHOT}" <<'PY' || return 1
import os, re, secrets, stat, sys

out_path = sys.argv[1]
nofollow = getattr(os, "O_NOFOLLOW", 0)
directory = getattr(os, "O_DIRECTORY", 0)
root_fd = os.open("/var/lib/redgres", os.O_RDONLY | directory | nofollow)
try:
    secrets_fd = os.open("secrets", os.O_RDONLY | directory | nofollow, dir_fd=root_fd)
    try:
        cred_fd = os.open("certbot-dns.ini", os.O_RDONLY | nofollow | os.O_NONBLOCK, dir_fd=secrets_fd)
        try:
            info = os.fstat(cred_fd)
            if not stat.S_ISREG(info.st_mode) or info.st_size > 4096:
                raise OSError("untrusted credentials file")
            data = os.read(cred_fd, 4097)
        finally:
            os.close(cred_fd)
    finally:
        os.close(secrets_fd)
finally:
    os.close(root_fd)

text = data.decode("utf-8")
if not re.fullmatch(r"dns_cloudflare_api_token = [^\s=]+\n", text):
    raise OSError("invalid credentials format")
out_dir, out_name = os.path.split(out_path)
dir_fd = os.open(out_dir, os.O_RDONLY | directory | nofollow)
tmp_name = f".certbot-dns.{secrets.token_hex(12)}"
try:
    fd = os.open(tmp_name, os.O_WRONLY | os.O_CREAT | os.O_EXCL | nofollow, 0o600, dir_fd=dir_fd)
    try:
        os.write(fd, data)
        os.fsync(fd)
    finally:
        os.close(fd)
    os.replace(tmp_name, out_name, src_dir_fd=dir_fd, dst_dir_fd=dir_fd)
finally:
    try:
        os.unlink(tmp_name, dir_fd=dir_fd)
    except FileNotFoundError:
        pass
    os.close(dir_fd)
PY
  CERTBOT_CREDS="${CERTBOT_CREDS_SNAPSHOT}"
}

redgres_tls_cleanup_domain() {
  local state_dir
  state_dir="$(/usr/bin/dirname -- "${RESULT}")"
  # Disconnect removes the copied DNS authorization only. The complete Certbot
  # lineage and renewal configuration remain intact for exact-set reuse after a
  # reconnect; without the credential snapshot, unattended renewal cannot place
  # a DNS challenge. Full uninstall owns destructive lineage deletion.
  rm -f -- "${state_dir}/certbot-dns.ini" "${RENEWAL}" "${ACTIVE_REQUEST}"
}

redgres_tls_active_trusted() {
  local metadata
  [[ -f "${ACTIVE_REQUEST}" && ! -L "${ACTIVE_REQUEST}" ]] || return 1
  if [[ "${ACTIVE_REQUEST}" == "/var/lib/redgres-tls/active.request" ]]; then
    metadata="$(/usr/bin/stat -c '%U:%G:%a' "${ACTIVE_REQUEST}")" || return 1
    [[ "${metadata}" == "root:root:600" ]] || return 1
  fi
}

redgres_tls_claim_request() {
  if [[ "${REQUEST}" != "/var/lib/redgres/tls-issue.request" || "${ACTIVE_REQUEST}" != "/var/lib/redgres-tls/active.request" ]]; then
    /usr/bin/mv -fT -- "${REQUEST}" "${ACTIVE_REQUEST}" || return 1
    return 0
  fi
  /usr/bin/python3 <<'PY'
import os, secrets, stat

nofollow = getattr(os, "O_NOFOLLOW", 0)
directory = getattr(os, "O_DIRECTORY", 0)
source_dir = os.open("/var/lib/redgres", os.O_RDONLY | directory | nofollow)
state_dir = os.open("/var/lib/redgres-tls", os.O_RDONLY | directory | nofollow)
tmp_name = f".active-request.{secrets.token_hex(12)}"
before = None
try:
    try:
        source = os.open("tls-issue.request", os.O_RDONLY | nofollow | os.O_NONBLOCK, dir_fd=source_dir)
        try:
            before = os.fstat(source)
            if not stat.S_ISREG(before.st_mode) or before.st_size > 1024:
                raise OSError("untrusted request")
            data = os.read(source, 1025)
            if len(data) > 1024:
                raise OSError("request too large")
        finally:
            os.close(source)
        target = os.open(tmp_name, os.O_WRONLY | os.O_CREAT | os.O_EXCL | nofollow, 0o600, dir_fd=state_dir)
        try:
            os.write(target, data)
            os.fsync(target)
        finally:
            os.close(target)
        os.replace(tmp_name, "active.request", src_dir_fd=state_dir, dst_dir_fd=state_dir)
    finally:
        if before is not None:
            try:
                current = os.stat("tls-issue.request", dir_fd=source_dir, follow_symlinks=False)
                if (current.st_dev, current.st_ino) == (before.st_dev, before.st_ino):
                    os.unlink("tls-issue.request", dir_fd=source_dir)
            except FileNotFoundError:
                pass
finally:
    try:
        os.unlink(tmp_name, dir_fd=state_dir)
    except FileNotFoundError:
        pass
    os.close(state_dir)
    os.close(source_dir)
PY
}

# The web process can put a folder, a pipe or a link in the place of its request. Nothing
# takes that as one, and it would start this job without end. Its own account removes it,
# so a link leads root nowhere, and a folder with something in it is renamed.
redgres_tls_drop_request() {
  local account
  [[ -e "${REQUEST}" || -L "${REQUEST}" ]] || return 0
  account="$(redgres_folder_account "${REQUEST%/*}")" || return 1
  # shellcheck disable=SC2016
  redgres_run_as "${account}" /usr/bin/timeout 20 /bin/bash -c '
    if [[ -d "$1" && ! -L "$1" ]]; then
      /usr/bin/rmdir -- "$1" || /usr/bin/mv -T -- "$1" "$(/usr/bin/mktemp -u "$1.not-a-file.XXXXXX")"
    else
      /usr/bin/rm -f -- "$1"
    fi' redgres-drop "${REQUEST}" </dev/null >/dev/null 2>&1 || true
  [[ ! -e "${REQUEST}" && ! -L "${REQUEST}" ]] || return 1
  printf '%s was no request, so it was removed.\n' "${REQUEST}" >&2
}

redgres_tls_prepare_dest() {
  local dir="$1"
  /usr/bin/mkdir -p "${dir}" || return 1
  /usr/bin/chmod 0755 "${dir}" || return 1
}

# 0640 root:ssl-cert is not readable by postgres on this host even when id lists ssl-cert.
# Reload re-reads certs as the service user, so copies must be owned by that user.
redgres_tls_readable_as() {
  local user="$1" dest_key="$2"
  /usr/bin/getent passwd "${user}" >/dev/null 2>&1 || return 1
  DEST_KEY="${dest_key}" su -s /bin/sh "${user}" -c '/usr/bin/test -r "$DEST_KEY"'
}

redgres_tls_atomic_install() {
  local src="$1" dest="$2" mode="$3" owner="${4:-root}"
  redgres_write_file "${dest}" "${mode}" "${owner}:" <"${src}"
}

TLS_TXN_DIR=""
TLS_TXN_DESTS=()
TLS_TXN_BACKUPS=()
TLS_TXN_KINDS=()

redgres_tls_txn_begin() {
  TLS_TXN_DIR="$(/usr/bin/mktemp -d "$(/usr/bin/dirname -- "${RESULT}")/.tls-copy.XXXXXX")" || return 1
}

redgres_tls_txn_backup() {
  local dest="$1" index backup kind='' fail_after=0
  [[ ! -L "${dest}" ]] || return 1
  index="${#TLS_TXN_DESTS[@]}"
  backup="${TLS_TXN_DIR}/${index}"
  if [[ "${RESULT}" != "/var/lib/redgres-tls/issue.result" ]]; then
    fail_after="${REDGRES_TLS_TXN_BACKUP_FAIL_AFTER:-0}"
    [[ "${fail_after}" =~ ^[0-9]+$ ]] || fail_after=0
    [[ "${fail_after}" -eq 0 || "${index}" -ne "${fail_after}" ]] || return 1
  fi
  if [[ -e "${dest}" ]]; then
    [[ -f "${dest}" ]] || return 1
    kind="$(/usr/bin/stat -c '%a %u:%g' -- "${dest}")" || return 1
    redgres_read_file "${dest}" >"${backup}" || return 1
  else
    backup=""
  fi
  # Keep the arrays aligned: no fallible operation may occur between appends.
  TLS_TXN_DESTS+=("${dest}")
  TLS_TXN_BACKUPS+=("${backup}")
  TLS_TXN_KINDS+=("${kind}")
}

# ARGS: INDEX. Stdin becomes that file of the transaction, with its mode and owner.
redgres_tls_replace() {
  local mode owner
  read -r mode owner <<<"${TLS_TXN_KINDS[$1]}"
  redgres_write_file "${TLS_TXN_DESTS[$1]}" "${mode}" "${owner}"
}

redgres_tls_txn_restore() {
  local i dest account
  for ((i=${#TLS_TXN_DESTS[@]}-1; i>=0; i--)); do
    dest="${TLS_TXN_DESTS[$i]}"
    if [[ -n "${TLS_TXN_BACKUPS[$i]}" ]]; then
      redgres_tls_replace "${i}" <"${TLS_TXN_BACKUPS[$i]}" || true
    elif account="$(redgres_folder_account "${dest%/*}")"; then
      redgres_run_as "${account}" /usr/bin/rm -f -- "${dest}" </dev/null || true
    fi
  done
}

redgres_tls_txn_finish() {
  [[ -z "${TLS_TXN_DIR}" ]] || rm -rf -- "${TLS_TXN_DIR}"
  TLS_TXN_DIR=""
  TLS_TXN_DESTS=()
  TLS_TXN_BACKUPS=()
  TLS_TXN_KINDS=()
}

redgres_tls_pair_matches() {
  local chain="$1" key="$2" cert_hash key_hash
  cert_hash="$("${OPENSSL}" x509 -in "${chain}" -pubkey -noout 2>/dev/null | "${OPENSSL}" pkey -pubin -outform DER 2>/dev/null | /usr/bin/sha256sum)" || return 1
  key_hash="$("${OPENSSL}" pkey -in "${key}" -pubout -outform DER 2>/dev/null | /usr/bin/sha256sum)" || return 1
  [[ -n "${cert_hash}" && "${cert_hash}" == "${key_hash}" ]]
}

# Tests have no live services. They can say in a folder what the ports show.
redgres_tls_live() {
  [[ "${RESULT}" == "/var/lib/redgres-tls/issue.result" ]]
}

# ARGS: PORT. Whether a service answers there. One that is stopped takes its files at
# its next start, and must not keep the certificate from the other one.
redgres_tls_runs() {
  if ! redgres_tls_live; then
    [[ -z "${REDGRES_TLS_SERVED_DIR:-}" || -f "${REDGRES_TLS_SERVED_DIR}/$1.pem" ]]
    return
  fi
  /usr/bin/timeout 5 /bin/bash -c ': <"/dev/tcp/127.0.0.1/$1"' redgres-runs "$1" 2>/dev/null
}

# ARGS: PORT. Prints the certificate that the port shows.
redgres_tls_served() {
  if ! redgres_tls_live; then
    /usr/bin/cat -- "${REDGRES_TLS_SERVED_DIR}/$1.pem"
    return
  fi
  /usr/bin/timeout 15 "${OPENSSL}" s_client -starttls postgres -connect "127.0.0.1:$1" -showcerts </dev/null 2>/dev/null |
    /usr/bin/awk '/-----BEGIN CERTIFICATE-----/ {capture=1} capture {print} /-----END CERTIFICATE-----/ {exit}'
}

# Reads a certificate, prints what cannot be the same for two of them.
redgres_tls_fingerprint() {
  local print
  print="$("${OPENSSL}" x509 -noout -sha256 -fingerprint 2>/dev/null)" && [[ -n "${print}" ]] && printf '%s' "${print}"
}

# ARGS: PORT CHAIN. The proof that a service took the new certificate: it shows it.
redgres_tls_verify_served_pair() {
  local expected served
  redgres_tls_live || [[ -n "${REDGRES_TLS_SERVED_DIR:-}" ]] || return 0
  expected="$(redgres_tls_fingerprint <"$2")" || return 1
  served="$(redgres_tls_served "$1" | redgres_tls_fingerprint)" || return 1
  [[ "${expected}" == "${served}" ]]
}

redgres_tls_install_pair() {
  local src_chain="$1" src_key="$2" dest_chain="$3" dest_key="$4" chain_mode="$5" key_mode="$6" owner="${7:-}"
  redgres_tls_txn_backup "${dest_chain}" || return 1
  redgres_tls_txn_backup "${dest_key}" || return 1
  redgres_tls_atomic_install "${src_chain}" "${dest_chain}" "${chain_mode}" "${owner}" || return 1
  redgres_tls_atomic_install "${src_key}" "${dest_key}" "${key_mode}" "${owner}" || return 1
}

redgres_tls_install_owned() {
  local user="$1" dest_dir="$2" src_chain="$3" src_key="$4"
  redgres_tls_install_pair "${src_chain}" "${src_key}" "${dest_dir}/redgres-fullchain.pem" "${dest_dir}/redgres-privkey.pem" 0644 0600 "${user}" || return 1
  redgres_tls_readable_as "${user}" "${dest_dir}/redgres-privkey.pem"
}

redgres_tls_apply_pgbouncer() {
  local dest_chain="$1" dest_key="$2" old
  [[ "${TLS_PGBOUNCER}" == "1" ]] || return 0
  [[ -f "${PGBOUNCER_INI}" && ! -L "${PGBOUNCER_INI}" ]] || return 1
  redgres_tls_txn_backup "${PGBOUNCER_INI}" || return 1
  old=$((${#TLS_TXN_DESTS[@]} - 1))
  grep -q '^client_tls_cert_file[[:space:]]*=' "${TLS_TXN_BACKUPS[$old]}" || return 1
  grep -q '^client_tls_key_file[[:space:]]*=' "${TLS_TXN_BACKUPS[$old]}" || return 1
  /usr/bin/awk -v c="${dest_chain}" -v k="${dest_key}" '
    /^client_tls_cert_file[[:space:]]*=/ { print "client_tls_cert_file = " c; next }
    /^client_tls_key_file[[:space:]]*=/ { print "client_tls_key_file = " k; next }
    { print }
  ' "${TLS_TXN_BACKUPS[$old]}" | redgres_tls_replace "${old}" || return 1
  if command -v systemctl >/dev/null 2>&1 && systemctl is-active --quiet pgbouncer; then
    if ! systemctl reload pgbouncer >/dev/null 2>&1; then
      return 1
    fi
  fi
}

redgres_tls_valid_hostname() {
  local h="$1" label
  [[ -n "${h}" && "${#h}" -le 253 && "${h}" == *.* ]] || return 1
  case "${h}" in
    *[[:space:]]*|*/*|*:*|*@*|*[\\]*|*[?]*|*[%]*|*[#]*|*[*]*) return 1 ;;
  esac
  IFS='.' read -r -a labels <<< "${h}"
  for label in "${labels[@]}"; do
    [[ -n "${label}" && "${#label}" -le 63 ]] || return 1
    [[ "${label}" != -* && "${label}" != *- ]] || return 1
    [[ "${label}" =~ ^[a-z0-9-]+$ ]] || return 1
  done
  return 0
}

redgres_tls_exact_sans() {
  local chain="$1" requested host san_text entry
  shift
  local -a cert_hosts=() request_hosts=() san_entries=()
  san_text="$("${OPENSSL}" x509 -in "${chain}" -noout -ext subjectAltName 2>/dev/null)" || return 1
  [[ "${san_text}" == *'Subject Alternative Name:'* ]] || return 1
  san_text="${san_text#*Subject Alternative Name:}"
  san_text="$(printf '%s' "${san_text}" | /usr/bin/tr '\r\n' ' ' | /usr/bin/sed -E 's/^[[:space:]]*critical[[:space:]]*//')"
  mapfile -t san_entries < <(printf '%s' "${san_text}" | /usr/bin/tr ',' '\n' | /usr/bin/sed -E 's/^[[:space:]]+//; s/[[:space:]]+$//; /^$/d')
  [[ "${#san_entries[@]}" -gt 0 ]] || return 1
  for entry in "${san_entries[@]}"; do
    [[ "${entry}" == DNS:* ]] || return 1
    cert_hosts+=("$(printf '%s' "${entry#DNS:}" | /usr/bin/tr '[:upper:]' '[:lower:]')")
  done
  mapfile -t cert_hosts < <(printf '%s\n' "${cert_hosts[@]}" | /usr/bin/sort -u)
  for requested in "$@"; do
    request_hosts+=("$(printf '%s' "${requested}" | /usr/bin/tr '[:upper:]' '[:lower:]')")
  done
  mapfile -t request_hosts < <(printf '%s\n' "${request_hosts[@]}" | /usr/bin/sort -u)
  [[ "${#cert_hosts[@]}" -eq "${#request_hosts[@]}" ]] || return 1
  for host in "${!request_hosts[@]}"; do
    [[ "${cert_hosts[$host]}" == "${request_hosts[$host]}" ]] || return 1
  done
}

# Which service did not take the certificate: files, pgbouncer or postgres.
COPY_FAILED=""
redgres_tls_copy_certs_inner() {
  local live="$1" dest_chain dest_key runs
  COPY_FAILED=files
  [[ -f "${live}/fullchain.pem" && -f "${live}/privkey.pem" ]] || return 1
  redgres_tls_pair_matches "${live}/fullchain.pem" "${live}/privkey.pem" || return 1
  redgres_tls_prepare_dest "${CERT_DIR}"
  dest_chain="${CERT_DIR}/fullchain.pem"
  dest_key="${CERT_DIR}/privkey.pem"
  redgres_tls_install_pair "${live}/fullchain.pem" "${live}/privkey.pem" "${dest_chain}" "${dest_key}" 0644 0640 || return 1
  local pgb_chain="${dest_chain}" pgb_key="${dest_key}"
  if [[ "${TLS_PGBOUNCER}" == "1" ]]; then
    COPY_FAILED=pgbouncer runs=0
    ! redgres_tls_runs 6432 || runs=1
    if [[ -d /etc/pgbouncer ]]; then
      local pgb_user="${TLS_PGBOUNCER_USER}"
      if /usr/bin/getent passwd "${pgb_user}" >/dev/null 2>&1; then
        redgres_tls_install_owned "${pgb_user}" /etc/pgbouncer "${dest_chain}" "${dest_key}" || return 1
        pgb_chain=/etc/pgbouncer/redgres-fullchain.pem
        pgb_key=/etc/pgbouncer/redgres-privkey.pem
      fi
    fi
    redgres_tls_apply_pgbouncer "${pgb_chain}" "${pgb_key}" || return 1
    [[ "${runs}" -eq 0 ]] || redgres_tls_verify_served_pair 6432 "${dest_chain}" || return 1
  fi
  if [[ -z "${TLS_POSTGRES_CLUSTER}" ]]; then
    COPY_FAILED=""
    return 0
  fi
  COPY_FAILED=postgres runs=0
  ! redgres_tls_runs 5432 || runs=1
  local version cluster maindir snippet pg_chain pg_key
  version="${TLS_POSTGRES_CLUSTER%%/*}"
  cluster="${TLS_POSTGRES_CLUSTER#*/}"
  maindir="${POSTGRES_ROOT}/${version}/${cluster}"
  snippet="${maindir}/conf.d/redgres-ssl.conf"
  [[ -f "${snippet}" && ! -L "${snippet}" ]] || return 1
  pg_chain="${maindir}/redgres-fullchain.pem"
  pg_key="${maindir}/redgres-privkey.pem"
  redgres_tls_install_owned postgres "${maindir}" "${dest_chain}" "${dest_key}" || return 1
  redgres_tls_txn_backup "${snippet}" || return 1
  printf '%s\n' "ssl = on" "ssl_cert_file = '${pg_chain}'" "ssl_key_file = '${pg_key}'" |
    redgres_tls_replace "$((${#TLS_TXN_DESTS[@]} - 1))" || return 1
  if [[ "${runs}" -eq 1 ]]; then
    redgres_tls_reload_postgres "${version}" "${cluster}" || return 1
    redgres_tls_verify_served_pair 5432 "${dest_chain}" || return 1
  fi
  COPY_FAILED=""
}

# redgres access apply changes the same files and holds this lock meanwhile.
redgres_tls_lock() {
  [[ "${TARGETS_FILE}" == "/etc/redgres/tls-targets" ]] || return 0
  /usr/bin/mkdir -p -m 0700 /run/redgres-access || return 1
  exec 9>/run/redgres-access/lock || return 1
  /usr/bin/flock -w 1200 9
}

# Debian has a program for its clusters; on AlmaLinux each version has its unit. A host
# without either has nothing to reload. ARGS: MAJOR CLUSTER
redgres_tls_reload_postgres() {
  if command -v pg_ctlcluster >/dev/null 2>&1; then
    pg_ctlcluster "$1" "$2" reload >/dev/null 2>&1
  elif command -v systemctl >/dev/null 2>&1 && systemctl cat "postgresql-$1.service" >/dev/null 2>&1; then
    systemctl reload "postgresql-$1.service" >/dev/null 2>&1
  fi
}

# Both services get back what they had.
redgres_tls_copy_undo() {
  redgres_tls_txn_restore
  if [[ "${TLS_PGBOUNCER}" == "1" ]] && command -v systemctl >/dev/null 2>&1 && systemctl is-active --quiet pgbouncer; then
    systemctl reload pgbouncer >/dev/null 2>&1 || true
  fi
  if [[ -n "${TLS_POSTGRES_CLUSTER}" ]]; then
    redgres_tls_reload_postgres "${TLS_POSTGRES_CLUSTER%%/*}" "${TLS_POSTGRES_CLUSTER#*/}" || true
  fi
  redgres_tls_txn_finish
}

redgres_tls_copy_certs() {
  local live="$1" rc=0
  redgres_tls_lock || return 1
  redgres_tls_txn_begin || return 1
  redgres_tls_copy_certs_inner "${live}" || rc=$?
  if [[ "${rc}" -ne 0 ]]; then
    redgres_tls_copy_undo
  else
    redgres_tls_txn_finish
  fi
  exec 9>&-
  return "${rc}"
}

MATCHED_LIVE=""
MATCHED_RENEWAL_NAME=""
redgres_tls_find_existing() {
  local primary="$1" candidate host chain key covers
  shift
  MATCHED_LIVE=""
  MATCHED_RENEWAL_NAME=""
  shopt -s nullglob
  for candidate in "${LIVE_ROOT}/${primary}" "${LIVE_ROOT}/${primary}-"*; do
    [[ -d "${candidate}" && ! -L "${candidate}" ]] || continue
    chain="${candidate}/fullchain.pem"
    key="${candidate}/privkey.pem"
    [[ -f "${chain}" && -f "${key}" ]] || continue
    redgres_tls_pair_matches "${chain}" "${key}" || continue
    redgres_tls_exact_sans "${chain}" "$@" || continue
    covers=1
    for host in "$@"; do
      if ! "${OPENSSL}" x509 -in "${chain}" -checkhost "${host}" -noout >/dev/null 2>&1; then
        covers=0
        break
      fi
    done
    if [[ "${covers}" -eq 1 ]]; then
      if "${OPENSSL}" x509 -in "${chain}" -checkend "${MIN_VALID_SECONDS}" -noout >/dev/null 2>&1; then
        MATCHED_LIVE="${candidate}"
        shopt -u nullglob
        return 0
      fi
      [[ -n "${MATCHED_RENEWAL_NAME}" ]] || MATCHED_RENEWAL_NAME="${candidate##*/}"
    fi
  done
  shopt -u nullglob
  return 1
}

FAIL_REASON=dependency
RETRY_AFTER=""
redgres_tls_classify_certbot_failure() {
  local output="$1" retry_raw=""
  FAIL_REASON=dependency
  RETRY_AFTER=""
  if grep -Eqi 'rateLimited|too many (certificates|failed authorizations|new orders|new registrations|requests of a given type)|rate limit' "${output}"; then
    FAIL_REASON=rate_limited
    retry_raw="$(sed -nE 's/.*retry after ([0-9]{4}-[0-9]{2}-[0-9]{2} [0-9]{2}:[0-9]{2}:[0-9]{2} UTC).*/\1/p' "${output}" | head -n1)"
    if [[ -n "${retry_raw}" ]]; then
      RETRY_AFTER="$(date -u -d "${retry_raw}" '+%Y-%m-%dT%H:%M:%SZ' 2>/dev/null || true)"
    fi
  elif grep -Eqi 'another instance of certbot|lock file.*certbot' "${output}"; then
    FAIL_REASON=busy
  # Let's Encrypt calls it "unauthorized", too, when it does not find the record.
  elif grep -Eqi '(no|incorrect) txt record|failed to verify the dns txt records' "${output}"; then
    FAIL_REASON=dns
  elif grep -Eqi 'unauthorized|invalid credentials|api token|access token|authentication error' "${output}"; then
    FAIL_REASON=credentials
  # Cloudflare did not answer, or had a fault of its own. The plugin speaks of the zone_id then, too.
  elif grep -Fqi 'the error from cloudflare was:' "${output}"; then
    FAIL_REASON=dependency
  elif grep -Fqi 'zone_id' "${output}"; then
    FAIL_REASON=credentials
  elif grep -Eqi 'dns problem|nxdomain|txt record|dns challenge|propagation' "${output}"; then
    FAIL_REASON=dns
  fi
}

redgres_tls_rate_limit_active() {
  local first reason retry retry_epoch now host matched cooldown_host
  local cooldown_hosts=()
  [[ -f "${RESULT}" && ! -L "${RESULT}" ]] || return 1
  first="$(/usr/bin/head -n1 "${RESULT}")"
  [[ "${first}" == "failed" ]] || return 1
  reason="$(/usr/bin/sed -n 's/^reason=//p' "${RESULT}" | /usr/bin/head -n1)"
  [[ "${reason}" == "rate_limited" ]] || return 1
  retry="$(/usr/bin/sed -n 's/^retry_after=//p' "${RESULT}" | /usr/bin/head -n1)"
  [[ "${retry}" =~ ^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}Z$ ]] || return 1
  mapfile -t cooldown_hosts < <(/usr/bin/sed -n 's/^host=//p' "${RESULT}")
  [[ "${#cooldown_hosts[@]}" -eq 2 ]] || return 1
  for host in "${hosts[@]}"; do
    matched=0
    for cooldown_host in "${cooldown_hosts[@]}"; do
      [[ "${host}" == "${cooldown_host}" ]] && matched=1
    done
    [[ "${matched}" -eq 1 ]] || return 1
  done
  retry_epoch="$(/usr/bin/date -u -d "${retry}" '+%s' 2>/dev/null || true)"
  now="$(/usr/bin/date -u '+%s')"
  [[ -n "${retry_epoch}" && "${retry_epoch}" -gt "${now}" ]] || return 1
  RETRY_AFTER="${retry}"
  return 0
}

redgres_tls_publish_result() {
  redgres_tls_publish "${RESULT}" "$@"
}

# ARGS: FILE LINE.... The console reads these files, so they never hold more than words
# of this script, names of the certificate and times.
redgres_tls_publish() {
  local file="$1" tmp dir
  shift
  dir="$(/usr/bin/dirname -- "${file}")"
  [[ -d "${dir}" ]] || return 1
  tmp="$(/usr/bin/mktemp "${dir}/.tls-issue.result.XXXXXX")" || return 1
  if ! printf '%s\n' "$@" >"${tmp}" || ! /usr/bin/chmod 0644 "${tmp}" || ! /usr/bin/sync "${tmp}" || ! /usr/bin/mv -fT -- "${tmp}" "${file}"; then
    rm -f -- "${tmp}"
    return 1
  fi
}

redgres_tls_publish_cleanup_result() {
  local value="$1" tmp result_dir
  [[ "${value}" == "cleaned" || "${value}" == "failed" ]] || return 1
  result_dir="$(/usr/bin/dirname -- "${CLEANUP_RESULT}")"
  tmp="$(/usr/bin/mktemp "${result_dir}/.tls-cleanup.result.XXXXXX")" || return 1
  if ! printf '%s\n' "${value}" >"${tmp}" || ! /usr/bin/chmod 0644 "${tmp}" || ! /usr/bin/mv -fT -- "${tmp}" "${CLEANUP_RESULT}"; then
    rm -f -- "${tmp}"
    return 1
  fi
}

redgres_tls_publish_issued() {
  local db_status=certificate_prepared
  [[ -z "${TLS_POSTGRES_CLUSTER}" ]] || db_status=issued
  redgres_tls_publish_result 'issued' "${hosts[@]}" "db_status=${db_status}" 'rs_status=certificate_prepared'
}

# What RENEWAL says, without the time of the look, which every look writes anew.
declare -A TRACE=()
TRACE_KEYS=(until copy_failed renewal_at renewal_failed renewal_retry_after trial_at trial_failed trial_retry_after)
redgres_tls_trace_read() {
  local key value known
  TRACE=()
  [[ -f "${RENEWAL}" && ! -L "${RENEWAL}" ]] || return 0
  while IFS='=' read -r key value; do
    for known in "${TRACE_KEYS[@]}"; do
      [[ "${key}" != "${known}" || ! "${value}" =~ ^[A-Za-z0-9:_-]+$ ]] || TRACE["${key}"]="${value}"
    done
  done <"${RENEWAL}"
}

redgres_tls_trace_write() {
  local key lines=("looked_at=$(redgres_tls_now)")
  [[ -z "${ANSWER}" ]] || lines+=("answer=${ANSWER}")
  for key in "${TRACE_KEYS[@]}"; do
    [[ -z "${TRACE[${key}]:-}" ]] || lines+=("${key}=${TRACE[${key}]}")
  done
  redgres_tls_publish "${RENEWAL}" "${lines[@]}"
}

# ARGS: renewal|trial [REASON RETRY_AFTER]. How a try ended, without a reason well.
redgres_tls_trace_try() {
  TRACE["$1_at"]="$(redgres_tls_now)"
  TRACE["$1_failed"]="${2:-}"
  TRACE["$1_retry_after"]="${3:-}"
}

redgres_tls_now() { /usr/bin/date -u '+%Y-%m-%dT%H:%M:%SZ'; }

# ARGS: TIME. Seconds since 1970, or 0 when there is none.
redgres_tls_epoch() {
  [[ -n "${1:-}" ]] && /usr/bin/date -u -d "$1" '+%s' 2>/dev/null || printf '0'
}

# Reads a certificate and prints its first and its last second.
redgres_tls_life() {
  local text from until
  text="$("${OPENSSL}" x509 -noout -startdate -enddate 2>/dev/null)" || return 1
  from="$(redgres_tls_epoch "$(/usr/bin/sed -n 's/^notBefore=//p' <<<"${text}")")"
  until="$(redgres_tls_epoch "$(/usr/bin/sed -n 's/^notAfter=//p' <<<"${text}")")"
  [[ "${from}" -gt 0 && "${until}" -gt "${from}" ]] || return 1
  printf '%s %s' "${from}" "${until}"
}

# Prints the folder of the certificate that this script brought to the services last.
redgres_tls_recorded_lineage() {
  local lineage
  [[ -f "${LINEAGE_STATE}" && ! -L "${LINEAGE_STATE}" ]] || return 1
  if [[ "${LINEAGE_STATE}" == "/etc/redgres/tls-lineage" ]]; then
    [[ "$(/usr/bin/stat -c '%U:%G:%a' "${LINEAGE_STATE}")" == "root:root:600" ]] || return 1
  fi
  lineage="$(/usr/bin/head -n1 "${LINEAGE_STATE}")"
  [[ "${lineage%/*}" == "${LIVE_ROOT}" && "${lineage##*/}" =~ ^[a-z0-9][a-z0-9.-]*$ ]] || return 1
  [[ -f "${lineage}/fullchain.pem" && -f "${lineage}/privkey.pem" ]] || return 1
  printf '%s' "${lineage}"
}

# What certbot says is judged from this file. It is not in /tmp, which everybody can fill up.
redgres_tls_certbot_output() {
  certbot_output="${RESULT%/*}/certbot.output"
  : 2>/dev/null >"${certbot_output}"
}

# ARGS: renewal|trial NAME [OPTION...]. Lets certbot renew one certificate and keeps how it ended.
redgres_tls_certbot_renew() {
  local what="$1" name="$2" rc=0
  shift 2
  if ! redgres_tls_certbot_output || ! redgres_tls_publish "${RUNNING}" "$(redgres_tls_now)"; then
    redgres_tls_trace_try "${what}" dependency
    printf 'The %s of the certificate did not begin, because %s takes no file.\n' "${what}" "${RESULT%/*}" >&2
    return 1
  fi
  # Its answer can take minutes, but one that never ends would hold up every later one.
  /usr/bin/timeout -k 30 900 "${CERTBOT}" renew --cert-name "${name}" --non-interactive \
    --no-random-sleep-on-renew "$@" >"${certbot_output}" 2>&1 || rc=$?
  rm -f -- "${RUNNING}"
  if [[ "${rc}" -eq 0 ]]; then
    redgres_tls_trace_try "${what}"
    return 0
  fi
  redgres_tls_classify_certbot_failure "${certbot_output}"
  redgres_tls_trace_try "${what}" "${FAIL_REASON}" "${RETRY_AFTER}"
  printf 'The %s of the certificate failed (%s). See /var/log/letsencrypt/letsencrypt.log.\n' "${what}" "${FAIL_REASON}" >&2
  return 1
}

# ARGS: PORT CHAIN. Whether the port shows an older certificate for the same name. One
# that the owner put there himself is left alone.
redgres_tls_shows_older() {
  local served life new fits
  redgres_tls_live || [[ -n "${REDGRES_TLS_SERVED_DIR:-}" ]] || return 1
  redgres_tls_runs "$1" || return 1
  served="$(redgres_tls_served "$1")"
  [[ -n "${served}" ]] || return 1
  fits="$("${OPENSSL}" x509 -noout -checkhost "$(redgres_tls_first_name "$2")" <<<"${served}" 2>/dev/null)" || true
  [[ "${fits}" == *'does match'* ]] || return 1
  life="$(redgres_tls_life <<<"${served}")" && new="$(redgres_tls_life <"$2")" || return 1
  [[ "${life#* }" -lt "${new#* }" ]]
}

redgres_tls_first_name() {
  "${OPENSSL}" x509 -in "$1" -noout -ext subjectAltName 2>/dev/null | /usr/bin/sed -n 's/^[^:]*DNS:\([a-z0-9.-]*\).*/\1/p' | /usr/bin/head -n1
}

# Whether the console has another Cloudflare token than certbot: the request that came with
# it was never taken, or was withdrawn.
redgres_tls_token_waits() {
  local copy="${RESULT%/*}/certbot-dns.ini" theirs
  [[ -f "${copy}" ]] || return 1
  theirs="$(redgres_read_file "${CREDS}" | /usr/bin/tr -d '\000')" || return 1
  [[ -n "${theirs}" && "${theirs}" != "$(/usr/bin/cat -- "${copy}")" ]]
}

# ARGS: NAME. A trial at the test server of Let's Encrypt does everything that a renewal
# does, and changes nothing.
redgres_tls_try_token() {
  redgres_tls_certbot_renew trial "$1" --dry-run || true
  # What kept a renewal waiting was perhaps the old token.
  TRACE[renewal_at]=""
}

# ARGS: [again]. Looks after the certificate that is there: renews it when certbot's own
# timer did not, and brings it to both services when they do not show it. With "again"
# it does both now, whatever it did before.
redgres_tls_look_after() {
  local how="${1:-}" lineage name life from until now force=() copy=0
  # Without a certificate or, after a disconnect, without a token there is nothing to do.
  if ! lineage="$(redgres_tls_recorded_lineage)" || { redgres_tls_live && [[ ! -f "${RESULT%/*}/certbot-dns.ini" ]]; }; then
    rm -f -- "${RENEWAL}"
    return 0
  fi
  name="${lineage##*/}"
  redgres_tls_trace_read
  if redgres_tls_token_waits; then
    if redgres_tls_snapshot_credentials 2>/dev/null; then
      printf 'The console has a new Cloudflare token. It is taken over and tried.\n'
      redgres_tls_try_token "${name}"
    else
      printf 'The Cloudflare token of the console is not one, so the one of before stays.\n' >&2
    fi
  fi
  life="$(redgres_tls_life <"${lineage}/fullchain.pem")" || return 1
  from="${life% *}" until="${life#* }" now="$(/usr/bin/date -u '+%s')"
  # certbot renews when 30 days are left, or a third of the lifetime. After 5 more days it
  # is time to help: 25 of 90 days. The console warns from 21 of 90 on.
  if [[ $(((until - now) * 18)) -lt $(((until - from) * 5)) ]]; then
    force=(--force-renewal)
  elif [[ "${how}" != again ]]; then
    TRACE[renewal_failed]="" TRACE[renewal_retry_after]=""
  fi
  if [[ "${how}" == again ]] ||
    [[ "${#force[@]}" -gt 0 && $((now - $(redgres_tls_epoch "${TRACE[renewal_at]:-}"))) -ge 72000 ]]; then
    if [[ "$(redgres_tls_epoch "${TRACE[renewal_retry_after]:-}")" -gt "${now}" ]]; then
      : # Let's Encrypt said how long to wait.
    elif redgres_tls_certbot_renew renewal "${name}" "${force[@]}"; then
      life="$(redgres_tls_life <"${lineage}/fullchain.pem")" || return 1
      # A new one says more than a trial that failed before it.
      [[ "${life#* }" -le "${until}" ]] || TRACE[trial_at]="" TRACE[trial_failed]="" TRACE[trial_retry_after]=""
      until="${life#* }"
      printf 'The certificate is valid until %s.\n' "$(/usr/bin/date -u -d "@${until}" '+%Y-%m-%d')"
    fi
  fi
  # With time left certbot renews nothing. What the owner asks about then is the trial.
  if [[ "${how}" == again && -n "${TRACE[trial_failed]:-}" && -z "${TRACE[renewal_failed]:-}" &&
    "$(redgres_tls_epoch "${TRACE[trial_retry_after]:-}")" -le "${now}" ]]; then
    redgres_tls_certbot_renew trial "${name}" --dry-run || true
  fi
  if [[ "${how}" == again ]] || ! redgres_same_file "${lineage}/fullchain.pem" "${CERT_DIR}/fullchain.pem" ||
    { [[ "${TLS_PGBOUNCER}" == "1" ]] && redgres_tls_shows_older 6432 "${lineage}/fullchain.pem"; } ||
    { [[ -n "${TLS_POSTGRES_CLUSTER}" ]] && redgres_tls_shows_older 5432 "${lineage}/fullchain.pem"; }; then
    copy=1
  fi
  TRACE[copy_failed]=""
  if [[ "${copy}" -eq 1 ]]; then
    if redgres_tls_copy_certs "${lineage}"; then
      printf 'The certificate is in use in PostgreSQL and PgBouncer.\n'
    else
      TRACE[copy_failed]="${COPY_FAILED:-files}"
      printf 'The certificate could not be brought to the services (%s). The next look tries again.\n' "${TRACE[copy_failed]}" >&2
    fi
  fi
  TRACE[until]="$(/usr/bin/date -u -d "@${until}" '+%Y-%m-%dT%H:%M:%SZ')"
  redgres_tls_trace_write
}

# The console has stored a new Cloudflare token and waits for how it goes.
redgres_tls_new_token() {
  local lineage
  redgres_tls_snapshot_credentials || fail credentials
  if lineage="$(redgres_tls_recorded_lineage)"; then
    redgres_tls_trace_read
    redgres_tls_try_token "${lineage##*/}"
  else
    TRACE=()
  fi
  redgres_tls_trace_write || fail dependency
  redgres_tls_look_after || true
  [[ -f "${RENEWAL}" ]] || redgres_tls_trace_write || fail dependency
}

# A certificate was made or found: what the last look said about another one is over, and
# the console can wait for the answer.
redgres_tls_answer() {
  rm -f -- "${RENEWAL}"
  redgres_tls_look_after || true
  [[ -z "${ANSWER}" || -f "${RENEWAL}" ]] || redgres_tls_trace_write || true
}

# ARGS: REASON [RETRY_AFTER]. Tells the console that its request failed, and ends the request.
redgres_tls_refuse() {
  local reason="${1:-dependency}" retry_after="${2:-}" failed_host
  local lines=('failed' "reason=${reason}")
  for failed_host in "${hosts[@]}"; do
    lines+=("host=${failed_host}")
  done
  if [[ -n "${retry_after}" ]]; then
    lines+=("retry_after=${retry_after}")
  fi
  if [[ -n "${ANSWER}" ]]; then
    # The certificate of before is still there and in use, so only the try failed.
    redgres_tls_trace_read
    if [[ "${action}" == new_token ]]; then
      redgres_tls_trace_try trial "${reason}"
    else
      redgres_tls_trace_try renewal "${reason}" "${retry_after}"
    fi
    redgres_tls_trace_write || true
  else
    redgres_tls_publish_result "${lines[@]}" || true
  fi
  rm -f "${ACTIVE_REQUEST}"
}

fail() {
  redgres_tls_refuse "$@" || true
  exit 1
}

# Without a request, the timer or certbot started this. PathChanged does it, too, when a
# request goes away.
if redgres_tls_active_trusted; then
  : # Resume a root-owned claim left by a killed/interrupted previous run.
elif [[ -f "${REQUEST}" && ! -L "${REQUEST}" ]]; then
  if ! redgres_tls_claim_request; then
    redgres_tls_publish_result 'failed' 'reason=dependency' || true
    redgres_tls_drop_request || STUCK=1
    exit 0
  fi
else
  redgres_tls_drop_request || STUCK=1
  # Not one that this job wrote.
  rm -f -- "${ACTIVE_REQUEST}" 2>/dev/null || true
  if ! redgres_tls_load_targets; then
    printf '%s\n' "${TARGETS_FILE} is not what the installer wrote, so the certificate was left alone." >&2
    exit 1
  fi
  redgres_tls_look_after
  exit
fi
CLAIMED=1
redgres_tls_active_trusted || fail dependency
[[ "$(/usr/bin/stat -c '%s' "${ACTIVE_REQUEST}")" -le 1024 ]] || fail dependency
if [[ "$(/usr/bin/cat "${ACTIVE_REQUEST}")" == "cleanup_domain_tls" ]]; then
  if redgres_tls_cleanup_domain && redgres_tls_publish_cleanup_result cleaned; then
    exit 0
  fi
  redgres_tls_publish_cleanup_result failed || true
  rm -f -- "${ACTIVE_REQUEST}"
  exit 1
fi

mapfile -t hosts < <(/usr/bin/tr -d '\r' <"${ACTIVE_REQUEST}" | /usr/bin/awk 'NF && $0 !~ /^#/')
if [[ "${hosts[0]:-}" == renew || "${hosts[0]:-}" == new_token ]]; then
  action="${hosts[0]}"
  [[ "${hosts[1]:-}" =~ ^[0-9a-f]{32}$ ]] || { hosts=(); fail dependency; }
  ANSWER="${hosts[1]}"
  hosts=("${hosts[@]:2}")
fi
redgres_tls_load_targets || fail dependency
if [[ "${action}" == new_token ]]; then
  [[ "${#hosts[@]}" -eq 0 ]] || fail dependency
  redgres_tls_new_token
  rm -f "${ACTIVE_REQUEST}"
  exit 0
fi
[[ "${#hosts[@]}" -eq 2 ]] || fail dependency
primary=""
args=()
for i in "${!hosts[@]}"; do
  host="${hosts[$i]}"
  host="$(printf '%s' "${host}" | /usr/bin/tr '[:upper:]' '[:lower:]')"
  redgres_tls_valid_hostname "${host}" || fail
  hosts[$i]="${host}"
  [[ -n "${primary}" ]] || primary="${host}"
  args+=(-d "${host}")
done
[[ "${hosts[0]}" != "${hosts[1]}" ]] || fail dependency

[[ -f "${CREDS}" && ! -L "${CREDS}" ]] || fail credentials
redgres_tls_snapshot_credentials || fail credentials

# The certificate that is in use, renewed under its own name.
if [[ "${action}" == renew ]] && lineage="$(redgres_tls_recorded_lineage)" &&
  redgres_tls_exact_sans "${lineage}/fullchain.pem" "${hosts[@]}"; then
  redgres_tls_look_after again || fail dependency
  rm -f "${ACTIVE_REQUEST}"
  exit 0
fi

if redgres_tls_find_existing "${primary}" "${hosts[@]}"; then
  redgres_tls_copy_certs "${MATCHED_LIVE}" || fail dependency
  redgres_tls_record_lineage "${MATCHED_LIVE}" || fail dependency
  printf 'TLS certificate already valid for %s hostname(s); copied without a new ACME order.\n' "${#hosts[@]}"
  redgres_tls_publish_issued || fail dependency
  redgres_tls_answer
  rm -f "${ACTIVE_REQUEST}"
  exit 0
fi

if redgres_tls_rate_limit_active; then
  fail rate_limited "${RETRY_AFTER}"
fi

redgres_tls_certbot_output || fail dependency
cert_name="${MATCHED_RENEWAL_NAME:-${primary}}"
if ! "${CERTBOT}" certonly \
  --non-interactive \
  --agree-tos \
  --register-unsafely-without-email \
  --dns-cloudflare \
  --dns-cloudflare-credentials "${CERTBOT_CREDS}" \
  --dns-cloudflare-propagation-seconds 60 \
  --cert-name "${cert_name}" \
  --keep-until-expiring \
  "${args[@]}" >"${certbot_output}" 2>&1; then
  redgres_tls_classify_certbot_failure "${certbot_output}"
  printf 'TLS issuance failed (%s).\n' "${FAIL_REASON}" >&2
  if [[ -n "${RETRY_AFTER}" ]]; then
    printf 'Retry after %s.\n' "${RETRY_AFTER}" >&2
  fi
  printf '%s\n' 'See /var/log/letsencrypt/letsencrypt.log for Certbot diagnostics.' >&2
  fail "${FAIL_REASON}" "${RETRY_AFTER}"
fi
printf 'TLS certificate issued for %s hostname(s).\n' "${#hosts[@]}"

redgres_tls_find_existing "${primary}" "${hosts[@]}" || fail dependency
redgres_tls_copy_certs "${MATCHED_LIVE}" || fail dependency
redgres_tls_record_lineage "${MATCHED_LIVE}" || fail dependency
redgres_tls_publish_issued || fail dependency
redgres_tls_answer
rm -f "${ACTIVE_REQUEST}"
exit 0
