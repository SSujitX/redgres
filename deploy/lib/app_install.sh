#!/usr/bin/env bash
# App-release + owner bootstrap + finish report for the live fresh install (OPS-005 Partial).
# Owner password is captured through a named pipe and printed once in the finish box
# on a TTY. It is never written to installer logs. Redis/Postgres secrets stay in files.
set -euo pipefail

# Domain wizard secret *paths* only. Files are created later by the UI/API
# (0600, never logged). Empty path disables token paste / apply.
redgres_domain_secret_env_defaults() {
  cat <<'EOF'
REDGRES_CLOUDFLARE_TOKEN_FILE=/var/lib/redgres/secrets/cloudflare-api-token
REDGRES_TUNNEL_TOKEN_FILE=/var/lib/redgres/secrets/cloudflared-tunnel-token
REDGRES_CLOUDFLARE_OAUTH_CLIENT_FILE=/var/lib/redgres/secrets/cloudflare-oauth-client.json
REDGRES_CLOUDFLARE_OAUTH_TOKEN_FILE=/var/lib/redgres/secrets/cloudflare-oauth-token.json
REDGRES_CERTBOT_DNS_TOKEN_FILE=/var/lib/redgres/secrets/certbot-dns.ini
EOF
  if redgres_tls_helper_installed; then
    redgres_tls_helper_env_lines
  fi
}

# Only the full-stack installer puts the root helper on a host. Without it the
# app must not queue requests that nothing will ever pick up.
redgres_tls_helper_env_lines() {
  cat <<'EOF'
REDGRES_TLS_ISSUE_REQUEST_FILE=/var/lib/redgres/tls-issue.request
REDGRES_TLS_ISSUE_RESULT_FILE=/var/lib/redgres-tls/issue.result
EOF
}

redgres_tls_helper_installed() {
  [[ -e "$(redgres_systemd_unit_dir)/redgres-tls-issue.path" ]]
}

# An older app-only install wrote the helper paths anyway. Removes only the exact
# lines Redgres wrote. Returns 0 when it changed the file.
redgres_drop_tls_helper_env() {
  local env_file="$1" tmp
  ! redgres_tls_helper_installed || return 1
  redgres_tls_helper_env_lines | grep -aFxqf - "${env_file}" || return 1
  tmp="$(/usr/bin/mktemp "${env_file}.XXXXXX")" || return 1
  redgres_tls_helper_env_lines | grep -aFxvf - "${env_file}" >"${tmp}" || true
  /usr/bin/chmod --reference="${env_file}" "${tmp}" 2>/dev/null || /usr/bin/chmod 600 "${tmp}"
  /usr/bin/chown --reference="${env_file}" "${tmp}" 2>/dev/null || true
  /usr/bin/mv -fT "${tmp}" "${env_file}"
}

# Append missing KEY=value lines from stdin. Never overwrite an existing key.
redgres_env_ensure_lines() {
  local env_file="$1"
  local line key added=0
  [[ -f "${env_file}" ]] || return 1
  if [[ -s "${env_file}" && "$(tail -c 1 "${env_file}" | wc -l)" -eq 0 ]]; then
    printf '\n' >>"${env_file}"
  fi
  while IFS= read -r line || [[ -n "${line}" ]]; do
    [[ -n "${line}" ]] || continue
    key="${line%%=*}"
    [[ -n "${key}" && "${key}" != "${line}" ]] || continue
    if grep -aqE "^${key}=" "${env_file}"; then
      continue
    fi
    printf '%s\n' "${line}" >>"${env_file}"
    added=1
  done
  [[ "${added}" -eq 1 ]]
}

redgres_migrate_tls_result_path() {
  local env_file="$1" tmp
  grep -aq '^REDGRES_TLS_ISSUE_RESULT_FILE=/var/lib/redgres/tls-issue.result$' "${env_file}" || return 1
  tmp="$(/usr/bin/mktemp "${env_file}.XXXXXX")" || return 1
  /usr/bin/awk '{
    if ($0 == "REDGRES_TLS_ISSUE_RESULT_FILE=/var/lib/redgres/tls-issue.result") {
      print "REDGRES_TLS_ISSUE_RESULT_FILE=/var/lib/redgres-tls/issue.result"
    } else {
      print
    }
  }' "${env_file}" >"${tmp}"
  /usr/bin/chmod --reference="${env_file}" "${tmp}" 2>/dev/null || /usr/bin/chmod 600 "${tmp}"
  /usr/bin/chown --reference="${env_file}" "${tmp}" 2>/dev/null || true
  /usr/bin/mv -fT "${tmp}" "${env_file}"
}

