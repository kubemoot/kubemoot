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

# A fixture curl archive and a fetcher that serves it, so no test touches the network.
mkdir "${work}/fixture"
printf '#!/bin/sh\necho fixture curl\n' > "${work}/fixture/curl"
tar -cJf "${work}/curl.tar.xz" -C "${work}/fixture" curl
good="$(sha256sum "${work}/curl.tar.xz" | awk '{print $1}')"
cat > "${work}/fetch" <<FETCH
#!/usr/bin/env bash
cp "${work}/curl.tar.xz" "\$2"
FETCH
chmod +x "${work}/fetch"
export CURL_FETCH="${work}/fetch"
printf 'amd64 https://example.invalid/curl.tar.xz %s\narm64 https://example.invalid/curl.tar.xz %s\n' "$good" "$good" > "${work}/good.pin"
printf 'amd64 https://example.invalid/curl.tar.xz %s\n' "$(printf 'x%.0s' {1..64} | tr x 0)" > "${work}/bad.pin"
printf 'arm64 https://example.invalid/curl.tar.xz %s\n' "$good" > "${work}/missing.pin"
export CURL_PIN_FILE="${work}/good.pin"

GO_BUILD_STATIC="${work}/build" bash "${here}/build-sandbox-tools.sh" "${work}/dest" >/dev/null
check "the tools and curl are built" "curl ht jq kubectl" "$(find "${work}/dest" -type f -printf "%f\n" | sort | paste -sd" ")"
check "each tool is executable" 4 "$(find "${work}/dest" -perm -u+x -type f | wc -l | tr -d ' ')"
check "the builds run in the tools module" "tools" "$(awk '{print $1}' "${work}/build.calls" | xargs -n1 basename | sort -u)"
check "the default is amd64" 3 "$(grep -c -- '--goarch amd64' "${work}/build.calls")"
check "kubectl is the local main package" 1 "$(grep -c -- 'kubectl ./kubectl$' "${work}/build.calls")"
check "jq is gojq" 1 "$(grep -c -- 'jq github.com/itchyny/gojq/cmd/gojq$' "${work}/build.calls")"
GO_BUILD_STATIC="${work}/build" bash "${here}/build-sandbox-tools.sh" --goarch host "${work}/dest2" >/dev/null
check "--goarch is passed on" 3 "$(grep -c -- '--goarch host' "${work}/build.calls")"
check "curl installs with a correct pin" "fixture curl" "$("${work}/dest/curl")"
check "curl is mode 0755" 755 "$(stat -c %a "${work}/dest/curl")"
GO_BUILD_STATIC="${work}/build" bash "${here}/build-sandbox-tools.sh" --goarch arm64 "${work}/dest-arm" >/dev/null
check "arm64 uses the arm64 pin" yes "$([ -x "${work}/dest-arm/curl" ] && echo yes || echo no)"
CURL_PIN_FILE="${work}/bad.pin" GO_BUILD_STATIC="${work}/build" bash "${here}/build-sandbox-tools.sh" "${work}/dest-bad" >/dev/null 2>"${work}/bad.err" && bad=0 || bad=$?
check "a checksum mismatch fails" 2 "$bad"
check "a checksum mismatch says so" 1 "$(grep -c 'checksum mismatch' "${work}/bad.err")"
check "a checksum mismatch leaves no curl" 0 "$(find "${work}/dest-bad" -name curl | wc -l | tr -d ' ')"
check "a checksum mismatch builds no tool" 0 "$(find "${work}/dest-bad" -type f | wc -l | tr -d ' ')"
CURL_PIN_FILE="${work}/missing.pin" GO_BUILD_STATIC="${work}/build" bash "${here}/build-sandbox-tools.sh" "${work}/dest-miss" >/dev/null 2>&1 && miss=0 || miss=$?
check "a missing pin for the arch fails" 2 "$miss"
check "a missing pin leaves no curl" 0 "$(find "${work}/dest-miss" -name curl | wc -l | tr -d ' ')"
CURL_PIN_FILE="${work}/absent.pin" GO_BUILD_STATIC="${work}/build" bash "${here}/build-sandbox-tools.sh" "${work}/dest-nofile" >/dev/null 2>&1 && nof=0 || nof=$?
check "a missing pin file fails" 2 "$nof"
check "the committed pin names both arches with sha256 sums" 2 "$(grep -cE '^(amd64|arm64) https://[^ ]+ [0-9a-f]{64}$' "${here}/../../code-sandbox/tools/curl.pin")"
check "no destination fails" 2 "$( (bash "${here}/build-sandbox-tools.sh" >/dev/null 2>&1) && echo 0 || echo $?)"
check "a failing build fails" 1 "$(GO_BUILD_STATIC=false bash "${here}/build-sandbox-tools.sh" "${work}/dest3" >/dev/null 2>&1 && echo 0 || echo 1)"

[ "$failures" -eq 0 ] || { echo "${failures} failed"; exit 1; }
echo "all build-sandbox-tools tests passed"
