#!/usr/bin/env bash
# Tests for fetch-chart.sh with a stub helm whose pull fails a set number of times.
# Usage: bash quickstart/fetch-chart.test.sh   (exit 0 = all passed)
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
failures=0
check() { if [ "$2" = "$3" ]; then echo "ok   $1"; else echo "FAIL $1: want [$2] got [$3]"; failures=$((failures + 1)); fi; }

mkdir -p "$work/bin"
cat >"$work/bin/helm" <<STUB
#!/usr/bin/env bash
# pull fails while the counter is below FAIL_PULLS, then writes the chart file.
if [ "\$1" = pull ]; then
  n=\$(cat "$work/pulls" 2>/dev/null || echo 0); n=\$((n + 1)); echo "\$n" >"$work/pulls"
  if [ "\$n" -le "\${FAIL_PULLS:-0}" ]; then echo "Error: 618 jwt:expired" >&2; exit 1; fi
  echo "\$*" >"$work/pull-args"
  touch "\$4/\${2#*/}-1.2.3.tgz"
fi
exit 0
STUB
chmod +x "$work/bin/helm"

run() { # FAIL_PULLS -> "rc|pulls|path basename"
  rm -f "$work/pulls"; rm -rf "$work/dest"
  local out rc=0
  out="$(FAIL_PULLS="$1" FETCH_RETRY_DELAY=0 PATH="$work/bin:$PATH" bash "$here/fetch-chart.sh" nats https://example.invalid nats "$work/dest" 2>/dev/null)" || rc=$?
  echo "${rc}|$(cat "$work/pulls")|$(basename "${out:-none}")"
}

check "a first download that works returns the chart" "0|1|nats-1.2.3.tgz" "$(run 0)"
check "a transient failure is retried" "0|2|nats-1.2.3.tgz" "$(run 1)"
check "two failures then success still works" "0|3|nats-1.2.3.tgz" "$(run 2)"
check "three failures give up" "1|3|none" "$(run 3)"
rm -f "$work/pulls"
msg="$(FAIL_PULLS=1 FETCH_RETRY_DELAY=0 PATH="$work/bin:$PATH" bash "$here/fetch-chart.sh" nats https://example.invalid nats "$work/d2" 2>&1 >/dev/null || true)"
check "a retry says which attempt failed" 1 "$(grep -c 'attempt 1 of 3' <<<"$msg")"
rm -rf "$work/d3"
PATH="$work/bin:$PATH" bash "$here/fetch-chart.sh" nats https://example.invalid nats "$work/d3" 2.15.3 >/dev/null 2>&1
check "a version pins the download" "pull nats/nats --destination $work/d3 --version 2.15.3" "$(cat "$work/pull-args")"
rm -rf "$work/d4"
PATH="$work/bin:$PATH" bash "$here/fetch-chart.sh" nats https://example.invalid nats "$work/d4" >/dev/null 2>&1
check "no version takes the newest" "pull nats/nats --destination $work/d4" "$(cat "$work/pull-args")"
check "missing arguments are a usage error" 64 "$(bash "$here/fetch-chart.sh" a b 2>/dev/null; echo $?)"

[ "$failures" -eq 0 ] || { echo "$failures failed"; exit 1; }
echo "all fetch-chart tests passed"
