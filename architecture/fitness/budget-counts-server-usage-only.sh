#!/usr/bin/env bash
# Rule: budget-counts-server-usage-only
# ADL: NEVER [budget-counts-server-usage-only] a Moot's token budget counts a token that its model server did not report, so no estimate, characters-per-token ratio or tokenizer count reaches the meter
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: arch_read_production_code over ChatService and the placement budget meter files, judged by awk, sed and grep.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init budget-counts-server-usage-only "${1:-}"

chat_path='agent-runtime/src/main/java/ai/kubemoot/agent/chat/ChatService.java'
meter_dir='placement-service/src/main/java/ai/kubemoot/placement'

code=""
if ! code="$(arch_read_production_code)"; then code=""; fi

# usage-from-estimate: reportedUsage of ChatService builds the usage from its two counts and nothing else.
chat="$(grep -F "./${chat_path}:" <<<"${code}" | sed -E 's/^[^:]+:[0-9]+://' || true)"
sig="$(grep -E 'CallUsage[[:space:]]+reportedUsage\(' <<<"${chat}" | head -n 1 || true)"
body="$(awk '/CallUsage[[:space:]]+reportedUsage\(/ { on = 1; next } on && /^    }/ { exit } on { print }' <<<"${chat}")"
if [ -z "${sig}" ] || [ -z "${body}" ]; then
  arch_fail usage-from-estimate "reportedUsage is not in ${chat_path}, so the usage cannot be checked"
else
  params="$(sed -E 's/.*reportedUsage\(long ([A-Za-z]+), long ([A-Za-z]+)\).*/\1 \2/' <<<"${sig}")"
  first="${params%% *}"
  second="${params##* }"
  rest="$(sed -E "s/[[:space:]]+//g; s/^returnnew(ai\.kubemoot\.agent\.modelserver\.)?CallUsage\(${first},${second}\);\$//" <<<"${body}" | grep -v '^$' || true)"
  if [ -n "${rest}" ]; then
    arch_fail usage-from-estimate "reportedUsage in ${chat_path} builds the usage from more than its two counts (${first}, ${second}): ${rest}"
  fi
fi

# meter-estimates: the budget meter files name no estimate, ratio, tokenizer, or length of text.
for f in MootBudgetLedger MootBudgetMeter; do
  path="${meter_dir}/${f}.java"
  text="$(grep -F "./${path}:" <<<"${code}" || true)"
  if [ -z "${text}" ]; then
    arch_fail meter-estimates "${path} is not in the tree, so the budget meter cannot be checked"
    continue
  fi
  hits="$(grep -iE 'charsPerToken|tokenizer|estimat|ratio|PromptSize|\.length\(\)' <<<"${text}" || true)"
  while IFS= read -r line; do
    [ -n "${line}" ] && arch_fail meter-estimates "the budget meter counts text or estimates: ${line}"
  done <<<"${hits}"
done
arch_done
