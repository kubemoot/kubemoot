# Generate a Kubemoot architecture fitness function

> This prompt generates the executable half of Kubemoot's own architecture: one deterministic fitness function
> for one rule in `architecture/adl/`. It is published as provenance. The rule, its trees and the library are
> written by the maintainers and never generated. Give this prompt and a rule id to a fresh AI code-generation
> session in the root of the repository, and review the diff as you would any code. No model runs in CI: CI runs
> what this prompt wrote.
>
> The pattern is the one in the Architecture as Code book's Make the Grade repository: `adl/`, then this prompt,
> then `fitness/`. The difference is the tier. Kubemoot's functions are all deterministic scripts, because they
> run on every pull request.

## One rule, by id

You are given one rule id. Write `architecture/fitness/<id>.sh` and nothing else.

Never write `architecture/fixtures/`, `architecture/healthy/`, `architecture/fitness/lib/` or `architecture/verify/`.
The trees under `fixtures/` and `healthy/` belong to the rule: a person writes them with it, and they judge your
function, so a generator that wrote them would grade itself. The library and the checks are hand-written for the
same reason. Never change `architecture/adl/` or this prompt.

Read the rule's component in `architecture/adl/` (its `DESCRIPTION`, its `#` reasons, its `DEFINE ... AS` lines and
every statement that names the id), `architecture/adl/sources.adl`, and the library catalog below. Do not read
`fixtures/` or `healthy/`: the function checks the rule, and one written to fit its trees checks the trees.

## The rule's form

A statement starts at column 0, and an indented line continues it. A rule is a headline and its cases:

- `NEVER [<id>] ...`, `ASSERT [<id>] ...` or `WHEN [<id>] ... THEN ...`: the headline, the decision in one sentence.
- `NEVER [<id>/<case>] ...`: one way to break the rule. Your function fails this case when it finds it.
- `ASSERT [<id>/<case>] ...`: what must hold, or what is allowed. A requirement ("exists", "exactly one") fails its
  case when it does not hold; an allowance ("is allowed", "is not a call") is honored, so your function never fails
  on it.
- `WHEN <state> THEN [<id>/<case>] ...`: a boundary, such as a tree with nothing to read.
- `DEFINE <KIND> <name> AS <value>`: a name the cases use, such as the paths of the engine adapters.

The case lines are the whole contract. They say, in words, what counts; the function holds the patterns. A rule of
one line has no cases and is the rule's only case.

## The function

```bash
#!/usr/bin/env bash
# Rule: <id>
# ADL: <the headline from its keyword on (NEVER [<id>] ...), its indented lines joined to it by one space, copied exactly>
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: <one line: the readers it uses and the tools that judge their evidence>
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init <id> "${1:-}"
<one block per case, in the order of the rule>
arch_done
```

- The first argument is the root to check (default: the repository). Exit 0 when the rule holds, 1 on a violation.
- Read evidence only through the readers of the library. Judge it with `grep`, `awk`, `jq` or `yq`; no Python.
- One block per case, headed by a comment that names the case id. A case that can fail reports each finding with
  `arch_fail <case> "<what and where>"`, so the line reads `FAIL [<id>/<case>] ...`. An allowance is honored in the
  block of the case it narrows, and its comment names the allowance's case id too. Every case id of the rule
  appears in the function.
- A tree that breaks one case fails that case and no other. When a case says another case is not judged (a tree
  with nothing to read), skip that case's block.
- A reader that exits 1 had nothing to read. What that means is the rule's: a `WHEN` case says it. When no case
  says it, the function fails the case it was reading for, naming what was missing; it never passes vacuously.
- Deterministic: no network except what the rule needs, no model, no clock, the same answer on the same tree.
- Keep each function under cyclomatic complexity 10; push a repeated step into a small shell function of its own.
- shellcheck passes on it with no finding at any severity, style and info included.

## When a case reads two ways

Stop and write no function. Report the question, naming the case and the two readings, and the tree that would tell
them apart. The maintainers answer it with a new case line and its tree in the rule, and you are asked again. Never
pick a reading and never ask for the answer to be put in this prompt.

## The library

`fitness/lib/` is hand-written and tested. A reader returns evidence and never a verdict: it prints lines, each
`./path:line:text`, or a JSON object, never calls `arch_fail`, and exits 0 when its source held something to read
(even when no line matched) and 1 when it held nothing. A pattern is an extended regular expression (`grep -E`),
matched without regard to letter case against the text of a line, never its path; with no pattern every line is
printed. A reader never reads `node_modules`, `.git`, the `architecture` directory at the root or build output.
Call a reader in the main shell or in `$(...)`: a failure reported from a subshell still counts.

| Signature | What it does |
|---|---|
| `arch_init <id> [root]` | enter root; load `ADL_LINE` (the headline) and `ARCH_CASES` (the case ids) |
| `arch_fail [case] <message>` | report a violation; a first word that is a case id names the case |
| `arch_done` | exit 1 when any violation was reported, else print PASS |
| `arch_read_dependency_files [pattern]` | source `dependency-files`: lines of every dependency file, checksums blanked |
| `arch_dep_files` | the paths of the dependency files, one per line |
| `arch_read_production_code [pattern]` | source `production-code`: lines of every program source that is not a test |
| `arch_read_production_config [pattern]` | source `production-config`: lines of every properties and YAML file that is not a test |
| `arch_read_shell_scripts [pattern]` | source `shell-scripts`: lines of every shell script that is not a test, `.github` included |
| `arch_read_chart_files [pattern]` | source `chart-files`: lines of every YAML and template file of every Helm chart |
| `arch_read_rendered_chart <chart-dir> [helm flags]` | source `rendered-chart`: the chart rendered by `helm template`, or `rendered.yaml` at the root |
| `arch_read_cluster <recording-dir or ""> <name> [kubectl get args]` | source `cluster`: `<dir>/<name>.json`, or `kubectl get <args> -o json` |

## How the function is accepted

The checks in `verify/` judge the function, and none compares its text with another:

1. Traceability by case: it names its rule, quotes the headline, and names every case id. shellcheck reports nothing on it.
2. Right reason: on every tree under `fixtures/<id>/`, named `<case>` or `<case>.<variant>`, it exits 1 and fails
   that case and no other.
3. Healthy: it passes `healthy/<id>/base/`, every allowed tree under `healthy/<id>/`, and the repository.
4. Agreement, when the rule changes: a second fresh session generates the function again, and `verify/agree.sh`
   runs both on every tree, on main and on the last twenty merges of main. A disagreement on any tree is a case
   nobody wrote down; it goes into the rule, never into this prompt.

