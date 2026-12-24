"""two.py BUILD [EARLIER]: two projects in one home, each with a manager that a person began with gui2 start and speaks to in
its terminal. BUILD comes into use while both have an agent at work and a merge under way. Then one is paused and the
other goes on to its reviews. Nothing of one project may reach the other. The first names its repository, the second does
not: a terminal must not hand that on. Without EARLIER both builds are the same. Nobody sees
the terminals. It needs only the builds, and a minute."""
import hashlib
import json
import os
import re
import shutil
import sys
from pathlib import Path

from kit import HERE, answer, command, trial

NAMES, WORK = ("ant", "bee"), ("one", "two")
started = []


def manager(order):
    """Does what the person has typed, and releases what is handed in."""
    told, seen = order["Typed"], set()
    name = re.search(r"Set up project (\w+)", told)[1]
    here = str(t.home / name)
    yield f"gui2 establish {here}"
    ref = answer((yield f"echo 'A trial.' | gui2 production assignment {here}"))["AssignmentRevision"]
    yield command(f"gui2 production begin {here}", AssignmentRevision=ref, VerificationRef="trial", AuthorizationRef="trial")
    yield command(f"gui2 production allowance {here}", Slots=2, Decision="trial")
    while True:
        told = yield
        for what, revision in re.findall(r"(?:An? )(architecture|design for greeting) was handed in: (\w+)", told):
            if revision not in seen:
                seen.add(revision)
                kind = what.split()[0]
                yield command(f"gui2 {kind} review {here}", Revision=revision, Decision="release", Reason="r", Evidence="e",
                              Assignment="greeting" if kind == "architecture" else f"planning-{revision}")
        for word in re.findall(r"Please (pause|resume) now", told):
            yield f"gui2 prepared {word} {here}"


def architect(order):
    yield command(f"gui2 architecture offer {HERE}", Job=order["Job"], Architecture="a", Trace="t", Rationale="r",
                  Assignments=[{"ID": "greeting", "Basis": "b"}])


def designer(order):
    yield command(f"gui2 design offer {HERE}", Review=order["Review"], Design="d", Trace="t", Planning="p", Stages=[{"Stage": "s", "Criteria": "c"}])


def planner(order):
    tickets = [{"Ticket": x, "Stage": "s", "Title": x, "Description": "d", "Size": "small"} for x in WORK]
    plan = answer((yield command(f"gui2 plan record {HERE}", Job=order["Job"], Output=order["Output"], Release=order["Release"],
                                 Verification="v", Tickets=tickets)))
    for x in WORK:
        yield command(f"gui2 plan detail {HERE}", Ticket=x, Plans=[plan["Revision"]], Goal="g", Boundaries="b", Sources="s", Verification="v")


def implementer(order):
    name = re.search(r"^name (\w+)$", (yield f"echo name $(basename {HERE})"), re.M)[1]
    work = f"{name}-{order['Ticket']}"
    started.append(work)
    if order["Ticket"] == "two":                        # at work while the build changes
        yield f"touch '{t.folder}/{work}'; until test -e '{t.folder}/go-{name}'; do sleep 0.1; done"
    yield f"echo {work} > {work}.txt; git add .; git commit -qm '{work} is made'"
    yield command("dev submit", Changes="c", Verification="v")


def coordinator(order):
    while True:
        told = yield
        for design, version in re.findall(r"Everything planned for stage s of design (\w+) is on main, the last of it at (\w+)", told):
            yield command(f"gui2 assess {HERE}", Stage="s", Revision=design, IntegratedVersion=version, Evidence="seen")


def reviewer(order):
    job = {k: order[k] for k in ("Job", "Kind", "Accepted", "Stage", "Revision", "IntegratedVersion")}
    yield command(f"gui2 review record {HERE}", **job, Evidence="looked")


