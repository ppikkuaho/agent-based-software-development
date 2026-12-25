"""into_use.py BUILD: a good version comes into use by itself. The project of the trial builds a copy of BUILD for each
version and has a long test `start`, marked use, and one `other`. use.sh and keeper.sh work on the app folder in the
trial's home. It needs BUILD and macOS, and three minutes."""
import os
import re
import shutil
import signal
import sys
import time
from pathlib import Path

from kit import REPO, answer, planning, trial

PLIST = "local.gui2.keeper.plist"
# The entry "use" of pipeline.json. A version that changes what puts a build into use or turns it back does not come into
# use by itself: if that is broken, nothing turns it back. Somebody tries it, installs it and calls use.sh.
# keeper.sh has to be the installed one. The installed plist is another text, made for this home from the one here.
USE = ('cmp keeper.sh ~/.local/share/gui2/keeper.sh && git diff --exit-code "$(cat ~/.local/share/gui2/app/current/commit)"'
       ' -- use.sh local.gui2.keeper.plist && sh use.sh "$GUI2_BUILD"')
TICKETS = [{"Ticket": f"ticket-{n}", "Stage": "one", "Title": f"Ticket {n}", "Description": "d", "Size": "small"} for n in range(3)]
# The programs that this turn is run by, and those that it starts itself.
WHO = 'p=$$; while p=$(ps -o ppid= -p $p) && test $p -gt 1; do ps -wwo command= -p $p; done; command -v gui2 dev'
turns = {}


def implementer(order):
    ticket = order["Ticket"]
    if ticket == "ticket-0":
        yield f"touch '{t.folder}/working'; until test -e '{t.folder}/go-on'; do sleep 0.1; done"
    turns[ticket] = set(re.findall(r"/app/(\w+)/", (yield WHO)))
    yield f"echo fine > {ticket}.txt; git add .; git commit -qm '{ticket} is made'"
    assert (yield from t.way.hand_in()), "refused"


def current():
    return os.readlink(app / "current")


def main():
    return t.git("rev-parse", "main", cwd=t.authority)


def rows(version):
    return dict(t.sql("SELECT test,outcome FROM trials WHERE version=?", version))


def quiet(version, **want):
    """These are all the rows of the version, and gui2 long has ended and says that nothing is due."""
    judge()
    t.until(f"{want} on {version}", lambda: rows(version) == want)
    judge()
    assert rows(version) == want and current() != version[:12], (rows(version), current())


def judge():
    """The watcher does it too, but after a round that ended it can wait for its regular look, a minute."""
    t.manager("gui2", "long", t.project)


def in_use(version):
    t.until(f"{version} is in use", lambda: rows(version).get("use") == "pass", 150)
    assert current() == version[:12], current()


def version(**files):
    """Merge a change without a ticket: these files with these texts. It passes what no file fails."""
    t.git("fetch", "-q", t.authority, "main")
    t.git("reset", "-q", "--hard", "FETCH_HEAD")
    for name, text in files.items():
        (t.project / name).write_text(text + "\n")
    t.git("add", ".")
    t.git("commit", "-qm", f"{files}")
    before = main()
    t.manager("gui2", "submit", t.project, t.git("rev-parse", "HEAD"))
    t.until("it is on main", lambda: main() != before)
    return main()


def keep():
    t.run("sh", REPO / "keeper.sh")


def hold(name):
    (t.folder / f"hold-{name}").touch()


def release(name):
    (t.folder / f"hold-{name}").unlink()


def ask_planner():
    """An agent that has ended its turn gets another. A build that can give it one has proved itself."""
    t.manager("gui2", "message", "send", planner, text="What does it say?")


def proved():
    ask_planner()
    t.until("trying is gone", lambda: not (app / "trying").exists())


