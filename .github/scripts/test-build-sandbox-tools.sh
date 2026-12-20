#!/usr/bin/env bash
# Tests for build-sandbox-tools.sh against a fake go-build-static.sh.
# Usage: bash .github/scripts/test-build-sandbox-tools.sh   (exit 0 = all passed)
set -euo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
failures=0
check() {
  if [ "$2" = "$3" ]; then echo "ok   $1"; else echo "FAIL $1: want [$2] got [$3]"; failures=$((failures + 1)); fi
}
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

cat > "${work}/build" <<FAKE
#!/usr/bin/env bash
printf '%s %s\n' "\$PWD" "\$*" >> "${work}/build.calls"
echo binary > "\$3"
FAKE
chmod +x "${work}/build"

GO_BUILD_STATIC="${work}/build" bash "${here}/build-sandbox-tools.sh" "${work}/dest" >/dev/null
check "the three tools are built" "ht jq kubectl" "$(find "${work}/dest" -type f -printf "%f\n" | sort | paste -sd" ")"
check "each tool is executable" 3 "$(find "${work}/dest" -perm -u+x -type f | wc -l | tr -d ' ')"
check "the builds run in the tools module" "tools" "$(awk '{print $1}' "${work}/build.calls" | xargs -n1 basename | sort -u)"
check "the default is amd64" 3 "$(grep -c -- '--goarch amd64' "${work}/build.calls")"
check "kubectl is the local main package" 1 "$(grep -c -- 'kubectl ./kubectl$' "${work}/build.calls")"
check "jq is gojq" 1 "$(grep -c -- 'jq github.com/itchyny/gojq/cmd/gojq$' "${work}/build.calls")"
GO_BUILD_STATIC="${work}/build" bash "${here}/build-sandbox-tools.sh" --goarch host "${work}/dest2" >/dev/null
check "--goarch is passed on" 3 "$(grep -c -- '--goarch host' "${work}/build.calls")"
check "no destination fails" 2 "$( (bash "${here}/build-sandbox-tools.sh" >/dev/null 2>&1) && echo 0 || echo $?)"
check "a failing build fails" 1 "$(GO_BUILD_STATIC=false bash "${here}/build-sandbox-tools.sh" "${work}/dest3" >/dev/null 2>&1 && echo 0 || echo 1)"

[ "$failures" -eq 0 ] || { echo "${failures} failed"; exit 1; }
echo "all build-sandbox-tools tests passed"
