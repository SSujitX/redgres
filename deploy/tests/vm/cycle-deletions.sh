#!/usr/bin/env bash
# What the owner deletes, and that nothing else goes with it: rehearse_deletions of run.sh, which
# reads this file. A database, a table, rows, a Redis user with its keys, an extension, the older
# logs; and the commands of the documentation about backups, typed as they stand there.
# "The same" is a checksum over the dump of each other database and over every key (deletions.py).
# shellcheck shell=bash disable=SC2016,SC2154

rehearse_deletions() {
  machine || return 1
  step 'the settings for the logs' ./vm/deletions.py logs-before || true
  step 'install' ./vm/inside.sh install "${versions[0]}" || return 1
  step 'a project' ./vm/console.py seed || return 1
  step 'three small projects' ./vm/data.py small || return 1
  step 'a backup' ./vm/data.py first-backup || return 1

  step 'delete a database' ./vm/deletions.py database || true
  step 'empty a table' ./vm/deletions.py table || true
  step 'delete rows' ./vm/deletions.py rows || true
  step 'delete a Redis user and its keys' ./vm/deletions.py redis-user || true
  step 'an extension comes and goes' ./vm/deletions.py extension || true

  step 'the records of Redgres from a backup (section 8.5)' ./vm/deletions.py control-state || true
  step 'open a backup file, with the commands of the console' ./vm/deletions.py file || true
  step 'files that are no backup' ./vm/deletions.py files || true
  step 'copies at another server' ./vm/console.py copies || true
  step 'their commands (section 5.1)' ./vm/deletions.py copies || true

  step 'a lower limit for the logs' ./vm/deletions.py logs || true
  step 'SELinux' ./vm/inside.sh selinux || true
  step 'no failed unit' 'test -z "$(systemctl --failed --no-legend --plain)" && echo "ok     no unit failed"' || true
  echo 'ok     every step was run'
}
