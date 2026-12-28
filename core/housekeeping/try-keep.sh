#!/bin/sh
# try-keep.sh: keep.sh with stand-ins for core, in a folder of its own. A stand-in logs what it does, is up when there
# is a file `up`, and ends when there is a file `end`. Nothing hangs on how fast the machine is, but for the limits.
D=$(mktemp -d) && D=$(cd "$D" && pwd -P) || exit
clean() { while pkill -KILL -f "$D/"; do sleep 0.1; done; cd /; rm -rf "$D"; }
trap clean EXIT; trap 'exit 1' HUP INT TERM
cp "$(dirname "$0")/keep.sh" "$D/"; cd "$D" || exit
mkdir -p versions/a versions/b versions/bad
cat > good <<'END'
#!/bin/sh
v=$(dirname "$0"); echo "${v##*/} begins" >> log
while test ! -e end; do
	if test -e up; then echo "$v" > current; rm next up; echo "${v##*/} is up" >> log; fi
	sleep 0.1
done
rm end; echo "${v##*/} ends"
END
cat > broken <<'END'
#!/bin/sh
v=$(dirname "$0"); echo "${v##*/} fails" >> log; echo 'panic: no such column' >&2; exit 2
END
echo 'printf "%s\n" "$*" >> told' > tell # it runs in this folder
chmod +x good broken; cp good versions/a/core; cp good versions/b/core; cp broken versions/bad/core
fail() { echo "FAILED: $1"; echo '-- log'; cat log; for f in current next failed ended; do echo "-- $f"; cat $f; done; exit 1; } 2>&1
wait_for() { # COMMAND: until it is true
	n=0; until eval "$1"; do test $((n += 1)) -le 100 || fail "not within ten seconds: $1"; sleep 0.1; done
}
logged() { wait_for "test \"\$(grep -cx '$2' log)\" -ge $1"; } # TIMES LINE
is() { test "$1" = "$2" || fail "'$1' is not '$2'"; }
use() { echo "$D/versions/$1" > next; touch end; } # what core does in Use
swap() { cp "$1" new; mv -f new versions/b/core; } # b may be running
start() { PAUSE=1 MINUTE=5 sh "$D/keep.sh" & k=$!; }
restart() { kill -9 $k; wait $k 2> /dev/null; start; }

: > log; echo "$D/versions/a" > current; start
logged 1 'a begins'; use b; logged 1 'b begins'; touch up; logged 1 'b is up'

use bad; logged 2 'b begins' # turned back
is "$(cat failed)" "$D/versions/bad
panic: no such column"
is "$(cat current)" "$D/versions/b"; test ! -e next || fail 'next is still there'
rm failed

echo "$D/versions/b" > next; touch end; logged 3 'b begins' # it was up, and ended before it had removed next
test ! -e next -a ! -e failed || fail 'a version that was up counts as failed'
is "$(cat ended)" 'b ends'

touch end; logged 4 'b begins' # its second short end; those for b and of bad are none
test ! -e told || fail 'the person is told before the third short end'
swap broken; touch end; logged 2 'b fails' # the one in use ends again and again
crash='GUI 2 keeps crashing, and no work goes on. Tell Claude Code to get it going again.'
is "$(head -n 2 told)" "$crash
$crash" # at the third short end and at the fourth
sleep 1; test "$(grep -c 'b fails' log)" -le 5 || fail 'no pause between two starts'
rm -f end; swap good; logged 5 'b begins'

sleep 5; rm told; touch end; logged 6 'b begins' # a run of a minute, and the count begins again
touch end; logged 7 'b begins'; touch end; logged 8 'b begins'
test ! -e told || fail 'a run of a minute does not begin the count again'
touch end; logged 9 'b begins'; is "$(cat told)" "$crash"

use a; logged 2 'a begins'; restart; logged 3 'a begins' # keep.sh itself ends in a trial
wait_for "test \$(pgrep -f '$D/versions/' | wc -l) -eq 1" # the core that outlived it is gone
touch up; logged 1 'a is up'; is "$(cat current)" "$D/versions/a"; test ! -e failed || fail 'a counts as failed'

# Interrupted after recording the failure, before removing next. This time b would stay up.
echo "$D/versions/b" > next
failure="$D/versions/b
panic: first try
at startup"
echo "$failure" > failed
for try in 1 2; do
	: > log; restart; wait_for 'test -s log'
	is "$(cat log)" 'a begins'
	is "$(cat current)" "$D/versions/a"; test ! -e next || fail 'the failed trial is still next'
	is "$(cat failed)" "$failure"
done

cp -R versions/b versions/b2 # same build, different exchange
use b2; logged 1 'b2 begins'; touch up; logged 1 'b2 is up'
is "$(cat current)" "$D/versions/b2"; is "$(cat failed)" "$failure"
echo 'core is kept running, a version that cannot start is turned back, and the person hears when core keeps crashing'
