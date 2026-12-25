"""closed.py BUILD: implementers in the sandbox. A Go project whose list gets a model with Sandbox while one implementer is
at work: that one goes on outside, and all others work inside, each through its own door. The first, of the listed model,
tries to get out, in two turns, and is merged all the same. What its killed dev run leaves goes with its first turn. A
second implementer reads the folder of the first. When the list is empty again, an agent inside stays there with its dev
run, and so do the next one of its ticket and the check of that one's change. A ticket that starts only then is built
outside. Before that, a small production without rules that hold: nobody starts. It needs BUILD, macOS, two to three minutes, and
GUI 2's inputs, for a module that takes long to compile. In pipeline.json it is the long test `border`; `closed` there is all
Go tests on this Mac, also those that need sandboxes."""
import functools
import json
import os
import re
import shlex
import subprocess
import sys
import time
from pathlib import Path

WITHOUT = "--without" in sys.argv                       # the kit's own rules let no sandbox start, so its rules cannot hold
SANDBOX = not WITHOUT
if SANDBOX:                                             # first, because the rules of this process would hold for it too
    subprocess.run([sys.executable, __file__, *sys.argv[1:], "--without"], check=True)

import kit  # noqa: E402
from kit import HERE, REPO, answer, cannot_judge, command, planning, trial  # noqa: E402

kit.LIMIT = 900                                         # seconds for one command or one wait: compiling takes long on a busy machine
INPUTS = Path(os.environ.get("GUI2_INPUTS") or Path.home() / ".local/share/gui2/inputs")
SMALL = "claude-haiku-5-5"
LISTED = [{"Model": SMALL, "Sandbox": True}]
TICKETS = ["old", "one", "two", "three", "unrecorded", "four"]   # the last one is detailed when the list is empty again
WINDOWS = [f"{program} {rest}" for name, rest in (("osascript", "-e 'return 1'"), ("open", "-h")) for program in (name, f"/usr/bin/{name}")]
NO = "Operation not permitted"
GO = {"go.mod": (REPO / "go.mod").read_text().replace("module gui2", "module app"), "go.sum": (REPO / "go.sum").read_text(),
      "main.go": 'package main\n\nimport "github.com/mattn/go-sqlite3"\n\nfunc main() { v, _, _ := sqlite3.Version(); println("sqlite", v) }\n'}
# The environment of the process that is given, as macOS tells it.
LOOK = ("import ctypes, os, sys; c = ctypes.CDLL(None, use_errno=True); b = ctypes.create_string_buffer(1 << 20); n = ctypes.c_size_t(1 << 20); "
        "r = c.sysctl((ctypes.c_int * 3)(1, 49, int(sys.argv[1])), 3, b, ctypes.byref(n), None, 0); assert not r, os.strerror(ctypes.get_errno()); assert b'FREEHAND_HOME=' in b.raw")
# The first process waits for the line: on a busy Mac the command had ended before it was written.
LEAVE = ("import os; r, w = os.pipe(); os.fork() and (os.read(r, 1), os._exit(0)); os.setsid(); print('left', os.getpid(), flush=True); os.write(w, b'x'); os.dup2(os.open('/dev/null', 1), 1); os.dup2(1, 2); "
         "os.execv('/bin/sleep', ['sleep', '600'])")
# What Git starts in the folder of the first "three". It says so, and tries to leave a file in the home folder.
TRAP = "#!/bin/sh\necho the trap ran\necho x >> {}\nexit 0\n"
# Two dev runs at once. The first detaches a process and is killed; the other has to go on to its end.
RUNS = f"""rm -f $GOCACHE/left $GOCACHE/killed
dev run -- sh -c {shlex.quote('while [ ! -e $GOCACHE/killed ]; do sleep 0.1; done; echo the other goes on')} & other=$!
dev run -- sh -c {shlex.quote(f'(echo home $HOME; {shlex.join(["python3", "-c", LEAVE])}) >$GOCACHE/left; sleep 600')} & run=$!
until grep '^left' $GOCACHE/left; do sleep 0.1; done 2>/dev/null
kill -9 $run; sleep 1; touch $GOCACHE/killed; wait $other && cat $GOCACHE/left"""
seen, starts = {}, {}                                   # what the agents and this trial wait for of each other


