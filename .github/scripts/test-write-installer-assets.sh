#!/usr/bin/env bash
# Tests for write-installer-assets.sh and sign-installer-assets.sh (cosign is a fake on the PATH).
# Usage: bash .github/scripts/test-write-installer-assets.sh (exit 0 = all passed)
set -euo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
repo="${here}/../.."
failures=0
check() {
  if [ "$2" = "$3" ]; then echo "ok   $1"; else echo "FAIL $1: want [$2] got [$3]"; failures=$((failures + 1)); fi
}

root="$(mktemp -d)"
trap 'rm -rf "$root"' EXIT
tag="operator-chart-v1.2.3"
mkdir -p "${root}/files/schemas"
printf '{}' > "${root}/files/schemas/crew_v1alpha1.json"
printf '%s\t%s\n' "$tag" "schemas/crew_v1alpha1.json" > "${root}/files/assets.tsv"

status=0
bash "${here}/write-installer-assets.sh" "${root}/files" "$repo" "$tag" > "${root}/out.log" 2>&1 || status=$?
check "writes the assets" 0 "$status"
tarball="${root}/files/installer/installer-manifests.tar.gz"
listing="$(tar -tzf "$tarball" | sort | tr '\n' ' ')"
check "the tarball holds the manifests at the paths kmoot reads" \
  "crew/agents.yaml crew/crew.yaml crew/moot.yaml crew/promptmodules.yaml models.yaml nats-chart/Chart.yaml nats-values.yaml ollama.yaml operator-values.yaml " "$listing"
check "the tarball holds no shell script" 0 "$(tar -tzf "$tarball" | grep -c '\.sh$' || true)"
status=0
(cd "${root}/files/installer" && sha256sum -c checksums.txt >/dev/null 2>&1) || status=$?
check "checksums.txt matches the tarball" 0 "$status"
check "lists the tarball" 1 "$(grep -c "installer/installer-manifests.tar.gz$" "${root}/files/assets.tsv")"
check "lists the checksums" 1 "$(grep -c "installer/checksums.txt$" "${root}/files/assets.tsv")"
check "keeps the schema asset" 1 "$(grep -c "schemas/crew_v1alpha1.json$" "${root}/files/assets.tsv")"

first="$(sha256sum "$tarball" | cut -d' ' -f1)"
bash "${here}/write-installer-assets.sh" "${root}/files" "$repo" "$tag" > /dev/null 2>&1
check "the tarball is reproducible" "$first" "$(sha256sum "$tarball" | cut -d' ' -f1)"
check "a second run lists each file once" 2 "$(grep -c 'installer/' "${root}/files/assets.tsv")"

# A source without the manifests stops the run.
mkdir -p "${root}/empty"
status=0
bash "${here}/write-installer-assets.sh" "${root}/files2" "${root}/empty" "$tag" > /dev/null 2>&1 || status=$?
check "missing manifests fail" 1 "$status"

# Signing happens in its own job: the fake cosign writes the bundle it is asked for.
mkdir -p "${root}/bin"
cat > "${root}/bin/cosign" <<'FAKE'
#!/usr/bin/env bash
bundle=""
while [ $# -gt 0 ]; do case "$1" in --bundle) bundle="$2"; shift ;; esac; shift; done
echo '{"mediaType":"application/vnd.dev.sigstore.bundle.v0.3+json"}' > "$bundle"
FAKE
chmod +x "${root}/bin/cosign"
status=0
PATH="${root}/bin:$PATH" bash "${here}/sign-installer-assets.sh" "${root}/signed" "$repo" "$tag" > /dev/null 2>&1 || status=$?
check "signs checksums.txt" 0 "$status"
check "the signing job's checksums.txt is the release job's" 0 "$(cmp -s "${root}/signed/installer/checksums.txt" "${root}/files/installer/checksums.txt"; echo $?)"
status=0
bash "${here}/attach-installer-signature.sh" "${root}/files" "${root}/signed" "$tag" > /dev/null 2>&1 || status=$?
check "attaches the signature" 0 "$status"
check "lists the signature" 1 "$(grep -c "installer/checksums.txt.sigstore.json$" "${root}/files/assets.tsv")"
check "the bundle is in the release files" 1 "$([ -s "${root}/files/installer/checksums.txt.sigstore.json" ] && echo 1 || echo 0)"
bash "${here}/attach-installer-signature.sh" "${root}/files" "${root}/signed" "$tag" > /dev/null 2>&1
check "a second attach lists it once" 1 "$(grep -c "checksums.txt.sigstore.json$" "${root}/files/assets.tsv")"

# A signature over other checksums does not attach.
mkdir -p "${root}/other/installer"
echo "0000  installer-manifests.tar.gz" > "${root}/other/installer/checksums.txt"
cp "${root}/signed/installer/checksums.txt.sigstore.json" "${root}/other/installer/"
status=0
bash "${here}/attach-installer-signature.sh" "${root}/files" "${root}/other" "$tag" > /dev/null 2>&1 || status=$?
check "a signature over different checksums is refused" 1 "$status"
status=0
bash "${here}/attach-installer-signature.sh" "${root}/files" "${root}/none" "$tag" > /dev/null 2>&1 || status=$?
check "no signing output is refused" 1 "$status"
status=0
PATH="/usr/bin:/bin" bash -c 'command -v cosign >/dev/null && exit 9; bash "$0" "$1" "$2" "$3"' "${here}/sign-installer-assets.sh" "${root}/s2" "$repo" "$tag" > /dev/null 2>&1 || status=$?
check "no cosign fails" 1 "$status"

[ "$failures" -eq 0 ] || { echo "$failures failed"; exit 1; }
echo "all passed"
