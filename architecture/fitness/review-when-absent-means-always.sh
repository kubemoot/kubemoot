#!/usr/bin/env bash
# Rule: review-when-absent-means-always
# ADL: ASSERT [review-when-absent-means-always] the review runs after every evaluation when the archetype's review.when is absent or unknown: the operator sets KUBEMOOT_DISCUSS_REVIEW_WHEN only for a declared value, the review-when setting is parsed with ALWAYS as the value for absent, empty and unknown input (ReviewConvening.when through its shared parse), and the review skip carries its reason
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: awk over the bodies of the named Java and Go functions, read through arch_read_production_code and judged with grep.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init review-when-absent-means-always "${1:-}"
convening=agent-runtime/src/main/java/ai/kubemoot/agent/nats/ReviewConvening.java
orch=agent-runtime/src/main/java/ai/kubemoot/agent/nats/DiscussionOrchestrator.java
envgo=operator/internal/controller/agent_env_review.go
code=""
BODY=""
if ! code="$(arch_read_production_code)"; then code=""; fi

# file_lines <path>: the non-comment lines of one production file, without the path and line prefix.
file_lines() { awk -v p="./$1:" 'index($0, p) == 1' <<<"${code}" | sed -E 's/^[^:]*:[0-9]+://'; }

# java_body <path> <method>: every method of that name, from its signature to the closing brace at four spaces.
java_body() {
  file_lines "$1" | awk -v re="^    [^ ].*[[:space:]]$2[(]" '$0 ~ re { on = 1 } on { print } on && /^    }$/ { on = 0 }'
}

# go_body <path> <func>: the top-level function of that name, from its signature to the closing brace at column 0.
go_body() {
  file_lines "$1" | awk -v re="^func $2[(]" '$0 ~ re { on = 1 } on { print } on && /^}$/ { on = 0 }'
}

# need <case> <path> <java|go> <name>: sets BODY, or fails the case naming what is missing and returns 1.
need() {
  if [ "$3" = go ]; then BODY="$(go_body "$2" "$4")"; else BODY="$(java_body "$2" "$4")"; fi
  [ -n "${BODY}" ] && return 0
  if [ -z "$(file_lines "$2")" ]; then
    arch_fail "$1" "$2 is missing, so $4 cannot be checked"
  else
    arch_fail "$1" "$2 has no $4, so nothing can be checked"
  fi
  return 1
}

# review-when-absent-means-always/absent-skips
# Every parse of the When setting names ALWAYS as its default, and the shared parse hands that default back for empty input.
if need absent-skips "${convening}" java parse; then
  parse_body="${BODY}"
  calls="$(file_lines "${convening}" | tr '\n' ' ' | grep -oE 'parse\(When\.class[^;]*' || true)"
  if [ -z "${calls}" ]; then
    arch_fail absent-skips "${convening} never parses the review-when setting with parse(When.class, ...), so it has no default"
  fi
  while IFS= read -r call; do
    [ -n "${call}" ] || continue
    dflt="$(awk -F, '{ gsub(/[[:space:]]/, "", $3); print $3 }' <<<"${call}")"
    [ "${dflt}" = When.ALWAYS ] || arch_fail absent-skips "${convening}: the review-when setting is parsed with default '${dflt:-none}' instead of When.ALWAYS: ${call%%;*}"
  done <<<"${calls}"
  if need absent-skips "${convening}" java when; then
    grep -qE 'parse\(When\.class' <<<"${BODY}" || arch_fail absent-skips "${convening}: ReviewConvening.when does not go through the shared parse"
  fi
  empty_returns="$(grep -A1 -E 'isEmpty\(\)' <<<"${parse_body}" | grep -E 'return' || true)"
  if [ -n "${empty_returns}" ] && ! grep -qE 'return[[:space:]]+fallback[[:space:]]*;' <<<"${empty_returns}"; then
    arch_fail absent-skips "${convening}: the shared parse does not return its default for an empty value: $(sed -E 's/^[[:space:]]+//' <<<"${empty_returns}" | head -n 1)"
  fi
