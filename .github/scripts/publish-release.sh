#!/usr/bin/env bash
# Publish a tested Kubemoot release candidate as a public release.
#
# main builds release candidates only: every component image X.Y.Z-rc.N and the
# operator chart A.B.C-rc.N go to Harbor, and the homelab runs them. This script
# publishes one of those operator chart candidates, with every component it pins,
# as the final release. Nothing is rebuilt: each image is copied by digest, so the
# published bytes are the tested bytes.
#
#   1. The candidate: the highest operator-chart-vA.B.C-rc.N tag reachable from the
#      starting point (RC_TAG, or the tip of main for "latest").
#   2. Images: every X.Y.Z-rc.N image the candidate chart in Harbor was packaged with
#      (the operator appVersion, its values, the dashboard subchart's appVersion), read
#      from that chart, so the release ships exactly what the homelab ran; plus the
#      latest candidate, as of the candidate's commit, of each image the chart does not
#      pin (STANDALONE_IMAGES). Each is copied by digest to
#      ${RELEASE_REGISTRY}/<name>:X.Y.Z and tagged X.Y.Z in Harbor, and its candidate
#      tag's commit gets the final <prefix>X.Y.Z tag.
#      A candidate must embed the dashboard as a subchart: candidates from before the
#      dashboard became a subchart cannot be published. A candidate built before the
#      versions moved to the tags (real versions in git at its commit) still publishes:
#      its pins are taken from the candidate chart the same way.
#   3. The chart: packaged from the candidate's commit (in a scratch worktree, never
#      committed; git holds 0.0.0) stamped with the final chart version and the finals
#      of the candidate's images, pushed to Harbor and the release registry.
#   4. Signing: every image the release ships and the chart are signed by digest in
#      the release registry with cosign, keyless, under the workflow's GitHub OIDC
#      identity, unless already signed by it (rl_sign_artifact of release-lib.sh).
#      The signing is recursive: an image is a multi-arch index, and the index and every
#      platform manifest it lists carry a signature. A candidate that is not an index of
#      linux/amd64 and linux/arm64 is refused before anything is copied, unless
#      check-multiarch.exceptions lists the image. The index and each platform manifest
#      go to ${OUT_DIR}/subjects.tsv and the `subjects` output, which
#      the workflow's attest job records SLSA build provenance for, one attestation each. A signing failure
#      stops the run before any tag, so no GitHub Release is written.
#   3b. The kubemoot-vllm chart (vllm/charts/kubemoot-vllm) releases beside it (a chart-only
#      change waits for the next operator candidate to ship with) when it has a
#      candidate that is not yet published: the highest vllm-chart-vX.Y.Z-rc.N tag
#      reachable from the starting point, packaged from that tag's commit stamped with the
#      final X.Y.Z, pushed, signed, and given the final vllm-chart-vX.Y.Z tag and its own
#      GitHub Release. It references no Kubemoot image, so it pins nothing.
#   5. Tags are pushed together (atomic); the release notes go to ${OUT_DIR}/notes.md
#      and ${OUT_DIR}/releases.tsv names the GitHub Release to write.
#      ${OUT_DIR}/provenance.tsv maps every signed artifact to that release, which
#      carries their provenance as kubemoot_A.B.C.intoto.jsonl (create-github-releases.sh).
#      ${OUT_DIR}/assets.tsv adds the chart's Grafana dashboards to that release.
#
# Re-running after a partial failure is safe: an image already published with the
# same digest is skipped, a different digest stops the run, and the run refuses to
# start when the chart's final tag already exists.
#
# Candidate mode (PUBLISH_CANDIDATE=true) publishes the candidate itself, for testing, and
# not a release: every image is copied by digest to ${RELEASE_REGISTRY}/<name>:X.Y.Z-rc.N
# (its own candidate version), the chart is packaged at the candidate's version X.Y.Z-rc.N
# pinning the candidate images it ran and pushed to the release registry only (Harbor keeps
# the candidate it holds), and everything is signed as for a final. No final tag is created,
# the kubemoot-vllm chart waits for its own release, and the GitHub Release is a prerelease
# on the candidate's existing operator-chart-vX.Y.Z-rc.N tag. A candidate whose final
# operator-chart-vX.Y.Z tag exists, or whose chart is already in the release registry, is
# refused. A later final release of the same version still copies its images by digest.
#
# Env:
#   RC_TAG            "latest" (default) or a release-candidate tag on main
#   PUBLISH_CANDIDATE "true" publishes the candidate as itself (above); default "false"
#   DRY_RUN           "true" (default) plans, reads registries, packages the charts, and
#                     writes the notes; it pushes nothing, signs nothing, and creates no
#                     tag, but checks that cosign and the signing identity are in place
#   REGISTRY          Harbor host (images at ${REGISTRY}/kubemoot/<name>)
#   RELEASE_REGISTRY  registry plus namespace, e.g. ghcr.io/kubemoot
#   HARBOR_USERNAME, HARBOR_PASSWORD, GHCR_USERNAME (github.actor), GHCR_TOKEN
#                     (the workflow's GITHUB_TOKEN; a dry run needs neither)
#   STANDALONE_IMAGES images released on their own (default below)
#   OUT_DIR           where packaged charts and notes.md land (default: release-files)
#   RL_HIGHLIGHTS_FILE
#                     the hand-written highlights the operator release notes lead with, set by
#                     the workflow (default: .github/release-highlights.md; see rl_highlights).
#                     Their marker must name the final version, else the run stops before any
#                     push. HIGHLIGHTS_FILE overrides it.
#   RELEASE_LIB       release-lib.sh of kubemoot/release-actions (its actions set it)
set -euo pipefail
# The release token leaves the environment before any other command runs (see push-token.sh).
# shellcheck source=/dev/null
source "$(dirname "${BASH_SOURCE[0]}")/push-token.sh"
# A failure inside $(...) stops the script too.
shopt -s inherit_errexit

