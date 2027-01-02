#!/usr/bin/env python3
"""The owner at the console of this virtual machine, over its API. Called by run.sh, as root.

usage: console.py account | seed | data | by-hand | redis present|missing | url direct|pooled | open ADDRESS SOURCE | close | terminal | twostep |
                  alerts | calm | extensions | extended [restore] | named | packages | backup | without | restores | schedule | download FILE |
                  copies | copied | fetch FILE | logs | updates | memory | activity on|off | reboot | rebooted | pgadmin | waiting | reaches | hide

Prints one line "ok ..." or "not ok ..." for each check. The logs of the workflow are public,
so an answer of the API is never printed: only its status and the code of its error.
"""
import base64, hmac, http.client, json, os, pty, re, socket, subprocess, sys, time, urllib.parse

HOST = "127.0.0.1:8790"
ORIGIN = "http://" + HOST
HERE = "/root/vm"
SAVED = HERE + "/credentials.json"
DB, ROLE, REDIS_USER = "shop", "shop_owner", "shop_cache"
MAPS, MAPS_ROLE = "maps", "maps_owner"
NEAR = "select id from places order by spot <-> '[8,8,8]' limit 1"
cookie = csrf = None


def ok(name, good, info=""):
    print("ok     " + name if good else "not ok %s: %s" % (name, str(info)[:400]), flush=True)
    return good


def note(text):
    print("       " + text, flush=True)


def read(path):
    with open(path, encoding="utf-8") as f:
        return f.read().strip()


def call(method, path, body=None):
    c = http.client.HTTPConnection(HOST, timeout=60)
    head = {"Origin": ORIGIN, "Content-Type": "application/json"}
    if cookie:
        head.update({"Cookie": cookie, "X-CSRF-Token": csrf})
    c.request(method, "/api/v1" + path, None if body is None else json.dumps(body), head)
    r = c.getresponse()
    data = r.read()
    try:
        data = json.loads(data or b"{}")
    except ValueError:
        data = {}
    return r.status, data, r.getheader("Set-Cookie")


def why(status, data):
    error = data.get("error") or {}
    return "%s %s %s" % (status, error.get("code", ""), error.get("fields") or "")


def sign_in():
    global cookie, csrf
    cookie = csrf = None
    status, data, new = call("POST", "/auth/login", {"username": "admin", "password": owner()})
    if status != 200:
        ok("sign in", False, why(status, data))
        sys.exit(1)
    cookie, csrf = new.split(";")[0], data["csrf_token"]


def owner():
    return read(HERE + "/owner.pass")


def soon(good):
    """The list of extensions is up to two seconds old when somebody else than the console changed something."""
    for _ in range(10):
        if good():
            return True
        time.sleep(0.5)
    return False


def saved():
    return json.loads(read(SAVED))


def save(value):
    with open(os.open(SAVED, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600), "w") as f:
        json.dump(value, f)


def run(command, text=None, **env):
    r = subprocess.run(command, input=text, capture_output=True, text=True, timeout=120, env={**os.environ, **env})
    return (r.stdout + r.stderr).strip()


def psql(url, sql):
    # The address goes in through the environment, so that no list of processes shows it.
    out = run(["sh", "-c", 'exec psql -w -XAtq "$TARGET" -c "$SQL"'], TARGET=url, SQL=sql, PGCONNECT_TIMEOUT="10")
    return re.sub(r"\S+://\S+", "[address]", out)


def redis(*command):
    c = saved()["redis"]
    text = "AUTH %s %s\n%s\n" % (c["username"], c["password"], " ".join(command))
    return run(["docker", "exec", "-i", "redgres-redis", "redis-cli", "--no-auth-warning"], text).splitlines()[-1]


# --- a project ---

def seed():
    status, data, _ = call("GET", "/status")
    parts = {c["id"]: c["state"] for c in data.get("components", [])}
    ok("the console reaches PostgreSQL, PgBouncer and Redis",
       all(parts.get(p) == "ok" for p in ("redgres_state", "postgres_direct", "pgbouncer", "redis")), parts)
    status, data, _ = call("POST", "/postgres/databases", {"database": DB, "owner": ROLE})
    if not ok("create a project database", status == 201, why(status, data)):
        sys.exit(1)
    pg = data["credential"]
    status, data, _ = call("POST", "/redis/users", {"username": REDIS_USER, "key_pattern": REDIS_USER + ":*", "preset": "cache-read-write"})
    if not ok("create a Redis user", status == 201, why(status, data)):
        sys.exit(1)
    save({"urls": pg["urls"], "password": pg["password"], "redis": {k: data["credential"][k] for k in ("username", "password")}})
    out = psql(pg["urls"]["direct"], "create table items (id bigserial primary key, way text); insert into items (way) values ('direct')")
    ok("write a row with the direct address", out == "", out)
    out = psql(pg["urls"]["pooled"], "insert into items (way) values ('pooled')")
    ok("write a row with the pooled address", out == "", out)
    out = redis("SET", REDIS_USER + ":greeting", "hello")
    ok("write a key into Redis", out == "OK", out)


def data():
    for way in ("direct", "pooled"):
        out = psql(saved()["urls"][way], "select string_agg(way, ' ' order by id) from items")
        ok("the rows are there, read with the %s address" % way, out.startswith("direct pooled"), out)
    out = redis("GET", REDIS_USER + ":greeting")
    ok("the key is there", out == "hello", out)
    out = redis("GET", "other:greeting")
    ok("a key of others is refused", "NOPERM" in out, out)


def by_hand():
    """A database that somebody made in psql and closed: what the console says, then the command of its page, then the same again."""
    name, path = "by_hand", "/postgres/databases/by_hand"

    def postgres(sql, database="postgres"):
        return run(["runuser", "-u", "postgres", "--", "psql", "-XAtq", "-v", "ON_ERROR_STOP=1", "-d", database], sql)

    def rotate():
        return call("POST", path + "/credentials/rotate", {"confirmation": name})[:2]

    out = postgres("create role by_hand login;\ncreate database by_hand owner by_hand;\nrevoke connect on database by_hand from public;\n")
    ok("somebody makes a database by hand", out == "", out)
    status, data, _ = call("GET", "/postgres/databases")
    found = {d["name"]: d for d in data.get("databases") or []}
    ok("it stands in the list as such, with its size", found.get(name, {}).get("managed") is False and found[name]["size_bytes"], (status, sorted(found), found.get(name)))
    ok("the others are those of Redgres", found.get(DB, {}).get("managed") is True and found[DB]["size_bytes"], (status, sorted(found)))
    status, data = rotate()
    ok("Rotate says why it cannot", status == 409, why(status, data))
    # The same as in web/src/features/postgres/takeOver.ts.
    out = run(["bash", "-c", """runuser -u postgres -- psql -X -v role='by_hand' <<<'GRANT :"role" TO redgres_admin WITH ADMIN TRUE, INHERIT TRUE, SET TRUE'"""])
    ok("the command of its page hands the user over", out == "GRANT ROLE", out)
    status, data = rotate()
    if ok("Rotate works now", status == 200, why(status, data)):
        url = data["credential"]["urls"]["direct"]
        status, data, _ = call("PUT", path + "/connection-limit", {"connection_limit": 30})
        ok("the console changes how many connections it may use", status == 200, why(status, data))
        out = psql(url, "select current_user, rolconnlimit from pg_roles where rolname = current_user")
        ok("a program signs in with the new address", out == "by_hand|30", out)
        status, data = rotate()
        ok("one more Rotate leaves that number alone", status == 200 and postgres("select rolconnlimit from pg_roles where rolname = 'by_hand'\n") == "30", why(status, data))
    out = postgres("drop database by_hand with (force);\ndrop role by_hand;\n") + postgres("delete from project_credentials where role_name = 'by_hand';\n", "database_console_vault")
    ok("and it is gone again", out == "", out)


