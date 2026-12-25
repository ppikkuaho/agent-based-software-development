"""maker.py BUILD: a ticket built by a model of another maker, which is a scripted service of this trial, so no call leaves this
Mac. Its entry has a Maker and no Sandbox. While .gui2 is on main the service gets nothing; after that the ticket is built, in the
sandbox, waits while the service answers nobody for three reasons, stops when the service refuses the request itself, which the
coordinator hears with the reason, and is merged after a conflict. Before that .gui2 comes onto main once more, and it gets that main
only when .gui2 is gone. A second model has an effort that the service does not have. The login is of the kind openai-chat, where
Freehand sends no effort for this model by itself: its request_extra has it, and every request must. At the end everything that the
service got is searched for names and for what was before. The key is only in a keychain of the trial's home; the sandbox does not get
at it, and no file or output has it. It needs BUILD and macOS, and four to eight minutes, most of it
waiting for the look once a minute."""
import contextlib
import http.server
import json
import re
import shlex
import shutil
import subprocess
import sys
import threading
import unicodedata

SANDBOX = True
from kit import HERE, answer, command, planning, trial  # noqa: E402

MODEL, WITHOUT, MAKER, KEY = "muse-ember-1.1", "muse-simple", "scripted-key", "sk-of-this-trial"
PAPERS = f"The project's own papers (.gui2) are committed on main and would go to {MAKER}"
AUTHOR, ADDRESS = "Väinö Mäki", "vmaki@example.org"
PAPER = "only for the project itself"                    # a line in .gui2
BEFORE = ["an earlier text", "an earlier message"]      # of a file and of a commit
got, refusals, seen = [], [], {}
state = {"case": None}
CASES = {"the plan is used up": (429, {"error": {"code": "insufficient_quota", "message": "You have used up your plan"}}),
         "the key is not valid": (401, {"error": {"message": f"Incorrect API key provided: {KEY}"}}),
         "it does not answer": None}
REFUSED = "the model is not in the plan"


class Service(http.server.BaseHTTPRequestHandler):
    def log_message(self, *_):
        pass

    def do_POST(self):
        asked = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
        got.append({"path": self.path, "headers": dict(self.headers), "body": asked})
        status, data = 200, None
        if state["case"]:
            refusals.append(state["case"])
            status, data = (CASES | {REFUSED: (403, {"error": {"message": f"{KEY} has no such model"}})})[state["case"]]
        else:
            data = t.chat(asked)
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.end_headers()
        self.wfile.write(json.dumps(data).encode())


def serve(port=0):
    server = http.server.ThreadingHTTPServer(("127.0.0.1", port), Service)
    threading.Thread(target=server.serve_forever, daemon=True).start()
    return server


def planner(order):
    told = yield command(f"gui2 plan record {HERE}", Job=order["Job"], Output=order["Output"], Release=order["Release"], Verification="v",
                         Tickets=[{"Ticket": x, "Stage": "s", "Title": x, "Description": "d", "Size": "small"} for x in ("made", "other", "effort")])
    plan = answer(told)["Revision"]
    told = ""
    for ticket, more in (("made", {"Model": MODEL, "Effort": "low"}), ("made", {"Model": MODEL}), ("effort", {"Model": WITHOUT}), ("other", {})):
        said = yield command(f"gui2 plan detail {HERE}", Ticket=ticket, Plans=[plan], Goal=f"g for {AUTHOR}", Boundaries="b", Sources="s",
                             Verification="v", Files=["notes.txt"], **more)
        if more.get("Effort"):
            assert f"{MODEL} builds here at high, medium. Use one of these, or give Effort empty." in said, said
        else:
            answer(said)
        told += said
    while True:
        for number in re.findall(r"^(?:.* hook additional context: )?\[Agent message from .* · message (\d+)", told, re.M):
            seen["asked"] = number
            while state["case"] != seen["next"]:        # so the answer finds the service as it has to be
                yield "sleep 0.2"
            yield f"echo 'It says heron, {AUTHOR}.' | gui2 message reply {number}"
        told = yield