redgres_ensure_secrets_dir() {
  local dir="${REDGRES_SECRETS_DIR:-/var/lib/redgres/secrets}" account
  if [[ -L "${dir}" ]]; then
    printf '%s\n' "${dir} is a link, and Redgres does not make one. Nothing was changed there." >&2
    return 1
  fi
  /usr/bin/mkdir -p "${dir%/*}"
  account="$(redgres_folder_account "${dir%/*}")" || return 1
  # Not through a link, whatever stands there by now.
  /usr/bin/chown -h redgres:redgres "${dir}" 2>/dev/null || true
  # shellcheck disable=SC2016
  if ! redgres_run_as "${account}" /bin/bash -c '/usr/bin/mkdir -p -m 700 "$1" && /usr/bin/chmod 700 "$1"' redgres-secrets "${dir}" </dev/null; then
    printf '%s\n' "${dir} is not a folder that the user ${account} can use." >&2
    return 1
  fi
  if [[ "${account}" == root ]]; then
    /usr/bin/chown -h redgres:redgres "${dir}" 2>/dev/null || true
  fi
}

redgres_ensure_domain_secret_env() {
  local env_file="${1:-/etc/redgres/redgres.env}" changed=0
  redgres_ensure_secrets_dir || true
  [[ -f "${env_file}" ]] || return 1
  redgres_migrate_tls_result_path "${env_file}" && changed=1
  redgres_drop_tls_helper_env "${env_file}" && changed=1
  redgres_domain_secret_env_defaults | redgres_env_ensure_lines "${env_file}" && changed=1
  [[ "${changed}" -eq 1 ]]
}

redgres_pgbouncer_env_lines() {
  if [[ "${redgres_pgbouncer_listen:-}" == "1" ]]; then
    printf 'REDGRES_POSTGRES_POOLED_PORT=6432\n'
  fi
}

redgres_ensure_pgbouncer_env() {
  local env_file="${1:-/etc/redgres/redgres.env}"
  [[ -f "${env_file}" ]] || return 1
  if redgres_pgbouncer_env_lines | redgres_env_ensure_lines "${env_file}"; then
    return 0
  fi
  return 1
}

redgres_expert_tool_env_defaults() {
  cat <<'EOF'
REDGRES_PGADMIN_EMAIL=admin@redgres.com
REDGRES_PGADMIN_PASSWORD_FILE=/var/lib/redgres/secrets/pgadmin.pass
REDGRES_PGADMIN_MASTER_PASSWORD_FILE=/var/lib/redgres/secrets/pgadmin.master
REDGRES_TOOL_GATE_PGADMIN_LISTEN=127.0.0.1:5050
REDGRES_TOOL_GATE_PGADMIN_UPSTREAM=http://127.0.0.1:5052
REDGRES_TOOL_GATE_REDISINSIGHT_LISTEN=127.0.0.1:5540
REDGRES_TOOL_GATE_REDISINSIGHT_UPSTREAM=http://127.0.0.1:5542
EOF
}

redgres_ensure_expert_tool_env() {
  local env_file="${1:-/etc/redgres/redgres.env}"
  redgres_ensure_secrets_dir || true
  [[ -f "${env_file}" ]] || return 1
  if redgres_expert_tool_env_defaults | redgres_env_ensure_lines "${env_file}"; then
    return 0
  fi
  return 1
}

redgres_full_stack_env_lines() {
  cat <<EOF
REDGRES_POSTGRES_HOST=127.0.0.1
REDGRES_POSTGRES_PORT=5432
REDGRES_POSTGRES_DATABASE=postgres
REDGRES_POSTGRES_USER=redgres_admin
REDGRES_POSTGRES_PASSWORD_FILE=/etc/redgres/postgres.pass
REDGRES_POSTGRES_SSLMODE=require
REDGRES_POSTGRES_EXPECTED_MAJOR=${postgres_version}
REDGRES_REDIS_ADMIN_URL_FILE=/etc/redgres/redis.url
REDGRES_REDIS_EXPECTED_SERIES=${redis_version}
EOF
}

redgres_write_default_env() {
  local env_file="${REDGRES_ENV_FILE:-/etc/redgres/redgres.env}" base tmp added=0
  /usr/bin/getent group redgres >/dev/null || redgres_die 'redgres group is missing'
  redgres_ensure_secrets_dir || true
  if [[ -f "${env_file}" ]]; then
    # An app-only install wrote this file without the database settings.
    if redgres_full_stack_env_lines | redgres_env_ensure_lines "${env_file}"; then
      added=1
    fi
    if redgres_ensure_domain_secret_env "${env_file}"; then
      added=1
    fi
    # This run installs the TLS helper after the env file.
    if redgres_tls_helper_env_lines | redgres_env_ensure_lines "${env_file}"; then
      added=1
    fi
    if redgres_ensure_pgbouncer_env "${env_file}"; then
      added=1
    fi
    if redgres_ensure_expert_tool_env "${env_file}"; then
      added=1
    fi
    if [[ "${added}" -eq 1 ]]; then
      /usr/bin/chmod 660 "${env_file}"
      /usr/bin/chown root:redgres "${env_file}"
      redgres_log 'redgres.env missing keys appended'
    else
      redgres_log 'redgres.env already-correct'
    fi
    return 0
  fi
  /usr/bin/mkdir -p "$(/usr/bin/dirname "${env_file}")"
  redgres_remember_bootstrap_source
  base="$(redgres_bootstrap_base_url)"
  umask 077
  # Written aside and renamed: an interrupted install must not leave half a file.
  tmp="$(/usr/bin/mktemp "${env_file}.XXXXXX")" || redgres_die 'redgres.env could not be written'
  /usr/bin/cat >"${tmp}" <<EOF
REDGRES_ENVIRONMENT=production
REDGRES_ADDRESS=127.0.0.1:8790
REDGRES_BOOTSTRAP_ADDRESS=0.0.0.0:8989
REDGRES_BOOTSTRAP_ALLOW_FROM=${REDGRES_BOOTSTRAP_ALLOW_FROM:-${REDGRES_BOOTSTRAP_NOBODY:-}}
REDGRES_BASE_URL=${base}
REDGRES_SQLITE_PATH=/var/lib/redgres/redgres.db
REDGRES_COOKIE_SECURE=false
REDGRES_BOOTSTRAP_UFW_REMOVE_CMD=/usr/libexec/redgres/bootstrap-ufw-remove.sh
EOF
  redgres_full_stack_env_lines >>"${tmp}"
  redgres_domain_secret_env_defaults >>"${tmp}"
  redgres_tls_helper_env_lines | redgres_env_ensure_lines "${tmp}" || true
  redgres_pgbouncer_env_lines >>"${tmp}"
  redgres_expert_tool_env_defaults >>"${tmp}"
  /usr/bin/chmod 660 "${tmp}"
  /usr/bin/chown root:redgres "${tmp}"
  /usr/bin/mv -fT "${tmp}" "${env_file}"
  redgres_log 'default /etc/redgres/redgres.env written (bootstrap HTTP; CookieSecure false until domain TLS)'
}

redgres_fw_note() {
  redgres_log "$*"
}

redgres_assert_bootstrap_allow_ip() {
  local ip="$1"
  [[ -n "${ip}" ]] || return 1
  case "${ip}" in
    */*|*' '*|0.0.0.0|::|::1) return 1 ;;
  esac
  if [[ "${ip}" == *:* ]]; then
    [[ "${ip}" =~ ^[0-9a-fA-F:]+$ ]] || return 1
    return 0
  fi
  [[ "${ip}" =~ ^([0-9]{1,3}\.){3}[0-9]{1,3}$ ]] || return 1
  case "${ip}" in
    127.*) return 1 ;;
  esac
  return 0
}

redgres_ip_from_who_line() {
  local line="$1" host
  [[ -n "${line}" ]] || return 1
  case "${line}" in
    *'('*')') ;;
    *) return 1 ;;
  esac
  host="${line##*(}"
  host="${host%)}"
  host="${host#[}"
  host="${host%]}"
  redgres_assert_bootstrap_allow_ip "${host}" || return 1
  printf '%s' "${host}"
}

redgres_ssh_client_ip_from_environ_stream() {
  local key raw conn="" client=""
  while IFS= read -r -d '' key; do
    case "${key}" in
      SSH_CONNECTION=*)
        raw="${key#SSH_CONNECTION=}"
        conn="${raw%% *}"
        ;;
      SSH_CLIENT=*)
        raw="${key#SSH_CLIENT=}"
        client="${raw%% *}"
        ;;
    esac
  done
  if redgres_assert_bootstrap_allow_ip "${conn}"; then
    printf '%s' "${conn}"
    return 0
  fi
  if redgres_assert_bootstrap_allow_ip "${client}"; then
    printf '%s' "${client}"
    return 0
  fi
  return 1
}

redgres_proc_ppid() {
  local line pid=""
  [[ -r "$1" ]] || return 1
  while IFS= read -r line; do
    case "${line}" in
      PPid:*)
        pid="${line#PPid:}"
        pid="${pid#"${pid%%[![:space:]]*}"}"
        printf '%s' "${pid}"
        return 0
        ;;
    esac
  done <"$1"
  return 1
}

redgres_ssh_client_ip_from_ancestors() {
  local envf pid i found
  if [[ -n "${REDGRES_BOOTSTRAP_PROC_ENVIRON+x}" ]]; then
    envf="${REDGRES_BOOTSTRAP_PROC_ENVIRON}"
    [[ -n "${envf}" && -r "${envf}" ]] || return 1
    redgres_ssh_client_ip_from_environ_stream <"${envf}"
    return
  fi
  pid="${PPID:-}"
  i=0
  while [[ "${i}" -lt 8 && "${pid}" =~ ^[1-9][0-9]*$ ]]; do
    envf="/proc/${pid}/environ"
    if [[ -r "${envf}" ]]; then
      found="$(redgres_ssh_client_ip_from_environ_stream <"${envf}" || true)"
      if redgres_assert_bootstrap_allow_ip "${found}"; then
        printf '%s' "${found}"
        return 0
      fi
    fi
    pid="$(redgres_proc_ppid "/proc/${pid}/status" || true)"
    i=$((i + 1))
  done
  return 1
}

redgres_ssh_client_ip_from_who() {
  local line
  if [[ -n "${REDGRES_BOOTSTRAP_WHO_LINE+x}" ]]; then
    line="${REDGRES_BOOTSTRAP_WHO_LINE}"
  else
    line="$(who -m 2>/dev/null || true)"
    [[ -n "${line}" ]] || line="$(who am i 2>/dev/null || true)"
  fi
  redgres_ip_from_who_line "${line}"
}

redgres_bootstrap_allow_from() {
  local raw="${REDGRES_BOOTSTRAP_ALLOW_FROM:-}"
  if redgres_assert_bootstrap_allow_ip "${raw}"; then
    printf '%s' "${raw}"
    return 0
  fi
  raw=""
  if [[ -n "${SSH_CONNECTION:-}" ]]; then
    raw="${SSH_CONNECTION%% *}"
  fi
  if redgres_assert_bootstrap_allow_ip "${raw}"; then
    printf '%s' "${raw}"
    return 0
  fi
  raw=""
  if [[ -n "${SSH_CLIENT:-}" ]]; then
    raw="${SSH_CLIENT%% *}"
  fi
  if redgres_assert_bootstrap_allow_ip "${raw}"; then
    printf '%s' "${raw}"
    return 0
  fi
  raw="$(redgres_ssh_client_ip_from_ancestors || true)"
  if redgres_assert_bootstrap_allow_ip "${raw}"; then
    printf '%s' "${raw}"
    return 0
  fi
  raw="$(redgres_ssh_client_ip_from_who || true)"
  if redgres_assert_bootstrap_allow_ip "${raw}"; then
    printf '%s' "${raw}"
    return 0
  fi
  return 1
}

