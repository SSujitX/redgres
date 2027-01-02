#!/usr/bin/env bash
# Live fresh-install mutation (OPS-001 Partial). Existing modes stay exit 2.
# What differs between the systems stands in platform.sh.
# Does not source operator --config. Does not print secrets. Updates the system only when
# the owner agreed, and never to another release of it.
# The libraries share variables, which this check cannot see in one file.
# shellcheck disable=SC2034,SC2154
set -euo pipefail

redgres_require_root() {
  [[ "${EUID}" -eq 0 ]] || redgres_die 'live install requires root'
}

redgres_require_amd64() {
  local arch
  arch="$(redgres_os_architecture)" || redgres_die 'the architecture of this system is unknown'
  [[ "${arch}" == "amd64" || "${arch}" == "x86_64" ]] || redgres_die "unsupported architecture ${arch}"
  REDGRES_OS_ARCH="${arch}"
}

redgres_find_ss() {
  local candidate
  for candidate in /usr/bin/ss /usr/sbin/ss /bin/ss; do
    [[ -x "${candidate}" && -f "${candidate}" && ! -L "${candidate}" ]] || continue
    printf '%s' "${candidate}"
    return 0
  done
  return 1
}

redgres_port_used() {
  local port="$1"
  local ss_bin listeners
  ss_bin="$(redgres_find_ss)" || redgres_die 'ss is unavailable'
  listeners="$("${ss_bin}" -H -lnt)" || redgres_die 'ss failed'
  printf '%s\n' "${listeners}" | /usr/bin/awk -v port="${port}" 'BEGIN { found=0 } $4 ~ (":" port "$") { found=1 } END { exit found ? 0 : 1 }'
}

redgres_port_free() {
  if redgres_port_used "$1"; then
    redgres_die "port $1 is already in use"
  fi
}

# On a resumed install a port may already be held by the part that finished.
redgres_live_preflight_ports() {
  local resume="${REDGRES_INSTALL_RESUME:-0}"
  if [[ "${resume}" -ne 1 ]] || ! redgres_journal_get cluster_state >/dev/null; then
    redgres_port_free 5432
  fi
  if [[ "${resume}" -ne 1 ]] || ! redgres_journal_started redis; then
    redgres_port_free 6380
  fi
  # The pgbouncer package starts its service as soon as it is installed.
  if [[ "${pgbouncer_mode}" == "fresh" ]] && { [[ "${resume}" -ne 1 ]] || ! redgres_journal_started packages; }; then
    redgres_port_free 6432
  fi
}

# As up to 1.5.1. redgres_pgbouncer_fit (limits.sh) brings the limits into it, here and on
# a server that has this file.
redgres_pgbouncer_ini() { # USERLIST [OPEN]
  local userlist="${1:-${REDGRES_PGBOUNCER_USERLIST:-/etc/pgbouncer/userlist.txt}}"
  local listen='127.0.0.1' auth='scram-sha-256'
  # Exactly the lines of internal/accessjob, which manages no others.
  if [[ "${2:-0}" -eq 1 ]]; then
    listen='*'
    auth=$'hba\nauth_hba_file = /etc/pgbouncer/redgres-hba.conf'
  fi
  # server_login_retry: without it every short outage of PostgreSQL is one of 15 seconds
  # for applications, because PgBouncer keeps a failed login that long.
  cat <<EOF
[databases]
* = host=127.0.0.1 port=5432

[pgbouncer]
logfile = /var/log/postgresql/pgbouncer.log
pidfile = $(redgres_pgbouncer_run_dir)/pgbouncer.pid
unix_socket_dir = $(redgres_pgbouncer_run_dir)
listen_addr = ${listen}
listen_port = 6432
auth_type = ${auth}
auth_file = ${userlist}
auth_user = redgres_admin
auth_dbname = postgres
auth_query = SELECT usename, passwd FROM pgbouncer.user_search(\$1)
admin_users = redgres_admin
pool_mode = transaction
max_client_conn = 200
default_pool_size = 20
ignore_startup_parameters = extra_float_digits
server_login_retry = 1
server_tls_sslmode = require
client_tls_sslmode = require
client_tls_cert_file = $(redgres_snakeoil_cert)
client_tls_key_file = $(redgres_snakeoil_key)
EOF
}

redgres_pgbouncer_userlist_line() {
  local user="$1" pass="$2"
  pass="${pass//\\/\\\\}"
  pass="${pass//\"/\\\"}"
  printf '"%s" "%s"\n' "${user}" "${pass}"
}

