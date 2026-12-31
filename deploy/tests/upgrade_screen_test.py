#!/usr/bin/env python3
"""upgrade.sh in a terminal and through a pipe. Started by upgrade_screen_test.sh.

ARGS: FOLDER REPOSITORY [SCREENS] (where .html goes)
"""
import concurrent.futures
import hashlib
import os
import re
import subprocess
import sys
import time
import traceback

work, repo, screens = sys.argv[1], sys.argv[2], sys.argv[3] if len(sys.argv) > 3 else None
sys.path.insert(0, repo + "/deploy/tests")
from terminal import CTRL_C, Terminal  # noqa: E402

INSTALLER = """#!/bin/bash
# --release PATH is the last argument; REDGRES_UPDATE_REPAIR comes along
root={root}
echo "repair=${{REDGRES_UPDATE_REPAIR}}" >>"$root/calls"
trap 'echo "update did not finish; restoring the previous release"; exit 130' INT
trap 'echo "update did not finish; restoring the previous release"; exit 143' TERM
echo "package already-correct cloudflared=2026.12.2"
# "slow" has the number of naps of 0.1 s. A Ctrl+C that comes just before a sleep begins is only seen after it.
[[ ! -e "$root/slow" ]] || {{ : >"$root/installing"; for ((i = $(cat "$root/slow"); i > 0; i--)); do sleep 0.1; done; }}
[[ ! -e "$root/breaks" ]] || {{ cat "$root/breaks"; exit 1; }}
echo {version} >"$root/opt/redgres/current/VERSION"
[[ ! -e "$root/ends-badly" ]] || {{ cat "$root/ends-badly"; exit 1; }}
cat "$root/says" 2>/dev/null
echo "result=applied"
"""
CURL = """#!/bin/bash
url="${!#}" out= args="$*"
while (($# > 0)); do [[ "$1" != -o ]] || out="$2"; shift; done
echo "curl $url" >>"$R/calls"
[[ "$url" != https://* || " $args " == *" --retry-connrefused "* ]] || { echo "a refused connection is not tried again: $args" >&2; exit 1; }
case "$url" in
  */healthz*) [[ ! -e "$R/down" && ( "$url" != *=redis || ! -e "$R/no-redis" ) ]]; exit ;;
  # Where that page leads to. The API has a limit, so nothing asks it.
  */releases/latest) [[ " $args " == *redirect_url* && ! -e "$R/no-network" ]] || exit 6; cat "$R/web/latest"; exit ;;
  *) file="$R/web/${url##*/}" ;;
esac
[[ ! -e "$R/no-network" ]] || exit 6
[[ -e "$file" ]] || exit 22
[[ -z "$out" || ! -e "$R/slow-download" ]] || { : >"$R/downloading"; sleep 100; }
if [[ -n "$out" ]]; then cat "$file" >"$out"; else cat "$file"; fi
"""
failures = 0


