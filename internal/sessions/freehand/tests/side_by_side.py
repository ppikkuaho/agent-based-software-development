"""side_by_side.py SOURCE [TEXT...]: run every test beside this file, or those with one of the texts in their name.

Each has a process of its own, because the tests change the environment and replace parts of Freehand. What failed is
shown last, and its names after that: a result shows only the last lines."""
import subprocess
import sys
import time
import unittest
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path

HERE, SOURCE, TEXTS = Path(__file__).parent, sys.argv[1], sys.argv[2:]
RUN = "import sys, unittest; sys.path[:0] = sys.argv[1:3]; unittest.main(None, argv=sys.argv[2:])"


def names(file: Path) -> list[str]:
    try:
        __import__(file.stem)
    except SystemExit:
        sys.exit(f"ERROR: {file.name} ended before its tests ran")
    found = [t.id() for suite in unittest.defaultTestLoader.loadTestsFromName(file.stem) for t in suite]
    return found or sys.exit(f"ERROR: {file.name} has no tests")


def run(name: str) -> tuple[str, int, str]:
    began = time.monotonic()
    done = subprocess.run([sys.executable, "-I", "-B", "-c", RUN, SOURCE, str(HERE), name], text=True, errors="replace",
                          stdin=subprocess.DEVNULL, stdout=subprocess.PIPE, stderr=subprocess.STDOUT)
    print(f"{'FAILED' if done.returncode else 'left out' if 'skipped=' in done.stdout else 'ok':8} {time.monotonic() - began:5.1f} s  {name}", flush=True)
    return name, done.returncode, done.stdout


sys.path[:0] = [SOURCE, str(HERE)]
tests = [n for f in sorted(HERE.glob("test_*.py")) for n in names(f) if not TEXTS or any(t in n for t in TEXTS)]
with ThreadPoolExecutor(4) as pool:                 # others work on this machine too
    failed = [r for r in pool.map(run, tests) if r[1]]
for name, code, output in failed:
    print(f"\n{name} ended with {code}:\n{output}")
print(f"{len(tests)} tests, {len(failed)} failed", *(name for name, _, _ in failed), sep="\n")
sys.exit(bool(failed) or not tests)
