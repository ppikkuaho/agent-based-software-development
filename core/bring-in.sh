#!/bin/sh
# bring-in.sh COMMIT: brings the version of GUI 2 in COMMIT into use. First the version in use and the new one take turns in
# core/trial.py, in the pool: whether the turns under way go on, and whether there is a way back. If that is red, it ends
# there, and nothing has been brought in. To be called by an agent, in its folder; allow twenty minutes.
# After the switch a fresh tester has three minutes to answer, or this agent, still of the version before, goes back unless paused.
# The way back is core use FOLDER alone, with the folder of the version before; it asks for no trial. The commit brought in
# last stands in housekeeping/brought-in in the home, from before the switch. If an older one is in use, somebody has gone back,
# and the fault is still on main: this call says so and brings nothing in, and the next one goes on.
set -eu
in_use() {
	status=$(core use) || { echo "$status"; exit 1; }
	version=$(printf '%s\n' "$status" | sed -n '1s/^This is //p')
	folder=${version%, built from *}
	commit=${version##*, built from }
}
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
in_use; old=$commit
git merge-base --is-ancestor "${old:-none}" "$new" || { echo "$new does not come after $old, which is in use. Nothing was done."; exit 1; }
test ! -e "$CORE_HOME/housekeeping/brought-in" || stop_if_back "$(cat "$CORE_HOME/housekeeping/brought-in")" "$old"
test "$new" != "$old" || { echo "$new is already in use."; exit 0; }
project=$(git remote get-url origin)
test "${project#/}" != "$project" && test "$(git --git-dir="$project" rev-parse --is-bare-repository)" = true &&
	core projects | cut -d: -f1 | grep -Fxq "$project" || { echo "origin is not a local project: $project"; exit 1; }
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
in_use; before=$folder
stop_if_back "$old" "$commit" # somebody has gone back during the trial: the switch would undo it, and nobody would hear of it
test "$commit" = "$old" || { echo "$commit has come into use during the trial. Nothing was done. Call again."; exit 1; }
echo "$new" > "$CORE_HOME/housekeeping/brought-in" # before the switch, which goes on without this script
core use "$work/build" || { echo "$old" > "$CORE_HOME/housekeeping/brought-in"; exit 1; }
for file in keep.sh tell; do
	cmp -s "$work/src/core/housekeeping/$file" "$CORE_HOME/housekeeping/$file" ||
		echo "$file of this version is not the one in $CORE_HOME/housekeeping. It comes in only with keep.sh install, which ends core for some seconds."
done

# The sign belongs to the script, not to the agent running it: a tester's findings hold its own order open.
as_script() { CORE_AGENT=bring-in.sh CORE_PROJECT="$project" core "$@"; }
in_use; switched=$version
test "$commit" = "$new" && test "${folder%/*}" = "$CORE_HOME/housekeeping/versions" ||
	{ echo "Expected $new in $CORE_HOME/housekeeping/versions, found $version."; exit 1; }
sign=$(echo 'A new version of GUI 2 has just come into use, and this item shows that its agents work. End it with core pass NUMBER done, the number at the head of this message, and do nothing else.' | as_script open tester) || { echo "$sign"; exit 1; }
echo "Waiting up to three minutes for a fresh tester to end $sign. To go back: core use '$before'"
require_switched() {
	in_use
	test "$version" = "$switched" || { echo "The version changed while waiting for $sign. Not going back."; exit 1; }
}
stop_if_answered() {
	answer=$(core read "$sign") || return 0 # a lost read says nothing about who has the sign
	header=$(printf '%s\n' "$answer" | sed -n '1p')
	if test -n "$tester" && printf '%s\n' "$header" | grep -Eq "^$sign good, with done since [^,]+, from $tester, opened by bring-in\.sh$"; then
		require_switched
		echo "$header"
		exit 0
	fi
	if test "$tester" = "$fresh"; then # only the initial open identifies the tester; a handoff leaves none
		tester=$(printf '%s\n' "$header" | sed -En "s/^$sign open, with ($fresh) since [^,]+, from bring-in\.sh$/\1/p")
	fi
}
end=$(($(date +%s) + 180))
fresh='tester-[0-9]+' # it may have answered before the first successful read
tester=$fresh
stop_if_answered
while test "$(date +%s)" -lt "$end"; do sleep 2; stop_if_answered; done

listed=$(core list)
stop_if_answered
require_switched
case $listed in 'Paused '*) echo "Paused. Item $sign has not shown that the agents work. Not going back."; exit 1;; esac
echo "No answer to $sign in three minutes. The provider or network may be down. Going back to $old."
failed=$folder
core use "$before" || { echo "Could not bring $old back."; exit 1; }
in_use
test "$commit" = "$old" || { echo "Expected $old, found $version. No cleanup."; exit 1; }
echo "$old" > "$CORE_HOME/housekeeping/brought-in"
case $(core read "$sign") in
	"$sign open,"*) echo "$new was turned back without an answer in three minutes." |
		as_script pass "$sign" dropped || echo "Check item $sign.";;
esac
# Match the launchers in build.sh and claude.py, not a command reading the same files.
python='(/([^/[:space:]]+/)*)?[Pp]ython(3(\.[0-9]+)?)?'
freehand=$(printf %s "$failed/freehand/" | sed 's/[][\.*^$+?(){}|]/\\&/g')
arg='[^[:space:]]+'
turn="$freehand(turn|talk)\.py $arg $arg"
helper="-S ${freehand}claude\.py ((serve|hook) $arg|add $arg [0-9]+)"
while pkill -KILL -f "^$python -I ($turn|$helper)$"; do sleep 0.1; done
for who in coordinator manager; do
	echo 'A new version of GUI 2 has just been turned back, because its agents did not work. What came to you in the last minutes because an agent stopped can go back to that agent.' | core tell "$who" || echo "Could not tell $who."
done
echo "$new was turned back. $old is in use again."
exit 1
