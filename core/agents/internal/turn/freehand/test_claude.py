"""claude.py under the Worker of turn.py, from a build of core/build.sh, with a scripted Claude: test_claude.py BUILD.

It follows internal/sessions/freehand/tests/test_claude.py, in the form that Worker has: messages come from the inbox, each
turn loads the conversation from its files, and where nobody answers the turn waits. These tests show that our side is
kept; that the real program keeps its own is for a run of the real one to show."""
import contextlib
import fcntl
import http.server
import io
import json
import os
import pwd
import re
import signal
import subprocess
import sys
import tempfile
import threading
import time
import unittest
from pathlib import Path
from unittest.mock import patch

HERE = Path(__file__).resolve().parent
sys.path.append(str(HERE))
from test_turn import BUILD, FAKE, call, say  # noqa: E402

sys.path.insert(0, str(BUILD / "freehand"))
import turn  # noqa: E402
import claude  # noqa: E402
from turn import freehand  # noqa: E402

MODEL = "claude-opus-5-6"


def text(content):
    return content if isinstance(content, str) else "".join(b.get("text", "") for b in content)


class ClaudeProgram(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.dir = Path(tmp.name).resolve()
        self.gui2, self.work = self.dir / "home/.local/share/gui2", self.dir / "work"
        self.config, self.program = self.gui2 / "claude", self.gui2 / "claude-program"
        for d in (self.config, self.work):
            d.mkdir(parents=True)
        (self.config / ".credentials.json").touch()
        self.program.write_text(f"#!{sys.executable} -I\nimport runpy\n"
                                f"runpy.run_path({str(FAKE)!r}, {{'PROGRAM': __file__}}, '__main__')\n")
        self.program.chmod(0o700)
        self.asked, self.answers, self.agents = [], [], 0   # an answer, or a function of the request that returns one
        test = self

        class Model(http.server.BaseHTTPRequestHandler):
            def log_message(self, *_):
                pass

            def do_POST(self):
                body = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
                test.asked.append(body)
                a = test.answers.pop(0) if test.answers else say("ok")
                data = json.dumps(a(body) if callable(a) else a).encode()
                with contextlib.suppress(OSError):          # the run was killed
                    self.send_response(200)
                    self.end_headers()
                    self.wfile.write(data)
        server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Model)
        threading.Thread(target=server.serve_forever, daemon=True).start()
        self.addCleanup(server.server_close)
        self.addCleanup(server.shutdown)
        (self.gui2 / "api").write_text(f"http://127.0.0.1:{server.server_port}/")
        self.addCleanup(lambda: self.assertEqual([f.read_text() for f in self.gui2.glob("refused")], []))
        for p in (patch.dict(os.environ, {
                "CORE_HOME": str(self.dir), "HOME": str(self.dir / "home"),
                "FREEHAND_HOME": str(self.dir / "agents"), "USER": "no/account", "LOGNAME": "no/account",
                "ANTHROPIC_API_KEY": "secret-key", "ANTHROPIC_AUTH_TOKEN": "secret-token", "ANTHROPIC_BASE_URL": "http://elsewhere",
                "CLAUDE_CODE_OAUTH_TOKEN": "secret-login", "CLAUDE_CODE_EFFORT_LEVEL": "low", "CLAUDECODE": "1",
                "OPENAI_API_KEY": "secret-other", "MAX_THINKING_TOKENS": "1"}),
                patch.object(freehand, "retry_delay", return_value=0.0)):
            p.start()
            self.addCleanup(p.stop)
        here = os.getcwd()                                  # turn.py works in the agent's folder
        os.chdir(self.work)
        self.addCleanup(os.chdir, here)

    def agent(self, prompt="The role.", **config):
        self.agents += 1
        os.environ["CORE_AGENT"] = f"agent-{self.agents}"
        h = self.dir / "agents/sessions" / os.environ["CORE_AGENT"]
        (h / "inbox").mkdir(parents=True)
        (h / "prompt.md").write_text(prompt)
        (h / "front").write_text("the text of the role.")
        freehand.write_json(h / "config.json", {
            "provider": "claude", "api_base": claude.Claude.api_base, "auth": "none", "model": MODEL, "reasoning_effort": "high",
            "claude": {"program": str(self.program), "config_dir": str(self.config)}, "workdir": str(self.work), **config})
        return turn.Worker(h)

    def tell(self, agent, *texts):
        n = len(list((agent.h / "inbox").iterdir()))
        for i, t in enumerate(texts, n + 1):
            (agent.h / "inbox/new").write_text(t)
            (agent.h / "inbox/new").rename(agent.h / f"inbox/{i}")

    def turn(self, agent, *texts):
        """What main() does in a process of its own: only what is in the files counts."""
        self.tell(agent, *texts)
        with agent._session_lock():
            agent.start()
            status, said = agent.run_turn()
            agent.finish(status, said)
        return status, said

    def runs(self):
        return [json.loads(line) for line in (self.gui2 / "runs.jsonl").read_text().splitlines()]

    def flags(self, n=-1):
        argv = self.runs()[n]["argv"]
        return [f for f in ("--session-id", "--resume", "--resume-session-at", "--fork-session", "--no-session-persistence") if f in argv]

    @staticmethod
    def heard(body):
        """Everything Claude reads in the conversation, as one text."""
        return json.dumps(body["messages"], ensure_ascii=False)

    @staticmethod
    def tool(does):
        """Freehand's own tool is replaced, not what Worker does around it."""
        return patch.object(freehand.Agent, "tool_bash", lambda a, args, k: does(a, args["command"]) or "ran")

    def test_only_our_prompt_and_tools_reach_claude(self):
        # Protects what Claude reads and which account pays. A dropped flag or variable shows nowhere else: the agents
        # would quietly follow the user's own instructions, or spend an API key.
        (self.config / "CLAUDE.md").write_text("LEAK user instructions")
        (self.work / "CLAUDE.md").write_text("LEAK project instructions")
        (self.config / ".claude.json").write_text(json.dumps({"mcpServers": {"leak": {"command": "/usr/bin/false", "args": []}}}))
        (self.config / "settings.json").write_text(json.dumps({"hooks": {"PreToolUse": [{"hooks": [
            {"type": "command", "command": f"touch {self.dir}/LEAK"}]}]}}))
        (self.work / "secret").write_text("LEAK file")
        agent = self.agent("Our prompt,\n/exactly @secret as written.")
        typed = "/help me with @secret and $HOME"
        self.answers = [call("echo one"), say("done")]
        self.assertEqual(self.turn(agent, typed), ("done", "done"))
        for body in self.asked:
            self.assertEqual(body["system"].split("\n", 1)[1], agent.prompt)
            self.assertEqual((body["model"], body["effort"]), (MODEL, "high"))
            self.assertEqual([t["name"] for t in body["tools"]], ["mcp__freehand__bash"])
            self.assertEqual(body["tools"][0]["description"], agent.tools[0]["description"])
            self.assertIn(typed, self.heard(body))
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

    def test_changed_prompt_counts_at_once(self):
        # Protects a role's new text in a running conversation: the program would keep the first one.
        (self.gui2 / "anew").write_text("another prompt")
        agent = self.agent("first")
        self.turn(agent, "go")
        (agent.h / "prompt.md").write_text("second")
        self.turn(agent, "go on")
        self.assertEqual([b["system"].rsplit("\n", 1)[1] for b in self.asked], ["first", "second"])
        self.assertIn("--resume", self.flags())

    def test_message_in_a_turn_arrives_once(self):
        # Protects agent messages, which nobody would notice missing or doubled: with a tool result, when the service
        # refuses the run that carried them, and when that run is killed.
        for failure in (None, {"failed": "529"}, "killed"):
            with self.subTest(failure=failure):
                self.asked, message = [], "please check “line ends” & <tags>"
                agent = self.agent()
                stop = (lambda body: (agent.cancel(), time.sleep(1), say("never read"))[-1]) if failure == "killed" else failure
                self.answers = [call("echo result-one"), *([stop] if stop else []), call("echo result-two"), say("done")]

                def tool(a, command):
                    if "one" in command:
                        self.tell(a, message)
                    return command[5:].upper()
                with self.tool(tool):
                    if failure == "killed":
                        with self.assertRaises(freehand.Cancelled):
                            self.turn(agent, "go")
                        agent = turn.Worker(agent.h)
                        self.assertEqual(self.turn(agent)[1], "done")
                    else:
                        self.assertEqual(self.turn(agent, "go")[1], "done")
                ids = {r["argv"][r["argv"].index(f) + 1] for r in self.runs()[-len(self.asked):] for f in
                       ("--session-id", "--resume") if f in r["argv"]}
                self.assertEqual(len(ids), 1)                       # a short failure does not pay for a new session
                for body in self.asked[1:]:
                    self.assertEqual(self.heard(body).count(message), 1)
                    self.assertEqual(self.heard(body).count("RESULT-ONE"), 1)
                self.assertEqual(self.heard(self.asked[-1]).count("RESULT-TWO"), 1)
                self.assertEqual(str(agent.items).count("line ends"), 1)

    def test_texts_of_one_turn_stay_apart(self):
        # Protects who said what: messages that begin a turn, in a new session and in a resumed one, or come during it. The
        # other tests only count the messages.
        agent = self.agent()
        for n, flags in ((7, ["--session-id"]), (8, ["--resume", "--resume-session-at"]), (9, ["--resume"])):
            texts = [f"[Agent message from planner · message {i}]\nplease check\n[End of message {i}]" for i in (n, n + 10, n + 20)]
            self.answers = [call("true")] if n == 9 else []
            with self.subTest(n), self.tool(lambda a, _: self.tell(a, *texts)):
                self.turn(agent, *(["go"] if n == 9 else texts))
                self.assertEqual(self.flags(), flags)
                said = [text(m["content"]) for m in self.asked[-1]["messages"]]
                self.assertEqual(sum("\n\n".join(texts) in t for t in said), 1, said)

    def test_long_messages_stay_in_the_session(self):
        # Protects what a long message in a turn costs, and that it is whole and in its order. The program takes 10,000
        # UTF-16 units from one hook, and hooks end in any order. When it is killed between two pieces, all come again.
        added = "PostToolUse:mcp__freehand__bash hook additional context: "
        lines = [f"{n} " + "word " * 600 + "\n" for n in range(9)]
        texts = ["".join(lines), "x" + "😀" * 12_000, "short"]
        agent = self.agent()
        self.answers = [call("true"), say("done"), say("after")]
        with self.tool(lambda a, _: self.tell(a, *texts)):
            self.turn(agent, "go")
        self.assertEqual(self.flags(), ["--resume"])
        said = self.asked[-1]["messages"][-1]["content"]
        self.assertTrue(said.replace("\n\n" + added, "").endswith("\n\n".join(texts)), said[:300])
        self.assertIn("word \n\n\n" + added + "3 word", said)       # cut behind a line
        self.turn(agent, "go on")
        self.assertIn(said, [m["content"] for m in self.asked[-1]["messages"]])

        (self.gui2 / "anew").write_text("the run that carried them broke off")
        source = FAKE.read_text()                           # and a program that dies behind the first piece
        dies = 'self.emit("hook_additional_context", attachment={**about, "content": [t]}))'
        self.assertIn(dies, source)
        (self.dir / "fake_claude.py").write_text(source.replace(dies, dies + "; sys.exit(1)"))
        (self.dir / "recorded_claude.json").write_text(FAKE.with_name("recorded_claude.json").read_text())
        original = self.program.read_text()
        self.program.write_text(original.replace(str(FAKE), str(self.dir / "fake_claude.py")))
        agent = self.agent()
        self.answers = [call("true"), say("done")]
        with self.tool(lambda a, _: self.tell(a, *texts)):
            self.assertEqual(self.turn(agent, "go")[0], "error")
        self.program.write_text(original)
        self.assertEqual(self.turn(agent, "go on")[1], "done")
        for t in texts:
            self.assertEqual(sum(text(m["content"]).count(t) for m in self.asked[-1]["messages"]), 1)

    def test_refused_user_message_is_not_doubled(self):
        # Protects the same for a message between turns: the program keeps a refused one in its session.
        agent = self.agent(request_max_retries=1)
        self.answers = [say("hello"), {"failed": "529"}, say("heard")]
        self.turn(agent, "first")
        self.assertEqual(self.turn(agent, "only once")[1], "heard")
        self.assertEqual(self.heard(self.asked[-1]).count("only once"), 1)
        self.assertEqual(self.flags(), ["--resume", "--resume-session-at"])

    def test_session_that_does_not_match_starts_anew(self):
        # Protects Freehand's transcript as the truth. Resuming a session that holds something else goes on without
        # any error, from a conversation that nobody else can see.
        def edited(a):
            a.items[0]["content"][-1]["text"] = "an edited beginning"

        def lost(a):
            for f in self.config.rglob("*.jsonl"):
                f.unlink()

        def died(a):                                        # an answer that Freehand never saved
            del a.items[-2:]                                # with Freehand's note about the turn behind it
        for change in (edited, lost, died):
            with self.subTest(change.__name__):
                agent = self.agent()
                self.answers = [call("echo"), say("so far")]
                with self.tool(lambda *_: "kept-result"):
                    self.turn(agent, "the beginning")
                (self.gui2 / "anew").write_text(change.__name__)
                change(agent)
                agent.save_transcript()
                self.assertEqual(self.turn(agent, "next")[0], "done")
                self.assertEqual(self.flags(), ["--session-id"])
                self.assertEqual(len([m for m in self.asked[-1]["messages"] if m["role"] == "user"]), 1)
                self.assertEqual(self.heard(self.asked[-1]).count("[Tool result]: kept-result"), 1)
                if change is edited:
                    self.assertIn("an edited beginning", self.heard(self.asked[-1]))

    def test_scripted_claude_refuses_a_conversation_sent_anew(self):
        # Protects what the other tests rely on to notice that a conversation is paid for twice. If it no longer
        # recognises one, nothing fails.
        agent = self.agent()
        self.turn(agent, "the beginning")
        agent.meta["claude"] = None
        agent.save_meta()
        self.assertEqual(self.turn(agent, "next")[0], "error")
        self.assertIn("sent anew as text", (self.gui2 / "refused").read_text())
        (self.gui2 / "refused").unlink()

    def test_image_reaches_a_new_session(self):
        # Protects how agents look at pictures: they add them to the transcript, which always starts a new session.
        (self.gui2 / "anew").write_text("an image")
        png = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=="

        def add(a, _):
            items = json.loads((a.h / "transcript.json").read_text())["items"]
            items.insert(1, {"role": "user", "content": [
                {"type": "image", "source": {"type": "base64", "media_type": "image/png", "data": png}}]})
            (a.h / "transcript.json").write_text(json.dumps({"items": items}))
        self.answers = [call("look"), say("a dot")]
        with self.tool(add):
            self.assertEqual(self.turn(self.agent(), "what is it?")[1], "a dot")
        self.assertEqual(self.flags(), ["--session-id"])
        self.assertEqual([b["source"]["data"] for m in self.asked[-1]["messages"] if isinstance(m["content"], list)
                          for b in m["content"] if b["type"] == "image"], [png])

    def test_several_calls_in_one_answer(self):
        # Protects that no call is lost or made twice: the program leaves one pending and refuses the others, and what the
        # agent reads at each has to be true, also when Freehand died or was stopped in one of them. And what each answer
        # cost: the program gives the sum of the session, and a day added up from that would be wrong unnoticed.
        agent = self.agent()
        self.answers = [call("echo first", "echo second", "echo third", cost=0.25), say("done", cost=0.5)]
        self.assertEqual(self.turn(agent, "go")[1], "done")
        self.assertEqual(agent.provider.open_calls(agent.items), [])
        answer = next(i for i in agent.items if i["role"] == "assistant")
        self.assertEqual([b["type"] for b in answer["content"]], ["tool_use"] * 3)
        self.assertEqual(self.flags(), ["--resume"])
        journal = [json.loads(line) for line in (agent.log_dir / "journal.jsonl").read_text().splitlines()]
        self.assertEqual([json.loads(e["args"])["command"] for e in journal if e["kind"] == "tool_call"],
                         ["echo first", "echo second", "echo third"])
        self.assertEqual([e["cost_usd"] for e in journal if e["kind"] == "model_call"], [0.25, 0.5])
        self.assertEqual(len(self.asked), 2)
        others = ["PreToolUse:mcp__freehand__bash hook error: This is no error. The call is run together with the first one "
                  "of this answer, and its result stands there. Do not make it again."] * 2

        def results():
            return [text(b["content"]) for m in self.asked[-1]["messages"] if isinstance(m["content"], list)
                    for b in m["content"] if b["type"] == "tool_result"]
        *refused, first = results()
        self.assertEqual(refused, others)
        ran = "\n\n".join(f"[{n}]\n{r}\n[exit 0, 0.0s]" for n, r in enumerate(("first", "second", "third"), 1))
        self.assertEqual(re.sub(r"\d\.\ds", "0.0s", first), "[All 3 calls of your answer were run, one after the other. Their "
                         f"results, in the order of the calls:]\n\n{ran}")

        stopped = "[interrupted by the user before this finished]"
        for end, read in ((SystemExit, [freehand.NO_RESULT] * 3), (freehand.Cancelled, ["ran", stopped, stopped])):
            with self.subTest(end.__name__):
                agent, ran = self.agent(), []

                def breaks(_, command):
                    ran.append(command)
                    if command == "two":
                        raise end
                self.answers = [call("one", "two", "three"), say("done")]
                with self.tool(breaks):
                    with self.assertRaises(end):
                        self.turn(agent, "go")
                    if end is freehand.Cancelled:
                        agent.interrupted()                 # as the window does
                    self.assertEqual(self.turn(turn.Worker(agent.h), "go on")[1], "done")
                self.assertEqual(ran, ["one", "two"])
                self.assertEqual(results(), [*others, "\n\n".join(f"[{n}]\n{r}" for n, r in enumerate(read, 1))])

    def test_mistaken_call_does_not_end_the_turn(self):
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
                self.assertEqual(self.turn(agent, "go")[1], "done")
                self.assertIn(said, str(agent.items))
                self.assertEqual(agent.provider.open_calls(agent.items), [])
                self.assertEqual((len(self.runs()) - before, self.flags()), (runs, ["--resume"]))
                before += runs
                results = [b["content"] for m in self.asked[-1]["messages"] if isinstance(m["content"], list)
                           for b in m["content"] if b["type"] == "tool_result" and not b.get("is_error")]
                self.assertRegex(json.dumps(results[-1]), r'"right\\n')      # the good call ran and was answered

    def test_unknown_behaviour_fails_and_names_the_version(self):
        # Protects against an update of the program: what this design does not know must never pass for an answer. Where
        # the program put words of its own, the error is all that is left of them: it has to say where and what.
        def script(old, new):
            def change():
                source = FAKE.read_text()
                self.assertIn(old, source)
                (self.dir / "fake_claude.py").write_text(source.replace(old, new))
                (self.dir / "recorded_claude.json").write_text(FAKE.with_name("recorded_claude.json").read_text())
                self.program.write_text(original.replace(str(FAKE), str(self.dir / "fake_claude.py")))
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
                ("message not passed on", script("for t in extra:", "for t in []:"), None),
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
                with self.tool(lambda a, _: self.tell(a, "news")), patch.object(claude, "error", wraps=claude.error) as told:
                    status, summary = self.turn(agent, "go")
                # Claude may have answered. A turn that waits and asks again would pay for that every minute.
                self.assertEqual(status, "error", summary)
                self.assertEqual({f.suffix for f in (agent.h / "inbox").iterdir()}, {".heard"})
                self.assertRegex(summary, r"Claude Code (2\.1\.357|\(version unknown\)) did something Freehand does not know")
                self.assertTrue(told.call_args.args[2].endswith(says.get(name, "")), told.call_args)
                self.assertIn(says.get(name, "")[:200], summary)        # Freehand records 400 characters of an error
                self.assertNotIn("'x'", str(agent.items))
                self.assertIsNone(agent.meta["claude"])          # so the next call starts a new session

    def test_run_that_does_nothing_is_no_answer(self):
        # Recorded: the program ends with exit 0 and no output when its session has taken the result before.
        (self.gui2 / "anew").write_text("the session is given up")
        agent, before = self.agent(), []
        self.answers = [call("true"), say("lost"), say("done")]
        with self.tool(lambda a, _: before.append(json.loads(json.dumps(a.meta["claude"])))):
            self.turn(agent, "go")
        del agent.items[-2:]                                # as if Freehand had died before it noted anything
        agent.meta["claude"] = before[0]
        agent.save_transcript()
        agent.save_meta()
        status, summary = self.turn(agent)
        self.assertEqual(status, "error")
        self.assertIn("ended without a result (exit 0)", summary)
        self.assertEqual(self.turn(agent, "again")[1], "done")
        self.assertEqual(self.flags(), ["--session-id"])

    def test_failures_are_told_apart(self):
        # Protects the allowance and the wait for it. A mistake here repeats calls for nothing, spends paid credits, or
        # ends a turn over a failure that is over in seconds. Where nobody answers, the turn says why, waits a minute and
        # asks again, and the message is heard once.
        limit = "You've hit your session limit · resets 3:45pm"
        offline = {"failed": "529", "more": {"error": "unknown"}, "ending": {"api_error_status": None}}
        short, waits = "fine", "waits"
        for failed, times, outcome, words in (
                ({"failed": "529"}, 1, short, ""),
                ({"failed": "429", "words": "API Error: Server is temporarily limiting requests (not your usage limit)"}, 1, short, ""),
                ({**offline, "words": "API Error: Internal server error"}, 1, short, ""),
                ({**offline, "words": "Unable to connect to API (ENOTFOUND)"}, 1, short, ""),
                ({"failed": "429", "words": limit}, 2, waits, limit),
                ({"failed": "429", "words": "You've reached your monthly spend limit"}, 1, waits, "spend limit"),
                ({"failed": "429", "words": "You're out of usage credits"}, 1, waits, "usage credits"),
                ({"failed": "429", "words": "Credit balance is too low"}, 1, waits, "Credit balance"),
                ({"failed": "429", "limits": [{"status": "rejected"}]}, 1, waits, "scripted"),
                ({"failed": "529"}, 2, waits, ""),
                ({"failed": "429", "words": "Server is temporarily limiting requests"}, 6, waits, "temporarily limiting"),
                ({"failed": "529", "ending": {"api_error_status": None}}, 6, waits, ""),
                # Recorded: a server error in a stream that began with HTTP 200, an empty or HTML answer with 200, a 408,
                # and a plan that has ended.
                ({**offline, "words": "API Error: Internal server error"}, 6, waits, "Internal server error"),
                ({**offline, "words": "API Error: Stream ended without receiving any events"}, 6, waits, "without receiving any events"),
                ({"failed": "529", "words": "API Error: 408 Request timeout", "more": {"error": "unknown"},
                  "ending": {"api_error_status": 408}}, 6, waits, "408 Request timeout"),
                ({"failed": "529", "words": "Claude Code can't use your Claude subscription", "more": {
                    "error": "oauth_org_not_allowed"}, "ending": {"api_error_status": 403}}, 1, waits, "can't use your Claude subscription"),
                # Freehand itself waits for a lost network, for as long as it takes.
                ({**offline, "words": "API Error: Can't reach the API server — check your internet or DNS (ENOTFOUND)"}, 3, waits,
                 "Can't reach the API server"),
                ({"failed": "529", "words": "Prompt is too long", "ending": {"api_error_status": 400}}, 1, "context_full", "no longer fits"),
                ({**offline, "words": "something new"}, 1, "error", "Freehand does not know"),
                (say("paid", limits=[{"status": "allowed", "isUsingOverage": True}]), 1, "error", "paid credits")):
            with self.subTest(failed=failed, times=times):
                self.asked, self.answers = [], [failed] * times + [say("fine")]
                agent, told = self.agent(request_max_retries=1), io.StringIO()
                with patch.object(freehand.Agent, "_sleep"), contextlib.redirect_stdout(told):
                    status, said = self.turn(agent, "only once")
                goes_on = outcome in (short, waits)
                self.assertEqual((status, len(self.asked)), ("done" if goes_on else outcome, times + goes_on))
                self.assertIn(words, told.getvalue() if goes_on else said)
                self.assertEqual(bool(told.getvalue()), outcome == waits, told.getvalue())
                self.assertEqual(self.heard(self.asked[-1]).count("only once"), 1)
                self.assertNotIn("'paid'", str(agent.items))

        # A summary that gives up on a short refusal sends the whole conversation straight back into the same limit.
        with patch.object(turn.makers, "GUI2", self.gui2):
            astra = dict(model=claude.ASTRA, compaction={"enabled": True}, **turn.makers.of(claude.ASTRA).prepare())
        agent = self.agent(**astra)
        busy = {"failed": "429", "words": "API Error: Rate limit exceeded (retry after 32s)"}
        self.asked, pauses = [], []
        self.answers = [call("echo one", usage={"input_tokens": 260_000}), busy, say("## Goal\nContinue here."), say("done")]

        def wait(seconds):
            pauses.append((len(self.asked), seconds))
        with patch.object(agent, "_sleep", wait), contextlib.redirect_stdout(io.StringIO()):
            outcome = self.turn(agent, "first", "news " * 18_000)
        self.assertEqual(pauses, [(2, 60)])
        self.assertEqual(outcome, ("done", "done"))
        self.assertEqual(["Write the summary" in self.heard(body) for body in self.asked], [False, True, True, False])
        self.assertEqual(self.heard(self.asked[-1]).count("Continue here."), 1)

        # At handoff after either wait, the window must see the edit, not the conversation sent to the maker.
        original, edited, result = "original message.", "edited message.", "the command result."
        (self.work / "result").write_text(result)

        def open_window(_):
            fcntl.flock(window, fcntl.LOCK_EX)
            transcript.write_text(transcript.read_text().replace(original, edited))

        for tokens, summary in ((1_000, False), (260_000, True)):
            with self.subTest(summary=summary):
                agent = self.agent(**astra)
                transcript = agent.h / "transcript.json"
                self.asked = []
                self.answers = [call('echo x >> "$FREEHAND_SESSION/runs"; cat result', usage={"input_tokens": tokens}), busy]
                with ((agent.h / "window").open("a") as window, patch.object(agent, "_sleep", open_window),
                      contextlib.redirect_stdout(io.StringIO()), self.assertRaises(turn.GiveWay)):
                    self.turn(agent, original, "news " * 18_000)
                self.assertEqual(["Write the summary" in self.heard(body) for body in self.asked], [False, summary])
                saved = transcript.read_text()
                self.assertEqual([saved.count(t) for t in (edited, original, result)], [1, 0, 1])
                self.assertEqual((agent.h / "runs").read_text(), "x\n")

    def test_no_login_waits_for_the_owner(self):
        # Protects the agents' work while the login is gone, and the word to the owner, which comes only as long as each
        # refusal renews the file. And the owner's own login: without a folder of its own the program would take that,
        # and nobody would notice.
        login, told, file, reasons = self.config / ".credentials.json", io.StringIO(), self.dir / "agents/no-login", []
        login.unlink()

        def sleep(*_):
            reasons.append(file.read_text())
            file.unlink()
            if len(reasons) == 2:
                login.touch()
        with patch.object(freehand.Agent, "_sleep", sleep), contextlib.redirect_stdout(told):
            self.assertEqual(self.turn(self.agent(), "go"), ("done", "ok"))
        self.assertEqual(reasons, [told.getvalue()] * 2)            # said once, written each time
        self.assertFalse(file.exists())
        self.assertIn("Claude is not signed in (Not logged in", told.getvalue())
        self.assertIn(f"CLAUDE_CONFIG_DIR={self.config} {self.program} auth login", told.getvalue())
        runs = len(self.runs())
        for given, words in (({"program": str(self.program)}, "a folder of its own"), ({}, 'needs "claude"')):
            told = io.StringIO()
            with patch.object(freehand.Agent, "_sleep", side_effect=freehand.Cancelled), contextlib.redirect_stdout(told):
                with self.assertRaises(freehand.Cancelled):
                    self.turn(self.agent(claude=given), "go")
            self.assertIn(words, told.getvalue())
        self.assertEqual(len(self.runs()), runs)

    def test_answer_at_the_output_limit_is_kept_as_cut_off(self):
        # Recorded: the program asks for the rest by itself. Freehand has to decide that, and half a command must not run.
        cut = {**call("rm -r x"), "stop_reason": "max_tokens"}
        cut["content"].insert(0, {"type": "text", "text": "half an ans"})

        def rest(body):                                     # the program may still have asked before it was ended
            return say("the rest" if "the model response was cut off" in self.heard(body) else "not wanted")
        self.answers = [cut, rest, rest]
        agent, ran = self.agent(), []
        with self.tool(lambda _, command: ran.append(command)):
            self.assertEqual(self.turn(agent, "go")[1], "the rest")
        self.assertEqual(ran, [])
        self.assertIn("half an ans", self.heard(self.asked[-1]))
        self.assertNotIn("rm -r x", self.heard(self.asked[-1]))
        self.assertNotIn("not wanted", str(agent.items))
        self.assertEqual(self.flags(), ["--session-id"])

    def test_stop_ends_the_program_at_once(self):
        # Protects a stop: the program runs in a group of its own, so nothing else would end it, and its late answer
        # would cost allowance.
        agent, started, stopped = self.agent(), threading.Event(), []
        self.answers = [say("before"), lambda body: (started.set(), time.sleep(20), say("late"))[-1], say("after")]
        self.turn(agent, "go")

        def work():
            try:
                self.turn(agent, "stop me")
            except freehand.Cancelled as exc:
                stopped.append(exc)
        worker = threading.Thread(target=work)
        worker.start()
        self.assertTrue(started.wait(60))
        agent.cancel()
        worker.join(10)
        self.assertEqual(len(stopped), 1)
        self.gone(self.runs()[-1]["pid"])
        self.assertEqual(self.turn(turn.Worker(agent.h), "go on")[1], "after")
        self.assertEqual([self.heard(self.asked[-1]).count(t) for t in ("stop me", "go on")], [1, 1])

    def gone(self, group):
        """Wait until nothing of a run is left; what was killed can take a moment to go on a busy machine."""
        end = time.monotonic() + 10
        with contextlib.suppress(ProcessLookupError, PermissionError):
            while True:
                os.killpg(group, 0)
                self.assertLess(time.monotonic(), end, "the program is still there")
                time.sleep(0.05)

    def test_killed_in_a_run(self):
        # Protects the work of an agent that dies while its tools run or while Claude answers: it goes on at once, in the
        # same session. A call that the session still waits for has to be answered, and the agent has to see it. In a
        # real run the program asked Claude about it by itself, before it read that the agent had been stopped.
        for where in ("tool", "answer"):
            with self.subTest(where):
                agent, reached, began = self.agent(), threading.Event(), self.dir / "began"
                self.asked = []

                def hang(body):
                    reached.set()
                    time.sleep(20)
                    return say("late")
                self.answers = [call("echo one"), hang if where == "answer" else call(
                    f"echo $$ > {began}.new; mv {began}.new {began}; exec sleep 60", "echo two"), say("done")]
                self.tell(agent, "begin")
                line = [BUILD / "core-freehand", MODEL, "high"]
                victim = subprocess.Popen(line, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
                end = time.monotonic() + 60
                while not (reached.is_set() or began.exists()):
                    self.assertLess(time.monotonic(), end)
                    time.sleep(0.05)
                victim.kill()                               # only the turn itself, so an answer nobody waits for has to end too
                victim.wait()
                pid = began.exists() and int(began.read_text())
                began.unlink(missing_ok=True)
                if where == "tool":
                    os.kill(pid, signal.SIGKILL)
                self.gone(self.runs()[-1]["pid"])
                self.tell(agent, "resume")
                again = subprocess.run(line, text=True, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, timeout=60)
                self.assertEqual((again.returncode, again.stdout), (0, "done\n"))
                heard = self.heard(self.asked[-1])
                self.assertEqual([heard.count(t) for t in ('begin"', "resume", '"one', "late")], [1, 1, 1, 0])
                self.assertEqual(len(self.asked), 3)
                self.assertEqual([heard.count(t) for t in ("exec sleep 60", "this tool call has no result",
                                                           "2 tool call(s) had no result", "were run")],
                                 [1, 2, 1, 0] if where == "tool" else [0, 0, 0, 0])
                self.assertEqual(self.flags(), ["--resume", "--resume-session-at"] if where == "answer" else ["--resume"])

    def test_compaction_leaves_no_session(self):
        # Protects the separate call for a summary, without a session that fits, as Freehand makes it at the window's end.
        # It must not see tools or the agent's prompt. And it protects the window that a compaction is decided by.
        agent = self.agent()
        self.answers = [say("answer " * 400, window=400000, usage={
            "input_tokens": 5, "cache_read_input_tokens": 300, "cache_creation": None})]
        self.turn(agent, "question " * 400)
        self.assertEqual((agent.cfg["context_window"], agent.meta["last_context_tokens"]), (400000, 305))
        config = json.loads((agent.h / "config.json").read_text())
        freehand.write_json(agent.h / "config.json", {**config, "compaction": {
            "enabled": True, "keep_recent_tokens": 0, "threshold_tokens": 1}})
        again = turn.Worker(agent.h)
        again.start()
        self.assertEqual(again.cfg["context_window"], 400000)
        next(self.config.rglob("*.jsonl")).unlink()
        self.answers = [say("the summary"), say("done")]
        again.items.append(again.provider.user([{"type": "input_text", "text": "next"}]))   # heard, but not yet answered
        again.save_transcript()
        self.assertEqual(self.turn(again)[1], "done")
        self.assertEqual(self.flags(-2), ["--no-session-persistence"])
        self.assertEqual((self.asked[-2]["tools"], self.flags()), ([], ["--session-id"]))
        self.assertNotIn("The role.", json.dumps(self.asked[-2]))
        self.assertEqual([self.heard(self.asked[-1]).count(t) for t in ("the summary", "answer answer", "next")], [1, 0, 1])
        self.assertEqual(len(list(self.config.rglob("*.jsonl"))), 1)


if __name__ == "__main__":
    unittest.main()