redgres_prompt_say() {
  if [[ -w /dev/tty ]]; then
    printf '%s\n' "$1" >/dev/tty
  else
    printf '%s\n' "$1" >&2
  fi
}

redgres_prompt_bootstrap_allow_ip() {
  local input="${REDGRES_BOOTSTRAP_ALLOW_TTY:-/dev/tty}" answer i
  [[ -r "${input}" ]] || return 1
  for i in 1 2 3; do
    redgres_prompt_say 'First-run console (port 8989) is limited to the public IP you enter.'
    redgres_prompt_say 'It closes after Domain & Network confirm. Leave blank three times to skip the limit.'
    if [[ -w /dev/tty ]]; then
      printf '%s' 'Public IP you will browse from: ' >/dev/tty
    else
      printf '%s' 'Public IP you will browse from: ' >&2
    fi
    IFS= read -r answer <"${input}" || return 1
    answer="${answer//[$' \t\r\n']/}"
    if redgres_assert_bootstrap_allow_ip "${answer}"; then
      printf '%s' "${answer}"
      return 0
    fi
    redgres_prompt_say 'That is not a single operator IP (no 0.0.0.0, no CIDR).'
  done
  return 1
}

redgres_resolve_bootstrap_allow_from() {
  local from
  from="$(redgres_bootstrap_allow_from || true)"
  if [[ -n "${from}" ]]; then
    printf '%s' "${from}"
    return 0
  fi
  from="$(redgres_prompt_bootstrap_allow_ip || true)"
  if redgres_assert_bootstrap_allow_ip "${from}"; then
    REDGRES_BOOTSTRAP_ALLOW_FROM="${from}"
    printf '%s' "${from}"
    return 0
  fi
  return 1
}

# Resolves the operator IP once, before anything is written, so the env file and
# UFW agree and the operator is asked at most once. Empty means unknown.
redgres_remember_bootstrap_source() {
  local requested="${REDGRES_BOOTSTRAP_ALLOW_FROM:-}" from
  [[ "${REDGRES_BOOTSTRAP_SOURCE_RESOLVED:-}" != "1" ]] || return 0
  REDGRES_BOOTSTRAP_NOBODY=''
  if [[ "${requested}" == 127.0.0.1 ]]; then
    # The owner said before that nobody comes in this way, or nobody could be named.
    from='' requested=''
    REDGRES_BOOTSTRAP_NOBODY=127.0.0.1
  elif from="$(redgres_bootstrap_allow_from)"; then
    :
  elif [[ "${assume_yes:-0}" -eq 1 || "${REDGRES_INSTALL_RESUME:-0}" -eq 1 ]]; then
    REDGRES_BOOTSTRAP_NOBODY=127.0.0.1
  elif [[ "${UI_OPEN:-0}" -eq 1 ]] && from="$(redgres_ask_address)"; then
    [[ -n "${from}" ]] || REDGRES_BOOTSTRAP_NOBODY=127.0.0.1
  else
    from="$(redgres_resolve_bootstrap_allow_from || true)"
  fi
  # Nobody is known who may reach port 8989, so nobody may: SSH is the way in. Only a run
  # with --non-interactive that could ask nobody leaves it open, as its documentation says.
  [[ -n "${from}" || "${non_interactive:-1}" -eq 1 && "${assume_yes:-0}" -ne 1 ]] || REDGRES_BOOTSTRAP_NOBODY=127.0.0.1
  if [[ -n "${requested}" && "${requested}" != "${from}" ]]; then
    redgres_fw_note 'REDGRES_BOOTSTRAP_ALLOW_FROM ignored: the installer takes one IP address (no list or CIDR)'
  fi
  REDGRES_BOOTSTRAP_ALLOW_FROM="${from}"
  REDGRES_BOOTSTRAP_SOURCE_RESOLVED=1
}

# An older release ignores REDGRES_BOOTSTRAP_ALLOW_FROM, so ask the installed
# binary instead of assuming it checks the source.
redgres_app_checks_bootstrap_source() {
  local bin="${1:-/opt/redgres/current/redgres}"
  [[ -f "${bin}" ]] && grep -aq 'REDGRES_BOOTSTRAP_ALLOW_FROM' "${bin}"
}

# The firewall of this host, for messages.
redgres_firewall_name() {
  if ! command -v ufw >/dev/null 2>&1 && command -v dnf >/dev/null 2>&1; then
    printf 'firewalld'
  else
    printf 'UFW'
  fi
}

# What really limits port 8989 right now. ARGS: ALLOWED_IP FIREWALL(on|off|not installed) APP_CHECKS(0|1)
redgres_bootstrap_exposure() {
  local from="$1" state="$2" app_checks="$3" firewall
  firewall="$(redgres_firewall_name)"
  if [[ -z "${from}" ]]; then
    if [[ "${state}" == "on" ]]; then
      printf 'no allowed IP is set in Redgres; %s is on and decides who can reach port 8989' "${firewall}"
    else
      printf 'port 8989 is OPEN to every source until the domain is confirmed (no allowed IP is set, %s %s)' "${firewall}" "${state}"
    fi
    return 0
  fi
  if [[ "${app_checks}" == "1" ]]; then
    printf '8989/tcp from %s only (checked by Redgres; %s %s)' "${from}" "${firewall}" "${state}"
  elif [[ "${state}" == "on" ]]; then
    printf '8989/tcp from %s only (%s)' "${from}" "${firewall}"
  else
    printf 'port 8989 is OPEN to every source until the domain is confirmed (%s %s, and Redgres is not checking for %s)' "${firewall}" "${state}" "${from}"
  fi
}

redgres_ufw_state() {
  if [[ "$(redgres_firewall_name)" == firewalld ]]; then
    if ! command -v firewall-cmd >/dev/null 2>&1; then
      printf '%s' 'not installed'
    elif firewall-cmd --state >/dev/null 2>&1; then
      printf '%s' 'on'
    else
      printf '%s' 'off'
    fi
  elif ! command -v ufw >/dev/null 2>&1; then
    printf '%s' 'not installed'
  elif grep -q '^Status: active' <<<"$(ufw status 2>/dev/null)"; then
    printf '%s' 'on'
  else
    printf '%s' 'off'
  fi
}

redgres_ufw_bootstrap_allow_argv() {
  local from="$1"
  printf 'allow from %s to any port 8989 proto tcp comment redgres-bootstrap' "${from}"
}

# A journal of its own for redgres.service (ADR-018), for a version that reads it.
# No release has the one without the other. ARGS: BINARY
redgres_app_unit_journal_line() {
  [[ -x "$1" && "$("$1" help 2>&1 || true)" == *'logs tidy'* ]] || return 0
  printf 'LogNamespace=redgres\n'
}

redgres_app_unit_body() {
  local binary_path="$1"
  cat <<EOF
[Unit]
Description=Redgres control plane
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
User=redgres
Group=redgres
UMask=0077
$(redgres_app_unit_journal_line "${binary_path}")
EnvironmentFile=-/etc/redgres/redgres.env
$(redgres_app_unit_runtime_lines "${binary_path}" '/etc/redgres/secrets/legacy-vault-secret' '/etc/redgres/secrets/legacy-vault-secret.managed')
Restart=on-failure
RestartSec=3
NoNewPrivileges=true
ProtectSystem=strict
ProtectHome=true
PrivateTmp=true
ReadWritePaths=/var/lib/redgres /etc/redgres

[Install]
WantedBy=multi-user.target
EOF
}

