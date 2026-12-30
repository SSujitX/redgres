#!/usr/bin/env python3
"""Opens a locked backup file on macOS or Windows, word for word as the console shows it there
(Documentation, "Open a backup file"). Runs on a computer of GitHub, see systems.yml.

usage: open.py FILE <PASSWORD-FILE

The program that opens the file asks for the password at the terminal, so it is typed there.
Prints one line "ok ..." or "not ok ..." for each check. Without packages.
"""
import hashlib, json, os, pathlib, re, shutil, subprocess, sys, tempfile, time

WINDOWS = os.name == "nt"
HERE = pathlib.Path(__file__).resolve()
GUIDE = (HERE.parents[3] / "web/src/features/docs/articles/backups.tsx").read_text(encoding="utf-8")
ASKS = r"(?i)enter passphrase[^\r\n]*:"
bad = 0


def ok(name, good, detail=""):
    global bad
    bad += not good
    print(("ok     " if good else "not ok ") + name + ("" if good else ": " + str(detail)[-900:]), flush=True)
    return good


def shown():
    """How to install the program on this system, and the two steps after it."""
    name = "Windows" if WINDOWS else "macOS"
    install = re.search(r'<Term name="%s">\s*<code>([^<]+)</code>' % name, GUIDE)[1]
    steps = json.loads(re.search(r'<Example title="On macOS or Windows">\s*\{("(?:[^"\\]|\\.)*")\}', GUIDE)[1])
    return install, steps.split("\n")


def typed_unix(command, answers, folder, limit):
    import pty, select
    pid, terminal = pty.fork()
    if pid == 0:
        os.chdir(folder)
        os.execvp("zsh", ["zsh", "-lc", command])  # the shell that macOS starts in its Terminal
    text, end, waiting = "", time.time() + limit, list(answers)
    seen = 0
    while time.time() < end:
        if not select.select([terminal], [], [], 1)[0]:
            continue
        try:
            more = os.read(terminal, 65536)
        except OSError:
            break
        if not more:
            break
        text += more.decode(errors="replace")
        if waiting and (found := re.search(waiting[0][0], text[seen:])):
            seen += found.end()
            time.sleep(0.3)
            os.write(terminal, (waiting.pop(0)[1] + "\r").encode())
    else:
        os.kill(pid, 9)
        text += "\nno end after %d s" % limit
    return os.waitstatus_to_exitcode(os.waitpid(pid, 0)[1]), text


def typed_windows(command, answers, folder, limit):
    """In a console window of its own: Windows PowerShell writes on it, and the keys are put into it."""
    import ctypes, msvcrt, winreg
    from ctypes import wintypes

    class Keys(ctypes.Structure):
        _fields_ = [("down", wintypes.BOOL), ("repeat", wintypes.WORD), ("key", wintypes.WORD), ("scan", wintypes.WORD), ("char", wintypes.WCHAR), ("state", wintypes.DWORD)]

    class Record(ctypes.Structure):
        _fields_ = [("kind", wintypes.WORD), ("keys", Keys)]

    class Screen(ctypes.Structure):
        _fields_ = [("size", wintypes._COORD), ("cursor", wintypes._COORD), ("attributes", wintypes.WORD), ("window", wintypes.SMALL_RECT), ("largest", wintypes._COORD)]

    k = ctypes.WinDLL("kernel32", use_last_error=True)
    k.CreateFileW.restype = wintypes.HANDLE
    k.FreeConsole()
    if not k.AllocConsole():
        raise ctypes.WinError(ctypes.get_last_error())
    out, into = (wintypes.HANDLE(k.CreateFileW(name, 0xC0000000, 3, None, 3, 0, None)) for name in ("CONOUT$", "CONIN$"))  # read and write
    screen, keyboard = msvcrt.open_osfhandle(out.value, os.O_RDWR), msvcrt.open_osfhandle(into.value, os.O_RDWR)

    k.SetConsoleScreenBufferSize(out, wintypes._COORD(200, 3000))

    def text():
        info, got = Screen(), wintypes.DWORD()
        k.GetConsoleScreenBufferInfo(out, ctypes.byref(info))
        length = info.size.X * (info.cursor.Y + 1)
        signs = ctypes.create_unicode_buffer(length + 1)
        k.ReadConsoleOutputCharacterW(out, signs, length, wintypes._COORD(0, 0), ctypes.byref(got))
        return "\n".join(signs[i:i + info.size.X].rstrip() for i in range(0, got.value, info.size.X))

    def press(words):
        for sign in words + "\r":
            for down in (True, False):
                one, done = Record(1, Keys(down, 1, 13 if sign == "\r" else 0, 0, sign, 0)), wintypes.DWORD()
                k.WriteConsoleInputW(into, ctypes.byref(one), 1, ctypes.byref(done))

    # A window that is opened after the installation has the PATH that the installation changed.
    path = []
    for root, where in ((winreg.HKEY_LOCAL_MACHINE, r"SYSTEM\CurrentControlSet\Control\Session Manager\Environment"), (winreg.HKEY_CURRENT_USER, "Environment")):
        try:
            with winreg.OpenKey(root, where) as key:
                path.append(winreg.ExpandEnvironmentStrings(winreg.QueryValueEx(key, "Path")[0]))
        except OSError:
            pass
    # A command that is not there leaves $LASTEXITCODE as it was.
    p = subprocess.Popen(["powershell.exe", "-NoLogo", "-NoProfile", "-Command", "$global:LASTEXITCODE = 127; " + command + "; exit $LASTEXITCODE"], cwd=folder,
                         stdin=keyboard, stdout=screen, stderr=screen, env={**os.environ, "PATH": ";".join(path)})
    end, waiting, seen = time.time() + limit, list(answers), 0
    while p.poll() is None and time.time() < end:
        time.sleep(0.3)
        if waiting and (found := re.search(waiting[0][0], text()[seen:])):
            seen += found.end()
            press(waiting.pop(0)[1])
    said = text()
    if p.poll() is None:
        p.kill()
        said += "\nno end after %d s" % limit
    code = p.wait()
    os.close(screen)
    os.close(keyboard)
    k.FreeConsole()
    return code, re.sub(r"\n{2,}", "\n", said).strip()


