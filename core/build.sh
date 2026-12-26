#!/bin/sh
# build.sh FOLDER: the programs core, core-freehand and core-window in a new folder, to be started through PATH. FREEHAND
# names the archive of stock Freehand 5415e45, PYTHON the absolute path of an interpreter that has what Freehand needs. Not
# named, they are those in ~/.local/share/gui2/inputs. Where the code of core is not there, as in the check
# core-turn, core itself is not made.
set -eu
: "${FREEHAND=$HOME/.local/share/gui2/inputs/FreeHand-5415e45.zip}"
: "${PYTHON=$HOME/.local/share/gui2/inputs/python/bin/python}"
echo "1deaab8ab0200e5acf88327961375b0e7d84f972fd8e952bdc064ce41dde0be0  $FREEHAND" | shasum -a 256 -c - >/dev/null
mkdir "$1"; out=$(cd "$1" && pwd)
"$PYTHON" -I -m zipfile -e "$FREEHAND" "$out/unpacked"
mv "$out"/unpacked/FreeHand-* "$out/freehand"; rmdir "$out/unpacked"
cd "$(dirname "$0")"
for file in agents/internal/turn/freehand/*.py; do
	case $file in */test_*|*/fake_claude.py) ;; *) cp "$file" "$out/freehand/" ;; esac
done
cp -R agents/internal/turn/freehand/in-box "$out/freehand/"
for program in core-freehand:turn core-window:talk; do
	cat > "$out/${program%:*}" <<END
#!/bin/sh
exec "$PYTHON" -I "\$(dirname "\$0")/freehand/${program#*:}.py" "\$@"
END
	chmod +x "$out/${program%:*}"
done
test ! -e main.go || go build -o "$out/core" .
