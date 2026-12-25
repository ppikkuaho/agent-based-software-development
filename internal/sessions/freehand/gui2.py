"""Private Freehand integration: the manager's steering, and messages from other agents."""
from __future__ import annotations

import json
import os
import re
import subprocess
import sys
import threading
from contextlib import contextmanager
from pathlib import Path
from typing import TYPE_CHECKING, Any, Iterator

from . import auth, compaction

if TYPE_CHECKING:
    from .agent import Agent, ModelError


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
        self.instruction = self.newest = instruction
        self.bound = bound
        self.front: dict[str, Document] = {}    # the files before the conversation, none in one that began without a project
        self.accepted: dict[str, Document] | None = None
        self.pending: dict[str, Document] = {}
        self.told: list[tuple[str, int, dict[str, str]]] = []   # text, which one with this text, revisions it told of

    def reset(self) -> None:
        """The next request compares the files with the conversation, and adds one that it does not have last."""
        self.accepted = None
        self.pending.clear()
        self.told.clear()

    def compacted(self, agent: Agent) -> None:
        """The next request has a new front with both files as they are then, so no notice of an edit stays."""
        told = {text for text, _, _ in self.told}
        agent.items = [item for item in agent.items if compaction.text(item.get("content")) not in told]
        front(agent).unlink(missing_ok=True)
        self.reset()

    def _call(self, agent: Agent, operation: str, data: bytes | None = None) -> Any:
        return call(self.bridge, agent, operation, data)

    def save(self, agent: Agent, args: dict[str, Any]) -> str:
        key, text = args.get("file"), args.get("replacement")
        if key not in FILES or not isinstance(text, str) or set(args) != {"file", "replacement"}:
            raise ValueError("expected a steering file and its complete replacement text")
        if not self.bound:
            raise ValueError("this conversation has no project yet")
        if self.accepted is None or key in self.pending:
            raise ValueError("save withheld until the next request delivers the document")
        data = json.dumps({"Base": self.accepted[key], "Replacement": text}, ensure_ascii=False).encode()
        result = self._call(agent, "manager-save", data)
        for _, _, revisions in self.told:
            revisions.pop(key, None)        # the answer to this save is newer
        # Never authorize a second call from this response against an unseen
        # version. The next request delivers the answer to this one. known()
        # finds the revision in it, and the front stays as it is.
        if "Proposal" in result:
            self.pending[key] = result["Current"]
            return (f"Conflict: {key} changed. Reconsider the proposal at {result['Proposal']}. This is the file now, "
                    f"{key} revision {result['Current']['Revision']}, and it counts:\n{result['Current']['Text']}")
        self.pending[key] = result
        return (f"Saved {key} revision {result['Revision']}. From now on this text counts, not the one at the beginning "
                "of your context.")

    def known(self, agent: Agent, key: str) -> str | None:
        """The revision of this file that the conversation has last, or else the front."""
        ours = re.compile(rf"(?:Saved|Conflict:|{re.escape(HEADER)}).*\b{key} revision (\w+)")     # in the first line of ours
        for item in reversed(agent.items):
            if item.get("role") != "assistant" and (found := ours.match(said(item))):
                return found[1]
        return self.front[key]["Revision"] if self.front else None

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

    def missing(self, agent: Agent, snapshot: dict[str, Document] | None) -> list[str]:
        """Read or make the front, and return a message with each file that the conversation does not have last."""
        if self.accepted is not None:
            return []
        from .agent import write_json
        words = agent.state_dir / "gui2-instruction.json"     # as this conversation began, whatever build goes on with it
        if front(agent).exists():
            self.front = json.loads(front(agent).read_text(encoding="utf-8"))
        else:
            words.unlink(missing_ok=True)
            self.front = snapshot or {}
            write_json(front(agent), self.front)
        if not words.exists():
            write_json(words, self.newest)
        self.instruction = json.loads(words.read_text(encoding="utf-8"))
        texts = []
        for key, doc in (snapshot or {}).items():
            if (known := self.known(agent, key)) != doc["Revision"]:
                counts = ". It counts, not the earlier text above" if known else ""
                texts.append(f"{HEADER}This is the whole file as it is now, {key} revision {doc['Revision']}{counts}:\n"
                             f"{doc['Path']}\n{doc['Text']}")
        return texts

    def running(self, agent: Agent) -> str:
        """The prompt with the front that this conversation has had so far."""
        self.front, self.instruction = (json.loads(f.read_text(encoding="utf-8")) for f in (
            front(agent), agent.state_dir / "gui2-instruction.json"))
        return self.prompt(agent)

    def prompt(self, agent: Agent) -> str:
        return "\n\n".join([agent.prompt, self.instruction, *(d["Path"] + "\n" + d["Text"] for d in self.front.values())])

    def notice(self, agent: Agent) -> None:
        """Say which steering file somebody else edited, once, before a call that does not bring the files anew."""
        if self.accepted is not None and any(self.known(agent, key) != doc["Revision"]
                                             for key, doc in (self.accepted | self.pending).items()):
            self.reset()                    # Freehand went back to an earlier conversation, without what was known last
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
            texts = self.missing(agent, snapshot)
            prompt = self.prompt(agent)
            if snapshot is not None:
                window = agent.cfg.get("context_window")
                # An unknown window is not a rejection. Keep the provider's
                # normal overflow recovery, always with the complete pair.
                reserve = compaction.settings(agent.cfg)["reserve_tokens"]
                if window and compaction.estimate([prompt, agent.items, texts, agent.tools]) + reserve > window:
                    raise ModelError(400, "context length exceeded: full GUI 2 steering does not fit")
            for text in texts:
                add(agent, text, shown=text.split("\n", 2)[1].rstrip(":"))
            if texts:
                agent.save_transcript()
        except (OSError, ValueError, KeyError, TypeError) as exc:
            raise ModelError(0, f"GUI 2 withheld the request: {exc}") from exc
        # Keep the front out of the prompt file and the transcript.
        agent.prompt = prompt
        try:
            yield
            self.accepted = snapshot
            self.pending.clear()
        finally:
            agent.prompt = original


