#!/bin/bash
# The places of a check. "check" runs one, the same way on Linux and on the Mac. "work" is a job of the pool that runs
# one after the other in its folder there, and "ask" brings it one from the Mac and waits for the outcome, but only if
# one with the same Go, modules and inputs has ended on this machine before. "first" brings that one, and nothing once
# it has ended. "run" brings a dev run, if the Go and the modules are there. Whatever ends without the status of a check, ends without an outcome: then the next place does it.

clear_up() { # CACHE
	local status=0
	# What a test has read, often 30 MB, serves only to say "(cached)" at its next run. Without it Go runs the test again.
	find "$1/gocache" -type f -name '*-d' -size +5000k -mmin +15 -exec sh -c 'status=0
		for f; do [ "$(head -c 10 "$f")" != "# test log" ] || rm -f "$f" || status=1; done; exit $status' sh {} + || status=1
	# Go itself keeps for five days what nobody uses. It sets the time of what it uses if that is more than an hour old, so
	# what goes here has been unused for at least 40 minutes.
	find "$1/gocache" -type f -name '*-[ad]' -mmin +100 -exec rm -f {} + || status=1
	# What a Go command leaves that was killed. A long test can be at work in there, so this waits longer.
	find "$1/gotmp" -mindepth 1 -maxdepth 1 -mmin +180 -exec rm -rf {} + && return $status
}

# The owner wants 10 GB free on every machine. The folder of the worker, the current one, can be on another disk than the kept one.
room() { # KEPT
	df -Pk "$1" . | awk 'NR > 1 { n++; if ($4 < 10 * 1024 * 1024) low = 1 } END { exit low || n < 2 }'
}

