#!/usr/bin/env bash
# Rule: model-call-never-uses-default-name
# ADL: NEVER [model-call-never-uses-default-name] a model call uses a configured default model name: the agent-runtime ships no model name in its defaults (kubemoot.model.model and the chat model id are bound by the operator or stay "unset"), the configured name is read in one place (ChatService.configuredModel) and a call takes its model from boundModel, which reads placement over the models the servers offer, never the configured name on its own
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: a small script (sed and awk over the sources).
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init model-call-never-uses-default-name "${1:-}"
props=agent-runtime/src/main/resources/application.properties
svc=agent-runtime/src/main/java/ai/kubemoot/agent/chat/ChatService.java
avail=placement-core/src/main/java/ai/kubemoot/agent/modelserver/AvailableModels.java
# The classes that report which model an agent is configured with (a label on a signal or a response); none of them makes a call.
reporters='/(DiscussionSubscriber|DiscussionOrchestrator|AgentHeartbeatService|ChatController)\.java:'
# body <file> <name>: every method of the name (its overloads), each from its signature line to the line that closes at its indent.
body() { awk -v n="$2" '$0 ~ "^    (private |static |public )*[A-Za-z<>.\\[\\]]+ " n "\\(" {p=1} p {print} p && /^    }/ {p=0}' "$1"; }

# 1. No model name in the defaults: what follows the last colon of a \${NAME:default} is empty or "unset".
if [ ! -f "${props}" ]; then
  arch_fail "${props} is missing: nothing says what the runtime defaults to"
else
  while IFS= read -r line; do
    key="${line%%=*}"
    default="$(sed -E 's/^[^=]*=//; s/\$\{[A-Za-z0-9_]+://g; s/\}//g; s/[[:space:]]+$//' <<<"${line}")"
    case "${default}" in
      ''|unset) ;;
      *) arch_fail "${props}: ${key} defaults to the model name '${default}': a call would ask a server for a model it may not have" ;;
    esac
  done < <(grep -E '^(kubemoot\.model\.model|kubemoot\.triage-model\.model-id|quarkus\.langchain4j\.[a-z-]+\.chat-model\.model-id)=' "${props}")
  grep -qE '^quarkus\.langchain4j\.[a-z-]+\.chat-model\.model-id=' "${props}" ||
    arch_fail "${props} no longer sets the chat model id: the check of its default would pass on nothing"
fi

# 2. The configured name is read in one place, and no other class of the runtime reads it to make a call.
if [ ! -f "${svc}" ]; then
  arch_fail "${svc} is missing: nothing says where a call's model comes from"
else
  reads="$(grep -nE 'properties\.model\(\)\.model\(\)' "${svc}" | grep -vE '^[0-9]+:[[:space:]]*(//|\*)' || true)"
  n="$(grep -c . <<<"${reads}")"
  if [ -z "${reads}" ] || [ "${n}" -ne 1 ] || ! grep -qF 'properties.model().model()' <<<"$(body "${svc}" configuredModel)"; then
    arch_fail "ChatService reads properties.model().model() outside configuredModel (${n} reads): a call could use the configured name on its own"
  fi
  grep -qF 'AvailableModels.bound(' <<<"$(body "${svc}" boundModel)" ||
    arch_fail "ChatService.boundModel does not take the model from AvailableModels.bound, the servers' offer"
  grep -qE 'new MullingPick\(chatModel' "${svc}" &&
    arch_fail "ChatService builds a pick on the injected chatModel, whose model is the default: a pick is built for the model named (staticPick)"
  grep -qF 'isDeclared(' <<<"$(body "${svc}" staticPick)" ||
    arch_fail "ChatService.staticPick does not refuse a call when no model is bound and none is offered"
  grep -qF 'boundModel(' <<<"$(body "${svc}" pickMullingChatModel)" ||
    arch_fail "pickMullingChatModel does not place the call by boundModel"
fi
[ -f "${avail}" ] || arch_fail "${avail} is missing: nothing chooses a model from what the servers offer"

# 3. No other class reads the configured name (the reporters excepted).
others="$(arch_scan 'properties\.model\(\)\.model\(\)|\.model\(\)\.model\(\)' "${reporters}|chat/ChatService\.java:" drop '*.java')"
while IFS= read -r hit; do
  [ -n "${hit}" ] && arch_fail "${hit} reads the configured model name: a call's model comes from placement (ChatService.boundModel)"
done <<<"${others}"
arch_done
