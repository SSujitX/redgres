#!/usr/bin/env bash
# The swap file of a server with little memory (ADR-036). Rented servers have no swap: when the
# memory is full for a moment, Linux ends a program, or the whole server stands still.
# Needs common.sh, state.sh, app_install.sh and mutate.sh.
# The libraries share variables, which this check cannot see in one file.
# shellcheck disable=SC2034,SC2154
set -euo pipefail

# 4 GB as the kernel counts them, as in limits.sh. A server with that much gets no swap file.
REDGRES_SWAP_BELOW_KB="${REDGRES_SWAP_BELOW_KB:-3500000}"
REDGRES_SWAP_MB=1024
# systemd wants the path of the file as the name of the unit. A dash in the path would become
# \x2d in it, so there is none. uninstall.sh has both names, too.
REDGRES_SWAP_UNIT='var-lib-redgres.swap.swap'
REDGRES_SWAP_SAYS=''

redgres_swap_file() {
  printf '%s' "${REDGRES_SWAP_FILE:-/var/lib/redgres.swap}"
}

# Swap of the owner for every start of the server. It can be off now.
redgres_swap_in_fstab() {
  /usr/bin/awk '$1 !~ /^#/ && $3 == "swap" { found = 1 } END { exit !found }' "${REDGRES_FSTAB:-/etc/fstab}" 2>/dev/null
}

# Swap of any kind that is on, zram included, or that the owner set up and turned off.
redgres_has_swap() {
  /usr/bin/awk 'NR > 1 { found = 1 } END { exit !found }' "${REDGRES_PROC_SWAPS:-/proc/swaps}" 2>/dev/null ||
    redgres_swap_in_fstab
}

# Linux names the file without the links on the way to it.
redgres_swap_is_on() {
  /usr/bin/awk -v file="$(/usr/bin/readlink -f -- "$(redgres_swap_file)")" '$1 == file { found = 1 } END { exit !found }' "${REDGRES_PROC_SWAPS:-/proc/swaps}" 2>/dev/null
}

# Succeeds when this server gets a swap file, and changes nothing. REDGRES_SWAP_SAYS is the line
# for the owner, or empty when there is nothing to say.
redgres_swap_plan() {
  local file dir free need little='This server has little memory and no swap'
  REDGRES_SWAP_SAYS=''
  redgres_memory_share && ((REDGRES_MEMORY_KB < REDGRES_SWAP_BELOW_KB)) || return 1
  # Decided before. Who removed the file does not want it.
  [[ -z "$(redgres_manifest_get swap || true)" ]] || return 1
  ! redgres_has_swap || return 1
  if systemd-detect-virt -c -q 2>/dev/null; then
    REDGRES_SWAP_SAYS="${little}. It gets no swap file, because it is a container: swap belongs to the server that it runs on."
    return 1
  fi
  file="$(redgres_swap_file)" dir="${file%/*}"
  free="$(redgres_free_mb "${dir}")"
  # One that was left there makes room first. stat counts blocks of 512 bytes.
  [[ ! -f "${file}" || ! "${free}" =~ ^[0-9]+$ ]] || free=$((free + $(/usr/bin/stat -c %b "${file}") / 2048))
  # What an installation needs has to stay free.
  need=$((REDGRES_SWAP_MB + REDGRES_MIN_DISK_MB))
  if [[ ! "${free}" =~ ^[0-9]+$ ]] || ((free < need)); then
    REDGRES_SWAP_SAYS="${little}. It gets no swap file, because ${dir} has ${free:-?} MB free, and ${need} MB are needed for that."
    return 1
  fi
  REDGRES_SWAP_SAYS="${little}, so it gets a swap file of $((REDGRES_SWAP_MB / 1024)) GB for short peaks: ${file}."
}

redgres_swap_unit_body() {
  cat <<EOF
# Redgres (ADR-036): the swap file of a server with little memory. If you do not want it:
#   systemctl disable --now ${REDGRES_SWAP_UNIT}
#   rm $(redgres_swap_file) /etc/systemd/system/${REDGRES_SWAP_UNIT}
# If the first one fails, what is in the file does not fit into the memory. Then restart the
# server before you run the second one. No update makes it again.
[Unit]
Description=Swap file of Redgres
# Until then the disk of the system can be read only, and Linux takes no swap file from it.
After=systemd-remount-fs.service

[Swap]
What=$(redgres_swap_file)

[Install]
WantedBy=swap.target
EOF
}

