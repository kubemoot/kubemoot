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

# Fixture curl archives and a fetcher that serves $FIXTURE, so no test touches the network. The pin
# and fetch seams count only with BUILD_SANDBOX_TOOLS_TEST=1.
export BUILD_SANDBOX_TOOLS_TEST=1
mkdir "${work}/fixture" "${work}/nocurl" "${work}/symlink"
printf '#!/bin/sh\necho fixture curl\n' > "${work}/fixture/curl"
tar -cJf "${work}/curl.tar.xz" -C "${work}/fixture" curl
echo other > "${work}/nocurl/other"
tar -cJf "${work}/nocurl.tar.xz" -C "${work}/nocurl" other
ln -s /bin/sh "${work}/symlink/curl"
tar -cJf "${work}/symlink.tar.xz" -C "${work}/symlink" curl
echo "not an xz archive" > "${work}/notxz.tar.xz"
sum_of() { sha256sum "$1" | awk '{print $1}'; }
good="$(sum_of "${work}/curl.tar.xz")"
zeros="$(printf '0%.0s' {1..64})"
cat > "${work}/fetch" <<FETCH
#!/usr/bin/env bash
cp "\${FIXTURE:-${work}/curl.tar.xz}" "\$2"
FETCH
chmod +x "${work}/fetch"
export CURL_FETCH="${work}/fetch"
# pin FILE LINE...: write a pin file.
pin() { local f="$1"; shift; printf '%s\n' "$@" > "$f"; }
pin "${work}/good.pin" "amd64 1.2.3 ${good}" "arm64 1.2.3 ${good}"
pin "${work}/notxz.pin" "amd64 1.2.3 $(sum_of "${work}/notxz.tar.xz")"
pin "${work}/nocurl.pin" "amd64 1.2.3 $(sum_of "${work}/nocurl.tar.xz")"
pin "${work}/symlink.pin" "amd64 1.2.3 $(sum_of "${work}/symlink.tar.xz")"
export CURL_PIN_FILE="${work}/good.pin"

# refuse NAME [build args]: the build must exit 2 and leave no file in its destination.
refusals=0
refuse() {
  local name="$1" d rc=0; shift
  refusals=$((refusals + 1)); d="${work}/refuse-${refusals}"
  GO_BUILD_STATIC="${work}/build" bash "${here}/build-sandbox-tools.sh" "$@" "$d" >/dev/null 2>"${work}/refuse.err" || rc=$?
  check "${name} exits 2" 2 "$rc"
  check "${name} leaves nothing" 0 "$(find "$d" -type f | wc -l | tr -d ' ')"
}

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
pin "${work}/bad.pin" "amd64 1.2.3 ${zeros}"
CURL_PIN_FILE="${work}/bad.pin" refuse "a checksum mismatch"
check "a checksum mismatch says so" 1 "$(grep -c 'checksum mismatch' "${work}/refuse.err")"
pin "${work}/arm-only.pin" "arm64 1.2.3 ${good}"
CURL_PIN_FILE="${work}/arm-only.pin" refuse "a missing pin for the arch"
check "a missing pin says no pin" 1 "$(grep -c 'no curl pin for amd64' "${work}/refuse.err")"
CURL_PIN_FILE="${work}/absent.pin" refuse "a missing pin file"
pin "${work}/nonhex.pin" "amd64 1.2.3 ${good%?}z"
CURL_PIN_FILE="${work}/nonhex.pin" refuse "a non-hex sum"
check "a non-hex sum says malformed" 1 "$(grep -c 'malformed curl pin' "${work}/refuse.err")"
pin "${work}/short.pin" "amd64 1.2.3 ${good%?}"
CURL_PIN_FILE="${work}/short.pin" refuse "a 63-character sum"
pin "${work}/nofield.pin" "amd64 ${good}"
CURL_PIN_FILE="${work}/nofield.pin" refuse "a missing field"
pin "${work}/extra.pin" "amd64 1.2.3 ${good} extra"
CURL_PIN_FILE="${work}/extra.pin" refuse "an extra field"
pin "${work}/badver.pin" "amd64 ../x ${good}"
CURL_PIN_FILE="${work}/badver.pin" refuse "a version that is not a version"
refuse "an unknown goarch s390x" --goarch s390x
refuse "an unknown goarch bogus" --goarch bogus
mkdir "${work}/shim"
printf '#!/bin/sh\necho riscv64\n' > "${work}/shim/uname"
chmod +x "${work}/shim/uname"
PATH="${work}/shim:${PATH}" refuse "an unsupported host architecture" --goarch host
CURL_FETCH=false refuse "a failing fetcher"
FIXTURE="${work}/notxz.tar.xz" CURL_PIN_FILE="${work}/notxz.pin" refuse "a matching sum on a file that is not xz"
FIXTURE="${work}/nocurl.tar.xz" CURL_PIN_FILE="${work}/nocurl.pin" refuse "an archive with no curl member"
FIXTURE="${work}/symlink.tar.xz" CURL_PIN_FILE="${work}/symlink.pin" refuse "an archive whose curl is a symlink"
check "the committed pin names both arches with sha256 sums" 2 "$(grep -cE '^(amd64|arm64) [0-9][0-9.]* [0-9a-f]{64}$' "${here}/../../code-sandbox/tools/curl.pin")"
check "no destination fails" 2 "$( (bash "${here}/build-sandbox-tools.sh" >/dev/null 2>&1) && echo 0 || echo $?)"
check "a failing build fails" 1 "$(GO_BUILD_STATIC=false bash "${here}/build-sandbox-tools.sh" "${work}/dest3" >/dev/null 2>&1 && echo 0 || echo 1)"

[ "$failures" -eq 0 ] || { echo "${failures} failed"; exit 1; }
echo "all build-sandbox-tools tests passed"
