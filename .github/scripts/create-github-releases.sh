#!/usr/bin/env bash
# Write the GitHub Releases a Publish Release run named, each carrying the SLSA build
# provenance of what it publishes as a <name>_<version>.intoto.jsonl asset: one Sigstore
# bundle per line, as actions/attest wrote it. Anyone can check a published artifact
# against it with `gh attestation verify oci://<artifact> --bundle <asset> --repo <repo>`,
# and the OpenSSF Scorecard Signed-Releases check reads it.
#
# Releases are immutable once published, so each one is created as a draft, given its
# provenance, and then published. A release already published is left alone, and a
# draft a failed run left behind is completed, so "Re-run failed jobs" is safe. The
# provenance of a release is checked before its draft is created: a missing or broken
# bundle stops the run with nothing written for that release.
#
# Kubemoot's own release (the operator-chart-v* tag) is published last and is the only
# one marked Latest, so github.com/<repo>/releases lists it first and a component chart
# never takes its place, not even briefly. A release candidate's release (a tag ending
# -rc.N, published by a Publish Release candidate run) is a prerelease and never Latest.
#
# Usage: create-github-releases.sh RELEASE_FILES PROVENANCE_DIR
#        create-github-releases.sh --check RELEASE_FILES [PROVENANCE_DIR]
#   --check validates what a run would write and writes nothing (no gh call, no token):
#   releases.tsv rows are complete, every notes file and every asset of assets.tsv exists
#   and is not empty, and the provenance bundles are right. A missing PROVENANCE_DIR is
#   tolerated and said so: a dry run attests nothing. Publish Release runs it in a dry run.
#   RELEASE_FILES/releases.tsv     tag, title, notes file (relative to RELEASE_FILES)
#   RELEASE_FILES/provenance.tsv   tag, asset name, subject, subject digest
#   RELEASE_FILES/assets.tsv       optional: tag, a file (relative to RELEASE_FILES) the
#                                  release also carries as an asset
#   PROVENANCE_DIR/<digest>.jsonl  the attest job's bundle for that digest, with the
#                                  ':' of the digest written as '-'
# Env: GITHUB_REPOSITORY, GH_TOKEN (contents: write); --check needs neither
set -euo pipefail
shopt -s inherit_errexit

usage="usage: create-github-releases.sh RELEASE_FILES PROVENANCE_DIR | --check RELEASE_FILES [PROVENANCE_DIR]"
check_only=false
if [ "${1:-}" = --check ]; then check_only=true; shift; fi
files="${1:?${usage}}"
if [ "$check_only" = true ]; then
  bundles="${2:-}"
  repo=""
else
  bundles="${2:?${usage}}"
  repo="${GITHUB_REPOSITORY:?GITHUB_REPOSITORY required}"
fi
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

die() { echo "ERROR: $*" >&2; exit 1; }

# release_state TAG: published, draft, or none. Read from the release list, which holds
# drafts; the tag lookup behind `gh release view` does not.
release_state() {
  local draft
  draft="$(gh api --paginate "repos/${repo}/releases?per_page=100" \
    --jq ".[] | select(.tag_name == \"$1\") | .draft")" || die "cannot list the releases of ${repo}"
  case "$draft" in
    "") echo none ;;
    true) echo draft ;;
    *) echo published ;;
  esac
}

# check_bundle FILE: FILE holds one or more Sigstore bundles and nothing else.
check_bundle() {
  jq -e -s 'length > 0 and all(.[]; (.mediaType // "") | startswith("application/vnd.dev.sigstore.bundle"))' \
    "$1" >/dev/null 2>&1 || die "$1 is not a Sigstore bundle"
}

# provenance_assets TAG DIR: writes the provenance assets of TAG into DIR, one bundle per
# line, from every subject provenance.tsv maps to TAG.
provenance_assets() {
  local tag="$1" dir="$2" t asset subject digest bundle
  while IFS=$'\t' read -r t asset subject digest; do
    [ "$t" = "$tag" ] || continue
    bundle="${bundles}/${digest//:/-}.jsonl"
    [ -f "$bundle" ] || die "no provenance bundle for ${subject}@${digest}"
    check_bundle "$bundle"
    jq -c . "$bundle" >> "${dir}/${asset}"
  done < "${files}/provenance.tsv"
  [ -n "$(find "$dir" -type f -print -quit)" ] || die "no provenance recorded for ${tag}"
}

# release_assets TAG DIR: copies into DIR, which already holds the provenance, the files
# assets.tsv names for TAG. A file that is missing, or an asset whose name another asset
# of the release (the provenance among them) already has, stops the run.
release_assets() {
  local tag="$1" dir="$2" t file
  [ -f "${files}/assets.tsv" ] || return 0
  while IFS=$'\t' read -r t file; do
    [ "$t" = "$tag" ] || continue
    [ -f "${files}/${file}" ] || die "asset ${file} of ${tag} not found"
    [ ! -e "${dir}/${file##*/}" ] || die "two assets of ${tag} are named ${file##*/}"
    cp "${files}/${file}" "${dir}/"
  done < "${files}/assets.tsv"
}

