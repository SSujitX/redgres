#!/usr/bin/env bash
# The public install.sh from its first question to the start of the installer (ADR-022).
# Runs the whole real script through a pipe, as curl | bash does, with every path below a
# temporary root, a curl that serves files of this test, and an installer that only writes
# down how it was started. terminal.py types and looks at the screen. Needs python3.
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
# Serves ${work}/web/ADDRESS. ${R}/answer: a status for everything; ${R}/no-network: none.
url="${!#}" out='' headers='' format=''
echo "curl ${url}" >>"${R}/calls"
[[ " $* " == *" --proto =https "* && "${url}" == https://* ]] || { echo "not only https: $*" >>"${R}/wrong"; exit 1; }
while (($# > 0)); do
  case "$1" in -o) out="$2" ;; -D) headers="$2" ;; -w) format="$2" ;; esac
  shift
done
status=200 file="${work}/web/${url#https://}"
[[ ! -e "${R}/web/${url##*/}" ]] || file="${R}/web/${url##*/}"
[[ -f "${file}" ]] || status=404
[[ ! -e "${R}/answer" ]] || status="$(cat "${R}/answer")"
[[ ! -e "${R}/no-network" ]] || { [[ -z "${format}" ]] || printf '\n000'; exit 6; }
if [[ "${status}" != 200 ]]; then
  [[ -z "${headers}" ]] || printf 'HTTP/2 %s\r\n\r\n' "${status}" >"${headers}"
  [[ -z "${format}" ]] || printf '\n%s' "${status}"
  exit 22
fi
size="$(stat -c %s "${file}")"
# GitHub sends every download to another address first.
[[ -z "${headers}" ]] || printf 'HTTP/2 302\r\ncontent-length: 0\r\n\r\nHTTP/2 200\r\nContent-Length: %s\r\n\r\n' "${size}" >"${headers}"
if [[ -z "${out}" ]]; then
  cat "${file}"
elif [[ -e "${R}/slow" && "${file}" == *.tar.gz ]]; then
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
chmod +x "${work}/bin/"*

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
(cd "${tarball%/*}" && sha256sum -c --quiet SHA256SUMS) && : >"${R}/started/checked"
stty -a </dev/tty 2>/dev/null | grep -o -- '-\?echo ' >"${R}/started/echo"
if [[ -e "${R}/installer-asks" ]]; then
  read -rsn1 _ </dev/tty
fi
[[ ! -e "${R}/installer-record" ]] || { mkdir -p -m 700 "${R}/var/lib/redgres-install"; cp "${R}/installer-record" "${R}/var/lib/redgres-install/journal"; }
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
  # What an odd umask of the builder would leave.
  chmod 777 "${stage}/redgres" "${stage}/installer/lib" "${stage}/installer/install.sh"
  tar -C "${stage}" -czf "${to}/${file}" redgres VERSION installer
  (cd "${to}" && sha256sum "${file}" >SHA256SUMS)
}
for version in 1.3.0 1.4.0 1.4.1; do make_release "${version}"; done
mkdir -p "${work}/web/api.github.com/repos/SSujitX/redgres"
releases="${work}/web/api.github.com/repos/SSujitX/redgres/releases"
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

