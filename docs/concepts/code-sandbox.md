---
title: "Code sandbox"
weight: 58
description: "How a crew gets exact counts, sums, and sorts by running short programs in the code sandbox, how each run is contained, and how to run its pod under a sandboxed runtime such as gVisor."
---

Language models are unreliable at counting, summing, sorting, and filtering, especially
small local models reading a long listing. Asked how many pods are running in each
namespace, a model gives a confident, plausible, and often wrong number. Kubemoot does not
ask the model to do that work. It gives the work to a program.

The **code sandbox** is an MCP server that runs short Python or bash programs for the
compute agent and returns what they print. The models decide what to compute. The sandbox
makes the numbers real.

## Why it exists

In a crew, arithmetic goes to the compute agent. Another agent gathers the raw data. The
compute agent writes a short program that reads it and computes the answer. The sandbox runs
the program and returns the exact output, the compute agent reports that result, and the
coordinator uses it.

The compute agent's prompt module tells it to report only numbers a program printed. A count
that the model read off a list is not an answer. A count a program printed is. The runtime does
not police this: a crew teaches it in the agent's declarations and checks it in the recheck
round and in fitness.

## How data reaches it

The container that runs programs has no network path to the places data lives, so the data
comes to it:

1. An agent fetches the data from the live system, and each tool result is stored as its own file in the crew's
   [workspace](../workspace/), announcing it on the bus.
2. The workspace-access materializer, a sidecar in the sandbox pod, reads the referenced
   objects from the store over the message bus and writes them to a shared volume under
   `/kubemoot/workspace`.
3. The compute agent's program reads those files and computes over them locally.

The materializer is the only part of the pod that talks to the bus. The sandbox container
that runs programs holds no bus credentials and talks to nothing itself. Data goes in the
program's code or in a file, never through stdin.

### Reading a stored result in full

`execute_code` takes an optional `inputs` list of keys of the discussion's stored results, in the short form
the discussion's list of stored results shows, `{agent}/{nnn}-{tool}`:

```json
{"language": "python", "code": "...", "inputs": ["k8s-config/001-resources_get"]}
```

Each key becomes the file `./inputs/{agent}/{nnn}-{tool}` in the program's directory, a copy of the whole stored
result. A program counts over all of it, so a count over a stored CSV that sits inside a YAML text field
is the true count and not a count over the rows an agent had pasted into the code. The program parses the
format itself: the standard library reads CSV, JSON and, line by line, YAML text.

The keys resolve inside the discussion the call belongs to. The agent runtime names that discussion in the
call's `_meta` (`workspacePrefix`, the same entry the workspace read tools use), and the key never carries it.
A key of another discussion, a key that does not exist, a pattern, and any key on a call that is not
part of a discussion are refused before the program runs, with an error that says which.

### What a program can see of the workspace

The workspace volume holds every discussion's results, and a program is written by a model. It can see the
calling discussion's folder and nothing else of the volume, in container mode: `/kubemoot/workspace` (and the
`/artifacts` mount) holds a read-only copy of that folder, or is empty for a call outside any discussion. The
stored results themselves cannot be changed by a program.

### Run programs in their own container

