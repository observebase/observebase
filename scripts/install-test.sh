#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT

REL="$TMP/releases"
URL="file://$REL"
BIN="$TMP/bin"
CORE="$TMP/core"
LOG="$TMP/calls.log"
PAGE="https://github.com/observebase/observebase/releases"
mkdir -p "$BIN" "$CORE" "$TMP/home"

for tool in sh mktemp rm grep sed head awk tar gzip mkdir cp chmod mv; do
  ln -s "$(PATH=/usr/bin:/bin command -v "$tool")" "$CORE/$tool"
done
SHA256SUM="$(PATH=/usr/bin:/bin command -v sha256sum || true)"
if [ -z "$SHA256SUM" ]; then
  SHA256SUM="$TMP/sha256sum"
  printf '#!/bin/sh\nexec /usr/bin/shasum -a 256 "$@"\n' >"$SHA256SUM"
  chmod +x "$SHA256SUM"
fi
CURL="$(PATH=/usr/bin:/bin command -v curl)"

cat >"$BIN/uname" <<'EOF'
#!/bin/sh
case "$1" in
  -s) echo "${FAKE_OS:-Linux}" ;;
  -m) echo "${FAKE_ARCH:-x86_64}" ;;
esac
EOF

cat >"$BIN/web" <<'EOF'
#!/bin/sh
printf '%s %s\n' "${0##*/}" "$*" >>"$CALLS_LOG"
[ "$1" != --version ] || { echo "${FAKE_WGET_VERSION:-GNU Wget 1.21.4}"; exit 0; }
for last; do :; done
out=""
prev=""
for arg; do
  [ "$prev" != -o ] && [ "$prev" != -O ] || out="$arg"
  prev="$arg"
done
path="$FAKE_RELEASES/${last#https://releases.test/}"
[ -f "$path" ] || exit 22
cp "$path" "$out"
EOF
cp "$BIN/web" "$TMP/stub-curl"
cp "$BIN/web" "$TMP/stub-wget"
rm "$BIN/web"

cat >"$TMP/stub-cosign" <<'EOF'
#!/bin/sh
printf 'cosign %s\n' "$*" >>"$CALLS_LOG"
exit "${FAKE_COSIGN_EXIT:-0}"
EOF

cat >"$TMP/stub-shasum" <<EOF
#!/bin/sh
printf 'shasum %s\n' "\$*" >>"\$CALLS_LOG"
[ "\$1 \$2" = "-a 256" ] && exec "$SHA256SUM" "\$3"
EOF
chmod +x "$BIN/uname" "$TMP"/stub-*

release() {
  local version="$1" content="$2" platform dir="$REL/download/v$1"
  shift 2
  mkdir -p "$dir" "$TMP/pkg"
  : >"$dir/checksums.txt"
  for platform in "$@"; do
    printf '#!/bin/sh\necho "observebase %s"\n' "$content" >"$TMP/pkg/observebase"
    chmod 600 "$TMP/pkg/observebase"
    tar -czf "$dir/observebase_${version}_$platform.tar.gz" -C "$TMP/pkg" observebase
    (cd "$dir" && "$SHA256SUM" "observebase_${version}_$platform.tar.gz" >>checksums.txt)
  done
}

release 1.2.3 1.2.3 linux_amd64 darwin_arm64 linux_arm64
printf '{}\n' >"$REL/download/v1.2.3/checksums.txt.sigstore.json"
release 1.1.0 1.1.0 linux_amd64
release 1.0.0 1.0.0 linux_amd64
printf 'not the archive\n' >"$REL/download/v1.0.0/observebase_1.0.0_linux_amd64.tar.gz"
release 0.9.0 0.9.0 linux_amd64
mkdir -p "$TMP/other"
printf 'x\n' >"$TMP/other/README"
tar -czf "$REL/download/v0.9.0/observebase_0.9.0_linux_amd64.tar.gz" -C "$TMP/other" README
(cd "$REL/download/v0.9.0" && "$SHA256SUM" observebase_0.9.0_linux_amd64.tar.gz >checksums.txt)
release 2.0.0-rc.1 2.0.0-rc.1 linux_amd64
awk '{ printf "%s *%s\n", toupper($1), $2 }' "$REL/download/v2.0.0-rc.1/checksums.txt" >"$TMP/upper" && mv "$TMP/upper" "$REL/download/v2.0.0-rc.1/checksums.txt"
mkdir -p "$REL/latest/download"
grep -v linux_arm64 "$REL/download/v1.2.3/checksums.txt" >"$REL/latest/download/checksums.txt"