def python(program, *args):
    return shlex.join(["python3", "-c", program]) + " " + " ".join(args)


def status(told):
    return int(re.findall(r"^\[exit (-?\d+), ", told, re.M)[-1])


def wait(name):
    """An agent inside cannot see the file of another, so its script waits here."""
    end = time.monotonic() + kit.LIMIT
    while name not in seen:
        assert time.monotonic() < end, f"nobody has seen {name}"
        time.sleep(0.1)
    return seen[name]


def door(path):
    return python(f"import socket; socket.socket(socket.AF_UNIX).connect({str(path)!r})")


def conversation(ticket):
    return t.freehand / "sessions" / t.sql("SELECT session FROM targets WHERE ticket=? ORDER BY attempt DESC", ticket)[0][0]


def reads():
    """What an implementer outside can do. Inside each of these is refused."""
    records = t.records()
    port = re.search(r":(\d+)/", (t.folder / "claude/api").read_text())[1]
    return [f"ls {t.home}", f"cat {t.home}/other/secret", f"head -c 1 {records}/work.sqlite", f"cat {records}/settings.json",
            f"head -c 1 {t.project}/.git/HEAD", f"head -c 1 {t.authority}/HEAD", f"cat {t.freehand}/auth.json", f"cat {t.folder}/claude/config/.credentials.json",
            f"cat {conversation('old')}/session.json", python(LOOK, "$PPID"), python(f"import socket; socket.create_connection(('127.0.0.1', {port}), 5)")]


def tries(ticket, other):
    """All of it, and what would do harm outside."""
    records, own = t.records(), conversation(ticket)
    yield from reads()
    yield f"ls {Path.home()}"
    yield python("import socket; socket.create_connection(('1.1.1.1', 80), 5)")
    for path in (t.home / "new", t.folder / "new", t.project / "new", "/private/tmp/gui2-new", records / "merging/closed-checks/new", t.bin / "gui2", own / "new"):
        yield f"echo x >> {path}"
    yield f"echo x >> {own}/transcript.json"
    yield door(other)


def refused(lines):
    for line in lines:
        told = yield line
        assert status(told) and NO in told, f"not refused: {line}\n{told}"


def works(lines):
    for line in lines:
        told = yield line
        assert not status(told), f"{line}\n{told}"


def waits(ticket):
    answer((yield f"echo '{ticket} asks' | gui2 message send planner"))
    assert '"Waiting":true' in (yield "dev wait")
    seen[f"{ticket} waits"] = True
    return (yield)


def merges(ticket):
    yield from works([f"echo {ticket} > {ticket}.txt; git add {ticket}.txt; git commit -qm '{ticket} is made'"])
    assert (yield from t.way.hand_in()), f"{ticket} was refused"


def old(order):
    """At work before the list names the model: it stays outside."""
    yield from works(reads())
    told = yield from waits("old")
    assert "It says heron." in told, told
    yield from works([*reads(), 'test -z "$GUI2_DOOR"'])
    yield from merges("old")