here="$(cd "$(dirname "$0")" && pwd)"
# shellcheck source=/dev/null
source "${RELEASE_LIB:?RELEASE_LIB must point to release-lib.sh from kubemoot/release-actions}"
# shellcheck source=/dev/null
source "$(dirname "${BASH_SOURCE[0]}")/release-chart-lib.sh"
# shellcheck source=/dev/null
source "$(dirname "${BASH_SOURCE[0]}")/chart-components.sh"

RC_TAG="${RC_TAG:-latest}"
DRY_RUN="${DRY_RUN:-true}"
PUBLISH_CANDIDATE="${PUBLISH_CANDIDATE:-false}"
STANDALONE_IMAGES="${STANDALONE_IMAGES:-code-sandbox workspace-access scheduling-mcp test-runner}"
HIGHLIGHTS_FILE="${HIGHLIGHTS_FILE:-${RL_HIGHLIGHTS_FILE:-.github/release-highlights.md}}"
OUT_DIR="$(mkdir -p "${OUT_DIR:-release-files}" && cd "${OUT_DIR:-release-files}" && pwd)"
: "${REGISTRY:?REGISTRY required}"
: "${RELEASE_REGISTRY:?RELEASE_REGISTRY required}"

CHART_PREFIX="operator-chart-v"
CHART_DIR="operator/chart/kubemoot-operator"
DASH_DIR="dashboard/charts/kubemoot-dashboard"
VLLM_PREFIX="vllm-chart-v"
VLLM_DIR="vllm/charts/kubemoot-vllm"
CANDIDATE=""
VLLM_RC=""        # the kubemoot-vllm chart candidate tag this run publishes, if any
VLLM_FINAL=""     # its final version
VLLM_SRC=""       # its commit

PLAN_NAMES=()     # image names to publish
PLAN_RCS=()       # their candidate versions

cleanup() {
  rl_remove_worktrees
  [ -z "$CANDIDATE" ] || rm -rf "$(dirname "$CANDIDATE")"
}
trap cleanup EXIT

is_candidate_mode() {
  [ "$PUBLISH_CANDIDATE" = true ]
}

# target_version VERSION: the version this run publishes VERSION (a candidate's) as: the
# final X.Y.Z, or in candidate mode the candidate's own X.Y.Z-rc.N.
target_version() {
  if is_candidate_mode; then printf '%s\n' "$1"; else rl_final_of "$1"; fi
}

planned() {
  local n
  for n in "${PLAN_NAMES[@]}"; do [ "$n" = "$1" ] && return 0; done
  return 1
}

plan_add() {
  planned "$1" && return 0
  PLAN_NAMES+=("$1")
  PLAN_RCS+=("$2")
}

