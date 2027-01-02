#!/usr/bin/env bash
# Questions in the terminal: a list to choose from, a line to type (ADR-022).
# install.sh at the root of the repository carries a copy, because it runs alone:
# after a change run ./scripts/sync-install-summary-embed.sh
#
#   ui_open                              finds the terminal; fails when there is none
#   ui_banner NOTE                       the name in large letters, where an installation begins
#   ui_title TEXT NOTE                   the first line of a screen
#   ui_box_edge top|bottom               a box of ui_box_row between two of these
#   ui_box_row TEXT COLOUR NOTE [MARK COLOUR]
#   ui_headline TEXT NOTE [MARK COLOUR]  a box of one row; fails when it does not fit
#   ui_select VAR LABEL DEFAULT ROW...   ROW is VALUE|TEXT|NOTE; arrows or a number, and Enter.
#                                        UI_HINT is a line below the rows. With UI_BACK=1, Escape and
#                                        the left arrow leave it: nothing stays, and it returns 2
#   ui_ask VAR LABEL DEFAULT [CHECK]     a line to type; CHECK VALUE says whether it will do. With
#                                        UI_BACK=1, Escape takes away what was typed, then leaves it
#   ui_answer LABEL TEXT                 the line that stays when a question is answered
#   ui_line TEXT                         a line of plain text
#   ui_forget                            before the first question after some work
#   ui_close                             gives the terminal back; safe to call at any time.
#                                        Whoever calls ui_open calls it in a trap, too
#
# Between the two, what is typed does not show and disturbs nothing.
#
# Everything goes to the terminal itself, so it also works in `curl … | sudo bash`,
# where standard input is the script.
# shellcheck disable=SC2034 # the marks and colours are for whoever loads this
set -euo pipefail

UI_OPEN=0
UI_COLS=80
UI_ROWS=24
UI_LABEL_WIDTH=18
# How wide a screen is where there is room for it, and how wide it is here.
UI_WIDE=65
UI_WIDTH=65
UI_SETTINGS=''
UI_HINT=''
UI_BACK=0

# The size comes from bash itself, which asks again after each program that ran.
ui_size() {
  local cols=''
  shopt -s checkwinsize
  (:)
  cols="${COLUMNS:-}"
  [[ "${cols}" =~ ^[1-9][0-9]{0,3}$ ]] || cols="$(tput cols 2>/dev/null </dev/tty || true)"
  [[ "${cols}" =~ ^[1-9][0-9]{0,3}$ ]] || cols=80
  ((cols >= 40)) || cols=40
  UI_COLS="${cols}"
  UI_ROWS="${LINES:-}"
  [[ "${UI_ROWS}" =~ ^[1-9][0-9]{0,3}$ ]] || UI_ROWS=24
}

ui_width() {
  UI_WIDTH=$((UI_COLS < UI_WIDE + 4 ? UI_COLS - 4 : UI_WIDE))
}

ui_open() {
  [[ "${UI_OPEN}" -eq 0 ]] || return 0
  [[ "${TERM:-dumb}" != dumb ]] || return 1
  { exec {UI_IN}</dev/tty; } 2>/dev/null || return 1
  { exec {UI_OUT}>/dev/tty; } 2>/dev/null || return 1
  UI_OPEN=1
  UI_BOLD=$'\033[1m' UI_DIM=$'\033[2m' UI_OFF=$'\033[0m'
  UI_ACCENT=$'\033[36m' UI_GOOD=$'\033[32m' UI_BAD=$'\033[31m' UI_WARN=$'\033[33m'
  UI_LINK=$'\033[1;4;36m'
  if [[ -n "${NO_COLOR:-}" ]]; then
    UI_ACCENT='' UI_GOOD='' UI_BAD='' UI_WARN='' UI_LINK=$'\033[1;4m'
  fi
  # A letter of several bytes counts as one only where bash knows the encoding.
  # The console of a server itself has few signs.
  local probe='›'
  if [[ "${#probe}" -eq 1 && "${TERM}" != linux ]]; then
    UI_BOX=(╭ ╮ ╰ ╯ ─ │) UI_RULE='━'
    UI_POINT='›' UI_OK='✓' UI_NO='✗' UI_FULL='█' UI_EMPTY='░' UI_DOTS='…'
    UI_SPIN=(⠋ ⠙ ⠹ ⠸ ⠼ ⠴ ⠦ ⠧ ⠇ ⠏)
  else
    UI_BOX=(+ + + + - '|') UI_RULE='='
    UI_POINT='>' UI_OK='+' UI_NO='x' UI_FULL='#' UI_EMPTY='-' UI_DOTS='...'
    UI_SPIN=('-' "\\" '|' '/')
  fi
  UI_SETTINGS="$(ui_stty -g || true)"
  # Without the lines of the terminal itself: it would take a backspace that comes while no
  # read is waiting.
  ui_stty -echo -icanon || true
  ui_forget
  ui_size
}

