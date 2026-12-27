"""core-freehand as core/build.sh makes it, with a scripted Claude: test_turn.py BUILD. Each test has a HOME of its own."""
import contextlib
import hashlib
import http.server
import json
import os
import re
import signal
import socket
import subprocess
import sys
import tempfile
import threading
import time
import unittest
import uuid
from pathlib import Path

sys.path.append(str(Path(__file__).resolve().parent))
from test_fake_openai import INVALID_USER, LIMIT, REFUSED, Service, think  # noqa: E402

BUILD = Path(sys.argv.pop(1)).resolve()
FAKE = Path(__file__).resolve().with_name("fake_claude.py")


def say(text, **more):
    return {"content": [{"type": "text", "text": text}], "stop_reason": "end_turn", **more}


def call(*commands, **more):
    return {"content": [{"type": "tool_use", "id": f"toolu_{uuid.uuid4().hex}", "name": "mcp__freehand__bash",
                         "input": {"command": c}} for c in commands], "stop_reason": "tool_use", **more}


class Conversation(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.dir = Path(tmp.name).resolve()
        self.gui2, self.work = self.dir / "home/.local/share/gui2", self.dir / "work"
        self.agent("builder-43")
        for d in (self.gui2 / "claude", self.work):
            d.mkdir(parents=True)
        (self.gui2 / "claude/.credentials.json").touch()            # the scripted Claude looks only whether it is there
        program = self.gui2 / "claude-program"
        program.write_text(f"#!{sys.executable} -I\nimport runpy\n"
                           f"runpy.run_path({str(FAKE)!r}, {{'PROGRAM': __file__}}, '__main__')\n")
        program.chmod(0o700)
        self.answers, self.asked = [], []                           # what the model says next; when it was asked, and what
        test = self

        class Model(http.server.BaseHTTPRequestHandler):
            def log_message(self, *_):
                pass

            def do_POST(self):
                body = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
                test.asked.append((time.time(), json.dumps(body["messages"])))
                self.send_response(200)
                self.end_headers()
                answer = test.answers.pop(0)
                self.wfile.write(json.dumps(answer() if callable(answer) else answer).encode())
        server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Model)
        threading.Thread(target=server.serve_forever, daemon=True).start()
        self.addCleanup(server.server_close)
        self.addCleanup(server.shutdown)
        (self.gui2 / "api").write_text(f"http://127.0.0.1:{server.server_port}/")
        self.openai = Service(self)
        self.addCleanup(lambda: self.assertEqual(self.openai.wrong, []))
        self.addCleanup(self.openai.close)
        self.both = str(self.dir / "both")                          # core-freehand, with a stand-in for each maker
        self.openai.program(BUILD, Path(self.both))

    def agent(self, address):
        self.address = address
        self.session = Path("sessions", address.removeprefix("/"))  # where Go puts the front and mail
        self.talk = self.dir / "core/agents" / self.session
        (self.talk / "inbox").mkdir(parents=True)
        (self.talk / "front").write_text("the text of the role.")

    def tell(self, n, text):
        (self.talk / "inbox/new").write_text(text)
        (self.talk / "inbox/new").rename(self.talk / f"inbox/{n}")

    def start(self, program="core-freehand", stdin=None, stdout=subprocess.PIPE, setting=("claude-opus-5-6", "medium"), **more):
        """The line that Agents gives to Machines, which starts it as a process group of its own."""
        turn = subprocess.Popen(
            [program, *setting], cwd=self.work, start_new_session=True, text=True,
            stdin=stdin, stdout=stdout, stderr=subprocess.STDOUT, env={
                "HOME": str(self.dir / "home"), "USER": "local", "LOGNAME": "local", "CORE_HOME": str(self.dir / "core"),
                "PATH": f"{BUILD}:{os.environ['PATH']}", "CORE_AGENT": self.address,
                "FREEHAND_HOME": str(self.dir / "core/agents"), "CLAUDE_CODE_PROMPT_CACHE_TTL": "5m", **more})
        if turn.stdout:
            self.addCleanup(turn.stdout.close)
        self.addCleanup(turn.wait)
        self.addCleanup(lambda: turn.poll() is None and os.killpg(turn.pid, signal.SIGKILL))
        return turn

    def ends(self, turn, code, output):
        said, _ = turn.communicate(timeout=30)
        self.assertEqual((turn.returncode, said), (code, output))

    def comes(self, file):
        end = time.time() + 30
        while not file.exists():
            self.assertLess(time.time(), end, f"{file} did not come")
            time.sleep(0.02)


