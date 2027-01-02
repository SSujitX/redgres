#!/usr/bin/env python3
"""The whole live installation on a pretend server, in a real terminal: the questions, the
screen, a failure, Ctrl+C, going on, and the end with the link (ADR-022).

    python3 deploy/tests/progress_test.py [NAME...]    runs all cases, or these
    SCREENS=DIR                                        also saves the screens as pages

deploy/install.sh is a copy, but not changed. fixtures/pretend_server.sh stands behind its
last library, so that nothing on this computer changes. Linux only.
"""
import multiprocessing
import os
import pathlib
import re
import shutil
import signal
import stat
import subprocess
import sys
import tempfile
import time
import traceback

from terminal import CTRL_C, DOWN, ENTER, ESCAPE, LEFT, UP, Terminal

HERE = pathlib.Path(__file__).resolve().parent
# Not /tmp: the installer trusts nothing below a folder that everyone can write to.
BASE = pathlib.Path("/var/lib") if os.geteuid() == 0 else pathlib.Path.home()
EXPLICIT = ["--non-interactive", "--mode", "fresh-postgres", "--postgres-version", "18", "--redis-mode", "fresh",
            "--redis-version", "8.2", "--pgbouncer-mode", "fresh"]
LINK = "http://203.0.113.10:8989/setup#" + "aB3-_xYz" * 5
CASES = {}

APT = r"""#!/bin/bash
samples=__SAMPLES__
case " $* " in
  *' -s '*) [[ "${PRETEND_NEWS:-some}" == none ]] || cat "$samples/apt-simulate.txt"; exit ;;
  *' update '*) sample=apt-update ;;
  *' upgrade '*) sample=apt-upgrade ;;
  *' clean '*) echo clean >>"$PRETEND/cleaned"; exit ;;
  *) sample=apt-install ;;
esac
printf '%s\n' "$*" >>"$PRETEND/apt.log"
echo "what apt-get says"; echo "the password is canary-from-apt"
[[ " $* " == *'Status-Fd=3 '* ]] || exit 0
nap="$(awk -v nap="${PRETEND_NAP:-0.05}" 'BEGIN { print nap / 4 }')"
sed -n 's/^[0-9.]* //p' "$samples/$sample.txt" | awk 'NR % 30 == 1' | while IFS= read -r line; do
  printf '%s\n' "$line" >&3; sleep "$nap"
done
"""

PROGRAM = r"""#!/bin/bash
# usage: redgres restore [FILE]
[[ "$*" != *canary* ]] || exit 9
case "$1" in
  setup-link)
    [[ "$*" == "setup-link --sqlite-path "*" --base-url "*" --link-fifo "* ]] || { echo "wrong arguments: $*" >&2; exit 1; }
    [[ "$(stat -c %a "$7")" == 600 ]] || { echo 'the pipe is open to others' >&2; exit 1; }
    printf '%s/setup#__TOKEN__\n' "$5" >"$7" ;;
  terminal)
    echo 'The terminal is a root shell in the console, behind the password you sign in there with.'
    printf 'Redgres password: ' >&2
    [[ -t 0 ]] || { echo 'no terminal to ask in' >&2; exit 1; }
    IFS= read -rs password; echo >&2
    [[ "$password" == right ]] || { echo 'That is not the password of the account' >&2; exit 1; }
    echo 'The terminal is on.'; : >"$PRETEND/terminal-on" ;;
esac
"""

OLD_PROGRAM = r"""#!/bin/bash
[[ "$1" == create-owner || "$1" == terminal ]] || { echo "a server would start: $*" >>"$PRETEND/server"; exit 1; }
[[ "$2" != -h ]] || { echo '  -password-fifo string' >&2; exit 0; }
if [[ "$1" == terminal ]]; then
  [[ "$*" == 'terminal on --password-stdin' && "$(cat)" == canary-owner-pass ]] && : >"$PRETEND/terminal-on"
  exit
fi
while [[ $# -gt 1 ]]; do shift; done
echo 'canary-owner-pass' >"$1"
"""


def case(function):
    CASES[function.__name__] = function
    return function