redgres_pgbouncer_auth_sql() {
  cat <<'EOSQL'
CREATE SCHEMA IF NOT EXISTS pgbouncer;
REVOKE ALL ON SCHEMA pgbouncer FROM PUBLIC;
GRANT USAGE ON SCHEMA pgbouncer TO redgres_admin;
CREATE OR REPLACE FUNCTION pgbouncer.user_search(uname text)
RETURNS TABLE(usename name, passwd text)
LANGUAGE sql
SECURITY DEFINER
SET search_path = pg_catalog, pg_temp
AS $$
  SELECT usename, passwd FROM pg_catalog.pg_shadow WHERE usename = uname;
$$;
REVOKE ALL ON FUNCTION pgbouncer.user_search(text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION pgbouncer.user_search(text) TO redgres_admin;
EOSQL
}

redgres_apply_pgbouncer_auth_sql() {
  local log
  log="$(/usr/bin/mktemp "${REDGRES_RUN_DIR:-/tmp}/redgres-cmd.XXXXXX")" || return 1
  # shellcheck disable=SC2064
  trap "rm -f $(printf '%q' "${log}")" RETURN
  if /usr/sbin/runuser -u postgres -- /usr/bin/env PGOPTIONS='-c search_path=pg_catalog' /usr/bin/psql -q -d postgres -v ON_ERROR_STOP=1 >"${log}" 2>&1 <<EOSQL
$(redgres_pgbouncer_auth_sql)
EOSQL
  then
    /usr/bin/rm -f "${log}"
    return 0
  fi
  redgres_file_failed "${log}"
  /usr/bin/rm -f "${log}"
  return 1
}

redgres_pgbouncer_health() {
  local i=0
  while ! redgres_pg_isready -h 127.0.0.1 -p 6432 >/dev/null 2>&1; do
    i=$((i + 1))
    (( i < 30 )) || redgres_die 'pgbouncer did not become ready on 127.0.0.1:6432'
    /usr/bin/sleep 1
  done
}

redgres_configure_fresh_pgbouncer() {
  local ini userlist passfile pass account owner=root open=0 text
  [[ "${pgbouncer_mode}" == "fresh" ]] || return 0
  ini="${REDGRES_PGBOUNCER_INI:-/etc/pgbouncer/pgbouncer.ini}"
  userlist="${REDGRES_PGBOUNCER_USERLIST:-/etc/pgbouncer/userlist.txt}"
  passfile="${REDGRES_POSTGRES_PASSFILE:-/etc/redgres/postgres.pass}"
  [[ -f "${passfile}" && ! -L "${passfile}" ]] || redgres_die 'postgres passfile is not trusted'
  pass="$(/usr/bin/cat "${passfile}")"
  [[ -n "${pass}" ]] || redgres_die 'postgres passfile is empty'
  if [[ "${REDGRES_PGBOUNCER_SKIP_HOST:-}" != "1" ]]; then
    redgres_apply_pgbouncer_auth_sql
  fi
  /usr/bin/mkdir -p "$(/usr/bin/dirname "${ini}")" "$(/usr/bin/dirname "${userlist}")"
  # Open like PostgreSQL, for the reason at redgres_write_postgres_listen.
  if redgres_file_has_line "${ini}" 'auth_hba_file = /etc/pgbouncer/redgres-hba.conf'; then
    open=1
  fi
  account="$(redgres_pgbouncer_account)"
  if /usr/bin/getent passwd "${account}" >/dev/null; then
    owner="${account}:${account}"
  fi
  text="$(redgres_pgbouncer_ini "${userlist}" "${open}")"
  # One from an earlier run can have settings of the owner in it, and the certificate of a domain.
  if redgres_file_has_line "${ini}" 'auth_user = redgres_admin'; then
    text="$(redgres_read_file "${ini}" | redgres_pgbouncer_complete "${text}")"
  fi
  redgres_pgbouncer_fit "$(redgres_postgres_connections)" <<<"${text}" | redgres_write_file "${ini}" 644 "${owner}"
  redgres_pgbouncer_userlist_line redgres_admin "${pass}" | redgres_write_file "${userlist}" 600 "${owner}"
  if [[ "${REDGRES_PGBOUNCER_SKIP_HOST:-}" != "1" ]]; then
    redgres_prepare_pgbouncer_log || redgres_die 'the log of PgBouncer could not be made'
    /usr/sbin/usermod -aG ssl-cert postgres
    if /usr/bin/getent passwd pgbouncer >/dev/null; then
      /usr/sbin/usermod -aG ssl-cert pgbouncer
    fi
    redgres_pgbouncer_room && /usr/bin/systemctl daemon-reload || redgres_die 'the limits of PgBouncer could not be set'
    redgres_run_quiet 'pgbouncer enable' /usr/bin/systemctl enable pgbouncer || redgres_die 'pgbouncer enable failed'
    redgres_run_quiet 'pgbouncer restart' /usr/bin/systemctl restart pgbouncer || redgres_die 'pgbouncer restart failed'
    redgres_pgbouncer_health
    redgres_pgbouncer_lookup "${ini}"
  fi
  redgres_pgbouncer_listen=1
  redgres_log 'pgbouncer ready on 127.0.0.1:6432 (password not logged)'
}

redgres_pg_lsclusters() {
  if redgres_is_rhel; then
    redgres_rhel_lsclusters
    return $?
  fi
  [[ -x /usr/bin/pg_lsclusters ]] || return 0
  /usr/bin/pg_lsclusters -h
}

# Every cluster on this host as VERSION/NAME, including ones whose
# configuration or data directory is all that is left.
redgres_postgres_clusters() {
  local root="${REDGRES_PG_ROOT:-}" path
  {
    redgres_pg_lsclusters | /usr/bin/awk 'NF >= 2 { print $1 "/" $2 }'
    for path in "${root}"/etc/postgresql/*/*/postgresql.conf "${root}"/var/lib/postgresql/*/*/PG_VERSION; do
      [[ -e "${path}" ]] || continue
      path="${path%/*}"
      printf '%s/%s\n' "$(/usr/bin/basename "${path%/*}")" "${path##*/}"
    done
  } | LC_ALL=C /usr/bin/sort -u
}

# A cluster is ours only when this host's journal says this installer started
# creating it. Any other cluster stops the install before the first change.
redgres_refuse_foreign_postgres() {
  local own="${postgres_version}/main" created='' cluster version
  if [[ "${REDGRES_INSTALL_RESUME:-0}" -eq 1 ]]; then
    created="$(redgres_journal_get cluster_state || true)"
  fi
  while IFS= read -r cluster; do
    [[ -n "${cluster}" ]] || continue
    [[ "${cluster}" == "${own}" && -n "${created}" ]] ||
      redgres_die "refusing fresh-postgres: this host already has PostgreSQL cluster ${cluster}, which this installer did not create"
  done < <(redgres_postgres_clusters)
  # Before the owner was asked it can become any of them.
  for version in ${postgres_version:-19 18 17}; do
    if [[ -z "${created}" ]] && redgres_postgres_datadir_used "${version}"; then
      redgres_die "refusing fresh-postgres: $(redgres_postgres_datadir "${version}") already exists"
    fi
  done
}

redgres_refuse_foreign_pgbouncer() {
  [[ "${pgbouncer_mode}" == "fresh" ]] || return 0
  if [[ "${REDGRES_INSTALL_RESUME:-0}" -eq 1 ]] && redgres_journal_started packages; then
    return 0
  fi
  if redgres_package_installed pgbouncer; then
    redgres_die 'refusing --pgbouncer-mode fresh: pgbouncer is already installed and its configuration would be overwritten (use --pgbouncer-mode disabled)'
  fi
}

# Uninstall purges the PostgreSQL packages only when this installer brought them.
redgres_record_postgres_packages() {
  local origin='installed' pkg
  if redgres_manifest_get postgres_packages >/dev/null; then
    return 0
  fi
  # Not through `head`: it can end the pipe early, and with it the installation.
  pkg="$(redgres_postgres_packages "${postgres_version}")"
  pkg="${pkg%%$'\n'*}"
  if redgres_package_installed "${pkg}" || redgres_package_installed postgresql-common; then
    origin='preexisting'
  fi
  redgres_manifest_set postgres_packages "${origin}"
}

# Uninstall removes only a repository that this installer added. ARGS: RECORD FILE
redgres_record_repository() {
  local origin='installed'
  if redgres_manifest_get "$1" >/dev/null; then
    return 0
  fi
  [[ ! -e "$2" ]] || origin='preexisting'
  redgres_manifest_set "$1" "${origin}"
}

# Must run before anything of ours is installed. A host installed before this
# record existed has no entry; uninstall then looks for other tunnel units.
redgres_record_cloudflared_package() {
  local origin='installed'
  if redgres_manifest_get cloudflared_package >/dev/null; then
    return 0
  fi
  if redgres_package_installed cloudflared; then
    origin='preexisting'
  fi
  redgres_manifest_set cloudflared_package "${origin}"
}

redgres_docker_binary_present() {
  local dir name
  for dir in /usr/bin /usr/local/bin /snap/bin; do
    for name in docker dockerd; do
      [[ ! -e "${dir}/${name}" ]] || return 0
    done
  done
  return 1
}

redgres_docker_service_exists() {
  /usr/bin/systemctl cat docker.service >/dev/null 2>&1
}

# Installing one engine makes the package manager remove another and stops every container on the
# host. Decides before the first change which engine is used.
# Sets REDGRES_DOCKER_ENGINE: installed (by this installer) or preexisting.
redgres_docker_preflight() {
  local pkg found='' ours=' '
  REDGRES_DOCKER_ENGINE='installed'
  # What an interrupted run of ours brought is not a foreign engine.
  if [[ "$(redgres_manifest_get docker_engine || true)" == 'installed' ]]; then
    ours=" $(redgres_docker_packages | /usr/bin/tr '\n' ' ')"
  fi
  for pkg in docker-ce docker-ce-cli docker-ee containerd.io moby-engine moby-cli moby-containerd podman-docker; do
    if [[ "${ours}" != *" ${pkg} "* ]] && redgres_package_installed "${pkg}"; then
      found="${found:+${found}, }${pkg}"
    fi
  done
  if [[ -z "${found}" ]]; then
    if redgres_package_installed docker.io; then
      [[ "$(redgres_manifest_get docker_engine || true)" == 'installed' ]] || REDGRES_DOCKER_ENGINE='preexisting'
      return 0
    fi
    # An interrupted run of ours leaves a half-installed docker.io behind.
    if [[ "$(redgres_manifest_get docker_engine || true)" == 'installed' ]] || ! redgres_docker_binary_present; then
      return 0
    fi
    found='not from a package'
  fi
  REDGRES_DOCKER_ENGINE='preexisting'
  # docker.service restarts the containers at boot; podman-docker and the snap have none.
  if redgres_docker_service_exists && redgres_docker info >/dev/null 2>&1 && redgres_docker compose version >/dev/null 2>&1; then
    # Off unless the owner turned it on. The containers could not read the folders of Redgres then.
    if redgres_is_rhel && redgres_docker info --format '{{.SecurityOptions}}' 2>/dev/null | /usr/bin/grep -q 'name=selinux'; then
      redgres_die 'the Docker engine of this host gives its containers SELinux labels ("selinux-enabled" in /etc/docker/daemon.json), which Redgres does not support. Nothing was changed'
    fi
    return 0
  fi
  redgres_die "this host already has a Docker engine (${found}) that Redgres cannot use, and installing another one would remove it and stop its containers. Nothing was changed. Make 'systemctl status docker', 'docker info', and 'docker compose version' work, or remove that engine, then run this command again"
}

redgres_install_docker_packages() {
  local pkg engine compose
  if ! redgres_manifest_get docker_engine >/dev/null; then
    redgres_manifest_set docker_engine "${REDGRES_DOCKER_ENGINE}"
  fi
  if [[ "${REDGRES_DOCKER_ENGINE}" == 'preexisting' ]] && ! redgres_package_installed docker.io; then
    redgres_log 'docker: using the engine already on this host; no Docker package is installed'
    return 0
  fi
  engine="$(redgres_docker_packages)"
  # docker.io that was here first stays, also where Redgres brings Docker's own.
  if [[ "${REDGRES_DOCKER_ENGINE}" == 'installed' || "${engine}" == docker.io* ]]; then
    redgres_enable_docker_repository || return 1
    ! redgres_is_rhel || redgres_rhel_enable_iptables || return 1
    for pkg in ${engine}; do
      redgres_package_install "${pkg}" || return 1
    done
  fi
  compose="$(redgres_docker_compose_package)"
  # The plugins of the system and of Docker own the same file.
  if ! redgres_package_installed "${compose}" && redgres_docker compose version >/dev/null 2>&1; then
    redgres_log 'docker: using the Compose plugin already on this host'
    return 0
  fi
  redgres_enable_docker_repository || return 1
  redgres_package_install "${compose}"
}

redgres_pg_createcluster() {
  if redgres_is_rhel; then
    redgres_rhel_createcluster "${postgres_version}"
    return $?
  fi
  # Without these it takes the language of the installer, which is C. The databases
  # would then have no encoding (SQL_ASCII) and count and sort bytes.
  redgres_run_quiet 'PostgreSQL cluster' /usr/bin/pg_createcluster --encoding=UTF8 --locale=C.UTF-8 --start "${postgres_version}" main
}

redgres_pg_startcluster() {
  if redgres_is_rhel; then
    redgres_rhel_startcluster "${postgres_version}"
    return $?
  fi
  redgres_run_quiet 'PostgreSQL start' /usr/bin/pg_ctlcluster "${postgres_version}" main start
}

# A cluster that this installation began to make, and on which no PostgreSQL has run yet: it was
# killed meanwhile, or the power went. Every start leaves postmaster.opts in the folder. Without
# that file nobody can have put anything into it. ARG: VERSION
redgres_postgres_half_made() {
  local dir
  [[ "$(redgres_journal_get cluster_state || true)" == creating ]] && redgres_postgres_datadir_used "$1" || return 1
  dir="$(redgres_postgres_datadir "$1")"
  [[ ! -L "${dir%/*}" && ! -L "${dir}" && ! -e "${dir}/postmaster.opts" && ! -L "${dir}/postmaster.opts" ]]
}

# ARG: VERSION. On AlmaLinux the folder itself belongs to the package.
redgres_drop_half_made_postgres() {
  local dir
  dir="$(redgres_postgres_datadir "$1")"
  if redgres_is_rhel; then
    redgres_as_postgres /usr/bin/find "${dir}" -mindepth 1 -delete
  else
    /usr/bin/rm -rf -- "${dir}" "${REDGRES_PG_ROOT:-}/etc/postgresql/$1/main"
  fi
}

# Drops nothing in which data can be: an existing cluster is reused only with journal
# evidence, and only if it starts. One that never ran is made again.
redgres_ensure_postgres_cluster() {
  local own="${postgres_version}/main" state row
  if redgres_postgres_half_made "${postgres_version}"; then
    redgres_log "the PostgreSQL ${own} cluster was not finished when the earlier run ended; it is made again"
    redgres_drop_half_made_postgres "${postgres_version}" ||
      redgres_die "the unfinished PostgreSQL ${own} cluster could not be removed. No PostgreSQL has run on it; remove it with: $(redgres_postgres_drop_command "${postgres_version}")"
  fi
  state="$(redgres_journal_get cluster_state || true)"
  row="$(redgres_pg_lsclusters | /usr/bin/awk -v v="${postgres_version}" '$1 == v && $2 == "main" { print $4; exit }')"
  if [[ -n "${row}" ]]; then
    [[ -n "${state}" ]] || redgres_die "refusing fresh-postgres: a PostgreSQL ${own} cluster already exists"
    if [[ "${row}" != online* ]]; then
      redgres_pg_startcluster || redgres_die "the PostgreSQL ${own} cluster from the interrupted install does not start. It holds no Redgres data yet; if you agree, remove it with: $(redgres_postgres_drop_command "${postgres_version}")"
    fi
    redgres_log "PostgreSQL ${own} cluster from the earlier run reused"
  else
    if redgres_postgres_datadir_used "${postgres_version}"; then
      redgres_die "$(redgres_postgres_datadir "${postgres_version}") exists without a cluster configuration; look at it and move it away before resuming"
    fi
    redgres_journal_set cluster_state creating
    redgres_manifest_set postgres_cluster "${own}"
    redgres_pg_createcluster || redgres_die 'PostgreSQL cluster create failed'
  fi
  redgres_journal_set cluster_state created
}

# Capture apt-get. Success is quiet; failure dumps a secret-safe tail.
# NEEDRESTART_SUSPEND skips the post-install process scan that floods SSH.
redgres_apt_handle_log() {
  local log="$1" rc="$2"
  if [[ "${rc}" -ne 0 ]]; then
    redgres_show_failure apt-get "${log}"
    return 1
  fi
  [[ -z "${REDGRES_LOG_FD:-}" ]] || redgres_file_to_log "${log}"
  if /usr/bin/grep -q 'NO_PUBKEY' "${log}"; then
    redgres_log 'apt update: using cached PGDG index (signature key missing)'
  fi
  return 0
}

redgres_apt_bin() {
  printf '%s' "${REDGRES_APT_GET:-/usr/bin/apt-get}"
}

# Another apt/dpkg run (unattended-upgrades right after first boot) holds a lock.
redgres_apt_log_is_locked() {
  /usr/bin/grep -Eq 'Could not get lock|Unable to acquire the dpkg frontend lock|Unable to lock' "$1"
}

# A download that did not come, or came damaged. apt keeps the good ones, and tries the others
# itself only when the connection breaks, not when the content is wrong.
redgres_apt_log_is_a_download() {
  /usr/bin/grep -Eq '^E: (Failed to fetch|Unable to fetch some archives|Some index files failed)' "$1"
}

# --force-confdef/confold: we edit createcluster.conf, so a newer
# postgresql-common would otherwise stop at a conffile prompt with no stdin.
redgres_apt_run() {
  NEEDRESTART_SUSPEND=1 NEEDRESTART_MODE=l DEBIAN_FRONTEND=noninteractive APT_LISTCHANGES_FRONTEND=none \
    "$(redgres_apt_bin)" -o Dpkg::Use-Pty=0 -o Acquire::Retries=3 \
    -o Dpkg::Options::=--force-confdef -o Dpkg::Options::=--force-confold "$@" </dev/null
}

redgres_apt_get() {
  local log rc attempt=0 again=0 note="${REDGRES_NOTE:-}" load=400
  # An update of the lists is nothing but downloads.
  [[ "$1" != update ]] || load=1000
  log="$(/usr/bin/mktemp "${REDGRES_RUN_DIR:-/tmp}/redgres-cmd.XXXXXX")" || return 1
  # shellcheck disable=SC2064
  trap "rm -f $(printf '%q' "${log}")" RETURN
  REDGRES_COMMAND_OUTPUT="${log}"
  while :; do
    rc=0
    if redgres_live; then
      if { redgres_apt_run -o APT::Status-Fd=3 "$@" 3>&1 >"${log}" 2>&1; } | redgres_apt_progress "${load}"; then
        rc=0
      else
        rc="${PIPESTATUS[0]}"
      fi
    elif [[ "${REDGRES_INSTALL_VERBOSE:-}" == '1' ]]; then
      if redgres_apt_run "$@" 2>&1 | /usr/bin/tee "${log}" | redgres_cmd_log_safe_stream; then
        rc=0
      else
        rc="${PIPESTATUS[0]}"
      fi
    else
      redgres_apt_run "$@" >"${log}" 2>&1 || rc=$?
    fi
    if [[ "${rc}" -ne 0 && "${again}" -lt 2 ]] && redgres_apt_log_is_a_download "${log}"; then
      again=$((again + 1))
      [[ -z "${REDGRES_LOG_FD:-}" ]] || redgres_file_to_log "${log}"
      redgres_log "a download did not come or came damaged; trying it again (${again} of 2)"
      /usr/bin/sleep "${REDGRES_APT_FETCH_SLEEP:-5}"
      continue
    fi
    if [[ "${rc}" -eq 0 ]] || ! redgres_apt_log_is_locked "${log}"; then
      break
    fi
    attempt=$((attempt + 1))
    (( attempt <= ${REDGRES_APT_LOCK_TRIES:-60} )) || break
    if [[ "${attempt}" -eq 1 ]]; then
      redgres_log 'waiting for another apt/dpkg run to finish (up to 10 minutes)'
      redgres_note "${REDGRES_LOCK_NOTE}"
    fi
    /usr/bin/sleep "${REDGRES_APT_LOCK_SLEEP:-10}"
  done
  [[ "${attempt}" -eq 0 ]] || redgres_note "${note}"
  if ! redgres_apt_handle_log "${log}" "${rc}"; then
    /usr/bin/rm -f "${log}"
    return 1
  fi
  /usr/bin/rm -f "${log}"
}

# Parse `apt-cache policy` stdout. Candidate is pinned before apt-get install pkg=ver.
redgres_apt_candidate_from_policy() {
  local policy="$1"
  local candidate
  candidate="$(printf '%s\n' "${policy}" | /usr/bin/awk '/^[[:space:]]*Candidate:[[:space:]]+/ { print $2; exit }')"
  [[ -n "${candidate}" ]] || return 1
  [[ "${candidate}" != '(none)' ]] || return 1
  [[ "${candidate}" =~ ^[0-9][A-Za-z0-9.+:~-]*$ ]] || return 1
  printf '%s\n' "${candidate}"
}

redgres_apt_candidate() {
  local pkg="$1" policy
  [[ "${pkg}" =~ ^[a-z0-9][a-z0-9+.-]*$ ]] || return 1
  policy="$(/usr/bin/apt-cache policy "${pkg}")" || return 1
  redgres_apt_candidate_from_policy "${policy}"
}

# The umask of the installer would close to everyone else what the script of a package makes, such
# as the folder of the clusters.
redgres_dpkg_run() {
  (umask 022 && redgres_env NEEDRESTART_SUSPEND=1 NEEDRESTART_MODE=l DEBIAN_FRONTEND=noninteractive "$@" </dev/null)
}

redgres_dpkg_finish_interrupted() {
  local made
  # Before the script of a server runs, which reads it and would make a cluster.
  ! redgres_file_is_lost /etc/postgresql-common/createcluster.conf || redgres_disable_auto_cluster || return 1
  redgres_run_quiet 'dpkg --configure -a' redgres_dpkg_run /usr/bin/dpkg --force-confdef --force-confold --configure -a || return 1
  # What the script of a package makes can be empty after a power cut. PostgreSQL does not start
  # with such a certificate, and dpkg does not run the script again.
  for made in /etc/ssl/certs/ssl-cert-snakeoil.pem /etc/ssl/private/ssl-cert-snakeoil.key; do
    ! redgres_file_is_lost "${made}" || redgres_run_quiet make-ssl-cert /usr/sbin/make-ssl-cert generate-default-snakeoil --force-overwrite || return 1
  done
  made=/etc/postgresql-common/root.crt
  ! redgres_file_is_lost "${made}" || { /usr/bin/rm -f "${made}" &&
    redgres_run_quiet dpkg-reconfigure redgres_dpkg_run /usr/sbin/dpkg-reconfigure -fnoninteractive postgresql-common; }
  redgres_dpkg_fix_postgres_gecos || return 1
}

# A power cut during the first run of systemd-sysusers can make the postgres user without the
# comment that the package declares; sysusers never changes a user that is there already. A smooth
# installation has the comment, so it is set to match. Only when the file that declares it is whole.
redgres_dpkg_fix_postgres_gecos() {
  local conf='/usr/lib/sysusers.d/postgresql-common.conf' gecos have
  [[ -f "${conf}" ]] && ! redgres_file_is_lost "${conf}" || return 0
  have="$(/usr/bin/getent passwd postgres)" || return 0
  gecos="$(/usr/bin/sed -n 's/^u[[:space:]]\{1,\}postgres[[:space:]]\{1,\}[^[:space:]]\{1,\}[[:space:]]\{1,\}"\([^"]*\)".*/\1/p' "${conf}")"
  [[ -n "${gecos}" && "$(printf '%s' "${have}" | /usr/bin/cut -d: -f5)" != "${gecos}" ]] || return 0
  redgres_run_quiet 'usermod postgres' /usr/sbin/usermod -c "${gecos}" postgres || return 1
}

# ARGS: PACKAGE [newest]. One that is there stays as it is, also one that the owner holds back.
# With newest it becomes the one that apt offers now, alone: newer versions of apt, not only
# apt 3, take everything of the same source along, and a "postgresql" of the owner would bring
# the server of another major version.
redgres_apt_install() {
  local pkg="$1" status ver candidate
  local -a alone=()
  [[ "${pkg}" =~ ^[a-z0-9][a-z0-9+.-]*$ ]] || redgres_die "invalid package name ${pkg}"
  [[ "${2:-}" != newest ]] || alone=(-o APT::Get::Upgrade-By-Source-Package=false)
  status="$(/usr/bin/dpkg-query -W -f '${Status}' "${pkg}" 2>/dev/null || true)"
  if [[ "${status}" == *"install ok installed"* || "${status}" == *"hold ok installed"* ]]; then
    ver="$(/usr/bin/dpkg-query -W -f '${Version}' "${pkg}")"
    candidate="${ver}"
    [[ "${2:-}" != newest ]] || candidate="$(redgres_apt_candidate "${pkg}")" || return 1
    if [[ "${candidate}" == "${ver}" ]] || ! /usr/bin/dpkg --compare-versions "${candidate}" gt "${ver}"; then
      redgres_log "package already-correct ${pkg}=${ver}"
      return 0
    fi
  fi
  candidate="$(redgres_apt_candidate "${pkg}")" || return 1
  redgres_log "pinning ${pkg}=${candidate}"
  redgres_apt_get install -y --no-install-recommends ${alone[@]+"${alone[@]}"} "${pkg}=${candidate}" || return 1
  ver="$(/usr/bin/dpkg-query -W -f '${Version}' "${pkg}")"
  [[ "${ver}" == "${candidate}" ]] || return 1
  # dpkg waits for the disk for the files of a package, but not for what its script makes.
  /usr/bin/sync -f /etc /usr /var/lib 2>/dev/null || true
  redgres_log "installed ${pkg}=${ver}"
}

redgres_assert_redis_pong() {
  local out="$1"
  printf '%s\n' "${out}" | /usr/bin/awk 'BEGIN { found=0 } $0=="PONG" { found=1 } END { exit found ? 0 : 1 }'
}

# Official redis image logs/config must never print requirepass. Keep installer stderr secret-safe.
redgres_redis_logs_safe() {
  redgres_cmd_log_safe "$1"
}

redgres_redis_container_status() {
  redgres_docker inspect -f 'status={{.State.Status}} exit={{.State.ExitCode}} oom={{.State.OOMKilled}}' redgres-redis 2>/dev/null || printf 'status=missing'
}

redgres_redis_health_report() {
  local status logs
  status="$(redgres_redis_container_status)"
  redgres_log "redis health failed (${status})"
  logs="$(redgres_docker logs --tail 20 redgres-redis 2>&1 || true)"
  redgres_redis_logs_safe "${logs}" >&2
}

redgres_postgres_health() {
  local i=0
  while ! redgres_pg_isready -q -h 127.0.0.1 -p 5432; do
    i=$((i + 1))
    (( i < 30 )) || redgres_die 'postgres did not become ready'
    /usr/bin/sleep 1
  done
  redgres_log 'postgres health=accepting'
}

redgres_wait_redis_container() {
  local i=0 status
  while :; do
    status="$(redgres_docker inspect -f '{{.State.Status}}' redgres-redis 2>/dev/null || true)"
    if [[ "${status}" == "running" ]]; then
      redgres_log 'redis container=running'
      return 0
    fi
    i=$((i + 1))
    if (( i >= 45 )); then
      redgres_redis_health_report
      redgres_die "redis container is not running (${status:-missing})"
    fi
    /usr/bin/sleep 1
  done
}

redgres_redis_health() {
  local passfile pass out i=0
  passfile="$(redgres_etc_dir)/redis.pass"
  [[ -f "${passfile}" && ! -L "${passfile}" ]] || redgres_die 'redis passfile is not trusted'
  pass="$(/usr/bin/cat "${passfile}")"
  [[ -n "${pass}" ]] || redgres_die 'redis passfile is empty'
  while :; do
    out="$(
      redgres_docker exec -i redgres-redis redis-cli -h 127.0.0.1 --raw --no-auth-warning 2>/dev/null <<EOF
AUTH "${pass}"
PING
EOF
    )" || true
    if redgres_assert_redis_pong "${out}"; then
      redgres_log 'redis health=PONG'
      return 0
    fi
    i=$((i + 1))
    if (( i >= 30 )); then
      redgres_redis_health_report
      redgres_die 'redis did not become ready'
    fi
    /usr/bin/sleep 1
  done
}

# No package makes a cluster of its own then. The other settings in this file matter, too: without
# them a cluster has no conf.d. When a power cut took them, the package still has them.
redgres_disable_auto_cluster() {
  local conf='/etc/postgresql-common/createcluster.conf' from
  from="${conf}"
  /usr/bin/mkdir -p "${conf%/*}"
  [[ -f "${conf}" ]] && ! redgres_file_is_lost "${conf}" || from='/usr/share/postgresql-common/createcluster.conf'
  { /usr/bin/grep -vE '^[[:space:]]*create_main_cluster[[:space:]]*=' "${from}" 2>/dev/null || true
    printf '%s\n' 'create_main_cluster = false'; } | redgres_write_file "${conf}" 644 root:root
}

# ARGS: [FILE]
redgres_enable_pgdg() {
  local src="${1:-/etc/apt/sources.list.d/pgdg.sources}"
  local key expected
  if [[ "$(redgres_manifest_get postgres_repository || true)" == 'preexisting' ]] &&
    /usr/bin/grep -q '^URIs:.*apt\.postgresql\.org/pub/repos/apt' "${src}" &&
    /usr/bin/grep -Eq "^Suites:(.*[[:space:]])?${REDGRES_OS_CODENAME}-pgdg([[:space:]]|\$)" "${src}" &&
    ! /usr/bin/grep -Eqi '^Enabled:[[:space:]]*(no|false)' "${src}"; then
    redgres_log 'pgdg.sources was there before; left as it is'
    return 0
  fi
  key="$(redgres_pgdg_key)" || redgres_die 'postgresql-common did not provide the PGDG signing key'
  expected="$(cat <<EOF
Types: deb
URIs: https://apt.postgresql.org/pub/repos/apt
Suites: ${REDGRES_OS_CODENAME}-pgdg
Architectures: ${REDGRES_OS_ARCH}
Components: main
Signed-By: ${key}
EOF
)"
  if [[ -f "${src}" ]] && [[ "$(/usr/bin/cat "${src}")" == "${expected}" ]]; then
    redgres_log 'pgdg.sources already-correct'
    return 0
  fi
  printf '%s\n' "${expected}" >"${src}"
  /usr/bin/chmod 644 "${src}"
  redgres_log "enabled PGDG suite ${REDGRES_OS_CODENAME}-pgdg"
}

redgres_ensure_identity() {
  /usr/bin/getent group redgres >/dev/null || /usr/sbin/groupadd --system redgres
  /usr/bin/getent passwd redgres >/dev/null || /usr/sbin/useradd --system --gid redgres --home-dir /var/lib/redgres --shell /usr/sbin/nologin redgres
  /usr/bin/mkdir -p /var/lib/redgres /etc/redgres
  redgres_set_state_folder "$(redgres_opt_current_link)/redgres"
  redgres_ensure_secrets_dir || true
  redgres_prepare_owned_dir_no_follow /var/lib/redgres redis 0 0 755 || redgres_die 'the Redis data path is not trusted'
  # Official redis image runs as UID 999; do not chown Redis data to redgres.
  redgres_prepare_owned_dir_no_follow /var/lib/redgres/redis data 999 999 750 || redgres_die 'the Redis data path is not trusted'
  /usr/bin/chown root:redgres /etc/redgres
  /usr/bin/chmod 750 /etc/redgres
}

# Host redis.conf is mounted :ro into the official image (UID 999). Mode 0600
# root:root is unreadable in the container; the entrypoint then fails to chmod
# a read-only mount. Own the conf as 999:999 and skip entrypoint perm fixes.
redgres_apply_redis_conf_perms() {
  local conf passfile
  conf="$(redgres_etc_dir)/redis.conf"
  passfile="$(redgres_etc_dir)/redis.pass"
  [[ -f "${conf}" && ! -L "${conf}" ]] || redgres_die 'redis conf is not trusted'
  [[ -f "${passfile}" && ! -L "${passfile}" ]] || redgres_die 'redis passfile is not trusted'
  /usr/bin/chown 999:999 "${conf}"
  /usr/bin/chmod 600 "${conf}"
  /usr/bin/chown root:root "${passfile}"
  /usr/bin/chmod 600 "${passfile}"
}

# Sets REDGRES_MEMORY_KB, and REDGRES_MEMORY_SHARE to the MB that PostgreSQL and Redis get
# each: a quarter of the server. Below 2 GB it is an eighth, because the console, Docker and
# the tools need most of it there.
redgres_memory_share() {
  REDGRES_MEMORY_KB="$(/usr/bin/awk '/^MemTotal:/ { print $2 }' "${REDGRES_MEMINFO:-/proc/meminfo}")"
  [[ "${REDGRES_MEMORY_KB}" =~ ^[1-9][0-9]{4,11}$ ]] || return 1
  REDGRES_MEMORY_SHARE=$((REDGRES_MEMORY_KB / (REDGRES_MEMORY_KB < 2000000 ? 8192 : 4096)))
}

# A full Redis refuses to store more. It never deletes a key to make room: nobody told it
# which of them can be made again.
redgres_redis_memory_conf() {
  redgres_memory_share || return 0
  printf '%s\n' "maxmemory ${REDGRES_MEMORY_SHARE}mb" 'maxmemory-policy noeviction'
}

REDGRES_REDIS_TAIL_NOTE='# Redgres (ADR-034): after a power cut Redis leaves out a damaged end of up to 16 MB, and starts.'

# A power cut can leave zeros at the end of the file with the data. Without this line Redis
# ends at every start until somebody repairs the file. It takes only a plain number here: with
# "16mb" Redis does not start. Nor does series 8.2, which does not know the line. ARG: SERIES
redgres_redis_tail_conf() {
  [[ "$1" != 8.2 ]] || return 0
  printf '%s\n' "${REDGRES_REDIS_TAIL_NOTE}" 'aof-load-corrupt-tail-max-size 16777216'
}

# Gives the settings of Redis that line, or takes it out. Where Redis knows it, one that the
# owner wrote stays. ARG: SERIES
redgres_redis_fit_conf() {
  local conf text said line='^[[:space:]]*aof-load-corrupt-tail-max-size[[:space:]]'
  conf="$(redgres_etc_dir)/redis.conf"
  [[ -f "${conf}" && ! -L "${conf}" ]] || return 1
  text="$(/usr/bin/cat "${conf}")" || return 1
  if [[ "$1" == 8.2 ]]; then
    /usr/bin/grep -Eqi "${line}" <<<"${text}" || return 0
    text="$(/usr/bin/grep -Eiv "${line}" <<<"${text}" | /usr/bin/grep -Fxv -- "${REDGRES_REDIS_TAIL_NOTE}")" || return 1
    said='without aof-load-corrupt-tail-max-size, which Redis 8.2 does not know'
  else
    ! /usr/bin/grep -Eqi "${line}" <<<"${text}" || return 0
    text+=$'\n'"$(redgres_redis_tail_conf "$1")"
    said='from its next start on Redis also starts with data that a power cut has damaged at the end'
  fi
  printf '%s\n' "${text}" | redgres_write_file "${conf}" 600 999:999 || return 1
  redgres_log "${conf}: ${said}"
}

# For a server that an older version installed. Redis reads the line at its next start, and only
# then it is needed. When the file and the container name two series, somebody is changing it.
redgres_update_redis_conf() {
  local file image series=()
  file="$(redgres_etc_dir)/redis-compose.yml"
  [[ -f "$(redgres_etc_dir)/redis.conf" && -f "${file}" ]] || return 0
  for image in "$(redgres_compose_images "${file}")" "$(redgres_docker inspect -f '{{.Config.Image}}' redgres-redis 2>/dev/null || true)"; do
    [[ ! "${image}" =~ ^redis:([0-9]+\.[0-9]+)\.[0-9]+(@|$) ]] || series+=("${BASH_REMATCH[1]}")
  done
  [[ "${#series[@]}" -gt 0 && "${series[0]}" == "${series[-1]}" ]] || return 0
  redgres_redis_fit_conf "${series[0]}" || return 1
  # Docker tries one that ends at every start only once a minute.
  [[ "$(redgres_docker inspect -f '{{.State.Status}}' redgres-redis 2>/dev/null || true)" != restarting ]] ||
    REDGRES_DOCKER_LIMIT=60 redgres_docker restart redgres-redis >/dev/null 2>&1 || true
}

# On the way back to a version before 1.6.1. That one does not have Redis write its file anew after
# a start without the damaged end, and then the next start can lose all that came since (ADR-034,
# point 19). So the line goes, and after such a power cut Redis stops again until somebody repairs
# its file. A line of the owner stays, and so does ours while Redis needs it to come up, or while
# Docker does not say how it is. The next update brings it back. ARG: BINARY of that version
redgres_redis_for_older() {
  local conf text state
  conf="$(redgres_etc_dir)/redis.conf"
  ! /usr/bin/grep -aqsF BGREWRITEAOF "$1" || return 0
  [[ -f "${conf}" && ! -L "${conf}" ]] && /usr/bin/grep -Fxq -- "${REDGRES_REDIS_TAIL_NOTE}" "${conf}" || return 0
  state="$(redgres_docker inspect -f '{{.State.Status}}' redgres-redis 2>/dev/null)" || return 1
  [[ "${state}" != restarting ]] || return 0
  text="$(/usr/bin/grep -Fxv -e "${REDGRES_REDIS_TAIL_NOTE}" -e 'aof-load-corrupt-tail-max-size 16777216' "${conf}")" || return 1
  printf '%s\n' "${text}" | redgres_write_file "${conf}" 600 999:999 || return 1
  redgres_log "${conf}: without aof-load-corrupt-tail-max-size, because this version does not repair the file of Redis after such a start"
  # It can have started with the line, in this very run or before.
  # shellcheck disable=SC2016 # for the terminal of the owner
  [[ "${state}" != running ]] || redgres_redis_write_anew ||
    redgres_log 'Redis may have left out a damaged end of its file at its last start, and it was not possible to have it write the file anew. Before anything restarts Redis, run: REDISCLI_AUTH="$(cat /etc/redgres/redis.pass)" docker exec -e REDISCLI_AUTH redgres-redis redis-cli BGREWRITEAOF'
}

# The same as WriteAnew in internal/backupops, but it does not wait for the end. Fails when Redis
# does not begin with it.
redgres_redis_write_anew() {
  local since log info used free
  since="$(redgres_docker inspect -f '{{.State.StartedAt}}' redgres-redis 2>/dev/null)" || return 1
  # Where this start is not in the log, nobody knows, and once more than needed does no harm.
  log="$(redgres_docker logs --since "${since}" redgres-redis 2>&1 | /usr/bin/head -c 65536 | /usr/bin/tr -d '\000' || true)"
  [[ "${log}" != *'Ready to accept connections'* || "${log}" == *'loaded anyway because aof-load-'* ]] || return 0
  info="$(printf 'INFO\n' | redgres_redis_cli redgres-redis)" || return 1
  [[ "${info}" == *aof_last_rewrite_time_sec:-1* || "${info}" != *aof_last_bgrewrite_status:ok* ]] || return 0
  # The new file stands beside the old one until it is whole, and PostgreSQL stops on a full disk.
  free="$(redgres_docker exec --user=999 redgres-redis df -B1 --output=avail /data 2>/dev/null | /usr/bin/tail -n1 | /usr/bin/tr -cd 0-9)"
  [[ "${free}" && "${info}" =~ used_memory:([0-9]+) ]] || return 1
  used="${BASH_REMATCH[1]}"
  ((free > used + 268435456)) || return 1
  [[ "$(printf 'BGREWRITEAOF\n' | redgres_redis_cli redgres-redis)" == *'append only file rewriting'* ]] || return 1
  redgres_log 'Redis writes its file anew now, because it left out a damaged end at its last start, or its log does not say it. Let it run for some minutes'
}

# Each file is renamed into place and created only when missing, so a run
# interrupted between them continues with the same password. ARG: SERIES of Redis
redgres_write_redis_conf() {
  local conf passfile pass extra
  conf="$(redgres_etc_dir)/redis.conf"
  passfile="$(redgres_etc_dir)/redis.pass"
  if [[ -e "${conf}" && ! -e "${passfile}" ]]; then
    redgres_die 'redis auth files are inconsistent'
  fi
  redgres_write_generated_secret "${passfile}"
  pass="$(/usr/bin/cat "${passfile}")"
  if ! redgres_redis_acl_file_exists; then
    redgres_redis_default_acl_line "${pass}" | redgres_write_redis_acl_file || redgres_die 'the Redis user file could not be written'
  fi
  if [[ -f "${conf}" ]]; then
    redgres_redis_fit_conf "$1" || redgres_die 'the Redis settings could not be written'
    redgres_apply_redis_conf_perms
    redgres_log 'redis auth files already-correct'
    return 0
  fi
  extra="$(redgres_redis_memory_conf; redgres_redis_tail_conf "$1")"
  umask 077
  /usr/bin/cat >"${conf}.next" <<EOF
bind 0.0.0.0
port 6379
protected-mode yes
appendonly yes
dir /data
aclfile /data/users.acl
${extra}
EOF
  /usr/bin/sync "${conf}.next"
  /usr/bin/mv -fT "${conf}.next" "${conf}"
  redgres_apply_redis_conf_perms
  redgres_log 'redis password written to /etc/redgres/redis.pass (not logged)'
}

# 24 random bytes, base64. An existing non-empty file is always kept.
redgres_write_generated_secret() {
  local file="$1" value
  [[ ! -L "${file}" ]] || redgres_die 'generated secret file is not trusted'
  [[ ! -s "${file}" ]] || return 0
  value="$(/usr/bin/dd if=/dev/urandom bs=24 count=1 status=none | /usr/bin/base64 | /usr/bin/tr -d '\n')"
  [[ "${#value}" -eq 32 ]] || redgres_die 'a password could not be generated'
  umask 077
  printf '%s\n' "${value}" >"${file}.next"
  # On the disk before anything is made with it: after a power cut the file could be empty.
  /usr/bin/sync "${file}.next"
  /usr/bin/mv -fT "${file}.next" "${file}"
}

# Docker keeps the output of a container without any limit. With this it is 30 MB
# at most. The driver is named, because an engine that was here before Redgres can
# have another default, and /etc/docker/daemon.json belongs to its owner.
redgres_compose_log_limit() {
  /usr/bin/cat <<'EOF'
    logging:
      driver: json-file
      options:
        max-size: "10m"
        max-file: "3"
EOF
}

redgres_redis_compose_yaml() {
  local image="$1"
  /usr/bin/cat <<EOF
services:
  redis:
    image: ${image}
    container_name: redgres-redis
    restart: unless-stopped
$(redgres_compose_log_limit)
    environment:
      SKIP_FIX_PERMS: "1"
    command: ["redis-server", "/usr/local/etc/redis/redis.conf"]
    ports:
      - "127.0.0.1:6380:6379"
    volumes:
      - /var/lib/redgres/redis/data:/data
      - /etc/redgres/redis.conf:/usr/local/etc/redis/redis.conf:ro
EOF
}

redgres_write_redis_compose() {
  local image="$1"
  redgres_redis_compose_yaml "${image}" >'/etc/redgres/redis-compose.yml'
  /usr/bin/chmod 644 /etc/redgres/redis-compose.yml
  # Without this network everything else works. The end of the installation tries it again and
  # says why it does not go.
  ! redgres_redis_network_is_free || redgres_redis_compose_add_network || true
}

# The Redis file is written once, by the install. An update adds what is new and keeps the
# rest, which the owner may have changed.
# ARGS: BLOCK for below container_name, END for the end of the file
redgres_redis_compose_insert() {
  local file tmp
  file="$(redgres_etc_dir)/redis-compose.yml"
  [[ ! -L "${file}" && "$(/usr/bin/grep -Fxc '    container_name: redgres-redis' "${file}")" == 1 ]] || return 1
  tmp="$(/usr/bin/mktemp "${file}.XXXXXX")" || return 1
  if ! /usr/bin/awk -v block="$1" -v end="${2:-}" '
      { print }
      $0 == "    container_name: redgres-redis" { print block }
      END { if (end != "") print end }' "${file}" >"${tmp}" ||
    ! redgres_docker compose -f "${tmp}" config -q >/dev/null 2>&1 ||
    ! /usr/bin/chmod --reference="${file}" "${tmp}" ||
    ! /usr/bin/chown --reference="${file}" "${tmp}" ||
    ! /usr/bin/sync -- "${tmp}" ||
    ! /usr/bin/mv -fT -- "${tmp}" "${file}"; then
    /usr/bin/rm -f -- "${tmp}"
    return 1
  fi
}

redgres_redis_compose_add_log_limit() {
  ! /usr/bin/grep -Eq '^[[:space:]]*logging:' "$(redgres_etc_dir)/redis-compose.yml" || return 0
  redgres_redis_compose_insert "$(redgres_compose_log_limit)"
}

# In the network "redgres" Redis answers the containers that the owner joins to it, as
# redgres-redis:6379 (ADR-029). It is internal, which means without a way out of the server. So
# Docker leaves the port on 127.0.0.1 and its open connections alone when Redis joins it.
redgres_redis_compose_add_network() {
  local file
  file="$(redgres_etc_dir)/redis-compose.yml"
  ! /usr/bin/grep -Fxq '    name: redgres' "${file}" || return 0
  # The owner has made networks for it. Nobody can tell what they are for.
  ! /usr/bin/grep -Eq '^[[:space:]]*(networks|network_mode):' "${file}" || return 1
  redgres_redis_compose_insert '    networks:
      default: {}
      redgres:
        aliases:
          - redgres-redis' 'networks:
  redgres:
    name: redgres
    internal: true'
}

# True when nobody else has a network with this name. The labels are those of Docker Compose.
redgres_redis_network_is_free() {
  local found
  found="$(redgres_docker network ls --format '{{.Name}} {{.Label "com.docker.compose.project"}} {{.Label "com.docker.compose.network"}}' 2>/dev/null)" || return 1
  /usr/bin/awk '$1 == "redgres" && $0 != "redgres redgres redgres" { bad = 1 } END { exit bad }' <<<"${found}"
}

redgres_redis_on_network() {
  [[ " $(redgres_redis_networks) " == *' redgres '* ]]
}

# On 127.0.0.1 only programs of this server reach Redis. A user without a password, which only
# somebody can have made by hand, would be open to every container that joins the network.
redgres_redis_users_have_passwords() {
  local users
  if ! users="$(redgres_redis_live_users redgres-redis)"; then
    REDGRES_REDIS_NETWORK_NOTE='Redis does not answer'
    return 1
  fi
  users="$(/usr/bin/awk '{
    on = open = 0
    for (i = 3; i <= NF; i++) { on += $i == "on"; open += $i == "nopass" }
    if (on && open && ++count <= 5) print $2 }' <<<"${users}" | /usr/bin/tr -cd 'A-Za-z0-9_.:\n-' | /usr/bin/paste -sd ' ')"
  [[ -z "${users}" ]] || REDGRES_REDIS_NETWORK_NOTE="these users of Redis need no password: ${users}"
  [[ -z "${users}" ]]
}

