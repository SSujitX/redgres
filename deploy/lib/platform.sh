#!/usr/bin/env bash
# What differs between the systems Redgres installs on (ADR-021). The rest of the
# installer asks here and never looks at the name of a system. What AlmaLinux needs
# is in platform_rhel.sh. Needs common.sh, and mutate.sh for installing packages.
# The libraries share variables, which this check cannot see in one file.
# shellcheck disable=SC2034,SC2154
set -euo pipefail

# Only systems that passed the rehearsal of ADR-021.
REDGRES_SYSTEMS='Ubuntu 22.04, 24.04 or 26.04, Debian 12 or 13, or AlmaLinux 9 or 10'

redgres_resolve_os_release() {
  local etc="${1:-/etc/os-release}"
  local usr="${2:-/usr/lib/os-release}"
  if [[ -f "${etc}" && ! -L "${etc}" ]]; then
    printf '%s' "${etc}"
    return 0
  fi
  if [[ -L "${etc}" || ! -e "${etc}" ]]; then
    if [[ -f "${usr}" && ! -L "${usr}" ]]; then
      printf '%s' "${usr}"
      return 0
    fi
  fi
  return 1
}

# Prints the family of a system Redgres installs on and stops on any other, also on
# relatives that only claim to be alike (ID_LIKE). AlmaLinux has no codename, and its
# minor versions count as their major. ARGS: ID VERSION_ID CODENAME [NAME]
redgres_system_family() {
  case "$1 $2 $3" in
    'ubuntu 22.04 jammy' | 'ubuntu 24.04 noble' | 'ubuntu 26.04 resolute' | 'debian 12 bookworm' | 'debian 13 trixie')
      printf '%s' debian
      ;;
    'almalinux 9 ' | 'almalinux 9.'[0-9]*' ' | 'almalinux 10 ' | 'almalinux 10.'[0-9]*' ')
      printf '%s' rhel
      ;;
    *) redgres_die "Redgres does not install on this system (${4:-${1:-unknown} ${2}}). It needs ${REDGRES_SYSTEMS}. Nothing was changed" ;;
  esac
}

redgres_read_os() {
  local os_file
  os_file="$(redgres_resolve_os_release)" || redgres_die 'os-release is not trusted'
  redgres_validate_trusted_path 'os-release' "${os_file}" file
  # shellcheck disable=SC1090
  . "${os_file}"
  REDGRES_OS_FAMILY="$(redgres_system_family "${ID:-}" "${VERSION_ID:-}" "${VERSION_CODENAME:-}" "${PRETTY_NAME:-}")" || exit 1
  REDGRES_OS_ID="${ID}"
  REDGRES_OS_VERSION_ID="${VERSION_ID}"
  REDGRES_OS_CODENAME="${VERSION_CODENAME:-el${VERSION_ID%%.*}}"
}

# Whether this is AlmaLinux. An update asks this too and must not stop on a system
# that is not in the list above any more, so everything unknown counts as Debian.
redgres_is_rhel() {
  local os_file
  if [[ -z "${REDGRES_OS_FAMILY:-}" ]]; then
    REDGRES_OS_FAMILY=debian
    # shellcheck disable=SC1090
    if os_file="$(redgres_resolve_os_release)" && [[ "$(. "${os_file}" && printf '%s' "${ID:-}")" == almalinux ]]; then
      REDGRES_OS_FAMILY=rhel
    fi
  fi
  [[ "${REDGRES_OS_FAMILY}" == rhel ]]
}

# The system in the words of its makers, for the first line of the screen.
redgres_system_title() {
  local name="${REDGRES_OS_ID:-}"
  case "${name}" in
    ubuntu) name=Ubuntu ;;
    debian) name=Debian ;;
    almalinux) name=AlmaLinux ;;
  esac
  printf '%s %s' "${name}" "${REDGRES_OS_VERSION_ID:-}"
}

redgres_os_architecture() {
  if redgres_is_rhel; then
    # What the system was built for: AlmaLinux 10 has one for older processors too,
    # which has no packages of the PostgreSQL project.
    /usr/bin/rpm -q --qf '%{ARCH}' rpm
  else
    /usr/bin/dpkg --print-architecture
  fi
}

# --- packages ---

# The program that installs packages, for messages.
redgres_package_tool() {
  redgres_is_rhel && printf 'dnf' || printf 'apt-get'
}

