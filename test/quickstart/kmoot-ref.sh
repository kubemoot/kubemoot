#!/usr/bin/env bash
# Choose and build the kmoot the scaffolded-crew check runs.
#
# The quickstart CI job tests the Kubemoot release candidate, so the check runs the kmoot release
# candidate beside it: the newest vX.Y.Z-rc.N tag of kubemoot/kmoot, built from source at
# that tag. kmoot's candidate build publishes no binary (goreleaser runs with publish
# skipped), and a hosted runner cannot reach Harbor anyway, so the tag is the one public
# handle on a candidate. A candidate must be newer than the last final release: otherwise
# the newest rc tag is a leftover of a release already published, and testing it would
# say nothing about what kmoot publishes next.
#
# The quickstart job installs with this build, because Kubemoot publishes before kmoot: the final
# kmoot may not contain `kubectl kmoot install` (or the installer-file reading) yet. Mode newest is
# the one the install uses: the candidate while one is newer than the last final, otherwise
# the final, so the job needs no edit when kmoot publishes. The build prints the commit it
# was built from.
#
# Usage: kmoot-ref.sh candidate|final|newest OUT_DIR   builds OUT_DIR/kubectl-kmoot and prints its version.
# Sourced (by the tests), it defines the functions only.
# Environment: KMOOT_REPO (default https://github.com/kubemoot/kmoot), KMOOT_REF (a tag or a
# branch to build instead of choosing a tag; a branch is how a scaffold variant is measured
# before it has a release). Needs git and go.
set -euo pipefail

# newest_tag PATTERN: the highest version among the tag names on stdin that match PATTERN.
newest_tag() { grep -E "$1" | sort -V | tail -n 1; }

# tag_names: the tag names in `git ls-remote --tags` output on stdin (peeled entries dropped).
tag_names() { sed -n 's#^[0-9a-f]\{40\}[[:space:]]refs/tags/\([^^]*\)$#\1#p'; }

# choose_ref MODE: read tag names on stdin, print the tag to build for MODE (candidate|final|newest).
choose_ref() {
  local mode="$1" tags final rc
  tags="$(cat)"
  if [ "$mode" = newest ]; then
    choose_ref candidate <<<"$tags" 2>/dev/null || choose_ref final <<<"$tags"
    return
  fi
  final="$(newest_tag '^v[0-9]+\.[0-9]+\.[0-9]+$' <<<"$tags" || true)"
  case "$mode" in
    final)
      [ -n "$final" ] || { echo "kmoot-ref: no final kmoot release tag" >&2; return 1; }
      echo "$final" ;;
    candidate)
      rc="$(newest_tag '^v[0-9]+\.[0-9]+\.[0-9]+-rc\.[0-9]+$' <<<"$tags" || true)"
      [ -n "$rc" ] || { echo "kmoot-ref: no kmoot release candidate tag" >&2; return 1; }
      # The newest version sorts last, final or candidate; a candidate counts only when its
      # base version is above the last final.
      if [ -n "$final" ] && [ "$(printf '%s\n%s\n' "$final" "${rc%%-*}" | sort -V | tail -n 1)" != "${rc%%-*}" ]; then
        echo "kmoot-ref: newest candidate $rc is not newer than the last release $final" >&2; return 1
      fi
      if [ "${rc%%-*}" = "$final" ]; then
        echo "kmoot-ref: newest candidate $rc is already released as $final" >&2; return 1
      fi
      echo "$rc" ;;
    *) echo "kmoot-ref: mode must be candidate, final or newest, got '$mode'" >&2; return 2 ;;
  esac
}

# clone_ref REPO REF DEST: a shallow clone of REF, which is a tag or a branch name.
clone_ref() { git -c advice.detachedHead=false clone -q --depth 1 --branch "$2" "$1" "$3"; }

# ref_version REF SHA: the version stamped into a build of REF. A release tag stamps its own
# version; a branch (or any other ref) stamps 0.0.0-<ref>.g<short sha>, a valid semver
# prerelease that names the ref and the commit and can never pass for a release.
ref_version() {
  local ref="$1" sha="$2"
  if [[ "$ref" =~ ^v[0-9]+\.[0-9]+\.[0-9]+(-rc\.[0-9]+)?$ ]]; then
    echo "${ref#v}"
  else
    echo "0.0.0-$(tr -c 'A-Za-z0-9\n' '-' <<<"$ref" | sed 's/--*/-/g; s/^-//; s/-$//').g${sha}"
  fi
}

main() {
  local mode="${1:?usage: kmoot-ref.sh candidate|final|newest OUT_DIR}" out="${2:?usage: kmoot-ref.sh candidate|final|newest OUT_DIR}"
  local repo="${KMOOT_REPO:-https://github.com/kubemoot/kmoot}" ref="${KMOOT_REF:-}" src
  if [ -z "$ref" ]; then
    ref="$(git ls-remote --tags "$repo" 'v*' | tag_names | choose_ref "$mode")"
  fi
  echo "kmoot $ref ($mode)"
  src="$(mktemp -d)"
  clone_ref "$repo" "$ref" "$src"
  echo "built from commit $(git -C "$src" rev-parse HEAD)"
  mkdir -p "$out"
  out="$(cd "$out" && pwd)"
  # Its own go.mod names the toolchain; the go command fetches it when the runner's is older.
  (cd "$src" && CGO_ENABLED=0 GOTOOLCHAIN=auto go build \
    -ldflags "-s -w -X github.com/kubemoot/kmoot/internal/version.Version=$(ref_version "$ref" "$(git rev-parse --short=7 HEAD)")" \
    -o "$out/kubectl-kmoot" .)
  rm -rf "$src"
  "$out/kubectl-kmoot" version
}

if [ "${BASH_SOURCE[0]}" = "$0" ]; then
  main "$@"
fi
