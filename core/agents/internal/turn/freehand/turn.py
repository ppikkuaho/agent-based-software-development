"""One turn of one agent: it takes the messages that wait in its inbox and works until it has nothing more to do.
The same command begins a conversation, goes on with it, and goes on after a break."""
import contextlib
import fcntl
import hashlib
import json
import os
import signal
import subprocess
import sys
import tempfile
import time
import types
from pathlib import Path

here = Path(__file__).resolve().parent                  # the unpacked Freehand, see core/build.sh
sys.path[:0] = [str(here), str(here / "src")]
from freehand import session  # noqa: E402
from freehand.runtime import agent as freehand, auth, compaction, shellenv  # noqa: E402
import makers  # noqa: E402
import shorten  # noqa: E402

DONE = "done", "idle"                                   # how a turn ends well, here and in the window
# A failure with status 200 has only a code. These say that the request itself was refused, or that the Claude program
# did what claude.py does not know. Both would happen again.
REFUSED = {"invalid_request_error", "validation_error", "content_policy_violation", "model_not_found", "unknown_behavior"}

# What stands before each command of the agent, so that it reaches only its own places. Nothing: no box. The Claude program
# and its login stay outside. In Freehand's agent only the shell is started with Popen.
BOX = json.loads(os.environ.pop("CORE_BOX", "[]"))
# What goes through of all that the login shell sets. One env of an agent shows whatever is there, and the person's profile
# can have a key in it.
FROM_LOGIN = {"include_only": ["PATH", "LANG", "LC_*", "TMPDIR"]}


def from_login():
    """What a command gets from the login shell, which is asked once and outside the box: inside its files can be shut."""
    try:                                                # the first \0 ends what the profile itself prints
        said = subprocess.run(["bash", "-lc", r"printf '\0'; exec /usr/bin/env -0"], stdin=subprocess.DEVNULL,
                              stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, start_new_session=True, timeout=30,
                              check=True).stdout
    except subprocess.SubprocessError:                  # its text could have a key in it, so nobody sees it
        print("The login shell fails, so commands do without what it sets.", flush=True)
        said = b""
    pairs = dict(os.fsdecode(pair).partition("=")[::2] for pair in said.split(b"\0")[1:])
    env = {"PATH": os.environ["PATH"], **shellenv.filter_env(pairs, FROM_LOGIN)}
    # In front is in-box: what works in the box, under the names that agents know.
    return {**env, "PATH": f"{here / 'in-box'}:{env['PATH']}"}


LOGIN = from_login() if BOX else {}
# Git waits for its own tidying: in the background that loses its lock, and piles up.
GIT = {"GIT_CONFIG_COUNT": "1", "GIT_CONFIG_KEY_0": "maintenance.autoDetach", "GIT_CONFIG_VALUE_0": "false"}


def shell(argv, **how):
    """Starts the shell of one command. In the box it is no login shell: that would complain about its files each time."""
    how["env"] = {**how["env"], **LOGIN, **GIT}
    if BOX:
        program, _, command = argv
        argv = [*BOX, program, "-c", command]
    return subprocess.Popen(argv, **how)


freehand.subprocess = types.SimpleNamespace(**{**vars(subprocess), "Popen": shell})


def agents():
    """The inbox, login alarm and SSH settings outlast a conversation, unlike Freehand's own home."""
    return Path(os.environ["CORE_HOME"], "agents")


def session_dir(home):
    """Go's Turns.Own keeps a chain of child names under sessions even when the address starts with a slash."""
    address = os.environ["CORE_AGENT"]
    if address.startswith("/") and all(part not in ("", ".", "..") for part in address[1:].split("/")):
        address = address[1:]
    return home / "sessions" / address


