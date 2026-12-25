"""A kit for trials of a complete build, with scripted agents. A scenario is a program of a few lines, started with
python3 trials/SCENARIO.py BUILD, the folder of a build (build.sh makes one). Its head says what it shows, needs and takes:

    import sys
    from kit import trial

    def architect(order):                   # one function per role; order is the JSON its agent started with
        told = yield "pwd"                  # yields the agent's next command and is given what that said
        told = yield                        # yields nothing: the turn ends. What it is given then began the next turn

    with trial(sys.argv[1], {"architect": architect}) as t:
        t.begin()
        t.until("the architect has run pwd", lambda: t.said("architect", "pwd"))

It runs in a home and a project of its own, all in one new folder, with the build's real Freehand and
the scripted Claude of its tests. No model, pool or project in use is touched. It ends with 0 for a pass, 75 if it could
not judge, anything else for a failure. It needs BUILD and Git. After the build,
`--keep` ends the processes but leaves the folder to look at.

With real={"claude-haiku-5-5"} every call for one of these models goes to the installed Claude, with GUI 2's own login and on
the owner's plan. All others stay scripted. maker=NAME is for a list whose entry has this Maker: with real the login of that name in
GUI 2's own Freehand home is used and no Claude, without it a made-up one that leads to this process. copy=FOLDER keeps the
conversations, the records and the private repository there.

If agents of the trial build GUI 2 itself, call t.compiled() after t.begin(): otherwise each trial compiles sqlite and
everything else anew. If the trial starts GUI 2's own sandbox, say SANDBOX = True before the import of kit: macOS takes no second
rules behind the kit's own, so sandbox-exec is then let out of them."""
import contextlib
import ctypes
import fcntl
import hashlib
import http.server
import itertools
import json
import os
import pwd
import re
import secrets
import shlex
import shutil
import signal
import socket
import sqlite3
import subprocess
import sys
import tempfile
import threading
import time
import urllib.parse
from pathlib import Path

REPO = Path(__file__).resolve().parents[1]
FAKE = REPO / "internal/sessions/freehand/tests/fake_claude.py"
MANAGER = "manager"
FREEHAND = Path.home() / ".local/share/gui2/freehand"     # GUI 2's own, with the login. Only real models use it
USED_UP = "claude-plan-used-up-until"
# An order can say that an implementer stops at a size and asks. Three of the first twenty small models then stopped for good.
NOBODY = ("Nobody can add anything in this trial. Decide by the order, and say in your report what was unclear. If only its limit of size "
          "stands against the change, go on above it, and say in the report why it needs more.")
LIMIT = 300                                             # seconds for one wait or one command, generous on a busy machine
PAUSE = 5                                               # seconds between two questions to the pool
HERE = '"$GUI2_PROJECT"'
# What only the order of this role has. The first that fits counts.
ROLES = {"Goal": "implementer", "Kind": "reviewer", "CoordinatorAssignment": "coordinator", "Functional": "planner",
         "Basis": "designer", "Assignment": "architect", "Typed": "manager"}


# Nothing that a trial starts, by whatever path, opens a window on the person's screen: macOS refuses it these programs.
# ps is let out, because it runs as root and would be refused too. window() is a terminal that nobody sees.
# macOS takes no second rules behind these. A scenario that needs GUI 2's own sandbox says SANDBOX = True before it imports
# this. Then sandbox-exec is let out too, and what it runs has only its own rules, which let no program reach the screen.
OUT = b'(literal "/bin/ps")' + b' (literal "/usr/bin/sandbox-exec")' * getattr(sys.modules["__main__"], "SANDBOX", False)
if sys.platform == "darwin" and ctypes.CDLL(None).sandbox_init(b"""(version 1) (allow default)
        (deny process-exec (literal "/usr/bin/osascript") (literal "/usr/bin/open"))
        (allow process-exec (with no-sandbox) """ + OUT + b")", ctypes.c_uint64(0), ctypes.byref(ctypes.c_char_p())):
    raise SystemExit("macOS does not take the rule against windows")


def cannot_judge(why):
    print("could not judge:", why, file=sys.stderr)
    raise SystemExit(75)


def command(line, **body):
    """A command with this JSON on its standard input."""
    return f"{line} <<'END'\n{json.dumps(body)}\nEND"


def answer(told):
    """The JSON object that a command printed. Without one the command failed, and so does the scenario."""
    start = re.search(r"^\{", told, re.M)
    if not start:
        raise ValueError("no answer in: " + told)
    return json.JSONDecoder().raw_decode(told[start.start():])[0]


def owned(folder):
    """The processes that belong to the folder: they work in it, their program lies in it, or one of these began them."""
    out = subprocess.run(["ps", "-axwwo", "pid=,ppid=,command="], capture_output=True, text=True, check=True).stdout
    rows = [line.split(None, 2) for line in out.splitlines()]
    pids = {int(pid) for pid, _, *run in rows if run and run[0].startswith(f"{folder}/")}
    # It also fails for a process that has ended meanwhile, so its status says nothing.
    out = subprocess.run(["lsof", "-w", "-u", str(os.getuid()), "-a", "-d", "cwd", "-Fpn"], capture_output=True, text=True).stdout
    for line in out.splitlines():
        if line[0] == "p":
            pid = int(line[1:])
        elif line[0] == "n" and f"{line[1:]}/".startswith(f"{folder}/"):
            pids.add(pid)
    while more := {int(pid) for pid, parent, *_ in rows if int(parent) in pids} - pids:
        pids |= more
    return pids - {os.getpid()}


