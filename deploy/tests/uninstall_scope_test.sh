#!/usr/bin/env bash
# What uninstall.sh may delete, on the servers of uninstall_host.sh.
# shellcheck disable=SC2034,SC2154 # names that both files use
set -euo pipefail
# shellcheck source=uninstall_host.sh
source "$(dirname "${BASH_SOURCE[0]}")/uninstall_host.sh"

new_host app-only-host
cluster 16 main 5432
cluster 17 other 5433
printf 'redis-server\npgbouncer\n' >>"${R}/packages"
uninstall -y
check 'app-only host: full uninstall drops no cluster' not_called '^pg_dropcluster'
check 'app-only host: no database package is purged' not_called '^apt-get .*purge.*(postgres|redis|pgbouncer)'
check 'app-only host: apt autoremove cannot take a kept cluster' not_called '^apt-get .*autoremove'
check 'app-only host: Redgres itself is gone' gone /opt/redgres /etc/redgres /var/lib/redgres /etc/systemd/system/redgres.service
check 'app-only host: says which clusters it kept' printed 'PostgreSQL 16/main (not from Redgres)'

new_host legacy-with-foreign
full_stack_files 18
cluster 18 main 5432
cluster 16 main 5433
printf 'pgbouncer\nredis-server\n' >>"${R}/packages"
mkdir -p "${R}/etc/pgbouncer"
echo 'auth_user = redgres_admin' >"${R}/etc/pgbouncer/pgbouncer.ini"
uninstall -y
check 'before-manifest install: only its own cluster is dropped' test "$(grep '^pg_dropcluster' "${R}/calls")" == 'pg_dropcluster --stop 18 main'
check 'before-manifest install: the other cluster keeps data and packages' kept /var/lib/postgresql/16/main/PG_VERSION /etc/postgresql/16/main/postgresql.conf
check 'before-manifest install: PostgreSQL packages stay while a foreign cluster exists' not_called '^apt-get .*purge.*postgres'
check 'before-manifest install: its PgBouncer is purged' called '^apt-get .*purge.*pgbouncer'
check 'a Redis installed on the host by someone else stays' not_called '^apt-get .*purge.*redis'
check 'the databases are named before anything is deleted' printed '1 database, 16 MB: orders'
check 'without a backup it says where to make one' printed 'make one in the console first.'
check "an operator's own redisinsight container stays" not_called '^docker (rm|stop).* c1'
check 'the Redgres Redis container is removed' called '^docker rm .*c2'

new_host prompt-no
full_stack_files 18
cluster 18 main 5432
uninstall
check 'without a terminal and without -y nothing is deleted' not_called '^(pg_dropcluster|apt-get|docker rm|userdel|systemctl stop)'
check 'and it says what to add' printed 'sudo bash -s -- -y'
check 'and fails' test "${rc}" -eq 1
check 'and the files stay' kept /etc/redgres/redgres.env /var/lib/redgres/redgres.db

for version in 19 18; do
  new_host "manifest-only-cluster-${version}"
  full_stack_files "${version}"
  manifest "postgres_cluster=${version}/main" postgres_packages=installed pgbouncer=1
  cluster "${version}" main 5432
  echo pgbouncer >>"${R}/packages"
  mkdir -p "${R}/etc/systemd/system/postgresql@${version}-main.service.d" "${R}/etc/systemd/system/pgbouncer.service.d"
  touch "${R}/etc/systemd/system/postgresql@${version}-main.service.d/redgres.conf" "${R}/etc/systemd/system/pgbouncer.service.d"/{redgres,owner}.conf
  uninstall -y
  check "sole Redgres cluster: what the installer put beside the units is gone (${version})" gone "/etc/systemd/system/postgresql@${version}-main.service.d" /etc/systemd/system/pgbouncer.service.d/redgres.conf
  check "and what the owner put there stays (${version})" kept /etc/systemd/system/pgbouncer.service.d/owner.conf
  check "sole Redgres cluster: dropped and packages purged (${version})" called "^apt-get .*purge.*postgresql-${version}"
  check "sole Redgres cluster: data directories and records are gone (${version})" gone /var/lib/postgresql /etc/postgresql /var/lib/redgres-install
done

new_host packages-were-here
full_stack_files 18
manifest postgres_cluster=18/main postgres_packages=preexisting
cluster 18 main 5432
mkdir -p "${R}/var/lib/postgresql/dumps"
echo dump >"${R}/var/lib/postgresql/dumps/nightly.sql"
uninstall -y
check 'packages that were installed before Redgres stay' not_called '^apt-get .*purge.*postgres'
check 'operator files below /var/lib/postgresql stay' kept /var/lib/postgresql/dumps/nightly.sql

new_host unregistered-data
full_stack_files 18
manifest postgres_cluster=18/main postgres_packages=installed
cluster 18 main 5432
mkdir -p "${R}/var/lib/postgresql/18/restored"
echo 18 >"${R}/var/lib/postgresql/18/restored/PG_VERSION"
uninstall -y
check 'a data directory unknown to pg_lsclusters blocks the package purge' not_called '^apt-get .*purge.*postgres'
check 'and is left in place' kept /var/lib/postgresql/18/restored/PG_VERSION

# Killed while pg_createcluster made its files: the data is there, and no configuration.
for other in '' 16; do
  new_host "cut-off-cluster${other}"
  full_stack_files 18
  manifest postgres_cluster=18/main postgres_packages=installed
  cluster 18 main 5432
  : >"${R}/clusters"
  rm "${R}/etc/postgresql/18/main/postgresql.conf"
  mkdir -p "${R}/var/lib/postgresql/18/main/base"
  [[ -z "${other}" ]] || cluster 16 main 5433
  mkdir -p "${R}/tmp/redgres-update.aB3dE6/installer" "${R}/tmp/redgres-uninstall-"{log,keys}.aB3dE6 "${R}/etc/systemd/system/postgresql@18-main.service.d"
  touch "${R}/etc/systemd/system/"{postgresql@18-main.service.d/redgres.conf.redgres.aB3dE6~,redgres.service.rollback-stage.aB3dE6} "${R}/etc/mine.backup~"
  touch "${R}/etc/systemd/system/"{redgres.service.next,cloudflared-redgres.path.next~,shop.service.next} "${R}/etc/systemd/journald@redgres.conf.next~"
  uninstall -y
  check "a cluster that was never finished goes, too${other:+, beside another one}" gone /var/lib/postgresql/18/main
  check "and so do the files that were not renamed yet${other:+ there}" eval 'gone /tmp/redgres-update.aB3dE6 /etc/systemd/system/{redgres.service.next,cloudflared-redgres.path.next~} "/etc/systemd/journald@redgres.conf.next~" && kept /etc/systemd/system/shop.service.next /etc/mine.backup~'
  check "and those of a rollback, of a folder of others, and of an earlier uninstall${other:+ there}" gone /etc/systemd/system/redgres.service.rollback-stage.aB3dE6 /etc/systemd/system/postgresql@18-main.service.d /tmp/redgres-uninstall-{log,keys}.aB3dE6
  check "and nobody hears that it could not be deleted${other:+ there}" eval 'not_printed "could not be deleted" && [[ "${rc}" -eq 0 ]]'
done
check 'the other cluster keeps its data and the packages' eval 'kept /var/lib/postgresql/16/main/PG_VERSION && not_called "^apt-get .*purge.*postgres"'
new_host cut-off-but-running
full_stack_files 18
manifest postgres_cluster=18/main postgres_packages=installed
cluster 18 main 5432
rm "${R}/etc/postgresql/18/main/postgresql.conf"
mkdir -p "${R}/proc/77/ns"
ln -s "$(readlink /proc/self/ns/pid)" "${R}/proc/77/ns/pid"
ln -s "${R}/var/lib/postgresql/18/main" "${R}/proc/77/cwd"
echo 77 >"${R}/running"
uninstall -y
check 'data in which a PostgreSQL runs stays, whatever its configuration' kept /var/lib/postgresql/18/main/PG_VERSION
check 'and that is said' printed 'PostgreSQL 18/main could not be deleted'

new_host records-disagree
full_stack_files 18
sed -i 's/=18$/=17/' "${R}/etc/redgres/redgres.env"
cluster 17 main 5432
cluster 18 main 5433
uninstall -y
check 'contradicting records: no cluster is dropped' not_called '^pg_dropcluster'

new_host drop-fails
full_stack_files 18
cluster 18 main 5432
: >"${R}/drop-fails"
uninstall -y
check 'a failed drop is reported, not called a clean host' printed 'PostgreSQL 18/main could not be deleted'
check 'a failed drop keeps the PostgreSQL packages' not_called '^apt-get .*purge.*postgres'
rm "${R}/drop-fails"
uninstall -y
check 'and the next run still knows its cluster' called '^pg_dropcluster --stop 18 main'
check 'and finishes' gone /var/lib/postgresql/18/main /var/lib/redgres-install

new_host drop-fails-with-manifest
manifest postgres_cluster=18/main postgres_packages=preexisting cloudflared_package=preexisting
cp "${R}/var/lib/redgres-install/manifest" "${R}/manifest.before"
cluster 16 main 5432
cluster 18 main 5433
: >"${R}/drop-fails"
uninstall -y --purge-all-databases
check 'a failed drop leaves the manifest of the installer untouched' cmp -s "${R}/manifest.before" "${R}/var/lib/redgres-install/manifest"

new_host drop-fails-not-ours
cluster 16 main 5432
cluster 17 other 5433
: >"${R}/drop-fails"
uninstall -y --purge-all-databases
check 'a failed drop never records a cluster Redgres did not create' gone /var/lib/redgres-install/manifest
check 'and says how to finish' printed 'sudo bash -s -- -y --purge-all-databases'

new_host drop-fails-legacy-all
full_stack_files 18
cluster 16 main 5432
cluster 18 main 5433
: >"${R}/drop-fails"
uninstall -y --purge-all-databases
check 'an install from before the manifest records its own cluster only' grep -qx 'postgres_cluster=18/main' "${R}/var/lib/redgres-install/manifest"

for case in manifest custom-unit user-unit drop-in ours; do
  new_host "cloudflared-${case}"
  full_stack_files 18
  echo cloudflared >>"${R}/packages"
  printf '[Unit]\nDescription=connector\n[Service]\nExecStart=/usr/libexec/redgres/cloudflared-run.sh\n' >"${R}/etc/systemd/system/cloudflared-redgres.service"
  case "${case}" in
    manifest) manifest postgres_cluster=18/main cloudflared_package=preexisting ;;
    custom-unit) printf '[Service]\nExecStart=/usr/bin/cloudflared tunnel run shop\n' >"${R}/etc/systemd/system/shop-tunnel.service" ;;
    user-unit) mkdir -p "${R}/etc/systemd/user"; printf '[Service]\nExecStart=/usr/bin/cloudflared tunnel run\n' >"${R}/etc/systemd/user/t.service" ;;
    drop-in) mkdir -p "${R}/etc/systemd/system/web.service.d"; printf '[Service]\nExecStartPost=cloudflared tunnel run\n' >"${R}/etc/systemd/system/web.service.d/x.conf" ;;
    ours) printf '[Unit]\n# not cloudflared\n[Service]\nExecStart=/bin/true\n' >"${R}/etc/systemd/system/other.service" ;;
  esac
  uninstall -y
  if [[ "${case}" == ours ]]; then
    check 'cloudflared is purged when only Redgres uses it' called '^apt-get .*purge.*cloudflared'
  else
    check "cloudflared that Redgres did not bring stays (${case})" not_called '^apt-get .*purge.*cloudflared'
    check "and the plan says so (${case})" printed 'cloudflared (it was here before'
  fi
