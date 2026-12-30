#!/usr/bin/env bash
# Shared installer helpers (OPS-001/002 Partial). Do not source operator --config.
set -euo pipefail

# The output of the command that runs now. An interrupted run deletes it, so never one from outside.
REDGRES_COMMAND_OUTPUT=''

# While the live screen of an installation is on, this output is its log already.
redgres_log() {
  printf '%s%s\n' "${REDGRES_LOG_PREFIX:-}" "$*"
  [[ -z "${REDGRES_LOG_FD:-}" || -n "${REDGRES_PAINTER:-}" ]] || redgres_to_log "$*"
}

redgres_color_ok() {
  [[ -t 1 && -z "${NO_COLOR:-}" && "${TERM:-dumb}" != "dumb" ]]
}

# Compact live-install progress. ASCII steps so SSH/scripted logs stay readable.
redgres_section() {
  local current="$1" total="$2" title="$3"
  if redgres_color_ok; then
    printf '\n  \033[0;36m[%s/%s]\033[0m %s\n' "${current}" "${total}" "${title}"
  else
    printf '\n  [%s/%s] %s\n' "${current}" "${total}" "${title}"
  fi
}

# Drop secret-bearing lines; redact URL userinfo and token= in place so apt HTTPS errors remain.
redgres_cmd_log_safe_stream() {
  local -a line_by_line=()
  # mawk waits for more input than a line, except in this mode, which gawk does not know.
  [[ "$(/usr/bin/readlink -f /usr/bin/awk)" != */mawk* ]] || line_by_line=(-W interactive)
  # tolower(), not IGNORECASE: Ubuntu's default awk is mawk, which ignores it.
  /usr/bin/awk "${line_by_line[@]}" 'tolower($0) ~ /requirepass|password|auth |masterauth/ { next }
    { gsub(/:\/\/[^\/[:space:]]+:[^@\/[:space:]]+@/, "://[redacted]@"); gsub(/token=[^[:space:]]+/, "token=[redacted]"); print; fflush() }'
}

redgres_cmd_log_safe() {
  printf '%s\n' "$1" | redgres_cmd_log_safe_stream
}

redgres_run_filtered() {
  "$@" 2>&1 | redgres_cmd_log_safe_stream
  return "${PIPESTATUS[0]}"
}

# ARGS: TITLE FILE. A command failed and wrote FILE. All of it is in the log of the
# installation, if there is one; its end goes to the terminal, or to the screen that
# the live installation ends with.
redgres_show_failure() {
  redgres_log "$1 failed"
  redgres_file_failed "$2"
}

redgres_file_failed() {
  if [[ -n "${REDGRES_LOG_FD:-}" ]]; then
    redgres_file_to_log "$1"
    if [[ -n "${REDGRES_PAINTER:-}" ]]; then
      redgres_cmd_log_safe "$(/usr/bin/tail -n 50 "$1")" >"${REDGRES_PROGRESS_DIR}/tail" || true
      return 0
    fi
  fi
  redgres_cmd_log_safe "$(/usr/bin/tail -n 50 "$1")" >&2
}

