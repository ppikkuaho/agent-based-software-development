"""practice.py BUILD LIST N [--copies K] [--places P] [--model M --effort E [--maker NAME] [--real]] [--copy FOLDER] [--keep] [--workers laptop,srv1]: a practice project made from our own repository as it was at
an earlier commit, with orders that we have built already, and thrown away at the end. N is how many of the list, from its
beginning, or names with commas. Here a script hands in our own change of each ticket. A scenario of its own brings another
implementer, and more if it wants:

    SANDBOX = True                                      # before the import of kit
    with trial(sys.argv[1], {"implementer": mine}) as t:
        with practice(t, "trials/practice.json", 10, places=10) as tickets:
            t.until("the first is merged", lambda: t.complete(tickets[0]["Ticket"]), 3600)

If its implementers are to work in the sandbox, it begins with places=0, puts Models into settings.json of t.records(), and
then gives the places with gui2 production allowance: whoever starts before Models is there works outside.

It needs BUILD, macOS, Go and GUI 2's inputs, and two to four minutes for three tickets with the script. Ten at once with a real
model take longer than ten minutes, so start that detached and end it with kill PID:

    python3 trials/practice.py BUILD trials/practice.json 10 --places 10 --model M --effort E --real --copy FOLDER

With --copies K the source lies K times in the project, in c1/ to cK/, and each order comes once for each folder, as TICKET-1 to
TICKET-K: the first 10 of the list in five folders are 50 tickets. It stays one project with one line of merges. First the checks of
Base run once in each folder, one folder after the other, so that a merge runs only those of the folders that it changed. That takes
a minute or two for each. compare.py says beside its figures what such a run does not show.

Before the folder of the trial goes, it prints how large the caches of compiled code are, for the disk that a longer list needs.

LIST is {"Base": COMMIT, "Tickets": [{"Ticket", "Order", "Merged", "Kind", "Lines", "Sensitive", "Meets"}]}. Our repository and
our records are only read. What an order points to outside the repository lies in the folder SOURCES of the practice one. Base's
own checks run before each merge, also while the project's list names a model in the sandbox; CHECKS says what is left out there.

With --model and --effort the project's list has that model with Sandbox, and every order names it. With --real too the installed
Claude builds, on the owner's plan, and all other roles stay scripted, also the reviews. Then it ends when everything is
merged or nobody goes on. FOLDER gets what compare.py reads, also after a failure or a kill.

With --maker NAME the model is one of another maker, and the implementers ask it through the login of that name: with --real that
of GUI 2's own Freehand home, which has to have a key and be no sign-in, without it a scripted one of this trial.

With --workers the project has workers of its own in the pool, one on each machine named, if there is room at that moment. Each first gets
the inputs and makes main's checks once, some minutes before the first order goes out. While somebody else waits for the machine, its worker
is stopped, and the output says so. It also says where each check of a merge ran, and at the end what could not be removed there."""
import argparse
import contextlib
import difflib
import fcntl
import hashlib
import json
import re
import shutil
import sqlite3
import subprocess
import tempfile
from pathlib import Path

SANDBOX = True                                          # for kit.py: the tests of some tickets start one. A scenario says it itself
from compare import BESIDE, copied
from kit import HERE, LIMIT, MANAGER, NOBODY, REPO, Pool, answer, answers, cannot_judge, command, trial

SOURCES = "sources"
SHARE = Path.home() / ".local/share"
# Only from here a file is brought. Beside it are logins and the records of other projects, and a model of another maker may read this.
OPEN = [Path.home() / "Documents/artifacts", Path.home() / ".claude/skills", SHARE / "gui2-foundation", SHARE / "gui2-reference",
        SHARE / "gui2/setup", SHARE / "gui2/freehand/sessions", Path("/private/tmp")]
NOTE = (" Here the records and journals of GUI 2's own project, other machines and the pool are not there. Where this order asks for one of them, "
        "leave that part out and say so in the report. The same holds for the programs in trials/: they cannot be shown here. The check freehand of "
        "dev submit makes a complete build and runs the tests of Freehand. Before that, dev run can run each check with its command "
        "from pipeline.json.")
