#!/bin/sh
# keep.sh keeps core running, and turns back a version that ends before it is up. macOS starts it with gui2-helper.
# `sh keep.sh install [BUILD]` puts that in place, with BUILD (from core/build.sh) or else with the version in `current`;
# `sh keep.sh remove` ends it and core. Agents, tests and builds go on in both cases. The files are in H, see below:
# `current` and `next` name the folders in use and on trial. core makes next current after ten seconds. `ended` has what
# core said last. Writing `failed` (the exact folder on the first line, then what it said) turns that trial back.
# Before starting current, remove that next, even on a restart of keep.sh itself.
# When core has ended by itself three times in a row, each within a minute, `tell` says so to the person, at this end and
# at each further one until core has run for a minute. install puts tell there; without it nobody is told.
#
# Putting it back. All paths are below ~/.local/share/gui2/core/, which has to be the same place as before.
# The Mac is lost: 1. Make anew what is in no copy: the Claude program and its login, and ~/.local/share/gui2/gui2-helper.
#   2. `rsync -rlpt srv1:backups/gui2-core/DATE/ ~/.local/share/gui2/core/`. 3. All three in ~/.local/share/gui2/core:
#   the first unpacks what lies packed in the copy, the second has Git lay out again what the copy left out, wherever it
#   lies. The third names what did not come back. Go on only if both searches in it succeed and print nothing.
#     find . -maxdepth 2 -name '*.packed.txz' -execdir tar -xJpf {} ';' -delete
#     find . -path '*/.git/left-out' -execdir sh -c 'cd .. && git checkout-index -f -z --stdin < .git/left-out && rm .git/left-out' ';'
#     find . -maxdepth 2 -name '*.packed.txz' -print && find . -path '*/.git/left-out' -print
#   4. Freehand's Python is ~/.local/share/gui2/inputs/python. `sh inputs.sh ~/.local/share/gui2/inputs` makes it, in a
#   clone of ~/.local/share/gui2/core/projects/gui2.git; it needs python3.14 and the network.
#   The model services required by Agents lie outside the copy too (core/agents/architecture.md in that clone).
#   Astra needs the user’s local model router.
#   5. install. Make
#   anew what lies outside: ~/.local/bin/core, executable, with the lines `#!/bin/sh` and
#   `exec "$(cat ~/.local/share/gui2/core/housekeeping/current)/core" "$@"`; and from the clone of step 4
#   core/commands/outside.md as ~/.claude/skills/gui2/SKILL.md. The session that speaks for the user puts the barrier back:
#   the head of core/commands/barrier.py says how.
#   6. The user's own folder of each project is in no copy; projects.json names it. `git clone
#   ~/.local/share/gui2/core/projects/NAME.git FOLDER` puts it back. A clone has no mark, so once core runs, say that it is
#   the project's folder: `core projects move ~/.local/share/gui2/core/projects/NAME.git FOLDER`, with the full path of
#   FOLDER. From then on it follows main again. What lay there and was not on main is lost.
# A version has spoilt the records: 1. remove. 2. `pkill -f ~/.local/share/gui2/core/machines/` ends the turns, or they
#   would go on beside new ones. 3. records.db and records.db-wal together into a new folder housekeeping/spoilt/DATE: the
#   second has what was recorded last. They stay there until GUI 2 has looked what is missing. Delete records.db-shm.
#   4. housekeeping/cache/before/TIME.db becomes records.db. TIME is that of the version that spoilt them, not of the one
#   you go back to: the copy was made just before that version came into use, so nothing newer is good. 5. The path of the
#   version before, from housekeeping/versions/, into housekeeping/current, and delete housekeeping/next, or the same
#   version starts again. 6. install.
#   Only the records go back: main and the conversations stay. What was recorded since is only in housekeeping/spoilt.
# A version came up and later ends again and again: only the path as in 5. It is taken at the next start.
G=$HOME/.local/share/gui2; H=$G/core/housekeeping
JOB=local.gui2.core; PLIST=$HOME/Library/LaunchAgents/$JOB.plist; DOMAIN=gui/$(id -u)
CORE='versions/[^/]*/core serve$'
gone() { # BEFORE AFTER: returns when no process is left whose command line has BEFORE, H and AFTER, a pattern
	p=$1$(printf %s "$H" | sed 's/[][\.*^$+?(){}|]/\\&/g')/$2
	while pkill -f "$p"; do sleep 0.1; done
}
stop() {
	launchctl bootout "$DOMAIN/$JOB" 2> /dev/null || : # there may be none
	while launchctl print "$DOMAIN/$JOB" > /dev/null 2>&1; do sleep 0.2; done # it can end a little later
	gone 'sh ' 'keep\.sh$' # first, or it starts core again
	gone '' "$CORE"
}
put() { printf '%s\n' "$2" > "$H/$1.new" && mv -f "$H/$1.new" "$H/$1"; } # FILE TEXT: never half written
xml() { printf %s "$1" | sed 's/&/\&amp;/g; s/</\&lt;/g'; }
keep() {
	H=$(cd "$(dirname "$0")" && pwd) && cd "$H" || exit
	gone '' "$CORE" # one that outlived the last keep.sh has the lock, and a new one would wait for it
	short=0 # how many times in a row core has ended by itself within a minute
	while :; do
		v=
		if test -e next; then v=$(cat next) || exit; fi
		if test -n "$v" && test -e failed; then
			f=$(head -n 1 failed) || exit
			if test "$v" = "$f"; then rm next || exit; continue; fi
		fi
		v=${v:-$(cat current)}
		began=$(date +%s)
		"$v/core" serve > said 2>&1
		ran=$(($(date +%s) - began)); minute=${MINUTE:-60}
		test $ran -lt $minute || short=0
		mv -f said ended
		n=$(cat next 2> /dev/null)
		if test -n "$n"; then
			test "$n" = "$v" || continue # it has ended for a new version
			if test "$v" != "$(cat current)"; then put failed "$v
$(cat ended)" || exit; continue; fi
			rm next # it was up, and ended before it had removed next
		fi
		test $ran -lt $minute || continue
		short=$((short + 1))
		if test $short -ge 3 -a -e tell; then # not waited for: Telegram can take a minute
			sh "$H/tell" 'GUI 2 keeps crashing, and no work goes on. Tell Claude Code to get it going again.' &
		fi
		sleep "${PAUSE:-10}"
	done
}
install() { # [BUILD]
	set -e
	test -x "$G/gui2-helper" || { echo "$G/gui2-helper is missing. Nothing was done." >&2; exit 1; }
	v=${1:-$(cat "$H/current" 2> /dev/null || :)}
	test -x "$v/core" || { echo "There is no program core in '$v'. Nothing was done." >&2; exit 1; }
	(umask 077; mkdir -p "$H/versions" "${PLIST%/*}")
	if test -n "${1-}"; then v=$H/versions/$(date +%Y%m%d-%H%M%S); cp -cRp "$1/." "$v"; fi
	for f in keep.sh tell; do # each a new file: a shell reads its script while it runs
		cp "$(dirname "$0")/$f" "$H/$f.new"; mv -f "$H/$f.new" "$H/$f"
	done
	put copy-to srv1:backups/gui2-core
	cat > "$PLIST" <<END
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>Label</key><string>$JOB</string>
<key>ProgramArguments</key><array>
<string>$(xml "$G/gui2-helper")</string>
<string>$(xml "$H/keep.sh")</string></array>
<key>EnvironmentVariables</key><dict><key>PATH</key><string>$(xml "$PATH")</string></dict>
<key>RunAtLoad</key><true/>
<key>KeepAlive</key><true/>
<key>ProcessType</key><string>Interactive</string>
<key>StandardOutPath</key><string>$(xml "$H/keep.log")</string>
<key>StandardErrorPath</key><string>$(xml "$H/keep.log")</string>
</dict></plist>
END
	stop
	if test -n "${1-}"; then put current "$v"; rm -f "$H/next"; fi
	launchctl bootstrap "$DOMAIN" "$PLIST"
}
case ${1-} in
'') keep;;
install) install "${2-}";;
remove) stop; rm -f "$PLIST" "$H/keep.log";;
*) echo 'sh keep.sh [install [BUILD] | remove]' >&2; exit 2;;
esac