# Run a command with stdout/stderr captured. Success stays quiet. Failure
# prints a secret-safe tail. Set REDGRES_INSTALL_VERBOSE=1 to pass through
# (still filtered).
redgres_run_quiet() {
  local title="$1"
  shift
  local log rc=0
  if [[ "${REDGRES_INSTALL_VERBOSE:-}" == '1' && -z "${REDGRES_LOG_FD:-}" ]]; then
    redgres_run_filtered "$@"
    return $?
  fi
  log="$(/usr/bin/mktemp "${REDGRES_RUN_DIR:-/tmp}/redgres-cmd.XXXXXX")" || return 1
  # shellcheck disable=SC2064
  trap "rm -f $(printf '%q' "${log}")" RETURN
  # shellcheck disable=SC2034
  REDGRES_COMMAND_OUTPUT="${log}"
  # Not `if cmd; then ... fi; rc=$?`: after a false `if` with no else, $? is 0.
  if [[ "${REDGRES_INSTALL_VERBOSE:-}" == '1' ]]; then
    if "$@" 2>&1 | /usr/bin/tee "${log}" | redgres_cmd_log_safe_stream; then rc=0; else rc="${PIPESTATUS[0]}"; fi
    redgres_file_to_log "${log}"
    /usr/bin/rm -f "${log}"
    return "${rc}"
  fi
  "$@" >"${log}" 2>&1 || rc=$?
  if [[ "${rc}" -eq 0 ]]; then
    [[ -z "${REDGRES_LOG_FD:-}" ]] || redgres_file_to_log "${log}"
    /usr/bin/rm -f "${log}"
    return 0
  fi
  redgres_show_failure "${title}" "${log}"
  /usr/bin/rm -f "${log}"
  return "${rc}"
}

# `systemctl enable --now` reports success on systemd 255 (Ubuntu 24.04) even when
# the unit could not start. `start` reports the failure.
redgres_enable_start() {
  systemctl enable "$1" >/dev/null 2>&1 && systemctl start "$1" >/dev/null 2>&1
}

# ARGS: UNIT. For triggers and timers. The web process can keep a trigger from
# starting, with a link that leads to itself in the place of the file it watches. So
# this says what to look at, and no caller ends an update or a rollback for it.
redgres_start_trigger() {
  local files
  redgres_enable_start "$1" && return 0
  files="$(/usr/bin/sed -n 's/^Path[A-Za-z]*=//p' "${REDGRES_SYSTEMD_UNIT_DIR:-/etc/systemd/system}/$1" 2>/dev/null | LC_ALL=C /usr/bin/sort -u | /usr/bin/paste -sd ' ' || true)"
  redgres_log "$1 did not start${files:+. It watches ${files}: look there for a link or a folder in the place of a file, and remove it}. Then: systemctl restart $1"
  return 1
}

