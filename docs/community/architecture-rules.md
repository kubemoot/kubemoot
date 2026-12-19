---
title: "Architecture Rules"
weight: 16
description: "The architectural rules Kubemoot enforces on itself, written in ADL, and how a pull request adds one."
---

Kubemoot states its own architecture as rules in ADL, the same language the crews' prompts use, and
proves each rule with a fitness function that runs on every pull request. A change that quietly
breaks a rule fails a check that names the rule and quotes its line. The rules live in
[`architecture/adl/`](https://github.com/kubemoot/kubemoot/tree/main/architecture/adl); this page
lists them and explains how to add one.

No model runs in the checks. Each function is a deterministic script, written from the ADL by a
published prompt and committed, so the result is the same on every run.

## The rules

| Rule | What it requires | Check |
|---|---|---|
| `memory-ompi-export` | OMPI memory export exists in the operator route and in the dashboard, and passes the spec compliance tests | route and files present, compliance tests run |
| `memory-ompi-import` | OMPI memory import exists in the operator route and in the dashboard, and passes the spec compliance tests | route and files present, compliance tests run |
| `memory-erasure-survives-import` | Every erasure path of the Moot store writes a content-free forgotten record (a keyed hash of the scope and identifier, and the time) on both backends, a write or import of such a fact is refused as forgotten, and the operator's import asks the store first | source checks on both backends and the import, the record's shape, and the forgotten-record tests run |
| `memory-dashboard-operator-routes` | The URLs the dashboard builds for the memory export and import match a route in the operator's route table, with the same method and path segments | compares the dashboard's built URLs with the operator's route patterns |
| `memory-kmoot-commands` | kmoot keeps its memory commands: export (crew, Moot, person), import, add, edit, delete and clear | checked in the kmoot repository |
| `memory-store-api-only` | Memory is reached only through the Moot store's API: no component outside the store imports a store backend or names a memory bucket | source scan, with the operator packages that make the assets as the stated exception |
| `fitness-never-erases-crew-memory` | Fitness code erases only a trial's own memory scope, never a crew's or the Moot's: the fitness controllers and the runner name no crew, Moot or person scope, and reach erasure through `MemoryPurger`, whose one erasing method is `EraseTrial` | source scan of the fitness code, and the `MemoryPurger` interface read |
| `fitness-fixtures-stay-in-the-sandbox` | A fitness scenario's setup builds its situation only in the sandbox namespace the operator makes for the trial: the fixture allowlist holds no cluster-scoped or access-granting kind, one writer applies fixtures, forces the sandbox namespace and refuses finalizers and owner references, and the sandbox is deleted only after its trial labels are checked | source scan of the setup files and the allowlist read |
| `crew-gateway-untargeted` | Every crew has a Moot, and no code targets a crew's own `<crew>-discussion` gateway | source scan |
| `moot-owns-its-namespace` | Deleting a Moot never deletes a namespace it did not create or adopt: the operator deletes a namespace only when `app.kubernetes.io/managed-by=kubemoot` and `kubemoot.ai/moot=<this Moot's name>` are both on it, and never a system namespace or its own | source scan of the one deletion function and its label test |
| `moot-list-filtered` | The Moot list for a person never includes a Moot whose namespace they may not view: the reports API lists a Moot only after a SubjectAccessReview as the caller allows `get crews` in its namespace, and the dashboard lists Moots only through that API | source scan of the list, its check, its route and the dashboard's call |
| `moot-deletion-completes` | A Moot's deletion never waits on its own store: a retiring crew skips moving its facts, and says so in an event, when its Moot or namespace is going, and retries only while the Moot is live | source scan of the crew's deletion path |
| `crew-coordinator-alone-answers-directly` | A crew with only a coordinator answers directly: the operator publishes a resume record with no agent entry (an empty array, or only the crew's skills), and the agent-runtime answers from the coordinator without triage, an evaluation phase or a grace window, keeping the answer-directly flag | source scan of the operator's resume sync and the runtime's first phase edge |
| `model-call-never-uses-default-name` | A model call never uses a configured default model name: the agent-runtime ships no model name in its defaults, reads the configured name in one place, and takes each call's model from placement over the models the servers offer | source scan of the runtime's defaults and ChatService |
| `model-call-only-ready-servers` | A model call never chooses a model that only a server which is not ready has: when readiness is known the ranking is limited to what a ready server has now and a need whose ideal model is not served degrades to the best ready model; when no server state can be read, readiness is unknown, nothing is filtered or refused, and the call goes to the bound server | source scan of ChatService and ModelCandidates |
| `scheduler-in-every-install` | Every install runs the placement service and every agent places each model call through it: the rendered chart always holds the service's Deployment and Service and a KubemootConfig that enables it with a URL, and `placementService.enabled` and `placementService.agentsUse` are not chart values, and a render with `kubemootConfig.create: false` and no `placementService.url` fails | `helm template` of the chart, also with the two retired switches set to false and with `create: false` |
| `placement-ready-without-leadership` | A placement service replica is Ready when it is up and connected, never only while it leads, so Helm and Flux waits finish: no `@Readiness` check reads leadership, and with more than one replica the Service routes to the leader by the Pod label `kubemoot.ai/placement-role` and readiness is the plain `/q/health/ready` | source scan of `ServiceLifecycle.java` and `helm template` of the chart |
| `context-tokens-from-server-only` | An agent's prompt token figure is never estimated: the runtime's context package takes only the count a model server returned, and neither it nor the operator's `crew_context.go` uses a tokenizer or a characters-per-token ratio, so the Crew status names only what an agent observed | source scan of the context package and the operator file |
| `claims-resolved-by-code` | With claims on, every ref of every claim is resolved by code, with no model, in one reading point the coordinator and the agents both use, before review and synthesis: a claim with no ref or an unresolved ref is marked unsupported, never dropped, and with the switch off nothing changes (no variable, no prompt text, no claim on the wire, every text read as sent) | source scan of the check, both readers, the operator's switch, the sidecar, and the tests that prove it |
| `bus-no-broad-grant` | No NATS profile grants `$JS.API.>`, `_INBOX.>`, `$SYS.>`, a bare `>` or a bare `*` | the pinned profile file |
| `bus-bind-never-create` | Components bind to streams and buckets and never create them | source scan with a short allow list |
| `bus-clients-recover` | Every NATS client reconnects forever and re-reads its credential file on each reconnect, in Go (through `natsconn`) and in Java (through `NatsConnectionSettings`) | source scan of the shared options and every direct dial |
| `bus-account-release-before-delete` | The operator releases a deleted account's storage cap before it deletes the account, so the next account is not refused until the server restarts | source scan of the account deletion |
| `bus-cluster-credentials-without-crew` | A fresh install with no crew has the `KUBEMOOT` account and every cluster component's credentials once the trust Secret exists | source scan, and the tests that prove it |
| `bus-prod-profile-never-skips` | A test under the production NATS profile fails on a violation and never skips | test source scan |
| `generated-matches-types` | Generated CRDs, RBAC and deepcopy code match the API types, and the chart's CRD copy matches | regenerates and diffs |
| `versions-only-in-tags` | Every `Chart.yaml` and `package.json` holds `0.0.0` | file scan |
| `names-no-homelab` | What every install ships names no homelab or host | the repository's neutral-names check |
| `surface-no-silent-removal` | No route, MCP tool, CRD field or chart value leaves the inventory without a recorded decision | inventory diff, pull request base |
| `tests-no-silent-removal` | No test is deleted, and no test case removed from a file that stays, without a recorded decision. A test is a Go, TypeScript, Java or Python test, a table row, a testify suite method, an `it.each` table test, a shell test file (`*.test.sh`, `test-*.sh`) or one of its `check "<name>"` or `expect "<name>"` cases; other helpers (`ok`, `pass`, `log_ok`) are not read, so cases written with them are not guarded. A name added again anywhere in the pull request is a move. A test commented out or disabled in place (`t.Skip`, `.skip`, `.fixme`, `xit`, `@Disabled`, `@pytest.mark.skip`, `@unittest.skip`) counts as removed (a skip inside a test the same pull request adds is not, but a new subtest that skips inside an existing test function is), and so does deleting a test file whose test names are not recognised (by its file name). A commit that names a deleted test file names its tests | pull request diff |
| `dashboard-behaviors-tested` | Each kept dashboard behavior (a `DEFINE BEHAVIOR` line of `architecture/adl/dashboard.adl`) has a Playwright test in `dashboard/e2e` tagged with its id, `{ tag: '@<id>' }`, not skipped (directly or in a skipped describe); a tag on a describe covers its tests, a tag only in a comment does not count, and a tag that names no behavior is allowed. Removing a `DEFINE BEHAVIOR` line needs a recorded decision (`feat!`, `BREAKING CHANGE` or `Removes:`). `tests-no-silent-removal` then guards the test | `awk` over the spec files, and the pull request diff of the ADL |
| `chart-tests-all-run` | `scripts/verify.sh` runs every `operator/chart/test-*.sh` by a wildcard pattern and keeps no list of them, not even a partial pattern such as `test-render-*.sh` | `grep` over the verify script |
| `grok-e2e-staging-only` | The Grok Build end to end test (`test/e2e/grok-build.sh`) carries `# tier: long`, a job of `staging.yaml` gated on `inputs.crew_smoke` runs it, and no other workflow or script under `.github` names it, so no short job runs a cluster test | `head`, `awk` over the Staging jobs and `grep` over `.github` |
| `tests-are-annotated` | No Java test class holds a void method that looks like a test (an underscore in its name, or a name starting `test` or `should`) and has no `@Test`, `@ParameterizedTest`, `@RepeatedTest`, `@TestFactory` or `@TestTemplate` (or a lifecycle annotation), because JUnit never runs it | source scan of the Java test sources |
| `retrieval-contract-only` | The agent runtime reaches retrieval only through the MCP tool contract: it imports no JDBC, PostgreSQL or vector database client and opens no database connection | source scan of the runtime's production code and build file |
| `retrieval-no-crew-store` | No CRD a crew writes (RAGSource, MCPGateway, Agent) has a field that names a vector store, its address, its credentials or its collection, unless the field is marked Deprecated and ignored | `yq` over the generated CRDs, in spec only |
| `retrieval-mode-declared` | Retrieval reaches an agent only through `spec.ragSources` or an enabled `<source>_search` tool: only the agent environment builder writes the runtime's rag-sources, and only `RagClient` reads them; a test harness under `.github/scripts` that starts the runtime against a stub may set them | source scan of the operator's controllers and the runtime |
| `agent-pod-ignores-servers` | An agent's pod template never depends on which ModelServers exist: the model choice (bound model and endpoint, engine type, ranked candidates, preferFaster weights) goes to the model binding in the policy ConfigMap and never to the pod's labels, the pod's environment holds it only as a seed set once when the Deployment is created and read back from the existing Deployment after that, and the runtime reads the binding through `ModelBinding` when a call needs it, so a ModelServer joining or leaving restarts no agent | source scan of the operator's controllers and the runtime |
| `retrieval-store-pgvector-only` | No dependency file or import names a vector database other than pgvector: qdrant, milvus, chroma or weaviate | scan of the dependency files and the production imports |
| `generated-ragsource-reconciled` | A RAGSource the operator makes for itself (tool indexes, crew resumes) is reconciled to its generator's desired spec on every reconcile, never created once and left, and only one the operator made is written: a same-named RAGSource a person made is left as it is and reported on the owner | `grep` over the operator's controllers: a file that creates a RAGSource must also call `patchGeneratedRAGSource`, which must check ownership (`isGeneratedRAGSource`, reading the controller reference) before it patches |
| `index-follows-source` | An index follows its source's content: the indexer Job records the spec generation it was built from, and the RAGSource observes that generation after a run, never the one it has when the result is read, so a source that changed meanwhile is not Ready and starts a new run | `grep` and `awk` over the operator's controllers: no production file sets a RAGSource's observed generation to anything but zero or `jobGeneration`, and `buildIndexingJob` sets the `kubemoot.ai/source-generation` annotation |
| `indexer-starts-as-provisioned-role` | The indexer's own start-up (properties, the PgVectorStore bean, its JdbcTemplate) is tested in CI against a real PostgreSQL as the role the operator's provisioning makes; the store's schema is the namespace's, the JdbcTemplate skips the `CREATE SCHEMA` and `CREATE EXTENSION` statements only the operator may run, and no indexer test stands in for the start-up by copying a Spring AI statement (the unit test of the skip itself is the one exception) | `grep` over the indexer, the provisioning command and the vector store workflow |
| `indexer-failures-back-off` | The RAGSource controller consults the recorded failures before it creates an indexing job, so a failing indexer is retried after a wait that doubles to a cap and ends early only when the spec or the indexer image changes | `grep` over the RAGSource controller |
| `tool-index-reads-the-server` | The tool index of an MCPServer is an `mcp-server` source read with the protocol's `tools/list`, never a registry source: a tool server is not a registry | `awk` and `grep` over the MCPServer controller |
| `indexer-reports-its-reason` | The indexer writes the root cause of a failure to its termination log, and the indexing container reads its termination message from it (the log tail only as a fallback), so the recorded reason is the cause and not the JVM's exit output | `grep` over the indexer and the RAGSource controller |
| `indexer-labels-one-constant` | The `kubemoot.ai/ragsource` label and the indexer component name are each defined once, in the mesh contract; no other Go file spells them, so the network policy that admits an indexer's pods and the controller that labels them cannot disagree | `grep` over the operator's production Go |
| `mcp-ingress-admits-own-indexer` | An MCPServer's ingress policy admits the indexer pods of its own generated tool-index RAGSource only (the indexer component and the RAGSource label together, in the server's namespace), on the port its Service exposes, never every indexer and never none | `awk` and `grep` over the netpol package and the MCPServer controller |
| `retrieval-store-role-confined` | A namespace's vector store role is never granted `CREATE` on the database, `SUPERUSER`, `CREATEDB` or `CREATEROLE`, and no production code but the operator's provisioning creates an extension (moot-store, which has its own database, and the conformance fixture are exempt) | `grep` over the operator's provisioning code and the other production sources |
| `retrieval-store-kubemoot-only` | No rendered policy of the chart opens the vector store's PostgreSQL port to anything but pods labelled `kubemoot.ai/vector-store-client`, the Kubemoot operator, CloudNativePG's operator and the store's own instances | `helm template` with the store and the policies on, read with `jq` |
| `retrieval-engines-conform` | The conformance suite runs in CI against the Go and the Python query service through one endpoint-taking test, and the Go engine also runs it in process | source scan of the suite and its workflow |
| `embeddings-follow-model` | An index is rebuilt when its embedding model, server, identity or fingerprint changes: the comparison covers all four, the fingerprint is compared by cosine similarity against a tolerance and never by a hash, and the tests that prove it are kept; after every deploy reconciles, each RAGSource's recorded index (or the build beside it) names the model, server, identity and fingerprint its EmbeddingModel reports now | source scan of the comparison, the fingerprint package and the named tests; runtime: reads RAGSources and EmbeddingModels in the Integration Test workflow |
| `nats-is-the-bus` | NATS (JetStream and KV) carries every message, queue and piece of shared coordination state: no dependency file or production import names another broker, pub/sub or cache client (Kafka, RabbitMQ, Redis or Valkey, MQTT, Pulsar, ActiveMQ, ZeroMQ, Google Pub/Sub, SQS or SNS, NSQ), and no chart names one anywhere in its YAML. Direct dependencies are covered in every manifest and the Gradle version catalog, transitive ones only through `go.sum` and `package-lock.json` (transitive Gradle and Maven dependencies are not). No exception is named | `grep` over the dependency files, the production imports and the chart files |
| `inference-api-only` | Models are called only through the OpenAI-compatible API at the endpoint Kubemoot assigns: no vendor or engine SDK in a dependency file or an import, no hosted vendor URL, no engine-native generate, chat or embedding path outside the engine adapters, and only the agent runtime's `ChatModelPool` builds an OpenAI chat model. Written with cases: `sdk-dependency`, `sdk-in-code`, `vendor-url`, `native-path`, `nothing-read`, and the ASSERT cases `one-builder`, `compatible-client`, `refusing-route`, `longer-path` and `our-names` | `grep` over the dependency files, the production sources and their configuration, read through the library's readers |
| `tools-only-through-mcp` | An agent reaches a tool only through MCP and the gateway: the operator sets `KUBEMOOT_GATEWAY_ENABLED` to true on every agent, the MCP client library is imported only by `McpClientService` and `RagClient`, and the agent runtime and placement-core hold no in-process tool and start no process | `grep` over the operator's agent builder and the Java sources |
| `tool-gateway-behind-seam` | The tool gateway product is reached only through the renderer seam: no production code, dependency file or chart template outside `operator/internal/gateway/agentgateway` names agentgateway's API group, its kinds or its Go module (the chart's `Chart.yaml` dependency and the generated role are the two allowed paths) | `grep` over the production code, the dependency files and the chart files |
| `dashboards-through-the-map` | A Kubemoot UI reaches dashboards only by following the paths of the [dashboard map](../../reference/dashboard-map/) and draws no time-series chart of its own: the Kubemoot dashboard names no chart library (chart.js, echarts, recharts, d3, uplot, apexcharts, plotly) in its dependency files or sources, calls no dashboard product's API (`/api/dashboards`, `/api/ds/query`), and the chart publishes the map with an entry. No known exception. This function checks this repository only; CrewForge and kmoot follow the same map and are checked in their own repositories | `grep` over the dashboard's dependency files and sources, and `jq` over the map |
| `seam-table-has-rule` | Every row of the seam table in `docs/concepts/the-table-and-the-harnesses.md` names a rule that exists in `architecture/adl/`, or says in words why it has none | `awk` over the table and `grep` over the ADL ids |
| `zero-trust` | No Kubemoot component trusts a caller for its network position. The first case is a ratchet over listeners: every port the rendered Kubemoot charts declare (a Service port, or a container port a Service selects) is either an identified listener, with how its caller is identified, or a known gap, with the card that closes it, and a new port that is in neither fails. The list of known gaps shrinks as cards close, and a port that serves only probes may be listed as probe-only | `helm template` and `yq` over the rendered charts, `jq` to list the listeners |
| `zero-trust-live` | The same ratchet over the Services and container ports the operator creates while it runs (MCP gateways, discussion gateways, Moot stores, tool servers, agents, query services): each is identified, a known gap that names its card, or probe-only | runtime: recordings on a pull request, `kubectl` and `jq` after a deploy |
| `moot-healthy-after-deploy` | After every deploy reconciles, every Moot reports Ready, Store and Bus True, its store Deployment is available, and its store Service has a ready endpoint | runtime: reads the cluster in the Integration Test workflow |
| `docs-prose-review-is-advisory` | The docs review job of the Staging workflow of kubemoot-docs is not among the needs of the record job, its findings are read by no other job, no step fails the run on what the crew says, and it posts to no pull request, status or annotation | checked in the kubemoot-docs repository |
| `docs-review-holds-no-secret` | The docs review job holds no stored token, key or secret and asks as the runner pod's own ServiceAccount | checked in the kubemoot-docs repository |
| `docs-review-crew-holds-no-secret` | The docs-review-crew chart renders no Secret and holds no token, key or password | checked in the crews repository |
| `prose-rules-have-fixtures` | Every rule of the Kubemoot Vale style has a failing and a passing fixture, and the style test loops over every rule file | checked in the kubemoot-docs repository |
| `docs-rules-one-source` | The docs review crew's prompts and skills never repeat the Vale word lists of kubemoot-docs | checked in the crews repository |

