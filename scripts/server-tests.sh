#!/usr/bin/env bash
# The live tests that need a whole server: they change its packages, stop PostgreSQL, fill its disk
# and replace Docker. Only for a machine that nobody needs afterwards: Ubuntu or Debian with
# systemd, Docker, Go, and an account with sudo that asks for no password.
#   server-tests.sh PART MAJOR     makes this machine a server with that PostgreSQL and runs a part
# The parts:
#   extensions   what the page Extensions does, with the real packages of the PostgreSQL project
#   backup       a backup with its restore test
#   restore      a database comes back
#   redis        a dump of Redis comes back, and Redis gets another version
#   cuts         a dump of Redis comes back while the power goes or the job is killed
#   patch-cuts   Redis gets another version while the job is killed
#   job          the job that brings Redis back on a server, also killed after each step
#   old          a server that leaves files with everything in it in $REDGRES_TEST_EVERYTHING
#   new          an empty server that takes such a file
#   new-trouble  the same with hostile files, a full disk, a PostgreSQL that goes away and a job that
#                is killed at any time
#   new-cuts     the same while the job is killed after each step; $REDGRES_TEST_CUTS is a part of them
#   packages     updates and clean-up with the apt of every system that has one, in containers.
#                It needs no MAJOR
# Another part on the same machine finds the server that the first one made. docs/TESTING.md says which
# ones may follow each other.
# A test that no other part takes is in "restore". It skips there for want of what it needs, and
# go-tests.py lets nothing skip.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."
part="${1:-}" major="${2:-}"

# ARGS: PACKAGE PATTERN [ARGUMENTS OF go test...]
tests() {
  local package="$1" pattern="$2"
  shift 2
  python3 scripts/go-tests.py server -v -count=1 -timeout 25m -exec "bash ${PWD}/scripts/test-as-root.sh" -run "${pattern}" "$@" "${package}"
}

# ARGS: those of live-services.sh. Nothing when this machine is that server already.
made=/run/redgres-live-server
server() {
  [[ "$(cat "${made}" 2>/dev/null)" != "$*" ]] || return 0
  sudo bash scripts/live-services.sh "$@"
  sudo tee "${made}" <<<"$*" >/dev/null
}

backup='^TestLive(Backup|Inventory|Flood|Small)'
job='^TestLiveRestoreJobOfRedis'
cuts='^TestLiveRedisSurvives'
patch_cuts='^TestLiveRedis(GoesBackAfterAKill|GetsAPatchAfterAKill|RemovesWhatAKilledJobLeft)$'
redis='^TestLiveRedis'
child='^TestLiveRedisChild$'
old='^TestLiveOldServer'
new='^TestLiveNewServer'
new_trouble='^TestLiveNewServer(Outlasts|Survives|IsKilled)'
new_cuts='^TestLiveNewServerCutOffAnywhere$'

case "${part}" in
  packages) ;;
  extensions | backup | restore | redis | cuts | patch-cuts | job | old | new | new-trouble | new-cuts) [[ "${major}" =~ ^[0-9]+$ ]] || part='' ;;
  *) part='' ;;
esac
case "${part}" in
  extensions)
    server postgres "${major}"
    # The console brings the package of one extension, so none of them may be here yet.
    REDGRES_REAL_APT=disposable tests ./internal/carejob '^TestRealPgdg'
    sudo bash scripts/live-services.sh extensions "${major}"
    REDGRES_REAL_EXTENSIONS=disposable tests ./internal/carejob '^TestRealExtensions$'
    ;;
  packages)
    for image in \
      ubuntu:22.04@sha256:f8094bc50f643efc04935a4bc01e4050c7e117cfaefc6653c8215aa876f7762f \
      ubuntu:24.04@sha256:541f4bc68ba6724c7bbf055e3f8e9fd1be134f690a5521a22e7904249ed82f09 \
      ubuntu:26.04@sha256:a8417def3fc37c2d8cf513fe69ef871d415a45a27847779fae461c5047710edd \
      debian:12@sha256:b67460dbc208490b4a9bc304fbf64bdbba683ac535343686e2fe5639eeffd9e6 \
      debian:13@sha256:db311a288aef4e4e0a3c2c1de9a948150774c7a16ac449fc117c899faff8902c; do
      echo "== ${image}"
      CGO_ENABLED=0 python3 scripts/go-tests.py server -v -count=1 -exec "bash ${PWD}/scripts/test-in-container.sh ${image}" \
        -run '^(TestRealApt|TestDropFileCache$)' ./internal/carejob
    done
    ;;
  backup)
    server postgres "${major}"
    REDGRES_TEST_BACKUP_HOST=disposable REDGRES_TEST_REDIS_RESTORE=disposable tests ./internal/backupops "${backup}"
    ;;
  ?*)
    server server "${major}"
    export REDGRES_TEST_RESTORE_HOST=disposable REDGRES_TEST_REDIS_RESTORE=disposable
    # The old server has Redis 8.2, and an empty one gets the newest.
    REDGRES_TEST_NEW_REDIS="$(source deploy/lib/pins.sh && redgres_redis_image_pin 8.12)"
    export REDGRES_TEST_NEW_REDIS
    case "${part}" in
      restore) tests ./internal/backupops '^TestLive' -skip "${backup}|${job}|${redis}|${old}|${new}" ;;
      redis) tests ./internal/backupops "${redis}" -skip "${cuts}|${patch_cuts}|${child}" ;;
      cuts) tests ./internal/backupops "${cuts}" ;;
      patch-cuts) tests ./internal/backupops "${patch_cuts}" ;;
      job) tests ./internal/backupops "${job}" ;;
      old) tests ./internal/backupops "${old}" ;;
      new) tests ./internal/backupops "${new}" -skip "${new_trouble}|${new_cuts}" ;;
      new-trouble) tests ./internal/backupops "${new_trouble}" ;;
      new-cuts) tests ./internal/backupops "${new_cuts}" ;;
    esac
    ;;
  *)
    sed -n '2,/^set /{/^#/p}' "$0"
    exit 2
    ;;
esac