# Joins a Redis that runs to the network. It does not restart. After an error
# REDGRES_REDIS_NETWORK_NOTE says why.
redgres_redis_join_network() {
  local joined=0
  ! redgres_redis_on_network || joined=1
  [[ "${joined}" -eq 1 ]] || redgres_redis_users_have_passwords || return 1
  if ! redgres_redis_network_is_free; then
    REDGRES_REDIS_NETWORK_NOTE='a network with this name is there already, and it is not from Redgres'
    return 1
  fi
  # The file first: from it the container is made again after a change of the version.
  if ! redgres_redis_compose_add_network; then
    REDGRES_REDIS_NETWORK_NOTE="$(redgres_etc_dir)/redis-compose.yml is not the way Redgres wrote it"
    return 1
  fi
  [[ "${joined}" -eq 0 ]] || return 0
  if ! { redgres_docker network inspect redgres >/dev/null 2>&1 ||
    redgres_run_quiet 'network for containers' redgres_docker network create --internal \
      --label com.docker.compose.project=redgres --label com.docker.compose.network=redgres redgres; } ||
    ! redgres_run_quiet 'network for containers' redgres_docker network connect --alias redgres-redis redgres redgres-redis; then
    REDGRES_REDIS_NETWORK_NOTE='Docker did not make it'
    return 1
  fi
}

