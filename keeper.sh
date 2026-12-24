#!/bin/sh
# keeper.sh: macOS starts it every minute, outside all builds. It turns back a build that cannot start an agent.
G=$HOME/.local/share/gui2; A=$G/app
old=$(cat "$A/trying" 2>/dev/null) && new=$(readlink "$A/current") && test "$old" != "$new" || exit 0
status() { # BUILD PROJECT: killed with all it began after 30 seconds. A Go program ignores the alarm itself.
	perl -e '$p = fork // die; if (!$p) { setpgrp; exec @ARGV; exit 127 }
		$SIG{ALRM} = sub { kill KILL => -$p }; alarm 30; waitpid $p, 0; exit($? != 0)' "$A/$1/gui2" status "$2" 2>&1
}
back() { # WHY FILE
	{ date; echo "$1"; tail -n 50 "$2"; } > "$A/bad-$new" 2>&1
	test "$(readlink "$A/current")" = "$new" || return 0 # use.sh has put the next one into use meanwhile
	ln -sfn "$old" "$A/back"; mv -fh "$A/back" "$A/current"; rm -f "$A/starting" "$A/trying"
}
if test -n "$(find "$A/starting" -mmin +2 2>/dev/null)"; then back 'An agent did not start.' "$(cat "$A/starting")"; exit; fi
for f in "$G"/projects/.*.json; do
	p=$(plutil -extract Workspace raw -o - "$f") && test -d "$p" || continue
	status "$new" "$p" > "$A/said" || ! status "$old" "$p" > /dev/null || status "$new" "$p" > "$A/said" ||
		{ back "gui2 status $p failed." "$A/said"; break; }
done
