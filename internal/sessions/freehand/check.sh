#!/bin/sh
# check.sh: the check "freehand" of checks.json. Makes a complete build of this commit and runs test.sh against it, on any
# Linux machine of the pool. It relies on python3.14, git, patch, shasum and a C compiler there; the rest are its inputs.
set -eu
cd "$(dirname "$0")/../../.."
work=$(mktemp -d) # outside the checkout, which build.sh wants clean
python3.14 -m venv --without-pip "$work/python"
tar -xzf "$OFFLOAD_INPUTS/freehand-python.tar.gz" -C "$work/python/lib/python3.14/site-packages"
FREEHAND=$OFFLOAD_INPUTS/FreeHand-5415e45.zip PYTHON=$work/python/bin/python ./build.sh "$work/build"
{ status=0; sh internal/sessions/freehand/test.sh "$work/build" 2>&1 || status=$?; echo "$status" > "$work/status"; } | tee "$work/log"
status=$(cat "$work/status")
# A result shows only the last lines, and those of a later file can hide a failure. So name the failed tests again.
test "$status" = 0 || { echo; echo 'Failed. In short:'; grep -E '^(test_.*\.py$|FAIL: |ERROR: |Ran )' "$work/log" || :; }
exit "$status"