# The checks of Base as they can run here. GUI 2 has renamed the folder of the inputs since then. And its sandbox runs no program with
# special rights, so what needs ps is left out there, and only there.
PS, STOP = "/bin/ps > /dev/null 2>&1", "test_stop_ends_the_program_at_once"
# These tests of Base ask for the list of processes, which the sandbox has not, or can meet what their own worker still writes.
OLD = "TestOrderGetsToMainAndTheNextOneStarts|TestReturnToTheManagerLetsProductionGoOnUnlessPaused|TestMachineIsReadyAfterItsFirstRun"
GO, FREEHAND, USE = "go vet ./... && go test -count=1 ./...", "sh internal/sessions/freehand/tests/check.sh", "python3 trials/use.py"
CHECKS = {FREEHAND: f"{PS} || {{ echo 'left out, no ps in the sandbox: {STOP}'; perl -pi -e 's/def {STOP}/def left_out/' "
                    f"internal/sessions/freehand/tests/test_claude.py; }}; OFFLOAD_INPUTS=$GUI2_INPUTS {FREEHAND}",
          GO: f"if {PS}; then {GO}; else go vet ./... && go test -count=1 -skip '^({OLD})$' ./...; fi",
          USE: f"if {PS}; then {USE}; else echo 'left out, no ps in the sandbox'; fi"}
FIX = "8f0eebe3914614632930a5eacfee5cdd4e8cae84"         # without it the check freehand fails now and then on a busy Mac, whatever the change is
ONLY = ("The code of this order lies in {0}/, and every path in it starts there. Work only there. The other folders hold the same task for others; "
        "do not look into them.")
CACHES = "gocache", "closed", "closed-checks"           # of a project, in its folder merging
LARGE = 1_000_000                                       # bytes of one file or folder


def ours(*args, text=True):
    """Git in our repository, only to read."""
    return subprocess.run(["git", *args], cwd=REPO, capture_output=True, text=text, check=True).stdout


WORK = Path(ours("rev-parse", "--path-format=absolute", "--git-common-dir").strip()).parent
LIVE = SHARE / "gui2/projects" / hashlib.sha256(str(WORK).encode()).hexdigest()
POINTS = re.compile(rf"""gui2\ (?P<what>\w+\ \w+)\ {re.escape(str(WORK))}(?![\w/-])(?:\ (?P<ref>[0-9a-f]{{12,64}})\b)?
    |(?<![\w./-])(?P<path>(?:~|/Users|/tmp|/private/tmp|\.gui2)/[\w./@+-]*\w)|\b(?P<bare>[0-9a-f]{{12,64}})\b""", re.X)


def record(query, *args):
    with contextlib.closing(sqlite3.connect(f"file:{LIVE}/work.sqlite?mode=ro", uri=True, timeout=20)) as db:
        return next(iter(db.execute(query, args)), (None,))[0]


def chosen(file, which, copies=None):
    """Base and the tickets, each once for each folder if there are copies, in the order in which they came to our main: if two meet, ours of the later one has the earlier one."""
    given = json.loads(Path(file).read_text())
    rows = given["Tickets"]
    if str(which).isdigit():
        which = [r["Ticket"] for r in rows[:int(which)]]
    elif isinstance(which, str):
        which = which.split(",")
    if not which or (unknown := set(which) - {r["Ticket"] for r in rows}):
        raise SystemExit(f"not in {file}: {', '.join(unknown) if which else 'no ticket asked for'}")
    return given["Base"], copied(sorted((r for r in rows if r["Ticket"] in which), key=lambda r: int(ours("rev-list", "--count", r["Merged"]))), copies)


def plain(value):
    if isinstance(value, dict):
        return "\n\n".join(f"{k}: {plain(v)}" for k, v in value.items() if v)
    return "\n\n".join(f"{n}. {plain(v)}" for n, v in enumerate(value, 1)) if isinstance(value, list) else str(value)


