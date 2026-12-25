"""Tries compare.py on a made-up practice project: python3 trials/compare_test.py. Needs macOS, Go, python3.14
and GUI 2's inputs; two to five minutes, no model.

Protects: what nobody reads is good. A comparison that says "pass" to a mistake, or "fail" to another name, would not be
noticed, because a hundred results are looked through by it alone. The same holds in a project of several folders, where in
addition one folder must not be taken for the other, and copies not for cases."""
import json
import os
import re
import shutil
import sqlite3
import subprocess
import sys
import tempfile
from pathlib import Path

REPO = Path(__file__).resolve().parents[1]
BASE = "75560ff"                                        # before OFFLOAD_INPUTS became GUI2_INPUTS
# Tickets of ours after BASE, with their merges, and what is done to our change before it is the result here.
TICKETS = {"list-as-text": "ad68e7060", "first-model-counts": "cbec5d678", "refusal-names-main": "2968fc759", "dev-run-limit": "7c201dbc1",
           "unknown-reply-says-what": "c47cbd22e", "instruction-stays": "7c9bdc0ee", "plists-any-home": "d03367e54", "no-such-commit": "0" * 40}
MERGED = [name for name in TICKETS if name not in ("unknown-reply-says-what", "no-such-commit")]
CORRECTION = ["internal/figures/calls.go", "internal/figures/figures.go", "internal/figures/quality.go"]

folder = Path(tempfile.mkdtemp(prefix="gui2-compare-test-", dir="/private/tmp"))
env = os.environ | {f"GIT_{who}_{what}": "trial@example.invalid" for who in ("AUTHOR", "COMMITTER") for what in ("NAME", "EMAIL")}


def git(*args):
    return subprocess.run(["git", "-C", work, *args], check=True, capture_output=True, text=True, env=env).stdout.strip()