with trial(sys.argv[1], planning([{"Stage": "one", "Criteria": "c"}], TICKETS) | {"implementer": implementer}) as t:
    assert t.env["HOME"].startswith(f"{t.folder}/")     # use.sh and keeper.sh work on it
    app = t.home / ".local/share/gui2/app"
    app.mkdir(parents=True)
    old = (t.bin / "commit").read_text()[:12]
    t.bin.rename(app / old)
    (app / "current").symlink_to(old)
    t.bin.symlink_to(app / "current")
    for f in ("use.sh", "keeper.sh", PLIST):
        shutil.copy(REPO / f, t.project)
    shutil.copy(REPO / "keeper.sh", app.parent)         # as installed
    wait = f"until test ! -e '{t.folder}/hold-NAME'; do sleep 0.1; done"
    digest = "(cd \"$1\"; find . -type f | sort | tr '\\n' '\\0' | xargs -0 shasum | shasum)"
    (t.project / "digest.sh").write_text(digest + "\n")
    (t.project / "make.sh").write_text(f"""set -e
cp -Rc '{Path(sys.argv[1]).resolve()}' "$GUI2_BUILD"
git rev-parse HEAD > "$GUI2_BUILD/commit"
! grep -q dead freehand.txt || printf '#!/bin/sh\\necho no module named freehand >&2; exit 1\\n' > "$GUI2_BUILD/gui2-freehand"
""")
    (t.project / "start.sh").write_text(f"cp \"$GUI2_BUILD/commit\" '{t.folder}/judging'\n{wait.replace('NAME', 'start')}\n"
                                        f"sh digest.sh \"$GUI2_BUILD\" > '{t.folder}/tested'\ngrep good start.txt\n")
    (t.project / "other.sh").write_text(f"{wait.replace('NAME', 'other')}\ngrep good other.txt\n")
    (t.project / "put.sh").write_text(f"""set -e
{{ {USE}; }} || exit 1
echo "$(cat '{app}/trying') $(sh digest.sh '{app}/current/')" > '{t.folder}/used'
{wait.replace('NAME', 'use')}
""")
    for name in ("start", "other", "freehand"):
        (t.project / f"{name}.txt").write_text("good\n")
    (t.project / "pipeline.json").write_text("""{"fast": {"check": {"run": "sh check.sh"}}, "build": "sh make.sh", "use": "sh put.sh",
 "long": {"start": {"run": "sh start.sh", "every": "merge", "use": true}, "other": {"run": "sh other.sh", "every": "merge"}}}\n""")
    t.git("add", ".")
    t.git("commit", "-qm", "long tests")
    (app / old / "commit").write_text(t.git("rev-parse", "HEAD") + "\n")   # a version of this project, as every build is

    hold("start")                                       # the first version is not judged before an agent has its turn
    hold("other")
    t.begin(implementers=1)
    t.plan()
    t.until("ticket-0 has its turn", lambda: (t.folder / "working").exists())
    planner = t.sql("SELECT session FROM initial_launches WHERE job='planner'")[0][0]
    assert current() == old
    release("start")
    first = main()
    in_use(first)
    before, digest = (t.folder / "used").read_text().split(" ", 1)
    assert (before, digest) == (old, (t.folder / "tested").read_text()), (before, digest)
    assert rows(first) == {"build": "pass", "start": "pass", "use": "pass"}, rows(first)
    print("during a turn a version came into use, a copy of the tested folder, before the test that is not marked had ended")

    keep()
    assert current() == first[:12]
    t.manager("gui2", "production", "allowance", t.project, Slots=2, Decision="trial")
    t.until("ticket-1 has said who runs it", lambda: "ticket-1" in turns)
    assert turns["ticket-1"] == {first[:12]} and not (app / "trying").exists(), turns
    (t.folder / "go-on").touch()
    t.until("ticket-0 is complete", lambda: t.complete("ticket-0"))
    assert turns["ticket-0"] == {old}, turns
    print("the running turn ended on its old build, and the next agent started on the new one and removed trying")
    release("other")
    for ticket in TICKETS:
        t.until(f"{ticket['Ticket']} is complete", lambda: t.complete(ticket["Ticket"]))
    in_use(main())

    quiet(version(**{"start.txt": "bad"}), build="pass", start="fail", other="pass")
    print("a version whose marked test failed did not come into use")
    last = version(**{"start.txt": "good", "other.txt": "bad"})
    judge()
    in_use(last)                                        # its other test had not judged it yet, and passed the time before
    t.until("other has failed", lambda: rows(last).get("other") == "fail")
    quiet(version(**{"more.txt": "x"}), build="pass", start="pass", other="fail")
    fixed = version(**{"other.txt": "good"})
    judge()
    in_use(fixed)
    print("while the other test had last failed none came into use, and the next good one did")

    hold("start")
    paused = version(**{"more.txt": "y"})
    t.until("its marked test runs", lambda: (t.folder / "judging").read_text().strip() == paused)
    t.manager("gui2", "prepared", "pause", t.project)
    release("start")
    quiet(paused, build="pass", start="pass")
    t.manager("gui2", "prepared", "resume", t.project)
    in_use(paused)
    print("none came into use during a pause, and the good one did after it")

    for name in ("use.sh", "keeper.sh", PLIST):
        theirs, before = (REPO / name).read_text().rstrip("\n"), current()
        changed = version(**{name: theirs + "\n# another"})
        judge()
        t.until(f"a version that changes {name} is refused", lambda: rows(changed).get("use") == "fail")
        assert current() == before and name in (t.records() / "long" / changed / "use.log").read_text()
        in_use(version(**{name: theirs}))
    print("a version that changes use.sh, keeper.sh or its plist did not come into use, and the one that takes it back did")

    hold("use")
    (t.folder / "used").unlink()
    killed = version(**{"more.txt": "z"})
    t.until("use.sh has ended", lambda: (t.folder / "used").exists())
    pid, = re.findall(rf"^ *(\d+) {re.escape(str(t.folder))}/\S*gui2 long ", t.run("ps", "-axwwo", "pid=,command="), re.M)
    os.kill(int(pid), signal.SIGKILL)
    assert "use" not in rows(killed)
    release("use")
    in_use(killed)
    print("killed before its row, the command ran again")

    proved()
    dead = version(**{"freehand.txt": "dead"})
    judge()
    in_use(dead)
    ask_planner()
    starting = app / "starting"
    t.until("the start has failed", lambda: starting.exists()
            and "no module named freehand" in Path(starting.read_text().strip()).read_text())
    keep()
    assert current() == dead[:12]
    os.utime(starting, (time.time() - 121,) * 2)        # instead of two minutes
    keep()
    assert current() == killed[:12], current()
    bad = (app / f"bad-{dead[:12]}").read_text()
    assert "no module named freehand" in bad, bad
    t.until("the planner has answered", lambda: not t.sql("SELECT 1 FROM messages WHERE accepted IS NULL AND body='What does it say?'"))
    judge()
    assert current() == killed[:12]
    t.until("it is told that the version was turned back", lambda: t.sql("SELECT 1 FROM messages WHERE about=?", f"trial use {dead}"))
    good = version(**{"freehand.txt": "good"})
    judge()
    in_use(good)
    proved()
    print("a build that cannot start an agent was turned back and stayed out, and the next good one came into use")