class Sources:
    """Brings what the orders point to into the practice project, and says what it cannot bring."""
    def __init__(self, project, base):
        self.project, self.said = project, set()
        self.files = set(ours("ls-tree", "-r", "-t", "--name-only", base).splitlines())

    def order(self, row):
        o = given = json.loads((LIVE / "revisions" / row["Order"]).read_text())
        if "Goal" not in o:                             # the correction of a finding: this is the decision, and the ticket has the order
            o = json.loads(record("SELECT details FROM tickets WHERE ticket=?", row["Ticket"]))
        self.text = "\n".join(v for v in o.values() if isinstance(v, str))
        self.ticket, self.began = row["Ticket"], record("SELECT min(started) FROM attempts WHERE ticket=?", row["Ticket"])
        o["Reason"] = (o.get("Planned") or {}).get("Description") or given.get("Reason") or o["Title"]
        for name in o.get("Files") or []:
            if name not in self.files:
                self.say(f"{name}, one of its Files, is not in the repository at Base")
        texts = {k: POINTS.sub(self.point, o[k]) for k in ("Goal", "Boundaries", "Sources", "Verification", "Acceptance", "Reason")}
        texts["Verification"] += NOTE
        return texts | {k: o[k] for k in ("Ticket", "Title", "Kind", "ExpectedLines", "Sensitive", "Files") if o.get(k) is not None}

    def say(self, what):
        if (self.ticket, what) not in self.said:
            self.said.add((self.ticket, what))
            print(f"{self.ticket}: {what}", flush=True)

    def point(self, found):
        if found["path"]:
            return self.path(found["path"])
        kind, ref = (found["what"] or "text").split()[0], found["ref"] or found["bare"]
        if not ref and found["what"] == "architecture show":
            ref = record("SELECT revision FROM architecture_offers WHERE julianday(offered)<=julianday(?) ORDER BY rowid DESC", self.began)
        if not ref and found["what"] == "prepared inspect":
            kind, ref = "assignment", record("SELECT assignment FROM assignment_changes WHERE julianday(recorded)<=julianday(?) ORDER BY number DESC",
                                             self.began) or record("SELECT assignment FROM production_entry")
        there = list((LIVE / "revisions").glob(f"{ref}*")) if ref else []
        if len(there) != 1:
            if found["what"]:                           # a bare number can be that of a commit or a file
                self.say(f"{found[0]} gives no text that could be brought")
            return found[0].replace(str(WORK), str(self.project))
        text = there[0].read_text()
        with contextlib.suppress(ValueError):
            text = plain(json.loads(text))
        return self.keep(f"{kind}-{there[0].name[:12]}.md", text)

    def path(self, name):
        path = WORK / name if name.startswith(".gui2/") else Path(name).expanduser()
        if path == WORK:
            return str(self.project)
        real, roots = path.resolve(), OPEN
        if path.is_relative_to(WORK):
            if (inside := str(path.relative_to(WORK))) in self.files:
                return inside
            roots = [WORK / ".gui2"]
        root = next((r for r in roots if real.is_relative_to(r) and real != r), None)
        if not path.exists():
            self.say(f"{name} is not there any more")
        elif not root:
            self.say(f"{name} is not brought: it is not in one of the folders that are open for this")
        else:
            files = sorted(f for f in real.rglob("*") if f.is_file() and not f.is_symlink()) if real.is_dir() else [real, *self.beside(real)]
            if sum(f.stat().st_size for f in files) > LARGE:
                self.say(f"{name} is not brought: it is larger than {LARGE} bytes")
                return name
            for f in files:
                try:
                    text = f.read_text()
                except UnicodeDecodeError:
                    self.say(f"{f} is not brought: it is no text")
                    continue
                if record("SELECT julianday(?,'unixepoch')>julianday(?)", f.stat().st_mtime, self.began):
                    self.say(f"{f} has changed since the ticket began; it is brought as it is now")
                there = self.keep(f"{root.name}/{f.relative_to(root)}", text)
                name = there if f == real else name
            return name if real.is_file() else f"{SOURCES}/{root.name}/{real.relative_to(root)}"
        return name

    def beside(self, file):
        """Orders say: the patch PATH, and its trial beside it, NAME."""
        return [f for f in file.parent.iterdir() if f != file and f.suffix and f.is_file() and re.search(rf"(?<![\w./-]){re.escape(f.name)}(?![\w-])", self.text)]

    def keep(self, name, text):
        file = self.project / SOURCES / (name + ".txt" * name.endswith(".go"))      # Go would compile it
        file.parent.mkdir(parents=True, exist_ok=True)
        file.write_text(text.replace(str(WORK), str(self.project)))
        return str(file.relative_to(self.project))


