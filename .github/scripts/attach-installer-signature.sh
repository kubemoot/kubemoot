#!/usr/bin/env bash
# Add the signature of checksums.txt, made by the signing job, to the release files. The checksums.txt the
# release job wrote must be byte-identical to the one that was signed, or the signature does not vouch for
# the tarball the release carries and the run stops.
#
# Usage: attach-installer-signature.sh RELEASE_FILES SIGNED_DIR TAG
#   SIGNED_DIR   the signing job's output (its installer/ holds checksums.txt and the bundle)
set -euo pipefail

usage="usage: attach-installer-signature.sh RELEASE_FILES SIGNED_DIR TAG"
files="${1:?${usage}}"
signed="${2:?${usage}}"
tag="${3:?${usage}}"

die() { echo "ERROR: $*" >&2; exit 1; }

sums="${files}/installer/checksums.txt"
[ -s "$sums" ] || die "${sums} not found: run write-installer-assets.sh first"
bundle="${signed}/installer/checksums.txt.sigstore.json"
[ -s "$bundle" ] || die "${bundle} not found: the signing job did not run"
cmp -s "$sums" "${signed}/installer/checksums.txt" || die "the signed checksums.txt differs from this release's"
cp "$bundle" "${sums}.sigstore.json"
if ! grep -q $'\tinstaller/checksums.txt.sigstore.json$' "${files}/assets.tsv"; then
  printf '%s\t%s\n' "$tag" "installer/checksums.txt.sigstore.json" >> "${files}/assets.tsv"
fi
echo "signature attached for ${tag}"