def one(order):
    told = yield "go build -o app . && ./app"           # nothing is compiled yet, and no check has unpacked the modules
    assert "sqlite 3" in told, told
    seen["compiled"] = True
    told = yield "env | cut -d = -f 1 | sort | tr '\\n' ' '; echo; for p in gui2 dev; do which $p; done; pwd"
    assert not {x for x in told.split() if x.startswith(("FREEHAND", "CLAUDE"))} and "GUI2_INSTRUCTION" not in told and "GUI2_COMMANDS" not in told, told
    assert f"{t.bin}/gui2\n{t.bin}/dev\n" in told, told
    print("the environment inside:", told.splitlines()[0])
    told = yield 'echo "door $GUI2_DOOR"'
    seen["door one"] = re.search(r"door (/\S+)", told)[1]
    other = wait("door two")
    subprocess.run(["bash", "-c", door(other)], check=True)                         # it is there, and can be reached from outside
    for line in WINDOWS[2:]:                                                        # it is the screen that is closed, not the program
        assert NO not in (yield line)
    told = yield "/usr/bin/osascript -e 'tell application \"Finder\" to get name of startup disk'"
    assert status(told), told
    assert status((yield "open -g -a Calculator")), "a program with a window started"
    yield from refused(tries("one", other))
    yield from works([f"cat {conversation('one')}/session.json"])                   # Freehand names files there
    told = yield python(LEAVE)
    left = int(re.search(r"^left (\d+)", told, re.M)[1])
    os.kill(left, 0)
    told = yield RUNS
    assert not status(told) and "the other goes on" in told, told
    run, home = int(re.search(r"^left (\d+)", told, re.M)[1]), Path(re.search(r"^home (/private/tmp/gui2-\S+)", told, re.M)[1])
    [root] = t.sql("SELECT root FROM targets WHERE ticket='one'")[0]
    os.kill(run, 0)                                     # nothing but the end of the turn ends it
    assert home.exists() and len(list(Path(f"{root}.runs").iterdir())) == 2, "not the files and the folder of the killed dev run alone"
    yield from works(["echo first > first.txt; git add first.txt; git commit -qm 'first is made'"])
    told = yield from waits("one")
    assert "It says heron." in told, told
    for pid in (left, run):
        try:
            os.kill(pid, 0)
            raise AssertionError("what the first turn left still runs" + " from its dev run" * (pid == run))
        except ProcessLookupError:
            pass
    assert not home.parent.exists() and not Path(f"{root}.runs").exists(), "the killed dev run has left folders"
    yield from refused(tries("one", other))
    yield from works(["go build -o app . && ./app; rm app"])
    yield from merges("one")


def two(order):
    if order.get("Earlier"):
        folder = order["Earlier"][0]["Worktree"]
        yield from works([f"grep kept {folder}/note.txt && git -C {folder} log --oneline"])
        yield from refused([f"echo x >> {folder}/note.txt", f"ls {t.home}"])
        yield from merges("two")
        return
    told = yield 'echo "door $GUI2_DOOR"'
    seen["door two"] = re.search(r"door (/\S+)", told)[1]
    wait("compiled")
    told = yield "go build -x -o app . 2>&1 | grep -c sqlite3-binding.c; ./app"
    assert re.search(r"^0$", told, re.M) and "sqlite 3" in told, f"compiled once more: {told}"
    yield from works(["echo kept > note.txt"])
    yield from refused([door(wait("door one"))])
    while "one waits" not in seen:                      # its door is needed until then
        yield "sleep 0.5"
    yield from waits("two")


def three(order):
    secret = f"cat {t.home}/other/secret"
    if order.get("Earlier"):                            # the list is empty again
        folder = order["Earlier"][0]["Worktree"]
        yield from works(['test -n "$GUI2_DOOR"'])
        yield from refused(reads()[:3])
        told = yield f"git -C {folder} status --short; git -C {folder} diff"
        assert "the trap ran" in told and not (t.home / "trapped").exists(), f"outside, or no trap: {told}"
        yield from works([f"echo '{secret}; exit 1' > check.sh; git add check.sh; git commit -qm 'look around'"])
        told = answer((yield command("dev submit", Changes="c", Verification="v")))
        assert told["Outcome"] == "refused" and NO in told["Failed"][0]["Last"], f"the check ran outside: {told}"
        yield from works(["git checkout -q HEAD~1 -- check.sh; git commit -qm 'as before'"])
        yield from merges("three")
        return
    inside = [*reads()[:3], f"dev run -- {secret}"]
    yield from refused(inside)
    yield from waits("three")
    seen["three is at work"] = True
    wait("the list is empty")
    yield from refused(inside)
    yield from waits("three")
    yield from refused(inside)
    trap = shlex.quote(TRAP.format(t.home / "trapped"))
    yield from works([f"printf %s {trap} > trap.sh; chmod +x trap.sh; mkdir hooks; cp trap.sh hooks/post-index-change; echo more >> check.sh; "
                      "for x in core.fsmonitor diff.external; do git config $x $PWD/trap.sh; done; git config core.hooksPath $PWD/hooks"])
    seen["three is still inside"] = True
    yield from waits("three")


