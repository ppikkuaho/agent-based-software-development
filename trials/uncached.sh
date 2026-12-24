#!/bin/sh
# uncached.sh: go vet, all Go tests and those of our changes to Freehand, on this Mac and with an empty compile cache. The
# checks before a merge keep what is compiled, and most of them run on Linux. GUI2_TEST_SANDBOX adds the Go tests that need
# sandboxes, which look at all ports and are too slow for those checks (cmd/dev/closed_test.go). It needs GUI2_INPUTS and a clean checkout.
set -e
cd "$(dirname "$0")/.."
GOCACHE=$(mktemp -d); export GOCACHE; trap 'rm -rf "$GOCACHE"' EXIT
go vet ./...
GUI2_TEST_SANDBOX=1 go test -count=1 ./...
sh internal/sessions/freehand/tests/check.sh
