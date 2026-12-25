#!/bin/sh
# test.sh BUILD [TEST...]: the tests of our changes to Freehand, against a build made by build.sh from this checkout,
# or those with one of the given texts in their name. Without gui2 in the build, the tests that call it are left out.
here=$(cd "$(dirname "$0")" && pwd); build=$(cd "$1" && pwd) || exit 2; shift
# Without Git there is no commit to compare: check.sh has just made the build from the same files.
test ! -e "$here/../../../../.git" || test "$(cat "$build/commit")" = "$(git -C "$here" rev-parse HEAD)" ||
	{ echo 'this build is from another commit' >&2; exit 2; }
python=$(sed -n '1s/^#!\([^ ]*\).*/\1/p' "$build/gui2-freehand"); home=$(mktemp -d); trap 'rm -rf "$home"' EXIT
env -i HOME="$home" USER="$USER" PATH=/opt/homebrew/bin:/usr/bin:/bin LANG=en_US.UTF-8 TZ=Europe/Helsinki GUI2_TEST_BIN="$build/gui2" \
	"$python" -I -B "$here/side_by_side.py" "$build/freehand/src" "$@"
