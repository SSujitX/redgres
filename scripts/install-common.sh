# shellcheck shell=bash disable=SC2034 # the script around it uses the rest
# What install.sh (releases) and install-dev.sh (unreleased code) share: the options, the
# checks of the server, the screen, downloads, and the start of the installer that every
# archive carries (ADR-022). Both run through curl | bash, so each has a copy.
# Edit here, then run ./scripts/sync-install-summary-embed.sh
#
# Only functions and fixed values: nothing may happen before the whole script has arrived.
# Needs scripts/install-summary.sh and deploy/lib/ui.sh. The script around it sets SCRIPT
# and SCRIPT_FILE and has redgres_usage and redgres_own_option.

REPO="SSujitX/redgres"
RAW="https://raw.githubusercontent.com/${REPO}/master"
API="https://api.github.com/repos/${REPO}"
OPT_ROOT="/opt/redgres"
ETC_ROOT="/etc/redgres"
UNIT_PATH="/etc/systemd/system/redgres.service"
JOURNAL="/var/lib/redgres-install/journal"
RELEASE_FOLDER="/var/lib/redgres-release"
VERSION_PATTERN='^(0|[1-9][0-9]{0,5})\.(0|[1-9][0-9]{0,5})\.(0|[1-9][0-9]{0,5})$'
# The same as in deploy/lib/platform.sh, which checks again.
REDGRES_SYSTEMS='Ubuntu 22.04, 24.04 or 26.04, Debian 12 or 13, or AlmaLinux 9 or 10'

WORKDIR='' WORKER='' UNIT='' HANDED_OVER=0 SCREEN=0 SYSTEM=''
# Programs that this script needs and did not find: some images of AlmaLinux have no tar.
LACKS=()
# 1 while the title is the last thing on the screen: it brought the empty line along.
TITLED=0

# --- messages ---

# ARGS: COLOUR LINE... On the error output, after the terminal is as it was.
redgres_say() {
  local colour="$1" off='' line brought
  shift
  # A package that this script brought along is a change.
  brought="$(redgres_packages here)"
  [[ -z "${brought}" ]] || set -- "${@//othing was changed/othing but ${brought// / and } was installed}"
  if [[ "${UI_OPEN}" -eq 1 ]]; then
    { printf '\r\033[J' >&"${UI_OUT}"; } 2>/dev/null || true
    ui_close
  fi
  if [[ -t 2 && -z "${NO_COLOR:-}" && "${TERM:-dumb}" != dumb ]]; then off=$'\033[0m'; else colour=''; fi
  {
    [[ "${TITLED}" -eq 1 && -t 1 ]] || printf '\n'
    printf '  %s%s%s\n' "${colour}" "$1" "${off}"
    for line in "${@:2}"; do printf '%s\n' "${line:+  ${line}}"; done
    printf '\n'
  } >&2 2>/dev/null || true
}

# For what went wrong, and for what is simply so. Both end the script with 1.
die() {
  redgres_say $'\033[31m' "$@"
  exit 1
}
redgres_stop() {
  redgres_say $'\033[1m' "$@"
  exit 1
}
log() { printf '%b\n' "$*"; }

# A line that stays: on the screen, or in the plain output.
redgres_settled() {
  TITLED=0
  if [[ "${SCREEN}" -eq 1 ]]; then ui_answer "$1" "$2"; else printf '  %-18s%s\n' "$1" "$2"; fi
}
redgres_line() {
  TITLED=0
  if [[ "${SCREEN}" -eq 1 ]]; then ui_line "$1"; else printf '  %s\n' "$1"; fi
}

# 2026-12-24 is 24 Dec 2026.
redgres_day() {
  local -a months=(x Jan Feb Mar Apr May Jun Jul Aug Sep Oct Nov Dec)
  [[ "$1" =~ ^([0-9]{4})-([01][0-9])-([0-3][0-9])$ ]] || return 0
  printf '%d %s %s' "$((10#${BASH_REMATCH[3]}))" "${months[$((10#${BASH_REMATCH[2]}))]:-}" "${BASH_REMATCH[1]}"
}

# --- options ---

redgres_shared_usage() {
  cat <<'EOF'
  --yes, -y                 take the recommended answers, ask nothing
  --postgres 19|18|17       the version of PostgreSQL
  --redis 8.12|8.2          the version of Redis
  --pgbouncer yes|no        many programs share a few connections
  --terminal yes|no         a root shell in the console
  --system-update yes|no    first install the waiting updates of the system
  --verbose                 show all output instead of one screen
  --app-only                Redgres alone, for a server with its own databases
  --force                   with --app-only: replace the installed version
EOF
}

# ARGS: VARIABLE OPTION VALUE ALLOWED...
redgres_take() {
  local allowed
  for allowed in "${@:4}"; do
    if [[ "$3" == "${allowed}" ]]; then
      printf -v "$1" '%s' "$3"
      return 0
    fi
  done
  printf -v allowed ', %s' "${@:4}"
  allowed="${allowed#, }"
  die "$2 takes ${allowed%, *} or ${allowed##*, }." 'Nothing was changed.'
}