# With this line the console shows the address for containers, so it is there only while that works.
redgres_redis_network() {
  local env_file="$1" line='REDGRES_REDIS_CONTAINER_ADDRESS=redgres-redis:6379'
  REDGRES_REDIS_NETWORK_NOTE=''
  [[ -f "$(redgres_etc_dir)/redis-compose.yml" && -f "${env_file}" && ! -L "${env_file}" ]] || return 0
  if redgres_redis_join_network; then
    printf '%s\n' "${line}" | redgres_env_ensure_lines "${env_file}" || true
  elif /usr/bin/grep -aFxq "${line}" "${env_file}"; then
    /usr/bin/sed -i "\|^${line}\$|d" "${env_file}"
  fi
}

redgres_redis_network_notice() {
  [[ -n "${REDGRES_REDIS_NETWORK_NOTE:-}" ]] || return 0
  cat <<EOF

NOTICE: other containers on this server cannot reach Redis by the Docker network
"redgres": ${REDGRES_REDIS_NETWORK_NOTE}.
Everything else works. When that is solved, run this:
  ${REDGRES_REPAIR_COMMAND}

EOF
}

# After an app update. Docker reads the limit only when it makes the container
# again, which restarts Redis, so the owner chooses the moment.
redgres_redis_log_limit() {
  local file driver network
  file="$(redgres_etc_dir)/redis-compose.yml"
  [[ -f "${file}" ]] || return 0
  if ! redgres_redis_compose_add_log_limit; then
    cat <<EOF

NOTICE: the log of the container redgres-redis has no size limit, and ${file}
was not changed, because it is not the way Redgres wrote it. Add this below its
container_name:
$(redgres_compose_log_limit)

EOF
    return 0
  fi
  # Its own logging block without a size is a choice of the owner.
  /usr/bin/grep -q 'max-size:' "${file}" || return 0
  driver="$(redgres_docker inspect -f '{{.HostConfig.LogConfig.Type}} {{index .HostConfig.LogConfig.Config "max-size"}}' redgres-redis 2>/dev/null)" || return 0
  # Docker words a missing size in one of these two ways.
  [[ "${driver}" == 'json-file ' || "${driver}" == 'json-file <no value>' ]] || return 0
  if ! redgres_redis_acl_configured; then
    cat <<'EOF'

NOTICE: the log of the container redgres-redis has no size limit yet. It gets one
(30 MB) with the command redis-acl-persist above. Do not make the container again
in another way before that: Redis would lose its users.

EOF
    return 0
  fi
  cat <<EOF

NOTICE: the log of the container redgres-redis has no size limit yet. The limit
(30 MB) is in the compose file and starts when the container is made again. Redis
restarts for a few seconds and keeps its data and users. In a quiet moment run:
  $(redgres_sudo)docker compose -f ${file} up -d redis
EOF
  # The compose file does not know the networks that the owner joined it to.
  for network in $(redgres_redis_networks); do
    [[ "${network}" == redgres || "${network}" == redgres_default ]] ||
      printf '  %sdocker network connect %s redgres-redis\n' "$(redgres_sudo)" "${network}"
  done
  printf '\n'
}

redgres_generic_hostname() {
  local current
  current="$(/usr/bin/hostname -s 2>/dev/null || /usr/bin/hostname 2>/dev/null || true)"
  current="$(printf '%s' "${current}" | /usr/bin/tr '[:upper:]' '[:lower:]')"
  case "${current}" in
    ''|test|ubuntu|localhost|debian|almalinux|vultr|droplet) return 0 ;;
    *) return 1 ;;
  esac
}

redgres_maybe_set_hostname() {
  local current
  redgres_record_before
  current="$(/usr/bin/hostname -s 2>/dev/null || /usr/bin/hostname 2>/dev/null || true)"
  if ! redgres_generic_hostname; then
    redgres_log "hostname kept (${current})"
    return 0
  fi
  # The name is a convenience; container hosts refuse to change it.
  if [[ -x /usr/bin/hostnamectl ]]; then
    /usr/bin/hostnamectl set-hostname redgres >/dev/null 2>&1 || { redgres_log "hostname kept (${current}): this host does not allow changing it"; return 0; }
  else
    printf 'redgres\n' 2>/dev/null >/etc/hostname || { redgres_log "hostname kept (${current}): this host does not allow changing it"; return 0; }
    /usr/bin/hostname redgres || true
  fi
  # Without an address for the new name every sudo prints "unable to resolve host".
  if ! /usr/bin/getent hosts redgres >/dev/null 2>&1; then
    printf '127.0.1.1 redgres\n' >>/etc/hosts
  fi
  redgres_log 'hostname set to redgres (previous name was a generic default)'
}

# What root and Docker read for pgAdmin is in a folder that only root can enter. The
# console shows both passwords, so the web process gets copies, which nothing here
# ever reads again.
redgres_pgadmin_dir() {
  printf '%s/pgadmin' "$(redgres_etc_dir)"
}

# ARGS: NAME
redgres_write_pgadmin_secret() {
  local file copy value
  file="$(redgres_pgadmin_dir)/$1"
  copy="${REDGRES_SECRETS_DIR:-/var/lib/redgres/secrets}/$1"
  if [[ ! -s "${file}" ]]; then
    # Up to 1.2.3 this was the only place of it. The web process could change it, so
    # only what the installer itself makes is taken over.
    value="$(redgres_read_file "${copy}")" || value=''
    if [[ "${value}" =~ ^[A-Za-z0-9+/]{32}$ ]]; then
      (umask 077; printf '%s\n' "${value}" >"${file}.next") && /usr/bin/sync "${file}.next" && /usr/bin/mv -fT "${file}.next" "${file}"
    elif [[ -n "${value}" ]]; then
      redgres_log "${copy} does not hold a password of the installer; a new one was made"
    fi
    redgres_write_generated_secret "${file}"
  fi
  value="$(/usr/bin/cat "${file}")"
  [[ "$(redgres_read_file "${copy}" || true)" == "${value}" ]] ||
    printf '%s\n' "${value}" | redgres_write_file "${copy}" 600 redgres
}

redgres_write_pgadmin_files() {
  local dir pass
  dir="$(redgres_pgadmin_dir)"
  /usr/bin/install -d -m 700 "${dir}" || return 1
  redgres_ensure_secrets_dir || return 1
  redgres_write_pgadmin_secret pgadmin.pass || return 1
  redgres_write_pgadmin_secret pgadmin.master || return 1
  # The console shows it to pgAdmin with every request (ADR-033).
  redgres_write_pgadmin_secret pgadmin.gate || return 1
  # The account of the container reads these two.
  [[ "${EUID}" -ne 0 ]] || /usr/bin/chown 5050 "${dir}/pgadmin.master" "${dir}/pgadmin.gate" || return 1
  /usr/bin/chmod 400 "${dir}/pgadmin.master" "${dir}/pgadmin.gate" || return 1
  redgres_write_file "${dir}/pgadmin-master-hook" 755 root <<'EOF' || return 1
#!/bin/sh
set -eu
f=/run/redgres/pgadmin.master
[ -f "$f" ] || exit 1
[ ! -L "$f" ] || exit 1
IFS= read -r key <"$f" || true
[ -n "$key" ] || exit 1
printf '%s' "$key"
EOF
  pass="$(/usr/bin/cat "${dir}/pgadmin.pass")"
  # Docker Compose would expand a dollar sign in it.
  [[ "${pass}" =~ ^[A-Za-z0-9+/]{32}$ ]] || redgres_die 'the pgAdmin password is not one the installer makes'
  printf 'PGADMIN_DEFAULT_EMAIL=admin@redgres.com\nPGADMIN_DEFAULT_PASSWORD=%s\n' "${pass}" |
    redgres_write_file "${dir}/pgadmin-compose.env" 600 root
}

# Redis Insight asks nobody for a password, and gives out those it has saved. So it listens on the
# loopback address of its own container, where no network leads (RI_APP_HOST), and Node loads this
# before it, which opens the one way in: a socket in a folder that only the console can enter.
# Without it there is no way in at all (ADR-014).
redgres_redisinsight_door() {
  /usr/bin/cat <<'EOF'
// Written by the installer of Redgres. Every update writes it again.
'use strict';
const fs = require('fs');
const net = require('net');
const { isMainThread } = require('worker_threads');

const socket = '/run/redgres/http.sock';

// Any other Node in the container would take the socket away from Redis Insight, which is number 1.
if (process.pid === 1 && isMainThread) {
  // Its files are for its group, too, which is the account of an older version, and for nobody else.
  process.umask(0o007);
  // The one of the last start is still there, and nothing can listen on it again.
  fs.rmSync(socket, { force: true });
  net
    .createServer((outside) => {
      const inside = net.connect(5540, '127.0.0.1');
      // When Redis Insight is done and closes, what is still on its way arrives all the same.
      inside.on('error', () => outside.destroy());
      inside.on('close', () => outside.end());
      outside.on('error', () => {});
      outside.on('close', () => inside.destroy());
      outside.pipe(inside);
      inside.pipe(outside);
    })
    .listen({ path: socket, readableAll: true, writableAll: true });
}
EOF
}

# Account 1000 of the image is on many servers the first that somebody made there, for a website
# too, and the kernel shows an account everything of the programs with its number. So it runs as
# 5540, far from the numbers that new accounts get. The group stays: a version before 1.6.3 runs
# it as 1000:1000, and finds its data as it needs them.
redgres_write_redisinsight_files() {
  local dir group
  dir="$(redgres_etc_dir)/redisinsight"
  group="$(/usr/bin/getent group redgres | /usr/bin/cut -d: -f3)" || group=''
  [[ "${group}" =~ ^[0-9]+$ ]] || redgres_die 'the group redgres is missing'
  /usr/bin/install -d -m 755 "${dir}" || return 1
  redgres_redisinsight_door | redgres_write_file "${dir}/door.js" 644 root || return 1
  redgres_prepare_owned_dir_no_follow /var/lib/redgres redisinsight-door 5540 "${group}" 750 || redgres_die 'the folder of the socket of Redis Insight is not trusted'
}

