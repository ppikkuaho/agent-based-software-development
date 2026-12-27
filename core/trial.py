"""trial.py [BEFORE]: the whole program at work, in a home of its own that it removes again. Builders bring changes to main
while there is a new version, a conflict, a red check, a pause, a kill and another repository in place of the person's
folder. BEFORE is a folder with the code of core of the version in use, with the keep.sh of its home. It has to know core
use: the trial begins with it, goes on with the one from here, back, and there again, all under that keep.sh. Without
BEFORE everything is from here.
Everything is real but the agents: in place of core-freehand a script does the steps that stand in its order, one for each
turn. What an agent of Claude does with a message is not tried here; the check of core/agents/internal/turn/freehand has it."""
import json
import os
import shutil
import signal
import subprocess
import sys
import tempfile
import time
from pathlib import Path

AGENT = r'''#!/usr/bin/env python3
import os, pathlib, subprocess, sys
h = pathlib.Path(os.environ["FREEHAND_HOME"], "sessions", os.environ["CORE_AGENT"])
inbox = pathlib.Path(os.environ["CORE_HOME"], "agents/sessions", h.name, "inbox")
news = sorted((f for f in inbox.glob("*") if f.name.isdigit()), key=lambda f: int(f.name))
with open(h / "heard", "a") as heard:
    for f in news:
        heard.write(f.read_text() + "\n"); f.rename(f"{f}.heard")
if not os.environ["CORE_AGENT"].startswith("builder-"):
    sys.exit()  # its messages quote the orders of others
steps = (h / "front").read_text().split("\nSTEP\n")[1:]
done = h / "done"; k = len(done.read_text()) if done.exists() else 0
if (news or not k) and k < len(steps):
    done.write_text("x" * (k + 1))
    who = {f"GIT_{x}_{y}": "t@localhost" for x in ("AUTHOR", "COMMITTER") for y in ("NAME", "EMAIL")}
    sys.exit(subprocess.run(["bash", "-ec", steps[k].split("\nEND\n")[0]], env={**os.environ, **who}).returncode)
'''
here = Path(__file__).resolve().parent
top = Path(tempfile.mkdtemp(prefix="trial")).resolve()
home, gates, project, second = top / "h", top / "gates", top / "p.git", top / "q.git"
builds = top / "builds"
env = {**os.environ, "CORE_HOME": str(home), "CORE_AGENT": "person", "CORE_PROJECT": str(project), "PAUSE": "0.1",
       "PATH": f"{top / 'tools'}:{os.environ['PATH']}"}
began = time.time()
sys.stdout.reconfigure(line_buffering=True)  # it is read also when the check is cut off


def sh(line, **more):
    return subprocess.run(["bash", "-ec", line], env=env, cwd=top, text=True, capture_output=True, **more)


def core(*words, text="", of=project):
    try:
        done = subprocess.run([builds / "new/core", *words], env={**env, "CORE_PROJECT": str(of)}, cwd=top, input=text, text=True, capture_output=True, timeout=30)
    except subprocess.TimeoutExpired:
        raise AssertionError(f"core {' '.join(words)}: no answer within 30 s") from None
    assert done.returncode == 0, f"core {' '.join(words)}: {done.stdout}{done.stderr}"
    return done.stdout.strip()


def order(*steps, after=(), of=project):
    text = "A trial" + "".join(f"\nSTEP\n{s}\nEND\n" for s in steps)
    return core("open", "builder", *(["after", *after] if after else []), text=text, of=of).split(":")[0]


def change(line, file=""):
    """Steps of a shell: a line more in a file, its own if none is named, committed and handed in."""
    return f"echo {line} >> {file or line}.txt; git add -A; git commit -qm {line}; echo {line} | core hand-in"


def main_has(of=project):
    return sh(f"git --git-dir={of} grep -h '' main -- '*.txt'").stdout.split()


def until(what, true, limit=60):
    end = time.time() + limit
    while not true():
        assert time.time() < end, f"not within {limit} s: {what}"
        time.sleep(0.05)
    print(f"{time.time() - began:5.1f} s  {what}")


def times(name):
    """How often a gate was reached."""
    file = gates / f"{name}.reached"
    return len(file.read_text().split()) if file.exists() else 0


def gate(name):
    """A line of a shell that says it is there, once each time, and waits until the trial opens the gate."""
    return f"echo x >> {gates}/{name}.reached; until test -e {gates}/{name}; do sleep 0.05; done"


def let(name):
    (gates / name).touch()


def serving():
    return sh(f"pgrep -f '^{home}/housekeeping/versions/[^/]*/core serve$'").stdout.split()