done

new_host no-autoremove
full_stack_files 18
manifest postgres_cluster=18/main postgres_packages=installed pgbouncer=1 docker_engine=installed
printf 'pgbouncer\ndocker.io\ndocker-ce\n' >>"${R}/packages"
cluster 18 main 5432
uninstall -y
check 'a full uninstall never runs apt autoremove' not_called '^apt-get .*autoremove'
check 'and names the command instead' printed 'sudo apt-get autoremove'
check 'without a list of what was here first, Docker stays' not_called '^apt-get .*(docker|containerd)'

# How the script was started decides whether a fresh copy is downloaded.
new_host from-file-without-tty
prepare
rc=0
bash "${R}/uninstall.sh" -y </dev/null >"${R}/out" 2>&1 || rc=$?
check 'a local file without a terminal runs itself, not a download' not_called '^curl .*uninstall\.sh'
check 'and finishes' gone /opt/redgres /etc/redgres
new_host from-redirect
prepare
bash -s -- -y <"${R}/uninstall.sh" >"${R}/out" 2>&1 || true
check 'bash < uninstall.sh runs that file, not a download' not_called '^curl .*uninstall\.sh'
check 'and finishes too' gone /opt/redgres /etc/redgres
new_host from-pipe
prepare
copies() { compgen -G '/tmp/redgres-uninstall.*.sh' || true; }
before="$(copies)"
cat "${R}/uninstall.sh" | bash -s -- -y >"${R}/out" 2>&1 || true
check 'curl | bash downloads a real file first' called '^curl .*uninstall\.sh'
check 'and leaves nothing when that download fails' test "$(copies)" == "${before}"
check 'and nothing is removed when that fails' kept /opt/redgres /etc/redgres

new_host everything
cluster 16 main 5432
cluster 17 other 5433
printf 'redis-server\npgbouncer\n' >>"${R}/packages"
uninstall -y --purge-all-databases
check '--purge-all-databases drops every cluster' test "$(grep -c '^pg_dropcluster' "${R}/calls")" -eq 2
check '--purge-all-databases purges the packages' called '^apt-get .*purge.*postgresql-16'

new_host keep-everything
full_stack_files 18
cluster 18 main 5432
uninstall -y --app-only
check '--app-only removes the application' gone /opt/redgres /etc/systemd/system/redgres.service
check '--app-only keeps every secret' kept /var/lib/redgres/secrets/{cloudflare-api-token,cloudflared-tunnel-token,certbot-dns.ini,cloudflare-oauth-token.json}
check '--app-only keeps config, state, and the vault key' kept /etc/redgres/redgres.env /var/lib/redgres/redgres.db /etc/redgres/secrets/legacy-vault-secret
check '--app-only does not touch the tunnel' not_called '^systemctl (stop|disable).*cloudflared'
check '--app-only keeps the tunnel unit and its script' kept /etc/systemd/system/cloudflared-redgres.service /usr/libexec/redgres/cloudflared-run.sh
check '--app-only keeps the redgres user' not_called '^userdel redgres$'
check '--app-only removes the jobs for backups and restores' gone /etc/systemd/system/redgres-backup.{service,timer,path} /etc/systemd/system/redgres-restore.{service,path}
check 'and what they were asked for, with the files that came from a browser' gone /var/lib/redgres/{backup.request,restore.request,backup.stop,incoming,opened}
check 'and keeps what root wrote about restores, like the other records' kept /var/lib/redgres-backup/restore.json
check 'and starts no restore job when nothing was cut off' not_called '^systemctl start redgres-restore'
check 'and stops what would start a restore before the job' test "$(grep -E '^systemctl stop redgres-restore' "${R}/calls" | head -1)" = 'systemctl stop redgres-restore.path'
check '--app-only removes the helper for copies away from the server' gone /etc/systemd/system/redgres-copies.{socket,service}
check 'and stops its socket first' test "$(grep -E '^systemctl stop redgres-copies' "${R}/calls" | head -1)" = 'systemctl stop redgres-copies.socket'
check '--app-only keeps where the copies go, like the other settings' kept /etc/redgres/copies/{settings.json,sftp-key}
check '--app-only removes the helpers of Terminal and Logs' gone /etc/systemd/system/redgres-terminal.{socket,service} /etc/systemd/system/redgres-logs.socket /etc/systemd/system/redgres-logs@.service
check '--app-only removes the job that limits the logs' gone /etc/systemd/system/redgres-logs-tidy.{service,timer,path}
check 'and stops its timer and path before it' test "$(grep -E '^systemctl stop redgres-logs-tidy' "${R}/calls" | head -2 | grep -c service)" -eq 0
check '--app-only removes the job for updates and restarts' gone /etc/systemd/system/redgres-care.{service,timer,path} /var/lib/redgres-care /var/lib/redgres/server-care.request
check 'and stops its timer and path before it, too' test "$(grep -E '^systemctl stop redgres-care' "${R}/calls" | head -2 | grep -c service)" -eq 0
check 'and the limit for the journal of Redgres' gone /etc/systemd/journald@redgres.conf
check 'whose journald stops after redgres.service' test "$(grep -E '^systemctl stop (redgres.service|systemd-journald@redgres.socket)' "${R}/calls" | head -1)" == 'systemctl stop redgres.service'
check 'root lets go of the ports of the console, and nothing of that stays' gone /etc/systemd/system/redgres-{console,pgadmin,redisinsight,setup}.socket /etc/systemd/system/redgres-ports.service /etc/systemd/system/redgres-ports-idle@.service /etc/systemd/system/redgres.service.d /usr/libexec/redgres/ports.sh
check 'after the console has stopped' test "$(grep -E '^systemctl stop (redgres.service|redgres-(ports|console|pgadmin|redisinsight|setup)[.])' "${R}/calls" | sort -u | wc -l):$(grep -E '^systemctl stop (redgres.service|redgres-(ports|console|pgadmin|redisinsight|setup)[.])' "${R}/calls" | head -1)" == '6:systemctl stop redgres.service'
check 'and leaves the logs' kept /var/log/journal/0123456789abcdef0123456789abcdef.{redgres,other} /var/log/syslog /var/log/syslog.1 /var/log/postgresql/postgresql.log /var/log/journal/system.journal
check 'and stops each socket before its service' test "$(grep -nE '^systemctl stop redgres-terminal' "${R}/calls" | head -1 | grep -c 'redgres-terminal.socket')" -eq 1
check '--app-only keeps the terminal password like the other secrets' kept /var/lib/redgres-terminal/password.json
check 'and its restore-test account' called '^userdel redgres-restore$'
check 'and stops it before anything else' test "$(grep -E '^systemctl (stop|disable)' "${R}/calls" | head -1 | grep -c redgres-backup)" -eq 1
check '--app-only touches no database, package, or container' not_called '^(pg_dropcluster|apt-get|docker (rm|stop|compose))'

# The databases stay, so nothing of a restore may be left in them.
for state in runs 'cut off' 'cannot end'; do
  new_host "app-only-restore-${state// /-}"
  full_stack_files 18
  cluster 18 main 5432
  echo '{"id":"0123456789abcdef0123456789abcdef","action":"restore","backup":"fedcba9876543210fedcba9876543210","started_at":"x"}' >"${R}/var/lib/redgres-backup/restore.json"
  mkdir "${R}/active"
  if [[ "${state}" == runs ]]; then
    : >"${R}/active/redgres-restore.service"
    # The web process can write there. Whoever opens this one waits for another who does.
    rm "${R}/var/lib/redgres/backup.stop"
    mkfifo "${R}/var/lib/redgres/backup.stop"
    (sleep 20; [[ ! -p "${R}/var/lib/redgres/backup.stop" ]] || timeout 5 cat "${R}/var/lib/redgres/backup.stop") >/dev/null 2>&1 &
  fi
  # What the job does when it finds its own ID.
  [[ "${state}" == 'cannot end' ]] || cat >"${R}/on-start" <<'JOB'
[[ -p "${R}/var/lib/redgres/backup.stop" ]] || cp "${R}/var/lib/redgres/backup.stop" "${R}/told"; ls "${R}/opt/redgres" >"${R}/there"
echo '{"started_at":"x","ended_at":"y"}' >"${R}/var/lib/redgres-backup/restore.json"
JOB
  uninstall -y --app-only
  if [[ "${state}" == 'cannot end' ]]; then
    check 'a restore that cannot be ended is named, with what it left' printed 'names like redgres_restore_1a2b3c4d'
  else
    check "--app-only first ends a restore (${state}), as the console does" test "$(cat "${R}/told")" = 0123456789abcdef0123456789abcdef
    check 'while its program is still there' test -s "${R}/there"
  fi
  check "and then removes the console (${state})" gone /opt/redgres /etc/systemd/system/redgres-restore.service
done

new_host app-only-open
full_stack_files 18
cluster 18 main 5432
open_database
uninstall -y --app-only
check '--app-only leaves an open PostgreSQL open' grep -q "'\*'" "${R}/etc/postgresql/18/main/conf.d/redgres-listen.conf"
check 'and its firewall rules' not_called '^ufw delete'
check 'and the rules of PgBouncer' kept /etc/pgbouncer/redgres-hba.conf
check 'and says so, before and after' test "$(grep -c 'Other computers can' "${R}/out")" -eq 2
check 'and says how to close it first' printed '/opt/redgres/current/redgres access close'
check 'a later install finds no old request and no old answer' gone /var/lib/redgres/postgres-access.request /var/lib/redgres-access
check 'the job behind it is gone' gone /etc/systemd/system/redgres-access{.path,.timer,.service,-again.service}
check 'and was stopped, its timer and path first' test "$(grep -E '^systemctl stop redgres-access' "${R}/calls" | head -2 | grep -c service)" -eq 0

new_host full-open
full_stack_files 18
cluster 18 main 5432
open_database
echo 'auth_user = redgres_admin' >"${R}/etc/pgbouncer/pgbouncer.ini"
uninstall -y
check 'a full uninstall removes the firewall rules for PostgreSQL' test "$(grep '^ufw delete' "${R}/calls")" = 'ufw delete allow from 203.0.113.7 to any port 5432,6432 proto tcp
ufw delete allow from 192.0.2.0/24 to any port 5432,6432 proto tcp
ufw delete allow from 2001:db8::/48 to any port 5432,6432 proto tcp'
check 'and stops at no rule of firewalld' not_called '^firewall.*rich-rule'
check 'and says nothing about an open PostgreSQL' test "$(grep -c 'Other computers can' "${R}/out")" -eq 0
check 'and removes its answer and the rules of PgBouncer' gone /var/lib/redgres-access /etc/pgbouncer/redgres-hba.conf

# firewalld: the rules of Redgres have the priority 15432, the others stay.
ours() { echo "rule priority=\"15432\" family=\"ipv4\" source address=\"$1\" port port=\"5432\" protocol=\"tcp\" accept"; }
for state in running stopped; do
  new_host "full-open-firewalld-${state}"
  full_stack_files 18
  cluster 18 main 5432
  printf '%s\n' 'drop' '  target: DROP' '  rich rules: ' '' \
    'internal (active)' '  target: default' '  rich rules: ' $'\t'"$(ours 192.0.2.0/24)" '' \
    'public (default, active)' '  target: default' '  ports: 22/tcp' '  rich rules: ' \
    $'\t''rule priority="7" family="ipv4" source address="192.0.2.8/32" port port="5432" protocol="tcp" accept' \
    $'\t'"$(ours 203.0.113.7/32)" $'\t'"$(ours 192.0.2.0/24)" >"${R}/zones"
  [[ "${state}" == running ]] || : >"${R}/firewalld-stopped"
  uninstall -y
  want="--zone=internal --remove-rich-rule=$(ours 192.0.2.0/24)