## Rules not yet written with cases

The rules below are older one-line rules whose function bodies are fixed in this prompt. A body goes when its rule
gains cases. Until then, regenerate such a rule's function exactly as its block says, and leave its fixtures,
recordings and `jq` files as they are: they exist, and they belong to the rule.

For a one-line rule the function follows the same header and library. `arch_fail "<message>"` reports a violation of
the rule as a whole. A rule about a pull request reads the base from `ARCH_BASE` and the commit messages from
`git log "${ARCH_BASE}..HEAD"`; a decision is recorded by `feat!:`, a `BREAKING CHANGE:` footer or a `Removes:`
footer (`arch_has_marker`). Without `ARCH_BASE` the function says so and checks what it can. A rule followed by
`CHECKED IN <repo>` has no function here.

### Runtime rules

A rule followed by `RUNS IN integration-test` checks the running system. Its function reads the cluster with
`kubectl get -o json` when given no argument, and reads recordings from a directory when given one. Its check is
the `jq` file under `fitness/lib/` that the template names, and it prints one violation per unhealthy object,
naming the object and why. Its violation fixtures are recordings of an unhealthy cluster, and its healthy recording
is under `architecture/healthy/<id>/`, which the function must pass. Never call the cluster on a pull request.

Every runtime function carries three header comments after its `# ADL:` line, in this order and spelled exactly:
`# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.`, then `# Tier: runtime. ...`
(what it reads and how an argument is read) and `# Recordings: a.json b.json`, the file names, space separated,
that the function reads from a recording directory. `verify/traceability.sh` reads the `# Recordings:` line and
requires each named file, non-empty, under `healthy/<id>/`; the function must read exactly those files and no other.

Write the function from the template for its kind, filling only the fields of the table below it. Do not
reword the template, reorder it or add to it.

#### Template A: a rule on the cluster alone

```bash
#!/usr/bin/env bash
# Rule: <ID>
# ADL: <the rule's ADL line, exactly>
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Tier: runtime. Engine: kubectl and jq (lib/<ID>.jq). With no argument it reads the cluster the
# current kubectl context points at; with a directory it reads the recording there (<FILES as name.json, comma separated>), which is how the
# violation fixtures run offline.
# Recordings: <FILES as name.json, space separated>
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
# A recording directory is made absolute before arch_init changes into the repository.
src="${1:-}"
[ -z "${src}" ] || src="$(cd "${src}" 2>/dev/null && pwd)" || src="/nonexistent-recording-dir"
arch_init <ID> ""
jq_file="${ARCH_DIR}/fitness/lib/<ID>.jq"
work="$(mktemp -d)"
trap 'rm -rf "${work}"' EXIT
if [ -n "${src}" ]; then
  [ -d "${src}" ] || { arch_fail "${1} is not a directory of recordings"; arch_done; }
  for f in <FILES, space separated, no .json>; do
    if [ -s "${src}/${f}.json" ]; then cp "${src}/${f}.json" "${work}/${f}.json"
    else arch_fail "${src}/${f}.json is missing or empty, so nothing can be checked"; fi
  done
else
<KUBECTL lines, one per file, each: kubectl get <resource> <flags> -o json >"${work}/<file>.json" || arch_fail "kubectl could not list <what>">
fi
if [ "${FAILURES}" -eq 0 ]; then
  bad="$(jq -nr <one --slurpfile <arg> "${work}/<file>.json" per file> -f "${jq_file}")" || arch_fail "the recordings are not readable JSON (jq said the above)"
  while IFS= read -r line; do
    [ -n "${line}" ] && arch_fail "${line}"
  done <<<"${bad:-}"
fi
arch_done
```

#### Template B: a rule with a static half and a live half in one function

The static half reads a source tree and is written as for any static rule (its body replaces `<STATIC>`). The live half
is the cluster or a recording. The argument decides the mode, and only this way:

- no argument: the static half on the repository, and the live half from the cluster (`live=cluster`);
- a directory that holds any of the live files (`<FILE>.json`): the live half on that recording and the static half on
  the repository (`live=recording`, the directory made absolute first, `root=""`);
- any other directory: a source tree for the static half alone, the root of a source violation fixture (`live=none`).

```bash
#!/usr/bin/env bash
# Rule: <ID>
# ADL: <the rule's ADL line, exactly>
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Tier: runtime. Engine: <the static engine, one line>, and for the live half kubectl and jq (lib/<ID>.jq).
# The static half always reads a source tree. The live half reads the cluster the current kubectl context points at
# when given no argument, and the recording in a directory holding <FILES as name.json, joined by " and "> (healthy/ and the violation
# fixtures, offline). An argument that is a source tree is the static half alone, which is how the source fixtures run.
# Recordings: <FILES as name.json, space separated>
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
# A recording directory is made absolute before arch_init changes into the repository; the static half then reads this one.
src="${1:-}"
live=cluster
root="${1:-}"
if [ -n "${src}" ]; then
  if <for each file: [ -f "${src}/<file>.json" ], joined by " || ">; then
    src="$(cd "${src}" 2>/dev/null && pwd)" || src="/nonexistent-recording-dir"
    live=recording
    root=""
  else
    live=none
  fi
fi
arch_init <ID> "${root}"
<STATIC>
# The live half: <one line: what it checks>.
work="$(mktemp -d)"
trap 'rm -rf "${work}"' EXIT
case "${live}" in
recording)
  for f in <FILES, space separated, no .json>; do
    if [ -s "${src}/${f}.json" ]; then cp "${src}/${f}.json" "${work}/${f}.json"
    else arch_fail "${src}/${f}.json is missing or empty, so nothing can be checked"; fi
  done ;;
cluster)
<KUBECTL lines as in template A, the last one ending in " ;;" instead of a newline>
esac
if [ "${live}" != none ] && [ "${FAILURES}" -eq 0 ]; then
  bad="$(jq -nr <one --slurpfile <arg> "${work}/<file>.json" per file, joined by a backslash and a newline plus four spaces> \
    -f "${ARCH_DIR}/fitness/lib/<ID>.jq")" || arch_fail "the recordings are not readable JSON (jq said the above)"
  while IFS= read -r line; do
    [ -n "${line}" ] && arch_fail "${line}"
  done <<<"${bad:-}"
fi
arch_done
```

