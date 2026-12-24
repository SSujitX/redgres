#!/usr/bin/env bash
# Embed the block for foreign folders of deploy/lib/common.sh into the scripts that
# run without the libraries, deploy/systemd/bootstrap-ufw-remove.sh into scripts/install-summary.sh and
# uninstall.sh, then scripts/install-summary.sh into install.sh, upgrade.sh, and
# install-dev.sh, deploy/lib/ui.sh into the two that install and into uninstall.sh, and
# scripts/install-common.sh into the two that install.
# The public scripts run through curl | bash and need every copy inline.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
SRC="${ROOT}/scripts/install-summary.sh"
BEGIN='# REDGRES_INSTALL_SUMMARY_BEGIN'
END='# REDGRES_INSTALL_SUMMARY_END'
HELPER_SRC="${ROOT}/deploy/systemd/bootstrap-ufw-remove.sh"
HELPER_BEGIN='# REDGRES_BOOTSTRAP_UFW_HELPER_BEGIN'
HELPER_END='# REDGRES_BOOTSTRAP_UFW_HELPER_END'
FOREIGN_BEGIN='# REDGRES_FOREIGN_FOLDER_BEGIN'
FOREIGN_END='# REDGRES_FOREIGN_FOLDER_END'
UI_BEGIN='# REDGRES_UI_BEGIN'
UI_END='# REDGRES_UI_END'
COMMON_BEGIN='# REDGRES_INSTALL_COMMON_BEGIN'
COMMON_END='# REDGRES_INSTALL_COMMON_END'

[[ -f "${SRC}" ]] || { echo "missing ${SRC}" >&2; exit 1; }
[[ -f "${HELPER_SRC}" ]] || { echo "missing ${HELPER_SRC}" >&2; exit 1; }

embed_block() {
  printf '%s\n' "${BEGIN}"
  cat "${SRC}"
  printf '%s\n' "${END}"
}

embed_helper() {
  printf '%s\n' "${HELPER_BEGIN}"
  printf '%s\n' '# Copy of deploy/systemd/bootstrap-ufw-remove.sh. Edit that file, then run'
  printf '%s\n' '# ./scripts/sync-install-summary-embed.sh'
  printf '%s\n' 'redgres_bootstrap_ufw_helper_body() {' "  cat <<'REDGRES_BOOTSTRAP_UFW_HELPER'"
  cat "${HELPER_SRC}"
  printf '%s\n' 'REDGRES_BOOTSTRAP_UFW_HELPER' '}'
  printf '%s\n' "${HELPER_END}"
}

sync_file() {
  local target="$1" begin="$2" end="$3" emit="$4" block tmp
  if [[ "$(grep -Fxc "${begin}" "${target}")" -ne 1 || "$(grep -Fxc "${end}" "${target}")" -ne 1 ]]; then
    echo "${target}: needs exactly one ${begin} / ${end} marker pair" >&2
    exit 1
  fi
  block="$(mktemp)"
  tmp="$(mktemp)"
  "${emit}" >"${block}"
  awk -v b="${begin}" -v e="${end}" -v bf="${block}" '
    $0 == b {
      while ((getline line < bf) > 0) print line
      close(bf)
      skip = 1
      next
    }
    skip {
      if ($0 == e) skip = 0
      next
    }
    { print }
  ' "${target}" >"${tmp}"
  # Not mv: a mktemp file is 0600 and would drop the script's mode.
  cat "${tmp}" >"${target}"
  rm -f "${block}" "${tmp}"
  echo "synced ${target#${ROOT}/}"
}

embed_ui() {
  printf '%s\n' "${UI_BEGIN}"
  cat "${ROOT}/deploy/lib/ui.sh"
  printf '%s\n' "${UI_END}"
}

embed_common() {
  printf '%s\n' "${COMMON_BEGIN}"
  cat "${ROOT}/scripts/install-common.sh"
  printf '%s\n' "${COMMON_END}"
}

embed_foreign() {
  awk -v b="${FOREIGN_BEGIN}" -v e="${FOREIGN_END}" '$0 == b { on = 1 } on { print } $0 == e { exit }' "${ROOT}/deploy/lib/common.sh"
}

for name in scripts/install-summary.sh deploy/systemd/issue-tls.sh deploy/systemd/redgres-copy-certs.sh; do
  sync_file "${ROOT}/${name}" "${FOREIGN_BEGIN}" "${FOREIGN_END}" embed_foreign
done
sync_file "${SRC}" "${HELPER_BEGIN}" "${HELPER_END}" embed_helper
sync_file "${ROOT}/uninstall.sh" "${HELPER_BEGIN}" "${HELPER_END}" embed_helper
sync_file "${ROOT}/uninstall.sh" "${UI_BEGIN}" "${UI_END}" embed_ui

for name in install.sh upgrade.sh install-dev.sh; do
  target="${ROOT}/${name}"
  [[ -f "${target}" ]] || { echo "missing ${target}" >&2; exit 1; }
  sync_file "${target}" "${BEGIN}" "${END}" embed_block
done

for name in install.sh install-dev.sh; do
  sync_file "${ROOT}/${name}" "${UI_BEGIN}" "${UI_END}" embed_ui
  sync_file "${ROOT}/${name}" "${COMMON_BEGIN}" "${COMMON_END}" embed_common
done
