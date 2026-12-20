#!/usr/bin/env bash
# Tests for stage-code-sandbox-image.sh against a fake go-build-static.sh.
# Usage: bash .github/scripts/test-stage-code-sandbox-image.sh   (exit 0 = all passed)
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
# the first call, the server, is the one the checks read
[ -e "${work}/build.args" ] || printf '%s\n' "\$PWD" "\$@" > "${work}/build.args"
echo binary > "\$3"
FAKE
chmod +x "${work}/build"

mkdir "${work}/fixture"
printf '#!/bin/sh\n' > "${work}/fixture/curl"
tar -cJf "${work}/curl.tar.xz" -C "${work}/fixture" curl
cat > "${work}/fetch" <<FETCH
#!/usr/bin/env bash
cp "${work}/curl.tar.xz" "\$2"
FETCH
chmod +x "${work}/fetch"
sum="$(sha256sum "${work}/curl.tar.xz" | awk '{print $1}')"
printf 'amd64 https://example.invalid/c.tar.xz %s\narm64 https://example.invalid/c.tar.xz %s\n' "$sum" "$sum" > "${work}/curl.pin"
export CURL_FETCH="${work}/fetch" CURL_PIN_FILE="${work}/curl.pin"

GO_BUILD_STATIC="${work}/build" bash "${here}/stage-code-sandbox-image.sh" "${work}/dest" >/dev/null
check "the server is built into the destination" binary "$(cat "${work}/dest/code-sandbox")"
check "the build runs in the code-sandbox module" "code-sandbox" "$(basename "$(sed -n 1p "${work}/build.args")")"
check "the build is for the machine it runs on" "--goarch host" "$(sed -n 2,3p "${work}/build.args" | paste -sd' ')"
check "the main package is the server command" "./cmd/code-sandbox/" "$(sed -n 5p "${work}/build.args")"
check "the reader tools are staged beside it" "curl ht jq kubectl" "$(find "${work}/dest/reader-bin" -type f -printf '%f\n' | sort | paste -sd' ')"
check "the binary is executable" yes "$([ -x "${work}/dest/code-sandbox" ] && echo yes || echo no)"
check "no destination fails" 2 "$( (bash "${here}/stage-code-sandbox-image.sh" >/dev/null 2>&1) && echo 0 || echo $?)"
check "a failing build fails the stage" 1 "$(GO_BUILD_STATIC=false bash "${here}/stage-code-sandbox-image.sh" "${work}/dest2" >/dev/null 2>&1 && echo 0 || echo 1)"

[ "$failures" -eq 0 ] || { echo "${failures} failed"; exit 1; }
echo "all stage-code-sandbox-image tests passed"