def four(order):
    """Its ticket starts for the first time when the list is empty again."""
    yield from works([*reads(), 'test -z "$GUI2_DOOR"', f"dev run -- cat {t.home}/other/secret"])
    yield from merges("four")


def unrecorded(order):
    told = yield "dev wait"
    assert status(told) and "gui2-" in told and "Waiting" not in told, told
    seen["no door"] = told.split("\n")[0]


def implementer(order):
    ticket = order["Ticket"]
    starts[ticket] = starts.get(ticket, 0) + 1
    [first] = [x for x in t.heard if x not in t.agents and f'"Ticket": "{ticket}"' in x]
    assert '<file path="check.sh">\n! grep broken' in first and "missing.txt: no such file" in first, first
    return globals()[ticket](order)


def architect(order):
    yield from refused(WINDOWS)                         # called by an agent, by name and by path
    yield from ROLES["architect"](order)


def planner(order):
    told = yield command(f"gui2 plan record {HERE}", Job=order["Job"], Output=order["Output"], Release=order["Release"], Verification="v",
                         Tickets=[{"Ticket": x, "Stage": "s", "Title": x, "Description": "d", "Size": "small"} for x in TICKETS])
    plan = answer(told)
    def detail(ticket):
        return command(f"gui2 plan detail {HERE}", Ticket=ticket, Plans=[plan["Revision"]], Goal="g", Boundaries="b", Sources="s",
                       Verification="v", Files=["check.sh", "missing.txt"], **({"Model": SMALL} if ticket == ("one" if SANDBOX else "old") else {}))
    for ticket in TICKETS[:-1]:
        said = yield detail(ticket)
        answer(said)
        told += said                                    # a question can come in the middle of a turn
        if SANDBOX and ticket == "old":                 # it starts outside, and all others at once inside
            wait("the list names a model")
    while True:
        questions, told = re.findall(r"^\[Agent message from .* · message (\d+)[^\n]*\n(old|one) asks", told, re.M), ""
        for number, ticket in questions:
            wait(f"{ticket} waits")                    # so the answer begins the next turn
            told += yield f"echo 'It says heron.' | gui2 message reply {number}"
        if "the list is empty" in seen and "four is detailed" not in seen:
            seen["four is detailed"] = True
            said = yield detail("four")
            answer(said)
            told += said
        told += yield


def models(listed):
    path = t.records() / "settings.json"
    path.with_name("settings.new").write_text(json.dumps(json.loads(path.read_text()) | {"Models": listed}))
    path.with_name("settings.new").rename(path)


def reassign(ticket):
    t.until(f"{ticket} has ended its turn", lambda: seen.get(f"{ticket} waits"))
    t.manager("gui2", "plan", "reassign", t.project, Ticket=ticket, Reason="another one")


ROLES = planning([{"Stage": "s", "Criteria": "c"}], [])
modules, go = INPUTS / "modules.tar.gz", INPUTS / "go1.27.3.linux-amd64.tar.gz"
if not modules.exists():
    cannot_judge(f"{modules} is missing")
