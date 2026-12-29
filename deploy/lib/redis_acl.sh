#!/usr/bin/env bash
# Redis ACL users kept in a file so they survive a Redis restart (contract C5).
# Fresh installs start with the file; `redis-acl-persist` moves an older host to
# it. ACL lines hold password hashes: they are never printed or logged.
set -euo pipefail

redgres_etc_dir() {
  printf '%s' "${REDGRES_ETC_DIR:-/etc/redgres}"
}

# With REDGRES_DOCKER_LIMIT it has only that many seconds. Docker, and a Redis that somebody asks
# through it, can take a question and say nothing, and an update must not wait for that.
redgres_docker() {
  ${REDGRES_DOCKER_LIMIT:+/usr/bin/timeout -k 5 "${REDGRES_DOCKER_LIMIT}"} /usr/bin/docker "$@"
}

redgres_redis_password_hash() {
  local digest
  redgres_ensure_trusted_sha256sum || return 1
  digest="$(printf '%s' "$1" | "${REDGRES_SHA256SUM_BIN}" "${REDGRES_SHA256SUM_PREFIX_ARGS[@]}")" || return 1
  digest="${digest%% *}"
  [[ "${digest}" =~ ^[0-9a-f]{64}$ ]] || return 1
  printf '%s' "${digest}"
}

redgres_redis_default_acl_line() {
  local hash
  hash="$(redgres_redis_password_hash "$1")" || return 1
  printf 'user default on #%s ~* &* +@all\n' "${hash}"
}

# Writes stdin to <root>/redis/data/users.acl. The app user owns <root>, so no
# path component may be a symlink. The rename keeps the file complete at all times.
redgres_write_redis_acl_file() {
  local root="${REDGRES_VAR_DIR:-/var/lib/redgres}"
  local content
  content="$(/usr/bin/cat)"
  [[ -n "${content}" ]] || return 1
  /usr/bin/python3 - "${root}" "${REDGRES_REDIS_UID:-999}" "${REDGRES_REDIS_GID:-999}" 3<<<"${content}" <<'PY'
import os
import secrets
import sys

root, uid, gid = sys.argv[1], int(sys.argv[2]), int(sys.argv[3])
with os.fdopen(3, "rb") as source:
    content = source.read()
flags = os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW | os.O_CLOEXEC
fds = [os.open(root, flags)]
try:
    for name in ("redis", "data"):
        fds.append(os.open(name, flags, dir_fd=fds[-1]))
    data_fd = fds[-1]
    tmp = ".users.acl." + secrets.token_hex(8)
    fd = os.open(tmp, os.O_WRONLY | os.O_CREAT | os.O_EXCL | os.O_NOFOLLOW, 0o600, dir_fd=data_fd)
    try:
        with os.fdopen(fd, "wb") as out:
            os.fchown(out.fileno(), uid, gid)
            os.fchmod(out.fileno(), 0o600)
            out.write(content)
            out.flush()
            os.fsync(out.fileno())
        os.rename(tmp, "users.acl", src_dir_fd=data_fd, dst_dir_fd=data_fd)
    except BaseException:
        os.unlink(tmp, dir_fd=data_fd)
        raise
finally:
    for fd in reversed(fds):
        os.close(fd)
PY
}

redgres_redis_acl_file_exists() {
  local file="${REDGRES_VAR_DIR:-/var/lib/redgres}/redis/data/users.acl"
  [[ -e "${file}" || -L "${file}" ]]
}

redgres_redis_acl_configured() {
  /usr/bin/grep -q '^aclfile /data/users\.acl$' "$(redgres_etc_dir)/redis.conf" 2>/dev/null
}

