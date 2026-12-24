#!/usr/bin/env bash
set -euo pipefail

if [[ $# -ne 3 || "$1" != *@sha256:* ]]; then
  echo "Usage: scripts/image-archive.sh <repository@sha256:digest> <repository:tag> <archive.oci.tar>" >&2
  echo "Saves every platform of an image, with its SBOMs and provenance, as an OCI archive that loads under the given name and keeps the digest." >&2
  exit 2
fi
image="$1" name="$2" archive="$3"

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

cosign save --dir "$work/layout" "$image"
jq --arg digest "${image#*@}" --arg name "$name" --arg tag "${name##*:}" '
  .manifests |= (map(select(.digest == $digest)) | map(.annotations = {
    "io.containerd.image.name": $name,
    "org.opencontainers.image.ref.name": $tag
  })) | if (.manifests | length) == 1 then . else error("the saved image does not hold \($digest) once") end
' "$work/layout/index.json" >"$work/index.json"
mv "$work/index.json" "$work/layout/index.json"
tar -cf "$archive" -C "$work/layout" oci-layout index.json blobs
