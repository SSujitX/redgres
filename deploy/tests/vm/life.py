#!/usr/bin/env python3
"""The owner at the page Server, and on a server without PgBouncer. Called by cycle-life.sh, as root.

usage: life.py clean | updates | restarts | memory | seed | direct | redis

Prints one line "ok ..." or "not ok ..." for each check, as console.py does.
"""
import os, sys, time

import console
from console import DB, REDIS_USER, ROLE, act, call, care, findings, note, ok, owner, psql, redis, run, save, saved, versions, why

SERVICES = {"postgresql": "PostgreSQL", "pgbouncer": "PgBouncer", "redis": "Redis", "redgres": "the console", "tunnel": "the tunnel"}


def lines(*command):
    return set(run(list(command)).splitlines())


def files(*folders):
    return {os.path.join(at, name) for folder in folders for at, _, names in os.walk(folder) for name in names if name.endswith((".deb", ".rpm"))}


def server():
    """What a clean-up could take, and what it must not touch."""
    return {
        "packages": {name for name in versions() if not name.startswith("gpg-pubkey")},
        "downloads": files("/var/cache/apt/archives", "/var/cache/dnf"),
        "images": lines("docker", "image", "ls", "--all", "--no-trunc", "--format", "{{.Repository}}:{{.Tag}} {{.ID}}"),
        "crashes": set(os.listdir("/var/crash")),
        "containers": lines("docker", "ps", "--all", "--format", "{{.Names}} {{.Image}}"),
        "volumes": lines("docker", "volume", "ls", "--quiet"),
        "networks": lines("docker", "network", "ls", "--format", "{{.Name}}"),
    }


def shown():
    """The last look: the plan, and what each part of the clean-up has."""
    state = care()["state"]
    return state["plan"], {part["part"]: part for part in state["clean"]}


def clean():
    forgotten, mine, downloaded = console.read(console.HERE + "/packages.test").split()
    r = act("check")
    if not ok("look for what can go", r["failed"] == "", r["failed"]):
        return
    plan, parts = shown()
    items = {name: parts[name]["items"] for name in ("downloads", "packages", "images", "crashes")}
    note("the page shows: " + "; ".join("%s: %s" % (name, " ".join(found)) for name, found in items.items()))
    ok("the package that nothing needs is on the list, and that of the owner is not", forgotten in items["packages"] and mine not in items["packages"], items["packages"])
    ok("the downloaded package is on it", any(name.startswith((downloaded + "_", downloaded + "-")) for name in items["downloads"]), items["downloads"])
    ok("both old images are, and none that the owner uses or gave a name", items["images"] == ["dpage/pgadmin4:0.0.1", "redis:0.0.1"], items["images"])
    ok("the report of the crash is, and no other file", items["crashes"] == ["_usr_bin_test.0.crash"], items["crashes"])
    wanted = {"plan": plan, "parts": list(items), "owner_password": owner()}
    status, data, _ = call("POST", "/server/care/clean", {**wanted, "owner_password": "not the password"})
    ok("a wrong password removes nothing", status == 403, why(status, data))
    r = act("clean", {**wanted, "plan": "0" * len(plan)})
    ok("nor does a plan that was not shown", r["failed"].startswith("409") or r["failed"] == "changed", r["failed"])
    before = server()
    r = act("clean", wanted)
    ok("the clean-up, %d s: %s things" % (r.get("took", 0), r.get("removed")), r["failed"] == "" and r["removed"] == sum(part["count"] for name, part in parts.items() if name in items), (r["failed"], r.get("removed")))
    now = server()
    gone = {name: before[name] - now[name] for name in before}
    ok("exactly the packages of the list are gone", {name.split(":")[0] for name in items["packages"]} == gone["packages"], gone["packages"])
    ok("exactly the downloads", set(items["downloads"]) == {os.path.basename(name) for name in gone["downloads"]}, gone["downloads"])
    ok("exactly the images", set(items["images"]) == {name.split(" ")[0] for name in gone["images"]}, gone["images"])
    ok("exactly the reports", set(items["crashes"]) == gone["crashes"], gone["crashes"])
    ok("every container, volume and network is there, and nothing is new", not (gone["containers"] | gone["volumes"] | gone["networks"]) and not any(now[name] - before[name] for name in now),
       {name: now[name] - before[name] for name in now})
    r = act("clean", wanted)
    ok("the same plan cannot be used again", r["failed"].startswith("409") or r["failed"] == "changed", r["failed"])
    _, parts = shown()
    ok("the page shows nothing more to remove", not [name for name in items if parts[name]["count"]], {name: parts[name]["items"] for name in items})