# candidate_chart VERSION: pulls the candidate chart from Harbor into a scratch
# directory, its path in CANDIDATE, with the dashboard subchart unpacked under
# ${CANDIDATE}/charts/kubemoot-dashboard.
candidate_chart() {
  local dir sub
  dir="$(mktemp -d)"
  helm pull --insecure-skip-tls-verify "oci://${REGISTRY}/kubemoot/charts/kubemoot-operator" \
    --version "$1" --untar --untardir "$dir" >/dev/null \
    || die "cannot read the candidate operator chart $1 from Harbor"
  CANDIDATE="${dir}/kubemoot-operator"
  if [ ! -d "${CANDIDATE}/charts/kubemoot-dashboard" ]; then
    sub=$(find "${CANDIDATE}/charts" -maxdepth 1 -name 'kubemoot-dashboard-*.tgz' 2>/dev/null | head -n 1)
    [ -n "$sub" ] || die "the candidate operator chart $1 has no dashboard subchart"
    tar -xzf "$sub" -C "${CANDIDATE}/charts"
  fi
}

chart_app_version() {
  sed -nE 's/^appVersion: "?([^"]+)"?$/\1/p' "$1/Chart.yaml"
}

# collect_pins CANDIDATE: every release-candidate image the candidate chart pins.
collect_pins() {
  local cand="$1" app name version
  app=$(chart_app_version "$cand")
  rl_is_rc "$app" && plan_add kubemoot-operator "$app"
  while read -r name version; do
    plan_add "$name" "$version"
  done < <(sed -nE 's/^[[:space:]]*[A-Za-z]+: ([a-z0-9-]+):([0-9]+\.[0-9]+\.[0-9]+-rc\.[0-9]+)[[:space:]]*$/\1 \2/p' \
             "${cand}/values.yaml")
  app=$(chart_app_version "${cand}/charts/kubemoot-dashboard")
  rl_is_rc "$app" && plan_add dashboard "$app"
  return 0
}

# collect_standalone COMMIT: the latest candidate, as of the chart candidate's COMMIT,
# of each image the chart does not pin.
collect_standalone() {
  local point="$1" name prefix rc
  for name in ${STANDALONE_IMAGES}; do
    planned "$name" && continue
    prefix=$(component_tag_prefix "$name")
    rc=$(rl_latest_rc "$prefix" "$point")
    [ -n "$rc" ] || continue
    rl_tag_exists "${prefix}$(rl_final_of "${rc#"$prefix"}")" && continue
    plan_add "$name" "${rc#"$prefix"}"
  done
}

# is_earlier_release NAME TARGET: an earlier release published the image's version TARGET
# (its final tag exists). A candidate's own tag exists by definition: never an earlier release.
is_earlier_release() {
  ! is_candidate_mode && rl_tag_exists "$(component_tag_prefix "$1")${2}"
}

# is_multiarch_excepted NAME: check-multiarch.exceptions lists the image, an image no quickstart
# crew runs whose arm64 build is impossible (never a quickstart component, see check-multiarch.sh).
is_multiarch_excepted() {
  grep -qE "^${1}[|]" "${here}/check-multiarch.exceptions"
}

# index_children NAME DIGEST: the digests of the platform manifests of the candidate NAME@DIGEST
# in Harbor, one per line. Refuses a candidate that is not an index listing both linux/amd64 and
# linux/arm64, unless the image is an exception: a release never publishes an image that drops a
# platform. An excepted single-platform image has no children.
index_children() {
  local name="$1" digest="$2" manifest platforms want
  manifest=$(crane manifest --insecure "${REGISTRY}/kubemoot/${name}@${digest}") \
    || die "cannot read the manifest of ${REGISTRY}/kubemoot/${name}@${digest} in Harbor"
  platforms=$(jq -r '[.manifests[]? | "\(.platform.os)/\(.platform.architecture)"] | sort | join(" ")' <<<"$manifest") \
    || die "the manifest of ${name}@${digest} is not JSON"
  for want in linux/amd64 linux/arm64; do
    case " ${platforms} " in
      *" ${want} "*) ;;
      *) is_multiarch_excepted "$name" && return 0
         die "${name}@${digest} lists [${platforms}] and no ${want}: a release publishes both platforms, or the image is an exception in check-multiarch.exceptions" ;;
    esac
  done
  rl_index_children <<<"$manifest"
}