# Sets one variable for each option. WANTED is what --version or --commit names.
redgres_options() {
  YES=0 POSTGRES='' REDIS='' PGBOUNCER='' TERMINAL='' SYSTEM_UPDATE='' VERBOSE=0 APP_ONLY=0 FORCE=0 WANTED=''
  local taken
  [[ "${REDGRES_NONINTERACTIVE:-}" != 1 ]] || YES=1
  while (($# > 0)); do
    [[ "$1" != --?*=* ]] || set -- "${1%%=*}" "${1#*=}" "${@:2}"
    taken=2
    case "$1" in
      --postgres) redgres_take POSTGRES "$1" "${2:-}" 19 18 17 ;;
      # 8.8 still works, for whoever names it. The installer says what speaks against it.
      --redis) if [[ "${2:-}" == 8.8 ]]; then REDIS=8.8; else redgres_take REDIS "$1" "${2:-}" 8.12 8.2; fi ;;
      --pgbouncer) redgres_take PGBOUNCER "$1" "${2:-}" yes no ;;
      --terminal) redgres_take TERMINAL "$1" "${2:-}" yes no ;;
      --system-update) redgres_take SYSTEM_UPDATE "$1" "${2:-}" yes no ;;
      *)
        taken=1
        case "$1" in
          --yes | -y | --non-interactive) YES=1 ;;
          --verbose) VERBOSE=1 ;;
          --app-only) APP_ONLY=1 ;;
          # It has always meant the application, and nothing else.
          --force) FORCE=1 APP_ONLY=1 ;;
          --help | -h)
            redgres_usage
            exit 0
            ;;
          *)
            redgres_own_option "$@" ||
              die "${SCRIPT} does not know $(redgres_plain "$1")." "All options: curl -fsSL ${RAW}/${SCRIPT} | bash -s -- --help"
            ;;
        esac
        ;;
    esac
    shift "${taken}"
  done
  if [[ "${APP_ONLY}" -eq 1 && -n "${POSTGRES}${REDIS}${PGBOUNCER}${TERMINAL}${SYSTEM_UPDATE}" ]]; then
    die '--app-only installs Redgres alone, so it takes no option for the rest.' 'Nothing was changed.'
  fi
}

# Prints "sudo ", or nothing in a root shell: a Debian may have no sudo.
redgres_sudo_word() {
  [[ "${EUID}" -eq 0 && -z "${SUDO_USER:-}" ]] || printf 'sudo '
}

