#!/usr/bin/env bash
# The public install.sh and install-dev.sh from the first question to the start of the
# installer (ADR-022). Runs the whole real script through a pipe, as curl | bash does, with
# every path below a temporary root, a curl that serves files of this test, and an installer
# that only writes down how it was started. terminal.py types and looks at the screen. Needs python3.
set -euo pipefail
umask 022

repo="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
# The record of an installation counts only where nobody else can write, so not in /tmp.
base="${HOME:-${repo}}"
[[ "${EUID}" -ne 0 ]] || base=/var/lib
work="$(mktemp -d "${base}/redgres-one-command.XXXXXX")"
terminal=''
trap '[[ -z "${terminal}" ]] || kill "${terminal}" 2>/dev/null || true; rm -rf -- "${work}"' EXIT
export work repo rc=0
failures=0

check() {
  local name="$1"
  shift
  if "$@"; then
    printf 'ok - %s\n' "${name}"
  else
    printf 'not ok - %s\n%s\n' "${name}" "$(tail -n 15 "${R}/out" 2>/dev/null | sed 's/^/   /')"
    failures=$((failures + 1))
  fi
}
printed() { grep -Fq -- "$1" "${R}/out"; }
not_printed() { ! printed "$1"; }
started_with() { [[ "$(cat "${R}/started/args" 2>/dev/null)" == "$1" ]]; }
printed_again() { [[ "$(cat "${R}/started/again")" == *"$1"* ]]; }
not_started() { [[ ! -e "${R}/started" ]]; }
# Nothing but what the test put there.
unchanged() { [[ "$(cd "${R}" && find opt etc var run | LC_ALL=C sort)" == "$(cat "${R}/before")" ]]; }
all() {
  local each
  for each in "$@"; do eval "${each}" || { echo "   failed: ${each}"; return 1; }; done
}

# --- the other programs ---
mkdir -p "${work}/bin" "${work}/web"
cat >"${work}/bin/curl" <<'FAKE'
#!/usr/bin/env bash
# Serves ${work}/web/ADDRESS. ${R}/answer: a status for everything, ${R}/api-answer: for the API;
# ${R}/no-network: none. The page of the newest release is a file with the address it leads to.
url="${!#}" out='' headers='' format=''
echo "curl ${url}" >>"${R}/calls"
[[ " $* " == *" --proto =https "* && "${url}" == https://* ]] || { echo "not only https: $*" >>"${R}/wrong"; exit 1; }
# GitHub refuses a connection now and then, and curl takes that for final by itself.
[[ " $* " == *" --retry-connrefused "* ]] || { echo "a refused connection is not tried again: $*" >>"${R}/wrong"; exit 1; }
while (($# > 0)); do
  case "$1" in -o) out="$2" ;; -D) headers="$2" ;; -w) format="$2" ;; esac
  shift
done
status=200 file="${work}/web/${url#https://}"
[[ ! -e "${R}/web/${url##*/}" ]] || file="${R}/web/${url##*/}"
[[ -f "${file}" ]] || status=404
[[ ! -e "${R}/answer" ]] || status="$(cat "${R}/answer")"
[[ ! -e "${R}/api-answer" || "${url}" != https://api.* ]] || status="$(cat "${R}/api-answer")"
if [[ "${format}" == *redirect_url* && ! -e "${R}/no-network" ]]; then
  [[ "${status}" == 200 ]] || exit 22
  cat "${file}"
  exit
fi
[[ ! -e "${R}/no-network" ]] || { [[ -z "${format}" ]] || printf '\n000'; exit 6; }
if [[ "${status}" != 200 ]]; then
  [[ -z "${headers}" ]] || printf 'HTTP/2 %s\r\n\r\n' "${status}" >"${headers}"
  [[ -z "${format}" ]] || printf '\n%s' "${status}"
  exit 22
fi
size="$(stat -c %s "${file}")"
# GitHub sends every download to another address first.
[[ -z "${headers}" ]] || printf 'HTTP/2 302\r\ncontent-length: 0\r\n\r\nHTTP/2 200\r\nContent-Length: %s\r\n\r\n' "${size}" >"${headers}"
# For the source of a commit it does not say how much it is.
[[ -z "${headers}" || "${url}" != *codeload* ]] || printf 'HTTP/2 200\r\n\r\n' >"${headers}"
if [[ -z "${out}" ]]; then
  [[ ! -e "${R}/slow-list" ]] || sleep 1
  cat "${file}"
elif [[ -e "${R}/slow" && "${url}" == *tar.gz* ]]; then
  echo "$$" >"${R}/downloading"
  for part in 0 1 2 3 4; do
    dd if="${file}" bs="$((size / 5 + 1))" skip="${part}" count=1 status=none
    sleep "$(cat "${R}/slow")"
  done >"${out}"
else
  cat "${file}" >"${out}"
fi
[[ -z "${format}" ]] || printf '\n200'
FAKE
cat >"${work}/bin/uname" <<'FAKE'
#!/bin/sh
cat "${R}/machine" 2>/dev/null || echo x86_64
FAKE
cat >"${work}/bin/chown" <<'FAKE'
#!/bin/sh
echo "chown $*" >>"${R}/calls"
FAKE
cat >"${work}/bin/ip" <<'FAKE'
#!/bin/sh
case "$*" in
  '-o addr show scope global') echo '2: eth0    inet 203.0.113.10/24 brd 203.0.113.255 scope global eth0' ;;
  'route get 127.'* | 'route get ::1' | 'route get 203.0.113.10') echo "local $3 dev lo src $3 uid 0" ;;
  'route get 2001:db8:dead:'*) echo 'RTNETLINK answers: Network is unreachable' >&2 && exit 2 ;;
  'route get '*) echo "$3 via 203.0.113.1 dev eth0 src 203.0.113.10 uid 0" ;;
esac
FAKE
cat >"${work}/bin/findmnt" <<'FAKE'
#!/bin/sh
cat "${R}/mount-options" 2>/dev/null || echo rw,relatime
FAKE
# The unit of a build: the folder at /mnt, an environment of its own, and nothing left of it
# afterwards. Whoever ends systemd-run does not end the unit.
cat >"${work}/bin/systemd-run" <<'FAKE'
#!/usr/bin/env bash
printf '%s\n' "$*" >"${R}/unit"
while [[ "$1" == -* ]]; do
  if [[ "$1" == -p ]]; then
    [[ "$2" != BindReadOnlyPaths=*:/mnt ]] || { from="${2#*=}" && ln -sfn "${from%:/mnt}" "${R}/mnt"; }
    [[ "$2" != BindReadOnlyPaths=*/etc/resolv.conf ]] || { from="${2#*=}" && cat "${from%%:*}" >"${R}/build-names"; }
    shift
  fi
  shift
done
setsid env -i PATH=/usr/bin:/bin R="${R}" bash -c '"$@"; rc=$?; rm -rf "${R}"/var/tmp/*; rm -f "${R}/unit-pid" "${R}/mnt"; exit "${rc}"' - "$@" &
echo "$!" >"${R}/unit-pid"
wait "$!"
FAKE
cat >"${work}/bin/systemctl" <<'FAKE'
#!/usr/bin/env bash
echo "systemctl $*" >>"${R}/calls"
[[ ! -e "${R}/starts-nothing" || "$1" != start ]] || exit 1
[[ "$1 $2" == "stop redgres-build-"* && -f "${R}/unit-pid" ]] || exit 0
kill -9 -- "-$(cat "${R}/unit-pid")"
rm -rf "${R}"/var/tmp/* "${R}/mnt" "${R}/unit-pid"
FAKE
chmod +x "${work}/bin/"*
# All of these and the programs of this computer, but no tar and nothing that installs packages.
mkdir "${work}/programs"
ln -s -t "${work}/programs" /usr/sbin/* /usr/bin/* 2>/dev/null || true
ln -sf -t "${work}/programs" "${work}/bin/"*
rm -f "${work}/programs/"{tar,apt-get,dnf}
# Gives a server the program that installs packages, and it brings tar. ${R}/no-lists and
# ${R}/no-packages have what it says instead, and with ${R}/slow-packages it takes long.
package_tool() { # dnf|apt-get
  mkdir -p "${R}/programs"
  cat >"${R}/programs/$1" <<'FAKE'
#!/usr/bin/env bash
name="${0##*/}"
echo "${name} $*" >>"${R}/calls"
if [[ " $* " == *' update '* ]]; then
  [[ -e "${R}/no-lists" ]] && cat "${R}/no-lists" || : >"${R}/lists"
  exit 0
fi
[[ ! -e "${R}/no-packages" ]] || { cat "${R}/no-packages"; exit 1; }
[[ "${name}" == dnf || -e "${R}/lists" ]] || { echo 'E: Unable to locate package tar' >&2; exit 100; }
[[ ! -e "${R}/slow-packages" ]] || { : >"${R}/bringing"; sleep 60; }
ln -s /usr/bin/tar "${R}/programs/tar"
FAKE
  chmod +x "${R}/programs/$1"
}