class Server:
    """One pretend server: its files, and the runs of the installer on it."""

    def __init__(self, name, **env):
        self.name = name
        self.dir = pathlib.Path(tempfile.mkdtemp(prefix="redgres-progress-test.", dir=BASE))
        self.dir.chmod(0o755)
        copy, self.box = self.dir / "copy", self.dir / "box"
        copy.mkdir()
        self.box.mkdir(mode=0o700)
        deploy = HERE.parent
        shutil.copytree(deploy / "lib", copy / "lib")
        shutil.copy(deploy / "install.sh", copy / "install.sh")
        last = re.findall(r'^  "\$\{script_dir\}/lib/(\S+)"$', (deploy / "install.sh").read_text(), re.M)[-1]
        with open(copy / "lib" / last, "a") as library:
            library.write((HERE / "fixtures/pretend_server.sh").read_text())
        for path in [copy, *copy.rglob("*")]:
            path.chmod(0o755)
        self.script = str(copy / "install.sh")
        self.program("apt-get", APT.replace("__SAMPLES__", str(HERE / "fixtures/progress")))
        self.program("redgres", OLD_PROGRAM if env.get("PRETEND_OLD") else PROGRAM.replace("__TOKEN__", LINK.split("#")[1]))
        self.log = self.dir / "install.log"
        self.env = {
            "PRETEND": str(self.box), "PRETEND_NAP": "0.03", "SSH_CONNECTION": "198.51.100.24 5000 203.0.113.10 22",
            "SSH_CLIENT": None, "NO_COLOR": None, "REDGRES_INSTALL_STATE_DIR": str(self.dir / "state"),
            "REDGRES_INSTALL_LOG": str(self.log), "REDGRES_RUN_DIR": str(self.box), "REDGRES_ENV_FILE": str(self.box / "redgres.env"),
            "REDGRES_TERMINAL_DIR": str(self.box), "REDGRES_SQLITE_FILE": str(self.box / "redgres.db"),
            "REDGRES_OWNER_PASSWORD_FIFO": str(self.box / "owner-pass.fifo"), **env}

    def program(self, name, text):
        (self.box / name).write_text(text)
        (self.box / name).chmod(0o755)

    def start(self, *options, cols=80, rows=24, starter=(), **env):
        screen = Terminal([*starter, "/bin/bash", "-p", self.script, *options], cols=cols, rows=rows, env={**self.env, **env})
        screen.may_wrap = ("://", "redgres", "ssh -L")
        return screen

    def save(self, screen, name):
        if os.environ.get("SCREENS"):
            pathlib.Path(os.environ["SCREENS"], f"{name}.html").write_text(screen.html())

    def journal(self):
        file = self.dir / "state/journal"
        return dict(line.split("=", 1) for line in file.read_text().splitlines()) if file.exists() else {}

    def check(self, *screens):
        """What is true after every run, whatever happened."""
        for screen in screens:
            assert screen.cursor, "the cursor did not come back"
            assert "canary" not in screen.raw.replace("canary-owner-pass", ""), "a password was on the screen"
            assert "a complaint" not in screen.raw, "a message for the log was on the screen"
            seen = [int(number) for number in re.findall(r"(\d+)%", screen.raw)]
            assert seen == sorted(seen), f"the percentage went back: {seen}"
        for log in (self.log, self.log.with_name(self.log.name + ".1")):
            if log.exists():
                text = log.read_text()
                assert "canary" not in text and "setup#" not in text, f"a secret in the log:\n{text}"
                assert stat.S_IMODE(log.stat().st_mode) == 0o600, "others can read the log"
        assert not list(self.box.glob("redgres-progress.*")), "the folder of the progress stayed"
        end = time.monotonic() + 3
        while left := subprocess.run(["pgrep", "-af", str(self.dir)], capture_output=True, text=True).stdout:
            assert time.monotonic() < end, f"still running:\n{left}"
            time.sleep(0.1)

    def remove(self):
        shutil.rmtree(self.dir)


def answer_all(screen):
    for question in ("PostgreSQL", "Redis", "PgBouncer", "Terminal", "System updates", "Ready"):
        screen.wait(f"  {question}\n  ")
        screen.type(ENTER)


def lines_with(screen, *wanted):
    text = screen.text()
    for part in wanted:
        assert part in text, f"{part!r} is missing:\n{text}"


@case
def questions_progress_and_end(server):
    server.env["PRETEND_NAP"] = "0.12"
    screen = server.start(rows=32)
    screen.wait("Looking at this server")
    screen.wait("with fixes until 2029")
    lines_with(screen, "Redgres 1.5.0", "Ubuntu 24.04", "› 19   recommended, the newest", "  18   the one before it", "  17   with fixes")
    assert "Looking at" not in screen.text()
    screen.type(DOWN + ENTER)
    screen.wait("with long support, until September 2030")
    lines_with(screen, "› 8.12   recommended, the newest, end of support not set yet\n", "\n    8.2    with long support, until September 2030")
    assert "8.8" not in screen.text(), screen.text()
    screen.type(DOWN + UP + ENTER)
    screen.wait("clients connect to PostgreSQL directly")
    server.save(screen, "questions")
    screen.type(ENTER)
    screen.wait("  Terminal\n")
    screen.type(ENTER)
    screen.wait("later, in the console")
    lines_with(screen, "recommended, 6 waiting, 6 for security")
    screen.type(ENTER)
    screen.wait("  To change an answer")
    screen.type(ENTER)
    screen.wait("System updated")
    screen.wait("Redis 8.12      downloading 38 of 53 MB")
    server.save(screen, "running")
    lines_with(screen, "  PostgreSQL        18\n", "  Redis             8.12\n", "✓ System updated", "    Console\n", "%")
    assert "Ready" not in screen.text()
    status = screen.finish()
    server.save(screen, "end")
    assert status == 0, screen.text()
    lines_with(screen, "✓ Redgres 1.5.0 is ready", f"\n  {LINK}\n", "Open or copy this link. It works once, for ", "198.51.100.24.",
               "Another link", " setup-link\n", "\n  From a backup", " restore FILE\n", "ssh -L 8790:127.0.0.1:8790 root@203.0.113.10", f"  {server.log}")
    assert "%" not in screen.text() and "password" not in screen.text().lower()
    assert not screen.scrolled, "more than one screen"
    # On a terminal of 24 rows nobody has to scroll for the end. The long path of the program here
    # breaks two lines, which are whole on a server.
    end = screen.text().split("\n")
    at = next(i for i, line in enumerate(end) if "is ready" in line)
    assert end[at - 1] == "  ╭" + "─" * 63 + "╮" and len(end[at]) == 67 and end[at + 1] == "  ╰" + "─" * 63 + "╯", screen.text()
    assert len(end[at - 1:]) <= 26, "the end is longer than one screen"
    link = end.index(f"  {LINK}")
    assert end[link - 2] == "  ━━ CREATE YOUR ACCOUNT " + "━" * 42 and end[link + 2] == "  " + "━" * 65, screen.text()
    assert end[link - 1] == end[link + 1] == "", "something stands beside the link"
    assert f"\x1b[1;4;36m{LINK}\x1b[0m" in screen.raw, "the link does not stand out"
    assert "100%" in screen.raw
    journal = server.journal()
    assert journal["state"] == "complete" and journal["postgres_version"] == "18" and journal["redis_version"] == "8.12", journal
    assert (journal["terminal"], journal["system_update"], journal["release"]) == ("no", "yes", "1.5.0"), journal
    # Once before the images, which need the room, and once at the end.
    assert (server.box / "cleaned").read_text() == "clean\nclean\n", "the package files were kept"
    log = server.log.read_text()
    for wanted in ("== PostgreSQL 18", "what apt-get says", "PgBouncer      1.0  127.0.0.1:6432", "is ready after"):
        assert wanted in log, f"{wanted!r} is not in the log:\n{log}"
    assert "upgrade --with-new-pkgs -y" in (server.box / "apt.log").read_text()
    server.check(screen)


