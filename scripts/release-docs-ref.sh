#!/usr/bin/env bash
set -euo pipefail

if [[ $# -ne 1 ]]; then
  echo "Usage: scripts/release-docs-ref.sh <release commit>" >&2
  echo "Reads the docs repository's core-ref.txt on stdin, and fails unless it names the release commit." >&2
  exit 2
fi

ref="$(cat)"
if [[ "$ref" != "$1" ]]; then
  echo "release-docs-ref.sh: the docs were checked against ${ref:-no commit}, not against $1" >&2
  echo "Set core-ref.txt on the main branch of observebase/docs to $1, fix what its CI finds, then re-run this job." >&2
  exit 1
fi
