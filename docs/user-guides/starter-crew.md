---
title: "The Starter Crew"
weight: 5
description: "The crew kubectl kmoot crew init scaffolds: a read-only guide to its own namespace. Install it, ask it, run its fitness suite, and change one of its rules."
---

`kubectl kmoot crew init --template kubernetes-reader` scaffolds a small, complete crew you can install on a fresh Kubemoot
cluster and talk to within minutes. It is the Kubemoot equivalent of the nginx chart
`helm create` produces: a working example you change into your own crew.

The starter crew is a read-only guide to the Kubernetes namespace it is installed into.
Ask it what is running, what is wrong, and why. It reads the namespace with real tools and
answers from what it found. It never changes anything.

[CrewForge](../../ecosystem/crewforge/) scaffolds the same crew with **Create Crew**; see
[Develop a crew in VS Code](../../ecosystem/crewforge/develop-a-crew/).

## What it contains

| Part | Detail |
|---|---|
| Specialists | A coordinator plus 1 to 5 specialists, set by `--members`. Size 1 is `workloads`; sizes 2 to 4 add `events`, `networking`, and `config` in that order; size 5 adds a `reviewer`. |
| Toolers | `workloads` (Pods, Deployments, ReplicaSets, StatefulSets, Jobs), `events` (Warning events, restarts, recent failures), `networking` (Services, endpoints, Ingresses or HTTPRoutes, NetworkPolicies), `config` (ConfigMaps, ServiceAccounts, Secret references). |
| Analyst | `reviewer` checks the answer against the data the Toolers gathered, reads their stored results when a finding holds only a pointer, and flags unsupported claims. |
| Tools | One Kubernetes MCP server in read-only mode, behind an MCPGateway. Each specialist enables only the tools for its slice. At size 5 a second server, the workspace server, lets the `reviewer` read stored results (`workspace_head`, `workspace_tail`, `workspace_grep`). |
| Workspace | Every agent that calls tools declares its [workspace access](../../concepts/workspace/#workspace-access): Toolers `write`, the `reviewer` `read`. The coordinator calls no tool and declares nothing. |
| Access | A namespaced `Role` with `get`, `list`, and `watch`, and no Secret access. |
| Prompts | ADL PromptModules, one per specialist, plus the coordinator's and the shared discussion rules. |
| Models | None of its own. Its CrewSchedulingPolicy requires a model that can call tools in every phase; mulling ranks the allowed models with `qualityBias` and triage favors the fastest. The scheduler matches that against the cluster's [model catalog](../../reference/models/#the-model-catalog). |
| Scope | By default the crew reads only its own namespace and names it in every answer. `access.clusterWide: true` widens it to the whole cluster; see [What it can read](#what-it-can-read). |
| Fitness | 3 scenarios at size 1, up to 7 at size 5. They pass on a fresh install and ground on the crew's own pods. |

Secrets are not readable at all: Kubernetes cannot grant a Secret's name without its data.
The `config` specialist names the Secrets that pod specs reference instead. Set
`access.clusterWide: true` in `values.yaml` to switch the `Role` to a `ClusterRole` and let
the crew read every namespace; it stays read-only and still has no Secret access.

## What it can read

The coordinator's `AGENT.md` has a `scope` component switched by the chart value
`access.clusterWide`.

- **`false` (default).** The crew reads only the namespace it is installed into. Answers say
  "in namespace X" and never describe "your cluster".
- **`true`.** The crew reads the whole cluster read-only, without Secrets, and names the
  namespace of each resource it reports.

Ask a namespace-scoped crew about another namespace or the whole cluster and the coordinator
says its access is limited to its namespace, that setting `access.clusterWide: true` in
`values.yaml` and redeploying widens it, and answers only what its own namespace shows. For
a bundle, scaffold as a chart with `--chart` and set the value. The scaffolded `README.md`
has the same "What it can read" section.

## Files

| File | Holds |
|---|---|
| `templates/crew.yaml` (bundle: `crew.yaml`) | The Crew, with the `kubemoot.ai/display-name` annotation, and its CrewSchedulingPolicy |
| `templates/fitness-scenarios.yaml` (bundle: `access/fitness-scenarios.yaml`) | The ConfigMap `<crew>-fitness`, built from the files in `fitness/` |
| `fitness/` | The scenario files and the suite you run yourself |

The ConfigMap is labeled `kubemoot.ai/crew: <crew>` and `kubemoot.ai/fitness-kind:
scenarios`, so the deployed crew carries its scenarios and [CrewForge](../../ecosystem/crewforge/)
can list and run them without the source. A ConfigMap starts nothing. For a bundle, apply it
with `kubectl apply -n <ns> -f access/` beside the RBAC, because `kubectl kmoot apply` takes only
`kubemoot.ai` kinds.

## Walkthrough

You need a cluster with the Kubemoot operator and a model server whose catalog has a model
that can call tools (see [Installation](../../introduction/installation/)), plus `kubectl kmoot` and
`helm` on your PATH. `kubectl kmoot model list` shows the catalog, and `kubectl kmoot crew init` warns when it
has no such model.

### 1. Create it

```bash
kubectl kmoot crew init hello --template kubernetes-reader --chart --members 1 --no-input
cd hello
```

`hello` is the crew's Kubernetes name: lowercase letters, digits, and hyphens, at most 36
characters. Add `--display-name "Hello Crew"` for the name people read; it defaults to the
Kubernetes name. For example:

```bash
kubectl kmoot crew init homelab-health-guide --template kubernetes-reader --display-name "Homelab Health Guide"
```

`--members 5` scaffolds the full crew. The chart's `README.md` repeats these steps.

### 2. Install it

A Moot owns the namespace, so create it first and wait for the operator to report the namespace.
`kubectl kmoot crew init` wrote `hello-moot.yaml` beside the crew's directory; skip the create when a Moot named
`hello` already exists:

```bash
kubectl get moot hello >/dev/null 2>&1 || kubectl create -f ../hello-moot.yaml
kubectl wait --for=jsonpath='{.status.namespace}'=hello moot/hello --timeout=2m
helm upgrade --install hello . --namespace hello
kubectl kmoot crew get hello -n hello      # wait for Ready
```

The prompts name no namespace: Kubemoot tells each agent the namespace it runs in (see
[the turn context line](../../concepts/agent-context/#the-turn-context-line)), so the same
chart installs into any namespace.

### 3. Ask it something

```bash
kubectl kmoot conversation ask hello "List the pods in this namespace and their status." -n hello
```

A crew's door requires a verified identity, and `kubectl kmoot` presents your kubeconfig's bearer token. A kubeconfig that signs in with a client certificate (a kind cluster's) has none: pass `--token-service-account NAMESPACE/NAME` for a ServiceAccount you may create tokens for, or set `spec.door.access.allowAnonymous: true` on the crew for a local try-out.

The answer names the crew's own pods. Check it with `kubectl get pods -n hello`. Ask
the crew to delete something and it declines: it is read-only by its prompts and by its
`Role`.

### 4. Run its fitness suite

```bash
kubectl kmoot fitness run -f fitness/fitness.yaml -n hello
kubectl kmoot fitness get hello-starter -n hello
```

Each scenario asks a question whose answer the namespace itself proves. The suite sits
outside `templates/`, so installing the chart never starts a run. Delete the suite before
running it again:

```bash
kubectl delete crewfitnesssuite hello-starter -n hello
```

### 5. Change one rule and ask again

The crew's behavior is the ADL in the markdown files under `prompts/` (rendered into
`templates/promptmodules.yaml`). In the coordinator's `AGENT.md`, which shapes its answer, add one rule:

```text
ALWAYS end with a one-line summary that starts "In short:"
```

Apply it and let the operator roll the agents:

```bash
helm upgrade --install hello . --namespace hello
```

Ask the same question again. The answer now ends with that line. A rule in a specialist's
PromptModule changes what that specialist gathers and reports in the same way; see
[Write Agents and ADL](../write-agents-and-adl/).

## Known limits

- A bundle's `access/rbac.yaml` names the namespace in its RoleBinding, so a bundle is
  bound to the namespace it was scaffolded for until you change the `namespace:` of the RoleBinding subject. Its prompts
  name no namespace.
- The workspace server reads NATS at the address in the chart value `nats.url`, which
  defaults to where the quickstart installs NATS; set it when NATS runs elsewhere.

## Next

- [Compose a Crew](../compose-a-crew/) - the design decisions behind the lineup.
- [Build a Crew](../build-a-crew/) - the resources a crew is made of.
- [Define Fitness Functions](../define-fitness-functions/) - write scenarios of your own.
- [kmoot reference](../../reference/kmoot/#kubectl-kmoot-crew-init) - every `kubectl kmoot crew init` flag.
