#!/usr/bin/env bash
# Redgres uninstaller (DockLift-parity UX).
# Default: remove everything Redgres created on this host, and nothing else.
#
# Non-interactive (recommended for scripts):
#   curl -fsSL https://raw.githubusercontent.com/SSujitX/redgres/master/uninstall.sh | sudo bash -s -- -y
# Interactive (y/n prompt):
#   curl -fsSL https://raw.githubusercontent.com/SSujitX/redgres/master/uninstall.sh | sudo bash
#
# App binary only (preserve PostgreSQL, Redis, config, and data):
#   curl ... | sudo bash -s -- -y --app-only [--purge-config] [--purge-state]
#
# PostgreSQL clusters, Redis, and PgBouncer that Redgres did not create are always
# left alone unless --purge-all-databases is given.
set -uo pipefail
PATH=/usr/sbin:/usr/bin:/sbin:/bin

# Git clone detection (sourced by tests with REDGRES_UNINSTALL_FUNCTIONS_ONLY=1).
redgres_uninstall_is_git_checkout() {
  local dir="$1"
  [[ -n "${dir}" && "${dir}" == /* ]] || return 1
  case "${dir}" in
    /|/root|/home|/tmp|/opt|/usr|/var|/etc|/bin|/sbin) return 1 ;;
    /tmp/*|/opt/redgres|/opt/redgres/*) return 1 ;;
    */./*|*/../*|*/.|*/..) return 1 ;;
  esac
  [[ ! -L "${dir}" && -d "${dir}" ]] || return 1
  [[ -d "${dir}/.git" || -f "${dir}/.git" ]] || return 1
  [[ -f "${dir}/deploy/install.sh" && -f "${dir}/uninstall.sh" ]] || return 1
  return 0
}

redgres_uninstall_collect_git_checkouts() {
  local script="${BASH_SOURCE[0]:-}"
  local script_dir="" dir
  local -a found=() out=()
  local seen dup

  if [[ -n "${script}" ]]; then
    if [[ "${script}" == /* ]]; then
      script_dir="${script%/*}"
    else
      script_dir="$(pwd -P)/${script%/*}"
      script_dir="${script_dir%/.}"
    fi
    if [[ -d "${script_dir}" ]]; then
      script_dir="$(cd "${script_dir}" && pwd -P)" || script_dir=""
    else
      script_dir=""
    fi
    if redgres_uninstall_is_git_checkout "${script_dir}"; then
      found+=("${script_dir}")
    fi
  fi

  for dir in /root/redgres "${HOME}/redgres"; do
    if redgres_uninstall_is_git_checkout "${dir}"; then
      found+=("${dir}")
    fi
  done
  if [[ -n "${SUDO_USER:-}" && "${SUDO_USER}" != "root" && "${SUDO_USER}" != */* && "${SUDO_USER}" != *".."* ]]; then
    dir="/home/${SUDO_USER}/redgres"
    if redgres_uninstall_is_git_checkout "${dir}"; then
      found+=("${dir}")
    fi
  fi

  for dir in "${found[@]}"; do
    dup=0
    for seen in "${out[@]+"${out[@]}"}"; do
      [[ "${seen}" == "${dir}" ]] && dup=1 && break
    done
    [[ "${dup}" -eq 0 ]] && out+=("${dir}")
  done
  if [[ "${#out[@]}" -gt 0 ]]; then
    printf '%s\n' "${out[@]}"
  fi
}

# True in a shell that the web console opened, also inside tmux started there.
redgres_uninstall_in_web_terminal() {
  grep -qs '/redgres-terminal\.service' "${REDGRES_UNINSTALL_CGROUP:-/proc/self/cgroup}"
}

redgres_uninstall_path_footprint_present() {
  local path
  for path in "$@"; do
    if [[ -e "${path}" || -L "${path}" ]]; then
      return 0
    fi
  done
  return 1
}

redgres_uninstall_local_footprint_present() {
  local installed dpkg_rc=0 docker_rows docker_part socket_rows listeners ufw_rows
  redgres_uninstall_path_footprint_present "$@" && return 0
  id redgres >/dev/null 2>&1 && return 0
  getent group redgres >/dev/null 2>&1 && return 0
  if command -v dpkg-query >/dev/null 2>&1; then
    installed="$(dpkg-query -W -f='${binary:Package} ${db:Status-Status}\n' \
      'postgresql*' 'redis*' pgbouncer cloudflared 2>/dev/null)" || dpkg_rc=$?
    (( dpkg_rc <= 1 )) || return 0
    if printf '%s\n' "${installed}" | awk '$2 == "installed" { found=1 } END { exit found ? 0 : 1 }'; then
      return 0
    fi
  fi
  if command -v docker >/dev/null 2>&1; then
    docker info >/dev/null 2>&1 || return 0
    docker_rows=""
    docker_part="$(docker ps -a --format '{{.Names}}|{{.Label "com.docker.compose.project"}}' 2>/dev/null)" || return 0
    docker_rows+="${docker_part}"$'\n'
    docker_part="$(docker volume ls --format '{{.Name}}|{{.Labels}}' 2>/dev/null)" || return 0
    docker_rows+="${docker_part}"$'\n'
    docker_part="$(docker network ls --format '{{.Name}}|{{.Labels}}' 2>/dev/null)" || return 0
    docker_rows+="${docker_part}"
    docker_rows="$(printf '%s\n' "${docker_rows}" | awk '$0 ~ /^(redgres|pgadmin-redgres)/ || $0 ~ /com\.docker\.compose\.project=redgres/')"
    [[ -n "${docker_rows}" ]] && return 0
  fi
  if command -v ss >/dev/null 2>&1; then
    socket_rows="$(ss -tlnH 2>/dev/null)" || return 0
    listeners="$(printf '%s\n' "${socket_rows}" | awk '{print $4}' | grep -E ':(8790|8989|5432|6379|6380|6432|5542|5052)$' || true)"
    [[ -n "${listeners}" ]] && return 0
  fi
  if command -v ufw >/dev/null 2>&1; then
    ufw_rows="$(ufw status 2>/dev/null)" || return 0
    if printf '%s\n' "${ufw_rows}" | grep -E '(^|[[:space:]])8989(/tcp)?([[:space:]]|$)' | grep -Fvq 'redgres-bootstrap'; then
      return 0
    fi
  fi
  return 1
}

redgres_uninstall_exit_if_already_removed() {
  local app_only="$1"
  shift
  [[ "${app_only}" == "0" ]] || return 0
  redgres_uninstall_local_footprint_present "$@" && return 0
  printf '%s\n' \
    'No installed Redgres footprint was detected; only tagged bootstrap firewall rules and verified repository checkouts will be removed.' \
    'Package, service, database, and remote cleanup will not be attempted.' \
    'Cloudflare ownership cannot be verified without saved domain state. Check manually:' \
    '  DNS      https://dash.cloudflare.com/' \
    '  Access   https://one.dash.cloudflare.com/access/applications' \
    '  Tunnels  https://one.dash.cloudflare.com/networks/tunnels'
  return 10
}

# AlmaLinux has rpm where Debian and Ubuntu have dpkg.
redgres_uninstall_is_rhel() {
  ! command -v dpkg-query >/dev/null 2>&1 && command -v dnf >/dev/null 2>&1 && command -v rpm >/dev/null 2>&1
}

# Leftover cluster dirs after the packages are gone. dpkg will not remove non-empty
# /etc/postgresql or /var/log/postgresql; a shell cwd there also blocks rmdir.
redgres_uninstall_postgres_leftover_dirs() {
  local root="${1:-}" home="/var/lib/pgsql"
  ! redgres_uninstall_other_postgres_packages || home+="/${UNINSTALL_POSTGRES_MAJOR:-0}"
  printf '%s\n' \
    "${root}/etc/postgresql" \
    "${root}/etc/postgresql-common" \
    "${root}/var/log/postgresql" \
    "${root}/var/lib/postgresql" \
    "${root}${home}"
}

# AlmaLinux: true when PostgreSQL packages of another version, or of AlmaLinux itself, are
# there. They need the home of the account.
redgres_uninstall_other_postgres_packages() {
  redgres_uninstall_is_rhel || return 1
  [[ -n "$(rpm -qa --qf '%{NAME}\n' 'postgresql*' 2>/dev/null | grep -Ev "^postgresql${UNINSTALL_POSTGRES_MAJOR:-0}(-|\$)")" ]]
}

# AlmaLinux: true when something the owner installed needs the client library that came with
# PostgreSQL. dnf would remove it too. Debian has that library in a package of its own.
redgres_uninstall_libpq_needed() {
  local needs user ours='postgresql'
  [[ -z "${UNINSTALL_POSTGRES_MAJOR}" ]] || ours="postgresql${UNINSTALL_POSTGRES_MAJOR}(-|\$)"
  [[ "${UNINSTALL_PURGE_PGBOUNCER}" -eq 0 ]] || ours+='|pgbouncer$'
  needs="$("${REDGRES_UNINSTALL_DNF:-dnf}" -C -q repoquery --installed --recursive --whatrequires "postgresql${UNINSTALL_POSTGRES_MAJOR}*-libs" --qf '%{name}' 2>/dev/null)" || return 0
  user="$("${REDGRES_UNINSTALL_DNF:-dnf}" -C -q repoquery --userinstalled --qf '%{name}' 2>/dev/null)" || return 0
  [[ -n "$(grep -Fx -f <(printf '%s\n' "${needs}") <<<"${user}" | grep -Ev "^(${ours}|\$)")" ]]
}

redgres_uninstall_remove_postgres_leftovers() {
  local root="${1:-}" dir
  while IFS= read -r dir || [[ -n "${dir}" ]]; do
    [[ -n "${dir}" ]] || continue
    if [[ "${dir}" == */var/lib/@(postgresql|pgsql)?(/*) && -n "$(find "${dir}" -type f ! -path '*/.*' -print -quit 2>/dev/null)" ]]; then
      printf '         %s still holds files Redgres did not create; left in place\n' "${dir}" >&2
      continue
    fi
    rm -rf "${dir}" 2>/dev/null || true
  done < <(redgres_uninstall_postgres_leftover_dirs "${root}")
}

redgres_uninstall_file_is_root_only() {
  [[ -f "$1" && ! -L "$1" && "$(stat -c '%u:%a' "$1" 2>/dev/null || true)" == '0:600' ]]
}

redgres_uninstall_record_value() {
  awk -v k="$2" 'index($0, k "=") == 1 { v = substr($0, length(k) + 2) } END { print v }' "$1" 2>/dev/null
}

# A full-stack install writes all of these; an app-only install writes none.
redgres_uninstall_is_full_stack() {
  local root="${1:-}"
  redgres_uninstall_file_is_root_only "${root}/var/lib/redgres-install/manifest" && return 0
  [[ -f "${root}/etc/redgres/postgres.pass" && -f "${root}/etc/redgres/redis-compose.yml" ]] || return 1
  grep -q '^REDGRES_POSTGRES_EXPECTED_MAJOR=' "${root}/etc/redgres/redgres.env" 2>/dev/null
}

# VERSION/NAME of the one cluster Redgres created, or nothing. Installs older
# than the manifest are recognised by their own files; those only ever created
# <major>/main. Records that disagree with each other prove nothing.
redgres_uninstall_owned_cluster() {
  local root="${1:-}" manifest targets major recorded cluster
  manifest="${root}/var/lib/redgres-install/manifest"
  targets="${root}/etc/redgres/tls-targets"
  if redgres_uninstall_file_is_root_only "${manifest}"; then
    cluster="$(redgres_uninstall_record_value "${manifest}" postgres_cluster)"
  else
    redgres_uninstall_is_full_stack "${root}" || return 0
    major="$(redgres_uninstall_record_value "${root}/etc/redgres/redgres.env" REDGRES_POSTGRES_EXPECTED_MAJOR)"
    cluster="${major}/main"
    if redgres_uninstall_file_is_root_only "${targets}"; then
      recorded="$(redgres_uninstall_record_value "${targets}" postgres_cluster)"
      if [[ -n "${recorded}" && "${recorded}" != "${cluster}" ]]; then
        printf '%s\n' 'Redgres records disagree about which PostgreSQL cluster it created; no cluster will be dropped.' >&2
        return 0
      fi
    fi
  fi
  [[ "${cluster}" =~ ^[0-9]+/main$ ]] || return 0
  printf '%s\n' "${cluster}"
}

# Names from outside, one on each line. A control character could hide lines of this script
# or fake them, and printf %b makes one of a backslash.
redgres_uninstall_plain() {
  LC_ALL=C tr '\001-\011\013-\037\134\177' '?' |
    LC_ALL=C sed -E 's/\xc2[\x80-\x9f]|\xe2(\x80[\x8e\x8f\xaa-\xae]|\x81[\xa6-\xa9])/?/g'
}

# A session of its own, as in deploy/lib/common.sh: postgres must not be able to type
# into the terminal of root.
redgres_uninstall_as_postgres() {
  (cd / && exec setsid -w setpriv --reuid=postgres --regid=postgres --clear-groups env -i PATH=/usr/bin:/bin "$@")
}

# Runs a command inside a data folder, only when it is one of the account postgres. The look
# and the command have the same folder, even if its name leads elsewhere in between.
# ARGS: FOLDER COMMAND...
redgres_uninstall_in_data() {
  redgres_uninstall_as_postgres bash -c 'cd -- "$1" 2>/dev/null || exit 1
    [[ -O . && -f PG_VERSION && ! -L PG_VERSION && -O PG_VERSION ]] && shift && "$@"' _ "$@"
}

# Data folder that a unit gives its PostgreSQL: in its environment, in a file, or in the
# command, which counts most. Nothing for any other unit. ARGS: UNIT
redgres_uninstall_unit_data() {
  local shown file data
  shown="$(systemctl show -p Environment -p EnvironmentFiles -p ExecStart -- "$1" 2>/dev/null)" || return 0
  data="$(
    sed -n 's/^Environment=/ /p' <<<"${shown}" | grep -oE '"PGDATA=[^"]*| PGDATA=[^ ]*' | sed 's/^[^=]*=//'
    while IFS= read -r file; do
      sed -n 's/^[[:space:]]*PGDATA=//p' "${file}" 2>/dev/null | tr -d "\"'"
    done < <(sed -nE 's/^EnvironmentFiles=(.*) \(ignore_errors=.*/\1/p' <<<"${shown}")
    grep '^ExecStart=' <<<"${shown}" | grep -oE ' (-D ?|--pgdata[= ])/[^ ;]+' | sed 's#^[^/]*##'
  )" || true
  data="${data##*$'\n'}"
  [[ "${data}" != /* ]] || realpath -ms -- "${data}"
}

# UNIT and data folder of every PostgreSQL that systemd knows, whatever its name.
redgres_uninstall_postgres_units() {
  local unit data
  while IFS= read -r unit; do
    data="$(redgres_uninstall_unit_data "${unit}")"
    [[ -z "${data}" ]] || printf '%s %s\n' "${unit}" "${data}"
  done < <(grep -RlsE -D skip 'PGDATA|postgres|postmaster' /etc/systemd/system /run/systemd/system \
    /usr/local/lib/systemd/system /usr/lib/systemd/system |
    sed -nE 's#.*/([^/]+[^/@]\.service)(\.d/[^/]+)?$#\1#p' | LC_ALL=C sort -u)
}

# Data folders of the servers that run now. Those in a container are not of this host.
# Anybody can start something of this name, in a folder with any name.
redgres_uninstall_running_data() {
  local pid
  for pid in $(pgrep -x 'postgres|postmaster' 2>/dev/null || true); do
    [[ "$(readlink "/proc/${pid}/ns/pid" 2>/dev/null)" == "$(readlink /proc/self/ns/pid)" ]] || continue
    [[ ! -f "/proc/${pid}/cwd/PG_VERSION" ]] || readlink -z "/proc/${pid}/cwd" 2>/dev/null || true
  done | LC_ALL=C tr '\n\0' '?\n' | redgres_uninstall_plain | LC_ALL=C sort -u
}

# Data folder of every PostgreSQL on AlmaLinux. An empty folder of a package is none, but
# the disk of a server that is turned on can be missing just now.
redgres_uninstall_list_rhel_data() {
  local unit data known=''
  while read -r unit data; do
    if [[ -e "${data}/PG_VERSION" ]] || systemctl is-enabled --quiet "${unit}" 2>/dev/null ||
      systemctl is-active --quiet "${unit}" 2>/dev/null; then
      printf '%s\n' "${data}"
      known+="$(realpath -m -- "${data}")"$'\n'
    fi
  done < <(redgres_uninstall_postgres_units)
  for data in "/var/lib/pgsql/data" "/var/lib/pgsql"/*/data; do
    [[ -e "${data}/PG_VERSION" ]] || continue
    printf '%s\n' "${data}"
    known+="$(realpath -m -- "${data}")"$'\n'
  done
  while IFS= read -r data; do
    [[ -z "${data}" ]] || grep -Fxq -- "${data}" <<<"${known}" || printf '%s\n' "${data}"
  done < <(redgres_uninstall_running_data)
}

# Every cluster as VERSION/NAME, including one whose configuration or data directory is
# all that is left. On AlmaLinux only PGDG's usual folder has such a name, VERSION/main;
# every other cluster is named by its data folder.
redgres_uninstall_list_clusters() {
  local root="${1:-}" path
  {
    if [[ -z "${root}" ]] && command -v pg_lsclusters >/dev/null 2>&1; then
      pg_lsclusters -h 2>/dev/null | awk 'NF >= 2 { print $1 "/" $2 }'
    fi
    for path in "${root}"/etc/postgresql/*/*/postgresql.conf "${root}"/var/lib/postgresql/*/*/PG_VERSION; do
      [[ -e "${path}" ]] || continue
      path="${path%/*}"
      path="${path//$'\n'/?}"
      printf '%s/%s\n' "$(basename "${path%/*}")" "${path##*/}"
    done
    if [[ -z "${root}" ]] && redgres_uninstall_is_rhel; then
      while IFS= read -r path; do
        [[ "${path#"/var/lib/pgsql/"}" =~ ^([0-9]+)/data$ ]] && path="${BASH_REMATCH[1]}/main"
        printf '%s\n' "${path}"
      done < <(redgres_uninstall_list_rhel_data)
    fi
  } | redgres_uninstall_plain | LC_ALL=C sort -u
}

redgres_uninstall_pgbouncer_is_ours() {
  local root="${1:-}" manifest
  manifest="${root}/var/lib/redgres-install/manifest"
  if redgres_uninstall_file_is_root_only "${manifest}"; then
    [[ "$(redgres_uninstall_record_value "${manifest}" pgbouncer)" == '1' ]]
    return
  fi
  redgres_uninstall_is_full_stack "${root}" && grep -q '^auth_user = redgres_admin$' "${root}/etc/pgbouncer/pgbouncer.ini" 2>/dev/null
}

# True when a tunnel that is not ours uses the cloudflared package: any other
# systemd unit that names it, or a running process outside our own unit.
redgres_uninstall_other_tunnel_exists() {
  local root="${1:-}" dir path pid
  for dir in "${root}/etc/systemd/system" "${root}/etc/systemd/user" "${root}/run/systemd/system" \
    "${root}/usr/local/lib/systemd/system" "${root}/usr/lib/systemd/system" "${root}/lib/systemd/system"; do
    # What `cloudflared service install` creates.
    [[ ! -e "${dir}/cloudflared.service" ]] || return 0
    while IFS= read -r path; do
      case "${path#"${dir}/"}" in
        cloudflared-redgres* | redgres* | *.wants/cloudflared-redgres* | *.wants/redgres*) continue ;;
      esac
      return 0
    done < <(grep -RlsE -D skip '^[^#;]*cloudflared' "${dir}" 2>/dev/null)
  done
  [[ -z "${root}" ]] && command -v pgrep >/dev/null 2>&1 || return 1
  for pid in $(pgrep -x cloudflared 2>/dev/null || true); do
    grep -q 'cloudflared-redgres' "/proc/${pid}/cgroup" 2>/dev/null || return 0
  done
  return 1
}

# Decides once, before the prompt, what a full purge may touch. ARGS: ALL(0|1) ROOT
redgres_uninstall_plan() {
  local all="$1" root="${2:-}" owned cluster manifest
  manifest="${root}/var/lib/redgres-install/manifest"
  UNINSTALL_DROP_CLUSTERS=()
  UNINSTALL_KEEP_CLUSTERS=()
  UNINSTALL_PURGE_POSTGRES=0
  UNINSTALL_POSTGRES_MAJOR=''
  UNINSTALL_KEEP_LIBPQ=0
  UNINSTALL_REMOVE_POSTGRES_REPOSITORY=0
  UNINSTALL_REMOVE_CLOUDFLARED_REPOSITORY=0
  UNINSTALL_PURGE_PGBOUNCER=0
  UNINSTALL_PURGE_NATIVE_REDIS=0
  UNINSTALL_PURGE_CLOUDFLARED=0
  owned="$(redgres_uninstall_owned_cluster "${root}")"
  UNINSTALL_OWNED_CLUSTER="${owned}"
  while IFS= read -r cluster; do
    [[ -n "${cluster}" ]] || continue
    if [[ "${all}" -eq 1 && "${cluster}" != /* ]] || { [[ "${all}" -eq 1 ]] && redgres_uninstall_in_data "${cluster}" true; } ||
      { [[ "${cluster}" == "${owned}" ]] && redgres_uninstall_cluster_in_place "${cluster}"; }; then
      UNINSTALL_DROP_CLUSTERS+=("${cluster}")
    else
      UNINSTALL_KEEP_CLUSTERS+=("${cluster}")
    fi
  done < <(redgres_uninstall_list_clusters "${root}")
  if [[ "${all}" -eq 1 ]]; then
    UNINSTALL_PURGE_POSTGRES=1
    UNINSTALL_PURGE_PGBOUNCER=1
    UNINSTALL_PURGE_NATIVE_REDIS=1
  else
    if redgres_uninstall_is_full_stack "${root}" && [[ "${#UNINSTALL_KEEP_CLUSTERS[@]}" -eq 0 ]] &&
      [[ "$(redgres_uninstall_record_value "${manifest}" postgres_packages)" != 'preexisting' ]]; then
      UNINSTALL_PURGE_POSTGRES=1
    fi
    # AlmaLinux: only the packages of the version Redgres installed.
    if redgres_uninstall_is_rhel; then
      UNINSTALL_POSTGRES_MAJOR="${owned%%/*}"
      [[ -n "${owned}" ]] || UNINSTALL_PURGE_POSTGRES=0
    fi
    redgres_uninstall_pgbouncer_is_ours "${root}" && UNINSTALL_PURGE_PGBOUNCER=1
  fi
  if [[ "${UNINSTALL_PURGE_POSTGRES}" -eq 1 ]] && redgres_uninstall_is_rhel && redgres_uninstall_libpq_needed; then
    UNINSTALL_KEEP_LIBPQ=1
  fi
  if [[ -f "${root}/etc/systemd/system/cloudflared-redgres.service" ]] &&
    [[ "$(redgres_uninstall_record_value "${manifest}" cloudflared_package)" != 'preexisting' ]] &&
    ! redgres_uninstall_other_tunnel_exists "${root}"; then
    UNINSTALL_PURGE_CLOUDFLARED=1
  fi
  if redgres_uninstall_is_full_stack "${root}" &&
    [[ "$(redgres_uninstall_record_value "${manifest}" postgres_repository)" != 'preexisting' ]]; then
    UNINSTALL_REMOVE_POSTGRES_REPOSITORY=1
  fi
  [[ "$(redgres_uninstall_record_value "${manifest}" cloudflared_repository)" == 'preexisting' ]] ||
    UNINSTALL_REMOVE_CLOUDFLARED_REPOSITORY=1
  return 0
}

# AlmaLinux. ARGS: VERSION/main or a data folder
redgres_uninstall_cluster_data() {
  [[ "$1" == /* ]] && printf '%s' "$1" || printf '%s' "/var/lib/pgsql/${1%%/*}/data"
}

# Nothing when no unit starts this cluster.
redgres_uninstall_cluster_unit() {
  if [[ "$1" == /* ]]; then
    redgres_uninstall_postgres_units | awk -v data="$1" '{ unit = $1; sub(/^[^ ]+ /, ""); if ($0 == data) { print unit; exit } }'
  else
    printf 'postgresql-%s.service' "${1%%/*}"
  fi
}

# False when the owner of the server gave the unit of this cluster another data folder.
redgres_uninstall_cluster_in_place() {
  local data
  redgres_uninstall_is_rhel || return 0
  data="$(redgres_uninstall_unit_data "$(redgres_uninstall_cluster_unit "$1")")"
  [[ -z "${data}" || "${data}" == "$(redgres_uninstall_cluster_data "$1")" ]]
}

redgres_uninstall_cluster_databases() {
  local cluster="$1" port names
  if redgres_uninstall_is_rhel; then
    # The fourth line that a running server writes there is its port.
    port="$(redgres_uninstall_as_postgres timeout 5 sed -n 4p "$(redgres_uninstall_cluster_data "${cluster}")/postmaster.pid" 2>/dev/null || true)"
  else
    port="$(pg_lsclusters -h 2>/dev/null | awk -v v="${cluster%%/*}" -v n="${cluster#*/}" '$1 == v && $2 == n && $4 ~ /^online/ { print $3; exit }')"
  fi
  if [[ "${port}" =~ ^[0-9]+$ ]] &&
    names="$(redgres_uninstall_as_postgres timeout 15 psql -w -X -A -t -q -0 -p "${port}" -d postgres \
      -c 'SELECT datname FROM pg_database WHERE NOT datistemplate ORDER BY datname' </dev/null 2>/dev/null |
      LC_ALL=C tr '\n\0' '?\n' | redgres_uninstall_plain)"; then
    printf '%s\n' "${names}" | awk 'NF { printf "%s%s", (n++ ? ", " : ""), $0 } END { print "" }'
  else
    printf '%s\n' '(names unavailable: the cluster is not running)'
  fi
}

redgres_uninstall_print_plan() {
  local cluster why
  if [[ "${#UNINSTALL_DROP_CLUSTERS[@]}" -eq 0 ]]; then
    printf '%s\n' '  PostgreSQL clusters to delete: none'
  fi
  for cluster in "${UNINSTALL_DROP_CLUSTERS[@]+"${UNINSTALL_DROP_CLUSTERS[@]}"}"; do
    printf '  PostgreSQL cluster to DELETE: %s\n    databases: %s\n' "${cluster}" "$(redgres_uninstall_cluster_databases "${cluster}")"
  done
  for cluster in "${UNINSTALL_KEEP_CLUSTERS[@]+"${UNINSTALL_KEEP_CLUSTERS[@]}"}"; do
    why='not created by Redgres'
    [[ "${PURGE_ALL_DATABASES:-0}" -eq 0 ]] || why='not a data folder of the account postgres'
    [[ "${cluster}" != "${UNINSTALL_OWNED_CLUSTER}" ]] || why='its unit uses another data folder'
    printf '  PostgreSQL cluster kept (%s): %s\n' "${why}" "${cluster}"
  done
  if [[ "${UNINSTALL_KEEP_LIBPQ}" -eq 1 ]]; then
    printf '%s\n' '  PostgreSQL packages: removed, except the client library, which another program needs'
  elif [[ "${UNINSTALL_PURGE_POSTGRES}" -eq 1 ]]; then
    printf '%s\n' '  PostgreSQL packages: removed'
  else
    printf '%s\n' '  PostgreSQL packages: kept'
  fi
  if [[ "${UNINSTALL_PURGE_PGBOUNCER}" -eq 1 ]]; then
    printf '%s\n' '  PgBouncer: removed'
  fi
  if [[ "${UNINSTALL_PURGE_NATIVE_REDIS}" -eq 1 ]]; then
    printf '%s\n' '  Redis packages installed on the host: removed'
  fi
  if [[ "${UNINSTALL_PURGE_CLOUDFLARED}" -eq 1 ]]; then
    printf '%s\n' '  cloudflared package: removed'
  elif redgres_uninstall_pkg_installed cloudflared; then
    printf '%s\n' '  cloudflared package: kept (installed before Redgres, or used by another tunnel)'
  fi
}

# Uninstall reconnects stdin to /dev/tty. needrestart ignores DEBIAN_FRONTEND
# and will prompt "Restart services?" — that looks like a hang.
redgres_uninstall_export_apt_env() {
  export DEBIAN_FRONTEND=noninteractive
  export NEEDRESTART_MODE=l
  export NEEDRESTART_SUSPEND=1
  export APT_LISTCHANGES_FRONTEND=none
}

# apt/dpkg maintainer scripts call getcwd(). Deleting the clone while cwd is
# still inside it (or standing in /etc/postgresql) makes later apt look stuck.
redgres_uninstall_enter_safe_cwd() {
  cd / || cd /tmp || return 1
}

# The data only when the server is down. ARGS: VERSION/main or a data folder
redgres_uninstall_drop_rhel_cluster() {
  local unit data
  [[ "$1" =~ ^([0-9]+/main|/.+)$ ]] || return 0
  data="$(redgres_uninstall_cluster_data "$1")"
  unit="$(redgres_uninstall_cluster_unit "$1")"
  if [[ -n "${unit}" ]]; then
    systemctl disable --now "${unit}" >/dev/null 2>&1 || true
    ! systemctl is-active --quiet "${unit}" || return 0
  fi
  ! grep -Fxq -- "$(realpath -m -- "${data}")" <<<"$(redgres_uninstall_running_data)" || return 0
  # What is in there, not the folder: it can be a disk of its own, or a link. As postgres,
  # because that account can put a link here, to anything. PG_VERSION last, so that a run
  # that was cut short finds the folder again.
  redgres_uninstall_in_data "${data}" \
    bash -c 'find . -mindepth 1 -maxdepth 1 ! -name PG_VERSION -execdir rm -rf -- {} +; rm -f PG_VERSION' 2>/dev/null || true
  [[ "$1" != /* ]] || return 0
  rm -rf -- "/etc/postgresql/${1%%/*}/main"
  rmdir "/etc/postgresql/${1%%/*}" /etc/postgresql 2>/dev/null || true
}

# ARGS: VERSION/NAME...  Fails if any of them is still there afterwards.
redgres_uninstall_drop_postgres_clusters() {
  local cluster ver name rc=0
  UNINSTALL_FAILED_CLUSTERS=()
  for cluster in "$@"; do
    ver="${cluster%%/*}"
    name="${cluster#*/}"
    if redgres_uninstall_is_rhel; then
      redgres_uninstall_drop_rhel_cluster "${cluster}"
    elif command -v pg_dropcluster >/dev/null 2>&1; then
      pg_ctlcluster "${ver}" "${name}" stop -m fast 2>/dev/null ||
        pg_ctlcluster "${ver}" "${name}" stop -m immediate 2>/dev/null || true
      pg_dropcluster --stop "${ver}" "${name}" 2>/dev/null || true
    fi
    if grep -Fxq -- "${cluster}" <<<"$(redgres_uninstall_list_clusters)"; then
      printf '         PostgreSQL cluster %s could not be deleted\n' "${cluster}" >&2
      UNINSTALL_FAILED_CLUSTERS+=("${cluster}")
      rc=1
    fi
  done
  return "${rc}"
}

# Operator command output must never echo passwords, URLs-with-userinfo, or AUTH.
# tolower(), not IGNORECASE: Ubuntu's default awk is mawk, which ignores it.
redgres_uninstall_cmd_log_safe() {
  printf '%s\n' "$1" | awk 'tolower($0) ~ /requirepass|password|auth |masterauth/ { next }
    { gsub(/:\/\/[^\/[:space:]]+:[^@\/[:space:]]+@/, "://[redacted]@"); gsub(/token=[^[:space:]]+/, "token=[redacted]"); print }' |
    redgres_uninstall_plain
}

# Capture apt-get. Success is quiet; failure dumps a secret-safe tail.
# Callers still use || true so a purge miss does not abort the rest.
redgres_uninstall_apt_handle_log() {
  local log="$1" rc="$2"
  if [[ "${rc}" -ne 0 ]]; then
    printf '%s\n' 'apt-get failed' >&2
    redgres_uninstall_cmd_log_safe "$(tail -n 50 "${log}")" >&2
    return 1
  fi
  return 0
}

redgres_uninstall_pkg_installed() {
  local pkg="$1" status
  if redgres_uninstall_is_rhel; then
    rpm -q --quiet "${pkg}" 2>/dev/null
    return
  fi
  command -v dpkg-query >/dev/null 2>&1 || return 1
  status="$(dpkg-query -W -f '${Status}' "${pkg}" 2>/dev/null || true)"
  [[ "${status}" == *"install ok installed"* ]]
}

# Purge only packages that are installed. Missing optional packages stay quiet.
redgres_uninstall_purge_installed() {
  local -a pkgs=()
  local pkg
  for pkg in "$@"; do
    if redgres_uninstall_pkg_installed "${pkg}"; then
      pkgs+=("${pkg}")
    fi
  done
  [[ "${#pkgs[@]}" -gt 0 ]] || return 0
  redgres_uninstall_remove_packages "${pkgs[@]}"
}

redgres_uninstall_remove_packages() {
  if redgres_uninstall_is_rhel; then
    redgres_uninstall_dnf_remove "$@"
  else
    redgres_uninstall_apt_get purge -y "$@"
  fi
}

# What these packages brought with them stays, as with apt. ARGS: PACKAGE...
redgres_uninstall_dnf_remove() {
  local log rc=0
  log="$(mktemp /tmp/redgres-uninstall-dnf.XXXXXX)" || return 1
  LC_ALL=C "${REDGRES_UNINSTALL_DNF:-dnf}" -y --setopt=clean_requirements_on_remove=False remove "$@" </dev/null >"${log}" 2>&1 || rc=$?
  if [[ "${rc}" -ne 0 ]]; then
    printf '%s\n' 'dnf failed' >&2
    redgres_uninstall_cmd_log_safe "$(tail -n 50 "${log}")" >&2
  fi
  rm -f "${log}"
  return "${rc}"
}

redgres_uninstall_purge_native_redis_packages() {
  redgres_uninstall_purge_installed redis-server redis redis-tools
}

redgres_uninstall_purge_postgresql_packages() {
  local -a pkgs=()
  local pkg status
  if redgres_uninstall_is_rhel; then
    mapfile -t pkgs < <(redgres_uninstall_list_installed_target_packages | grep '^postgresql')
    [[ "${#pkgs[@]}" -gt 0 ]] || return 0
    redgres_uninstall_remove_packages "${pkgs[@]}"
    return
  fi
  command -v dpkg-query >/dev/null 2>&1 || return 0
  while IFS=$'\t' read -r pkg status || [[ -n "${pkg}" ]]; do
    [[ "${pkg}" == postgresql || "${pkg}" == postgresql-* ]] || continue
    [[ "${status}" == *"install ok installed"* ]] || continue
    pkgs+=("${pkg}")
  done < <(dpkg-query -W -f '${Package}\t${Status}\n' 2>/dev/null || true)
  [[ "${#pkgs[@]}" -gt 0 ]] || return 0
  redgres_uninstall_apt_get purge -y "${pkgs[@]}"
}

# The key only when no other entry names it. ARGS: FILE KEY
redgres_uninstall_remove_repository() {
  rm -f "$1"
  grep -RqsF -- "$2" /etc/apt/sources.list /etc/apt/sources.list.d /etc/yum.repos.d || rm -f "$2"
}

redgres_uninstall_apt_get() {
  local log rc=0 apt
  apt="${REDGRES_UNINSTALL_APT_GET:-apt-get}"
  redgres_uninstall_export_apt_env
  # curl | bash re-execs with </dev/tty. apt/needrestart then SIGTTIN-stop (T+)
  # at the PostgreSQL purge summary and look hung. Never give them a TTY.
  if [[ "${REDGRES_UNINSTALL_VERBOSE:-${REDGRES_INSTALL_VERBOSE:-}}" == '1' ]]; then
    "${apt}" -o Dpkg::Use-Pty=0 -o APT::Get::Assume-Yes=true \
      -o Dpkg::Options::=--force-confdef \
      -o Dpkg::Options::=--force-confold \
      "$@" </dev/null 2>&1 | awk 'tolower($0) ~ /requirepass|password|auth |masterauth/ { next }
        { gsub(/:\/\/[^\/[:space:]]+:[^@\/[:space:]]+@/, "://[redacted]@"); gsub(/token=[^[:space:]]+/, "token=[redacted]"); print }'
    return "${PIPESTATUS[0]}"
  fi
  log="$(mktemp /tmp/redgres-uninstall-apt.XXXXXX)" || {
    printf '%s\n' 'apt-get capture failed (mktemp)' >&2
    return 1
  }
  # shellcheck disable=SC2064
  trap "rm -f $(printf '%q' "${log}")" RETURN
  "${apt}" -o Dpkg::Use-Pty=0 -o APT::Get::Assume-Yes=true \
    -o Dpkg::Options::=--force-confdef \
    -o Dpkg::Options::=--force-confold \
    "$@" </dev/null >"${log}" 2>&1 || rc=$?
  if ! redgres_uninstall_apt_handle_log "${log}" "${rc}"; then
    rm -f "${log}"
    return "${rc}"
  fi
  rm -f "${log}"
  return 0
}

# Recover interrupted dpkg so purge/autoremove are not blocked by
# "dpkg was interrupted; run dpkg --configure -a".
redgres_uninstall_repair_dpkg() {
  local dpkg_bin
  command -v dpkg >/dev/null 2>&1 || return 0
  dpkg_bin="$(command -v dpkg)"
  redgres_uninstall_export_apt_env
  "${dpkg_bin}" --configure -a </dev/null >/dev/null 2>&1 || true
  if command -v apt-get >/dev/null 2>&1; then
    redgres_uninstall_apt_get -f install -y || true
  fi
}

redgres_uninstall_list_installed_target_packages() {
  local installed dpkg_rc=0
  if redgres_uninstall_is_rhel; then
    rpm -qa --qf '%{NAME}\n' "postgresql${UNINSTALL_POSTGRES_MAJOR:-}*" redis pgbouncer cloudflared 2>/dev/null |
      awk -v keep="${UNINSTALL_KEEP_LIBPQ:-0}" '!(keep && /^postgresql.*-libs$/)' | LC_ALL=C sort -u
    return 0
  fi
  command -v dpkg-query >/dev/null 2>&1 || return 0
  installed="$(dpkg-query -W -f='${binary:Package} ${db:Status-Status}\n' \
    'postgresql*' 'redis*' 'redis-server' 'redis-tools' pgbouncer cloudflared 2>/dev/null)" || dpkg_rc=$?
  (( dpkg_rc <= 1 )) || return 0
  printf '%s\n' "${installed}" | awk '$2 == "installed" { print $1 }'
}

# Installed packages this run is allowed to remove.
redgres_uninstall_pending_packages() {
  local pkg
  while IFS= read -r pkg; do
    case "${pkg%%:*}" in
      postgresql|postgresql-*|postgresql[0-9]*) [[ "${UNINSTALL_PURGE_POSTGRES}" -eq 1 ]] || continue ;;
      redis|redis-*) [[ "${UNINSTALL_PURGE_NATIVE_REDIS}" -eq 1 ]] || continue ;;
      pgbouncer) [[ "${UNINSTALL_PURGE_PGBOUNCER}" -eq 1 ]] || continue ;;
      cloudflared) [[ "${UNINSTALL_PURGE_CLOUDFLARED}" -eq 1 ]] || continue ;;
      *) continue ;;
    esac
    printf '%s\n' "${pkg}"
  done < <(redgres_uninstall_list_installed_target_packages)
}

