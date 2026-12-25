---
title: "Install the Operator"
weight: 50
description: "Prerequisites and the Helm install of the Kubemoot operator; other components install separately."
---

This page installs the **Kubemoot operator**: what a cluster needs before it runs, and
how to install it on your own cluster - the accelerator-backed deployment Kubemoot is
built for. If you want to try the protocol first without an accelerator, the
[Quickstart](../install/) runs a smaller CPU-only trial with `kubectl kmoot install` and its
own limits, described below. To see where the operator, the model server, and your
machines sit in a cluster before you start, read
[How the Pieces Fit Together](../how-the-pieces-fit-together/).

The operator is one part of the ecosystem. The others install separately, each from
its own page:

- **kmoot**, the command-line tool: [install it from the release](https://github.com/kubemoot/kmoot#install)
  (the README holds the commands, with checksum and signature verification for Linux,
  macOS, and Windows), then see the [kmoot User Guide](../../user-guides/kmoot/).
- **Crews**, packaged as Helm charts, including the reference crew:
  [Crews](../../ecosystem/crews/) and [Pilot](../../ecosystem/pilot/).
- **CrewForge**, the VS Code extension: [CrewForge](../../ecosystem/crewforge/).
- **Integrations** that reach a crew from elsewhere, such as Claude Code:
  [Integrations](../../integrations/).

## Prerequisites

- **`amd64` (x86-64) nodes.** `amd64` is the processor family of Intel and AMD PCs;
  `arm64` is the family of the Raspberry Pi and Apple silicon. Kubemoot's release images
  are `amd64` only today, so on an `arm64` node the image pulls but the
  container does not start: the pod shows `Error` or `CrashLoopBackOff`, and its log
  (`kubectl logs`) says `exec format error`. The [Roadmap](../roadmap/#images-for-arm64) tracks `arm64` images.
- **A Kubernetes cluster** (Kubernetes 1.35 or later) and `kubectl` configured against it. Cluster-admin
  is required for the initial install, since Kubemoot installs CRDs and cluster-scoped
  RBAC.
- **Helm** (v3.8+, for OCI charts). The operator ships only as a Helm chart.
- **A model server** - at least one inference server on an accelerator that serves the
  models your crew will use. vLLM is the default engine: a moot sends
  overlapping calls to the same model, and vLLM served those faster than Ollama in the
  [measured results](../../concepts/choosing-a-model/#measured-results). Install it with
  the `kubemoot-vllm` chart, as [Install a model server](#install-a-model-server) below
  shows. [Ollama](https://ollama.com/) stays supported, and is the engine of the
  [Quickstart](../install/). A crew composes capability from several small models, so a
  single modest accelerator is enough to start. The accelerator must be visible to the
  worker node, on bare metal or passed through to a VM (see
  [GPU Worker Nodes](../../operating/gpu-worker-nodes/)).
- **NATS JetStream** - the message bus crews deliberate over. It can run in-cluster;
  the operator publishes discussion and event traffic to it. Install it with the
  official [NATS Helm chart](https://docs.nats.io/running-a-nats-service/nats-kubernetes)
  with JetStream enabled, in operator mode with the full resolver: the operator signs one
  account for each namespace, so the server must trust the operator before it starts. Run
  `bus-init` once and give its output to helm (see [The bus](../../operating/bus-accounts/)); the
  [Quickstart](../install/) does it for you. NATS is where Kubemoot's data lives, so its storage
  (large enough for the storage caps of every account together), encryption and backups are your
  decisions: see [Data ownership](../../operating/data-ownership/).
- **A vector store (PostgreSQL with pgvector)** - only if a crew uses RAG knowledge sources.
  Not required for a discussion-only crew. It is an installation setting: one PostgreSQL, and
  the operator gives every namespace its own schema and role in it (see
  [A vector store](#a-vector-store)). Bring your own, or let the chart run one as a
  [CloudNativePG](https://cloudnative-pg.io/) Cluster, which you install first, like NATS.

## CPU trial vs. accelerator deployment

Kubemoot does not require an accelerator to run. The [Quickstart](../install/) runs on a
node with 2 CPUs and 10 GB free and no accelerator, on Ollama, and its
[CPU trial profile](../install-reference/#the-cpu-trial-profile) table lists what differs from an
accelerator deployment: smaller models, a smaller crew, and slower answers. The rest of
this page installs the accelerator-backed profile, on vLLM.

`kubectl kmoot install` reads your kubeconfig and asks whether to install into a new
[kind](https://kind.sigs.k8s.io/) cluster or one of your existing contexts, checks the context
before it changes anything, and has a matching [`kubectl kmoot uninstall`](../install/#uninstall) that removes
exactly what it installed. This page's install is yours to run and to remove with Helm, and
the quickstart's checks (Kubernetes 1.35 or later, a default StorageClass, permission to create
CRDs and namespaces) are a fair list of what your cluster needs for it too.


## Install a model server

Install the model server before the operator, because the operator is pointed at it. vLLM
is the default engine. The `kubemoot-vllm` chart installs it as plain
Kubernetes objects: one pod on one accelerator that runs a vLLM server for each model you
list, a Service with a port per model, and a volume for the weights. Describe the pod, the
volume, and the models in a values file (the full set of values, with the node and memory
requirements, is in [Run vLLM on a GPU node](../../operating/gpu-worker-nodes/#run-vllm-on-a-gpu-node)):

```bash
helm install kubemoot-vllm oci://ghcr.io/kubemoot/charts/kubemoot-vllm \
  --namespace vllm --create-namespace -f values.yaml
```

Each model's `parameters` and `capabilities` go in those values, because vLLM cannot
report them. The chart publishes them on its Service, and the operator reads them into the
cluster's model catalog, so no Model object is needed. The first start downloads the
weights and compiles each model, which takes minutes.

Ollama is the alternative, and the engine the quickstart uses. It suits CPU-only and
small setups, and hosts without the memory to park vLLM weights. Deploy it as an ordinary
workload, for example with the community
[Ollama Helm chart](https://github.com/otwld/ollama-helm), and point the operator at its
Service as shown next.

## A model server on your own machine

A laptop or workstation often already runs a model server, Ollama most often, on its own
accelerator. A cluster that runs on the same machine (a [kind](https://kind.sigs.k8s.io/) cluster
in Docker) can use it: register the server's address in the operator's `modelServers` value
(see [Point the operator at your model server](#point-the-operator-at-your-model-server)), and
the scheduler places model calls on it like any other server. Nothing runs the server for you:
Kubemoot registers a server you started and never installs, starts, upgrades or removes one.

Three things decide whether it works:

- **The server must listen beyond localhost.** A server bound to `127.0.0.1` answers on your
  machine and refuses the cluster. Ollama listens everywhere when `OLLAMA_HOST=0.0.0.0` is set; vLLM
  needs `--host 0.0.0.0`. Allow the port from Docker's network if a firewall is on.
- **The cluster needs the machine's address.** With Docker Desktop (macOS, and Windows with its WSL
  integration) the name `host.docker.internal` reaches the machine. With Docker Engine on Linux
  (and inside WSL) use the gateway of the `kind` network:
  `docker network inspect kind -f '{{range .IPAM.Config}}{{.Gateway}} {{end}}'`. Check it from
  inside the cluster before you install: `docker exec <cluster>-control-plane curl -s http://<address>:11434/api/tags`.
- **A vLLM server must run in sleep mode** (`--enable-sleep-mode`, with the environment variable
  `VLLM_SERVER_DEV_MODE=1`), so that Kubemoot can share the accelerator between models.

An Ollama on your machine is registered like this (the values file of
[Install the operator](#install-the-operator)); Kubemoot downloads any listed model the server
lacks, so list only models you want on it:

```yaml
modelServers:
  - name: host-ollama
    type: ollama
    endpoint: http://host.docker.internal:11434   # or http://<kind network gateway>:11434
    memoryMiB: 8192        # the memory the scheduler may spend on models; set it to your accelerator's
    models:
      - model: granite4.1:3b
```

and a vLLM, which serves one model per port, like this:

```yaml
modelServers:
  - name: host-vllm
    type: vllm
    servers:
      - model: Qwen/Qwen3-8B        # the served model name
        endpoint: http://host.docker.internal:8000
```

The [Quickstart](../install/) looks for a server on your machine: `kubectl kmoot install` checks
`localhost:11434` for Ollama and `localhost:8000` for a vLLM or another OpenAI-compatible server,
names what it finds and the models on it, and registers it as the `ollama-host` or `vllm-host`
ModelServer. With none found it installs a small CPU Ollama inside the cluster, which is slow, and says
so. `--model-server host` or `--model-server cpu` answers the question up front. To wire a server
by hand instead, make a kind cluster, install NATS, CloudNativePG and the operator as this page
shows, with the values above, and apply the starter crew.

### Per operating system

What a machine needs to run the Quickstart, and to run it against a model server of your own.
`kubectl kmoot install` needs **10 GB** of free memory with the CPU model in the cluster, and **3 GB** when a
model server on the machine does the inference ([how that was measured](https://github.com/kubemoot/kubemoot/blob/main/quickstart/README.md#how-much-memory-it-needs)).
It checks this before it changes anything, and stops with a message like this one:

```
Memory: 6.2 GiB free, but the install needs at least 9.0 GiB with the CPU model. Nothing was changed.
  Close other applications, or install Ollama on this machine and run kubectl kmoot install again.
```

{{< tabpane text=true >}}
{{% tab header="Linux" %}}
**Prerequisites.** Docker Engine (or Podman), [kind](https://kind.sigs.k8s.io/), `kubectl`, `helm`,
and `amd64` hardware. `kubectl kmoot` comes from the download script on the [Quickstart](../install/) page.

**Memory.** `kubectl kmoot install` reads `MemAvailable` from `/proc/meminfo` (`free -m` shows it in the
`available` column) and needs 10 GB of it with the CPU model, 3 GB with a model server on the machine.

**Ollama.** Install it from [ollama.com](https://ollama.com/download), then listen on all
interfaces: `OLLAMA_HOST=0.0.0.0 ollama serve` (with the systemd service, add
`Environment="OLLAMA_HOST=0.0.0.0"` through `systemctl edit ollama`). Pull a small model, for
example `ollama pull granite4.1:3b`. The cluster reaches it at the `kind` network's gateway address.

**vLLM.** Start it with sleep mode on all interfaces, for example
`VLLM_SERVER_DEV_MODE=1 vllm serve Qwen/Qwen3-8B --enable-sleep-mode --host 0.0.0.0 --port 8000`.
It needs a supported accelerator and its drivers on the host; see the
[vLLM documentation](https://docs.vllm.ai/).
{{% /tab %}}
{{% tab header="macOS" %}}
**Prerequisites.** [Docker Desktop](https://www.docker.com/products/docker-desktop/) (the kind node
runs inside its VM), kind, `kubectl` and `helm`. Kubemoot's images are `amd64` only, so
on Apple silicon they run under emulation or fail to start; see the [Roadmap](../roadmap/#images-for-arm64).

**Memory.** `kubectl kmoot install` sums the free, inactive and speculative pages of `vm_stat` and needs 10 GB with the CPU model
(3 GB with a host model server). It also checks the container engine's own limit; set Docker Desktop's VM to at least
that much under Settings > Resources > Memory.

**Ollama.** Install the [Ollama app](https://ollama.com/download) (it uses the Apple GPU). The app
listens on localhost only; to let the cluster in, run `launchctl setenv OLLAMA_HOST 0.0.0.0` and
restart the app, or start the server yourself with `OLLAMA_HOST=0.0.0.0 ollama serve`. The cluster
reaches it as `host.docker.internal`.

**vLLM.** vLLM targets NVIDIA and AMD accelerators and does not use a Mac's GPU, so on a Mac use
Ollama.
{{% /tab %}}
{{% tab header="Windows with WSL" %}}
**Prerequisites.** Windows with WSL 2 and a Linux distribution, and everything below run inside that
distribution: Docker (Docker Desktop with its WSL integration, or Docker Engine in the distribution),
kind, `kubectl`, `helm`. The Windows command line is not supported.

**Memory.** Inside WSL the limit that counts is the WSL VM's, which Windows sets to part of your
RAM. `kubectl kmoot install` reads it from `/proc/meminfo` and needs 10 GB with the CPU model. To raise
it, create `%UserProfile%\.wslconfig` in Windows with

```
[wsl2]
memory=12GB
```

then run `wsl --shutdown` in Windows and open WSL again.

**Ollama.** Run Ollama inside WSL, the same as on Linux (`OLLAMA_HOST=0.0.0.0 ollama serve`), so the
cluster reaches it by the `kind` network's gateway address. An Ollama installed on the Windows side
is a different machine from the cluster's point of view and is not covered here.

**vLLM.** Run it inside WSL with an NVIDIA accelerator that WSL can use, as on Linux.
{{% /tab %}}
{{< /tabpane >}}

## Install the operator

The operator ships as the `kubemoot-operator` Helm chart. The chart installs the CRDs,
the controller deployment, and its RBAC.

```bash
helm upgrade --install kubemoot-operator \
  <chart-reference> \
  --namespace kubemoot --create-namespace
```

Replace `<chart-reference>` with the chart source. From a checkout of the repository
you can install the bundled chart directly:

```bash
helm upgrade --install kubemoot-operator \
  operator/chart/kubemoot-operator \
  --namespace kubemoot --create-namespace
```

The published chart is `oci://ghcr.io/kubemoot/charts/kubemoot-operator`; pass it as
the chart reference with `--version` for a specific release.

### Point the operator at your model server

The chart's `modelServers` value is empty, because a chart cannot point at a server that
does not exist. Once your model server is up, list it in a values file. For the vLLM
release installed above:

```yaml
# values.yaml for kubemoot-operator
modelServers:
  - name: vllm-gpu
    type: vllm
    serviceRef: {name: kubemoot-vllm, namespace: vllm}
```

For Ollama, name the endpoint and the models the cluster should have; Kubemoot downloads
each one the server lacks:

```yaml
modelServers:
  - name: ollama-gpu
    type: ollama
    endpoint: http://ollama.ollama:11434
    models:
      - model: qwen3:14b
```

Pass the file with `--values values.yaml` to the `helm upgrade --install` above. The chart
creates a `ModelServer` for each entry, and a `Model` in the operator's namespace for each
`models` entry. Crews ship no Models: they select from this catalog by label, so changing
the engine or adding a server changes the catalog and no crew.

### The placement service

The placement service is the one writer that decides where each model call runs. It
picks the model and the accelerator at the moment of the call and owns the call
tickets. Every install runs it and every agent places each model call through it, so
the chart has no value that turns it off: an install without it would place no call.
The chart sets `KUBEMOOT_PLACEMENT_SERVICE_URL` on each agent runtime, and the address
reaches each [Moot Mesh sidecar](../../architecture/moot-mesh/) as `placement.serviceURL`
in the agent's contract.

The service runs two replicas by default. Replicas elect a leader through NATS and both are Ready:
the leader labels its own Pod `kubemoot.ai/placement-role=leader` and the Service routes only to the
labelled Pod, so the second replica is a standby that takes over within the lease. To label its Pod the
service holds a namespaced Role that grants `get`, `list` and `patch` on `pods`, nothing else. On a cluster that
serves `ValidatingAdmissionPolicy` (Kubernetes 1.30 and later) the chart adds a policy and binding that
let the service change only the role label of placement service Pods; on an older cluster the chart renders
without them and the Role alone applies. The pair means a
node drain or a rollout (the PodDisruptionBudget lets one pod go) never takes placement down.
A single replica places too, but placement stops while its pod is replaced; the quickstart runs
one on a laptop:

```yaml
placementService:
  replicaCount: 1    # one leader, no standby
```

`placementService.url` overrides the address agents call; empty means the in-cluster
Service on port 8080. With `kubemootConfig.create: false` the KubemootConfig is yours and the
chart cannot point agents at the service for you, so the render fails unless you set
`placementService.url`; set the same URL in your KubemootConfig at
`spec.defaults.scheduler.placementService` with `enabled: true`. The KubemootConfig reports the service in its `SchedulerAvailable`
condition, and each Crew shows `CapacityAvailable` False with reason `SchedulerUnavailable`
while it is False:

```bash
kubectl get kubemootconfig default -o jsonpath='{.status.conditions[?(@.type=="SchedulerAvailable")]}'
```

### Optional: the coordinator log, and how long discussions are kept

Two sets of chart values concern what the coordinators and the discussion stream keep. The coordinator
log and resume are on by default; leases and the stream limits keep the behavior Kubemoot has always had.

```yaml
coordinator:
  eventLog: true       # each coordinator writes its decisions to a log before acting on them
  resume: true         # a restarted coordinator picks up its threads from that log (needs eventLog; one replica)
  resumeMaxAge: 30m    # a thread idle longer than this is closed, not resumed; 0 for no limit
  lease: false         # opt in: true lets more than one coordinator replica run (needs eventLog and resume)

nats:
  streams:
    discuss:           # the stream each crew's discussion messages travel on (every crew has its own)
      maxMessages: 5000   # messages kept by a crew's stream; -1 for no limit
      maxAge: 24h         # how long a message is kept
      maxBytes: 128MiB    # for example 256MiB; the cap of a namespace counts it
```

`coordinator.eventLog` and `coordinator.resume` are on by default: a restarted coordinator picks up
its threads where it left them. To keep the behavior of earlier releases, set both to `false`; the
chart refuses `resume` with the log off, so a release that turns the log off turns resume off too.
They are described in [The coordinator log](../../concepts/signals-and-protocol/#the-coordinator-log),
which also says how to size the stream values. `coordinator.lease` is described in
[Leases and more than one replica](../../concepts/signals-and-protocol/#leases-and-more-than-one-replica):
turn it on, then set `spec.deployment.replicas: 2` on a crew's coordinator Agent for a coordinator that
survives a node loss or a rolling update without losing the discussions in flight. With it off, the
operator runs every coordinator Agent with exactly one replica and the `Recreate` strategy, whatever
`spec.deployment.replicas` asks for, and says so in the Agent's `ReplicasLimited` status condition. The operator applies `nats.streams.discuss.*` to a crew's stream when it creates it and brings
an existing stream to them on every reconcile.

### Moots, their namespaces and who may delete one

A [Moot](../../reference/moot/) is cluster scoped and owns the namespace its `spec.namespacePattern` names; the operator creates the namespace and deletes it with the Moot. The operator's ClusterRole may create, update and delete namespaces for that, and it deletes only a namespace that carries both `app.kubernetes.io/managed-by: kubemoot` and `kubemoot.ai/moot: <the Moot's name>` (set when it creates or adopts one), never a system namespace or its own. The install-wide default of the pattern is `moot.namespacePattern` in KubemootConfig (`*`: the namespace is the Moot's name).

Deleting a project is RBAC on its Moot. To let a person or group delete one project, have the chart render a "Moot owner" ClusterRole (`get`, `update` and `delete` on that one Moot by `resourceNames`) and bind it, with `subjects` here or with your own ClusterRoleBinding:

```yaml
mootOwners:
  - moot: pilot
    subjects:
      - {kind: Group, name: "oidc:pilot-owners", apiGroup: rbac.authorization.k8s.io}
```

People need no cluster-wide grant on `moots`: they list the Moots they may see through the [reports API](../../operating/dashboard/#the-aggregated-report-api), which returns only the Moots whose namespace they may `get crews` in. Deleting a Moot deletes its crews, its data and its namespace, so grant `delete` on a Moot as you would on a namespace.

### Moot pool limits and the ephemeral crew policy

A Moot's `spec.crews` limits are read against the namespace's `ResourceQuota`: the operator reports `status.pool.podsRemaining` and refuses a formation that needs more pods than the quota leaves. Apply a `ResourceQuota` that covers `pods` to a namespace whose Moot forms crews. The chart installs a `ValidatingAdmissionPolicy` (`kubemoot-ephemeral-crews`, `failurePolicy: Fail`) that lets only the operator create or change an ephemeral Crew. It needs Kubernetes 1.30 or later and is rendered only where the cluster serves `ValidatingAdmissionPolicy`; on an older cluster it is skipped and a person can write an ephemeral Crew past the pool.

### A vector store

RAGSources and the gateway tool index keep their vectors in one PostgreSQL with the
[pgvector](https://github.com/pgvector/pgvector) extension. The store belongs to the installation:
crews never name a database. Pick one of two ways in your values.

**Bring your own.** Give the operator the server and an administrator login. The operator
makes one schema and one role for every namespace that has a RAGSource, and writes the role's login in a Secret
in that namespace; it drops them with the namespace's last RAGSource.

```yaml
kubemootConfig:
  vectorStore:
    endpoint: postgres.databases.svc:5432/vectors   # host[:port][/database], no credentials
    sslMode: require                                # the default; disable only on a network you trust
    adminSecretRef:
      name: vectorstore-admin                       # keys: username, password
      namespace: kubemoot-system                    # default: the operator's namespace
```

The database must exist, allow `CREATE EXTENSION` for the administrator, and be dedicated to
Kubemoot: the operator closes the `public` schema to new objects. When it provisions a namespace
the operator creates the extensions the indexer and the query services need, `vector`, `hstore` and
`uuid-ossp`, in the `public` schema. A namespace's role never holds `CREATE` on the database (nor
`SUPERUSER`, `CREATEDB` or `CREATEROLE`), so the extensions are the operator's to create; a database
that does not offer all three fails the namespace's provisioning with the extension's name. The operator
grants each namespace's role `CONNECT` on the database by name, so the database may be closed to everyone
else (CloudNativePG 1.31 and later close the ones they make); the administrator must own the database, or
be a superuser, to grant it.

**Let the chart run it.** Install the [CloudNativePG](https://cloudnative-pg.io/) operator first, then:

```yaml
kubemootConfig:
  vectorStore:
    cloudNativePG:
      enabled: true
      instances: 1          # 3 for a store that survives a node
      storage:
        size: 10Gi
```

The chart renders a CloudNativePG `Cluster` named `kubemoot-vectors` with the pgvector extension, only when the
cluster serves the `postgresql.cnpg.io` API, and points the operator at its read-write Service and
superuser Secret. The extension is mounted as an image volume: that needs Kubernetes 1.35 or later and
containerd 2.1 or CRI-O 1.31 or later (PostgreSQL 18). The chart pins both images by digest. Backups,
replicas beyond `instances` and storage classes are CloudNativePG's to configure; the chart sets none of them. With one instance (the default) the chart turns CloudNativePG's disruption budget off, so draining the node evicts the store's pod: retrieval is down until the pod runs again, and the data stays on its volume. With two or more instances the budget stays.
With `security.networkPolicies` on, the Cluster admits PostgreSQL only from Kubemoot's pods (see
[Network policies](../../concepts/network-policies/#the-vector-store)).

### Optional: TLS and credentials for NATS

If your NATS server speaks TLS, point `nats.url` at it and give the chart the Secrets that hold the CA bundle and an optional client certificate. Every component that dials NATS reads them, and the operator passes them to the agents, gateways and jobs it creates. The credentials are not set here: the operator makes them (see [The bus](../../operating/bus-accounts/)):

```yaml
nats:
  url: "tls://nats.nats.svc.cluster.local:4222"
  tls:
    caSecret: nats-ca          # key ca.crt, or set nats.tls.caKey
    clientSecret: nats-client  # optional, for mutual TLS (tls.crt and tls.key)
```

Both are off by default. The names every component reads, what each component covers and what it does not are in [Connecting to NATS with TLS and credentials](../../operating/nats-connection/). To encrypt what NATS stores, see [Encryption at rest](../../operating/data-ownership/#encryption-at-rest).

### Choose the install mode: demo or production

One value, `global.mode`, sets a group of security defaults. `demo` (the default) is for the quickstart and a first install: easy to start, with the installer holding the audited cross-person roles, a Moot that accepts anonymous callers and a dashboard readable without signing in. `production` is the hardened profile: those grants ship unbound, callers must identify themselves, and NATS's monitoring port and the model servers get network policies. Every setting stays overridable on its own, and an explicit value wins over the mode.

```bash
helm upgrade --install kubemoot-operator \
  oci://ghcr.io/kubemoot/charts/kubemoot-operator \
  --namespace kubemoot --create-namespace \
  --set global.mode=production
```

[The hardened production profile](../../operating/hardened-production-profile/) lists each default, what it costs and how to grant a person the access they need.

### Optional: the dashboard

The operator chart carries the [dashboard](../../operating/dashboard/) as an optional
subchart. It is off by default, and anonymous read-only viewing follows [the install mode](../../operating/hardened-production-profile/) (on in `demo`, off in `production`). You sign in to the dashboard with a Kubernetes token and it acts as
you, so your own RBAC decides what it shows and what you can change. To install it with the operator:

```bash
helm upgrade --install kubemoot-operator \
  oci://ghcr.io/kubemoot/charts/kubemoot-operator \
  --namespace kubemoot --create-namespace \
  --set dashboard.enabled=true
```

It has no route; reach it with `kubectl port-forward`, as the
[dashboard page](../../operating/dashboard/) shows. The dashboard chart is also published
by itself if you prefer a separate release.

### Optional: metrics and Grafana dashboards

Prometheus and Grafana are a recommended add-on, not a prerequisite. If your cluster
runs the Prometheus Operator, the operator chart creates PodMonitors for Kubemoot's
metrics, and it installs Grafana dashboards for them. Both are values of the same
chart, and [Observability](../../operating/observability/) covers the labels your
Prometheus selects on, how to see the live list of metrics, and how to load the
dashboards into your Grafana.

### Memory and CPU of the operator and its Go components

The operator, the crew liaison and accelerator-mcp are Go programs, and their chart defaults
are small: the operator asks for 25m CPU and 160Mi and may use up to 384Mi, the liaison asks
for 5m and 48Mi (limit 128Mi), and accelerator-mcp asks for 10m and 32Mi (limit 128Mi). All
three are Burstable: the memory request is close to what they use, so under node pressure the
kubelet evicts pods that use more than they asked for before it reaches these. The operator and
accelerator-mcp have no CPU limit, because their start-up work is a short burst that a limit
only slows; the liaison keeps one.

The operator keeps a cache of every kind it watches, so its memory grows with the number of
crews and other objects in the cluster. On a large cluster raise `resources.requests.memory`
and `resources.limits.memory` together; the container is killed when it passes the limit.

The chart also sets `GOMEMLIMIT` on these three to `goMemLimitPercent` of the memory limit, so
the Go garbage collector works harder as the container nears the limit instead of the kernel
killing it. The value is a whole number from 0 to 100 (anything else fails the render); 0 sets
none. 90 is a starting point: a lower number leaves more room for memory outside the Go heap
and collects more often, which costs CPU. `GOMEMLIMIT` covers only the Go heap and runtime, not
memory a container takes from outside them, so the rest of the limit is that room. It is computed only from a limit written as whole `Mi` or `Gi` (`1500M` or
`1.5Gi` get none).

Without a CPU limit, a Go program sizes its threads to the node's cores rather than to a quota.
If a namespace ResourceQuota or LimitRange requires `limits.cpu`, set `resources.limits.cpu`
(and `acceleratorMcp.resources.limits.cpu`) yourself; the chart renders no `limits.cpu` key
otherwise. The operator, the liaison and accelerator-mcp are the only Go components the chart
installs itself; the discussion gateways, bridges and sidecars are built by the operator, not
by this chart.

### Optional: GitOps with Flux

If you already manage your cluster with GitOps, you can skip the `helm` command above.
In a GitOps setup the operator is reconciled from the chart by a Flux `HelmRelease`
pointed at an `OCIRepository`, rather than installed imperatively. Set
`install.crds: Create` and `upgrade.crds: CreateReplace` so CRDs are managed with the
release. This is how the reference deployment runs Kubemoot.

Helm never upgrades the CRDs in a chart's `crds/` directory, so a plain `helm upgrade` leaves them as installed. Apply the chart's CRDs first with `helm show crds <chart-reference> | kubectl apply --server-side -f -`: an upgrade must apply every CRD of the release, among them `CrewArchetype`, which the operator needs to run any crew.

## Uninstall

```bash
helm uninstall kubemoot-operator --namespace kubemoot
```

The chart runs a pre-delete hook Job (`kubemoot-operator-uninstall`) while the operator is still running. The
Job finds every kubemoot.ai kind through the API (`kubectl api-resources --api-group=kubemoot.ai`), deletes every
object of each kind, in every namespace and at cluster scope, and waits until none is left. Only the operator
removes the finalizers of an EmbeddingModel, a Crew or a Moot, so without this step Helm would delete the
operator at the same moment and the objects, their namespaces and the CRDs would wait forever. The Job ends
when the objects are gone, not after a set time. A `get` that fails is never read as "nothing left": the Job keeps
waiting and, at its deadline, says the API could not be read. Its ServiceAccount and ClusterRole are hook
resources too, created before the Job and removed after it, and they may only get, list and delete kubemoot.ai
objects (no Secrets). The Job runs as non-root with a read-only root filesystem.

The hook runs only on uninstall: every one of its objects is annotated exactly `helm.sh/hook: pre-delete`, so
an install or an upgrade never runs it. Deleting a Moot also deletes the namespace it created
([Moots, their namespaces and who may delete one](#moots-their-namespaces-and-who-may-delete-one)), and that
includes its crews. Helm does not remove the CRDs in the chart's `crds/` directory. Delete them yourself when
you want them gone: `kubectl get crd -o name | grep '\.kubemoot\.ai$' | xargs kubectl delete`.

**The vector store.** The operator keeps a Secret named `kubemoot-vectorstore` in each namespace that uses the vector
store, and a finalizer on it holds the Secret until the operator has dropped the namespace's schema and role. The last
RAGSource or EmbeddingModel of a namespace therefore stays until that drop is done, and the uninstall waits for it. If
the vector store is down, that deletion waits until the store answers again. To get out of it by hand, with the store
gone for good, remove the finalizer of the Secret:
`kubectl patch secret kubemoot-vectorstore -n NAMESPACE --type=merge -p '{"metadata":{"finalizers":null}}'`. The
schema of that namespace then stays in the store.

**Flux** runs Helm's own uninstall, so the hook runs. **Argo CD** maps `helm.sh/hook: pre-delete` to its PreDelete
hook, which [runs only when the whole Application is deleted](https://argo-cd.readthedocs.io/en/stable/user-guide/sync-waves/)
and holds the deletion until it succeeds (Argo CD's [Helm documentation](https://argo-cd.readthedocs.io/en/stable/user-guide/helm/)
lists the mapping). Argo CD ignores every Helm hook of an Application that also defines Argo CD hooks of its own; in
that case set `uninstallCleanup.enabled=false` and delete the kubemoot.ai objects yourself before you delete the Application.

Values (`uninstallCleanup` in `values.yaml`):

- `uninstallCleanup.enabled` (default `true`): set it to `false` to skip the hook. Then delete the
  kubemoot.ai objects yourself, with the operator running, before you uninstall.
- `uninstallCleanup.timeoutSeconds` (default `240`): a safety net for an operator that is not running. The Job's
  own deadline is this plus 30 seconds, below Helm's default `--timeout` of 5 minutes. When you raise the value,
  raise `helm uninstall --timeout` above it too (and the same setting of your Flux `HelmRelease`).

### When the operator is not running

If the operator is down (a crash loop, a scale to zero), nothing can remove the finalizers. After
`uninstallCleanup.timeoutSeconds` the Job fails, and `helm uninstall` fails with it, so nothing hangs. The
Job's log names every object left and its finalizers:

```bash
kubectl -n kubemoot logs job/kubemoot-operator-uninstall
```

Fix the operator and run `helm uninstall` again, or clear the finalizers by hand and uninstall
without the hook:

```bash
kubectl patch <kind> <name> [-n <namespace>] --type=merge -p '{"metadata":{"finalizers":null}}'
helm uninstall kubemoot-operator --namespace kubemoot --no-hooks
```

A failed hook keeps its Job so you can read its log, and removes its ClusterRole and binding, so no cluster-wide
delete access outlives the uninstall. Remove the failed Job and its ServiceAccount when you are done with the log
(a later `helm uninstall` replaces them on its own):

```bash
kubectl -n kubemoot delete job,serviceaccount -l app.kubernetes.io/component=uninstall-cleanup,app.kubernetes.io/instance=kubemoot-operator
```

Clearing a finalizer by hand skips the cleanup the operator would have done (a Moot's namespace, a
crew's memory), so check for what it leaves.

## Upgrading

### The placement service has no off switch

The chart values `placementService.enabled` and `placementService.agentsUse` are gone: the
placement service is part of every install and every agent uses it. A values file that
still sets either one is ignored, so an install that had `enabled: false` now runs the
service, with two replicas, and its agents place through it. Remove the two keys from
your values. A chart with `kubemootConfig.create: false` now also needs `placementService.url`.

### The Moot is cluster scoped: delete the Moot CRD first

The `Moot` CRD changed scope, from namespaced to cluster scoped, and Kubernetes does not allow a CRD's scope to change in place. Helm does not change it either: the CRDs in the chart's `crds/` directory are installed once and never upgraded, and `kubectl apply --server-side` (the quickstart's way) and Flux's `upgrade.crds: CreateReplace` both fail on the immutable `spec.scope`. Kubemoot does not migrate (a namespaced Moot named `moot` is not read), so this is a clean cut. Before upgrading an install that has the namespaced Moot:

1. Save what you want to keep: `kubectl get moots -A -o yaml`, and export each Moot's memory ([OMPI](../../reference/memory-api/)).
2. Delete the old Moots and then the CRD: `kubectl delete moots --all -A` (each finalizer holds until its crews have gone, so delete or suspend the crews' sources first), then `kubectl delete crd moots.kubemoot.ai`. Deleting the CRD deletes every Moot.
3. Upgrade the chart and apply the new CRDs, then declare a cluster-scoped Moot for each project (or let the operator make a default Moot for each namespace that has crews).

The chart does not do the deletion for you: a hook that deletes a CRD would delete every Moot, so it is left to the person upgrading.

### The installation's default embedding model, and where a model name is looked up

The chart now creates the installation's default `EmbeddingModel` (`nomic-embed`, serving `nomic-embed-text`) in its release namespace, and KubemootConfig `defaults.embeddingModel` follows its name, so the tool indexes and resume indexes the operator makes in every namespace find a model. If you set `kubemootConfig.defaults.embeddingModel` to a model name rather than an EmbeddingModel name, remove it.

- **An unmanaged `nomic-embed` EmbeddingModel already exists in the release namespace:** set `kubemootConfig.defaultEmbeddingModel.create: false` so the chart does not try to create a second one; the existing one is then the default.
- **Lookup is limited to two namespaces.** A RAGSource's `embeddingModelRef` is found in its own namespace, then the operator's, and nowhere else. An earlier release also used a model of that name from any other namespace; that stopped for namespace isolation. A RAGSource that relied on it needs the EmbeddingModel in its own namespace or the operator's.
- **Namespaces are provisioned again** on the first reconcile after the upgrade, to add the `hstore` and `uuid-ossp` extensions to the vector store; the data and the login stay.

### Retired CRDs are removed when they hold no objects

Helm and Flux install the chart's `crds/` directory once and never delete from it, so a kind the chart stops shipping would stay on every upgraded cluster. The chart's `retiredCRDs` value lists those kinds (by default `agentpolicies.kubemoot.ai`, `modelgroups.kubemoot.ai` and `rerankmodels.kubemoot.ai`), and a post-install and post-upgrade hook Job deletes each listed CRD that still exists and holds no objects in any namespace. The Job's role is limited to exactly the listed CRDs and never deletes user data: when objects remain it logs how many, keeps the CRD and succeeds. To remove one that still holds objects, delete the objects yourself (`kubectl delete <plural>.kubemoot.ai --all -A`, after saving what you want to keep), then `kubectl delete crd <name>`, or run `helm upgrade` again and let the Job do it. A fresh install renders no cleanup Job, and an upgrade renders it only while a listed CRD exists on the cluster (Helm's `lookup` asks the API server at install time). If the installer's account cannot read CustomResourceDefinitions, `lookup` returns nothing and the cleanup is skipped: remove a retired CRD by hand as above. Set `retiredCRDs: []` to render no Job.

### Apply the CRDs when you upgrade

The chart's `crds/` directory is installed once and `helm upgrade` does not update it. A release that adds a source type or a field (the `mcp-server` source of a RAGSource, with `authSecretRef`) needs the new CRDs, or the API server refuses the RAGSources the operator generates from them. Keep the CRDs current the way you installed them: Flux's `upgrade.crds: CreateReplace` does it on each upgrade, and without Flux run `helm show crds oci://ghcr.io/kubemoot/charts/kubemoot-operator --version <version> | kubectl apply --server-side --force-conflicts -f -` before `helm upgrade` (the quickstart does this). When the CRDs are older than the operator, the operator keeps retrying and puts a `RAGSourceRejected` Warning event on the MCPServer or Agent whose generated RAGSource was refused, naming this command.

### A crew's door requires identity by default

A crew that declares no `spec.door.access` used to accept every caller, as the anonymous caller. It now refuses every caller that does not present a verified identity: a Kubernetes token, an OpenID Connect ID token or a declared service token. The change applies when the operator reconciles the crew: its discussion gateway restarts with the new setting, the operator logs one warning per such crew, and the crew's `Authentication` condition reads `True` with reason `Required` and says what to set.

Before upgrading, decide for each crew:

- **Callers present a token already** (the dashboard, `kubectl kmoot` with a kubeconfig that has a bearer token, the fitness runner, the crew liaison with `liaison.auth.kubernetesTokens`): nothing to set. Each caller needs `get` on the Crew.
- **Anyone who can reach the crew may ask** (a local try-out, a crew behind your own authenticating proxy, a crew the liaison reaches with only a shared token): set `spec.door.access.allowAnonymous: true` on the Crew, or `access:` under the crew's entry in the chart's `crews` value.
- **People sign in** at your identity provider: set `spec.door.access.oidc` ([Who is asking](../../concepts/who-is-asking/)).

```yaml
spec:
  discussion:
    access:
      allowAnonymous: true
```

The operator chart's scheduling crew takes the same choice as `schedulingCrew.allowAnonymous`; unset, it follows [the install mode](../../operating/hardened-production-profile/) (anonymous in `demo`, identity required in `production`).


### Kubernetes MCP servers get their access from the crew chart

Earlier releases bound the operator chart's Kubernetes MCP server to a ClusterRole in every
namespace (`kubemoot-kubernetes-mcp-binding`), and a later release bound crews' Kubernetes MCP
servers from namespace labels (`kubemoot.ai/crew-read`, `crew-read-secrets`, `crew-write`).
The operator now grants neither. A crew grants its own tool servers' access with a
ServiceAccount, roles and bindings in its chart, so upgrade in this order:

1. Upgrade each crew chart, listing the namespaces its Kubernetes servers should read (for the
   reference crew, `kubernetesAccess.namespaces`; see its
   [cluster permissions](https://github.com/kubemoot/crews/blob/main/homelab-pilot-crew/README.md#cluster-permissions)).
2. Upgrade the operator. When it starts it deletes the cluster-wide
   `kubemoot-kubernetes-mcp-binding`, the RoleBindings the label controller made (labels
   `app.kubernetes.io/managed-by=kubemoot-operator` and
   `app.kubernetes.io/component=kubernetes-mcp-read-consent`) and the
   `kubemoot-kubernetes-mcp-namespaces` ClusterRoleBinding. You do not delete them by hand. Upgrading
   the operator before the crew chart leaves the crew without read access until the chart is
   upgraded.
3. Remove the namespace labels. They do nothing now.

See [Namespaces a Kubernetes tool may read](../../concepts/secrets-and-tools/#namespaces-a-kubernetes-tool-may-read).

The MCPServer create and update rights the chart gave that server cluster-wide now apply in the
release namespace only.

### Upgrading to accelerator names

Kubemoot names the accelerator, not the GPU, in its API and on the bus. Each old name keeps
working for one release and stops working in the release after, so move to the new name now:

| Old | New | Where |
|---|---|---|
| `Model.spec.vramMib` | `spec.acceleratorMemoryMiB` | Your Model manifests and chart values. Setting both to different values is rejected. `kubectl kmoot` and the operator's published deprecated names flag `vramMib`. |
| `ModelServer.status.capacity.vramTotalMiB`, `vramUsedMiB` | `acceleratorMemoryTotalMiB`, `acceleratorMemoryUsedMiB` | Anything that reads the status. The operator writes both names in this release. |
| `status.capacity.gpuModel` | `acceleratorModel` | The same. It no longer depends on DCGM: the operator takes it from the engine, DCGM, or the node's accelerator labels. |
| `status.capacity.loadedModels[].sizeVram` | `acceleratorMemory` | The same; the unit stays bytes. |
| Bus `gpu` (agent activity, stream events) | `accelerator` | Readers of the discussion stream. Publishers send both in this release. |
| Bus `metadata.gpuLabel` | `metadata.acceleratorLabel` | Readers of discussion messages. Publishers send both in this release. |
| `stand_aside` and `waiting` reason `gpu-busy` | `accelerator-busy` | Readers of those signals. Publishers send only the new value; readers in this release accept both. |

A reader that takes the new name and falls back to the old one keeps working against both
publishers. Upgrade the operator first, then move your manifests and readers.

### Upgrading to the removed Redis fields

NATS is the bus and the only shared store, so the two API fields that offered Redis are gone:

| Removed | What happens to an object that sets it |
|---|---|
| `Agent.spec.memory.type: redis` | The operator changes the stored value to `in-memory` on its next reconcile and puts a Warning event (`MemoryTypeRemoved`) on the Agent. The Agent ran on the in-memory backend already. Remove the value from your manifests, because a new apply that sets `redis` is refused by the schema. `postgres` and `in-memory` stay. |
| `MCPGateway.spec.contextForge.redisURL` | The operator no longer sets `REDIS_URL` on the gateway, and the API server drops a stored value. `kubectl` and Flux use strict field validation, so an apply that still sets the field is refused, not warned. Remove it from your manifests and chart values before you upgrade. A ContextForge gateway that relied on Redis caching or federation runs without it. |

Upgrade the operator first, then clean the manifests. A NetworkPolicy the operator derived for the Redis URL goes at the gateway's next reconcile.

## Verify

```bash
kubectl get pods -n kubemoot
kubectl get crds | grep kubemoot.ai
```

You should see the operator pod `Running` and the Kubemoot CRDs registered
(`crews`, `agents`, `models`, `modelservers`, `mcpservers`, `mcpgateways`,
`ragsources`, `promptmodules`, and the cluster-scoped `kubemootconfig`).

## Put a model server on your accelerator nodes

Kubemoot does not install model servers, and it does not pick accelerator nodes for you. The seam is
deliberate: placement is yours, capacity is discovered. Getting an accelerator into a worker node
in the first place, including VM passthrough, is covered in
[GPU Worker Nodes](../../operating/gpu-worker-nodes/).

1. **You run a model server per accelerator worker node.** A common topology is a worker node
   per accelerator, and a cluster scales by adding such nodes. For every accelerator node, deploy its own
   Ollama (or other server) as an ordinary workload pinned to that node by node
   affinity, requesting the accelerator resource your device plugin exposes (for
   NVIDIA GPUs, `nvidia.com/gpu` with the runtime class your cluster uses). Each such server becomes one ModelServer with its accelerator's memory, and the scheduler
   places models across the servers, loading and evicting them on demand. The CPU
   trial runs a single Ollama Deployment with no accelerator at all.
2. **You declare a `ModelServer` per model server.** One manifest for each: the
   type, that server's Service URL, a weight, and, when the host cannot be measured, a
   memory budget. Two accelerator nodes, two model servers, two ModelServers. This is the only static
   declaration the operator needs.
3. **The operator discovers the rest.** It probes the server for available and loaded
   models, follows the Service to its backing pod, records that pod's node, reads
   `OLLAMA_NUM_PARALLEL`, and, when a Prometheus endpoint is configured, queries the
   DCGM metrics for that node to learn the accelerator model and its total and used memory (NVIDIA
   GPUs; other accelerators use the memory budget).
   Without DCGM, `spec.scheduling.memoryMiB` is the budget.
4. **Agents choose a server per call.** At each inference call the runtime fits the
   model it needs against every ready server's discovered headroom and picks one. So
   "sized to accelerator memory" in the table above means sized to the memory discovered on the server
   that serves the call, not to the largest accelerator in the cluster: a 32B model needs a
   server whose accelerator holds it, and smaller roles land on the smaller one.

The model server comes first, then the declaration. Besides the chart value shown above, a
`ModelServer` is an ordinary manifest. The example below declares two Ollama servers; for a
vLLM server, set `type: vllm` and `serviceRef` instead of `endpoint`, as
[Run vLLM on a GPU node](../../operating/gpu-worker-nodes/#run-vllm-on-a-gpu-node) shows.

```yaml
apiVersion: kubemoot.ai/v1alpha1
kind: ModelServer
metadata:
  name: ollama-gpu-a          # the Ollama pinned to accelerator worker node A
  namespace: kubemoot
spec:
  type: ollama
  endpoint: http://ollama.ollama-a:11434
  scheduling:
    weight: 100
---
apiVersion: kubemoot.ai/v1alpha1
kind: ModelServer
metadata:
  name: ollama-gpu-b          # the Ollama pinned to accelerator worker node B
  namespace: kubemoot
spec:
  type: ollama
  endpoint: http://ollama.ollama-b:11434
  scheduling:
    weight: 100
```

The full field reference, discovery sources, and the budget rules are in
[Models](../../reference/models/).

## What you'll see before a model server is ready

The operator, a crew, and its agents can all exist as Kubernetes resources before a
`ModelServer` is reachable. Nothing crashes; nothing answers either. Knowing what
that state looks like saves you from wondering whether the install is broken:

- **`ModelServer`** reports `status.phase: Failed` and `status.ready: false` with a
  message such as `Failed to connect to Ollama: ...` until the operator can reach the
  endpoint and parse a version response. Once it can, `status.phase` becomes `Ready`.
- **`Agent`** reports `status.phase: Unschedulable` and `status.ready: false` with
  a message such as `no model in the cluster catalog ... meets the requirements of
  phase=mulling` (or a more specific scheduling reason) when the model catalog holds no
  model that can run it (a model that only lacks a required capability still runs it, and the
  agent carries `ModelDegraded`); an empty catalog says that no server
  reports a model. An
  unschedulable agent still gets its Deployment, Service and ConfigMaps, so its pods are
  ready when capacity returns; a legacy-runtime agent that has never had a model starts
  without model values and fails visibly at inference until one is chosen (a sidecar-mode
  agent has no Deployment until its first model). The operator keeps retrying on a
  backoff until a server appears.
- **`Crew`** follows its agents. It reports `status.phase: Pending` (and `Ready` `False`)
  until its coordinator `Agent` is `Running`, and stays there while the coordinator is in
  `Error`. When the coordinator is `Unschedulable`, or
  every specialist is, the crew is reconciled but cannot answer: it reports
  `status.phase: WaitingForCapacity`, keeps its `Ready` condition `True`, and sets the
  `CapacityAvailable` condition to `False` with a message naming the agents concerned
  (`coordinator coordinator is unschedulable: no feasible Model for mulling phase`, or
  `no specialist can be scheduled: k8s-advisor, ...`). A crew with a running coordinator
  and at least one schedulable specialist is `Ready` with `CapacityAvailable` `True`, and
  its message lists any specialists still unschedulable. `kubectl get crews -A` shows the
  phase and a `Capacity` column, so it tells you whether a crew can answer before you ask
  it. `WaitingForCapacity` is not a failure to fix in the crew: add or return a model
  server whose models satisfy the crew's `require`, and the crew recovers by itself. A
  Helm or Flux upgrade of a crew succeeds while accelerators are away, because the wait
  looks at `Ready`, which means reconciled, and not at capacity (see
  [Crew status and conditions](../../reference/crew/#status-and-conditions)).

Once a `ModelServer` becomes `Ready` and the operator reconciles, agents move to
`Running` and pick up their Deployments without you having to do anything.

## Next

- [Quickstart](../install/) - deploy a crew and ask it a question.
- [Build a Crew](../../user-guides/build-a-crew/) - author your own crew.