--zone=public --remove-rich-rule=$(ours 203.0.113.7/32) --remove-rich-rule=$(ours 192.0.2.0/24)"
  if [[ "${state}" == running ]]; then
    want="$(sed 's/^/firewall-cmd /' <<<"${want}")
$(sed 's/^/firewall-cmd --permanent /' <<<"${want}")"
  else
    want="$(sed 's/^/firewall-offline-cmd /' <<<"${want}")"
  fi
  check "a full uninstall removes the rules from firewalld, ${state}" test "$(grep 'rich-rule' "${R}/calls")" = "${want}"
done

# The names come from others and must not write to the terminal of root.
new_host names
full_stack_files 18
cluster 18 main 5432
printf '9 shop\033[2J\0008 a\nb\0007 back\\033[0m\0006 caf\303\251\302\2332J\0' >"${R}/databases"
mkdir -p "${R}/var/lib/postgresql/18/x"$'\e]0;y\n'
: >"${R}/var/lib/postgresql/18/x"$'\e]0;y\n'/PG_VERSION
uninstall -y
check 'the name of a database carries no control characters' printed ': shop?[2J, a?b, back?033[0m, café?2J'
check 'nor does that of a cluster, which still counts' printed 'PostgreSQL 18/x?]0;y? (not from Redgres)'
check 'nor the closing words' test "$(grep -cF 'PostgreSQL 18/x?]0;y? (not from Redgres)' "${R}/out")" -eq 2
# In the order of the bytes: in en_US.UTF-8, for example, this is no range for grep.
check 'only the colours of the script are left' test "$(sed 's/\x1b\[[0-9;]*m//g' "${R}/out" | LC_ALL=C grep -c $'[\x01-\x08\x0b-\x1f\x7f]')" -eq 0

# The repositories. apt-get update fails for an entry whose key went with postgresql-common.
apt_files() {
  mkdir -p "${R}"/{etc/apt/{sources.list.d,keyrings},usr/share/{keyrings,postgresql-common/pgdg}}
  : >"${R}/usr/share/postgresql-common/pgdg/apt.postgresql.org.asc"
  touch "${R}/usr/share/keyrings/cloudflare-main.gpg"{,.new} "${R}/etc/apt/keyrings/"{docker,apt.postgresql.org}.asc
  echo "Signed-By: ${R}/usr/share/postgresql-common/pgdg/apt.postgresql.org.asc" >"${R}/etc/apt/sources.list.d/pgdg.sources"
  echo "deb [signed-by=${R}/usr/share/keyrings/cloudflare-main.gpg] https://x any main" >"${R}/etc/apt/sources.list.d/cloudflared.list"
  echo "Signed-By: ${R}/etc/apt/keyrings/docker.asc" >"${R}/etc/apt/sources.list.d/docker.sources"
  echo cloudflared >>"${R}/packages"
}
for record in none installed preexisting; do
  new_host "repositories-${record}"
  full_stack_files 18
  cluster 18 main 5432
  apt_files
  [[ "${record}" == none ]] || manifest postgres_cluster=18/main postgres_packages=installed pgbouncer=1 "postgres_repository=${record}" "cloudflared_repository=${record}"
  uninstall -y
  if [[ "${record}" == preexisting ]]; then
    check 'a repository that was there before stays, with its key' kept /etc/apt/sources.list.d/{pgdg.sources,cloudflared.list} /usr/share/postgresql-common/pgdg/apt.postgresql.org.asc /usr/share/keyrings/cloudflare-main.gpg
  else
    check "a full uninstall removes the repositories of Redgres with their keys (record: ${record})" gone /etc/apt/sources.list.d/{pgdg.sources,cloudflared.list} /etc/apt/keyrings/apt.postgresql.org.asc /usr/share/postgresql-common /usr/share/keyrings/cloudflare-main.gpg{,.new}
  fi
  check "that of Docker stays (${record})" kept /etc/apt/sources.list.d/docker.sources /etc/apt/keyrings/docker.asc
done
new_host repositories-needed
full_stack_files 18
cluster 18 main 5432
cluster 17 other 5433
apt_files
uninstall -y
check 'a PostgreSQL that stays keeps its repository and the key' kept /etc/apt/sources.list.d/pgdg.sources /usr/share/postgresql-common/pgdg/apt.postgresql.org.asc
new_host repositories-shared
full_stack_files 18
cluster 18 main 5432
apt_files
cp "${R}/etc/apt/sources.list.d/"{pgdg,other}.sources
sed 's/any main/any beta/' "${R}/etc/apt/sources.list.d/cloudflared.list" >"${R}/etc/apt/sources.list.d/other.list"
uninstall -y
check 'a key that another entry names stays' kept /usr/share/postgresql-common/pgdg/apt.postgresql.org.asc /usr/share/keyrings/cloudflare-main.gpg
check 'and the entries of Redgres go' gone /etc/apt/sources.list.d/{pgdg.sources,cloudflared.list}
new_host repositories-of-others
apt_files
uninstall -y --purge-all-databases
check 'without the databases of Redgres the repository of PostgreSQL is not its own' kept /etc/apt/sources.list.d/pgdg.sources

new_host links
full_stack_files 18
cluster 18 main 5432
mkdir -p "${R}/srv/of-root" "${R}/var/lib/redgres/redis"
touch "${R}/srv/of-root/"{.root-only,redgres-ssl.conf}
ln -s "${R}/srv/of-root" "${R}/etc/postgresql/18/main/conf.d"
echo 'name: shop' >"${R}/var/lib/redgres/redis/docker-compose.yml"
uninstall -y
check 'a link in place of conf.d does not lead root elsewhere' kept /srv/of-root/redgres-ssl.conf
check 'no compose file from the folder of the web process is run' not_called '^docker compose down'

new_host app-only-purge
full_stack_files 18
cluster 18 main 5432
uninstall -y --app-only --purge-config --purge-state
check 'app-only purge deletes app config, state, and secrets' gone /etc/redgres/redgres.env /var/lib/redgres/redgres.db /var/lib/redgres/secrets/cloudflare-api-token
check 'and the terminal password, and what root wrote about restores' gone /var/lib/redgres-terminal /var/lib/redgres-backup
check 'app-only purge keeps what the kept databases need' kept /etc/redgres/redis.conf /etc/redgres/postgres.pass /etc/redgres/{pgadmin/pgadmin.master,redisinsight/door.js} /etc/redgres/secrets/legacy-vault-secret /var/lib/redgres/redisinsight-door /var/lib/redgres/redis/data/users.acl /var/lib/redgres/secrets/pgadmin.master

new_host from-the-web-terminal
printf '0::/system.slice/redgres-terminal.service\n' >"${R}/cgroup"
REDGRES_UNINSTALL_CGROUP="${R}/cgroup" uninstall -y
check 'the uninstall refuses to run in the terminal of the console' test "${rc}" -eq 1
check 'and says where to run it' grep -q 'Run it over SSH' "${R}/out"
check 'and changes nothing' test -z "$(cat "${R}/calls")"
printf '0::/user.slice/user-0.slice/session-3.scope\n' >"${R}/cgroup"
REDGRES_UNINSTALL_CGROUP="${R}/cgroup" uninstall -y
check 'the same host is removed over SSH, with the terminal password' gone /opt/redgres /var/lib/redgres-terminal
check 'a full uninstall removes the job for updates and restarts' gone /etc/systemd/system/redgres-care.{service,timer,path} /var/lib/redgres-care
check 'and those for backups and restores, with all that they wrote down' gone /etc/systemd/system/redgres-{backup,restore}.{service,timer,path} /var/lib/redgres-backup
check 'a full uninstall removes the job that limits the logs, not the logs' gone /etc/systemd/system/redgres-logs-tidy.{service,timer,path}
check 'and when its timers last ran, not those of others' eval 'gone /var/lib/systemd/timers/stamp-redgres-care.timer && kept /var/lib/systemd/timers/stamp-certbot.timer'
check 'and the journal of Redgres with its limit' gone /etc/systemd/journald@redgres.conf /var/log/journal/0123456789abcdef0123456789abcdef.redgres
check 'and keeps the journal and the logs of the system' kept /var/log/journal/0123456789abcdef0123456789abcdef.other /var/log/syslog /var/log/syslog.1 /var/log/journal/system.journal

# curl ... | sudo bash -s -- -y, as the guide has it.
new_host from-a-pipe
prepare
mv "${R}/uninstall.sh" "${R}/download"
before="$(copies)"
# More than a pipe holds must be left when it starts again, as with a slow reader.
{ head -c 200000 /dev/zero | tr '\0' '#'; echo; } >>"${R}/download"
written=0
{ cat "${R}/download" || echo "$?" >"${R}/not-written"; } | HOME="${R}/home" SUDO_USER='' bash -s -- -y >"${R}/out" 2>&1 || written=$?
check 'an uninstall that comes through a pipe runs' gone /opt/redgres /etc/redgres
check 'and reads the pipe to its end, so that curl reports no error' eval '[[ "${written}" -eq 0 ]] && gone /not-written'
check 'and removes the copy it made of itself' test "$(copies)" == "${before}"

new_host app-only-purge-app-host
uninstall -y --app-only --purge-config --purge-state
check 'app-only purge on an app-only host leaves nothing, so the user goes too' gone /etc/redgres /var/lib/redgres /user

# --- what the installer wrote down: exactly what came goes ---
# All of Redgres on a server that had only bash. ARGS: NAME [LINE...], what else was here
complete() {
  new_host "$1"
  full_stack_files 18
  manifest postgres_cluster=18/main postgres_packages=installed pgbouncer=1 docker_engine=installed
  record "$(printf '%s\n' 'package bash' 'hostname web0' 'ip_forward 0' 'user root' 'group root' "${@:2}")" \
    docker.io containerd runc postgresql-18 postgresql-common pgbouncer python3 libfoo 'asked docker.io' 'asked pgbouncer' 'asked postgresql-18' 'asked python3'
  printf '%s\n' bash docker.io containerd runc pgbouncer python3 libfoo >>"${R}/packages"
  cluster 18 main 5432
  printf 'postgres\ndocker\n' >"${R}/accounts"
  printf 'c1|redgres-pgadmin|redgres\nc2|redgres-redis|redgres\n' >"${R}/containers"
  printf 'i1|redis|<none>\ni2|dpage/pgadmin4|9.17\n' >"${R}/images"
  mkdir -p "${R}/var/lib/"{docker/volumes,containerd,letsencrypt} "${R}/etc/"{docker,letsencrypt/renewal,apt/keyrings} "${R}/var/log/letsencrypt"
  touch "${R}/var/lib/redgres-install/"{install,upgrade}.log{,.1} "${R}/etc/apt/keyrings/docker.asc.new"
}
left() { [[ "$(LC_ALL=C sort -u "${R}/packages" | tr '\n' ' ')" == "$* " ]]; }
docker_stays() {
  LC_ALL=C comm -12 <(LC_ALL=C sort -u "${R}/packages") <(printf 'containerd\ndocker.io\nrunc\n') | wc -l | grep -qx 3 &&
    kept /var/lib/docker /var/lib/containerd /etc/docker && not_called '^systemctl stop docker'
}