# record_index_children NAME DIGEST CHILDREN: record each platform manifest of a signed index for
# its own attestation (the recursive signing of rl_sign_artifact signed them). A dry run lists them.
record_index_children() {
  local name="$1" digest="$2" child
  shift 2
  for child in "$@"; do
    if rl_is_dry; then
      echo "sign ${RELEASE_REGISTRY}/${name}@${child} (dry run: child of ${digest}, signed with its index)"
    else
      rl_sign_record "${RELEASE_REGISTRY}/${name}" "$child"
    fi
  done
}

# publish_image NAME RC: copy the candidate by digest to its target version (the final, or
# in candidate mode its own candidate version) in the release registry and in Harbor. The
# candidate is a multi-arch index: it is signed recursively, and the index and each platform
# manifest are recorded for attestation.
publish_image() {
  local name="$1" rc="$2" target digest published harbor earlier="" was_signed=no children=() child_lines
  target=$(target_version "$rc")
  digest=$(crane digest --insecure "${REGISTRY}/kubemoot/${name}:${rc}") \
    || die "${REGISTRY}/kubemoot/${name}:${rc} not found in Harbor"
  child_lines=$(index_children "$name" "$digest") || die "${name}@${digest} is not publishable as a multi-arch image"
  [ -z "$child_lines" ] || mapfile -t children <<<"$child_lines"
  published=$(crane digest "${RELEASE_REGISTRY}/${name}:${target}" 2>/dev/null || true)
  if [ -n "$published" ] && [ "$published" != "$digest" ]; then
    die "${RELEASE_REGISTRY}/${name}:${target} exists with digest ${published}, not the candidate's ${digest}"
  fi
  harbor=$(crane digest --insecure "${REGISTRY}/kubemoot/${name}:${target}" 2>/dev/null || true)
  if [ -n "$harbor" ] && [ "$harbor" != "$digest" ]; then
    die "${REGISTRY}/kubemoot/${name}:${target} exists with digest ${harbor}, not the candidate's ${digest}"
  fi
  echo "image ${name}: ${rc} (${digest}) -> ${target}${published:+ (already published)}"
  if ! rl_is_dry; then
    if [ -z "$published" ]; then
      bash "${here}/publish-release-image.sh" "${REGISTRY}/kubemoot/${name}@${digest}" "$target"
    fi
    is_candidate_mode || crane tag --insecure "${REGISTRY}/kubemoot/${name}@${digest}" "$target"
  fi
  # An image an earlier release published is signed if it is not yet, and attested only then.
  ! is_earlier_release "$name" "$target" || earlier=earlier
  rl_is_dry || ! rl_signed "${RELEASE_REGISTRY}/${name}@${digest}" || was_signed=yes
  rl_sign_artifact "${RELEASE_REGISTRY}/${name}" "$digest" $earlier
  if [ -z "$earlier" ] || [ "$was_signed" = no ]; then
    record_index_children "$name" "$digest" ${children[@]+"${children[@]}"}
  fi
}

# tag_final PREFIX RC: tag the candidate's commit with the final version.
tag_final() {
  local prefix="$1" rc="$2" rc_tag final_tag
  is_candidate_mode && return 0
  rc_tag="${prefix}${rc}"
  final_tag="${prefix}$(rl_final_of "$rc")"
  rl_tag_exists "$final_tag" && return 0
  rl_tag_exists "$rc_tag" || die "no candidate tag ${rc_tag} for a pinned image"
  rl_make_tag "$final_tag" "$rc_tag"
}


# finalize_pins FILE: rewrite every candidate pin in FILE to its final version.
finalize_pins() {
  local file="$1" i name rc
  for i in "${!PLAN_NAMES[@]}"; do
    name="${PLAN_NAMES[$i]}"; rc="${PLAN_RCS[$i]}"
    sed -i -E "s|^([[:space:]]*[A-Za-z]+: \"?${name}:)${rc//./\\.}([\"[:space:]]*)$|\1$(rl_final_of "$rc")\2|" "$file"
  done
}

