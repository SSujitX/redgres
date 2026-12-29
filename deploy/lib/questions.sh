#!/usr/bin/env bash
# The answers a fresh installation needs (ADR-022). They come from the options, then from
# the journal of an unfinished installation, then from the owner, or with --yes from what
# is recommended here. docs/COMPATIBILITY.md owns the versions and which one is the
# default. Needs common.sh, state.sh, ui.sh and progress.sh.
# The libraries share variables, which this check cannot see in one file.
# shellcheck disable=SC2034,SC2154
set -euo pipefail

is_pg_major() {
  case "$1" in
    17|18|19) return 0 ;;
    *) return 1 ;;
  esac
}

# 8.8 is for servers that have it and for whoever names it. No question offers it.
is_redis_series() {
  case "$1" in
    8.2|8.8|8.12) return 0 ;;
    *) return 1 ;;
  esac
}

# ARGS: 1 when nothing may be missing any more, 0 while there can still be an answer.
redgres_check_selection() {
  local complete="$1"
  case "${terminal_choice:-no}" in
    yes|no) ;;
    *) redgres_die "unsupported --terminal ${terminal_choice} (yes or no)" ;;
  esac
  case "${system_update:-no}" in
    yes|no) ;;
    *) redgres_die "unsupported --system-update ${system_update} (yes or no)" ;;
  esac

  case "${mode}" in
    existing-postgres|fresh-postgres) ;;
    '') redgres_die "--mode is required" ;;
    *) redgres_die "unsupported --mode ${mode}" ;;
  esac

  case "${redis_mode}" in
    existing|fresh) ;;
    '') redgres_die "--redis-mode is required" ;;
    *) redgres_die "unsupported --redis-mode ${redis_mode}" ;;
  esac

  case "${pgbouncer_mode}" in
    existing|fresh|disabled) ;;
    '') [[ "${complete}" -eq 0 ]] || redgres_die "--pgbouncer-mode is required" ;;
    *) redgres_die "unsupported --pgbouncer-mode ${pgbouncer_mode}" ;;
  esac

  if [[ "${mode}" == "fresh-postgres" ]]; then
    if [[ -n "${postgres_version}" ]]; then
      is_pg_major "${postgres_version}" || redgres_die "unsupported --postgres-version ${postgres_version}"
    elif [[ "${complete}" -eq 1 ]]; then
      redgres_die "--postgres-version is required for --mode fresh-postgres"
    fi
    [[ -z "${expect_postgres_major}" ]] || redgres_die "--expect-postgres-major is not valid with --mode fresh-postgres"
  else
    [[ -z "${postgres_version}" ]] || redgres_die "--postgres-version is not valid with --mode existing-postgres"
    if [[ -n "${expect_postgres_major}" ]]; then
      is_pg_major "${expect_postgres_major}" || redgres_die "unsupported --expect-postgres-major ${expect_postgres_major}"
    fi
  fi

  if [[ "${redis_mode}" == "fresh" ]]; then
    if [[ -n "${redis_version}" ]]; then
      is_redis_series "${redis_version}" || redgres_die "unsupported --redis-version ${redis_version}"
    elif [[ "${complete}" -eq 1 ]]; then
      redgres_die "--redis-version is required for --redis-mode fresh"
    fi
    [[ -z "${expect_redis_series}" ]] || redgres_die "--expect-redis-series is not valid with --redis-mode fresh"
  else
    [[ -z "${redis_version}" ]] || redgres_die "--redis-version is not valid with --redis-mode existing"
    if [[ -n "${expect_redis_series}" ]]; then
      is_redis_series "${expect_redis_series}" || redgres_die "unsupported --expect-redis-series ${expect_redis_series}"
    fi
  fi
}

# Whether the owner can be asked in this run.
redgres_may_ask() {
  [[ "${non_interactive:-1}" -ne 1 && "${assume_yes:-0}" -ne 1 && "${REDGRES_INSTALL_RESUME:-0}" -ne 1 ]]
}

# Where the options say nothing. A live installation makes new databases and nothing
# else, so that is no question any more.
redgres_assume_fresh() {
  [[ "${non_interactive}" -ne 1 || "${assume_yes}" -eq 1 ]] || return 0
  mode="${mode:-fresh-postgres}"
  redis_mode="${redis_mode:-fresh}"
}

redgres_recommended_answers() {
  [[ "${mode}" != fresh-postgres ]] || postgres_version="${postgres_version:-19}"
  [[ "${redis_mode}" != fresh ]] || redis_version="${redis_version:-8.12}"
  pgbouncer_mode="${pgbouncer_mode:-fresh}"
  terminal_choice="${terminal_choice:-no}"
  # A run that names every choice keeps its hands off the rest of the system.
  if [[ -z "${system_update:-}" ]]; then
    system_update=no
    [[ "${assume_yes:-0}" -ne 1 || "${REDGRES_INSTALL_RESUME:-0}" -eq 1 ]] || system_update=yes
  fi
}

