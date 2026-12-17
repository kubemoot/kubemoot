#!/usr/bin/env bash
# Rule: agent-runtime-holds-no-prompt-prose
# ADL: NEVER [agent-runtime-holds-no-prompt-prose] production code of the agent runtime holds instruction prose for a model: behavior text comes from the prompt files the operator writes from the base, Moot, crew and agent layers, and the code holds only protocol facts and answer formats
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: arch_read_production_code for the evidence, grep and awk over the string literals of the agent runtime's Java lines; the model-text-builders file list is read from the DEFINE FILES line of adl/.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init agent-runtime-holds-no-prompt-prose "${1:-}"

# Lines that are for people, or that are the tool contract: exempt from the second-person and builder cases.
# (person-facing-allowed, mcp-tool-contract-allowed)
people_or_contract='person-facing|(Exception|Error)\(|throw |(^|[^a-z])(log|logger)\.(trace|debug|info|warn|error|fatal)|description|@Tool'

# strings <mode> <regex> <case-sensitive 0|1>: lines whose string literals match (mode m) or hold four or more words (mode w).
strings() {
  awk -v mode="$1" -v re="$2" -v cs="$3" '
    function words(s,   n, i, k, t, c) {
      n = split(s, k, /[[:space:]]+/); c = 0
      for (i = 1; i <= n; i++) {
        t = k[i]; gsub(/^[^A-Za-z%]+|[^A-Za-z]+$/, "", t)
        if (t ~ /^[A-Za-z][A-Za-z'"'"'-]*$/) c++
      }
      return c
    }
    function hit(s) {
      if (mode == "w") return words(s) >= 4
      if (cs == "0") s = tolower(s)
      return s ~ re
    }
    {
      line = $0; t = line; sub(/^[^:]*:[0-9]+:/, "", t)
      while (match(t, /"([^"\\]|\\.)*"/)) {
        s = substr(t, RSTART + 1, RLENGTH - 2); t = substr(t, RSTART + RLENGTH)
        if (hit(s)) { print line; next }
      }
    }'
}

# report <case> <message> <lines>: one failure per line.
report() {
  local case="$1" msg="$2" line
  while IFS= read -r line; do
    [ -n "${line}" ] && arch_fail "${case}" "${msg}: ${line}"
  done <<<"$3"
}

# nothing-read: the tree holds no PromptFiles.java, so nothing was checked and no other case is judged.
reader="$(find . -name PromptFiles.java -not -path './architecture/*' -not -path '*/node_modules/*' -not -path '*/build/*' 2>/dev/null)"
if [ -z "${reader}" ]; then
  arch_fail nothing-read "the tree holds no PromptFiles.java, so nothing was checked"
  arch_done
  exit 0
fi
if ! all="$(arch_read_production_code)"; then
  arch_fail nothing-read "the tree holds no production code, so nothing was checked"
  arch_done
  exit 0
fi
code="$(grep -E '^\./agent-runtime/[^:]*\.java:' <<<"${all}" || true)"

# adl-statement-in-code: a string that opens with ASSERT, NEVER, ALWAYS or WHEN (also a text block line that does).
adl_re='^[[:space:]]*(ASSERT|NEVER|ALWAYS|WHEN)([[:space:]]|$)'
hits="$(strings m "${adl_re}" 1 <<<"${code}")"
block="$(grep -E '^[^:]*:[0-9]+:[[:space:]]*(ASSERT|NEVER|ALWAYS|WHEN)[[:space:]]+[a-z]' <<<"${code}" || true)"
report adl-statement-in-code "a string is an ADL statement for a model" "${hits}"
report adl-statement-in-code "a text block line is an ADL statement for a model" "${block}"

# instruction-sentence-in-code: one of the named instruction phrases in a string; no other string is judged here.
phrases='respond in json only|respond with one json object|reply with exactly|do not explain your reasoning|answer from what you have|(call|try|ask)[^"]* again[^"]*(narrower|filter)'
hits="$(strings m "${phrases}" 0 <<<"${code}")"
report instruction-sentence-in-code "a string instructs a model" "${hits}"

# missing-file-answered-with-text: a catch clause that catches PromptFileException.
hits="$(grep -E 'catch[[:space:]]*\([^)]*PromptFileException' <<<"${code}" || true)"
report missing-file-answered-with-text "a catch clause answers a missing prompt file" "${hits}"

# protocol-facts-allowed: markers, message types, field names, AGREE, CONCERN, BLOCK and data labels are not prose. Honored: nothing is failed on them.

# second-person-sentence-in-code: a string that says you or your. person-facing-allowed and mcp-tool-contract-allowed lines are not judged.
judged="$(grep -viE "${people_or_contract}" <<<"${code}" || true)"
hits="$(strings m '(^|[^a-z])(you|your)([^a-z]|$)' 0 <<<"${judged}")"
report second-person-sentence-in-code "a string speaks to a model as you" "${hits}"

# sentence-in-model-text-builder: a string of four or more words in a file of model-text-builders (the DEFINE FILES line of adl/).
builders="$(awk '
  /^DEFINE FILES model-text-builders AS/ { on = 1; sub(/^.* AS /, ""); print; next }
  on && /^[[:space:]]/ { print; next }
  { on = 0 }' "${ARCH_DIR}"/adl/*.adl | tr -s '[:space:]' '\n' | sed '/^$/d')"
while IFS= read -r file; do
  [ -n "${file}" ] || continue
  own="$(grep -F "./${file}:" <<<"${judged}" || true)"
  hits="$(strings w '' 1 <<<"${own}")"
  report sentence-in-model-text-builder "a model text builder holds a sentence" "${hits}"
done <<<"${builders}"

# person-facing-allowed and mcp-tool-contract-allowed: honored above, in the exemption of the cases they narrow.
arch_done
