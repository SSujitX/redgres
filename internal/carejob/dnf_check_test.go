package carejob

import (
	"os/exec"
	"strings"
	"testing"
)

// fakeDnf stands in for the library of dnf, so that check of dnf.py can be tried on
// any system. A line of answers is the package, or why it was refused.
const fakeDnf = `
import sys, types
for name in ("fcntl", "hawkey", "libdnf", "libdnf.transaction", "rpm", "dnf", "dnf.callback", "dnf.exceptions", "dnf.lock", "dnf.repo", "dnf.rpm", "dnf.rpm.transaction", "dnf.selector", "dnf.transaction"):
    module = types.ModuleType(name)
    sys.modules[name] = module
    parent, _, child = name.rpartition(".")
    if parent:
        setattr(sys.modules[parent], child, module)
sys.modules["dnf.callback"].DownloadProgress = sys.modules["dnf.callback"].TransactionProgress = object
script = sys.stdin.read()
exec(script[:script.rindex("main(")])

class Header(dict):
    def isSource(self):
        return self.get("source", False)

class Package:
    name, epoch, version, release, arch, repoid = "docker-ce", 3, "29.1", "1.el9", "x86_64", "docker"
    def __init__(self, **header):
        self._header = Header({"name": "docker-ce", "epoch": 3, "version": "29.1", "release": "1.el9", "arch": "x86_64", **header})
    def __str__(self):
        return "docker-ce-3:29.1-1.el9.x86_64"
    def verifyLocalPkg(self):
        return True

INSTALL, REMOVED, REASON = 1, 2, 11
sys.modules["dnf.transaction"].FORWARD_ACTIONS = [INSTALL]
sys.modules["libdnf.transaction"].TransactionItemAction_REASON_CHANGE = REASON
sys.modules["rpm"].TR_REMOVED = 2
sys.modules["dnf.rpm.transaction"].TransactionWrapper = types.SimpleNamespace

class Element:
    def __init__(self, idx, kind):
        self.DBOffset, self.Type, self.NEVRA = lambda: idx, lambda: kind, lambda: "number-%d" % idx

class Transaction(list):
    """The plan is that the installed package 7 goes. rpm would remove these."""
    def __init__(self, p, removed):
        super().__init__([types.SimpleNamespace(pkg=p, action=INSTALL), types.SimpleNamespace(pkg=types.SimpleNamespace(idx=7), action=REMOVED), types.SimpleNamespace(action=REASON)])
        self.install_set, self.removed = {p}, removed
    def _populate_rpm_ts(self, ts):
        ts.ts = [Element(0, 1)] + [Element(idx, 2) for idx in self.removed]

class Base:
    def __init__(self, p, removed=(7,)):
        self.transaction = Transaction(p, removed)
    def package_signature_check(self, p):
        return 0, ""

none = Package()
none.epoch, none._header["epoch"] = 0, None
for p in (Package(), none, Package(name="containerd.io"), Package(epoch=None), Package(version="28.0"), Package(release="2.el9"), Package(arch="aarch64"), Package(source=True)):
    for keys in (False, True):
        try:
            check(Base(p), keys)
            print("fine")
        except Stop as e:
            print(e)
for removed in ((7,), (), (7, 8, 9)):
    try:
        check(Base(Package(), removed), False)
        print("fine")
    except Stop as e:
        print(e)
`

// The list of a package server is not always signed. It can offer another package of
// the same maker, or an old one, under the name and version that the owner agreed to.
func TestDnfLooksIntoTheFile(t *testing.T) {
	python := ""
	for _, name := range []string{"python3", "python"} {
		// Windows has a python3 that only opens its store.
		if exec.CommandContext(t.Context(), name, "-I", "-c", "").Run() == nil {
			python = name
			break
		}
	}
	if python == "" {
		t.Skip("no Python here")
	}
	cmd := exec.CommandContext(t.Context(), python, "-I", "-c", fakeDnf)
	cmd.Stdin = strings.NewReader(dnfScript)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	got := strings.Split(strings.TrimSpace(strings.ReplaceAll(string(out), "\r", "")), "\n")
	for i, inside := range []string{
		"", "", "containerd.io-3:29.1-1.el9.x86_64", "docker-ce-29.1-1.el9.x86_64", "docker-ce-3:28.0-1.el9.x86_64",
		"docker-ce-3:29.1-2.el9.x86_64", "docker-ce-3:29.1-1.el9.aarch64", "docker-ce-3:29.1-1.el9.src",
	} {
		want := "fine"
		if inside != "" {
			want = "the package server sent " + inside + " in place of docker-ce-3:29.1-1.el9.x86_64"
		}
		if len(got) != 19 || got[2*i] != want || got[2*i+1] != want {
			t.Fatalf("%q: %q", want, got)
		}
	}
	// It can also keep quiet about what a package replaces, and rpm would remove that.
	if got[16] != "fine" || got[17] != "fine" || got[18] != "rpm would remove number-8, number-9 for this update, and the package server does not say so" {
		t.Errorf("%q", got[16:])
	}
}
