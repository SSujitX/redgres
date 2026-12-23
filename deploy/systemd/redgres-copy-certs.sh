#!/bin/bash
# certbot renew deploy hook. Copies the renewed lineage onto PostgreSQL and reloads.
# Never prints private keys or the Cloudflare credentials file.
set -euo pipefail
umask 077
PATH=/usr/sbin:/usr/bin:/sbin:/bin

LINEAGE="${RENEWED_LINEAGE:-}"
[[ -n "${LINEAGE}" && -f "${LINEAGE}/fullchain.pem" && -f "${LINEAGE}/privkey.pem" ]] || exit 0

CERT_DIR="${REDGRES_TLS_CERT_DIR:-/etc/ssl/redgres}"
PGBOUNCER_INI="${REDGRES_PGBOUNCER_INI:-/etc/pgbouncer/pgbouncer.ini}"
TARGETS_FILE="${REDGRES_TLS_TARGETS_FILE:-/etc/redgres/tls-targets}"
LINEAGE_STATE="${REDGRES_TLS_LINEAGE_FILE:-/etc/redgres/tls-lineage}"
POSTGRES_ROOT="${REDGRES_POSTGRES_CONFIG_ROOT:-/etc/postgresql}"
OPENSSL="${REDGRES_OPENSSL_BIN:-openssl}"
TLS_POSTGRES_CLUSTER=""
TLS_PGBOUNCER=0
TLS_PGBOUNCER_USER=""

[[ -f "${LINEAGE_STATE}" && ! -L "${LINEAGE_STATE}" ]] || exit 0
if [[ "${LINEAGE_STATE}" == "/etc/redgres/tls-lineage" ]]; then
  [[ "$(/usr/bin/stat -c '%U:%G:%a' "${LINEAGE_STATE}")" == "root:root:600" ]] || exit 1
fi
EXPECTED_LINEAGE="$(/usr/bin/head -n1 "${LINEAGE_STATE}")"
[[ -n "${EXPECTED_LINEAGE}" && "${LINEAGE}" == "${EXPECTED_LINEAGE}" ]] || exit 0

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

redgres_tls_load_targets
if [[ "${TLS_PGBOUNCER}" == "1" ]]; then
  [[ -d /etc/pgbouncer && -f "${PGBOUNCER_INI}" && ! -L "${PGBOUNCER_INI}" ]] || exit 1
fi
/usr/bin/mkdir -p "${CERT_DIR}"
/usr/bin/chmod 0755 "${CERT_DIR}"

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
TLS_TXN_COMMITTED=0
TLS_TXN_DESTS=()
TLS_TXN_BACKUPS=()
TLS_TXN_KINDS=()