complete record-all
uninstall -y
check 'with the list of the installer: only what was here before is left' left bash
check 'and it succeeds' test "${rc}" -eq 0
check 'and says so' printed 'Redgres is gone from this server.'
check 'and nothing stays' not_printed '  Stays'
check 'the packages are named by apt in one go' called '^apt-get .*purge.* containerd docker\.io libfoo'
check 'and autoremove is never used' not_called 'autoremove'
check 'the data of Docker and of certbot goes with them' gone /var/lib/docker /var/lib/containerd /etc/docker /etc/letsencrypt /var/lib/letsencrypt /var/log/letsencrypt /etc/apt/keyrings
check 'the accounts of the packages go' test ! -s "${R}/accounts"
check 'forwarding is off again' test "$(cat "${R}/proc/sys/net/ipv4/ip_forward")" -eq 0
check 'and what the kernel allows with that stays, when nobody forbids it' test "$(cat "${R}/proc/sys/net/ipv4/conf/all/accept_redirects")" -eq 1
check 'the chains of Docker go, and no others' eval 'called "^iptables -w -t nat -X DOCKER" && not_called "^iptables .*MINE"'
check 'the log of the installation and its records are gone' gone /var/lib/redgres-install
check 'a name that somebody chose stays' not_called '^hostnamectl'

# --- the swap file of a server with little memory (ADR-036) ---
swap='/var/lib/redgres.swap /etc/systemd/system/var-lib-redgres.swap.swap'
line() { grep -nE -- "$1" "${R}/calls" | head -n1 | cut -d: -f1; }
complete swap-list
swap_file 300000
uninstall --list
check 'the list names the swap file' grep -Eq 'Swap file +4 KB, .*/var/lib/redgres\.swap' "${R}/out"
# shellcheck disable=SC2086
check 'and leaves it on' eval 'kept ${swap} && not_called "^swapoff"'
uninstall -y --app-only
# shellcheck disable=SC2086
check 'without the console the databases still need it' eval 'kept ${swap} && not_called "^swapoff"'
uninstall -y
# shellcheck disable=SC2086
check 'a full uninstall removes the swap file and its unit' eval 'gone ${swap} && not_printed "  Stays"'
check 'it is turned off when the databases are gone' test "$(line '^pg_dropcluster')" -lt "$(line '^swapoff')"
check 'and it is no longer on after a restart' called '^systemctl disable var-lib-redgres\.swap\.swap'

for case in 'full 650000' 'stuck 1000'; do
  complete "swap-${case% *}"
  swap_file "${case#* }"
  [[ "${case}" != stuck* ]] || : >"${R}/swap-stays"
  uninstall -y
  check "a swap file that cannot go now does not stop the uninstall (${case})" \
    eval '[[ "${rc}" -eq 0 ]] && printed "Redgres is gone from this server." && gone /etc/redgres /var/lib/redgres-install'
  check 'its unit is gone, so the next restart is without it' eval 'gone /etc/systemd/system/var-lib-redgres.swap.swap && kept /var/lib/redgres.swap'
  check 'and the end says what is left and how to delete it' eval 'printed "the swap file (what is in it" && printed "rm ${R}/var/lib/redgres.swap"'
done
check 'nothing is moved out of it when the memory is too small' grep -q '^swapoff' "${R}/calls"
check 'and nothing is tried then' eval '! grep -q "^swapoff" "${work}/swap-full/calls"'
# After the restart, when somebody runs the uninstall again instead.
: >"${R}/packages"; : >"${R}/containers"; : >"${R}/calls"
echo 'Filename Type Size Used Priority' >"${R}/proc/swaps"
uninstall -y
check 'a second run deletes the one that was left' eval '[[ "${rc}" -eq 0 ]] && gone /var/lib/redgres.swap && printed "Redgres is not on this server."'

complete swap-of-others
echo "${R}/swapfile file 1048572 1000 -2" >>"${R}/proc/swaps"; : >"${R}/swapfile"
uninstall -y
check 'the swap of the owner is not touched' eval 'kept /swapfile && not_called "^swapoff"'

for case in 'active 0' 'inactive 1'; do
  complete "record-redirects-${case% *}"
  mkdir -p "${R}/etc/ufw"
  echo 'net/ipv4/conf/all/accept_redirects=0' >"${R}/etc/ufw/sysctl.conf"
  echo "Status: ${case% *}" >"${R}/ufw-status"
  uninstall -y
  check "what UFW forbids others stays forbidden only while it is active (${case% *})" \
    test "$(cat "${R}/proc/sys/net/ipv4/ip_forward")$(cat "${R}/proc/sys/net/ipv4/conf/all/accept_redirects")" == "0${case#* }"
done

complete record-forwards
mkdir -p "${R}/etc/sysctl.d"
echo '-net.ipv4.conf.all.forwarding = 1' >"${R}/etc/sysctl.d/99-vpn.conf"
uninstall -y
check 'forwarding that a file turns on by its other name stays' test "$(cat "${R}/proc/sys/net/ipv4/ip_forward")" -eq 1
for case in 'active 1' 'inactive 0'; do
  complete "record-ufw-forwards-${case% *}"
  mkdir -p "${R}/etc/ufw"
  echo 'net/ipv4/ip_forward=1' >"${R}/etc/ufw/sysctl.conf"
  echo "Status: ${case% *}" >"${R}/ufw-status"
  uninstall -y
  check "forwarding that the owner turned on through UFW stays while UFW is active (${case% *})" \
    test "$(cat "${R}/proc/sys/net/ipv4/ip_forward")" -eq "${case#* }"
done

complete record-paths 'path /var/lib/docker' 'path /etc/letsencrypt' 'path /etc/apt/keyrings' 'user postgres' 'group postgres'
uninstall -y
check 'folders that were here before stay' kept /var/lib/docker /etc/letsencrypt/renewal /etc/apt/keyrings
check 'and accounts' test "$(cat "${R}/accounts")" == postgres

complete record-empty-folders 'empty /var/lib/docker 711' 'empty /etc/apt/keyrings 755'
mkdir -p "${R}/usr/local/etc/cloudflared" "${R}/opt/containerd/bin" "${R}/etc/cni/net.d"
echo mine >"${R}/etc/cni/net.d/mine.conflist"
uninstall -y
check 'a folder that was empty before is empty again, with its rights' eval '[[ -d "${R}/var/lib/docker" && -z "$(ls -A "${R}/var/lib/docker")" && "$(stat -c %a "${R}/var/lib/docker")" == 711 ]] && kept /etc/apt/keyrings'
check 'empty folders that containerd and cloudflared leave go' gone /opt/containerd /usr/local/etc/cloudflared
check 'and a file of somebody else in one stays' kept /etc/cni/net.d/mine.conflist

# Cut off while Docker went: it is stopped, or its packages are gone in part. The next run
# finishes that, unless somebody made something in it since then.
for case in stopped half-gone no-mark container volume image; do
  complete "record-docker-${case}"
  store="${R}/var/lib/containerd/io.containerd.content.v1.content/blobs/sha256"
  mkdir -p "${R}/var/lib/docker/"{containers,volumes} "${store}"
  touch -d '1 hour ago' "${store}/old"
  [[ "${case}" == no-mark ]] || (umask 077 && : >"${R}/var/lib/redgres-install/docker-goes")
  : >"${R}/docker-silent"
  case "${case}" in
    half-gone)
      rm "${fake}/docker"
      sed -i '/^\(docker\.io\|containerd\)$/d' "${R}/packages"
      echo containerd >"${R}/half-gone"
      ;;
    container) mkdir "${R}/var/lib/docker/containers/4711" ;;
    volume) mkdir "${R}/var/lib/docker/volumes/shop" ;;
    image) touch -d '1 hour' "${store}/new" ;;
  esac
  uninstall -y
  ln -sf fake "${fake}/docker"
  case "${case}" in
    stopped | half-gone)
      check "the next run removes the rest of Docker with its data (${case})" gone /var/lib/docker /var/lib/containerd /etc/docker
      check "and every package (${case})" left bash
      ;;
    *) check "a Docker that nobody can ask stays, when it is not sure that it is empty (${case})" docker_stays ;;
  esac
  [[ "${case}" != half-gone ]] || check 'also one that is half gone' called '^apt-get .*purge.* containerd'
done
complete record-killed
printf 'containerd\ndocker.io\nlibfoo\npostgresql-common\npython3\nrunc\n' >"${R}/by-hand"
(umask 077 && printf 'containerd\ndocker.io\nlibfoo\npython3\nrunc\n' >"${R}/var/lib/redgres-install/packages-go")
uninstall -y
check 'the next run finishes the list, although apt has forgotten who chose the packages' left bash

complete record-docker-gone
rm "${fake}/docker"
sed -i '/^\(docker\.io\|containerd\|runc\)$/d' "${R}/packages"
uninstall -y
ln -s fake "${fake}/docker"
check 'the data of a Docker that somebody else removed stays' kept /var/lib/docker/volumes

# Cut off after the console was gone. What it had at Cloudflare was settled by that run, or not.
for case in settled open; do
  complete "record-domain-${case}"
  rm -r "${R}/etc/redgres" "${R}/var/lib/redgres"
  [[ "${case}" == open ]] || (umask 077 && : >"${R}/var/lib/redgres-install/domain-done")
  uninstall -y
  if [[ "${case}" == settled ]]; then
    check 'the next run does not ask again about Cloudflare' not_printed 'Look at Cloudflare yourself'
  else
    check 'a run that cannot know it says where to look at Cloudflare' printed 'Look at Cloudflare yourself'
  fi
  check "and it finishes (${case})" gone /var/lib/redgres-install
done

complete record-docker-was-here 'package docker.io' 'package containerd' 'package runc'
uninstall -y
check 'a Docker that was here before stays' docker_stays
check 'and the end says why' printed 'Docker (it was here before)'
check 'the rest goes' left bash containerd docker.io runc

for case in container image volume network; do
  complete "record-foreign-${case}"
  case "${case}" in
    container) echo 'c9|shop|shop' >>"${R}/containers" ;;
    image) echo 'i9|nginx|1.29' >>"${R}/images" ;;
    volume) echo 'shop_data|' >"${R}/volumes" ;;
    network) echo 'shop_net|' >"${R}/networks" ;;
  esac
  uninstall -y
  check "a ${case} of somebody else keeps Docker" docker_stays
  check "and is named (${case})" printed "Docker (others use it: ${case} "
  check "and the rest goes (${case})" left bash containerd docker.io runc
  check "and forwarding stays on for it (${case})" test "$(cat "${R}/proc/sys/net/ipv4/ip_forward")" -eq 1
done

# The network in which containers of the owner reach Redis goes, and they stay.
complete redis-guests
echo 'redgres|com.docker.compose.network=redgres,com.docker.compose.project=redgres' >"${R}/networks"
printf 'redgres-redis|redgres\nshop-web-1|shop\nworker|\n' >"${R}/guests"
printf 'c8|shop-web-1|shop\nc9|worker|\n' >>"${R}/containers"
uninstall -y
check 'the containers of the owner that lose Redis are named' printed 'redgres. Your containers go on without it: shop-web-1, worker'
check 'they leave the network of Redgres' called '^docker network disconnect -f redgres shop-web-1$'
check 'also one that stands still' called '^docker network disconnect -f redgres worker$'
check 'the container of Redis does not count' not_called '^docker network disconnect -f redgres redgres-redis'
check 'then the network goes' called '^docker network rm redgres$'
check 'and nothing of theirs is removed' not_called '^docker (rm|stop) .*(c8|c9)'
complete redis-foreign-network
echo 'redgres|' >"${R}/networks"
echo 'shop-web-1|shop' >"${R}/guests"
uninstall -y
check 'a network of somebody else with this name stays' not_called '^docker network (rm|disconnect)'

