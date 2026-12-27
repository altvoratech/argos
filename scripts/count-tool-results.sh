#!/bin/sh
set -eu

if [ "$#" -ne 1 ]; then
  echo "Usage: $0 SESSION.jsonl" >&2
  exit 2
fi

jq -n 'reduce (inputs | select(.event == "tool_result")) as $event (0; . + 1)' < "$1"
