#!/bin/sh
# Share target selection, version parsing and output staging with the packer.
set -eu
exec node "$(dirname "$0")/pack.mjs" --build "$@"
