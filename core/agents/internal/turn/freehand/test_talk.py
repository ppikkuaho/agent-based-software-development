"""core-window beside core-freehand, in a pseudo-terminal and with a scripted Claude: test_talk.py BUILD."""
import contextlib
import fcntl
import json
import os
import pty
import struct
import subprocess
import sys
import termios
import threading
import time
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
from test_turn import Conversation, call, say  # noqa: E402


class Talk(Conversation):
    def open(self, **more):
        """The person's window, once a word can be typed into it."""
        self.keys, screen = pty.openpty()
        fcntl.ioctl(screen, termios.TIOCSWINSZ, struct.pack("HHHH", 40, 120, 0, 0))
        window = self.start("core-window", screen, screen, TERM="xterm-256color", CORE_WINDOW="1", **more)
        os.close(screen)
        self.addCleanup(os.close, self.keys)
        self.shown = b""

        def read():
            while True:
                try:
                    self.shown += os.read(self.keys, 65536)
                except OSError:                                     # the window has closed
                    return
        threading.Thread(target=read, daemon=True).start()
        self.until(lambda: b"Ask anything" in self.shown)
        return window

    def until(self, there):
        end = time.time() + 30
        while not there():
            self.assertLess(time.time(), end, self.shown[-1000:])
            time.sleep(0.02)

    def close(self, window):
        """Again and again: while the window still works, Freehand only asks at the first key."""
        end = time.time() + 30
        while window.poll() is None:
            self.assertLess(time.time(), end, self.shown[-1000:])
            with contextlib.suppress(OSError, subprocess.TimeoutExpired):       # it has just ended, or not yet
                os.write(self.keys, b"\x04")
                window.wait(0.5)
        self.assertEqual(window.returncode, 0)

    def test_a_turn_gives_way_and_takes_over_again(self):
        # Protects the conversation, which two processes change: a result, a message or a typed word is lost or there
        # twice. Also the cache: with other tools the scripted Claude refuses, as the whole would be read anew.
        words = ["the order.", "result of the command.", "message number 2.", "typed word.", "message number 3."]
        (self.talk / "front").write_text(words[0])
        self.answers = [call("touch began; until test -e go; do sleep 0.02; done; cat result"), say("All is done."),
                        say("And more.")]
        (self.work / "result").write_text(words[1])
        turn = self.start(CORE_WINDOW="1")
        self.comes(self.work / "began")
        window = self.open()
        self.tell(2, words[2])
        os.write(self.keys, b"typed word.\r")
        history = self.dir / "core/agents/history"                  # has it as soon as Enter is taken
        self.until(lambda: history.exists() and words[3] in history.read_text())
        (self.work / "go").touch()
        self.ends(turn, 0, "All is done.\n")
        self.assertEqual([self.asked[1][1].count(w) for w in words], [1] * 4 + [0])
        self.close(window)
        self.tell(3, words[4])
        self.ends(self.start(CORE_WINDOW="1"), 0, "And more.\n")
        self.assertEqual([self.asked[2][1].count(w) for w in words], [1] * 5)
        self.assertEqual(len(self.asked), 3)

    def test_an_open_window_answers(self):
        # Protects against a manager without its role, because the person was faster than the first message, and against
        # a message that nobody answers, or two do, while the window is open. And the owner against a key that costs
        # money, which Freehand's own first line asks for.
        # Even with a leading slash, both processes must find the whole address under their sessions roots.
        self.agent(str(self.dir / "design/editor-43"))             # a wrong lookup stays in the test too
        # A new manager has the same address, but none of the last one's conversation.
        self.tell(0, "no-cross-128 before the switch")
        self.answers = [say("no-cross-128 reply")]
        self.ends(self.start(CORE_WINDOW="1"), 0, "no-cross-128 reply\n")
        self.assertIn("no-cross-128 before", self.asked.pop()[1])
        home = self.dir / "core/agents/sessions/2"
        new = home / self.session
        new.mkdir(parents=True)
        astra = dict(FREEHAND_HOME=str(home), setting=("claude-gpt-6-3-astra", "high"))
        # The window must not give the manager a disk copy or a false read error beside an order document.
        words = ["the text of the role now.", "typed word.", "first draft.", "second draft.", "message number 2."]
        (new / "front").write_text(words[0])
        (new / "files").write_text("missing\nshadow")
        (self.work / "shadow").write_text("disk copy.")
        order = " ".join(words[2:4])
        index = {"missing": [0, len(words[2])], "shadow": [len(words[2]), len(order)]}
        (self.talk / "inbox/1.index").write_text(json.dumps(index))
        self.tell(1, order)
        self.answers = [lambda: self.tell(2, words[4]) or say("Hello."), say("All is done.")]
        window = self.open(**astra)
        self.assertIn(b"Claude program", self.shown)
        os.write(self.keys, b"typed word.\r")
        self.until(lambda: b"Worked for" in self.shown)
        self.ends(self.start(CORE_WINDOW="1", **astra), 0, "All is done.\n")
        self.assertNotIn("no-cross-128", str(self.asked))
        self.assertEqual((self.talk / "inbox/1.heard").read_text(), order)
        self.assertEqual((self.talk / "inbox/2.heard").read_text(), words[4])
        self.assertEqual(len(self.asked), 2)
        for (_, heard), expected in zip(self.asked, (words[:-1], words)):
            self.assertEqual([heard.count(w) for w in expected], [1] * len(expected))
            self.assertEqual(sorted(expected, key=heard.index), expected)
            self.assertNotIn("missing: no such file", heard)
            self.assertNotIn("disk copy.", heard)
        self.assertNotIn(b"Not signed in", self.shown)
        self.close(window)


if __name__ == "__main__":
    unittest.main()
