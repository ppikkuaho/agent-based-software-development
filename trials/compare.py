"""Each result of a practice project beside our own version: python3 trials/compare.py LIST AUTHORITY.GIT [WORK.SQLITE] [--table]

LIST is a file like trials/practice.json. It prints one JSON line for each ticket of it, or with --table one table by kind
and size. The results come from the main of the practice project, and nothing is written there or in our repository. Our
tests run on each result in the sandbox, because a model wrote it, so nobody has to read those that pass. "Does not fit"
and "NotCompared" are no verdict. Lines are [added, removed], without documents and data.

It needs macOS, Go and what practice.py --copy has kept. The time grows with LIST; compare_test.py, which tries this program on
a few tickets, takes one to three minutes."""
import argparse
import json
import os
import re
import shutil
import signal
import sqlite3
import subprocess
import sys
import tempfile
import time
from collections import Counter
from concurrent.futures import ThreadPoolExecutor
from contextlib import closing
from pathlib import Path

REPO = Path(__file__).resolve().parents[1]
PATH = "/opt/homebrew/bin:/usr/bin:/bin:/usr/sbin:/sbin"
INPUTS = Path.home() / ".local/share/gui2/inputs"
FREEHAND = "internal/sessions/freehand/"
UNFIT = "does not fit"
OURS_UNFIT = "ours does not fit"
NO_VERDICT = "no verdict on the result: our tests use names or forms that it does not have, so somebody has to read it"
NOT_ITS_FAULT = "nothing about the result: our change does not fit on the practice main just before it, not even with our own code"
SIZES = "up to 50 lines", "up to 200 lines", "more than 200 lines"
# As internal/figures/size.go has them.
TESTS = re.compile(r"(^|/)((tests?|trials|testdata|__tests__)/|test[_.][^/]*$)|[._](test|spec)\.\w+$")
NOT_PROGRAM = re.compile(r"(^|/)((vendor|node_modules)/|\.)|\.(md|rst|adoc|txt|jsonl?|ya?ml|toml|xml|plist|csv|tsv|svg|lock|sum|mod)$")


def run(*args, **how):
    done = subprocess.run([str(a) for a in args], capture_output=True, text=True, errors="replace", **how)
    if done.returncode:
        raise RuntimeError(f"{' '.join(map(str, args[:6]))}: {done.stderr.strip()[-1000:]}")
    return done.stdout


