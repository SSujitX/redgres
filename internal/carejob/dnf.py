# The questions and actions of dnf.go, answered by the library of dnf 4 itself: what
# dnf prints is made for people. The last line of a question is its answer as JSON.
#
#   refresh                              fetch the lists
#   updates  SERVICE=PATTERN...          what they offer
#   resolve  NAME=VERSION...             what an installation of these does in all
#   offer    NAME...                     the same for the newest versions of new packages
#   download NAME=VERSION...
#   install  NAME=VERSION... -- NAME=FROM=TO...   the second list is all that may happen
#   count    NAME=VERSION...             how many are installed
#   unused   KERNEL PATTERN              what nothing needs; the pattern names what stays
#   remove   KERNEL PATTERN NAME=VERSION...
#
# Exit codes: 75 another program works with packages, 69 no server answers, 66 the lists
# do not have what offer was asked for, 65 something else would happen than was agreed,
# 28 the disk is full, 1 everything else.
import fcntl
import functools
import json
import re
import sys

import dnf
import dnf.callback
import dnf.exceptions
import dnf.lock
import dnf.repo
import dnf.rpm.transaction
import dnf.selector
import hawkey
import libdnf.transaction
import rpm

BUSY, OFFLINE, MISSING, CHANGED, FULL = 75, 69, 66, 65, 28


class Stop(Exception):
    pass


class Changed(Exception):
    pass


class Missing(Exception):
    pass


