#!/usr/bin/env python3
"""Redis Insight on this virtual machine: only the owner gets in, through the console. Called by run.sh, as root.

usage: insight.py [before]
  before   on the server of an older version: saves a connection there, and shows what the update closes

Prints one line "ok ..." or "not ok ..." for each check, and never a password or an answer of the API.
"""
import base64, http.client, json, os, re, secrets, subprocess, sys, time, urllib.parse

CONSOLE, DOOR = 8790, 5540
SOCKET = "/var/lib/redgres/redisinsight-door/http.sock"
NAME = "saved before the update"
session = {}

# What a program gets that knows all three ways: its port up to 1.6.2, its container, and its socket.
DIRECT = """
import socket, sys
got = []
for name, kind, address in (("port", socket.AF_INET, ("127.0.0.1", 5542)), ("container", socket.AF_INET, (sys.argv[1], 5540)), ("socket", socket.AF_UNIX, sys.argv[2])):
    try:
        with socket.socket(kind) as s:
            s.settimeout(3)
            s.connect(address)
            s.sendall(b"GET /api/databases HTTP/1.0\\r\\nHost: localhost\\r\\n\\r\\n")
            s.recv(1) and got.append(name)
    except OSError:
        pass
print(" ".join(got) or "nothing")
"""


def ok(name, good, info=""):
    print("ok     " + name if good else "not ok %s: %s" % (name, str(info)[:400]), flush=True)
    return good


def read(path):
    with open(path, encoding="utf-8") as f:
        return f.read().strip()


def run(command, text=None):
    r = subprocess.run(command, input=text, capture_output=True, text=True, timeout=60, cwd="/")
    return (r.stdout + r.stderr).strip()


def ask(port, method, path, body=None, head=None):
    c = http.client.HTTPConnection("127.0.0.1", port, timeout=30)
    c.request(method, path, None if body is None else json.dumps(body), {"Content-Type": "application/json", **(head or {})})
    r = c.getresponse()
    data = r.read()
    return r.status, data, r


def console(method, path, body=None):
    status, data, r = ask(CONSOLE, method, "/api/v1" + path, body, {"Origin": "http://127.0.0.1:%d" % CONSOLE, **session})
    return status, json.loads(data or b"{}"), r


def answers(port, path):
    for _ in range(90):
        try:
            return ask(port, "GET", path)
        except OSError:
            time.sleep(1)


def redis(*commands):
    text = "".join(line + "\n" for line in ("AUTH " + read("/etc/redgres/redis.pass"), *commands))
    return run(["docker", "exec", "-i", "redgres-redis", "redis-cli"], text).splitlines()[1:]


def look(what):
    return run(["docker", "inspect", "-f", what, "redgres-redisinsight"])


def direct(user):
    """What a program of this account gets without the console. Two websites of one server are two such accounts."""
    address = look("{{range .NetworkSettings.Networks}}{{.IPAddress}} {{end}}").split()[0]
    return run(as_user(user) + ["python3", "-c", DIRECT, address, SOCKET])


def as_user(user):
    return ["setpriv", "--reuid=%d" % user, "--regid=%d" % user, "--clear-groups", "--"]


def before():
    """Up to 1.6.2 every program of the server got in, and this saves what the update has to keep."""
    password = secrets.token_hex(16)
    redis("ACL SETUSER vm_insight reset on >%s ~vm:* &vm:* +@all" % password)
    answers(5542, "/api/health/")
    ask(5542, "PATCH", "/api/settings", {"agreements": {"eula": True, "analytics": False, "encryption": False, "notifications": False}})
    status, _, _ = ask(5542, "POST", "/api/databases", {"host": "redgres-redis", "port": 6379, "name": NAME, "username": "vm_insight", "password": password})
    ok("a connection is saved in the Redis Insight of before", status == 201, status)
    ok("which every program could open", direct(65534) == "port container", direct(65534))


def frame(payload):
    mask = os.urandom(4)
    size = bytes([0x80 | len(payload)]) if len(payload) < 126 else b"\xfe" + len(payload).to_bytes(2, "big")
    return b"\x81" + size + mask + bytes(b ^ mask[i % 4] for i, b in enumerate(payload))


def heard(f):
    """The next message of a WebSocket, or nothing when it is closed."""
    head = f.read(2)
    if len(head) < 2 or head[0] & 15 == 8:
        return b""
    size = head[1] & 127
    return f.read(int.from_bytes(f.read({126: 2, 127: 8}[size]), "big") if size > 125 else size)


def websocket(jar, database):
    """The page Pub/Sub of Redis Insight: what is published in Redis arrives there by itself."""
    c = http.client.HTTPConnection("127.0.0.1", DOOR, timeout=20)
    c.request("GET", "/socket.io/?EIO=4&transport=websocket&instanceId=" + database, headers={
        **jar, "Connection": "Upgrade", "Upgrade": "websocket", "Sec-WebSocket-Version": "13", "Sec-WebSocket-Key": base64.b64encode(os.urandom(16)).decode()})
    s = c.sock
    f = s.makefile("rb")
    first = f.readline()
    while f.readline().strip():
        pass
    if b" 101 " not in first:
        ok("a WebSocket opens", False, first)
        return None, None
    heard(f)
    for line in (b"40/pub-sub,", b'42/pub-sub,0["subscribe",{"subscriptions":[{"channel":"vm:news","type":"s"}]}]'):
        s.sendall(frame(line))
        heard(f)
    redis("PUBLISH vm:news a-real-message")
    got = heard(f)
    ok("a WebSocket brings what happens in Redis", b"a-real-message" in got, len(got))
    return s, f


