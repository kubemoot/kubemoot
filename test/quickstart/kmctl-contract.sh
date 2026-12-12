#!/usr/bin/env bash
# The kmctl contract the quickstart scripts and workflow depend on: every flag they pass exists,
# and `kmctl crew init` writes the files test-scaffolded-crew.sh applies. It changes no cluster,
# so it runs on every push to main (the `manifests` job of quickstart.yaml), against the same kmctl
# Publish Release tests with (kmctl-ref.sh newest). A kmctl that renames or removes a flag fails
# here, on the push that follows, and not at the release's dry run.
#
# Keep the lists below in step with the calls in quickstart.yaml, ask-crew.sh,
# test-scaffolded-crew.sh and test/chaos/coordinator/kind.sh.
#
# Environment: KMCTL (the kmctl binary, default: kmctl).
set -euo pipefail

KMCTL="${KMCTL:-kmctl}"
failed=0
work=""

# need_flags COMMAND FLAG...: succeed when `kmctl COMMAND --help` lists every FLAG.
need_flags() {
  local cmd="$1" help flag
  shift
  # shellcheck disable=SC2086 # the command is words: "crew init"
  help="$("$KMCTL" $cmd --help 2>&1)" || { echo "kmctl-contract: kmctl $cmd --help failed" >&2; failed=1; return; }
  for flag in "$@"; do
    if ! grep -qE -- "^[[:space:]]+(-[a-zA-Z], )?${flag}( |$)" <<<"$help"; then
      echo "kmctl-contract: kmctl $cmd has no flag $flag" >&2
      failed=1
    fi
  done
}

# need_files DIR PATH...: succeed when every PATH exists under DIR.
need_files() {
  local dir="$1" path
  shift
  for path in "$@"; do
    [ -e "$dir/$path" ] || { echo "kmctl-contract: crew init did not write $path" >&2; failed=1; }
  done
}

main() {
  command -v "$KMCTL" >/dev/null 2>&1 || { echo "kmctl-contract: missing tool: $KMCTL" >&2; exit 2; }
  work="$(mktemp -d)"
  trap 'rm -rf "$work"' EXIT

  need_flags install --plain --yes --model-server --chart --manifests --version
  need_flags "crew init" --archetype --members --moot --no-input --dir
  need_flags apply --filename
  need_flags "conversation ask" --quiet --timeout

  "$KMCTL" crew init contract --archetype=kubernetes-reader --members 1 --moot crew-contract --no-input --dir "$work" >/dev/null 2>&1 \
    || { echo "kmctl-contract: kmctl crew init failed" >&2; failed=1; }
  need_files "$work" contract-moot.yaml contract/crew.yaml contract/access/rbac.yaml
  grep -q '^  name: crew-contract$' "$work/contract-moot.yaml" 2>/dev/null \
    || { echo "kmctl-contract: the Moot is not named for --moot" >&2; failed=1; }

  [ "$failed" -eq 0 ] && echo "kmctl-contract: PASS"
  return "$failed"
}

if [ "${BASH_SOURCE[0]}" = "$0" ]; then
  main "$@"
fi