def small_screen(server, cols, rows, **env):
    screen = server.start("--yes", cols=cols, rows=rows, **env)
    screen.wait("38 of 53")
    server.save(screen, f"running-{cols}x{rows}" + ("-ascii" if env else ""))
    assert screen.finish() == 0, screen.text()
    server.save(screen, f"end-{cols}x{rows}" + ("-ascii" if env else ""))
    assert LINK in screen.everything().replace("\n", ""), screen.everything()
    server.check(screen)
    return screen


@case
def sixty_columns(server):
    small_screen(server, 60, 24)


@case
def forty_four_columns(server):
    small_screen(server, 44, 24)


@case
def nine_rows(server):
    small_screen(server, 80, 9)


@case
def ascii_without_colour(server):
    screen = small_screen(server, 80, 24, LC_ALL="C", LANG=None, NO_COLOR="1")
    assert screen.raw.isascii(), "marks that this terminal does not know"
    assert not re.search(r"\x1b\[3\dm", screen.raw), "colours in spite of NO_COLOR"
    lines_with(screen, "+ Redgres 1.5.0 is ready")


@case
def another_size_while_it_runs(server):
    server.env["PRETEND_NAP"] = "0.2"
    screen = server.start("--yes")
    screen.wait("System updated")
    screen.resize(50, 24)
    screen.wait("38 of 53")
    lines = screen.text().split("\n")
    assert sum("Redis 8.12" in line for line in lines) == 1, screen.text()
    assert max(map(len, lines)) <= 50 and "Redgres 1.5.0" in lines[1], screen.text()
    assert screen.finish() == 0
    server.check(screen)


@case
def a_terminal_that_only_shows_lines(server):
    screen = server.start("--yes", TERM="dumb", cols=200)
    assert screen.finish() == 0, screen.text()
    assert "\x1b" not in screen.raw, "sequences for a terminal that knows none"
    assert "[1/8] System updates" in screen.everything() and LINK in screen.everything()
    server.check(screen)


@case
def failure_and_going_on(server):
    screen = server.start(PRETEND_FAIL="tools")
    answer_all(screen)
    assert screen.finish() == 1
    server.save(screen, "failure")
    lines_with(screen, "✗ Database tools", "Redis Insight failed.", "    E: Could not resolve host: download.example.org",
               "This command goes on from here:", "/copy/install.sh --yes\n", f"  {server.log}")
    assert "Network tools" not in screen.text() and "%" not in screen.text()
    assert "Reading package lists" not in screen.text() and "Reading package lists" in server.log.read_text()
    assert server.journal()["state"] == "incomplete"
    again = server.start("--yes")
    assert again.finish() == 0, again.text()
    assert "System updated" not in again.raw, "the updates came twice"
    lines_with(again, LINK)
    server.check(screen, again)


@case
def the_command_of_the_script_that_started_it(server):
    screen = server.start("--yes", PRETEND_FAIL="redis", REDGRES_INSTALL_AGAIN="curl -fsSL https://example.org/install.sh | sudo bash")
    assert screen.finish() == 1
    server.save(screen, "failure-docker")
    lines_with(screen, "✗ Redis 8.12", "\n  curl -fsSL https://example.org/install.sh | sudo bash\n")
    # Of a long message the end is there, because that is the cause, and in four rows at most.
    shown = screen.text().split("failed.\n\n")[1].split("\n\n")[0].split("\n")
    assert "lookup registry-1.docker.io: no such host" in " ".join(row.strip() for row in shown), screen.text()
    assert shown[0].startswith("    Error response from daemon: ") and "sha256:7d1e4ce8b939\"" in screen.text(), screen.text()
    assert 2 <= len(shown) <= 4 and len(screen.text().split("\n")) <= 24, screen.text()
    assert "copy/install.sh" not in screen.text()
    # That script gives no options, and the answers are known.
    again = server.start(REDGRES_INSTALL_TITLE_SHOWN="1")
    assert again.finish() == 0, again.text()
    assert "Ubuntu 24.04" not in again.raw, "the title came twice"
    server.check(screen, again)


