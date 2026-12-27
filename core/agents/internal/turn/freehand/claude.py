"""Claude through the installed `claude` program and that program's own login.

Freehand runs the loop. Each model call is one run of `claude -p`, and no Claude process lives between two calls. When
Claude calls a tool, a hook defers the call and the program ends. Freehand runs the tool. The next run resumes the
session, the hook allows the call, and the tool server in this file returns Freehand's result. Only one call of an answer
can wait like this. The hook denies the others, and their results come with that of the first.

Freehand's transcript is the truth and Claude's saved session a copy of it. meta["claude"] says which session holds how
much of the transcript, at which entry, and what it has cost. A session that does not match is not repaired: a new one
starts with the transcript as text.

The first part is what the program starts itself, by file name: the tool server and the hook."""
from __future__ import annotations

import json
import os
import signal
import sys
import threading
import time


TOGETHER = ("This is no error. The call is run together with the first one of this answer, and its result stands there. "
            "Do not make it again.")


def watch(alive: str, program: int) -> None:
    """End the program when Freehand is gone. Its late answer would cost allowance and get into the session that a
    new Freehand goes on with."""
    with open(alive, "rb") as f:
        f.read()                                        # returns when Freehand no longer holds the other end
    os.kill(program, signal.SIGKILL)


def serve(plan: dict) -> None:
    """A minimal MCP server on standard input and output. It runs nothing, it only hands over a finished result."""
    threading.Thread(target=watch, args=(plan["alive"], os.getppid()), daemon=True).start()
    for line in sys.stdin:
        request = json.loads(line)
        method, reply = request.get("method"), {}
        if "id" not in request:
            continue
        if method == "initialize":
            reply["result"] = {"protocolVersion": request["params"]["protocolVersion"], "capabilities": {"tools": {}},
                               "serverInfo": {"name": "freehand", "version": "1"}}
        elif method == "tools/list":
            reply["result"] = {"tools": plan["tools"]}
        elif method == "tools/call":
            text = plan["result"] if plan["call"] else "Freehand did not answer this call."
            reply["result"] = {"content": [{"type": "text", "text": text}], "isError": not plan["call"]}
        elif method == "ping":
            reply["result"] = {}
        else:
            reply["error"] = {"code": -32601, "message": "unknown method"}
        print(json.dumps({"jsonrpc": "2.0", "id": request["id"], **reply}), flush=True)


def hook(plan: dict) -> None:
    """Allow only the call that Freehand has run. Of the calls in a new answer the first waits. The program asks about one
    after the other."""
    answer = {"hookEventName": "PreToolUse"}
    if json.load(sys.stdin)["tool_use_id"] == plan["call"]:
        answer["permissionDecision"] = "allow"
    elif not os.path.exists(plan["waits"]):
        open(plan["waits"], "x").close()
        answer["permissionDecision"] = "defer"
    else:
        answer |= {"permissionDecision": "deny", "permissionDecisionReason": TOGETHER}
    print(json.dumps({"hookSpecificOutput": answer}))


def add(plan: dict, n: str) -> None:
    """Give Claude piece *n* of what came in meanwhile, beside the result. The program starts the hooks of all pieces at
    once and passes them on in the order in which they end, so each waits until the program has seen the one before end."""
    os.symlink(str(os.getpid()), plan["piece"] + n)             # a link is there whole or not at all
    while int(n) and os.getppid() != 1:                         # 1: the program is gone
        try:
            os.kill(int(os.readlink(plan["piece"] + str(int(n) - 1))), 0)
        except ProcessLookupError:
            break
        except FileNotFoundError:                               # not yet begun
            pass
        time.sleep(0.005)
    print(json.dumps({"hookSpecificOutput": {"hookEventName": "PostToolUse", "additionalContext": plan["context"][int(n)]}}))


if __name__ == "__main__":
    with open(sys.argv[2], encoding="utf-8") as f:
        {"serve": serve, "hook": hook, "add": add}[sys.argv[1]](json.load(f), *sys.argv[3:])
    sys.exit()

# ---- in Freehand ------------------------------------------------------------------------------------------------- #
import contextlib  # noqa: E402
import itertools  # noqa: E402
import pwd  # noqa: E402
import re  # noqa: E402
import shlex  # noqa: E402
import subprocess  # noqa: E402
import tempfile  # noqa: E402
import uuid  # noqa: E402
from pathlib import Path  # noqa: E402
from types import SimpleNamespace  # noqa: E402
from typing import Any  # noqa: E402

