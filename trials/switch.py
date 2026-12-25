"""switch.py NEW [OLD]: another build comes into use while agents work. OLD, the build in use, and NEW lie in one folder;
without OLD both are copies of NEW. The link `current` beside them is turned during a turn and during a merge. What is
under way stays on its build, what is started afterwards is of the other, the watcher and the merge hand over by
themselves, and nothing is done twice. It needs only the builds, and half a minute."""
import json
import os
import re
import shutil
import sys
import time

from kit import answer, planning, trial

TICKETS = [{"Ticket": f"ticket-{n}", "Stage": "one", "Title": f"Ticket {n}", "Description": "d", "Size": "small"} for n in range(7)]
# The programs that a script is run by. Others of the same name can live for a moment and find the lock taken.
ABOVE = 'p=$$; while p=$(ps -o ppid= -p $p) && test $p -gt 1; do ps -wwo command= -p $p; done'
# Those of this turn, and what it starts itself.
WHO = (ABOVE + '; command -v gui2 dev; echo "bridge $GUI2_BRIDGE"')
started, turns = [], {}


def builds(told):
    """The folders of the programs in what WHO said."""
    found = re.findall(r"/app/(\w+)/([\w-]+)", told)
    assert {name for _, name in found} >= {"gui2-freehand", "gui2", "dev"} and "bridge /" in told, told
    return {folder for folder, _ in found}


def implementer(order):
    ticket = order["Ticket"]
    started.append(ticket)
    if ticket == "ticket-0":
        yield f"touch '{t.folder}/working'; until test -e '{t.folder}/turned'; do sleep 0.1; done"
        turns["during"] = builds((yield WHO))
        answer((yield "echo 'Go on?' | gui2 message send manager"))
        assert answer((yield "dev wait"))["Waiting"]
        # The model is giving its last answer now.
        session = t.sql("SELECT session FROM targets WHERE ticket=?", ticket)[0][0]
        t.manager("gui2", "message", "send", session, text="Go on.")
        told = yield
        assert "Go on." in told, told
        turns["after"] = builds((yield WHO))
    yield f"echo fine > {ticket}.txt; git add .; git commit -qm '{ticket} is made'"
    assert (yield from t.way.hand_in()), "refused"


def watchers():
    """The builds whose watcher runs. Each recorded change starts one more, which ends at once if there is one already: so
    wait for what is wanted, and do not ask only once."""
    return re.findall(rf"^{re.escape(str(app))}/(\w+)/gui2 watch ", t.run("ps", "-axwwo", "command="), re.M)


def turn(to):
    (app / "next").symlink_to(to)
    os.rename(app / "next", app / "current")


roles = planning([{"Stage": "one", "Criteria": "c"}], TICKETS) | {"implementer": implementer}
architect = roles["architect"]


def alone(order):
    turns["alone"] = builds((yield WHO))
    yield from architect(order)


new, old = ([a for a in sys.argv[1:] if a != "--keep"] * 2)[:2]
with trial(old, roles | {"architect": alone}) as t:
    app = t.folder / "app"
    app.mkdir()
    t.bin.rename(app / "old")
    shutil.copytree(new, app / "new", symlinks=True)
    print("new build", (app / "new/commit").read_text()[:12], flush=True)
    t.bin.symlink_to(app / "old")                       # the manager's own commands stay with the old build throughout
    (t.project / "check.sh").write_text(f"{ABOVE} | grep '^{app}/.*/gui2 merge ' >> '{t.folder}/merges'\n"
                                        f"until test -e '{t.folder}/release'; do sleep 0.1; done\n")
    t.git("commit", "-qam", "a check that waits")

    # An earlier build does not make the repository itself, and asks for the archives of Go. So this also shows a project
    # whose repository is named.
    named = t.folder / "authority.git"
    t.git("clone", "-q", "--bare", t.project, named)
    modules = t.folder / "modules.tgz"
    t.run("tar", "-czf", modules, "-C", t.project, "check.sh")
    t.env |= {"GUI2_AUTHORITY": str(named), "GUI2_GO_SDK": str(modules), "GUI2_GO_MODULES": str(modules)}
    t.begin(implementers=3)
    assert t.authority == named
    t.until("the architect has said who runs it", lambda: "alone" in turns)
    assert turns["alone"] == {"old"}, turns
    t.until("only the watcher of the old build runs", lambda: watchers() == ["old"], 30)
    print("without a link beside it, a build starts everything from its own folder")
    turn("old")
    t.plan()
    t.until("one agent works, one change is checked and one is in line", lambda: (t.folder / "working").exists()
            and (t.folder / "merges").exists() and t.sql("SELECT count(*) FROM merges") == [(2,)])
    t.until("still only the watcher of the old build runs", lambda: watchers() == ["old"], 30)

    t.manager("gui2", "production", "allowance", t.project, Slots=5, Decision="trial")
    turn("new")
    began = time.monotonic()
    t.manager("gui2", "production", "allowance", t.project, Slots=7, Decision="trial")
    t.until("only the watcher of the new build runs", lambda: watchers() == ["new"], 30)
    print(f"the watcher handed over in {time.monotonic() - began:.1f} s")
    (t.folder / "turned").touch()
    (t.folder / "release").touch()
    for ticket in TICKETS:
        t.until(f"{ticket['Ticket']} is complete", lambda: t.complete(ticket["Ticket"]))
    assert (turns["during"], turns["after"]) == ({"old"}, {"new"}), turns
    print("a turn stayed on its build, and the next one of the same conversation was of the new build")

    merges = re.findall(r"/app/(\w+)/gui2 merge ", (t.folder / "merges").read_text())
    # One line for each check, and changes that wait together have one check.
    assert merges[0] == "old" and set(merges[1:]) == {"new"}, merges
    subjects = t.git("log", "--format=%s", "main", cwd=t.authority).splitlines()
    for ticket in (x["Ticket"] for x in TICKETS):
        assert (subjects.count(f"{ticket} is made"), subjects.count(f"Merge {ticket}")) == (1, 1), (ticket, subjects)
    print("the merge handed over after the change it was checking, and each change is on main once")
    assert sorted(started) == [x["Ticket"] for x in TICKETS], started
    assert t.sql("SELECT ticket, count(*) FROM attempts GROUP BY ticket HAVING count(*)>1") == []
    results = [json.loads(f.read_text()) for f in t.records().glob("execution-*/result.json")]
    issues = [r["Issue"] for r in results if r.get("Issue")]
    assert not issues, issues
    print("each ticket had one implementer, and every first turn ended normally")