# Removes everything directly in DIR except the named entries.
redgres_uninstall_clear_dir_except() {
  local dir="$1" name
  local -a keep=()
  shift
  [[ -d "${dir}" && ! -L "${dir}" ]] || return 0
  for name in "$@"; do
    keep+=(! -name "${name}")
  done
  # -execdir: the web process could exchange the folder for a link in between.
  find "${dir}" -mindepth 1 -maxdepth 1 "${keep[@]}" -execdir rm -rf -- {} +
}

# --app-only keeps the databases, so --purge-config/--purge-state must also keep
# the files their containers mount and the key that decrypts the stored project
# credentials.
redgres_uninstall_purge_config_dir() {
  local dir="$1" full_stack="$2"
  if [[ "${full_stack}" -ne 1 ]]; then
    rm -rf -- "${dir}"
    return
  fi
  redgres_uninstall_clear_dir_except "${dir}" postgres.pass redis.pass redis.conf redis-compose.yml \
    expert-tools-compose.yml pgadmin tls-targets tls-lineage secrets
  redgres_uninstall_clear_dir_except "${dir}/secrets" legacy-vault-secret legacy-vault-secret.managed
}

redgres_uninstall_purge_state_dir() {
  local dir="$1" full_stack="$2"
  if [[ "${full_stack}" -ne 1 ]]; then
    rm -rf -- "${dir}"
    return
  fi
  redgres_uninstall_clear_dir_except "${dir}" redis pgadmin redisinsight secrets
  redgres_uninstall_clear_dir_except "${dir}/secrets" pgadmin.pass pgadmin.master pgadmin-master-hook pgadmin-compose.env
}

