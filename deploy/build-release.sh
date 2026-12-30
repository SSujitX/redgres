#!/usr/bin/env bash
# Build a Redgres application release tarball, the list of its parts and their SHA256SUMS (OPS-005, NFR-007).
# Usage (from repository root, Linux/amd64 CI or cross-compile):
#   ./deploy/build-release.sh [VERSION]
# When VERSION is omitted, reads the root VERSION file (required for releases).
# Emits dist/release/redgres_${VERSION}_linux_amd64.tar.gz, redgres_${VERSION}_sbom.cdx.json and SHA256SUMS.
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "${ROOT}"

VERSION="${1:-}"
if [[ -z "${VERSION}" ]]; then
  if [[ -f VERSION ]]; then
    VERSION="$(tr -d '[:space:]' <VERSION)"
  elif git describe --tags --exact-match >/dev/null 2>&1; then
    VERSION="$(git describe --tags --exact-match)"
  else
    VERSION="0.0.0-dev.$(git rev-parse --short HEAD)"
  fi
fi
# Strip leading v for VERSION file contents but keep tag-friendly names.
VERSION_FILE="${VERSION#v}"
if [[ ! "${VERSION_FILE}" =~ ^[0-9]+\.[0-9]+\.[0-9]+([.-][A-Za-z0-9._-]+)?$ ]]; then
  echo "Invalid VERSION: '${VERSION_FILE}'" >&2
  exit 1
fi

ASSET="redgres_${VERSION_FILE}_linux_amd64.tar.gz"
PARTS="redgres_${VERSION_FILE}_sbom.cdx.json"
OUT_DIR="${ROOT}/dist/release"
STAGE="${OUT_DIR}/stage"
LDFLAGS="-s -w -X github.com/SSujitX/redgres/internal/buildinfo.Version=${VERSION_FILE}"

rm -rf "${STAGE}"
mkdir -p "${STAGE}" "${OUT_DIR}"

echo "Building web assets..."
# The release job holds a token that can write to the repository, so packages must
# not run install scripts here. None of the build dependencies needs one on Linux.
# Without a lock file "bun ci" takes whatever is newest.
[[ -f web/bun.lock ]] || { echo "web/bun.lock is missing" >&2; exit 1; }
(cd web && bun ci --ignore-scripts && bun run build)

echo "Building linux/amd64 binary (version ${VERSION_FILE})..."
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags "${LDFLAGS}" -o "${STAGE}/redgres" ./cmd/redgres
printf '%s\n' "${VERSION_FILE}" >"${STAGE}/VERSION"
chmod 0755 "${STAGE}/redgres"

# Ship the transaction that installs this binary in the same checksummed
# archive. upgrade.sh must not maintain a second, weaker update/rollback path.
mkdir -p "${STAGE}/installer"
# upgrade.sh comes along for the update from the console (ADR-020).
cp -a deploy/install.sh deploy/lib deploy/systemd upgrade.sh "${STAGE}/installer/"
chmod 0755 "${STAGE}/installer/install.sh" "${STAGE}/installer/upgrade.sh"
find "${STAGE}/installer/lib" -type f -name '*.sh' -exec chmod 0644 {} +
find "${STAGE}/installer/systemd" -type f -exec chmod 0644 {} +
find "${STAGE}/installer/systemd" -type f -name '*.sh' -exec chmod 0755 {} +

echo "Listing the parts and their licences..."
go run ./cmd/parts -program "${STAGE}/redgres" -version "${VERSION_FILE}" \
  -sbom "${OUT_DIR}/${PARTS}" -notices "${STAGE}/installer/THIRD_PARTY_NOTICES.txt"
cp LICENSE "${STAGE}/installer/LICENSE"
chmod 0644 "${STAGE}/installer/LICENSE" "${STAGE}/installer/THIRD_PARTY_NOTICES.txt" "${OUT_DIR}/${PARTS}"

tar -C "${STAGE}" -czf "${OUT_DIR}/${ASSET}" redgres VERSION installer
(
  cd "${OUT_DIR}"
  # The archive stays the first line.
  sha256sum "${ASSET}" "${PARTS}" | awk '{print tolower($1) "  " $2}' >SHA256SUMS
)

echo "Wrote ${OUT_DIR}/${ASSET}"
echo "Wrote ${OUT_DIR}/${PARTS}"
echo "Wrote ${OUT_DIR}/SHA256SUMS"
cat "${OUT_DIR}/SHA256SUMS"