passed=0
failed=0

installer() {
  local path="$BIN:$CORE" var
  local vars=()
  for var in "$@"; do
    case "$var" in
      +curl) ln -sf "$CURL" "$BIN/curl" ;;
      +sha256sum) ln -sf "$SHA256SUM" "$BIN/sha256sum" ;;
      +stub-*) cp "$TMP/${var#+}" "$BIN/${var#+stub-}" ;;
      *) vars+=("$var") ;;
    esac
  done
  env -i HOME="$TMP/home" PATH="$path" CALLS_LOG="$LOG" FAKE_RELEASES="$REL" ${vars[@]+"${vars[@]}"} /bin/sh "$ROOT/install.sh"
}

tools_quiet() {
  installer "$@" 2>&1 | grep -Ev '^(curl|tar|gzip|mkdir): '
  return "${PIPESTATUS[0]}"
}

expect() {
  local name="$1" want_code="$2" want="$3" code=0 got
  shift 3
  : >"$LOG"
  rm -f "$BIN/curl" "$BIN/wget" "$BIN/cosign" "$BIN/shasum" "$BIN/sha256sum"
  got="$("$@" 2>&1)" || code=$?
  calls="$(cat "$LOG")"
  if [[ "$code" == "$want_code" && "$got" == "$want" ]]; then
    passed=$((passed + 1))
  else
    failed=$((failed + 1))
    printf 'FAIL %s\n  want (%s): %s\n  got  (%s): %s\n' "$name" "$want_code" "$want" "$code" "$got"
  fi
}

check() {
  local name="$1"
  shift
  if "$@"; then
    passed=$((passed + 1))
  else
    failed=$((failed + 1))
    printf 'FAIL %s\n' "$name"
  fi
}

tmp_root="${TMPDIR:-/tmp}"
tmp_root="${tmp_root%/}"
D="$TMP/install"
not_on_path="install.sh: warning: $D is not on your PATH; add it, for example: export PATH=\"$D:\$PATH\""

expect "the latest release is installed for this platform" 0 "Downloading observebase v1.2.3 for linux/amd64
Installed observebase 1.2.3 to $D/observebase
$not_on_path" installer +curl +sha256sum OBSERVEBASE_RELEASES_URL="$URL/" OBSERVEBASE_INSTALL_DIR="$D"
check "the binary is executable by everyone and nothing is left staged" test "$(stat -c %a "$D/observebase" 2>/dev/null || stat -f %Lp "$D/observebase")/$(find "$D" -name '.observebase.*' | wc -l | tr -d ' ')" = 755/0

expect "a pinned version replaces the installed binary" 0 "Downloading observebase v1.1.0 for linux/amd64
Installed observebase 1.1.0 to $D/observebase
$not_on_path" installer +curl +sha256sum OBSERVEBASE_RELEASES_URL="$URL" OBSERVEBASE_VERSION=v1.1.0 OBSERVEBASE_INSTALL_DIR="$D"
expect "a version is accepted without its v and with a prerelease, and checksums may be upper case with a binary marker" 0 "Downloading observebase v2.0.0-rc.1 for linux/amd64
Installed observebase 2.0.0-rc.1 to $D/observebase
$not_on_path" installer +curl +sha256sum OBSERVEBASE_RELEASES_URL="$URL" OBSERVEBASE_VERSION=2.0.0-rc.1 OBSERVEBASE_INSTALL_DIR="$D"
expect "a directory on the PATH gets no warning" 0 "Downloading observebase v1.2.3 for darwin/arm64
Installed observebase 1.2.3 to $D/observebase" \
  installer +curl +sha256sum FAKE_OS=Darwin FAKE_ARCH=arm64 OBSERVEBASE_RELEASES_URL="$URL" OBSERVEBASE_INSTALL_DIR="$D" PATH="$BIN:$CORE:$D"

for version in latest v1.2 1.2.3.4 v1.2.3+build; do
  expect "$version is not a version" 1 "install.sh: invalid version '$version'; use a release like v0.1.0 or 0.1.0" \
    installer +curl +sha256sum OBSERVEBASE_RELEASES_URL="$URL" OBSERVEBASE_VERSION="$version" OBSERVEBASE_INSTALL_DIR="$D"
done
expect "an unsupported operating system is refused" 1 "install.sh: operating system FreeBSD is not supported by this installer; download a release from $PAGE" \
  installer +curl +sha256sum FAKE_OS=FreeBSD OBSERVEBASE_RELEASES_URL="$URL" OBSERVEBASE_INSTALL_DIR="$D"
