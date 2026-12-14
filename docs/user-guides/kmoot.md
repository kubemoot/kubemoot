---
title: "kmoot User Guide"
weight: 50
description: "Install kmoot, scaffold and deploy your first crew, and set up shell completion."
aliases:
  - /docs/user-guides/kmctl/
---

`kubectl kmoot` is the command-line tool for Kubemoot. This guide covers installation, a
runnable quickstart that walks through the core workflow, and shell-completion setup.

For the complete command reference, see [kmoot Reference](../../reference/kmoot/).
For an overview of `kubectl kmoot`'s role in the ecosystem, see
[kmoot - the CLI](../../ecosystem/kmoot/).

---

## Command structure

`kubectl kmoot` uses a hybrid noun-verb layout, chosen deliberately as the best fit for a
domain CLI with deeply-nested resources and actions that have no clean kubectl
equivalent.

Resource commands are noun-first and scoped: `kubectl kmoot crew list`, `kubectl kmoot crew get`,
`kubectl kmoot fitness run`, `kubectl kmoot conversation ask`. This means `kubectl kmoot <noun> --help`
shows a clean, focused list of what you can do to that resource, and shell
completion scales as the surface grows.

Cross-cutting actions are global verbs that parallel kubectl conventions:
`kubectl kmoot crew init`, `kubectl kmoot apply -f`, `kubectl kmoot delete`, `kubectl kmoot status`, `kubectl kmoot version`.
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
[kmoot README](https://github.com/kubemoot/kmctl#install). It covers Linux, macOS, and
Windows on `amd64` and `arm64`; the commands live there so they are kept in one place.
Then check the install with `kubectl kmoot version`.

### Krew

<!-- not-run: the krew index lists kmoot after the first release, so this install cannot run before it -->
```bash
kubectl krew install kmoot
```

The plugin is listed in the krew index after its first krew-index pull request merges. Until then,
install it from the release archive above. Shorten the command with `alias km='kubectl kmoot'` if you like.

### Demo or production

`kubectl kmoot install --mode demo|production` chooses the install mode; the default is `demo`.

- **Demo** is for a first look: anonymous callers may ask the hello crew, and the dashboard is readable without signing in.
- **Production** installs the chart's [hardened production profile](../../operating/hardened-production-profile/)
  (`global.mode=production`): no anonymous callers, the hello Moot included; Kubernetes token authentication on the
  crew liaison; network policies on NATS monitoring and the model servers; and the broad conversation grants shipped
  unbound.

The interactive install asks for the mode with demo preselected, and `--yes` takes demo. The plan, the dry run and
the install record show the mode, and `--rerun` continues with the recorded one. Set the mode only with `--mode`:
`--set global.mode` and a `-f` values file that sets it are refused.

In production, `--ask` asks as an identified caller, the way `kubectl kmoot conversation ask` does: your
kubeconfig's bearer token, a ServiceAccount token it mints, or a saved sign-in. A kubeconfig that holds only a
client certificate (kind's default) has none of these; the installer then says how to ask as an identified caller,
with `--token-service-account NAMESPACE/NAME` or `kubectl kmoot login`. The installer does not bind the access
grants a person needs in production; grant them as the hardened production profile describes.

---

## Prerequisites

- A Kubernetes cluster with the Kubemoot operator installed and running.
- A kubeconfig with access to the cluster (standard `~/.kube/config` or `KUBECONFIG`
  environment variable).
- `kubectl` is not required by `kubectl kmoot` itself, but the same kubeconfig is used.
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
kubectl kmoot status
```

Expected output:

```
Cluster:  reachable (v1.31.2)
Kubemoot: installed (kubemoot.ai/v1alpha1)
```

If `Kubemoot: not installed` appears, the operator is not yet deployed. See
[Installation](../../introduction/installation/).

Check which cluster and namespace `kubectl kmoot` is pointed at:

```bash
kubectl kmoot info
```

### 2. Scaffold a crew

```bash
kubectl kmoot crew init demo --archetype kubernetes-reader
```

`demo` is the crew's Kubernetes name: lowercase letters, digits, and hyphens, starting and
ending with a letter or digit, at most 36 characters. To give the crew a name people read,
add `--display-name "Demo Crew"`; it defaults to the Kubernetes name.

On a TTY, `kubectl kmoot crew init` runs interactively: it asks for the display name and, with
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
cluster's catalog has no such model, `kubectl kmoot crew init` warns. See the catalog with:

```bash
kubectl kmoot model list
```

To skip interaction in CI or scripts, supply the inputs as flags:

```bash
kubectl kmoot crew init demo --archetype kubernetes-reader \
  --members 2 \
  --no-input
```

To scaffold the same crew as a Helm chart instead (`Chart.yaml`, `templates/`, and a
`fitness/` folder kept outside `templates/` so installing it never starts a run on its
own), add `--chart`:

```bash
kubectl kmoot crew init demo --archetype kubernetes-reader --chart --members 2 --no-input
```

A chart deploys with `helm upgrade --install demo demo --namespace demo`
(into the namespace the Moot made, see step 4) instead of the `kubectl` and `kubectl kmoot apply` steps below; both forms scaffold the same manifests. This is the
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

`kubectl kmoot crew init` prints the command that deploys what it scaffolded. For the loose-manifest
form:

```bash
(kubectl get moot demo >/dev/null 2>&1 || kubectl create -f ./demo-moot.yaml) && \
  kubectl wait --for=jsonpath='{.status.namespace}'=demo moot/demo --timeout=2m && \
  kubectl apply -n demo -f ./demo/access && \
  kubectl kmoot apply -n demo -f ./demo
```

A [Moot](../../concepts/moot/) is cluster scoped, named for the project, and owns the namespace: the
scaffolded `demo-moot.yaml` names it `demo` with `namespacePattern: "*"`, so the namespace is `demo`, and
the operator creates it. The command creates the Moot only where it does not exist, waits for the operator
to report its namespace, and deploys the crew into it. `-n NAME` names the project, Moot and namespace
`NAME` instead.

The `access/` folder holds the Role the tool server runs with, so it applies first, with
`kubectl`. `kubectl kmoot apply` uses server-side apply, accepts only Kubemoot CRD resources, and
reads the files directly in the directory it is given, not subdirectories. That is why
`access/` and `fitness/` are separate steps. Add `--dry-run` to preview what `kubectl kmoot apply`
would write.

### 5. Watch the crew come up

```bash
kubectl kmoot crew get demo -n demo
kubectl kmoot agent list -n demo
```

To block until the crew can answer, run `kubectl kmoot crew wait demo -n demo`. While no model in
the cluster catalog can run the crew's agents, it says it is waiting for an accelerator and
keeps waiting; the `Capacity` column of `kubectl kmoot crew list` shows the same state.

### 6. Ask the crew

```bash
kubectl kmoot conversation ask demo "List the pods in this namespace and their status." -n demo
```

`kubectl kmoot conversation` reaches the crew by opening a port-forward to a ready pod of the
crew's discussion gateway Service, so you do not run `kubectl port-forward` yourself.
Your kubeconfig identity needs `get` on services, `list` on pods, and `create` on
`pods/portforward` in the crew's namespace. Add `--quiet` to print only the final answer,
and `--conversation-id <id>` (the ID the first `ask` prints) to continue the same
conversation.

Your kubeconfig's bearer token goes with each request, so a crew that verifies who is asking keeps your conversations for you. If your kubeconfig signs in with a client certificate, name a ServiceAccount with `--token-service-account NAMESPACE/NAME`; see [who kmoot is at the gateway](../../reference/kmoot/#who-kmoot-is-at-the-gateway).

`ask` also sends this machine's time zone and local date and time with the question, so the crew's tools use your date and not the date where the cluster runs. kmoot reads the zone from `TZ`, then `/etc/localtime`, then `/etc/timezone`; when none names a known zone it sends the local date and time alone.

### 7. Run the fitness suite

```bash
kubectl kmoot fitness run -f ./demo/fitness/fitness.yaml -n demo
kubectl kmoot fitness scenarios demo-starter -n demo
kubectl kmoot fitness get demo-starter -n demo
```

`kubectl kmoot fitness run` returns when every iteration has run (`phase=Completed`). It exits 0
when every iteration passed its gates (the deterministic assertions) and 1 when the suite
failed, with the reason printed, so a CI job can gate on it. The judge's score does not
change the exit code. Scores land after the judge pass; `kubectl kmoot fitness get` shows them once
they are in, in the `JUDGE SCORE` column beside the `GATES PASSED` and `GATES FAILED`
columns. The two are independent: see
[Pass and score](../../reference/crewfitnesssuite/#pass-and-score). Then download the
workbook:

```bash
kubectl kmoot fitness download demo-starter -n demo
```

[The starter crew](../starter-crew/) walks through this flow end to end, including how to
change one rule and ask again.

---

## Shell completion

`kubectl kmoot completion` generates completion scripts for bash, zsh, fish, and PowerShell.

Completing a conversation ID (`kubectl kmoot conversation watch <crew> <Tab>`) lists the crew's
recent conversations, so each press opens a short port-forward to the crew's gateway. It is
a little slower than completing a name kmoot reads from the Kubernetes API, and it needs the
same permissions as `kubectl kmoot conversation`.

### Complete `kubectl kmoot`

Typing `kubectl kmoot <Tab>` is completed by kubectl, not by a script you source for kmoot. kubectl
must have its own completion loaded, and it runs an executable named `kubectl_complete-kmoot` from
your PATH to ask kmoot for the choices.

```bash
# bash, in ~/.bashrc:
source <(kubectl completion bash)
```

```zsh
# zsh, in ~/.zshrc, after compinit:
source <(kubectl completion zsh)
```

The download script links `kubectl_complete-kmoot` to `kubectl-kmoot` in `$HOME/.kmoot/bin`, so
nothing more is needed when `$HOME/.kmoot/bin` is on your PATH. With krew, make the link once, next to
the `kubectl-kmoot` that krew put on your PATH (krew's own entry is a link, and a link to it works):

```bash
ln -s "$(command -v kubectl-kmoot)" "$(dirname "$(command -v kubectl-kmoot)")/kubectl_complete-kmoot"
```

The binary answers as kubectl's completion helper when it is started under that name; it does
nothing different under any other. fish and PowerShell use kubectl's completion the same way
(`kubectl completion fish | source`, `kubectl completion powershell | Out-String | Invoke-Expression`).

### The `km` alias

```zsh
# zsh, in ~/.zshrc, after the kubectl completion line:
alias km='kubectl kmoot'
```

zsh completes through an alias by itself while the option `complete_aliases` is off, which is the
default.

```bash
# bash, in ~/.bashrc, after the kubectl completion line:
km() { kubectl kmoot "$@"; }
__start_km() {
  local -a COMP_WORDS=(kubectl kmoot "${COMP_WORDS[@]:1}")
  local COMP_CWORD=$((COMP_CWORD + 1))
  local COMP_LINE="kubectl kmoot${COMP_LINE#km}"
  local COMP_POINT=$((COMP_POINT + 11))
  __start_kubectl
}
complete -o default -F __start_km km
```

bash does not complete through an alias, and `complete -F __start_kubectl km` fails because the
alias adds an argument; the wrapper puts `kubectl kmoot` in front of the words kubectl's function
reads (the `11` is the extra length of `kubectl kmoot` over `km`).

### Scripts for the binary itself

`kubectl kmoot completion <shell>` stays for people who run the binary directly. The sections
below install its scripts.

### bash

```bash
# Add to ~/.bashrc or ~/.bash_profile:
source <(kubectl kmoot completion bash)
```

To install system-wide for all users:

```bash
kubectl kmoot completion bash | sudo tee /etc/bash_completion.d/kmoot
```

### zsh

```zsh
# Add to ~/.zshrc:
source <(kubectl kmoot completion zsh)
```

If you use Oh My Zsh, save the completion file to the custom completions directory:

```zsh
kubectl kmoot completion zsh > "${fpath[1]}/_kmoot"
```

### fish

```fish
kubectl kmoot completion fish | source
# For persistence across sessions:
kubectl kmoot completion fish > ~/.config/fish/completions/kmoot.fish
```

### PowerShell

```powershell
# Add to $PROFILE:
kubectl kmoot completion powershell | Out-String | Invoke-Expression
```

---

## Common patterns

### Use a specific namespace

```bash
kubectl kmoot crew list -n my-namespace
kubectl kmoot agent list -n my-namespace
```

### Use a specific kubeconfig context

```bash
kubectl kmoot --context staging crew list
kubectl kmoot --context staging info
```

### Non-interactive scaffolding for CI

```bash
kubectl kmoot crew init my-crew --archetype kubernetes-reader \
  --members 3 \
  --no-input \
  --dir /workspace/crews
```

### Scaffold as a Helm chart

```bash
kubectl kmoot crew init my-crew --archetype kubernetes-reader --chart --display-name "My Crew" --members 2 --no-input
helm upgrade --install my-crew my-crew --namespace my-crew
```

### Preview what apply would do

```bash
kubectl kmoot apply -f my-crew/ --dry-run
```

### See the model catalog

```bash
kubectl kmoot model list
```

### Add a model to the catalog

A cluster owner adds a model to the catalog with `kubectl kmoot model add`, which writes a Model
into the namespace of the model server that offers it. On an Ollama model server the operator downloads it; for a vLLM model server,
declare what the server cannot report:

```bash
kubectl kmoot model add qwen3:14b --model-server ollama-gpu
kubectl kmoot model add qwen3-14b --model-server vllm-gpu --parameters 14B --capabilities tool-calling,reasoning
```

### Inspect the Model objects and their state

```bash
kubectl kmoot model footprint
```

### Read a PromptModule's ADL content

```bash
kubectl kmoot prompt get my-coordinator-prompt -o yaml
```

### Ask a crew a question

```bash
kubectl kmoot conversation ask homelab-pilot "what is the cluster status?" \
  -n crew-homelab-pilot
```

### Continue a conversation thread

```bash
kubectl kmoot conversation ask homelab-pilot "can you be more specific?" \
  -n crew-homelab-pilot \
  --conversation-id <id>
```

### Stop, pause, resume, delete, or take away a conversation

```bash
kubectl kmoot conversation stop homelab-pilot 6733c361 -n crew-homelab-pilot
kubectl kmoot conversation pause homelab-pilot 6733c361 -n crew-homelab-pilot
kubectl kmoot conversation resume homelab-pilot 6733c361 -n crew-homelab-pilot
kubectl kmoot conversation export homelab-pilot 6733c361 -n crew-homelab-pilot
kubectl kmoot conversation delete homelab-pilot 6733c361 -n crew-homelab-pilot
```

`stop` says what happened: `stopped`, `cancelled` (a question still waiting in the queue) and
`nothing_to_stop` exit 0; a stop the crew did not confirm, or a question the crew has just
taken, exits 1. `kubectl kmoot conversation get homelab-pilot 6733c361` shows where a conversation and
each of its turns stand, including a waiting question's place in the queue. A turn you stopped
shows as stopped, not as an answer.

`delete` asks first and prints what it erased from each store. To act on another
caller's conversation, bind the `kubemoot-conversation-controller` role and add
`--reason "<why>"`. See the [reference](../../reference/kmoot/#kubectl-kmoot-conversation-stop-pause-and-resume).

### Run a fitness suite and wait for completion

```bash
kubectl kmoot fitness run my-suite -n kubemoot
```

The command exits 1 when the suite failed its gates, its tool smoke failed, or it was
stopped, and 0 otherwise.

### Run a tier of a crew's scenarios

```bash
kubectl kmoot fitness run --tier smoke --crew my-crew -n crew-my-crew
```

`smoke`, `standard` and `full` select the crew's scenarios by the tiers the scenarios name;
see [Tiers](../../reference/crewfitnesssuite/#tiers).

### Smoke-test a single scenario

```bash
kubectl kmoot fitness run my-suite --scenario smoke-hello -n kubemoot
```

### Download a fitness suite XLSX artifact

```bash
kubectl kmoot fitness download my-suite -n kubemoot
# Downloads to my-suite.xlsx

kubectl kmoot fitness download my-suite --output-file results.xlsx -n kubemoot
```

### List fitness suites across all namespaces

```bash
kubectl kmoot fitness list -A
```

### Inline help

Every command has a `--help` flag that mirrors this reference:

```bash
kubectl kmoot --help
kubectl kmoot crew --help
kubectl kmoot crew init --help
kubectl kmoot conversation --help
kubectl kmoot fitness --help
```

---

## Related pages

- [kmoot Reference](../../reference/kmoot/) - full command and flag reference
- [kmoot - the CLI](../../ecosystem/kmoot/) - overview and ecosystem role
- [Build a Crew](../build-a-crew/) - resource-level crew authoring
- [Define Fitness Functions](../define-fitness-functions/) - fitness suite authoring
- [Develop a crew in VS Code](../../ecosystem/crewforge/develop-a-crew/) - scaffolding,
  deploying, testing, and redeploying a `--chart` crew from CrewForge instead of the
  terminal
