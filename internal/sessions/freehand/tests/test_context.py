"""Offline contract test. Run in the private Freehand environment with GUI2_TEST_BIN set."""
from __future__ import annotations

import contextlib
import json
import os
import queue
import shlex
import socket
import sqlite3
import subprocess
import sys
import tempfile
import threading
import unittest
from argparse import Namespace
from pathlib import Path
from typing import Any
from unittest.mock import Mock, patch

import test_claude
from freehand import cli, hooks, session, ui
from freehand.runtime import compaction, gui2, providers
from freehand.runtime.agent import Agent, Cancelled, StreamFailure
from freehand.runtime.gui2 import Manager


def program() -> str:
    """Our gui2. The check before a merge has only the files of Freehand; trials/uncached.sh runs these tests once a day."""
    path = Path(os.environ["GUI2_TEST_BIN"])
    return str(path.resolve()) if path.exists() else unittest.TestCase().skipTest("this build has no gui2")


class ManagerContext(unittest.TestCase):
    def test_manager_reconsiders_intervening_edit(self) -> None:
        binary = program()
        with tempfile.TemporaryDirectory() as home, patch.dict(os.environ, {
            "HOME": home, "FREEHAND_HOME": str(Path(home) / "freehand"),
        }), patch.object(socket.socket, "connect", side_effect=AssertionError("offline only")):
            workspace = Path(home) / "project"
            agent = Agent(session.create(Path(home), interactive=True, overrides={"mid_turn_steering": "off"}))
            agent.gui2 = Manager(binary, "fixture", False)
            agent.start()
            requests: list[dict[str, Any]] = []

            def record(key: str) -> Path:
                return Path(json.loads(subprocess.check_output([binary, "open", workspace]))["Records"][key])

            def call(ref: str, name: str, **args: str) -> dict[str, Any]:
                return {"type": "function_call", "name": name, "call_id": ref, "arguments": json.dumps(args)}

            def send(_: Any, url: str, headers: Any, body: dict[str, Any], read: Any) -> dict[str, Any]:
                requests.append(body)
                if len(requests) == 1:
                    calls = [call("setup", "bash", command=shlex.join([binary, "establish", str(workspace)]))]
                elif len(requests) == 2:
                    record("CurrentWork").write_bytes(b"outside edit\r\n")
                    calls = [call("first", "save_steering", file="CurrentWork", replacement="proposal"),
                             call("blind", "save_steering", file="CurrentWork", replacement="blind retry")]
                elif len(requests) == 3:
                    self.assertEqual(record("CurrentWork").read_bytes(), b"outside edit\r\n")
                    calls = [call("reconsidered", "save_steering", file="CurrentWork", replacement="agreed edit\r\n"),
                             call("other", "save_steering", file="Charter", replacement="updated charter")]
                else:
                    return {"status": "completed", "output": [{"type": "message", "role": "assistant",
                            "content": [{"type": "output_text", "text": "ok"}]}]}
                return {"status": "completed", "output": calls}

            with patch.object(Agent, "credentials", return_value=(None, "local")), patch.object(providers, "_post", send):
                self.assertEqual(agent.submit("start")[0], "replied")
                self.assertEqual(len(requests), 4)
                results = {i["call_id"]: i["output"] for i in requests[2]["input"] if i["type"] == "function_call_output"}
                self.assertIn("Conflict", results["first"])
                self.assertEqual(Path(results["first"].split("proposal at ")[1].split(". This")[0]).read_text(), "proposal")
                self.assertIn("withheld", results["blind"])
                self.assertTrue(results["first"].endswith("\noutside edit\r\n"))
                self.assertEqual(record("CurrentWork").read_bytes(), b"agreed edit\r\n")
                self.assertEqual(record("Charter").read_text(), "updated charter")
                agent.start()
                self.assertEqual(agent.submit("resume")[0], "replied")
                for request in requests[3:]:
                    self.assertEqual(json.dumps(request["input"]).count("agreed edit"), 1)     # in its own call
                    self.assertEqual(json.dumps(request["input"]).count("updated charter"), 1)

    def test_outside_edit_is_told_once_while_the_conversation_has_it(self) -> None:
        # Told twice, a manager reads for nothing. Told of its own save, it looks for an editor who does not exist.
        # Lost with a conversation that Freehand takes back, it works on with an old direction, and nothing shows it.
        binary = program()
        text = "The charter was edited at 14:05. You have not read the latest version."
        requests: list[dict[str, Any]] = []
        steps: list[Any] = []

        def send(_: Any, url: str, headers: Any, body: dict[str, Any], read: Any) -> dict[str, Any]:
            requests.append(json.loads(json.dumps(body)))
            step = steps.pop(0) if steps else None
            if isinstance(step, Exception):
                raise step
            if step is None:
                return {"status": "completed", "output": [{"type": "message", "role": "assistant",
                        "content": [{"type": "output_text", "text": "ok"}]}]}
            name, args = step
            return {"status": "completed", "output": [{"type": "function_call", "name": name,
                    "call_id": f"c{len(requests)}", "arguments": json.dumps(args)}]}

        with (tempfile.TemporaryDirectory() as home, patch.dict(os.environ, {
                "HOME": home, "FREEHAND_HOME": str(Path(home) / "freehand")}),
              patch.object(socket.socket, "connect", side_effect=AssertionError("offline only")),
              patch.object(Agent, "credentials", return_value=(None, "local")), patch.object(providers, "_post", send)):
            workspace = Path(home) / "project"
            agent = Agent(session.create(Path(home), interactive=True, overrides={
                "mid_turn_steering": "off", "request_max_retries": 0, "stream_max_retries": 0}))
            agent.gui2 = Manager(binary, "fixture", False)
            agent.start()

            def told(*then: Any) -> list[int]:
                """Run one turn and count the notices in each of its requests."""
                steps[:], first = then, len(requests)
                agent.submit("go on")
                return [str(r["input"]).count(text) for r in requests[first:]]

            def edit(content: str) -> tuple[str, dict[str, str]]:
                file = shlex.quote(str(charter))                    # always the same time, as within one minute
                return "bash", {"command": f"printf %s {shlex.quote(content)} > {file}; touch -t 202612241405 {file}"}

            self.assertEqual(told(("bash", {"command": shlex.join([binary, "establish", str(workspace)])})), [0, 0])
            charter = Path(json.loads(subprocess.check_output([binary, "open", workspace]))["Records"]["Charter"])
            before = charter.read_text()
            self.assertEqual(told(edit("one"), edit(before), ("bash", {"command": "true"})), [0, 1, 2, 2])
            self.assertEqual(told(("save_steering", {"file": "Charter", "replacement": "own"})), [2, 2])
            kept = len(agent.items)
            subprocess.run(edit("two")[1]["command"], shell=True, check=True)
            self.assertEqual(told(providers.HTTPStatusError(503, "down")), [3])
            self.assertEqual(told(), [3])
            agent.items = agent.items[:kept]                        # as the terminal does when the user goes back
            agent.save_transcript()
            self.assertEqual(told(), [3])
            # The service refuses a conversation that the manager edited, and Freehand restores the last accepted one.
            path = agent.h / "transcript.json"
            edited = ("bash", {"command": f"printf ' ' >> {shlex.quote(str(path))}; {edit('three')[1]['command']}"})
            self.assertEqual(told(edited, providers.HTTPStatusError(400, "no")), [3, 4, 4])
            # A conflict brings the file itself.
            conflict = ("save_steering", {"file": "Charter", "replacement": "from an old version"})
            self.assertEqual(told(conflict), [4, 4])
            self.assertEqual((charter.read_text(), str(requests[-1]["input"]).count("it counts:\\nthree")), ("three", 1))

    def test_exact_resume_and_compaction(self) -> None:
        binary = program()
        instruction = "offline manager"
        seen: list[str] = []

        def send(_: Any, url: str, headers: Any, body: dict[str, Any], read: Any) -> dict[str, Any]:
            seen.append(body["instructions"])
            return {"status": "completed", "output": [{
                "type": "message", "role": "assistant", "content": [{"type": "output_text", "text": "ok"}],
            }]}

        with (tempfile.TemporaryDirectory() as home, patch.dict(os.environ, {
                "HOME": home, "FREEHAND_HOME": str(Path(home) / "freehand")}),
              patch.object(socket.socket, "connect", side_effect=AssertionError("offline only")),
              patch.object(sys.stdin, "isatty", return_value=True), patch.object(cli, "ask_trust", return_value=False),
              patch.object(session, "credentials_problem", return_value=None),
              patch.object(ui.Interactive, "run", autospec=True, return_value=0) as run,
              patch.object(Agent, "credentials", return_value=(None, "local")), patch.object(providers, "_post", send)):
            workspace = Path(home) / "project"
            overrides = {"mid_turn_steering": "off"}
            original = session.create(Path(home), interactive=True, overrides=overrides)
            agent = Agent(original)
            agent.start()
            self.assertEqual(agent.submit("original idea")[0], "replied")
            with agent._session_lock():
                agent.tool_bash({"command": shlex.join([binary, "establish", str(workspace)])}, 0)
            paths = json.loads(subprocess.check_output([binary, "open", workspace]))["Records"]
            work, charter = Path(paths["CurrentWork"]), Path(paths["Charter"])
            session.create(Path(home), interactive=True, overrides=overrides)
            sessions = set(original.parent.iterdir())
            for name in ("absent", original.name):
                with patch.dict(os.environ, GUI2_BRIDGE=binary, GUI2_INSTRUCTION=instruction):
                    status = cli.run_interactive(workspace, Namespace(resume=name, cont=False), overrides)
                self.assertEqual(status, 0 if name == original.name else 1)
                self.assertEqual(set(original.parent.iterdir()), sessions)
            run.assert_called_once()
            app = run.call_args.args[0]
            self.assertEqual((app.dir, app.cwd), (original, Path(home)))
            self.assertIn("original idea", str(app.agent.items))
            agent = app.agent

            def check_pair() -> None:
                for text in (instruction, charter.read_text(), work.read_text()):
                    self.assertEqual(seen[-1].count(text), 1)
                self.assertNotIn(instruction, str(agent.items))     # nor before the summary, where other roles have it

            work.write_text("updated while closed")
            self.assertEqual(agent.submit("continue")[0], "replied")
            check_pair()
            for enabled in (True, False):
                # Trigger each stock path on synthetic history. This does not
                # measure the model's actual available context.
                agent.cfg["compaction"] = {"enabled": enabled, "keep_recent_tokens": 0}
                agent.cfg["context_window"] = 1_000_000
                self.assertEqual(agent.submit("history " + agent.prompt)[0], "replied")
                prior = len(seen)
                charter.write_text(f"new direction before compaction {enabled}")
                if enabled:
                    agent.cfg["compaction"]["threshold_tokens"] = 1
                else:
                    reserve = compaction.settings(agent.cfg)["reserve_tokens"]
                    agent.cfg["context_window"] = reserve + compaction.context_tokens(agent) - 1
                self.assertEqual(agent.submit("after reset")[0], "replied")
                self.assertGreater(len(seen), prior + 1)
                self.assertNotIn(instruction, seen[prior])  # summary, not work
                check_pair()

    def test_establish_retry_and_picker_return(self) -> None:
        binary = program()
        with tempfile.TemporaryDirectory() as home, patch.dict(os.environ, {
            "HOME": home, "FREEHAND_HOME": str(Path(home) / "freehand"),
        }), patch.object(socket.socket, "connect", side_effect=AssertionError("offline only")):
            workspace = Path(home) / "new project"
            instruction = "fixture-manager-instruction"
            overrides = {"mid_turn_steering": "off"}
            with (patch.dict(os.environ, GUI2_BRIDGE=binary, GUI2_INSTRUCTION=instruction),
                  patch.object(sys.stdin, "isatty", return_value=True),
                  patch.object(cli, "ask_trust", return_value=False),
                  patch.object(session, "credentials_problem", return_value=None),
                  patch.object(ui.Interactive, "run", autospec=True, return_value=0) as run):
                self.assertEqual(cli.run_interactive(Path(home), Namespace(resume=None, cont=False), overrides), 0)
                app = run.call_args.args[0]
            agent = app.agent
            seen: list[str] = []

            def send(_: Any, url: str, headers: Any, body: dict[str, Any], read: Any) -> dict[str, Any]:
                seen.append(body["instructions"] + "".join(gui2.said(i) for i in body["input"]))
                if len(seen) == 1:
                    command = shlex.join([binary, "establish", str(workspace)])
                    return {"status": "completed", "output": [{
                        "type": "function_call", "name": "bash", "call_id": "setup",
                        "arguments": json.dumps({"command": command, "description": "Establish project"}),
                    }]}
                if len(seen) == 3:
                    work.write_bytes(b"newer revision\r\n")
                    raise providers.HTTPStatusError(503, "retry", retry_after=0)
                return {"status": "completed", "output": [{
                    "type": "message", "role": "assistant", "content": [{"type": "output_text", "text": "ok"}],
                }]}

            with patch.object(Agent, "credentials", return_value=(None, "local")), patch.object(providers, "_post", send):
                self.assertEqual(agent.submit("start")[0], "replied")
                paths = json.loads(subprocess.check_output([binary, "open", workspace]))["Records"]
                work, charter = Path(paths["CurrentWork"]), Path(paths["Charter"])
                self.assertIn(work.read_text(), seen[1])
                work.write_text("edited while away")
                agent.start()  # Fresh runtime state, same conversation.
                self.assertEqual(agent.submit("continue")[0], "replied")
                self.assertIn("edited while away", seen[2])
                self.assertGreater(seen[3].index("newer revision"), seen[3].index("edited while away"))
                self.assertEqual(seen[3].count("newer revision\r\n"), 1)
                for request in seen[1:]:
                    self.assertEqual(request.count(charter.read_text()), 1)

                # Ctrl+A shows sessions in other folders. Only the inactive one is offered.
                other = Agent(session.create(workspace, interactive=True, overrides=overrides))
                other.start()
                self.assertEqual(other.submit("unrelated")[0], "replied")
                with (patch.object(app, "select", side_effect=[("all", None), 0] * 2),
                      patch.object(app, "start_over")):
                    app.resume()
                    self.assertEqual((app.dir, app.cwd), (other.h, workspace))
                    self.assertEqual(app.agent.submit("continue here")[0], "replied")
                    self.assertNotIn("save_steering", [t["name"] for t in app.agent.tools])
                    for text in (instruction, charter.read_text(), "newer revision"):
                        self.assertNotIn(text, seen[-1])
                    work.write_text("changed during picker switch")
                    app.resume()
                    self.assertEqual((app.dir, app.cwd), (agent.h, Path(home)))
                    self.assertEqual(app.agent.submit("back to work")[0], "replied")
                    for text in (instruction, charter.read_text(), work.read_text()):
                        self.assertEqual(seen[-1].count(text), 1)
                    self.assertGreater(seen[-1].index(work.read_text()), seen[-1].index("newer revision"))
                with patch.object(hooks, "run_event", return_value=None) as events:
                    pwd = app.agent.tool_bash({"command": "pwd"}, 0).splitlines()[0]
                    self.assertTrue(Path(pwd).samefile(home))
                    self.assertEqual([e.kwargs["cwd"] for e in events.call_args_list], [Path(home), Path(home)])

    def test_pause_reaches_a_running_turn_and_wakes_no_window(self) -> None:
        # Both ask the same bridge. With the wrong question either nobody at work can be reached, or a pause wakes
        # the manager. The Go tests know the two answers, but not who asks for which.
        binary = program()
        seen: list[str] = []

        def send(_: Any, url: str, headers: Any, body: dict[str, Any], read: Any) -> dict[str, Any]:
            seen.append(json.dumps(body))
            if len(seen) == 1:              # it arrives while the turn runs
                message("during the turn")
                return {"status": "completed", "output": [{"type": "function_call", "name": "bash", "call_id": "c",
                                                           "arguments": json.dumps({"command": "true"})}]}
            return {"status": "completed", "output": [{
                "type": "message", "role": "assistant", "content": [{"type": "output_text", "text": "ok"}]}]}

        with (tempfile.TemporaryDirectory() as home, patch.dict(os.environ, {
                "HOME": home, "FREEHAND_HOME": str(Path(home) / "freehand"), "GUI2_BRIDGE": binary}),
              patch.object(session, "credentials_problem", return_value=None),
              patch.object(Agent, "credentials", return_value=(None, "local")), patch.object(providers, "_post", send)):
            directory = session.create(Path(home), interactive=True, overrides={"mid_turn_steering": "off"})
            agent = Agent(directory)
            agent.gui2 = manager = Manager(binary, "", False)
            agent.start()
            with agent._session_lock():
                gui2.call(binary, agent, "session-input", b"[]")
                agent.tool_bash({"command": shlex.join([binary, "establish", str(Path(home) / "project")])}, 0)
                agent.tool_bash({"command": shlex.join([binary, "message", "sent"])}, 0)    # makes the records
            database, = Path(home).rglob("work.sqlite")

            def sql(statement: str, *args: Any) -> list[Any]:
                with contextlib.closing(sqlite3.connect(database, timeout=10)) as db, db:
                    return db.execute(statement, args).fetchall()

            def message(text: str) -> None:
                sql("INSERT INTO messages(sender_home,sender,sender_role,recipient_home,recipient,body,sent) "
                    "VALUES('h','w','T/1',?,?,?,'2026-01-01T00:00:00Z')", str(directory.resolve().parents[1]), directory.name, text)

            sql("UPDATE project_control SET paused=1")
            self.assertEqual(agent.submit("work")[0], "replied")
            self.assertEqual((seen[0].count("during the turn"), seen[1].count("during the turn")), (0, 1))
            self.assertEqual(sql("SELECT count(*) FROM messages WHERE accepted IS NULL"), [(0,)])

            message("after the turn")
            turns: queue.Queue[str] = queue.Queue()
            app = Mock(gui2=(directory, manager), agent=agent, busy=False, queue_lock=threading.RLock(),
                       start_turn=turns.put)
            asked = threading.Semaphore(0)
            original = Manager._call

            def call(*args: Any) -> Any:
                try:
                    return original(*args)
                finally:
                    asked.release()

            with patch.object(Manager, "_call", call):
                gui2.listen(app)            # a bound manager looks at once
                self.assertTrue(asked.acquire(timeout=20))
                with app.queue_lock:        # that look is over
                    self.assertTrue(turns.empty())
                sql("UPDATE project_control SET paused=0")
                with open(directory / ".state" / "gui2-input", "wb", buffering=0) as pipe:
                    pipe.write(b"\n")
                text = turns.get(timeout=20)
            self.assertIn("after the turn", text)
            self.assertEqual(agent.submit(text)[0], "replied")
            self.assertEqual(seen[-1].count("after the turn"), 1)

    def test_commands_keep_the_path_of_gui2(self) -> None:
        # Freehand starts login shells, and a profile puts its own folders first. An agent would then silently use
        # another gui2 or dev than the one it works for, and production would record that path for everything later.
        with tempfile.TemporaryDirectory() as home:
            given = f"{home}/build:/opt/homebrew/bin:/usr/bin:/bin"
            (Path(home) / ".bash_profile").write_text('PATH="/elsewhere:$PATH"\n')
            with patch.dict(os.environ, {"HOME": home, "FREEHAND_HOME": str(Path(home) / "freehand"), "PATH": given}):
                for bridge, manager, path in (("fixture", None, given), ("", Manager("fixture", "", False), given),
                                              ("", None, "/elsewhere:")):
                    os.environ["GUI2_BRIDGE"] = bridge
                    agent = Agent(session.create(Path(home), interactive=False, overrides={}))
                    agent.gui2 = manager
                    agent.start()
                    self.assertTrue(agent.tool_bash({"command": 'echo "$PATH"'}, 0).startswith(path))

    def test_message_stays_pending_only_while_nobody_is_answered(self) -> None:
        # Freehand's error codes decide this. A mistake shows nowhere: work stands still for good after an outage,
        # or a conversation that the service refuses, or that the user stopped, is sent again every minute.
        text = "[Agent message from manager m · message 7]\nhello"
        answer = {"status": "completed", "output": [{
            "type": "message", "role": "assistant", "content": [{"type": "output_text", "text": "ok"}]}]}

        def error(code: str) -> str:
            return json.dumps({"error": {"code": code, "message": "x"}})

        for where, failure, received in (
                ("_send_once", providers.HTTPStatusError(429, error("subscription_sharing_usage_limit_exceeded")), False),
                ("_send_once", StreamFailure("server_error", error("server_error")), False),
                ("_send_once", providers.HTTPStatusError(503, "down"), False),
                ("_send_once", providers.HTTPStatusError(500, error("context_length_exceeded")), True),
                ("_send_once", providers.HTTPStatusError(400, error("invalid_request_error")), True),
                ("_send_once", StreamFailure("invalid_request_error", error("invalid_request_error")), True),
                ("_send_once", Cancelled(), True), ("compact_context", Cancelled(), True)):
            pending = [{"ID": 7, "Text": text}]

            def call(bridge: str, agent: Agent, operation: str, data: bytes) -> list[dict[str, Any]]:
                if operation == "session-return":
                    pending[:] = [{"ID": i, "Text": text} for i in json.loads(data)]
                else:
                    pending[:] = [m for m in pending if m["ID"] not in json.loads(data)]
                return list(pending)

            with (self.subTest(where=where, failure=repr(failure)), tempfile.TemporaryDirectory() as home,
                  patch.dict(os.environ, {"HOME": home, "FREEHAND_HOME": str(Path(home) / "freehand"),
                                          "GUI2_BRIDGE": "fixture"}),
                  patch.object(gui2, "call", call), patch.object(Agent, "credentials", return_value=(None, "local")),
                  patch.object(providers, "_post", return_value=answer)):
                agent = Agent(session.create(Path(home), interactive=False, overrides={
                    "request_max_retries": 0, "stream_max_retries": 0}))
                agent.start()
                with patch.object(Agent, where, side_effect=failure), contextlib.suppress(Cancelled):
                    self.assertNotEqual(agent.submit(text)[0], "replied")
                self.assertEqual(pending == [], received)
                self.assertEqual(agent.submit(text)[0], "replied")
                self.assertEqual((pending, str(agent.items).count("hello")), ([], 1))
                if where != "_send_once":
                    continue
                # The same after a first answer: nobody else would tell this agent to go on.
                agent = Agent(session.create(Path(home), interactive=False, overrides={
                    "request_max_retries": 0, "stream_max_retries": 0}))
                agent.start()
                pending[:] = [{"ID": 7, "Text": text}]
                command = {"status": "completed", "output": [{"type": "function_call", "name": "bash", "call_id": "c",
                                                              "arguments": json.dumps({"command": "true"})}]}
                with patch.object(Agent, where, side_effect=[command, failure]), contextlib.suppress(Cancelled):
                    self.assertNotEqual(agent.submit(text)[0], "replied")
                self.assertEqual(pending == [], received)
                self.assertEqual(agent.submit(text)[0], "replied")
                self.assertEqual((pending, str(agent.items).count("hello")), ([], 1))


