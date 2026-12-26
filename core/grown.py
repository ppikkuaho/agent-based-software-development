"""grown.py [RUNS]: how quick core is in a home that has grown, by default to 10,000 runs, some 2,000 agents and 6,500 items.
A few orders go to main as in trial.py, and their ended records are multiplied, in the proportions of the first hour of
26 December 2026. A long test, for the pool: 15 seconds on srv1. It is red if somebody would have to wait for core."""
import contextlib
import json
import random
import sqlite3
import statistics
import sys
import time

sys.dont_write_bytecode = True  # it runs in an agent's folder too
import trial  # noqa: E402

RUNS = int(sys.argv[1]) if sys.argv[1:] else 10_000
FOR_EACH_RUN = {"item": 0.65, "agent": 0.19, "change": 0.09}
START, ANSWER, FIND = 1.0, 0.5, 1.0  # seconds; find reads every text


def grow(path):
    """Clones what has ended. A record of another form than here ends it with a KeyError: then this has to follow."""
    random.seed(1)
    db = sqlite3.connect(path)
    of = {}
    for part, kind, key, value in db.execute("select part, kind, key, value from record order by id"):
        of.setdefault(kind, []).append((part, key, json.loads(value)))
    n, project = of["number"][0][2], str(trial.project)
    agents = [a for a in of["agent"] if a[2]["Name"].startswith("builder-")]
    count = dict.fromkeys(("run", *FOR_EACH_RUN), 0)

    def put(part, kind, key, value):
        db.execute("insert into record(part, kind, key, value) values(?, ?, ?, ?)", (part, kind, key, json.dumps(value)))

    def clone(kind, some):
        nonlocal n
        n += 1
        part, _, value = some[count[kind] % len(some)]
        count[kind] += 1
        return part, dict(value)

    for _ in range(RUNS):
        part, run = clone("run", of["run"])
        assert run["State"]["Is"] != 0, f"a run that is open: {run}"
        put(part, "run", str(n), run | {"N": n})
        for kind in (k for k, share in FOR_EACH_RUN.items() if random.random() < share):
            part, value = clone(kind, agents if kind == "agent" else of[kind])
            if kind == "agent":
                name = f"builder-{n}"
                folder = value["Folder"].removesuffix(value["Name"]) + name
                assert value["Run"] == 0, f"an agent with a turn: {value}"
                put(part, kind, name, value | {"Name": name, "Folder": folder})
                put("machines", "folder", folder, of["folder"][0][2] | {"Name": name})
                continue
            value["N"], _ = n, value["N"]
            put(part, kind, str(n), value)
            if kind == "item":
                quoted = f"{json.dumps(project)} {json.dumps(f'item {n}')}"
                for version in (1, 2):
                    put("documents", "version", f"{quoted} {version}", of["version"][0][2] | {"Text": "a word and " * 270})
                put("documents", "newest", quoted, of["newest"][0][2] | {"Name": f"item {n}", "Version": 2})
    db.execute("update record set value = ? where kind = 'number'", (str(n),))
    db.commit()
    db.close()
    print(f"grown to {count}, the last number is {n}")


def at_work():
    """The runs that are open, and agents with a turn."""
    with contextlib.closing(sqlite3.connect(f"file:{trial.home}/records.db?mode=ro", uri=True)) as db:
        values = [json.loads(v) for v, in db.execute("select value from record where kind in ('agent', 'run')")]
    return [v for v in values if v.get("Run") or v.get("State", {}).get("Is") == 0]


def took(*words, text=""):
    began = time.time()
    said = trial.core(*words, text=text)
    return time.time() - began, said


def quick(what, limit, seconds):
    middle, most = statistics.median(seconds), max(seconds)
    print(f"{what}: middle {middle * 1000:.0f} ms, most {most * 1000:.0f} ms")
    if middle > limit:
        slow.append(f"{what} takes {middle:.2f} s, and {limit} s is the most")


def grown(_):
    trial.start()
    for word in "abc":
        trial.order(trial.change(word))
    trial.order("touch red; " + trial.change("r"), "rm red; git commit -qam mended; echo r | core hand-in")
    trial.until("four orders are on main", lambda: {"a", "b", "c", "r"} <= set(trial.main_has()))
    trial.until("nothing is open", lambda: trial.core("list") == "Nothing is open.")
    trial.until("no turn is at work", lambda: not at_work())
    trial.sh("pkill -f 'housekeeping/keep.sh$'")
    trial.sh(f"pkill -f '^{trial.home}/housekeeping/versions/[^/]*/core serve$'")
    trial.until("core has ended", lambda: not trial.serving())
    grow(trial.home / "records.db")

    began = time.time()
    trial.start()
    quick("the start", START, [time.time() - began])
    quick("core list", ANSWER, [took("list")[0] for _ in range(15)])
    opened = [took("open", "person", text="an order") for _ in range(15)]
    quick("core open", ANSWER, [seconds for seconds, _ in opened])
    quick("core pass", ANSWER, [took("pass", n, "done", text="fine")[0] for _, n in opened])
    quick("core find", FIND, [took("find", "word", "and")[0] for _ in range(5)])
    trial.order(trial.change("last"))
    trial.until("an order gets to main", lambda: "last" in trial.main_has())
    assert not slow, "; ".join(slow)


slow = []
sys.exit(trial.run(grown))
