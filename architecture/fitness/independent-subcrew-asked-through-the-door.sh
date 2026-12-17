#!/usr/bin/env bash
# Rule: independent-subcrew-asked-through-the-door
# ADL: ASSERT [independent-subcrew-asked-through-the-door] the parent crew reaches its independent sub-crew only by the Moot's door, as a peer call that carries the thread and the conversation, because the door checks the thread, the person's access and the lineage's limits
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: arch_read_production_code over the request_help tool of the crew liaison and the request route of the Moot's door, judged by grep.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init independent-subcrew-asked-through-the-door "${1:-}"

code=""
if ! code="$(arch_read_production_code)"; then code=""; fi

tool_path='crew-liaison/internal/liaison/recruit_help.go'
route_path='discussion-gateway/internal/api/recruit_request.go'

# file_text <path>: the production lines of one file with the path and line number cut off.
file_text() { grep -F "./$1:" <<<"${code}" | sed -E 's/^[^:]+:[0-9]+://' || true; }
tool="$(file_text "${tool_path}")"
route="$(file_text "${route_path}")"

# independent-subcrew-asked-through-the-door/nothing-read: with no recruit_help.go nothing was checked, and the other cases are not judged.
if [ -z "${tool}" ]; then
  arch_fail nothing-read "the tree holds no ${tool_path}, so nothing can be checked"
  arch_done
  exit $?
fi

# independent-subcrew-asked-through-the-door/tool-reaches-the-subcrew: the tool publishes, builds another crew's scope or posts the peer call route.
if [ "$(grep -cE '\.[Pp]ublish\(|[jJ]etStream|CrewScope|[dD]iscussSubject|[lL]ifecycleSubject|peers/ask' <<<"${tool}" || true)" -gt 0 ]; then
  arch_fail tool-reaches-the-subcrew "${tool_path} publishes to the bus, builds the scope of another crew or posts the peer call route"
fi

# independent-subcrew-asked-through-the-door/route-reaches-the-subcrew: the route names another crew's subjects or scope, posts a peer call, or does not publish to the recruit subject.
if [ -n "${route}" ]; then
  if [ "$(grep -cE 'CrewScope|[dD]iscussSubject|[lL]ifecycleSubject|peers/ask' <<<"${route}" || true)" -gt 0 ]; then
    arch_fail route-reaches-the-subcrew "${route_path} builds the scope or a subject of another crew, or posts a peer call"
  fi
  if [ "$(grep -c 'RecruitSubject()' <<<"${route}" || true)" -eq 0 ]; then
    arch_fail route-reaches-the-subcrew "${route_path} does not publish to the recruit subject of the crew that asked"
  fi
fi
arch_done
