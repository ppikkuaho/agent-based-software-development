"""story.py BUILD: a whole small production, from the manager's go-ahead to both reviews. Two tickets, the second needs
the stage of the first. The first asks the planner something, the second is refused by the check and then corrected."""
import re
import sys

from kit import HERE, answer, command, planning, trial

STAGES = [{"Stage": "one", "Criteria": "c"}, {"Stage": "two", "Criteria": "c", "Requires": ["one"]}]
TICKETS = [{"Ticket": f"ticket-{s}", "Stage": s, "Title": f"Ticket {s}", "Description": "d", "Size": "small"} for s in ("one", "two")]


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


refused = []
with trial(sys.argv[1], planning(STAGES, TICKETS) | {
        "implementer": implementer, "coordinator": coordinator, "reviewer": reviewer}) as t:
    t.begin()
    design = t.plan()
    for stage in ("one", "two"):
        t.until(f"ticket {stage} is complete", lambda: t.complete(f"ticket-{stage}"))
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