def typed(command, *answers, folder=".", limit=600):
    return (typed_windows if WINDOWS else typed_unix)(command, answers, folder, limit)


def folder(file):
    """An empty folder with only the backup file, under the name that the documentation uses."""
    new = pathlib.Path(tempfile.mkdtemp(prefix="backup "))
    shutil.copyfile(file, new / NAME)
    return new


def opened(where):
    listed = json.loads((where / "contents.json").read_text(encoding="utf-8"))["files"]
    wrong = [f["name"] for f in listed if hashlib.sha256((where / f["name"]).read_bytes()).hexdigest() != f["sha256"]]
    return len(listed), wrong


sys.stdout.reconfigure(encoding="utf-8")
file, password = pathlib.Path(sys.argv[1]).resolve(), sys.stdin.read().strip()
install, (unlock, unpack) = shown()
NAME = unlock.split()[-1]
print("       the documentation says: %s | %s | %s" % (install, unlock, unpack), flush=True)

code, said = typed("age --version", limit=60)
ok("this computer does not have the program yet", code == 127, "%s %s" % (code, said))
# On a new Windows winget asks whether its sources may be used.
code, said = typed(install, *([(r"\[Y\] Yes\s+\[N\] No", "Y")] if WINDOWS else []))
if not ok("the program is installed as shown", code == 0, "%s %s" % (code, said)):
    sys.exit(1)

first = folder(file)
code, said = typed(unlock, (ASKS, "not the password of this file"), folder=first)
ok("a wrong password opens nothing, and the command says so", code != 0 and re.search("incorrect passphrase", said), "%s %s" % (code, said))

half = folder(file)
with open(half / NAME, "r+b") as f:
    f.truncate(os.path.getsize(file) // 2)
code, said = typed(unlock, (ASKS, password), folder=half)
ok("half a file ends with an error, before the second step", code != 0 and "error" in said, "%s %s" % (code, said))

code, said = typed(unlock, (ASKS, password), folder=first)
if ok("with its password it opens", code == 0, "%s %s" % (code, said)):
    code, said = typed(unpack, folder=first)
    if ok("and tar unpacks it", code == 0, "%s %s" % (code, said)):
        number, wrong = opened(first)
        ok("all %d files in it have their checksums" % number, number > 4 and not wrong, wrong)
        readme = (first / "README.txt").read_text(encoding="utf-8")
        ok("README.txt says which file is which database", re.search('^  postgres-0002.dump +the database "büro"$', readme, re.M), readme)
print("== %s" % ("all checks passed" if not bad else "%d checks failed" % bad))
sys.exit(1 if bad else 0)