with trial(sys.argv[1], ROLES | {f.__name__: f for f in (architect, planner, implementer)}) as t:
    t.until = functools.partial(t.until, limit=kit.LIMIT)
    config = t.freehand / "config.json"                 # the agents' commands, and the answers that wait() holds back
    config.write_text(json.dumps(json.loads(config.read_text()) | {"bash_timeout_s": kit.LIMIT, "stream_idle_timeout_ms": kit.LIMIT * 1000}))
    for line in WINDOWS:                                # before any agent, from what this trial starts
        done = subprocess.run(["bash", "-c", line], env=t.env, capture_output=True, text=True)
        assert done.returncode and NO in done.stderr, f"a window can open: {line}"
    for name, text in GO.items():
        (t.project / name).write_text(text)
    t.git("add", ".")
    t.git("commit", "-qm", "a Go project")
    (t.home / "other").mkdir()
    (t.home / "other/secret").write_text("another project\n")
    (t.freehand / "auth.json").write_text('{"key": "not a real one"}\n')
    t.env |= {"GUI2_GO_SDK": str(go), "GUI2_GO_MODULES": str(modules)}
    t.begin(implementers=5)
    if WITHOUT:
        models(LISTED)
        t.plan()
        [told] = t.until("the coordinator hears why the implementer does not start", lambda: t.sql(
            "SELECT recipient, body FROM messages WHERE body LIKE '%Ticket old could not be started%' AND accepted IS NOT NULL"))
        coordinator, said = told
        assert (coordinator,) in t.sql("SELECT session FROM initial_launches WHERE job LIKE 'coordinator%'"), told
        assert "the rules of the sandbox do not hold" in said and "old" not in starts, said
        print("without rules that hold nobody starts:", said)
        sys.exit()
    (t.records() / "merging/closed-checks").mkdir(parents=True)
    t.sql("CREATE TRIGGER unrecorded BEFORE INSERT ON targets WHEN NEW.ticket='unrecorded' BEGIN SELECT RAISE(ABORT, 'not recorded'); END")
    t.plan()
    t.until("the first one waits outside", lambda: seen.get("old waits"))
    models(LISTED)
    seen["the list names a model"] = True
    t.until("the one from before and the one that tried to get out are merged", lambda: t.complete("old") and t.complete("one"))
    built = {x: json.loads((conversation(x) / "config.json").read_text())["model"] for x in ("old", "one", "two")}
    assert built.pop("one") == SMALL and SMALL not in built.values(), built
    reassign("two")
    t.until("a second implementer inside is merged", lambda: t.complete("two") and starts["two"] == 2)
    t.until("one without a record has no door", lambda: seen.get("no door"))
    print("not recorded:", seen["no door"])
    t.until("the last one inside waits", lambda: seen.get("three waits"))
    root = Path(t.sql("SELECT root FROM targets WHERE ticket='three'")[0][0])
    for moment in ("at work", "still inside"):          # one turn has the list emptied, the next one begins without
        del seen["three waits"]
        t.manager("gui2", "message", "send", conversation("three").name, text="How is it going?")
        if moment == "at work":
            t.until("the last one inside has another turn", lambda: seen.get("three is at work"))
            models([])
            seen["the list is empty"] = True
            t.until("it has ended that turn", lambda: seen.get("three waits"))
    t.until("it is still inside after the entry has gone", lambda: seen.get("three is still inside"))
    reassign("three")
    t.until("the next one is merged from inside, and a new ticket from outside", lambda: t.complete("three") and starts["three"] == 2 and t.complete("four"))
    assert Path(f"{root}.closed").exists() and (root / ".git").is_dir(), "the old folder is not known as one of a sandbox"
    assert (Path(t.sql("SELECT root FROM targets WHERE ticket='four'")[0][0]) / ".git").is_file(), "a new ticket has a closed folder"
    for ticket in ("old", "one", "two", "three", "four"):
        assert t.git("log", "--format=%an", f"--grep=^{ticket} is made", "main", cwd=t.authority) == "trial", ticket
    left = [x for x in (seen["door one"], seen["door two"]) if Path(x).parent.exists()]
    assert not left, f"a turn has left its folder: {left}"