# Turns the file on, now and at every start of the server.
redgres_swap_on() {
  redgres_swap_unit_body | redgres_write_file "$(redgres_systemd_unit_dir)/${REDGRES_SWAP_UNIT}" 644 root &&
    systemctl daemon-reload && redgres_enable_start "${REDGRES_SWAP_UNIT}"
}

# An installation says at its beginning what the file is, and an update at its end. This one may
# not get there, so that is written down, too.
redgres_swap_made() {
  local -a entries=(swap made)
  [[ "${REDGRES_LIVE_INSTALL_ACTIVE:-0}" -eq 1 ]] || entries+=(swap_notice due)
  redgres_manifest_set "${entries[@]}"
}

redgres_drop_swap() {
  systemctl disable --now "${REDGRES_SWAP_UNIT}" >/dev/null 2>&1 || true
  # Linux refuses it for a file that is still on. That is no reason to end the run.
  /usr/bin/rm -f -- "$(redgres_systemd_unit_dir)/${REDGRES_SWAP_UNIT}" "$(redgres_swap_file)" || true
  systemctl daemon-reload >/dev/null 2>&1 || true
  systemctl reset-failed "${REDGRES_SWAP_UNIT}" >/dev/null 2>&1 || true
}

# Makes the swap file when redgres_swap_plan says so. The manifest keeps what was decided, so this
# happens once. Without it Redgres works as before, so nothing here ends the run.
redgres_make_swap() {
  local file said
  file="$(redgres_swap_file)"
  [[ -z "$(redgres_manifest_get swap || true)" ]] || return 0
  if redgres_swap_is_on; then
    # From a run that was cut off right before it wrote that down, or from an uninstall that
    # could not turn it off. Its unit is gone then.
    ! redgres_swap_on || redgres_swap_made
    return 0
  fi
  if redgres_swap_in_fstab; then
    redgres_manifest_set swap preexisting
    return 0
  fi
  # What such a run or uninstall has left, and nobody uses.
  [[ ! -e "${file}" ]] || redgres_drop_swap
  # Swap that is on, but not in fstab, can be gone after the next restart. So it is not written
  # down, and the next update looks again.
  redgres_swap_plan || return 0
  # On SELinux mkswap also gives the file its label.
  if said="$({ umask 077 && /usr/bin/fallocate -l "${REDGRES_SWAP_MB}MiB" "${file}" && /usr/sbin/mkswap "${file}"; } 2>&1)" && redgres_swap_on; then
    redgres_swap_made
    redgres_log "swap file: ${file}, $((REDGRES_SWAP_MB / 1024)) GB, on now and after each restart"
    return 0
  fi
  redgres_to_log "${said}"
  redgres_drop_swap
  redgres_manifest_set swap refused
  redgres_log "no swap file: Linux takes none from the disk of ${file%/*} ($(/usr/bin/stat -f -c %T "${file%/*}" 2>/dev/null || printf unknown)). Everything goes on without it"
}

# For a server that an older version installed. With the manifest it is one with the databases:
# the application alone runs beside programs of somebody else.
redgres_update_swap() {
  [[ -f "$(redgres_manifest_file)" && "${REDGRES_LIVE_INSTALL_ACTIVE:-0}" -ne 1 && -z "$(redgres_manifest_get swap || true)" ]] || return 0
  # In a subshell, because nothing in it may end the update.
  (
    redgres_make_swap
    [[ -n "$(redgres_manifest_get swap || true)" || -z "${REDGRES_SWAP_SAYS}" ]] || redgres_log "${REDGRES_SWAP_SAYS}"
  ) || redgres_log 'no swap file: it could not be made. Everything goes on without it'
}

# Once, at the end of an update. Not when the owner removed the file before he could read it.
redgres_swap_notice() {
  [[ "${REDGRES_LIVE_INSTALL_ACTIVE:-0}" -ne 1 && "$(redgres_manifest_get swap_notice || true)" == due ]] || return 0
  redgres_swap_is_on || return 0
  cat <<EOF

NOTICE: this server has little memory and had no swap. It now has a swap file of $((REDGRES_SWAP_MB / 1024)) GB,
$(redgres_swap_file), so that a short peak does not stop it. If you do not want it,
these two commands remove it, and no update makes it again:
  $(redgres_sudo)systemctl disable --now ${REDGRES_SWAP_UNIT}
  $(redgres_sudo)rm $(redgres_swap_file) $(redgres_systemd_unit_dir)/${REDGRES_SWAP_UNIT}
If the first one fails, what is in the file does not fit into the memory. Then restart the
server before you run the second one.

EOF
  # The update is done: nothing in here may end the run.
  (redgres_manifest_set swap_notice shown) || true
}
