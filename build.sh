#!/bin/sh
# build.sh FOLDER: everything GUI 2 runs from, built from the commit checked out here. The folder must be new: a build in
# use is never changed. FREEHAND names the archive of stock Freehand 5415e45, PYTHON an interpreter that has what
# Freehand needs. Without Git, as in the folder of a check, the build is for tests only: it is not signed, does not say
# what it was made from, and has only Freehand if the code of our programs is not there.
set -eu
cd "$(dirname "$0")"
git=; test ! -e .git || git=yes
test -z "$git" || test -z "$(git status --porcelain)" || { echo 'commit first: a build has to name what it was made from' >&2; exit 1; }
echo "1deaab8ab0200e5acf88327961375b0e7d84f972fd8e952bdc064ce41dde0be0  $FREEHAND" | shasum -a 256 -c - >/dev/null
mkdir "$1"; out=$(cd "$1" && pwd)
for b in gui2 dev gui2-helper; do
	test -n "$git" || test -d cmd || break
	go build -o "$out/$b" ./cmd/$b
	test -z "$git" || test "$(uname)" != Darwin ||
		said=$(codesign -f -s 'Developer ID Application' --timestamp=none -i local.gui2.$b "$out/$b" 2>&1) ||
		{ echo "cannot sign $b with a 'Developer ID Application' certificate: $said" >&2; exit 1; }
done
"$PYTHON" -I -m zipfile -e "$FREEHAND" "$out/unpacked"
mv "$out"/unpacked/FreeHand-* "$out/freehand"; rmdir "$out/unpacked"
for p in terminal claude; do patch -s -d "$out/freehand" -p1 < internal/sessions/freehand/$p.patch; done # in this order
cp internal/sessions/freehand/gui2.py internal/sessions/freehand/claude.py internal/sessions/freehand/names.py "$out/freehand/src/freehand/runtime/"
cat > "$out/gui2-freehand" <<PY
#!$PYTHON -I
import os, sys
sys.path.insert(0, os.path.join(os.path.dirname(os.path.realpath(__file__)), "freehand", "src"))
from freehand import cli
sys.exit(cli.main())
PY
chmod +x "$out/gui2-freehand"
test -z "$git" || git rev-parse HEAD > "$out/commit"