def lend_ssh(h):
    """Has commands reach the pool's machines with a key that they cannot read: an ssh-agent holds it, bound to these
    machines. What ssh has to know, and no secret, lies where commands can read and not write: it decides what the key may
    do. Only the socket is in h, because the box opens none elsewhere."""
    turn = Path(sys.argv[0]).stem                       # the window's is another: it can be open beside a turn
    own, sock = agents() / "ssh" / f"{h.name}-{turn}", h / f"ssh-{turn}.sock"
    first, config, known = own / "sock", own / "config", own / "known_hosts"
    own.mkdir(parents=True, exist_ok=True)
    first.unlink(missing_ok=True)                       # of a turn that was killed before it moved it
    told, hosts, keys = [f'IdentityAgent "{sock}"', "IdentityFile none", f'UserKnownHostsFile "{known}"',
                         "StrictHostKeyChecking yes"], "", {}
    for name in freehand.read_json(Path(os.environ["CORE_HOME"], "machines/machines.json"), {}):
        if name == "here":                              # this Mac
            continue
        says = {}
        for line in outside("ssh", "-TG", name).splitlines():
            word, _, value = line.partition(" ")
            says.setdefault(word, []).append(value)
        if not says:                                    # the person's settings have a slip, and ssh has said where
            continue
        told += [f"Host {name}", *(f"{word} {says[word][0]}" for word in
                                   ("hostname", "port", "user", "hostkeyalias", "proxycommand", "connecttimeout",
                                    "serveraliveinterval", "batchmode") if word in says)]
        alias = says.get("hostkeyalias", says["hostname"])[0]
        for file in says["userknownhostsfile"][0].split():
            hosts += outside("ssh-keygen", "-F", alias, "-f", file, stderr=subprocess.DEVNULL)      # not each is there
        for key in map(os.path.expanduser, says["identityfile"]):
            if os.path.exists(key):
                keys.setdefault(key, []).extend(["-h", f"{says["user"][0]}@{alias}"])
    known.write_text(hosts, encoding="utf-8")
    config.write_text("\n".join(told) + "\n", encoding="utf-8")
    # In the group of the turn or the window, so it ends with that, however that ends. Ctrl-C in the window is not for it.
    agent = subprocess.Popen(["ssh-agent", "-D", "-a", first, "-P", "none"], stdin=subprocess.DEVNULL,
                             stdout=subprocess.PIPE, stderr=subprocess.DEVNULL,
                             preexec_fn=lambda: signal.pthread_sigmask(signal.SIG_BLOCK, {signal.SIGINT}))
    agent.stdout.readline()                             # it speaks once it listens, or ends
    for key, where in keys.items():                     # once for each: a second time would undo the first
        outside("ssh-add", "-q", "-H", known, *where, key, env={**os.environ, "SSH_AUTH_SOCK": str(first)})
    with contextlib.suppress(OSError):                  # it did not start, and ssh-add has said so
        first.replace(sock)                             # only now: whoever listens there before would be given the key
    LOGIN["CORE_SSH_CONFIG"] = str(config)              # for in-box/ssh


def outside(*argv, stderr=None, **how):
    """What a program says that runs outside the box. It has no terminal, so none asks the person for a passphrase."""
    return subprocess.run(argv, stdin=subprocess.DEVNULL, stdout=subprocess.PIPE, stderr=stderr, text=True,
                          start_new_session=True, **how).stdout


def nobody_answers(exc, maker):
    """The plan is used up, the login is gone or the service fails, whatever the conversation says."""
    if isinstance(exc, auth.NeedLogin):
        return True
    if compaction.overflow(exc) or exc.code in maker.ends_the_turn:
        return False
    if exc.status == 200:
        return exc.code not in REFUSED
    return exc.status in (0, 401, 402, 408, 429) or exc.status >= 500


def paths(files):
    return files.read_text(encoding="utf-8").splitlines() if files.exists() else []


