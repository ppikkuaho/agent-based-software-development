"""records.py BUILD EARLIER: records that have lived, those of every project on this Mac, are opened and written by BUILD and
then by EARLIER, the build in use. Both work on a copy. No row that was there may change or go, and EARLIER has to read
the same as before: turning back a build does not undo what it did to the only records. An order that one build has recorded
has to start with the other one too.

macOS refuses every process of this trial to write outside its folder, to reach the network, and to start gui2 or an
agent. So nothing here can reach a project, whatever a build does.

It does not see: what only the commands do that are not run here, for example a merge or a start; a value that BUILD puts
into a new column or table; a row that BUILD alone reads with another meaning; what a command says of a stage beyond
the forty that it asks for; and the conversations, which are Freehand's.

It needs both builds, macOS and a project on this Mac that has records, and about ten seconds."""
import collections
import contextlib
import difflib
import fcntl
import hashlib
import json
import os
import re
import shutil
import sqlite3
import subprocess
import sys
import tempfile
from pathlib import Path

REAL = Path.home() / ".local/share/gui2"
ORDERS = {"Order old": "old", "Order new": "new"}       # by title, and the build that records it
GROW = {"messages", "production_changes"}               # where what is done here adds a row
ANEW = {("messages", "problem")}                        # why a message still waits: each try to deliver it says so anew


def cannot_judge(why):
    print("could not judge:", why, file=sys.stderr)
    raise SystemExit(75)


