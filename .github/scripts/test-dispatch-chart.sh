#!/usr/bin/env bash
# Tests for dispatch-chart.sh against a fake gh: it dispatches release-chart.yaml on main exactly once,
# fails red with the command to run by hand when GitHub refuses, and, with the workflows, only
# dispatch-started releases call it (a push-started release already starts the chart).
# Usage: bash .github/scripts/test-dispatch-chart.sh   (exit 0 = all passed)
set -euo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
repo="$(cd "${here}/../.." && pwd)"
script="${here}/dispatch-chart.sh"
failures=0
check() {
  if [ "$2" = "$3" ]; then echo "ok   $1"; else echo "FAIL $1: want [$2] got [$3]"; failures=$((failures + 1)); fi
}

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
mkdir -p "${work}/bin"
# Fake gh: `gh workflow run FILE --repo R --ref main` appends "FILE R" to calls, or fails when refuse exists.
cat > "${work}/bin/gh" <<EOF2
#!/usr/bin/env bash
[ ! -f "${work}/refuse" ] || { echo "HTTP 403" >&2; exit 1; }
case " \$* " in *" --ref main "*) ;; *) echo "fake gh: want --ref main" >&2; exit 2 ;; esac
echo "\$3 \$5" >> "${work}/calls"
EOF2
chmod +x "${work}/bin/gh"
run() { (PATH="${work}/bin:${PATH}" GH_REPO=o/r bash "$script" >"${work}/out" 2>&1) && echo 0 || echo $?; }

rm -f "${work}/calls" "${work}/refuse"
check "a release's last job dispatches the chart" 0 "$(run)"
check "exactly once, in the repository, on main" "release-chart.yaml o/r" "$(cat "${work}/calls")"
check "and says so" 1 "$(grep -c '^::notice title=Operator chart dispatched::' "${work}/out")"

rm -f "${work}/calls"; touch "${work}/refuse"
check "a refused dispatch is red" 1 "$(run)"
check "with the command that does it by hand" 1 "$(grep -c 'Recover: gh workflow run release-chart.yaml --repo o/r --ref main' "${work}/out")"
check "and dispatched nothing" "" "$(cat "${work}/calls" 2>/dev/null || true)"

check "no repository is a usage error" 1 "$( (PATH="${work}/bin:${PATH}" env -u GH_REPO -u GITHUB_REPOSITORY bash "$script" >/dev/null 2>&1) && echo 0 || echo 1)"

# The gate: every release workflow's resume-chart job runs only for a release started by workflow_dispatch, so a
# push-started release (which already starts the chart through workflow_run) does not double the chart run.
gate="    if: github.event_name == 'workflow_dispatch' && needs.release.result == 'success' && github.ref == 'refs/heads/main'"
jobs=0 gated=0
for f in "${repo}"/.github/workflows/release*.yaml; do
  grep -q '^  resume-chart:$' "$f" || continue
  jobs=$((jobs + 1))
  grep -qxF "$gate" <<<"$(awk '/^  resume-chart:$/{f=1;next} f&&/^  [A-Za-z0-9_-]+:/{exit} f' "$f")" && gated=$((gated + 1))
done
check "every resume-chart job carries the workflow_dispatch gate" "$jobs" "$gated"
check "there are resume-chart jobs to gate" 1 "$([ "$jobs" -gt 0 ] && echo 1 || echo 0)"
check "none runs for a push (no unconditional or push-only job)" 0 "$(grep -l "^    if: needs.release.result == 'success' && github.ref" "${repo}"/.github/workflows/release*.yaml | wc -l | tr -d ' ')"

[ "$failures" -eq 0 ] || { echo "${failures} failed"; exit 1; }
echo "all passed"
