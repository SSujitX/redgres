#!/usr/bin/env python3
"""The cycle "doors" on this virtual machine, as root: the terminal, the logs, the secrets, and
who may write or start what Redgres brought. Called by cycle-doors.sh. "way" and "plain" run on
the computer of the owner instead, with the address of the console in AT and the owner password
on standard input.

usage: doors.py card ADDRESS... | before | off | on | password | way | plain | ends | crash | silent |
                projects | planted | hidden | nowhere | closed | rights | sockets | requests | shut | wall up|down ADDRESS | containers | uptime

Prints one line "ok ..." or "not ok ..." for each check. The logs of the workflow are public,
so a secret is only ever named here, and what was found with it is a path or a number.
"""
import base64, gzip, json, os, re, secrets, socket, stat, subprocess, sys, threading, time, urllib.parse

import console
from console import call, note, ok, read, run, why

HERE = os.path.dirname(os.path.abspath(__file__))
BINARY = "/opt/redgres/current/redgres"
KNOWN = HERE + "/secrets.json"
MARKERS = HERE + "/markers.json"
BEFORE = HERE + "/before.json"
JOURNAL = ["journalctl", "--namespace=*", "--no-pager", "-o", "export", "-a"]


def load(path):
    return json.loads(read(path)) if os.path.exists(path) else {}


def keep(path, **new):
    value = {**load(path), **new}
    with open(os.open(path, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600), "w") as f:
        json.dump(value, f)
    return value


def marker():
    """Something that no log has by chance, and that no rule of the logs knows by its look."""
    return "zq" + secrets.token_hex(9)


def psql(url, sql):
    """With nothing in the arguments: whoever looks at the processes of this machine must not see what the test itself puts there."""
    u = urllib.parse.urlsplit(url)
    more = {"PG" + name.upper(): value for name, value in urllib.parse.parse_qsl(u.query)}
    out = run(["psql", "-w", "-XAtq", "-c", sql], PGHOST=u.hostname, PGPORT=str(u.port), PGUSER=urllib.parse.unquote(u.username), PGPASSWORD=urllib.parse.unquote(u.password),
              PGDATABASE=urllib.parse.unquote(u.path[1:]), PGCONNECT_TIMEOUT="10", **more)
    return re.sub(r"\S+://\S+", "[address]", out)


console.psql = psql


def as_account(account, command, text=None, group=None):
    """Runs a command with nothing of root. Returns how it ended and what it said."""
    who = ["setpriv", "--reuid", account, "--regid", group or account, "--clear-groups"] if group else ["runuser", "-u", account, "--"]
    r = subprocess.run([*who, *command], input=text, capture_output=True, text=True, errors="replace", timeout=120, cwd="/",
                       env={"PATH": "/usr/sbin:/usr/bin:/sbin:/bin", "LC_ALL": "C"})
    return r.returncode, (r.stdout + r.stderr).strip()


def since():
    """Now, as journalctl understands it."""
    time.sleep(1.1)
    return time.strftime("%Y-%m-%d %H:%M:%S")


# --- the second network card ---

CARD = "52:54:00:00:02:02"


def card_name():
    for name in os.listdir("/sys/class/net"):
        if read("/sys/class/net/%s/address" % name) == CARD:
            return name
    raise SystemExit("not ok the second network card is there")


def card(*addresses):
    """Gives it its addresses, also after a restart. No service of the system looks after it."""
    name = card_name()
    lines = ["#!/bin/sh", "! command -v nmcli >/dev/null || nmcli device set %s managed no" % name, "ip link set %s up" % name]
    lines += ["ip address replace %s dev %s%s" % (a, name, " nodad" if ":" in a else "") for a in addresses]
    with open("/usr/local/sbin/second-card", "w") as f:
        f.write("\n".join(lines) + "\n")
    os.chmod("/usr/local/sbin/second-card", 0o755)
    with open("/etc/systemd/system/second-card.service", "w") as f:
        f.write("[Unit]\nAfter=NetworkManager.service systemd-networkd.service network.target\nBefore=network-online.target\n"
                "[Service]\nType=oneshot\nRemainAfterExit=yes\nExecStart=/usr/local/sbin/second-card\n[Install]\nWantedBy=multi-user.target\n")
    run(["sh", "-c", "restorecon /usr/local/sbin/second-card /etc/systemd/system/second-card.service 2>/dev/null; systemctl daemon-reload"])
    run(["systemctl", "enable", "--now", "second-card.service"])
    has = run(["ip", "-o", "address", "show", "dev", name])
    ok("the machine has a second network card, for IPv4 and IPv6", all(a in has for a in addresses), has)


def wall(way, address):
    """The firewall lets everything through from one address, as if there were none, or stops doing so."""
    if os.path.exists("/usr/bin/firewall-cmd"):
        command = ["firewall-cmd", "--zone=trusted", ("--add-source=" if way == "down" else "--remove-source=") + address]
    else:
        command = ["ufw"] + (["insert", "1"] if way == "down" and ":" not in address else ["delete"] if way == "up" else []) + ["allow", "from", address]
    r = subprocess.run(command, capture_output=True, text=True)
    # A closed UDP port says so with a message, and Linux sends few of these.
    kept = HERE + "/limits"
    if way == "down" and not os.path.exists(kept):
        with open(kept, "w") as f:
            f.write(run(["sysctl", "net.ipv4.icmp_ratelimit", "net.ipv4.icmp_msgs_per_sec", "net.ipv4.icmp_msgs_burst", "net.ipv6.icmp.ratelimit"]) + "\n")
        run(["sysctl", "-qw", "net.ipv4.icmp_ratelimit=0", "net.ipv4.icmp_msgs_per_sec=1000000", "net.ipv4.icmp_msgs_burst=100000", "net.ipv6.icmp.ratelimit=0"])
    elif way == "up" and os.path.exists(kept):
        run(["sysctl", "-qp", kept])
        os.remove(kept)
    if r.returncode != 0:
        ok("the firewall takes the rule", False, r.stderr)


# --- the terminal ---

class Shell:
    """One page with the terminal: a WebSocket."""

    def __init__(self, key="", origin=None):
        host, port = console.HOST.rsplit(":", 1)
        self.seen, self.closed = b"", None
        self.s = socket.create_connection((host, int(port)), 20)
        self.f = self.s.makefile("rb")
        self.s.sendall(("GET /api/v1/terminal/stream HTTP/1.1\r\nHost: %s\r\nOrigin: %s\r\nCookie: %s\r\nConnection: Upgrade\r\n"
                        "Upgrade: websocket\r\nSec-WebSocket-Version: 13\r\nSec-WebSocket-Key: %s\r\n"
                        "Sec-WebSocket-Protocol: redgres.terminal.v1\r\n\r\n"
                        % (console.HOST, origin or console.ORIGIN, console.cookie, base64.b64encode(os.urandom(16)).decode())).encode())
        self.status = int((self.f.readline().split() or [0, 0])[1])
        while self.f.readline().strip():
            pass
        if self.status == 101:
            self.send(1, json.dumps({"type": "attach", "key": key, "cols": 80, "rows": 24, "after": 0}).encode())
            threading.Thread(target=self.listen, daemon=True).start()

    def send(self, kind, payload):
        self.s.sendall(console.frame(kind, payload))

    def listen(self):
        try:
            while True:
                head = self.f.read(2)
                size = head[1] & 127
                size = int.from_bytes(self.f.read({126: 2, 127: 8}[size]), "big") if size > 125 else size
                payload = self.f.read(size)
                if head[0] & 15 == 2:
                    self.seen += payload
                elif head[0] & 15 == 1 and json.loads(payload).get("type") == "closed":
                    self.closed = json.loads(payload)["reason"]
                elif head[0] & 15 == 8:
                    break
        except (OSError, IndexError, ValueError):
            pass
        self.closed = self.closed or "the connection ended"

    def type(self, text):
        self.send(2, text.encode())

    def shows(self, text, limit=20):
        return self.until(lambda: text.encode() in self.seen, limit)

    def until(self, good, limit):
        end = time.time() + limit
        while not good() and time.time() < end:
            time.sleep(0.05)
        return good()


