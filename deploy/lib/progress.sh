#!/usr/bin/env bash
# One screen for the whole installation, redrawn in place, and the log that takes
# everything else (ADR-022). Needs common.sh and ui.sh.
#
#   redgres_screen_open                  finds out what can be shown here
#   redgres_screen_close                 gives the terminal back, whatever happened
#   redgres_failure TEXT...              what is below the step that failed
#   redgres_log_open                     starts /var/lib/redgres-install/install.log
#   redgres_wait_line TEXT               one line with a spinner, until redgres_screen_end
#   redgres_steps KEY|NAME|NAME WHEN DONE|WEIGHT...   the steps to come
#   redgres_step KEY                     the step before is done, this one begins
#   redgres_part PERCENT [NOTE]          the part before is done; this one fills the step up to PERCENT
#   redgres_part_of KEY PERCENT [NOTE]   the same, only while that step runs
#   redgres_note NOTE                    another note for the same part
#   redgres_screen_end done|failed       stops the painter and gives the output back
#
# A painter in the background draws. The shell that installs only writes two small
# files for it, so the picture moves while a command runs. Without a terminal, and with
# --verbose, the steps are plain lines and nothing here draws.
set -euo pipefail

# off: not started. plain: lines. ui: a terminal, but the output goes elsewhere, so only
# the questions and the end are on it. live: the screen that is redrawn.
REDGRES_SCREEN=off
REDGRES_PAINTER=''
REDGRES_PROGRESS_DIR=''
REDGRES_LOG_FD=''
REDGRES_LOG_WRITER=''
REDGRES_STEP_KEYS=()
REDGRES_STEP_NAMES=()
REDGRES_STEP_DONE_NAMES=()
REDGRES_STEP_WEIGHTS=()
REDGRES_STEP_TIMES=()
REDGRES_STEP_AT=-1
REDGRES_PART_FROM=0
REDGRES_PART_TO=0
REDGRES_PART=0
REDGRES_NOTE=''
REDGRES_CLOCK=0
REDGRES_STARTED=0
REDGRES_STEP_STARTED=0
# When another program holds the lock of the packages.
REDGRES_LOCK_NOTE='waiting for another update to end'

redgres_install_log() {
  printf '%s' "${REDGRES_INSTALL_LOG:-/var/lib/redgres-install/install.log}"
}

# --- the terminal ---

# The installer works with LC_ALL=C. Only what is drawn follows the caller, whose
# terminal shows the marks of ui.sh when its language is written in UTF-8.
redgres_ui_locale() {
  local wanted="${1:-}"
  if [[ "${wanted,,}" == *utf-8 || "${wanted,,}" == *utf8 ]] && [[ "${TERM:-}" != linux ]]; then
    printf 'C.UTF-8'
  else
    printf 'C'
  fi
}

# ARGS: UI FUNCTION [ARG...]
redgres_ui() {
  local LC_ALL="${REDGRES_UI_LOCALE:-C}"
  "$@"
}

redgres_terminal_open() {
  [[ "${UI_OPEN}" -ne 1 ]] || return 0
  REDGRES_UI_LOCALE="$(redgres_ui_locale "${REDGRES_CALLER_LOCALE:-}")"
  redgres_ui ui_open
}

redgres_screen_open() {
  REDGRES_SCREEN=plain
  [[ "${REDGRES_INSTALL_VERBOSE:-}" != 1 ]] || return 0
  redgres_terminal_open || return 0
  REDGRES_SCREEN=ui
  [[ ! -t 1 ]] || REDGRES_SCREEN=live
  redgres_progress_dir
}

redgres_screen_close() {
  redgres_screen_end failed
  ui_close
  [[ -z "${REDGRES_PROGRESS_DIR}" ]] || /usr/bin/rm -rf -- "${REDGRES_PROGRESS_DIR}"
  REDGRES_PROGRESS_DIR=''
}

# How wide the text below the title is.
redgres_width() {
  REDGRES_WIDTH=$((UI_COLS < 62 ? UI_COLS - 4 : 58))
}