try:
    work = folder / "work"
    subprocess.run(["git", "clone", "-q", "--shared", "--no-checkout", REPO, work], check=True)
    base = git("rev-parse", BASE)
    git("checkout", "-q", "-B", "main", base)
    for name in MERGED:
        ours = TICKETS[name]
        git("checkout", "-q", "-b", name)
        git("cherry-pick", "-m1", "--no-commit", ours)
        if name == "first-model-counts":                   # the mistake: the correction itself is missing
            git("checkout", base, "--", *CORRECTION)
        if name == "list-as-text":                          # the same under another name, also in the tests; later tickets meet it
            for file in "internal/work/submission.go", "internal/work/reviews.go", "internal/merging/merging_test.go":
                (work / file).write_text(re.sub(r"\bLines\b", "Rows", (work / file).read_text()))
            subprocess.run(["go", "vet", "./..."], cwd=work, check=True)
        git("commit", "-qam", name)
        git("checkout", "-q", "main")
        git("merge", "-q", "--no-ff", "-m", f"Merge {name}", name)
    subprocess.run(["git", "clone", "-q", "--bare", work, folder / "authority.git"], check=True)

    # As in a copy of the records: the folder with the session is gone.
    (folder / "execution-1").mkdir()
    (folder / "execution-1/result.json").write_text(json.dumps({"Outcome": {"Session": {"Home": "/gone", "ID": "s"}, "Model": "small", "Effort": "low"}}))
    with sqlite3.connect(folder / "work.sqlite") as db:
        db.executescript("""CREATE TABLE merges (id INTEGER PRIMARY KEY, ticket, outcome, result, submitted, ended);
            CREATE TABLE targets (ticket, attempt, home, session); CREATE TABLE started_decisions (ticket, decision, reason);
            CREATE TABLE landings (ticket, attempt, cause); CREATE TABLE taken (ticket, attempt, reason); CREATE TABLE attempts (ticket, attempt, started);""")
        db.execute("INSERT INTO targets VALUES ('unknown-reply-says-what', 1, '/gone', 's')")
        for n in range(2):
            db.execute("INSERT INTO merges(ticket,outcome,result,submitted,ended) VALUES ('unknown-reply-says-what','refused',?,'t','t')", ('{"Failed": [{"Check": "go", "Output": "/o"}]}',))
    (folder / "list.json").write_text(json.dumps({"Base": base, "Tickets": [
        {"Ticket": n, "Merged": c, "Kind": "repair" if n.startswith("first") else "part", "Lines": 60 if n.startswith("list") else 9, "Meets": []} for n, c in TICKETS.items()]}))

    def compare(*more, where=folder):
        done = subprocess.run([sys.executable, REPO / "trials/compare.py", *(where / f for f in ("list.json", "authority.git", "work.sqlite")), *more], capture_output=True, text=True)
        assert done.returncode == 0, done.stderr
        print(done.stdout, flush=True)
        return done.stdout

    line = {r["Ticket"]: r for r in map(json.loads, compare().splitlines())}
    assert list(line) == list(TICKETS)
    other, wrong, meets, ours, never, freehand, none, lost = line.values()
    assert other["Tests"]["Outcome"] == "does not fit" and "work.Lines" in other["Tests"]["Unfit"][0] and "no verdict" in other["Tests"]["Note"], other
    assert wrong["Tests"]["Outcome"] == "fail" and wrong["OnlyOurs"] == CORRECTION, wrong
    # Its test file at Base still has the form that list-as-text changed.
    assert meets["Tests"]["Outcome"] == "pass" and meets["OnlyOurs"] == meets["OnlyResult"] == [] and meets["Lines"]["Ours"] == meets["Lines"]["Result"], meets
    # Its test needs an import that another ticket of ours had brought.
    assert ours["Tests"]["Outcome"] == "ours does not fit" and "undefined: time" in ours["Tests"]["Unfit"][0] and "our change does not fit" in ours["Tests"]["Note"], ours
    assert not never["Merged"] and never["Why"] == "last refused: failed go" and (never["Refused"], never["Model"], never["Effort"]) == (2, "small", "low"), never
    assert freehand["Tests"]["Outcome"] == "pass" and none["Tests"] == {"Outcome": "none", "NotRun": ["trials/nightly.py", "trials/use.py"]}, (freehand, none)
    assert "NotCompared" in lost, lost
    shown = compare("--table")
    assert "| 1: 1 fail |" in shown and "| 1: 1 does not fit |" in shown, shown

    # The same task in two folders. Only the second result has the mistake, and its agent looked into the first folder.
    two, name = folder / "two", "first-model-counts"
    git("checkout", "-q", "--detach", base)
    git("cherry-pick", "-m1", "--no-commit", TICKETS[name])
    right = git("write-tree")
    git("checkout", base, "--", *CORRECTION)
    wrong, commit = git("write-tree"), base
    for subject, *trees in ("Practice", f"{base}^{{tree}}", f"{base}^{{tree}}"), (f"Merge {name}-1", right, f"{base}^{{tree}}"), (f"Merge {name}-2", right, wrong):
        git("read-tree", "--empty")
        for k, tree in enumerate(trees, 1):
            git("read-tree", f"--prefix=c{k}/", tree)
        commit = git("commit-tree", git("write-tree"), "-p", commit, "-m", subject)
    git("update-ref", "refs/heads/main", commit)
    subprocess.run(["git", "clone", "-q", "--bare", work, two / "authority.git"], check=True)
    (two / "list.json").write_text(json.dumps({"Base": base, "Tickets": [{"Ticket": name, "Merged": TICKETS[name], "Kind": "repair", "Lines": 9, "Meets": []}]}))
    shutil.copy(folder / "work.sqlite", two)
    with sqlite3.connect(two / "work.sqlite") as db:
        for k, command, said in (1, "cd c1 && go test ./... && git status", "\tmodified:   c2/go.mod\n"), (2, "grep -rn Lines .", "./c2/go.mod:1:x\n./c1/go.mod:1:x\n"):
            db.execute("INSERT INTO targets VALUES (?, 1, ?, ?)", (f"{name}-{k}", str(two), f"s{k}"))
            log = two / f"sessions/s{k}/log"
            (log / "outputs").mkdir(parents=True)
            (log / "outputs/o.txt").write_text(said)
            (log / "journal.jsonl").write_text("".join(json.dumps({"turn": 1} | e) + "\n" for e in (
                {"kind": "tool_call", "args": json.dumps({"command": command})}, {"kind": "tool_result", "output": "/gone/o.txt"})))
    first, second = map(json.loads, compare(where=two).splitlines())
    assert first["Tests"]["Outcome"] == "pass" and first["OnlyOurs"] == first["OnlyResult"] == first["Outside"] == [] and "Opened" not in first, first
    assert second["Tests"]["Outcome"] == "fail" and second["OnlyOurs"] == CORRECTION and "./c1/go.mod:1:x" in second["Opened"], second
    shown = compare("--table", where=two)
    assert "| 2 of 1 task: 1 pass, 1 fail |" in shown and f"{name}-2: its agent opened another folder" in shown and "built 2 times" in shown, shown
    print("pass")
finally:
    shutil.rmtree(folder)
