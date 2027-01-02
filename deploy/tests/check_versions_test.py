#!/usr/bin/env python3
"""scripts/check-versions.py, with recorded answers of the makers and without a network."""
import contextlib
import importlib.util
import io
import json
import re
import shutil
import sys
import tempfile
import unittest
import urllib.error
from datetime import date
from pathlib import Path
from unittest import mock

REPO = Path(__file__).resolve().parents[2]
sys.dont_write_bytecode = True
spec = importlib.util.spec_from_file_location("check_versions", REPO / "scripts" / "check-versions.py")
check_versions = importlib.util.module_from_spec(spec)
spec.loader.exec_module(check_versions)

GO = '''package release

var PostgreSQLMajors = []int{19, 18}

// redisSeries are the supported series of Redis, the newest first.
var redisSeries = []string{"8.12", "8.8", "8.2"}

var redisImages = map[string]string{
	"8.12": "redis:8.12.2@sha256:aa",
}

var redisSafe = map[string]string{"8.12": "8.12.2", "8.8": "8.8.6", "8.2": "8.2.13"}

var LiveTestPostgres = map[int]string{
	19: "postgres:19.0@sha256:bb",
	18: "postgres:18.7@sha256:cc",
}
'''
PINS = """
      printf '%s\\n' 'redis:8.12.2@sha256:aa'
      printf '%s\\n' 'redis:8.8.6@sha256:dd'
      printf '%s\\n' 'redis:8.2.13@sha256:ee'
  printf '%s\\n' 'dpage/pgadmin4:9.20@sha256:ff'
  printf '%s\\n' 'redis/redisinsight:3.12.0@sha256:ab'
"""
# The table of redis.io on 26 December 2026, with its uneven columns.
ENDS = """# Redis Open Source version management

- **Extended releases** are the second minor release in a major version series (for example, 8.2)

| Version | Release type | Status | EOL Date |
|---------|--------------|--------|----------|
| **Redis 8.12** | Standard | GA | TBD |
| **Redis 8.10** | Standard | GA | TBD |
| **Redis 8.8**  | Standard | GA | January 29, 2027 |
| **Redis 8.2**  | Extended | GA | September 1, 2030 |
"""
TODAY = date(2026, 12, 26)
SECURITY = "Update urgency: `SECURITY`: There are security fixes in the release.\r\n"


def major(number, minor, current=False, supported=True, end="2030-11-14"):
    return {"current": current, "eolDate": end, "firstRelDate": "2025-09-25", "latestMinor": minor, "major": number, "relDate": "2026-11-12", "supported": supported}


def version(tag, body=SECURITY, day="2026-12-08", prerelease=False, draft=False):
    return {"tag_name": tag, "prerelease": prerelease, "draft": draft, "published_at": f"{day}T07:19:26Z", "body": body}


def tags(*names):
    return {"count": len(names), "next": None, "results": [{"name": name} for name in names]}


