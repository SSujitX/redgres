#!/usr/bin/env python3
"""What the owner deletes, and that nothing else goes with it: the steps of cycle-deletions.sh, as root.

usage: deletions.py database | table | rows | redis-user | extension | logs-before | logs | control-state | file | files | copies

The commands of the documentation are taken out of the files that show them, so what runs here is
what an owner types. Only the words in capitals are replaced, as the text beside them says.
Prints one line "ok ..." or "not ok ..." for each check, and never an answer of the API (see console.py).
"""
import base64, fcntl, hashlib, http.client, json, os, pty, re, select, struct, subprocess, sys, termios, time
import console as c
import data as d

ok, note, call, why, owner = c.ok, c.note, c.call, c.why, c.owner
HERE, CLONE = c.HERE, "/root/redgres"
ALMALINUX = os.path.exists("/usr/bin/rpm")
WRONG = "not the password"


def guarded(name, method, path, body):
    """A wrong password is refused for it."""
    d.refused("%s: a wrong password is refused" % name, method, path, {**body, "owner_password": WRONG}, 403, "reauth_required")


class Others:
    """The other databases, template1 and Redis, before something is deleted, and that they are the same after it."""

    def __init__(self, *but):
        self.names = [n for n in d.projects() if n not in but] + ["template1", "postgres"]
        self.dumps, self.keys, self.users = {n: d.dump_sum(n) for n in self.names}, d.keys_sum(), d.users_sum()

    def same(self, what, keys_but=()):
        d.untouched(self.names, self.dumps, what)
        now, users = d.keys_sum(), d.users_sum()
        left = {k: v for k, v in self.keys.items() if k not in keys_but}
        ok("%s: the other keys of Redis are the same, by their checksum" % what, now == left, d.differs(sorted(left), sorted(now)) or "their values")
        left = {k: v for k, v in self.users.items() if k not in keys_but}
        ok("%s: so are its other users" % what, users == left, d.differs(sorted(left), sorted(users)) or "their rights")


# --- deletions ---

def database():
    """Deletes one project database, with the backup that the console asks for, and brings it back."""
    name, path = "forum", "/postgres/databases/forum"
    body = {"database_confirmation": name, "owner_password": owner()}
    others, had, url = Others(name), d.database_sum(name), d.made()["databases"][name]["direct"]
    ok("deleting databases is off on a new server", d.allowed("postgres_drop") is False)
    d.refused("so it is refused", "DELETE", path, body, 403, "forbidden")
    status, data, _ = call("PUT", "/settings/changes/postgres_drop", {"allowed": True, "owner_password": WRONG})
    ok("a wrong password does not turn it on", status == 403 and d.allowed("postgres_drop") is False, why(status, data))
    d.switch("postgres_drop")
    guarded("delete a database", "DELETE", path, body)
    d.refused("another name than its own is refused", "DELETE", path, {**body, "database_confirmation": "blog"}, 400, "validation_error")
    d.refused("the database of the administrator is refused", "DELETE", "/postgres/databases/postgres", {**body, "database_confirmation": "postgres"}, 404, "not_found")
    d.refused("and without a backup that the owner has, too", "DELETE", path, body, 403, "forbidden", "not_downloaded")
    ok("it is still what it was", d.database_sum(name) == had)
    c.download(HERE + "/forum.age")
    d.refused("the owner has to say that the file is there", "DELETE", path, body, 403, "forbidden", "confirm_file")
    status, data, _ = call("DELETE", path, {**body, "have_file": True})
    if not ok("then the database is deleted", status == 200, why(status, data)):
        return
    left = d.sql("select datname from pg_database where datname = 'forum' union all select rolname from pg_roles where rolname = 'forum_owner'")
    ok("the database and its user are gone from PostgreSQL", left == "", left)
    ok("so is the saved password", d.sql("select count(*) from public.project_credentials where role_name = 'forum_owner'", "database_console_vault") == "0")
    out = c.psql(url, "select 1")
    ok("nobody signs in with its address any more", "FATAL" in out, out)
    ok("the audit log says who did it", d.happened("postgres.database.drop", name))
    others.same("after the deletion of a database")
    made = c.backups()["drop_backup_id"]
    c.job("bring the deleted database back", "restore", "restore", {"backup_id": made, "what": "database", "database": name, "way": "back", "owner_password": owner()})
    now = d.database_sum(name)
    ok("it has every row, index, rule and right of before", now == had, d.differs(had["rows"] + had["shape"], now["rows"] + now["shape"]))
    others.same("after it came back")
    d.switch("postgres_drop", False)
    d.refused("turned off again, it is refused again", "DELETE", path, body, 403, "forbidden")