from freehand.runtime import auth, compaction, imagefiles, providers  # noqa: E402

PREFIX = "mcp__freehand__"
CONTINUE = "Continue from where you left off."          # the program's own words after each resumed tool call
CONTEXT_MAX = 10_000                                    # UTF-16 units; the program cuts a hook's additionalContext beyond
RESULT_MAX = 500_000                                    # the most a tool may declare; without it 50,000 go to a file
ASTRA, ROUTER = "claude-gpt-6-3-astra", "http://127.0.0.1:8328"      # the router passes any other name on to Claude
ROUTER_REFUSED = "router_refused"
INTERRUPTED = "[interrupted by the user before this finished]"  # a literal in stock Freehand, Agent.interrupted()
EARLIER = "This is our conversation so far, as text. Continue it from its end.\n\n"
SETTINGS = {  # everything of the program's own that would reach Claude, repeat a request or change the program
    "CLAUDE_CODE_MAX_RETRIES": "0", "CLAUDE_CODE_DISABLE_NONSTREAMING_FALLBACK": "1",
    "CLAUDE_CODE_DISABLE_REFUSAL_FALLBACK": "1", "CLAUDE_CODE_DISABLE_MODEL_ACCESS_FALLBACK": "1",
    "DISABLE_AUTOUPDATER": "1", "DISABLE_UPDATES": "1", "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC": "1",
    "DISABLE_AUTO_COMPACT": "1", "DISABLE_COMPACT": "1", "ENABLE_TOOL_SEARCH": "false",
    "CLAUDE_CODE_DISABLE_AUTO_MEMORY": "1", "CLAUDE_CODE_DISABLE_CLAUDE_MDS": "1",
    "CLAUDE_CODE_DISABLE_ATTACHMENTS": "1", "CLAUDE_CODE_DISABLE_GIT_INSTRUCTIONS": "1",
    "CLAUDE_CODE_DISABLE_BACKGROUND_TASKS": "1", "MCP_PROTOCOL_NEGOTIATION": "legacy"}


def problem(cfg: dict[str, Any]) -> str | None:
    """Why no run can start. Whether the program is signed in only a run can tell."""
    given = cfg.get("claude") or {}
    program, folder = str(given.get("program") or ""), given.get("config_dir")
    if not os.path.isabs(program) or not os.access(program, os.X_OK):
        return f'Claude needs "claude": {{"program": "/absolute/path"}} in config.json; found {program!r}.'
    if not os.path.isabs(str(folder or "")):            # without it the program takes the person's own login and sessions
        return f'Claude needs a folder of its own: "claude": {{"config_dir": "/absolute/path"}}; found {folder!r}.'
    return None


def used_up() -> Path:
    """Until when the plan is used up and an answer would be charged to paid credits. All agents share the plan."""
    return Path.home() / ".local/share/gui2/freehand/claude-plan-used-up-until"     # today's program shares it too


def environment(cfg: dict[str, Any]) -> dict[str, str]:
    """Nothing is inherited except where things are and how long the cache of this role lives, so no key and no other
    setting from outside reaches the program. The program sends its login to the address here, so nobody can give one:
    it belongs to the one name, and the router puts its own login in the place of Claude's."""
    env = {k: os.environ[k] for k in ("HOME", "PATH", "TMPDIR", "LANG", "LC_ALL", "LC_CTYPE", "TZ") if k in os.environ}
    # The Keychain entry of the login belongs to the account's name. GUI 2 gives its workers a neutral one.
    env["USER"] = env["LOGNAME"] = pwd.getpwuid(os.getuid()).pw_name
    env["CLAUDE_CONFIG_DIR"] = str(cfg["claude"]["config_dir"])
    if life := os.environ.get("CLAUDE_CODE_PROMPT_CACHE_TTL"):
        env["CLAUDE_CODE_PROMPT_CACHE_TTL"] = life
    if limit := cfg.get("max_output_tokens"):
        env["CLAUDE_CODE_MAX_OUTPUT_TOKENS"] = str(limit)
    if cfg["model"] == ASTRA:
        env["ANTHROPIC_BASE_URL"] = ROUTER
    return {**env, **SETTINGS}


class Unknown(Exception):
    """The run went in a way this file does not know."""


def not_ours(when: str, blocks: list[dict[str, Any]]) -> Unknown:
    shown = json.dumps([{"type": b.get("type"), **b} for b in blocks])[:300]        # the kind first, so it is never cut
    return Unknown(f"a tool was answered by something other than Freehand {when} Claude's answer: {shown}")