# Prints what speaks against the Redis that an option names, or nothing. A run that goes
# on cannot choose again.
redgres_redis_warning() {
  [[ "${redis_mode} ${redis_version} ${REDGRES_INSTALL_RESUME:-0}" != 'fresh 8.8 0' ]] ||
    printf 'The makers of Redis end 8.8 on 29 January 2027. The better choice is 8.12 or 8.2.'
}

# Prints what a server with little memory is good for, or nothing. One that is sold with
# 2 GB shows some less. The sizes are in docs/DEPLOYMENT.md, section 8.
redgres_memory_warning() {
  local memory
  memory="$(/usr/bin/awk '/^MemTotal:/ { print int($2 / 1024) }' "${REDGRES_MEMINFO:-/proc/meminfo}")" || return 0
  [[ "${memory}" =~ ^[0-9]+$ ]] && ((memory < 1700 && ${REDGRES_INSTALL_RESUME:-0} != 1)) || return 0
  printf 'This server has %d MB of memory, which is enough to try Redgres. For websites take 2 GB at least, better 4 GB.' "${memory}"
}

# Below the title, before the first question.
redgres_show_warnings() {
  local text
  redgres_swap_plan || true
  for text in "$(redgres_memory_warning)" "${REDGRES_SWAP_SAYS}" "$(redgres_redis_warning)"; do
    [[ -n "${text}" ]] || continue
    redgres_to_log "${text}"
    if [[ "${UI_OPEN}" -eq 1 ]]; then
      redgres_paragraph "${text}"
      printf '\n' >&"${UI_OUT}"
    else
      printf '\n  %s\n' "${text}"
    fi
  done
}

redgres_need_terminal() {
  redgres_terminal_open || redgres_die 'There is no terminal to ask the questions in. Add --yes for the recommended answers, or --non-interactive and every option'
}

# ARGS: VARIABLE LABEL DEFAULT ROW... Asks only for what is still open.
redgres_choose() {
  [[ -z "${!1:-}" ]] || return 0
  redgres_need_terminal
  REDGRES_ASKED=1
  redgres_ui ui_select "$@" || redgres_die 'The terminal is gone, so the questions were not answered. Nothing was changed'
}

redgres_ask_selection() {
  local waiting note
  REDGRES_ASKED=0
  if [[ "${mode}" == fresh-postgres ]]; then
    redgres_choose postgres_version PostgreSQL 19 '19|19|recommended, the newest' '18|18|the one before it' \
      '17|17|with fixes until 2029'
  fi
  if [[ "${redis_mode}" == fresh ]]; then
    redgres_choose redis_version Redis 8.12 '8.12|8.12|recommended, the newest, end of support not set yet' \
      '8.2|8.2|with long support, until September 2030'
  fi
  redgres_choose pgbouncer_mode PgBouncer fresh 'fresh|Yes|recommended, shares connections among many clients' \
    'disabled|No|clients connect to PostgreSQL directly'
  if [[ "${dry_run:-0}" -ne 1 ]]; then
    redgres_choose terminal_choice Terminal no 'no|No|recommended, can be turned on later' \
      'yes|Yes|a root shell in the console, behind your password'
    waiting="${REDGRES_UPDATES:-0}"
    if [[ -z "${system_update:-}" && "${waiting}" -eq 0 ]]; then
      system_update=no
    fi
    note="${waiting} waiting"
    [[ "${REDGRES_UPDATES_SECURITY:-0}" -eq 0 ]] || note+=", ${REDGRES_UPDATES_SECURITY} for security"
    redgres_choose system_update 'System updates' yes "yes|Install first|recommended, ${note}" 'no|Not now|later, in the console'
  fi
}

# One line before anything is changed, for whoever answered a question.
redgres_ask_to_start() {
  local start=''
  [[ "${REDGRES_ASKED:-0}" -eq 1 ]] || return 0
  printf '\n' >&"${UI_OUT}"
  redgres_ui ui_select start 'Ready' install 'install|Install now|' 'cancel|Cancel|nothing is changed' ||
    redgres_die 'The terminal is gone. Nothing was changed'
  # The answer says nothing that has to stay.
  printf '\033[1A\033[J' >&"${UI_OUT}"
  if [[ "${start}" != install ]]; then
    redgres_ui ui_line 'Nothing was installed.'
    printf '\n' >&"${UI_OUT}"
    REDGRES_CANCELLED=1
    exit 1
  fi
}

# For ui_ask. An empty line is an answer, too.
redgres_address_will_do() {
  UI_CHECK_SAYS='One address, like 198.51.100.24, or an empty line.'
  [[ -z "$1" ]] || redgres_assert_bootstrap_allow_ip "$1"
}

# Only when no address was found. Prints it, or nothing.
redgres_ask_address() {
  local address=''
  redgres_paragraph 'The first page of the console opens for one address only, and this connection does not show yours. Type the public address of the computer you browse with, or leave it empty: then the page opens through SSH only.' >&2
  redgres_ui ui_ask address 'Your address' '' redgres_address_will_do >&2 || return 1
  printf '%s' "${address}"
}