## Runtime rules

A static rule checks code; a runtime rule checks the running system. A rule followed by
`RUNS IN integration-test` is not run on pull requests. Its function reads the cluster with `kubectl`
after a deploy reconciles, in the Integration Test workflow, and prints one line per unhealthy Moot
naming the condition and its message. It still ships a violation fixture, a recorded `kubectl get -o json`
of an unhealthy cluster, and a healthy recording; the pull request checks prove the function fails on the
first and passes the second, offline.

A rule may have a static half and a live half. `embeddings-follow-model` does: its function always scans the
source tree, and reads the cluster's RAGSources and EmbeddingModels too when given no argument. Given a directory
that holds `ragsources.json` and `embeddingmodels.json` it checks that recording, which is how the pull request
checks run it against `healthy/embeddings-follow-model/` and its violation fixtures. The live half uses the
operator's own comparison: an index that differs from its model is correct while a build beside it matches the
model (a rebuild is the rule working), and a part either side does not report is not a difference.

`moot-healthy-after-deploy` reads the signals the operator already reports. That a Moot's crews reach
their store is judged from the store Service's EndpointSlices: the address the agents call has a ready
endpoint, which the kubelet confirms by the store's own readiness probe. The agent runtime reports no
store-client readiness of its own, and that endpoint is the cheapest truthful signal.

