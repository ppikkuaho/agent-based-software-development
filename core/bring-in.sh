#!/bin/sh
# bring-in.sh COMMIT: brings the version of GUI 2 in COMMIT into use. First the version in use and the new one take turns in
# core/trial.py, in the pool: whether the turns under way go on, and whether there is a way back. If that is red, it ends
# there, and nothing has been brought in. To be called by an agent, in its folder; it takes about two minutes.
# The way back is core use FOLDER alone, with the folder of the version before; it asks for no trial. The commit brought in
# last stands in housekeeping/brought-in in the home, from before the switch. If an older one is in use, somebody has gone back,
# and the fault is still on main: this call says so and brings nothing in, and the next one goes on.
set -eu
in_use() { core use | sed -n '1s/.*, built from //p'; }
stop_if_back() { # LAST NOW: ends here, red, if NOW, which is in use, is older than LAST
	base=$(git merge-base "$1" "$2") # by itself, so that a commit unknown here ends it too
	test "$base" = "$2" -a "$1" != "$2" || return 0
	echo "$1 was brought in last, but the older $2 is in use now: somebody has gone back to it. Nothing was done."
	echo "The fault is still on main. Correct it or take it back there first: the next call brings the newest main in."
	echo "What core said when it last ended:"
	tail -n 40 "$CORE_HOME/housekeeping/ended" 2> /dev/null | grep . || echo "(nothing is there)"
	echo "$2" > "$CORE_HOME/housekeeping/brought-in"
	exit 1
}
cd "$(git rev-parse --show-toplevel)"
new=$(git rev-parse --verify "$1^{commit}")
old=$(in_use)
git merge-base --is-ancestor "${old:-none}" "$new" || { echo "$new does not come after $old, which is in use. Nothing was done."; exit 1; }
test ! -e "$CORE_HOME/housekeeping/brought-in" || stop_if_back "$(cat "$CORE_HOME/housekeeping/brought-in")" "$old"
trial=bring-in.tmp # in this folder, because core run takes a copy of it
mkdir "$trial" # there already: somebody is bringing in a version from here
work=$(mktemp -d)
trap 'rm -rf "$work" "$trial"' EXIT
trap 'exit 1' HUP INT TERM
mkdir "$trial/new" "$trial/old"
git archive "$new" core | tar -x -C "$trial/new"
git archive "$old" core | tar -x -C "$trial/old"
cp "$CORE_HOME/housekeeping/keep.sh" "$trial/old/core/housekeeping/" # core use leaves it as it is: the new core meets this one
echo "The trial: from $old, in use, to $new, back, and there again"
said=$(core run "python3 $trial/new/core/trial.py $trial/old/core" limit 10m) && end=0 || end=$?
echo "$said"; n=${said%%[!0-9]*}
while test $end = 75; do # core run comes back early when there is a message for the agent, and the trial goes on
	sleep 2; case $(core read "$n") in "$n open"*) ;; "$n good"*) end=0;; *) core read "$n"; end=1;; esac
done
test $end = 0
git clone -q --shared --no-checkout . "$work/src" # the program knows its commit only from a checkout without changes
git -C "$work/src" checkout -q --detach "$new"
sh "$work/src/core/build.sh" "$work/build"
now=$(in_use)
stop_if_back "$old" "$now" # somebody has gone back during the trial: the switch would undo it, and nobody would hear of it
test "$now" = "$old" || { echo "$now has come into use during the trial. Nothing was done. Call again."; exit 1; }
echo "$new" > "$CORE_HOME/housekeeping/brought-in" # before the switch, which goes on without this script
core use "$work/build" || { echo "$old" > "$CORE_HOME/housekeeping/brought-in"; exit 1; }
for file in keep.sh tell; do
	cmp -s "$work/src/core/housekeeping/$file" "$CORE_HOME/housekeeping/$file" ||
		echo "$file of this version is not the one in $CORE_HOME/housekeeping. It comes in only with keep.sh install, which ends core for some seconds."
done
