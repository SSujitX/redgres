#!/usr/bin/env python3
# The ports of the console on the virtual machine (ADR-038), as root, about 20 seconds.
# usage: ports.py         an account without rights tries to take them while the console restarts,
#                         is stopped, and does not start; and what becomes of the requests
#        ports.py watch   asks the console until SIGTERM, then says how long it did not answer
# Prints one line "ok ..." or "not ok ..." for each check.
import json, os, signal, socket, subprocess, sys, time
import urllib.request

CONSOLE = 8790
PORTS = {"console": CONSOLE, "pgadmin": 5050, "redisinsight": 5540, "setup": 8989}
FREE = 8791  # nobody has this one, so it says whether the attempts are any good
BROKEN = "/run/systemd/system/redgres.service.d/broken.conf"


def check(name, want, got):
    print(f"ok     {name}" if want == got else f"not ok {name}: {str(got)[:400]}", flush=True)


def systemctl(*args):
    return subprocess.run(["systemctl", *args], capture_output=True, text=True).stdout.strip()


# The state of the answer, or why there was none.
def ask(timeout=30):
    try:
        with urllib.request.urlopen(f"http://127.0.0.1:{CONSOLE}/api/v1/healthz", timeout=timeout) as answer:
            answer.read()
            return answer.status
    except Exception as problem:
        return str(getattr(problem, "reason", problem))


# Asks in a process of its own, so that it can wait while the console is away.
def ask_beside():
    program = "import sys; sys.path.insert(0, sys.argv[1]); import ports; print(ports.ask())"
    return subprocess.Popen([sys.executable, "-c", program, os.path.dirname(os.path.abspath(__file__))], stdout=subprocess.PIPE, text=True)


# In every way that a program has: each address, IPv4 and IPv6, and with the options that share a
# port or belong to one network card.
def thief(ready):
    os.setgroups([])
    os.setgid(65534)
    os.setuid(65534)
    ways = [(socket.AF_INET, "127.0.0.1", ()), (socket.AF_INET, "0.0.0.0", ()), (socket.AF_INET, "127.0.0.1", (socket.SO_REUSEPORT, 1)),
            (socket.AF_INET, "127.0.0.1", (socket.SO_BINDTODEVICE, b"lo")), (socket.AF_INET6, "::", ()), (socket.AF_INET6, "::ffff:127.0.0.1", ())]
    tries, took, on = 0, {}, [True]
    signal.signal(signal.SIGTERM, lambda *_: on.clear())
    os.write(ready, b"x")
    while on:
        for port in [*PORTS.values(), FREE]:
            for family, address, option in ways:
                tries += 1
                with socket.socket(family) as s:
                    try:
                        s.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
                        if option:
                            s.setsockopt(socket.SOL_SOCKET, *option)
                        if family == socket.AF_INET6:
                            s.setsockopt(socket.IPPROTO_IPV6, socket.IPV6_V6ONLY, 0)
                        s.bind((address, port))
                        s.listen()
                        took[port] = took.get(port, 0) + 1
                    except OSError:
                        pass
    return tries, took


def attempts():
    thieves = []
    for _ in range(2):
        back, out = os.pipe()
        waits, ready = os.pipe()
        pid = os.fork()
        if pid == 0:
            os.write(out, json.dumps(thief(ready)).encode())
            os._exit(0)
        os.close(out)
        os.read(waits, 1)
        thieves.append((pid, back))
    return thieves


def caught(thieves):
    tries, took = 0, {}
    for pid, back in thieves:
        os.kill(pid, signal.SIGTERM)
        some, ports = json.loads(os.read(back, 65536))
        os.waitpid(pid, 0)
        tries += some
        for port, times in ports.items():
            took[int(port)] = took.get(int(port), 0) + times
    return tries, took


def held():
    return [name for name in PORTS if systemctl("is-active", f"redgres-{name}.socket") == "active"]


def main():
    check("root holds every port of the console", list(PORTS), held())
    thieves = attempts()
    asked = []
    for _ in range(8):
        restart = subprocess.Popen(["systemctl", "restart", "redgres.service"])
        time.sleep(0.2)
        asked.append(ask_beside())
        restart.wait()
        ask()
    check("a request during each of 8 restarts is answered", ["200"] * 8, [one.communicate()[0].strip() for one in asked])

    systemctl("stop", "redgres.service")
    check("while the console is stopped a request waits", True, "timed out" in str(ask(2)))
    waits = ask_beside()
    time.sleep(1)
    check("and does not start it", "inactive", systemctl("is-active", "redgres.service"))
    systemctl("start", "redgres.service")
    check("the request that waited is answered after the start", "200", waits.communicate()[0].strip())

    os.makedirs(os.path.dirname(BROKEN), exist_ok=True)
    with open(BROKEN, "w") as file:
        file.write("[Service]\nExecStart=\nExecStart=/bin/false\n")
    try:
        systemctl("daemon-reload")
        systemctl("restart", "redgres.service")
        waits = ask_beside()
        time.sleep(8)
        check("root keeps the ports of a console that does not start", list(PORTS), held())
    finally:
        os.remove(BROKEN)
        systemctl("daemon-reload")
        systemctl("restart", "redgres.service")
    check("who asked in that time is answered when it does", "200", waits.communicate()[0].strip())

    tries, took = caught(thieves)
    check(f"an account without rights took none of the ports in {tries} attempts", [], [port for port in took if port != FREE])
    check("but one that nobody holds", True, took.get(FREE, 0) > 0)
    check("the console got all of them, and opened none itself", "0", subprocess.run(
        "journalctl --namespace=+redgres -q -o cat -u redgres.service --since -60s | grep -c 'root does not hold'", shell=True, capture_output=True, text=True).stdout.strip())


class Over(BaseException):
    pass


def over(*_):
    raise Over


def watch():
    signal.signal(signal.SIGTERM, over)
    last, longest, answers, refused = time.monotonic(), 0.0, 0, 0
    try:
        while True:
            if ask(300) == 200:
                answers += 1
                now = time.monotonic()
                longest, last = max(longest, now - last), now
            else:
                refused += 1
            time.sleep(0.05)
    except Over:
        longest = max(longest, time.monotonic() - last)
    print(f"       the console did not answer for {longest:.1f} s at most; {answers} requests were answered, {refused} were not")


if __name__ == "__main__":
    watch() if sys.argv[1:] == ["watch"] else main()