# package_operator_chart WORKTREE CANDIDATE VERSION: the chart at the candidate's commit,
# stamped with VERSION and the finals of the images CANDIDATE was packaged with (in
# candidate mode VERSION is the candidate's and the images stay the candidates it ran).
package_operator_chart() {
  local wt="$1" cand="$2" version="$3" values="$1/${CHART_DIR}/values.yaml" dash="$1/${DASH_DIR}"
  rl_stamp_images_like "$values" "${cand}/values.yaml" >/dev/null
  rl_stamp_images_like "${dash}/values.yaml" "${cand}/charts/kubemoot-dashboard/values.yaml" >/dev/null
  if ! is_candidate_mode; then
    finalize_pins "$values"
    if grep -nE -- '-rc\.[0-9]+' "$values" "${dash}/values.yaml"; then
      die "the chart still pins a release candidate the release does not cover"
    fi
  fi
  rl_stamp_chart "$dash" "$(target_version "$(chart_app_version "${cand}/charts/kubemoot-dashboard")")"
  rl_stamp_chart "${wt}/${CHART_DIR}" "$version" "$(target_version "$(chart_app_version "$cand")")"
  helm package --dependency-update "${wt}/${CHART_DIR}" --destination "${OUT_DIR}"
}

# push_charts: each packaged chart to Harbor (not in candidate mode) and the release
# registry, then signed by the digest the release registry holds.
push_charts() {
  local tgz repo digest
  for tgz in "${OUT_DIR}"/*.tgz; do
    echo "chart $(basename "$tgz")"
    repo="$(rl_chart_repo "$tgz")"
    if rl_is_dry; then
      rl_sign_artifact "$repo" "<digest after the push>"
      continue
    fi
    # Harbor keeps the candidate the homelab runs: the chart packaged for GHCR is not pushed over it.
    is_candidate_mode || helm push --insecure-skip-tls-verify "$tgz" "oci://${REGISTRY}/kubemoot/charts"
    bash "${here}/publish-release-chart.sh" "$tgz"
    # publish-release-chart.sh retries the push, so the digest is read from the registry.
    digest=$(crane digest "${repo}:$(helm show chart "$tgz" | sed -n 's/^version: //p')") \
      || die "cannot read the digest of ${repo} after the push"
    rl_sign_artifact "$repo" "$digest"
  done
}

# plan_vllm_chart POINT: the kubemoot-vllm chart candidate to publish, if there is one: the
# latest candidate reachable from POINT whose final version has no tag yet.
plan_vllm_chart() {
  local rc final
  is_candidate_mode && return 0
  rc=$(rl_latest_rc "$VLLM_PREFIX" "$1")
  [ -n "$rc" ] || return 0
  final=$(rl_final_of "${rc#"$VLLM_PREFIX"}")
  rl_tag_exists "${VLLM_PREFIX}${final}" && return 0
  VLLM_RC="$rc"
  VLLM_FINAL="$final"
  VLLM_SRC=$(git rev-list -n 1 "$rc")
}

# package_vllm_chart: the planned kubemoot-vllm chart at its candidate's commit, stamped
# with the final version (git holds 0.0.0), next to the operator chart so push_charts
# pushes and signs both. It uses its own scratch worktree, so call it after anything that
# reads RL_CHECKOUT of the operator chart.
package_vllm_chart() {
  [ -n "$VLLM_RC" ] || return 0
  package_chart_at "$VLLM_SRC" "$VLLM_DIR" "$VLLM_FINAL" "$OUT_DIR"
}

# write_vllm_notes: the notes of the kubemoot-vllm chart's GitHub Release, the changes to
# the chart since its previous release. Read before this run creates any final tag.
write_vllm_notes() {
  [ -n "$VLLM_RC" ] || return 0
  {
    echo "kubemoot-vllm chart ${VLLM_FINAL}: vLLM model servers for Kubemoot."
    echo
    echo '```bash'
    echo "helm install vllm-gpu oci://${RELEASE_REGISTRY}/charts/kubemoot-vllm --version ${VLLM_FINAL} \\"
    echo "  --namespace vllm --create-namespace -f values.yaml"
    echo '```'
    echo
    RL_HIGHLIGHTS_FILE="" rl_notes_document "$(rl_latest_final "$VLLM_PREFIX" "$VLLM_SRC")" "$VLLM_SRC" "${VLLM_PREFIX}${VLLM_FINAL}" "$VLLM_DIR"
  } > "${OUT_DIR}/notes-vllm.md"
}

# previous_release COMMIT: the release the notes start from; read before this run
# creates any final tag. Until the first published chart, the last operator release.
previous_release() {
  local prev
  prev=$(rl_latest_final "$CHART_PREFIX" "$1")
  [ -n "$prev" ] || prev=$(rl_latest_final v "$1")
  echo "$prev"
}

# release_highlights CHART_FINAL: the text of the highlights file for that final, empty when
# there is no file; fails, with rl_highlights' reason, when the file is for another release.
release_highlights() {
  rl_highlights "$HIGHLIGHTS_FILE" "${CHART_PREFIX}$1"
}

# write_notes COMMIT CHART_FINAL PREVIOUS
write_notes() {
  local src="$1" chart_final="$2" prev="$3" i highlights
  highlights="$(release_highlights "$chart_final")"
  {
    [ -z "$highlights" ] || printf '%s\n\n## Install\n\n' "$highlights"
    echo "Kubemoot operator chart ${chart_final}."
    echo
    echo '```bash'
    echo "helm install kubemoot oci://${RELEASE_REGISTRY}/charts/kubemoot-operator --version ${chart_final} \\"
    echo "  --namespace kubemoot --create-namespace"
    echo '```'
    echo
    echo "| Component | Image |"
    echo "|---|---|"
    for i in "${!PLAN_NAMES[@]}"; do
      echo "| ${PLAN_NAMES[$i]} | \`${RELEASE_REGISTRY}/${PLAN_NAMES[$i]}:$(target_version "${PLAN_RCS[$i]}")\` |"
    done
    echo
    RL_HIGHLIGHTS_FILE="" rl_notes_document "$prev" "$src" "${CHART_PREFIX}${chart_final}"
  } > "${OUT_DIR}/notes.md"
}

# write_provenance_map TAG ASSET [VLLM_TAG VLLM_ASSET]: the GitHub Release TAG carries the
# provenance of every artifact this run signed, as the one asset ASSET, except the
# kubemoot-vllm chart, whose provenance goes to its own release VLLM_TAG as VLLM_ASSET.
write_provenance_map() {
  local name digest tag asset
  : > "${OUT_DIR}/provenance.tsv"
  while IFS=$'\t' read -r name digest; do
    tag="$1"; asset="$2"
    if [ -n "${3:-}" ] && [ "${name##*/}" = "${VLLM_DIR##*/}" ]; then tag="$3"; asset="$4"; fi
    printf '%s\t%s\t%s\t%s\n' "$tag" "$asset" "$name" "$digest" >> "${OUT_DIR}/provenance.tsv"
  done < "${OUT_DIR}/subjects.tsv"
}

