#!/usr/bin/env bash
# Sync the version of the web package from the root VERSION file.
# Usage:
#   ./scripts/sync-version.sh          # write the version into web/package.json
#   ./scripts/sync-version.sh check    # exit 1 if it drifts from VERSION
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

VERSION="$(tr -d '[:space:]' < VERSION)"
if [[ ! "$VERSION" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
  echo "Invalid VERSION (expected X.Y.Z): '$VERSION'" >&2
  exit 1
fi

mode="${1:-sync}"

if [[ "$mode" == "check" ]]; then
  # Two spaces: the version of the package itself, not one of something in it.
  pkg_version="$(sed -n 's/^  "version": "\([^"]*\)",$/\1/p' web/package.json)"
  if [[ "$pkg_version" != "$VERSION" ]]; then
    echo "web/package.json is $pkg_version, expected $VERSION" >&2
    exit 1
  fi
  echo "OK: web/package.json matches VERSION $VERSION"
  exit 0
fi

if [[ "$mode" != "sync" ]]; then
  echo "Usage: $0 [sync|check]" >&2
  exit 1
fi

echo "Syncing product version $VERSION"
sed -i "s/^  \"version\": \"[^\"]*\",\$/  \"version\": \"$VERSION\",/" web/package.json
bash ./scripts/sync-version.sh check
