#!/usr/bin/env bash
# A crew's streams and buckets are named from base names in two places: the Go components share
# operator/pkg/bus/assets.go, and agent-runtime declares its own in CrewScope.java. This check ties
# them together: every base name the Java side declares must be declared on the Go side, spelled the
# same, or an agent reads a bucket the operator never created. It reads sources across the
# repository, so it runs in CI where the whole tree exists, not in a component's own tests.
# Usage: bash .github/scripts/test-bucket-names.sh   (exit 0 = all agree)
set -euo pipefail

root="$(cd "$(dirname "$0")/../.." && pwd)"
go_src="operator/pkg/bus/assets.go"
java_src="agent-runtime/src/main/java/ai/kubemoot/agent/nats/CrewScope.java"

failures=0
fail() { echo "FAIL $1"; failures=$((failures + 1)); }

for src in "$go_src" "$java_src"; do
  [ -f "${root}/${src}" ] || { fail "${src}: missing"; }
done
[ "$failures" -eq 0 ] || exit 1

# Go: `Name = "value"` lines whose constant name ends in Base. Java: `_BASE = "value";`.
go_names="$(grep -oE '[A-Za-z]+Base[[:space:]]*=[[:space:]]*"[^"]+"' "${root}/${go_src}" | sed -E 's/.*"([^"]+)"/\1/' | sort -u)"
java_names="$(grep -oE '_BASE[[:space:]]*=[[:space:]]*"[^"]+"' "${root}/${java_src}" | sed -E 's/.*"([^"]+)"/\1/' | sort -u)"

[ -n "$go_names" ] || fail "${go_src}: no base names found"
[ -n "$java_names" ] || fail "${java_src}: no base names found"

while IFS= read -r name; do
  [ -n "$name" ] || continue
  grep -qxF "$name" <<<"$go_names" || fail "${java_src}: names ${name}, which ${go_src} does not declare"
done <<<"$java_names"

if [ "$failures" -gt 0 ]; then
  echo "${failures} bucket-name disagreement(s)"
  exit 1
fi
echo "all $(wc -l <<<"$java_names" | tr -d ' ') agent-runtime base names are declared in ${go_src}"
