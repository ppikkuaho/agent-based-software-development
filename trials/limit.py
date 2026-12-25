"""limit.py BUILD: in the middle of a production Claude answers nobody any more: because the plan is used up, because
the login is gone, and because there is no connection. One implementer has committed, another has just asked the planner
something. After 90 seconds, or two minutes without a connection, it is over, and nobody helps: every ticket has to get
to main and every stage to its reviews. It prints how often Claude was asked meanwhile, and word for word what each was
told. Nobody may hear that an agent is out of reach. It needs only BUILD, and five minutes, nearly all of it waiting."""
import re
import sys
import time

from kit import HERE, answer, command, planning, trial

TICKETS = [{"Ticket": f"ticket-{n}", "Stage": s, "Title": f"Ticket {n}", "Description": "d", "Size": "small"} for n, s in (("a", "one"), ("b", "one"), ("c", "two"))]
STAGES = [{"Stage": "one", "Criteria": "c"}, {"Stage": "two", "Criteria": "c", "Requires": ["one"]}]


def implementer(order):
    ticket, word = order["Ticket"], "fine"
    go = f"touch '{t.folder}/{ticket}'; until test -e '{t.folder}/go'; do sleep 0.1; done"
    if ticket == "ticket-a":
        yield f"echo fine > {ticket}.txt; git add .; git commit -qm '{ticket} says fine'; {go}"
    if ticket == "ticket-b":
        told = yield f"{go}; echo 'What does it say?' | gui2 message send planner; dev wait"
        while not (found := re.search(r"It says (\w+)", told)):
            told = yield
        word = found[1]
    yield f"test -e {ticket}.txt || {{ echo {word} > {ticket}.txt; git add .; git commit -qm '{ticket} says {word}'; }}"
    assert (yield from t.way.hand_in()), "refused"


def coordinator(order):
    while True:
        told = yield
        for stage, design, version in re.findall(r"Everything planned for stage (\S+) of design (\w+) is on main, the last of it at (\w+)", told):
            answer((yield command(f"gui2 assess {HERE}", Stage=stage, Revision=design, IntegratedVersion=version, Evidence="seen")))


def reviewer(order):
    job = {k: order[k] for k in ("Job", "Kind", "Accepted", "Stage", "Revision", "IntegratedVersion")}
    answer((yield command(f"gui2 review record {HERE}", **job, Evidence="looked")))


for case, LENGTH in (("the plan is used up", 90), ("the login is gone", 90), ("there is no connection", 120)):
    with trial(sys.argv[1], planning(STAGES, TICKETS) | {"implementer": implementer, "coordinator": coordinator, "reviewer": reviewer}) as t:
        t.begin()
        t.plan()
        t.until("both implementers are at work", lambda: (t.folder / "ticket-a").exists() and (t.folder / "ticket-b").exists())
        began = time.time()
        # The login of the scripted Claude is this file.
        login = t.folder / "claude/config/.credentials.json"
        if case == "the plan is used up":
            t.refuse = {"failed": "429", "words": "You've hit your session limit · resets 3:45pm",
                        "limits": [{"status": "rejected", "resetsAt": int(began + LENGTH)}]}
        elif case == "the login is gone":
            login.unlink()
        else:                                               # the words of 2.1.357 for a host that no DNS knows
            t.refuse = {"failed": "529", "words": "API Error: Can't reach the API server — check your internet or DNS (ENOTFOUND)",
                        "more": {"error": "unknown"}, "ending": {"api_error_status": None}}
        (t.folder / "go").touch()
        t.until("it is over", lambda: time.time() > began + LENGTH, LENGTH + 10)
        asked, t.refuse = [round(x - began) for x in t.refused], None
        login.touch()
        print(f"{case}. Claude was asked after {asked} s", flush=True)
        try:
            for ticket in TICKETS:
                t.until(f"{ticket['Ticket']} is complete", lambda: t.complete(ticket["Ticket"]))
                print(f"{ticket['Ticket']} complete {time.time() - began - LENGTH:.0f} s after it was over", flush=True)
            t.until("all four reviews are recorded", lambda: len(t.sql("SELECT 1 FROM review_reports")) == 4)
        finally:
            roles = {s: r for r, s in t.sql("SELECT job, session FROM initial_launches")} | {s: k for k, s in t.sql("SELECT ticket, session FROM targets")}
            for sent, taken, to, sender, problem, body in t.sql("SELECT (julianday(sent)-2440587.5)*86400, (julianday(accepted)-2440587.5)*86400, recipient, sender, problem, body FROM messages ORDER BY id"):
                if sent > began - 1:
                    print(f"{sent - began:6.0f} {'-' if taken is None else round(taken - began):>5} {'GUI 2' if not sender else 'agent'} to {roles.get(to, to)[:24]}: {body[:260]!r} {problem or ''}")
        reported = t.sql("SELECT body FROM messages WHERE instr(body, 'could not be reached')")
        assert not reported, reported
        reasons = {p for p, in t.sql("SELECT DISTINCT problem FROM messages WHERE problem<>''")}
        # Without a connection the turn itself waits, so there may be no reason at all.
        assert (any(p.startswith("Its model cannot answer now: ") for p in reasons) or case == "there is no connection") and not any("exit status" in p for p in reasons), reasons