# write_dashboard_assets TAG: the Grafana dashboards of the chart being published, for
# the GitHub Release TAG to carry as assets, so Grafana users can import them without
# the chart. They are the chart's own files, read from the checkout it is packaged from.
write_dashboard_assets() {
  local f
  : > "${OUT_DIR}/assets.tsv"
  rm -rf "${OUT_DIR}/dashboards"
  mkdir -p "${OUT_DIR}/dashboards"
  for f in "${RL_CHECKOUT}/${CHART_DIR}/dashboards/"*.json; do
    [ -f "$f" ] || continue
    # A broken dashboard stops the run before anything is published.
    jq -e . "$f" >/dev/null 2>&1 || die "dashboard ${f##*/} is not valid JSON"
    cp "$f" "${OUT_DIR}/dashboards/"
    printf '%s\t%s\n' "$1" "dashboards/${f##*/}" >> "${OUT_DIR}/assets.tsv"
  done
}

# refuse_published_candidate VERSION: in candidate mode, a candidate whose chart the release
# registry already holds is refused (a candidate is published once; its images and chart are
# immutable there).
refuse_published_candidate() {
  local digest
  is_candidate_mode || return 0
  digest=$(crane digest "${RELEASE_REGISTRY}/charts/kubemoot-operator:$1" 2>/dev/null || true)
  [ -z "$digest" ] || die "candidate ${1} is already published (${RELEASE_REGISTRY}/charts/kubemoot-operator:${1} is ${digest})"
}

# write_candidate_notes SRC CHART_RC VERSION PREV: the notes of a candidate's GitHub
# Release, one paragraph: what it is, and the commit list when there is one to link.
write_candidate_notes() {
  local rc="$2" version="$3" prev="$4" base link
  base="${GITHUB_SERVER_URL:-https://github.com}/${GITHUB_REPOSITORY:-}"
  if [ -z "${GITHUB_REPOSITORY:-}" ]; then link=""
  elif [ -n "$prev" ]; then link=" Commits: ${base}/compare/${prev}...${rc}"
  else link=" Commits: ${base}/commits/${rc}"
  fi
  printf 'Release candidate %s of Kubemoot %s, published for testing. It is not a release.%s\n' \
    "$version" "$(rl_final_of "$version")" "$link" > "${OUT_DIR}/notes.md"
}