redgres_package_refresh_command() {
  redgres_is_rhel && printf 'dnf makecache' || printf 'apt-get update'
}

# A full uninstall of an older Redgres left this entry without its key. apt-get update reports
# errors for it, and fails when it has no saved lists. ARGS: [FILE]
redgres_drop_dead_pgdg() {
  local src="${1:-/etc/apt/sources.list.d/pgdg.sources}" key
  key="$(/usr/bin/sed -n 's/^Signed-By: //p' "${src}" 2>/dev/null)" || return 0
  [[ "${key}" == /*/apt.postgresql.org.* && ! -e "${key}" ]] || return 0
  /usr/bin/rm -f "${src}"
  redgres_log "removed ${src}: its key is gone"
}

redgres_package_refresh() {
  if redgres_is_rhel; then redgres_dnf makecache; else redgres_drop_dead_pgdg && redgres_apt_get update; fi
}

# --- updates of the system ---

# Counts what an upgrade would install now. Sets REDGRES_UPDATES and, where the system
# says so, REDGRES_UPDATES_SECURITY. Counts like the console does (internal/carejob).
redgres_count_updates() {
  local text='' found=''
  REDGRES_UPDATES=0 REDGRES_UPDATES_SECURITY=0
  if redgres_is_rhel; then
    text="$(redgres_dnf_run -q repoquery --upgrades --latest-limit=1 --qf '%{name}.%{arch}' 2>/dev/null)" || return 0
    REDGRES_UPDATES="$(LC_ALL=C /usr/bin/sort -u <<<"${text}" | /usr/bin/grep -c '\.' || true)"
    text="$(redgres_dnf_run -q repoquery --upgrades --security --latest-limit=1 --qf '%{name}.%{arch}' 2>/dev/null)" || return 0
    REDGRES_UPDATES_SECURITY="$(LC_ALL=C /usr/bin/sort -u <<<"${text}" | /usr/bin/grep -c '\.' || true)"
  else
    text="$("$(redgres_apt_bin)" -s --with-new-pkgs upgrade </dev/null 2>/dev/null)" || return 0
    found="$(/usr/bin/awk '/^Inst / { all++; if ($0 ~ /(Ubuntu|UbuntuESM|UbuntuESMApps|Debian-Security|Debian):[0-9.]*\/[a-z0-9-]+-security[ ,)]/) security++ }
      END { print all + 0, security + 0 }' <<<"${text}")"
    REDGRES_UPDATES="${found% *}" REDGRES_UPDATES_SECURITY="${found#* }"
  fi
}

# Changed configuration files stay as they are. Never another release of the system,
# never a restart, and nothing that is installed goes.
redgres_upgrade_system() {
  if redgres_is_rhel; then redgres_dnf upgrade; else redgres_apt_get upgrade --with-new-pkgs -y; fi
}

# The package files that were downloaded, which nothing needs any more.
redgres_package_clean() {
  if redgres_is_rhel; then redgres_dnf clean packages; else redgres_apt_get clean; fi
}

# Whether an update only counts after the server was restarted.
redgres_restart_wanted() {
  local text newest
  if ! redgres_is_rhel; then
    [[ -e "${REDGRES_RUN_DIR:-/run}/reboot-required" ]] || return 1
    return 0
  fi
  text="$(redgres_dnf_run -C -q needs-restarting -r 2>/dev/null || true)"
  [[ "${text}" != *'Reboot is required'* ]] || return 0
  [[ "${text}" != *'Reboot should not be necessary'* ]] || return 1
  # That is a plugin and can be missing. The newest kernel comes first, and one that does
  # not run waits for a restart. A kernel from elsewhere is in no package.
  text="$(/usr/bin/rpm -q --last kernel-core 2>/dev/null || true)"
  newest="${text%%[[:space:]]*}"
  [[ "${text}" == *"kernel-core-$(/usr/bin/uname -r)"* && "${newest}" != "kernel-core-$(/usr/bin/uname -r)" ]]
}

# --- installing ---

# Prints the version that would be installed; fails when there is none.
redgres_package_candidate() {
  if redgres_is_rhel; then redgres_dnf_candidate "$1"; else redgres_apt_candidate "$1"; fi
}

# Everything that comes with it goes into a record (state.sh), for the uninstall.
# ARGS: PACKAGE [newest], see redgres_apt_install.
redgres_package_install() {
  local rc=0
  redgres_record_start "$1"
  if redgres_is_rhel; then redgres_dnf_install "$1" || rc=$?; else redgres_apt_install "$@" || rc=$?; fi
  redgres_record_end "$1"
  return "${rc}"
}

redgres_package_installed() {
  if redgres_is_rhel; then
    /usr/bin/rpm -q --quiet "$1" 2>/dev/null
  else
    [[ "$(/usr/bin/dpkg-query -W -f '${Status}' "$1" 2>/dev/null || true)" == *'install ok installed'* ]]
  fi
}

# Fails when the package is not installed.
redgres_package_version() {
  if redgres_is_rhel; then
    redgres_rpm_version "$1"
  else
    /usr/bin/dpkg-query -W -f '${Version}' "$1"
  fi
}

# Lists that came just before a power cut can be empty files, and neither apt nor dnf gets over
# that by itself.
redgres_package_forget_lists() {
  if redgres_is_rhel; then
    /usr/bin/rm -rf /var/cache/dnf/*
  else
    /usr/bin/find /var/lib/apt/lists -type f ! -name lock -delete
  fi
}

redgres_package_finish_interrupted() {
  if redgres_is_rhel; then redgres_dnf_finish_interrupted; else redgres_dpkg_finish_interrupted; fi
}

# The programs the installer itself needs, before it can add a repository.
redgres_install_base_packages() {
  if redgres_is_rhel; then
    redgres_rhel_base_packages
  else
    redgres_package_install ca-certificates && redgres_package_install curl
  fi
}

# --- PostgreSQL and PgBouncer ---

# The server first. On Debian it brings the extensions along that AlmaLinux has in
# contrib, such as pg_trgm. ARGS: MAJOR
redgres_postgres_packages() {
  if redgres_is_rhel; then
    printf '%s\n' "postgresql$1-server" "postgresql$1-contrib" "postgresql$1"
  else
    printf '%s\n' "postgresql-$1" "postgresql-client-$1"
  fi
}

# For an update: a backup whose databases use such an extension can only come back
# where it is installed.
redgres_ensure_postgres_extensions() {
  local major
  redgres_is_rhel || return 0
  major="$(/usr/bin/sed -n 's#^postgres_cluster=\([0-9]*\)/main$#\1#p' "${REDGRES_ETC_DIR:-/etc/redgres}/tls-targets" 2>/dev/null || true)"
  [[ -z "${major}" ]] || redgres_rhel_add_contrib "${major}"
}

# What the page Activity of the console reads (ADR-035). pg_read_all_stats shows
# redgres_admin what every session does and changes nothing: without it, PostgreSQL hides
# those of other roles. Where PostgreSQL counts its queries, the counters are made
# readable in its own database, which no project can write. internal/carejob does the
# same when the owner turns that on later.
redgres_activity_sql() {
  cat <<'EOSQL'
SET lock_timeout = '10s';
SET statement_timeout = '60s';
SELECT EXISTS (SELECT FROM pg_catalog.pg_roles WHERE rolname = 'redgres_admin')
  AND pg_catalog.current_setting('server_version_num')::int / 10000 = :major AS ours \gset
\if :ours
GRANT pg_read_all_stats TO redgres_admin;
SELECT EXISTS (SELECT FROM pg_catalog.pg_settings WHERE name = 'pg_stat_statements.max') AS counts \gset
\if :counts
BEGIN;
SELECT NOT EXISTS (SELECT FROM pg_catalog.pg_extension WHERE extname = 'pg_stat_statements') AS missing \gset
\if :missing
CREATE SCHEMA IF NOT EXISTS redgres_stats AUTHORIZATION postgres;
REVOKE ALL ON SCHEMA redgres_stats FROM PUBLIC;
CREATE EXTENSION pg_stat_statements WITH SCHEMA redgres_stats;
\endif
SELECT pg_catalog.format('GRANT USAGE ON SCHEMA %I TO redgres_admin', n.nspname)
  FROM pg_catalog.pg_extension e JOIN pg_catalog.pg_namespace n ON n.oid = e.extnamespace
  WHERE e.extname = 'pg_stat_statements' \gexec
COMMIT;
\endif
\endif
EOSQL
}

# ARGS: MAJOR
redgres_activity_exec() {
  redgres_activity_sql |
    /usr/bin/timeout 90 /usr/sbin/runuser -u postgres -- /usr/bin/env PGCONNECT_TIMEOUT=10 PGOPTIONS='-c client_min_messages=warning -c search_path=pg_catalog' \
      /usr/bin/psql -X -q -d postgres -v ON_ERROR_STOP=1 -v "major=$1"
}

# For an installation and for an update. Only in the cluster that the installer made.
redgres_ensure_activity_rights() {
  local major
  major="$(/usr/bin/sed -n 's#^postgres_cluster=\([0-9]*\)/main$#\1#p' "${REDGRES_ETC_DIR:-/etc/redgres}/tls-targets" 2>/dev/null || true)"
  [[ -n "${major}" ]] || return 0
  redgres_run_quiet 'rights for the page Activity' redgres_activity_exec "${major}" && return 0
  redgres_log 'the page Activity: NOT set up, because PostgreSQL did not give the console the right to see all sessions. Everything else works; run the same command with --repair to try again'
  return 1
}

# The repository of the PostgreSQL project. No package may start a cluster of its own.
redgres_enable_postgres_repository() {
  if redgres_is_rhel; then
    redgres_rhel_enable_pgdg
  else
    redgres_package_install postgresql-common || return 1
    redgres_disable_auto_cluster
    redgres_enable_pgdg
  fi
}

# The postgresql-common of the system brought the key of that repository. Some versions of
# PostgreSQL are content with it, and then the one of the PostgreSQL project would wait as an
# update as soon as the installation is over. So it comes here, before the first server. An
# update of Redgres leaves it to the owner, who sees it on the page for updates (ADR-020).
redgres_newest_postgres_common() {
  local policy
  local -a left=()
  ! redgres_is_rhel || return 0
  # apt-get update calls it a success when a server does not answer. What came next would be
  # the PostgreSQL of the system, where it has that version. The lists can come from a mirror,
  # so this looks for a version of the project in one of them, and not for its address.
  policy="$(/usr/bin/apt-cache policy postgresql-common)" || return 1
  /usr/bin/awk '$NF == "Packages" { if (theirs) found = 1; next } $2 != "/var/lib/dpkg/status" { theirs = /\.pgdg/ }
    END { exit !found }' <<<"${policy}" ||
    redgres_die 'the package lists of the PostgreSQL project did not come. Does this server reach apt.postgresql.org?'
  # Both have to have the same version, so apt cannot renew one while the owner holds back the
  # other. A package that is held back is not "installed" for redgres_package_installed.
  if ! redgres_package_installed postgresql-common || ! redgres_package_installed postgresql-client-common; then
    redgres_log 'postgresql-common is held back, and stays as it is'
    return 0
  fi
  redgres_package_install postgresql-common newest || return 1
  # Only the postgresql-common of Debian 13 needs these three. The first one would wait as an
  # update, and that brings make with 57 MB. They go when they came with it: apt names what
  # nothing needs and nobody asked for, and the record has what was not here before.
  mapfile -t left < <("$(redgres_apt_bin)" -s autoremove </dev/null 2>/dev/null |
    /usr/bin/awk '$1 == "Remv" || $1 == "Purg" { print $2 }' |
    /usr/bin/grep -xE 'postgresql-common-dev|libipc-run-perl|libio-pty-perl' |
    /usr/bin/grep -Fx -f "$(redgres_state_dir)/brought" 2>/dev/null)
  [[ "${#left[@]}" -gt 0 ]] || return 0
  redgres_apt_get purge -y "${left[@]}" || return 1
  redgres_log "removed ${left[*]}: nothing needs it any more"
}

# ARGS: MAJOR
redgres_postgres_datadir() {
  if redgres_is_rhel; then
    printf '%s/var/lib/pgsql/%s/data' "${REDGRES_PG_ROOT:-}" "$1"
  else
    printf '%s/var/lib/postgresql/%s/main' "${REDGRES_PG_ROOT:-}" "$1"
  fi
}

# Whether something is in it. The package of PGDG makes the folder, but leaves it empty.
redgres_postgres_datadir_used() {
  local dir
  dir="$(redgres_postgres_datadir "$1")"
  [[ -e "${dir}" ]] || return 1
  ! redgres_is_rhel || [[ ! -d "${dir}" || -n "$(/usr/bin/ls -A "${dir}")" ]]
}

# Whether the server programs of any version are on this host.
redgres_postgres_programs_present() {
  if redgres_is_rhel; then
    compgen -G "${REDGRES_POSTGRES_BIN_ROOT:-/usr}/pgsql-*/bin/postgres" >/dev/null
  else
    [[ -d "${REDGRES_POSTGRES_BIN_ROOT:-/usr/lib/postgresql}" ]]
  fi
}

# For a message. ARGS: MAJOR
redgres_postgres_drop_command() {
  if redgres_is_rhel; then
    printf 'systemctl disable --now postgresql-%s; rm -r /var/lib/pgsql/%s/data /etc/postgresql/%s' "$1" "$1" "$1"
  else
    printf 'pg_dropcluster --stop %s main' "$1"
  fi
}

# ARGS: MAJOR ACTION (restart)
redgres_postgres_ctl() {
  if redgres_is_rhel; then
    /usr/bin/systemctl "$2" "postgresql-$1.service"
  else
    /usr/bin/pg_ctlcluster "$1" main "$2"
  fi
}

# ARG: MAJOR
redgres_postgres_unit() {
  if redgres_is_rhel; then
    printf 'postgresql-%s.service' "$1"
  else
    printf 'postgresql@%s-main.service' "$1"
  fi
}

redgres_pg_isready() {
  if redgres_is_rhel; then
    "/usr/pgsql-${postgres_version}/bin/pg_isready" "$@"
  else
    /usr/bin/pg_isready "$@"
  fi
}

# The account PgBouncer runs as, as its package made it.
redgres_pgbouncer_account() {
  redgres_is_rhel && printf 'pgbouncer' || printf 'postgres'
}

# Where PostgreSQL has its socket. Only its account can write there.
redgres_postgres_socket_dir() {
  printf '/var/run/postgresql'
}

# Where it can write its socket and its number.
redgres_pgbouncer_run_dir() {
  redgres_is_rhel && printf '/var/run/pgbouncer' || printf '/var/run/postgresql'
}

# PgBouncer writes its log beside the one of PostgreSQL, where on Debian it is at home.
redgres_prepare_pgbouncer_log() {
  local log=/var/log/postgresql/pgbouncer.log
  redgres_is_rhel || return 0
  [[ -e "${log}" ]] || /usr/bin/install -m 0640 -o pgbouncer -g postgres /dev/null "${log}"
}

# The certificate the databases start with. Debian makes it with ssl-cert.
redgres_snakeoil_cert() {
  redgres_is_rhel && printf '/etc/pki/tls/private/ssl-cert-snakeoil.pem' || printf '/etc/ssl/certs/ssl-cert-snakeoil.pem'
}

redgres_snakeoil_key() {
  redgres_is_rhel && printf '/etc/pki/tls/private/ssl-cert-snakeoil.key' || printf '/etc/ssl/private/ssl-cert-snakeoil.key'
}

redgres_make_snakeoil() {
  if redgres_is_rhel; then
    redgres_rhel_make_snakeoil "$(redgres_snakeoil_cert)" "$(redgres_snakeoil_key)"
  else
    redgres_package_install ssl-cert || return 1
    /usr/sbin/make-ssl-cert generate-default-snakeoil --force-overwrite >/dev/null
  fi
}

# --- certificates of the domain ---

# The timer that renews them.
redgres_certbot_timer() {
  redgres_is_rhel && printf 'certbot-renew.timer' || printf 'certbot.timer'
}

# For commands that are printed: a minimal Debian has no sudo, and root needs none.
redgres_sudo() {
  [[ ! -x /usr/bin/sudo ]] || printf 'sudo '
}

# The packages of the Docker engine, first the one whose version is reported.
# Debian 12 has an engine from 2023 and no Compose plugin, and AlmaLinux has none at
# all, so Docker's own are used.
redgres_docker_packages() {
  if redgres_is_rhel; then
    printf '%s\n' docker-ce docker-ce-cli containerd.io
    return $?
  fi
  case "${REDGRES_OS_ID:-} ${REDGRES_OS_VERSION_ID:-}" in
    'debian 12') printf '%s\n' docker-ce docker-ce-cli containerd.io ;;
    'debian 13') printf '%s\n' docker.io docker-cli ;;
    *) printf '%s\n' docker.io ;;
  esac
}