# Commands on stdin, run as the default user. The password goes through stdin,
# never argv. ARGS: CONTAINER
redgres_redis_cli() {
  local container="$1" pass out
  pass="$(/usr/bin/cat "$(redgres_etc_dir)/redis.pass")" || return 1
  [[ -n "${pass}" ]] || return 1
  out="$({ printf 'AUTH "%s"\n' "${pass}"; /usr/bin/cat; } |
    REDGRES_DOCKER_LIMIT=20 redgres_docker exec -i "${container}" redis-cli -h 127.0.0.1 --raw --no-auth-warning 2>/dev/null)" || return 1
  [[ "${out%%$'\n'*}" == 'OK' && "${out}" == *$'\n'* ]] || return 1
  printf '%s\n' "${out#*$'\n'}"
}

# Every live user, one sorted ACL line each. Fails unless the list is complete
# enough to be used as an ACL file.
redgres_redis_live_users() {
  local users
  users="$(printf 'ACL LIST\n' | redgres_redis_cli "$1")" || return 1
  printf '%s\n' "${users}" | /usr/bin/awk '
    $1 != "user" || NF < 3 { bad = 1 }
    $2 == "default" { found++ }
    END { exit (bad || found != 1) ? 1 : 0 }' || return 1
  printf '%s\n' "${users}" | LC_ALL=C /usr/bin/sort
}

redgres_redis_acl_save() {
  [[ "$(printf 'ACL SAVE\n' | redgres_redis_cli "$1" || true)" == 'OK' ]]
}

redgres_redis_uses_acl_file() {
  [[ "$(printf 'CONFIG GET aclfile\n' | redgres_redis_cli "$1" || true)" == $'aclfile\n/data/users.acl' ]]
}

# requirepass is ignored next to an ACL file, so it is replaced, not kept.
redgres_redis_conf_with_aclfile() {
  /usr/bin/awk '
    /^[[:space:]]*(requirepass|aclfile)[[:space:]]/ { next }
    { print }
    END { print "aclfile /data/users.acl" }' "$1"
}

# ACL LIST lines as SETUSER commands. Every token is quoted because redis-cli
# would otherwise interpret quotes or backslashes inside a key pattern.
redgres_redis_setuser_commands() {
  /usr/bin/awk '
    $1 == "user" && $2 != "default" {
      count = split($0, token, " ")
      line = "ACL SETUSER"
      for (i = 2; i <= count; i++) {
        value = token[i]
        gsub(/\\/, "\\\\", value)
        gsub(/"/, "\\\"", value)
        line = line " \"" value "\""
        if (i == 2) line = line " \"reset\""
      }
      print line
    }'
}

# The owner joins Redis to a network of Docker for each website, and the compose file does not
# know of them (ADR-029, point 12).
redgres_redis_networks() {
  redgres_docker inspect -f '{{range $name, $_ := .NetworkSettings.Networks}}{{$name}} {{end}}' redgres-redis 2>/dev/null || true
}

redgres_redis_recreate() {
  local network
  # Asked once: after an error this runs again, and then there may be no container to ask.
  : "${REDGRES_REDIS_NETWORKS:=$(redgres_redis_networks)}"
  redgres_run_quiet 'redis compose' redgres_docker compose -f "$(redgres_etc_dir)/redis-compose.yml" up -d --force-recreate redis || return 1
  for network in ${REDGRES_REDIS_NETWORKS}; do
    # Docker refuses those that it is in already.
    redgres_docker network connect "${network}" redgres-redis >/dev/null 2>&1 || true
  done
}