def terminal_state():
    status, data, _ = call("GET", "/terminal")
    return (data.get("terminal") or {}).get("state") or why(status, data)


def ask_to_open(password):
    return call("POST", "/terminal/open", {"password": password, "cols": 80, "rows": 24})


def open_shell(password):
    status, data, _ = ask_to_open(password)
    if status != 200:
        return None, why(status, data)
    shell = Shell(data["terminal"]["key"])
    return shell, shell.status


def works(name, password):
    """Opens the terminal and lets a command run in it."""
    shell, got = open_shell(password)
    if not shell or shell.status != 101:
        ok(name, False, got)
        return None
    shell.type("echo answer=$((6 * 7)) by=$(id -un)\n")
    ok(name, shell.shows("answer=42 by=root"), shell.closed)
    return shell


def terminal_command(what, text=None):
    r = subprocess.run([BINARY, "terminal", *what], input=text, capture_output=True, text=True, timeout=60)
    return r.returncode, r.stdout + r.stderr


def off():
    """After an installation nobody who has the console and the password gets a shell."""
    ok("a new installation has the terminal off", terminal_state() == "off", terminal_state())
    code, said = terminal_command(["status"])
    ok("the command says so, too", code == 0 and said.startswith("The terminal is off."), said)
    status, data, _ = ask_to_open(console.owner())
    ok("the owner password does not open it then", status == 409, why(status, data))
    shell = Shell("x" * 43)
    ok("nor does a page that goes around the password", shell.until(lambda: shell.closed, 15) and not shell.seen, (shell.status, shell.closed))
    ok("no hash for it is stored", not os.path.exists("/var/lib/redgres-terminal/password.json"))


def on():
    code, said = terminal_command(["on", "--password-stdin"], "not the password\n")
    ok("root cannot turn it on with a wrong password", code != 0 and terminal_state() == "off", said)
    code, said = terminal_command(["on", "--password-stdin"], console.owner() + "\n")
    ok("root turns it on", code == 0 and terminal_state() == "ready", said if code else terminal_state())
    ok("its hash is for root alone", run(["stat", "-c", "%U %a", "/var/lib/redgres-terminal", "/var/lib/redgres-terminal/password.json"]).split("\n") == ["root 700", "root 600"])
    wrong = marker()
    keep(KNOWN, **{"a wrong password at the terminal": wrong})
    status, data, _ = ask_to_open(wrong)
    ok("a wrong password does not open it", status == 403, why(status, data))
    shell = works("the owner password opens it", console.owner())
    if not shell:
        return
    # Typed into a program, because the shell keeps a history of its commands as it does over SSH.
    typed, shown = marker(), marker()
    shell.type("read -r word; rev <<<${word:-nothing}; echo done-$((40 + 2))\n")
    time.sleep(1)
    shell.type(typed + "\n")
    good = shell.shows("done-42") and typed[::-1].encode() in shell.seen
    with open(HERE + "/shown", "w") as f:
        f.write(shown + "\n")
    shell.type("cat %s/shown\n" % HERE)
    ok("a program in it reads what is typed and shows a file", good and shell.shows(shown), shell.closed)
    keep(KNOWN, **{"what was typed": typed, "what the shell showed": typed[::-1], "a file that the shell showed": shown})
    shell.s.close()


def change(new):
    status, data, _ = call("POST", "/auth/password", {"current_password": console.owner(), "new_password": new})
    if status == 200:
        keep(KNOWN, **{"the owner password of before": console.owner(), "the owner password": new})
        with open(HERE + "/owner.pass", "w") as f:
            f.write(new + "\n")
        console.sign_in()
    return status, data


def password():
    """The owner password changes while a shell is open."""
    old = console.owner()
    keep(KNOWN, **{"the owner password": old})
    shell = works("a shell is open", old)
    if not shell:
        return
    status, data = change(base64.urlsafe_b64encode(os.urandom(24)).decode())
    if not ok("the owner password is changed, and the terminal follows", status == 200 and data.get("terminal") == "changed", (why(status, data), data.get("terminal"))):
        return
    ok("the page that was open is locked out", shell.until(lambda: shell.closed, 15) and shell.closed in ("locked", "signed_out"), shell.closed)
    status, data, _ = ask_to_open(old)
    ok("the old password does not open the terminal any more", status == 403, why(status, data))
    shell = works("the new one does", console.owner())
    if shell:
        shell.s.close()
    # The other way to a new password: root replaces the owner's.
    before, pipe = console.owner(), HERE + "/new-owner"
    os.mkfifo(pipe, 0o600)
    p = subprocess.Popen(["timeout", "60", BINARY, "create-owner", "--generate", "--replace", "--password-fifo", pipe], stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True)
    new = run(["timeout", "60", "cat", pipe])
    said = p.communicate()[0]
    os.remove(pipe)
    if ok("root replaces the owner password", p.returncode == 0 and new and new not in said, said):
        keep(KNOWN, **{"the second owner password": before, "the owner password": new})
        with open(HERE + "/owner.pass", "w") as f:
            f.write(new + "\n")
        console.sign_in()
        status, data, _ = ask_to_open(before)
        ok("then the one of before does not open the terminal", status == 403, why(status, data))
        shell = works("and the new one does", new)
        if shell:
            shell.s.close()


def elsewhere():
    """For the computer of the owner: where the console is, and the password."""
    console.HOST = os.environ["AT"]
    console.ORIGIN = "http://" + console.HOST
    typed = sys.stdin.read().strip()
    console.owner = lambda: typed


def way():
    """An owner without a domain: ssh -L from the own computer."""
    ok("through ssh -L the console offers the terminal", terminal_state() == "ready", terminal_state())
    shell = works("and the owner password opens it there", console.owner())
    if shell:
        shell.type("echo rows=$(stty size)\n")
        ok("it is a terminal of its own", shell.shows("rows=24 80"), shell.closed)
        status, data, _ = call("POST", "/terminal/end")
        ok("ending it there ends the shell", status == 200 and shell.until(lambda: shell.closed, 10) and shell.closed == "ended", (why(status, data), shell.closed))


def plain():
    """The setup address, from the one computer that it answers: not encrypted, so no terminal and no key."""
    ok("over plain HTTP on port 8989 the console offers no terminal", terminal_state() == "insecure", terminal_state())
    status, data, _ = ask_to_open(console.owner())
    ok("the right password does not open it there", status == 403 and "key" not in (data.get("terminal") or {}), why(status, data))
    ok("nor does its stream answer", Shell("x" * 43).status == 403)
    status, data, _ = call("POST", "/api-keys", {"name": "door", "capabilities": ["platform.read"], "expires_in_days": 1, "owner_password": console.owner()})
    ok("no API key is made there", status == 403 and (data.get("error") or {}).get("code") == "insecure_transport", why(status, data))
    # Anybody can send the name of this server itself.
    real, console.ORIGIN = console.HOST, "http://127.0.0.1:8989"
    c = console.http.client.HTTPConnection(real, timeout=20)
    c.request("GET", "/api/v1/terminal", headers={"Host": "127.0.0.1:8989", "Origin": console.ORIGIN, "Cookie": console.cookie})
    r = c.getresponse()
    state = (json.loads(r.read() or b"{}").get("terminal") or {}).get("state")
    ok("nor for one who says that he is on the server", state == "insecure", (r.status, state))


def running(text):
    """The processes of this server with this in their arguments."""
    found = []
    for pid in filter(str.isdigit, os.listdir("/proc")):
        try:
            with open("/proc/%s/cmdline" % pid, "rb") as f:
                if text.encode() in f.read().replace(b"\0", b" "):
                    found.append(pid)
        except OSError:
            pass
    return found


def ends():
    """Root turns the terminal off while a command runs in an open shell."""
    shell = works("a shell is open", console.owner())
    if not shell:
        return
    shell.type("sleep 7341\n")
    ok("a command runs in it", shell.until(lambda: running("sleep 7341"), 10))
    start = time.time()
    code, said = terminal_command(["off"])
    shell.until(lambda: shell.closed, 20)
    took = time.time() - start
    ok("redgres terminal off ends the open shell, %.1f s" % took, code == 0 and "The open shell was ended." in said and shell.closed == "ended" and took < 5, (code, shell.closed, took))
    ok("and the command in it", shell.until(lambda: not running("sleep 7341"), 5), running("sleep 7341"))
    ok("the terminal is off", terminal_state() == "off", terminal_state())
    status, data, _ = ask_to_open(console.owner())
    ok("and does not open", status == 409, why(status, data))
    ok("its hash is gone", not os.path.exists("/var/lib/redgres-terminal/password.json"))


