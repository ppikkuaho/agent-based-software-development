"""planners.py BUILD: every released design has a planner of its own. In a new project three designs are released together,
and their planners wait for each other, so all three are at work at once. Then one of them writes an order, each hears a
question of its own implementer, one design is returned and comes back in a new version, and a fourth is released. Each
planner may hear only what is about its own design. It needs only BUILD, and half a minute to a minute."""
import re
import sys

from kit import HERE, answer, command, trial

NAMES = ("one", "two", "three")
heard = {}                                              # by design: what its planner was told after its first input, by number


def architect(order):
    yield command(f"gui2 architecture offer {HERE}", Job=order["Job"], Architecture="a", Trace="t", Rationale="r",
                  Assignments=[{"ID": x, "Basis": "b"} for x in (*NAMES, "four")])


def designer(order):
    version = 0
    while True:
        version += 1
        answer((yield command(f"gui2 design offer {HERE}", Review=order["Review"], Design=f"d{version}", Trace="t", Planning="p",
                              Stages=[{"Stage": order["Assignment"], "Criteria": "c"}])))
        while "The manager returned" not in (yield):
            pass


def planner(order):
    name = order["Functional"]["Stages"][0]["Stage"]
    mine = heard.setdefault(name, {})
    news = []

    def run(line):
        """A command, or the end of the turn. A message can come with the result of either."""
        told = yield line
        for number, text in re.findall(r"^\[.* · message (\d+).*\]\n(.*)", told, re.M):
            mine[int(number)] = text
            news.append((number, text))
        return told

    def plan(job, tickets):
        answer((yield from run(command(f"gui2 plan record {HERE}", **job, Verification="v", Tickets=[
            {"Ticket": f"{name}-{x}", "Stage": name, "Title": x, "Description": "d", "Size": "small"} for x in tickets]))))

    def write(ticket):
        answer((yield from run(command(f"gui2 plan detail {HERE}", Ticket=ticket, Goal="g", Boundaries="b", Sources="s", Verification="v"))))

    if name in NAMES:
        others = " && ".join(f"test -e '{t.folder}/plans-{x}'" for x in NAMES)
        yield from run(f"touch '{t.folder}/plans-{name}'; until {others}; do sleep 0.1; done")
    yield from plan({x: order[x] for x in ("Job", "Output", "Release")}, "ab")
    yield from write(f"{name}-a")
    while True:
        while news:
            number, text = news.pop(0)
            if found := re.match(r"Design (\w+) was released for planning", text):
                [job] = t.sql("SELECT a.job,release FROM planner_assignments a JOIN planning_reviews ON ref=release WHERE output=?", found[1])
                yield from plan({"Job": job[0], "Output": found[1], "Release": job[1]}, "c")
                yield from write(f"{name}-c")
            elif found := re.match(r"Please order (\S+)", text):
                yield from write(found[1])
            elif text == "Who are you?":
                answer((yield from run(f"echo 'I plan {name}.' | gui2 message reply {number}")))
            elif "more orders are wanted" in text:
                yield from run(command(f"gui2 plan exhausted {HERE}", Reason="not yet"))
        yield from run(None)


def implementer(order):
    ticket = order["Ticket"]
    if ticket.endswith("-a"):
        answer((yield "echo 'Who are you?' | gui2 message send planner"))
        told = yield "dev wait"
        while not (found := re.search(r"I plan (\w+)", told)):
            told = yield
        asked[ticket] = found[1]
    yield f"echo fine > {ticket}.txt; git add .; git commit -qm '{ticket} is made'"
    assert (yield from t.way.hand_in()), "refused"


def review(what, revision, assignment, decision="release", previous=""):
    return t.manager("gui2", what, "review", t.project, Revision=revision, Assignment=assignment, Previous=previous, Decision=decision,
                     Reason="r", Evidence="e")


def handed_in(name):
    return re.search(r"handed in: (\w+)", t.told(f"A design for {name} was handed in"))[1]