# Images can ask for a volume that nobody named. Theirs go, and those of others keep Docker.
unnamed="$(printf 'ab%.0s' {1..32})"
for case in ours others; do
  complete "record-unnamed-${case}"
  touch "${R}/etc/redgres/"{redis,expert-tools}-compose.yml
  printf '%s|com.docker.volume.anonymous=\n' "${unnamed}" >"${R}/volumes"
  [[ "${case}" == others ]] || echo "c1|${unnamed}" >"${R}/mounts"
  uninstall -y
  if [[ "${case}" == ours ]]; then
    check 'an unnamed volume of our own container goes with it' test ! -s "${R}/volumes"
    check 'and does not keep Docker' left bash
  else
    check 'an unnamed volume of somebody else keeps Docker' docker_stays
    check 'and is told in words' printed 'Docker (others use it: a volume without a name)'
    check 'and is still there' grep -q "^${unnamed}|" "${R}/volumes"
  fi
done

complete record-docker-silent
: >"${R}/docker-silent"
mkdir -p "${R}/var/lib/docker/containers/4711"
uninstall -y
check 'a Docker that does not answer stays' docker_stays
check 'and the end says so' printed 'Docker (it does not answer'

# Debian 13 has the command of Docker in a package of its own, and it comes after the service.
for case in command answer image; do
  complete "record-docker-holds-nothing-${case}"
  mkdir -p "${R}/var/lib/docker/image/overlay2/imagedb/content/sha256"
  touch "${R}/var/lib/docker/volumes/metadata.db"
  if [[ "${case}" == command ]]; then rm "${fake}/docker"; else : >"${R}/docker-silent"; fi
  [[ "${case}" != image ]] || : >"${R}/var/lib/docker/image/overlay2/imagedb/content/sha256/4711"
  uninstall -y
  ln -sf fake "${fake}/docker"
  if [[ "${case}" == image ]]; then
    check 'a Docker that nobody can ask and that has an image stays' docker_stays
  else
    check "one that came with the installation and holds nothing goes (without ${case})" eval 'left bash && gone /var/lib/docker /var/lib/containerd'
    check "and it is stopped first (without ${case})" called '^systemctl stop docker'
  fi
done

# A power cut took the files of a container, so Docker cannot remove it.
for case in goes stays; do
  complete "record-container-lost-${case}"
  : >"${R}/rm-fails"
  [[ "${case}" == goes ]] || echo 'c9|shop|shop' >>"${R}/containers"
  uninstall -y
  if [[ "${case}" == goes ]]; then
    check 'a container that Docker cannot remove goes with Docker' eval 'left bash && gone /var/lib/docker && [[ "${rc}" -eq 0 ]] && not_printed "could not be removed"'
  else
    check 'it is a failure when Docker stays for others' eval 'docker_stays && [[ "${rc}" -eq 1 ]] && printed "A container of Redgres could not be removed"'
  fi
done

# Killed after apt had told dpkg what goes.
complete record-purge-begun
echo purge >"${R}/want"
uninstall -y
check 'packages that a killed run had marked already go as well' eval 'left bash && [[ "${rc}" -eq 0 ]] && gone /var/lib/redgres-install'

complete record-by-hand
printf 'libfoo\npython3\n' >"${R}/by-hand"
uninstall -y
check 'a package that somebody chose by hand since then stays, one that we asked for does not' left bash libfoo

# A question without an answer, and a package of somebody else that needs Docker.
for case in no-answer docker-needed; do
  complete "record-${case}"
  if [[ "${case}" == no-answer ]]; then
    : >"${R}/no-answer"
  else
    echo shop >>"${R}/packages"
    printf '%s\n' 'shop docker.io' 'docker.io containerd' 'containerd runc' >"${R}/needs"
  fi
  uninstall -y
  check "Docker stays, and runs on (${case})" docker_stays
  check "and its network (${case})" eval 'not_called "^iptables .* -X DOCKER" && [[ "$(cat "${R}/proc/sys/net/ipv4/ip_forward")" -eq 1 ]]'
  check "and it is told (${case})" printed "$([[ "${case}" == no-answer ]] && printf 'because it is not clear what needs them' || printf 'that something else needs now (')"
done

complete record-needed
echo shop >>"${R}/packages"
echo 'shop python3' >"${R}/needs"
uninstall -y
check 'a package that something newer needs stays' left bash python3 shop
check 'and is named' printed '1 package that something else needs now (python3)'
check 'which is no failure' test "${rc}" -eq 0

# Updates bring packages that no install of ours knew.
complete record-came-later 'package old'
printf '%s\n' old makeish gclib wanted shared shop >>"${R}/packages"
echo 'makeish make' >"${R}/provides"
printf '%s\n' 'postgresql-common make' 'makeish gclib' 'makeish old' 'pgbouncer wanted' 'libfoo shared' 'shop shared' >"${R}/needs"
echo wanted >"${R}/by-hand"
uninstall -y
check 'what a later update of our packages brought goes, unless somebody chose or needs it' left bash old shared shop wanted
check 'and nobody hears that it was ours' eval 'not_printed "needs now" && [[ "${rc}" -eq 0 ]]'

# Debian 13: the one of the PostgreSQL project takes the place of the one that brought the key.
# What only that one needed went during the installation, and is still in the record.
complete record-common-renewed
echo postgresql-client-common >>"${R}/packages"
printf '%s\n' postgresql-client-common postgresql-common-dev perl-run 'asked postgresql-common' 'asked postgresql-common' >>"${R}/var/lib/redgres-install/brought"
echo postgresql-common >"${R}/by-hand"
uninstall -y
check 'the renewed postgresql-common goes, with the one for the client' left bash
check 'and what had gone before is not named' eval 'not_printed "needs now" && not_printed postgresql-common-dev && not_called "purge.*perl-run" && [[ "${rc}" -eq 0 ]]'

complete record-came-later-cut
echo makeish >>"${R}/packages"
(umask 077 && printf 'postgresql-common\nmakeish\nmine\n' >"${R}/var/lib/redgres-install/packages-go")
uninstall -y
check 'and also when a run was cut off after what needed it had gone' left bash

# A power cut in the first minute of the installation left the record empty, or cut it.
for case in empty cut; do
  complete "record-${case}"
  printf 'libc6\npasswd\n' >>"${R}/packages"
  if [[ "${case}" == empty ]]; then : >"${R}/var/lib/redgres-install/before"; else sed -i '/^end$/d' "${R}/var/lib/redgres-install/before"; fi
  echo 'docker.io passwd' >"${R}/needs"
  uninstall -y
  check "a record that is not whole counts as none, and no package of the system goes (${case})" eval \
    'grep -qx passwd "${R}/packages" && grep -qx libc6 "${R}/packages" && docker_stays'
done

complete record-settings-left
echo mta >"${R}/settings-left"
echo 'pgbouncer mta' >"${R}/needs"
uninstall -y
check 'settings that are left of a package of somebody else stay' eval 'left bash && not_called "^apt-get .*purge.* mta"'

# A library of ours is here for another architecture as well, for a game server for example.
complete record-foreign
printf 'libfoo\n' >"${R}/foreign"
uninstall -y
check 'the same package of another architecture does not keep ours' eval 'left bash && [[ "${rc}" -eq 0 ]]'
check 'and is not named' not_called 'i386'

# PostgreSQL stays because it could not be deleted, and the rest is gone. Then the owner
# installs a package of the list again.
complete record-second-run
: >"${R}/drop-fails"
uninstall -y
check 'when PostgreSQL cannot be deleted the records stay' eval 'kept /var/lib/redgres-install/brought && [[ "${rc}" -eq 1 ]] && ! grep -qx libfoo "${R}/packages"'
check 'and no list, for nothing of it is left to finish' gone /var/lib/redgres-install/packages-go
rm "${R}/drop-fails"
echo libfoo | tee -a "${R}/packages" >"${R}/by-hand"
uninstall -y
check 'and the next run leaves what the owner installed since then' left bash libfoo

complete record-recommended
echo shop >>"${R}/packages"
printf 'shop\tlibbar, other | libfoo (>= 2), more\n' >"${R}/recommends"
uninstall -y
check 'a package that something newer recommends stays' left bash libfoo shop

complete record-recommended-foreign
echo libfoo >"${R}/foreign"
printf 'libfoo:i386\tpython3\n' >"${R}/recommends"
uninstall -y
check 'also when that is a package of another architecture with a name of ours' left bash python3

complete record-more-would-go
echo shop >>"${R}/packages"
echo 'Remv shop [1.0]' >"${R}/more-goes"
uninstall -y
check 'when apt would take more, it takes none of the list' eval 'grep -qx shop "${R}/packages" && grep -qx python3 "${R}/packages" && not_called "^apt-get .*purge.*python3$"'
check 'and that is a failure' test "${rc}" -eq 1

complete record-purge-fails
echo 'E: Sub-process /usr/bin/dpkg returned an error code (1)' >"${R}/purge-fails"
uninstall -y
log="$(sed -n 's/.*All of it: //p' "${R}/out")"
check 'a purge that fails is no success' test "${rc}" -eq 1
check 'and not called one' not_printed 'is gone from this server'
check 'the end of the log is there' printed 'returned an error code (1)'
check 'and all of it, for root only' eval '[[ -f "${log}" && "$(stat -c %a "${log%/*}")" == 700 ]]'
check 'and the list, with only what is still here' eval '[[ -s "${R}/var/lib/redgres-install/packages-go" && -z "$(grep -Fxv -f "${R}/packages" "${R}/var/lib/redgres-install/packages-go")" ]]'
check 'and the records, for the next run' kept /var/lib/redgres-install/before /var/lib/redgres-install/brought
mv "${R}/purge-fails" "${R}/purge-works"
uninstall -y
check 'the next run finishes' eval 'left bash && gone /var/lib/redgres-install && [[ "${rc}" -eq 0 ]]'
check 'and leaves no log, also not that of the run before' test -z "$(ls "${R}/tmp")"

complete record-not-root-only
chmod 666 "${R}/var/lib/redgres-install/before"
uninstall -y
check 'a list that others can write counts for nothing' docker_stays

complete record-name
echo redgres >"${R}/proc/sys/kernel/hostname"
printf '127.0.0.1 localhost\n127.0.1.1 redgres\n10.0.0.9 shop\n' >"${R}/etc/hosts"
uninstall -y
check 'the server gets its old name back' test "$(cat "${R}/proc/sys/kernel/hostname")" == web0
check 'which the list says first' printed 'goes back to web0'
check 'and the line of the installer in /etc/hosts goes, no other' test "$(cat "${R}/etc/hosts")" == $'127.0.0.1 localhost\n10.0.0.9 shop'

