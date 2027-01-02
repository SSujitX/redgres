#!/usr/bin/env bash
# Which answers a run of the installer ends up with: from the options, from the journal of
# an unfinished installation, from the questions, or the recommended ones. The questions
# themselves, in a terminal, are in progress_test.py.
# The libraries share variables, which this check cannot see in one file.
# shellcheck disable=SC2034,SC2154
set -euo pipefail

repo="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
for lib in common ui progress state questions; do
  # shellcheck disable=SC1090
  source "${repo}/deploy/lib/${lib}.sh"
done

fail() { echo "FAIL: $*" >&2; exit 1; }

# ARGS: NAME SETTINGS EXPECTED. SETTINGS are assignments, and ANSWERS in it are what the
# owner chooses, one after the other; "-" takes what is marked, and "<" goes back.
check() {
  local name="$1" got
  got="$(
    exec 2>&1
    mode='' postgres_version='' expect_postgres_major='' redis_mode='' redis_version='' expect_redis_series=''
    pgbouncer_mode='' terminal_choice='' system_update='' dry_run=0 non_interactive=0 assume_yes=0
    REDGRES_INSTALL_RESUME=0 REDGRES_UPDATES=12 REDGRES_UPDATES_SECURITY=5 ANSWERS='' ASKED=''
    redgres_need_terminal() { :; }
    exec {UI_OUT}>/dev/null
    ui_select() {
      local variable="$1" label="$2" default="$3" answer="${ANSWERS%% *}" row known=''
      shift 3
      ASKED+="${ASKED:+,}${label}"
      ANSWERS="${ANSWERS#* }"
      if [[ "${answer}" == '<' ]]; then
        [[ "${UI_BACK}" -eq 1 ]] || { echo "nothing is before ${label}"; exit 1; }
        return 2
      fi
      [[ "${answer:--}" != - ]] || answer="${default}"
      for row in "$@"; do [[ "${row%%|*}" != "${answer}" ]] || known=1; done
      [[ -n "${known}" ]] || { echo "${answer} is no choice for ${label}"; exit 1; }
      printf -v "${variable}" '%s' "${answer}"
    }
    eval "$2"
    redgres_assume_fresh
    redgres_check_selection 0
    if redgres_may_ask; then
      redgres_ask_selection
    fi
    [[ "${non_interactive}" -eq 1 && "${assume_yes}" -ne 1 && "${dry_run}" -eq 1 ]] || redgres_recommended_answers
    redgres_check_selection 1
    echo "${mode} ${postgres_version:--} ${redis_mode} ${redis_version:--} ${pgbouncer_mode} terminal=${terminal_choice:--} update=${system_update:--} asked=${ASKED}"
  )" || true
  [[ "${got}" == "$3" ]] || fail "${name}: got '${got}', want '$3'"
  echo "ok - ${name}"
}

all='PostgreSQL,Redis,PgBouncer,Terminal,System updates'
check 'what is marked is what is recommended' '' "fresh-postgres 19 fresh 8.12 fresh terminal=no update=yes asked=${all}"
check 'the other choices' 'ANSWERS="17 8.2 disabled yes no"' "fresh-postgres 17 fresh 8.2 disabled terminal=yes update=no asked=${all}"
check 'the one before the newest PostgreSQL' 'ANSWERS="18 - - - -"' "fresh-postgres 18 fresh 8.12 fresh terminal=no update=yes asked=${all}"
check 'Redis 8.8 is in no question' 'ANSWERS="- 8.8"' '8.8 is no choice for Redis'
check 'going back keeps what was answered, and the mark is on it' 'ANSWERS="17 8.2 < < - - disabled - -"' \
  'fresh-postgres 17 fresh 8.2 disabled terminal=no update=yes asked=PostgreSQL,Redis,PgBouncer,Redis,PostgreSQL,Redis,PgBouncer,Terminal,System updates'
check 'another answer after going back' 'ANSWERS="17 < 18 - - - -"' \
  'fresh-postgres 18 fresh 8.12 fresh terminal=no update=yes asked=PostgreSQL,Redis,PostgreSQL,Redis,PgBouncer,Terminal,System updates'
check 'nothing is before the first question' 'ANSWERS="<"' 'nothing is before PostgreSQL'
check 'going back leaves out what an option answered' 'redis_version=8.2 ANSWERS="17 < 19 - - -"' \
  'fresh-postgres 19 fresh 8.2 fresh terminal=no update=yes asked=PostgreSQL,PgBouncer,PostgreSQL,PgBouncer,Terminal,System updates'
check 'an option answers its question' 'postgres_version=17 pgbouncer_mode=disabled system_update=no' \
  'fresh-postgres 17 fresh 8.12 disabled terminal=no update=no asked=Redis,Terminal'
check 'no question about updates when none wait' 'REDGRES_UPDATES=0' \
  'fresh-postgres 19 fresh 8.12 fresh terminal=no update=no asked=PostgreSQL,Redis,PgBouncer,Terminal'