class Server:
    def __init__(self, name, installed="1.4.0", newest="1.4.1", **files):
        self.name, self.root = name, os.path.join(work, name)
        r = self.root
        for folder in ("bin", "web", "build/installer", "opt/redgres/releases", "opt/redgres/current", "etc/systemd/system", "etc/redgres", "var/log", "var/lib", "run"):
            os.makedirs(os.path.join(r, folder))
        self.write("opt/redgres/current/VERSION", installed + "\n")
        self.write("etc/systemd/system/redgres-logs.socket", "")
        self.write("bin/curl", CURL, 0o755)
        self.write("bin/chown", "#!/bin/sh\n", 0o755)
        # An ordinary user can give nothing to root.
        self.write("bin/install", '#!/bin/bash\nexec /usr/bin/install "${@/#root/$(id -un)}"\n', 0o755)
        # An archive like that of a release.
        self.write("build/redgres", "#!/bin/sh\n#" + os.urandom(700_000).hex(), 0o755)
        self.write("etc/os-release", 'NAME="Ubuntu"\nVERSION_ID="24.04"\n')
        self.write("build/VERSION", newest + "\n")
        self.write("build/installer/install.sh", INSTALLER.format(root=r, version=newest), 0o755)
        asset = f"redgres_{newest}_linux_amd64.tar.gz"
        subprocess.run(["tar", "-C", r + "/build", "-czf", f"{r}/web/{asset}", "."], check=True)
        with open(f"{r}/web/{asset}", "rb") as file:
            self.write("web/SHA256SUMS", f"{hashlib.sha256(file.read()).hexdigest()}  {asset}\n{'0' * 64}  redgres_{newest}_sbom.cdx.json\n")
        self.write("web/latest", "https://github.com/SSujitX/redgres/releases/tag/v" + newest)
        script = open(repo + "/upgrade.sh", encoding="utf-8").read()
        script = re.sub(r"(^|[^A-Za-z0-9._}/])/(opt|etc|var|run)/", lambda m: f"{m[1]}{r}/{m[2]}/", script, flags=re.M)
        self.write("upgrade.sh", script.replace('[[ "${EUID}" -eq 0 ]]', "true"))
        for path, text in files.items():
            self.write(path.replace("_", "-"), text)
        self.env = {"R": r, "PATH": f"{r}/bin:/usr/sbin:/usr/bin:/sbin:/bin", "NO_COLOR": None}

    def write(self, path, text, mode=0o644):
        with open(os.path.join(self.root, path), "w", encoding="utf-8", newline="\n") as file:
            file.write(text)
        os.chmod(os.path.join(self.root, path), mode)

    def read(self, path):
        with open(os.path.join(self.root, path), encoding="utf-8") as file:
            return file.read()

    def start(self, options="", cols=80, **env):
        t = Terminal(["bash", "-c", f'cat "$R/upgrade.sh" | bash -s -- {options}; exit "${{PIPESTATUS[1]}}"'], cols=cols, rows=40, env={**self.env, **env})
        # A command, and the log below this test's long folder.
        t.may_wrap = ("sudo ", "redgres-upgrade-test", "https://")
        return t

    def piped(self, options=""):
        env = {k: v for k, v in {**os.environ, **self.env}.items() if v is not None}
        with open(self.root + "/upgrade.sh", "rb") as script:
            return subprocess.run(["setsid", "-w", "bash", "-s", "--", *options.split()], stdin=script, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, env=env, text=True, encoding="utf-8")

    def version(self):
        return self.read("opt/redgres/current/VERSION").strip()


def save(t, name):
    if screens:
        with open(os.path.join(screens, f"upgrade-{name}.html"), "w", encoding="utf-8") as file:
            file.write(t.html())


def words(t):
    return " ".join(t.everything().split())


def same(found, wanted):
    assert found == wanted, f"\n{found}\n--- wanted:\n{wanted}"


NOTICE = """health_gate: ok
daily backup: NOT set up. The application itself is updated; run the same command with --repair to try again
limits for many websites: NOT set up, or not all of them. Everything runs as before; run the same command with --repair to try again
the page Activity: NOT set up, because PostgreSQL did not give the console the right to see all sessions. Everything else works; run the same command with --repair to try again

NOTICE: Redis users on this host are kept in memory only. They disappear the
next time Redis restarts. To keep them, run once:
  sudo /opt/redgres/releases/1.4.1/installer/install.sh redis-acl-persist

old releases: removed 1.2.0
"""


def an_upgrade(server):
    t = server.start()
    assert t.finish() == 0, t.everything()
    save(t, "end")
    text = t.text().replace(server.root, "")
    lines = text.split("\n")
    top, bottom = "  ╭" + "─" * 63 + "╮", "  ╰" + "─" * 63 + "╯"
    same(lines[:5], ["", top, "  │   REDGRES  Upgrade" + "Ubuntu 24.04".rjust(41) + "   │", bottom, ""])
    same(lines[5:7], ["  Installed         1.4.0", "  Newest            1.4.1"])
    assert re.fullmatch(r"  Download          \d\.\d MB, checked", lines[7]), text
    same([lines[8], lines[9], lines[11]], ["", top, bottom])
    assert re.fullmatch(r"  │   ✓ Redgres 1\.4\.1 runs {5,}\d+s   │", lines[10]) and len(lines[10]) == 67, text
    same(lines[12:16], ["", "  The upgrade changed no data in PostgreSQL or Redis.", "", "  What is new       https://redgres.com/changelog/"])
    assert "already-correct" not in text and "result=" not in text, text
    assert "rollback --non-interactive --to 1.4.0" in text.replace("\n", ""), text
    assert t.cursor and server.version() == "1.4.1"
    assert "result=applied" in server.read("var/lib/redgres-install/upgrade.log")
    same(oct(os.stat(server.root + "/var/lib/redgres-install/upgrade.log").st_mode)[-3:], "600")
    same(os.listdir(server.root + "/var/lib/redgres-release"), [])


