#!/usr/bin/env python3
"""What happens to the data: the steps of cycle-data.sh and cycle-deletions.sh, on the virtual machine as root.

usage: data.py small | large | remember NAME | same NAME [PLACE...] | begin WHAT | ... (the table at the end)

A checksum is one of the data: every row of every table as text, every page of the large objects, every
value of every key with its expiry. "The same" means the number of rows, that checksum, and the
description of the database with its indexes, rules, rights and functions.
Prints one line "ok ..." or "not ok ..." for each check, and never an answer of the API (see console.py).
"""
import calendar, hashlib, http.client, json, os, re, socket, subprocess, sys, threading, time, urllib.parse
import console as c

ok, note, call, why, owner = c.ok, c.note, c.call, c.why, c.owner
HERE, BINARY = c.HERE, "/opt/redgres/current/redgres"
MADE, SUMS = HERE + "/made.json", HERE + "/sums-%s.json"
SETS = "/var/lib/redgres/backups/sets"
LARGE, LARGE_USER = "archive", "archive_cache"  # the ones with gigabytes
BUSY = "busy"  # the project that writes during the backup
FILLER = "/var/tmp/filler"
RESTORE = "/var/lib/redgres-backup/restore.json"  # what the restore job does right now
GB = 1 << 30


# --- the small tools ---

def keep(path, value):
    with open(os.open(path, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600), "w", encoding="utf-8") as f:
        json.dump(value, f)
        f.flush()
        os.fsync(f.fileno())  # some are read after the reset


def made():
    return json.loads(c.read(MADE)) if os.path.exists(MADE) else {"databases": {}, "users": {}}


def sql(text, database="postgres", limit=900):
    """As the administrator of PostgreSQL. Nothing that a project made is found by its short name."""
    r = subprocess.run(["runuser", "-u", "postgres", "--", "psql", "-XAtq", "-v", "ON_ERROR_STOP=1", "-d", database], input="set search_path = pg_catalog;\n" + text,
                       capture_output=True, text=True, timeout=limit, cwd="/")
    if r.returncode:
        raise RuntimeError("%s: %s" % (database, r.stderr.strip()[:300]))
    return r.stdout.rstrip("\n")


def as_owner(database, text, limit=900, way="direct"):
    """As the project itself, with its address."""
    r = subprocess.run(["sh", "-c", 'exec psql -w -XAtq -v ON_ERROR_STOP=1 "$TARGET"'], input=text, capture_output=True, text=True, timeout=limit, cwd="/",
                       env={**os.environ, "TARGET": made()["databases"][database][way], "PGCONNECT_TIMEOUT": "10"})
    out = (r.stdout + r.stderr).strip()
    return re.sub(r"\S+://\S+", "[address]", out)


def rows_of(database, way):
    """What a project gets with its address: a number, or the words of the error."""
    return as_owner(database, "select count(*) from " + ("accounts" if database == BUSY else "orders"), way=way)


def size(n):
    return "%.1f GB" % (n / GB) if n >= GB else "%d MB" % (n >> 20)


def free():
    f = os.statvfs("/var/lib")
    return f.f_bavail * f.f_frsize


def refused(name, method, path, body, status, code, reason=None):
    """It is refused with this status and this code, and the caller looks whether anything changed."""
    got, data, _ = call(method, path, body)
    error = data.get("error") or {}
    said = (error.get("fields") or {}).get("reason")
    return ok(name, got == status and error.get("code") == code and (reason is None or said == reason), why(got, data))


def switch(name, allowed=True):
    status, data, _ = call("PUT", "/settings/changes/" + name, {"allowed": allowed, "owner_password": owner()})
    return ok("the owner turns %s %s" % (name, "on" if allowed else "off"), status == 200 and data["switch"]["allowed"] is allowed, why(status, data))


def allowed(name):
    return next(s["allowed"] for s in call("GET", "/settings/changes")[1]["switches"] if s["name"] == name)


def events(most=3000):
    """The audit log, the newest first."""
    out, cursor = [], ""
    while len(out) < most:
        status, data, _ = call("GET", "/audit?limit=500" + ("&cursor=" + cursor if cursor else ""))
        if status != 200:
            ok("the audit log can be read", False, why(status, data))
            break
        out += data["events"]
        cursor = data.get("next_cursor")
        if not cursor:
            break
    return out


def happened(action, target, outcome="success"):
    return any(e["action"] == action and e["target"] == target and e["outcome"] == outcome for e in events(500))


# --- Redis ---

class Redis:
    """The administrator, or a project with its own user. Answers come as bytes."""

    def __init__(self, user="", password=None):
        self.s = socket.create_connection(("127.0.0.1", 6380), 120)
        self.f = self.s.makefile("rb", 1 << 20)
        words = ([user] if user else []) + [password or c.read("/etc/redgres/redis.pass")]
        self.all([("AUTH", *words)])

    def all(self, commands):
        """Sends all of them at once and returns their answers."""
        out = []
        for command in commands:
            out.append(b"*%d\r\n" % len(command))
            for word in command:
                word = word if isinstance(word, bytes) else str(word).encode()
                out.append(b"$%d\r\n%s\r\n" % (len(word), word))
        sender = threading.Thread(target=self.s.sendall, args=(b"".join(out),))
        sender.start()
        answers = [self.one() for _ in commands]
        sender.join()
        return answers

    def do(self, *command):
        return self.all([command])[0]

    def one(self):
        line = self.f.readline()
        if not line:
            raise OSError("Redis closed the connection")
        kind, rest = line[:1], line[1:-2]
        if kind == b"-":
            raise RuntimeError(rest.decode().split(" ")[0])
        if kind == b"$":
            n = int(rest)
            if n < 0:
                return None
            data = self.f.read(n)
            self.f.read(2)
            return data
        if kind == b"*":
            return [self.one() for _ in range(int(rest))]
        return int(rest) if kind == b":" else rest


READ = {b"string": lambda k: ("GET", k), b"hash": lambda k: ("HGETALL", k), b"list": lambda k: ("LRANGE", k, 0, -1), b"set": lambda k: ("SMEMBERS", k),
        b"zset": lambda k: ("ZRANGE", k, 0, -1, "WITHSCORES"), b"stream": lambda k: ("XRANGE", k, "-", "+")}


def flat(value, h):
    if isinstance(value, list):
        h.update(b"[%d" % len(value))
        for one in value:
            flat(one, h)
    else:
        value = b"%d" % value if isinstance(value, int) else value or b""
        h.update(b"%d:" % len(value))
        h.update(value)


