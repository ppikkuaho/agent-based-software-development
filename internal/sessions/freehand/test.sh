#!/bin/sh
# test.sh BUILD [TEST...]: the tests of our changes to Freehand, against a complete build made by build.sh from this
# checkout. check.sh runs it on Linux, at dev check and before every merge.
here=$(cd "$(dirname "$0")" && pwd); build=$(cd "$1" && pwd) || exit 2; shift
test "$(cat "$build/commit")" = "$(git -C "$here" rev-parse HEAD)" || { echo 'this build is from another commit' >&2; exit 2; }
python=$(sed -n '1s/^#!\([^ ]*\).*/\1/p' "$build/gui2-freehand"); home=$(mktemp -d); status=0
for t in "$here"/test_*.py; do
	echo "$(basename "$t")"
	env -i HOME="$home" USER="$USER" PATH=/opt/homebrew/bin:/usr/bin:/bin LANG=en_US.UTF-8 TZ=Europe/Helsinki GUI2_TEST_BIN="$build/gui2" \
		"$python" -I -c 'import runpy, sys; sys.path.insert(0, sys.argv.pop(1)); sys.argv = sys.argv[1:]; runpy.run_path(sys.argv[0], run_name="__main__")' \
		"$build/freehand/src" "$t" "$@" || status=1
done
exit $status