@contextlib.contextmanager
def practice(t, file, which, places=2, model=None, effort=None, maker=None, copies=None, workers=()):
    """Makes the project in this trial and begins production. Gives the tickets, once all their orders are in line. At the
    end it waits for the checks that run, a minute or two on a busy Mac: outside the sandbox they have folders of their own
    in /tmp, which only they can remove. Another Ctrl-C ends them at once and can leave these. So can a dev run outside the
    sandbox that is under way, because nothing waits for it. What was in the sandbox leaves nothing: the kit removes it."""
    try:
        yield begin(t, file, which, places, model, effort, maker, copies, workers)
    finally:
        with contextlib.suppress(StopIteration):        # there are no records yet
            with open(t.records() / "merging.lock", "a") as lock:
                t.manager("gui2", "prepared", "pause", t.project)
                print("waiting for the checks that still run", flush=True)
                fcntl.flock(lock, fcntl.LOCK_EX)
                measured(t, copies)
            if workers:
                where(t)


def where(t):
    """For each round of merges, also a refused one: where its checks ran. Changes that were checked together have the output of the last."""
    print("Where the checks of each round of merges ran. One that had passed for the same files did not run again. One that fails for several "
          "changes together leaves no output, so that run is missing here.")
    for last, numbers, tickets, outcome in t.sql("""SELECT max(id), group_concat(id,', '), group_concat(coalesce(ticket,who),', '),
            group_concat(DISTINCT coalesce(outcome,'in line')) FROM merges GROUP BY coalesce(joined,id) ORDER BY max(id)"""):
        ran = [f"{f.name.removesuffix('.log')} on {', '.join(re.findall(r'^Ran on (.*)[.]$', f.read_text(errors='replace'), re.M)) or 'no place to its end'}"
               for f in sorted(t.records().glob(f"merging/output/{last}/*")) if f.is_file()]
        print(f"merge {numbers}: {tickets}: {outcome}: {'; '.join(ran) or 'no output of a check'}", flush=True)


def measured(t, copies):
    """What can be read only as long as the folder of the trial is there."""
    if copies:
        for outcome, what, seconds in t.sql("""SELECT outcome, group_concat(coalesce(ticket,'the checks of Base'),', '), max(json_extract(result,'$.Seconds'))
                FROM merges WHERE outcome IS NOT NULL GROUP BY outcome, coalesce(joined,id) ORDER BY max(id)"""):
            ran = sorted(json.loads(seconds or "{}"))
            print(f"{outcome}: {what}: {len(ran)} of the checks ran{': ' * bool(ran)}{', '.join(ran)}")
        print(BESIDE.format(copies))
    sizes = ", ".join(f"{name} {megabytes(t.records() / 'merging' / name)} MB" for name in CACHES)
    print(f"{t.sql('SELECT count(*) FROM completions')[0][0]} tickets are merged. Compiled code: {sizes}. gocache began with "
          f"{getattr(t, 'compiled_before', 0)} MB, a copy that shares its space on the disk", flush=True)


def megabytes(folder):
    told = subprocess.run(["du", "-sk", folder], capture_output=True, text=True).stdout.split()
    return int(told[0]) // 1024 if told else 0


