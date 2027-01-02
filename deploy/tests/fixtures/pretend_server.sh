#!/usr/bin/env bash
# progress_test.py puts this behind the last library in a copy of the installer. Then
# deploy/install.sh runs as it is, with its options, questions, screen, log and journal,
# and everything that would change the server only takes a moment. It works in PRETEND.
#   PRETEND_NAP    how long a moment is
#   PRETEND_FAIL   the step whose command fails, once
#   PRETEND_OLD    1 for a release that does not know setup-link
#   PRETEND_NEWS   how many updates wait: some (default) or none
#   PRETEND_INSTALLED  pgbouncer for a server that has its own
#   PRETEND_FREE   how many MB of the disk are free
# shellcheck disable=SC2034,SC2154

pretend() { # TEXT [PERMILLE NOTE]
  # What some program could write by mistake. All of it goes through redgres_run_quiet
  # or, with the screen, to the log.
  ! redgres_live || printf '%s\npassword=canary-in-the-output\n' "$1"
  [[ -z "${2:-}" ]] || redgres_work "$2" "$3"
  /usr/bin/sleep "${PRETEND_NAP:-0.05}"
}

pretend_step() {
  local step
  step="$(redgres_journal_get stage || true)"
  if [[ "${step}" == "${PRETEND_FAIL:-}" && ! -e "${PRETEND}/failed" ]]; then
    : >"${PRETEND}/failed"
    # What Docker says when the network is gone.
    [[ "${step}" != redis ]] || redgres_run_quiet "$1" /bin/sh -c 'echo " redis Error failed to resolve reference"; echo "Error response from daemon: failed to resolve reference \"docker.io/library/redis@sha256:7d1e4ce8b9395088377ab382d1f6cfdbd13b3690795198a0399ab8d683064d6d\": failed to do request: Head \"https://registry-1.docker.io/v2/library/redis/manifests/sha256:7d1e4ce8b9395088377ab382d1f6cfdbd13b3690795198a0399ab8d683064d6d\": dial tcp: lookup registry-1.docker.io: no such host"; exit 1' ||
      redgres_die "$1 failed"
    redgres_run_quiet "$1" /bin/sh -c 'echo "Reading package lists"; echo "password=canary-of-a-failure"; echo "E: Could not resolve host: download.example.org"; exit 100' ||
      redgres_die "$1 failed"
  fi
  redgres_run_quiet "$1" pretend "$@"
}

redgres_require_root() { :; }
redgres_read_os() {
  REDGRES_OS_ID=ubuntu REDGRES_OS_VERSION_ID=24.04 REDGRES_OS_CODENAME=noble REDGRES_OS_FAMILY=debian
}
redgres_require_amd64() { :; }
redgres_drop_dead_pgdg() { :; }
for name in redgres_refuse_foreign_postgres redgres_docker_preflight redgres_live_preflight_ports \
  redgres_maybe_set_hostname redgres_record_postgres_packages redgres_record_cloudflared_package redgres_record_repository \
  redgres_ensure_identity redgres_write_redis_conf redgres_write_redis_compose redgres_wait_docker redgres_wait_redis_container \
  redgres_redis_health redgres_redis_acl_save redgres_postgres_memory redgres_postgres_limits redgres_postgres_health redgres_write_redis_admin_url \
  redgres_write_tls_targets redgres_record_resolved_packages redgres_chown_app_state redgres_install_domain_runtime_units; do
  eval "${name}() { :; }"
done
redgres_refuse_foreign_pgbouncer() {
  [[ "${pgbouncer_mode} ${PRETEND_INSTALLED:-}" != 'fresh pgbouncer' ]] || redgres_die 'refusing --pgbouncer-mode fresh: pgbouncer is already installed'
}
redgres_refuse_small_server() {
  [[ "${PRETEND_FAIL:-}" != look ]] || redgres_die 'The disk is too full: /var/lib has 900 MB free, and Redgres needs 4 GB. Nothing was changed'
}

redgres_free_mb() { printf '%s' "${PRETEND_FREE:-50000}"; }
redgres_swap_plan() { return 1; }
redgres_make_swap() { :; }
redgres_docker() { return 1; }

# The real functions for apt-get, with a program that writes what the real one wrote.
REDGRES_APT_GET="${PRETEND}/apt-get"
redgres_package_candidate() { printf '1.26.2'; }
redgres_package_install() { pretend_step "apt-get install $1" && redgres_apt_get install -y "$1"; }
redgres_install_base_packages() { redgres_apt_get install -y base; }
redgres_enable_postgres_repository() { pretend 'the repository'; }
redgres_newest_postgres_common() { pretend 'postgresql-common'; }
redgres_install_docker_packages() { redgres_apt_get install -y docker.io; }

eval "as_installed_$(declare -f redgres_run_quiet)"
redgres_run_quiet() {
  [[ "$1" != 'docker '* ]] || return 0
  as_installed_redgres_run_quiet "$@"
}
redgres_pull_image() {
  local mb
  for mb in 3 17 38 52; do
    pretend "a layer of $1" "$((mb * 1000 / 53))" "downloading ${mb} of 53 MB"
    # Long enough to be seen by a test on a busy computer.
    [[ "${mb}" -ne 38 || "$1" != redis:* ]] || /usr/bin/sleep 1
  done
}
redgres_package_finish_interrupted() { :; }
redgres_compose_up() { pretend_step "$1"; }
redgres_ensure_postgres_cluster() { pretend_step 'pg_createcluster'; }
redgres_enable_postgres_loopback_ssl() { pretend 'TLS'; }
redgres_create_postgres_admin() { pretend 'the role'; }
redgres_configure_fresh_pgbouncer() { redgres_pgbouncer_listen=1 && pretend 'PgBouncer'; }
redgres_write_default_env() {
  redgres_remember_bootstrap_source
  printf 'REDGRES_BASE_URL=http://203.0.113.10:8989\nREDGRES_BOOTSTRAP_ALLOW_FROM=%s\n' \
    "${REDGRES_BOOTSTRAP_ALLOW_FROM:-${REDGRES_BOOTSTRAP_NOBODY:-}}" >"${REDGRES_ENV_FILE}"
}
redgres_ensure_redisinsight() { pretend_step 'Redis Insight'; }
redgres_ensure_pgadmin() { pretend 'pgAdmin'; }
redgres_install_bootstrap_firewall() { pretend 'the firewall'; }
redgres_install_domain_runtime() { redgres_apt_get install -y certbot; }
redgres_latest_release_version() { printf '%s' "${PRETEND_RELEASE:-1.5.0}"; }
redgres_download_release() { pretend "the release $1" 500 'downloading 6 of 12 MB' && REDGRES_RELEASE_ARCHIVE="${PRETEND}/release"; }
redgres_update_apply() { pretend_step 'the update'; }

redgres_finish_app_binary() { printf '%s/redgres' "${PRETEND}"; }
redgres_installed_app_version() { redgres_latest_release_version; }
redgres_service_started_at() { /usr/bin/date; }
redgres_port_used() { :; }
redgres_app_checks_bootstrap_source() { return 0; }
redgres_ufw_state() { printf '%s' "${PRETEND_FIREWALL:-off}"; }
redgres_pkg_version() { echo 'a complaint of the shell' >&2 && printf '1.0'; }
redgres_database_open() { return 1; }
redgres_owner_exists() { [[ -e "${PRETEND}/owner" ]]; }
redgres_ssh_client_ip_from_ancestors() { return 1; }
redgres_ssh_client_ip_from_who() { return 1; }
redgres_ssh_server_ip() { return 1; }