# PostgreSQL and PgBouncer listen on the loopback address of this server only, so pgAdmin
# has to stand in the network of the server to reach them. It listens there on loopback too,
# where every program of the server reaches it. So the name of the owner in a header signs in
# only together with a secret that the console alone can read. pgAdmin reads it from the file
# itself: in the settings of the container it would be shown by "docker inspect".
# ARGS: [open]. Then Redis Insight has its port again, as up to 1.6.2.
redgres_expert_tools_compose_yaml() {
  local pg_image ri_image gate door
  pg_image="$(redgres_pgadmin_image_pin)"
  ri_image="$(redgres_redisinsight_image_pin)"
  # pgAdmin reads the secret when it starts, and only then. With a new one this line is another,
  # so Compose makes the container again, and the former secret signs in nobody any more.
  gate="$({ /usr/bin/sha256sum <"$(redgres_pgadmin_dir)/pgadmin.gate"; } 2>/dev/null | /usr/bin/cut -c1-16)" || gate=''
  # The same for the door of Redis Insight.
  door="$(redgres_redisinsight_door | /usr/bin/sha256sum | /usr/bin/cut -c1-16)"
  /usr/bin/cat <<EOF
services:
  pgadmin:
    image: ${pg_image}
    container_name: redgres-pgadmin
    labels: { com.redgres.pgadmin.gate: "${gate}" }
    restart: unless-stopped
$(redgres_compose_log_limit)
    env_file:
      - /etc/redgres/pgadmin/pgadmin-compose.env
    environment:
      PGADMIN_CONFIG_AUTHENTICATION_SOURCES: "['webserver']"
      PGADMIN_CONFIG_WEBSERVER_AUTO_CREATE_USER: "True"
      PGADMIN_CONFIG_WEBSERVER_REMOTE_USER: "'X-Forwarded-User'"
      PGADMIN_CONFIG_WEBSERVER_REMOTE_USER_FROM_HEADER: "True"
      PGADMIN_CONFIG_WEBSERVER_TRUSTED_PROXIES: "['127.0.0.1']"
      PGADMIN_CONFIG_WEBSERVER_SHARED_SECRET: "open('/run/redgres/pgadmin.gate').read().strip()"
      PGADMIN_CONFIG_MASTER_PASSWORD_HOOK: "'/pgadmin4/redgres-master-hook'"
      PGADMIN_LISTEN_ADDRESS: "127.0.0.1"
      PGADMIN_LISTEN_PORT: "5052"
      PGADMIN_DISABLE_POSTFIX: "True"
    network_mode: host
    volumes:
      - /var/lib/redgres/pgadmin:/var/lib/pgadmin
      - /etc/redgres/pgadmin/pgadmin.master:/run/redgres/pgadmin.master:ro
      - /etc/redgres/pgadmin/pgadmin.gate:/run/redgres/pgadmin.gate:ro
      - /etc/redgres/pgadmin/pgadmin-master-hook:/pgadmin4/redgres-master-hook:ro
  redisinsight:
    image: ${ri_image}
    container_name: redgres-redisinsight
    restart: unless-stopped
$(redgres_compose_log_limit)
EOF
  if [[ "${1:-}" == open ]]; then
    /usr/bin/cat <<'EOF'
    ports:
      - "127.0.0.1:5542:5540"
    volumes:
      - /var/lib/redgres/redisinsight:/data
EOF
    return 0
  fi
  # With an init of Docker, which the settings of a server can ask for, Redis Insight is not number 1.
  /usr/bin/cat <<EOF
    user: "5540:1000"
    init: false
    labels: { com.redgres.redisinsight.door: "${door}" }
    environment:
      RI_APP_HOST: "127.0.0.1"
      NODE_OPTIONS: "--require=/run/redgres-door.js"
    volumes:
      - /var/lib/redgres/redisinsight:/data
      - /var/lib/redgres/redisinsight-door:/run/redgres
      - /etc/redgres/redisinsight/door.js:/run/redgres-door.js:ro
EOF
}

redgres_prepare_owned_dir_no_follow() {
  local parent="$1" name="$2" uid="$3" gid="$4" mode="$5"
  /usr/bin/python3 - "${parent}" "${name}" "${uid}" "${gid}" "${mode}" <<'PY'
import os
import re
import sys

parent, name, uid_text, gid_text, mode_text = sys.argv[1:]
if not os.path.isabs(parent) or os.path.normpath(parent) != parent:
    raise SystemExit("owned directory parent is invalid")
if not re.fullmatch(r"[A-Za-z0-9._-]+", name) or name in {".", ".."}:
    raise SystemExit("owned directory name is invalid")
if not uid_text.isdecimal() or not gid_text.isdecimal():
    raise SystemExit("owned directory identity is invalid")
if not re.fullmatch(r"0?[0-7]{3}", mode_text):
    raise SystemExit("owned directory mode is invalid")

flags = os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW | os.O_CLOEXEC
parent_fd = os.open(parent, flags)
try:
    try:
        os.mkdir(name, mode=0o700, dir_fd=parent_fd)
    except FileExistsError:
        pass
    child_fd = os.open(name, flags, dir_fd=parent_fd)
    try:
        os.fchown(child_fd, int(uid_text), int(gid_text))
        os.fchmod(child_fd, int(mode_text, 8))
    finally:
        os.close(child_fd)
finally:
    os.close(parent_fd)
PY
}

# Everything in a folder of a container goes to another account of it. What is in there was written
# by a program that is not trusted: no link is followed, and a file with a second name is left out.
# ARGS: FOLDER UID GID
redgres_give_tree_no_follow() {
  /usr/bin/python3 - "$@" <<'PY'
import os
import stat
import sys

folder, uid, gid = sys.argv[1], int(sys.argv[2]), int(sys.argv[3])
flags = os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK | os.O_CLOEXEC


def give(fd, mode):
    os.fchown(fd, uid, gid)
    os.fchmod(fd, mode)


# Every step down holds a file open. Redis Insight has a few; whoever made hundreds wants to end this.
def walk(folder_fd, depth):
    try:
        names = os.listdir(folder_fd)
    except OSError:
        names = []
    for name in names:
        try:
            kind = os.stat(name, dir_fd=folder_fd, follow_symlinks=False).st_mode
            if not (stat.S_ISREG(kind) or stat.S_ISDIR(kind)):
                continue
            fd = os.open(name, flags, dir_fd=folder_fd)
        except OSError:
            continue  # gone since then, or exchanged
        try:
            now = os.fstat(fd)
            if stat.S_ISDIR(now.st_mode):
                give(fd, 0o770)
                if depth < 64:
                    walk(fd, depth + 1)
            elif stat.S_ISREG(now.st_mode) and now.st_nlink == 1:
                give(fd, now.st_mode & 0o770 | 0o660)
        finally:
            os.close(fd)


top = os.open(folder, flags | os.O_DIRECTORY)
try:
    walk(top, 0)
finally:
    os.close(top)
PY
}

# ARGS: [open], see redgres_expert_tools_compose_yaml.
redgres_write_expert_tools_compose() {
  local file account=5540
  file="$(redgres_etc_dir)/expert-tools-compose.yml"
  # Open means as an older version has it. Its own installer gives this account the folder, and no
  # file in it: Redis Insight would not start with a log of today that belongs to another one.
  [[ "${1:-}" != open ]] || account=1000
  redgres_prepare_owned_dir_no_follow /var/lib/redgres pgadmin 5050 5050 700 || redgres_die 'pgAdmin data path is not trusted'
  redgres_prepare_owned_dir_no_follow /var/lib/redgres redisinsight "${account}" 1000 700 || redgres_die 'Redis Insight data path is not trusted'
  redgres_give_tree_no_follow /var/lib/redgres/redisinsight "${account}" 1000 || redgres_die 'the data of Redis Insight could not be given to its account'
  redgres_expert_tools_compose_yaml "$@" >"${file}"
  /usr/bin/chmod 644 "${file}"
}

redgres_prepare_expert_tools_files() {
  redgres_write_pgadmin_files || return 1
  redgres_write_redisinsight_files || return 1
  redgres_write_expert_tools_compose
  if [[ -f /etc/redgres/redgres.env ]]; then
    redgres_ensure_expert_tool_env /etc/redgres/redgres.env || true
  fi
}

# Image pulls fail now and then on a fresh server; three tries before giving up.
redgres_compose_up() {
  local title="$1" file="$2" attempt
  shift 2
  redgres_log "${title}: starting (the first time, this downloads the image)"
  for attempt in 1 2 3; do
    if redgres_run_quiet "${title}" redgres_docker compose -f "${file}" up -d --quiet-pull "$@"; then
      return 0
    fi
    [[ "${attempt}" -eq 3 ]] || /usr/bin/sleep "$((attempt * ${REDGRES_COMPOSE_RETRY_SLEEP:-10}))"
  done
  return 1
}

redgres_expert_tools_compose_up() {
  redgres_compose_up 'expert tools compose' /etc/redgres/expert-tools-compose.yml "$@"
}

redgres_ensure_redisinsight() {
  redgres_prepare_expert_tools_files
  redgres_expert_tools_compose_up redisinsight || redgres_die 'expert tools compose failed'
  redgres_log 'Redis Insight, which only the console can open'
}

# Whether the settings of the containers close Redis Insight to everybody but the console.
redgres_redisinsight_closed() {
  /usr/bin/grep -Fqs ':/run/redgres-door.js:ro' "$(redgres_etc_dir)/expert-tools-compose.yml"
}

# Says "closed" when Redis Insight answers through its socket and nowhere else, "open" when it can
# be reached past it, and "silent" when it does not answer in that time. ARGS: SECONDS
redgres_redisinsight_state() {
  local addresses ports
  addresses="$(redgres_docker inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}} {{.GlobalIPv6Address}} {{end}}' redgres-redisinsight 2>/dev/null)" || addresses=''
  ports="$(redgres_docker port redgres-redisinsight 2>/dev/null)" || ports=''
  [[ -z "${ports}" ]] || { printf 'open\n'; return 0; }
  # shellcheck disable=SC2086 # one argument each
  /usr/bin/python3 - "$1" "${REDGRES_VAR_DIR:-/var/lib/redgres}/redisinsight-door/http.sock" ${addresses} <<'PY'
import socket
import sys
import time

seconds, path, addresses = int(sys.argv[1]), sys.argv[2], sys.argv[3:]


def answers():
    try:
        with socket.socket(socket.AF_UNIX) as s:
            s.settimeout(5)
            s.connect(path)
            s.sendall(b"GET /api/health/ HTTP/1.0\r\nHost: localhost\r\n\r\n")
            return s.recv(64).split(b"\r")[0].endswith(b" 200 OK")
    except OSError:
        return False


def reached(address):
    try:
        socket.create_connection((address, 5540), 2).close()
        return True
    except OSError:
        return False


end = time.monotonic() + seconds
while not (up := answers()) and time.monotonic() < end:
    time.sleep(1)
print("open" if any(map(reached, addresses)) else "closed" if up else "silent")
PY
}

# After the start of the console, which does not wait for it.
redgres_check_redisinsight() {
  redgres_redisinsight_closed || return 0
  case "$(redgres_redisinsight_state "${REDGRES_REDISINSIGHT_WAIT:-60}")" in
    closed)
      # Its database is there now, and what it made itself, its group cannot write.
      redgres_give_tree_no_follow /var/lib/redgres/redisinsight 5540 1000 || true
      ;;
    open)
      redgres_docker stop redgres-redisinsight >/dev/null 2>&1 || true
      /usr/bin/cat <<EOF

NOTICE: Redis Insight was stopped, because every program of this server could reach it, and
with it Redis. Everything else runs. To try it again, run this on the server:
  ${REDGRES_REPAIR_COMMAND}

EOF
      ;;
    *)
      redgres_log 'Redis Insight does not answer yet. When that stays so, the page Overview of the console says it, as soon as Redgres has a domain'
      ;;
  esac
}

# On the way back to a version before 1.6.3, which knows only the port. The next update closes it
# again. ARG: BINARY of that version
redgres_redisinsight_for_older() {
  ! /usr/bin/grep -aqsF REDGRES_TOOL_GATE_REDISINSIGHT_SOCKET "$1" || return 0
  redgres_redisinsight_closed || return 0
  redgres_write_expert_tools_compose open || return 1
  redgres_docker compose -f /etc/redgres/expert-tools-compose.yml up -d --quiet-pull redisinsight >/dev/null 2>&1 || return 1
  redgres_log 'Redis Insight has its port 5542 again, because this version knows no other way to it. Every program of this server can open it there, with the passwords of Redis that are saved in it. The next update closes it again'
}

redgres_ensure_pgadmin() {
  redgres_prepare_expert_tools_files
  redgres_expert_tools_compose_up pgadmin || redgres_die 'expert tools compose failed'
  redgres_log 'pgAdmin 127.0.0.1:5052'
}

redgres_compose_images() {
  [[ -f "$1" ]] || return 0
  /usr/bin/awk '$1 == "image:" { print $2 }' "$1"
}

# How many MB an image takes: the download, which Docker 29 keeps, and what it becomes.
# Rounded up. Look again when a pin moves to a much newer version.
redgres_image_room() {
  case "$1" in
    redis:*) printf 240 ;;
    dpage/pgadmin4:*) printf 700 ;;
    redis/redisinsight:*) printf 900 ;;
    *) printf 0 ;;
  esac
}

redgres_free_mb() {
  /usr/bin/df -Pm -- "$1" 2>/dev/null | /usr/bin/awk 'NR == 2 { print $4 }' || true
}

