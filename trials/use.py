"""What use.sh and keeper.sh do, with stand-ins for gui2, in a home of its own: python3 trials/use.py. Needs macOS, cc and Go;
half a minute."""
import hashlib
import os
import plistlib
import shutil
import subprocess
import tempfile
import time
from pathlib import Path

REPO = Path(__file__).resolve().parents[1]
folder = Path(tempfile.mkdtemp(prefix="gui2-use-")).resolve()
home = folder / "a home & more"                         # never the real one: both scripts work on $HOME
share = home / ".local/share/gui2"
app, projects = share / "app", [folder / "one", folder / "two"]
note = share / "keeper.txt"
env = {"HOME": str(home), "PATH": "/usr/bin:/bin:/usr/sbin:/sbin"}
keeper, helper = folder / "keeper.sh", folder / "gui2-helper"
started = []


def name(version):
    return hashlib.sha1(version.encode()).hexdigest()[:12]


def build(version, gui2="exit 0"):
    """A stand-in. gui2 is what its gui2 does; $2 is the project. None: there is no gui2."""
    b = folder / "builds" / version
    b.mkdir(parents=True)
    (b / "commit").write_text(hashlib.sha1(version.encode()).hexdigest() + "\n")
    if gui2 is not None:
        (b / "gui2").write_text(f"#!/bin/sh\n{gui2}\n")
        (b / "gui2").chmod(0o755)
    return b


def use(b, **more):
    return subprocess.run(["sh", REPO / "use.sh", b], env=env | more, capture_output=True, text=True)


def keep():
    note.unlink(missing_ok=True)
    said = subprocess.run([helper, keeper], env=env, capture_output=True, text=True)
    assert not said.returncode and not said.stdout + said.stderr, said
    end = time.monotonic() + 60                         # what outlives it writes this last
    while not note.exists():
        assert time.monotonic() < end, "no keeper.txt"
        time.sleep(0.02)


def current():
    return os.readlink(app / "current")


def trying():
    return (app / "trying").read_text().strip() if (app / "trying").exists() else None


def starting(age):
    """As the build in use writes it before it starts Freehand, so many seconds ago."""
    (folder / "start.log").write_text("no module named freehand\n")
    (app / "starting").write_text(f"{folder}/start.log\n")
    os.utime(app / "starting", (time.time() - age,) * 2)


def proved():
    """As the build in use does when Freehand has reported the conversation."""
    for f in ("starting", "trying"):
        (app / f).unlink(missing_ok=True)


def turned_back(version, to, why):
    assert (current(), trying()) == (name(to), None), (current(), trying())
    assert not (app / "starting").exists()
    assert why in (app / f"bad-{name(version)}").read_text()
    again = use(folder / "builds" / version)
    assert again.returncode and why in again.stderr and current() == name(to), again


def scenario():
    subprocess.run(["go", "build", "-o", helper, "./cmd/gui2-helper"], cwd=REPO, check=True)
    (folder / "seven").write_text("sleep 0.2; exit 7")
    assert subprocess.run([helper, folder / "seven"], capture_output=True).returncode == 7
    going_on()
    installed()
    shutil.rmtree(home)
    shutil.rmtree(folder / "builds")
    for p in projects:
        p.rmdir()
    turning_back()


def projects_in_use(gui2):
    """Both projects, and a build in use with nothing on trial."""
    for p in projects:
        p.mkdir(exist_ok=True)
        (share / "projects").mkdir(parents=True, exist_ok=True)
        (share / f"projects/.{p.name}.json").write_text(f'{{"Workspace": "{p}"}}')
    text = (REPO / "keeper.sh").read_text()
    assert "alarm 30" in text
    keeper.write_text(text.replace("alarm 30", "alarm 2"))
    app.mkdir()
    shutil.copytree(build("good", gui2), app / name("good"))
    (app / "current").symlink_to(name("good"))


def continued():
    """The projects that gui2 continue was called for since the last time."""
    calls = folder / "calls"
    said = calls.read_text().splitlines() if calls.exists() else []
    calls.unlink(missing_ok=True)
    return said


