#!/usr/bin/env python3
"""Asks the makers whether this project still uses their newest versions.

    check-versions.py            every week (versions.yml): PostgreSQL or Redis that is behind
                                 is an error
    check-versions.py --release  before a release (release.yml): only a missing patch is one. A
                                 new major or series, or the end of the support of one, is a
                                 warning, because a release that closes a hole must not wait
                                 for that work

It ends with 0 without an error, with 1 with one, and with 2 when a maker did not answer whose
answer could be an error: then nobody knows. pgAdmin and Redis Insight are never more than a
notice. GITHUB_TOKEN is used when it is set, for the hourly limit of GitHub.
"""
import argparse
import http.client
import json
import os
import re
import sys
import time
import urllib.error
import urllib.request
from datetime import date, datetime
from pathlib import Path
from typing import NamedTuple

ROOT = Path(__file__).resolve().parent.parent
PINS = "deploy/lib/pins.sh"
RELEASE = "internal/release/release.go"
POSTGRES = "https://www.postgresql.org/versions.json"
REDIS = "https://api.github.com/repos/redis/redis/releases?per_page=100&page="
REDIS_ENDS = "https://redis.io/docs/latest/operate/oss_and_stack/install/version-mgmt/index.html.md"
TAGS = "https://hub.docker.com/v2/repositories/{}/tags?page_size=100"
# No new server gets these, and those that have one keep it. Their end is known (ADR-026).
KEPT = ("Redis 8.8",)
# What reading an answer raises when it is not what it was when this was written.
UNREADABLE = (AttributeError, LookupError, TypeError, ValueError)


class NoAnswer(Exception):
    pass


class Line(NamedTuple):
    """A major of PostgreSQL or a series of Redis, as its makers describe it."""
    newest: str
    since: date
    until: str
    ended: bool
    closes: str = "0"  # the newest version that closes a hole


def numbers(version):
    """To compare versions: 8.12 is newer than 8.8, and 9.20 is the same as 9.20.0."""
    return (*map(int, version.split(".")), 0, 0)[:3]


def line_of(version):
    return version.rpartition(".")[0]


def ask(url):
    request = urllib.request.Request(url, headers={"User-Agent": "check-versions"})
    token = os.environ.get("GITHUB_TOKEN")
    if token and url.startswith("https://api.github.com/"):
        # Unredirected, so that it never goes to another server.
        request.add_unredirected_header("Authorization", f"Bearer {token}")
    for pause in (2, 5, 0):
        try:
            with urllib.request.urlopen(request, timeout=30) as answer:
                return answer.read().decode()
        except urllib.error.HTTPError as error:
            why = f"HTTP {error.code}"
        except (OSError, http.client.HTTPException) as error:
            why = getattr(error, "reason", None) or type(error).__name__
        time.sleep(pause)
    raise NoAnswer(why)


def postgres(majors, today):
    """The newest major that is final, and what there is to know about ours."""
    entries = {entry["major"]: entry for entry in json.loads(ask(POSTGRES))}
    # A beta is never the current one.
    [newest] = [major for major, entry in entries.items() if entry["current"]]
    lines = {}
    for major in majors:
        entry = entries[major]
        since, end = date.fromisoformat(entry["relDate"]), date.fromisoformat(entry["eolDate"])
        lines[major] = Line(f"{major}.{int(entry['latestMinor'])}", since, str(end), end < today or not entry["supported"])
    return newest, lines


def redis_ends(series, today):
    """Until when the makers support each of our series, and whether that is over."""
    rows = [[cell.strip(" *") for cell in row.strip("| ").split("|")] for row in ask(REDIS_ENDS).splitlines() if row.startswith("|")]
    [head] = [row for row in rows if "EOL Date" in row]
    said = {row[head.index("Version")]: row[head.index("EOL Date")] for row in rows}
    ends = {}
    for name, number in ((f"Redis {number}", number) for number in series):
        # The makers take a series off the page some time after its end.
        if name in KEPT and name not in said:
            continue
        text = said[name]
        end = None if text == "TBD" else datetime.strptime(text, "%B %d, %Y").date()
        ends[number] = (str(end), end < today) if end else ("not set yet", False)
    return ends


def redis(series, ends):
    """The newest series that is final, and what there is to know about ours."""
    final = {}
    for page in range(1, 20):
        entries = json.loads(ask(f"{REDIS}{page}"))
        for entry in entries:
            version = entry["tag_name"]
            if re.fullmatch(r"\d+\.\d+\.\d+", version) and not entry["prerelease"] and not entry["draft"]:
                final.setdefault(line_of(version), {})[version] = entry
        if len(entries) < 100:
            break
    lines = {}
    for number in series:
        versions = final[number]
        newest = max(versions, key=numbers)
        # In any spelling: the notes of 8.2.9 say "Security fixes" and nowhere SECURITY.
        closing = [version for version, entry in versions.items() if re.search("security", entry["body"] or "", re.I)]
        since = date.fromisoformat(versions[newest]["published_at"][:10])
        lines[number] = Line(newest, since, *ends.get(number, ("?", False)), max(closing, key=numbers, default="0"))
    return max(final, key=numbers), lines


