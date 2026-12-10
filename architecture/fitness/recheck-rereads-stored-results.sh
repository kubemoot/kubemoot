#!/usr/bin/env bash
# Rule: recheck-rereads-stored-results
# ADL: ASSERT [recheck-rereads-stored-results] a recheck turn gives the agent the stored result of its earlier call with the same tool and the same arguments in the thread and does not run the tool again; a call with other arguments, and a call whose stored result is missing, expired, cut or a tool error, runs the tool
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: awk over the bodies of the named Java methods, read through arch_read_production_code and judged with grep.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init recheck-rereads-stored-results "${1:-}"
sub=agent-runtime/src/main/java/ai/kubemoot/agent/nats/DiscussionSubscriber.java
chat=agent-runtime/src/main/java/ai/kubemoot/agent/chat/ChatService.java
code=""
BODY=""
if ! code="$(arch_read_production_code)"; then code=""; fi

# file_lines <path>: the non-comment lines of one production file, without the path and line prefix.
file_lines() { awk -v p="./$1:" 'index($0, p) == 1' <<<"${code}" | sed -E 's/^[^:]*:[0-9]+://'; }

# body_of <path> <method>: the method from its signature to the closing brace at four spaces.
body_of() {
  file_lines "$1" | awk -v re="^    [^ ].*[[:space:]]$2[(]" '$0 ~ re { on = 1 } on { print } on && /^    }$/ { on = 0 }'
}

# need <case> <path> <method>: sets BODY, or fails the case naming what is missing and returns 1.
need() {
  BODY="$(body_of "$2" "$3")"
  [ -n "${BODY}" ] && return 0
  if [ -z "$(file_lines "$2")" ]; then
    arch_fail "$1" "$2 is missing, so $3 cannot be checked"
  else
    arch_fail "$1" "$2 has no method $3, so nothing can be checked"
  fi
  return 1
}

# recheck-rereads-stored-results/scope-unbound
if need scope-unbound "${sub}" recheckAndRespond; then
  grep -qE 'RecheckScope\.bind\(' <<<"${BODY}" || arch_fail scope-unbound "${sub}: recheckAndRespond runs the recheck turn without binding a RecheckScope"
fi

# recheck-rereads-stored-results/store-unasked
if need store-unasked "${chat}" executeToolCall; then
  grep -qE 'storedForRecheck\(' <<<"${BODY}" || arch_fail store-unasked "${chat}: executeToolCall runs the tool without asking storedForRecheck for the stored result first"
fi

# recheck-rereads-stored-results/scope-ignored
# recheck-rereads-stored-results/other-arguments: the lookup is by the tool's name and its arguments, so other arguments find nothing and the tool runs.
if need scope-ignored "${chat}" storedForRecheck; then
  grep -qE 'RecheckScope\.active\(' <<<"${BODY}" || arch_fail scope-ignored "${chat}: storedForRecheck looks up a stored result without testing RecheckScope.active"
  grep -qE 'storedResult\(.*\.name\(\).*\.arguments\(\)' <<<"${BODY}" || arch_fail other-arguments "${chat}: storedForRecheck does not look the stored result up by both the tool's name and its arguments"
fi
arch_done
