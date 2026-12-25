#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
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

notes() {
  bash "$ROOT/scripts/release-notes.sh" "$@"
}

tags() {
  bash "$ROOT/scripts/release-tags.sh" "$@"
}

cat >"$TMP/CHANGELOG.md" <<'EOF'
# Changelog

## [Unreleased]

- Next thing.

## [0.2.0] - 2026-11-20

### Added

- Investigations.
- Code Mode.


## [0.1.0] - 2026-10-01

- First release.

[Unreleased]: https://example.com/compare/v0.2.0...HEAD
[0.2.0]: https://example.com/compare/v0.1.0...v0.2.0
EOF

expect "the notes are the section of the tag without its trailing blank lines" 0 $'### Added\n\n- Investigations.\n- Code Mode.' notes v0.2.0 "$TMP/CHANGELOG.md"
expect "the last section ends at the link definitions" 0 '- First release.' notes v0.1.0 "$TMP/CHANGELOG.md"
expect "a prerelease uses the section of its release" 0 $'### Added\n\n- Investigations.\n- Code Mode.' notes v0.2.0-rc.1 "$TMP/CHANGELOG.md"
expect "a prerelease of an unwritten release uses Unreleased" 0 '- Next thing.' notes v0.3.0-rc.1 "$TMP/CHANGELOG.md"
expect "a release without a section fails" 1 "release-notes.sh: no section for 0.3.0 in $TMP/CHANGELOG.md" notes v0.3.0 "$TMP/CHANGELOG.md"
expect "the changelog defaults to CHANGELOG.md in the working directory" 0 '- First release.' bash -c 'cd "$1" && bash "$2" v0.1.0' _ "$TMP" "$ROOT/scripts/release-notes.sh"
expect "the notes need a tag" 1 "$ROOT/scripts/release-notes.sh: line 4: 1: usage: release-notes.sh vX.Y.Z[-prerelease] [CHANGELOG.md]" notes

expect "a release is tagged with its version, its minor line and latest" 0 $'1.12.3\n1.12\nlatest' tags v1.12.3
expect "a prerelease is tagged with its version only" 0 '0.2.0-rc.1' tags v0.2.0-rc.1
for tag in 0.2.0 v0.2 v01.2.3 v1.2.3-rc_1 v1.2.3+build; do
  expect "$tag is not a release tag" 1 "release-tags.sh: $tag is not a vMAJOR.MINOR.PATCH[-prerelease] tag" tags "$tag"
done
expect "the tags need a tag" 1 "$ROOT/scripts/release-tags.sh: line 4: 1: usage: release-tags.sh vX.Y.Z[-prerelease]" tags

reference="$TMP/reference.tar.gz"
expect "the reference archive packs a commit" 0 '' bash -c 'cd "$1" && scripts/release-reference.sh HEAD "$2"' _ "$ROOT" "$reference"
expect "the reference archive names the commit it holds" 0 HEAD tar xzOf "$reference" VERSION
for file in api/openapi.yaml spec/schema/observespec.v0.json reference/states.md reference/tools.json \
  deploy/helm/examples/two-servers.yaml internal/surface/testdata/trust-boundaries.json; do
  expect "the reference archive holds $file" 0 "$file" tar tzf "$reference" "$file"
done
expect "the reference archive needs a commit and a file" 2 "$(printf 'Usage: scripts/release-reference.sh <commit or tag> <archive.tar.gz>\nWrites the files the docs are generated from and checked against, at their paths here, with the commit%ss name in VERSION.' "'")" bash "$ROOT/scripts/release-reference.sh"

edition() {
  bash "$ROOT/scripts/edition-check.sh" "$@"
}

binary() {
  local file="$TMP/$1"
  shift
  printf '\0%s\0' "$@" >"$file"
}

binary open '<div id="root"></div>' 'github.com/observebase/observebase/internal/app'
binary enterprise '<div id="root"></div>' $'dep\tgithub.com/observebase/observebase/ee\t(devel)' 'Only Superusers manage workspaces'
binary linked '<div id="root"></div>' 'github.com/observebase/observebase/ee/workspaces.New'
binary web-only '<div id="root"></div>' 'Only Superusers manage workspaces'
binary no-web 'github.com/observebase/observebase/internal/app'

expect "an open build holds no Enterprise code" 0 '' edition open "$TMP/open"
expect "an Enterprise build holds it" 0 '' edition enterprise "$TMP/enterprise"
expect "an open build that links ee/ is refused" 1 "edition-check: $TMP/linked is an open build that holds Enterprise code: github.com/observebase/observebase/ee" edition open "$TMP/linked"
expect "an open build with the Enterprise web app is refused" 1 "edition-check: $TMP/web-only is an open build that holds Enterprise code: Only Superusers manage workspaces" edition open "$TMP/web-only"
expect "an Enterprise build of only the open code is refused" 1 "edition-check: $TMP/open is an Enterprise build without: github.com/observebase/observebase/ee" edition enterprise "$TMP/open"
expect "a server without the web app is refused" 1 "edition-check: $TMP/no-web has no web app in it; build the web app first" edition open "$TMP/no-web"

