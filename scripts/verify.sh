#!/usr/bin/env bash
# The one local command for this repository: runs what CI's short gate runs for a project, so
# local and CI cannot drift. Each project's CI job calls it with the project name; the
# pre-push hook calls it with none and it verifies the projects the push changed.
#
# Usage: scripts/verify.sh [all | PROJECT]...     (make verify, make verify-<project>)
#   no argument  the projects changed since origin/main (and the working tree)
#   --push       first argument: lint and compile only, no tests (what the pre-push hook runs).
#                The tests of the touched code are run while developing, and CI runs every
#                project's full short gate before a merge, so the push does not run them a third time.
#   all          every project
#
# Projects and what each runs (the matching CI workflow is .github/workflows/ci-<project>.yaml):
#   operator          make -C operator verify: tidy check, lint, short tests, generated files;
#                     then scripts/check-go-tidy.sh, the tidy check of every Go module of the tree
#   Go modules        accelerator-mcp agent-sidecar code-sandbox crew-liaison
#                     discussion-gateway fitness-runner harness-shim mcp-bridge moot-store
#                     query-service-go scheduling-mcp workspace-access:
#                     tidy check, vet, golangci-lint, go test -short
#                     (harness-shim adds its conformance and goose download tests)
#   Gradle            agent-runtime indexer mcp-gateway placement-service: ./gradlew build
#                     (build runs the tests and the checkstyle checks)
#   dashboard         brand copies, then npm run verify (type check, lint, tests, build)
#   query-service     ruff and the unit tests
#   chart             helm lint and the chart render tests
#   release-scripts   brand copies, neutral names, shellcheck, release path filters,
#                     actionlint and the short shell tests
# Tools: go, java 25, node and npm, python3, helm, shellcheck as the project needs them.
set -euo pipefail

# A git hook runs with GIT_DIR set, and then `git rev-parse --show-toplevel` in a module directory
# answers that directory; the lint and generated-file scripts rely on it.
unset GIT_DIR GIT_WORK_TREE GIT_INDEX_FILE

repo="$(cd "$(dirname "$0")/.." && pwd)"
cd "${repo}"

GO_MODULES=(accelerator-mcp agent-sidecar code-sandbox crew-liaison discussion-gateway fitness-runner harness-shim mcp-bridge moot-store query-service-go scheduling-mcp workspace-access)
GRADLE_PROJECTS=(agent-runtime indexer mcp-gateway placement-service)
PROJECTS=(operator "${GO_MODULES[@]}" "${GRADLE_PROJECTS[@]}" dashboard query-service chart release-scripts)
CACHE="${XDG_CACHE_HOME:-${HOME}/.cache}/kubemoot-verify"

# changed_files: paths changed since the merge base with origin/main, plus uncommitted ones.
changed_files() {
  local base
  base="$(git merge-base HEAD origin/main 2>/dev/null || echo HEAD)"
  { git diff --name-only "${base}" HEAD; git diff --name-only HEAD; git ls-files --others --exclude-standard; } | sort -u
}

# projects_for: the projects the changed paths belong to, one per line. A change to the shared
# lint configuration belongs to every Go project.
projects_for() {
  local f
  while IFS= read -r f; do
    case "${f}" in
      operator/chart/*|dashboard/charts/*|vllm/charts/*|quickstart/operator-values.yaml) echo chart ;;
      operator/*) echo operator ;;
      .golangci.yml|.github/scripts/golangci-lint.sh)
        printf '%s\n' operator "${GO_MODULES[@]}" ;;
      dashboard/*) echo dashboard ;;
      placement-core/*) printf '%s\n' placement-service agent-runtime ;;
      query-service/*) echo query-service ;;
      # The release scripts check the version fields of every chart, the architecture trees' included.
      architecture/*/Chart.yaml|.github/*|scripts/*|k8s/*) echo release-scripts ;;
      */*)
        local top="${f%%/*}" p
        for p in "${PROJECTS[@]}"; do
          if [ "${p}" = "${top}" ]; then echo "${p}"; fi
        done
        # harness-shim's conformance test builds against the sidecar; its files are shellchecked
        # with the release scripts.
        if [ "${top}" = harness-shim ]; then echo release-scripts; fi
        if [ "${top}" = agent-sidecar ]; then echo harness-shim; fi ;;
    esac
  done | sort -u
}