def updates():
    """Every update that the page shows, with those that restart PostgreSQL or Redis, and nothing else."""
    r = act("check")
    if not ok("look for updates", r["failed"] == "", r["failed"]):
        return
    state = care()["state"]
    wanted = {p["name"].split(":")[0]: p["to"] for p in state["packages"] if not p.get("image")}
    note("%d updates: %s" % (state["package_count"], " ".join(sorted(wanted))[:1500]))
    if not wanted:
        note("the system of this machine is up to date")
        return
    before = versions()
    r = act("update", {"plan": state["plan"], "scope": "all", "databases": True, "owner_password": owner()})
    ok("install %s updates, %d s" % (r.get("updated"), r.get("took", 0)), r["failed"] == "" and r["updated"] == state["package_count"], (r["failed"], r.get("updated"), state["package_count"]))
    now = versions()
    changed = {name for name in now if now[name] != before.get(name)}
    ok("exactly the packages of the list have another version", changed == set(wanted), sorted(changed ^ set(wanted))[:20])
    wrong = [name for name, to in wanted.items() if not {to, "0:" + to} & now.get(name, set())]
    ok("each has the version that was shown", not wrong, wrong[:10])
    ok("no package is gone", not set(before) - set(now), sorted(set(before) - set(now))[:10])


def marks():
    """Which process each service is, so that a restart shows."""
    of = lambda unit: run(["systemctl", "show", "-p", "MainPID,ExecMainStartTimestampMonotonic", "--value", unit]).split()
    postgres = next((line.split()[0] for line in run(["systemctl", "list-units", "--plain", "--no-legend", "--state=active", "postgresql*-*.service", "postgresql@*.service"]).splitlines()), "none")
    return {"postgresql": of(postgres), "pgbouncer": of("pgbouncer"), "redgres": of("redgres"), "tunnel": of("cloudflared-redgres"),
            "redis": run(["docker", "inspect", "-f", "{{.State.StartedAt}} {{.State.Pid}}", "redgres-redis"])}


def well(limit=60):
    """What does not work a while after a restart: every service answers, and nothing is reported as down."""
    start, bad = time.time(), ["no answer"]
    while bad and time.time() - start < limit:
        time.sleep(1)
        care()
        status, data, _ = call("GET", "/status")
        bad = [c["id"] + " " + c["state"] for c in data.get("components", []) if c["state"] not in ("ok", "not_configured")] if status == 200 else [why(status, data)]
        bad += [f for f in findings() if f.endswith("_down")]
    return bad


def restarts():
    """Each service that the page can restart: it is another process then, the others are the same, and all answer."""
    act("check")
    here = [s for s in care()["state"]["services"]]
    note("the page can restart " + ", ".join(SERVICES[s] for s in here))
    ok("all five are among them", set(here) == set(SERVICES), here)
    status, data, _ = call("POST", "/server/care/restart", {"service": "ssh", "owner_password": owner()})
    ok("no service that is not on the list", status == 400, why(status, data))
    status, data, _ = call("POST", "/server/care/restart", {"service": "redis", "owner_password": "not the password"})
    ok("and none with a wrong password", status == 403, why(status, data))
    for service in here:
        before = marks()
        r = act("restart", {"service": service, "owner_password": owner()})
        now = marks()
        ok("restart %s, %d s" % (SERVICES[service], r.get("took", 0)), r["failed"] == "" and now[service] != before[service], r["failed"])
        others = [SERVICES[name] for name in now if name != service and now[name] != before[name]]
        ok("  and nothing else", not others, others)
        bad = well()
        ok("  and every service answers", not bad, bad)
    # One that somebody has stopped comes back the same way.
    for service, stop in (("pgbouncer", ["systemctl", "stop", "pgbouncer"]), ("redis", ["docker", "stop", "redgres-redis"]),
                          ("tunnel", ["systemctl", "stop", "cloudflared-redgres"])):
        run(stop)
        r = act("restart", {"service": service, "owner_password": owner()})
        bad = well()
        ok("%s was stopped, and the page starts it again" % SERVICES[service], r["failed"] == "" and not bad, (r["failed"], bad))


def memory():
    before = marks()
    r = act("clean", {"plan": care()["state"]["plan"], "parts": ["memory"], "owner_password": owner()})
    ok("free the memory, %d MB" % ((r.get("freed_memory") or 0) >> 20), r["failed"] == "" and r["freed_memory"] > 0 and not r["removed"] and not r["freed"], (r["failed"], r.get("removed")))
    r = act("clean", {"plan": care()["state"]["plan"], "parts": ["memory"], "owner_password": owner()})
    ok("not twice within ten minutes", r["failed"] == "too_soon", r["failed"])
    ok("no service was restarted for it", marks() == before)


# --- a server without PgBouncer ---

def states():
    status, data, _ = call("GET", "/status")
    return {c["id"]: c["state"] for c in data.get("components", [])} if status == 200 else why(status, data)