@case
def started_as_the_root_script_does(server):
    """In the background, without an input: with the function of install.sh itself."""
    text = (HERE.parent.parent / "install.sh").read_text()
    function = re.search(r"^redgres_run_program\(\) \{\n.*?^\}\n", text, re.M | re.S)[0]
    script = server.dir / "starter.sh"
    script.write_text(f'set -euo pipefail\nredgres_traps() {{ trap - HUP INT TERM; }}\n{function}rc=0; redgres_run_program "$@" || rc=$?; exit "$rc"\n')
    server.env.update(REDGRES_INSTALL_AGAIN="curl -fsSL https://example.org/install.sh | sudo bash", REDGRES_INSTALL_TITLE_SHOWN="1", PRETEND_NAP="0.1")
    starter = ("/bin/bash", "-p", str(script))
    screen = server.start("--terminal", "yes", starter=starter)
    for question in ("PostgreSQL", "Redis", "PgBouncer", "System updates", "Ready"):
        screen.wait(f"  {question}\n  ")
        screen.type(ENTER)
    screen.wait("38 of 53")
    screen.type(CTRL_C)
    status = screen.finish()
    lines_with(screen, "✗ Redis 8.12", "Stopped with Ctrl+C.", "\n  curl -fsSL https://example.org/install.sh | sudo bash\n")
    assert status == 130, status
    again = server.start(starter=starter)
    again.wait("Waiting for your account")
    (server.box / "owner").touch()
    again.wait("Redgres password:")
    again.type("right\r")
    assert again.finish() == 0, again.text()
    lines_with(again, LINK, "\n  Terminal          On")
    server.check(screen, again)


@case
def a_second_installation(server):
    screen = server.start("--yes")
    assert screen.finish() == 0, screen.text()
    log = server.log.read_text()
    again = server.start("--yes", cols=44)
    assert again.finish() == 1, again.text()
    server.save(again, "installed-already")
    lines_with(again, "Redgres is already installed on", "uninstall.sh to remove\n  it first.")
    assert "goes on from here" not in again.text() and server.log.read_text() == log, again.text()
    server.check(screen, again)


@case
def ctrl_c_and_going_on(server):
    server.env["PRETEND_NAP"] = "0.2"
    screen = server.start("--yes", "--postgres-version", "17")
    screen.wait("38 of 53")
    screen.type(CTRL_C)
    assert screen.finish() == 130
    server.save(screen, "ctrl-c")
    lines_with(screen, "✗ Redis 8.12", "Stopped with Ctrl+C.", "This command goes on from here:")
    server.env["PRETEND_NAP"] = "0.05"
    again = server.start()
    assert again.finish() == 0, again.text()
    assert server.journal()["postgres_version"] == "17"
    server.check(screen, again)


@case
def ctrl_c_at_a_question(server):
    screen = server.start()
    screen.wait("  PostgreSQL\n")
    screen.type(ENTER)
    screen.wait("with long support")
    screen.type(CTRL_C)
    assert screen.finish() == 130
    assert not server.journal() and "goes on from here" not in screen.text(), screen.text()
    server.check(screen)


def stopped_by(server, number, status):
    server.env["PRETEND_NAP"] = "0.2"
    screen = server.start("--yes")
    screen.wait("38 of 53")
    os.kill(screen.pid, number)
    assert screen.finish() == status, screen.text()
    assert server.journal()["state"] == "incomplete"
    server.check(screen)


@case
def another_program_stops_it(server):
    stopped_by(server, signal.SIGTERM, 143)


@case
def the_connection_is_lost(server):
    stopped_by(server, signal.SIGHUP, 129)


@case
def killed(server):
    server.env["PRETEND_NAP"] = "0.2"
    screen = server.start("--yes")
    screen.wait("38 of 53")
    os.kill(screen.pid, signal.SIGKILL)
    end = time.monotonic() + 3
    while screen.read(end):
        pass
    assert "\x1b[?25h" in screen.raw, "the painter did not give the cursor back"


@case
def typed_before_the_question(server):
    # Whoever presses Enter while the server is looked at has seen none of the questions.
    server.env["PRETEND_NAP"] = "1"
    screen = server.start()
    screen.wait("Looking at this server")
    screen.type(DOWN + ENTER * 6)
    screen.wait("  PostgreSQL\n")
    time.sleep(0.5)
    screen.type("1")
    screen.wait("PostgreSQL   1\n")
    lines_with(screen, "› 19   recommended")
    assert "  Redis" not in screen.text() and not server.journal(), screen.text()
    screen.type(CTRL_C)
    assert screen.finish() == 130
    server.check(screen)


