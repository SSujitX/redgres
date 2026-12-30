#!/usr/bin/env bash
# Root-owned installer records, outside /etc/redgres and /var/lib/redgres so an
# app-only uninstall or --purge-* never loses them:
#   journal   progress of one full-stack install, so a failed run can be resumed
#   manifest  what this installer created, so uninstall removes only that
# Both hold plain KEY=VALUE lines and never a secret.
set -euo pipefail

redgres_state_dir() {
  printf '%s' "${REDGRES_INSTALL_STATE_DIR:-/var/lib/redgres-install}"
}

redgres_journal_file() {
  printf '%s/journal' "$(redgres_state_dir)"
}

redgres_manifest_file() {
  printf '%s/manifest' "$(redgres_state_dir)"
}

redgres_state_prepare_dir() {
  local dir
  dir="$(redgres_state_dir)"
  [[ ! -L "${dir}" ]] || redgres_die 'installer state directory is not trusted'
  /usr/bin/mkdir -p "${dir}"
  if [[ "${EUID}" -eq 0 ]]; then
    /usr/bin/chown root:root "${dir}"
  fi
  /usr/bin/chmod 700 "${dir}"
}

# Prints the value and succeeds only when the key is present.
redgres_state_get() {
  local file="$1" key="$2"
  [[ -f "${file}" && ! -L "${file}" ]] || return 1
  /usr/bin/awk -v k="${key}" 'index($0, k "=") == 1 { v = substr($0, length(k) + 2); found = 1 } END { if (!found) exit 1; print v }' "${file}"
}