def what_the_owner_has_to_do(server):
    server.write("says", NOTICE)
    t = server.start()
    assert t.finish() == 0, t.everything()
    save(t, "notices")
    text = t.everything()
    assert "\n\n  ! Redis users on this host are kept in memory only. They disappear the next\n    time Redis restarts. To keep them, run once:\n    sudo /opt/redgres/releases/1.4.1/installer/install.sh redis-acl-persist\n" in text, text
    assert "\n\n  ! Daily backup: NOT set up. The application itself is updated; run the same\n    command with --repair to try again.\n" in text, text
    assert "Limits for many websites: NOT set up" in words(t) and "The page Activity: NOT set up" in words(t), text
    assert "old releases" not in text and "NOTICE" not in text, text


def while_it_works(server):
    server.write("slow", "15")
    t = server.start()
    t.wait("Installing 1.4.1")
    t.read(time.monotonic() + 0.3)
    save(t, "running")
    assert re.search(r"  [⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏] Installing 1\.4\.1 +\d+s", t.text()) and not t.cursor, t.text()
    assert t.finish() == 0 and "Installing" not in t.everything() and t.cursor, t.everything()


def nothing_new(server):
    t = server.start()
    assert t.finish() == 0 and "  ✓ Already up to date" in t.text() and "Nothing was changed." in t.text(), t.text()
    assert "repair=" not in server.read("calls")
    t = server.start("--repair")
    assert t.finish() == 0 and "✓ Redgres 1.4.1 runs" in t.text() and "Back to" not in t.text(), t.text()
    assert "repair=1" in server.read("calls")
    # It runs, and does not get into Redis.
    server.write("no-redis", "")
    t = server.start()
    assert t.finish() == 0 and "does not get into PostgreSQL or Redis. This installs it once more." in words(t), t.everything()
    assert server.read("calls").count("repair=1") == 2, server.read("calls")


def an_older_clone_installed_it(server):
    os.remove(server.root + "/etc/systemd/system/redgres-logs.socket")
    t = server.start()
    assert t.finish() == 0 and "This adds the rest." in words(t) and "repair=1" in server.read("calls"), t.everything()


def the_last_one_was_cut_off(server):
    server.write("opt/redgres/.unfinished", "")
    t = server.start()
    assert t.finish() == 0 and "was cut off, so this continues from there." in words(t) and "repair=1" in server.read("calls"), t.everything()


def a_newer_one_is_here(server):
    t = server.start()
    assert t.finish() == 0 and "newer than the newest release. Nothing was changed." in t.text(), t.text()
    assert "repair=" not in server.read("calls")


def it_does_not_start(server):
    server.write("breaks", "health_gate: GET /api/v1/healthz failed\nupdate did not finish; restoring the previous release\n")
    t = server.start()
    status = t.finish()
    save(t, "failed")
    text = t.everything()
    assert status == 1 and re.search(r"  ✗ 1\.4\.1 was not installed +\d+s", text), text
    assert "health_gate: GET /api/v1/healthz failed" in text and "Redgres 1.4.0 runs, as before." in text and "Full log" in text, text
    assert server.version() == "1.4.0" and t.cursor
    server.write("down", "")
    t = server.start()
    assert t.finish() == 1 and "Redgres does not answer now." in t.everything(), t.everything()


def ctrl_c_while_it_installs(server):
    server.write("slow", "1000")
    t = server.start()
    while not os.path.exists(server.root + "/installing"):
        t.read(time.monotonic() + 0.05)
    t.type(CTRL_C)
    status = t.finish()
    assert status == 130 and "restoring the previous release" in t.everything() and "Redgres 1.4.0 runs, as before." in t.everything(), (status, t.everything())
    assert t.cursor
    same(os.listdir(server.root + "/var/lib/redgres-release"), [])


def ctrl_c_while_it_downloads(server):
    server.write("slow-download", "")
    t = server.start()
    while not os.path.exists(server.root + "/downloading"):
        t.read(time.monotonic() + 0.05)
    t.type(CTRL_C)
    assert t.finish() == 130 and "Stopped. Nothing was changed." in t.everything() and t.cursor, t.everything()
    assert "repair=" not in server.read("calls")
    same(os.listdir(server.root + "/var/lib/redgres-release"), [])


def an_answer_that_names_no_release(server):
    at = "https://github.com/SSujitX/redgres/releases"
    for page in ("", at, at + "/tag/v1.4.1-rc1", at + "/tag/v1.4.1/../v9", at + "/tag/v1.4\x1b]0;x\x07.1", "https://github.com/login",
                 "https://evil.example/SSujitX/redgres/releases/tag/v1.4.1", "https://github.com/Somebody/redgres/releases/tag/v1.4.1"):
        server.write("web/latest", page)
        t = server.start()
        assert t.finish() == 1 and "GitHub did not name the newest release" in t.everything() and "Newest" not in t.everything(), (page, t.everything())
        assert "\x1b]0" not in t.raw, page
    assert "download" not in server.read("calls"), server.read("calls")