HEADER = "[Message from GUI 2, not from an agent or the user]\n"


def front(agent: Agent) -> Path:
    """The files before this conversation, for a new process. Missing: not known, so the next request makes it."""
    return agent.state_dir / "gui2-front.json"


def said(item: dict[str, Any]) -> str:
    """The text of a message or of a tool's result, in each of Freehand's formats."""
    content = item.get("output") or item.get("content")
    if isinstance(content, list) and content and content[0].get("type") == "tool_result":
        content = content[0]["content"]
    return compaction.text(content)


def occurrences(agent: Agent, text: str) -> int:
    return sum(compaction.text(item.get("content")) == text for item in agent.items)


def add(agent: Agent, text: str, shown: str | None = None) -> dict[str, Any]:
    """Put a message that nobody typed into the conversation, and show it, or something shorter for it."""
    item = agent.provider.user([{"type": "input_text", "text": text}])
    agent.items.append(item)
    agent.journal("user", text=shown or text, queued=True)
    agent.observe("gui2_input", text=shown or text)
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


def connection(settings: dict[str, Any], name: str) -> dict[str, Any]:
    """The settings as if the login with this name were the active one. No other may take its place unseen."""
    from freehand import connections
    from . import providers

    saved = settings.get("connections")
    found = [i for i, c in saved.items() if isinstance(c, dict) and c.get("name") == name] if isinstance(saved, dict) else []
    if len(found) != 1 or not name:
        raise ValueError(f"There are {len(found)} logins with the name {name!r}." if found else
                         f"GUI 2 has no login with the name {name}.")
    settings = connections.materialize(settings)
    connections.activate(settings, found[0])
    # A gateway always takes its key, whatever is said beside it.
    if settings.get("auth") not in (("api_key",) if settings.get("gateway") else ("chatgpt", "google", "api_key", "none")):
        raise ValueError(f"The login {name} does not say whether it is a sign-in or a key.")
    providers.get(settings.get("provider"))         # says so if it knows no such kind
    # Freehand would take the address of the kind, a company that nobody chose. Only the ChatGPT sign-in belongs to one.
    if settings["auth"] != "chatgpt" and not (settings.get("gateway") or settings).get("api_base"):
        raise ValueError(f"The login {name} does not say to which address it belongs.")
    return settings


