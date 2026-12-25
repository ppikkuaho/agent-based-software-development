#!/bin/sh
# build.sh FOLDER: the programs core and core-freehand in a new folder, to be started through PATH. FREEHAND names the
# archive of stock Freehand 5415e45, PYTHON the absolute path of an interpreter that has what Freehand needs. Where the
# code of core is not there, as in the check core-turn, only core-freehand is made.
set -eu
echo "1deaab8ab0200e5acf88327961375b0e7d84f972fd8e952bdc064ce41dde0be0  $FREEHAND" | shasum -a 256 -c - >/dev/null
mkdir "$1"; out=$(cd "$1" && pwd)
"$PYTHON" -I -m zipfile -e "$FREEHAND" "$out/unpacked"
mv "$out"/unpacked/FreeHand-* "$out/freehand"; rmdir "$out/unpacked"
cd "$(dirname "$0")"
for file in agents/internal/turn/freehand/*.py; do
	case $file in */test_*|*/fake_claude.py) ;; *) cp "$file" "$out/freehand/" ;; esac
done
cat > "$out/core-freehand" <<END
#!/bin/sh
exec "$PYTHON" -I "\$(dirname "\$0")/freehand/turn.py" "\$@"
END
chmod +x "$out/core-freehand"
test ! -e main.go || go build -o "$out/core" .
