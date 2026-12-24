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

redgres_state_set() {
  local file="$1" key="$2" value="$3" tmp
  [[ "${key}" =~ ^[a-z][a-z0-9_]*$ && "${value}" =~ ^[A-Za-z0-9./:_-]*$ ]] || redgres_die 'invalid installer state entry'
  redgres_state_prepare_dir
  tmp="$(/usr/bin/mktemp "${file}.XXXXXX")" || redgres_die 'installer state could not be written'
  if [[ -f "${file}" ]]; then
    /usr/bin/awk -v k="${key}" 'index($0, k "=") != 1' "${file}" >"${tmp}" || redgres_die 'installer state could not be written'
  fi
  printf '%s=%s\n' "${key}" "${value}" >>"${tmp}" || redgres_die 'installer state could not be written'
  /usr/bin/chmod 600 "${tmp}"
  /usr/bin/mv -fT "${tmp}" "${file}" || redgres_die 'installer state could not be written'
}

redgres_journal_get() {
  redgres_state_get "$(redgres_journal_file)" "$1"
}

redgres_journal_set() {
  redgres_state_set "$(redgres_journal_file)" "$1" "$2"
}

redgres_manifest_get() {
  redgres_state_get "$(redgres_manifest_file)" "$1"
}

redgres_manifest_set() {
  redgres_state_set "$(redgres_manifest_file)" "$1" "$2"
}

# Loads the journal and decides whether this run resumes an unfinished install.
# Sets REDGRES_INSTALL_RESUME to 0 or 1; any other situation stops.
redgres_journal_begin() {
  local journal key want have mismatch=''
  journal="$(redgres_journal_file)"
  REDGRES_INSTALL_RESUME=0
  if [[ ! -e "${journal}" && ! -L "${journal}" ]]; then
    return 0
  fi
  redgres_validate_trusted_path 'installer journal' "${journal}" file
  if [[ "$(redgres_journal_get state || true)" == 'complete' ]]; then
    redgres_die 'Redgres is already installed on this host by this installer. Use upgrade.sh to update it, or uninstall.sh to remove it first.'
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
}

redgres_journal_start() {
  local key
  if [[ "${REDGRES_INSTALL_RESUME}" -ne 1 ]]; then
    redgres_journal_set state incomplete
    for key in mode postgres_version redis_mode redis_version pgbouncer_mode; do
      redgres_journal_set "${key}" "${!key}"
    done
  fi
  # So that a run after this one asks nothing.
  redgres_journal_set terminal "${terminal_choice:-no}"
  redgres_journal_set system_update "${system_update:-no}"
  redgres_journal_set release "${REDGRES_RELEASE:-}"
  redgres_journal_set bootstrap_from "${REDGRES_BOOTSTRAP_ALLOW_FROM:-${REDGRES_BOOTSTRAP_NOBODY:-}}"
}

redgres_journal_stage() {
  redgres_journal_set stage "$1"
  redgres_journal_set "started_$1" 1
}

redgres_journal_started() {
  [[ "$(redgres_journal_get "started_$1" || true)" == '1' ]]
}
