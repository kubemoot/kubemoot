---
title: "KubemootConfig Guide"
description: "KubemootConfig is the cluster-scoped singleton that holds default images and settings for every Kubemoot component, keeping versions out of the operator source."
weight: 5
---

## Overview

KubemootConfig is a **cluster-scoped singleton** CRD that centralizes default images and configuration for all Kubemoot components. It eliminates hardcoded image versions in the operator source code and enables GitOps-friendly version management.

Every Kubemoot controller reads from KubemootConfig via the ConfigCache - a thread-safe in-memory cache that the KubemootConfigReconciler populates on startup and updates on every change.

### Why a singleton

Image references and operator defaults live in one cluster-scoped resource instead of the
operator source, operator environment variables, or every custom resource. An image bump
is a patch to one resource: no recompile, no operator restart, no Helm upgrade, and no
chance of two namespaces running different runtime images. The scope is cluster-wide on
purpose; a per-namespace config would bring the drift back. New cluster-wide defaults
(scheduler strategy, retention windows) become new fields on the same resource rather
than new CRDs. If `default` is missing, controllers fail their first reconcile until it
exists, which is why the operator chart installs it.

## Architecture

```
KubemootConfig CR ("default")
    │
    ▼
KubemootConfigReconciler
    │
    ▼
ConfigCache (thread-safe, in-memory)
    │
    ├── RAGSourceReconciler     → indexer, queryService, doclingServe images
    ├── AgentReconciler         → agentRuntime and agentSidecar images
    ├── MCPServerReconciler     → mcpBridge image
    └── MCPGatewayReconciler    → mcpGateway image
```

The singleton must be named `default`. The operator creates it via the Helm chart on initial install.

## Spec Reference

### Images

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `images.indexer` | string | `ghcr.io/kubemoot/indexer:latest` | RAGSource indexer job image |
| `images.queryService` | string | `ghcr.io/kubemoot/query-service:latest` | RAGSource query service image |
| `images.queryServiceGo` | string | `ghcr.io/kubemoot/query-service-go:latest` | Query service image of the Go engine (`queryService.engine: go`). The operator chart stamps a pinned tag from the release |
| `images.agentRuntime` | string | `ghcr.io/kubemoot/agent-runtime:latest` | Agent deployment image |
| `images.agentSidecar` | string | `ghcr.io/kubemoot/agent-sidecar:latest` | [Moot Mesh](../../architecture/moot-mesh/) sidecar image, added to the pod of an Agent whose `spec.harness.mode` is `sidecar`. The operator chart stamps a pinned tag from the release |
| `images.harnessGoose` | string | `ghcr.io/kubemoot/harness-goose:latest` | The [goose seat](../../architecture/the-harness-seam/) image: the harness shim and the goose binary. An Agent whose `spec.harness.name` is `goose` and that names no image runs it. The operator chart stamps a pinned tag from the release |
| `images.mcpGateway` | string | `ghcr.io/kubemoot/mcp-gateway:latest` | MCPGateway deployment image |
| `images.mcpBridge` | string | `ghcr.io/kubemoot/mcp-bridge:latest` | MCP bridge sidecar image |
| `images.fitnessRunner` | string | `ghcr.io/kubemoot/fitness-runner:latest` | CrewFitness test job image |
| `images.workspaceAccess` | string | none (stamped by the operator chart) | workspace-access image. An MCPServer selects it with `spec.kubemootImage: workspaceAccess` instead of naming an image. No default: an unset value leaves such an MCPServer in `Error` rather than floating a tag |
| `images.doclingServe` | string | `quay.io/docling-project/docling-serve-cpu:latest` | Docling document converter image |