# Where containerd keeps its images: the owner may have moved them to a larger disk.
# ARG: [CONFIG_FILE]
redgres_containerd_folder() {
  local folder
  folder="$(/usr/bin/sed -nE "/^[[:space:]]*\[/q; s/^[[:space:]]*root[[:space:]]*=[[:space:]]*[\"']([^\"']+)[\"'].*/\1/p" \
    "${1:-/etc/containerd/config.toml}" 2>/dev/null)" || folder=''
  printf '%s' "${folder:-/var/lib/containerd}"
}

# The folder that images go to. Docker 29 leaves them to containerd, except on a server
# that an older one had put images on.
redgres_image_folder() {
  local docker folder
  docker="$(redgres_docker info --format '{{.DockerRootDir}} {{.DriverStatus}}' 2>/dev/null)" || docker=''
  folder="$(redgres_containerd_folder)"
  if [[ "${docker}" == *containerd.snapshotter* && -d "${folder}" ]]; then
    printf '%s' "${folder}"
  else
    docker="${docker%% *}"
    printf '%s' "${docker:-/var/lib}"
  fi
}

# PostgreSQL stops when the disk is full, so this comes before a download and leaves some
# room for it. Sets REDGRES_ROOM to what is missing. ARGS: IMAGE...
REDGRES_SPARE_DISK_MB=500
redgres_images_fit() {
  local image folder free need=0
  for image in "$@"; do
    redgres_docker image inspect "${image}" >/dev/null 2>&1 || need=$((need + $(redgres_image_room "${image}")))
  done
  ((need > 0)) || return 0
  need=$((need + REDGRES_SPARE_DISK_MB))
  folder="$(redgres_image_folder)"
  free="$(redgres_free_mb "${folder}")"
  [[ "${free}" =~ ^[0-9]+$ ]] && ((free < need)) || return 0
  REDGRES_ROOM="${folder} has ${free} MB free, and ${need} MB are needed"
  return 1
}

# ARGS: NAME IMAGE...
redgres_need_room() {
  redgres_images_fit "${@:2}" || redgres_die "The disk is too full for $1: ${REDGRES_ROOM}. Make room first"
}

# In full: who started the upgrade in the console typed no command that could be repeated.
REDGRES_REPAIR_COMMAND='curl -fsSL https://raw.githubusercontent.com/SSujitX/redgres/master/upgrade.sh | sudo bash -s -- --repair'

# For a notice: what stays on a server from before 1.6.3.
redgres_redisinsight_open_note() {
  [[ ! -f "$(redgres_etc_dir)/expert-tools-compose.yml" ]] || redgres_redisinsight_closed ||
    printf '%s\n' 'So every program of this server can still open Redis Insight at 127.0.0.1:5542.'
}

redgres_ensure_expert_tools() {
  local file='/etc/redgres/expert-tools-compose.yml' before open
  open="$(redgres_redisinsight_open_note)"
  open+=${open:+$'\n'}
  # No reason to stop an update: what runs now goes on running.
  if ! redgres_images_fit "$(redgres_pgadmin_image_pin)" "$(redgres_redisinsight_image_pin)"; then
    cat <<EOF

NOTICE: pgAdmin and Redis Insight were not updated, because the new ones do not fit
on the disk: ${REDGRES_ROOM}.
What runs now stays. ${open}Make room, then run this on the server:
  ${REDGRES_REPAIR_COMMAND}

EOF
    return 0
  fi
  before="$(redgres_compose_images "${file}")"
  redgres_prepare_expert_tools_files || return 1
  redgres_expert_tools_compose_up || return 1
  redgres_remove_replaced_images "${before}" "$(redgres_compose_images "${file}")"
}

redgres_fetch_image() {
  local attempt
  ! redgres_docker image inspect "$1" >/dev/null 2>&1 || return 0
  redgres_log "downloading ${1%%@*}, before the console is stopped"
  for attempt in 1 2 3; do
    if redgres_run_quiet "download ${1%%@*}" redgres_docker pull --quiet "$1"; then
      # Docker does not wait for it, and after a power cut the image could have empty files.
      /usr/bin/sync -f "$(redgres_image_folder)" 2>/dev/null || true
      return 0
    fi
    [[ "${attempt}" -eq 3 ]] || /usr/bin/sleep "$((attempt * ${REDGRES_COMPOSE_RETRY_SLEEP:-10}))"
  done
  return 1
}

# For an update, while the console still runs: the two images are some hundred MB, and on a
# slow line the console would be away for as long as they take. Fails when one did not come:
# then the update leaves both as they are, because trying again would stop the console for it.
redgres_fetch_expert_tools() {
  local image open
  open="$(redgres_redisinsight_open_note)"
  open+=${open:+$'\n'}
  # redgres_ensure_expert_tools says that they do not fit.
  redgres_images_fit "$(redgres_pgadmin_image_pin)" "$(redgres_redisinsight_image_pin)" || return 0
  for image in "$(redgres_pgadmin_image_pin)" "$(redgres_redisinsight_image_pin)"; do
    redgres_fetch_image "${image}" && continue
    cat <<EOF

NOTICE: pgAdmin and Redis Insight were not updated, because ${image%%@*}
could not be downloaded.
What runs now stays. ${open}To try it again later, run this on the server:
  ${REDGRES_REPAIR_COMMAND}

EOF
    return 1
  done
}

# Every new version of pgAdmin or Redis Insight would leave its former image of
# some hundred MB. Never forced: Docker refuses while anything still uses it.
# ARGS: BEFORE NOW, one image per line
redgres_remove_replaced_images() {
  local image id
  while IFS= read -r image; do
    [[ -n "${image}" ]] && ! /usr/bin/grep -Fxq -- "${image}" <<<"$2" || continue
    id="$(redgres_docker image inspect -f '{{.Id}}' "${image}" 2>/dev/null)" || continue
    ! redgres_docker image rm "${id}" >/dev/null 2>&1 || redgres_log "removed the replaced image ${image%%@*}"
  done <<<"$1"
}

redgres_wait_docker() {
  local i=0
  while ! /usr/bin/docker info >/dev/null 2>&1; do
    i=$((i + 1))
    (( i < 30 )) || redgres_die 'docker did not become ready'
    /usr/bin/sleep 1
  done
}

# Whether nothing of anybody else is in this Docker, and its folders came with it. Fails also
# when it does not answer.
redgres_docker_only_ours() {
  local names volumes networks images before
  before="$(redgres_state_dir)/before"
  [[ "$(redgres_manifest_get docker_engine || true)" == installed && -f "${before}" ]] &&
    ! /usr/bin/grep -qxE 'path /var/lib/(docker|containerd)' "${before}" &&
    names="$(redgres_docker ps -a --format '{{.Names}}')" && volumes="$(redgres_docker volume ls -q)" &&
    networks="$(redgres_docker network ls --format '{{.Name}}')" && images="$(redgres_docker image ls --format '{{.Repository}}')" || return 1
  [[ -z "${volumes}" ]] && ! /usr/bin/grep -Evq '^(([0-9a-f]{12}_)?redgres-.*)?$' <<<"${names}" &&
    ! /usr/bin/grep -Evq '^(bridge|host|none|redgres([_-].*)?)?$' <<<"${networks}" &&
    ! /usr/bin/grep -Evq '^(redis|redis/redisinsight|dpage/pgadmin4)?$' <<<"${images}"
}

# Docker does not wait for the disk when it unpacks an image. After a power cut one can have
# files with nothing in them. Its container does not start then, and a new download takes the
# damaged layers as they are. So a run that goes on after a restart of the server begins with an
# empty Docker. The data of Redis and of the two tools lies outside of it.
redgres_load_images_again() {
  local folder name
  local -a containers=()
  [[ "$(redgres_journal_get images || true)" == doubtful ]] || return 0
  if redgres_docker_only_ours; then
    redgres_log 'the server has started again since the earlier run: the images are loaded once more'
    # The cards and the firewall rules of a network outlive its folder.
    mapfile -t containers < <(redgres_docker ps -a --format '{{.Names}}')
    if [[ "${#containers[@]}" -gt 0 ]]; then
      redgres_docker stop "${containers[@]}" >/dev/null 2>&1 || true
      redgres_docker rm -f "${containers[@]}" >/dev/null 2>&1 || true
    fi
    while IFS= read -r name; do
      [[ "${name}" == @(bridge|host|none) ]] || redgres_docker network rm "${name}" >/dev/null 2>&1 </dev/null || true
    done < <(redgres_docker network ls --format '{{.Name}}')
    redgres_run_quiet 'docker stop' /usr/bin/systemctl stop docker.socket docker.service containerd.service || redgres_die 'docker did not stop'
    for folder in "${REDGRES_DOCKER_FOLDERS:-/var/lib}/"{docker,containerd}; do
      [[ ! -d "${folder}" ]] || /usr/bin/find "${folder}" -xdev -mindepth 1 -delete || redgres_die "${folder} could not be emptied"
    done
    redgres_run_quiet 'docker start' /usr/bin/systemctl start docker || redgres_die 'docker did not start'
    redgres_wait_docker
  fi
  redgres_journal_set images ''
}

redgres_ensure_postgres_confdir() {
  redgres_run_as "$(redgres_folder_account "${1%/*}")" /usr/bin/mkdir -p "$1" </dev/null
}

# PostgreSQL comes with 128 MB for its copies of data, whatever the server has. Once: the
# owner may change the file.
redgres_postgres_memory() {
  local confdir="${REDGRES_POSTGRES_CONF_ROOT:-/etc/postgresql}/${postgres_version}/main/conf.d" file
  file="${confdir}/redgres-memory.conf"
  redgres_memory_share || return 0
  redgres_ensure_postgres_confdir "${confdir}"
  [[ ! -e "${file}" ]] || return 0
  {
    printf '# Redgres chose these when it was installed, for %d MB of memory. Change them as you like,\n' "$((REDGRES_MEMORY_KB / 1024))"
    printf '# then restart PostgreSQL.\n'
    printf 'shared_buffers = %dMB\n' "${REDGRES_MEMORY_SHARE}"
    printf 'effective_cache_size = %dMB\n' "$((REDGRES_MEMORY_KB / 2048))"
    ((REDGRES_MEMORY_KB >= 2000000)) || printf 'work_mem = 1MB\n'
  } | redgres_write_file "${file}" 644 postgres:postgres
  redgres_log "PostgreSQL and Redis get ${REDGRES_MEMORY_SHARE} MB each of $((REDGRES_MEMORY_KB / 1024)) MB"
}

redgres_record_resolved_packages() {
  local pkg
  for pkg in $(redgres_postgres_packages "${postgres_version}") $(redgres_docker_packages) "$(redgres_docker_compose_package)"; do
    # An engine that was here before Redgres has other package names.
    if [[ "${pkg}" == docker* || "${pkg}" == containerd* ]] && ! redgres_package_installed "${pkg}"; then
      redgres_log "resolved ${pkg}=not installed (using the Docker already on this host)"
      continue
    fi
    redgres_log "resolved ${pkg}=$(redgres_package_version "${pkg}")"
  done
  if [[ "${pgbouncer_mode}" == "fresh" ]]; then
    redgres_log "resolved pgbouncer=$(redgres_package_version pgbouncer)"
  fi
}

redgres_redis_url_encode() {
  printf '%s' "$1" | /usr/bin/sed 's/%/%25/g; s/+/%2B/g; s/\//%2F/g; s/=/%3D/g'
}

redgres_write_redis_admin_url() {
  local passfile='/etc/redgres/redis.pass' urlfile='/etc/redgres/redis.url' pass encoded
  [[ -f "${passfile}" && ! -L "${passfile}" ]] || redgres_die 'redis passfile is not trusted'
  pass="$(/usr/bin/cat "${passfile}")"
  [[ -n "${pass}" ]] || redgres_die 'redis passfile is empty'
  encoded="$(redgres_redis_url_encode "${pass}")"
  umask 077
  printf 'redis://default:%s@127.0.0.1:6380/0\n' "${encoded}" >"${urlfile}"
  /usr/bin/chown redgres:redgres "${urlfile}"
  /usr/bin/chmod 600 "${urlfile}"
}

# Opened in the console before this run, it stays open: closing it means the rules
# in pg_hba.conf, PgBouncer and UFW as well, and those are the console's.
redgres_write_postgres_listen() { # FILE
  redgres_file_has_line "$1" "listen_addresses = '*'" ||
    printf '%s\n' "listen_addresses = '127.0.0.1'" | redgres_write_file "$1" 644 postgres:postgres
}

redgres_file_has_line() { # FILE LINE
  [[ $'\n'"$(redgres_read_file "$1" || true)"$'\n' == *$'\n'"$2"$'\n'* ]]
}

redgres_enable_postgres_loopback_ssl() {
  local confdir="/etc/postgresql/${postgres_version}/main/conf.d" cert key
  cert="$(redgres_snakeoil_cert)"
  key="$(redgres_snakeoil_key)"
  if [[ ! -f "${cert}" || ! -f "${key}" ]]; then
    redgres_make_snakeoil || redgres_die 'the first certificate for the databases could not be made'
  fi
  /usr/sbin/usermod -aG ssl-cert postgres
  redgres_ensure_postgres_confdir "${confdir}"
  redgres_write_postgres_listen "${confdir}/redgres-listen.conf"
  printf '%s\n' "ssl = on" "ssl_cert_file = '${cert}'" "ssl_key_file = '${key}'" |
    redgres_write_file "${confdir}/redgres-ssl.conf" 644 postgres:postgres
  redgres_run_quiet 'postgres restart' redgres_postgres_ctl "${postgres_version}" restart || redgres_die 'postgres restart failed'
  redgres_log 'postgres loopback TLS enabled (snakeoil; sslmode=require)'
}

redgres_write_tls_targets() { # POSTGRES_MAJOR PGBOUNCER_MODE
  local targets="${REDGRES_ETC_DIR:-/etc/redgres}/tls-targets" tmp pgbouncer=0
  [[ "$2" == "fresh" ]] && pgbouncer=1
  tmp="$(/usr/bin/mktemp "${targets}.XXXXXX")" || redgres_die 'TLS target manifest could not be created'
  printf '%s\n' "postgres_cluster=$1/main" "pgbouncer=${pgbouncer}" "pgbouncer_user=$(redgres_pgbouncer_account)" >"${tmp}"
  [[ "${EUID}" -ne 0 ]] || /usr/bin/chown root:root "${tmp}"
  /usr/bin/chmod 600 "${tmp}"
  /usr/bin/mv -fT "${tmp}" "${targets}"
}

redgres_assert_fresh_vault_env_path() {
  local env_file="${1:-/etc/redgres/redgres.env}"
  local configured
  [[ -e "${env_file}" || -L "${env_file}" ]] || return 0
  [[ -f "${env_file}" && ! -L "${env_file}" ]] || return 1
  configured="$(/usr/bin/grep -a '^REDGRES_LEGACY_VAULT_SECRET_FILE=' "${env_file}" || true)"
  [[ -z "${configured}" ]]
}

redgres_ensure_legacy_vault_secret() {
  local dir="${1:-/etc/redgres/secrets}"
  local secret="${dir}/legacy-vault-secret"
  local marker="${dir}/legacy-vault-secret.managed"
  local tmp marker_tmp
  [[ ! -L "${dir}" ]] || redgres_die 'postgres vault secret directory is not trusted'
  /usr/bin/mkdir -p "${dir}" || redgres_die 'postgres vault secret directory could not be created'
  [[ -d "${dir}" && ! -L "${dir}" ]] || redgres_die 'postgres vault secret directory is not trusted'
  redgres_chown_legacy_vault_secret_dir "${dir}" || redgres_die 'postgres vault secret directory ownership could not be set'
  /usr/bin/chmod 750 "${dir}" || redgres_die 'postgres vault secret directory mode could not be set'
  if [[ ! -e "${secret}" && ! -L "${secret}" ]]; then
    tmp="$(/usr/bin/mktemp "${dir}/legacy-vault-secret.XXXXXX")" || redgres_die 'postgres vault secret could not be created'
    # shellcheck disable=SC2064
    trap "rm -f $(printf '%q' "${tmp}")" RETURN
    /usr/bin/dd if=/dev/urandom bs=32 count=1 status=none | /usr/bin/base64 | /usr/bin/tr -d '\n' >"${tmp}" || redgres_die 'postgres vault secret could not be generated'
    printf '\n' >>"${tmp}" || redgres_die 'postgres vault secret could not be finalized'
    redgres_chown_legacy_vault_secret "${tmp}" || redgres_die 'postgres vault secret ownership could not be set'
    /usr/bin/chmod 600 "${tmp}" || redgres_die 'postgres vault secret mode could not be set'
    { /usr/bin/sync "${tmp}" && /usr/bin/mv -fT "${tmp}" "${secret}"; } || redgres_die 'postgres vault secret could not be installed'
  fi
  [[ -f "${secret}" && ! -L "${secret}" && -s "${secret}" ]] || redgres_die 'postgres vault secret file is not trusted'
  redgres_chown_legacy_vault_secret "${secret}" || redgres_die 'postgres vault secret ownership could not be set'
  /usr/bin/chmod 600 "${secret}" || redgres_die 'postgres vault secret mode could not be set'
  if [[ ! -e "${marker}" && ! -L "${marker}" ]]; then
    marker_tmp="$(/usr/bin/mktemp "${dir}/legacy-vault-secret.managed.XXXXXX")" || redgres_die 'postgres vault marker could not be created'
    # shellcheck disable=SC2064
    trap "rm -f $(printf '%q' "${marker_tmp}")" RETURN
    printf '%s\n' 'managed-by-redgres-installer-v1' >"${marker_tmp}" || redgres_die 'postgres vault marker could not be written'
    redgres_chown_legacy_vault_secret "${marker_tmp}" || redgres_die 'postgres vault marker ownership could not be set'
    /usr/bin/chmod 600 "${marker_tmp}" || redgres_die 'postgres vault marker mode could not be set'
    { /usr/bin/sync "${marker_tmp}" && /usr/bin/mv -fT "${marker_tmp}" "${marker}"; } || redgres_die 'postgres vault marker could not be installed'
  fi
  [[ -f "${marker}" && ! -L "${marker}" ]] || redgres_die 'postgres vault marker is not trusted'
  [[ "$(/usr/bin/cat "${marker}")" == 'managed-by-redgres-installer-v1' ]] || redgres_die 'postgres vault marker is not trusted'
  redgres_chown_legacy_vault_secret "${marker}" || redgres_die 'postgres vault marker ownership could not be set'
  /usr/bin/chmod 600 "${marker}" || redgres_die 'postgres vault marker mode could not be set'
}

redgres_chown_legacy_vault_secret_dir() {
  /usr/bin/chown root:redgres "$1"
}

redgres_chown_legacy_vault_secret() {
  /usr/bin/chown root:root "$1"
}

redgres_vault_source_metadata() {
  /usr/bin/stat -Lc '%u:%g:%a' "$1"
}

redgres_canonical_vault_credential_ready() {
  local source="${1:-/etc/redgres/secrets/legacy-vault-secret}"
  local marker="${2:-/etc/redgres/secrets/legacy-vault-secret.managed}"
  [[ -f "${source}" && ! -L "${source}" && -s "${source}" ]] || return 1
  [[ -f "${marker}" && ! -L "${marker}" ]] || return 1
  [[ "$(/usr/bin/cat "${marker}" 2>/dev/null || true)" == 'managed-by-redgres-installer-v1' ]] || return 1
  [[ "$(redgres_vault_source_metadata "${source}" 2>/dev/null || true)" == '0:0:600' ]] || return 1
  [[ "$(redgres_vault_source_metadata "${marker}" 2>/dev/null || true)" == '0:0:600' ]]
}

redgres_version_supports_systemd_vault_credential() {
  local version="$1" major minor patch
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

redgres_binary_supports_systemd_vault_credential() {
  local binary_path="$1" version_file version
  version_file="${binary_path%/*}/VERSION"
  [[ -f "${version_file}" && ! -L "${version_file}" ]] || return 1
  version="$(/usr/bin/tr -d '[:space:]' <"${version_file}")"
  redgres_version_supports_systemd_vault_credential "${version}"
}

redgres_trusted_legacy_vault_source() {
  local source="$1" dir meta uid gid mode fd shell_pid path_id fd_id size device inode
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
  fd_id="${device}:${inode}"
  if [[ "${uid}:${gid}:${mode}" != '0:0:600' || "${path_id}" != "${fd_id}" || ! "${size}" =~ ^[0-9]+$ ]] ||
    ((size < 1 || size > 4096)); then
    exec {fd}<&-
    return 1
  fi
  REDGRES_TRUSTED_VAULT_FD="${fd}"
  REDGRES_TRUSTED_VAULT_PID="${shell_pid}"
}

redgres_open_legacy_vault_source_for_comparison() {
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
  REDGRES_LEGACY_COMPARE_FD="${fd}"
  REDGRES_LEGACY_COMPARE_PID="${shell_pid}"
}

redgres_adopt_legacy_vault_secret() {
  local env_file="${1:-/etc/redgres/redgres.env}"
  local canonical_dir="${2:-/etc/redgres/secrets}"
  local adoption_manifest="${3:-/etc/redgres/secrets/legacy-vault-secret.adopt}"
  local canonical="${canonical_dir}/legacy-vault-secret"
  local marker="${canonical_dir}/legacy-vault-secret.managed"
  local configured configured_source candidate manifest_fd manifest_path fd fd_path compare_fd compare_path tmp
  redgres_canonical_vault_credential_ready "${canonical}" "${marker}" && return 0
  [[ ! -e "${marker}" && ! -L "${marker}" ]] || return 1
  configured=''
  if [[ -e "${env_file}" || -L "${env_file}" ]]; then
    [[ -f "${env_file}" && ! -L "${env_file}" ]] || return 1
    configured="$(/usr/bin/grep -a '^REDGRES_LEGACY_VAULT_SECRET_FILE=' "${env_file}" 2>/dev/null | /usr/bin/tail -n1 || true)"
    # The unit of a newer version sets it itself, so the line does nothing.
    ! /usr/bin/grep -qs 'REDGRES_LEGACY_VAULT_SECRET_FILE=' "${REDGRES_UNIT_PATH:-/etc/systemd/system/redgres.service}" || configured=''
  fi
  if [[ ! -e "${adoption_manifest}" && ! -L "${adoption_manifest}" ]]; then
    [[ -z "${configured}" ]] && return 0
    return 1
  fi
  redgres_trusted_legacy_vault_source "${adoption_manifest}" || return 1
  manifest_fd="${REDGRES_TRUSTED_VAULT_FD}"
  manifest_path="/proc/${REDGRES_TRUSTED_VAULT_PID}/fd/${manifest_fd}"
  candidate="$(/usr/bin/cat "${manifest_path}" 2>/dev/null || true)"
  exec {manifest_fd}<&-
  [[ -n "${candidate}" && "${candidate}" == /* && "${candidate}" != *$'\n'* ]] || return 1
  redgres_trusted_legacy_vault_source "${candidate}" || return 1
  fd="${REDGRES_TRUSTED_VAULT_FD}"
  fd_path="/proc/${REDGRES_TRUSTED_VAULT_PID}/fd/${fd}"
  configured_source="${configured#REDGRES_LEGACY_VAULT_SECRET_FILE=}"
  if [[ -n "${configured}" && "${configured_source}" != "${candidate}" ]]; then
    if ! redgres_open_legacy_vault_source_for_comparison "${configured_source}"; then
      exec {fd}<&-
      return 1
    fi
    compare_fd="${REDGRES_LEGACY_COMPARE_FD}"
    compare_path="/proc/${REDGRES_LEGACY_COMPARE_PID}/fd/${compare_fd}"
    if ! redgres_same_file "${fd_path}" "${compare_path}"; then
      exec {compare_fd}<&-
      exec {fd}<&-
      return 1
    fi
    exec {compare_fd}<&-
  fi
  [[ ! -L "${canonical_dir}" ]] || { exec {fd}<&-; return 1; }
  /usr/bin/mkdir -p "${canonical_dir}" || { exec {fd}<&-; return 1; }
  redgres_chown_legacy_vault_secret_dir "${canonical_dir}" || { exec {fd}<&-; return 1; }
  /usr/bin/chmod 750 "${canonical_dir}" || { exec {fd}<&-; return 1; }
  if [[ -e "${canonical}" || -L "${canonical}" ]]; then
    [[ -f "${canonical}" && ! -L "${canonical}" ]] || { exec {fd}<&-; return 1; }
    [[ "$(redgres_vault_source_metadata "${canonical}" 2>/dev/null || true)" == '0:0:600' ]] || { exec {fd}<&-; return 1; }
    redgres_same_file "${fd_path}" "${canonical}" || { exec {fd}<&-; return 1; }
  else
    tmp="$(/usr/bin/mktemp "${canonical_dir}/legacy-vault-secret.XXXXXX")" || { exec {fd}<&-; return 1; }
    if ! /usr/bin/cat "${fd_path}" >"${tmp}" ||
      ! redgres_chown_legacy_vault_secret "${tmp}" ||
      ! /usr/bin/chmod 600 "${tmp}" ||
      ! /usr/bin/mv -fT "${tmp}" "${canonical}"; then
      /usr/bin/rm -f "${tmp}"
      exec {fd}<&-
      return 1
    fi
  fi
  exec {fd}<&-
  redgres_ensure_legacy_vault_secret "${canonical_dir}" || return 1
  /usr/bin/rm -f "${adoption_manifest}" || return 1
}

redgres_app_unit_runtime_lines() {
  local binary_path="$1"
  local source="${2:-/etc/redgres/secrets/legacy-vault-secret}"
  local marker="${3:-/etc/redgres/secrets/legacy-vault-secret.managed}"
  if redgres_canonical_vault_credential_ready "${source}" "${marker}"; then
    printf 'LoadCredential=legacy-vault-secret:%s\n' "${source}"
    # Not %d here: Ubuntu 22.04 has systemd 249, which does not know it.
    if redgres_binary_supports_systemd_vault_credential "${binary_path}"; then
      printf 'ExecStart=/usr/bin/env REDGRES_ENVIRONMENT=production REDGRES_LEGACY_VAULT_SECRET_FILE=${CREDENTIALS_DIRECTORY}/legacy-vault-secret %s serve\n' "${binary_path}"
    else
      printf '%s\n' 'RuntimeDirectory=redgres-vault' 'RuntimeDirectoryMode=0700'
      printf '%s\n' 'ExecStartPre=/usr/bin/install -m 0600 %d/legacy-vault-secret /run/redgres-vault/legacy-vault-secret'
      printf 'ExecStart=/usr/bin/env REDGRES_ENVIRONMENT=production REDGRES_LEGACY_VAULT_SECRET_FILE=/run/redgres-vault/legacy-vault-secret %s serve\n' "${binary_path}"
    fi
  else
    printf 'ExecStart=/usr/bin/env REDGRES_ENVIRONMENT=production REDGRES_LEGACY_VAULT_SECRET_FILE= %s serve\n' "${binary_path}"
  fi
}

redgres_assert_postgres_admin_password() {
  local pass="$1"
  [[ "${pass}" =~ ^[A-Za-z0-9+/]{32}$ ]]
}

redgres_postgres_control_sql() {
  local pass="$1"
  redgres_assert_postgres_admin_password "${pass}" || redgres_die 'postgres passfile has an invalid generated value'
  cat <<EOSQL
DO \$\$
BEGIN
  IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'redgres_admin') THEN
    ALTER ROLE redgres_admin WITH LOGIN CREATEDB CREATEROLE NOSUPERUSER NOREPLICATION PASSWORD \$redgres\$${pass}\$redgres\$;
  ELSE
    CREATE ROLE redgres_admin LOGIN CREATEDB CREATEROLE NOSUPERUSER NOREPLICATION PASSWORD \$redgres\$${pass}\$redgres\$;
  END IF;
END
\$\$;
GRANT CONNECT ON DATABASE postgres TO redgres_admin;
GRANT pg_use_reserved_connections TO redgres_admin;
SELECT 'CREATE DATABASE database_console_vault OWNER redgres_admin'
WHERE NOT EXISTS (SELECT 1 FROM pg_database WHERE datname = 'database_console_vault')\gexec
ALTER DATABASE database_console_vault OWNER TO redgres_admin;
REVOKE CONNECT ON DATABASE database_console_vault FROM PUBLIC;
\connect database_console_vault
REVOKE ALL ON SCHEMA public FROM PUBLIC;
CREATE TABLE IF NOT EXISTS public.project_credentials (
  role_name text PRIMARY KEY,
  encrypted_password text NOT NULL,
  updated_at timestamptz NOT NULL DEFAULT now()
);
ALTER TABLE public.project_credentials OWNER TO redgres_admin;
CREATE TABLE IF NOT EXISTS public.redis_credentials (
  username text PRIMARY KEY,
  encrypted_password text NOT NULL,
  updated_at timestamptz NOT NULL DEFAULT now()
);
ALTER TABLE public.redis_credentials OWNER TO redgres_admin;
EOSQL
}

redgres_postgres_control_exec() {
  /usr/sbin/runuser -u postgres -- /usr/bin/env PGOPTIONS='-c search_path=pg_catalog' /usr/bin/psql -q -d postgres -v ON_ERROR_STOP=1
}

redgres_run_postgres_control_sql() {
  local pass="$1"
  redgres_postgres_control_sql "${pass}" | redgres_postgres_control_exec
}

redgres_create_postgres_admin() {
  local passfile='/etc/redgres/postgres.pass' pass
  redgres_write_generated_secret "${passfile}"
  [[ -f "${passfile}" && ! -L "${passfile}" ]] || redgres_die 'postgres passfile is not trusted'
  /usr/bin/chown redgres:redgres "${passfile}"
  /usr/bin/chmod 600 "${passfile}"
  pass="$(/usr/bin/cat "${passfile}")"
  redgres_assert_postgres_admin_password "${pass}" || redgres_die 'postgres passfile has an invalid generated value'
  redgres_assert_fresh_vault_env_path || redgres_die 'fresh install vault secret path does not match the managed path'
  redgres_ensure_legacy_vault_secret
  local log
  log="$(/usr/bin/mktemp "${REDGRES_RUN_DIR:-/tmp}/redgres-cmd.XXXXXX")" || redgres_die 'postgres admin role failed'
  REDGRES_COMMAND_OUTPUT="${log}"
  # shellcheck disable=SC2064
  trap "rm -f $(printf '%q' "${log}")" RETURN
  if redgres_run_postgres_control_sql "${pass}" >"${log}" 2>&1
  then
    /usr/bin/rm -f "${log}"
    redgres_log 'postgres control role and encrypted vault ready (password not logged)'
    return 0
  fi
  redgres_file_failed "${log}"
  /usr/bin/rm -f "${log}"
  redgres_die 'postgres admin role failed'
}

# The journal has the answers, and --yes also works where nobody can be asked.
redgres_live_resume_command() {
  local command
  printf -v command '%q ' "${script_dir}/install.sh" --yes ${release_tarball:+--release-tarball "${release_tarball}"}
  redgres_sudo
  printf '%s' "${command% }"
}

# The command that goes on after a failure. The script that started this one names its own,
# because it takes its folder away when it ends.
redgres_continue_command() {
  if [[ -n "${REDGRES_INSTALL_AGAIN:-}" ]]; then
    printf '%s' "${REDGRES_INSTALL_AGAIN}" | LC_ALL=C /usr/bin/tr -d '\000-\037\177'
  else
    redgres_live_resume_command
  fi
}

redgres_live_install_on_exit() {
  local rc="$1" stage command=''
  trap - EXIT
  # Another Ctrl+C now would leave the terminal without its cursor.
  trap '' HUP INT TERM
  # An interrupted command had no chance to hand over what it wrote.
  [[ ! -f "${REDGRES_COMMAND_OUTPUT:-}" ]] || redgres_file_to_log "${REDGRES_COMMAND_OUTPUT}"
  [[ -z "${REDGRES_COMMAND_OUTPUT:-}" ]] || /usr/bin/rm -f -- "${REDGRES_COMMAND_OUTPUT}"
  [[ -z "${REDGRES_LIVE_DOWNLOAD_DIR:-}" ]] || /usr/bin/rm -rf -- "${REDGRES_LIVE_DOWNLOAD_DIR}"
  if [[ "${rc}" -ne 0 && "${REDGRES_CANCELLED:-0}" -ne 1 ]]; then
    REDGRES_LOG_PREFIX=''
    if [[ "$(redgres_journal_get state || true)" == 'incomplete' ]]; then
      stage="$(redgres_journal_get stage || true)"
      command="$(redgres_continue_command)"
      redgres_to_log "The installation stopped (step: ${stage:-start}, status ${rc})."
    fi
    if [[ "${REDGRES_SCREEN}" == live ]]; then
      redgres_screen_end failed
      redgres_failure "${rc}" "${command}" || true
    elif [[ -n "${command}" ]]; then
      {
        printf '\nThe install stopped before it finished (step: %s). Nothing was removed.\n' "${stage:-start}"
        printf 'Fix the problem shown above, then continue where it stopped with:\n  %s\n' "${command}"
        [[ -z "${REDGRES_LOG_FD}" ]] || printf 'Full log: %s\n' "$(redgres_install_log)"
      } >&2 || true
    fi
  fi
  redgres_screen_close
  redgres_log_close
  exit "${rc}"
}

redgres_live_install_traps() {
  trap 'redgres_live_install_on_exit "$?"' EXIT
  # A dropped SSH session must still print and record where it stopped.
  trap 'exit 129' HUP
  trap 'exit 130' INT
  trap 'exit 143' TERM
}

# The version of the archive that is there, or of the one that will be downloaded. It
# stays the same when the installation goes on later.
redgres_name_release() {
  local version
  if [[ -n "${release_tarball:-}" ]]; then
    version="$(redgres_version_from_release_basename "${release_tarball##*/}" 2>/dev/null || true)"
    REDGRES_RELEASE="${version}"
  elif [[ -z "${REDGRES_RELEASE:-}" && -x /usr/bin/curl ]]; then
    REDGRES_RELEASE="$(redgres_latest_release_version 5 2>/dev/null || true)"
  fi
  [[ "${REDGRES_RELEASE:-}" =~ ^[0-9]+\.[0-9]+\.[0-9]+(-dev\.[0-9a-f]{8})?$ ]] || REDGRES_RELEASE=''
}

# The console of an older release would refuse these versions at the very end, and they cannot
# be changed then. A clone can be ahead of the newest release.
redgres_refuse_unknown_versions() {
  [[ "${postgres_version}" == 19 || "${redis_version}" == 8.12 ]] || return 0
  [[ "${REDGRES_RELEASE:-}" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ &&
    "$(printf '%s\n' "${REDGRES_RELEASE}" 1.4.0 | /usr/bin/sort -V | /usr/bin/tail -n 1)" == 1.4.0 ]] || return 0
  redgres_die "Redgres ${REDGRES_RELEASE} does not know PostgreSQL 19 and Redis 8.12. Choose PostgreSQL 18 and Redis 8.2, or install a newer release. Nothing was changed"
}

redgres_live_title() {
  REDGRES_TITLE="Redgres${REDGRES_RELEASE:+ ${REDGRES_RELEASE}}"
  REDGRES_TITLE_NOTE="$(redgres_system_title)"
  redgres_to_log "${REDGRES_TITLE} on ${REDGRES_TITLE_NOTE} (${REDGRES_OS_CODENAME:-}, $(/usr/bin/uname -r))"
  # The script that started this one has shown it already.
  [[ "${REDGRES_INSTALL_TITLE_SHOWN:-}" != 1 ]] || return 0
  if [[ "${REDGRES_SCREEN}" == live ]]; then
    redgres_ui ui_title "${REDGRES_TITLE}" "${REDGRES_TITLE_NOTE}"
  else
    printf '\n  %s on %s\n' "${REDGRES_TITLE}" "${REDGRES_TITLE_NOTE}"
  fi
}

# What the packages, the images and two empty databases take, with room to start with.
# An installation takes 2.6 GB, and the logs may have 1 GB. The images ask for 2340 MB of it
# before they come, so the packages and updates may take 1600. With a new kernel they take 900.
REDGRES_MIN_DISK_MB=4000
REDGRES_MIN_MEMORY_MB=900

redgres_refuse_small_server() {
  local dir free memory
  for dir in /usr /var/lib; do
    free="$(redgres_free_mb "${dir}")"
    [[ ! "${free}" =~ ^[0-9]+$ ]] || ((free >= REDGRES_MIN_DISK_MB)) ||
      redgres_die "The disk is too full: ${dir} has ${free} MB free, and Redgres needs $((REDGRES_MIN_DISK_MB / 1000)) GB. Nothing was changed"
  done
  # A Docker that was here first can have its images on a disk of their own.
  redgres_images_fit "$(redgres_redis_image_pin "${redis_version:-8.12}")" "$(redgres_redisinsight_image_pin)" "$(redgres_pgadmin_image_pin)" ||
    redgres_die "The disk is too full for the images of Docker: ${REDGRES_ROOM}. Nothing was changed"
  memory="$(/usr/bin/awk '/^MemTotal:/ { print int($2 / 1024) }' /proc/meminfo)" || memory=''
  [[ ! "${memory}" =~ ^[0-9]+$ ]] || ((memory >= REDGRES_MIN_MEMORY_MB)) ||
    redgres_die "This server has ${memory} MB of memory. PostgreSQL, Redis and the console need 1 GB, and with websites 2 GB or more. Nothing was changed"
}

# Everything that can refuse this server comes before the first question, so nobody
# answers for nothing.
redgres_look_at_server() {
  if [[ "${REDGRES_SCREEN}" == live ]]; then
    redgres_wait_line 'Looking at this server'
  else
    printf '\n  Looking at this server\n'
  fi
  redgres_refuse_while_restoring
  redgres_refuse_foreign_postgres
  pgbouncer_mode="${pgbouncer_mode:-fresh}" redgres_refuse_foreign_pgbouncer
  redgres_docker_preflight
  pgbouncer_mode="${pgbouncer_mode:-fresh}" redgres_live_preflight_ports
  # On a run that goes on, most of it is there already.
  [[ "${REDGRES_INSTALL_RESUME}" -eq 1 ]] || redgres_refuse_small_server
  redgres_note 'package lists'
  redgres_package_refresh ||
    redgres_die "$(redgres_package_refresh_command) failed, so nothing can be installed. Does this server reach the internet?"
  if redgres_may_ask; then
    redgres_note 'waiting updates'
    redgres_count_updates
    redgres_log "updates of the system: ${REDGRES_UPDATES} waiting, ${REDGRES_UPDATES_SECURITY} for security"
  fi
  redgres_screen_end 'done'
  ui_forget
}

# The steps that are shown, each with about the seconds it takes on a small server. The
# percentage comes from them.
# The weights are the seconds that each step took on Ubuntu 24.04 with fast downloads. The
# one of the database tools is reckoned: Redis Insight 3.12 loads 406 MB, and 3.8 loaded 111.
redgres_live_steps() {
  local -a steps=()
  if [[ "${system_update}" == yes ]] && ! redgres_journal_started packages; then
    steps+=('system|System updates|System updated|40')
  fi
  steps+=('packages|Packages|Packages|40'
    "redis|Redis ${redis_version}|Redis ${redis_version}|12"
    "postgres|PostgreSQL ${postgres_version}|PostgreSQL ${postgres_version}|15")
  [[ "${pgbouncer_mode}" != fresh ]] || steps+=('pgbouncer|PgBouncer|PgBouncer|2')
  steps+=('tools|Database tools|Database tools|95'
    'network|Network tools|Network tools|25'
    'application|Console|Console|10')
  redgres_steps "${steps[@]}"
}

# Before its container is made, so that the screen can say how far the download is. If
# this does not work twice, Docker Compose downloads it as before, and nobody can say how
# far that is. ARGS: IMAGE PART NAME. Goes on to PART, where the container starts.
redgres_live_pull() {
  local attempt
  redgres_need_room "${3:-Redis}" "$1"
  if redgres_live; then
    for attempt in 1 2; do
      ((attempt == 1)) || /usr/bin/sleep "${REDGRES_PULL_RETRY_SLEEP:-5}"
      if redgres_pull_image "$1"; then
        redgres_part "$2" "starting${3:+ $3}"
        return 0
      fi
      redgres_log "${1%%@*} was not downloaded, try ${attempt}"
    done
    redgres_log 'Docker Compose tries it now'
  fi
  redgres_part "$2" "downloading${3:+ $3}"
}

redgres_live_install() {
  [[ "${mode}" == "fresh-postgres" ]] || redgres_not_implemented 'live existing-postgres is not implemented'
  [[ "${redis_mode}" == "fresh" ]] || redgres_not_implemented 'live existing redis is not implemented'
  case "${pgbouncer_mode}" in
    disabled|fresh|'') ;;
    *) redgres_not_implemented 'live existing pgbouncer is not implemented' ;;
  esac

  redgres_require_root
  redgres_assert_fresh_vault_env_path || redgres_die 'fresh install requires REDGRES_LEGACY_VAULT_SECRET_FILE to be absent from redgres.env'
  redgres_read_os
  redgres_require_amd64
  if [[ -n "${release_tarball:-}" ]]; then
    redgres_update_verify_checksum "${release_tarball}"
  fi
  redgres_live_install_traps
  redgres_screen_open
  redgres_journal_begin
  redgres_log_open
  [[ "${REDGRES_SERVER_RESTARTED:-0}" -eq 0 ]] || redgres_package_forget_lists
  redgres_name_release
  redgres_live_title
  redgres_look_at_server
  redgres_show_warnings
  if redgres_may_ask; then
    redgres_ask_selection
  fi
  redgres_recommended_answers
  redgres_check_selection 1
  redgres_remember_bootstrap_source
  if redgres_may_ask; then
    redgres_ask_to_start
    # The server was looked at for what the options said, and that can be another answer now.
    redgres_refuse_foreign_postgres
    redgres_refuse_foreign_pgbouncer
    redgres_live_preflight_ports
  fi
  redgres_refuse_unknown_versions

  REDGRES_LOG_PREFIX='    '
  redgres_live_steps
  redgres_to_log "os=${REDGRES_OS_ID} ${REDGRES_OS_VERSION_ID} (${REDGRES_OS_CODENAME}) postgres=${postgres_version} redis=${redis_version} pgbouncer=${pgbouncer_mode} terminal=${terminal_choice} system-update=${system_update}"
  if [[ "${REDGRES_INSTALL_RESUME}" -eq 1 ]]; then
    local stopped_at
    stopped_at="$(redgres_journal_get stage || true)"
    redgres_log "resuming the unfinished install (stopped at: ${stopped_at:-start}); finished steps are checked again"
  fi
  REDGRES_LIVE_INSTALL_ACTIVE=1
  redgres_journal_start
  redgres_maybe_set_hostname

  # What was here first. Before the first package, and once.
  redgres_record_postgres_packages
  redgres_record_cloudflared_package
  redgres_record_repository postgres_repository /etc/apt/sources.list.d/pgdg.sources
  if redgres_is_rhel; then
    redgres_record_repository cloudflared_repository /etc/yum.repos.d/cloudflared.repo
  else
    redgres_record_repository cloudflared_repository /etc/apt/sources.list.d/cloudflared.list
  fi
  # Before the first package, so the installation has it, too.
  redgres_make_swap

  if [[ "${system_update}" == yes ]] && ! redgres_journal_started packages; then
    redgres_live_system_update
  fi
  redgres_live_packages
  redgres_live_redis
  redgres_live_postgres
  redgres_live_pgbouncer
  redgres_live_tools
  redgres_live_network
  redgres_live_application
  redgres_finish
}