# --- the releases ---
# The installer of a release, which writes down everything the real one relies on.
fake_installer() { # VERSION
  cat <<'FAKE'
#!/bin/bash -p
R="${R:?}"
mkdir -p "${R}/started"
printf '%s' "$*" | sed "s#${R}/var/lib/redgres-release/public\.[A-Za-z0-9]*/#WORK/#g" >"${R}/started/args"
printf '%s' "${REDGRES_INSTALL_AGAIN:-}" >"${R}/started/again"
printf '%s' "${REDGRES_INSTALL_TITLE_SHOWN:-}" >"${R}/started/title"
printf '%s' "${REDGRES_INSTALL_VERBOSE:-}" >"${R}/started/verbose"
readlink /proc/self/fd/0 >"${R}/started/input"
[[ "$-" == *p* ]] && : >"${R}/started/privileged"
find "${0%/*/*}" -perm /022 >"${R}/started/writable"
stat -c %a "${0%/extract/*}" "${0%/public.*}" | tr '\n' ' ' >"${R}/started/folders"
tarball="${!#}"
(cd "${tarball%/*}" && sha256sum -c --quiet --ignore-missing SHA256SUMS) && : >"${R}/started/checked"
stty -a </dev/tty 2>/dev/null | grep -o -- '-\?echo ' >"${R}/started/echo"
if [[ -e "${R}/installer-asks" ]]; then
  read -rsn1 _ </dev/tty
fi
[[ ! -e "${R}/installer-record" ]] || { mkdir -p -m 700 "${R}/var/lib/redgres-install"; cp "${R}/installer-record" "${R}/var/lib/redgres-install/journal"; }
printf '%s' "${REDGRES_UPDATE_REPAIR:-}" >"${R}/started/repair"
# --release-tarball
echo "the installer of Redgres $(cat "${0%/*}/../VERSION")"
exit "$(cat "${R}/installer-ends" 2>/dev/null || echo 0)"
FAKE
  [[ "$1" == 1.3.0 ]] || printf '# --system-update yes|no\n'
}
make_release() { # VERSION
  local stage="${work}/stage" to="${work}/web/github.com/SSujitX/redgres/releases/download/v$1" file="redgres_$1_linux_amd64.tar.gz"
  rm -rf "${stage}"
  mkdir -p "${stage}/installer/lib" "${to}"
  printf '%s\n' "$1" >"${stage}/VERSION"
  { printf '#!/bin/sh\n' && head -c 1200000 /dev/urandom | base64; } >"${stage}/redgres"
  fake_installer "$1" >"${stage}/installer/install.sh"
  cp "${repo}/deploy/lib/ui.sh" "${stage}/installer/lib/"
  # The restores of the console came with 1.4.0 (ADR-025); this server counts from 1.5.
  [[ "$1" != 1.5.* ]] || { mkdir "${stage}/installer/systemd" && : >"${stage}/installer/systemd/redgres-restore.service"; }
  # What an odd umask of the builder would leave.
  chmod 777 "${stage}/redgres" "${stage}/installer/lib" "${stage}/installer/install.sh"
  tar -C "${stage}" -czf "${to}/${file}" redgres VERSION installer
  # The list of the parts has its line too (NFR-007), and nobody downloads it.
  (cd "${to}" && sha256sum "${file}" >SHA256SUMS && printf '%064d  redgres_%s_sbom.cdx.json\n' 0 "$1" >>SHA256SUMS)
}
for version in 1.3.0 1.4.0 1.4.1 1.5.0; do make_release "${version}"; done
mkdir -p "${work}/web/api.github.com/repos/SSujitX/redgres"
releases="${work}/web/api.github.com/repos/SSujitX/redgres/releases"
printf https://github.com/SSujitX/redgres/releases/tag/v1.4.1 >"${work}/web/github.com/SSujitX/redgres/releases/latest"
# ARGS: FILE WORD... WORD is VERSION, or VERSION:draft, :prerelease, :elsewhere, :nosums.
python3 - "${releases}" "${work}/releases-many" "${work}/releases-one" "${work}/releases-none" <<'PY'
import json, sys

def release(word, day):
    version, _, kind = word.partition(":")
    base = f"https://github.com/SSujitX/redgres/releases/download/v{version}/"
    if kind == "elsewhere":
        base = f"https://example.com/SSujitX/redgres/releases/download/v{version}/"
    names = [f"redgres_{version}_linux_amd64.tar.gz"] + ([] if kind == "nosums" else ["SHA256SUMS"])
    return {
        "url": "https://api.github.com/x", "tag_name": "v" + version, "name": "Redgres v" + version,
        "draft": kind == "draft", "prerelease": kind == "prerelease", "published_at": f"{day}T03:24:25Z",
        "assets": [{"name": n, "size": 7, "browser_download_url": base + n} for n in names],
        # The text of a release may quote anything.
        "body": 'New:\n"tag_name": "v9.9.9", "draft": false, "browser_download_url": "https://github.com/SSujitX/redgres/releases/download/v9.9.9/SHA256SUMS"',
    }

def write(path, words, indent):
    data = [release(word, f"2026-{12 - i % 12:02d}-{(i * 7) % 28 + 1:02d}") for i, word in enumerate(words)]
    with open(path, "w") as f:
        json.dump(data, f, indent=indent, separators=(",", ":") if indent is None else None)

write(sys.argv[1], ["1.4.1", "1.4.0", "1.3.0", "1.2.3"], 2)
write(sys.argv[2], ["1.9.0", "1.10.0", "2.0.0:draft", "2.0.1:prerelease", "2.0.2:elsewhere", "2.0.3:nosums", "2.0.0-rc1", "02.0.0",
                    "1.8.0", "1.3.1", "1.3.0", "1.7.0", "1.6.0", "1.2.9", "0.9.0"], None)
write(sys.argv[3], ["1.3.0", "1.2.3", "1.0.0"], 2)
write(sys.argv[4], ["1.2.3"], 2)
PY

# --- code that is not released ---
newest=8401892c5a7d41c0b1f2e3d4c5b6a79808f7e6d5
older=1234567890abcdef1234567890abcdef12345678
stranger=f00df00df00df00df00df00df00df00df00df00d
make_tool() { # ADDRESS FOLDER PROGRAM...
  local stage="${work}/tool" program
  rm -rf "${stage}"
  mkdir -p "${stage}/$2/bin" "${work}/web/${1%/*}"
  for program in "${@:3}"; do
    printf '#!/bin/sh\necho "%s $*"\n' "${program}" >"${stage}/$2/bin/${program}"
    chmod +x "${stage}/$2/bin/${program}"
  done
  tar -C "${stage}" -czf "${work}/web/$1" "$2"
  sha256sum <"${work}/web/$1" | cut -d' ' -f1
}
go_version="$(sed -n 's/^GO_VERSION=//p' "${repo}/install-dev.sh")"
node_version="$(sed -n 's/^NODE_VERSION=//p' "${repo}/install-dev.sh")"
go_sum="$(make_tool "go.dev/dl/go${go_version}.linux-amd64.tar.gz" go go)"
node_sum="$(make_tool "nodejs.org/dist/v${node_version}/node-v${node_version}-linux-x64.tar.gz" "node-v${node_version}-linux-x64" node npm)"
read -r _ bun_archive <"${repo}/scripts/bun.sha256"
bun_address="registry.npmjs.org/@oven/bun-linux-x64/-/${bun_archive}"
bun_sum="$(make_tool "${bun_address}" package bun)"
# ARGS: SHA STATUS NAME... What GitHub says to compare/NAME...master, in the order it says it.
make_answer() {
  local name
  mkdir -p "${work}/web/api.github.com/repos/SSujitX/redgres/compare"
  for name in "${@:3}"; do
    cat >"${work}/web/api.github.com/repos/SSujitX/redgres/compare/${name}...master?per_page=1&page=2" <<EOF
{
  "url": "https://api.github.com/repos/SSujitX/redgres/compare/${name}...master",
  "base_commit": {
    "sha": "$1",
    "commit": {
      "author": { "name": "A", "date": "2025-01-01T00:00:00Z" },
      "committer": { "name": "B", "date": "2026-12-24T09:28:13Z" },
      "message": "it says \"sha\": \"${stranger}\", \"date\": \"2020-02-02T00:00:00Z\", \"status\": \"identical\"",
      "tree": { "sha": "106e60e3d22dd1f9eb34b6089a33e87afacbcd39" }
    }
  },
  "merge_base_commit": { "sha": "$1", "commit": { "committer": { "date": "2026-12-24T09:28:13Z" } } },
  "status": "$2",
  "ahead_by": 0,
  "commits": []
}
EOF
  done
}
make_answer "${newest}" identical master "${newest}" "${newest:0:8}"
make_answer "${older}" ahead "${older}"
make_answer "${stranger}" diverged "${stranger}"
# Its build-release.sh looks at what it was given, and brings an archive that was made here.
make_source() { # SHA bun|npm
  local stage="${work}/source"
  rm -rf "${stage}"
  mkdir -p "${stage}/redgres-$1/"{deploy,scripts} "${work}/web/codeload.github.com/SSujitX/redgres/tar.gz"
  # A commit from before Bun says nothing about it.
  [[ "$2" != bun ]] || printf '%s  %s\n' "${bun_sum}" "${bun_archive}" >"${stage}/redgres-$1/scripts/bun.sha256"
  { printf '#!/usr/bin/env bash\npages=%s\n' "$2" && cat; } >"${stage}/redgres-$1/deploy/build-release.sh" <<'FAKE'
set -euo pipefail
echo "Building web assets..."
"${pages}" ci
printf '\033[31mred\033[0m \302\2331m\n'
! { : >&3; } 2>/dev/null || { echo "the pipe for the archive is open"; exit 3; }
[[ ! -e "${R}/build-slow" ]] || { echo "$$" >"${R}/building" && sleep "$(cat "${R}/build-slow")"; }
echo "Building linux/amd64 binary (version $1)..."
go build
{ env && pwd; } >"${R}/build-env"
stat -L -c '%a' "${R}/mnt" "${R}"/mnt/* | sort -u | tr '\n' ' ' >"${R}/build-folder"
[[ ! -e "${R}/build-fails" ]] || { seq -f 'line %g' 30 && echo "error: no space left" >&2 && exit 7; }
mkdir -p dist/release
from="${R%/*}/web/github.com/SSujitX/redgres/releases/download/v$1"
[[ ! -e "${R}/build-brings" ]] || from="${R}/build-brings"
cp "${from}/redgres_$1_linux_amd64.tar.gz" "${from}/SHA256SUMS" dist/release/
echo "Wrote dist/release"
FAKE
  tar -C "${stage}" -czf "${work}/web/codeload.github.com/SSujitX/redgres/tar.gz/$1" "redgres-$1"
  make_release "0.0.0-dev.${1:0:8}"
}
make_source "${newest}" bun
make_source "${older}" npm

# --- a server ---
new_server() { # NAME [ID VERSION_ID CODENAME]
  R="${work}/$1"
  export R
  mkdir -p "${R}"/{opt,etc/systemd/system,var/lib,var/tmp,run/systemd/system,web}
  printf 'ID=%s\nVERSION_ID="%s"\nVERSION_CODENAME=%s\nPRETTY_NAME="Some %s"\n' "${2:-ubuntu}" "${3:-24.04}" "${4-noble}" "${2:-ubuntu}" >"${R}/etc/os-release"
  : >"${R}/calls"
  prepare
}
# Everything the script touches is below R; the test may run without root.
prepare() {
  local script
  for script in install.sh install-dev.sh; do
    sed -E -e "s#(^|[^A-Za-z0-9._}/])/(opt|etc|var|run|mnt)/#\1${R}/\2/#g" \
      -e 's# -o root -g root# #' \
      -e 's#\[\[ "\$\{EUID\}" -eq 0 \]\] \|\| die#[[ ! -e "${R}/no-root" ]] || die#' \
      -e 's#/dev/tcp/127.0.0.1/5432#/dev/tcp/127.0.0.1/$(cat "${R}/postgres-port" 2>/dev/null || echo 1)#' \
      -e "s/^GO_SHA256=.*/GO_SHA256=${go_sum}/; s/^NODE_SHA256=.*/NODE_SHA256=${node_sum}/; s/^BUILD_(MEMORY|DISK)=.*/BUILD_\1=1/" \
      "${repo}/${script}" >"${R}/${script}"
  done
}
remember() { (cd "${R}" && find opt etc var run | LC_ALL=C sort) >"${R}/before"; }
# curl | sudo bash without any terminal, as from cron.
install() {
  remember
  rc=0
  # shellcheck disable=SC2016
  PATH="${PROGRAMS:-${work}/bin:${PATH}}" SCRIPT="${SCRIPT:-install.sh}" SUDO_USER="${SUDO_USER-somebody}" \
    setsid -w bash -c 'cat "${R}/${SCRIPT}" | bash -s -- "$@"' - "$@" </dev/null >"${R}/out" 2>&1 || rc=$?
  # Paths and commands as on a real server.
  sed -i "s#${R}/#/#g" "${R}/out"
  [[ ! -d "${R}/started" ]] || sed -i "s#${R}/#/#g" "${R}/started/again"
}
install_dev() { SCRIPT=install-dev.sh install "$@"; }
without_tar() { # dnf|apt-get OPTION...
  package_tool "$1"
  PROGRAMS="${R}/programs:${work}/programs" install "${@:2}"
}
installed() { # VERSION
  mkdir -p "${R}/opt/redgres/releases/$1" "${R}/etc/redgres"
  printf '#!/bin/sh\n' >"${R}/opt/redgres/releases/$1/redgres"
  chmod +x "${R}/opt/redgres/releases/$1/redgres"
  echo "$1" >"${R}/opt/redgres/releases/$1/VERSION"
  ln -s "${R}/opt/redgres/releases/$1" "${R}/opt/redgres/current"
  : >"${R}/etc/systemd/system/redgres.service"
  : >"${R}/etc/redgres/redgres.env"
}
connected() {
  printf '%s=x\n' REDGRES_POSTGRES_HOST REDGRES_POSTGRES_DATABASE REDGRES_POSTGRES_USER REDGRES_POSTGRES_PASSWORD_FILE REDGRES_REDIS_ADMIN_URL_FILE >"${R}/etc/redgres/redgres.env"
}
journal() { # LINE...
  mkdir -p "${R}/var/lib/redgres-install"
  chmod 700 "${R}/var/lib/redgres-install"
  printf '%s\n' "$@" >"${R}/var/lib/redgres-install/journal"
  chmod 600 "${R}/var/lib/redgres-install/journal"
}
raw=https://raw.githubusercontent.com/SSujitX/redgres/master

# --- in a terminal ---
terminal_tests() {
  python3 - <<'PY'
import concurrent.futures, os, re, signal, subprocess, sys, time
sys.path.insert(0, os.environ["repo"] + "/deploy/tests")
from terminal import CTRL_C, CTRL_D, DOWN, ENTER, UP, Terminal

work = os.environ["work"]
failed = 0

def server(name, **files):
    """A new server; R is its root."""
    root = f"{work}/{name}"
    subprocess.run(["cp", "-a", f"{work}/screen", root], check=True)
    for script in ("install.sh", "install-dev.sh"):
        text = open(f"{root}/{script}").read().replace(f"{work}/screen/", f"{root}/")
        open(f"{root}/{script}", "w").write(text)
    for path, text in files.items():
        open(f"{root}/{path.replace('_', '-')}", "w").write(text)
    return root

def start(root, options="", cols=80, rows=30, script="install.sh", **env):
    environment = {"PATH": f"{work}/bin:{os.environ['PATH']}", "SUDO_USER": "somebody", "R": root, **env}
    # What the person sees and has afterwards.
    after = 'printf "\\nended with %s,%s\\n" "${PIPESTATUS[1]}" "$(stty -a | grep -o -- "-\\?echo ")"'
    return Terminal(["bash", "-c", f'cat "$R/{script}" | bash -s -- {options}; {after}'], cols=cols, rows=rows, env=environment)

def left(root):
    found = subprocess.run(["find", f"{root}/opt", f"{root}/var", f"{root}/etc/redgres"], capture_output=True, text=True).stdout.split()
    return sorted(path[len(root):] for path in found)

NOTHING = ["/opt", "/var", "/var/lib", "/var/tmp"]

def started(root, name="args"):
    try:
        return open(f"{root}/started/{name}").read()
    except FileNotFoundError:
        return None

def runs(file):
    """Whether the process whose number is in the file is alive."""
    try:
        return open(f"/proc/{open(file).read().strip()}/stat").read().rsplit(")", 1)[1].split()[0] != "Z"
    except FileNotFoundError:
        return False

tests = []

def test(name, *arguments):
    return lambda body: tests.append((name, body, arguments))

def run(entry):
    name, body, arguments = entry
    try:
        body(*arguments)
        return f"ok - {name}"
    except Exception as problem:
        return f"not ok - {name}\n   {type(problem).__name__}: {problem}"

def is_(got, want):
    assert got == want, f"\n   got  {got!r}\n   want {want!r}"

@test("the screen is short, aligned, and one line stays for each answer")
def _():
    root = server("s1", slow="0.15")
    t = start(root, LC_ALL="C.UTF-8")
    t.wait("1.3.0")
    lines = t.text().split("\n")
    is_([lines[0], lines[13]], ["", ""])
    is_([lines[1], lines[12]], ["  ╭" + "─" * 63 + "╮", "  ╰" + "─" * 63 + "╯"])
    is_({(line[:3], len(line), line[-1]) for line in lines[2:12]}, {("  │", 67, "│")})
    is_(lines[3], "  │   ██████╗ ███████╗██████╗  ██████╗ ██████╗ ███████╗███████╗   │")
    is_(lines[10], "  │   PostgreSQL and Redis on your own server      Ubuntu 24.04   │")
    is_(lines[14:], ["  Version", "  › 1.4.1   newest, 1 Dec 2026", "    1.4.0   8 Nov 2026", "    1.3.0   15 Oct 2026"])
    assert not t.cursor, "the cursor shows in the list"
    t.type(ENTER)
    is_(t.finish(), 0)
    text = t.text()
    assert "\n  Version           1.4.1\n  Download          " in text, text
    assert re.search(r"Download          \d\.\d MB, checked\nthe installer of Redgres 1\.4\.1", text), text
    seen = [int(n) for n in re.findall(r"(\d+)%", t.raw)]
    is_(seen, sorted(set(seen)))
    assert len([n for n in seen if 0 < n < 100]) >= 3, seen
    assert t.cursor and "ended with 0,echo" in text, text
    is_(started(root), "--release-tarball WORK/redgres_1.4.1_linux_amd64.tar.gz")
    is_(started(root, "echo"), "echo \n")
    is_(started(root, "again"), "curl -fsSL https://raw.githubusercontent.com/SSujitX/redgres/master/install.sh | sudo bash")
    is_(left(root), NOTHING)

for keys, version in ((DOWN + ENTER, "1.4.0"), (UP + ENTER, "1.3.0"), (DOWN + DOWN + DOWN + ENTER, "1.4.1"), ("j" + ENTER, "1.4.0"), ("9x \x1b" + ENTER, "1.4.1"),
                      ("1.4.0" + ENTER, "1.4.0"), ("1.3" + ENTER, "1.3.0"), ("1.2" + ENTER + "\x7f3" + ENTER, "1.3.0"), ("1.3" + UP + ENTER, "1.4.0")):
    @test(f"the keys {keys!r} choose {version}", keys, version)
    def _(keys, version):
        root = server("k" + str(abs(hash(keys))))
        t = start(root)
        t.wait("1.3.0")
        for key in re.findall(r"\x1b\[.|.", keys, re.S):
            t.type(key)
            time.sleep(0.12)
        is_(t.finish(), 0)
        assert f"redgres_{version}_linux" in started(root), started(root)

@test("what was typed before the question is no answer to it")
def _():
    root = server("early", slow_list="")
    t = start(root)
    t.wait("Ubuntu 24.04")
    t.type(DOWN + ENTER)
    t.wait("1.3.0")
    time.sleep(0.5)
    assert "› 1.4.1" in t.text() and "Download" not in t.text(), t.text()
    t.type(CTRL_C)
    is_(t.finish(), 0)
    is_(left(root), NOTHING)

@test("nor to the question for the address, which has no list")
def _():
    root = server("early-address")
    t = Terminal(["bash", "-c", 'eval "$(sed \\$d "$R/install.sh")"; echo working; sleep 1; echo "[$(redgres_prompt_bootstrap_allow_ip)]"'], env={"R": root})
    t.wait("working")
    t.type(ENTER)
    t.wait("you browse with:")
    time.sleep(0.5)
    t.type("203.0.113.50" + ENTER)
    is_(t.finish(), 0)
    assert "[203.0.113.50]" in t.text(), t.text()

@test("which does not wait when nobody can answer")
def _():
    # The terminal of a cloud's first start: its input ends at once, while something is done.
    root = server("ended-address")
    t = Terminal(["bash", "-c", 'eval "$(sed \\$d "$R/install.sh")"; echo working; sleep 1; echo "[$(redgres_prompt_bootstrap_allow_ip)]"'], env={"R": root})
    t.wait("working")
    t.type(CTRL_D)
    is_(t.finish(10), 0)
    assert "[]" in t.text() and "browse with" not in t.text(), t.text()

@test("many releases: six at most")
def _():
    root = server("many-shown")
    subprocess.run(["cp", f"{work}/releases-many", f"{root}/web/releases"], check=True)
    t = start(root)
    t.wait("1.3.1")
    is_(re.findall(r"\d+\.\d+\.\d+", t.text()), ["1.10.0", "1.9.0", "1.8.0", "1.7.0", "1.6.0", "1.3.1"])
    t.type(CTRL_C)
    t.finish()

@test("the limit of GitHub names the newest version, which needs no list")
def _():
    root = server("limit-shown")
    open(f"{root}/api-answer", "w").write("403")
    t = start(root, cols=130)
    t.finish()
    assert "ended with 1,echo" in t.text() and started(root) is None, t.text()
    assert "Wait an hour" in t.text() and "-- --version 1.4.1\n" in t.text(), t.text()

@test("one release: no question")
def _():
    root = server("one")
    subprocess.run(["cp", f"{work}/releases-one", f"{root}/web/releases"], check=True)
    t = start(root)
    is_(t.finish(), 0)
    assert "\n  Version           1.3.0\n" in t.text(), t.text()
    is_(started(root), "--mode fresh-postgres --redis-mode fresh --release-tarball WORK/redgres_1.3.0_linux_amd64.tar.gz")

@test("--yes on a terminal asks nothing and looks the same")
def _():
    root = server("yes-shown")
    t = start(root, "--yes")
    is_(t.finish(), 0)
    assert "\n  Version           1.4.1\n  Download          " in t.text(), t.text()
    assert "newest" not in t.raw

@test("--yes with the output in a file writes nothing past it")
def _():
    root = server("yes-file")
    t = Terminal(["bash", "-c", 'cat "$R/install.sh" | bash -s -- --yes >"$R/out" 2>&1'], env={"R": root, "PATH": f"{work}/bin:{os.environ['PATH']}"})
    is_(t.finish(), 0)
    is_(t.text(), "")
    assert "Redgres 1.4.1" in open(f"{root}/out").read()

@test("a stopped installation goes on without the question")
def _():
    root = server("on")
    os.makedirs(f"{root}/var/lib/redgres-install", 0o700)
    open(f"{root}/var/lib/redgres-install/journal", "w").write("state=incomplete\nrelease=1.4.0\nstage=redis\n")
    os.chmod(f"{root}/var/lib/redgres-install/journal", 0o600)
    t = start(root)
    is_(t.finish(), 0)
    assert "\n  Continuing the installation of Redgres 1.4.0 that stopped at Redis.\n  Download " in t.text(), t.text()

def without_tar(root):
    return {"PATH": f"{root}/programs:{work}/programs"}

@test("a server without tar: it asks, brings it and goes on")
def _():
    root = server("no-tar")
    t = start(root, "v=1.4.0", **without_tar(root))
    t.wait("nothing is changed")
    is_(t.text().split("\n")[14:], ["  Version           1.4.0", "  This server has no tar, and Redgres needs it.", "  Install it",
        "  › Yes   from the packages of the system", "    No    nothing is changed"])
    assert "dnf" not in open(f"{root}/calls").read()
    t.type(ENTER)
    is_(t.finish(), 0)
    assert "  This server has no tar, and Redgres needs it.\n  Install it        Yes\n  Download          " in t.text(), t.text()
    assert "Installing tar" in t.raw and "Installing tar" not in t.text(), t.text()
    is_(started(root), "--release-tarball WORK/redgres_1.4.0_linux_amd64.tar.gz")
    is_(re.findall("dnf.*", open(f"{root}/calls").read()), ["dnf -y --setopt=install_weak_deps=False install tar"])

@test("nothing is installed after a No, or in a terminal without questions")
def _():
    root = server("no-tar-no")
    t = start(root, "v=1.4.0", **without_tar(root))
    t.wait("nothing is changed")
    t.type("n" + ENTER)
    t.finish()
    assert "\n  This needs tar. Install it first:\n\n    dnf install -y tar\n\n  Nothing was changed.\n" in t.text(), t.text()
    assert "ended with 1,echo" in t.text() and t.cursor, t.text()
    t = start(root, "v=1.4.0", TERM="dumb", **without_tar(root))
    t.finish()
    assert "This needs tar. Install it first:" in t.text() and "ended with 1,echo" in t.text(), t.text()
    assert "dnf" not in open(f"{root}/calls").read()
    is_(left(root), NOTHING)

@test("Ctrl+C while tar comes")
def _():
    root = server("no-tar-stop", slow_packages="")
    t = start(root, "v=1.4.0", **without_tar(root))
    t.wait("nothing is changed")
    t.type(ENTER)
    while not os.path.exists(f"{root}/bringing"):
        t.read(time.monotonic() + 0.05)
    t.type(CTRL_C)
    t.finish(20)
    assert "  Stopped. Nothing was changed." in t.text() and "ended with 130,echo" in t.text() and t.cursor, t.text()
    assert "Installing" not in t.text() and not os.path.lexists(f"{root}/programs/tar"), t.text()
    is_(left(root), NOTHING)

for where in ("question", "download", "installer"):
    for how in ("Ctrl+C", "TERM", "HUP", "the terminal closes"):
        @test(f"{how} during the {where}: nothing stays, the terminal is as before", where, how)
        def _(where, how):
            files = {"slow": "0.6"} if where == "download" else {"installer_asks": ""} if where == "installer" else {}
            root = server(f"stop-{where}-{how}".replace(" ", "").replace("+", ""), **files)
            t = start(root)
            t.wait("1.3.0")
            if where != "question":
                t.type(ENTER)
                t.wait("%" if where == "download" else "checked")
            if where == "download":
                while not os.path.exists(f"{root}/downloading"):
                    time.sleep(0.05)
                assert left(root) != NOTHING, "there is no folder to remove"
            if where == "installer":
                while started(root, "echo") is None:
                    time.sleep(0.05)
                time.sleep(0.2)
            if how == "Ctrl+C":
                t.type(CTRL_C)
            elif how == "the terminal closes":
                os.close(t.fd)
                os.waitpid(t.pid, 0)
            else:
                mine = subprocess.run(["pgrep", "-s", str(t.pid), "-x", "bash"], capture_output=True, text=True).stdout.split()
                # The script itself, not the shell around it; with the installer, that too.
                for pid in mine:
                    if int(pid) != t.pid:
                        os.kill(int(pid), getattr(signal, "SIG" + how))
            if how != "the terminal closes":
                t.finish(20)
                status = {"Ctrl+C": 130, "TERM": 143, "HUP": 129}[how]
                assert f"ended with {status},echo" in t.text(), t.text()
                assert t.cursor, "the cursor is hidden"
                if where != "installer":
                    assert "  Stopped. Nothing was changed." in t.text(), t.text()
                    assert "%" not in t.text(), t.text()
            end = time.monotonic() + 10
            while left(root) != NOTHING and time.monotonic() < end:
                time.sleep(0.1)
            is_(left(root), NOTHING)
            if where == "download":
                assert not runs(f"{root}/downloading"), "the download still runs"

@test("sudo-rs sends HUP to the script alone: the installer in front of it ends, too")
def _():
    root = server("hup-alone", installer_asks="")
    t = start(root)
    t.wait("1.3.0")
    t.type(ENTER)
    while started(root, "echo") is None:
        t.read(time.monotonic() + 0.1)
    script = subprocess.run(["pgrep", "-P", str(t.pid), "-x", "bash"], capture_output=True, text=True).stdout.split()
    is_(len(script), 1)
    os.kill(int(script[0]), signal.SIGHUP)
    t.finish(10)
    assert "ended with 129,echo" in t.text(), t.text()
    is_(left(root), NOTHING)

@test("a message in the middle of the screen begins on a line of its own")
def _():
    root = server("bad")
    os.remove(f"{root}/install.sh")
    script = open(f"{work}/screen/install.sh").read().replace(f"{work}/screen/", f"{root}/")
    open(f"{root}/install.sh", "w").write(script)
    open(f"{root}/web/SHA256SUMS", "w").write("0" * 64 + "  redgres_1.4.1_linux_amd64.tar.gz\n")
    t = start(root, "--yes")
    t.finish()
    assert "\n\n  The download of Redgres 1.4.1 is not what SHA256SUMS says.\n  Nothing of it was used" in t.text(), t.text()
    assert "ended with 1,echo" in t.text() and t.cursor, t.text()

@test("a narrow terminal, one without colours, and one that knows only letters")
def _():
    t = start(server("narrow", slow="0.1"), cols=42)
    t.wait("1.3.0")
    is_(t.text().split("\n")[:3], ["", "  Redgres" + "Ubuntu 24.04".rjust(31), ""])
    t.type(ENTER)
    t.finish()
    assert "ended with 0" in t.text(), t.text()
    t = start(server("plain", slow="0.1"), LC_ALL="C", NO_COLOR="1")
    t.wait("1.3.0")
    assert "  > 1.4.1   newest" in t.text(), t.text()
    assert "\n  |        ####   #####  ####    ####  ####   #####   ####        |\n" in t.text(), t.text()
    t.type(ENTER)
    t.finish()
    assert not re.search(r"\x1b\[3\dm", t.raw), "a colour"
    assert t.raw.isascii(), "not only letters"
    t = start(server("dumb"), cols=130, TERM="dumb")
    t.finish()
    assert "There is no terminal to ask in" in t.text() and "ended with 1,echo" in t.text(), t.text()

DEV = "install-dev.sh"
NEWEST = "8401892c5a7d41c0b1f2e3d4c5b6a79808f7e6d5"

@test("unreleased code: what it is, one question, then a line for each step")
def _():
    root = server("dev", build_slow="1.3", slow="0.1")
    t = start(root, script=DEV)
    t.wait("Cancel")
    is_(t.text().split("\n"), ["", "  Redgres, unreleased                                  Ubuntu 24.04", "",
        "  This is code that no release has yet. It is for a test server.", "",
        "  Commit            8401892c, 24 Dec 2026", "  Build it here and install it?", "  › Continue   takes some minutes", "    Cancel     nothing is changed"])
    t.type(ENTER)
    t.wait("the web pages, 0:01")
    assert not t.cursor
    is_(t.finish(), 0)
    text = t.text()
    assert re.search(r"  Commit            8401892c, 24 Dec 2026\n  Source            \d\.\d MB\n  Go [\d.]+ {5,}\d\.\d MB, checked\n  Bun [\d.]+ +\d\.\d MB, checked\n"
                     r"  Build             1\.\d MB in 0:0\d minutes\nthe installer of Redgres 0\.0\.0-dev\.8401892c", text), text
    is_({(line[19], line[20] != " ") for line in text.split("\n")[5:10]}, {(" ", True)})
    assert t.cursor and "ended with 0,echo" in text, text
    is_(started(root), "--release-tarball WORK/redgres_0.0.0-dev.8401892c_linux_amd64.tar.gz")
    is_(started(root, "again"), f"curl -fsSL https://raw.githubusercontent.com/SSujitX/redgres/master/install-dev.sh | sudo bash -s -- --commit {NEWEST}")
    is_(left(root), NOTHING)

@test("unreleased code: Cancel changes nothing")
def _():
    root = server("dev-cancel")
    t = start(root, script=DEV)
    t.wait("Cancel")
    t.type(DOWN)
    t.type(ENTER)
    t.finish()
    assert "Cancelled. Nothing was changed." in t.text() and "ended with 1,echo" in t.text() and t.cursor, t.text()
    is_(left(root), NOTHING)
    is_(os.path.exists(f"{root}/unit"), False)

@test("a message right after the title has one empty line above it")
def _():
    t = start(server("dev-nothing"), "--commit " + "1" * 40, script=DEV)
    t.finish()
    is_(t.text().split("\n")[:4], ["", "  Redgres, unreleased                                  Ubuntu 24.04", "", "  GitHub has no commit 11111111."])

@test("unreleased code: --verbose shows what the build says, without its colours")
def _():
    root = server("dev-verbose", build_slow="1.2")
    t = start(root, "--yes --verbose", script=DEV)
    is_(t.finish(), 0)
    text = t.everything()
    is_([text.count(line) for line in ("bun ci\n", "[31mred[0m 1m\n", "go build\n", "Wrote dist/release\n")], [1, 1, 1, 1])

for where in ("question", "build"):
    for how in ("Ctrl+C", "the terminal closes"):
        @test(f"unreleased code: {how} during the {where} leaves nothing, and nothing runs on", where, how)
        def _(where, how):
            root = server(f"dev-stop-{where}-{how}".replace(" ", "").replace("+", ""), build_slow="60")
            t = start(root, script=DEV)
            t.wait("Cancel")
            if where == "build":
                t.type(ENTER)
                t.wait("the web pages")
                while not os.path.exists(f"{root}/building"):
                    time.sleep(0.05)
            if how == "Ctrl+C":
                t.type(CTRL_C)
                t.finish(20)
                assert "Stopped. Nothing was changed." in t.text() and "ended with 130,echo" in t.text() and t.cursor, t.text()
                assert "pages" not in t.text(), t.text()
            else:
                os.close(t.fd)
                os.waitpid(t.pid, 0)
            end = time.monotonic() + 10
            while (left(root) != NOTHING or os.path.exists(f"{root}/unit-pid")) and time.monotonic() < end:
                time.sleep(0.1)
            is_(left(root), NOTHING)
            if where == "build":
                assert not runs(f"{root}/building"), "the build still runs"

# They mostly wait, so six at a time.
with concurrent.futures.ThreadPoolExecutor(6) as pool:
    for line in pool.map(run, tests):
        failed += line.startswith("not")
        print(line, flush=True)
sys.exit(1 if failed else 0)
PY
}
new_server screen
package_tool dnf
terminal_tests >"${work}/terminal.out" 2>&1 &
terminal="$!"

# --- options ---
new_server help
: >"${R}/no-root"
install --help
check '--help needs no root and does nothing' all '[[ "${rc}" -eq 0 ]]' unchanged '[[ ! -s "${R}/calls" ]]'
for option in --version --yes --postgres --redis --pgbouncer --terminal --system-update --verbose --app-only --force; do
  check "--help names ${option}" printed "${option}"
done
check '--help names the versions of a new server, the newest first' all 'printed "--postgres 19|18|17 "' 'printed "--redis 8.12|8.2 "' 'not_printed 8.8'
check '--help fits into 80 columns' test "$(grep -v 'curl -fsSL' "${R}/out" | wc -L)" -le 80
new_server unknown-option
install --yes --postgress 18
check 'an unknown option stops before anything, and names --help' all '[[ "${rc}" -eq 1 ]]' unchanged 'printed "does not know --postgress"' 'printed "-- --help"' '[[ ! -s "${R}/calls" ]]'
for words in '--postgres 16' '--postgres 20' '--postgres' '--redis 7' '--redis 8.10' '--redis 8.1' '--redis' '--pgbouncer fresh' '--terminal on' '--system-update later' '--version 1.4' '--version' 'v=../../x' 'v=1.4.0;id' '--app-only --postgres 18'; do
  new_server "option-${words//[^a-z0-9]/-}"
  # shellcheck disable=SC2086
  install --yes ${words}
  check "'${words}' stops before anything" all '[[ "${rc}" -eq 1 ]]' unchanged not_started '[[ ! -s "${R}/calls" ]]'
done

new_server option-words
install --yes --postgres 16
check 'every version that it takes is named' printed '--postgres takes 19, 18 or 17.'
install --yes --redis 8.1
check 'and of Redis the ones to choose from' printed '--redis takes 8.12 or 8.2.'

# --- what is refused before the first change ---
new_server no-root
: >"${R}/no-root"
install --yes --redis 8.8
check 'without root it says where sudo belongs, with the same options' all '[[ "${rc}" -eq 1 ]]' unchanged "printed 'curl -fsSL ${raw}/install.sh | sudo bash -s -- --yes --redis 8.8'"
new_server arm
echo aarch64 >"${R}/machine"
install --yes
check 'another processor is refused' all '[[ "${rc}" -eq 1 ]]' unchanged 'printed aarch64' '[[ ! -s "${R}/calls" ]]'
new_server fedora fedora 41 ''
install --yes
check 'another system is refused, and the seven are named' all '[[ "${rc}" -eq 1 ]]' unchanged 'printed "Some fedora"' \
  'printed "Ubuntu 22.04, 24.04 or 26.04, Debian 12 or 13, or AlmaLinux 9 or 10"' '[[ ! -s "${R}/calls" ]]'
new_server no-systemd
rm -r "${R}/run/systemd"
install --yes
check 'a system without systemd is refused' all '[[ "${rc}" -eq 1 ]]' unchanged 'printed systemd'
# The list and the text are those of the installer.
systems="$(
  # shellcheck disable=SC1090
  source <(sed -n '/^redgres_system_name() {/,/^}/p; /^REDGRES_SYSTEMS=/p' "${repo}/scripts/install-common.sh")
  here="${REDGRES_SYSTEMS}"
  # shellcheck source=../lib/platform.sh
  source "${repo}/deploy/lib/platform.sh"
  redgres_die() { return 1; }
  [[ "${here}" == "${REDGRES_SYSTEMS}" ]] || echo "the names differ"
  while IFS='|' read -r id version codename; do
    one=no two=no
    redgres_system_name "${id}" "${version}" "${codename}" >/dev/null && one=yes
    [[ -z "$(redgres_system_family "${id}" "${version}" "${codename}" 2>/dev/null)" ]] || two=yes
    [[ "${one}" == "${two}" ]] || echo "${id} ${version} ${codename}: ${one}, the installer says ${two}"
    [[ "${one}" == no ]] || known=$((${known:-0} + 1))
  done <<'EOF'
ubuntu|22.04|jammy
ubuntu|24.04|noble
ubuntu|26.04|resolute
ubuntu|24.10|oracular
ubuntu|20.04|focal
debian|12|bookworm
debian|13|trixie
debian|11|bullseye
debian||trixie
almalinux|9|
almalinux|9.7|
almalinux|10|
almalinux|10.1|
almalinux|8.10|
rocky|9.5|
rhel|9.5|
linuxmint|22|wilma
EOF
  [[ "${known}" -eq 9 ]] || echo "${known} are known"
)"
R="${work}/no-systemd"
check 'the systems are exactly those of the installer' test -z "${systems}"
[[ -z "${systems}" ]] || printf '   %s\n' "${systems}"

