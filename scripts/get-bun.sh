#!/usr/bin/env bash
# Brings Bun to a job on GitHub, before the jobs use it (.github/workflows):
#   bash scripts/get-bun.sh
# scripts/bun.sha256 names the archive and its SHA-256 sum, and install-dev.sh reads the same file.
# The archive is the one that Bun's makers publish on npm: it unpacks with tar, and the program in it
# is the one of bun-linux-x64-baseline.zip on their GitHub, which needs no AVX2.
#
# A new version of Bun: "packageManager" in web/package.json, then the line of bun.sha256. Compare the
# program with the one on GitHub, whose sums are signed (SHASUMS256.txt.asc).
set -euo pipefail

cd "$(dirname "${BASH_SOURCE[0]}")"
read -r _ archive <bun.sha256
folder="${RUNNER_TEMP:?This script is for a job on GitHub.}/bun"
mkdir "${folder}"
curl --proto =https -fsSL --retry 5 --retry-all-errors --connect-timeout 20 \
  -o "${folder}/${archive}" "https://registry.npmjs.org/@oven/bun-linux-x64-baseline/-/${archive}"
(cd "${folder}" && sha256sum -c -) <bun.sha256
tar -C "${folder}" --strip-components=2 -xzf "${folder}/${archive}" package/bin/bun
rm "${folder}/${archive}"
# Nothing of the web pages may need Node, and the computers of GitHub have one.
printf '#!/bin/sh\necho "This runs with Node: $*" >&2\nexit 1\n' >"${folder}/node"
chmod 755 "${folder}/node"
echo "${folder}" >>"${GITHUB_PATH}"
echo "Bun $("${folder}/bun" --version)"