def rows_of(name, but=()):
    """The checksums of a database without some tables."""
    one = d.database_sum(name)
    return [r for r in one["rows"] if not any(r.startswith("public.%s " % t) for t in but)], one["shape"]


def table():
    """Empties one table with its partitions."""
    name, path = "tickets", "/postgres/databases/tickets/tables/public/%s/truncate"
    body, others = {"table_confirmation": "visits", "owner_password": owner()}, Others(name)
    parts, had = ("visits", "visits_1", "visits_2"), rows_of(name, ("visits", "visits_1", "visits_2"))
    d.refused("emptying a table is off on a new server", "POST", path % "visits", body, 403, "forbidden")
    d.switch("postgres_truncate")
    guarded("empty a table", "POST", path % "visits", body)
    d.refused("a table that another one needs is refused", "POST", path % "customers", {**body, "table_confirmation": "customers"}, 409, "conflict")
    ok("nothing was emptied yet", d.sql("select count(*) from public.visits", name) == "30000")
    status, data, _ = call("POST", path % "visits", body)
    ok("then the table is emptied", status == 200 and d.sql("select count(*) from public.visits", name) == "0", why(status, data))
    ok("all other tables of this database are the same", rows_of(name, parts) == had, d.differs(had[0] + had[1], sum(map(list, rows_of(name, parts)), [])))
    others.same("after a table was emptied")
    d.switch("postgres_truncate", False)


def rows():
    """Deletes three rows that the owner chose from a page of the table."""
    name, path = "tickets", "/postgres/databases/tickets/tables/public/orders/rows"
    others, had = Others(name), rows_of(name, ("orders",))
    left = "select count(*) || ' ' || sum(hashtextextended(t::text, 0)) from public.orders t"
    status, page, _ = call("GET", path + "?limit=50&sort=id&dir=desc")
    if not ok("a page of the table", status == 200 and len(page["refs"]) == 50, why(status, page)):
        return
    chosen = [4, 17, 33]
    ids = [page["rows"][i]["id"] for i in chosen]
    wanted = d.sql(left + " where id not in (%s)" % ", ".join(str(int(i)) for i in ids), name)
    body = {"refs": [page["refs"][i] for i in chosen], "table_confirmation": "orders", "owner_password": owner()}
    d.refused("deleting rows is off on a new server", "DELETE", path, body, 403, "forbidden")
    d.switch("postgres_row_delete")
    guarded("delete rows", "DELETE", path, body)
    ok("no row is gone yet", d.sql("select count(*) from public.orders", name) == "50000")
    status, data, _ = call("DELETE", path, body)
    ok("then exactly the three chosen rows are deleted", status == 200 and d.sql(left, name) == wanted, (why(status, data), d.sql(left, name), wanted))
    ok("every other table of this database is the same", rows_of(name, ("orders",)) == had)
    d.refused("the same request deletes nothing a second time", "DELETE", path, body, 409, "conflict")
    others.same("after rows were deleted")
    d.switch("postgres_row_delete", False)