def in_folder(order, row):
    """The order for one of the copies. dev run begins in the root, as pipeline.json there does."""
    folder = row["Folder"]
    note = NOTE.replace("check freehand", f"check freehand-{folder}").replace("from pipeline.json", "from the pipeline.json in the root of the repository")
    order["Verification"] = order["Verification"].replace(NOTE, note)
    root = f" Only {SOURCES}/, to which this order points, lies in the root of the repository." * any(f"{SOURCES}/" in str(v) for v in order.values())
    return order | {"Ticket": row["Ticket"], "Title": f"{order['Title']} ({folder})", "Goal": f"{ONLY.format(folder)}{root}\n\n{order['Goal']}",
                    "Files": [f"{folder}/{name}" for name in order.get("Files") or []]}


def fold(t, copies):
    """Puts what is in the index into c1/ to cK/. Gives the checks of each folder; so far main has none that says anything."""
    tree, checks = t.git("write-tree"), json.loads((t.project / "pipeline.json").read_text())
    t.git("read-tree", "--empty")
    for k in range(1, copies + 1):
        t.git("read-tree", f"--prefix=c{k}/", tree)
    t.git("clean", "-q", "-ffdx", "-e", f"/{SOURCES}", "-e", "/.gui2")
    t.git("checkout-index", "-a")
    (t.project / "pipeline.json").write_text(json.dumps({"fast": {"none": {"run": "true"}}}))
    return [{"fast": {f"{name}-c{n}": d | {"run": f"cd c{n} && {{ {d['run']}; }}", "uses": [f"c{n}/{use}" for use in d["uses"]]}
                      for n in range(1, k + 1) for name, d in checks["fast"].items()}, "budget": checks["budget"]} for k in range(1, copies + 1)]


def try_base(t, pipelines):
    """Each folder comes to main with its checks, so that they have passed before the first ticket and count for all that do not touch it."""
    for k, pipeline in enumerate(pipelines, 1):
        (t.project / "pipeline.json").write_text(json.dumps(pipeline, indent=1) + "\n")
        t.git("commit", "-qam", f"Practice: the checks of c{k}")
        for tries in range(3, 0, -1):                   # as our_change does: one that fails now and then on a busy Mac
            told = answer(subprocess.run(["gui2", "submit", t.project, t.git("rev-parse", "HEAD")], cwd=t.project, env=t.env, capture_output=True, text=True, timeout=1800).stdout)
            if told["Outcome"] == "merged":
                break
            if tries == 1 or not told.get("Failed"):
                raise SystemExit(f"Base does not pass in c{k}: {json.dumps(told, indent=1)}")
            print(f"c{k}: tried again after {', '.join(f['Check'] for f in told['Failed'])} failed", flush=True)
        print(f"Base has passed in c{k}", flush=True)


