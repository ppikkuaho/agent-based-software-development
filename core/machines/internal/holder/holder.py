"""The holder keeps a place on a machine and runs what it is given there, also
while nobody is connected.

    holder.py FOLDER NAME PROCESSORS IDLE

FOLDER is what our places on this machine share. This one is NAME: its socket is
NAME.sock, its files are in NAME/. After IDLE seconds without a run, and without
somebody who asks for the place, it ends. Holder and callers send lines of JSON;
the caller asks one thing for each connection. Runs with Python 3.9, macOS and
Linux.
"""
import contextlib
import ctypes
import fcntl
import glob
import hashlib
import json
import os
import resource
import shlex
import shutil
import signal
import socketserver
import subprocess
import sys
import threading
import time

INSIDE = sys.argv[1] == "inside"
FOLDER, NAME, PROCESSORS, IDLE = sys.argv[-4:]
PLACE = os.path.join(FOLDER, NAME)
if not INSIDE:
    GONE, ALIVE = os.pipe()  # Only the holder has the writing end, for its whole life.


class Run:
    def __init__(self, job):
        self.output = os.path.join(PLACE, "%d.output" % job["N"])
        self.end = None
        self.ended = threading.Event()
        with contextlib.ExitStack() as files:
            output = files.enter_context(open(self.output, "wb"))
            inherit = ()
            if not job["Commit"]:
                # Lock before launch. The helper keeps this open until it has ended the group.
                # Not the descriptor for stderr: even detached work can keep that one.
                lock = files.enter_context(open(self.output, "rb"))
                fcntl.flock(lock, fcntl.LOCK_EX)
                job["Holder"] = GONE
                inherit = (lock.fileno(), GONE)
            self.helper = subprocess.Popen(
                [sys.executable, os.path.abspath(__file__), "inside", FOLDER, NAME, PROCESSORS, IDLE],
                stdin=subprocess.PIPE, stdout=subprocess.PIPE, pass_fds=inherit,
                # On Linux, who opens /dev/stderr by name would empty a file, but not a pipe.
                stderr=subprocess.PIPE if job["Commit"] else output, start_new_session=True)
        threading.Thread(target=self.wait, args=(job,), daemon=True).start()

    def wait(self, job):
        pipe, self.helper.stderr = self.helper.stderr, None  # communicate would keep it in memory.
        if pipe:
            writer = threading.Thread(target=self.write, args=(pipe,), daemon=True)
            writer.start()
        said, _ = self.helper.communicate(json.dumps(job).encode())
        if pipe:
            # For what is still in the pipe. Not until nobody has it open: a program that
            # got away from the helper, as one can on macOS, would keep the run from its end.
            writer.join(1)
        # A helper that says nothing was stopped before it began, or it failed
        # and the reason is in the output.
        self.end = json.loads(said) if said else {"Exit": shell_code(self.helper.returncode)}
        self.ended.set()

    def write(self, pipe):
        with pipe, open(self.output, "ab", buffering=0) as output:
            while (piece := pipe.read1(65536)) and not self.ended.is_set():
                output.write(piece)

    def stop(self):
        self.helper.terminate()


class Caller(socketserver.StreamRequestHandler):
    runs = {}
    beginning = threading.Lock()
    token = str(time.time_ns())

    def handle(self):
        asked = json.loads(self.rfile.readline())
        try:
            getattr(self, "do_" + asked["Do"])(asked)
        except ConnectionError:
            pass  # The caller is gone and will ask again.
        except (OSError, LookupError) as problem:
            self.say(Error="%s: %s" % (type(problem).__name__, problem))

    def say(self, **words):
        self.wfile.write(json.dumps(words).encode() + b"\n")

    def do_who(self, asked):
        self.server.busy = time.monotonic()  # Whoever asks may be about to begin a run.
        df = subprocess.run(["df", "-Pk", FOLDER], stdout=subprocess.PIPE, check=True).stdout
        self.say(Token=self.token, Free=int(df.splitlines()[-1].split()[3]) / 2**20)

    def do_begin(self, asked):
        job = asked["Job"]
        with self.beginning:
            if job["N"] not in self.runs:
                if job["Commit"]:  # One copy at a time in a place.
                    for run in self.runs.values():
                        run.stop()
                        run.ended.wait()
                    self.runs.clear()  # A long run that a check has ended may come back here, to begin anew.
                self.runs[job["N"]] = Run(job)
        self.say()

    def do_stop(self, asked):
        if asked["N"] in self.runs:  # Otherwise a later copy has ended it.
            self.runs[asked["N"]].stop()
        self.say()

    def do_follow(self, asked):
        run = self.runs[asked["N"]]
        with open(run.output, "rb") as output:
            output.seek(asked["From"])
            quiet = 0
            while True:
                ended = run.ended.is_set()  # Before reading, so that nothing comes after it.
                piece = output.read(65536)
                if piece or quiet == 100:  # An empty piece every ten seconds: the place still answers.
                    self.say(Output=len(piece))
                    self.wfile.write(piece)
                    quiet = 0
                elif ended:
                    return self.say(End=run.end)
                else:
                    run.ended.wait(0.1)
                    quiet += 1


