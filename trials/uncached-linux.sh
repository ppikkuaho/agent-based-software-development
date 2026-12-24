#!/bin/sh
# uncached-linux.sh: go vet and all Go tests of this checkout on a Linux machine of the pool, with an empty compile
# cache. It ends with 0 if they pass, 1 if they fail and 75 if it could not judge; the last line says which. It needs
# OFFLOAD_INPUTS, the folder with modules.tar.gz and the Go for Linux of the version installed here.
work=$(mktemp -d) || exit 75
trap 'rm -rf "$work"' EXIT
unknown() { echo "uncached-linux: could not judge: $1"; exit 75; }
within() { perl -e 'alarm shift; exec @ARGV' "$@"; } # SECONDS COMMAND...

cd "$(dirname "$0")/.." || unknown "no checkout"
sdk=$OFFLOAD_INPUTS/$(go env GOVERSION).linux-amd64.tar.gz modules=$OFFLOAD_INPUTS/modules.tar.gz
for input in "$sdk" "$modules"; do
	[ -f "$input" ] || unknown "the input $input is missing"
done

# In the job. offload ends with 1 for a job taken away as for a failed test, and returns no files of such a job. So only
# a status in OFFLOAD_OUT is a verdict, and it is written last. The empty environment is the one of the checks.
job='
for archive in "$OFFLOAD_INPUTS"/*.tar.gz; do tar -xzf "$archive" -C "$OFFLOAD_CACHE" || exit 75; done
mkdir "$OFFLOAD_CACHE/home" || exit 75
env -i HOME="$OFFLOAD_CACHE/home" PATH="$OFFLOAD_CACHE/go/bin:/usr/local/bin:/usr/bin:/bin" TZ=Europe/Helsinki \
	GOCACHE="$OFFLOAD_CACHE/gocache" GOMODCACHE="$OFFLOAD_CACHE/gomodules" GOPROXY="file://$OFFLOAD_CACHE/modules" \
	GOSUMDB=off GOTOOLCHAIN=local GOMAXPROCS="$OFFLOAD_NCPUS" sh -c "go vet ./... && go test -count=1 ./..." </dev/null
echo $? >"$OFFLOAD_OUT/status"
'
# The 20 minutes include the wait for a machine: until this ends, no newer version gets its long tests.
within 1200 offload any --project gui2 -n uncached-linux --class background --ncpus 4 --mem 2G --wait-for-memory \
	--disk 4096 --expected-seconds 300 --max-runtime-seconds 900 -i "$sdk" -i "$modules" -o "$work/result" \
	-- bash -c "$job" 2>"$work/offload"
ended=$?
cat "$work/offload"
id=$(grep -o '[^ ]*-uncached-linux-[0-9]*-[0-9]*-[0-9a-f]*' "$work/offload" | tail -n 1) # before it, offload can name old jobs
if [ -n "$id" ] && [ ! -f "$work/result/out/status" ]; then
	# A slow answer at the end can leave the outcome of a finished job behind: seen on 2026-12-24, after all had passed.
	sleep 10
	within 120 offload fetch "$id" -o "$work/result"
	# If the job has not ended, it would still take a machine, for nobody.
	[ -f "$work/result/out/status" ] || within 60 offload stop "$id"
fi
case $(cat "$work/result/out/status" 2>/dev/null) in
0) echo "uncached-linux: passed"; exit 0 ;;
[1-9]*) echo "uncached-linux: failed"; exit 1 ;;
esac
unknown "the job in the pool has no outcome (offload ended with $ended)"
