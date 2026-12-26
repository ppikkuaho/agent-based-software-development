"""A long conversation goes on with a summary that the agent itself writes, at the end of its own conversation, so that
all it reads for it comes from the cache. Where it cannot be asked, Freehand's own separate call writes one."""
import os
import sys
from pathlib import Path
from types import SimpleNamespace

import makers
from freehand import session
from freehand.runtime import agent as freehand, auth, compaction, imagefiles, providers

# The owner has approved these words, letter by letter.
OWN = """[Message from GUI 2, not from an agent or the user]
This conversation has become long and is being shortened now. Do not go on with the work, and call no tool. Write the \
summary with which you go on yourself. After that you have only this summary and the last messages."""
STAYS = "The first message stays before your summary, word for word. Do not repeat it."
OWN_FORMAT = """Use these headings:
## Goal
## Constraints & Preferences
## Progress
### Done
### In Progress
### Blocked
## Key Decisions
## Next Steps
## Critical Context

Preserve exact file paths, function names, error messages, user requirements and unresolved requests. If the \
conversation begins with an earlier summary, update it and keep what still matters. List the files you have read and \
changed. Write only what is in this conversation. Omit what is obsolete or said twice."""
LEFT_OUT = ("This is a summary of your earlier conversation, and it leaves things out. If it does not answer a question, "
            "do not guess: search your full conversation in FILE.")
FILES = "\n\nThese files are here in full, as they are at the start of your worktree:"      # stands behind front


def form(items):
    """The provider in whose form the conversation is written. Only the conversation says it: config.json is written
    before the lock, so after a break it can name another."""
    kinds = {i.get("type") for i in items}
    if kinds and kinds <= {"message", "function_call", "function_call_output", "reasoning"}:
        return providers.RESPONSES
    if kinds <= {None} and all(i.get("role") in ("user", "assistant", "system") and "content" in i for i in items):
        return providers.ANTHROPIC
    sys.exit("The conversation is in a form that Freehand cannot convert.")


def for_claude(items):
    """*items* themselves, if they are in Claude's form already."""
    return providers.convert(items, form(items), providers.ANTHROPIC)


class Request(compaction.SummaryRequest):
    """The question for a summary, in either way. It gets a copy of the record, so the conversation keeps its session."""

    def __getattr__(self, name):
        value = getattr(self.agent, name)
        return dict(value) if name == "meta" else value


compaction.SummaryRequest = Request


def setting(h, model, effort):
    """What the conversation runs with from this turn on. It keeps model, maker and effort until it has been shortened,
    or all of it would be read anew. config.json names the summary that they were taken with, and the transcript the one it
    has now, so a break at any point loses nothing. Both are compared in Claude's form, whatever form it has now."""
    items = for_claude(freehand.read_json(h / "transcript.json", {"items": []})["items"])
    summary = next((compaction.fingerprint(i) for i in items[:2]
                    if compaction.text(i["content"]).startswith(compaction.PREFIX)), "")
    before = freehand.read_json(h / "config.json", {})
    if before and before.get("summary", "") == summary:
        model, effort = before["model"], before["reasoning_effort"]
    limit = os.environ.get("CORE_SHORTEN_AT")           # without one it is the model's window
    return {"model": model, "reasoning_effort": effort, "summary": summary,
            "compaction": {"enabled": True, "threshold_tokens": int(limit) if limit else None}}


