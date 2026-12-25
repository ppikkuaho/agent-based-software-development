#!/bin/sh
# check.sh: the check "core-turn" of pipeline.json. Makes core-freehand and core-window with core/build.sh and runs every
# test of the files test_*.py here against them, each in a process of its own and four at once. It relies on python3.14 and
# shasum; the rest are its inputs. Only what failed is shown.
set -eu
: "${GUI2_INPUTS:?}" # before the trap, see internal/sessions/freehand/tests/check.sh
cd "$(dirname "$0")"
work=$(mktemp -d); trap 'rm -rf "$work"' EXIT
python3.14 -m venv --without-pip "$work/python"
tar -xzf "$GUI2_INPUTS/freehand-python.tar.gz" -C "$work/python/lib/python3.14/site-packages"
FREEHAND=$GUI2_INPUTS/FreeHand-5415e45.zip PYTHON=$work/python/bin/python sh ../../../../build.sh "$work/build"
grep -o '^    def test_[a-z0-9_]*' test_*.py | sed 's/:    def / /' | xargs -n 2 -P 4 sh -c '
	said=$("$0/python/bin/python" -I -B "$1" "$0/build" -k "*.$2" 2>&1) || { echo "$said"; echo "FAILED: $1 $2"; exit 1; }
' "$work" 2>&1
