#!/usr/bin/env python3
"""The owner at the console of this virtual machine, over its API. Called by run.sh, as root.

usage: console.py account | seed | data | redis present|missing | url direct|pooled | open ADDRESS SOURCE | close | terminal |
                  extensions | extended [restore] | packages | backup | restores | schedule | download FILE |
                  copies | copied | fetch FILE | logs | updates | memory | reboot | rebooted | hide

Prints one line "ok ..." or "not ok ..." for each check. The logs of the workflow are public,
so an answer of the API is never printed: only its status and the code of its error.
"""
import base64, http.client, json, os, pty, re, socket, subprocess, sys, time, urllib.parse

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


# --- backup and logs ---

def backup():
    start = time.time()
    subprocess.run(["systemctl", "start", "redgres-backup.service"], capture_output=True)
    status, data, _ = call("GET", "/backup")
    got = [(data.get(k) or {}).get("outcome") for k in ("last_run", "last_restore_test")]
    ok("a backup and its restore test, %d s" % (time.time() - start), got == ["succeeded", "succeeded"], (status, got))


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
    status, data, _ = choose(**{k: before[k] for k in ("enabled", "days", "time")}, keep_days=7)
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

    system = dict(line.split("=", 1) for line in read("/etc/os-release").splitlines() if "=" in line)
    if system["ID"].strip('"') == "almalinux" and system["VERSION_ID"].strip('"').startswith("9"):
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

    out = run(["runuser", "-u", "postgres", "--", "psql", "-XAtq", "-d", MAPS, "-c", "create extension pageinspect"])
    page = listed()
    others = next((d["others"] for d in page["databases"] if d["name"] == MAPS), None)
    ok("one that the administrator added by hand is shown, and not offered", out == "" and others == ["pageinspect"], (out, others))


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
    # The console keeps a look into PostgreSQL for two seconds, and the restore from the
    # command line, which it knows nothing of, can take less.
    time.sleep(2.5)
    on = {e["name"]: {d["name"]: d["version"] for d in e["databases"]} for e in listed()["extensions"]}
    ok("the page shows where each is on, and with which version", all(on[e].get(d) for e, d in (("vector", MAPS), ("pg_trgm", DB), ("pg_stat_statements", DB))), {k: v for k, v in on.items() if v})


def packages():
    """On the new server: the packages that the database of the old one needs, through the page."""
    wanted = ["vector"] + (["postgis"] if "maps" in saved() and saved()["maps"].get("postgis") else [])
    for name in wanted:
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


def updates():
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
    if not ok("there is something to update", wanted, "nothing"):
        return
    r = act("update", {"plan": state["plan"], "scope": "all", "databases": False, "owner_password": owner()})
    ok("install %s updates, %d s" % (r.get("updated"), r.get("took", 0)), r["failed"] == "" and r["updated"] > 0, r["failed"])
    now = versions()
    wrong = [p["name"] for p in wanted if p["to"] not in now.get(p["name"].split(":")[0], ()) and "0:" + p["to"] not in now.get(p["name"], ())]
    ok("each has the version that was shown", not wrong, wrong[:10])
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
    for path in (HERE + "/owner.pass", HERE + "/file.pass", HERE + "/copies.pass", "/etc/redgres/postgres.pass", "/etc/redgres/redis.pass"):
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


command, rest = sys.argv[1], sys.argv[2:]
if command == "hide":
    hide()
    sys.exit()
if command == "account":
    account()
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
else:
    {"seed": seed, "data": data, "terminal": terminal, "extensions": extensions, "packages": packages, "backup": backup, "restores": restores,
     "schedule": schedule, "copies": copies, "copied": copied, "logs": logs, "updates": updates, "memory": memory, "reboot": reboot, "rebooted": rebooted}[command]()