redgres_docker_compose_package() {
  if redgres_is_rhel; then
    printf '%s\n' docker-compose-plugin
    return $?
  fi
  case "${REDGRES_OS_ID:-} ${REDGRES_OS_VERSION_ID:-}" in
    'debian 12') printf '%s\n' docker-compose-plugin ;;
    'debian 13') printf '%s\n' docker-compose ;;
    *) printf '%s\n' docker-compose-v2 ;;
  esac
}

# Adds Docker's own repository where the packages above come from it. A host that
# already has it keeps its own entry: two with different keys stop apt.
redgres_enable_docker_repository() {
  local key='/etc/apt/keyrings/docker.asc' src='/etc/apt/sources.list.d/docker.sources'
  [[ "$(redgres_docker_compose_package)" == docker-compose-plugin ]] || return 0
  ! redgres_package_candidate docker-compose-plugin >/dev/null || return 0
  if redgres_is_rhel; then
    redgres_rhel_enable_docker
    return $?
  fi
  # https://docs.docker.com/engine/install/debian/
  redgres_install_signing_key https://download.docker.com/linux/debian/gpg 9DC858229FC7DD38854AE2D88D81803C0EBFCD88 "${key}" || return 1
  /usr/bin/cat >"${src}" <<EOF_SOURCE
Types: deb
URIs: https://download.docker.com/linux/debian
Suites: ${REDGRES_OS_CODENAME}
Architectures: ${REDGRES_OS_ARCH}
Components: stable
Signed-By: ${key}
EOF_SOURCE
  /usr/bin/chmod 644 "${src}"
  redgres_log "enabled Docker's own repository for ${REDGRES_OS_CODENAME}"
  redgres_apt_get update
}

