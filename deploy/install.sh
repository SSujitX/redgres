#!/bin/bash -p
# Fail-closed installer dispatcher. OPS-001 / OPS-002 / OPS-003 / OPS-004 / OPS-005 / OPS-006 / OPS-007 Partial.
set -euo pipefail

case "$-" in
  *p*) ;;
  *)
    builtin printf '%s\n' 'installer must be executed directly or with /bin/bash -p' >&2
    exit 1
    ;;
esac

# Capture the caller's PATH as inventory input only. Installer implementation
# commands must resolve from this fixed, administrator-owned system path.
REDGRES_HOST_SEARCH_PATH="${PATH-}"
readonly REDGRES_HOST_SEARCH_PATH
# Only for what is drawn on the terminal: whether it shows more than ASCII.
REDGRES_CALLER_LOCALE="${LC_ALL:-${LC_CTYPE:-${LANG:-}}}"
# shellcheck disable=SC2034
readonly REDGRES_CALLER_LOCALE
PATH='/usr/sbin:/usr/bin:/sbin:/bin'
LC_ALL='C'
IFS=$' \t\n'
umask 077
export LC_ALL PATH
builtin hash -r
builtin unset BASH_ENV ENV CDPATH GLOBIGNORE BASH_COMPAT POSIXLY_CORRECT
builtin unset LD_PRELOAD LD_LIBRARY_PATH LD_AUDIT

redgres_bootstrap_die() {
  builtin printf '%s\n' "$*" >&2
  if [[ "$*" == 'installer source tree is not trusted' ]]; then
    builtin printf '%s\n' 'Every file and parent directory must belong to root and be writable by root only. Clone it as root, for example: sudo -i; umask 022; git clone https://github.com/SSujitX/redgres.git /root/redgres' >&2
  fi
  exit 1
}

# This batched validator intentionally exists before common.sh is sourced. It
# uses a non-symlink GNU or rust-coreutils binary (Ubuntu 24.04 /usr/bin/stat,
# Ubuntu 26.04 /usr/bin/gnustat or /usr/lib/cargo/bin/coreutils/coreutils).
# Keep the candidate list in sync with redgres_pick_coreutils_applet in common.sh.
redgres_bootstrap_pick_stat() {
  local candidate base
  REDGRES_STAT_BIN=''
  REDGRES_STAT_PREFIX_ARGS=()
  for candidate in \
    /usr/bin/stat \
    /usr/bin/gnustat \
    /usr/lib/cargo/bin/coreutils/stat \
    /usr/lib/cargo/bin/coreutils/coreutils \
    /usr/bin/coreutils
  do
    [[ -x "${candidate}" && -f "${candidate}" && ! -L "${candidate}" ]] || continue
    REDGRES_STAT_BIN="${candidate}"
    base="${candidate##*/}"
    if [[ "${base}" == 'coreutils' ]]; then
      REDGRES_STAT_PREFIX_ARGS=(stat)
    fi
    return 0
  done
  return 1
}

redgres_bootstrap_stat() {
  "${REDGRES_STAT_BIN}" "${REDGRES_STAT_PREFIX_ARGS[@]}" "$@"
}

