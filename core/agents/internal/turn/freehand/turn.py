"""One turn of one agent: it takes the messages that wait in its inbox and works until it has nothing more to do.
The same command begins a conversation, goes on with it, and goes on after a break."""
import contextlib
import fcntl
import json
import os
import sys
import time
from pathlib import Path

here = Path(__file__).resolve().parent                  # the unpacked Freehand, see core/build.sh
sys.path[:0] = [str(here), str(here / "src")]
from freehand import session  # noqa: E402
from freehand.runtime import agent as freehand, auth, compaction, providers  # noqa: E402
import claude  # noqa: E402
import shorten  # noqa: E402

providers.PROVIDERS["claude"] = claude.Claude           # the only one that a conversation here ever names
GUI2 = Path.home() / ".local/share/gui2"
AGAIN_S = 60
DONE = "done", "idle"                                   # how a turn ends well, here and in the window
# A failure with status 200 has only a code. These say that the request itself was refused, or that the Claude program
# did what claude.py does not know. Both would happen again.
REFUSED = {"invalid_request_error", "validation_error", "content_policy_violation", "model_not_found", "unknown_behavior"}


def nobody_answers(exc):
    """The plan is used up, the login is gone or the service fails, whatever the conversation says."""
    if isinstance(exc, auth.NeedLogin):
        return True
    if compaction.overflow(exc):
        return False
    if exc.status == 200:
        return exc.code not in REFUSED
    return exc.status in (0, 401, 402, 408, 429) or exc.status >= 500


def in_full(name):
    """The block for one file that the role or the order names, read in the agent's folder."""
    try:
        text = Path(name).read_bytes().decode("utf-8")
    except (OSError, ValueError):
        text = "\0"
    if "\0" in text:
        return f"\n\n{name}: no such file at the start of your worktree."
    return f'\n\n<file path="{name}">\n{text}\n</file>'


def until_the_plan_is_back():
    """Seconds, if the shared file says that the plan is used up and names a time within the next minute."""
    with contextlib.suppress(OSError, ValueError):
        if 0 < (left := float(claude.used_up().read_text()) - time.time()) < AGAIN_S:
            return left
    return AGAIN_S


def window(h):
    """Whether the person has this conversation open."""
    with open(h / "window", "a") as f:
        try:
            fcntl.flock(f, fcntl.LOCK_SH | fcntl.LOCK_NB)
        except BlockingIOError:
            return True
    return False


def messages(h, *quiet):
    """What waits, the lowest number first. With ".quiet" also what is heard at the next step, but begins no turn."""
    return sorted((f for f in (h / "inbox").glob("*") if f.stem.isdigit() and f.suffix in ("", *quiet)),
                  key=lambda f: int(f.stem))


def ended(h):
    """How the last turn ended, or "running" if it is not over: at work, given away or broken off."""
    return freehand.read_json(h / ".state/meta.json", {}).get("status", "running")


class GiveWay(Exception):
    """The person's window goes on with this conversation."""