class Copy:
    """The records of one project, in a home of their own."""
    def __init__(self, folder, entry):
        self.folder, self.project = folder, json.loads(entry.read_text())
        name = hashlib.sha256(self.project["Workspace"].encode()).hexdigest()
        self.lived, self.home = REAL / "projects" / name, folder / "home"
        self.records, self.freehand = self.home / ".local/share/gui2/projects" / name, self.home / ".local/share/gui2/freehand"
        manager, theirs = self.project["Manager"], self.project["Manager"]["Home"]
        self.records.mkdir(parents=True)
        # The page names the free disk if that is short, and the real figure changes between two looks.
        (folder / "df").write_text("#!/bin/sh\necho Filesystem 1024-blocks Used Available Capacity Mounted\necho /dev/x 1 1 104857600 1% /\n")
        (folder / "df").chmod(0o700)
        # The database first: what it names is there by then. The copy is one state, also while others write.
        with contextlib.closing(sqlite3.connect(f"file:{self.lived}/work.sqlite?mode=rw", uri=True, timeout=60)) as db:
            db.execute("VACUUM INTO ?", (str(self.records / "work.sqlite"),))
        subprocess.run(["cp", "-cRp", self.lived / "revisions", self.records], check=True)
        settings = json.loads((self.lived / "settings.json").read_text())
        # The conversations belong to a home, and that is another one here.
        with contextlib.closing(self.open()) as db, db:
            for table, columns in self.tables(db).items():
                for c in columns:
                    db.execute(f'UPDATE "{table}" SET "{c}"=? WHERE "{c}"=?', (str(self.freehand), theirs))
            db.execute("UPDATE production_allowance SET slots=slots+100")       # so that an order waits for nothing else
        manager["Home"] = settings["Home"] = str(self.freehand)
        (self.records / "settings.json").write_text(json.dumps(settings))
        (self.records.parent / entry.name).write_text(json.dumps(self.project))

    def open(self):
        return sqlite3.connect(self.records / "work.sqlite")

    @staticmethod
    def tables(db):
        names = [n for n, in db.execute("SELECT name FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%'")]
        return {n: [c[1] for c in db.execute(f'PRAGMA table_info("{n}")')] for n in names}

    def state(self, columns=None):
        """Every row of these tables and columns, with the type of each value, and every other file."""
        with contextlib.closing(self.open()) as db:
            assert db.execute("PRAGMA integrity_check").fetchall() == [("ok",)]
            columns = columns or {t: [c for c in cs if (t, c) not in ANEW] for t, cs in self.tables(db).items()}
            rows = {t: collections.Counter(repr(r) for r in db.execute(f'SELECT {",".join(f"[{c}]" for c in cs)} FROM "{t}"'))
                    for t, cs in columns.items()}
            wrong = db.execute("PRAGMA foreign_key_check").fetchall()
        files = {str(f.relative_to(self.records)): hashlib.sha256(f.read_bytes()).hexdigest()
                 for f in [self.records / "settings.json", *(self.records / "revisions").rglob("*")] if f.is_file()}
        return columns, rows, files, len(wrong)

    def same(self, before, who, grow=()):
        """Says what who has added, and fails if anything that was there is not there any more."""
        columns, rows, files, wrong = before
        _, now, later, also = self.state(columns)
        added = {}
        for t in columns:
            gone, new = rows[t] - now[t], now[t] - rows[t]
            assert not gone and (not new or t in grow), "\n".join([f"{who} changed {t}", *(f"{at} {r[:600]}" for at, some in (("before", gone), ("after", new)) for r in list(some)[:3])])
            added |= {t: new.total()} if new else {}
        assert files.items() <= later.items(), f"{who} changed {[f for f in files if later.get(f) != files[f]][:5]}"
        assert wrong == also, f"{who} left references to rows that are not there"
        return added

    def run(self, build, *args, text=None, agent=None):
        """What the command of this agent, or else of the manager, says. The program has another name here, so that it can start none of its own."""
        session = self.freehand / "sessions" / (agent or self.project["Manager"]["ID"])
        (session / ".state").mkdir(parents=True, exist_ok=True)
        (session / "session.json").write_text(json.dumps({"id": session.name, "cwd": str(self.home), "interactive": agent is None}))
        env = {"HOME": str(self.home), "FREEHAND_HOME": str(self.freehand), "FREEHAND_SESSION": str(session), "TMPDIR": str(self.folder),
               "TZ": "Europe/Helsinki", "LANG": "en_US.UTF-8", "PATH": f"{self.folder}:/opt/homebrew/bin:/usr/bin:/bin:/usr/sbin:/sbin"}
        rule = f"""(version 1) (allow default) (deny network*) (deny file-write*)
(allow file-write* (subpath "{self.folder}") (literal "/dev/null"))
(deny process-exec (regex #"/(gui2|dev|gui2-freehand|claude|osascript|open|ssh|offload)$"))
(allow process-exec (with no-sandbox) (literal "/bin/ps"))"""
        with open(session / ".state/session.lock", "a") as lock:       # as during its turn
            fcntl.flock(lock, fcntl.LOCK_EX)
            done = subprocess.run(["/usr/bin/sandbox-exec", "-p", rule, build / "trial", *args], cwd=self.home, env=env, input=text or "",
                                  capture_output=True, text=True, timeout=120)
        assert done.returncode == 0, f"{build.name}: gui2 {' '.join(map(str, args))}\n{done.stdout[-2000:]}{done.stderr[-2000:]}"
        return done.stdout

    def read(self, build):
        """What a person and an agent get to see, without the time of day and which build could not deliver a message."""
        w = self.project["Workspace"]
        page = re.sub(r", \d\d:\d\d$", "", self.run(build, "status", w), count=1, flags=re.M)
        with contextlib.closing(self.open()) as db:         # what was merged or withdrawn is only in its stage
            stages = db.execute("SELECT stage,revision FROM normal_coverage GROUP BY 1,2 ORDER BY min(rowid)").fetchall()
        n = min(len(stages), 40)                            # evenly from the oldest to the newest: any can have an old form
        some = [stages[i * (len(stages) - 1) // max(n - 1, 1)] for i in range(n)]
        facts = [self.run(build, "prepared", "inspect", w),
                 *(self.run(build, "prepared", "stage", w, text=json.dumps({"Stage": s, "Revision": r})) for s, r in some)]
        return "\n".join([re.sub(r"\s+", " ", page), *facts]).replace("/new/gui2", "/old/gui2")

    def write(self, build, to):
        self.run(build, "message", "send", to, text=f"From {build.name}.")
        for action in ("pause", "resume"):
            self.run(build, "prepared", action, self.project["Workspace"])

    def orders(self, build):
        """What the page of this build says of each order that was recorded here: why it waits, or that nothing is in its way."""
        page = self.run(build, "status", self.project["Workspace"])
        return {title: re.search(rf"^  {title} +(.*(?:\n {{20,}}.*)*)", page, re.M)[1] for title in ORDERS}


def lived(folder, new, old, entry):
    c = Copy(folder, entry)
    w = c.project["Workspace"]
    with contextlib.closing(c.open()) as db:
        paused, = db.execute("SELECT paused FROM project_control").fetchone() or (0,)
        planner = db.execute("SELECT session FROM initial_launches WHERE job='planner' AND session IS NOT NULL").fetchone()
        to = db.execute("SELECT session FROM initial_launches WHERE session IS NOT NULL ORDER BY reserved").fetchone()
    keep = "pause" if paused else "resume"              # what it is already
    c.run(old, "prepared", keep, w)                     # it also tries to deliver what waits, and leaves why it cannot
    begun = c.state()
    said = c.read(old)
    c.same(begun, "reading")
    c.run(new, "prepared", keep, w)
    c.same(begun, "opening with the new build")
    now = c.read(old)
    assert now == said, "the build in use reads something else:\n" + "\n".join(list(difflib.unified_diff(*(re.split(r"\n|(?<=\.) ", x) for x in (said, now)), lineterm="", n=0))[:20])
    if to and not paused:
        for build in (new, old):
            before = c.state()
            c.write(build, to[0])
            added = c.same(before, f"writing with the {build.name} build", GROW)
            assert added.get("messages") == 1, added
        c.same(begun, "both builds", GROW)
        c.read(new)
    if planner and not paused:
        for title, name in ORDERS.items():
            c.run(folder.parent / name, "plan", "detail", w, agent=planner[0], text=json.dumps(
                {"Ticket": title, "Title": title, "Reason": "r", "Acceptance": "a", "Goal": "g", "Boundaries": "b", "Sources": "s", "Verification": "v"}))
        for build in (new, old):
            said = c.orders(build)
            assert len(set(said.values())) == 1, f"the {build.name} build treats an order of the other one in another way: {said}"
        c.same(begun, "an order", begun[0])
    print(f"{w}: {sum(r.total() for r in begun[1].values())} rows in {len(begun[0])} tables and {len(begun[2])} files are as they were")


def main():
    given = [Path(a).resolve() for a in sys.argv[1:3]]
    if len(given) < 2 or not all((b / "commit").is_file() for b in given):
        cannot_judge("it takes two complete builds")
    entries = [e for e in sorted((REAL / "projects").glob(".*.json"))
               if (REAL / "projects" / hashlib.sha256(json.loads(e.read_text())["Workspace"].encode()).hexdigest() / "settings.json").exists()]
    if not entries:
        cannot_judge("no project on this Mac has records")
    folder = Path(tempfile.mkdtemp(prefix="gui2-records-", dir="/tmp")).resolve()
    print(f"new build {(given[0] / 'commit').read_text()[:12]}, in use {(given[1] / 'commit').read_text()[:12]}, in {folder}", flush=True)
    try:
        builds = [folder / "new", folder / "old"]
        for build, place in zip(given, builds):
            subprocess.run(["cp", "-cRp", build, place], check=True)
            (place / "gui2").rename(place / "trial")
        for n, entry in enumerate(entries):
            (folder / str(n)).mkdir()
            lived(folder / str(n), *builds, entry)
        print("pass")
    finally:
        if "--keep" not in sys.argv:
            shutil.rmtree(folder)


main()