fi

# review-when-absent-means-always/unknown-skips
# The last return of the shared parse, the one an unknown value reaches, is its default.
if need unknown-skips "${convening}" java parse; then
  last_return="$(grep -E '(^|[^A-Za-z0-9_])return[[:space:]]' <<<"${BODY}" | tail -n 1 | sed -E 's/^[[:space:]]+//')"
  if [ -z "${last_return}" ]; then
    arch_fail unknown-skips "${convening}: the shared parse returns nothing for a value it does not know"
  elif ! grep -qE '^return[[:space:]]+fallback[[:space:]]*;$' <<<"${last_return}"; then
    arch_fail unknown-skips "${convening}: the shared parse returns '${last_return}' for a value it does not know instead of its default"
  fi
fi

# review-when-absent-means-always/operator-sets-default
# The append of KUBEMOOT_DISCUSS_REVIEW_WHEN sits directly under the test that the archetype declares a when.
if need operator-sets-default "${envgo}" go reviewEnvVars; then
  appended="$(grep -nE 'Name:[[:space:]]*envReviewWhen' <<<"${BODY}" || true)"
  if [ -z "${appended}" ]; then
    arch_fail operator-sets-default "${envgo}: reviewEnvVars never sets KUBEMOOT_DISCUSS_REVIEW_WHEN, so a declared value does not reach the runtime"
  else
    at="${appended%%:*}"
    guard="$(sed -n "$((at - 1))p" <<<"${BODY}" | sed -E 's/^[[:space:]]+//')"
    [ "${guard}" = 'if review.When != "" {' ] || arch_fail operator-sets-default "${envgo}: reviewEnvVars sets KUBEMOOT_DISCUSS_REVIEW_WHEN without testing that the archetype declares a when (the line above is '${guard}')"
  fi
fi

# review-when-absent-means-always/skip-without-reason
if need skip-without-reason "${orch}" java skipByReviewWhen; then
  if ! grep -qE 'Optional\.of\(' <<<"${BODY}"; then
    arch_fail skip-without-reason "${orch}: skipByReviewWhen returns no Optional.of(reason), so a skip names no reason"
  fi
  empties="$(grep -E 'Optional\.of\([[:space:]]*(""|null)?[[:space:]]*\)|=[^=]*""|\?[^:]*""|:[[:space:]]*""|null' <<<"${BODY}" || true)"
  while IFS= read -r line; do
    [ -n "${line}" ] && arch_fail skip-without-reason "${orch}: skipByReviewWhen builds a skip with an empty reason: $(sed -E 's/^[[:space:]]+//' <<<"${line}")"
  done <<<"${empties}"
fi
blank_consts="$(file_lines "${orch}" | grep -E '(REVIEW_OFF|NO_DISAGREEMENT)[[:space:]]*=[[:space:]]*("[[:space:]]*"|null)' || true)"
while IFS= read -r line; do
  [ -n "${line}" ] && arch_fail skip-without-reason "${orch}: a review skip reason is empty: $(sed -E 's/^[[:space:]]+//' <<<"${line}")"
done <<<"${blank_consts}"

# review-when-absent-means-always/infrastructure-check-later
# In reasonToSkipReview the infrastructure failure check comes before the reviewWhen decision.
if need infrastructure-check-later "${orch}" java reasonToSkipReview; then
  infra_at="$(grep -nE 'unanimousCause\(|infrastructure_failure' <<<"${BODY}" | head -n 1 | cut -d: -f1)"
  when_at="$(grep -nE 'skipByReviewWhen\(' <<<"${BODY}" | head -n 1 | cut -d: -f1)"
  if [ -z "${infra_at}" ]; then
    arch_fail infrastructure-check-later "${orch}: reasonToSkipReview has no infrastructure failure check"
  elif [ -n "${when_at}" ] && [ "${when_at}" -lt "${infra_at}" ]; then
    arch_fail infrastructure-check-later "${orch}: reasonToSkipReview tests the reviewWhen decision before the infrastructure failure check"
  fi
fi
arch_done
