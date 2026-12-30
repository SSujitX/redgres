#!/usr/bin/env bash
# The limits that let 10 to 20 websites share one server, and how a new installation and an
# update bring them (ADR-033, with the sums). Whatever the owner chose stays.
# Needs common.sh, platform.sh and mutate.sh.
# The libraries share variables, which this check cannot see in one file.
# shellcheck disable=SC2034,SC2154
set -euo pipefail

# From here on (4 GB as the kernel counts them) PostgreSQL gets 200 connections.
REDGRES_MANY_WEBSITES_KB=3500000

# --- PostgreSQL ---

# One answer of the cluster to its superuser. ARG: SQL
# In a cluster that began with PostgreSQL 14 or older every project may put functions and
# operators into the schema public of this database, and PostgreSQL takes one that fits better
# than its own. So here, and wherever Redgres asks as an administrator, it looks in its own only.
# One that takes the connection and says nothing must not hold up an update for ever.
redgres_postgres_ask() {
  /usr/bin/timeout 90 /usr/sbin/runuser -u postgres -- /usr/bin/env PGCONNECT_TIMEOUT=10 PGOPTIONS='-c search_path=pg_catalog' /usr/bin/psql -XAtq -p 5432 -d postgres -v ON_ERROR_STOP=1 -c "$1" </dev/null 2>/dev/null
}

# What of the limits nobody chose yet. PostgreSQL has max_connections = 100 in its main file
# from the start, so that is what counts as not chosen. With more connections it asks for more
# memory at its start: a little, unless one of the last three was changed.
redgres_postgres_limits_sql() {
  cat <<'SQL'
SELECT coalesce(string_agg(name, ' '), '') FROM pg_settings
WHERE (name = 'max_connections' AND setting = '100' AND NOT pending_restart AND coalesce(sourcefile, '/postgresql.conf') LIKE '%/postgresql.conf'
    AND NOT EXISTS (SELECT FROM pg_settings WHERE name IN ('huge_pages', 'max_locks_per_transaction', 'max_pred_locks_per_transaction') AND setting <> boot_val))
  OR (name IN ('idle_in_transaction_session_timeout', 'temp_file_limit') AND source = 'default')
  OR (name = 'reserved_connections' AND source = 'default' AND current_setting('max_connections')::int >= 100)
SQL
}

# A tenth of the disk of the data, at least 1 GB, for the temporary files of one process. ARG: MAJOR
redgres_temp_file_limit() {
  local size
  size="$(/usr/bin/df -Pm -- "$(redgres_postgres_datadir "$1")" 2>/dev/null | /usr/bin/awk 'NR == 2 { print int($2 / 10240) }')" || size=''
  [[ "${size}" =~ ^[0-9]+$ ]] && ((size >= 1)) || size=1
  printf '%s' "${size}"
}

# ARGS: MAJOR NAMES. The lines of the file, for the settings in NAMES.
redgres_postgres_limits_conf() {
  printf '# Redgres chose these for a server with %d MB of memory. Change them as you like: neither an\n' "$((REDGRES_MEMORY_KB / 1024))"
  printf '# update nor an installation writes this file again. The numbers of connections count from the\n'
  printf '# next restart of PostgreSQL, the others from the next reload.\n'
  if [[ " $2 " == *' max_connections '* ]] && ((REDGRES_MEMORY_KB >= REDGRES_MANY_WEBSITES_KB)); then
    printf 'max_connections = 200\n'
  fi
  [[ " $2 " != *' reserved_connections '* ]] || printf '# Kept free for the console.\nreserved_connections = 10\n'
  [[ " $2 " != *' idle_in_transaction_session_timeout '* ]] ||
    printf '# A transaction that was opened and forgotten holds its connection and its locks.\nidle_in_transaction_session_timeout = 10min\n'
  [[ " $2 " != *' temp_file_limit '* ]] ||
    printf '# The temporary files of one process. Each connection is one, and a large query has some more.\ntemp_file_limit = %dGB\n' "$(redgres_temp_file_limit "$1")"
}