# What was typed while nothing was asked is no answer to the next question.
# ARGS: [DESCRIPTOR], for a question without ui_open. That one fails when the input has ended,
# which shows as an empty byte, once: who takes it and reads on waits for ever.
ui_forget() {
  local from="${1:-${UI_IN:-}}" key
  [[ -n "${from}" && -t "${from}" ]] || return 0
  while IFS= read -rsn1 -d '' -t 0.01 key <&"${from}"; do
    [[ -n "${key}" || $# -eq 0 ]] || return 1
  done
}

# Behind `curl … | sudo` this script is a background job of its terminal, and a job
# that changes the settings is stopped, unless it ignores the signal for that.
ui_stty() {
  (trap '' TTOU && exec stty "$@" <&"${UI_IN}" 2>/dev/null)
}

ui_close() {
  [[ "${UI_OPEN}" -eq 1 ]] || return 0
  [[ -z "${UI_SETTINGS}" ]] || ui_stty "${UI_SETTINGS}" || true
  { printf '\033[?25h%s' "${UI_OFF}" >&"${UI_OUT}"; } 2>/dev/null || true
}

ui_put() {
  printf '%b' "$*" >&"${UI_OUT}"
}

# ARGS: TEXT WIDTH. Sets UI_CUT, so that no line ever wraps: a wrapped line would
# make the next redraw start one line too low.
ui_cut() {
  UI_CUT="$1"
  (($2 > 0)) || { UI_CUT='' && return 0; }
  if ((${#UI_CUT} > $2)); then
    UI_CUT="${UI_CUT:0:$(($2 > ${#UI_DOTS} ? $2 - ${#UI_DOTS} : $2))}"
    (($2 <= ${#UI_DOTS})) || UI_CUT+="${UI_DOTS}"
  fi
}

ui_line() {
  ui_cut "$1" "$((UI_COLS - 3))"
  printf '  %s\033[K\n' "${UI_CUT}" >&"${UI_OUT}"
}

ui_title() {
  local gap
  ui_width
  ui_cut "$2" "$((UI_WIDTH - ${#1} - 2))"
  gap=$((UI_WIDTH - ${#1} - ${#UI_CUT}))
  printf '\n  %s%s%s%*s%s%s%s\033[K\n\n' "${UI_BOLD}" "$1" "${UI_OFF}" "${gap}" '' "${UI_DIM}" "${UI_CUT}" "${UI_OFF}" >&"${UI_OUT}"
}

# As wide as ui_width says. ARGS: top|bottom
ui_box_edge() {
  local line left="${UI_BOX[0]}" right="${UI_BOX[1]}"
  [[ "$1" == top ]] || left="${UI_BOX[2]}" right="${UI_BOX[3]}"
  printf -v line '%*s' "$((UI_WIDTH - 2))" ''
  printf '  %s%s%s%s%s\033[K\n' "${UI_DIM}" "${left}" "${line// /${UI_BOX[4]}}" "${right}" "${UI_OFF}" >&"${UI_OUT}"
}

# The text and the note have to fit into the width without 8. ARGS: TEXT COLOUR NOTE [MARK COLOUR]
ui_box_row() {
  local side="${UI_DIM}${UI_BOX[5]}${UI_OFF}" mark="${4:-}"
  local gap=$((UI_WIDTH - 8 - ${#1} - ${#3} - (${#mark} > 0 ? ${#mark} + 1 : 0)))
  printf '  %s   %s%s%s%s%*s%s%s%s   %s\033[K\n' "${side}" "${mark:+${5:-}${mark}${UI_OFF} }" "$2" "$1" "${UI_OFF}" \
    "${gap}" '' "${UI_DIM}" "$3" "${UI_OFF}" "${side}" >&"${UI_OUT}"
}

# ARGS: TEXT NOTE [MARK COLOUR]
ui_headline() {
  ui_width
  ((${#1} + ${#2} + 12 <= UI_WIDTH)) || return 1
  ui_box_edge top
  ui_box_row "$1" "${UI_BOLD}" "$2" "${3:-}" "${4:-}"
  ui_box_edge bottom
}

# Where it does not fit, the title stands alone. ARGS: NOTE
ui_banner() {
  local text='PostgreSQL and Redis on your own server' row
  local -a rows=()
  ui_width
  if ((UI_WIDTH < UI_WIDE)); then
    ui_title Redgres "$1"
    return 0
  fi
  if [[ "${UI_FULL}" == '#' ]]; then
    rows=('     ####   #####  ####    ####  ####   #####   ####'
      '     #   #  #      #   #  #      #   #  #      #'
      '     ####   ###    #   #  #  ##  ####   ###     ###'
      '     #  #   #      #   #  #   #  #  #   #          #'
      '     #   #  #####  ####    ####  #   #  #####  ####')
  else
    rows=('██████╗ ███████╗██████╗  ██████╗ ██████╗ ███████╗███████╗'
      '██╔══██╗██╔════╝██╔══██╗██╔════╝ ██╔══██╗██╔════╝██╔════╝'
      '██████╔╝█████╗  ██║  ██║██║  ███╗██████╔╝█████╗  ███████╗'
      '██╔══██╗██╔══╝  ██║  ██║██║   ██║██╔══██╗██╔══╝  ╚════██║'
      '██║  ██║███████╗██████╔╝╚██████╔╝██║  ██║███████╗███████║'
      '╚═╝  ╚═╝╚══════╝╚═════╝  ╚═════╝ ╚═╝  ╚═╝╚══════╝╚══════╝')
  fi
  printf '\n' >&"${UI_OUT}"
  ui_box_edge top
  for row in '' "${rows[@]}" ''; do
    ui_box_row "${row}" "${UI_ACCENT}" ''
  done
  ui_cut "$1" "$((UI_WIDTH - 10 - ${#text}))"
  ui_box_row "${text}" '' "${UI_CUT}"
  ui_box_row '' '' ''
  ui_box_edge bottom
  printf '\n' >&"${UI_OUT}"
}

ui_answer() {
  ui_cut "$2" "$((UI_COLS - UI_LABEL_WIDTH - 3))"
  printf '  %s%-*s%s%s\033[K\n' "${UI_DIM}" "${UI_LABEL_WIDTH}" "$1" "${UI_OFF}" "${UI_CUT}" >&"${UI_OUT}"
}

# ARGS: VARIABLE. One key, however long it takes. A signal that arrives just before a read
# begins only counts when that read ends, so none of them lasts longer than a second.
ui_read() {
  local ui_rc
  while :; do
    ui_rc=0
    IFS= read -rsn1 -t 1 "$1" <&"${UI_IN}" || ui_rc=$?
    ((ui_rc > 128)) || return "${ui_rc}"
  done
}

# After an Escape: reads the rest of its key into UI_REST, however long it is. It follows at
# once, and a lone Escape has none.
ui_escape() {
  local key=''
  UI_REST=''
  IFS= read -rsn1 -t 0.05 UI_REST <&"${UI_IN}" || return 0
  [[ "${UI_REST}" == '[' || "${UI_REST}" == O ]] || return 0
  while IFS= read -rsn1 -t 0.05 key <&"${UI_IN}"; do
    UI_REST+="${key}"
    [[ "${key}" != [@-~] ]] || return 0
  done
}

# Sets UI_KEY to up, down, left, enter, back, escape, a digit, a point or a small letter, or nothing
# for every other key.
ui_key() {
  local key=''
  UI_KEY=''
  ui_read key || return 1
  case "${key}" in
    '') UI_KEY=enter ;;
    $'\033')
      ui_escape
      case "${UI_REST}" in
        '[A' | 'OA') UI_KEY=up ;;
        '[B' | 'OB') UI_KEY=down ;;
        '[D' | 'OD') UI_KEY=left ;;
        '') UI_KEY=escape ;;
      esac
      ;;
    k) UI_KEY=up ;;
    j) UI_KEY=down ;;
    $'\177' | $'\b') UI_KEY=back ;;
    [0-9.a-zA-Z]) UI_KEY="${key,,}" ;;
  esac
}

ui_select_rows() {
  local -n ui_rows="$1"
  local at="$2" i text note width=0 mark
  for i in "${!ui_rows[@]}"; do
    text="${ui_rows[i]#*|}"
    text="${text%%|*}"
    ((${#text} <= width)) || width="${#text}"
  done
  ((width <= UI_COLS - 8)) || width=$((UI_COLS - 8))
  for i in "${!ui_rows[@]}"; do
    text="${ui_rows[i]#*|}"
    note="${text#*|}"
    text="${text%%|*}"
    ui_cut "${text}" "${width}"
    text="${UI_CUT}"
    ui_cut "${note}" "$((UI_COLS - 9 - width))"
    if [[ "${i}" -eq "${at}" ]]; then
      mark="${UI_ACCENT}${UI_POINT} ${UI_BOLD}"
    else
      mark='  '
    fi
    printf '  %s%-*s%s   %s%s%s\033[K\n' "${mark}" "${width}" "${text}" "${UI_OFF}" "${UI_DIM}" "${UI_CUT}" "${UI_OFF}" >&"${UI_OUT}"
  done
}

# ARGS: LABEL NOTE
ui_select_label() {
  ui_cut "$2" "$((UI_COLS - ${#1} - 6))"
  printf '  %s%s%s   %s%s%s\033[K\n' "${UI_BOLD}" "$1" "${UI_OFF}" "${UI_DIM}" "${UI_CUT}" "${UI_OFF}" >&"${UI_OUT}"
}

ui_select_hint() {
  [[ -n "${UI_HINT}" ]] || return 0
  ui_cut "${UI_HINT}" "$((UI_COLS - 3))"
  printf '  %s%s%s\033[K\n' "${UI_DIM}" "${UI_CUT}" "${UI_OFF}" >&"${UI_OUT}"
}

# Only Enter answers. Where the rows are numbers themselves, which the first one shows, such as versions, the mark goes
# to the one that is typed; elsewhere a digit counts the rows, and a letter is the first one of
# a row, such as n of No.
ui_select() {
  local ui_name="$1" label="$2" default="$3" at=0 i count text note typed='' found numbers=0 height
  shift 3
  # shellcheck disable=SC2034
  local -a ui_choices=("$@")
  count="$#"
  height=$((count + 1 + (${#UI_HINT} > 0)))
  for i in "${!ui_choices[@]}"; do
    [[ "${ui_choices[i]%%|*}" != "${default}" ]] || at="${i}"
  done
  [[ "${ui_choices[0]#*|}" != [0-9]* ]] || numbers=1
  ui_size
  printf '\033[?25l' >&"${UI_OUT}"
  ui_select_label "${label}" ''
  ui_select_rows ui_choices "${at}"
  ui_select_hint
  while :; do
    ui_key || { ui_close && return 1; }
    case "${UI_KEY}" in
      up) typed='' at=$(((at + count - 1) % count)) ;;
      down) typed='' at=$(((at + 1) % count)) ;;
      enter)
        [[ -n "${typed}" && "${found}" -lt 0 ]] || break
        continue
        ;;
      escape | left)
        if [[ "${UI_BACK}" -eq 1 && -z "${typed}" ]]; then
          printf '\033[%dA\033[J\033[?25h' "${height}" >&"${UI_OUT}"
          return 2
        fi
        [[ "${UI_KEY}" == left ]] || typed=''
        ;;
      back) typed="${typed%?}" ;;
      [0-9.])
        if [[ "${numbers}" -eq 1 ]]; then
          ((${#typed} == 12)) || typed+="${UI_KEY}"
        elif [[ "${UI_KEY}" == [1-9] ]] && ((UI_KEY <= count)); then
          at=$((UI_KEY - 1))
        fi
        ;;
      [a-z])
        [[ "${numbers}" -eq 0 ]] || continue
        found=-1
        for i in "${!ui_choices[@]}"; do
          text="${ui_choices[i]#*|}"
          [[ "${text,,}" == "${UI_KEY}"* ]] || continue
          if ((found == -1)); then found="${i}"; else found=-2; fi
        done
        ((found < 0)) || at="${found}"
        ;;
      *) continue ;;
    esac
    found=-1 note="${typed}"
    if [[ -n "${typed}" ]]; then
      for i in "${!ui_choices[@]}"; do
        text="${ui_choices[i]#*|}"
        text="${text%%|*}"
        [[ "${text}" != "${typed}" ]] || { found="${i}" && break; }
        [[ "${found}" -ge 0 || "${text}" != "${typed}"* ]] || found="${i}"
      done
      if ((found >= 0)); then at="${found}"; else note="${typed} is not one of these"; fi
    fi
    printf '\033[%dA' "${height}" >&"${UI_OUT}"
    ui_select_label "${label}" "${note}"
    ui_select_rows ui_choices "${at}"
    ui_select_hint
  done
  printf '\033[%dA\033[J\033[?25h' "${height}" >&"${UI_OUT}"
  text="${ui_choices[at]#*|}"
  ui_answer "${label}" "${text%%|*}"
  printf -v "${ui_name}" '%s' "${ui_choices[at]%%|*}"
}

ui_ask() {
  local ui_name="$1" label="$2" default="$3" check="${4:-}" typed key room
  ui_size
  room=$((UI_COLS - ${#label} - ${#default} - 10))
  while :; do
    typed=''
    printf '\033[?25h' >&"${UI_OUT}"
    while :; do
      # The end of a long line is what somebody who types wants to see.
      printf '\r  %s%s%s%s  %s\033[K' "${UI_BOLD}" "${label}" "${UI_OFF}" "${default:+ ${UI_DIM}[${default}]${UI_OFF}}" \
        "${typed:$((${#typed} > room ? ${#typed} - room : 0))}" >&"${UI_OUT}"
      ui_read key || return 1
      case "${key}" in
        '') break ;;
        $'\177' | $'\b') typed="${typed%?}" ;;
        $'\033')
          ui_escape
          [[ -z "${UI_REST}" && "${UI_BACK}" -eq 1 ]] || continue
          [[ -z "${typed}" ]] || { typed='' && continue; }
          printf '\r\033[J' >&"${UI_OUT}"
          return 2
          ;;
        [[:graph:]]) typed+="${key}" ;;
      esac
    done
    printf '\r\033[J' >&"${UI_OUT}"
    typed="${typed:-${default}}"
    if [[ -z "${check}" ]] || "${check}" "${typed}"; then
      break
    fi
    ui_line "${UI_CHECK_SAYS:-That will not do.}"
  done
  ui_answer "${label}" "${typed:-none}"
  printf -v "${ui_name}" '%s' "${typed}"
}