new_server installed
installed 1.4.0
connected
journal state=complete release=1.4.0
install
check 'an installed Redgres stays as it is, and the update is named' all '[[ "${rc}" -eq 1 ]]' unchanged 'printed "Redgres 1.4.0 is installed already"' \
  "printed 'curl -fsSL ${raw}/upgrade.sh | sudo bash'" '[[ ! -s "${R}/calls" ]]'
new_server installed-before-the-record
installed 1.2.3
connected
install --yes
check 'also one that has no record' all '[[ "${rc}" -eq 1 ]]' unchanged 'printed "Redgres 1.2.3 is installed already"'
new_server application-removed
journal state=complete
install --yes
check 'after uninstall.sh --app-only it names --app-only' all '[[ "${rc}" -eq 1 ]]' unchanged "printed 'install.sh | sudo bash -s -- --app-only'"
for path in etc/postgresql/16/main/postgresql.conf var/lib/postgresql/17/main/PG_VERSION var/lib/pgsql/18/data/PG_VERSION var/lib/pgsql/data/PG_VERSION; do
  new_server "has-${path//\//-}"
  mkdir -p "${R}/${path%/*}"
  : >"${R}/${path}"
  install --yes --postgres 18
  check "a PostgreSQL in /${path%/*} is left alone, and --app-only is named" all '[[ "${rc}" -eq 1 ]]' unchanged "printed '(/${path%/*})'" \
    "printed 'install.sh | sudo bash -s -- --app-only'" '[[ ! -s "${R}/calls" ]]'