def in_full(name):
    """The block for one file that the role or the order names, read in the agent's folder, and where its commands can read."""
    try:
        text = subprocess.run([*BOX, "cat", os.path.abspath(name)], capture_output=True, check=True).stdout.decode("utf-8")
    except (subprocess.CalledProcessError, ValueError):
        text = "\0"
    if "\0" in text:
        return f"\n\n{name}: no such file{", or it is shut to you," if BOX else ""} at the start of your worktree."
    return f'\n\n<file path="{name}">\n{text}\n</file>'


def window(h):
    """Whether the person has this conversation open."""
    with open(h / "window", "a") as f:
        try:
            fcntl.flock(f, fcntl.LOCK_SH | fcntl.LOCK_NB)
        except BlockingIOError:
            return True
    return False


def messages(*quiet):
    """What waits, the lowest number first. With ".quiet" also what is heard at the next step, but begins no turn."""
    inbox = session_dir(agents()) / "inbox"
    return sorted((f for f in inbox.glob("*") if f.stem.isdigit() and f.suffix in ("", *quiet)),
                  key=lambda f: int(f.stem))


def pending_mail():
    """The waiting messages and their file indexes, without taking them."""
    return {f: freehand.read_json(f.with_suffix(".index"), {}) for f in messages(".quiet")}


def ended(h):
    """How the last turn ended, or "running" if it is not over: at work, given away or broken off."""
    return freehand.read_json(h / ".state/meta.json", {}).get("status", "running")


class GiveWay(Exception):
    """The person's window goes on with this conversation."""


class Worker(shorten.Agent):
    supplied = {}                                       # name in the delivered front -> document (True) or path (False)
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
        return self.maker.credentials(force_refresh)

    def start(self):
        resumed = super().start()
        self.maker.apply_window(self)
        return resumed

    def give_way(self, *, transcript_saved):
        if window(self.h):
            self.meta["status"] = "running"
            if not transcript_saved:
                self.save_transcript()
            self.save_meta()
            raise GiveWay

    def take_pending(self, limit=None):
        self.give_way(transcript_saved=False)           # a command result may still be in memory only
        mail = pending_mail()
        self.taken = tuple(mail)
        texts = [] if self.items else [self.initial_front(mail)]
        texts.extend(self.with_files(f.read_bytes(), paths(f.with_suffix(".files")), index) for f, index in mail.items())
        self.added = len(texts)
        return [(t, []) for t in texts]

    def initial_front(self, mail=None):
        """The window needs the front before the person's first word, before take_pending takes the mail."""
        if mail is None:
            mail = pending_mail()
        return self.front(mail.values())

    def front(self, orders=()):
        """What begins the conversation: Freehand's context, then front and files, which crew has written, files first."""
        message = self.h / "front"
        with open(self.h / "front.lock", "a") as lock:
            fcntl.flock(lock, fcntl.LOCK_SH)
            raw = message.read_bytes()
            names = paths(self.h / "files")
            index = message.with_suffix(".index")
            data = index.read_text(encoding="utf-8") if index.exists() else ""
        order_docs = {name for order in orders for name, (_, end) in order.items() if end}
        names = [name for name in names if name not in order_docs]
        self.supplied = dict.fromkeys(names, False)
        digest, _, docs = data.partition("\n")
        if digest == hashlib.sha256(raw).hexdigest():
            self.supplied.update((name, True) for name, (_, end) in (json.loads(docs) or {}).items() if end)
        return session.context_block(Path.cwd(), project=False) + self.with_files(raw, names)

    def with_files(self, raw, names, ranges=None):
        """The front or a numbered message, followed by the files crew put beside it."""
        if ranges:
            for start, end in sorted((span for name, span in ranges.items() if self.supplied.get(name)), reverse=True):
                raw = raw[:start] + raw[end:]
            names = [name for name in names if name not in self.supplied]
        text = raw.decode("utf-8").replace("\r\n", "\n").replace("\r", "\n")
        if names:
            text += shorten.FILES
        return text + "".join(map(in_full, names))

    def hear(self):
        self.meta["status"] = "running"
        self.save_transcript()
        self.save_meta()                                # whoever goes on after a break has to know both
        self.heard()

    def heard(self):
        if self.added and self.edited_pending:          # the agent edited its conversation, and if the maker refuses that,
            good = self.state_dir / "transcript.last_good.json"             # Freehand goes back to this one
            before = freehand.read_json(good, {"items": []})["items"]
            freehand.write_json(good, {"items": before + self.items[-self.added:]})
        for f in self.taken:                            # now the conversation has them, whatever happens
            f.rename(f.with_suffix(".heard"))
        self.taken, self.added = (), 0

    def _send_request(self, token, kind):
        """Every request goes through here, also one for a summary. crew tells the person as long as the file is new."""
        while True:
            try:
                return super()._send_request(token, kind)
            except makers.RetryRequest as exc:
                self.wait(exc, makers.AGAIN_S)
            except auth.NeedLogin as exc:
                (agents() / "no-login").write_text(f"{exc}\n", encoding="utf-8")
                raise

    def call_model(self):
        if not self._compacting:                        # compact_context() has done it, and an edit since then counts
            self.hear()
        self.told = False
        while True:
            wait = self.maker.until_the_plan_is_back()  # before asking: afterwards that moment can just have passed
            try:
                out = super().call_model()
                self.answered = True
                return out
            except (freehand.ModelError, auth.NeedLogin) as exc:
                if not nobody_answers(exc, self.maker):
                    if exc.code in self.maker.ends_the_turn:    # by its code Freehand would put words of its own there
                        raise freehand.ModelError(exc.status, self.maker.why(exc)) from None
                    raise
                self.wait(exc, wait)

    def wait(self, exc, seconds):
        self.tell(self.maker.why(exc))
        self._sleep(seconds)
        self.give_way(transcript_saved=True)            # an edit since hear() must stand

    def tool_bash(self, args, k):
        if self.answered:                               # once for an answer: a second time would undo an edit of the
            self.save_transcript(good=False)            # conversation by its first command. So a break in a command
            self.save_meta()                            # leaves the calls without results, and the agent is told
            self.answered = False
        return super().tool_bash(args, k)