# Starts a throwaway Redis from the same image with the new config and user file
# and requires the identical user list, before the real Redis is touched.
redgres_redis_check_acl_copy() {
  local work="$1" image name='redgres-redis-aclcheck' i got rc=1
  image="$(redgres_docker inspect -f '{{.Config.Image}}' redgres-redis)" || return 1
  redgres_docker rm -f -v "${name}" >/dev/null 2>&1 || true
  redgres_run_quiet 'redis user file check' redgres_docker run -d --name "${name}" --network none -e SKIP_FIX_PERMS=1 \
    -v "${work}/redis.conf:/usr/local/etc/redis/redis.conf:ro" -v "${work}/users.acl:/data/users.acl:ro" \
    "${image}" redis-server /usr/local/etc/redis/redis.conf --appendonly no --save '' || return 1
  for ((i = 0; i < 20; i++)); do
    if got="$(redgres_redis_live_users "${name}")"; then
      [[ "${got}" != "$(/usr/bin/cat "${work}/users.acl")" ]] || rc=0
      break
    fi
    /usr/bin/sleep 1
  done
  redgres_docker rm -f -v "${name}" >/dev/null 2>&1 || true
  return "${rc}"
}

redgres_redis_acl_restore() {
  local work="$1" conf after
  conf="$(redgres_etc_dir)/redis.conf"
  redgres_log 'restoring the previous Redis configuration'
  /usr/bin/mv -fT -- "${conf}.before-acl" "${conf}" || return 1
  redgres_redis_recreate || return 1
  # Subshell: these helpers exit on failure, and the users still need checking.
  ( redgres_wait_redis_container && redgres_redis_health ) || return 1
  redgres_redis_setuser_commands <"${work}/users.acl" | redgres_redis_cli redgres-redis >/dev/null || true
  after="$(redgres_redis_live_users redgres-redis)" || return 1
  [[ "${after}" == "$(/usr/bin/cat "${work}/users.acl")" ]]
}

redgres_redis_acl_on_exit() {
  local rc="$1"
  trap - EXIT HUP INT TERM
  redgres_docker rm -f -v redgres-redis-aclcheck >/dev/null 2>&1 || true
  if [[ "${REDGRES_REDIS_ACL_SWITCHED:-0}" == '1' ]]; then
    if redgres_redis_acl_restore "${REDGRES_REDIS_ACL_WORK}"; then
      redgres_log 'nothing changed: the previous configuration and every Redis user are back'
    else
      redgres_log "Redis could not be restored completely. The exported users (password hashes) are in ${REDGRES_REDIS_ACL_WORK}/users.acl; the old configuration is $(redgres_etc_dir)/redis.conf or redis.conf.before-acl"
      REDGRES_REDIS_ACL_WORK=''
    fi
  fi
  if [[ "${REDGRES_REDIS_ACL_APP_ACTIVE:-0}" == '1' ]]; then
    systemctl start redgres.service >/dev/null 2>&1 || redgres_log 'redgres.service did not start again; run: systemctl start redgres'
  fi
  [[ -z "${REDGRES_REDIS_ACL_WORK}" ]] || /usr/bin/rm -rf -- "${REDGRES_REDIS_ACL_WORK}"
  exit "${rc}"
}