# --- a server ---
new_server() { # NAME [ID VERSION_ID CODENAME]
  R="${work}/$1"
  export R
  mkdir -p "${R}"/{opt,etc/systemd/system,var/lib,run/systemd/system,web}
  printf 'ID=%s\nVERSION_ID="%s"\nVERSION_CODENAME=%s\nPRETTY_NAME="Some %s"\n' "${2:-ubuntu}" "${3:-24.04}" "${4-noble}" "${2:-ubuntu}" >"${R}/etc/os-release"
  : >"${R}/calls"
  prepare
}
# Everything the script touches is below R; the test may run without root.
prepare() {
  sed -E -e "s#(^|[^A-Za-z0-9._}/])/(opt|etc|var|run)/#\1${R}/\2/#g" \
    -e 's# -o root -g root# #' \
    -e 's#\[\[ "\$\{EUID\}" -eq 0 \]\] \|\| die#[[ ! -e "${R}/no-root" ]] || die#' \
    -e 's#/dev/tcp/127.0.0.1/5432#/dev/tcp/127.0.0.1/$(cat "${R}/postgres-port" 2>/dev/null || echo 1)#' \
    "${repo}/install.sh" >"${R}/install.sh"
}
remember() { (cd "${R}" && find opt etc var run | LC_ALL=C sort) >"${R}/before"; }
# curl | sudo bash without any terminal, as from cron.
install() {
  remember
  rc=0
  # shellcheck disable=SC2016
  PATH="${work}/bin:${PATH}" SUDO_USER="${SUDO_USER-somebody}" setsid -w bash -c 'cat "${R}/install.sh" | bash -s -- "$@"' - "$@" </dev/null >"${R}/out" 2>&1 || rc=$?
  # Paths and commands as on a real server.
  sed -i "s#${R}/#/#g" "${R}/out"
  [[ ! -d "${R}/started" ]] || sed -i "s#${R}/#/#g" "${R}/started/again"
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
from terminal import CTRL_C, DOWN, ENTER, UP, Terminal

work = os.environ["work"]
failed = 0

def server(name, **files):
    """A new server; R is its root."""
    root = f"{work}/{name}"
    subprocess.run(["cp", "-a", f"{work}/screen", root], check=True)
    script = open(f"{root}/install.sh").read().replace(f"{work}/screen/", f"{root}/")
    open(f"{root}/install.sh", "w").write(script)
    for path, text in files.items():
        open(f"{root}/{path.replace('_', '-')}", "w").write(text)
    return root

def start(root, options="", cols=80, rows=30, **env):
    environment = {"PATH": f"{work}/bin:{os.environ['PATH']}", "SUDO_USER": "somebody", "R": root, **env}
    # What the person sees and has afterwards.
    after = 'printf "\\nended with %s,%s\\n" "${PIPESTATUS[1]}" "$(stty -a | grep -o -- "-\\?echo ")"'
    return Terminal(["bash", "-c", f'cat "$R/install.sh" | bash -s -- {options}; {after}'], cols=cols, rows=rows, env=environment)

def left(root):
    return subprocess.run(["find", f"{root}/opt", f"{root}/var", f"{root}/etc/redgres"], capture_output=True, text=True).stdout.split()

def started(root, name="args"):
    try:
        return open(f"{root}/started/{name}").read()
    except FileNotFoundError:
        return None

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
    is_(lines, ["", "  Redgres                                       Ubuntu 24.04", "", "  Redgres", "  › 1.4.1   newest, 1 Dec 2026", "    1.4.0   8 Nov 2026", "    1.3.0   15 Oct 2026"])
    assert not t.cursor, "the cursor shows in the list"
    t.type(ENTER)
    is_(t.finish(), 0)
    text = t.text()
    assert "\n  Redgres           1.4.1\n  Download          " in text, text
    assert re.search(r"Download          \d\.\d MB, checked\nthe installer of Redgres 1\.4\.1", text), text
    seen = [int(n) for n in re.findall(r"(\d+)%", t.raw)]
    is_(seen, sorted(set(seen)))
    assert len([n for n in seen if 0 < n < 100]) >= 3, seen
    assert t.cursor and "ended with 0,echo" in text, text
    is_(started(root), "--release-tarball WORK/redgres_1.4.1_linux_amd64.tar.gz")
    is_(started(root, "echo"), "echo \n")
    is_(started(root, "again"), "curl -fsSL https://raw.githubusercontent.com/SSujitX/redgres/master/install.sh | sudo bash")
    is_(left(root), [f"{root}/opt", f"{root}/var", f"{root}/var/lib"])

for keys, version in ((DOWN + ENTER, "1.4.0"), (UP + ENTER, "1.3.0"), (DOWN + DOWN + DOWN + ENTER, "1.4.1"), ("2", "1.4.0"), ("j" + ENTER, "1.4.0"), ("9x \x1b" + ENTER, "1.4.1")):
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

@test("many releases: six at most")
def _():
    root = server("many-shown")
    subprocess.run(["cp", f"{work}/releases-many", f"{root}/web/releases"], check=True)
    t = start(root)
    t.wait("1.3.1")
    is_(re.findall(r"\d+\.\d+\.\d+", t.text()), ["1.10.0", "1.9.0", "1.8.0", "1.7.0", "1.6.0", "1.3.1"])
    t.type(CTRL_C)
    t.finish()

@test("one release: no question")
def _():
    root = server("one")
    subprocess.run(["cp", f"{work}/releases-one", f"{root}/web/releases"], check=True)
    t = start(root)
    is_(t.finish(), 0)
    assert "\n  Redgres           1.3.0\n" in t.text(), t.text()
    is_(started(root), "--mode fresh-postgres --redis-mode fresh --release-tarball WORK/redgres_1.3.0_linux_amd64.tar.gz")

@test("--yes on a terminal asks nothing and looks the same")
def _():
    root = server("yes-shown")
    t = start(root, "--yes")
    is_(t.finish(), 0)
    assert "\n  Redgres           1.4.1\n  Download          " in t.text(), t.text()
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
                assert len(left(root)) > 3, "there is no folder to remove"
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
            while left(root) != [f"{root}/opt", f"{root}/var", f"{root}/var/lib"] and time.monotonic() < end:
                time.sleep(0.1)
            is_(left(root), [f"{root}/opt", f"{root}/var", f"{root}/var/lib"])
            if where == "download":
                try:
                    os.kill(int(open(f"{root}/downloading").read()), 0)
                    raise AssertionError("the download still runs")
                except ProcessLookupError:
                    pass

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
    t.type(ENTER)
    t.finish()
    assert "ended with 0" in t.text(), t.text()
    t = start(server("plain", slow="0.1"), LC_ALL="C", NO_COLOR="1")
    t.wait("1.3.0")
    assert "  > 1.4.1   newest" in t.text(), t.text()
    t.type(ENTER)
    t.finish()
    assert not re.search(r"\x1b\[3\dm", t.raw), "a colour"
    assert t.raw.isascii(), "not only letters"
    t = start(server("dumb"), cols=130, TERM="dumb")
    t.finish()
    assert "There is no terminal to ask in" in t.text() and "ended with 1,echo" in t.text(), t.text()

# They mostly wait, so six at a time.
with concurrent.futures.ThreadPoolExecutor(6) as pool:
    for line in pool.map(run, tests):
        failed += line.startswith("not")
        print(line, flush=True)
sys.exit(1 if failed else 0)
PY
}
new_server screen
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
check '--help fits into 80 columns' test "$(grep -v 'curl -fsSL' "${R}/out" | wc -L)" -le 80
new_server unknown-option
install --yes --postgress 18
check 'an unknown option stops before anything, and names --help' all '[[ "${rc}" -eq 1 ]]' unchanged 'printed "does not know --postgress"' 'printed "-- --help"' '[[ ! -s "${R}/calls" ]]'
for words in '--postgres 16' '--postgres' '--redis 7' '--pgbouncer fresh' '--terminal on' '--system-update later' '--version 1.4' '--version' 'v=../../x' 'v=1.4.0;id' '--app-only --postgres 18'; do
  new_server "option-${words//[^a-z0-9]/-}"
  # shellcheck disable=SC2086
  install --yes ${words}
  check "'${words}' stops before anything" all '[[ "${rc}" -eq 1 ]]' unchanged not_started '[[ ! -s "${R}/calls" ]]'
