#!/bin/sh
set -eu
cd "$(dirname "$0")"
export CGO_ENABLED=0 GOOS=linux GOTOOLCHAIN=local
mkdir -p dist
test -f vendor/modules.txt || go mod vendor
go test -mod=vendor -buildvcs=false -count=1 -v ./...
for arch in arm64 armv7; do
 if [ "$arch" = armv7 ]; then export GOARCH=arm GOARM=7; else export GOARCH=arm64; unset GOARM; fi
 go build -mod=vendor -trimpath -buildvcs=false -ldflags='-s -w -buildid=' -o "dist/xray-connect-$arch" .
done
unset GOARCH GOARM
python3 package.py