class Project:
    """What the person and the records say of one of them."""
    def __init__(self, name):
        self.name, self.folder = name, t.home / name
        self.folder.mkdir()
        t.git("init", "-q", "-b", "main", cwd=self.folder)
        (self.folder / "pipeline.json").write_text(json.dumps({"fast": {"check": {"run": "sh check.sh"}}}))
        (self.folder / "check.sh").write_text(f"touch '{t.folder}/checks-{name}'; until test -e '{t.folder}/release'; do sleep 0.1; done\n")
        t.git("add", ".", cwd=self.folder)
        t.git("commit", "-qm", f"seed of {name}", cwd=self.folder)

    def begin(self):
        shown = t.folder / f"window-{self.name}.log"
        self.window = t.window(app / "current/gui2", "start", log=shown.name)
        t.until(f"the terminal of {self.name} takes input", lambda: b"Ask anything" in shown.read_bytes())
        self.type(f"Set up project {self.name}")
        t.until(f"{self.name} is in production", lambda: (self.records() / "settings.json").exists() and self.sql("SELECT 1 FROM production_allowance"))

    def type(self, text):
        self.window.stdin.write(text.encode() + b"\r")
        self.window.stdin.flush()

    def records(self):
        return t.home / ".local/share/gui2/projects" / hashlib.sha256(str(self.folder).encode()).hexdigest()

    def sql(self, query, *args):
        return t.sql(query, *args, records=self.records())

    def authority(self):
        return Path(json.loads((self.records() / "settings.json").read_text())["Authority"])

    def done(self):
        return {x for x, in self.sql("SELECT ticket FROM completions")}, len(self.sql("SELECT 1 FROM review_reports"))

    def watchers(self):
        """The builds whose watcher looks at it."""
        return re.findall(rf"^{re.escape(str(app))}/(\w+)/gui2 watch {re.escape(str(self.folder))}$", t.run("ps", "-axwwo", "command="), re.M)


def turn(to):
    (app / "next").symlink_to(to)
    os.rename(app / "next", app / "current")


ROLES = {f.__name__: f for f in (manager, architect, designer, planner, implementer, coordinator, reviewer)}
new, old = ([a for a in sys.argv[1:] if a != "--keep"] * 2)[:2]
with trial(old, ROLES) as t:
    app = t.folder / "app"
    app.mkdir()
    t.bin.rename(app / "old")
    shutil.copytree(new, app / "new", symlinks=True)
    print("new build", (app / "new/commit").read_text()[:12], flush=True)
    t.bin.symlink_to(app / "current")
    turn("old")
    config = t.freehand / "config.json"                 # the answer to the one question that Freehand asks first
    config.write_text(json.dumps(json.loads(config.read_text()) | {"projects": {str(t.home / "chat"): "untrusted"}}))
    ant, bee = projects = [Project(name) for name in NAMES]

    named = t.folder / "named.git"
    t.git("clone", "-q", "--bare", ant.folder, named)
    t.env["GUI2_AUTHORITY"] = str(named)
    ant.begin()
    del t.env["GUI2_AUTHORITY"]
    bee.begin()
    assert ant.authority() == named and bee.authority() == bee.records() / "authority.git", (ant.authority(), bee.authority())
    print("each project has a repository of its own")

    for p in projects:
        t.until(f"{p.name} has an agent at work and a merge under way", lambda: (t.folder / f"{p.name}-two").exists()
                and (t.folder / f"checks-{p.name}").exists())
    turn("new")
    ant.type("Please pause now")
    t.until("ant is paused", lambda: ant.sql("SELECT paused FROM project_control") == [(1,)])
    for file in ("release", "go-ant", "go-bee"):
        (t.folder / file).touch()
    t.until("bee has both reviews", lambda: bee.done() == ({"one", "two"}, 2))
    assert ant.done()[1] == 0 and "two" not in ant.done()[0], f"ant went on during its pause: {ant.done()}"
    print("one project was paused, and the other went on to its reviews")
    ant.type("Please resume now")
    t.until("ant has both reviews", lambda: ant.done() == ({"one", "two"}, 2))

    for p, other in ((ant, bee), (bee, ant)):
        subjects = t.git("log", "--format=%s", "main", cwd=p.authority()).splitlines()
        assert [subjects.count(f"{p.name}-{x} is made") for x in WORK] == [1, 1], subjects
        assert not [x for x in subjects if other.name in x], subjects
        t.until(f"the folder of {p.name} has what is on main", lambda: all((p.folder / f"{p.name}-{x}.txt").exists() for x in WORK))
        [heard] = [text for first, text in t.heard.items() if f"Set up project {p.name}" in first]
        assert str(p.folder) in heard
        assert str(other.folder) not in heard, re.findall(rf".*{re.escape(str(other.folder))}.*", heard)
        t.until(f"nobody looks at {p.name} with the earlier build", lambda: "old" not in p.watchers(), 90)
    assert sorted(started) == sorted(f"{n}-{x}" for n in NAMES for x in WORK), started
    print("each change is once on the main of its own project, and each manager heard only of its own")