# ARGS: SCRIPT OPTIONS... Prints the command that runs one of the public scripts.
redgres_public_command() {
  printf 'curl -fsSL %s/%s | %s%sbash' "${RAW}" "$1" "$(redgres_sudo_word)" "${ALLOW:-}"
  (($# == 1)) || printf ' -s --'
  (($# == 1)) || printf ' %q' "${@:2}"
}

# Prints the command that starts this script again. ARGS: what to add to the options.
redgres_command() {
  local ALLOW=''
  local -a words=()
  [[ ! "${REDGRES_BOOTSTRAP_ALLOW_FROM:-}" =~ ^[0-9A-Fa-f:.]+$ ]] || ALLOW="REDGRES_BOOTSTRAP_ALLOW_FROM=${REDGRES_BOOTSTRAP_ALLOW_FROM} "
  [[ "${APP_ONLY}" -eq 0 ]] || words+=(--app-only)
  [[ "${FORCE}" -eq 0 ]] || words+=(--force)
  [[ "${YES}" -eq 0 ]] || words+=(--yes)
  [[ -z "${WANTED}" ]] || words+=("${WANTED_OPTION}" "${WANTED}")
  [[ -z "${POSTGRES}" ]] || words+=(--postgres "${POSTGRES}")
  [[ -z "${REDIS}" ]] || words+=(--redis "${REDIS}")
  [[ -z "${PGBOUNCER}" ]] || words+=(--pgbouncer "${PGBOUNCER}")
  [[ -z "${TERMINAL}" ]] || words+=(--terminal "${TERMINAL}")
  [[ -z "${SYSTEM_UPDATE}" ]] || words+=(--system-update "${SYSTEM_UPDATE}")
  [[ "${VERBOSE}" -eq 0 ]] || words+=(--verbose)
  words+=("$@")
  if [[ -n "${SCRIPT_FILE}" && -f "${SCRIPT_FILE}" ]]; then
    printf '%s%sbash %q' "$(redgres_sudo_word)" "${ALLOW}" "$(readlink -f -- "${SCRIPT_FILE}")"
    ((${#words[@]} == 0)) || printf ' %q' "${words[@]}"
  else
    redgres_public_command "${SCRIPT}" "${words[@]}"
  fi
}

# --- the server ---

# ARGS: ID VERSION_ID CODENAME. Prints the name of a system Redgres installs on.
redgres_system_name() {
  case "$1 $2 $3" in
    'ubuntu 22.04 jammy' | 'ubuntu 24.04 noble' | 'ubuntu 26.04 resolute') printf 'Ubuntu %s' "$2" ;;
    'debian 12 bookworm' | 'debian 13 trixie') printf 'Debian %s' "$2" ;;
    'almalinux 9 ' | 'almalinux 9.'[0-9]*' ' | 'almalinux 10 ' | 'almalinux 10.'[0-9]*' ') printf 'AlmaLinux %s' "$2" ;;
    *) return 1 ;;
  esac
}

# What needs no change to find out. The application alone runs on other systems, too.
redgres_check_server() {
  local tool name
  [[ "${EUID}" -eq 0 ]] || die 'This needs root. Put sudo before bash:' '' "  $(redgres_command)"
  [[ "$(uname -m)" == x86_64 ]] || die "Redgres is built for amd64 (x86_64), and this server is $(uname -m)." 'Nothing was changed.'
  # shellcheck disable=SC1091
  if ! SYSTEM="$(. /etc/os-release && redgres_system_name "${ID:-}" "${VERSION_ID:-}" "${VERSION_CODENAME:-}")" 2>/dev/null; then
    # shellcheck disable=SC1091
    name="$(. /etc/os-release && printf '%s' "${PRETTY_NAME:-${ID:-}}")" 2>/dev/null || name=''
    [[ "${APP_ONLY}" -eq 1 ]] ||
      die "Redgres does not install on this system: $(redgres_plain "${name:-unknown}")." "It needs ${REDGRES_SYSTEMS}." 'Nothing was changed.'
  fi
  [[ -d /run/systemd/system ]] || die 'Redgres needs systemd, and this system runs without it.' 'Nothing was changed.'
  for tool in curl tar sha256sum; do
    command -v "${tool}" >/dev/null || LACKS+=("${tool}")
  done
  ((${#LACKS[@]} > 0)) || return 0
  # redgres_bring_packages installs the rest later, right before it is needed: a server that is
  # refused until then stays as it is. But somebody has to agree, now or with --yes.
  [[ "${LACKS[0]}" != curl ]] || redgres_name_packages
  [[ "${YES}" -eq 1 ]] || { [[ "${TERM:-dumb}" != dumb ]] && : <>/dev/tty; } 2>/dev/null || redgres_name_packages
}

# ARGS: here|missing. Prints the packages of what LACKS names, those that are here by now or
# those that are still missing.
redgres_packages() {
  local program is names=''
  for program in "${LACKS[@]}"; do
    is=missing
    ! command -v "${program}" >/dev/null || is=here
    [[ "${is}" != "$1" ]] || names+="${names:+ }${program/sha256sum/coreutils}"
  done
  printf '%s' "${names}"
}

# ARGS: LINE... Ends with the command for what is missing, and these lines below it.
redgres_name_packages() {
  local names install='apt-get install -y'
  names="$(redgres_packages missing)"
  command -v apt-get >/dev/null || install='dnf install -y'
  (($# == 0)) || set -- '' "$@"
  die "This needs ${names}. Install it first:" '' "  ${install} ${names}" "$@"
}

# Installs what is missing. In a terminal somebody is asked, unless --yes is there.
redgres_bring_packages() {
  local names answer=yes WHY=''
  names="$(redgres_packages missing)"
  [[ -n "${names}" ]] || return 0
  if [[ "${YES}" -eq 1 ]]; then
    redgres_line "This server has no ${names// / and }, so it is installed first."
  else
    redgres_line "This server has no ${names// / and }, and Redgres needs it."
    ui_forget
    ui_select answer 'Install it' yes 'yes|Yes|from the packages of the system' 'no|No|nothing is changed' || exit 1
    [[ "${answer}" == yes ]] || redgres_name_packages 'Nothing was changed.'
  fi
  redgres_waiting "Installing ${names// / and }"
  # shellcheck disable=SC2086 # a name has no space
  redgres_add_packages ${names} || true
  redgres_waited
  [[ -z "$(redgres_packages missing)" ]] || redgres_name_packages ${WHY:+"This script tried it, and that did not work: ${WHY}"}
}

# The version of the application that is installed, or nothing.
redgres_installed_version() {
  local version
  [[ -x "${OPT_ROOT}/current/redgres" && -f "${ETC_ROOT}/redgres.env" && -f "${UNIT_PATH}" ]] || return 0
  version="$(head -c 64 "${OPT_ROOT}/current/VERSION" 2>/dev/null | tr -d '[:space:]' || true)"
  [[ "${version}" =~ ^[A-Za-z0-9._-]+$ ]] || version='of an unknown version'
  printf '%s' "${version}"
}

# ARGS: VERSION, as installed. Succeeds when it is a whole Redgres, with its databases.
redgres_is_complete() {
  [[ -n "$1" && ("${STATE}" == complete || -z "$(redgres_missing_connections "${ETC_ROOT}/redgres.env")") ]]
}

redgres_journal_value() {
  awk -v key="$1=" 'index($0, key) == 1 { value = substr($0, length(key) + 1) } END { print value }' "${JOURNAL}"
}

# The record that deploy/lib/state.sh keeps of an installation. Read only when nobody but
# root could have written it, as there. Sets STATE to none, complete or incomplete.
redgres_read_journal() {
  local path="${JOURNAL}" owner mode
  STATE=none
  [[ -e "${JOURNAL}" || -L "${JOURNAL}" ]] || return 0
  while :; do
    read -r owner mode < <(stat -c '%u %a' -- "${path}" 2>/dev/null) || owner=''
    [[ -n "${owner}" && ! -L "${path}" && ("${owner}" == 0 || "${owner}" == "${EUID}") && $((8#${mode} & 8#022)) -eq 0 ]] ||
      die "Somebody other than root could have changed ${path}." 'It is part of the record of an earlier installation. Look at it first.' 'Nothing was changed.'
    [[ "${path}" != / ]] || break
    path="${path%/*}"
    path="${path:-/}"
  done
  [[ -f "${JOURNAL}" ]] || die "${JOURNAL} is not a file. Nothing was changed."
  STATE=incomplete
  [[ "$(redgres_journal_value state)" != complete ]] || STATE=complete
}

# For a record without the release or the commit: it goes on only when that is named.
redgres_stop_unnamed() {
  redgres_stop 'An installation was stopped here, and its record does not say of what.' \
    "The command that it showed when it stopped goes on with it: it has ${WANTED_OPTION}." \
    'Or remove what is there, and start again:' '' "  $(redgres_public_command uninstall.sh)"
}

# In words, where the installation stopped.
redgres_stopped_at() {
  local stage
  stage="$(redgres_journal_value stage)"
  case "${stage}" in
    packages) stage='the packages' ;;
    redis) stage=Redis ;;
    postgres) stage=PostgreSQL ;;
    pgbouncer) stage=PgBouncer ;;
    firewall) stage='the firewall' ;;
    domain) stage='the tools for a domain' ;;
    application) stage='the application' ;;
    *) [[ "${stage}" =~ ^[a-z][a-z_-]{0,24}$ ]] || return 0 ;;
  esac
  printf ' that stopped at %s' "${stage//_/ }"
}

# Succeeds when the full installation would meet a PostgreSQL that is not its own, and sets
# FOUND. The installer itself looks closer; this one can name the way out.
redgres_find_postgres() {
  local path
  for path in /etc/postgresql/*/*/postgresql.conf /var/lib/postgresql/*/*/PG_VERSION /var/lib/pgsql/*/data/PG_VERSION /var/lib/pgsql/data/PG_VERSION; do
    if [[ -e "${path}" ]]; then
      FOUND="${path%/*}"
      return 0
    fi
  done
  (exec 3<>/dev/tcp/127.0.0.1/5432) 2>/dev/null || return 1
  FOUND='port 5432 answers'
}

redgres_refuse_postgres() {
  redgres_find_postgres || return 0
  redgres_stop "This server has a PostgreSQL already (${FOUND})." \
    'The full installation brings its own and never takes over another.' 'Nothing was changed.' '' \
    'To install Redgres alone and connect it to your databases:' '' \
    "  $(redgres_public_command "${SCRIPT}" --app-only)"
}

# ARGS: VERSION, as installed. What is neither a new server nor a whole Redgres has another
# way than the full installation.
redgres_refuse_the_rest() {
  if [[ "${STATE}" == complete ]]; then
    redgres_stop 'The databases of Redgres are here, but the application is not.' 'To bring it back:' '' \
      "  $(redgres_public_command "${SCRIPT}" --app-only)" '' 'Nothing was changed.'
  elif [[ -n "$1" ]] && redgres_find_postgres; then
    # The application alone, not connected yet, next to a PostgreSQL that it can have.
    redgres_print_missing_connections "$1" "${ETC_ROOT}/redgres.env"
    exit 1
  fi
  redgres_refuse_postgres
}

# --- the screen ---

redgres_stopped() {
  trap '' HUP INT TERM
  [[ "${HANDED_OVER}" -eq 1 ]] || redgres_say '' 'Stopped. Nothing was changed.'
  exit "$1"
}

redgres_leave() {
  local rc="$?"
  trap '' HUP INT TERM
  trap - EXIT
  if [[ -n "${WORKER}" ]]; then
    { kill "${WORKER}" && wait "${WORKER}"; } 2>/dev/null || true
  fi
  [[ -z "${UNIT}" ]] || systemctl stop "${UNIT}" >/dev/null 2>&1 || true
  ui_close || true
  if [[ -n "${WORKDIR}" ]]; then
    cd / || true
    redgres_remove_release_workdir "${WORKDIR}" || true
    # The folder around it, unless an update of an installed Redgres uses it.
    rmdir -- "${RELEASE_FOLDER}" 2>/dev/null || true
  fi
  exit "${rc}"
}

redgres_traps() {
  trap redgres_leave EXIT
  trap 'redgres_stopped 129' HUP
  trap 'redgres_stopped 130' INT
  trap 'redgres_stopped 143' TERM
}

# ARGS: 1 when there is something to ask, else 0. Without a terminal nothing is guessed.
redgres_open_screen() {
  redgres_traps
  # With --yes the output may go to a file, and then belongs there.
  if [[ "${YES}" -eq 0 || -t 1 ]] && ui_open; then
    SCREEN=1
  elif [[ "$1" -eq 1 && "${YES}" -eq 0 ]]; then
    die 'There is no terminal to ask in. Add --yes to take the recommended answers:' '' "  $(redgres_command --yes)" '' 'Nothing was changed.'
  fi
}

redgres_title() {
  TITLED=1
  if [[ "${SCREEN}" -eq 1 ]]; then ui_title "$1" "$2"; else printf '\n  %s on %s\n\n' "$1" "$2"; fi
}

# The same for the whole installation, with the name in large letters.
redgres_banner() {
  [[ "${SCREEN}" -eq 1 ]] || { redgres_title Redgres "$1" && return 0; }
  TITLED=1
  ui_banner "$1"
}

# What the script waits for, until redgres_waited. Only on the screen.
redgres_waiting() {
  [[ "${SCREEN}" -eq 1 ]] || return 0
  ui_cut "$1${UI_DOTS}" "$((UI_COLS - 3))"
  printf '\033[?25l\r  %s%s%s\033[K' "${UI_DIM}" "${UI_CUT}" "${UI_OFF}" >&"${UI_OUT}"
}
redgres_waited() {
  [[ "${SCREEN}" -eq 0 ]] || printf '\r\033[K\033[?25h' >&"${UI_OUT}"
}

# --- downloads ---

redgres_new_workdir() {
  # Between the folder and its name in WORKDIR, a Ctrl+C would leave it behind.
  trap '' HUP INT TERM
  WORKDIR="$(redgres_new_release_workdir)"
  redgres_traps
}

CURL=(curl -fsSL --proto '=https' --retry 3 --retry-connrefused --retry-max-time 120 --connect-timeout 20 --speed-limit 1 --speed-time 60)

# ARGS: URL FILE. The headers stay in FILE.headers: they hold the size and the answer.
redgres_get() {
  "${CURL[@]}" -D "$2.headers" -o "$2" "$1" 2>/dev/null
}

redgres_header() {
  awk -v want="$1" '
    want == "status" && /^HTTP\// { value = $2 }
    want == "size" && tolower($1) == "content-length:" { value = $2 }
    END { print value + 0 }' "$2" 2>/dev/null || printf 0
}

redgres_megabytes() {
  printf '%d.%d MB' "$(($1 / 1000000))" "$(($1 % 1000000 / 100000))"
}

# ARGS: URL [HINT...]. Sets ANSWER to what the API of GitHub says. Fails when it does not
# know what was asked for. HINT is for when one address has asked too often.
redgres_ask_github() {
  local status rc=0
  redgres_waiting 'Asking GitHub'
  ANSWER="$(curl -fsSL --proto '=https' --retry 2 --retry-connrefused --retry-max-time 30 --connect-timeout 20 --max-time 60 \
    -H 'Accept: application/vnd.github+json' -w '\n%{http_code}' "$1" 2>/dev/null)" || rc="$?"
  redgres_waited
  status="${ANSWER##*$'\n'}"
  ANSWER="${ANSWER%$'\n'*}"
  case "${rc} ${status}" in
    0\ *) return 0 ;;
    '22 404' | '22 422') return 1 ;;
    '22 403' | '22 429') die 'GitHub limits how often one address may ask, and that is reached now.' "${@:2}" 'Nothing was changed.' ;;
    22\ *) die "GitHub answered with the error $(redgres_plain "${status}")." 'Nothing was changed. Try the same command again later.' ;;
  esac
  die "GitHub cannot be reached from this server (curl error ${rc})." 'Look at its network and its name servers, then run the same command again.' 'Nothing was changed.'
}

# ARGS: LABEL TEXT. A line that is written again and again, until redgres_waited.
redgres_progress() {
  ui_cut "$2" "$((UI_COLS - UI_LABEL_WIDTH - 3))"
  printf '\033[?25l\r  %s%-*s%s%s\033[K' "${UI_DIM}" "${UI_LABEL_WIDTH}" "$1" "${UI_OFF}" "${UI_CUT}" >&"${UI_OUT}"
}

# ARGS: LABEL PERCENT
redgres_bar() {
  local width=$((UI_COLS - UI_LABEL_WIDTH - 9)) full empty
  ((width <= 20)) || width=20
  printf -v full '%*s' "$(($2 * width / 100))" ''
  printf -v empty '%*s' "$((width - $2 * width / 100))" ''
  printf '\033[?25l\r  %s%-*s%s%s%s%s%s%s%s %3d%%\033[K' "${UI_DIM}" "${UI_LABEL_WIDTH}" "$1" "${UI_OFF}" \
    "${UI_ACCENT}" "${full// /${UI_FULL}}" "${UI_OFF}" "${UI_DIM}" "${empty// /${UI_EMPTY}}" "${UI_OFF}" "$2" >&"${UI_OUT}"
}

# ARGS: LABEL URL FILE. Like redgres_get, and shows how much has arrived: in percent, or in
# MB when the other side does not say how much there is.
redgres_get_shown() {
  local label="$1" url="$2" file="$3" percent=-1 now have size rc=0
  if [[ "${SCREEN}" -eq 0 ]]; then
    redgres_get "${url}" "${file}"
    return
  fi
  # Not through redgres_get: this is the process that redgres_leave has to end.
  "${CURL[@]}" -D "${file}.headers" -o "${file}" "${url}" 2>/dev/null &
  WORKER="$!"
  while kill -0 "${WORKER}" 2>/dev/null; do
    size="$(redgres_header size "${file}.headers")"
    have="$(stat -c %s -- "${file}" 2>/dev/null || printf 0)"
    now=0
    ((size == 0)) || now=$((have * 100 / size))
    if ((size == 0 && have > 0)); then
      redgres_progress "${label}" "$(redgres_megabytes "${have}")"
    elif ((now > percent)); then
      percent=$((now > 100 ? 100 : now))
      redgres_bar "${label}" "${percent}"
    fi
    sleep 0.1
  done
  wait "${WORKER}" || rc="$?"
  WORKER=''
  redgres_waited
  return "${rc}"
}

# ARGS: WHAT CURL_STATUS HEADERS
redgres_download_failed() {
  local status
  status="$(redgres_header status "$3")"
  if [[ "$2" -eq 22 && "${status}" -eq 404 ]]; then
    die "There is no $1 to download." "What there is: https://github.com/${REPO}/releases" 'Nothing was changed.'
  elif [[ "$2" -eq 22 ]]; then
    die "$1 could not be downloaded: the answer was error ${status}." 'Nothing was changed. Try the same command again later.'
  fi
  die "$1 could not be downloaded (curl error $2)." "Look at the network$([[ "$2" -ne 23 ]] || printf ' and the space on the disk') of this server," 'then run the same command again. Nothing was changed.'
}

# ARGS: ARCHIVE. Succeeds when SHA256SUMS next to it has exactly one line for it, and it fits.
redgres_archive_matches() {
  local expected actual name="${1##*/}"
  expected="$(awk -v name="${name}" 'length($0) == 66 + length(name) && substr($0, 65) == "  " name { print substr($0, 1, 64) }' "${1%/*}/SHA256SUMS")"
  actual="$(sha256sum <"$1")"
  [[ "${expected}" =~ ^[0-9a-f]{64}$ && "${expected}" == "${actual%% *}" ]]
}

# ARGS: ARCHIVE VERSION. Unpacks into WORKDIR/extract, for root alone to change.
redgres_unpack_archive() {
  local into="${WORKDIR}/extract" version
  mkdir -p -- "${into}"
  tar --no-same-owner -xzf "$1" -C "${into}" || die 'The archive could not be unpacked. Is the disk full? Nothing was changed.'
  chown -R root:root "${into}"
  chmod -R go-w "${into}"
  version="$(tr -d '\r\n' <"${into}/VERSION" 2>/dev/null || true)"
  [[ -f "${into}/redgres" && -x "${into}/redgres" && "${version}" == "$2" ]] ||
    die "The archive does not hold Redgres $2. Nothing was changed."
  # A link could lead what root writes later to another place. No archive of Redgres has one.
  [[ -z "$(find "${into}" ! -type f ! -type d -o -perm /6000)" ]] || die 'The archive holds more than files. Nothing was changed.'
}

# --- the installer inside the archive ---

# ARGS: COMMAND... Runs a program that asks and answers to signals itself. bash holds a signal
# back until the program in front of it ends, and sudo-rs sends one to this script alone: with
# the terminal closed, both would wait for ever. So the program runs beside the script, which
# passes the signal on. Its input is never the pipe that this script came through.
redgres_run_program() {
  local rc=0 last program signal=''
  trap 'signal=HUP' HUP
  trap 'signal=TERM' TERM
  # Ctrl+C reaches both.
  trap 'signal=INT' INT
  # A program beside a script would never see Ctrl+C otherwise.
  env --default-signal=INT,QUIT "$@" </dev/null &
  program="$!"
  while :; do
    last=0
    wait "${program}" || last="$?"
    # bash says -1 when the program ended in the moment the signal came: it told the status
    # already.
    [[ "${last}" -eq 127 || "${last}" -eq -1 ]] || rc="${last}"
    [[ -n "${signal}" ]] || break
    if [[ "${signal}" != INT ]]; then
      # Most send it to all, and then it knows already.
      sleep 1
      kill "-${signal}" "${program}" 2>/dev/null || true
    fi
    signal=''
  done
  redgres_traps
  return "${rc}"
}

# ARGS: VERSION ARCHIVE. Runs it with the answers that were given, and ends as it ends.
redgres_run_installer() {
  local installer="${WORKDIR}/extract/installer/install.sh" rc=0 old=0 again ignored='' refused
  local -a flags=()
  grep -q -e '--release-tarball' "${installer}" 2>/dev/null || die "Redgres $1 brings no installer that this script can start." 'Nothing was changed.'
  again="$(redgres_command)"
  # Up to 1.3.0 it asks its own questions, and stops at an option it does not know.
  grep -q -e '--system-update' "${installer}" || old=1
  if [[ "${old}" -eq 1 ]]; then
    # It wants the answers of an unfinished installation again, and with --non-interactive
    # all of them. Then these are the ones it recommends.
    if [[ "${STATE}" == incomplete ]]; then
      POSTGRES="${POSTGRES:-$(redgres_journal_value postgres_version)}"
      REDIS="${REDIS:-$(redgres_journal_value redis_version)}"
      case "$(redgres_journal_value pgbouncer_mode)" in
        fresh) PGBOUNCER="${PGBOUNCER:-yes}" ;;
        disabled) PGBOUNCER="${PGBOUNCER:-no}" ;;
      esac
    fi
    flags+=(--mode fresh-postgres --redis-mode fresh)
    if [[ "${YES}" -eq 1 ]]; then
      flags+=(--non-interactive)
      POSTGRES="${POSTGRES:-18}" REDIS="${REDIS:-8.2}" PGBOUNCER="${PGBOUNCER:-yes}"
      [[ "${TERMINAL}" != yes ]] || ignored='--terminal'
    fi
    [[ "${SYSTEM_UPDATE}" != yes ]] || ignored+="${ignored:+ and }--system-update"
    [[ -z "${ignored}" ]] || redgres_line "Redgres $1 does not know ${ignored}. It goes on without."
    [[ "${VERBOSE}" -eq 0 ]] || export REDGRES_INSTALL_VERBOSE=1
  else
    [[ "${YES}" -eq 0 ]] || flags+=(--yes)
    [[ -z "${TERMINAL}" ]] || flags+=(--terminal "${TERMINAL}")
    [[ -z "${SYSTEM_UPDATE}" ]] || flags+=(--system-update "${SYSTEM_UPDATE}")
    [[ "${VERBOSE}" -eq 0 ]] || flags+=(--verbose)
  fi
  refused="$(redgres_does_not_know "$1" "${POSTGRES}" "${REDIS}")"
  [[ -z "${refused}" ]] || die "${refused}" 'Nothing was changed.'
  [[ -z "${POSTGRES}" ]] || flags+=(--postgres-version "${POSTGRES}")
  [[ -z "${REDIS}" ]] || flags+=(--redis-version "${REDIS}")
  case "${PGBOUNCER}" in
    yes) flags+=(--pgbouncer-mode fresh) ;;
    no) flags+=(--pgbouncer-mode disabled) ;;
  esac

  # It opens the terminal itself.
  ui_close
  HANDED_OVER=1
  export REDGRES_INSTALL_AGAIN="${again}" REDGRES_INSTALL_TITLE_SHOWN=1
  redgres_run_program /bin/bash -p "${installer}" "${flags[@]}" --release-tarball "$2" || rc="$?"
  if [[ "${old}" -eq 1 && "${rc}" -ne 0 ]]; then
    redgres_read_journal
    # The command it names lies in the folder that goes away now.
    [[ "${STATE}" != incomplete ]] || redgres_say $'\033[1m' 'To continue, use this command instead of the one above:' '' "  ${again}"
  fi
  exit "${rc}"
}

# --- the application alone ---

# Sets ALLOWED to the address that may use port 8989. --yes asks for none. When it is not
# known, the port lets nobody in, and SSH is the way.
redgres_find_address() {
  if [[ "${YES}" -eq 1 ]]; then
    redgres_prompt_bootstrap_allow_ip() { return 1; }
  fi
  redgres_remember_bootstrap_source
  ALLOWED="${REDGRES_BOOTSTRAP_ALLOW_FROM:-127.0.0.1}"
}

# The settings of a new installation.
redgres_write_app_settings() {
  local origin
  origin="$(redgres_bootstrap_login_origin 8989)"
  cat >"${ETC_ROOT}/redgres.env.next" <<EOF
REDGRES_ENVIRONMENT=production
REDGRES_ADDRESS=127.0.0.1:8790
REDGRES_BOOTSTRAP_ADDRESS=0.0.0.0:8989
REDGRES_BASE_URL=${origin}
REDGRES_SQLITE_PATH=/var/lib/redgres/redgres.db
REDGRES_COOKIE_SECURE=false
REDGRES_BOOTSTRAP_ALLOW_FROM=${ALLOWED}
REDGRES_BOOTSTRAP_UFW_REMOVE_CMD=/usr/libexec/redgres/bootstrap-ufw-remove.sh
EOF
  redgres_domain_secret_env_defaults >>"${ETC_ROOT}/redgres.env.next"
  mv -fT "${ETC_ROOT}/redgres.env.next" "${ETC_ROOT}/redgres.env"
}

# ARGS: VERSION ARCHIVE CHANNEL. For a server that has its own databases.
redgres_install_application() {
  local version="$1" DEST MISSING ALLOWED='' service name healthz
  ui_close
  HANDED_OVER=1
  redgres_find_address
  DEST="${OPT_ROOT}/releases/${version}"
  mkdir -p "${ETC_ROOT}"
  redgres_ensure_app_identity
  redgres_public_adopt_legacy_vault_secret || die 'legacy vault migration requires root authorization before changing the current release (docs/CONFIGURATION.md)'
  mkdir -p "${DEST}"
  install -m 0755 "${WORKDIR}/extract/redgres" "${DEST}/redgres"
  install -m 0644 "${WORKDIR}/extract/VERSION" "${DEST}/VERSION"
  # As redgres_stage_release_dir in deploy/lib/release.sh: for a rollback, and for the update
  # from the console.
  rm -rf -- "${DEST}/installer"
  [[ ! -d "${WORKDIR}/extract/installer" ]] || cp -r -- "${WORKDIR}/extract/installer" "${DEST}/installer"
  [[ ! -x /usr/sbin/restorecon ]] || /usr/sbin/restorecon -RF "${DEST}" >/dev/null 2>&1 || true
  ln -sfn "${DEST}" "${OPT_ROOT}/current"

  [[ -f "${ETC_ROOT}/redgres.env" ]] || redgres_write_app_settings
  redgres_ensure_domain_secret_env "${ETC_ROOT}/redgres.env" || true
  chmod 0660 "${ETC_ROOT}/redgres.env"
  chown root:redgres "${ETC_ROOT}/redgres.env"

  redgres_write_app_unit "${OPT_ROOT}/current/redgres" "${UNIT_PATH}"
  redgres_install_bootstrap_firewall
  redgres_chown_app_state
  redgres_install_console_ports "${WORKDIR}/extract/installer" "${OPT_ROOT}/current/redgres" ||
    log '  Root does not hold the ports of the console, so another account of this server can take\n  them while it restarts. Run the same command with --force to try once more.'

  systemctl daemon-reload
  MISSING="$(redgres_missing_connections "${ETC_ROOT}/redgres.env")"
  if [[ -n "${MISSING}" ]]; then
    # It would only fail at every start.
    systemctl disable --now redgres.service >/dev/null 2>&1 || true
  else
    systemctl enable redgres.service >/dev/null
    systemctl restart redgres.service || true
  fi

  redgres_install_console_helpers "${WORKDIR}/extract/installer" ||
    log '  Not everything of the console was set up: backups, Terminal, Logs, Updates or database\n  access. Run the same command with --force to try once more.'

  if [[ -n "${MISSING}" ]]; then
    redgres_print_missing_connections "${version}" "${ETC_ROOT}/redgres.env"
    exit 1
  fi
  healthz="$(redgres_local_healthz)"
  redgres_wait_for_healthz "${healthz}" 30 ||
    die "Redgres ${version} is installed, but it does not answer." 'The reason: journalctl --namespace=+redgres -u redgres -n 20' \
      "Correct the setting it names in ${ETC_ROOT}/redgres.env, then:" 'systemctl restart redgres'
  # It runs also when it does not get into one of them.
  for service in postgres redis; do
    [[ "${service}" == redis ]] && name=Redis || name=PostgreSQL
    redgres_wait_for_healthz "${healthz}?service=${service}" 10 ||
      die "Redgres ${version} runs, but it does not get into ${name}." 'The reason: journalctl --namespace=+redgres -u redgres -n 20' \
        "Correct the setting in ${ETC_ROOT}/redgres.env, then:" 'systemctl restart redgres'
  done
  redgres_print_install_summary "${version}"
  exit 0
}

# ARGS: VERSION ARCHIVE CHANNEL. Replaces the application of an installed Redgres, and
# brings the old one back when the new one is not healthy.
redgres_replace_application() {
  ui_close
  HANDED_OVER=1
  redgres_apply_release_transaction "${WORKDIR}" "${2##*/}" 1 ||
    die 'This did not work, and the version from before is still there.' 'Correct the problem above and run the same command again.'
  redgres_print_install_summary "$1"
  exit 0
}
