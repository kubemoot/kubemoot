#!/usr/bin/env bash
# Tests for check-multiarch.sh with a fake crane and a fixture of rendered manifests: an
# index with both platforms, amd64 only, a single manifest, an unreadable image, a placeholder
# tag, the registry rewrite, and the exceptions file (a reason, a quickstart component, a stale
# line).
# Usage: bash .github/scripts/test-check-multiarch.sh   (exit 0 = all passed)
set -euo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
failures=0
check() {
  if [ "$2" = "$3" ]; then echo "ok   $1"; else echo "FAIL $1: want [$2] got [$3]"; failures=$((failures + 1)); fi
}
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

# The rendered fixture: two Kubemoot images at the placeholder tag, a third-party image by
# tag and by digest, and an init container.
cat > "${work}/chart.yaml" <<'YAML'
apiVersion: apps/v1
kind: Deployment
metadata: {name: operator}
spec:
  template:
    spec:
      initContainers:
        - {name: init, image: "docker.io/library/busybox:1.37"}
      containers:
        - {name: manager, image: "ghcr.io/kubemoot/kubemoot-operator:0.0.0"}
---
apiVersion: v1
kind: ConfigMap
metadata: {name: not-a-workload}
data: {image: "ghcr.io/kubemoot/ignored:1"}
---
apiVersion: v1
kind: Secret
metadata: {name: nameless}
stringData: {image: "ghcr.io/kubemoot/ignored:2"}
---
apiVersion: apps/v1
kind: StatefulSet
metadata: {name: nats}
spec:
  template:
    spec:
      containers:
        - {name: nats, image: "docker.io/library/nats:2.12@sha256:aaaa"}
        - {name: tools, image: "ghcr.io/kubemoot/harness-goose:0.0.0"}
YAML

# The fake crane: `manifest REF` prints the file named for the reference in $FAKE_MANIFESTS,
# or fails; every call logs its arguments.
mkdir -p "${work}/m"
cat > "${work}/crane" <<FAKE
#!/usr/bin/env bash
echo "\$*" >> "${work}/crane.calls"
[ "\$1" = manifest ] || exit 2
f="${work}/m/\$(printf '%s' "\${@: -1}" | tr '/:@' '___')"
[ -f "\$f" ] || exit 1
cat "\$f"
FAKE
chmod +x "${work}/crane"
put() { printf '%s' "$2" | tr -d '\n' > "${work}/m/$(printf '%s' "$1" | tr '/:@' '___')"; }
both='{"manifests":[{"platform":{"os":"linux","architecture":"amd64"}},{"platform":{"os":"linux","architecture":"arm64"}},{"platform":{"os":"unknown","architecture":"unknown"}}]}'
amd='{"manifests":[{"platform":{"os":"linux","architecture":"amd64"}}]}'
single='{"schemaVersion":2,"config":{},"layers":[]}'
put docker.io/library/busybox:1.37 "$both"
put "docker.io/library/nats:2.12@sha256:aaaa" "$both"
put reg.example/kubemoot/kubemoot-operator:abc "$both"
put reg.example/kubemoot/harness-goose:abc "$both"

printf '# none\n' > "${work}/none.exceptions"
run() { CRANE="${work}/crane" CHECK_EXCEPTIONS="${EXC:-${work}/none.exceptions}" bash "${here}/check-multiarch.sh" "$@" 2>&1; }
rc() { "$@" >/dev/null 2>&1 && echo 0 || echo $?; }

export MULTIARCH_TAG=abc MULTIARCH_REWRITE=ghcr.io/kubemoot=reg.example/kubemoot
out="$(run "${work}/chart.yaml" || true)"
check "every image multi-arch passes" 0 "$(rc run "${work}/chart.yaml")"
check "four images are checked, the ConfigMap field is not" 4 "$(grep -c '^ok ' <<<"$out")"
check "the placeholder tag is read as MULTIARCH_TAG" 1 "$(grep "reg.example/kubemoot/kubemoot-operator:abc" "${work}/crane.calls" | sort -u | wc -l | tr -d ' ')"
check "the placeholder tag is never read from the registry" 0 "$(grep -c ':0.0.0' "${work}/crane.calls" || true)"
check "a third-party image by digest is read as pinned" 1 "$(grep "nats:2.12@sha256:aaaa" "${work}/crane.calls" | sort -u | wc -l | tr -d ' ')"
check "a stdin chart is read" 0 "$(rc bash -c "CRANE='${work}/crane' CHECK_EXCEPTIONS='${work}/none.exceptions' bash '${here}/check-multiarch.sh' - < '${work}/chart.yaml'")"

