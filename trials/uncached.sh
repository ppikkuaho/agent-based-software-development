#!/bin/sh
# GUI2_INPUTS=~/.local/share/gui2/inputs sh trials/uncached.sh: go vet, all Go tests and those of our changes to Freehand, on
# this Mac and with an empty compile cache. It needs a clean checkout and what check.sh there names, and about a minute. The
# checks before a merge keep what is compiled, and most of them run on Linux. GUI2_TEST_SANDBOX adds the Go tests that need
# sandboxes, which look at all ports and are too slow for those checks (cmd/dev/closed_test.go). The long test `closed` runs
# the same Go tests on this Mac after every merge, with what is compiled already.
set -e
: "${GUI2_INPUTS:?}" # before the trap, see check.sh
cd "$(dirname "$0")/.."
GOCACHE=$(mktemp -d); export GOCACHE; trap 'rm -rf "$GOCACHE"' EXIT
go vet ./...
GUI2_TEST_SANDBOX=1 go test -count=1 ./...
sh internal/sessions/freehand/tests/check.sh
