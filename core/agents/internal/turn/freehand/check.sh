#!/bin/sh
# check.sh: the check "core-turn" of pipeline.json. Makes core-freehand with core/build.sh and runs test_turn.py against
# it. It relies on python3.14 and shasum; the rest are its inputs.
set -eu
: "${GUI2_INPUTS:?}" # before the trap, see internal/sessions/freehand/tests/check.sh
cd "$(dirname "$0")"
work=$(mktemp -d); trap 'rm -rf "$work"' EXIT
python3.14 -m venv --without-pip "$work/python"
tar -xzf "$GUI2_INPUTS/freehand-python.tar.gz" -C "$work/python/lib/python3.14/site-packages"
FREEHAND=$GUI2_INPUTS/FreeHand-5415e45.zip PYTHON=$work/python/bin/python sh ../../../../build.sh "$work/build"
"$work/python/bin/python" -I -B test_turn.py "$work/build" 2>&1
