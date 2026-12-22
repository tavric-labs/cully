#!/bin/sh
# Verify the signed manifest before trusting any checksum in it.
set -eu
[ "$#" -eq 2 ] || { echo 'usage: verify-release.sh vVERSION /path/to/downloads' >&2; exit 2; }
tag="$1"
case "$tag" in v[0-9]*.[0-9]*.[0-9]*) ;; *) echo 'Expected an explicit release tag' >&2; exit 2;; esac
command -v cosign >/dev/null 2>&1 || { echo 'Install Cosign before verifying a release' >&2; exit 1; }
cd "$2"
cosign verify-blob checksums.txt --bundle checksums.txt.sigstore.json \
  --certificate-identity "https://github.com/tavric-labs/cully/.github/workflows/release.yml@refs/tags/$tag" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
# Verify every downloaded asset and require an exact manifest entry for it.
found=false
for asset in cully_*.tar.gz *.zip; do
  [ -f "$asset" ] || continue
  found=true
  expected=$(awk -v name="$asset" '$2 == name {print $1}' checksums.txt)
  [ -n "$expected" ] || { echo "No checksum for $asset" >&2; exit 1; }
  if command -v sha256sum >/dev/null 2>&1; then actual=$(sha256sum "$asset"); else actual=$(shasum -a 256 "$asset"); fi
  [ "${actual%% *}" = "$expected" ] || { echo "Checksum mismatch: $asset" >&2; exit 1; }
done
[ "$found" = true ] || { echo 'No release assets to verify' >&2; exit 1; }
