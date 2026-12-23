# Embedded by the Go runner. Runs one command at one commit, on Linux or
# macOS, whose bash is 3.2. Exits 0 once the command has ended, whatever its
# status was, and 1 if it could not be started as asked: only the two receipts
# in $OFFLOAD_OUT are evidence.
set -eu -o pipefail
format=$1 revision=$2 scratch=$3 sdk=$4 modules=$5 named=$6
shift 6
cd "$OFFLOAD_CACHE"
root=$PWD
export HOME=$root/home TMPDIR=$root/tmp
mkdir "$HOME" "$TMPDIR" "$root/inputs"
unavailable() { printf 'unavailable: %s\n' "$1"; exit 1; }
# Homebrew's folders are not on the path of a job on the Mac.
if [ "$(uname -s)" = Darwin ]; then PATH=$PATH:/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin; fi
used=$(du -sk "$OFFLOAD_JOB_DIR" | cut -f1)
free=$(df -Pk . | awk 'NR == 2 { print $4 }')
[ $((free + used)) -ge $((scratch * 1024)) ] || unavailable "insufficient worker storage, $free KiB free of $scratch MiB requested"
if command -v sha256sum >/dev/null; then sum=sha256sum; else sum='shasum -a 256'; fi
(cd "$OFFLOAD_INPUTS" && $sum -c "$OFFLOAD_JOB_DIR/work/inputs.sha256") || unavailable 'an input is absent or changed on the way'
[ -z "$sdk" ] || tar -xf "$OFFLOAD_INPUTS/$sdk"
tar -xf "$OFFLOAD_INPUTS/$modules"
# The pack holds the one commit with its files, so Git itself verifies both
# against the commit ID. Without its parents it is a shallow checkout.
(
  export GIT_CONFIG_NOSYSTEM=1
  git -c init.defaultBranch=main init -q --object-format="$format" source
  cd source
  git index-pack --stdin < "$OFFLOAD_INPUTS/$revision.pack" >/dev/null
  printf '%s\n' "$revision" > .git/shallow
  git -c advice.detachedHead=false checkout -q --detach "$revision"
  [ "$(git rev-parse HEAD)" = "$revision" ] && [ -z "$(git status --porcelain)" ]
) || unavailable 'no clean checkout of the commit'
while [ "$named" -gt 0 ]; do
  mv -- "$OFFLOAD_INPUTS/$1" "$root/inputs/"
  shift
  named=$((named - 1))
done
rm -rf "$OFFLOAD_INPUTS"
PATH=$root/go/bin:$PATH
cd source
# Start from an empty environment: the pool passes some of the caller's on.
# The shell only replaces itself with the command. It is there for its plain
# "not found", and because env would take a first word with = for a variable.
set -- env -i PATH="$PATH" HOME="$HOME" TMPDIR="$TMPDIR" USER="$(id -un)" LANG=C.UTF-8 TZ=Europe/Helsinki \
  GOENV=off GOWORK=off GOPROXY="file://$root/modules" GOTOOLCHAIN=local GOTELEMETRY=off \
  GOCACHE="$root/build" GOMODCACHE="$root/pkg" GOMAXPROCS="$OFFLOAD_NCPUS" \
  OFFLOAD_INPUTS="$root/inputs" OFFLOAD_JOB_ID="$OFFLOAD_JOB_ID" OFFLOAD_MACHINE="$OFFLOAD_MACHINE" \
  bash --noprofile --norc -c 'exec -- "$@"' 'dev check' "$@"
cp "$OFFLOAD_JOB_DIR/work/inputs.sha256" "$OFFLOAD_OUT/"
printf '%s\n' "$OFFLOAD_JOB_ID" "$OFFLOAD_MACHINE" "$revision" "$(uname -sm)" > "$OFFLOAD_OUT/started"
printf 'gui2: command starts at %s\n' "$revision"
rc=0
"$@" </dev/null || rc=$?
printf '%s\n' "$rc" > "$OFFLOAD_OUT/command.exit"
