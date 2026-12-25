#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"

if [[ ! -d "$ROOT/ee" ]]; then
  echo "airgap-bundle-test.sh: skipped, because the bundle ships both editions and ee/ is not here"
  exit 0
fi
TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT

passed=0
failed=0

expect() {
  local name="$1" want_code="$2" want="$3" code=0 got
  shift 3
  got="$("$@" 2>&1)" || code=$?
  if [[ "$code" == "$want_code" && "$got" == "$want" ]]; then
    passed=$((passed + 1))
  else
    failed=$((failed + 1))
    printf 'FAIL %s\n  want (%s): %s\n  got  (%s): %s\n' "$name" "$want_code" "$want" "$code" "$got"
  fi
}

put_blob() {
  local layout="$1" digest
  mkdir -p "$layout/blobs/sha256"
  cat >"$TMP/blob"
  digest="$(shasum -a 256 "$TMP/blob" | cut -d ' ' -f 1)"
  mv "$TMP/blob" "$layout/blobs/sha256/$digest"
  printf 'sha256:%s' "$digest"
}

image_layout() {
  local layout="$1" name="$2" arch image sbom attestation entries='[]' index
  shift 2
  for arch in "$@"; do
    image="$(jq -nc --arg id "$name $arch" '{config: $id}' | put_blob "$layout")"
    sbom="$(jq -nc --arg name "$name $arch" '{predicate: {spdxVersion: "SPDX-2.3", name: $name}}' | put_blob "$layout")"
    attestation="$(jq -nc --arg sbom "$sbom" '{layers: [{digest: $sbom, annotations: {"in-toto.io/predicate-type": "https://spdx.dev/Document"}}]}' | put_blob "$layout")"
    entries="$(jq -c --arg image "$image" --arg attestation "$attestation" --arg arch "$arch" '. + [
      {digest: $image, platform: {os: "linux", architecture: $arch}},
      {digest: $attestation, platform: {os: "unknown", architecture: "unknown"}, annotations: {"vnd.docker.reference.digest": $image}}
    ]' <<<"$entries")"
  done
  index="$(jq -c '{manifests: .}' <<<"$entries" | put_blob "$layout")"
  printf '{"imageLayoutVersion":"1.0.0"}' >"$layout/oci-layout"
  jq -n --arg digest "$index" '{manifests: [{digest: $digest, annotations: {kind: "dev.cosignproject.cosign/imageIndex"}}]}' >"$layout/index.json"
  printf '%s' "$index"
}

mkdir -p "$TMP/bin" "$TMP/images" "$TMP/docs/operate" "$TMP/empty" "$TMP/unpacked"
cat >"$TMP/bin/cosign" <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
last="${*: -1}"
case "$1" in
  save) cp -R "$SAVED_LAYOUT" "$3" ;;
  trusted-root) printf '{}' >"$last" ;;
  sign-blob) printf 'signature of %s' "$(shasum -a 256 <"$last")" >"$4" ;;
esac
EOF
cat >"$TMP/bin/go" <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
while [[ "$1" != --version ]]; do shift; done
printf 'chart' >"${*: -1}/observebase-$2.tgz"
EOF
chmod +x "$TMP/bin/cosign" "$TMP/bin/go"
export PATH="$TMP/bin:$PATH"

archive() {
  bash "$ROOT/scripts/image-archive.sh" "$@"
}

bundle() {
  bash "$ROOT/scripts/airgap-bundle.sh" "$@"
}

in_bundle() {
  (cd "$TMP/unpacked/observebase-airgap_1.2.3" && "$@")
}

named_image() {
  tar -xOf "$1" index.json | jq -r '.manifests[] | "\(.digest) \(.annotations["io.containerd.image.name"]) \(.annotations["org.opencontainers.image.ref.name"])"'
}

for name in observebase observebase-ee; do
  digest="$(image_layout "$TMP/$name" "$name" amd64 arm64)"
  export SAVED_LAYOUT="$TMP/$name"
  image="registry.example.com:5000/$name"
  expect "$name is saved as an archive" 0 '' archive "$image@$digest" "$image:1.2.3" "$TMP/images/${name}_1.2.3.oci.tar"
  expect "the archive of $name keeps its digest and carries its name" 0 "$digest $image:1.2.3 1.2.3" named_image "$TMP/images/${name}_1.2.3.oci.tar"
  printf 'signature' >"$TMP/images/${name}_1.2.3.sigstore.json"