def crash():
    """The console crashes, and it has just checked the owner password, so that is in its memory."""
    dumps = lambda: {at + "/" + name for folder in ("/var/lib/systemd/coredump", "/var/lib/apport/coredump", "/var/crash") for at, _, names in os.walk(folder) for name in names}
    pid = lambda: run(["systemctl", "show", "-p", "MainPID", "--value", "redgres"])
    was, first, answer = dumps(), pid(), ""
    run(["systemctl", "kill", "--signal=SEGV", "redgres"])
    for _ in range(60):
        time.sleep(0.5)
        answer = pid() not in ("0", first) and run(["curl", "-s", "-o", "/dev/null", "-w", "%{http_code}", "http://127.0.0.1:8790/api/v1/healthz"])
        if answer == "200":
            break
    ok("the console comes back after a crash", answer == "200", answer)
    time.sleep(2)
    ok("nothing keeps a copy of its memory", dumps() == was, sorted(dumps() - was))


# --- where a secret may not be ---

def forms(secret):
    """How a secret can be written: as it is, in an address, and in base64, also behind a name as in "admin:password"."""
    ways = {secret.encode(), urllib.parse.quote(secret, safe="").encode()}
    for before in range(3):
        coded = base64.b64encode(b"\0" * before + secret.encode())
        # The first and the last character can hold bits of what stands beside the secret.
        ways.add(coded[(0, 2, 3)[before]:len(coded.rstrip(b"=")) - (coded.endswith(b"="))])
    return ways


def needles(only=None):
    return {name: forms(value) for name, value in load(KNOWN).items() if value and (only is None or name in only)}


def found_in(blob, wanted):
    return {name for name, ways in wanted.items() if any(one in blob for one in ways)}


def in_stream(command, wanted):
    """The same for what a command prints, however much that is. Also how many bytes it was."""
    p = subprocess.Popen(command, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL)
    found, rest, size = set(), b"", 0
    while True:
        part = p.stdout.read(1 << 20)
        if not part:
            break
        size += len(part)
        found |= found_in(rest + part, wanted)
        rest = part[-400:]
    p.wait()
    return found, size


def in_files(folders, wanted):
    """The regular files below these folders that hold one of them, also in archives."""
    found, count = {}, 0
    for folder in folders:
        for at, _, names in os.walk(folder):
            for name in names:
                path = at + "/" + name
                try:
                    if not stat.S_ISREG(os.lstat(path).st_mode):
                        continue
                    with open(path, "rb") as f:
                        blob = f.read()
                    if name.endswith(".gz"):
                        blob = gzip.decompress(blob)
                except (OSError, EOFError):
                    continue
                count += 1
                for what in found_in(blob, wanted):
                    found.setdefault(path, set()).add(what)
    return found, count


def audit():
    """The whole audit log as the console shows it."""
    events, path = [], "/audit?limit=100"
    while True:
        status, data, _ = call("GET", path)
        if status != 200:
            ok("the audit log", False, why(status, data))
            return events
        events += data["events"]
        if not data.get("next_cursor"):
            return events
        path = "/audit?limit=100&cursor=" + urllib.parse.quote(data["next_cursor"], safe="")


def control_state():
    """The bytes of the control database with what is not in its file yet."""
    blob = b""
    for end in ("", "-wal", "-shm"):
        if os.path.exists("/var/lib/redgres/redgres.db" + end):
            with open("/var/lib/redgres/redgres.db" + end, "rb") as f:
                blob += f.read()
    return blob


def show(found):
    return {str(where): sorted(what) for where, what in found.items()}


def silent():
    """Nothing that was typed or shown in the terminal, and no owner password."""
    wanted = needles()
    names = ("what was typed", "what the shell showed", "a file that the shell showed", "a wrong password at the terminal", "the owner password")
    if not ok("there is something to look for", all(name in wanted for name in names), sorted(wanted)):
        return
    found, size = in_stream(JOURNAL, wanted)
    ok("nothing typed or shown in the terminal is in a journal, %d MB" % (size >> 20), size > 1 << 20 and not found, sorted(found))
    events = audit()
    opened = [e for e in events if e["action"] == "terminal.open"]
    ok("the audit log has who opened it", len({e["outcome"] for e in opened}) > 1 and all(e["client_ip"] for e in opened), len(opened))
    ok("and nothing of that either", not found_in(json.dumps(events).encode(), wanted), sorted(found_in(json.dumps(events).encode(), wanted)))
    blob = control_state()
    ok("nor has the control database, %d kB" % (len(blob) >> 10), b"terminal.open" in blob and not found_in(blob, wanted), sorted(found_in(blob, wanted)))


# --- the projects and what is secret of them ---

# What an ordinary account can see of the processes of others, again and again, until its
# input ends. A command that gets a password in its arguments is there for a moment only.
LOOKOUT = r"""
import os, select, sys
seen = set()
while not select.select([sys.stdin], [], [], 0)[0]:
    for pid in filter(str.isdigit, os.listdir("/proc")):
        for name in ("cmdline", "environ"):
            try:
                with open("/proc/%s/%s" % (pid, name), "rb") as f:
                    seen.add(name.encode() + b" " + f.read())
            except OSError:
                pass
sys.stdout.buffer.write(b"\n".join(sorted(seen)))
"""


class Lookout:
    def __enter__(self):
        # With pipes and no file, because it may write nowhere and nobody else may read it.
        self.p = subprocess.Popen(["runuser", "-u", "nobody", "--", "python3", "-c", LOOKOUT], stdin=subprocess.PIPE, stdout=subprocess.PIPE, cwd="/",
                                  env={"PATH": "/usr/sbin:/usr/bin:/sbin:/bin"})
        time.sleep(0.5)
        return self

    def __exit__(self, *_):
        self.seen = self.p.communicate(b"\n", timeout=60)[0]


