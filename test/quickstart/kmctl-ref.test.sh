#!/usr/bin/env bash
# Tests for choose_ref and tag_names in kmctl-ref.sh.
# Usage: bash test/quickstart/kmctl-ref.test.sh   (exit 0 = all passed)
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source-path=SCRIPTDIR source=kmctl-ref.sh
source "$here/kmctl-ref.sh"
failures=0

check() {
  if [ "$2" = "$3" ]; then echo "ok   $1"; else echo "FAIL $1: want [$2] got [$3]"; failures=$((failures + 1)); fi
}
# pick MODE TAGS...: the chosen tag, or "fail".
pick() { local mode="$1"; shift; printf '%s\n' "$@" | choose_ref "$mode" 2>/dev/null || echo fail; }

check "candidate: the highest rc of the highest unreleased version" "v0.21.0-rc.10" \
  "$(pick candidate v0.20.0 v0.20.1-rc.9 v0.21.0-rc.2 v0.21.0-rc.10 v0.21.0-rc.9)"
check "candidate: rc numbers compare as numbers" "v0.21.0-rc.10" \
  "$(pick candidate v0.20.0 v0.21.0-rc.9 v0.21.0-rc.10)"
check "candidate: a version bump beats older rc numbers" "v0.22.0-rc.0" \
  "$(pick candidate v0.20.0 v0.21.0-rc.12 v0.22.0-rc.0)"
check "candidate: only rcs of the released version are refused" "fail" \
  "$(pick candidate v0.20.0 v0.20.0-rc.3)"
check "candidate: rcs below the last release are refused" "fail" \
  "$(pick candidate v0.20.1 v0.20.0-rc.3)"
check "candidate: no rc tag is refused" "fail" "$(pick candidate v0.20.0)"
check "candidate: no tags at all is refused" "fail" "$(pick candidate)"
check "candidate: with no final yet, the newest rc" "v0.1.0-rc.2" "$(pick candidate v0.1.0-rc.1 v0.1.0-rc.2)"
check "newest: the candidate while one is newer than the last final" "v0.21.0-rc.10" \
  "$(pick newest v0.20.0 v0.21.0-rc.2 v0.21.0-rc.10)"
check "newest: the final once its candidate is released" "v0.21.0" "$(pick newest v0.20.0 v0.21.0-rc.2 v0.21.0)"
check "newest: no rc tag falls back to the final" "v0.20.0" "$(pick newest v0.20.0)"
check "newest: no tags at all is refused" "fail" "$(pick newest)"
check "final: the highest final, rcs ignored" "v0.20.10" "$(pick final v0.20.9 v0.20.10 v0.21.0-rc.1)"
check "final: no final is refused" "fail" "$(pick final v0.21.0-rc.1)"
check "an unknown mode is refused" "fail" "$(pick latest v0.20.0)"

ls_remote="$(printf '%s\trefs/tags/v0.20.1-rc.9\n%s\trefs/tags/v0.20.1-rc.9^{}\n' \
  "$(printf 'a%.0s' {1..40})" "$(printf 'b%.0s' {1..40})")"
check "tag_names drops peeled entries" "v0.20.1-rc.9" "$(tag_names <<<"$ls_remote")"

# ref_version: a release tag stamps its version, any other ref a 0.0.0 prerelease.
check "ref_version: a final tag" "0.22.0" "$(ref_version v0.22.0 abc1234)"
check "ref_version: a candidate tag" "0.22.0-rc.12" "$(ref_version v0.22.0-rc.12 abc1234)"
check "ref_version: a branch with a slash" "0.0.0-agent-scaffold-ns.gabc1234" "$(ref_version agent/scaffold-ns abc1234)"
check "ref_version: a plain branch" "0.0.0-main.gabc1234" "$(ref_version main abc1234)"

# clone_ref: a tag and a branch both clone, against a real repository.
repo="$(mktemp -d)"
trap 'rm -rf "$repo" "${dest:-}"' EXIT
git -C "$repo" init -q -b main
git -C "$repo" -c user.name=t -c user.email=t@example.org commit -q --allow-empty -m one
git -C "$repo" tag v1.0.0-rc.1
git -C "$repo" switch -q -c agent/variant
echo variant > "$repo/marker"
git -C "$repo" add marker
git -C "$repo" -c user.name=t -c user.email=t@example.org commit -q -m two
git -C "$repo" switch -q main
dest="$(mktemp -d)"
clone_ref "file://$repo" agent/variant "$dest/branch"
check "clone_ref: a branch" "variant" "$(cat "$dest/branch/marker")"
clone_ref "file://$repo" v1.0.0-rc.1 "$dest/tag"
check "clone_ref: a tag" "none" "$([ -e "$dest/tag/marker" ] && echo marker || echo none)"
check "clone_ref: an unknown ref fails" "fail" "$(clone_ref "file://$repo" no-such-ref "$dest/none" 2>/dev/null && echo ok || echo fail)"

[ "$failures" -eq 0 ] || { echo "${failures} failed"; exit 1; }
echo "all passed"