class Comparison:
    def __init__(self, folder, base, authority):
        """The commits of both sides come into one repository in the folder. So git writes nowhere else."""
        self.folder, self.sandbox, self.active = folder, folder / "sandbox", set()
        self.base, self.repository = base, folder / "both.git"
        run("git", "clone", "-q", "--bare", "--shared", REPO, self.repository)
        self.git("fetch", "-q", "--no-tags", Path(authority).resolve(), "+refs/heads/main:refs/practice")
        self.merged = {}
        for line in self.git("log", "--first-parent", "--format=%H %s", "refs/practice").splitlines():
            commit, _, subject = line.partition(" ")
            self.merged.setdefault(subject.removeprefix("Merge "), commit)
        run("go", "build", "-o", self.sandbox, "trials/sandbox.go", cwd=REPO)
        self.modules, self.cache = os.path.realpath(run("go", "env", "GOMODCACHE", cwd=REPO).strip()), folder / "cache"
        # Compiled once, from our own state. Each result gets a copy, so none can change what another one is tested with.
        self.files(base, folder / "base")
        run("nice", "go", "test", "-run", "^$", "./...", cwd=folder / "base", env=os.environ | {"GOCACHE": str(self.cache), "GOFLAGS": "-trimpath"})

    def git(self, *args, **env):
        return run("git", "-C", self.repository, *args, env=os.environ | env)

    def files(self, commit, place, tests=(), tree=None):
        """The files of the commit in a new folder, with these as they are in the tree. Git puts them together in its index:
        a link in the commit cannot lead it out of the folder."""
        index = {"GIT_INDEX_FILE": f"{place}.index", "GIT_WORK_TREE": str(place)}
        place.mkdir()
        self.git("read-tree", commit, **index)
        for name in tests:
            if entry := self.git("ls-tree", tree, "--", name):
                mode, _, blob = entry.split("\t")[0].split()
                self.git("update-index", "--add", "--replace", "--cacheinfo", f"{mode},{blob},{name}", **index)
            else:
                self.git("update-index", "--force-remove", "--", name, **index)
        self.git("checkout-index", "-a", **index)

    def change(self, commit):
        """Lines in code and in tests, the files, and those of them that are tests."""
        lines, files, tests = {"Code": [0, 0], "Tests": [0, 0]}, set(), []
        for row in self.git("diff", "--numstat", "--no-renames", "-z", f"{commit}^1", commit).split("\0")[:-1]:
            added, gone, name = row.split("\t")
            files.add(name)
            test = bool(TESTS.search(name)) or name.endswith(".go") and any(
                re.search(r'^(import )?\s*"testing"$', self.git("show", f"{c}:{name}"), re.M)
                for c in (f"{commit}^1", commit) if self.git("ls-tree", c, "--", name))
            if test:
                tests.append(name)
            if added != "-" and (test or not NOT_PROGRAM.search(name)):
                size = lines["Tests" if test else "Code"]
                size[0], size[1] = size[0] + int(added), size[1] + int(gone)
        return lines, files, tests

    def ticket(self, entry, number, records):
        line = {k: entry.get(k) for k in ("Ticket", "Kind", "Meets")} | {"Merged": self.merged.get(entry["Ticket"])}
        try:
            if records:
                line |= recorded(records, entry["Ticket"], line["Merged"])
            elif not line["Merged"]:
                line["Why"] = "not on the main of the practice project; its records say more"
            ours, files, tests = self.change(entry["Merged"])
            line["Lines"] = {"Ours": ours}
            if line["Merged"]:
                line["Lines"]["Result"], theirs, _ = self.change(line["Merged"])
                line |= {"OnlyOurs": sorted(files - theirs), "OnlyResult": sorted(theirs - files)}
                line["Tests"] = self.tests(entry["Merged"], line["Merged"], tests, self.folder / str(number))
        except Exception as why:                            # the others go on
            line["NotCompared"] = f"{type(why).__name__}: {why}"
        return line

    def tests(self, ours, result, tests, box):
        if not tests:
            return {"Outcome": "none"}
        # Our change on what the result was merged into, with the tests as earlier tickets left them, or else on Base.
        trees = []
        for state in f"{result}^1", self.base:              # it ends with 1 if there are conflicts, of which only those in tests matter here
            done = subprocess.run(["git", "-C", self.repository, "merge-tree", "--write-tree", "--name-only", "--no-messages", "-z",
                                   f"--merge-base={ours}^1", state, ours], capture_output=True, text=True)
            tree, *conflicts = done.stdout.split("\0")
            trees.append(tree)
            if done.returncode < 2 and not set(conflicts) & set(tests):
                break
        else:
            raise RuntimeError(f"our change of the tests does not fit on the practice main or on Base: {done.stderr or sorted(set(conflicts) & set(tests))}")
        passed, failed, unfit, left = self.once(result, tests, tree, box)
        blameless = unfit and self.once(trees[0], tests, tree, box)[2]        # the same files with our own code there
        if failed:                                          # what also fails on our own change cannot run in the sandbox
            wrong = self.once(ours, tests, ours, box)[1]
            left, failed = left + sorted(failed & wrong), failed - wrong
        told = {"Outcome": "fail" if failed else OURS_UNFIT if blameless else UNFIT if unfit else "pass" if passed else "none"}
        for name, some in (("Failed", sorted(failed)), ("Unfit", unfit[:5]), ("Note", unfit and (NOT_ITS_FAULT if blameless else NO_VERDICT)), ("NotRun", left)):
            if some:
                told[name] = some
        return told

    def once(self, commit, tests, tree, box):
        """These tests on this commit: which passed, which failed, what does not fit, and which did not run."""
        try:
            for d in ("home", "tmp"):
                (box / d).mkdir(parents=True)
            self.files(commit, box / "files", tests, tree)
            run("cp", "-cR", self.cache, box / "cache")
            there = [t for t in tests if (box / "files" / t).is_file()]
            go = [t for t in there if t.endswith("_test.go")]
            wanted = {n for t in go for n in re.findall(r"^func (Test\w+)\(", (box / "files" / t).read_text(), re.M)} - {"TestMain"}
            passed, failed, unfit = set(), set(), []
            left = [t for t in there if not t.endswith(".go") or t.startswith("trials/")]      # trials need a complete build
            if wanted:
                packages = sorted({f"./{Path(t).parent}" for t in go})
                passed, failed, unfit = read_go(self.inside(box, "go", "test", "-json", "-count=1", "-run", f"^({'|'.join(sorted(wanted))})$", *packages))
                if not unfit:                               # those that skipped themselves
                    left += sorted(wanted - passed - {f.rpartition(" ")[2].partition("/")[0] for f in failed})
            if any(t.startswith(FREEHAND) for t in tests) and (box / "files" / FREEHAND / "tests/check.sh").exists():
                more = read_freehand(self.inside(box, "sh", FREEHAND + "tests/check.sh"))
                passed, failed, unfit = passed | more[0], failed | more[1], unfit + more[2]
                left = [t for t in left if not t.startswith(FREEHAND)]
            return passed, failed, unfit, left
        finally:
            subprocess.run(["chmod", "-R", "u+rwx", box], stderr=subprocess.DEVNULL)
            shutil.rmtree(box, ignore_errors=True)

    def inside(self, box, *command):
        """What a command says in the sandbox, where it can write only in its box."""
        env = {"HOME": box / "home", "TMPDIR": box / "tmp", "GOCACHE": box / "cache", "GOMODCACHE": self.modules, "GOPROXY": "off", "GOFLAGS": "-trimpath",
               "GOTOOLCHAIN": "local", "TZ": "Europe/Helsinki", "LANG": "en_US.UTF-8", "USER": os.environ.get("USER", ""), "PATH": PATH,
               "GUI2_INPUTS": INPUTS, "OFFLOAD_INPUTS": INPUTS}      # the second is its name before ec13e3d
        rules = json.dumps({"Read": [self.modules, *([str(INPUTS.resolve())] if INPUTS.exists() else [])], "Write": [str(box)], "Env": [f"{k}={v}" for k, v in env.items()]})
        words = json.loads(run(self.sandbox, input=rules))
        self.active.add(rules)
        try:
            with open(box / "output", "w+b") as out:        # a file, because what was left running would hold a pipe open
                done = subprocess.run(["/usr/bin/nice", *words, *command], cwd=box / "files", stdin=subprocess.DEVNULL, stdout=out, stderr=out, timeout=1800)
                out.seek(0)
                return done.returncode, out.read().decode(errors="replace")
        finally:
            run(self.sandbox, "end", input=rules)
            self.active.discard(rules)