def kill(folder):
    """End everything that belongs to the folder, as when the machine goes down: nothing sees another process die."""
    stopped = set()
    while new := owned(folder) - stopped:                   # one can have begun another meanwhile
        signal_all(new, signal.SIGSTOP)
        stopped |= new
    while pids := owned(folder):
        signal_all(pids, signal.SIGKILL)


def remove(folder):
    subprocess.run(["chmod", "-R", "u+rwx", folder])        # Go closes the folders of its modules, and a command can close any
    shutil.rmtree(folder)


def remove_sandboxes(folder):
    """After kill(folder), what the sandboxes of this trial had outside it: Merger.Enter makes a folder for each turn, dev run
    and check in the sandbox, and whoever would remove it is dead. The file sandbox in it, where no agent can write, names what
    may be written: always something in the folder of its own trial. The GUI 2 in use and other trials have theirs beside it."""
    for file in Path("/private/tmp").glob("gui2-" + "[0-9a-f]" * 16 + "/sandbox"):
        with contextlib.suppress(FileNotFoundError):        # that of another, which has just ended
            if f'"{folder}/' in file.read_text():
                kill(file.parent)                       # what a command detached can still work there
                remove(file.parent)


def signal_all(pids, number):
    for pid in pids:
        with contextlib.suppress(ProcessLookupError):
            os.kill(pid, number)


def installed():
    """The program and the folder of the Claude that GUI 2 itself uses."""
    return json.loads((FREEHAND / "config.json").read_text())["claude"]


def signed_in():                                        # the login belongs to the account's name, and GUI 2 gives agents another
    env = os.environ | {"USER": pwd.getpwuid(os.getuid()).pw_name, "CLAUDE_CONFIG_DIR": installed()["config_dir"]}
    return subprocess.run([installed()["program"], "auth", "status"], env=env, capture_output=True).returncode == 0


def address(login):
    return (login.get("gateway") or login).get("api_base")


def reachable(login=None):
    """Whether there is a way to Claude, or to the service of this login."""
    at = urllib.parse.urlsplit(address(login) if login else "https://api.anthropic.com")
    try:
        socket.create_connection((at.hostname, at.port or (80 if at.scheme == "http" else 443)), 10).close()
        return True
    except OSError:
        return False


def ours(said):
    """Whether it is a fault of the build, and not one of the service, the plan, the login or the network."""
    if "is not signed in" in said:
        return signed_in()
    return "something Freehand does not know" in said


def answers(words, told=None):
    """From here on a role answers every question of an agent with these words."""
    asked = []                                          # the numbers of messages without an answer yet
    while True:
        asked += re.findall(r"^(?:.* hook additional context: )?\[Agent message from .* · message (\d+)", told or "", re.M)
        told = yield f"echo {shlex.quote(words)} | gui2 message reply {asked.pop(0)}" if asked else None


def planning(stages, tickets):
    """The roles before the first ticket, for a scenario that is about what comes after them."""
    def architect(order):
        answer((yield command(f"gui2 architecture offer {HERE}", Job=order["Job"], Architecture="a", Trace="t", Rationale="r",
                              Assignments=[{"ID": "greeting", "Basis": "b"}])))

    def designer(order):
        answer((yield command(f"gui2 design offer {HERE}", Review=order["Review"], Design="d", Trace="t", Planning="p", Stages=stages)))

    def planner(order):
        heard = []

        def run(line):
            """A command. A message can come with its result."""
            heard.append((yield line))
            return answer(heard[-1])

        plan = yield from run(command(f"gui2 plan record {HERE}", Job=order["Job"], Output=order["Output"], Release=order["Release"],
                                      Verification="v", Tickets=tickets))
        for ticket in tickets:
            yield from run(command(f"gui2 plan detail {HERE}", Ticket=ticket["Ticket"], Plans=[plan["Revision"]], Goal="g", Boundaries="b",
                                   Sources="s", Verification="v"))
        yield from answers("It says heron.", "\n".join(heard))

    return {f.__name__: f for f in (architect, designer, planner)}


class Way:
    """What the way to main needs from the project."""
    def __init__(self, trial):
        t = trial
        (t.project / "pipeline.json").write_text(json.dumps({"fast": {"check": {"run": "sh check.sh"}}}))
        # The project's own check: a change with the word "broken" does not pass.
        (t.project / "check.sh").write_text("! grep broken *.txt\n")
        t.git("add", "pipeline.json", "check.sh")
        t.git("commit", "-qm", "seed")

    @staticmethod
    def hand_in():
        """What an implementer does with its commit. Says whether the check let it through."""
        told = answer((yield command("dev submit", Changes="c", Verification="v")))
        if told["Outcome"] != "merged" and not (told["Outcome"] == "refused" and "Failed" in told):
            raise ValueError(f"neither merged nor refused by the check: {told}")
        return told["Outcome"] == "merged"


