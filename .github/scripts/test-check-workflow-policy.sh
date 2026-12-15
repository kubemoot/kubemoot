#!/usr/bin/env bash
# Tests check-workflow-policy.sh: each fixture is one file in a scratch .github tree.
set -uo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
check="${here}/check-workflow-policy.sh"
scratch="$(mktemp -d)"
trap 'rm -rf "${scratch}"' EXIT
fail=0
sha="3d3c42e5aac5ba805825da76410c181273ba90b1"

# expect NAME WANT(0 pass, 1 fail) KIND(workflows|actions) CONTENT
expect() {
  local name="$1" want="$2" kind="$3" content="$4" got dir="${scratch}/w"
  rm -rf "${dir}"
  if [ "${kind}" = workflows ]; then
    mkdir -p "${dir}/.github/workflows"
    printf '%s\n' "${content}" > "${dir}/.github/workflows/wf.yaml"
  else
    mkdir -p "${dir}/.github/actions/a"
    printf '%s\n' "${content}" > "${dir}/.github/actions/a/action.yml"
  fi
  (cd "${dir}" && "${check}" >/dev/null 2>&1)
  got=$?
  if [ "${got}" -eq "${want}" ]; then echo "ok   ${name}"; else echo "FAIL ${name} (exit ${got}, want ${want})"; fail=1; fi
}

good=$'name: x\non: [push]\npermissions:\n  contents: read\njobs:\n  a:\n    runs-on: ubuntu-latest\n    steps:\n      - uses: actions/checkout@'"${sha}"$' # v7.0.1\n'

expect "a pinned workflow with permissions passes" 0 workflows "${good}"
expect "empty permissions pass" 0 workflows $'on: push\npermissions: {}\njobs: {}'
expect "no top-level permissions fails" 1 workflows $'on: push\njobs:\n  a:\n    permissions:\n      contents: read\n    runs-on: x'
expect "a commented permissions line does not count" 1 workflows $'on: push\n# permissions: {}\njobs: {}'
expect "an indented permissions key does not count" 1 workflows $'on: push\njobs:\n  a:\n    permissions: {}'
expect "a tag fails" 1 workflows "${good//@${sha}/@v4}"
expect "a branch fails" 1 workflows "${good//@${sha}/@main}"
expect "a short sha fails" 1 workflows "${good//@${sha}/@3d3c42e}"
expect "an uppercase sha fails" 1 workflows "${good//@${sha}/@${sha^^}}"
expect "a 41 character sha fails" 1 workflows "${good//@${sha}/@${sha}0}"
expect "no ref at all fails" 1 workflows "${good//@${sha}/}"
expect "a quoted pinned ref passes" 0 workflows "${good//uses: actions\/checkout@${sha}/uses: \"actions/checkout@${sha}\"}"
expect "a local action passes" 0 workflows $'on: push\npermissions: {}\njobs:\n  a:\n    steps:\n      - uses: ./.github/actions/setup'
expect "a local reusable workflow passes" 0 workflows $'on: push\npermissions: {}\njobs:\n  a:\n    uses: ./.github/workflows/other.yaml'
expect "a reusable workflow by tag fails" 1 workflows $'on: push\npermissions: {}\njobs:\n  a:\n    uses: kubemoot/release-actions/.github/workflows/all-checks.yaml@v0.10.0'
expect "a reusable workflow by sha passes" 0 workflows $'on: push\npermissions: {}\njobs:\n  a:\n    uses: kubemoot/release-actions/.github/workflows/all-checks.yaml@'"${sha}"
expect "a docker image by digest passes" 0 workflows $'on: push\npermissions: {}\njobs:\n  a:\n    steps:\n      - uses: docker://alpine@sha256:'"$(printf 'a%.0s' {1..64})"
expect "a docker image by tag fails" 1 workflows $'on: push\npermissions: {}\njobs:\n  a:\n    steps:\n      - uses: docker://alpine:3.20'
expect "an unpinned use in a comment passes" 0 workflows $'on: push\npermissions: {}\n# uses: actions/checkout@v4\njobs: {}'
expect "pull_request_target fails" 1 workflows $'on:\n  pull_request_target:\n    types: [opened]\npermissions: {}\njobs: {}'
expect "pull_request_target in a list fails" 1 workflows $'on: [push, pull_request_target]\npermissions: {}\njobs: {}'
expect "pull_request_target in a comment passes" 0 workflows $'on: push # never pull_request_target\npermissions: {}\njobs: {}'
expect "pull_request passes" 0 workflows $'on: pull_request\npermissions: {}\njobs: {}'
expect "a composite action by tag fails" 1 actions $'name: a\nruns:\n  using: composite\n  steps:\n    - uses: actions/cache@v4'
expect "a composite action by sha passes" 0 actions $'name: a\nruns:\n  using: composite\n  steps:\n    - uses: actions/cache@'"${sha}"
expect "a composite action needs no permissions" 0 actions $'name: a\nruns:\n  using: composite\n  steps: []'

# Defaults and usage: a missing directory is a usage error; a tree with no workflows passes.
(cd "${scratch}" && "${check}" "${scratch}/none" >/dev/null 2>&1)
got=$?
if [ "${got}" -eq 2 ]; then echo "ok   a missing directory is a usage error"; else echo "FAIL a missing directory (exit ${got}, want 2)"; fail=1; fi
mkdir -p "${scratch}/empty/.github"
(cd "${scratch}/empty" && "${check}" >/dev/null 2>&1)
got=$?
if [ "${got}" -eq 0 ]; then echo "ok   a tree with no workflows passes"; else echo "FAIL no workflows (exit ${got}, want 0)"; fail=1; fi

# Several problems are all reported, not only the first.
mkdir -p "${scratch}/many/.github/workflows"
printf 'on: push\njobs:\n  a:\n    steps:\n      - uses: a/b@v1\n      - uses: c/d@v2\n' > "${scratch}/many/.github/workflows/wf.yaml"
out="$(cd "${scratch}/many" && "${check}" 2>&1)"
if [ "$(grep -c '^::error' <<<"${out}")" -eq 3 ]; then echo "ok   every problem is reported"; else echo "FAIL expected 3 errors, got: ${out}"; fail=1; fi

exit "${fail}"