redgres_uninstall_cloudflare_status_confirmed() {
  case "${1:-}" in
    api_ok|no_domain|manual_dns) return 0 ;;
    *) return 1 ;;
  esac
}

redgres_uninstall_restore_unit() {
  local unit="$1" attempt
  if ! systemctl --no-block start "${unit}" >/dev/null 2>&1; then
    printf '         warn: could not request restart for %s\n' "${unit}" >&2
    return 0
  fi
  for attempt in 1 2 3; do
    if systemctl is-active --quiet "${unit}"; then
      return 0
    fi
    if systemctl is-failed --quiet "${unit}"; then
      printf '         warn: %s failed while restoring pre-uninstall state\n' "${unit}" >&2
      return 0
    fi
    sleep 1
  done
  printf '         warn: %s restoration was not confirmed within 3 seconds\n' "${unit}" >&2
  return 0
}

redgres_uninstall_restore_quiesced() {
  [[ "${REDGRES_UNINSTALL_QUIESCE_GUARD:-0}" == "1" ]] || return 0
  if ! command -v systemctl >/dev/null 2>&1; then
    REDGRES_UNINSTALL_QUIESCE_GUARD=0
    return 0
  fi
  if [[ "${REDGRES_UNINSTALL_APP_WAS_ACTIVE:-0}" == "1" ]]; then
    redgres_uninstall_restore_unit redgres.service
  fi
  if [[ "${REDGRES_UNINSTALL_TLS_PATH_WAS_ACTIVE:-0}" == "1" ]]; then
    redgres_uninstall_restore_unit redgres-tls-issue.path
  fi
  if [[ "${REDGRES_UNINSTALL_TUNNEL_WAS_ACTIVE:-0}" == "1" ]]; then
    redgres_uninstall_restore_unit cloudflared-redgres.service
  fi
  if [[ "${REDGRES_UNINSTALL_TUNNEL_PATH_WAS_ACTIVE:-0}" == "1" ]]; then
    redgres_uninstall_restore_unit cloudflared-redgres.path
  fi
  REDGRES_UNINSTALL_QUIESCE_GUARD=0
  return 0
}

redgres_uninstall_quiesce_cloudflare() {
  local unit
  command -v systemctl >/dev/null 2>&1 || return 0
  REDGRES_UNINSTALL_TUNNEL_WAS_ACTIVE=0
  REDGRES_UNINSTALL_TUNNEL_PATH_WAS_ACTIVE=0
  systemctl is-active --quiet cloudflared-redgres.service && REDGRES_UNINSTALL_TUNNEL_WAS_ACTIVE=1
  systemctl is-active --quiet cloudflared-redgres.path && REDGRES_UNINSTALL_TUNNEL_PATH_WAS_ACTIVE=1
  systemctl stop cloudflared-redgres.path >/dev/null 2>&1 || true
  systemctl stop cloudflared-redgres.service >/dev/null 2>&1 || true
  for unit in cloudflared-redgres.path cloudflared-redgres.service; do
    if systemctl is-active --quiet "${unit}"; then
      printf '%s\n' 'Error: Cloudflare Tunnel connector could not be quiesced; cleanup aborted.' >&2
      return 1
    fi
  done
}

redgres_uninstall_apply_cloudflare_result() {
  local cf_out="$1"
  CF_TUNNEL_STATUS="$(printf '%s\n' "${cf_out}" | grep '^TUNNEL:' | tail -n1 | cut -d: -f2- || true)"
  CF_API_STATUS="$(printf '%s\n' "${cf_out}" | grep '^STATUS:' | tail -n1 | cut -d: -f2- || true)"
  CF_CLEANUP_SCOPE="$(printf '%s\n' "${cf_out}" | grep '^SCOPE:' | tail -n1 | cut -d: -f2- || true)"
  [[ -n "${CF_API_STATUS}" ]] || CF_API_STATUS="unknown"
  [[ -n "${CF_CLEANUP_SCOPE}" ]] || CF_CLEANUP_SCOPE="full"
  if [[ "${CF_TUNNEL_STATUS}" == "deleted" ]]; then
    REDGRES_UNINSTALL_TUNNEL_WAS_ACTIVE=0
    REDGRES_UNINSTALL_TUNNEL_PATH_WAS_ACTIVE=0
  fi
}

redgres_uninstall_delete_trusted_lineage() {
  local lineage_file="$1" certbot_bin="$2" metadata lineage cert_name expected='root:root:600'
  [[ -e "${lineage_file}" ]] || return 2
  [[ -f "${lineage_file}" && ! -L "${lineage_file}" ]] || return 1
  if [[ "${lineage_file}" != "/etc/redgres/tls-lineage" ]]; then
    expected="${REDGRES_UNINSTALL_LINEAGE_EXPECTED_METADATA:-${expected}}"
  fi
  metadata="$(/usr/bin/stat -c '%U:%G:%a' "${lineage_file}" 2>/dev/null || true)"
  [[ "${metadata}" == "${expected}" ]] || return 1
  lineage="$(/usr/bin/head -n1 "${lineage_file}")"
  case "${lineage}" in
    /etc/letsencrypt/live/*) ;;
    *) return 1 ;;
  esac
  cert_name="${lineage##*/}"
  [[ "${cert_name}" =~ ^[a-z0-9.-]+(-[0-9]+)?$ ]] || return 1
  [[ -x "${certbot_bin}" ]] || return 1
  "${certbot_bin}" delete --non-interactive --cert-name "${cert_name}" 2>/dev/null
}

redgres_uninstall_postgres_packages_present() {
  local row
  redgres_uninstall_is_rhel || command -v dpkg-query >/dev/null 2>&1 || return 1
  while IFS= read -r row || [[ -n "${row}" ]]; do
    [[ -n "${row}" ]] || continue
    case "${row}" in
      postgresql|postgresql-*|postgresql[0-9]*) return 0 ;;
    esac
  done < <(redgres_uninstall_list_installed_target_packages 2>/dev/null || true)
  return 1
}

if [[ "${REDGRES_UNINSTALL_FUNCTIONS_ONLY:-}" == "1" ]]; then
  return 0 2>/dev/null || exit 0
fi

REDGRES_UNINSTALL_URL="${REDGRES_UNINSTALL_URL:-https://raw.githubusercontent.com/SSujitX/redgres/master/uninstall.sh}"