SECURITY = ["/usr/bin/security", "find-generic-password", "-a", "gui2", "-w", "-s"]    # and the name; HOME says which keychain
SECURITY_LIMIT_S = 10
keychain: dict[str, str] = {}       # the keys it gave, only here and until this process ends; providers.api_key() looks here last


def ask_keychain(name: str) -> None:
    """Whatever goes wrong is the same: there is no key, and nothing that security says is told to anybody."""
    try:
        done = subprocess.run([*SECURITY, name], stdin=subprocess.DEVNULL, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL,
                              timeout=SECURITY_LIMIT_S)
    except (OSError, subprocess.TimeoutExpired):
        return
    if done.returncode == 0 and (key := done.stdout.decode(errors="replace").strip()):
        keychain[name] = key


def login_problem(cfg: dict[str, Any]) -> str | None:
    """Why this conversation's named login cannot sign a call. Unsigned, the text would reach the maker all the same."""
    from . import providers
    from .agent import plan_signs

    name, mode = cfg.get("connection"), cfg.get("auth")
    if not name or mode == "none":
        return None
    if mode == "api_key":
        env = providers.key_env(cfg, providers.get(cfg.get("provider")))
        if env and not providers.api_key(env):
            ask_keychain(env)
        return None if providers.api_key(env) else (
            f"The login {name} has no saved key, or this Mac's keychain does not give it.")
    there = auth.google_problem() is None if mode == "google" else plan_signs(cfg) and auth.Store().has_login()
    return None if there else f"The login {name} is not signed in."


def refused(problem: object, as_json: bool) -> int:
    """No conversation has begun, and nothing was sent. GUI 2 reads the reason where the first event would be."""
    print(problem, file=sys.stderr)
    if as_json:
        print(json.dumps({"type": "result", "status": "error", "summary": str(problem)}), flush=True)
    return 2


EMPTY = {"insufficient_quota", "quota_exceeded", "usage_limit_reached", "billing_hard_limit_reached"}
# A failure inside a stream has HTTP status 200 and only a code. These say that the request itself was refused, or that
# the claude program did what claude.py does not know, which it would do again.
REFUSED = {"invalid_request_error", "validation_error", "content_policy_violation", "model_not_found",
           "unknown_behavior"}


def unavailable(exc: Exception) -> bool:
    """No allowance, sign-in or service, whatever the conversation says. A later attempt can succeed. This alone decides
    whether receipt() gives the messages back and whether the turn ends as stopped_unanswered."""
    from .agent import ModelError, image_input_error

    if not isinstance(exc, ModelError) or compaction.overflow(exc):
        return isinstance(exc, auth.NeedLogin)
    if exc.status == 200:
        return exc.code not in REFUSED and not image_input_error(exc.body)
    return exc.status in (0, 401, 402, 408, 429) or exc.status >= 500 or exc.code in EMPTY


def unanswered(agent: Agent, exc: ModelError) -> str:
    """Freehand's own text, but it advises to save a refused key in a file, which would then count before the keychain."""
    from urllib.parse import urlparse
    from . import providers

    env = providers.key_env(agent.cfg, agent.provider)
    if exc.status != 401 or agent.meta.get("auth") != "api_key" or env not in keychain or providers.api_key(env) != keychain[env]:
        return agent.failure_text(exc)
    maker = urlparse(str(agent.cfg.get("api_base") or "")).hostname or "the service"
    return f"{maker} refused the key {env} from the keychain. Put the right one there; do not save it with freehand login."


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
