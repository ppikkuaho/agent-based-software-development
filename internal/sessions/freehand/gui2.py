"""Private Freehand integration: the manager's steering, and messages from other agents."""
from __future__ import annotations

import json
import os
import subprocess
import threading
from contextlib import contextmanager
from pathlib import Path
from typing import TYPE_CHECKING, Any, Iterator

from . import auth, compaction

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


def call(bridge: str, agent: Agent, operation: str, data: bytes | None = None) -> Any:
    result = subprocess.run([bridge, operation], cwd=agent.cfg["workdir"],
                            env={**os.environ, "FREEHAND_SESSION": str(agent.h)},
                            input=data, capture_output=True)
    if result.returncode:
        raise ValueError(result.stderr.decode(errors="replace").strip())
    return json.loads(result.stdout)


class Manager:
    def __init__(self, bridge: str, instruction: str, bound: bool) -> None:
        self.bridge = bridge
        self.instruction = instruction
        self.bound = bound
        self.accepted: dict[str, Document] | None = None
        self.pending: dict[str, Document] = {}
        self.told: list[tuple[str, int, dict[str, str]]] = []   # text, which one with this text, revisions it told of

    def reset(self) -> None:
        self.accepted = None
        self.pending.clear()
        self.told.clear()

    def _call(self, agent: Agent, operation: str, data: bytes | None = None) -> Any:
        return call(self.bridge, agent, operation, data)

    def save(self, agent: Agent, args: dict[str, Any]) -> str:
        key, text = args.get("file"), args.get("replacement")
        if key not in FILES or not isinstance(text, str) or set(args) != {"file", "replacement"}:
            raise ValueError("expected a steering file and its complete replacement text")
        if self.accepted is None or key in self.pending:
            raise ValueError("save withheld until the next request delivers the document")
        data = json.dumps({"Base": self.accepted[key], "Replacement": text}, ensure_ascii=False).encode()
        result = self._call(agent, "manager-save", data)
        for _, _, revisions in self.told:
            revisions.pop(key, None)        # the next request brings the file itself, which is newer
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

    def notice(self, agent: Agent) -> None:
        """Say which steering file somebody else edited, once, before a call that does not bring the files anew."""
        if self.accepted is None:
            return
        # Told only while the conversation has it: Freehand can go back to an earlier one. Two edits can have the same
        # words, so the text alone does not say which of them is there.
        self.told = [t for t in self.told if occurrences(agent, t[0]) >= t[1]]
        known = {key: doc["Revision"] for key, doc in (self.accepted | self.pending).items()}
        for _, _, revisions in self.told:
            known |= revisions
        try:
            answer = self._call(agent, "manager-notice", json.dumps(known).encode())
        except (OSError, ValueError) as exc:
            agent.log(f"steering files not compared, tried again before the next model call: {exc}")
            return
        if text := answer["Text"]:
            add(agent, text)
            agent.save_transcript()
            self.told.append((text, occurrences(agent, text), {e["File"]: e["Revision"] for e in answer["Edits"]}))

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


def occurrences(agent: Agent, text: str) -> int:
    return sum(compaction.text(item.get("content")) == text for item in agent.items)


def add(agent: Agent, text: str) -> dict[str, Any]:
    """Put a message that nobody typed into the conversation, and show it."""
    item = agent.provider.user([{"type": "input_text", "text": text}])
    agent.items.append(item)
    agent.journal("user", text=text, queued=True)
    agent.observe("gui2_input", text=text)
    return item


def saved(agent: Agent, text: str) -> bool:
    """Whether this conversation already has this message. Its reference makes the text unique."""
    return text.startswith(("[Agent message from ", "[Message from GUI 2, ")) and any(
        compaction.text(item.get("content")).endswith(text) for item in agent.items)


def session_input(agent: Agent, ids: list[int], operation: str = "session-input") -> list[dict[str, Any]]:
    """Acknowledge these messages, or give them back with session-return, and return those pending then."""
    bridge = agent.gui2.bridge if agent.gui2 is not None else os.environ.get("GUI2_BRIDGE")
    return call(bridge, agent, operation, json.dumps(ids).encode()) if bridge else []


def intake(agent: Agent, rollback: tuple[list[dict[str, Any]], bool] | None) -> list[int]:
    """Take agent messages where Freehand takes queued typing. They stay pending until receipt()."""
    try:
        pending = session_input(agent, [])
        for message in pending:
            if saved(agent, message["Text"]):
                continue
            item = add(agent, message["Text"])
            if rollback is not None:
                rollback[0].append(item)
        if pending:
            agent.save_transcript()
        return [m["ID"] for m in pending]
    except (OSError, ValueError) as exc:
        agent.log(f"agent messages not available, still pending: {exc}")   # the current work goes on
        return []


