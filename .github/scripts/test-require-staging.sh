#!/usr/bin/env bash
# Tests require-staging.sh against a fake curl that serves one canned answer.
# Usage: bash .github/scripts/test-require-staging.sh   (exit 0 = all passed)
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
script="${here}/require-staging.sh"
failures=0
check() { if [ "$2" = "$3" ]; then echo "ok   $1"; else echo "FAIL $1: want [$2] got [$3]"; failures=$((failures + 1)); fi; }

work="$(mktemp -d)"; trap 'rm -rf "$work"' EXIT
mkdir -p "${work}/bin"
SHA=1111111111111111111111111111111111111111
cat > "${work}/bin/curl" <<EOF2
#!/usr/bin/env bash
[ -f "${work}/answer.json" ] || exit 1
cat "${work}/answer.json"
EOF2
chmod +x "${work}/bin/curl"
run() { PATH="${work}/bin:${PATH}" GH_TOKEN=t GH_REPO=o/r bash "$script" "${1:-$SHA}" >"${work}/out" 2>&1 && echo 0 || echo $?; }
answer() { printf '%s\n' "$1" > "${work}/answer.json"; }
st() { printf '{"context":"%s","state":"%s","target_url":"https://x/%s"}' "$1" "$2" "$2"; }

answer "[$(st staging success)]"
check "a green staging status passes" 0 "$(run)"
answer "[$(st staging failure)]"
check "a failed staging refuses" 1 "$(run)"
check "the refusal names the state" 1 "$(grep -c 'ended failure' "${work}/out")"
answer "[$(st staging pending)]"
check "a running staging refuses" 1 "$(run)"
answer '[]'
check "no status refuses" 1 "$(run)"
answer "[$(st staging/partial success),$(st other success)]"
check "a partial run and other contexts do not count" 1 "$(run)"
answer "[$(st staging success),$(st staging failure)]"
check "the newest status counts (green after an older failure order)" 0 "$(run)"
answer "[$(st staging failure),$(st staging success)]"
check "the newest status counts (a later failure refuses)" 1 "$(run)"
rm -f "${work}/answer.json"
check "an unreadable answer fails closed" 2 "$(run)"
answer 'not json'
check "an unparsable answer fails closed" 2 "$(run)"
check "a short sha is a usage error" 64 "$(run abc)"
check "no token is a usage error" 64 "$(PATH="${work}/bin:${PATH}" GH_REPO=o/r GH_TOKEN='' bash "$script" "$SHA" >/dev/null 2>&1 && echo 0 || echo $?)"

[ "$failures" -eq 0 ] || { echo "${failures} failed"; exit 1; }
echo "all passed"