class Claude(providers.Anthropic):
    """The transcript, and the name of its format, are those of the Messages API."""

    def apply_window(self, agent: Any) -> None:
        if seen := agent.meta.get("claude_window"):
            agent.cfg["context_window"] = min(seen, agent.cfg.get("context_window") or seen)

    def digest(self, resp: dict[str, Any], keep_reasoning: bool = True) -> tuple[
            list[dict[str, Any]], list[dict[str, Any]], str]:
        """An answer can be several items here: a call that Claude Code rejected stands with its error."""
        items = json.loads(json.dumps(resp["output"]))
        if not keep_reasoning:
            self.strip_reasoning(items)
        said = [b for i in items if i["role"] == "assistant" for b in i["content"]]
        calls = [{"call_id": b["id"], "name": b["name"], "arguments": json.dumps(b["input"]), "invalid": None}
                 for b in said if b["type"] == "tool_use" and b["id"] in resp["calls"]]
        return items, calls, "".join(b["text"] for b in said if b["type"] == "text")

    # ---- what another service behind the program does otherwise, see Astra ------------------------------------------ #
    def check_plan(self) -> None:
        with contextlib.suppress(OSError, ValueError):
            if time.time() < (until := float(used_up().read_text())):
                raise limit(f"The plan is used up until {time.strftime('%H:%M on %B %d', time.localtime(until))}. "
                            "Until then an answer would use paid credits, so Claude is not asked.")

    def paid_credits(self, info: dict[str, Any]) -> None:
        if not (info.get("resetsAt") or 0) > time.time():
            raise Unknown("the answer used paid credits, and it does not say when the plan can be used again")
        used_up().write_text(str(info["resetsAt"]))     # this answer is paid for, so it is used

    def is_asked(self, agent: Any, answered: str) -> bool:
        """Whether the model that *answered* is the one that was asked."""
        return answered.startswith(str(agent.cfg["model"]))

    def failure(self, run: Run, status: int | None, text: str) -> None:
        """Raise what only this service means by a failure. The others are the same for all."""
        if run.error == "authentication_failed" or status == 401:
            given = run.agent.cfg["claude"]
            raise auth.NeedLogin(
                f"Claude is not signed in ({text}). Sign in with the claude program itself: "
                f"CLAUDE_CONFIG_DIR={shlex.quote(given['config_dir'])} {shlex.quote(given['program'])} auth login")
        if run.error == "oauth_org_not_allowed":        # the plan has ended or is not paid; its words say what to do
            raise auth.NeedLogin(text)
        if run.error == "billing_error" or status == 429 and (run.limited or re.search(LIMIT, text)):
            raise limit(text)

    # ---- what a run is given ------------------------------------------------------------------------------------- #
    def wire(self, agent: Any, start: int, end: int | None = None) -> list[dict[str, Any]]:
        """The transcript from item *start* on, or up to *end*, as content blocks that also carry the role."""
        items = self.sendable(imagefiles.outgoing(agent, self.name)[start:end])
        items = self.materialize_images(items, agent.cfg.get("workdir") or "/")
        return [{"role": i["role"], **b} for i in items for b in (
            [{"type": "text", "text": i["content"]}] if isinstance(i["content"], str) else i["content"])]

    def unsent(self, agent: Any, held: dict[str, Any] | None) -> dict[str, Any] | None:
        """What the session *held* still lacks, or None when it does not match the transcript."""
        if not held or held["print"] != compaction.fingerprint(agent.items[:held["items"]]):
            return None
        if not any(Path(agent.cfg["claude"]["config_dir"]).glob(f"projects/*/{held['id']}.jsonl")):
            return None
        blocks = self.wire(agent, held["items"])
        results = [b for b in blocks if b["type"] == "tool_result"]
        rest = [b for b in blocks if b["type"] != "tool_result"]
        calls = held.get("calls", [held["call"]] if held["call"] else [])
        if any(b["role"] == "assistant" for b in blocks) or [b["tool_use_id"] for b in results] != calls:
            return None
        if not calls:
            return {"prompt": parted(rest) or [{"type": "text", "text": CONTINUE}]}
        given, context = [b["content"] for b in results], "\n\n".join(b.get("text", "") for b in rest)
        if any(b["type"] != "text" for b in rest) or not all(isinstance(r, str) for r in given):
            return None
        return {"call": held["call"], "result": joined(given), "context": pieces(context)}

    def branches(self, agent: Any) -> bool:
        """Whether a session fits this request, so that the agent itself can be asked at its end."""
        return self.unsent(agent, agent.meta.get("claude")) is not None

    def whole(self, agent: Any) -> list[dict[str, Any]]:
        """The prompt of a new session. Images stay images. An order that stays goes out as in the first session, so that
        it comes from the cache."""
        n = int(compaction.user_start(agent.items[0]))  # what begins the conversation, see front() in turn.py
        first, blocks = self.wire(agent, 0, n), self.wire(agent, n)
        if first and first[-1]["type"] == "text":       # the provider drops white space at the end of a message
            first[-1]["text"] = first[-1]["text"].rstrip()
        if all(b["role"] != "assistant" for b in blocks):
            return parted(first + blocks)
        out: list[dict[str, Any]] = [{"type": "text", "text": EARLIER}]
        for b in blocks:
            who = b["role"].title()
            if b["type"] == "tool_use":
                text = f"[Assistant tool call]: {b['name']}({json.dumps(b['input'], ensure_ascii=False)})"
            elif b["type"] == "tool_result":
                text = f"[Tool result]: {compaction.text(b['content'])}"
            elif b["type"] == "text":
                text = f"[{who}]: {b['text']}"
            elif b["type"] == "image":
                out += [{"type": "text", "text": f"[{who} image]:"}, b]
                continue
            else:                                       # thinking counts only in the session it was written in
                continue
            out.append({"type": "text", "text": text + "\n\n"})
        if not first:
            return out
        # The provider looks for the end of the order only 20 blocks back, so the texts after it are one.
        rest = [b for kind, some in itertools.groupby(out, lambda b: b["type"]) for b in (
            [{"type": "text", "text": "".join(b["text"] for b in some)}] if kind == "text" else some)]
        return parted(first + rest)

    # ---- one model call ------------------------------------------------------------------------------------------- #
    def send(self, agent: Any, token: str | None, kind: str) -> dict[str, Any]:
        cfg = agent.cfg
        if trouble := problem(cfg):
            raise providers.HTTPStatusError(200, trouble)
        self.check_plan()
        held = agent.meta.get("claude")
        new = self.unsent(agent, held)
        if new is None:
            held, new = None, {"prompt": self.whole(agent)}
        session = held["id"] if held else str(uuid.uuid4())
        agent.sending({"model": cfg["model"], "system": agent.prompt, "tools": self.tools(agent.tools),
                       "effort": cfg.get("reasoning_effort"), "resumed": held, "messages": agent.items}, "messages")
        agent._last_transport = "claude"
        with tempfile.TemporaryDirectory(prefix="claude-", dir=agent.state_dir) as name:
            folder = Path(name)
            argv = self.command(agent, folder, new, session, held)
            if new.get("call"):
                # Should Freehand die in this run, nobody knows whether the session took the result.
                agent.meta["claude"] = None
                agent.save_meta()
                agent.meta["claude"] = held
            run = Run(self, agent, new, session, held.get("cost") if held else 0.0)     # an older version kept no cost
            try:
                out = run.read(argv, folder)
            except Unknown as exc:
                agent.meta["claude"] = None
                raise error(200, "unknown_behavior",
                            f"Claude Code {run.version} did something Freehand does not know, so nothing of this "
                            f"answer was kept: {exc}") from None
        agent._last_wire = None
        items = agent.items + self.digest(out, bool(cfg.get("keep_reasoning_items", True)))[0]
        agent.meta["claude"] = None if run.cut else {
            "id": session, "items": len(items), "print": compaction.fingerprint(items), "call": out["call"],
            "calls": out["calls"], "at": run.at, "cost": run.cost}
        if run.window:
            agent.meta["claude_window"] = run.window
            self.apply_window(agent)
        return out

    def command(self, agent: Any, folder: Path, new: dict[str, Any], session: str, held: dict[str, Any] | None) -> list[str]:
        """The command line. Its files, and the prompt on standard input, lie in the private *folder*."""
        def put(name: str, data: Any) -> str:
            (folder / name).write_text(data if isinstance(data, str) else json.dumps(data), encoding="utf-8")
            return str(folder / name)
        cfg = agent.cfg
        argv = [cfg["claude"]["program"], "-p", "--output-format", "stream-json", "--input-format", "stream-json",
                "--verbose", "--include-partial-messages", "--model", str(cfg["model"]),
                "--effort", str(cfg.get("reasoning_effort") or "medium"),
                "--system-prompt-file", put("system.txt", agent.prompt), "--system-prompt-snapshot", "off",
                "--tools", "", "--strict-mcp-config", "--setting-sources", "", "--disable-slash-commands",
                "--permission-mode", "dontAsk"]
        settings: dict[str, Any] = {"includeGitInstructions": False, "autoMemoryEnabled": False,
                                    "autoCompactEnabled": False}
        if agent.tools:
            tools = [{"name": t["name"], "description": t["description"], "inputSchema": t["parameters"],
                      "_meta": {"anthropic/maxResultSizeChars": RESULT_MAX}} for t in agent.tools]
            plan = put("plan.json", {"tools": tools, "alive": str(folder / "alive"), "waits": str(folder / "waits"),
                                     "piece": str(folder / "piece-"), "call": new.get("call"), "result": new.get("result"),
                                     "context": new.get("context")})
            child = [sys.executable, "-I", "-S", os.path.abspath(__file__)]

            def hooks(*does: list[str]) -> list[dict[str, Any]]:
                return [{"matcher": "", "hooks": [{"type": "command", "command": "exec " + shlex.join([*child, *d])} for d in does]}]
            settings["hooks"] = {"PreToolUse": hooks(["hook", plan]), "PostToolUse": hooks(
                *(["add", plan, str(n)] for n in range(len(new.get("context", [])))))}
            argv += ["--mcp-config", put("mcp.json", {"mcpServers": {"freehand": {
                         "type": "stdio", "command": child[0], "args": [*child[1:], "serve", plan]}}}),
                     "--allowedTools", ",".join(PREFIX + t["name"] for t in agent.tools)]
        argv += ["--settings", put("settings.json", settings)]
        if held:
            argv += ["--resume", session, *([] if held["call"] else ["--resume-session-at", held["at"]])]
        if agent._compacting:                           # a summary leaves no session and changes none
            argv += ["--no-session-persistence", *(["--fork-session"] if held else [])]
        elif not held:
            argv += ["--session-id", session]
        blocks = [{k: v for k, v in b.items() if k != "role"} for b in new.get("prompt", [])]
        # client_composed: an application wrote this, so no /command is run and no @file read
        prompt = {"type": "user", "message": {"role": "user", "content": blocks}, "session_id": session,
                  "parent_tool_use_id": None, "client_composed": True}
        put("prompt.jsonl", json.dumps(prompt) + "\n" if blocks else "")
        return argv