complete record-foreign-cluster
cluster 16 main 5433
uninstall -y
check 'next to a PostgreSQL of somebody else only our version goes' eval '! grep -qx postgresql-18 "${R}/packages" && grep -qx postgresql-16 "${R}/packages"'
check 'and its data stays' kept /var/lib/postgresql/16/main/PG_VERSION
complete record-foreign-cluster-same-version
cluster 18 other 5433
uninstall -y
check 'a second cluster of our version keeps its packages' eval 'grep -qx postgresql-18 "${R}/packages" && kept /var/lib/postgresql/18/other/PG_VERSION'
complete record-drop-fails
: >"${R}/drop-fails"
uninstall -y
check 'a cluster that could not be deleted keeps its packages, too' eval 'grep -qx postgresql-18 "${R}/packages" && kept /var/lib/postgresql/18/main/PG_VERSION'

complete list-only
uninstall --list
check '--list needs no terminal and changes nothing' eval '[[ "${rc}" -eq 0 ]] && kept /etc/redgres /var/lib/redgres-install && left bash containerd docker.io libfoo pgbouncer postgresql-18 postgresql-common python3 runc && not_called "^(pg_dropcluster|docker (rm|rmi|stop)|userdel|systemctl (stop|disable))"'
check 'and names every package' printed 'containerd docker.io libfoo pgbouncer postgresql-18 postgresql-common python3 runc'

complete app-only-records
uninstall -y --app-only
check '--app-only keeps the records for a full removal later' kept /var/lib/redgres-install/{manifest,before,brought}
check 'and every package' left bash containerd docker.io libfoo pgbouncer postgresql-18 postgresql-common python3 runc
check 'and says what still runs' printed 'PostgreSQL 18     127.0.0.1:5432'
uninstall -y
check 'and that later removal is complete' left bash

empty_host nothing-here
echo 'c1|redisinsight|' >"${R}/containers"
uninstall -y
check 'a server without Redgres: said, with status 0' eval '[[ "${rc}" -eq 0 ]] && printed "Redgres is not on this server."'
check 'and nothing is touched' not_called '^(apt-get|docker (rm|rmi|stop)|userdel|systemctl (stop|disable))'

# --- AlmaLinux ---
alma=1
alma_cluster() { # VERSION
  mkdir -p "${R}/var/lib/pgsql/$1/"{data/base,backups} "${R}/etc/postgresql/$1/main/conf.d"
  echo "$1" >"${R}/var/lib/pgsql/$1/data/PG_VERSION"
  : >"${R}/var/lib/pgsql/$1/data/postgresql.conf"
  : >"${R}/etc/postgresql/$1/main/postgresql.conf"
  printf 'postgresql%s\n' "$1" "$1-server" "$1-libs" >>"${R}/packages"
}
alma_files() { # [VERSION]
  mkdir -p "${R}"/etc/{yum.repos.d,pki/rpm-gpg,logrotate.d,pgbouncer} "${R}/var/log/pgbouncer" "${R}"/var/cache/dnf/{"redgres-postgresql-${1:-18}-0a1b",baseos-0a1b}
  mkdir -p "${R}/etc/systemd/system/postgresql-${1:-18}.service.d"; touch "${R}/etc/systemd/system/postgresql-${1:-18}.service.d/"{redgres,owner}.conf
  touch "${R}"/etc/yum.repos.d/{redgres-postgresql,docker-ce,almalinux}.repo "${R}/etc/pki/rpm-gpg/redgres-pgdg.asc" "${R}/etc/logrotate.d/redgres-postgresql" "${R}/var/log/pgbouncer/x.log"
  echo 'auth_user = redgres_admin' >"${R}/etc/pgbouncer/pgbouncer.ini.rpmsave"
  echo pgbouncer >>"${R}/packages"
}

for version in 19 18; do
  new_host "alma-full-${version}"
  full_stack_files "${version}"
  manifest "postgres_cluster=${version}/main" postgres_packages=installed pgbouncer=1
  alma_cluster "${version}"
  alma_files "${version}"
  uninstall -y
  check "AlmaLinux: the packages of Redgres go, and nothing that came with them (${version})" called "^dnf -y --setopt=clean_requirements_on_remove=False remove .*postgresql${version}-server"
  check "AlmaLinux: apt removes nothing (${version})" not_called '^(apt-get .*(purge|remove)|pg_dropcluster|pg_ctlcluster)'
  check "AlmaLinux: cluster, settings and PgBouncer are gone (${version})" gone /var/lib/pgsql /etc/postgresql /etc/pgbouncer /var/log/postgresql /var/log/pgbouncer /var/lib/redgres-install
  check "AlmaLinux: so are the files that no package owns (${version})" gone /etc/yum.repos.d/redgres-postgresql.repo /etc/pki/rpm-gpg/redgres-pgdg.asc /etc/logrotate.d/redgres-postgresql
  check "AlmaLinux: and what the installer put beside the unit of PostgreSQL (${version})" gone "/etc/systemd/system/postgresql-${version}.service.d/redgres.conf"
  check "AlmaLinux: but not what the owner put there (${version})" kept "/etc/systemd/system/postgresql-${version}.service.d/owner.conf"
  check "AlmaLinux: and what dnf kept of that repository (${version})" gone "/var/cache/dnf/redgres-postgresql-${version}-0a1b"
  check "AlmaLinux: the other repositories stay (${version})" kept /etc/yum.repos.d/docker-ce.repo /etc/yum.repos.d/almalinux.repo /var/cache/dnf/baseos-0a1b
done

new_host alma-with-foreign
full_stack_files 18
manifest postgres_cluster=18/main postgres_packages=installed pgbouncer=1
alma_cluster 18
alma_cluster 17
alma_files
uninstall -y
check 'AlmaLinux: the cluster of somebody else keeps its data' kept /var/lib/pgsql/17/data/PG_VERSION /etc/postgresql/17/main/postgresql.conf
check 'AlmaLinux: and the packages stay with it' not_called '^dnf .*remove.*postgresql'
check 'AlmaLinux: the cluster of Redgres is gone' gone /var/lib/pgsql/18/data/PG_VERSION /etc/postgresql/18
check 'AlmaLinux: its unit was turned off first' called '^systemctl disable --now postgresql-18.service'

# A server whose data is somewhere else. ARGS: UNIT, what systemd shows of it
alma_unit() {
  mkdir -p "${R}"/{show,enabled,active}
  echo 'ExecStart=/usr/bin/postgres' >"${R}/etc/systemd/system/$1"
  printf '%s\n' "${@:2}" >"${R}/show/$1"
}
alma_data() { # DIRECTORY VERSION
  mkdir -p "${R}$1"
  echo "$2" >"${R}$1/PG_VERSION"
}
alma_host() { # NAME
  new_host "$1"
  full_stack_files 18
  manifest postgres_cluster=18/main postgres_packages=installed pgbouncer=1
  alma_cluster 18
  alma_files
}
alma_process() { # FOLDER it runs in
  mkdir -p "${R}/proc/77/ns"
  ln -s "$(readlink /proc/self/ns/pid)" "${R}/proc/77/ns/pid"
  ln -s "$1" "${R}/proc/77/cwd"
  echo 77 >"${R}/running"
}
# The usual way, a drop-in; the command; a file; a server that is off and one that runs.
for how in environment command file off no-disk running; do
  alma_host "alma-elsewhere-${how}"
  printf 'postgresql17%s\n' '' -server >>"${R}/packages"
  where='/srv/pg 17'
  [[ "${how}" == environment ]] || where=/srv/pg17
  alma_data "${where}" 17
  shown='ExecStart={ path=/usr/pgsql-17/bin/postgres ; argv[]=/usr/pgsql-17/bin/postgres -D ${PGDATA} ; ignore_errors=no ; }'
  case "${how}" in
    environment) alma_unit postgresql-17.service "${shown}" "Environment=PGDATA=/var/lib/pgsql/17/data/ LANG=C \"PGDATA=${R}${where}/\"" ;;
    command) alma_unit shop-db.service "${shown/\$\{PGDATA\}/${R}${where}}" "Environment=PGDATA=/var/lib/pgsql/17/data" ;;
    file)
      echo "PGDATA='${R}${where}'" >"${R}/etc/pg17.env"
      alma_unit postgresql@shop.service "${shown}" "EnvironmentFiles=${R}/etc/pg17.env (ignore_errors=no)" ;;
    off | no-disk) alma_unit postgresql-17.service "${shown}" "Environment=PGDATA=${R}${where}" ;;
    running) alma_process "${R}${where}" ;;
  esac
  [[ "${how}" == @(off|running) ]] || : >"${R}/enabled/$(ls "${R}/show")"
  [[ "${how}" != no-disk ]] || rm "${R}${where}/PG_VERSION"
  uninstall -y
  check "AlmaLinux: a PostgreSQL with its data elsewhere counts as one that stays (${how})" printed "PostgreSQL ${R}${where} (not from Redgres)"
  check "AlmaLinux: so all packages stay, and that of Redgres is gone (${how})" test "$(grep -c '^dnf .*remove.*postgresql' "${R}/calls") $(ls "${R}/var/lib/pgsql/18/data" | wc -l)" = '0 0'
  check "AlmaLinux: and its unit was not stopped (${how})" not_called '^systemctl .*(disable|stop).*(17|shop)'
done

alma_host alma-container
mkdir -p "${R}/proc/77/ns"
ln -s 'pid:[1]' "${R}/proc/77/ns/pid"
ln -s /var/lib/postgresql/data "${R}/proc/77/cwd"
echo 77 >"${R}/running"
alma_unit backup.service 'ExecStart={ path=/usr/bin/pg_dump ; argv[]=/usr/bin/pg_dump -Upostgres ; }'
uninstall -y
check 'AlmaLinux: a PostgreSQL in a container holds nothing back' called '^dnf .*remove.*postgresql18-server'

alma_host alma-strange-name
alma_data $'/srv/\e]0;x' 17
alma_process "${R}"$'/srv/\e]0;x'
uninstall -y
check 'AlmaLinux: the name of a folder writes no commands to the terminal' printed "PostgreSQL ${R}/srv/?]0;x (not from Redgres)"

# Anybody can start a program called postgres, in a folder with any name, and end it after
# the list is made: a folder that is in use is never emptied.
alma_host alma-chosen
mkdir -p "${R}/tmp/a"$'\n'"${R}/srv/dumps" "${R}/srv/dumps"
touch "${R}/srv/dumps/keep" "${R}/tmp/a"$'\n'"${R}/srv/dumps/PG_VERSION"
alma_process "${R}/tmp/a"$'\n'"${R}/srv/dumps"
: >"${R}/ends"
uninstall -y --purge-all-databases
check 'AlmaLinux: a line break in a folder names no second one' kept /srv/dumps/keep
check 'AlmaLinux: and the list has it on one line' printed "/tmp/a?${R}/srv/dumps"
alma_host alma-no-data
mkdir -p "${R}/srv/dumps"
touch "${R}/srv/dumps/keep"
alma_process "${R}/srv/dumps"
: >"${R}/ends"
uninstall -y --purge-all-databases
check 'AlmaLinux: a folder without PG_VERSION is no data folder' kept /srv/dumps/keep
check 'AlmaLinux: and holds no package back' called '^dnf .*remove.*postgresql18-server'
if [[ "${EUID}" -eq 0 ]]; then
  for what in folder file link; do
    alma_host "alma-not-theirs-${what}"
    alma_data /srv/dumps 17
    touch "${R}/srv/dumps/keep"
    case "${what}" in
      folder) chown 4321 "${R}/srv/dumps" ;;
      file) chown 4321 "${R}/srv/dumps/PG_VERSION" ;;
      link) mv "${R}/srv/dumps/PG_VERSION" "${R}/srv/17"; ln -s ../17 "${R}/srv/dumps/PG_VERSION" ;;
    esac
    alma_unit shop-db.service "Environment=PGDATA=${R}/srv/dumps"
    uninstall -y --purge-all-databases
    check "AlmaLinux: a folder that is not of the account of the server is not emptied (${what})" kept /srv/dumps/keep
    check "AlmaLinux: and the list says why (${what})" printed "PostgreSQL ${R}/srv/dumps (not a data folder of the account postgres)"
  done