def prepare(model, effort):
    makers.of(model)                                    # a name of no maker shows now, not only once it is this model's turn
    h = session_dir(auth.home())
    # The window and the turn share the prompt and settings, but the window must open while a command runs.
    with open(h / "prepare", "a") as lock:
        fcntl.flock(lock, fcntl.LOCK_EX)
        prompt = h / "prompt.md"
        if not prompt.exists():                         # even an empty prompt can be the person's edit
            with tempfile.NamedTemporaryFile(dir=h, prefix=".prompt-", delete=False) as part:
                part.write(session.PROMPT.read_bytes())
            os.replace(part.name, prompt)
        setting = shorten.setting(h, model, effort)
        freehand.write_json(h / "config.json", {
            **makers.of(setting["model"]).prepare(), "workdir": os.getcwd(), "bash_timeout_s": 660, **setting})
    if BOX and subprocess.run([*BOX, "ls", Path.home() / ".ssh"], capture_output=True).returncode:      # reading is shut
        lend_ssh(h)
    return h


def last_words(agent):
    agent.load_state()
    if agent.meta["status"] not in DONE:
        return agent.meta["finish_summary"]
    items = shorten.for_claude(agent.items)
    return next((compaction.text(i["content"]) for i in reversed(items) if i["role"] == "assistant"), "")


def main(model, effort):
    h = prepare(model, effort)
    wanted, waited = h / "wanted", False
    while True:
        agent = Worker(h)
        with contextlib.suppress(freehand.SessionBusy, GiveWay), agent._session_lock():
            beside, status = window(h), ended(h)
            # An earlier failure is a reason to try again, but not one that came while this turn waited.
            left = messages() or status == "running" or not waited and status not in DONE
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
