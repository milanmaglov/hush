#!/bin/sh
# Builds hush for every system into dist/, with the checksums. Usage: ./build.sh 0.1.0
set -eu
version=${1:?give the version, e.g. 0.1.0}
mkdir -p dist
for target in linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64 windows/arm64; do
	os=${target%/*}
	file=hush-$os-${target#*/}
	[ "$os" = windows ] && file=$file.exe
	CGO_ENABLED=0 GOOS=$os GOARCH=${target#*/} \
		go build -trimpath -ldflags "-s -w -X main.version=$version" -o "dist/$file" .
done
cd dist
sha256sum hush-* > SHA256SUMS
