#!/usr/bin/env python3
"""CHANGELOG.md is the one source for what a release says about itself.

    changelog.py commits                       the commits since the last release, to write the notes from
    changelog.py check                         says whether "Unreleased" is ready to be released
    changelog.py release VERSION DATE          turns "Unreleased" into this version
    changelog.py notes VERSION TAG [PREV_TAG]  the text of the GitHub release, with every commit
    changelog.py page FILE                     fills site/changelog/index.html with all releases

The release workflow runs the last four (docs/TESTING.md). The console shows the text of
the GitHub release, too, and knows its form: a short summary, sections, then <details>.
"""
import html
import os
import re
import subprocess
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
FILE = ROOT / "CHANGELOG.md"
REPO = "https://github.com/SSujitX/redgres"
RAW = "https://raw.githubusercontent.com/SSujitX/redgres/master"
SECTIONS = ["Upgrade notes", "Added", "Changed", "Fixed", "Security", "Removed"]
HEADING = re.compile(r"^## (\d+\.\d+\.\d+) \((\d{4}-\d{2}-\d{2})\)$")
KINDS = [
    ("New", ("feat",)),
    ("Fixed", ("fix",)),
    ("Faster", ("perf",)),
    ("Reworked", ("refactor",)),
    ("Tests", ("test",)),
    ("Documentation", ("docs",)),
    ("Build and release", ("build", "ci", "chore", "style")),
    ("Other", ()),
]
# GitHub refuses a text above 125,000 characters.
MOST = 120_000


def stop(message):
    sys.exit(f"CHANGELOG.md: {message}")


def git(*args):
    return subprocess.run(["git", "-C", str(ROOT), *args], check=True, capture_output=True, encoding="utf-8").stdout


def parts():
    """The headings of level two with the lines below them, in the order of the file."""
    found, lines = [], None
    for line in FILE.read_text(encoding="utf-8").splitlines():
        if line.startswith("## "):
            lines = []
            found.append((line, lines))
        elif lines is not None:
            lines.append(line)
    return found


def read(name, lines):
    """The summary and the sections of one version. Stops at what would be lost."""
    summary, sections, section = [], {}, None
    for line in lines:
        if line.startswith("### "):
            section = line[4:].strip()
            if section not in SECTIONS:
                stop(f'{name}: "{section}" is none of {", ".join(SECTIONS)}')
            if section in sections:
                stop(f'{name}: "{section}" is there twice')
            sections[section] = []
        elif line.startswith("- ") and section:
            sections[section].append(line[2:].strip())
        elif line.strip() and section is None and not line.startswith("- "):
            summary.append(line.strip())
        elif line.strip():
            stop(f"{name}: a point is one line that starts with a hyphen, not: {line[:60]}")
    return " ".join(summary), {title: sections[title] for title in SECTIONS if sections.get(title)}


def releases():
    for heading, lines in parts():
        if match := HEADING.match(heading):
            yield match[1], match[2], *read(match[1], lines)


def unreleased():
    for heading, lines in parts():
        if heading == "## Unreleased":
            return read("Unreleased", lines)
    stop('there is no "## Unreleased"')


def check():
    summary, sections = unreleased()
    if not sections:
        stop('"Unreleased" is empty: write what the release brings (changelog.py commits)')
    if not summary:
        stop('"Unreleased" needs one to three sentences above its first section: what this release is about')
    if len(summary) > 600:
        stop(f"the summary has {len(summary)} characters; it is the first thing people read, 600 are enough")


def release(version, date):
    if not HEADING.match(f"## {version} ({date})"):
        stop(f"{version} ({date}) is no version with a date")
    known = [name for name, *_ in releases()]
    if version in known:
        # Written by hand already, for a first release.
        if any(unreleased()):
            stop(f'{version} is there already, and "Unreleased" is not empty')
        return
    check()
    text = FILE.read_text(encoding="utf-8")
    FILE.write_bytes(text.replace("## Unreleased\n", f"## Unreleased\n\n## {version} ({date})\n", 1).encode())


def commits(since, until="HEAD"):
    """The commits of each kind, newest first, without those that only raise the version."""
    kinds = {title: [] for title, _ in KINDS}
    for line in git("log", "--no-merges", "--format=%H%x09%s", f"{since}..{until}" if since else until).splitlines():
        sha, subject = line.split("\t", 1)
        if subject.startswith("chore(release):"):
            continue
        kind = re.match(r"(\w+)(\([^)]*\))?!?: ", subject)
        title = next((title for title, names in KINDS if kind and kind[1] in names), "Other")
        kinds[title].append((sha, subject))
    return {title: found for title, found in kinds.items() if found}


def plain(text):
    """The subject of a commit, so that GitHub neither formats it nor tells @somebody."""
    text = html.escape(text, quote=False).replace("@", "@&#8203;")
    return re.sub(r"([\\`*_\[\]|~])", r"\\\1", text)


def linked(text, tag):
    """The links into the repository, as they were in this release."""
    return re.sub(r"\]\((?!https?:|#)", f"]({REPO}/blob/{tag}/", text)


