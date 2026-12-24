#!/usr/bin/env python3
"""scripts/changelog.py: the notes of a release, its commits, and the page of the website."""
import re
import shutil
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

REPO = Path(__file__).resolve().parents[2]
UNRELEASED = """# Changelog

## Unreleased

It does *more* now.

### Fixed

- One thing `a < b` ([BACKUP.md](docs/BACKUP.md))

### Upgrade notes

- **Restart** it

## 9.8.6 (2030-01-02)

### Added

- before

## 1.0.0 and earlier

### Added

- long ago
"""


class Changelog(unittest.TestCase):
    def setUp(self):
        self.root = Path(tempfile.mkdtemp())
        self.addCleanup(shutil.rmtree, self.root, True)
        (self.root / "scripts").mkdir()
        shutil.copy(REPO / "scripts" / "changelog.py", self.root / "scripts")
        self.file = self.root / "CHANGELOG.md"
        self.write(UNRELEASED)
        self.git("init", "-q")
        self.commit("feat: the first")
        self.git("tag", "v9.8.6")

    def write(self, text):
        self.file.write_text(text, encoding="utf-8", newline="\n")

    def git(self, *args):
        subprocess.run(["git", "-C", self.root, "-c", "user.name=t", "-c", "user.email=t@example.com", *args], check=True, capture_output=True)

    def commit(self, subject):
        self.git("commit", "-q", "--allow-empty", "-m", subject)

    def run_it(self, *args, fails=None):
        done = subprocess.run([sys.executable, self.root / "scripts" / "changelog.py", *map(str, args)], capture_output=True, encoding="utf-8")
        if fails is None:
            self.assertEqual(done.returncode, 0, done.stderr)
            return done.stdout
        self.assertNotEqual(done.returncode, 0)
        self.assertIn(fails, done.stderr)

    def test_a_release_dates_the_notes_and_leaves_room_for_the_next(self):
        self.run_it("check")
        self.run_it("release", "9.8.7", "2030-02-03")
        text = self.file.read_text(encoding="utf-8")
        self.assertIn("## Unreleased\n\n## 9.8.7 (2030-02-03)\n\nIt does *more* now.\n", text)
        self.assertEqual(text.replace("## 9.8.7 (2030-02-03)\n\n", ""), UNRELEASED)
        self.run_it("check", fails="is empty")
        self.run_it("release", "9.8.8", "2030-02-04", fails="is empty")
        self.run_it("release", "9.8.7", "2030-02-03")
        self.assertEqual(self.file.read_text(encoding="utf-8"), text)

    def test_what_is_not_ready_is_refused(self):
        self.run_it("release", "9.8", "2030-02-03", fails="no version")
        self.run_it("release", "9.8.6", "2030-02-03", fails="not empty")
        for old, new, why in [
            ("It does *more* now.\n", "", "one to three sentences"),
            ("### Fixed", "### Fxied", "is none of"),
            ("- **Restart** it", "- one\n  and more", "a point is one line"),
        ]:
            self.write(UNRELEASED.replace(old, new, 1))
            self.run_it("check", fails=why)

    def test_the_release_on_github(self):
        self.commit("feat(web): <b>news</b> for @somebody with `code`")
        self.commit("fix: one")
        self.commit("chore(release): minor VERSION to 9.8.7")
        self.commit("no kind")
        self.run_it("release", "9.8.7", "2030-02-03")
        out = self.run_it("notes", "9.8.7", "v9.8.7", "v9.8.6")
        self.assertTrue(out.startswith("It does *more* now.\n\n### Upgrade notes\n\n- **Restart** it\n\n### Fixed\n"))
        self.assertIn("[BACKUP.md](https://github.com/SSujitX/redgres/blob/v9.8.7/docs/BACKUP.md)", out)
        self.assertIn("<summary><b>All 3 commits since 9.8.6</b></summary>", out)
        self.assertRegex(out, r"- \*\*\[[0-9a-f]{8}\]\(https://github.com/SSujitX/redgres/commit/[0-9a-f]{40}\)\*\* fix: one\n")
        self.assertIn("&lt;b&gt;news&lt;/b&gt; for @&#8203;somebody with \\`code\\`", out)
        self.assertIn("/compare/v9.8.6...v9.8.7", out)
        for word in ("before", "long ago", "chore(release)", "the first"):
            self.assertNotIn(word, out)
        self.git("tag", "v9.8.7")
        self.commit("feat: later")
        self.assertEqual(self.run_it("notes", "9.8.7", "v9.8.7", "v9.8.6"), out)
        self.run_it("notes", "9.9.9", "v9.9.9", fails="no section")

    def test_a_release_with_very_many_commits_fits(self):
        base = subprocess.run(["git", "-C", self.root, "rev-parse", "HEAD"], check=True, capture_output=True, text=True).stdout.strip()
        lines = ["reset refs/heads/many", f"from {base}", ""]
        for number in range(900):
            subject = f"{'fix' if number % 9 else 'docs'}: {'long ' * 30}{number}"
            lines += ["commit refs/heads/many", f"committer t <t@example.com> {1900000000 + number} +0000", f"data {len(subject)}", subject]
        subprocess.run(["git", "-C", self.root, "fast-import", "--quiet"], input=("\n".join(lines) + "\n").encode(), check=True, capture_output=True)
        self.git("checkout", "-q", "many")
        self.run_it("release", "9.8.7", "2030-02-03")
        out = self.run_it("notes", "9.8.7", "v9.8.7", "v9.8.6")
        self.assertLess(len(out), 125_000)
        self.assertIn("All 900 commits since 9.8.6", out)
        self.assertIn("are too many for this page", out)
        self.assertIn("### Install", out)

    def test_the_page_shows_released_versions_only(self):
        page = self.root / "index.html"
        frame = "<main>\n<!-- releases: scripts/changelog.py -->\nold\n<!-- /releases -->\n</main>\n"
        page.write_text(frame, encoding="utf-8")
        self.run_it("page", page)
        self.assertNotIn("more", page.read_text(encoding="utf-8"))
        self.run_it("release", "9.8.7", "2030-02-03")
        self.run_it("page", page)
        out = page.read_text(encoding="utf-8")
        self.assertLess(out.index('id="v9-8-7">9.8.7<'), out.index('id="v9-8-6">9.8.6<'))
        self.assertIn('<time datetime="2030-02-03">3 February 2030</time>', out)
        self.assertIn('<code>a &lt; b</code> (<a href="https://github.com/SSujitX/redgres/blob/v9.8.7/docs/BACKUP.md">BACKUP.md</a>)', out)
        self.assertIn("<li><strong>Restart</strong> it</li>", out)
        self.assertNotIn("long ago", out)
        self.assertNotIn("old", out)
        self.assertEqual(out.count("<details"), out.count("</details>"))
        self.write(self.file.read_text(encoding="utf-8").replace("docs/BACKUP.md", "javascript:alert(1)"))
        self.run_it("page", page)
        self.assertNotIn('"javascript:', page.read_text(encoding="utf-8"))
        page.write_text("nothing", encoding="utf-8")
        self.run_it("page", page, fails="needs")

    def test_the_changelog_of_this_repository(self):
        for name in ("CHANGELOG.md", "site/changelog/index.html"):
            (self.root / Path(name).name).write_text((REPO / name).read_text(encoding="utf-8"), encoding="utf-8")
        self.run_it("page", self.root / "index.html")
        out = (self.root / "index.html").read_text(encoding="utf-8")
        ids = re.findall(r'\bid="([^"]+)"', out)
        self.assertEqual(len(ids), len(set(ids)))
        self.assertIn("v1-3-0", ids)


if __name__ == "__main__":
    unittest.main()