done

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
time.sleep(20)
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
new_server continue-old
journal state=incomplete mode=fresh-postgres postgres_version=17 redis_mode=fresh redis_version=8.8 pgbouncer_mode=disabled stage=packages
install --yes
check 'one from before the release was written down goes on with 1.3.0 and its answers' started_with \
  '--mode fresh-postgres --redis-mode fresh --non-interactive --postgres-version 17 --redis-version 8.8 --pgbouncer-mode disabled --release-tarball WORK/redgres_1.3.0_linux_amd64.tar.gz'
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
new_server limit
echo 403 >"${R}/answer"
install --yes
check 'the limit of GitHub: says so, and what needs no list' all '[[ "${rc}" -eq 1 ]]' unchanged 'printed "Wait an hour"' 'printed "-- --yes --version 1.3.0"'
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
check 'a version that does not exist' all '[[ "${rc}" -eq 1 ]]' unchanged 'printed "GitHub has no Redgres 1.99.0."'
new_server nothing-to-offer
cp "${work}/releases-none" "${R}/web/releases"
install --yes
check 'no release that can be installed' all '[[ "${rc}" -eq 1 ]]' unchanged 'printed "names no release"'
new_server not-json
echo '<html>a login page</html>' >"${R}/web/releases"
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
for script in install.sh upgrade.sh; do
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
for script in install.sh upgrade.sh; do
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
check '--app-only takes the newest release next to a PostgreSQL' all '[[ "${rc}" -eq 1 ]]' unchanged not_started 'printed "alone 1.4.1 stable"'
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

wait "${terminal}" || failures=$((failures + 1))
cat "${work}/terminal.out"
printf 'one_command_failures=%s\n' "${failures}"
[[ "${failures}" -eq 0 ]]