### Defaults

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `defaults.imagePullSecrets` | []LocalObjectReference | | Default pull secrets for all Kubemoot workloads |
| `defaults.embeddingModel` | string | `nomic-embed` | The name of the installation's default EmbeddingModel, which every RAGSource the operator makes on its own uses: the tool indexes of MCPGateways and the resume indexes of crews, in any namespace. The operator chart creates that EmbeddingModel in its release namespace from the value `kubemootConfig.defaultEmbeddingModel` (`create`, `name`, `model`, `dimensions`; no `serverRef`, so the catalog binds a server), and leaves this field empty to follow its `name`. Set `defaultEmbeddingModel.create: false` and this field to use an EmbeddingModel you manage. See [Which EmbeddingModel a name resolves to](../ragsource-guide/#design) |
| `defaults.agentResources` | ResourceRequirements | requests cpu `25m`, memory `96Mi`; limit memory `256Mi` (goose: `100m`/`128Mi`, limit `512Mi`) | Default resources for the agent container of every Agent. Merged per resource name over the built-in default and under the Agent's own `spec.deployment.resources` or `spec.harness.resources`. No CPU limit by default. See [Agent resources](agent.md#resources) |
| `defaults.agentRuntimeClassName` | string | | Default RuntimeClass for the pods of every Agent, for example `gvisor`. Empty means the pods set no `runtimeClassName`. An Agent's `spec.deployment.runtimeClassName` wins, and `""` there turns the default off for that Agent. Covers Agent pods only. See [Isolation](../../concepts/isolation/) |
| `defaults.otelCollectorEndpoint` | string | | Default OpenTelemetry collector for all agents. Moot Mesh sidecars and native agents export spans to it over OTLP/HTTP |

### Vector store

The installation's vector store: one PostgreSQL with the pgvector extension, which every RAGSource and every gateway's tool index uses. It is the one setting that says where vectors live; a RAGSource or an MCPGateway names no store of its own. Without it, RAGSources wait in `Pending` and MCPServer tool indexing is off.

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `vectorStore.endpoint` | string | (required) | `host[:port][/database]` of the PostgreSQL server as the operator and the pods in crew namespaces reach it. The port defaults to 5432 and the database to `vectors`. It holds no credentials: a scheme or a user is refused |
| `vectorStore.adminSecretRef` | SecretReference | (required) | The Secret with the administrator login the operator provisions with, keys `username` and `password`. Its namespace defaults to the operator's. Only the operator reads it |
| `vectorStore.sslMode` | enum | `require` | The sslmode of every Kubemoot connection to the store: `disable`, `require`, `verify-ca`, `verify-full`. The administrator's password never crosses a connection that may fall back to plain text; set `disable` only for a store on a network you trust |

The operator gives every namespace that has a RAGSource its own schema and role in the database and writes that role's login in the Secret `kubemoot-vectorstore` of the namespace (see [The vector store](../ragsource-guide/#the-vector-store)). The operator chart sets this from `kubemootConfig.vectorStore`: your own PostgreSQL (`endpoint`, `adminSecretRef`), or a CloudNativePG Cluster the chart runs (`cloudNativePG.enabled`); see [Install the operator](../../introduction/installation/#a-vector-store).

### Artifacts