redgres_finish_interrupted_packages() {
  [[ "${REDGRES_INSTALL_RESUME}" -eq 1 ]] || return 0
  redgres_package_finish_interrupted || redgres_die 'the packages of the run that was cut off could not be finished'
  ! redgres_is_rhel || redgres_firewalld_finish_interrupted
}

redgres_live_system_update() {
  redgres_step system
  redgres_journal_stage system
  redgres_finish_interrupted_packages
  redgres_part 100
  redgres_upgrade_system || redgres_die 'The updates of the system could not be installed. To install Redgres without them, add --system-update no'
}

redgres_live_packages() {
  local pkg tool packages pgbouncer upto=36
  tool="$(redgres_package_tool) failed"
  redgres_step packages
  redgres_journal_stage packages
  redgres_finish_interrupted_packages
  redgres_part 3
  redgres_package_candidate python3 >/dev/null || redgres_die 'python3 package is unavailable'
  redgres_package_install python3 || redgres_die "${tool}"
  [[ -x /usr/bin/python3 ]] || redgres_die 'python3 runtime is unavailable'
  redgres_part 5
  redgres_install_base_packages || redgres_die "${tool}"
  redgres_part 13
  redgres_enable_postgres_repository || redgres_die 'the repository of the PostgreSQL project could not be set up'
  redgres_part 28 'package lists'
  redgres_package_refresh || redgres_die "$(redgres_package_refresh_command) failed"
  redgres_part 31
  redgres_newest_postgres_common || redgres_die "${tool}"
  if [[ "${pgbouncer_mode}" == "fresh" ]]; then # the sooner it is refused, the less is left behind
    pgbouncer="$(redgres_package_candidate pgbouncer)" || redgres_die 'the package sources have no PgBouncer'
    redgres_pgbouncer_is_tested "${pgbouncer}" ||
      redgres_die "the package sources have PgBouncer ${pgbouncer}, and Redgres needs $(redgres_lowest_pgbouncer) or newer. It comes from the PostgreSQL project: look at the package sources of this server"
  fi
  packages="$(redgres_postgres_packages "${postgres_version}")"
  for pkg in $(/usr/bin/tac <<<"${packages}"); do
    # The server comes last and takes longest.
    [[ "${pkg}" != "${packages%%$'\n'*}" ]] || upto=56
    redgres_part "${upto}"
    redgres_package_install "${pkg}" || redgres_die "${tool}"
    upto=40
  done
  redgres_part 93
  redgres_install_docker_packages || redgres_die "${tool}"
  redgres_part 100
  if [[ "${pgbouncer_mode}" == "fresh" ]]; then
    redgres_manifest_set pgbouncer 1
    redgres_package_install pgbouncer || redgres_die "${tool}"
  fi
  # A new kernel leaves nearly 1 GB of them behind, and the images need that room.
  redgres_package_clean || redgres_log 'the downloaded package files were not removed'
  redgres_ensure_identity
}