def redis_url(was):
    """The URL on the page of a Redis user. A user from before 1.4 has no saved password until Rotate."""
    path = "/redis/users/" + REDIS_USER
    status, data, _ = call("GET", path + "/connection")
    ok("the password of the Redis user is " + was, (data.get("saved_credential") or {}).get("status") == was, (why(status, data), data.get("saved_credential")))
    if was == "missing":
        status, data, _ = call("POST", path + "/connection/reveal", {})
        ok("so it cannot be shown", status == 404, why(status, data))
        status, data, _ = call("POST", path + "/credentials/rotate", {})
        if not ok("Rotate makes a new one and saves it", status == 200 and data["credential"].get("one_time") is False, why(status, data)):
            return
        save({**saved(), "redis": {k: data["credential"][k] for k in ("username", "password")}})
    status, data, _ = call("POST", path + "/connection/reveal", {})
    if not ok("show the URL of the Redis user again", status == 200 and data["credential"]["password"] == saved()["redis"]["password"], why(status, data)):
        return
    url = urllib.parse.urlsplit(data["credential"]["urls"]["primary"])
    s = socket.create_connection((url.hostname, url.port), 10)
    s.sendall(("AUTH %s %s\r\nGET %s:greeting\r\nQUIT\r\n" % (url.username, url.password, REDIS_USER)).encode())
    out = s.makefile("rb").read().decode()
    ok("a program on this server connects with it", url.scheme == "redis" and out.split("\r\n")[:3] == ["+OK", "$5", "hello"], (url.scheme, out[:80]))


# --- access from other computers ---

def reveal():
    status, data, _ = call("POST", "/postgres/databases/%s/connection/reveal" % DB, {})
    if ok("show the addresses again", status == 200, why(status, data)):
        save({**saved(), "urls": data["credential"]["urls"]})


def access(want, body):
    status, data, _ = call("PUT", "/postgres/access", body)
    if not ok("ask for it", status == 202, why(status, data)):
        return
    start = time.time()
    while time.time() - start < 180:
        time.sleep(1)
        status, data, _ = call("GET", "/postgres/access")
        if status == 200 and not data["access"]["applying"]:
            break
    a = data.get("access", {})
    ok("PostgreSQL is %s after %d s" % ("open" if want else "closed", time.time() - start),
       a.get("open") is want and not a.get("failed"), {k: a.get(k) for k in ("open", "applying", "failed", "closed_because")})
    ok("the firewall backs it", a.get("firewall") == "on", a.get("firewall"))
    reveal()


# --- pgAdmin ---

def walk(port, path, head=None, jar=None):
    """Follows redirects as a browser does, with its cookies: the last status and the last path."""
    jar, status = {} if jar is None else jar, 0
    for _ in range(10):
        c = http.client.HTTPConnection("127.0.0.1", port, timeout=60)
        c.request("GET", path, headers={**(head or {}), "Cookie": "; ".join("%s=%s" % one for one in jar.items())})
        r = c.getresponse()
        r.read()
        for line in r.headers.get_all("Set-Cookie") or []:
            name, value = line.split(";")[0].split("=", 1)
            jar[name] = value
        status = r.status
        if status not in (301, 302, 303, 307, 308):
            break
        path = urllib.parse.urljoin(path, r.getheader("Location"))
        path = urllib.parse.urlunsplit(("", "") + urllib.parse.urlsplit(path)[2:4] + ("",))
    return status, path.split("?")[0]


def pgadmin_runs():
    for _ in range(90):
        try:
            if walk(5052, "/misc/ping") == (200, "/misc/ping"):
                break
        except OSError:
            pass
        time.sleep(2)


def pgadmin():
    """The owner comes in through the console, and nobody else on this server does."""
    pgadmin_runs()
    # The console opens it over its domain only, and this machine has none.
    unit = "/run/systemd/system/redgres.service.d"
    os.makedirs(unit, exist_ok=True)
    with open(unit + "/test.conf", "w") as f:
        f.write("[Service]\nEnvironment=REDGRES_PGADMIN_URL=https://pgadmin.example.org\n")
    try:
        run(["sh", "-c", "systemctl daemon-reload && systemctl restart redgres"])
        care()
        status, data, _ = call("POST", "/tools/pgadmin/launch", {})
        if ok("the console opens pgAdmin", status == 200, why(status, data)):
            ticket, jar = urllib.parse.urlsplit(data["launch_url"]), {}
            walk(5050, ticket.path + "?" + ticket.query, None, jar)
            got = walk(5050, "/browser/", None, jar)
            ok("the owner is signed in to it", got == (200, "/browser/"), got)
            # pgAdmin is away, and a website waits in its place for the secret.
            run(["docker", "stop", "redgres-pgadmin"])
            other = subprocess.Popen(["runuser", "-u", "nobody", "--", "python3", "-m", "http.server", "5052", "--bind", "127.0.0.1"], cwd="/", stdout=subprocess.DEVNULL, stderr=subprocess.PIPE, text=True)
            time.sleep(3)
            direct, got = walk(5052, "/direct")[0], walk(5050, "/browser/", None, jar)[0]
            run(["pkill", "-u", "nobody", "-f", "http.server 5052"])
            asked = other.communicate(timeout=30)[1]
            ok("another program in its place gets nothing from the console", (direct, got) == (404, 503) and "/direct" in asked and "/browser" not in asked, (direct, got))
            run(["docker", "start", "redgres-pgadmin"])
            pgadmin_runs()
    finally:
        os.remove(unit + "/test.conf")
        os.rmdir(unit)
        run(["sh", "-c", "systemctl daemon-reload && systemctl restart redgres"])
        care()
    user = {"X-Forwarded-User": "admin@redgres.com", "Remote-User": "admin@redgres.com"}
    secret = {"X-Pgadmin-Webserver-Secret": read("/etc/redgres/pgadmin/pgadmin.gate")}
    ok("the secret of the console signs in", walk(5052, "/browser/", {**user, **secret})[0] == 200)
    for name, head in (("the name of the owner alone", user), ("a wrong secret", {**user, "X-Pgadmin-Webserver-Secret": "x" * 32}), ("the secret without a name", secret)):
        got = walk(5052, "/browser/", head)
        ok(name + " does not", got != (200, "/browser/"), got)
    shown = run(["docker", "inspect", "redgres-pgadmin"]) + run(["ps", "-eo", "args"]) + run(["docker", "logs", "redgres-pgadmin"])
    ok("the secret is in no process list, setting or log of the container", secret["X-Pgadmin-Webserver-Secret"] not in shown)


# --- the second step at sign-in ---

