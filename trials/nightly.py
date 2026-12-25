"""nightly.py BUILD: copy.sh copies a project with an accepted stage, a ticket and a review at work and a merge under way. Everything is
deleted and restored: code and records are the same, and production goes on to its end. ssh is a stand-in that works on
a folder in place of srv1; df and date say what the scenario wants. Nothing is installed. It needs BUILD and macOS, and a minute."""
import hashlib
import json
import plistlib
import re
import shutil
import sqlite3
import subprocess
import sys
import time

from kit import HERE, REPO, answer, command, kill, planning, trial

STAGES = [{"Stage": "one", "Criteria": "c"}, {"Stage": "two", "Criteria": "c", "Requires": ["one"]}]
TICKETS = [{"Ticket": f"ticket-{n}", "Stage": s, "Title": f"Ticket {n}", "Description": "d", "Size": "small"}
           for n, s in (("done", "one"), ("at-work", "two"), ("merging", "two"))]


def implementer(order):
    ticket = order["Ticket"]
    yield f"echo fine > {ticket}.txt; git add .; git commit -qm '{ticket} is made'"
    if ticket == "ticket-at-work":
        yield f"touch '{t.folder}/working'; until test -e '{t.folder}/go-on'; do sleep 0.1; done"
    if ticket == "ticket-merging":                      # its check waits
        yield f"touch '{t.folder}/hold'"
    told = ""
    while '"merged"' not in told:                       # cut off, an agent asks again
        told = yield command("dev submit", Changes="c", Verification="v")


def reviewer(order):
    job = {k: order[k] for k in ("Job", "Kind", "Accepted", "Stage", "Revision", "IntegratedVersion")}
    if order["Kind"] == "code-review":
        yield f"until test -e '{t.folder}/go-on'; do sleep 0.1; done"
    answer((yield command(f"gui2 review record {HERE}", **job, Evidence="looked")))


def coordinator(order):
    while True:
        told = yield
        for stage, design, version in re.findall(r"Everything planned for stage (\S+) of design (\w+) is on main, the last of it at (\w+)", told):
            answer((yield command(f"gui2 assess {HERE}", Stage=stage, Revision=design, IntegratedVersion=version, Evidence="seen")))
        assert "could not be reached" not in told, told


def stand_in(name, text):
    (tools / name).write_text(f"#!/bin/sh\n{text}\n")
    (tools / name).chmod(0o700)


def copy(when, *args):
    """What copy.sh does at that moment, or with these arguments."""
    (t.folder / "now").write_text(when)
    return subprocess.run(["/bin/sh", REPO / "copy.sh", *args], env=t.env | {"PATH": f"{tools}:/usr/bin:/bin:/usr/sbin:/sbin"},
                          capture_output=True, text=True)


def says():
    return (share / "copy.txt").read_text().splitlines()


def good(night):
    done = copy(f"{night} 03:10")
    assert done.returncode == 0 and says() == [f"last good copy: {night}"], (done, says())


def fails(night, why, last):
    before = nights()
    done = copy(f"{night} 03:10")
    assert done.returncode and says() == [f"last good copy: {last}", f"failed {night} 03:10: {why}"], (done, says())
    assert nights() == before, nights()


def nights():
    return sorted(p.name for p in nightly.iterdir()) if nightly.exists() else []