def planners():
    """The planner of each design by the stage of its plans, one entry for each version that was given to one."""
    rows = t.sql("SELECT DISTINCT a.rowid,x.stage,a.planner FROM planner_assignments a JOIN plans p USING(job) JOIN plan_tickets x USING(revision) ORDER BY 1")
    return [(stage, job) for _, stage, job in rows]


def quiet():
    """Every order is on main, and nobody has a message to take or an answer to give."""
    def is_so():
        return not t.sql("SELECT 1 FROM ticket_details WHERE ticket NOT IN (SELECT ticket FROM completions)") and not t.sql(
            "SELECT 1 FROM messages WHERE accepted IS NULL AND recipient<>'manager'")
    t.until("all that was ordered is on main and every message is taken", is_so)


asked = {}
with trial(sys.argv[1], {f.__name__: f for f in (architect, designer, planner, implementer)}) as t:
    t.begin()
    architecture = re.search(r"handed in: (\w+)", t.told("An architecture was handed in"))[1]
    refs = {x: review("architecture", architecture, x)["Ref"] for x in NAMES}
    designs = {x: handed_in(x) for x in NAMES}
    t.manager("gui2", "prepared", "pause", t.project)
    releases = {x: review("design", designs[x], f"planning-{designs[x]}")["Ref"] for x in NAMES}
    t.manager("gui2", "prepared", "resume", t.project)
    t.until("all three planners are at work at once", lambda: all((t.folder / f"plans-{x}").exists() for x in NAMES))
    own = {"one": "planner"} | {x: f"planner-{refs[x]}" for x in NAMES[1:]}
    for name in NAMES:
        t.until(f"{name}-a is on main", lambda: t.complete(f"{name}-a"))
    quiet()
    assert sorted(planners()) == sorted(own.items()), (planners(), own)
    assert asked == {f"{x}-a": x for x in NAMES}, asked
    print("three designs were planned at the same time, and each question reached the planner of its ticket")

    before = {x: set(heard[x]) for x in NAMES}
    [(session,)] = t.sql("SELECT session FROM initial_launches WHERE job=?", own["two"])
    t.manager("gui2", "message", "send", session, text="Please order two-b")
    t.until("two-b is on main", lambda: t.complete("two-b"))
    quiet()
    assert set(heard["two"]) > before["two"]
    for name in ("one", "three"):
        assert set(heard[name]) == before[name], f"an order of the planner of two woke that of {name}: {heard[name]}"
    print("an order of one planner woke neither of the others")

    review("design", designs["two"], f"planning-{designs['two']}", "return", releases["two"])
    again = handed_in("two")
    assert again != designs["two"]
    review("design", again, f"planning-{again}")
    t.until("two-c is on main", lambda: t.complete("two-c"))
    refs["four"] = review("architecture", architecture, "four")["Ref"]
    fourth = handed_in("four")
    review("design", fourth, f"planning-{fourth}")
    t.until("four-a is on main", lambda: t.complete("four-a"))
    quiet()
    assert planners()[3:] == [("two", own["two"]), ("four", f"planner-{refs['four']}")], planners()
    assert [again in text for text in heard["two"].values()].count(True) == 1, heard["two"]
    print("a new version reached the planner it had, and a design released later has its own")

    started = [job for job, in t.sql("SELECT job FROM initial_launches WHERE job LIKE 'planner%'")]
    assert sorted(started) == sorted({job for _, job in planners()}), started
    assert not t.sql("SELECT ticket FROM ticket_details GROUP BY ticket HAVING count(*)>1")
    every = {"one": designs["one"], "two": designs["two"], "again": again, "three": designs["three"], "four": fourth}
    for name, told in heard.items():
        others = [x for x, output in every.items() if x != name and (x, name) != ("again", "two") and output in str(told)]
        assert not others, f"the planner of {name} heard of {others}: {told}"