case $1 in
check) # FILES INPUTS CACHE MODULES HOME PATH COMMAND [WORD...]: MODULES is empty in a project without that archive. The words
	# go before the command in the sandbox of the Mac and have its whole environment.
	# At a worker the border is made here. With this file in the request the command is closed in; it holds the name of the folder for the cache. It is no argument,
	# because a worker that an earlier build started would leave out one that it does not know, and the command would run open.
	closed=${2%/files}/closed cache=$4 box=()
	[ ! -e "$closed" ] || cache=$4/$(cat "$closed") || exit
	chmod -R u+rwx "$6" 2>/dev/null
	rm -rf "$6" && mkdir "$6" && cd "$2" || exit
	# Tests write databases, and a disk would sync each write. The pool gives each job a /dev/shm of its own.
	tmp=${OFFLOAD_NCPUS:+/dev/shm/check}
	[ -z "$tmp" ] || { chmod -R u+rwx $tmp 2>/dev/null; rm -rf $tmp && mkdir $tmp; } || exit
	work=${tmp:-$cache/gotmp} && mkdir -p "$work" || exit
	if [ -e "$closed" ]; then
		mkdir -p "$cache/gocache" "$cache/gomodules" || exit
		# Inside, the environment of bwrap itself can be read, so it gets none. Only the folders in the cache are open, not the
		# cache: with a link in place of one, clear_up would remove files elsewhere.
		box=(env -i PATH="$PATH" bwrap --unshare-all --die-with-parent --proc /proc --dev /dev --tmpfs /tmp --ro-bind /usr /usr)
		for f in bin sbin lib lib64; do box+=(--symlink "usr/$f" "/$f"); done
		for f in alternatives ssl passwd group ld.so.cache localtime; do box+=(--ro-bind-try "/etc/$f" "/etc/$f"); done
		for f in "$2" "$6" "$work" "$cache/gocache" "$cache/gomodules"; do box+=(--bind "$f" "$f"); done
		for f in "${7%%/bin:*}" ${5:+"$5"} "$3"; do box+=(--ro-bind-try "$f" "$f"); done
		for f in "$3"/*; do [ ! -L "$f" ] || box+=(--ro-bind "$(readlink "$f")" "$(readlink "$f")"); done
		box+=(--remount-ro / --chdir "$2") # Whatever is written elsewhere is refused, and not only lost.
		"${box[@]}" true || { touch "${closed%closed}no-border"; exit 1; } # Never open: the next place does it.
	fi
	# The zone is fixed and not that of the Mac: it is not part of the name of a pass, so the same commit could pass here
	# and fail elsewhere unseen. One that is not UTC finds mistakes with local time.
	if [ $# -gt 8 ]; then "${@:9}" sh -c "$8" </dev/null; else "${box[@]}" env -i HOME="$6" PATH="$7" TZ=Europe/Helsinki GUI2_INPUTS="$3" \
		GOCACHE="$cache/gocache" GOMODCACHE="$cache/gomodules" ${5:+GOPROXY="file://$5" GOSUMDB=off} GOTOOLCHAIN=local \
		GOTMPDIR="$work" GOFLAGS=-trimpath ${tmp:+GOMAXPROCS="$OFFLOAD_NCPUS" TMPDIR=$tmp} sh -c "$8" </dev/null; fi
	status=$?
	clear_up "$cache" 2>/dev/null
	exit $status
	;;
clear) # - - CACHE: only what "check" does at its end, for a Mac whose checks run elsewhere
	mkdir -p "$4/gocache" "$4/gotmp" && clear_up "$4"
	status=$?
	for cache in "$4/closed" "$4/closed-checks"; do [ ! -d "$cache" ] || clear_up "$cache" || status=1; done
	exit $status
	;;
work)
	# The pool takes the place of a job for others only once. A new job, which the next regular look sends, can be moved again.
	! grep -q '^NumJobStarts = [1-9]' "${_CONDOR_JOB_AD:-/dev/null}" || exit 0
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
		pid=$! began=$SECONDS looked=$SECONDS ended=
		while kill -0 $pid 2>/dev/null; do
			touch alive "$BASE/.last-sync"
			sleep 0.1
			[ $((SECONDS - began)) -lt "$limit" ] || ended=43
			[ $SECONDS = $looked ] || { looked=$SECONDS && room "$BASE"; } || ended=1
			# The next one comes only when nobody waits for this one any more.
			if [ -n "$ended" ] || [ "$(cat request)" != "$r" ]; then break; fi
		done
		kill -9 -- -$pid 2>/dev/null # also what it left running
		wait $pid && status=41 || status=42
		[ ! -e "$r/no-border" ] || status=1
		# Nobody reads what it wrote, and the next request, which would remove it, comes only when there is room.
		[ "$ended" != 1 ] || { chmod -R u+rwx "$r/files" "$r/home"; rm -rf "$r/files" "$r/home"; : >"$r/output"; }
		# If it failed because this job is being ended, there is no job a second later.
		[ $status = 41 ] || sleep 1
		echo ${ended:-$status} >"$r/code" && mv "$r/code" "$r/status" || exit
		last=$r idle=$SECONDS
	done
	;;
ask | first | run) # KEPT GO MODULES INPUT...: the last three by their digests, or "none" for both archives
	word=$1 kept=$2 go=$3 modules=$4
	cd "$(dirname "$0")/.." || exit 1
	lives() { [ -n "$(find alive -newermt '-4 seconds' 2>/dev/null)" ]; }
	shift 2
	mark=$kept/ready.$(echo "$@" | sha256sum | cut -c 1-64)
	there() { [ "$1" = none ] || [ -d "$kept/$1" ]; }
	case $word in
	ask) [ -e "$mark" ] ;;
	first) [ ! -e "$mark" ] ;;
	run) there "$go" && there "$modules" ;;
	esac || exit 1
	# If old compiled code does not make room, the next place does it.
	if ! room "$kept"; then
		for cache in "$kept" "$kept/closed" "$kept/closed-checks"; do clear_up "$cache"; done
		room "$kept" || exit 1
	fi 2>/dev/null
	lives && exec 9>lock && flock -w 2 9 && mkdir -p "$kept/inputs" || exit 1
	for sum; do [ "$sum" = none ] || [ -e "$kept/inputs/$sum" ] || echo "$sum"; done
	echo
	rm -rf r.*
	r=$(mktemp -d r.XXXXXX) && mkdir "$r/files" "$r/inputs" "$r/new" && tar -xf - -C "$r" || exit 1
	for f in "$r"/new/*; do [ ! -e "$f" ] || mv "$f" "$kept/inputs/" || exit 1; done
	for sum in "$go" "$modules"; do
		there "$sum" && continue
		new=$(mktemp -d "$kept/new.XXXXXX") && tar -xzf "$kept/inputs/$sum" -C "$new" && mv "$new" "$kept/$sum" || exit 1
	done
	echo "$go" >"$r/go" && echo "$modules" >"$r/modules" && echo "$r" >new && mv new request || exit 1
	while [ ! -e "$r/status" ]; do
		lives && echo || exit 1 # The line fails when the Mac is gone.
		sleep 0.2
	done
	status=$(cat "$r/status")
	# Too late is no end: the compiled code is not all there. And without a border nothing has run. A dev run says nothing
	# about the checks: with the mark their first run would never be made.
	[ $word = run ] || [ "$status" = 43 ] || [ "$status" = 1 ] || touch "$mark"
	cat "$r/output" && exit "$status"
	exit 1
	;;
esac