def tree(folder):
    return {str(p.relative_to(folder)): (p.stat().st_mode, p.stat().st_mtime_ns // 10**9, hashlib.sha256(p.read_bytes()).hexdigest())
            for p in sorted(folder.rglob("*")) if p.is_file()}


def state():
    """The code and the records that a copy has to have."""
    records = t.records()
    with sqlite3.connect(f"file:{records}/work.sqlite?mode=rw", uri=True) as db:
        rows = list(db.iterdump())
    return {"rows": rows, "refs": t.git("for-each-ref", cwd=t.authority), "tree": t.git("ls-tree", "-r", "main", cwd=t.authority),
            "sessions": tree(t.freehand / "sessions"), "setup": tree(share / "setup"), "documents": tree(t.project / ".gui2"),
            "revisions": tree(records / "revisions"), "bindings": [p.read_text() for p in (share / "projects").glob(".*.json")],
            "files": {p.name: p.read_text() for p in records.glob("se*.json")},
            "closed": {p.name: p.read_text() for p in records.glob("tickets/*.closed")}}


def differ(a, b):
    return [k for k in a if a[k] != b[k]]


def quiet():
    before = state()
    time.sleep(5)                                       # agents may still be ending their turns
    return not differ(before, state()) and before


with trial(sys.argv[1], planning(STAGES, TICKETS) | {"implementer": implementer, "coordinator": coordinator, "reviewer": reviewer}) as t:
    assert t.env["HOME"].startswith(f"{t.folder}/")     # copy.sh works on it
    share, tools = t.home / ".local/share/gui2", t.folder / "tools"
    srv1 = t.folder / "srv1"
    nightly = srv1 / "backups/gui2/nightly"
    for d in (tools, srv1, share / "setup", share / "claude"):
        d.mkdir()
    (share / "setup/look.py").write_text("print('look')\n")
    (share / "claude/login").write_text("a-secret-login")
    stand_in("ssh", f"""test ! -e '{t.folder}/away' || {{ echo 'ssh: connect to host srv1 port 22: Operation timed out' >&2; exit 255; }}
while test "$1" = -o; do shift 2; done
test "$1" = srv1 && shift && cd '{srv1}' && HOME='{srv1}' exec sh -c "$*" """)
    stand_in("date", f"""exec /bin/date -j -f '%Y-%m-%d %H:%M' "$(cat '{t.folder}/now')" "$@" """)
    # Free are 12 GB, or 1 GB for each night that is gone from those that the scenario has written here.
    stand_in("df", f"""free=12; test ! -e '{t.folder}/full' || free=$(($(cat '{t.folder}/full') - $(ls | wc -l)))
echo Filesystem 1024-blocks Used Available Capacity Mounted; echo "/dev/x 1 1 $((free * 1024 * 1024)) 1% /" """)
    (t.project / "check.sh").write_text(f"while test -e '{t.folder}/hold'; do sleep 0.1; done\n")
    t.git("commit", "-qam", "a check that can wait")
    t.begin(implementers=2)
    design = t.plan()
    t.until("stage one is accepted", lambda: t.sql("SELECT 1 FROM acceptances WHERE stage=?", f"design:{design}:one"))
    t.until("a ticket is at work", (t.folder / "working").exists)
    t.until("a merge is under way", lambda: t.sql("SELECT 1 FROM merges WHERE ticket='ticket-merging' AND joined<>''"))

    (t.records() / "tickets/other.closed").write_text("[]")     # only such a file says that a ticket works in the sandbox
    before = t.until("nothing changes", quiet)
    assert copy("2026-01-01 02:59").returncode == 0 and not (share / "copy.txt").exists() and not nightly.exists()
    (t.folder / "away").touch()
    fails("2025-12-30", "ssh: connect to host srv1 port 22: Operation timed out", "none since 2025-12-30")
    (t.folder / "away").unlink()
    (t.folder / "full").write_text("10")
    fails("2026-01-01", "less than 11 GB are free on srv1", "none since 2025-12-30")
    (t.folder / "full").unlink()
    good("2026-01-01")
    assert not differ(before, state()), differ(before, state())
    assert nightly.stat().st_mode & 0o777 == 0o700
    first = nightly / "2026-01-01"
    record, = (first / "projects").glob("*/")
    assert {p.name for p in first.iterdir()} == {"projects", "freehand", "setup"}
    assert [p.name for p in (first / "freehand").iterdir()] == ["sessions"]
    assert {re.sub("session-.*", "session", p.name) for p in record.iterdir()} == {
        "settings.json", "session", "revisions", "work.sqlite", "authority.bundle", ".gui2", "tickets"}
    assert [p.name for p in (record / "tickets").iterdir()] == ["other.closed"]      # and no folder of a ticket
    assert not [p for p in srv1.rglob("*") if p.is_file() and b"a-secret-login" in p.read_bytes()]
    print("away and full it failed and wrote nothing; then the copy was made, with what is named and nothing else")

    nightly.chmod(0o755)
    fails("2026-01-02", "nightly/ on srv1 is not for its own user alone", "2026-01-01")
    nightly.chmod(0o700)
    (nightly / "2026-01-01.part").mkdir()               # as one that was cut off
    for day in range(2, 9):
        good(f"2026-01-0{day}")
    assert nights() == [f"2026-01-0{day}" for day in range(2, 9)], nights()
    one, other = (nightly / f"2026-01-0{day}/setup/look.py" for day in (2, 8))
    assert one.stat().st_ino == other.stat().st_ino
    (t.folder / "full").write_text("14")                # 7 are there and 7 GB are free: 11 with 3 of them
    good("2026-01-09")
    assert nights() == [f"2026-01-0{day}" for day in (6, 7, 8, 9)], nights()
    (t.folder / "full").write_text("5")
    done = copy("2026-01-10 03:10")
    assert done.returncode and nights() == ["2026-01-09"] and says()[0] == "last good copy: 2026-01-09", (done, nights())
    print("seven stayed, unchanged files are shared, and for space the oldest went but never the last")

    agents, app = t.home / "Library/LaunchAgents", share / "app"
    app.mkdir()
    (app / "current").symlink_to(t.bin)
    stand_in("launchctl", f"""echo "$*" >> '{t.folder}/launchctl'; test "$1" = bootstrap""")
    assert copy("2026-01-10 12:00", "install").returncode == 0
    assert (share / "copy.sh").read_bytes() == (REPO / "copy.sh").read_bytes() and (share / "gui2-helper").exists()
    assert f"{agents}/local.gui2.copy.plist" in (t.folder / "launchctl").read_text().splitlines()[-1]
    program = plistlib.loads((agents / "local.gui2.copy.plist").read_bytes())["ProgramArguments"]
    assert program == [f"{share}/gui2-helper", f"{share}/copy.sh"], program
    helper = (share / "gui2-helper").stat()
    assert copy("2026-01-10 12:00", "install").returncode == 0
    again = (share / "gui2-helper").stat()              # another file would have to be allowed anew
    assert (again.st_ino, again.st_mtime_ns) == (helper.st_ino, helper.st_mtime_ns)
    (agents / "local.gui2.keeper.plist").write_text(f"{share}/gui2-helper")
    assert copy("2026-01-10 12:00", "remove").returncode == 0
    assert [p.name for p in agents.iterdir()] == ["local.gui2.keeper.plist"] and (share / "gui2-helper").exists()
    assert not list(share.glob("copy*")), list(share.glob("copy*"))
    print("install and remove leave what they should, with a stand-in for launchctl")

    refused = copy("2026-01-10 12:00", "restore", "2026-01-09")
    assert refused.returncode and "is there already" in refused.stderr and not differ(before, state()), refused
    kill(t.folder)
    authority = t.authority
    for gone in (share / "projects", share / "setup", t.freehand / "sessions", t.project, authority):
        shutil.rmtree(gone, ignore_errors=gone == authority)   # it can be in one of the others
    done = copy("2026-01-10 12:00", "restore", "2026-01-09")
    assert done.returncode == 0, done
    last, part = done.stdout.splitlines()[-1], "After the loss of this Mac"
    assert all(s in last for s in ("2026-01-09", str(t.project), f'"{part}"')) and "gui2 resume" not in last, last
    assert f"## {part}" in (REPO / "README.md").read_text().splitlines()
    after = state()
    assert not differ(before, after), differ(before, after)
    assert t.git("rev-parse", "HEAD") == t.git("rev-parse", "main", cwd=t.authority)
    print("everything was deleted and restored, the same as at the copy")
    (t.folder / "go-on").touch()
    (t.folder / "hold").unlink()
    t.run("gui2", "continue", t.project)
    for ticket in TICKETS:
        t.until(f"{ticket['Ticket']} is complete", lambda: t.complete(ticket["Ticket"]))
    t.until("stage two is accepted", lambda: t.sql("SELECT 1 FROM acceptances WHERE stage=?", f"design:{design}:two"))
    t.until("all reviews are recorded", lambda: len(t.sql("SELECT 1 FROM review_reports")) == 4)
    subjects = t.git("log", "--format=%s", "main", cwd=t.authority).splitlines()
    assert all(subjects.count(f"{ticket['Ticket']} is made") == 1 for ticket in TICKETS), subjects
    print("each agent went on where its last commit was, and production came to its end")

    t.until("nothing changes any more", quiet)
    (t.folder / "full").unlink()
    old = t.home / "old"                                # a resting project, first in turn, with records from before the table merges
    shutil.copytree(t.project / ".gui2", old / ".gui2")
    t.git("init", "-q", "-b", "main", cwd=old)
    older = share / "projects" / hashlib.sha256(str(old).encode()).hexdigest()
    shutil.copytree(t.records() / "revisions", older / "revisions")
    shutil.copy(t.records() / "settings.json", older)
    t.sql("VACUUM INTO ?", str(older / "work.sqlite"))
    with sqlite3.connect(older / "work.sqlite") as db:
        db.execute("DROP TABLE merges")
    (share / "projects/.gui2-0.json").write_text(json.dumps({"Name": "old", "Workspace": str(old)}))
    good("2026-01-11")
    assert {p.name for p in (nightly / "2026-01-11/projects" / older.name).iterdir()} == {
        "settings.json", "revisions", "work.sqlite", "authority.bundle", ".gui2"}
    refs = dict(line.split()[::-1] for line in t.git("for-each-ref", "--format=%(objectname) %(refname)", "refs/gui2").splitlines())
    trees = re.findall(r"^worktree (.*)\nHEAD (\w+)", t.git("worktree", "list", "--porcelain"), re.M)[1:]
    now = {f"refs/gui2/worktrees/{hashlib.sha256(path.encode()).hexdigest()}": commit for path, commit in trees}
    assert refs.keys() & now.keys(), (refs, now)        # a worktree that also has a ref, as after each restore
    bundle = nightly / "2026-01-11/projects" / record.name / "authority.bundle"
    copied = dict(line.split()[::-1] for line in t.git("bundle", "list-heads", bundle).splitlines())
    assert (refs | now).items() <= copied.items(), (refs, now, copied)
    (t.project / ".git").rename(t.project / "git")
    done = copy("2026-01-12 03:10")
    assert done.returncode and says() == ["last good copy: 2026-01-11", "failed 2026-01-12 03:10: and the repository exists."], (done, says())
    (t.project / "git").rename(t.project / ".git")
    print("a copy after the restore has every ref and worktree, one that cannot fetch them fails, and older records stop none")