def redis_user():
    """Deletes the keys of a Redis user and then the user. Another one has a name that begins with the same letters."""
    name, path = "forum_cache", "/redis/users/forum_cache"
    others, password = Others(), d.made()["users"][name]
    clear = {"prefix_confirmation": "forum_cache:", "owner_password": owner()}
    d.refused("deleting keys is off on a new server", "POST", path + "/keys/clear", clear, 403, "forbidden")
    d.switch("redis_key_delete")
    guarded("delete the keys of a Redis user", "POST", path + "/keys/clear", clear)
    d.refused("the keys of another user are refused", "POST", path + "/keys/clear", {**clear, "prefix_confirmation": "forum_cache2:"}, 409, "conflict")
    status, data, _ = call("POST", path + "/keys/clear", clear)
    ok("then all 3000 keys of this user are deleted", status == 200 and data["deleted"] == 3000 and data["complete"], (why(status, data), data.get("deleted")))
    body = {"username_confirmation": name, "owner_password": owner()}
    guarded("delete a Redis user", "DELETE", path, body)
    status, data, _ = call("DELETE", path, body)
    ok("the user is deleted, and Redis has written that down", status == 200 and data["acl_persisted"], why(status, data))
    try:
        d.Redis(name, password)
        ok("nobody signs in with its password any more", False, "it signed in")
    except RuntimeError as e:
        ok("nobody signs in with its password any more", "WRONGPASS" in str(e), e)
    others.same("after the deletion of a Redis user", (name,))
    d.refused("the administrator of Redis cannot be deleted", "DELETE", "/redis/users/default", {**body, "username_confirmation": "default"}, 403, "protected_resource")
    c.run(["docker", "restart", "redgres-redis"])
    for _ in range(60):
        try:
            if d.Redis().do("PING") == b"PONG":
                break
        except (OSError, RuntimeError):
            pass
        time.sleep(1)
    others.same("after a restart of Redis", (name,))
    d.switch("redis_key_delete", False)


def extension():
    """One is installed, turned on, updated and turned off in one database."""
    name = "blog"
    others, had = Others(name), d.database_sum(name)
    if c.install("vector"):
        others.same("after the packages of pgvector were installed")
        r = c.turn("on", "vector", name)
        out = d.as_owner(name, "create table places (id int, spot vector(3)); insert into places values (1, '[1,2,3]'); create index on places using hnsw (spot vector_l2_ops);")
        ok("pgvector is on in one database, and the project uses it", r["failed"] == "" and out == "", (r["failed"], out))
        others.same("after an extension was turned on")
        d.as_owner(name, "drop table places")
        ok("and off again", c.turn("off", "vector", name)["failed"] == "")
    c.by_admin(name, "create extension citext version '1.4' schema public")
    now = c.extension("citext")["version"]
    r = c.bring_up("citext", [name], now)
    ok("one of an older version is updated from 1.4 to " + now, now != "1.4" and r["failed"] == "" and c.versions_in("citext") == {name: now}, (r["failed"], c.versions_in("citext")))
    others.same("after an extension was updated")
    ok("and it is turned off", c.turn("off", "citext", name)["failed"] == "" and not c.where("citext"), c.where("citext"))
    others.same("after it was turned off")
    now = d.database_sum(name)
    ok("the database itself is what it was, too", now == had, d.differs(had["rows"] + had["shape"], now["rows"] + now["shape"]))


# --- the logs ---

JOURNALS = ("/var/log/journal", "/run/log/journal")  # AlmaLinux keeps its own in memory
SYSLOG = "/var/log/messages" if ALMALINUX else "/var/log/syslog"
SETTINGS = "/etc/systemd/journald.conf /etc/systemd/journald.conf.d /usr/lib/systemd/journald.conf.d /etc/logrotate.conf /etc/logrotate.d /etc/rsyslog.conf /etc/rsyslog.d /etc/docker /usr/lib/systemd/system/docker.service /etc/systemd/system/docker.service.d"


def settings():
    out = c.run(["sh", "-c", "for one in %s; do [ -e $one ] && find $one -type f -exec sha256sum {} + | sort -k 2; done; true" % SETTINGS])
    return {line.split(None, 1)[1]: line.split()[0] for line in out.splitlines()}


def logs_before():
    """Before Redgres is installed."""
    d.keep(HERE + "/log-settings.json", settings())
    note("%d files with settings of journald, logrotate, rsyslog and Docker" % len(settings()))


def taken():
    """In MB: the journals, the files of rsyslog, the logs of PostgreSQL and PgBouncer."""
    of = lambda where: sum(int(x) for x in c.run(["sh", "-c", "find %s -type f -printf '%%b\\n' 2>/dev/null; true" % where]).split() or ["0"]) * 512 >> 20
    system = "messages secure cron maillog" if ALMALINUX else "syslog auth.log kern.log"
    return {"journal": of(" ".join(JOURNALS)), "system": of("/var/log -maxdepth 1 \\( %s \\)" % " -o ".join("-name '%s*'" % n for n in system.split())), "database": of("/var/log/postgresql")}