class Turn(Conversation):
    def test_messages_and_work_survive_a_kill(self):
        # Protects against a message or work that is lost, or heard or done twice, and nobody notices.
        self.agent("design/editor-43")
        words = {n: f"message number {n}." for n in (9, 10, 11, 12, 13)}
        self.tell(10, words[10])
        (self.work / "notes.md").write_text("behind the first order.")
        # The role supplies one document and one path. Two more documents are now just paths there.
        (self.work / "shared.md").write_text("shared path.")
        (self.work / "shadow").write_text("disk copy.")
        front = b"the role. newest copy."
        (self.talk / "front").write_bytes(front)
        paths = {"shared.md": [0, 0], "missing": [0, 0], "shadow": [0, 0]}
        (self.talk / "files").write_text("\n".join(paths))
        docs = json.dumps({"doc": [9, len(front)], **paths})
        (self.talk / "front.index").write_text(hashlib.sha256(front).hexdigest() + "\n" + docs)
        (self.talk / "inbox/9.files").write_text("notes.md\nshared.md")
        order = words[9] + " é."
        index = {"notes.md": [0, 0], "shared.md": [0, 0]}
        for name, body in (("doc", "old copy."), ("other", "only here."), ("missing", "the draft."), ("shadow", "order copy.")):
            start = len(order.encode())
            order += " " + body
            index[name] = [start, len(order.encode())]
        (self.talk / "inbox/9.index").write_text(json.dumps(index))
        self.tell(9, order)
        (self.work / "later").write_text(words[11])
        put = 'cp later "$FREEHAND_SESSION/inbox/new"; mv "$FREEHAND_SESSION/inbox/new" "$FREEHAND_SESSION/inbox/11"'
        self.answers = [call(put), call("echo x >> began; until test -e go; do sleep 0.02; done; echo x >> finished"),
                        say("All is done."), say("And more."), say("No", stop_reason="refusal")]
        turn = self.start()
        self.comes(self.work / "began")
        self.assertEqual({f.name for f in (self.talk / "inbox").iterdir()}, {"9.index", "9.files", "9.heard", "10.heard", "11.heard"})
        self.assertIn(words[9], self.asked[0][1])
        self.assertIn("behind the first order.", self.asked[0][1].split(words[9])[1].split(words[10])[0])
        self.assertNotIn(words[11], self.asked[0][1])
        self.assertIn(words[11], self.asked[1][1])                  # in the same turn, right after the command
        self.tell(12, words[12])
        os.killpg(turn.pid, signal.SIGKILL)
        self.ends(turn, -signal.SIGKILL, "")
        (self.work / "go").touch()
        self.comes(self.work / "finished")                          # the command has a session of its own

        self.ends(self.start(), 0, "All is done.\n")
        self.assertIn("this tool call has no result", self.asked[2][1])
        self.tell(13, words[13])
        self.ends(self.start(), 0, "And more.\n")
        self.ends(self.start(), 0, "And more.\n")                   # nothing is left, so Claude is not asked
        self.assertTrue((self.talk / "inbox/13.heard").exists())
        heard = self.asked[3][1]                                    # the whole conversation, as Claude has it
        self.assertEqual([heard.count(w) for w in words.values()], [1] * 5)
        for request in (self.asked[0][1], heard):
            for part in ("newest copy.", "shared path.", "only here.", "the draft.", "order copy.", "behind the first order."):
                self.assertEqual(request.count(part), 1, part)
            for part in ("old copy.", "missing: no such file", "disk copy."):
                self.assertNotIn(part, request)
        self.assertEqual(sorted(words.values(), key=heard.index), list(words.values()))
        self.tell(14, "one more.")
        self.ends(self.start(), 1, "the model's safety classifier declined this turn; nothing from that response was kept or run\n")
        self.assertEqual((self.work / "began").read_text(), "x\n")
        self.assertEqual(json.loads((self.talk / "config.json").read_text())["bash_timeout_s"], 660)

    def test_works_with_a_model_of_openai(self):
        # Protects the first role that gets such a model: until then no real use would show that its turns lose a message
        # or work, stop where they should wait, or say the wrong command. And the owner's money: a key in place of the
        # plan. Without a sign-in, and with one that does not allow the plan or is refused, the turn goes on by itself, and
        # the command it names gets the user out of that state. A plan that is used up ends it at the first refusal:
        # OpenAI wants no more requests then.
        def turn():
            return self.start(self.both, setting=("gpt-6-astra", "high"), OPENAI_API_KEY="secret-key")
        other = {"active": "me", "api_keys": {"OPENAI_API_KEY": "secret-key"}, "accounts": {"me": {
            "client_id": "c", "access_token": "secret-login", "refresh_token": "r", "expires_at": 1e11, "plan_usage": True}}}
        for folder in (self.dir / "core/agents", self.dir / "home/.freehand"):      # where Freehand itself would look
            folder.mkdir(exist_ok=True)
            (folder / "auth.json").write_text(json.dumps(other))
        (self.gui2 / "freehand").mkdir()
        (self.gui2 / "freehand/claude-plan-used-up-until").write_text(str(time.time() + 3600))      # not this maker's
        command = (f"Sign in with: FREEHAND_HOME={self.gui2}/chatgpt PYTHONPATH={BUILD}/freehand/src PYTHONUNBUFFERED=1 "
                   f"{sys.executable} -P -m freehand login")
        words = [f"message number {n}." for n in (1, 2, 3)]
        self.tell(1, words[0])
        self.answers = [think("I begin.", "echo x >> first", "echo x >> second; until test -e go; do sleep 0.02; done"),
                         REFUSED, REFUSED, think("I go on.", "echo x >> third", "echo the fourth"), LIMIT, think("All is done."),
                         INVALID_USER, INVALID_USER, think("And more.")]
        first = turn()
        self.assertEqual(first.stdout.readline(), f"ChatGPT is not signed in for the use of its plan. {command}\n")
        os.killpg(first.pid, signal.SIGKILL)                        # a turn says only once why it waits
        self.ends(first, -signal.SIGKILL, "")
        self.openai.sign_in(self.gui2 / "chatgpt", plan=False)
        first = turn()
        self.assertEqual(first.stdout.readline(),
                         f"ChatGPT is not signed in for the use of its plan. {command} --new-account\n")
        self.assertEqual(self.asked, [])
        self.openai.sign_in(self.gui2 / "chatgpt")
        self.comes(self.work / "second")
        self.tell(2, words[1])
        os.killpg(first.pid, signal.SIGKILL)
        self.ends(first, -signal.SIGKILL, "")
        (self.work / "go").touch()

        self.ends(turn(), 1, f"ChatGPT refused the sign-in (The sign-in has ended.). {command}\n"
                  "127.0.0.1 is limiting requests from this account (HTTP 429): The plan is used up.\n")
        self.assertEqual(len(self.answers), 4)                      # it was asked once, and not again
        self.ends(turn(), 0, "All is done.\n")
        self.tell(3, words[2])
        self.ends(turn(), 0, f"ChatGPT refused the sign-in (The user is not valid.). {command}\nAnd more.\n")
        self.ends(turn(), 0, "And more.\n")                         # nothing is left, so nobody is asked
        self.assertEqual(self.openai.models, [("gpt-6-astra", "high")] * 4)
        parts = [words[0], "I begin.", words[1], "I go on.", "the fourth\\n", "All is done.", words[2]]
        heard = self.asked[3][1]
        self.assertEqual([heard.count(p) for p in parts], [1] * len(parts))
        self.assertEqual(sorted(parts, key=heard.index), parts)
        self.assertEqual([heard.count(p) for p in ("this tool call has no result", "sealed ")], [2, 3])
        self.assertEqual([(self.work / f).read_text() for f in ("first", "second", "third")], ["x\n"] * 3)
        journal = [json.loads(line) for line in (self.talk / "log/journal.jsonl").read_text().splitlines()]
        self.assertEqual([[e[k] for k in ("model", "input_tokens", "cached_tokens", "cache_write_tokens")] for e in journal
                          if e["kind"] == "model_call"], [["gpt-6-astra", 1000, 700, 200]] * 4)
        self.assertFalse((self.dir / "core/agents/no-login").exists())      # it would say that Claude's login is gone

    def test_works_with_astra_through_the_router(self):
        # Protects the first role that gets this model: until then no real use would show that its turns lose a message
        # or work, that another model answers in its place, or that a refusal for seconds ends them. Protects every other
        # role from it: a refusal of the router must not pass for Claude's used-up plan or its lost login. And the login,
        # which goes to this one address alone.
        def turn():
            return self.start(self.both, setting=("claude-gpt-6-3-astra", "high"), ANTHROPIC_BASE_URL="http://elsewhere")

        def refusal(status, kind, words):
            return {"failed": "429", "words": f"API Error: {words}", "more": {"error": kind},
                    "limits": [{"status": "rejected"}], "ending": {"api_error_status": status}}
        login, shared = self.gui2 / "claude/.credentials.json", self.gui2 / "freehand/claude-plan-used-up-until"
        login.write_text("secret-login")
        shared.parent.mkdir()
        shared.write_text(until := str(time.time() + 3600))
        words = [f"message number {n}." for n in range(1, 4)]
        paid = [{"status": "allowed", "isUsingOverage": True, "resetsAt": time.time() + 7200}]
        busy = "Server is temporarily limiting requests (not your usage limit) · Rate limit exceeded (retry after 32s)"
        usage = {"input_tokens": 72_000, "cache_read_input_tokens": 200_000}
        self.tell(1, words[0])
        self.answers = [call("echo x >> first", limits=paid), call("echo x >> second; until test -e go; do sleep 0.02; done"),
                        refusal(429, "rate_limit", busy), refusal(429, "rate_limit", busy.replace("32", "60")),
                        call("echo x >> third", model="gpt-6.3-astra"), say("All is done.", usage=usage),
                        say("And more.", usage={**usage, "input_tokens": 72_001})]
        first = turn()
        self.comes(self.work / "second")
        self.tell(2, words[1])
        os.killpg(first.pid, signal.SIGKILL)
        self.ends(first, -signal.SIGKILL, "")
        (self.work / "go").touch()
        self.ends(turn(), 0, f"API Error: {busy}\nAll is done.\n")
        self.tell(3, words[2])
        self.ends(turn(), 0, "And more.\n")
        parts = [*words[:2], "All is done.", words[2]]
        heard = self.asked[-1][1]
        self.assertEqual([heard.count(p) for p in parts], [1] * len(parts))
        self.assertEqual(sorted(parts, key=heard.index), parts)
        self.assertEqual([(self.work / f).read_text() for f in ("first", "second", "third")], ["x\n"] * 3)

        # The program reports Claude's cost. The journal needs Astra's, for the whole call above 272,000 inputs.
        journal = [json.loads(line) for line in (self.talk / "log/journal.jsonl").read_text().splitlines()]
        self.assertEqual([e["cost_usd"] for e in journal if e["kind"] == "model_call"][-2:],
                         [(72_000 * 8 + 200_000 * 0.40 + 9 * 40) / 1e6, (72_001 * 16 + 200_000 * 0.80 + 9 * 60) / 1e6])

        router = "All accounts are cooling down."
        for n, (status, kind, *after) in enumerate((
                (400, "invalid_request"), (401, "authentication_failed"), (403, "oauth_org_not_allowed"), (408, "unknown"),
                (429, "billing_error"), (429, "rate_limit"), (503, "server_error"),
                (429, "rate_limit", 61), (429, "rate_limit", 7200), (503, "server_error", 32)), 4):
            with self.subTest(status=status, kind=kind, after=after):
                self.tell(n, "go on.")
                asked = len(self.asked)
                refused_with = f"{status} " + "".join(f"(retry after {s}s) " for s in after) + router
                self.answers = [refusal(status, kind, refused_with)]
                said, _ = (refused := turn()).communicate(timeout=30)
                self.assertEqual((refused.returncode, len(self.asked) - asked), (1, 1), said)
                self.assertRegex(said, rf"^127\.0\.0\.1 [^\n]*: API Error: {re.escape(refused_with)}\n$")
                self.assertNotRegex(said, "auth login|key")
        for other in ("claude-opus-5-6", "claude-gpt-6-3-astra-mini"):
            self.tell(n := n + 1, "go on.")
            self.answers = [say("from another", model=other)]
            said, _ = turn().communicate(timeout=30)
            self.assertIn(f"{other} answered instead of claude-gpt-6-3-astra", said)
        self.assertNotIn("from another", (self.talk / "transcript.json").read_text())

        self.assertEqual(shared.read_text(), until)
        self.assertFalse((self.dir / "core/agents/no-login").exists())
        config = self.talk / "config.json"
        self.assertEqual(json.loads(config.read_text())["context_window"], 272_000)
        shared.unlink()
        config.unlink()                                             # as after a summary, the model is the role's again
        self.answers = [say("Not through the router.")]
        self.ends(self.start(setting=("claude-gpt-6-3-astra-mini", "high")), 0, "Not through the router.\n")
        runs = [json.loads(line) for line in (self.gui2 / "runs.jsonl").read_text().splitlines()]
        self.assertEqual(len(runs), len(self.asked))
        self.assertNotIn("ANTHROPIC_BASE_URL", runs.pop()["env"])
        self.assertEqual({(r["argv"][r["argv"].index("--model") + 1], r["env"]["ANTHROPIC_BASE_URL"], r["env"]["CLAUDE_CONFIG_DIR"])
                          for r in runs}, {("claude-gpt-6-3-astra", "http://127.0.0.1:8328", str(login.parent))})
        holds = [f for f in self.dir.rglob("*") if f.is_file() and b"secret-login" in f.read_bytes()]
        self.assertEqual((holds, str(self.asked).count("secret-login")), ([login], 0))

    def test_begins_with_its_order_and_the_files_it_names(self):
        # Protects against an agent that works without its order or a file of it, and says nothing.
        parts = ["the text of the role.", "the order.", "the file, first line.\\nits last line."]
        (self.work / "docs").mkdir()
        (self.work / "docs/named.md").write_text(parts[2].replace("\\n", "\n"))
        (self.talk / "files").write_text("docs/named.md")
        (self.talk / "front").write_text("\n\n".join(parts[:2]))
        (self.talk / "inbox").rmdir()                               # nobody has told it anything yet
        self.answers = [lambda: os.killpg(turn.pid, signal.SIGKILL) or say("Nobody hears this."), say("All is done.")]
        turn = self.start()
        self.ends(turn, -signal.SIGKILL, "")
        self.ends(self.start(), 0, "All is done.\n")
        self.assertEqual([[asked.count(p) for p in parts] for _, asked in self.asked], [[1] * 3] * 2)
        self.assertEqual(sorted(parts, key=self.asked[0][1].index), parts)

    def test_git_of_a_command_waits_for_its_tidying(self):
        # Protects this Mac: tidying that nobody waits for goes on after the turn and piles up until the memory is full.
        commit = "git -c user.name=a -c user.email=a@localhost commit -q --allow-empty -m x"
        look = f"GIT_TRACE=1 {commit} 2>&1 | grep -o 'git maintenance run.*'"
        for n, box in enumerate(([], ["env"])):
            self.tell(n + 1, "go on.")
            self.answers = [call(f"git init -q repo-{n} && cd repo-{n} && {look}"), say("All is done.")]
            self.ends(self.start(CORE_BOX=json.dumps(box)), 0, "All is done.\n")
            said = self.asked[-1][1].split("go on.")[-1]
            self.assertRegex(said, "git maintenance run [^\"]*--no-detach")
            self.assertNotIn(" --detach", said)

    def test_only_the_commands_are_in_the_box(self):
        # Protects the user's files from a command or an order that gets past the box, and the login from being in it:
        # with real use only a slip that does harm would show it.
        box = self.dir / "box"
        box.write_text(f'#!/bin/sh\necho "$1" >> {self.dir}/boxed\ncase $* in *shut*) exit 1;; esac\nIN_BOX=yes exec "$@"\n')
        box.chmod(0o700)
        (self.work / "shut").write_text("nobody may read this")
        (self.work / "open").write_text("this is open")
        (self.talk / "files").write_text("shut\nopen")
        which = 'echo "its ssh: $(command -v ssh || echo none)"'
        self.answers = [call('echo "in the box: $IN_BOX, words: [$CORE_BOX]"; ' + which), say("All is done."),
                        call(which), say("All is done.")]
        self.ends(self.start(CORE_BOX=json.dumps([str(box)])), 0, "All is done.\n")
        self.assertIn("in the box: yes, words: []", self.asked[1][1])
        self.assertIn("this is open", self.asked[0][1])
        self.assertIn("shut: no such file, or it is shut to you, at the start", self.asked[0][1])
        self.assertNotIn("nobody may read this", self.asked[0][1])
        self.assertEqual([Path(w).name for w in (self.dir / "boxed").read_text().split()], ["ls", "cat", "cat", "bash"])
        self.assertRegex(self.asked[1][1], "its ssh: /[^ ]*/in-box/ssh")            # the system's fails in the box
        self.tell(9, "once more, without a box.")
        self.ends(self.start(), 0, "All is done.\n")
        self.assertEqual(self.asked[3][1].count("/in-box/ssh"), 1)

    def test_only_a_list_of_the_login_shell_goes_into_the_box(self):
        # Protects a key in the user's profile: in the environment of a command, or in a log because the profile fails, it
        # gets to the model service, and nobody notices.
        box, profile = self.dir / "box", self.dir / "home/.profile"
        box.write_text('#!/bin/sh\necho "$@" >> "$0ed"\nexec "$@"\n')
        box.chmod(0o700)
        sets = "echo made-up-key; echo made-up-key >&2\nexport A_KEY=made-up-key LC_TIME=C PATH=/from/profile:$PATH\n"
        look = 'echo "[$PATH] [$LC_TIME] [$A_KEY] [$CORE_AGENT]"; shopt login_shell; env; command -v ssh'
        for n, (ends, path, time_, said) in enumerate((
                ("", "/from/profile:", "C", ""),
                ("exit 3\n", str(BUILD), "", "The login shell fails, so commands do without what it sets.\n"))):
            profile.write_text(sets + ends)
            self.tell(n + 1, "go on.")
            self.answers = [call(look), say("All is done.")]
            self.ends(self.start(CORE_BOX=json.dumps([str(box)])), 0, said + "All is done.\n")
            self.assertRegex(self.asked[-1][1].split("go on.")[-1],
                             rf"\[[^ ]*/in-box:{path}[^ ]*\] \[{time_}\] \[\] \[builder-43\]\\+nlogin_shell +\\+toff.*/in-box/ssh")
        self.assertNotIn("/from/profile", (self.dir / "boxed").read_text())     # everybody can see a command line
        profile.unlink()
        for file in self.dir.rglob("*"):
            if file.is_file():
                self.assertNotIn(b"made-up-key", file.read_bytes(), file)

    def test_commands_use_a_key_that_they_cannot_read(self):
        # Protects the user's key to the pool: a way for it into the conversation, or to another machine that takes it, and
        # an ssh-agent that stays when its turn is over, show themselves to nobody.
        there, me = self.dir / "there", subprocess.run(["id", "-un"], capture_output=True, text=True).stdout.strip()
        shut = self.dir / "home/.ssh"
        there.mkdir()
        shut.mkdir()
        key, settings, ports = shut / "key", "", {}
        for file in (key, there / "one", there / "two"):
            subprocess.run(["ssh-keygen", "-qt", "ed25519", "-N", "", "-C", file.name, "-f", file], check=True)
        for name in ("one", "two"):                                 # both take the key; only one is of the pool
            with socket.create_server(("127.0.0.1", 0)) as free:
                ports[name] = free.getsockname()[1]
            (there / f"{name}.conf").write_text(
                f"Port {ports[name]}\nListenAddress 127.0.0.1\nHostKey {there / name}\nPidFile {there / name}.pid\n"
                f"AuthorizedKeysFile {key}.pub\nStrictModes no\nPasswordAuthentication no\n"
                "KbdInteractiveAuthentication no\nSubsystem sftp internal-sftp\n")
            server = subprocess.Popen(["/usr/sbin/sshd", "-D", "-f", there / f"{name}.conf"], stderr=subprocess.DEVNULL)
            self.addCleanup(server.wait)
            self.addCleanup(server.terminate)
            self.comes(there / f"{name}.pid")
            with (shut / "known").open("a") as known:
                known.write(f"{name} {(there / name).with_suffix(".pub").read_text()}")
            settings += (f"Host {name}\nHostName 127.0.0.1\nPort {ports[name]}\nUser {me}\nHostKeyAlias {name}\n"
                         f"IdentityFile {key}\nIdentityAgent none\nUserKnownHostsFile {shut / "known"}\n"
                         "ConnectTimeout 9\nServerAliveInterval 31\nBatchMode yes\n")
        (shut / "config").write_text(settings)
        users, box = self.dir / "bin/ssh", self.dir / "box"         # ssh goes by the real home, whatever HOME says
        users.parent.mkdir()
        users.write_text(f'#!/bin/sh\nexec /usr/bin/ssh -F {shut / "config"} "$@"\n')
        beside = self.dir / "core/agents/ssh"                       # for writing the box opens only self.talk of agents
        box.write_text('#!/bin/sh\ncase $* in */.ssh) exit 1;;\n'
                       f'*SSH_CONFIG*) test ! -e {beside} || chmod -R a-w {beside};; esac\nexec "$@"\n')
        self.addCleanup(lambda: beside.exists() and subprocess.run(["chmod", "-R", "u+w", beside]))
        users.chmod(0o700)
        box.chmod(0o700)
        self.assertEqual(subprocess.run([users, "two", "echo", "yes"], capture_output=True, text=True).stdout, "yes\n")
        (self.dir / "core/machines").mkdir()
        (self.dir / "core/machines/machines.json").write_text('{"one": {}, "here": {}}')
        subprocess.run(["git", "init", "-q", "--bare", there / "repository"], check=True)
        ways = [f"ssh one echo by-ssh > {there}/a; cat {there}/a", f"scp -q {there}/a one:{there}/b && echo by-scp",
                f"rsync {there}/a one:{there}/c && echo by-rsync", f"git ls-remote one:{there}/repository && echo by-git"]
        other = (f"ssh -o HostName=127.0.0.1 -o Port={ports["two"]} -o HostKeyAlias=two -o StrictHostKeyChecking=no "
                 "two echo by-another; echo ended $?")
        # Whoever writes the config or lays a link there decides what the key may do, or has a turn write a shut file.
        change = ('echo "# x" >> "$CORE_SSH_CONFIG" || echo refused-file; ln -s x "$(dirname "$CORE_SSH_CONFIG")/y" || '
                  "echo refused-link; ssh -G one | grep -cxE 'connecttimeout 9|serveraliveinterval 31|batchmode yes'")
        sock = self.talk / "ssh-turn.sock"

        def nobody_listens():
            end = time.time() + 5
            with contextlib.suppress(ConnectionRefusedError):       # the socket itself stays until the next turn
                while True:
                    self.assertLess(time.time(), end, "the ssh-agent outlives its turn")
                    with socket.socket(socket.AF_UNIX) as asks:
                        asks.connect(str(sock))
                    time.sleep(0.02)
        more = {"CORE_BOX": json.dumps([str(box)]), "PATH": f"{BUILD}:{users.parent}:{os.environ['PATH']}"}
        self.answers = [call("touch began; sleep 30"), call("; ".join(ways)), call(other), call(change),
                        say("All is done.")]
        turn = self.start(**more)
        self.comes(self.work / "began")
        os.killpg(turn.pid, signal.SIGKILL)
        self.ends(turn, -signal.SIGKILL, "")
        nobody_listens()
        turn = self.start(**more)
        self.ends(turn, 0, "All is done.\n")
        for way in ("by-ssh", "by-scp", "by-rsync", "by-git"):
            self.assertIn(f"{way}\\n", self.asked[2][1])
        self.assertIn("Permission denied (publickey)", self.asked[3][1])
        self.assertIn("ended 255", self.asked[3][1])
        self.assertRegex(self.asked[4][1], r"refused-file\\n.*refused-link\\n.*\\n3\\n")
        os.killpg(turn.pid, signal.SIGKILL)                         # as the holder does when a turn has ended
        nobody_listens()
        secret = key.read_text().splitlines()[-3].encode()           # the first lines are the same in every key
        for file in self.dir.rglob("*"):
            if file.is_file() and file != key:
                self.assertNotIn(secret, file.read_bytes(), file)

    def test_goes_on_with_a_conversation_of_another_maker(self):
        # Protects the work of an agent whose role gets another maker's model: a text, a call or a result that is lost or
        # doubled on the way to Claude's form or back, also after a break or from a file in two forms, and nobody
        # notices. And the plan: once the conversation has been shortened, the model of its role goes on.
        def message(role, kind, text):
            return {"type": "message", "role": role, "content": [{"type": kind, "text": text}]}

        def files():
            return [json.loads(f.read_text())["items"] for f in (good, transcript)]
        summary = message("user", "input_text", "The conversation history before this point was compacted into the "
                          "following summary:\n\n<summary>\n## Goal\nthe summary.\n</summary>")
        old = [summary, message("user", "input_text", "the inbox message."),
               {"type": "reasoning", "id": "rs_1", "summary": [{"type": "summary_text", "text": "the thinking."}],
                "encrypted_content": "the secret thinking."},
               {**message("assistant", "output_text", "the first text."), "id": "msg_1"},
               *({"type": "function_call", "id": f"fc_{n}", "call_id": f"call|{n}", "name": "bash",
                  "arguments": json.dumps({"command": f"command {n}."})} for n in (1, 2)),
               *({"type": "function_call_output", "call_id": f"call|{n}", "output": f"result {n}."} for n in (1, 2)),
               message("developer", "input_text", "the status line."), message("assistant", "output_text", "the last text.")]
        good, transcript = self.talk / ".state/transcript.last_good.json", self.talk / "transcript.json"
        good.parent.mkdir()
        good.write_text(json.dumps({"items": old[:-1]}))
        transcript.write_text(json.dumps({"items": old}))
        (self.talk / ".state/meta.json").write_text(json.dumps({"turn": 2, "status": "done", "transcript_edit_pending": True}))
        (self.talk / "config.json").write_text(json.dumps({
            "provider": "openai-responses", "model": "gpt-6-astra", "reasoning_effort": "xhigh",
            "summary": "of an earlier one"}))
        self.ends(self.start(), 0, "the last text.\n")
        self.assertEqual(files(), [old[:-1], old])                  # nothing to do, so nothing has changed

        self.tell(1, "message number 1.")
        in_the_way = self.talk / "transcript.json.tmp"
        in_the_way.mkdir()                                          # it breaks off where one file has the new form
        said, _ = self.start().communicate(timeout=30)
        self.assertIn("IsADirectoryError", said)
        self.assertFalse(any("type" in i for i in files()[0]))
        self.assertEqual((files()[1], self.asked), (old, []))
        in_the_way.rmdir()

        self.answers = [say("Done."), say("And more.")]
        self.ends(self.start(), 0, "Done.\n")
        self.tell(2, "message number 2.")
        self.ends(self.start(), 0, "And more.\n")                   # in the same session, or the scripted Claude refuses
        parts = ["the summary.", "the inbox message.", "the first text.", "command 1.", "command 2.", "result 1.", "result 2.",
                 "the status line.", "the last text.", "message number 1.", "Done.", "message number 2."]
        for (_, asked), heard in zip(self.asked, (parts[:-2], parts), strict=True):
            self.assertEqual([asked.count(p) for p in heard], [1] * len(heard))
            self.assertEqual(sorted(heard, key=asked.index), heard)
            self.assertNotIn("thinking.", asked)
        config = json.loads((self.talk / "config.json").read_text())
        self.assertEqual([config[k] for k in ("provider", "model", "reasoning_effort")], ["claude", "claude-opus-5-6", "medium"])

        (self.talk / "config.json").write_text(json.dumps({**config, "summary": "of an earlier one"}))
        self.openai.sign_in(self.gui2 / "chatgpt")
        self.tell(3, "message number 3.")
        before = files()
        in_the_way.mkdir()                                          # config.json names the new maker, and it breaks off
        said, _ = self.start(self.both, setting=("gpt-6-astra", "high")).communicate(timeout=30)
        self.assertIn("IsADirectoryError", said)
        self.assertEqual(json.loads((self.talk / "config.json").read_text())["model"], "gpt-6-astra")
        self.assertEqual((files()[1], len(self.asked)), (before[1], 2))
        in_the_way.rmdir()
        self.answers = [think("Back again.")]
        self.ends(self.start(self.both, setting=("gpt-6-astra", "high")), 0, "Back again.\n")
        parts += ["And more.", "message number 3."]
        heard = self.asked[2][1]
        self.assertEqual([heard.count(p) for p in parts], [1] * len(parts))
        self.assertEqual(sorted(parts, key=heard.index), parts)
        self.assertEqual(self.openai.models, [("gpt-6-astra", "high")])

        both = json.dumps({"items": [*old, *before[1]]})
        transcript.write_text(both)
        self.tell(4, "message number 4.")
        self.ends(self.start(), 1, "The conversation is in a form that Freehand cannot convert.\n")
        self.assertEqual((transcript.read_text(), len(self.asked)), (both, 3))

    def test_a_used_up_plan_costs_nothing(self):
        # Protects the owner's money: paid credits are used after a used-up plan, or a key instead of the plan, and only
        # the bill would show it.
        shared = self.gui2 / "freehand/claude-plan-used-up-until"
        until = [time.time() + 3]
        self.answers = [call("echo one"), say("All is done.")]
        shared.parent.mkdir()
        shared.write_text(str(until[0]))                            # as today's program writes it
        self.tell(1, "message number 1.")
        turn = self.start(ANTHROPIC_API_KEY="secret-key", ANTHROPIC_AUTH_TOKEN="secret-token",
                          CLAUDE_CODE_OAUTH_TOKEN="secret-login", ANTHROPIC_BASE_URL="http://secret")
        until.append(int(until[0]) + 3)                             # and the first answer has used paid credits
        self.answers[0]["limits"] = [{"status": "allowed", "isUsingOverage": True, "resetsAt": until[1]}]
        waits = [f"The plan is used up until {time.strftime('%H:%M on %B %d', time.localtime(t))}. "
                 "Until then an answer would use paid credits, so Claude is not asked.\n" for t in until]
        self.ends(turn, 0, "".join(waits) + "All is done.\n")
        self.assertEqual(float(shared.read_text()), until[1])
        runs = (self.gui2 / "runs.jsonl").read_text()
        self.assertEqual((len(self.asked), len(runs.splitlines())), (2, 2))     # each start of the program asks
        for (asked, _), t in zip(self.asked, until):
            self.assertGreater(asked, t)
        self.assertNotIn("secret", runs)


if __name__ == "__main__":
    unittest.main()