def exchange(version):
    """Another version comes in with core use, while a builder's turn, his test and a check are at work. Gives the command,
    which goes on for the ten seconds until the version counts as up."""
    g = f"{version}{len(main_has())}"
    n = order(f"echo {g}c > gate; " + change(f"{g}c"))
    order(gate(f"{g}t") + "; " + change(f"{g}t"))
    order(f"core run '{gate(g + 'r')}; echo over'; " + change(f"{g}r"))
    until("a turn, a test and a check are at work", lambda: all(times(g + x) for x in "ctr"))
    old = serving()
    command = subprocess.Popen([builds / "new/core", "use", builds / version], env=env, cwd=top, text=True,
                               stdin=subprocess.DEVNULL, stdout=subprocess.PIPE, stderr=subprocess.STDOUT)
    until(f"the version {version} answers", lambda: serving() not in ([], old) and core("list"))
    time.sleep(0.5)
    for x in "ctr":
        assert times(g + x) == 1, f"{g + x} has begun again with the other version"
        let(g + x)
    until("all three are on main", lambda: all(g + x in main_has() for x in "ctr"))
    until("nothing is open", lambda: core("list") == "Nothing is open.")
    assert times(g + "t") == times(g + "r") == 1, "a turn or a test was done twice"
    assert "A trial" in core("read", n), "the text of an order from before is not found"
    return command


def killed():
    """core is killed, and up again."""
    old = serving()
    os.kill(int(old[0]), signal.SIGKILL)
    until("core is back after a kill", lambda: serving() not in ([], old) and core("list"))


def another_at_its_place():
    """Another repository lies where the person's folder was. Nothing of the project gets into it, and nothing of it into
    the project; its own folder follows again once it is back."""
    mine = top / "mine"
    core("write", "charter", "version", "0", text="the project's")
    mine.rename(top / "own")
    made = sh("git init -q -b main mine; cd mine; mkdir .gui2; echo theirs | tee .gui2/charter.md both.txt staged > open;"
              "git add .gui2 both.txt; git -c maintenance.auto=false -c user.name=t -c user.email=t@localhost commit -qm theirs; git branch other; git add staged")
    assert made.returncode == 0, made.stderr
    stands = lambda: {f: f.read_bytes() for f in mine.rglob("*") if f.is_file()}  # Git's own files too
    before = stands()
    said = "it was written"
    try:
        core("write", "charter", "version", "1", text="unseen")
    except AssertionError as why:
        said = str(why)
    order(change("away"))
    until("a change is on main without the folder", lambda: "away" in main_has())
    killed()
    order(change("still"))
    until("another is, after a new start", lambda: "still" in main_has())
    until("nothing is open", lambda: core("list") == "Nothing is open.")
    time.sleep(0.5)  # the folder would follow after that
    charter, after = core("read", "charter"), stands()
    changed = [str(f) for f in before.keys() | after.keys() if before.get(f) != after.get(f)]
    assert not changed, f"another repository at the recorded place was changed: {sorted(changed)[:9]}"
    assert charter == "the project's", f"the charter has become {charter!r}"
    assert "core projects move" in said, f"core write of the charter: {said}"
    shutil.rmtree(mine)
    (top / "own").rename(mine)
    order(change("back"))
    until("the folder that is back has followed", lambda: "back" in sh("cat mine/*.txt").stdout.split())


def in_use(command):
    until("core use has ended", lambda: command.poll() is not None)
    said = command.stdout.read()
    assert command.returncode == 0 and " is in use. " in said, f"core use: exit {command.returncode}: {said}"


def prepare(before):
    for folder in (gates, top / "tools", builds / "new", builds / "old", home / "machines", home / "housekeeping/versions"):
        folder.mkdir(parents=True)
    home.chmod(0o700)
    for version, code in ("new", here), ("old", Path(before or here).resolve()):
        built = sh(f"cd {code} && go build -o {builds}/{version}/core .")
        assert built.returncode == 0, built.stderr
    (top / "tools/df").write_text("#!/bin/sh\necho /dev/x 1 1 104857600 1% /\n")  # the trial does not hang on the disk here
    for file in (builds / "new/core-freehand", builds / "old/core-freehand"):
        file.write_text(AGENT)
    for file in (top / "tools/df", builds / "new/core-freehand", builds / "old/core-freehand"):
        file.chmod(0o755)
    shutil.copytree(builds / "old", home / "housekeeping/versions/first")
    shutil.copy(Path(before or here) / "housekeeping/keep.sh", home / "housekeeping")
    (home / "housekeeping/current").write_text(f"{home}/housekeeping/versions/first\n")
    (home / "machines/machines.json").write_text('{"here": {"places": 3, "processors": 1}}')
    (home / "projects.json").write_text(json.dumps({str(p): {"folder": str(top / mine), "orders": 8}
                                                   for p, mine in ((project, "mine"), (second, "second"))}))
    work = top / "work"
    work.mkdir()
    (work / "both.txt").write_text("first\n")
    (work / "check.sh").write_text(f"""if test -e red; then echo 'red on purpose'; exit 1; fi
for g in $(cat gate 2> /dev/null); do echo x >> {gates}/$g.reached; until test -e {gates}/$g; do sleep 0.05; done; done
""")
    # The second check is always green: a red one before it has to count all the same.
    (work / "project.json").write_text('{"limit": 120, "checks": [{"run": "sh check.sh"}, {"run": "true"}]}')
    made = sh(f"cd work; git init -q -b main; git add .; git -c user.name=t -c user.email=t@localhost commit -qm first;"
              f"git clone -q --bare . {project}; git clone -q {project} {top}/mine; git clone -q --bare . {second}; git clone -q {second} {top}/second")
    assert made.returncode == 0, made.stderr


