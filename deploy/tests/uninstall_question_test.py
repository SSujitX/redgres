#!/usr/bin/env python3
"""The question of uninstall.sh in a real terminal. uninstall_question_test.sh makes the servers.

ARGS: FOLDER (a server for each case) SCRIPT-FOLDER [SCREENS] (where .html goes)
"""
import os
import re
import sys
import time

sys.path.insert(0, sys.argv[2])
from terminal import CTRL_C, CTRL_D, DOWN, ENTER, ESCAPE, UP, Terminal  # noqa: E402

servers, screens = sys.argv[1], sys.argv[3] if len(sys.argv) > 3 else None
failures = 0


class Screen(Terminal):
    """A command or a path is in one piece, to copy it. The terminal wraps it."""

    def __init__(self, *args, **options):
        super().__init__(*args, **options)
        self.may_wrap = ("    /", "    curl ")


def check(name, good, screen=None):
    global failures
    print(("ok - " if good else "not ok - ") + name)
    if not good:
        failures += 1
        if screen is not None:
            print("\n".join("   | " + line for line in screen.everything().splitlines()))


def run(server, *options, cols=80, rows=24, command='exec bash "$0" "$@"', **env):
    root = os.path.join(servers, server)
    environment = {"R": root, "HOME": root + "/home", "SUDO_USER": "", "REDGRES_UNINSTALL_FROM_FILE": "1", "NO_COLOR": None, **env}
    return root, Screen(["bash", "-c", command, root + "/uninstall.sh", *options], cols=cols, rows=rows, env=environment)


def save(screen, name):
    if screens:
        with open(os.path.join(screens, f"uninstall-{name}.html"), "w", encoding="utf-8") as file:
            file.write(screen.html())


def untouched(root):
    calls = open(root + "/calls", encoding="utf-8", errors="replace").read()
    changed = re.search(r"^(pg_dropcluster|apt-get(?! -s)|docker (rm|stop|rmi|compose)|userdel|groupdel|hostnamectl|systemctl (stop|disable)|ufw .*delete)", calls, re.M)
    return not changed and os.path.exists(root + "/etc/redgres/redgres.env") and os.path.exists(root + "/var/lib/redgres/redgres.db")


# The screen itself.
root, screen = run("cancel")
screen.wait("you type the name of this server")
text = screen.text()
save(screen, "question")
check("the question fits a screen of 24 lines", not screen.scrolled, screen)
check("no line is longer than the screen", max(map(len, text.splitlines())) < 80, screen)
for wanted in ("Remove Redgres", "web1", "A full removal deletes:", "PostgreSQL 18     15 databases, ", "and 1",
               "1,204 keys", "Backups           2, ", "newest 20", "pgAdmin, Redis Insight", "Docker, PostgreSQL 18, PgBouncer",
               "Stays ", "PostgreSQL 16/main (not from Redgres)", "Backups go too. Download them first in the console, or copy:",
               "/var/lib/redgres/backups", "There is no way back.", "› Cancel", "Only the console, keep the databases", "Everything"):
    check(f"the question shows: {wanted.strip()}", wanted in text, screen)
check("the vault of the console is not named", "database_console_vault" not in text, screen)
screen.type(ENTER)
check("Enter alone is Cancel, and says so with its status", screen.finish() == 1, screen)
check("and that nothing was changed", "Nothing was changed." in screen.text(), screen)
check("and nothing was changed", untouched(root), screen)
check("the cursor is back", screen.cursor, screen)

# Where there is room, the title is in a box.
root, screen = run("cancel", rows=30)
screen.wait("you type the name of this server")
save(screen, "question-boxed")
lines = screen.text().split("\n")
check("a higher screen has the title in a box", lines[0] == lines[4] == "" and lines[1] == "  ╭" + "─" * 63 + "╮" and lines[3] == "  ╰" + "─" * 63 + "╯" and
      lines[2].startswith("  │   REDGRES  Uninstall ") and "web1 · " in lines[2] and lines[2].endswith("   │") and len(lines[2]) == 67, screen)
check("and still shows the whole question", not screen.scrolled and "› Cancel" in screen.text(), screen)
screen.type(ENTER)
screen.finish()

root, screen = run("wrong-name")
screen.wait("Everything")
screen.type(DOWN + DOWN)
screen.type(ENTER)
screen.wait("type the name of this server: web1")
save(screen, "name")
screen.type("web2" + ENTER)
check("another name cancels", screen.finish() == 1 and "That is not the name of this server." in screen.text(), screen)
check("and changes nothing", "Nothing was changed." in screen.text() and untouched(root), screen)

