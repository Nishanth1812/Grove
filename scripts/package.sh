#!/usr/bin/env bash
# Builds Grove for every supported system and packs each program with the documents.
# usage: scripts/package.sh <out-dir> [<tag>]
# Keep <out-dir> outside the repository: files inside it would mark the build "+dirty".
# Make real releases on Linux or macOS: Windows cannot mark a program as executable.
set -euo pipefail

mkdir -p "$1"
out=$(cd "$1" && pwd)
tag=${2:-}
cd "$(dirname "$0")/.."

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

for target in windows/amd64 windows/arm64 linux/amd64 linux/arm64 darwin/amd64 darwin/arm64; do
	os=${target%/*} arch=${target#*/}
	exe=grove format=tar.gz
	if [ "$os" = windows ]; then exe=grove.exe format=zip; fi

	program=$work/$os-$arch/$exe
	CGO_ENABLED=0 GOOS=$os GOARCH=$arch go build -trimpath -o "$program" ./cmd/grove

	if [ -n "$tag" ]; then
		built=$(go version -m "$program" | awk '$1 == "mod" { print $3 }')
		[ "$built" = "$tag" ] || { echo "$target says it is $built, not $tag" >&2; exit 1; }
	fi

	name=grove_${tag:-dev}_${os}_$arch
	git archive --format="$format" --prefix="$name/" --add-file="$program" \
		-o "$out/$name.$format" HEAD LICENSE README.md USAGE.md
done

cd "$out"
sha256sum grove_* > SHA256SUMS
