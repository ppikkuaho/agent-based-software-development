#!/usr/bin/env python3
"""Stops the session that speaks for the owner from starting a builder outside GUI 2.

  barrier.py install NAME        run by that session: puts it into Claude Code's settings, for this session
                                 in place of an earlier one. NAME: the other session that used to build for it
  barrier.py remove              takes it out
  barrier.py hook SESSION NAME   asked by Claude Code before an agent starts or a message goes out

It needs nothing of `core`, so it holds, and lets a repair through, whether or not that runs.
"""
import json, os, re, shlex, sys, time
from pathlib import Path

HERE = Path(os.environ.get("CORE_HOME") or Path.home() / ".local/share/gui2/core") / "commands"
SETTINGS = Path(os.environ.get("CLAUDE_CONFIG_DIR") or Path.home() / ".claude") / "settings.json"
MINE = HERE / "barrier.py"
MATCHER = "Agent|SendMessage"
# A missing file would make Python end with 2, and that refuses every agent of every conversation.
PREFIX = "[ ! -f {0} ] || python3 -I {0} hook ".format(shlex.quote(str(MINE)))
REASON = """Not started. What belongs into GUI 2 or one of its projects is built by GUI 2: tell its manager what is wanted.
If this only reads, checks, searches or compares, begin the text with "Read only: build nothing." and send it again.
If GUI 2 cannot work at all and this gets it going again, begin with "Repair:" and say what is broken. The owner sees it."""


def hook(session, name):
    event = json.load(sys.stdin)
    given = event.get("tool_input") or {}
    if event.get("session_id") != session:
        return
    # An address does not say whose it is, so it is asked too. So is an agent of this session, known by its ID.
    to = str(given.get("to"))
    if event["tool_name"] == "SendMessage" and not (to.startswith((name, "uds:")) or re.fullmatch("a[0-9a-f]{16}", to)):
        return
    text = str(given.get("prompt") or given.get("message") or "").lstrip()
    if text.startswith("Read only:"):
        return
    repair = text.startswith("Repair:")
    # Beside the installed script: Claude Code need not have CORE_HOME.
    with open(Path(__file__).with_name("barrier.log"), "a") as log:
        log.write("%s  %s  %s  %s\n" % (time.strftime("%Y-%m-%d %H:%M"), "repair" if repair else "refused",
                                        event["tool_name"], " ".join((given.get("description") or given.get("summary") or text).split())[:120]))
    if not repair:
        print(json.dumps({"hookSpecificOutput": {"hookEventName": "PreToolUse",
                                                 "permissionDecision": "deny", "permissionDecisionReason": REASON}}))


def ours(item):
    command = item.get("command")
    if item.get("type") != "command" or not isinstance(command, str) or not command.startswith(PREFIX):
        return False
    args = command[len(PREFIX):]
    try:
        words = shlex.split(args)
    except ValueError:
        return False  # We never write unfinished quotes or escapes.
    return len(words) == 2 and shlex.join(words) == args


def updated_groups(groups, command):
    for group in groups:
        if group.get("matcher") != MATCHER or not group.get("hooks"):
            yield group
            continue
        kept = []
        for item in group["hooks"]:
            if not ours(item):
                kept.append(item)
            elif command:
                kept.append({**item, "command": command})
                command = None
        if kept:
            yield {**group, "hooks": kept}
    if command:
        yield {"matcher": MATCHER, "hooks": [{"type": "command", "command": command, "timeout": 5}]}


def change(command):
    path = SETTINGS.resolve()
    whole = json.loads(path.read_text())
    before = whole.setdefault("hooks", {}).get("PreToolUse", [])
    after = list(updated_groups(before, command))
    if after == before:
        return
    whole["hooks"]["PreToolUse"] = after
    new = path.with_name(path.name + ".barrier")
    new.write_text(json.dumps(whole, indent=2, ensure_ascii=False) + "\n")
    new.chmod(path.stat().st_mode & 0o777)
    new.replace(path)


def install(name):
    HERE.mkdir(parents=True, exist_ok=True)
    MINE.write_bytes(Path(__file__).read_bytes())
    change(PREFIX + shlex.join([os.environ["CLAUDE_CODE_SESSION_ID"], name]))


if __name__ == "__main__":
    what, *rest = sys.argv[1:]
    {"hook": hook, "install": install, "remove": lambda: change(None)}[what](*rest)
