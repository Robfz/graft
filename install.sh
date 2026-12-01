#!/bin/sh
# Installs or updates graft in ~/.local/bin from the latest GitHub release:
#   curl -fsSL https://raw.githubusercontent.com/robfz/graft/main/install.sh | sh
set -eu

url=https://github.com/robfz/graft/releases/latest/download/graft
dir="$HOME/.local/bin"

if [ "$(uname -s)/$(uname -m)" != "Darwin/arm64" ]; then
	echo "graft: only macOS on Apple silicon is supported" >&2
	exit 1
fi

mkdir -p "$dir"
# Download next to the target and rename, so a failed download leaves any
# installed graft untouched.
tmp=$(mktemp "$dir/.graft.XXXXXX")
trap 'rm -f "$tmp"' EXIT
curl -fsSL "$url" -o "$tmp"
chmod +x "$tmp"
mv "$tmp" "$dir/graft"
echo "installed graft $("$dir/graft" --version) to $dir/graft"

case ":$PATH:" in
*":$dir:"*) ;;
*) echo "note: $dir is not on your PATH" >&2 ;;
esac