# release_actions_dir: a checkout of kubemoot/release-actions at the commit the workflow pins,
# fetched by commit id so git verifies the content, cached. CI's setup action exports
# RELEASE_LIB and BUILD_IMAGE_DIR itself; CI never fetches.
release_actions_dir() {
  if [ -n "${CI:-}" ]; then echo "verify: RELEASE_LIB is not set; the release-actions setup action sets it in CI" >&2; return 1; fi
  local sha dir
  sha="$(sed -n 's|.*kubemoot/release-actions/setup@\([0-9a-f]\{40\}\).*|\1|p' .github/workflows/ci-release-scripts.yaml | head -1)"
  [ -n "${sha}" ] || { echo "verify: no release-actions pin in ci-release-scripts.yaml; set RELEASE_LIB" >&2; return 1; }
  dir="${CACHE}/release-actions-${sha}"
  if [ "$(git -C "${dir}" rev-parse HEAD 2>/dev/null || true)" != "${sha}" ]; then
    rm -rf "${dir}"
    mkdir -p "${dir}"
    git -C "${dir}" init -q
    git -C "${dir}" fetch -q --depth 1 https://github.com/kubemoot/release-actions.git "${sha}"
    git -C "${dir}" checkout -q FETCH_HEAD
  fi
  echo "${dir}"
}

verify_operator() {
  make -C operator verify
  # Every Go module of the tree, not only the changed ones: an operator change can leave another module's go.sum stale.
  scripts/check-go-tidy.sh
}

# verify_go_module MODULE: the short CI steps of a Go module's test job.
verify_go_module() {
  (
    cd "$1"
    go mod tidy -diff
    go vet ./...
    ../.github/scripts/golangci-lint.sh
    go test -short ./...
  )
  if [ "$1" = harness-shim ]; then
    # The shim, with a fake goose, answers the sidecar's real A2A client.
    (cd agent-sidecar && go test -run 'TheHarnessShim' ./internal/a2a/)
    bash harness-shim/test-fetch-goose.sh
  fi
}

verify_gradle() {
  case "$1" in
    placement-service)
      # The shared library has its own build; it is tested here too because the service packages it.
      (cd placement-core && ./gradlew build)
      (cd placement-service && ./gradlew build) ;;
    *) (cd "$1" && ./gradlew build) ;;
  esac
}

verify_dashboard() {
  dashboard/scripts/brand-sync.sh check
  dashboard/scripts/brand-sync.test.sh
  (cd dashboard && { [ -d node_modules ] || npm ci; } && npm run verify)
}

# The lint and test tools of query-service at the hash-locked versions: the interpreter on PATH
# when it already has them (CI installs them), else a cached virtual environment.
query_service_python() {
  if command -v ruff >/dev/null; then command -v python3; return; fi
  local key venv
  key="$(cat query-service/requirements.txt query-service/requirements-lint.txt | sha256sum | cut -c1-12)"
  venv="${CACHE}/query-service-${key}"
  if [ ! -x "${venv}/bin/python" ]; then
    python3 -m venv "${venv}"
    (cd query-service && "${venv}/bin/python" -m pip install --quiet --require-hashes -r requirements.txt -r requirements-lint.txt)
  fi
  echo "${venv}/bin/python"
}

verify_query_service() {
  local py
  py="$(query_service_python)"
  (
    cd query-service
    PATH="$(dirname "${py}"):${PATH}"
    ruff check .
    "${py}" -m unittest discover -s . -p 'test_*.py' -v
  )
}

verify_chart() {
  helm dependency build operator/chart/kubemoot-operator
  helm lint operator/chart/kubemoot-operator
  helm lint operator/chart/kubemoot-operator -f quickstart/operator-values.yaml
  # Every chart render test runs: a new operator/chart/test-*.sh needs no list entry.
  local t
  for t in operator/chart/test-*.sh; do
    "${t}"
  done
  vllm/charts/test-kubemoot-vllm.sh
  # SonarQube's Kubernetes rules (RBAC wildcards, container requests and limits) on the rendered charts.
  .github/scripts/check-chart-manifests.sh
}

verify_release_scripts() {
  # The tests source release-lib.sh and run the build-image scripts of release-actions.
  if [ -z "${RELEASE_LIB:-}" ] || [ -z "${BUILD_IMAGE_DIR:-}" ]; then
    local ra
    ra="$(release_actions_dir)"
    export RELEASE_LIB="${ra}/release-lib.sh" BUILD_IMAGE_DIR="${ra}/build-image"
  fi
  scripts/brand-sync.sh check
  scripts/brand-sync.test.sh
  # Nothing one install owns (its host, a named outside service) in what every install ships.
  scripts/check-neutral-names.sh
  scripts/check-neutral-names.test.sh
  # The local kind trial loop (fakes for ko, kind and kubectl).
  scripts/dev-load.test.sh
  # Every Go module of the tree is tidy (the check itself runs with the operator).
  scripts/check-go-tidy.test.sh
  lint_shell_scripts
  bash .github/scripts/check-release-paths.sh
  # Every hosted arm64 job holds no secret, and every image workflow has its arm64 half and index.
  bash .github/scripts/check-arm64-jobs.sh
  # No job checks out into the workspace root after a checkout into a path (the checkout would delete the first one).
  bash .github/scripts/check-workflow-checkouts.sh
  # No release-actions pin may name a branch (agent/...): the steward swaps a stand-in pin for the merged sha, and CI fails
  # until it does. Locally it only warns, so a branch can carry its pins until then.
  bash "$(dirname "${RELEASE_LIB}")/check-branch-pins.sh"
  # Every workflow and composite action is linted with actionlint (.github/actionlint.yaml names
  # the self-hosted runner label), at a pinned version.
  lint_workflows
  # The short shell tests are found, not listed (run-shell-tests.sh); the medium and long tests
  # run in the Staging workflow.
  bash .github/scripts/run-shell-tests.sh short
  bash .github/scripts/test-osv-ignores.sh --self
  bash .github/scripts/test-osv-ignores.sh
}