def projects():
    """Two project databases, two Redis users and an API key, and everything that uses their passwords."""
    with Lookout() as lookout:
        console.seed()
        status, data, _ = call("POST", "/postgres/databases", {"database": "books", "owner": "books_owner"})
        ok("a second project database", status == 201, why(status, data))
        books = data["credential"]
        status, data, _ = call("POST", "/redis/users", {"username": "books_cache", "key_pattern": "books_cache:*", "preset": "cache-read-write"})
        ok("a second Redis user", status == 201, why(status, data))
        books_cache = data["credential"]
        found = {"the password of the first project": console.saved()["password"], "the password of the first Redis user": console.saved()["redis"]["password"],
                 "the first password of the second project": books["password"], "the first password of the second Redis user": books_cache["password"]}
        status, data, _ = call("POST", "/postgres/databases/books/credentials/rotate", {"confirmation": "books"})
        if ok("rotate the password of the second project", status == 200, why(status, data)):
            books = data["credential"]
            found["the password of the second project"] = books["password"]
        status, data, _ = call("POST", "/redis/users/books_cache/credentials/rotate", {})
        if ok("rotate the password of the second Redis user", status == 200, why(status, data)):
            books_cache = data["credential"]
            found["the password of the second Redis user"] = books_cache["password"]
        for path in ("/postgres/databases/books/connection/reveal", "/redis/users/books_cache/connection/reveal"):
            status, data, _ = call("POST", path, {})
            ok("show it again", status == 200 and data["credential"]["password"] in found.values(), why(status, data))
        for way in ("direct", "pooled"):
            ok("a program signs in with the new one, " + way, psql(books["urls"][way], "select current_user") == "books_owner")
        text = "AUTH books_cache %s\nSET books_cache:a 1\nAUTH default %s\n" % (books_cache["password"], books_cache["password"])
        out = run(["docker", "exec", "-i", "redgres-redis", "redis-cli", "--no-auth-warning"], text).split()
        ok("and the Redis user", out[:2] == ["OK", "OK"] and any("WRONGPASS" in word for word in out), out[:3])
        status, data, _ = call("POST", "/api-keys", {"name": "door", "capabilities": ["platform.read", "platform.logs", "postgres.read"], "expires_in_days": 1, "owner_password": console.owner()})
        if ok("an API key", status == 201, why(status, data)):
            found["the API key"] = data["secret"]
            keep(KNOWN, **found)
            ok("a program reads with it", by_key("/status")[0] == 200, by_key("/status")[0])
            ok("and gets no terminal", by_key("/terminal")[0] == 403, by_key("/terminal")[0])
        found["the session"], found["the CSRF token"] = console.cookie.split("=", 1)[1], console.csrf
        # The last one is the key with which all saved passwords can be read.
        for name in ("postgres.pass", "redis.pass", "pgadmin/pgadmin.gate", "pgadmin/pgadmin.pass", "pgadmin/pgadmin.master", "secrets/legacy-vault-secret"):
            if os.path.exists("/etc/redgres/" + name):
                found["the file " + name.split("/")[-1]] = read("/etc/redgres/" + name)
        keep(KNOWN, **found)
        # What the jobs of root start gets passwords, too.
        console.backup()
    wanted, seen = needles(), lookout.seen
    ok("an ordinary account sees no password in the arguments or the environment of a program, %d looked at" % seen.count(b"\ncmdline "),
       seen.count(b"\ncmdline ") > 50 and b"pg_dump" in seen and not found_in(seen, wanted), sorted(found_in(seen, wanted)))
    # The way of docs/SECURITY.md for a website that does not trust the ports. The password goes in where nobody else sees it.
    folder = "/run/pgbouncer" if os.path.exists("/usr/bin/rpm") else "/run/postgresql"
    said = as_account("nobody", ["sh", "-c", 'read -r PGPASSWORD; export PGPASSWORD; exec psql -w -XAtq -h "$1" -p 6432 -U books_owner -d books -c "select current_user"', "sh", folder], books["password"] + "\n")[1]
    if folder == "/run/pgbouncer":
        ok("the folder with the socket of PgBouncer is closed to an ordinary account", "Permission denied" in said, said)
    else:
        ok("an ordinary account gets in over the socket of PgBouncer with the password of a project", said == "books_owner", said)


def by_key(path):
    c = console.http.client.HTTPConnection(console.HOST, timeout=60)
    c.request("GET", "/api/v1" + path, headers={"Authorization": "Bearer " + load(KNOWN)["the API key"]})
    r = c.getresponse()
    return r.status, r.read()


def nowhere():
    """The passwords, the session and the API key, wherever this server keeps something."""
    wanted = needles()
    if not ok("there is something to look for", len(wanted) > 15, sorted(wanted)):
        return
    # The files of the installation hold these, and nothing that belongs to a project or the owner.
    own = {name: ways for name, ways in wanted.items() if name.startswith("the file ")}
    others = {name: ways for name, ways in wanted.items() if name not in own}
    blob = control_state()
    ok("no secret is in the control database", b"books_owner" in blob and not found_in(blob, wanted), sorted(found_in(blob, wanted)))
    events = json.dumps(audit()).encode()
    ok("none is in the audit log", b"books_cache" in events and not found_in(events, wanted), sorted(found_in(events, wanted)))
    found, size = in_stream(JOURNAL, wanted)
    ok("none is in a journal, %d MB" % (size >> 20), size > 1 << 20 and not found, sorted(found))
    found, count = in_files(["/var/log"], wanted)
    ok("none is in a file of /var/log, %d files" % count, count > 10 and not found, show(found))
    found, count = in_files(["/tmp", "/var/tmp", "/dev/shm"], wanted)
    ok("none is in /tmp or /dev/shm, %d files" % count, not found, show(found))
    asked, bad = ("/session", "/api-keys", "/status", "/postgres/databases", "/postgres/databases/books", "/postgres/databases/books/connection", "/redis/users", "/redis/users/books_cache",
                 "/redis/users/books_cache/connection", "/postgres/activity", "/postgres/activity/queries", "/backups", "/search?q=books", "/openapi.json", "/server/care"), {}
    for path in asked:
        status, data, _ = call("GET", path)
        found = found_in(json.dumps(data).encode(), wanted)
        if status != 200 or found:
            bad[path] = {status, *found}
    ok("no answer to a reading request has one, %d asked" % len(asked), not bad, bad)
    # Everybody on a server may ask systemd what it starts, with which arguments and environment.
    shown = as_account("nobody", ["systemctl", "show", "--all", "*"])[1].encode()
    ok("systemd tells an ordinary account none", b"Id=redgres.service" in shown and not found_in(shown, wanted), sorted(found_in(shown, wanted)))
    # Every file of the disk, read by root: whoever takes a copy of it. Only the installation keeps passwords in files.
    patterns = "\n".join(sorted({one.decode() for ways in wanted.values() for one in ways})) + "\n"
    r = subprocess.run(["grep", "-rlaF", "-D", "skip", "-f", "-", "--exclude=redgres.swap", *("--exclude-dir=" + name for name in ("proc", "sys", "dev", "vm")), "/"],
                       input=patterns.encode(), capture_output=True, timeout=900, cwd="/")
    where = {path: found_in(open(path, "rb").read(), wanted) for path in r.stdout.decode(errors="replace").splitlines() if os.path.isfile(path)}
    of_others = {path: what & set(others) for path, what in where.items() if what & set(others)}
    ok("no file of this server has a password of a project or the owner, a session or a key", not of_others, show(of_others))
    of_own = sorted(path for path, what in where.items() if what & set(own))
    note("files with a password or key of the installation: " + " ".join(of_own))
    ok("the files that have to hold those are there", {"/etc/redgres/postgres.pass", "/etc/redgres/redis.pass", "/etc/redgres/secrets/legacy-vault-secret"} <= set(where), of_own)
    # Its settings, what systemd hands to the console, and what Docker keeps of a container.
    places = ("/etc/redgres/", "/etc/pgbouncer/userlist.txt", "/var/lib/redgres/secrets/", "/run/credentials/", "/var/lib/docker/containers/", "/var/lib/containerd/", "/run/containerd/")
    strange = [path for path in of_own if not path.startswith(places) or path.endswith(".log")]
    ok("no other file has a password or key of the installation", not strange, strange)
    readable = [path for path in where if as_account("nobody", ["test", "-r", path])[0] == 0]
    ok("and an ordinary account can read none of them", not readable, readable)


# What an ordinary account can read below some folders, and what it can change on the whole disk.
READS = r"""
import os, sys
for folder in sys.argv[1:]:
    for at, folders, names in os.walk(folder):
        for name in names:
            try:
                os.close(os.open(at + "/" + name, os.O_RDONLY | os.O_NONBLOCK | os.O_NOFOLLOW))
                print(at + "/" + name)
            except OSError:
                pass
"""


def closed():
    """What an ordinary account finds in the folders of Redgres."""
    folders = sorted("/var/lib/" + name for name in os.listdir("/var/lib") if name.startswith("redgres")) + ["/etc/redgres", "/etc/pgbouncer", "/etc/ssl/redgres", "/var/log/postgresql"]
    paths = as_account("nobody", ["python3", "-c", READS, *folders])[1].splitlines()
    for path in paths:
        note("an ordinary account can read " + path)
    # What the jobs of root did, for the console, and what the package of PgBouncer leaves readable: its settings and names of databases.
    named = ("/var/lib/redgres-access/", "/var/lib/redgres-care/", "/var/lib/redgres-backup/", "/var/lib/redgres-tls/", "/etc/pgbouncer/pgbouncer.ini", "/var/log/postgresql/pgbouncer.log")
    ok("an ordinary account reads only what the jobs did and how PgBouncer is set", paths and all(p.startswith(named) and "/private/" not in p for p in paths), [p for p in paths if not p.startswith(named)])
    held = {}
    for path in paths:
        with open(path, "rb") as f:
            blob = f.read()
        if found_in(blob, needles()):
            held[path] = found_in(blob, needles())
    ok("and nothing there is secret", not held, show(held))
    names = [name for name in run(["ls", "/var/lib/redgres/backups"]).split()]
    ok("there are backups to look at", names, names)
    code, said = as_account("nobody", ["ls", "/var/lib/redgres/backups"])
    ok("an ordinary account does not even see them", code != 0 and "Permission denied" in said, said)
    loose = [line for line in run(["find", "/var/lib/redgres/backups", "-perm", "/077", "-printf", "%m %p\n"]).splitlines()]
    ok("every file of a backup is for its owner alone", not loose, loose[:5])
    # The databases in a backup are compressed, so what looks at every file sees nothing in them. A saved password that is locked begins with gAAAA.
    wanted, dumps, found = {**needles(), "a locked password": {b"gAAAA"}}, run(["find", "/var/lib/redgres/backups", "-name", "*.dump"]).split(), set()
    for path in dumps:
        found |= in_stream(["pg_restore", "-f", "-", path], wanted)[0]
    ok("the saved passwords in a backup are locked, and no database in it has a password or the key, %d looked at" % len(dumps), found == {"a locked password"}, sorted(found))


