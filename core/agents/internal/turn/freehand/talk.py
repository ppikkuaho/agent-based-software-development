"""The person's window on a conversation: Freehand's own, around the same worker and inbox as a turn.
It and the turns are different processes. Only the one that holds Freehand's lock changes the conversation."""
import contextlib
import fcntl
import json
import os
import subprocess
import sys
import threading
import time
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import turn  # noqa: E402
from freehand import session, ui  # noqa: E402
from freehand.runtime import agent as freehand, auth  # noqa: E402

GO_ON = "(goes on without a new word)"
PLAN = "Claude plan"


class Window(turn.Worker):
    mine = False                                        # whether this process holds the lock

    @contextlib.contextmanager
    def _session_lock(self):
        with super()._session_lock():
            self.mine = True
            try:
                yield
            finally:
                self.mine = False

    def give_way(self):
        pass

    def repair_tool_pairs(self):
        """Not when the window opens beside a turn: its command still runs, and its result comes."""
        return super().repair_tool_pairs() if self.mine else 0

    def sync(self):
        changed = super().sync()
        if self.mine:
            self.load_config()                          # each turn beside the window writes it, see shorten.setting()
            self.provider.apply_window(self)
            self.repair_tool_pairs()
            if not self.items and (self.h / "front").exists():      # it comes before the person's first word
                text = session.context_block(Path.cwd(), project=False) + self.front()
                self.items.append(self.provider.user([{"type": "input_text", "text": text}]))
                self.journal("user", text=text, queued=True)
        if changed:
            self.redraw()
        return changed

    def take_pending(self, limit=None):
        typed = freehand.Agent.take_pending(self, limit)
        both = super().take_pending() + typed
        self.added = len(both)
        return both

    def take_inbox(self):
        """What the person typed and Freehand has not sent. The words of other agents must never come back as theirs."""
        return [text for text, _ in freehand.Agent.take_pending(self)]

    def interrupted(self):
        super().interrupted()
        self.heard()                                    # stopped before the call: the conversation has them all the same

    def submit(self, text, images=None, *args, **kwargs):
        while True:
            try:
                return self.go_on(kwargs["on_cancel"]) if text == GO_ON else super().submit(text, images, *args, **kwargs)
            except freehand.SessionBusy:                # a turn is at work, and gives way at its next step
                try:
                    self._sleep(0.2)
                except freehand.Cancelled:
                    if text == GO_ON:
                        (self.h / "wanted").unlink(missing_ok=True)     # the turn writes it again when it gives way
                    else:                               # what comes back from here, the person finds in the input
                        with self._inbox_lock:
                            self._inbox.insert(0, (text, images or []))
                    raise

    def go_on(self, on_cancel):
        """submit() without a word of the person."""
        with self._session_lock():
            (self.h / "wanted").unlink(missing_ok=True)
            self.sync()
            if turn.ended(self.h) in turn.DONE and not turn.messages(self.h):
                return "replied", ""
            try:
                status, said = self.run_turn(interactive=True)
            except (freehand.Cancelled, KeyboardInterrupt):
                on_cancel()
                raise
            self.meta.update(status="idle" if status == "replied" else status, finish_summary=said)
            self.save_meta()
            return status, said


class Renderer(ui.Renderer):
    def replay(self, entry):
        """Freehand calls a command without a result failed. One that a turn is still at has not."""
        wanted = auth.home() / "sessions" / os.environ["CORE_AGENT"] / "wanted"
        if entry["kind"] != "bash" or entry["result"] or entry.get("stopped") or not wanted.exists():
            return super().replay(entry)
        self.gap("tool")
        self.c.print(self.header("bash", {"command": entry["args"].get("_truncated"), **entry["args"]}))


class Terminal(ui.Interactive):
    titling = True                                      # or Freehand asks Claude for a title, in a call of its own

    def open(self, session_dir):
        super().open(session_dir)
        self.agent.show = lambda why: self.renderer.notice(why, "warn")
        self.agent.redraw = self.redraw

    def send(self, text, images=None):
        self.sending = text
        return super().send(text, images)

    def redraw(self):
        """With what a turn beside the window wrote. The word being sent is on the screen, but not yet saved."""
        self.redraw_conversation()
        if self.sending != GO_ON:
            self.renderer.user(self.sending)

    def credentials(self):
        return [PLAN]                                   # for /status, which else says "none: /login"

    def save_messages(self, records):
        """Freehand counts these against what the person typed, to find the files as they were before a message."""
        super().save_messages([r for r in records if r["text"] != GO_ON])

    def watch(self, h):
        while True:
            time.sleep(0.3)
            if not self.busy and self.prompt and (loop := self.prompt.app.loop):
                with contextlib.suppress(RuntimeError):             # the input has just closed
                    loop.call_soon_threadsafe(self.look, h, left_alone(h.name))

    def look(self, h, alone):
        """Runs where the keys are handled, so nobody can type or send meanwhile."""
        screen = self.prompt.app
        with self.queue_lock:
            if self.busy or not screen.is_running or screen.future.done():
                return
            if self.agent.h == h and (h / "wanted").exists():
                self.start_turn(GO_ON)
            elif alone and not self.prompt.buffer.text and not screen._running_in_terminal:     # an open editor
                screen.exit(exception=EOFError())


def left_alone(agent):
    """Somebody has looked at this window, and nobody does any more. False also if tmux cannot be asked."""
    try:
        said = subprocess.run(["tmux", "-S", os.environ["CORE_HOME"] + "/tmux.sock", "display-message", "-p", "-t", f"={agent}:",
                               "#{session_attached} #{session_last_attached}"], capture_output=True, text=True, timeout=5)
    except (OSError, subprocess.TimeoutExpired):
        return False
    now, last = [*said.stdout.split(), "", ""][:2]
    return now == "0" and last not in ("", "0")


def main(model, effort):
    h = auth.home() / "sessions" / os.environ["CORE_AGENT"]
    while not (h / "front").exists():                   # written a moment after the act that begins the window
        time.sleep(0.1)
    turn.prepare(model, effort)
    if not (h / "session.json").exists():               # for Freehand's /resume and /rename
        (h / "session.json").write_text(json.dumps({"id": h.name, "cwd": os.getcwd(), "interactive": True}))
    ui.Agent, ui.Renderer = Window, Renderer
    ui.WARM = False                                     # it would ask the maker's address for a list of models
    ui.PLAN_SERVICES += (PLAN,)
    ui.service_text = lambda cfg, kind="": PLAN         # Freehand knows no Claude plan, and would ask for a login
    ui.plan_text = lambda agent: "Using the Claude plan through the claude program"
    (h / "wanted").unlink(missing_ok=True)              # of a turn that broke off
    with open(h / "window", "a") as there:
        fcntl.flock(there, fcntl.LOCK_EX)
        app = Terminal(h, Path.cwd())
        app.fresh = False                               # the front has the environment already
        try:
            with app.agent._session_lock():
                pass
        except freehand.SessionBusy:                    # a turn is at work: the window shows it, and waits for it
            (h / "wanted").touch()
        threading.Thread(target=app.watch, args=(h,), daemon=True).start()
        return app.run()


if __name__ == "__main__":
    sys.exit(main(*sys.argv[1:]))
