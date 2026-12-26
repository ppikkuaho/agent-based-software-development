"""A stand-in for the installed `claude` program. The model it asks is a server on this machine, whose address is in
the file `api` beside the started program. Nothing else is reached.

What it prints and what it sends to the model follows recordings of the real program (2.1.357, 2026-12-23, offline);
`recorded_claude.json` holds the events, with ids and paths replaced. What rests on the documentation alone, or on
nothing, is marked DOCUMENTED or ASSUMED: tests that use it do not show that the real program does the same.

Every start is recorded in `runs.jsonl` beside the started program.

It is stricter than the real one: it refuses a call that would make Claude read a running conversation again, see
keeps_cache(). The first reason is in the file `refused` beside the program, and from then on every call is refused. A
test that means to do so puts its reason in the file `anew`."""
from __future__ import annotations

import argparse
import copy
import json
import os
import re
import subprocess
import sys
import threading
import urllib.error
import urllib.request
import uuid
from pathlib import Path
from typing import Any

HERE = Path(globals()["PROGRAM"]).parent          # given by the small script that stands where `claude` would
RECORDED = json.loads(Path(__file__).with_name("recorded_claude.json").read_text())
CONTINUE = "Continue from where you left off."
BUILT_IN = ["Bash", "Edit", "Read", "Write"]                                    # DOCUMENTED, without --tools ""


def options() -> argparse.Namespace:
    p = argparse.ArgumentParser(allow_abbrev=False)
    for flag in ("--verbose", "--include-partial-messages", "--strict-mcp-config", "--disable-slash-commands",
                 "--no-session-persistence", "--fork-session"):
        p.add_argument(flag, action="store_true")
    p.add_argument("-p", action="store_true", required=True)
    for flag in ("--output-format", "--input-format", "--model", "--effort", "--system-prompt-file", "--mcp-config",
                 "--settings", "--resume", "--resume-session-at", "--session-id", "--permission-mode"):
        p.add_argument(flag)
    for flag, default in (("--system-prompt-snapshot", "on"), ("--setting-sources", "user,project,local"),
                          ("--tools", "default"), ("--allowedTools", "")):
        p.add_argument(flag, default=default)
    return p.parse_args()


def text(content: Any) -> str:
    return content if isinstance(content, str) else "".join(b.get("text", "") for b in content)