# is_operator_tag TAG: TAG is Kubemoot's own release.
is_operator_tag() { case "$1" in operator-chart-v*) return 0 ;; *) return 1 ;; esac; }

# is_candidate_tag TAG: TAG names a release candidate, X.Y.Z-rc.N.
is_candidate_tag() { [[ "$1" =~ -rc\.[0-9]+$ ]]; }

# is_latest_tag TAG: the release Latest is Kubemoot's own final release.
is_latest_tag() { is_operator_tag "$1" && ! is_candidate_tag "$1"; }

# release_flags TAG: the gh flags that say whether the release is Latest or a prerelease.
release_flags() {
  if is_latest_tag "$1"; then echo --latest
  elif is_candidate_tag "$1"; then echo "--prerelease --latest=false"
  else echo --latest=false
  fi
}

# publish_release TAG TITLE NOTES: the release as a draft, its provenance and assets,
# then published.
publish_release() {
  local tag="$1" title="$2" notes="$3" state dir asset flags
  read -ra flags <<< "$(release_flags "$tag")"
  state="$(release_state "$tag")"
  if [ "$state" = published ]; then
    echo "${tag} is already published"
    # Latest is given back to Kubemoot's release when a component took it in an earlier run.
    if is_latest_tag "$tag"; then gh release edit "$tag" --repo "$repo" --latest; fi
    return 0
  fi
  dir="${work}/${tag}"
  mkdir -p "$dir"
  provenance_assets "$tag" "$dir"
  release_assets "$tag" "$dir"
  if [ "$state" = none ]; then
    gh release create "$tag" --repo "$repo" --verify-tag --draft "${flags[@]}" \
      --title "$title" --notes-file "${files}/${notes}"
  fi
  gh release upload "$tag" --repo "$repo" --clobber "$dir"/*
  gh release edit "$tag" --repo "$repo" --draft=false "${flags[@]}"
  for asset in "$dir"/*; do echo "${tag} published with ${asset##*/}"; done
}

# publish_matching WANT: publishes the releases.tsv entries that are (WANT=operator) or
# are not (WANT=other) Kubemoot's own, in file order.
publish_matching() {
  local want="$1" tag title notes kind
  # gh reads stdin, so the release list comes in on its own descriptor.
  while IFS=$'\t' read -r -u 3 tag title notes; do
    if is_operator_tag "$tag"; then kind=operator; else kind=other; fi
    [ "$kind" = "$want" ] || continue
    publish_release "$tag" "$title" "$notes"
  done 3< "${files}/releases.tsv"
}

# preflight: the provenance of every release is checked into a throwaway directory before
# anything is published, so a missing or broken bundle stops the run with nothing written.
preflight() {
  local tag title notes
  while IFS=$'\t' read -r -u 3 tag title notes; do
    mkdir -p "${work}/preflight/${tag}"
    provenance_assets "$tag" "${work}/preflight/${tag}"
  done 3< "${files}/releases.tsv"
}

# nonempty FILE WHAT: FILE exists and holds something.
nonempty() { [ -s "$1" ] || die "$2 $1 is missing or empty"; }

# check_files: --check. What publish_release would write, validated with no write.
check_files() {
  local tag title notes n=0 dir
  nonempty "${files}/releases.tsv" "release list"
  [ -f "${files}/provenance.tsv" ] || die "${files}/provenance.tsv not found"
  if [ -n "$bundles" ] && [ -d "$bundles" ]; then
    preflight
  else
    echo "no provenance directory: the provenance bundles are not checked (a dry run attests nothing)"
  fi
  while IFS=$'\t' read -r -u 3 tag title notes; do
    [ -n "$tag" ] && [ -n "$title" ] && [ -n "$notes" ] || die "releases.tsv has an incomplete row"
    nonempty "${files}/${notes}" "notes file of ${tag}:"
    dir="${work}/check/${tag}"
    mkdir -p "$dir"
    # The provenance first, as a real run does, so an asset named like a bundle is caught.
    if [ -n "$bundles" ] && [ -d "$bundles" ]; then provenance_assets "$tag" "$dir"; fi
    release_assets "$tag" "$dir"
    for f in "$dir"/*; do
      [ -e "$f" ] || continue
      [ -s "$f" ] || die "asset ${f##*/} of ${tag} is empty"
    done
    n=$((n + 1))
  done 3< "${files}/releases.tsv"
  echo "${n} releases checked, nothing written"
}

main() {
  if [ "$check_only" = true ]; then check_files; return; fi
  [ -f "${files}/releases.tsv" ] || die "${files}/releases.tsv not found"
  [ -f "${files}/provenance.tsv" ] || die "${files}/provenance.tsv not found"
  preflight
  publish_matching other
  publish_matching operator
}

main
