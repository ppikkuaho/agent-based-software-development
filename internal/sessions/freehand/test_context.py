"""Offline contract test. Run in the private Freehand environment with GUI2_TEST_BIN set."""
from __future__ import annotations

import json
import os
import shlex
import socket
import subprocess
import sys
import tempfile
import unittest
from argparse import Namespace
from pathlib import Path
from typing import Any
from unittest.mock import patch

from freehand import cli, hooks, session, ui
from freehand.runtime import providers
from freehand.runtime.agent import Agent
from freehand.runtime.gui2 import Manager


class ManagerContext(unittest.TestCase):
    def test_manager_reconsiders_intervening_edit(self) -> None:
        binary = str(Path(os.environ["GUI2_TEST_BIN"]).resolve(strict=True))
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
                self.assertEqual([any(t["name"] == "save_steering" for t in r["tools"]) for r in requests],
                                 [False, True, True, True])
                results = {i["call_id"]: i["output"] for i in requests[2]["input"] if i["type"] == "function_call_output"}
                self.assertIn("Conflict", results["first"])
                self.assertEqual(Path(results["first"].split("proposal at ")[1]).read_text(), "proposal")
                self.assertIn("withheld", results["blind"])
                self.assertIn("outside edit\r\n", requests[2]["instructions"])
                self.assertEqual(record("CurrentWork").read_bytes(), b"agreed edit\r\n")
                self.assertEqual(record("Charter").read_text(), "updated charter")
                agent.start()
                self.assertEqual(agent.submit("resume")[0], "replied")
                for request in requests[3:]:
                    self.assertEqual(request["instructions"].count("agreed edit\r\n"), 1)
                    self.assertEqual(request["instructions"].count("updated charter"), 1)

    def test_establish_retry_and_picker_return(self) -> None:
        binary = str(Path(os.environ["GUI2_TEST_BIN"]).resolve(strict=True))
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
                seen.append(body["instructions"])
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
                self.assertNotIn("edited while away", seen[3])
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
                    self.assertNotIn("newer revision", seen[-1])
                with patch.object(hooks, "run_event", return_value=None) as events:
                    pwd = app.agent.tool_bash({"command": "pwd"}, 0).splitlines()[0]
                    self.assertTrue(Path(pwd).samefile(home))
                    self.assertEqual([e.kwargs["cwd"] for e in events.call_args_list], [Path(home), Path(home)])


if __name__ == "__main__":
    unittest.main()