# Writes conf.d/redgres-limits.conf, once, and leaves the reload to the caller. Fails when
# PostgreSQL does not answer or does not take the file, which is gone then. ARG: MAJOR
redgres_postgres_limits() {
  local confdir="${REDGRES_POSTGRES_CONF_ROOT:-/etc/postgresql}/$1/main/conf.d" file names wrong
  file="${confdir}/redgres-limits.conf"
  redgres_memory_share || return 1
  [[ "$(redgres_postgres_ask "SELECT current_setting('server_version_num')::int / 10000")" == "$1" ]] || return 1
  [[ ! -e "${file}" && ! -L "${file}" ]] || return 0
  names="$(redgres_postgres_ask "$(redgres_postgres_limits_sql)")" || return 1
  [[ -n "${names}" ]] || return 0
  redgres_ensure_postgres_confdir "${confdir}"
  redgres_postgres_limits_conf "$1" "${names}" | redgres_write_file "${file}" 644 postgres:postgres || return 1
  # PostgreSQL reads the files for this question. That a number of connections could not be
  # applied only means that it waits for the restart.
  wrong="$(redgres_postgres_ask "SELECT count(*) FILTER (WHERE error IS NOT NULL AND coalesce(name, '') NOT IN ('max_connections', 'reserved_connections')) + (count(*) = 0)::int
    FROM pg_file_settings WHERE sourcefile = '${file}'")" || wrong=''
  if [[ "${wrong}" != 0 ]]; then
    redgres_run_as "$(redgres_folder_account "${confdir}")" /usr/bin/rm -f -- "${file}" </dev/null
    return 1
  fi
  redgres_log "PostgreSQL: the limits for many websites are in ${file}"
}

# So that the console gets one of the connections that are kept free. A new installation
# has it from redgres_postgres_control_sql.
redgres_postgres_keeps_console() {
  local member
  member="$(redgres_postgres_ask "SELECT pg_has_role(oid, 'pg_use_reserved_connections', 'usage') FROM pg_roles WHERE rolname = 'redgres_admin'")" || return 1
  [[ "${member}" != f ]] || redgres_postgres_ask 'GRANT pg_use_reserved_connections TO redgres_admin'
}

# Prints how many connections PostgreSQL takes after its next restart, or 100.
redgres_postgres_connections() {
  local all
  all="$(redgres_postgres_ask "SELECT coalesce((SELECT setting FROM pg_file_settings WHERE name = 'max_connections' ORDER BY seqno DESC LIMIT 1), current_setting('max_connections'))")" || all=''
  [[ "${all}" =~ ^[0-9]{1,6}$ ]] || all=100
  printf '%s' "${all}"
}

# Debian and Ubuntu leave a PostgreSQL down that ended by itself, for example because the
# disk was full. And systemd stops all of it when the kernel ended one of its processes for
# lack of memory, although PostgreSQL recovers from that alone. AlmaLinux does that too, and
# restarts it every five seconds, but gives up after a minute. ARG: MAJOR
redgres_postgres_comes_back() {
  if redgres_is_rhel; then
    redgres_write_drop_in "$(redgres_postgres_unit "$1")" <<'EOF' || return 1
# Redgres (ADR-033): PostgreSQL comes back also when the disk was full for longer. The unit of
# the package starts it every five seconds, and gives up for good after ten starts in two minutes.
[Unit]
StartLimitIntervalSec=0
# When the kernel ended one process for lack of memory, PostgreSQL recovers from that alone.
[Service]
OOMPolicy=continue
EOF
    return 0
  fi
  redgres_write_drop_in "$(redgres_postgres_unit "$1")" <<'EOF'
# Redgres (ADR-033): PostgreSQL comes back when it ended by itself. What stops it with
# systemctl or pg_ctlcluster still stops it.
[Service]
Restart=on-failure
RestartSec=30s
# The unit of the package does not count how PostgreSQL itself ended as a failure, but it does
# count that nothing was left to stop. So the two are told apart by how PostgreSQL ended.
RestartForceExitStatus=1 2 3 SIGABRT SIGBUS SIGFPE SIGILL SIGKILL SIGSEGV
RestartPreventExitStatus=0
OOMPolicy=continue
EOF
}

