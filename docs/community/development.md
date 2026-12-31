---
title: "Development Guide"
weight: 15
description: "Set up a development environment: repository layout, prerequisites, and how to build and test each component."
aliases:
  - /docs/contributing/contributor-guide/
---

This guide covers the repository layout and how to build and test each component. The
process for issues, ideas, and pull requests is on the [Contributing](../contributing/)
page; the conventions a change is expected to follow are summarized at the end of this
one.

## Repositories

| Repository | What it holds |
|------------|---------------|
| [kubemoot](https://github.com/kubemoot/kubemoot) | The operator, agent runtime, dashboard, MCP components, and the component docs |
| [crews](https://github.com/kubemoot/crews) | Packaged crews as Helm charts |
| [kmoot](https://github.com/kubemoot/kmoot) | The command-line tool |
| [vscode-crewforge](https://github.com/kubemoot/vscode-crewforge) | CrewForge for VS Code |
| [kubemoot-docs](https://github.com/kubemoot/kubemoot-docs) | This site: the Hugo and Docsy shell and the cross-cutting chapters |

## Layout of the kubemoot repository

| Component | Path | Language / stack |
|-----------|------|------------------|
| Operator | `operator/` | Go, controller-runtime, kubebuilder CRDs |
| Agent runtime | `agent-runtime/` | Java / Quarkus + LangChain4j (GraalVM Community native) |
| Dashboard | `dashboard/` | SvelteKit |
| MCP bridge, scheduling and tool servers | `mcp-bridge/`, `scheduling-mcp/`, `accelerator-mcp/`, `workspace-access/`, `code-sandbox/` | Go |
| MCP gateway | `mcp-gateway/` | Java |
| Discussion gateway, crew liaison, fitness runner | `discussion-gateway/`, `crew-liaison/`, `fitness-runner/` | Go |
| Indexer | `indexer/` | Java |
| Moot store | `moot-store/` | Go, pgx, sqlc, golang-migrate, nats.go |
| Query service | `query-service-go/` (the default, one per crew) and `query-service/` (one pod per RAGSource, kept for one more release) | Python, Go |
| Installer manifests, quickstart CI checks | `quickstart/`, `test/quickstart/` | YAML, Shell |
| Integration tests | `k8s/tests/` | Shell |

## Prerequisites

- Go 1.27+ (operator, Go components)
- Java 25+ with Gradle (agent runtime, indexer, MCP gateway)
- Node.js 24+ (dashboard)
- `kubectl` and `helm` (v3.8+, for OCI charts)
- Access to a Kubernetes cluster; `kind` works for the quickstart

## Build and test

Every change ships with tests. Run the suite for the component you touched.

### Verify before you push

`make verify` runs what CI's short gate runs for the projects your branch changed since
`origin/main`: lint, the short tests, formatting and generated-file checks. `make
verify-<project>` runs one (`verify-operator`, `verify-dashboard`, `verify-indexer`, and so on;
the list is in `scripts/verify.sh`) and `make verify-all` runs every project. Each CI job calls
the same command, so local and CI cannot drift. A pre-push hook runs `make verify-push` for you:
lint and compile only, no tests, so a push takes a minute or two. Run `make verify` yourself for
the code you touched before you push; CI runs it for every project before a merge.
Enable the hook once per clone with `pre-commit install --hook-type pre-push` (install
[pre-commit](https://pre-commit.com) with `pipx install pre-commit`). CI stays the authority.

The operator's verify also runs `scripts/check-go-tidy.sh`, which runs `go mod tidy -diff` in every
directory that holds a `go.mod` (not only the modules you changed) and names each module whose
`go.mod` or `go.sum` has drifted; fix one with `go mod tidy` in that directory. When `go` itself
fails without a diff (an offline module cache, an old Go), it reports "could not check" and exits 2
instead of calling the module untidy.

**Operator** (`operator/`):

```bash
cd operator
make generate manifests   # generate code and CRD manifests
make build                # build the operator
make test-short           # the short tests: what every pull request runs (seconds to a minute)
make test                 # every test, envtest included (needs helm on PATH to render the chart's use-grant policies)
make lint                 # golangci-lint
```

To run the operator against your current kubeconfig context:

```bash
make install   # install the CRDs
make run       # run the operator locally
```

After changing the API types or RBAC markers, run `make manifests generate` (it also
copies the CRDs and the manager role into the chart) and commit the generated files.
CI regenerates them and fails when they differ from what is committed.

**Agent runtime and other Java components** (`agent-runtime/`, `indexer/`,
`mcp-gateway/`):

```bash
./gradlew build   # tests plus Checkstyle (cyclomatic complexity <= 10)
```

Checkstyle reads the shared ruleset in `config/checkstyle/checkstyle.xml`.
Use plain JUnit 5, not `@QuarkusTest`, so the suite does not require a running Ollama.

**Go components** (`mcp-bridge/`, `scheduling-mcp/`, `accelerator-mcp/`, `workspace-access/`, `code-sandbox/`,
`discussion-gateway/`, `crew-liaison/`, `fitness-runner/`):

```bash
go test ./...
../.github/scripts/golangci-lint.sh   # golangci-lint
```

Every Go module, the operator included, lints with the shared `.golangci.yml` at the
repository root (cyclomatic complexity <= 10, duplication, and the rest) at the
`GOLANGCI_LINT_VERSION` pinned in `operator/Makefile`.

The daily Release Status workflow fails, and lists the workflow, when the latest run on main of any
component release workflow failed.

**Release highlights.** The operator release notes lead with `.github/release-highlights.md`,
written during the release wave. Its first line, `<!-- release: X.Y.Z -->`, must name the version
being published, or Publish Release (a dry run too) stops before it publishes anything. Under it
come an intro and only the headings Breaking changes, New, Fixed and Faster. Publishing a
candidate does not read the file.

**Container images** are built with [Paketo buildpacks](https://paketo.io), not Dockerfiles. A Go
component's CI job builds a static binary with the Go toolchain of its `go.mod`, tests it, and the
image build packages that same binary. The image's directory (`image/`, or the component directory
for the dashboard) holds a `Procfile` that starts the process and a `buildpacks.env` of build-time
variables (`KEY=VALUE` lines; `pack build --env-file` takes it too). `build-paketo-image.yaml` builds
the image in the cluster and pushes it to Harbor. Images run as the run image's user, 1002:1001, from
`/workspace`, started by the launcher at `/cnb/process/web`.

- `dashboard/` runs Paketo Node.js on the Node.js major of `.nvmrc`. Its type check, lint, tests and
  build run in the CI `validate` job before the image build.
- `harness-shim/` packages the shim with goose. `harness-shim/fetch-goose.sh` holds the goose version
  and its sha256, and `harness-shim/stage-image.sh` prepares the files.
- `code-sandbox/` runs the Go server on Paketo Python with tini. `BP_CPYTHON_VERSION` in
  `code-sandbox/image/buildpacks.env` sets the Python minor version, and
  `code-sandbox/internal/runner/runtime_contract_test.go` states what sandboxed programs find there.

Three Dockerfiles remain, for images a buildpack cannot make: `arc-runner-image/` extends GitHub's
runner image, `k8s/tests/` is test tooling, and `query-service/` (the Python query service) stays until the Go query service replaces it.

**Native image check** (agent-runtime): the native binary is built and run without a cluster. The
CI job `native-check` starts `.github/scripts/stub-mcp-server.py` (two tools over the HTTP+SSE
transport, one retrieval source with a `docs_search` tool over streamable HTTP at `/rag/mcp`, and a
canned OpenAI-compatible model at `/v1/chat/completions`) and the binary with
`KUBEMOOT_NATIVE_SELFTEST=true`, which runs the paths native
compilation can break (result type detection with Jackson and SnakeYAML, `readTree`, a record listed
in the reflection configuration) and logs `NATIVE_SELFTEST_OK` or exits 1; the check then reads
`/tools` and expects the stub's two tools, and posts one question to `/chat`. That question first
queries the retrieval source through the RAG client, then makes real chat completions through the
OpenAI client with the tools offered: the stub's model asks for its echo tool, the binary calls it on
the stub MCP server and sends the result back, and the answer must carry the stub's text and the
summed `usage.prompt_tokens`. The stub's log must show the retrieved passage in the prompt and the
tool's result returned, and the binary's log no failed RAG query. It runs on a pull request that changes the agent-runtime
dependencies, the native configuration, `ResultType`, `NativeSelfTest` or the check itself, and on a
manual dispatch of CI Agent Runtime with `native_check`. To run it locally against a built binary:
`.github/scripts/run-native-check.sh agent-runtime/build/agent-runtime-*-runner`.

**Moot store** (`moot-store/`): one contract suite (`internal/store/contract`) runs against both
backends. `go test -short ./...` runs the NATS half (an embedded server) and the API tests, and is
what pull requests run. `go test ./...` also runs the PostgreSQL half, the medium tier, in the
staging workflow: it starts a pgvector container pinned by digest with testcontainers, or uses the
server named by `MOOT_STORE_TEST_PG_URL`. Change a query in `internal/pgstore/queries.sql` and run
`sqlc generate` in `internal/pgstore/` (sqlc 1.x); the generated `db/` package is committed. The
agent runtime's `MootStoreMemoryIT` runs its memory client against the real service: build
`go build -o /tmp/moot-store-dev ./cmd/moot-store-dev` and set `MOOT_STORE_DEV_BIN` to it.

**Query service** (`query-service/`):

```bash
pip install --require-hashes -r requirements.txt -r requirements-lint.txt
ruff check .
python -m unittest discover -s . -p 'test_*.py'
```

**Query service, Go** (`query-service-go/`): the same two commands as the Go components above
(`go test ./...` and `../.github/scripts/golangci-lint.sh`). Its README covers the registry, the
routes, and `qs-compare`, which replays a query set against the Python service and this one to show
they answer alike.

**Dashboard** (`dashboard/`):

```bash
npm install
npm test          # vitest
npm run lint      # eslint
npm run check     # svelte-check
```

**Quickstart smoke test.** For any change to the kubemoot repo, run the install on an
empty `kind` cluster. `kubectl kmoot install` installs the operator, a small CPU model, and a two-agent
crew; `test/quickstart/ask-crew.sh` then asks the crew a question and checks that an answer comes back
and that the scheduler placed every model call. CI runs the same path (the download script, then
`kubectl kmoot install --plain` with flags) against every release's images, and Publish Release runs it end to end on the release
candidate before it publishes anything: a candidate that fails the quickstart is not published.

On the candidate it then checks that the first crew a user makes works. It builds the kmoot
release candidate (the newest `vX.Y.Z-rc.N` tag of kmoot, built from source, because a kmoot
candidate publishes no binary), installs the crew `kubectl kmoot crew init` scaffolds on the same
cluster, waits until the crew's phase is Ready and its CapacityAvailable condition is True,
asks which pods run in its namespace, and checks that the answer comes from real tool output:
it must name at least one pod `kubectl get pods` lists there by its full generated name, which
a model cannot guess, and must name no pod that does not exist. It asks once and does not retry. To run it by
hand after the quickstart, put the `kubectl-kmoot` plugin on your path and run
`./test/quickstart/test-scaffolded-crew.sh`.

```bash
kind create cluster --name kubemoot
curl -fsSL https://kubemoot.org/get-kmoot | sh -s -- --plain --yes --context kind-kubemoot --model-server cpu
bash test/quickstart/ask-crew.sh
```

To install the chart and the manifests of your checkout, add `--chart operator/chart/kubemoot-operator --manifests quickstart`.

**Integration tests** run against a cluster with Kubemoot installed:

```bash
cd k8s/tests
./test-smoke.sh     # fast subset
./test-all.sh       # full suite
```

The smoke test has two tiers (`SMOKE_TIER`, default `short`). The short tier checks the operator, the CRDs, the ModelServers and the KubemootConfig and makes no model call. `SMOKE_TIER=medium` (`k8s/tests/job/run.sh` passes it through) also asks a question. It asks a Ready crew that holds discussions: one
whose coordinator Agent (`discussRole: coordinator`) lists the `general` channel in
`discussChannels`. A crew without that never orchestrates a thread, so it can not answer.
Set `SMOKE_CREW=<namespace>/<crew>` to choose the crew (the Integration Test workflow takes
it as the optional `smoke_crew` input). With no such crew and no `SMOKE_CREW` the check
skips with "no Ready crew holds discussions". The test publishes one short question on the
crew's bus subject and one on its request queue, and waits for the coordinator's `synthesis`
on each thread. A crew that stays silent fails the test with the thread id and the last
message seen, and the test then sends a stop message so the thread
does not stay active. The wait ends when the answer arrives; `ASK_TIMEOUT` (480 seconds by
default) is a safety net. It is the reference value: the cluster's time scale multiplies it, and
the log prints the wait applied (see [Timing gates and the time scale](../operating/timing-gates-and-the-time-scale/)). The post-deploy Integration Test runs this after every operator
chart release, so a Ready crew that never answers can not pass.

The smoke test also checks a ModelServer of any engine. It takes the first Ready ModelServer,
vLLM or Ollama (one without a `secretRef` first), and checks what every engine supports: the
operator published the server as Ready, and the server answers its models list at
`<endpoint>/v1/models`. For a vLLM server the endpoint is the first one it serves. The check
creates nothing. It fails when the ModelServers cannot be listed, or exist and none is Ready, and
skips when the namespace has none. A server with a `secretRef` is checked for Ready only; its models
list is not requested, since the check sends no credentials.

See `k8s/tests/README.md` for what each test covers.

### Try a change in a local kind cluster

Pushing to main takes 7 to 8 minutes to reach a cluster. To try a change to a Go component
in one to two minutes, install Kubemoot in a local kind cluster and load your build into it:

```bash
kind create cluster --name kubemoot
kubectl kmoot install                          # the released operator, as a user gets it
go install github.com/google/ko@v0.19.1   # once; the version the script pins
scripts/dev-load.sh operator           # build with ko, load into kind, roll the deployment
```

`scripts/dev-load.sh COMPONENT [--kind-name NAME] [--namespace NS] [--timeout 3m]` builds the
component with [ko](https://ko.build) (no Dockerfile), tags it with the short git sha plus
`-dev`, loads it into the kind nodes, points the deployment at it and waits for the rollout. On
a failed rollout it prints the pod's last events and log tail. It covers `operator` and
`crew-liaison`, the Go components the operator chart deploys as fixed Deployments. It refuses
Java and native components such as `agent-runtime` (use the CI path), components the operator
creates itself (it would undo the change), and any cluster that is not a local kind cluster.

It reads the cluster from `kind get kubeconfig` into a private temporary file, so your own
kubeconfig is not touched; from WSL it also reaches a cluster created in PowerShell, because
Docker Desktop is shared. The `kubectl set image` is deliberately imperative: this is for
disposable local clusters, never the homelab or any GitOps-managed cluster.

Use it to iterate on a component's behavior in a real cluster. Push a branch and merge when the
change is ready: CI is the gate, and only a merge builds the release candidate, the images
for every component, and the chart.

## Test tiers

Every test is short, medium or long, so a pull request stays fast and nothing is dropped.

| Tier | Takes | Runs |
| --- | --- | --- |
| short | under about 3 seconds per test | every pull request and every push to main (the Short CI) |
| medium | about 3 seconds to a minute | the Staging workflow and on demand |
| long | over a minute, or needs real infrastructure (an API server, a cluster, accelerators) | the Staging workflow and on demand |

The Short CI is lint for the projects a change touches plus the short tests of the components
whose files changed. It prints a warning naming the slowest jobs when it takes more than 8
minutes; move a slow test to a later tier rather than accepting a slow Short CI. Staging runs
everything else, and a release is published only from a commit where a full Staging run passed.

**Tag a new test.** An untagged test is short. Measure it (`go test -v`, the Gradle report), and
when it is slower than the short tier allows, tag it:

- **Go:** the first lines of a medium test are
  `if testing.Short() { t.Skip("medium: <why it is slow>") }`. `go test -short ./...` (`make test-short`)
  is the short tier; `go test ./...` runs every medium test too. The envtest suite
  (`TestControllers`) skips the same way, with `long:` in its message, and is run alone with
  `go test -run '^TestControllers$' ./internal/controller/` (or `make test`).
- **Java:** annotate the class with JUnit 5 `@Tag("medium")` or `@Tag("long")`
  (`org.junit.jupiter.api.Tag`). `./gradlew test` runs the short tests only; `./gradlew mediumTest`
  and `./gradlew longTest` run the others (`config/gradle/test-tiers.gradle.kts`, applied by each build).
- **Shell:** add a line `# tier: medium` or `# tier: long` among the first ten lines of the
  test script. `.github/scripts/run-shell-tests.sh short|medium|long` finds and runs the tests of a
  tier; a new `test-*.sh` or `*.test.sh` needs no workflow change.
- **OpenBao dev server:** the token store's tests against a real OpenBao (`crew-liaison/internal/tokenstore`,
  `go test ./internal/tokenstore -run 'DevServer|StoreContract'`) are medium tests. They start
  `bao server -dev` on a free loopback port and skip when no `bao` binary is on the PATH (set `BAO_BIN` to
  use another). The root token is generated for the run. `OPENBAO_ADDR` and `OPENBAO_TOKEN` still point the
  same checks at a server you run yourself.
- **The door end to end:** `TestEndToEndDoorSignInConnectLeaseRefreshAndToolCall` (`crew-liaison/internal/signin`)
  signs a person in at a fake issuer, connects an account at a fake OAuth service, leases the token,
  refreshes it and makes a tool call with it, then disconnects. It is a long test: `go test -short` skips it
  and Staging runs it.
- **A cluster end to end test:** `test/e2e/grok-build.sh` drives a real Grok Build against a crew through the
  liaison. It is a long test in `test/e2e/`, which the shell runner does not search, and only the
  `grok-build` job of the Staging workflow (under `crew_smoke`, skipped with a notice until the secret `GROK_E2E_LIAISON_TOKEN` exists) runs it (the rule `grok-e2e-staging-only` keeps it so). Its
  helpers run in the short tier (`.github/scripts/test-grok-build-e2e.sh`, against streams recorded from a
  real run).
- **The dashboard browser suite** (`dashboard/e2e/*.spec.ts`, Playwright in Chromium) is a medium test. The
  dashboard's component tests run in jsdom, which computes no layout and has no live data, so they miss a card
  that is clickable only on its title, a prompt file that folds when the page refreshes, or a filter on the
  wrong page. The suite drives the real dashboard against a real Kubemoot on kind (the operator and the
  dashboard built from the checkout, a Moot with two crews whose agents have prompt modules, no model) and
  checks one user action and one state each: card clicks, the filter each page scope shows, YAML on every
  detail page, the numbered "As sent" prompt against the agent's `system.txt`, a Copy report with no token,
  context or server address, the new-conversation screen and the menu order. The `browser` job of the Staging
  workflow runs it, never a pull request. Every UI fix adds a browser test beside its unit test
  (`dashboard/e2e/`, one file per area; `test/dashboard-browser/README.md` says how). Run it by hand with
  `bash test/dashboard-browser/run.sh` (kind, kubectl, helm, docker, go and the Node of `dashboard/.nvmrc`;
  `run.sh -g filters` runs the matching tests, `KEEP_CLUSTER=1` keeps the cluster).
- **Fuzz** targets (`func FuzzXxx`) run in Staging and in the nightly Fuzz workflow, never on a
  pull request. Their seed corpora run as plain tests in the short tier.

The crew-answer smoke test is a medium test: the Integration Test that follows every deploy runs
the short tier only (the operator is up and leading, the CRDs are installed, the ModelServers
are Ready, the KubemootConfig is present; no model call), and `smoke_tier=medium` adds the
questions to a crew.

**Run the longer tiers on demand.** Stage a branch or tag (`--ref`) and choose the checks; each input
is a boolean (all default to true, which is the full run):

```bash
# the full staging run for the tip of main (what a release needs)
gh workflow run staging.yaml --ref main

# only CodeQL, for two languages, on a branch
gh workflow run staging.yaml --ref agent/x -f lint=false -f medium_tests=false \
  -f long_tests=false -f envtest=false -f fuzz=false -f sonar=false -f crew_smoke=false \
  -f identity=false -f isolation=false -f browser=false -f install=false -f codeql_languages=go,actions

# only the operator envtest suite
gh workflow run staging.yaml --ref agent/x -f lint=false -f medium_tests=false \
  -f long_tests=false -f fuzz=false -f codeql=false -f sonar=false -f crew_smoke=false -f identity=false \
  -f isolation=false -f browser=false -f install=false
```

The inputs are `lint`, `medium_tests`, `long_tests`, `envtest`, `fuzz`, `codeql`,
`codeql_languages`, `sonar`, `crew_smoke`, `install` (the real `kubectl kmoot install` of the release candidate that carries the staged commit, on a hosted runner and a kind cluster through `quickstart.yaml` in candidate mode: `install-plan` decides the candidate from the state of the release runs with `.github/scripts/install-candidate.sh`, waits for a component or chart release that is still building and fails, naming the run, when one failed; a homelab runner exports the candidate from Harbor; `quickstart.yaml` checks the release out in its own `release/` path, so a root checkout cannot delete the shared scripts, which `check-workflow-checkouts.sh` keeps true), `isolation` (the bus isolation test on kind: the operator signs a NATS account per namespace, and crews of one namespace and same-named crews of two namespaces must read, list, watch, consume, write and forge nothing of each other; `test/isolation/two-crews.sh` runs it by hand), `identity` (the two-person test on kind: the operator, a crew whose door verifies the reference Dex's ID tokens, and alice and bob, who must not see each other's conversations; `test/identity/two-person.sh` runs it by hand) and `browser` (the dashboard browser suite above, on kind in Chromium; `test/dashboard-browser/run.sh` runs it by hand). `codeql.yaml`, `quality.yaml` (SonarQube) and
`fuzz.yaml` also run alone (`gh workflow run codeql.yaml --ref agent/x -f languages=go`). A full
run records the commit status `staging`; a run of only some checks records `staging/partial`,
which never satisfies the release. Publish Release refuses a commit without a green `staging`
(`.github/scripts/require-staging.sh`), in a dry run too, so stage the commit the candidate was
built from before publishing. Staging takes no ref input: it stages the commit the run starts on, so
a branch runs in its own cache scope and never in main's. To stage a commit that is not a branch tip,
push a branch or tag at it and pass that to `--ref`.

## Images for amd64 and arm64

Every Kubemoot component image is a multi-arch index of `linux/amd64` and `linux/arm64`. A
push to main builds the two halves on different machines and joins them in the cluster:

- The amd64 half is built in the cluster, as before, and pushed to Harbor as `<sha>-amd64`.
- The arm64 half is built natively on GitHub's free hosted arm64 runner (`ubuntu-24.04-arm`).
  That job has `contents: read`, no secret and no registry value, and a timeout. It hands the
  image to the next job as a workflow artifact and reports the archive's sha256.
- An `index` job on the in-cluster runner downloads the artifact, checks the sha256, pushes the
  arm64 image as `<sha>-arm64`, checks both halves, writes the index as `:<sha>` and `:latest`,
  and prints its digest. Harbor never receives a push from outside the cluster.

Both jobs are shared workflows of `kubemoot/release-actions` (`build-arm64-image.yaml`,
`index-arm64-image.yaml`); a workflow here holds only the two calls and a `prepare` script
(`.github/scripts/arm64-prepare-*.sh`) that stages the application. The release-actions pins carry
a comment naming the branch until the steward swaps them for the merged commit;
`check-branch-pins.sh` (run by `scripts/verify.sh`) fails in CI while one names a branch.

A failed arm64 build fails the `index` job, so the component's release does not happen. Native
images (agent-runtime, placement-service) are compiled on the arm64 runner itself, because
GraalVM does not cross-compile. Publish Release copies the index by digest and signs it and
both platform manifests; it refuses a candidate that lacks either platform.

Checks that keep this true, all in `.github/scripts`:

- `check-arm64-jobs.sh` (short, part of `scripts/verify.sh`): every hosted arm64 job holds no
  secret, every action is pinned, and every image workflow has its arm64 half and index.
- `check-multiarch.sh` (medium, in Staging): every image the operator chart pins lists both
  platforms. `check-multiarch.exceptions` lists images the quickstart does not run that may stay
  single-platform, each with a reason; an image the quickstart runs cannot be listed.
- The candidate quickstart and its rehearsal run on both architectures: `export-candidate.yaml`
  takes `platform: linux/arm64` and `quickstart.yaml` takes `runner: ubuntu-24.04-arm`.

## Other repositories

**kmoot** requires Go 1.27+:

```bash
make build      # build the ./kubectl-kmoot binary
make test       # unit tests with coverage
make test-race  # unit tests with the race detector (needs CGO)
make lint       # golangci-lint
make hooks      # install the pre-commit gate (gofmt and lint)
```

**crews.** Each subdirectory is an independently versioned Helm chart. To add a crew,
create `<your-crew>/` with `Chart.yaml`, `values.yaml`, `templates/`, and a `fitness/`
directory of scenarios, then add a release workflow modeled on an existing one under
`.github/workflows/`. A merge to main builds a release candidate and pushes it to the maintainers' registry; the operator chart waits for any pinned component image that is older than the code it is packaged from, re-reads the component's tags before calling that a stuck hold, and starts the component's release itself when it built nothing for those commits; the Publish Release workflow runs the quickstart on that candidate, then publishes the final chart to GHCR, creates the GitHub Release, and asks the crews, kmoot and CrewForge to build candidates against the new release (a dry run lists what it would ask and asks nothing). Its run summary lists the release status of the six public repositories, and warns about any that hold unpublished breaking changes until their own Publish Release runs. A daily workflow runs the same check and opens one issue when a public repository has held an unpublished breaking change for more than a day; it closes the issue when none does. Publish Release also publishes a chosen candidate for testing: with the `candidate` input it copies the candidate's images by digest to GHCR under the candidate's own version `X.Y.Z-rc.N`, pushes the chart packaged at that version, signs and attests them as for a final, and writes a GitHub prerelease on the candidate's `operator-chart-vX.Y.Z-rc.N` tag with the installer manifests (including `quickstart/models.yaml`, the models kmoot suggests) and their signed checksums, so `kubectl kmoot install --version X.Y.Z-rc.N` works on any machine. It creates no final tag and asks the crews, kmoot and CrewForge for nothing. It is refused when the final `X.Y.Z` exists or the candidate is already published; the final release of that version still copies the same digests under its final tags. A different image digest under an already-copied candidate tag stops the run midway, which is safe: publish the next candidate.

**How CI saves time.** Pull requests run on GitHub-hosted runners and merges to main on the cluster runners. The Short CI runs only lint and the short tests (see Test tiers). Four more rules keep it short:

- The Go Build Cache workflow fills one Go build, module and linter cache on main from a hosted runner; every Go check restores it through `.github/actions/setup-go-cached` and never writes it, so a pull request cannot poison it. It rebuilds when a `go.mod`, `go.sum`, the lint pin in `operator/Makefile` or `.golangci.yml` changes, and weekly.
- When a push to main has exactly the files of the pull request that merged it, and that pull request's `operator-test` and `all-checks` succeeded, the operator release skips lint, tests and the generated-file check and says in its run summary which pull request it relied on (`.github/scripts/find-tested-commit.sh`). If main moved after the checks, or anything cannot be read, it tests again.
- Each release workflow's `on.push.paths` lists every directory its image is built from, including the operator packages a Go component imports and the Gradle builds it includes; `.github/scripts/check-release-paths.sh` fails a pull request whose list is too narrow, so a shared change rebuilds exactly the images that contain it.
- SonarQube and CodeQL do not run on a pull request or a push to main; they run in Staging. The SonarQube job runs no tests: the test jobs of the same Staging run upload their coverage (artifacts named `coverage-*`) and it reads them.

**Documentation.** Each component's reference docs live in that component's `docs/`
directory. The site is built from the `kubemoot-docs` repo with Hugo; `npm install`
followed by `hugo server` previews it.

## Add a model server

A model server type is one adapter, one registry line and one row in the conformance test. You do not need to learn the scheduler: the adapter contract is on [Model Server Adapters](../../architecture/model-server-adapters/).

1. **Write the adapter** in its own package under `operator/internal/engine/<name>/`, implementing `engine.Adapter` (`Probe`, `Ready`, `Release`) with an `engine.Factory`. `engine/ollama` and `engine/vllm` are the two examples. An engine that publishes no state starts from `enginetest.OpaqueAdapter`.
2. **Register it** in `DefaultEngines` (`operator/internal/controller/modelserver_engines.go`) under a new `ServerType` constant in `operator/api/v1alpha1/modelserver_types.go`.
3. **Extend the CRD.** Add the type to the `XValidation` rule on `ModelServerSpec.Type`, to `UnsupportedServerTypeMessage` (keep the two messages identical), and to the field rules that name a type (`endpoint`, `serviceRef` and so on). Run `make generate manifests` in `operator/`.
4. **Pass the conformance test.** Add a row to `TestAdaptersConform` in `operator/internal/engine/conformance_test.go`, and extend the fake server in `operator/internal/engine/enginetest` if your engine has native endpoints. `go test ./internal/engine/...` must pass every check.
5. **Update the docs.** Add the engine to [Model Server Adapters](../../architecture/model-server-adapters/) and to the engine table in [Kubemoot Scheduler](../../architecture/scheduler/#the-engine-adapter-seam), in the same pull request.

## Feature gates

A feature gate switches on behavior that is unmeasured and no part of the API. Gates are operator
configuration only: chart values under `featureGates`, passed to the operator as environment, never
a CRD field, and not described in user documentation.

`featureGates.rerank` (off by default) has the Go query service reorder the candidates of a search
with a cross-encoder. With it on, the operator resolves `featureGates.rerank.model` by name from the
ready ModelServer catalogs, as it does for a chat model (the RAGSource's namespace, else the
operator's), and applies it to the RAGSources listed in `featureGates.rerank.ragSources`
(`namespace/name`). A reranker that is not served leaves the source in vector order and sets
`RerankResolved=False` (reason `NotServed`) on it. With the gate off no reranking code runs and no
condition is set. Reranking has not been measured; the code is in
`operator/internal/controller/ragsource_rerank.go` and `query-service-go/internal/rerank`.

## Conventions

A few project rules a reviewer looks for:

- **Conventional commits.** Commit prefixes drive semantic versioning. Versions come
  from git tags via the pipeline; never hand-edit a version in a manifest. See
  [Releases](../releases/).
- **Prompts in ADL.** All agent prompt text lives in `PromptModule` resources written
  in ADL (the Architecture Definition Language), never inline in an Agent spec. See
  [Write Agents & ADL](../../user-guides/write-agents-and-adl/).
- **Code quality.** Keep functions at cyclomatic complexity 10 or less; refactor rather
  than adding a case to an already complex function.
- **Lifecycle belongs to the operator.** Cleanup, garbage collection, and namespace
  management are handled in the operator with finalizers and owner references, not in
  client-side tools.

## Writing style checks

A pull request that changes `README.md` or anything under `docs/` runs Vale with the
Kubemoot writing style. The rules live once, in the `.vale/` directory of the
[kubemoot-docs](https://github.com/kubemoot/kubemoot-docs) repository, and the workflow
`docs-style.yaml` reads them from a pinned commit of that repository. A finding at level
error fails the check: dashes, hedge words, brand spellings, words that read as
machine-written, a denial set up to be knocked down (`not X but Y`), and a sentence that
opens with `There is` or `There are`. A finding at level warning (passive voice, future
tense, first person plural, sentence length and the like) does not block. To see both before
you push, run `scripts/check-style.sh docs README.md` from a `kubemoot-docs` checkout.

Before a docs publish the steward can also ask the docs review crew to read the pages that
changed since the last final docs release. The crew is a Kubemoot crew that reports passages
reading as machine-generated, quotes each one and offers a plain rewrite. Its review is
advisory: it runs from the Staging workflow of kubemoot-docs only when someone asks for it,
it is part of no verdict, and it never edits a page or comments on a pull request. The word
rules stay in Vale, so a page is checked mechanically where it is written and read by the
crew afterwards.

## Naming

| Item | Convention | Example |
|------|------------|---------|
| API group | `kubemoot.ai` | `apiVersion: kubemoot.ai/v1alpha1` |
| CRD kinds | Singular, CamelCase | `ModelServer`, `Agent`, `CrewSchedulingPolicy` |
| Short names | Lowercase abbreviations, chosen when the CRD is designed | `mdls`, `mdl`, `emb`, `mcp`, `mcpgw`, `rag`, `csp`, `pm` |
| Brand names in prose and UI | CrewForge, Homelab Pilot, Kubemoot | "Install Kubemoot" |
| Names in code and config | Kebab-case identifiers | `vscode-crewforge`, `homelab-pilot`, `kubemoot` |

Using the same kebab-case identifiers in Helm charts, manifests, and the dashboard keeps
copy-paste across layers working, and short names keep `kubectl get` output scannable.

## Project direction

Where the project is headed is sketched in the [Roadmap](../../introduction/roadmap/).
