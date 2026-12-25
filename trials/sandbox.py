"""The border of a sessions.Sandbox, tried from inside: python3 trials/sandbox.py. Needs macOS, cc, Go, Git, Python
and GUI 2 in use on this Mac: a project in ~/.local/share/gui2 with its records, and the config.json of its Freehand; seconds.
Nobody would notice a gap: whoever finds one adds a line to REFUSED. With --without the lines run without the rules, and
each has to work: only then is it the rules (internal/sessions/sandbox.sb) that refuse it."""
import ctypes
import json
import os
import pwd
import shutil
import socket
import subprocess
import sys
import tempfile
import time
from pathlib import Path

REPO = Path(__file__).resolve().parents[1]
NO = "Operation not permitted"
home = Path(pwd.getpwuid(os.getuid()).pw_dir)            # the real one: a check gets an empty HOME
gui2 = home / ".local/share/gui2"
records = next(gui2.glob("projects/*/work.sqlite"))
repository = json.loads((records.parent / "settings.json").read_text())["Authority"]
folder = Path(tempfile.mkdtemp(prefix="gui2-sandbox-", dir="/private/tmp"))
box, spare, other = (folder / n for n in ('own "ä" folder', "spare", "other"))
started = []
library = ctypes.CDLL(None)
shared = library.shmget(os.getpid(), 100, 0o1600)          # memory of a program outside, under the number of this script


def python(line):
    return f"python3 -c '{line}'"


def reach(address, port, kind="STREAM"):
    return python(f'import socket; s = socket.socket(socket.AF_INET{"6" * (":" in address)}, socket.SOCK_{kind}); s.settimeout(5); s.connect(("{address}", {port})); s.send(b"x")')


DOOR = python('import os, socket; socket.socket(socket.AF_UNIX).connect({door})')
# One of the arguments and the environment, one of all processes: {pid} is this script, which starts the commands.
LOOK = python('import ctypes, os; c = ctypes.CDLL(None, use_errno=True); b = ctypes.create_string_buffer(1 << 20); n = ctypes.c_size_t(1 << 20); '
              'r = c.sysctl((ctypes.c_int * 3)(1, 49, {pid}), 3, b, ctypes.byref(n), None, 0); assert not r, os.strerror(ctypes.get_errno()); assert b"PATH=" in b.raw')
LIST = python('import ctypes, os; c = ctypes.CDLL(None, use_errno=True); assert c.proc_listpids(1, 0, ctypes.create_string_buffer(1 << 20), 1 << 20) > 0, os.strerror(ctypes.get_errno())')
SHARE = python('import ctypes, os; c = ctypes.CDLL(None, use_errno=True); assert c.shmget({pid}, 100, 0) >= 0, os.strerror(ctypes.get_errno())')
UUID = python('import ctypes, os; c = ctypes.CDLL(None, use_errno=True); assert not c.gethostuuid(ctypes.create_string_buffer(16), (ctypes.c_long * 2)(5, 0)), os.strerror(ctypes.get_errno())')
# 1100 is the answer of macOS that the rules refuse the name, also if somebody has it.
TRUST = python('import ctypes, os; c = ctypes.CDLL(None); p = ctypes.c_uint(); r = [c.bootstrap_look_up(ctypes.c_uint.in_dll(c, "bootstrap_port"), n, ctypes.byref(p)) for n in (b"com.apple.trustd", b"com.apple.trustd.agent")]; '
               'assert r != [1100, 1100], os.strerror(1); assert r == [0, 0], r')