# The image for an installation that goes on. A restore of everything may have moved Redis to
# a newer series meanwhile, and an older Redis cannot read its files. ARG: IMAGE
redgres_newer_redis_image() {
  local here pattern='^redis:[0-9]+\.[0-9]+\.[0-9]+@sha256:[0-9a-f]{64}$'
  here="$(redgres_compose_images "${REDGRES_REDIS_COMPOSE_FILE:-/etc/redgres/redis-compose.yml}")"
  if [[ "${here}" =~ ${pattern} && "$(printf '%s\n' "${here%@*}" "${1%@*}" | /usr/bin/sort -V | /usr/bin/tail -n 1)" == "${here%@*}" ]]; then
    printf '%s' "${here}"
  else
    printf '%s' "$1"
  fi
}

redgres_live_redis() {
  local image series
  redgres_step redis
  redgres_journal_stage redis
  redgres_manifest_set redis_container redgres-redis
  image="$(redgres_newer_redis_image "$(redgres_redis_image_pin "${redis_version}")")"
  series="${image#redis:}"
  redgres_write_redis_conf "${series%.*}"
  redgres_part 5 'starting Docker'
  redgres_run_quiet 'docker enable' /usr/bin/systemctl enable docker || redgres_die 'docker enable failed'
  redgres_run_quiet 'docker start' /usr/bin/systemctl start docker || redgres_die 'docker did not start'
  redgres_wait_docker
  # firewalld does not wait for the disk when it writes the zone of Docker, and with an empty one
  # it does not start.
  /usr/bin/sync -f /etc 2>/dev/null || true
  redgres_load_images_again
  redgres_write_redis_compose "${image}"
  redgres_part 85
  redgres_live_pull "${image}" 100
  redgres_compose_up 'redis compose' /etc/redgres/redis-compose.yml || redgres_die 'The container of Redis could not be started'
  redgres_wait_redis_container
  redgres_redis_health
  redgres_redis_acl_save redgres-redis || redgres_die 'Redis cannot write its user file, so users would be lost at the next restart'
}

redgres_live_postgres() {
  redgres_step postgres
  redgres_journal_stage postgres
  redgres_part 65 'making the cluster'
  redgres_ensure_postgres_cluster
  redgres_postgres_memory
  redgres_postgres_limits "${postgres_version}" || redgres_log 'PostgreSQL: the limits for many websites are NOT set'
  redgres_part 95 'starting with TLS'
  redgres_enable_postgres_loopback_ssl
  redgres_postgres_health
  redgres_part 100 'account of the console'
  redgres_create_postgres_admin
}

redgres_live_pgbouncer() {
  redgres_journal_stage pgbouncer
  if [[ "${pgbouncer_mode}" == "fresh" ]]; then
    redgres_step pgbouncer
    redgres_configure_fresh_pgbouncer
  else
    redgres_log 'PgBouncer: skipped (disabled)'
  fi
  redgres_write_redis_admin_url
  redgres_write_default_env
  redgres_write_tls_targets "${postgres_version}" "${pgbouncer_mode}"
}

redgres_live_tools() {
  local insight pgadmin
  insight="$(redgres_redisinsight_image_pin)" pgadmin="$(redgres_pgadmin_image_pin)"
  redgres_step tools
  redgres_journal_stage tools
  # Both at once, so that nobody makes room for one and is then stopped by the other.
  redgres_need_room 'Redis Insight and pgAdmin' "${insight}" "${pgadmin}"
  redgres_part 68 'Redis Insight'
  redgres_live_pull "${insight}" 71 'Redis Insight'
  redgres_ensure_redisinsight
  redgres_part 98 'pgAdmin'
  redgres_live_pull "${pgadmin}" 100 'pgAdmin'
  redgres_ensure_pgadmin
}

redgres_live_network() {
  redgres_step network
  redgres_journal_stage firewall
  redgres_part 3 'firewall'
  redgres_install_bootstrap_firewall
  redgres_journal_stage domain
  if redgres_install_domain_runtime; then
    # The update of the application below brings the same again.
    REDGRES_SKIP_DOMAIN_PACKAGES=1
    # No packages come after these. Later the first look of redgres-care has the lock.
    redgres_part 100 'tidying up'
    redgres_package_clean || redgres_log 'the downloaded package files were not removed'
  else
    redgres_log 'domain runtime: units/packages not fully applied'
  fi
}

redgres_live_application() {
  local release_path
  redgres_step application
  redgres_journal_stage application
  redgres_part 40
  if [[ -n "${release_tarball:-}" ]]; then
    release_path="${release_tarball}"
    redgres_log 'release: local archive (--release-tarball)'
  else
    redgres_download_release "${REDGRES_RELEASE:-}"
    release_path="${REDGRES_RELEASE_ARCHIVE}"
  fi
  REDGRES_DOMAIN_PACKAGES_OPTIONAL=1
  REDGRES_EXPERT_TOOLS_OPTIONAL=1
  redgres_part 95 'starting'
  redgres_update_apply "${release_path}" "${REDGRES_INSTALL_RESUME}"
  redgres_part 100 'tidying up'
  redgres_record_resolved_packages
  [[ "${REDGRES_SKIP_DOMAIN_PACKAGES:-}" == 1 ]] || redgres_package_clean || redgres_log 'the downloaded package files were not removed'
  redgres_log "live install result=installed mode=${mode} postgres=${postgres_version} redis=${redis_version} pgbouncer=${pgbouncer_mode} os=${REDGRES_OS_CODENAME}"
  if redgres_database_open; then
    redgres_log 'PostgreSQL is open to other computers, as the console set it before this run'
  else
    redgres_log "listeners bound to 127.0.0.1 only; $(redgres_firewall_name) public DB ports not opened"
  fi
}