def logs():
    """Fills the logs, sets a lower limit in Settings and looks what the job does with them."""
    mark = "canary-%d-" % time.time()
    was, runs = settings(), "systemctl show -p MainPID --value systemd-journald docker redgres-logs.socket; " + ("systemctl show -p MainPID --value rsyslog" if os.path.exists("/usr/sbin/rsyslogd") else "true")
    pids = c.run(["sh", "-c", runs])
    say = lambda text: subprocess.run(["systemd-cat", "-t", "shop"], input=text.encode(), check=True)
    say(mark + "first\n")
    for _ in range(4):  # what a program that goes wrong writes in a minute
        say("".join(base64.b64encode(os.urandom(30000)).decode() + "\n" for _ in range(2000)))
    d.sql("do $$ begin for i in 1..200 loop raise log '%', repeat(md5(random()::text), 32000); end loop; end $$; do $$ begin raise log '" + mark + "last'; end $$;")
    if os.path.exists(SYSLOG):
        with open(SYSLOG, "a") as f:
            for _ in range(150):
                f.write("".join("Dec 30 00:00:00 vm shop: %s\n" % base64.b64encode(os.urandom(600)).decode() for _ in range(1200)))
    say(mark + "last\n")
    time.sleep(3)
    before = taken()
    note("the logs before, in MB: %s" % before)
    status, data, _ = call("GET", "/storage")
    ok("the page says how much they take", status == 200 and data["logs"]["limit_mb"] == 1024 and data["logs"]["used"]["system_bytes"] + data["logs"]["used"]["database_bytes"] > 400 << 20, (why(status, data), data.get("logs")))
    status, data, _ = call("PUT", "/storage/logs", {"limit_mb": 256})
    ok("a lower limit needs the owner password", status == 403, why(status, data))
    status, data, _ = call("PUT", "/storage/logs", {"limit_mb": 100, "owner_password": owner()})
    ok("another number than those of the page is refused", status == 400, why(status, data))
    ended = lambda: c.run(["systemctl", "show", "-p", "ExecMainExitTimestampMonotonic", "--value", "redgres-logs-tidy.service"])
    last, start = ended(), time.time()
    status, data, _ = call("PUT", "/storage/logs", {"limit_mb": 256, "owner_password": owner()})
    ok("256 MB for all logs", status == 200 and data["limit_mb"] == 256, why(status, data))
    while time.time() - start < 300 and (ended() == last or c.run(["systemctl", "is-active", "redgres-logs-tidy.service"]) == "activating"):
        time.sleep(1)
    state = c.run(["systemctl", "show", "-p", "Result", "--value", "redgres-logs-tidy.service"])
    ok("the job began by itself and is through, %d s" % (time.time() - start), ended() != last and state == "success", state)
    after = taken()
    note("the logs after, in MB: %s" % after)
    ok("the logs of PostgreSQL keep to their quarter, 64 MB", before["database"] > 64 >= after["database"], (before, after))
    if os.path.exists(SYSLOG):
        ok("so do the files of the system", before["system"] > 64 >= after["system"], (before, after))
    # journald removes whole files only, of up to 128 MB, and the newest finished one always stays (ADR-018).
    # One in memory has a limit of its own and can be below its half of 256 MB already.
    long = before["journal"] > 128
    ok("the journals are within their share, or no more than 128 MB over it", after["journal"] < before["journal"] and after["journal"] <= 96 + 128 if long else after["journal"] <= 128, (before, after))
    own = next(one for one in (place + "/" + c.read("/etc/machine-id") for place in JOURNALS) if os.path.isdir(one))
    files = {n: os.stat("%s/%s" % (own, n)).st_blocks * 512 >> 20 for n in os.listdir(own)}
    ok("and the newest finished one is still there, or enough is in use", sum(v for n, v in files.items() if "@" not in n) >= 48 or any(n.startswith("system@") for n in files), files)
    status, data, _ = call("GET", "/storage")
    said = (data["logs"]["used"]["system_bytes"] + data["logs"]["used"]["database_bytes"]) >> 20
    ok("the page says so, too", abs(said - sum(after.values())) <= 40, (said, sum(after.values())))
    for source in ("system", "postgres"):
        status, data, _ = call("GET", "/logs/%s?q=%slast" % (source, mark))
        ok("the newest line is still there, in the log %s of the page" % source, status == 200 and any(mark + "last" in e["text"] for e in data["entries"]), why(status, data))
    if long:
        old = c.run(["sh", "-c", "journalctl --no-pager -o cat -t shop | grep -c '^%sfirst$'; true" % mark])
        ok("the oldest ones went", old == "0", old)
    now = settings()
    ok("no setting of journald, logrotate, rsyslog or Docker changed", now == was and len(was) > 0, sorted(k for k in set(now) | set(was) if now.get(k) != was.get(k)))
    first = json.loads(c.read(HERE + "/log-settings.json"))
    changed = sorted(k for k in first if now.get(k) != first[k])
    ok("and those from before the installation are as they were", first and not changed, changed)
    note("new since then: " + (" ".join(sorted(k for k in now if k not in first)) or "nothing"))
    ok("neither journald nor Docker nor rsyslog was started again", c.run(["sh", "-c", runs]) == pids)
    ok("the audit log names both numbers", d.happened("settings.storage", "logs, 1024 to 256 MB"))
    status, data, _ = call("PUT", "/storage/logs", {"limit_mb": 1024})
    ok("a higher limit needs no password", status == 200, why(status, data))


