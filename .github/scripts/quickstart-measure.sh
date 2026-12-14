#!/usr/bin/env bash
# The measurement mode of the Quickstart workflow: validate its dispatch inputs, plan the
# copies, write each copy's verdict and tally the verdicts.
#
# A measurement runs the quickstart and the scaffolded-crew check REPEAT times, each copy on
# its own hosted runner and its own kind cluster, against one kmoot ref (a branch or tag).
# A crew that fails the check is a measurement, not a CI failure: the copy records a verdict
# and the tally counts it. Only invalid inputs fail the run.
#
# Usage:
#   quickstart-measure.sh plan                 validate the inputs, write the step outputs
#   quickstart-measure.sh verdict              write one copy's verdict line (stdout)
#   quickstart-measure.sh tally VERDICT_DIR    the run summary (markdown, stdout)
#   quickstart-measure.sh verdicts VERDICT_DIR "RESULT:SUBJECT" per copy, joined by "|" (a workflow output)
#
# Environment (plan, tally): REPEAT (default 1), KMCTL_REF, CANDIDATE_RUN, CANDIDATE_TAG
# (Publish Release's call), CHART_VERSION, GITHUB_OUTPUT (plan).
# Environment (verdict): COPY, SUBJECT (what was tested), QUICKSTART, BUILD, SCAFFOLD (the
# outcomes of those steps), WANT_SCAFFOLD (true when the check was expected), LOG (the
# scaffolded-crew log).
# Sourced (by the tests), it defines the functions only. Tested by test-quickstart-measure.sh.
set -euo pipefail

MAX_REPEAT=10

# inputs_error: the first reason the inputs are invalid, empty when they are valid.
inputs_error() {
  local repeat="${REPEAT:-1}" ref="${KMCTL_REF:-}" run="${CANDIDATE_RUN:-}"
  [ -n "$repeat" ] || repeat=1
  if ! [[ "$repeat" =~ ^[0-9]+$ ]] || [ "$repeat" -lt 1 ] || [ "$repeat" -gt "$MAX_REPEAT" ]; then
    echo "repeat must be a whole number from 1 to ${MAX_REPEAT}, got '${repeat}'"; return 0
  fi
  if [ -n "$ref" ] && ! [[ "$ref" =~ ^[A-Za-z0-9][A-Za-z0-9._/-]*$ ]]; then
    echo "kmctl_ref must be a kmoot branch or tag name, got '${ref}'"; return 0
  fi
  if [ -n "$run" ] && ! [[ "$run" =~ ^[0-9]+$ ]]; then
    echo "candidate_run must be a workflow run id (digits), got '${run}'"; return 0
  fi
  if [ -n "$run" ] && { [ -n "${CHART_VERSION:-}" ] || [ -n "${CANDIDATE_TAG:-}" ]; }; then
    echo "candidate_run tests the candidate of that run, so chart_version must be empty"; return 0
  fi
  return 0
}

# out NAME VALUE: a step output.
out() { echo "$1=$2" >> "${GITHUB_OUTPUT:-/dev/stdout}"; }

# matrix_json N: {"copy":[1,2,...,N]}
matrix_json() {
  local n="$1" i list=""
  for ((i = 1; i <= n; i++)); do list+="${list:+,}${i}"; done
  echo "{\"copy\":[${list}]}"
}