def going_on():
    projects_in_use(f'echo "$1 $2" >> {folder}/calls')
    one, two = projects
    both = [f"continue {one}", f"continue {two}"]
    keep()
    assert continued() == both and note.read_text() == f"{one}: can be read\n{two}: can be read\n", note.read_text()
    one.chmod(0)
    keep()
    one.chmod(0o755)
    assert continued() == both[1:] and f"{one}: ls: {one}: Permission denied\n" in note.read_text(), note.read_text()
    one.rename(folder / "away")
    keep()
    (folder / "away").rename(one)
    assert continued() == both[1:] and note.read_text() == f"{two}: can be read\n", note.read_text()
    # As if macOS let only the helper itself, and what runs while it does, read this folder.
    shim = folder / "ls-shim"
    shim.mkdir()
    (shim / "ls").write_text(f'#!/bin/sh\nps -axo command= | grep -q "^{helper} " || test "$1" = {two} || '
                             '{ echo "ls: $1: Operation not permitted" >&2; exit 1; }\n/bin/ls "$@"\n')
    (shim / "ls").chmod(0o755)
    path, env["PATH"] = env["PATH"], f"{shim}:{env['PATH']}"
    keep()
    env["PATH"] = path
    assert continued() == both[1:] and f"{one}: after the helper has ended: ls: {one}: Operation not permitted\n" in note.read_text(), note.read_text()
    print("every project goes on, except where the helper or what outlives it cannot read the folder, which is noted, or it is gone")

    use(build("bad", "exit 1"))
    keep()
    assert current() == name("good") and continued()[-2:] == both
    print("after a build was turned back the projects go on with the one before it")


def installed():
    agents = home / "Library/LaunchAgents"
    plist, program, shim, loaded = agents / "local.gui2.keeper.plist", share / "gui2-helper", folder / "launchctl-shim", folder / "loaded"
    shutil.copy(helper, app / "current/gui2-helper")
    shim.mkdir()
    (shim / "launchctl").write_text(f"""#!/bin/sh
case $1 in
bootstrap) cp {folder}/said {folder}/said-before-macos; test ! -e {loaded} && cp "$3" {loaded} &&
	"$(plutil -extract ProgramArguments.0 raw "$3")" "$(plutil -extract ProgramArguments.1 raw "$3")" > /dev/null 2>&1 & ;;
bootout) rm {loaded};;
print) test -e {loaded};;
esac
""")
    (shim / "launchctl").chmod(0o755)
    note.unlink()
    out, before_macos = folder / "said", folder / "said-before-macos"

    def files():
        return {f: f.read_bytes() for f in home.rglob("*") if f.is_file()}

    def run(what, script=REPO / "keeper.sh"):
        with out.open("w") as said:
            done = subprocess.run(["sh", script, what], env=env | {"PATH": f"{shim}:{env['PATH']}"}, stdout=said, stderr=subprocess.PIPE, text=True)
        assert done.returncode == 0 and not done.stderr, done
        return out.read_text()

    before = files()
    projects[0].chmod(0)
    said = run("install")
    projects[0].chmod(0o755)
    asks = before_macos.read_text()                     # what the person has read when macOS can ask
    assert asks.startswith("macOS may now ask whether gui2-helper may use files in your Documents folder. "), asks
    assert said == asks + (f"GUI 2's helper runs. It cannot read {projects[0]}, so that project goes on only when you open it "
                           f"with gui2 resume {projects[0]}.\n"), said
    job = plistlib.loads(plist.read_bytes())
    assert loaded.read_bytes() == plist.read_bytes() and job["ProgramArguments"] == [str(program), str(share / "keeper.sh")], job
    assert job["StandardOutPath"] == job["StandardErrorPath"] == str(share / "keeper.log"), job
    assert (share / "keeper.sh").read_bytes() == (REPO / "keeper.sh").read_bytes()
    first = program.stat()
    (app / "current/gui2-helper").write_text("of a later build")
    assert run("install") == asks + "GUI 2's helper runs and can read all projects.\n"
    assert program.stat().st_ino == first.st_ino and program.stat().st_mtime_ns == first.st_mtime_ns
    shutil.copy(helper, app / "current/gui2-helper")
    other = agents / "local.gui2.copy.plist"            # another job that macOS starts with the same program
    other.write_text(str(program))
    run("remove")
    assert program.exists() and not plist.exists() and not loaded.exists()
    other.unlink()
    run("install")
    run("remove", share / "keeper.sh")
    assert not loaded.exists() and files() == before, files().keys() ^ before.keys()
    print("installed, again without another program, and removed; the installation says what macOS may ask and what cannot be read")