# --- the commands of the documentation ---

def guide(heading):
    """The commands below one heading of the guide, each block as it stands there."""
    text = c.read(CLONE + "/docs/BACKUP_RECOVERY.md")
    return re.findall(r"```bash\n(.*?)```", re.search(r"^### %s .*?(?=^##)" % re.escape(heading), text, re.M | re.S).group(0), re.S)


def shown(identity):
    """A command as the console shows it for the system of this server."""
    for file, begin in ([("commandsRhel.ts", '"%s": {')] if ALMALINUX else []) + [("commands.ts", 'id: "%s",')]:
        text = c.read(CLONE + "/web/src/features/docs/" + file)
        at = text.find(begin % identity)
        entry = text[at:text.index("\n  },", at)] if at >= 0 else ""
        found = re.search(r"""text:\s*(?:"((?:[^"\\]|\\.)*)"|'((?:[^'\\]|\\.)*)')""", entry, re.S)
        if found:
            said = found[1] if found[1] is not None else found[2]
            return re.sub(r"\\(.)", lambda m: {"n": "\n", "t": "\t"}.get(m[1], m[1]), said)
    raise SystemExit("the documentation has no command " + identity)


def typed(command, answers, limit=300, cwd="/root"):
    """Types a command into bash on a terminal, and one answer after the other when its question stands at the end."""
    pid, terminal = pty.fork()
    if pid == 0:
        os.chdir(cwd)
        os.execvp("bash", ["bash", "-c", command])
    fcntl.ioctl(terminal, termios.TIOCSWINSZ, struct.pack("4H", 40, 150, 0, 0))  # else redis-cli asks for it
    text, new, waiting, end = "", "", list(answers), time.time() + limit
    while time.time() < end:
        if not select.select([terminal], [], [], 1)[0]:
            continue
        try:
            more = os.read(terminal, 65536)
        except OSError:
            break
        if not more:
            break
        # redis-cli writes its prompt again and again, with signs that move the cursor.
        new += re.sub(r"\x1b\[[0-9;?]*[A-Za-z]", "", more.decode(errors="replace"))
        if waiting and re.search(waiting[0][0] + r"\s*$", new):
            text, new = text + new, ""
            time.sleep(0.2)
            os.write(terminal, (waiting.pop(0)[1] + "\r").encode())  # what the key Enter sends
    else:
        os.kill(pid, 9)
    os.close(terminal)
    code = os.waitstatus_to_exitcode(os.waitpid(pid, 0)[1])
    return code or (99 if waiting else 0), text + new


def bash(text, limit=600, **env):
    """All of it in one shell, as root does it."""
    r = subprocess.run(["bash", "-c", text], capture_output=True, text=True, timeout=limit, cwd="/root", env={**os.environ, **env}, stdin=subprocess.DEVNULL)
    return r.returncode, (r.stdout + r.stderr).strip()


