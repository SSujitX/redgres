#!/usr/bin/env bash
# The cycle "life" of the rehearsal: installations and updates that do not go smoothly, and what
# the page Server removes and restarts. Sourced by run.sh, which has the functions and the two
# versions. The part on the machine is life.sh, and life.py for what goes through the console.
# shellcheck disable=SC2154 # versions is set in run.sh

old="${versions[0]}" new="${versions[1]}"

# power_cut NAME COMMAND...: a step that ends because the machine loses its power.
power_cut() {
  local before
  before="$(vm cat /proc/sys/kernel/random/boot_id </dev/null)"
  say "$1"
  shift
  vm "touch vm/reset && $*" </dev/null || true
  # Something else has ended it, and the step said so.
  [[ "$(vm cat /proc/sys/kernel/random/boot_id </dev/null)" != "${before}" ]] || { vm rm -f vm/reset </dev/null; return 0; }
  wait_for_vm "${before}" || return 1
  vm systemctl is-system-running --wait </dev/null || true
  # Without its power the machine can have forgotten that this file is gone.
  vm rm -f vm/reset </dev/null
}

smooth_installation() {
  step 'install' ./vm/inside.sh install "${old}" || return 1
  step 'remember this server' ./vm/life.sh picture smooth || true
  step 'what the installation promises' ./vm/inside.sh host || true
  step 'a project' ./vm/console.py seed || true
  step 'its backup' ./vm/console.py backup || true
  step 'a second installation over this one' ./vm/life.sh again "${old}" || true
}

updates() {
  step 'a release that is not the one of its checksum' ./vm/life.sh tampered "${new}" || true
  step 'a release that does not start, the real one, and the way back' ./vm/life.sh proof "${new}" || true
  step 'the disk is too full' ./vm/life.sh full "${new}" || true
  step 'the disk gets full in the middle' ./vm/life.sh crowded "${new}" || true
  step 'back' ./vm/life.sh back "${old}" || true
  step 'the network goes away' ./vm/life.sh offline "${new}" || true
  step 'back' ./vm/life.sh back "${old}" || true
  step 'an update is cut off' ./vm/life.sh cut_update "${new}" || true
  step 'and run again' ./vm/life.sh updated "${new}" || true
  step 'back once more' ./vm/life.sh back "${old}" || true
  power_cut 'the power goes in the middle of an update' ./vm/life.sh cut_update "${new}" || return 1
  step 'the power is back' ./vm/life.sh woke || true
  step 'and the update is run again' ./vm/life.sh updated "${new}" || true
  step 'what is promised' ./vm/inside.sh host || true
  step 'the data after all of that' ./vm/console.py data || true
}

the_page() {
  step 'things of the owner, and things that nobody needs' ./vm/life.sh clutter || true
  step 'what is there' ./vm/life.sh keep || true
  step 'clean up from the page' ./vm/life.py clean || true
  step 'free the memory' ./vm/life.py memory || true
  step 'what the clean-up left alone' ./vm/life.sh same "'the clean-up'" || true
  step 'updates of the system from the page' ./vm/life.py updates || true
  step 'a server with a tunnel' ./vm/life.sh tunnel here || true
  step 'restart each service from the page' ./vm/life.py restarts || true
  vm ./vm/life.sh tunnel gone </dev/null || true
  step 'what updates and restarts left alone' ./vm/life.sh same "'updates and restarts'" restarted || true
  step 'the data after that' ./vm/console.py data || true
  step 'SELinux' ./vm/inside.sh selinux || true
  step 'the owner takes his things away' ./vm/life.sh tidy || true
}

cut_off() {
  power_cut 'the power goes while packages come' ./vm/life.sh cut_install made "${old}" || return 1
  step 'the installation goes on and is cut off' ./vm/life.sh cut_install unpacking "${old}" || true
  step 'it goes on, and loses the network' ./vm/life.sh unplugged "${old}" || true
  step 'files with zeros in them, as a power cut leaves them' ./vm/life.sh hollow || true
  step 'it is cut off while PostgreSQL makes its files' ./vm/life.sh cut_install cluster "${old}" || true
  power_cut 'the power goes while images are loaded' ./vm/life.sh cut_install images "${old}" || return 1
  step 'it is cut off when the console is there' ./vm/life.sh cut_install program "${old}" || true
  step 'its images' ./vm/life.sh reloaded || true
  step 'and goes on to its end' ./vm/life.sh onward "${old}" || true
  step 'what is promised' ./vm/inside.sh host || true
  step 'a project on it' ./vm/console.py seed || true
  step 'its data' ./vm/console.py data || true
  away
  step 'an installation is cut off while packages come' ./vm/life.sh cut_install unpacking "${old}" || true
  step 'the owner installs something meanwhile' ./vm/life.sh owner_between || true
  away
  step 'one is cut off while PostgreSQL makes its files' ./vm/life.sh cut_install cluster "${old}" || true
  away
  step 'one that had come further is cut off' ./vm/life.sh cut_install program "${old}" || true
  away
  # On AlmaLinux Docker does not run yet, so it cannot say whose it is.
  power_cut 'the power goes when Docker has just come' ./vm/life.sh cut_install engine "${old}" || return 1
  away
}

# The uninstaller takes away what there is, and the repository with it.
away() {
  step 'uninstall' ./vm/inside.sh remove || true
  step 'the repository again' ./vm/inside.sh clone || true
}

# The oldest versions that the installer offers, and no PgBouncer.
small() {
  vm 'echo 17 8.2 disabled >vm/wanted' </dev/null
  step 'PostgreSQL 17 and Redis 8.2, without PgBouncer' ./vm/inside.sh install "${old}" || return 0
  step 'what is promised' ./vm/inside.sh host || true
  step 'a project, and what the pages say' ./vm/life.py seed || true
  step 'Redis from before' ./vm/life.sh older-redis || true
  step 'backup and restore' ./vm/console.py restores || true
  step 'update Redis from the page' ./vm/life.py redis || true
  step 'a backup after it' ./vm/console.py backup || true
  step 'update Redgres' ./vm/life.sh updated "${new}" || true
  step 'the data' ./vm/life.py direct || true
  step 'the images' ./vm/life.sh pinned || true
  step 'SELinux' ./vm/inside.sh selinux || true
}

rehearse_life() {
  machine && smooth_installation || return 1
  updates || return 1
  the_page
  away
  cut_off || return 1
  small
  echo 'ok     every step was run'
}
