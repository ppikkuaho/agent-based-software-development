#!/bin/sh
# prepare.sh: makes a Linux machine or a Mac ready for the checks in project.json. It puts Go and what the checks expect in
# GUI2_INPUTS into $HOME, which is the project's own there, and enters them in $HOME/.profile. What is there it leaves, so
# after an interruption the next one goes on. The digests are those in inputs.sh; when one changes, the folder gets a new
# name, or the machines keep what they have. It needs curl, tar and python3.14.
# On a Mac what Homebrew has installed is used, also its Go if it is this version.
set -eu
work=$HOME/part # only one prepare runs at a time
get() { # NAME DIGEST URL
	curl -fsSL -o "$work/$1" "$3"
	echo "$2  $work/$1" | sha256sum -c - >/dev/null
}
brew= archive=linux-amd64 digest=65efbc80fdc1fa2cd2631cad5b481777a68e8725f34e89f50fc6ac714e379b40
if test "$(uname)" = Darwin; then
	brew=/opt/homebrew/bin: archive=darwin-arm64 digest=dd3908cf20959d798c1e06ebe5b72213f0505ce01373b40ce3110975a6cd99c2
	PATH=$brew$PATH
fi
if ! test -e "$HOME/go1.27.3" && ! { test "$brew" && test "$(GOTOOLCHAIN=local go env GOVERSION)" = go1.27.3; }; then
	rm -rf "$work"; mkdir "$work"
	get archive $digest https://go.dev/dl/go1.27.3.$archive.tar.gz
	tar -xzf "$work/archive" -C "$work"
	mv "$work/go" "$HOME/go1.27.3" # last, so that it is there only when it is whole
	rm -rf "$work"
fi
if ! test -e "$HOME/inputs-1"; then
	rm -rf "$work"; mkdir "$work" "$work/inputs" "$work/site"
	get inputs/FreeHand-5415e45.zip 1deaab8ab0200e5acf88327961375b0e7d84f972fd8e952bdc064ce41dde0be0 \
		https://github.com/microsoft/FreeHand/archive/5415e4530b765d2cde68093babc3999a77352028.zip
	while read -r name version digest; do
		file=$(echo "$name" | tr - _)-$version-py3-none-any.whl
		get "$file" "$digest" "https://files.pythonhosted.org/packages/py3/${name%"${name#?}"}/$name/$file"
		python3.14 -I -m zipfile -e "$work/$file" "$work/site"
	done <<-'END'
		markdown-it-py 4.3.0 7aa1511a46c39138de78d9eba92ce47e63124d8003fc98b3a351909e04239efa
		mdurl 0.1.2 84008a41e51615a49fc9966191ff91509e3c40b939176e643fd50a5c2196b8f8
		prompt-toolkit 3.0.53 01c0891d7f9237d5e339f7d3e42cdae80b7534abb1c7c0e3352efba6231492f2
		pygments 2.21.0 2363c69b61c4a97c838da3b130dcd6468f4848992b21a82f2a63ec34377137d9
		rich 15.0.0 33bd4ef74232fb73fe9279a257718407f169c09b78a87ad3d296f548e27de0bb
		wcwidth 0.9.6 a1e564ff7fc57c735e8d798048c2be7ccad6f6e8caa5e2e44979ec56b98aa85c
	END
	tar -czf "$work/inputs/freehand-python.tar.gz" -C "$work/site" .
	mv "$work/inputs" "$HOME/inputs-1"
	rm -rf "$work"
fi
cat > "$HOME/.profile.new" <<END
export PATH="\$HOME/go1.27.3/bin:$brew\$PATH"
export GUI2_INPUTS="\$HOME/inputs-1"
export TZ=Europe/Helsinki
export GOTOOLCHAIN=local
END
mv "$HOME/.profile.new" "$HOME/.profile" # whole each time: nothing of another commit stays, and a run beside it can read it