expect "an unsupported architecture is refused" 1 "install.sh: architecture i686 is not supported by this installer; download a release from $PAGE" \
  installer +curl +sha256sum FAKE_ARCH=i686 OBSERVEBASE_RELEASES_URL="$URL" OBSERVEBASE_INSTALL_DIR="$D"
expect "aarch64 is arm64, and a latest release without it is reported" 1 "install.sh: cannot find the latest release for linux_arm64 in $PAGE" \
  installer +curl +sha256sum FAKE_ARCH=aarch64 OBSERVEBASE_RELEASES_URL="$URL" OBSERVEBASE_INSTALL_DIR="$D"
expect "amd64 is amd64" 0 "Downloading observebase v1.2.3 for linux/amd64
Installed observebase 1.2.3 to $D/observebase
$not_on_path" installer +curl +sha256sum FAKE_ARCH=amd64 OBSERVEBASE_RELEASES_URL="$URL" OBSERVEBASE_INSTALL_DIR="$D"
expect "a pinned release without this platform is reported" 1 "install.sh: release v1.1.0 has no observebase_1.1.0_darwin_arm64.tar.gz; see $PAGE" \
  installer +curl +sha256sum FAKE_OS=Darwin FAKE_ARCH=arm64 OBSERVEBASE_RELEASES_URL="$URL" OBSERVEBASE_VERSION=1.1.0 OBSERVEBASE_INSTALL_DIR="$D"
expect "a missing release fails the download" 1 "install.sh: download failed: $URL/download/v9.9.9/checksums.txt" \
  tools_quiet +curl +sha256sum OBSERVEBASE_RELEASES_URL="$URL" OBSERVEBASE_VERSION=9.9.9 OBSERVEBASE_INSTALL_DIR="$D"

rm -rf "$D"
expect "a checksum mismatch installs nothing" 1 "Downloading observebase v1.0.0 for linux/amd64
install.sh: checksum mismatch for observebase_1.0.0_linux_amd64.tar.gz (expected $(cut -d' ' -f1 "$REL/download/v1.0.0/checksums.txt"), got $("$SHA256SUM" "$REL/download/v1.0.0/observebase_1.0.0_linux_amd64.tar.gz" | cut -d' ' -f1)); not installing" \
  installer +curl +sha256sum OBSERVEBASE_RELEASES_URL="$URL" OBSERVEBASE_VERSION=1.0.0 OBSERVEBASE_INSTALL_DIR="$D"
check "a checksum mismatch leaves no install directory" test ! -e "$D"
expect "an archive without observebase installs nothing" 1 "Downloading observebase v0.9.0 for linux/amd64
install.sh: observebase_0.9.0_linux_amd64.tar.gz does not contain observebase" \
  tools_quiet +curl +sha256sum OBSERVEBASE_RELEASES_URL="$URL" OBSERVEBASE_VERSION=0.9.0 OBSERVEBASE_INSTALL_DIR="$D"
printf 'x' >"$TMP/a-file"
expect "an install directory that cannot be created is reported" 1 "Downloading observebase v1.2.3 for linux/amd64
install.sh: cannot create $TMP/a-file/bin; set OBSERVEBASE_INSTALL_DIR to a writable directory" \
  tools_quiet +curl +sha256sum OBSERVEBASE_RELEASES_URL="$URL" OBSERVEBASE_INSTALL_DIR="$TMP/a-file/bin"

for url in http://releases.test ftp://releases.test releases.test; do
  expect "$url is not an https address" 1 "install.sh: OBSERVEBASE_RELEASES_URL must be an https:// address; got '$url'" \
    installer +curl +sha256sum OBSERVEBASE_RELEASES_URL="$url" OBSERVEBASE_INSTALL_DIR="$D"
done

installed="Downloading observebase v1.2.3 for linux/amd64
Installed observebase 1.2.3 to $D/observebase
$not_on_path"
expect "an https release is fetched with curl limited to https over TLS 1.2 with retries" 0 "$installed" \
  installer +stub-curl +sha256sum OBSERVEBASE_RELEASES_URL=https://releases.test OBSERVEBASE_INSTALL_DIR="$D"
check "curl is limited to https over TLS 1.2 with retries" \
  test "$(sed -E 's/ -o [^ ]+ / -o OUT /' <<<"$calls")" = "curl --proto =https --tlsv1.2 -fsSL --retry 3 -o OUT https://releases.test/latest/download/checksums.txt
