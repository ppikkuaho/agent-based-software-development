"""How core-freehand shortens a long conversation, with a scripted Claude: test_shorten.py BUILD."""
import json
import os
import signal
import sys
import unittest
from pathlib import Path

sys.path.append(str(Path(__file__).resolve().parent))
from test_turn import Conversation, call, say, think  # noqa: E402

LONG = {"usage": {"input_tokens": 400_001, "cache_creation": None}}     # with such an answer the limit is passed
ASKED = "This conversation has become long and is being shortened now."
LIMIT = {"CORE_SHORTEN_AT": "400000"}


class Shorten(Conversation):
    def setUp(self):
        super().setUp()
        (self.talk / "front").write_text("the text of the role.")
        (self.work / "named.md").write_text("the named file.")
        (self.talk / "files").write_text("named.md")

    def items(self):
        contents = [i.get("content", "") for i in json.loads((self.talk / "transcript.json").read_text())["items"]]
        return [c if isinstance(c, str) else "".join(b.get("text", "") for b in c) for c in contents]

    def put(self, n, text):
        """A command that lays a message into the inbox, so that the next step takes it."""
        (self.work / f"later{n}").write_text(text)
        return f'cp later{n} "$FREEHAND_SESSION/inbox/new"; mv "$FREEHAND_SESSION/inbox/new" "$FREEHAND_SESSION/inbox/{n}"'

    def test_goes_on_with_its_own_summary(self):
        # Protects an agent's work and the words that it works by: without front, its summary, the way back to the full
        # conversation or a message it goes on all the same, and nobody notices. And its model and maker: one that changes
        # too early has the whole conversation paid for again, one that never changes stays for the life of a project.
        old, new = ("claude-opus-5-6", "medium"), ("gpt-6-astra", "high")
        self.openai.sign_in(self.gui2 / "chatgpt")
        self.tell(1, "message number 1.")
        self.answers = [say("Begun.")]
        self.ends(self.start(setting=old, **LIMIT), 0, "Begun.\n")
        first = self.items()[0]
        self.assertTrue(first.endswith("the named file.\n</file>"))
        for n, name, role in ((10, "first", new), (20, "second", old)):         # each time the role names the other maker
            if name == "second":
                self.tell(15, "message number 15.")
                self.answers = [think("Now with the other maker.")]
                self.ends(self.start(self.both, setting=new, **LIMIT), 0, "Now with the other maker.\n")
                self.assertIn("the first summary", self.asked[-1][1])
                (self.talk / "front").write_text("the text")            # shorter, so the old message still has it
                (self.work / "named.md").write_text("the file, changed.")
            self.asked.clear()
            self.tell(n, f"message number {n}. " + "news " * 18_000)    # as much as stays word for word
            put, summary = self.put(n + 1, f"message number {n + 1}."), f"## Goal\nthe {name} summary"
            self.answers = [call(put, **LONG), say(summary), say("Done.")] if name == "first" else [
                think("", put, input_tokens=400_001), think(summary), think("Done.")]
            self.ends(self.start(self.both, setting=role, **LIMIT), 0, "Done.\n")
            _, question, after = (messages for _, messages in self.asked)
            self.assertEqual([question.count(t) for t in (ASKED, "Begun.", f"message number {n + 1}.")], [1, name == "first", 1])
            self.assertEqual([after.count(t) for t in (ASKED, "Begun.", f"message number {n}.", f"message number {n + 1}.",
                                                       "the first summary")], [0, 0, 1, 1, name == "first"])
            items, journal = self.items(), self.talk / "log/journal.jsonl"
            if name == "first":
                self.assertEqual(items[0], first)
            else:
                self.assertIn("</context>\n\nthe text\n\nThese files are here in full", items[0])
                self.assertIn("the file, changed.", items[0])
            self.assertEqual(items[1], "The conversation history before this point was compacted into the following summary:\n\n"
                             f"<summary>\n## Goal\nthe {name} summary\n</summary>\n\nThis is a summary of your earlier conversation, "
                             "and it leaves things out. If it does not answer a question, do not guess: search your full "
                             f"conversation in {journal}.")
            self.assertTrue(items[2].startswith(f"message number {n}. "))
            self.assertIn("Begun.", journal.read_text())
        self.assertFalse([f.name for f in (self.talk / "inbox").iterdir() if f.suffix != ".heard"])
        self.tell(30, "message number 30.")
        (self.gui2 / "anew").touch()                                # the scripted Claude takes it, but only here
        self.answers = [say("Back again.")]
        self.ends(self.start(self.both, setting=old, **LIMIT), 0, "Back again.\n")
        self.assertEqual([self.asked[-1][1].count(t) for t in ("the second summary", "message number 20.", "message number 21.",
                                                               "Done.", "message number 30.")], [1] * 5)
        self.assertEqual(self.openai.models, [new] * 4)
        runs = [json.loads(line)["argv"] for line in (self.gui2 / "runs.jsonl").read_text().splitlines()]
        self.assertEqual([(a[a.index("--model") + 1], a[a.index("--effort") + 1]) for a in runs], [old] * 5)

    def test_without_a_summary_nothing_changes(self):
        # Protects the work of an agent that goes on with it when it is asked for a summary: its answer would replace the
        # conversation, or its command would run in secret. The same if the turn dies meanwhile. And an edit of
        # the conversation made meanwhile: the agent would go on believing that it holds. The scripted Claude refuses a
        # conversation that is sent anew, except after the edit.
        def edit():
            file = self.talk / "transcript.json"
            file.write_text(file.read_text().replace("message number 1.", "message number one."))
            (self.gui2 / "anew").touch()
            return say("I go on.")
        self.tell(1, "message number 1.")
        self.tell(2, "message number 2. " + "news " * 18_000)
        secret = call("touch never")
        secret["content"].insert(0, say("## Goal")["content"][0])
        self.answers = [call("echo one", **LONG), say("I go on."), call("echo two", **LONG), secret,
                        call(self.put(3, "message number 3."), **LONG),
                        lambda: os.killpg(turn.pid, signal.SIGKILL) or say("## Goal\nToo late."),
                        edit, say("Done.")]
        turn = self.start(**LIMIT)
        self.ends(turn, -signal.SIGKILL, "")
        before = [text.replace("message number 1.", "message number one.") for text in self.items()]
        self.ends(self.start(**LIMIT), 0, "Done.\n")
        self.assertEqual(self.items()[:len(before)], before)
        self.assertEqual([m.count(ASKED) for _, m in self.asked], [0, 1, 0, 1, 0, 1, 1, 0])
        last = self.asked[-1][1]
        self.assertEqual([last.count(t) for t in ("the text of the role.", "message number one.", "message number 2.", "echo one",
                                                  "echo two", "message number 3.", "I go on.", "Too late.")], [1] * 6 + [0] * 2)
        self.assertFalse((self.work / "never").exists())


if __name__ == "__main__":
    unittest.main()
