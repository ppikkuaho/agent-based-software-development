"""A conversation with a named login, in processes of its own as GUI 2 starts them, against a scripted service."""
from __future__ import annotations

import http.server
import json
import os
import secrets
import subprocess
import sys
import tempfile
import threading
import unittest
from pathlib import Path
from typing import Any
from unittest.mock import patch

from freehand import session
from freehand.runtime import auth, gui2, providers
from freehand.runtime.agent import Agent

KEY, OTHER = f"sk-{secrets.token_hex(16)}", "sk-another-key"
NOWHERE = [(kind, how) for kind in ("openai-chat", "openai-responses", "anthropic") for how in ("api_key", "none", "google")]
NO_KEY = "The login {} has no saved key, or this Mac's keychain does not give it."
# gui2-freehand with another program in place of security, and with a shorter limit.
STAND_IN = """import sys
source, security, limit = sys.argv.pop(1), sys.argv.pop(1), float(sys.argv.pop(1))
sys.path.insert(0, source)
from freehand import cli
from freehand.runtime import gui2
gui2.SECURITY[0], gui2.SECURITY_LIMIT_S = security, limit
sys.exit(cli.main())"""


class Connection(unittest.TestCase):
    def setUp(self) -> None:
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.dir = Path(tmp.name).resolve()
        self.home, self.work = self.dir / "freehand", self.dir / "work"
        self.work.mkdir()
        self.asked: list[tuple[str, str | None, dict[str, Any]]] = []
        self.answers: list[dict[str, Any]] = []
        test = self

        class Service(http.server.BaseHTTPRequestHandler):
            def log_message(self, *_: Any) -> None:
                pass

            def do_POST(self) -> None:
                body = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
                test.asked.append((self.path, self.headers["Authorization"], body))
                answer = test.answers.pop(0)
                if "role" not in answer:        # an error, as it is
                    self.send_response(answer.get("status", 401 if "error" in answer else 200))
                    self.send_header("Content-Type", "application/json")
                    self.end_headers()
                    self.wfile.write(json.dumps(answer).encode())
                    return
                message = answer
                data = json.dumps({"choices": [{"index": 0, "message": message, "finish_reason": "tool_calls" if "tool_calls" in message
                                                else "stop"}], "usage": {"prompt_tokens": 5, "completion_tokens": 5}}).encode()
                self.send_response(200)
                self.send_header("Content-Type", "application/json")
                self.end_headers()
                self.wfile.write(data)
        server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Service)
        threading.Thread(target=server.serve_forever, daemon=True).start()
        self.addCleanup(server.server_close)
        self.addCleanup(server.shutdown)
        at = f"http://127.0.0.1:{server.server_port}"
        self.env = {"HOME": str(self.dir), "FREEHAND_HOME": str(self.home), "PATH": "/usr/bin:/bin"}

        def login(place: str, env: str | None, **more: Any) -> dict[str, Any]:
            return {"provider": "openai-chat", "api_base": f"{at}/{place}", "api_key_env": env, "model": "its-own", **more}
        store = auth.Store(self.home)
        self.home.mkdir(mode=0o700)
        store.set_api_key("THE_KEY", KEY)
        store.set_api_key("OTHER_KEY", OTHER)
        store.set_api_key("OPENAI_API_KEY", OTHER)
        # Claude is active, with settings that no other login may get. As Freehand's page saves them, the id is not the name.
        active = {"provider": "claude", "model": "claude-opus-5-6", "request_extra": {"of": "claude"}}
        (self.home / "config.json").write_text(json.dumps({
            **active, "claude": {"program": "/nowhere", "config_dir": "/nowhere"}, "compaction": {"keep_recent_tokens": 0},
            "active_connection": "c0", "connections": {
                "c0": {"name": "claude", "config": active},
                "c1": {"name": "maker-key", "config": login("this", "THE_KEY", auth="api_key")},
                "c2": {"name": "maker-plan", "config": login("other", "OTHER_KEY", auth="api_key")},
                "c3": {"name": "unsaid", "config": login("other", "OTHER_KEY")},
                "c4": {"name": "auto", "config": login("other", "OTHER_KEY", auth="auto")},
                "c5": {"name": "twice", "config": login("other", "OTHER_KEY", auth="api_key")},
                "c6": {"name": "twice", "config": login("this", "THE_KEY", auth="api_key")},
                "c7": {"name": "gateway", "config": {"provider": "openai-responses", "auth": "chatgpt", "gateway": {
                    "api_base": f"{at}/other", "api_key_env": "OTHER_KEY"}}},
                "c8": {"name": "keyless", "config": login("this", "NO_KEY", auth="api_key")},
                "c9": {"name": "plan", "config": {"provider": "openai-responses", "auth": "chatgpt"}},
                "c10": {"name": "elsewhere", "config": login("this", None, auth="chatgpt")},
                "c11": {"name": "google", "config": login("this", None, auth="google")},
                "c12": {"name": "on-this-mac", "config": login("this", None, auth="none")},
                "c13": {"name": "mistyped", "config": login("this", "THE_KEY", auth="api_key", provider="openai_chat")},
                # Not one of these may ever begin: Freehand would ask a real service.
                **{f"at-{kind}-{how}": {"name": f"{kind} {how}", "config": {"provider": kind, "auth": how, "api_key_env": "THE_KEY", "model": "its-own"}}
                   for kind, how in NOWHERE}}}))
        (self.home / "models.json").write_text(json.dumps({"efforts": {"127.0.0.1": {"simple": "low max"}}}))

        # What stands in for security, outside the folder that is searched for the key.
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.mac = Path(tmp.name).resolve()
        self.security: str | None = None
        self.limit = 60.0

    def keychain(self, does: str) -> None:
        """From here on security is a script that notes how it was started and then does this."""
        self.security = str(self.mac / "security")
        Path(self.security).write_text(f"#!/bin/sh\necho \"$*\" >> '{self.mac}/started'\n{does}\n")
        Path(self.security).chmod(0o700)

    def started(self) -> list[str]:
        """How security was started since the last look."""
        file = self.mac / "started"
        lines = file.read_text().splitlines() if file.exists() else []
        file.unlink(missing_ok=True)
        return lines

    def freehand(self, text: str, *args: str, **env: str) -> subprocess.CompletedProcess[str]:
        program = [str(Path(os.environ["GUI2_TEST_BIN"]).with_name("gui2-freehand"))]
        if self.security:
            source = str(Path(session.__file__).resolve().parents[1])
            program = [sys.executable, "-I", "-B", "-c", STAND_IN, source, self.security, str(self.limit)]
        return subprocess.run([*program, "--model", "m", "--effort", "high", "-p", "-", "--json", *args], input=text, text=True,
                              capture_output=True, cwd=self.work, env={**self.env, **env}, timeout=120)

    def test_named_login_is_asked_and_its_key_stays_in_its_file(self) -> None:
        self.asked_with_the_key(["auth.json"])

    def test_key_of_the_keychain_is_read_once_a_turn_and_written_nowhere(self) -> None:
        # Protects the same for a key that only the keychain has. A read for each call would slow the work, and could ask the owner.
        auth.Store(self.home).set_api_key("THE_KEY", None)
        self.keychain(f"echo {KEY}")
        self.asked_with_the_key([])
        self.assertEqual(self.started(), ["find-generic-password -a gui2 -w -s THE_KEY"] * 4)       # 4 turns, 8 calls

    def asked_with_the_key(self, places: list[str]) -> None:
        # Protects who is asked and who pays, and the key. A setting of the active login that comes along, or a summary that
        # goes elsewhere, shows only on a bill. A key that is written down goes to another machine with the nightly copy.
        look = "env; ps -axwwo args 2>&1; true"         # what the commands of the agent can see
        self.answers = [{"content": None, "tool_calls": [{"id": "c1", "type": "function", "function": {
                            "name": "bash", "arguments": json.dumps({"command": look})}}]},
                        {"content": "first " * 2000}, {"content": "second"}, {"content": "the summary"}, {"content": "third"}]
        self.answers = [{"role": "assistant", **answer} for answer in self.answers]
        wrong = f"Incorrect API key provided: {KEY}, for "
        self.answers += [{"error": {"message": wrong + "the summary"}}, {"message": wrong + "the turn"},     # which is asked again
                         {"error": {"message": wrong + "the turn again"}}]
        said = [self.freehand("begin " * 2000, "--connection", "maker-key")]
        self.assertEqual(said[0].returncode, 0, said[0].stdout[-2000:] + said[0].stderr)
        sid = json.loads(said[0].stdout.splitlines()[0])["id"]
        said += [self.freehand("go on", "--resume", sid), self.freehand("and on", "--resume", sid, GUI2_COMPACT_AT="1")]
        refused = self.freehand("once more " * 2000, "--resume", sid, GUI2_COMPACT_AT="1")      # its summary too
        for one in said:
            self.assertIn(json.loads(one.stdout.splitlines()[-1])["status"], ("done", "replied"), one.stdout[-2000:] + one.stderr)
        self.assertEqual([(path, key) for path, key, _ in self.asked], [("/this/chat/completions", f"Bearer {KEY}")] * 8)
        self.assertEqual({(body["model"], body.get("of")) for _, _, body in self.asked}, {("m", None)})
        self.assertIn("the summary", json.dumps(self.asked[4][2]["messages"]))         # so the fourth was asked for it
        self.assertNotIn("second", json.dumps(self.asked[4][2]["messages"]))
        self.assertIn("FREEHAND_HOME=", json.dumps(self.asked[1][2]["messages"]))       # the look did see something
        self.assertEqual(json.loads((self.home / "sessions" / sid / "config.json").read_text())["connection"], "maker-key")
        for what in ("the summary", "the turn", *(["the turn again"] if places else [])):    # see the test of a refused key
            self.assertIn(f"Incorrect API key provided: [the key], for {what}", refused.stdout)
        files = [f for f in self.dir.rglob("*") if f.is_file()]
        self.assertTrue({"journal.jsonl", "transcript.json", "config.json"} <= {f.name for f in files})
        self.assertTrue(any("trace" in f.parts for f in files))
        self.assertEqual([f.name for f in files if KEY.encode() in f.read_bytes()], places)
        self.assertNotIn(KEY, "".join(o.stdout + o.stderr for o in [*said, refused]) + json.dumps([body for _, _, body in self.asked]))

    def test_a_refused_key_of_the_keychain_is_not_to_be_saved_in_a_file(self) -> None:
        # Protects where the owner keeps the key: saved with freehand login, it would stand in a file that counts first.
        store = auth.Store(self.home)
        store.set_api_key("THE_KEY", None)
        self.keychain(f"echo {KEY}")
        detail = "Incorrect API key provided: [the key]."
        today = f"127.0.0.1 did not accept the API key (HTTP 401): {detail} Check the key in $THE_KEY, or save a new one with `freehand login`."
        for where, status, text in (
                ("keychain", 401, "127.0.0.1 refused the key THE_KEY from the keychain. Put the right one there; do not save it with freehand login."),
                ("keychain", 402, f"127.0.0.1 says the account has no credit or quota left (HTTP 402): {detail}"),
                ("environment", 401, today), ("file", 401, today)):
            with self.subTest(where, status=status):
                store.set_api_key("THE_KEY", KEY if where == "file" else None)
                self.answers = [{"status": status, "error": {"message": f"Incorrect API key provided: {KEY}."}}]
                said = self.freehand("begin", "--connection", "maker-key", **({"THE_KEY": KEY} if where == "environment" else {}))
                last = json.loads(said.stdout.splitlines()[-1])
                self.assertEqual((said.returncode, last["status"], last["summary"]), (1, "stopped_unanswered", text))
                self.assertNotIn(KEY, said.stdout + said.stderr)
                self.assertEqual(len(self.started()), 1 if where == "keychain" else 0)
        self.assertEqual([key for _, key, _ in self.asked], [f"Bearer {KEY}"] * 4)

    def test_unclear_login_is_refused_before_anything_is_sent(self) -> None:
        # Protects the choice of who pays: Freehand itself would go to the active login, or take a plan or a key as it finds them.
        for name, reason in {"nobody": "GUI 2 has no login with the name nobody.", "": "GUI 2 has no login with the name .",
                             "c1": "GUI 2 has no login with the name c1.", "keyless": NO_KEY.format("keyless"),
                             **{n: f"The login {n} is not signed in." for n in ("plan", "elsewhere", "google")},
                             "twice": "There are 2 logins with the name 'twice'.",
                             **{n: f"The login {n} does not say whether it is a sign-in or a key." for n in ("unsaid", "auto", "gateway", "claude")},
                             "mistyped": "unknown provider 'openai_chat'; choose one of " + ", ".join(providers.PROVIDERS),
                             **{f"{kind} {how}": f"The login {kind} {how} does not say to which address it belongs." for kind, how in NOWHERE},
                             }.items():
            with self.subTest(name):
                said = self.freehand("begin", "--connection", name)
                self.refused(said, reason)
        # The nearest effort would do another thing than the order says, and GUI 2 would not know its conversation again.
        self.refused(self.freehand("begin", "--connection", "maker-key", "--model", "simple"), "simple takes the reasoning effort low, max.")
        self.assertEqual((self.asked, list(self.home.glob("sessions/*"))), ([], []))

    def refused(self, said: subprocess.CompletedProcess[str], reason: str) -> None:
        # GUI 2 reads the line on stdout as a start that failed. Without it the ticket would stand, with no reason told.
        self.assertEqual((said.returncode, json.loads(said.stdout), said.stderr.strip()),
                         (2, {"type": "result", "status": "error", "summary": reason}, reason))

    def test_a_login_that_is_gone_is_waited_for(self) -> None:
        # Unsigned, a later turn would still bring the maker the text, and nobody would see it. One that needs no login is asked.
        self.answers = [{"role": "assistant", "content": "ok"}] * 3
        for name in ("maker-key", "on-this-mac"):
            begun = self.freehand("begin", "--connection", name)
            self.assertEqual(begun.returncode, 0, begun.stdout[-2000:] + begun.stderr)
            auth.Store(self.home).path.unlink(missing_ok=True)
            last = json.loads(self.freehand("go on", "--resume", json.loads(begun.stdout.splitlines()[0])["id"]).stdout.splitlines()[-1])
            self.assertEqual((last["status"], last["summary"]), ("stopped_unanswered", NO_KEY.format("maker-key"))
                             if name == "maker-key" else ("replied", "ok"))
        self.assertEqual([key for _, key, _ in self.asked], [f"Bearer {KEY}", None, None])

    def test_a_keychain_that_does_not_give_the_key(self) -> None:
        # Protects the text of the order: unsigned it would reach the maker. And the turn: a security that hangs would hold it for good.
        self.answers = [{"role": "assistant", "content": "ok"}]
        begun = self.freehand("begin", "--connection", "maker-key")
        sid = json.loads(begun.stdout.splitlines()[0])["id"]
        auth.Store(self.home).set_api_key("THE_KEY", None)
        reason = NO_KEY.format("maker-key")
        for what, does, limit in (("none", None, 60), ("error", f"echo {KEY}; echo 'its own words' >&2; exit 44", 60), ("empty", "echo", 60),
                                  ("limit", "exec sleep 1000", 0.5)):
            with self.subTest(what):
                self.limit = limit
                if does is None:
                    self.security = str(self.mac / "nowhere")
                else:
                    self.keychain(does)
                self.refused(self.freehand("begin", "--connection", "maker-key"), reason)
                later = self.freehand("go on", "--resume", sid)
                last = json.loads(later.stdout.splitlines()[-1])
                self.assertEqual((last["status"], last["summary"]), ("stopped_unanswered", reason))
                self.assertNotIn("its own words", later.stdout + later.stderr)
                self.assertEqual(len(self.started()), 0 if does is None else 2)
        self.assertEqual((len(self.asked), [d.name for d in self.home.glob("sessions/*")]), (1, [sid]))

    def test_when_the_keychain_is_asked(self) -> None:
        # Protects the owner from windows of the keychain, and everybody else's work from its delays.
        store = auth.Store(self.home)
        store.set_api_key("THE_KEY", None)
        self.keychain(f"echo {KEY}")
        config = json.loads((self.home / "config.json").read_text())
        unnamed = {k: v for k, v in config["connections"]["c1"]["config"].items() if k != "model"}

        def signs(**overrides: Any) -> tuple[str | None, str] | str:
            """What the next two calls of a new conversation are signed with, or why not."""
            agent = Agent(session.create(self.work, interactive=False, overrides=overrides))
            agent.load_config()
            agent.provider = providers.get(agent.cfg["provider"])
            try:
                first = agent.credentials()
            except auth.NeedLogin as exc:
                return str(exc)
            self.assertEqual(agent.credentials(), first)
            return first
        with (patch.dict(os.environ, self.env), patch.dict(gui2.keychain, clear=True),
              patch.object(gui2, "SECURITY", [self.security, *gui2.SECURITY[1:]])):
            self.assertEqual(signs(), (None, "claude"))
            self.assertEqual(signs(**unnamed), (None, "none"))
            for name in ("plan", "elsewhere", "google"):
                self.assertEqual(signs(connection=name), f"The login {name} is not signed in.")
            self.assertEqual(signs(connection="on-this-mac"), (None, "none"))
            self.assertEqual(signs(connection="maker-plan"), (OTHER, "api_key"))
            self.assertEqual(self.started(), [])
            self.keychain("exit 1")
            self.assertEqual(signs(connection="maker-key"), NO_KEY.format("maker-key"))
            self.keychain(f"echo {KEY}")
            self.assertEqual(signs(connection="maker-key"), (KEY, "api_key"))
            self.assertEqual(len(self.started()), 2)                # once in vain, once for both calls
            store.set_api_key("THE_KEY", OTHER)
            self.assertEqual(signs(connection="maker-key"), (OTHER, "api_key"))
            self.assertEqual(self.started(), [])
