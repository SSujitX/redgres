#!/usr/bin/env bash
# Redgres uninstaller. Shows what is on this server, asks, and removes what Redgres created
# and brought, and nothing else (docs/INSTALLER_SPEC.md, "Uninstall").
#
#   curl -fsSL https://raw.githubusercontent.com/SSujitX/redgres/master/uninstall.sh | sudo bash
#
# Without a question, for scripts:           ... | sudo bash -s -- -y
# Only the console, the databases stay:      ... | sudo bash -s -- -y --app-only
# Only show what would go:                   ... | sudo bash -s -- --list
#
# PostgreSQL clusters, Redis, and PgBouncer that Redgres did not create are always
# left alone unless --purge-all-databases is given.
# shellcheck disable=SC2034 # the copy of ui.sh has more marks than this script shows
set -uo pipefail
PATH=/usr/sbin:/usr/bin:/sbin:/bin

# The questions in the terminal, a copy of deploy/lib/ui.sh. After a change there run
# ./scripts/sync-install-summary-embed.sh. It ends a script at the first failure, and this one
# has to go on.
_uninstall_flags="$-"
# REDGRES_UI_BEGIN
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
# REDGRES_UI_END
[[ "${_uninstall_flags}" == *e* ]] || set +e
UNINSTALL_OUT=1
UNINSTALL_NOTES=()

# Docker resources Redgres creates (never touch unrelated workloads, such as an
# operator's own container named redisinsight).
DOCKER_NAME_RE='^(redgres-(redis|pgadmin|redisinsight|redis-aclcheck|restore-test)|pgadmin-redgres)$'
DOCKER_VOLUME_RE='^redgres[_-]'
DOCKER_PROJECT_RE='^redgres$'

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
    if grep -Fvq 'redgres-bootstrap' < <(grep -E '(^|[[:space:]])8989(/tcp)?([[:space:]]|$)' <<<"${ufw_rows}"); then
      return 0
    fi
  fi
  return 1
}

