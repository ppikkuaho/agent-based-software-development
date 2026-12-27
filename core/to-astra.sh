#!/bin/sh
# to-astra.sh ROLE...: for the time in which Claude's plan is used up, new agents of these roles begin with Astra.
# to-astra.sh back: the version from before is in use again. When and how: to-astra.md.
# The version for that time is the one in use, built anew with another model for these roles, so core/bring-in.sh, which
# takes over only from a plain commit, brings nothing in meanwhile. Its file before-astra names the folder of the version
# before; only this script reads it. Nothing is written into the folder that this script lies in: it is the user's own.
set -eu
refuse() { printf 'Not done: %s' "$*" | tr '\n' ' '; echo; exit 1; } # one line, whatever a program has said
in_use() { core use | sed -n 1p; }
to_astra() { # ROLE FILE: roles.go with Astra for ROLE; fails if there is no such role or one agent of it lasts. roles_test.go tries it
	line="^[[:blank:]]*\"$1\": *{Model: [^,]*,"
	grep -q "$line" "$2" && sed "/$line/s/Model: [^,]*,/Model: \"claude-gpt-6-3-astra\",/" "$2"
}
cd "$(dirname "$0")/.."
test $# -gt 0 || refuse 'name the roles, as in: sh core/to-astra.sh builder reviewer. The way back: sh core/to-astra.sh back'
now=$(in_use) # This is FOLDER, built from COMMIT
case $now in 'This is '*) ;; *) refuse "$now";; esac
folder=${now#This is }; folder=${folder%%, built from *}
if test "$*" = back; then
	test -e "$folder/before-astra" || refuse 'no role was switched to Astra, so there is no way back to go.'
	before=$(cat "$folder/before-astra")
	test -x "$before/core" || refuse "the version from before is gone from $before."
	said=$(core use "$before" 2>&1) || refuse "$said"
	echo 'Done: the version from before is in use again, with the models that it had.'
	exit
fi
test ! -e "$folder/before-astra" || refuse 'roles are switched to Astra already. First: sh core/to-astra.sh back'
commit=${now##*, built from }
case $commit in "$now" | *' '*) refuse "it is not known what exactly the version in use was built from: $now";; esac
projects=$(core projects)
echo "$projects" | while read -r line; do # NAME.git: FOLDER, builders: N
	name=${line%%.git: *}.git; its=${line#*.git: }
	test ! "${its%, builders: *}" -ef . || continue # GUI 2's own
	CORE_AGENT=person CORE_PROJECT=$name core list | grep -qx 'Nothing is open.' ||
		refuse "the project $name has open work, and only GUI 2's own data may go to Astra."
done
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
trap 'exit 1' HUP INT TERM
said=$(git clone -q --shared --no-checkout . "$work/src" 2>&1 && git -C "$work/src" checkout -q --detach "$commit" 2>&1) || refuse "$said"
roles=$work/src/core/agents/internal/turn/roles.go
for role; do
	to_astra "$role" "$roles" > "$work/roles.go" || refuse "$role is no role that gets a new agent for each order."
	cp "$work/roles.go" "$roles"
done
said=$(sh "$work/src/core/build.sh" "$work/build" 2>&1) || refuse "the build failed: $said"
echo "$folder" > "$work/build/before-astra"
test "$(in_use)" = "$now" || refuse 'another version has come into use meanwhile. Call again.'
said=$(core use "$work/build" 2>&1) || refuse "$said"
echo "Done: new agents of these roles begin with Astra: $*. As soon as Claude answers: sh core/to-astra.sh back"
