#!/usr/bin/env bash
# What differs between the systems Redgres installs on (ADR-021). The rest of the
# installer asks here and never looks at the name of a system. Needs common.sh, and
# mutate.sh for installing packages.
set -euo pipefail

# Only systems that passed the rehearsal of ADR-021.
REDGRES_SYSTEMS='Ubuntu 22.04, 24.04 or 26.04, or Debian 12 or 13'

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
# relatives that only claim to be alike (ID_LIKE). ARGS: ID VERSION_ID CODENAME [NAME]
redgres_system_family() {
  case "$1 $2 $3" in
    'ubuntu 22.04 jammy' | 'ubuntu 24.04 noble' | 'ubuntu 26.04 resolute' | 'debian 12 bookworm' | 'debian 13 trixie')
      printf '%s' debian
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
  REDGRES_OS_CODENAME="${VERSION_CODENAME}"
}

# For commands that are printed: a minimal Debian has no sudo, and root needs none.
redgres_sudo() {
  [[ ! -x /usr/bin/sudo ]] || printf 'sudo '
}

# The packages of the Docker engine, first the one whose version is reported.
# Debian 12 has an engine from 2023 and no Compose plugin, so Docker's own are used.
redgres_docker_packages() {
  case "${REDGRES_OS_ID:-} ${REDGRES_OS_VERSION_ID:-}" in
    'debian 12') printf '%s\n' docker-ce docker-ce-cli containerd.io ;;
    'debian 13') printf '%s\n' docker.io docker-cli ;;
    *) printf '%s\n' docker.io ;;
  esac
}

redgres_docker_compose_package() {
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
  ! redgres_apt_candidate docker-compose-plugin >/dev/null || return 0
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
# nothing else. ARGS: URL FINGERPRINT FILE
redgres_install_signing_key() {
  local url="$1" fingerprint="$2" file="$3" tmp
  redgres_apt_install gpg || return 1
  [[ ! -f "${file}" || "$(redgres_key_fingerprints "${file}")" != "${fingerprint}" ]] || return 0
  /usr/bin/install -d -m 0755 "$(/usr/bin/dirname "${file}")" || return 1
  tmp="$(/usr/bin/mktemp "${file}.XXXXXX")" || return 1
  if ! /usr/bin/curl -fsSL --proto '=https' --retry 3 --max-time 30 -o "${tmp}" "${url}"; then
    redgres_log "the signing key could not be downloaded: ${url}"
  elif [[ "$(redgres_key_fingerprints "${tmp}")" != "${fingerprint}" ]]; then
    redgres_log "the signing key at ${url} is not the expected one (${fingerprint})"
  elif /usr/bin/chmod 644 "${tmp}" && /usr/bin/mv -fT "${tmp}" "${file}"; then
    return 0
  fi
  /usr/bin/rm -f "${tmp}"
  return 1
}