EMPTY = {"insufficient_quota", "quota_exceeded", "usage_limit_reached", "billing_hard_limit_reached"}
# A failure inside a stream has HTTP status 200 and only a code. These say that the request itself was refused, or that
# the claude program did what claude.py does not know, which it would do again.
REFUSED = {"invalid_request_error", "validation_error", "content_policy_violation", "model_not_found",
           "unknown_behavior"}


def unavailable(exc: Exception) -> bool:
    """No allowance, sign-in or service, whatever the conversation says. A later attempt can succeed."""
    from .agent import ModelError, image_input_error

    if not isinstance(exc, ModelError) or compaction.overflow(exc):
        return isinstance(exc, auth.NeedLogin)
    if exc.status == 200:
        return exc.code not in REFUSED and not image_input_error(exc.body)
    return exc.status in (0, 401, 402, 408, 429) or exc.status >= 500 or exc.code in EMPTY


@contextmanager
def receipt(agent: Agent, taken: list[int], turn: list[int]) -> Iterator[None]:
    """Acknowledge messages once the model was asked with them, but not if it could answer nobody. Then this turn ends
    before its work is done, and it also gives back what it took earlier: nothing else would give the agent another."""
    try:
        yield
    except Exception as exc:
        if unavailable(exc):
            taken = []
            acknowledge(agent, turn, "session-return")
        raise
    finally:
        acknowledge(agent, taken)
        turn += taken


def acknowledge(agent: Agent, taken: list[int] | None = None, operation: str = "session-input") -> None:
    """Say that these messages are received. A turn that the user stopped has received all that it saved."""
    try:
        if taken is None:
            taken = [m["ID"] for m in session_input(agent, []) if saved(agent, m["Text"])]
        if taken:
            session_input(agent, taken, operation)
    except (OSError, ValueError) as exc:
        agent.log(f"agent messages not acknowledged, still pending: {exc}")


def listen(app: Any) -> None:
    """Let agents reach this conversation between turns. A running turn takes its own input."""
    from freehand import session

    directory, manager = app.gui2
    server, pane = os.environ.pop("GUI2_TMUX", None), os.environ.pop("TMUX_PANE", "")
    os.environ.pop("TMUX", None)                     # this terminal is not the agent's to use
    if server:
        # The next `gui2 resume` finds this terminal by the conversation it shows.
        subprocess.run(["tmux", "-S", server, "rename-session", "-t", pane, directory.name], check=True)
    pipe = directory / ".state" / "gui2-input"
    if not pipe.is_fifo():
        os.mkfifo(pipe, 0o600)
    fd = os.open(pipe, os.O_RDWR | os.O_NOFOLLOW)

    ended = False

    def end() -> None:
        """For another build. Runs where the keys are handled, so nobody can type or send between look and exit."""
        nonlocal ended
        screen = app.prompt.app                      # not running while a question is open or a command is handled
        with app.queue_lock:
            if (screen.is_running and not screen.future.done() and not screen._running_in_terminal    # an open editor
                    and not app.busy and not app.prompt.buffer.text and app.agent.gui2 is manager):
                ended = True
                screen.exit(exception=EOFError())

    def look(returned: bool) -> threading.Thread | None:
        with app.queue_lock:
            if ended:                                # the next Freehand takes what is pending
                return None
            if app.busy:
                return app.worker
            if app.agent.gui2 is not manager:        # the person has another conversation open here
                return None
            if returned:
                manager.reset()                      # a returning person's manager reads the current files
            if session.credentials_problem(app.agent.cfg):
                return None
            with session.locked(directory):          # held with the queue lock, so typing cannot start a turn now
                pending = manager._call(app.agent, "session-wake", b"[]")    # none during a pause
            if pending:
                manager.reset()                      # and so does a fresh wake
                app.renderer.user(pending[0]["Text"])
                app.start_turn(pending[0]["Text"])
            return None

    def watch() -> None:
        while signal := os.read(fd, 64):
            try:
                # Not if something came after it: it waited for a turn to end, and the person is back in this window.
                if signal.endswith(b"e") and (loop := app.prompt.app.loop):
                    loop.call_soon_threadsafe(end)
                while worker := look(b"r" in signal):
                    worker.join()
            except (OSError, RuntimeError, ValueError) as exc:
                app.agent.log(f"agent messages not available, still pending: {exc}")

    threading.Thread(target=watch, name="gui2-input", daemon=True).start()
    if manager.bound:
        os.write(fd, b"\n")                          # what arrived while nobody was listening
