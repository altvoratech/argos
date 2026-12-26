#!/bin/sh
# Builds the static binaries of all systems. Usage: npm/build.sh <destination>
set -eu
destination=${1:?usage: npm/build.sh <destination>}
version=$(sed -nE 's/^  "version": "(.*)",/\1/p' "$(dirname "$0")/argos/package.json")
for target in linux-x64 linux-arm64 darwin-x64 darwin-arm64; do
  arch=${target#*-}
  [ "$arch" = x64 ] && arch=amd64
  CGO_ENABLED=0 GOOS=${target%-*} GOARCH=$arch go build -trimpath \
    -ldflags "-s -w -X github.com/altvoratech/argos/internal/cli.Version=$version" \
    -o "$destination/$target/argos" ./cmd/argos
done