redgres_bootstrap_validate_source_tree() {
  local trusted_entrypoint="$1"
  local trusted_script_dir="$2"
  shift 2
  local candidate component extra kind line mode owner
  local candidate_index
  local -a paths=("${trusted_entrypoint}")
  local -a kinds=('file')
  local -a metadata=()

  component="${trusted_entrypoint%/*}"
  [[ -n "${component}" ]] || component='/'
  while :; do
    paths+=("${component}")
    kinds+=('directory')
    [[ "${component}" == '/' ]] && break
    component="${component%/*}"
    [[ -n "${component}" ]] || component='/'
  done
  paths+=("${trusted_script_dir}/lib")
  kinds+=('directory')
  for candidate in "$@"; do
    paths+=("${candidate}")
    kinds+=('file')
  done

  redgres_bootstrap_pick_stat || redgres_bootstrap_die 'trusted stat is unavailable'
  for ((candidate_index = 0; candidate_index < ${#paths[@]}; candidate_index++)); do
    candidate="${paths[${candidate_index}]}"
    kind="${kinds[${candidate_index}]}"
    [[ "${candidate}" == /* && ! -L "${candidate}" ]] || redgres_bootstrap_die 'installer source tree is not trusted'
    case "${kind}" in
      file) [[ -f "${candidate}" ]] || redgres_bootstrap_die 'installer source tree is not trusted' ;;
      directory) [[ -d "${candidate}" ]] || redgres_bootstrap_die 'installer source tree is not trusted' ;;
    esac
  done

  builtin mapfile -t metadata < <(redgres_bootstrap_stat -Lc '%u %a' -- "${paths[@]}")
  [[ "${#metadata[@]}" -eq "${#paths[@]}" ]] || redgres_bootstrap_die 'installer source tree is not trusted'
  for line in "${metadata[@]}"; do
    builtin read -r owner mode extra <<< "${line}"
    [[ -z "${extra-}" && "${owner}" =~ ^[0-9]+$ && "${mode}" =~ ^[0-7]+$ ]] || redgres_bootstrap_die 'installer source tree is not trusted'
    if [[ "${EUID}" -eq 0 ]]; then
      [[ "${owner}" == '0' ]] || redgres_bootstrap_die 'installer source tree is not trusted'
    else
      [[ "${owner}" == '0' || "${owner}" == "${EUID}" ]] || redgres_bootstrap_die 'installer source tree is not trusted'
    fi
    (( (8#${mode} & 8#022) == 0 )) || redgres_bootstrap_die 'installer source tree is not trusted'
  done
}

entrypoint="${BASH_SOURCE[0]}"
case "${entrypoint}" in
  /*) ;;
  ./*) entrypoint="$(builtin pwd -P)/${entrypoint#./}" ;;
  */*) entrypoint="$(builtin pwd -P)/${entrypoint}" ;;
  *) redgres_bootstrap_die 'installer must be invoked by path' ;;
esac
case "${entrypoint}" in
  */./*|*/../*|*/.|*/..)
    redgres_bootstrap_die "installer entrypoint is not trusted"
    ;;
esac
entrypoint_dir="${entrypoint%/*}"
[[ -n "${entrypoint_dir}" ]] || entrypoint_dir='/'
script_dir="$(builtin cd -- "${entrypoint_dir}" && builtin pwd -P)" || redgres_bootstrap_die "installer source tree is not trusted"
[[ "${script_dir}" == "${entrypoint_dir}" ]] || redgres_bootstrap_die "installer source tree is not trusted"

source_files=(
  "${script_dir}/lib/common.sh"
  "${script_dir}/lib/ui.sh"
  "${script_dir}/lib/progress.sh"
  "${script_dir}/lib/config.sh"
  "${script_dir}/lib/inventory.sh"
  "${script_dir}/lib/cloudflare_inventory.sh"
  "${script_dir}/lib/tls_inventory.sh"
  "${script_dir}/lib/verify.sh"
  "${script_dir}/lib/release.sh"
  "${script_dir}/lib/postgres_plan.sh"
  "${script_dir}/lib/backup.sh"
  "${script_dir}/lib/postgres_extensions.sh"
  "${script_dir}/lib/pins.sh"
  "${script_dir}/lib/state.sh"
  "${script_dir}/lib/questions.sh"
  "${script_dir}/lib/redis_acl.sh"
  "${script_dir}/lib/platform.sh"
  "${script_dir}/lib/platform_rhel.sh"
  "${script_dir}/lib/mutate.sh"
  "${script_dir}/lib/limits.sh"
  "${script_dir}/lib/swap.sh"
  "${script_dir}/lib/app_install.sh"
  "${script_dir}/lib/finish.sh"
  "${script_dir}/lib/backup_units.sh"
  "${script_dir}/lib/helper_units.sh"
  "${script_dir}/lib/port_units.sh"
)
redgres_bootstrap_validate_source_tree "${entrypoint}" "${script_dir}" "${source_files[@]}"

source_fds=()
source_identity_paths=()
for source_file in "${source_files[@]}"; do
  exec {source_fd}<"${source_file}" || redgres_bootstrap_die 'installer source tree is not trusted'
  source_fds+=("${source_fd}")
  source_identity_paths+=("${source_file}" "/proc/self/fd/${source_fd}")
done

source_identity_metadata=()
builtin mapfile -t source_identity_metadata < <(redgres_bootstrap_stat -Lc '%u %a %d:%i' -- "${source_identity_paths[@]}")
[[ "${#source_identity_metadata[@]}" -eq "${#source_identity_paths[@]}" ]] || redgres_bootstrap_die 'installer source tree is not trusted'
for ((source_index = 0; source_index < ${#source_identity_metadata[@]}; source_index += 2)); do
  builtin read -r source_path_owner source_path_mode source_path_identity source_extra <<< "${source_identity_metadata[${source_index}]}"
  builtin read -r source_fd_owner source_fd_mode source_fd_identity source_fd_extra <<< "${source_identity_metadata[$((source_index + 1))]}"
  [[ -z "${source_extra-}" && -z "${source_fd_extra-}" ]] || redgres_bootstrap_die 'installer source tree is not trusted'
  [[ "${source_path_owner}" =~ ^[0-9]+$ && "${source_path_mode}" =~ ^[0-7]+$ ]] || redgres_bootstrap_die 'installer source tree is not trusted'
  [[ "${source_fd_owner}" == "${source_path_owner}" && "${source_fd_mode}" == "${source_path_mode}" ]] || redgres_bootstrap_die 'installer source tree is not trusted'
  [[ "${source_fd_identity}" == "${source_path_identity}" ]] || redgres_bootstrap_die 'installer source tree is not trusted'
  if [[ "${EUID}" -eq 0 ]]; then
    [[ "${source_fd_owner}" == '0' ]] || redgres_bootstrap_die 'installer source tree is not trusted'
  else
    [[ "${source_fd_owner}" == '0' || "${source_fd_owner}" == "${EUID}" ]] || redgres_bootstrap_die 'installer source tree is not trusted'
  fi
  (( (8#${source_fd_mode} & 8#022) == 0 )) || redgres_bootstrap_die 'installer source tree is not trusted'
done

for source_fd in "${source_fds[@]}"; do
  # shellcheck disable=SC1090
  builtin source "/dev/fd/${source_fd}"
  exec {source_fd}<&-
done
unset source_fd source_fds source_file source_files source_identity_paths source_identity_metadata source_index
unset source_path_owner source_path_mode source_path_identity source_fd_owner source_fd_mode source_fd_identity source_extra source_fd_extra
unset entrypoint entrypoint_dir

usage() {
  cat <<'EOF'
Usage:
  deploy/install.sh --help
  deploy/install.sh [--yes] [--postgres-version 19|18|17] [--redis-version 8.12|8.2]
      [--pgbouncer-mode fresh|disabled] [--terminal yes|no] [--system-update yes|no]
      [--release-tarball PATH] [--verbose]
  deploy/install.sh --non-interactive --mode fresh-postgres --postgres-version 19|18|17
      --redis-mode fresh --redis-version 8.12|8.2 --pgbouncer-mode fresh|disabled
      [--terminal yes|no] [--system-update yes|no] [--release-tarball PATH] [--verbose]
  deploy/install.sh --non-interactive --dry-run --mode existing-postgres|fresh-postgres
      --redis-mode existing|fresh --pgbouncer-mode existing|fresh|disabled
      [--postgres-version 19|18|17] [--expect-postgres-major 19|18|17]
      [--redis-version 8.12|8.2] [--expect-redis-series 8.12|8.8|8.2]
      [--config PATH] [--extension-plan PATH] [--approve-postgres-restart]
      [--release-tarball PATH]
  deploy/install.sh verify --non-interactive --dry-run --config PATH
  deploy/install.sh update --non-interactive [--dry-run] [--repair] --release PATH
  deploy/install.sh rollback --non-interactive [--dry-run] --to VERSION
  deploy/install.sh redis-acl-persist
  deploy/install.sh backup --non-interactive --dry-run --config PATH
  deploy/install.sh postgres-plan --config PATH --extension-plan PATH
  deploy/install.sh postgres-extensions apply --non-interactive --dry-run --config PATH --extension-plan PATH [--approve-postgres-restart]

The first form installs Redgres on this server. In a terminal it asks for what no option
says, with the arrow keys, and then shows one screen with the progress. --yes asks nothing
and takes the recommended answers: PostgreSQL 19, Redis 8.12, PgBouncer, the updates of the
system, and no terminal in the console. Everything the commands write goes to
/var/lib/redgres-install/install.log (root, 0600; the former one is kept as .1). --verbose shows it
as plain lines instead of the screen. --non-interactive asks nothing either and needs
every choice as an option; it leaves the system alone unless --system-update yes is there.

--redis-version 8.8 still works, but the makers of Redis end 8.8 on 29 January 2027.
--system-update yes installs the waiting updates first (apt-get upgrade --with-new-pkgs, or
dnf upgrade). It keeps changed configuration files, removes nothing, never restarts the
server and never moves it to another release of its system.
A server with less than 4 GB of memory and without any swap gets a swap file of 1 GB,
/var/lib/redgres.swap (ADR-036). --dry-run says whether this one does.
--terminal yes turns on the root shell of the console. It waits until the account is made
in the browser, and then asks here for the password of that account.
At the end stands a link that works once and creates the account in the browser. It is
only on the terminal, never in the log. Without a terminal the command that shows one
stands there: redgres setup-link. A release from before setup-link gets its account here,
with create-owner, and the password stands on the terminal once.

This Partial prints the planned stage list on --dry-run and inventories PATH
host --version for existing PostgreSQL/Redis/PgBouncer. verify --dry-run prints
a skip matrix (result=partial); it does not probe DNS/Cloudflare/public TLS.
update/rollback --dry-run print skip matrices (result=partial). Live update
(without --dry-run) verifies adjacent SHA256SUMS, extracts under
/opt/redgres/releases/<VERSION>, switches current, writes systemd unit, and
probes healthz. A failed update restores the previous release and can be rerun.
When the version is already installed and healthy nothing changes (result=unchanged);
--repair reinstalls it. Live rollback switches current to --to VERSION only. Neither
reverses PostgreSQL/Redis/vault/credentials/DNS/schema.
redis-acl-persist is for hosts installed before Redis users were kept in a file. It
exports the live users, checks them in a test Redis, restarts Redis once with
aclfile /data/users.acl, and puts everything back if any user is missing.
postgres-plan --config PATH --extension-plan PATH is a read-only extension-plan
validator: it checks policy, capability IDs, explicit databases, and scheduler
rules, then prints a plan preview and skip matrix (result=partial). It never
sources --config, never mutates, and never resolves packages/preload/restart.
backup --non-interactive --dry-run --config PATH prints a skip matrix
(result=partial); it does not invoke pg_dump/pg_restore, Redis BGSAVE/LASTSAVE,
SQLite backup, checksums, pruning, or off-host copy. The real daily backup is
redgres-backup.timer, set up by install and update (docs/BACKUP_RECOVERY.md).
postgres-extensions apply --non-interactive --dry-run validates the extension
plan and prints a skip matrix (result=partial); it never resolves packages,
reads live cluster state, merges preload, restarts PostgreSQL, or runs DDL.
It does not install packages, pull images, write systemd, open a firewall, or
change DNS/Cloudflare on --dry-run. Live install without --dry-run (fresh-postgres
+ fresh Redis) works on Ubuntu 22.04, 24.04 and 26.04, on Debian 12 and 13 and on AlmaLinux 9 and 10,
amd64: PGDG named packages resolved then installed, digest-pinned Redis images, then pg_isready and redis PING. It then writes /etc/redgres/redgres.env, downloads the latest GitHub
release tarball + SHA256SUMS and applies it through update.
--release-tarball PATH installs a local release instead of the latest GitHub one. The
archive and its adjacent SHA256SUMS must be root-owned files under directories only
root can write (for example /root/release), as must this checkout itself.
A failed live install prints the exact command that continues it. That run takes the
answers from the first one and asks nothing. Progress is kept in
/var/lib/redgres-install; an existing cluster is reused only if that journal says this
installer created it, and a host with any other PostgreSQL cluster is refused.

Exit 0: --help, valid --non-interactive --dry-run plan, skip matrix, valid postgres-plan, backup or postgres-extensions apply skip matrix
Exit 1: unsupported, incomplete, missing, unparseable, mismatched selection, or invalid extension plan
Exit 2: live existing-mode install, live verify, or other subcommand not implemented
Live install without --dry-run is Partial: fresh-postgres + fresh Redis + application tarball + the link for the first account. Loopback DB listeners; no public UFW DB ports.

Majors/series only (not Hub tags). latest and latest-tested are rejected.
EOF
}

print_stages() {
  cat <<'EOF'
Planned stages (not executed):
1. Preflight
2. Inventory
3. Safety gate
4. Packages
5. Identity/filesystem
6. Redis
7. PostgreSQL/PgBouncer
8. TLS/DNS (deferred to Domain wizard / dry-run inventory only)
9. Application release
10. Cloudflare (deferred to Domain wizard / dry-run inventory only)
11. Firewall (deferred to bootstrap confirm / dry-run inventory only)
12. End-to-end verify
13. Report
EOF
}

dry_run=0
non_interactive=0
mode=''
postgres_version=''
expect_postgres_major=''
redis_mode=''
redis_version=''
expect_redis_series=''
pgbouncer_mode=''
config_path=''
extension_plan=''
approve_restart=0
release_tarball=''
assume_yes=0
terminal_choice=''
system_update=''

if [[ "${1:-}" == "verify" ]]; then
  shift
  if [[ "${1:-}" == "--help" ]]; then
    usage
    exit 0
  fi
  verify_dry_run=0
  verify_non_interactive=0
  verify_config_path=''
  while [[ $# -gt 0 ]]; do
    case "$1" in
      --non-interactive)
        verify_non_interactive=1
        shift
        ;;
      --dry-run)
        verify_dry_run=1
        shift
        ;;
      --config)
        [[ $# -ge 2 ]] || redgres_die "missing value for --config"
        verify_config_path="$2"
        shift 2
        ;;
      -*)
        redgres_die "unknown flag: $1"
        ;;
      *)
        redgres_die "unknown argument: $1"
        ;;
    esac
  done
  if [[ "${verify_non_interactive}" -ne 1 ]]; then
    redgres_die "--non-interactive is required"
  fi
  if [[ -z "${verify_config_path}" ]]; then
    redgres_die "--config is required"
  fi
  # Trusted-path/identity check only. Never source, eval, or print contents.
  redgres_require_trusted_unread_file '--config' "${verify_config_path}"
  if [[ "${verify_dry_run}" -ne 1 ]]; then
    redgres_not_implemented "verify without --dry-run is not implemented"
  fi
  redgres_verify_dry_run
  exit 0
fi

if [[ "${1:-}" == "update" ]]; then
  shift
  if [[ "${1:-}" == "--help" ]]; then
    usage
    exit 0
  fi
  update_dry_run=0
  update_non_interactive=0
  update_release_path=''
  update_repair="${REDGRES_UPDATE_REPAIR:-0}"
  while [[ $# -gt 0 ]]; do
    case "$1" in
      --non-interactive)
        update_non_interactive=1
        shift
        ;;
      --dry-run)
        update_dry_run=1
        shift
        ;;
      --repair)
        update_repair=1
        shift
        ;;
      --release)
        [[ $# -ge 2 ]] || redgres_die "missing value for --release"
        update_release_path="$2"
        shift 2
        ;;
      -*)
        redgres_die "unknown flag: $1"
        ;;
      *)
        redgres_die "unknown argument: $1"
        ;;
    esac
  done
  if [[ "${update_non_interactive}" -ne 1 ]]; then
    redgres_die "--non-interactive is required"
  fi
  if [[ -z "${update_release_path}" ]]; then
    redgres_die "--release is required"
  fi
  # Trusted-path/identity check only. Never source, eval, or print contents.
  redgres_require_trusted_unread_file '--release' "${update_release_path}"
  if [[ "${update_dry_run}" -eq 1 ]]; then
    redgres_update_dry_run "${update_release_path}"
    exit 0
  fi
  if [[ "${EUID}" -ne 0 && -z "${REDGRES_OPT_ROOT:-}" ]]; then
    redgres_die 'live update requires root (or REDGRES_OPT_ROOT for tests)'
  fi
  [[ "${update_repair}" == '1' ]] || update_repair=0
  redgres_update_apply "${update_release_path}" "${update_repair}"
  exit 0
fi

if [[ "${1:-}" == "rollback" ]]; then
  shift
  if [[ "${1:-}" == "--help" ]]; then
    usage
    exit 0
  fi
  rollback_dry_run=0
  rollback_non_interactive=0
  rollback_to=''
  while [[ $# -gt 0 ]]; do
    case "$1" in
      --non-interactive)
        rollback_non_interactive=1
        shift
        ;;
      --dry-run)
        rollback_dry_run=1
        shift
        ;;
      --to)
        [[ $# -ge 2 ]] || redgres_die "missing value for --to"
        rollback_to="$2"
        shift 2
        ;;
      -*)
        redgres_die "unknown flag: $1"
        ;;
      *)
        redgres_die "unknown argument: $1"
        ;;
    esac
  done
  if [[ "${rollback_non_interactive}" -ne 1 ]]; then
    redgres_die "--non-interactive is required"
  fi
  if [[ -z "${rollback_to}" ]]; then
    redgres_die "--to is required"
  fi
  # Path-safe token only. Never print VERSION.
  if ! redgres_rollback_version_ok "${rollback_to}"; then
    redgres_die "--to must be a path-safe version token"
  fi
  if [[ "${rollback_dry_run}" -eq 1 ]]; then
    redgres_rollback_dry_run
    exit 0
  fi
  if [[ "${EUID}" -ne 0 && -z "${REDGRES_OPT_ROOT:-}" ]]; then
    redgres_die 'live rollback requires root (or REDGRES_OPT_ROOT for tests)'
  fi
  redgres_rollback_apply "${rollback_to}"
  exit 0
fi

if [[ "${1:-}" == "redis-acl-persist" ]]; then
  shift
  while [[ $# -gt 0 ]]; do
    case "$1" in
      --help)
        usage
        exit 0
        ;;
      --non-interactive) shift ;;
      *) redgres_die "unknown argument: $1" ;;
    esac
  done
  [[ "${EUID}" -eq 0 ]] || redgres_die 'redis-acl-persist requires root'
  redgres_redis_acl_persist
  exit 0
fi

# OPS-007 postgres-extensions apply: fail-closed dry-run skip matrix. Never
# sources --config, never resolves packages/preload/restart, never runs DDL.
# Live apply without --dry-run is not implemented (exit 2).
if [[ "${1:-}" == "postgres-extensions" ]]; then
  shift
  if [[ "${1:-}" == "--help" ]]; then
    usage
    exit 0
  fi
  if [[ "${1:-}" == "apply" ]]; then
    shift
  else
    redgres_die "postgres-extensions requires the apply subcommand"
  fi
  ext_dry_run=0
  ext_non_interactive=0
  ext_config_path=''
  ext_extension_path=''
  ext_approve_restart=0
  while [[ $# -gt 0 ]]; do
    case "$1" in
      --non-interactive)
        ext_non_interactive=1
        shift
        ;;
      --dry-run)
        ext_dry_run=1
        shift
        ;;
      --config)
        [[ $# -ge 2 ]] || redgres_die "missing value for --config"
        ext_config_path="$2"
        shift 2
        ;;
      --extension-plan)
        [[ $# -ge 2 ]] || redgres_die "missing value for --extension-plan"
        ext_extension_path="$2"
        shift 2
        ;;
      --approve-postgres-restart)
        ext_approve_restart=1
        shift
        ;;
      --help)
        usage
        exit 0
        ;;
      -*)
        redgres_die "unknown flag: $1"
        ;;
      *)
        redgres_die "unknown argument: $1"
        ;;
    esac
  done
  if [[ "${ext_non_interactive}" -ne 1 ]]; then
    redgres_die "--non-interactive is required"
  fi
  if [[ -z "${ext_config_path}" ]]; then
    redgres_die "--config is required"
  fi
  if [[ -z "${ext_extension_path}" ]]; then
    redgres_die "--extension-plan is required"
  fi
  redgres_require_trusted_unread_file '--config' "${ext_config_path}"
  redgres_require_trusted_unread_file '--extension-plan' "${ext_extension_path}"
  if [[ "${ext_dry_run}" -ne 1 ]]; then
    redgres_not_implemented "postgres-extensions apply without --dry-run is not implemented"
  fi
  redgres_extensions_apply_dry_run "${ext_config_path}" "${ext_extension_path}"
  exit 0
fi

# OPS-004 backup: fail-closed dry-run skip matrix. Never sources --config,
# never invokes pg_dump/pg_restore/BGSAVE/SQLite backup, never mutates (Partial).
if [[ "${1:-}" == "backup" ]]; then
  shift
  backup_dry_run=0
  backup_non_interactive=0
  backup_config_path=''
  while [[ $# -gt 0 ]]; do
    case "$1" in
      --help)
        usage
        exit 0
        ;;
      --non-interactive)
        backup_non_interactive=1
        shift
        ;;
      --dry-run)
        backup_dry_run=1
        shift
        ;;
      --config)
        [[ $# -ge 2 ]] || redgres_die "missing value for --config"
        backup_config_path="$2"
        shift 2
        ;;
      -*)
        redgres_die "unknown flag: $1"
        ;;
      *)
        redgres_die "unknown argument: $1"
        ;;
    esac
  done
  if [[ "${backup_non_interactive}" -ne 1 ]]; then
    redgres_die "--non-interactive is required"
  fi
  if [[ -z "${backup_config_path}" ]]; then
    redgres_die "--config is required"
  fi
  redgres_require_trusted_unread_file '--config' "${backup_config_path}"
  if [[ "${backup_dry_run}" -ne 1 ]]; then
    redgres_not_implemented "backup without --dry-run is not implemented"
  fi
  redgres_backup_dry_run
  exit 0