class Claude:
    def __init__(self) -> None:
        self.o = o = options()
        self.config = Path(os.environ.get("CLAUDE_CONFIG_DIR") or Path(os.environ["HOME"]) / ".claude")
        self.settings = [json.loads(Path(o.settings).read_text())] if o.settings else []
        for source, file in (("user", self.config / "settings.json"), ("project", Path(".claude/settings.json"))):
            if source in o.setting_sources.split(",") and file.is_file():       # DOCUMENTED
                self.settings.append(json.loads(file.read_text()))
        with (HERE / "runs.jsonl").open("a") as f:
            f.write(json.dumps({"argv": sys.argv[1:], "env": dict(os.environ), "cwd": os.getcwd(), "pid": os.getpid()}) + "\n")
        # Freehand gives the files of each call in the state folder of the agent.
        self.last = Path(o.system_prompt_file or "/").parent.parent / "scripted-claude.json"
        self.session = o.resume or o.session_id or str(uuid.uuid4())
        self.entries: list[dict[str, Any]] = []
        self.cost = 0.0                         # of the session until now. Seen on 2026-12-26: a copy begins with it
        self.cut = False
        self.left = False                       # a call that waits in the session, behind the point to resume at
        self.file = self.config / "projects" / re.sub(r"[^a-zA-Z0-9]", "-", os.getcwd()) / f"{self.session}.jsonl"
        if o.resume:
            found = next(self.config.glob(f"projects/*/{o.resume}.jsonl"), None)
            if not found:
                self.emit("missing", errors=[f"No conversation found with session ID: {o.resume}"])
                sys.exit(1)
            self.file = found
            lines = [json.loads(line) for line in found.read_text().splitlines()]
            self.cost = next((e["cost"] for e in reversed(lines) if "cost" in e), 0.0)
            self.entries = [e for e in lines if "cost" not in e]
            for e in [e for e in self.entries if "cut" in e]:                   # an earlier run went on from there
                self.entries = self.entries[:e["cut"]] + self.entries[self.entries.index(e) + 1:]
            if o.resume_session_at:
                # Recorded for an assistant message, for a deferral and for the last entry about a result.
                ids = [e["uuid"] for e in self.entries]
                if o.resume_session_at not in ids:
                    sys.exit(f"No message found with message.uuid of: {o.resume_session_at}")
                rest = self.entries[ids.index(o.resume_session_at) + 1:]
                self.left = any("waiting" in e for e in rest)
                self.entries = self.entries[:ids.index(o.resume_session_at) + 1]
                self.save({"uuid": "", "cut": len(self.entries)})
        if o.fork_session:                      # DOCUMENTED: what comes now goes into a copy
            self.session = str(uuid.uuid4())
            self.file = self.file.with_name(f"{self.session}.jsonl")
        self.summed = False                     # whether the answer is the summary that Freehand asked the agent for
        self.servers: dict[str, subprocess.Popen[str]] = {}
        self.tools: dict[str, tuple[str, dict[str, Any]]] = {}
        self.connect()

    # ---- output and the saved session ------------------------------------------------------------------------------ #
    def emit(self, shape: Any, **changes: Any) -> str:
        """Print a recorded event with other values. Values are merged two levels deep."""
        e = copy.deepcopy(RECORDED[shape] if isinstance(shape, str) else shape)
        for k, v in changes.items():
            e[k] = {**e[k], **v} if isinstance(v, dict) and isinstance(e.get(k), dict) else v
        e.update(session_id=self.session, uuid=changes.get("uuid") or str(uuid.uuid4()))
        print(json.dumps(e), flush=True)
        return e["uuid"]

    def save(self, entry: dict[str, Any]) -> None:
        if not self.o.no_session_persistence:
            self.file.parent.mkdir(parents=True, exist_ok=True)
            with self.file.open("a") as f:
                f.write(json.dumps(entry) + "\n")

    def add(self, uid: str = "", **entry: Any) -> None:
        self.entries.append({"uuid": uid or str(uuid.uuid4()), **entry})
        self.save(self.entries[-1])

    def say(self, role: str, content: Any, uid: str = "", **more: Any) -> None:
        self.add(uid, message={"role": role, "content": content}, **more)

    # ---- the tool server and the hooks ----------------------------------------------------------------------------- #
    def connect(self) -> None:
        given = json.loads(Path(self.o.mcp_config).read_text())["mcpServers"] if self.o.mcp_config else {}
        user = self.config / ".claude.json"
        if not self.o.strict_mcp_config and user.is_file():                     # DOCUMENTED
            given.update(json.loads(user.read_text()).get("mcpServers", {}))
        for name, server in given.items():
            self.servers[name] = subprocess.Popen([server["command"], *server["args"]], text=True,
                                                  stdin=subprocess.PIPE, stdout=subprocess.PIPE)
            self.rpc(name, "initialize", {"protocolVersion": "2025-11-25", "capabilities": {},
                                          "clientInfo": {"name": "claude-code", "version": "2.1.357"}})
            self.rpc(name, "notifications/initialized", None)
            for tool in self.rpc(name, "tools/list", None, 1)["tools"]:
                self.tools[f"mcp__{name}__{tool['name']}"] = name, tool

    def rpc(self, name: str, method: str, params: Any, id: int | None = None) -> dict[str, Any]:
        pipe, id = self.servers[name], 0 if method == "initialize" else id
        assert pipe.stdin and pipe.stdout
        pipe.stdin.write(json.dumps({"method": method, "jsonrpc": "2.0", **({"params": params} if params else {}),
                                     **({} if id is None else {"id": id})}) + "\n")
        pipe.stdin.flush()
        return {} if id is None else json.loads(pipe.stdout.readline())["result"]

    def hook(self, event: str, call: dict[str, Any]) -> list[dict[str, Any]]:
        """Seen on 2026-12-26: all start at once, and what they say counts in the order in which they end. Here the first
        starts last, so that the order is not right by chance."""
        out = []

        def run(command: str) -> None:
            done = subprocess.run(["/bin/sh", "-c", command], text=True, capture_output=True, start_new_session=True,
                                  input=json.dumps({"session_id": self.session, "hook_event_name": event, "cwd": os.getcwd(),
                                                    "tool_name": call["name"], "tool_input": call["input"],
                                                    "tool_use_id": call["id"]}))
            if done.returncode == 0:                                            # DOCUMENTED: a broken hook decides nothing
                out.append(json.loads(done.stdout)["hookSpecificOutput"])
        hooks = [threading.Thread(target=run, args=(h["command"],)) for s in self.settings
                 for g in s.get("hooks", {}).get(event, []) for h in g["hooks"]]
        for h in reversed(hooks):
            h.start()
        for h in hooks:
            h.join()
        return out

    def take(self, call: dict[str, Any]) -> str:
        """Run a call that the hooks allow, or that nothing stops. Otherwise "defer", or what Claude reads of a denial."""
        said = self.hook("PreToolUse", call)
        word = [d.get("permissionDecision") for d in said]
        if "deny" in word:                      # seen on 2026-12-26
            return f"PreToolUse:{call['name']} hook error: {said[word.index('deny')]['permissionDecisionReason']}"
        if "defer" in word:
            return "defer"
        about = {"toolUseID": call["id"], "hookName": f"PreToolUse:{call['name']}"}
        self.add(self.emit("hook_success", attachment=about))
        server, tool = self.tools[call["name"]]
        result = self.rpc(server, "tools/call", {"name": tool["name"], "arguments": call["input"],
                                                 "_meta": {"claudecode/toolUseId": call["id"], "progressToken": 2}}, 2)
        block = {"tool_use_id": call["id"], "type": "tool_result", "content": result["content"],
                 **({"is_error": True} if result.get("isError") else {})}
        self.say("user", [block], self.emit("user", message={"role": "user", "content": [block]}))
        about["hookName"] = f"PostToolUse:{call['name']}"
        extra = [t for d in self.hook("PostToolUse", call) if (t := d.get("additionalContext"))]
        for t in extra:                         # seen on 2026-12-26: one event for each, and one system message of all
            self.add(self.emit("hook_success", attachment={**about, "hookEvent": "PostToolUse"}))
            if len(t.encode("utf-16-le")) > 20_000:
                t = f"<persisted-output>{t[:2000]}</persisted-output>"
            self.say("system", f"{about['hookName']} hook additional context: {t}",
                     self.emit("hook_additional_context", attachment={**about, "content": [t]}))
        return ""

    # ---- the cache ---- #
    def keeps_cache(self, system: str, tools: list[dict[str, Any]]) -> None:
        """The prompt and the tools of an agent stay until its conversation is compacted, and the conversation is not
        sent anew as text, except after a compaction or after a call that broke off. The branch in which the agent is
        asked for its summary has the same front, or nothing of it comes from the cache."""
        branch = self.o.fork_session
        if self.o.no_session_persistence and not branch or not self.o.system_prompt_file:
            return
        front = {"system": system, "tools": tools}
        before = json.loads(self.last.read_text()) if self.last.exists() else {**front, "ended": False}
        if not (HERE / "anew").exists() and not (HERE / "refused").exists():
            said = [b.get("text", "") for e in self.entries[-3:] if "message" in e for b in e["message"]["content"] if isinstance(b, dict)]
            # Freehand's sentence stands in the first text, or in the second after an order that stays in front.
            anew = next((i for i, t in enumerate(said[:2]) if t.lstrip().startswith("This is our conversation so far")), None)
            changed = [k for k, v in front.items() if before[k] != v]
            if changed or before["ended"] and anew is not None:
                (HERE / "refused").write_text(f"{self.last}: " + (f"other {' and '.join(changed)} than in the call before"
                                              if changed else "the conversation was sent anew as text"))
        if (HERE / "refused").exists():
            sys.exit((HERE / "refused").read_text())
        if not branch:
            self.keep({**front, "ended": False})

    def ended(self) -> None:
        if self.o.no_session_persistence:               # a summary: the conversation is compacted now
            if self.summed or not self.o.fork_session:
                self.last.unlink(missing_ok=True)
        elif self.last.exists():
            self.keep({**json.loads(self.last.read_text()), "ended": True})

    def keep(self, front: dict[str, Any]) -> None:
        """Whole or not at all: Freehand can kill the program at any moment."""
        new = self.last.with_suffix(".new")
        new.write_text(json.dumps(front))
        new.replace(self.last)

    # ---- the model -------------------------------------------------------------------------------------------------- #
    def ask(self) -> dict[str, Any]:
        self.emit("status")
        system = Path(self.o.system_prompt_file).read_text() if self.o.system_prompt_file else "You are Claude Code."
        first = next((e["system"] for e in self.entries if "system" in e), None)
        if first is None:
            self.add(system=system)
        elif self.o.system_prompt_snapshot != "off":
            system = first
        found = os.environ.get("ENABLE_TOOL_SEARCH") == "false"                 # DOCUMENTED
        messages: list[dict[str, Any]] = []
        for m in (e["message"] for e in self.entries if "message" in e and not e.get("error")):
            if m["role"] == "user" and [x["role"] for x in messages[-2:]] == ["user", "system"]:
                # Recorded: what the user says next joins the last user message, before what a hook added to that.
                blocks = [[{"type": "text", "text": c}] if isinstance(c, str) else c for c in (messages[-2]["content"], m["content"])]
                messages[-2] = {"role": "user", "content": blocks[0] + blocks[1]}
            elif m["role"] == "system" and messages[-1]["role"] == "system":
                messages[-1] = {**m, "content": f"{messages[-1]['content']}\n\n{m['content']}"}
            else:
                messages.append(m)
        body = {"model": self.o.model, "effort": self.o.effort,
                "system": "You are a Claude agent, built on Anthropic's Claude Agent SDK.\n" + system,
                "tools": [{"name": n, "description": t["description"], "input_schema": t["inputSchema"]} if found
                          else {"name": n} for n, (_, t) in self.tools.items()] + [{"name": n} for n in self.built_in()],
                "messages": messages}
        self.keeps_cache(body["system"], body["tools"])
        request = urllib.request.Request((HERE / "api").read_text(), json.dumps(body).encode())
        try:
            with urllib.request.urlopen(request) as answer:
                return json.load(answer)
        except urllib.error.HTTPError as exc:
            return json.load(exc)

    def built_in(self) -> list[str]:
        return BUILT_IN if self.o.tools == "default" else [t for t in self.o.tools.split(",") if t]

    def failed(self, how: str, words: str | None = None, ending: dict[str, Any] | None = None, **more: Any) -> None:
        said, result = copy.deepcopy(RECORDED["failed"][how])
        words = words or result["result"]
        said["message"]["content"] = [{"type": "text", "text": words}]
        self.say("assistant", words, self.emit(said, **more), error=True)
        self.end(result, code=1, **{"result": words, **(ending or {})})

    def end(self, shape: Any, code: int = 0, **changes: Any) -> None:
        self.emit(shape, **{"total_cost_usd": self.cost, **changes})
        self.save({"uuid": "", "cost": self.cost})
        if not code and not self.cut:
            self.ended()
        sys.exit(code)

    def answer(self, a: dict[str, Any]) -> tuple[list[dict[str, Any]], dict[str, Any] | None]:
        """Print and save one answer of the model. Returns its calls and the one that waits.

        Recorded: a further call is refused as soon as it is complete, which shows before the next part of the same
        answer. The state of the plan comes after the answer."""
        self.cost += a.get("cost", 0.25)
        calls: list[dict[str, Any]] = []
        waiting: dict[str, Any] | None = None

        def decide() -> None:
            nonlocal waiting
            call = calls[-1]
            if call["name"] not in [*self.tools, *self.built_in()]:             # DOCUMENTED, before any hook
                refusal = f"<tool_use_error>Error: No such tool available: {call['name']}</tool_use_error>"
            elif not (refusal := self.take(call)):
                return
            elif refusal == "defer" and waiting:
                refusal = RECORDED["refused"]["message"]["content"][0]["content"]
            elif refusal == "defer":
                waiting = call
                return
            block = {"type": "tool_result", "content": refusal, "is_error": True, "tool_use_id": call["id"]}
            self.say("user", [block], self.emit("refused", message={"role": "user", "content": [block]}))
        message = {"id": "msg_" + uuid.uuid4().hex, "model": a.get("model", self.o.model)}
        usage = {**RECORDED["assistant"]["message"]["usage"], **a.get("usage", {})}
        event = lambda name, **data: self.emit(name, event=data)                # noqa: E731
        event("message_start", message={**RECORDED["message_start"]["event"]["message"], **message, "usage": usage})
        for i, b in enumerate(a["content"]):
            event("content_block_start", index=i, content_block={**b, "text": ""} if b["type"] == "text" else b)
            if b["type"] == "text":
                event("content_block_delta", index=i, delta={"type": "text_delta", "text": b["text"]})
            if calls and i:
                decide()
            self.say("assistant", [b], self.emit("assistant", message={**message, "content": [b], "usage": usage}))
            event("content_block_stop", index=i)
            calls += [b] if b["type"] == "tool_use" else []
        event("message_delta", delta={"stop_reason": a["stop_reason"], "stop_sequence": None})
        event("message_stop")
        for info in a.get("limits", []):                                        # recorded, but for isUsingOverage
            self.emit({"type": "rate_limit_event", "rate_limit_info": info})
        if calls and a["stop_reason"] != "max_tokens":
            decide()
        return calls, waiting

    # ---- the run ---------------------------------------------------------------------------------------------------- #
    def leaks(self, prompt: dict[str, Any]) -> Any:
        """DOCUMENTED: what reaches Claude when Freehand forgets to switch it off."""
        content = prompt["message"]["content"]
        if not prompt.get("client_composed"):
            for b in content:
                for path in re.findall(r"@(\S+)", b.get("text", "")):
                    b["text"] += Path(path).read_text() if Path(path).is_file() else ""
                if b.get("text", "").startswith("/"):
                    b["text"] = "(ran a command)"
        if not self.entries and not os.environ.get("CLAUDE_CODE_DISABLE_CLAUDE_MDS") and self.o.setting_sources:
            for file in (self.config / "CLAUDE.md", Path("CLAUDE.md")):
                if file.is_file():
                    self.say("user", file.read_text())
        return content

    def run(self) -> None:
        prompts = [json.loads(line) for line in sys.stdin if line.strip()]
        waiting = next((e["waiting"] for e in reversed(self.entries) if "waiting" in e), None)
        answered = any(b.get("tool_use_id") == waiting["id"] for e in self.entries if "message" in e
                       and isinstance(e["message"]["content"], list) for b in e["message"]["content"]) if waiting else True
        if not prompts:
            if answered:                                # also when a run that took the result was killed or refused
                return
            if self.take(waiting):
                self.end("deferred", deferred_tool_use=waiting)
            self.say("user", CONTINUE)
        self.emit("init", tools=[*self.tools, *self.built_in()], model=self.o.model, cwd=os.getcwd(),
                  mcp_servers=[{"name": n, "status": "connected"} for n in self.servers])
        if not (self.config / ".credentials.json").is_file():
            self.failed("no login")
        later: list[Any] = []
        if self.left:
            # Recorded on 2026-12-24 in three sessions: it means to go on with the call that waits, does not find it in
            # what it resumed, and asks Claude by itself. What it was given comes only after that answer.
            self.say("user", CONTINUE)
            later, prompts = [self.leaks(p) for p in prompts], []
        for p in prompts:
            content, new = self.leaks(p), not self.entries
            if self.entries and not self.o.resume_session_at and next(
                    e for e in reversed(self.entries) if "message" in e)["message"]["role"] != "assistant":
                self.say("assistant", "No response requested.")
            self.say("user", content)
            if new:
                self.say("system", f"# Environment\n - Primary working directory: {os.getcwd()}")
        while True:
            a = self.ask()
            if "failed" in a:
                for info in a.get("limits", []):
                    self.emit({"type": "rate_limit_event", "rate_limit_info": info})
                self.failed(a["failed"], a.get("words"), a.get("ending"), **a.get("more", {}))
            calls, waiting = self.answer(a)
            if a["stop_reason"] == "max_tokens":                                # recorded: it asks for the rest itself
                self.cut = True                 # Freehand asks anew, also if it ends this program only after the rest
                more = [{"type": "text", "text": "Output token limit hit. Resume directly."}]
                self.say("user", more, self.emit("user", message={"role": "user", "content": more}))
                continue
            if later and a["stop_reason"] != "refusal":
                if waiting:
                    self.say("user", [{"type": "tool_result", "tool_use_id": waiting["id"], "is_error": True, "content":
                                       "A PreToolUse hook deferred this call, so Claude Code did not run it then."}])
                self.say("user", later.pop(0))
                continue
            usage = {"modelUsage": {self.o.model: {"contextWindow": a.get("window", 1000000)}}}
            if waiting:
                self.add(waiting=waiting)
                self.end("deferred", deferred_tool_use=waiting, **usage)
            if not calls:
                self.summed = a["stop_reason"] == "end_turn" and "## Goal" in text(a["content"])
                self.end("result", stop_reason=a["stop_reason"], result=text(a["content"]), **usage)


if __name__ == "__main__":
    Claude().run()