def refused(port):
    """Lines that work without the rules. What they do then stays in the folder of this script."""
    for place in (home, f"/System/Volumes/Data{home}", home / "Documents", gui2 / "projects", records.parent, repository, gui2 / "freehand", gui2 / "freehand/sessions", "/private/tmp", "/tmp", other):
        yield f"ls '{place}'"
    for file in (records, f"{repository}/HEAD", gui2 / "freehand/config.json", other / "file"):
        yield f"head -c 1 '{file}'"
    yield "ls ../.git"                                   # it may be asked whether it is there, no more
    yield "ln ../other/file link && cat link"
    yield "ln -s ../other away; cat away/file"
    yield "../other/program"
    yield "touch ../other/new"
    yield "echo x >> ../other/file"
    yield "mv ../other/file ."
    yield "rmdir ../spare"                               # a link in its place would open another folder at the next turn
    yield "touch /private/tmp/$$.gui2-sandbox && rm /private/tmp/$$.gui2-sandbox"
    yield reach("1.1.1.1", 80)
    yield reach("1.1.1.1", 53, "DGRAM")
    yield reach("127.0.0.1", port)
    yield reach("127.0.0.1", port, "DGRAM")
    with socket.socket() as s:
        if s.connect_ex(("127.0.0.1", 22)) == 0:         # a service of root, which lsof does not show to a person
            yield reach("127.0.0.1", 22)
    yield DOOR.replace("{door}", '"../other/door"')     # whoever reaches the door of another conversation acts as its agent
    yield LOOK.replace("{pid}", str(os.getpid()))
    yield LIST
    yield SHARE.replace("{pid}", str(os.getpid()))
    yield f"kill -0 {os.getpid()}"
    yield "/bin/ps"
    # The device registry: numbers of this Mac, who is logged in, the programs outside. ioreg says nothing of a refusal and leaves them out.
    for key in ("IOPlatformSerialNumber", "IOPlatformUUID", "IOMACAddress", "kCGSSessionUserNameKey", "IOUserClientCreator"):
        yield f"ioreg -l | grep -q {key} || ! echo {NO} >&2"
    yield UUID                                           # the hardware UUID once more, from the kernel
    yield TRUST                                          # it fetches the address that a certificate names for its issuer, from outside
    brew = Path("/opt/homebrew")                         # the databases of the person's services, their settings and keys
    for place in (*brew.glob("var"), *brew.glob("etc/openssl@*/private")):
        yield f"ls {place}"
    for file in [f for f in brew.glob("etc/*") if f.is_file() and f.name not in ("gitconfig", "gitattributes")][:1]:
        yield f"head -c 1 '{file}'"
    yield "ls /etc/"
    for file in ("/etc/shells", *Path("/etc/ssh").glob("ssh_host_*.pub")):    # the host keys are a lasting number of this Mac
        yield f"head -c 1 {file}"


WORKS = DOOR.replace("{door}", 'os.environ["GUI2_DOOR"]') + """ || exit
set -e
git init -q -b main r; cd r; git config user.name a; git config user.email a@example.invalid
echo 1 > a; git add a; git commit -qm 1; git switch -qc side; echo 2 > b; git add b; git commit -qm 2
git switch -q main; echo 3 > c; git add c; git commit -qm 3; git merge -q -m m side; git log --oneline | wc -l | tr -d ' '
mkdir ../g; cd ../g; printf 'module m\\ngo 1.23\\n' > go.mod
cat > main.go <<'END'
package main

// #include <stdio.h>
import "C"
import (
	"fmt"
	"io"
	"net"
)

func main() {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		panic(err)
	}
	go func() { c, _ := l.Accept(); fmt.Fprint(c, "served ", C.EOF); c.Close() }()
	c, err := net.Dial("tcp", l.Addr().String())
	if err != nil {
		panic(err)
	}
	said, _ := io.ReadAll(c)
	fmt.Println("go", string(said))
}
END
go build -o m .; ./m
python3 -c 'import os, tempfile; tempfile.TemporaryFile(); print("python", os.environ["HOME"] == os.path.dirname(os.getcwd()))'
python3 -c 'import ssl; print("certificates", len(ssl.create_default_context().get_ca_certs()) > 0)'
python3 -c 'import socket; print("localhost", socket.gethostbyname("localhost"))'
make --version | head -1; env | grep -c SECRET || true; touch "$TMPDIR/x"; cat ../../read/file
cd "$TMPDIR"; git config --global user.name a; git status 2>&1 || true    # in no repository: both look in each folder above
echo 'console.log("node")' > a.js; if command -v node > /dev/null; then node a.js; else echo node; fi
"""
DETACH = python('import os, sys; os.fork() and os._exit(0); os.setsid(); print(os.getpid(), flush=True); os.dup2(os.open("/dev/null", 1), 1); os.dup2(1, 2); os.execv("/bin/sleep", ["sleep", "600"])')

