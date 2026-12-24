#!/bin/sh
# uncached.sh: go vet, all Go tests and those of our changes to Freehand, on this Mac and with an empty compile cache. The
# checks before a merge keep what is compiled, and most of them run on Linux. It needs OFFLOAD_INPUTS and a clean checkout.
set -e
cd "$(dirname "$0")/.."
GOCACHE=$(mktemp -d); export GOCACHE; trap 'rm -rf "$GOCACHE"' EXIT
go vet ./...
go test -count=1 ./...
sh internal/sessions/freehand/tests/check.sh
