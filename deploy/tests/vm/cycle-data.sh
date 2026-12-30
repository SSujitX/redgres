#!/usr/bin/env bash
# Gigabytes, and the power that goes in the middle: rehearse_data of run.sh, which reads this file.
# One database with about 5 GB of rows, indexes and large objects, three small ones and about 2 GB
# in Redis are backed up, downloaded, brought back one at a time, and all of them on a second
# installation, through its first page. The machine is reset in the middle of a backup, of its
# restore test, of the restore of the large database, twice in the restore of everything, and
# just when old and new data change places. The disk runs full before and in the middle of a
# backup and a restore.
# Every comparison is one of checksums over the rows and the values (data.py).
# shellcheck shell=bash disable=SC2016,SC2034,SC2154

# Redis takes a quarter of the memory, and its restore test needs as much once more. The disk
# holds the data, a copy of them during a restore, three backups and the file; the runner has
# room for what is really written.
memory=11264 disk=60G

# The reset button: what the machine had in its memory and not on the disk yet is gone.
power_cut() {
  local before
  before="$(vm cat /proc/sys/kernel/random/boot_id </dev/null)"
  say "$1"
  python3 -c 'import socket, sys, time
s = socket.socket(socket.AF_UNIX)
s.connect(sys.argv[1])
s.sendall(b"system_reset\n")
time.sleep(1)' "${work}/monitor" || { echo 'not ok the reset'; return 1; }
  wait_for_vm "${before}" || return 1
  echo 'ok     the machine was reset, and is up again'
}

# power_goes NAME COMMAND...: the same, but the machine resets itself, at the moment that the
# command waits for.
power_goes() {
  local before
  before="$(vm cat /proc/sys/kernel/random/boot_id </dev/null)"
  say "$1"
  shift
  vm "$@" </dev/null || true
  wait_for_vm "${before}" || return 1
  echo 'ok     the machine was reset, and is up again'
}

# A second installation in the place of the first one. The file with the backup and the
# passwords of the owner are what is left of that.
second_installation() {
  # That nothing else is left is a check of "whole". Here only that no data of the first one is.
  step 'remove everything' 'cp -a redgres vm/clone && cp redgres/uninstall.sh vm/ &&
    REDGRES_UNINSTALL_URL=file:///root/vm/uninstall.sh bash vm/uninstall.sh -y >vm/remove.log 2>&1 || { tail -n 40 vm/remove.log; false; }
    ! ls -d /var/lib/redgres /var/lib/redgres-backup /var/lib/postgresql /var/lib/pgsql /etc/redgres 2>/dev/null && echo "ok     no data of the first installation is left"' || return 1
  step 'a second installation, without an account' "cp -a vm/clone redgres && touch vm/newest && cp -p vm/owner.pass vm/old.pass &&
    ./vm/inside.sh install '${versions[1]}' empty && mv vm/old.pass vm/owner.pass"
}

rehearse_data() {
  local moment
  echo "       free on the runner: $(df -h --output=avail "${work}" | tail -n 1 | xargs)"
  machine || return 1
  step 'install' ./vm/inside.sh install "${versions[0]}" || return 1
  step 'a project' ./vm/console.py seed || return 1
  step 'three small projects' ./vm/data.py small || true
  step 'a first backup' ./vm/data.py first-backup || return 1
  step 'its checksums' ./vm/data.py remember first || return 1
  # Before, in and after the exchange of a database, and while Redis is stopped for its own.
  for moment in 'database exchanging 0' 'database exchanging 15' 'redis redis 900'; do
    # shellcheck disable=SC2086
    power_goes "the power goes in a restore: ${moment} ms" ./vm/data.py exchange ${moment} || return 1
    step 'after the power cut' ./vm/data.py after-exchange || true
  done
  step 'gigabytes' ./vm/data.py large || return 1
  step 'its checksums' ./vm/data.py remember full || return 1

  step 'a backup, until its middle' ./vm/data.py begin backup || true
  power_cut 'the power goes' || return 1
  step 'after the power cut' ./vm/data.py after-backup || true
  step 'a backup, until the middle of its test' ./vm/data.py begin test || true
  power_cut 'the power goes' || return 1
  step 'after the power cut' ./vm/data.py after-test || true
  step 'the next try' ./vm/data.py large-backup || return 1
  step 'what the audit log has now' ./vm/data.py records || true

  step 'a download that breaks off' ./vm/data.py download-cut || true
  step 'the whole file' ./vm/data.py download /root/vm/everything.age || true

  step 'a mistake' ./vm/data.py mistake || true
  step 'the checksums with the mistake' ./vm/data.py remember mistake || true
  step 'a restore of the large database, until its middle' ./vm/data.py begin restore || true
  power_cut 'the power goes' || return 1
  step 'after the power cut' ./vm/data.py after-restore || true
  step 'the disk runs full' ./vm/data.py full-disk || true
  step 'the next try' ./vm/data.py restore-large || true

  second_installation || return 1
  step 'files that are no backup' 'sed -n "s/^  http:.*\/setup#//p" vm/install.log | ./vm/data.py bad-files /root/vm/everything.age' || true
  step 'the file, sent by the first page' 'sed -n "s/^  http:.*\/setup#//p" vm/install.log | ./vm/data.py upload /root/vm/everything.age' || true
  power_goes 'the restore of everything, and the power goes while Redis gets its data' ./vm/data.py restore-all 3000 || return 1
  step 'it goes on by itself, until the middle of the databases' ./vm/data.py goes-on || true
  power_cut 'the power goes once more' || return 1
  step 'the restore goes on by itself' ./vm/data.py restored || true
  step 'the new server' ./vm/data.py moved || true
  step 'SELinux' ./vm/inside.sh selinux || true
  step 'no failed unit' 'test -z "$(systemctl --failed --no-legend --plain)" && echo "ok     no unit failed"' || true
  echo 'ok     every step was run'
}