def newest_tag(repository):
    tags = [tag["name"] for tag in json.loads(ask(TAGS.format(repository)))["results"]]
    # Not "latest", "9", a day, or the image for one processor. Of 9.20 and 9.20.0 the longer one.
    return max((tag for tag in tags if re.fullmatch(r"\d+\.\d+(\.\d+)?", tag)), key=lambda tag: (numbers(tag), len(tag)))


def used():
    """What this project uses. The first major and the first series are the default."""
    go, pins = ((ROOT / name).read_text(encoding="utf-8") for name in (RELEASE, PINS))

    def listed(start):
        return re.search(rf"^var {re.escape(start)}\{{(.*?)\}}", go, re.M | re.S)[1]

    def images(text, name, order):
        found = {line_of(version): version for version in re.findall(rf"[\"']{name}:([\d.]+)@sha256:", text)}
        return {number: found[number] for number in order}

    majors = re.findall(r"\d+", listed("PostgreSQLMajors = []int"))
    series = re.findall(r'"([\d.]+)"', listed("redisSeries = []string"))
    safe = dict(re.findall(r'"([\d.]+)":\s*"([\d.]+)"', listed("redisSafe = map[string]string")))
    tools = {name: re.search(rf"'{name}:([\d.]+)@sha256:", pins)[1] for name in ("dpage/pgadmin4", "redis/redisinsight")}
    if not majors or not series:
        raise ValueError("a list is empty")
    return images(go, "postgres", majors), images(pins, "redis", series), {number: safe[number] for number in series}, tools


class Check:
    def __init__(self, release):
        self.release = release
        self.later = "warning" if release else "error"
        self.table = [("", "here", "newest", "supported until")]
        self.said = []
        self.silent = False

    def say(self, kind, message):
        self.said.append((kind, message))

    def answer(self, maker, question, *about, needed):
        try:
            return question(*about)
        except NoAnswer as why:
            problem = f"did not answer ({why})"
        except UNREADABLE:
            problem = "gave an answer that this script cannot read"
        self.silent |= needed
        self.say("error" if needed else "warning", f"{maker} {problem}, so nobody knows")

    def product(self, name, file, here, answer, safe=None):
        newest, lines = answer or (None, {})
        for number, version in here.items():
            line = lines.get(number)
            self.table.append((f"{name} {number}", version, line.newest if line else "?", line.until if line else "?"))
            if not line:
                continue
            if numbers(version) < numbers(line.newest):
                hole = " and closes a hole" if numbers(version) < numbers(line.closes) else ""
                self.say("error", f"{name} {line.newest} is out since {line.since}{hole}, but {file} has {version}")
            if safe and numbers(safe[number]) < numbers(line.closes):
                self.say("error", f"{name} {line.closes} closes a hole, but redisSafe in {RELEASE} has {safe[number]}")
            if line.ended:
                self.say("warning" if f"{name} {number}" in KEPT else self.later, f"the support of {name} {number} has ended ({line.until})")
        default = next(iter(here))
        if newest and numbers(newest) > numbers(default):
            self.say(self.later, f"{name} {newest} is out, but the newest one here is {default}")

    def tool(self, name, version, newest):
        behind = newest and numbers(newest) > numbers(version)
        self.table.append((name, version, newest if behind else version if newest else "?", ""))
        if behind:
            self.say("notice", f"{name} {newest} is out, {PINS} has {version}")

    def end(self):
        widths = [max(map(len, column)) for column in zip(*self.table)]
        for row in self.table:
            print("  ".join(cell.ljust(width) for cell, width in zip(row, widths)).rstrip())
        print()
        # On GitHub these stand on the page of the run, too.
        form = "::{}::{}" if os.environ.get("GITHUB_ACTIONS") == "true" else "{}: {}"
        for kind, message in self.said or [("notice", "nothing is behind")]:
            print(form.format(kind, message))
        return 2 if self.silent else 1 if any(kind == "error" for kind, _ in self.said) else 0


def main(args=None, today=None):
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("--release", action="store_true")
    check = Check(parser.parse_args(args).release)
    today = today or date.today()
    try:
        majors, series, safe, tools = used()
    except (OSError, *UNREADABLE) as error:
        print(f"check-versions.py cannot read {RELEASE} and {PINS} any more: {error!r}", file=sys.stderr)
        return 2
    check.product("PostgreSQL", RELEASE, majors, check.answer("postgresql.org", postgres, majors, today, needed=True))
    # What these two know stops no release, so their silence does not, either.
    ends = check.answer("redis.io", redis_ends, series, today, needed=not check.release) or {}
    check.product("Redis", PINS, series, check.answer("github.com/redis/redis", redis, series, ends, needed=True), safe)
    for name, repository in (("pgAdmin", "dpage/pgadmin4"), ("Redis Insight", "redis/redisinsight")):
        check.tool(name, tools[repository], check.answer(f"Docker Hub, for {name},", newest_tag, repository, needed=not check.release))
    return check.end()


if __name__ == "__main__":
    sys.exit(main())