root, screen = run("no-name")
screen.wait("Everything")
screen.type("3" + ENTER)
screen.wait("type the name of this server")
screen.type(ENTER)
check("an empty name cancels as well", screen.finish() == 1 and untouched(root), screen)

# Typed while the server is looked at: nobody has seen the question yet.
root, screen = run("early")
screen.wait("Looking at this server")
screen.type("2" + ENTER)
screen.wait("you type the name of this server")
time.sleep(0.5)
check("what was typed before the question is no answer to it", "› Cancel" in screen.text() and untouched(root), screen)
screen.type("c" + "e")
screen.wait("› Everything")
screen.type("o")
screen.wait("› Only the console")
screen.type("c" + ENTER)
check("a letter chooses the answer that begins with it", screen.finish() == 1 and untouched(root), screen)

# The question asks on the terminal, also when the input of the script is something else.
root, screen = run("early", command='exec bash "$0" "$@" </dev/null')
screen.wait("Looking at this server")
screen.type("2" + ENTER)
screen.wait("you type the name of this server")
time.sleep(0.5)
check("nor when the input is not the terminal", "› Cancel" in screen.text() and untouched(root), screen)
screen.type(ENTER)
check("where Enter alone is Cancel too", screen.finish() == 1 and untouched(root), screen)

root, screen = run("early", TERM="dumb", rows=70, cols=300)
screen.wait("Remove Redgres")
time.sleep(0.3)
screen.type("2" + ENTER)
screen.wait("Number [1]:")
time.sleep(0.5)
check("nor in a plain terminal", untouched(root), screen)
screen.type(ENTER)
check("which then takes the answer", screen.finish() == 1 and untouched(root), screen)

root, screen = run("early", TERM="dumb", rows=70, cols=300)
screen.wait("Remove Redgres")
time.sleep(0.3)
screen.type(CTRL_D)
check("and does not wait when nobody can answer", screen.finish(30) == 1 and untouched(root), screen)

for case, keys in (("interrupt-list", ""), ("interrupt-name", UP + ENTER)):
    root, screen = run(case)
    screen.wait("you type the name")
    if keys:
        screen.type(keys)
        screen.wait("type the name of this server:")
    time.sleep(0.2)
    screen.type(CTRL_C)
    check(f"Ctrl+C at the question ends it ({case})", screen.finish(10) == 130, screen)
    check(f"and changes nothing ({case})", "Nothing was changed." in screen.text() and untouched(root), screen)
    check(f"and gives the terminal back ({case})", screen.cursor, screen)

# Everything, with the whole way to the end.
root, screen = run("everything")
screen.wait("Everything")
check("a clone of the repository is named before it goes", "clone " + root + "/home/redgres" in re.sub(r"\s+", " ", screen.text()), screen)
screen.type(ESCAPE)
time.sleep(0.2)
screen.type("3" + ENTER)
screen.wait("type the name of this server")
screen.type("web1" + ENTER)
status = screen.finish(120)
save(screen, "end")
text = screen.everything()
check("the right name removes everything", status == 0 and not os.path.exists(root + "/etc/redgres") and not os.path.exists(root + "/var/lib/redgres"), screen)
for wanted in ("✓ Console stopped", "✓ Services and firewall", "✓ Redis and the other containers", "✓ PostgreSQL", "✓ Programs",
               "✓ Files, accounts and settings", "  │   ✓ Redgres is gone from this server ", "Stays "):
    check(f"the end shows: {wanted.strip()}", wanted in text, screen)
check("and the clone is gone", not os.path.exists(root + "/home/redgres"), screen)
check("the times end where the title ends", len({len(line) for line in text.splitlines() if re.match("  ✓ ", line)} | {len(text.splitlines()[1])}) == 1, screen)
check("a mark turned while it worked", any(mark in screen.raw for mark in "⠋⠙⠹⠸"), screen)
check("and none is left", not any(mark in screen.text() for mark in "⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏"), screen)

# Only the console.
root, screen = run("console")
screen.wait("Everything")
screen.type("2" + ENTER)
status = screen.finish(120)
save(screen, "only-the-console")
text = screen.text()
check("only the console: it goes, and the data stays", status == 0 and not os.path.exists(root + "/opt/redgres") and
      os.path.exists(root + "/home/redgres") and os.path.exists(root + "/var/lib/redgres/redgres.db") and os.path.exists(root + "/var/lib/postgresql/18/main/PG_VERSION"), screen)
