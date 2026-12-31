#!/usr/bin/env bash
# The end of an installation: one link, and the few facts that somebody needs then
# (ADR-022). Everything else about this server is in the log. The link is as good as a
# password until the account exists: it goes through a pipe of root to the terminal, and
# never into the log, an argument, a file or an output that is no terminal.
# Needs common.sh, platform.sh, mutate.sh, app_install.sh, ui.sh and progress.sh.
# The libraries share variables, which this check cannot see in one file.
# shellcheck disable=SC2034,SC2154
set -euo pipefail

# --- the way to the console ---

# Sets REDGRES_WAY to public or ssh, REDGRES_ORIGIN to what the browser opens, and
# REDGRES_SERVER to the address for SSH.
redgres_console_way() {
  local base allowed
  # What the application was told, not a second guess that can differ. The web process can
  # write to that file, so only an address of the form that this installer writes counts.
  base="$(redgres_env_value REDGRES_BASE_URL)"
  [[ "${base}" =~ ^http://[0-9]{1,3}(\.[0-9]{1,3}){3}:8989$ ]] || base="$(redgres_bootstrap_base_url)"
  REDGRES_SERVER="${base#http://}"
  REDGRES_SERVER="${REDGRES_SERVER%:*}"
  allowed="$(redgres_env_value REDGRES_BOOTSTRAP_ALLOW_FROM)"
  REDGRES_WAY=public REDGRES_ORIGIN="${base}"
  # The setup address serves this server alone, or it has closed for good.
  if [[ "${allowed}" == 127.0.0.1 || "${REDGRES_SERVER}" == 127.0.0.1 ]] || ! redgres_port_used 8989; then
    REDGRES_WAY=ssh REDGRES_ORIGIN=http://127.0.0.1:8790
  fi
  [[ "${REDGRES_SERVER}" != 127.0.0.1 ]] || REDGRES_SERVER="$(redgres_ssh_server_ip || printf 'SERVER')"
}

# Many servers let nobody sign in as root. Then the way in is the name that sudo knows.
redgres_ssh_command() {
  local name="${SUDO_USER:-root}"
  [[ "${name}" =~ ^[a-z_][a-z0-9_-]{0,31}$ ]] || name=root
  printf 'ssh -L 8790:127.0.0.1:8790 %s@%s' "${name}" "${REDGRES_SERVER}"
}

# --- the link ---

# An older release does not know setup-link, and would start a web server instead of
# saying so. So its file is asked, not the program.
redgres_makes_setup_link() {
  grep -aq 'link-fifo' "$(redgres_finish_app_binary)"
}

# Whether the program knows the command for a file from another server.
redgres_restores_everything() {
  grep -aqF 'redgres restore [FILE]' "$(redgres_finish_app_binary)"
}

# Sets REDGRES_SETUP_LINK. The program writes the link once into a pipe that only root
# can open.
redgres_make_setup_link() {
  local bin fifo reader fd rc=0
  bin="$(redgres_finish_app_binary)"
  REDGRES_SETUP_LINK=''
  redgres_progress_dir
  fifo="${REDGRES_PROGRESS_DIR}/link"
  /usr/bin/rm -f -- "${fifo}"
  /usr/bin/mkfifo -m 600 "${fifo}" || return 1
  exec {fd}< <(exec /usr/bin/timeout 30 /usr/bin/cat "${fifo}")
  reader=$!
  redgres_run_quiet 'setup-link' "${bin}" setup-link --sqlite-path "${REDGRES_SQLITE_FILE:-/var/lib/redgres/redgres.db}" \
    --base-url "${REDGRES_ORIGIN}" --link-fifo "${fifo}" || rc=$?
  if [[ "${rc}" -eq 0 ]]; then
    IFS= read -r REDGRES_SETUP_LINK <&"${fd}" || true
  else
    kill "${reader}" 2>/dev/null || true
  fi
  exec {fd}<&-
  /usr/bin/rm -f -- "${fifo}"
  # It is shown on the terminal of root, so it has to be a link and nothing else.
  [[ "${REDGRES_SETUP_LINK#"${REDGRES_ORIGIN}/setup#"}" =~ ^[A-Za-z0-9_-]{20,200}$ && "${REDGRES_SETUP_LINK}" == "${REDGRES_ORIGIN}/setup#"* ]] || {
    REDGRES_SETUP_LINK=''
    return 1
  }
}

# How long the setup address stays open, or nothing when no time was set for it.
redgres_finish_limit() {
  redgres_bootstrap_limit "$(redgres_env_value REDGRES_BOOTSTRAP_TTL)" "$(redgres_env_value REDGRES_BOOTSTRAP_ALLOW_FROM)" "$(redgres_finish_app_binary)"
}

# "at 16:47 UTC, 30 minutes after the service started", and how else it closes with a
# program that knows ADR-024.
redgres_finish_closes() {
  local text
  text="$(redgres_bootstrap_closes "$1" "$(redgres_service_started_at)")"
  ! redgres_app_keeps_setup_address "$(redgres_finish_app_binary)" || text+=", or before that when $2"
  printf '%s' "${text}"
}

# When the link stops to work, in seconds: after 30 minutes, or when the setup address
# closes before that.
redgres_link_end() {
  local until started ttl
  until=$((EPOCHSECONDS + 1800))
  if [[ "${REDGRES_WAY}" == public ]]; then
    ttl="$(redgres_duration_seconds "$(redgres_finish_limit)")"
    started="$(redgres_service_started_at)"
    if ((ttl > 0)) && [[ -n "${started}" ]] && started="$(/usr/bin/date -d "${started}" +%s 2>/dev/null)"; then
      ((started + ttl >= until)) || until=$((started + ttl))
    fi
  fi
  printf '%s' "${until}"
}

redgres_link_until() {
  /usr/bin/date -d "@$(redgres_link_end)" '+%H:%M %Z'
}

# --- what is shown ---

# Finds where the end can be shown. Sets REDGRES_HAS_TERMINAL to 0 when that is no
# terminal: then there is no link, and no password.
redgres_finish_output() {
  REDGRES_HAS_TERMINAL=1
  if redgres_terminal_open; then
    REDGRES_SCREEN=live
    redgres_progress_dir
    redgres_ui ui_size
    return 0
  fi
  # A terminal that shows lines and nothing else, or none.
  UI_COLS=80
  UI_BOLD='' UI_DIM='' UI_OFF='' UI_ACCENT='' UI_GOOD='' UI_BAD='' UI_WARN='' UI_LINK='' UI_OK='+' UI_DOTS='...'
  { exec {UI_OUT}>/dev/tty; } 2>/dev/null && return 0
  exec {UI_OUT}>&1
  REDGRES_HAS_TERMINAL=0
}

redgres_finish_blank() {
  printf '\n' >&"${UI_OUT}"
}

# ARGS: TEXT. A command, an address: alone on its line, to be copied, never cut.
redgres_finish_copy() {
  printf '  %s%s%s\n' "${UI_BOLD}" "$1" "${UI_OFF}" >&"${UI_OUT}"
}

# The link for the account, so that nobody overlooks it. Nothing stands beside it: a border
# would be copied, too. ARGS: LINK
redgres_finish_link() {
  local rule head='CREATE YOUR ACCOUNT'
  if [[ "${UI_OPEN}" -ne 1 ]]; then
    redgres_paragraph 'Create your account:'
    redgres_finish_copy "$1"
    redgres_finish_blank
    return 0
  fi
  redgres_width
  printf -v rule '%*s' "${REDGRES_WIDTH}" ''
  rule="${rule// /${UI_RULE}}"
  printf '  %s%s%s %s%s%s %s%s%s\n\n' "${UI_ACCENT}" "${UI_RULE}${UI_RULE}" "${UI_OFF}" "${UI_BOLD}" "${head}" "${UI_OFF}" \
    "${UI_ACCENT}" "${rule:$((${#head} + 4))}" "${UI_OFF}" >&"${UI_OUT}"
  printf '  %s%s%s\n\n' "${UI_LINK}" "$1" "${UI_OFF}" >&"${UI_OUT}"
  printf '  %s%s%s\n' "${UI_ACCENT}" "${rule}" "${UI_OFF}" >&"${UI_OUT}"
}

redgres_finish_headline() {
  local name pad
  name="Redgres $(redgres_installed_app_version) is ready"
  redgres_width
  if [[ "${UI_OPEN}" -eq 1 ]] && ((${#name} + ${#1} + 12 <= REDGRES_WIDTH)); then
    ui_box_edge top
    ui_box_row "${name}" "${UI_BOLD}" "$1" "${UI_OK}" "${UI_GOOD}"
    ui_box_edge bottom
    redgres_finish_blank
    return 0
  fi
  pad=$((REDGRES_WIDTH - 2 - ${#name} - ${#1}))
  ((pad >= 2)) || pad=2
  printf '  %s%s%s %s%s%s%*s%s%s%s\n\n' "${UI_GOOD}" "${UI_OK}" "${UI_OFF}" "${UI_BOLD}" "${name}" "${UI_OFF}" \
    "${pad}" '' "${UI_DIM}" "$1" "${UI_OFF}" >&"${UI_OUT}"
}

# What is true of this server and changes what somebody does next. One line each, and
# most of the time none.
redgres_finish_warnings() {
  local from firewall state
  from="$(redgres_env_value REDGRES_BOOTSTRAP_ALLOW_FROM)"
  firewall="$(redgres_firewall_name)" state="$(redgres_ufw_on_off)"
  if [[ "${REDGRES_WAY}" == public ]]; then
    if [[ "${state}" == on && -z "${from}" ]]; then
      printf '%s\n' "${firewall} is on and was told no address to let in, so the link may not open. Then use the way through SSH."
    elif [[ "$(redgres_ufw_bootstrap_note)" == *OPEN* ]]; then
      printf '%s\n' "Port 8989 is open to everyone, because no address was given that may use it. It closes $(redgres_finish_closes "$(redgres_finish_limit)" "you sign in at your domain")."
    elif [[ "${from}" == *:* && "${from}" != *,* ]]; then
      printf '%s\n' "Your address is IPv6 (${from}) and the link is IPv4, so it may not open. Then use the way through SSH."
    fi
  fi
  ! redgres_restart_wanted ||
    printf '%s\n' 'The updates want a restart of the server. Do that later in the console, under Updates and clean-up.'
}

redgres_finish_ssh_first() {
  redgres_paragraph "$1"
  redgres_finish_copy "$(redgres_ssh_command)"
  redgres_finish_blank
}

redgres_finish_screen() {
  local time="$1" bin line from until=''
  bin="$(redgres_finish_app_binary)"
  redgres_ui redgres_finish_headline "${time}"
  if [[ "${REDGRES_WAY}" == ssh ]]; then
    redgres_finish_ssh_first 'The console opens through SSH only. Run this on your own computer and leave it open:'
  fi
  if [[ "${REDGRES_OWNER_KEPT}" -eq 1 ]]; then
    redgres_paragraph 'Your account was kept. Sign in:'
    redgres_finish_copy "${REDGRES_ORIGIN}"
  elif [[ -n "${REDGRES_SETUP_LINK}" ]]; then
    redgres_ui redgres_finish_link "${REDGRES_SETUP_LINK}"
    from="$(redgres_env_value REDGRES_BOOTSTRAP_ALLOW_FROM)"
    until="Open or copy this link. It works once, for $((($(redgres_link_end) - EPOCHSECONDS + 59) / 60)) minutes, until $(redgres_link_until)"
    [[ "${REDGRES_WAY}" == ssh || -z "${from}" ]] || until+=", from ${from}"
    redgres_paragraph "${until}."
  elif [[ -n "${REDGRES_FINISH_OWNER_PASSWORD}" && "${REDGRES_HAS_TERMINAL}" -eq 1 ]]; then
    # A release from before the link.
    redgres_paragraph 'Sign in:'
    redgres_finish_copy "${REDGRES_ORIGIN}"
    redgres_finish_blank
    redgres_fact 'User' 'admin'
    redgres_fact 'Password' "${REDGRES_FINISH_OWNER_PASSWORD}"
    redgres_paragraph 'It is shown only this once.'
  elif redgres_makes_setup_link; then
    redgres_paragraph 'This command shows the link that creates your account:'
    redgres_finish_copy "$(redgres_sudo)${bin} setup-link"
  else
    redgres_paragraph 'This command creates your account:'
    redgres_finish_copy "$(redgres_sudo)${bin} create-owner --generate --username admin --sqlite-path ${REDGRES_SQLITE_FILE:-/var/lib/redgres/redgres.db}"
  fi
  redgres_finish_blank
  [[ -z "${until}" ]] || redgres_fact 'Another link' "$(redgres_sudo)${bin} setup-link"
  [[ -z "${until}" ]] || ! redgres_restores_everything || redgres_fact 'From a backup' "$(redgres_sudo)${bin} restore FILE"
  if [[ "${REDGRES_WAY}" != ssh ]]; then
    redgres_fact 'Through SSH' "$(redgres_ssh_command)"
    if [[ -n "${until}" ]]; then
      redgres_fact '' 'then http://127.0.0.1:8790/setup# and the rest of the link'
    else
      redgres_fact '' 'then http://127.0.0.1:8790'
    fi
  fi
  redgres_fact 'Full log' "$(redgres_install_log)"
  while IFS= read -r line; do
    redgres_finish_blank
    redgres_paragraph "${line}" '    ' "${UI_WARN}!${UI_OFF}"
  done < <(redgres_finish_warnings 2>/dev/null)
  redgres_finish_blank
}

# For the log: what was installed, and where it listens. No secrets.
redgres_finish_facts() {
  local docker postgres pgbouncer="${pgbouncer_mode:-skipped}" item value limit closes='when the console is used over its domain'
  limit="$(redgres_finish_limit)"
  [[ -z "${limit}" ]] || closes="$(redgres_finish_closes "${limit}" "the console is used over its domain")"
  # The first of each list. Not with head: it leaves early, and where a broken pipe is
  # ignored, as below cloud-init, the shell complains about that.
  docker="$(redgres_docker_packages)"
  docker="$(redgres_pkg_version "${docker%%$'\n'*}")"
  postgres="$(redgres_postgres_packages "${postgres_version:-unknown}")"
  postgres="$(redgres_pkg_version "${postgres%%$'\n'*}")"
  if [[ "${REDGRES_DOCKER_ENGINE:-}" == 'preexisting' ]]; then
    docker="$(redgres_docker version --format '{{.Server.Version}}' 2>/dev/null || printf '%s' 'version unknown')  (already on this host; Redgres does not manage it)"
  fi
  if [[ "${pgbouncer}" == fresh ]]; then
    pgbouncer="$(redgres_pkg_version pgbouncer)  127.0.0.1:6432"
    [[ "${redgres_pgbouncer_listen:-}" == 1 ]] || pgbouncer="${pgbouncer%127*}(listen not configured)"
  fi
  while IFS='|' read -r item value; do
    printf '%-15s%s\n' "${item}" "${value}"
  done <<EOF
System|${REDGRES_OS_ID:-unknown} ${REDGRES_OS_VERSION_ID:-} (${REDGRES_OS_CODENAME:-})
Redgres|$(redgres_installed_app_version)  127.0.0.1:8790
First console|$1  $(redgres_ufw_bootstrap_note)
Closes|${closes}
PostgreSQL|${postgres}  127.0.0.1:5432
Redis|${redis_version:-?}  127.0.0.1:6380
PgBouncer|${pgbouncer}
pgAdmin|127.0.0.1:5052
Docker|${docker}
Firewall|$(redgres_firewall_name) $(redgres_ufw_on_off)
Public DB|$(redgres_database_open && printf 'open, as set in the console' || printf 'ports not opened')
Terminal|$(redgres_finish_terminal_line)
EOF
}

# --- the terminal of the console ---

# The owner chose it, and it opens with the password that is made in the browser. So this
# waits for the account. The program asks for the password itself, here and never in the
# web process (invariant 15).
redgres_finish_terminal() {
  local db="${REDGRES_SQLITE_FILE:-/var/lib/redgres/redgres.db}" stopped=0 until=$((EPOCHSECONDS + 1800)) try rc command
  local order="${REDGRES_RESTORE_ORDER_FILE:-/var/lib/redgres-backup/private/everything/order.json}"
  command="$(redgres_sudo)$(redgres_finish_app_binary) terminal on"
  [[ "${terminal_choice:-no}" == yes ]] && ! redgres_terminal_password_set || return 0
  if [[ "${UI_OPEN}" -ne 1 ]]; then
    redgres_paragraph 'The terminal of the console is off until you give it your password, once you have the account:'
    redgres_finish_copy "${command}"
    redgres_finish_blank
    return 0
  fi
  trap 'stopped=1' INT TERM HUP
  if ! redgres_owner_exists "${db}"; then
    redgres_paragraph 'The terminal of the console is turned on here once you have the account. Ctrl+C ends the waiting: everything stays, and it can be turned on later.'
    redgres_finish_blank
    redgres_wait_line 'Waiting for your account'
    while [[ "${stopped}" -eq 0 ]] && ((EPOCHSECONDS < until)); do
      /usr/bin/sleep 2 || true
      ! redgres_owner_exists "${db}" || break
      # A restore of everything was ordered in another window. It begins when this run has ended.
      [[ ! -e "${order}" ]] || break
    done
    redgres_screen_end 'done'
  fi
  ui_forget
  for try in 1 2 3; do
    [[ "${stopped}" -eq 0 ]] && redgres_owner_exists "${db}" || break
    [[ "${try}" -gt 1 ]] || redgres_paragraph 'The terminal of the console opens with the password of your account. Type it once more:'
    rc=0
    redgres_finish_terminal_on || rc=$?
    if [[ "${rc}" -eq 0 ]]; then
      redgres_ui ui_answer 'Terminal' 'On'
      redgres_finish_blank
      redgres_to_log 'The terminal of the console was turned on'
      redgres_live_install_traps
      return 0
    fi
  done
  redgres_paragraph 'The terminal stays off. This turns it on:'
  redgres_finish_copy "${command}"
  redgres_finish_blank
  redgres_live_install_traps
}

# For an account that this run has made, with a release from before the link. The password
# goes through a pipe from a builtin: never into an argument, the environment, a file or
# the log.
redgres_finish_turn_terminal_on() {
  local rc=0 out
  [[ "${terminal_choice:-no}" == yes && -n "${REDGRES_FINISH_OWNER_PASSWORD}" ]] || return 0
  redgres_progress_dir
  out="${REDGRES_PROGRESS_DIR}/terminal"
  printf '%s\n' "${REDGRES_FINISH_OWNER_PASSWORD}" | "$(redgres_finish_app_binary)" terminal on --password-stdin >"${out}" 2>&1 || rc=$?
  redgres_file_to_log "${out}"
  if [[ "${rc}" -eq 0 ]]; then
    redgres_paragraph 'The terminal is on, behind the same password.'
  else
    redgres_paragraph 'The terminal of the console could not be turned on. This tries it again:'
    redgres_finish_copy "$(redgres_sudo)$(redgres_finish_app_binary) terminal on"
  fi
  redgres_finish_blank
}

# The question stands where the other texts do, so it is written here and taken out of
# what the program writes. Its explanations go to the log.
redgres_finish_terminal_on() {
  local out="${REDGRES_PROGRESS_DIR}/terminal" rc=0
  printf '  Redgres password: ' >&"${UI_OUT}"
  # Behind a pipe this can be a background job of its terminal, as ui_stty says.
  if (trap '' TTOU && exec "$(redgres_finish_app_binary)" terminal on </dev/tty 2>&1 >"${out}") |
    /usr/bin/sed -u -e 's/^Redgres password: //' -e '/./s/^/  /' >&"${UI_OUT}"; then
    rc=0
  else
    rc="${PIPESTATUS[0]}"
  fi
  redgres_file_to_log "${out}"
  return "${rc}"
}

# --- all of it ---

redgres_finish() {
  local time to_stdout=1 line
  redgres_elapsed
  time="${REDGRES_TIME}"
  # Whether standard output is the terminal, which then has the whole end already.
  redgres_live && to_stdout=0
  redgres_screen_end 'done'
  [[ ! -t 1 ]] || to_stdout=0
  REDGRES_LOG_PREFIX=''
  redgres_finish_output
  [[ "${REDGRES_HAS_TERMINAL}" -eq 1 ]] || to_stdout=0

  redgres_console_way
  REDGRES_SETUP_LINK=''
  REDGRES_FINISH_OWNER_PASSWORD=''
  REDGRES_OWNER_KEPT=0
  if redgres_owner_exists "${REDGRES_SQLITE_FILE:-/var/lib/redgres/redgres.db}"; then
    REDGRES_OWNER_KEPT=1
  elif ! redgres_makes_setup_link; then
    # An older release has no link for the first account, so the account is made here.
    redgres_owner_bootstrap "$(redgres_finish_app_binary)"
  elif [[ "${REDGRES_HAS_TERMINAL}" -eq 1 ]]; then
    redgres_make_setup_link || redgres_log 'The link for the account could not be made. The command below tries it again'
  fi
  redgres_chown_app_state
  redgres_journal_set state complete

  redgres_to_log "Redgres $(redgres_installed_app_version) is ready after ${time}"
  # The screen with the steps is gone, so nothing else keeps a complaint off the terminal.
  while IFS= read -r line; do
    redgres_to_log "${line}"
  done < <(redgres_finish_facts "${REDGRES_ORIGIN}" 2>&1)
  while IFS= read -r line; do
    redgres_to_log "${line}"
  done < <(redgres_finish_warnings 2>&1)

  redgres_finish_screen "${time}"
  REDGRES_SETUP_LINK=''
  if [[ "${to_stdout}" -eq 1 ]]; then
    printf '\n  Redgres %s is ready. The link for the account is on the terminal.\n' "$(redgres_installed_app_version)"
  fi
  if [[ -n "${REDGRES_FINISH_OWNER_PASSWORD}" ]]; then
    redgres_finish_turn_terminal_on
    REDGRES_FINISH_OWNER_PASSWORD=''
  else
    redgres_finish_terminal
  fi
}
