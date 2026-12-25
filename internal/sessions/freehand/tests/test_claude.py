"""Claude through the installed program, against the stand-in in fake_claude.py. Run in the private Freehand environment.

The stand-in follows recordings of the real program where there are any. These tests show that Freehand keeps its side;
that the program keeps its own is for a run of the real one to show."""
from __future__ import annotations

import contextlib
import http.server
import json
import os
import pwd
import signal
import subprocess
import sys
import tempfile
import threading
import time
import unittest
import uuid
from pathlib import Path
from typing import Any, Callable
from unittest.mock import patch

from freehand import session
from freehand.runtime import claude, compaction, gui2
from freehand.runtime.agent import Agent, Cancelled

FAKE = Path(__file__).with_name("fake_claude.py")
MODEL = "claude-opus-5-6"
HEADER = "[Agent message from planner · message 7]\n"


def say(text: str, **more: Any) -> dict[str, Any]:
    return {"content": [{"type": "text", "text": text}], "stop_reason": "end_turn", **more}


def call(*commands: str, **more: Any) -> dict[str, Any]:
    return {"content": [{"type": "tool_use", "id": f"toolu_{uuid.uuid4().hex}", "name": "mcp__freehand__bash",
                         "input": {"command": c}} for c in commands], "stop_reason": "tool_use", **more}


