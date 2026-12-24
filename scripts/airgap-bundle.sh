#!/usr/bin/env bash
set -euo pipefail

usage() {
  cat >&2 <<'USAGE'
Usage: scripts/airgap-bundle.sh <version> <docs directory> <images directory> <license texts> <bundle.tar.gz>

Packs one release for an install with no internet access: images, chart, docs, SBOMs,
license files, signatures and checksums. The images directory holds, for observebase and
observebase-ee, NAME_VERSION.oci.tar from scripts/image-archive.sh and NAME_VERSION.sigstore.json
from cosign sign --bundle. The license texts are the file make third-party-licenses writes.
cosign signs the checksums.
USAGE
  exit 2
}

die() {
  printf 'airgap-bundle: %s\n' "$1" >&2
  exit 1
}

[[ $# -eq 5 ]] || usage
version="$1" docs="$2" images="$3" license_texts="$4" bundle="$5"
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
EDITIONS=(observebase observebase-ee)
PLATFORMS=(amd64 arm64)

[[ -d "$docs" && -n "$(find "$docs" -name '*.md' -print -quit)" ]] || die "$docs holds no Markdown page"
[[ -s "$license_texts" ]] || die "$license_texts holds no license texts"
for name in "${EDITIONS[@]}"; do
  for file in "${name}_$version.oci.tar" "${name}_$version.sigstore.json"; do
    [[ -s "$images/$file" ]] || die "$images has no $file"
  done
done

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
top="observebase-airgap_$version"
out="$work/$top"
mkdir -p "$out"/{images,chart,docs,sboms,licenses/ee}

blob() {
  tar -xOf "$1" "blobs/sha256/${2#sha256:}"
}

platform_sbom() {
  local archive="$1" platform="$2" index image attestation sbom
  index="$(blob "$archive" "$(tar -xOf "$archive" index.json | jq -r '.manifests[0].digest')")"
  image="$(jq -r --arg arch "$platform" '.manifests[] | select(.platform.os == "linux" and .platform.architecture == $arch).digest' <<<"$index")"
  [[ -n "$image" ]] || die "$archive has no linux/$platform image"
  attestation="$(jq -r --arg image "$image" '.manifests[] | select(.annotations["vnd.docker.reference.digest"] == $image).digest' <<<"$index")"
  [[ -n "$attestation" ]] || die "$archive has no attestations for linux/$platform"
  sbom="$(blob "$archive" "$attestation" | jq -r '.layers[] | select(.annotations["in-toto.io/predicate-type"] == "https://spdx.dev/Document").digest')"
  [[ -n "$sbom" ]] || die "$archive has no SBOM for linux/$platform"
  blob "$archive" "$sbom" | jq .predicate
}

for name in "${EDITIONS[@]}"; do
  cp "$images/${name}_$version.oci.tar" "$images/${name}_$version.sigstore.json" "$out/images/"
  for platform in "${PLATFORMS[@]}"; do
    platform_sbom "$images/${name}_$version.oci.tar" "$platform" >"$out/sboms/${name}_${version}_linux_$platform.spdx.json"
  done
done

(cd "$ROOT" && go tool -modfile=tools/helm/go.mod helm package deploy/helm/observebase \
  --version "$version" --app-version "$version" --destination "$out/chart") >/dev/null
cp -R "$docs/." "$out/docs/"
cp "$ROOT/LICENSE" "$ROOT/NOTICE" "$out/licenses/"
cp "$license_texts" "$out/licenses/THIRD_PARTY_LICENSES.txt"
cp "$ROOT/ee/LICENSE" "$out/licenses/ee/"
sed "s/@VERSION@/$version/g" "$ROOT/deploy/airgap/INSTALL.md" >"$out/INSTALL.md"
cosign trusted-root create --with-default-services --out "$out/trusted_root.json"
chmod 0644 "$out/trusted_root.json"

(cd "$out" && find . -type f | LC_ALL=C sort | sed 's#^\./##' | tr '\n' '\0' | xargs -0 shasum -a 256) >"$work/SHA256SUMS"
mv "$work/SHA256SUMS" "$out/"
cosign sign-blob --yes --bundle "$out/SHA256SUMS.sigstore.json" "$out/SHA256SUMS" >/dev/null
tar -czf "$bundle" -C "$work" "$top"