class Server(socketserver.ThreadingUnixStreamServer):
    daemon_threads = True
    request_queue_size = 128  # On macOS a full queue looks like a holder that is gone.
    busy = time.monotonic()

    def service_actions(self):  # The server calls it twice a second.
        if not Caller.beginning.acquire(blocking=False):
            return
        if not all(run.ended.is_set() for run in Caller.runs.values()):
            self.busy = time.monotonic()
        if time.monotonic() - self.busy > int(IDLE):
            os._exit(0)  # With the lock, so that no run has just begun.
        Caller.beginning.release()


def hold():
    os.makedirs(PLACE, exist_ok=True)
    socket = PLACE + ".sock"
    if os.path.exists(socket):
        os.remove(socket)
    Server(socket, Caller).serve_forever()


# What follows runs in the helper, one for each run. SIGCHLD, SIGTERM (stop) and
# SIGALRM (the limit) are blocked and only taken in step, so none can fall between
# two lines.
WAKE = {signal.SIGCHLD, signal.SIGTERM, signal.SIGALRM}


def inside():
    signal.pthread_sigmask(signal.SIG_BLOCK, WAKE)
    for wake in signal.SIGCHLD, signal.SIGALRM:
        signal.signal(wake, lambda *_: None)  # macOS drops what has no handler.
    began = time.monotonic_ns()
    job = json.load(sys.stdin)
    signal.alarm(job["Limit"])  # 0 is never.
    if job["Commit"]:
        exit = copy(job)
    else:
        exit = step(["/bin/bash", "-c", job["Command"]], job["Folder"], holder=job["Holder"])
    used = resource.getrusage(resource.RUSAGE_CHILDREN)
    print(json.dumps({"Exit": exit, "Used": {
        "Took": time.monotonic_ns() - began,
        "Processor": int((used.ru_utime + used.ru_stime) * 1e9),
        "Memory": used.ru_maxrss * (1 if sys.platform == "darwin" else 1024)}}))


def copy(job):
    """Runs prepare and the command in the files of the commit, and ends all that they started."""
    if sys.platform == "darwin":
        os.nice(10)  # The person's own programs go first.
    if sys.platform == "linux":  # Adopt what a run leaves behind: PR_SET_CHILD_SUBREAPER.
        if ctypes.CDLL(None, use_errno=True).prctl(36, 1, 0, 0, 0) != 0:
            raise OSError(ctypes.get_errno(), "prctl")
    # The same path each time, because Go's cache goes by it.
    files, index = os.path.join(PLACE, "copy"), os.path.join(PLACE, "index")
    # A short path, because tests make sockets in it, and macOS allows them 103 characters.
    memory = ("/dev/shm" if os.path.isdir("/dev/shm") else "/tmp") + "/core-" + short(PLACE)
    home = os.path.join(FOLDER, "home", short(job["Project"]))
    for folder in files, memory:
        clear(folder)
        os.mkdir(folder, 0o700)
    for left in index, index + ".lock":  # Git leaves the second if it is killed, and then refuses.
        if os.path.exists(left):
            os.remove(left)
    os.makedirs(home, exist_ok=True)
    # Git waits for its own tidying: in the background that loses its lock, and piles up.
    env = {"HOME": home, "TMPDIR": memory, "GOMAXPROCS": PROCESSORS,
           "PATH": "/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin",
           "GIT_CONFIG_COUNT": "1", "GIT_CONFIG_KEY_0": "maintenance.autoDetach", "GIT_CONFIG_VALUE_0": "false"}

    def shell(which):
        # A previous copy's .profile can change directory or exit successfully. Only the
        # shell back in the checkout counts, not anything printed on stdout or stderr.
        read, write = os.pipe()
        with os.fdopen(read, "rb", buffering=0) as started, os.fdopen(write, "wb"):
            os.set_blocking(read, False)  # Never wait for a background process to close its end.
            script = ('[ ! -f "$HOME/.profile" ] || . "$HOME/.profile"\n'
                      f'builtin cd -- {shlex.quote(os.path.abspath(files))} || builtin exit $?\n'
                      f'builtin printf + >&{write}\nexec {write}>&-\n' + job[which])
            exit = step([*(job["Box"] or []), "/bin/bash", "-c", script], files, env, pass_fds=(write,))
            if exit == 0 and started.read(1) != b"+":
                print(f"{which} did not start. Check $HOME/.profile.", file=sys.stderr)
                return 1
            return exit

    exit = step(["git", "--git-dir", job["Repository"], "--work-tree", files, "-c", "core.hooksPath=/dev/null",
                 "read-tree", "--reset", "-u", job["Commit"]], files, dict(os.environ, GIT_INDEX_FILE=index))
    if exit == 0 and job["Prepare"]:
        with open(os.path.join(FOLDER, "prepare.lock"), "w") as lock:
            while not signal.sigpending() & {signal.SIGTERM, signal.SIGALRM}:
                try:
                    fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
                    break
                except BlockingIOError:
                    time.sleep(0.1)
            exit = shell("Prepare")
    if exit == 0:
        exit = shell("Command")
    end_all(PLACE, memory)
    clear(memory)
    if exit is None:  # Said only now, when nobody is left who could write after it.
        print("\nThe check did not end within %d seconds." % job["Limit"], file=sys.stderr, flush=True)
        exit = shell_code(-signal.SIGKILL)
    return exit


