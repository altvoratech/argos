#!/bin/sh
# Format, vet and tests of the code in a folder. Used by the pre-push hook and by CI.
set -eu
# The tests create repositories, and must not see the one that runs the hook.
# shellcheck disable=SC2046
unset $(git rev-parse --local-env-vars)
cd "$1"
unformatted=$(gofmt -l cmd internal)
if [ -n "$unformatted" ]; then
  echo "Run gofmt -w on:" "$unformatted" >&2
  exit 1
fi
go vet ./...
GOOS=darwin go vet ./...
go test -race ./...
