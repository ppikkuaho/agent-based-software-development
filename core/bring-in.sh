#!/bin/sh
# bring-in.sh COMMIT: brings the version of GUI 2 in COMMIT into use. First the version in use and the new one take turns in
# core/trial.py, in the pool: whether the turns under way go on, and whether there is a way back. If that is red, it ends
# there, and nothing has been brought in. To be called by an agent, in its folder; it takes about two minutes.
# The way back is core use FOLDER alone, with the folder of the version before; it asks for no trial.
set -eu
cd "$(git rev-parse --show-toplevel)"
new=$(git rev-parse --verify "$1^{commit}")
old=$(core use | sed -n '1s/.*, built from //p')
git merge-base --is-ancestor "${old:-none}" "$new" || { echo "$new does not come after $old, which is in use. Nothing was done."; exit 1; }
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
core use "$work/build"
for file in keep.sh tell; do
	cmp -s "$work/src/core/housekeeping/$file" "$CORE_HOME/housekeeping/$file" ||
		echo "$file of this version is not the one in $CORE_HOME/housekeeping. It comes in only with keep.sh install, which ends core for some seconds."
done