def in_the_console():
    status, data, r = console("POST", "/auth/login", {"username": "admin", "password": read("/root/vm/owner.pass")})
    if not ok("sign in", status == 200, status):
        return
    session.update({"Cookie": r.getheader("Set-Cookie").split(";")[0], "X-CSRF-Token": data["csrf_token"]})
    parts = {c["id"]: c["state"] for c in console("GET", "/status")[1].get("components", [])}
    ok("the console finds it well", parts.get("tool_links") == "ok", parts.get("tool_links"))
    got = answers(DOOR, "/api/databases")[0]
    ok("without a ticket its door is closed", got in (303, 403), got)
    status, data, _ = console("POST", "/tools/redisinsight/launch", {})
    if not ok("the console opens it", status == 200, status):
        return
    ticket = urllib.parse.urlsplit(data["launch_url"])
    status, _, r = ask(DOOR, "GET", ticket.path + "?" + ticket.query)
    cookie = (r.getheader("Set-Cookie") or "").split(";")[0]
    ok("the ticket opens the door", status == 303 and cookie != "", status)
    status, _, r = ask(DOOR, "GET", ticket.path + "?" + ticket.query)
    ok("and works once", status in (303, 403) and not r.getheader("Set-Cookie"), status)
    jar = {"Cookie": cookie}
    status, page, _ = ask(DOOR, "GET", "/", head=jar)
    script = re.search(rb'src="(/[^"]+\.js)"', page)
    ok("its page is there", status == 200 and b"<title>Redis Insight</title>" in page, status)
    ok("with its program", script and ask(DOOR, "GET", script[1].decode(), head=jar)[0] == 200, script)
    saved = [one["id"] for one in json.loads(ask(DOOR, "GET", "/api/databases", head=jar)[1]) if one["name"] == NAME]
    if not ok("the connection of before is still there", len(saved) == 1, len(saved)):
        return
    line = "/api/databases/%s/cli" % saved[0]
    window = json.loads(ask(DOOR, "POST", line, {}, jar)[1]).get("uuid")
    word = secrets.token_hex(8)
    status, _, _ = ask(DOOR, "POST", "%s/%s/send-command" % (line, window), {"command": "SET vm:insight " + word, "outputFormat": "TEXT"}, jar)
    ok("a command in it reaches Redis", redis("GET vm:insight") == [word], status)
    s, f = websocket(jar, saved[0])
    ask(DOOR, "DELETE", "/api/databases/" + saved[0], head=jar)
    status, _, _ = console("POST", "/auth/logout", {})
    got = ask(DOOR, "GET", "/api/databases", head=jar)[0]
    ok("after the sign-out the door is closed", status in (200, 204) and got in (303, 403), (status, got))
    if s:
        # Longer than the 15 seconds in which the console closes it.
        s.settimeout(25)
        try:
            while heard(f):
                pass
            closed = True
        except OSError as e:
            closed = isinstance(e, ConnectionError)
        ok("and the open WebSocket ends", closed)
        s.close()


def main():
    # What the console tells the owner to do when it does not answer.
    run(["docker", "restart", "redgres-redisinsight"])
    end = time.monotonic() + 60
    while direct(0) != "socket" and time.monotonic() < end:
        time.sleep(1)
    ok("started again, it opens its socket and nothing else", direct(0) == "socket", direct(0))
    unit = "/run/systemd/system/redgres.service.d"
    # The console opens it over its domain only, and this machine has none.
    os.makedirs(unit, exist_ok=True)
    with open(unit + "/insight.conf", "w") as f:
        f.write("[Service]\nEnvironment=REDGRES_REDISINSIGHT_URL=https://redis.example.org\n")
    try:
        run(["sh", "-c", "systemctl daemon-reload && systemctl restart redgres"])
        answers(CONSOLE, "/api/v1/healthz")
        in_the_console()
    finally:
        os.remove(unit + "/insight.conf")
        if not os.listdir(unit):
            os.rmdir(unit)
        run(["sh", "-c", "systemctl daemon-reload && systemctl restart redgres"])
        answers(CONSOLE, "/api/v1/healthz")
        redis("DEL vm:insight", "ACL DELUSER vm_insight")
    # 1000 is the account of the image, and on this machine somebody else.
    for user in (65534, 1000):
        ok("a program of account %d gets nothing past the console" % user, direct(user) == "nothing", direct(user))
    data = "/proc/%s/root/data" % look("{{.State.Pid}}")
    ok("and account 1000 cannot read its files", "Permission denied" in run(as_user(1000) + ["ls", data]) and os.path.exists(data + "/redisinsight.db"))
    network = look("{{range $name, $_ := .NetworkSettings.Networks}}{{$name}} {{end}}").split()[0]
    guest = ["docker", "run", "--rm", "--network", network, "--entrypoint", "timeout", run(["docker", "inspect", "-f", "{{.Config.Image}}", "redgres-redis"]), "10", "redis-cli"]
    ok("a container beside it reaches Redis", re.search("PONG|NOAUTH", run(guest + ["-h", "redgres-redis", "PING"])))
    got = run(guest + ["-h", "redgres-redisinsight", "-p", "5540", "PING"])
    ok("but not Redis Insight", "Connection refused" in got, got)


if sys.argv[1:] == ["before"]:
    before()
else:
    main()
