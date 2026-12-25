"""Names stay on this Mac. Real Freehand processes against a scripted service, which keeps what it got.

A leak looks like any other request, so nobody would notice one. The texts are read out of the JSON: in the bytes a name
can stand as an escape."""
from __future__ import annotations

import http.server
import json
import os
import re
import shlex
import subprocess
import sys
import tempfile
import threading
import unicodedata
import unittest
from pathlib import Path
from typing import Any, Callable, Iterator

import freehand

SOURCE = str(Path(freehand.__file__).parents[1])
RUN = f"import sys; sys.path.insert(0, {SOURCE!r}); from freehand.cli import main; sys.exit(main())"


def texts(value: Any) -> Iterator[str]:
    if isinstance(value, str):
        yield value
        if value.startswith("{"):                   # the arguments of a call are JSON again
            yield from texts(json.loads(value))
    elif isinstance(value, (list, dict)):
        for v in value if isinstance(value, list) else [*value, *value.values()]:
            yield from texts(v)


class Names(unittest.TestCase):
    def setUp(self) -> None:
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.dir = Path(tmp.name).resolve()
        self.got: list[dict[str, Any]] = []
        self.sent: list[str] = []                   # the texts of each request, with those of its headers
        self.steps: list[Callable[[str], Any]] = []  # each gets what the service sees, and returns commands or a reply
        test = self

        class Service(http.server.BaseHTTPRequestHandler):
            def log_message(self, *_: Any) -> None:
                pass

            def do_POST(self) -> None:
                body = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
                test.got.append(body)
                test.sent.append("\n".join([*texts(body), str(self.headers), self.path]))
                # What failed in a step comes back as the reply, and the test compares it.
                try:
                    answer = test.steps.pop(0)(test.sent[-1])
                except Exception as exc:  # noqa: BLE001
                    answer = f"the step failed: {exc!r}"
                calls = [] if isinstance(answer, str) else answer
                data = json.dumps(test.answer(body, "" if calls else answer, calls)).encode()
                self.send_response(200)
                self.send_header("Content-Type", "application/json")
                self.end_headers()
                self.wfile.write(data)
        server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Service)
        threading.Thread(target=server.serve_forever, daemon=True).start()
        self.addCleanup(server.server_close)
        self.addCleanup(server.shutdown)
        self.url = f"http://127.0.0.1:{server.server_port}/v1"

    def answer(self, body: dict[str, Any], reply: str, commands: list[str]) -> dict[str, Any]:
        made = [(f"call_{len(self.got)}_{i}", json.dumps({"command": c, "description": "Work"})) for i, c in enumerate(commands)]
        if "input" in body:
            return {"status": "completed", "output": [
                *({"type": "function_call", "name": "bash", "call_id": i, "arguments": a} for i, a in made),
                *([{"type": "message", "role": "assistant", "content": [{"type": "output_text", "text": reply}]}] if reply else [])]}
        return {"choices": [{"finish_reason": "tool_calls" if made else "stop", "message": {
            "role": "assistant", "content": reply or None,
            **({"tool_calls": [{"id": i, "type": "function", "function": {"name": "bash", "arguments": a}} for i, a in made]}
               if made else {})}}]}

    def run_once(self, provider: str, work: Path, task: str, session: str, **env: str) -> subprocess.CompletedProcess[str]:
        return subprocess.run(
            [sys.executable, "-I", "-B", "-c", RUN, "--provider", provider, "--api-base", self.url, "--model", "m", "-p", "-",
             "--json", *(["--resume", session] if session else [])], input=task, text=True, capture_output=True, cwd=work,
            env={"HOME": str(self.dir), "FREEHAND_HOME": str(self.dir / "freehand"), "PATH": os.environ["PATH"],
                 "LANG": "en_US.UTF-8", "USER": "local", **env})

    def turn(self, provider: str, work: Path, names: list[str], task: str, *steps: Callable[[str], Any], session: str = "",
             **env: str) -> dict[str, Any]:
        self.steps[:] = steps
        done = self.run_once(provider, work, task, session, GUI2_NAMES=json.dumps(names), **env)
        events = [json.loads(line) for line in done.stdout.splitlines()]
        self.assertTrue(events, done.stderr)
        self.assertEqual((events[-1].get("summary"), len(self.steps)), ("ok", 0), done.stderr[-3000:])
        return next(e for e in events if e["type"] == "session")

    def test_no_name_goes_out_and_commands_get_them_back(self) -> None:
        names = ["Väinö Mäki", "Väinö", "Mäki", "vmaki", "vmaki@example.org", "/Users/vmaki", "Weiß"]
        lines = ["old Mäki, MÄKI, mÄkI", "old " + unicodedata.normalize("NFD", "Mäki MÄKI"), r"old M\303\244ki M\303\204KI",
                 r"old M\u00e4ki M\u00c4KI", "old xVmakix7 = vmaki@example.org # Väinö Mäki, /Users/vmaki/a",
                 r"old Weiß WEISS Wei\303\237 WEI\303\237"]          # the capitals of this letter are two
        for provider in ("openai-chat", "openai-responses"):
            with self.subTest(provider):
                self.got.clear()
                self.sent.clear()
                work = self.dir / provider / "vmaki" / "Mäki" / "Weiß"
                work.mkdir(parents=True)
                (work / "notes").write_text("\n".join(lines) + "\n")
                (work / "long").write_text("x" + "Mäki" * 15000)     # Freehand cuts it within a name
                (work / "Mäki.txt").touch()
                seen: dict[str, str] = {}

                def look(request: str) -> list[str]:
                    seen["path"] = re.search("in (.*), says", request)[1]
                    return [f"cd '{seen['path']}'; cat notes; pwd; git init -q; git status --short; cat '{seen['path']}/none'"]

                def edit(request: str) -> list[str]:
                    seen["notes"] = "\n".join([x for x in request.splitlines() if x.startswith("old ")][:len(lines)])
                    self.assertIn("No such file", request)
                    return [f"cat > '{seen['path']}/notes' <<'EOF'\n{seen['notes'].replace('old', 'new')}\nEOF",
                            *["cat long"] * 3]

                begun = self.turn(provider, work, names, f"Work in {work}, says Väinö Mäki.", look, edit, lambda _: "ok")
                self.assertEqual((work / "notes").read_text(), "\n".join(lines).replace("old", "new") + "\n")
                # Weiß is not given any more, as an earlier name of this Mac, but the conversation has it.
                self.turn(provider, work, [*names[:-1], "Aino"], "VÄINÖ asks again", lambda _: f"It is in {seen['path']}.",
                          lambda r: [f"cd '{re.search('It is in (.*)[.]', r)[1]}' && echo went on > later"], lambda _: "ok",
                          session=begun["id"], GUI2_COMPACT_AT="1000")
                self.assertIn("summarization assistant", self.sent[3])
                self.assertTrue((work / "later").exists())
                self.assertEqual(len(self.sent), 6)
                for sent in self.sent:
                    sent = unicodedata.normalize("NFC", sent).lower()
                    for part in ("väin", "mäk", "vmaki", r"m\303", r"m\u00", "äki", "example.org", "weiß", "weiss", "wei\\"):
                        self.assertNotIn(part, sent)

    def test_ordinary_words_in_code_stay(self) -> None:
        # Blindly replaced, a name like Mark Will makes the code unreadable for the model.
        code = "// Mark Will wrote this in /Users/will/src, not mark.will@example.org.\nfunc Mark(will bool) {}\n"
        (self.dir / "a.go").write_text(code)

        def edit(request: str) -> list[str]:
            shown = re.search(r"// .* wrote (?s:.*?) \{\}\n", request)[0]
            self.assertRegex(shown, r"^// owner\w+ owner\w+ wrote this in /Users/owner\w+/src, not owner\w+\.owner\w+@owner\w+\.owner\w+\.\nfunc Mark\(will bool\) \{\}\n$")
            return [f"cat > a.go <<'EOF'\n{shown}// more\nEOF"]

        self.turn("openai-chat", self.dir, ["Mark Will", "mark.will", "mark.will@example.org", "/Users/will"], "Edit a.go",
                  lambda _: ["cat a.go"], edit, lambda _: "ok")
        self.assertEqual((self.dir / "a.go").read_text(), code + "// more\n")

    def test_the_computer_and_other_accounts(self) -> None:
        # As Names() gives them. A command, an error or a message brings them in, and their words alone stand in code.
        line = "Rose's MacBook Pro, Roses-MacBook-Pro, ssh roses-macbook-pro.local, Anna Virtanen, /Users/anna, anna"
        code = "MacBook Pro rose MacBook-Pro"
        (self.dir / "a").write_text(f"{line}\n{code}\n")

        def copy(request: str) -> list[str]:
            out, = re.findall(r"^.*, ssh .*$", request, re.M)
            self.assertIn(f"\n{code}\n", request)
            self.assertRegex(request, r"ssh owner\w+-owner\w+-owner\w+\.local")
            for name in ("rose", "macbook", "anna", "virtanen"):
                self.assertNotIn(name, out.lower())
            return [f"cat > b <<'EOF'\n{out}\n{code}\nEOF"]

        self.turn("openai-chat", self.dir, ["Rose's MacBook Pro", "Roses-MacBook-Pro", "Anna Virtanen", "Virtanen", "anna", "/Users/anna"],
                  "Copy a to b", lambda _: ["cat a"], copy, lambda _: "ok")
        self.assertEqual((self.dir / "b").read_text(), (self.dir / "a").read_text())

    def test_a_name_in_a_command_is_quoted_as_it_looks(self) -> None:
        # Unseen, a space in a name made "rm -r" delete two other files, with exit 0.
        names = ["Aino Virta", "Aino", "Virta", "Sean O'Brien", "Mäki"]
        out = self.dir / "work" / "out"
        for folder in ("Aino Virta", "Sean O'Brien", "kept"):
            (out / folder).mkdir(parents=True)
            (out / folder / "x").touch()
        for file in ("Aino", "Virta"):
            (out / file).touch()
        (out / unicodedata.normalize("NFD", "Mäki.md")).write_text("read decomposed\n")
        (out.parent / "Mäki.txt").write_text("read escaped\n")

        def use(request: str) -> list[str]:
            person, = re.findall(r"^owner\w+ owner\w+$", request, re.M)
            other, = re.findall(r"^owner\w+ owner\w+'owner\w+$", request, re.M)
            decomposed, = re.findall(r"^owner\w+\.md$", request, re.M)
            escaped, = re.findall(r'^\?\? "(owner\w+\\owner\w+\\owner\w+\.txt)"$', request, re.M)
            return [f"rm -r {shlex.quote('out/' + person)}", f"rm -r {shlex.quote('out/' + other)}",
                    f"cat out/{decomposed}", f"cat $'{escaped}'"]

        def read(request: str) -> str:
            self.assertIn("read decomposed\n", request)
            self.assertIn("read escaped\n", request)
            return "ok"

        self.turn("openai-chat", out.parent, names, "Clean up", lambda _: ["ls out", "git init -q; git status --short"], use, read)
        self.assertEqual(sorted(p.name for p in out.iterdir() if p.suffix != ".md"), ["Aino", "Virta", "kept"])
        for sent in self.sent:
            self.assertNotRegex(sent, r"(?i)aino|virta|sean|brien|\\303|ki\.(txt|md)")

    def test_a_conversation_begun_with_names_needs_them(self) -> None:
        begun = self.turn("openai-chat", self.dir, ["Mäki"], "Hello Mäki", lambda _: "ok")
        done = self.run_once("openai-chat", self.dir, "Go on", begun["id"])
        self.assertNotEqual(done.returncode, 0)
        self.assertIn("begun with names", done.stdout + done.stderr)
        self.assertEqual(len(self.sent), 1)


if __name__ == "__main__":
    unittest.main()
