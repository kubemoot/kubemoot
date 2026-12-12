#!/usr/bin/env bash
# Tests for quickstart-measure.sh.
# Usage: bash .github/scripts/test-quickstart-measure.sh   (exit 0 = all passed)
set -euo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
# shellcheck source=/dev/null
source "${here}/quickstart-measure.sh"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
failures=0
check() {
  if [ "$2" = "$3" ]; then echo "ok   $1"; else echo "FAIL $1: want [$2] got [$3]"; failures=$((failures + 1)); fi
}
# plan_with VAR=VALUE...: the plan outputs on one line, or "invalid".
plan_with() {
  local o="$work/out"
  : > "$o"
  if (
    unset REPEAT KMCTL_REF CANDIDATE_RUN CANDIDATE_TAG CHART_VERSION
    export GITHUB_OUTPUT="$o"
    for kv in "$@"; do export "${kv?}"; done
    plan
  ) 2>/dev/null; then paste -sd' ' "$o"; else echo invalid; fi
}

check "defaults: one copy, no scaffold, no measurement" \
  'matrix={"copy":[1]} repeat=1 candidate=false measure=false scaffold=false' "$(plan_with)"
check "a published chart with a kmctl ref is a measurement with the check" \
  'matrix={"copy":[1]} repeat=1 candidate=false measure=true scaffold=true' "$(plan_with KMCTL_REF=agent/variant)"
check "repeat makes copies and a measurement, with no scaffold check on a published chart" \
  'matrix={"copy":[1,2,3]} repeat=3 candidate=false measure=true scaffold=false' "$(plan_with REPEAT=3)"
check "Publish Release's candidate is a gate: the check, no measurement" \
  'matrix={"copy":[1]} repeat=1 candidate=true measure=false scaffold=true' "$(plan_with CANDIDATE_TAG=operator-chart-v1.0.0-rc.1)"
check "a candidate run runs the check" \
  'matrix={"copy":[1,2]} repeat=2 candidate=true measure=true scaffold=true' "$(plan_with CANDIDATE_RUN=123456 REPEAT=2)"
check "repeat 10 is allowed" 10 "$(plan_with REPEAT=10 | sed -n 's/.*repeat=\([0-9]*\).*/\1/p')"
check "a repeat with a leading zero is a decimal" 'matrix={"copy":[1,2,3,4,5,6,7,8]} repeat=8 candidate=false measure=true scaffold=false' "$(plan_with REPEAT=08)"
check "an empty repeat is 1" 'matrix={"copy":[1]} repeat=1 candidate=false measure=false scaffold=false' "$(plan_with REPEAT=)"
for bad in 0 11 -1 2.5 abc; do
  check "repeat ${bad} is refused" invalid "$(plan_with "REPEAT=${bad}")"
done
check "a kmctl ref with a space is refused" invalid "$(plan_with "KMCTL_REF=a b")"
check "a kmctl ref starting with a dash is refused" invalid "$(plan_with KMCTL_REF=--upload-pack=x)"
check "a candidate run that is not a number is refused" invalid "$(plan_with CANDIDATE_RUN=abc)"
check "a candidate run with a chart version is refused" invalid "$(plan_with CANDIDATE_RUN=1 CHART_VERSION=0.9.0)"

# verdict
log="$work/scaffold.log"
printf 'the namespace runs: a b\nnamed 0 real pod(s) by full name; invented 3\nscaffolded-crew: the answer does not show real tool output\n' > "$log"
v() { (export COPY=2 SUBJECT=0.97.0; for kv in "$@"; do export "${kv?}"; done; verdict | tr '\t' '|'); }
check "a failed check records the pod counts" "2|FAIL|0.97.0|named 0 real pod(s) by full name; invented 3" \
  "$(v QUICKSTART=success BUILD=success SCAFFOLD=failure WANT_SCAFFOLD=true LOG="$log")"
printf 'scaffolded-crew: crew starter-guide not Ready with capacity after 900s\n' > "$log"
check "a failure with no counts records the last message" "2|FAIL|0.97.0|crew starter-guide not Ready with capacity after 900s" \
  "$(v QUICKSTART=success BUILD=success SCAFFOLD=failure WANT_SCAFFOLD=true LOG="$log")"
check "a failure with no log still says so" "2|FAIL|0.97.0|the scaffolded-crew check failed and printed no reason" \
  "$(v QUICKSTART=success BUILD=success SCAFFOLD=failure WANT_SCAFFOLD=true LOG="$work/missing")"