redgres_tls_txn_backup() {
  local dest="$1" index backup kind='' fail_after=0
  [[ ! -L "${dest}" ]] || return 1
  index="${#TLS_TXN_DESTS[@]}"
  backup="${TLS_TXN_DIR}/${index}"
  if [[ "${TARGETS_FILE}" != "/etc/redgres/tls-targets" ]]; then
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

# Debian has a program for its clusters; on AlmaLinux each version has its unit. A host
# without either has nothing to reload. ARGS: MAJOR CLUSTER
redgres_tls_reload_postgres() {
  if command -v pg_ctlcluster >/dev/null 2>&1; then
    pg_ctlcluster "$1" "$2" reload >/dev/null 2>&1
  elif command -v systemctl >/dev/null 2>&1 && systemctl cat "postgresql-$1.service" >/dev/null 2>&1; then
    systemctl reload "postgresql-$1.service" >/dev/null 2>&1
  fi
}

redgres_tls_txn_exit() {
  local rc=$? version cluster
  if [[ "${TLS_TXN_COMMITTED}" -ne 1 && -n "${TLS_TXN_DIR}" ]]; then
    redgres_tls_txn_restore
    if [[ "${TLS_PGBOUNCER}" == "1" ]] && command -v systemctl >/dev/null 2>&1 && systemctl is-active --quiet pgbouncer; then
      systemctl reload pgbouncer >/dev/null 2>&1 || true
    fi
    if [[ -n "${TLS_POSTGRES_CLUSTER}" ]]; then
      version="${TLS_POSTGRES_CLUSTER%%/*}"
      cluster="${TLS_POSTGRES_CLUSTER#*/}"
      redgres_tls_reload_postgres "${version}" "${cluster}" || true
    fi
  fi
  [[ -z "${TLS_TXN_DIR}" ]] || rm -rf -- "${TLS_TXN_DIR}"
  return "${rc}"
}

redgres_tls_pair_matches() {
  local cert_hash key_hash
  cert_hash="$("${OPENSSL}" x509 -in "${LINEAGE}/fullchain.pem" -pubkey -noout 2>/dev/null | "${OPENSSL}" pkey -pubin -outform DER 2>/dev/null | /usr/bin/sha256sum)" || return 1
  key_hash="$("${OPENSSL}" pkey -in "${LINEAGE}/privkey.pem" -pubout -outform DER 2>/dev/null | /usr/bin/sha256sum)" || return 1
  [[ -n "${cert_hash}" && "${cert_hash}" == "${key_hash}" ]]
}

redgres_tls_verify_served_pair() {
  local port="$1" served expected_fp served_fp
  [[ "${TARGETS_FILE}" == "/etc/redgres/tls-targets" ]] || return 0
  served="$(/usr/bin/mktemp "${CERT_DIR}/.served-cert.XXXXXX")" || return 1
  if ! /usr/bin/timeout 15 "${OPENSSL}" s_client -starttls postgres -connect "127.0.0.1:${port}" -showcerts </dev/null 2>/dev/null |
      /usr/bin/awk '/-----BEGIN CERTIFICATE-----/ {capture=1} capture {print} /-----END CERTIFICATE-----/ {exit}' >"${served}"; then
    rm -f -- "${served}"
    return 1
  fi
  [[ -s "${served}" ]] || { rm -f -- "${served}"; return 1; }
  expected_fp="$("${OPENSSL}" x509 -in "${LINEAGE}/fullchain.pem" -noout -sha256 -fingerprint 2>/dev/null)" || { rm -f -- "${served}"; return 1; }
  served_fp="$("${OPENSSL}" x509 -in "${served}" -noout -sha256 -fingerprint 2>/dev/null)" || { rm -f -- "${served}"; return 1; }
  rm -f -- "${served}"
  [[ -n "${expected_fp}" && "${expected_fp}" == "${served_fp}" ]]
}

redgres_tls_install_pair() {
  local src_chain="$1" src_key="$2" dest_chain="$3" dest_key="$4" chain_mode="$5" key_mode="$6" owner="${7:-}"
  redgres_tls_txn_backup "${dest_chain}"
  redgres_tls_txn_backup "${dest_key}"
  redgres_tls_atomic_install "${src_chain}" "${dest_chain}" "${chain_mode}" "${owner}"
  redgres_tls_atomic_install "${src_key}" "${dest_key}" "${key_mode}" "${owner}"
}

redgres_tls_pair_matches
# redgres access apply changes the same files and holds this lock meanwhile.
if [[ "${TARGETS_FILE}" == "/etc/redgres/tls-targets" ]]; then
  /usr/bin/mkdir -p -m 0700 /run/redgres-access
  exec 9>/run/redgres-access/lock
  /usr/bin/flock -w 1200 9
fi
TLS_TXN_DIR="$(/usr/bin/mktemp -d "${CERT_DIR}/.renew-copy.XXXXXX")"
trap redgres_tls_txn_exit EXIT

redgres_tls_install_pair "${LINEAGE}/fullchain.pem" "${LINEAGE}/privkey.pem" "${CERT_DIR}/fullchain.pem" "${CERT_DIR}/privkey.pem" 0644 0640

redgres_tls_install_owned() {
  local user="$1" dest_dir="$2"
  redgres_tls_install_pair "${CERT_DIR}/fullchain.pem" "${CERT_DIR}/privkey.pem" "${dest_dir}/redgres-fullchain.pem" "${dest_dir}/redgres-privkey.pem" 0644 0600 "${user}"
  redgres_tls_readable_as "${user}" "${dest_dir}/redgres-privkey.pem"
}

pgb_chain="${CERT_DIR}/fullchain.pem"
pgb_key="${CERT_DIR}/privkey.pem"
if [[ "${TLS_PGBOUNCER}" == "1" && -d /etc/pgbouncer ]]; then
  pgb_user="${TLS_PGBOUNCER_USER}"
  if /usr/bin/getent passwd "${pgb_user}" >/dev/null 2>&1; then
    redgres_tls_install_owned "${pgb_user}" /etc/pgbouncer
    pgb_chain=/etc/pgbouncer/redgres-fullchain.pem
    pgb_key=/etc/pgbouncer/redgres-privkey.pem
  fi
fi
if [[ "${TLS_PGBOUNCER}" == "1" && -f "${PGBOUNCER_INI}" && ! -L "${PGBOUNCER_INI}" ]]; then
  redgres_tls_txn_backup "${PGBOUNCER_INI}"
  old=$((${#TLS_TXN_DESTS[@]} - 1))
  grep -q '^client_tls_cert_file[[:space:]]*=' "${TLS_TXN_BACKUPS[$old]}" || exit 1
  grep -q '^client_tls_key_file[[:space:]]*=' "${TLS_TXN_BACKUPS[$old]}" || exit 1
  /usr/bin/awk -v c="${pgb_chain}" -v k="${pgb_key}" '
    /^client_tls_cert_file[[:space:]]*=/ { print "client_tls_cert_file = " c; next }
    /^client_tls_key_file[[:space:]]*=/ { print "client_tls_key_file = " k; next }
    { print }
  ' "${TLS_TXN_BACKUPS[$old]}" | redgres_tls_replace "${old}"
  if command -v systemctl >/dev/null 2>&1 && systemctl is-active --quiet pgbouncer; then
    if ! systemctl reload pgbouncer >/dev/null 2>&1; then
      exit 1
    fi
  fi
  redgres_tls_verify_served_pair 6432
fi

if [[ -n "${TLS_POSTGRES_CLUSTER}" ]]; then
  version="${TLS_POSTGRES_CLUSTER%%/*}"
  cluster="${TLS_POSTGRES_CLUSTER#*/}"
  maindir="${POSTGRES_ROOT}/${version}/${cluster}"
  [[ -f "${maindir}/conf.d/redgres-ssl.conf" && ! -L "${maindir}/conf.d/redgres-ssl.conf" ]] || exit 1
  pg_chain="${CERT_DIR}/fullchain.pem"
  pg_key="${CERT_DIR}/privkey.pem"
  if /usr/bin/getent passwd postgres >/dev/null 2>&1; then
    redgres_tls_install_owned postgres "${maindir}"
    pg_chain="${maindir}/redgres-fullchain.pem"
    pg_key="${maindir}/redgres-privkey.pem"
  fi
  snippet="${maindir}/conf.d/redgres-ssl.conf"
  redgres_tls_txn_backup "${snippet}"
  printf '%s\n' "ssl = on" "ssl_cert_file = '${pg_chain}'" "ssl_key_file = '${pg_key}'" |
    redgres_tls_replace "$((${#TLS_TXN_DESTS[@]} - 1))"
  redgres_tls_reload_postgres "${version}" "${cluster}" || exit 1
  redgres_tls_verify_served_pair 5432
fi
TLS_TXN_COMMITTED=1
exit 0
