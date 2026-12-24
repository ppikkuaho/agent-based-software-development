"""What only the old way to main needs: the merge queue and its policy, a stand-in for the pool, and dev check. Deleted
after the change-over, with the lines of kit.py that name it."""
import io
import json
import os
import shutil
import subprocess
import tarfile

from kit import REPO, answer, cannot_judge, command

STAND_IN = "2d1b513d588f980eeddcc9e947dc1aca48f59c97"   # a commit that has it, in the tests of internal/development


def policy(t):
    (t.project / "landing.toml").write_text(t.run("gui2", "prepared", "policy", t.project) + "\n")
    t.git("add", "landing.toml")


class Way:
    def __init__(self, trial):
        t, landing = trial, shutil.which("landing")
        if not landing or not shutil.which("go"):
            cannot_judge("the old way to main needs landing and go")
        for d in ("queue", "pool", "inputs", "stand-in"):
            (t.folder / d).mkdir()
        for name, member in (("go.tgz", "go/bin/go"), ("modules.tgz", "modules/list")):
            with tarfile.open(t.folder / "inputs" / name, "w:gz") as f:
                f.addfile(tarfile.TarInfo(member), io.BytesIO())
        source = subprocess.run(["git", "archive", STAND_IN, "go.mod", "go.sum", "internal"], cwd=REPO, capture_output=True)
        if source.returncode:
            cannot_judge(source.stderr.decode())
        with tarfile.open(fileobj=io.BytesIO(source.stdout)) as f:
            f.extractall(t.folder / "stand-in", filter="data")
        made = subprocess.run(["go", "test", "-p", "2", "-c", "-o", "../pool-stand-in", "./internal/development"],
                              cwd=t.folder / "stand-in", capture_output=True, text=True)
        if made.returncode:
            cannot_judge(made.stderr)
        self.script(t, "offload", f"GUI2_TEST_AS=offload GUI2_TEST_POOL={t.folder}/pool GUI2_TEST_OWNER={os.getpid()} exec {t.folder}/pool-stand-in")
        self.script(t, "landing", f"exec {os.path.realpath(landing)}")
        t.env |= {"GUI2_AUTHORITY": str(t.authority), "GUI2_QUEUE_STATE": f"{t.folder}/queue",
                  "GUI2_GO_SDK": f"{t.folder}/inputs/go.tgz", "GUI2_GO_MODULES": f"{t.folder}/inputs/modules.tgz"}
        policy(t)
        (t.project / "checks.json").write_text(json.dumps({"check": {"run": ["sh", "check.sh"]}}))
        # The project's own check, the same for every way: a change with the word "broken" does not pass.
        (t.project / "check.sh").write_text("! grep broken *.txt\n")
        t.git("add", "checks.json", "check.sh")
        t.git("commit", "-qm", "seed")
        t.git("push", "-q", "origin", "main")
        with open(t.folder / "queue.log", "w") as log:
            subprocess.Popen([t.bin / "landing", "serve", "--repo", t.authority, "--state", t.folder / "queue"], cwd=t.folder, env=t.env,
                             stdout=log, stderr=log)

    @staticmethod
    def script(t, name, line):
        (t.bin / name).write_text(f'#!/bin/sh\n{line} "$@"\n')
        (t.bin / name).chmod(0o700)

    @staticmethod
    def hand_in():
        """What an implementer does with its commit. Says whether the check let it through."""
        check = answer((yield "dev check"))
        if check["Outcome"] == "fail":
            return False
        answer((yield command(f"dev submit {check['Revision']} {check['Run']}", Changes="c", Verification="v")))
        return True