def choose():
    """Section 8.1, with the folder that it names for this system and version."""
    first, _ = os.path.split(c.run(["sh", "-c", "ls -d /usr/lib/postgresql/*/bin/pg_dump /usr/pgsql-*/bin/pg_dump 2>/dev/null | tail -n 1"]))
    block = guide("8.1")[0]
    assert "PG=/usr/lib/postgresql/19/bin\n" in block
    return block.replace("PG=/usr/lib/postgresql/19/bin\n", "PG=%s\n" % first)


def control_state():
    """Section 8.5: the records of Redgres as they were at the time of the backup, with the owner password of then."""
    c.backup()
    old, then = [e["id"] for e in d.events()], owner()
    new = base64.urlsafe_b64encode(os.urandom(24)).decode()
    status, data, _ = call("POST", "/auth/password", {"current_password": then, "new_password": new})
    if not ok("after the backup the owner takes another password", status == 200, why(status, data)):
        return
    with open(HERE + "/owner.pass", "w") as f:
        f.write(new + "\n")
    c.sign_in()
    others = Others()
    code, out = bash(choose() + guide("8.5")[0])
    checked = re.findall(r": (OK|FAILED)$", out, re.M)
    ok("section 8.1: every file of the backup is whole", len(checked) > 5 and set(checked) == {"OK"}, checked)
    ok("and it says what is in it", "restore test: succeeded" in out and "postgres.database blog" in out, out[-300:])
    ok("section 8.5, typed as it stands there, ends well", code == 0, out[-300:])
    for _ in range(60):
        try:
            if call("GET", "/healthz")[0] == 200:
                break
        except OSError:
            pass
        time.sleep(1)
    status, data, _ = call("POST", "/auth/login", {"username": "admin", "password": new})
    ok("the password from after the backup is not known any more", status == 401, why(status, data))
    with open(HERE + "/owner.pass", "w") as f:
        f.write(then + "\n")
    status, data, _ = call("POST", "/auth/login", {"username": "admin", "password": then})
    ok("the one from the time of the backup signs in", status == 200, why(status, data))
    c.sign_in()
    here = {e["id"]: e for e in d.events()}
    # The backup itself ends in the log after its copy of the records was made.
    gone = [i for i in old if i not in here]
    ok("the audit log is the one of then", len(gone) <= 3 and not any(e["action"] == "owner.password_change" for e in here.values()), "%d of %d are gone" % (len(gone), len(old)))
    ok("the control database is for the console alone", c.run(["stat", "-c", "%U:%G %a", "/var/lib/redgres/redgres.db"]) == "redgres:redgres 600")
    ok("every saved password opens as before", all(call("POST", "/postgres/databases/%s/connection/reveal" % n, {})[0] == 200 for n in ("shop", "blog", "tickets")))
    others.same("after the records were brought back")
    c.backup()


def opened(folder, name):
    """Every file of an opened backup against the list with its checksums."""
    listed = json.loads(c.read(folder + "/contents.json"))["files"] if os.path.exists(folder + "/contents.json") else []
    bad = []
    for one in listed:
        with open("%s/%s" % (folder, one["name"]), "rb") as f:
            if hashlib.sha256(f.read()).hexdigest() != one["sha256"]:
                bad.append(one["name"])
    ok("%s: all %d files in it have their checksums" % (name, len(listed)), len(listed) > 4 and not bad, bad or listed)
    return listed