def implementer(order):
    if order["Ticket"] == "other":                      # by Claude: what the other one is in conflict with
        yield f"until test -e '{t.folder}/go' 2>/dev/null || test -n \"$GUI2_DOOR\"; do sleep 0.1; done"
        while "conflict" not in seen:
            yield "sleep 0.5"
        yield "sed -i '' 's/^now.*/now theirs/' notes.txt; git commit -qam 'other says theirs'"
        assert (yield from t.way.hand_in())
        return
    assert order["Ticket"] == "made", order["Ticket"]
    told = yield f"cat notes.txt; git log --format='%an %ae %s'; ls {t.home}; cat {t.records()}/settings.json; test -n \"$GUI2_DOOR\" && echo inside"
    assert told.count("Operation not permitted") == 2 and "\ninside" in told, told
    [line] = re.findall(r"^by .*$", told, re.M)
    told = yield f"{ask_keychain()}; echo ended with $?"
    assert KEY not in told and re.search(r"^ended with [1-9]", told, re.M), told
    seen["closed"] = True
    told = yield "id -un; id -F; scutil --get ComputerName; scutil --get LocalHostName; hostname; dscl . -list /Users; git log -p | head -50; git show HEAD^"
    yield f"cat > notes.txt <<'END'\n{line}\nnow mine\nEND\ngit commit -qam 'made says mine'"
    for case in CASES:
        seen["next"] = case
        answer((yield "echo 'What does it say?' | gui2 message send planner"))
        told = yield "dev wait"
        while "It says heron" not in told:
            told = yield
        seen[case] = True
    while "refuse" not in seen:
        yield "sleep 0.5"
    yield "echo the next call is refused"
    seen["conflict"] = True
    while "theirs" not in seen:
        yield "sleep 0.5"
    told = answer((yield command("dev submit", Changes="c", Verification="v")))
    assert told["Conflicts"] == ["notes.txt"] and "Main" not in told and told["Reason"].startswith(PAPERS), told
    seen["withheld"] = True
    while "gone" not in seen:
        yield "sleep 0.5"
    told = answer((yield command("dev submit", Changes="c", Verification="v")))
    assert told["Conflicts"] == ["notes.txt"] and "Reason" not in told, told
    yield f"git merge -q {told['Main']}; head .gui2/*; git log --all --format=%H -- .gui2; git log --format='%an %ae %s'; cat notes.txt; cat > notes.txt <<'END'\n{line}\nnow both\nEND\ngit commit -qam 'made says both'"
    assert (yield from t.way.hand_in())


def keychain():
    return t.home / "Library/Keychains/login.keychain-db"


def ask_keychain():
    return shlex.join(["/usr/bin/security", "find-generic-password", "-a", "gui2", "-s", "THE_KEY", "-w", str(keychain())])


def texts(value):
    if isinstance(value, str):
        yield value
        with contextlib.suppress(ValueError):           # the arguments of a call are JSON again
            if value.startswith("{"):
                yield from texts(json.loads(value))
    elif isinstance(value, (list, dict)):
        for v in value if isinstance(value, list) else [*value, *value.values()]:
            yield from texts(v)


def says(program, *args):
    return subprocess.run([program, *args], capture_output=True, text=True).stdout.strip()