def begin(t, file, which, places, model, effort, maker, copies=None, workers=()):
    base, tickets = chosen(file, which, copies)
    t.git("fetch", "-q", "--no-tags", "--no-write-fetch-head", WORK, base)
    t.git("reset", "-q", "--hard", base)                # the kit's own first commit goes
    t.git("reflog", "expire", "--expire=now", "--all")
    t.git("prune", "--expire=now")
    sources = Sources(t.project, base)
    named = {"Model": model, "Effort": effort} if model else {}
    orders = [sources.order(row | {"Ticket": row.get("Task", row["Ticket"])}) | named for row in tickets]
    if copies:
        orders = [in_folder(order, row) for order, row in zip(orders, tickets)]
    if ours("merge-base", base, FIX).strip() != FIX:
        t.run("git", "apply", "--index", stdin=ours("show", "--format=", FIX))
    # No long tests of main: they are for this Mac as a whole, and one asks the real Claude. Under another name nobody runs them, and
    # a ticket that changes them still can.
    pipeline = t.project / "pipeline.json"
    text = re.sub(r'^  "(long|use)":', r'  "\1, not in practice":', pipeline.read_text(), flags=re.M)
    for run, here in CHECKS.items():
        assert text.count(json.dumps(run)) == 1, f"pipeline.json has no check {run}"
        text = text.replace(json.dumps(run), json.dumps(here))
    pipeline.write_text(text)
    print(f"In the sandbox these are left out: the check use and, of the check freehand, {STOP}, because they need ps; of the check go {OLD.replace('|', ', ')}", flush=True)
    assert not {"long", "use"} & json.loads(pipeline.read_text()).keys(), "pipeline.json has long tests in another form"
    if copies:
        t.git("add", "-f", "pipeline.json")
        pipelines = fold(t, copies)
    t.git("add", "-f", "pipeline.json", *[SOURCES] * (t.project / SOURCES).exists())
    t.git("commit", "-qm", "Practice: what the orders point to, checks that can run here, and no long tests")

    def architect(order):
        answer((yield command(f"gui2 architecture offer {HERE}", Job=order["Job"], Architecture="See docs/architecture.md" + " in the folder of your order" * bool(copies) + ".", Trace="t", Rationale="r",
                              Assignments=[{"ID": "practice", "Basis": "b"}])))
        for o in orders:
            answer((yield command(f"gui2 plan detail {HERE}", **o)))
        yield from answers(NOBODY)                      # implementers know it as the planner

    t.roles["architect"] = architect
    t.roles.setdefault("reviewer", reviewer)
    t.roles.setdefault("coordinator", lambda _: answers(NOBODY))
    # No other role has it, so none of them is ever real.
    listed = {"Models": [{"Model": model} | ({"Maker": maker} if maker else {"Sandbox": True})],
              "Roles": {r: {"Model": "scripted"} for r in ("architect", "coordinator", "implementer", "qa", "code")}} if model else {}
    # Modules: the archive of Go modules and, beside it, the other inputs of the checks
    live = json.loads((LIVE / "settings.json").read_text())
    if workers:
        t.pool = Pool(t, workers)
        listed["SDK"] = live["SDK"]                     # Go for Linux
    t.begin(implementers=0, assignment="Build the tickets that are in line.", Modules=live["Modules"], **listed)
    t.compiled()
    t.compiled_before = megabytes(t.records() / "merging/gocache")
    t.until("all orders are in line", lambda: t.sql("SELECT count(*) FROM ticket_details")[0][0] == len(orders), max(LIMIT, 10 * len(orders)))
    if copies:
        try_base(t, pipelines)
    if workers:
        t.pool.ready(t)
    t.manager("gui2", "production", "allowance", t.project, Slots=places, Decision="trial")
    return tickets


def reviewer(order):
    job = {k: order[k] for k in ("Job", "Kind", "Accepted", "Stage", "Revision", "IntegratedVersion")}
    answer((yield command(f"gui2 review record {HERE}", **job, Evidence="nobody has looked: a practice project")))


def added(before, after):
    before, after = before.splitlines(True), after.splitlines(True)
    return b"".join(line for what, _, _, a, b in difflib.SequenceMatcher(None, before, after, False).get_opcodes() if what != "equal" for line in after[a:b])