fi

# OPS-007 postgres-plan: read-only extension-plan validation. Never sources
# --config, never mutates, never resolves packages/preload/restart (Partial).
if [[ "${1:-}" == "postgres-plan" ]]; then
  shift
  plan_config_path=''
  plan_extension_path=''
  while [[ $# -gt 0 ]]; do
    case "$1" in
      --help)
        usage
        exit 0
        ;;
      --config)
        [[ $# -ge 2 ]] || redgres_die "missing value for --config"
        plan_config_path="$2"
        shift 2
        ;;
      --extension-plan)
        [[ $# -ge 2 ]] || redgres_die "missing value for --extension-plan"
        plan_extension_path="$2"
        shift 2
        ;;
      -*)
        redgres_die "unknown flag: $1"
        ;;
      *)
        redgres_die "unknown argument: $1"
        ;;
    esac
  done
  if [[ -z "${plan_config_path}" ]]; then
    redgres_die "--config is required"
  fi
  if [[ -z "${plan_extension_path}" ]]; then
    redgres_die "--extension-plan is required"
  fi
  redgres_require_trusted_unread_file '--config' "${plan_config_path}"
  redgres_require_trusted_unread_file '--extension-plan' "${plan_extension_path}"
  redgres_postgres_plan_dry_run "${plan_config_path}" "${plan_extension_path}"
  exit 0
fi

while [[ $# -gt 0 ]]; do
  case "$1" in
    --help)
      usage
      exit 0
      ;;
    --dry-run)
      dry_run=1
      shift
      ;;
    --non-interactive)
      non_interactive=1
      shift
      ;;
    --yes)
      assume_yes=1
      shift
      ;;
    --verbose)
      # shellcheck disable=SC2034
      REDGRES_INSTALL_VERBOSE=1
      shift
      ;;
    --terminal)
      [[ $# -ge 2 && -n "$2" ]] || redgres_die "missing value for --terminal"
      terminal_choice="$2"
      shift 2
      ;;
    --system-update)
      [[ $# -ge 2 && -n "$2" ]] || redgres_die "missing value for --system-update"
      system_update="$2"
      shift 2
      ;;
    --mode)
      [[ $# -ge 2 ]] || redgres_die "missing value for --mode"
      mode="$2"
      shift 2
      ;;
    --postgres-version)
      [[ $# -ge 2 ]] || redgres_die "missing value for --postgres-version"
      postgres_version="$2"
      shift 2
      ;;
    --expect-postgres-major)
      [[ $# -ge 2 ]] || redgres_die "missing value for --expect-postgres-major"
      expect_postgres_major="$2"
      shift 2
      ;;
    --redis-mode)
      [[ $# -ge 2 ]] || redgres_die "missing value for --redis-mode"
      redis_mode="$2"
      shift 2
      ;;
    --redis-version)
      [[ $# -ge 2 ]] || redgres_die "missing value for --redis-version"
      redis_version="$2"
      shift 2
      ;;
    --expect-redis-series)
      [[ $# -ge 2 ]] || redgres_die "missing value for --expect-redis-series"
      expect_redis_series="$2"
      shift 2
      ;;
    --pgbouncer-mode)
      [[ $# -ge 2 ]] || redgres_die "missing value for --pgbouncer-mode"
      pgbouncer_mode="$2"
      shift 2
      ;;
    --config)
      [[ $# -ge 2 ]] || redgres_die "missing value for --config"
      config_path="$2"
      shift 2
      ;;
    --extension-plan)
      [[ $# -ge 2 ]] || redgres_die "missing value for --extension-plan"
      extension_plan="$2"
      shift 2
      ;;
    --approve-postgres-restart)
      approve_restart=1
      shift
      ;;
    --release-tarball)
      [[ $# -ge 2 && -n "$2" ]] || redgres_die "missing value for --release-tarball"
      release_tarball="$2"
      shift 2
      ;;
    -*)
      redgres_die "unknown flag: $1"
      ;;
    *)
      redgres_die "unknown argument: $1"
      ;;
  esac
done

: "${config_path:=}"
: "${extension_plan:=}"
: "${approve_restart:=0}"

# What the options say has to be right in any case. A live installation asks for the
# rest, once it has looked at the server; everything else needs all of it now.
redgres_assume_fresh
if [[ "${dry_run}" -eq 1 || "${non_interactive}" -eq 1 ]]; then
  if [[ "${assume_yes}" -eq 1 ]]; then
    redgres_recommended_answers
  elif [[ "${non_interactive}" -ne 1 ]]; then
    trap ui_close EXIT
    trap 'exit 130' INT
    trap 'exit 143' TERM HUP
    redgres_ask_selection
    ui_close
  fi
  redgres_check_selection 1
else
  redgres_check_selection 0
fi

if [[ -n "${release_tarball}" ]]; then
  [[ "${mode}" == "fresh-postgres" && "${redis_mode}" == "fresh" ]] || redgres_die '--release-tarball is only valid for a fresh install'
  [[ "${release_tarball}" == /* && -f "${release_tarball}" ]] || redgres_die '--release-tarball must be the absolute path of an existing file'
fi

if [[ "${dry_run}" -ne 1 ]]; then
  if [[ -n "${extension_plan}" || -n "${config_path}" ]]; then
    redgres_not_implemented "live install with --config or --extension-plan is not implemented"
  fi
  redgres_live_install
  exit 0
fi

# OPS-007: when an optional extension plan is supplied, validate it exactly
# like postgres-plan (policy, capability registry, explicit non-empty
# identifier-safe databases, pg_cron one control db, one scheduler identity).
# It is never applied during --dry-run; package/preload/restart stay skipped.
if [[ -n "${extension_plan}" ]]; then
  redgres_require_trusted_unread_file '--extension-plan' "${extension_plan}"
  redgres_plan_validate "${extension_plan}"
fi

# OPS-001: --config is optional on the main path. When supplied, parse only the
# documented lifecycle keys as inert data; never source, eval, or export it.
if [[ -n "${config_path}" ]]; then
  redgres_config_validate_lifecycle "${config_path}"
fi

if [[ -n "${release_tarball}" ]]; then
  redgres_update_verify_checksum "${release_tarball}"
fi

print_stages
redgres_inventory_dry_run
redgres_inventory_cloudflare
redgres_inventory_tls
redgres_log "Selection (redacted): mode=${mode} redis-mode=${redis_mode} pgbouncer-mode=${pgbouncer_mode}"
if [[ -n "${postgres_version}" ]]; then
  redgres_log "postgres-version=${postgres_version}"
fi
if [[ -n "${expect_postgres_major}" ]]; then
  redgres_log "expect-postgres-major=${expect_postgres_major}"
fi
if [[ -n "${redis_version}" ]]; then
  redgres_log "redis-version=${redis_version}"
fi
if [[ "${mode}" == fresh-postgres ]]; then
  redgres_swap_plan || true
  redgres_log "swap-file=${REDGRES_SWAP_SAYS:-none, not needed}"
fi
redis_warning="$(redgres_redis_warning)"
if [[ -n "${redis_warning}" ]]; then
  redgres_log "${redis_warning}"
fi
if [[ -n "${expect_redis_series}" ]]; then
  redgres_log "expect-redis-series=${expect_redis_series}"
fi
if [[ -n "${release_tarball}" ]]; then
  redgres_log 'release-tarball=checksum-verified'
fi
if [[ -n "${terminal_choice}" ]]; then
  redgres_log "terminal=${terminal_choice}"
fi
if [[ -n "${system_update}" ]]; then
  redgres_log "system-update=${system_update}"
fi
exit 0