def app_code(key, steps=0):
    """What the app on the phone shows, some half minutes from now (RFC 6238)."""
    mac = hmac.digest(base64.b32decode(key), int(time.time() // 30 + steps).to_bytes(8, "big"), "sha1")
    at = mac[-1] & 15
    return "%06d" % ((int.from_bytes(mac[at:at + 4], "big") & 0x7FFFFFFF) % 1000000)


def with_code(code):
    """The password and then a code. Returns the answer to the code."""
    global cookie, csrf
    cookie = csrf = None
    status, data, new = call("POST", "/auth/login", {"username": "admin", "password": owner()})
    if status != 200 or data.get("step") != "code":
        return status, data
    cookie, csrf = new.split(";")[0], ""
    status, data, new = call("POST", "/auth/login/code", {"code": code})
    if status == 200:
        cookie, csrf = re.search("redgres_session=[^;]+", new).group(0), data["csrf_token"]
    return status, data


def seen_from(*command):
    """The address in the audit log after a wrong sign-in with the header of the tunnel, sent by this program."""
    # A request with that header is one from outside, and those have to name the public address.
    public = re.search("^REDGRES_BASE_URL=(.*)$", read("/etc/redgres/redgres.env"), re.M).group(1)
    out = run([*command, "curl", "-s", "-o", "/dev/null", "-w", "%{http_code}", "-H", "Origin: " + public, "-H", "Content-Type: application/json",
               "-H", "CF-Connecting-IP: 203.0.113.50", "-d", '{"username":"admin","password":"wrong"}', ORIGIN + "/api/v1/auth/login"])
    status, data, _ = call("GET", "/audit?limit=20")
    last = next((e for e in data.get("events") or [] if e["action"] == "owner.login" and e["outcome"] != "success"), {})
    return "%s %s" % (out, last.get("client_ip"))


def twostep():
    """Turns it on as Settings does, signs in with it, and turns it off as root. Then who may say where a visitor comes from."""
    binary = "/opt/redgres/current/redgres"
    status, data, _ = call("POST", "/auth/two-step/start", {"owner_password": owner()})
    if not ok("the console makes a key for the app", status == 200 and len(data.get("qr") or []) > 20, why(status, data)):
        return
    key, code = data["key"], app_code(data["key"])
    status, data, _ = call("POST", "/auth/two-step/on", {"code": code})
    recovery = data.get("recovery_codes") or []
    ok("a code turns the second step on", status == 200 and len(recovery) == 10, why(status, data))
    ok("what opens the key belongs to the service alone", run(["stat", "-c", "%U:%G %a", "/var/lib/redgres/secrets/two-step.key"]) == "redgres:redgres 600")
    status, data = with_code(code)
    ok("the same code does not open the console", status == 401 and (data.get("error") or {}).get("code") == "code_wrong", why(status, data))
    status, data = with_code(app_code(key, 1))
    ok("the password and the next code do", status == 200, why(status, data))
    status, data = with_code(recovery[0])
    ok("so does a recovery code", status == 200, why(status, data))
    status, data = with_code(recovery[0])
    ok("but only once", status == 401, why(status, data))
    log = run(["journalctl", "--namespace=+redgres", "--no-pager", "-o", "cat"])
    ok("neither the key nor a recovery code is in a log", not any(s in log for s in [key, *recovery]))
    out = [run([binary, "two-step", what]).split(":")[0].split(".")[0] for what in ("status", "off", "off", "status")]
    ok("root turns it off", out == ["The second step is on", "The second step is off now", "The second step was off already", "The second step is off"], out)
    sign_in()

    got = seen_from("runuser", "-u", "nobody", "--")
    ok("another program cannot say where a visitor comes from", got == "401 127.0.0.1", got)
    got = seen_from()
    ok("nor can root, while the tunnel is that of Redgres", got == "401 127.0.0.1", got)
    # The unit of the tunnel has such an account, and there is no tunnel here.
    got = seen_from("systemd-run", "--quiet", "--wait", "--pipe", "-p", "DynamicUser=yes", "-p", "User=cloudflared-redgres", "--")
    ok("the tunnel can", got == "401 203.0.113.50", got)


# --- terminal ---

def frame(kind, payload):
    mask = os.urandom(4)
    size = bytes([0x80 | len(payload)]) if len(payload) < 126 else b"\xfe" + len(payload).to_bytes(2, "big")
    return bytes([0x80 | kind]) + size + mask + bytes(b ^ mask[i % 4] for i, b in enumerate(payload))


def terminal():
    status, data, _ = call("GET", "/terminal")
    ok("the terminal is on", (data.get("terminal") or {}).get("state") == "ready", (data.get("terminal") or {}).get("state"))
    status, data, _ = call("POST", "/terminal/open", {"password": "not the password", "cols": 80, "rows": 24})
    ok("a wrong password does not open it", status == 403, why(status, data))
    status, data, _ = call("POST", "/terminal/open", {"password": owner(), "cols": 80, "rows": 24})
    if not ok("the owner password opens it", status == 200, why(status, data)):
        return
    s = socket.create_connection(("127.0.0.1", 8790), 20)
    f = s.makefile("rb")
    s.sendall(("GET /api/v1/terminal/stream HTTP/1.1\r\nHost: %s\r\nOrigin: %s\r\nCookie: %s\r\nConnection: Upgrade\r\n"
               "Upgrade: websocket\r\nSec-WebSocket-Version: 13\r\nSec-WebSocket-Key: %s\r\n"
               "Sec-WebSocket-Protocol: redgres.terminal.v1\r\n\r\n"
               % (HOST, ORIGIN, cookie, base64.b64encode(os.urandom(16)).decode())).encode())
    first = f.readline()
    while f.readline().strip():
        pass
    seen = b""
    if b" 101 " in first:
        s.sendall(frame(1, json.dumps({"type": "attach", "key": data["terminal"]["key"], "cols": 80, "rows": 24, "after": 0}).encode()))
        s.sendall(frame(2, b"echo answer=$((6 * 7)) by=$(id -un)\n"))
        end = time.time() + 20
        while b"answer=42 by=root" not in seen and time.time() < end:
            head = f.read(2)
            if len(head) < 2:
                break
            size = head[1] & 127
            size = int.from_bytes(f.read({126: 2, 127: 8}[size]), "big") if size > 125 else size
            payload = f.read(size)
            seen += payload if head[0] & 15 == 2 else b""
    ok("a command runs in it as root", b"answer=42 by=root" in seen, first)
    s.close()
    status, data, _ = call("POST", "/terminal/end")
    ok("the terminal ends", status == 200, why(status, data))


# --- messages when something is wrong ---

TOLD = HERE + "/told.log"
# Somebody in the own network who gets the messages. It keeps which finding began or ended, and never the text.
LISTENER = """
import http.server, json, sys
class Listener(http.server.BaseHTTPRequestHandler):
    def do_POST(self):
        body = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
        with open(sys.argv[2], "a") as told:
            told.write("".join(("over " if f["over"] else "trouble ") + f["id"] + "\\n" for f in body["findings"]) or body["kind"] + "\\n")
        self.send_response(204)
        self.end_headers()
    def log_message(self, *_):
        pass
http.server.HTTPServer((sys.argv[1], 8999), Listener).serve_forever()
"""


def told():
    return read(TOLD).splitlines()


def findings():
    status, data, _ = call("GET", "/status")
    return [f["id"] for f in data.get("findings", [])] if status == 200 else [why(status, data)]


def wait_for(line, limit):
    start = time.time()
    while line not in told() and time.time() - start < limit:
        time.sleep(3)
    return time.time() - start


def alerts():
    """Redis stops for some minutes, and the owner is told."""
    found = findings()
    ok("every service answers, pgAdmin and Redis Insight too", not [f for f in found if f.endswith("_down")], found)
    note("what needs a look: " + (" ".join(found) or "nothing"))
    own = re.search(r"inet ([0-9.]+)", run(["ip", "-4", "-o", "address", "show", "docker0"])).group(1)
    open(os.open(TOLD, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600), "w").close()
    listener = subprocess.Popen([sys.executable, "-c", LISTENER, own, TOLD], start_new_session=True, stdin=subprocess.DEVNULL, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    for _ in range(50):  # until it listens
        with socket.socket() as s:
            if s.connect_ex((own, 8999)) == 0:
                break
        time.sleep(0.2)
    way = {"kind": "web", "address": "http://%s:8999/told" % own, "own_network": True}
    status, data, _ = call("POST", "/alerts/ways", {**way, "owner_password": "not the password"})
    ok("a wrong password adds no way", status == 403, why(status, data))
    status, data, _ = call("POST", "/alerts/ways", {**way, "owner_password": owner()})
    if not ok("a way for the messages", status == 201, why(status, data)):
        listener.kill()
        return
    save({**saved(), "alerts": {"way": data["added"], "listener": listener.pid}})
    ok("its file is only for the console", run(["stat", "-c", "%U %a", "/var/lib/redgres/secrets/alerts.json"]) == "redgres 600")
    status, data, _ = call("POST", "/alerts/ways/%s/test" % data["added"])
    ok("the test arrives", status == 200 and told() == ["test"], (why(status, data), told()))
    run(["docker", "stop", "redgres-redis"])
    took = wait_for("trouble redis_down", 420)
    ok("the message about Redis comes, %d s" % took, told().count("trouble redis_down") == 1, told())
    ok("the console says the same", "redis_down" in findings(), findings())
    run(["docker", "start", "redgres-redis"])
    for _ in range(30):
        if redis("PING") == "PONG":
            return
        time.sleep(1)
    ok("Redis is back", False)


def calm():
    """Minutes after alerts, because a service has to answer for a while before it counts as well again."""
    took = wait_for("over redis_down", 600)
    seen = [line for line in told() if line.endswith("redis_down")]
    ok("one message at the start and one at the end, %d s more" % took, seen == ["trouble redis_down", "over redis_down"], told())
    ok("the console says the same", "redis_down" not in findings(), findings())
    way = saved()["alerts"]["way"]
    status, data, _ = call("DELETE", "/alerts/ways/" + way, {"owner_password": owner()})
    ok("the way is removed", status == 200 and way not in [w["id"] for w in data["ways"]], why(status, data))
    wait_for("changed", 30)
    ok("and hears of it once more", told().count("changed") == 1, told())
    os.kill(saved()["alerts"]["listener"], 9)


# --- backup and logs ---

def backup():
    start = time.time()
    subprocess.run(["systemctl", "start", "redgres-backup.service"], capture_output=True)
    status, data, _ = call("GET", "/backup")
    got = [(data.get(k) or {}).get("outcome") for k in ("last_run", "last_restore_test")]
    ok("a backup and its restore test, %d s" % (time.time() - start), got == ["succeeded", "succeeded"], (status, got))


def without():
    """Somebody stopped Redis: every database is saved and tested all the same, and it says what is missing."""
    subprocess.run(["docker", "stop", "redgres-redis"], capture_output=True)
    r = subprocess.run(["systemctl", "start", "redgres-backup.service"], capture_output=True)
    subprocess.run(["docker", "start", "redgres-redis"], capture_output=True)
    status, data, _ = call("GET", "/backup")
    last, run, test = (data.get(k) or {} for k in ("last_backup", "last_run", "last_restore_test"))
    gap = [{"part": "redis", "reason": "redis_unavailable"}]
    ok("a backup while Redis is stopped fails for Redis only", r.returncode != 0 and run.get("failure_code") == "redis_unavailable" and last.get("without") == gap, (status, run, last.get("without")))
    ok("its databases passed the restore test", test.get("outcome") == "succeeded" and last.get("failed_databases") == [] and last.get("untested") == [], (test, last.get("failed_databases")))
    page = backups()
    one = page["backups"][0]
    ok("the page has it, and a database can be deleted with it", one["without"] == gap and one["redis"] is None and one["test"] == "passed" and
       DB in [d["name"] for d in one["databases"] if d["test"] == "passed"] and page["drop_backup_id"] == one["id"], {k: one[k] for k in ("without", "redis", "test")})
    r = subprocess.run(["/opt/redgres/current/redgres", "backup", "status"], capture_output=True, text=True)
    ok("the terminal says it, too", "WITHOUT REDIS" in r.stdout, "it does not")
    for _ in range(60):
        parts = {c["id"]: c["state"] for c in call("GET", "/status")[1].get("components", [])}
        if parts.get("redis") == "ok":
            break
        time.sleep(1)
    backup()
    ok("the next one has Redis again", backups()["backups"][0]["without"] == [], backups()["backups"][0]["without"])


def backups():
    status, data, _ = call("GET", "/backups")
    if status != 200:
        ok("the page Backup and restore", False, why(status, data))
        sys.exit(1)
    return data


def job(name, kind, path, body=None, limit=600):
    """Asks for one, and waits for its end."""
    status, data, _ = call("POST", "/backups/" + path, body or {})
    if not ok(name + ": taken", status == 202, why(status, data)):
        return {}
    start, r = time.time(), {}
    while time.time() - start < limit:
        time.sleep(0.5)
        r = backups()[kind] or {}
        if r.get("id") == data["id"] and not r["running"] and not r["waiting"]:
            break
    else:
        r["failed"] = "no end after %d s" % limit
    ok("%s, %d s" % (name, time.time() - start), r["failed"] == "" and not r.get("left_count"), {k: r.get(k) for k in ("failed", "detail", "step", "left_out")})
    return r


def exchange(name, what):
    kept = [k for k in backups()["kept"] if k["what"] == what]
    if ok("one is kept", len(kept) == 1, [k["name"] for k in kept]):
        job(name, "restore", "kept/%s/exchange" % kept[0]["id"], {"owner_password": owner()})


def restores():
    """A mistake in the database and in Redis, the way back, its undo, and back again."""
    url = saved()["urls"]["pooled"]
    rows = lambda: psql(url, "select string_agg(way, ' ' order by id) from items")
    key = lambda: redis("GET", REDIS_USER + ":greeting")
    made = job("back up now", "backup", "run")
    good = rows()
    psql(url, "delete from items")
    redis("SET", REDIS_USER + ":greeting", "mistake")
    wanted = {"backup_id": made.get("backup_id"), "way": "replace"}
    status, data, _ = call("POST", "/backups/restore", {**wanted, "what": "redis", "owner_password": "not the password"})
    ok("a wrong password restores nothing", status == 403, why(status, data))
    wanted["owner_password"] = owner()
    job("bring the database back", "restore", "restore", {**wanted, "what": "database", "database": DB})
    ok("its rows are there, with the same address", rows() == good, rows())
    exchange("undo it", "database")
    ok("the mistake is back", rows() == "", rows())
    exchange("and the other way again", "database")
    ok("the rows are there again", rows() == good, rows())
    job("bring Redis back", "restore", "restore", {**wanted, "what": "redis"})
    ok("the key is there, with the same user", key() == "hello", key())
    exchange("undo that", "redis")
    ok("the changed key is back", key() == "mistake", key())
    exchange("and Redis the other way again", "redis")
    for k in backups()["kept"]:
        job("delete what was kept of " + (k["of"] or "Redis"), "restore", "kept/%s/delete" % k["id"], {"name_confirmation": k["name"] or "redis", "owner_password": owner()})
    ok("nothing is kept any more", backups()["kept"] == [])


def schedule():
    """The owner chooses when; the timer asks, and the backup is made. The hour is not waited for:
    root makes the choice and the last automatic backup two days older."""
    before = backups()["schedule"]
    ok("automatic backups are on", before["enabled"] and before["days"] and not before["stopped"] and before["next_at"], before)
    on = {"enabled": True, "days": ["mon", "tue", "wed", "thu", "fri", "sat", "sun"], "time": time.strftime("%H:00"), "keep_days": 30}
    choose = lambda **new: call("PUT", "/backups/schedule", {**on, "owner_password": owner(), **new})
    status, data, _ = choose(owner_password="not the password")
    ok("a wrong password changes nothing", status == 403 and backups()["schedule"] == before, why(status, data))
    file, record = "/var/lib/redgres/backup-schedule.json", "/var/lib/redgres-backup/backup.json"

    def ask():
        """The timer, two days later."""
        old = time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime(time.time() - 2 * 86400))
        for path, key in ((file, "since"), (record, "daily_at")):
            with open(path, "r+", encoding="utf-8") as f:
                value = json.load(f)
                f.seek(0)
                f.truncate()
                json.dump({**value, key: old}, f)
        had = backups()["backups"][0]["id"]
        r = subprocess.run(["systemctl", "start", "redgres-backup-due.service"], capture_output=True, text=True)
        for _ in range(240):
            time.sleep(0.5)
            now = backups()
            if now["backup"] and now["backup"]["running"]:
                continue
            if now["backups"][0]["id"] != had:
                return r.returncode, now["backups"][0]["by"]
            if _ > 10:
                break
        return r.returncode, "none"

    status, data, _ = choose(enabled=False)
    ok("turned off", status == 200 and not data["schedule"]["enabled"] and data["schedule"]["next_at"] is None, why(status, data))
    ok("then nothing is made", ask() == (0, "none"))
    status, data, _ = choose()
    ok("every day at %s, kept for 30 days" % on["time"], status == 200 and data["keep_days"] == backups()["keep_days"] == 30, why(status, data))
    got = ask()
    ok("then the timer leads to a backup", got == (0, "timer"), got)
    r = subprocess.run(["/opt/redgres/current/redgres", "backup", "status"], capture_output=True, text=True)
    ok("the terminal says when", "every day at %s, next " % on["time"] in r.stdout.split("\n")[0], r.stdout.split("\n")[0])
    status, data, _ = choose(every=5)
    ok("every 5 hours is no choice", status == 400, why(status, data))
    status, data, _ = choose(every=6)
    ok("four a day", status == 200 and len(data["schedule"]["times"]) == 4 and on["time"] in data["schedule"]["times"], why(status, data))
    tested = backups()["drop_backup_id"]
    got, page = ask(), backups()
    ok("another one of this day is made, and only saved", got == (0, "timer") and page["backups"][0]["test"] == "not_tested" and
       page["backups"][0]["untested"] == [{"part": "databases", "reason": "once_a_day"}], (got, page["backups"][0]["test"], page["backups"][0]["untested"]))
    ok("the tested one stays the one for a deletion", page["drop_backup_id"] == tested, page["drop_backup_id"] == page["backups"][0]["id"])
    status, data, _ = choose(**{k: before[k] for k in ("enabled", "days", "time", "every")}, keep_days=7)
    ok("and back", status == 200, why(status, data))


def download(path):
    """The newest backup as one locked file, with a password of its own beside it."""
    password = base64.urlsafe_b64encode(os.urandom(18)).decode()
    with open(os.open(HERE + "/file.pass", os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600), "w") as f:
        f.write(password + "\n")
    status, data, _ = call("POST", "/backups/%s/download" % backups()["backups"][0]["id"], {"file_password": password, "owner_password": owner()})
    if not ok("ask for the file", status == 200, why(status, data)):
        return
    c = http.client.HTTPConnection(HOST, timeout=300)
    c.request("GET", "/api/v1/backups/download/" + data["ticket"], headers={"Cookie": cookie})
    r = c.getresponse()
    with open(os.open(path, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600), "wb") as f:
        while block := r.read(1 << 20):
            f.write(block)
    with open(path, "rb") as f:
        head = f.read(21)
    ok("the file came whole, and it is locked", r.status == 200 and os.path.getsize(path) == data["size_bytes"] and head == b"age-encryption.org/v1", (r.status, os.path.getsize(path), data["size_bytes"]))


# The account for copies, which inside.sh makes: this machine is the other server, too.
OTHER = "offsite"


def know(key):
    """The owner adds the key of Redgres on the other server."""
    folder = "/home/%s/.ssh" % OTHER
    with open(folder + "/authorized_keys", "w") as f:
        f.write(key + "\n")
    subprocess.run("chown -R %s: %s; restorecon -R %s 2>/dev/null" % (OTHER, folder, folder), shell=True)


def copies():
    """Each backup goes to a server with SFTP, once its key is known on both sides."""
    ok("no copies leave a new installation", backups()["copies"]["available"] and not backups()["copies"]["on"], backups()["copies"])
    status, data, _ = call("POST", "/backups/copies/key", {})
    if not ok("Redgres has a key for SFTP", data.get("key", "").startswith("ssh-ed25519 "), why(status, data)):
        return
    password = base64.urlsafe_b64encode(os.urandom(18)).decode()
    with open(os.open(HERE + "/copies.pass", os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600), "w") as f:
        f.write(password + "\n")
    place = {"kind": "sftp", "address": "127.0.0.1", "folder": "from-redgres", "user": OTHER, "sign_in": "key", "host_key": ""}
    choice = {"place": place, "file_password": password, "keep_days": 7, "after_own": True}

    def test(want):
        status, data, _ = call("POST", "/backups/copies/test", choice)
        fields = (data.get("error") or {}).get("fields") or {}
        ok("the test of the place says %s" % want, fields.get("place") == want, why(status, data))
        return fields

    test("address_refused")
    with open("/etc/redgres/copies/allowed-addresses", "w") as f:
        f.write("127.0.0.1 # the other server of this test\n")
    shown = test("host_key_new")
    known = run(["sh", "-c", "for one in /etc/ssh/ssh_host_*_key.pub; do ssh-keygen -lf $one; done"])
    ok("it shows the key that this server has", shown.get("fingerprint", "none") in known, shown.get("fingerprint"))
    place["host_key"] = shown.get("host_key", "")
    test("key_refused")
    know(data["key"])
    status, data, _ = call("PUT", "/backups/copies", {**choice, "owner_password": "not the password"})
    ok("the first time the console checks the password", status == 403, why(status, data))
    status, data, _ = call("PUT", "/backups/copies", {**choice, "owner_password": owner()})
    if not ok("copies are on", status == 200 and data["copies"]["on"], why(status, data)):
        return
    copied()
    status, data, _ = call("PUT", "/backups/copies", {**choice, "keep_days": 0, "owner_password": "not the password"})
    ok("a wrong password changes nothing", status == 403 and backups()["copies"]["keep_days"] == 7, why(status, data))
    seen = run(["sh", "-c", "cat /var/lib/redgres-backup/copies.json; journalctl --namespace=+redgres --no-pager -o cat -u redgres-copies.service"])
    ok("no password of the copies in the record or the journal", password not in seen and owner() not in seen)
    ok("the settings are for root alone", run(["stat", "-c", "%U %a", "/etc/redgres/copies", "/etc/redgres/copies/settings.json"]).split("\n") == ["root 700", "root 600"])


def copied():
    """The newest backup is at the other place, or on its way."""
    newest, start, now = backups()["backups"][0]["id"], time.time(), {}
    while time.time() - start < 300:
        now = backups()["copies"]
        if (now["good"] or {}).get("backup_id") == newest:
            break
        time.sleep(0.5)
    good = now["good"] or {}
    path = "/home/%s/from-redgres/%s" % (OTHER, good.get("name"))
    ok("the newest backup is at the other server, %d s" % (time.time() - start), good.get("backup_id") == newest and os.path.getsize(path) == good["bytes"], now["last"])


def fetch(path):
    """A new server brings the newest copy back, with a new key. Nobody has signed in there yet."""
    pid, terminal = pty.fork()
    if pid == 0:
        os.execv("/opt/redgres/current/redgres", ["redgres", "backup", "fetch", "--to", path])
    answers = [("Which one? [1] ", "2"), ("backup.example.com:23: ", "127.0.0.1"), ("User: ", OTHER), ("Folder, or nothing: ", "from-redgres"), ("sign in with a key: ", ""),
               ("when it is there. ", ""), ("Is it the right one? [y/N] ", "y"), ("Which one? [1] ", "")]
    text, start = "", time.time()
    while time.time() - start < 300:
        try:
            more = os.read(terminal, 4096)
        except OSError:
            break
        if not more:
            break
        text += more.decode(errors="replace")
        for i, (question, answer) in enumerate(answers):
            if text.endswith(question):
                if "when it is there" in question:
                    know(re.search(r"^(ssh-ed25519 \S+ redgres)\r?$", text, re.M).group(1))
                os.write(terminal, (answer + "\n").encode())
                text, answers = "", answers[i + 1:]
                break
    code = os.waitstatus_to_exitcode(os.waitpid(pid, 0)[1])
    ok("the copy is back, %d s" % (time.time() - start), code == 0 and os.path.getsize(path) > 0, (code, text[-300:]))


def logs():
    must = {"redgres", "backup", "terminal", "postgres", "pgbouncer", "redis", "pgadmin", "redisinsight", "system", "kernel", "sign-ins", "packages", "docker"}
    status, data, _ = call("GET", "/logs")
    sources = {s["id"]: s["available"] for s in data.get("sources", [])}
    ok("16 logs", len(sources) == 16, sources)
    bad, lines = [], {}
    for name in sorted(must | set(sources)):
        status, data, _ = call("GET", "/logs/%s?limit=20" % name)
        lines[name] = len(data.get("entries") or [])
        if status != 200 or (name in must and not (sources.get(name) and lines[name])):
            bad.append((name, status, sources.get(name), lines[name]))
    ok("every log can be read", not bad, bad)
    note("without lines: " + (", ".join(n for n in lines if not lines[n]) or "none"))


# --- extensions of PostgreSQL ---

def listed():
    status, data, _ = call("GET", "/postgres/extensions")
    if status != 200:
        ok("the page Extensions", False, why(status, data))
        sys.exit(1)
    return data


def extension(name):
    return next(e for e in listed()["extensions"] if e["name"] == name)


def shop(sql):
    return psql(saved()["urls"]["direct"], sql)


def maps(sql):
    return psql(saved()["maps"]["url"], sql)


def started():
    return shop("select pg_postmaster_start_time()")


def where(name):
    """The project databases that an extension is on in."""
    return [d["name"] for d in extension(name)["databases"]]


def by_admin(database, sql):
    return run(["runuser", "-u", "postgres", "--", "psql", "-XAtq", "-d", database, "-c", sql])


def versions_in(name):
    """Which version of an extension each project database has."""
    return {d["name"]: d["version"] for d in extension(name)["databases"]}


def almalinux9():
    system = dict(line.split("=", 1) for line in read("/etc/os-release").splitlines() if "=" in line)
    return system["ID"].strip('"') == "almalinux" and system["VERSION_ID"].strip('"').startswith("9.")


def turn(way, name, database):
    return act("extension-" + way, {"extension": name, "database": database, "owner_password": owner()}, 300)


def install(name):
    """Installs the packages of one extension as the page does: the list of the last look, and no other."""
    look = act("check")
    e = extension(name)
    if e["installed"]:
        note(name + " is installed already")
        return True
    if e["why"] == "update":
        # An image that is some weeks old: something here has to be updated first, and the
        # page sends the owner to the updates for that.
        note(name + " needs the updates of this server first")
        done = act("update", {"plan": care()["state"]["plan"], "scope": "all", "databases": True, "owner_password": owner()})
        look, e = act("check"), extension(name)
        ok("the updates that %s needs" % name, done["failed"] == "" and e["why"] == "", (done["failed"], e["why"]))
        save({**saved(), "updated": True})
    package = e.get("package") or {}
    if not ok("the look says what %s brings" % name, look["failed"] == "" and package.get("plan"), (look["failed"], e.get("why"))):
        return False
    note("%s %s: %d packages, %d MB to download" % (package["name"], package["version"], package["count"], package["bytes"] >> 20))
    body = {"extension": name, "owner_password": owner()}
    status, data, _ = call("POST", "/server/care/extension-install", {**body, "plan": "0" * 32})
    ok("another list than the one shown installs nothing", status == 409 and not extension(name)["installed"], why(status, data))
    before = started()
    r = act("extension-install", {**body, "plan": package["plan"]})
    good = ok("install %s: %s packages, %d s" % (name, r.get("updated"), r.get("took", 0)),
              r["failed"] == "" and r.get("updated") == package["count"] and extension(name)["installed"], (r["failed"], r.get("updated")))
    ok("its progress was counted to the end", r.get("total") == 2 * package["count"] and r.get("done") == r.get("total"), (r.get("done"), r.get("total")))
    ok("PostgreSQL kept running", started() == before, "it restarted")
    return good


def bring_up(name, databases, version):
    return act("extension-update", {"extension": name, "version": version, "targets": databases, "owner_password": owner()}, 300)


def older():
    """Databases that still have the version from before an update of a package. The installer
    brings the newest, so the administrator makes the older ones here, from the scripts that
    the packages of PostgreSQL still have. One database was made by hand, with a name that the
    console gives none."""
    hand = "my-shop 2"
    by_admin("postgres", 'create database "%s" owner %s' % (hand, ROLE))
    for database in (DB, MAPS, hand):
        by_admin(database, "create extension citext version '1.4' schema public")
    shop("create table people (mail citext); insert into people values ('Ada@example.org')")
    now, before = extension("citext")["version"], started()
    ok("the page shows which databases have an older version", versions_in("citext") == {DB: "1.4", MAPS: "1.4", hand: "1.4"} and now != "1.4", (versions_in("citext"), now))
    body = {"extension": "citext", "version": now, "targets": [DB, MAPS, hand], "owner_password": owner()}
    status, data, _ = call("POST", "/server/care/extension-update", {**body, "version": "1.4"})
    ok("another version than the one that PostgreSQL offers is refused", status == 409, why(status, data))
    status, data, _ = call("POST", "/server/care/extension-update", {**body, "targets": [DB, "postgres"]})
    ok("the database of the administrator is refused there too", status == 403 and set(versions_in("citext").values()) == {"1.4"}, why(status, data))
    r = bring_up("citext", [DB, MAPS, hand], now)
    found = shop("select count(*) from people where mail = 'ada@EXAMPLE.org'")
    ok("update one from 1.4 to %s in three databases" % now, r["failed"] == "" and r.get("done") == 3 and versions_in("citext") == {DB: now, MAPS: now, hand: now} and found == "1",
       (r["failed"], r.get("refused"), versions_in("citext"), found))
    ok("PostgreSQL kept running for that", started() == before, "it restarted")
    shop("drop table people")
    off = [turn("off", "citext", database)["failed"] for database in (DB, MAPS, hand)]
    ok("and it can be turned off as before", off == ["", "", ""] and not where("citext"), off)
    by_admin("postgres", 'drop database "%s" with (force)' % hand)

    # The script of this one makes its view anew, so a view of the project over it is in the way.
    turn("off", "pg_stat_statements", DB)
    by_admin(DB, "create extension pg_stat_statements version '1.10' schema public")
    shop("create view slow as select query from pg_stat_statements")
    now = extension("pg_stat_statements")["version"]
    r = bring_up("pg_stat_statements", [DB], now)
    ok("an update that would break a view changes nothing", r["failed"] == "still_used" and versions_in("pg_stat_statements") == {DB: "1.10"} and shop("select count(*) >= 0 from slow") == "t",
       (r["failed"], versions_in("pg_stat_statements")))
    shop("drop view slow")
    r = bring_up("pg_stat_statements", [DB], now)
    out = by_admin(DB, "select n.nspname from pg_extension e join pg_namespace n on n.oid = e.extnamespace where e.extname = 'pg_stat_statements'")
    ok("without the view it works, and it stands where it was", r["failed"] == "" and versions_in("pg_stat_statements") == {DB: now} and out == "public", (r["failed"], out))


def extensions():
    """What the page Extensions does: one that comes with PostgreSQL, two from packages, one that
    PostgreSQL loads at its start, and what it refuses. The second database keeps the ones from
    packages, so that the move to a new server shows what happens without them."""
    page = listed()
    ok("the page lists what this PostgreSQL can be extended with",
       page["available"] and page["postgres"] and page["major"] in (17, 18, 19) and len(page["extensions"]) == 27,
       {k: page.get(k) for k in ("available", "reason", "postgres", "major")})
    status, data, _ = call("POST", "/postgres/databases", {"database": MAPS, "owner": MAPS_ROLE})
    if not ok("a second project database", status == 201, why(status, data)):
        return
    save({**saved(), "maps": {"url": data["credential"]["urls"]["direct"], "password": data["credential"]["password"]}})

    body = {"extension": "pg_trgm", "database": DB, "owner_password": owner()}
    status, data, _ = call("POST", "/server/care/extension-on", {**body, "owner_password": "not the password"})
    ok("a wrong password turns nothing on", status == 403 and DB not in where("pg_trgm"), why(status, data))
    status, data, _ = call("POST", "/server/care/extension-on", {**body, "database": "postgres"})
    ok("the database of the administrator is refused", status == 403, why(status, data))
    status, data, _ = call("POST", "/server/care/extension-on", {**body, "extension": "dblink"})
    ok("an extension that is not on the list is refused", status == 400, why(status, data))
    r = turn("on", "pg_trgm", DB)
    out = shop("select similarity('redgres', 'redgre') > 0.5")
    ok("turn on pg_trgm, which comes with PostgreSQL", r["failed"] == "" and out == "t" and DB in where("pg_trgm"), (r["failed"], out))
    r, off = turn("on", "citext", DB), turn("off", "citext", DB)
    ok("turn one on and off again", r["failed"] == "" and off["failed"] == "" and DB not in where("citext"), (r["failed"], off["failed"]))

    if install("vector"):
        r = turn("on", "vector", MAPS)
        out = maps("create table places (id int primary key, spot vector(3)); insert into places values (1, '[1,1,1]'), (2, '[9,9,9]'); "
                   "create index on places using hnsw (spot vector_l2_ops)")
        ok("turn on pgvector, and the project uses it", r["failed"] == "" and out == "" and maps(NEAR) == "2", (r["failed"], out))
        out = maps("select extowner::regrole::text || ' ' || extnamespace::regnamespace::text from pg_extension where extname = 'vector'")
        ok("it belongs to the administrator of PostgreSQL and stands in public", out == "postgres public", out)
        maps("drop extension vector cascade")
        ok("the project cannot remove it", maps(NEAR) == "2", maps(NEAR))
        r = turn("off", "vector", MAPS)
        ok("turning it off while a column uses it is refused, and nothing changes", r["failed"] == "in_use" and maps(NEAR) == "2", r["failed"])
        # A function of the project in public: PostGIS, which cannot be moved, is refused there,
        # and pgvector is made beside that schema and moved in.
        shop("create function public.mine() returns int language sql as 'select 1'")
        r, off = turn("on", "vector", DB), turn("off", "vector", DB)
        ok("pgvector in a database that has functions of its own, and off again", r["failed"] == "" and off["failed"] == "", (r["failed"], off["failed"]))

    if almalinux9():
        act("check")
        e = extension("postgis")
        ok("PostGIS, which the sources of this system do not offer, is shown as that", not e["installed"] and e["why"] == "sources", (e["installed"], e["why"]))
    elif install("postgis"):
        r = turn("on", "postgis", DB)
        ok("PostGIS is refused where the project has functions of its own in public", r["failed"] == "own_functions", r["failed"])
        r = turn("on", "postgis", MAPS)
        out = maps("alter table places add place geometry(Point, 4326); update places set place = ST_SetSRID(ST_MakePoint(id, id), 4326); "
                   "select round(ST_Distance(a.place::geography, b.place::geography) / 1000) from places a, places b where a.id = 1 and b.id = 2")
        if ok("turn on PostGIS, and the project uses it", r["failed"] == "" and out == "157", (r["failed"], out)):
            save({**saved(), "maps": {**saved()["maps"], "postgis": True}})

    activity("off")
    before = started()
    r = turn("on", "pg_stat_statements", DB)
    ok("one that PostgreSQL has not loaded yet is not turned on", r["failed"] == "not_loaded", r["failed"])
    status, data, _ = call("POST", "/server/care/extension-load", {"extension": "pg_stat_statements", "owner_password": "not the password"})
    ok("a wrong password restarts nothing", status == 403 and started() == before, why(status, data))
    r = act("extension-load", {"extension": "pg_stat_statements", "owner_password": owner()}, 300)
    ok("PostgreSQL restarts and loads pg_stat_statements, %d s" % r.get("took", 0),
       r["failed"] == "" and started() != before and extension("pg_stat_statements")["loaded"], r["failed"])
    r = turn("on", "pg_stat_statements", DB)
    out = shop("select count(*) > 0 from pg_stat_statements")
    ok("and the project reads its numbers", r["failed"] == "" and out == "t", (r["failed"], out))
    activity("on")

    older()

    # The console asks the databases again after some seconds, or after an action of its own.
    out, others, end = by_admin(MAPS, "create extension pageinspect"), None, time.monotonic() + 30
    while others != ["pageinspect"] and time.monotonic() < end:
        time.sleep(1)
        others = next((d["others"] for d in listed()["databases"] if d["name"] == MAPS), None)
    ok("one that the administrator added by hand is shown, and not offered", out == "" and others == ["pageinspect"], (out, others))


def activity(counters):
    """The page Activity, with a query of the project that takes long and one of an administrator."""
    if call("GET", "/postgres/activity")[0] == 404:
        note("this release has no page Activity")
        return
    slow = "select pg_sleep(60), 'canary-of-the-website'"
    theirs = subprocess.Popen(["sh", "-c", 'exec psql -w -XAtq "$TARGET" -c "$SQL"'], stdout=subprocess.DEVNULL, stderr=subprocess.PIPE, text=True,
                              env={**os.environ, "TARGET": saved()["urls"]["direct"], "SQL": slow, "PGCONNECT_TIMEOUT": "10"})
    root = subprocess.Popen(["runuser", "-u", "postgres", "--", "psql", "-XAtq", "-d", "postgres", "-c", slow], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    time.sleep(3)
    status, page, _ = call("GET", "/postgres/activity")
    sessions = {s["user"]: s for s in page.get("sessions", []) if "pg_sleep" in s["query"]}
    mine, admin = sessions.get(ROLE, {}), sessions.get("postgres", {})
    ok("the page Activity sees the sessions of all roles", status == 200 and page["sees_all"] and page["connections"]["used"] > 1 and mine.get("may_end") is True,
       (status, page.get("sees_all"), list(sessions)))
    ok("the text in quotes of a query stays in PostgreSQL", "canary" not in json.dumps(page) and mine.get("query") == "select pg_sleep(60), '\u2026'", mine.get("query"))
    status, data, _ = call("POST", "/postgres/activity/end", {"id": admin.get("id", "")})
    ok("a connection of an administrator is not ended", admin.get("who") == "administrator" and status == 403, why(status, data))
    status, data, _ = call("POST", "/postgres/activity/cancel", {"id": mine.get("id", "")})
    said = theirs.communicate(timeout=20)[1] if status == 200 else ""
    ok("a query of the project is canceled", status == 200 and data["stopped"] and "cancel" in said, why(status, data))
    status, data, _ = call("POST", "/postgres/activity/cancel", {"id": mine.get("id", "")})
    ok("and not a second time", status == 409, why(status, data))
    for left in (theirs, root):
        left.kill()
        left.wait()
    run(["runuser", "-u", "postgres", "--", "psql", "-XAtq", "-d", "postgres", "-c",
         "select pg_cancel_backend(pid) from pg_stat_activity where usename = 'postgres' and query like '%canary-of-the-website%' and pid <> pg_backend_pid()"])
    status, page, _ = call("GET", "/postgres/activity/queries")
    ok("the slowest queries are " + counters, status == 200 and page["state"] == counters, (status, page.get("state")))
    status, page, _ = call("GET", "/postgres/activity/tables")
    ok("the largest tables have the one of the project", status == 200 and page["unknown"] == [] and any(t["database"] == DB and t["name"] == "items" for t in page["tables"]), status)


def extended(restore=""):
    """What the extensions made is there and works. With "restore": the database with the ones
    from packages comes back from the newest backup, in place of itself."""
    if "maps" not in saved():
        ok("the second database was made", False, "the step extensions did not come that far")
        return
    if restore:
        # The backup of the restores before this has the database too, and the console makes
        # none within ten minutes of another.
        maps("delete from places")
        job("bring the database with pgvector back", "restore", "restore",
            {"backup_id": backups()["backups"][0]["id"], "way": "replace", "what": "database", "database": MAPS, "owner_password": owner()})
        for k in backups()["kept"]:
            job("delete what was kept of " + (k["of"] or "Redis"), "restore", "kept/%s/delete" % k["id"], {"name_confirmation": k["name"] or "redis", "owner_password": owner()})
    ok("pgvector finds the nearest row", maps(NEAR) == "2", maps(NEAR))
    if "place" in maps("select string_agg(attname, ' ') from pg_attribute where attrelid = 'places'::regclass and attnum > 0"):
        out = maps("select round(ST_Distance(a.place::geography, b.place::geography) / 1000) from places a, places b where a.id = 1 and b.id = 2")
        ok("PostGIS measures the way between them", out == "157", out)
    out = shop("select similarity('redgres', 'redgre') > 0.5")
    ok("pg_trgm compares words", out == "t", out)
    on = lambda: {e["name"]: {d["name"]: d["version"] for d in e["databases"]} for e in listed()["extensions"] if e["databases"]}
    ok("the page shows where each is on, and with which version", soon(lambda: all(on().get(e, {}).get(d) for e, d in (("vector", MAPS), ("pg_trgm", DB), ("pg_stat_statements", DB)))), on())


def from_packages():
    """The extensions of the second database that a new server has no files of."""
    return ["vector"] + (["postgis"] if "maps" in saved() and saved()["maps"].get("postgis") else [])


def named():
    """What the restore on the new server said, before and after: every extension that is missing,
    and one command with all their packages. Reads last.log, and needs no session."""
    lines = read(HERE + "/last.log").splitlines()
    said, wanted = " ".join(" ".join(lines).split()), from_packages()
    for when, words in (("before it begins", "cannot come back yet"), ("at its end", "did not come back")):
        found = re.search(r"\b%s %s: it needs the extensions? ([^.:!]+)\." % (MAPS, words), said)
        names = re.split(r", | and ", found[1]) if found else []
        ok("the command names all missing extensions " + when, sorted(names) == sorted(wanted), names)
    commands = [line.split("sudo ", 1)[1].split() for line in lines if re.search(r"\bsudo (apt-get|dnf) (\S+ )?install ", line)]
    packages = commands[0][commands[0].index("install") + 1:] if commands else []
    # On Ubuntu and Debian PostGIS is two packages.
    kinds = {next((name for name in wanted if name in package), package) for package in packages}
    ok("one command installs all their packages, each named once", len(commands) == 1 and kinds == set(wanted) and len(packages) == len(set(packages)), commands)
    ok("and it names no package source, because none of them needs another one", bool(commands) and not any("repo" in word for word in commands[0]), commands)
    if almalinux9():
        # The old server could not install PostGIS, so no restore asks for it here. The tests of the
        # program have the command that it would show, and dnf says whether that one can work.
        major = packages[0].rpartition("_")[2] if packages else ""
        out = run(["dnf", "--assumeno", "--enablerepo=crb", "install", "postgis37_" + major], LC_ALL="C")
        ok("with CRB dnf finds all that PostGIS needs here", "Operation aborted" in out, out[-300:])


def packages():
    """On the new server: the packages that the database of the old one needs, through the page."""
    for name in from_packages():
        install(name)


# --- updates, memory, restart ---

def care():
    """Asks until the console answers: some actions restart it."""
    for _ in range(90):
        try:
            status, data, _ = call("GET", "/server/care")
            if status == 200:
                return data
            if status == 401:
                sign_in()
        except OSError:
            pass
        time.sleep(1)
    ok("the console answers", False, "no answer for 90 s")
    sys.exit(1)


def act(what, body=None, limit=1200):
    status, data, _ = call("POST", "/server/care/" + what, body)
    if status != 202:
        return {"failed": why(status, data)}
    start = time.time()
    while time.time() - start < limit:
        time.sleep(1)
        r = care().get("run") or {}
        if r.get("id") == data["id"] and not r["running"] and not r["waiting"]:
            r["took"] = time.time() - start
            return r
    return {"failed": "no end after %d s" % limit}


def waiting():
    """After an update: the page says that settings of PostgreSQL wait, and restarts it."""
    r = act("check")
    ok("the page says that settings of PostgreSQL wait for a restart", r["failed"] == "" and care()["state"].get("settings_wait") is True, r["failed"])
    before = started()
    r = act("restart", {"service": "postgresql", "owner_password": owner()})
    ok("restart PostgreSQL from the page, %d s" % r.get("took", 0), r["failed"] == "" and started() != before, r["failed"])
    r = act("check")
    ok("and nothing waits any more", r["failed"] == "" and "settings_wait" not in care()["state"], r["failed"])


def reaches():
    status, data, _ = call("GET", "/postgres/databases")
    ok("the console shows the databases", status == 200, why(status, data))


def versions():
    if os.path.exists("/usr/bin/rpm"):
        out = run(["rpm", "-qa", "--qf", r"%{NAME} %|EPOCH?{%{EPOCH}:}|%{VERSION}-%{RELEASE}\n"])
    else:
        out = run(["dpkg-query", "-W", "-f", r"${Package} ${Version}\n"])
    found = {}
    for line in out.splitlines():
        name, version = line.split(" ", 1)
        found.setdefault(name, set()).add(version)
    return found


def as_1_6_0():
    """Debian 13 and Ubuntu 26.04: puts the postgresql-common of the system back, as 1.6.0 left it.
    Servers of that time get the right one through these updates. And without it there may be
    nothing to update, when the image of the system is from today."""
    here, offered = versions(), [line.split("|") for line in run(["apt-cache", "madison", "postgresql-common"]).splitlines()]
    old = next((f[1].strip() for f in offered if len(f) == 3 and "apt.postgresql.org" not in f[2]), "")
    names = ["postgresql-common", "postgresql-client-common"]
    if old and re.search("^Depends:.* postgresql-common-dev ", run(["apt-cache", "show", "postgresql-common=" + old]), re.M):
        names.append("postgresql-common-dev")
    command = ["apt-get", "-o", "DPkg::Lock::Timeout=60", "-o", "Dpkg::Options::=--force-confold", "-y", "--allow-downgrades",
               "--no-install-recommends", "install"] + [name + "=" + old for name in names]
    plan = run(command + ["-s"], LC_ALL="C")
    # On the other systems PostgreSQL needs a newer one, and would go.
    if not old or "\nInst postgresql-common " not in plan or "\nRemv " in plan:
        note("the postgresql-common of this system cannot take the place of the newer one: " + " ".join(plan.split())[-200:])
        return
    marked = run(["apt-mark", "showauto"]).split()
    by_itself = [name for name in names if name in marked or name not in here]
    out = run(command, LC_ALL="C", DEBIAN_FRONTEND="noninteractive", NEEDRESTART_SUSPEND="1")
    if by_itself:
        run(["apt-mark", "auto"] + by_itself)
    now = versions()
    ok("the postgresql-common that 1.6.0 left here", all(now.get(name) == {old} for name in names), out[-400:])


def updates():
    if os.path.exists("/usr/bin/apt-get"):
        as_1_6_0()
    r = act("check")
    if not ok("look for updates", r["failed"] == "", r["failed"]):
        return
    state = care()["state"]
    note("%d updates, %d of them for security; restart needed: %s; Redgres: %s" % (state["package_count"], state["security_count"], state["reboot_needed"], state["release"]))
    note(" ".join(p["name"] + ("" if p.get("from") else " (new)") for p in state["packages"])[:2000])
    status, data, _ = call("POST", "/server/care/update", {"plan": state["plan"], "scope": "all", "databases": False, "owner_password": "not the password"})
    ok("a wrong password updates nothing", status == 403, why(status, data))
    wanted = [p for p in state["packages"] if not p.get("restarts")]
    if not wanted and saved().get("updated"):
        note("an extension needed these updates before")
        return
    if not state["packages"]:
        # An image from today has everything already. Then the system has to say so, too.
        if os.path.exists("/usr/bin/apt-get"):
            waits = re.findall("^Inst .*", run(["apt-get", "-s", "--with-new-pkgs", "upgrade"], LC_ALL="C"), re.M)
        else:
            waits = run(["dnf", "-q", "check-update"], LC_ALL="C").splitlines()
        ok("nothing waits, and the system says so, too", not waits, waits[:10])
        return
    if not ok("there is something to update", wanted, "nothing"):
        return
    before = started()
    r = act("update", {"plan": state["plan"], "scope": "all", "databases": False, "owner_password": owner()})
    ok("install %s updates, %d s" % (r.get("updated"), r.get("took", 0)), r["failed"] == "" and r["updated"] > 0, r["failed"])
    now = versions()
    wrong = [p["name"] for p in wanted if p["to"] not in now.get(p["name"].split(":")[0], ()) and "0:" + p["to"] not in now.get(p["name"], ())]
    ok("each has the version that was shown", not wrong, wrong[:10])
    ok("PostgreSQL kept running", started() == before, "it restarted")
    state = care()["state"]
    note("%d updates left; restart needed: %s %s" % (state["package_count"], state["reboot_needed"], " ".join(state["reboot_for"] or [])[:200]))


def memory():
    r = act("clean", {"plan": care()["state"]["plan"], "parts": ["memory"], "owner_password": owner()})
    ok("free the memory, %d MB" % ((r.get("freed_memory") or 0) >> 20), r["failed"] == "" and r["freed_memory"] > 0, r["failed"])


def reboot():
    up = lambda: float(read("/proc/uptime").split()[0])
    if up() < 570:
        r = act("reboot", {"owner_password": owner()})
        ok("a restart within ten minutes after the last one is refused", r["failed"] == "too_soon", r["failed"])
        note("waiting until this machine is ten minutes up")
        time.sleep(max(0, 602 - up()))
        sign_in()
    status, data, _ = call("POST", "/server/care/reboot", {"owner_password": owner()})
    ok("the console takes the restart of the server", status == 202, why(status, data))


def account():
    """Creates the owner as the page behind the link does. The secret of the link is on standard input."""
    token, password = sys.stdin.read().strip(), base64.urlsafe_b64encode(os.urandom(24)).decode()
    status, data, _ = call("POST", "/setup/check", {"token": token})
    ok("the link for the account works", status == 204, why(status, data))
    status, data, _ = call("POST", "/setup", {"token": token, "username": "admin", "password": password})
    if not ok("the account is created with the link", status == 200, why(status, data)):
        sys.exit(1)
    with open(os.open(HERE + "/owner.pass", os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600), "w") as f:
        f.write(password + "\n")
    status, data, _ = call("POST", "/setup/check", {"token": token})
    ok("it works only once", status == 403, why(status, data))


def rebooted():
    r = care().get("run") or {}
    ok("the console says that the restart worked", r.get("action") == "reboot" and not r.get("failed") and not r.get("running"), {k: r.get(k) for k in ("action", "failed", "running", "waiting")})


def hide():
    """Takes what is secret out of the lines it reads, before they go into a public log."""
    secrets = []
    for path in (HERE + "/owner.pass", HERE + "/file.pass", HERE + "/copies.pass", "/etc/redgres/postgres.pass", "/etc/redgres/redis.pass", "/etc/redgres/pgadmin/pgadmin.gate"):
        if os.path.exists(path):
            secrets.append(read(path))
    if os.path.exists(SAVED):
        secrets += [saved()["password"], saved()["redis"]["password"], (saved().get("maps") or {}).get("password")]
    for line in sys.stdin:
        for secret in filter(None, secrets):
            line = line.replace(secret, "[hidden]")
        line = re.sub(r"://[^/\s@]*@", "://[hidden]@", line)
        line = re.sub(r"/setup#\S*", "/setup#[hidden]", line)
        print("       | " + ("[a line about a password]" if re.search("owner login|password( *[:=]|  )", line, re.I) else line.rstrip()[:300]))


if __name__ == "__main__":
    command, rest = sys.argv[1], sys.argv[2:]
    if command == "hide":
        hide()
        sys.exit()
    if command == "account":
        account()
        sys.exit()
    if command == "named":
        named()
        sys.exit()
    if command == "fetch":
        fetch(rest[0])
        sys.exit()
    if command == "url":
        print(saved()["urls"][rest[0]])
        sys.exit()
    sign_in()
    if command == "open":
        access(True, {"open": True, "address": rest[0], "sources": rest[1:], "owner_password": owner()})
    elif command == "close":
        access(False, {"open": False})
    elif command == "redis":
        redis_url(rest[0])
    elif command == "download":
        download(rest[0])
    elif command == "extended":
        extended(*rest)
    elif command == "activity":
        activity(*rest)
    else:
        {"seed": seed, "data": data, "by-hand": by_hand, "terminal": terminal, "twostep": twostep, "alerts": alerts, "calm": calm, "extensions": extensions,
         "packages": packages, "backup": backup, "without": without, "restores": restores, "schedule": schedule, "copies": copies, "copied": copied, "logs": logs,
         "updates": updates, "memory": memory, "reboot": reboot, "rebooted": rebooted, "pgadmin": pgadmin, "waiting": waiting, "reaches": reaches}[command]()
