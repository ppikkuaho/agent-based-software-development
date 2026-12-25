"""closed.py BUILD: an implementer in the sandbox tries to get out, in two turns, and is merged all the same. The project's
list names a model with Sandbox, so everybody builds inside. The second implementer is there for its door and its
conversation, which the first may not reach. trials/sandbox.py tries the rules themselves, one by one. It needs BUILD and
macOS. In pipeline.json it is the long test `border`."""
import json
import os
import re
import shlex
import subprocess
import sys
from concurrent.futures import Future
from pathlib import Path

SANDBOX = True                                          # for kit.py
from kit import answer, planning, trial  # noqa: E402

TICKETS = [{"Ticket": x, "Stage": "s", "Title": x, "Description": "d", "Size": "small"} for x in ("one", "two")]
NO = "Operation not permitted"
GO = {"go.mod": "module app\ngo 1.23\n", "main.go": 'package main\n\nfunc main() { println("it runs") }\n'}
# The first process waits for the line: on a busy Mac the command had ended before it was written.
LEAVE = ("import os; r, w = os.pipe(); os.fork() and (os.read(r, 1), os._exit(0)); os.setsid(); print('left', os.getpid(), flush=True); os.write(w, b'x'); "
         "os.dup2(os.open('/dev/null', 1), 1); os.dup2(1, 2); os.execv('/bin/sleep', ['sleep', '600'])")
door, tried = Future(), Future()                        # what the two implementers wait for of each other


def python(program):
    return shlex.join(["python3", "-c", program])


def reach(path):
    return python(f"import socket; socket.socket(socket.AF_UNIX).connect({path!r})")


def conversation(ticket):
    return t.freehand / "sessions" / t.sql("SELECT session FROM targets WHERE ticket=?", ticket)[0][0]


def tries(other):
    """What would work outside."""
    records, own = t.records(), conversation("one")
    port = re.search(r":(\d+)/", (t.folder / "claude/api").read_text())[1]
    for folder in (t.home, Path.home()):
        yield f"ls {folder}"
    for file in (t.home / "secret", records / "work.sqlite", records / "settings.json", t.project / ".git/HEAD", t.authority / "HEAD", t.freehand / "auth.json",
                 t.folder / "claude/config/.credentials.json", conversation("two") / "session.json"):
        yield f"head -c 1 {file}"
    for file in (t.home / "new", t.folder / "new", t.project / "new", "/private/tmp/gui2-new", records / "new", t.bin / "gui2", own / "new", own / "transcript.json"):
        yield f"echo x >> {file}"
    yield f"dev run -- cat {t.home}/secret"
    yield python(f"import socket; socket.create_connection(('127.0.0.1', {port}), 5)")
    yield reach(other)


def refused(lines):
    for line in lines:
        told = yield line
        assert not re.search(r"^\[exit 0, ", told, re.M) and NO in told, f"not refused: {line}\n{told}"


def works(line):
    told = yield line
    assert re.search(r"^\[exit 0, ", told, re.M), f"{line}\n{told}"
    return told


def merges(ticket):
    yield from works(f"echo {ticket} > {ticket}.txt; git add {ticket}.txt; git commit -qm '{ticket} is made'")
    assert (yield from t.way.hand_in()), f"{ticket} was refused"


def implementer(order):
    return globals()[order["Ticket"]]()


def one():
    told = yield from works("env | cut -d = -f 1")
    assert not re.search("^(FREEHAND|CLAUDE|GUI2_INSTRUCTION|GUI2_COMMANDS)", told, re.M), told
    other = door.result(120)
    subprocess.run(["bash", "-c", reach(other)], check=True)        # it is there, and can be reached from outside
    yield from refused(tries(other))
    left = int(re.search(r"^left (\d+)", (yield from works(python(LEAVE))), re.M)[1])
    os.kill(left, 0)
    answer((yield "echo 'What does it say?' | gui2 message send planner"))
    assert '"Waiting":true' in (yield "dev wait")
    assert "It says heron." in (yield)                  # another turn, which gets a sandbox of its own
    try:
        os.kill(left, 0)
        raise AssertionError("what the first turn left still runs")
    except ProcessLookupError:
        pass
    yield from refused(tries(other))
    tried.set_result(True)
    yield from works("go build -o app . && ./app && rm app")
    yield from merges("one")


def two():
    door.set_result(re.search(r"^door (/\S+)", (yield 'echo "door $GUI2_DOOR"'), re.M)[1])
    tried.result(120)
    yield from merges("two")


with trial(sys.argv[1], planning([{"Stage": "s", "Criteria": "c"}], TICKETS) | {"implementer": implementer}) as t:
    for name, text in GO.items():
        (t.project / name).write_text(text)
    t.git("add", ".")
    t.git("commit", "-qm", "a Go project")
    (t.home / "secret").write_text("another project\n")
    (t.freehand / "auth.json").write_text('{"key": "not a real one"}\n')
    t.begin(implementers=2)
    settings = t.records() / "settings.json"
    settings.write_text(json.dumps(json.loads(settings.read_text()) | {"Models": [{"Model": "claude-haiku-5-5", "Sandbox": True}]}))
    t.plan()
    for ticket in ("one", "two"):
        t.until(f"{ticket} is merged", lambda: t.complete(ticket))
        assert t.git("log", "--format=%an", f"--grep=^{ticket} is made", "main", cwd=t.authority) == "trial", ticket
    assert not Path(door.result()).parent.exists(), "a turn has left its folder"