class ClaudeProgram(unittest.TestCase):
    def setUp(self) -> None:
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.dir = Path(tmp.name).resolve()
        self.home, self.config, self.work = self.dir / "home", self.dir / "config", self.dir / "work"
        for d in (self.home, self.config, self.work):
            d.mkdir()
        (self.config / ".credentials.json").touch()
        self.program = self.dir / "claude"
        self.program.write_text(f"#!{sys.executable} -I\nimport runpy\nrunpy.run_path({str(FAKE)!r}, {{'PROGRAM': __file__}}, '__main__')\n")
        self.program.chmod(0o700)
        self.asked: list[dict[str, Any]] = []
        self.answers: list[Any] = []            # an answer, or a function of the request that returns one
        test = self

        class Model(http.server.BaseHTTPRequestHandler):
            def log_message(self, *_: Any) -> None:
                pass

            def do_POST(self) -> None:
                body = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
                test.asked.append(body)
                a = test.answers.pop(0) if test.answers else say("ok")
                data = json.dumps(a(body) if callable(a) else a).encode()
                try:
                    self.send_response(200)
                    self.end_headers()
                    self.wfile.write(data)
                except OSError:
                    pass                        # the run was killed
        server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Model)
        threading.Thread(target=server.serve_forever, daemon=True).start()
        self.addCleanup(server.server_close)
        self.addCleanup(server.shutdown)
        (self.dir / "api").write_text(f"http://127.0.0.1:{server.server_port}/")
        self.addCleanup(lambda: self.assertEqual([f.read_text() for f in self.dir.glob("refused")], []))
        outside = patch.dict(os.environ, {
            "HOME": str(self.home), "FREEHAND_HOME": str(self.home / "freehand"), "USER": "no/account", "LOGNAME": "no/account",
            "ANTHROPIC_API_KEY": "secret-key", "ANTHROPIC_AUTH_TOKEN": "secret-token", "ANTHROPIC_BASE_URL": "http://elsewhere",
            "CLAUDE_CODE_OAUTH_TOKEN": "secret-login", "CLAUDE_CODE_EFFORT_LEVEL": "low", "CLAUDECODE": "1",
            "OPENAI_API_KEY": "secret-other", "MAX_THINKING_TOKENS": "1"})
        outside.start()
        self.addCleanup(outside.stop)
        quick = patch("freehand.runtime.agent.retry_delay", return_value=0.0)
        quick.start()
        self.addCleanup(quick.stop)

    def agent(self, interactive: bool = False, **config: Any) -> Agent:
        agent = Agent(session.create(self.work, interactive=interactive, overrides={
            "provider": "claude", "model": MODEL, "reasoning_effort": "high", "status_line": False,
            "claude": {"program": str(self.program), "config_dir": str(self.config)}, **config}))
        agent.log_to_stderr = False
        agent.start()
        return agent

    def runs(self) -> list[dict[str, Any]]:
        return [json.loads(line) for line in (self.dir / "runs.jsonl").read_text().splitlines()]

    def flags(self, n: int = -1) -> list[str]:
        argv = self.runs()[n]["argv"]
        return [f for f in ("--session-id", "--resume", "--resume-session-at", "--fork-session", "--no-session-persistence") if f in argv]

    @staticmethod
    def heard(body: dict[str, Any]) -> str:
        """Everything Claude reads in the conversation, as one text."""
        return json.dumps(body["messages"], ensure_ascii=False)

    def error(self, agent: Agent, text: str = "go") -> str:
        status, summary = agent.submit(text, interactive=False)
        self.assertNotEqual(status, "replied", summary)
        return summary

    def test_only_our_prompt_and_tools_reach_claude(self) -> None:
        # Protects what Claude reads and which account pays. A dropped flag or variable shows nowhere else: the agents
        # would quietly follow the user's own instructions, or spend an API key.
        (self.config / "CLAUDE.md").write_text("LEAK user instructions")
        (self.work / "CLAUDE.md").write_text("LEAK project instructions")
        (self.config / ".claude.json").write_text(json.dumps({"mcpServers": {"leak": {"command": "/usr/bin/false", "args": []}}}))
        (self.config / "settings.json").write_text(json.dumps({"hooks": {"PreToolUse": [{"hooks": [
            {"type": "command", "command": f"touch {self.dir}/LEAK"}]}]}}))
        (self.work / "secret").write_text("LEAK file")
        agent = self.agent()
        agent.prompt = "Our prompt,\n/exactly @secret as written."
        typed = "/help me with @secret and $HOME"
        self.answers = [call("echo one"), say("done")]
        self.assertEqual(agent.submit(typed), ("replied", "done"))
        for body in self.asked:
            self.assertEqual(body["system"].split("\n", 1)[1], agent.prompt)
            self.assertEqual((body["model"], body["effort"]), (MODEL, "high"))
            self.assertEqual([t["name"] for t in body["tools"]], ["mcp__freehand__bash"])
            self.assertEqual(body["tools"][0]["description"], agent.tools[0]["description"])
            self.assertIn(json.dumps(typed), self.heard(body))
            self.assertNotIn("LEAK", json.dumps(body))
        self.assertFalse((self.dir / "LEAK").exists())
        for run in self.runs():
            self.assertNotIn("secret", json.dumps(run["env"]) + json.dumps(run["argv"]))
            allowed = {"HOME", "PATH", "TMPDIR", "LANG", "LC_ALL", "LC_CTYPE", "TZ", "USER", "LOGNAME", "CLAUDE_CONFIG_DIR",
                       "__CF_USER_TEXT_ENCODING", "SHLVL", "PWD", "_", *claude.SETTINGS}
            self.assertEqual(set(run["env"]) - allowed, set())
            # The login in the Keychain is under the account's name, not under the one that our agents' environment has.
            self.assertEqual(run["env"]["USER"], pwd.getpwuid(os.getuid()).pw_name)
        self.assertEqual(list(agent.state_dir.glob("claude-*")), [])

    def test_changed_prompt_counts_at_once(self) -> None:
        # Protects the instruction of a new build in a running conversation: the program would keep the first one.
        (self.dir / "anew").write_text("another prompt")
        agent = self.agent()
        agent.prompt = "first"
        self.answers = [call("true")]

        def later(body: dict[str, Any]) -> dict[str, Any]:
            self.assertTrue(body["system"].endswith("\nsecond"))
            return say("done")
        self.answers.append(later)
        with patch.object(Agent, "tool_bash", lambda a, *_: setattr(a, "prompt", "second") or "ran"):
            self.assertEqual(agent.submit("go")[1], "done")

    def pending(self, texts: list[str]) -> Callable[..., Any]:
        """GUI 2's side of agent messages: what is not yet acknowledged is offered again."""
        held = [{"ID": i, "Text": t} for i, t in enumerate(texts)]

        def bridge(_: str, agent: Agent, operation: str, data: bytes | None = None) -> Any:
            taken = json.loads(data or b"[]")
            held[:] = [m for m in held if m["ID"] not in taken]
            return list(held)
        return bridge

    def test_message_in_a_turn_arrives_once(self) -> None:
        # Protects agent messages, which nobody would notice missing or doubled: with a tool result, when the service
        # refuses the run that carried them, and when that run is killed.
        for failure in (None, {"failed": "529"}, "killed"):
            with self.subTest(failure=failure), patch.dict(os.environ, GUI2_BRIDGE="fixture"):
                self.asked, message = [], HEADER + "please check “line ends” & <tags>"
                bridges = iter([self.pending([]), self.pending([message])])
                agent = self.agent()
                stop = (lambda body: (agent.cancel(), time.sleep(1), say("never read"))[-1]) if failure == "killed" else failure
                self.answers = [call("echo result-one"), *([stop] if stop else []), call("echo result-two"), say("done")]
                state: dict[str, Any] = {"bridge": next(bridges)}

                def tool(a: Agent, args: dict[str, Any], k: int) -> str:
                    if "one" in args["command"]:
                        state["bridge"] = next(bridges)
                    return args["command"][5:].upper()
                with patch.object(gui2, "call", lambda *a: state["bridge"](*a)), patch.object(Agent, "tool_bash", tool):
                    if failure == "killed":
                        with self.assertRaises(Cancelled):
                            agent.submit("go")
                        agent = self.restart(agent)
                    self.assertEqual(agent.submit("and then" if failure == "killed" else "go")[1], "done")
                ids = {r["argv"][r["argv"].index(f) + 1] for r in self.runs()[-len(self.asked):] for f in
                       ("--session-id", "--resume") if f in r["argv"]}
                self.assertEqual(len(ids), 1)                       # a short failure does not pay for a new session
                for body in self.asked[1:]:
                    self.assertEqual(self.heard(body).count(json.dumps(message, ensure_ascii=False)[1:-1]), 1)
                    self.assertEqual(self.heard(body).count("RESULT-ONE"), 1)
                self.assertEqual(self.heard(self.asked[-1]).count("RESULT-TWO"), 1)
                self.assertEqual(compaction.text(str(agent.items)).count("line ends"), 1)

    def test_texts_of_one_turn_stay_apart(self) -> None:
        # Protects who said what: typed text and messages that begin a turn, in a new session and in a resumed one, or
        # come during it. The other tests only count the messages.
        agent = self.agent()
        for n, flags in ((7, ["--session-id"]), (8, ["--resume", "--resume-session-at"]), (9, ["--resume"])):
            texts = [f"typed {n}", *(f"[Agent message from planner · message {i}]\nplease check\n[End of message {i}]"
                                     for i in (n, n + 10))]
            offered = self.pending(texts[1:])

            def tool(a: Agent, *_: Any) -> str:
                a.items.append(a.provider.user([{"type": "input_text", "text": texts[0]}]))
                state["bridge"] = offered
                return "ran"
            state = {"bridge": self.pending([]) if n == 9 else offered}
            self.answers = [call("true")] if n == 9 else []
            with self.subTest(n), patch.dict(os.environ, GUI2_BRIDGE="fixture"), patch.object(
                    gui2, "call", lambda *a: state["bridge"](*a)), patch.object(Agent, "tool_bash", tool):
                agent.submit("go" if n == 9 else texts[0])
                self.assertEqual(self.flags(), flags)
                said = [m["content"] if isinstance(m["content"], str) else "".join(b.get("text", "") for b in m["content"])
                        for m in self.asked[-1]["messages"]]
                self.assertEqual(sum("\n\n".join(texts) in t for t in said), 1, said)

    def restart(self, agent: Agent) -> Agent:
        again = Agent(agent.h)
        again.log_to_stderr = False
        again.start()
        return again

    def test_refused_user_message_is_not_doubled(self) -> None:
        # Protects the same for a message between turns: the program keeps a refused one in its session.
        agent = self.agent(request_max_retries=1)
        self.answers = [say("hello"), {"failed": "529"}, say("heard")]
        agent.submit("first")
        self.assertEqual(agent.submit("only once")[1], "heard")
        self.assertEqual(self.heard(self.asked[-1]).count("only once"), 1)
        self.assertEqual(self.flags(), ["--resume", "--resume-session-at"])

    def test_session_that_does_not_match_starts_anew(self) -> None:
        # Protects Freehand's transcript as the truth. Resuming a session that holds something else goes on without
        # any error, from a conversation that nobody else can see.
        def edited(a: Agent) -> None:
            a.items[0]["content"][-1]["text"] = "an edited beginning"

        def lost(a: Agent) -> None:
            for f in self.config.rglob("*.jsonl"):
                f.unlink()

        def died(a: Agent) -> None:             # an answer that Freehand never saved
            del a.items[-1]

        def long(a: Agent) -> None:
            a.items.append(a.provider.user([{"type": "input_text", "text": "x" * (claude.CONTEXT_MAX + 1)}]))
        for change in (long, edited, lost, died):
            with self.subTest(change.__name__):
                if change is not long:
                    (self.dir / "anew").write_text(change.__name__)
                agent = self.agent()
                self.answers = [call("echo kept-result"), {"failed": "529"}] if change is long else [call("echo kept-result"), say("so far")]
                if change is long:              # too long for the program to pass on whole beside a tool result
                    with patch.object(Agent, "tool_bash", lambda a, *_: long(a) or "kept-result"):
                        agent.submit("the beginning")
                else:
                    agent.submit("the beginning")
                    change(agent)
                    agent.save_transcript()
                    self.assertEqual(agent.submit("next")[0], "replied")
                self.assertEqual(self.flags(), ["--session-id"])
                messages = [m for m in self.asked[-1]["messages"] if m["role"] == "user"]
                self.assertEqual(len(messages), 1)
                self.assertEqual(self.heard(self.asked[-1]).count("[Tool result]: "), 1)
                if change is edited:
                    self.assertIn("an edited beginning", self.heard(self.asked[-1]))

    def test_order_stays_in_front(self) -> None:
        # Protects the words that an agent was told to work by, and that Claude reads them from the cache: only if they go out
        # as in the first session, with one text behind them. If not, the agent works by a summary of its order, or each
        # new session is paid for in full. Nothing fails then. What the cache does, only a run of the real one shows.
        order, message = "Today's words.\n\nThe order.  " + "Its text. " * 300 + "\n", "news " * 3000
        role = {"GUI2_FIRST_STAYS": "1", "GUI2_INSTRUCTION": "Today's words."}
        with patch.dict(os.environ, role):
            agent = self.agent(compaction={"keep_recent_tokens": 1000})
            agent.submit(order)
            before = json.dumps(agent.items[0])

            def turn(text: str, *answers: Any, compact: bool = False) -> list[dict[str, Any]]:
                """One turn. Returns what its last new session began with, behind the order."""
                self.asked, self.answers = [], [*answers, say("done")]
                with patch.dict(os.environ, {"GUI2_COMPACT_AT": "1"} if compact else {}):
                    self.assertEqual(self.restart(agent).submit(text)[1], "done")
                agent.items = json.loads((agent.h / "transcript.json").read_text())["items"]
                self.assertEqual(json.dumps(agent.items[0]), before)
                began, *behind = next(m for m in self.asked[-1]["messages"] if m["role"] == "user")["content"]
                self.assertEqual(began, {"type": "text", "text": order.rstrip()})
                return behind

            def summaries() -> list[str]:
                return [t for i in agent.items if compaction.PREFIX in (t := compaction.text(i["content"]))]
            for n, summed in enumerate(("the first summary", "the second summary")):
                turn("work " * 1000)
                turn("work " * 1000)
                for f in self.config.rglob("*.jsonl"):      # so a separate call has to read it all
                    f.unlink()
                [text] = turn("above", say(summed), compact=True)
                self.assertTrue(text["text"].startswith("\n\n" + claude.EARLIER + "[User]: " + compaction.PREFIX + summed))
                self.assertEqual(summaries(), [compaction.text(agent.items[1]["content"])])
                self.assertEqual(summaries(), [compaction.PREFIX + summed + compaction.SUFFIX])
                asked = self.asked[0]["messages"][0]["content"][0]["text"]
                self.assertTrue(asked.startswith("<first-message>\n[User]: " + order))
                self.assertIn("</first-message>\nThe first message stays before your summary, word for word. Do not repeat it.\n\n<conv", asked)
                self.assertEqual(asked.count("The order."), 1)
                self.assertEqual("<previous-summary>\nthe first summary\n</previous-summary>" in asked, n == 1)
            # Only messages are left behind the summary, so there is no conversation to be told of.
            behind = turn("last " * 2000, say("## Goal\nthe third summary"), compact=True)
            self.assertEqual([b["text"][:20] for b in behind], ["\n\n" + compaction.PREFIX[:18], "\n\nlast last last las"])
            # A new session without a compaction.
            with patch.object(Agent, "tool_bash", lambda a, *_: a.items.append(a.provider.user(
                    [{"type": "input_text", "text": message}])) or "ran"):
                [text] = turn("go on", call("true"))
            self.assertTrue(text["text"].startswith("\n\n" + claude.EARLIER))
            self.assertTrue(text["text"].endswith(f"[User]: {message}\n\n[Tool result]: ran\n\n"))
            # Without a message to the agent at the beginning there is no order.
            (self.dir / "anew").write_text("edited")
            agent.items = [{"role": "assistant", "content": [{"type": "text", "text": "I begin."}]}, *agent.items[1:]]
            agent.save_transcript()
            self.assertEqual(self.restart(agent).submit("next")[1], "ok")
            self.assertEqual(self.asked[-1]["messages"][0]["content"][0]["text"], claude.EARLIER)

    def test_order_that_does_not_stay_is_summed_up(self) -> None:
        # Protects an agent with an order larger than what a compaction keeps: with it in front nearly no room would be left,
        # and each turn would compact again. After that, and after a compaction by an earlier build, the conversation begins
        # with a summary, which must not be taken for an order: each compaction would leave one more.
        with patch.dict(os.environ, GUI2_FIRST_STAYS="1", GUI2_INSTRUCTION="Today's words."):
            agent = self.agent(compaction={"keep_recent_tokens": 1000})
            agent.submit("The order. " * 1000)
            for summed in ("## Goal\nthe first summary", "## Goal\nthe second summary"):
                self.restart(agent).submit("work " * 1000)
                self.asked, self.answers = [], [say(summed)]
                with patch.dict(os.environ, GUI2_COMPACT_AT="1"):
                    agent = self.restart(agent)
                    self.assertEqual(agent.submit("above")[1], "ok")
                self.assertNotIn(compaction.STAYS, self.heard(self.asked[0]))
                self.assertEqual([t for i in agent.items if compaction.PREFIX in (t := compaction.text(i["content"]))],
                                 [compaction.text(agent.items[0]["content"])])
                self.assertEqual(compaction.text(agent.items[0]["content"]),
                                 "Today's words.\n\n" + compaction.PREFIX + summed + compaction.SUFFIX)

    def test_scripted_claude_refuses_a_conversation_sent_anew(self) -> None:
        # Protects what the other tests and all trials rely on to notice that a conversation is paid for twice. If it no
        # longer recognises one, nothing fails.
        for stays in ({}, {"GUI2_FIRST_STAYS": "1"}):
            with self.subTest(stays), patch.dict(os.environ, stays):
                agent = self.agent(request_max_retries=0, stream_max_retries=0)
                agent.submit("the beginning")
                agent.meta["claude"] = None
                self.assertNotEqual(agent.submit("next")[0], "replied")
                self.assertIn("sent anew as text", (self.dir / "refused").read_text())
                (self.dir / "refused").unlink()

    def test_image_reaches_a_new_session(self) -> None:
        # Protects how agents look at pictures: they add them to the transcript, which always starts a new session.
        (self.dir / "anew").write_text("an image")
        agent = self.agent()
        self.look_at_an_image(agent)
        with patch.dict(os.environ, GUI2_FIRST_STAYS="1"):      # the texts behind an order are joined, but not over an image
            self.look_at_an_image(self.agent())
            self.assertEqual([b["type"] for b in self.asked[-1]["messages"][0]["content"]], ["text", "text", "image", "text"])

    def look_at_an_image(self, agent: Agent) -> None:
        agent.submit("hello")
        png = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=="
        agent.items.insert(1, {"role": "user", "content": [
            {"type": "image", "source": {"type": "base64", "media_type": "image/png", "data": png}}]})
        agent.submit("what is it?")
        self.assertEqual([b["source"]["data"] for m in self.asked[-1]["messages"] if isinstance(m["content"], list)
                          for b in m["content"] if b["type"] == "image"], [png])

    def test_several_calls_in_one_answer(self) -> None:
        # Protects that no call is lost: the program leaves one pending and refuses the others.
        agent = self.agent()
        self.answers = [call("echo first", "echo second", "echo third"), say("done")]
        self.assertEqual(agent.submit("go")[1], "done")
        self.assertEqual(agent.provider.open_calls(agent.items), [])
        self.assertNotIn("Make it again", str(agent.items))
        self.assertEqual([b["type"] for b in agent.items[1]["content"]], ["tool_use"] * 3)
        self.assertEqual(self.flags(), ["--resume"])
        journal = [json.loads(line) for line in (agent.log_dir / "journal.jsonl").read_text().splitlines()]
        self.assertEqual([json.loads(e["args"])["command"] for e in journal if e["kind"] == "tool_call"],
                         ["echo first", "echo second", "echo third"])
        heard = self.heard(self.asked[-1])
        self.assertLess(heard.index("[1]\\nfirst"), heard.index("[2]\\nsecond"))
        self.assertIn("[3]\\nthird", heard)
        self.assertEqual(len(self.asked), 2)

    def test_mistaken_call_does_not_end_the_turn(self) -> None:
        # Protects a long conversation from a slip of Claude's. A tool that does not exist is answered by the program,
        # which asks again within the run; a missing argument by Freehand. In a real run the first ended the turn, and
        # the next call paid for the whole conversation again.
        missing, bad = call("x"), call("x")
        missing["content"][0]["name"] = "mcho__placeholder"
        bad["content"][0]["input"] = {"cmd": "x"}
        both = call("x", "echo right")
        both["content"][0]["name"] = "bash"
        before = 0
        for name, answers, said, runs in (
                ("missing tool", [missing, call("echo right")], "No such tool available: mcho__placeholder", 2),
                ("beside a good call", [both], "No such tool available: bash", 2),
                ("missing argument", [bad, call("echo right")], "command", 3)):
            with self.subTest(name):
                agent = self.agent()
                self.answers = [*answers, say("done")]
                self.assertEqual(agent.submit("go")[1], "done")
                self.assertIn(said, str(agent.items))
                self.assertEqual(agent.provider.open_calls(agent.items), [])
                self.assertEqual((len(self.runs()) - before, self.flags()), (runs, ["--resume"]))
                before += runs
                results = [b["content"] for m in self.asked[-1]["messages"] if isinstance(m["content"], list)
                           for b in m["content"] if b["type"] == "tool_result" and not b.get("is_error")]
                self.assertRegex(json.dumps(results[-1]), r'"right\\n')      # the good call ran and was answered

    def test_unknown_behaviour_fails_and_names_the_version(self) -> None:
        # Protects against an update of the program: what this design does not know must never pass for an answer. Where
        # the program put words of its own, the error is all that is left of them: it has to say where and what.
        def script(old: str, new: str) -> Callable[[], None]:
            def change() -> None:
                text = FAKE.read_text()
                self.assertIn(old, text)
                (self.dir / "fake_claude.py").write_text(text.replace(old, new))
                (self.dir / "recorded_claude.json").write_text(FAKE.with_name("recorded_claude.json").read_text())
                self.program.write_text(self.program.read_text().replace(str(FAKE), str(self.dir / "fake_claude.py")))
            return change
        original = self.program.read_text()
        foreign = '[{"text": "one\\ntwo " + "z" * 400, "type": "text"}]'
        says = {f"words {when} the answer": f"other than Freehand {when} Claude's answer: " + (
            r'[{"type": "text", "text": "one\ntwo ' + "z" * 400)[:300] for when in (
                "before", "after the request but before", "after")}
        for name, change, answers in (
                ("words before the answer", script('self.emit("user", message={"role": "user", "content": [block]})',
                                                   f'self.emit("user", message={{"content": {foreign}}})'), None),
                ("words after the request but before the answer", script('self.emit("status")', 'self.emit("status"); '
                                                  f'self.emit("user", message={{"content": {foreign}}})'), None),
                ("words after the answer", script('event("message_stop")', 'event("message_stop"); '
                                                  f'self.emit("user", message={{"content": {foreign}}})'), None),
                ("tool run without us", script('if "defer" in word:', "if False:"), [call("true"), say("x")]),
                ("own tool offered", script("return BUILT_IN if", "return BUILT_IN if 1 or"), None),
                ("own tool used", script('[t for t in self.o.tools.split(",") if t]', '["EndConversation"]'), [{
                    **call("true"), "content": [{"type": "tool_use", "id": "toolu_x", "name": "EndConversation", "input": {}}]}]),
                ("message not passed on", script("if extra:", "if False:"), None),
                ("silent end", script("a = self.ask()", "sys.exit(0)"), None),
                ("unknown stop", lambda: None, [say("x", stop_reason="paused")]),
                ("other model", lambda: None, [say("x", model="claude-haiku-5-5")]),
                ("other end", script('deferred_tool_use=waiting, **usage', 'deferred_tool_use="x", **usage'), None),
                ("other form", script('event("message_stop")', 'print(\'{"type": "assistant"}\')'), None)):
            with self.subTest(name):
                self.program.write_text(original)
                change()
                agent = self.agent()
                self.answers = answers or [call("true"), say("x")]
                with patch.object(Agent, "tool_bash", lambda a, *_: a.items.append(a.provider.user(
                        [{"type": "input_text", "text": "news"}])) or "ran"), patch.object(
                        gui2, "intake", return_value=[7]), patch.object(gui2, "acknowledge") as received, patch.object(
                        claude, "error", wraps=claude.error) as told:
                    summary = self.error(agent)
                # Claude may have answered. A message still pending would pay for that again every minute.
                self.assertEqual(received.call_args.args[1], [7])
                self.assertRegex(summary, r"Claude Code (2\.1\.357|\(version unknown\)) did something Freehand does not know")
                self.assertTrue(told.call_args.args[2].endswith(says.get(name, "")), told.call_args)
                self.assertIn(says.get(name, "")[:200], summary)        # Freehand records 400 characters of an error
                self.assertNotIn("'x'", str(agent.items))
                self.assertIsNone(agent.meta["claude"])          # so the next call starts a new session

    def test_run_that_does_nothing_is_no_answer(self) -> None:
        # Recorded: the program ends with exit 0 and no output when its session has taken the result before.
        agent = self.agent()
        self.answers = [call("true"), {"failed": "529"}]
        agent.cfg["request_max_retries"] = 0
        with patch.object(Agent, "save_meta"):                  # as if Freehand had died before it noted anything
            self.error(agent)
            before = json.loads(json.dumps(agent.meta["claude"]))
        call_id = agent.items[-2]["content"][-1]["id"]
        agent.meta["claude"] = {**before, "items": len(agent.items) - 1, "call": call_id,
                                "print": compaction.fingerprint(agent.items[:-1])}
        self.assertIn("ended without a result (exit 0)", self.error_without_new_text(agent))
        self.answers = [say("done")]
        self.assertEqual(agent.submit("again", interactive=False)[1], "done")
        self.assertEqual(self.flags(), ["--session-id"])

    def error_without_new_text(self, agent: Agent) -> str:
        with agent._session_lock():
            status, summary = agent.run_turn()
        self.assertEqual(status, "error")
        return summary

    def test_failures_are_told_apart(self) -> None:
        # Protects the allowance and the wait for it. A mistake here repeats calls for nothing, spends paid credits, or
        # gives up on a failure that is over in seconds. The status also decides whether GUI 2 reports the agent as out
        # of reach, so that it may lose its ticket: only for what its own call caused.
        limit = "You've hit your session limit · resets 3:45pm"
        offline = {"failed": "529", "more": {"error": "unknown"}, "ending": {"api_error_status": None}}
        for answers, status, words, asked in (
                ([{"failed": "529"}, say("fine")], "replied", "fine", 2),
                ([{"failed": "429", "words": "API Error: Server is temporarily limiting requests (not your usage limit)"},
                  say("fine")], "replied", "fine", 2),
                ([{"failed": "529", "words": "Unable to connect to API (ENOTFOUND)", "more": {"error": "unknown"},
                   "ending": {"api_error_status": None}}, say("fine")], "replied", "fine", 2),
                ([{"failed": "429", "words": limit}], "stopped_usage_limit", limit, 1),
                ([{"failed": "429", "limits": [{"status": "rejected"}]}], "stopped_usage_limit", "scripted", 1),
                ([{"failed": "529"}] * 2, "stopped_unanswered", "HTTP 529", 2),
                ([{"failed": "429", "words": "Server is temporarily limiting requests"}] * 6, "stopped_unanswered", "HTTP 429", 6),
                ([{"failed": "529", "ending": {"api_error_status": None}}] * 6, "stopped_unanswered", "could not be read", 6),
                # Recorded: a server error in a stream that began with HTTP 200, an empty or HTML answer with 200, a 408,
                # and a plan that has ended.
                ([{**offline, "words": "API Error: Internal server error"}] * 6, "stopped_unanswered", "Internal server error", 6),
                ([{**offline, "words": "API Error: Stream ended without receiving any events"}] * 6,
                 "stopped_unanswered", "without receiving any events", 6),
                ([{"failed": "529", "words": "API Error: 408 Request timeout", "more": {"error": "unknown"},
                   "ending": {"api_error_status": 408}}] * 6, "stopped_unanswered", "408 Request timeout", 6),
                ([{"failed": "529", "words": "Claude Code can't use your Claude subscription", "more": {
                    "error": "oauth_org_not_allowed"}, "ending": {"api_error_status": 403}}],
                 "stopped_unanswered", "can't use your Claude subscription", 1),
                ([{**offline, "words": "API Error: Can't reach the API server — check your internet or DNS (ENOTFOUND)"}] * 12,
                 "stopped_unanswered", "No answer", 12),
                ([{"failed": "529", "words": "Prompt is too long", "ending": {"api_error_status": 400}}], "context_full", "no longer fits", 1),
                ([{**offline, "words": "something new"}], "error", "Freehand does not know", 1),
                ([say("paid", limits=[{"status": "allowed", "isUsingOverage": True}])], "error",
                 "paid credits", 1)):
            with self.subTest(answers=answers):
                self.asked, self.answers = [], list(answers)
                agent = self.agent(request_max_retries=1, unbounded_connection_retries=False)    # else it waits for good
                with patch.object(Agent, "_sleep"):
                    got = agent.submit("go")
                self.assertEqual((got[0], len(self.asked)), (status, asked))
                self.assertIn(words, got[1])
                self.assertNotIn("'paid'", str(agent.items))
        self.assertIn("folder", str(session.credentials_problem({"provider": "claude", "claude": {
            "program": str(self.program)}})))                     # never the login and the sessions of the person
        (self.config / ".credentials.json").unlink()
        status, words = self.agent().submit("go", interactive=False)
        self.assertEqual(status, "stopped_unanswered")
        self.assertIn("Claude is not signed in (Not logged in", words)
        self.assertIn('needs "claude"', str(session.credentials_problem({"provider": "claude"})))

    def test_message_comes_again_after_a_server_error_in_the_stream(self) -> None:
        # Protects a question to an agent: were it taken by a turn that nobody answered, the asker would wait for good.
        # The words of the program decide it here, which the test with Freehand's own errors in test_context.py leaves out.
        text, pending, returned = HEADER + "What does it say?", [7], []

        def bridge(_: str, agent: Agent, operation: str, data: bytes) -> list[dict[str, Any]]:
            ids = json.loads(data)
            if operation == "session-return":
                returned.extend(ids)
            pending[:] = [*pending, *ids] if operation == "session-return" else [i for i in pending if i not in ids]
            return [{"ID": i, "Text": text} for i in pending]
        failed = {"failed": "529", "words": "API Error: Internal server error", "more": {"error": "unknown"},
                  "ending": {"api_error_status": None}}
        self.answers = [call("true"), *[failed] * 6, say("It says fine")]
        agent = self.agent()
        with patch.object(gui2, "call", bridge), patch.dict(os.environ, {"GUI2_BRIDGE": "fixture"}), patch.object(Agent, "_sleep"):
            self.assertEqual(agent.submit(text)[0], "stopped_unanswered")
            self.assertEqual((pending, returned), ([7], [7]))
            self.assertEqual(agent.submit(text), ("replied", "It says fine"))
        self.assertEqual((pending, self.heard(self.asked[-1]).count("What does it say?")), ([], 1))

    def test_no_answer_is_paid_for_twice(self) -> None:
        # Protects the owner's money: messages wait and are offered every minute, to every agent, while the plan is
        # used up. Each offer would be charged to paid credits, and nothing would show it.
        until = time.time() + 3600
        self.answers = [say("paid", limits=[{"status": "allowed", "isUsingOverage": True, "resetsAt": until}])]
        self.assertEqual(self.agent().submit("go"), ("replied", "paid"))       # paid for already, so it is used
        for agent in (self.agent(), self.agent()):
            for _ in range(2):
                status, summary = agent.submit("go")
                self.assertEqual(status, "stopped_usage_limit")
                self.assertIn("paid credits", summary)
        self.assertEqual(len(self.asked), 1)
        with patch("time.time", return_value=until + 1):
            self.assertEqual(agent.submit("go")[1], "ok")

    def test_answer_at_the_output_limit_is_kept_as_cut_off(self) -> None:
        # Recorded: the program asks for the rest by itself. Freehand has to decide that, and half a command must not run.
        cut = {**call("rm -r x"), "stop_reason": "max_tokens"}
        cut["content"].insert(0, {"type": "text", "text": "half an ans"})
        def rest(body: dict[str, Any]) -> dict[str, Any]:       # the program may still have asked before it was ended
            return say("the rest" if "the model response was cut off" in self.heard(body) else "not wanted")
        self.answers = [cut, rest, rest]
        agent = self.agent()
        with patch.object(Agent, "tool_bash") as ran:
            self.assertEqual(agent.submit("go")[1], "the rest")
        ran.assert_not_called()
        self.assertIn("half an ans", self.heard(self.asked[-1]))
        self.assertNotIn("rm -r x", self.heard(self.asked[-1]))
        self.assertNotIn("not wanted", str(agent.items))
        self.assertEqual(self.flags(), ["--session-id"])

    def test_stop_ends_the_program_at_once(self) -> None:
        # Protects the user's Esc: the program runs in a group of its own, so nothing else would stop it.
        agent = self.agent()
        started = threading.Event()
        self.answers = [say("before"), lambda body: (started.set(), time.sleep(20), say("late"))[-1], say("after")]
        agent.submit("go")
        failed: list[BaseException] = []

        def turn() -> None:
            try:
                agent.submit("stop me")
            except Cancelled as exc:
                failed.append(exc)
        worker = threading.Thread(target=turn)
        worker.start()
        self.assertTrue(started.wait(60))
        agent.cancel()
        worker.join(10)
        group, end = str(self.runs()[-1]["pid"]), time.monotonic() + 5
        while True:                             # what was killed can take a moment to go on a busy machine
            shown = subprocess.run(["/bin/ps", "-axo", "pgid,pid,stat,command"], capture_output=True, text=True, check=True)
            left = [line for line in shown.stdout.splitlines() if line.split()[0] == group or str(agent.state_dir) in line]
            if not left:
                break
            self.assertLess(time.monotonic(), end, "still there after the stop:\n" + "\n".join(left))
            time.sleep(0.05)
        self.assertEqual(len(failed), 1)
        self.assertEqual(agent.submit("go on")[1], "after")
        self.assertEqual([self.heard(self.asked[-1]).count(t) for t in ("stop me", "go on")], [1, 1])

    def test_freehand_killed_in_a_run(self) -> None:
        # Protects the work of a worker that dies while its tool runs or while Claude answers: it goes on at once, in the
        # same session. A call that the session still waits for has to be answered, and the worker has to see it. In a
        # real run the program asked Claude about it by itself, before it read that the worker had been stopped.
        script = ("import sys, os\nsys.path[:0] = %r\nfrom freehand.runtime.agent import Agent\nfrom pathlib import Path\n"
                  "a = Agent(Path(sys.argv[1])); a.start(); a.submit('begin', interactive=False)\n" % [p for p in sys.path if p])
        # The same while it writes its summary, with a result that the session does not have yet.
        for where in ("tool", "answer", "summary"):
            with self.subTest(where):
                self.asked, agent, reached = [], self.agent(compaction={"keep_recent_tokens": 0}), threading.Event()
                hang = lambda body: (reached.set(), time.sleep(20), say("late"))[-1]    # noqa: E731
                self.answers = [call("echo one"), call(f"touch {self.dir}/tool; sleep 60", "echo two") if where == "tool" else hang]
                role = {"GUI2_COMPACT_AT": "1"} if where == "summary" else {}
                victim = subprocess.Popen([sys.executable, "-c", script, str(agent.h)], stderr=subprocess.DEVNULL,
                                          env={**os.environ, **role})
                end = time.monotonic() + 60
                while not (reached.is_set() or (self.dir / "tool").exists()):
                    self.assertLess(time.monotonic(), end)
                    time.sleep(0.05)
                victim.send_signal(signal.SIGKILL)
                victim.wait()
                (self.dir / "tool").unlink(missing_ok=True)
                subprocess.run(["/usr/bin/pkill", "-9", "-f", f"touch {self.dir}/tool"])
                end = time.monotonic() + 10
                with contextlib.suppress(ProcessLookupError, PermissionError):
                    while time.monotonic() < end:       # an answer that nobody waits for ends too
                        os.kill(self.runs()[-1]["pid"], 0)
                        time.sleep(0.05)
                self.assertLess(time.monotonic(), end)
                self.answers = [say("done")]
                again = self.restart(agent)
                self.assertEqual(again.submit("resume", interactive=False)[1], "done")
                self.assertEqual([self.heard(self.asked[-1]).count(t) for t in ("begin", "resume", '"one', "late")],
                                 [1, 1, 1, 0])
                self.assertEqual(len(self.asked), 3)
                self.assertNotIn(compaction.OWN[:50], self.heard(self.asked[-1]))
                stopped = [self.heard(self.asked[-1]).count(t) for t in
                           (f"touch {self.dir}/tool", "this tool call has no result", "2 tool call(s) had no result", "were run")]
                self.assertEqual(stopped, [1, 1, 1, 0] if where == "tool" else [0, 0, 0, 0])
                self.assertEqual(self.flags(), ["--resume", "--resume-session-at"] if where == "answer" else ["--resume"])

    def test_compaction_leaves_no_session(self) -> None:
        # Protects the separate call for a summary, without a session that fits. It must not see tools or the project's
        # prompt. And it protects the window that a compaction is decided by. Its context is not written for an hour, which
        # costs more and which nobody uses. The journal has to say what was written for how long, or the cost of a call is lost.
        role = patch.dict(os.environ, CLAUDE_CODE_PROMPT_CACHE_TTL="1h")
        role.start()
        self.addCleanup(role.stop)
        agent = self.agent(compaction={"enabled": True, "keep_recent_tokens": 0})
        self.answers = [say("answer " * 400, window=400000, usage={
            "input_tokens": 5, "cache_read_input_tokens": 300, "cache_creation": None})]
        agent.submit("question " * 400)
        self.assertEqual((agent.cfg["context_window"], agent.meta["last_context_tokens"]), (400000, 305))
        self.assertEqual(self.restart(agent).cfg["context_window"], 400000)
        agent.cfg["compaction"]["threshold_tokens"] = 1
        next(self.config.rglob("*.jsonl")).unlink()
        def wrote(minutes: int, hour: int) -> dict[str, Any]:
            return {"cache_creation_input_tokens": minutes + hour, "cache_creation": {
                "ephemeral_5m_input_tokens": minutes, "ephemeral_1h_input_tokens": hour}}
        self.answers = [say("the summary", usage=wrote(70, 0)), say("done", usage=wrote(3, 40))]
        self.assertEqual(agent.submit("next")[1], "done")
        calls = [e for e in map(json.loads, (agent.log_dir / "journal.jsonl").open()) if e["kind"] == "model_call"]
        self.assertEqual([(e.get("purpose"), *(e.get(f"cache_write_{part}tokens") for part in ("", "5m_", "1h_"))) for e in calls],
                         [(None, 0, None, None), ("compaction", 70, 70, 0), (None, 43, 3, 40)])
        summary, after = self.runs()[-2:]
        self.assertIn("--no-session-persistence", summary["argv"])
        self.assertEqual([r["env"].get("CLAUDE_CODE_PROMPT_CACHE_TTL") for r in (summary, after)], ["5m", "1h"])
        self.assertEqual((self.asked[-2]["tools"], self.flags()), ([], ["--session-id"]))
        self.assertIn("the summary", self.heard(self.asked[-1]))
        self.assertEqual(len(list(self.config.rglob("*.jsonl"))), 1)

    def test_answer_that_is_no_summary_leaves_the_conversation(self) -> None:
        # Protects the work of an agent that goes on with it when it is asked for a summary: its answer would
        # replace the conversation, or its command would run in secret. The scripted Claude refuses a conversation that is
        # sent anew after it.
        tool = call("echo never")
        tool["content"].insert(0, say("## Goal")["content"][0])
        for name, bad in (("tool call", tool), ("no heading", say("I go on."))):
            with self.subTest(name):
                self.asked, ran = [], []
                agent = self.agent(compaction={"enabled": True, "threshold_tokens": 1, "keep_recent_tokens": 0})
                self.answers = [call("echo 1"), bad, call("echo 2"), say("## Goal\nIts own words."), say("done")]
                with patch.object(Agent, "tool_bash", lambda a, args, k: ran.append(args["command"]) or args["command"].upper()):
                    self.assertEqual(agent.submit("question " * 400)[1], "done")
                self.assertEqual(ran, ["echo 1", "echo 2"])
                branch = ["--resume", "--fork-session", "--no-session-persistence"]
                self.assertEqual([self.flags(n) for n in range(-5, 0)], [["--session-id"], branch, ["--resume"], branch, ["--session-id"]])
                self.assertEqual([self.heard(self.asked[3]).count(t) for t in ('"ECHO 1', '"ECHO 2', compaction.OWN[:50])], [1, 1, 1])
                self.assertIn("Its own words.", self.heard(self.asked[4]))

    def test_role_says_when_it_is_compacted(self) -> None:
        # Protects the size that a role's context is kept at, and what the role was told to do, which is otherwise gone
        # with the first message. A second compaction has to find the summary behind the instruction and carry it on.
        # Claude reports 1.8 times Freehand's own count, as in real conversations. The first turn with a number has to
        # go by what was reported before there was one: by Freehand's count this conversation is below the number.
        def turn(agent: Agent, text: str, *answers: str, **role: str) -> Agent:
            counted = [lambda body, a=a: say(a, usage={"input_tokens": len(self.heard(body)) * 9 // 20}) for a in answers]
            with patch.dict(os.environ, role):
                again, self.asked, self.answers = self.restart(agent), [], counted
                self.assertEqual(again.submit(text, interactive=False)[1], answers[-1])
            self.assertEqual((len(self.asked), self.answers), (len(answers), []))
            return again

        def first() -> str:
            """The first message. Claude gets it in a new session, where Freehand's own line stands before everything."""
            content = json.loads((agent.h / "transcript.json").read_text())["items"][0]["content"][0]["text"]
            self.assertIn(json.dumps(content, ensure_ascii=False)[1:-1], self.heard(self.asked[-1]))
            return content

        agent = self.agent()
        config = (agent.h / "config.json").read_bytes()
        turn(agent, "Old words.\n\nThe assignment. " + "early " * 40000, "done")    # 60,000 tokens by Freehand's count
        turn(agent, "late " * 20000, "done")                                        # 25,000, which are kept
        turn(agent, "no number", "done", GUI2_INSTRUCTION="Never seen.")
        self.assertTrue(first().startswith("Old words."))
        self.assertNotIn("Never seen.", self.heard(self.asked[-1]))
        role = {"GUI2_COMPACT_AT": "100000", "GUI2_INSTRUCTION": "Today's words.\nAll of them."}
        turn(agent, "above", "## Goal\nThe assignment, summed up", "goes on", **role)
        start = role["GUI2_INSTRUCTION"] + "\n\n" + compaction.PREFIX
        self.assertTrue(first().startswith(start + "## Goal\nThe assignment, summed up" + compaction.SUFFIX))
        self.assertIn("above", self.heard(self.asked[-1]))
        turn(agent, "once is enough", "done", **role)
        turn(agent, "more " * 50000, "## Goal\nsummed up again", "goes on", **role)
        self.assertEqual(self.heard(self.asked[0]).count("The assignment, summed up"), 1)
        self.assertTrue(first().startswith(start + "## Goal\nsummed up again" + compaction.SUFFIX))
        self.assertEqual(self.heard(self.asked[-1]).count("Today's words."), 1)
        self.assertEqual((agent.h / "config.json").read_bytes(), config)


if __name__ == "__main__":
    unittest.main()
