"""Offline contract test. Run in the private Freehand environment with GUI2_TEST_BIN set."""
from __future__ import annotations

import json
import os
import shlex
import socket
import subprocess
import tempfile
import unittest
from pathlib import Path
from typing import Any
from unittest.mock import patch

from freehand import session
from freehand.runtime import providers
from freehand.runtime.agent import Agent
from freehand.runtime.gui2 import Manager


class ManagerContext(unittest.TestCase):
    def test_establish_then_retry_fresh_context(self) -> None:
        binary = str(Path(os.environ["GUI2_TEST_BIN"]).resolve(strict=True))
        with tempfile.TemporaryDirectory() as home, patch.dict(os.environ, {
            "HOME": home, "FREEHAND_HOME": str(Path(home) / "freehand"),
        }), patch.object(socket.socket, "connect", side_effect=AssertionError("offline only")):
            workspace = Path(home) / "new project"
            agent = Agent(session.create(Path(home), interactive=True))
            agent.start()
            agent.gui2 = Manager(binary, "fixture", False)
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

            with patch.object(agent, "credentials", return_value=(None, "local")), patch.object(providers, "_post", send):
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


if __name__ == "__main__":
    unittest.main()
