#!/usr/bin/env bash
# Shared by the arm64-prepare-*.sh scripts, which the shared hosted arm64 job of kubemoot/release-actions
# (build-arm64-image.yaml, input `prepare`) runs to stage the application directory of one image.
#
# The contract of a prepare script: it is run from the repository root with
#   APP_DIR    the directory to stage the application into (exists)
#   ARGS_FILE  a file to append the arguments of build-image-arm64.sh to, one argument per line
#              (--builder, --run-image, --buildpack, --env, ...); the shared job adds --sha itself
# and the script's own arguments (the workflow input `prepare-args`).
# Sourced; defines functions only.

# a64_die MESSAGE: an error annotation, then exit 1.
a64_die() { echo "::error::$*" >&2; exit 1; }

# a64_need_dirs: the contract's two variables are set.
a64_need_dirs() {
  [ -n "${APP_DIR:-}" ] && [ -d "${APP_DIR}" ] || a64_die "APP_DIR must name an existing directory"
  [ -n "${ARGS_FILE:-}" ] || a64_die "ARGS_FILE must name the file for the build arguments"
}

# a64_match NAME VALUE REGEX: VALUE matches REGEX, else an error naming NAME.
a64_match() {
  [[ "$2" =~ $3 ]] || a64_die "bad $1: $2"
}

# a64_emit ARG...: append build-image-arm64.sh arguments, one per line.
a64_emit() { printf '%s\n' "$@" >> "${ARGS_FILE}"; }

# a64_emit_oci LICENSE: the OCI label environment every Paketo image carries.
a64_emit_oci() {
  a64_emit --env BP_OCI_SOURCE=https://github.com/kubemoot/kubemoot \
    --env "BP_OCI_LICENSES=$1" --env "BP_OCI_REVISION=${GITHUB_SHA:?GITHUB_SHA required}"
}
