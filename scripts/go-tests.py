#!/usr/bin/env python3
"""Runs "go test" and says which tests were skipped, which "go test" itself keeps to itself.

    go-tests.py WHERE ARGUMENTS...  for "go test", such as ./... or -race ./internal/auth

WHERE is the kind of machine, a word of the first column of scripts/skipped-tests.txt. A test
that skips there without a line in that file fails the run, and so does a line whose test did
not skip: nobody would notice when that one stops running later.

With -v among the arguments it also prints what the tests write.
"""
import json
import os
import re
import subprocess
import sys
from fnmatch import fnmatchcase
from pathlib import Path
from typing import NamedTuple

ROOT = Path(__file__).resolve().parent.parent
LIST = ROOT / "scripts" / "skipped-tests.txt"
MODULE = "github.com/SSujitX/redgres/"
# A test that depends on the moment: a line that begins like this may have nothing to do.
SOMETIMES = "sometimes: "


class Line(NamedTuple):
    number: int
    where: list
    package: str
    test: str  # with * for any end
    reason: str


def read_list(text):
    lines = []
    for number, line in enumerate(text.splitlines(), 1):
        if not line.strip() or line.startswith("#"):
            continue
        columns = re.split(r"\s{2,}", line.strip(), maxsplit=3)
        if len(columns) != 4:
            raise ValueError(f"{LIST.name}:{number} needs four columns with two spaces between them")
        where, package, test, reason = columns
        lines.append(Line(number, where.split(","), package, test, reason))
    return lines


class Tests:
    """What "go test -json" says, event by event."""

    def __init__(self, verbose=False, say=print):
        self.verbose, self.say = verbose, say
        self.output = {}   # of a test, or of a package as (package, "")
        self.ended = {}    # pass, fail or skip
        self.skipped = {}  # and why

    def take(self, line):
        try:
            event = json.loads(line)
        except ValueError:
            event = None
        if not isinstance(event, dict):
            self.say(line.rstrip("\n"))
            return
        what = event["Action"]
        if what == "build-output":
            self.say(event["Output"].rstrip("\n"))
        if "Package" not in event:
            return
        key = event["Package"].removeprefix(MODULE), event.get("Test", "")
        if what == "output":
            text = event["Output"]
            if self.verbose and not text.startswith("=== "):
                self.say(text.rstrip("\n"))
            self.output.setdefault(key, []).append(text)
        elif what in ("pass", "fail", "skip"):
            self.ended[key] = what
            if key[1]:
                if what == "skip":
                    self.skipped[key] = self.reason(key)
                # Of a test that failed everything is shown at the end of its package.
                if what != "fail":
                    self.output.pop(key, None)
            else:
                self.end(key[0], what, event.get("Elapsed", 0))

    def reason(self, key):
        said = [text.strip() for text in self.output.get(key, ()) if not text.startswith(("=== ", "--- ")) and not text.lstrip().startswith("--- ")]
        return re.sub(r"^\S+_test\.go:\d+: |^\S+\.go:\d+: ", "", " ".join(said))

    def end(self, package, what, took):
        if what == "fail" and not self.verbose:
            # Also what did not end: the program can have died in the middle of a test.
            for key, text in self.output.items():
                if key[0] == package and self.ended.get(key) in (None, "fail"):
                    self.say("".join(text).rstrip("\n"))
        if not self.verbose and (what != "skip" or any(p == package and t for p, t in self.ended)):
            self.say(f"{'FAIL' if what == 'fail' else 'ok':4}  {package}  {took:.1f}s")
        self.output = {key: text for key, text in self.output.items() if key[0] != package}

    def judge(self, where, lines, whole):
        """What is wrong. whole: every test of the packages was asked to run."""
        wrong, here, used = [], [line for line in lines if where in line.where], set()
        for (package, test), why in sorted(self.skipped.items()):
            found = [line for line in here if line.package == package and fnmatchcase(test, line.test)]
            used.update(line.number for line in found)
            if not found:
                wrong.append(f"{package} {test} was skipped: {why or 'it does not say why'}")
        ran = {package for package, test in self.ended if test}
        for line in here:
            if line.number in used or line.package not in ran or line.reason.startswith(SOMETIMES):
                continue
            tests = [test for package, test in self.ended if package == line.package and test and fnmatchcase(test, line.test)]
            if tests:
                wrong.append(f"{LIST.name}:{line.number}: {line.package} {line.test} is not skipped here. Take \"{where}\" out of that line")
            elif whole:
                wrong.append(f"{LIST.name}:{line.number}: {line.package} has no test {line.test}")
        return wrong


def report(tests, where, lines, wrong):
    count = sum(1 for (_, test), what in tests.ended.items() if test and what == "pass")
    failed = sum(1 for (_, test), what in tests.ended.items() if test and what == "fail")
    print(f"\n{count} tests passed, {failed} failed, {len(tests.skipped)} skipped")
    rows = []
    for (package, test), why in sorted(tests.skipped.items()):
        reason = next((l.reason for l in lines if where in l.where and l.package == package and fnmatchcase(test, l.test)), "NOT IN THE LIST")
        rows.append((package, test, why, reason))
        print(f"  skipped: {package} {test}: {why}")
    summary = os.environ.get("GITHUB_STEP_SUMMARY")
    if summary:
        with open(summary, "a", encoding="utf-8") as out:
            out.write(f"### {where}: {count} tests passed, {failed} failed, {len(rows)} skipped\n\n")
            if rows:
                out.write("| Package | Skipped test | It says | Why that is all right |\n|---|---|---|---|\n")
                for row in rows:
                    out.write("| " + " | ".join(cell.replace("|", "\\|") for cell in row) + " |\n")
                out.write("\n")
    for text in wrong:
        print(f"::error::{text}" if os.environ.get("GITHUB_ACTIONS") else f"ERROR: {text}")
    if wrong:
        print(f"A test that nobody runs proves nothing. Run it in a job, or write into {LIST.relative_to(ROOT).as_posix()} why it cannot run here and where it does.")


def main(arguments):
    if len(arguments) < 2:
        sys.exit(__doc__)
    where, *rest = arguments
    lines = read_list(LIST.read_text(encoding="utf-8"))
    if not any(where in line.where for line in lines) and where not in known_places(LIST.read_text(encoding="utf-8")):
        sys.exit(f"{LIST.name} knows no place \"{where}\"")
    tests = Tests(verbose="-v" in rest, say=lambda text: print(text, flush=True))
    with subprocess.Popen(["go", "test", "-json", *(a for a in rest if a != "-v")], stdout=subprocess.PIPE, text=True,
                          encoding="utf-8", errors="replace") as go:
        for line in go.stdout:
            tests.take(line)
    whole = not any(re.match(r"--?(test\.)?(run|skip|short)\b", argument) for argument in rest)
    wrong = tests.judge(where, lines, whole)
    if not any(test for _, test in tests.ended):
        wrong.append("no test ran")
    report(tests, where, lines, wrong)
    return go.returncode or (1 if wrong else 0)


def known_places(text):
    """The head of the list explains each place in a line of its own: "#   user   ..."."""
    return re.findall(r"(?m)^#   (\w+)  ", text)


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
