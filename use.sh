#!/bin/sh
# use.sh BUILD: put this complete build into use. Going back is the same with the folder of an earlier one in app/.
# Killed at any moment, it leaves a complete build in use, and running it again finishes the work.
set -eu
A=$HOME/.local/share/gui2/app; c=$(cut -c1-12 "$1/commit"); now=$(readlink "$A/current")
if test "$now" != "$c"; then
	test ! -e "$A/bad-$c" || { cat "$A/bad-$c" >&2; exit 1; }
	test -d "$A/$c" || { rm -rf "$A/copy"; cp -Rc "$1" "$A/copy"; mv "$A/copy" "$A/$c"; }
	test -e "$A/trying" || echo "$now" > "$A/trying" # the last build that has started an agent
	rm -f "$A/starting" # before the link: otherwise an old one would count against the new build
	ln -sfn "$c" "$A/new"; mv -fh "$A/new" "$A/current"
fi
# ps has the path a program was started by, which can be that of the link; lsof has the folder it really is in.
running=$(ps -axo command; lsof -w -d txt -Fn || true)
cd "$A"; ls -td ????????????/ | tr -d / | grep -v -x -e "$c" -e "$(cat trying 2>/dev/null)" | tail -n +5 | while read -r old; do
	case $running in *"$A/$old/"*) ;; *) rm -rf "$old" ;; esac
done