@case
def typed_letters(server):
    screen = server.start("--postgres-version", "18", "--redis-version", "8.2")
    screen.wait("› Yes")
    screen.type("n")
    screen.wait("› No")
    screen.type("x" + "y")
    screen.wait("› Yes")
    screen.type("N" + ENTER)
    for question in ("Terminal", "System updates"):
        screen.wait(f"  {question}\n")
        screen.type(ENTER)
    screen.wait("  To change an answer")
    lines_with(screen, "  PgBouncer         No\n")
    # Ctrl and an arrow: the C at its end is no letter that somebody typed.
    screen.type("\x1b[1;5C" + "\x1bOC" + "\x1bc" + "\x1b[3~")
    time.sleep(0.5)
    screen.type("i")
    screen.wait("› Install now")
    assert "› Cancel" not in screen.raw
    screen.type("c")
    screen.wait("› Cancel")
    screen.type(ENTER)
    assert screen.finish() == 1
    server.check(screen)


@case
def typed_versions(server):
    # What is typed is the version, not the row, and only Enter answers.
    screen = server.start()
    screen.wait("with fixes until 2029")
    screen.type("16" + ENTER)
    screen.wait("PostgreSQL   16 is not one of these\n")
    screen.type("\x7f" + "7")
    screen.wait("› 17   with fixes")
    lines_with(screen, "  PostgreSQL   17\n")
    server.save(screen, "typed")
    screen.type("\x7f" + "8" + ENTER)
    screen.wait("  Redis\n")
    screen.type("8.12" + ENTER)
    screen.wait("  PgBouncer\n")
    screen.type("2")
    screen.wait("› No")
    screen.type("1" + ENTER)
    for question in ("Terminal", "System updates"):
        screen.wait(f"  {question}\n")
        screen.type(ENTER)
    screen.wait("  To change an answer")
    lines_with(screen, "  PostgreSQL        18\n", "  Redis             8.12\n", "  PgBouncer         Yes\n")
    screen.type(UP + ENTER)
    assert screen.finish() == 1
    server.check(screen)


@case
def going_back(server):
    """Escape and the left arrow lead to the question before, which has its answer marked."""
    screen = server.start()
    screen.wait("\n  Arrows and Enter choose.")
    assert "goes back" not in screen.text(), "nothing is before the first question"
    screen.type(ESCAPE)
    time.sleep(0.3)
    screen.type("17" + ENTER)
    screen.wait("\n  Arrows and Enter choose. Esc goes back.")
    lines_with(screen, "  PostgreSQL        17\n", "  Redis\n")
    server.save(screen, "goes-back")
    # What is typed goes first, and then the question.
    screen.type("8.2")
    screen.wait("Redis   8.2\n")
    screen.type(ESCAPE)
    screen.wait("  Redis\n")
    screen.type(ESCAPE)
    screen.wait("› 17   with fixes until 2029\n  Arrows and Enter choose.")
    assert "  Redis" not in screen.text() and "  PostgreSQL        17" not in screen.text(), screen.text()
    screen.type(UP + ENTER)
    screen.wait("  Redis\n")
    screen.type(DOWN + ENTER)
    screen.wait("  PgBouncer\n")
    screen.type(LEFT)
    screen.wait("› 8.2    with long support")
    lines_with(screen, "  PostgreSQL        18\n")
    screen.type(ENTER)
    for question in ("PgBouncer", "Terminal", "System updates"):
        screen.wait(f"  {question}\n")
        screen.type(ENTER)
    screen.wait("  To change an answer")
    lines_with(screen, "    PostgreSQL        18\n", "    Redis             8.2\n")
    # From the list it goes back to the last one.
    screen.type(ESCAPE)
    screen.wait("› Install first")
    screen.type(ESCAPE)
    screen.wait("› Install now")
    screen.type("c" + ENTER)
    assert screen.finish() == 1
    server.check(screen)


@case
def changed_at_the_end(server):
    """The list shows every answer, each can be changed, and what stands there is installed."""
    screen = server.start()
    for question in ("PostgreSQL", "Redis", "PgBouncer", "Terminal", "System updates"):
        screen.wait(f"  {question}\n")
        screen.type(ENTER)
    screen.wait("  To change an answer, go to its line and press Enter.")
    server.save(screen, "ready")
    lines_with(screen, "  Ready\n  › Install now\n    PostgreSQL        19\n    Redis             8.12\n    PgBouncer         Yes\n"
                       "    Terminal          No\n    System updates    Install first\n    Cancel            nothing is changed\n"
                       "  To change an answer, go to its line and press Enter.")
    assert screen.text().count("PostgreSQL") == 1, screen.text()
    screen.type(DOWN + ENTER)
    screen.wait("  Arrows and Enter choose. Esc leaves it as it is.")
    lines_with(screen, "› 19   recommended")
    assert "  Ready" not in screen.text(), screen.text()
    screen.type("17" + ENTER)
    screen.wait("    PostgreSQL        17\n")
    lines_with(screen, "› Install now")
    screen.type("r" + ENTER)
    screen.wait("› 8.12")
    screen.type(DOWN + ESCAPE)
    screen.wait("    Redis             8.12\n")
    screen.type("t" + ENTER)
    screen.wait("› No")
    screen.type("y" + ENTER)
    screen.wait("    Terminal          Yes\n")
    # An answer can change more than once. With a Yes the end would wait for the account.
    screen.type("t" + ENTER)
    screen.wait("› Yes")
    screen.type("n" + ENTER)
    screen.wait("    Terminal          No\n")
    screen.type("s" + ENTER)
    screen.wait("› Install first")
    screen.type(DOWN + ENTER)
    screen.wait("    System updates    Not now\n")
    assert not server.journal(), "something began before the yes"
    screen.type(ENTER)
    screen.wait("Redis 8.12      downloading")
    lines_with(screen, "  PostgreSQL        17\n  Redis             8.12\n  PgBouncer         Yes\n  Terminal          No\n  System updates    Not now\n\n")
    assert "Ready" not in screen.text() and "Esc" not in screen.text(), screen.text()
    assert screen.finish() == 0, screen.text()
    journal = server.journal()
    assert (journal["postgres_version"], journal["redis_version"], journal["system_update"]) == ("17", "8.12", "no"), journal
    server.check(screen)