# --- PgBouncer ---

# Whether max_db_client_connections and max_user_client_connections are known to it: 1.24 and newer.
redgres_pgbouncer_counts_clients() {
  local program text
  # Debian and Ubuntu have it in one of the two, AlmaLinux in the first.
  for program in "${REDGRES_PGBOUNCER_BIN:-/usr/bin/pgbouncer}" /usr/sbin/pgbouncer; do
    [[ ! -x "${program}" ]] || break
  done
  text="$("${program}" --version 2>/dev/null </dev/null)" || return 1
  [[ "${text}" =~ PgBouncer\ ([0-9]+)\.([0-9]+) ]] || return 1
  ((BASH_REMATCH[1] > 1 || (BASH_REMATCH[1] == 1 && BASH_REMATCH[2] >= 24)))
}

# The file of PgBouncer comes in, and goes out with the limits. A line counts as chosen by
# the owner unless it is exactly the one that the installer wrote up to 1.5.1. What was
# changed once is marked and never changed again. ARG: CONNECTIONS that PostgreSQL takes
redgres_pgbouncer_fit() {
  local pool=5 clients=''
  (($1 < 200)) || pool=8
  ! redgres_pgbouncer_counts_clients || clients=400
  /usr/bin/awk -v pool="${pool}" -v clients="${clients}" '
    function name(line) {
      if (line !~ /^[ \t]*[a-z_]+[ \t]*=/) return ""
      gsub(/^[ \t]+|[ \t]*=.*$/, "", line)
      return line
    }
    function add(key, value) { if (!(key in have)) print key " = " value }
    function ours(line) { return line == "max_client_conn = 200" || line == "default_pool_size = 20" }
    {
      line[NR] = $0
      if ($0 ~ /^[ \t]*\[/) section = $0
      if ($0 ~ /^; Redgres chose the numbers below/) done = 1
      if ($0 ~ /^[ \t]*([;#]|$)/) next
      if (section ~ /\[(databases|users)\]/) {
        # The owner gave a database or a user a pool of its own.
        if ($0 ~ /[^a-z_]pool_size[ \t]*=/) own = 1
        if (section ~ /databases/ && $0 ~ /^[ \t]*"?postgres"?[ \t]*=/) asks = 1
        if (section ~ /databases/ && $0 ~ /^[ \t]*\*[ \t]*=/) all = NR
        next
      }
      have[name($0)] = 1
      if (name($0) == "listen_port") port = NR
      if (ours($0)) old = 1
    }
    END {
      # PgBouncer asks for the passwords of all clients here, as the console. With more than two
      # connections it could use up those that are kept free for the console. The ceiling is there
      # because without one the ceiling of every database would count, and it counts for all users
      # together: whoever fills it here keeps everybody else from signing in.
      if (!done && !asks && all) {
        entry = line[all]
        sub(/^[ \t]*\*/, "postgres", entry)
        gsub(/[ \t]+(pool_size|max_db_connections)[ \t]*=[ \t]*[^ \t]+/, "", entry)
        line[all] = line[all] "\n" entry " pool_size=2 max_db_connections=100"
      }
      if (!old) done = 1
      for (i = 1; i <= NR; i++) {
        if (!done && ours(line[i]) && !noted++) {
          print "; Redgres chose the numbers below for this server. Change them as you like: neither an"
          print "; update nor an installation changes them again."
        }
        if (!done && line[i] == "max_client_conn = 200") {
          print "max_client_conn = 1000"
          # Of a database and of a user, who can name other databases, too.
          if (clients != "") {
            add("max_db_client_connections", clients)
            add("max_user_client_connections", clients)
          }
        } else if (!done && line[i] == "default_pool_size = 20") {
          print "default_pool_size = " pool
          # One more, for a second user of the same database. It would count for the pools of the
          # owner, too, and make them smaller.
          if (!own) add("max_db_connections", pool + 1)
        } else print line[i]
        # All clients come back at the same moment when PgBouncer restarts. It lets one after the
        # other in, and with its usual 128 places Linux turns the others away, who knock again after
        # a second or more. No number of the owner, so it does not depend on the mark above.
        if (i == port) add("listen_backlog", 1024)
      }
    }'
}

# The file of PgBouncer comes in, and goes out with the lines of FRESH that it does not have
# in any form. ARG: FRESH, the text of a new one
redgres_pgbouncer_complete() {
  FRESH="$1" /usr/bin/awk '
    function name(line) {
      if (line !~ /^[ \t]*[a-z_]+[ \t]*=/) return ""
      gsub(/^[ \t]+|[ \t]*=.*$/, "", line)
      return line
    }
    { line[NR] = $0; have[name($0)] = 1 }
    END {
      count = split(ENVIRON["FRESH"], fresh, "\n")
      for (i = 1; i <= NR; i++) {
        print line[i]
        if (line[i] != "[pgbouncer]" || section++) continue
        for (j = 1; j <= count; j++) if (name(fresh[j]) != "" && !(name(fresh[j]) in have)) print fresh[j]
      }
    }'
}

# A power cut could leave the file with nothing in it, up to 1.5.1. PgBouncer does not start
# then, and the websites behind it are down. Prints a new one: with the certificate of the
# domain, and open to other computers, where that was so. ARG: FOLDER of the file
redgres_pgbouncer_anew() {
  local open=0
  ! redgres_database_open || [[ ! -s "$1/redgres-hba.conf" ]] || open=1
  if [[ -s "$1/redgres-fullchain.pem" && -s "$1/redgres-privkey.pem" ]]; then
    redgres_pgbouncer_ini '' "${open}" | /usr/bin/sed -e "s|^client_tls_cert_file = .*|client_tls_cert_file = $1/redgres-fullchain.pem|" \
      -e "s|^client_tls_key_file = .*|client_tls_key_file = $1/redgres-privkey.pem|"
  else
    redgres_pgbouncer_ini '' "${open}"
  fi
}

# A place for every client and for every connection to PostgreSQL. systemd gives a service
# 1024 of them, and PgBouncer does not ask for more.
redgres_pgbouncer_room() {
  redgres_write_drop_in pgbouncer.service <<'EOF'
# Redgres (ADR-033): each connection takes one, and the usual 1024 are less than its limits.
[Service]
LimitNOFILE=8192
EOF
}

# --- the sign-in of PgBouncer itself ---

# PgBouncer asks PostgreSQL for the passwords of its clients, as the role of the console, and gives
# the password of that role in clear to every server that wants it so. Up to 1.6.2 it did so over
# TCP: whoever listened on port 5432 while PostgreSQL was down had it. Nobody else can open a
# socket in the folder of PostgreSQL. So the questions go through a database of their own there.
# ARG: the file of PgBouncer. Leaves everything as it was when the sign-in there does not work.
redgres_pgbouncer_lookup() {
  local ini="$1" text next
  text="$(redgres_read_file "${ini}")" || return 0
  next="$(redgres_pgbouncer_by_socket <<<"${text}")" || return 0
  [[ -n "${next}" && "${next}" != "${text}" ]] || return 0
  if redgres_postgres_lets_ask; then
    if redgres_pgbouncer_takes "${ini}" "${next}"; then
      redgres_log 'PgBouncer: asks PostgreSQL for passwords over the socket, where no other program can answer'
      return 0
    fi
    redgres_pgbouncer_takes "${ini}" "${text}" || true
  fi
  redgres_log 'the sign-in of PgBouncer over the socket of PostgreSQL: NOT set up. It still uses port 5432, and whoever takes that port while PostgreSQL is down can get the password of redgres_admin. Everything runs as before; run the same command with --repair to try again'
}

# The file of PgBouncer comes in, and goes out with that database, if PostgreSQL is where the
# installer puts it. An entry of the owner for postgres leads elsewhere on purpose.
redgres_pgbouncer_by_socket() {
  /usr/bin/awk -v entry="redgres-lookup = host=$(redgres_postgres_socket_dir) port=5432 dbname=postgres pool_size=2 max_db_connections=100" '
    function here(text) { return text ~ /=[ \t]*host=127\.0\.0\.1 port=5432([ \t]|$)/ }
    {
      line[NR] = $0
      if ($0 ~ /^[ \t]*\[/) section = $0
      if ($0 == "auth_user = redgres_admin" || $0 == "auth_dbname = postgres") asks++
      if (section !~ /\[databases\]/) next
      if ($0 ~ /^[ \t]*\*[ \t]*=/) all = here($0) ? NR : 0
      if ($0 ~ /^[ \t]*"?postgres"?[ \t]*=/ && !here($0)) other = 1
      if ($0 ~ /^[ \t]*"?redgres-lookup"?[ \t]*=/) have = 1
    }
    END {
      fits = asks == 2 && all && !other
      for (i = 1; i <= NR; i++) {
        if (fits && line[i] == "auth_dbname = postgres") print "auth_dbname = redgres-lookup"
        else print line[i]
        if (fits && !have && i == all) {
          print "; For Redgres: here PgBouncer asks for the passwords of its clients."
          print entry
        }
      }
    }'
}

# ARGS: FILE TEXT. Whether a PgBouncer that runs gets into PostgreSQL with this text as its file.
redgres_pgbouncer_takes() {
  local i
  printf '%s\n' "$2" | redgres_write_file "$1" "$(/usr/bin/stat -c %a "$1")" "$(/usr/bin/stat -c %U:%G "$1")" || return 1
  systemctl is-active --quiet pgbouncer.service || return 0
  systemctl reload pgbouncer.service || return 1
  [[ "$2" == *$'\nauth_dbname = redgres-lookup'* ]] || return 0
  for ((i = 0; i < 10; i++)); do
    ! redgres_admin_signs_in "$(redgres_pgbouncer_run_dir)" 6432 redgres-lookup || return 0
    /usr/bin/sleep 1
  done
  return 1
}

# PostgreSQL lets nobody but the account of the same name in over its socket. One line changes
# that for this role and this database, and has to come first, because the first that fits counts.
redgres_postgres_lets_ask() {
  local file text mode i
  ! redgres_admin_signs_in "$(redgres_postgres_socket_dir)" 5432 postgres || return 0
  file="$(redgres_postgres_ask 'SHOW hba_file')" || return 1
  # PostgreSQL names the file, so root writes only where PostgreSQL could do it itself.
  [[ "${file}" == /*/pg_hba.conf && "$(redgres_folder_account "${file%/*}")" == postgres ]] || return 1
  mode="$(/usr/bin/stat -c %a -- "${file}")" && [[ "$(/usr/bin/stat -c %s -- "${file}")" -lt 1000000 ]] || return 1
  text="$(redgres_read_file "${file}")" && [[ -n "${text}" ]] || return 1
  if ! redgres_file_has_line "${file}" "${REDGRES_LOOKUP_RULE}"; then
    printf '%s\n%s\n%s\n' '# For Redgres: here PgBouncer asks for the passwords of its clients.' "${REDGRES_LOOKUP_RULE}" "${text}" |
      redgres_write_file "${file}" "${mode}" postgres:postgres || return 1
  fi
  [[ "$(redgres_postgres_ask 'SELECT pg_reload_conf()')" == t ]] || return 1
  for ((i = 0; i < 10; i++)); do
    ! redgres_admin_signs_in "$(redgres_postgres_socket_dir)" 5432 postgres || return 0
    /usr/bin/sleep 1
  done
  printf '%s\n' "${text}" | redgres_write_file "${file}" "${mode}" postgres:postgres || true
  redgres_postgres_ask 'SELECT pg_reload_conf()' >/dev/null || true
  return 1
}

REDGRES_LOOKUP_RULE='local postgres redgres_admin scram-sha-256'

# ARGS: FOLDER PORT DATABASE. Over the socket there, as the account of PgBouncer, which does not
# take PGOPTIONS.
redgres_admin_signs_in() {
  local password
  password="$(redgres_first_line "$(redgres_etc_dir)/postgres.pass")"
  [[ -n "${password}" ]] || return 1
  PGPASSWORD="${password}" PGREQUIREAUTH=scram-sha-256 PGCONNECT_TIMEOUT=5 /usr/bin/timeout 10 \
    /usr/sbin/runuser -u "$(redgres_pgbouncer_account)" -- /usr/bin/psql -wXAtq -h "$1" -p "$2" -U redgres_admin -d "$3" -v ON_ERROR_STOP=1 \
    -c "BEGIN; SET LOCAL search_path=pg_catalog; SELECT usename FROM pgbouncer.user_search(''); COMMIT" </dev/null >/dev/null 2>&1
}

# The settings of the PgBouncer that runs, one in a line: NAME|VALUE|...
redgres_pgbouncer_config() {
  PGPASSWORD="$(redgres_first_line "$(redgres_etc_dir)/postgres.pass")" PGREQUIREAUTH=scram-sha-256 PGCONNECT_TIMEOUT=5 /usr/bin/timeout 10 \
    /usr/sbin/runuser -u "$(redgres_pgbouncer_account)" -- /usr/bin/psql -wXAtq -h "$(redgres_pgbouncer_run_dir)" -p 6432 -U redgres_admin -d pgbouncer \
    -c 'SHOW CONFIG' </dev/null 2>/dev/null
}

# --- both ---

# ARG: UNIT. Stdin becomes the file of Redgres beside that unit of a package.
redgres_write_drop_in() {
  local dir
  dir="$(redgres_systemd_unit_dir)/$1.d"
  /usr/bin/install -d -m 0755 "${dir}" && redgres_write_file "${dir}/redgres.conf" 644 root || return 1
  # SELinux knows the folder of PostgreSQL by its name, and gives it a label of its own.
  ! declare -F redgres_rhel_restore_labels >/dev/null || redgres_rhel_restore_labels "${dir}"
}

# For a server that an older version installed. PostgreSQL and PgBouncer run meanwhile: both
# read their files again, and neither restarts.
redgres_update_limits() {
  local targets major ini text next pid empty=0 lock="${REDGRES_ACCESS_LOCK_DIR:-/run/redgres-access}"
  targets="$(redgres_etc_dir)/tls-targets"
  [[ -f "${targets}" ]] || return 0
  major="$(/usr/bin/sed -n 's#^postgres_cluster=\([0-9]*\)/main$#\1#p' "${targets}")"
  [[ -n "${major}" ]] || return 0
  # The access job and the certificate change the same files and hold this lock meanwhile.
  /usr/bin/install -d -m 0700 "${lock}" || return 1
  exec 9>"${lock}/lock" || return 1
  /usr/bin/flock -w 300 9 || return 1
  redgres_postgres_comes_back "${major}" || return 1
  if /usr/bin/grep -qx 'pgbouncer=1' "${targets}"; then
    redgres_pgbouncer_room || return 1
    # The one that runs gets the room at once, unless this server is itself a container that
    # may not do that. After a restart the unit gives it.
    pid="$(systemctl show -p MainPID --value pgbouncer.service)" || pid=0
    [[ ! "${pid}" =~ ^[1-9][0-9]*$ ]] || /usr/bin/prlimit --pid "${pid}" --nofile=8192: 2>/dev/null || true
  fi
  systemctl daemon-reload || return 1
  redgres_postgres_keeps_console || return 1
  redgres_postgres_limits "${major}" || return 1
  [[ "$(redgres_postgres_ask 'SELECT pg_reload_conf()')" == t ]] || return 1
  /usr/bin/grep -qx 'pgbouncer=1' "${targets}" || return 0
  ini="${REDGRES_PGBOUNCER_INI:-/etc/pgbouncer/pgbouncer.ini}"
  if [[ -f "${ini}" && ! -s "${ini}" ]]; then
    empty=1
    text="$(redgres_pgbouncer_anew "${ini%/*}")" || return 1
  else
    redgres_file_has_line "${ini}" 'auth_user = redgres_admin' || return 0
    text="$(redgres_read_file "${ini}")" || return 1
  fi
  next="$(redgres_pgbouncer_fit "$(redgres_postgres_connections)" <<<"${text}")" || return 1
  [[ -n "${next}" ]] || return 1
  if [[ "${next}" != "${text}" ]]; then
    printf '%s\n' "${next}" | redgres_write_file "${ini}" "$(/usr/bin/stat -c %a "${ini}")" "$(/usr/bin/stat -c %U:%G "${ini}")" || return 1
  fi
  if [[ "${empty}" -eq 1 ]]; then
    redgres_log "PgBouncer: ${ini} was empty, as a power cut can leave it. It is written anew, without what you may have changed in it yourself"
    systemctl restart pgbouncer.service || return 1
    redgres_pgbouncer_lookup "${ini}"
    return 0
  fi
  # Also when nothing changed: a run before this one may have ended after the file was written.
  ! systemctl is-active --quiet pgbouncer.service || systemctl reload pgbouncer.service || return 1
  [[ "${next}" == "${text}" ]] ||
    redgres_log "PgBouncer: the limits for many websites are in ${ini}"
  redgres_pgbouncer_lookup "${ini}"
}

# The owner decides when PostgreSQL and PgBouncer restart, so the end of an update says that one
# waits.
redgres_limits_notice() {
  local waits major
  major="$(/usr/bin/sed -n 's#^postgres_cluster=\([0-9]*\)/main$#\1#p' "$(redgres_etc_dir)/tls-targets" 2>/dev/null)" || return 0
  [[ -n "${major}" ]] || return 0
  waits="$(redgres_postgres_ask "SELECT string_agg(name, ', ' ORDER BY name) FROM pg_settings WHERE pending_restart")" || waits=''
  [[ -z "${waits}" ]] ||
    printf '%s\n' "NOTICE: some settings of PostgreSQL count from its next restart: ${waits}." \
      'Nothing is wrong until then. Restart it when a pause of some seconds suits you: in the console under' \
      "Updates and clean-up, or with: systemctl restart $(redgres_postgres_unit "${major}")"
  redgres_pgbouncer_notice || true
}

# The room for clients that come at the same moment is the only limit that a reload does not
# give to the PgBouncer that runs.
redgres_pgbouncer_notice() {
  local wants runs
  /usr/bin/grep -qx 'pgbouncer=1' "$(redgres_etc_dir)/tls-targets" || return 0
  wants="$(redgres_read_file "${REDGRES_PGBOUNCER_INI:-/etc/pgbouncer/pgbouncer.ini}" | /usr/bin/sed -n 's/^listen_backlog *= *\([0-9][0-9]*\) *$/\1/p')"
  runs="$(redgres_pgbouncer_config | /usr/bin/sed -n 's/^listen_backlog|\([0-9][0-9]*\)|.*/\1/p')"
  [[ -n "${wants}" && -n "${runs}" && "${wants}" != "${runs}" ]] || return 0
  printf '%s\n' "NOTICE: PgBouncer has room for ${wants} clients that connect at the same moment from its next restart, and for ${runs} until then." \
    'Nothing is wrong until then. A restart cuts its clients off for some seconds. Do it when that suits you:' \
    'in the console under Updates and clean-up, or with: systemctl restart pgbouncer.service'
}