def seed():
    """A project on such a server. Every page says that there is no PgBouncer, and none says that it is down."""
    found = states()
    ok("the overview says that there is no PgBouncer, and the rest answers", found.get("pgbouncer") == "not_configured" and found.get("postgres_direct") == found.get("redis") == "ok", found)
    ok("nothing is reported as down", not [f for f in findings() if f.endswith("_down")], findings())
    status, data, _ = call("GET", "/postgres/status")
    ok("so does the page PostgreSQL", status == 200 and data["pooled"]["state"] == "not_configured" and data["state"] == "ok", (data.get("pooled"), data.get("state")))
    status, data, _ = call("GET", "/postgres/access")
    ok("and access from other computers names one port", status == 200 and not data["access"].get("pooled_port") and data["access"].get("direct_port", "5432") == "5432", why(status, data))
    ok("the page Server has no PgBouncer to restart", "pgbouncer" not in care()["state"]["services"], care()["state"]["services"])
    r = act("restart", {"service": "pgbouncer", "owner_password": owner()})
    ok("and refuses it", r["failed"] != "", "it said yes")
    status, data, _ = call("POST", "/postgres/databases", {"database": DB, "owner": ROLE})
    if not ok("create a project database", status == 201, why(status, data)):
        sys.exit(1)
    pg = data["credential"]
    ok("it has the direct address and no pooled one", pg["urls"].get("direct") and not pg["urls"].get("pooled"), sorted(pg["urls"]))
    status, data, _ = call("POST", "/redis/users", {"username": REDIS_USER, "key_pattern": REDIS_USER + ":*", "preset": "cache-read-write"})
    if not ok("create a Redis user", status == 201, why(status, data)):
        sys.exit(1)
    # The checks of console.py read through the pooled address, and here is only one.
    urls = {"direct": pg["urls"]["direct"], "pooled": pg["urls"]["direct"]}
    save({"urls": urls, "password": pg["password"], "redis": {k: data["credential"][k] for k in ("username", "password")}})
    out = psql(urls["direct"], "create table items (id bigserial primary key, way text); insert into items (way) values ('direct'), ('pooled')")
    ok("write rows with it", out == "", out)
    out = redis("SET", REDIS_USER + ":greeting", "hello")
    ok("write a key into Redis", out == "OK", out)


def direct():
    out = psql(saved()["urls"]["direct"], "select string_agg(way, ' ' order by id) from items")
    ok("the rows are there", out == "direct pooled", out)
    ok("the overview still says that there is no PgBouncer", states().get("pgbouncer") == "not_configured", states())


# --- the update of Redis ---

def redis_version():
    return run(["sh", "-c", "docker exec redgres-redis redis-server --version | sed -E 's/.* v=([0-9.]+).*/\\1/'"])


def redis_update():
    """The page offers the newer Redis of the same series, and installs it with its keys and users."""
    redis("SET", REDIS_USER + ":greeting", "hello")
    r = act("check")
    offered = [p for p in care()["state"]["packages"] if p.get("image")]
    was = redis_version()
    if not ok("the page offers a newer Redis", r["failed"] == "" and len(offered) == 1 and offered[0]["from"] == was and offered[0]["to"] != was, (r["failed"], offered, was)):
        return
    note("Redis %s becomes %s, for security: %s" % (offered[0]["from"], offered[0]["to"], offered[0].get("security")))
    ok("it says that Redis restarts", offered[0].get("restarts") == ["redis"], offered[0].get("restarts"))
    before = marks()
    r = act("update", {"plan": care()["state"]["plan"], "scope": "all", "databases": True, "owner_password": owner()})
    ok("the update of Redis, %d s" % r.get("took", 0), r["failed"] == "" and redis_version() == offered[0]["to"], (r["failed"], redis_version()))
    ok("Redis was restarted", marks()["redis"] != before["redis"])
    out = redis("GET", REDIS_USER + ":greeting")
    ok("its key and its user are there", out == "hello", out)
    r = act("check")
    state = care()["state"]
    ok("nothing more to update for Redis", r["failed"] == "" and not [p for p in state["packages"] if p.get("image")], state["packages"][:1])
    old = [part for part in state["clean"] if part["part"] == "images"][0]
    ok("the image of before is on the list of what can go", old["count"] == 1 and old["items"][0].startswith("redis"), old["items"])
    r = act("clean", {"plan": state["plan"], "parts": ["images"], "owner_password": owner()})
    ok("and goes", r["failed"] == "" and r["removed"] == 1, (r["failed"], r.get("removed")))


if __name__ == "__main__":
    console.sign_in()
    {"clean": clean, "updates": updates, "restarts": restarts, "memory": memory, "seed": seed, "direct": direct, "redis": redis_update}[sys.argv[1]]()
