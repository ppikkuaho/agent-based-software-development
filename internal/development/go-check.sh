# Embedded by the Go runner. Work only in this offload job's scratch directory.
set -eu -o pipefail
export TZ=Europe/Helsinki
cd "$OFFLOAD_CACHE"
export HOME=$PWD/home TMPDIR=$PWD/tmp GOCACHE=$PWD/build GOMODCACHE=$PWD/pkg
mkdir "$HOME" "$TMPDIR" source
export GOENV=off GOWORK=off GOPROXY=file://$PWD/modules GOTOOLCHAIN=local GOTELEMETRY=off CGO_ENABLED=1
export PATH=$PWD/go/bin:$PATH
# Admission books the whole job. Count only the space still required
# after transfer, on the actual scratch filesystem. Keep both readings.
used=$(du -sk "$OFFLOAD_JOB_DIR" | cut -f1)
free=$(df -B1 --output=avail . | tail -1)
printf 'scratch: %s MiB requested, %s KiB staged, %s bytes free\n' "$3" "$used" "$free"
if (( free + used * 1024 < $3 * 1024 * 1024 )); then
  printf 'insufficient worker scratch storage\n' >&2
  exit 1
fi
(cd "$OFFLOAD_JOB_DIR/work" && sha256sum -c inputs.sha256)
tar -xf "$OFFLOAD_JOB_DIR/work/go.tar.gz"
tar -xf "$OFFLOAD_JOB_DIR/work/modules.tar.gz"
tar -xf "$OFFLOAD_JOB_DIR/work/source.tar" -C source
cd source
# Git archive can honor export-ignore or export-subst. Fail closed if its
# materialized contents differ from the actual commit tree, even by mode.
(
  export GIT_DIR="$OFFLOAD_CACHE/index.git" GIT_WORK_TREE="$PWD"
  git init -q --object-format="$1"
  git add --force --all .
  test "$(git write-tree)" = "$2"
)
test "$(go env GOOS)/$(go env GOARCH)" = linux/amd64
command -v "$(go env CC)"
go mod download
go mod verify
{
  printf '%s\n' "$OFFLOAD_JOB_ID" "$OFFLOAD_MACHINE"
  go version
  go env CC CGO_ENABLED
} > "$OFFLOAD_OUT/environment"
# Return the phase and its diagnostics even when no test binary exists.
rc=0
for phase in build vet test; do
  args=(-mod=readonly)
  if [[ $phase == test ]]; then args+=(-count=1 -json); fi
  go "$phase" "${args[@]}" ./... 2>&1 | tee "$OFFLOAD_OUT/$phase.log" || { rc=$?; break; }
done
cp "$OFFLOAD_JOB_DIR/work/inputs.sha256" "$OFFLOAD_OUT/"
printf '%s\n' "$phase" > "$OFFLOAD_OUT/phase"
printf '%s\n' "$rc" > "$OFFLOAD_OUT/check.exit"
du -sk "$OFFLOAD_JOB_DIR" > "$OFFLOAD_OUT/final-scratch-kib" || :
exit "$rc"