def keys_sum(only=None):
    """For the first part of each name: how many keys, and one checksum of names, types, values and expiry times.
    Keys below soon: are left out, because their time runs out meanwhile."""
    r, found, cursor = Redis(), {}, b"0"
    while True:
        cursor, keys = r.do("SCAN", cursor, "COUNT", 500)
        keys = [k for k in keys if not k.startswith(b"soon:") and (only is None or k.split(b":")[0].decode() in only)]
        kinds = r.all([("TYPE", k) for k in keys])
        for i in range(0, len(keys), 100):
            part = list(zip(keys[i:i + 100], kinds[i:i + 100]))
            values = r.all([READ[kind](k) for k, kind in part])
            until = r.all([("PEXPIRETIME", k) for k, _ in part])
            more = r.all([("HPEXPIRETIME", k, "FIELDS", 1, "f0") if kind == b"hash" else ("XINFO", "GROUPS", k) if kind == b"stream" else ("TYPE", k) for k, kind in part])
            for (k, kind), value, end, extra in zip(part, values, until, more):
                if kind == b"hash":
                    value = [x for pair in sorted(zip(value[::2], value[1::2])) for x in pair]
                if kind == b"set":
                    value = sorted(value)
                h = hashlib.sha256()
                # Of the groups of a stream only what a program relies on: name, consumers, pending, last delivered.
                flat([k, kind, value, end, [[g[1], g[3], g[5], g[7]] for g in extra] if kind == b"stream" else extra], h)
                one = found.setdefault(k.split(b":")[0].decode(), [0, 0])
                one[0] += 1
                one[1] ^= int.from_bytes(h.digest(), "big")
        if cursor == b"0":
            break
    return {name: "%d keys %064x" % tuple(one) for name, one in sorted(found.items())}


def users_sum():
    """The Redis users with their rights and the hashes of their passwords, as one checksum for each."""
    return {line.split()[1].decode(): hashlib.sha256(line).hexdigest() for line in Redis().do("ACL", "LIST")}


# --- PostgreSQL ---

SHAPE = r"""
select line from (
  select 'column ' || attrelid::regclass || ' ' || attname || ' ' || format_type(atttypid, atttypmod) || ' ' || attnotnull || attidentity::text || attgenerated::text || coalesce(' ' || pg_get_expr(adbin, adrelid), '') as line
    from pg_attribute join pg_class r on r.oid = attrelid left join pg_attrdef on adrelid = attrelid and adnum = attnum where attnum > 0 and not attisdropped and relkind in ('r', 'p', 'v', 'm') and relnamespace in (select oid from project)
  union all select 'index ' || pg_get_indexdef(indexrelid) || ' valid ' || indisvalid from pg_index join pg_class r on r.oid = indrelid where relnamespace in (select oid from project)
  union all select 'constraint ' || conrelid::regclass || ' ' || conname || ' ' || pg_get_constraintdef(oid) || ' ' || convalidated from pg_constraint where connamespace in (select oid from project) and contype <> 'n' and conrelid <> 0
  union all select 'trigger ' || pg_get_triggerdef(t.oid) || ' ' || tgenabled::text from pg_trigger t join pg_class r on r.oid = tgrelid where not tgisinternal and relnamespace in (select oid from project)
  union all select 'function ' || md5(pg_get_functiondef(p.oid)) || ' ' || p.oid::regprocedure || ' ' || proowner::regrole from pg_proc p where prokind in ('f', 'p') and pronamespace in (select oid from project)
    and not exists (select from pg_depend where classid = 'pg_proc'::regclass and objid = p.oid and deptype = 'e')
  union all select 'view ' || oid::regclass || ' ' || md5(pg_get_viewdef(oid)) from pg_class where relkind in ('v', 'm') and relnamespace in (select oid from project)
  union all select 'enum ' || enumtypid::regtype || ' ' || string_agg(enumlabel, ',' order by enumsortorder) from pg_enum group by enumtypid
  union all select 'sequence ' || schemaname || '.' || sequencename || ' ' || coalesce(last_value::text, 'unused') from pg_sequences
  union all select 'owner ' || oid::regclass || ' ' || relkind::text || ' ' || relowner::regrole || ' ' || coalesce(array(select a::text from unnest(relacl) a order by 1)::text, '') from pg_class where relkind in ('r', 'p', 'v', 'm', 'S') and relnamespace in (select oid from project)
  union all select 'large objects of ' || lomowner::regrole || ' ' || count(*) || coalesce(' ' || lomacl::text, '') from pg_largeobject_metadata group by lomowner, lomacl::text
  union all select 'extension ' || extname || ' ' || extversion || ' ' || extnamespace::regnamespace from pg_extension
  union all select 'database ' || datdba::regrole || ' ' || pg_encoding_to_char(encoding) || ' ' || datcollate || ' ' || datconnlimit || ' ' || coalesce(array(select a::text from unnest(datacl) a order by 1)::text, '') from pg_database where datname = current_database()
) x order by 1
"""
PROJECT = "with project as materialized (select oid from pg_namespace where nspname !~ '^pg_' and nspname <> 'information_schema')"


def database_sum(name):
    tables = sql("select format('%I.%I', nspname, relname) from pg_class c join pg_namespace n on n.oid = relnamespace where relkind in ('r', 'm') and nspname !~ '^pg_' and nspname <> 'information_schema' order by 1", name).splitlines()
    text = "set max_parallel_workers_per_gather = 4;\n" + "".join(
        "select '%s ' || count(*) || ' rows ' || coalesce(sum(hashtextextended(t::text, 0)), 0) from only %s t;\n" % (t.replace("'", "''"), t) for t in tables)
    text += "select 'large objects ' || count(distinct loid) || ' ' || coalesce(sum(hashtextextended(loid || ' ' || pageno || ' ' || encode(data, 'hex'), 0)), 0) from pg_largeobject;\n"
    return {"rows": sql(text, name).splitlines(), "shape": sql(SHAPE.replace("select line from (", PROJECT + " select line from (", 1), name).splitlines()}


def projects():
    """Every database but those of the server itself. A copy that a restore left beside is one, too."""
    return sql("select datname from pg_database where datallowconn and datname not in ('postgres', 'template1', 'database_console_vault') order by 1").splitlines()


def everything():
    return {"databases": {d: database_sum(d) for d in projects()}, "keys": keys_sum(), "users": users_sum()}


def remember(name):
    start = time.time()
    now = everything()
    keep(SUMS % name, now)
    note("checksums of %d databases and %d kinds of keys, %d s" % (len(now["databases"]), len(now["keys"]), time.time() - start))
    for database, one in now["databases"].items():
        note("  %s: %s rows in %d tables, %s" % (database, sum(int(r.split(" ")[1]) for r in one["rows"][:-1]), len(one["rows"]) - 1, size(int(sql("select pg_database_size('%s')" % database)))))
    note("  Redis: " + ", ".join("%s %s" % (k, v.split(" ")[0]) for k, v in now["keys"].items()))


def differs(was, now):
    """The first lines that are not the same. They are names and numbers, no data."""
    return "; ".join(["gone: " + x for x in was if x not in now][:3] + ["new: " + x for x in now if x not in was][:3])