class Pool:
    """Workers of this trial's own, one for each machine named, made before t.begin(): the product starts them, from the list in the
    trial's home, with the offload that is made here. Nobody else has their folder on the machines. After a kill -9 none starts any more,
    and one that runs ends after 30 minutes without a check; the pool clears its folder away 72 hours after the last use. Everybody else
    goes first: while a job of others waits that may run on a machine, none starts there, and one there is stopped. One question a minute.
    offload free does not know everything that a job needs, the disk for example. So a job of the trial that still waits at the second look
    is stopped, and a machine where none has begun gets no other. Only one sent less than two looks before a kill -9 can stay in line:
    it begins whenever there is room, and its 30 minutes count from then."""
    def __init__(self, trial, machines):
        if not machines or set(machines) - {"laptop", "srv1"}:
            raise SystemExit("workers of a trial can be only on laptop and srv1")
        self.asked, self.list, self.stopped = list(dict.fromkeys(machines)), [], set()
        self.waiting, self.never = set(), set()             # the trial's jobs that waited at the last look; machines that get no other
        self.folder, self.log, self.offload = trial.home / ".local/share/gui2/workers", trial.folder / "workers.log", trial.bin / "offload"
        real = shutil.which("offload") or cannot_judge("offload is not installed")
        (own := trial.folder / "pool").mkdir()
        self.log.touch()
        self.key = f"dir-worker-{hashlib.sha256(os.fsencode(self.folder / 'worker')).hexdigest()[:16]}"    # project_key() of offload
        self.taken, self.over = own / "taken", threading.Event()
        # Connections of its own. A shared one that began here would be ended with the trial, and with it those of our own workers.
        (own / "ssh").write_text('#!/bin/sh\nexec ' + shlex.quote(shutil.which("ssh")) + ' -o ControlMaster=no -o ControlPath=none "$@"\n')
        self.offload.write_text(f"""#!/bin/sh
export HOME={shlex.quote(str(Path.home()))} PATH={shlex.quote(str(own))}:"$PATH"
case $1 in stop | rm) exec {shlex.quote(real)} "$@" ;; esac
[ "$1" != place ] || {{ only=1; shift; }}
kill -0 {os.getpid()} 2>/dev/null || {{ echo "the trial has ended"; exit 1; }}
[ -n "$only" ] || [ "$1" != {self.asked[-1]} ] || sleep {PAUSE * (len(self.asked) - 1)} # not both at once
why=$(grep "^$1 " {shlex.quote(str(self.taken))}) || free=$({shlex.quote(real)} free "$1" 2>&1)
[ -z "$why" ] && echo "$free" | awk '$5 ~ /^CPUs/ && $2 >= 4 && $7 >= 1024 {{ ok = 1 }} END {{ exit !ok }}' ||
	{{ echo "$(date +%H:%M) no worker on $1: ${{why:-$free}}" | tee -a {shlex.quote(str(self.log))}; exit 1; }}
[ -n "$only" ] || {shlex.quote(real)} "$@" 2>&1 | tee -a {shlex.quote(str(self.log))}
""")
        for file in (own / "ssh", self.offload):
            file.chmod(0o700)
        self.look()
        self.watching = threading.Thread(target=self.watch, daemon=True)
        self.watching.start()
        for machine in self.asked:
            time.sleep(PAUSE)
            if not trial_run([self.offload, "place", machine]).returncode:
                self.list.append(machine)
        self.folder.mkdir(parents=True)
        (self.folder / "workers.json").write_text(json.dumps(self.list))
        print(self.said(), flush=True)

    def had(self):
        """The machines on which a worker has begun."""
        return set(re.findall(r"^worker: (\S+) ", self.log.read_text(), re.M))

    def said(self):
        """What has to stand beside every figure of the run."""
        had, text = sorted(self.had()), self.log.read_text()
        said = [f"Workers of its own: {len(had)} of {len(self.asked)} asked for" + f" ({', '.join(had)})" * bool(had)]
        for machine in self.asked:
            if no := re.findall(rf"^(\d\d:\d\d) no worker on {machine}: (.*)", text, re.M):
                said.append(f"{machine}: not started {len(no)} times, {no[0][0]} to {no[-1][0]}, the last because: {no[-1][1]}")
        return "\n".join(said + re.findall(r"^\d\d:\d\d (?:given back|did not begin): .*", text, re.M))

    def look(self):
        """Notes for whom the machines are, and stops the workers there."""
        done = trial_run([self.taken.parent / "ssh", "-o", "BatchMode=yes", "-o", "ConnectTimeout=5", "srv1",
                          "condor_q -allusers -json -constraint 'JobStatus == 1' -attributes PoolRequestId,Requirements"], 30)
        taken = dict.fromkeys(self.asked, "condor_q does not answer, which counts as somebody who waits")
        with contextlib.suppress(ValueError):
            jobs, taken = json.loads("no answer" if done.returncode else done.stdout.strip() or "[]"), {}
        before, self.waiting, placed = self.waiting, set(), self.jobs()
        for job in [] if taken else jobs:
            if (name := str(job.get("PoolRequestId"))).startswith(f"offload.{self.key}-"):
                self.waiting.add(name.removeprefix("offload."))
            else:
                # Whoever names machines names all where it may run. The pool calls the laptop pc.
                named = set(re.findall(r'PoolHost\s*(?:==|=\?=|is)\s*\\?"([\w-]+)', str(job.get("Requirements")), re.I))
                taken |= {m: f"{name} waits" for m in self.asked if not named or named & {m, {"laptop": "pc", "srv1": "srv"}[m]}}
        still = {placed[job] for job in before & self.waiting & placed.keys()}
        self.never |= still - self.had()
        taken |= dict.fromkeys(still | self.never, "a job of this trial still waited there at the second look")
        self.taken.with_suffix(".new").write_text("".join(f"{m} {why}\n" for m, why in taken.items()))
        self.taken.with_suffix(".new").replace(self.taken)
        for job, machine in placed.items():
            if machine in taken and job not in self.stopped and not trial_run([self.offload, "stop", job]).returncode:
                self.stopped.add(job)
                time.sleep(PAUSE)
                trial_run([self.offload, "rm", job])        # if it fails, clear() does it
                with open(self.log, "a") as log:
                    log.write(line := f"{time.strftime('%H:%M')} {'given back' if machine in self.had() else 'did not begin'}: {machine}, {taken[machine]}\n")
                print(line, end="", flush=True)

    def watch(self):
        while not self.over.wait(60):
            with contextlib.suppress(Exception):            # or nobody would look any more
                self.look()

    def jobs(self):
        """The trial's jobs and their machines. offload notes a job before it sends anything, with the folder it came from."""
        index = Path.home() / ".local/state/offload/index.json"
        rows = json.loads(index.read_text()) if index.exists() else {}
        return {i: row["placement"] for i, row in rows.items() if row["repo"] == str(self.folder / "worker")}

    def ready(self, t):
        """After t.begin(), before the first change: waits for the workers, and has each make the first runs of main's checks. Before
        these it takes no check, and with changes always in line nobody would make them."""
        end = time.monotonic() + LIMIT
        t.until("the workers have begun", lambda: self.had() | self.never >= set(self.list) or time.monotonic() > end, 2 * LIMIT)
        for _ in range(3 if self.had() else 0):             # one that did not end in time is made again, with what it has compiled
            with open(t.records() / "first.lock", "a") as lock:     # a merge just before may be at them, and then the next would do nothing
                fcntl.flock(lock, fcntl.LOCK_EX)
            subprocess.run([t.bin / "gui2", "merge", t.project], env=t.env, cwd=t.project, stdin=subprocess.DEVNULL, check=True, timeout=1800)
            if not any("did not end within" in f.read_text() for f in t.records().glob("merging/first/*/output")):
                break
        print(self.said(), flush=True)

    def clear(self):
        """After kill(): nobody starts one any more."""
        self.over.set()
        self.watching.join()
        jobs, key = self.jobs(), self.key
        gone = f"cd offload/projects && {{ chmod -R u+rwX {key} 2>/dev/null; rm -rf {key} .locks/{key}; }}"
        steps = [[self.offload, "stop", i] for i in jobs] + [[self.offload, "rm", i] for i in jobs]
        if self.list:                                       # the pool sends everything from srv1
            steps += [[self.taken.parent / "ssh", "-o", "BatchMode=yes", "-o", "ConnectTimeout=5", m, gone] for m in sorted({*self.list, "srv1"})]
        for _ in range(4):
            left = []
            for step in steps:
                if (done := trial_run(step)).returncode:
                    left.append((step, (done.stdout + done.stderr).strip()))
                time.sleep(PAUSE)
            known = self.jobs()                             # after rm offload does not know the job, and a stop that failed before can only fail
            left = [(step, why) for step, why in left if step[0] != self.offload or step[2] in known]
            if not (steps := [step for step, _ in left]):
                return print("The trial's jobs are gone from the pool, and its folders from the machines" if self.list else "No worker was started", flush=True)
        for step, why in left:
            print(f"LEFT: {why}\n  remove it with: {shlex.join([a.name if isinstance(a, Path) else a for a in step])}", flush=True)
        print("A job that is left ends by itself after 30 minutes without a check, which count from when it begins: one still in line can do so much later. "
              "Its folder goes 72 hours after the last use", flush=True)