# ARGS: BINARY. The containers have their folders inside the one of the web process,
# and Docker looks the paths up at every start. In a sticky folder of root the web
# process keeps its own files, but can put nothing else in the place of theirs. A
# release that does not know this cannot start with it, so it gets its folder back.
redgres_set_state_folder() {
  local dir="${REDGRES_VAR_DIR:-/var/lib/redgres}" name
  [[ -d "${dir}" && ! -L "${dir}" ]] || return 0
  if ! /usr/bin/grep -aq 'sqlite directory of root must be closed to others' "$1" 2>/dev/null ||
    [[ ! -e "${dir}/redis" && ! -e "${dir}/pgadmin" && ! -e "${dir}/redisinsight" ]]; then
    /usr/bin/chown redgres:redgres "${dir}" 2>/dev/null || true
    /usr/bin/chmod 750 "${dir}"
    return 0
  fi
  # In this order: until it belongs to root, the web process can change the mode.
  /usr/bin/chown root:redgres "${dir}" 2>/dev/null || true
  /usr/bin/chmod 1770 "${dir}"
  # From here on nobody can exchange them, so this look is not too early.
  for name in redis pgadmin redisinsight; do
    [[ -e "${dir}/${name}" || -L "${dir}/${name}" ]] || continue
    if [[ -L "${dir}/${name}" || "$(/usr/bin/stat -c '%U' -- "${dir}/${name}")" == redgres ]]; then
      printf '%s\n' "${dir}/${name} is not the folder the installer made: the web process put it there. Look at it before the containers start again." >&2
    fi
  done
}

redgres_chown_app_state() {
  local db='/var/lib/redgres/redgres.db'
  redgres_set_state_folder "$(redgres_opt_current_link)/redgres"
  if [[ -e "${db}" ]]; then
    # Not through a link: the web process can put one here.
    /usr/bin/chown -h redgres:redgres "${db}" 2>/dev/null || true
    /usr/bin/chown -h redgres:redgres "${db}-wal" "${db}-shm" 2>/dev/null || true
  fi
  redgres_ensure_secrets_dir || true
  # What root left there. Never what belongs to a container.
  /usr/bin/find "${REDGRES_SECRETS_DIR:-/var/lib/redgres/secrets}" -mindepth 1 -maxdepth 1 ! -user redgres ! -user 5050 -execdir /usr/bin/chown -h redgres:redgres '{}' + 2>/dev/null || true
  if [[ -f /etc/redgres/redgres.env ]]; then
    /usr/bin/chown root:redgres /etc/redgres/redgres.env
    /usr/bin/chmod 660 /etc/redgres/redgres.env
  fi
}

redgres_install_bootstrap_ufw_helper() {
  local src units
  src="$(redgres_domain_unit_src)"
  units="$(redgres_systemd_unit_dir)"
  redgres_install_file "${src}/bootstrap-ufw-remove.sh" "$(redgres_libexec_dir)/bootstrap-ufw-remove.sh" 0755 || return 1
  redgres_install_file "${src}/redgres-bootstrap-ufw-remove.service" "${units}/redgres-bootstrap-ufw-remove.service" 0644 || return 1
  redgres_install_file "${src}/redgres-bootstrap-ufw-remove.path" "${units}/redgres-bootstrap-ufw-remove.path" 0644 || return 1
  if command -v systemctl >/dev/null 2>&1; then
    systemctl daemon-reload || true
    redgres_start_trigger redgres-bootstrap-ufw-remove.path || true
  fi
}

# The number marks the rule as ours: firewalld has no comments. ARGS: IP
redgres_firewalld_bootstrap_rule() {
  local family=ipv4
  [[ "$1" != *:* ]] || family=ipv6
  printf 'rule priority="8989" family="%s" source address="%s" port port="8989" protocol="tcp" accept' "${family}" "$1"
}

# In the zone that the connection of this address comes in by. ARGS: IP
redgres_firewalld_restrict_bootstrap() {
  local from="$1" rule device zone=''
  if ! command -v firewall-cmd >/dev/null 2>&1; then
    redgres_fw_note 'firewalld: not installed; no firewall rule limits port 8989'
    return 0
  fi
  if [[ -z "${from}" ]]; then
    redgres_fw_note 'firewalld: operator source IP unknown; no 8989 rule added'
    return 0
  fi
  rule="$(redgres_firewalld_bootstrap_rule "${from}")"
  if ! firewall-cmd --state >/dev/null 2>&1; then
    if firewall-offline-cmd --add-rich-rule="${rule}" >/dev/null 2>&1; then
      redgres_fw_note "firewalld: not running, so it limits nothing; saved an allow rule for ${from} to 8989 for when it is"
      return 0
    fi
  else
    device="$(ip -o route get "${from}" 2>/dev/null | sed -n 's/.* dev \([^ ]*\).*/\1/p')"
    [[ -z "${device}" ]] || zone="$(firewall-cmd --get-zone-of-interface="${device}" 2>/dev/null)" || zone=''
    [[ -n "${zone}" ]] || zone="$(firewall-cmd --get-default-zone 2>/dev/null)" || zone=''
    # No --reload: it would drop what others set only for now.
    if [[ -n "${zone}" ]] && firewall-cmd --permanent --zone="${zone}" --add-rich-rule="${rule}" >/dev/null 2>&1 &&
      firewall-cmd --zone="${zone}" --add-rich-rule="${rule}" >/dev/null 2>&1; then
      redgres_fw_note "firewalld: allow 8989/tcp from ${from} only (zone ${zone})"
      return 0
    fi
  fi
  redgres_fw_note 'firewalld: failed to add source-restricted 8989 rule'
  return 1
}

redgres_ufw_restrict_bootstrap() {
  local from
  redgres_remember_bootstrap_source
  from="${REDGRES_BOOTSTRAP_ALLOW_FROM}"
  if [[ "$(redgres_firewall_name)" == firewalld ]]; then
    redgres_firewalld_restrict_bootstrap "${from}"
    return
  fi
  if ! command -v ufw >/dev/null 2>&1; then
    redgres_fw_note 'ufw: not installed; no firewall rule limits port 8989'
    return 0
  fi
  if [[ -z "${from}" ]]; then
    redgres_fw_note 'ufw: operator source IP unknown; no 8989 rule added'
    return 0
  fi
  # Never `ufw allow 8989/tcp` (that is 0.0.0.0/0).
  if ufw allow from "${from}" to any port 8989 proto tcp comment 'redgres-bootstrap' >/dev/null 2>&1; then
    if grep -q '^Status: active' <<<"$(ufw status 2>/dev/null)"; then
      redgres_fw_note "ufw: allow 8989/tcp from ${from} only"
    else
      redgres_fw_note "ufw: inactive, so it limits nothing; saved an allow rule for ${from} to 8989 for when it is enabled"
    fi
  else
    redgres_fw_note 'ufw: failed to add source-restricted 8989 rule'
    return 1
  fi
}

redgres_install_bootstrap_firewall() {
  redgres_install_bootstrap_ufw_helper || redgres_die 'the helper that closes port 8989 could not be installed'
  redgres_ufw_restrict_bootstrap || true
}

# Official stable suite from https://pkg.cloudflare.com/, the same for every Debian and Ubuntu.
redgres_cloudflared_apt_source_line() {
  printf '%s\n' 'deb [signed-by=/usr/share/keyrings/cloudflare-main.gpg] https://pkg.cloudflare.com/cloudflared any main'
}

redgres_domain_unit_src() {
  printf '%s' "${REDGRES_DOMAIN_UNIT_SRC:-${script_dir}/systemd}"
}

redgres_libexec_dir() {
  printf '%s' "${REDGRES_LIBEXEC_DIR:-/usr/libexec/redgres}"
}

redgres_systemd_unit_dir() {
  printf '%s' "${REDGRES_SYSTEMD_UNIT_DIR:-/etc/systemd/system}"
}