# An index with only amd64.
put reg.example/kubemoot/harness-goose:abc "$amd"
out="$(run "${work}/chart.yaml" || true)"
check "an amd64-only index fails" 1 "$(rc run "${work}/chart.yaml")"
check "the finding names the missing platform" 1 "$(grep -c "harness-goose.*missing linux/arm64" <<<"$out")"
# A single-platform manifest.
put reg.example/kubemoot/harness-goose:abc "$single"
out="$(run "${work}/chart.yaml" || true)"
check "a single manifest fails" 1 "$(rc run "${work}/chart.yaml")"
check "the finding says it is not an index" 1 "$(grep -c "single-platform manifest, not an index" <<<"$out")"
# An unreadable image.
rm "${work}/m/reg.example_kubemoot_harness-goose_abc"
out="$(run "${work}/chart.yaml" || true)"
check "an unreadable image fails" 1 "$(rc run "${work}/chart.yaml")"
check "the finding says it cannot be read" 1 "$(grep -c "cannot read reg.example/kubemoot/harness-goose:abc" <<<"$out")"

# Exceptions: a listed non-quickstart image that fails passes with its reason shown.
printf 'harness-goose|the goose build is impossible on arm64\n' > "${work}/ok.exceptions"
check "an excepted image passes" 0 "$(EXC="${work}/ok.exceptions" rc run "${work}/chart.yaml")"
check "the exception is reported" 1 "$(EXC="${work}/ok.exceptions" run "${work}/chart.yaml" | grep -c '^excepted .*harness-goose')"
# A quickstart component can never be listed.
printf 'kubemoot-operator|no reason is enough\n' > "${work}/qs.exceptions"
check "a quickstart component in the file is refused" 64 "$(EXC="${work}/qs.exceptions" rc run "${work}/chart.yaml")"
for name in kubemoot-operator agent-runtime discussion-gateway placement-service crew-liaison dashboard mcp-gateway mcp-bridge moot-store query-service-go indexer test-runner; do
  printf '%s|r\n' "$name" > "${work}/each.exceptions"
  [ "$(EXC="${work}/each.exceptions" rc run "${work}/chart.yaml")" = 64 ] || { echo "FAIL ${name} was accepted as an exception"; failures=$((failures + 1)); }
done
printf 'harness-goose|\n' > "${work}/noreason.exceptions"
check "an exception with no reason is refused" 64 "$(EXC="${work}/noreason.exceptions" rc run "${work}/chart.yaml")"
printf 'harness-goose\n' > "${work}/nopipe.exceptions"
check "an exception with no separator is refused" 64 "$(EXC="${work}/nopipe.exceptions" rc run "${work}/chart.yaml")"
printf 'harness-goose|kept after a fix\n' > "${work}/stale.exceptions"
put reg.example/kubemoot/harness-goose:abc "$both"
check "an exception for an image that is multi-arch after all fails" 1 "$(EXC="${work}/stale.exceptions" rc run "${work}/chart.yaml")"
check "the finding says the exception is stale" 1 "$(EXC="${work}/stale.exceptions" run "${work}/chart.yaml" | grep -c '^stale exception, .*lists both platforms now')"
printf 'nothing-here|stale\n' > "${work}/stale2.exceptions"
check "an exception that matches no image fails" 1 "$(EXC="${work}/stale2.exceptions" rc run "${work}/chart.yaml")"
check "the stale line is named" 1 "$(EXC="${work}/stale2.exceptions" run "${work}/chart.yaml" | grep -c '^stale exception.*nothing-here')"
check "a missing exceptions file is an error" 64 "$(EXC="${work}/missing" rc run "${work}/chart.yaml")"

# A placeholder tag with no MULTIARCH_TAG.
out="$(env -u MULTIARCH_TAG CRANE="${work}/crane" CHECK_EXCEPTIONS="${work}/none.exceptions" bash "${here}/check-multiarch.sh" "${work}/chart.yaml" 2>&1 || true)"
check "a placeholder tag with no MULTIARCH_TAG fails" 2 "$(grep -c 'placeholder tag and MULTIARCH_TAG is not set' <<<"$out")"

# Inputs that are not a chart: an empty render must not read as clean.
printf 'kind: ConfigMap\nmetadata: {name: x}\n' > "${work}/empty.yaml"
check "manifests with no image are an error" 64 "$(rc run "${work}/empty.yaml")"
check "a missing manifest file is an error" 64 "$(rc run "${work}/nowhere.yaml")"
check "the shipped exceptions file lists no quickstart component" 0 \
  "$(grep -vE '^(#|$)' "${here}/check-multiarch.exceptions" | grep -cE "^($(sed -n 's/^QUICKSTART_COMPONENTS="\(.*\)"$/\1/p' "${here}/quickstart-images.sh"))\|" || true)"

[ "$failures" -eq 0 ] || { echo "${failures} failed"; exit 1; }
echo "all check-multiarch tests passed"
