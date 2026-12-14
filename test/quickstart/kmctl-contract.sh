#!/usr/bin/env bash
# The kmoot contract the quickstart scripts and workflow depend on: every flag they pass exists,
# and `kubectl kmoot crew init` writes the files test-scaffolded-crew.sh applies. It changes no cluster,
# so it runs in the `manifests` job of quickstart.yaml (on pull requests and pushes to main),
# against the same kmoot Publish Release tests with (kmctl-ref.sh newest). A kmoot that renames or
# removes a flag fails here, and not at the release's dry run.
#
# Keep the lists below in step with the calls in quickstart.yaml, ask-crew.sh,
# test-scaffolded-crew.sh and test/chaos/coordinator/kind.sh.
#
# Exit: 0 the contract holds, 1 it does not, 2 the kmoot binary is missing.
# Environment: KMOOT_BIN (the kmoot binary, default: kubectl-kmoot).
set -euo pipefail

KMOOT_BIN="${KMOOT_BIN:-kubectl-kmoot}"
CONTRACT_CREW=contract
CONTRACT_MOOT=crew-contract
failed=0
work=""

fail() { echo "kmctl-contract: $*" >&2; failed=1; }

# need_flags COMMAND FLAG...: succeed when `kubectl-kmoot COMMAND --help` lists every FLAG, long or short.
# The command "options" lists the flags every command takes and has no --help of its own.
need_flags() {
  local cmd="$1" help flag helpflag=--help
  shift
  [ "$cmd" = options ] && helpflag=
  # shellcheck disable=SC2086 # the command is words: "crew init"
  help="$("$KMOOT_BIN" $cmd $helpflag 2>&1)" || { fail "kubectl kmoot $cmd $helpflag failed"; return; }
  for flag in "$@"; do
    grep -qE -- "^[[:space:]]+((-[a-zA-Z], )?${flag}( |$)|${flag}, )" <<<"$help" || fail "kubectl kmoot $cmd has no flag $flag"
  done
}

# need_files DIR PATH...: succeed when every PATH exists under DIR.
need_files() {
  local dir="$1" path
  shift
  for path in "$@"; do
    [ -e "$dir/$path" ] || fail "crew init did not write $path"
  done
}

# need_line FILE PATTERN WHY: succeed when FILE has a line matching PATTERN.
need_line() {
  grep -qE -- "$2" "$1" 2>/dev/null || fail "$3"
}

check_flags() {
  need_flags install --plain --yes --model-server --chart --manifests --version --source --insecure-registry
  need_flags "crew init" --archetype --members --moot --no-input --dir
  need_flags apply --filename
  need_flags "conversation ask" --quiet --timeout
  # Flags every command takes, listed by `kubectl kmoot options`.
  need_flags options --context -n
}

check_scaffold() {
  "$KMOOT_BIN" crew init "$CONTRACT_CREW" --archetype=kubernetes-reader --members 1 --moot "$CONTRACT_MOOT" \
    --no-input --dir "$work" >/dev/null 2>&1 || { fail "kubectl kmoot crew init failed"; return; }
  local moot="$work/$CONTRACT_CREW-moot.yaml" rbac="$work/$CONTRACT_CREW/access/rbac.yaml"
  need_files "$work" "$CONTRACT_CREW-moot.yaml" "$CONTRACT_CREW/crew.yaml" "$CONTRACT_CREW/access/rbac.yaml"
  need_line "$moot" "^  name: $CONTRACT_MOOT\$" "the Moot is not named for --moot"
  need_line "$moot" '^ +allowAnonymous: true$' "the Moot does not set allowAnonymous: true"
  need_line "$rbac" "^ +namespace: $CONTRACT_MOOT\$" "access/rbac.yaml does not name the Moot's namespace"
}

main() {
  command -v "$KMOOT_BIN" >/dev/null 2>&1 || { echo "kmctl-contract: missing tool: $KMOOT_BIN" >&2; exit 2; }
  work="$(mktemp -d)"
  trap 'rm -rf "$work"' EXIT
  check_flags
  check_scaffold
  [ "$failed" -eq 0 ] && echo "kmctl-contract: PASS"
  return "$failed"
}

if [ "${BASH_SOURCE[0]}" = "$0" ]; then
  main "$@"
fi
