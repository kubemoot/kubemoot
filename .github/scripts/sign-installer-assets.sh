#!/usr/bin/env bash
# Make the installer assets of a release in a scratch directory and sign their checksums.txt with cosign,
# keyless, the way kmoot's release signs its own: the short-lived certificate Sigstore issues for the
# workflow's GitHub OIDC identity, no key stored anywhere. checksums.txt.sigstore.json holds the signature,
# the certificate and the transparency log entry. This runs in its own job, the only one of the release
# that holds id-token: write; the release job adds the result with attach-installer-signature.sh.
# kubectl kmoot install verifies the signature itself against the Publish Release workflow on refs/heads/main.
#
# Usage: sign-installer-assets.sh OUT_DIR SOURCE_DIR TAG
#   OUT_DIR      where installer/installer-manifests.tar.gz, checksums.txt and the bundle are written
#   SOURCE_DIR   the checkout of the release's source (the directory that holds quickstart/)
set -euo pipefail

usage="usage: sign-installer-assets.sh OUT_DIR SOURCE_DIR TAG"
out="${1:?${usage}}"
source_dir="${2:?${usage}}"
tag="${3:?${usage}}"

die() { echo "ERROR: $*" >&2; exit 1; }

here="$(cd "$(dirname "$0")" && pwd)"
command -v cosign >/dev/null || die "cosign is not installed"
mkdir -p "$out"
bash "${here}/write-installer-assets.sh" "$out" "$source_dir" "$tag" >/dev/null
sums="${out}/installer/checksums.txt"
cosign sign-blob --yes --bundle "${sums}.sigstore.json" "$sums" >/dev/null
[ -s "${sums}.sigstore.json" ] || die "cosign wrote no bundle"
echo "signed ${sums##*/} for ${tag}"