# Only while the web process is stopped. Removes what it put in the place of a file
# that a trigger watches. Its own account does that, so a link leads root nowhere.
# Files stay, whatever is in them, and a folder with something in it is renamed.
redgres_clear_requests() {
  local dir="${REDGRES_VAR_DIR:-/var/lib/redgres}" account name
  account="$(redgres_folder_account "${dir}")" || return 0
  while IFS= read -r name; do
    redgres_log "$(redgres_plain "${dir}/${name}") was not a file, so it was removed or renamed"
  done < <(
    # shellcheck disable=SC2016
    redgres_run_as "${account}" /usr/bin/timeout 20 /bin/bash -c '
      cd -- "$1" || exit 0
      odd() { # NAME KIND
        [[ -e "$1" || -L "$1" ]] || return 0
        [[ -L "$1" ]] || ! test "$2" "$1" || return 0
        if [[ -d "$1" && ! -L "$1" ]]; then
          /usr/bin/rmdir -- "$1" 2>/dev/null || /usr/bin/mv -T -- "$1" "$(/usr/bin/mktemp -u "$1.not-a-file.XXXXXX")"
        else
          /usr/bin/rm -f -- "$1"
        fi && printf "%s\n" "$1"
      }
      odd secrets -d
      for name in tls-issue.request postgres-access.request server-care.request backup.request restore.request backup.stop bootstrap-ufw-remove.requested log-limit secrets/cloudflared-tunnel-token; do
        odd "${name}" -f
      done' redgres-clear "${dir}" </dev/null 2>/dev/null || true
  )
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

# ARGS: FILE. True when a power cut took what was in it: nothing is left, or zeros are in its place.
redgres_file_is_lost() {
  [[ -f "$1" && ! -L "$1" ]] && { [[ ! -s "$1" ]] || LC_ALL=C /usr/bin/grep -qaP '\x00' "$1"; }
}

redgres_die() {
  redgres_say_why "$*"
  exit 1
}

redgres_not_implemented() {
  redgres_say_why "$*"
  exit 2
}

# The live screen of an installation shows the reason itself, once it has stopped.
redgres_say_why() {
  [[ "${REDGRES_SCREEN:-off}" == live && -t 2 ]] || printf '%s\n' "$*" >&2
  [[ -z "${REDGRES_LOG_FD:-}" || -n "${REDGRES_PAINTER:-}" ]] || redgres_to_log "$*"
  [[ -z "${REDGRES_PROGRESS_DIR:-}" ]] || printf '%s\n' "$*" >"${REDGRES_PROGRESS_DIR}/reason" 2>/dev/null || true
}

redgres_mode_is_group_or_world_writable() {
  local mode="$1"
  (( (8#${mode} & 8#022) != 0 ))
}

# Select a non-symlink coreutils applet. Ubuntu 24.04 ships GNU regular files;
# Ubuntu 26.04 points /usr/bin/stat, /usr/bin/env, and /usr/bin/sha256sum at
# rust-coreutils symlinks.
# Keep this candidate list in sync with redgres_bootstrap_pick_stat in install.sh.
# Extra args, when present, replace the default candidate list (tests).
redgres_pick_coreutils_applet() {
  local applet="$1"
  local candidate
  shift
  local -a candidates=("$@")
  REDGRES_PICK_BIN=''
  REDGRES_PICK_PREFIX=()
  if [[ "${#candidates[@]}" -eq 0 ]]; then
    candidates=(
      "/usr/bin/${applet}"
      "/usr/bin/gnu${applet}"
      "/usr/lib/cargo/bin/coreutils/${applet}"
      "/usr/lib/cargo/bin/coreutils/coreutils"
      "/usr/bin/coreutils"
    )
  fi
  for candidate in "${candidates[@]}"; do
    [[ -x "${candidate}" && -f "${candidate}" && ! -L "${candidate}" ]] || continue
    REDGRES_PICK_BIN="${candidate}"
    if [[ "${candidate##*/}" == 'coreutils' ]]; then
      REDGRES_PICK_PREFIX=("${applet}")
    fi
    return 0
  done
  return 1
}

redgres_ensure_trusted_stat() {
  [[ -n "${REDGRES_STAT_BIN:-}" ]] && return 0
  redgres_pick_coreutils_applet stat || return 1
  REDGRES_STAT_BIN="${REDGRES_PICK_BIN}"
  REDGRES_STAT_PREFIX_ARGS=("${REDGRES_PICK_PREFIX[@]}")
}

redgres_ensure_trusted_env() {
  [[ -n "${REDGRES_ENV_BIN:-}" ]] && return 0
  redgres_pick_coreutils_applet env || return 1
  REDGRES_ENV_BIN="${REDGRES_PICK_BIN}"
  REDGRES_ENV_PREFIX_ARGS=("${REDGRES_PICK_PREFIX[@]}")
}

redgres_ensure_trusted_sha256sum() {
  [[ -n "${REDGRES_SHA256SUM_BIN:-}" ]] && return 0
  redgres_pick_coreutils_applet sha256sum || return 1
  REDGRES_SHA256SUM_BIN="${REDGRES_PICK_BIN}"
  REDGRES_SHA256SUM_PREFIX_ARGS=("${REDGRES_PICK_PREFIX[@]}")
}

redgres_stat() {
  redgres_ensure_trusted_stat || redgres_die 'trusted stat is unavailable'
  "${REDGRES_STAT_BIN}" "${REDGRES_STAT_PREFIX_ARGS[@]}" "$@"
}

redgres_env() {
  redgres_ensure_trusted_env || redgres_die 'trusted env is unavailable'
  "${REDGRES_ENV_BIN}" "${REDGRES_ENV_PREFIX_ARGS[@]}" "$@"
}

# Validate a path and every ancestor against the supported-host trust policy.
# The caller chooses the final object kind; symlinks are never accepted.
redgres_validate_trusted_path() {
  local label="$1"
  local candidate="$2"
  local kind="$3"
  local owner mode component

  [[ "${candidate}" == /* ]] || redgres_die "${label} is not trusted"
  redgres_ensure_trusted_stat || redgres_die 'trusted stat is unavailable'
  case "${kind}" in
    executable)
      [[ ! -L "${candidate}" && -f "${candidate}" && -x "${candidate}" ]] || redgres_die "${label} is not trusted"
      ;;
    file)
      [[ ! -L "${candidate}" && -f "${candidate}" ]] || redgres_die "${label} is not trusted"
      ;;
    directory)
      [[ ! -L "${candidate}" && -d "${candidate}" ]] || redgres_die "${label} is not trusted"
      ;;
    *)
      redgres_die "invalid trusted path kind"
      ;;
  esac

  read -r owner mode < <(redgres_stat -Lc '%u %a' -- "${candidate}") || redgres_die "${label} is not trusted"
  if [[ "${EUID}" -eq 0 ]]; then
    [[ "${owner}" == '0' ]] || redgres_die "${label} is not trusted"
  else
    [[ "${owner}" == '0' || "${owner}" == "${EUID}" ]] || redgres_die "${label} is not trusted"
  fi
  redgres_mode_is_group_or_world_writable "${mode}" && redgres_die "${label} is not trusted"

  if [[ "${kind}" == 'directory' ]]; then
    component="${candidate}"
  else
    component="${candidate%/*}"
    [[ -n "${component}" ]] || component='/'
  fi
  while :; do
    [[ ! -L "${component}" && -d "${component}" ]] || redgres_die "${label} is not trusted"
    read -r owner mode < <(redgres_stat -Lc '%u %a' -- "${component}") || redgres_die "${label} is not trusted"
    if [[ "${EUID}" -eq 0 ]]; then
      [[ "${owner}" == '0' ]] || redgres_die "${label} is not trusted"
    else
      [[ "${owner}" == '0' || "${owner}" == "${EUID}" ]] || redgres_die "${label} is not trusted"
    fi
    redgres_mode_is_group_or_world_writable "${mode}" && redgres_die "${label} is not trusted"
    [[ "${component}" == '/' ]] && break
    component="${component%/*}"
    [[ -n "${component}" ]] || component='/'
  done
}

# Open one trusted regular file and pin the descriptor to the validated path.
# The path is never echoed. The caller owns the returned descriptor.
redgres_open_trusted_readonly() {
  local label="$1"
  local candidate="$2"
  local out_fd_name="$3"
  local out_size_name="$4"
  local trusted_fd path_identity fd_identity trusted_size

  redgres_validate_trusted_path "${label}" "${candidate}" file
  exec {trusted_fd}<"${candidate}" || redgres_die "${label} is not trusted"
  path_identity="$(redgres_stat -Lc '%d:%i:%s' -- "${candidate}")" || redgres_die "${label} is not trusted"
  fd_identity="$(redgres_stat -Lc '%d:%i:%s' -- "/proc/self/fd/${trusted_fd}")" || redgres_die "${label} is not trusted"
  [[ "${path_identity}" == "${fd_identity}" ]] || redgres_die "${label} is not trusted"
  trusted_size="${fd_identity##*:}"
  [[ "${trusted_size}" =~ ^[0-9]+$ ]] || redgres_die "${label} is not trusted"
  printf -v "${out_fd_name}" '%s' "${trusted_fd}"
  printf -v "${out_size_name}" '%s' "${trusted_size}"
}

redgres_close_trusted_fd() {
  local opened_fd="$1"
  exec {opened_fd}<&-
}

redgres_require_trusted_unread_file() {
  local label="$1"
  local candidate="$2"
  local opened_fd opened_size
  redgres_open_trusted_readonly "${label}" "${candidate}" opened_fd opened_size
  redgres_close_trusted_fd "${opened_fd}"
}