class Front(unittest.TestCase):
    """The manager through claude.py and the scripted Claude, which itself refuses a call with another front."""
    setUp, agent = test_claude.ClaudeProgram.setUp, test_claude.ClaudeProgram.agent

    def test_steering_changes_only_the_end_of_the_conversation(self) -> None:
        # Protects the cache: a changed beginning is read anew with everything after it, and nothing shows it but the
        # used up allowance. And it protects that the manager still works on the current files, whatever brought them.
        binary = program()
        workspace, agent = self.dir / "project", self.agent(interactive=True)
        agent.gui2 = Manager(binary, "fixture", False)
        agent.start()
        files: dict[str, Path] = {}
        versions = iter(range(1, 100))

        def text(key: str) -> str:
            return f"{key} version {next(versions)}\n" + "x" * 12_000

        def save(key: str) -> dict[str, Any]:
            step = test_claude.call("")
            step["content"][0].update(name="mcp__freehand__save_steering", input={"file": key, "replacement": text(key)})
            return step

        def outside(key: str) -> dict[str, Any]:
            (self.dir / "edited").write_text(text(key))
            return test_claude.call(shlex.join(["cp", str(self.dir / "edited"), str(files[key])]))

        def step(name: str, *answers: Any, front: bool = True, before: list[Any] | None = None, unread: str = "") -> str:
            """One turn. Returns what it added to the conversation."""
            kept, asked = json.loads(json.dumps(agent.items if before is None else before)), len(self.asked)
            self.answers = [*answers]
            with self.subTest(name):
                self.assertEqual(agent.submit(name), ("replied", "ok"))
                if front:
                    self.assertEqual(agent.items[:len(kept)], kept)
                    for body in self.asked[asked:]:
                        self.assertEqual((body["system"], body["tools"]), (self.asked[asked - 1]["system"], self.asked[asked - 1]["tools"]))
                everything = self.asked[-1]["system"] + json.dumps(self.asked[-1]["messages"])
                for key, file in files.items():
                    current = file.read_text().split("\n")[0]
                    last = everything.rfind(f"{key} version ")
                    self.assertEqual(everything[last:].startswith(current + ("\n" if last < len(self.asked[-1]["system"]) else "\\n")),
                                     key != unread, f"{key}: {current}, and last {everything[last:last + 40]}")
            return json.dumps(agent.items[len(kept):] if front else agent.items)

        def compact(name: str, room: int) -> None:
            """This much room is left without the front, which Freehand does not count. With none, the manager writes the
            summary, with the front that it has: the scripted Claude refuses another. Otherwise it is too late for that."""
            agent.cfg["compaction"] = {"enabled": False, "keep_recent_tokens": 10}
            agent.meta.pop("compaction_usage")                      # the scripted Claude's figures have nothing to do with the size
            agent.cfg["context_window"] = compaction.settings(agent.cfg)["reserve_tokens"] + compaction.context_tokens(agent) + room
            asked = len(self.asked)
            after = step(name, test_claude.say("## Goal\nthe summary"), front=False)
            agent.cfg["context_window"] = 1_000_000
            self.assertEqual((len(self.asked) - asked, self.asked[asked]["tools"]), (2, self.asked[asked - 1]["tools"] if room < 0 else []))
            self.assertNotIn("edited at", after)
            for file in files.values():
                self.assertEqual(self.asked[-1]["system"].count(file.read_text()), 1)

        agent.submit("an idea " * 10_000)
        establish = step("establish", test_claude.call(shlex.join([binary, "establish", str(workspace)])))
        self.assertEqual((establish.count("as it is now, Charter"), establish.count("as it is now, CurrentWork")), (1, 1))
        self.assertNotIn("earlier text above", establish)
        files |= {k: Path(v) for k, v in json.loads(subprocess.check_output([binary, "open", workspace]))["Records"].items()
                  if k in gui2.FILES}
        files["Charter"].write_text(text("Charter"))
        files["CurrentWork"].write_text(text("CurrentWork"))
        compact("a compaction", -1)
        self.assertIn("beginning of your context", step("two saves", save("Charter"), save("CurrentWork"), save("CurrentWork")))
        self.assertIn("edited at", step("an edit during work", outside("Charter"), unread="Charter"))
        self.assertIn("it counts:", step("a conflict", save("Charter")))
        self.assertIn("Saved Charter", step("a save after it", save("Charter")))

        files["CurrentWork"].write_text(text("CurrentWork"))
        agent.gui2.reset()                                          # as listen() does for a message and for a return
        self.assertEqual(step("a wake").count("not the earlier text above"), 1)
        self.assertNotIn("as it is now", step("nothing new"))
        agent.gui2.reset()
        self.assertNotIn("as it is now", step("a return"))

        kept = len(agent.items)
        step("a save to go back from", save("Charter"))
        agent.items = agent.items[:kept]                            # as the terminal does when the person goes back
        agent.save_transcript()
        (self.dir / "anew").write_text("the person went back")
        self.assertEqual(step("another way").count("as it is now, Charter"), 1)
        (self.dir / "anew").unlink()

        def process(instruction: str = "fixture") -> Agent:
            again = Agent(agent.h)
            again.log_to_stderr = False
            again.gui2 = Manager(binary, instruction, True)
            again.start()
            return again
        agent = process()
        self.assertNotIn("as it is now", step("a new process"))
        files["Charter"].write_text(text("Charter"))
        agent = process()
        self.assertEqual(step("a new process after an edit").count("as it is now, Charter"), 1)

        # Another build with other words for the manager, before and after a compaction.
        agent = process("new words")
        step("a new process with new words")
        self.assertNotIn("new words", self.asked[-1]["system"])
        # A conversation from before the instruction was kept: the build that first meets it gives its words, once.
        (agent.state_dir / "gui2-instruction.json").unlink()
        agent = process("words of the first")
        (self.dir / "anew").write_text("the instruction was not kept")
        step("no instruction kept", front=False)
        (self.dir / "anew").unlink()
        self.assertEqual([self.asked[-1]["system"].count(w) for w in ("words of the first", "fixture")], [1, 0])
        agent = process("new words")
        step("the next build after it")

        # The usual compaction: only the finished request, with the front, does not fit. An edit came just before it.
        step("history " * 20_000)
        files["Charter"].write_text(text("Charter"))
        compact("another compaction", 500)
        self.assertEqual([self.asked[-1]["system"].count(w) for w in ("new words", "words of the first")], [1, 0])
        agent = process("new words")
        step("after it", save("Charter"))


if __name__ == "__main__":
    unittest.main()