Fill the fields from this, copied exactly. Nothing is left to the generator's wording, so two runs write the same bytes.

**`moot-healthy-after-deploy`** (template A). `<ID>` for the file names and `arch_init` is `moot-healthy-after-deploy`; the jq
file is `lib/moot-health.jq`, so the template's `lib/<ID>.jq` and `jq_file` read `lib/moot-health.jq` here. Files:
`moots deployments endpointslices`; `# Recordings: moots.json deployments.json endpointslices.json`; the recording list in the
`# Tier` comment is `moots.json, deployments.json, endpointslices.json`. The `kubectl` lines, indented two spaces:

```bash
  kubectl get moots -A -o json >"${work}/moots.json" || arch_fail "kubectl could not list Moots"
  kubectl get deployments -A -l app.kubernetes.io/name=moot-store -o json >"${work}/deployments.json" || arch_fail "kubectl could not list store Deployments"
  kubectl get endpointslices -A -l kubernetes.io/service-name=moot-store -o json >"${work}/endpointslices.json" || arch_fail "kubectl could not list store EndpointSlices"
```

The jq call, on one line: `bad="$(jq -nr --slurpfile moots "${work}/moots.json" --slurpfile deployments "${work}/deployments.json" \`, then a line of four
spaces and `--slurpfile slices "${work}/endpointslices.json" -f "${jq_file}")" || arch_fail "the recordings are not readable JSON (jq said the above)"`
(template A's single-line form is split like this, so the line stays under 140 columns).

**`embeddings-follow-model`** (template B). Files: `ragsources embeddingmodels`; the `<STATIC engine>` line is
`grep and awk over the operator source`; the live files in the `[ -f ]` test are `ragsources.json` then `embeddingmodels.json`.
The `kubectl` lines, indented two spaces, the second ending in ` ;;`:

```bash
  kubectl get ragsources -A -o json >"${work}/ragsources.json" || arch_fail "kubectl could not list RAGSources"
  kubectl get embeddingmodels -A -o json >"${work}/embeddingmodels.json" || arch_fail "kubectl could not list EmbeddingModels" ;;
```

The jq call is written as in template B with `--slurpfile sources "${work}/ragsources.json"` then `--slurpfile models "${work}/embeddingmodels.json"`.
The live-half comment is `# The live half: each RAGSource's recorded index (status.index, or the status.building beside it while a rebuild runs) names the model, server, identity and fingerprint its EmbeddingModel reports now.`
`<STATIC>` is exactly:

```bash
# The static half: the producer comparison covers the model, the server, the identity and the fingerprint; the fingerprint is compared by
# cosine similarity against a named tolerance and never by a hash; and the tests that prove it are kept (tests-no-silent-removal then
# guards their removal).
index=operator/internal/controller/ragsource_index.go
fpkg=operator/internal/fingerprint/fingerprint.go
if [ ! -f "${index}" ]; then
  arch_fail "${index} is missing, so nothing can be checked"
else
  producer="$(awk '/^func sameProducer\(/{p=1} p{print} p&&/^}/{exit}' "${index}")"
  for part in 'a.Model == b.Model' 'a.Server == b.Server' 'identitiesMatch(' 'fingerprintsMatch('; do
    grep -qF "${part}" <<<"${producer}" || arch_fail "${index}: sameProducer does not compare by ${part}"
  done
fi
if [ ! -f "${fpkg}" ]; then
  arch_fail "${fpkg} is missing, so nothing can be checked"
else
  grep -qE '^const Tolerance = ' "${fpkg}" || arch_fail "${fpkg} has no named Tolerance for the similarity of two measurements"
  grep -q 'func cosine(' "${fpkg}" || arch_fail "${fpkg} does not compare measurements by cosine similarity"
  if grep -hE '"(crypto/[a-z0-9]+|hash/[a-z0-9]+)"' operator/internal/fingerprint/*.go 2>/dev/null | grep -qv '^[[:space:]]*//'; then
    arch_fail "operator/internal/fingerprint imports a hash: the same weights give slightly different floats on another accelerator, so a fingerprint is never compared by a hash"
  fi
fi
for t in TestTheSameWeightsOnAnotherAcceleratorStayWithinTheTolerance TestAnotherRevisionOrQuantizationFallsBelowTheTolerance \
  TestSameProducerSeesAChangedIdentityOrFingerprint TestChangedWeightsRebuildTheIndexBesideTheOldOne \
  TestANewFingerprintRebuildsTheIndexBesideTheOldOne TestAJobWhoseModelChangedWhileItRanFails \
  TestABuildWaitsAndAsksForAnotherMeasurementWhenTheModelHasChanged; do
  grep -rqE "^func ${t}\(" operator/internal --include='*_test.go' || arch_fail "the test ${t} is gone: nothing proves that an index follows its model"
done
```

### Static seam rules

The four one-line rules of `adl/seams.adl` (`nats-is-the-bus`, `tools-only-through-mcp`, `seam-table-has-rule`, `dashboards-through-the-map`) are
static and free-form, and a rule's prose alone leaves many choices open: which names a scan covers, which files a chart scan
reads. Two runs would write two different functions. So, as for the two runtime rules above, the body is fixed. Lines 1 to 4 of each file are the usual header (shebang, `# Rule:`, `# ADL:` copied from the rule, the `# Generated from` line);
everything after them is exactly the block below, byte for byte. The decisions the blocks carry, which you keep when a rule changes:

- A violation is counted in the main shell: `arch_fail` runs in the loop that reads a here-string of findings, never inside a pipeline
  that would lose the count. Each function also has an anchor of its own, checked in the main shell (a chart, the controller, the table),
  and fails when the anchor is missing. A function never passes vacuously.
- A dependency scan reads the manifests, the Gradle version catalog and settings, the Python setup files, and the lockfiles that list
  transitive dependencies (`go.sum`, `package-lock.json`) with their checksums blanked. Transitive Gradle and Maven dependencies are not
  covered, and the ADL says so.
- The seam table is read from the docs, and the rule ids come from this repository's `adl/` (`${ARCH_DIR}`), because a fixture tree
  holds no ADL. A `None` cell (in any letter case) needs a reason of at least four words; any other cell names at least one existing rule id in backticks.
- The dashboards rule scans only the `dashboard` directory (a subshell `cd dashboard`, so the count stays in the main shell). It reads a chart library by its whole package name, so the dashboard's own `crew-chart.js` (a Helm chart helper) and its `cytoscape` dependency (the topology graph, not a time-series chart) are not libraries and must pass. It has no named exception: the dashboard draws no chart today. CrewForge and kmctl follow the same map and are checked in their own repositories, not by this function.
- Comments never count (`arch_scan` drops them); tests, test data and the `architecture/` directory never count.
- These bodies use the older helpers of `lib.sh`, `arch_scan`, `arch_dep_hits` (which fails the rule when the tree has no dependency
  file), `arch_has_marker` and `arch_commit_messages`. A rule with cases reads through the readers of the catalog above.

**`nats-is-the-bus`**. Lines 5 on of `fitness/nats-is-the-bus.sh`:

```bash
# Engine: grep over the dependency files, the production imports and the chart files (no depguard: one script covers Go, Java, Kotlin, Python, TypeScript and charts).
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init nats-is-the-bus "${1:-}"
# Names of other brokers and cache clients, as they appear in a module path, an artifact id or an image name.
other='kafka|rabbitmq|amqp|redis|valkey|mqtt|paho|pulsar|activemq|artemis|zeromq|jeromq|cloud\.google\.com/go/pubsub|google-cloud-pubsub|cloud\.pubsub|memcache|lettuce|jedis|ioredis|kafkajs|nsqio|service/(sqs|sns)|awssdk.*(sqs|sns)|\bpika\b|\bjms\b'
while IFS= read -r hit; do
  [ -n "${hit}" ] && arch_fail "a dependency file names a broker or cache other than NATS: ${hit}"
done < <(arch_dep_hits "${other}")
# An import, in any form: a static import or from line, a Go quoted path with or without an alias, a require( or a dynamic import(.
imports="$(arch_scan "^[[:space:]]*(import|from)[[:space:]].*(${other})|^[[:space:]]*([a-z_.]+[[:space:]]+)?\"[^\"]*(${other})[^\"]*\"[[:space:]]*\$|(require|import)\\(.*(${other})" '' drop '*.go' '*.java' '*.kt' '*.py' '*.ts' '*.svelte' '*.js')"
while IFS= read -r line; do
  [ -n "${line}" ] && arch_fail "imports a broker or cache client other than NATS: ${line}"
done <<<"${imports}"
# Charts: every line of a chart's YAML (its Chart.yaml dependencies, alias and condition included, its templates and its values).
charts="$(find . \( -name node_modules -o -name .git -o -path ./architecture \) -prune -o -type f -name Chart.yaml -print | sort)"
if [ -z "${charts}" ]; then
  arch_fail "no Chart.yaml found, so the charts cannot be checked"
else
  while IFS= read -r chart; do
    dir="$(dirname "${chart}")"
    while IFS= read -r hit; do
      [ -n "${hit}" ] && arch_fail "a chart names a broker or cache other than NATS: ${hit}"
    done < <(grep -rniE "${other}|rabbit|mosquitto|emqx|redpanda|zookeeper" "${dir}" --include='*.yaml' --include='*.tpl' --include='*.yml' | grep -vE '^[^:]+:[0-9]+:[[:space:]]*#' || true)
  done <<<"${charts}"
fi
arch_done
```

**`tools-only-through-mcp`**. Lines 5 on of `fitness/tools-only-through-mcp.sh`:

```bash
# Engine: grep over the agent runtime and placement-core sources (an ArchUnit test would need a second build; the imports are one line each).
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init tools-only-through-mcp "${1:-}"
agent="operator/internal/controller/agent_controller.go"
mcp="agent-runtime/src/main/java/ai/kubemoot/agent/mcp/McpClientService.java"
if [ ! -f "${agent}" ]; then
  arch_fail "${agent} is missing, so nothing can be checked"
elif ! grep -qE '"KUBEMOOT_GATEWAY_ENABLED", Value: valueTrue' "${agent}"; then
  arch_fail "${agent} does not set KUBEMOOT_GATEWAY_ENABLED to true on the agent it builds: the agent would not reach its tools through the gateway"
fi
[ -f "${mcp}" ] || arch_fail "${mcp} is missing, so nothing can be checked"
# Only the tool client and the retrieval client open an MCP connection.
mcpok='^\./agent-runtime/src/main/java/ai/kubemoot/agent/(mcp/McpClientService|rag/RagClient)\.java:'
for dir in agent-runtime placement-core; do
  hits="$(arch_scan 'io\.modelcontextprotocol' "${mcpok}" drop '*.java' | grep "^\./${dir}/" || true)"
  while IFS= read -r line; do
    [ -n "${line}" ] && arch_fail "uses the MCP library outside McpClientService and RagClient: ${line}"
  done <<<"${hits}"
  # No tool that lives in the agent, and no process the agent starts: a tool is somebody else's MCP server.
  hits="$(arch_scan 'langchain4j\.agent\.tool\.Tool;|@Tool\b|ProcessBuilder|Runtime\.getRuntime\(\)' '' drop '*.java' | grep "^\./${dir}/" || true)"
  while IFS= read -r line; do
    [ -n "${line}" ] && arch_fail "holds an in-process tool or starts a process: ${line}"
  done <<<"${hits}"
done
arch_done
```

**`seam-table-has-rule`**. Lines 5 on of `fitness/seam-table-has-rule.sh`:

```bash
# Engine: awk over the docs table and grep over the ADL ids.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init seam-table-has-rule "${1:-}"
bt=$'\x60'
doc=docs/concepts/the-table-and-the-harnesses.md
# Rule ids come from this repository's ADL (the rules are not part of a fixture's tree).
ids="$(grep -hoE '^(ASSERT|NEVER|WHEN) \[[a-z0-9-]+\]' "${ARCH_DIR}"/adl/*.adl | sed 's/.*\[\(.*\)\]/\1/')"
if [ ! -f "${doc}" ]; then
  arch_fail "${doc} is missing, so nothing can be checked"
  arch_done
fi
# The table starts at the header row that begins "| Layer |" and ends at the first line that is not a row. One line per row:
# the row's first cell, a tab, its last cell.
rows="$(awk -F'|' '/^\| Layer \|/{t=1; next} t && /^\|[-| ]+\|$/{next} t && /^\|/{
  last=$(NF-1); first=$2; gsub(/^ +| +$/, "", first); gsub(/^ +| +$/, "", last); print first "\t" last; next} t{exit}' "${doc}")"
if [ -z "${rows}" ]; then
  arch_fail "${doc} has no seam table (a table whose header starts with Layer), so nothing can be checked"
  arch_done
fi
if ! grep -qE '^\| Layer \|.*\| Kept by \|$' "${doc}"; then
  arch_fail "the seam table of ${doc} has no Kept by column"
fi
while IFS=$'\t' read -r layer kept; do
  if [ -z "${kept}" ]; then
    arch_fail "the ${layer} seam has an empty Kept by cell: name a rule, or say None and why"
  elif [[ "${kept,,}" == none* ]]; then
    reason="${kept:4}"; reason="${reason#[ :]}"
    [ "$(wc -w <<<"${reason}")" -ge 4 ] || arch_fail "the ${layer} seam says None without a reason: after None (in any case) write at least four words saying why the seam has no rule, or name a rule: ${kept}"
  else
    named="$(grep -oE "${bt}[a-z0-9-]+${bt}" <<<"${kept}" | tr -d "${bt}")"
    [ -n "${named}" ] || arch_fail "the ${layer} seam names no rule id in backticks: ${kept}"
    for id in ${named}; do
      grep -qx "${id}" <<<"${ids}" || arch_fail "the ${layer} seam names ${id}, which is not a rule in architecture/adl"
    done
  fi
done <<<"${rows}"
arch_done
```

**`dashboards-through-the-map`**. Lines 5 on of `fitness/dashboards-through-the-map.sh`:

```bash
# Engine: grep over the dashboard's dependency files and sources (no dependency-cruiser: the check is a name scan, and one script covers the manifests, the lockfile, the sources and the chart).
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init dashboards-through-the-map "${1:-}"
q="[\"']"
map=operator/chart/kubemoot-operator/dashboard-map/map.json
# Anchors, checked in the main shell: the dashboard's manifest, and the published map with at least one entry.
[ -f dashboard/package.json ] || arch_fail "dashboard/package.json is missing, so nothing can be checked"
if [ ! -f "${map}" ]; then
  arch_fail "${map} is missing: the dashboards are reached through the map, so the map must be published"
elif ! jq -e '.version == 1 and (.entries | length) > 0' "${map}" >/dev/null 2>&1; then
  arch_fail "${map} is not a version 1 map with at least one entry"
fi
# Chart libraries and their wrappers, as a package name (chart.js, echarts, recharts, d3 and its d3-* modules, uplot, apexcharts, plotly).
# A name counts only whole: the dashboard's own crew-chart.js (a Helm chart helper) is not a library.
names='chart\.js|chartjs-[a-z0-9-]+|svelte-chartjs|react-chartjs-2|echarts|echarts-for-react|svelte-echarts|recharts|d3|d3-[a-z0-9-]+|uplot|uplot-[a-z0-9-]+|apexcharts|svelte-apexcharts|react-apexcharts|plotly|plotly\.js[a-z0-9.-]*|react-plotly\.js'
# A dependency file names one: the manifest and the lockfile (their checksums are blanked by arch_dep_hits).
while IFS= read -r hit; do
  [ -n "${hit}" ] && arch_fail "the dashboard depends on a chart library, and a UI draws no time-series chart of its own: ${hit}"
done < <(arch_dep_hits "[\"/](${names})\"" | grep -E '^\./dashboard/' || true)
# The sources import one: a static or side-effect import, a from line, a require( or a dynamic import(, or a script tag that loads one.
imp="(from|import|require)[[:space:]]*\\(?[[:space:]]*${q}(${names})(${q}|/)"
cdn="<script[^>]*(/|${q})(chart(\\.min)?\\.js|echarts(\\.min)?\\.js|uplot[a-z.]*\\.js|apexcharts(\\.min)?\\.js|plotly[a-z0-9.-]*\\.js|d3(\\.min|\\.v[0-9]+(\\.min)?)?\\.js)"
skip='^\./(\.svelte-kit|build|dist|coverage)/'
uses="$(cd dashboard 2>/dev/null && arch_scan "${imp}|${cdn}" "${skip}" drop '*.ts' '*.js' '*.mjs' '*.svelte' '*.html')"
while IFS= read -r line; do
  [ -n "${line}" ] && arch_fail "the dashboard source loads a chart library, and a UI draws no time-series chart of its own: ${line}"
done <<<"${uses}"
# This script scans dashboard/ only (its sources and its chart under dashboard/charts): a UI follows the map's paths and calls no dashboard product's API.
calls="$(cd dashboard 2>/dev/null && arch_scan '/api/(dashboards|ds/query)' "${skip}" drop '*.ts' '*.js' '*.mjs' '*.svelte' '*.html' '*.yaml' '*.yml' '*.tpl')"
while IFS= read -r line; do
  [ -n "${line}" ] && arch_fail "the dashboard calls a dashboard product's API, and a UI only follows the map's paths: ${line}"
done <<<"${calls}"
arch_done
```

### Static memory rule

The rule `fitness-never-erases-crew-memory` of `adl/memory.adl` is static and free-form, so its body is fixed the same way as the seam rules
above: lines 1 to 4 of the file are the usual header, and everything after them is exactly the block below, byte for byte. The decisions the block
carries, which you keep when the rule changes:

- Fitness code is the operator's `fitness_*.go` and `crewfitness*.go` controllers and the Go files of `fitness-runner`; tests and comments never count.
- Any name of an erasure, a promotion or a fact deletion other than a trial's, of a crew, Moot or person scope, or of the Moot store's erase and delete routes, is a violation, wherever it stands in a non-comment line.
- The one door is the `MemoryPurger` interface of `fitness_trials.go`: it must offer `EraseTrial`, and no method but `Namespace` and `EraseTrial`. A missing file fails; the function never passes vacuously.

**`fitness-never-erases-crew-memory`**. Lines 5 on of `fitness/fitness-never-erases-crew-memory.sh`:

```bash
# Engine: grep over the production Go sources of the fitness controllers and the fitness runner, and an awk read of the MemoryPurger interface (no depguard: the names are in strings as well as in imports).
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init fitness-never-erases-crew-memory "${1:-}"
# The fitness controllers (fitness_*.go, crewfitness*.go) and the runner. Tests and comments never count.
fitness='^\./(operator/internal/controller/(fitness_|crewfitness)[^/]*|fitness-runner/[^/]*)\.go:'
names='EraseCrew|EraseScope|EraseConversation|ErasePrincipal|PromoteCrew|DeleteFact|ScopeCrew|ScopeMoot|ScopePerson|/v1/erase/|/v1/memory/(delete|promote)'
hits="$(arch_scan "${names}" '' drop '*.go' | grep -E "${fitness}" || true)"
while IFS= read -r line; do
  [ -n "${line}" ] && arch_fail "fitness code reaches memory a trial does not own: ${line}"
done <<<"${hits}"
# The anchor, checked in the main shell: the one door fitness code erases through, and what it can erase.
purger=operator/internal/controller/fitness_trials.go
if [ ! -f "${purger}" ]; then
  arch_fail "${purger} not found, so the MemoryPurger interface cannot be checked"
else
  methods="$(awk '/^type MemoryPurger interface/ {in_i=1; next} in_i && /^}/ {exit} in_i && /^[[:space:]]+[A-Z][A-Za-z]*\(/ {sub(/\(.*/, ""); gsub(/[[:space:]]/, ""); print}' "${purger}")"
  if ! grep -qx 'EraseTrial' <<<"${methods}"; then
    arch_fail "${purger}: MemoryPurger has no EraseTrial method"
  fi
  while IFS= read -r method; do
    case "${method}" in
      ''|Namespace|EraseTrial) ;;
      *) arch_fail "${purger}: MemoryPurger offers ${method}, and the only thing it may erase is a trial" ;;
    esac
  done <<<"${methods}"
fi
arch_done
```

### Static fixtures rule

The rule `fitness-fixtures-stay-in-the-sandbox` of `adl/memory.adl` is static and free-form, so its body is fixed the same way: lines 1 to 4 of the
file are the usual header, and everything after them is exactly the block below, byte for byte. The decisions the block carries, which you keep when
the rule changes:

- The fixture allowlist is the table of `operator/pkg/fitnessscript/setup.go` between the `fixture-kinds:begin` and `fixture-kinds:end` markers. A cluster-scoped kind or a kind that grants access in it is a violation, and a table that cannot be read fails: the function never passes vacuously.
- `fitness_setup_apply.go` is the one writer of fixtures. It must check the kind with `FixtureAPIVersion`, refuse finalizers (`GetFinalizers()`) and owner references (`GetOwnerReferences()`), and set the namespace of every object to `sandbox`. The parser reads `Finalizers` and `OwnerReferences` to refuse them too.
- `fitness_setup_wait.go` writes nothing. `fitness_setup.go` writes only the sandbox namespace (`ns`), its quota (`quota`), its network policy (`sandboxNetworkPolicy(`), the fixture identity (`sa`, `binding`, the token request `sa, req`) and the CrewFitness status (`cf`).
- The operator holds no right on a fixture kind: no `kubebuilder:rbac` marker of the setup files names one, and `applyFixture` is never called with the operator's own client (`r`). The chart's `templates/fitness-fixtures-rbac.yaml` ClusterRole holds only the allowlisted workload kinds, never a Secret, access object, namespace or wildcard. `ensureReadBinding` calls `sandboxReadRoleAllowed(` before it binds the suite's read role, and the chart's `bind` rule names its roles (`resourceNames`).
- A function of `fitness_setup.go` that deletes a namespace calls `isSandboxOf` in the same function, and `isSandboxOf` reads the sandbox, trial and trial-namespace labels.
- No Go file outside the setup files and the parser calls `applyFixture` or builds a `SetupManifest`.
- The violation fixtures build a minimal healthy tree (`fixtures/fitness-fixtures-stay-in-the-sandbox/healthy-tree.sh`) and break one thing each.

**`fitness-fixtures-stay-in-the-sandbox`**. Lines 5 on of `fitness/fitness-fixtures-stay-in-the-sandbox.sh`:

```bash
# Engine: grep and awk over the production Go sources of the fitness setup (no depguard: the rule is about which file writes which object, not about imports).
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init fitness-fixtures-stay-in-the-sandbox "${1:-}"
ctl=operator/internal/controller
parser=operator/pkg/fitnessscript/setup.go
apply="${ctl}/fitness_setup_apply.go"
setup="${ctl}/fitness_setup.go"
waits="${ctl}/fitness_setup_wait.go"
# 1. The allowlist of fixture kinds (between the fixture-kinds markers) holds no cluster-scoped or access-granting kind.
if [ ! -f "${parser}" ]; then
  arch_fail "${parser} not found, so the fixture allowlist cannot be checked"
else
  kinds="$(awk '/fixture-kinds:begin/ {in_t=1; next} /fixture-kinds:end/ {in_t=0} in_t && /"[A-Za-z]+":/ {match($0, /"[A-Za-z]+"/); print substr($0, RSTART + 1, RLENGTH - 2)}' "${parser}")"
  if [ -z "${kinds}" ]; then
    arch_fail "${parser}: no fixture kinds found between the fixture-kinds markers, so the allowlist cannot be checked"
  fi
  while IFS= read -r kind; do
    case "${kind}" in
      Namespace|Node|PersistentVolume|StorageClass|ClusterRole|ClusterRoleBinding|Role|RoleBinding|Secret|ServiceAccount|CustomResourceDefinition|APIService|PriorityClass|IngressClass|MutatingWebhookConfiguration|ValidatingWebhookConfiguration)
        arch_fail "${parser}: ${kind} is in the fixture allowlist, and a fixture is never cluster-scoped or a grant of access" ;;
    esac
  done <<<"${kinds}"
fi
# 1b. The parser refuses a manifest with finalizers or owner references.
if [ -f "${parser}" ]; then
  grep -q 'Finalizers' "${parser}" || arch_fail "${parser}: the parser does not read metadata.finalizers, so a fixture could hold the sandbox's deletion"
  grep -q 'OwnerReferences' "${parser}" || arch_fail "${parser}: the parser does not read metadata.ownerReferences, so a fixture could be owned by an object elsewhere"
fi
# 2. The applier checks the allowlist and forces the sandbox namespace on every object it writes.
if [ ! -f "${apply}" ]; then
  arch_fail "${apply} not found, so the fixture writer cannot be checked"
else
  grep -q 'FixtureAPIVersion(' "${apply}" || arch_fail "${apply}: the fixture writer does not check the kind against the allowlist (FixtureAPIVersion)"
  grep -q 'obj\.SetNamespace(sandbox)' "${apply}" || arch_fail "${apply}: the fixture writer does not set the namespace of the object to the sandbox"
  grep -q 'GetFinalizers()' "${apply}" || arch_fail "${apply}: the fixture writer does not refuse finalizers"
  grep -q 'GetOwnerReferences()' "${apply}" || arch_fail "${apply}: the fixture writer does not refuse owner references"
  if grep -vE '^[[:space:]]*//' "${apply}" | grep -qE 'SetNamespace\((ns|namespace|obj\.GetNamespace\(\)|m\.|"[^"]*")'; then
    arch_fail "${apply}: the fixture writer sets a namespace other than the sandbox"
  fi
fi
# 3. The wait file writes nothing, and the setup file writes only the sandbox namespace, its quota, its network policy, the fixture identity
# (its ServiceAccount, RoleBinding and token) and the read binding, and the CrewFitness status.
writes='\.(Create|Update|Patch|Delete|DeleteAllOf)\('
if [ -f "${waits}" ]; then
  hit="$(grep -nE "${writes}" "${waits}" | grep -vE '^[0-9]+:[[:space:]]*//' || true)"
  [ -z "${hit}" ] || arch_fail "${waits}: the wait file writes an object: ${hit}"
fi
if [ -f "${setup}" ]; then
  while IFS= read -r line; do
    [ -z "${line}" ] && continue
    case "${line}" in
      *'(ctx, ns)'*|*'(ctx, ns,'*|*'(ctx, quota)'*|*'(ctx, cf)'*|*'(ctx, sandboxNetworkPolicy('*|*'(ctx, sa)'*|*'(ctx, binding)'*|*'(ctx, sa, req)'*) ;;
      *) arch_fail "${setup}: a write that is not the sandbox namespace, its quota, its network policy, the fixture identity, the read binding or the CrewFitness status: ${line}" ;;
    esac
  done < <(grep -nE "${writes}" "${setup}" | grep -vE '^[0-9]+:[[:space:]]*//' || true)
  # 4. A function that deletes a namespace checks isSandboxOf in the same function.
  unguarded="$(awk '
    /^func / { if (del && !guard) print name; name=$0; del=0; guard=0 }
    /\.Delete\(ctx, ns\)/ { del=1 }
    /isSandboxOf\(/ { guard=1 }
    END { if (del && !guard) print name }
  ' "${setup}")"
  while IFS= read -r fn; do
    [ -n "${fn}" ] && arch_fail "${setup}: deletes a namespace without checking isSandboxOf in the same function: ${fn}"
  done <<<"${unguarded}"
  guard="$(awk '/^func isSandboxOf/ {in_f=1} in_f {print} in_f && /^}/ {exit}' "${setup}")"
  for label in labelFitnessSandbox labelFitnessTrial labelFitnessTrialNamespace; do
    grep -q "${label}" <<<"${guard}" || arch_fail "${setup}: isSandboxOf does not check ${label}"
  done
else
  arch_fail "${setup} not found, so the sandbox delete cannot be checked"
fi
# 4b. The operator holds no write right on a fixture kind: a kubebuilder RBAC marker of the setup files names none, and fixtures are applied
# as the sandbox's fixture identity (a client the writer is given), never as the operator's own client.
fixture_resources='configmaps|pods|services|deployments|statefulsets|daemonsets|cronjobs|jobs|secrets'
for f in "${setup}" "${apply}" "${waits}"; do
  [ -f "${f}" ] || continue
  hit="$(grep -E '^// \+kubebuilder:rbac' "${f}" | grep -E "resources=([a-z/]+;)*(${fixture_resources})(;|,|$)" || true)"
  [ -z "${hit}" ] || arch_fail "${f}: the operator is given rights on a fixture kind, and fixtures are written under the fixtures ClusterRole instead: ${hit}"
done
if [ -f "${setup}" ] && grep -vE '^[[:space:]]*//' "${setup}" | grep -qE 'applyFixture\(ctx, r\b'; then
  arch_fail "${setup}: fixtures are applied with the operator's own client, not the fixture identity's"
fi
# 4c. The chart's fixtures ClusterRole holds only the verbs on the allowlisted workload kinds, and no Secret, access object or namespace.
role=operator/chart/kubemoot-operator/templates/fitness-fixtures-rbac.yaml
if [ ! -f "${role}" ]; then
  arch_fail "${role} not found, so the fixtures ClusterRole cannot be checked"
else
  rules="$(awk '/fitness-bind/ {exit} {print}' "${role}" | grep -E '^[[:space:]]*resources:' || true)"
  [ -n "${rules}" ] || arch_fail "${role}: no rules found in the fixtures ClusterRole"
  grep -qE '"(secrets|serviceaccounts|roles|rolebindings|clusterroles|clusterrolebindings|namespaces|nodes|persistentvolumes|\*)"' <<<"${rules}" &&
    arch_fail "${role}: the fixtures ClusterRole grants a Secret, an access object, a namespace or a wildcard: ${rules}"
fi
# 4d. The read role a suite names is checked against the chart's list before it is bound, and the chart's bind right names its roles.
if [ -f "${setup}" ]; then
  awk '/^func \(r \*CrewFitnessReconciler\) ensureReadBinding/ {in_f=1} in_f && /sandboxReadRoleAllowed\(/ {ok=1} in_f && /^}/ {exit} END {exit !ok}' "${setup}" ||
    arch_fail "${setup}: ensureReadBinding binds the suite's read role without checking it against the chart's list (sandboxReadRoleAllowed)"
fi
if [ -f "${role}" ]; then
  grep -A2 'verbs: \["bind"\]' "${role}" | grep -q 'resourceNames:' ||
    arch_fail "${role}: the operator's bind right does not name its roles (resourceNames), so it would bind any ClusterRole"
fi
# 5. No other fitness or controller code applies fixtures or writes through the fixture writer.
other="$(arch_scan 'applyFixture\(|SetupManifest\{' '' drop '*.go' | grep -vE "^\./(${ctl}/fitness_setup[a-z_]*\.go|operator/pkg/fitnessscript/)" || true)"
while IFS= read -r line; do
  [ -n "${line}" ] && arch_fail "code outside the fitness setup files applies fixtures: ${line}"
done <<<"${other}"
arch_done
```

### Placement service rule

`placement-ready-without-leadership` (`adl/crews.adl`) is a static rule over a Java source file and a rendered chart, and its body is fixed
for the same reason as the seam rules: its prose leaves open which classes count as a readiness check, and whether a chart with one replica
must route by label (it need not; a lone replica is the leader). Lines 1 to 4 are the usual header (shebang, `# Rule:`, `# ADL:` copied from the rule, the `# Generated from` line);
everything after them is exactly the block below, byte for byte. The decisions it carries, which you keep when the rule changes: the source half reads
the body of every `@Readiness` class (from the annotation to the closing brace at four spaces) and fails on `isLeader` or `Leadership` in it; the chart half
reads a recorded `rendered.yaml` in the root when there is one (how the violation fixtures run offline) and otherwise `helm template`, and applies only
with more than one placement service replica; a tree that holds neither the source file nor a render fails, so the rule never passes vacuously.

```bash
# Engine: awk over ServiceLifecycle.java, and helm template with yq over the chart (or a recorded render, rendered.yaml in the root, which is how the violation fixtures run offline).
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init placement-ready-without-leadership "${1:-}"
chart=operator/chart/kubemoot-operator
source_file=placement-service/src/main/java/ai/kubemoot/placement/ServiceLifecycle.java
checked=0

# check_source: the body of every @Readiness class (from the annotation to the closing brace at four spaces) must not name leadership.
check_source() {
  local body
  checked=$((checked + 1))
  body="$(awk '/@Readiness/ { on = 1 } on { print } on && /^    }$/ { on = 0 }' "${source_file}")"
  [ -n "${body}" ] || arch_fail "${source_file} has no @Readiness check, so readiness is not defined"
  if grep -qiE 'isLeader|leadership' <<<"${body}"; then
    arch_fail "a @Readiness check in ${source_file} reads leadership, so a standby is never Ready and Helm and Flux stall: $(grep -iE 'isLeader|leadership' <<<"${body}" | head -n 1 | sed 's/^[[:space:]]*//')"
  fi
}

# check_render <file>: with more than one replica the Service routes by the role label and readiness is the plain health path.
check_render() {
  local file="$1" replicas selector path
  checked=$((checked + 1))
  replicas="$(yq -N 'select(.kind == "Deployment" and .metadata.labels."app.kubernetes.io/component" == "placement-service") | .spec.replicas' "${file}" 2>/dev/null | head -n 1)"
  case "${replicas}" in "" | null) arch_fail "the render has no placement service Deployment"; return ;; esac
  [ "${replicas}" -gt 1 ] 2>/dev/null || return 0
  selector="$(yq -N 'select(.kind == "Service" and .metadata.labels."app.kubernetes.io/component" == "placement-service") | .spec.selector."kubemoot.ai/placement-role"' "${file}" 2>/dev/null | head -n 1)"
  if [ -z "${selector}" ] || [ "${selector}" = null ]; then
    arch_fail "the placement service has ${replicas} replicas and its Service selector has no kubemoot.ai/placement-role label, so it can route to the leader only through readiness, which a standby can never pass"
  fi
  path="$(yq -N 'select(.kind == "Deployment" and .metadata.labels."app.kubernetes.io/component" == "placement-service") | .spec.template.spec.containers[0].readinessProbe.httpGet.path' "${file}" 2>/dev/null | head -n 1)"
  [ "${path}" = /q/health/ready ] ||
    arch_fail "the placement service readinessProbe path is '${path}', not /q/health/ready, with ${replicas} replicas"
}

[ ! -f "${source_file}" ] || check_source
if [ -s rendered.yaml ]; then
  check_render rendered.yaml
elif [ -d "${chart}" ]; then
  render="$(mktemp)"
  trap 'rm -f "${render}"' EXIT
  helm dependency build "${chart}" >/dev/null 2>&1 || arch_fail "helm could not build the chart's dependencies"
  helm template check "${chart}" >"${render}" || arch_fail "helm could not render the chart with its defaults"
  [ "${FAILURES}" -gt 0 ] || check_render "${render}"
fi
[ "${checked}" -gt 0 ] || arch_fail "neither ${source_file} nor a rendered chart is here, so nothing can be checked"
arch_done
```

## Engines: the adoption test

Do not build what exists. A function is a thin caller of an engine where one fits:

| Rule shape | Engine |
|---|---|
| Go package dependency rules | depguard in golangci-lint or arch-go, when a rule is about imports. The Go `internal` rule already stops a component importing a store backend at compile time; the name scan stays a script |
| TypeScript module rules | dependency-cruiser, only when a TypeScript rule needs it |
| Rendered manifest rules | conftest with Rego, only when a manifest rule needs it |
| Generated files | the repository's own `make manifests generate` and `git status` |
| Names in shipped files | the repository's own `scripts/check-neutral-names.sh` |
| Java test methods JUnit would skip | an awk scan of the `*Test.java` files; ArchUnit selects methods by annotation, so it cannot find a method that lost it |
| Everything else | a small script, like `.github/scripts/test-bucket-names.sh` |

Evidence comes from the readers of the library catalog above, one per source of `adl/sources.adl`. Name the engine in the function's opening comment. Use `jq`, `yq`, `grep` and `awk` only; no Python.

## The surface inventory

`fitness/lib/surface-inventory.sh` prints the surface users rely on, one `kind<TAB>name` line each,
sorted: Go HTTP routes by component, the dashboard's route files and their methods, MCP tool names,
CRD fields (`<Kind>.<path>` from `operator/config/crd/bases`) and chart values (from each chart's
`values.yaml`). `architecture/surface/inventory.txt` is its output, committed; the maintainers regenerate it when
the surface changes on purpose. A line leaves the inventory only in a pull request with a recorded decision.

## The trees

The trees belong to the rule. A person writes them with its case lines, and you read none of them and write none of them:

- `fixtures/<id>/<case>/` or `fixtures/<id>/<case>.<variant>/` breaks one case of the rule. A tree is used as the root, or holds
  a `setup.sh` that builds the root (a git history for a rule about a pull request, its base commit in `.arch-base`).
- `healthy/<id>/base/` is a healthy tree, and `healthy/<id>/<case>.<variant>/` shows an `ASSERT` case holding: an allowance, a
  near miss. Each tree is the base plus one change.
- A one-line rule has `fixtures/<id>/<name>/` trees for the rule as a whole.

## Punctuation

ASCII only in every file, and in every filename (letters, digits, hyphen, underscore, period). Never an
em dash (U+2014) or an en dash (U+2013). No names of any particular install. US English.

## Provenance

The functions in this repository were written by an AI coding agent from this prompt and reviewed by
the maintainers. When a rule changes, change its case lines and its trees together, then regenerate its function from
this prompt in two fresh sessions and run `verify/agree.sh` on the two. When they disagree, the rule gains the case that
was missing; a function body or a pattern is never pinned in this prompt or in the rule. A hand edit to a generated file is overwritten and is rejected in review.