def turning_back():
    projects_in_use("exit 0")

    a = build("a")
    assert use(a).returncode == 0
    shutil.rmtree(a)                                    # the folder of builds keeps only the newest
    assert (current(), trying()) == (name("a"), name("good")) and (app / "current/gui2").exists()
    starting(300)
    assert use(build("b")).returncode == 0
    keep()                                              # what a left behind says nothing about b
    assert (current(), trying()) == (name("b"), name("good"))
    print("a copy; trying names the last proved build, also after a second version")

    starting(60)
    keep()
    assert current() == name("b")
    starting(200)
    keep()
    turned_back("b", "good", "no module named freehand")
    print("a start older than two minutes turns back, and the marked build is refused")

    faults = {"records": 'case $2 in */two) echo cannot open the records; exit 1;; esac', "missing": None,
              "hangs": "echo it hangs; trap '' ALRM; sleep 60"}         # a Go program ignores this signal too
    for version, gui2 in faults.items():
        assert use(build(version, gui2)).returncode == 0
        keep()
        turned_back(version, "good", f"gui2 status {projects[1 if version == 'records' else 0]} failed.")
    print("a gui2 that cannot open one project, is missing or hangs turns back")

    # This one gets its successor while the keeper is asking it.
    use(build("late", f"sh {REPO}/use.sh {build('next')}; exit 1"))
    keep()
    assert (current(), trying()) == (name("next"), name("good")) and (app / f"bad-{name('late')}").exists()
    print("a build that is replaced while it is asked is marked, and its successor stays")

    proved()
    broken = "test ! -e $2/broken"
    use(build("old", broken))
    proved()
    use(build("new", broken))
    (projects[0] / "broken").touch()
    keep()
    assert (current(), trying()) == (name("new"), name("old")) and not (app / f"bad-{name('new')}").exists()
    print("a project that fails with both builds turns nothing back")

    use(app / name("old"))                              # by hand, before new was proved
    starting(200)
    keep()
    assert current() == name("old") and not (app / f"bad-{name('old')}").exists()
    print("after going back by hand to the build in trying, there is nothing to turn back to")
    proved()

    shim = folder / "shim"
    shim.mkdir()
    (shim / "mv").write_text('#!/bin/sh\nfor to; do :; done\ncase $to-$WHEN in */current-before) kill -9 $PPID; exit;; esac\n'
                             '/bin/mv "$@"\ncase $to-$WHEN in */current-after) kill -9 $PPID;; esac\n')
    (shim / "mv").chmod(0o755)
    for when, there in (("before", "old"), ("after", "after")):
        b = build(when)
        starting(200)                                   # by the build before
        assert use(b, WHEN=when, PATH=f"{shim}:{env['PATH']}").returncode == -9
        keep()                                          # and nothing counts against the new one
        assert current() == name(there) and (app / "current/gui2").exists() and trying() == name("old")
        assert use(b).returncode == 0 and (current(), trying()) == (name(when), name("old"))
        starting(200)
        keep()
        turned_back(when, "old", "An agent did not start.")
    print("killed before and after the link: a complete build is in use, and running it again finishes the work")

    for n in range(1, 11):
        b = build(f"v{n}")
        if n == 3:                                      # a program: ps shows it with the path of the link
            subprocess.run(["cc", "-x", "c", "-o", b / "program", "-"], input="#include <unistd.h>\nint main(void){pause();}", text=True, check=True)
        assert use(b).returncode == 0
        if n == 2:
            (app / name("v2") / "script").write_text("read x\n")
            started.append(subprocess.Popen(["sh", app / name("v2") / "script"], stdin=subprocess.PIPE))
        if n == 3:
            started.append(subprocess.Popen([app / "current/program"]))
        if n <= 4:
            proved()
    left = {d.name for d in app.iterdir() if d.is_dir() and not d.is_symlink()}
    kept = {name(f"v{n}") for n in (10, 4, 9, 8, 7, 6, 2, 3)}   # in use, trying, the next four, two that run
    assert left == kept, (left - kept, kept - left)
    print("old folders are gone, except the one in use, the one in trying, the next four and two that a process runs from")

    began = time.monotonic()
    assert use(app / name("v6")).returncode == 0 and current() == name("v6")
    print(f"going back by hand took {time.monotonic() - began:.1f} s")


try:
    scenario()
    print("pass")
finally:
    for process in started:
        process.kill()
        process.wait()
    for p in projects:
        if p.exists():
            p.chmod(0o755)
    shutil.rmtree(folder)
