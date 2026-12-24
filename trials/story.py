"""story.py BUILD: a small Python project from its setup to both reviews, with nothing but GUI 2 and without Go. Two
tickets, the second needs the stage of the first and uses its code. The first asks the planner something, the second is
refused by the project's tests and then corrected. The agents are scripted. It needs only BUILD, and half a minute."""
import json
import re
import sys

from kit import HERE, answer, command, planning, trial

STAGES = [{"Stage": "one", "Criteria": "c"}, {"Stage": "two", "Criteria": "c", "Requires": ["one"]}]
TICKETS = [{"Ticket": f"ticket-{s}", "Stage": s, "Title": f"Ticket {s}", "Description": "d", "Size": "small"} for s in ("one", "two")]


def module(name, says, first=""):
    """Commands that write a module and its test, for the next commit."""
    test = f"import unittest, {name}\nclass T(unittest.TestCase):\n def test(self): self.assertIn('heron', {name}.say())\n"
    return f"cat > {name}.py <<'END'\n{first}\ndef say(): return {says}\nEND\ncat > test_{name}.py <<'END'\n{test}END\ngit add .; "


def implementer(order):
    ticket, says, word = order["Ticket"], "len(5)", "broken"
    if ticket == "ticket-one":
        answer((yield "echo 'What does it say?' | gui2 message send planner"))
        told = yield "dev wait"
        while not (found := re.search(r"It says (\w+)", told)):     # the answer can come before the turn ends
            told = yield
        word = found[1]
        says = f"'{word}'"
    name = ticket.removeprefix("ticket-")
    yield module(name, says) + f"git commit -qm '{ticket} says {word}'"
    if not (yield from t.way.hand_in()):
        refused.append(ticket)
        yield module(name, "one.say() + ', mended'", "import one") + f"git commit -qm '{ticket} says mended'"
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
    t.git("rm", "-q", "check.sh")
    (t.project / "pipeline.json").write_text(json.dumps({"fast": {"tests": {"run": "python3 -m unittest"}}}))
    t.git("commit", "-qam", "a Python project")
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
    t.until("the project's folder has what is on main", lambda: t.git("rev-parse", "HEAD") == t.git("rev-parse", "main", cwd=t.authority))
    assert t.run("python3", "-B", "-c", "import two; print(two.say())") == "heron, mended"
    assert refused == ["ticket-two"], refused
    assert t.sql("SELECT julianday(started) > (SELECT julianday(recorded) FROM completions WHERE ticket='ticket-one') FROM attempts WHERE ticket='ticket-two'") == [(1,)]
    for conversation in t.heard.values():
        numbers = re.findall(r"^\[(?:Agent message|Message from GUI 2).* · message (\d+)", conversation, re.M)
        assert len(numbers) == len(set(numbers)), conversation
    assert not t.sql("SELECT recipient,body FROM messages WHERE sender='' GROUP BY recipient,body HAVING count(*)>1")
