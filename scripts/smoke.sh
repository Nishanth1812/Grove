#!/usr/bin/env bash
# Checks one download the way a user would get it: verify, unpack, then run the
# README's quick start with the unpacked program. Run it on the matching system.
# usage: scripts/smoke.sh <dir-with-downloads> <os> <arch> [<tag>]
set -euo pipefail

dir=$(cd "$1" && pwd)
os=$2 arch=$3 tag=${4:-}
name=grove_${tag:-dev}_${os}_$arch
file=$name.tar.gz
if [ "$os" = windows ]; then file=$name.zip; fi

sum=sha256sum
command -v sha256sum >/dev/null || sum="shasum -a 256"
# Fails when the file is not listed, as well as when it does not match.
(cd "$dir" && grep -F "$file" SHA256SUMS | $sum -c -)

work=$(mktemp -d)
trap 'cd /; rm -rf "$work"' EXIT
cd "$work"
# Windows' own tar reads zip files. Its Git Bash cannot count on having unzip.
if [ "$os" = windows ]; then "$SYSTEMROOT/System32/tar.exe" -xf "$dir/$file"; else tar -xzf "$dir/$file"; fi
for f in LICENSE README.md USAGE.md; do
	[ -f "$name/$f" ] || { echo "$f is missing from $file" >&2; exit 1; }
done

export PATH="$work/$name:$PATH" HOME="$work" USERPROFILE="$work"
version=$("$work/$name/grove" version)
echo "$version"
if [ -n "$tag" ] && [ "$version" != "grove version $tag" ]; then
	echo "expected version $tag" >&2
	exit 1
fi

tr -d '\r' < "$name/README.md" |
	awk '/^## / { quick = /^## Quick start/ } /^```/ { code = quick && /^```bash/; next } code' > quickstart.sh
grep -q 'grove commit' quickstart.sh || { echo "no quick start found in README.md" >&2; exit 1; }
mkdir try
(cd try && bash -e ../quickstart.sh)
