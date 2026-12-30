#!/usr/bin/env python3
"""Which skipped tests scripts/go-tests.py lets pass. Without Go: it gets the events."""
import importlib.util
import json
import sys
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
sys.dont_write_bytecode = True
spec = importlib.util.spec_from_file_location("go_tests", ROOT / "scripts" / "go-tests.py")
go_tests = importlib.util.module_from_spec(spec)
spec.loader.exec_module(go_tests)

LIST = """# a head
user       internal/a  TestNeedsRoot   needs root: root
user,root  internal/a  TestLive*       needs PostgreSQL: integration
user       internal/a  TestRace        sometimes: the other one can be faster
"""


def events(*said, package="internal/a", end="pass"):
    """The events of one package. said: (test, how it ended, what it wrote)."""
    for test, what, output in said:
        yield {"Action": "run", "Test": test}
        yield {"Action": "output", "Test": test, "Output": f"=== RUN   {test}\n"}
        for line in output:
            yield {"Action": "output", "Test": test, "Output": line + "\n"}
        yield {"Action": "output", "Test": test, "Output": f"--- {what.upper()}: {test} (0.00s)\n"}
        yield {"Action": what, "Test": test}
    yield {"Action": end, "Elapsed": 1.5}


class SkippedTests(unittest.TestCase):
    def run_tests(self, *said, where="user", verbose=False, whole=True, **more):
        self.said = []
        tests = go_tests.Tests(verbose, self.said.append)
        for event in events(*said, **more):
            tests.take(json.dumps({"Package": go_tests.MODULE + more.get("package", "internal/a"), **event}))
        self.tests = tests
        return tests.judge(where, go_tests.read_list(LIST), whole)

    ROOT_SKIP = ("TestNeedsRoot", "skip", ["    a_test.go:7: needs root"])
    LIVE_SKIP = ("TestLiveRows", "skip", ["    rows_live_test.go:9: REDGRES_TEST_PG is unset"])

    def test_a_skip_in_the_list_passes(self):
        self.assertEqual(self.run_tests(self.ROOT_SKIP, self.LIVE_SKIP, ("TestOther", "pass", [])), [])
        self.assertEqual(self.tests.skipped[("internal/a", "TestNeedsRoot")], "needs root")

    def test_a_skip_that_is_not_in_the_list_fails(self):
        wrong = self.run_tests(self.ROOT_SKIP, self.LIVE_SKIP, ("TestNew", "skip", ["    a_test.go:30: no program foo"]))
        self.assertEqual(wrong, ["internal/a TestNew was skipped: no program foo"])
        # A part of a test is one of its own.
        wrong = self.run_tests(self.ROOT_SKIP, self.LIVE_SKIP, ("TestOther/part", "skip", []), ("TestOther", "pass", []))
        self.assertEqual(wrong, ["internal/a TestOther/part was skipped: it does not say why"])

    def test_the_same_test_of_another_package_or_place_fails(self):
        self.assertIn("internal/b TestNeedsRoot was skipped: needs root", self.run_tests(self.ROOT_SKIP, package="internal/b"))
        self.assertIn("internal/a TestNeedsRoot was skipped: needs root", self.run_tests(self.ROOT_SKIP, self.LIVE_SKIP, where="root"))

    def test_a_line_that_is_not_needed_any_more_fails(self):
        wrong = self.run_tests(("TestNeedsRoot", "pass", []), self.LIVE_SKIP)
        self.assertEqual(len(wrong), 1)
        self.assertIn("internal/a TestNeedsRoot is not skipped here", wrong[0])
        # Also when the test has another name now, but not when only some tests were asked to run.
        self.assertIn("has no test TestNeedsRoot", self.run_tests(self.LIVE_SKIP)[0])
        self.assertEqual(self.run_tests(self.LIVE_SKIP, whole=False), [])

    def test_what_happens_sometimes_may_go_either_way(self):
        for what in "skip", "pass":
            self.assertEqual(self.run_tests(self.ROOT_SKIP, self.LIVE_SKIP, ("TestRace", what, [])), [])

    def test_only_what_failed_is_shown(self):
        self.run_tests(("TestGood", "pass", ["    fine"]), ("TestBad", "fail", ["    a_test.go:8: wrong"]), end="fail")
        text = "\n".join(self.said)
        self.assertIn("a_test.go:8: wrong", text)
        self.assertIn("FAIL  internal/a", text)
        self.assertNotIn("fine", text)
        self.run_tests(("TestGood", "pass", ["    fine"]), verbose=True)
        self.assertIn("    fine", self.said)

    def test_a_program_that_died_shows_where(self):
        tests = go_tests.Tests(say=(said := []).append)
        for event in ({"Action": "run", "Test": "TestX"}, {"Action": "output", "Test": "TestX", "Output": "panic: gone\n"}, {"Action": "fail"}):
            tests.take(json.dumps({"Package": go_tests.MODULE + "internal/a", **event}))
        self.assertIn("panic: gone", said)

    def test_what_does_not_compile_is_shown(self):
        tests = go_tests.Tests(say=(said := []).append)
        tests.take(json.dumps({"ImportPath": "x", "Action": "build-output", "Output": "a.go:1: undefined: b\n"}))
        tests.take("go: no such module\n")
        self.assertEqual(said, ["a.go:1: undefined: b", "go: no such module"])

    def test_the_list(self):
        with self.assertRaises(ValueError):
            go_tests.read_list("user internal/a TestX only one space\n")
        text = go_tests.LIST.read_text(encoding="utf-8")
        places = go_tests.known_places(text)
        self.assertIn("user", places)
        for line in go_tests.read_list(text):
            self.assertLessEqual(set(line.where), set(places), line)
            # What cannot run here has to run somewhere, and that is a job.
            package = ROOT / line.package
            name = line.test.split("/")[0].rstrip("*")
            self.assertTrue(any(f"func {name}" in file.read_text(encoding="utf-8") for file in package.glob("*_test.go")), line)


if __name__ == "__main__":
    unittest.main()
