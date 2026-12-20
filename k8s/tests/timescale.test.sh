#!/usr/bin/env bash
# Tests for the time scale of the test time gates (lib-timescale.sh, wait_for_scaled in lib.sh).
# Usage: bash k8s/tests/timescale.test.sh   (exit 0 = all passed)
# shellcheck disable=SC2016  # patterns are literal text of the scripts and workflow
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=k8s/tests/lib.sh
source "${here}/lib.sh"
failures=0
check() {
  local name="$1" want="$2" got="$3"
  if [ "$want" = "$got" ]; then
    echo "ok   ${name}"
  else
    echo "FAIL ${name}: want [${want}] got [${got}]"
    failures=$((failures + 1))
  fi
}

# KubemootConfig stand-in: prints $CONFIG_SCALE, or fails when CONFIG_FAIL is set; FAIL_FIRST=1
# makes only the first read fail. READS counts the reads.
CONFIG_SCALE=""
CONFIG_FAIL=""
FAIL_FIRST=""
TIME_SCALE_RETRY_DELAY=0
# The reads happen in $(...) subshells, so they are counted in a file, one line per read.
reads_file="$(mktemp)"
# CONFIG_EFFECTIVE and CONFIG_NOTE stand for status.effectiveTimeScale and status.timeScaleNote.
CONFIG_EFFECTIVE=""
CONFIG_NOTE=""
kubectl() {
  case "$*" in
    *status.effectiveTimeScale*) printf '%s' "${CONFIG_EFFECTIVE}"; return 0 ;;
    *status.timeScaleNote*) printf '%s' "${CONFIG_NOTE}"; return 0 ;;
  esac
  echo x >>"${reads_file}"
  [ -z "${CONFIG_FAIL}" ] || return 1
  [ -z "${FAIL_FIRST}" ] || [ "$(wc -l <"${reads_file}")" -gt 1 ] || return 1
  printf '%s' "${CONFIG_SCALE}"
}

# resolve prints its note on stdout; TIME_SCALE is set in this shell, so call it directly.
resolve() {
  CONFIG_SCALE="$1"
  CONFIG_FAIL="${2:-}"
  unset KUBEMOOT_TIME_SCALE_RESOLVED
  unset KUBEMOOT_TIME_SCALE_RESOLVED; TIME_SCALE_RESOLVED=""
  : >"${reads_file}"
  rc=0
  READS=0
  resolve_time_scale >"${tmp}" 2>&1 || rc=$?
  note="$(<"${tmp}")"
  READS="$(wc -l <"${reads_file}" | tr -d ' ')"
}
tmp="$(mktemp)"
trap 'rm -f "${tmp}" "${reads_file}"' EXIT

# --- the one validator: the fitness scale's pattern and bounds ---
for ok in 1 2 0.5 2.5 0.001 1000 007 10.25; do
  check "valid scale ${ok}" "0" "$(time_scale_valid "${ok}" && echo 0 || echo 1)"
done
for bad in "" 0 0.0 0.0005 1000.5 2000 -2 fast 1e2 1,5 ".5" "2." inf nan "1 2"; do
  check "invalid scale [${bad}]" "1" "$(time_scale_valid "${bad}" && echo 0 || echo 1)"
done

# --- resolving the scale from KubemootConfig ---
resolve 2
check "a set scale is used" "2" "${TIME_SCALE}"
check "a valid scale prints no note" "" "${note}"
resolve 0.5
check "a fractional scale is used" "0.5" "${TIME_SCALE}"
resolve ""
check "a missing scale falls back to 1" "1" "${TIME_SCALE}"
check "a missing scale says so" "time scale: spec.timeScale not set, using 1" "${note}"
for bad in fast 0 -1 1e2 2000 0.0001; do
  resolve "${bad}"
  check "invalid scale [${bad}] falls back to 1" "1" "${TIME_SCALE}"
  check "invalid scale [${bad}] says so" "time scale: spec.timeScale '${bad}' is not a decimal between 0.001 and 1000, using 1" "${note}"