def trial_run(args, limit=120):
    try:
        return subprocess.run(args, stdin=subprocess.DEVNULL, capture_output=True, text=True, timeout=limit)
    except subprocess.TimeoutExpired:
        return subprocess.CompletedProcess(args, 1, "", f"no answer within {limit} s")


class Trial:
    def __init__(self, build, roles, folder, real=(), maker=None):
        self.roles, self.folder, self.error, self.pool = roles, folder, None, None
        self.real, self.silent = real, None                 # the models that are asked, and why they answer nobody now
        self.calls, self.answered, self.failed = {}, 0, (0, None)   # answers by conversation, when the last came, the last failure
        self.maker, self.login, self.service = maker, None, f"the service of {maker}" if maker else "Claude"
        self.refuse, self.refused = None, []                # what the model says instead of an answer, and when it did
        self.agents, self.ran, self.heard = {}, [], {}      # by first text; (role, command, what it said); conversations
        self.bin, self.home, self.project = folder / "bin", folder / "home", folder / "home/project"
        self.freehand = self.home / ".local/share/gui2/freehand"
        shutil.copytree(build, self.bin, symlinks=True)
        for d in (self.project, self.home / "chat", folder / "tmp", folder / "claude/config", self.freehand / "sessions/manager/.state"):
            d.mkdir(parents=True)
        # The home is GUI 2's own. It is named for switch.py: an earlier build looks for it elsewhere.
        self.env = {"HOME": str(self.home), "FREEHAND_HOME": str(self.freehand), "TMPDIR": str(folder / "tmp"), "TZ": "Europe/Helsinki",
                    "TERM": "xterm-256color", "LANG": "en_US.UTF-8", "PATH": f"{self.bin}:{folder}/disk:/opt/homebrew/bin:/usr/bin:/bin:/usr/sbin:/sbin", "GUI2_PROJECT": str(self.project)}
        # Nobody new starts on a short disk. No trial depends on that of this Mac: here 100 GB are always free.
        # So the real disk is watched by whoever runs a trial, and not by the trial.
        (folder / "disk").mkdir()
        (folder / "disk/df").write_text("#!/bin/sh\necho Filesystem 1024-blocks Used Available Capacity Mounted\necho /dev/x 1 1 104857600 1% /\n")
        (folder / "disk/df").chmod(0o700)
        (self.home / ".gitconfig").write_text("[user]\n name = trial\n email = trial@example.invalid\n[gc]\n auto = 0\n[maintenance]\n auto = false\n")
        self.claude()
        if maker:
            self.sign_in()
        elif real:
            self.ask(installed())
        session = self.freehand / "sessions" / MANAGER
        (session / "session.json").write_text(json.dumps({"id": MANAGER, "cwd": str(self.home / "chat"), "interactive": True}))
        (session / "config.json").write_text(json.dumps({"workdir": str(self.home / "chat")}))
        self.git("init", "-q", "-b", "main")
        self.manager("gui2", "establish", self.project)
        self.way = Way(self)

    def claude(self):
        """The installed program is the scripted one, and the model it asks is this process."""
        place, trial = self.folder / "claude", self

        class Model(http.server.BaseHTTPRequestHandler):
            def log_message(self, *_):
                pass

            def do_POST(self):
                asked = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
                if trial.refuse:                            # an answer as fake_claude.py takes it; the script stays where it is
                    trial.refused.append(time.time())
                    self.send_response(200)
                    self.end_headers()
                    self.wfile.write(json.dumps(trial.refuse).encode())
                    return
                if self.path.endswith("/chat/completions"):
                    self.send_response(200)
                    self.send_header("Content-Type", "application/json")
                    self.end_headers()
                    self.wfile.write(json.dumps(trial.chat(asked)).encode())
                    return
                say = trial.say(asked["messages"])
                content = ({"type": "tool_use", "id": f"toolu_{time.time_ns()}", "name": "mcp__freehand__bash", "input": {"command": say}}
                           if say else {"type": "text", "text": "done"})
                self.send_response(200)
                self.end_headers()
                self.wfile.write(json.dumps({"content": [content], "stop_reason": "tool_use" if say else "end_turn"}).encode())

        server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Model)
        threading.Thread(target=server.serve_forever, daemon=True).start()
        (place / "api").write_text(f"http://127.0.0.1:{server.server_port}/")
        (place / "config/.credentials.json").touch()
        (place / "claude").write_text(f"#!{sys.executable} -I\nimport runpy\nrunpy.run_path({str(FAKE)!r}, {{'PROGRAM': __file__}}, '__main__')\n")
        (place / "claude").chmod(0o700)
        (self.freehand / "config.json").write_text(json.dumps(
            {"provider": "claude", "claude": {"program": str(place / "claude"), "config_dir": str(place / "config")}}))

    def say(self, messages):
        try:
            return self.next(messages)
        except (Exception, SystemExit) as exc:              # run() ends with the latter, also when a role calls it
            self.error = self.error or exc

    def chat(self, asked):
        """What the scripted service of another maker answers, in the form of Chat Completions."""
        say = self.say([m | {"content": m.get("content") or ""} for m in asked["messages"] if m["role"] != "system"])
        call = {"id": f"call_{time.time_ns()}", "type": "function", "function": {"name": "bash", "arguments": json.dumps({"command": say})}}
        return {"model": asked["model"], "choices": [{"index": 0, "finish_reason": "tool_calls" if say else "stop", "message": {
            "role": "assistant", "content": None if say else "done", **({"tool_calls": [call]} if say else {})}}],
            "usage": {"prompt_tokens": 1000, "completion_tokens": 10}}

    def sign_in(self):
        """With real: takes the one login with the maker's name, which has the name of the key and not the key. That is Freehand's to
        find. Without: a login that is made up as a whole, so that no real key can go to the scripted service. A sign-in is not taken:
        Freehand renews it, and the owner's would no longer be valid."""
        file = self.freehand / "config.json"
        if self.real:
            saved = json.loads((FREEHAND / "config.json").read_text()).get("connections") or {}
        else:
            login = {"provider": "openai-chat", "api_base": (self.folder / "claude/api").read_text() + "v1", "auth": "api_key", "api_key_env": "KEY_OF_THIS_TRIAL"}
            saved = {"c1": {"name": self.maker, "config": login}}
            (self.freehand / "auth.json").touch(0o600)
            (self.freehand / "auth.json").write_text(json.dumps({"api_keys": {"KEY_OF_THIS_TRIAL": f"sk-{secrets.token_hex(16)}"}}))
        found = [c for c in saved.values() if c.get("name") == self.maker]
        if len(found) != 1:
            raise SystemExit(f"{len(found) or 'no'} logins in {FREEHAND} have the name {self.maker!r}; it has to be exactly one")
        self.login = found[0]["config"]
        if self.login.get("auth") != "api_key":
            raise SystemExit(f"the login {self.maker!r} is not one with a key (auth is {self.login.get('auth')!r}): a trial cannot use a sign-in")
        if not address(self.login):
            raise SystemExit(f"the login {self.maker!r} does not say to which address it belongs")
        file.write_text(json.dumps(json.loads(file.read_text()) | {"connections": {"maker": found[0]}}))
        if self.real:
            self.search(Path(pwd.getpwuid(os.getuid()).pw_dir) / "Library/Keychains/login.keychain-db")

    def search(self, keychain):
        """Names this keychain in the list of the trial's own home, where Freehand has the key looked for. Only a setting there. In the real
        home the same command would replace the owner's list. And never delete-keychain in a trial: the file itself is the owner's."""
        home = Path(self.env["HOME"]).resolve()
        if self.folder not in home.parents:
            raise SystemExit(f"{home} is not in the trial's folder, so its list of keychains stays as it is")
        (home / "Library/Preferences").mkdir(parents=True, exist_ok=True)   # without it the command does nothing and says nothing
        self.run("/usr/bin/security", "list-keychains", "-d", "user", "-s", keychain, cwd=home)

    def ask(self, real):
        """The real models are asked through this program, all others stay with the scripted one."""
        place = self.folder / "claude"
        # All agents share the plan, and so the note that it is used up: nothing here may use paid credits.
        (self.freehand / USED_UP).symlink_to(FREEHAND / USED_UP)
        (place / "config/projects").symlink_to(Path(real["config_dir"]) / "projects")   # Freehand looks for its conversations there
        (place / "claude").rename(place / "scripted")
        (place / "claude").write_text(f"""#!/bin/sh
for word; do
	case "$before $word" in {"|".join(shlex.quote(f"--model {m}") for m in sorted(self.real))})
		HOME={shlex.quote(str(Path.home()))} CLAUDE_CONFIG_DIR={shlex.quote(real["config_dir"])} exec {shlex.quote(real["program"])} "$@" ;;
	esac
	before=$word
done
exec {shlex.quote(str(place / "scripted"))} "$@"
""")
        (place / "claude").chmod(0o700)

    def asks(self, conversation):
        """Whether it goes to the service that the run is about. The scripted roles are always answered."""
        return conversation.get("connection") == self.maker if self.maker else conversation["model"] in self.real

    def look(self):
        """With real models or another maker: says when they answer nobody, which is no fault of a ticket, and answers for the manager."""
        for meta in self.freehand.glob("sessions/*/.state/meta.json"):
            with contextlib.suppress(OSError, ValueError), open(meta) as file:      # Freehand writes it just now
                noted, at = json.load(file), os.fstat(file.fileno()).st_mtime
                if noted.get("status") in ("stopped_usage_limit", "stopped_unanswered"):
                    self.failed = max(self.failed, (at, noted["finish_summary"]))
                elif noted["model_calls"] > self.calls.get(meta, 0) and self.asks(json.loads((meta.parents[1] / "config.json").read_text())):
                    self.answered = max(self.answered, at)  # whoever got it: a merged ticket's agent is not asked again
                self.calls[meta] = noted["model_calls"]
        silent = self.failed[1] if self.failed[0] > self.answered else None
        # A login is refused before there is a conversation. That stands until the ticket has one: others can go on meanwhile.
        refused = self.maker and not silent and self.sql("""SELECT body FROM messages WHERE about LIKE 'unstarted %' AND body LIKE 'Ticket %'
            AND NOT EXISTS (SELECT 1 FROM targets WHERE about LIKE 'unstarted '||ticket||' %') ORDER BY id DESC LIMIT 1""")
        if refused:
            silent = refused[0][0].split(" could not be started: ", 1)[1].split(". Nothing is running for it.")[0]
        if silent != self.silent:
            print(time.strftime("%H:%M"), f"{self.service} answers nobody, which counts for no ticket: {silent}" if silent else f"{self.service} answers again", flush=True)
            if silent and not self.maker and ours(silent):
                raise SystemExit(silent)
        self.silent = silent
        for number, in self.sql("SELECT id FROM messages WHERE recipient=? AND sender<>'' AND accepted IS NULL", MANAGER):
            self.manager("gui2", "session-input", text=f"[{number}]")
            self.manager("gui2", "message", "reply", number, text=NOBODY)

    def about(self):
        """What has to stand beside every figure of a run with real models or another maker."""
        silent = self.silent or (None if reachable(self.login) else "it cannot be reached")
        return ((f"Real: {', '.join(sorted(self.real))}" + f" through the login {self.maker}" * bool(self.maker) if self.real else
                 f"The service of {self.maker} was scripted") + ". All other roles were scripted, also the reviews: nobody has looked at a change." +
                f"\nAt the end {self.service} answered nobody: {silent}. What is not on main counts for no ticket." * bool(silent))

    def copy(self, to):
        """What a run is read from, without checks' compiled code. Afterwards, because then nobody writes any more."""
        if not list(self.home.glob(".local/share/gui2/projects/*/settings.json")):
            return print("nothing is copied: production has not begun")
        records = self.records()
        out = {self.authority, *(records / "merging" / n for n in ("gocache", "gomodules", "gotmp", "closed", "closed-checks"))}

        def without(folder, names):                         # nor pipes and sockets
            return [n for n in names if (f := Path(folder, n)) in out or not (f.is_symlink() or f.is_file() or f.is_dir())]
        for source, name in ((self.freehand / "sessions", "freehand/sessions"), (records, "records"), (self.authority, "authority.git")):
            shutil.copytree(source, to / name, symlinks=True, ignore=without if source != self.authority else None)
        with contextlib.closing(sqlite3.connect(to / "records/work.sqlite")) as db, db:     # compare.py finds the models there
            db.execute("UPDATE targets SET home=?", (str(to / "freehand"),))
        about = [self.about()] * bool(self.real or self.maker) + ([self.pool.said()] if self.pool else [])
        if about:
            (to / "about.txt").write_text("\n".join(about) + "\n")
        print(f"copied to {to}", flush=True)

    def next(self, messages):
        """The next command of the agent whose conversation this is, or None at the end of its turn."""
        def text(m):
            c = m["content"]
            return c if isinstance(c, str) else "\n".join(b.get("text") or text(b) for b in c if "text" in b or "content" in b)
        # Freehand sends the whole conversation as text if it cannot go on in the session (claude.py, whole()). It is taken apart again.
        # An order that stays in front is a text of its own before it. An earlier build has none, and a block for each part.
        blocks = messages[0]["content"] if isinstance(messages[0]["content"], list) else []
        anew = next((i for i, b in enumerate(blocks[:2]) if b.get("text", "").lstrip().startswith("This is our conversation so far")), None)
        if anew is not None:
            said = "".join(b.get("text", "") for b in blocks[anew:]).partition("Continue it from its end.\n\n")[2]
            parts = itertools.groupby(re.split(r"\n\n(?=\[(?:User|Assistant|Tool result)[^]\n]*\]:)", said.removesuffix("\n\n")),
                                      lambda p: p.startswith("[Assistant"))
            messages = [{"role": "user", "content": blocks[:1]}] * anew + [{"role": "assistant" if said else "user", "content": [
                {"type": "text", "text": re.sub(r"^\[(User|Tool result)\]: ", "", p)} for p in some]} for said, some in parts] + messages[1:]
        first = text(messages[0]).rstrip()                  # it has the job or the ticket, so no two agents share it
        if first.startswith("The person wrote:"):           # Freehand wants a title for a conversation with a window
            return None
        last = max((i for i, m in enumerate(messages) if m["role"] == "assistant"), default=-1)
        told = "\n".join(text(m) for m in messages[last + 1:])
        self.heard[first] = "\n".join(text(m) for m in messages if m["role"] != "assistant")
        if first in self.agents:
            role, script, before = self.agents[first]
            if before:
                self.ran.append((role, before, told))
        elif anew is not None:
            raise ValueError(f"the kit does not know the agent whose conversation came anew as text: {first[:500]}")
        else:
            # A manager that began with gui2 start has no order. It is given what a person has typed.
            order, told = answer(first) if re.search(r"^\{", first, re.M) else {"Typed": first}, None
            # The first result of a long test starts a test engineer, with an order like the architect's.
            role = "test-engineer" if order.get("Job") == "test-engineer" else next(r for mark, r in ROLES.items() if mark in order)
            script = self.roles.get(role, idle)(order)
        try:
            say = script.send(told)
        except StopIteration:                               # nothing more to do, whatever it is told from now on
            say = None
        self.agents[first] = role, script, say
        return say

    def run(self, *args, stdin="", cwd=None):
        try:
            done = subprocess.run([str(a) for a in args], cwd=cwd or self.project, env=self.env, input=stdin, capture_output=True, text=True,
                                  timeout=LIMIT)
        except subprocess.TimeoutExpired:
            raise SystemExit(f"did not return within {LIMIT} s: {' '.join(map(str, args))}\n{stdin}") from None
        if done.returncode:
            raise SystemExit(f"failed: {' '.join(map(str, args))}\n{stdin}\n{done.stdout}{done.stderr}")
        return done.stdout.strip()

    def git(self, *args, cwd=None):
        return self.run("git", *args, cwd=cwd)

    def manager(self, *args, text=None, **body):
        """Run a command as the manager does during a turn, without its window. Returns the JSON it printed, if any."""
        session = self.freehand / "sessions" / MANAGER
        self.env["FREEHAND_SESSION"] = str(session)
        with open(session / ".state/session.lock", "a") as lock:
            fcntl.flock(lock, fcntl.LOCK_EX)
            out = self.run(*args, stdin=text if text is not None else json.dumps(body), cwd=self.home / "chat")
        return json.loads(out) if out[:1] in ("{", "[") and out else out

    def window(self, *args, log="window.log"):
        """Start a command as the person does in a terminal, for example gui2 start. What it shows is in that log.
        gui2 resume takes only a manager that began with gui2 start, not the made-up one of this kit."""
        with open(self.folder / log, "ab") as log:
            return subprocess.Popen(["/usr/bin/script", "-q", "/dev/null", *map(str, args)], cwd=self.home / "chat", env=self.env,
                                    stdin=subprocess.PIPE, stdout=log, stderr=log)

    def told(self, start):
        """Wait until the manager is told something that starts like this, and take it."""
        number, body = self.until(f"the manager is told “{start}…”", lambda: self.sql(
            "SELECT id,body FROM messages WHERE recipient=? AND accepted IS NULL AND substr(body,1,?)=?", MANAGER, len(start), start))[0]
        self.manager("gui2", "session-input", text=f"[{number}]")
        return body

    def begin(self, implementers=2, assignment="A trial.", **settings):
        """The owner's go-ahead, as the manager records it. Settings of the project hold before anybody starts."""
        ref = self.manager("gui2", "production", "assignment", self.project, text=assignment)["AssignmentRevision"]
        records = next(self.home.glob(".local/share/gui2/projects/*/revisions")).parent     # the rest comes with begin
        with open(records / "continue.lock", "a") as lock:              # nothing starts as long as somebody else looks
            fcntl.flock(lock, fcntl.LOCK_EX)
            self.manager("gui2", "production", "begin", self.project, AssignmentRevision=ref, VerificationRef="trial", AuthorizationRef="trial")
            file = records / "settings.json"
            file.write_text(json.dumps(json.loads(file.read_text()) | settings))
        self.manager("gui2", "production", "allowance", self.project, Slots=implementers, Decision="trial")

    def compiled(self):
        """For a trial of GUI 2's own source, after begin(): Go finds everything compiled already. Without it each trial and
        each agent in it compiles sqlite anew, half a minute of a processor. Go takes what is compiled only if the modules lie
        at the same path as then, so all trials share one folder of them, which is closed for writing. The compiled code is
        a copy, which takes no space."""
        base = Path.home() / ".local/share/gui2/trials"
        modules, cache = base / "modules", base / "gocache"
        env = os.environ | {"GOMODCACHE": str(modules), "GOCACHE": str(cache), "GOFLAGS": "-trimpath"}
        base.mkdir(parents=True, exist_ok=True)
        with open(base / "lock", "w") as lock:
            fcntl.flock(lock, fcntl.LOCK_EX)                # this goes through quickly if little has changed since the last trial
            subprocess.run(["chmod", "-R", "u+w", modules], stderr=subprocess.DEVNULL)
            subprocess.run("go mod download && go vet ./... && go test -run XXX ./...", shell=True, cwd=REPO, env=env, check=True, stdout=subprocess.DEVNULL)
            subprocess.run(["chmod", "-R", "a-w", modules], check=True)
            ours = self.records() / "merging/gocache"       # that of the agents and of the checks on this Mac
            shutil.rmtree(ours, ignore_errors=True)
            ours.parent.mkdir(exist_ok=True)
            subprocess.run(["cp", "-cR", cache, ours], check=True)
            subprocess.run(["find", cache, "-name", "*-[ad]", "-mtime", "+3", "-delete"], check=True)
        settings = self.home / "Library/Application Support/go/env"     # where Go looks in every process with this home
        settings.parent.mkdir(parents=True)
        settings.write_text(f"GOMODCACHE={modules}\nGOPROXY=off\n")

    def plan(self):
        """The manager releases what the architect and the designer of planning() hand in. Returns the revision of the design."""
        def release(what, revision, assignment):
            self.manager("gui2", what, "review", self.project, Revision=revision, Assignment=assignment, Decision="release", Reason="r", Evidence="e")
        release("architecture", re.search(r"handed in: (\w+)", self.told("An architecture was handed in"))[1], "greeting")
        design = re.search(r"handed in: (\w+)", self.told("A design for greeting was handed in"))[1]
        release("design", design, f"planning-{design}")
        return design

    def complete(self, ticket):
        return self.sql("SELECT 1 FROM completions WHERE ticket=?", ticket)

    def records(self):
        """The folder with the project's records."""
        return next((self.home / ".local/share/gui2/projects").glob("*/work.sqlite")).parent

    @property
    def authority(self):
        """The private repository, which begin() makes from what the project has committed, if none is named."""
        return Path(json.loads((self.records() / "settings.json").read_text())["Authority"])

    def sql(self, query, *args, records=None):
        # Not mode=ro: SQLite then fails if a journal is there that has to be rolled back, or seems to be for a moment.
        with contextlib.closing(sqlite3.connect(f"file:{records or self.records()}/work.sqlite?mode=rw", uri=True, timeout=20)) as db:
            return db.execute(query, args).fetchall()

    def said(self, role, start):
        """What the commands of this role that start like this have said, one text for each that has ended."""
        return [said for r, line, said in self.ran if r == role and line.startswith(start)]

    def until(self, event, happened, limit=LIMIT):
        """Wait for an event, never for a time. Returns what happened() returns once that is true."""
        end = time.monotonic() + limit
        while True:
            if self.error:
                raise self.error
            if (refused := self.folder / "claude/refused").exists():
                raise SystemExit(f"the scripted program refused a call: {refused.read_text()}")
            if self.real or self.maker:
                self.look()
            if found := happened():
                return found
            if time.monotonic() > end:
                if (self.real or self.maker) and (self.silent or not reachable(self.login)):
                    cannot_judge(f"{self.service} answers nobody: {self.silent or 'it cannot be reached'}")
                log = ""
                with contextlib.suppress(StopIteration, OSError):
                    log = (self.records() / "continue.log").read_text()[-3000:]
                try:
                    page = self.run("gui2", "status", self.project)
                except SystemExit as exc:
                    page = exc
                raise SystemExit(f"{page}\n\ncontinue.log ends with:\n{log}\n\nnot within {limit} s: {event}")
            time.sleep(0.1)


