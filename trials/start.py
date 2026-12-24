"""start.py BUILD: the installed Claude, with GUI 2's own login, is the architect of a trial. It has to run one gui2 command
through this build and end its turn. No scripted Claude shows that: whether the program installed today still does what
claude.py expects, and whether the build finds the login. Everybody else is scripted. It costs two small answers."""
import json
import os
import pwd
import re
import shutil
import socket
import subprocess
import sys
from pathlib import Path

from kit import cannot_judge, trial

FREEHAND = Path.home() / ".local/share/gui2/freehand"
USED_UP = "claude-plan-used-up-until"
ASK = "This is a trial of GUI 2 itself, and there is nothing to design. Run `gui2 message peers` once, then end your turn. Read nothing and hand in nothing."
real = json.loads((FREEHAND / "config.json").read_text())["claude"]
sessions = Path(real["config_dir"]) / "projects"


def signed_in():                                        # the login belongs to the account's name, and GUI 2 gives agents another
    env = os.environ | {"USER": pwd.getpwuid(os.getuid()).pw_name, "CLAUDE_CONFIG_DIR": real["config_dir"]}
    return subprocess.run([real["program"], "auth", "status"], env=env, capture_output=True).returncode == 0


def reachable():
    try:
        socket.create_connection(("api.anthropic.com", 443), 10).close()
        return True
    except OSError:
        return False


def ours(said):
    """Whether it is a fault of the build, and not one of the service, the plan, the login or the network."""
    if "is not signed in" in said:
        return signed_in()
    return "something Freehand does not know" in said


folder = None
try:
    with trial(sys.argv[1], {}) as t:
        folder = t.folder
        # All agents share the plan, and so the note that it is used up: nothing here may use paid credits.
        (t.freehand / USED_UP).symlink_to(FREEHAND / USED_UP)
        (t.folder / "claude/config/projects").symlink_to(sessions)          # Freehand looks for its conversation there
        program = t.folder / "claude/claude"
        program.rename(program.with_name("scripted"))
        # Of the two that start, only the architect works with this effort.
        program.write_text(f"""#!/bin/sh
case " $* " in *" --effort xhigh "*) ;; *) exec "$(dirname "$0")/scripted" "$@" ;; esac
HOME='{Path.home()}' CLAUDE_CONFIG_DIR='{real["config_dir"]}' exec '{real["program"]}' "$@"
""")
        program.chmod(0o700)
        t.begin(assignment=ASK)
        evidence, session = t.until("the architect has a conversation", lambda: t.sql(
            "SELECT evidence, session FROM initial_launches WHERE job LIKE 'architecture-%' AND session IS NOT NULL"))[0]
        result = Path(evidence, "result.json")
        try:
            t.until("the architect's turn has ended", result.exists)
        except SystemExit:
            if reachable():
                raise
            cannot_judge("Claude cannot be reached")
        turn = json.loads(result.read_text())["Outcome"]
        if turn["Status"] != "done":
            if ours(turn["Summary"]):
                raise SystemExit(turn["Summary"])
            cannot_judge(turn["Summary"])
        said = "".join(f.read_text() for f in (t.freehand / "sessions" / session / "log/outputs").iterdir())
        assert '"Role":"manager"' in said, f"gui2 message peers did not answer: {said}\n{turn['Summary']}"
        print({k: turn["Usage"][k] for k in ("model_calls", "input_tokens", "cached_tokens", "output_tokens")})
finally:                                                # nobody writes there any more
    if folder:
        for left in sessions.glob(re.sub(r"[^a-zA-Z0-9]", "-", str(folder)) + "*"):
            shutil.rmtree(left)
