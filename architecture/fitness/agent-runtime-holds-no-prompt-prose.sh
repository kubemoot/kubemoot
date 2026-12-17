#!/usr/bin/env bash
# Rule: agent-runtime-holds-no-prompt-prose
# ADL: NEVER [agent-runtime-holds-no-prompt-prose] production code of the agent runtime holds instruction prose for a model: behavior text comes from the prompt files the operator writes from the base, Moot, crew and agent layers, and the code holds only protocol facts and answer formats
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: arch_read_production_code for the evidence, an awk scan that splits each Java line into its string literals, and awk and grep that judge the literals.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init agent-runtime-holds-no-prompt-prose "${1:-}"

# literals: reads ./path:line:text lines and prints one line per string literal: path:line, TAB, flags, TAB, the literal.
# Flags: p = the line is for people (a person-facing comment, an exception, a log line, a metric description),
# c = the line is part of an MCP tool contract. A text block line counts as one literal.
literals() {
  awk '
    function reset() { tb = 0 }
    function emit(lit) { printf "%s:%s\t%s%s\t%s\n", path, num, pf ? "p" : "-", ct ? "c" : "-", lit }
    function scan(text,    k, c, inq, lit, n, comment) {
      inq = 0; n = 0; comment = ""
      for (k = 1; k <= length(text); k++) {
        c = substr(text, k, 1)
        if (inq) {
          if (c == "\\") { lit = lit substr(text, k, 2); k++ }
          else if (c == "\"") { inq = 0; lits[++n] = lit }
          else lit = lit c
        } else if (c == "\"") { inq = 1; lit = "" }
        else if (c == "/" && substr(text, k + 1, 1) == "/") { comment = substr(text, k); break }
      }
      pf = (comment ~ /person-facing/) || (text ~ /new [A-Za-z.]*(Exception|Error)\(/) ||
        (text ~ /(log|LOG|logger|LOGGER|Log)\.[a-z]+\(/) || (text ~ /\.description\(/)
      ct = (text ~ /@Tool\(|@P\(|@ToolParam|description[ ]*=|\.description\(|addParameter/)
      for (k = 1; k <= n; k++) emit(lits[k])
    }
    {
      i = index($0, ":"); p = substr($0, 1, i - 1); rest = substr($0, i + 1)
      j = index(rest, ":"); num = substr(rest, 1, j - 1); text = substr(rest, j + 1)
      if (p != path) { path = p; reset() }
      if (tb) {
        pf = (text ~ /person-facing/); ct = 0
        if (index(text, "\"\"\"") > 0) { tb = 0; sub(/".*$/, "", text) }
        sub(/^[ \t]+/, "", text)
        emit(text)
      } else if (text ~ /"""[ \t]*$/) { tb = 1 }
      else scan(text)
    }'
}

# in_runtime: the lines of the agent runtime's Java files, on stdin.
in_runtime() { grep -E '^\./agent-runtime/[^:]*\.java:' || true; }

# runtime_literals <file-regex>: the literals of the agent runtime's Java lines whose path matches the regex.
runtime_literals() { in_runtime <<<"${code}" | grep -E "^${1}" | literals; }

# Every production line, read once; an empty tree has nothing to read.
if ! code="$(arch_read_production_code)"; then code=""; fi
promptfiles="$(grep -c '^\./[^:]*/PromptFiles\.java:' <<<"${code}" || true)"

# agent-runtime-holds-no-prompt-prose/nothing-read: no PromptFiles.java, so nothing was checked and no other case is judged.
if [ "${promptfiles:-0}" -eq 0 ]; then
  arch_fail nothing-read "the tree holds no PromptFiles.java, the reader of the prompt files, so nothing was checked"
  arch_done
fi

all="$(runtime_literals '\./' )"

# agent-runtime-holds-no-prompt-prose/adl-statement-in-code: a string that opens with ASSERT, NEVER, ALWAYS or WHEN.
# (protocol-facts-allowed: AGREE, CONCERN and BLOCK, markers and field names are not matched by this pattern.)
report() {
  local kase="$1" what="$2" line
  while IFS= read -r line; do
    [ -n "${line}" ] && arch_fail "${kase}" "${what}: ${line}"
  done
}
report adl-statement-in-code "a string is an ADL statement for a model" < <(
  awk -F'\t' '$3 ~ /^[ ]*(ASSERT|NEVER|ALWAYS|WHEN)([^A-Za-z0-9_]|$)/ { print $1 " " $3 }' <<<"${all}")

# agent-runtime-holds-no-prompt-prose/instruction-sentence-in-code: a string holding one of the named phrases.
phrases='respond in json only|respond with one json object|reply with exactly|do not explain your reasoning|answer from what you have|(call|try|ask|request|retry|run).*again.*(narrower|filter)|again with (a )?(narrower|filter)'
report instruction-sentence-in-code "a string is a sentence addressed to a model" < <(
  awk -F'\t' -v re="${phrases}" 'tolower($3) ~ re { print $1 " " $3 }' <<<"${all}")

# agent-runtime-holds-no-prompt-prose/missing-file-answered-with-text: a catch clause whose caught type is PromptFileException.
while IFS= read -r line; do
  [ -n "${line}" ] && arch_fail missing-file-answered-with-text "a catch clause catches PromptFileException: ${line}"
done < <(in_runtime <<<"${code}" | grep -E 'catch[[:space:]]*\([^)]*\bPromptFileException\b' || true)

# agent-runtime-holds-no-prompt-prose/protocol-facts-allowed: allowance, never failed on.

# agent-runtime-holds-no-prompt-prose/second-person-sentence-in-code: a string that says you or your.
# Not judged: a person-facing line (person-facing-allowed) and an MCP tool contract line (mcp-tool-contract-allowed).
report second-person-sentence-in-code "a string speaks to its reader as you or your" < <(
  awk -F'\t' '$2 == "--" && tolower($3) ~ /(^|[^a-z0-9_])(you|your)([^a-z0-9_]|$)/ { print $1 " " $3 }' <<<"${all}")

# agent-runtime-holds-no-prompt-prose/sentence-in-model-text-builder: four or more words in a string of a model-text-builders file.
# Not judged: a person-facing line (person-facing-allowed). A placeholder such as %s is not a word.
builders="$(arch_statements | awk -F'\t' '$3 == "DEFINE" && $5 ~ /^DEFINE FILES model-text-builders AS / { sub(/^DEFINE FILES model-text-builders AS /, "", $5); print $5 }' | tr ' ' '\n' | sed -e '/^$/d' -e 's#^#./#')"
for f in ${builders}; do
  report sentence-in-model-text-builder "a string of four or more words in ${f}" < <(
    runtime_literals "${f//./[.]}" |
      awk -F'\t' '$2 ~ /^p/ { next } { s = $3; gsub(/%[-0-9.$]*[a-zA-Z]|[{][^}]*[}]/, " ", s); n = 0; m = split(s, w, /[ \t]+/);
        for (i = 1; i <= m; i++) if (w[i] ~ /[A-Za-z]/) n++; if (n >= 4) print $1 " " $3 }')
done

# agent-runtime-holds-no-prompt-prose/person-facing-allowed: allowance honored above, in the cases second-person-sentence-in-code and sentence-in-model-text-builder.
# agent-runtime-holds-no-prompt-prose/mcp-tool-contract-allowed: allowance honored above, in the case second-person-sentence-in-code.
arch_done
