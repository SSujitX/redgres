#!/usr/bin/env bash
# GitHub Release notes: the section of the new version in CHANGELOG.md, or the
# commits by category when it has none.
# Usage:
#   ./scripts/generate-release-notes.sh [PREV_TAG] [NEW_TAG] [BUMP] [FROM_VER] [TO_VER]
# Writes markdown to stdout.
set -euo pipefail

PREV_TAG="${1:-}"
NEW_TAG="${2:-}"
BUMP="${3:-}"
FROM_VER="${4:-}"
TO_VER="${5:-}"

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

REPO_SLUG="${GITHUB_REPOSITORY:-SSujitX/redgres}"
SERVER_URL="${GITHUB_SERVER_URL:-https://github.com}"
COMMIT_BASE="${SERVER_URL}/${REPO_SLUG}/commit"

install_section() {
  local ver="${TO_VER:-${NEW_TAG#v}}"
  cat <<EOF
---

### Install

PostgreSQL, Redis and the console on a new server, as root:

\`\`\`bash
umask 022; cd && git clone https://github.com/SSujitX/redgres.git && cd redgres && ./deploy/install.sh
\`\`\`

Update a server that has Redgres:

\`\`\`bash
curl -fsSL https://raw.githubusercontent.com/SSujitX/redgres/master/upgrade.sh | sudo bash
\`\`\`

Assets: \`redgres_${ver}_linux_amd64.tar.gz\` + \`SHA256SUMS\`.
EOF
}

# GitHub refuses notes above 125,000 characters. Hundreds of commits come close.
written="$(awk -v ver="${TO_VER}" '/^## / { on = (ver != "" && $2 == ver); next } on' CHANGELOG.md)"
if [[ -n "${written//[[:space:]]/}" ]]; then
  sed -e '/./,$!d' -e "s#](docs/#](${SERVER_URL}/${REPO_SLUG}/blob/${NEW_TAG}/docs/#g" <<<"${written}"
  if [[ -n "${PREV_TAG}" ]]; then
    printf '\n[All commits](%s)\n' "${SERVER_URL}/${REPO_SLUG}/compare/${PREV_TAG}...${NEW_TAG}"
  fi
  echo
  install_section
  exit 0
fi

if [[ -n "$PREV_TAG" ]]; then
  RANGE="${PREV_TAG}..HEAD"
else
  RANGE="HEAD"
fi

# subject\tshort\tfull  (newest first)
mapfile -t COMMITS < <(git log "$RANGE" --pretty=format:'%s%x09%h%x09%H' --no-merges)

feat=()
fix=()
perf=()
refactor=()
test=()
docs=()
build=()
ci=()
chore=()
other=()

for line in "${COMMITS[@]+"${COMMITS[@]}"}"; do
  [[ -n "$line" ]] || continue
  subject="${line%%$'\t'*}"
  rest="${line#*$'\t'}"
  short="${rest%%$'\t'*}"
  full="${rest#*$'\t'}"
  # Drop automated release VERSION bumps from the changelog body.
  if [[ "$subject" =~ ^chore\(release\): ]]; then
    continue
  fi
  # Explicit markdown links — backticks around SHAs disable GitHub auto-linking.
  entry="- ${subject} ([${short}](${COMMIT_BASE}/${full}))"
  if [[ "$subject" =~ ^(feat)(\(.+\))?\!?: ]]; then
    feat+=("$entry")
  elif [[ "$subject" =~ ^(fix)(\(.+\))?\!?: ]]; then
    fix+=("$entry")
  elif [[ "$subject" =~ ^(perf)(\(.+\))?\!?: ]]; then
    perf+=("$entry")
  elif [[ "$subject" =~ ^(refactor)(\(.+\))?\!?: ]]; then
    refactor+=("$entry")
  elif [[ "$subject" =~ ^(test)(\(.+\))?\!?: ]]; then
    test+=("$entry")
  elif [[ "$subject" =~ ^(docs)(\(.+\))?\!?: ]]; then
    docs+=("$entry")
  elif [[ "$subject" =~ ^(build)(\(.+\))?\!?: ]]; then
    build+=("$entry")
  elif [[ "$subject" =~ ^(ci)(\(.+\))?\!?: ]]; then
    ci+=("$entry")
  elif [[ "$subject" =~ ^(chore|style)(\(.+\))?\!?: ]]; then
    chore+=("$entry")
  else
    other+=("$entry")
  fi
done

emit_section() {
  local title="$1"
  shift
  local -a items=("$@")
  if [[ "${#items[@]}" -eq 0 ]]; then
    return 0
  fi
  echo "## ${title}"
  echo
  printf '%s\n' "${items[@]}"
  echo
}

echo "## Redgres ${NEW_TAG}"
echo
if [[ -n "$BUMP" && -n "$FROM_VER" && -n "$TO_VER" ]]; then
  if [[ "$FROM_VER" == "$TO_VER" ]]; then
    echo "Release **${TO_VER}** (\`${BUMP}\` bump — version unchanged)."
  else
    echo "Release **${TO_VER}** (\`${BUMP}\`: ${FROM_VER} → ${TO_VER})."
  fi
  echo
fi
if [[ -n "$PREV_TAG" ]]; then
  echo "Changes since \`${PREV_TAG}\`."
else
  echo "Initial tagged release."
fi
echo

emit_section "What's new" "${feat[@]+"${feat[@]}"}"
emit_section "Fixes" "${fix[@]+"${fix[@]}"}"
emit_section "Performance" "${perf[@]+"${perf[@]}"}"
emit_section "Refactors" "${refactor[@]+"${refactor[@]}"}"
emit_section "Tests" "${test[@]+"${test[@]}"}"
emit_section "Documentation" "${docs[@]+"${docs[@]}"}"
emit_section "Build" "${build[@]+"${build[@]}"}"
emit_section "CI" "${ci[@]+"${ci[@]}"}"
emit_section "Maintenance" "${chore[@]+"${chore[@]}"}"
emit_section "Other" "${other[@]+"${other[@]}"}"

install_section
