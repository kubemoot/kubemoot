#!/usr/bin/env bash
# Rule: agent-acts-through-tools
# ADL: NEVER [agent-acts-through-tools] Kubemoot code makes its own model call to decide whether to ask for help: the agent that asks decides with its own model, through the request_help tool
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: arch_read_production_code over every component, judged by grep.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init agent-acts-through-tools "${1:-}"

# agent-acts-through-tools/help-decided-by-a-side-call: no production line holds a prompt that tells a model to decide whether to ask for help or to name the help to ask for, or a recruitment role or a planner of that decision.
if code="$(arch_read_production_code)"; then
  found="$(grep -iE 'whether to (ask|recruit)|decide (whether|if) (to )?(ask|recruit)|name the help|recruit(ment)?[ _-]?(planner|prompt|role)\b' <<<"${code}" || true)"
  while IFS= read -r line; do
    [ -n "${line}" ] || continue
    arch_fail help-decided-by-a-side-call "${line%%:*} holds a prompt that has a model decide whether to ask for help: ${line#*:*:}"
  done <<<"${found}"
fi
arch_done