def alone():
    """Keeps every other program from changing packages until this one ends. rpm takes
    the same lock again for the transaction, which a process may do with its own. So
    nothing can come between what was read, what was compared and what is done."""
    lock = open("/var/lib/rpm/.rpm.lock", "r+")
    try:
        fcntl.lockf(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
    except BlockingIOError:
        print("another program installs packages")
        sys.exit(BUSY)
    return lock


def local(url):
    return url.startswith(("file:///", "/"))


class RepoKeys:
    """Lists can be signed too. As for packages, only a key that root put on this
    server counts."""

    def _confirm(self, id, userid, fingerprint, url, timestamp):
        return local(url)


class Downloads(dnf.callback.DownloadProgress):
    def end(self, payload, status, msg):
        if status is dnf.callback.STATUS_OK:
            print("Downloaded", payload)
        elif msg:
            print(payload, msg)


class Steps(dnf.callback.TransactionProgress):
    last = None

    def progress(self, package, action, ti_done, ti_total, ts_done, ts_total):
        now = (str(package), action)
        if now != self.last and action in dnf.transaction.ACTIONS and action != dnf.callback.PKG_VERIFY:
            print("%s %s (%s/%s)" % (dnf.transaction.ACTIONS[action], package, ts_done, ts_total))
        self.last = now

    def scriptout(self, msgs):
        if msgs:
            print(msgs.decode(errors="replace") if isinstance(msgs, bytes) else msgs)

    def error(self, message):
        print(message)


def own(repo):
    """The package servers of the system and of PostgreSQL."""
    return repo.id in ("baseos", "appstream", "extras", "crb") or repo.id.startswith("pgdg") or "postgresql.org/" in " ".join(repo.baseurl)


def start(repos=True, fresh=False):
    # Lists are fetched by refresh alone. The rest takes what is there, however old, so
    # that a plan stays the same until it is carried out.
    dnf.repo.Repo.DEFAULT_SYNC = dnf.repo.SYNC_TRY_CACHE if fresh else dnf.repo.SYNC_LAZY
    base = dnf.Base()
    conf = base.conf
    conf.read()
    conf.substitutions.update_from_etc(conf.installroot)
    conf.exit_on_lock = True
    conf.timeout, conf.retries = 20, 2
    conf.best = False  # one update that cannot be installed does not hold up the others
    conf.obsoletes = False
    # AlmaLinux 10 has a postgresql18-server of its own, with other paths and another
    # service, and a version that counts as newer than the one of PostgreSQL.
    conf.allow_vendor_change = False
    conf.install_weak_deps = False
    conf.installonly_limit = 0  # an update leaves the old kernels to the clean-up
    conf.clean_requirements_on_remove = False
    conf.keepcache = True  # dnf.go removes what it downloaded
    base.setup_loggers()
    base.args = ["redgres care:"] + sys.argv[1:2]  # for "dnf history"
    base.init_plugins()  # versionlock holds packages back
    base.pre_configure_plugins()
    if repos:
        base.read_all_repos()
    base.configure_plugins()
    for repo in base.repos.iter_enabled():
        repo._set_key_import(RepoKeys())
        repo.skip_if_unavailable = not own(repo)
    if not fresh:
        base.fill_sack(load_available_repos=repos)
    return base


def label(base, p):
    """The name, with the architecture when it is not the one of this server."""
    return p.name if p.arch in native(base) else p.name + "." + p.arch


def maker(p):
    return "" if p.vendor in (None, "<NULL>") else p.vendor


def native(base):
    return (base.conf.substitutions["arch"], base.conf.substitutions["basearch"], "noarch")


def find(base, query, name, version=None):
    query = query.filter(evr=version) if version else query
    found = [p for p in query.filter(name=name) if p.arch in native(base)]
    if not found and "." in name:
        name, _, arch = name.rpartition(".")
        found = list(query.filter(name=name, arch=arch))
    return sorted(found)


def kernels(base):
    """Packages of which several versions stand side by side."""
    return base._get_installonly_query(base.sack.query().installed())


def twins(base):
    """What an installation that was cut short left in two versions, oldest first."""
    query = base.sack.query().installed()
    found = query.duplicated().difference(kernels(base))
    return [sorted(p) for p in found._na_dict().values() if len(p) > 1]


def secure(old, new):
    """Whether a security update stands between the installed version and the new one."""
    for advisory in old.get_advisories(hawkey.GT):
        if advisory.type == hawkey.ADVISORY_SECURITY:
            for p in advisory.packages:
                if p.name == old.name and p.arch == new.arch and new.base.sack.evr_cmp(old.evr, p.evr) < 0 <= new.base.sack.evr_cmp(new.evr, p.evr):
                    return True
    return False


def steps(base):
    """What the transaction does with packages. When one of several versions goes, dnf
    also writes down why the others are here, and that entry has no package."""
    return [i for i in base.transaction or () if i.action != libdnf.transaction.TransactionItemAction_REASON_CHANGE]


def plan(base):
    """What the transaction would do. It must not take anything away."""
    rows = []
    installed = base.sack.query().installed()
    leftover = {p for pair in twins(base) for p in pair[:-1]}
    coming = {(i.pkg.name, i.pkg.arch) for i in steps(base) if i.action in dnf.transaction.FORWARD_ACTIONS}
    for item in steps(base):
        p = item.pkg
        if item.action in (dnf.callback.PKG_INSTALL, dnf.callback.PKG_UPGRADE, dnf.callback.PKG_REINSTALL, dnf.callback.PKG_OBSOLETE):
            before = find(base, installed, label(base, p))
            rows.append({
                "name": label(base, p), "from": before[-1].evr if before else "", "to": p.evr,
                "security": bool(before) and secure(before[0], p),
                "download": p.downloadsize, "bytes": p.installsize,
                "was": 0 if not before or before[-1] in kernels(base) else before[-1].installsize,
            })
        elif item.action in (dnf.callback.PKG_UPGRADED, dnf.callback.PKG_REINSTALLED):
            pass
        elif p not in leftover and (p.name, p.arch) not in coming:
            raise Stop("dnf would remove %s for an update" % p)
    return sorted(rows, key=lambda r: r["name"])


def upgrade(base):
    """Marks every update that replaces no other package."""
    while True:
        base.reset(goal=True)
        base.upgrade_all()
        base.resolve()
        greedy = [i.pkg for i in steps(base) if i.action in dnf.transaction.FORWARD_ACTIONS and any(o.name != i.pkg.name for o in base.goal.obsoleted_by_package(i.pkg))]
        if not greedy:
            return plan(base)
        base.sack.add_excludes(base.sack.query().filterm(pkg=greedy))


def updates(base, *services):
    found = upgrade(base)
    for service in services:
        service, _, pattern = service.partition("=")
        names = [r["name"] for r in found if re.fullmatch(pattern, r["name"].partition(".")[0])]
        for r in found:
            r.setdefault("restarts", [])
        if not names:
            continue
        # What dnf leaves out when these stay as they are cannot be installed without
        # them.
        hold = base.sack.query().available().filterm(name=[n.partition(".")[0] for n in names]).apply()
        base.sack.add_excludes(hold)
        without = {(r["name"], r["to"]) for r in upgrade(base)}
        base.sack.remove_excludes(hold)
        for r in found:
            if (r["name"], r["to"]) not in without:
                r["restarts"].append(service)
    names = {r["name"] for r in found}
    for pair in twins(base):
        if label(base, pair[-1]) not in names:
            found.append({"name": label(base, pair[-1]), "from": pair[-1].evr, "to": pair[-1].evr, "security": secure(pair[0], pair[-1]),
                          "restarts": [s.partition("=")[0] for s in services if re.fullmatch(s.partition("=")[2], pair[-1].name)]})
            names.add(found[-1]["name"])
    query = base.sack.query(flags=hawkey.IGNORE_REGULAR_EXCLUDES)
    makers = {(label(base, p), maker(p)) for p in query.installed()}
    held = {label(base, p) for p in query.upgrades() if (label(base, p), maker(p)) in makers}
    return {"packages": sorted(found, key=lambda r: r["name"]), "held": sorted(held - names)}


def want(base, wanted):
    """Marks these packages in these versions."""
    installed, offered = base.sack.query().installed(), base.sack.query().available()
    base.reset(goal=True)
    for name, version in wanted:
        here, there = find(base, installed, name), find(base, offered, name, version)
        if here and here[-1].evr == version:
            for old in here[:-1]:
                base.package_remove(old)
            if len(here) > 1 and there:
                base.package_reinstall(there[0])
        elif there:
            target = dnf.selector.Selector(base.sack)
            target.set(pkg=there)
            base.goal.install(select=target, optional=False)
        else:
            raise Changed("%s %s is not offered any more" % (name, version))
    base.resolve()
    return plan(base)


def offer(base, *names):
    """What installing these packages would do, each in the newest version that the lists
    have. Nothing else is asked of dnf: what is here stays as it is when that can be."""
    offered = base.sack.query().available()
    base.reset(goal=True)
    for name in names:
        there = find(base, offered, name)
        if not there:
            raise Missing("%s is not offered" % name)
        target = dnf.selector.Selector(base.sack)
        target.set(pkg=[p for p in there if p.evr == there[-1].evr])
        base.goal.install(select=target, optional=False)
    try:
        base.resolve()
        return plan(base)
    except (Stop, dnf.exceptions.DepsolveError) as e:
        raise Missing(e)


def inside(p):
    """What the downloaded file itself says it is."""
    h = p._header
    return h["name"], h["epoch"] or 0, h["version"], h["release"], "src" if h.isSource() else h["arch"]


def check(base, keys):
    """Every package must be here, signed with a key that this server trusts, and be what
    the list of the package server says. dnf believes that list, signed or not, and a
    signature only tells who made a file, not whether it is the one that was agreed. With
    keys it learns those that root put here for a package server."""
    for p in base.transaction.install_set:
        if not p.verifyLocalPkg():
            raise Stop("%s was not downloaded" % p)
        result, text = base.package_signature_check(p)
        if keys and result == 1 and all(local(url) for url in base.repos[p.repoid].gpgkey):
            base.package_import_key(p, fullaskcb=lambda key: True)
            result, text = base.package_signature_check(p)
        if result:
            raise Stop(text)
        name, epoch, version, release, arch = inside(p)
        if (name, epoch, version, release, arch) != (p.name, p.epoch, p.version, p.release, p.arch):
            raise Stop("the package server sent %s-%s%s-%s.%s in place of %s" % (name, "%s:" % epoch if epoch else "", version, release, arch, p))
    # A package names the ones it replaces, and rpm removes them, whether the list said so
    # or not.
    ts = dnf.rpm.transaction.TransactionWrapper()
    base.transaction._populate_rpm_ts(ts)
    known = {i.pkg.idx for i in steps(base) if i.action not in dnf.transaction.FORWARD_ACTIONS}
    more = sorted(e.NEVRA() for e in ts.ts if e.Type() == rpm.TR_REMOVED and e.DBOffset() not in known)
    if more:
        raise Stop("rpm would remove %s for this update, and the package server does not say so" % ", ".join(more))


def run(base):
    base.do_transaction(Steps())
    for item in base.transaction:
        if item.state == libdnf.transaction.TransactionItemState_ERROR:
            raise Stop("%s failed" % item)


def resolve(base, *wanted):
    return want(base, pairs(wanted))


def download(base, *wanted):
    want(base, pairs(wanted))
    base.download_packages(list(base.transaction.install_set), Downloads())
    check(base, True)


def install(base, *args):
    split = args.index("--")
    agreed = {tuple(a.split("=")) for a in args[split + 1:]}
    now = {(r["name"], r["from"], r["to"]) for r in want(base, pairs(args[:split]))}
    if now != agreed:
        raise Changed("not what was agreed any more: " + ", ".join(sorted(" ".join(p) for p in now ^ agreed)))
    check(base, False)
    run(base)


def count(base, *wanted):
    installed, n = base.sack.query().installed(), 0
    single = {p for pair in twins(base) for p in pair}
    for name, version in pairs(wanted):
        n += any(p not in single for p in find(base, installed, name, version))
    return n


def refresh(base):
    answered, lost = 0, []
    with dnf.lock.build_metadata_lock(base.conf.cachedir, True):
        for repo in base.repos.iter_enabled():
            repo._repo.expire()
            try:
                repo.load()
                answered += 1
                print("Fetched", repo.id)
            except dnf.exceptions.RepoError as e:
                print(e)
                full(e)
                lost.append(repo)
    # A dead server that somebody added must not keep this one from its updates.
    if lost and (not answered or any(own(r) for r in lost)):
        sys.exit(OFFLINE)


def erase(base, packages):
    """Marks these for removal and nothing else. It is false when others need them."""
    base.reset(goal=True)
    for p in packages:
        base.package_remove(p)
    try:
        base.resolve()
    except dnf.exceptions.DepsolveError:
        return False
    return all(i.action == dnf.callback.PKG_REMOVE for i in steps(base)) and {i.pkg for i in steps(base)} == set(packages)


def unused(base, running, pattern):
    installed = base.sack.query().installed()
    side = set(kernels(base))
    keep = [p for p in installed if p in side or p.name in base.conf.protected_packages or re.fullmatch(pattern, p.name)]
    idle = [p for p in installed._unneeded_extra_userinstalled(base.history.swdb, installed.filter(pkg=keep), debug_solver=False) if p not in keep]
    # Of the kernels the one that runs stays, and the two newest.
    versions = sorted({p.evr for p in side if re.fullmatch("kernel.*-core", p.name)}, key=functools.cmp_to_key(base.sack.evr_cmp))
    now = {p.evr for p in side if "%s-%s.%s" % (p.version, p.release, p.arch) == running}
    old = [p for p in side if now and p.evr in versions[:-2] and p.evr not in now]
    if old and not erase(base, idle + old):
        old = []
    if idle and not erase(base, idle + old):
        raise Stop("dnf would remove packages that this server needs")
    rows = [{"name": label(base, p), "version": p.evr, "bytes": p.installsize} for p in idle]
    rows += [{"name": str(p), "version": p.evr, "bytes": p.installsize} for p in old]
    return sorted(rows, key=lambda r: (r["name"], r["version"]))


def remove(base, running, pattern, *wanted):
    idle = {(r["name"], r["version"]) for r in unused(base, running, pattern)}
    chosen = []
    for name, version in pairs(wanted):
        found = [p for p in base.sack.query().installed().filter(evr=version) if name in (label(base, p), str(p))]
        if (name, version) not in idle or len(found) != 1:
            raise Changed("%s %s is needed or gone" % (name, version))
        chosen += found
    if not erase(base, chosen):
        raise Changed("dnf would do more than remove these packages")
    run(base)


def pairs(args):
    return [tuple(a.split("=", 1)) for a in args]


def full(e):
    if re.search(r"more space|No space left on device|Errno 28\b", str(e)):
        print(e)
        sys.exit(FULL)


def main(verb, *args):
    base = lock = None
    try:
        if verb in ("install", "remove"):
            lock = alone()
        base = start(repos=verb not in ("count", "unused", "remove"), fresh=verb == "refresh")
        answer = globals()[verb](base, *args)
        if answer is not None:
            print(json.dumps(answer))
    except dnf.exceptions.LockError as e:
        print(e)
        sys.exit(BUSY)
    except (dnf.exceptions.RepoError, dnf.exceptions.DownloadError) as e:
        full(e)
        print(e)
        sys.exit(OFFLINE)
    except Changed as e:
        print(e)
        sys.exit(CHANGED)
    except Missing as e:
        print(e)
        sys.exit(MISSING)
    except (Stop, OSError, dnf.exceptions.Error) as e:
        full(e)
        print(e)
        sys.exit(1)
    finally:
        if base is not None:
            base.close()


main(*sys.argv[1:])