def notes(version, tag, previous=""):
    found = next(((summary, sections) for name, _, summary, sections in releases() if name == version), None)
    if not found:
        stop(f"{version} has no section")
    summary, sections = found
    out = [linked(summary, tag), ""] if summary else []
    for title, points in sections.items():
        out += [f"### {title}", "", *(f"- {linked(point, tag)}" for point in points), ""]
    end = [
        "---", "", "### Install", "", "Everything on a new server:", "",
        "```bash", f"curl -fsSL {RAW}/install.sh | sudo bash", "```", "", "Update a server that has Redgres:", "",
        "```bash", f"curl -fsSL {RAW}/upgrade.sh | sudo bash", "```", "",
        f"[All releases](https://redgres.com/changelog/) · `redgres_{version}_linux_amd64.tar.gz`, the list of its parts (`redgres_{version}_sbom.cdx.json`) and `SHA256SUMS` are below.",
    ]
    made = subprocess.run(["git", "-C", str(ROOT), "rev-parse", "-q", "--verify", f"refs/tags/{tag}"], capture_output=True).returncode == 0
    kinds = commits(previous, tag if made else "HEAD")
    count = sum(map(len, kinds.values()))
    if count:
        since = f" since {previous.removeprefix('v')}" if previous else ""
        all_of_them = f"{REPO}/compare/{previous}...{tag}" if previous else f"{REPO}/commits/{tag}"
        out += ["<details>", f"<summary><b>All {count} {'commit' if count == 1 else 'commits'}{since}</b></summary>", ""]
        room = MOST - len("\n".join(out + end)) - 400
        for title, list_ in kinds.items():
            lines = [f"**{title} ({len(list_)})**", "", *(f"- **[{sha[:8]}]({REPO}/commit/{sha})** {plain(subject)}" for sha, subject in list_), ""]
            size = len("\n".join(lines)) + 1
            if size > room:
                out += [f"**{title} ({len(list_)})** are too many for this page.", ""]
                continue
            room -= size
            out += lines
        out += [f"**[Compare the code]({all_of_them})**", "", "</details>", ""]
    print("\n".join(out + end))


def spans(text, tag):
    """A point as HTML: code, bold and links, everything else as it is written."""
    out, at = [], 0
    for match in re.finditer(r"`([^`]+)`|\*\*([^*]+)\*\*|\[([^\]]+)\]\(([^)\s]+)\)", linked(text, tag)):
        out.append(html.escape(match.string[at:match.start()], quote=False))
        code, bold, label, link = match.groups()
        if code:
            out.append(f"<code>{html.escape(code, quote=False)}</code>")
        elif bold:
            out.append(f"<strong>{html.escape(bold, quote=False)}</strong>")
        else:
            if not link.startswith("https://"):
                stop(f"a link has to start with https://, not {link}")
            out.append(f'<a href="{html.escape(link)}">{spans(label, tag)}</a>')
        at = match.end()
    out.append(html.escape(linked(text, tag)[at:], quote=False))
    return "".join(out)


def day(date):
    months = "January February March April May June July August September October November December".split()
    year, month, number = date.split("-")
    return f"{int(number)} {months[int(month) - 1]} {year}"


def page(file):
    begin, end = "<!-- releases: scripts/changelog.py -->", "<!-- /releases -->"
    text = Path(file).read_text(encoding="utf-8")
    if text.count(begin) != 1 or text.count(end) != 1:
        sys.exit(f"{file}: needs {begin} and {end} once")
    out = []
    for place, (version, date, summary, sections) in enumerate(releases()):
        tag, name = f"v{version}", f"v{version.replace('.', '-')}"
        out += [
            f'<section class="row page release" aria-labelledby="{name}">',
            '<div class="words">',
            f'<h2 id="{name}">{version}</h2>',
            f'<p><time datetime="{date}">{day(date)}</time></p>',
            f'<p><a href="{REPO}/releases/tag/{tag}">Download and every commit</a></p>',
            "</div>",
            '<div class="about">',
        ]
        if summary:
            out.append(f'<p class="release-summary">{spans(summary, tag)}</p>')
        for title, points in sections.items():
            opened = " open" if place == 0 or title == "Upgrade notes" else ""
            label = "Before you upgrade" if title == "Upgrade notes" else title
            out.append(f'<details{opened}><summary>{label} <span class="count">{len(points)}</span></summary><ul>')
            out += [f"<li>{spans(point, tag)}</li>" for point in points]
            out.append("</ul></details>")
        out += ["</div>", "</section>"]
    if not out:
        stop("there is no release yet")
    before, rest = text.split(begin)
    Path(file).write_bytes((before + begin + "\n" + "\n".join(out) + "\n" + end + rest.split(end)[1]).encode())


def show_commits():
    last = git("describe", "--tags", "--abbrev=0").strip()
    print(f"Since {last}:")
    for title, found in commits(last).items():
        print(f"\n{title} ({len(found)})")
        for sha, subject in found:
            print(f"  {sha[:8]} {subject}")


COMMANDS = {"commits": (show_commits, 0, 0), "check": (check, 0, 0), "release": (release, 2, 2), "notes": (notes, 2, 3), "page": (page, 1, 1)}

if __name__ == "__main__":
    if hasattr(sys.stdout, "reconfigure"):
        sys.stdout.reconfigure(encoding="utf-8", newline="\n")
    name, args = (sys.argv + [""])[1], sys.argv[2:]
    run, least, most = COMMANDS.get(name, (None, 0, 0))
    if not run or not least <= len(args) <= most:
        sys.exit(__doc__)
    run(*args)