class Agent(freehand.Agent):
    """Has from Worker: front() and hear()."""
    unfinished = False                                  # Freehand's own way has a summary, but not yet what belongs to it
    converted = False                                   # the files still have the form of another maker

    @property
    def maker(self):
        return makers.of(self.cfg["model"])

    def load_state(self):
        if not self.state_loaded:                       # Freehand reads config.json only afterwards, but it says the form
            self.load_config()
            self.provider = providers.get(self.cfg["provider"])
        return super().load_state()

    def _transcript_items(self, raw):
        """Freehand reads every file of the conversation with this, also one that somebody has edited. It changes none,
        for the window reads without the lock. The first save, under the lock, has the new form."""
        items = super()._transcript_items(raw)
        old, new = form(items), self.provider.name
        if old == new:
            return items
        self.converted = True                           # an image that is only a path would not come over
        return providers.convert(imagefiles.capture(SimpleNamespace(
            h=self.h, items=items, provider=providers.get(old), cfg={"workdir": os.getcwd()})), old, new)

    def compact_context(self, *, force=False):
        opts, tokens = compaction.settings(self.cfg), compaction.context_tokens(self)
        limit = compaction.threshold(self.cfg, opts)
        if not force and (limit is None or tokens <= limit):
            return False
        self.hear()                                     # before: while the summary is written, only an edit changes the file
        before, saved = self.items, self.transcript_sha
        stays = (self.h / "front").exists()             # not for an agent that a version without it has begun
        cut = compaction.prepare(before[stays:], opts["keep_recent_tokens"])
        if cut is None:
            return False
        try:
            made = said = None if force else self.ask(stays)
            if said is None:
                self.unfinished = True
                made = super().compact_context(force=force)
        finally:                                        # whatever came of it, the file is what the agent has written
            self.unfinished = False
            self.load_transcript_if_edited()
        if not made:
            return False                                # the work goes on, and it is asked again before the next step
        if self.transcript_sha != saved:
            self.compaction_event("compaction_failed", error="the transcript changed meanwhile; kept the edit")
            return False
        if said:
            summary, kept = compaction.PREFIX + said + compaction.SUFFIX, [i.copy() for i in cut["kept"]]
            self.provider.strip_reasoning(kept)         # it belongs to what stood before it
            freehand.write_json(self.out_dir / f"compaction-{self.meta['turn']:04d}.json", {"items": before})
        else:
            summary, kept = compaction.text(self.items[0]["content"]), self.items[1:]
        where = LEFT_OUT.replace("FILE", str(self.log_dir / "journal.jsonl"))
        first = [self.first(before[0])] if stays else []
        self.items = [*first, self.message(summary + "\n\n" + where), *kept]
        self.request_ends = []
        self.meta.pop("compaction_usage", None)
        self.context_est = compaction.context_tokens(self)
        self.edited_pending = True                      # should the maker refuse it, Freehand goes back
        self.save_transcript()
        self.save_meta()
        if said:
            self.compaction_event("compaction", tokens_before=tokens, estimated_tokens_after=self.context_est)
        return True

    def save_transcript(self, good=True):
        if self.unfinished:
            return
        if self.converted:                              # first what Freehand goes back to: as long as the transcript
            good_file = self.state_dir / "transcript.last_good.json"        # has the old form, all of this is done again
            if good_file.exists():
                good_items = freehand.read_json(good_file, None)["items"]
                freehand.write_json(good_file, {"items": providers.convert(good_items, form(good_items), self.provider.name)})
            self.converted = False
        super().save_transcript(good)

    def message(self, text):
        return self.provider.user([{"type": "input_text", "text": text}])

    def first(self, old):
        """What stands before the summary: the first message *old* as it is, or a new one if front has changed since."""
        front = (self.h / "front").read_text(encoding="utf-8")
        if f"</context>\n\n{front}{FILES}" in compaction.text(old["content"]) + FILES:
            return old
        return self.message(session.context_block(Path.cwd(), project=False) + self.front())

    def ask(self, stays):
        """The agent's own summary. "" if it wrote none, None if there is no room for the question or no session fits."""
        request = Request(self)
        words = [OWN, *([STAYS] if stays else []), OWN_FORMAT]
        request.items = [*self.items, self.message("\n\n".join(words))]
        request.prompt, request.tools = self.prompt, self.tools
        if not self.maker.can_ask_itself(request):
            return None
        kept = self.meta["last_context_tokens"], self.context_est
        self.observe("compaction_start")
        self._compacting, self._summary_request = True, request
        try:
            resp = freehand.Agent.call_model(self)      # not Worker's: where nobody answers, the work's own call waits
            self.account(resp)
            _, calls, said = self.provider.digest(resp, False)
            if resp["status"] == "completed" and not calls and "## Goal" in said and not self.handle_refusal(resp):
                return said.strip()
            why = "the answer was no summary"
        except (freehand.ModelError, auth.NeedLogin) as exc:
            if isinstance(exc, freehand.ModelError) and compaction.overflow(exc):
                return None
            why = str(exc)
        finally:
            self._compacting, self._summary_request = False, None
            self.meta["last_context_tokens"], self.context_est = kept
            self.save_meta()
        self.compaction_event("compaction_failed", error=why)
        return ""