class Worker(shorten.Agent):
    taken, added = (), 0                                # messages that are in self.items, but not yet saved; all new items
    told = answered = False                             # why this step waits; an answer whose commands have not begun

    def __init__(self, h):
        super().__init__(h)
        self.log_to_stderr = False                      # the output is for what the agent says; log/harness.log has it all
        self.observer = self.network_gone

    def network_gone(self, kind, data):
        """Freehand itself waits for a lost network, for as long as it takes, and says so only here."""
        if data.get("waiting_for_network"):
            self.tell(data["reason"])

    def tell(self, why):
        if not self.told:
            self.show(why)
        self.told = True

    def show(self, why):
        print(why, flush=True)

    @property
    def tools(self):                                    # the same in a turn as in the window, or nothing comes from the cache
        return freehand.tool_specs(self.user, interactive="CORE_WINDOW" in os.environ)

    def credentials(self, force_refresh=False):
        return None, "claude"                           # the program signs its own calls

    def start(self):
        resumed = super().start()
        self.provider.apply_window(self)
        return resumed

    def give_way(self):
        if window(self.h):
            self.meta["status"] = "running"
            self.save_transcript()
            self.save_meta()
            raise GiveWay

    def take_pending(self, limit=None):
        self.give_way()
        self.taken = messages(self.h, ".quiet")
        texts = [f.read_text(encoding="utf-8") for f in self.taken]
        if not self.items:
            if (self.h / "front").exists():             # not for an agent that a version without it has begun
                texts.insert(0, self.front())
            if texts:
                texts[0] = session.context_block(Path.cwd(), project=False) + texts[0]
        self.added = len(texts)
        return [(t, []) for t in texts]

    def front(self):
        """What begins the conversation. crew has written it, and files before it."""
        text, files = (self.h / "front").read_text(encoding="utf-8"), self.h / "files"
        names = files.read_text(encoding="utf-8").splitlines() if files.exists() else []
        if names:
            text += shorten.FILES
        return text + "".join(map(in_full, names))

    def hear(self):
        self.meta["status"] = "running"
        self.save_transcript()
        self.save_meta()                                # whoever goes on after a break has to know both
        self.heard()

    def heard(self):
        if self.added and self.edited_pending:          # the agent edited its conversation, and if Claude refuses that,
            good = self.state_dir / "transcript.last_good.json"             # Freehand goes back to this one
            before = freehand.read_json(good, {"items": []})["items"]
            freehand.write_json(good, {"items": before + self.items[-self.added:]})
        for f in self.taken:                            # now the conversation has them, whatever happens
            f.rename(f.with_suffix(".heard"))
        self.taken, self.added = (), 0

    def _send_request(self, token, kind):
        """Every request goes through here, also one for a summary. crew tells the person as long as the file is new."""
        try:
            return super()._send_request(token, kind)
        except auth.NeedLogin as exc:
            (auth.home() / "no-login").write_text(f"{exc}\n", encoding="utf-8")
            raise

    def call_model(self):
        if not self._compacting:                        # compact_context() has done it, and an edit since then counts
            self.hear()
        self.told = False
        while True:
            wait = until_the_plan_is_back()             # before asking: afterwards that moment can just have passed
            try:
                out = super().call_model()
                self.answered = True
                return out
            except (freehand.ModelError, auth.NeedLogin) as exc:
                if not nobody_answers(exc):
                    raise
                self.tell(str(exc) if isinstance(exc, auth.NeedLogin) else freehand.error_detail(exc.body))
                self._sleep(wait)
                self.give_way()

    def tool_bash(self, args, k):
        if self.answered:                               # once for an answer: a second time would undo an edit of the
            self.save_transcript(good=False)            # conversation by its first command. So a break in a command
            self.save_meta()                            # leaves the calls without results, and the agent is told
            self.answered = False
        return super().tool_bash(args, k)


def prepare(model, effort):
    h = auth.home() / "sessions" / os.environ["CORE_AGENT"]
    if not (h / "prompt.md").exists():
        (h / "prompt.md").write_text(session.PROMPT.read_text(encoding="utf-8"), encoding="utf-8")
    freehand.write_json(h / "config.json", {
        "provider": "claude", "api_base": claude.Claude.api_base, "auth": "none",
        "claude": {"program": str(GUI2 / "claude-program"), "config_dir": str(GUI2 / "claude")},
        "workdir": os.getcwd(), "bash_timeout_s": 660, **shorten.setting(h, model, effort)})
    claude.used_up().parent.mkdir(parents=True, exist_ok=True)      # or the time could not be written, and each answer paid
    return h


def last_words(agent):
    agent.load_state()
    if agent.meta["status"] not in DONE:
        return agent.meta["finish_summary"]
    return next((compaction.text(i["content"]) for i in reversed(agent.items) if i["role"] == "assistant"), "")


def main(model, effort):
    h = prepare(model, effort)
    wanted, waited = h / "wanted", False
    while True:
        agent = Worker(h)
        with contextlib.suppress(freehand.SessionBusy, GiveWay), agent._session_lock():
            beside, status = window(h), ended(h)
            # An earlier failure is a reason to try again, but not one that came while this turn waited.
            left = messages(h) or status == "running" or not waited and status not in DONE
            if not left and not (beside and wanted.exists()):
                print(last_words(agent))
                return 0 if status in DONE else 1
            if not beside:
                agent.start()
                status, said = agent.run_turn()
                agent.finish(status, said)
                print(said)
                return 0 if status == "done" else 1
            wanted.touch()                              # the window goes on, and removes it
        waited = True
        time.sleep(0.5)


if __name__ == "__main__":
    sys.exit(main(*sys.argv[1:]))