done
# --- the scale is latched once per run ---
resolve 2
CONFIG_SCALE=7
: >"${reads_file}"
rc=0
resolve_time_scale >"${tmp}" 2>&1 || rc=$?
check "a second resolve in the same run keeps the first scale" "2" "${TIME_SCALE}"
check "a second resolve reads nothing" "0" "$(wc -l <"${reads_file}" | tr -d ' ')"
check "the latch is exported for scripts the run starts" "2" "${KUBEMOOT_TIME_SCALE_RESOLVED}"
check "a latched resolve succeeds" "0" "${rc}"
resolve 7
check "a fresh run (latch cleared) reads again" "7" "${TIME_SCALE}"
TIME_SCALE_REQUIRED=true
resolve "3" fail
check "a failed required resolve latches nothing" "" "${KUBEMOOT_TIME_SCALE_RESOLVED:-}"
unset TIME_SCALE_REQUIRED

# --- auto: the operator's published value, never computed in the shell ---
CONFIG_EFFECTIVE=2.5
resolve auto
check "auto uses the published scale" "2.5" "${TIME_SCALE}"
check "auto with a clean publish prints no note" "" "${note}"
check "auto reads the spec once" "1" "${READS}"
CONFIG_NOTE="the derived scale 1200 was held to the largest allowed, 1000"
CONFIG_EFFECTIVE=1000
resolve auto
check "auto uses a clamped published scale" "1000" "${TIME_SCALE}"
check "auto prints the operator's note" "time scale: auto is 1000 (${CONFIG_NOTE})" "${note}"
CONFIG_NOTE="no model has a measured generation speed yet, so the time scale is 1"
CONFIG_EFFECTIVE=1
resolve auto
check "auto with no measured speed is 1" "1" "${TIME_SCALE}"
check "auto with no measured speed carries the operator's note" "time scale: auto is 1 (${CONFIG_NOTE})" "${note}"
CONFIG_NOTE=""
CONFIG_EFFECTIVE=""
resolve auto
check "auto before the operator publishes falls back to 1" "1" "${TIME_SCALE}"
check "auto before the operator publishes says so" "time scale: spec.timeScale is auto but the operator has not published a scale, using 1" "${note}"
CONFIG_EFFECTIVE="fast"
resolve auto
check "an unreadable published scale falls back to 1" "1" "${TIME_SCALE}"
CONFIG_EFFECTIVE=9
resolve 3
check "a fixed scale ignores the published one" "3" "${TIME_SCALE}"
CONFIG_EFFECTIVE=""
CONFIG_NOTE=""

resolve "3" fail
check "an unreadable KubemootConfig falls back to 1" "1" "${TIME_SCALE}"
check "an unreadable KubemootConfig says so" "time scale: KubemootConfig 'default' not readable, using 1" "${note}"
check "an unreadable KubemootConfig is read twice" "2" "${READS}"
check "an unreadable KubemootConfig is not an error by hand" "0" "${rc}"
FAIL_FIRST=1
resolve 3
check "one failed read is retried" "3" "${TIME_SCALE}"
check "one failed read prints no note" "" "${note}"
FAIL_FIRST=""
TIME_SCALE_REQUIRED=true
resolve "3" fail
check "a required scale that cannot be read fails" "1" "${rc}"
check "a required scale names the reason" "time scale: KubemootConfig 'default' not readable, and the time scale is required here" "${note}"
check "a required scale is read twice before failing" "2" "${READS}"
resolve 2
check "a required scale that is readable is used" "2" "${TIME_SCALE}"
check "a readable required scale succeeds" "0" "${rc}"
TIME_SCALE_REQUIRED=""

# --- durations: the old ASK_TIMEOUT forms ---
check "duration in seconds" "300" "$(duration_seconds 300)"
check "duration with s" "300" "$(duration_seconds 300s)"
check "duration with m" "300" "$(duration_seconds 5m)"
check "duration with h" "7200" "$(duration_seconds 2h)"
check "duration with leading zeros" "8" "$(duration_seconds 008)"
for bad in "" 0 0m abc 5x 1.5m -5 "5 m" 5mm; do
  check "duration [${bad}] is refused" "1" "$(duration_seconds "${bad}" >/dev/null 2>&1 && echo 0 || echo 1)"
done

# --- scaling a reference wait ---
check "scale 1 leaves the smoke wait as it was" "480" "$(scaled_seconds 480 1)"
check "scale 2 doubles it" "960" "$(scaled_seconds 480 2)"
check "scale 0.5 halves it" "240" "$(scaled_seconds 480 0.5)"
check "a fraction rounds up" "528" "$(scaled_seconds 480 1.1)"
check "scale 2.5 on a model gate" "450" "$(scaled_seconds 180 2.5)"
check "floor is a tenth of the reference" "48" "$(scaled_seconds 480 0.001)"
check "floor is 10 s for a small reference" "10" "$(scaled_seconds 60 0.001)"
check "the floor never exceeds the reference" "5" "$(scaled_seconds 5 0.5)"
check "scale 1 keeps a short wait" "5" "$(scaled_seconds 5 1)"
check "the largest scale" "480000" "$(scaled_seconds 480 1000)"
for bad in "" abc 0 -5 1.5 "5m"; do
  check "a non-numeric reference [${bad}] is refused" "1" "$(scaled_seconds "${bad}" 2 >/dev/null 2>&1 && echo 0 || echo 1)"