# Prints the file with the PGDG signing key, which comes with postgresql-common. The one of
# Ubuntu 22.04 has it only inside its script. ARGS: [DIRECTORY OF THE PACKAGE] [OWN FILE]
redgres_pgdg_key() {
  local shipped="${1:-/usr/share/postgresql-common/pgdg}/apt.postgresql.org" own="${2:-/etc/apt/keyrings/apt.postgresql.org.asc}" key
  if [[ -f "${shipped}.asc" && ! -L "${shipped}.asc" ]]; then
    printf '%s' "${shipped}.asc"
    return 0
  fi
  key="$(/usr/bin/sed -n '/^-----BEGIN PGP PUBLIC KEY BLOCK-----$/,/^-----END PGP PUBLIC KEY BLOCK-----$/p' "${shipped}.sh")" || return 1
  [[ "${key}" == *'-----END PGP PUBLIC KEY BLOCK-----' ]] || return 1
  /usr/bin/install -d -m 0755 "$(/usr/bin/dirname "${own}")" || return 1
  printf '%s\n' "${key}" >"${own}.new" && /usr/bin/chmod 644 "${own}.new" && /usr/bin/mv -fT "${own}.new" "${own}" || return 1
  printf '%s' "${own}"
}

# The fingerprint of every primary key in a file, one per line.
redgres_key_fingerprints() {
  local home rc=0
  home="$(/usr/bin/mktemp -d)" || return 1
  /usr/bin/gpg --homedir "${home}" --batch --quiet --with-colons --show-keys "$1" 2>/dev/null |
    /usr/bin/awk -F: '$1 == "pub" { primary = 1 } $1 == "fpr" && primary { print $10; primary = 0 }' || rc=1
  /usr/bin/rm -rf -- "${home}"
  return "${rc}"
}