class RetryRequest(providers.HTTPStatusError):
    """The router asks for a short wait before repeating this request."""


class Astra(Claude):
    """The one model that the program reaches through the router on this machine. Claude's plan says nothing about it,
    nor it about Claude's plan. The login is the same, but only the program can say that it is gone, not the router."""
    api_base = ROUTER                                   # for Freehand's words about a failure, see environment()

    def check_plan(self) -> None:
        pass

    def paid_credits(self, info: dict[str, Any]) -> None:
        pass

    def is_asked(self, agent: Any, answered: str) -> bool:
        return answered in (ASTRA, "gpt-6.3-astra")

    def failure(self, run: Run, status: int | None, text: str) -> None:
        if not status and run.error == "authentication_failed":
            super().failure(run, status, text)
        named = re.search(r"\(retry after (\d+)s\)", text)
        if status == 429 and named and int(named[1]) <= 60:
            raise RetryRequest(status, error_body("rate_limit_error", text))
        if status or not re.search(CONNECTION, text):   # with 401 Freehand would tell the person to give it a key
            raise error(403 if status == 401 else status or 200, ROUTER_REFUSED, text)


def parted(blocks: list[dict[str, Any]]) -> list[dict[str, Any]]:
    """An empty line between texts that begin a turn together. Claude would read them as one. It stands before the
    later one, so that the first stays as it is."""
    return blocks[:1] + [{**b, "text": "\n\n" + b["text"]} if b["type"] == before["type"] == "text" else b
                         for before, b in zip(blocks, blocks[1:])]