# curl | bash reads this script from stdin, so the question could not be answered —
# re-run from a real file. A script that already is a file must run itself, never a
# downloaded copy: bash leaves BASH_SOURCE empty only when it reads from stdin.
# With -y, do not attach /dev/tty: apt-get then SIGTTIN-stops on the PG purge prompt.
if [[ ! -t 0 && -z "${BASH_SOURCE[0]:-}" && "${REDGRES_UNINSTALL_FROM_FILE:-}" != "1" ]]; then
  export REDGRES_UNINSTALL_FROM_FILE=1
  if [[ -f "/proc/$$/fd/0" ]]; then
    # bash < uninstall.sh
    _uninstall_tmp="$(readlink -f "/proc/$$/fd/0")"
  else
    _uninstall_tmp="$(mktemp /tmp/redgres-uninstall.XXXXXX.sh)"
    if ! curl -fsSL "${REDGRES_UNINSTALL_URL}" -o "${_uninstall_tmp}"; then
      echo "Error: could not download uninstall script" >&2
      rm -f -- "${_uninstall_tmp}"
      exit 1
    fi
    chmod 700 "${_uninstall_tmp}"
    # What is left of this script in the pipe, or curl says that it could not write it. Only where
    # bash reads from there: with "bash -c" the input can be a connection that stays open.
    [[ "$-" != *s* ]] || cat >/dev/null
  fi
  _uninstall_force=0
  for _uninstall_arg in "$@"; do
    case "${_uninstall_arg}" in
      -y|--force) _uninstall_force=1 ;;
    esac
  done
  if [[ "${_uninstall_force}" -eq 1 || ! -e /dev/tty ]]; then
    exec bash "${_uninstall_tmp}" "$@" </dev/null
  fi
  exec bash "${_uninstall_tmp}" "$@" </dev/tty
fi
# The copy from above. Bash has it open and does not need its name.
[[ "${BASH_SOURCE[0]:-}" != /tmp/redgres-uninstall.??????.sh ]] || rm -f -- "${BASH_SOURCE[0]}"

RED='\033[0;31m'; GREEN='\033[0;32m'; CYAN='\033[0;36m'; YELLOW='\033[1;33m'
BOLD='\033[1m'; DIM='\033[2m'; NC='\033[0m'

OPT_ROOT="/opt/redgres"
ETC_ROOT="/etc/redgres"
VAR_ROOT="/var/lib/redgres"
BACKUP_ROOT="/var/backups/redgres"
UNIT_PATH="/etc/systemd/system/redgres.service"
LIBEXEC_ROOT="/usr/libexec/redgres"
STATE_ROOT="/var/lib/redgres-install"

# Docker resources Redgres creates (never touch unrelated workloads, such as an
# operator's own container named redisinsight).
DOCKER_NAME_RE='^(redgres-(redis|pgadmin|redisinsight|redis-aclcheck|restore-test)|pgadmin-redgres)$'
DOCKER_VOLUME_RE='^redgres[_-]'
DOCKER_PROJECT_RE='^redgres$'

FORCE=0
APP_ONLY=0
PURGE_CONFIG=0
PURGE_STATE=0
KEEP_REMOTE=0
PURGE_ALL_DATABASES=0

for arg in "$@"; do
  case "${arg}" in
    -y|--force) FORCE=1 ;;
    --app-only) APP_ONLY=1 ;;
    --purge-config) PURGE_CONFIG=1 ;;
    --purge-state) PURGE_STATE=1 ;;
    --keep-remote) KEEP_REMOTE=1 ;;
    --purge-all-databases) PURGE_ALL_DATABASES=1 ;;
    --help|-h)
      cat <<EOF
Usage: uninstall.sh [-y|--force] [--keep-remote] [--purge-all-databases]
       uninstall.sh [-y|--force] --app-only [--purge-config] [--purge-state]

Default (no --app-only): full purge of what Redgres created — application, config,
SQLite state, Cloudflare DNS/tunnel/Access (via stored API token + domain inventory,
or reconstructible local Redgres evidence when SQLite is missing), certbot db/rs
certificates, tunnel units, its firewall rules, Redgres Docker workloads, the
PostgreSQL cluster and PgBouncer Redgres installed, and git checkouts that look like
this repository (/root/redgres, ~/redgres, or the tree that contains this script).
The clusters and databases to be deleted are listed before the question.
PostgreSQL clusters, PgBouncer, and Redis that Redgres did not create are kept, with
their packages.

--purge-all-databases: also delete EVERY PostgreSQL cluster on this host and purge the
            PostgreSQL, PgBouncer, and Redis packages, whoever installed them.
--keep-remote: local purge only; skip Cloudflare API and certbot delete.
--app-only: remove only the application (/opt/redgres and redgres.service) and close
            port 8989. Config, state, secrets, the redgres user, the Cloudflare
            Tunnel, and all databases stay.
--purge-config / --purge-state: with --app-only, also delete /etc/redgres or
            /var/lib/redgres, except the files the kept databases need.
EOF
      exit 0
      ;;
    *)
      printf '%b\n' "${RED}Unknown arg: ${arg}${NC}" >&2
      exit 1
      ;;
  esac
done

[[ "${EUID}" -eq 0 ]] || { printf '%b\n' "${RED}Error: Run with sudo${NC}" >&2; exit 1; }
if redgres_uninstall_in_web_terminal; then
  printf '%b\n' "${RED}Error: this is the terminal of the Redgres console. The uninstall removes it and would stop halfway.${NC}" >&2
  printf '%b\n' "${RED}Run it over SSH, or from the console of your server provider. Nothing was changed.${NC}" >&2
  exit 1
fi
if [[ "${APP_ONLY}" -eq 1 && "${PURGE_ALL_DATABASES}" -eq 1 ]]; then
  printf '%b\n' "${RED}Error: --app-only keeps every database; it cannot be combined with --purge-all-databases${NC}" >&2
  exit 1
fi

# Whether PostgreSQL or PgBouncer lets other computers in, as the console set it.
redgres_uninstall_database_open() {
  grep -qsFx "listen_addresses = '*'" /etc/postgresql/*/*/conf.d/redgres-listen.conf ||
    grep -qsE '^auth_hba_file = .*/redgres-hba\.conf$' /etc/pgbouncer/pgbouncer.ini
}

UNINSTALL_LOCAL_PATHS=(
  "${OPT_ROOT}" "${ETC_ROOT}" "${VAR_ROOT}" "${BACKUP_ROOT}" "${LIBEXEC_ROOT}" "${STATE_ROOT}"
  /var/lib/redgres-tls /var/lib/redgres-release /var/lib/redgres-terminal /var/lib/redgres-care /var/log/redgres /etc/ssl/redgres
  /var/lib/redgres-access
  /etc/letsencrypt/renewal-hooks/deploy/redgres-copy-certs.sh
  /usr/local/bin/redgres "${UNIT_PATH}"
  /etc/systemd/system/redgres-bootstrap-ufw-remove.service
  /etc/systemd/system/redgres-bootstrap-ufw-remove.path
  /etc/systemd/system/cloudflared-redgres.service
  /etc/systemd/system/cloudflared-redgres.path
  /etc/systemd/system/cloudflared-redgres-restart.service
  /etc/systemd/system/redgres-tls-issue.service
  /etc/systemd/system/redgres-tls-issue.path
  /etc/systemd/system/redgres-access.path
  /etc/systemd/system/redgres-access.timer
  /etc/systemd/system/redgres-access.service
  /etc/systemd/system/redgres-access-again.service
  /etc/systemd/system/redgres-backup.service
  /etc/systemd/system/redgres-backup.timer
  /etc/systemd/system/redgres-terminal.socket
  /etc/systemd/system/redgres-terminal.service
  /etc/systemd/system/redgres-logs.socket
  /etc/systemd/system/redgres-logs@.service
  /etc/systemd/system/redgres-logs-tidy.service
  /etc/systemd/system/redgres-logs-tidy.timer
  /etc/systemd/system/redgres-logs-tidy.path
  /etc/systemd/system/redgres-care.service
  /etc/systemd/system/redgres-care.timer
  /etc/systemd/system/redgres-care.path
  /etc/systemd/journald@redgres.conf
)
printf '%b\n' ""
printf '%b\n' "  ${CYAN}${BOLD}Redgres uninstaller${NC}"
printf '%b\n' "  ${DIM}Removes Redgres from this host. Full purge is destructive.${NC}"
printf '%b\n' ""

step() { printf '%b' "$1"; }
step_done() { printf '%b\n' "${GREEN}done${NC}"; }
step_skip() { printf '%b\n' "${DIM}none${NC}"; }
count_lines() { [[ -z "${1:-}" ]] && { echo 0; return; }; grep -c . <<<"${1}" || echo 0; }

if [[ "${APP_ONLY}" -eq 1 ]]; then
  printf '%b\n' "${YELLOW}${BOLD}This removes the Redgres application binary and systemd unit.${NC}"
  printf '%b\n' "${DIM}Databases, config, state, secrets, and the Cloudflare Tunnel are kept.${NC}"
  if redgres_uninstall_database_open; then
    printf '%b\n' "${YELLOW}Other computers can connect to PostgreSQL, and it stays that way. To close it, answer no here and run first: ${OPT_ROOT}/current/redgres access close${NC}"
  fi
else
  printf '%b\n' ""
  printf '%b\n' "${RED}${BOLD}  WARNING: This permanently deletes ALL Redgres data on this host.${NC}"
  printf '%b\n' "${RED}${BOLD}  The databases listed here, the Redgres Redis, config, SQLite state, and backups under ${VAR_ROOT}/backups and ${BACKUP_ROOT} will be destroyed.${NC}"
  if [[ "${PURGE_ALL_DATABASES}" -eq 1 ]]; then
    printf '%b\n' "${RED}${BOLD}  --purge-all-databases: this includes clusters Redgres did not create.${NC}"
  fi
  printf '%b\n' ""
  redgres_uninstall_plan "${PURGE_ALL_DATABASES}"
  redgres_uninstall_print_plan
  printf '%b\n' ""
  printf '%b\n' "${YELLOW}${BOLD}  Back up before continuing:${NC}"
  printf '%b\n' "${YELLOW}    · PostgreSQL  pg_dumpall or your usual backup tool${NC}"
  printf '%b\n' "${YELLOW}    · Redis       RDB/AOF copy or redis-cli SAVE + archive data dir${NC}"
  printf '%b\n' "${YELLOW}    · Redgres     copy ${VAR_ROOT} and ${ETC_ROOT}${NC}"
  printf '%b\n' "${DIM}  There is no undo. This script does not create or verify backups.${NC}"
  printf '%b\n' ""
  printf '%b\n' "${DIM}  Also removes: Cloudflare DNS/tunnel/Access (API), certbot db/rs certs, tunnel units,${NC}"
  printf '%b\n' "${DIM}  firewall rules for bootstrap :8989 and PostgreSQL, Redgres Docker workloads,${NC}"
  printf '%b\n' "${DIM}  and git clones of this repo at /root/redgres or ~/redgres.${NC}"
  printf '%b\n' "${DIM}  Docker Engine stays installed. Use --keep-remote to skip Cloudflare/certbot.${NC}"
  printf '%b\n' ""
fi

if [[ "${APP_ONLY}" -eq 1 && "${PURGE_CONFIG}" -eq 1 ]]; then
  printf '%b\n' "${YELLOW}--purge-config: will delete ${ETC_ROOT}, except files the kept databases need${NC}"
fi
if [[ "${APP_ONLY}" -eq 1 && "${PURGE_STATE}" -eq 1 ]]; then
  printf '%b\n' "${YELLOW}--purge-state: will delete ${VAR_ROOT} (including stored Cloudflare secrets), except files the kept databases need${NC}"
fi

confirm_uninstall() {
  local response=""
  printf '%b\n' "${YELLOW}${BOLD}Uninstall this server?${NC}  ${DIM}yes / y to continue  ·  no / n to abort${NC}"
  printf '%b' "${YELLOW}${BOLD}Choice [y/N]: ${NC}"
  read -r response || true
  response="${response//$'\r'/}"
  case "${response}" in
    [yY]|[yY][eE][sS])
      printf '%b\n' "${GREEN}Confirmed — uninstalling…${NC}"
      return 0
      ;;
    [nN]|[nN][oO]|"")
      printf '%b\n' "${DIM}Aborted.${NC}"
      exit 1
      ;;
    *)
      printf '%b\n' "${DIM}Aborted.${NC}"
      exit 1
      ;;
  esac
}

if [[ "${FORCE}" -ne 1 ]]; then
  confirm_uninstall
  printf '%b\n' ""
else
  printf '%b\n' "${YELLOW}Force mode (-y): warnings shown above; confirmation skipped.${NC}"
  printf '%b\n' ""
fi

redgres_uninstall_enter_safe_cwd || true
redgres_uninstall_export_apt_env

DOMAIN_SNAPSHOT="$(mktemp /tmp/redgres-uninstall-domain.XXXXXX)"
CF_API_STATUS="unknown"
CF_CLEANUP_SCOPE="full"
CF_REMOTE_INCOMPLETE=0
REDGRES_UNINSTALL_QUIESCE_GUARD=0
REDGRES_UNINSTALL_APP_WAS_ACTIVE=0
REDGRES_UNINSTALL_TLS_PATH_WAS_ACTIVE=0
redgres_uninstall_exit_cleanup() {
  redgres_uninstall_restore_quiesced
  rm -f "${DOMAIN_SNAPSHOT}" /tmp/redgres-uninstall-apt.*
}
trap 'rc=$?; redgres_uninstall_exit_cleanup; exit "${rc}"' EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