done
new_server postgres-in-a-container
python3 - "${R}/postgres-port" <<'PY' &
import socket, sys, time
s = socket.socket()
s.bind(("127.0.0.1", 0))
s.listen()
open(sys.argv[1], "w").write(str(s.getsockname()[1]))
time.sleep(120)
PY
listener="$!"
until [[ -s "${R}/postgres-port" ]]; do sleep 0.1; done
install --yes
kill "${listener}"
check 'so is one that only answers on its port' all '[[ "${rc}" -eq 1 ]]' unchanged 'printed "port 5432 answers"' 'printed "-- --app-only"'

# --- without a terminal ---
new_server no-terminal
install --redis 8.8
check 'without a terminal nothing is guessed: it names --yes' all '[[ "${rc}" -eq 1 ]]' unchanged not_started \
  "printed 'curl -fsSL ${raw}/install.sh | sudo bash -s -- --redis 8.8 --yes'" '[[ ! -s "${R}/calls" ]]'
new_server no-terminal-alone
install --app-only
check 'the same for the application alone' all '[[ "${rc}" -eq 1 ]]' unchanged 'printed "-- --app-only --yes"'
new_server yes
SUDO_USER='' install --yes
check '--yes takes the newest release and hands over to its installer' all '[[ "${rc}" -eq 0 ]]' \
  'started_with "--yes --release-tarball WORK/redgres_1.4.1_linux_amd64.tar.gz"' 'printed "the installer of Redgres 1.4.1"'