## A recorded decision

Two rules guard what users rely on and what the tests protect. A pull request that removes an
inventoried route, MCP tool, CRD field or chart value, or deletes a test, fails unless a commit in
the pull request records the decision in one of three ways:

- a conventional commit type with a bang, such as `feat!: remove the old export route`
- a `BREAKING CHANGE:` footer
- a `Removes:` footer that says what goes and why, such as `Removes: TestLegacyExport, folded into the contract suite`

One such commit covers the whole pull request, so keep a removal and its decision in the same pull request and say what goes. For a removed test, a commit message that names the test also counts. A test that only moves to
another file keeps its name and is not a removal.

The surface inventory is `architecture/surface/inventory.txt`. When the surface changes on purpose
(a new route, a new value, a removal with its decision), regenerate it:

```sh
bash architecture/fitness/lib/surface-inventory.sh > architecture/surface/inventory.txt
```

The inventory is a sorted file, so two pull requests that both change the surface conflict in it: the second regenerates the file after rebasing.

## Run the checks

```sh
bash architecture/verify/run-all.sh                  # the ADL linter, traceability, every function, every fixture
ARCH_BASE=origin/main bash architecture/verify/run-all.sh   # adds the pull request gates
bash architecture/verify/test-verify.sh              # tests of the checks themselves
```

