#!/usr/bin/env bash
# Tests for quickstart.sh's release-match guard: it runs the install when the quickstart
# files match the release tag, and refuses with a clear message when they differ or when
# no release tag is reachable. The real script runs in a throwaway git repository with
# stub kubectl and helm, so nothing touches a cluster.
# Usage: bash quickstart/quickstart-guard.test.sh   (exit 0 = all passed)
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
failures=0

# Fakes (test-fakes.sh): the cluster has one healthy context, "guard", and a `kubectl get nodes`,
# the first step after the target is chosen, stops the script with STUB-PAST-TARGET.
# shellcheck source-path=SCRIPTDIR source=test-fakes.sh
source "$here/test-fakes.sh"
make_fakes "$work"
export FAKE="$work/fake" KUBEMOOT_QUICKSTART_STATE_DIR="$work/state"
echo guard >"$FAKE/contexts"; echo guard >"$FAKE/current"; echo true >"$FAKE/storage"
: >"$FAKE/unreachable"

# A repository holding a copy of the real quickstart directory.
repo="$work/repo"
mkdir -p "$repo"
cp -r "$here" "$repo/quickstart"
git -C "$repo" init -q
git -C "$repo" config user.name test
git -C "$repo" config user.email test@example.invalid
git -C "$repo" config commit.gpgsign false
git -C "$repo" config tag.gpgsign false
git -C "$repo" add -A
git -C "$repo" commit -q -m one

# run [ENV=VALUE...]: the script's exit code and combined output.
run() {
  env PATH="$work/bin:$PATH" QUICKSTART_CONTEXT=guard "$@" bash "$repo/quickstart/quickstart.sh" 2>&1 && echo "rc=0" || echo "rc=$?"
}
check() { # name, expected substring, output
  if grep -qF -- "$2" <<<"$3"; then echo "ok   $1"; else
    echo "FAIL $1: want [$2] in:"; echo "$3"; failures=$((failures + 1)); fi
}
refuse() { # name, expected substring, output
  check "$1" "rc=2" "$3"
  check "$1 (message)" "$2" "$3"
  if grep -qF STUB- <<<"$3"; then echo "FAIL $1: ran past the guard"; failures=$((failures + 1)); fi
}

# No release tag reachable.
out="$(run KUBEMOOT_UNUSED=1)"
refuse "no reachable release tag" "no release tag" "$out"
check "no reachable release tag (explains the stop)" "cannot choose the chart version" "$out"

# At a release: runs, and uses the tag's version.
git -C "$repo" tag operator-chart-v1.2.3
out="$(run KUBEMOOT_UNUSED=1)"
check "files match the release: the script proceeds" "STUB-PAST-TARGET" "$out"
check "files match the release: the tag's version is announced" "chart version 1.2.3" "$out"

# An explicit version skips the guard.
out="$(run KUBEMOOT_CHART_VERSION=9.9.9)"
check "an explicit version skips the guard" "STUB-PAST-TARGET" "$out"

# A local chart path skips the guard.
out="$(run KUBEMOOT_CHART="$repo/quickstart")"
check "a local chart path skips the guard" "STUB-" "$out"

# Quickstart files changed after the release: refused with the reason.
echo "# changed" >>"$repo/quickstart/operator-values.yaml"
out="$(run KUBEMOOT_UNUSED=1)"
refuse "files differ from the release" "differ from the latest release (operator-chart-v1.2.3)" "$out"
out="$(run KUBEMOOT_CHART_VERSION=9.9.9)"
check "an explicit version still overrides a mismatch" "STUB-PAST-TARGET" "$out"

# The quickstart's images are pinned by version tag and sha256 digest (OpenSSF Pinned-Dependencies);
# a floating or tag-only image fails here.
seen=0
while IFS= read -r img; do
  seen=$((seen + 1))
  if [[ "$img" =~ ^[a-z0-9./-]+:[0-9]+\.[0-9]+\.[0-9]+@sha256:[0-9a-f]{64}$ ]]; then echo "ok   pinned image $img"
  else echo "FAIL ollama.yaml image is not pinned by tag and digest: $img"; failures=$((failures + 1)); fi
done < <(sed -nE 's/^[[:space:]]*image:[[:space:]]*//p' "$here/ollama.yaml")
if [ "$seen" -ge 1 ]; then echo "ok   ollama.yaml names an image"; else echo "FAIL ollama.yaml names no image"; failures=$((failures + 1)); fi

# The CPU Ollama keeps its models on a PersistentVolumeClaim, so a restart does not download them
# again: the claim exists, the Deployment mounts it where Ollama keeps models (/root/.ollama), and
# the strategy is Recreate (a ReadWriteOnce volume cannot be held by two pods in a rolling update).
oll="$here/ollama.yaml"
guard_ok() { if [ "$2" = ok ]; then echo "ok   $1"; else echo "FAIL $1"; failures=$((failures + 1)); fi; }
pvc="$(yq -N 'select(.kind == "PersistentVolumeClaim" and .metadata.name == "ollama-models" and .metadata.namespace == "ollama") | .spec.accessModes[0]' "$oll")"
guard_ok "ollama.yaml has the ollama-models claim, ReadWriteOnce" "$([ "$pvc" = ReadWriteOnce ] && echo ok)"
guard_ok "the claim names no storageClassName (the cluster default)" "$([ "$(yq -N 'select(.kind == "PersistentVolumeClaim") | .spec | has("storageClassName")' "$oll")" = false ] && echo ok)"
guard_ok "the claim requests 10Gi" "$([ "$(yq -N 'select(.kind == "PersistentVolumeClaim") | .spec.resources.requests.storage' "$oll")" = 10Gi ] && echo ok)"
vol="$(yq -N 'select(.kind == "Deployment") | .spec.template.spec.volumes[] | select(.persistentVolumeClaim.claimName == "ollama-models") | .name' "$oll")"
mnt="$(yq -N "select(.kind == \"Deployment\") | .spec.template.spec.containers[0].volumeMounts[] | select(.name == \"${vol:-none}\") | .mountPath" "$oll")"
guard_ok "the Deployment mounts the claim at /root/.ollama" "$([ "$mnt" = /root/.ollama ] && echo ok)"
guard_ok "the Deployment strategy is Recreate" "$([ "$(yq -N 'select(.kind == "Deployment") | .spec.strategy.type' "$oll")" = Recreate ] && echo ok)"
guard_ok "no emptyDir holds the models" "$([ -z "$(yq -N "select(.kind == \"Deployment\") | .spec.template.spec.volumes[] | select(.name == \"${vol:-none}\" and has(\"emptyDir\"))" "$oll")" ] && echo ok)"

# The README's download table repeats the sizes models.yaml holds (one source: models.yaml).
for size in $(sed -nE 's/^[[:space:]]*(- )?sizeGB:[[:space:]]*([0-9.]+).*/\2/p' <(sed -n '/^downloads:/,/^models:/p' "$here/models.yaml")) \
  "$(grep -A3 'ollama: granite4.1:3b' "$here/models.yaml" | sed -nE 's/^[[:space:]]*sizeGB:[[:space:]]*([0-9.]+).*/\1/p')"; do
  if sed -n '/^## What it downloads/,/^## Troubleshooting/p' "$here/README.md" | grep -qF -- "| $size GB"; then echo "ok   README download table has $size GB"
  else echo "FAIL README download table lacks $size GB from models.yaml"; failures=$((failures + 1)); fi
done

[ "$failures" -eq 0 ] || { echo "$failures failed"; exit 1; }
echo "all passed"