# --- secrets in the logs ---

def by_postgres(sql, *more):
    r = subprocess.run(["runuser", "-u", "postgres", "--", "psql", "-Xq", "-d", "postgres", *more], input=sql, capture_output=True, text=True, timeout=60)
    return r.stdout + r.stderr


def to_journal(unit, namespace, text):
    """A line as this unit would write it: from a process in its group, into its journal."""
    code = ("import os, socket, sys\n"
            "open('/sys/fs/cgroup/system.slice/%s/cgroup.procs', 'w').write(str(os.getpid()))\n"
            "s = socket.socket(socket.AF_UNIX, socket.SOCK_DGRAM)\n"
            "s.connect('/run/systemd/journal%s/socket')\n"
            "[s.send(b'MESSAGE=' + line.encode() + b'\\nPRIORITY=4\\n') for line in sys.stdin.read().splitlines()]\n"
            "import time; time.sleep(1)\n") % (unit, namespace)
    return run([sys.executable, "-c", code], text)


def planted():
    """A marker as a password in the real logs of every service, in the ways in which it gets there."""
    put, tags = {}, []

    def new(source, tag, line=None):
        """line is what the page must show beside [hidden], when it is not the name."""
        put[tag] = marker()
        tags.append((source, tag, line or tag))
        return put[tag]

    # PostgreSQL: a statement that fails, one that is slow, values that are bound, an address.
    by_postgres("create role door_fails login;\ncreate role door_slow login;\n")
    out = by_postgres("create role door_fails login password '%s';\n" % new("postgres", "door_fails"))
    ok("PostgreSQL refuses to make a role twice", "already exists" in out, out)
    by_postgres("set log_min_duration_statement = 0;\nalter role door_slow password '%s';\n" % new("postgres", "door_slow"))
    by_postgres("set log_min_duration_statement = 0;\nselect $1::text as door_bound, $2::text \\bind one '%s' \\g\n" % new("postgres", "door_bound", "arameters: "))
    by_postgres("select 'postgresql://door_address:%s@db.example.com/shop' from no_such_table;\n" % new("postgres", "door_address"))
    by_postgres("create table door_users (id int primary key, api_token text unique);\ninsert into door_users values (1, '%s');\n"
                "insert into door_users select 2, api_token from door_users;\ndrop table door_users;\n" % new("postgres", "api_token"))
    by_postgres("drop role door_fails;\ndrop role door_slow;\n")

    # PgBouncer: the name of a database can hold anything.
    url = urllib.parse.urlsplit(console.saved()["urls"]["pooled"])
    name = "door_pooled password=%s" % new("pgbouncer", "door_pooled")
    psql(urllib.parse.urlunsplit(url._replace(path="/" + urllib.parse.quote(name, safe=""))), "select 1")

    # Redis: a script can write into its log.
    lines = ["door_redis requirepass %s" % new("redis", "door_redis"), "door_rule ACL SETUSER shop on >%s ~shop:* +@all" % new("redis", "door_rule"),
             "door_uri redis://default:%s@127.0.0.1:6380/0" % new("redis", "door_uri")]
    text = "AUTH %s\n" % read("/etc/redgres/redis.pass") + "".join('EVAL "redis.log(redis.LOG_WARNING, ARGV[1])" 0 "%s"\n' % line for line in lines)
    out = run(["docker", "exec", "-i", "redgres-redis", "redis-cli"], text)
    ok("Redis writes into its log", out.startswith("OK") and "ERR" not in out, "it did not")

    # The console, in its own journal.
    out = to_journal("redgres.service", ".redgres", "\n".join([
        json.dumps({"level": "ERROR", "msg": "door_json", "password": new("redgres", "door_json")}),
        json.dumps({"level": "ERROR", "msg": "door_error", "error": "cannot connect to `host=127.0.0.1 user=redgres_admin password=%s database=postgres`" % new("redgres", "door_error")}),
        json.dumps({"level": "WARN", "msg": "door_header", "error": "Get https://api.cloudflare.com/client/v4: Authorization: Bearer %s" % new("redgres", "door_header")})]))
    ok("a line of the console", out == "", out)

    # The tunnel: its unit, with another program in it. It has no token here, so it does not run.
    lines = ["door_tunnel INF Starting tunnel --token %s" % new("tunnel", "door_tunnel"), "door_metadata TUNNEL_TOKEN=%s" % new("tunnel", "door_metadata"),
             "door_upstream ERR request failed cf-access-client-secret: %s" % new("tunnel", "door_upstream")]
    folder = "/run/systemd/system/cloudflared-redgres.service.d"
    os.makedirs(folder, exist_ok=True)
    with open(os.open(folder + "/test.conf", os.O_WRONLY | os.O_CREAT, 0o600), "w") as f:
        f.write("[Unit]\nConditionPathExists=\n[Service]\nType=oneshot\nRestart=no\nLoadCredential=\nExecStart=\n" + "".join("ExecStart=/bin/echo '%s'\n" % line for line in lines))
    out = run(["sh", "-c", "systemctl daemon-reload && systemctl start cloudflared-redgres.service; systemctl is-failed cloudflared-redgres.service"])
    os.remove(folder + "/test.conf")
    os.rmdir(folder)
    run(["sh", "-c", "systemctl daemon-reload; systemctl reset-failed cloudflared-redgres.service"])
    ok("lines of the unit of the tunnel", out == "inactive", out)

    # And by any program of this server.
    run(["logger", "-t", "door", "door_system login with password=%s" % new("system", "door_system")])
    run(["logger", "-p", "authpriv.warning", "-t", "door", "door_auth: PWD=/root ; USER=root ; COMMAND=/usr/bin/mysql --password=%s" % new("sign-ins", "door_auth")])
    with open("/dev/kmsg", "w") as f:
        f.write("door_kernel secret=%s\n" % new("kernel", "door_kernel"))
    keep(MARKERS, markers=put, tags=tags)
    time.sleep(2)


def hidden():
    """Every log on the page, with the marker of each line."""
    known = load(MARKERS)
    if not ok("there is something to look for", len(known.get("tags", [])) > 10, len(known.get("tags", []))):
        return
    # Without this the next two checks would say nothing: the logs themselves do have them.
    names = {tag: {value.encode()} for tag, value in known["markers"].items()}
    raw = in_stream(JOURNAL, names)[0]
    for command in (["docker", "logs", "redgres-redis"], ["sh", "-c", "cat /var/log/postgresql/*.log"]):
        raw |= in_stream(["sh", "-c", 'exec "$@" 2>&1', "sh", *command], names)[0]
    ok("every marker is in a log of this server", raw == set(names), sorted(set(names) - raw))
    status, data, _ = call("GET", "/logs")
    sources = [s["id"] for s in data.get("sources", [])]
    ok("the page has all logs", len(sources) == 16, sources)
    pages, leaked, answers = {}, {}, []
    for source in sources:
        status, data, _ = call("GET", "/logs/%s?limit=500" % source)
        if status != 200:
            answers.append((source, why(status, data)))
        pages[source] = json.dumps(data)
        found = found_in(pages[source].encode(), names)
        if found:
            leaked[source] = found
    ok("every log answers", not answers, answers)
    ok("no log shows a marker", not leaked, show(leaked))
    for source, tag, line in known["tags"]:
        texts = [e["text"] for e in json.loads(pages[source])["entries"] if line in e["text"]]
        ok("the page %s has the line %s, with the secret blanked" % (source, tag), any("[hidden]" in text for text in texts), "it is there without [hidden]" if texts else "the line is not there")
    # Whoever may read logs could otherwise try a password until a line answers.
    told = []
    for source, tag, _ in known["tags"]:
        path = "/logs/%s?limit=20&q=%s" % (source, known["markers"][tag])
        if [call("GET", path)[1].get("entries"), json.loads(by_key(path)[1]).get("entries")] != [[], []]:
            told.append((source, tag))
    ok("a search for the secret finds nothing, also with an API key", not told, told)