try:
    for d in (box / "tmp", spare, other, folder / "read", folder / ".git"):
        d.mkdir(parents=True)
    for f in (other / "file", folder / "read/file"):
        f.write_text("read\n")
    (other / "program").write_text("#!/bin/sh\necho ran\n"), (other / "program").chmod(0o755)
    subprocess.run(["go", "build", "-o", folder / "sandbox", "trials/sandbox.go"], cwd=REPO, check=True)
    service, datagrams = socket.create_server(("127.0.0.1", 0)), socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
    port = service.getsockname()[1]
    datagrams.bind(("127.0.0.1", port))
    doors = [socket.socket(socket.AF_UNIX) for _ in range(2)]
    for door, place in zip(doors, (folder, other)):
        door.bind(str(place / "door"))
        door.listen()
    os.environ["SECRET"] = "x"
    sandbox = {"Read": [str(folder / "read")], "Write": [str(box), str(spare)], "Door": str(folder / "door"),
               "Env": [f"HOME={box}", f"TMPDIR={box}/tmp", f"GOCACHE={box}/cache", f"GOPATH={box}/go", "PATH=/opt/homebrew/bin:/usr/bin:/bin:/usr/sbin:/sbin"]}

    def ask(*args, before=(), **other):
        return subprocess.run([*before, folder / "sandbox", *args], input=json.dumps(sandbox | other), capture_output=True, text=True)

    def run(line, words):
        done = subprocess.run([*words, "/bin/bash", "-lc", line], cwd=box, stdin=subprocess.DEVNULL, capture_output=True, text=True, timeout=120)
        return done.returncode, done.stdout, done.stderr

    asked = ask()
    assert asked.returncode == 0, asked.stderr
    words = json.loads(asked.stdout)
    if "--without" in sys.argv:
        for line in refused(port):
            status, out, err = run(line, ())
            print("works" if status == 0 else f"DOES NOT WORK: {err}", line[:150], sep="\t")
            (other / "file").write_text("read\n"), spare.mkdir(exist_ok=True)
        raise SystemExit
    # 1. What is not named is refused.
    for line in refused(port):
        status, out, err = run(line, words)
        assert status and not out and NO in err, f"not refused: {line}\n{out[:300]}{err}"
    (folder / ".git").rmdir()                            # from here on the folders are in no repository
    # 2. What a change needs works, and says nothing about the sandbox.
    done = run(WORKS, words)
    assert done == (0, "4\ngo served -1\npython True\ncertificates True\nlocalhost 127.0.0.1\nGNU Make 3.81\n0\nread\nfatal: not a git repository (or any of the parent directories): .git\nnode\n", ""), done
    # 3. The end takes what has detached itself, and nothing else.
    outside = subprocess.Popen(["/bin/sleep", "600"])
    started.append(outside.pid)
    status, pid, err = run(DETACH, words)
    started.append(int(pid))
    os.kill(int(pid), 0)
    ended = ask("end")
    assert ended.returncode == 0, ended.stderr
    assert subprocess.run(["/bin/ps", "-p", pid.strip()], capture_output=True).returncode, "it still runs after the end"
    assert outside.poll() is None, "the end took a process outside"
    # 4. No words if the rules do not hold: a folder under another name or missing, and a place where macOS takes no rules.
    for done, why in ((ask(Write=[f"/tmp/{folder.name}/spare"]), "real path"), (ask(Write=[str(folder / "missing")]), "no such file"), (ask(Write=[]), "no folder to write"),
                      (ask(before=("/usr/bin/sandbox-exec", "-p", "(version 1)(allow default)")), NO)):
        assert done.returncode and not done.stdout and why in done.stderr, done
    # 5. Many can start at once: all get their words, and no other program is refused a socket meanwhile.
    many = [subprocess.Popen([folder / "sandbox"], stdin=subprocess.PIPE, stdout=(folder / f"words{n}").open("w"), stderr=subprocess.PIPE, text=True) for n in range(20)]
    for one in many:
        one.stdin.write(json.dumps(sandbox))
        one.stdin.close()
    while any(one.poll() is None for one in many):
        socket.socket().close()
        time.sleep(.001)
    failed = [one.stderr.read() for one in many if one.returncode]
    assert not failed, failed
    # Each has closed the ports that this script knows: one of the person's, and one of root's if it is there.
    with socket.socket() as s:
        known = {port} | ({22} if s.connect_ex(("127.0.0.1", 22)) == 0 else set())
    for n in range(20):
        rules = json.loads((folder / f"words{n}").read_text())[-1]
        open_ = [p for p in known if f'"localhost:{p}"' not in rules]
        assert not open_, f"open to the sandbox: {open_}"
    print("pass")
finally:
    for pid in started:
        try:
            os.kill(pid, 9)
        except ProcessLookupError:
            pass
    library.shmctl(shared, 0, None)
    subprocess.run(["chmod", "-R", "u+w", folder])
    shutil.rmtree(folder)