# plan_tags_and_notes SRC CHART_RC TARGET PREV: the final tags (none for a candidate) and
# the notes of the GitHub Releases this run writes.
plan_tags_and_notes() {
  local src="$1" chart_rc="$2" target="$3" prev="$4"
  if is_candidate_mode; then
    write_candidate_notes "$src" "$chart_rc" "$target" "$prev"
    return 0
  fi
  rl_make_tag "${CHART_PREFIX}${target}" "$chart_rc"
  write_notes "$src" "$target" "$prev"
  [ -n "$VLLM_RC" ] || return 0
  rl_make_tag "${VLLM_PREFIX}${VLLM_FINAL}" "$VLLM_RC"
  write_vllm_notes
}

# add_releases CHART_RC TARGET: the GitHub Releases to write and the provenance each one
# carries. A candidate's is a prerelease on the candidate's own tag.
add_releases() {
  local chart_rc="$1" target="$2" tag="$1" title="Kubemoot $2" vtag="${VLLM_PREFIX}${VLLM_FINAL}"
  local asset="kubemoot_${2}.intoto.jsonl" extra=()
  if is_candidate_mode; then
    title="${title} (release candidate)"
  else
    tag="${CHART_PREFIX}${target}"
  fi
  rl_add_release "${OUT_DIR}" "$tag" "$title" notes.md
  if [ -n "$VLLM_RC" ]; then
    rl_add_release "${OUT_DIR}" "$vtag" "kubemoot-vllm chart ${VLLM_FINAL}" notes-vllm.md
    extra=("$vtag" "kubemoot-vllm_${VLLM_FINAL}.intoto.jsonl")
  fi
  write_provenance_map "$tag" "$asset" "${extra[@]}"
}

main() {
  local point chart_rc chart_final target src prev i
  point=$(rl_resolve_point "$RC_TAG")
  chart_rc=$(rl_latest_rc "$CHART_PREFIX" "$point")
  [ -n "$chart_rc" ] || die "no ${CHART_PREFIX}*-rc.* tag at or before ${RC_TAG}"
  chart_final=$(rl_final_of "${chart_rc#"$CHART_PREFIX"}")
  rl_tag_exists "${CHART_PREFIX}${chart_final}" && die "${CHART_PREFIX}${chart_final} is already released"
  target=$(target_version "${chart_rc#"$CHART_PREFIX"}")
  refuse_published_candidate "$target"
  # A highlights file written for another release stops the run before anything is pushed.
  is_candidate_mode || release_highlights "$chart_final" >/dev/null
  src=$(git rev-list -n 1 "$chart_rc")
  prev=$(previous_release "$src")
  echo "Publishing ${chart_rc} (commit ${src}) to operator chart ${target}; candidate: ${PUBLISH_CANDIDATE}; dry run: ${DRY_RUN}"
  rl_sign_preflight "${OUT_DIR}"

  candidate_chart "${chart_rc#"$CHART_PREFIX"}"
  collect_pins "$CANDIDATE"
  collect_standalone "$src"

  # Package and check the chart before the first push.
  : > "${OUT_DIR}/releases.tsv"
  rl_checkout_at "$src"
  package_operator_chart "$RL_CHECKOUT" "$CANDIDATE" "$target"
  write_dashboard_assets "${CHART_PREFIX}${target}"
  plan_vllm_chart "$point"
  package_vllm_chart

  for i in "${!PLAN_NAMES[@]}"; do
    publish_image "${PLAN_NAMES[$i]}" "${PLAN_RCS[$i]}"
    tag_final "$(component_tag_prefix "${PLAN_NAMES[$i]}")" "${PLAN_RCS[$i]}"
  done
  push_charts

  plan_tags_and_notes "$src" "$chart_rc" "$target" "$prev"
  rl_push_new_tags
  add_releases "$chart_rc" "$target"
  output chart_version "$target"
  output subjects "$(rl_sign_subjects_json)"
}

# Sourced (by the tests), it defines the functions and runs nothing.
if [ "${BASH_SOURCE[0]}" = "$0" ]; then
  main "$@"
fi