@case
def a_release_that_does_not_know_them(server):
    # A clone can be ahead of the newest release.
    screen = server.start("--yes", PRETEND_RELEASE="1.4.0")
    assert screen.finish() == 1
    assert "Redgres 1.4.0 does not know PostgreSQL 19 and Redis 8.12. Choose PostgreSQL 18 and Redis 8.2" in " ".join(screen.text().split()), screen.text()
    assert not server.journal()
    screen = server.start("--yes", "--postgres-version", "18", "--redis-version", "8.2", PRETEND_RELEASE="1.4.0")
    assert screen.finish() == 0, screen.text()
    server.check(screen)


@case
def cancelled(server):
    screen = server.start()
    for question in ("PostgreSQL", "Redis", "PgBouncer", "Terminal", "System updates"):
        screen.wait(f"  {question}\n")
        screen.type(ENTER)
    screen.wait("nothing is changed")
    screen.type("7")
    screen.wait("› Cancel")
    screen.type(ENTER)
    assert screen.finish() == 1
    lines_with(screen, "Nothing was installed.")
    assert not server.journal()
    server.check(screen)


@case
def a_server_that_will_not_do(server):
    screen = server.start(PRETEND_FAIL="look")
    assert screen.finish() == 1
    server.save(screen, "refused")
    lines_with(screen, "✗ Looking at this server", "The disk is too full")
    assert "goes on from here" not in screen.text() and "  PostgreSQL\n" not in screen.raw
    server.check(screen)


@case
def no_room_for_the_images(server):
    """An installation that finds the disk full stops before the first download, says what both need, and goes on when there is room."""
    screen = server.start("--yes", PRETEND_FREE="2099")
    assert screen.finish() == 1
    server.save(screen, "no-room")
    lines_with(screen, "✓ Redis 8.12", "✗ Database tools", "The disk is too full for Redis Insight and pgAdmin: /var/lib has\n  2099 MB free, and 2100 MB are needed. Make room first.\n",
               "This command goes on from here:")
    assert server.journal()["stage"] == "tools"
    again = server.start("--yes", PRETEND_FREE="2100")
    assert again.finish() == 0, again.text()
    server.check(screen, again)


@case
def nothing_to_update(server):
    screen = server.start("--postgres-version", "18", "--redis-version", "8.8", "--pgbouncer-mode", "disabled",
                          "--terminal", "no", PRETEND_NEWS="none")
    # Every question has its answer, so there is none to start, either.
    assert screen.finish() == 0, screen.text()
    assert server.journal()["redis_version"] == "8.8"
    assert "Ready" not in screen.raw and "PgBouncer" not in screen.raw and "System upd" not in screen.raw
    server.check(screen)


@case
def redis_that_its_makers_end(server):
    """8.8 is no choice any more. Who names it hears why, and the installation can go on with it."""
    said = "The makers of Redis end 8.8 on 29 January 2027. The better choice\n  is 8.12 or 8.2.\n"
    screen = server.start("--redis-version", "8.8", PRETEND_FAIL="tools")
    screen.wait("  PostgreSQL\n")
    server.save(screen, "redis-8.8")
    lines_with(screen, f"\n\n  {said}\n  PostgreSQL\n")
    for question in ("PostgreSQL", "PgBouncer", "Terminal", "System updates", "Ready"):
        screen.wait(f"  {question}\n  ")
        screen.type(ENTER)
    assert screen.finish() == 1
    lines_with(screen, "✓ Redis 8.8")
    assert server.log.read_text().count("29 January 2027") == 1
    again = server.start("--yes")
    assert again.finish() == 0, again.text()
    assert server.journal()["redis_version"] == "8.8" and "29 January" not in again.raw, again.text()
    server.check(screen, again)


@case
def every_option_and_no_question(server):
    screen = server.start(*EXPLICIT)
    assert screen.finish() == 0, screen.text()
    assert server.journal()["system_update"] == "no" and "System upd" not in screen.raw
    lines_with(screen, LINK)
    server.check(screen)


@case
def an_option_is_missing(server):
    screen = server.start("--non-interactive", "--mode", "fresh-postgres", "--redis-mode", "fresh", "--pgbouncer-mode", "fresh")
    assert screen.finish() == 1
    lines_with(screen, "--postgres-version is required")
    screen = server.start("--yes", "--terminal", "maybe")
    assert screen.finish() == 1
    lines_with(screen, "unsupported --terminal maybe")


