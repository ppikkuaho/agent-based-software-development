#!/bin/sh
# keeper.sh: macOS starts it every minute with gui2-helper, outside all builds. It turns back a build that cannot start
# an agent, and then has every project go on, as after a crash or a restart. keeper.txt says for each whether it could.
# `sh keeper.sh install` puts everything in place, and `sh keeper.sh remove` takes it away. Agents that run go on.
G=$HOME/.local/share/gui2; A=$G/app
JOB=local.gui2.keeper; PLIST=$HOME/Library/LaunchAgents/$JOB.plist; DOMAIN=gui/$(id -u)
workspace() { plutil -extract Workspace raw -o - "$1"; }
limit() { # COMMAND: killed with all it began after 30 seconds. A Go program ignores the alarm itself.
	perl -e '$p = fork // die; if (!$p) { setpgrp; exec @ARGV; exit 127 }
		$SIG{ALRM} = sub { kill KILL => -$p }; alarm 30; waitpid $p, 0; exit($? != 0)' "$@" 2>&1
}
back() { # WHY FILE
	{ date; echo "$1"; tail -n 50 "$2"; } > "$A/bad-$new" 2>&1
	test "$(readlink "$A/current")" = "$new" || return 0 # use.sh has put the next one into use meanwhile
	ln -sfn "$old" "$A/back"; mv -fh "$A/back" "$A/current"; rm -f "$A/starting" "$A/trying"
}
judge() { # the build on trial, if there is one
	old=$(cat "$A/trying" 2>/dev/null) && new=$(readlink "$A/current") && test "$old" != "$new" || return
	if test -n "$(find "$A/starting" -mmin +2 2>/dev/null)"; then back 'An agent did not start.' "$(cat "$A/starting")"; return; fi
	for f in "$G"/projects/.*.json; do
		p=$(workspace "$f") && test -d "$p" || continue
		limit "$A/$new/gui2" status "$p" > "$A/said" || ! limit "$A/$old/gui2" status "$p" > /dev/null ||
			limit "$A/$new/gui2" status "$p" > "$A/said" || { back "gui2 status $p failed." "$A/said"; return; }
	done
}
# What an agent may read depends on what started it, and macOS can refuse a process that outlives the helper what it
# allowed the helper. So a project goes on only if its folder can be read here and again after the helper has ended.
# There is no limit of time: macOS may be asking the person, and has to ask only once.
look() {
	helper=$$; case $(ps -o comm= -p $PPID) in */gui2-helper) helper=$PPID;; esac
	set --
	for f in "$G"/projects/.*.json; do
		p=$(workspace "$f") || continue
		why=$(ls "$p" 2>&1 > /dev/null)
		case $why in *'No such file or directory') ;; *) set -- "$@" "$p" "$why";; esac
	done
	perl -MPOSIX -e 'fork && exit; setsid; exec @ARGV' lockf -s -t 0 "$G/keeper.lock" /bin/sh "$0" go-on "$helper" "$@" > /dev/null 2>&1
}
go_on() { # HELPER, and for each project FOLDER WHY-NOT
	while kill -0 "$1" 2> /dev/null; do sleep 0.1; done
	shift
	while test $# -gt 0; do
		if test -n "$2"; then echo "$1: $2"
		elif why=$(ls "$1" 2>&1 > /dev/null); then
			echo "$1: can be read"
			limit "$A/current/gui2" continue "$1"
		else echo "$1: after the helper has ended: $why"; fi
		shift 2
	done > "$G/keeper.new"
	mv -f "$G/keeper.new" "$G/keeper.txt"
}
tell() { # what keeper.txt means for the person. It has no line for a project whose folder is gone.
	all=yes
	for f in "$G"/projects/.*.json; do
		p=$(workspace "$f" 2> /dev/null) && grep -qF "$p: " "$G/keeper.txt" && ! grep -qxF "$p: can be read" "$G/keeper.txt" || continue
		all=
		echo "GUI 2's helper runs. It cannot read $p, so that project goes on only when you open it with gui2 resume $p."
	done
	test -z "$all" || echo "GUI 2's helper runs and can read all projects."
}
stop() {
	launchctl bootout "$DOMAIN/$JOB" 2> /dev/null || : # there may be none
	while launchctl print "$DOMAIN/$JOB" > /dev/null 2>&1; do sleep 1; done # it can end a little later
	lockf -s -t 60 "$G/keeper.lock" true || : # what the last run began ends too
	rm -f "$G/keeper.txt"
}
case ${1-} in
'') judge; look;;
go-on) shift; go_on "$@";;
install)
	set -e
	cd "$(dirname "$0")"; mkdir -p "$(dirname "$PLIST")"
	perl -pe 'BEGIN { ($h = $ENV{HOME}) =~ s/&/&amp;/g; $h =~ s/</&lt;/g } s/\$HOME/$h/' "$JOB.plist" > "$PLIST" # it is XML
	test -e "$G/gui2-helper" || cp "$A/current/gui2-helper" "$G/" # another one would have to be allowed anew
	stop; cp keeper.sh "$G/"
	echo "macOS may now ask whether gui2-helper may use files in your Documents folder. If you allow it, projects there go on by themselves after a restart, and the agents started then can use that folder. If not, those projects go on only when you open them. Everything else works either way."
	launchctl bootstrap "$DOMAIN" "$PLIST"
	n=0; until test -e "$G/keeper.txt"; do
		test $((n += 1)) -le 180 || { echo "The first run has not ended in three minutes. $G/keeper.txt will say what it found." >&2; exit 1; }
		sleep 1
	done
	tell;;
remove)
	stop; rm -f "$PLIST" "$G/keeper.sh" "$G/keeper.new" "$G/keeper.log"
	grep -qs "$G/gui2-helper" "$HOME"/Library/LaunchAgents/local.gui2.*.plist || rm -f "$G/gui2-helper";; # the copy has it too
*) echo 'sh keeper.sh [install | remove]' >&2; exit 2;;
esac