def idle(_):
    """A role that the scenario does not play."""
    yield


def interrupted(number, _):
    raise SystemExit(128 + number)


@contextlib.contextmanager
def trial(build, roles, place="/tmp", real=(), copy=None, maker=None):
    build, copy, t = Path(build).resolve(), copy and Path(copy).resolve(), None
    if copy and copy.exists():
        raise SystemExit(f"{copy} is there already")
    if not (build / "commit").is_file():
        cannot_judge(f"{build} is no complete build")
    for number in (signal.SIGTERM, signal.SIGHUP):
        signal.signal(number, interrupted)
    began, load = time.monotonic(), os.getloadavg()[0]
    folder = Path(tempfile.mkdtemp(prefix="gui2-trial-", dir=place)).resolve()       # short: the path of a socket has a limit
    print(f"build {(build / 'commit').read_text()[:12]} in {folder}", flush=True)
    try:
        t = Trial(build, roles, folder, real, maker)
        try:
            yield t
        finally:                                            # also if the scenario failed: this may be why
            if t.error:
                raise t.error
        print(f"pass in {time.monotonic() - began:.0f} s; load {load:.0f} at the start, {os.getloadavg()[0]:.0f} at the end", flush=True)
    finally:
        for number in (signal.SIGINT, signal.SIGTERM, signal.SIGHUP):
            signal.signal(number, signal.SIG_IGN)           # a second Ctrl-C must not leave half of it
        kill(folder)
        remove_sandboxes(folder)
        if real and not maker:                              # from here on nobody writes there any more
            for left in (Path(installed()["config_dir"]) / "projects").glob(re.sub(r"[^a-zA-Z0-9]", "-", str(folder)) + "*"):
                shutil.rmtree(left)
        if t and (real or maker):
            print(t.about(), flush=True)
        if t and t.pool:
            print(t.pool.said(), flush=True)
            t.pool.clear()
        if copy and t:
            t.copy(copy)                                    # if this fails, the folder stays
        if "--keep" not in sys.argv:
            remove(folder)