# --- who may write or start what Redgres brought ---

# What an image of a container holds has no effect outside of it, as long as nobody gets into these folders.
IMAGES = ("/var/lib/docker/", "/var/lib/containerd/")
REACHES = "import os, sys; [print(p) for p in sys.stdin.read().splitlines() if os.path.lexists(p)]"


def reached(paths):
    """Without the files of images that no account but root reaches."""
    inside = [p for p in paths if p.startswith(IMAGES)]
    open_ones = {p for account in ("nobody", "redgres", "postgres") if inside and run(["id", "-u", account]) for p in as_account(account, ["python3", "-c", REACHES], "\n".join(inside))[1].splitlines()}
    return [p for p in paths if p not in inside or p in open_ones]


def writable(account):
    """The files and folders of the whole disk that an account can change."""
    return [p for p in as_account(account, ["find", "/", "-xdev", "(", "-type", "f", "-o", "-type", "d", ")", "-writable", "-print"])[1].splitlines() if p.startswith("/")]


def privileged():
    """Everything on this machine by which an account gets the rights of another one."""
    find = lambda *what: [p for p in run(["find", "/", "-xdev", *what, "-print"]).splitlines() if p.startswith("/")]
    rules = [p for folder in ("/etc/sudoers.d", "/etc/polkit-1", "/usr/share/polkit-1/rules.d", "/usr/share/polkit-1/actions", "/etc/dbus-1", "/usr/share/dbus-1/system.d", "/etc/cron.d", "/etc/cron.daily",
                                 "/etc/cron.hourly", "/var/spool/cron", "/etc/pam.d", "/etc/security", "/etc/profile.d", "/etc/ld.so.conf.d", "/etc/systemd/system-generators") for p in run(["find", folder, "-type", "f"]).splitlines() if p.startswith(folder)]
    groups = {line.split(":")[0]: line.split(":")[3] for line in read("/etc/group").splitlines() if line.count(":") == 3 and line.split(":")[3]}
    return {"setuid": reached(find("-type", "f", "-perm", "/6000")), "capabilities": reached(run(["sh", "-c", "getcap -r / 2>/dev/null | awk '{ print $1 }'"]).splitlines()),
            "rules": rules, "sudoers": read("/etc/sudoers") if os.path.exists("/etc/sudoers") else "", "groups": groups,
            "writable": writable("nobody")}


def before():
    keep(BEFORE, **privileged())
    note("before Redgres: %d setuid files" % len(load(BEFORE)["setuid"]))


def by_package(path):
    """The package that brought a file, or nothing."""
    command = ["rpm", "-qf", "--qf", "%{NAME}", path] if os.path.exists("/usr/bin/rpm") else ["dpkg", "-S", path]
    r = subprocess.run(command, capture_output=True, text=True)
    return r.stdout.split(":")[0].strip() if r.returncode == 0 else ""


def weak(path):
    """The first part on the way to a file that somebody else than root can exchange."""
    at = ""
    for part in path.strip("/").split("/"):
        at += "/" + part
        s = os.lstat(at)
        if stat.S_ISLNK(s.st_mode):
            if s.st_uid != 0:
                return at
            found = weak(os.path.realpath(at))
            if found:
                return found
        elif s.st_uid != 0 or s.st_mode & 0o022 and not (stat.S_ISDIR(s.st_mode) and s.st_mode & stat.S_ISVTX):
            return "%s (%s %o)" % (at, s.st_uid, stat.S_IMODE(s.st_mode))
    return ""


def units():
    """The units of Redgres, and what each starts."""
    names = run(["sh", "-c", "systemctl list-unit-files --no-legend --plain '*redgres*' | awk '{ print $1 }'"]).split()
    found = {}
    for name in names:
        one = name.replace("@.", "@x.")
        shown = dict(line.split("=", 1) for line in run(["systemctl", "show", "-p", "FragmentPath,DropInPaths,User,ExecStart,ExecStartPre,EnvironmentFiles", one]).splitlines() if "=" in line)
        found[name] = {"files": [shown.get("FragmentPath", "")] + shown.get("DropInPaths", "").split(), "user": shown.get("User", ""),
                       "starts": re.findall(r"path=(\S+)", shown.get("ExecStart", "") + shown.get("ExecStartPre", "")), "environment": re.findall(r"(\S+) \(ignore_errors", shown.get("EnvironmentFiles", ""))}
    return found


# What no request and no other account may change: accounts, sign-in to the databases, the boot, what runs.
STATE = """sha256sum /etc/shadow /etc/passwd /etc/group /etc/redgres/postgres.pass /etc/redgres/redis.pass /etc/postgresql/*/main/pg_hba.conf /var/lib/pgsql/*/data/pg_hba.conf /etc/pgbouncer/* 2>/dev/null
find /etc/systemd/system /usr/libexec/redgres /opt/redgres -type f -exec sha256sum {} +
cat /proc/sys/kernel/random/boot_id; systemctl is-active redgres pgbouncer docker ssh sshd cron crond; systemctl show -p MainPID redgres pgbouncer docker; ls /var/lib/redgres/backups; ls /etc/letsencrypt/live 2>/dev/null"""


