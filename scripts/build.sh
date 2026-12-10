#!/bin/sh
# Builds cmpsr.
#
#   scripts/build.sh         this computer: bin/cmpsr, and the copy the npm launcher starts
#   scripts/build.sh all     every system we ship: npm/bin/ for the npm package, and
#                            dist/ with the archives and checksums for the GitHub release
set -eu

cd "$(dirname "$0")/.."

FLAGS='-s -w'

build() {
    # $1 Go system, $2 Go architecture, $3 where to
    CGO_ENABLED=0 GOOS="$1" GOARCH="$2" go build -trimpath -ldflags "$FLAGS" -o "$3" ./cmd/cmpsr
}

# The names Node.js uses, which is what the launcher looks for.
node_name() {
    os="$1"; arch="$2"; suffix=""

    [ "$os" = "windows" ] && os="win32" && suffix=".exe"
    [ "$arch" = "amd64" ] && arch="x64"

    echo "cmpsr-$os-$arch$suffix"
}

mkdir -p bin npm/bin

if [ "${1:-}" != "all" ]; then
    os="$(go env GOOS)"; arch="$(go env GOARCH)"; suffix=""

    [ "$os" = "windows" ] && suffix=".exe"

    build "$os" "$arch" "bin/cmpsr$suffix"
    cp "bin/cmpsr$suffix" "npm/bin/$(node_name "$os" "$arch")"

    exit 0
fi

rm -rf dist npm/bin
mkdir -p dist npm/bin

for target in darwin/arm64 darwin/amd64 linux/amd64 linux/arm64 windows/amd64; do
    os="${target%/*}"; arch="${target#*/}"
    name="$(node_name "$os" "$arch")"

    echo "building $name"
    build "$os" "$arch" "npm/bin/$name"

    stage="dist/stage"
    archive="${name%.exe}"

    rm -rf "$stage" && mkdir -p "$stage"
    cp LICENSE README.md "$stage/"

    if [ "$os" = "windows" ]; then
        cp "npm/bin/$name" "$stage/cmpsr.exe"
        (cd "$stage" && zip -q -9 "../$archive.zip" cmpsr.exe LICENSE README.md)
    else
        cp "npm/bin/$name" "$stage/cmpsr"
        tar -czf "dist/$archive.tar.gz" -C "$stage" cmpsr LICENSE README.md
    fi

    rm -rf "$stage"
done

# Written outside dist first, so that the list does not include itself.
(cd dist && { sha256sum -- * 2>/dev/null || shasum -a 256 -- *; } > ../checksums.tmp)
mv checksums.tmp dist/checksums.txt

ls -l dist