# ARGS: FILE KEY VALUE [KEY VALUE...]. All of them are written, or none.
redgres_state_set() {
  local file="$1" tmp keys=' ' lines=''
  shift
  while (($# > 0)); do
    [[ "$1" =~ ^[a-z][a-z0-9_]*$ && "${2-}" =~ ^[A-Za-z0-9./:_-]*$ ]] || redgres_die 'invalid installer state entry'
    keys+="$1= " lines+="$1=${2-}"$'\n'
    shift "$(($# > 1 ? 2 : 1))"
  done
  redgres_state_prepare_dir
  tmp="$(/usr/bin/mktemp "${file}.XXXXXX")" || redgres_die 'installer state could not be written'
  if [[ -f "${file}" ]]; then
    /usr/bin/awk -v keys="${keys}" '!index(keys, " " substr($0, 1, index($0, "=")) " ")' "${file}" >"${tmp}" ||
      redgres_die 'installer state could not be written'
  fi
  # On the disk before it has its name: with an empty journal nobody could go on.
  if ! printf '%s' "${lines}" >>"${tmp}" || ! /usr/bin/chmod 600 "${tmp}" || ! /usr/bin/sync "${tmp}" ||
    ! /usr/bin/mv -fT "${tmp}" "${file}"; then
    redgres_die 'installer state could not be written'
  fi
}

redgres_journal_get() {
  redgres_state_get "$(redgres_journal_file)" "$1"
}

redgres_journal_set() {
  redgres_state_set "$(redgres_journal_file)" "$@"
}

redgres_manifest_get() {
  redgres_state_get "$(redgres_manifest_file)" "$1"
}

redgres_manifest_set() {
  redgres_state_set "$(redgres_manifest_file)" "$@"
}

# Loads the journal and decides whether this run resumes an unfinished install.
# Sets REDGRES_INSTALL_RESUME, and REDGRES_SERVER_RESTARTED when the server has started again since
# then, to 0 or 1; any other situation stops.
redgres_journal_begin() {
  local journal key want have mismatch=''
  journal="$(redgres_journal_file)"
  REDGRES_INSTALL_RESUME=0
  REDGRES_SERVER_RESTARTED=0
  if [[ ! -e "${journal}" && ! -L "${journal}" ]]; then
    return 0
  fi
  redgres_validate_trusted_path 'installer journal' "${journal}" file
  if [[ "$(redgres_journal_get state || true)" == 'complete' ]]; then
    redgres_die "Redgres is already installed on this host by this installer. Use upgrade.sh to update it, or uninstall.sh to remove it first. If it has no account yet, this shows the link that creates it: $(redgres_sudo)/opt/redgres/current/redgres setup-link"
  fi
  for key in mode postgres_version redis_mode redis_version pgbouncer_mode; do
    want="${!key}"
    have="$(redgres_journal_get "${key}" || true)"
    # What nobody said this time was answered before.
    [[ -n "${want}" ]] || printf -v "${key}" '%s' "${have}"
    [[ -z "${want}" || "${have}" == "${want}" ]] || mismatch="${mismatch} ${key}=${have:-unset}"
  done
  if [[ -n "${mismatch}" ]]; then
    redgres_die "an unfinished install on this host used different selections (${mismatch# }). Rerun with those, or run uninstall.sh to start over."
  fi
  # These can be other ones now: nothing that is done already depends on them.
  terminal_choice="${terminal_choice:-$(redgres_journal_get terminal || true)}"
  system_update="${system_update:-$(redgres_journal_get system_update || true)}"
  REDGRES_RELEASE="$(redgres_journal_get release || true)"
  if [[ -z "${REDGRES_BOOTSTRAP_ALLOW_FROM:-}" ]]; then
    REDGRES_BOOTSTRAP_ALLOW_FROM="$(redgres_journal_get bootstrap_from || true)"
  fi
  REDGRES_INSTALL_RESUME=1
  # Maybe its power was gone.
  [[ "$(redgres_journal_get boot || true)" == "$(redgres_boot_id)" ]] || REDGRES_SERVER_RESTARTED=1
  # What that run had begun to write.
  /usr/bin/rm -rf "${journal%/*}"/*.??????
}

# The start of the server in which this run works.
redgres_boot_id() {
  /usr/bin/cat "${REDGRES_BOOT_ID_FILE:-/proc/sys/kernel/random/boot_id}" 2>/dev/null || true
}

# In one write: a run that is stopped in the middle of it would leave a record with which
# nothing goes on.
redgres_journal_start() {
  local key
  local -a entries=()
  if [[ "${REDGRES_INSTALL_RESUME}" -ne 1 ]]; then
    entries=(state incomplete)
    for key in mode postgres_version redis_mode redis_version pgbouncer_mode; do
      entries+=("${key}" "${!key}")
    done
  elif [[ "${REDGRES_SERVER_RESTARTED:-0}" -eq 1 ]]; then
    entries=(images doubtful)
  fi
  # So that a run after this one asks nothing.
  entries+=(boot "$(redgres_boot_id)" terminal "${terminal_choice:-no}" system_update "${system_update:-no}" release "${REDGRES_RELEASE:-}"
    bootstrap_from "${REDGRES_BOOTSTRAP_ALLOW_FROM:-${REDGRES_BOOTSTRAP_NOBODY:-}}")
  redgres_journal_set "${entries[@]}"
}

# After a power cut a file can have its name and nothing in it, and the run that goes on takes
# some of them as they are. So the work of the stages before is on the disk first.
redgres_journal_stage() {
  /usr/bin/sync -f /etc /usr /var/lib 2>/dev/null || true
  redgres_journal_set stage "$1"
  redgres_journal_set "started_$1" 1
}

redgres_journal_started() {
  [[ "$(redgres_journal_get "started_$1" || true)" == '1' ]]
}

# --- what was here before, so that a full uninstall leaves the server as it was ---
#   before   names of packages, accounts and groups, and a few settings, saved once,
#            before the first change of the first run; "end" is the last line
#   brought  the packages that our own installs added after that, one on each line, and
#            "asked NAME" for those that were asked for
# Without "before" (Redgres 1.3 and older) the uninstall keeps Docker and what came along.

# rpm keeps the keys it trusts as packages that all have one name.
redgres_record_names() {
  if redgres_is_rhel; then
    /usr/bin/rpm -qa --qf '%{NAME} %{VERSION}-%{RELEASE}\n' |
      /usr/bin/awk '{ print ($1 == "gpg-pubkey" ? $1 "-" $2 : $1) }'
  else
    /usr/bin/dpkg-query -W -f '${db:Status-Status} ${Package}\n' | /usr/bin/awk '$1 == "installed" { print $2 }'
  fi | LC_ALL=C /usr/bin/sort -u
}

# ARGS: FILE. Stdin becomes the record, complete or not at all.
redgres_record_write() {
  local tmp
  redgres_state_prepare_dir
  # On the disk before it has its name: a power cut would leave a file with nothing in it.
  if ! tmp="$(/usr/bin/mktemp "$1.XXXXXX")" || ! /usr/bin/cat >"${tmp}" || ! /usr/bin/sync "${tmp}" ||
    ! /usr/bin/mv -fT "${tmp}" "$1"; then
    redgres_die 'installer state could not be written'
  fi
}

# Must run before the first change. In a run that goes on after something was installed it is too late.
redgres_record_before() {
  local file names path
  file="$(redgres_state_dir)/before"
  # rpm that is killed while it removes a package still calls it installed, without its files. So
  # what the uninstall had on its list counts as cut off, and is installed once more.
  if redgres_is_rhel && [[ -f "${file}" && -s "${file%/*}/packages-go" ]]; then
    names="$(if [[ -f "${file%/*}/coming" ]]; then /usr/bin/cat "${file%/*}/coming"; else redgres_record_names; fi)" &&
      LC_ALL=C /usr/bin/comm -23 - <(LC_ALL=C /usr/bin/sort -u "${file%/*}/packages-go") <<<"${names}" | redgres_record_write "${file%/*}/coming"
  fi
  # Notes of an uninstall that was cut off. Now everything is installed again.
  /usr/bin/rm -f "${file%/*}/"{docker-goes,domain-done,packages-go}
  if [[ "$(/usr/bin/tail -n 1 "${file}" 2>/dev/null || true)" == end || -L "${file}" || -n "$(redgres_journal_get stage || true)" ]]; then
    return 0
  fi
  names="$(redgres_record_names)" || redgres_die 'the list of installed packages could not be read'
  {
    /usr/bin/sed 's/^/package /' <<<"${names}"
    /usr/bin/getent passwd | /usr/bin/sed 's/^\([^:]*\):.*/user \1/'
    /usr/bin/getent group | /usr/bin/sed 's/^\([^:]*\):.*/group \1/'
    printf 'hostname %s\n' "$(/usr/bin/hostname 2>/dev/null || true)"
    printf 'ip_forward %s\n' "$(/usr/bin/cat /proc/sys/net/ipv4/ip_forward 2>/dev/null || true)"
    if /usr/bin/grep -qxF '127.0.1.1 redgres' /etc/hosts; then printf 'hosts-line\n'; fi
    for path in /etc/docker /var/lib/docker /var/lib/containerd /etc/letsencrypt /var/lib/letsencrypt \
      /var/log/letsencrypt /etc/apt/keyrings /etc/apt/sources.list.d/docker.sources /etc/yum.repos.d/docker-ce.repo \
      /etc/dnf/modules.d/postgresql.module /usr/local/etc/cloudflared \
      /etc/firewalld/zones/*.xml /etc/firewalld/policies/*.xml; do
      # A disk that is mounted for Docker, for example: what is in it later came with us.
      if [[ -d "${path}" && ! -L "${path}" && -z "$(/usr/bin/ls -A "${path}")" ]]; then
        printf 'empty %s %s\n' "${path}" "$(/usr/bin/stat -c %a "${path}")"
      elif [[ -e "${path}" || -L "${path}" ]]; then
        printf 'path %s\n' "${path}"
      fi
    done
    printf 'end\n'
  } | redgres_record_write "${file}"
}

# ARGS: PACKAGE
redgres_record_asked() {
  local file
  file="$(redgres_state_dir)/brought"
  /usr/bin/grep -qsxF -- "asked $1" "${file}" || printf 'asked %s\n' "$1" >>"${file}"
  /usr/bin/sync "${file}"
}

# These two go around an install of ours. apt tells its hook what comes while nobody else can
# install anything, and before the first file is unpacked, so that an interrupted run is in the
# record as well. rpm gives everything of one run the same number. ARGS: [PACKAGE]
redgres_record_start() {
  local dir
  dir="$(redgres_state_dir)"
  unset APT_CONFIG
  [[ -f "${dir}/before" && ! -L "${dir}/before" ]] || return 0
  # Now, because a run that is killed leaves this package as one that somebody chose.
  [[ -z "${1:-}" ]] || redgres_package_installed "$1" || redgres_record_asked "$1"
  if redgres_is_rhel; then
    redgres_record_end
    redgres_record_names | redgres_record_write "${dir}/coming"
    return $?
  fi
  redgres_record_write "${dir}/apt-hook" <<EOF
while IFS= read -r file; do
  name="\${file##*/}" && name="\${name%%_*}"
  [ "\$(/usr/bin/dpkg-query -W -f '\${db:Status-Status}' "\${name}" 2>/dev/null)" = installed ] || printf '%s\\n' "\${name}"
done >>'${dir}/brought'
EOF
  # dpkg puts the record and the list of what came along by itself on the disk before it unpacks
  # anything. apt writes that list after its own hooks.
  redgres_record_write "${dir}/apt-hook.conf" <<EOF
DPkg::Pre-Install-Pkgs { "/bin/sh ${dir}/apt-hook"; };
DPkg::Options { "--pre-invoke=/usr/bin/sync ${dir}/brought /var/lib/apt/extended_states 2>/dev/null || true"; };
EOF
  export APT_CONFIG="${dir}/apt-hook.conf"
}

# ARGS: [PACKAGE]. Without one it finishes what an interrupted run left.
# shellcheck disable=SC2120 # platform.sh gives the name
redgres_record_end() {
  local dir names run='' asked="${1:-}"
  dir="$(redgres_state_dir)"
  unset APT_CONFIG
  [[ -f "${dir}/before" && ! -L "${dir}/before" ]] || return 0
  if redgres_is_rhel; then
    [[ -f "${dir}/coming" && ! -L "${dir}/coming" ]] || return 0
    names="$(redgres_record_names)" || return 1
    # It can be asked for as NAME-VERSION.
    if [[ -n "${1:-}" ]] && run="$(/usr/bin/rpm -q --qf '%{INSTALLTID} %{NAME}\n' "$1" 2>/dev/null)"; then
      run="${run%%$'\n'*}" && asked="${run#* }"
      names="$({
        /usr/bin/rpm -qa --qf '%{INSTALLTID} %{NAME}\n' | /usr/bin/awk -v run="${run%% *}" '$1 == run { print $2 }'
        /usr/bin/grep '^gpg-pubkey-' <<<"${names}" || true
      } | LC_ALL=C /usr/bin/sort -u)"
    fi
    LC_ALL=C /usr/bin/comm -13 "${dir}/coming" - <<<"${names}" >>"${dir}/brought"
    /usr/bin/sync "${dir}/brought"
    /usr/bin/rm -f "${dir}/coming"
  fi
  if [[ -n "${asked}" ]] && /usr/bin/grep -qxF -- "${asked}" "${dir}/brought" 2>/dev/null; then
    redgres_record_asked "${asked}"
  fi
}