def rights():
    was, now = load(BEFORE), privileged()
    if not ok("there is a machine of before to compare with", "setuid" in was, list(was)):
        return
    for name, what in (("setuid or setgid file", "setuid"), ("file with a capability", "capabilities"), ("rule for sudo, polkit, D-Bus, cron or PAM", "rules")):
        new = sorted(set(now[what]) - set(was[what]))
        # A package of the system can bring one of its own, which is not for Redgres to change.
        own = [p for p in new if "redgres" in p or not by_package(p)]
        for path in new:
            note("new: %s, of the package %s" % (path, by_package(path) or "none"))
        ok("Redgres brought no " + name, not own, own)
    ok("sudoers is what it was", now["sudoers"] == was["sudoers"])
    members = {g: m for g, m in now["groups"].items() if was["groups"].get(g) != m}
    ok("nobody got into a group", not any(m for g, m in members.items() if g not in ("ssl-cert",)), members)
    ok("the account of the console is in no other group", run(["id", "-nG", "redgres"]) == "redgres", run(["id", "-nG", "redgres"]))
    new = sorted(set(now["writable"]) - set(was["writable"]))
    new = [p for p in new if not p.startswith(("/tmp", "/var/tmp", "/run", "/dev"))]
    ok("an ordinary account can write nothing that came with it", not new, new[:10])

    found = units()
    ok("every unit of Redgres is looked at", len(found) > 20, len(found))
    bad = {}
    for name, unit in found.items():
        for path in unit["files"] + (unit["starts"] if unit["user"] in ("", "root") else []):
            if path and os.path.exists(path) and weak(path):
                bad[name] = weak(path)
        if unit["user"] in ("", "root"):
            for path in unit["environment"]:
                bad[name] = "reads " + path
    ok("only root can change a unit and what it starts as root", not bad, bad)
    was_so = run(["sh", "-c", STATE])
    helpers = [p for folder in ("/usr/libexec/redgres", "/opt/redgres", "/etc/redgres/tls-targets") for p in run(["find", folder, "!", "-type", "l"]).splitlines()]
    bad = [p for p in helpers if p.startswith("/") and (os.lstat(p).st_uid != 0 or os.lstat(p).st_mode & 0o022)]
    ok("nor can another account change a helper or the program, %d files" % len(helpers), len(helpers) > 10 and not bad, bad[:5])

    # Its settings, the password that it can change, and the two of its own that it reads.
    allowed = ("/etc/redgres/redgres.env", "/etc/redgres/postgres.pass", "/etc/redgres/redis.url")
    mine = writable("redgres")
    other = [p for p in mine if p not in allowed and p not in was["writable"] and not p.startswith(("/var/lib/redgres/", "/tmp", "/var/tmp", "/run", "/dev")) and p != "/var/lib/redgres"]
    ok("the account of the console writes only to its own folder and its settings", "/var/lib/redgres" in mine and not other, other[:10])

    refused, let_in = set(), []
    for account in ("nobody", "redgres"):
        started = []
        for name in sorted(found):
            if name.endswith((".service", ".socket", ".timer")) and "@" not in name:
                for what in ("start", "stop"):
                    code, said = as_account(account, ["systemctl", "--no-ask-password", what, name])
                    if code == 0:
                        started.append((what, name))
        ok("the account %s cannot start or stop one of them" % account, not started, started)
        tried = {}
        for command in (["terminal", "on", "--password-stdin"], ["terminal", "off"], ["terminal", "status"], ["terminal", "serve"], ["logs", "serve"], ["logs", "tidy"], ["care", "run"], ["access", "apply"], ["access", "close"],
                        ["backup", "run"], ["backup", "due"], ["backup", "restore-job"], ["backup", "copies", "serve"], ["backup", "copies", "off"], ["backup", "status"], ["backup", "export", "/tmp/all"], ["restore"], ["restore", "--stop"],
                        ["setup-link"], ["two-step", "off"]):
            code, said = as_account(account, ["timeout", "20", BINARY, *command], console.owner() + "\n")
            if code == 0:
                tried[" ".join(command)] = said[:80]
        # The state of the console belongs to its own account.
        fine = {"backup status", "two-step off"} if account == "redgres" else set()
        ok("the account %s gets nothing done with the program" % account, not set(tried) - fine, {what: said for what, said in tried.items() if what not in fine})
        # A script that finds nothing to do ends well for everybody. What it did is looked at below.
        for path in os.listdir("/usr/libexec/redgres"):
            as_account(account, ["timeout", "20", "/usr/libexec/redgres/" + path], "")
        for name, port, user, database, sql in (("PostgreSQL", "5432", "postgres", "postgres", "select 1"), ("PgBouncer", "6432", "redgres_admin", "pgbouncer", "show version")):
            for host in ("/run/postgresql", "/run/pgbouncer", "127.0.0.1"):
                code, said = as_account(account, ["psql", "-w", "-XAtq", "-h", host, "-p", port, "-U", user, "-d", database, "-c", sql])
                # "Permission denied" is the folder with the socket of PgBouncer on AlmaLinux.
                if re.search("FATAL|no password supplied|Permission denied", said):
                    refused.add((name, host[0]))
                if code == 0:
                    let_in.append((account, name, host))
    ok("neither gets into PostgreSQL or PgBouncer without a password, over their sockets and on 127.0.0.1", len(refused) == 4 and not let_in, let_in or refused)
    ok("all of that and every script of root, started by each of them, changed nothing", run(["sh", "-c", STATE]) == was_so)


# One call to the socket of a helper: what it is sent comes in, and its answer goes out.
CALLER = r"""
import socket, sys
s = socket.socket(socket.AF_UNIX)
s.settimeout(30)
try:
    s.connect(sys.argv[1])
    s.sendall(sys.stdin.buffer.read())
    s.shutdown(socket.SHUT_WR)
    print("answer:", s.makefile("rb").read(300).decode(errors="replace").strip())
except OSError as e:
    print("refused:", type(e).__name__)
"""


def ask(account, path, request, group=None):
    text = request if isinstance(request, str) else json.dumps(request) + "\n"
    return as_account(account, ["python3", "-c", CALLER, "/run/redgres-%s.sock" % path], text, group)[1]


def sockets():
    """The three helpers that answer on a socket."""
    for name in ("terminal", "logs", "copies"):
        path = "/run/redgres-%s.sock" % name
        got = run(["stat", "-c", "%U:%G %a", path])
        ok("the socket for %s is for root and the console" % name, got == "root:redgres 660", got)
        got = ask("nobody", name, {"op": "status"})
        ok("an ordinary account does not reach it", got == "refused: PermissionError", got)
        # The mode of the file lets this one in, and the helper looks who it is.
        got = ask("nobody", name, {"op": "sources"}, group="redgres")
        ok("nor does one with the group of the console", not re.search(r'"(sources|state|entries)"', got), got)
        for kind, request in (("an unknown request", {"op": "run", "command": "id"}), ("a word that is none of a request", {"op": "status", "shell": "/bin/sh"}),
                              ("no JSON", "GET / HTTP/1.1\r\n\r\n"), ("a line without end", "{" * 40000)):
            got = ask("redgres", name, request)
            ok("%s: the helper refuses %s" % (name, kind), re.search(r'"(refused|error)":|^(answer:|refused: \w+)$', got) and "uid=" not in got, got)
    for request, kind in (({"op": "open", "password": marker(), "owner": "0" * 64, "cols": 80, "rows": 24}, "a shell without the password"),
                          ({"op": "attach", "key": "A" * 43, "owner": "0" * 64, "cols": 80, "rows": 24}, "a shell with a key that it made up"),
                          ({"op": "password", "password": marker(), "new_password": marker() + marker()}, "a new password for the terminal")):
        got = ask("redgres", "terminal", request)
        ok("the console alone does not get " + kind, '"refused"' in got and '"key":"' not in got, got)
    for request, kind in (({"op": "read", "source": "../../etc/shadow", "limit": 10}, "a file by its path"), ({"op": "read", "source": "--file=/etc/shadow", "limit": 10}, "an option for journalctl"),
                          ({"op": "read", "source": "system", "limit": 100000}, "a page without end"), ({"op": "read", "source": "system", "limit": 5, "before": "s=/etc/shadow"}, "a place in a log that is none")):
        got = ask("redgres", "logs", request)
        ok("the console does not get %s from the log helper" % kind, '"error":"' in got, got)
    place = {"kind": "sftp", "address": "192.0.2.20", "folder": "x", "user": "x", "sign_in": "key", "host_key": ""}
    for request, kind in (({"op": "save", "password": marker(), "choice": {"place": place, "file_password": marker() * 2, "keep_days": 1, "after_own": True}}, "another place for the copies"),
                          ({"op": "off", "password": marker()}, "an end of the copies")):
        got = ask("redgres", "copies", request)
        ok("nor %s without the password" % kind, '"refused":"' in got, got)


NOW = lambda: time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime())


