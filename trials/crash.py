"""crash.py BUILD: everything of the trial is killed at once, as when the machine goes down, at three moments of a merge:
while the check runs, just before main moves, and just after. Then only keeper.sh runs, once. The change has to be on
main exactly once and its ticket complete, and the change after it has to get there too. It needs only BUILD, and one to
two minutes."""
import sys

from kit import REPO, command, kill, planning, trial

MOMENTS = ("check", "prepared", "committed")            # the last two are Git's names for what its hook is told
TICKETS = [{"Ticket": f"ticket-{n}", "Stage": "one", "Title": f"Ticket {n}", "Description": "d", "Size": "small"} for n in range(2 * len(MOMENTS))]
begun = []


def implementer(order):
    ticket, turn = order["Ticket"], len(begun)
    begun.append(ticket)
    yield f"echo fine > {ticket}.txt; git add .; git commit -qm '{ticket} is made'"
    if turn % 2 == 0:                                   # every other change is the next one after a kill
        (t.folder / f"stop-{MOMENTS[turn // 2]}").touch()
    yield command("dev submit", Changes="c", Verification="v")


def program(path, text):
    path.write_text("#!/bin/sh\n" + text)
    path.chmod(0o700)


def on_main(ticket):
    """How often the change itself and a merge of it are on main."""
    subjects = t.git("log", "--format=%s", "main", cwd=t.authority).splitlines()
    return subjects.count(f"{ticket} is made"), subjects.count(f"Merge {ticket}")


with trial(sys.argv[1], planning([{"Stage": "one", "Criteria": "c"}], TICKETS) | {"implementer": implementer}) as t:
    here = t.folder / "here"
    app = t.home / ".local/share/gui2/app"              # keeper.sh starts the build in use
    app.mkdir(parents=True)
    (app / "current").symlink_to(t.bin)
    # Stops once at a moment that the scenario has asked for, until it is killed.
    program(t.bin / "stop", f'if mv "{t.folder}/stop-$1" "{here}" 2>/dev/null; then while sleep 1; do :; done; fi\n')
    (t.project / "check.sh").write_text("stop check\n")
    t.git("commit", "-qam", "a check that can stop")
    t.begin(implementers=1)
    # GUI 2 runs no hook that lies in a folder, but one that Git's settings name. That needs Git 2.54.
    program(t.folder / "moment", 'if grep -q " refs/heads/main$"; then stop "$1"; fi\n')
    t.git("config", "hook.moment.command", t.folder / "moment", cwd=t.authority)
    t.git("config", "hook.moment.event", "reference-transaction", cwd=t.authority)
    t.plan()
    for n, moment in enumerate(MOMENTS):
        t.until(f"a merge is at the moment “{moment}”", here.exists)
        killed = begun[2 * n]
        kill(t.folder)
        assert on_main(killed) == ((1, 1) if moment == "committed" else (0, 0)) and not t.complete(killed), f"not killed at {moment}"
        assert (t.authority / "refs/heads/main.lock").exists() == (moment == "prepared"), f"main.lock after {moment}"
        here.unlink()
        t.run("sh", REPO / "keeper.sh")
        t.until(f"{killed}, killed at “{moment}”, is complete", lambda: t.complete(killed))
        t.until(f"the next change after “{moment}” is complete", lambda: len(begun) > 2 * n + 1 and t.complete(begun[2 * n + 1]))
        for ticket in begun[2 * n:2 * n + 2]:
            assert on_main(ticket) == (1, 1), (ticket, on_main(ticket))