def read_go(told):
    """The tests that passed, those that failed, and what the compiler said if they do not fit."""
    status, text = told
    passed, failed, other, said, broken = set(), set(), set(), [], False
    for line in text.splitlines():
        try:
            e = json.loads(line)
        except ValueError:
            e = {"Output": line}
        action, test, output = e.get("Action"), e.get("Test"), e.get("Output", "")
        if not test:
            said.append(output.strip())
            if re.search(r"\[(build|setup) failed\]", output):
                broken = True
                other.discard(e.get("Package"))
            elif action == "fail" and not e.get("FailedBuild"):
                other.add(e["Package"])
        elif action == "pass" and "/" not in test:
            passed.add(test)
        elif action == "fail":
            failed.add(f"{e['Package']} {test}")
    failed = {f for f in failed if not any(g.startswith(f + "/") for g in failed)}      # the case, not also its test
    failed |= {p for p in other if not any(f.startswith(p + " ") for f in failed)}      # it ended outside of a test
    unfit = [s for s in said if re.search(r"\.go:\d+:\d+: ", s)] if broken else []
    if broken and not unfit or status and not failed and not broken:
        raise RuntimeError("the tests could not run: " + "\n".join(filter(None, said))[-1000:])
    return passed, failed, unfit


def read_freehand(told):
    """The same from side_by_side.py. Python finds a missing name only when the test runs."""
    status, text = told
    counted = re.search(r"^\d+ tests, (\d+) failed\n", text, re.M)
    if not counted:
        raise RuntimeError("the tests of Freehand could not run: " + text[-1000:])
    failed, unfit = set(text[counted.end():].split()), []
    for name in sorted(failed):
        output = text.partition(f"\n{name} ended with ")[2].partition(" ended with ")[0]
        if missing := re.search(r"^(ImportError|ModuleNotFoundError|NameError|AttributeError: .* has no attribute).*", output, re.M):
            failed.discard(name)
            unfit.append(f"{name}: {missing[0]}")
    return set(re.findall(r"^ok .* s  (\S+)$", text, re.M)), failed, unfit