curl --proto =https --tlsv1.2 -fsSL --retry 3 -o OUT https://releases.test/download/v1.2.3/observebase_1.2.3_linux_amd64.tar.gz"

expect "GNU wget is used without curl and limited to https over TLS 1.2" 0 "$installed" \
  installer +stub-wget +sha256sum OBSERVEBASE_RELEASES_URL=https://releases.test OBSERVEBASE_INSTALL_DIR="$D"
check "GNU wget is limited to https over TLS 1.2" \
  test "$(grep -v -- --version <<<"$calls" | sed -E 's/ -O [^ ]+ / -O OUT /')" = "wget --https-only --secure-protocol=TLSv1_2 -q -O OUT https://releases.test/latest/download/checksums.txt
wget --https-only --secure-protocol=TLSv1_2 -q -O OUT https://releases.test/download/v1.2.3/observebase_1.2.3_linux_amd64.tar.gz"
expect "another wget is used with its plain options" 0 "$installed" \
  installer +stub-wget +sha256sum FAKE_WGET_VERSION='BusyBox v1.36.1' OBSERVEBASE_RELEASES_URL=https://releases.test OBSERVEBASE_INSTALL_DIR="$D"
check "another wget gets only quiet and output" \
  test "$(grep -v -- --version <<<"$calls" | sed -E 's/ -O [^ ]+ / -O OUT /' | head -n 1)" = "wget -q -O OUT https://releases.test/latest/download/checksums.txt"
expect "a file:// release needs curl" 1 "install.sh: OBSERVEBASE_RELEASES_URL with file:// needs curl" \
  installer +stub-wget +sha256sum OBSERVEBASE_RELEASES_URL="$URL" OBSERVEBASE_INSTALL_DIR="$D"
expect "an installer without curl or wget stops" 1 "install.sh: curl or wget is required" \
  installer +sha256sum OBSERVEBASE_RELEASES_URL="$URL" OBSERVEBASE_INSTALL_DIR="$D"

expect "shasum is used without sha256sum" 0 "$installed" \
  installer +curl +stub-shasum OBSERVEBASE_RELEASES_URL="$URL" OBSERVEBASE_INSTALL_DIR="$D"
check "shasum is asked for SHA-256" test "$(cut -d' ' -f1-3 <<<"$calls")" = "shasum -a 256"
expect "an installer without a SHA-256 tool stops before installing" 1 "Downloading observebase v1.2.3 for linux/amd64
install.sh: sha256sum or shasum is required to verify the download" \
  tools_quiet +curl OBSERVEBASE_RELEASES_URL="$URL" OBSERVEBASE_INSTALL_DIR="$TMP/no-sha"
check "an installer without a SHA-256 tool installs nothing" test ! -e "$TMP/no-sha"

expect "cosign verifies the checksums against the release workflow when it is installed" 0 "$installed" \
  installer +curl +sha256sum +stub-cosign OBSERVEBASE_RELEASES_URL="$URL" OBSERVEBASE_INSTALL_DIR="$D"
check "cosign checks the bundle, the workflow identity of the tag and the issuer" \
  test "$(sed -E "s#${tmp_root}/[^ ]*/#TMP/#g" <<<"$calls")" = "cosign verify-blob --bundle TMP/checksums.txt.sigstore.json --certificate-identity https://github.com/observebase/observebase/.github/workflows/release.yml@refs/tags/v1.2.3 --certificate-oidc-issuer https://token.actions.githubusercontent.com TMP/checksums.txt"
expect "a signature cosign cannot verify stops the install" 1 "install.sh: cosign could not verify the signature of checksums.txt for v1.2.3; not installing" \
  installer +curl +sha256sum +stub-cosign FAKE_COSIGN_EXIT=1 OBSERVEBASE_RELEASES_URL="$URL" OBSERVEBASE_INSTALL_DIR="$TMP/unsigned"
check "an unverified release installs nothing" test ! -e "$TMP/unsigned"
expect "a release without a signature bundle installs with a warning" 0 "install.sh: warning: release v1.1.0 has no checksums.txt.sigstore.json; skipping the cosign check
Downloading observebase v1.1.0 for linux/amd64
Installed observebase 1.1.0 to $D/observebase
$not_on_path" tools_quiet +curl +sha256sum +stub-cosign OBSERVEBASE_RELEASES_URL="$URL" OBSERVEBASE_VERSION=1.1.0 OBSERVEBASE_INSTALL_DIR="$D"
check "cosign is not run without a bundle" test -z "$calls"

printf 'install-test.sh: %d passed, %d failed\n' "$passed" "$failed"
((failed == 0))
