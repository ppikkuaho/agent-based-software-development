"""Private Freehand integration. Only the interactive manager owns this state."""
from __future__ import annotations

import json
import os
import subprocess
from contextlib import contextmanager
from pathlib import Path
from typing import TYPE_CHECKING, Any, Iterator

from . import compaction

if TYPE_CHECKING:
    from .agent import Agent


def resume_cwd(directory: Path, expected_id: str) -> Path:
    """Validate the locked original session before Freehand can create any missing state."""
    from freehand import session

    info = session.info(directory)
    if (directory.is_symlink() or info.get("id") != expected_id or not info.get("interactive")
            or not all((directory / f).is_file() for f in ("config.json", "prompt.md", "transcript.json"))):
        raise ValueError("missing or mismatched manager session")
    cwd = Path(info["cwd"])
    if not cwd.is_absolute() or not cwd.is_dir():
        raise ValueError("missing original working directory")
    return cwd


Document = dict[str, str]
FILES = ("Charter", "CurrentWork")
SAVE = {
    "type": "function", "name": "save_steering",
    "description": "Save the complete project charter or current work Markdown against the version in context. "
                   "On conflict the intervening edit survives and the proposal is kept separately for reconsideration.",
    "parameters": {"type": "object", "additionalProperties": False,
                   "properties": {"file": {"type": "string", "enum": list(FILES)},
                                  "replacement": {"type": "string"}},
                   "required": ["file", "replacement"]},
}


class Manager:
    def __init__(self, bridge: str, instruction: str, bound: bool) -> None:
        self.bridge = bridge
        self.instruction = instruction
        self.bound = bound
        self.accepted: dict[str, Document] | None = None
        self.pending: dict[str, Document] = {}

    def reset(self) -> None:
        self.accepted = None
        self.pending.clear()

    def _call(self, agent: Agent, operation: str, data: bytes | None = None) -> Any:
        result = subprocess.run([self.bridge, operation], cwd=agent.cfg["workdir"],
                                env={**os.environ, "FREEHAND_SESSION": str(agent.h)},
                                input=data, capture_output=True)
        if result.returncode:
            raise ValueError(result.stderr.decode(errors="replace").strip())
        return json.loads(result.stdout)

    def save(self, agent: Agent, args: dict[str, Any]) -> str:
        key, text = args.get("file"), args.get("replacement")
        if key not in FILES or not isinstance(text, str) or set(args) != {"file", "replacement"}:
            raise ValueError("expected a steering file and its complete replacement text")
        if self.accepted is None or key in self.pending:
            raise ValueError("save withheld until the next request delivers the document")
        data = json.dumps({"Base": self.accepted[key], "Replacement": text}, ensure_ascii=False).encode()
        result = self._call(agent, "manager-save", data)
        # Never authorize a second call from this response against an unseen
        # version. Present the exact save result in the next work request.
        if "Proposal" in result:
            self.pending[key] = result["Current"]
            return f"Conflict: {key} changed. Reconsider the proposal at {result['Proposal']}"
        self.pending[key] = result
        return f"Saved {key} revision {result['Revision']}"

    def snapshot(self, agent: Agent) -> dict[str, Document] | None:
        if self.accepted is not None:
            return self.accepted | self.pending
        pair = self._call(agent, "manager-context")
        if pair is None:
            if self.bound:
                raise ValueError("manager association missing")
            return None  # Exploring. Establishment can happen during the next tool call.
        self.bound = True
        return pair

    @contextmanager
    def request(self, agent: Agent) -> Iterator[None]:
        from .agent import ModelError

        original = agent.prompt
        try:
            snapshot = self.snapshot(agent)
            prompt = original + "\n\n" + self.instruction
            if snapshot is not None:
                for key in FILES:
                    doc = snapshot[key]
                    prompt += "\n\n" + doc["Path"] + "\n" + doc["Text"]
                window = agent.cfg.get("context_window")
                # An unknown window is not a rejection. Keep the provider's
                # normal overflow recovery, always with the complete pair.
                reserve = compaction.settings(agent.cfg)["reserve_tokens"]
                if window and compaction.estimate([prompt, agent.items, agent.tools]) + reserve > window:
                    raise ModelError(400, "context length exceeded: full GUI 2 steering does not fit")
        except (OSError, ValueError, KeyError, TypeError) as exc:
            raise ModelError(0, f"GUI 2 withheld the request: {exc}") from exc
        # Keep the accepted context in this Agent, never in the prompt file or
        # transcript. A rejected send leaves no duplicate on the next attempt.
        agent.prompt = prompt
        try:
            yield
            self.accepted = snapshot
            self.pending.clear()
        finally:
            agent.prompt = original
