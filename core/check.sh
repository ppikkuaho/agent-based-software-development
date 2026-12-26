#!/bin/sh
# check.sh: the check of core before a change gets to main: the tests of its parts, and beside them the whole program at work
# (trial.py), which mostly waits. Built first, or with an empty cache both would compile SQLite, and a place has 1 GB.
cd "$(dirname "$0")" && go build ./... || exit
said=$(mktemp); trap 'rm -f "$said"' EXIT
python3 trial.py > "$said" 2>&1 & trial=$!
go vet ./... && go test ./...; parts=$?
wait $trial; whole=$?
cat "$said"
test $parts = 0 || echo 'FAILED: the tests of the parts, see above'
test $whole = 0 || echo 'FAILED: trial.py, see above'
test $parts = 0 -a $whole = 0
