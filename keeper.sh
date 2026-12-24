#!/bin/sh
# keeper.sh: macOS starts it every minute, outside all builds. It turns back a build that cannot start an agent, and
# then has every project go on, as after a crash or a restart. keeper.txt says for each project whether that was possible.
# `sh keeper.sh install` puts it and its plist in place, and `sh keeper.sh remove` takes them away. Agents go on.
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
go_on() { # Agents have the rights of what starts them: where this cannot read, nothing starts.
	for f in "$G"/projects/.*.json; do
		p=$(workspace "$f") || continue
		if why=$(limit ls "$p"); then
			echo "$p: can be read"
			limit "$A/current/gui2" continue "$p"
		else
			case $why in *'No such file or directory') ;; *) echo "$p: ${why:-no answer in 30 seconds}";; esac
		fi
	done
}
stop() {
	launchctl bootout "$DOMAIN/$JOB" 2>/dev/null
	while launchctl print "$DOMAIN/$JOB" > /dev/null 2>&1; do sleep 1; done # it can end a little later
	rm -f "$G/keeper.txt"
}
case ${1-} in
'') judge; go_on > "$G/keeper.new"; mv -f "$G/keeper.new" "$G/keeper.txt";;
install)
	set -e
	cd "$(dirname "$0")"; mkdir -p "$(dirname "$PLIST")"; cp "$JOB.plist" "$PLIST"
	stop; cp keeper.sh "$G/keeper.sh"
	launchctl bootstrap "$DOMAIN" "$PLIST"
	n=0; until test -e "$G/keeper.txt"; do
		test $((n += 1)) -le 180 || { echo "The first run has not ended in three minutes. See $G/keeper.log." >&2; exit 1; }
		sleep 1
	done
	cat "$G/keeper.txt";;
remove) stop; rm -f "$PLIST" "$G/keeper.sh" "$G/keeper.new" "$G/keeper.log";;
*) echo 'sh keeper.sh [install | remove]' >&2; exit 2;;
esac
