"""Tries compare.py on a made-up practice project: python3 trials/compare_test.py. Needs macOS and Go; a few minutes, no model.

Protects: what nobody reads is good. A comparison that says "pass" to a mistake, or "fail" to another name, would not be
noticed, because a hundred results are looked through by it alone."""
import json
import os
import shutil
import sqlite3
import subprocess
import sys
import tempfile
from pathlib import Path

REPO = Path(__file__).resolve().parents[1]
BASE = "e17d380"
# Tickets of ours after BASE, with their merges, and what is done to our change before it is the result here.
TICKETS = {"order-after-tickets": "0be0e5db8", "fix-order-before-planner": "e720f9a6a", "git-runs-no-hooks": "6c1dd36dc",
           "unknown-reply-says-what": "c47cbd22e", "fix-key-in-error": "0cdbf3702", "practice-none": "2b6860420", "no-such-commit": "0" * 40}
MERGED = "order-after-tickets", "fix-order-before-planner", "git-runs-no-hooks", "fix-key-in-error", "practice-none"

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
        git("checkout", "-q", "-b", name, base)
        git("cherry-pick", "-m1", "--no-commit", ours)
        if name == "fix-order-before-planner":              # the mistake: the correction itself is missing
            git("checkout", base, "--", "internal/work/normal.go")
        if name == "git-runs-no-hooks":                     # the same under another name, also in the tests
            for file in git("grep", "-l", "merging.New(", "--", "*.go").splitlines() + ["internal/merging/merging.go"]:
                text = (work / file).read_text().replace("merging.New(", "merging.Make(")
                (work / file).write_text(text.replace("func New(", "func Make("))
            subprocess.run(["go", "vet", "./..."], cwd=work, check=True)
        git("commit", "-qam", name)
        git("checkout", "-q", "main")
        git("merge", "-q", "--no-ff", "-m", f"Merge {name}", name)
    subprocess.run(["git", "clone", "-q", "--bare", work, folder / "authority.git"], check=True)

    session = folder / "home/sessions/s"
    session.mkdir(parents=True)
    (session / "config.json").write_text('{"model": "small", "reasoning_effort": "low"}')
    with sqlite3.connect(folder / "work.sqlite") as db:
        db.executescript("""CREATE TABLE merges (id INTEGER PRIMARY KEY, ticket, outcome, result, submitted, ended);
            CREATE TABLE targets (ticket, attempt, home, session); CREATE TABLE started_decisions (ticket, decision, reason);
            CREATE TABLE landings (ticket, attempt, cause); CREATE TABLE taken (ticket, attempt, reason); CREATE TABLE attempts (ticket, attempt, started);""")
        db.execute("INSERT INTO targets VALUES ('unknown-reply-says-what', 1, ?, 's')", (str(folder / "home"),))
        for n in range(2):
            db.execute("INSERT INTO merges(ticket,outcome,result,submitted,ended) VALUES ('unknown-reply-says-what','refused',?,'t','t')", ('{"Failed": [{"Check": "go", "Output": "/o"}]}',))
    (folder / "list.json").write_text(json.dumps({"Base": base, "Tickets": [
        {"Ticket": n, "Merged": c, "Kind": "repair" if n.startswith("fix") else "part", "Lines": 60 if n.startswith("git") else 9, "Meets": []} for n, c in TICKETS.items()]}))

    def compare(*more):
        done = subprocess.run([sys.executable, REPO / "trials/compare.py", folder / "list.json", folder / "authority.git", folder / "work.sqlite", *more], capture_output=True, text=True)
        assert done.returncode == 0, done.stderr
        print(done.stdout, flush=True)
        return done.stdout

    line = {r["Ticket"]: r for r in map(json.loads, compare().splitlines())}
    assert list(line) == list(TICKETS)
    same, wrong, other, never, freehand, none, lost = line.values()
    assert same["Tests"] == {"Outcome": "pass"} and same["OnlyOurs"] == same["OnlyResult"] == [] and same["Lines"]["Ours"] == same["Lines"]["Result"], same
    assert wrong["Tests"]["Outcome"] == "fail" and wrong["Tests"]["Failed"] == ["gui2/internal/work TestTheArchitectOrdersWithoutADesign"] and wrong["OnlyOurs"] == ["internal/work/normal.go"], wrong
    assert other["Tests"]["Outcome"] == "does not fit" and "merging.New" in other["Tests"]["Unfit"][0] and "no verdict" in other["Tests"]["Note"], other
    assert not never["Merged"] and never["Why"] == "last refused: failed go" and (never["Refused"], never["Model"], never["Effort"]) == (2, "small", "low"), never
    assert freehand["Tests"]["Outcome"] == "pass" and none["Tests"] == {"Outcome": "none", "NotRun": ["trials/kit.py"]}, (freehand, none)
    assert "NotCompared" in lost, lost
    shown = compare("--table")
    assert "| 2: 1 fail, 1 pass |" in shown and "| 1: 1 does not fit |" in shown, shown
    print("pass")
finally:
    shutil.rmtree(folder)
