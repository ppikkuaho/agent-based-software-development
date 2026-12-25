"""start.py BUILD: the installed Claude, with GUI 2's own login, is the architect of a trial. It has to run one gui2 command
through this build and end its turn. No scripted Claude shows that: whether the program installed today still does what
claude.py expects, and whether the build finds the login. Everybody else is scripted. It needs BUILD,
that login and ten seconds, and costs two small answers."""
import json
import sys
from pathlib import Path

from kit import cannot_judge, ours, trial

ASK = "This is a trial of GUI 2 itself, and there is nothing to design. Run `gui2 message peers` once, then end your turn. Read nothing and hand in nothing."
MODEL = "claude-opus-5-6"                               # that of every role, so the other one that starts gets another name

with trial(sys.argv[1], {}, real={MODEL}) as t:
    t.begin(assignment=ASK, Roles={"coordinator": {"Model": "scripted"}})
    evidence, session = t.until("the architect has a conversation", lambda: t.sql(
        "SELECT evidence, session FROM initial_launches WHERE job LIKE 'architecture-%' AND session IS NOT NULL"))[0]
    result = Path(evidence, "result.json")
    t.until("the architect's turn has ended", result.exists)
    turn = json.loads(result.read_text())["Outcome"]
    if turn["Status"] != "done":
        if ours(turn["Summary"]):
            raise SystemExit(turn["Summary"])
        cannot_judge(turn["Summary"])
    said = "".join(f.read_text() for f in (t.freehand / "sessions" / session / "log/outputs").iterdir())
    assert '"Role":"manager"' in said, f"gui2 message peers did not answer: {said}\n{turn['Summary']}"
    print({k: turn["Usage"][k] for k in ("model_calls", "input_tokens", "cached_tokens", "output_tokens")})