@case
def without_a_terminal(server):
    run = subprocess.run(["setsid", "-w", "/bin/bash", "-p", server.script, "--yes"], stdin=subprocess.DEVNULL, capture_output=True, text=True,
                         env={name: value for name, value in {**os.environ, **server.env}.items() if value is not None}, timeout=60)
    assert run.returncode == 0, run.stdout + run.stderr
    assert "setup#" not in run.stdout + run.stderr and "\x1b" not in run.stdout, run.stdout
    assert "This command shows the link that creates your account:" in run.stdout and "redgres setup-link" in run.stdout, run.stdout
    assert "[3/8] Redis 8.12" in run.stdout and "[4/8] PostgreSQL 19" in run.stdout, run.stdout
    server.check()
    run = subprocess.run(["setsid", "-w", "/bin/bash", "-p", server.script], stdin=subprocess.DEVNULL, capture_output=True, text=True,
                         env={name: value for name, value in {**os.environ, **server.env, "REDGRES_INSTALL_STATE_DIR": str(server.dir / "other")}.items()
                              if value is not None}, timeout=60)
    assert run.returncode == 1 and "There is no terminal to ask the questions in" in run.stderr, run.stderr


@case
def output_into_a_file(server):
    file = server.dir / "out.txt"
    server.env["REAL_SCRIPT"] = server.script
    screen = Terminal(["/bin/bash", "-c", f'/bin/bash -p "$REAL_SCRIPT" --yes >"{file}" 2>&1'], env=server.env)
    assert screen.finish() == 0, screen.text() + file.read_text()
    lines_with(screen, LINK)
    text = file.read_text()
    assert "setup#" not in text and "\x1b" not in text and "Redgres 1.5.0 is ready" in text, text
    server.check(screen)


@case
def everything_visible(server):
    screen = server.start("--yes", "--verbose", rows=400, cols=200)
    assert screen.finish() == 0, screen.text()
    lines_with(screen, "[1/8] System updates", "what apt-get says", "Redgres 1.5.0 is ready", LINK)
    assert "%" not in screen.text()
    server.check(screen)


@case
def the_terminal_of_the_console(server):
    screen = server.start("--yes", "--terminal", "yes")
    # No word of the screen says that it installs: on a fast machine each is over before it is drawn.
    end = time.monotonic() + 60
    while not (server.box / "apt.log").exists():
        assert time.monotonic() < end and screen.status is None, screen.text()
        screen.read(time.monotonic() + 0.1)
    screen.type(ENTER)
    screen.wait("Waiting for your account")
    server.save(screen, "waiting-for-account")
    # Whoever waits here needs the link, also on a terminal of 24 rows.
    lines_with(screen, LINK, "Ctrl+C ends")
    # Neither this nor the Enter before is a try: nobody was asked yet.
    screen.type("early\r")
    (server.box / "owner").touch()
    screen.wait("Redgres password:")
    time.sleep(0.5)
    screen.type("wrong\r")
    screen.wait("  That is not the password of the account")
    time.sleep(0.3)
    assert screen.text().count("That is not the password") == 1, screen.text()
    screen.type("right\r")
    assert screen.finish() == 0, screen.text()
    server.save(screen, "terminal-on")
    lines_with(screen, "\n  Terminal          On")
    assert "right" not in screen.raw and "wrong" not in screen.raw, "the password was visible"
    assert (server.box / "terminal-on").exists()
    server.check(screen)


@case
def ctrl_c_while_it_waits_for_the_account(server):
    screen = server.start("--yes", "--terminal", "yes")
    screen.wait("Waiting for your account")
    screen.type(CTRL_C)
    assert screen.finish() == 0, screen.text()
    lines_with(screen, LINK, "The terminal stays off. This turns it on:", "redgres terminal on")
    assert server.journal()["state"] == "complete"
    server.check(screen)


@case
def a_restore_of_everything_does_not_wait_for_the_account(server):
    order = server.box / "order.json"
    screen = server.start("--yes", "--terminal", "yes", REDGRES_RESTORE_ORDER_FILE=str(order))
    screen.wait("Waiting for your account")
    order.touch()
    assert screen.finish(20) == 0, screen.text()
    lines_with(screen, LINK, "The terminal stays off. This turns it on:", "redgres terminal on")
    server.check(screen)


@case
def a_release_without_the_restore_of_everything(server):
    program = server.box / "redgres"
    program.write_text(program.read_text().replace("restore [FILE]", ""))
    screen = server.start("--yes")
    assert screen.finish() == 0, screen.text()
    lines_with(screen, LINK, "Another link")
    assert "From a backup" not in screen.text()
    server.check(screen)


@case
def the_account_is_there(server):
    (server.box / "owner").touch()
    screen = server.start("--yes")
    assert screen.finish() == 0, screen.text()
    server.save(screen, "account-kept")
    lines_with(screen, "Your account was kept. Sign in:\n  http://203.0.113.10:8989\n")
    assert "setup-link" not in screen.text() and "From a backup" not in screen.text()
    server.check(screen)


@case
def nobody_knows_the_address(server):
    screen = server.start("--yes", SSH_CONNECTION=None)
    assert screen.finish() == 0, screen.text()
    server.save(screen, "through-ssh")
    lines_with(screen, "opens through SSH only", "  ssh -L 8790:127.0.0.1:8790 root@203.0.113.10\n", "http://127.0.0.1:8790/setup#")
    assert server.journal()["bootstrap_from"] == "127.0.0.1"
    server.check(screen)