flat = re.sub(r"\s+", " ", text)
for wanted in ("✓ The console is gone", "The databases still run:", "PostgreSQL 18 127.0.0.1:5432", "PostgreSQL 16 127.0.0.1:5433", "Redis 127.0.0.1:6380",
               "No backup is made any more.", "| sudo bash -s -- --app-only"):
    check(f"only the console: the end shows: {wanted}", wanted in flat, screen)

# Interrupted in the middle: honest, and the next run finishes.
root, screen = run("cut")
screen.wait("Everything")
screen.type("3" + ENTER)
screen.wait("type the name of this server")
screen.type("web1" + ENTER)
screen.wait("✓ Redis and the other containers", 60)
time.sleep(0.5)
screen.type(CTRL_C)
status = screen.finish(60)
save(screen, "stopped")
text = screen.everything()
check("Ctrl+C in the middle stops it", status == 130, screen)
check("and says where, and how to finish", "Stopped in the middle, at: PostgreSQL" in text and "The same command again finishes it:" in text, screen)
check("and does not claim that nothing was changed", "Nothing was changed." not in text and "is gone from this server" not in text, screen)
os.remove(root + "/slow")
root, screen = run("cut", "-y")
check("the second run finishes", screen.finish(120) == 0 and "✓ Redgres is gone from this server" in screen.text(), screen)
check("and nothing is left", not any(os.path.exists(root + path) for path in ("/etc/redgres", "/var/lib/redgres", "/var/lib/redgres-install", "/var/lib/postgresql/18/main")), screen)

# A failure shows the end of the log and keeps it.
root, screen = run("fails", "-y", cols=160)
status = screen.finish(120)
save(screen, "failed")
text = screen.everything()
found = re.search(r"All of it: (\S*/tmp/redgres-uninstall-log\.\w+/log)", text)
check("what fails has its own mark", status == 1 and "✗ Programs" in text, screen)
check("and the end of the log is there, without a password", "returned an error code" in text and "secret-canary" not in text, screen)
check("and the log stays, for root only", bool(found) and os.path.exists(found[1]) and oct(os.stat(os.path.dirname(found[1])).st_mode)[-3:] == "700", screen)

# Narrow, without colours, and a terminal that can draw nothing.
root, screen = run("cancel", cols=44, rows=50)
screen.wait("Everything")
save(screen, "narrow")
text = screen.text()
check("a narrow terminal breaks lines between words", max(map(len, text.splitlines())) <= 44 and "database_console" not in text, screen)
check("and loses no text", "There is no way back." in text and "/var/lib/redgres/backups" in text.replace("\n", ""), screen)
screen.type(ENTER)
screen.finish()
root, screen = run("cancel", cols=40, rows=50)
screen.wait("Everything")
before = screen.text()
first, second = "  › Cancel\n    Only the console, keep the data…\n    Everything", "    Cancel\n  › Only the console, keep the data…\n    Everything"
for key, rows in ((DOWN, second), (UP, first), (DOWN, second)):
    screen.type(key)
    screen.wait(rows)
save(screen, "narrowest")
check("on 40 columns the list stays in its place", screen.text() == before.replace(first, second), screen)
screen.type(UP + ENTER)
screen.finish()
root, screen = run("cancel", NO_COLOR="1")
screen.wait("Everything")
check("NO_COLOR leaves the colours out", not re.search(r"\x1b\[3[0-9]m", screen.raw), screen)
screen.type(ENTER)
screen.finish()
for name, answer, status in (("cancel", ENTER, 1), ("wrong-name", "3" + ENTER + "web2" + ENTER, 1), ("plain", "3" + ENTER + "web1" + ENTER, 0)):
    root, screen = run(name, TERM="dumb", rows=70, cols=300)
    screen.wait("Number [1]:")
    screen.type(answer.split(ENTER)[0] + ENTER)
    if answer.count(ENTER) > 1:
        screen.wait("Server name:")
        screen.type(answer.split(ENTER)[1] + ENTER)
    check(f"a plain terminal asks with numbers ({name})", screen.finish(120) == status and "\x1b" not in screen.raw, screen)
    check(f"and does what was said ({name})", os.path.exists(root + "/etc/redgres") == (status == 1), screen)

# The list alone.
root, screen = run("cancel", "--list", rows=60)
check("--list names every package and changes nothing", screen.finish() == 0 and "containerd" in screen.text() and untouched(root), screen)

# Not installed.
root, screen = run("nothing")
screen.wait("Redgres is not on this server.")
screen.type(ENTER)
check("without Redgres the question is only about what is left", screen.finish() == 1 and "Everything" not in screen.text(), screen)
check("and names a clone", root + "/home/redgres" in screen.text().replace("\n", ""), screen)

sys.exit(1 if failures else 0)
