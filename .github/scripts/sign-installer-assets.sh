#!/usr/bin/env bash
# Sign checksums.txt of the installer assets with cosign, keyless, the way kmctl's release signs
# its own: the short-lived certificate Sigstore issues for the workflow's GitHub OIDC identity,
# no key stored anywhere. checksums.txt.sigstore.json holds the signature, the certificate and
# the transparency log entry; kmctl install verifies it when cosign is on the PATH.
#
# Usage: sign-installer-assets.sh RELEASE_FILES TAG   (run after write-installer-assets.sh)
set -euo pipefail

usage="usage: sign-installer-assets.sh RELEASE_FILES TAG"
files="${1:?${usage}}"
tag="${2:?${usage}}"

die() { echo "ERROR: $*" >&2; exit 1; }

sums="${files}/installer/checksums.txt"
[ -s "$sums" ] || die "${sums} not found: run write-installer-assets.sh first"
command -v cosign >/dev/null || die "cosign is not installed"
cosign sign-blob --yes --bundle "${sums}.sigstore.json" "$sums" >/dev/null
[ -s "${sums}.sigstore.json" ] || die "cosign wrote no bundle"
if ! grep -q $'\tinstaller/checksums.txt.sigstore.json$' "${files}/assets.tsv"; then
  printf '%s\t%s\n' "$tag" "installer/checksums.txt.sigstore.json" >> "${files}/assets.tsv"
fi
echo "signed ${sums##*/} for ${tag}"