def stop_on_loss(holder):
    os.read(holder, 1)  # EOF: the holder itself is gone, not just its caller.
    os.kill(os.getpid(), signal.SIGTERM)


def step(command, folder, env=None, pass_fds=(), holder=None):
    """Runs one command to its end, or to a stop, and ends its process group.
    After a stop it never gives 0, so that no other step follows. None: the limit
    has ended it, or was over before it."""
    if signal.SIGTERM in signal.sigpending():
        return shell_code(-signal.SIGKILL)
    if signal.SIGALRM in signal.sigpending():
        return None
    stopped = over = False
    child = subprocess.Popen(command, cwd=folder, env=env, stdin=subprocess.DEVNULL, stdout=sys.stderr,
                             start_new_session=True, pass_fds=pass_fds,
                             preexec_fn=lambda: signal.pthread_sigmask(signal.SIG_UNBLOCK, WAKE))
    if holder is not None:  # After the fork: preexec_fn needs a single thread.
        try:
            threading.Thread(target=stop_on_loss, args=(holder,), daemon=True).start()
        except RuntimeError:  # No thread available. Never leave the turn running unsupervised.
            end_group(child.pid)
            child.wait()
            raise
    while child.returncode is None:
        woken = signal.sigwait(WAKE)
        if woken != signal.SIGCHLD:
            stopped, over = stopped or woken == signal.SIGTERM, over or woken == signal.SIGALRM
            end_group(child.pid)
        try:
            pid = -1
            while pid != 0:  # Also what was adopted.
                pid, status = os.waitpid(-1, os.WNOHANG)
                if pid == child.pid:
                    child.returncode = os.waitstatus_to_exitcode(status)
        except ChildProcessError:
            pass
    end_group(child.pid)
    if over and child.returncode == -signal.SIGKILL:
        return None
    if over:  # It had just ended by itself. That counts, but no other step follows.
        os.kill(os.getpid(), signal.SIGALRM)
    return shell_code(child.returncode or (-signal.SIGKILL if stopped else 0))


def end_group(leader):
    try:
        os.killpg(leader, signal.SIGKILL)
    except (ProcessLookupError, PermissionError):
        pass  # Nobody is left. macOS says it the second way if only the dead are.


def end_all(*folders):
    """Ends all that is below this process. Whoever loses its parent comes up to it.
    Not so on macOS: there it ends all that work in one of the folders or below it."""
    real = tuple(os.path.realpath(folder) + "/" for folder in folders)  # As lsof says them.
    while sys.platform == "darwin":
        listed = subprocess.run(["/usr/sbin/lsof", "-w", "-a", "-u", str(os.getuid()), "-d", "cwd", "-Fpn"],
                                stdout=subprocess.PIPE).stdout.decode(errors="replace")
        found, pid = False, 0
        for line in listed.splitlines():  # pPID, and then nFOLDER for it
            if line[0] == "p":
                pid = int(line[1:])
            elif line[0] == "n" and (line[1:] + "/").startswith(real):
                found = True
                try:
                    os.kill(pid, signal.SIGKILL)
                except ProcessLookupError:
                    pass
        if not found:
            return
    while True:
        parents = {}
        for path in glob.glob("/proc/[0-9]*/stat"):
            try:
                with open(path) as stat:
                    parents[int(path.split("/")[2])] = int(stat.read().rpartition(")")[2].split()[1])
            except OSError:
                pass  # It has just ended.
        below = {os.getpid()}
        while True:
            more = {pid for pid, parent in parents.items() if parent in below} - below
            if not more:
                break
            below |= more
        for pid in below - {os.getpid()}:
            try:
                os.kill(pid, signal.SIGKILL)
            except ProcessLookupError:
                pass
        try:
            os.wait()
        except ChildProcessError:
            return


def clear(folder):
    if os.path.exists(folder):
        # Tests and Go leave folders in which nothing may be removed.
        subprocess.run(["chmod", "-R", "u+rwX", folder])
        shutil.rmtree(folder)


def shell_code(code):
    return code if code >= 0 else 128 - code


def short(path):
    return hashlib.sha256(path.encode()).hexdigest()[:12]


inside() if INSIDE else hold()