write_domain_snapshot() {
  local sqlite
  : >"${DOMAIN_SNAPSHOT}"
  command -v python3 >/dev/null 2>&1 || return 0
  sqlite="${VAR_ROOT}/redgres.db"
  python3 - "${sqlite}" "${DOMAIN_SNAPSHOT}" "${VAR_ROOT}" "${ETC_ROOT}" \
    "/var/lib/redgres-tls/issue.result" "/etc/redgres/tls-lineage" <<'PY' || true
import base64, json, os, pwd, re, stat, subprocess, sys
from urllib.parse import urlparse

sqlite, out_path, var_root, etc_root, issue_result, tls_lineage = sys.argv[1:7]
HOST_RE = re.compile(r"^(?=.{1,253}$)([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,}$")
nofollow = getattr(os, "O_NOFOLLOW", 0)
directory = getattr(os, "O_DIRECTORY", 0)

def safe_secret(name):
    if not name or "/" in name or "\\" in name or name in (".", "..") or ".." in name:
        return b""
    try:
        root_fd = os.open(var_root, os.O_RDONLY | directory | nofollow)
    except OSError:
        root_fd = None
    if root_fd is not None:
        try:
            secrets_fd = os.open("secrets", os.O_RDONLY | directory | nofollow, dir_fd=root_fd)
            try:
                fd = os.open(name, os.O_RDONLY | nofollow, dir_fd=secrets_fd)
                try:
                    info = os.fstat(fd)
                    if not stat.S_ISREG(info.st_mode) or info.st_size > 65536:
                        return b""
                    return os.read(fd, 65537)
                finally:
                    os.close(fd)
            finally:
                os.close(secrets_fd)
        except OSError:
            return b""
        finally:
            os.close(root_fd)
    # Fallback when O_DIRECTORY/openat is unavailable (e.g. some Windows Python builds).
    path = os.path.join(var_root, "secrets", name)
    if os.path.islink(path) or not os.path.isfile(path):
        return b""
    try:
        fd = os.open(path, os.O_RDONLY | nofollow)
    except OSError:
        return b""
    try:
        info = os.fstat(fd)
        if not stat.S_ISREG(info.st_mode) or info.st_size > 65536:
            return b""
        return os.read(fd, 65537)
    finally:
        os.close(fd)

def valid_host(value):
    value = (value or "").strip().lower().rstrip(".")
    if not value or not HOST_RE.fullmatch(value):
        return ""
    if value in ("localhost",) or value.endswith(".localhost"):
        return ""
    return value

def hostname_from_url(raw):
    raw = (raw or "").strip()
    if not raw:
        return ""
    try:
        parsed = urlparse(raw)
    except ValueError:
        return ""
    if parsed.scheme != "https":
        return ""
    host = valid_host(parsed.hostname or "")
    if not host:
        return ""
    if host.startswith("127.") or host == "::1":
        return ""
    return host

def decode_tunnel_ids():
    raw = safe_secret("cloudflared-tunnel-token")
    if not raw:
        return "", ""
    text = raw.decode("utf-8", errors="ignore").strip()
    if not text:
        return "", ""
    pad = "=" * ((4 - (len(text) % 4)) % 4)
    try:
        payload = json.loads(base64.urlsafe_b64decode(text + pad))
    except (ValueError, json.JSONDecodeError):
        try:
            payload = json.loads(base64.b64decode(text + pad))
        except (ValueError, json.JSONDecodeError):
            return "", ""
    if not isinstance(payload, dict):
        return "", ""
    account = str(payload.get("a") or payload.get("AccountTag") or "").strip()
    tunnel = str(payload.get("t") or payload.get("TunnelID") or "").strip()
    id_re = re.compile(r"^[A-Za-z0-9-]{8,64}$")
    if not id_re.fullmatch(account):
        account = ""
    if not id_re.fullmatch(tunnel):
        tunnel = ""
    return account, tunnel

def safe_regular_text(path, max_bytes=65536):
    if not path or not os.path.isfile(path) or os.path.islink(path):
        return ""
    try:
        fd = os.open(path, os.O_RDONLY | nofollow)
    except OSError:
        return ""
    try:
        info = os.fstat(fd)
        if not stat.S_ISREG(info.st_mode) or info.st_size > max_bytes:
            return ""
        return os.read(fd, max_bytes + 1).decode("utf-8", errors="ignore")
    except OSError:
        return ""
    finally:
        os.close(fd)

def collect_hosts():
    # Snapshot display may include env URLs; destructive deletes use root TLS only.
    hosts = set()
    env_text = safe_regular_text(os.path.join(etc_root, "redgres.env"))
    for line in env_text.splitlines():
        line = line.strip()
        if not line or line.startswith("#") or "=" not in line:
            continue
        key, value = line.split("=", 1)
        if key in ("REDGRES_BASE_URL", "REDGRES_PGADMIN_URL", "REDGRES_REDISINSIGHT_URL"):
            host = hostname_from_url(value.strip().strip('"').strip("'"))
            if host:
                hosts.add(host)
    for line in safe_regular_text(issue_result).splitlines():
        if line.startswith("host="):
            host = valid_host(line[5:])
            if host:
                hosts.add(host)
    lineage_text = safe_regular_text(tls_lineage, max_bytes=4096)
    if lineage_text:
        first = (lineage_text.splitlines() or [""])[0].strip()
        if first.startswith("/etc/letsencrypt/live/"):
            base = re.sub(r"-\d+$", "", first.rsplit("/", 1)[-1])
            host = valid_host(base)
            if host:
                hosts.add(host)
    return hosts

def domain_state():
    """The saved domain as text, or None. Raises when it cannot be read.

    The web process controls this database and its folder, so root does not open it:
    the account redgres does, with nothing of root around it.
    """
    query = (
        "import sqlite3, sys\n"
        "row = sqlite3.connect(f'file:{sys.argv[1]}?mode=ro', uri=True)"
        ".execute('SELECT payload FROM domain_deployment WHERE id = 1').fetchone()\n"
        "sys.stdout.write('found ' + row[0] if row else 'none')"
    )
    account = {}
    if os.geteuid() == 0:
        try:
            entry = pwd.getpwnam("redgres")
            account = {"user": entry.pw_uid, "group": entry.pw_gid, "extra_groups": []}
        except KeyError:
            pass
    out = subprocess.run(
        ["/usr/bin/python3", "-I", "-c", query, sqlite], check=True, timeout=30, cwd="/", env={},
        stdin=subprocess.DEVNULL, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL,
        start_new_session=True, **account,
    ).stdout.decode("utf-8")
    return out[len("found "):] if out.startswith("found ") else None

dep = None
if os.path.isfile(sqlite):
    try:
        dep = json.loads(domain_state() or "null")
    except Exception:
        dep = None

if not isinstance(dep, dict):
    account, tunnel_id = decode_tunnel_ids()
    hosts = sorted(collect_hosts())
    if not account and not tunnel_id and not hosts:
        raise SystemExit(0)
    dep = {
        "account_id": account,
        "tunnel_id": tunnel_id,
        "console_hostname": next((h for h in hosts if h.startswith("console.")), hosts[0] if hosts else ""),
        "db_hostname": next((h for h in hosts if h.startswith("db.")), ""),
        "rs_hostname": next((h for h in hosts if h.startswith("rs.")), ""),
        "pgadmin_hostname": next((h for h in hosts if h.startswith("pgadmin.")), ""),
        "redis_insight_hostname": next((h for h in hosts if h.startswith("redis.")), ""),
    }

zone = (dep.get("zone_name") or "").strip()
console = (dep.get("console_hostname") or dep.get("hostname") or "").strip()
db_host = (dep.get("db_hostname") or "").strip()
rs = (dep.get("rs_hostname") or dep.get("redis_hostname") or "").strip()
pgadmin = (dep.get("pgadmin_hostname") or "").strip()
insight = (dep.get("redis_insight_hostname") or "").strip()
if not console and zone:
    console = f"console.{zone}"
if not db_host and zone:
    db_host = f"db.{zone}"
if not rs and zone:
    rs = f"rs.{zone}"
if not pgadmin and zone:
    pgadmin = f"pgadmin.{zone}"
if not insight and zone:
    insight = f"redis.{zone}"
tunnel_id = (dep.get("tunnel_id") or "").strip()
tunnel_name = (dep.get("tunnel_name") or "").strip()
dns_provider = (dep.get("dns_provider") or "").strip().lower()

with open(out_path, "w", encoding="utf-8") as fh:
    json.dump({
        "configured": True,
        "zone": zone,
        "console": console,
        "db": db_host,
        "rs": rs,
        "pgadmin": pgadmin,
        "insight": insight,
        "tunnel_id": tunnel_id,
        "tunnel_name": tunnel_name,
        "dns_provider": dns_provider,
    }, fh)
PY
}

write_domain_snapshot

print_cloudflare_followup() {
  local snap="${DOMAIN_SNAPSHOT}" need_manual=1 ZONE CONSOLE DB RS PGADMIN INSIGHT TUNNEL_ID TUNNEL_NAME
  [[ "${APP_ONLY}" -eq 1 ]] && return 0
  [[ "${KEEP_REMOTE}" -eq 1 ]] && need_manual=1
  [[ "${CF_API_STATUS}" == "api_ok" && "${CF_CLEANUP_SCOPE:-full}" != "tunnel_only" ]] && need_manual=0
  [[ "${CF_API_STATUS}" == "api_ok" && "${CF_CLEANUP_SCOPE:-full}" == "tunnel_only" ]] && need_manual=1

  if [[ -f "${snap}" ]] && python3 - "${snap}" >/dev/null 2>&1 <<'PY'
import json, sys
data = json.load(open(sys.argv[1], encoding="utf-8"))
raise SystemExit(0 if data.get("configured") is True else 1)
PY
  then
    snapshot_value() {
      python3 - "${snap}" "$1" <<'PY'
import json, re, sys
data = json.load(open(sys.argv[1], encoding="utf-8"))
value = data.get(sys.argv[2], "")
if isinstance(value, str) and len(value) <= 253 and re.fullmatch(r"[A-Za-z0-9._:-]*", value):
    print(value, end="")
PY
    }
    ZONE="$(snapshot_value zone)"
    CONSOLE="$(snapshot_value console)"
    DB="$(snapshot_value db)"
    RS="$(snapshot_value rs)"
    PGADMIN="$(snapshot_value pgadmin)"
    INSIGHT="$(snapshot_value insight)"
    TUNNEL_ID="$(snapshot_value tunnel_id)"
    TUNNEL_NAME="$(snapshot_value tunnel_name)"
    printf '%b\n' ""
    if [[ "${need_manual}" -eq 0 ]]; then
      printf '%b\n' "  ${BOLD}Cloudflare${NC}  ${GREEN}API cleanup attempted${NC} ${DIM}(zone ${ZONE:-unknown})${NC}"
      printf '%b\n' "  ${DIM}Verify nothing remains — dashboard links below if needed.${NC}"
    else
      printf '%b\n' "  ${YELLOW}${BOLD}Cloudflare — check dashboard and remove anything left:${NC}"
    fi
    printf '%b\n' "    ${BOLD}DNS${NC}       https://dash.cloudflare.com/  →  ${ZONE:-your zone}  →  DNS"
    if [[ -n "${CONSOLE:-}" ]]; then
      printf '%b\n' "              remove: ${CONSOLE}"
      [[ -n "${DB:-}" ]] && printf '%b\n' "                        ${DB}  ${DIM}(grey-cloud A/AAAA)${NC}"
      [[ -n "${RS:-}" ]] && printf '%b\n' "                        ${RS}  ${DIM}(grey-cloud A/AAAA)${NC}"
      [[ -n "${PGADMIN:-}" ]] && printf '%b\n' "                        ${PGADMIN}  ${DIM}(proxied CNAME)${NC}"
      [[ -n "${INSIGHT:-}" ]] && printf '%b\n' "                        ${INSIGHT}  ${DIM}(proxied CNAME)${NC}"
    fi
    printf '%b\n' "    ${BOLD}Access${NC}    https://one.dash.cloudflare.com/access/applications"
    if [[ -n "${CONSOLE:-}" ]]; then
      printf '%b\n' "              delete apps for: ${CONSOLE}"
    else
      printf '%b\n' "              delete console/pgadmin/redis UI apps"
    fi
    [[ -n "${PGADMIN:-}" ]] && printf '%b\n' "                        ${PGADMIN}"
    [[ -n "${INSIGHT:-}" ]] && printf '%b\n' "                        ${INSIGHT}"
    printf '%b\n' "    ${BOLD}Tunnels${NC}   https://one.dash.cloudflare.com/networks/tunnels"
    if [[ -n "${TUNNEL_NAME:-}" ]]; then
      printf '%b\n' "              delete tunnel: ${TUNNEL_NAME}"
    elif [[ -n "${TUNNEL_ID:-}" ]]; then
      printf '%b\n' "              delete tunnel id: ${TUNNEL_ID}"
    else
      printf '%b\n' "              delete Redgres tunnel for this host"
    fi
    if [[ -n "${DB:-}" ]]; then
      printf '%b\n' "    ${BOLD}TLS (host)${NC}  certbot certificates  ${DIM}→ delete ${DB} if still listed${NC}"
    fi
    return 0
  fi

  if [[ "${CF_API_STATUS}" == "no_state" || "${CF_API_STATUS}" == "insufficient_evidence" || "${CF_API_STATUS}" == "no_token" || "${KEEP_REMOTE}" -eq 1 || "${CF_CLEANUP_SCOPE:-}" == "tunnel_only" ]]; then
    printf '%b\n' ""
    printf '%b\n' "  ${YELLOW}${BOLD}Cloudflare — verify remaining DNS/Access/tunnels in the dashboard:${NC}"
    printf '%b\n' "    DNS      https://dash.cloudflare.com/"
    printf '%b\n' "    Access   https://one.dash.cloudflare.com/access/applications"
    printf '%b\n' "    Tunnels  https://one.dash.cloudflare.com/networks/tunnels"
  fi
}

