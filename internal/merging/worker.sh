#!/bin/bash
# The places of a check. "check" runs one, the same way on Linux and on the Mac. "work" is a job of the pool that runs
# one after the other in its folder there, and "ask" brings it one from the Mac and waits for the outcome, but only if
# one with the same Go, modules and inputs has ended on this machine before. "first" brings that one, and nothing once
# it has ended. Whatever ends without the status of a check, ends without an outcome: then the next place does it.

clear_up() { # CACHE
	# Go itself keeps for five days what nobody uses. It sets the time of what it uses if that is more than an hour old, so
	# what goes here has been unused for at least 40 minutes.
	find "$1/gocache" -type f -name '*-[ad]' -mmin +100 -exec rm -f {} +
	local status=$?
	# What a Go command leaves that was killed. A long test can be at work in there, so this waits longer.
	find "$1/gotmp" -mindepth 1 -maxdepth 1 -mmin +180 -exec rm -rf {} + && return $status
}

case $1 in
check) # FILES INPUTS CACHE MODULES HOME PATH COMMAND [WORD...]: MODULES is empty in a project without that archive. The words
	# go before the command in the sandbox and have its whole environment
	chmod -R u+rwx "$6" 2>/dev/null
	rm -rf "$6" && mkdir "$6" && cd "$2" || exit
	# Tests write databases, and a disk would sync each write. The pool gives each job a /dev/shm of its own.
	tmp=${OFFLOAD_NCPUS:+/dev/shm/check}
	[ -z "$tmp" ] || { chmod -R u+rwx $tmp 2>/dev/null; rm -rf $tmp && mkdir $tmp; } || exit
	work=${tmp:-$4/gotmp} && mkdir -p "$work" || exit
	# The zone is fixed and not that of the Mac: it is not part of the name of a pass, so the same commit could pass here
	# and fail elsewhere unseen. One that is not UTC finds mistakes with local time.
	if [ $# -gt 8 ]; then "${@:9}" sh -c "$8" </dev/null; else env -i HOME="$6" PATH="$7" TZ=Europe/Helsinki GUI2_INPUTS="$3" \
		GOCACHE="$4/gocache" GOMODCACHE="$4/gomodules" ${5:+GOPROXY="file://$5" GOSUMDB=off} GOTOOLCHAIN=local \
		GOTMPDIR="$work" GOFLAGS=-trimpath ${tmp:+GOMAXPROCS="$OFFLOAD_NCPUS" TMPDIR=$tmp} sh -c "$8" </dev/null; fi
	status=$?
	clear_up "$4" 2>/dev/null
	exit $status
	;;
clear) # - - CACHE: only what "check" does at its end, for a Mac whose checks run elsewhere
	mkdir -p "$4/gocache" "$4/gotmp" && clear_up "$4"
	status=$?
	for cache in "$4/closed" "$4/closed-checks"; do [ ! -d "$cache" ] || clear_up "$cache" || status=1; done
	exit $status
	;;
work)
	cd "$OFFLOAD_JOB_DIR" && touch alive lock request || exit
	echo "worker: $OFFLOAD_MACHINE $PWD $BASE"
	last='' idle=$SECONDS
	while [ $((SECONDS - idle)) -lt 1800 ]; do
		touch alive "$BASE/.last-sync" # The second keeps the pool from clearing the kept folder away.
		sleep 0.1
		r=$(cat request)
		[ "$r" != "$last" ] || continue
		p=$PWD/$r limit=$(cat "$r/limit") modules=$(cat "$r/modules")
		[ "$modules" = none ] && modules= || modules=$BASE/$modules/modules
		path=$BASE/$(cat "$r/go")/go/bin:/usr/local/bin:/usr/bin:/bin
		setsid bash "$r/worker.sh" check "$p/files" "$p/inputs" "$BASE" "$modules" \
			"$p/home" "$path" "$(cat "$r/run")" >"$r/output" 2>&1 &
		pid=$! began=$SECONDS late=
		while kill -0 $pid 2>/dev/null; do
			touch alive "$BASE/.last-sync"
			sleep 0.1
			[ $((SECONDS - began)) -lt "$limit" ] || late=43
			# The next one comes only when nobody waits for this one any more.
			if [ -n "$late" ] || [ "$(cat request)" != "$r" ]; then break; fi
		done
		kill -9 -- -$pid 2>/dev/null # also what it left running
		wait $pid && status=41 || status=42
		# If it failed because this job is being ended, there is no job a second later.
		[ $status = 41 ] || sleep 1
		echo ${late:-$status} >"$r/code" && mv "$r/code" "$r/status" || exit
		last=$r idle=$SECONDS
	done
	;;
ask | first) # KEPT GO MODULES INPUT...: the last three by their digests, or "none" for both archives
	word=$1 kept=$2 go=$3 modules=$4
	cd "$(dirname "$0")/.." || exit 1
	lives() { [ -n "$(find alive -newermt '-4 seconds' 2>/dev/null)" ]; }
	shift 2
	mark=$kept/ready.$(echo "$@" | sha256sum | cut -c 1-64)
	if [ -e "$mark" ]; then [ $word = ask ]; else [ $word = first ]; fi || exit 1
	lives && exec 9>lock && flock -w 2 9 && mkdir -p "$kept/inputs" || exit 1
	for sum; do [ "$sum" = none ] || [ -e "$kept/inputs/$sum" ] || echo "$sum"; done
	echo
	rm -rf r.*
	r=$(mktemp -d r.XXXXXX) && mkdir "$r/files" "$r/inputs" "$r/new" && tar -xf - -C "$r" || exit 1
	for f in "$r"/new/*; do [ ! -e "$f" ] || mv "$f" "$kept/inputs/" || exit 1; done
	for sum in "$go" "$modules"; do
		[ "$sum" = none ] || [ -d "$kept/$sum" ] && continue
		new=$(mktemp -d "$kept/new.XXXXXX") && tar -xzf "$kept/inputs/$sum" -C "$new" && mv "$new" "$kept/$sum" || exit 1
	done
	echo "$go" >"$r/go" && echo "$modules" >"$r/modules" && echo "$r" >new && mv new request || exit 1
	while [ ! -e "$r/status" ]; do
		lives && echo || exit 1 # The line fails when the Mac is gone.
		sleep 0.2
	done
	status=$(cat "$r/status")
	[ "$status" = 43 ] || touch "$mark" # Too late is no end: the compiled code is not all there.
	cat "$r/output" && exit "$status"
	exit 1
	;;
esac