# The shell lint and the workflow lint, shared by the full gate and the push gate.
lint_shell_scripts() {
  shellcheck -x .github/scripts/*.sh harness-shim/*.sh scripts/check-neutral-names.sh scripts/check-neutral-names.test.sh scripts/check-go-tidy.sh scripts/check-go-tidy.test.sh scripts/dev-load.sh scripts/dev-load.test.sh scripts/verify.sh k8s/tests/job/*.sh k8s/tests/lib.test.sh k8s/tests/lib-modelserver.sh k8s/tests/lib-ask.sh k8s/tests/lib-timescale.sh k8s/tests/ask.test.sh k8s/tests/timescale.test.sh
}

lint_workflows() {
  go install github.com/rhysd/actionlint/cmd/actionlint@v1.7.12
  "$(go env GOPATH)/bin/actionlint"
}

# run CMD...: prints the command, and runs it unless VERIFY_DRY_RUN is set (the test reads the plan).
run() {
  echo "+ $*"
  if [ -z "${VERIFY_DRY_RUN:-}" ]; then "$@"; fi
}

# The lint of query-service, with ruff from PATH or from the cached environment.
push_query_service() {
  local ruff
  ruff="$(command -v ruff || echo "$(dirname "$(query_service_python)")/ruff")"
  (cd query-service && run "${ruff}" check .)
}

# push_project PROJECT: lint and compile only. No test runs here.
push_project() {
  local p="$1" m
  for m in "${GO_MODULES[@]}"; do
    if [ "${m}" = "${p}" ]; then
      (cd "${p}" && run go vet ./... && run ../.github/scripts/golangci-lint.sh)
      return
    fi
  done
  for m in "${GRADLE_PROJECTS[@]}"; do
    if [ "${m}" = "${p}" ]; then
      (cd "${p}" && run ./gradlew checkstyleMain checkstyleTest compileTestJava)
      return
    fi
  done
  case "${p}" in
    operator) run make -C operator lint ;;
    dashboard) (cd dashboard && { [ -d node_modules ] || run npm ci; } && run npm run check && run npm run lint) ;;
    query-service) push_query_service ;;
    chart)
      run helm dependency build operator/chart/kubemoot-operator
      run helm lint operator/chart/kubemoot-operator
      run helm lint operator/chart/kubemoot-operator -f quickstart/operator-values.yaml ;;
    release-scripts) run lint_shell_scripts && run lint_workflows ;;
    *) echo "verify: unknown project '${p}' (${PROJECTS[*]}, all)" >&2; return 2 ;;
  esac
}

run_project() {
  local p="$1" m
  for m in "${GO_MODULES[@]}"; do
    if [ "${m}" = "${p}" ]; then verify_go_module "${p}"; return; fi
  done
  for m in "${GRADLE_PROJECTS[@]}"; do
    if [ "${m}" = "${p}" ]; then verify_gradle "${p}"; return; fi
  done
  case "${p}" in
    operator) verify_operator ;;
    dashboard) verify_dashboard ;;
    query-service) verify_query_service ;;
    chart) verify_chart ;;
    release-scripts) verify_release_scripts ;;
    *) echo "verify: unknown project '${p}' (${PROJECTS[*]}, all)" >&2; return 2 ;;
  esac
}

mode=run_project
if [ "${1:-}" = --push ]; then mode=push_project; shift; fi
targets=("$@")
if [ "${#targets[@]}" -eq 0 ]; then
  mapfile -t targets < <(changed_files | projects_for)
  if [ "${#targets[@]}" -eq 0 ]; then echo "verify: no project changed"; exit 0; fi
elif [ "${targets[0]}" = all ]; then
  targets=("${PROJECTS[@]}")
fi

for t in "${targets[@]}"; do
  echo "==> verify ${t}"
  ("${mode}" "${t}")
done
echo "verify: ${targets[*]} passed"