check 'the way back in is this script, without sudo in a root shell' test "$(cat "${R}/started/again")" == \
  "curl -fsSL ${raw}/install.sh | $([[ "${EUID}" -eq 0 ]] || printf 'sudo ')bash -s -- --yes"
check 'the installer knows that the title was shown, and does not read our script' all '[[ "$(cat "${R}/started/title")" == 1 ]]' \
  '[[ "$(cat "${R}/started/input")" == /dev/null ]]' '[[ -e "${R}/started/privileged" ]]'
check 'its files are for root alone, and checked' all '[[ ! -s "${R}/started/writable" && -e "${R}/started/checked" ]]' \
  '[[ "$(cat "${R}/started/folders")" == "700 700 " ]]' 'grep -q "^chown -R root:root .*/extract$" "${R}/calls"'
check 'afterwards the folder is gone' all unchanged
check 'the plain output has no codes for a terminal' all '! grep -q $'"'\\\\033'"' "${R}/out"' 'printed "Redgres on Ubuntu 24.04"'
new_server all-options
REDGRES_BOOTSTRAP_ALLOW_FROM=203.0.113.7 install --non-interactive --postgres=17 --redis 8.8 --pgbouncer no --terminal yes --system-update no --verbose v=1.4.0
check 'every option reaches the installer' started_with \
  '--yes --terminal yes --system-update no --verbose --postgres-version 17 --redis-version 8.8 --pgbouncer-mode disabled --release-tarball WORK/redgres_1.4.0_linux_amd64.tar.gz'
check 'and is in the command that continues' test "$(cat "${R}/started/again")" == \
  "curl -fsSL ${raw}/install.sh | sudo REDGRES_BOOTSTRAP_ALLOW_FROM=203.0.113.7 bash -s -- --yes --version 1.4.0 --postgres 17 --redis 8.8 --pgbouncer no --terminal yes --system-update no --verbose"
check 'a named version needs no list' test -z "$(grep api.github.com "${R}/calls")"
for words in '--postgres 19' '--postgres 18' '--redis 8.12' '--redis 8.2' '--redis 8.8'; do
  new_server "versions-${words//[^a-z0-9]/-}"
  # shellcheck disable=SC2086
  install --yes ${words}
  check "'${words}' reaches the installer" started_with "--yes ${words/ /-version } --release-tarball WORK/redgres_1.4.1_linux_amd64.tar.gz"
done
new_server fails
echo 7 >"${R}/installer-ends"
install --yes
check 'it ends as the installer ends, and cleans up' all '[[ "${rc}" -eq 7 ]]' unchanged
for word in v1.4.0 1.4.0 version=1.4.0 --version=1.4.0; do
  new_server "version-${word//[^a-z0-9]/-}"
  install --yes "${word}"
  check "'${word}' names a version" started_with '--yes --release-tarball WORK/redgres_1.4.0_linux_amd64.tar.gz'
done
new_server from-a-file
remember
rc=0
PATH="${work}/bin:${PATH}" SUDO_USER=somebody setsid -w bash "${R}/install.sh" --yes </dev/null >"${R}/out" 2>&1 || rc=$?
check 'run from a file, that file is the way back in' all '[[ "${rc}" -eq 0 ]]' '[[ "$(cat "${R}/started/again")" == "sudo bash ${R}/install.sh --yes" ]]'

# --- a server without tar, such as the AlmaLinux of some providers ---
new_server no-tar-yes almalinux 10.1 ''
without_tar dnf --yes
check 'without tar: --yes brings it from the packages of the system, and says so' all '[[ "${rc}" -eq 0 ]]' unchanged \
  'printed "This server has no tar, so it is installed first."' '[[ "$(grep ^dnf "${R}/calls")" == "dnf -y --setopt=install_weak_deps=False install tar" ]]' \
  'started_with "--yes --release-tarball WORK/redgres_1.4.1_linux_amd64.tar.gz"'
new_server no-tar-debian debian 13 trixie
without_tar apt-get --yes
check 'apt-get reads its lists first, which a new server may not have' all '[[ "${rc}" -eq 0 ]]' unchanged \
  '[[ "$(grep -c "^apt-get -o DPkg::Lock::Timeout=300 " "${R}/calls")" -eq 2 ]]' 'grep -Eq "^apt-get .* install -y .* tar$" "${R}/calls"'
new_server no-tar-dev almalinux 9.7 ''
SCRIPT=install-dev.sh without_tar dnf --yes
check 'install-dev.sh does the same' all '[[ "${rc}" -eq 0 ]]' unchanged 'printed "This server has no tar, so it is installed first."' \
  'started_with "--yes --release-tarball WORK/redgres_0.0.0-dev.${newest:0:8}_linux_amd64.tar.gz"'
for words in '' '--app-only --version 1.4.0'; do
  new_server "no-tar-nobody${words:+-alone}" almalinux 9.7 ''
  # shellcheck disable=SC2086
  without_tar dnf ${words}
  check "without tar, a terminal and --yes it only names the command: ${words:-no option}" all '[[ "${rc}" -eq 1 ]]' unchanged not_started \
    'printed "This needs tar. Install it first:"' 'printed "  dnf install -y tar"' '[[ ! -s "${R}/calls" ]]'
done
new_server no-tar-fails almalinux 10.1 ''
printf 'AlmaLinux 10 - BaseOS  0.0 B/s\nError: Failed to download \033metadata: https://me:canary@mirror.example/x\nmore\n' >"${R}/no-packages"
without_tar dnf --yes
check 'dnf fails: the command, and why in one line without the password in it' all '[[ "${rc}" -eq 1 ]]' unchanged not_started 'printed "  dnf install -y tar"' \
  'printed "that did not work: Error: Failed to download metadata: https://mirror.example/x"' 'not_printed "othing was changed"' '! grep -q releases/download "${R}/calls"'
# What they print, and what of it is the reason.
number=0
while IFS='|' read -r tool said why; do
  number=$((number + 1))
  if [[ "${tool}" == dnf ]]; then new_server "no-tar-why-${number}" almalinux 9.7 ''; else new_server "no-tar-why-${number}" debian 13 trixie; fi
  printf '%b' "${said}" >"${R}/no-packages"
  without_tar "${tool}" --yes
  check "the reason is not only the heading above it: ${why}" all '[[ "${rc}" -eq 1 ]]' not_started 'grep -Fxq -- "  This script tried it, and that did not work: ${why}" "${R}/out"' \
    'not_printed canary'
done <<'REASONS'
dnf|Downloading Packages:\nError: Error downloading packages:\n  Cannot download Packages/tar-1.34.rpm: All mirrors were tried\n|Error: Error downloading packages: Cannot download Packages/tar-1.34.rpm: All mirrors were tried
dnf|Error: Transaction test error:\n  installing package tar needs 3MB on the / filesystem\n\nError Summary\n-------------\n|Error: Transaction test error: installing package tar needs 3MB on the / filesystem
dnf|Error: \n Problem: conflicting requests\n  - nothing provides libacl.so.1 needed by tar\n(try to add '--nobest')\n|Error: Problem: conflicting requests - nothing provides libacl.so.1 needed by tar
dnf|Error: Error downloading packages:\n  Status code: 401 for https://me:p@canary@repo.example/x?token=canary (IP: 192.0.2.4)\n|Error: Error downloading packages: Status code: 401 for https://repo.example/x?[hidden] (IP: 192.0.2.4)
dnf|Error: The proxy said no to user=me,Password=canary now\n|Error: The proxy said no to user=me,Password=[hidden] now
apt-get|dpkg: error processing archive tar.deb (--unpack):\n cannot copy: No space left on device\nE: Sub-process /usr/bin/dpkg returned an error code (1)\n|dpkg: error processing archive tar.deb (--unpack): cannot copy: No space left on device
REASONS
new_server no-tar-offline debian 12 bookworm
echo "W: Failed to fetch http://deb.debian.org/debian  Temporary failure resolving 'deb.debian.org'" >"${R}/no-lists"
without_tar apt-get --yes
check 'apt-get without a network: the reason is the network, not that there is no such package' all '[[ "${rc}" -eq 1 ]]' unchanged not_started \
  'printed "  apt-get install -y tar"' 'printed "Temporary failure resolving"' 'not_printed "Unable to locate"'
new_server no-tar-refused almalinux 9.7 ''
mkdir -p "${R}/var/lib/pgsql/data"
: >"${R}/var/lib/pgsql/data/PG_VERSION"
without_tar dnf --yes
check 'a server that is refused gets no package' all '[[ "${rc}" -eq 1 ]]' unchanged 'printed "Nothing was changed."' '[[ ! -s "${R}/calls" ]]'
new_server no-tar-then almalinux 10.1 ''
without_tar dnf --yes --version 1.99.0
check 'what ends after that does not say that nothing was changed' all '[[ "${rc}" -eq 1 ]]' unchanged 'printed "There is no Redgres 1.99.0 to download."' \
  'printed "Nothing but tar was installed."' 'not_printed "othing was changed"'
# What stays after an uninstall, as host_state.sh sees it.
new_server no-tar-afterwards
state_with() { # FOLDER, and on the input what rpm says: NAME, VERSION-RELEASE, SUMMARY
  mkdir "${R}/$1"
  touch "${R}/$1/"{owners,marks,accounts,groups,units,firewall,docker,settings,kernel,ports}
  printf '/etc/hostname\tf 644 root:root\tsum\n' >"${R}/$1/files"
  (
    have() { false; }
    rpm() { cat; }
    eval "$(sed -n '/^save_packages() {/,/^}/p' "${repo}/deploy/tests/host_state.sh")"
    save_packages
  ) >"${R}/$1/packages"
}
compared() { # FOLDER
  rc=0
  bash "${repo}/deploy/tests/host_state.sh" compare "${R}/before-it" "${R}/$1" >"${R}/out" 2>&1 || rc=$?
}
bash_package=$'bash\t5.1.8-9.el9\tThe GNU Bourne Again shell' tar_package=$'tar\t2:1.34-7.el9\tGNU file archiving program'
key=$'gpg-pubkey\tb86b3716-61e69f29\tAlmaLinux OS 9 <packager@almalinux.org> public key'
state_with before-it <<<"${bash_package}"
state_with with-tar <<<"${bash_package}"$'\n'"${tar_package}"$'\n'"${key}"
state_with key-alone <<<"${bash_package}"$'\n'"${key}"
state_with key-of-docker <<<"${bash_package}"$'\n'"${tar_package}"$'\ngpg-pubkey\t621e9f35-58adea78\tgpg(Docker Release (CE rpm) <docker@docker.com>)'
compared with-tar
check 'tar stays after an uninstall, and the key of AlmaLinux that came with it' all '[[ "${rc}" -eq 0 ]]' 'printed "Differences with a reason: 2"'
compared key-alone
check 'a key that stays without a tar is a trace' all '[[ "${rc}" -eq 1 ]]' 'printed "gpg-pubkey-b86b3716-61e69f29 is new"'
compared key-of-docker
check 'and so is the key of somebody else' all '[[ "${rc}" -eq 1 ]]' 'printed "gpg-pubkey-621e9f35-58adea78 is new"'
for state in with-daily-copies with-more-copies; do
  state_with "${state}" <<<"${bash_package}"
  printf '%s\tf 644 root:root\tsum\n' /var/backups/{alternatives.tar.0,apt.extended_states.1.gz,dpkg.arch.0,dpkg.status.0} >>"${R}/${state}/files"
done
printf '%s\tf 600 root:root\tsum\n' /var/backups/{redgres.db,aptly.db,dpkg} >>"${R}/with-more-copies/files"
compared with-daily-copies
check 'what the daily job of the system keeps in /var/backups is no trace' all '[[ "${rc}" -eq 0 ]]' 'printed "Differences with a reason: 4"'
compared with-more-copies
check 'and everything else there is one' all '[[ "${rc}" -eq 1 ]]' 'printed "Differences without a reason: 3"' 'printed "/var/backups/redgres.db is new"'
new_server no-curl
cp -a "${work}/programs" "${R}/without-curl"
rm "${R}/without-curl/curl"
package_tool apt-get
PROGRAMS="${R}/programs:${R}/without-curl" install --yes
check 'without curl it only names the command' all '[[ "${rc}" -eq 1 ]]' unchanged 'printed "  apt-get install -y curl tar"' '[[ ! -s "${R}/calls" ]]'