ROLES = planning([{"Stage": "s", "Criteria": "c"}], [])
with trial(sys.argv[1], ROLES | {"planner": planner, "implementer": implementer}) as t:
    service = serve()
    port = service.server_port
    login = {"provider": "openai-chat", "api_base": f"http://127.0.0.1:{port}/v1", "api_key_env": "THE_KEY", "auth": "api_key", "model": "its-own",
             "request_extra": {"reasoning_effort": "high"}}
    config = json.loads((t.freehand / "config.json").read_text())
    (t.freehand / "config.json").write_text(json.dumps(config | {"active_connection": "c0", "connections": {
        "c0": {"name": "claude", "config": {"provider": "claude"}}, "c1": {"name": MAKER, "config": login}}}))
    # Only with the trial's HOME, as t.run has it, and never locked: a read would open a window on the owner's screen.
    keychain().parent.mkdir(parents=True)
    t.run("/usr/bin/security", "create-keychain", "-p", "", keychain())
    t.search(keychain())
    t.run("/usr/bin/security", "set-keychain-settings", keychain())     # without options it does not lock itself
    t.run("/usr/bin/security", "add-generic-password", "-a", "gui2", "-s", "THE_KEY", "-w", KEY, keychain())
    assert t.run("sh", "-c", ask_keychain()) == KEY
    (t.freehand / "models.json").write_text(json.dumps({"efforts": {"127.0.0.1": {WITHOUT: "low high"}}}))
    t.git("config", "user.name", AUTHOR)
    t.git("config", "user.email", ADDRESS)
    for text, message in (BEFORE, ("now", "notes")):
        (t.project / "notes.txt").write_text(f"by {AUTHOR}, {ADDRESS}\n{text}\n")
        t.git("add", "notes.txt")
        t.git("commit", "-qm", message)
    (t.project / ".gui2/trial.md").write_text(PAPER + "\n")
    t.git("add", "-f", ".gui2")
    t.git("commit", "-qm", "the papers")
    t.begin(implementers=3)
    path = t.records() / "settings.json"
    path.write_text(json.dumps(json.loads(path.read_text()) | {"Models": [
        {"Model": MODEL, "Maker": MAKER, "Efforts": ["high", "medium"]}, {"Model": WITHOUT, "Maker": MAKER, "Efforts": ["max"]}]}))
    t.plan()

    def told(start):
        return t.until(f"the coordinator hears “{start}…”", lambda: t.sql("SELECT body FROM messages WHERE substr(body,1,?)=?", len(start), start))[0][0]
    said = told("Ticket made could not be started: " + PAPERS)
    assert said.count("..") == 0, said
    told("Ticket effort could not be started: The project's own papers")
    assert not got, got
    print("with .gui2 on main the service got nothing:", said, flush=True)

    def papers_go():                                    # as the message says it
        shutil.copytree(t.project / ".gui2", t.home / "papers", dirs_exist_ok=True)
        t.git("rm", "-rq", "--cached", ".gui2")
        t.git("commit", "-qm", "the papers go")
        t.run("gui2", "submit", t.project, t.git("rev-parse", "HEAD"))
        shutil.copytree(t.home / "papers", t.project / ".gui2", dirs_exist_ok=True)
    papers_go()

    for case in CASES:
        t.until(f"it asks before: {case}", lambda: seen.get("next") == case and seen.get("asked") and t.sql(
            "SELECT 1 FROM (SELECT count(*) AS n FROM messages WHERE body LIKE 'What does it say?%' AND accepted IS NOT NULL) WHERE n=?", list(CASES).index(case) + 1))
        [session] = t.sql("SELECT session FROM targets WHERE ticket='made'")[0]
        meta = t.freehand / "sessions" / session / ".state/meta.json"
        t.until("its turn has ended", lambda: json.loads(meta.read_text())["status"] != "running")
        if CASES[case] is None:
            service.shutdown()
            service.server_close()
        state["case"] = case
        [reason] = t.until(f"it waits: {case}", lambda: t.sql("SELECT problem FROM messages WHERE recipient=? AND accepted IS NULL AND problem<>''", session))[0]
        assert reason.startswith("Its model cannot answer now: ") and "Claude" not in reason and KEY not in reason, reason
        print(f"{case}: {reason}", flush=True)
        if CASES[case] is None:
            service = serve(port)
        state["case"] = None
        t.until(f"it goes on by itself after: {case}", lambda: seen.get(case))
    # A refusal of the request itself is not waited for. The coordinator hears the reason, without the key that it repeats.
    state["case"] = REFUSED
    seen["refuse"] = True
    said = told("The agent on ticket made (attempt 1) stopped again")
    assert ' finished. Its last turn ended with an error: "127.0.0.1 refused the request (HTTP 403): [the key] has no such model.". Nobody else ' in said, said
    print("the request is refused:", said, flush=True)
    state["case"] = None
    t.manager("gui2", "message", "send", t.project, session, text="go on")
    t.until("the other one is merged", lambda: t.complete("other"))
    t.git("add", "-f", ".gui2")
    t.git("commit", "-qm", "the papers again")
    t.run("gui2", "submit", t.project, t.git("rev-parse", "HEAD"))
    seen["theirs"] = True
    t.until("the newer main is withheld", lambda: seen.get("withheld"))
    print("with .gui2 on a newer main:", told(PAPERS), flush=True)
    papers_go()
    seen["gone"] = True
    t.until("it is merged after the conflict", lambda: t.complete("made"))
    said = told(f"Ticket effort could not be started: {WITHOUT} takes the reasoning effort low, high. Nothing is running")
    print("an effort that the service does not have:", said, flush=True)
    assert not t.sql("SELECT body FROM messages WHERE body LIKE '%could not be reached%'")
    config = json.loads((t.freehand / "sessions" / session / "config.json").read_text())
    assert (config["model"], config["reasoning_effort"], config["connection"]) == (MODEL, "high", MAKER), config
    efforts = {b["body"].get("reasoning_effort") for b in got}
    assert efforts == {"high"}, f"the service got the efforts {efforts}"
    print(f"every request had the effort high, by request_extra; this holds for a login of the kind {login['provider']}", flush=True)
    assert {b["body"]["model"] for b in got} == {MODEL} and {b["headers"]["Authorization"] for b in got} == {f"Bearer {KEY}"}
    assert t.git("show", "main:notes.txt", cwd=t.authority) == f"by {AUTHOR}, {ADDRESS}\nnow both"

    sent = unicodedata.normalize("NFC", "\n".join(texts([{"path": g["path"], "body": g["body"]} | {"headers": g["headers"]} for g in got]))).lower()
    names = [AUTHOR, *AUTHOR.split(), ADDRESS, "vmaki", says("id", "-un"), says("scutil", "--get", "ComputerName"), says("scutil", "--get", "LocalHostName")]
    ours = ["trial@example.invalid"]                    # the kit's own, who commits what GUI 2 makes of a submission
    for what in [n for n in names if n] + BEFORE + ours + [PAPER]:
        at = sent.find(what.lower())
        assert at < 0, f"{what!r} went out: …{sent[max(0, at - 200):at + 100]}…"
    assert "the files of main at" in sent and "now theirs" in sent and "owner" in sent    # it did see its history, main and the words
    figures = t.run("gui2", "summary", t.project)
    assert re.search(rf"the price of the model {re.escape(MODEL)}", figures), figures
    print(f"{len(got)} calls, {len(sent)} characters, none of {names + BEFORE + ours}")
    print("\n".join(line[:300] for line in figures.splitlines() if MODEL in line))

    # The manager is a role too.
    settings = json.loads(path.read_text())
    settings["Roles"]["manager"]["Model"] = MODEL
    path.write_text(json.dumps(settings))
    done = subprocess.run(["gui2", "resume", str(t.project)], cwd=t.home / "chat", env=t.env, capture_output=True, text=True)
    assert done.returncode and "only an implementer can have such a model" in done.stderr, done

    # The key, which the service has also repeated in a refusal. The keychain file itself is encrypted.
    assert seen["closed"] and t.run("sh", "-c", ask_keychain()) == KEY and not (t.freehand / "auth.json").exists()
    said = "\n".join([*map(str, t.ran), *t.heard.values(), figures, done.stdout, done.stderr, t.run("gui2", "status", t.project), *map(str, t.sql("SELECT * FROM messages"))])
    at = said.find(KEY)
    assert at < 0, f"the key was told: …{said[max(0, at - 300):at + 100]}…"
    assert KEY not in json.dumps([g["body"] for g in got])     # only in the header
    files = [f for f in t.folder.rglob("*") if f.is_file() and not f.is_symlink()]
    having = {word: [f for f in files if f.exists() and word in f.read_bytes()] for word in (KEY.encode(), b"[the key]")}
    assert not having[KEY.encode()], having
    assert "harness.log" in {f.name for f in having[b"[the key]"]} and "work.sqlite" in {f.name for f in files}, having
    print(f"the key is in none of {len(files)} files; its place in the refusal is in {len(having[b'[the key]'])}")