class CheckVersions(unittest.TestCase):
    def setUp(self):
        self.root = Path(tempfile.mkdtemp())
        self.addCleanup(shutil.rmtree, self.root, True)
        self.write(GO, PINS)
        self.postgres = [major("6.3", "2", supported=False, end="2003-03-01"), major("18", "7"), major("19", "0", current=True, end="2031-11-19")]
        # In the order of GitHub: the day, not the number.
        self.redis = [
            version("8.12.2"), version("8.10.5"), version("8.8.6"), version("8.2.13"),
            version("8.12.1", "Update urgency: `HIGH`", "2026-12-04"), version("8.2.12", "Update urgency: `HIGH`", "2026-12-04"),
            version("8.2.9", "### Security fixes\r\n", "2026-08-17"), version("8.12-rc1", "", prerelease=True), version("7.4.12"),
        ]
        self.ends = ENDS
        self.pgadmin = tags("latest", "9.20.0", "9.20", "9", "2026-12-10-1", "9.19.0", "snapshot")
        self.insight = tags("latest", "3.12", "3.12.0", "3.12.0-arm64", "3.10.2")
        self.asked, self.away = [], {}
        for patch in (
            mock.patch.object(check_versions, "ROOT", self.root),
            mock.patch.object(check_versions.urllib.request, "urlopen", self.urlopen),
            mock.patch.object(check_versions.time, "sleep"),
            mock.patch.dict("os.environ", clear=True),
        ):
            patch.start()
            self.addCleanup(patch.stop)

    def write(self, go, pins):
        for name, text in ((check_versions.RELEASE, go), (check_versions.PINS, pins)):
            (self.root / name).parent.mkdir(parents=True, exist_ok=True)
            (self.root / name).write_text(text, encoding="utf-8")

    def urlopen(self, request, timeout):
        url = request.full_url
        self.asked.append(request)
        self.assertTrue(0 < timeout <= 60)
        for part, problems in self.away.items():
            if part in url and problems:
                raise problems.pop(0)
        page = int(re.search(r"&page=(\d+)", url)[1]) if "github" in url else 0
        found = {
            "www.postgresql.org": self.postgres, "api.github.com": self.redis[100 * (page - 1):100 * page], "redis.io": self.ends,
            "hub.docker.com": self.pgadmin if "pgadmin4" in url else self.insight,
        }[request.host]
        return io.BytesIO((found if isinstance(found, str) else json.dumps(found)).encode())

    def run_it(self, code, *args, today=TODAY):
        with contextlib.redirect_stdout(io.StringIO()) as out, contextlib.redirect_stderr(out):
            self.assertEqual(check_versions.main(args, today), code, out.getvalue())
        return out.getvalue()

    def test_everything_is_the_newest(self):
        for args in ((), ("--release",)):
            out = self.run_it(0, *args)
            self.assertRegex(out, r"(?m)^PostgreSQL 19 +19\.0 +19\.0 +2031-11-19$")
            self.assertRegex(out, r"(?m)^Redis 8\.12 +8\.12\.2 +8\.12\.2 +not set yet$")
            self.assertRegex(out, r"(?m)^Redis 8\.8 +8\.8\.6 +8\.8\.6 +2027-01-29$")
            self.assertRegex(out, r"(?m)^pgAdmin +9\.20 +9\.20$")
            self.assertIn("nothing is behind", out)
            self.assertNotIn("error", out)

    def test_a_patch_is_missing(self):
        self.redis.insert(0, version("8.12.10", "Update urgency: `HIGH`", "2027-02-01"))
        self.postgres[1]["latestMinor"] = "10"
        self.write(GO.replace("postgres:18.7", "postgres:18.9"), PINS)
        for args in ((), ("--release",)):
            out = self.run_it(1, *args)
            self.assertIn("error: Redis 8.12.10 is out since 2027-02-01, but deploy/lib/pins.sh has 8.12.2\n", out)
            self.assertIn("error: PostgreSQL 18.10 is out since 2026-11-12, but internal/release/release.go has 18.9\n", out)
            self.assertEqual(out.count("error:"), 2)

    def test_what_1_4_0_was_released_with(self):
        self.write(GO.replace('"8.2.13"', '"8.2.9"'), PINS.replace("8.2.13", "8.2.9"))
        out = self.run_it(1, "--release")
        self.assertIn("error: Redis 8.2.13 is out since 2026-12-08 and closes a hole, but deploy/lib/pins.sh has 8.2.9\n", out)
        self.assertIn("error: Redis 8.2.13 closes a hole, but redisSafe in internal/release/release.go has 8.2.9\n", out)

    def test_a_closed_hole_that_redisSafe_does_not_know(self):
        self.write(GO.replace('"8.2.13"', '"8.2.9"'), PINS)
        out = self.run_it(1, "--release")
        self.assertIn("redisSafe in internal/release/release.go has 8.2.9", out)
        self.assertEqual(out.count("error:"), 1)
        # The newest one closes nothing, so the one before it is still safe.
        self.redis.insert(0, version("8.2.14", "Update urgency: `HIGH`"))
        self.write(GO, PINS.replace("8.2.13", "8.2.14"))
        self.run_it(0)
        # The notes of 8.2.9 had only this heading.
        self.redis[0]["body"] = "### Security fixes\r\n"
        self.assertIn("Redis 8.2.14 closes a hole", self.run_it(1))

    def test_a_new_major_and_a_new_series_do_not_stop_a_release(self):
        self.postgres[-1]["current"] = False
        self.postgres.append(major("20", "0", current=True))
        self.redis.insert(0, version("8.14.0", "", "2027-05-01"))
        self.assertIn("error: Redis 8.14 is out, but the newest one here is 8.12\n", self.run_it(1))
        # Smaller than 8.12 as text.
        self.redis.insert(0, version("10.0.0", "", "2027-05-01"))
        out = self.run_it(1)
        self.assertIn("error: PostgreSQL 20 is out, but the newest one here is 19\n", out)
        self.assertIn("error: Redis 10.0 is out, but the newest one here is 8.12\n", out)
        with mock.patch.dict("os.environ", GITHUB_ACTIONS="true"):
            out = self.run_it(0, "--release")
        self.assertIn("\n::warning::PostgreSQL 20 is out", out)
        self.assertIn("\n::warning::Redis 10.0 is out", out)
        self.assertNotIn("nothing is behind", out)

    def test_what_is_not_final_does_not_count(self):
        self.postgres.append(major("20", "0", supported=False))
        self.redis[:0] = [
            version("8.14-rc1", prerelease=True), version("8.14.0", prerelease=True), version("8.12.3", prerelease=True),
            version("9.0.0", draft=True), version("8.12.4-int"),
        ]
        self.assertIn("nothing is behind", self.run_it(0))

    def test_the_support_ends(self):
        self.assertNotIn("has ended", self.run_it(0, today=date(2030, 9, 1)).replace("Redis 8.8 has ended", ""))
        out = self.run_it(1, today=date(2030, 9, 2))
        self.assertIn("error: the support of Redis 8.2 has ended (2030-09-01)\n", out)
        self.assertEqual(out.count("error:"), 1)
        self.assertIn("warning: the support of Redis 8.2 has ended", self.run_it(0, "--release", today=date(2030, 9, 2)))
        self.assertIn("error: the support of PostgreSQL 18 has ended (2030-11-14)\n", self.run_it(1, today=date(2030, 11, 15)))
        self.postgres[1]["supported"] = False
        self.assertIn("the support of PostgreSQL 18 has ended", self.run_it(1))

    def test_a_series_that_is_kept_on_purpose_does_not_fail_every_week(self):
        self.assertNotIn("has ended", self.run_it(0, today=date(2027, 1, 29)))
        self.assertIn("warning: the support of Redis 8.8 has ended (2027-01-29)\n", self.run_it(0, today=date(2027, 1, 30)))
        # Later the makers take it off their page.
        self.ends = ENDS.replace("Redis 8.8", "Redis 8.9")
        self.assertRegex(self.run_it(0), r"(?m)^Redis 8\.8 +8\.8\.6 +8\.8\.6 +\?$")
        # A patch for it is still wanted.
        self.redis.insert(0, version("8.8.7"))
        self.assertIn("error: Redis 8.8.7 is out", self.run_it(1, today=date(2027, 1, 30)))

    def test_no_answer_is_never_good_news(self):
        for part, name in (("postgresql.org", "postgresql.org"), ("api.github.com", "github.com/redis/redis"), ("redis.io", "redis.io"), ("redisinsight", "Docker Hub, for Redis Insight,")):
            # What can stop no release does not stop one by its silence.
            args = () if part in ("redis.io", "redisinsight") else ("--release",)
            for problem in (urllib.error.URLError(ConnectionResetError("reset")), TimeoutError(), urllib.error.HTTPError("", 403, "rate limit", None, io.BytesIO())):
                self.away, self.asked = {part: [problem] * 3}, []
                out = self.run_it(2, *args)
                self.assertIn(f"error: {name} did not answer (", out)
                self.assertNotIn("nothing is behind", out)
                self.assertEqual(sum(part in request.full_url for request in self.asked), 3)
                # Two failures are forgiven.
                self.away = {part: [problem] * 2}
                self.run_it(0, *args)
                if not args:
                    self.away = {part: [problem] * 3}
                    self.assertIn(f"warning: {name} did not answer (", self.run_it(0, "--release"))
        # One who answers does not make up for another who does not.
        self.away = {"postgresql.org": [TimeoutError()] * 3, "redis.io": [TimeoutError()] * 3}
        self.run_it(2, "--release")
        # What the others say is there as well.
        self.away = {"postgresql.org": [TimeoutError()] * 3}
        self.redis.insert(0, version("8.12.3"))
        self.assertIn("error: Redis 8.12.3 is out", self.run_it(2))

    def test_a_broken_answer_is_no_answer(self):
        good = self.postgres, self.redis, self.pgadmin
        for broken in ("<html>Just a moment</html>", "", [], {}, {"message": "Not Found"}, ["8.12.2"], [{"major": "19"}], None):
            for place, name in enumerate(("postgresql.org", "github.com/redis/redis", "Docker Hub, for pgAdmin,")):
                answers = list(good)
                answers[place] = broken
                self.postgres, self.redis, self.pgadmin = answers
                # The pages of GitHub are cut out of a list.
                if place == 1 and not isinstance(broken, (list, str)):
                    self.redis = json.dumps(broken)
                with self.subTest(name=name, broken=broken):
                    self.assertIn(f"error: {name} gave an answer that this script cannot read", self.run_it(2))
        # One of ours is missing.
        self.postgres, self.redis, self.pgadmin = good[0][:1] + good[0][2:], [entry for entry in good[1] if "8.2." not in entry["tag_name"]], good[2]
        self.assertEqual(self.run_it(2).count("cannot read"), 2)

    def test_the_page_with_the_end_dates(self):
        for broken in ("", "# Not here any more", ENDS.replace("EOL Date", "End"), ENDS.replace("Redis 8.12", "Redis 8.13"), ENDS.replace("January 29, 2027", "Q1 2027")):
            self.ends = broken
            for code, kind, args in ((2, "error", ()), (0, "warning", ("--release",))):
                out = self.run_it(code, *args)
                self.assertIn(f"{kind}: redis.io gave an answer that this script cannot read, so nobody knows\n", out)
                self.assertRegex(out, r"(?m)^Redis 8\.8 +8\.8\.6 +8\.8\.6 +\?$")
        # Another order of the columns is no problem.
        self.ends = "\n".join("| " + " | ".join(row.strip("|").split("|")[::-1]) + " |" for row in ENDS.splitlines() if row.startswith("|"))
        self.assertIn("2027-01-29", self.run_it(0))

    def test_the_tools_are_only_a_notice(self):
        self.pgadmin = tags("latest", "10.0", "9.21.0", "9.21", "9.9", "2027-01-05-1")
        self.insight = tags("3.12.1", "3.12.1-amd64", "3.12", "3.9.0")
        out = self.run_it(0)
        self.assertIn("notice: pgAdmin 10.0 is out, deploy/lib/pins.sh has 9.20\n", out)
        self.assertIn("notice: Redis Insight 3.12.1 is out, deploy/lib/pins.sh has 3.12.0\n", out)

    def test_a_series_without_a_patch_for_a_long_time_is_on_a_later_page(self):
        old = [entry for entry in self.redis if entry["tag_name"].startswith("8.2.")]
        self.redis = [entry for entry in self.redis if entry not in old]
        self.redis += [version(f"7.2.{patch}") for patch in range(100 - len(self.redis))] + old
        self.assertRegex(self.run_it(0), r"(?m)^Redis 8\.2 +8\.2\.13 +8\.2\.13 ")

    def test_the_token_is_for_github_only(self):
        with mock.patch.dict("os.environ", GITHUB_TOKEN="ghs_secret"):
            self.assertNotIn("ghs_secret", self.run_it(0))
        for request in self.asked:
            self.assertEqual(request.unredirected_hdrs.get("Authorization"), "Bearer ghs_secret" if request.host == "api.github.com" else None)
            self.assertNotIn("Authorization", request.headers)

    def test_files_that_it_cannot_read(self):
        for go, pins in ((GO.replace("redisSafe =", "safe ="), PINS), (GO.replace("{19, 18}", "{20, 19, 18}"), PINS), (GO, PINS.replace("redis:8.8.6", "redis:8.6.10")), (GO, "")):
            self.write(go, pins)
            self.assertIn("cannot read", self.run_it(2))
            self.assertEqual(self.asked, [])

    @unittest.skipUnless((REPO / check_versions.RELEASE).exists(), "only a part of the repository is here")
    def test_the_files_of_this_repository(self):
        with mock.patch.object(check_versions, "ROOT", REPO):
            majors, series, safe, tools = check_versions.used()
        for lines in (majors, series):
            self.assertEqual(max(lines, key=check_versions.numbers), next(iter(lines)))
        self.assertEqual(list(series), list(safe))
        self.assertEqual(len(tools), 2)

    def test_the_workflows(self):
        release, weekly = ((REPO / ".github" / "workflows" / name).read_text(encoding="utf-8") for name in ("release.yml", "versions.yml"))
        # Before the tests, which take many machines.
        self.assertLess(release.index("run: python3 scripts/check-versions.py --release\n"), release.index("uses: ./.github/workflows/ci.yml\n"))
        self.assertIn("  tests:\n    needs: gate\n", release)
        self.assertIn("run: python3 scripts/check-versions.py\n", weekly)
        self.assertIn("permissions:\n  contents: read\n", weekly)
        self.assertNotIn("write", weekly)
        for action in re.findall(r"uses: (\S+)", weekly):
            self.assertRegex(action, r"@[0-9a-f]{40}$")


if __name__ == "__main__":
    unittest.main()
