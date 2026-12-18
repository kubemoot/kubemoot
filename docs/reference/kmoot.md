---
title: "kmoot Reference"
weight: 80
description: "Command reference for the kmoot command-line tool."
aliases:
  - /docs/reference/kmctl/
  - /docs/reference/cf-cli/
---

`kubectl kmoot` is the command-line tool for Kubemoot. It is a convenience layer over
Kubemoot's Kubernetes resources, consistent in flag and output style with `kubectl`,
`istioctl`, and `helm`. The command layout (noun-first resource commands + global
manifest verbs) is a deliberate design choice; see
[Command structure](../../user-guides/kmoot/#command-structure) in the user guide.

This reference covers the shipped command surface. Commands marked **planned** are
designed but not yet implemented; all others work today. Check your installed version
with `kubectl kmoot version`. Every command has runnable `--help` examples, and `get` commands
offer shell completion of resource names. Run `kubectl kmoot <command> --help` for the same
information inline.

## Global flags

These flags apply to every command:

| Flag | Short | Default | Description |
|---|---|---|---|
| `--kubeconfig` | | `~/.kube/config` | Path to the kubeconfig file |
| `--context` | | current context | Kubeconfig context to use |
| `--namespace` | `-n` | kubeconfig context namespace, else `default` | Kubernetes namespace |
| `--cluster` | | | Kubeconfig cluster override |
| `--user` | | | Kubeconfig user override |
| `--as` | | | Username to impersonate |
| `--verbose` | `-v` | | Print the underlying error after the message of a failed command (`KMOOT_DEBUG=1` does the same) |
| `--help` | `-h` | | Show help for the command |

`-A` (`--all-namespaces`) and `-o` (`--output`) are not global. They belong to the commands that list or print resources, and their meaning varies by command (for example, `-o` is the rendering of the stream for `kubectl kmoot conversation ask`). Where it exists, `-o` always names an output format or a stream rendering, never a path. Commands that write files take a path flag instead: `--dir` for `kubectl kmoot crew init` and `kubectl kmoot memory export`, `--output-file` for `kubectl kmoot fitness download` and `kubectl kmoot conversation export`. The old `-o`/`--output` spelling on those four commands still works for one release, is hidden from help, and prints a deprecation message on stderr. A value of `-` is refused: these commands write a file or directory, never standard output.

## Mistyped subcommands

A subcommand that a group does not have is an error: the message names it, a "Did you mean"
hint suggests the closest commands, and the exit code is 1. A bare group (`kubectl kmoot crew`)
still prints its help.

```bash
kubectl kmoot crew lst
# Error: unknown command "lst" for "kubectl kmoot crew"
# Did you mean: list?
```

## Commands that change state need a Kubernetes context

Every `kubectl kmoot` command that changes Kubemoot state needs a usable Kubernetes context:

- `apply` and `delete`
- `model add`
- `fitness run`, `pause`, `resume` and `stop`
- `mcp report pin` and `unpin`
- `conversation ask`, `replay`, `stop`, `pause`, `resume` and `delete`
- `memory import`, `add`, `edit`, `delete` and `clear`

Before it sends anything, the command checks the context: the kubeconfig is readable, the
context in effect (`--context`, else the current context) exists in it, the context's
user carries credentials, and the API server is reachable and accepts them. The last
check is one read-only request to the API server. When a check fails, the command stops
before it does anything and prints what is missing and the fix: `kubectl config use-context NAME`,
`--context NAME`, or `--kubeconfig PATH`. A process running in a pod with a service
account and no kubeconfig context uses the service account as its identity.

Memory commands go through the operator's [memory API](../memory-api/) and take no NATS address.

Commands that only read, and the local commands `create`, `version` and `completion`,
do not run this check.

## Output formats

Commands that list or print resources take `-o`. The default is a table. `-o yaml` and `-o json` print the full object. `-o kyaml` prints KYAML, the strict YAML subset that `kubectl get -o kyaml` prints: every string is quoted, maps use `{ }`, and lists use `[ ]`. KYAML is valid YAML, so any YAML parser reads it, and it removes the ambiguities of unquoted values such as `no` or `on` and of indentation.

```bash
kubectl kmoot crew get demo -o kyaml
```

`-o kyaml` works wherever a command accepts `-o yaml`. YAML stays the default.

---

## kubectl kmoot version

```
kubectl kmoot version [--client] [--short] [-o yaml|json|kyaml]
```

Print `kubectl kmoot`'s own version and the Kubemoot release of the cluster it is connected to,
as a client line and a server line like `kubectl version`. The release comes from
`status.release` of the `KubemootConfig` the operator maintains, read through the
Kubernetes API with the active kubeconfig context. A build that was never stamped with a
release (a source build, or an unstamped chart) shows as `development build`.

Unlike `kubectl version`, the command exits 0 when the cluster cannot be reached or
reports no release. The client version is a complete answer on its own, so a script that
asks for it on a machine with no cluster still gets it; the server line, or
`serverMessage` with `-o`, says why there is no server version.

The server line gives the reason in the words `kubectl kmoot` uses for every other failure (see
[Errors](#errors)), and the client line is always printed:

| Server line | Meaning |
|---|---|
| `Kubemoot <release>` | The operator reported its release |
| `unavailable (cannot reach the Kubernetes API server ...)` | No cluster could be reached with this kubeconfig and context |
| `unavailable (no Kubernetes cluster is configured ...)` | The kubeconfig has no current context |
| `unavailable (Kubemoot is not installed: no KubemootConfig named default)` | The cluster has no such `KubemootConfig` |
| `unavailable (you are not allowed to get kubemootconfigs ...)` | The credentials cannot read the `KubemootConfig` |
| `unavailable (the operator has not written its status yet)` | The operator has not reconciled the object |
| `unavailable (this operator does not report a release; upgrade Kubemoot to see it)` | The operator is older than the release field |

With `-v` or `KMOOT_DEBUG=1` the server line also carries the underlying error
(`; cause: ...`), and `serverCause` appears with `-o`.

| Flag | Description |
|---|---|
| `--client` | Print only the client line; do not contact the cluster |
| `--short` | Print only the `kubectl kmoot` version string, without contacting the cluster. Cannot be combined with `-o` |
| `-o`, `--output` | `yaml`, `json`, or `kyaml`: `clientVersion` and either `serverVersion.release` or `serverMessage` |

**Example:**

```bash
kubectl kmoot version
# Client Version: kmoot <version> (commit <commit>, built <date>)
# Server Version: Kubemoot <release>

kubectl kmoot version --short
# <version>
```

`-o json` with a release, and without one (`serverMessage` appears only when there is no
release):

```json
{
  "clientVersion": { "version": "<version>", "commit": "<commit>", "date": "<date>" },
  "serverVersion": { "release": "<release>" }
}
```

```json
{
  "clientVersion": { "version": "<version>", "commit": "<commit>", "date": "<date>" },
  "serverMessage": "cannot reach the Kubernetes API server (context \"<context>\")"
}
```

---

## kubectl kmoot info

```
kubectl kmoot info [-o yaml|json|kyaml]
```

Print the resolved kubeconfig context, namespace, server URL, and server version.
Useful for confirming which cluster and namespace `kubectl kmoot` is pointed at before
running commands.

**Example:**

```bash
kubectl kmoot info
# Context:    homelab
# Namespace:  kubemoot
# Server:     https://k8s.example.com:6443
# Version:    v1.31.2

kubectl kmoot info -o yaml
```

---

## kubectl kmoot status

```
kubectl kmoot status
```

Check cluster reachability and confirm that the Kubemoot API group
(`kubemoot.ai`) is installed. Exits non-zero if the cluster is unreachable or
Kubemoot is not registered.

**Example:**

```bash
kubectl kmoot status
# Cluster:  reachable (v1.31.2)
# Kubemoot: installed (kubemoot.ai/v1alpha1)
```

---

## kubectl kmoot install

```
kubectl kmoot install [--context NAME | --new-kind] [--model-server host|cpu] [--model NAME] [--dry-run] [--yes]
```

Install Kubemoot on one machine from the published charts: the operator, NATS and a starter crew named `hello`. It
asks where to install, which model server and which model, shows the plan, installs, and ends on a readiness check.
Every question has a flag, so a fully flagged run asks nothing. `--ask "QUESTION"` adds a last step that puts a question
to the crew. `--source`, `--insecure-registry` and `--registry-auth` take the charts and images from a private registry. `--manifests DIR` (or the `KMOOT_MANIFESTS` environment
variable; the flag wins) uses the installer manifests in a directory instead of the download, without checking them.
`--rerun` goes on into an install kmoot recorded for the context: a stopped install continues with the answers it was given
(each question no flag answers is not asked again), a finished one (the crew has answered) prints when it finished, exits 0 and
has nothing to resume (a failed `--ask` leaves the install resumable, and the rerun retries the check), and with no recorded install it changes nothing about the run.
[Install with kmoot](/docs/introduction/install/) documents the screens, every flag and the model choice, and
[After You Install](/docs/introduction/next-steps/) says what to do next.

## kubectl kmoot uninstall

```
kubectl kmoot uninstall [--context NAME] [--plan] [--yes] [--keep-cluster] [--include-others]
```

Remove what `kubectl kmoot install` recorded and nothing else: the starter crew and its Moot, the Helm releases, the model
server and models the install registered, the Kubemoot definitions, the namespaces it made and, last, the kind cluster
when the install created it. `--plan` shows the plan and stops. It never deletes a cluster or context the install did
not create, and it is idempotent: with nothing left it says "Nothing to remove". See
[Uninstall](/docs/introduction/install/#uninstall).

---

## kubectl kmoot crew init

```
kubectl kmoot crew init <name> [flags]
```

Scaffold a crew directory on this machine. It writes files and changes nothing in a cluster. The output is a set
of Kubemoot manifests ready to review, customise, and apply with `kubectl kmoot apply -f`.

By default the scaffold is one coordinator and nothing else. Until you add agents with
[`kubectl kmoot agent add`](#kubectl-kmoot-agent-add), the crew answers each question from its coordinator, from the
model's own knowledge, with no tools. `--template kubernetes-reader` scaffolds the **starter crew** instead: a
read-only guide to the Kubernetes namespace it is installed into. Ask it what is running, what is wrong, and why; it
reads the namespace with real tools and answers from what it found. It never changes anything. See
[The starter crew](../../user-guides/starter-crew/) for what it contains and a walkthrough. The sections below describe
the starter crew's output.

`<name>` is the crew's Kubernetes name and becomes the Kubernetes name of its objects. It
must be a DNS-1123 label: lowercase letters, digits, and hyphens, starting and ending with a
letter or digit, at most 36 characters. The operator names objects after the crew, and the
longest is the tool index Service `<crew>-kubernetes-mcp-tools-query`, which must fit a
63-character DNS label (and the name stays under Helm's 53-character release-name limit).
`--display-name` sets the name people read.

On a TTY, `kubectl kmoot crew init` runs interactively: it asks for the display name first (default:
`<name>`), then the number of specialists. Pass `--no-input` with explicit flags to make it
scriptable.

**Models.** The crew ships no `Model` objects and names no model server. Its
`CrewSchedulingPolicy` states what the crew needs: every phase requires a model that can
call tools (`capability/tool-calling: "true"`), mulling ranks the allowed models by
`qualityBias` (which reads the `kubemoot.ai/size` label), and triage sets `preferFaster: 50`
to favor the model calibration measured fastest. The scheduler matches those rules against
the cluster's [model catalog](../models/#the-model-catalog), so the same crew installs on any
cluster with a model that can call tools. Scaffolding needs no cluster. When the current
cluster can be read, `kubectl kmoot crew init` reads its catalog and warns when no model in it can call
tools; such a crew applies Ready and runs, degraded and without tools, on the best model the catalog has until a model server offers one that calls tools.
See [kubectl kmoot model list](#kubectl-kmoot-model-list).

Output is written to `<dir>/<name>/` and includes:

- A `Crew` manifest and a `CrewSchedulingPolicy` that states what the crew needs from the
  cluster's model catalog
- A coordinator `Agent` and N specialist `Agent` resources (see `--members`)
- `PromptModule` resources in ADL for the coordinator and each specialist
- One Kubernetes `MCPServer` in read-only mode and the `MCPGateway` the agents reach it through
- A namespaced `Role` and `RoleBinding` that allow get, list, and watch (see **Access** below)
- A starter `CrewFitnessSuite` of 3 to 7 scenarios, all of which pass on a fresh install
- A ConfigMap `<name>-fitness` holding the scenario files, so the deployed crew carries its
  scenarios (see **Fitness scenarios** below)
- A `README.md` with a "first five minutes" guide, titled with the display name and noting
  "Its Kubernetes name is `<name>`"

With `--chart`, the same manifests are laid out as a Helm chart instead of loose YAML:

```
demo/
  Chart.yaml
  values.yaml
  templates/
    crew.yaml
    agents.yaml
    promptmodules.yaml
    tools.yaml
    rbac.yaml
    fitness-scenarios.yaml
  fitness/
    fitness.yaml
  README.md
```

**The Moot.** Who may ask a crew is set by the [Moot](../moot/) that owns its namespace, not by the crew,
so the scaffolded `Crew` sets no access. A Moot is cluster scoped and named for the project, and the
operator creates the namespace it owns (`spec.namespacePattern`, default `*`: the namespace is the Moot's
name) and records it in `status.namespace`. `kubectl kmoot crew init` also writes `<name>-moot.yaml` next to
`<dir>/<name>/`, never inside it (a crew chart that rendered the Moot would fight any other chart
in the namespace over it): a Moot named `<name>` with `namespacePattern: "*"` and
`spec.door.access.allowAnonymous: true`, so the namespace is `<name>`. With `-n NAME` the project is named
`NAME` instead and so are its Moot and namespace. It lets anyone who can reach the door ask, for a
try-out on your own cluster; remove `allowAnonymous` and set an identity before anyone else can reach
the namespace. The `Next:` line creates the Moot only where it does not exist (it never replaces
one), waits for the operator to report `status.namespace`, and then deploys the crew into that
namespace.

The fitness suite is kept in `fitness/`, outside `templates/`, so `helm install` never
starts a run on its own; apply it yourself when you want one. This is the layout
[CrewForge](../../ecosystem/crewforge/) scaffolds when you use **New Kubemoot Crew Here**,
and the layout its Crew Sources view expects a chart source to have.

| Flag | Short | Description |
|---|---|---|
| `--archetype NAME` | | The [CrewArchetype](../crewarchetype/) the crew runs on, written to `Crew.spec.archetype` (default `panel`) |
| `--template NAME` | | What to scaffold: `coordinator` (the default, one coordinator) or `kubernetes-reader` (the read-only Kubernetes starter) |
| `--moot NAME` | | The Moot (the project) the crew belongs to. It owns the crew's namespace, which the manifests name (default: `<name>`; `-n` is the same) |
| `--display-name "..."` | | The name people read: any one line of text, no line breaks, tabs, or control characters, at most 100 characters (default: `<name>`). Stored as the `kubemoot.ai/display-name` annotation |
| `--members N` | | With `--template kubernetes-reader`: agents beside the coordinator, 1 to 5 (default: prompted interactively). Size 1 is `workloads`; each larger size adds the next of `events`, `networking`, `config`, and `reviewer` |
| `--no-input` | | Never prompt; inputs not given as flags take their defaults |
| `--dir DIR` | | Directory to write scaffold output (default: `.`) |
| `--context` | | Kubeconfig context whose model catalog is checked for a model that can call tools (a global `kubectl kmoot` flag) |
| `--chart` | | Lay the crew out as a Helm chart (`Chart.yaml`, `templates/`, `fitness/`) instead of loose manifests |
| `--schema-url URL` | | The JSON Schema the editor files point at (default: the newest Kubemoot release's). For a mirror on a network that cannot reach GitHub |

**Editor settings.** The scaffold writes `.vscode/settings.json` and `.vscode/extensions.json`,
so a fresh crew opens in VS Code with no Problems. The settings map every YAML file of the crew
to the Kubemoot [JSON Schema](../json-schemas/), which Red Hat YAML checks as you type: a
misspelled field is an error and hover shows the field's description. With `--chart` they also
associate `templates/` with the Helm language, since a chart's templates hold Helm actions and
are not YAML until Helm renders them. The extensions file recommends Red Hat YAML, the
Kubernetes extension, and CrewForge. A chart also gets a `.helmignore` that keeps `.vscode/`
out of the packaged chart.

**Display name.** `--display-name` is stored as the annotation `kubemoot.ai/display-name` on
the `Crew` (in `crew.yaml`, or `templates/crew.yaml` for a chart) and, with `--chart`, in the
`annotations` of `Chart.yaml`. The `README.md` title is the display name. Text containing
`{{` is written safely for Helm: it is rendered verbatim and never executed. Tools such as
[CrewForge](../../ecosystem/crewforge/) show the display name and fall back to the
Kubernetes name when the annotation is absent.

**Fitness scenarios.** The scaffold deploys the crew's scenarios as a ConfigMap, so a
running crew carries them. In chart mode, `templates/fitness-scenarios.yaml` builds the
ConfigMap `<name>-fitness` from the files in `fitness/` (`.Files.Glob "fitness/*"`), labeled
`kubemoot.ai/crew: <name>` and `kubemoot.ai/fitness-kind: scenarios`. In bundle mode, the
same ConfigMap is written to `access/fitness-scenarios.yaml`; apply it with
`kubectl apply -n <ns> -f access/` beside the RBAC, because `kubectl kmoot apply` takes only
`kubemoot.ai` kinds. A ConfigMap starts nothing: installing the crew still never starts a
run. CrewForge lists and runs a live crew's scenarios from this ConfigMap.

**Scope.** The coordinator's `AGENT.md` has a `scope` component switched by the chart value
`access.clusterWide`. By default (`false`) the crew reads only its own namespace; answers
name it ("in namespace X") and never describe "your cluster". When `true`, it reads the
whole cluster read-only without Secrets and names the namespace of each resource. Asked
about other namespaces or the whole cluster, a namespace-scoped crew says its access is
limited to its namespace, that setting `access.clusterWide: true` in `values.yaml` and
redeploying widens it, and answers only what its namespace shows. For a bundle, scaffold as
a chart with `--chart` and set the value. The scaffolded `README.md` has a "What it can
read" section.

**Sizes.** `--members` counts specialists, so the crew has that many plus the coordinator:

| `--members` | Specialists | Fitness scenarios |
|---|---|---|
| 1 | `workloads` | 3 |
| 2 | `workloads`, `events` | 4 |
| 3 | `workloads`, `events`, `networking` | 5 |
| 4 | `workloads`, `events`, `networking`, `config` | 6 |
| 5 | the four above (Toolers) plus `reviewer` (Analyst) | 7 |

Each Tooler reads one slice of the namespace: `workloads` (Pods, Deployments, ReplicaSets,
StatefulSets, Jobs), `events` (Warning events, restarts, recent failures), `networking`
(Services, endpoints, Ingresses or HTTPRoutes, NetworkPolicies), and `config` (ConfigMaps,
ServiceAccounts, and the Secrets that pod specs reference). The `reviewer` checks the answer
against the data the Toolers gathered, reads their stored results when a finding holds only a
pointer, and flags unsupported claims.

**Access.** The tool server runs with `--read-only` and a namespaced `Role` that grants only
`get`, `list`, and `watch`. The Role has no Secret access: Kubernetes cannot grant a Secret's
name without its data, so the `config` specialist names Secrets from the references in pod
specs. Set `access.clusterWide: true` in the chart's `values.yaml` to use a `ClusterRole` and
let the crew read every namespace; it stays read-only and still has no Secret access.

**Workspace.** Every tool result is stored as a file in the discussion's
[workspace](../../concepts/workspace/). Each Tooler declares `workspace.access: write` (it
stores what it fetched and reads nothing), the coordinator calls no tool and declares
nothing, and the `reviewer` declares `read`. At `--members 5` the crew has a second MCP
server, `<name>-workspace-mcp` (`kubemootImage: workspaceAccess`), and the reviewer enables
`workspace_head`, `workspace_tail` and `workspace_grep` from it, so it reads a result too
large to post in the discussion by its key. The server reads the workspace from NATS: the
chart value `nats.url` (a bundle's `tools.yaml` holds the literal) defaults to where the
quickstart installs NATS. The crew needs a Kubemoot with the workspace names (a recent release).

**Limits.** The prompts name no namespace: Kubemoot tells each agent the namespace it runs in.
A bundle's `access/rbac.yaml` still names one in its RoleBinding, so a bundle is bound to
the namespace it was scaffolded for until you change that line.

**Example (interactive):**

```bash
kubectl kmoot crew init demo --template kubernetes-reader
# Display name, the name people read (any text): Demo Crew
# How many specialists beside the coordinator (1-5)? 3
# Scaffolded crew "demo" (3 specialist(s) beside the coordinator) in ./demo: ...
```

**Example (scripted):**

```bash
kubectl kmoot crew init demo --template kubernetes-reader \
  --members 3 \
  --no-input \
  --dir /tmp/crews
# Scaffolded crew "demo" (3 specialist(s) beside the coordinator) in /tmp/crews/demo: ...
```

**Example (as a Helm chart):**

```bash
kubectl kmoot crew init demo --template kubernetes-reader --chart --members 2 --no-input
# Scaffolded crew "demo" (2 specialist(s) beside the coordinator) in ./demo:
#   demo/Chart.yaml
#   demo/values.yaml
#   demo/templates/crew.yaml
#   demo/templates/agents.yaml
#   demo/templates/promptmodules.yaml
#   demo/templates/tools.yaml
#   demo/templates/rbac.yaml
#   demo/templates/fitness-scenarios.yaml
#   demo/fitness/fitness.yaml
#   demo/README.md
#   demo-moot.yaml
#
# Next: (kubectl get moot demo >/dev/null 2>&1 || kubectl create -f ./demo-moot.yaml) && kubectl wait --for=jsonpath='{.status.namespace}'=demo moot/demo --timeout=2m && helm upgrade --install demo demo --namespace demo
```

**Example (with a display name):**

```bash
kubectl kmoot crew init homelab-health-guide --template kubernetes-reader --display-name "Homelab Health Guide"
# Scaffolded crew "Homelab Health Guide" (homelab-health-guide) ...
```

---

## kubectl kmoot moot

Manage the [Moots](../moot/) of a cluster. A Moot is cluster scoped, named for its project, and owns one
namespace that the operator creates and deletes with it; the namespace is recorded in the Moot's
`status.namespace`. `kubectl kmoot` finds the Moot of a namespace as the Moot whose `status.namespace` is that
namespace, whatever its name.

```bash
kubectl kmoot moot list
kubectl kmoot moot get NAME
kubectl kmoot moot describe NAME
kubectl kmoot moot create NAME [--namespace-pattern PATTERN] [--dry-run]
kubectl kmoot moot delete NAME [--yes] [--dry-run]
```

### kubectl kmoot moot list

List the Moots whose namespace you may view, through the operator's reports API as you. A Moot with no
namespace yet is not listed. Where that API is not installed, the cluster's own list is read, which takes
the right to list `moots`. Takes `-o wide`, `-o yaml` and `-o json`.

### kubectl kmoot moot get and describe

`get` prints one Moot: its name, the namespace it owns, whether it is ready and the address of its door. `describe`
shows its spec, status, crews and recent events. Both ask the operator as you, so they find only a Moot whose
namespace you may view.

### kubectl kmoot moot create

Create a Moot named `NAME`, a DNS label of at most 63 characters. The operator creates its namespace;
`kubectl kmoot` never does. `--namespace-pattern` names the namespace: it holds lowercase letters, digits and
hyphens and exactly one `*`, which stands for the Moot's name (`moot-*` gives `moot-NAME`). Left out, the
install's default applies, which is `*`: the namespace is named `NAME`. The pattern cannot change afterwards.
The Moot has the secure defaults (identity required, no memory about people, its own bus account and store).
`create` refuses to replace a Moot that exists; change one by applying its manifest with `kubectl kmoot apply`.

### kubectl kmoot moot delete

Delete a Moot. The operator then deletes its crews, everything they and the Moot store (memory,
conversations), and the namespace it created; a namespace the Moot only uses (the default Moot the operator
makes for a namespace that had crews) stays. `kubectl kmoot` lists the crews, says what goes, names the memory
export to run first (`kubectl kmoot memory export CREW -n NAMESPACE --scope moot`), and asks; `--yes` skips the
question and `--dry-run` has the API server check the delete and change nothing.

## kubectl kmoot crew

```
kubectl kmoot crew <subcommand> [flags]
```

Inspect Crew resources.

### kubectl kmoot crew list

```
kubectl kmoot crew list [-n <namespace>] [-A] [-o <format>]
```

List all `Crew` resources. Default table columns: Name, Namespace, Ready, Phase,
Capacity, Coordinator, Agents, Context, Moot, Age. `Moot` is the Moot that owns the crew's namespace, so the
namespace reads as the project. `Capacity` is the status of the crew's
`CapacityAvailable` condition: `True` when a model in the cluster catalog can run
the crew's agents, `False` while none can, and `<none>` on a Kubemoot that does not
report the condition. `Context` is what the crew's context costs: the system prompt plus the tool
definitions each agent sends with every call, in characters (`12.4k chars`), or `-` before any agent
reports. kmoot reads it from the Crew status and never computes it; the per-agent and per-model split is
in `kubectl kmoot crew get` and `kubectl kmoot crew describe` (see [What the context costs](../../concepts/agent-context/#what-the-context-costs)).
`-o wide` adds `CAPACITY-REASON`, the condition's reason.

**Example:**

```bash
kubectl kmoot crew list -A
# NAME   NAMESPACE  READY  PHASE    CAPACITY  COORDINATOR       AGENTS  CONTEXT     MOOT  AGE
# demo   demo       true   Running  True      demo-coordinator  3       12.4k chars demo  2d
```

### kubectl kmoot crew get

```
kubectl kmoot crew get <name> [-n <namespace>] [-o <format>]
```

Show details of a single Crew. With `-o yaml`, prints the full CR including status.
The table view adds a `Capacity` section with the condition's reason and the
scheduler's message when the crew reports one, and the crew's last retention cleanup.

**Example:**

```bash
kubectl kmoot crew get demo
kubectl kmoot crew get demo -o yaml
```

### kubectl kmoot crew wait

```
kubectl kmoot crew wait <name> [-n <namespace>] [--for answer|reconciled] [--timeout <duration>]
```

Wait until a crew can answer a question. By default (`--for answer`) the crew must be
reconciled as declared, in phase `Ready`, and have its `CapacityAvailable` condition
`True`. While no model in the cluster catalog can run the crew's agents, `kubectl kmoot`
prints `waiting for an accelerator` with the scheduler's reason and keeps waiting.
The crew answers once a model is available again; nothing needs to be applied
again. On a Kubemoot that does not report `CapacityAvailable`, the crew can answer
when it is reconciled and `Ready`.

| Flag | Default | Description |
|---|---|---|
| `--for` | `answer` | `answer` waits until the crew can answer. `reconciled` waits only until the crew is reconciled as declared, whether or not a model is available now: use it to check that a change reached the crew |
| `--timeout` | `10m` | Stop waiting after this long. It is a safety net, not the pace of the wait; the error names what the crew was still waiting for |

**Examples:**

```bash
kubectl kmoot crew wait demo -n crew-demo
kubectl kmoot crew wait demo -n crew-demo --for reconciled --timeout 2m
```

### kubectl kmoot crew delete

```
kubectl kmoot crew delete <name> [-n <namespace>] [--yes] [--dry-run] [--ignore-not-found] [--force]
```

Delete the Crew and every Kubemoot object in its namespace that carries the label `kubemoot.ai/crew=<name>` (its
prompt modules, MCP servers, gateways, scheduling policy and agents, which `kubectl kmoot crew init` labels). It lists them,
asks, and deletes; the operator's finalizers and owner references then remove what the crew owns. The namespace is
`-n` when given, otherwise the current namespace if the crew is there, else the namespace named `<name>`.
`kubectl kmoot` manages Kubemoot objects only: a ServiceAccount, Role or ConfigMap the scaffold also labeled stays, and the
command says how to remove them with `kubectl`. It does not delete a Moot or its namespace; `kubectl kmoot moot delete` does.
When the Crew itself is already gone, the command refuses rather than delete what it left behind, and `--force`
deletes the labeled leftovers anyway. `--ignore-not-found` succeeds when the crew is already gone.

---

## kubectl kmoot agent

```
kubectl kmoot agent <subcommand> [flags]
```

Inspect Agent resources.

### kubectl kmoot agent list

```
kubectl kmoot agent list [-n <namespace>] [-A] [-o <format>]
```

List all `Agent` resources. Default table columns: Name, Namespace, Type, Ready,
Phase, Endpoint, Age.

**Example:**

```bash
kubectl kmoot agent list -n kubemoot
# NAME                  NAMESPACE  TYPE        READY  PHASE    ENDPOINT  AGE
# demo-coordinator      kubemoot   coordinator true   Running  ...       2d
# demo-specialist-0     kubemoot   specialist  true   Running  ...       2d
```

### kubectl kmoot agent get

```
kubectl kmoot agent get <name> [-n <namespace>] [-o <format>]
```

Show details of a single Agent, including scheduling status and model assignment.

**Example:**

```bash
kubectl kmoot agent get demo-specialist-0
kubectl kmoot agent get demo-specialist-0 -o yaml
```

### kubectl kmoot agent add

```
kubectl kmoot agent add <name> --crew <dir> [--role ROLE] [--purpose "..."] [--category WORD] [--no-input]
```

Write one more agent into a crew's directory, one at a time, the way `kubectl kmoot crew init` wrote the crew: files only,
nothing in a cluster. It writes an `Agent` and its system prompt, which it builds in ADL from the purpose you give in
plain words, to `agent-<name>.yaml` (`templates/agent-<name>.yaml` in a chart). Apply the crew again with
`kubectl kmoot apply -f` to deploy it, then `kubectl kmoot crew wait`. The coordinator is never added this way: a crew has one.

| Flag | Description |
|---|---|
| `--crew DIR` | The crew's directory, as `kubectl kmoot crew init` wrote it (required) |
| `--role ROLE` | How Kubemoot sees the agent: `tooler`, `analyst` or `researcher` (prompted if unset) |
| `--purpose "..."` | What the agent is for, in plain words (prompted if unset) |
| `--category WORD` | A word of your own that groups agents. Only people read it, in `kubectl kmoot agent list` and `kubectl kmoot crew describe` (optional) |
| `--no-input` | Never prompt; `--purpose` and `--role` are then required |

A tooler calls tools from an MCP server: add an `MCPServer` to the crew and list the tools it may call in the
agent's `enabledTools`.

**Example:**

```bash
kubectl kmoot agent add pod-reader --crew ./demo --role tooler \
  --purpose "Reads the pods of this namespace and says which are unhealthy" --category kubernetes
```

---

## kubectl kmoot prompt

```
kubectl kmoot prompt <subcommand> [flags]
```

Inspect `PromptModule` resources.

### kubectl kmoot prompt list

```
kubectl kmoot prompt list [-n <namespace>] [-A] [-o <format>]
```

List all PromptModules. Default table columns: Name, Namespace, Order, Age.

**Example:**

```bash
kubectl kmoot prompt list -n kubemoot
```

### kubectl kmoot prompt get

```
kubectl kmoot prompt get <name> [-n <namespace>] [-o <format>]
```

Show a PromptModule. Use `-o yaml` to read the full ADL content of the module.

**Example:**

```bash
kubectl kmoot prompt get demo-coordinator-prompt -o yaml
```

---

## kubectl kmoot model

```
kubectl kmoot model <subcommand> [flags]
```

Read the cluster's model catalog and its model servers. Crews ship no models; they select
from the catalog by label. See [the model catalog](../models/#the-model-catalog).

### kubectl kmoot model list

```
kubectl kmoot model list [-n <namespace>] [-o <format>]
```

List the cluster's model catalog, one row per model per model server, as each ModelServer
reports it in `status.models`. It reads the model servers in every namespace, or only the
namespace `-n` names; `-o yaml|json|kyaml` prints the entries as a list.

| Column | Description |
|---|---|
| `MODEL` | The model name on the server: the Ollama tag or the vLLM served name |
| `SERVER` | The ModelServer that offers it |
| `SIZE` | `small`, `medium`, `large`, or `unknown` until the parameter count is known |
| `ABILITIES` | `tool-calling`, `reasoning`, `vision` |
| `CONTEXT` | The context window in tokens |
| `PRESENT` | `no` for a model the cluster owner asked for that the server does not have yet |

When no model in the catalog can call tools, it warns: a crew that requires one, as every
crew `kubectl kmoot crew init` scaffolds does, applies Ready and runs, degraded and without tools, on the best model the catalog
has until a model server offers one.

**Example:**

```bash
kubectl kmoot model list
# MODEL      SERVER      SIZE     ABILITIES               CONTEXT   PRESENT
# qwen3:14b  vllm-gpu    medium   tool-calling            40960     yes
# qwen3:8b   ollama-gpu  small    reasoning,tool-calling  40960     yes
```

### kubectl kmoot model add

```
kubectl kmoot model add <model> --model-server <name> [--parameters <count>] [--capabilities <list>] [--dry-run]
```

Add a model to the cluster's model catalog: the cluster owner's command. It writes a
`Model` into the namespace of the model server `--model-server` names. `<model>` is the name
requests use: the Ollama tag (`qwen3:14b`) or the vLLM served name. On an Ollama model server
the operator downloads the model. A vLLM model server serves what it was started with; add
its models to say what they are.

The Model is named after the model server and the model, such as `ollama-gpu-qwen3-14b-<hash>`,
with a short hash added when the model name holds characters a Kubernetes name cannot. Adding
the same model again updates it. Without `-n`, the model server must be in exactly one
namespace. `kubectl kmoot model list` shows the entry once the operator has merged it.

| Flag | Description |
|---|---|
| `--model-server NAME` | The model server that offers the model (required) |
| `--parameters COUNT` | The total parameter count, such as `14B` or `0.5B`, which sets the size class: small under 12B, medium from 12B to under 30B, large from 30B. A vLLM model server cannot report it |
| `--capabilities LIST` | Abilities the model server cannot report: `tool-calling`, `reasoning`, `vision`. They replace what it reports |
| `--dry-run` | Submit a server-side dry run without persisting |

**Examples:**

```bash
kubectl kmoot model add qwen3:14b --model-server ollama-gpu
kubectl kmoot model add qwen3-14b --model-server vllm-gpu --parameters 14B --capabilities tool-calling,reasoning
kubectl kmoot model add qwen3:8b --model-server ollama-gpu --dry-run
```

### kubectl kmoot model server list

```
kubectl kmoot model server list [-n <namespace> | -A] [-o <format>]
```

List the `ModelServer` resources: `NAME`, `TYPE`, `ENDPOINT`, `READY`, `CALIBRATION` (the
calibration phase), and `AGE`.

### kubectl kmoot model server get

```
kubectl kmoot model server get <name> [-o <format>]
```

Show one model server and what calibration measured, one row per model.

**Example:**

```bash
kubectl kmoot model server get ollama-gpu
# Calibration: Calibrated, measured 2 of 2 models, engine <version>, completed <time>
#
# MODEL      FITS  LOAD   GENERATE   PROMPT       PARALLEL       MEMORY    REASON
# qwen3:14b  yes   2.5s   86 tok/s   6313 tok/s   2 x 162 tok/s  13839 MiB
# qwen3:8b   yes   3.1s   152 tok/s  11748 tok/s  2 x 241 tok/s  9475 MiB
```

### kubectl kmoot model footprint

```
kubectl kmoot model footprint [-n <namespace> | -A] [-o <format>]
```

List the `Model` objects and their state on their model servers: `NAME`, `SERVER`, `MODEL`,
`STATE`, `SIZE`, and `AGE`.

**Example:**

```bash
kubectl kmoot model footprint -A
```

---

## kubectl kmoot mcp

```
kubectl kmoot mcp report list [-n <namespace>] [-A] [-o <format>]
kubectl kmoot mcp report get <report> [-n <namespace>] [-o <format>]
kubectl kmoot mcp report pin <report> --verdict use|caution|avoid [--notes TEXT] [--author NAME] [--dry-run]
kubectl kmoot mcp report unpin <report> [--dry-run]
```

Read and curate what Kubemoot learned about MCP servers. An `MCPServerReport` holds the
verdict the MCP gateway computed from its trials: `use`, `caution`, or `avoid`. `report`
also answers to `reports`, and `list` to `ls`.

### kubectl kmoot mcp report list and get

`list` shows the reports with the columns Name, Verdict (the computed verdict),
Pinned (the verdict an administrator pinned, if any), and Age. `get` shows one report.
`-o` takes `yaml`, `json`, `kyaml`, or `wide` for more table columns; `-A` lists across
namespaces.

### kubectl kmoot mcp report pin

Pin an administrator verdict on a report. The controller keeps a pinned verdict
whatever the trials find. `--notes` records why, and `--author` who pinned it (default:
the user of your kubeconfig context). The command sets `spec.adminVerdict`,
`spec.adminNotes` and `spec.adminAuthor` with your own credentials, so it needs `patch`
on `mcpserverreports` in the report's namespace. With `--dry-run` the API server checks
the change and your access and stores nothing.

### kubectl kmoot mcp report unpin

Remove the pinned verdict, notes and author, so the controller computes the verdict from
the trials again. It needs the same `patch` access and accepts `--dry-run`.

**Examples:**

```bash
kubectl kmoot mcp report list -n kubemoot
kubectl kmoot mcp report pin kubernetes-mcp-server --verdict avoid --notes "crashes under load" -n kubemoot
kubectl kmoot mcp report unpin kubernetes-mcp-server -n kubemoot
```

---

## kubectl kmoot apply

```
kubectl kmoot apply -f <file|dir|-> [flags]
```

Apply Kubemoot CRD manifests using server-side apply. Accepts a file, a directory,
or `-` for stdin. Accepts only kubemoot.ai resources (Crew, Agent, PromptModule,
Model, ModelServer, MCPServer, MCPGateway, RAGSource, KubemootConfig,
CrewSchedulingPolicy, CrewFitnessSuite). Explicitly refuses non-kubemoot.ai kinds
and directs you to `kubectl apply` for those.

| Flag | Description |
|---|---|
| `-f` | File, directory, or `-` to read from stdin (required) |
| `--dry-run` | Validate and print what would be applied without writing to the cluster |
| `--force` | Force apply even if field manager conflicts exist |

**Examples:**

```bash
kubectl kmoot apply -f demo/
kubectl kmoot apply -f demo/ --dry-run
kubectl kmoot apply -f - < crew.yaml
```

---

## kubectl kmoot delete

```
kubectl kmoot delete <kind> <name> [-n <namespace>] [--yes] [--dry-run]
kubectl kmoot delete -f <file|dir> [--yes] [--dry-run]
```

Delete a Kubemoot CRD resource. Accepts only kubemoot.ai kinds. The operator's
finalizers handle cascading cleanup; `kubectl kmoot delete` does not implement its own
lifecycle logic.

`kubectl kmoot delete` names what it will delete and asks before it does:

```
Delete crew/demo in namespace kubemoot? [y/N]
```

Only `y` or `yes` (any case) proceeds; anything else, including an empty answer or a closed
stdin, cancels. The question goes to stderr.

| Flag | Short | Description |
|------|-------|-------------|
| `--yes` | `-y` | Do not ask for confirmation. Scripts pass this |
| `--dry-run` | | The API server checks the delete and your access, and nothing is deleted |

**Examples:**

```bash
kubectl kmoot delete crew demo -n kubemoot            # asks first
kubectl kmoot delete crew demo -n kubemoot --yes      # no question
kubectl kmoot delete crew demo -n kubemoot --dry-run  # checks only
kubectl kmoot delete model qwen3:14b
kubectl kmoot delete -f demo/
```

---

## kubectl kmoot completion

```
kubectl kmoot completion <shell>
```

Generate shell completion scripts. Supported shells: `bash`, `zsh`, `fish`,
`powershell`.

Completing a conversation ID (`kubectl kmoot conversation watch <crew> <Tab>`) lists the crew's
recent conversations, so each press opens a short port-forward to the crew's gateway. It is
a little slower than completing a name kmoot reads from the Kubernetes API, and it needs the
same permissions as `kubectl kmoot conversation`.

**Examples:**

```bash
# bash - add to ~/.bashrc
source <(kubectl kmoot completion bash)

# zsh - add to ~/.zshrc
source <(kubectl kmoot completion zsh)

# fish
kubectl kmoot completion fish > ~/.config/fish/completions/kmoot.fish

# PowerShell - add to $PROFILE
kubectl kmoot completion powershell | Out-String | Invoke-Expression
```

See the [kmoot User Guide](../../user-guides/kmoot/#shell-completion) for
full setup instructions per shell.

---

## kubectl kmoot conversation

Alias: `conv`

```
kubectl kmoot conversation ask <crew> "<message>" [-n <namespace>] [-o full|plain|json|quiet] [-q] [--conversation-id <id>]
kubectl kmoot conversation watch <crew> <conversation-id> [-n <namespace>] [-o full|plain|json|quiet] [-q]
kubectl kmoot conversation list <crew> [-n <namespace>] [-o yaml|json|kyaml] [--all --reason <text>]
kubectl kmoot conversation replay <crew> <conversation-id> [-n <namespace>] [-o full|plain|json|quiet] [-q]
kubectl kmoot conversation placements <crew> <conversation-id> [-n <namespace>] [-o table|yaml|json|kyaml] [--timeout <duration>]
kubectl kmoot conversation workspace <crew> <key> [-n <namespace>] [-f <file>]
kubectl kmoot conversation get <crew> <conversation-id> [-n <namespace>] [-o table|yaml|json|kyaml]
kubectl kmoot conversation stop|pause|resume <crew> <conversation-id> [-n <namespace>] [--reason <text>]
kubectl kmoot conversation delete <crew> <conversation-id> [-n <namespace>] [--force] [-y] [--reason <text>]
kubectl kmoot conversation export <crew> <conversation-id>... [-n <namespace>] [--output-file <file>] [--report [--json]]
```

Start a conversation turn with a crew and stream the moot's deliberation in real
time. `kubectl kmoot conversation` reaches the discussion gateway that serves the crew by opening a
port-forward to a ready pod behind its Service, through the kubelet as
`kubectl port-forward` does, using your kubeconfig credentials. A namespace with a
[Moot](../moot/) has one door for every crew in it: kmoot reads the Moot's `status.doorAddress`,
forwards to that Service (`moot-door`) and names the crew in each call. Every namespace with a crew
has a Moot, which the operator creates when none is declared, so there is no other door. `kubectl kmoot` finds it as the
Moot whose `status.namespace` is the namespace. A Moot
that cannot be read is an error, and one that does not exist yet is "being created". You do not run a
port-forward yourself, and the connection works under a default-deny network policy
with no cluster-specific policy.

Permissions, in the namespace of the Service: `get` on `moots.kubemoot.ai` (to find the door),
`get` on `services`, `list` on `pods`, and `create` on `pods/portforward`. A missing permission is reported with the verb and
resource that were refused.

### Who kmoot is at the gateway

Your kubeconfig's bearer token goes with every request to the gateway, so a Moot that sets
`spec.door.access` knows who is asking and keeps each conversation for the
caller that started it. A Moot that sets nothing (the one the operator makes by default) requires this token and refuses a call without one; a Moot that sets `allowAnonymous: true` also accepts a call with none. A crew may narrow who may ask it (`spec.discussion.restrictTo`) and never widen it. A kubeconfig that signs in with a client certificate (a kind cluster's) has no bearer token, so name a ServiceAccount with `--token-service-account`, or let the Moot allow anonymous callers.
`kubectl kmoot` never prints it. See [Who is asking](../../concepts/who-is-asking/).

A kubeconfig that signs in with a client certificate has no bearer token. These flags
apply to every `kubectl kmoot conversation` command:

| Flag | Default | Description |
|---|---|---|
| `--token-service-account NAMESPACE/NAME` | | A ServiceAccount to mint a ten-minute token for. It wins over the kubeconfig's token. You need `create` on `serviceaccounts/token`; the Kubernetes audit log records who asked |
| `--token-audience AUDIENCE` | | Audience of the minted token (repeatable, or comma-separated). Use it when the Moot declares `spec.door.access.tokenAudiences`. A kubeconfig token cannot carry an audience |
| `--reason TEXT` | | Why you read or act on another caller's conversation, sent as the `Kubemoot-Access-Reason` header and audited by the gateway; 1 to 200 characters |

```bash
kubectl kmoot conversation ask homelab-pilot "Describe the proxmox nodes." -n crew-homelab-pilot \
  --token-service-account crew-homelab-pilot/asker --token-audience homelab-pilot
```

The account also needs `get` on the Crew. A refused request prints the permission or
setting to check.

#### Signing in with a certificate

A client-certificate kubeconfig has no Kubernetes token, so ask a Moot's door with a
ServiceAccount token. The flags above explain the token, `create` on `serviceaccounts/token` and `--token-audience`:

```bash
kubectl kmoot conversation ask <crew> "..." -n <namespace> --token-service-account <namespace>/<serviceaccount>
```

### kubectl kmoot conversation ask

```
kubectl kmoot conversation ask <crew> "<message>" [-n <namespace>] [-o full|plain|json|quiet] [-q] [--conversation-id <id>]
```

Starts a turn and streams the discussion until the crew answers, then exits 0.

| Flag | Default | Description |
|---|---|---|
| `-n` | context namespace | Namespace of the crew |
| `-o`, `--output` | `full` | `full`, `plain`, `json`, or `quiet` (see [Output modes](#output-modes)) |
| `-q`, `--quiet` | | The same as `-o quiet`: print only the answer. `-q` with a different `-o` is an error |
| `--conversation-id` | | Continue an existing conversation: its ID or a unique prefix of it |
| `--idle-timeout` | `5m` | Stop waiting when the crew shows no activity for this long; `0` waits while the stream is open |
| `--timeout` | `0` | Overall cap on the wait, for scripts; `0` means no cap |

`ask` sends this machine's IANA time zone and local date and time with each question (`timeZone` and `localDateTime` in the request to the crew's discussion gateway), so the crew's tools resolve "today", "recent", and "upcoming" to your date even when the cluster runs in another time zone. `kubectl kmoot` reads the zone from `TZ`, then `/etc/localtime`, then `/etc/timezone`. When none names a known zone it sends the local date and time alone, and a crew without either falls back to its configured default zone.

**Example:**

```bash
kubectl kmoot conversation ask homelab-pilot "Describe the proxmox nodes." -n crew-homelab-pilot -o plain
```

```
conversation 6733c361-aa0c-4bde-85c6-e143af23b251
[   2.0s] thread t-42
[   3.0s] subcommittee: pilot-metrics, pilot-proxmox, pilot-storage; brief: List each Proxmox node with its role...
[   8.0s] pilot-gpu              stood aside (qwen3:8b, 419 tokens): not in the subcommittee
[  10.0s] pilot-proxmox          agree (evaluation 10.4s, qwen3:14b, 5,850 tokens): The cluster has three Proxmox nodes, all online.
[  11.0s] pilot-metrics          agree (evaluation 12.0s, qwen3:14b, 8,230 tokens): attached artifact (8.3 KB); fetch command below
[  14.0s] done

ANSWER:
## Proxmox nodes
...

**How this answer was made**

- Total time (as received by kmoot): 14.0s; first signal after 8.0s
- Crew time (thread start to answer, as the crew published): 31.0s
- Subcommittee: 3 convened (pilot-metrics (node metrics), pilot-proxmox (proxmox inventory), pilot-storage)
- Agents: 4 took part (pilot-proxmox, pilot-metrics, pilot-gpu, pilot-storage); 1 stood aside (pilot-gpu)
- Signals: 2 agree (the agent agrees with the answer), 1 failure (the agent could not finish), 1 stand_aside (the agent had nothing to add)
- Tokens: 15,740 in, 2,059 out
- Models: qwen3:14b, qwen3:8b
- Tool errors: pilot-storage: zfs_pool_status failed 3 times: connection refused
- Workspace object from pilot-metrics (8.3 KB): `kubectl kmoot conversation workspace homelab-pilot crew-homelab-pilot/homelab-pilot/t-42/pilot-metrics/agree-1b2c -n crew-homelab-pilot`

Next: kubectl kmoot conversation ask homelab-pilot "<next question>" -n crew-homelab-pilot --conversation-id 6733c361-aa0c-4bde-85c6-e143af23b251
```

Continue the conversation with a short ID prefix:

```bash
kubectl kmoot conversation ask homelab-pilot "and their memory?" -n crew-homelab-pilot --conversation-id 6733c
```

### Output modes

| Mode | What it shows |
|---|---|
| `full` (default) | A live view: one row per agent with a spinner while it works, its step, the accelerator and model it runs on, its step durations and tokens, and the subcommittee under the header. Each row settles to a colored signal. The answer is rendered as markdown. |
| `plain` | One line per event with the time since the turn began, no color or animation, for logs, CI, and screen readers. The answer is raw markdown. |
| `json` | Newline-delimited JSON: a `conversation` line, one line per gateway event (with `elapsedMs` and any step duration added), and a final `result` line with `answer`, `summary`, and `next`. Every line carries `schemaVersion` (1). |
| `quiet` | Only the answer. `-q` is the same. |

`full` falls back to `plain` when stdout is not a terminal, `NO_COLOR` is set, or
`TERM=dumb`.

Every mode except `quiet` ends with a summary right after the answer's own notes,
then the follow-up command. The summary has the total time and the time to the
first signal (as kmoot received them), the crew's own time from the thread's start
to the answer, the subcommittee the coordinator convened with each agent's reason
when given, the agents that took part and stood aside, signals by kind, tokens in
and out, accelerators, models, agents that waited for accelerator capacity, tool errors,
and the command that fetches each attached artifact. Step durations come from the
timestamps the crew published (`summary.timeSource` is `published`); with a
discussion gateway that does not send timestamps they are measured on receipt
(`received`), and the fields that gateway does not send (tokens, models, the
subcommittee, tool errors) are left out rather than estimated. Retries are not
published by the crew, so the summary does not show them. The stream's events and
fields are described in
[Conversations, Turns, and Threads](../../concepts/conversations-turns-and-threads/#timestamps-and-signal-detail).

### How long kmoot waits

kmoot waits as long as the crew is working. While anyone on the crew is busy, the
gateway sends an `activity` event every 15 seconds: `plain` prints it as a `busy:`
line, `json` as a line of type `activity`, and `full` names who is busy in the
header. The only default clock is `--idle-timeout` (default `5m`), which runs only
while the crew shows no activity and starts again with every event from the crew.
`--timeout` (default `0`, no cap) is an overall limit for scripts. When either one
stops the wait, kmoot prints the conversation and thread IDs and the command that
reattaches, because the crew may still answer:

```
Error: the crew showed no activity for 5m0s; the discussion may still finish.
Conversation 6733c361-aa0c-4bde-85c6-e143af23b251, thread 8f0c2a1e
Reattach: kubectl kmoot conversation watch homelab-pilot 6733c361-aa0c-4bde-85c6-e143af23b251 -n crew-homelab-pilot
```

### kubectl kmoot conversation watch

```
kubectl kmoot conversation watch <crew> <conversation-id> [-n <namespace>] [-o full|plain|json|quiet] [-q]
```

Follow the discussion of a conversation's current turn until the crew answers, for
example one started by the dashboard, a CI job, or another terminal. The
conversation ID may be a unique prefix. The output modes and the wait flags
(`--idle-timeout`, `--timeout`) are the same as for `ask`.

```bash
kubectl kmoot conversation watch homelab-pilot 6733c -n crew-homelab-pilot
```

### kubectl kmoot conversation list

```
kubectl kmoot conversation list <crew> [-n <namespace>] [-o yaml|json|kyaml] [--all --reason <text>]
```

List the crew's recent conversations, newest first, with each one's first question.
The gateway reads them from the discussion stream, which keeps about a day. Any unique
prefix of a listed ID works wherever `kubectl kmoot` takes a conversation ID. Alias: `ls`.

On a crew that verifies who is asking you see the conversations you started. `--all`
lists every caller's conversations and adds each owner's id to the table. It needs the
`list` permission on `crews/conversations` (the `kubemoot-conversation-reader`
ClusterRole) and a `--reason`, which the gateway audits; `--all` without `--reason` is
refused before anything is sent.

```bash
kubectl kmoot conversation list homelab-pilot -n crew-homelab-pilot
# CONVERSATION ID                        LAST TURN              TURNS   FIRST QUESTION
# 6733c361-aa0c-4bde-85c6-e143af23b251   2026-10-15T09:12:40Z   2       Describe the proxmox nodes.
```

### kubectl kmoot conversation replay

```
kubectl kmoot conversation replay <crew> <conversation-id> [-n <namespace>] [-o full|plain|json|quiet] [-q]
                          [--idle-timeout <duration>] [--timeout <duration>]
```

Ask a past conversation's first question again, in a new conversation. `replay` reads
the question from the crew's gateway and streams the new discussion as
`kubectl kmoot conversation ask` does, with the same output modes, wait flags and reattach
behavior. The original conversation is left as it is, and the new one is not marked as
a replay. Use it to see whether a crew answers the same question the same way after a
change. The conversation ID may be a unique prefix. The gateway keeps about a day of
conversations, so an older one cannot be replayed.

```bash
kubectl kmoot conversation replay homelab-pilot 6733c361 -n crew-homelab-pilot
kubectl kmoot conv replay homelab-pilot 6733c -o plain
```

### kubectl kmoot conversation placements

```
kubectl kmoot conversation placements <crew> <conversation-id> [-n <namespace>] [-o table|yaml|json|kyaml] [--timeout <duration>]
```

Show where the scheduler placed each model call of the conversation's latest turn and
why. It reads the receipt that the crew's coordinator puts on the turn's closing
message (see [Reading a placement decision](../../architecture/scheduler/#reading-a-placement-decision)),
so the discussion gateway must forward the receipt on its closing event. A turn that has
closed replays from the discussion stream; for a turn still running the command waits
until it closes, up to `--timeout` (default 2 minutes). The conversation ID may be a
unique prefix.

The table has one row per call: the agent, the phase, the model and accelerator it
ran on as `model@server`, the policy that placed it (`learned`, `algorithm` or
`shadow`), the predicted and the measured time, and the error, measured minus
predicted, so positive means the call took longer than predicted. Below it, each call
gives the reason for its placement and the other servers the scheduler weighed, with
their predicted times. The last line counts the calls per policy and gives the mean
absolute error over the calls that have a prediction.

```bash
kubectl kmoot conversation placements homelab-pilot 6733c -n crew-homelab-pilot
# #   AGENT                   PHASE        PLACEMENT                     POLICY      PREDICTED   ACTUAL   ERROR
# 1   coordinator             advisory     qwen3:14b@ollama-gpu          learned     2.9s        3.4s     +500ms (15%)
# 2   kubernetes-specialist   evaluation   qwen3:14b@ollama-gpu (cold)   algorithm   11.4s       13.8s    +2.4s (17%)
```

`-o json`, `-o yaml` and `-o kyaml` print `conversationId`, `crew`, `calls` (the calls
exactly as the receipt carried them) and `summary`. A receipt without placement calls
prints one line saying so, and `calls` is an empty list in the structured formats.

### Short conversation IDs and completion

Wherever kmoot takes a conversation ID, a unique prefix works, as with git hashes.
An ambiguous prefix fails and lists the matching conversations with their first
questions; a prefix that matches no recent conversation says so. A full ID is used
as given. Shell completion of `--conversation-id` and of `watch`'s conversation
argument offers the crew's recent conversations, each with its first question as
the description. A discussion gateway that cannot list conversations needs the full
ID, and kmoot says so.

### kubectl kmoot conversation workspace

```
kubectl kmoot conversation workspace <crew> <key> [-n <namespace>] [-f <file>]
```

Write an object from the discussion's [workspace](../../concepts/workspace/) (a stored
tool result, or a contribution too large for the stream) to stdout, or to a file with
`-f`. The conversation output prints this command for each stored object. The
coordinator deletes a thread's workspace objects soon after the thread closes; after that
kmoot reports the object as not found. `kubectl kmoot conversation artifact` is the old name of
the command: it still works for one release, prints a warning on stderr, and is then
removed. kmoot asks the gateway's `/workspace` route and falls back to the old `/artifact`
route on a gateway that does not have it. In `-o json`, objects are under `workspace` and
`workspaces`; the old `artifact` and `artifacts` keys carry the same content for one release.

### kubectl kmoot conversation stop, pause, and resume

```
kubectl kmoot conversation stop <crew> <conversation-id> [-n <namespace>] [--reason <text>]
kubectl kmoot conversation pause <crew> <conversation-id> [-n <namespace>] [--reason <text>]
kubectl kmoot conversation resume <crew> <conversation-id> [-n <namespace>] [--reason <text>]
```

Control the discussion that is running in a conversation. `stop` abandons the turn, or
removes a question that still waits in the crew's queue; `pause` holds a turn, and `resume`
continues a paused one. The request goes to the crew's discussion gateway ([the endpoints](../../concepts/conversations-turns-and-threads/#stopping-pausing-resuming-and-deleting-a-conversation)).
`stop` prints what happened, in the gateway's words, and its exit code follows:

| Outcome | Output starts with | Exit |
|---|---|---|
| `stopped` | `stopped conversation ...` | 0 |
| `cancelled` (a queued question, removed before the crew saw it) | `cancelled the queued question of conversation ...` | 0 |
| `nothing_to_stop` (every turn had already finished) | `nothing to stop in conversation ...` | 0 |
| `unconfirmed` (the crew did not confirm in time; the work may still run) | `asked conversation ... to stop; not confirmed` | 1 |
| the crew has just taken the question (HTTP 409) | an error: no turn to stop yet, stop again in a moment | 1 |

```bash
kubectl kmoot conversation stop homelab-pilot 6733c361 -n crew-homelab-pilot
# stopped conversation 6733c361-aa0c-4bde-85c6-e143af23b251 of crew homelab-pilot (t-42)
# Stopped. The crew abandoned the turn and its text says it was stopped; what the crew had gathered stays in the trace.
```

A question that is still queued has no thread yet, so a prefix cannot find it: give its full
conversation ID.

The conversation's owner may do this. So may an operator who holds `update` on
`crews/conversations` (the ClusterRole `kubemoot-conversation-controller`) and gives a
`--reason`; the gateway audits it. See [Who is asking](../../concepts/who-is-asking/).

### kubectl kmoot conversation get

```
kubectl kmoot conversation get <crew> <conversation-id> [-n <namespace>] [-o table|yaml|json|kyaml]
```

Shows where a conversation stands, read from the gateway's `/state` route: the conversation
is `running`, `paused`, `queued`, `stopped` or `finished`, and so is each turn. A question that
waits in the crew's queue shows its place (`queued (position 2)`: 1 is the next to be taken);
a turn with a stop sent and not yet closed shows `(stop requested)`. It answers for a
conversation another client started and for a question no agent has seen. A gateway older than
the state read answers with an error that says so.

### A turn the person stopped

A turn whose synthesis and `done` events carry `outcome: stopped` is not an answer.
`ask`, `watch` and `replay` show it as `stopped by you` and, in the closing text, `STOPPED`;
`-o quiet` prints nothing; `-o json` ends with a result line that has `"outcome": "stopped"`, an
empty `answer` and a `message`. The command exits 1, because the crew gave no answer. While a
question waits in the crew's queue, `ask` and `watch` print its place (`queued, 2 questions
ahead`) on stderr, and the live view shows it in its header.

### kubectl kmoot conversation delete

```
kubectl kmoot conversation delete <crew> <conversation-id> [-n <namespace>] [--force] [-y] [--reason <text>]
```

Erase a conversation from every store that holds it, and print what was removed per store:

```bash
kubectl kmoot conversation delete homelab-pilot 6733c361 -n crew-homelab-pilot
# Erase conversation 6733c361-aa0c-4bde-85c6-e143af23b251 of crew homelab-pilot from every store? This cannot be undone. [y/N]: y
# erased conversation 6733c361-aa0c-4bde-85c6-e143af23b251 (1 thread(s))
#   history                1
#   owner record           1
#   discussion messages    14
#   coordinator events     9
#   workspace objects      2
#   scheduled follow-ups   0
#   memory facts           3
# not removed: logs and backups
```

| Flag | Default | Description |
|---|---|---|
| `--force` | | Delete a conversation whose discussion is still running: stop it, then erase. Without it a running conversation is refused, and the error names `kubectl kmoot conversation stop` |
| `-y`, `--yes` | | Do not ask for confirmation |

kmoot asks before it deletes unless you pass `--yes`, and the question goes to stderr.
The gateway has no dry run, so `delete` has none; `kubectl kmoot conversation export --report`
shows what a conversation holds. If a store could not be cleared, kmoot prints what was
removed and which stores failed, and exits non-zero; repeat the delete to remove what is
left. Who may delete is the same as for the controls above, with `delete` on
`crews/conversations` for an operator. What each store holds is listed in
[Answering an erasure request](../../operating/data-ownership/#answering-an-erasure-request).

### kubectl kmoot conversation export

```
kubectl kmoot conversation export <crew> <conversation-id>... [-n <namespace>] [--output-file <file>] [--report [--json]] [--time-zone <zone>]
```

Download everything Kubemoot still holds about one or more conversations as a zip: the
turns as Markdown and JSON, the discussion messages of each turn (screened), the receipts
and workspace files still stored, the crew memory
learned in the conversation (screened), and a manifest. The operator builds the zip on
request and keeps no copy; see
[Taking a conversation away](../../operating/data-ownership/#taking-a-conversation-away).

```bash
kubectl kmoot conversation export homelab-pilot 6733c361 -n crew-homelab-pilot
kubectl kmoot conversation export homelab-pilot 6733c361 9f1e22a0 --output-file review.zip
kubectl kmoot conversation export homelab-pilot 6733c361 9f1e22a0 --report
```

| Flag | Default | Description |
|---|---|---|
| `--output-file` | `./<crew>-conversation-<id>.zip` (`./<crew>-conversations.zip` for several) | File to write. The file is written whole or not at all, and an existing file is never overwritten |
| `--report` | | Print what the export would include and leave out, and write no zip |
| `--json` | | With `--report`, print the manifest as JSON. It is an error without `--report`, because the zip carries its own `manifest.json` |
| `--time-zone` | this machine's | IANA time zone the times in the export are written in |
| `--operator-namespace` | `kubemoot` | Namespace of the operator's report Service |
| `--operator-service` | `kubemoot-operator-report` | Name of the operator's report Service |

One ID gives that conversation's zip. Several IDs (at most 50) give a zip of zips with a
manifest that says which conversations are included and which are refused (you may not
read them), expired (Kubemoot no longer holds them) or failed (a store could not be read);
kmoot prints each of those after the download, then `wrote N conversation(s) of
<namespace>/<crew> to <file>`.

Unlike the other conversation commands, `export` talks to the operator, not to the crew.
When the operator serves its [aggregated report API](../../operating/dashboard/#the-aggregated-report-api)
(`reportsAPI.enabled`), kmoot calls it through the API server with your own kubeconfig,
whatever it signs in with (a client certificate, OIDC or a token), and the API server
vouches for you; no port-forward and no token minting. kmoot finds it by asking the API
server for `reports.kubemoot.ai/v1alpha1`. When it is not installed, when you name the
Service with `--operator-namespace` or `--operator-service`, or when you pass
`--token-service-account`, kmoot port-forwards to the operator's report Service with
your kubeconfig token, as the dashboard does. You need
`get` on the Crew, and the operator checks it; reaching the Service takes `get` on
`services`, `list` on `pods` and `create` on `pods/portforward` in the operator's
namespace. Another caller's conversation takes `get` on `crews/conversations` (the
ClusterRole `kubemoot-conversation-reader`) and a `--reason`.

### Still planned in kubectl kmoot conversation

`kubectl kmoot conversation get`, to read a past turn's answer, is planned but not yet
shipped. To browse conversation history, use the
[Kubemoot dashboard](../../operating/dashboard/).

---

## kubectl kmoot fitness

Alias: `fit`

```
kubectl kmoot fitness list [-n <namespace>] [-A]
kubectl kmoot fitness get <suite> [-n <namespace>]
kubectl kmoot fitness scenarios <suite> [-n <namespace>]
kubectl kmoot fitness run <suite> [-n <namespace>] [--scenario <name>] [--timeout <duration>]
kubectl kmoot fitness run --tier <smoke|standard|full> --crew <crew> [--name <suite>] [--iterations <n>] [--dry-run]
kubectl kmoot fitness download <suite> [-n <namespace>] [--output-file FILE]
kubectl kmoot fitness pause <suite> [-n <namespace>] [--dry-run]
kubectl kmoot fitness resume <suite> [-n <namespace>] [--dry-run]
kubectl kmoot fitness stop <suite> [-n <namespace>] [--dry-run] [-y]
```

Inspect and run `CrewFitnessSuite` resources. `kubectl kmoot fitness run` polls to
`phase=Completed`, which the operator sets when every iteration has run. Phase
reflects execution, not test outcome: a suite whose iterations failed their
assertions still reaches `Completed`. The deferred judge pass runs after that;
`status.judge` reports its progress and scores, and `kubectl kmoot fitness get` shows them.

### kubectl kmoot fitness list

```
kubectl kmoot fitness list [-n <namespace>] [-A]
```

List all fitness suites. Default table columns: Name, Namespace, Phase, Done,
Total, Passed, Failed, Judge (the judge phase), Quality (the mean judge score,
0 to 100), Age.

**Example:**

```bash
kubectl kmoot fitness list -A
# NAMESPACE   NAME           PHASE      DONE  TOTAL  PASSED  FAILED  JUDGE     QUALITY  AGE
# kubemoot    demo-starter   Completed  10    10     9       1       Complete  82       3h
# kubemoot    nightly        Running    4     20     4       <none>  Pending   <none>   12m
```

### kubectl kmoot fitness get

```
kubectl kmoot fitness get <suite> [-n <namespace>] [-o <format>]
```

Show a suite's results, read from its status through the Kubernetes API: the
summary row, the judge state, and one row per scenario with its iteration
outcomes, mean duration, judge score, and the judge's reason (one line, up to
200 characters). Use `-o yaml` for the full object. See
[Results in status](../crewfitnesssuite/#results-in-status) for the fields.

**Example:**

```bash
kubectl kmoot fitness get demo-starter
# NAME           PHASE      DONE  TOTAL  PASSED  FAILED  JUDGE     QUALITY  AGE
# demo-starter   Completed  10    10     9       1       Complete  82       3h
#
# Judge: Complete, 2 of 2 scenarios judged, mean 82, completed 2026-10-02T14:31:07Z
#
# SCENARIO      ITERATIONS  PASSED  FAILED  ERRORED  MEAN DURATION  SCORE  REASON
# smoke-hello   5           5       0       0        42s            90     Names both nodes and their roles.
# gotcha-dns    5           4       1       0        1m3s           74     Correct resolver; omits the search domain.

kubectl kmoot fitness get demo-starter -o yaml
```

### kubectl kmoot fitness scenarios

```
kubectl kmoot fitness scenarios <suite> [-n <namespace>]
```

List the scenarios (testRefs) defined in a suite, showing each scenario name and
its current result if the suite has run.

**Example:**

```bash
kubectl kmoot fitness scenarios demo-starter
# SCENARIO          RESULT
# smoke-hello       passed
# concept-routing   passed
# gotcha-dns        failed
```

### kubectl kmoot fitness run

```
kubectl kmoot fitness run <suite> [-n <namespace>] [--scenario <name>] [--timeout <duration>]
kubectl kmoot fitness run --tier <smoke|standard|full> --crew <crew> [--name <suite>] [--iterations <n>] [--dry-run]
```

Run a suite and wait for completion. Polls progress and prints it as the run
proceeds. It returns once the iterations have finished (or the suite is
cancelled) and exits 0 whatever their outcome, which `kubectl kmoot fitness get` shows; it
exits non-zero on a timeout or an API error. When the judge has
not finished scoring the run by then, it says so, and `kubectl kmoot fitness get` shows the
judge's progress and scores.

Until the judge pass finishes, `kubectl kmoot fitness download` serves a provisional
workbook whose quality scores are 0; once judging completes, the operator rewrites
the workbook with the final scores. An iteration Job that fails is retried twice
before the iteration is recorded as failed.

To run a single scenario in isolation, pass `--scenario`. This creates a single
`CrewFitness` for that scenario rather than running the full suite.

| Flag | Description |
|---|---|
| `--scenario` | Run only this named scenario as a single CrewFitness |
| `-f`, `--filename` | Apply a CrewFitnessSuite manifest, then run it |
| `--timeout` | How long to wait for completion (default: 30m) |
| `--tier` | Create a suite that runs this tier of the crew's own scenarios, and wait for it: `smoke`, `standard` or `full`. See [Tiers](../crewfitnesssuite/#tiers) |
| `--crew` | With `--tier`: the crew whose scenarios the tier selects (required) |
| `--name` | With `--tier`: the suite's name (default: generated from the crew and tier) |
| `--iterations` | With `--tier`: how many times each scenario runs (default: 1) |
| `--dry-run` | With `--tier`: have the API server check the suite and your access, and create nothing |

`--tier` creates a `CrewFitnessSuite` with `spec.tier` and no scripts, so it cannot be combined with a suite name, `-f` or `--scenario`. The operator reads the ConfigMap `<crew>-fitness` in the namespace when the suite starts, chooses the scenarios of the tier, and records them in `status.tier`. `kubectl kmoot fitness get <suite> -o yaml` shows them and, once the run ends, `status.pathCoverage`: the call paths the run exercised and the ones it missed. The command needs `create` on `crewfitnesssuites`.

**Example (full suite):**

```bash
kubectl kmoot fitness run demo-starter -n kubemoot
# Running demo-starter (10 scenarios)...
# [1/10] smoke-hello        passed (42s)
# [2/10] concept-routing    passed (1m 3s)
# ...
# Result: 9 passed, 1 failed
```

**Example (smoke tier of a crew):**

```bash
kubectl kmoot fitness run --tier smoke --crew homelab-pilot -n crew-homelab-pilot
# created crewfitnesssuite/homelab-pilot-smoke-x7k2p (tier smoke, crew homelab-pilot, 1 iteration(s) of each scenario)
# Running    3/8 done  (gates passed 3, failed 0)
# Completed  8/8 done  (gates passed 8, failed 0)
```

**Example (single scenario smoke test):**

```bash
kubectl kmoot fitness run demo-starter --scenario smoke-hello -n kubemoot
# Running smoke-hello...
# Result: passed (38s)
```

### kubectl kmoot fitness download

```
kubectl kmoot fitness download <suite> [-n <namespace>] [--output-file FILE] [--dashboard-namespace NS] [--dashboard-service SVC]
```

Download the XLSX artifact for a completed suite. The command fetches the artifact
from the dashboard's artifact endpoint through a port-forward to a ready dashboard pod,
using your kubeconfig credentials. You do not run a port-forward yourself. It needs `get`
on `services`, `list` on `pods`, and `create` on `pods/portforward` in the dashboard's
namespace.

The suite must have reached `phase=Completed` before the artifact is available. A workbook downloaded before the judge pass finishes is provisional and carries quality 0.

| Flag | Short | Default | Description |
|---|---|---|---|
| `--output-file FILE` | | `<suite>.xlsx` | File path to write the downloaded XLSX |
| `--dashboard-namespace` | | `kubemoot` | Namespace where the Kubemoot dashboard is running |
| `--dashboard-service` | | empty | Service name of the Kubemoot dashboard; when empty, the Service is discovered by label in `--dashboard-namespace` |

**Example:**

```bash
kubectl kmoot fitness download demo-starter -n kubemoot
# Downloads to demo-starter.xlsx

kubectl kmoot fitness download demo-starter --output-file results.xlsx -n kubemoot
# Downloads to results.xlsx
```

### kubectl kmoot fitness pause, resume and stop

```
kubectl kmoot fitness pause <suite> [-n <namespace>] [--dry-run]
kubectl kmoot fitness resume <suite> [-n <namespace>] [--dry-run]
kubectl kmoot fitness stop <suite> [-n <namespace>] [--dry-run] [-y]
```

Control a suite while it runs. Each command changes the suite with your own
credentials, so it needs `patch` on `crewfitnesssuites` in the suite's namespace. With
`--dry-run` the API server checks the change and your access and stores nothing.

- `pause` sets `spec.suspend`. The iteration that is running finishes, no new one starts,
  and the phase becomes `Paused`.
- `resume` clears `spec.suspend`, and the operator starts the next iteration.
- `stop` sets `spec.cancel`. The operator deletes the iteration in flight, the phase
  becomes `Cancelled`, and a partial XLSX report is written. A stopped suite cannot be
  resumed: run it again, or delete it with `kubectl kmoot delete crewfitnesssuite`. `stop`
  asks first unless you pass `-y` (`--yes`).

See [Pause, resume and stop](../crewfitnesssuite/#pause-resume-and-stop) for the phases.

```bash
kubectl kmoot fitness pause demo-starter -n crew-demo
kubectl kmoot fitness resume demo-starter -n crew-demo
kubectl kmoot fitness stop demo-starter -n crew-demo --yes
```

### Re-judging a run

`kubectl kmoot` has no re-judge command. A `CrewFitnessSuite` with a `spec.rejudge` block scores an
earlier run's saved answers against the suite's current scenarios without asking the crew;
apply it with `kubectl kmoot fitness run -f FILE` or `kubectl apply`, then use `kubectl kmoot fitness get` and
`kubectl kmoot fitness download` as for any suite. See
[Re-judge an earlier run](../crewfitnesssuite/#re-judge-an-earlier-run).

### Still planned in kubectl kmoot fitness

`kubectl kmoot fitness download` still fetches the XLSX through the dashboard. Fetching it
through an operator-owned API instead is planned.

## kubectl kmoot memory

```
kubectl kmoot memory export <crew> [flags]
kubectl kmoot memory import <crew> [flags]
kubectl kmoot memory add <crew> <topic> <key> [value] [flags]
kubectl kmoot memory edit <crew> <topic> <key> [value] [flags]
kubectl kmoot memory delete <crew> <topic> <key> [flags]
kubectl kmoot memory clear <crew> [flags]
```

Commands for a crew's and a Moot's long-term memory (the facts they learned, see
[Agent context](../../concepts/agent-context/#memory)): export them, import an OMPI export, or add, edit, delete and
clear them. Memory lives in the namespace's [Moot store](../moot-store/), and the commands reach
it through the operator's [memory API](../memory-api/), as an aggregated API on the Kubernetes API
server, with your kubeconfig credentials. They need no port-forward and no NATS address: the API
server tells the operator who you are, and your RBAC decides. Only `--scope person` needs your bearer
token, because it reads the Moot's door. The command has no `--nats-url`, `--creds`, `--nats-namespace` or
`--nats-service`; memory is no longer in NATS.

`import`, `add`, `edit`, `delete` and `clear` change state and need a usable Kubernetes context (see
[Commands that change state need a Kubernetes context](#commands-that-change-state-need-a-kubernetes-context)).

Memory has three scopes, and the commands name one with `--scope`:

| Scope | What it is | Who may use it |
|-------|------------|----------------|
| `crew` (default) | The crew's own working memory | export, import, add, edit, delete, clear: `get` (export) or `update` (the others) on the Crew |
| `moot` | The Moot's memory, shared by every crew of the namespace | the same, with `update` on the Moot (`moots.kubemoot.ai`) for the others |
| `person` | Your own facts, for the whole Moot | `export` only, and only your own, through the Moot's door; `import` is refused until the door offers it |

### kubectl kmoot memory export

```
kubectl kmoot memory export <crew> [-n <namespace>] [--scope crew|moot|person] [--dir <dir>] [--report [--json]] [--origin ID]
```

Write the memory of one scope in the interchange format of the Open Memory Protocol Initiative
(OMPI) exchange-and-runtime working spec v0.6: `manifest.json` and one JSON memory object per fact
under `memories/`. Each object says when its fact expires (`valid_until`) where it does, which scope
it is in, and who wrote it by a pseudonymous id (an agent's name, or `administrator` for a hand edit).
Every document is checked against the spec's schema before anything is written, and the directory is
written whole or not at all. Compliance tests with fixtures from the spec pin the output to v0.6.

`--scope crew` (the default) and `--scope moot` download the export the operator builds from the Moot
store, through its [memory API](../memory-api/#export); you need `get` on the Crew. `--scope person`
exports your own facts, kept about you for the whole Moot: only the Moot's door has verified who you
are, so kmoot reads `GET /api/v1/memory/person/export` there as the person you signed in as (see [Who
is asking](../../concepts/who-is-asking/)) and builds the export with the operator's mapping. It never
includes another person's facts.

The export is always screened: a fact whose value, topic or key holds a credential is left out and
never printed as text, because the spec says credentials must not be exported as memory. The screen
matches shapes, so a fact that only looks like a credential can be left out. `--report` prints what
the operator left out (each entry named by its key, or by an opaque id such as
`<namespace>.<crew>.#1a2b3c4d` when the key itself held the credential, with the reason, never the
text) and writes no files; with `--json` the report is JSON. The command has no unscreened export, no
Markdown projection and no NATS flag: memory is in the Moot store, not in NATS.

| Flag | Short | Default | Description |
|---|---|---|---|
| `-n` | `-n` | the context's namespace | Namespace of the crew |
| `--scope` | | `crew` | `crew`, `moot` or `person` |
| `--dir DIR` | | `./<crew>-memory` | Directory to write; it must not exist or be empty |
| `--report` | | off | Print what the export holds and leaves out, and write nothing |
| `--json` | | off | With `--report`, print JSON |
| `--origin` | | derived from namespace and crew | Origin id for the manifest |

**Example:**

```bash
kubectl kmoot memory export homelab-pilot -n crew-homelab-pilot --dir ./pilot-memory
# left out "crew-homelab-pilot.homelab-pilot.ops.login": its value holds a credential (key, token, secret or password assignment); not exported as memory
# wrote 11 memory object(s) of crew-homelab-pilot/homelab-pilot to ./pilot-memory

kubectl kmoot memory export homelab-pilot -n crew-homelab-pilot --scope moot --report
kubectl kmoot memory export homelab-pilot -n crew-homelab-pilot --scope person --dir ./my-memory
```

### kubectl kmoot memory import

```
kubectl kmoot memory import <crew> -f <file> [-n <namespace>] [--scope crew|moot|person] [--dry-run]
```

Add the facts of an OMPI export to one scope: the zip or directory `kubectl kmoot memory export` writes (or a zip or
JSON from another system that follows the spec), over the operator's [memory API](../memory-api/#import).
You need `update` on the Crew, or on the Moot with `--scope moot`. Every object is checked against the spec's
required fields, a forgotten identifier (a tombstone) is not restored, what the Moot's data rule refuses is
refused (a person named as a contributor while the Moot keeps nothing about people, a credential), and each
object gets a line in the receipt. kmoot prints the counts and then each refusal with its reason. With
`--dry-run` the operator reads the scope and reports what would happen, and writes nothing.

`--scope person` is refused for now: a person imports their own memory through the Moot's door, and the
door does not offer that yet.

| Flag | Short | Default | Description |
|---|---|---|---|
| `-f` | `-f` | none | The export to import: a zip, a JSON file or an export directory (required) |
| `-n` | `-n` | the context's namespace | Namespace of the crew |
| `--scope` | | `crew` | `crew` or `moot` (`person` is refused) |
| `--dry-run` | | off | Report what the import would do and change nothing |

**Example:**

```bash
kubectl kmoot memory import homelab-pilot -n crew-homelab-pilot -f ./pilot-memory --dry-run
# 11 accepted, 0 merged, 0 replaced, 1 refused, 0 tombstones (dry run: nothing was changed)
kubectl kmoot memory import homelab-pilot -n crew-homelab-pilot -f ./pilot-memory
```

### kubectl kmoot memory add and edit

```
kubectl kmoot memory add <crew> <topic> <key> [value] [-n <namespace>] [--scope crew|moot] [--from-file FILE] [--dry-run]
kubectl kmoot memory edit <crew> <topic> <key> [value] [-n <namespace>] [--scope crew|moot] [--from-file FILE] [--dry-run]
```

`add` stores a fact under a topic and a key in the crew's scope, or the Moot's with `--scope moot`. It
fails when that fact already exists (the operator answers 409). `edit` replaces the value of a fact
that exists, and fails when it does not (404). The value is the `value` argument, or the content of
`--from-file` (`-` reads stdin). A topic and a key are 1 to 64 letters, digits, dots, hyphens or
underscores, starting with a letter or digit; kmoot refuses anything else. `--scope person` is
refused: a person's memory is theirs.

Agents read and trust facts, so the store refuses a value that holds a credential (a bearer token, an
API key, a password in a URL, a private key header), and kmoot prints the reason. Nothing
gets around the refusal. `--dry-run` sends nothing. The fact is recorded as written by `administrator`, and the change is audited without its
text.

```bash
kubectl kmoot memory add homelab-pilot hardware gpu0 "RTX 5090, 32 GiB" -n crew-homelab-pilot
kubectl kmoot memory edit homelab-pilot hardware gpu0 "RTX 5090, 32 GiB, water cooled" -n crew-homelab-pilot
echo "new text" | kubectl kmoot memory edit homelab-pilot notes rack --from-file - -n crew-homelab-pilot
kubectl kmoot memory add homelab-pilot policy backups "restores are tested monthly" --scope moot -n crew-homelab-pilot
```

### kubectl kmoot memory delete and clear

```
kubectl kmoot memory delete <crew> <topic> <key> [-n <namespace>] [--scope crew|moot] [--dry-run] [-y]
kubectl kmoot memory clear <crew> [-n <namespace>] [--scope crew|moot] [--dry-run] [-y]
```

`delete` removes the fact a scope holds under a topic and a key, and fails when there is none (404).
`clear` removes every fact of one scope: the crew's own, or with `--scope moot` the Moot's, which every
crew of the namespace shares. A crew of the same name in another namespace, and a crew whose name only
starts with this one, keep their facts, and a person's facts are never touched. Both ask first unless
you pass `-y` (`--yes`), and send nothing with `--dry-run`. `clear` cannot be undone: export the
memory first to keep a copy. Each change is recorded in the store's audit trail without the facts'
text.

```bash
kubectl kmoot memory export homelab-pilot -n crew-homelab-pilot && kubectl kmoot memory clear homelab-pilot -n crew-homelab-pilot
kubectl kmoot memory delete homelab-pilot hardware gpu0 --yes -n crew-homelab-pilot
```

Moot memory grows by promotion when a crew retires (see [Moot store](../moot-store/#memory-scopes));
`--scope moot` is how an administrator adds or corrects a fact in it by hand.

---

## Errors

When a command fails, `kubectl kmoot` prints what went wrong and, on a second line, what to do
next, and exits with status 1:

```
$ kubectl kmoot conversation ask homelab-pilot "List the pods in the system namespace."
Error: no crew "homelab-pilot" in namespace "default"; found in "crew-homelab-pilot"
Hint: Pass -n crew-homelab-pilot
```

| Failure | Message |
|---|---|
| No kubeconfig or no current context (reading command) | `no Kubernetes cluster is configured (the kubeconfig has no current context)` |
| `--context` not in the kubeconfig (reading command) | `context "NAME" is not in the kubeconfig` |
| API server unreachable (reading command) | `cannot reach the Kubernetes API server (context "NAME")` |
| Credentials rejected (reading command) | `the Kubernetes API server did not accept your credentials (context "NAME")` |
| No kubeconfig or no current context (state-changing command) | `no Kubernetes context is selected: the kubeconfig has no current context, or there is no kubeconfig` |
| Kubeconfig unreadable (state-changing command) | `the kubeconfig cannot be read: ...` |
| `--context` not in the kubeconfig (state-changing command) | `context "NAME" is not in the kubeconfig` |
| Context user has no credentials (state-changing command) | `context "NAME" has no credentials, so the request would be anonymous` |
| API server unreachable (state-changing command) | `cannot reach the Kubernetes API server (context "NAME")` |
| Credentials rejected (state-changing command) | `the Kubernetes API server did not accept the credentials of context "NAME"` |
| Missing permission (RBAC) | `you are not allowed to VERB RESOURCE in namespace "NS"` |
| Kubemoot not installed | `the cluster does not serve the Kubemoot API (kubemoot.ai)` |
| `get` of a missing object | `no crew "NAME" in namespace "NS"` (and the same for the other nouns) |
| Crew in another namespace | `no crew "NAME" in namespace "NS"; found in "OTHER"` |
| Gateway missing, not ready, or failing | `the discussion gateway of crew "NAME" was not found in namespace "NS"`, `... is not ready`, `... answered HTTP CODE` |
| Stream cut before the answer | `the discussion stream closed before the crew answered; the discussion may still finish` |
| Bad flag or arguments | cobra's message, then the command's usage line |

When a crew is not in the namespace, `kubectl kmoot` looks for a crew of that name in every
namespace and names the ones it finds. Without permission to list crews across the
cluster, it suggests `-n` and `kubectl kmoot crew list -A` instead. `-n` always decides the
namespace; `kubectl kmoot` never switches it on its own.

`kubectl kmoot version` is the one command that does not fail on a cluster error: it explains the
failure with the same messages as the table above, in its server line (or `serverMessage`
with `-o`), prints the client version, and exits 0. See [kubectl kmoot version](#kubectl-kmoot-version).

`-v` (`--verbose`) or `KMOOT_DEBUG=1` adds a third line, `Cause:`, with the error from
the Kubernetes client underneath. The `Error:` and `Hint:` labels are colored only when
stderr is a terminal, `NO_COLOR` is unset, and `TERM` is not `dumb`.

---

## Related pages

- [kmoot - the CLI](../../ecosystem/kmoot/) - overview and role in the ecosystem
- [kmoot User Guide](../../user-guides/kmoot/) - quickstart and shell completion; [install kmoot](https://github.com/kubemoot/kmoot#install) from the release
- [Build a Crew](../../user-guides/build-a-crew/) - the resource-level workflow `kubectl kmoot` streamlines
- [CrewForge](../../ecosystem/crewforge/) - the VS Code extension that runs `kubectl kmoot crew init --chart` for its Create Crew command
