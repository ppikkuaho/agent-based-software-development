#!/bin/sh
# prepare.sh: makes a Linux machine ready for the check in project.json. It puts Go into $HOME, which is the project's
# own there, and enters it in $HOME/.profile. When it is there, it does nothing. The digest is the one in inputs.sh.
set -eu
go=$HOME/go1.27.3
test ! -e "$go" || exit 0
work=$(mktemp -d "$HOME/part.XXXXXX"); trap 'rm -rf "$work"' EXIT
curl -fsSL -o "$work/archive" https://go.dev/dl/go1.27.3.linux-amd64.tar.gz
echo "65efbc80fdc1fa2cd2631cad5b481777a68e8725f34e89f50fc6ac714e379b40  $work/archive" | sha256sum -c - >/dev/null
tar -xzf "$work/archive" -C "$work"
echo 'export PATH="$HOME/go1.27.3/bin:$PATH"' >> "$HOME/.profile"
mv "$work/go" "$go" # last, so that it is there only when all is done
