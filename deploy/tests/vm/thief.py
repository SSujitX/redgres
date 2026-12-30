#!/usr/bin/env python3
"""A program of another account takes the port of Redis and then that of PostgreSQL, while they do
not run. Nothing of Redgres may tell it anything, and the console has to say who it is. Called by
run.sh on this virtual machine, as root. About half a minute.

Prints one line "ok ..." or "not ok ..." for each check, and never what the program heard.
"""
import os, pwd, re, signal, socket, ssl, struct, subprocess, sys, threading, time, types

CERTIFICATE = "/tmp/thief.pem"
ACCOUNT = "nobody"


def take(port, out):
    """The program itself. For PostgreSQL it speaks TLS and asks for the password in clear."""
    answers = None
    if port == 5432:
        answers = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
        answers.load_cert_chain(CERTIFICATE)
    heard = []

    def serve(c):
        try:
            c.settimeout(5)
            while True:
                got = c.recv(4096)
                if not got:
                    return
                heard.append(got)
                if not answers:
                    c.sendall(b"+OK\r\n")
                elif got[4:8] == struct.pack("!i", 80877103):
                    c.sendall(b"S")
                    c = answers.wrap_socket(c, server_side=True)
                elif got[:1] != b"p":
                    c.sendall(b"R" + struct.pack("!ii", 8, 3))
        except OSError:
            pass

    calls = [0]

    def leave(*_):
        os.write(out, b"%d %d %s" % (calls[0], sum(map(len, heard)), b"".join(heard).hex().encode()))
        os._exit(0)

    signal.signal(signal.SIGTERM, leave)
    s = socket.socket()
    s.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
    s.bind(("127.0.0.1", port))
    s.listen(128)
    os.write(out, b"has it\n")
    while True:
        c, _ = s.accept()
        calls[0] += 1
        threading.Thread(target=serve, args=(c,), daemon=True).start()


if len(sys.argv) == 2:
    take(int(sys.argv[1]), 1)

HERE = os.path.dirname(os.path.abspath(__file__))
# console.py runs a command as soon as it is loaded, so only what stands before that is taken.
console = types.ModuleType("console")
with open(HERE + "/console.py", encoding="utf-8") as source:
    exec(compile(source.read().split("\ncommand, rest = ")[0], "console.py", "exec"), console.__dict__)
ok, run, call = console.ok, console.run, console.call


def status(part):
    """The state of a part and its reason, and those of the finding with the account."""
    _, data, _ = call("GET", "/status")
    state = next((c for c in data.get("components", []) if c["id"] == part[0]), {})
    params = next((f.get("params", {}) for f in data.get("findings", []) if f["id"] == part[1]), {})
    return " ".join((state.get("state", "none"), state.get("reason", ""), params.get("reason", ""), params.get("account", ""))).strip()


def until(part, want):
    for _ in range(40):
        got = status(part)
        if got.startswith(want):
            return True, got
        time.sleep(0.5)
    return False, got


def stolen(name, port, part, stop, start, meanwhile=lambda: None):
    """Stops the service, lets the program listen, and looks what the console says and it hears."""
    run(stop)
    # That account cannot read this file.
    with open(__file__, encoding="utf-8") as source:
        program = subprocess.Popen([sys.executable, "-c", source.read(), str(port)], stdin=subprocess.DEVNULL, stdout=subprocess.PIPE,
                                   user=ACCOUNT, group=pwd.getpwnam(ACCOUNT).pw_gid, extra_groups=[], cwd="/")
    took = program.stdout.readline() == b"has it\n"
    ok("another account takes the port of %s while it does not run" % name, took)
    ok("the console says that it is not %s, and whose program it is" % name, *until(part, "unavailable other_program other_program " + ACCOUNT))
    meanwhile()
    program.terminate()
    calls, size, heard = (program.communicate(timeout=10)[0].split(b" ") + [b"", b""])[:3]
    ok("the program was called and heard nothing", took and int(calls or 0) > 0 and size == b"0", "%s calls, %s bytes" % (calls.decode(), size.decode()))
    for secret in ("/etc/redgres/redis.pass", "/etc/redgres/postgres.pass"):
        ok("least of all what is in " + secret, took and console.read(secret).encode() not in bytes.fromhex(heard.decode()))
    run(start)
    ok("%s is back" % name, *until(part, "ok"))


def ask():
    """Every account can make PgBouncer ask PostgreSQL for a password, with a user that it does not know."""
    for user in ("nobody_knows", "nobody_knows_either"):
        out = run(["psql", "-w", "-XAtq", "host=127.0.0.1 port=6432 dbname=shop sslmode=require user=" + user, "-c", "select 1"], PGPASSWORD="x", PGCONNECT_TIMEOUT="5")
        ok("PgBouncer lets nobody in meanwhile", "error" in out.lower(), "somebody got in")


run(["openssl", "req", "-x509", "-newkey", "rsa:2048", "-nodes", "-subj", "/CN=db", "-days", "2", "-keyout", CERTIFICATE + ".key", "-out", CERTIFICATE])
with open(CERTIFICATE + ".key", encoding="ascii") as key, open(CERTIFICATE, "a", encoding="ascii") as both:
    both.write(key.read())
os.remove(CERTIFICATE + ".key")
os.chmod(CERTIFICATE, 0o644)

console.sign_in()
stolen("Redis", 6380, ("redis", "redis_down"), ["docker", "stop", "redgres-redis"], ["docker", "start", "redgres-redis"])
major = re.search(r"^postgres_cluster=(\d+)/main$", console.read("/etc/redgres/tls-targets"), re.M).group(1)
unit = ("postgresql-%s" if "almalinux" in console.read("/etc/os-release") else "postgresql@%s-main") % major
stolen("PostgreSQL", 5432, ("postgres_direct", "postgres_down"), ["systemctl", "stop", unit], ["systemctl", "start", unit], ask)
os.remove(CERTIFICATE)
ok("the key in Redis is still there", console.redis("GET", console.REDIS_USER + ":greeting") == "hello")