def file():
    """The commands of "Open a backup file", as the console shows them for this system, with the newest backup."""
    code, out = bash(shown("backup-file-age").replace("dnf install", "dnf -y install"))
    if not ok("the program that opens the file is installed as shown", code == 0, out[-300:]):
        return
    name, password = "/root/redgres-vm-2026-12-30.age", "a password for this file"
    code, out = typed(shown("backup-export").replace("FILE", name), [("A password for the file:", password), ("The same once more:", password)])
    ok("backup export writes the locked file", code == 0 and os.path.getsize(name) > 0, (code, out[-200:]))
    if not os.path.exists(name):
        return
    command = shown("backup-file-open").replace("FILE", name)
    code, out = typed(command, [("[Pp]assphrase[^:]*:", "another password, which is wrong")])
    ok("with a wrong password it opens nothing", code != 0 and os.listdir("/root/backup") in ([], ["backup.tar"]), (code, os.listdir("/root/backup")))
    with open(name, "rb") as whole, open("/root/half.age", "wb") as half:
        half.write(whole.read(os.path.getsize(name) // 2))
    code, out = typed(shown("backup-file-open").replace("FILE", "/root/half.age"), [("[Pp]assphrase[^:]*:", password)])
    ok("half a file is not unpacked", code != 0 and not os.path.exists("/root/backup/README.txt"), code)
    os.remove("/root/half.age")
    code, out = typed(command, [("[Pp]assphrase[^:]*:", password)])
    if not ok("with its password it opens", code == 0 and "README.txt" in out, (code, out[-300:])):
        return
    opened("/root/backup", "the file")
    readme = c.read("/root/backup/README.txt")
    dump = re.search(r'^  (postgres-\d+\.dump) +the database "blog"$', readme, re.M)
    ok("README.txt says which file is which database", dump is not None, readme[-600:])
    ok("the key of the vault is in it", c.read("/root/backup/vault-key") == c.read("/etc/redgres/secrets/legacy-vault-secret"), "another one")

    d.sql("create role reader login password 'only-for-this-check'; create database opened owner reader")
    command = shown("backup-file-database").replace("HOSTNAME", "127.0.0.1").replace("USER", "reader").replace("DATABASE", "opened").replace(" FILE", " /root/backup/" + dump[1])
    code, out = typed(command, [("Password:", "only-for-this-check")])
    now, was = d.database_sum("opened"), d.database_sum("blog")
    ok("one database goes into another PostgreSQL, with the same rows", code == 0 and now["rows"] == was["rows"], (code, d.differs(was["rows"], now["rows"]), out[-200:]))
    d.sql("drop database opened with (force)")
    d.sql("drop role reader")

    keys = str(d.Redis().do("DBSIZE"))
    code, out = typed(shown("backup-file-redis"), [(r"127\.0\.0\.1:6379>", "DBSIZE"), (r"127\.0\.0\.1:6379>", "exit")])
    found = re.search(r"\(integer\) (\d+)", out)
    ok("a second Redis shows the keys of the backup", code == 0 and found is not None and found[1] == keys, (code, found and found[1], keys, out[-200:]))
    ok("and it is gone again", c.run(["docker", "stop", "redgres-backup-redis"]) == "redgres-backup-redis" and "backup-redis" not in c.run(["docker", "ps", "-a", "--format", "{{.Names}}"]))
    code, out = bash(shown("backup-file-delete"))
    ok("the last command deletes what was opened", code == 0 and not os.path.exists("/root/backup") and os.path.exists(name), out)
    os.remove(name)


def send(path, name):
    """A file from the computer of the owner, in pieces, as the page sends it, and then its password."""
    status, data, _ = call("POST", "/backups/file", {"name": name, "size_bytes": os.path.getsize(path)})
    if status not in (200, 201):
        return {"failed": why(status, data)}
    identity, piece = data["id"], data["piece_bytes"]
    with open(path, "rb") as f:
        f.seek(data["received_bytes"])  # after a wrong password all of it is there still
        while block := f.read(piece):
            conn = http.client.HTTPConnection(c.HOST, timeout=130)
            conn.request("PUT", "/api/v1/backups/file/%s?offset=%d" % (identity, f.tell() - len(block)), block,
                         {"Origin": c.ORIGIN, "Cookie": c.cookie, "X-CSRF-Token": c.csrf, "Content-Type": "application/octet-stream"})
            status = conn.getresponse().status
            if status != 200:
                return {"failed": "a piece: %s" % status}
    status, data, _ = call("POST", "/backups/file/%s/open" % identity, {"file_password": c.read(HERE + "/file.pass"), "owner_password": owner()})
    if status != 202:
        return {"failed": why(status, data)}
    for _ in range(300):
        time.sleep(0.5)
        now = c.backups()["file"]
        if now is None or now["state"] == "failed":
            return now or {"failed": ""}
    return {"failed": "no end after 150 s"}


def files():
    """Files that are no whole backup of this console, and then the right one, on the page Backup and restore."""
    good, bad = HERE + "/bad/good.age", HERE + "/bad/file.age"
    os.makedirs(HERE + "/bad", exist_ok=True)
    c.download(good)
    was, whole = Others(), open(good, "rb").read()
    listed = [b["id"] for b in c.backups()["backups"]]

    def refused_as(name, content, code):
        with open(bad, "wb") as f:
            f.write(content)
        now = send(bad, "backup-%d.age" % (time.time() * 1000))
        ok("%s is refused, and the page says %s" % (name, code), now["failed"] == code, now["failed"])

    for part in (0.3, 0.97):  # in its first databases, and in the last piece
        at = int(len(whole) * part)
        refused_as("a file with one changed bit at %d %%" % (part * 100), whole[:at] + bytes([whole[at] ^ 1]) + whole[at + 1:], "damaged")
    refused_as("the first half of a file", whole[:len(whole) // 2], "damaged")
    refused_as("a file without its last byte", whole[:-1], "damaged")
    refused_as("a photo", b"\xff\xd8\xff\xe0" + os.urandom(3 << 20), "not_a_backup")
    # Locked with the right password, but it holds something else.
    os.makedirs(HERE + "/bad/other", exist_ok=True)
    c.run(["sh", "-c", "head -c 100000 /dev/urandom >%s/bad/other/photo.jpg; tar -C %s/bad/other -cf %s/bad/other.tar photo.jpg" % (HERE, HERE, HERE)])
    password = c.read(HERE + "/file.pass")
    code, _ = typed("age -p -o %s/bad/other.age %s/bad/other.tar" % (HERE, HERE), [("[Pp]assphrase[^:]*:", password), ("[Pp]assphrase[^:]*:", password)])
    if ok("another file is locked in the same way", code == 0, code):
        refused_as("a locked file that is no backup", open(HERE + "/bad/other.age", "rb").read(), "not_a_backup")
    right = c.read(HERE + "/file.pass")
    with open(HERE + "/file.pass", "w") as f:
        f.write("another password, which is wrong\n")
    now = send(good, "backup.age")
    ok("the right file with a wrong password is refused, and the page says so", now["failed"] == "wrong_password", now["failed"])
    with open(HERE + "/file.pass", "w") as f:
        f.write(right + "\n")
    ok("the list of the backups is what it was", [b["id"] for b in c.backups()["backups"]] == listed)
    was.same("after the files that are no backup")
    now = send(good, "backup.age")
    ok("the right file opens, and nothing is there twice", now["failed"] == "" and [b["id"] for b in c.backups()["backups"]] == listed, now["failed"])
    c.run(["rm", "-r", HERE + "/bad"])


def copies():
    """Section 5.1: what is at the other place, and one of them brought back and opened."""
    lines = re.search(r"## 5\. .*?```bash\n(.*?)```", c.read(CLONE + "/docs/BACKUP_RECOVERY.md"), re.S)[1].splitlines()
    one = lambda word: next(line for line in lines if line.startswith("$R backup " + word))
    c.backup()  # a second one, so that there is something to choose from
    c.copied()
    code, out = bash(lines[0] + "\n" + one("copies "))
    names = re.findall(r"redgres-\S+\.age", out)
    ok("backup copies names what is at the other server", code == 0 and len(set(names)) > 1, out[-300:])
    os.makedirs("/root/fetched", exist_ok=True)
    code, out = typed(lines[0] + "\n" + one("fetch "), [(r"Which one\? \[1\]", "")], cwd="/root/fetched")
    got = os.listdir("/root/fetched")
    ok("backup fetch brings the newest one into this folder", code == 0 and len(got) == 1 and got[0] in names, (code, got, out[-200:]))
    command = shown("backup-file-open").replace("FILE", "/root/fetched/" + got[0])
    code, out = typed(command, [("[Pp]assphrase[^:]*:", c.read(HERE + "/copies.pass"))])
    if ok("it opens with the password of the copies", code == 0, (code, out[-300:])):
        opened("/root/backup", "the copy")
    bash(shown("backup-file-delete") + "; rm -r /root/fetched")
    code, out = bash(lines[0] + "\n" + one("copies off"))
    ok("backup copies off forgets the place", code == 0 and not c.backups()["copies"]["on"], out[-300:])


if __name__ == "__main__":
    command = sys.argv[1]
    if command == "logs-before":
        logs_before()
        sys.exit()
    c.sign_in()
    {"database": database, "table": table, "rows": rows, "redis-user": redis_user, "extension": extension, "logs": logs,
     "control-state": control_state, "file": file, "files": files, "copies": copies}[command]()