# --- 1.3.0, whose installer has its own questions ---
new_server old-installer
install --yes --version 1.3.0 --terminal yes --system-update yes --verbose
check '1.3.0 gets only what it knows' started_with \
  '--mode fresh-postgres --redis-mode fresh --non-interactive --postgres-version 18 --redis-version 8.2 --pgbouncer-mode fresh --release-tarball WORK/redgres_1.3.0_linux_amd64.tar.gz'
check 'and the rest is said' all 'printed "does not know --terminal and --system-update"' '[[ "$(cat "${R}/started/verbose")" == 1 ]]'
new_server old-installer-stops
echo 1 >"${R}/installer-ends"
printf 'state=incomplete\nstage=redis\n' >"${R}/installer-record"
install --yes --version 1.3.0
check 'when it stops, a command that still works takes the place of its own' all '[[ "${rc}" -eq 1 ]]' 'printed "instead of the one above"' 'printed "| sudo bash -s -- --yes --version 1.3.0"'
new_server too-old
install --yes v=1.2.3
check 'the full installation of an older release is refused' all '[[ "${rc}" -eq 1 ]]' unchanged not_started 'printed "--app-only"' 'printed "1.3.0"'

# --- an installation that was stopped ---
new_server continue
journal state=incomplete release=1.4.0 stage=postgres postgres_version=17
install --yes
check 'it goes on with the release it began with' all '[[ "${rc}" -eq 0 ]]' unchanged \
  'printed "Continuing the installation of Redgres 1.4.0 that stopped at PostgreSQL."' \
  'started_with "--yes --release-tarball WORK/redgres_1.4.0_linux_amd64.tar.gz"' '[[ -z "$(grep api.github.com "${R}/calls")" ]]'
new_server continue-installed
installed 1.4.0
connected
journal state=incomplete release=1.4.0 stage=application
mkdir -p "${R}/etc/postgresql/18/main"
: >"${R}/etc/postgresql/18/main/postgresql.conf"
install --yes
check 'also when most of it is there' all '[[ "${rc}" -eq 0 ]]' 'printed "that stopped at the application."' 'started_with "--yes --release-tarball WORK/redgres_1.4.0_linux_amd64.tar.gz"'
new_server continue-updated
installed 1.5.0
connected
journal state=incomplete release=1.4.0 stage=application
install --yes
check 'a newer release that was put there since stays, and brings the rest' all '[[ "${rc}" -eq 0 ]]' \
  'printed "Continuing the installation of Redgres 1.5.0 that stopped at the application."' 'started_with "--yes --release-tarball WORK/redgres_1.5.0_linux_amd64.tar.gz"'
new_server continue-alone
installed 1.5.0
journal state=incomplete release=1.4.0 stage=redis
install --yes
check 'also one that was put there alone, and waits for its databases' all '[[ "${rc}" -eq 0 ]]' \
  'printed "Continuing the installation of Redgres 1.5.0"' 'started_with "--yes --release-tarball WORK/redgres_1.5.0_linux_amd64.tar.gz"'
new_server continue-old
journal state=incomplete mode=fresh-postgres postgres_version=17 redis_mode=fresh redis_version=8.8 pgbouncer_mode=disabled stage=packages
install --yes
check 'one from before the release was written down goes on with 1.3.0 and its answers' started_with \
  '--mode fresh-postgres --redis-mode fresh --non-interactive --postgres-version 17 --redis-version 8.8 --pgbouncer-mode disabled --release-tarball WORK/redgres_1.3.0_linux_amd64.tar.gz'
new_server continue-unnamed
journal state=incomplete release= stage=redis
install --yes
check 'a record that names no release: it does not guess' all '[[ "${rc}" -eq 1 ]]' unchanged not_started 'printed "does not say of what"' 'printed "it has --version."'
install --yes --version 1.4.0
check 'and goes on when it is named' started_with '--yes --release-tarball WORK/redgres_1.4.0_linux_amd64.tar.gz'
new_server continue-another
journal state=incomplete release=1.4.0 stage=redis
install --yes --version 1.4.1
check 'another release cannot begin in the middle' all '[[ "${rc}" -eq 1 ]]' unchanged not_started 'printed "uninstall.sh"'
new_server continue-unreleased
journal state=incomplete release=0.0.0-dev.8401892c stage=redis
install --yes
check 'unreleased code goes on with install-dev.sh' all '[[ "${rc}" -eq 1 ]]' unchanged not_started 'printed "install-dev.sh | sudo bash"'
for kind in link writable folder-writable; do
  new_server "journal-${kind}"
  journal state=incomplete release=1.4.0 'stage=redis'
  case "${kind}" in
    link) mv "${R}/var/lib/redgres-install/journal" "${R}/elsewhere" && ln -s "${R}/elsewhere" "${R}/var/lib/redgres-install/journal" ;;
    writable) chmod 666 "${R}/var/lib/redgres-install/journal" ;;
    folder-writable) chmod 777 "${R}/var/lib/redgres-install" ;;
  esac
  install --yes
  check "a record that others could write is not believed: ${kind}" all '[[ "${rc}" -eq 1 ]]' unchanged not_started 'printed "Somebody other than root"'
done
new_server journal-odd
journal state=incomplete release=1.4.0 "stage=$(printf '\033[31mx')"
install --yes
check 'an odd step in it is not printed' all '[[ "${rc}" -eq 0 ]]' 'printed "Continuing the installation of Redgres 1.4.0."'

# --- GitHub ---
newest_tag() { sed -n '/^redgres_newest_tag() {/,/^}/p' "${repo}/$1"; }
check 'both public scripts read the newest release in the same way' all '[[ -n "$(newest_tag install.sh)" ]]' '[[ "$(newest_tag install.sh)" == "$(newest_tag upgrade.sh)" ]]'
new_server limit
echo 403 >"${R}/api-answer"
install --yes
check 'the newest release needs no question to the API of GitHub, which has a limit' all '[[ "${rc}" -eq 0 ]]' 'started_with "--yes --release-tarball WORK/redgres_1.4.1_linux_amd64.tar.gz"' \
  '[[ -z "$(grep api.github.com "${R}/calls")" ]]'
new_server limit-everywhere
echo 403 >"${R}/answer"
install --yes
check 'the limit of GitHub: says so, and what needs no list' all '[[ "${rc}" -eq 1 ]]' unchanged 'printed "Wait an hour"' 'printed "-- --yes --version VERSION"'
for page in https://github.com/SSujitX/redgres/releases https://github.com/login https://evil.example/SSujitX/redgres/releases/tag/v9.9.9 \
  https://github.com/SSujitX/redgres/releases/tag/v1.4.1-rc1 'https://github.com/SSujitX/redgres/releases/tag/v1.4.1/../v9' ''; do
  new_server odd-page
  printf '%s' "${page}" >"${R}/web/latest"
  install --yes
  check "a page that names no release, so the list is asked: ${page:-nothing}" all '[[ "${rc}" -eq 0 ]]' 'started_with "--yes --release-tarball WORK/redgres_1.4.1_linux_amd64.tar.gz"' \
    'grep -q api.github.com "${R}/calls"'
done
new_server broken-api
echo 503 >"${R}/answer"
install --yes
check 'an error of GitHub is named' all '[[ "${rc}" -eq 1 ]]' unchanged 'printed "error 503"'
new_server offline
: >"${R}/no-network"
install --yes
check 'no network: says so' all '[[ "${rc}" -eq 1 ]]' unchanged 'printed "cannot be reached"' 'printed "name servers"'
new_server offline-named
: >"${R}/no-network"
install --yes --version 1.4.0
check 'no network for the download itself' all '[[ "${rc}" -eq 1 ]]' unchanged 'printed "curl error 6"'
new_server no-such-release
install --yes --version 1.99.0
check 'a version that does not exist' all '[[ "${rc}" -eq 1 ]]' unchanged 'printed "There is no Redgres 1.99.0 to download."'
new_server nothing-to-offer
cp "${work}/releases-none" "${R}/web/releases"
printf https://github.com/SSujitX/redgres/releases >"${R}/web/latest"
install --yes
check 'no release that can be installed' all '[[ "${rc}" -eq 1 ]]' unchanged 'printed "names no release"'
new_server not-json
echo '<html>a login page</html>' | tee "${R}/web/latest" >"${R}/web/releases"
install --yes
check 'an answer that is no list' all '[[ "${rc}" -eq 1 ]]' unchanged 'printed "names no release"'
from="${work}/web/github.com/SSujitX/redgres/releases/download/v1.4.1"
for kind in changed cut no-line two-lines other-name old-inside; do
  new_server "archive-${kind}"
  asset=redgres_1.4.1_linux_amd64.tar.gz
  cp "${from}/${asset}" "${from}/SHA256SUMS" "${R}/web/"
  case "${kind}" in
    changed) printf x >>"${R}/web/${asset}" ;;
    cut) truncate -s -100 "${R}/web/${asset}" ;;
    no-line) sed -i 's/_1.4.1_/_1.4.0_/' "${R}/web/SHA256SUMS" ;;
    two-lines) cat "${from}/SHA256SUMS" >>"${R}/web/SHA256SUMS" ;;
    other-name) sed -i 's/_1.4.1_/_1x4.1_/' "${R}/web/SHA256SUMS" ;;
    old-inside)
      cp "${from%/*}/v1.4.0/redgres_1.4.0_linux_amd64.tar.gz" "${R}/web/${asset}"
      (cd "${R}/web" && sha256sum "${asset}" >SHA256SUMS)
      ;;
  esac
  install --yes
  check "an archive that is not the one: ${kind}" all '[[ "${rc}" -eq 1 ]]' unchanged not_started
done
new_server many
cp "${work}/releases-many" "${R}/web/releases"
list="$(
  # shellcheck disable=SC1090
  source <(sed '/^{ redgres_main/d' "${R}/install.sh")
  redgres_read_releases <"${work}/releases-many"
)"
check 'only releases that can be installed, the newest first' test "$(cut -d' ' -f1 <<<"${list}" | tr '\n' ' ')" == '1.10.0 1.9.0 1.8.0 1.7.0 1.6.0 1.3.1 1.3.0 '
[[ "$(cat "${R}/wrong" 2>/dev/null)" == '' ]] || cat "${R}/wrong"

# --- nothing happens before the last line has arrived ---
for script in install.sh install-dev.sh upgrade.sh; do
  new_server "cut-${script%.sh}"
  remember
  sed -E "s#(^|[^A-Za-z0-9._}/])/(opt|etc|var|run)/#\1${R}/\2/#g" "${repo}/${script}" >"${R}/whole"
  size="$(stat -c %s "${R}/whole")"
  ran=''
  for back in $(seq 2 60) $(seq 80 37 1200) $(seq 2000 6007 "${size}"); do
    head -c "$((size - back))" "${R}/whole" | PATH="${work}/bin:${PATH}" setsid -w bash -s -- --yes --app-only >"${R}/out" 2>&1 || true
    [[ ! -s "${R}/calls" ]] && unchanged && ! grep -Eq 'Error|root|--' "${R}/out" || { ran="${ran} -${back}"; : >"${R}/calls"; }
  done
  check "${script}: a cut download runs nothing" test -z "${ran}"
  [[ -z "${ran}" ]] || echo "  ${ran}"
done
# In a folder of somebody else, a file called bash or main and a folder scripts change nothing.
for script in install.sh install-dev.sh upgrade.sh; do
  new_server "folder-of-somebody-${script%.sh}"
  mkdir -p "${R}/folder/scripts"
  : | tee "${R}/folder/bash" >"${R}/folder/main"
  # shellcheck disable=SC2016
  printf 'echo planted >"%s/planted"\n' "${R}" | tee "${R}/folder/scripts/install-summary.sh" >"${R}/folder/scripts/install-common.sh"
  (cd "${R}/folder" && PATH="${work}/bin:${PATH}" setsid -w bash -s -- --nonsense <"${repo}/${script}") >"${R}/out" 2>&1 || true
  check "${script}: takes nothing from the folder it runs in" test ! -e "${R}/planted"
done

# --- the application alone ---
new_server alone
sed -i '/^redgres_install_application() {/,/^}/c redgres_install_application() { ui_close; echo "alone $1 $3"; exit 1; }
  /^redgres_replace_application() {/,/^}/c redgres_replace_application() { ui_close; echo "replaced $1 $3"; exit 0; }' "${R}/install.sh"
