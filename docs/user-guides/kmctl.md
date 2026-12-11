---
title: "kmctl User Guide"
weight: 50
description: "Install kmctl, scaffold and deploy your first crew, and set up shell completion."
---

`kmctl` is the command-line tool for Kubemoot. This guide covers installation, a
runnable quickstart that walks through the core workflow, and shell-completion setup.

For the complete command reference, see [kmctl Reference](../../reference/kmctl/).
For an overview of `kmctl`'s role in the ecosystem, see
[kmctl - the CLI](../../ecosystem/kmctl/).

---

## Command structure

`kmctl` uses a hybrid noun-verb layout, chosen deliberately as the best fit for a
domain CLI with deeply-nested resources and actions that have no clean kubectl
equivalent.

Resource commands are noun-first and scoped: `kmctl crew list`, `kmctl crew get`,
`kmctl fitness run`, `kmctl conversation ask`. This means `kmctl <noun> --help`
shows a clean, focused list of what you can do to that resource, and shell
completion scales as the surface grows.

Cross-cutting actions are global verbs that parallel kubectl conventions:
`kmctl crew init`, `kmctl apply -f`, `kmctl delete`, `kmctl status`, `kmctl version`.
This is intentional: kubectl muscle memory applies exactly where it helps (applying
and deleting manifests), while resource-specific actions such as `ask`, `run`, and
`scenarios` live where they are discoverable.

This hybrid layout follows the same convention as `istioctl`, `helm`, and Knative's
`kn`, which is the consensus pattern for developer-facing tools that combine manifest
management with domain-specific commands. A flat verb-first model (like `kubectl get
<type>`) would not house these domain actions cleanly and would fracture
discoverability as the surface grows.

---

## Install

### Binary releases