def no_network(server):
    server.write("no-network", "")
    t = server.start()
    assert t.finish() == 1 and "24.04   │\n  ╰" + "─" * 63 + "╯\n\n  ✗ GitHub did not name the newest release. Look" in t.everything() and t.cursor, t.everything()
    save(t, "no-network")


def another_download(server):
    server.write("web/SHA256SUMS", "0" * 64 + "  redgres_1.4.1_linux_amd64.tar.gz\n")
    t = server.start()
    assert t.finish() == 1 and "is not what SHA256SUMS says" in t.everything() and "repair=" not in server.read("calls"), t.everything()


def read_by_a_program(server):
    server.write("says", NOTICE)
    r = server.piped("--expect 1.4.1")
    assert r.returncode == 0 and "\x1b" not in r.stdout and "+ Redgres 1.4.1 runs" in r.stdout, r.stdout
    assert "package already-correct" in r.stdout and "NOTICE: Redis users" in r.stdout, r.stdout
    assert not os.path.exists(server.root + "/var/lib/redgres-install/upgrade.log")
    r = server.piped("--expect 1.4.2")
    assert r.returncode == 1 and "Nothing was changed" in r.stdout, r.stdout


def without_tar(server):
    """AlmaLinux can lack it. The programs of this computer, and a dnf that brings it."""
    os.makedirs(server.root + "/programs")
    for folder in ("/usr/sbin", "/usr/bin"):
        for name in os.listdir(folder):
            if name not in ("tar", "dnf", "apt-get") and not os.path.lexists(f"{server.root}/programs/{name}"):
                os.symlink(f"{folder}/{name}", f"{server.root}/programs/{name}")
    # Ctrl+C does not stop dnf in the middle of a transaction.
    server.write("bin/dnf", """#!/bin/bash
echo "dnf $*" >>"$R/calls"
[[ ! -e "$R/no-packages" ]] || { cat "$R/no-packages"; exit 1; }
[[ ! -e "$R/slow-packages" ]] || { trap '' INT; : >"$R/bringing"; sleep 2; }
ln -s /usr/bin/tar "$R/bin/tar"
""", 0o755)
    server.env["PATH"] = f"{server.root}/bin:{server.root}/programs"
    server.write("no-packages", "Error: Error downloading packages:\n  Cannot download tar.rpm: All mirrors were tried\n")
    t = server.start()
    assert t.finish() == 1 and "needs tar, and it could not be installed: Error: Error downloading packages: Cannot download tar.rpm: All mirrors were tried." in words(t), t.everything()
    assert "SHA256SUMS" not in server.read("calls") and "Nothing was changed" not in t.everything() and t.cursor, t.everything()
    os.remove(server.root + "/no-packages")
    t = server.start()
    assert t.finish() == 0 and "  This server had no tar, so it was installed first.\n" in t.everything() and "✓ Redgres 1.4.1 runs" in t.everything(), t.everything()
    assert "Installing tar" not in t.everything() and server.read("calls").count("dnf -y --setopt=install_weak_deps=False install tar\n") == 2, server.read("calls")


def it_stops_after_tar_came(server):
    """Then something was changed, whatever stops it."""
    without_tar(server)
    def again(*files):
        os.remove(server.root + "/bin/tar")
        for path, text in files:
            server.write(path, text)
        return server.start()
    archive = "/web/redgres_1.4.1_linux_amd64.tar.gz"
    server.write("opt/redgres/current/VERSION", "1.4.0\n")
    t = again(("web/SHA256SUMS", "0" * 64 + "  redgres_1.4.1_linux_amd64.tar.gz\n"))
    assert t.finish() == 1 and "Nothing of it was used, and nothing but tar was installed." in words(t), t.everything()
    os.rename(server.root + archive, server.root + archive + ".away")
    t = again()
    assert t.finish() == 1 and "could not be downloaded. Nothing but tar was installed." in words(t), t.everything()
    os.rename(server.root + archive + ".away", server.root + archive)
    for file, begun in (("slow-packages", "bringing"), ("slow-download", "downloading")):
        t = again((file, ""))
        while not os.path.exists(f"{server.root}/{begun}"):
            t.read(time.monotonic() + 0.05)
        before = server.read("calls").count("SHA256SUMS")
        t.type(CTRL_C)
        assert t.finish() == 130 and "Stopped. Nothing but tar was installed." in words(t) and t.cursor, (file, t.everything())
        assert "othing was changed" not in words(t) and server.read("calls").count("SHA256SUMS") == before, (file, t.everything())
        os.remove(f"{server.root}/{file}")
    assert server.version() == "1.4.0"
    same(os.listdir(server.root + "/var/lib/redgres-release"), [])


