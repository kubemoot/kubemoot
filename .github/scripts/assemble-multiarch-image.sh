#!/usr/bin/env bash
# Turn the single-architecture (linux/amd64) image of a statically linked Go binary into a
# multi-architecture index, with no emulation and no privilege.
#
# The Paketo build in the cluster makes the amd64 image and pushes it to <image>:<sha>.
# The lifecycle cannot build for arm64 there (the build pod is amd64 and runs the
# buildpacks), but a static Go binary needs no build step on the target: this script
# appends the cross-compiled arm64 binary as one layer onto the arm64 variant of the same
# pinned run image (run-static: ca-certificates and tzdata, no libc), sets the process
# the way the Procfile buildpack does (the binary, started directly), copies the OCI
# labels of the amd64 image, and pushes an index of the two images over <image>:<sha>.
# The release retags and copies that tag by digest, so the index travels as one artifact
# and cosign signs the index digest.
#
# Usage: assemble-multiarch-image.sh [options] IMAGE SHA BINARY ARM64_BINARY BASE
#   IMAGE          the repository, e.g. <registry>/kubemoot/mcp-bridge
#   SHA            the commit SHA; the amd64 image is IMAGE:SHA and the index replaces it
#   BINARY         the file name of the binary in the image (/workspace/<BINARY>)
#   ARM64_BINARY   the cross-compiled linux/arm64 binary to add
#   BASE           the pinned run image, by tag and digest, whose index holds an arm64 image
# Options:
#   --uid UID:GID  the user of the arm64 image (default: the base image's own)
# Env: CRANE (crane), already logged in to the registry. Every call passes --insecure,
#   which Harbor needs (plain HTTP) and which still tries TLS first for the base registry.
# Tested by test-assemble-multiarch-image.sh.
set -euo pipefail

die() { echo "assemble-multiarch-image: $*" >&2; exit 2; }

crane_() { "${CRANE:-crane}" --insecure "$@"; }

# media_type REF: the media type of the manifest REF resolves to.
media_type() {
  crane_ manifest "$1" | jq -r '.mediaType // empty'
}

# is_index MEDIA_TYPE: true for an OCI index or a Docker manifest list.
is_index() {
  case "$1" in
    application/vnd.oci.image.index.v1+json | application/vnd.docker.distribution.manifest.list.v2+json) return 0 ;;
    *) return 1 ;;
  esac
}

# oci_label_args IMAGE_REF: one "-l key=value" pair per line for each org.opencontainers
# label of the image, so the arm64 image states the same source, license and revision.
oci_label_args() {
  crane_ config "$1" | jq -r '(.config.Labels // {}) | to_entries[]
    | select(.key | startswith("org.opencontainers.")) | "-l\n\(.key)=\(.value)"'
}

# make_layer BINARY_FILE NAME OUT_TAR: a tar with /workspace/<NAME>, mode 0755, owned by
# root (any uid the pod sets can run it, none can replace it).
make_layer() {
  local file="$1" name="$2" out="$3" stage
  stage="$(mktemp -d)"
  mkdir "${stage}/workspace"
  install -m 0755 "$file" "${stage}/workspace/${name}"
  tar --owner=0 --group=0 --numeric-owner --sort=name --mtime='@0' -C "$stage" -cf "$out" workspace
  rm -rf "$stage"
}

main() {
  local user=""
  while [ $# -gt 0 ]; do
    case "$1" in
      --uid) user="${2:?--uid needs a value}"; shift 2 ;;
      --) shift; break ;;
      -*) die "unknown option: $1" ;;
      *) break ;;
    esac
  done
  [ $# -eq 5 ] || die "usage: assemble-multiarch-image.sh [--uid UID:GID] IMAGE SHA BINARY ARM64_BINARY BASE"
  local image="$1" sha="$2" name="$3" arm_binary="$4" base="$5"
  [ -n "$image" ] || die "IMAGE is empty"
  [[ "$sha" =~ ^[0-9a-f]{40}$ ]] || die "SHA must be a full commit SHA, got: ${sha}"
  [[ "$name" =~ ^[A-Za-z0-9][A-Za-z0-9._-]*$ ]] || die "bad binary name: ${name}"
  [ -f "$arm_binary" ] || die "arm64 binary not found: ${arm_binary}"
  [[ "$base" == *@sha256:* ]] || die "BASE must be pinned by digest: ${base}"

  local amd_ref="${image}:${sha}" amd_type amd_digest
  amd_type="$(media_type "$amd_ref")" || die "cannot read ${amd_ref}"
  # Idempotent: a rerun after the index was pushed has nothing to do.
  if is_index "$amd_type"; then
    echo "${amd_ref} is already an index; nothing to assemble"
    return 0
  fi
  amd_digest="$(crane_ digest "$amd_ref")"
  [ "$(crane_ config "$amd_ref" | jq -r '.architecture')" = amd64 ] || die "${amd_ref} is not an amd64 image"

  local work arm_tag arm_digest
  work="$(mktemp -d)"
  trap 'rm -rf "${work:-}"' RETURN
  make_layer "$arm_binary" "$name" "${work}/layer.tar"

  # The arm64 image is pushed under a throwaway tag, then referenced by digest.
  arm_tag="${image}:${sha}-arm64"
  crane_ append --platform linux/arm64 --base "$base" --new_layer "${work}/layer.tar" --new_tag "$arm_tag" >/dev/null \
    || die "cannot append the arm64 layer onto ${base}"
  local labels=() line
  while IFS= read -r line; do labels+=("$line"); done < <(oci_label_args "$amd_ref")
  local mutate=(--entrypoint "/workspace/${name}" --workdir /workspace)
  [ -z "$user" ] || mutate+=(--user "$user")
  crane_ mutate "$arm_tag" "${mutate[@]}" ${labels[@]+"${labels[@]}"} --tag "$arm_tag" >/dev/null \
    || die "cannot set the arm64 image's process"
  arm_digest="$(crane_ digest "$arm_tag")"
  [ "$(crane_ config "${image}@${arm_digest}" | jq -r '.architecture')" = arm64 ] \
    || die "the appended image is not arm64: ${base} has no arm64 image"

  crane_ index append --tag "$amd_ref" \
    --manifest "${image}@${amd_digest}" --manifest "${image}@${arm_digest}" >/dev/null \
    || die "cannot push the index ${amd_ref}"
  echo "${amd_ref}: index of amd64 ${amd_digest} and arm64 ${arm_digest}"
}

if [ "${BASH_SOURCE[0]}" = "$0" ]; then
  main "$@"
fi