check '--yes takes what is recommended' 'assume_yes=1' 'fresh-postgres 19 fresh 8.12 fresh terminal=no update=yes asked='
check '--yes with other options' 'assume_yes=1 redis_version=8.8 terminal_choice=yes system_update=no' \
  'fresh-postgres 19 fresh 8.8 fresh terminal=yes update=no asked='
check '--non-interactive leaves the system and the terminal alone' \
  'non_interactive=1 mode=fresh-postgres postgres_version=18 redis_mode=fresh redis_version=8.2 pgbouncer_mode=fresh' \
  'fresh-postgres 18 fresh 8.2 fresh terminal=no update=no asked='
check '--non-interactive updates the system when it is told to' \
  'non_interactive=1 mode=fresh-postgres postgres_version=18 redis_mode=fresh redis_version=8.2 pgbouncer_mode=fresh system_update=yes' \
  'fresh-postgres 18 fresh 8.2 fresh terminal=no update=yes asked='
check '--non-interactive says which option is missing' 'non_interactive=1 dry_run=1 mode=fresh-postgres redis_mode=fresh pgbouncer_mode=fresh' \
  '--postgres-version is required for --mode fresh-postgres'
check '--non-interactive does not guess the mode' 'non_interactive=1' '--mode is required'
check 'a run that goes on asks nothing and adds no updates' \
  'REDGRES_INSTALL_RESUME=1 assume_yes=1 mode=fresh-postgres postgres_version=17 redis_mode=fresh redis_version=8.8 pgbouncer_mode=disabled' \
  'fresh-postgres 17 fresh 8.8 disabled terminal=no update=no asked='
check 'a preview asks nothing about the terminal and the updates' 'dry_run=1; redgres_recommended_answers() { :; }' \
  'fresh-postgres 19 fresh 8.12 fresh terminal=- update=- asked=PostgreSQL,Redis,PgBouncer'
check 'a preview of an existing server asks only about PgBouncer' \
  'dry_run=1 mode=existing-postgres redis_mode=existing ANSWERS=disabled; redgres_recommended_answers() { :; }' \
  'existing-postgres - existing - disabled terminal=- update=- asked=PgBouncer'
for version in 16 20 1 9; do
  check "PostgreSQL ${version} is refused" "postgres_version=${version}" "unsupported --postgres-version ${version}"
done
for version in latest 8.10 8.1 8 8.12.2; do
  check "Redis ${version} is refused" "redis_version=${version}" "unsupported --redis-version ${version}"
done
check 'an unknown answer for the terminal is refused' 'terminal_choice=maybe' 'unsupported --terminal maybe (yes or no)'
check 'an unknown answer for the updates is refused' 'system_update=later' 'unsupported --system-update later (yes or no)'
check 'a version does not go with an existing PostgreSQL' 'dry_run=1 mode=existing-postgres postgres_version=18' \
  '--postgres-version is not valid with --mode existing-postgres'

# ARGS: NAME SETTINGS EXPECTED, which is empty when nothing is said
check_warning() {
  local got
  got="$(mode=fresh-postgres redis_mode=fresh redis_version='' REDGRES_INSTALL_RESUME=0; eval "$2"; redgres_redis_warning)"
  [[ "${got}" == "$3" ]] || fail "$1: got '${got}', want '$3'"
  echo "ok - $1"
}
check_warning 'what speaks against Redis 8.8 is said' 'redis_version=8.8' \
  'The makers of Redis end 8.8 on 29 January 2027. The better choice is 8.12 or 8.2.'
check_warning 'nothing is said about 8.12' 'redis_version=8.12' ''
check_warning 'nor about 8.2' 'redis_version=8.2' ''
check_warning 'nor before the question' '' ''
check_warning 'nor when the installation goes on, where it cannot be changed' 'redis_version=8.8 REDGRES_INSTALL_RESUME=1' ''
check_warning 'nor about a Redis that is here' 'redis_mode=existing expect_redis_series=8.8' ''

# ARGS: NAME KB EXPECTED
check_memory() {
  local got
  got="$(REDGRES_INSTALL_RESUME="${4:-0}"; REDGRES_MEMINFO=/dev/stdin redgres_memory_warning <<<"MemTotal: $2 kB")"
  [[ "${got}" == "$3" ]] || fail "$1: got '${got}', want '$3'"
  echo "ok - $1"
}
check_memory 'a server with 1 GB is told what it is good for' 985088 \
  'This server has 962 MB of memory, which is enough to try Redgres. For websites take 2 GB at least, better 4 GB.'
check_memory 'one with 2 GB is not, although it shows some less' 1850000 ''
check_memory 'nor one with 4 GB' 4005000 ''
check_memory 'nor an installation that goes on' 985088 '' 1

echo 'interactive logic passed'