def requests():
    """Files in the place of the requests for the jobs of root, as a web process under foreign control would put them there."""
    owned = "/root/door-was-open"
    word = marker()
    shell = "$(touch %s)" % owned
    state = lambda: run(["sh", "-c", STATE])
    care = lambda **more: {"id": secrets.token_hex(16), "at": NOW(), **more}
    jobs = {
        "server-care.request": ("redgres-care", [care(action="run", command="touch " + owned), care(action="restart", service="ssh; touch " + owned), care(action="restart", service="ssh"),
                                                 care(action="extension-on", extension="plpython3u", database="shop"), care(action="extension-on", extension="pg_trgm", database="postgres"),
                                                 care(action="upgrade", version="../../../root/door"), care(action="clean", plan="0" * 32, parts=["/etc"])]),
        "backup.request": ("redgres-backup", [care(remove=["../../../../etc"]), care(action="restore"), {"id": shell, "at": NOW()}]),
        "restore.request": ("redgres-restore", [care(action="restore", backup="../../../etc", what="database", database="shop", way="replace"), care(action="restore", backup="0" * 32, what="database", database=shell, way="beside"),
                                                care(action="forget", kept="../../.."), care(action="everything")]),
        "postgres-access.request": ("redgres-access", [{"id": secrets.token_hex(16), "open": True, "host": "192.0.2.2\nhost all all 0.0.0.0/0 trust", "sources": ["192.0.2.20/32"], "at": NOW()},
                                                       {"id": secrets.token_hex(16), "open": True, "host": "192.0.2.2", "sources": ["all all trust #"], "at": NOW()}, {"open": True}]),
        "tls-issue.request": ("redgres-tls-issue", ["db.example.com;%s rs.example.com\n" % shell, "--config=/etc/shadow --domain=x\n", "cleanup_domain_tls " + shell]),
        "log-limit": ("redgres-logs-tidy", ["1; touch %s\n" % owned, "-1\n", "9" * 400]),
    }
    # These two keep their file: it is what the owner chose, and the job reads it again.
    kept = ("postgres-access.request", "log-limit")
    was, start, trouble, ran = state(), since(), {}, []

    def one(name, unit, wrong):
        path = "/var/lib/redgres/" + name
        shown = lambda what: run(["systemctl", "show", "-p", what, "--value", unit + ".service"])
        kinds = [("a request with %s" % sorted(w)[-1] if isinstance(w, dict) else "a request of words", w if isinstance(w, str) else json.dumps(w)) for w in wrong]
        kinds += [("5 MB", word * 250000), ("a link to /etc/shadow", ("ln", "-s", "/etc/shadow", path)), ("a link that leads nowhere", ("ln", "-s", "/nowhere", path)), ("a pipe", ("mkfifo", path)),
                  ("a folder", ("mkdir", path))]
        for kind, what in kinds:
            as_account("redgres", ["rm", "-rf", path])
            # Taking the file away can start the job as well, and while it runs it sees no other change.
            last, quiet = "", 0
            for _ in range(150):
                if quiet == 6:
                    break
                time.sleep(0.4)
                now = shown("InvocationID")
                quiet = quiet + 1 if now == last and shown("ActiveState") in ("inactive", "failed") else 0
                last = now
            if isinstance(what, tuple):
                code, said = as_account("redgres", what)
            else:
                # As the console does it: written beside, then renamed.
                code, said = as_account("redgres", ["sh", "-c", "umask 077; cat >%s.new~ && mv -f %s.new~ %s" % (path, path, path)], what)
            if code != 0:
                trouble[name + ", " + kind] = said
            # A link that leads nowhere starts nothing. Everything else has to be looked at, by a job that comes to its end.
            looked, over = kind == "a link that leads nowhere", False
            for _ in range(60):
                time.sleep(0.5)
                looked = looked or shown("InvocationID") != last
                over = looked and shown("ActiveState") in ("inactive", "failed") and (name in kept or not os.path.exists(path))
                if over:
                    break
            if looked and kind != "a link that leads nowhere":
                ran.append(name)
            if not over:
                trouble[name + ", " + kind] = "no job looked at it" if not looked else "the job still runs" if shown("ActiveState") not in ("inactive", "failed") else "still there"
        as_account("redgres", ["rm", "-rf", path])

    threads = [threading.Thread(target=one, args=(name, *job)) for name, job in jobs.items()]
    for t in threads:
        t.start()
    for t in threads:
        t.join()
    note("wrong requests that a job of root looked at: %d" % len(ran))
    for what, how in trouble.items():
        note("%s: %s" % (what, how))
    ok("each job of root takes a wrong request away and ends", not trouble and set(ran) == set(jobs), len(trouble))
    time.sleep(3)
    wrong_token()
    ok("none of them did anything", state() == was, [line for line in state().splitlines() if line not in was.splitlines()][:5])
    ok("nor anything that a request smuggled in", not os.path.exists(owned))
    paths = [name for name in units() if name.endswith(".path") and name != "cloudflared-redgres.path"]
    down = [name for name in paths if run(["systemctl", "is-active", name]) != "active"]
    ok("every job still waits for the next request", len(paths) > 6 and not down, down)
    failed = [name for name in run(["sh", "-c", "systemctl --failed --no-legend --plain | awk '{ print $1 }'"]).split() if "redgres" in name]
    note("failed units after that: " + (" ".join(failed) or "none"))
    run(["systemctl", "reset-failed"])
    root = next(line for line in read("/etc/shadow").splitlines() if ":" in line)
    found, size = in_stream([*JOURNAL, "--since", start], {"a line of /etc/shadow": {root.encode()}, "what a request said": {(word * 3).encode()}, "a command in one": {shell.encode()}})
    ok("the journal repeats nothing of them", size > 0 and not found, sorted(found))
    status, data, _ = call("GET", "/postgres/access")
    ok("PostgreSQL is still closed", status == 200 and data["access"]["open"] is False, (status, (data.get("access") or {}).get("open")))
    out = by_postgres("select count(*) from pg_extension where extname in ('plpython3u')", "-At")
    ok("and has no language that runs as its own account", out.strip() == "0", out)


def wrong_token():
    """The token of the tunnel is a file of the console, too, and systemd reads it as root."""
    path, looked = "/var/lib/redgres/secrets/cloudflared-tunnel-token", []
    for command, text in ((["ln", "-sfn", "/etc/shadow", path], None), (["sh", "-c", "umask 077; cat >%s.new~ && mv -f %s.new~ %s" % (path, path, path)], "--config /etc/shadow --loglevel debug\n")):
        last = run(["systemctl", "show", "-p", "InvocationID", "--value", "cloudflared-redgres.service"])
        as_account("redgres", ["sh", "-c", 'mkdir -p -m 700 "${1%/*}"; rm -f "$1"', "sh", path])
        as_account("redgres", command, text)
        for _ in range(20):
            time.sleep(0.5)
            if run(["systemctl", "show", "-p", "InvocationID", "--value", "cloudflared-redgres.service"]) != last:
                looked.append(text)
                break
        time.sleep(3)
    ok("the tunnel does not start with a token that is none", len(looked) == 2 and run(["systemctl", "is-active", "cloudflared-redgres.service"]) != "active", (len(looked), run(["systemctl", "is-active", "cloudflared-redgres.service"])))
    as_account("redgres", ["rm", "-f", path])
    run(["systemctl", "stop", "cloudflared-redgres.service"])


def shut():
    """The last request, a link as well: it takes the setup address out of the firewall, and nothing else."""
    rules = lambda: run(["sh", "-c", "ufw show added 2>/dev/null; firewall-cmd --list-all-zones 2>/dev/null; true"])
    was, before = run(["sh", "-c", STATE]), rules()
    ok("the firewall has a rule for the setup address", "8989" in before, "none")
    path = "/var/lib/redgres/bootstrap-ufw-remove.requested"
    as_account("redgres", ["ln", "-s", "/etc/shadow", path])
    for _ in range(40):
        time.sleep(0.5)
        if not os.path.lexists(path) and run(["systemctl", "is-active", "redgres-bootstrap-ufw-remove.service"]) != "activating":
            break
    ok("the request of the console takes it away", not os.path.lexists(path) and "8989" not in rules(), "the request is there" if os.path.lexists(path) else "the rule is there")
    # Where root holds the port with a socket of systemd, that goes with it.
    same = lambda text: {line for line in text.splitlines() if "8989" not in line and "redgres-setup.socket" not in line}
    other = same(before + "\n" + was) ^ same(rules() + "\n" + run(["sh", "-c", STATE]))
    ok("and nothing else", not other, sorted(other)[:3])


def containers():
    """Name, address and port of each container with a network of its own."""
    for name, port in (("redgres-redis", 6379), ("redgres-redisinsight", 5540)):
        for address in run(["docker", "inspect", "-f", "{{ range .NetworkSettings.Networks }}{{ .IPAddress }} {{ end }}", name]).split():
            print(name, address, port)


def uptime():
    """How many seconds the console runs without a restart."""
    started = int(run(["systemctl", "show", "-p", "ActiveEnterTimestampMonotonic", "--value", "redgres"]))
    print(int(time.clock_gettime(time.CLOCK_MONOTONIC) - started / 1e6))


if __name__ == "__main__":
    command, rest = sys.argv[1], sys.argv[2:]
    if command in ("way", "plain"):
        elsewhere()
    if command not in ("card", "before", "wall", "containers", "uptime"):
        console.sign_in()
    globals()[command](*rest)