done

another_digest() {
  local code=0
  archive example.com/a@sha256:0 example.com/a:1 "$TMP/another.tar" 2>&1 | grep -o 'the saved image does not hold .*' || code=$?
  [[ ! -e "$TMP/another.tar" ]] || echo "wrote the archive"
  return "$code"
}
expect "an archive of another digest is refused" 5 'the saved image does not hold sha256:0 once' another_digest

printf 'page' >"$TMP/docs/operate/kubernetes.md"
printf 'texts' >"$TMP/texts.txt"
printf 'picture' >"$TMP/docs/a picture.png"
expect "the bundle packs" 0 '' bundle 1.2.3 "$TMP/docs" "$TMP/images" "$TMP/texts.txt" "$TMP/bundle.tar.gz"
tar -xzf "$TMP/bundle.tar.gz" -C "$TMP/unpacked"

files='INSTALL.md
SHA256SUMS
SHA256SUMS.sigstore.json
chart/observebase-1.2.3.tgz
docs/a picture.png
docs/operate/kubernetes.md
images/observebase-ee_1.2.3.oci.tar
images/observebase-ee_1.2.3.sigstore.json
images/observebase_1.2.3.oci.tar
images/observebase_1.2.3.sigstore.json
licenses/LICENSE
licenses/NOTICE
licenses/THIRD_PARTY_LICENSES.txt
licenses/ee/LICENSE
sboms/observebase-ee_1.2.3_linux_amd64.spdx.json
sboms/observebase-ee_1.2.3_linux_arm64.spdx.json
sboms/observebase_1.2.3_linux_amd64.spdx.json
sboms/observebase_1.2.3_linux_arm64.spdx.json
trusted_root.json'
bundled_files() {
  in_bundle find . -type f | sed 's#^\./##' | LC_ALL=C sort
}
expect "the bundle holds exactly these files" 0 "$files" bundled_files
expect "the checksums list every file but themselves and their signature" 0 "$(grep -v '^SHA256SUMS' <<<"$files")" in_bundle cut -c 67- SHA256SUMS
expect "the checksums match" 0 '' in_bundle shasum -a 256 --status -c SHA256SUMS
expect "the signature covers the checksums" 0 "signature of $(in_bundle shasum -a 256 SHA256SUMS | sed 's/SHA256SUMS$/-/')" in_bundle cat SHA256SUMS.sigstore.json
expect "each SBOM is the one of its image and platform" 0 'observebase-ee arm64' in_bundle jq -r .name sboms/observebase-ee_1.2.3_linux_arm64.spdx.json
expect "the install page has no placeholder left" 1 '' in_bundle grep '@VERSION@' INSTALL.md

expect "the license texts are the file it was given" 0 'texts' in_bundle cat licenses/THIRD_PARTY_LICENSES.txt

expect "docs without a page are refused" 1 "airgap-bundle: $TMP/empty holds no Markdown page" bundle 1.2.3 "$TMP/empty" "$TMP/images" "$TMP/texts.txt" "$TMP/refused.tar.gz"
expect "missing license texts are refused" 1 "airgap-bundle: $TMP/none.txt holds no license texts" bundle 1.2.3 "$TMP/docs" "$TMP/images" "$TMP/none.txt" "$TMP/refused.tar.gz"
expect "a missing image is refused" 1 "airgap-bundle: $TMP/images has no observebase_9.9.9.oci.tar" bundle 9.9.9 "$TMP/docs" "$TMP/images" "$TMP/texts.txt" "$TMP/refused.tar.gz"
image_layout "$TMP/one-platform" observebase amd64 >/dev/null
tar -cf "$TMP/images/observebase_1.2.3.oci.tar" -C "$TMP/one-platform" oci-layout index.json blobs
expect "an image without both platforms is refused" 1 "airgap-bundle: $TMP/images/observebase_1.2.3.oci.tar has no linux/arm64 image" bundle 1.2.3 "$TMP/docs" "$TMP/images" "$TMP/texts.txt" "$TMP/refused.tar.gz"

printf 'airgap-bundle-test.sh: %d passed, %d failed\n' "$passed" "$failed"
((failed == 0))
