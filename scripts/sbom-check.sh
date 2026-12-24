#!/usr/bin/env bash
set -euo pipefail

if [[ $# -ne 2 ]]; then
  echo "Usage: scripts/sbom-check.sh <javascript-packages.spdx.json> <sbom.spdx.json>" >&2
  echo "Fails unless the SBOM names exactly the JavaScript packages, Bun and copied sources of the list." >&2
  exit 2
fi

differences="$(jq -rn --slurpfile listed "$1" --slurpfile sbom "$2" '
  def locators: [.packages[].externalRefs[]? | select(.referenceType == "purl").referenceLocator | select(test("^pkg:(npm|github)/"))];
  def without_locator: [.packages[] | select(any(.externalRefs[]?; .referenceType == "purl") | not).name];
  def names: [.packages[].name];
  $listed[0] as $listed | $sbom[0] as $sbom |
  if ($listed | locators) == [] then "the list names no package" else empty end,
  ((($listed | locators) - ($sbom | locators)) + (($listed | without_locator) - ($sbom | names)) | unique[] | "the SBOM lacks \(.)"),
  (($sbom | locators) - ($listed | locators) | unique[] | "the list lacks \(.), which the SBOM names")
')"
[[ -z "$differences" ]] || {
  sed 's/^/sbom-check: /' <<<"$differences" >&2
  exit 1
}