# 10 when nothing of Redgres is here, so that packages, services and Cloudflare are left alone.
redgres_uninstall_exit_if_already_removed() {
  local app_only="$1"
  shift
  [[ "${app_only}" == "0" ]] || return 0
  redgres_uninstall_local_footprint_present "$@" && return 0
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

# Asks dnf about the installed packages. Without the repositories and with a cache of its own
# it does not wait for another dnf, which can hold the common one for minutes. ARGS: FORMAT OPTION...
redgres_uninstall_ask_dnf() {
  local format="$1"
  shift
  timeout 60 "${REDGRES_UNINSTALL_DNF:-dnf}" -C -q --disablerepo='*' --setopt=cachedir="${UNINSTALL_TMP:-/tmp}/dnf" \
    repoquery "$@" --qf "${format}" 2>/dev/null </dev/null
}

# The packages that somebody chose by hand. dnf counts what a killed run of ours brought among
# them, although it knows no reason for those. It knows none for a package that came with rpm
# alone either, so the record decides. ARGS: [ROOT]
redgres_uninstall_dnf_chosen() {
  local rows
  rows="$(redgres_uninstall_ask_dnf '%{reason} %{name}' --userinstalled)" || return 1
  { grep -Fxv -f <(redgres_uninstall_brought "${1:-}" | sed 's/^/unknown /') <<<"${rows}" || true; } | sed 's/^[^ ]* //'
}

# AlmaLinux: true when something the owner installed needs the client library that came with
# PostgreSQL. dnf would remove it too. Debian has that library in a package of its own. An
# extension that the console installed needs it as well, and is in the record. ARGS: [ROOT]
redgres_uninstall_libpq_needed() {
  local needs user asked='' ours='postgresql'
  ! redgres_uninstall_file_is_root_only "${1:-}/var/lib/redgres-install/brought" ||
    asked="$(sed -n 's/^asked //p' "${1:-}/var/lib/redgres-install/brought")"
  [[ -z "${UNINSTALL_POSTGRES_MAJOR}" ]] || ours="postgresql${UNINSTALL_POSTGRES_MAJOR}(-|\$)"
  [[ "${UNINSTALL_PURGE_PGBOUNCER}" -eq 0 ]] || ours+='|pgbouncer$'
  needs="$(redgres_uninstall_ask_dnf '%{name}' --installed --recursive --whatrequires "postgresql${UNINSTALL_POSTGRES_MAJOR}*-libs")" || return 0
  user="$(redgres_uninstall_dnf_chosen "${1:-}")" || return 0
  [[ -n "$(grep -Fx -f <(printf '%s\n' "${needs}") <<<"${user}" | grep -Ev "^(${ours}|\$)" | grep -Fxv -f <(printf '%s\n' "${asked}"))" ]]
}

redgres_uninstall_remove_postgres_leftovers() {
  local root="${1:-}" dir
  while IFS= read -r dir || [[ -n "${dir}" ]]; do
    [[ -n "${dir}" ]] || continue
    if [[ "${dir}" == */var/lib/@(postgresql|pgsql)?(/*) && -n "$(find "${dir}" -type f ! -path '*/.*' -print -quit 2>/dev/null)" ]]; then
      redgres_uninstall_note "${dir} stays: it holds files that Redgres did not create."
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

# A session of its own, as in deploy/lib/common.sh: the account must not be able to type
# into the terminal of root. ARGS: ACCOUNT COMMAND...
redgres_uninstall_as() {
  (cd / && exec setsid -w setpriv --reuid="$1" --regid="$1" --clear-groups env -i PATH=/usr/bin:/bin "${@:2}")
}

redgres_uninstall_as_postgres() {
  redgres_uninstall_as postgres "$@"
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
  local all="$1" root="${2:-}" owned cluster manifest journal
  manifest="${root}/var/lib/redgres-install/manifest"
  journal="${root}/var/lib/redgres-install/journal"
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
      # An installation that was cut off before it made its cluster.
      [[ -n "${owned}" || "$(redgres_uninstall_record_value "${journal}" state)" != incomplete ]] || ! redgres_uninstall_file_is_root_only "${journal}" ||
        UNINSTALL_POSTGRES_MAJOR="$(redgres_uninstall_record_value "${journal}" postgres_version)"
      [[ "${UNINSTALL_POSTGRES_MAJOR}" =~ ^[0-9]+$ ]] || UNINSTALL_PURGE_POSTGRES=0
    fi
    redgres_uninstall_pgbouncer_is_ours "${root}" && UNINSTALL_PURGE_PGBOUNCER=1
  fi
  if [[ "${UNINSTALL_PURGE_POSTGRES}" -eq 1 ]] && redgres_uninstall_is_rhel && redgres_uninstall_libpq_needed "${root}"; then
    UNINSTALL_KEEP_LIBPQ=1
  fi
  # The unit is gone when an earlier run was cut short after it.
  if { [[ -f "${root}/etc/systemd/system/cloudflared-redgres.service" ]] || grep -qx cloudflared < <(redgres_uninstall_brought "${root}"); } &&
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

# The data only when the server is down. What is in there, not the folder: it can be a disk of
# its own, or a link. As postgres, because that account can put a link here, to anything.
# PG_VERSION last, so that a run that was cut short finds the folder again. ARGS: FOLDER
redgres_uninstall_empty_data() {
  ! grep -Fxq -- "$(realpath -m -- "$1")" <<<"$(redgres_uninstall_running_data)" || return 0
  redgres_uninstall_in_data "$1" \
    bash -c 'find . -mindepth 1 -maxdepth 1 ! -name PG_VERSION -execdir rm -rf -- {} +; rm -f PG_VERSION' 2>/dev/null || true
}

# ARGS: VERSION/main or a data folder
redgres_uninstall_drop_rhel_cluster() {
  local unit data
  [[ "$1" =~ ^([0-9]+/main|/.+)$ ]] || return 0
  data="$(redgres_uninstall_cluster_data "$1")"
  unit="$(redgres_uninstall_cluster_unit "$1")"
  if [[ -n "${unit}" ]]; then
    systemctl disable --now "${unit}" >/dev/null 2>&1 || true
    ! systemctl is-active --quiet "${unit}" || return 0
  fi
  redgres_uninstall_empty_data "${data}"
  [[ "$1" != /* && ! -e "${data}/PG_VERSION" ]] || return 0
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
      # An installation that was cut off can leave the data alone, and that is no cluster for
      # pg_dropcluster.
      if [[ ! -e "/etc/postgresql/${ver}/${name}/postgresql.conf" ]]; then
        redgres_uninstall_empty_data "/var/lib/postgresql/${ver}/${name}"
        redgres_uninstall_as_postgres rmdir "/var/lib/postgresql/${ver}/${name}" 2>/dev/null || true
      fi
    fi
    if grep -Fxq -- "${cluster}" <<<"$(redgres_uninstall_list_clusters)"; then
      redgres_uninstall_note "PostgreSQL ${cluster} could not be deleted."
      UNINSTALL_FAILED_CLUSTERS+=("${cluster}")
      rc=1
    elif redgres_uninstall_is_rhel; then
      redgres_uninstall_remove_drop_in "$(redgres_uninstall_cluster_unit "${cluster}")"
    else
      redgres_uninstall_remove_drop_in "postgresql@${ver}-${name}.service"
    fi
  done
  return "${rc}"
}

# What the installer put beside the unit of a package. What the owner put there stays.
redgres_uninstall_remove_drop_in() {
  rm -f "/etc/systemd/system/$1.d/redgres.conf" 2>/dev/null || true
  rmdir "/etc/systemd/system/$1.d" 2>/dev/null || true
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
  redgres_uninstall_status_is_installed "${status}"
}

# ARGS: STATUS. A run that was killed can have told dpkg already that the package should go.
redgres_uninstall_status_is_installed() {
  [[ "$1" =~ (install|purge)\ ok\ installed ]]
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
    redgres_uninstall_status_is_installed "${status}" || continue
    # A client of the owner, for example, from before Redgres.
    [[ "${PURGE_ALL_DATABASES:-0}" -eq 1 ]] || ! redgres_uninstall_was_here "package ${pkg}" || continue
    pkgs+=("${pkg}")
  done < <(dpkg-query -W -f '${Package}\t${Status}\n' 2>/dev/null || true)
  [[ "${#pkgs[@]}" -gt 0 ]] || return 0
  redgres_uninstall_apt_get purge -y "${pkgs[@]}"
}

# The key only when no other entry names it, but always what a killed installation left of its
# download. ARGS: FILE KEY
redgres_uninstall_remove_repository() {
  rm -f "$1" "$2.new"
  grep -RqsF -- "$2" /etc/apt/sources.list /etc/apt/sources.list.d /etc/yum.repos.d || rm -f "$2"
}

redgres_uninstall_apt_get() {
  local log rc=0 apt
  apt="${REDGRES_UNINSTALL_APT_GET:-apt-get}"
  redgres_uninstall_export_apt_env
  # curl | bash re-execs with </dev/tty. apt/needrestart then SIGTTIN-stop (T+)
  # at the PostgreSQL purge summary and look hung. Never give them a TTY.
  if [[ "${REDGRES_UNINSTALL_VERBOSE:-${REDGRES_INSTALL_VERBOSE:-}}" == '1' ]]; then
    "${apt}" -o Dpkg::Use-Pty=0 -o APT::Get::Assume-Yes=true -o DPkg::Lock::Timeout=300 \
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
  "${apt}" -o Dpkg::Use-Pty=0 -o APT::Get::Assume-Yes=true -o DPkg::Lock::Timeout=300 \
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
    expert-tools-compose.yml pgadmin redisinsight tls-targets tls-lineage secrets
  redgres_uninstall_clear_dir_except "${dir}/secrets" legacy-vault-secret legacy-vault-secret.managed
}

redgres_uninstall_purge_state_dir() {
  local dir="$1" full_stack="$2"
  if [[ "${full_stack}" -ne 1 ]]; then
    rm -rf -- "${dir}"
    return
  fi
  redgres_uninstall_clear_dir_except "${dir}" redis pgadmin redisinsight redisinsight-door secrets
  redgres_uninstall_clear_dir_except "${dir}/secrets" pgadmin.pass pgadmin.master pgadmin-master-hook pgadmin-compose.env
}

redgres_uninstall_cloudflare_status_confirmed() {
  case "${1:-}" in
    api_ok|no_domain|manual_dns) return 0 ;;
    *) return 1 ;;
  esac
}

redgres_uninstall_restore_unit() {
  local unit="$1"
  if ! systemctl --no-block start "${unit}" >/dev/null 2>&1; then
    printf '         warn: could not request restart for %s\n' "${unit}" >&2
    return 0
  fi
  for _ in 1 2 3; do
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
      redgres_uninstall_note "This service does not stop: ${unit}"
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

# --- what the installer wrote down (deploy/lib/state.sh) ---

# Installs since 1.4 have a list of what was here first, and one of what came with them.
# One without its end counts as none: what is missing in it would be taken for ours.
redgres_uninstall_has_record() {
  redgres_uninstall_file_is_root_only "${1:-}/var/lib/redgres-install/before" &&
    [[ "$(tail -n 1 "${1:-}/var/lib/redgres-install/before")" == end ]]
}

# ARGS: LINE [ROOT]. True when the list of what was here first has this line.
redgres_uninstall_was_here() {
  redgres_uninstall_has_record "${2:-}" && grep -qxF -- "$1" "${2:-}/var/lib/redgres-install/before"
}

# The rights of a folder that was empty before the installation, or nothing. ARGS: PATH [ROOT]
redgres_uninstall_was_empty() {
  redgres_uninstall_has_record "${2:-}" &&
    awk -v path="$1" '$1 == "empty" && $2 == path && $3 ~ /^[0-7]+$/ { print $3; found = 1 } END { exit !found }' "${2:-}/var/lib/redgres-install/before"
}

# ARGS: PATH [ROOT]. True when the path came after the installation began.
redgres_uninstall_is_new() {
  redgres_uninstall_has_record "${2:-}" && ! redgres_uninstall_was_here "path $1" "${2:-}" && ! redgres_uninstall_was_empty "$1" "${2:-}" >/dev/null
}

# Folders of packages that are gone: deletes one that is new, and empties one that was empty.
# ARGS: PATH...
redgres_uninstall_take_back() {
  local path mode
  for path in "$@"; do
    [[ -d "${path}" && ! -L "${path}" ]] || continue
    if redgres_uninstall_is_new "${path}"; then
      rm -rf -- "${path}" 2>/dev/null || true
    elif mode="$(redgres_uninstall_was_empty "${path}")"; then
      find "${path}" -mindepth 1 -maxdepth 1 -exec rm -rf -- {} + 2>/dev/null || true
      chmod "${mode}" "${path}" 2>/dev/null || true
    fi
  done
}

# ARGS: PACKAGE. True when it came with an install of ours, also when it is gone by now.
redgres_uninstall_brought_before() {
  redgres_uninstall_has_record && ! redgres_uninstall_was_here "package $1" &&
    grep -qsxF -- "$1" /var/lib/redgres-install/brought
}

# Also those of an interrupted run that are half gone, or of which only settings are left, but
# with "whole" only the others. Never one of another architecture: an install of ours brings none.
# rpm removes both of one name together, so there a name with one of 32 bit stays out.
# ARGS: [whole]
redgres_uninstall_installed_names() {
  if redgres_uninstall_is_rhel; then
    rpm -qa --qf '%{NAME} %{VERSION}-%{RELEASE} %{ARCH}\n' 2>/dev/null | awk '
      { name = $1 == "gpg-pubkey" ? $1 "-" $2 : $1; here[name] = 1; if ($3 ~ /^i[3-6]86$/) other[name] = 1 }
      END { for (name in here) if (!(name in other)) print name }'
  else
    dpkg-query -W -f '${Package}\t${Status}\t${Architecture}\n' 2>/dev/null |
      awk -F '\t' -v whole="${1:-}" -v native="$(dpkg --print-architecture 2>/dev/null)" '
        $2 !~ /not-installed$/ && (whole == "" || $2 ~ / installed$/) && ($3 == "" || $3 == "all" || $3 == native) { print $1 }'
  fi | LC_ALL=C sort -u
}

# The same names as dpkg wants them: with the architecture where one can be there twice.
# ARGS: PACKAGE...
redgres_uninstall_full_names() {
  dpkg-query -W -f '${Package}\t${Architecture}\t${binary:Package}\n' 2>/dev/null |
    awk -F '\t' -v ours="$*" -v native="$(dpkg --print-architecture 2>/dev/null)" '
      $2 == "all" || $2 == native { full[$1] = $3 }
      END { count = split(ours, name, " "); for (i = 1; i <= count; i++) print (name[i] in full ? full[name[i]] : name[i]) }'
}

# Every package that came with an install of ours, was not here before, and is still here.
redgres_uninstall_brought() {
  local dir="${1:-}/var/lib/redgres-install" now
  redgres_uninstall_has_record "${1:-}" || return 0
  now="$(redgres_uninstall_installed_names)"
  {
    ! redgres_uninstall_file_is_root_only "${dir}/brought" || awk 'NF == 1' "${dir}/brought"
    # AlmaLinux: an installation that was interrupted while it installed.
    ! redgres_uninstall_file_is_root_only "${dir}/coming" || LC_ALL=C comm -13 "${dir}/coming" - <<<"${now}"
  } | LC_ALL=C sort -u | LC_ALL=C comm -12 - <(printf '%s\n' "${now}") |
    LC_ALL=C comm -23 - <(sed -n 's/^package //p' "${dir}/before" | LC_ALL=C sort -u)
}

# What these packages need, by name; what is not here can be among it. ARGS: PACKAGE...
redgres_uninstall_needs() {
  if redgres_uninstall_is_rhel; then
    rpm -q --qf '[%{REQUIRENAME}\n]' "$@" 2>/dev/null | LC_ALL=C sort -u | tr '\n' '\0' |
      xargs -0 -r rpm -q --whatprovides --qf '%{NAME}\n' 2>/dev/null
  else
    # Also under a name that a package only provides, as make-guile does with make.
    dpkg-query -W -f '${Package}\t${Pre-Depends}, ${Depends}\t${Provides}\n' 2>/dev/null |
      awk -F '\t' -v ours=" $* " '
        function cut(text, i) {
          count = split(text, name, /[,|]/)
          for (i = 1; i <= count; i++) { sub(/^ +/, "", name[i]); sub(/[ (:].*$/, "", name[i]) }
        }
        index(ours, " " $1 " ") { cut($2); for (i = 1; i <= count; i++) if (name[i] != "") need[name[i]] = 1 }
        { cut($3); for (i = 1; i <= count; i++) if (name[i] != "") gives[name[i]] = gives[name[i]] "\n" $1 }
        END { for (one in need) print one gives[one] }'
  fi | LC_ALL=C sort -u
}

# Everything that would go with Redgres: what an install of ours brought, what an update of that
# needed later, and what a run that was cut off had on its list. ARGS: [ROOT]
redgres_uninstall_came_with_us() {
  local dir="${1:-}/var/lib/redgres-install" old new names more
  redgres_uninstall_has_record "${1:-}" || return 0
  old="$(sed -n 's/^package //p' "${dir}/before" | LC_ALL=C sort -u)"
  new="$(redgres_uninstall_installed_names | LC_ALL=C comm -23 - <(printf '%s\n' "${old}"))"
  names="$({
    redgres_uninstall_brought "${1:-}" | grep -v '^gpg-pubkey-'
    ! redgres_uninstall_file_is_root_only "${dir}/packages-go" || grep -Fx -f <(printf '%s\n' "${new}") "${dir}/packages-go"
  } | LC_ALL=C sort -u)"
  # Settings that are left of a package of somebody else are nothing that ours need.
  new="$(redgres_uninstall_installed_names whole | LC_ALL=C comm -23 - <(printf '%s\n' "${old}"))"
  more="${names}"
  while [[ -n "${more}" ]]; do
    # shellcheck disable=SC2086 # a name has no space
    more="$(redgres_uninstall_needs ${more} | LC_ALL=C comm -12 - <(printf '%s\n' "${new}") | grep -Fxv -f <(printf '%s\n' "${names}"))"
    [[ -z "${more}" ]] || names+=$'\n'"${more}"
  done
  [[ -z "${names}" ]] || printf '%s\n' "${names}"
}

# Of the packages on stdin, those that somebody chose by hand after they came as a part of
# something else. Fails when there is no answer. apt that is killed has already forgotten who
# chose what, so a run that was cut off left its list, and that one is finished.
redgres_uninstall_chosen_by_hand() {
  local asked chosen
  asked="$(sed -n 's/^asked //p' "${1:-}/var/lib/redgres-install/brought" 2>/dev/null)"
  ! redgres_uninstall_file_is_root_only "${1:-}/var/lib/redgres-install/packages-go" ||
    asked+=$'\n'"$(cat "${1:-}/var/lib/redgres-install/packages-go")"
  if redgres_uninstall_is_rhel; then
    chosen="$(redgres_uninstall_dnf_chosen "${1:-}")" || return 1
  else
    chosen="$(apt-mark showmanual 2>/dev/null)" || return 1
  fi
  grep -Fx -f <(printf '%s\n' "${chosen}") | grep -Fxv -f <(printf '%s\n' "${asked}") || true
}

# AlmaLinux: the packages that give what rpm names as needed. That can be a rule in brackets,
# such as "(python3dist(idna) < 4 with python3dist(idna) >= 2)". Then every part of it counts.
# ARGS: CAPABILITY
redgres_uninstall_givers() {
  local part
  while IFS= read -r part; do
    rpm -q --whatprovides --qf '%{NAME}\n' "${part}" 2>/dev/null || true
  done < <(printf '%s\n%s\n' "$1" "${1%% [<>=]*}"
    [[ "$1" != '('* ]] || sed -E 's/ (with|without|and|or|if|else|unless) /\n/g' <<<"$1" | awk '{
      sub(/ [<>=]+ .*$/, ""); sub(/^\(+/, "")
      while (gsub(/\)/, ")") > gsub(/\(/, "(") && sub(/\)$/, "")) continue
      print
    }')
}

# Of these packages, those that an installed package outside the list needs. Fails when the
# answer is not clear. ARGS: PACKAGE...
redgres_uninstall_needed_elsewhere() {
  local said capability
  local -a full=()
  if redgres_uninstall_is_rhel; then
    # Packages of a kernel are there once for each kernel.
    said="$(LC_ALL=C rpm -e --test --allmatches "$@" 2>&1)" && return 0
    while IFS= read -r capability; do
      redgres_uninstall_givers "${capability}" | grep -Fx -f <(printf '%s\n' "$@") || return 1
    done < <(sed -nE 's/^[[:space:]]+(.+) is needed by \(installed\) .*/\1/p' <<<"${said}")
    grep -q ' is needed by (installed) ' <<<"${said}"
    return
  fi
  mapfile -t full < <(redgres_uninstall_full_names "$@")
  said="$(LC_ALL=C dpkg --no-act --abort-after=100000 --purge "${full[@]}" 2>&1)" && return 0
  said="$(sed -nE 's/^dpkg: error processing package ([^ :]+)(:[a-z0-9]+)? \(--purge\):$/\1/p' <<<"${said}")"
  [[ -n "${said}" ]] && printf '%s\n' "${said}"
}

# What a package recommends that came later works less well without it. Prints those of these
# packages. ARGS: ROOT PACKAGE...
redgres_uninstall_recommended_elsewhere() {
  local root="$1"
  shift
  if redgres_uninstall_is_rhel; then
    rpm -qa --qf '[%{=NAME}\t%{RECOMMENDNAME}\n]' 2>/dev/null |
      awk -F '\t' -v ours=" $* " 'NR == FNR { if (sub(/^package /, "")) here[$0] = 1; next }
        !here[$1] && index(ours, " " $1 " ") == 0 { print $2 }' "${root}/var/lib/redgres-install/before" - |
      LC_ALL=C sort -u | tr '\n' '\0' | xargs -0 -r rpm -q --whatprovides --qf '%{NAME}\n' 2>/dev/null |
      grep -Fx -f <(printf '%s\n' "$@") || true
    return 0
  fi
  dpkg-query -W -f '${Package}\t${Status}\t${Recommends}\t${Architecture}\n' 2>/dev/null |
    awk -F '\t' -v ours=" $* " -v native="$(dpkg --print-architecture 2>/dev/null)" '
      NR == FNR { if (sub(/^package /, "")) here[$0] = 1; next }
      $4 != "" && $4 != "all" && $4 != native { $1 = $1 ":" $4 }
      $2 ~ / ok installed$/ && !here[$1] && index(ours, " " $1 " ") == 0 {
        n = split($3, name, /[,|]/)
        for (i = 1; i <= n; i++) { sub(/^ +/, "", name[i]); sub(/[ (:].*$/, "", name[i]); if (name[i] != "" && index(ours, " " name[i] " ")) print name[i] }
      }' "${root}/var/lib/redgres-install/before" -
}

# The packages of PostgreSQL that stay for a cluster that stays, as a part of a pattern. Debian
# deletes every cluster of a version together with its package. The extensions of a version stay
# with it: postgresql-18-pgvector, and on AlmaLinux pgvector_18. ARGS: [ROOT]
redgres_uninstall_held_postgres() {
  local cluster
  [[ "${UNINSTALL_PURGE_POSTGRES}" -eq 0 ]] || return 0
  if [[ -z "${UNINSTALL_OWNED_CLUSTER}" || "${UNINSTALL_DROP_FAILED:-0}" -ne 0 ]]; then
    printf '|^postgresql|_[1-9][0-9](-[a-z]+)?$'
    return 0
  fi
  while IFS= read -r cluster; do
    [[ -n "${cluster}" && " ${UNINSTALL_DROP_CLUSTERS[*]-} " != *" ${cluster} "* ]] || continue
    if [[ ! "${cluster}" =~ ^([0-9]+)/ ]]; then
      printf '|^postgresql|_[1-9][0-9](-[a-z]+)?$'
      return 0
    fi
    printf '|^postgresql(-[a-z-]+)?-?%s([^0-9]|$)|_%s(-[a-z]+)?$' "${BASH_REMATCH[1]}" "${BASH_REMATCH[1]}"
  done < <(redgres_uninstall_list_clusters "${1:-}")
}

# Decides which packages go at the end: only those that came with Redgres or with an update of
# them, and of these only what nothing else needs. Needs the plan for the databases and for Docker.
# Sets UNINSTALL_PACKAGES, UNINSTALL_NEEDED (what something else needs by now), and
# UNINSTALL_UNCLEAR when nobody can tell.
# ARGS: [ROOT]
redgres_uninstall_plan_packages() {
  local root="${1:-}" names held='^$' more
  UNINSTALL_PACKAGES=()
  UNINSTALL_NEEDED=()
  UNINSTALL_UNCLEAR=0
  names="$(redgres_uninstall_came_with_us "${root}")"
  [[ -n "${names}" ]] || return 0
  held+="$(redgres_uninstall_held_postgres "${root}")"
  [[ "${UNINSTALL_KEEP_LIBPQ}" -eq 0 ]] || held+='|^postgresql.*-libs$'
  [[ "${UNINSTALL_PURGE_PGBOUNCER}" -eq 1 ]] || held+='|^pgbouncer$'
  [[ "${UNINSTALL_PURGE_CLOUDFLARED}" -eq 1 ]] || held+='|^cloudflared$'
  # AlmaLinux 10: Docker does not start without the last ones, but its package only recommends them.
  [[ "${UNINSTALL_DOCKER}" == remove ]] || held+='|^(docker|containerd|runc)'
  [[ "${UNINSTALL_DOCKER}" == @(remove|none) ]] || held+='|^(iptables-nft|kernel-modules-extra(-matched)?)$'
  [[ -z "$(redgres_uninstall_other_certificates "${root}")" ]] || held+='|certbot'
  more="$(redgres_uninstall_chosen_by_hand "${root}" <<<"${names}")" ||
    { UNINSTALL_UNCLEAR=1 && mapfile -t UNINSTALL_NEEDED <<<"${names}" && return 0; }
  names="$(grep -Ev "${held}" <<<"${names}" | grep -Fxv -f <(printf '%s\n' "${more}"))"
  # epel-release is where AlmaLinux finds certbot. Other packages of it need their updates.
  if [[ $'\n'"${names}"$'\n' == *$'\nepel-release\n'* ]] &&
    grep -Fxvq -f <(printf '%s\nepel-release\n' "${names}") \
      < <(rpm -qa --qf '%{VENDOR}\t%{NAME}\n' 2>/dev/null | sed -n 's/^Fedora Project\t//p'); then
    names="$(grep -v '^epel-release$' <<<"${names}")"
  fi
  while [[ -n "${names}" ]]; do
    # shellcheck disable=SC2086 # a name has no space
    more="$(redgres_uninstall_needed_elsewhere ${names} && redgres_uninstall_recommended_elsewhere "${root}" ${names})" ||
      { UNINSTALL_UNCLEAR=1 && mapfile -t UNINSTALL_NEEDED <<<"${names}" && return 0; }
    [[ -n "${more}" ]] || break
    # What came later is only named when it goes: it was never said to be of Redgres.
    mapfile -t -O "${#UNINSTALL_NEEDED[@]}" UNINSTALL_NEEDED < <(LC_ALL=C sort -u <<<"${more}" | LC_ALL=C comm -12 - <(redgres_uninstall_brought "${root}"))
    names="$(grep -Fxv -f <(printf '%s\n' "${more}") <<<"${names}")"
  done
  [[ -z "${names}" ]] || mapfile -t UNINSTALL_PACKAGES <<<"${names}"
}

# Before the first of them goes: without PostgreSQL nobody could tell what an update of it
# brought. Also for a run that is cut off.
redgres_uninstall_keep_list() {
  [[ "${#UNINSTALL_PACKAGES[@]}" -eq 0 ]] ||
    (umask 077 && printf '%s\n' "${UNINSTALL_PACKAGES[@]}" >>"${STATE_ROOT}/packages-go") 2>/dev/null || true
}

# Afterwards nothing needs it, and what the owner installs or chooses from now on is theirs. When
# the removal failed, what is still here stays on it. ARGS: 0|1 (it failed)
redgres_uninstall_shorten_list() {
  local file="${STATE_ROOT}/packages-go" left=''
  redgres_uninstall_file_is_root_only "${file}" || return 0
  [[ "$1" -eq 0 ]] || left="$(redgres_uninstall_installed_names | grep -Fx -f "${file}" || true)"
  if [[ -n "${left}" ]]; then printf '%s\n' "${left}" >"${file}"; else rm -f "${file}"; fi
}

# Removes exactly these, never one more. ARGS: PACKAGE...
redgres_uninstall_remove_exactly() {
  local extra
  if ! redgres_uninstall_is_rhel; then
    extra="$(LC_ALL=C apt-get -s purge -y "$@" 2>/dev/null </dev/null |
      awk -v native=":$(dpkg --print-architecture 2>/dev/null)" '$1 == "Inst" { print "+" $2 }
        $1 == "Remv" || $1 == "Purg" { at = index($2, ":"); print (at && substr($2, at) == native ? substr($2, 1, at - 1) : $2) }' |
      grep -Fxv -f <(printf '%s\n' "$@"))"
  else
    extra="$(LC_ALL=C rpm -e --test --allmatches "$@" 2>&1)"
  fi
  if [[ -n "${extra}" ]]; then
    printf 'these packages stay, because more would go with them: %s\n' "${extra//$'\n'/ }"
    return 1
  fi
  redgres_uninstall_remove_packages "$@"
}

# Names of certificates that Redgres did not get. ARGS: [ROOT]
redgres_uninstall_other_certificates() {
  local own path
  own=''
  # With --keep-remote that one stays as well.
  [[ "${KEEP_REMOTE:-0}" -eq 1 ]] || own="$(redgres_uninstall_own_certificate "${1:-}")"
  for path in "${1:-}"/etc/letsencrypt/renewal/*.conf; do
    [[ -e "${path}" ]] || continue
    path="${path##*/}"
    [[ "${path%.conf}" == "${own}" ]] || printf '%s\n' "${path%.conf}"
  done
}

redgres_uninstall_own_certificate() {
  local file="${1:-}/etc/redgres/tls-lineage" line=''
  redgres_uninstall_file_is_root_only "${file}" && IFS= read -r line <"${file}"
  line="${line##*/}"
  [[ ! "${line}" =~ ^[a-z0-9.-]+$ ]] || printf '%s' "${line}"
}

# --- Docker ---

# Everything in this Docker that is not from Redgres, one on each line. Fails when Docker does
# not answer.
redgres_uninstall_docker_others() {
  local rows ours mounted='' id
  docker info >/dev/null 2>&1 </dev/null || return 1
  rows="$(docker ps -a --format '{{.Names}}|{{.Label "com.docker.compose.project"}}' 2>/dev/null)" || return 1
  awk -F'|' -v n="${DOCKER_NAME_RE}" -v p="${DOCKER_PROJECT_RE}" 'NF && $1 !~ n && $2 !~ p { print "container " $1 }' <<<"${rows}"
  ours="$(redgres_docker_containers)"
  for id in ${ours}; do
    mounted+=" $(docker inspect -f '{{range .Mounts}}{{.Name}} {{end}}' "${id}" 2>/dev/null)"
  done
  rows="$(docker images --format '{{.Repository}}|{{.Tag}}' 2>/dev/null)" || return 1
  awk -F'|' 'NF && $1 != "dpage/pgadmin4" && $1 != "redis/redisinsight" && !($1 == "redis" && $2 == "<none>") { print "image " $1 }' <<<"${rows}"
  rows="$(docker volume ls --format '{{.Name}}|{{.Labels}}' 2>/dev/null)" || return 1
  awk -F'|' -v n="${DOCKER_VOLUME_RE}" -v mounted=" ${mounted} " 'NF && $1 !~ n && $2 !~ /com\.docker\.compose\.project=redgres(,|$)/ &&
    index(mounted, " " $1 " ") == 0 { print $1 ~ /^[0-9a-f]+$/ && length($1) == 64 ? "a volume without a name" : "volume " $1 }' <<<"${rows}"
  rows="$(docker network ls --format '{{.Name}}|{{.Labels}}' 2>/dev/null)" || return 1
  awk -F'|' -v n="${DOCKER_VOLUME_RE}" 'NF && $1 !~ /^(bridge|host|none)$/ && $1 !~ n && $2 !~ /com\.docker\.compose\.project=redgres(,|$)/ { print "network " $1 }' <<<"${rows}"
  [[ "$(docker info --format '{{.Swarm.LocalNodeState}}' 2>/dev/null)" =~ ^(inactive)?$ ]] || printf 'swarm\n'
  docker plugin ls --format 'plugin {{.Name}}' 2>/dev/null
  if command -v ctr >/dev/null 2>&1; then
    ctr namespaces ls -q 2>/dev/null | awk '$1 != "moby" && $1 != "plugins.moby" { print "containerd " $1 }'
  fi
  return 0
}

# The packages of the engine that are here, one on each line, as an owner would remove them.
redgres_uninstall_docker_packages() {
  redgres_uninstall_installed_names | grep -E '^(docker(\.io|-ce|-cli|-ce-cli|-compose|-compose-v2|-compose-plugin|-buildx-plugin)?|containerd(\.io)?)$'
}

redgres_uninstall_container_runs() {
  [[ "$(docker inspect -f '{{.State.Running}}' "$1" 2>/dev/null)" == true ]]
}

# True when a run that was cut off had begun to remove Docker, and nobody made anything in it
# since then: no container, no volume, no image. It has to do without Docker, which that run
# stopped. ARGS: [ROOT]
redgres_uninstall_docker_was_going() {
  local mark="${1:-}/var/lib/redgres-install/docker-goes" data="${1:-}/var/lib/docker"
  redgres_uninstall_file_is_root_only "${mark}" &&
    [[ -z "$(find "${data}/containers" "${data}/volumes" -mindepth 1 -maxdepth 1 -type d -print -quit 2>/dev/null)" ]] &&
    [[ -z "$(find "${data}/image" "${1:-}/var/lib/containerd/io.containerd.content.v1.content" -type f -newer "${mark}" -path '*/sha256/*' -print -quit 2>/dev/null)" ]]
}

# True when Docker came with an installation and holds nothing: no container, no volume, no image.
# For one that nobody can ask, because the installation was cut off before it could answer or
# before its command came. ARGS: [ROOT]
redgres_uninstall_docker_is_empty() {
  local data="${1:-}/var/lib/docker"
  [[ ! -e "${1:-}/etc/docker/daemon.json" ]] &&
    grep -Eq '^(docker|containerd)' < <(redgres_uninstall_brought "${1:-}") &&
    [[ -z "$(find "${data}/containers" "${data}/volumes" -mindepth 1 -maxdepth 1 -type d -print -quit 2>/dev/null)" ]] &&
    [[ -z "$(find "${data}/image" "${1:-}/var/lib/containerd/io.containerd.content.v1.content" -type f -path '*/sha256/*' -print -quit 2>/dev/null)" ]]
}

# The same, and it never ran. ARGS: [ROOT]
redgres_uninstall_docker_never_ran() {
  redgres_uninstall_docker_is_empty "${1:-}" && [[ -z "$(find -H "${1:-}/var/lib/docker" -mindepth 1 -print -quit 2>/dev/null)" ]]
}

# What happens to Docker. Sets UNINSTALL_DOCKER: remove, none (not here), foreign (it was here
# first), old (nobody wrote down what was here first), used, or silent (it does not answer).
# ARGS: [ROOT]
redgres_uninstall_plan_docker() {
  local others
  UNINSTALL_DOCKER_OTHERS=''
  UNINSTALL_DOCKER=none
  if ! command -v docker >/dev/null 2>&1; then
    ! { redgres_uninstall_docker_was_going "${1:-}" || redgres_uninstall_docker_is_empty "${1:-}"; } || UNINSTALL_DOCKER=remove
    return 0
  fi
  if ! redgres_uninstall_has_record "${1:-}"; then
    UNINSTALL_DOCKER=foreign
    if redgres_uninstall_is_full_stack "${1:-}" &&
      [[ "$(redgres_uninstall_record_value "${1:-}/var/lib/redgres-install/manifest" docker_engine)" != preexisting ]]; then
      UNINSTALL_DOCKER=old
    fi
    return 0
  fi
  UNINSTALL_DOCKER=foreign
  if ! grep -Eq '^docker(\.io|-ce)$' < <(redgres_uninstall_brought "${1:-}"); then
    # AlmaLinux: dnf that was killed can have brought the command of Docker without its service.
    redgres_uninstall_pkg_installed docker.io || redgres_uninstall_pkg_installed docker-ce ||
      ! redgres_uninstall_docker_is_empty "${1:-}" || UNINSTALL_DOCKER=remove
    return 0
  fi
  UNINSTALL_DOCKER=remove
  if ! others="$(redgres_uninstall_docker_others | redgres_uninstall_plain)"; then
    redgres_uninstall_docker_was_going "${1:-}" || redgres_uninstall_docker_is_empty "${1:-}" || UNINSTALL_DOCKER=silent
    return 0
  fi
  [[ -n "${others}" ]] || return 0
  UNINSTALL_DOCKER=used
  UNINSTALL_DOCKER_OTHERS="${others}"
}

# --- numbers for the question ---

redgres_uninstall_human_size() {
  awk -v n="${1:-0}" 'BEGIN { split("B KB MB GB TB", unit); i = 1
    while (n >= 1000 && i < 5) { n /= 1024; i++ }
    printf (i < 3 || n >= 10 ? "%.0f %s" : "%.1f %s"), n, unit[i] }'
}

redgres_uninstall_thousands() {
  sed -E ':a; s/^([0-9]+)([0-9]{3})/\1,\2/; ta' <<<"$1"
}

# "1 key", "2 keys". ARGS: NUMBER WORD
redgres_uninstall_count() {
  printf '%s %s%s' "$(redgres_uninstall_thousands "$1")" "$2" "$([[ "$1" -eq 1 ]] || printf 's')"
}

# As many names as fit, and how many more there are. ARGS: WIDTH NAME...
redgres_uninstall_name_some() {
  local width="$1" text='' next more i=0 count
  shift
  count="$#"
  for next in "$@"; do
    more=''
    ((i + 1 == count)) || more=" and $((count - i - 1)) more"
    if ((i > 0 && ${#text} + ${#next} + 2 + ${#more} > width)); then
      printf '%s and %s more' "${text}" "$((count - i))"
      return 0
    fi
    text+="${text:+, }${next}"
    i=$((i + 1))
  done
  printf '%s' "${text}"
}

# Port of a cluster that runs, or nothing. ARGS: VERSION/NAME or a data folder
redgres_uninstall_cluster_port() {
  local port
  if redgres_uninstall_is_rhel; then
    # The fourth line that a running server writes there is its port.
    port="$(redgres_uninstall_as_postgres timeout 5 sed -n 4p "$(redgres_uninstall_cluster_data "$1")/postmaster.pid" 2>/dev/null || true)"
  else
    port="$(pg_lsclusters -h 2>/dev/null | awk -v v="${1%%/*}" -v n="${1#*/}" '$1 == v && $2 == n && $4 ~ /^online/ { print $3; exit }')"
  fi
  [[ ! "${port}" =~ ^[0-9]+$ ]] || printf '%s' "${port}"
}

# "3 databases, 412 MB: shop, orders, crm". The one that every server has only counts when
# somebody uses it, and that of the console is not named. ARGS: VERSION/NAME WIDTH
redgres_uninstall_cluster_text() {
  local port rows size=0 row own=0 text
  local -a names=()
  port="$(redgres_uninstall_cluster_port "$1")"
  if [[ -z "${port}" ]] || ! rows="$(redgres_uninstall_as_postgres timeout 15 env PGOPTIONS='-c search_path=pg_catalog' psql -w -X -A -t -q -0 -F ' ' -p "${port}" -d postgres \
    -c 'SELECT pg_database_size(oid), datname FROM pg_database WHERE NOT datistemplate ORDER BY pg_database_size(oid) DESC, datname' </dev/null 2>/dev/null |
    LC_ALL=C tr '\n\0' '?\n' | redgres_uninstall_plain)"; then
    printf 'does not run, so its databases cannot be shown'
    return 0
  fi
  while IFS= read -r row; do
    [[ "${row}" =~ ^([0-9]+)\ (.+)$ ]] || continue
    size=$((size + BASH_REMATCH[1]))
    case "${BASH_REMATCH[2]}" in
      postgres | database_console_vault) own=$((own + 1)) ;;
      *) names+=("${BASH_REMATCH[2]}") ;;
    esac
  done <<<"${rows}"
  if [[ "${#names[@]}" -eq 0 ]]; then
    printf 'no databases of yours'
    return 0
  fi
  text="$(redgres_uninstall_count "${#names[@]}" database), $(redgres_uninstall_human_size "${size}")"
  printf '%s: %s' "${text}" "$(redgres_uninstall_name_some "$(($2 - ${#text} - 2))" "${names[@]}")"
}

# "1,204 keys". The password goes in through the pipe, never into a command line.
redgres_uninstall_redis_text() {
  local file="$1" keys
  if [[ -f "${file}" && ! -L "${file}" ]] &&
    keys="$({ printf 'AUTH "%s"\nINFO keyspace\n' "$(cat "${file}")"; } | timeout 10 docker exec -i redgres-redis redis-cli --no-auth-warning 2>/dev/null)" &&
    [[ "${keys}" == *'# Keyspace'* ]]; then
    redgres_uninstall_count "$(tr -d '\r' <<<"${keys}" | sed -nE 's/^db[0-9]+:keys=([0-9]+),.*/\1/p' | awk '{ n += $1 } END { print n + 0 }')" key
  else
    printf 'does not run, so its keys cannot be counted'
  fi
}

# "4 sets, 1.2 GB, newest 2026-12-20 03:10", or nothing. The folder belongs to the web process,
# so its account looks, not root. Sets nothing. ARGS: FOLDER
redgres_uninstall_backup_text() {
  local found
  found="$(redgres_uninstall_as redgres timeout 20 bash -c 'cd -- "$1/sets" 2>/dev/null || exit 0
    n=0 newest=0
    for set in *; do
      [[ "${set}" =~ ^[0-9a-f]{32}$ && -d "${set}" && ! -L "${set}" ]] || continue
      n=$((n + 1)) at="$(stat -c %Y -- "${set}")"
      ((at <= newest)) || newest="${at}"
    done
    ((n == 0)) || echo "${n} ${newest} $(du -s -B1 . 2>/dev/null | cut -f1)"' _ "$1" 2>/dev/null)" || return 0
  [[ "${found}" =~ ^([0-9]+)\ ([0-9]+)\ ([0-9]+)$ ]] || return 0
  printf '%s, %s, newest %s' "${BASH_REMATCH[1]}" "$(redgres_uninstall_human_size "${BASH_REMATCH[3]}")" \
    "$(date -d "@${BASH_REMATCH[2]}" '+%Y-%m-%d %H:%M')"
}

# True when a copy of the last backup is known outside this server.
redgres_uninstall_backup_is_elsewhere() {
  redgres_uninstall_as redgres timeout 5 head -c 65536 "$1/status.json" 2>/dev/null | tr -d ' \n\t' |
    grep -q '"off_host":{[^}]*"completed":true'
}

redgres_docker_containers() {
  command -v docker >/dev/null 2>&1 || return 0
  docker ps -a --format '{{.ID}}|{{.Names}}|{{.Label "com.docker.compose.project"}}' 2>/dev/null |
    awk -F'|' -v n="${DOCKER_NAME_RE}" -v p="${DOCKER_PROJECT_RE}" \
      '$2 ~ n || $3 ~ p {print $1}'
}

# Only images Redgres pulled. Redis comes by its digest and so has no tag; `docker rmi` without
# -f leaves one that any other container still uses.
redgres_docker_images() {
  command -v docker >/dev/null 2>&1 || return 0
  docker images --format '{{.ID}} {{.Repository}} {{.Tag}}' 2>/dev/null |
    awk '$2 == "dpage/pgadmin4" || $2 == "redis/redisinsight" || ($2 == "redis" && $3 == "<none>") { print $1 }' | sort -u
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

# Containers of the owner in the network by which they reach Redis, also those that stand still.
redgres_uninstall_redis_guests() {
  grep -Fxq redgres < <(redgres_docker_networks) || return 0
  docker ps -a --filter network=redgres --format '{{.Names}}|{{.Label "com.docker.compose.project"}}' 2>/dev/null </dev/null |
    awk -F'|' -v n="${DOCKER_NAME_RE}" -v p="${DOCKER_PROJECT_RE}" '$1 !~ n && $2 !~ p { print $1 }'
}

# --- after the packages: what they leave behind ---

# Stops Docker and takes back what it changed in the network, while iptables is still here.
redgres_uninstall_stop_docker() {
  local tool table chain rule ufw=0
  local -a words=() settings=(/etc/sysctl.conf /etc/sysctl.d /run/sysctl.d /usr/lib/sysctl.d)
  systemctl stop docker.socket docker.service containerd.service 2>/dev/null || true
  ! command -v ip >/dev/null 2>&1 || ip link delete docker0 2>/dev/null || true
  for tool in iptables ip6tables; do
    command -v "${tool}" >/dev/null 2>&1 || continue
    for table in raw nat filter; do
      while IFS= read -r rule; do
        read -r -a words <<<"${rule}"
        "${tool}" -w -t "${table}" -D "${words[@]:1}" 2>/dev/null || true
      done < <("${tool}" -w -t "${table}" -S 2>/dev/null | grep '^-A ' | grep -E ' docker0( |$)|^-A DOCKER[ -]| -j DOCKER( |-|$)')
      for rule in -F -X; do
        while IFS= read -r chain; do
          "${tool}" -w -t "${table}" "${rule}" "${chain}" 2>/dev/null || true
        done < <("${tool}" -w -t "${table}" -S 2>/dev/null | sed -n 's/^-N \(DOCKER[A-Z0-9-]*\)$/\1/p')
      done
    done
  done
  if grep -q '^Status: active' < <(ufw status 2>/dev/null); then
    ufw=1
    settings+=(/etc/ufw/sysctl.conf)
  fi
  # Docker turned forwarding on and closed it for everybody else. Somebody who needs it since
  # then has it in a file.
  if redgres_uninstall_was_here 'ip_forward 0' &&
    ! grep -RqsE '^[[:space:]]*-?net[./]ipv4[./](ip_forward|conf[./]all[./]forwarding)[[:space:]]*=[[:space:]]*1' "${settings[@]}"; then
    printf '0\n' 2>/dev/null >/proc/sys/net/ipv4/ip_forward || true
    # With that the kernel lets others change routes again, which UFW or a file forbids.
    ! grep -RqsE '^[[:space:]]*-?net[./]ipv4[./]conf[./]all[./]accept_redirects[[:space:]]*=[[:space:]]*0' "${settings[@]}" ||
      printf '0\n' 2>/dev/null >/proc/sys/net/ipv4/conf/all/accept_redirects || true
    if [[ "${ufw}" -eq 0 && ! -e /etc/iptables/rules.v4 ]] && command -v iptables >/dev/null 2>&1; then
      iptables -w -P FORWARD ACCEPT 2>/dev/null || true
    fi
  fi
}

# Zones and policies of firewalld, without those of Docker and without what is only true at
# the moment. ARGS: [--permanent]
redgres_uninstall_firewalld_rules() {
  { firewall-cmd "$@" --list-all-zones && firewall-cmd "$@" --list-all-policies; } 2>/dev/null |
    awk '/^[^ ]/ { skip = ($1 == "docker" || $1 == "docker-forwarding"); sub(/ \(.*\)$/, "") } !skip && !/^  interfaces:/'
}

# Docker gives firewalld a zone and a policy of its own, and never takes them back.
redgres_uninstall_forget_docker_zone() {
  local file
  for file in /etc/firewalld/policies/docker-forwarding.xml /etc/firewalld/zones/docker.xml; do
    if redgres_uninstall_is_new "${file}"; then rm -f "${file}" "${file}.old"; fi
  done
  [[ ! -e /etc/firewalld/zones/docker.xml ]] && command -v firewall-cmd >/dev/null 2>&1 || return 0
  [[ " $(firewall-cmd --get-zones 2>/dev/null) " == *' docker '* ]] || return 0
  # Reading its settings again makes firewalld forget what is not saved.
  if [[ "$(redgres_uninstall_firewalld_rules)" == "$(redgres_uninstall_firewalld_rules --permanent)" ]]; then
    firewall-cmd --reload >/dev/null 2>&1 || true
  else
    redgres_uninstall_note "firewalld has rules that are not saved, so it was left alone. It forgets the empty zone of Docker when it starts again."
  fi
}

# A rule for port 8989 or PostgreSQL makes firewalld write a file for its zone. Without the
# rule it says the same as the one that firewalld brings, so it can go.
redgres_uninstall_forget_own_zones() {
  local file brought
  for file in /etc/firewalld/zones/*.xml; do
    if redgres_uninstall_is_new "${file}" && brought="$(sha256sum 2>/dev/null <"/usr/lib/firewalld/zones/${file##*/}")" &&
      [[ "$(sha256sum <"${file}")" == "${brought}" ]]; then
      rm -f -- "${file}" "${file}.old"
    fi
  done
}

# Files, repositories and keys that came with the packages and that no package removes. Only
# where the installer wrote down that they were not here before.
redgres_uninstall_clean_after_packages() {
  local path name
  redgres_uninstall_has_record || return 0
  redgres_uninstall_forget_own_zones
  if ! redgres_uninstall_pkg_installed docker.io && ! redgres_uninstall_pkg_installed docker-ce &&
    redgres_uninstall_file_is_root_only "${STATE_ROOT}/docker-goes"; then
    redgres_uninstall_take_back /var/lib/docker /var/lib/containerd /etc/docker
    # containerd makes these for plugins that others would bring.
    find /opt/containerd /etc/cni -depth -type d -empty -delete 2>/dev/null || true
    # Folders that rpm leaves, because no package says that they are its own.
    ! redgres_uninstall_is_rhel || for path in /usr/libexec/docker /usr/share/docker-ce /usr/share/containers /usr/share/zsh/vendor-completions; do
      rpm -qf "${path}" >/dev/null 2>&1 || find "${path}" -depth -type d -empty -delete 2>/dev/null || true
    done
    redgres_uninstall_forget_docker_zone
    rm -rf /run/docker /run/containerd /run/docker.sock 2>/dev/null || true
  fi
  # Also when the installation was cut off before the first package came from there.
  if ! redgres_uninstall_pkg_installed docker.io && ! redgres_uninstall_pkg_installed docker-ce &&
    { redgres_uninstall_file_is_root_only "${STATE_ROOT}/docker-goes" || [[ "$(redgres_uninstall_record_value "${STATE_ROOT}/journal" state)" == incomplete ]]; }; then
    ! redgres_uninstall_is_new /etc/apt/sources.list.d/docker.sources ||
      redgres_uninstall_remove_repository /etc/apt/sources.list.d/docker.sources /etc/apt/keyrings/docker.asc
    ! redgres_uninstall_is_new /etc/yum.repos.d/docker-ce.repo ||
      redgres_uninstall_remove_repository /etc/yum.repos.d/docker-ce.repo /etc/pki/rpm-gpg/redgres-docker.asc
  fi
  if ! redgres_uninstall_pkg_installed certbot && [[ -z "$(redgres_uninstall_other_certificates)" ]]; then
    redgres_uninstall_take_back /etc/letsencrypt /var/lib/letsencrypt /var/log/letsencrypt
    ! redgres_uninstall_brought_before certbot || rm -f /var/lib/systemd/timers/stamp-certbot.timer /var/lib/systemd/timers/stamp-certbot-renew.timer
  fi
  redgres_uninstall_pkg_installed cloudflared || redgres_uninstall_take_back /usr/local/etc/cloudflared
  # The package ssl-cert opened this folder for its group.
  if redgres_uninstall_brought_before ssl-cert && ! redgres_uninstall_pkg_installed ssl-cert &&
    [[ "$(stat -c '%U:%G:%a' /etc/ssl/private 2>/dev/null)" == root:ssl-cert:710 ]]; then
    chown root:root /etc/ssl/private && chmod 700 /etc/ssl/private
  fi
  if redgres_uninstall_is_new /etc/apt/keyrings; then rmdir /etc/apt/keyrings 2>/dev/null || true; fi
  # The lists of packages from repositories that are gone.
  for name in download.docker.com apt.postgresql.org pkg.cloudflare.com; do
    grep -RqsF -- "${name}" /etc/apt/sources.list /etc/apt/sources.list.d || rm -f /var/lib/apt/lists/"${name}"_* 2>/dev/null || true
  done
  redgres_uninstall_is_rhel || return 0
  [[ -e /etc/yum.repos.d/docker-ce.repo ]] || rm -rf /var/cache/dnf/docker-ce-* /var/lib/dnf/repos/docker-ce-* 2>/dev/null || true
  [[ -e /etc/yum.repos.d/cloudflared.repo ]] || rm -rf /var/cache/dnf/cloudflared-stable-* /var/lib/dnf/repos/cloudflared-stable-* 2>/dev/null || true
  [[ -e /etc/yum.repos.d/redgres-postgresql.repo ]] || rm -rf /var/lib/dnf/repos/redgres-postgresql-* 2>/dev/null || true
  [[ -e /etc/yum.repos.d/epel.repo ]] || rm -rf /var/cache/dnf/epel-* /var/lib/dnf/repos/epel-* 2>/dev/null || true
  if redgres_uninstall_is_new /etc/dnf/modules.d/postgresql.module; then rm -f /etc/dnf/modules.d/postgresql.module; fi
  # The keys that dnf trusted for these repositories, when none of them is left.
  if [[ ! -e /etc/yum.repos.d/docker-ce.repo && ! -e /etc/yum.repos.d/cloudflared.repo && ! -e /etc/yum.repos.d/redgres-postgresql.repo && ! -e /etc/yum.repos.d/epel.repo ]]; then
    while IFS= read -r name; do
      [[ -z "${name}" ]] || rpm -e "${name}" 2>/dev/null || true
    done < <(redgres_uninstall_brought | grep '^gpg-pubkey-')
  fi
}

# Accounts and groups that packages made. One that was here before stays, and so does one that
# still owns a file: another account could get its number.
redgres_uninstall_remove_accounts() {
  local name path
  redgres_uninstall_has_record || return 0
  for name in postgres pgbouncer docker ssl-cert; do
    case "${name}" in
      postgres) ! redgres_uninstall_postgres_packages_present || continue ;;
      docker) ! command -v dockerd >/dev/null 2>&1 || continue ;;
      ssl-cert) ! redgres_uninstall_pkg_installed ssl-cert || continue ;;
      *) ! redgres_uninstall_pkg_installed "${name}" || continue ;;
    esac
    if ! redgres_uninstall_was_here "user ${name}" && id "${name}" >/dev/null 2>&1; then
      # AlmaLinux gives PgBouncer a folder there, and never uses it.
      rmdir "/home/${name}" 2>/dev/null || true
      if path="$(redgres_uninstall_owned_file -user "${name}")" && [[ -z "${path}" ]]; then
        userdel "${name}" 2>/dev/null || true
      else
        redgres_uninstall_note "The account ${name} stays, because ${path:-something} belongs to it."
      fi
    fi
    if ! redgres_uninstall_was_here "group ${name}" && getent group "${name}" >/dev/null 2>&1 && ! id "${name}" >/dev/null 2>&1; then
      if path="$(redgres_uninstall_owned_file -group "${name}")" && [[ -z "${path}" ]]; then
        groupdel "${name}" 2>/dev/null || true
      else
        redgres_uninstall_note "The group ${name} stays, because ${path:-something} belongs to it."
      fi
    fi
  done
}

# The first file of an account, looking for a minute at most. ARGS: -user|-group NAME
redgres_uninstall_owned_file() {
  timeout 60 find / \( -path /proc -o -path /sys -o -path /dev -o -path /run -o -path /tmp \) -prune -o "$1" "$2" -print -quit 2>/dev/null |
    redgres_uninstall_plain
  [[ "${PIPESTATUS[0]}" -ne 124 ]]
}

redgres_uninstall_restore_name() {
  local old
  old="$(redgres_uninstall_old_name)"
  if [[ -n "${old}" ]]; then
    hostnamectl set-hostname "${old}" >/dev/null 2>&1 ||
      redgres_uninstall_note "The server is still called redgres. To change it: hostnamectl set-hostname ${old}"
  fi
  # The installer added this line for its own name.
  if redgres_uninstall_has_record && ! redgres_uninstall_was_here hosts-line &&
    [[ "$(redgres_uninstall_server_name)" != redgres ]] && grep -qxF '127.0.1.1 redgres' /etc/hosts; then
    # Written into the same file, because a container has it from outside.
    old="$(grep -vxF '127.0.1.1 redgres' /etc/hosts; printf x)"
    printf '%s' "${old%x}" >/etc/hosts
  fi
}

# --- what the owner sees ---
# In a terminal through ui.sh, otherwise as plain lines. UNINSTALL_OUT is where it goes.

# ARGS: WIDTH TEXT. Sets UNINSTALL_WRAPPED, broken only between words.
redgres_uninstall_wrap() {
  local width="$1" word line=''
  local -a words=()
  UNINSTALL_WRAPPED=()
  read -r -d '' -a words <<<"$2" || true
  for word in "${words[@]+"${words[@]}"}"; do
    if [[ -n "${line}" ]] && ((${#line} + ${#word} + 1 > width)); then
      UNINSTALL_WRAPPED+=("${line}")
      line="${word}"
    else
      line+="${line:+ }${word}"
    fi
  done
  UNINSTALL_WRAPPED+=("${line}")
}

# What the end begins with. Without a terminal it is a line of text. ARGS: HEADLINE TEXT
redgres_uninstall_headline() {
  if [[ "${UI_OPEN}" -eq 1 ]] && ui_headline "$1" '' "${UI_OK}" "${UI_GOOD}"; then
    redgres_uninstall_say
  else
    redgres_uninstall_say "$2" "${UI_BOLD:-}"
  fi
}

# ARGS: [TEXT] [COLOUR] [INDENT]
redgres_uninstall_say() {
  local line indent="${3:-  }"
  if [[ "${UI_OPEN}" -eq 0 || -z "${1:-}" ]]; then
    printf '%s\n' "${1:+${indent}}${1:-}" >&"${UNINSTALL_OUT}"
    return 0
  fi
  redgres_uninstall_wrap "$((UI_COLS - ${#indent} - 1))" "$1"
  for line in "${UNINSTALL_WRAPPED[@]}"; do
    printf '%s%s%s%s\n' "${indent}" "${2:-}" "${line}" "${UI_OFF}" >&"${UNINSTALL_OUT}"
  done
}

# In one piece, so that it can be copied.
redgres_uninstall_say_command() {
  printf '    %s\n' "$1" >&"${UNINSTALL_OUT}"
}

# ARGS: LABEL TEXT
redgres_uninstall_row() {
  local label="$1" line
  if [[ "${UI_OPEN}" -eq 0 ]]; then
    printf '  %-18s%s\n' "$1" "$2" >&"${UNINSTALL_OUT}"
    return 0
  fi
  redgres_uninstall_wrap "$((UI_COLS - UI_LABEL_WIDTH - 3))" "$2"
  for line in "${UNINSTALL_WRAPPED[@]}"; do
    ui_answer "${label}" "${line}"
    label=''
  done
}

# Each one is LABEL|TEXT.
redgres_uninstall_rows() {
  local row
  for row in "$@"; do
    redgres_uninstall_row "${row%%|*}" "${row#*|}"
  done
}

redgres_uninstall_title() {
  if [[ "${UI_OPEN}" -eq 1 ]]; then
    ui_size
    ui_width
    # The question has to fit the screen as a whole, so a low one gets a line instead of a box.
    if ((UI_ROWS < 28 || UI_WIDTH < UI_WIDE)); then
      ui_title "$1" "$2"
      return 0
    fi
    ui_cut "$2" "$((UI_WIDTH - 30))"
    printf '\n' >&"${UI_OUT}"
    ui_headline 'REDGRES  Uninstall' "${UI_CUT}"
    printf '\n' >&"${UI_OUT}"
  else
    printf '\n  %s  (%s)\n\n' "$1" "$2" >&"${UNINSTALL_OUT}"
  fi
}

# --- the steps ---
# A step is a function that runs in this shell, with its output in a log that only root can
# read. The log goes away when everything worked. Nothing of it is about passwords, and what
# is shown of it is filtered once more.

# What the owner has to know about the step that runs now. ARGS: TEXT
redgres_uninstall_note() {
  UNINSTALL_NOTES+=("$1")
}

redgres_uninstall_seconds() {
  if (($1 < 60)); then printf '%ss' "$1"; else printf '%sm %02ds' "$(($1 / 60))" "$(($1 % 60))"; fi
}

# The line of a step, as wide as the title. Sets UNINSTALL_LINE. ARGS: MARK COLOUR LABEL TIME
redgres_uninstall_line() {
  local width
  ui_width
  width="${UI_WIDTH}"
  ui_cut "$3" "$((width - 4 - ${#4}))"
  printf -v UNINSTALL_LINE '  %s%s%s %-*s%s%s%s' "$2" "$1" "${UI_OFF}" "$((width - 2 - ${#4}))" "${UI_CUT}" "${UI_DIM}" "$4" "${UI_OFF}"
}

# A process of its own moves the mark, because the step itself keeps this shell busy.
redgres_uninstall_spin() {
  UNINSTALL_SPIN=''
  [[ "${UI_OPEN}" -eq 1 ]] || return 0
  ui_size
  printf '\033[?25l' >&"${UI_OUT}"
  (
    trap '' INT HUP
    i=0 start="${SECONDS}"
    while kill -0 "$$" 2>/dev/null; do
      redgres_uninstall_line "${UI_SPIN[i]}" "${UI_ACCENT}" "$1" "$(redgres_uninstall_seconds "$((SECONDS - start))")"
      printf '\r%s\033[K' "${UNINSTALL_LINE}" >&"${UI_OUT}"
      i=$(((i + 1) % ${#UI_SPIN[@]}))
      sleep 0.12
    done
  ) 2>/dev/null &
  UNINSTALL_SPIN=$!
}

# With -9: a TERM that comes right after the start can be lost in bash, and this would wait for ever.
redgres_uninstall_spin_end() {
  [[ -n "${UNINSTALL_SPIN:-}" ]] || return 0
  kill -9 "${UNINSTALL_SPIN}" 2>/dev/null
  wait "${UNINSTALL_SPIN}" 2>/dev/null
  UNINSTALL_SPIN=''
  printf '\r\033[K\033[?25h' >&"${UI_OUT}"
}

# Fails when the function fails. ARGS: LABEL FUNCTION [ARGUMENT...]
redgres_uninstall_step() {
  local label="$1" rc=0 start="${SECONDS}" took mark colour note
  shift
  UNINSTALL_NOTES=()
  UNINSTALL_AT="${label}"
  printf '\n== %s\n' "${label}" >>"${UNINSTALL_LOG}"
  # What the shell itself says about the process of the mark is nothing for the screen.
  redgres_uninstall_spin "${label}" 2>/dev/null
  "$@" >>"${UNINSTALL_LOG}" 2>&1 </dev/null || rc=$?
  redgres_uninstall_spin_end 2>/dev/null
  took="$(redgres_uninstall_seconds "$((SECONDS - start))")"
  if [[ "${UI_OPEN}" -eq 1 ]]; then
    mark="${UI_OK}" colour="${UI_GOOD}"
    [[ "${rc}" -eq 0 ]] || mark="${UI_NO}" colour="${UI_BAD}"
    redgres_uninstall_line "${mark}" "${colour}" "${label}" "${took}"
    printf '%s\n' "${UNINSTALL_LINE}" >&"${UI_OUT}"
  else
    mark='done'
    [[ "${rc}" -eq 0 ]] || mark='failed'
    printf '  %-8s%s (%s)\n' "${mark}" "${label}" "${took}" >&"${UNINSTALL_OUT}"
  fi
  for note in "${UNINSTALL_NOTES[@]+"${UNINSTALL_NOTES[@]}"}"; do
    printf 'note: %s\n' "${note}" >>"${UNINSTALL_LOG}"
    redgres_uninstall_say "${note}" "${UI_WARN:-}" '    '
  done
  [[ "${rc}" -eq 0 ]] || UNINSTALL_FAILED+=("${label}")
  return "${rc}"
}

# The end of the log, without anything secret.
redgres_uninstall_show_log() {
  [[ -s "${UNINSTALL_LOG:-}" ]] || return 0
  local line
  while IFS= read -r line; do
    printf '    %s\n' "${line}" >&"${UNINSTALL_OUT}"
  done < <(redgres_uninstall_cmd_log_safe "$(tail -n 15 "${UNINSTALL_LOG}")")
}

# --- the question ---

redgres_uninstall_server_name() {
  local name=''
  IFS= read -r name 2>/dev/null </proc/sys/kernel/hostname || true
  printf '%s' "${name:-${HOSTNAME:-this-server}}" | redgres_uninstall_plain
}

redgres_uninstall_system_name() {
  local file
  for file in /etc/os-release /usr/lib/os-release; do
    [[ -r "${file}" ]] || continue
    # shellcheck disable=SC1090
    (. "${file}" && printf '%s %s' "${NAME%% *}" "${VERSION_ID:-}") && return 0
  done
}

# "container shop, image nginx and 3 more" from lines. ARGS: LINES
redgres_uninstall_some_lines() {
  local -a lines=()
  mapfile -t lines <<<"$1"
  redgres_uninstall_name_some 60 "${lines[@]}"
}

# The programs in the words of the owner, the rest as a number.
redgres_uninstall_programs_text() {
  local words=" ${UNINSTALL_PACKAGES[*]-} " rest="${#UNINSTALL_PACKAGES[@]}" text='' them='it' row match
  while IFS='|' read -r row match; do
    [[ "${words}" =~ ${match} ]] || continue
    [[ -z "${text}" ]] || them='them'
    text+="${text:+, }${row}"
    rest=$((rest - 1))
  done <<EOF
Docker| (docker\.io|docker-ce)[[:space:]]
PostgreSQL ${UNINSTALL_OWNED_CLUSTER%%/*}| postgresql(-[0-9]+|[0-9]+-server)[[:space:]]
PgBouncer| pgbouncer[[:space:]]
certbot| certbot[[:space:]]
cloudflared| cloudflared[[:space:]]
Python| python3[[:space:]]
EOF
  if [[ "${#UNINSTALL_PACKAGES[@]}" -eq 0 ]]; then
    # Nobody wrote down what was here first.
    [[ "${UNINSTALL_PURGE_POSTGRES}" -eq 0 ]] || text='PostgreSQL'
    [[ "${UNINSTALL_PURGE_PGBOUNCER}" -eq 0 ]] || text+="${text:+, }PgBouncer"
    [[ "${UNINSTALL_PURGE_CLOUDFLARED}" -eq 0 ]] || text+="${text:+, }cloudflared"
    [[ "${UNINSTALL_PURGE_NATIVE_REDIS}" -eq 0 ]] || text+="${text:+, }Redis"
  elif ((rest > 0)); then
    text+="${text:+ and }$(redgres_uninstall_count "${rest}" package)${text:+ that came with ${them}}"
  fi
  printf '%s' "${text}"
}

# Looks at everything the question names. Changes nothing. Sets UNINSTALL_ROWS, what goes,
# and UNINSTALL_STAYS, what does not.
redgres_uninstall_look() {
  local cluster label width=200 text names why clone
  [[ "${UI_OPEN}" -eq 0 ]] || width=$((UI_COLS - UI_LABEL_WIDTH - 3))
  UNINSTALL_ROWS=()
  UNINSTALL_STAYS=()
  redgres_uninstall_plan "${PURGE_ALL_DATABASES}"
  redgres_uninstall_plan_docker
  redgres_uninstall_plan_packages
  for cluster in "${UNINSTALL_DROP_CLUSTERS[@]+"${UNINSTALL_DROP_CLUSTERS[@]}"}"; do
    label="PostgreSQL ${cluster%/main}"
    text="$(redgres_uninstall_cluster_text "${cluster}" "${width}")"
    [[ "${#label}" -lt "${UI_LABEL_WIDTH}" ]] || { label='PostgreSQL' && text="${cluster}: ${text}"; }
    UNINSTALL_ROWS+=("${label}|${text}")
  done
  names=''
  ! command -v docker >/dev/null 2>&1 || names="$(docker ps -a --format '{{.Names}}' 2>/dev/null </dev/null)"
  if [[ $'\n'"${names}"$'\n' == *$'\nredgres-redis\n'* || -e "${VAR_ROOT}/redis" ]]; then
    UNINSTALL_ROWS+=("Redis|$(redgres_uninstall_redis_text "${ETC_ROOT}/redis.pass")")
  fi
  text="$(redgres_uninstall_backup_text "${VAR_ROOT}/backups")"
  UNINSTALL_HAS_BACKUPS="${text:+1}"
  [[ -z "${text}" ]] || UNINSTALL_ROWS+=("Backups|${text}")
  text=''
  if [[ -e "${VAR_ROOT}" || -e "${ETC_ROOT}" || -e "${OPT_ROOT}" ]]; then
    text='settings, your account'
    [[ "${#UNINSTALL_DROP_CLUSTERS[@]}" -eq 0 ]] || text+=', saved passwords'
  fi
  while IFS= read -r clone; do
    text+="${text:+, }clone ${clone}"
  done < <(redgres_uninstall_collect_git_checkouts | redgres_uninstall_plain)
  [[ -z "${text}" ]] || UNINSTALL_ROWS+=("Console|${text}")
  text=''
  [[ ! $'\n'"${names}"$'\n' =~ $'\n'(redgres-pgadmin|pgadmin-redgres)$'\n' ]] || text='pgAdmin'
  [[ $'\n'"${names}"$'\n' != *$'\nredgres-redisinsight\n'* ]] || text+="${text:+, }Redis Insight"
  [[ -z "${text}" ]] || UNINSTALL_ROWS+=("Containers|${text}")
  text="$(redgres_uninstall_redis_guests | redgres_uninstall_plain)"
  [[ -z "${text}" ]] || UNINSTALL_ROWS+=("Network|redgres. Your containers go on without it: $(redgres_uninstall_some_lines "${text}")")
  text="$(redgres_uninstall_snapshot_value console)"
  UNINSTALL_DOMAIN="${text:-$(redgres_uninstall_snapshot_value zone)}"
  if [[ -n "${UNINSTALL_DOMAIN}" && "${KEEP_REMOTE}" -eq 0 ]]; then
    UNINSTALL_ROWS+=("Domain|${UNINSTALL_DOMAIN}: certificate, and at Cloudflare the tunnel, DNS and Access")
  elif [[ -n "${UNINSTALL_DOMAIN}" ]]; then
    UNINSTALL_ROWS+=("Domain|${UNINSTALL_DOMAIN}, only on this server")
    UNINSTALL_STAYS+=('everything at Cloudflare, and the certificate')
  fi
  text="$(redgres_uninstall_programs_text)"
  [[ -z "${text}" ]] || UNINSTALL_ROWS+=("Programs|${text}")
  [[ ! -e "${SWAP_FILE}" ]] || UNINSTALL_ROWS+=("Swap file|$(redgres_uninstall_human_size "$(stat -c %s -- "${SWAP_FILE}")"), ${SWAP_FILE}")
  text="$(redgres_uninstall_old_name)"
  [[ -z "${text}" ]] || UNINSTALL_ROWS+=("Server name|goes back to ${text}")

  for cluster in "${UNINSTALL_KEEP_CLUSTERS[@]+"${UNINSTALL_KEEP_CLUSTERS[@]}"}"; do
    why='not from Redgres'
    [[ "${PURGE_ALL_DATABASES}" -eq 0 ]] || why='not a data folder of the account postgres'
    [[ "${cluster}" != "${UNINSTALL_OWNED_CLUSTER}" ]] || why='its unit uses another data folder'
    UNINSTALL_STAYS+=("PostgreSQL ${cluster} (${why})")
  done
  [[ "${UNINSTALL_KEEP_LIBPQ}" -eq 0 ]] || UNINSTALL_STAYS+=('the client library of PostgreSQL (another program needs it)')
  if [[ "${UNINSTALL_PURGE_CLOUDFLARED}" -eq 0 ]] && redgres_uninstall_pkg_installed cloudflared; then
    UNINSTALL_STAYS+=('cloudflared (it was here before, or another tunnel uses it)')
  fi
  text="$(redgres_uninstall_other_certificates | redgres_uninstall_plain)"
  [[ -z "${text}" ]] || UNINSTALL_STAYS+=("certbot (it renews $(redgres_uninstall_some_lines "${text}"))")
}

# Everything that stays, in one row. Docker is looked at again before the packages go, so
# its reason is always the last one known.
redgres_uninstall_stays_text() {
  local item text=''
  case "${UNINSTALL_DOCKER}" in
    foreign) text='Docker (it was here before)' ;;
    old) text='Docker, and the packages that came along (the installer of that time did not write down what was here before)' ;;
    used) text="Docker (others use it: $(redgres_uninstall_some_lines "${UNINSTALL_DOCKER_OTHERS}"))" ;;
    silent) text='Docker (it does not answer, so nobody can tell who else uses it)' ;;
  esac
  for item in "${UNINSTALL_STAYS[@]+"${UNINSTALL_STAYS[@]}"}"; do
    text+="${text:+; }${item}"
  done
  printf '%s' "${text}"
}

# What the console and the installer changed the name of this server from, while it still has
# the new one.
redgres_uninstall_old_name() {
  local old
  redgres_uninstall_has_record || return 0
  old="$(sed -n 's/^hostname //p' "/var/lib/redgres-install/before")"
  [[ "${old}" =~ ^[A-Za-z0-9.-]+$ && "${old}" != redgres && "$(redgres_uninstall_server_name)" == redgres ]] || return 0
  printf '%s' "${old}"
}

redgres_uninstall_show_everything() {
  local text='A full removal deletes:' page=''
  [[ "${FORCE}" -eq 0 || "${LIST_ONLY}" -eq 1 ]] || text='This will be deleted:'
  redgres_uninstall_say "${text}"
  redgres_uninstall_rows "${UNINSTALL_ROWS[@]+"${UNINSTALL_ROWS[@]}"}"
  text="$(redgres_uninstall_stays_text)"
  if [[ -n "${text}" ]]; then
    redgres_uninstall_say
    redgres_uninstall_row Stays "${text}"
  fi
  redgres_uninstall_say
  # Only a console with the page Backups can give one to download. The question has to
  # fit a screen of 24 lines, so this is one line each.
  [[ ! -f /etc/systemd/system/redgres-restore.service ]] || page=1
  if [[ -z "${UNINSTALL_HAS_BACKUPS}" ]]; then
    redgres_uninstall_say "There is no backup. To keep the data, make one in the console first."
  elif redgres_uninstall_backup_is_elsewhere "${VAR_ROOT}/backups"; then
    redgres_uninstall_say 'The backups go too. A copy of the last one is outside this server.'
  else
    text='The backups go too. To keep them, copy:'
    [[ -z "${page}" ]] || text='Backups go too. Download them first in the console, or copy:'
    redgres_uninstall_say "${text}"
    redgres_uninstall_say_command "${VAR_ROOT}/backups"
  fi
  redgres_uninstall_say
  redgres_uninstall_say 'There is no way back.' "${UI_BOLD:-}"
  redgres_uninstall_say
}

redgres_uninstall_show_console() {
  redgres_uninstall_say 'This removes the console. PostgreSQL, Redis and everything in them stay, with the settings, the saved passwords, the backups and the tunnel.'
  [[ "${PURGE_CONFIG}" -eq 0 ]] || redgres_uninstall_say "--purge-config also deletes ${ETC_ROOT}, except what the databases need."
  [[ "${PURGE_STATE}" -eq 0 ]] || redgres_uninstall_say "--purge-state also deletes ${VAR_ROOT} with the accounts and the backups, except what the databases need. There is no way back."
  if redgres_uninstall_database_open; then
    redgres_uninstall_say 'Other computers can connect to PostgreSQL, and it stays that way. To close it, cancel here and run first:'
    redgres_uninstall_say_command "${OPT_ROOT}/current/redgres access close"
  fi
  redgres_uninstall_say
}

# Without the lists of ui.sh, for a terminal that cannot redraw. ARGS: ROW... as VALUE|TEXT
redgres_uninstall_choose_plain() {
  local i=1 row answer=''
  for row in "$@"; do
    row="${row#*|}"
    printf '  %s) %s\n' "${i}" "${row%%|*}" >&"${UNINSTALL_OUT}"
    i=$((i + 1))
  done
  printf '  Number [1]: ' >&"${UNINSTALL_OUT}"
  IFS= read -r answer <&"${UNINSTALL_IN}" || return 1
  answer="${answer//$'\r'/}"
  answer="${answer:-1}"
  [[ "${answer}" =~ ^[1-9]$ ]] && ((answer <= $#)) || return 1
  row="${!answer}"
  UNINSTALL_CHOICE="${row%%|*}"
}

# The name has to be typed. ARGS: NAME
redgres_uninstall_ask_name() {
  # Not a local "typed": ui_ask has one of its own, and would set that.
  UNINSTALL_TYPED=''
  redgres_uninstall_say "To go on, type the name of this server: $1"
  if [[ "${UI_OPEN}" -eq 1 ]]; then
    ui_ask UNINSTALL_TYPED 'Server name' '' || return 1
  else
    printf '  Server name: ' >&"${UNINSTALL_OUT}"
    IFS= read -r UNINSTALL_TYPED <&"${UNINSTALL_IN}" || return 1
    UNINSTALL_TYPED="${UNINSTALL_TYPED//$'\r'/}"
  fi
  [[ "${UNINSTALL_TYPED,,}" == "${1,,}" ]]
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
  if [[ "${_uninstall_force}" -eq 1 ]] || ! { : </dev/tty; } 2>/dev/null; then
    exec bash "${_uninstall_tmp}" "$@" </dev/null
  fi
  exec bash "${_uninstall_tmp}" "$@" </dev/tty
fi
# The copy from above. Bash has it open and does not need its name.
[[ "${BASH_SOURCE[0]:-}" != /tmp/redgres-uninstall.??????.sh ]] || rm -f -- "${BASH_SOURCE[0]}"

OPT_ROOT="/opt/redgres"
ETC_ROOT="/etc/redgres"
VAR_ROOT="/var/lib/redgres"
BACKUP_ROOT="/var/backups/redgres"
UNIT_PATH="/etc/systemd/system/redgres.service"
LIBEXEC_ROOT="/usr/libexec/redgres"
STATE_ROOT="/var/lib/redgres-install"
# The names are in deploy/lib/swap.sh, too.
SWAP_FILE="/var/lib/redgres.swap"
SWAP_UNIT="/etc/systemd/system/var-lib-redgres.swap.swap"

FORCE=0
APP_ONLY=0
PURGE_CONFIG=0
PURGE_STATE=0
KEEP_REMOTE=0
PURGE_ALL_DATABASES=0
LIST_ONLY=0

for arg in "$@"; do
  case "${arg}" in
    -y|--force) FORCE=1 ;;
    --app-only) APP_ONLY=1 ;;
    --purge-config) PURGE_CONFIG=1 ;;
    --purge-state) PURGE_STATE=1 ;;
    --keep-remote) KEEP_REMOTE=1 ;;
    --purge-all-databases) PURGE_ALL_DATABASES=1 ;;
    --list) LIST_ONLY=1 ;;
    --help|-h)
      cat <<EOF
Usage: uninstall.sh [-y|--force] [--keep-remote] [--purge-all-databases]
       uninstall.sh [-y|--force] --app-only [--purge-config] [--purge-state]
       uninstall.sh --list

Without options it shows what is here and asks: nothing, only the console, or everything.
Everything means what Redgres created and brought: the console with its settings, the
PostgreSQL cluster, Redis and PgBouncer of Redgres, backups, containers, firewall rules,
certificates, what it made at Cloudflare, and the packages that were not here before and
that nothing else needs. PostgreSQL clusters, PgBouncer, and Redis that Redgres did not
create are kept, with their packages, and so is a Docker that others use.

-y, --force           Everything, without a question. For scripts.
--list                Only show what would go. Changes nothing.
--purge-all-databases Also delete EVERY PostgreSQL cluster on this host and purge the
                      PostgreSQL, PgBouncer, and Redis packages, whoever installed them.
--keep-remote         Leave Cloudflare and the certificates of certbot as they are.
--app-only            Remove only the application (/opt/redgres and its services) and close
                      port 8989. Config, state, secrets, the redgres user, the Cloudflare
                      Tunnel, and all databases stay.
--purge-config, --purge-state
                      With --app-only, also delete /etc/redgres or /var/lib/redgres, except
                      the files the kept databases need.
EOF
      exit 0
      ;;
    *)
      printf 'Unknown option: %s\n' "${arg}" >&2
      exit 1
      ;;
  esac
done

[[ "${EUID}" -eq 0 ]] || { printf 'Run this as root, with sudo.\n' >&2; exit 1; }
if redgres_uninstall_in_web_terminal; then
  printf '%s\n' 'This is the terminal of the Redgres console. The uninstall removes it and would stop halfway.' \
    'Run it over SSH, or from the console of your server provider. Nothing was changed.' >&2
  exit 1
fi
if [[ "${APP_ONLY}" -eq 1 && "${PURGE_ALL_DATABASES}" -eq 1 ]]; then
  printf '%s\n' '--app-only keeps every database; it cannot be combined with --purge-all-databases.' >&2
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
  /var/lib/redgres-access /var/lib/redgres-backup
  /etc/letsencrypt/renewal-hooks/deploy/redgres-copy-certs.sh
  /usr/local/bin/redgres "${UNIT_PATH}"
  /etc/systemd/system/redgres-bootstrap-ufw-remove.service
  /etc/systemd/system/redgres-bootstrap-ufw-remove.path
  /etc/systemd/system/cloudflared-redgres.service
  /etc/systemd/system/cloudflared-redgres.path
  /etc/systemd/system/cloudflared-redgres-restart.service
  /etc/systemd/system/redgres-tls-issue.service
  /etc/systemd/system/redgres-tls-issue.path
  /etc/systemd/system/redgres-tls-issue.timer
  /etc/systemd/system/redgres-access.path
  /etc/systemd/system/redgres-access.timer
  /etc/systemd/system/redgres-access.service
  /etc/systemd/system/redgres-access-again.service
  /etc/systemd/system/redgres-backup.service
  /etc/systemd/system/redgres-backup-due.service
  /etc/systemd/system/redgres-backup.timer
  /etc/systemd/system/redgres-backup.path
  /etc/systemd/system/redgres-restore.path
  /etc/systemd/system/redgres-restore.service
  /etc/systemd/system/redgres-copies.socket
  /etc/systemd/system/redgres-copies.service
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
  /etc/systemd/system/redgres-console.socket
  /etc/systemd/system/redgres-pgadmin.socket
  /etc/systemd/system/redgres-redisinsight.socket
  /etc/systemd/system/redgres-setup.socket
  /etc/systemd/system/redgres-ports.service
  /etc/systemd/system/redgres-ports-idle@.service
  /etc/systemd/journald@redgres.conf
)

CF_API_STATUS="unknown"
CF_CLEANUP_SCOPE="full"
CF_FOLLOWUP=()
REDGRES_UNINSTALL_QUIESCE_GUARD=0
REDGRES_UNINSTALL_APP_WAS_ACTIVE=0
REDGRES_UNINSTALL_TLS_PATH_WAS_ACTIVE=0
UNINSTALL_DROP_FAILED=0
UNINSTALL_FAILED=()
UNINSTALL_FAILED_CLUSTERS=()
UNINSTALL_LEFT_PACKAGES=''
UNINSTALL_SWAP_LEFT=0
UNINSTALL_STAGE=asking
UNINSTALL_AT=''
UNINSTALL_LOG=''
UNINSTALL_OUT=1
UNINSTALL_IN=0
# In front of the commands that are printed. A minimal Debian has no sudo.
UNINSTALL_SUDO='sudo '
command -v sudo >/dev/null 2>&1 || UNINSTALL_SUDO=''
UNINSTALL_AGAIN="curl -fsSL ${REDGRES_UNINSTALL_URL} | ${UNINSTALL_SUDO}bash"
[[ "$#" -eq 0 ]] || UNINSTALL_AGAIN+=" -s -- $*"
UNINSTALL_TMP="$(mktemp -d /tmp/redgres-uninstall-log.XXXXXX)" || { printf 'Error: /tmp cannot be written. Nothing was changed.\n' >&2; exit 1; }
DOMAIN_SNAPSHOT="${UNINSTALL_TMP}/domain"

redgres_uninstall_exit_cleanup() {
  local rc="$1"
  trap '' HUP INT TERM
  redgres_uninstall_spin_end
  redgres_uninstall_restore_quiesced
  case "${UNINSTALL_STAGE}" in
    asking) [[ "${rc}" -eq 0 ]] || redgres_uninstall_say 'Nothing was changed.' ;;
    removing)
      redgres_uninstall_say
      redgres_uninstall_say "Stopped in the middle, at: ${UNINSTALL_AT}. What has a mark above is gone, the rest may still be here."
      redgres_uninstall_say 'The same command again finishes it:'
      redgres_uninstall_say_command "${UNINSTALL_AGAIN}"
      ;;
  esac
  redgres_uninstall_say
  ui_close
  if [[ "${UNINSTALL_STAGE}" == failed ]]; then
    rm -f "${DOMAIN_SNAPSHOT}"
  else
    rm -rf -- "${UNINSTALL_TMP}"
  fi
  rm -f /tmp/redgres-uninstall-apt.* /tmp/redgres-uninstall-dnf.*
  # Of runs that failed or were killed. This one has finished their work.
  [[ "${UNINSTALL_STAGE}" != 'done' ]] || rm -rf /tmp/redgres-uninstall-{log,keys}.??????
}
trap 'rc=$?; trap - EXIT; redgres_uninstall_exit_cleanup "${rc}"; exit "${rc}"' EXIT
trap 'exit 129' HUP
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

# One value of the domain that write_domain_snapshot found, or nothing. ARGS: NAME
redgres_uninstall_snapshot_value() {
  [[ -s "${DOMAIN_SNAPSHOT}" ]] || return 0
  python3 - "${DOMAIN_SNAPSHOT}" "$1" 2>/dev/null <<'PY'
import json, re, sys
data = json.load(open(sys.argv[1], encoding="utf-8"))
value = data.get(sys.argv[2], "") if data.get("configured") is True else ""
if isinstance(value, str) and len(value) <= 253 and re.fullmatch(r"[A-Za-z0-9._:-]*", value):
    print(value, end="")
PY
}

# What the owner has to look for at Cloudflare. Sets CF_FOLLOWUP, empty when everything there
# is gone or there never was anything.
plan_cloudflare_followup() {
  local name value names='' apps='' tunnel
  CF_FOLLOWUP=()
  case "${CF_API_STATUS}" in
    api_ok) [[ "${CF_CLEANUP_SCOPE:-full}" == tunnel_only ]] || return 0 ;;
    no_domain) return 0 ;;
  esac
  for name in console db rs pgadmin insight; do
    value="$(redgres_uninstall_snapshot_value "${name}")"
    [[ -n "${value}" ]] || continue
    names+="${names:+, }${value}"
    [[ "${name}" == @(db|rs) ]] || apps+="${apps:+, }${value}"
  done
  tunnel="$(redgres_uninstall_snapshot_value tunnel_name)"
  tunnel="${tunnel:-$(redgres_uninstall_snapshot_value tunnel_id)}"
  CF_FOLLOWUP=("DNS|https://dash.cloudflare.com/ ${names}"
    "Access|https://one.dash.cloudflare.com/access/applications ${apps}"
    "Tunnels|https://one.dash.cloudflare.com/networks/tunnels ${tunnel}")
}

show_cloudflare_followup() {
  [[ "${#CF_FOLLOWUP[@]}" -gt 0 ]] || return 0
  redgres_uninstall_say
  if [[ "${KEEP_REMOTE}" -eq 1 ]]; then
    redgres_uninstall_say 'Cloudflare was left as it is. This is where the entries are:'
  else
    redgres_uninstall_say 'Look at Cloudflare yourself, and delete what is still there:'
  fi
  redgres_uninstall_rows "${CF_FOLLOWUP[@]}"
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
    redgres_uninstall_note 'Cloudflare was not asked, because Python is missing.'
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
        # 202 for an application and a rule of Access, 200 for the rest.
        return 200 <= status < 300, None
    try:
        payload = json.loads(body.decode("utf-8"))
    except (UnicodeDecodeError, json.JSONDecodeError):
        return False, None
    if not payload.get("success"):
        return False, None
    return True, payload.get("result")

def cf_delete(path, token, query=""):
    ok, _ = cf_request("DELETE", path, token, query)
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
            # As the console does it. Without cascade Cloudflare keeps a tunnel that was open just now.
            if cf_delete(f"/accounts/{account}/cfd_tunnel/{tunnel_id}", token, "?cascade=true"):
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
  case "${CF_API_STATUS}" in
    no_state|insufficient_evidence) redgres_uninstall_note 'The settings of the domain are missing, so nothing was removed at Cloudflare.' ;;
    no_token) redgres_uninstall_note 'There is no token for Cloudflare any more, so nothing was removed there.' ;;
    *) redgres_uninstall_note 'Cloudflare did not confirm that everything is gone.' ;;
  esac
  return 0
}

purge_tls_certs() {
  local lineage_file='/etc/redgres/tls-lineage' lineage cert_name rc=0
  [[ "${KEEP_REMOTE}" -eq 1 ]] && return 0
  if [[ ! -e "${lineage_file}" ]]; then
    printf 'no certificate of ours is written down\n'
    return 0
  fi
  redgres_uninstall_delete_trusted_lineage "${lineage_file}" /usr/bin/certbot || rc=$?
  if [[ "${rc}" -ne 0 ]]; then
    redgres_uninstall_note 'certbot could not delete the certificate. If certbot stays, look at: certbot certificates'
    return 0
  fi
  lineage="$(/usr/bin/head -n1 "${lineage_file}")"
  cert_name="${lineage##*/}"
  printf 'certificate deleted: %s\n' "${cert_name}"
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
# Closes the first-run console port 8989: removes every UFW or firewalld rule for it, proves that
# none remain, and closes the socket that root holds there. Root only:
# redgres-bootstrap-ufw-remove.path starts it when the app writes the request file. Rules for
# other ports are never touched.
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

# The console has let go of the port, and root still holds it (ADR-038). Last, because from now on
# any account can take it, and with a rule left other computers would reach that one.
socket=/etc/systemd/system/redgres-setup.socket
if [[ -e "${socket}" ]]; then
  systemctl disable --now redgres-setup.socket >/dev/null 2>&1 || true
  ! systemctl is-active --quiet redgres-setup.socket || fail 'systemd did not close the port'
  rm -f -- "${socket}"
  systemctl daemon-reload >/dev/null 2>&1 || true
fi

# The setup port is closed for good, and the marker that says so belongs to root: the web process
# (account redgres) can write to the sticky state directory, but cannot delete a file of root there
# to have redgres-setup.socket made again at the next start (ADR-024, ADR-038, invariant 18).
# One of root stays as it is. The web process can ask for this job at any time, so taking it away
# and making it again would give it a moment without any.
# What the web process made there counts as closed, too, and is replaced: through a mktemp name that
# it cannot guess, so that no write of root follows a link of it, and with one mv, so that a file or
# a link is never gone. Only a directory has to go first; it is tried again when the web process
# makes the next one meanwhile. All this is before the request is cleared: when it fails, the .path
# unit starts the job again, a few times. Keep the literal path; the unit test rewrites /var/lib/redgres.
closed=/var/lib/redgres/bootstrap.closed
roots_marker() { [[ -f "${closed}" && ! -L "${closed}" && "$(stat -c %u -- "${closed}")" == "${EUID}" ]]; }
# Only where the directory belongs to root and is sticky, as on a full server. In one of the web
# process (the application alone, or an older version) it could put a link in the place of the mktemp
# file, and chown and chmod would follow it to any file of the server. A marker of root protects
# nothing there either; the one of the web process itself stays. No directory, after an uninstall,
# needs no marker.
if [[ ! -L "${state_dir}" && -k "${state_dir}" && "$(stat -c %u -- "${state_dir}")" == "${EUID}" ]] && ! roots_marker; then
  marker_tmp="$(mktemp -- "${closed}.XXXXXXXX")"
  printf '%s\n' 1 >"${marker_tmp}"
  chown root:redgres "${marker_tmp}" 2>/dev/null || true
  chmod 0640 "${marker_tmp}"
  for _ in 1 2 3 4 5 6 7 8 9 10; do
    [[ ! -d "${closed}" || -L "${closed}" ]] || rm -rf -- "${closed}" || true
    ! mv -fT -- "${marker_tmp}" "${closed}" 2>/dev/null || break
  done
  if ! roots_marker; then
    rm -f -- "${marker_tmp}"
    printf '%s\n' 'bootstrap-ufw-remove: the marker of the closed port could not be written' >&2
    exit 1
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
    [[ "${#UNINSTALL_KEEP_CLUSTERS[@]}" -gt 0 ]] || redgres_uninstall_note "The packages of PostgreSQL stay, because these clusters are still here: ${remaining% }"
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
    printf 'packages of PostgreSQL are still installed; leaving /var/lib/postgresql for retry\n'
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
  redgres_uninstall_remove_drop_in pgbouncer.service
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
      redgres_uninstall_note "This service does not stop: ${unit}"
      return 1
    fi
  done
}

# ── The steps ────────────────────────────────────────────────────────────────

# First what could change the domain again, then the domain itself.
step_console_stopped() {
  redgres_quiesce_domain_tls || return 1
  [[ -n "${UNINSTALL_DOMAIN}" ]] || clean_domain
}

clean_domain() {
  if [[ "${KEEP_REMOTE}" -eq 0 && ! -e "${VAR_ROOT}/redgres.db" ]] && redgres_uninstall_file_is_root_only "${STATE_ROOT}/domain-done"; then
    CF_API_STATUS=no_domain
  elif [[ "${KEEP_REMOTE}" -eq 0 ]]; then
    rm -f "${STATE_ROOT}/domain-done"
    # The connector would open the tunnel again while Cloudflare is to delete it.
    systemctl stop cloudflared-redgres.path cloudflared-redgres.service 2>/dev/null || true
    remote_cloudflare_disconnect
    purge_tls_certs
  else
    CF_API_STATUS="skipped_keep_remote"
  fi
  purge_tls_local_copies
  # Now, because Python can go with the packages.
  plan_cloudflare_followup
  # For a run that is cut off: when the console is gone, nobody could tell any more.
  if [[ "${KEEP_REMOTE}" -eq 0 && "${#CF_FOLLOWUP[@]}" -eq 0 && "${APP_ONLY}" -eq 0 ]] && redgres_uninstall_has_record; then
    (umask 077 && : >"${STATE_ROOT}/domain-done")
  fi
  REDGRES_UNINSTALL_QUIESCE_GUARD=0
}

# As redgres_restore_open in deploy/lib/release.sh.
restore_is_open() {
  [[ ! -f /var/lib/redgres-backup/private/journal.json ]] || return 0
  [[ -f /var/lib/redgres-backup/restore.json ]] && ! grep -q '"ended_at":' /var/lib/redgres-backup/restore.json
}

# Tells the job to end its restore, as the console does, and waits until it has taken
# back what was half done. One that was cut off before is started again for that.
end_open_restore() {
  local id tries
  restore_is_open || return 0
  id="$(grep -o '"id": *"[0-9a-f]\{32\}"' /var/lib/redgres-backup/restore.json | head -n1 | grep -o '[0-9a-f]\{32\}' || true)"
  # Beside, then renamed: opening a pipe that lies there under this name would wait for ever.
  redgres_uninstall_as redgres timeout 5 bash -c 'umask 077; next="$(mktemp "$1.XXXXXX")" || exit 1
    printf %s "$2" >"${next}" && mv -fT -- "${next}" "$1" || rm -f -- "${next}"' _ "${VAR_ROOT}/backup.stop" "${id}" 2>/dev/null || true
  systemctl start redgres-restore.service 2>/dev/null || true
  for ((tries = 0; tries < 150; tries++)); do
    if ! restore_is_open || ! systemctl is-active --quiet redgres-restore.service; then break; fi
    sleep 2
  done
  ! restore_is_open ||
    redgres_uninstall_note 'A restore was cut off, and what it had begun is still there. Look for databases and roles with names like redgres_restore_1a2b3c4d.'
}

# What an installation, an update or a rollback that was cut off had begun to write. Before the
# packages, because a folder with something in it stays.
remove_halves() {
  local units='/etc/systemd/system'
  rm -f "${units}"/{redgres,cloudflared-redgres}*.{next,next\~,rollback-stage.??????,rollback-current.??????} /etc/systemd/journald@redgres.conf.next\~ 2>/dev/null || true
  rm -rf /tmp/redgres-update.?????? 2>/dev/null || true
  find /etc -xdev -type f -name '*.redgres.??????~' -delete 2>/dev/null || true
  # rpm gives the files of a package their names when all of them are there. Before that one is
  # called postgres;6b34ab16. Another dnf can work by now.
  if redgres_uninstall_is_rhel && redgres_uninstall_has_record; then
    find /usr /etc -xdev -regextype posix-extended -regex '.*;[0-9a-f]{8}' ! -type d \
      -newerct "@$(stat -c %Y "${STATE_ROOT}/before")" ! -newerct "@$((EPOCHSECONDS - SECONDS))" -delete 2>/dev/null || true
    wake_firewalld
  fi
}

# After a power cut the zone of Docker can be empty. Then firewalld does not start, Docker does not
# either, and nobody can tell what is in it.
wake_firewalld() {
  local file lost=0
  for file in /etc/firewalld/{zones,policies}/*.xml; do
    [[ -f "${file}" ]] && redgres_uninstall_is_new "${file}" && { [[ ! -s "${file}" ]] || LC_ALL=C grep -qaP '\x00' "${file}"; } || continue
    rm -f -- "${file}" && lost=1
  done
  [[ "${lost}" -eq 1 && "$(systemctl is-active firewalld.service 2>/dev/null)" != inactive ]] || return 0
  systemctl reset-failed firewalld.service docker.service 2>/dev/null || true
  systemctl restart firewalld.service 2>/dev/null || true
  ! command -v docker >/dev/null 2>&1 || systemctl start docker.service 2>/dev/null || true
}

step_services() {
  local rc=0 unit
  remove_halves
  # The tunnel and TLS helpers belong to the kept config; without the stored
  # secrets (--purge-state) they have nothing to run with.
  if command -v systemctl >/dev/null 2>&1; then
    # The backup needs the binary, and must not run while the databases go away.
    stop_systemd_unit redgres-backup.timer
    stop_systemd_unit redgres-backup-due.service
    stop_systemd_unit redgres-backup.path
    stop_systemd_unit redgres-backup.service
    # So does the restore, which would leave half of it in a database that stays.
    stop_systemd_unit redgres-restore.path
    [[ "${APP_ONLY}" -eq 0 ]] || end_open_restore
    stop_systemd_unit redgres-restore.service
    # Stopped in the middle of a change, it needs the binary to take the change back.
    stop_systemd_unit redgres-access.timer
    stop_systemd_unit redgres-access.path
    stop_systemd_unit redgres-access-again.service
    stop_systemd_unit redgres-access.service
    # The sockets first: a call would start their helper again.
    stop_systemd_unit redgres-copies.socket
    stop_systemd_unit redgres-copies.service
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
    # Root held its ports (ADR-038).
    stop_systemd_unit redgres-ports.service
    for unit in redgres-console.socket redgres-pgadmin.socket redgres-redisinsight.socket redgres-setup.socket; do
      stop_systemd_unit "${unit}"
    done
    # Only redgres.service wrote to this journal.
    systemctl stop systemd-journald@redgres.socket systemd-journald-varlink@redgres.socket systemd-journald@redgres.service 2>/dev/null || true
    stop_systemd_unit redgres-bootstrap-ufw-remove.path
    stop_systemd_unit redgres-bootstrap-ufw-remove.service
    if [[ "${REMOVE_DOMAIN_RUNTIME}" -eq 1 ]]; then
      stop_systemd_unit cloudflared-redgres.service
      stop_systemd_unit cloudflared-redgres.path
      stop_systemd_unit cloudflared-redgres-restart.service
      stop_systemd_unit redgres-tls-issue.timer
      stop_systemd_unit redgres-tls-issue.path
      stop_systemd_unit redgres-tls-issue.service
    fi
  fi
  if ! remove_bootstrap_firewall; then
    redgres_uninstall_note "A firewall rule for port 8989 is still there. Look at: $(redgres_uninstall_firewall_command)"
    rc=1
  fi
  if [[ "${APP_ONLY}" -eq 0 ]] && ! remove_database_firewall_rules; then
    redgres_uninstall_note "A firewall rule for PostgreSQL is still there. Look at: $(redgres_uninstall_firewall_command)"
    rc=1
  fi
  return "${rc}"
}

step_containers() {
  local compose containers images volumes networks guest
  command -v docker >/dev/null 2>&1 || return 0
  images="$(redgres_docker_images || true)"
  # The containers first, and each with its unnamed volumes: compose would leave those of the
  # containers in the other file, and then nobody could tell any more whose they were.
  # shellcheck disable=SC2086 # these are lists of IDs
  {
    containers="$(redgres_docker_containers || true)"
    if [[ -n "${containers}" ]]; then
      docker stop ${containers} >/dev/null 2>&1 || true
      docker rm -f -v ${containers} >/dev/null 2>&1 || true
    fi
    # Docker keeps a network that a container is in.
    while IFS= read -r guest; do
      docker network disconnect -f redgres "${guest}" >/dev/null 2>&1 </dev/null || true
    done < <(redgres_uninstall_redis_guests)
    for compose in redis-compose.yml expert-tools-compose.yml; do
      [[ ! -f "${ETC_ROOT}/${compose}" ]] ||
        docker compose -f "${ETC_ROOT}/${compose}" down --volumes 2>/dev/null || true
    done
    [[ -z "${images}" ]] || docker rmi ${images} >/dev/null 2>&1 || true
    volumes="$(redgres_docker_volumes || true)"
    [[ -z "${volumes}" ]] || docker volume rm -f ${volumes} 2>/dev/null || true
    networks="$(redgres_docker_networks || true)"
    [[ -z "${networks}" ]] || docker network rm ${networks} 2>/dev/null || true
  }
  containers="$(redgres_docker_containers || true)"
  # Docker cannot remove one whose files a power cut took. It goes with Docker and its folder.
  [[ -n "${containers}" && "${UNINSTALL_DOCKER}" != remove ]] || return 0
  redgres_uninstall_note 'A container of Redgres could not be removed. Look at: docker ps -a'
  return 1
}

step_postgresql() {
  redgres_uninstall_repair_dpkg
  purge_postgresql
  # One retry after repair when a prior interrupted dpkg blocked the first purge.
  if grep -q '^postgresql' < <(redgres_uninstall_pending_packages 2>/dev/null); then
    redgres_uninstall_repair_dpkg
    purge_postgresql
  fi
  [[ "${UNINSTALL_DROP_FAILED}" -eq 0 ]] || return 1
  # Final leftover wipe only when postgresql packages are actually gone.
  if [[ "${UNINSTALL_PURGE_POSTGRES}" -eq 1 ]]; then
    if redgres_uninstall_postgres_packages_present && grep -q '^postgresql' < <(redgres_uninstall_pending_packages); then
      return 1
    fi
    redgres_uninstall_remove_postgres_leftovers
  fi
}

step_programs() {
  local left failed
  redgres_uninstall_enter_safe_cwd || true
  purge_redis_native
  purge_pgbouncer
  purge_cloudflared_package
  left="$(redgres_uninstall_pending_packages 2>/dev/null || true)"
  if [[ -n "${left}" ]]; then
    redgres_uninstall_repair_dpkg
    purge_redis_native
    purge_pgbouncer
    purge_cloudflared_package
  fi
  # Again, because something can have changed since the question.
  redgres_uninstall_plan_docker
  redgres_uninstall_plan_packages
  if [[ "${UNINSTALL_DOCKER}" == remove && " ${UNINSTALL_PACKAGES[*]-} " =~ \ (docker(\.io|-ce)|containerd(\.io)?)\  ]]; then
    # For a run that is cut off: without Docker nobody could tell later whose data this is.
    (umask 077 && : >"${STATE_ROOT}/docker-goes")
    # When it never ran, somebody else turned forwarding on.
    redgres_uninstall_docker_never_ran || redgres_uninstall_stop_docker
  elif [[ "${UNINSTALL_DOCKER}" != remove ]]; then
    rm -f "${STATE_ROOT}/docker-goes"
  fi
  redgres_uninstall_keep_list
  failed="${UNINSTALL_UNCLEAR}"
  if [[ "${#UNINSTALL_PACKAGES[@]}" -gt 0 ]]; then
    redgres_uninstall_remove_exactly "${UNINSTALL_PACKAGES[@]}" || failed=1
  fi
  redgres_uninstall_shorten_list "${failed}"
  redgres_uninstall_clean_after_packages
  left="$(redgres_uninstall_pending_packages 2>/dev/null || true)"
  if [[ -z "${left}" && "${#UNINSTALL_PACKAGES[@]}" -gt 0 ]]; then
    left="$(redgres_uninstall_installed_names | grep -Fx -f <(printf '%s\n' "${UNINSTALL_PACKAGES[@]}") || true)"
  fi
  # What Docker needs is a part of Docker.
  if [[ "${#UNINSTALL_NEEDED[@]}" -gt 0 && "${UNINSTALL_DOCKER}" == @(remove|none) ]]; then
    UNINSTALL_STAYS+=("$(redgres_uninstall_count "${#UNINSTALL_NEEDED[@]}" package)$([[ "${UNINSTALL_UNCLEAR}" -eq 0 ]] && printf ' that something else needs now' || printf ', because it is not clear what needs them') ($(redgres_uninstall_name_some 60 "${UNINSTALL_NEEDED[@]}"))")
  fi
  [[ -n "${left}" ]] || return 0
  UNINSTALL_LEFT_PACKAGES="${left//$'\n'/ }"
  redgres_uninstall_note "some packages are still installed: ${UNINSTALL_LEFT_PACKAGES}"
  return 1
}

# The swap file of a server with little memory (ADR-036). It goes when the databases are gone,
# because then the memory is free. The unit goes first: whatever happens to the file now, after
# the next restart nobody uses it.
step_swap() {
  local file used free
  systemctl disable "${SWAP_UNIT##*/}" 2>/dev/null || true
  rm -f "${SWAP_UNIT}"
  systemctl daemon-reload 2>/dev/null || true
  file="$(readlink -f -- "${SWAP_FILE}")" || file="${SWAP_FILE}"
  used="$(awk -v file="${file}" '$1 == file { print $4 }' /proc/swaps 2>/dev/null)" || used=''
  if [[ -n "${used}" ]]; then
    # What is in it goes back into the memory. When that does not fit, the server slows down for
    # nothing, because Linux ends swapoff before it is done.
    free="$(awk '/^MemAvailable:/ { print $2 }' /proc/meminfo)"
    printf 'swap in use: %s kB, memory available: %s kB\n' "${used}" "${free:-?}"
    if ((${free:-0} < used + 102400)) || ! timeout 300 swapoff "${file}"; then
      UNINSTALL_SWAP_LEFT=1
      UNINSTALL_STAYS+=("the swap file (what is in it does not fit into the memory now)")
      return 0
    fi
  fi
  rm -f "${SWAP_FILE}"
}

show_swap_left() {
  [[ "${UNINSTALL_SWAP_LEFT}" -eq 1 ]] || return 0
  redgres_uninstall_say 'After the next restart of this server the swap file is off. Then this deletes it:'
  redgres_uninstall_say_command "${UNINSTALL_SUDO}rm ${SWAP_FILE}"
}

step_files() {
  local checkout
  rm -f "${UNIT_PATH}" \
    /etc/systemd/system/redgres-bootstrap-ufw-remove.service \
    /etc/systemd/system/redgres-bootstrap-ufw-remove.path \
    /etc/systemd/system/redgres-access.path \
    /etc/systemd/system/redgres-access.timer \
    /etc/systemd/system/redgres-access.service \
    /etc/systemd/system/redgres-access-again.service \
    /etc/systemd/system/redgres-backup.service \
    /etc/systemd/system/redgres-backup-due.service \
    /etc/systemd/system/redgres-backup.timer \
    /etc/systemd/system/redgres-backup.path \
    /etc/systemd/system/redgres-restore.path \
    /etc/systemd/system/redgres-restore.service \
    /etc/systemd/system/redgres-copies.socket \
    /etc/systemd/system/redgres-copies.service \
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
    /etc/systemd/system/redgres-console.socket \
    /etc/systemd/system/redgres-pgadmin.socket \
    /etc/systemd/system/redgres-redisinsight.socket \
    /etc/systemd/system/redgres-setup.socket \
    /etc/systemd/system/redgres-ports.service \
    /etc/systemd/system/redgres-ports-idle@.service \
    /etc/systemd/journald@redgres.conf \
    "${LIBEXEC_ROOT}/bootstrap-ufw-remove.sh" \
    "${LIBEXEC_ROOT}/ports.sh" \
    2>/dev/null || true
  redgres_uninstall_remove_drop_in redgres.service
  if [[ "${REMOVE_DOMAIN_RUNTIME}" -eq 1 ]]; then
    rm -f /etc/systemd/system/cloudflared-redgres.service \
      /etc/systemd/system/cloudflared-redgres.path \
      /etc/systemd/system/cloudflared-redgres-restart.service \
      /etc/systemd/system/redgres-tls-issue.service \
      /etc/systemd/system/redgres-tls-issue.path \
      /etc/systemd/system/redgres-tls-issue.timer \
      2>/dev/null || true
    rm -rf "${LIBEXEC_ROOT}" 2>/dev/null || true
  fi
  if command -v systemctl >/dev/null 2>&1; then
    systemctl daemon-reload 2>/dev/null || true
    systemctl reset-failed 2>/dev/null || true
  fi

  redgres_uninstall_enter_safe_cwd || true
  rm -rf "${OPT_ROOT}" 2>/dev/null || true
  rm -f /usr/local/bin/redgres 2>/dev/null || true
  # What the job for updates found and did last. It means nothing without the job.
  rm -rf /var/lib/redgres-care "${VAR_ROOT}/server-care.request" 2>/dev/null || true
  # Also with kept state: a later install must not apply an old request again.
  rm -rf /var/lib/redgres-access "${VAR_ROOT}/postgres-access.request" 2>/dev/null || true
  rm -rf "${VAR_ROOT}"/{backup.request,restore.request,backup.stop} 2>/dev/null || true
  # Backups that came from a file. Only the console removes them after some days, and
  # an opened one holds the passwords of the projects.
  rm -rf "${VAR_ROOT}"/{incoming,opened} 2>/dev/null || true

  if [[ "${APP_ONLY}" -eq 1 ]]; then
    # The records of the installer stay for a full removal later.
    rm -f "${STATE_ROOT}"/upgrade.log{,.1} 2>/dev/null || true
    rmdir "${STATE_ROOT}" 2>/dev/null || true
    if [[ "${PURGE_CONFIG}" -eq 1 ]]; then
      redgres_uninstall_purge_config_dir "${ETC_ROOT}" "${FULL_STACK}" 2>/dev/null || true
    fi
    if [[ "${PURGE_STATE}" -eq 1 ]]; then
      redgres_uninstall_purge_state_dir "${VAR_ROOT}" "${FULL_STACK}" 2>/dev/null || true
      rm -rf /var/lib/redgres-tls /var/lib/redgres-release /var/lib/redgres-terminal /var/lib/redgres-backup 2>/dev/null || true
    fi
    remove_own_accounts
    return 0
  fi

  rm -rf "${ETC_ROOT}" "${VAR_ROOT}" /var/lib/redgres-tls /var/lib/redgres-release /var/lib/redgres-terminal /var/lib/redgres-backup 2>/dev/null || true
  rm -rf "${BACKUP_ROOT}" /var/log/redgres 2>/dev/null || true
  # What the installer wrote, and the folders it built in.
  rm -f /tmp/redgres-cmd.* 2>/dev/null || true
  rm -rf /tmp/redgres-dev.?????? /run/redgres-progress.?????? 2>/dev/null || true
  # The journal of redgres.service. Nothing would ever shorten it.
  rm -rf /var/log/journal/????????????????????????????????.redgres 2>/dev/null || true
  # When systemd last started each timer.
  rm -f /var/lib/systemd/timers/stamp-redgres-*.timer
  while IFS= read -r checkout || [[ -n "${checkout}" ]]; do
    [[ -n "${checkout}" ]] || continue
    rm -rf "${checkout}" 2>/dev/null || true
  done < <(redgres_uninstall_collect_git_checkouts)
  # The first certificate of the databases, which Debian has from a package.
  if [[ "${UNINSTALL_DROP_FAILED}" -eq 0 && -e /etc/pki/tls/private/ssl-cert-snakeoil.key ]] &&
    [[ " ${UNINSTALL_KEEP_CLUSTERS[*]-} " != *" ${UNINSTALL_OWNED_CLUSTER:-none} "* ]]; then
    rm -f /etc/pki/tls/private/ssl-cert-snakeoil.key /etc/pki/tls/private/ssl-cert-snakeoil.pem
    groupdel ssl-cert 2>/dev/null || true
  fi
  remove_own_accounts
  redgres_uninstall_remove_accounts
  redgres_uninstall_restore_name
  forget_records
}

remove_own_accounts() {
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
}

# The records go last, and only when everything else is gone: a second run needs them to know
# what is ours. The ones of the installer stay as they are; an older install gets one for its
# own cluster, and only while that cluster still exists.
forget_records() {
  if [[ "${UNINSTALL_DROP_FAILED}" -eq 1 ]]; then
    if [[ ! -e "${STATE_ROOT}/manifest" && ! -L "${STATE_ROOT}/manifest" && -n "${UNINSTALL_OWNED_CLUSTER}" ]] &&
      grep -Fxq -- "${UNINSTALL_OWNED_CLUSTER}" <<<"$(redgres_uninstall_list_clusters)"; then
      install -d -m 0700 "${STATE_ROOT}"
      (umask 077; printf 'postgres_cluster=%s\n' "${UNINSTALL_OWNED_CLUSTER}" >"${STATE_ROOT}/manifest")
    fi
  elif [[ -z "${UNINSTALL_LEFT_PACKAGES}" ]]; then
    rm -rf "${STATE_ROOT}" 2>/dev/null || true
  fi
}

# ── The question ─────────────────────────────────────────────────────────────

confirm_uninstall() {
  local rows=('cancel|Cancel|') clone
  if [[ "${NOTHING_HERE}" -eq 1 ]]; then
    redgres_uninstall_say 'Redgres is not on this server. Only firewall rules with its mark can be left, and clones of its repository.'
    [[ ! -e "${SWAP_FILE}" ]] || redgres_uninstall_row 'Swap file' "${SWAP_FILE}"
    while IFS= read -r clone; do
      redgres_uninstall_row Clone "${clone}"
    done < <(redgres_uninstall_collect_git_checkouts | redgres_uninstall_plain)
    redgres_uninstall_say
    rows+=('everything|Remove what is left|')
  elif [[ "${APP_ONLY}" -eq 1 ]]; then
    redgres_uninstall_show_console
    rows+=('console|Remove the console|')
  else
    redgres_uninstall_show_everything
    rows+=('console|Only the console, keep the databases|' 'everything|Everything|you type the name of this server')
  fi
  UNINSTALL_CHOICE=cancel
  if [[ "${UI_OPEN}" -eq 1 ]]; then
    ui_select UNINSTALL_CHOICE 'Remove' cancel "${rows[@]}" || UNINSTALL_CHOICE=cancel
  elif [[ "${UNINSTALL_ENDED:-0}" -eq 0 ]]; then
    redgres_uninstall_choose_plain "${rows[@]}" || UNINSTALL_CHOICE=cancel
  fi
  [[ "${UNINSTALL_CHOICE}" != cancel ]] || exit 1
  if [[ "${UNINSTALL_CHOICE}" == everything && "${NOTHING_HERE}" -eq 0 ]] || [[ "${PURGE_STATE}" -eq 1 ]]; then
    if ! redgres_uninstall_ask_name "$(redgres_uninstall_server_name)"; then
      redgres_uninstall_say 'That is not the name of this server.'
      exit 1
    fi
  fi
  [[ "${UNINSTALL_CHOICE}" != console ]] || APP_ONLY=1
  redgres_uninstall_say
}

# Decides where the question goes. With -y only the drawing needs a terminal.
if [[ "${FORCE}" -eq 1 || "${LIST_ONLY}" -eq 1 ]]; then
  [[ ! -t 1 ]] || ui_open || true
elif ! ui_open; then
  if ! { exec {UNINSTALL_IN}</dev/tty; } 2>/dev/null || ! { exec {UNINSTALL_OUT}>/dev/tty; } 2>/dev/null; then
    UNINSTALL_OUT=2 UNINSTALL_STAGE=told
    redgres_uninstall_say 'Nothing was changed: there is no terminal to ask in.'
    redgres_uninstall_say 'To remove Redgres with its databases without a question, add -y:'
    redgres_uninstall_say_command "curl -fsSL ${REDGRES_UNINSTALL_URL} | ${UNINSTALL_SUDO}bash -s -- -y"
    redgres_uninstall_say 'To keep the databases, add -y --app-only. To see first what would go, add --list.'
    exit 1
  fi
fi
[[ "${UI_OPEN}" -eq 0 ]] || UNINSTALL_IN="${UI_IN}" UNINSTALL_OUT="${UI_OUT}"

NOTHING_HERE=0
if [[ "${APP_ONLY}" -eq 0 ]] && ! redgres_uninstall_local_footprint_present "${UNINSTALL_LOCAL_PATHS[@]}"; then
  NOTHING_HERE=1
fi
redgres_uninstall_title 'Remove Redgres' "$(redgres_uninstall_server_name) · $(redgres_uninstall_system_name)"
if [[ "${NOTHING_HERE}" -eq 0 && "${APP_ONLY}" -eq 0 ]]; then
  redgres_uninstall_spin 'Looking at this server'
  write_domain_snapshot
  redgres_uninstall_look 2>/dev/null
  redgres_uninstall_spin_end
fi
if [[ "${LIST_ONLY}" -eq 1 ]]; then
  UNINSTALL_STAGE=told
  if [[ "${NOTHING_HERE}" -eq 1 ]]; then
    redgres_uninstall_say 'Redgres is not on this server.'
  elif [[ "${APP_ONLY}" -eq 1 ]]; then
    redgres_uninstall_show_console
  else
    redgres_uninstall_show_everything
    if [[ "${#UNINSTALL_PACKAGES[@]}" -gt 0 ]]; then
      redgres_uninstall_say 'The packages that came with Redgres and that nothing else needs:'
      redgres_uninstall_say "${UNINSTALL_PACKAGES[*]}"
      redgres_uninstall_say
    fi
  fi
  redgres_uninstall_say 'This was only the list. Nothing was changed.'
  exit 0
fi
if [[ "${FORCE}" -ne 1 ]]; then
  UNINSTALL_ENDED=0
  ui_forget "${UNINSTALL_IN:-}" || UNINSTALL_ENDED=1
  confirm_uninstall
elif [[ "${APP_ONLY}" -eq 1 ]]; then
  redgres_uninstall_show_console
elif [[ "${NOTHING_HERE}" -eq 0 ]]; then
  redgres_uninstall_show_everything
fi

# From here on a lost connection does not stop the work halfway.
UNINSTALL_STAGE=removing
trap '' HUP
UNINSTALL_LOG="${UNINSTALL_TMP}/log"
(umask 077 && : >"${UNINSTALL_LOG}")
redgres_uninstall_enter_safe_cwd || true
redgres_uninstall_export_apt_env

already_removed_rc=0
redgres_uninstall_exit_if_already_removed "${APP_ONLY}" "${UNINSTALL_LOCAL_PATHS[@]}" >/dev/null || already_removed_rc=$?
case "${already_removed_rc}" in
  0) ;;
  10)
    UNINSTALL_AT='firewall rules'
    if ! remove_owned_bootstrap_firewall_rules || ! remove_database_firewall_rules; then
      UNINSTALL_STAGE=told
      redgres_uninstall_say "A firewall rule of Redgres could not be removed. Look at: $(redgres_uninstall_firewall_command)"
      exit 1
    fi
    redgres_uninstall_enter_safe_cwd || true
    while IFS= read -r checkout || [[ -n "${checkout}" ]]; do
      [[ -n "${checkout}" ]] || continue
      rm -rf "${checkout}" 2>/dev/null || true
    done < <(redgres_uninstall_collect_git_checkouts)
    # One that was still in use when everything else went.
    [[ ! -e "${SWAP_FILE}" && ! -e "${SWAP_UNIT}" ]] || step_swap >>"${UNINSTALL_LOG}" 2>&1
    UNINSTALL_STAGE='done'
    redgres_uninstall_say 'Redgres is not on this server. Firewall rules with its mark and clones of its repository are gone, too.'
    show_swap_left
    redgres_uninstall_say 'Without its settings nobody can tell what it had at Cloudflare. If it had a domain, look there yourself:'
    redgres_uninstall_rows 'DNS|https://dash.cloudflare.com/' \
      'Access|https://one.dash.cloudflare.com/access/applications' \
      'Tunnels|https://one.dash.cloudflare.com/networks/tunnels'
    exit 0
    ;;
  *) exit "${already_removed_rc}" ;;
esac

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

if [[ "${APP_ONLY}" -eq 1 ]]; then
  redgres_uninstall_step 'Console and its jobs stopped' step_services || true
  redgres_uninstall_step 'Files of the console' step_files || true
else
  if ! redgres_uninstall_step 'Console stopped' step_console_stopped; then
    UNINSTALL_STAGE=told
    redgres_uninstall_say 'A service of Redgres does not stop, so nothing was deleted. Restart the server, then run the same command again.'
    exit 1
  fi
  [[ -z "${UNINSTALL_DOMAIN}" ]] || redgres_uninstall_step 'Cloudflare and certificates' clean_domain || true
  REDGRES_UNINSTALL_QUIESCE_GUARD=0
  redgres_uninstall_step 'Services and firewall' step_services || true
  redgres_uninstall_step 'Redis and the other containers' step_containers || true
  redgres_uninstall_keep_list
  redgres_uninstall_step 'PostgreSQL' step_postgresql || true
  redgres_uninstall_step 'Programs' step_programs || true
  [[ ! -e "${SWAP_FILE}" && ! -e "${SWAP_UNIT}" ]] || redgres_uninstall_step 'Swap file' step_swap || true
  redgres_uninstall_step 'Files, accounts and settings' step_files || true
fi

# ── The end ──────────────────────────────────────────────────────────────────

show_what_stays() {
  local busy again='apt-get purge' unneeded_too='apt-get autoremove --purge' unneeded text
  text="$(redgres_uninstall_stays_text)"
  [[ -z "${text}" ]] || redgres_uninstall_row Stays "${text}"
  show_swap_left
  ! redgres_uninstall_is_rhel || { again='dnf remove' && unneeded_too='dnf autoremove'; }
  if [[ "${UNINSTALL_DOCKER}" == old ]]; then
    unneeded="$(redgres_uninstall_docker_packages)"
    redgres_uninstall_say "If nobody else needs Docker, this removes it. Read the lists before you agree:"
    redgres_uninstall_say_command "${UNINSTALL_SUDO}${again} ${unneeded//$'\n'/ }"
    redgres_uninstall_say_command "${UNINSTALL_SUDO}${unneeded_too}"
  elif [[ "${UNINSTALL_DOCKER}" == @(used|silent) ]]; then
    unneeded="$(redgres_uninstall_docker_packages)"
    redgres_uninstall_say 'When nobody needs Docker any more:'
    redgres_uninstall_say_command "${UNINSTALL_SUDO}${again} ${unneeded//$'\n'/ }"
    redgres_uninstall_say_command "${UNINSTALL_SUDO}${unneeded_too}"
  fi
  if command -v ss >/dev/null 2>&1; then
    busy="$(ss -tlnH 2>/dev/null | awk '{print $4}' | grep -oE ':(8790|8989|5432|6380|6432|5542|5052)$' | tr -d ':' | sort -un | tr '\n' ' ' || true)"
    if [[ -n "${busy}" && "${#UNINSTALL_KEEP_CLUSTERS[@]}" -eq 0 ]]; then
      redgres_uninstall_say "Something else still listens on: ${busy% } (to see what: ss -tlnp)"
    fi
  fi
}

show_console_end() {
  local -a rows=()
  local cluster port text
  redgres_uninstall_headline 'The console is gone' 'The console is gone.'
  redgres_uninstall_say 'The databases still run:'
  while IFS= read -r cluster; do
    [[ -n "${cluster}" ]] || continue
    port="$(redgres_uninstall_cluster_port "${cluster}")"
    text="127.0.0.1:${port}"
    ! redgres_uninstall_database_open || text="port ${port}, also for other computers"
    rows+=("PostgreSQL ${cluster%/main}|${port:+${text}}")
    [[ -n "${port}" ]] || rows[-1]+='does not run'
  done < <(redgres_uninstall_list_clusters)
  if command -v systemctl >/dev/null 2>&1; then
    ! systemctl is-active --quiet pgbouncer.service || rows+=('PgBouncer|127.0.0.1:6432')
    ! redgres_uninstall_container_runs redgres-redis || rows+=('Redis|127.0.0.1:6380')
    ! redgres_uninstall_container_runs redgres-pgadmin || rows+=('pgAdmin|127.0.0.1:5052')
    text='127.0.0.1:5542'
    ! grep -Fqs ':/run/redgres-door.js:ro' "${ETC_ROOT}/expert-tools-compose.yml" || text='only the console can open it'
    ! redgres_uninstall_container_runs redgres-redisinsight || rows+=("Redis Insight|${text}")
    ! systemctl is-active --quiet cloudflared-redgres.service || rows+=('Cloudflare|the tunnel runs; to stop it: systemctl disable --now cloudflared-redgres.service')
  fi
  redgres_uninstall_rows "${rows[@]+"${rows[@]}"}"
  redgres_uninstall_say
  text=''
  [[ ! -e "${ETC_ROOT}" ]] || text="${ETC_ROOT}"
  [[ ! -e "${VAR_ROOT}" ]] || text+="${text:+ and }${VAR_ROOT}"
  [[ -z "${text}" ]] || redgres_uninstall_say "Settings, saved passwords and backups are still in ${text}. No backup is made any more."
  if redgres_uninstall_database_open; then
    redgres_uninstall_say 'Other computers can still connect to PostgreSQL. How to close it by hand is in docs/OPERATIONS.md, "PostgreSQL for other computers".' "${UI_WARN:-}"
  fi
  redgres_uninstall_say 'To install the console again, with the same data:'
  redgres_uninstall_say_command "curl -fsSL ${REDGRES_UNINSTALL_URL%/*}/install.sh | ${UNINSTALL_SUDO}bash -s -- --app-only"
}

redgres_uninstall_say
if [[ "${#UNINSTALL_FAILED[@]}" -gt 0 ]]; then
  UNINSTALL_STAGE=failed
  if [[ "${#UNINSTALL_FAILED_CLUSTERS[@]}" -gt 0 ]]; then
    redgres_uninstall_say "PostgreSQL ${UNINSTALL_FAILED_CLUSTERS[*]} could not be deleted. Everything else of Redgres is gone."
  else
    redgres_uninstall_say 'Not everything could be removed.'
  fi
  redgres_uninstall_say 'The end of the log:'
  redgres_uninstall_show_log
  redgres_uninstall_say "All of it: ${UNINSTALL_LOG}"
  redgres_uninstall_say 'Run this script again to finish:'
  redgres_uninstall_say_command "${UNINSTALL_AGAIN}"
  [[ "${APP_ONLY}" -eq 1 ]] || show_cloudflare_followup
  exit 1
fi
UNINSTALL_STAGE='done'
if [[ "${APP_ONLY}" -eq 1 ]]; then
  show_console_end
else
  redgres_uninstall_headline 'Redgres is gone from this server' 'Redgres is gone from this server.'
  show_what_stays
  show_cloudflare_followup
fi
exit 0