remote_cloudflare_disconnect() {
  local sqlite cf_out
  [[ "${KEEP_REMOTE}" -eq 1 ]] && {
    CF_API_STATUS="skipped_keep_remote"
    return 0
  }
  sqlite="${VAR_ROOT}/redgres.db"
  command -v python3 >/dev/null 2>&1 || {
    CF_API_STATUS="no_python"
    CF_REMOTE_INCOMPLETE=1
    printf '%b\n' "${YELLOW}Warning: python3 is required for Cloudflare API cleanup; continuing local purge. Remove leftover DNS/Access/tunnels in the dashboard.${NC}" >&2
    return 0
  }
  cf_out="$(python3 - "${sqlite}" "${VAR_ROOT}" "${ETC_ROOT}" \
    "/var/lib/redgres-tls/issue.result" "/etc/redgres/tls-lineage" <<'PY' 2>&1 || true
import base64, json, os, pwd, re, stat, subprocess, sys, urllib.error, urllib.parse, urllib.request
from urllib.parse import urlparse

sqlite, var_root, etc_root, issue_result, tls_lineage = sys.argv[1:6]
HOST_RE = re.compile(r"^(?=.{1,253}$)([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,}$")
ID_RE = re.compile(r"^[A-Za-z0-9-]{8,64}$")
nofollow = getattr(os, "O_NOFOLLOW", 0)
directory = getattr(os, "O_DIRECTORY", 0)

def safe_secret(name):
    if not name or "/" in name or "\\" in name or name in (".", "..") or ".." in name:
        return b""
    try:
        root_fd = os.open(var_root, os.O_RDONLY | directory | nofollow)
    except OSError:
        root_fd = None
    if root_fd is not None:
        try:
            secrets_fd = os.open("secrets", os.O_RDONLY | directory | nofollow, dir_fd=root_fd)
            try:
                fd = os.open(name, os.O_RDONLY | nofollow, dir_fd=secrets_fd)
                try:
                    info = os.fstat(fd)
                    if not stat.S_ISREG(info.st_mode) or info.st_size > 65536:
                        return b""
                    return os.read(fd, 65537)
                finally:
                    os.close(fd)
            finally:
                os.close(secrets_fd)
        except OSError:
            return b""
        finally:
            os.close(root_fd)
    # Fallback when O_DIRECTORY/openat is unavailable (e.g. some Windows Python builds).
    path = os.path.join(var_root, "secrets", name)
    if os.path.islink(path) or not os.path.isfile(path):
        return b""
    try:
        fd = os.open(path, os.O_RDONLY | nofollow)
    except OSError:
        return b""
    try:
        info = os.fstat(fd)
        if not stat.S_ISREG(info.st_mode) or info.st_size > 65536:
            return b""
        return os.read(fd, 65537)
    finally:
        os.close(fd)

def read_token():
    raw = safe_secret("cloudflare-api-token")
    if raw:
        token = raw.decode("utf-8").strip()
        if token:
            return token
    raw = safe_secret("cloudflare-oauth-token.json")
    if raw:
        try:
            payload = json.loads(raw.decode("utf-8"))
            token = (payload.get("access_token") or "").strip()
            if token:
                return token
        except (UnicodeDecodeError, json.JSONDecodeError):
            pass
    return ""

def decode_tunnel_ids():
    raw = safe_secret("cloudflared-tunnel-token")
    if not raw:
        return "", ""
    text = raw.decode("utf-8", errors="ignore").strip()
    if not text:
        return "", ""
    pad = "=" * ((4 - (len(text) % 4)) % 4)
    for decoder in (base64.urlsafe_b64decode, base64.b64decode):
        try:
            payload = json.loads(decoder(text + pad))
            break
        except (ValueError, json.JSONDecodeError):
            payload = None
    if not isinstance(payload, dict):
        return "", ""
    account = str(payload.get("a") or payload.get("AccountTag") or "").strip()
    tunnel = str(payload.get("t") or payload.get("TunnelID") or "").strip()
    if not ID_RE.fullmatch(account):
        account = ""
    if not ID_RE.fullmatch(tunnel):
        tunnel = ""
    return account, tunnel

def valid_host(value):
    value = (value or "").strip().lower().rstrip(".")
    if not value or not HOST_RE.fullmatch(value):
        return ""
    if value in ("localhost",) or value.endswith(".localhost"):
        return ""
    return value

def hostname_from_url(raw):
    raw = (raw or "").strip()
    if not raw:
        return ""
    try:
        parsed = urlparse(raw)
    except ValueError:
        return ""
    if parsed.scheme != "https":
        return ""
    host = valid_host(parsed.hostname or "")
    if not host or host.startswith("127.") or host == "::1":
        return ""
    return host

def safe_regular_text(path, max_bytes=65536):
    """Read a trusted Redgres text file without following a leaf symlink."""
    if not path or not os.path.isfile(path) or os.path.islink(path):
        return ""
    flags = os.O_RDONLY | nofollow
    try:
        fd = os.open(path, flags)
    except OSError:
        return ""
    try:
        info = os.fstat(fd)
        if not stat.S_ISREG(info.st_mode) or info.st_size > max_bytes:
            return ""
        return os.read(fd, max_bytes + 1).decode("utf-8", errors="ignore")
    except OSError:
        return ""
    finally:
        os.close(fd)

def collect_root_hosts():
    """Hostname inventory from root-owned TLS evidence only (not app-writable env)."""
    hosts = set()
    text = safe_regular_text(issue_result)
    for line in text.splitlines():
        if line.startswith("host="):
            host = valid_host(line[5:])
            if host:
                hosts.add(host)
    text = safe_regular_text(tls_lineage, max_bytes=4096)
    if text:
        first = (text.splitlines() or [""])[0].strip()
        if first.startswith("/etc/letsencrypt/live/"):
            base = re.sub(r"-\d+$", "", first.rsplit("/", 1)[-1])
            host = valid_host(base)
            if host:
                hosts.add(host)
    return hosts

def root_uninstall_footprint():
    """True when root-owned Redgres markers exist (app cannot forge these alone)."""
    for path in (
        issue_result,
        tls_lineage,
        "/etc/systemd/system/cloudflared-redgres.service",
        "/etc/systemd/system/redgres.service",
    ):
        if path and os.path.isfile(path) and not os.path.islink(path):
            try:
                st = os.stat(path)
            except OSError:
                continue
            if stat.S_ISREG(st.st_mode):
                return True
    return False

def collect_hosts():
    # Destructive DNS/Access targeting uses root TLS hosts only.
    return collect_root_hosts()

def normalize_access_domain(value):
    value = (value or "").strip().lower()
    if value.startswith("https://"):
        value = value[8:]
    elif value.startswith("http://"):
        value = value[7:]
    return value.rstrip("/")

def access_app_matches(app_domain, app_name, domain):
    del app_name
    want = normalize_access_domain(domain)
    return normalize_access_domain(app_domain) == want

def cf_request(method, path, token, query=""):
    url = "https://api.cloudflare.com/client/v4" + path + query
    req = urllib.request.Request(
        url,
        method=method,
        headers={"Authorization": f"Bearer {token}", "Content-Type": "application/json"},
    )
    try:
        with urllib.request.urlopen(req, timeout=30) as resp:
            body = resp.read()
            status = resp.status
    except urllib.error.HTTPError as err:
        if err.code == 404 and method == "DELETE":
            return True, None
        if method == "DELETE":
            print(f"         warn: Cloudflare DELETE failed ({err.code})", file=sys.stderr)
            return False, None
        print(f"         warn: Cloudflare {method} failed ({err.code})", file=sys.stderr)
        return False, None
    except Exception:
        print(f"         warn: Cloudflare {method} failed", file=sys.stderr)
        return False, None
    if method == "DELETE":
        return status in (200, 404), None
    try:
        payload = json.loads(body.decode("utf-8"))
    except (UnicodeDecodeError, json.JSONDecodeError):
        return False, None
    if not payload.get("success"):
        return False, None
    return True, payload.get("result")

def cf_delete(path, token):
    ok, _ = cf_request("DELETE", path, token)
    return ok

def discover_zone(token, hostname):
    parts = hostname.split(".")
    for i in range(len(parts) - 2, -1, -1):
        candidate = ".".join(parts[i:])
        ok, result = cf_request("GET", "/zones", token, "?name=" + urllib.parse.quote(candidate))
        if not ok or not isinstance(result, list):
            continue
        for zone in result:
            name = str(zone.get("name") or "")
            if name.lower() != candidate.lower():
                continue
            zone_id = str(zone.get("id") or "").strip()
            account_id = ""
            acct = zone.get("account") or {}
            if isinstance(acct, dict):
                account_id = str(acct.get("id") or "").strip()
            if ID_RE.fullmatch(zone_id):
                return zone_id, account_id if ID_RE.fullmatch(account_id) else "", candidate
    return "", "", ""

def ui_hosts(hosts):
    out = []
    for host in hosts:
        if host.startswith("db.") or host.startswith("rs."):
            continue
        out.append(host)
    return out

def domain_state():
    """The saved domain as text, or None. Raises when it cannot be read.

    The web process controls this database and its folder, so root does not open it:
    the account redgres does, with nothing of root around it.
    """
    query = (
        "import sqlite3, sys\n"
        "row = sqlite3.connect(f'file:{sys.argv[1]}?mode=ro', uri=True)"
        ".execute('SELECT payload FROM domain_deployment WHERE id = 1').fetchone()\n"
        "sys.stdout.write('found ' + row[0] if row else 'none')"
    )
    account = {}
    if os.geteuid() == 0:
        try:
            entry = pwd.getpwnam("redgres")
            account = {"user": entry.pw_uid, "group": entry.pw_gid, "extra_groups": []}
        except KeyError:
            pass
    out = subprocess.run(
        ["/usr/bin/python3", "-I", "-c", query, sqlite], check=True, timeout=30, cwd="/", env={},
        stdin=subprocess.DEVNULL, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL,
        start_new_session=True, **account,
    ).stdout.decode("utf-8")
    return out[len("found "):] if out.startswith("found ") else None

def load_sqlite_dep():
    if not os.path.isfile(sqlite):
        return None, "missing"
    try:
        payload = domain_state()
    except Exception:
        return None, "unreadable"
    if payload is None:
        return None, "empty"
    try:
        dep = json.loads(payload)
    except (TypeError, json.JSONDecodeError):
        return None, "unreadable"
    if not isinstance(dep, dict):
        return None, "unreadable"
    return dep, "sqlite"

dep, dep_source = load_sqlite_dep()
if dep_source == "empty":
    print("         no domain configured")
    print("SCOPE:none")
    print("TUNNEL:none")
    print("STATUS:no_domain")
    raise SystemExit(0)

if dep is not None and (dep.get("dns_provider") or "").strip().lower() == "manual":
    print("         manual DNS — Cloudflare API skipped")
    print("SCOPE:none")
    print("TUNNEL:none")
    print("STATUS:manual_dns")
    raise SystemExit(0)

token = read_token()
if not token:
    print("         warn: no Cloudflare token — remove DNS/tunnel/Access in dashboard", file=sys.stderr)
    print("SCOPE:none")
    print("TUNNEL:none")
    print("STATUS:no_token")
    raise SystemExit(0)

hosts = set()
account = ""
zone = ""
tunnel_id = ""
apps = []
records = []
scope = "full"

if dep is not None:
    account = str(dep.get("account_id") or "").strip()
    zone = str(dep.get("zone_id") or "").strip()
    tunnel_id = str(dep.get("tunnel_id") or "").strip()
    apps = list(dep.get("access_apps") or [])
    if not apps and dep.get("access_app_id"):
        apps = [{
            "app_id": dep.get("access_app_id"),
            "policy_id": dep.get("access_policy_id") or "",
        }]
    records = list(dep.get("records") or [])
    for key in ("console_hostname", "hostname", "db_hostname", "rs_hostname", "redis_hostname",
                "pgadmin_hostname", "redis_insight_hostname"):
        host = valid_host(dep.get(key) or "")
        if host:
            hosts.add(host)
else:
    print("         reconstructing Cloudflare inventory from local Redgres evidence")
    account, tunnel_id = decode_tunnel_ids()
    hosts = collect_hosts()

if not account or not tunnel_id:
    fb_account, fb_tunnel = decode_tunnel_ids()
    if not account:
        account = fb_account
    if not tunnel_id:
        tunnel_id = fb_tunnel
if not hosts:
    hosts = collect_hosts()

hosts = {h for h in hosts if valid_host(h)}
has_ids = bool(apps or records)
# SQLite may store short fixture IDs; decoded tunnel tokens stay ID_RE-validated above.
has_tunnel_ids = bool(account and tunnel_id and re.fullmatch(r"^[A-Za-z0-9_-]{1,128}$", account) and re.fullmatch(r"^[A-Za-z0-9_-]{1,128}$", tunnel_id))
# App-writable tunnel-token alone must not authorize DELETE; require SQLite or root footprint.
has_tunnel = bool(has_tunnel_ids and (dep_source == "sqlite" or root_uninstall_footprint()))
needs_named = bool(hosts) and not has_ids

if has_tunnel_ids and not has_tunnel:
    print("         warn: tunnel token present without root Redgres footprint; refusing remote tunnel delete", file=sys.stderr)

if needs_named:
    if not zone or not account:
        sample = sorted(hosts)[0]
        found_zone, found_account, _ = discover_zone(token, sample)
        if not zone:
            zone = found_zone
        if not account and found_account:
            account = found_account
    if not zone or not account:
        print("         warn: hostnames present but zone/account could not be resolved", file=sys.stderr)
        print("SCOPE:none")
        print("TUNNEL:preserved")
        print("STATUS:insufficient_evidence")
        raise SystemExit(0)

if not has_ids and not needs_named and not has_tunnel:
    print("         no reconstructible Cloudflare inventory")
    print("SCOPE:none")
    print("TUNNEL:none")
    print("STATUS:no_state")
    raise SystemExit(0)

if not has_ids and not needs_named and has_tunnel:
    scope = "tunnel_only"

failed = False
deleted_apps = set()

if apps and account:
    for binding in apps:
        app_id = binding.get("app_id") or ""
        policy_id = binding.get("policy_id") or ""
        if app_id and policy_id and not cf_delete(f"/accounts/{account}/access/apps/{app_id}/policies/{policy_id}", token):
            failed = True
        if app_id and app_id not in deleted_apps:
            if not cf_delete(f"/accounts/{account}/access/apps/{app_id}", token):
                failed = True
            deleted_apps.add(app_id)
elif needs_named and account:
    ok, listed = cf_request("GET", f"/accounts/{account}/access/apps", token)
    if not ok:
        failed = True
    else:
        listed = listed if isinstance(listed, list) else []
        for host in ui_hosts(hosts):
            for app in listed:
                app_id = str(app.get("id") or "").strip()
                if not app_id or app_id in deleted_apps:
                    continue
                if not access_app_matches(app.get("domain"), app.get("name"), host):
                    continue
                if not cf_delete(f"/accounts/{account}/access/apps/{app_id}", token):
                    failed = True
                deleted_apps.add(app_id)

if records and zone:
    for rec in records:
        rec_id = rec.get("id") or ""
        if rec_id and not cf_delete(f"/zones/{zone}/dns_records/{rec_id}", token):
            failed = True
elif needs_named and zone:
    for host in sorted(hosts):
        ok, listed = cf_request(
            "GET",
            f"/zones/{zone}/dns_records",
            token,
            "?name=" + urllib.parse.quote(host),
        )
        if not ok:
            failed = True
            continue
        listed = listed if isinstance(listed, list) else []
        for rec in listed:
            rec_id = str(rec.get("id") or "").strip()
            name = str(rec.get("name") or "").strip().lower().rstrip(".")
            if not rec_id or name != host:
                continue
            if not cf_delete(f"/zones/{zone}/dns_records/{rec_id}", token):
                failed = True

tunnel_status = "none"
if has_tunnel:
    tunnel_status = "preserved"
    if not failed:
        if cf_delete(f"/accounts/{account}/cfd_tunnel/{tunnel_id}/connections", token):
            if cf_delete(f"/accounts/{account}/cfd_tunnel/{tunnel_id}", token):
                tunnel_status = "deleted"
            else:
                failed = True
        else:
            failed = True

if scope == "tunnel_only":
    print("         Cloudflare tunnel disconnect attempted (DNS/Access require manual check)")
else:
    print("         Cloudflare disconnect attempted (DNS records, tunnel, Access)")
print(f"SCOPE:{scope}")
print(f"TUNNEL:{tunnel_status}")
print("STATUS:api_partial" if failed else "STATUS:api_ok")
PY
)"
  printf '%s\n' "${cf_out}" | grep -Ev '^(STATUS|TUNNEL|SCOPE):' || true
  redgres_uninstall_apply_cloudflare_result "${cf_out}"
  if redgres_uninstall_cloudflare_status_confirmed "${CF_API_STATUS}"; then
    return 0
  fi
  CF_REMOTE_INCOMPLETE=1
  case "${CF_API_STATUS}" in
    no_state|insufficient_evidence)
      printf '%b\n' "${YELLOW}Warning: no reconstructible Cloudflare inventory; continuing local purge. Remove leftover DNS/Access/tunnels in the dashboard.${NC}" >&2
      ;;
    no_token)
      printf '%b\n' "${YELLOW}Warning: no Cloudflare token; continuing local purge. Remove leftover DNS/Access/tunnels in the dashboard.${NC}" >&2
      ;;
    *)
      printf '%b\n' "${YELLOW}Warning: Cloudflare cleanup was not confirmed; continuing local purge. Remove leftover DNS/Access/tunnels in the dashboard.${NC}" >&2
      ;;
  esac
  return 0
}

purge_tls_certs() {
  local lineage_file='/etc/redgres/tls-lineage' lineage cert_name rc=0
  [[ "${KEEP_REMOTE}" -eq 1 ]] && return 0
  if [[ ! -e "${lineage_file}" ]]; then
    printf '%b\n' "         ${YELLOW}no trusted Redgres lineage; legacy Certbot certificates require manual review${NC}"
    return 0
  fi
  redgres_uninstall_delete_trusted_lineage "${lineage_file}" /usr/bin/certbot || rc=$?
  if [[ "${rc}" -ne 0 ]]; then
    CF_REMOTE_INCOMPLETE=1
    printf '%b\n' "${YELLOW}Warning: Certbot lineage cleanup could not be verified; continuing local purge. Review certificates manually if needed.${NC}" >&2
    return 0
  fi
  lineage="$(/usr/bin/head -n1 "${lineage_file}")"
  cert_name="${lineage##*/}"
  printf '%b\n' "         certbot lineage deleted for ${cert_name}"
}

purge_tls_local_copies() {
  local targets='/etc/redgres/tls-targets' metadata key value cluster='' pgbouncer=0 version name
  if [[ -f "${targets}" && ! -L "${targets}" ]]; then
    metadata="$(/usr/bin/stat -c '%U:%G:%a' "${targets}" 2>/dev/null || true)"
    if [[ "${metadata}" == "root:root:600" ]]; then
      while IFS='=' read -r key value; do
        case "${key}" in
          postgres_cluster) [[ "${value}" =~ ^[0-9]+/[a-z0-9_-]+$ ]] && cluster="${value}" ;;
          pgbouncer) [[ "${value}" == "0" || "${value}" == "1" ]] && pgbouncer="${value}" ;;
        esac
      done <"${targets}"
    fi
  fi
  rm -rf /etc/ssl/redgres /etc/redgres/tls 2>/dev/null || true
  rm -f /etc/letsencrypt/renewal-hooks/deploy/redgres-copy-certs.sh 2>/dev/null || true
  if [[ -n "${cluster}" ]]; then
    version="${cluster%%/*}"
    name="${cluster#*/}"
    # The folder is that of postgres, and conf.d can be a link.
    redgres_uninstall_as_postgres rm -f "/etc/postgresql/${version}/${name}/conf.d/redgres-ssl.conf" \
      "/etc/postgresql/${version}/${name}/redgres-fullchain.pem" \
      "/etc/postgresql/${version}/${name}/redgres-privkey.pem" 2>/dev/null || true
  fi
  if [[ "${pgbouncer}" == "1" ]]; then
    rm -f /etc/pgbouncer/redgres-fullchain.pem /etc/pgbouncer/redgres-privkey.pem 2>/dev/null || true
  fi
  rm -f /etc/redgres/tls-targets /etc/redgres/tls-lineage 2>/dev/null || true
}

purge_cloudflared_package() {
  [[ "${UNINSTALL_PURGE_CLOUDFLARED}" -eq 1 ]] || return 0
  redgres_uninstall_purge_installed cloudflared || true
  [[ "${UNINSTALL_REMOVE_CLOUDFLARED_REPOSITORY}" -eq 1 ]] && ! redgres_uninstall_pkg_installed cloudflared || return 0
  if redgres_uninstall_is_rhel; then
    redgres_uninstall_remove_repository /etc/yum.repos.d/cloudflared.repo /etc/pki/rpm-gpg/cloudflare.asc
  else
    redgres_uninstall_remove_repository /etc/apt/sources.list.d/cloudflared.list /usr/share/keyrings/cloudflare-main.gpg
  fi
}