def our_change(t, tickets):
    """An implementer that hands in what we have merged for its ticket."""
    rows = {r["Ticket"]: r for r in tickets}

    def join(row, root):
        merged = row["Merged"]
        for line in ours("diff", "--no-renames", "--raw", f"{merged}^1", merged).splitlines():
            modes, name = line.split("\t")
            file, mode = root / name, modes.split()[1]
            if mode == "000000":
                file.unlink(missing_ok=True)
                continue
            before = b"" if modes.endswith("A") else ours("show", f"{merged}^1:{name}", text=False)
            text, now = ours("show", f"{merged}:{name}", text=False), file.read_bytes() if file.exists() else b""
            if now != before:                           # others were here first
                with tempfile.TemporaryDirectory(dir=t.folder / "tmp") as d:
                    three = [Path(d, n) for n in ("now", "before", "ours")]
                    for f, content in zip(three, (now, before, text)):
                        f.write_bytes(content)
                    done = subprocess.run(["git", "merge-file", "-p", *three], capture_output=True)
                    if done.returncode:
                        print(f"{row['Ticket']}: {name} has the lines of both sides", flush=True)
                        done = subprocess.run(["git", "merge-file", "-p", "--diff3", *three], capture_output=True)
                        # Only what ours adds: around it can stand lines of a ticket that is not in the list.
                        text = re.sub(rb"^<{7} .*\n((?s:.*?))^\|{7} .*\n((?s:.*?))^={7}\n((?s:.*?))^>{7} .*\n",
                                      lambda m: m[1] + added(m[2], m[3]), done.stdout, flags=re.M)
                    else:
                        text = done.stdout
            file.parent.mkdir(parents=True, exist_ok=True)
            file.write_bytes(text)
            file.chmod(int(mode[-3:], 8))

    def implementer(order):
        row = rows[order["Ticket"]]
        root = Path(re.search(r"^/.*", (yield "pwd"), re.M)[0], row.get("Folder", ""))
        earlier = [n for n in list(rows)[:list(rows).index(row["Ticket"])] if n in row["Meets"]]
        failed = 0
        while True:
            join(row, root)
            yield f"git add -A && git commit -qm 'Our own change of {row['Ticket']}'"
            while not all(t.complete(n) for n in earlier):
                yield "sleep 1"
            while not re.search(r"^\{", told := (yield command("dev submit", Changes="ours", Verification="ours")), re.M):
                if "killed after" not in told:
                    raise SystemExit(f"{row['Ticket']}: {told}")
            told = answer(told)
            if told["Outcome"] == "merged":
                return
            if told.get("Failed") and (failed := failed + 1) < 3:       # it has passed once: a check that fails now and then on a busy Mac
                print(f"{row['Ticket']}: tried again after {', '.join(f['Check'] for f in told['Failed'])} failed", flush=True)
            elif not told.get("Conflicts"):
                raise SystemExit(f"{row['Ticket']} is not merged: {json.dumps(told, indent=1)}")
            else:
                print(f"{row['Ticket']}: conflict in {', '.join(told['Conflicts'])}", flush=True)
            yield f"git reset -q --hard {told['Main']}"

    return implementer


def main():
    p = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    for name in ("build", "list", "which"):
        p.add_argument(name)
    p.add_argument("--copies", type=int)
    p.add_argument("--places", type=int, default=2)
    p.add_argument("--model")
    p.add_argument("--effort")
    p.add_argument("--maker")
    p.add_argument("--real", action="store_true")
    p.add_argument("--copy")
    p.add_argument("--keep", action="store_true")
    p.add_argument("--workers", type=lambda names: names.split(","), default=())
    a = p.parse_args()
    if bool(a.model) != bool(a.effort) or a.real and not (a.model and a.copy):
        p.error("--model and --effort belong together, and --real needs both and --copy")
    if a.maker is not None and not (a.maker and a.model):
        p.error("--maker needs the name of a login, --model and --effort")
    if a.copies is not None and a.copies < 1:
        p.error("--copies is the number of folders, at least 1")
    tickets = chosen(a.list, a.which, a.copies)[1]

    def reviewed():
        return t.sql("SELECT count(*) FROM review_reports")[0][0] == len(tickets)

    with trial(a.build, {}, real={a.model} if a.real else (), copy=a.copy, maker=a.maker) as t:
        if not a.real:
            t.roles["implementer"] = our_change(t, tickets)
        with practice(t, a.list, a.which, a.places, a.model, a.effort, a.maker, a.copies, a.workers):
            if a.real:                                  # GUI 2 itself tells the manager when nobody goes on, also before there were places
                before = t.sql("SELECT coalesce(max(id), 0) FROM messages")[0][0]
                t.until("all is reviewed or stands still", lambda: reviewed() or t.sql("SELECT 1 FROM messages WHERE recipient=? AND about LIKE 'open %' AND id>?", MANAGER, before), 6 * 3600)
                if a.maker and not t.sql("SELECT 1 FROM targets"):
                    cannot_judge(f"no ticket has begun: {t.silent}")
                for row in tickets:
                    print(f"{row['Ticket']} is {'' if t.complete(row['Ticket']) else 'not '}merged", flush=True)
                return
            for row in tickets:
                t.until(f"{row['Ticket']} is merged", lambda: t.complete(row["Ticket"]), 1800)
                print(f"{row['Ticket']} is merged", flush=True)
            t.until("every change is reviewed", reviewed)


if __name__ == "__main__":
    main()