The run starts with `architecture/verify/require-tools.sh`, which stops with exit 3 and names each tool the
machine lacks: `helm`, `yq` (mikefarah's v4), `jq`, `go`, `make` and the shell tools the functions use. A missing
tool is not a violation of a rule, so it never reaches a function. The workflow provides `helm` and `yq` pinned on
both kinds of runner, GitHub-hosted for pull requests and the cluster's runners for pushes to main.

## Add a rule

A rule is added in the pull request that makes the decision or fixes the regression it prevents. The
fix for a caught regression includes its rule, so the same mistake fails the build next time.

1. Write the rule in a file under `architecture/adl/`, inside a component with a `DESCRIPTION`, `#` lines for the
   reasons, and `DEFINE <KIND> <name> AS <paths or what it is>` lines naming what the rule talks about. The headline
   states the decision, `NEVER [id] ...`, `ASSERT [id] ...` or `WHEN [id] ... THEN ...`, with an id of lower-case words
   joined by hyphens that no other rule uses. Under it, one `NEVER [id/case] ...` line per way to break the rule,
   `ASSERT [id/case] ...` lines for what must hold or is allowed, and `WHEN <state> THEN [id/case] ...` for a boundary
   such as a tree with nothing to read. A line may continue on indented lines. A case says in words what counts; it
   holds no regular expression. The sources a function may read are named in `architecture/adl/sources.adl`.
2. Write a tree for every case: `architecture/healthy/<id>/base/`, a small healthy tree; under
   `architecture/fixtures/<id>/<case>/` (or `<case>.<variant>/`) the base with one change that breaks that case;
   and under `architecture/healthy/<id>/<case>.<variant>/` the base with one change an `ASSERT` case allows, such as a
   near miss. The trees belong to the rule and are reviewed with it.
3. Generate the function with the prompt in `architecture/prompts/generate-fitness.md`, giving it the rule id, in
   two fresh sessions. Each must pass `bash architecture/verify/run-all.sh`, and the two must agree:
   `bash architecture/verify/agree.sh <id> <first.sh> <second.sh>`. When they disagree, a case is missing: add
   its line and tree to the rule and generate again. Commit one of the two. Never edit a generated function by hand,
   and never pin a function body or a pattern in the prompt or the rule.
4. A rule that can only be proved on a deployed cluster carries a `RUNS IN integration-test` line, a
   function marked `# Tier: runtime`, and a healthy recording under `architecture/healthy/<id>/`.
5. A rule whose check belongs to another repository, such as kmoot, carries a `CHECKED IN <repo>` line
   under it and is traced there.

Removing a rule is also a decision: the pull request deletes the rule, its function and its fixtures
together, and says why in a commit. The traceability check fails when a rule has no function or a
function has no rule.

## How the checks check themselves

Four checks keep the rules accurate. The ADL linter checks the structure, the unique ids of rules and cases, that
every named path exists, that a case line holds no regular expression, and that every case has its tree. The
traceability check requires one function and one fixture per rule, that each function quotes its rule's headline
verbatim and names every case, and that every tree is the healthy base plus one change. The fixture check runs every
function on every tree and requires it to fail each violation for that violation's own case and no other, and to
pass every healthy tree, so a check that cannot fire, or fires for the wrong reason, is rejected. The fourth, run by
hand when a rule changes, generates the function twice in fresh sessions and requires the two to agree case by case
on every tree and on the recent history of main. The functions are generated from the ADL and committed, which keeps the
rules, not the scripts, as the thing a maintainer edits.

## Engines

A function uses an existing tool where one fits: the repository's own generator for generated files, its neutral-names check
for names, and small shell scripts over `jq`, `yq` and `grep` for the rest. depguard or arch-go for Go
package rules, dependency-cruiser for TypeScript and conftest for rendered manifests are the choices
when a rule needs them.