def pieces(context: str) -> list[str]:
    """What one hook each can add, cut behind the end of a line where there is one."""
    rest, out = context.encode("utf-16-le"), []
    while rest:
        piece = rest[:2 * CONTEXT_MAX].decode("utf-16-le", "ignore")    # without half a character at the end
        if len(rest) > 2 * CONTEXT_MAX:
            piece = piece[:piece.rfind("\n") + 1] or piece
        out.append(piece)
        rest = rest[len(piece.encode("utf-16-le")):]
    return out


def joined(results: list[str]) -> str:
    """The program takes the result of one call. It carries the results of the others in the same answer."""
    from freehand.runtime.agent import NO_RESULT

    if len(results) == 1:
        return results[0]
    # Where Freehand died or was stopped in one of them, it says so itself.
    all_run = [f"[All {len(results)} calls of your answer were run, one after the other. Their results, in the order of "
               "the calls:]"] if {NO_RESULT, INTERRUPTED}.isdisjoint(results) else []
    return "\n\n".join(all_run + [f"[{n}]\n{r}" for n, r in enumerate(results, 1)])


class Run:
    """One run of the program, and what its output says."""

    def __init__(self, provider: Claude, agent: Any, new: dict[str, Any], session: str, before: float | None) -> None:
        self.provider, self.agent, self.new, self.session = provider, agent, new, session
        self.before = before                            # what the session had cost until now, None if not known
        self.cost: float | None = None                  # and with this answer: the program gives only the sum
        self.version, self.window = "(version unknown)", 0
        self.refused: dict[str, str] = {}               # calls the program did not leave pending, and what it said
        self.own: set[str] = set()                      # tools of the program itself that it cannot leave out
        self.at: str | None = None                      # the last entry of the session that Freehand knows
        self.items: list[dict[str, Any]] = []           # the answer, as transcript items
        self.said: dict[str, Any] = {}                  # the one of them that is being read
        self.last, self.error = "", ""                  # the API's id of the message being read; its kind of failure
        self.cut = ""                                   # why the answer ends too early
        self.told: list[str] = []                       # the pieces of the messages that the program has taken
        self.ready = self.given = self.open = self.limited = False
        self.result: dict[str, Any] | None = None
        self.usage: dict[str, Any] = {}

    def read(self, argv: list[str], folder: Path) -> dict[str, Any]:
        agent = self.agent
        errors, kinds = folder / "errors.txt", {}
        os.mkfifo(folder / "alive", 0o600)
        alive = os.open(folder / "alive", os.O_RDWR)    # see watch()
        with (folder / "prompt.jsonl").open("rb") as given, errors.open("wb") as err:
            try:
                proc = subprocess.Popen(argv, cwd=agent.cfg.get("workdir"), env=environment(agent.cfg),
                                        stdin=given, stdout=subprocess.PIPE, stderr=err, start_new_session=True)
            except OSError as exc:
                os.close(alive)
                raise Unknown(f"it did not start ({exc})") from None

        assert proc.stdout

        def kill() -> None:
            with contextlib.suppress(ProcessLookupError, PermissionError):      # it is gone already
                os.killpg(proc.pid, signal.SIGKILL)
        try:
            agent._set_abort(kill)                      # stops at once, also when the person was faster than this line
            with providers._StallWatch(SimpleNamespace(abort=kill), providers.stall_timeout(agent)) as watch:
                for line in proc.stdout:
                    watch.data()
                    try:
                        if line.startswith(b"{"):
                            self.event(json.loads(line), kinds)
                    except (KeyError, TypeError, ValueError, AttributeError) as exc:
                        raise Unknown(f"its output has another form ({exc!r})") from None
                    if self.cut:
                        kill()                          # it would ask Claude for the rest; that is for Freehand to do
                        break
                code = proc.wait()
                watch.ended()
        finally:
            kill()
            proc.wait()
            proc.stdout.close()
            os.close(alive)
            agent._set_abort(None)
        agent._check_cancel()
        try:
            return self.outcome(code, errors.read_text(encoding="utf-8", errors="replace")[-600:].strip())
        except (KeyError, TypeError, ValueError, AttributeError) as exc:
            raise Unknown(f"its end has another form ({exc!r})") from None

    # ---- its output ----------------------------------------------------------------------------------------------- #
    def event(self, e: dict[str, Any], kinds: dict[int, str]) -> None:
        kind = e.get("type")
        if kind == "system" and e.get("subtype") == "init":
            self.init(e)
        elif kind == "system" and e.get("subtype") == "compact_boundary":
            raise Unknown("it compacted the conversation")
        elif kind == "rate_limit_event":
            info = e.get("rate_limit_info") or {}
            self.limited = self.limited or info.get("status") == "rejected"
            if info.get("isUsingOverage"):
                self.provider.paid_credits(info)
        elif kind == "stream_event":
            part = e["event"]
            if part["type"] == "message_start":
                if self.open:                           # the program goes on from half an answer; Freehand asks again
                    raise providers.StreamInterrupted("the answer was cut off")
                self.open = True
                self.agent._response_started = True
                self.usage = dict(part["message"].get("usage") or {})
            elif part["type"] == "message_delta":
                self.usage.update({k: v for k, v in (part.get("usage") or {}).items() if v is not None})
                if part["delta"].get("stop_reason") in ("max_tokens", "model_context_window_exceeded"):
                    self.cut = part["delta"]["stop_reason"]
            elif part["type"] == "message_stop":
                self.open = False
            part = json.loads(json.dumps(part), object_hook=lambda d: SimpleNamespace(**d))
            self.provider.relay(self.agent, part, kinds)
        elif kind == "assistant":
            self.assistant(e)
        elif kind in ("user", "attachment") and not self.ready:
            self.delivery(e)
        elif kind == "user":
            self.refusals(e["message"]["content"])
        elif kind == "result":
            self.result = e

    def delivery(self, e: dict[str, Any]) -> None:
        """A resumed run first takes our result, then what the hooks add. From here on the session holds both."""
        extra = e.get("attachment") or {}
        if extra.get("type") == "hook_additional_context":
            self.told += extra["content"]
            if self.told != self.new.get("context", [])[:len(self.told)]:
                raise Unknown("it did not take the messages for Claude as they were given")
        unknown = []
        for b in e["message"]["content"] if e["type"] == "user" else []:
            if self.given or b.get("tool_use_id") != self.new.get("call") or b.get("is_error"):
                unknown.append(b)
            else:
                self.given = True
        if unknown:
            raise not_ours("before", unknown)
        if self.given:
            self.at = e["uuid"]

    def init(self, e: dict[str, Any]) -> None:
        """The program is about to ask Claude."""
        self.version = e.get("claude_code_version") or self.version
        ours = {PREFIX + t["name"] for t in self.agent.tools}
        # EndConversation can only end the session and is documented as impossible to remove. Its use would be unknown.
        self.own = set(e["tools"]) - ours
        if self.own - {"EndConversation"} or ours - set(e["tools"]):
            raise Unknown(f"it offers Claude the tools {sorted(e['tools'])} instead of {sorted(ours)}")
        if self.new.get("call"):
            if not self.given or self.told != self.new["context"]:
                raise Unknown("it asks Claude without our tool result or without the messages that belong to it")
            agent = self.agent
            agent.meta["claude"] = {"id": self.session, "items": len(agent.items), "call": None, "at": self.at,
                                    "print": compaction.fingerprint(agent.items), "cost": self.before}
            agent.save_meta()
        self.ready = True

    def assistant(self, e: dict[str, Any]) -> None:
        message = e["message"]
        if e.get("error"):                              # words of the program, not of Claude
            self.error = e["error"]
            return
        if not self.provider.is_asked(self.agent, str(message["model"])):
            raise Unknown(f"{message['model']} answered instead of {self.agent.cfg['model']}")
        if message["id"] != self.last:
            self.settled(final=False)
            self.said = {"role": "assistant", "content": []}
            self.items.append(self.said)
            self.last = message["id"]
        for b in message["content"]:
            if b["type"] == "tool_use":
                if b["name"] in self.own:
                    raise Unknown(f"Claude used the program's own tool {b['name']}")
                b = {**b, "name": b["name"].removeprefix(PREFIX)}       # another name is a slip, which the program rejects
            self.said["content"].append(self.provider.clean_block(b))   # a refusal can come between two parts
        self.at = e["uuid"]

    def refusals(self, blocks: list[dict[str, Any]]) -> None:
        if unknown := [b for b in blocks if b.get("type") != "tool_result" or not b.get("is_error")]:
            raise not_ours("after" if self.open or self.items else "after the request but before", unknown)
        said = {b["tool_use_id"]: compaction.text(b["content"]) for b in blocks}
        self.refused |= said
        if bad := {i: t for i, t in said.items() if "tool_use_error" in t}:    # the others are run by Freehand
            self.items.append({"role": "user", "content": [
                {"type": "tool_result", "tool_use_id": i, "content": t, "is_error": True} for i, t in bad.items()]})

    def settled(self, final: bool, waiting: str | None = None) -> list[str]:
        """The calls that are Freehand's to run: the one that waits, and with it all that the hook denied because one
        waits. Claude Code may ask Claude again in the same run only after rejecting a call before any hook saw it, for
        example of a tool that does not exist."""
        calls = [b["id"] for i in self.items if i["role"] == "assistant" for b in i["content"] if b["type"] == "tool_use"]
        if {c for c in calls if c != waiting} != set(self.refused) or waiting and waiting not in calls:
            raise Unknown("a tool call was neither refused nor left to Freehand")
        ours = [c for c in calls if "tool_use_error" not in self.refused.get(c, "")]
        if ours and (not final or waiting not in ours) or not final and self.items and not calls:
            raise Unknown("Claude was asked a second time in one run")
        return ours

    # ---- its end -------------------------------------------------------------------------------------------------- #
    def outcome(self, code: int, errors: str) -> dict[str, Any]:
        if self.cut:                                    # half a tool call is none
            said = [b for i in self.items if i["role"] == "assistant" for b in i["content"] if b["type"] != "tool_use"]
            self.items = [{"role": "assistant", "content": said}] if said else []
            return self.answer(self.cut, None, [])
        r = self.result
        if r is None:
            raise Unknown(f"it ended without a result (exit {code}). {errors}")
        if r.get("is_error") or r.get("subtype") != "success":
            self.failure(r, errors)
        stop, call = r.get("stop_reason"), (r.get("deferred_tool_use") or {}).get("id")
        if code or not self.ready or not self.items or (stop == "tool_deferred") != bool(call) or stop not in (
                "tool_deferred", "end_turn", "stop_sequence", "refusal"):
            raise Unknown(f"it ended with exit {code} and stop reason {stop!r}. {errors}")
        ours = self.settled(final=True, waiting=call) if stop != "refusal" else []
        self.window = next((int(m.get("contextWindow") or 0) for name, m in (r.get("modelUsage") or {}).items()
                            if name.startswith(str(self.agent.cfg["model"]))), 0)
        self.cost = r.get("total_cost_usd")
        return self.answer(stop, call, ours)

    def answer(self, stop: str, call: str | None, ours: list[str]) -> dict[str, Any]:
        apart = self.usage.get("cache_creation")        # they have different prices
        usage = self.provider.usage({"usage": self.usage})
        if self.before is not None and self.cost is not None:
            usage["cost_usd"] = self.cost - self.before
        return {"output": self.items, "call": call, "calls": ours, "model": self.agent.cfg["model"], "stop_reason": stop,
                "status": "incomplete" if self.cut else "completed",
                "incomplete_details": {"reason": stop} if self.cut or stop == "refusal" else None,
                "refusal": {"type": "refusal"} if stop == "refusal" else None,
                "usage": usage,
                "cache_writes": {"cache_write_5m_tokens": apart["ephemeral_5m_input_tokens"],
                                 "cache_write_1h_tokens": apart["ephemeral_1h_input_tokens"]} if apart else {}}

    def failure(self, r: dict[str, Any], errors: str) -> None:
        """Hand the program's failure to Freehand in the form its other providers use."""
        status = r.get("api_error_status")
        text = str(r.get("result") or "; ".join(r.get("errors") or []) or errors)
        self.provider.failure(self, status, text)
        if r.get("terminal_reason") == "prompt_too_long" or text.startswith("Prompt is too long"):
            raise error(400, "invalid_request_error", "Prompt is too long")
        if status:
            raise error(status, "rate_limit_error" if status == 429 else self.error, text)
        if re.search(CONNECTION, text):
            raise ConnectionError(text)
        if self.error == "server_error" or re.search(SERVICE, text):
            raise providers.StreamFailure("server_error", json.dumps({"error": {"type": "server_error", "message": text}}))
        raise Unknown(f"it failed ({self.error or r.get('subtype')}): {text}")


# The words are the documented ones; the program gives these failures no field of their own.
LIMIT = r"hit your .*limit|[Ss]pend limit|[Uu]sage credits|[Cc]redit balance"
CONNECTION = (r"Unable to connect to API|Connection (refused|dropped|lost)|Can't reach the API|No internet route|"
              r"Couldn't connect through your proxy|Request timed out|No response from API|"
              r"computer (went to sleep|was asleep)")
# Recorded from 2.1.357: a server error inside a stream that began with HTTP 200, and an empty or HTML answer with 200.
SERVICE = r"^API Error: (Internal server error|Stream ended without receiving any events)"


def error_body(kind: str, text: str) -> str:
    return json.dumps({"error": {"type": kind, "message": text}})


def error(status: int, kind: str, text: str) -> providers.HTTPStatusError:
    return providers.HTTPStatusError(status, error_body(kind, text))


def limit(text: str) -> providers.HTTPStatusError:
    from freehand.runtime.agent import USAGE_LIMIT_CODE
    return error(429, USAGE_LIMIT_CODE, text)
