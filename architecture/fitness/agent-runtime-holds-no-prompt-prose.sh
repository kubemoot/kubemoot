#!/usr/bin/env bash
# Rule: agent-runtime-holds-no-prompt-prose
# ADL: NEVER [agent-runtime-holds-no-prompt-prose] production code of the agent runtime holds instruction prose for a model: behavior text comes from the prompt files the operator writes from the base, Moot, crew and agent layers, and the code holds only protocol facts and answer formats
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: arch_read_production_code over the agent runtime's Java, judged by grep.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init agent-runtime-holds-no-prompt-prose "${1:-}"

runtime_java='^\./agent-runtime/src/main/java/'

# A finding of one case: each agent runtime line of the code ($2) that matches the pattern ($3) is reported, with what it does ($4).
report() {
  local case_id="$1" code="$2" pattern="$3" what="$4" found line
  found="$(grep -E "${runtime_java}" <<<"${code}" | grep -E "${pattern}" || true)"
  while IFS= read -r line; do
    [ -n "${line}" ] || continue
    arch_fail "${case_id}" "${line%%:*} ${what}: ${line#*:*:}"
  done <<<"${found}"
}

# A line of the agent runtime that is judged: not a comment, and not what is for people (a log line, an exception, a metric description, a line marked person-facing).
judged() {
  grep -E "${runtime_java}" <<<"$1" \
    | grep -vE '^[^:]+:[0-9]+:[[:space:]]*(//|\*|/\*)' \
    | grep -vE 'person-facing|[Ll]og\.|LOG\.|logger\.|\.(warn|info|debug|error|trace)\(|throw new |Exception\(|\.description\(' || true
}

# A finding of one case among the judged lines ($2) of the files matching the path pattern ($3): each line that matches the string pattern ($4) is reported, with what it does ($5).
report_judged() {
  local case_id="$1" code="$2" files="$3" pattern="$4" what="$5" found line
  found="$(judged "${code}" | grep -E "${files}" | grep -E "${pattern}" || true)"
  while IFS= read -r line; do
    [ -n "${line}" ] || continue
    arch_fail "${case_id}" "${line%%:*} ${what}: ${line#*:*:}"
  done <<<"${found}"
}

if ! code="$(arch_read_production_code)"; then
  arch_fail nothing-read "the tree holds no production code, so nothing was checked"
else
  # agent-runtime-holds-no-prompt-prose/nothing-read: without the reader of the prompt files there is nothing to hold the words.
  if [ "$(grep -cE "${runtime_java}.*final class PromptFiles" <<<"${code}")" -eq 0 ]; then
    arch_fail nothing-read "no PromptFiles.java is in the agent runtime, so nothing was checked"
  fi
  # agent-runtime-holds-no-prompt-prose/adl-statement-in-code: a string that opens with an ADL keyword.
  report adl-statement-in-code "${code}" '"(ASSERT|NEVER|ALWAYS) |"WHEN [^"]* THEN ' "holds an ADL statement for a model"
  # agent-runtime-holds-no-prompt-prose/instruction-sentence-in-code: a string that tells a model what to do.
  report instruction-sentence-in-code "${code}" '"[^"]*(Respond in JSON only|respond with one JSON object|Reply with EXACTLY|Do not explain your reasoning|answer from what you have|again with a (narrower|filter))' "holds a sentence addressed to a model"
  # agent-runtime-holds-no-prompt-prose/missing-file-answered-with-text: the error of a missing file is caught.
  # agent-runtime-holds-no-prompt-prose/protocol-facts-allowed: markers, types, field names, verdict words and data labels match none of the patterns above, so they are honored.
  # agent-runtime-holds-no-prompt-prose/second-person-sentence-in-code: a string that speaks to its reader as you or your.
  # agent-runtime-holds-no-prompt-prose/person-facing-allowed: judged() leaves out log lines, exceptions, metric descriptions and lines marked person-facing.
  report_judged second-person-sentence-in-code "${code}" '.' '"[^"]*\b([Yy]ou|[Yy]our)\b[^"]*"' "holds a sentence that speaks to its reader"
  # agent-runtime-holds-no-prompt-prose/sentence-in-model-text-builder: a string of four or more words in a file that builds model text.
  report_judged sentence-in-model-text-builder "${code}" '/(TurnContext|ToolResultStandIn|TablePreview|ToolResultCompaction|ToolResultBudget|CallManifest|ToolCallLedger|SkillBodyLoader)\.java:' '"[^"]*[A-Za-z]+( +[^" ]+){3,}[^"]*"' "holds words a prompt file must hold"
  report missing-file-answered-with-text "${code}" 'catch \((final )?([a-z.]+\.)?PromptFileException' "catches the error of a missing prompt file"
fi
arch_done