check "a pass" "2|PASS|0.97.0|" "$(v QUICKSTART=success BUILD=success SCAFFOLD=success WANT_SCAFFOLD=true LOG="$log")"
check "no check wanted: the quickstart is the verdict" "2|PASS|0.97.0|quickstart only, no scaffolded-crew check" \
  "$(v QUICKSTART=success BUILD=skipped SCAFFOLD=skipped WANT_SCAFFOLD=false LOG="$log")"
check "a failed quickstart fails the copy" "2|FAIL|0.97.0|the quickstart did not complete (failure), so the scaffolded-crew check did not run" \
  "$(v QUICKSTART=failure BUILD=skipped SCAFFOLD=skipped WANT_SCAFFOLD=true LOG="$log")"
check "a kmctl build that failed fails the copy" "2|FAIL|0.97.0|kmctl could not be built (failure)" \
  "$(v QUICKSTART=success BUILD=failure SCAFFOLD=skipped WANT_SCAFFOLD=true LOG="$log")"
check "a check that never ran fails the copy" "2|FAIL|0.97.0|the scaffolded-crew check did not run (skipped)" \
  "$(v QUICKSTART=success BUILD=success SCAFFOLD=skipped WANT_SCAFFOLD=true LOG="$log")"
printf 'named 0 real pod(s)\twith a tab\r\n' > "$log"
check "the reason is one line without tabs" "named 0 real pod(s) with a tab" "$(reason_of "$log")"

# tally
vd="$work/verdicts"; mkdir -p "$vd"
printf '1\tPASS\t0.97.0\t\n' > "$vd/verdict-1.tsv"
printf '2\tFAIL\t0.97.0\tnamed 0 real pod(s) by full name; invented 3\n' > "$vd/verdict-2.tsv"
t() { (unset REPEAT KMCTL_REF CANDIDATE_RUN CANDIDATE_TAG CHART_VERSION; for kv in "$@"; do export "${kv?}"; done; tally "$vd"); }
summary="$(t REPEAT=3 KMCTL_REF=agent/variant)"
check "tally counts passes" "1" "$(grep -c '^| passes | 1 |$' <<<"$summary")"
check "tally counts fails, a missing verdict included" "1" "$(grep -c '^| fails | 2 |$' <<<"$summary")"
check "tally names the kmctl ref" "1" "$(grep -c '^| kmctl ref | agent/variant |$' <<<"$summary")"
check "tally names what was tested" "1" "$(grep -c '^| tested | 0.97.0 (the published chart) |$' <<<"$summary")"
check "tally lists the failing copy with its reason" "1" "$(grep -c '^- copy 2: named 0 real pod(s) by full name; invented 3$' <<<"$summary")"
check "tally lists the copy that has no verdict" "1" "$(grep -c '^- copy 3: no verdict' <<<"$summary")"
check "tally of a candidate run says so" "1" \
  "$(t REPEAT=2 CANDIDATE_RUN=99 | grep -c 'tested | 0.97.0 (the candidate of run 99)')"
check "tally of a rehearsal says so" "1" \
  "$(t REPEAT=2 REHEARSAL=true CHART_VERSION=1.0.0-rc.2 | grep -c 'the rehearsal of the released path on the candidate 1.0.0-rc.2')"
check "tally succeeds when copies fail" 0 "$(t REPEAT=3 >/dev/null; echo $?)"
check "tally fails on invalid input" 1 "$(t REPEAT=11 >/dev/null 2>&1 && echo 0 || echo 1)"
check "tally reports the invalid input" "1" "$(t REPEAT=11 | grep -c 'Invalid input: repeat must be')"

# verdicts: the workflow output the rehearsal's gate reads.
vdir="$work/verdicts-out"; mkdir -p "$vdir"
printf '1\tPASS\trehearsal chart 1.0.0-rc.2\t\n' > "$vdir/a.tsv"
check "verdicts: one copy" "PASS:rehearsal chart 1.0.0-rc.2" "$(verdicts "$vdir")"
printf '2\tFAIL\trehearsal chart 1.0.0-rc.2\tboom\n' > "$vdir/b.tsv"
check "verdicts: copies in order, joined" "PASS:rehearsal chart 1.0.0-rc.2|FAIL:rehearsal chart 1.0.0-rc.2" "$(verdicts "$vdir")"
check "verdicts: a directory with none is empty" "" "$(verdicts "$work/none-here")"

[ "$failures" -eq 0 ] || { echo "${failures} failed"; exit 1; }
echo "all passed"
