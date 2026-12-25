#!/bin/sh
# check.sh: the check "freehand" of pipeline.json. Makes a build of the files that are there and runs test.sh against
# it, with or without Git. It relies on python3.14, patch and shasum, and for a complete build on go and a C compiler; the
# rest are its inputs.
set -eu
: "${GUI2_INPUTS:?}" # before the trap: with one, the sh of macOS ends with 0 when a variable is missing
cd "$(dirname "$0")/../../../.."
work=$(mktemp -d); trap 'rm -rf "$work"' EXIT # outside the checkout, which build.sh wants clean
python3.14 -m venv --without-pip "$work/python"
tar -xzf "$GUI2_INPUTS/freehand-python.tar.gz" -C "$work/python/lib/python3.14/site-packages"
FREEHAND=$GUI2_INPUTS/FreeHand-5415e45.zip PYTHON=$work/python/bin/python ./build.sh "$work/build"
sh internal/sessions/freehand/tests/test.sh "$work/build" 2>&1