redgres_docker_containers() {
  command -v docker >/dev/null 2>&1 || return 0
  docker ps -a --format '{{.ID}}|{{.Names}}|{{.Label "com.docker.compose.project"}}' 2>/dev/null |
    awk -F'|' -v n="${DOCKER_NAME_RE}" -v p="${DOCKER_PROJECT_RE}" \
      '$2 ~ n || $3 ~ p {print $1}'
}

# Only images Redgres pulled for its expert tools; `docker rmi` without -f leaves
# one that any other container still uses.
redgres_docker_images() {
  command -v docker >/dev/null 2>&1 || return 0
  docker images --format '{{.ID}} {{.Repository}}' 2>/dev/null |
    awk '$2 == "dpage/pgadmin4" || $2 == "redis/redisinsight" { print $1 }' | sort -u
}

redgres_docker_volumes() {
  command -v docker >/dev/null 2>&1 || return 0
  docker volume ls --format '{{.Name}}|{{.Labels}}' 2>/dev/null |
    awk -F'|' -v n="${DOCKER_VOLUME_RE}" \
      '$1 ~ n || $2 ~ /com\.docker\.compose\.project=redgres(,|$)/ {print $1}'
}

redgres_docker_networks() {
  command -v docker >/dev/null 2>&1 || return 0
  docker network ls --format '{{.Name}}|{{.Labels}}' 2>/dev/null |
    awk -F'|' -v n="${DOCKER_VOLUME_RE}" \
      '$1 ~ n || $2 ~ /com\.docker\.compose\.project=redgres(,|$)/ {print $1}'
}

