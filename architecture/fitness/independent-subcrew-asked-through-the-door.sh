#!/usr/bin/env bash
# Rule: independent-subcrew-asked-through-the-door
# ADL: ASSERT [independent-subcrew-asked-through-the-door] the parent crew reaches its independent sub-crew only by the Moot's door, as a peer call that carries the thread and the conversation, because the door checks the thread, the person's access and the lineage's limits
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: arch_read_production_code over the recruit flow and the DiscussionOrchestrator of the agent runtime, judged by awk and grep.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init independent-subcrew-asked-through-the-door "${1:-}"

code=""
if ! code="$(arch_read_production_code)"; then code=""; fi

flow_path='agent-runtime/src/main/java/ai/kubemoot/agent/nats/RecruitFlow.java'
orch_path='agent-runtime/src/main/java/ai/kubemoot/agent/nats/DiscussionOrchestrator.java'
flow="$(grep -F "./${flow_path}:" <<<"${code}" | sed -E 's/^[^:]+:[0-9]+://' || true)"
orch="$(grep -F "./${orch_path}:" <<<"${code}" | sed -E 's/^[^:]+:[0-9]+://' || true)"

# independent-subcrew-asked-through-the-door/nothing-read: with no recruit flow file in the tree nothing was checked, and the other cases are not judged.
if [ -z "${flow}" ]; then
  arch_fail nothing-read "the tree holds no ${flow_path}, so nothing can be checked"
  arch_done
  exit $?
fi

# publishes-to-the-subcrew-directly: the recruit flow publishes to the bus or builds another crew's scope.
if [ "$(grep -cE '\.publish\(|[jJ]etStream|new CrewScope\(|CrewScope\.of\(|[dD]iscussSubject|[lL]ifecycleSubject' <<<"${flow}" || true)" -gt 0 ]; then
  arch_fail publishes-to-the-subcrew-directly "${flow_path} publishes to the bus or builds the scope of another crew"
fi

# brief_body: the lines of briefSubcrew in the orchestrator, up to its closing brace.
brief_body() { awk '/void briefSubcrew\(/ { on = 1 } on { print } on && /^    }$/ { exit }' <<<"${orch}"; }
brief="$(brief_body)"

# independent-subcrew-asked-through-the-door/brief-skips-the-door: briefSubcrew calls the ask_crew tool and nothing else.
if [ -z "${brief}" ] || [ "$(grep -c '"ask_crew"' <<<"${brief}" || true)" -eq 0 ]; then
  arch_fail brief-skips-the-door "briefSubcrew in ${orch_path} does not brief the sub-crew with the ask_crew tool"
elif [ "$(grep -cE '\.publish\(' <<<"${brief}" || true)" -gt 0 ]; then
  arch_fail brief-skips-the-door "briefSubcrew in ${orch_path} also publishes to the bus"
fi
arch_done