def same(name, *only, but=(), said="is the same as before"):
    """Compares with what remember kept under this name, for all databases and keys or only for these."""
    was, now = json.loads(c.read(SUMS % name)), None
    wanted = [d for d in was["databases"] if (not only or d in only) and d not in but]
    here, good = projects(), True
    for d in wanted:
        now = database_sum(d) if d in here else {"rows": [], "shape": []}
        rows, one = sum(int(r.split(" ")[1]) for r in was["databases"][d]["rows"][:-1]), was["databases"][d]
        good &= ok("%s %s, by the checksum of its %d rows and its large objects" % (d, said, rows), now["rows"] == one["rows"], differs(one["rows"], now["rows"]))
        good &= ok("so are its indexes, rules, functions and rights", now["shape"] == one["shape"], differs(one["shape"], now["shape"]))
    if not only:
        extra = [d for d in here if d not in was["databases"] and d != BUSY]
        good &= ok("and there is no other database", extra == [], extra)
    if not only or "redis" in only:
        now = {k: v for k, v in keys_sum().items() if k not in but}
        one = {k: v for k, v in was["keys"].items() if k not in but}
        good &= ok("Redis %s, by the checksum of its %d keys, values and expiry times" % (said, sum(int(v.split(" ")[0]) for v in one.values())), now == one, differs(["%s %s" % x for x in one.items()], ["%s %s" % x for x in now.items()]))
        now, one = ({k: v for k, v in x.items() if k not in but} for x in (users_sum(), was["users"]))
        good &= ok("and so are its users" + (", all but " + ", ".join(but) if but else ""), now == one, differs(sorted(one), sorted(now)) or "their rights or passwords")
    return good


def dump_sum(name):
    """The whole database as PostgreSQL writes it down, byte for byte. Only the key against hostile dumps is new each time."""
    dump = subprocess.Popen(["runuser", "-u", "postgres", "--", "pg_dump", name], stdout=subprocess.PIPE, cwd="/")
    h = hashlib.sha256()
    for line in dump.stdout:
        if not re.match(rb"\\(un)?restrict ", line):
            h.update(line)
    return h.hexdigest() if dump.wait() == 0 else "pg_dump ended with %d" % dump.returncode


def untouched(others, was, what):
    """The dumps of the other databases and of template1, the keys, and which databases there are."""
    now = {d: dump_sum(d) for d in others}
    ok("%s: the dumps of %s are the same, byte for byte" % (what, ", ".join(others)), now == was, [d for d in others if now[d] != was.get(d)])


# --- making data ---

def database(name):
    status, data, _ = call("POST", "/postgres/databases", {"database": name, "owner": name + "_owner"})
    if not ok("a project database, " + name, status == 201, why(status, data)):
        sys.exit(1)
    now = made()
    now["databases"][name] = {way: data["credential"]["urls"][way] for way in ("direct", "pooled")}
    keep(MADE, now)


def redis_user(name):
    status, data, _ = call("POST", "/redis/users", {"username": name, "key_pattern": name + ":*", "preset": "cache-read-write"})
    if not ok("a Redis user, " + name, status == 201, why(status, data)):
        sys.exit(1)
    now = made()
    now["users"][name] = data["credential"]["password"]
    keep(MADE, now)


# One of everything that a project may have: kinds of columns, partitions, rules, large objects.
SMALL = r"""
create type mood as enum ('calm', 'busy', 'über');
create table customers (id bigint generated always as identity primary key, name text not null, mail text unique, since timestamptz not null, balance numeric(12, 2), tags text[], extra jsonb, photo bytea, mood mood);
insert into customers (name, mail, since, balance, tags, extra, photo, mood)
  select 'Käufer ' || i || E'\n\t\\', 'c' || i || '@example.org', timestamptz '2026-01-01 08:00+00' + i * interval '61 minutes', (i * 37 % 10007) / 100.0, array['t' || i % 7, null, ''],
         jsonb_build_object('n', i, 'text', repeat('ä', i % 30)), sha512(i::text::bytea), case i % 4 when 0 then null when 1 then 'calm' when 2 then 'busy' else 'über' end::mood from generate_series(1, 20000) i;
create table orders (id bigint primary key, customer bigint not null references customers, amount int not null check (amount > 0), price numeric(8, 2) not null, total numeric generated always as (amount * price) stored);
insert into orders select i, i % 20000 + 1, i % 9 + 1, (i % 5000) / 100.0 from generate_series(1, 50000) i;
create index orders_customer on orders (customer);
create table visits (day date not null, page text not null, n int not null) partition by range (day);
create table visits_1 partition of visits for values from ('2026-01-01') to ('2026-07-01');
create table visits_2 partition of visits for values from ('2026-07-01') to ('2027-01-01');
insert into visits select date '2026-01-01' + i % 360, '/page/' || i % 100, i from generate_series(1, 30000) i;
create index visits_page on visits (page, day desc);
create view busy as select customer, sum(total) as spent from orders group by customer having sum(total) > 100;
create function touch() returns trigger language plpgsql as $$ begin new.name := trim(new.name); return new; end $$;
create trigger touch before update on customers for each row execute function touch();
create table files (id int primary key, name text not null, content oid not null);
insert into files select i, 'file ' || i, lo_from_bytea(0, (select string_agg(sha512((i || ' ' || k)::bytea), '') from generate_series(1, 400) k)) from generate_series(1, 20) i;
"""


def fill_small(name):
    out = as_owner(name, SMALL)
    ok("rows of every kind and large objects in " + name, out == "", out)


def fill_keys(prefix, number):
    """A few kinds of keys below one prefix, some with a time when they end."""
    r, later, out = Redis(), int(time.time() + 30 * 86400) * 1000, []
    for i in range(number):
        k = "%s:%d" % (prefix, i)
        kind = i % 6
        if kind == 0:
            out.append(("SET", k, hashlib.shake_128(k.encode()).digest(200), "PXAT", later + i))
        elif kind == 1:
            out.append(("HSET", k, "f0", "v", "ü", k, "empty", ""))
        elif kind == 2:
            out.append(("RPUSH", k, "a", "b", k))
        elif kind == 3:
            out.append(("SADD", k, *("m%d" % n for n in range(i % 200 + 1))))
        elif kind == 4:
            out.append(("ZADD", k, 1.5, "a", -2, "b", "1e300", k))
        else:
            out.append(("XADD", k, "%d-1" % (later + i), "field", k))
    for i in range(0, len(out), 2000):
        r.all(out[i:i + 2000])


def small():
    """Three projects like those of a small web agency, beside the one of the step before."""
    for name in ("blog", "forum", "tickets"):
        database(name)
        fill_small(name)
    for name in ("blog_cache", "forum_cache", "forum_cache2"):
        redis_user(name)
        fill_keys(name, 3000)


# --- the large ones ---

