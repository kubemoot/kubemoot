#!/usr/bin/env bash
# Runs the kubectl commands (`kubectl kmoot` among them) the documentation prints against the cluster the install test
# just built, so a command that no longer works fails before the release that would ship it.
#
# The commands come from the install page and the After You Install page of a kubemoot-docs checkout,
# extracted by that checkout's scripts/extract-commands.sh with its placeholder map. A block the docs
# opt out with <!-- not-run: REASON --> is not run and is listed in the job summary with its reason.
# Each command runs in order, with set -e semantics, no globbing and no terminal; the first failure stops the
# run and names the page and line. The timeout only stops a hung command; a command is not expected to hit it.
# Defense in depth: the docs are another repository's text, so a command that does not start with
# kubectl, or that holds a shell metacharacter (; & | ` $ ( ) < >) or a newline, is refused and never run,
# whatever the extractor said.
#
# Usage: run-doc-commands.sh DOCS_DIR      (a kubemoot-docs checkout)
# Environment (all optional):
#   DOC_PAGES            pages to run, relative to DOCS_DIR (default: the install and next-steps pages)
#   DOC_COMMAND_TIMEOUT  per-command safety net (default 15m)
#   DOCS_SHA             the docs commit the pages come from, printed in the job summary
# Needs kubectl and the kubectl-kmoot plugin on the PATH and the kubeconfig the install used. Sourced (by the tests), it
# defines the functions only.
set -euo pipefail

DOC_PAGES="${DOC_PAGES:-content/en/docs/introduction/install.md content/en/docs/introduction/next-steps.md}"
DOC_COMMAND_TIMEOUT="${DOC_COMMAND_TIMEOUT:-15m}"
summary_lines=()

# note LINE: a line of the job summary, kept until write_summary.
note() { summary_lines+=("$1"); }

write_summary() {
  [ -n "${GITHUB_STEP_SUMMARY:-}" ] || return 0
  printf '%s\n' "${summary_lines[@]}" >>"$GITHUB_STEP_SUMMARY"
}

# runnable COMMAND: a kubectl command (the kmoot plugin runs as `kubectl kmoot`) with no shell metacharacter and one line.
runnable() {
  local metacharacters="[;&|\`\$()<>]"
  [[ "$1" =~ ^kubectl([[:space:]]|$) ]] || return 1
  [[ ! "$1" =~ $metacharacters && "$1" != *$'\n'* ]]
}

# run_one WHERE COMMAND: runs one documented command, or fails naming where it is documented.
run_one() {
  local where="$1" command="$2" status=0
  if ! runnable "$command"; then
    echo "::error title=A documented command was refused::${where}: not a plain kubectl command: ${command}"
    note "- REFUSED at ${where}: not a plain kubectl command, not run: \`${command}\`"
    return 1
  fi
  echo "--- ${where}: ${command}"
  # -e: the first failing step ends the command; -f: no globbing, so a * in a page is an argument, not a file list.
  timeout "$DOC_COMMAND_TIMEOUT" bash -efc "$command" </dev/null || status=$?
  if [ "$status" -ne 0 ]; then
    echo "::error title=A documented command failed::${where}: ${command} (exit ${status})"
    note "- FAILED at ${where} (exit ${status}): \`${command}\`"
    return 1
  fi
  note "- ran ${where}: \`${command}\`"
}

# run_records RECORDS: runs each "run" record, lists each "skip" record with its reason.
run_records() {
  local kind where field3 field4 line ran=0 skipped=()
  while IFS=$'\t' read -r kind where field3 field4; do
    case "$kind" in
      # explicit, not left to set -e: a command that fails ends the run with a non-zero status
      run) if ! run_one "$where" "$field3"; then return 1; fi; ran=$((ran + 1)) ;;
      skip) skipped+=("- not run, ${where}: ${field3} (\`${field4}\`)") ;;
      *) echo "run-doc-commands: unknown record: ${kind}" >&2; return 2 ;;
    esac
  done <<<"$1"
  note "Ran ${ran} documented commands, opted out ${#skipped[@]}."
  [ "${#skipped[@]}" -eq 0 ] && return 0
  note "Opt-outs (<!-- not-run: REASON --> in the docs):"
  for line in "${skipped[@]}"; do note "$line"; done
}

main() {
  local docs="${1:?usage: run-doc-commands.sh DOCS_DIR}" records
  local extract="$docs/scripts/extract-commands.sh"
  [ -x "$extract" ] || { echo "run-doc-commands: no extractor at ${extract}" >&2; return 2; }
  trap write_summary EXIT
  note "### Documentation commands"
  [ -z "${DOCS_SHA:-}" ] || note "Docs commit: \`${DOCS_SHA}\`"
  local -a pages
  read -r -a pages <<<"$DOC_PAGES"
  # Page names in the records are relative to the docs checkout, so a failure names the page as the docs repository has it.
  records="$(cd "$docs" && scripts/extract-commands.sh -m scripts/doc-command-values.tsv "${pages[@]}")" || {
    echo "::error title=The documentation commands could not be extracted::see the message above"
    note "- the extractor failed"
    return 1
  }
  [ -n "$records" ] || { echo "run-doc-commands: the pages hold no kubectl command; the extractor or the pages changed" >&2; return 1; }
  run_records "$records"
}

if [ "${BASH_SOURCE[0]}" = "$0" ]; then main "$@"; fi