The sandbox has two modes: **container**, where programs run in a second container, and
[**off**](#confinement-off), where they run beside the server. For container mode, set
`spec.isolatedExecution` on the MCPServer. The pod then has two containers from the same image and user:

| Container | What it mounts | What it does |
|-----------|----------------|--------------|
| the server | the MCPServer's volumes, the workspace among them | answers MCP calls and stores nothing a program wrote |
| `program-runner` | none of the server's volumes: its own empty directories at the same paths, a temporary directory, and the image volumes read-only | runs the program |

```yaml
spec:
  transport: http
  isolatedExecution: {}
```

For each `execute_code` call the server sends the runner the program, its inputs, and a copy of what the
program may see: the calling discussion's folder, at the same paths, with read-only file modes. After the
run the runner ends every process the program started and empties every directory a program can write,
before it takes the next call. A program cannot read the server's files or environment, because the two
containers have separate mounts and process lists.

The runner listens on the pod's loopback address and takes a call only with the runner key, which the
server holds and the program does not. The server takes an MCP call only with the caller key, whatever
address it comes from, so a program cannot use this server, another replica of it or another isolated
sandbox directly. The crew's tool gateway adds the caller key to the calls it forwards, so what keeps a
program from reaching another discussion's folder through the gateway is the pod's
[egress rule](#network-rules), not the key. The health paths take no key and expose nothing.

The operator makes both keys, one Secret each (`<name>-runner-key`, `<name>-caller-key`), owned by the
MCPServer. The crew's tool gateway and the server's tool indexer present the caller key, the same way they
present a `registry.authSecretRef` credential, so `registry.authSecretRef`, `registry.projectedToken` and
`callerCredential` mode `Required` cannot be set beside `isolatedExecution`. A key Secret that is deleted is
made again and the pod rolls onto it. A shared server in the operator namespace with `isolatedExecution` is
not offered to other namespaces' gateways, as a server with a credential is not.

- **One program at a time.** A pod runs one program at a time. A call that arrives while one runs waits for
  its turn; up to 8 wait, for up to 30 seconds, and then the call fails with an error that says the sandbox
  is busy. Set `replicas` higher to run more at once.
- **Size.** The folder is copied for each call. More than 256 MiB or 20000 entries in one view fails the
  call with an error that says so. Symbolic links and special files in the folder are not copied.
- **Resources.** The runner gets the server's `resources`, or those of `isolatedExecution.resources`.
- **Credentials.** No container of the pod has a ServiceAccount token unless
  `isolatedExecution.clusterAccess` is true. Then the runner alone has the token of
  `serviceAccountName`. Secret volumes and `secretRef` stay with the server.
- **Requirements.** No user namespaces, no added capability, no privileged setting: it runs under gVisor and
  under a plain runtime, at the restricted pod security level. `transport` must be `http`.

#### What the second container does not limit

- **The network.** Both containers share the pod's network, so a program reaches whatever the pod reaches.
  The [egress rule](#network-rules) limits that. A program that can reach the crew's tool gateway can call
  any tool the gateway offers, this sandbox included, and name any discussion, so do not declare the
  gateway in `spec.egress`. A program that can reach a tool server with no credential of its own can call it,
  and where the rule admits name resolution, a lookup can carry data out. With `clusterAccess`, an account that may
  create `services/proxy` or `pods/proxy` reaches Services through the API server, around the rule.
- **The copy's modes.** The files of the copy are read-only by mode. The program owns them and can change the
  mode and then its copy. Nothing it does there reaches the stored results, and the copy is removed after the
  run.
- **The runner itself.** A program runs as the runner's user. It cannot stop the runner with a signal sent
  while it runs, but it can exhaust the container's memory or processes, or lower the runner's resource
  limits or priority, and so make the runner fail or restart. A restart affects every discussion until the
  container is back.
- **Stopping.** A signal that arrives while a program runs is dropped, because its sender cannot be told.
  When the pod stops, the server container, which no program can signal, refuses the calls that wait and
  tells the runner over the channel to end the running program, clear up and exit.
- **What is cleared between programs.** Every process, the writable directories, the termination log, and
  the user's System V shared memory, semaphores and message queues and mounted POSIX message queues that the
  kernel lists. A kind of object that the kernel does not list is not removed.

### Network rules

With `security.networkPolicies` on (the chart's default), the operator creates `km-mcp-<name>-ingress`, which
admits only the crew's gateway, the operator and the server's tool indexer to the server's port; see
[Network policies](../network-policies/).

A server with `isolatedExecution` also gets `km-mcp-<name>-egress`, whatever the chart's
`networkPolicies.egress.mode`, and before its pod is made. A pod that declares nothing (no `spec.egress`
destination and no `clusterAccess`) may connect to nothing, name resolution included. Otherwise it may
connect to:

- the cluster's name server;
- what its `spec.egress` declares, such as the message bus (`bus: true`) for the materializer sidecar, or a
  Service its programs read (`allowedServices`);
- the Kubernetes API server, with `isolatedExecution.clusterAccess`.

The tool gateway, other tool servers, model servers and the bus are not admitted unless `spec.egress`
declares them. NetworkPolicies add up: another policy that selects the pod can only admit more, never less.
On a cluster whose CNI does not enforce NetworkPolicy this rule does nothing: a program can then call the
tool gateway, and what keeps it out of another discussion's files is only that it would have to learn that
discussion's thread id, a random UUID that another of the crew's tools may be able to list. With
`security.networkPolicies.enabled: false` the operator creates no policy, so apply your own.

A server without `isolatedExecution` gets an egress rule only with egress mode `Declared` and `spec.egress`
set. With the operator's policies off, a policy such as this one limits a sandbox:

```yaml
apiVersion: networking.k8s.io/v1
kind: NetworkPolicy
metadata:
  name: code-sandbox-isolation
  namespace: my-crew
spec:
  podSelector:
    matchLabels:
      app.kubernetes.io/name: code-sandbox    # the MCPServer's name
  policyTypes: [Ingress, Egress]
  ingress:
    - from:
        - podSelector:
            matchLabels:
              app.kubernetes.io/component: mcp-gateway
      ports:
        - port: 3000
  egress: []    # a compute sandbox reaches nothing; add DNS and each service its programs or sidecars read
```

### Confinement off

`SANDBOX_CONFINEMENT=off` in the MCPServer's `env` selects the other mode: there is one container, programs
run beside the server, and a program can read every discussion's files in the volume, every other run's files
and the server's environment. A server without a second container asks its callers for no key. Discussions
are not isolated from one another: use it only for a pod whose workspace holds one discussion's data.

### When neither is declared

With no `isolatedExecution` and no `SANDBOX_CONFINEMENT=off`, the server does not start. The pod's log and
its termination message, which `kubectl describe pod` shows, name the cause and both ways out:

- declare `spec.isolatedExecution` (with `transport: http`) on the MCPServer, or
- set `SANDBOX_CONFINEMENT=off` and accept what [confinement off](#confinement-off) means.

Any other value of `SANDBOX_CONFINEMENT` also stops the server, and the error lists the valid ones: unset,
or `off`. Neither mode falls back to the other. When the runner cannot be reached, `execute_code` calls fail
with an error that says so.

The server opens an input once, each path component relative to the one before it and never through a
link, so the file it checked is the file it copies; it takes regular files only and caps one input at 64 MiB
and all inputs of a call at 256 MiB. The runner's temporary directory is memory (`SANDBOX_TMP_SIZE`, default
`256m`) and counts against the pod's memory limit while a run holds it.

With a runner, the server refuses to start when a volume whose mount path is named `workspace` or
`artifacts` is mounted at a path that is not in its list of workspace directories (volumes are found by that
name, not by content). Name that path in `SANDBOX_WORKSPACE_DIRS` (comma separated) or set `WORKSPACE_DIR`.

## How a run is contained

The sandbox runs code a model wrote, so every run is locked down.

- **No credentials and no Kubernetes access** (compute mode, the default; see
  [reader mode](#reader-mode-a-sandboxed-shell-that-reads-the-cluster) for the other). The pod holds no secrets and no service
  account token: the operator sets `automountServiceAccountToken: false` on an MCPServer pod that names no
  ServiceAccount (or the namespace `default`), and leaves the Kubernetes default, a mounted token, on a pod
  that names one. A compute-mode sandbox therefore names no ServiceAccount; if you name one, also set
  `automountServiceAccountToken: false` on it, or the token is in the pod even though compute mode never uses it.
  The sandbox only computes over data already handed to it. The `execute_code`
  description tells the model so: no cluster API and no kubectl, so a crew that needs live
  data selects the agents that fetch it.
- **Limited egress.** A pod with `isolatedExecution` has the [egress rule](#network-rules):
  what `spec.egress` declares and the API server with `clusterAccess`, with name resolution
  only when one of these is there.
  It needs a CNI that enforces NetworkPolicy.
- **A fresh temporary directory.** Each run starts in a new directory, which is also its
  `HOME`, and the directory is removed afterwards.
- **No stdin.** A read returns end of input at once, so a program that expects piped data
  fails fast instead of waiting.
- **Its own process group.** At the time limit the whole group is killed, and so is anything
  a finished program left running in the background.
- **Capped output.** Stdout and stderr are each capped, and the result says when output was
  cut.
- **A small image.** Python with the standard library only, bash, and an init process that
  reaps what a killed program leaves behind. The image keeps GNU `date` and the zone database:
  time-zone conversion and date arithmetic are done with `date` in the sandbox, for example
  `TZ=Asia/Tokyo date -d "2026-11-20 15:00 EST" "+%F %R %Z"`.

A program that fails is a normal result with its exit code. Only an unknown language or a
program that cannot start is a tool error. At worst, a bad program wastes the pod's CPU until
the time limit ends it.

## Reader mode: a sandboxed shell that reads the cluster

The same server, in the same image, has a second mode for an agent that reads live state itself.
Set `SANDBOX_MODE=reader` and a program that `execute_code` runs, bash or Python, may use `kubectl` against the
cluster and `curl` or `ht` (an HTTP client with HTTPie syntax, `ht GET <url> name==value`, where `==` adds a query
parameter and `=` a field of a request body) against HTTP services such as Prometheus, and pipe the output through `jq`, `grep`, `sort`, `uniq`, `wc` and `head`. The agent reads
eight lines instead of a whole result: the pipe reduces the output at the source.

The tool description says this in general terms, lists the commands of the tools directories, and holds no
metric name or example query. The mode
never changes compute mode: with `SANDBOX_MODE` unset (or `compute`) the tools, their descriptions and
the environment of a program are as before.

**The access model.**

- The program's only credential is the pod's ServiceAccount token, found through the in-cluster
  environment. With `isolatedExecution.clusterAccess` only the container that runs programs holds it. The ServiceAccount is the crew's choice: set `spec.serviceAccountName` on the MCPServer to
  an account whose RBAC is read-only (`get`, `list`, `watch`) and has **no access to Secrets**. The
  sandbox reads whatever the account may read and nothing more, and a write is refused by the API server.
  Kubemoot creates no account for it.
- A Python program in reader mode has the same access as bash: it can run `kubectl` and read the same
  token, so the account's RBAC is the only limit for both languages.
- The pod still runs under `runtimeClassName: gvisor`, as a non-root user, with resource limits and the
  execution timeout, and in container mode each program sees only the calling discussion's workspace.
- A program inherits only these variables: `KUBERNETES_SERVICE_HOST`, `KUBERNETES_SERVICE_PORT`,
  `PROMETHEUS_URL`, and any named in `SANDBOX_READER_ENV` (comma separated, for example `LOKI_URL`).
  The server's other environment stays out of reach. `SANDBOX_READER_ENV` is operator-trusted: it must
  never name a variable that holds a secret. A name that is not an upper-case variable name, one the base
  environment already sets (`PATH`, `HOME`, ...), and any `KUBERNETES_*` or `LD_*` name stops the server at start.
- Egress is the pod's network policy: allow the API server and the services the crew reads, and nothing else.

**Enable it** on the MCPServer:

```yaml
spec:
  transport: http
  port: 3000
  runtimeClassName: gvisor
  serviceAccountName: crew-reader       # read-only RBAC, no Secrets
  isolatedExecution:
    clusterAccess: true                 # the token is mounted where programs run
  env:
    - name: MCP_TRANSPORT
      value: http
    - name: SANDBOX_MODE
      value: reader
    - name: PROMETHEUS_URL
      value: http://prometheus.monitoring:9090
```

| Setting | Default | Meaning |
|---------|---------|---------|
| `SANDBOX_MODE` | `compute` | `compute` or `reader`; any other value stops the server at start |
| `PROMETHEUS_URL` | unset | the Prometheus base URL a program reads as `$PROMETHEUS_URL` |
| `SANDBOX_READER_ENV` | empty | more variable names a program inherits |
| `SANDBOX_TOOLS_DIR` | `/workspace/reader-bin` | the tools directories, put first on the program's `PATH`; see [Add your own tools](#add-your-own-tools). The default is where the image holds `kubectl`, `jq`, `ht` and `curl` |

The image builds the four tools without a Dockerfile: `kubectl` (k8s.io/kubectl), `jq` (gojq) and
`ht` (httpie-go) are Go programs pinned by `code-sandbox/tools/go.sum`, built static in CI beside the
server; `curl` is a static build (stunnel/static-curl) pinned by the sha256 of its archive in
`code-sandbox/tools/curl.pin`, verified before it is extracted. All four are packaged under `reader-bin/`.
Agents know `curl` best and `ht` stays for HTTPie syntax, so both are there. The egress NetworkPolicy,
not the tool set, decides what a program can reach.

### Add your own tools

A crew adds programs to the sandbox without rebuilding its image. Put them in an image, mount it with the
MCPServer's [`spec.imageVolumes`](../../reference/mcpserver-guide/#imagevolume), and name its directory in
`SANDBOX_TOOLS_DIR`:

```yaml
spec:
  imageVolumes:
    - image: registry.example.com/toolbox@sha256:<64 hexadecimal digits>
      mountPath: /toolbox
  env:
    - name: SANDBOX_TOOLS_DIR
      value: /toolbox/bin:/workspace/reader-bin
```

- **What a toolbox image holds.** A `bin` directory of statically linked programs. The image is mounted as
  files, not run, so a program that needs shared libraries from its own image does not find them.
- **Pinned and read-only.** The image is named by digest and mounted read-only. The tools change only when
  the MCPServer changes, not at a restart, and nothing is installed when a pod starts.
- **Several directories.** `SANDBOX_TOOLS_DIR` takes directories separated by a colon, and the first one wins:
  the example puts the crew's programs before the image's own. Leave `/workspace/reader-bin` in the list to
  keep `kubectl`, `jq`, `ht` and `curl`.
- **Checked at start.** The server stops, naming the directory, when one is a relative path, is missing,
  holds no executable file, or is hidden from programs (under the temporary root or a workspace directory).
- **Told to the agent.** At start the server reads the names of the executable files in those directories and
  lists them in the `execute_code` description, sorted, each once. Only names of letters, digits, dots,
  underscores and hyphens are listed, up to 40, and then a count of the rest.

A program still does only what the ServiceAccount's RBAC and the network policy allow, whatever it is.

## Tools and settings

| Tool | Input | Result |
|------|-------|--------|
| `execute_code` | `language` (`python` or `bash`), `code`, optional `filename` | stdout, stderr, exit code, execution time |
| `validate_code` | the same | whether the syntax is valid, and the errors if not |

| Setting | Default | Meaning |
|---------|---------|---------|
| `EXECUTION_TIMEOUT` | `30` | Seconds a program may run |
| `MAX_OUTPUT_BYTES` | `65536` | Cap on each of stdout and stderr |
| `SANDBOX_TMPDIR` | the OS default | Where run directories are created |
| `MCP_TRANSPORT` | `stdio` | `stdio` or `http`. Container mode needs `http`; `stdio` works only with confinement off. |
| `SANDBOX_CONFINEMENT` | unset | unset: programs run in the second container. `off`: [confinement off](#confinement-off) |
| `PORT` | `3000` | The listening port when the transport is `http`; an invalid value stops the server at start |

These are environment variables on the sandbox container. The component reference is the
[code-sandbox README](https://github.com/kubemoot/kubemoot/blob/main/code-sandbox/README.md).

## Isolation: run it under a sandboxed runtime

The containment above limits what a program can reach through the pod. It does not change the
fact that the program runs on the node's kernel. A runtime such as [gVisor](https://gvisor.dev)
puts a user-space kernel between the pod and the host. With it, model-written code no longer
reaches the host kernel directly.

The sandbox is an MCPServer, so it takes the same optional field as any MCP server,
`spec.runtimeClassName`:

```yaml
apiVersion: kubemoot.ai/v1alpha1
kind: MCPServer
metadata:
  name: code-sandbox
spec:
  # image and the workspace-access sidecar as in your crew
  transport: http
  port: 3000
  healthPath: /healthz
  readinessPath: /readyz
  env:
    - name: MCP_TRANSPORT
      value: http
  isolatedExecution: {}
  runtimeClassName: gvisor
```

Under a sandboxed runtime the sandbox must use `transport: http`. In `stdio` mode the operator
adds the mcp-bridge sidecar, which talks to the server over named pipes in a volume the two
containers share. gVisor does not share those pipes between containers, so the bridged
sandbox crash-loops. With `http` the sandbox serves MCP itself over Streamable HTTP at `/mcp`,
the operator adds no bridge, and the gateway calls it directly. The same applies to any MCP
server: third-party stdio servers behind the bridge do not run under gVisor without
node-level containerd configuration, so run sandboxed only servers that speak HTTP.

Setting it is optional. Left unset, the pod carries no `runtimeClassName` and runs under the
node's default runtime, so a plain kind cluster with default settings keeps working with no
extra install. To use a sandboxed runtime, the cluster owner installs it on the nodes that
will run the sandbox and creates a `RuntimeClass` whose `handler` names it. Kubemoot installs
neither. [Isolation](../isolation/) covers the install steps and the same field for Agents.

### When the class is missing

If the MCPServer names a class that does not exist, the operator checks before it builds
anything:

| Condition | Meaning |
|-----------|---------|
| `RuntimeClassAvailable=True` | The class exists. The Deployment is built with it. |
| `RuntimeClassAvailable=False`, reason `RuntimeClassMissing` | The class does not exist. The operator holds the Deployment, sets the MCPServer phase to `Pending`, and puts the missing name in the condition message. |
| absent | The MCPServer asks for no class. |

The fix is on the cluster: install the runtime and create the `RuntimeClass`, or clear
`runtimeClassName`. The operator watches RuntimeClass objects, so the server proceeds the
moment the class appears, with no retry timer. A Deployment that already exists is left as it
is if the class is deleted while it runs.

The compute agent has no sandbox to call while the server is held, so a crew that asks for a
class its cluster does not have cannot compute until the class exists. Check
`RuntimeClassAvailable` first when the compute agent reports that its tool is unavailable.

These controls are one part of how a crew resists injected instructions. The
[Crew threat model](../crew-threat-model/) shows where each one acts and what remains
undefended.