Install the latest release, with its checksum and signature checks, from the
[kmctl README](https://github.com/kubemoot/kmctl#install). It covers Linux, macOS, and
Windows on `amd64` and `arm64`; the commands live there so they are kept in one place.
Then check the install with `kmctl version`.

### Homebrew (planned)

```bash
brew install kubemoot/tap/kmctl
```

**Status: planned.** The Homebrew tap ships in a later distribution phase.

### Krew (planned)

```bash
kubectl krew install kmctl
```

**Status: planned.** The krew manifest ships in a later distribution phase.

---

## Prerequisites

- A Kubernetes cluster with the Kubemoot operator installed and running.
- A kubeconfig with access to the cluster (standard `~/.kube/config` or `KUBECONFIG`
  environment variable).
- `kubectl` is not required by `kmctl` itself, but the same kubeconfig is used.
- A usable Kubernetes context for every command that changes state (`apply`, `delete`,
  `model add`, `fitness run|pause|resume|stop`, `mcp report pin|unpin`,
  `conversation ask|replay|stop|pause|resume|delete`, `memory add|edit|delete|clear`).
  Each checks the context before it sends anything: the kubeconfig is readable, the
  context exists, its user has credentials, and the API server accepts them. When one
  is missing, the command fails and names the fix (`kubectl config use-context NAME`,
  `--context NAME` or `--kubeconfig PATH`). Reading commands, `create`, `version` and
  `completion` are unchanged. The state-changing commands refuse `--nats-url`;
  `memory export --nats-url` still works.

---

## Quickstart

This walkthrough covers the core workflow end to end: confirm the cluster is ready,
scaffold a crew, apply it, inspect the result, start a conversation, and run a
fitness suite.

### 1. Confirm the cluster is ready

```bash
kmctl status
```

Expected output:

```
Cluster:  reachable (v1.31.2)
Kubemoot: installed (kubemoot.ai/v1alpha1)
```

If `Kubemoot: not installed` appears, the operator is not yet deployed. See
[Installation](../../introduction/installation/).

Check which cluster and namespace `kmctl` is pointed at:

```bash
kmctl info
```

### 2. Scaffold a crew

```bash
kmctl crew init demo --archetype kubernetes-reader
```

`demo` is the crew's Kubernetes name: lowercase letters, digits, and hyphens, starting and
ending with a letter or digit, at most 36 characters. To give the crew a name people read,
add `--display-name "Demo Crew"`; it defaults to the Kubernetes name.

On a TTY, `kmctl crew init` runs interactively: it asks for the display name and, with
`--archetype kubernetes-reader`, how many agents the crew has. Answer the prompts and it writes a `demo/` directory:

```
demo/
  crew.yaml
  agents.yaml
  promptmodules.yaml
  tools.yaml
  access/
    rbac.yaml
    fitness-scenarios.yaml
  fitness/
    fitness.yaml
  README.md
```

The result is the [starter crew](../starter-crew/): a read-only guide to the namespace it
is installed into. `--members` (1 to 5) sets how many specialists it has.

The crew ships no Model objects and names no model server. Its CrewSchedulingPolicy states
what the crew needs: every phase requires a model that can call tools, mulling ranks the
allowed models with `qualityBias`, and triage favors the model calibration measured fastest.
The scheduler matches those rules against the cluster's
[model catalog](../../reference/models/#the-model-catalog), so the same crew installs on any
cluster that has a model that can call tools. Scaffolding needs no cluster; when the current
cluster's catalog has no such model, `kmctl crew init` warns. See the catalog with:

```bash
kmctl model list
```

To skip interaction in CI or scripts, supply the inputs as flags:

```bash
kmctl crew init demo --archetype kubernetes-reader \
  --members 2 \
  --no-input
```

To scaffold the same crew as a Helm chart instead (`Chart.yaml`, `templates/`, and a
`fitness/` folder kept outside `templates/` so installing it never starts a run on its
own), add `--chart`:

```bash
kmctl crew init demo --archetype kubernetes-reader --chart --members 2 --no-input
```

A chart deploys with `helm upgrade --install demo demo --namespace demo`
(into the namespace the Moot made, see step 4) instead of the `kubectl` and `kmctl apply` steps below; both forms scaffold the same manifests. This is the
form [CrewForge](../../ecosystem/crewforge/) scaffolds with **New Kubemoot Crew Here**,
and the layout its Crew Sources view expects a chart source to have; see
[Develop a crew in VS Code](../../ecosystem/crewforge/develop-a-crew/) for that workflow.

### 3. Review and customise

Open the generated directory. Key files:

- `crew.yaml` - the Crew resource and its CrewSchedulingPolicy, which states what each phase
  needs from the model catalog.
- `agents.yaml` - the coordinator and the specialist Agents; review each agent's capabilities.
- `promptmodules.yaml` - the PromptModules in ADL; this is the main place to shape the
  crew's discussion behaviour.
- `tools.yaml` - the read-only Kubernetes MCP server and the MCPGateway in front of it.
- `access/rbac.yaml` - the Role the tool server runs with; apply it first with
  `kubectl apply -n <namespace> -f access/`.
- `fitness/fitness.yaml` - a starter CrewFitnessSuite of scenarios that ground on the
  crew's own pods.

See [Build a Crew](../build-a-crew/) and [Write Agents and ADL](../write-agents-and-adl/)
for guidance on what to customise and how.

### 4. Apply to the cluster

`kmctl crew init` prints the command that deploys what it scaffolded. For the loose-manifest
form:

```bash
(kubectl get moot demo >/dev/null 2>&1 || kubectl create -f ./demo-moot.yaml) && \
  kubectl wait --for=jsonpath='{.status.namespace}'=demo moot/demo --timeout=2m && \
  kubectl apply -n demo -f ./demo/access && \
  kmctl apply -n demo -f ./demo
```

A [Moot](../../concepts/moot/) is cluster scoped, named for the project, and owns the namespace: the
scaffolded `demo-moot.yaml` names it `demo` with `namespacePattern: "*"`, so the namespace is `demo`, and
the operator creates it. The command creates the Moot only where it does not exist, waits for the operator
to report its namespace, and deploys the crew into it. `-n NAME` names the project, Moot and namespace
`NAME` instead.

The `access/` folder holds the Role the tool server runs with, so it applies first, with
`kubectl`. `kmctl apply` uses server-side apply, accepts only Kubemoot CRD resources, and
reads the files directly in the directory it is given, not subdirectories. That is why
`access/` and `fitness/` are separate steps. Add `--dry-run` to preview what `kmctl apply`
would write.

### 5. Watch the crew come up

```bash
kmctl crew get demo -n demo
kmctl agent list -n demo
```

To block until the crew can answer, run `kmctl crew wait demo -n demo`. While no model in
the cluster catalog can run the crew's agents, it says it is waiting for an accelerator and
keeps waiting; the `Capacity` column of `kmctl crew list` shows the same state.

### 6. Ask the crew

```bash
kmctl conversation ask demo "List the pods in this namespace and their status." -n demo
```

`kmctl conversation` reaches the crew by opening a port-forward to a ready pod of the
crew's discussion gateway Service, so you do not run `kubectl port-forward` yourself.
Your kubeconfig identity needs `get` on services, `list` on pods, and `create` on
`pods/portforward` in the crew's namespace. Add `--quiet` to print only the final answer,
and `--conversation-id <id>` (the ID the first `ask` prints) to continue the same
conversation.

Your kubeconfig's bearer token goes with each request, so a crew that verifies who is asking keeps your conversations for you. If your kubeconfig signs in with a client certificate, name a ServiceAccount with `--token-service-account NAMESPACE/NAME`; see [who kmctl is at the gateway](../../reference/kmctl/#who-kmctl-is-at-the-gateway).

`ask` also sends this machine's time zone and local date and time with the question, so the crew's tools use your date and not the date where the cluster runs. kmctl reads the zone from `TZ`, then `/etc/localtime`, then `/etc/timezone`; when none names a known zone it sends the local date and time alone.

### 7. Run the fitness suite

```bash
kmctl fitness run -f ./demo/fitness/fitness.yaml -n demo
kmctl fitness scenarios demo-starter -n demo
kmctl fitness get demo-starter -n demo
```

`kmctl fitness run` returns when every iteration has run (`phase=Completed`). It exits 0
when every iteration passed its gates (the deterministic assertions) and 1 when the suite
failed, with the reason printed, so a CI job can gate on it. The judge's score does not
change the exit code. Scores land after the judge pass; `kmctl fitness get` shows them once
they are in, in the `JUDGE SCORE` column beside the `GATES PASSED` and `GATES FAILED`
columns. The two are independent: see
[Pass and score](../../reference/crewfitnesssuite/#pass-and-score). Then download the
workbook:

```bash
kmctl fitness download demo-starter -n demo
```

[The starter crew](../starter-crew/) walks through this flow end to end, including how to
change one rule and ask again.

---

## Shell completion

`kmctl completion` generates completion scripts for bash, zsh, fish, and PowerShell.

Completing a conversation ID (`kmctl conversation watch <crew> <Tab>`) lists the crew's
recent conversations, so each press opens a short port-forward to the crew's gateway. It is
a little slower than completing a name kmctl reads from the Kubernetes API, and it needs the
same permissions as `kmctl conversation`.

### bash

```bash
# Add to ~/.bashrc or ~/.bash_profile:
source <(kmctl completion bash)
```

To install system-wide for all users:

```bash
kmctl completion bash | sudo tee /etc/bash_completion.d/kmctl
```

### zsh

```zsh
# Add to ~/.zshrc:
source <(kmctl completion zsh)
```

If you use Oh My Zsh, save the completion file to the custom completions directory:

```zsh
kmctl completion zsh > "${fpath[1]}/_kmctl"
```

### fish

```fish
kmctl completion fish | source
# For persistence across sessions:
kmctl completion fish > ~/.config/fish/completions/kmctl.fish
```

### PowerShell

```powershell
# Add to $PROFILE:
kmctl completion powershell | Out-String | Invoke-Expression
```

---

## Common patterns

### Use a specific namespace

```bash
kmctl crew list -n my-namespace
kmctl agent list -n my-namespace
```

### Use a specific kubeconfig context

```bash
kmctl --context staging crew list
kmctl --context staging info
```

### Non-interactive scaffolding for CI

```bash
kmctl crew init my-crew --archetype kubernetes-reader \
  --members 3 \
  --no-input \
  --dir /workspace/crews
```

### Scaffold as a Helm chart

```bash
kmctl crew init my-crew --archetype kubernetes-reader --chart --display-name "My Crew" --members 2 --no-input
helm upgrade --install my-crew my-crew --namespace my-crew
```

### Preview what apply would do

```bash
kmctl apply -f my-crew/ --dry-run
```

### See the model catalog

```bash
kmctl model list
```

### Add a model to the catalog

A cluster owner adds a model to the catalog with `kmctl model add`, which writes a Model
into the namespace of the model server that offers it. On an Ollama model server the operator downloads it; for a vLLM model server,
declare what the server cannot report:

```bash
kmctl model add qwen3:14b --model-server ollama-gpu
kmctl model add qwen3-14b --model-server vllm-gpu --parameters 14B --capabilities tool-calling,reasoning
```

### Inspect the Model objects and their state

```bash
kmctl model footprint
```

### Read a PromptModule's ADL content

```bash
kmctl prompt get my-coordinator-prompt -o yaml
```

### Ask a crew a question

```bash
kmctl conversation ask homelab-pilot "what is the cluster status?" \
  -n crew-homelab-pilot
```

### Continue a conversation thread

```bash
kmctl conversation ask homelab-pilot "can you be more specific?" \
  -n crew-homelab-pilot \
  --conversation-id <id>
```

### Stop, pause, resume, delete, or take away a conversation

```bash
kmctl conversation stop homelab-pilot 6733c361 -n crew-homelab-pilot
kmctl conversation pause homelab-pilot 6733c361 -n crew-homelab-pilot
kmctl conversation resume homelab-pilot 6733c361 -n crew-homelab-pilot
kmctl conversation export homelab-pilot 6733c361 -n crew-homelab-pilot
kmctl conversation delete homelab-pilot 6733c361 -n crew-homelab-pilot
```

`stop` says what happened: `stopped`, `cancelled` (a question still waiting in the queue) and
`nothing_to_stop` exit 0; a stop the crew did not confirm, or a question the crew has just
taken, exits 1. `kmctl conversation get homelab-pilot 6733c361` shows where a conversation and
each of its turns stand, including a waiting question's place in the queue. A turn you stopped
shows as stopped, not as an answer.

`delete` asks first and prints what it erased from each store. To act on another
caller's conversation, bind the `kubemoot-conversation-controller` role and add
`--reason "<why>"`. See the [reference](../../reference/kmctl/#kmctl-conversation-stop-pause-and-resume).

### Run a fitness suite and wait for completion

```bash
kmctl fitness run my-suite -n kubemoot
```

The command exits 1 when the suite failed its gates, its tool smoke failed, or it was
stopped, and 0 otherwise.

### Run a tier of a crew's scenarios

```bash
kmctl fitness run --tier smoke --crew my-crew -n crew-my-crew
```

`smoke`, `standard` and `full` select the crew's scenarios by the tiers the scenarios name;
see [Tiers](../../reference/crewfitnesssuite/#tiers).

### Smoke-test a single scenario

```bash
kmctl fitness run my-suite --scenario smoke-hello -n kubemoot
```

### Download a fitness suite XLSX artifact

```bash
kmctl fitness download my-suite -n kubemoot
# Downloads to my-suite.xlsx

kmctl fitness download my-suite --output-file results.xlsx -n kubemoot
```

### List fitness suites across all namespaces

```bash
kmctl fitness list -A
```

### Inline help

Every command has a `--help` flag that mirrors this reference:

```bash
kmctl --help
kmctl crew --help
kmctl crew init --help
kmctl conversation --help
kmctl fitness --help
```

---

## Related pages

- [kmctl Reference](../../reference/kmctl/) - full command and flag reference
- [kmctl - the CLI](../../ecosystem/kmctl/) - overview and ecosystem role
- [Build a Crew](../build-a-crew/) - resource-level crew authoring
- [Define Fitness Functions](../define-fitness-functions/) - fitness suite authoring
- [Develop a crew in VS Code](../../ecosystem/crewforge/develop-a-crew/) - scaffolding,
  deploying, testing, and redeploying a `--chart` crew from CrewForge instead of the
  terminal