redgres_domain_runtime_is_managed() {
  local libexec units hook
  libexec="$(redgres_libexec_dir)"
  units="$(redgres_systemd_unit_dir)"
  hook="${REDGRES_CERTBOT_DEPLOY_HOOK_DIR:-/etc/letsencrypt/renewal-hooks/deploy}"
  [[ -e "${libexec}/issue-tls.sh" ||
    -e "${units}/redgres-tls-issue.service" ||
    -e "${units}/redgres-tls-issue.path" ||
    -e "${units}/cloudflared-redgres.service" ||
    -e "${hook}/redgres-copy-certs.sh" ]]
}

redgres_install_file() {
  local src="$1" dest="$2" mode="$3"
  [[ -f "${src}" ]] || return 1
  /usr/bin/mkdir -p "$(/usr/bin/dirname "${dest}")"
  /usr/bin/install -m "${mode}" "${src}" "${dest}"
}

# Sets REDGRES_TUNNEL_UNIT_CHANGED=1 when a running connector needs a restart to
# pick up the new unit or start script.
redgres_install_cloudflared_units() {
  local src dest_lib dest_sys
  src="$(redgres_domain_unit_src)"
  dest_lib="$(redgres_libexec_dir)"
  dest_sys="$(redgres_systemd_unit_dir)"
  /usr/bin/mkdir -p "${dest_sys}"
  # The installer runs with umask 077, but the connector's unprivileged user must
  # be able to reach its start script.
  /usr/bin/install -d -m 0755 "${dest_lib}" || return 1
  REDGRES_TUNNEL_UNIT_CHANGED=0
  if ! /usr/bin/cmp -s "${src}/cloudflared-run.sh" "${dest_lib}/cloudflared-run.sh" ||
    ! /usr/bin/cmp -s "${src}/cloudflared-redgres.service" "${dest_sys}/cloudflared-redgres.service"; then
    REDGRES_TUNNEL_UNIT_CHANGED=1
  fi
  redgres_install_file "${src}/cloudflared-run.sh" "${dest_lib}/cloudflared-run.sh" 0755
  redgres_install_file "${src}/cloudflared-redgres.service" "${dest_sys}/cloudflared-redgres.service" 0644
  redgres_install_file "${src}/cloudflared-redgres-restart.service" "${dest_sys}/cloudflared-redgres-restart.service" 0644
  redgres_install_file "${src}/cloudflared-redgres.path" "${dest_sys}/cloudflared-redgres.path" 0644
}

redgres_install_tls_issue_helper() {
  local src dest_lib dest_sys hook
  src="$(redgres_domain_unit_src)"
  dest_lib="$(redgres_libexec_dir)"
  dest_sys="$(redgres_systemd_unit_dir)"
  hook="${REDGRES_CERTBOT_DEPLOY_HOOK_DIR:-/etc/letsencrypt/renewal-hooks/deploy}"
  /usr/bin/mkdir -p "${dest_lib}" "${dest_sys}"
  redgres_install_file "${src}/issue-tls.sh" "${dest_lib}/issue-tls.sh" 0755
  redgres_install_file "${src}/redgres-tls-issue.service" "${dest_sys}/redgres-tls-issue.service" 0644
  redgres_install_file "${src}/redgres-tls-issue.path" "${dest_sys}/redgres-tls-issue.path" 0644
  if [[ "${REDGRES_SKIP_CERTBOT_HOOK:-}" != "1" ]]; then
    /usr/bin/mkdir -p "${hook}"
    redgres_install_file "${src}/redgres-copy-certs.sh" "${hook}/redgres-copy-certs.sh" 0755
  fi
}

# The key is trusted because it arrives over HTTPS from Cloudflare's own host.
# Its fingerprint is not pinned: Cloudflare publishes none (checked 2026-12 on
# pkg.cloudflare.com and the cloudflared docs) and replaced the key in October
# 2025, so a value copied from the download would add no trust and would break
# new installs at the next rollover. It is downloaded again on every run for the
# same reason, and only replaces the saved key when complete.
redgres_enable_cloudflared_repository() {
  local keyring='/usr/share/keyrings/cloudflare-main.gpg' list='/etc/apt/sources.list.d/cloudflared.list' tmp
  local url='https://pkg.cloudflare.com/cloudflare-main.gpg'
  if redgres_is_rhel; then
    keyring="$(redgres_rhel_key cloudflare.asc)"
    url='https://pkg.cloudflare.com/cloudflare-ascii-pubkey.gpg'
  fi
  /usr/bin/mkdir -p "${keyring%/*}"
  tmp="$(/usr/bin/mktemp "${keyring}.XXXXXX")" || return 1
  if /usr/bin/curl -fsSL --proto '=https' --retry 3 --max-time 30 -o "${tmp}" "${url}" && [[ -s "${tmp}" ]]; then
    /usr/bin/chmod 644 "${tmp}"
    /usr/bin/mv -fT "${tmp}" "${keyring}"
  else
    /usr/bin/rm -f "${tmp}"
    [[ -s "${keyring}" ]] || return 1
    redgres_log 'cloudflared: key download failed; using the key already on this host'
  fi
  if redgres_is_rhel; then
    redgres_rhel_enable_cloudflared "${keyring}"
    return
  fi
  redgres_cloudflared_apt_source_line >"${list}"
  /usr/bin/chmod 644 "${list}"
}

redgres_install_domain_packages() {
  redgres_enable_cloudflared_repository || return 1
  redgres_package_refresh || return 1
  redgres_package_install cloudflared || return 1
  # Where AlmaLinux finds certbot. Its own repositories do not have it.
  if redgres_is_rhel; then
    redgres_package_install epel-release || return 1
  fi
  redgres_package_install certbot || return 1
  redgres_package_install python3-certbot-dns-cloudflare || return 1
}

redgres_install_domain_runtime() {
  if [[ "${REDGRES_DOMAIN_RUNTIME_IF_MANAGED:-}" == "1" ]] && ! redgres_domain_runtime_is_managed; then
    redgres_log 'domain runtime: not managed on this host; skipped'
    return 0
  fi
  redgres_install_cloudflared_units || return 1
  redgres_install_tls_issue_helper || return 1
  if [[ "${EUID}" -eq 0 && "${REDGRES_OPT_ROOT:-/opt/redgres}" == "/opt/redgres" && "${REDGRES_SKIP_DOMAIN_PACKAGES:-}" != "1" ]]; then
    if declare -F redgres_package_install >/dev/null 2>&1 && [[ -x /usr/bin/apt-get || -x /usr/bin/dnf ]]; then
      if ! redgres_install_domain_packages; then
        if [[ "${REDGRES_DOMAIN_PACKAGES_OPTIONAL:-}" == "1" ]]; then
          redgres_log 'domain runtime: package refresh not applied; installed helper files remain version-matched'
        else
          return 1
        fi
      fi
    fi
  fi
  if command -v systemctl >/dev/null 2>&1; then
    systemctl daemon-reload || return 1
    # `cloudflared service install` creates this one for a tunnel that is not ours;
    # both connectors can run side by side.
    if systemctl is-active --quiet cloudflared.service; then
      redgres_log 'another Cloudflare tunnel (cloudflared.service) runs on this host; it was left alone'
    fi
    systemctl enable cloudflared-redgres.service >/dev/null 2>&1 ||
      redgres_log 'cloudflared-redgres.service could not be enabled, so the tunnel does not start with the server; see: systemctl status cloudflared-redgres.service'
    # Bounded, because the unit is only "started" once Cloudflare answers.
    if [[ "${REDGRES_TUNNEL_UNIT_CHANGED:-0}" -eq 1 ]] && systemctl is-active --quiet cloudflared-redgres.service; then
      redgres_log 'cloudflared: restarting the Redgres tunnel connector with its new unit'
      /usr/bin/timeout 60 systemctl restart cloudflared-redgres.service >/dev/null 2>&1 ||
        redgres_log 'cloudflared: the connector is not connected yet; see: journalctl -u cloudflared-redgres.service'
    fi
    # ConditionPathExists skips this when the token is not written yet. Without a limit
    # it would wait for ever for a token that is a pipe.
    /usr/bin/timeout 60 systemctl start cloudflared-redgres.service >/dev/null 2>&1 || true
    redgres_start_trigger cloudflared-redgres.path || true
    redgres_start_trigger redgres-tls-issue.path || true
    redgres_enable_start "$(redgres_certbot_timer)" || true
  fi
}

