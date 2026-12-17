#!/usr/bin/env bash
# Rule: archetype-behavior-in-markdown
# ADL: NEVER [archetype-behavior-in-markdown] archetype behavior text lives anywhere but in the archetype's markdown files: the operator's Go code holds no statement for a model, and the chart renders archetype files from the archetypes directory with one template that holds no text of its own
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: arch_read_production_code and arch_read_chart_files, judged by grep and awk.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init archetype-behavior-in-markdown "${1:-}"

operator_code='^\./operator/(internal|cmd)/'
chart_files='^\./operator/chart/[^:]*:'
renderer='./operator/chart/kubemoot-operator/templates/archetypes.yaml'

# Each line of the evidence ($2) is reported under the case ($1), with what it does ($3).
report_lines() {
  local case_id="$1" found="$2" what="$3" line
  while IFS= read -r line; do
    [ -n "${line}" ] || continue
    arch_fail "${case_id}" "${line%%:*} ${what}: ${line#*:*:}"
  done <<<"${found}"
}

# The lines of the renderer's content: value that are literal text, not a template expression: an inline literal, or a block whose
# lines are not each a template expression.
renderer_literals() {
  awk -F: -v r="${renderer}" '
    { path = $1; line = $0; sub(/^[^:]*:[^:]*:/, "", line) }
    path != r { next }
    {
      ind = match(line, /[^ ]/) - 1
      if (inblock && (line ~ /^[[:space:]]*$/ || ind > keyind)) {
        if (line !~ /^[[:space:]]*\{\{.*\}\}[[:space:]]*$/ && line !~ /^[[:space:]]*$/) print $0
        next
      }
      inblock = 0
      if (line ~ /^[[:space:]]*content:/) {
        val = line; sub(/^[[:space:]]*content:[[:space:]]*/, "", val)
        keyind = ind
        if (val ~ /^[|>][-+0-9]*[[:space:]]*$/) { inblock = 1 }
        else if (val != "" && val !~ /^\{\{.*\}\}[[:space:]]*$/) print $0
      }
    }'
}

# archetype-behavior-in-markdown/adl-statement-in-go: a string of the operator that opens with an ADL keyword and a space.
check_adl_statements() {
  local code="$1" found
  found="$(grep -E "${operator_code}" <<<"${code}" | grep -E '["`](ASSERT|NEVER|ALWAYS|WHEN) ' || true)"
  report_lines adl-statement-in-go "${found}" "holds an ADL statement for a model"
}

# archetype-behavior-in-markdown/archetype-layer-outside-renderer: a chart file other than the renderer names an archetype layer.
check_layer_names() {
  local chart="$1" found
  found="$(grep -E "${chart_files}" <<<"${chart}" | grep -vF "${renderer}:" | grep -iE 'moot-archetype|crew-archetype' || true)"
  report_lines archetype-layer-outside-renderer "${found}" "names the layer of an archetype file"
}

# archetype-behavior-in-markdown/renderer-holds-text: the renderer sets content from Files.Get and from nothing else.
check_renderer_text() {
  local chart="$1" mine
  mine="$(grep -F "${renderer}:" <<<"${chart}" || true)"
  if [ "$(grep -c 'Files\.Get' <<<"${mine}")" -eq 0 ]; then
    arch_fail renderer-holds-text "${renderer} reads no file with Files.Get, so its content is not from the archetype files"
  fi
  report_lines renderer-holds-text "$(renderer_literals <<<"${mine}")" "holds a literal block of content for a PromptModule"
}

# archetype-behavior-in-markdown/messages-allowed: messages and protocol facts match none of the patterns above, so they are honored.
if code="$(arch_read_production_code)"; then
  check_adl_statements "${code}"
else
  arch_fail adl-statement-in-go "the tree holds no production code, so nothing was checked"
fi

if chart="$(arch_read_chart_files)"; then
  check_layer_names "${chart}"
  # archetype-behavior-in-markdown/nothing-read: no renderer, so nothing of it is checked.
  if [ "$(grep -cF "${renderer}:" <<<"${chart}")" -eq 0 ]; then
    arch_fail nothing-read "no archetypes.yaml renderer is in the operator chart, so nothing was checked"
  else
    check_renderer_text "${chart}"
  fi
else
  arch_fail nothing-read "the tree holds no Helm chart, so nothing was checked"
fi
arch_done