# ARGS: TEXT [INDENT [MARK]]. Whole words, as many on a line as there is room for. A word
# that is longer than a line stays whole: it can be a link or a path. MARK is one letter
# and stands before the first line.
redgres_paragraph() {
  local LC_ALL="${REDGRES_UI_LOCALE:-C}" word line='' indent="${2:-  }" lead="${2:-  }"
  [[ -z "${3:-}" ]] || lead="  $3 "
  local -a words=()
  redgres_width
  read -r -d '' -a words <<<"$1" || true
  for word in ${words[@]+"${words[@]}"}; do
    if [[ -n "${line}" ]] && ((${#line} + 1 + ${#word} > REDGRES_WIDTH + 2 - ${#indent})); then
      printf '%s%s\n' "${lead}" "${line}" >&"${UI_OUT}"
      line='' lead="${indent}"
    fi
    line+="${line:+ }${word}"
  done
  [[ -z "${line}" ]] || printf '%s%s\n' "${lead}" "${line}" >&"${UI_OUT}"
}

# ARGS: LABEL VALUE. A command or a path to copy: never cut, but on a line of its own when
# it does not fit beside its label.
redgres_fact() {
  if ((UI_LABEL_WIDTH + 2 + ${#2} >= UI_COLS)); then
    [[ -z "$1" ]] || printf '  %s%s%s\n' "${UI_DIM}" "$1" "${UI_OFF}" >&"${UI_OUT}"
    printf '  %s\n' "$2" >&"${UI_OUT}"
    return 0
  fi
  printf '  %s%s%s%*s%s\n' "${UI_DIM}" "$1" "${UI_OFF}" "$((UI_LABEL_WIDTH - ${#1}))" '' "$2" >&"${UI_OUT}"
}

# The last lines that a failed command wrote and that say something. ARGS: FILE COUNT
# The last useful lines, four rows at most. A long last line stands there alone and whole,
# or its end: that is where Docker says the cause. Sets REDGRES_ROWS. ARGS: WIDTH
redgres_failure_rows() {
  local LC_ALL="${REDGRES_UI_LOCALE:-C}" row line='' piece width="$1"
  REDGRES_ROWS=()
  while IFS= read -r row; do
    line="${row//$'\t'/ }"
    # Nobody reads a whole digest here, and the log has it.
    while [[ "${line}" =~ ^(.*sha256:[0-9a-f]{12})[0-9a-f]{52}(.*)$ ]]; do
      line="${BASH_REMATCH[1]}${BASH_REMATCH[2]}"
    done
    ((${#line} <= 290)) || line="${UI_DOTS}${line: -280}"
    line="$(redgres_plain "${line}")"
    line="${line#"${line%%[! ]*}"}"
    ui_cut "${line}" "${width}"
    REDGRES_ROWS+=("${UI_CUT}")
  done < <(redgres_telling_lines "${REDGRES_PROGRESS_DIR}/tail" 4)
  ((${#line} > width)) || return 0
  REDGRES_ROWS=()
  while ((${#line} > width)); do
    piece="${line:0:width}"
    # At a space, unless a long word would leave half of the row empty.
    row="${piece% *}"
    [[ "${line:width:1}" == ' ' ]] || ((2 * ${#row} <= width)) || piece="${row}"
    REDGRES_ROWS+=("${piece}")
    line="${line:${#piece}}"
    line="${line# }"
  done
  REDGRES_ROWS+=("${line}")
  ((${#REDGRES_ROWS[@]} <= 4)) || REDGRES_ROWS=("${REDGRES_ROWS[@]: -4}")
}

redgres_telling_lines() {
  local all telling
  all="$(/usr/bin/grep -av -e '^[[:space:]]*$' -e '^Reading ' -e '^Building ' -e '^(Reading database' -e '^Preparing to unpack' -e '^Selecting previously' "$1" || true)"
  telling="$(/usr/bin/grep -aiE '^(E|Err|W):|error|fail|cannot|could not|unable|denied|refused|no space|not found|timed? ?out' <<<"${all}" || true)"
  /usr/bin/tail -n "$2" <<<"${telling:-${all}}"
}

# ARGS: STATUS COMMAND. Below the step that failed: why, the last lines of the output, and
# how to go on. COMMAND is empty when nothing was changed.
redgres_failure() { # STATUS COMMAND
  local status="$1" command="$2" reason='' line
  if [[ -n "${REDGRES_PROGRESS_DIR}" && -s "${REDGRES_PROGRESS_DIR}/reason" ]]; then
    reason="$(redgres_plain "$(/usr/bin/head -c 2000 "${REDGRES_PROGRESS_DIR}/reason" | /usr/bin/tr '\n' ' ')")"
    reason="${reason%"${reason##*[! ]}"}"
  fi
  case "${status}" in
    129) reason='The connection was closed' ;;
    130) reason='Stopped with Ctrl+C' ;;
    143) reason='Another program stopped the installation' ;;
  esac
  reason="${reason:-This step ended with an error (status ${status})}"
  [[ "${reason}" == *[.!?] ]] || reason+='.'
  printf '\n' >&"${UI_OUT}"
  redgres_paragraph "${reason}"
  if [[ -n "${REDGRES_PROGRESS_DIR}" && -s "${REDGRES_PROGRESS_DIR}/tail" && "${status}" -lt 129 ]]; then
    printf '\n' >&"${UI_OUT}"
    redgres_failure_rows "$((UI_COLS - 5))"
    for line in "${REDGRES_ROWS[@]}"; do
      printf '    %s%s%s\n' "${UI_DIM}" "${line}" "${UI_OFF}" >&"${UI_OUT}"
    done
  fi
  if [[ -n "${command}" ]]; then
    printf '\n' >&"${UI_OUT}"
    redgres_paragraph 'What is installed stays. This command goes on from here:'
    printf '\n  %s%s%s\n' "${UI_BOLD}" "${command}" "${UI_OFF}" >&"${UI_OUT}"
  fi
  if [[ -n "${REDGRES_LOG_FD}" ]]; then
    printf '\n' >&"${UI_OUT}"
    redgres_fact 'Full log' "$(redgres_install_log)"
  fi
  printf '\n' >&"${UI_OUT}"
}

# Whether something draws at this moment.
redgres_live() {
  [[ -n "${REDGRES_PAINTER}" ]]
}

redgres_progress_dir() {
  [[ -z "${REDGRES_PROGRESS_DIR}" ]] || return 0
  REDGRES_PROGRESS_DIR="$(/usr/bin/mktemp -d "${REDGRES_RUN_DIR:-/run}/redgres-progress.XXXXXX")" ||
    redgres_die 'no folder could be made for the progress of the installation'
}

# Hundredths of a second since the server started. The clock on the wall can jump when a
# fresh server gets the right time.
redgres_clock() {
  local up=''
  { read -r up _ </proc/uptime; } 2>/dev/null || true
  if [[ "${up}" =~ ^[0-9]+\.[0-9][0-9]$ ]]; then
    REDGRES_CLOCK=$((10#${up/./}))
  else
    REDGRES_CLOCK=$((EPOCHSECONDS * 100))
  fi
}

# ARGS: HUNDREDTHS. Sets REDGRES_TIME to 41s, 1m 02s or 1h 02m.
redgres_time() {
  local s=$(($1 / 100))
  if ((s < 60)); then
    REDGRES_TIME="${s}s"
  elif ((s < 3600)); then
    printf -v REDGRES_TIME '%dm %02ds' "$((s / 60))" "$((s % 60))"
  else
    printf -v REDGRES_TIME '%dh %02dm' "$((s / 3600))" "$((s / 60 % 60))"
  fi
}

# --- the log ---

# Root's, for root alone, and new for every run. The one before is kept as .1. Not in
# /var/log: on some systems another account can put files there.
redgres_log_open() {
  local log dir
  [[ -z "${REDGRES_LOG_FD}" ]] || return 0
  log="$(redgres_install_log)"
  dir="${log%/*}"
  if ! /usr/bin/mkdir -p -m 0700 "${dir}" 2>/dev/null || [[ -L "${dir}" || ! -O "${dir}" ]] || ! /usr/bin/chmod 700 "${dir}"; then
    redgres_die "${dir} is not a folder of root alone. Look at what is there. Nothing was changed"
  fi
  if [[ -e "${log}" || -L "${log}" ]] && ! /usr/bin/mv -fT -- "${log}" "${log}.1" 2>/dev/null; then
    redgres_die "the log ${log} could not be renamed. Look at what is there. Nothing was changed"
  fi
  (umask 077 && exec /usr/bin/dd if=/dev/null "of=${log}" conv=excl oflag=nofollow status=none) 2>/dev/null ||
    redgres_die "the log ${log} could not be written. Is the disk full? Nothing was changed"
  # It has to write what comes after Ctrl+C, too, and ends when nobody can write any more.
  exec {REDGRES_LOG_FD}> >(
    trap '' INT HUP TERM QUIT
    redgres_cmd_log_safe_stream | /usr/bin/dd "of=${log}" conv=nocreat,notrunc oflag=nofollow,append bs=64K status=none
  )
  REDGRES_LOG_WRITER=$!
  redgres_to_log "Redgres installation, $(/usr/bin/date '+%Y-%m-%d %H:%M:%S %Z')"
}

redgres_to_log() {
  [[ -z "${REDGRES_LOG_FD}" ]] || { printf '%s\n' "$*" >&"${REDGRES_LOG_FD}"; } 2>/dev/null || true
}

# ARGS: FILE. All of what a command wrote.
redgres_file_to_log() {
  [[ -z "${REDGRES_LOG_FD}" ]] || { /usr/bin/cat -- "$1" >&"${REDGRES_LOG_FD}"; } 2>/dev/null || true
}

# Something that was started in this run can still hold the other end, so this does not
# wait for ever.
redgres_log_close() {
  local i
  [[ -n "${REDGRES_LOG_FD}" ]] || return 0
  exec {REDGRES_LOG_FD}>&-
  REDGRES_LOG_FD=''
  for ((i = 0; i < 40; i++)); do
    [[ -d "/proc/${REDGRES_LOG_WRITER}" ]] || break
    /usr/bin/sleep 0.05
  done
}

# --- what the installing shell says ---

redgres_steps() {
  local step rest
  REDGRES_STEP_KEYS=() REDGRES_STEP_NAMES=() REDGRES_STEP_DONE_NAMES=() REDGRES_STEP_WEIGHTS=() REDGRES_STEP_TIMES=()
  REDGRES_STEP_AT=-1
  for step in "$@"; do
    REDGRES_STEP_KEYS+=("${step%%|*}")
    rest="${step#*|}"
    REDGRES_STEP_NAMES+=("${rest%%|*}")
    rest="${rest#*|}"
    REDGRES_STEP_DONE_NAMES+=("${rest%%|*}")
    REDGRES_STEP_WEIGHTS+=("${rest#*|}")
  done
  redgres_clock
  REDGRES_STARTED="${REDGRES_CLOCK}"
  [[ "${REDGRES_SCREEN}" != live ]] || redgres_painter_start
}

redgres_step() {
  local i
  [[ "${REDGRES_SCREEN}" != off ]] || return 0
  redgres_clock
  for i in "${!REDGRES_STEP_KEYS[@]}"; do
    [[ "${REDGRES_STEP_KEYS[i]}" == "$1" ]] || continue
    ((REDGRES_STEP_AT < 0)) || REDGRES_STEP_TIMES[REDGRES_STEP_AT]=$((REDGRES_CLOCK - REDGRES_STEP_STARTED))
    REDGRES_STEP_AT="${i}"
    REDGRES_STEP_STARTED="${REDGRES_CLOCK}"
    REDGRES_PART_FROM=0 REDGRES_PART_TO=0 REDGRES_NOTE=''
    # What the last command of the step before said belongs to that step.
    REDGRES_PART=$((REDGRES_PART + 1))
    # Why an earlier command failed says nothing about this step.
    [[ -z "${REDGRES_PROGRESS_DIR}" ]] || /usr/bin/rm -f -- "${REDGRES_PROGRESS_DIR}/reason" "${REDGRES_PROGRESS_DIR}/tail"
    if redgres_live; then
      redgres_to_log ''
      redgres_to_log "== ${REDGRES_STEP_NAMES[i]}"
      redgres_tell running
    else
      redgres_section "$((i + 1))" "${#REDGRES_STEP_KEYS[@]}" "${REDGRES_STEP_NAMES[i]}"
      redgres_to_log "== ${REDGRES_STEP_NAMES[i]}"
    fi
    return 0
  done
  redgres_die "unknown step $1"
}

redgres_part() {
  redgres_live || return 0
  REDGRES_PART_FROM="${REDGRES_PART_TO}"
  REDGRES_PART_TO="$1"
  REDGRES_PART=$((REDGRES_PART + 1))
  REDGRES_NOTE="${2:-}"
  redgres_tell running
}

# For what an update of the application does as well, or a later step. ARGS: KEY PERCENT [NOTE]
redgres_part_of() {
  redgres_live && ((REDGRES_STEP_AT >= 0)) && [[ "${REDGRES_STEP_KEYS[REDGRES_STEP_AT]}" == "$1" ]] || return 0
  redgres_part "${@:2}"
}

redgres_note() {
  redgres_live || return 0
  REDGRES_NOTE="$1"
  # What the command before said does not count any more.
  redgres_work 0 '' keep
  redgres_tell running
}

# The painter can read while this writes, so every entry ends with a mark, and it keeps
# the former entry when the mark is missing. ARGS: running|done|failed
redgres_tell() {
  { printf '%s|%s|%s|%s|%s|%s|%s|.\n' "$1" "${REDGRES_STEP_AT}" "${REDGRES_PART}" "${REDGRES_PART_FROM}" "${REDGRES_PART_TO}" \
    "${REDGRES_STEP_TIMES[*]}" "${REDGRES_NOTE//|/ }" >"${REDGRES_PROGRESS_DIR}/now"; } 2>/dev/null || true
}

# How far the command of this part is. ARGS: PERMILLE NOTE [keep]. With keep the share
# stays and only the note goes.
REDGRES_WORK=0
redgres_work() {
  [[ -n "${3:-}" ]] || REDGRES_WORK="$1"
  { printf '%s|%s|%s|.\n' "${REDGRES_PART}" "${REDGRES_WORK}" "${2//|/ }" >"${REDGRES_PROGRESS_DIR}/work"; } 2>/dev/null || true
}

# ARGS: TEXT. One line with a spinner for what comes before the steps, and after them.
redgres_wait_line() {
  [[ "${REDGRES_SCREEN}" == live ]] || return 0
  REDGRES_STEP_KEYS=() REDGRES_STEP_WEIGHTS=() REDGRES_STEP_TIMES=() REDGRES_STEP_AT=-1
  REDGRES_STEP_NAMES=("$1")
  REDGRES_PART_FROM=0 REDGRES_PART_TO=0 REDGRES_NOTE=''
  redgres_clock
  REDGRES_STARTED="${REDGRES_CLOCK}"
  redgres_painter_start
}

redgres_painter_start() {
  redgres_tell running
  : >"${REDGRES_PROGRESS_DIR}/work"
  redgres_painter 2>/dev/null &
  REDGRES_PAINTER=$!
  exec {REDGRES_REAL_OUT}>&1 {REDGRES_REAL_ERR}>&2
  if [[ -n "${REDGRES_LOG_FD}" ]]; then
    exec 1>&"${REDGRES_LOG_FD}" 2>&1
  else
    exec 1>/dev/null 2>&1
  fi
}

# ARGS: done|failed. done takes the steps away, failed leaves them with a cross.
redgres_screen_end() {
  local i
  redgres_live || return 0
  if [[ "$1" == 'done' && "${REDGRES_STEP_AT}" -ge 0 ]]; then
    redgres_clock
    REDGRES_STEP_TIMES[REDGRES_STEP_AT]=$((REDGRES_CLOCK - REDGRES_STEP_STARTED))
  fi
  redgres_tell "$1"
  for ((i = 0; i < 60; i++)); do
    [[ -d "/proc/${REDGRES_PAINTER}" ]] && kill -0 "${REDGRES_PAINTER}" 2>/dev/null || break
    /usr/bin/sleep 0.05
  done
  # A terminal that takes nothing any more (Ctrl+S) would hold it for ever.
  kill -9 "${REDGRES_PAINTER}" 2>/dev/null || true
  wait "${REDGRES_PAINTER}" 2>/dev/null || true
  REDGRES_PAINTER=''
  exec 1>&"${REDGRES_REAL_OUT}" 2>&"${REDGRES_REAL_ERR}" {REDGRES_REAL_OUT}>&- {REDGRES_REAL_ERR}>&-
}

redgres_elapsed() {
  redgres_clock
  redgres_time "$((REDGRES_CLOCK - REDGRES_STARTED))"
}

# --- the painter ---

# Sets REDGRES_PERMILLE from the entries of the two files. ARGS: STEP FROM TO WORK
redgres_total() {
  local i all=0 before=0
  for i in "${!REDGRES_STEP_WEIGHTS[@]}"; do
    ((all += REDGRES_STEP_WEIGHTS[i])) || true
    ((i >= $1)) || ((before += REDGRES_STEP_WEIGHTS[i])) || true
  done
  REDGRES_PERMILLE=0
  ((all > 0)) || return 0
  REDGRES_PERMILLE=$(((before * 100000 + ($1 < 0 ? 0 : REDGRES_STEP_WEIGHTS[$1]) * ($2 * 1000 + ($3 - $2) * $4)) / (all * 100)))
}

# The lines of the screen, as REDGRES_LINES. ARGS: STATE STEP PERCENT NOTE FRAME WIDTH ROWS TIME...
# Every line is measured without its colours, and none is wider than WIDTH.
redgres_draw_lines() {
  local state="$1" at="$2" percent="$3" note="$4" frame="$5" width="$6" rows="$7" i first last pad name mark filled bar rest
  shift 7
  local -a times=("$@")
  REDGRES_LINES=()
  # Notes begin where the answers above have their values.
  local column=$((UI_LABEL_WIDTH - 2))
  first=0 last=$((${#REDGRES_STEP_NAMES[@]} - 1))
  if ((last > 0 && rows < last + 5)); then
    first=$((at < 0 ? 0 : at)) last="${first}"
  fi
  # Why it failed comes right below the step that did.
  [[ "${state}" != failed || "${at}" -lt 0 ]] || last="${at}"
  for ((i = first; i <= last; i++)); do
    name="${REDGRES_STEP_NAMES[i]}"
    if ((i < at)) || [[ "${state}" == 'done' ]]; then
      name="${REDGRES_STEP_DONE_NAMES[i]:-${name}}"
      redgres_time "${times[i]:-0}"
      ui_cut "${name}" "$((width - ${#REDGRES_TIME} - 4))"
      pad=$((width - 2 - ${#UI_CUT} - ${#REDGRES_TIME}))
      printf -v rest '%*s' "${pad}" ''
      REDGRES_LINES+=("${UI_GOOD}${UI_OK}${UI_OFF} ${UI_CUT}${rest}${UI_DIM}${REDGRES_TIME}${UI_OFF}")
    elif ((i > at)) && ((${#REDGRES_STEP_KEYS[@]} > 0)); then
      ui_cut "${name}" "$((width - 2))"
      REDGRES_LINES+=("  ${UI_DIM}${UI_CUT}${UI_OFF}")
    else
      mark="${UI_ACCENT}${UI_SPIN[frame % ${#UI_SPIN[@]}]}${UI_OFF}"
      [[ "${state}" != failed ]] || mark="${UI_BAD}${UI_NO}${UI_OFF}"
      ui_cut "${name}" "$((width - 2))"
      name="${UI_CUT}"
      pad=$((column - ${#name}))
      ((pad >= 2)) || pad=2
      rest=''
      if [[ -n "${note}" ]] && ((width - 2 - ${#name} - pad > 3)); then
        # The number counts more than the word before it.
        ((${#note} <= width - 2 - ${#name} - pad)) || note="${note#downloading }"
        ui_cut "${note}" "$((width - 2 - ${#name} - pad))"
        printf -v rest '%*s' "${pad}" ''
        rest+="${UI_DIM}${UI_CUT}${UI_OFF}"
      fi
      REDGRES_LINES+=("${mark} ${UI_BOLD}${name}${UI_OFF}${rest}")
    fi
  done
  ((${#REDGRES_STEP_KEYS[@]} > 0)) && [[ "${state}" != failed ]] || return 0
  redgres_elapsed
  local room=$((width - 16))
  filled=$((room * percent / 100))
  printf -v bar '%*s' "${filled}" ''
  printf -v rest '%*s' "$((room - filled))" ''
  printf -v bar '%s%s%s%s%s%s  %3d%%%s%*s%s' "${UI_ACCENT}" "${bar// /${UI_FULL}}" "${UI_OFF}" \
    "${UI_DIM}" "${rest// /${UI_EMPTY}}" "${UI_OFF}" "${percent}" "${UI_DIM}" 10 "${REDGRES_TIME}" "${UI_OFF}"
  REDGRES_LINES+=('' "${bar}")
}

# Draws until the installing shell says done or failed, or is gone. It writes only the
# lines from the first one that changed, all at once, so nothing flickers.
# shellcheck disable=SC2094
redgres_painter() {
  set +e
  local LC_ALL="${REDGRES_UI_LOCALE:-C}"
  trap '' INT HUP TERM QUIT TTOU
  trap 'resized=1' WINCH
  local boss=$$ nap resized=0 frame=0 most=0 line state=running at=-1 part=0 from=0 to=0 spent='' note=''
  local wpart work=0 wnote='' percent width='' full_width rows=24 wanted i text
  local -a shown=() entry=()
  exec {nap}<> <(:)
  full_width=$((UI_COLS < 62 ? UI_COLS - 4 : 58))
  printf '\033[?25l' >&"${UI_OUT}"
  while :; do
    if IFS= read -r line <"${REDGRES_PROGRESS_DIR}/now" && [[ "${line}" == *'|.' ]]; then
      IFS='|' read -r state at part from to spent note _ <<<"${line}"
    fi
    wpart='' wnote='' work=0
    if IFS= read -r line <"${REDGRES_PROGRESS_DIR}/work" && [[ "${line}" == *'|.' ]]; then
      IFS='|' read -r wpart work wnote _ <<<"${line}"
      if [[ "${wpart}" != "${part}" || ! "${work}" =~ ^[0-9]{1,4}$ ]]; then
        work=0 wnote=''
      fi
      ((work <= 1000)) || work=1000
    fi
    redgres_total "${at}" "${from}" "${to}" "${work}"
    # Never backwards, and the whole only at the end.
    ((REDGRES_PERMILLE <= most)) || most="${REDGRES_PERMILLE}"
    ((most <= 990)) || most=990
    percent=$((most / 10))
    [[ "${state}" != 'done' ]] || percent=100

    if ((resized || frame % 20 == 0)); then
      # The signal comes only to a foreground job, which this is not behind every pipe.
      resized=0 line=''
      read -r line < <(ui_stty size)
      if [[ "${line}" =~ ^([1-9][0-9]{0,3})\ ([1-9][0-9]{0,3})$ ]]; then
        rows="${BASH_REMATCH[1]}" UI_COLS="${BASH_REMATCH[2]}"
        ((UI_COLS >= 40)) || UI_COLS=40
      fi
      wanted=$((UI_COLS - 4 < full_width ? UI_COLS - 4 : full_width))
      if [[ -n "${width}" && "${wanted}" -ne "${width}" ]]; then
        # What was drawn is broken into other lines now, so everything goes, and the
        # title comes again.
        printf '\033[H\033[2J' >&"${UI_OUT}"
        shown=()
        [[ -z "${REDGRES_TITLE:-}" ]] || ui_title "${REDGRES_TITLE}" "${REDGRES_TITLE_NOTE:-}"
      fi
      width="${wanted}"
    fi

    # shellcheck disable=SC2086
    redgres_draw_lines "${state}" "${at}" "${percent}" "${wnote:-${note}}" "${frame}" "${width}" "${rows}" ${spent}
    entry=("${REDGRES_LINES[@]}")
    if ((${#entry[@]} != ${#shown[@]} && ${#shown[@]} > 0)); then
      printf '\033[%dA\033[J' "${#shown[@]}" >&"${UI_OUT}"
      shown=()
    fi
    for ((i = 0; i < ${#shown[@]}; i++)); do
      [[ "${shown[i]}" == "${entry[i]}" ]] || break
    done
    if ((i < ${#entry[@]})); then
      text=''
      ((${#shown[@]} == 0)) || printf -v text '\033[%dA' "$((${#shown[@]} - i))"
      for (( ; i < ${#entry[@]}; i++)); do
        text+=$'\r'
        [[ -z "${entry[i]}" ]] || text+="  ${entry[i]}"
        text+=$'\033[K\n'
      done
      printf '%s' "${text}" >&"${UI_OUT}"
      shown=("${entry[@]}")
    fi

    case "${state}" in
      failed) break ;;
      done)
        if ((${#REDGRES_STEP_KEYS[@]} > 0)); then
          read -rt 0.5 -u "${nap}"
        fi
        printf '\033[%dA\033[J' "${#shown[@]}" >&"${UI_OUT}"
        break
        ;;
    esac
    if [[ ! -d "/proc/${boss}" ]]; then
      # Killed without a chance to say so.
      ui_close
      break
    fi
    read -rt 0.1 -u "${nap}"
    frame=$((frame + 1))
  done
  printf '\033[?25h' >&"${UI_OUT}"
}

# --- how far a command is ---

# apt-get writes these lines to the descriptor of APT::Status-Fd:
#   dlstatus:2:16.6:Retrieving file 2 of 12 (3s remaining)
#   pmstatus:docker.io:41.6:Unpacking docker.io (amd64)
# ARGS: SHARE of the download in thousandths of the part. Reads until apt-get ends.
redgres_apt_progress() {
  local load="${1:-400}" kind item percent text permille last=''
  while IFS=: read -r kind item percent text; do
    [[ "${percent}" =~ ^([0-9]{1,3})(\.([0-9]))? ]] || continue
    permille=$((10#${BASH_REMATCH[1]} * 10 + 10#${BASH_REMATCH[3]:-0}))
    case "${kind}" in
      dlstatus)
        permille=$((permille * load / 1000))
        [[ "${text}" =~ ([0-9]+)\ of\ ([0-9]+) ]] || continue
        text="downloading ${BASH_REMATCH[1]} of ${BASH_REMATCH[2]}"
        ;;
      pmstatus)
        permille=$((load + permille * (1000 - load) / 1000))
        item="${item%%:*}"
        [[ "${item}" =~ ^[a-z0-9][a-z0-9+.-]*$ && "${item}" != dpkg-exec ]] || continue
        text="installing ${item}"
        ;;
      *) continue ;;
    esac
    [[ "${permille} ${text}" != "${last}" ]] || continue
    last="${permille} ${text}"
    redgres_work "${permille}" "${text}"
  done
}

# The bytes that dnf has loaded, with those of packages that are not complete.
redgres_dnf_loaded() {
  local sum
  sum="$(/usr/bin/du -cb -- "${REDGRES_DNF_CACHE:-/var/cache/dnf}"/*/packages 2>/dev/null | /usr/bin/tail -n1 || true)"
  sum="${sum%%[!0-9]*}"
  printf '%s' "${sum:-0}"
}

# dnf 4 names the size of a download, "Total download size: 71 M", and counts its packages
# when they are complete, "(3/57): name.rpm", and its steps while it installs,
# "  Upgrading  : name   3/114". It also checks each one at the end.
# ARGS: SHARE of the download. Passes every line on.
redgres_dnf_progress() {
  local load="${1:-400}" line permille last='' text held='' rc total=0 before=0 loaded most=0
  while :; do
    rc=0
    if ((total > 0)); then
      IFS= read -r -t 1 line || rc=$?
    else
      IFS= read -r line || rc=$?
    fi
    line="${held}${line}" held=''
    if ((rc > 128)); then
      held="${line}" line='(waiting)'
    elif ((rc > 0)) && [[ -z "${line}" ]]; then
      break
    else
      printf '%s\n' "${line}"
    fi
    if [[ "${line}" =~ ^Total\ download\ size:\ ([0-9]+)(\.[0-9])?\ ([kMG])$ ]]; then
      # dnf counts only the packages that are complete. So a big one is measured on the disk.
      before="$(redgres_dnf_loaded)"
      case "${BASH_REMATCH[3]}" in
        M) total=$((10#${BASH_REMATCH[1]})) ;;
        G) total=$((10#${BASH_REMATCH[1]} * 1024 + 10#0${BASH_REMATCH[2]#.} * 102)) ;;
        *) total=0 ;;
      esac
      ((total >= 3)) && [[ -d "${REDGRES_DNF_CACHE:-/var/cache/dnf}" ]] || total=0
      continue
    elif ((total > 0)) && [[ "${line}" == '(waiting)' || "${line}" == '('*'): '* ]]; then
      loaded=$((($(redgres_dnf_loaded) - before) / 1048576))
      # A package that is started again does not take the bar back.
      ((loaded >= most)) || loaded="${most}"
      ((loaded <= total)) || loaded="${total}"
      most="${loaded}"
      permille=$((loaded * load / total))
      text="downloading ${loaded} of ${total} MB"
    elif [[ "${line}" == 'Total  '* ]]; then
      total=0
      continue
    elif [[ "${line}" =~ ^\(\ *([0-9]{1,5})/([0-9]{1,5})\):\  ]] && ((10#${BASH_REMATCH[2]} > 0)); then
      permille=$((10#${BASH_REMATCH[1]} * load / 10#${BASH_REMATCH[2]}))
      text="downloading $((10#${BASH_REMATCH[1]})) of $((10#${BASH_REMATCH[2]}))"
    elif [[ "${line}" =~ ^\ +(Installing|Upgrading|Downgrading|Reinstalling|Cleanup|Erasing|Obsoleting|Verifying)\ *:\ ([^\ ]+)\ +([0-9]{1,5})/([0-9]{1,5}) ]] &&
      ((10#${BASH_REMATCH[4]} > 0)); then
      permille=$((10#${BASH_REMATCH[3]} * 1000 / 10#${BASH_REMATCH[4]}))
      case "${BASH_REMATCH[1]}" in
        Verifying)
          permille=$((950 + permille * 50 / 1000))
          text='checking the packages'
          ;;
        Cleanup | Erasing | Obsoleting)
          permille=$((load + permille * (950 - load) / 1000))
          text='removing the versions before'
          ;;
        *)
          permille=$((load + permille * (950 - load) / 1000))
          # The version of a package says little here: name-1.2-3.el9.x86_64
          text="${BASH_REMATCH[2]%-*}"
          text="installing ${text%-*}"
          ;;
      esac
    elif [[ "${line}" == 'Waiting for process with pid '* ]]; then
      redgres_work 0 "${REDGRES_LOCK_NOTE}" keep
      continue
    else
      continue
    fi
    [[ "${permille} ${text}" != "${last}" ]] || continue
    last="${permille} ${text}"
    redgres_work "${permille}" "${text}"
  done
}

# ARGS: PROCESS FILE HEADERS. While curl loads FILE, its size against the one that the
# headers name. For the background; PROCESS ends it, and it ends when that is gone.
redgres_file_progress() {
  local boss="$1" file="$2" headers="$3" total='' size line mb=1000000
  while [[ -d "/proc/${boss}" ]]; do
    # The last one counts: there is a set of headers for every redirection.
    if [[ -f "${headers}" ]]; then
      while IFS= read -r line; do
        [[ "${line,,}" =~ ^content-length:\ *([0-9]{1,12}) ]] && total="${BASH_REMATCH[1]}"
      done <"${headers}"
    fi
    size="$(/usr/bin/stat -c %s -- "${file}" 2>/dev/null || printf 0)"
    if [[ -n "${total}" ]] && ((total >= mb && size <= total)); then
      redgres_work "$((size * 1000 / total))" "downloading $((size / mb)) of $((total / mb)) MB"
    fi
    /usr/bin/sleep 0.2
  done
}

# ARGS: IMAGE, as NAME:TAG@DIGEST. Asks the engine itself, which names the bytes of every
# layer; `docker pull` and Docker Compose only say so to a terminal.
redgres_pull_image() {
  local name="${1%%@*}" digest="${1#*@}"
  [[ "${digest}" =~ ^sha256:[0-9a-f]{64}$ && -x /usr/bin/python3 ]] || return 1
  redgres_log "loading the image $1"
  /usr/bin/python3 -I - "${name%:*}" "${digest}" "$(redgres_image_bytes "$1")" "${REDGRES_PROGRESS_DIR}/work" "${REDGRES_PART}" \
    "${REDGRES_DOCKER_SOCKET:-/var/run/docker.sock}" <<'PY'
import http.client
import json
import signal
import socket
import sys
import time
import urllib.parse

signal.signal(signal.SIGINT, signal.SIG_DFL)
name, digest, known, work, part, path = sys.argv[1:]
known, said, came, came_at, unpacking = int(known), None, 0, time.monotonic(), False


class Layer:
    size = loaded = unpacked = 0
    there = False


class Engine(http.client.HTTPConnection):
    def connect(self):
        self.sock = socket.socket(socket.AF_UNIX)
        self.sock.settimeout(300)
        self.sock.connect(path)


def tell(layers, total):
    """Loading and unpacking take about as long as each other."""
    global said, came, came_at, unpacking
    loaded = min(sum(layer.loaded for layer in layers), total)
    unpacked = min(sum(layer.size * layer.unpacked for layer in layers), total)
    mb = 1000000
    # Not every engine says for every image how much has come.
    note = f"downloading {loaded // mb} of" if loaded >= mb else "downloading"
    # A small part that turns up late changes nothing any more.
    unpacking = loaded >= total * (0.9 if unpacking else 0.995)
    note = "unpacking" if unpacking else f"{note} {max(1, total // mb)} MB"
    if loaded > came or unpacking:
        came, came_at = loaded, time.monotonic()
    # The engine counts in whole MiB, and waits for hours when a connection is dead.
    elif loaded and time.monotonic() - came_at > 600:
        sys.exit("the image was not loaded: no data came for 10 minutes")
    elif loaded and time.monotonic() - came_at > 60:
        note = f"waiting for data, {loaded // mb} of {max(1, total // mb)} MB"
    now = f"{part}|{int(500 * loaded / total + 500 * unpacked / total)}|{note}|."
    if now != said:
        said = now
        with open(work, "w") as file:
            file.write(now + "\n")


try:
    # The engine says nothing until the registry has answered, which can take a minute.
    with open(work, "w") as file:
        file.write(f"{part}|0|connecting|.\n")
    engine = Engine("localhost")
    engine.request("POST", "/images/create?" + urllib.parse.urlencode({"fromImage": name, "tag": digest}))
    answer = engine.getresponse()
    if answer.status != 200:
        sys.exit(f"the engine answered {answer.status}: {answer.read(2000).decode(errors='replace').strip()}")
    layers = {}
    for line in answer:
        event = json.loads(line)
        if "error" in event:
            sys.exit(f"the image was not loaded: {event['error']}")
        status, detail = event.get("status", ""), event.get("progressDetail") or {}
        if "id" not in event or status.startswith("Pulling from"):
            print(status)
            continue
        layer = layers.setdefault(event["id"], Layer())
        if status == "Downloading":
            layer.size = max(layer.size, detail.get("total", 0))
            layer.loaded = max(layer.loaded, min(detail.get("current", 0), layer.size))
        elif status in ("Verifying Checksum", "Download complete"):
            layer.loaded = layer.size
        elif status == "Extracting" and detail.get("total"):
            layer.unpacked = min(1, detail.get("current", 0) / detail["total"])
        elif status == "Pull complete":
            layer.loaded, layer.unpacked = layer.size, 1
        elif status == "Already exists":
            layer.there = True
        # A part that is there already does not come again. How much that leaves is clear
        # once each of the others has said its size.
        total = sum(layer.size for layer in layers.values())
        if not any(layer.there for layer in layers.values()) or not all(layer.there or layer.size for layer in layers.values()):
            total = max(known, total)
        if total:
            tell(layers.values(), total)
except (OSError, http.client.HTTPException, ValueError) as error:
    sys.exit(f"the image was not loaded: {error}")
PY
}