redgres_redis_acl_persist() {
  local etc file work users count
  etc="$(redgres_etc_dir)"
  for file in "${etc}/redis.conf" "${etc}/redis.pass" "${etc}/redis-compose.yml"; do
    [[ -f "${file}" && ! -L "${file}" ]] || redgres_die 'this host has no Redis installed by Redgres; nothing was changed'
  done
  if redgres_redis_acl_configured && redgres_redis_uses_acl_file redgres-redis; then
    redgres_redis_acl_save redgres-redis || redgres_die 'Redis uses the user file but cannot write it; check /var/lib/redgres/redis/data'
    redgres_log 'Redis users are already kept in a file; nothing was changed'
    return 0
  fi
  if /usr/bin/grep -Eq '^[[:space:]]*(user|include)[[:space:]]' "${etc}/redis.conf"; then
    redgres_die "${etc}/redis.conf has its own user or include lines, which do not work with a user file; nothing was changed"
  fi

  redgres_state_prepare_dir
  work="$(/usr/bin/mktemp -d "$(redgres_state_dir)/redis-acl.XXXXXX")" || redgres_die 'no work directory; nothing was changed'
  REDGRES_REDIS_ACL_WORK="${work}"
  REDGRES_REDIS_ACL_SWITCHED=0
  REDGRES_REDIS_ACL_APP_ACTIVE=0
  trap 'redgres_redis_acl_on_exit "$?"' EXIT
  trap 'exit 129' HUP
  trap 'exit 130' INT
  trap 'exit 143' TERM

  # The app is the only thing that edits these users; stop it so none is missed.
  if command -v systemctl >/dev/null 2>&1 && systemctl is-active --quiet redgres.service; then
    REDGRES_REDIS_ACL_APP_ACTIVE=1
    systemctl stop redgres.service >/dev/null 2>&1 || redgres_die 'redgres.service could not be stopped; nothing was changed'
  fi
  users="$(redgres_redis_live_users redgres-redis)" || redgres_die 'the live Redis users could not be read (is Redis running?); nothing was changed'
  printf '%s\n' "${users}" >"${work}/users.acl"
  redgres_redis_conf_with_aclfile "${etc}/redis.conf" >"${work}/redis.conf"
  redgres_redis_own_file "${work}/users.acl"
  redgres_redis_own_file "${work}/redis.conf"
  redgres_redis_check_acl_copy "${work}" || redgres_die 'a test Redis did not load the same users from the file; nothing was changed'

  redgres_docker exec -i -u 999:999 redgres-redis sh -c 'umask 077; cat >/data/.users.acl.new && mv -f /data/.users.acl.new /data/users.acl' <"${work}/users.acl" ||
    redgres_die 'the user file could not be written; nothing was changed'
  # A killed earlier run can have switched the file already; keep its backup then.
  if ! redgres_redis_acl_configured || [[ ! -f "${etc}/redis.conf.before-acl" ]]; then
    /usr/bin/cp --preserve=mode,ownership -- "${etc}/redis.conf" "${etc}/redis.conf.before-acl"
  fi
  REDGRES_REDIS_ACL_SWITCHED=1
  /usr/bin/cp --preserve=mode,ownership -- "${work}/redis.conf" "${etc}/redis.conf.next"
  /usr/bin/mv -fT -- "${etc}/redis.conf.next" "${etc}/redis.conf"
  redgres_redis_recreate || redgres_die 'Redis could not be recreated'
  redgres_wait_redis_container
  redgres_redis_health
  redgres_redis_uses_acl_file redgres-redis || redgres_die 'Redis did not pick up the user file'
  [[ "$(redgres_redis_live_users redgres-redis)" == "${users}" ]] || redgres_die 'the Redis users changed during the switch'
  redgres_redis_acl_save redgres-redis || redgres_die 'Redis cannot write the user file'
  REDGRES_REDIS_ACL_SWITCHED=0
  /usr/bin/rm -f -- "${etc}/redis.conf.before-acl"
  count="$(printf '%s\n' "${users}" | /usr/bin/awk '$2 != "default"' | /usr/bin/awk 'END { print NR }')"
  redgres_log "Redis users now survive a restart: ${count} user(s) verified before and after"
}

redgres_redis_own_file() {
  /usr/bin/chown 999:999 "$1"
  /usr/bin/chmod 600 "$1"
}

# Printed after an app update; Redis is never restarted by an update.
redgres_redis_acl_notice() {
  local installer="$1"
  [[ -f "$(redgres_etc_dir)/redis.conf" && -f "$(redgres_etc_dir)/redis-compose.yml" ]] || return 0
  redgres_redis_acl_configured && return 0
  if ! /usr/bin/grep -qs 'redis-acl-persist' "${installer}"; then
    installer="${script_dir:-<redgres checkout>/deploy}/install.sh"
  fi
  cat <<EOF

NOTICE: Redis users on this host are kept in memory only. They disappear the
next time Redis restarts, including a server reboot. To keep them, run once
(Redis restarts for a few seconds; every user is checked before and after):
  $(redgres_sudo)${installer} redis-acl-persist

EOF
}