def all_of_it(server):
    t = server.start("--verbose")
    assert t.finish() == 0 and "package already-correct" in t.everything() and "✓ Redgres 1.4.1 runs" in t.everything(), t.everything()


def narrow_and_without_colours(server):
    server.write("slow", "5")
    t = server.start(cols=44, NO_COLOR="1")
    assert t.finish() == 0 and not re.search(r"\x1b\[3\dm", t.raw), t.everything()
    save(t, "narrow")
    assert "  The upgrade changed no data in\n  PostgreSQL or Redis." in t.everything(), t.everything()


def the_last_steps_fail(server):
    server.write("ends-badly", "Terminal: the socket did not start\n")
    t = server.start()
    status = t.finish()
    save(t, "last-steps")
    assert status == 1 and re.search(r"  ! 1\.4\.1 runs, but not everything is set up +\d+s", t.everything()), t.everything()
    assert "the socket did not start" in t.everything() and "Run the same command again: it adds the rest." in t.everything(), t.everything()
    assert "was not installed" not in t.everything() and "as before" not in t.everything() and server.version() == "1.4.1", t.everything()


def the_last_steps_fail_and_it_does_not_answer(server):
    server.write("ends-badly", "Terminal: the socket did not start\n")
    server.write("down", "")
    t = server.start()
    status = t.finish()
    save(t, "no-answer")
    text = t.everything()
    assert status == 1 and re.search(r"  ✗ 1\.4\.1 is installed, but it does not answer +\d+s", text), text
    assert "Redgres does not answer now." in text and "1.4.1 runs" not in text and "was not installed" not in text, text


def the_log_is_no_link(server):
    os.makedirs(server.root + "/var/lib/redgres-install", 0o755)
    server.write("target", "keep\n")
    os.symlink(server.root + "/target", server.root + "/var/lib/redgres-install/upgrade.log")
    t = server.start()
    assert t.finish() == 0 and server.read("target") == "keep\n", t.everything()
    assert not os.path.islink(server.root + "/var/lib/redgres-install/upgrade.log")
    same(oct(os.stat(server.root + "/var/lib/redgres-install").st_mode)[-3:], "700")


def the_folder_of_the_log_is_a_link(server):
    os.makedirs(server.root + "/elsewhere")
    os.symlink(server.root + "/elsewhere", server.root + "/var/lib/redgres-install")
    t = server.start()
    assert t.finish() == 0 and os.listdir(server.root + "/elsewhere") == [] and "✓ Redgres 1.4.1 runs" in t.everything(), t.everything()
    assert "Full log" not in t.everything(), t.everything()


CASES = [
    (an_upgrade, {}), (what_the_owner_has_to_do, {}), (while_it_works, {}), (nothing_new, {"installed": "1.4.1"}), (a_newer_one_is_here, {"installed": "1.5.0"}),
    (an_older_clone_installed_it, {"installed": "1.4.1"}), (the_last_one_was_cut_off, {"installed": "1.4.1"}),
    (it_does_not_start, {}), (ctrl_c_while_it_installs, {}), (ctrl_c_while_it_downloads, {}), (an_answer_that_names_no_release, {}), (no_network, {}), (another_download, {}),
    (read_by_a_program, {}), (without_tar, {}), (it_stops_after_tar_came, {}), (all_of_it, {}), (narrow_and_without_colours, {}), (the_log_is_no_link, {}),
    (the_last_steps_fail, {}), (the_last_steps_fail_and_it_does_not_answer, {}), (the_folder_of_the_log_is_a_link, {}),
]


def run(case):
    function, options = case
    try:
        function(Server(function.__name__, **options))
        return function.__name__, ""
    except Exception:
        return function.__name__, traceback.format_exc()


with concurrent.futures.ThreadPoolExecutor(4) as pool:
    for name, trouble in pool.map(run, CASES):
        failures += bool(trouble)
        print(("not ok - " if trouble else "ok - ") + "upgrade.sh: " + name.replace("_", " ") + ("\n" + trouble if trouble else ""), flush=True)
sys.exit(1 if failures else 0)