cp "${R}/install.sh" "${work}/alone.sh"
mkdir -p "${R}/etc/postgresql/16/main"
: >"${R}/etc/postgresql/16/main/postgresql.conf"
install --app-only --yes
check '--app-only takes the newest release next to a PostgreSQL' all '[[ "${rc}" -eq 1 ]]' unchanged not_started 'printed "alone 1.4.1 stable"' \
  'printed "It needs a PostgreSQL 17, 18 or 19 and a Redis 8.2, 8.8 or 8.12 that you have."'
new_server alone-named fedora 41 ''
cp "${work}/alone.sh" "${R}/install.sh"
sed -i "s#${work}/alone/#${R}/#g" "${R}/install.sh"
install --app-only v=1.4.0
check 'with a version there is nothing to ask, also on another system' all 'printed "alone 1.4.0 stable"' unchanged
new_server alone-installed
cp "${work}/alone.sh" "${R}/install.sh"
sed -i "s#${work}/alone/#${R}/#g" "${R}/install.sh"
installed 1.3.0
install --app-only --yes
check 'an installed application needs --force' all '[[ "${rc}" -eq 1 ]]' unchanged 'printed "Redgres 1.3.0 is installed already"' 'printed "add --force"'
install --force --yes
check '--force replaces it through the transaction, and nothing else' all '[[ "${rc}" -eq 0 ]]' unchanged not_started 'printed "replaced 1.4.1 stable"'

# The installer of an older release would leave the units of the restores, and begin in the
# middle of one.
new_server alone-back
installed 1.5.1
cp -r "${work}/stage/installer" "${R}/opt/redgres/releases/1.5.1/"
fake_installer 1.5.1 >"${R}/opt/redgres/releases/1.5.1/installer/install.sh"
mkdir "${R}/opt/redgres/releases/1.5.1/installer/systemd"
: >"${R}/opt/redgres/releases/1.5.1/installer/systemd/redgres-restore.service"
install --app-only --force --yes --version 1.4.0
check 'to a release from before the restores leads the installer of the one that is there' all '[[ "${rc}" -eq 0 ]]' \
  'printed "the installer of Redgres 1.5.1"' 'started_with "update --non-interactive --release WORK/redgres_1.4.0_linux_amd64.tar.gz"'
install --app-only --force --yes --version 1.5.0
check 'to one that has them leads its own' printed 'the installer of Redgres 1.5.0'
new_server alone-forward
installed 1.4.0
cp -r "${work}/stage/installer" "${R}/opt/redgres/releases/1.4.0/"
install --app-only --force --yes --version 1.5.0
check 'and so it is on the way forward' printed 'the installer of Redgres 1.5.0'

# The real installation of the application, on a server where uninstall.sh --app-only left the
# databases and the settings, or on one that has its own.
install_application() {
  local extract="${R}/work/extract"
  rm -rf "${R}/work" "${R}/etc/systemd/system"
  mkdir -p "${extract}/installer" "${R}/etc/systemd/system" "${R}/pg"
  cp -r "${repo}/deploy/lib" "${repo}/deploy/systemd" "${repo}/deploy/install.sh" "${extract}/installer/"
  sed -i -E "s#(^|[^A-Za-z0-9._}/])/(opt|etc|var|run)/#\1${R}/\2/#g" "${extract}/installer/lib/"*.sh
  echo 'redgres_ensure_restore_account() { :; }' >>"${extract}/installer/lib/backup_units.sh"
  printf '#!/bin/sh\necho usage: redgres [serve, backup run, backup due, backup copies, backup restore-job] >&2\nexit 2\n' >"${extract}/redgres"
  chmod +x "${extract}/redgres"
  echo 1.5.0 >"${extract}/VERSION"
  : >"${R}/calls"
  rc=0
  # shellcheck disable=SC2016 # for the other bash
  PATH="${work}/bin:${PATH}" REDGRES_POSTGRES_BIN_ROOT="${R}/pg" setsid -w bash -c 'eval "$(sed \$d "${R}/install.sh")"
    for step in find_address ensure_app_identity public_adopt_legacy_vault_secret write_app_unit install_bootstrap_firewall chown_app_state wait_for_healthz print_install_summary; do
      eval "redgres_${step}() { :; }"
    done
    WORKDIR="${R}/work"; redgres_install_application 1.5.0 archive stable' </dev/null >"${R}/out" 2>&1 || rc=$?
}
units_of_backups() { (cd "${R}/etc/systemd/system" && printf '%s ' redgres-*); }
new_server alone-again
mkdir -p "${R}/etc/redgres"
connected
: >"${R}/etc/redgres/redis-compose.yml"
install_application
check 'the application alone, back next to the databases it had: the backups go on' all '[[ "${rc}" -eq 0 ]]' \
  '[[ "$(units_of_backups)" == "redgres-backup-due.service redgres-backup.path redgres-backup.service redgres-backup.timer redgres-copies.service redgres-copies.socket redgres-restore.path redgres-restore.service " ]]' \
  'grep -qx "systemctl start redgres-backup.timer" "${R}/calls"' 'grep -qx "systemctl start redgres-restore.path" "${R}/calls"' 'grep -q "^systemctl .*redgres-copies.socket" "${R}/calls"' 'not_printed "Not everything"'
check 'and the console knows where they are' all 'grep -qx "REDGRES_BACKUP_CATALOG=.*/var/lib/redgres/backups" "${R}/etc/redgres/redgres.env"' \
  'grep -qx "systemctl try-restart redgres.service" "${R}/calls"'
check 'the release keeps its installer, for a way back and for the update from the console' \
  test -f "${R}/opt/redgres/current/installer/install.sh" -a -f "${R}/opt/redgres/current/installer/systemd/redgres-restore.service"
: >"${R}/starts-nothing"
install_application
check 'what could not be set up is said, with the way to try it again' all '[[ "${rc}" -eq 0 ]]' 'printed "Not everything of the console was set up: backups,"' 'printed "with --force"'
new_server alone-own-databases
mkdir -p "${R}/etc/redgres"
connected
install_application
check 'next to databases of its owner it makes no backups, and is silent about them' all '[[ "${rc}" -eq 0 ]]' '[[ "$(units_of_backups)" == "redgres-* " ]]' 'not_printed backup'

new_server alone-settings
mkdir -p "${R}/etc/redgres"
# The settings that the application alone gets, with what somebody would type at a question.
settings() { # YES TYPED [ADDRESS]
  rm -f "${R}/etc/redgres/redgres.env"
  printf '%s\n' "$2" >"${R}/typed"
  # shellcheck disable=SC2016 # for the other bash
  env -u SSH_CONNECTION -u SSH_CLIENT PATH="${work}/bin:${PATH}" REDGRES_BOOTSTRAP_ALLOW_TTY="${R}/typed" REDGRES_BOOTSTRAP_PROC_ENVIRON='' \
    REDGRES_BOOTSTRAP_WHO_LINE='' REDGRES_BOOTSTRAP_ALLOW_FROM="${3:-}" setsid -w bash -c 'eval "$(sed \$d "${R}/install.sh")"; YES="$1"; redgres_find_address; redgres_write_app_settings' - "$1" >"${R}/out" 2>&1
}
allowed() { grep -qx "REDGRES_BOOTSTRAP_ALLOW_FROM=$1" "${R}/etc/redgres/redgres.env"; }
settings 0 203.0.113.50
check 'the application alone asks for an address that it cannot see' allowed 203.0.113.50
settings 1 203.0.113.50
check 'with --yes it asks nothing, and port 8989 lets nobody in' allowed 127.0.0.1
settings 1 '' 198.51.100.20
check 'unless the address is known' allowed 198.51.100.20

# --- install-dev.sh ---
export dev_archive="--release-tarball WORK/redgres_0.0.0-dev.${newest:0:8}_linux_amd64.tar.gz"
check 'Go and Bun are the versions of the repository' all '[[ "$(sed -n "s/^go //p" "${repo}/go.mod")" == "${go_version}" ]]' \
  '[[ "$(sed -n "s/.*\"packageManager\": \"bun@\([^\"]*\)\".*/bun-linux-x64-\1.tgz/p" "${repo}/web/package.json")" == "${bun_archive}" ]]' \
  '[[ "$(grep -Ec "^[0-9a-f]{64}  bun-linux-x64-[0-9.]+[.]tgz$" "${repo}/scripts/bun.sha256")" -eq 1 ]]' \
  '[[ "$(wc -l <"${repo}/scripts/bun.sha256")" -eq 1 ]]' \
  '[[ "$(sed "s/^[0-9a-f]\{64\}  bun-darwin-aarch64/bun-linux-x64/" "${repo}/scripts/bun-mac.sha256")" == "${bun_archive}" ]]' \
  '[[ "$(grep -Ec "^(GO|NODE)_SHA256=[0-9a-f]{64}$" "${repo}/install-dev.sh")" -eq 2 ]]'
new_server dev-help
: >"${R}/no-root"
install_dev --help
for option in --commit --yes --postgres --redis --pgbouncer --terminal --system-update --verbose --app-only upgrade.sh; do
  check "install-dev.sh --help names ${option}" printed "${option}"
done
check 'install-dev.sh --help fits, changes nothing, and has no --version' all '[[ "${rc}" -eq 0 ]]' unchanged 'not_printed "--version"' \
  '[[ "$(grep -v "curl -fsSL" "${R}/out" | wc -L)" -le 80 ]]'
for words in '--version 1.4.0' 'v=1.4.0' '--commit' '--commit 8401892c' '--commit master' "--commit ${newest}/.."; do
  new_server "dev-option-${words//[^a-z0-9]/-}"
  # shellcheck disable=SC2086
  install_dev --yes ${words}
  check "install-dev.sh: '${words:0:24}' stops before anything" all '[[ "${rc}" -eq 1 ]]' unchanged not_started '[[ ! -s "${R}/calls" ]]'
done
new_server dev-no-terminal
install_dev
check 'install-dev.sh without a terminal: it names --yes, and changes nothing' all '[[ "${rc}" -eq 1 ]]' unchanged not_started 'printed "install-dev.sh | sudo bash -s -- --yes"' '[[ ! -s "${R}/calls" ]]'
new_server dev-fedora fedora 41 ''
install_dev --yes
check 'install-dev.sh refuses the same systems' all '[[ "${rc}" -eq 1 ]]' unchanged 'printed "Some fedora"'
new_server dev-has-postgres
mkdir -p "${R}/etc/postgresql/16/main"
: >"${R}/etc/postgresql/16/main/postgresql.conf"
install_dev --yes
check 'install-dev.sh leaves a PostgreSQL alone, too' all '[[ "${rc}" -eq 1 ]]' unchanged 'printed "install-dev.sh | sudo bash -s -- --app-only"' '[[ ! -s "${R}/calls" ]]'

new_server dev-yes
printf 'nameserver 127.0.0.53\nsearch example.org\n' >"${R}/etc/resolv.conf"
mkdir -p "${R}/run/systemd/resolve"
printf 'nameserver 192.0.2.53\nnameserver 2001:db8::53\n' >"${R}/run/systemd/resolve/resolv.conf"
echo 1.3 >"${R}/build-slow"
install_dev --yes --postgres 17 --terminal no
check 'install-dev.sh --yes builds the newest commit and hands it to its installer' all '[[ "${rc}" -eq 0 ]]' unchanged \
  'started_with "--yes --terminal no --postgres-version 17 ${dev_archive}"' '[[ -e "${R}/started/checked" && ! -s "${R}/started/writable" ]]'
check 'the way back in names the commit' test "$(cat "${R}/started/again")" == \
  "curl -fsSL ${raw}/install-dev.sh | sudo bash -s -- --yes --commit ${newest} --postgres 17 --terminal no"
check 'it fetches that commit, and the tools from their makers' test "$(grep '^curl' "${R}/calls" | cut -d' ' -f2 | tail -n +2)" == \
  "https://codeload.github.com/SSujitX/redgres/tar.gz/${newest}
https://go.dev/dl/go${go_version}.linux-amd64.tar.gz
https://${bun_address}"
check 'without a screen each step is a line' all 'printed "Building: the web pages"' 'printed "This is code that no release has yet."' '! grep -q $'"'\\033'"' "${R}/out"'
for property in DynamicUser=yes PrivateTmp=yes NoNewPrivileges=yes 'CapabilityBoundingSet= ' ProtectSystem=strict ProtectHome=yes IPAddressDeny=localhost IPAddressDeny=172.16.0.0/12 IPAddressDeny=fc00::/7 IPAddressDeny=203.0.113.10 IPAddressDeny=168.63.129.16 \
  IPAddressAllow=192.0.2.53 IPAddressAllow=2001:db8::53 'RestrictAddressFamilies=AF_INET AF_INET6 AF_NETLINK' SystemCallArchitectures=native KillSignal=SIGKILL; do
  check "the build has no rights: ${property}" grep -Fq -- "-p ${property}" "${R}/unit"