mkdir -p "$TMP/bin"
cat >"$TMP/bin/go" <<'EOF'
#!/usr/bin/env bash
cat "$3"
EOF
cat >"$TMP/bin/syft" <<'EOF'
#!/usr/bin/env bash
echo "syft ${*:2}"
[[ -z "${SYFT_FINDS:-}" ]] || cp "$SYFT_FINDS" "${3#spdx-json=}"
EOF
chmod +x "$TMP/bin/go" "$TMP/bin/syft"

go_binary() {
  mkdir -p "$(dirname "$1")"
  {
    printf '%s: go1.27.5\n\tpath\tgithub.com/observebase/observebase/%s\n' "$1" "$2"
    printf '\tdep\tgithub.com/observebase/observebase\tv0.0.0\n\t=>\t../\t(devel)\t\n'
    printf '\tdep\texample.com/%s\tv1.0.0\th1:x=\n' "${@:3}"
  } >"$1"
}

license_files() {
  mkdir -p "$1/ee"
  echo text | tee "$1/LICENSE" "$1/NOTICE" "$1/ee/LICENSE" "$1/javascript-packages.spdx.json" >/dev/null
  printf 'Go standard library 1.27.5\n' >"$1/THIRD_PARTY_LICENSES.txt"
  printf 'example.com/%s v1.0.0\n' "${@:2}" >>"$1/THIRD_PARTY_LICENSES.txt"
}

licenses() {
  PATH="$TMP/bin:$PATH" bash "$ROOT/scripts/license-check.sh" "$@"
}

go_binary "$TMP/licensed/observebase-server" cmd/observebase-server a b
go_binary "$TMP/licensed/observebase-ee" ee/cmd/observebase-ee a b only-in-ee
license_files "$TMP/licensed" a b
expect "a binary whose modules all have a text passes" 0 '' licenses "$TMP/licensed" "$TMP/licensed/observebase-server"
expect "a module only the Enterprise server links needs its text" 1 "license-check: THIRD_PARTY_LICENSES.txt has no text for example.com/only-in-ee v1.0.0, which $TMP/licensed/observebase-ee links" licenses "$TMP/licensed" "$TMP/licensed/observebase-ee"
license_files "$TMP/licensed" a b only-in-ee
expect "an Enterprise server with every text passes" 0 '' licenses "$TMP/licensed" "$TMP/licensed/observebase-ee"
rm "$TMP/licensed/ee/LICENSE"
expect "an Enterprise server needs ee/LICENSE" 1 "license-check: $TMP/licensed/observebase-ee ships without ee/LICENSE" licenses "$TMP/licensed" "$TMP/licensed/observebase-ee"
expect "an open server does not" 0 '' licenses "$TMP/licensed" "$TMP/licensed/observebase-server"
license_files "$TMP/other-go" a b
printf 'example.com/a v1.0.0\nexample.com/b v1.0.0\nGo standard library 1.27.4\n' >"$TMP/other-go/THIRD_PARTY_LICENSES.txt"
expect "the Go standard library needs the text of its version" 1 "license-check: THIRD_PARTY_LICENSES.txt has no text for Go standard library 1.27.5, which $TMP/licensed/observebase-server links" licenses "$TMP/other-go" "$TMP/licensed/observebase-server"
for file in LICENSE NOTICE THIRD_PARTY_LICENSES.txt javascript-packages.spdx.json; do
  license_files "$TMP/without" a b
  rm "$TMP/without/$file"
  expect "a server without $file is refused" 1 "license-check: $TMP/licensed/observebase-server ships without $file" licenses "$TMP/without" "$TMP/licensed/observebase-server"
done
printf '%s: go1.27.5\n\tpath\texample.com/other\n' "$TMP/other" >"$TMP/other"
expect "another program is refused" 1 "license-check: $TMP/other is not an Observebase binary" licenses "$TMP/licensed" "$TMP/other"

sbom() {
  PATH="$TMP/bin:$PATH" bash "$ROOT/scripts/archive-sbom.sh" "$@"
}