fi
# It was a data folder when the list was made, and is none any more after the question.
alma_host alma-later
alma_data /srv/dumps 17
touch "${R}/srv/dumps/keep"
alma_unit shop-db.service "Environment=PGDATA=${R}/srv/dumps"
echo "rm -f '${R}/srv/dumps/PG_VERSION'" >"${R}/on-disable"
uninstall -y --purge-all-databases
check 'AlmaLinux: the look is repeated right before the folder is emptied' kept /srv/dumps/keep

alma_host alma-own
alma_data /var/lib/pgsql/data 13
echo postgresql-server >>"${R}/packages"
uninstall -y
check 'AlmaLinux: the PostgreSQL of AlmaLinux keeps its data' kept /var/lib/pgsql/data/PG_VERSION
check 'AlmaLinux: and every package' not_called '^dnf .*remove.*postgresql'

alma_host alma-other-packages
printf 'postgresql%s\n' -server 17 17-server >>"${R}/packages"
uninstall -y
check 'AlmaLinux: only the packages of the version of Redgres go' test "$(grep postgresql "${R}/packages" | tr '\n' ' ')" = 'postgresql-server postgresql17 postgresql17-server '
check 'AlmaLinux: the home that the others need stays' kept /var/lib/pgsql
check 'AlmaLinux: the folder of the removed version and its repository do not' gone /var/lib/pgsql/18 /etc/postgresql /etc/yum.repos.d/redgres-postgresql.repo

# psycopg2 came with PgBouncer; php is a program of the owner. dnf knows no reason for a package
# that came with rpm alone.
for who in ours theirs theirs-by-rpm; do
  alma_host "alma-library-${who}"
  printf '%s\n' python3-psycopg2 pgbouncer postgresql18-server >"${R}/needs-libpq"
  printf '%s\n' bash pgbouncer postgresql18-server >"${R}/user-installed"
  [[ "${who}" == ours ]] || echo php-pgsql >>"${R}/needs-libpq"
  [[ "${who}" != theirs ]] || echo php-pgsql >>"${R}/user-installed"
  [[ "${who}" != theirs-by-rpm ]] || echo 'unknown php-pgsql' >>"${R}/user-installed"
  uninstall -y
  check "AlmaLinux: PostgreSQL goes, whoever needs its library (${who})" called '^dnf .*remove postgresql18 .*postgresql18-server'
  if [[ "${who}" == ours ]]; then
    check 'AlmaLinux: the library goes, too, when only PgBouncer of Redgres needs it' called '^dnf .*remove .*postgresql18-libs'
  else
    check 'AlmaLinux: the library stays for a program of the owner, with its repository' kept /etc/yum.repos.d/redgres-postgresql.repo /etc/pki/rpm-gpg/redgres-pgdg.asc
    check 'AlmaLinux: and dnf is not asked to remove it' not_called '^dnf .*remove .*postgresql18-libs'
    check 'AlmaLinux: the list says so' printed 'the client library of PostgreSQL (another program needs it)'
    check 'AlmaLinux: and nothing is reported as left over' not_printed 'still installed'
  fi
done
# An extension that the console installed: chosen by hand for dnf, and in the record as asked for.
for who in ours theirs; do
  alma_host "alma-extension-${who}"
  record "$(printf 'package bash\nuser root\ngroup root')" postgresql18-server postgresql18 postgresql18-libs pgbouncer pgvector_18 postgis37_18 geos311 'asked pgbouncer' 'asked pgvector_18' 'asked postgis37_18'
  printf '%s\n' bash pgvector_18 postgis37_18 geos311 >>"${R}/packages"
  printf '%s\n' pgbouncer postgresql18-server pgvector_18 postgis37_18 | tee "${R}/needs-libpq" >"${R}/user-installed"
  [[ "${who}" == ours ]] || alma_cluster 17
  uninstall -y
  if [[ "${who}" == ours ]]; then
    check 'AlmaLinux: extensions of the console go with PostgreSQL, and hold nothing back' left bash
  else
    check 'AlmaLinux: next to another PostgreSQL those of its version go as well' eval '! grep -qE "_18$" "${R}/packages"'
  fi
done
alma_host alma-extension-stays
record "$(printf 'package bash\nuser root\ngroup root')" postgresql18-server postgresql18 postgresql18-libs pgbouncer pgvector_18 postgis37_18 geos311 'asked pgbouncer' 'asked pgvector_18' 'asked postgis37_18'
printf '%s\n' bash pgvector_18 postgis37_18 geos311 >>"${R}/packages"
echo 'postgis37_18 geos311' >"${R}/needs"
mkdir -p "${R}/srv/other"
alma_data /srv/other 18
alma_unit shop-db.service "Environment=PGDATA=${R}/srv/other"
uninstall -y
check 'AlmaLinux: a PostgreSQL that stays keeps the extensions of its version, and what these need' eval '[[ "$(grep -cxE "postgresql18-server|pgvector_18|postgis37_18|geos311" "${R}/packages")" -eq 4 ]]'

alma_host alma-library-pgbouncer
sed -i '/pgbouncer/d' "${R}/var/lib/redgres-install/manifest"
echo pgbouncer | tee "${R}/needs-libpq" >"${R}/user-installed"
uninstall -y
check 'AlmaLinux: a PgBouncer that is not of Redgres keeps its library as well' not_called '^dnf .*remove .*(postgresql18-libs|pgbouncer)'

alma_host alma-moved
alma_unit postgresql-18.service "Environment=PGDATA=${R}/srv/pg18"
alma_data /srv/pg18 18
mkdir -p "${R}/etc/pki/tls/private"
touch "${R}/etc/pki/tls/private/ssl-cert-snakeoil."{key,pem}
uninstall -y
check 'AlmaLinux: a cluster whose unit points elsewhere is left alone, with settings and certificate' kept /etc/pki/tls/private/ssl-cert-snakeoil.key /srv/pg18/PG_VERSION /etc/postgresql/18/main/postgresql.conf /var/lib/pgsql/18/data/PG_VERSION
check 'AlmaLinux: and says why' printed 'PostgreSQL 18/main (its unit uses another data folder)'
check 'AlmaLinux: and its unit' not_called '^systemctl .*(disable|stop).*postgresql-18'

alma_host alma-link
mkdir -p "${R}/srv/of-root"
touch "${R}/srv/of-root/"{.root-only,keep}
rm -r "${R}/var/lib/pgsql/18/data"
ln -s "${R}/srv/of-root" "${R}/var/lib/pgsql/18/data"
uninstall -y
check 'AlmaLinux: a link in place of the data does not lead root elsewhere' kept /srv/of-root/keep
check 'AlmaLinux: postgres deletes its data itself' called '&& "\$@" _ .*/18/data bash -c find '

alma_host alma-ports
printf '%s\n' 4711 /var/lib/pgsql/18/data 1790000000 5433 /run/postgresql >"${R}/var/lib/pgsql/18/data/postmaster.pid"
uninstall -y
check 'AlmaLinux: the names of the databases come from the cluster that goes' called '^setpriv .* psql .* -p 5433 '
check 'AlmaLinux: and are listed' printed '1 database, 16 MB: orders'

alma_host alma-everything
alma_unit shop-db.service "Environment=PGDATA=${R}/srv/pg17"
: >"${R}/enabled/shop-db.service"
alma_data /srv/pg17 17
echo postgresql17-server >>"${R}/packages"
uninstall -y --purge-all-databases
check 'AlmaLinux: --purge-all-databases also finds the data elsewhere' gone /srv/pg17/PG_VERSION
check 'AlmaLinux: after it turned off its unit' called '^systemctl disable --now shop-db.service'
check 'AlmaLinux: and removes the packages of every version' called '^dnf .*remove.*postgresql17-server'

new_host alma-app-only
alma_cluster 18
alma_files
uninstall -y
check 'AlmaLinux: a host without the database part of Redgres keeps all of it' kept /var/lib/pgsql/18/data/PG_VERSION /etc/postgresql/18/main/postgresql.conf /etc/pgbouncer/pgbouncer.ini.rpmsave
check 'AlmaLinux: and its packages' not_called '^dnf .*remove'

alma_host alma-record
record "$(printf 'package bash\nuser root\ngroup root')" docker-ce containerd.io docker-ce-cli postgresql18-server postgresql18 postgresql18-libs pgbouncer python3 epel-release certbot 'asked docker-ce' 'asked certbot'
printf '%s\n' bash docker-ce containerd.io docker-ce-cli python3 epel-release certbot shop >>"${R}/packages"
: >"${R}/containers"
uninstall -y
check 'AlmaLinux: with the list of the installer only what was here before is left, and what came since' left bash shop
check 'AlmaLinux: and the repository of Docker is gone' gone /etc/yum.repos.d/docker-ce.repo

# Docker gives firewalld a zone, and rpm leaves folders and the home of an account.
for case in alone unsaved; do
  alma_host "alma-traces-${case}"
  record "$(printf 'package bash\nuser root\ngroup root')" docker-ce containerd.io pgbouncer 'asked docker-ce' 'asked pgbouncer'
  printf '%s\n' bash docker-ce containerd.io >>"${R}/packages"
  : >"${R}/containers"
  mkdir -p "${R}/etc/firewalld/"{zones,policies} "${R}/usr/libexec/docker/cli-plugins" "${R}/usr/share/"{docker-ce/selinux,zsh/vendor-completions} "${R}/home/pgbouncer"
  # Of the zones that Redgres had a rule in, one is again as firewalld brings it.
  mkdir -p "${R}/usr/lib/firewalld/zones"
  echo '<zone/>' | tee "${R}/usr/lib/firewalld/zones/"{external,public}.xml >"${R}/etc/firewalld/zones/external.xml"
  touch "${R}/etc/firewalld/zones/external.xml.old"
  ln -s /none "${R}/etc/firewalld/zones/mine.xml"
  echo '<zone>more</zone>' | tee "${R}/etc/firewalld/"{zones/docker,zones/public,policies/docker-forwarding}.xml >/dev/null
  touch "${R}/usr/share/zsh/vendor-completions/_mine"
  echo pgbouncer >>"${R}/accounts"
  printf 'docker (active)\n  target: ACCEPT\n  interfaces: docker0\n' >"${R}/zones-now"
  [[ "${case}" == alone ]] || printf 'home (active)\n  ports: 7000/tcp\n' >>"${R}/zones-now"
  uninstall -y
  check "AlmaLinux: the zone of Docker goes, and no other (${case})" eval 'gone /etc/firewalld/zones/docker.xml /etc/firewalld/policies/docker-forwarding.xml && kept /etc/firewalld/zones/public.xml'
  check "AlmaLinux: a zone file that says nothing of its own goes, too (${case})" gone /etc/firewalld/zones/external.xml /etc/firewalld/zones/external.xml.old
  check "AlmaLinux: one that cannot be compared stays (${case})" test -L "${R}/etc/firewalld/zones/mine.xml"
  if [[ "${case}" == alone ]]; then
    check 'AlmaLinux: and firewalld forgets it' called '^firewall-cmd --reload'
    check 'AlmaLinux: empty folders of the packages go, one with a file of somebody else stays' eval 'gone /usr/libexec/docker /usr/share/docker-ce && kept /usr/share/zsh/vendor-completions/_mine'
    check 'AlmaLinux: the account of PgBouncer goes with its empty home' eval 'gone /home/pgbouncer && ! grep -qx pgbouncer "${R}/accounts"'
  else
    check 'AlmaLinux: firewalld with rules that are not saved is left alone' not_called '^firewall-cmd --reload'
    check 'AlmaLinux: and that is told' printed 'firewalld has rules that are not saved'
  fi
