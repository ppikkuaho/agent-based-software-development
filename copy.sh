#!/bin/sh
# copy.sh: a copy of the code and the records of all projects on srv1, one for each night, in ~/backups/gui2/nightly/DATE.
# macOS starts it every ten minutes with gui2-helper. A night when srv1 does not answer is made up at the next start.
# copy.txt says when the last good copy was made, or since when it has failed without one, and why it failed last.
# What a copy does not have: README.md.
# `sh copy.sh install` puts it in place, `sh copy.sh remove` takes it away, and `sh copy.sh restore DATE` brings all back.
umask 077
G=$HOME/.local/share/gui2; NEW=$G/copy.new; NIGHTLY=backups/gui2/nightly
JOB=local.gui2.copy; PLIST=$HOME/Library/LaunchAgents/$JOB.plist; DOMAIN=gui/$(id -u)
SSH='ssh -o ControlPath=none -o BatchMode=yes -o ConnectTimeout=20 -o ServerAliveInterval=20'
git() { command git -c core.hooksPath=/dev/null "$@"; } # no hook from a folder runs
value() { plutil -extract "$1" raw -o - "$2"; }
sum() { printf %s "$1" | shasum -a 256 | cut -c1-64; } # of a project's folder: the name of the folder with its records
take() { # FILE... FOLDER: clones, so they need no space. A file can go while it is read: agents are at work.
	ls -d "$@" > /dev/null
	why=$(cp -cRp "$@" 2>&1) || ! echo "$why" | grep -v 'No such file or directory$'
}
room() { # DATE: makes room on srv1 and says which copy is the last
	$SSH srv1 sh -s "$1" <<'END'
set -eu
mkdir -p backups/gui2; cd backups/gui2
test -e nightly || mkdir -m 700 nightly
test -n "$(find nightly -prune -type d -user "$(id -u)" -perm 700)" || { echo 'nightly/ on srv1 is not for its own user alone' >&2; exit 1; }
cd nightly
if test -e "$1"; then echo "$1"; exit; fi
rm -rf ./*.part
while test "$(df -Pk . | awk 'END { print $4 }')" -lt $((11 * 1024 * 1024)); do
	set -- "$1" $(ls -d ????-??-?? 2>/dev/null)
	test $# -gt 2 || { echo 'less than 11 GB are free on srv1' >&2; exit 1; }
	rm -rf "./$2"
done
mkdir "$1.part"
ls -d ????-??-?? 2>/dev/null | tail -n 1
END
}
unmerged() { # as refspecs: the commit of each worktree, by the name under which GUI 2 makes it again, and what waits for main
	trees=$(git -C "$w" worktree list --porcelain)
	echo "$trees" | while read -r key value; do
		case $key in worktree) root=$value;; HEAD) case $root in "$from"/*) echo "+$value:refs/gui2/worktrees/$(sum "$root")";; esac;; esac
	done
	test -z "$(sqlite3 "$to/work.sqlite" "SELECT 1 FROM sqlite_master WHERE name='merges'")" || # older records have no such table
		sqlite3 "$to/work.sqlite" "SELECT DISTINCT '+' || revision || ':refs/gui2/submitted/' || revision FROM merges WHERE outcome IS NULL"
}
gather() { # The database first: what it names is there by then, and what comes after it is taken up as after a crash.
	rm -rf "$NEW"; mkdir -p "$NEW/projects" "$NEW/freehand"
	for f in "$G"/projects/.*.json; do
		test -e "$f" || continue # there is no project yet
		w=$(value Workspace "$f"); r=$(sum "$w"); from=$G/projects/$r; to=$NEW/projects/$r
		mkdir "$to"
		if test -e "$from/settings.json"; then # production has begun
			sqlite3 -cmd '.timeout 60000' "file:$from/work.sqlite?mode=rw" "VACUUM INTO '$to/work.sqlite'"
			for s in "$from"/tickets/*.closed; do # before the commits: GUI 2 writes them after what they name
				test ! -e "$s" || { mkdir -p "$to/tickets"; take "$s" "$to/tickets"; }
			done
			a=$(value Authority "$from/settings.json")
			if test -d "$a"; then
				git clone -q --mirror --shared "$a" "$NEW/all.git"
				if ls "$w" > /dev/null 2>&1; then
					git --git-dir="$NEW/all.git" fetch -q "$w" '+refs/gui2/*:refs/gui2/*'
					now=$(unmerged) # a fetch of its own: a worktree can have such a ref already, and what it has now counts
					test -z "$now" || git --git-dir="$NEW/all.git" fetch -q "$w" $now
				else without="$without, without what $w has that is not on main"; fi
				git --git-dir="$NEW/all.git" bundle create -q "$to/authority.bundle" --all
				rm -rf "$NEW/all.git"
			else without="$without, without $a"; fi
			take "$from/settings.json" "$from/revisions" "$to"
			for s in "$from"/session-*.json; do test ! -e "$s" || take "$s" "$to"; done
		fi
		if ls "$w/.gui2" > /dev/null 2>&1; then take "$w/.gui2" "$to"; else without="$without, without $w/.gui2"; fi
		take "$f" "$NEW/projects"
	done
	take "$G/freehand/sessions" "$NEW/freehand"
	test ! -d "$G/setup" || take "$G/setup" "$NEW"
}
make() { # DATE
	set -e
	without=; last=$(room "$1")
	if test "$last" != "$1"; then
		gather
		rsync -rlpt -e "$SSH" ${last:+"--link-dest=../$last"} "$NEW/" "srv1:$NIGHTLY/$1.part/"
		$SSH srv1 "cd $NIGHTLY && sync && mv $1.part $1 && ls -d ????-??-?? | sort -r | tail -n +8 | xargs rm -rf"
	fi
	echo "last good copy: $1$without" > "$G/copy.txt"
}
restore() { # DATE
	set -e
	case $1 in ????-??-??) ;; *) echo 'sh copy.sh restore YYYY-MM-DD' >&2; exit 2;; esac
	mkdir -p "$G/projects" "$G/freehand/sessions"; rm -rf "$NEW"
	rsync -rlpt -e "$SSH" "srv1:$NIGHTLY/$1/" "$NEW/"
	here=$(for f in "$G"/projects/.*.json; do test ! -e "$f" || value Workspace "$f"; done)
	for f in "$NEW"/projects/.*.json; do
		w=$(value Workspace "$f"); r=$(sum "$w"); a=
		test ! -e "$NEW/projects/$r/authority.bundle" || a=$(value Authority "$NEW/projects/$r/settings.json")
		if echo "$here" | grep -qxF "$w" || test -e "$G/projects/$r" || test -n "$a" -a -e "$a"; then
			echo "$w is there already. Nothing was restored." >&2; rm -rf "$NEW"; exit 1
		fi
	done
	rsync -rlpt --ignore-existing "$NEW/freehand/sessions/" "$G/freehand/sessions/"
	test ! -d "$NEW/setup" || rsync -rlpt --ignore-existing "$NEW/setup/" "$G/setup/"
	for f in "$NEW"/projects/.*.json; do
		w=$(value Workspace "$f"); r=$G/projects/$(sum "$w"); set -- "$@" "$w"
		mv "$NEW/projects/${r##*/}" "$r" # first: the private repository can have its place in it
		if test -e "$r/authority.bundle"; then
			a=$(value Authority "$r/settings.json")
			git init -q --bare -b main "$a"
			git --git-dir="$a" fetch -q "$r/authority.bundle" '+refs/*:refs/*' '^refs/gui2/*'
			test -e "$w" || git clone -q "$a" "$w"
			git -C "$w" fetch -q "$r/authority.bundle" '+refs/gui2/*:refs/gui2/*'
			rm "$r/authority.bundle"
		fi
		if test -d "$r/.gui2"; then
			mkdir -p "$w"
			test -e "$w/.gui2" || cp -Rp "$r/.gui2" "$w/"
			rm -rf "$r/.gui2"
		fi
		for s in "$r"/session-*.json; do test ! -e "$s" || : >> "$(value Lock "$s")"; done # it has to be there to be free
		mv "$f" "$G/projects/" # the last step: from here on keeper.sh finds the project
	done
	rm -rf "$NEW"
	day=$1; shift
	for w; do echo "Everything from $day is back. Do not open $w yet, because its agents would start at once. README.md in the code of GUI 2 says what to do first, under \"After the loss of this Mac\"."; done
}
stop() {
	launchctl bootout "$DOMAIN/$JOB" 2> /dev/null || : # there may be none
	while launchctl print "$DOMAIN/$JOB" > /dev/null 2>&1; do sleep 1; done # it can end a little later
}
case ${1-} in
'')
	set -- $(date '+%F %H')
	case $2 in 00 | 01 | 02) exit;; esac
	! grep -qs "^last good copy: $1" "$G/copy.txt" || exit 0
	said=$(sh "$0" make "$1" 2>&1); ended=$?
	rm -rf "$NEW"
	test $ended != 0 || exit 0
	date; echo "$said" # to copy.log
	{ grep -s '^last good copy' "$G/copy.txt" || echo "last good copy: none since $1" # the day of the first failure stays
		echo "failed $(date '+%F %H:%M'): $(echo "$said" | tail -n 1)"; } > "$G/copy.txt.new"
	mv "$G/copy.txt.new" "$G/copy.txt"
	exit 1;;
make) make "$2";;
restore) restore "${2-}";;
install)
	set -e
	cd "$(dirname "$0")"; mkdir -p "$(dirname "$PLIST")"
	perl -pe 'BEGIN { ($h = $ENV{HOME}) =~ s/&/&amp;/g; $h =~ s/</&lt;/g } s/\$HOME/$h/' "$JOB.plist" > "$PLIST" # it is XML
	test -e "$G/gui2-helper" || cp "$G/app/current/gui2-helper" "$G/" # another one would have to be allowed anew
	stop; cp copy.sh "$G/"
	launchctl bootstrap "$DOMAIN" "$PLIST"
	echo "The first copy is made now, or from 03:00 on. $G/copy.txt will say how it went.";;
remove)
	stop; rm -rf "$NEW" "$PLIST" "$G/copy.sh" "$G/copy.txt" "$G/copy.txt.new" "$G/copy.log"
	grep -qs "$G/gui2-helper" "$HOME"/Library/LaunchAgents/local.gui2.*.plist || rm -f "$G/gui2-helper";; # keeper.sh has it too
*) echo 'sh copy.sh [install | remove | restore DATE]' >&2; exit 2;;
esac
