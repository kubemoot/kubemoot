#!/usr/bin/env bash
# Rule: budget-counts-server-usage-only
# ADL: NEVER [budget-counts-server-usage-only] a Moot's token budget counts a token that its model server did not report, so no estimate, characters-per-token ratio or tokenizer count reaches the meter
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: arch_read_production_code over ChatService, the budget meter and the budget ledger, judged by awk and grep.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init budget-counts-server-usage-only "${1:-}"

chat_path='agent-runtime/src/main/java/ai/kubemoot/agent/chat/ChatService.java'
meter_path='placement-service/src/main/java/ai/kubemoot/placement/MootBudgetMeter.java'
ledger_path='placement-service/src/main/java/ai/kubemoot/placement/MootBudgetLedger.java'

code=""
if ! code="$(arch_read_production_code)"; then code=""; fi

# file_text <path>: the production lines of one file with the path and line number cut off.
file_text() { grep -F "./$1:" <<<"${code}" | sed -E 's/^[^:]+:[0-9]+://' || true; }

chat="$(file_text "${chat_path}")"
meter="$(file_text "${meter_path}")"
ledger="$(file_text "${ledger_path}")"

# budget-counts-server-usage-only/nothing-read: with neither the meter nor the ledger in the tree nothing was checked,
# and the other cases are not judged.
if [ -z "${meter}" ] && [ -z "${ledger}" ]; then
  arch_fail nothing-read "the tree holds neither ${meter_path} nor ${ledger_path}, so nothing can be checked"
  arch_done
  exit $?
fi

# budget-counts-server-usage-only/usage-from-estimate: reportedUsage of ChatService builds the usage from the two counts it is given and from nothing else.
if [ -z "${chat}" ]; then
  arch_fail usage-from-estimate "${chat_path} is not in the tree, so reportedUsage cannot be checked"
else
  reported="$(awk '/static [A-Za-z]+ reportedUsage\(/ { on = 1 } on { print } on && /^    }$/ { exit }' <<<"${chat}")"
  if [ -z "${reported}" ]; then
    arch_fail usage-from-estimate "reportedUsage is not in ${chat_path}"
  elif grep -qiE 'charsPerToken|PromptSize|estimat|tokeni[sz]er' <<<"${reported}"; then
    arch_fail usage-from-estimate "reportedUsage in ${chat_path} builds the usage from an estimate"
  elif ! grep -qE 'new CallUsage\([[:space:]]*inputTokens,[[:space:]]*outputTokens[[:space:]]*\)' <<<"${reported}"; then
    arch_fail usage-from-estimate "reportedUsage in ${chat_path} does not build the usage from the two counts it is given"
  fi
fi

# budget-counts-server-usage-only/meter-estimates: the meter and the ledger count no token from a ratio, a tokenizer or the length of text.
for pair in "${meter_path}|${meter}" "${ledger_path}|${ledger}"; do
  path="${pair%%|*}"
  text="${pair#*|}"
  [ -n "${text}" ] || continue
  hit="$(grep -iE 'charsPerToken|chars[-_ ]?per[-_ ]?token|tokeni[sz]er|estimat|\.length\(\)|String::length' <<<"${text}" | head -n 1 || true)"
  if [ -n "${hit}" ]; then
    arch_fail meter-estimates "${path} counts a token from an estimate: ${hit}"
  fi
done
arch_done