license_files "$TMP/cli" a
rm "$TMP/cli/javascript-packages.spdx.json"
go_binary "$TMP/cli/observebase" cmd/observebase a
tar -czf "$TMP/observebase_1.2.3_linux_arm64.tar.gz" -C "$TMP/cli" .
expect "a complete archive gets its SBOM" 0 'syft --output spdx-json=x --select-catalogers +sbom-cataloger' sbom "$TMP/observebase_1.2.3_linux_arm64.tar.gz" --output spdx-json=x
mv "$TMP/cli/observebase" "$TMP/cli/observebase.exe"
(cd "$TMP/cli" && zip -qr "$TMP/observebase_1.2.3_windows_arm64.zip" .)
expect "so does a complete zip for Windows" 0 'syft --output spdx-json=x --select-catalogers +sbom-cataloger' sbom "$TMP/observebase_1.2.3_windows_arm64.zip" --output spdx-json=x
rm "$TMP/cli/THIRD_PARTY_LICENSES.txt"
tar -czf "$TMP/observebase_1.2.3_windows_arm64.tar.gz" -C "$TMP/cli" .
incomplete() {
  sbom "$TMP/observebase_1.2.3_windows_arm64.tar.gz" 2>&1 | sed 's# .*/# #'
  return "${PIPESTATUS[0]}"
}
expect "an archive without the texts gets none" 1 'license-check: observebase.exe ships without THIRD_PARTY_LICENSES.txt' incomplete

packages() {
  jq -n '{packages: [$ARGS.positional[] | if startswith("pkg:") then {name: ., externalRefs: [{referenceType: "purl", referenceLocator: .}]} else {name: .} end]}' --args "$@"
}

same_packages() {
  bash "$ROOT/scripts/sbom-check.sh" "$TMP/listed.json" "$TMP/sbom.json"
}

packages pkg:npm/a@1.0.0 pkg:npm/b@2.0.0 pkg:github/oven-sh/bun@bun-v1.4.2 'Copied into web/x' >"$TMP/listed.json"
packages pkg:github/oven-sh/bun@bun-v1.4.2 pkg:npm/b@2.0.0 pkg:golang/example.com/a@v1.0.0 pkg:npm/a@1.0.0 'Copied into web/x' >"$TMP/sbom.json"
expect "an SBOM with every listed package passes, whatever Go modules it names" 0 '' same_packages
packages pkg:npm/a@1.0.0 pkg:npm/b@2.0.1 pkg:npm/c@1.0.0 pkg:golang/example.com/a@v1.0.0 >"$TMP/sbom.json"
expect "the same number of other packages does not" 1 'sbom-check: the SBOM lacks Copied into web/x
sbom-check: the SBOM lacks pkg:github/oven-sh/bun@bun-v1.4.2
sbom-check: the SBOM lacks pkg:npm/b@2.0.0
sbom-check: the list lacks pkg:npm/b@2.0.1, which the SBOM names
sbom-check: the list lacks pkg:npm/c@1.0.0, which the SBOM names' same_packages
packages >"$TMP/listed.json"
packages >"$TMP/sbom.json"
expect "an empty list is refused" 1 'sbom-check: the list names no package' same_packages

license_files "$TMP/server" a
go_binary "$TMP/server/observebase-server" cmd/observebase-server a
packages pkg:npm/a@1.0.0 >"$TMP/server/javascript-packages.spdx.json"
server_archive="$TMP/observebase-server_1.2.3_linux_arm64.tar.gz"
tar -czf "$server_archive" -C "$TMP/server" .
export SYFT_FINDS="$TMP/server/javascript-packages.spdx.json"
expect "a server archive whose SBOM names its packages passes" 0 "syft --output spdx-json=$TMP/server.sbom.json --select-catalogers +sbom-cataloger" sbom "$server_archive" --output "spdx-json=$TMP/server.sbom.json"
export SYFT_FINDS="$TMP/sbom.json"
expect "one whose SBOM misses a package is refused" 1 "syft --output spdx-json=$TMP/server.sbom.json --select-catalogers +sbom-cataloger
sbom-check: the SBOM lacks pkg:npm/a@1.0.0" sbom "$server_archive" --output "spdx-json=$TMP/server.sbom.json"
unset SYFT_FINDS

docs_ref() {
  printf '%b' "$1" | bash "$ROOT/scripts/release-docs-ref.sh" "${@:2}"
}

fix="Set core-ref.txt on the main branch of observebase/docs to abc, fix what its CI finds, then re-run this job."
expect "a release passes when the docs were checked against its commit" 0 '' docs_ref 'abc\n' abc
expect "a release stops when the docs were checked against another commit" 1 "release-docs-ref.sh: the docs were checked against old, not against abc"$'\n'"$fix" docs_ref 'old\n' abc
expect "a release stops when the docs' commit cannot be read" 1 "release-docs-ref.sh: the docs were checked against no commit, not against abc"$'\n'"$fix" docs_ref '' abc
expect "the docs check needs the release commit" 2 $'Usage: scripts/release-docs-ref.sh <release commit>\nReads the docs repository\'s core-ref.txt on stdin, and fails unless it names the release commit.' docs_ref 'abc\n'

printf 'release-scripts-test.sh: %d passed, %d failed\n' "$passed" "$failed"
((failed == 0))