Every tool result is always stored as its own file in the discussion workspace; there is no setting for it (see [The workspace](../../concepts/workspace/)). The field `artifacts.perCallArtifacts` no longer exists: a KubemootConfig already in the cluster that holds it keeps working (the API server drops the unknown field and the operator never reads it), and the chart ignores the value `artifacts.perCallArtifacts`. A client that validates strictly (`kubectl apply --validate=strict`) rejects a manifest that still sets the field, so remove it from manifests you apply yourself.

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `workspace.queryEngine` | enum | `sqlite` | The engine behind the `workspace_query` tool of the [workspace-access](../../concepts/workspace/#query-with-sql) read-ops server. `sqlite` is the default, also when the field or the whole `workspace` object is left out (the old `artifacts.queryEngine` is read when this one is not set): it runs inside the workspace-access process, so nothing is added to the image, and it answers small artifacts in milliseconds with a few MB of memory. `none` is the explicit way to turn the tool off: no query tool is offered. `duckdb` is the option for large data: it is faster on large scans, but the workspace-access image must carry the `duckdb` program, and without it the server logs why and offers no query tool. See [Query engines](../../concepts/workspace/#query-engines). The operator sets `WORKSPACE_QUERY_ENGINE` on every MCPServer that selects `spec.kubemootImage: workspaceAccess`; a server that sets the variable itself keeps its own value. For `sqlite` and `duckdb` (everything but `none`) the operator also adds a 1Gi `emptyDir` at `/kubemoot/workspace` and sets `TMPDIR` to it (see [Workspace directory](../../concepts/workspace/#workspace-directory)). The operator chart sets it from the value `workspace.queryEngine` |

### Query service

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `queryService.engine` | enum | `go` | The engine behind every RAGSource's query service: `go` (also when the field or the whole `queryService` object is left out) runs one Deployment and Service per namespace that has RAGSources, serving all of them from a registry the operator writes; `python` runs one Deployment and Service per RAGSource and stays selectable for one more release. Changing it moves every RAGSource to the other engine: the new Deployments start and `status.queryEndpoint` changes at once, and the old engine's Deployments, Services and registry are deleted for a namespace once the new ones have rolled out, so searches keep being answered during the move. The Go engine reads pgvector only, and its image is `images.queryServiceGo`. See [Query service engines](../ragsource-guide/#query-service-engines). The operator chart sets it from the value `queryService.engine` |

### Workspace

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `workspace.defaultAccess` | enum | | The workspace access (`none`, `read`, `write`, `readWrite`) of every agent whose Agent and Crew declare none. Empty leaves such an agent implicit, which keeps today's behavior. See [Agent](../../reference/agent/#specworkspaceaccess) |

### Time scale

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `timeScale` | decimal string or `auto` | `"1"` | The factor every test time gate is multiplied by, for example `"2"`, from 0.001 to 1000, or `auto` to derive it from the measured generation speeds (`timeScaleReference` over the median speed of the models the ready servers offer, kept within the same bounds; 1 with a note until a model has a measured speed). The gates are written for a reference platform; set it above 1 on a cluster with less accelerator capacity and below 1 on one with more. Fitness runs use it unless `fitness.timeScale`, a suite's or a run's own `spec.timeScale` says otherwise, and the integration tests scale their answer and model waits by it. The operator's and runtime's own safety timeouts are not scaled. The operator chart sets it from `kubemootConfig.timeScale`. See [Timing gates and the time scale](../../operating/timing-gates-and-the-time-scale/) |

| `timeScaleReference` | integer | `78` | The generation speed, in tokens per second, that a time scale of 1 stands for, used when a scale is `auto`. 78 is the median of the speeds calibration recorded on the reference platform (an RTX 5090 with 32 GB and an RTX 4090 with 24 GB) for the three models it serves: 25, 78 and 100 tokens per second. A cluster whose models generate at half this speed gets a scale of 2. The operator chart sets it from `kubemootConfig.timeScaleReference` |

### Moot

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `moot.namespacePattern` | string | `*` | The pattern a [Moot](moot.md) with no `spec.namespacePattern` of its own names its namespace by: exactly one `*` stands for the Moot's name (`moot-*` gives `moot-pilot` for a Moot named `pilot`). The result must be a valid namespace name. It is read when a Moot first takes its namespace; the Moot records the result in `status.namespace` and never recomputes it, so changing this moves no existing Moot |

### Fitness

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `fitness.timeScale` | decimal string or `auto` | unset (`"1"`) | The default time scale of fitness runs (`auto` is the scale the operator derived, as for `timeScale`): the factor every time gate of a scenario (`MAX_DURATION` and each `within N seconds`) is multiplied by, for example `"2.5"`, from 0.001 to 1000. A suite's or a run's own `spec.timeScale` wins; unset, the cluster-wide `timeScale` applies. Set it above 1 on a cluster with slow accelerators and below 1 on a fast one, so the same scenarios test fairly on either. The operator chart sets it from `kubemootConfig.fitness.timeScale`. See [Time scale](../crewfitnesssuite/#time-scale-the-same-scenarios-on-any-hardware) |

### Coordinator

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `coordinator.resumeMaxAge` | string | `30m` | With `coordinator.resume`, how old a thread's last logged event may be for a restarted coordinator to resume it, as a Go duration such as `30m` or `1h30m`. A thread older than that is closed with reason `expired`, and its request, handed again, starts a new thread. `0` or empty turns the limit off, and then a thread of any age is resumed. The chart refuses a value that is not a duration. The operator sets `KUBEMOOT_COORDINATOR_RESUME_MAX_AGE` on every coordinator Agent when `coordinator.resume` is on; an Agent that sets the variable itself in `spec.deployment.env` keeps its own value. See [Resume](../../concepts/signals-and-protocol/#resume) |
| `coordinator.lease` | bool | `false` | Opt in; leases pay off only with more than one coordinator replica. More than one coordinator replica can run, each owning the threads it holds a lease for. A replica takes a lease on a thread before it acts, renews it while the thread is open and gives it up at close; a thread whose owner stopped is taken over by another replica through resume, and a request handed to any replica finds its thread in the log. Needs `coordinator.resume` and `coordinator.eventLog`, both on by default (the chart refuses `lease` when you turned either off; a coordinator started with the variable set and no resume stays off and says so). With it on the chart creates the `kubemoot_coordinator_leases` KV bucket, the coordinator Agents may set `spec.deployment.replicas` above 1, and they roll with `RollingUpdate` instead of `Recreate`. With it off, the operator runs every coordinator Agent with one replica and the `Recreate` strategy whatever its `spec.deployment.replicas` asks for, and sets the Agent's `ReplicasLimited` status condition to say the replicas were limited to 1 because leases are off. The operator sets `KUBEMOOT_COORDINATOR_LEASE=true` on every Agent whose `discussRole` is `coordinator`, and a coordinator Agent's strategy follows the same setting; an Agent that sets the variable itself in `spec.deployment.env` keeps its own value. See [Leases and more than one replica](../../concepts/signals-and-protocol/#leases-and-more-than-one-replica) |
| `coordinator.resume` | bool | `true` | On by default, also when the field is unset. A restarted coordinator picks up the threads it had in flight: it rebuilds each from its log, reads the messages that arrived while it was down, and carries on from the last decision. Needs `coordinator.eventLog`: a realm that turns the log off must turn `resume` off too (the chart refuses `resume` without the log, and the operator treats `resume` as off while the log is off; a coordinator started with the variable set and no log stays off and says so). Run one coordinator replica unless `coordinator.lease` is on. See [Resume](../../concepts/signals-and-protocol/#resume). The operator sets `KUBEMOOT_COORDINATOR_RESUME=true` on every Agent whose `discussRole` is `coordinator`; an Agent that sets the variable itself in `spec.deployment.env` keeps its own value. The operator chart sets it from the value `coordinator.resume` |
| `coordinator.eventLog` | bool | `true` | On by default, also when the field or the whole `spec.coordinator` object is left out of a hand-written KubemootConfig. Every coordinator writes each decision it makes about a thread to the `KUBEMOOT_COORDINATOR` stream before it acts on it, keeps other coordinators off its threads, and checks the log against the thread's live state when the thread closes. See [The coordinator log](../../concepts/signals-and-protocol/#the-coordinator-log). The operator sets `KUBEMOOT_COORDINATOR_EVENT_LOG=true` on every Agent whose `discussRole` is `coordinator`; an Agent that sets the variable itself in `spec.deployment.env` keeps its own value. The operator chart sets it from the value `coordinator.eventLog`. Set it to `false` (with `coordinator.resume` false) to keep the behavior of releases before the log became the default |

## Status

| Field | Type | Description |
|-------|------|-------------|
| `ready` | bool | Configuration applied successfully |
| `lastUpdated` | Time | Last configuration update timestamp |
| `message` | string | Additional status information |
| `effectiveTimeScale` | string | The time scale in force cluster-wide: `spec.timeScale`, or the derived scale when that is `auto`. The fitness controllers and the shell test scripts read this one value |
| `autoTimeScale` | string | The scale `auto` resolves to now, whether `spec.timeScale` or a fitness override asks for it |
| `timeScaleNote` | string | What the derived scale rests on when that is more than the measured speeds: no model measured yet (the scale is 1), or the value held to the bounds |
| `conditions[]` | Condition | `Ready` (reason `ConfigLoaded`) once the operator has loaded the configuration. `SchedulerAvailable` says whether the placement service can place a model call: `True` (reason `PlacementServiceReady`) while a Ready Pod of its Deployment carries the leader label `kubemoot.ai/placement-role=leader`; `True` with reason `PlacementServiceStaleLeaderLabel` when more than one Ready Pod carries the label (the message names them; some calls get 503 until the stale one is removed); `False` with reason `PlacementServiceMissing` (no Deployment in the operator's namespace) or `PlacementServiceNotReady` (no Ready leader); `Unknown` (reason `PlacementServiceUnobserved`) when the operator cannot read the Deployments or Pods. It follows the Deployment's and the Pods' state with no timer. While it is `False`, every Crew shows `CapacityAvailable` `False` with reason `SchedulerUnavailable` |
| `release` | string | The Kubemoot release the cluster runs: the version of the operator chart, set by the operator from what the chart build stamps. `kubectl kmoot version` and the dashboard's Kubemoot components panel show it. Empty until an operator that reports it has reconciled the object |

## Example

### Reference KubemootConfig

The Helm chart creates this on install:

```yaml
apiVersion: kubemoot.ai/v1alpha1
kind: KubemootConfig
metadata:
  name: default
spec:
  images:
    indexer: "ghcr.io/kubemoot/indexer:0.3.1"
    queryService: "ghcr.io/kubemoot/query-service:0.2.0"
    agentRuntime: "ghcr.io/kubemoot/agent-runtime:0.8.5"
    mcpGateway: "ghcr.io/kubemoot/mcp-gateway:0.5.2"
    mcpBridge: "ghcr.io/kubemoot/mcp-bridge:0.4.0"
    doclingServe: "quay.io/docling-project/docling-serve-cpu:latest"
  vectorStore:
    endpoint: postgres.databases.svc:5432/vectors
    adminSecretRef:
      name: vectorstore-admin
      namespace: kubemoot-system
  defaults:
    embeddingModel: nomic-embed
```

`defaults.imagePullSecrets` is optional and empty by default: public images are published to
`ghcr.io/kubemoot` and need no pull secret. Set it only if a private mirror requires one, for
example:

```yaml
  defaults:
    imagePullSecrets:
      - name: my-registry-pull-secret
```

## Secret replication

The operator copies Secrets into crew namespaces and into the namespace of each Moot (a Moot's
namespace gets the image pull secrets as soon as it exists, before any crew is in it): image pull secrets, vector-store
credentials, and Secrets named in a crew's `kubemoot.ai/replicate-secrets` annotation. It
copies only from its own namespace plus the namespaces listed in the operator chart's
`secretReplication.allowedSourceNamespaces` value; a request to copy from any other
namespace is refused.

```yaml
secretReplication:
  allowedSourceNamespaces:
    - shared-credentials
```

## Browser access to a crew's streams

A crew's discussion gateway streams answers as server-sent events. A web page served from
another origin can read a stream only when that origin is listed in the operator chart's
`discussionGateway.allowedOrigins` value. The operator passes the list to every gateway as
the `ALLOWED_ORIGINS` environment variable (comma-separated).

```yaml
discussionGateway:
  allowedOrigins:
    - https://app.example.com
```

Each entry is an exact origin: scheme and host, with an optional port, and no path or
wildcard, and no trailing slash (other entries are ignored, and the operator and each
gateway log them). Only the event stream carries these headers. The gateway answers a listed origin with that origin
in `Access-Control-Allow-Origin` and never sends `Access-Control-Allow-Credentials`. An
origin that is not listed gets no CORS header. The default is an empty list, which sends no
CORS headers at all: pages on the gateway's own origin and clients that are not browsers
(kmoot, the dashboard's server side, curl) are not affected.

## Secret use grants

The chart value `security.secretUseGrants` installs ValidatingAdmissionPolicies that reject
an MCPServer or Agent referencing a Secret or ServiceAccount the requester holds no `use`
grant on. The grant, the rejection message and the exempt cases are in
[Secrets and tools](../../concepts/secrets-and-tools/).

| Value | Default | Meaning |
|-------|---------|---------|
| `security.secretUseGrants.enabled` | `false` | Install the policies and their bindings. Needs Kubernetes 1.30 or later. |
| `security.secretUseGrants.exemptUsers` | `[]` | User names the check skips, as the API server names them. The operator's ServiceAccount is always skipped. |
| `security.secretUseGrants.validationActions` | `["Deny"]` | `Deny` rejects. `["Audit", "Warn"]` records and warns without rejecting; use it first when rolling out. |
| `security.secretUseGrants.namespaceSelector` | `{}` | Label selector limiting the check to matching namespaces; empty means every namespace. |

## Network policies

The chart value `security.networkPolicies` makes the operator generate NetworkPolicy objects
for crew namespaces, tool servers, gateways, and the workloads that declare `spec.egress`.
It is cluster-wide: there is no per-crew switch. What is generated and what each CNI
enforces are in [Network policies](../../concepts/network-policies/).

| Value | Default | Meaning |
|-------|---------|---------|
| `security.networkPolicies.enabled` | `true` | Global switch. Off creates nothing and deletes only the objects the operator generated (label `kubemoot.ai/generated-by=network-policy`). Needs a CNI that enforces NetworkPolicy. |
| `security.networkPolicies.ingress` | `true` | The ingress set, with `enabled`. |
| `security.networkPolicies.egress.mode` | `Off` | `Off`, or `Declared` to restrict only the MCPServers and Agents that set `spec.egress`. An MCPServer with `isolatedExecution` is restricted in either mode. |
| `security.networkPolicies.cilium` | `auto` | `auto` emits CiliumNetworkPolicy objects when that kind is installed (read when the operator starts); `on` always; `off` never. |
| `security.networkPolicies.dns` | `kube-system`, `k8s-app=kube-dns` | Namespace and pod labels of cluster DNS. |
| `security.networkPolicies.metricsScraper` | none | Namespace and pod labels of the metrics scraper, admitted to the pods it scrapes. |
| `security.networkPolicies.trustedIngressNamespaces` | `[]` | Without Cilium: namespaces of the Gateway API proxy pods, admitted to the discussion gateways. |
| `security.networkPolicies.controlPlaneCIDRs` | `[]` | Without Cilium: source ranges of the API server's service proxy (`kubectl ask`), added to the API server's own addresses that the chart finds. kmoot uses a port-forward and needs no range. |
| `security.networkPolicies.discoverApiServer` | `true` | Find the API server's addresses (the `kubernetes` EndpointSlice) at install time and admit them as single-address ranges. A render without cluster access finds none. |
| `security.networkPolicies.apiServerAddresses` | `[]` | The API server's addresses, given by hand; they replace the discovery. |
| `kubemootConfig.vectorStore.cloudNativePG.operator` | `cnpg-system`, `app.kubernetes.io/name=cloudnative-pg` | Namespace and pod labels of CloudNativePG's own operator, admitted to the vector store's instances. Only with the chart-run store. |
| `security.networkPolicies.clusterCIDRs` | `[]` | Pod and service ranges that are not private addresses; the fallback for undeclared host enforcement keeps them blocked. |
| `schedulingCrew.allowedIngress` | `[]` | Namespace selectors copied to the scheduling crew's `spec.door.network.allowedIngress`, so a web server in another namespace that lists the crews can reach its discussion gateway, for example `- matchLabels: {kubernetes.io/metadata.name: homelab-pilot}`. Empty leaves the `network` key off the Crew. |
| `schedulingCrew.trustedHops` | `[]` | The scheduling crew's `spec.door.access.trustedHops`: doors that sign people in and may say who is asking, each `{name, publicKeys}`. Empty trusts no door. |
| `schedulingCrew.askers` | `{}` | The scheduling crew's `spec.door.access.askers`: the rule that decides which of those people may ask. Empty leaves it off the Moot. |
| `schedulingCrew.hashKeySecretRef` | `{}` | The scheduling crew's `spec.door.access.hashKeySecretRef`, the install's hash key Secret, needed for every asker kind but `kubernetesRBAC`. Empty leaves it off the Moot. |

## Caching

The operator keeps a thread-safe, in-memory cache of the `default` KubemootConfig's
images and defaults, shared across every controller. The cache is populated on startup
and updated whenever the `default` KubemootConfig changes; controllers read from it on
every reconciliation, so no controller needs its own watch on KubemootConfig.

## Image Version Management

### CI/CD Flow

1. CI builds a component (e.g., mcp-bridge) and pushes a versioned image tag
2. The Flux HelmRelease in your GitOps repository overrides chart defaults with specific versions
3. Helm renders KubemootConfig with the pinned versions
4. All controllers pick up the new image via ConfigCache on next reconcile

### Manual Override

After building a new image version outside of the normal CI flow, manually patch KubemootConfig:

```bash
kubectl patch kubemootconfig default --type=merge -p \
  '{"spec":{"images":{"mcpBridge":"ghcr.io/kubemoot/mcp-bridge:0.4.1"}}}'
```

### Why Not `:latest`?

Using `:latest` tags with `IfNotPresent` pull policy causes stale images - Kubernetes caches the image and never pulls a newer version even when the tag is updated. Always use versioned tags. The Flux HelmRelease values file is the correct place to pin versions.

## Troubleshooting

### Controller using wrong image

Check the KubemootConfig:
```bash
kubectl get kubemootconfig default -o yaml
```

If the values are wrong, check the Flux HelmRelease values:
```bash
kubectl get helmrelease -n flux-system kubemoot-operator -o jsonpath='{.spec.values}' | jq .
```

### imagePullSecrets not applied

KubemootConfig's `defaults.imagePullSecrets` must use the secret name that exists in the target namespace. It is empty by default, since public images pull from `ghcr.io/kubemoot` without a secret. Set it to a secret you create in each namespace only if you point `global.imageRegistry` at a private mirror.

### ConfigCache stale

The cache updates on KubemootConfig reconciliation. If a controller seems to use old values, check that the KubemootConfigReconciler is running:
```bash
kubectl logs deploy/kubemoot-operator | grep KubemootConfig
```