stop_systemd_unit() {
  local unit="$1"
  systemctl stop "${unit}" 2>/dev/null || true
  systemctl disable "${unit}" 2>/dev/null || true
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

# Runs this script's own copy: the one on the host may predate the fix.
redgres_uninstall_firewall_command() {
  command -v ufw >/dev/null 2>&1 && printf 'ufw status numbered' || printf 'firewall-cmd --list-all-zones'
}

remove_bootstrap_firewall() {
  redgres_bootstrap_ufw_helper_body | bash -s
}

# firewalld has no comments, so the installer marks its rule with this priority.
# ARGS: COMMAND [OPTION]
remove_owned_firewalld_rules() {
  local zone rule
  while IFS=$'\t' read -r zone rule; do
    "$@" --zone="${zone}" --remove-rich-rule="${rule}" >/dev/null 2>&1 || return 1
  done < <("$@" --list-all-zones 2>/dev/null | awk '
    /^[^ \t]/ { zone = $1 }
    $1 == "rule" && $2 == "priority=\"8989\"" && / port port="8989" protocol=/ { sub(/^[ \t]+/, ""); print zone "\t" $0 }')
}

remove_owned_bootstrap_firewall_rules() {
  if command -v firewall-cmd >/dev/null 2>&1; then
    if firewall-cmd --state >/dev/null 2>&1; then
      remove_owned_firewalld_rules firewall-cmd && remove_owned_firewalld_rules firewall-cmd --permanent || return 1
    else
      remove_owned_firewalld_rules firewall-offline-cmd || return 1
    fi
  fi
  command -v ufw >/dev/null 2>&1 || return 0
  local i line rule
  for ((i = 0; i < 20; i++)); do
    line="$(ufw status numbered 2>/dev/null | grep -E '^\[ *[0-9]+\] +8989(/tcp)?( \(v6\))? .*# redgres-bootstrap' | head -1 || true)"
    [[ -n "${line}" ]] || return 0
    rule="$(printf '%s\n' "${line}" | grep -oE '^\[[[:space:]]*[0-9]+\]' | tr -cd '0-9')"
    [[ -n "${rule}" ]] || return 1
    ufw --force delete "${rule}" >/dev/null 2>&1 || return 1
  done
  return 1
}

# The rules that let other computers reach PostgreSQL. UFW stores the comment
# redgres-database in hex, and shows no rules at all while it is off. firewalld
# stores no comments: there the rules have a priority of their own, and stand in
# the list in force and in the permanent one.
remove_database_firewall_rules() {
  local file rule rules=() ports from
  if command -v firewall-cmd >/dev/null 2>&1; then
    if firewall-cmd --state >/dev/null 2>&1; then
      remove_firewalld_rules firewall-cmd || return 1
      remove_firewalld_rules firewall-cmd --permanent || return 1
    else
      remove_firewalld_rules firewall-offline-cmd || return 1
    fi
  fi
  command -v ufw >/dev/null 2>&1 || return 0
  for file in /etc/ufw/user.rules /etc/ufw/user6.rules; do
    [[ -f "${file}" ]] || continue
    mapfile -t rules < <(awk '$1 == "###" && $2 == "tuple" && $4 == "allow" && $5 == "tcp" && $NF == "comment=726564677265732d6461746162617365" { print $6, $9 }' "${file}")
    for rule in "${rules[@]}"; do
      read -r ports from <<<"${rule}"
      ufw delete allow from "${from}" to any port "${ports}" proto tcp >/dev/null 2>&1 || return 1
    done
  done
}

remove_firewalld_rules() { # COMMAND [--permanent]
  local all zone rules=()
  all="$("$@" --list-all-zones 2>/dev/null)" || return 1
  while read -r zone; do
    mapfile -t rules < <(awk -v zone="${zone}" '
      /^[^[:space:]]/ { here = ($1 == zone) }
      here && sub(/^[[:space:]]+rule priority="15432" /, "--remove-rich-rule=rule priority=\"15432\" ")' <<<"${all}")
    [[ "${#rules[@]}" -eq 0 ]] || "$@" --zone="${zone}" "${rules[@]}" >/dev/null 2>&1 || return 1
  done < <(awk '/^[^[:space:]]/ { print $1 }' <<<"${all}")
}

# After clusters are dropped and packages purged, remove dirs dpkg leaves behind.
# Never wipe /var/lib/postgresql while postgresql-* is still installed — that
# breaks a later fresh pg_createcluster (initdb Permission denied on 18/main).
purge_postgresql() {
  local remaining keys="/usr/share/postgresql-common/pgdg" saved
  if [[ "${#UNINSTALL_DROP_CLUSTERS[@]}" -gt 0 ]]; then
    UNINSTALL_DROP_FAILED=0
    redgres_uninstall_drop_postgres_clusters "${UNINSTALL_DROP_CLUSTERS[@]}" || UNINSTALL_DROP_FAILED=1
  fi
  [[ "${UNINSTALL_PURGE_POSTGRES}" -eq 1 ]] || return 0
  # Purging postgresql-N deletes all of /var/lib/postgresql/N, so look again
  # right before it instead of trusting the plan.
  remaining="$(redgres_uninstall_list_clusters | tr '\n' ' ')"
  if [[ -n "${remaining// /}" ]]; then
    printf '%b\n' "         ${YELLOW}PostgreSQL packages kept: cluster(s) ${remaining}still exist${NC}" >&2
    UNINSTALL_PURGE_POSTGRES=0
    return 0
  fi
  stop_systemd_unit postgresql.service
  stop_systemd_unit postgresql@.service
  saved="$(mktemp -d /tmp/redgres-uninstall-keys.XXXXXX)" || return 0
  cp -a "${keys}/." "${saved}/" 2>/dev/null || true
  redgres_uninstall_purge_postgresql_packages || true
  if redgres_uninstall_postgres_packages_present; then
    rm -rf "${saved}"
    printf '%b\n' "         ${YELLOW}postgresql packages still installed; leaving /var/lib/postgresql for retry${NC}" >&2
    return 0
  fi
  redgres_uninstall_remove_postgres_leftovers
  if redgres_uninstall_is_rhel; then
    # The installer made these itself. The library that stays gets its updates from there.
    rm -f /etc/logrotate.d/redgres-postgresql
    [[ "${UNINSTALL_KEEP_LIBPQ}" -eq 1 ]] ||
      redgres_uninstall_remove_repository /etc/yum.repos.d/redgres-postgresql.repo /etc/pki/rpm-gpg/redgres-pgdg.asc
    rm -rf /var/cache/dnf/redgres-postgresql-*
  else
    [[ "${UNINSTALL_REMOVE_POSTGRES_REPOSITORY}" -eq 0 ]] ||
      redgres_uninstall_remove_repository /etc/apt/sources.list.d/pgdg.sources /etc/apt/keyrings/apt.postgresql.org.asc
    # Its key was in postgresql-common. For an entry of the owner it has to stay: without
    # it apt-get update reports errors, or fails.
    if [[ ! -e "${keys}" ]] && grep -RqsF -- "${keys}/" /etc/apt/sources.list /etc/apt/sources.list.d; then
      install -d -m 0755 "${keys}" && cp -a "${saved}"/* "${keys}/" 2>/dev/null || true
    fi
  fi
  rm -rf "${saved}"
}

purge_redis_native() {
  [[ "${UNINSTALL_PURGE_NATIVE_REDIS}" -eq 1 ]] || return 0
  stop_systemd_unit redis-server.service
  stop_systemd_unit redis.service
  redgres_uninstall_purge_native_redis_packages || true
}

purge_pgbouncer() {
  [[ "${UNINSTALL_PURGE_PGBOUNCER}" -eq 1 ]] || return 0
  stop_systemd_unit pgbouncer.service
  redgres_uninstall_purge_installed pgbouncer || true
  # The packages leave what they did not bring, and then the directory as well. rpm
  # also keeps a copy of each changed file, one of them with a password.
  rm -f /etc/pgbouncer/redgres-hba.conf 2>/dev/null || true
  if redgres_uninstall_is_rhel && ! redgres_uninstall_pkg_installed pgbouncer; then
    rm -rf /etc/pgbouncer /var/log/pgbouncer
  fi
  rmdir /etc/pgbouncer 2>/dev/null || true
}

redgres_quiesce_domain_tls() {
  local unit
  command -v systemctl >/dev/null 2>&1 || return 0
  REDGRES_UNINSTALL_APP_WAS_ACTIVE=0
  REDGRES_UNINSTALL_TLS_PATH_WAS_ACTIVE=0
  systemctl is-active --quiet redgres.service && REDGRES_UNINSTALL_APP_WAS_ACTIVE=1
  systemctl is-active --quiet redgres-tls-issue.path && REDGRES_UNINSTALL_TLS_PATH_WAS_ACTIVE=1
  REDGRES_UNINSTALL_QUIESCE_GUARD=1
  redgres_uninstall_quiesce_cloudflare || return 1
  systemctl stop redgres-tls-issue.path >/dev/null 2>&1 || true
  systemctl stop redgres.service >/dev/null 2>&1 || true
  systemctl stop redgres-tls-issue.service >/dev/null 2>&1 || true
  for unit in redgres-tls-issue.path redgres.service redgres-tls-issue.service; do
    if systemctl is-active --quiet "${unit}"; then
      printf '%b\n' "${RED}Error: domain/TLS services could not be quiesced; cleanup aborted.${NC}" >&2
      return 1
    fi
  done
}

already_removed_rc=0
redgres_uninstall_exit_if_already_removed "${APP_ONLY}" "${UNINSTALL_LOCAL_PATHS[@]}" || already_removed_rc=$?
case "${already_removed_rc}" in
  0) ;;
  10)
    if ! remove_owned_bootstrap_firewall_rules; then
      printf '%s\n' 'Error: tagged Redgres bootstrap firewall rules could not be removed.' >&2
      exit 1
    fi
    if [[ "${APP_ONLY}" -eq 0 ]] && ! remove_database_firewall_rules; then
      printf '%s\n' 'Error: the firewall rules for PostgreSQL could not be removed.' >&2
      exit 1
    fi
    redgres_uninstall_enter_safe_cwd || true
    while IFS= read -r checkout || [[ -n "${checkout}" ]]; do
      [[ -n "${checkout}" ]] || continue
      rm -rf "${checkout}" 2>/dev/null || true
    done < <(redgres_uninstall_collect_git_checkouts)
    exit 0
    ;;
  *) exit "${already_removed_rc}" ;;
esac

# ── 0. Cloudflare + TLS (before local state is deleted) ─────────────────────
if [[ "${APP_ONLY}" -eq 0 ]]; then
  redgres_quiesce_domain_tls || exit 1
fi
if [[ "${APP_ONLY}" -eq 0 && "${KEEP_REMOTE}" -eq 0 ]]; then
  step "  ${CYAN}[0/8]${NC} Cloudflare + TLS cleanup... "
  remote_cloudflare_disconnect
  purge_tls_certs
  purge_tls_local_copies
  if [[ "${CF_REMOTE_INCOMPLETE}" -eq 1 ]]; then
    printf '%b\n' "${YELLOW}partial${NC}"
  else
    step_done
  fi
elif [[ "${APP_ONLY}" -eq 0 && "${KEEP_REMOTE}" -eq 1 ]]; then
  step "  ${CYAN}[0/8]${NC} Preserving remote Cloudflare + Certbot lineage; removing local TLS copies... "
  purge_tls_local_copies
  step_done
fi
REDGRES_UNINSTALL_QUIESCE_GUARD=0

# The tunnel and TLS helpers belong to the kept config; without the stored
# secrets (--purge-state) they have nothing to run with.
REMOVE_DOMAIN_RUNTIME=1
if [[ "${APP_ONLY}" -eq 1 && "${PURGE_STATE}" -eq 0 ]]; then
  REMOVE_DOMAIN_RUNTIME=0
fi
FULL_STACK=0
if redgres_uninstall_is_full_stack; then
  FULL_STACK=1
fi
UNINSTALL_DROP_FAILED=0

# ── 1. Stop Redgres + tunnel units ───────────────────────────────────────────
if command -v systemctl >/dev/null 2>&1; then
  step "  ${CYAN}[1/8]${NC} Stopping Redgres services... "
  # The backup needs the binary, and must not run while the databases go away.
  stop_systemd_unit redgres-backup.timer
  stop_systemd_unit redgres-backup.service
  # Stopped in the middle of a change, it needs the binary to take the change back.
  stop_systemd_unit redgres-access.timer
  stop_systemd_unit redgres-access.path
  stop_systemd_unit redgres-access-again.service
  stop_systemd_unit redgres-access.service
  # The sockets first: a call would start their helper again.
  stop_systemd_unit redgres-terminal.socket
  stop_systemd_unit redgres-terminal.service
  stop_systemd_unit redgres-logs.socket
  stop_systemd_unit redgres-logs-tidy.timer
  stop_systemd_unit redgres-logs-tidy.path
  stop_systemd_unit redgres-logs-tidy.service
  # This waits for packages that are being installed right now.
  stop_systemd_unit redgres-care.timer
  stop_systemd_unit redgres-care.path
  stop_systemd_unit redgres-care.service
  stop_systemd_unit redgres.service
  # Only redgres.service wrote to this journal.
  systemctl stop systemd-journald@redgres.socket systemd-journald-varlink@redgres.socket systemd-journald@redgres.service 2>/dev/null || true
  stop_systemd_unit redgres-bootstrap-ufw-remove.path
  stop_systemd_unit redgres-bootstrap-ufw-remove.service
  if [[ "${REMOVE_DOMAIN_RUNTIME}" -eq 1 ]]; then
    stop_systemd_unit cloudflared-redgres.service
    stop_systemd_unit cloudflared-redgres.path
    stop_systemd_unit cloudflared-redgres-restart.service
    stop_systemd_unit redgres-tls-issue.path
    stop_systemd_unit redgres-tls-issue.service
  fi
  step_done
else
  step "  ${CYAN}[1/8]${NC} systemd not found "
  step_skip
fi

# ── 2. Bootstrap firewall ────────────────────────────────────────────────────
step "  ${CYAN}[2/8]${NC} Removing bootstrap firewall rule (8989)... "
if remove_bootstrap_firewall; then
  step_done
else
  printf '%b\n' "${YELLOW}failed${NC}"
  printf '%b\n' "         ${YELLOW}a firewall rule for port 8989 remains; see: $(redgres_uninstall_firewall_command)${NC}" >&2
fi
if [[ "${APP_ONLY}" -eq 0 ]] && ! remove_database_firewall_rules; then
  printf '%b\n' "         ${YELLOW}a firewall rule for PostgreSQL remains; see: $(redgres_uninstall_firewall_command)${NC}" >&2
fi

# ── 3. Docker workloads ──────────────────────────────────────────────────────
if [[ "${APP_ONLY}" -eq 0 ]]; then
  step "  ${CYAN}[3/8]${NC} Removing Redgres Docker containers... "
  if command -v docker >/dev/null 2>&1; then
    FOUND_CONTAINERS="$(redgres_docker_containers || true)"
    if [[ -f "${ETC_ROOT}/redis-compose.yml" ]]; then
      docker compose -f "${ETC_ROOT}/redis-compose.yml" down --volumes --remove-orphans 2>/dev/null || true
    fi
    if [[ -f "${ETC_ROOT}/expert-tools-compose.yml" ]]; then
      docker compose -f "${ETC_ROOT}/expert-tools-compose.yml" down --volumes --remove-orphans 2>/dev/null || true
    fi
    CONTAINERS="$(redgres_docker_containers || true)"
    if [[ -n "${CONTAINERS}" ]]; then
      docker stop ${CONTAINERS} >/dev/null 2>&1 || true
      docker rm -f -v ${CONTAINERS} >/dev/null 2>&1 || true
    fi
    if [[ -n "${FOUND_CONTAINERS}" ]]; then
      step_done
      printf '%b\n' "         ${DIM}removed $(count_lines "${FOUND_CONTAINERS}") container(s)${NC}"
    else
      step_skip
    fi
    IMAGES="$(redgres_docker_images || true)"
    [[ -n "${IMAGES}" ]] && docker rmi ${IMAGES} >/dev/null 2>&1 || true
    VOLUMES="$(redgres_docker_volumes || true)"
    [[ -n "${VOLUMES}" ]] && docker volume rm -f ${VOLUMES} 2>/dev/null || true
    NETWORKS="$(redgres_docker_networks || true)"
    [[ -n "${NETWORKS}" ]] && docker network rm ${NETWORKS} 2>/dev/null || true
  else
    step_skip
  fi
else
  step "  ${CYAN}[3/8]${NC} Docker cleanup "
  step_skip
fi

# ── 4. PostgreSQL / Redis / PgBouncer ───────────────────────────────────────
if [[ "${APP_ONLY}" -eq 0 ]]; then
  step "  ${CYAN}[4/8]${NC} Removing PostgreSQL clusters and packages... "
  redgres_uninstall_repair_dpkg
  purge_postgresql
  step_done

  step "  ${CYAN}[5/8]${NC} Removing Redis, PgBouncer, and cloudflared... "
  purge_redis_native
  purge_pgbouncer
  purge_cloudflared_package
  # One retry after repair when a prior interrupted dpkg blocked the first purge.
  if [[ -n "$(redgres_uninstall_pending_packages 2>/dev/null || true)" ]]; then
    printf '%b\n' "         ${YELLOW}removing the remaining packages once more${NC}"
    redgres_uninstall_repair_dpkg
    purge_postgresql
    purge_redis_native
    purge_pgbouncer
    purge_cloudflared_package
  fi
  # Final leftover wipe only when postgresql packages are actually gone.
  if [[ "${UNINSTALL_PURGE_POSTGRES}" -eq 1 ]] && ! redgres_uninstall_postgres_packages_present; then
    redgres_uninstall_remove_postgres_leftovers
  fi
  step_done
else
  step "  ${CYAN}[4/8]${NC} PostgreSQL/Redis/PgBouncer "
  step_skip
  step "  ${CYAN}[5/8]${NC} (skipped — --app-only) "
  step_skip
fi

# ── 6. Systemd units + libexec ───────────────────────────────────────────────
step "  ${CYAN}[6/8]${NC} Removing systemd units and helpers... "
rm -f "${UNIT_PATH}" \
  /etc/systemd/system/redgres-bootstrap-ufw-remove.service \
  /etc/systemd/system/redgres-bootstrap-ufw-remove.path \
  /etc/systemd/system/redgres-access.path \
  /etc/systemd/system/redgres-access.timer \
  /etc/systemd/system/redgres-access.service \
  /etc/systemd/system/redgres-access-again.service \
  /etc/systemd/system/redgres-backup.service \
  /etc/systemd/system/redgres-backup.timer \
  /etc/systemd/system/redgres-terminal.socket \
  /etc/systemd/system/redgres-terminal.service \
  /etc/systemd/system/redgres-logs.socket \
  /etc/systemd/system/redgres-logs@.service \
  /etc/systemd/system/redgres-logs-tidy.service \
  /etc/systemd/system/redgres-logs-tidy.timer \
  /etc/systemd/system/redgres-logs-tidy.path \
  /etc/systemd/system/redgres-care.service \
  /etc/systemd/system/redgres-care.timer \
  /etc/systemd/system/redgres-care.path \
  /etc/systemd/journald@redgres.conf \
  "${LIBEXEC_ROOT}/bootstrap-ufw-remove.sh" \
  2>/dev/null || true
if [[ "${REMOVE_DOMAIN_RUNTIME}" -eq 1 ]]; then
  rm -f /etc/systemd/system/cloudflared-redgres.service \
    /etc/systemd/system/cloudflared-redgres.path \
    /etc/systemd/system/cloudflared-redgres-restart.service \
    /etc/systemd/system/redgres-tls-issue.service \
    /etc/systemd/system/redgres-tls-issue.path \
    2>/dev/null || true
  rm -rf "${LIBEXEC_ROOT}" 2>/dev/null || true
fi
if command -v systemctl >/dev/null 2>&1; then
  systemctl daemon-reload 2>/dev/null || true
  systemctl reset-failed 2>/dev/null || true
fi
step_done

# ── 7. Filesystem ────────────────────────────────────────────────────────────
step "  ${CYAN}[7/8]${NC} Removing Redgres files... "
redgres_uninstall_enter_safe_cwd || true
rm -rf "${OPT_ROOT}" 2>/dev/null || true
rm -f /usr/local/bin/redgres 2>/dev/null || true
# What the job for updates found and did last. It means nothing without the job.
rm -rf /var/lib/redgres-care "${VAR_ROOT}/server-care.request" 2>/dev/null || true
# Also with kept state: a later install must not apply an old request again.
rm -rf /var/lib/redgres-access "${VAR_ROOT}/postgres-access.request" 2>/dev/null || true

if [[ "${APP_ONLY}" -eq 0 ]]; then
  rm -rf "${ETC_ROOT}" "${VAR_ROOT}" /var/lib/redgres-tls /var/lib/redgres-release /var/lib/redgres-terminal 2>/dev/null || true
  # Without a record a second run could not tell which cluster is ours. The one the
  # installer wrote stays as it is; an older install gets one for its own cluster,
  # and only while that cluster still exists.
  if [[ "${UNINSTALL_DROP_FAILED}" -eq 1 ]]; then
    if [[ ! -e "${STATE_ROOT}/manifest" && ! -L "${STATE_ROOT}/manifest" && -n "${UNINSTALL_OWNED_CLUSTER}" ]] &&
      grep -Fxq -- "${UNINSTALL_OWNED_CLUSTER}" <<<"$(redgres_uninstall_list_clusters)"; then
      install -d -m 0700 "${STATE_ROOT}"
      (umask 077; printf 'postgres_cluster=%s\n' "${UNINSTALL_OWNED_CLUSTER}" >"${STATE_ROOT}/manifest")
    fi
  else
    rm -rf "${STATE_ROOT}" 2>/dev/null || true
  fi
else
  if [[ "${PURGE_CONFIG}" -eq 1 ]]; then
    redgres_uninstall_purge_config_dir "${ETC_ROOT}" "${FULL_STACK}" 2>/dev/null || true
  fi
  if [[ "${PURGE_STATE}" -eq 1 ]]; then
    redgres_uninstall_purge_state_dir "${VAR_ROOT}" "${FULL_STACK}" 2>/dev/null || true
    rm -rf /var/lib/redgres-tls /var/lib/redgres-release /var/lib/redgres-terminal 2>/dev/null || true
  fi
fi
if [[ "${APP_ONLY}" -eq 0 ]]; then
  rm -rf "${BACKUP_ROOT}" /var/log/redgres 2>/dev/null || true
  # The journal of redgres.service. Nothing would ever shorten it.
  rm -rf /var/log/journal/????????????????????????????????.redgres 2>/dev/null || true
  # When systemd last started each timer.
  rm -f /var/lib/systemd/timers/stamp-redgres-*.timer
  while IFS= read -r checkout || [[ -n "${checkout}" ]]; do
    [[ -n "${checkout}" ]] || continue
    rm -rf "${checkout}" 2>/dev/null || true
  done < <(redgres_uninstall_collect_git_checkouts)
fi
step_done

# ── 8. Leftover packages (after cwd is off the deleted checkout) ─────────────
APT_PURGE_LEFTOVERS=""
APT_AUTOREMOVE_HINT=0
if [[ "${APP_ONLY}" -eq 0 ]] && { command -v apt-get >/dev/null 2>&1 || redgres_uninstall_is_rhel; }; then
  step "  ${CYAN}[8/8]${NC} Removing leftover packages... "
  redgres_uninstall_enter_safe_cwd || true
  redgres_uninstall_repair_dpkg
  # No autoremove: it would also take packages of the operator that nothing
  # depends on any more. The report names the command instead.
  if (( UNINSTALL_PURGE_POSTGRES + UNINSTALL_PURGE_PGBOUNCER + UNINSTALL_PURGE_CLOUDFLARED > 0 )); then
    APT_AUTOREMOVE_HINT=1
  fi
  APT_PURGE_LEFTOVERS="$(redgres_uninstall_pending_packages 2>/dev/null || true)"
  if [[ -n "${APT_PURGE_LEFTOVERS}" ]]; then
    printf '%b\n' "${YELLOW}partial${NC}"
    printf '%b\n' "         ${YELLOW}still installed: $(printf '%s' "${APT_PURGE_LEFTOVERS}" | tr '\n' ' ')${NC}"
  else
    step_done
  fi
else
  step "  ${CYAN}[8/8]${NC} Leftover packages "
  step_skip
fi

# The first certificate of the databases, which Debian has from a package.
if [[ "${APP_ONLY}" -eq 0 && "${UNINSTALL_DROP_FAILED}" -eq 0 && -e /etc/pki/tls/private/ssl-cert-snakeoil.key ]] &&
  [[ " ${UNINSTALL_KEEP_CLUSTERS[*]-} " != *" ${UNINSTALL_OWNED_CLUSTER:-none} "* ]]; then
  rm -f /etc/pki/tls/private/ssl-cert-snakeoil.key /etc/pki/tls/private/ssl-cert-snakeoil.pem
  groupdel ssl-cert 2>/dev/null || true
fi

# Only the restore test ran as this account; it owns no files.
if id redgres-restore >/dev/null 2>&1; then
  userdel redgres-restore 2>/dev/null || true
fi

# Kept files stay owned by a real account, never by a number another user could get.
if [[ ! -e "${ETC_ROOT}" && ! -e "${VAR_ROOT}" ]]; then
  if id redgres >/dev/null 2>&1; then
    userdel redgres 2>/dev/null || true
  fi
  if getent group redgres >/dev/null 2>&1; then
    groupdel redgres 2>/dev/null || true
  fi
fi

BUSY=""
if command -v ss >/dev/null 2>&1; then
  BUSY="$(ss -tlnH 2>/dev/null | awk '{print $4}' | grep -oE ':(8790|8989|5432|6379|6380|6432|5540|5050)$' | sort -u | tr '\n' ' ' || true)"
fi

log=""
if [[ "${APP_ONLY}" -eq 1 ]]; then
  log="${GREEN}${BOLD}Redgres application uninstalled.${NC}"
elif [[ "${UNINSTALL_DROP_FAILED}" -eq 1 ]]; then
  log="${YELLOW}${BOLD}Redgres files removed, but PostgreSQL cluster(s) ${UNINSTALL_FAILED_CLUSTERS[*]} could not be deleted. Run this script again$([[ "${PURGE_ALL_DATABASES}" -eq 0 ]] || printf ' with --purge-all-databases').${NC}"
elif [[ "${#UNINSTALL_KEEP_CLUSTERS[@]}" -gt 0 ]]; then
  log="${GREEN}${BOLD}Redgres removed.${NC} Kept PostgreSQL cluster(s) it did not create: ${UNINSTALL_KEEP_CLUSTERS[*]}"
elif [[ -n "${APT_PURGE_LEFTOVERS}" ]]; then
  log="${YELLOW}${BOLD}Redgres files removed, but some packages are still installed.${NC}"
else
  log="${GREEN}${BOLD}Redgres fully removed. Host is clean for a fresh install.${NC}"
fi
printf '%b\n' ""
printf '%b\n' "  ${log}"
if [[ -n "${APT_PURGE_LEFTOVERS}" ]] && redgres_uninstall_is_rhel; then
  printf '%b\n' "  ${YELLOW}Run:${NC} sudo dnf remove $(printf '%s' "${APT_PURGE_LEFTOVERS}" | tr '\n' ' ')"
elif [[ -n "${APT_PURGE_LEFTOVERS}" ]]; then
  printf '%b\n' "  ${YELLOW}Run:${NC} sudo dpkg --configure -a && sudo apt-get -f install -y"
  printf '%b\n' "  ${YELLOW}Then:${NC} sudo apt-get purge -y $(printf '%s' "${APT_PURGE_LEFTOVERS}" | tr '\n' ' ')"
fi
if [[ "${APT_AUTOREMOVE_HINT}" -eq 1 ]]; then
  printf '%b\n' "  ${DIM}Dependencies of the removed packages may remain. Check the list before you confirm: sudo $(redgres_uninstall_is_rhel && printf 'dnf' || printf 'apt-get') autoremove${NC}"
fi
if [[ -n "${BUSY}" ]]; then
  printf '%b\n' "  ${YELLOW}Note:${NC} ports still in use (non-Redgres or stale socket): ${BUSY}"
  printf '%b\n' "  ${DIM}Check with: ss -tlnp${NC}"
else
  printf '%b\n' "  ${DIM}Redgres ports (8790, 8989, 5432, 6379, 6380, 6432) are free.${NC}"
fi
if [[ "${APP_ONLY}" -eq 0 ]]; then
  print_cloudflare_followup
  if [[ "${CF_REMOTE_INCOMPLETE}" -eq 1 ]]; then
    printf '%b\n' "  ${YELLOW}Cloudflare/TLS remote cleanup was incomplete; local host purge continued.${NC}"
  fi
  printf '%b\n' "  ${DIM}Reinstall: curl -fsSL .../install.sh | sudo bash${NC}"
else
  printf '%b\n' "  ${DIM}PostgreSQL and Redis were not removed (--app-only).${NC}"
  if [[ "${REMOVE_DOMAIN_RUNTIME}" -eq 0 && -f /etc/systemd/system/cloudflared-redgres.service ]]; then
    printf '%b\n' "  ${DIM}The Cloudflare Tunnel connector was left running. Stop it with: systemctl disable --now cloudflared-redgres.service${NC}"
  fi
  if redgres_uninstall_database_open; then
    printf '%b\n' "  ${YELLOW}Other computers can still connect to PostgreSQL${NC} (5432 and 6432, firewall rules with the comment redgres-database)."
    printf '%b\n' "  ${DIM}Close it by hand: docs/OPERATIONS.md, \"PostgreSQL for other computers\"${NC}"
  fi
  printf '%b\n' "  ${DIM}Reinstall the application with the same data: curl -fsSL .../install.sh | sudo bash -s -- --app-only${NC}"
fi
printf '%b\n' ""
