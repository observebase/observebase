#!/usr/bin/env bash
set -euo pipefail

if [[ $# -ne 2 ]]; then
  echo "Usage: scripts/release-reference.sh <commit or tag> <archive.tar.gz>" >&2
  echo "Writes the files the docs are generated from and checked against, at their paths here, with the commit's name in VERSION." >&2
  exit 2
fi

git archive --format=tar.gz --add-virtual-file="VERSION:$1"$'\n' --output="$2" "$1" -- \
  api spec/schema spec/examples reference deploy/helm/examples internal/surface/testdata/trust-boundaries.json