# Saves the key of a package repository when it is exactly the expected one and
# nothing else. A run that is killed leaves FILE.new, for the next one or the uninstaller.
# ARGS: URL FINGERPRINT FILE
redgres_install_signing_key() {
  local url="$1" fingerprint="$2" file="$3" tmp="$3.new"
  if redgres_is_rhel; then redgres_package_install gnupg2 || return 1; else redgres_package_install gpg || return 1; fi
  [[ ! -f "${file}" || "$(redgres_key_fingerprints "${file}")" != "${fingerprint}" ]] || return 0
  /usr/bin/install -d -m 0755 "$(/usr/bin/dirname "${file}")" || return 1
  if ! /usr/bin/curl -fsSL --proto '=https' --retry 3 --retry-connrefused --max-time 30 -o "${tmp}" "${url}"; then
    redgres_log "the signing key could not be downloaded: ${url}"
  elif [[ "$(redgres_key_fingerprints "${tmp}")" != "${fingerprint}" ]]; then
    redgres_log "the signing key at ${url} is not the expected one (${fingerprint})"
  elif /usr/bin/chmod 644 "${tmp}" && /usr/bin/sync "${tmp}" && /usr/bin/mv -fT "${tmp}" "${file}"; then
    return 0
  fi
  /usr/bin/rm -f "${tmp}"
  return 1
}