done

alma_host alma-record-needed
record "$(printf 'package bash')" docker-ce containerd.io python3 'asked docker-ce'
printf '%s\n' bash docker-ce containerd.io python3 shop >>"${R}/packages"
echo 'shop python3' >"${R}/needs"
: >"${R}/containers"
uninstall -y
check 'AlmaLinux: a package that something newer needs stays' eval 'grep -qx python3 "${R}/packages" && ! grep -qx docker-ce "${R}/packages"'
alma_host alma-record-needed-by-rule
record "$(printf 'package bash')" docker-ce containerd.io python3 'asked docker-ce'
printf '%s\n' bash docker-ce containerd.io python3 rich-shop >>"${R}/packages"
echo 'rich-shop python3' >"${R}/needs"
: >"${R}/containers"
uninstall -y
check 'AlmaLinux: also when rpm names it in a rule with brackets' \
  eval 'grep -qx python3 "${R}/packages" && ! grep -qx docker-ce "${R}/packages" && [[ "${rc}" -eq 0 ]]'
alma_host alma-record-32-bit
record "$(printf 'package bash')" docker-ce containerd.io python3 libfoo 'asked docker-ce'
printf '%s\n' bash docker-ce containerd.io python3 libfoo >>"${R}/packages"
echo libfoo >"${R}/foreign"
: >"${R}/containers"
uninstall -y
check 'AlmaLinux: a package that is here with 32 bit as well stays, for rpm takes both' \
  eval 'grep -qx libfoo "${R}/packages" && ! grep -qxE "docker-ce|python3" "${R}/packages" && not_called "^dnf .*remove.* libfoo"'
alma_host alma-record-came-later
record "$(printf 'package bash')" docker-ce containerd.io python3 'asked docker-ce'
printf '%s\n' bash docker-ce containerd.io python3 newlib shared shop >>"${R}/packages"
printf '%s\n' 'docker-ce newlib' 'python3 shared' 'shop shared' >"${R}/needs"
: >"${R}/containers"
uninstall -y
check 'AlmaLinux: what a later update of our packages brought goes, unless somebody needs it' \
  eval '! grep -qxE "docker-ce|newlib|python3" "${R}/packages" && [[ "$(grep -cxE "shop|shared|bash" "${R}/packages")" -eq 3 ]]'
alma_host alma-record-recommended
record "$(printf 'package bash\npackage old')" docker-ce containerd.io iptables-nft python3 'asked docker-ce' 'asked iptables-nft'
printf '%s\n' bash old docker-ce containerd.io iptables-nft python3 firewall >>"${R}/packages"
printf '%s\t%s\n' firewall iptables-nft old python3 docker-ce containerd.io >"${R}/recommends"
: >"${R}/containers"
uninstall -y
check 'AlmaLinux: a package that something newer recommends stays, and no other' \
  eval 'grep -qx iptables-nft "${R}/packages" && ! grep -qxE "docker-ce|containerd.io|python3" "${R}/packages"'
alma_host alma-record-docker-stays
record "$(printf 'package bash')" docker-ce containerd.io iptables-nft kernel-modules-extra kernel-modules-extra-matched python3 'asked docker-ce' 'asked iptables-nft' 'asked kernel-modules-extra'
printf '%s\n' bash docker-ce containerd.io iptables-nft kernel-modules-extra kernel-modules-extra-matched python3 >>"${R}/packages"
echo 'c9|shop|' >"${R}/containers"
uninstall -y
check 'AlmaLinux: Docker that stays keeps what it cannot start without' \
  eval '[[ "$(grep -cxE "docker-ce|containerd.io|iptables-nft|kernel-modules-extra(-matched)?" "${R}/packages")" -eq 5 ]] && ! grep -qx python3 "${R}/packages"'
alma_host alma-record-no-docker
record "$(printf 'package bash')" iptables-nft kernel-modules-extra python3 'asked iptables-nft' 'asked kernel-modules-extra'
printf '%s\n' bash iptables-nft kernel-modules-extra python3 >>"${R}/packages"
rm "${fake}/docker"
uninstall -y
ln -s fake "${fake}/docker"
check 'AlmaLinux: without Docker that goes, too' eval '! grep -qxE "iptables-nft|kernel-modules-extra|python3" "${R}/packages"'
# There Docker starts only when all packages are here. An installation that is cut off before that
# leaves one that does not answer, or a part of it, or only the repository.
for case in packages part command repository moved image; do
  alma_host "alma-docker-never-ran-${case}"
  record "$(printf 'package bash\nip_forward 0')"
  echo bash >"${R}/var/lib/redgres-install/coming"
  echo state=incomplete >"${R}/var/lib/redgres-install/journal"
  chmod 600 "${R}/var/lib/redgres-install/"{coming,journal}
  touch "${R}/etc/pki/rpm-gpg/redgres-docker.asc"
  : >"${R}/containers"
  : >"${R}/docker-silent"
  echo bash >>"${R}/packages"
  [[ "${case}" == repository ]] || echo containerd.io >>"${R}/packages"
  case "${case}" in
    packages | moved | image) printf 'docker-ce%s\n' '' -cli >>"${R}/packages" ;;
    command) echo docker-ce-cli >>"${R}/packages" ;;
    *) rm "${fake}/docker" ;;
  esac
  [[ "${case}" != moved ]] || { mkdir "${R}/etc/docker" && : >"${R}/etc/docker/daemon.json"; }
  store="${R}/var/lib/containerd/io.containerd.content.v1.content/blobs/sha256"
  [[ "${case}" != image ]] || { mkdir -p "${store}" && : >"${store}/4711"; }
  uninstall -y
  ln -sf fake "${fake}/docker"
  if [[ "${case}" == @(moved|image) ]]; then
    check "AlmaLinux: a Docker that does not answer stays when somebody gave it settings or an image (${case})" eval 'grep -qx docker-ce "${R}/packages" && kept /etc/yum.repos.d/docker-ce.repo'
  else
    check "AlmaLinux: a Docker that never ran goes with its repository (${case})" eval 'left bash && gone /etc/yum.repos.d/docker-ce.repo /etc/pki/rpm-gpg/redgres-docker.asc'
    check "AlmaLinux: and forwarding, which it did not turn on, stays (${case})" test "$(cat "${R}/proc/sys/net/ipv4/ip_forward")" -eq 1
  fi
done
# The power went after Docker had given firewalld its zone. One that was here before is not ours.
alma_host alma-lost-zone
record "$(printf 'package bash\npath /etc/firewalld/zones/home.xml')" docker-ce containerd.io 'asked docker-ce'
printf '%s\n' bash docker-ce containerd.io >>"${R}/packages"
: >"${R}/containers"
: >"${R}/docker-silent"
mkdir -p "${R}/var/lib/docker/image/overlay2/sha256" "${R}/etc/firewalld/"{zones,policies}
: >"${R}/var/lib/docker/image/overlay2/sha256/4711"
: >"${R}/etc/firewalld/zones/docker.xml"
: >"${R}/etc/firewalld/zones/home.xml"
printf '\0\0\0\0' >"${R}/etc/firewalld/policies/docker-forwarding.xml"
# shellcheck disable=SC2016
echo '[[ -e "${R}/etc/firewalld/zones/docker.xml" || -e "${R}/etc/firewalld/policies/docker-forwarding.xml" ]] || rm -f "${R}/docker-silent"' >"${R}/on-start"
uninstall -y
check 'AlmaLinux: a zone of Docker that a power cut left empty does not keep Docker' eval 'left bash && [[ "${rc}" -eq 0 ]]'
check 'AlmaLinux: firewalld starts again without it, and then Docker answers' eval 'called "^systemctl restart firewalld" && called "^systemctl start docker"'
check 'AlmaLinux: and an empty zone that was here before stays' kept /etc/firewalld/zones/home.xml

alma_host alma-interrupted
record "$(printf 'package bash')"
printf 'bash\nhtop\n' >"${R}/var/lib/redgres-install/coming"
chmod 600 "${R}/var/lib/redgres-install/coming"
printf '%s\n' bash htop python3 theirs >>"${R}/packages"
# dnf that was killed knows no reason for what it brought, and counts it as chosen by hand.
printf '%s\n' htop 'unknown python3' 'user theirs' >"${R}/user-installed"
# The names that rpm gives until all files of a package are there. One of them was here before.
mkdir -p "${R}/usr/bin"
touch "${R}/usr/bin/"{'python3;6b34ab16','mine;new'} "${R}/etc/yum.repos.d/redgres-postgresql.repo.redgres.aB3dE6~"
echo 'gpgkey=file:///etc/pki/rpm-gpg/redgres-pgdg.asc' >"${R}/etc/yum.repos.d/redgres-postgresql.repo.redgres.aB3dE6~"
touch -d '1 hour ago' "${R}/var/lib/redgres-install/before"
sleep 1.1
uninstall -y
check 'AlmaLinux: and half files of rpm, but nothing of others' eval "gone '/usr/bin/python3;6b34ab16' && kept '/usr/bin/mine;new'"
check 'AlmaLinux: half a list of a repository does not keep its key' gone /etc/pki/rpm-gpg/redgres-pgdg.asc '/etc/yum.repos.d/redgres-postgresql.repo.redgres.aB3dE6~'
check 'AlmaLinux: an installation that stopped while it installed left packages, and they go' eval '! grep -qx python3 "${R}/packages"'
check 'AlmaLinux: what the owner installed after that stays' left bash htop theirs
for state in incomplete complete; do
  alma_host "alma-before-its-cluster-${state}"
  manifest postgres_packages=installed
  printf 'state=%s\npostgres_version=18\n' "${state}" >"${R}/var/lib/redgres-install/journal"
  record "$(printf 'package bash')"
  echo bash >"${R}/var/lib/redgres-install/coming"
  chmod 600 "${R}/var/lib/redgres-install/"{journal,coming}
  rm -r "${R}/var/lib/pgsql/18/data/"* "${R}/etc/postgresql/18"
  sed -i '/^pgbouncer$/d' "${R}/packages"
  printf '%s\n' bash libxslt >>"${R}/packages"
  printf 'unknown %s\n' libxslt postgresql18-server >"${R}/user-installed"
  uninstall -y
  if [[ "${state}" == incomplete ]]; then
    check 'AlmaLinux: one that stopped before it made its cluster leaves no PostgreSQL' eval 'left bash && gone /etc/yum.repos.d/redgres-postgresql.repo /etc/pki/rpm-gpg/redgres-pgdg.asc /var/lib/pgsql'
  else
    check 'AlmaLinux: an installation that was finished and has no record of its cluster keeps the packages' eval 'grep -qx postgresql18-server "${R}/packages"'
  fi
done
alma=''

printf 'uninstall_scope_failures=%s\n' "${failures}"
[[ "${failures}" -eq 0 ]]