done
check 'the build has its own home, only the tools that came along, and can read its folder' all \
  'grep -qx "HOME=${R}/var/tmp/home" "${R}/build-env"' 'grep -qx "GOTOOLCHAIN=local" "${R}/build-env"' '! grep -q "SUDO_USER" "${R}/build-env"' \
  'grep -qx "${R}/var/tmp/source" "${R}/build-env"' '[[ "$(cat "${R}/build-folder")" == "644 755 " ]]'
check 'it does not reach the address of the server that answers for its names' all '! grep -q "Allow=127" "${R}/unit"' '[[ "$(cat "${R}/build-names")" == "nameserver 192.0.2.53
nameserver 2001:db8::53" ]]'
new_server dev-older
printf 'nameserver %s\n' 169.254.169.254 127.0.0.1 127.1 ::1 203.0.113.10 fe80::1%eth0 FE80::1 168.63.129.16 100.100.100.100 fd7a:115c:a1e0::53 FD7A:115C:A1E0:0:0:0:0:53 ::ffff:169.254.169.254 2852039166 2001:db8:dead::1 >"${R}/etc/resolv.conf"
install_dev --yes --commit "${older}"
check 'a name server that is this server, or that of a cloud, is not opened: the build asks others' all \
  '[[ "$(grep -o "IPAddressAllow=[^ ]*" "${R}/unit" | tr "\n" " ")" == "IPAddressAllow=1.1.1.1 IPAddressAllow=8.8.8.8 " ]]' \
  '[[ "$(cat "${R}/build-names")" == "nameserver 1.1.1.1
nameserver 8.8.8.8" ]]'
check '--commit takes another commit of master' started_with "--yes --release-tarball WORK/redgres_0.0.0-dev.${older:0:8}_linux_amd64.tar.gz"
check 'a commit from before Bun gets Node' all 'grep -qx "curl https://nodejs.org/dist/v${node_version}/node-v${node_version}-linux-x64.tar.gz" "${R}/calls"' \
  '! grep -q "@oven" "${R}/calls"' 'printed "Node ${node_version}"'

new_server dev-stranger
install_dev --yes --commit "${stranger}"
check 'a commit that is not part of master is refused' all '[[ "${rc}" -eq 1 ]]' unchanged not_started 'printed "is not part of master"' '! grep -q codeload "${R}/calls"'
new_server dev-unknown
install_dev --yes --commit "${older//1/2}"
check 'a commit that GitHub does not know' all '[[ "${rc}" -eq 1 ]]' unchanged 'printed "GitHub has no commit"'
new_server dev-other-answer
cp "${work}/web/api.github.com/repos/SSujitX/redgres/compare/master...master?per_page=1&page=2" "${R}/web/${older}...master?per_page=1&page=2"
install_dev --yes --commit "${older}"
check 'an answer about another commit is not believed' all '[[ "${rc}" -eq 1 ]]' unchanged not_started 'printed "did not say which commit"'
new_server dev-not-json
echo '<html>a login page</html>' >"${R}/web/master...master?per_page=1&page=2"
install_dev --yes
check 'nor one that is none' all '[[ "${rc}" -eq 1 ]]' unchanged not_started 'printed "did not say which commit"'
new_server dev-limit
echo 429 >"${R}/answer"
install_dev --yes
check 'install-dev.sh: the limit of GitHub' all '[[ "${rc}" -eq 1 ]]' unchanged 'printed "Wait an hour"'

for what in MEMORY DISK; do
  new_server "dev-little-${what}"
  sed -i "s/^BUILD_${what}=.*/BUILD_${what}=99000000/" "${R}/install-dev.sh"
  install_dev --yes
  check "not enough for the build: ${what,,}" all '[[ "${rc}" -eq 1 ]]' unchanged "printed 'The build needs 99000.0 GB of free ${what,,}'" '[[ ! -s "${R}/calls" ]]'
  [[ "${what}" != MEMORY ]] || check 'the swap that it asks for is there after a restart, too' printed '/swapfile none swap sw 0 0'
done
new_server dev-noexec
echo rw,nosuid,noexec,relatime >"${R}/mount-options"
install_dev --yes
check 'a server that starts no programs in /var/tmp' all '[[ "${rc}" -eq 1 ]]' unchanged 'printed noexec' '[[ ! -s "${R}/calls" ]]'
new_server dev-old-processor
printf 'flags\t\t: fpu sse sse2 sse4_1 sse4_2x\n' >"${R}/cpuinfo"
sed -i "s#/proc/cpuinfo#${R}/cpuinfo#" "${R}/install-dev.sh"
install_dev --yes
check 'a processor that Bun does not run on: it says so before the large downloads' all '[[ "${rc}" -eq 1 ]]' unchanged not_started 'printed "needs a processor with SSE4.2"' \
  'printed "  curl -fsSL ${raw}/install.sh | sudo bash"' '! grep -q "go.dev\|@oven" "${R}/calls"'
install_dev --yes --commit "${older}"
check 'a commit from before Bun is still built there' all '[[ "${rc}" -eq 0 ]]' '[[ -e "${R}/started/checked" ]]'
for tool in go registry nodejs; do
  new_server "dev-changed-${tool}"
  file="$(find "${work}/web/${tool}."* -name '*gz')"
  cp "${file}" "${R}/web/"
  printf x >>"${R}/web/${file##*/}"
  if [[ "${tool}" == nodejs ]]; then install_dev --yes --commit "${older}"; else install_dev --yes; fi
  check "a changed download of ${tool} is not used" all '[[ "${rc}" -eq 1 ]]' unchanged not_started 'printed "is not the expected one"' '[[ ! -e "${R}/unit" ]]'
done
new_server dev-build-fails
: >"${R}/build-fails"
install_dev --yes
check 'a build that fails: its last lines, and nothing stays' all '[[ "${rc}" -eq 1 ]]' unchanged not_started 'printed "it ended with 7"' 'printed "error: no space left"' \
  'printed "line 20"' 'not_printed "line 19"'
new_server dev-other-source
mkdir -p "${R}/x/redgres-${older}"
tar -C "${R}/x" -czf "${R}/web/${newest}" "redgres-${older}"
install_dev --yes
check 'the source of another commit is not built' all '[[ "${rc}" -eq 1 ]]' unchanged not_started 'printed "The source is not that of commit ${newest:0:8}."' '[[ ! -e "${R}/unit" ]]'
for line in '' "${bun_archive}" "${bun_sum}" "${bun_sum}  ../../x/-/${bun_archive}" "${bun_sum}  bun-linux-x64-latest.tgz"; do
  new_server "dev-which-bun-${#line}"
  mkdir "${R}/x"
  tar -C "${R}/x" -xzf "${work}/web/codeload.github.com/SSujitX/redgres/tar.gz/${newest}"
  printf '%s\n' "${line}" >"${R}/x/redgres-${newest}/scripts/bun.sha256"
  tar -C "${R}/x" -czf "${R}/web/${newest}" "redgres-${newest}"
  install_dev --yes
  check "a commit that does not say which Bun it needs is not built: '${line/"${bun_sum}"/SUM}'" all '[[ "${rc}" -eq 1 ]]' unchanged not_started 'printed "does not say which Bun builds it"' \
    '! grep -q "@oven" "${R}/calls"' '[[ ! -e "${R}/unit" ]]'
done
for kind in changed link device setuid version no-sum two-sums other-name nothing; do
  # Only root unpacks such a bit.
  [[ "${kind}" != setuid || "${EUID}" -eq 0 ]] || continue
  new_server "dev-brings-${kind}"
  brings="${R}/build-brings"
  asset="redgres_0.0.0-dev.${newest:0:8}_linux_amd64.tar.gz"
  mkdir -p "${brings}/x"
  tar -C "${brings}/x" -xzf "${work}/web/github.com/SSujitX/redgres/releases/download/v0.0.0-dev.${newest:0:8}/${asset}"
  case "${kind}" in
    link) ln -s /etc/passwd "${brings}/x/installer/lib/more" ;;
    device) mkfifo "${brings}/x/installer/lib/more" ;;
    setuid) chmod 4755 "${brings}/x/redgres" ;;
    version) echo 1.4.1 >"${brings}/x/VERSION" ;;
  esac
  tar -C "${brings}/x" -czf "${brings}/${asset}" redgres VERSION installer
  (cd "${brings}" && sha256sum "${asset}" >SHA256SUMS)
  case "${kind}" in
    changed) printf x >>"${brings}/${asset}" ;;
    no-sum) : >"${brings}/SHA256SUMS" ;;
    two-sums) (cd "${brings}" && sha256sum "${asset}" "${asset}" >SHA256SUMS) ;;
    other-name) sed -i 's/redgres_/redgrex_/' "${brings}/SHA256SUMS" ;;
    nothing) : | tee "${brings}/SHA256SUMS" >"${brings}/${asset}" ;;
  esac
  install_dev --yes
  check "what the build brings is not believed: ${kind}" all '[[ "${rc}" -eq 1 ]]' unchanged not_started 'printed "othing was changed"' '[[ -e "${R}/unit" ]]'
done

new_server dev-continue
journal state=incomplete "release=0.0.0-dev.${newest:0:8}" stage=redis
install_dev --yes
check 'a stopped installation of unreleased code goes on with its commit' all '[[ "${rc}" -eq 0 ]]' unchanged \
  'printed "Continuing the installation of Redgres 0.0.0-dev.${newest:0:8} that stopped at Redis."' 'started_with "--yes ${dev_archive}"' "printed_again '--commit ${newest}'"
new_server dev-continue-unnamed
journal state=incomplete release= stage=redis
install_dev --yes
check 'install-dev.sh does not guess the commit either' all '[[ "${rc}" -eq 1 ]]' unchanged not_started 'printed "it has --commit."' '[[ ! -s "${R}/calls" ]]'
install_dev --yes --commit "${newest}"
check 'and goes on when it is named, which its command does' started_with "--yes ${dev_archive}"
new_server dev-continue-another
journal state=incomplete "release=0.0.0-dev.${newest:0:8}" stage=redis
install_dev --yes --commit "${older}"
check 'another commit cannot begin in the middle' all '[[ "${rc}" -eq 1 ]]' unchanged not_started 'printed "uninstall.sh"' '[[ ! -s "${R}/calls" ]]'
new_server dev-continue-release
journal state=incomplete release=1.4.0 stage=redis
install_dev --yes
check 'a stopped release goes on with install.sh' all '[[ "${rc}" -eq 1 ]]' unchanged not_started 'printed "An installation of Redgres 1.4.0 was stopped here."' 'printed "/install.sh | sudo bash"' '[[ ! -s "${R}/calls" ]]'

new_server dev-installed
installed 1.4.0
connected
journal state=complete release=1.4.0
install_dev --yes
check 'an installed Redgres moves to the commit through the update, and keeps the rest' all '[[ "${rc}" -eq 0 ]]' unchanged \
  'started_with "update --non-interactive --release WORK/redgres_0.0.0-dev.${newest:0:8}_linux_amd64.tar.gz"' '[[ "$(cat "${R}/started/repair")" == 1 ]]' 'printed "1.4.0, which it replaces"'
echo 1 >"${R}/installer-ends"
rm -r "${R}/started"
install_dev --yes --app-only
check 'also the application alone, and a failed update is said' all '[[ "${rc}" -eq 1 ]]' unchanged 'started_with "update --non-interactive --release WORK/redgres_0.0.0-dev.${newest:0:8}_linux_amd64.tar.gz"' \
  'printed "the version from before is still there"'
new_server dev-same
installed "0.0.0-dev.${newest:0:8}"
connected
install_dev --yes
check 'the commit that is installed is not built again' all '[[ "${rc}" -eq 1 ]]' unchanged not_started 'printed "is installed already"' 'printed "add --force"' '[[ ! -e "${R}/unit" ]]'
install_dev --yes --force
check 'unless --force is there' all '[[ "${rc}" -eq 0 ]]' 'started_with "update --non-interactive --release WORK/redgres_0.0.0-dev.${newest:0:8}_linux_amd64.tar.gz"'
new_server dev-alone fedora 41 ''
sed -i '/^redgres_install_application() {/,/^}/c redgres_install_application() { ui_close; echo "alone $1 $3"; exit 0; }' "${R}/install-dev.sh"
install_dev --app-only --yes
check 'install-dev.sh --app-only: the application alone, also on another system' all '[[ "${rc}" -eq 0 ]]' unchanged not_started 'printed "alone 0.0.0-dev.${newest:0:8} dev"' 'printed "Redgres, unreleased, the application alone on"'

wait "${terminal}" || failures=$((failures + 1))
cat "${work}/terminal.out"
printf 'one_command_failures=%s\n' "${failures}"
[[ "${failures}" -eq 0 ]]
