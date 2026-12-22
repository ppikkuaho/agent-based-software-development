"""Private Freehand integration. Only the interactive manager owns this state."""
from __future__ import annotations

import json
import os
import subprocess
from contextlib import contextmanager
from typing import TYPE_CHECKING, Iterator

from . import compaction

if TYPE_CHECKING:
    from .agent import Agent


class Manager:
    def __init__(self, bridge: str, instruction: str, bound: bool) -> None:
        self.bridge = bridge
        self.instruction = instruction
        self.bound = bound
        self.accepted: str | None = None

    def reset(self) -> None:
        self.accepted = None

    def snapshot(self, agent: Agent) -> str | None:
        if self.accepted is not None:
            return self.accepted
        result = subprocess.run([self.bridge, "manager-context"], cwd=agent.cfg["workdir"],
                                env={**os.environ, "FREEHAND_SESSION": str(agent.h)},
                                capture_output=True)
        if result.returncode:
            raise ValueError(result.stderr.decode(errors="replace").strip())
        pair = json.loads(result.stdout)
        if pair is None:
            if self.bound:
                raise ValueError("manager association missing")
            return None  # Exploring. Establishment can happen during the next tool call.
        self.bound = True
        return "".join("\n\n" + doc["Path"] + "\n" + doc["Text"]
                       for doc in (pair["Charter"], pair["CurrentWork"]))

    @contextmanager
    def request(self, agent: Agent) -> Iterator[None]:
        from .agent import ModelError

        original = agent.prompt
        try:
            snapshot = self.snapshot(agent)
            prompt = original + "\n\n" + self.instruction + (snapshot or "")
            if snapshot is not None:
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
        finally:
            agent.prompt = original