def large(rows="4000000", megabytes="2000"):
    """About 5 GB of rows with their indexes and large objects, and about 2 GB of keys."""
    rows, megabytes, start = int(rows), int(megabytes), time.time()
    database(LARGE)
    redis_user(LARGE_USER)
    out = as_owner(LARGE, """create table orders (id bigint not null, customer int not null, at timestamptz not null, code text not null, note text not null);
create table files (id int primary key, name text not null, content oid not null);""")
    ok("the tables for the rows", out == "", out)
    # What a program writes can be packed to about a quarter: the code cannot, the note can.
    insert = """insert into orders select i, (i * 7919) %% 100000, timestamptz '2020-01-01 00:00+00' + i * interval '47 seconds', md5(i::text) || md5((-i)::text) || md5((i * 3)::text),
  'order ' || i || ' ' || repeat(md5((i / 7)::text) || ' ', 27) from generate_series(%d::bigint, %d::bigint) i;"""
    objects = """insert into files select i, 'scan ' || i, lo_from_bytea(0, (select string_agg(sha512((i || ' ' || k)::bytea), '') from generate_series(1, 16384) k)) from generate_series(%d, %d) i;"""
    jobs = [insert % (rows * i // 4 + 1, rows * (i + 1) // 4) for i in range(4)] + [objects % (1, max(rows // 20000, 1))]
    failed = []

    def one(text):
        out = as_owner(LARGE, text)
        if out:
            failed.append(out)
    threads = [threading.Thread(target=one, args=(text,)) for text in jobs]
    threads.append(threading.Thread(target=fill_large_keys, args=(megabytes,)))
    [t.start() for t in threads]
    [t.join() for t in threads]
    ok("%d rows and %d large objects, %d s" % (rows, max(rows // 20000, 1), time.time() - start), not failed, failed)
    start = time.time()
    out = as_owner(LARGE, "set maintenance_work_mem = '512MB'; alter table orders add primary key (id); create index orders_customer on orders (customer, at); create index orders_at on orders (at); create index orders_code on orders (code); analyze orders, files;")
    ok("their indexes, %d s" % (time.time() - start), out == "", out)
    note("%s: %s in PostgreSQL; Redis: %s in memory for %d keys" % (LARGE, size(int(sql("select pg_database_size('%s')" % LARGE))), size(redis_info("memory", "used_memory")), Redis().do("DBSIZE")))


def redis_info(part, name):
    return int(re.search(r"^%s:(\d+)" % name, Redis().do("INFO", part).decode(), re.M).group(1))


def fill_large_keys(megabytes):
    """Two thirds strings, the rest hashes and streams, a third of all with a time when they end."""
    later = int(time.time() + 30 * 86400) * 1000
    data = lambda k, n: hashlib.shake_128(k.encode()).digest(n)

    def strings():
        r, out = Redis(), []
        for i in range(megabytes * 1000 * 1000 * 2 // 3 // 8000):
            k = "%s:page:%d" % (LARGE_USER, i)
            out.append(("SET", k, data(k, 8000), *(("PXAT", later + i) if i % 3 == 0 else ())))
            if len(out) == 500:
                r.all(out)
                out = []
        r.all(out)

    def others():
        r, out = Redis(), []
        for i in range(megabytes * 1000 * 1000 // 6 // 16000):
            k = "%s:cart:%d" % (LARGE_USER, i)
            out.append(("HSET", k, *(x for n in range(16) for x in ("f%d" % n, data("%s %d" % (k, n), 1000)))))
            if i % 3 == 0:
                out += [("PEXPIREAT", k, later + i), ("HPEXPIREAT", k, later + i - 1000, "FIELDS", 1, "f0")]
            if len(out) >= 300:
                r.all(out)
                out = []
        for i in range(megabytes * 1000 * 1000 // 6 // 400000):
            k = "%s:log:%d" % (LARGE_USER, i)
            r.all([("XADD", k, "%d-%d" % (1767225600000 + n, i), "line", data("%s %d" % (k, n), 1000)) for n in range(400)] +
                  [("XGROUP", "CREATE", k, "workers", "1767225600100-0"), ("XREADGROUP", "GROUP", "workers", "one", "COUNT", 5, "STREAMS", k, ">")])
        r.all(out)
    threads = [threading.Thread(target=f) for f in (strings, others)]
    [t.start() for t in threads]
    [t.join() for t in threads]


# --- backup and restore, and what the page says meanwhile ---

class Watch:
    """Follows a run on the page: its steps, the slowest answer, and the lowest free space."""

    def __init__(self, kind, wanted, limit):
        self.start, self.steps, self.slowest, self.lowest, self.before, self.run = time.time(), [], 0, free(), free(), {}
        counted, went_back = {}, False
        while time.time() - self.start < limit:
            time.sleep(0.5)
            asked = time.time()
            status, data, _ = call("GET", "/backups")
            self.slowest = max(self.slowest, time.time() - asked)
            self.lowest = min(self.lowest, free())
            if status != 200:
                continue
            self.run, self.page = data[kind] or {}, data
            if self.run.get("id") != wanted:
                continue
            step = self.run["step"]
            if step and (not self.steps or self.steps[-1][0] != step):
                self.steps.append([step, time.time() - self.start, 0])
            if self.run["total"]:
                went_back |= self.run["done"] < counted.get(step, 0)
                counted[step] = self.run["done"]
                if step:
                    self.steps[-1][2] = "%d of %d" % (self.run["done"], self.run["total"])
            if not self.run["running"] and not self.run["waiting"]:
                break
        else:
            self.run = {**self.run, "failed": "no end after %d s" % limit}
        self.took, self.forward = time.time() - self.start, not went_back
        note("the page: " + ", ".join("%s after %d s%s" % (s, at, " (%s)" % n if n else "") for s, at, n in self.steps))
        note("it took %d s; the slowest answer of the page meanwhile %.1f s; at most %s more on the disk, at least %s free" % (self.took, self.slowest, size(self.before - self.lowest), size(self.lowest)))


def start_backup(name):
    """As root or the timer begins it. The console itself makes one in ten minutes, see begin."""
    before, new = (c.backups()["backup"] or {}).get("id"), None
    subprocess.run(["systemctl", "start", "--no-block", "redgres-backup.service"], capture_output=True)
    for _ in range(60):
        time.sleep(0.5)
        new = (c.backups()["backup"] or {}).get("id")
        if new != before:
            break
    return new if ok(name + ": it begins, and the page shows it", new and new != before, new) else None


def back_up(name, limit=1500, whole=True):
    new = start_backup(name)
    if new is None:
        return None
    w = Watch("backup", new, limit)
    good = ok("%s, %d s" % (name, w.took), w.run["failed"] == "" and w.run.get("backup_id"), {k: w.run.get(k) for k in ("failed", "step", "need_bytes", "free_bytes")})
    if not good:
        return None
    one = next(b for b in w.page["backups"] if b["id"] == w.run["backup_id"])
    ok("every part of it was restored for a test", one["test"] == "passed" and not one["without"] and not one["untested"] and not one["missing"], {k: one[k] for k in ("test", "without", "untested", "missing")})
    steps = [s[0] for s in w.steps]
    if whole:
        ok("the page went through its steps and never back", w.forward and [s for s in ("databases", "redis", "testing") if s in steps] == ["databases", "redis", "testing"], steps)
        ok("the page answered all the time", w.slowest < 10, "%.1f s" % w.slowest)
        ok("it needed no more room than the page says", w.before - w.lowest <= w.page["room"]["want_bytes"], "%s of %s" % (size(w.before - w.lowest), size(w.page["room"]["want_bytes"])))
    note("the backup has %s for %s of databases, the page says %s have to be free for the next one" % (
        size(one["size_bytes"]), size(sum(d["size_bytes"] for d in one["databases"])), size(w.page["room"]["want_bytes"])))
    return one["id"]


def large_backup():
    """The backup of all gigabytes, while a project moves amounts from one account to the other. Each move is
    one transaction in two tables, so that a state which never was would show."""
    database(BUSY)
    out = as_owner(BUSY, "create table accounts (id int primary key, amount bigint not null); insert into accounts values (1, 1000000), (2, 0); create table moves (n bigint generated always as identity primary key, amount int not null);")
    ok("a project that writes all the time", out == "", out)
    done, failed, stop = [0], [], threading.Event()

    def write():
        while not stop.is_set():
            out = as_owner(BUSY, "begin; update accounts set amount = amount - 7 where id = 1; insert into moves (amount) values (7); select pg_sleep(0.05); update accounts set amount = amount + 7 where id = 2; commit;", way="pooled")
            if out:
                failed.append(out)
            done[0] += 1
    writer = threading.Thread(target=write)
    writer.start()
    time.sleep(2)
    first = done[0]
    try:
        good = back_up("the backup of all gigabytes")
    finally:
        last = done[0]
        stop.set()
        writer.join()
    ok("the project wrote %d times during the backup, and none failed" % (last - first), last > first and not failed, failed[:1])
    # Saved to its end, then the power went. It is root's until the next run has looked at it.
    cut = [b for b in c.backups()["backups"] if b["id"] == made()["cut"]["saved"]]
    ok("the backup whose test was cut off is in the list now, and it says that nobody tested it", [b["test"] for b in cut] == ["not_tested"], [b["test"] for b in cut])
    keep(MADE, {**made(), "good": good, "moves": [first, last]})


def whole_sets():
    """Each backup on the disk against its own list of checksums, as section 8.1 does it."""
    bad, number = [], 0
    for name in sorted(os.listdir(SETS)):
        if name.startswith("."):
            continue
        with open("%s/%s/manifest.json" % (SETS, name), encoding="utf-8") as f:
            for a in json.load(f)["artifacts"]:
                h = hashlib.sha256()
                with open("%s/%s/%s" % (SETS, name, a["path"]), "rb") as part:
                    while block := part.read(1 << 22):
                        h.update(block)
                number += 1
                if h.hexdigest() != a["sha256"]:
                    bad.append(a["path"])
    return bad, number


def halves():
    """What a run that was cut off left on the disk or in PostgreSQL."""
    there = [n for n in os.listdir(SETS) if n.startswith(".")] if os.path.isdir(SETS) else []
    return there + sql("select datname from pg_database where datname like 'redgres\\_restore\\_%' union all select rolname from pg_roles where rolname like 'redgres\\_restore\\_%'").splitlines()


def largest_new():
    """The database that a restore is filling now, in bytes."""
    try:
        return int(sql("select coalesce(max(pg_database_size(oid)), 0) from pg_database where datname like 'redgres\\_restore\\_%'") or 0)
    except (RuntimeError, ValueError):
        return 0


def largest_test():
    """The same for the restore test of a backup, which has a PostgreSQL of its own."""
    total = 0
    for folder, _, files in os.walk("/var/tmp"):
        if "redgres" in folder:
            for f in files:
                try:
                    total += os.lstat(folder + "/" + f).st_blocks * 512
                except OSError:
                    pass
    return total


def half_set():
    total = 0
    for name in os.listdir(SETS):
        if name.startswith("."):
            for folder, _, files in os.walk(SETS + "/" + name):
                for f in files:
                    try:
                        total += os.path.getsize(folder + "/" + f)
                    except OSError:
                        pass
    return total


def middle(measure, wanted, limit=600):
    """Waits until so many bytes are written: the middle of the work, whatever the speed of this machine."""
    end = time.time() + limit
    while time.time() < end:
        got = measure()
        if got >= wanted:
            return ok("it is in the middle: %s are written" % size(got), True)
        time.sleep(0.1)
    return ok("it is in the middle", False, "%s after %d s" % (size(measure()), limit))


def begin(what, wanted="0"):
    """Begins something and returns in the middle of it. Then run.sh resets the machine."""
    wanted, newest = int(wanted) << 20, c.backups()["backups"][0]["id"]
    if what == "backup":
        status, data, _ = call("POST", "/backups/run", {})
        ok("back up now: the page takes it", status == 202, why(status, data))
        middle(half_set, wanted or 150 << 20)
        run = c.backups()["backup"]
    elif what == "test":
        data = {"id": start_backup("a backup, until it is tested")}
        middle(largest_test, wanted or GB)
        run = c.backups()["backup"]
    else:
        status, data = restore_it()
        ok("restore %s: the page takes it" % LARGE, status == 202, why(status, data))
        middle(largest_new, wanted or GB)
        run = c.backups()["restore"]
    ok("and the page says that it runs", run["id"] == data.get("id") and run["running"], {k: run.get(k) for k in ("step", "running", "failed")})
    note("the page: %s, %s of %s" % (run["step"], run["done"], run["total"]))
    now = made()
    now["cut"] = {"id": run["id"], "newest": newest, "saved": run.get("backup_id")}
    keep(MADE, now)


def came_back():
    """After the reset: every service answers by itself."""
    start = time.time()
    c.care()
    parts = {}
    while time.time() - start < 180:
        parts = {p["id"]: p["state"] for p in call("GET", "/status")[1].get("components", [])}
        if all(parts.get(p) == "ok" for p in ("postgres_direct", "pgbouncer", "redis")):
            break
        time.sleep(1)
    ok("PostgreSQL, PgBouncer, Redis and the console answer again, %d s after the start of the machine" % float(c.read("/proc/uptime").split()[0]),
       all(parts.get(p) == "ok" for p in ("postgres_direct", "pgbouncer", "redis")), parts)


def after_backup():
    """The machine went down in the middle of a backup."""
    came_back()
    cut, page = made()["cut"], c.backups()
    run = page["backup"]
    ok("the page says that the backup was interrupted", run["id"] == cut["id"] and run["failed"] == "interrupted" and not run["running"], {k: run.get(k) for k in ("failed", "running", "step")})
    ok("the half one is not in the list", page["backups"][0]["id"] == cut["newest"], page["backups"][0]["id"] == cut["id"])
    bad, number = whole_sets()
    ok("the %d files of the backups before it are whole" % number, number > 0 and not bad, bad)
    same("full", said="is the same after the power cut")


def after_test():
    """The machine went down while a complete backup was tested."""
    came_back()
    cut, page = made()["cut"], c.backups()
    run, one = page["backup"], page["backups"][0]
    ok("the page says that the run was interrupted", run["id"] == cut["id"] and run["failed"] == "interrupted" and not run["running"], {k: run.get(k) for k in ("failed", "running", "step")})
    ok("the page names no backup yet that nobody could test", one["id"] == cut["newest"] and one["newest_good"], [(b["test"], b["newest_good"]) for b in page["backups"]])
    bad, number = whole_sets()
    ok("all %d files of the backups are whole" % number, number > 0 and not bad, bad)
    left = largest_test()
    ok("nothing of the test takes room any more", left < 1 << 20 or wait_for(lambda: largest_test() < 1 << 20, 60), size(left))


def after_restore():
    """The machine went down in the middle of a restore in the place of the present database."""
    came_back()
    cut = made()["cut"]
    wait_for(lambda: not any(c.backups()["restore"][k] for k in ("running", "waiting")), 300)
    run = c.backups()["restore"]
    ok("the page says that the restore was interrupted", run["id"] == cut["id"] and run["failed"] == "interrupted", {k: run.get(k) for k in ("failed", "running", "step")})
    ok("nothing half is left in PostgreSQL", halves() == [], halves())
    ok("nor is anything kept beside it", c.backups()["kept"] == [], [k["name"] for k in c.backups()["kept"]])
    same("mistake", said="is what it was before that restore")
    out = rows_of(LARGE, "pooled")
    ok("and the project reaches it through PgBouncer", out.isdigit(), out)


# --- the power goes at a chosen moment ---

def power_goes(mine, step, ms):
    """Resets this machine from inside, so many ms after a restore came to a step: what counts there takes
    less time than the reset button of run.sh. Nothing is written to the disk before, as with that one."""
    button, end = os.open("/proc/sysrq-trigger", os.O_WRONLY), time.time() + 300
    while time.time() < end:
        now = json.loads(c.read(RESTORE)) if os.path.exists(RESTORE) else {}
        if mine(now) and (now.get("step") == step or now.get("ended_at")):
            break
        time.sleep(0.001)
    time.sleep(int(ms) / 1000)
    os.write(button, b"b")
    time.sleep(60)


def exchange(what, step, ms):
    """What is there and what was brought change places, the shortest part of a restore, and the power goes in it."""
    out = as_owner("blog", "insert into visits values ('2026-12-01', '/after/the/backup', 1); delete from orders where id = (select min(id) from orders)")
    ok("blog and Redis are not what they are in the backup", out == "", out)
    Redis().all([("SET", "blog_cache:after", step + ms), ("DEL", "blog_cache:0")])
    time.sleep(1.5)  # Redis writes to the disk once a second
    remember("changed")
    status, data, _ = call("POST", "/backups/restore", {"backup_id": c.backups()["backups"][0]["id"], "what": what, "way": "replace", "owner_password": owner(), **({"database": "blog"} if what == "database" else {})})
    ok("restore %s: the page takes it" % ("blog" if what == "database" else "Redis"), status == 202, why(status, data))
    keep(MADE, {**made(), "cut": {"id": data.get("id"), "what": what}})
    power_goes(lambda now: now.get("id") == data.get("id"), step, ms)


def after_exchange():
    """It has one or the other, and the page says which."""
    came_back()
    cut = made()["cut"]
    wait_for(lambda: not any(c.backups()["restore"][k] for k in ("running", "waiting")), 300)
    page = c.backups()
    run, kept, one = page["restore"], page["kept"], "blog" if cut["what"] == "database" else "redis"
    done = run["failed"] == ""
    ok("the page says that the restore was " + ("finished all the same" if done else "interrupted"), run["id"] == cut["id"] and run["failed"] in ("", "interrupted"), {k: run.get(k) for k in ("id", "failed", "detail")})
    same("first" if done else "changed", one, said="is what it is in the backup" if done else "is what it was before that restore")
    same("changed", *(n for n in ("shop", "blog", "forum", "tickets", "redis") if n != one), said="was not touched by it")
    ok("what was there before is kept beside it" if done else "nothing is kept beside it", len(kept) == done, [k["name"] for k in kept])
    if done and one == "blog":
        ok("and is whole", database_sum(kept[0]["name"])["rows"] == json.loads(c.read(SUMS % "changed"))["databases"]["blog"]["rows"])
    ok("nothing half is left", halves() == [], halves())
    for k in kept:
        c.job("delete the kept one", "restore", "kept/%s/delete" % k["id"], {"name_confirmation": k["name"] or "redis", "owner_password": owner()})


def wait_for(what, limit):
    end = time.time() + limit
    while time.time() < end:
        if what():
            return True
        time.sleep(1)
    return False


def restore_it():
    """The large database from the backup with the gigabytes, in the place of the present one."""
    status, data, _ = call("POST", "/backups/restore", {"backup_id": made()["good"], "what": "database", "database": LARGE, "way": "replace", "owner_password": owner()})
    return status, data


def fill(leave):
    """Takes the free space but for so many bytes, as a log that runs over does."""
    subprocess.run(["fallocate", "-l", str(free() - leave), FILLER], check=True)
    ok("something else fills the disk: %s are free" % size(free()), abs(free() - leave) < 256 << 20)


def full_disk():
    """The room is gone before a restore and a backup begin, and in the middle of each."""
    before = [b["id"] for b in c.backups()["backups"]]
    try:
        fill(GB)
        status, data = restore_it()
        said = (data.get("error") or {}).get("fields") or {}
        run = {}
        if status == 202:
            run = Watch("restore", data["id"], 300).run
            said = {"reason": run["failed"], **{k: run[k] for k in ("need_bytes", "free_bytes")}}
        ok("a restore without room does not begin, and the page says how much it needs", said.get("reason") == "no_space" and int(said["need_bytes"]) > 5 * GB and int(said["free_bytes"]) < GB + (64 << 20), (status, said))  # other programs give a little back meanwhile
        run = Watch("backup", start_backup("a backup without room"), 300).run
        ok("it does not begin, and the page says how much it needs", run["failed"] == "disk_full" and run["need_bytes"] > run["free_bytes"], {k: run[k] for k in ("failed", "step", "need_bytes", "free_bytes")})
        os.remove(FILLER)

        status, data = restore_it()
        ok("a restore with room begins", status == 202, why(status, data))
        middle(largest_new, GB)
        fill(300 << 20)
        run = Watch("restore", data["id"], 600).run
        ok("it ends when the room goes, and the page says why", run["failed"] == "no_space", {k: run[k] for k in ("failed", "detail", "step", "need_bytes", "free_bytes")})
        ok("nothing half is left in PostgreSQL", halves() == [], halves())
        os.remove(FILLER)

        new = start_backup("a backup with room")
        middle(half_set, 150 << 20)
        fill(100 << 20)
        w = Watch("backup", new, 600)
        run = w.run
        ok("it ends when the room goes, and the page says why", run["failed"] == "disk_full", {k: run[k] for k in ("failed", "step", "need_bytes", "free_bytes", "backup_id")})
        ok("PostgreSQL always has a little room, for without any it stops", w.lowest > 32 << 20, size(w.lowest))
    finally:
        if os.path.exists(FILLER):
            os.remove(FILLER)
    ok("no half backup is on the disk", halves() == [], halves())
    there = c.backups()["backups"]
    ok("every backup from before is still in the list", [b["id"] for b in there if b["id"] in before] == before, (len(before), len(there)))
    # The small databases may have fitted. Then the list says what the new one is without.
    new = [{"missing": [m["name"] for m in b["missing"]], "without": [g["part"] for g in b["without"]]} for b in there if b["id"] not in before]
    ok("a new one says what did not fit", all(LARGE in b["missing"] or "redis" in b["without"] for b in new), new)
    note("the new one: %s" % (new or "none"))
    bad, number = whole_sets()
    ok("and all %d files in them are whole" % number, number > 0 and not bad, bad)
    out = as_owner("blog", "create table later (n int); insert into later values (1); drop table later;", way="pooled")
    ok("the projects still write", out == "", out)
    try:  # one that could not save refuses every write
        out = Redis().do("SET", "blog_cache:after", "the backup")
    except RuntimeError as e:
        out = e
    ok("and Redis still takes a key", out == b"OK", out)
    same("mistake", said="is what it was before the disk was full")


def restore_large():
    """The next try, in place of the present one, while others work on."""
    status, data = restore_it()
    if not ok("restore %s once more: the page takes it" % LARGE, status == 202, why(status, data)):
        return
    w = Watch("restore", data["id"], 1500)
    ok("the database of %s is back, %d s" % (size(int(sql("select pg_database_size('%s')" % LARGE))), w.took), w.run["failed"] == "" and not w.run["left_count"], {k: w.run.get(k) for k in ("failed", "detail", "need_bytes", "free_bytes", "left_out")})
    ok("the page answered all the time", w.slowest < 10, "%.1f s" % w.slowest)
    kept = [k for k in w.page["kept"] if k["of"] == LARGE]
    ok("the one with the mistake is kept beside it", len(kept) == 1, [k["name"] for k in w.page["kept"]])
    same("full", LARGE, said="is again what the backup had")
    same("mistake", "shop", "blog", "redis", said="was not touched by it")
    for k in kept:
        status, data, _ = call("POST", "/backups/kept/%s/delete" % k["id"], {"name_confirmation": k["name"], "owner_password": owner()})
        ok("delete the kept one", status == 202, why(status, data))
        Watch("restore", data.get("id"), 300)
    ok("it is gone", c.backups()["kept"] == [])


def mistake():
    """Somebody destroys data in the large database, and the others go on working."""
    out = as_owner(LARGE, "delete from orders where id % 10 = 0 and id < 400000; drop table files; create table wrong (n int); insert into wrong values (1);")
    ok("somebody makes a mistake in " + LARGE, out == "", out)
    out = as_owner("blog", "insert into visits values ('2026-12-01', '/written/after/the/backup', 1)")
    ok("and the others go on working", out == "", out)
    Redis().do("SET", "blog_cache:after", "the backup")


# --- the file ---

def ticket(password):
    newest = c.backups()["backups"][0]
    status, data, _ = call("POST", "/backups/%s/download" % newest["id"], {"file_password": password, "owner_password": owner()})
    return (newest, data) if ok("ask for the file", status == 200, why(status, data)) else (newest, None)


def get(path):
    c1 = http.client.HTTPConnection(c.HOST, timeout=300)
    c1.request("GET", "/api/v1/backups/download/" + path, headers={"Cookie": c.cookie})
    return c1, c1.getresponse()


def download_cut():
    """The line breaks in the middle of a download. A download cannot go on where it stopped, so the owner asks once more."""
    newest, data = ticket("only-for-the-broken-one")
    if data is None:
        return
    conn, r = get(data["ticket"])
    got, wanted = 0, data["size_bytes"] // 3
    while got < wanted and (block := r.read(1 << 20)):
        got += len(block)
    conn.sock and conn.sock.close()
    r.close()
    ok("the line breaks after %s of %s" % (size(got), size(data["size_bytes"])), got < data["size_bytes"], got)
    time.sleep(3)
    ok("a broken download does not count as one", (c.backups()["downloaded"] or {}).get("backup_id") != newest["id"], c.backups()["downloaded"])
    ok("the audit log has it as failed", any(e["action"] == "backup.download" and e["outcome"] == "failure" for e in events(100)), [e["outcome"] for e in events(100) if e["action"] == "backup.download"][:3])
    conn, r = get(data["ticket"])
    r.read()
    ok("its ticket does not work a second time", r.status in (403, 404, 409, 410), r.status)


def download(path):
    start = time.time()
    c.download(path)
    ok("the file has %s, %d s" % (size(os.path.getsize(path)), time.time() - start), os.path.getsize(path) == c.backups()["backups"][0]["file_bytes"], c.backups()["backups"][0]["file_bytes"])
    ok("a whole download counts", (c.backups()["downloaded"] or {}).get("backup_id") == c.backups()["backups"][0]["id"], c.backups()["downloaded"])
    ok("another account of this server cannot read the backup", run_as("nobody", ["ls", SETS])[0] != 0)


def run_as(user, command):
    r = subprocess.run(["runuser", "-u", user, "--", *command], capture_output=True, text=True, cwd="/")
    return r.returncode, r.stdout + r.stderr


# --- the first page of a new server ---

PAGE = HERE + "/page.json"


def page(method, path, body=None, key=None, raw=None, cut=None):
    """The first page has no session, only the key for this one file."""
    conn = http.client.HTTPConnection(c.HOST, timeout=130)
    head = {"Origin": c.ORIGIN, "Content-Type": "application/octet-stream" if raw is not None else "application/json"}
    if key:
        head["X-Redgres-Upload"] = key
    if cut:  # half of the piece, and then the line is gone
        conn.putrequest(method, "/api/v1" + path)
        for name, value in {**head, "Content-Length": str(len(raw))}.items():
            conn.putheader(name, value)
        conn.endheaders()
        conn.send(raw[:cut])
        time.sleep(0.5)
        conn.sock.close()
        return 0, {}
    conn.request(method, "/api/v1" + path, raw if raw is not None else None if body is None else json.dumps(body), head)
    r = conn.getresponse()
    data = r.read()
    return r.status, json.loads(data or b"{}") if data[:1] in (b"{", b"") else {}


def upload(path):
    """The first page sends the file with the link of the installation. The line breaks in the middle of a piece."""
    token = sys.stdin.read().strip()
    whole, start = os.path.getsize(path), time.time()
    status, data = page("POST", "/setup/file", {"token": token, "name": "from-the-old-server.age", "size_bytes": whole})
    if not ok("the first page takes the file", status == 200 and data.get("key"), why(status, data)):
        return
    key, piece, got, broken = data["key"], data["piece_bytes"], 0, False
    keep(PAGE, {"key": key})
    with open(path, "rb") as f:
        while got < whole:
            f.seek(got)
            block = f.read(piece)
            if not broken and got > whole // 2:
                broken = True
                page("PUT", "/setup/file?offset=%d" % got, key=key, raw=block, cut=len(block) // 2)
                time.sleep(2)
                status, data = page("GET", "/setup/file", key=key)
                ok("the line breaks at %s of %s, and only whole pieces count" % (size(got), size(whole)), status == 200 and data["received_bytes"] == got and data["state"] == "sending", (status, data.get("received_bytes"), got))
                status, data = page("PUT", "/setup/file?offset=%d" % (got + piece), key=key, raw=block)
                ok("a piece that does not fit is refused", status == 409, why(status, data))
                status, data = page("POST", "/setup/file", {"token": token, "name": "from-the-old-server.age", "size_bytes": whole})
                ok("the same file goes on where it was", status == 200 and data["received_bytes"] == got, (status, data.get("received_bytes"), got))
                key = data.get("key") or key
                keep(PAGE, {"key": key})
                continue
            status, data = page("PUT", "/setup/file?offset=%d" % got, key=key, raw=block)
            if status != 200:
                ok("send the file", False, why(status, data))
                return
            got = data["received_bytes"]
    status, data = page("GET", "/setup/file", key=key)
    ok("the file of %s is on the new server, %d s" % (size(whole), time.time() - start), status == 200 and data["state"] == "complete" and data["received_bytes"] == whole, (status, data.get("state")))
    note("on the disk: %s free" % size(free()))


def bad_files(path):
    """Files that are no whole backup, before the right one. The page takes them; root types the command and is told."""
    token, whole, photo = sys.stdin.read().strip(), os.path.getsize(path), HERE + "/photo.jpg"
    with open(photo, "wb") as f:
        f.write(b"\xff\xd8\xff\xe0" + os.urandom(3 << 20))
    here = lambda: (sql("select string_agg(datname, ' ' order by datname) from pg_database"), sql("select string_agg(rolname, ' ' order by rolname) from pg_roles"), keys_sum(), users_sum())
    before = here()
    for number, (name, source, size, bit, says) in enumerate((
            ("a file with one changed bit near its end", path, whole, int(whole * 0.97), "The file is damaged"),
            ("the first part of a file", path, 200 << 20, None, "The file is cut off"),
            ("a photo", photo, os.path.getsize(photo), None, "This is not a backup file of Redgres"))):
        status, data = page("POST", "/setup/file", {"token": token, "name": "bad-%d.age" % number, "size_bytes": size})
        if not ok("the first page takes " + name, status == 200, why(status, data)):
            continue
        key, got, piece = data["key"], data["received_bytes"], data["piece_bytes"]
        with open(source, "rb") as f:
            while status == 200 and got < size:
                f.seek(got)
                block = bytearray(f.read(min(piece, size - got)))
                if bit is not None and got <= bit < got + len(block):
                    block[bit - got] ^= 1
                status, data = page("PUT", "/setup/file?offset=%d" % got, key=key, raw=bytes(block))
                got = data.get("received_bytes", got)
        r = subprocess.run(["bash", "-c", "cat file.pass owner.pass | %s restore --yes" % BINARY], cwd=HERE, capture_output=True, text=True, stdin=subprocess.DEVNULL)
        said = " ".join((r.stdout + r.stderr).split())
        ok("the command refuses it: " + says, r.returncode != 0 and says in said, (r.returncode, said[-200:]))
        now = here()
        ok("and nothing of it is on the server", now == before, [i for i in range(4) if now[i] != before[i]])
    os.remove(photo)


def setup_file():
    status, data = page("GET", "/setup/file", key=json.loads(c.read(PAGE))["key"])
    return data if status == 200 else {"state": "no answer", "why": why(status, data)}


def restore_all(ms):
    """Root types the command of the page. Its window may be closed: the job goes on. The power goes while Redis
    gets its data, which come first."""
    with open(HERE + "/restore.log", "w") as log:
        subprocess.Popen(["bash", "-c", "cat file.pass owner.pass | %s restore --yes" % BINARY], cwd=HERE, stdout=log, stderr=log, stdin=subprocess.DEVNULL, start_new_session=True)
    power_goes(lambda now: now.get("what") == "everything", "redis", ms)


def goes_on(wanted="1024"):
    """By itself, after the reset. Returns in the middle of the large database."""
    if not middle(largest_new, int(wanted) << 20, 900):
        note("the page: %s" % {k: setup_file().get(k) for k in ("state", "step", "done", "total", "failed")})
        return
    now = setup_file()
    ok("the page of the new server says what is done", now["state"] == "restoring" and now["step"] == "databases", {k: now.get(k) for k in ("state", "step", "done", "total")})
    note("the page: %s, %s of %s" % (now.get("step"), now.get("done"), now.get("total")))


def restored(limit="2400"):
    """After the reset the job goes on by itself. Until it is through, no database is there half."""
    start, was, seen, steps, bad = time.time(), json.loads(c.read(SUMS % "full"))["databases"], {}, [], []
    now, silent = {}, 0
    while time.time() - start < int(limit):
        time.sleep(1)
        try:
            now, silent = setup_file(), 0
        except OSError:
            silent += 1
            continue
        said = "%s %s of %s" % (now.get("step") or now["state"], now.get("done"), now.get("total"))
        if not steps or steps[-1][0] != said:
            steps.append((said, time.time() - start))
        if now["state"] in ("done", "failed"):
            break
        try:
            for name in projects():
                if name in was and name not in seen:
                    seen[name] = database_sum(name)["rows"] == was[name]["rows"]
        except (RuntimeError, subprocess.TimeoutExpired):
            pass  # PostgreSQL does not answer yet, or the restore works on it
    note("the page: " + ", ".join("%s after %d s" % x for x in steps))
    ok("the restore of everything went on by itself after the power cut, %d s" % (time.time() - start), now.get("state") == "done" and not now.get("failed") and not now.get("left_count") and not now.get("parts") and
       all(not d["failed"] for d in now.get("databases", [])) and len(now.get("databases", [])) == len(was) + 1, {k: now.get(k) for k in ("state", "step", "failed", "parts", "left_count")})
    ok("no database could be seen half on the way", all(seen.values()), [d for d in seen if not seen[d]])
    note("seen on the way: " + (", ".join(sorted(seen)) or "none"))


def moved():
    """The new server has all of the old one: its rows, keys, users, account and records."""
    came_back()
    # The password of the administrator of Redis, default, belongs to the server (BACKUP_RECOVERY.md 8.4).
    same("full", but=("default",), said="is what it was on the old server")
    first, last = made()["moves"]
    one, two, moves, number = (int(x) for x in as_owner(BUSY, "select (select amount from accounts where id = 1), (select amount from accounts where id = 2), (select coalesce(sum(amount), 0) from moves), (select count(*) from moves)").split("|"))
    ok("%s has one state of the time of the backup: %d moves, all of them whole" % (BUSY, number), one + two == 1000000 and two == moves == number * 7 and first <= number <= last, (one, two, moves, number, first, last))
    ok("nothing half is left", halves() == [], halves())
    for name in made()["databases"]:
        for way in ("direct", "pooled"):
            out = rows_of(name, way)
            ok("the old address of %s works here, %s" % (name, way), out.isdigit(), out)
    old = json.loads(c.read(HERE + "/events.json"))
    here = {(e["created_at"], e["action"], e["target"], e["outcome"], e["actor"], e["client_ip"]) for e in events(100000)}
    gone = [e for e in old if tuple(e) not in here]
    ok("all %d actions of the old server are in the audit log" % len(old), old and not gone, "%d are missing, such as %s" % (len(gone), [e[1] for e in gone[:3]]))
    ok("and the restore stands there, too", happened("backup.restore.everything", "") or any(e["action"] == "backup.restore.everything" for e in events(500)))


def records():
    """What the audit log had when the last backup of the old server began."""
    began = when(c.backups()["backup"]["started_at"])
    keep(HERE + "/events.json", [[e[k] for k in ("created_at", "action", "target", "outcome", "actor", "client_ip")] for e in events(100000) if when(e["created_at"]) < began])


def when(text):
    """Seconds. The API leaves out the zeros at the end of a fraction."""
    whole, _, rest = text.rstrip("Z").partition(".")
    return calendar.timegm(time.strptime(whole, "%Y-%m-%dT%H:%M:%S")) + float("0." + (rest or "0"))


if __name__ == "__main__":
    command, rest = sys.argv[1], sys.argv[2:]
    steps = {f.__name__.replace("_", "-"): f for f in (
        small, large, remember, same, exchange, after_exchange, begin, after_backup, after_test, large_backup, download_cut, download, records, mistake, after_restore, full_disk, restore_large, moved)}
    alone = {f.__name__.replace("_", "-"): f for f in (bad_files, upload, restore_all, goes_on, restored)}  # on a server without an account
    if command in alone:
        alone[command](*rest)
        sys.exit()
    c.care() if command in ("after-backup", "after-test", "after-restore", "after-exchange", "moved") else c.sign_in()
    if command == "first-backup":
        back_up("the first backup", whole=False)
    else:
        steps[command](*rest)
