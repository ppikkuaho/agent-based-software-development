#!/bin/sh
# inputs.sh FOLDER: fetches what build.sh, pipeline.json and the workers need from outside, from public sources, into the
# folder that GUI2_INPUTS names. What is there already is kept, so the same command goes on after an interruption; to
# get something anew, remove it first. It needs python3.14 with pip, go, curl and tar. FOLDER/python uses that python3.14.
# The version of Go for Linux has to be the one installed here, or no worker is asked. build.sh checks the archive of
# Freehand, and go.sum the modules; the other digests are here.
set -eu
: "${1:?}" # before the trap, see internal/sessions/freehand/tests/check.sh
mkdir -p "$1"; out=$(cd "$1" && pwd)
cd "$(dirname "$0")"
work=$out/part; rm -rf "$work"; mkdir "$work"; trap 'rm -rf "$work"' EXIT # there, so that mv names only what is whole
failed=0
get() { # NAME COMMAND...: the command makes $work/NAME
	name=$1; shift
	test ! -e "$out/$name" || return 0
	if "$@" && mv "$work/$name" "$out/$name"; then echo "$name: fetched"; else echo "$name: could not be fetched" >&2; failed=1; fi
}
freehand() { curl -fsSL -o "$work/$name" https://github.com/microsoft/FreeHand/archive/5415e4530b765d2cde68093babc3999a77352028.zip; }
sdk() {
	curl -fsSL -o "$work/$name" "https://go.dev/dl/$name" &&
		echo "65efbc80fdc1fa2cd2631cad5b481777a68e8725f34e89f50fc6ac714e379b40  $work/$name" | shasum -a 256 -c - >/dev/null
}
modules() {
	GOMODCACHE=$work/cache GOFLAGS=-modcacherw go mod download && mv "$work/cache/cache/download" "$work/modules" &&
		tar -czf "$work/$name" -C "$work" modules
}
packages() { # the wheels for any system, because Linux gets them too
	cat > "$work/packages" <<-'END'
		markdown-it-py==4.3.0 --hash=sha256:7aa1511a46c39138de78d9eba92ce47e63124d8003fc98b3a351909e04239efa
		mdurl==0.1.2 --hash=sha256:84008a41e51615a49fc9966191ff91509e3c40b939176e643fd50a5c2196b8f8
		prompt-toolkit==3.0.53 --hash=sha256:01c0891d7f9237d5e339f7d3e42cdae80b7534abb1c7c0e3352efba6231492f2
		pygments==2.21.0 --hash=sha256:2363c69b61c4a97c838da3b130dcd6468f4848992b21a82f2a63ec34377137d9
		rich==15.0.0 --hash=sha256:33bd4ef74232fb73fe9279a257718407f169c09b78a87ad3d296f548e27de0bb
		wcwidth==0.9.6 --hash=sha256:a1e564ff7fc57c735e8d798048c2be7ccad6f6e8caa5e2e44979ec56b98aa85c
	END
	python3.14 -I -m pip --isolated --disable-pip-version-check install -q --no-deps --no-compile --only-binary :all: \
		--platform any --require-hashes -r "$work/packages" --target "$work/site" &&
		rm -rf "$work/site/bin" && tar -czf "$work/$name" -C "$work/site" .
}
python() {
	python3.14 -m venv --without-pip "$work/python" &&
		tar -xzf "$out/freehand-python.tar.gz" -C "$work/python/lib/python3.14/site-packages"
}
get FreeHand-5415e45.zip freehand
get go1.27.3.linux-amd64.tar.gz sdk
get modules.tar.gz modules
get freehand-python.tar.gz packages
get python python
exit $failed