plan() {
  local err repeat="${REPEAT:-1}" ref="${KMCTL_REF:-}" candidate=false measure=false scaffold=false
  err="$(inputs_error)"
  if [ -n "$err" ]; then echo "quickstart: invalid input: ${err}" >&2; return 1; fi
  [ -n "$repeat" ] || repeat=1
  repeat=$((10#$repeat))
  if [ -n "${CANDIDATE_TAG:-}" ] || [ -n "${CANDIDATE_RUN:-}" ]; then candidate=true; fi
  if [ "$repeat" -gt 1 ] || [ -n "$ref" ]; then measure=true; fi
  if [ "$candidate" = true ] || [ -n "$ref" ]; then scaffold=true; fi
  out matrix "$(matrix_json "$repeat")"
  out repeat "$repeat"
  out candidate "$candidate"
  out measure "$measure"
  out scaffold "$scaffold"
}

# reason_of LOG: the one line the scaffolded-crew check printed for a failure: the count of
# real and invented pods when it got that far, else its last message.
reason_of() {
  local log="$1" line=""
  if [ -f "$log" ]; then
    line="$(grep -E '^named [0-9]+ real pod' "$log" | tail -n 1 || true)"
    [ -n "$line" ] || line="$(grep -E '^scaffolded-crew: ' "$log" | grep -v 'PASS' | tail -n 1 | sed 's/^scaffolded-crew: //' || true)"
  fi
  [ -n "$line" ] || line="the scaffolded-crew check failed and printed no reason"
  # One line, no tabs: the verdict is a tab separated record.
  tr -d '\r' <<<"$line" | tr '\t' ' ' | cut -c1-300
}

# verdict: "COPY<TAB>PASS|FAIL<TAB>SUBJECT<TAB>REASON". The verdict is the scaffolded-crew
# check's; a copy whose quickstart or kmoot build did not finish has no verdict from the
# check and counts as a failure with that reason.
verdict() {
  local copy="${COPY:?COPY required}" subject="${SUBJECT:-}" result=PASS reason=""
  if [ "${QUICKSTART:-}" != success ]; then
    result=FAIL reason="the quickstart did not complete (${QUICKSTART:-no outcome}), so the scaffolded-crew check did not run"
  elif [ "${WANT_SCAFFOLD:-false}" != true ]; then
    reason="quickstart only, no scaffolded-crew check"
  elif [ "${BUILD:-}" != success ]; then
    result=FAIL reason="kmoot could not be built (${BUILD:-no outcome})"
  elif [ "${SCAFFOLD:-}" = failure ]; then
    result=FAIL reason="$(reason_of "${LOG:-/nonexistent}")"
  elif [ "${SCAFFOLD:-}" != success ]; then
    result=FAIL reason="the scaffolded-crew check did not run (${SCAFFOLD:-no outcome})"
  fi
  printf '%s\t%s\t%s\t%s\n' "$copy" "$result" "$subject" "$reason"
}

# tally VERDICT_DIR: the run summary. An invalid input fails; a failing copy does not.
tally() {
  local dir="$1" err repeat="${REPEAT:-1}" ref="${KMCTL_REF:-}" source passes=0 fails=0 subject="" i
  local all="" failing="" line copy result subj reason
  [ -n "$repeat" ] || repeat=1
  err="$(inputs_error)"
  if [ -n "$err" ]; then
    printf '### Quickstart measurement\n\nInvalid input: %s\n' "$err"
    return 1
  fi
  repeat=$((10#$repeat))
  if [ -n "${CANDIDATE_RUN:-}" ]; then source="the candidate of run ${CANDIDATE_RUN}"
  elif [ -n "${CANDIDATE_TAG:-}" ]; then source="the release candidate ${CANDIDATE_TAG}"
  elif [ "${REHEARSAL:-}" = true ]; then source="the rehearsal of the released path on the candidate ${CHART_VERSION:-}"
  else source="the published chart"; fi
  all="$(cat "$dir"/*.tsv 2>/dev/null | sort -n || true)"
  for ((i = 1; i <= repeat; i++)); do
    line="$(awk -F'\t' -v c="$i" '$1 == c' <<<"$all" | head -n 1)"
    if [ -z "$line" ]; then
      line="$(printf '%s\tFAIL\t\tno verdict: the copy was cancelled, timed out or never started' "$i")"
    fi
    # cut, not read: a tab is whitespace to read, which would swallow an empty field.
    copy="$(cut -f1 <<<"$line")" result="$(cut -f2 <<<"$line")" subj="$(cut -f3 <<<"$line")" reason="$(cut -f4 <<<"$line")"
    [ -n "$subject" ] || subject="$subj"
    if [ "$result" = PASS ]; then passes=$((passes + 1)); else
      fails=$((fails + 1)); failing+="- copy ${copy}: ${reason}"$'\n'
    fi
  done
  printf '### Quickstart measurement\n\n'
  printf '| | |\n|---|---|\n'
  printf '| kmoot ref | %s |\n' "${ref:-$([ "${CANDIDATE_TAG:-}${CANDIDATE_RUN:-}" ] && echo 'the newest kmoot release candidate' || echo 'none, no scaffolded-crew check')}"
  printf '| tested | %s (%s) |\n' "${subject:-unknown}" "$source"
  printf '| repeat | %s |\n| passes | %s |\n| fails | %s |\n' "$repeat" "$passes" "$fails"
  if [ -n "$failing" ]; then printf '\nFailing copies:\n\n%s' "$failing"; fi
}

# verdicts VERDICT_DIR: the verdict of every copy as RESULT:SUBJECT, joined by "|", in copy order.
# Empty when no copy wrote a verdict, so a caller that needs a pass can tell a run that never ran.
verdicts() {
  local dir="$1"
  cat "$dir"/*.tsv 2>/dev/null | sort -n | awk -F'\t' '{ printf "%s%s:%s", (NR > 1 ? "|" : ""), $2, $3 } END { if (NR > 0) print "" }' || true
}

main() {
  case "${1:-}" in
    plan) plan ;;
    verdict) verdict ;;
    tally) tally "${2:?usage: quickstart-measure.sh tally VERDICT_DIR}" ;;
    verdicts) verdicts "${2:?usage: quickstart-measure.sh verdicts VERDICT_DIR}" ;;
    *) echo "usage: quickstart-measure.sh plan|verdict|tally VERDICT_DIR|verdicts VERDICT_DIR" >&2; return 64 ;;
  esac
}

if [ "${BASH_SOURCE[0]}" = "$0" ]; then
  main "$@"
fi
