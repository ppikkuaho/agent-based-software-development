#!/bin/sh
# test.sh BUILD [TEST...]: the tests of our changes to Freehand, against a complete build made by build.sh from this
# checkout. check.sh runs it on Linux, at dev check and before every merge.
here=$(cd "$(dirname "$0")" && pwd); build=$(cd "$1" && pwd) || exit 2; shift
test "$(cat "$build/commit")" = "$(git -C "$here" rev-parse HEAD)" || { echo 'this build is from another commit' >&2; exit 2; }
python=$(sed -n '1s/^#!\([^ ]*\).*/\1/p' "$build/gui2-freehand"); home=$(mktemp -d); status=0
# unittest loads each file, so no file has to start its own tests. It fails a file that has none (Python 3.12 and later).
for t in "$here"/test_*.py; do
	echo "$(basename "$t")"
	env -i HOME="$home" USER="$USER" PATH=/opt/homebrew/bin:/usr/bin:/bin LANG=en_US.UTF-8 TZ=Europe/Helsinki GUI2_TEST_BIN="$build/gui2" \
		"$python" -I -B -c 'import sys, unittest
sys.path[:0] = sys.argv[1:3]
try: __import__(sys.argv[3])
except SystemExit: sys.exit("ERROR: " + sys.argv[3] + ".py ended before its tests ran")
unittest.main(sys.argv[3], argv=sys.argv[3:])' \
		"$build/freehand/src" "$here" "$(basename "$t" .py)" "$@" || status=1
done
exit $status