redgres_bootstrap_base_url() {
  local ip='' candidate
  for candidate in $(/usr/bin/hostname -I 2>/dev/null); do
    candidate="${candidate// /}"
    [[ -n "${candidate}" ]] || continue
    case "${candidate}" in
      127.*|10.*|192.168.*|172.1[6-9].*|172.2[0-9].*|172.3[0-1].*|169.254.*) continue ;;
    esac
    ip="${candidate}"
    break
  done
  if [[ ! "${ip}" =~ ^[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
    ip="$(/usr/bin/curl -fsS --max-time 3 https://api.ipify.org 2>/dev/null || true)"
  fi
  if [[ "${ip}" =~ ^[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
    printf 'http://%s:8989\n' "${ip}"
  else
    printf '%s\n' 'http://127.0.0.1:8989'
  fi
}

redgres_assert_github_release_url() {
  local url="$1"
  local version="$2"
  local name="$3"
  [[ "${version}" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || redgres_die 'release version is not X.Y.Z'
  [[ "${url}" == "https://github.com/SSujitX/redgres/releases/download/v${version}/${name}" ]] || redgres_die 'release URL is not the expected GitHub asset'
}

redgres_release_urls_from_json() {
  local json="$1" version asset tarball_url sums_url
  version="$(printf '%s' "${json}" | /usr/bin/sed -n 's/.*"tag_name"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' | /usr/bin/head -n1)"
  version="${version#v}"
  [[ "${version}" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || redgres_die 'release tag_name missing or not X.Y.Z'
  asset="redgres_${version}_linux_amd64.tar.gz"
  tarball_url="$(printf '%s' "${json}" | /usr/bin/tr ',' '\n' | /usr/bin/sed -n "s/.*\"browser_download_url\"[[:space:]]*:[[:space:]]*\"\\([^\"]*${asset}\\)\".*/\\1/p" | /usr/bin/head -n1)"
  sums_url="$(printf '%s' "${json}" | /usr/bin/tr ',' '\n' | /usr/bin/sed -n 's/.*"browser_download_url"[[:space:]]*:[[:space:]]*"\([^"]*SHA256SUMS\)".*/\1/p' | /usr/bin/head -n1)"
  [[ -n "${tarball_url}" && -n "${sums_url}" ]] || redgres_die "release assets missing (${asset} / SHA256SUMS)"
  redgres_assert_github_release_url "${tarball_url}" "${version}" "${asset}"
  redgres_assert_github_release_url "${sums_url}" "${version}" 'SHA256SUMS'
  printf '%s\n%s\n' "${tarball_url}" "${sums_url}"
}

# /tmp is 1777; trusted-path rejects world-writable ancestors. Keep downloads
# under a root-owned 0700 jail so live update can open the tarball.
redgres_release_download_root() {
  printf '%s' '/var/lib/redgres-release'
}

redgres_prepare_release_download_dir() {
  local root workdir
  root="$(redgres_release_download_root)"
  /usr/bin/mkdir -p "${root}"
  if [[ "${EUID}" -eq 0 ]]; then
    /usr/bin/chown root:root "${root}"
  fi
  /usr/bin/chmod 700 "${root}"
  workdir="$(/usr/bin/mktemp -d "${root}/XXXXXX")"
  /usr/bin/chmod 700 "${workdir}"
  if [[ "${EUID}" -eq 0 ]]; then
    /usr/bin/chown root:root "${workdir}"
  fi
  printf '%s' "${workdir}"
}

# A download that was killed, or lost its power, stays behind. No run takes a day.
redgres_prune_release_downloads() {
  local root
  root="$(redgres_release_download_root)"
  [[ -d "${root}" && ! -L "${root}" ]] || return 0
  /usr/bin/find "${root}" -mindepth 1 -maxdepth 1 -type d \( -name '??????' -o -name 'public.??????' \) \
    -mmin +1440 -exec /usr/bin/rm -rf -- {} +
}

redgres_download_latest_release() {
  local api='https://api.github.com/repos/SSujitX/redgres'
  local json urls tarball_url sums_url asset workdir
  json="$(/usr/bin/curl -fsSL --retry 3 --connect-timeout 20 -H 'Accept: application/vnd.github+json' "${api}/releases/latest")" || redgres_die 'GitHub did not name the latest release. It may be limiting requests from this address: wait an hour and continue, or download the release yourself and add --release-tarball'
  urls="$(redgres_release_urls_from_json "${json}")"
  tarball_url="$(printf '%s\n' "${urls}" | /usr/bin/sed -n '1p')"
  sums_url="$(printf '%s\n' "${urls}" | /usr/bin/sed -n '2p')"
  asset="${tarball_url##*/}"
  workdir="$(redgres_prepare_release_download_dir)"
  /usr/bin/curl -fsSL --retry 3 --connect-timeout 20 -o "${workdir}/${asset}" "${tarball_url}" || redgres_die 'release download failed'
  /usr/bin/curl -fsSL --retry 3 --connect-timeout 20 -o "${workdir}/SHA256SUMS" "${sums_url}" || redgres_die 'SHA256SUMS download failed'
  /usr/bin/chmod 600 "${workdir}/${asset}" "${workdir}/SHA256SUMS"
  if [[ "${EUID}" -eq 0 ]]; then
    /usr/bin/chown root:root "${workdir}/${asset}" "${workdir}/SHA256SUMS"
  fi
  printf '%s' "${workdir}/${asset}"
}

redgres_have_owner_tty() {
  { : >/dev/tty; } 2>/dev/null
}

redgres_owner_password_fifo() {
  printf '%s' "${REDGRES_OWNER_PASSWORD_FIFO:-/run/redgres-owner-pass.fifo}"
}

redgres_read_owner_password_fifo() {
  local fifo="$1"
  if [[ -x /usr/bin/timeout ]]; then
    /usr/bin/timeout 30 /usr/bin/cat "${fifo}"
  else
    /usr/bin/cat "${fifo}"
  fi
}

# Generated owner password for the finish box. Never Redis/Postgres secrets.
REDGRES_FINISH_OWNER_PASSWORD=''

# GitHub releases/latest can lag installer scripts in a git clone.
redgres_owner_has_password_fifo() {
  local bin="$1" help
  help="$("${bin}" create-owner -h 2>&1 || true)"
  [[ "${help}" == *'-password-fifo'* ]]
}

# ARGS: DATABASE QUERY. Prints the first value the query finds in the control state.
# The web process controls that file, so what this prints is not to be trusted.
redgres_state_value() {
  local account
  [[ -x /usr/bin/python3 ]] || return 1
  account="$(redgres_folder_account "${1%/*}")" || return 1
  redgres_run_as "${account}" /usr/bin/timeout 20 /usr/bin/python3 -I - "$1" "$2" 2>/dev/null <<'PY'
import sqlite3, sys

row = sqlite3.connect(f"file:{sys.argv[1]}?mode=ro", uri=True).execute(sys.argv[2]).fetchone()
print(row[0] if row else "")
PY
}

redgres_owner_exists() {
  local count
  [[ -f "$1" ]] || return 1
  count="$(redgres_state_value "$1" 'SELECT COUNT(*) FROM owners')" || return 1
  # Compared as text: bash would run a command that stands in a number.
  [[ "${count}" =~ ^[1-9][0-9]*$ ]]
}

redgres_owner_bootstrap() {
  local bin="$1" db="${REDGRES_SQLITE_FILE:-/var/lib/redgres/redgres.db}"
  local fifo parent reader rc=0
  REDGRES_FINISH_OWNER_PASSWORD=''
  REDGRES_OWNER_KEPT=0
  if redgres_owner_exists "${db}"; then
    REDGRES_OWNER_KEPT=1
    redgres_log "Owner already exists and was kept. New password: ${bin} create-owner --generate --replace --username admin --sqlite-path ${db}"
    return 0
  fi
  if ! redgres_have_owner_tty; then
    redgres_log "Owner not created here (no controlling terminal). Run: ${bin} create-owner --username admin --sqlite-path ${db}"
    return 0
  fi
  if ! redgres_owner_has_password_fifo "${bin}"; then
    redgres_log 'create-owner has no --password-fifo (downloaded release older than installer); password prints once on this TTY'
    "${bin}" create-owner --generate --username admin --sqlite-path "${db}" || redgres_die "create-owner --generate failed"
    return 0
  fi
  fifo="$(redgres_owner_password_fifo)"
  parent="$(/usr/bin/dirname "${fifo}")"
  /usr/bin/mkdir -p "${parent}"
  /usr/bin/rm -f "${fifo}"
  /usr/bin/mkfifo -m 600 "${fifo}"
  if [[ "${EUID}" -eq 0 ]]; then
    /usr/bin/chown root:root "${fifo}"
  fi
  REDGRES_FINISH_OWNER_PASSWORD="$(
    redgres_read_owner_password_fifo "${fifo}" &
    reader=$!
    if ! "${bin}" create-owner --generate --username admin --sqlite-path "${db}" --password-fifo "${fifo}"; then
      /usr/bin/kill "${reader}" 2>/dev/null || true
      wait "${reader}" 2>/dev/null || true
      exit 1
    fi
    wait "${reader}"
  )" || rc=$?
  /usr/bin/rm -f "${fifo}"
  if [[ "${rc}" -ne 0 ]]; then
    REDGRES_FINISH_OWNER_PASSWORD=''
    redgres_die "create-owner --generate failed"
  fi
  REDGRES_FINISH_OWNER_PASSWORD="${REDGRES_FINISH_OWNER_PASSWORD%$'\n'}"
}

redgres_pkg_version() {
  local pkg="$1"
  if [[ -x /usr/bin/dpkg-query || -x /usr/bin/rpm ]]; then
    redgres_package_version "${pkg}" 2>/dev/null || printf '%s' 'not-installed'
  else
    printf '%s' 'not-on-this-host'
  fi
}

redgres_installed_app_version() {
  local f='/opt/redgres/current/VERSION'
  if declare -F redgres_opt_current_link >/dev/null 2>&1; then
    f="$(redgres_opt_current_link)/VERSION"
  fi
  if [[ -f "${f}" && ! -L "${f}" ]]; then
    /usr/bin/tr -d '[:space:]' <"${f}"
    return 0
  fi
  printf '%s' 'unknown'
}

redgres_ufw_on_off() {
  redgres_ufw_state
}

redgres_finish_app_binary() {
  if declare -F redgres_opt_current_link >/dev/null 2>&1; then
    printf '%s/redgres' "$(redgres_opt_current_link)"
  else
    printf '%s' '/opt/redgres/current/redgres'
  fi
}

# When the first-run port closes for good. ARGS: TTL (a Go duration, empty for the
# 30m default) SERVICE_START (as systemd prints it, or empty)
redgres_bootstrap_closes() {
  local ttl="${1:-30m}" started="$2" seconds=0 since at='' limit
  if [[ "${ttl}" =~ ^(([0-9]{1,6})h)?(([0-9]{1,6})m)?(([0-9]{1,6})s)?$ ]]; then
    seconds=$((10#${BASH_REMATCH[2]:-0} * 3600 + 10#${BASH_REMATCH[4]:-0} * 60 + 10#${BASH_REMATCH[6]:-0}))
  fi
  limit="${ttl}"
  if ((seconds > 0 && seconds % 60 == 0)); then
    limit="$((seconds / 60)) minutes"
  fi
  if ((seconds > 0)) && [[ -n "${started}" ]] && since="$(date -d "${started}" +%s 2>/dev/null)"; then
    at="$(date -d "@$((since + seconds))" '+%H:%M %Z' 2>/dev/null)" || at=''
  fi
  if [[ -n "${at}" ]]; then
    printf 'at %s, %s after the service started' "${at}" "${limit}"
  else
    printf '%s after the service started' "${limit}"
  fi
}

redgres_service_started_at() {
  command -v systemctl >/dev/null 2>&1 || return 0
  systemctl show redgres.service -p ActiveEnterTimestamp --value 2>/dev/null || true
}

redgres_ufw_bootstrap_note() {
  local from checks=0 configured
  if [[ "${REDGRES_BOOTSTRAP_SOURCE_RESOLVED:-}" == "1" ]]; then
    from="${REDGRES_BOOTSTRAP_ALLOW_FROM}"
  else
    from="$(redgres_bootstrap_allow_from 2>/dev/null || true)"
  fi
  # The app obeys its env file, which can predate this run.
  configured="$(redgres_env_value REDGRES_BOOTSTRAP_ALLOW_FROM)"
  if [[ -n "${configured}" ]] && redgres_app_checks_bootstrap_source "$(redgres_finish_app_binary)"; then
    from="${configured}"
    checks=1
  fi
  redgres_bootstrap_exposure "${from}" "$(redgres_ufw_on_off)" "${checks}"
}

redgres_finish_show_owner_password() {
  [[ -n "${REDGRES_FINISH_OWNER_PASSWORD}" ]] || return 1
  redgres_finish_show_secret
}

redgres_finish_show_secret() {
  if [[ -t 1 || "${REDGRES_FINISH_SHOW_PASSWORD:-}" == "1" ]]; then
    return 0
  fi
  return 1
}

redgres_read_oneline_secret() {
  local passfile="$1" value
  [[ -f "${passfile}" && ! -L "${passfile}" ]] || return 1
  value="$(redgres_read_file "${passfile}" | /usr/bin/tr -d '\n\r')" || return 1
  # It goes to the terminal of root.
  [[ -n "${value}" && "${value}" == "$(redgres_plain "${value}")" ]] || return 1
  printf '%s' "${value}"
}

redgres_pgadmin_login_file() {
  printf '%s' "${REDGRES_PGADMIN_PASSWORD_FILE:-/var/lib/redgres/secrets/pgadmin.pass}"
}

redgres_pgadmin_master_file() {
  printf '%s' "${REDGRES_PGADMIN_MASTER_PASSWORD_FILE:-/var/lib/redgres/secrets/pgadmin.master}"
}

redgres_finish_pgadmin_email() {
  printf '%s' "${REDGRES_PGADMIN_EMAIL:-admin@redgres.com}"
}

redgres_finish_write_tty_secret() {
  local line="$1"
  if [[ -n "${REDGRES_FINISH_TTY:-}" ]]; then
    printf '%s\n' "${line}" >>"${REDGRES_FINISH_TTY}"
    return 0
  fi
  if redgres_have_owner_tty; then
    printf '%s\n' "${line}" >/dev/tty
    return 0
  fi
  return 1
}

redgres_finish_can_write_tty_secret() {
  [[ -n "${REDGRES_FINISH_TTY:-}" ]] && return 0
  redgres_have_owner_tty && return 0
  return 1
}

redgres_print_finish_box() {
  local -a rows=("$@")
  local w=0 r rule
  for r in "${rows[@]}"; do
    if ((${#r} > w)); then
      w=${#r}
    fi
  done
  if ((w < 62)); then
    w=62
  fi
  rule="$(printf '%*s' "$((w + 2))" '' | /usr/bin/tr ' ' '-')"
  printf '+%s+\n' "${rule}"
  for r in "${rows[@]}"; do
    printf '| %-*s |\n' "${w}" "${r}"
  done
  printf '+%s+\n' "${rule}"
}

# Turns the terminal on with the owner password that was made in this run, when
# the owner chose so. The password goes through a pipe from a builtin: never into
# an argument, the environment, a file or the log.
redgres_finish_turn_terminal_on() {
  local bin
  [[ "${terminal_choice:-no}" == yes ]] || return 0
  if [[ -z "${REDGRES_FINISH_OWNER_PASSWORD}" ]]; then
    redgres_log 'The terminal was not turned on: only a password that was made in this run is known here'
    return 0
  fi
  bin="$(redgres_opt_current_link)/redgres"
  printf '%s\n' "${REDGRES_FINISH_OWNER_PASSWORD}" | "${bin}" terminal on --password-stdin >/dev/null ||
    redgres_log 'The terminal could not be turned on. The reason stands above; everything else is installed'
}

redgres_finish_terminal_line() {
  if [[ ! -f "$(redgres_systemd_unit_dir)/redgres-terminal.socket" ]]; then
    printf '%s' 'not set up; run the update with --repair'
  elif redgres_terminal_password_set; then
    printf '%s' 'on. It opens with your Redgres password'
  else
    printf '%s' "off. To use it: $(redgres_sudo)/opt/redgres/current/redgres terminal on"
  fi
}

# Whether other computers reach PostgreSQL, as the root job of the console wrote it.
redgres_database_open() {
  grep -qs '"open":true' "${REDGRES_ACCESS_RESULT:-/var/lib/redgres-access/postgres.result}"
}

redgres_finish_box_rows() {
  local origin="$1" login_line="$2" pg_login_line="$3" pg_master_line="$4"
  local app_ver pg_ver docker_ver pgb_ver pgb_line ufw_line ufw_boot os_line closes ttl server
  app_ver="$(redgres_installed_app_version)"
  pg_ver="$(redgres_pkg_version "$(redgres_postgres_packages "${postgres_version:-unknown}" | /usr/bin/head -n1)")"
  docker_ver="$(redgres_pkg_version "$(redgres_docker_packages | /usr/bin/head -n1)")"
  if [[ "${REDGRES_DOCKER_ENGINE:-}" == 'preexisting' ]]; then
    docker_ver="$(redgres_docker version --format '{{.Server.Version}}' 2>/dev/null || printf '%s' 'version unknown')  (already on this host; Redgres does not manage it)"
  fi
  ufw_line="$(redgres_ufw_on_off)"
  ufw_boot="$(redgres_ufw_bootstrap_note)"
  os_line="${REDGRES_OS_ID:-unknown} ${REDGRES_OS_VERSION_ID:-} (${REDGRES_OS_CODENAME:-})"
  if [[ "${pgbouncer_mode:-}" == "fresh" ]]; then
    pgb_ver="$(redgres_pkg_version pgbouncer)"
    if [[ "${redgres_pgbouncer_listen:-}" == "1" ]]; then
      pgb_line="fresh  ${pgb_ver}  127.0.0.1:6432"
    else
      pgb_line="fresh  ${pgb_ver}  (listen not configured)"
    fi
  else
    pgb_line="${pgbouncer_mode:-skipped}"
  fi
  ttl="$(redgres_env_value REDGRES_BOOTSTRAP_TTL)"
  closes="$(redgres_bootstrap_closes "${ttl}" "$(redgres_service_started_at)")"
  server="${origin#http://}"
  server="${server%:*}"
  [[ "${server}" != 127.0.0.1 ]] || server=SERVER
  redgres_print_finish_box \
    "Redgres is installed" \
    "Mode           ${mode:-unknown}" \
    "OS             ${os_line}" \
    "Bootstrap UI   ${origin}" \
    "Owner login    ${login_line}" \
    "API origin     127.0.0.1:8790  (loopback, not public)" \
    "PostgreSQL     ${postgres_version:-?}  ${pg_ver}  127.0.0.1:5432" \
    "Redis          ${redis_version:-?}  127.0.0.1:6380  (loopback)" \
    "pgAdmin        127.0.0.1:5052  (loopback)" \
    "pgAdmin login  ${pg_login_line}" \
    "pgAdmin master ${pg_master_line}" \
    "PgBouncer      ${pgb_line}" \
    "Docker         ${docker_ver}" \
    "Redgres        ${app_ver}" \
    "$(printf '%-14s' "$(redgres_firewall_name)") ${ufw_line}" \
    "First console  ${ufw_boot}" \
    "Change that IP REDGRES_BOOTSTRAP_ALLOW_FROM in /etc/redgres/redgres.env," \
    "               then: systemctl restart redgres (and allow it in $(redgres_firewall_name) if on)" \
    "Closes for good ${closes}," \
    "               or as soon as the domain is confirmed. It does not reopen." \
    "Way back in    ssh -L 8790:127.0.0.1:8790 root@${server}" \
    "               then open http://127.0.0.1:8790 on your own computer" \
    "Public DB      $(redgres_database_open && printf 'open, as set in the console' || printf 'ports not opened')" \
    "Terminal       $(redgres_finish_terminal_line)" \
    "Next           sign in, then Domain & Network for TLS"
}

redgres_finish_report() {
  local origin login_line pg_login_line pg_master_line pg_login_secret pg_master_secret email
  redgres_finish_turn_terminal_on
  # What the application was told, not a second guess that can differ.
  origin="$(redgres_env_value REDGRES_BASE_URL)"
  [[ "${origin}" == http:*:8989 ]] || origin="$(redgres_bootstrap_base_url)"
  if redgres_finish_show_owner_password; then
    login_line="admin / ${REDGRES_FINISH_OWNER_PASSWORD}"
  elif [[ -n "${REDGRES_FINISH_OWNER_PASSWORD}" ]]; then
    if redgres_finish_can_write_tty_secret; then
      login_line='admin / (shown on this terminal only)'
    else
      login_line='admin / not shown (no TTY)'
    fi
  elif [[ "${REDGRES_OWNER_KEPT:-0}" == "1" ]]; then
    login_line='existing owner kept (reset command is printed above)'
  else
    login_line='run create-owner --username admin (no TTY here)'
  fi
  email="$(redgres_finish_pgadmin_email)"
  if pg_login_secret="$(redgres_read_oneline_secret "$(redgres_pgadmin_login_file)")"; then
    if redgres_finish_show_secret; then
      pg_login_line="${email} / ${pg_login_secret}"
    elif redgres_finish_can_write_tty_secret; then
      pg_login_line="${email} / (shown on this terminal only)"
    else
      pg_login_line="${email} / Reveal login on the page pgAdmin"
    fi
  else
    pg_login_line='not configured'
    pg_login_secret=''
  fi
  if pg_master_secret="$(redgres_read_oneline_secret "$(redgres_pgadmin_master_file)")"; then
    if redgres_finish_show_secret; then
      pg_master_line="${pg_master_secret}"
    elif redgres_finish_can_write_tty_secret; then
      pg_master_line='(shown on this terminal only)'
    else
      pg_master_line='Reveal login on the page pgAdmin'
    fi
  else
    pg_master_line='not configured'
    pg_master_secret=''
  fi
  printf '\n'
  redgres_finish_box_rows "${origin}" "${login_line}" "${pg_login_line}" "${pg_master_line}"
  if [[ "${REDGRES_BOOTSTRAP_ALLOW_FROM:-}" == *:* && "${origin}" =~ ^http://[0-9.]+: ]]; then
    printf '%s\n' "Note: the allowed address is IPv6 (${REDGRES_BOOTSTRAP_ALLOW_FROM}) but the Bootstrap UI address is IPv4. Add your public IPv4 address as well."
  fi
  if ! redgres_finish_show_owner_password && [[ -n "${REDGRES_FINISH_OWNER_PASSWORD}" ]]; then
    redgres_finish_write_tty_secret "Owner login    admin / ${REDGRES_FINISH_OWNER_PASSWORD}" || true
  fi
  if ! redgres_finish_show_secret && [[ -n "${pg_login_secret}" ]]; then
    redgres_finish_write_tty_secret "pgAdmin login  ${email} / ${pg_login_secret}" || true
  fi
  if ! redgres_finish_show_secret && [[ -n "${pg_master_secret}" ]]; then
    redgres_finish_write_tty_secret "pgAdmin master ${pg_master_secret}" || true
  fi
  printf '\n'
  REDGRES_FINISH_OWNER_PASSWORD=''
  pg_login_secret=''
  pg_master_secret=''
}
