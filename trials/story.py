"""story.py BUILD: a whole small production, from the manager's go-ahead to both reviews. Two tickets, the second needs
the stage of the first. The first asks the planner something, the second is refused by the check and then corrected."""
import re
import sys

from kit import answer, command, trial

HERE = '"$GUI2_PROJECT"'


def architect(order):
    answer((yield command(f"gui2 architecture offer {HERE}", Job=order["Job"], Architecture="a", Trace="t", Rationale="r",
                          Assignments=[{"ID": "greeting", "Basis": "b"}])))


def designer(order):
    answer((yield command(f"gui2 design offer {HERE}", Review=order["Review"], Design="d", Trace="t", Planning="p",
                          Stages=[{"Stage": "one", "Criteria": "c"}, {"Stage": "two", "Criteria": "c", "Requires": ["one"]}])))


def planner(order):
    tickets = [{"Ticket": f"ticket-{s}", "Stage": s, "Title": f"Ticket {s}", "Description": "d", "Size": "small"} for s in ("one", "two")]
    plan = answer((yield command(f"gui2 plan record {HERE}", Job=order["Job"], Output=order["Output"], Release=order["Release"],
                                 Verification="v", Tickets=tickets)))
    for ticket in tickets:
        answer((yield command(f"gui2 plan detail {HERE}", Ticket=ticket["Ticket"], Plans=[plan["Revision"]], Goal="g", Boundaries="b",
                              Sources="s", Verification="v")))
    while True:
        told = yield
        for number in re.findall(r"^\[Agent message from .* · message (\d+)", told, re.M):
            answer((yield f"echo 'It says heron.' | gui2 message reply {number}"))


def implementer(order):
    ticket, word = order["Ticket"], "broken"
    if ticket == "ticket-one":
        answer((yield "echo 'What does it say?' | gui2 message send planner"))
        told = yield "dev wait"
        while not (found := re.search(r"It says (\w+)", told)):     # the answer can come before the turn ends
            told = yield
        word = found[1]
    yield f"echo {word} > {ticket}.txt; git add .; git commit -qm '{ticket} says {word}'"
    if not (yield from t.way.hand_in()):
        refused.append(ticket)
        yield f"echo mended > {ticket}.txt; git commit -qam '{ticket} says mended'"
        assert (yield from t.way.hand_in()), "refused again"


def coordinator(order):
    while True:
        told = yield
        for stage, design, version in re.findall(r"Everything planned for stage (\S+) of design (\w+) is on main, the last of it at (\w+)", told):
            answer((yield command(f"gui2 assess {HERE}", Stage=stage, Revision=design, IntegratedVersion=version, Evidence="seen")))


def reviewer(order):
    job = {k: order[k] for k in ("Job", "Kind", "Accepted", "Stage", "Revision", "IntegratedVersion")}
    answer((yield command(f"gui2 review record {HERE}", **job, Evidence="looked")))


def release(t, what, revision, assignment):
    t.manager("gui2", what, "review", t.project, Revision=revision, Assignment=assignment, Decision="release", Reason="r", Evidence="e")


refused = []
with trial(sys.argv[1], {f.__name__: f for f in (architect, designer, planner, implementer, coordinator, reviewer)}) as t:
    t.begin()
    release(t, "architecture", re.search(r"handed in: (\w+)", t.told("An architecture was handed in"))[1], "greeting")
    design = re.search(r"handed in: (\w+)", t.told("A design for greeting was handed in"))[1]
    release(t, "design", design, f"planning-{design}")
    for stage in ("one", "two"):
        t.until(f"ticket {stage} is complete", lambda: t.sql("SELECT 1 FROM completions WHERE ticket=?", f"ticket-{stage}"))
        t.until(f"stage {stage} is accepted", lambda: t.sql("SELECT 1 FROM acceptances WHERE stage=?", f"design:{design}:{stage}"))
    for kind in ("functional-qa", "code-review"):
        t.until(f"{kind} of both stages is recorded", lambda: len(t.sql("SELECT 1 FROM review_reports WHERE job LIKE ?", f"{kind}:%")) == 2)
    t.until("every agent has taken its messages", lambda: not t.sql("SELECT 1 FROM messages WHERE accepted IS NULL AND recipient<>'manager'"))

    subjects = t.git("log", "--format=%s", "main", cwd=t.authority).splitlines()
    for subject in ("ticket-one says heron", "ticket-two says broken", "ticket-two says mended"):
        assert subjects.count(subject) == 1, (subject, subjects)
    for ticket, word in (("one", "heron"), ("two", "mended")):
        assert t.git("show", f"main:ticket-{ticket}.txt", cwd=t.authority) == word
    assert refused == ["ticket-two"], refused
    assert t.sql("SELECT julianday(started) > (SELECT julianday(recorded) FROM completions WHERE ticket='ticket-one') FROM attempts WHERE ticket='ticket-two'") == [(1,)]
    for conversation in t.heard.values():
        numbers = re.findall(r"^\[(?:Agent message|Message from GUI 2).* · message (\d+)", conversation, re.M)
        assert len(numbers) == len(set(numbers)), conversation
    assert not t.sql("SELECT recipient,body FROM messages WHERE sender='' GROUP BY recipient,body HAVING count(*)>1")
