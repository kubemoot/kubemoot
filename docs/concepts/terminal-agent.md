---
title: "Terminal agent"
weight: 58
description: "An agent that reads through a read-only shell in a sandbox: when to choose it, how to configure it, what keeps it safe, and how to give it a toolbox of its own."
---

A **terminal agent** reads live state by writing short programs and running them in the
[code sandbox](../code-sandbox/) in
[reader mode](../code-sandbox/#reader-mode-a-sandboxed-shell-that-reads-the-cluster). It is a
[Tooler](../crews-and-agents/#agent-roles) with one tool server: a shell.

## When to choose it

Choose it for a question that needs a filter, a loop, a count, or a join: which workloads
have restarted and on which nodes, how many objects of a kind each namespace holds, which
pods behind a metric belong to which release. The program does the reduction where the data
is, and only its result reaches the model. A tool that returns a whole listing puts every
row in the model's context and leaves the model to count.

Keep an [MCP tool](../mcp-tools/) instead when:

- no command-line tool or HTTP API covers the system;
- the call carries a person's own credential (the shell has one identity for everyone who asks);
- the action must be audited as a named operation, or it changes something (the shell reads only).

A crew may hold both: a terminal agent for reads, and tool agents for the rest.

## Configuration

These are the parts beside the crew's own [Crew and coordinator](../../user-guides/build-a-crew/).
The example uses a crew named `my-crew` in the namespace `apps`, with Prometheus in
`monitoring`. Replace `<version>` with a released version of the `code-sandbox` image.

It assumes a `RuntimeClass` named `gvisor`. Another sandboxed runtime works too, and so does the node's
default runtime: with `isolatedExecution` the sandbox needs no user namespaces. Kubemoot installs no
runtime; see [Isolation](../isolation/).

The shell runs programs in a second container of the pod, which alone holds the account's token
(`isolatedExecution.clusterAccess`). A pod runs one program at a time; set `replicas` higher when several
discussions read at once. See [the code sandbox](../code-sandbox/#run-programs-in-their-own-container).

### The agent and its instructions

```yaml
apiVersion: kubemoot.ai/v1alpha1
kind: PromptModule
metadata:
  name: cluster-shell
  namespace: apps
  labels:
    kubemoot.ai/crew: my-crew
spec:
  content: |
    DEFINE DOMAIN cluster-shell
    DESCRIPTION You answer a question about a cluster by writing short programs that compute the answer.
    ASSERT you look first: list what exists before you filter or name it
    ASSERT one program composes the filters, joins and loops, so its output is the answer
    ASSERT you read an error and change the assumption behind it before you run again
    ASSERT you state what you could not verify and why
---
apiVersion: kubemoot.ai/v1alpha1
kind: Agent
metadata:
  name: cluster-shell
  namespace: apps
  labels:
    kubemoot.ai/crew: my-crew
spec:
  type: chat
  description: "Reads cluster state and metrics by writing short shell programs."
  discussRole: tooler
  work: gather
  think: false
  capabilities: [tool-calling, kubernetes, observability]
  discussChannels: [kubernetes, observability]
  triageSummary: "Answers a question about live cluster state or metrics with a short program that returns only what the question needs."
  promptRefs: [cluster-shell]
  enabledTools: [shell/execute_code, shell/validate_code]
  deployment:
    replicas: 1
    port: 8080
```

### The sandbox and its gateway

```yaml
apiVersion: kubemoot.ai/v1alpha1
kind: MCPServer
metadata:
  name: shell
  namespace: apps
  labels:
    kubemoot.ai/crew: my-crew
spec:
  description: "Runs a short program in an isolated pod. It reads the cluster with kubectl and HTTP services with curl or ht."
  image: ghcr.io/kubemoot/code-sandbox:<version>
  transport: http
  port: 3000
  healthPath: /healthz
  readinessPath: /readyz
  replicas: 1
  serviceAccountName: shell-reader
  isolatedExecution:
    clusterAccess: true
  runtimeClassName: gvisor
  securityContext:
    runAsNonRoot: true
    runAsUser: 1000
    runAsGroup: 1000
  env:
    - name: MCP_TRANSPORT
      value: http
    - name: PORT
      value: "3000"
    - name: SANDBOX_MODE
      value: reader
    # Below the gateway's 30 s tool-call timeout.
    - name: EXECUTION_TIMEOUT
      value: "25"
    - name: PROMETHEUS_URL
      value: http://prometheus.monitoring:9090
  resources:
    requests: {cpu: 100m, memory: 256Mi}
    limits: {cpu: 500m, memory: 512Mi}
---
apiVersion: kubemoot.ai/v1alpha1
kind: MCPGateway
metadata:
  name: my-crew-gateway
  namespace: apps
spec:
  implementation: kubemoot
  port: 8080
  replicas: 1
  mcpServerSelector:
    matchLabels:
      kubemoot.ai/crew: my-crew
  resources:
    requests: {cpu: 100m, memory: 768Mi}
    limits: {cpu: 500m, memory: 1Gi}
```

Use `transport: http`. The stdio bridge does not run under gVisor.

### The read-only account

The crew ships the account and its rights. Kubemoot creates none for it.

```yaml
apiVersion: v1
kind: ServiceAccount
metadata:
  name: shell-reader
  namespace: apps
---
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRole
metadata:
  name: my-crew-shell-read
rules:
  - apiGroups: [""]
    resources: ["pods", "services", "events", "configmaps"]
    verbs: ["get", "list", "watch"]
  - apiGroups: [""]
    resources: ["pods/log"]
    verbs: ["get", "list"]
  - apiGroups: ["apps"]
    resources: ["deployments", "daemonsets", "replicasets", "statefulsets"]
    verbs: ["get", "list", "watch"]
---
apiVersion: rbac.authorization.k8s.io/v1
kind: RoleBinding
metadata:
  name: my-crew-shell-read
  namespace: apps
subjects:
  - kind: ServiceAccount
    name: shell-reader
    namespace: apps
roleRef:
  kind: ClusterRole
  name: my-crew-shell-read
  apiGroup: rbac.authorization.k8s.io
```

A `RoleBinding` grants the reads in its own namespace. Add one for each namespace the agent
should see. Cluster-scoped kinds, such as namespaces and nodes, need a `ClusterRole` of
their own with a `ClusterRoleBinding`. With
[use grants](../secrets-and-tools/) turned on, whoever creates the `MCPServer` also needs
the `use` grant for the account.

### The egress policy

The pod needs DNS, the Kubernetes API server, and the services the programs read. The
operator labels the pod `app.kubernetes.io/name` with the server's name.

```yaml
apiVersion: networking.k8s.io/v1
kind: NetworkPolicy
metadata:
  name: shell-egress
  namespace: apps
spec:
  podSelector:
    matchLabels:
      app.kubernetes.io/name: shell
  policyTypes: [Egress]
  egress:
    - to:
        - namespaceSelector:
            matchLabels:
              kubernetes.io/metadata.name: kube-system
          podSelector:
            matchLabels:
              k8s-app: kube-dns
      ports:
        - {protocol: UDP, port: 53}
        - {protocol: TCP, port: 53}
    - to:
        - namespaceSelector:
            matchLabels:
              kubernetes.io/metadata.name: monitoring
          podSelector:
            matchLabels:
              app.kubernetes.io/name: prometheus
      ports:
        - {protocol: TCP, port: 9090}
---
# Cilium: the API server is an entity, which an address rule does not match.
apiVersion: cilium.io/v2
kind: CiliumNetworkPolicy
metadata:
  name: shell-apiserver
  namespace: apps
spec:
  endpointSelector:
    matchLabels:
      app.kubernetes.io/name: shell
  egress:
    - toEntities: [kube-apiserver]
      toPorts:
        - ports:
            - {port: "443", protocol: TCP}
            - {port: "6443", protocol: TCP}
```

On another CNI, leave out the second object and add a rule to the first with an `ipBlock`
for each API server address range, on TCP 443 and 6443.

A server with `isolatedExecution` and `clusterAccess` needs no hand-written policy: in every egress
mode the operator allows its pod name resolution, the API server and what `spec.egress` declares, so
put the Prometheus Service under `spec.egress.allowedServices`; see
[Network rules](../code-sandbox/#network-rules). Policies add up, so any other policy that selects
this pod widens what it may reach.

## What keeps it safe

A model writes the programs, so treat them as untrusted. What a program can do comes from
two places:

- **The ServiceAccount's RBAC.** Grant `get`, `list`, and `watch` only. Grant no write verb,
  no wildcard, and no read of Secrets.
- **The egress policy.** It decides which destinations exist for the program.

The set of installed programs is not a control: a program can be written in Python or bash to
do what a missing command would have done. Python and bash hold the same rights, and either
can read the account's token.

The sandboxed runtime keeps the program off the host kernel, and the sandbox confines each
run to the calling discussion's stored results. See
[how a run is contained](../code-sandbox/#how-a-run-is-contained).

Everyone who may ask the crew reads, through the agent, what the account reads. Logs and
ConfigMaps can hold sensitive values. Set the crew's [door](../who-is-asking/) to match. The
[Crew threat model](../crew-threat-model/) covers injected instructions.

## The toolbox

In reader mode a program finds `kubectl`, `jq`, `curl`, and `ht` (an HTTP client with HTTPie
syntax), beside bash, Python 3 with its standard library, and the usual text tools such as
`grep`, `sort`, and `wc`.

A crew adds its own programs with a **toolbox image**, without rebuilding the sandbox. The
image is mounted read-only into the pod by `spec.imageVolumes`, and `SANDBOX_TOOLS_DIR` puts
its directory on the programs' `PATH`. Add these to the `MCPServer`:

```yaml
spec:
  imageVolumes:
    - image: registry.example.com/my-crew/toolbox@sha256:<64 hex characters>
      mountPath: /toolbox
  env:
    # Add to the variables above. The first directory wins.
    - name: SANDBOX_TOOLS_DIR
      value: /toolbox/bin:/workspace/reader-bin
```

Keep `/workspace/reader-bin` in the list, or the programs lose `kubectl`, `jq`, `curl`, and
`ht`. The agent learns what it has from the `execute_code` tool description, which lists the
commands found. [Add your own tools](../code-sandbox/#add-your-own-tools) has the rules: what
is pinned, what is checked at start, and how many names are listed.

The tools change when the `MCPServer` changes, not on a restart. A private registry uses the
pod's pull secrets.

## Build a toolbox image

A toolbox image holds a `/bin` directory of **statically linked** programs, in one layer.
The image is mounted as files and never run, so a program that needs the image's own shared
libraries does not find them. An ordinary distribution package or a Dev Container image does
not work here.

Do not install tools with a script when the pod starts. It runs on every start, needs
internet egress that a terminal agent should not have, and lets a mirror outage stop the
crew.

This script adds `yq` and `flux`. It downloads each at a pinned version, checks it against a
SHA-256, and writes the layer. It needs `curl`, `tar`, `sha256sum`, `readelf`, and GNU tar.
It builds for `linux/amd64`; for other nodes, change the archive names and checksums.

```bash
#!/usr/bin/env bash
# build-toolbox.sh: writes toolbox-layer.tar in the current directory.
set -euo pipefail

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
mkdir -p "$work/root/bin"
chmod 0755 "$work/root/bin"

fetch() { # url sha256 file
  curl -fsSL -o "$work/$3" "$1"
  echo "$2  $work/$3" | sha256sum -c --quiet -
}

fetch https://github.com/mikefarah/yq/releases/download/v4.55.1/yq_linux_amd64 \
  6e92be74575f4a03255b0aff9f7fcba37071a26c955387d4f62ca21ed4e190e9 yq
install -m 0755 "$work/yq" "$work/root/bin/yq"

fetch https://github.com/fluxcd/flux2/releases/download/v2.10.2/flux_2.10.2_linux_amd64.tar.gz \
  bb8d4e122bbd22224ecbbd519e0ef65d74e2468410f4293ad56926d1db769544 flux.tar.gz
tar -xzf "$work/flux.tar.gz" -C "$work/root/bin" flux
chmod 0755 "$work/root/bin/flux"

# A program that asks for a dynamic loader would not run from the mount.
for program in "$work"/root/bin/*; do
  if [[ "$(readelf -l "$program")" == *INTERP* ]]; then
    echo "not statically linked: ${program##*/}" >&2
    exit 1
  fi
done

tar --sort=name --mtime=@0 --owner=0 --group=0 --numeric-owner \
  -C "$work/root" -cf toolbox-layer.tar bin
echo "wrote toolbox-layer.tar"
```

Then push the layer as an image with [crane](https://github.com/google/go-containerregistry/tree/main/cmd/crane),
and read its digest:

```bash
image=registry.example.com/my-crew/toolbox:1
crane append --oci-empty-base -f toolbox-layer.tar -t "$image"
# An image appended to an empty base names no platform; a node needs one to pull it.
crane mutate "$image" --set-platform linux/amd64 -t "$image"
echo "${image%:*}@$(crane digest "$image")"
```

Put the printed reference in `spec.imageVolumes[].image`. Any builder that produces the same
layout works.

## Requirements, limits, and failure signals

A toolbox needs image volumes: Kubernetes 1.35 or later, with containerd 2.1 or CRI-O 1.31
or later. Without a toolbox, the terminal agent needs no image volume support.

| Signal | Cause | What to do |
|--------|-------|------------|
| `Stopped after 25s: the program did not finish in time.` | The run passed `EXECUTION_TIMEOUT` (default `30`). A destination the egress policy blocks can look like this. | Read less, or check the policy. Keep the timeout below the gateway's 30 seconds. |
| `Output was cut short; print less.` | Stdout or stderr passed `MAX_OUTPUT_BYTES` (default 65536 each). | Filter in the program. |
| Exit code 127, `command not found` | The command is in no tools directory. | Add it to the toolbox, or use what the tool description lists. |
| `Error from server (Forbidden)` | The account's RBAC does not allow the read. | Grant it, if the crew should read it. A refusal is a finding the agent reports. |
| Every `execute_code` call fails with an error about namespaces or mounts | The MCPServer has no `isolatedExecution`, and the pod's runtime blocks user namespaces. | Set `isolatedExecution`. See [the code sandbox](../code-sandbox/#run-programs-in-their-own-container). |
| `The sandbox runs one program at a time` | More calls arrived than one pod takes. | Raise `replicas`. |
| `RuntimeClassAvailable=False`, reason `RuntimeClassMissing` | The named class does not exist. | Install the runtime and its `RuntimeClass`. |
| The server's pod does not start, and its events name the image volume | The node or cluster does not support image volumes, or cannot pull the image. | Check the versions above, the digest, and the pull secrets. |
| The server stops at start and names a tools directory | The directory is missing, is a relative path, holds no program, or is hidden from programs (under the temporary root or a workspace). | Check `mountPath`, `SANDBOX_TOOLS_DIR`, and that the layer holds `bin/`. |
| The agent sends a `failure` signal without calling the model | A tool named in `enabledTools` is not registered with the gateway. | Check the server's status and the gateway's selector. |