@case
def the_address_is_asked_for(server):
    screen = server.start("--postgres-version", "18", "--redis-version", "8.2", "--pgbouncer-mode", "fresh", "--terminal", "no",
                          "--system-update", "no", SSH_CONNECTION=None)
    screen.wait("Your address")
    server.save(screen, "address")
    screen.type("10.0.0.0/8\r")
    screen.wait("One address, like 198.51.100.24")
    screen.type("198.51.100.7\r")
    screen.wait("  To change an answer")
    lines_with(screen, "    PostgreSQL        18\n", "    Your address      198.51.100.7\n")
    server.save(screen, "address-ready")
    # One digit is missing, and nobody else could open the first page.
    screen.type("y" + ENTER)
    screen.wait("browse with. With an")
    screen.type("10" + ESCAPE)
    time.sleep(0.3)
    screen.type(ESCAPE)
    screen.wait("  To change an answer")
    lines_with(screen, "    Your address      198.51.100.7\n")
    screen.type("y" + ENTER)
    time.sleep(0.5)
    screen.type("198.51.100.77\r")
    screen.wait("    Your address      198.51.100.77\n")
    screen.type(ENTER)
    assert screen.finish() == 0, screen.text()
    lines_with(screen, "198.51.100.77.", "Open or copy this link. It works once, for ")
    server.check(screen)


@case
def the_address_in_a_narrow_window(server):
    """Who confirms an address sees all of it, and an empty line takes it away again."""
    screen = server.start("--terminal", "no", "--system-update", "no", cols=44, SSH_CONNECTION=None)
    for question in ("PostgreSQL", "Redis", "PgBouncer"):
        screen.wait(f"  {question}\n")
        screen.type(ENTER)
    screen.wait("Your address")
    screen.type("2001:db8:1111:2222:3333:4444:5:6\r")
    screen.wait("  To change an answer")
    lines_with(screen, "\n    2001:db8:1111:2222:3333:4444:5:6\n")
    # The address begins with a digit, and a letter still finds its row.
    screen.type("c")
    screen.wait("› Cancel")
    screen.type(UP + ENTER)
    screen.wait("browse with. With an")
    screen.type(ENTER)
    screen.wait("none, through SSH only")
    screen.type(ENTER)
    assert screen.finish() == 0, screen.text()
    assert server.journal()["bootstrap_from"] == "127.0.0.1", server.journal()
    server.check(screen)


@case
def another_pgbouncer_is_here(server):
    """An option said that it stays, so the first look passed it over. The list can change that."""
    screen = server.start("--pgbouncer-mode", "disabled", PRETEND_INSTALLED="pgbouncer")
    for question in ("PostgreSQL", "Redis", "Terminal", "System updates"):
        screen.wait(f"  {question}\n")
        screen.type(ENTER)
    screen.wait("  To change an answer")
    screen.type(DOWN * 3 + ENTER)
    screen.wait("› No")
    screen.type("y" + ENTER)
    screen.wait("    PgBouncer         Yes\n")
    screen.type(ENTER)
    assert screen.finish() == 1
    assert "pgbouncer is already installed" in " ".join(screen.text().split()), screen.text()
    assert not server.journal()
    server.check(screen)


@case
def warnings_that_apply(server):
    (server.box / "reboot-required").touch()
    screen = server.start(*EXPLICIT, SSH_CONNECTION="2001:db8::7 5000 2001:db8::1 22")
    assert screen.finish() == 0, screen.text()
    server.save(screen, "warnings")
    lines_with(screen, "! Your address is IPv6 (2001:db8::7)", "! The updates want a restart of the server.")
    server.check(screen)


@case
def a_release_without_the_link(server):
    screen = server.start("--yes", "--terminal", "yes")
    assert screen.finish() == 0, screen.text()
    lines_with(screen, "Sign in:\n  http://203.0.113.10:8989\n", "Password          canary-owner-pass")
    assert not (server.box / "server").exists(), "a server was started to ask for its options"
    lines_with(screen, "The terminal is on, behind the same password.")
    assert (server.box / "terminal-on").exists()
    server.check(screen)


def run(name):
    env = {"PRETEND_OLD": "1"} if name == "a_release_without_the_link" else {}
    server, began = Server(name, **env), time.monotonic()
    try:
        CASES[name](server)
        return name, "", time.monotonic() - began
    except Exception:
        log = server.log.read_text()[-1500:] if server.log.exists() else "(no log)"
        return name, f"{traceback.format_exc()}\nThe log ends with:\n{log}", time.monotonic() - began
    finally:
        server.remove()


def main():
    names = sys.argv[1:] or list(CASES)
    failed = 0
    # They mostly wait, so several at once are no load.
    with multiprocessing.Pool(min(6, len(names))) as pool:
        for name, problem, seconds in pool.imap(run, names, chunksize=1):
            print(f"{'not ok' if problem else 'ok'} - {name.replace('_', ' ')} ({seconds:.0f}s)", flush=True)
            if problem:
                failed += 1
                print("   " + problem.replace("\n", "\n   "), flush=True)
    sys.exit(f"{failed} of {len(names)} failed" if failed else 0)


if __name__ == "__main__":
    main()