done
TIME_SCALE=2
waited=""
check "the scale in force is the default" "960" "$(scaled_seconds 480)"

# --- scale_wait states what it applied, and resolves on first use ---
resolve 2
scale_wait 480 waited >"${tmp}"
check "scale_wait sets the wait" "960" "${waited}"
check "scale_wait prints what was applied" "time scale 2: waiting up to 960s (reference 480s)" "$(<"${tmp}")"
CONFIG_SCALE=4
unset KUBEMOOT_TIME_SCALE_RESOLVED; TIME_SCALE_RESOLVED=""
scale_wait 100 waited >"${tmp}"
check "scale_wait reads the scale when no one did" "400" "${waited}"
check "scale_wait names the scale it read" "time scale 4: waiting up to 400s (reference 100s)" "$(<"${tmp}")"
CONFIG_FAIL=1
unset KUBEMOOT_TIME_SCALE_RESOLVED; TIME_SCALE_RESOLVED=""
scale_wait 480 waited >"${tmp}" 2>&1
check "an unreadable config waits the reference time" "480" "${waited}"

# --- wait_for_scaled hands the scaled timeout to wait_for ---
wait_for() { echo "$1|$3"; }
CONFIG_FAIL=""
CONFIG_SCALE=2.5
unset KUBEMOOT_TIME_SCALE_RESOLVED; TIME_SCALE_RESOLVED=""
check "wait_for_scaled passes the scaled timeout" "Model to be available|450" \
  "$(wait_for_scaled "Model to be available" "true" 180 | tail -n 1)"

# --- the scripts apply the scale to their model and crew gates ---
smoke="$(<"${here}/test-smoke.sh")"
check "the smoke test resolves the scale at its start" "1" "$(grep -c '^resolve_time_scale$' <<<"${smoke}")"
check "the smoke test scales each crew answer wait" "1" "$(grep -c 'scale_wait "\$ASK_TIMEOUT" ask_wait' <<<"${smoke}")"
check "the smoke test gives the door ask the scaled wait" "1" "$(grep -c '"\$SA_TOKEN_FILE" "\$ask_wait"' <<<"${smoke}")"
workflow="$(<"${here}/../../.github/workflows/integration-test.yaml")"
check "the workflow sizes its wait from the smoke test's reference" "1" "$(grep -c 'scale_wait "\${SMOKE_ASK_REFERENCE}" ask_wait' <<<"${workflow}")"
check "the smoke test defaults to the same reference" "1" "$(grep -c 'ASK_TIMEOUT:-\$SMOKE_ASK_REFERENCE' <<<"${smoke}")"
check "the workflow caps its wait" "1" "$(grep -c 'MAX_SMOKE_WAIT: "3000"' <<<"${workflow}")"
check "the workflow job limit is 60 minutes" "1" "$(grep -c '^    timeout-minutes: 60$' <<<"${workflow}")"
check "the workflow requires the scale" "1" "$(grep -c 'TIME_SCALE_REQUIRED: "true"' <<<"${workflow}")"
for j in job-smoke.yaml job-all.yaml; do
  check "${j} requires the scale" "1" "$(grep -A1 'name: TIME_SCALE_REQUIRED' "${here}/job/${j}" | grep -c 'value: "true"')"
done
check "the indexing job wait is not scaled" "0" "$(grep -c 'wait_for_scaled "Indexing job' "${here}/test-ragsource-real.sh")"
for f in test-model.sh test-embeddingmodel.sh test-agent.sh test-agent-mcp.sh test-ragsource.sh \
  test-ragsource-real.sh test-ragsource-schedule.sh test-ragsource-queryservice.sh; do
  check "${f} scales a model gate" "1" "$(grep -q 'wait_for_scaled "' "${here}/${f}" && echo 1 || echo 0)"
done

if [ "${failures}" -gt 0 ]; then
  echo "${failures} failed"
  exit 1
fi
echo "all passed"