def recorded(records, ticket, merged):
    with closing(sqlite3.connect(f"{Path(records).resolve().as_uri()}?mode=ro", uri=True, timeout=20)) as db:
        def last(query):
            return (db.execute(query, (ticket,)).fetchone() or [None])[0]
        line = {"Refused": last("SELECT count(*) FROM merges WHERE ticket=? AND outcome='refused'"), "Model": None, "Effort": None}
        if agent := db.execute("SELECT home,session FROM targets WHERE ticket=? ORDER BY attempt DESC", (ticket,)).fetchone():
            for file in Path(records).resolve().parent.glob("execution-*/result.json"):       # written when its first turn has ended
                used = json.loads(file.read_text())["Outcome"]
                if (used.get("Session") or {}).get("ID") == agent[1]:
                    line |= {"Model": used["Model"], "Effort": used["Effort"]}
                    break
            else:
                try:
                    used = json.loads((Path(agent[0]) / "sessions" / agent[1] / "config.json").read_text())
                    line |= {"Model": used.get("model"), "Effort": used.get("reasoning_effort")}
                except (OSError, ValueError) as why:
                    line["ModelMissing"] = str(why)
        if merged:
            return line
        refused = json.loads(last("SELECT result FROM merges WHERE ticket=? AND outcome='refused' ORDER BY id DESC") or "{}")
        checks = ", ".join(f["Check"] for f in refused.get("Failed") or [])
        reasons = (
            ("withdrawn", last("SELECT reason FROM started_decisions WHERE ticket=? AND decision='withdraw' ORDER BY rowid DESC")),
            ("submitted, the merge has not ended", last("SELECT submitted FROM merges WHERE ticket=? AND ended IS NULL")),
            ("last refused", checks and f"failed {checks}" or refused.get("Conflicts") and "conflict in " + ", ".join(refused["Conflicts"]) or refused and json.dumps(refused)[:500]),
            ("stopped in the merge", last("SELECT cause FROM landings WHERE ticket=? ORDER BY attempt DESC")),
            ("taken from its implementer", last("SELECT reason FROM taken WHERE ticket=? ORDER BY attempt DESC")),
            ("begun, never submitted", last("SELECT started FROM attempts WHERE ticket=? ORDER BY attempt DESC")))
        line["Why"] = next((f"{what}: {why}" for what, why in reasons if why), "never given out")
        return line


def table(entries, lines):
    cells = {}
    for entry, line in zip(entries, lines):
        size = SIZES[(entry["Lines"] > 50) + (entry["Lines"] > 200)] if entry.get("Lines") is not None else "not known"
        outcome = "not compared" if "NotCompared" in line else line["Tests"]["Outcome"] if line["Merged"] else "not merged"
        cells.setdefault(entry.get("Kind") or "not known", {}).setdefault(size, Counter())[outcome] += 1
    sizes = [s for s in (*SIZES, "not known") if any(s in row for row in cells.values())]
    print("|".join(["", " kind ", *(f" {s} " for s in sizes), ""]), "|---" * (len(sizes) + 1) + "|", sep="\n")
    for kind, row in sorted(cells.items()):
        print("|".join(["", f" {kind} ", *(f" {row[s].total()}: " + ", ".join(f"{n} {o}" for o, n in row[s].most_common()) + " " if s in row else " 0 " for s in sizes), ""]))
    print(f'\nThe number of tickets, and what our tests say. "none": our ticket brought no test that runs here. "{UNFIT}": {NO_VERDICT}. "{OURS_UNFIT}": {NOT_ITS_FAULT}.')


def main():
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("list"), parser.add_argument("authority"), parser.add_argument("records", nargs="?")
    parser.add_argument("--table", action="store_true")
    asked = parser.parse_args()
    chosen = json.loads(Path(asked.list).read_text())
    signal.signal(signal.SIGTERM, lambda *_: sys.exit(143))
    folder = Path(tempfile.mkdtemp(prefix="gui2-c-", dir="/private/tmp"))       # short: the path of a socket has a limit
    try:
        c = Comparison(folder, chosen["Base"], asked.authority)
        with ThreadPoolExecutor(4) as pool:
            jobs = [pool.submit(c.ticket, entry, n, asked.records) for n, entry in enumerate(chosen["Tickets"])]
            try:
                lines = []
                for job in jobs:
                    lines.append(job.result())
                    if not asked.table:
                        print(json.dumps(lines[-1], ensure_ascii=False), flush=True)
            except BaseException:                           # interrupted: nothing that a model wrote may stay running
                pool.shutdown(wait=False, cancel_futures=True)
                while not all(job.done() for job in jobs):
                    for rules in list(c.active):
                        subprocess.run([c.sandbox, "end"], input=rules, text=True, capture_output=True)
                    time.sleep(0.2)
                raise
        if asked.table:
            table(chosen["Tickets"], lines)
    finally:
        shutil.rmtree(folder)


if __name__ == "__main__":
    main()
