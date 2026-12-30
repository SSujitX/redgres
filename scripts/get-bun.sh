#!/usr/bin/env bash
# Brings Bun to a job on GitHub, before the jobs use it (.github/workflows):
#   bash scripts/get-bun.sh
# scripts/bun.sha256 names the archive and its SHA-256 sum, and install-dev.sh reads the same file.
# The archive is the one that the makers of Bun publish on npm, because it unpacks with tar. The program
# in it is the one of bun-linux-x64.zip on their GitHub, and runs also without AVX2. safari.yml works on
# a Mac: its archive stands in scripts/bun-mac.sha256, and holds the program of bun-darwin-aarch64.zip.
#
# A new version of Bun: "packageManager" in web/package.json, then the lines of bun.sha256 and
# bun-mac.sha256. Compare the programs with those on GitHub, whose sums are signed (SHASUMS256.txt.asc).
set -euo pipefail

cd "$(dirname "${BASH_SOURCE[0]}")"
pin=bun.sha256
[[ "$(uname -s)" != Darwin ]] || pin=bun-mac.sha256
read -r _ archive <"${pin}"
folder="${RUNNER_TEMP:?This script is for a job on GitHub.}/bun"
mkdir "${folder}"
# The last two are for a connection that hangs: without them curl waits for ever, and does not try again.
curl --proto =https -fsSL --retry 5 --retry-all-errors --connect-timeout 20 --speed-limit 1000 --speed-time 30 \
  -o "${folder}/${archive}" "https://registry.npmjs.org/@oven/${archive%-*}/-/${archive}"
(cd "${folder}" && sha256sum -c -) <"${pin}"
tar -C "${folder}" --strip-components=2 -xzf "${folder}/${archive}" package/bin/bun
rm "${folder}/${archive}"
# The web pages need neither Node nor npm, and the computers of GitHub have both. So whatever calls them fails.
for name in node npm npx; do
  printf '#!/bin/sh\necho "%s is not used here: $*" >&2\nexit 1\n' "${name}" >"${folder}/${name}"
  chmod 755 "${folder}/${name}"
done
echo "${folder}" >>"${GITHUB_PATH}"
echo "Bun $("${folder}/bun" --version)"
