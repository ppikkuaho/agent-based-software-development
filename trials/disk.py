"""disk.py BUILD: the disk is full while a change is being merged, and then while an implementer hands one in. The trial
lies on a small disk image of its own, which shows nowhere on the screen. After space is freed nobody helps: main has to have
each change exactly once, the records have to be whole, and gui2 and dev submit have to have named the full disk. It prints what was said.
It needs BUILD and macOS, and five minutes, nearly all of it waiting."""
import contextlib
import itertools
import re
import shutil
import subprocess
import sys
import tempfile
import time
from pathlib import Path

from kit import planning, trial

TICKETS = [{"Ticket": f"ticket-{n}", "Stage": "one", "Title": f"Ticket {n}", "Description": "d", "Size": "small"} for n in range(3)]
SUBMIT = "printf '{\"Changes\":\"c\",\"Verification\":\"v\"}' | dev submit 2>&1; echo \"exit $?\";"


def implementer(order):
    ticket = order["Ticket"]
    yield f"echo fine > {ticket}.txt; git add .; git commit -qm '{ticket} is made'"
    if ticket == "ticket-1":                            # in one command: Freehand cannot write either
        yield f"touch '{t.folder}/committed'; until test -e '{ballast}'; do sleep 0.1; done; sleep 2; {{ {SUBMIT}\n}} > '{place}/said'"
    while "merged" not in (yield SUBMIT):
        pass


def fill():
    """Until not one byte more can be written."""
    with contextlib.suppress(OSError), open(ballast, "ab", buffering=0) as f:
        for size in (1 << 20, 1 << 12, 1):
            with contextlib.suppress(OSError):
                while True:
                    f.write(b"x" * size)


def names_it(said):
    print("said on the full disk:", said, flush=True)
    # Git can be the first that meets it, and its own words then follow.
    assert re.search(r"^(gui2|dev): (the disk is full: .|.*(Out of diskspace|No space left on device))", said, re.M), "a full disk is not named"


def refused():
    """What gui2 says if it cannot record. It can if others have just removed files, and what it has recorded it does not write again."""
    fill()
    try:
        t.manager("gui2", "production", "allowance", t.project, Slots=1, Decision=f"on the full disk, try {next(tries)}")
    except SystemExit as said:
        return str(said)


def on_main(ticket):
    subjects = t.git("log", "--format=%s", "main", cwd=t.authority).splitlines()
    return subjects.count(f"{ticket} is made"), subjects.count(f"Merge {ticket}")


tries = itertools.count(1)
place = Path(tempfile.mkdtemp(prefix="gui2-disk-", dir="/tmp")).resolve()
image, disk = place / "disk.dmg", place / "disk"
quiet = {"check": True, "stdout": subprocess.DEVNULL}
subprocess.run(["hdiutil", "create", "-size", "200m", "-fs", "APFS", "-volname", place.name, image], **quiet)
try:
    subprocess.run(["hdiutil", "attach", "-nobrowse", "-mountpoint", disk, image], **quiet)
    with trial(sys.argv[1], planning([{"Stage": "one", "Criteria": "c"}], TICKETS) | {"implementer": implementer}, disk) as t:
        ballast = disk / "ballast"
        (t.project / "check.sh").write_text(f"test -e '{t.folder}/once' || {{ touch '{t.folder}/once'; until test -e '{ballast}'; do sleep 0.1; done; sleep 2; }}\n")
        t.git("commit", "-qam", "a check that waits once")
        assert t.folder.stat().st_dev == disk.stat().st_dev != place.stat().st_dev, "the trial does not lie on its own disk"
        t.begin(implementers=1)
        t.plan()
        for ticket, moment, doing in (("ticket-0", "once", "checked for main"), ("ticket-1", "committed", "handed in")):
            t.until(f"{ticket} is at the moment", lambda: (t.folder / moment).exists())
            fill()
            full = time.monotonic()
            print(f"the disk is full while {ticket} is {doing}", flush=True)
            names_it(t.until("gui2 cannot record", refused))
            while time.monotonic() < full + 75:             # longer than the watcher's regular look
                time.sleep(0.1)
                fill()                                      # others remove files meanwhile
            assert on_main(ticket) in ((0, 0), (1, 1)), f"half of it is on main: {on_main(ticket)}"
            ballast.unlink()
            freed = time.monotonic()
            t.until(f"{ticket} is complete", lambda: t.complete(ticket))
            print(f"{ticket} complete {time.monotonic() - freed:.0f} s after space was freed", flush=True)
        t.until("the next ticket is complete", lambda: t.complete("ticket-2"))
        for ticket in (x["Ticket"] for x in TICKETS):
            assert on_main(ticket) == (1, 1), (ticket, on_main(ticket))
        assert t.sql("PRAGMA integrity_check") == [("ok",)], t.sql("PRAGMA integrity_check")
        names_it((place / "said").read_text())
        for to, body in t.sql("SELECT recipient, body FROM messages WHERE sender='' AND recipient<>'manager' ORDER BY id"):
            print(f"GUI 2 to {to}: {body}")
finally:
    subprocess.run(["hdiutil", "detach", "-force", disk], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    shutil.rmtree(place)