def start():
    subprocess.Popen(["sh", home / "housekeeping/keep.sh"], env=env, cwd=top, start_new_session=True,
                     stdout=open(top / "keep.log", "w"), stderr=subprocess.STDOUT)
    until("core answers", lambda: serving() and core("list"))


def stop():
    """Ends core and what keeps it running. Each pattern names this home: on a Mac the core in use has the same names."""
    for own in (f"^sh {home}/housekeeping/keep.sh$", f"^{home}/housekeeping/versions/[^/]*/core serve$"):
        sh(f"pkill -f '{own}'")
    until("core has ended", lambda: not serving())


def trial(before):
    start()
    command = exchange("new")
    # Two builders change the same line, a third one's check is red at first, and a fourth waits for the first.
    again = "git fetch -q; git reset -q --hard origin/main; "
    a, d = (order(f"{gate('both')}; {change(x, 'both')}", again + change(x, "both")) for x in "ad")
    r = order("touch red; " + change("r"), "rm red; git commit -qam mended; echo r | core hand-in")
    b = order(change("b"), after=[a])
    until("both builders have begun", lambda: times("both") == 2)
    let("both")
    until("four orders are on main, after a conflict and a red check", lambda: {"a", "b", "d", "r"} <= set(main_has()))
    until("nothing is open", lambda: core("list") == "Nothing is open.")
    heard = (home / "agents/sessions" / f"builder-{int(r) + 1}/heard").read_text()
    assert "red on purpose" in heard, f"a red check got to main, or its builder did not hear why. He heard: {heard!r}"

    in_use(command)  # first, or a core that is killed would count as a version that does not come up
    # One project is paused, and in the pause core is killed: the check goes on, main stands still, and the other project works.
    order("echo pause > gate; " + change("p"))
    until("a check is at work", lambda: times("pause"))
    core("pause", "here", text="a trial")
    let("pause")
    killed()
    order(change("s"), of=second)
    until("a change is on main in the second project", lambda: "s" in main_has(second))
    assert "p" not in main_has(), "main has moved in the pause"
    assert "a trial" in core("list") and "a trial" not in core("list", of=second), "core list does not say whose pause it is"
    core("resume", "here")
    until("the change is on main after the pause", lambda: "p" in main_has())

    for version in ("old", "new") if before else ():
        in_use(exchange(version))

    words = main_has()
    assert len(words) == len(set(words)), f"twice on main: {words}"
    until("the person's folder has followed", lambda: sh("cat mine/*.txt").stdout.split() == words)
    assert not (home / "housekeeping/failed").exists(), "a version counts as failed"

    another_at_its_place()

    # A version that ends at once: core use says why, and the one before goes on.
    (builds / "broken").mkdir()
    for program in "core", "core-freehand":
        (builds / "broken" / program).write_text("#!/bin/sh\necho broken on purpose\nexit 1\n")
        (builds / "broken" / program).chmod(0o755)
    said = "a version that ends at once has come into use"
    try:
        core("use", str(builds / "broken"))
    except AssertionError as why:
        said = str(why)
    assert "broken on purpose" in said, said
    until("the version before a broken one is back", lambda: serving() and core("list"))


def run(what, before=None):
    """Does what in the home made for it, says why if it fails, and removes everything. Gives the exit code."""
    good = False
    try:
        prepare(before)
        print(f"{time.time() - began:5.1f} s  built")
        what(before)
        good = True
    except AssertionError as why:
        print("FAILED:", why)
        for line in ("cat keep.log h/housekeeping/said h/housekeeping/ended | tail -40", "cat h/housekeeping/current h/housekeeping/next",
                     "git --git-dir=p.git log --format='%h [%p] %s' main | head -20", "tail -n 12 h/machines/output/* | tail -80",
                     "tail -n 25 h/agents/sessions/*/heard | cut -c1-300"):
            print("--", line, "\n" + sh(line + " 2>&1").stdout)
    finally:
        while sh(f"pkill -KILL -f {top}/").returncode == 0:
            time.sleep(0.1)
        shutil.rmtree(top, ignore_errors=True)
    print("the whole program works" if good else "FAILED")
    return not good


if __name__ == "__main__":
    sys.exit(run(trial, *sys.argv[1:]))
