# Kubemoot quickstart

From an empty Kubernetes cluster to a crew of agents answering a question, in one
script. It installs the pieces a Kubemoot deployment always has, on the smallest
footprint that still holds a real consensus discussion:

| Step | What | Why |
|---|---|---|
| 1 | NATS with JetStream (release `nats`, namespace `nats`) | every discussion is carried over NATS; the operator bootstraps its streams |
| 2 | Ollama on CPU, and the CloudNativePG operator | Ollama is the quickstart engine: familiar, and it runs anywhere. Its models live on a 10 Gi PersistentVolumeClaim (`ollama-models`, the cluster's default StorageClass), so a restart of its pod, the operator or the node does not download them again; the Deployment uses the `Recreate` strategy because that volume can be held by one pod at a time, and uninstalling deletes the volume. Rerunning the install over a quickstart from before this volume existed replaces the Ollama Deployment and downloads the models once more, onto the new volume. CloudNativePG runs the vector store (a Cluster with pgvector, `kubemootConfig.vectorStore.cloudNativePG` in `operator-values.yaml`); it needs Kubernetes 1.35 or later, because the extension is mounted as an image volume. An installation on accelerators prefers vLLM over Ollama (see the installation guide) |
| 3 | The operator Helm chart with `operator-values.yaml`, which also declares a `ModelServer` for that Ollama and one model, `granite4.1:3b`, in the cluster's model catalog | the chart always runs the placement service (one replica here), the scheduler that places every model call; the dashboard is on with no route (the script prints the `kubectl port-forward` that opens it); admission webhooks, Grafana dashboards, the internal MCP servers, the NATS MCP server and the verify runner are off. The `ModelServer` is the endpoint the scheduler binds agents to at inference time |
| 4 | The operator marks the `ModelServer` ready and downloads the model onto it | the model is a catalog entry, not part of the crew; the script waits for the download |
| 5 | The `hello` crew: a coordinator, one Tooler, six `PromptModule`s, and no `Model`s | the smallest crew that deliberates; prompts are ADL rules you can `kubectl apply`. Its agents are scheduled from the catalog |
| 6 | One question through the crew's discussion gateway | the answer comes back as the discussion's synthesis, and `check-placement.sh` prints the server each model call was placed on and why. It fails when a call carries no server or its pick reason says "static": an answer that no scheduler placed is not a Kubemoot answer |

## Run it

```bash
git checkout "$(git describe --tags --abbrev=0 --match 'operator-chart-v[0-9]*' --exclude '*-rc.*')"
./quickstart/quickstart.sh
```

### Where it installs

The script reads your kubeconfig, shows your current context, and asks where to install:

```
  1) a new kind cluster named kubemoot (default)
  2) the existing context my-laptop (current)
  3) the existing context staging
```

Pressing Enter makes a new kind cluster, so nothing of yours is touched. An existing context is
used only when you choose it by number. With no contexts, the new kind cluster is the only choice.
[kind](https://kind.sigs.k8s.io/) is the one local cluster tool the quickstart uses; install it
first if you want the new cluster. Your current kubectl context is not changed by the install
(a new kind cluster is added to your kubeconfig, as `kind create cluster` always does).

Without a terminal, name the choice:

| Flag | Environment | Meaning |
|---|---|---|
| `--new-kind` | `QUICKSTART_NEW_KIND=1` | make a new kind cluster |
| `--context NAME` | `QUICKSTART_CONTEXT=NAME` | install into that existing context |
| `--kind-name NAME` | `QUICKSTART_KIND_NAME` | the new cluster's name (default `kubemoot`) |
| `--rerun` | `QUICKSTART_RERUN=1` | go on into an install this quickstart already recorded |

The script stops, before it changes anything, when:

- the context is unreachable;
- Kubemoot is already installed there (its CRDs or the `kubemoot-operator` release exist), or a
  kind cluster of that name already exists;
- the cluster lacks something the quickstart needs, which it names: Kubernetes 1.35 or later, a
  default StorageClass, or permission to create CRDs, namespaces and cluster roles.

The script installs the published chart of the release it is checked out at, read from the
git tag (`chart-version.sh`; no version is typed in a file), so the manifests next to it
and the chart agree. The `git checkout` above selects the latest release. If the quickstart
files differ from the latest release, as on a branch of `main` that changed them, the script
stops and says so; set `KUBEMOOT_CHART_VERSION` to a chart you know matches to override.

Needs `kubectl`, `helm`, and `python3` (and `kind`, to make a new cluster), and a node with 2 CPUs and 10 GB free (the script checks this before it changes anything; see
[How much memory it needs](#how-much-memory-it-needs)). Expect
several minutes on a laptop: the model pull and the first discussion dominate. Release
images are amd64 only today, so an arm64 machine runs them under emulation or fails to
start them. The script waits on Kubernetes status
fields, never on fixed sleeps; the timeouts are safety nets.

To rerun into an install the quickstart made (to ask another question, or after a stop part way),
pass `--rerun` with the same context: every step is an upgrade or a re-apply, and the script
applies the chart's CRDs itself because `helm upgrade` never updates them.

CI runs this script on a fresh kind cluster, then runs `uninstall.sh` and checks that no CRD, Helm
release or quickstart namespace is left, against the exact images a release's chart pins,
with the quickstart files as they were at that release: when a release publishes, on demand,
and weekly against the latest release ([quickstart.yaml](../.github/workflows/quickstart.yaml)).
On every change to the quickstart, the chart, or the CRDs, CI also installs the checkout's own
CRDs on a kind cluster and has the API server validate the manifests the script applies and
the chart renders, so the quickstart and the chart on `main` cannot drift apart. To test
images you built yourself, load them into the cluster under the chart's registry prefix and
run with `KUBEMOOT_CHART=operator/chart/kubemoot-operator KUBEMOOT_IMAGE_TAG=<your tag>`.

Publish Release also runs `test-scaffolded-crew.sh` on the same cluster, after the quickstart and
only for the release candidate. It scaffolds the crew `kmctl create` writes (with the kmctl release
candidate, built from its newest rc tag by `kmctl-ref.sh`), installs it, waits for phase Ready and
CapacityAvailable True, asks which pods run in its namespace, and checks that the answer names at least
one pod `kubectl get pods` lists there by its full generated name and invents none. To run it by hand after the quickstart, with a `kmctl` on your path: `./quickstart/test-scaffolded-crew.sh`.

## One model on one machine

The quickstart declares one server with one model, so there is nothing for Kubemoot to switch.
On your own GPU you can keep it that way: set `swappable: false` and `pinnedModel: <the model>`
on your `ModelServer` and that model stays loaded, with no model scheduling involved. As you add
accelerators you may find Kubemoot schedules them better, and you can turn swapping on for any
one of them by removing `swappable: false`. See
[Taking charge as an owner](../docs/concepts/models-and-scheduling.md#taking-charge-as-an-owner).

## The files `kmctl install` downloads

| File | What it is |
|---|---|
| `nats-values.yaml`, `operator-values.yaml`, `ollama.yaml` | the values and manifests of the install |
| `models.yaml` | the models `kmctl install` suggests by accelerator memory; `tested` marks a model measured with Kubemoot's fitness suite on this release |
| `crew/` | the starter crew |

They ship with each release as `installer-manifests.tar.gz` beside a signed `checksums.txt`.

## Then

```bash
kubectl get modelservers,models -n kubemoot
kubectl get agents,crew -n hello
kubectl edit promptmodule hello-guide-system -n hello   # change a rule, ask again
```

The starter crew carries the annotation `kubemoot.ai/example-questions` on its Crew: a literal block with one question per line, the questions a new user can try first. `kmctl` reads it and picks one at random after the install; a crew without it suggests none.

Ask another question: rerun with `--rerun` and `QUESTION="..." EXPECT=""`, or use `kmctl conversation ask hello "..." -n hello`.

## How much memory it needs

The script reads the memory before it changes anything and stops, saying how much is free, how much
it needs and what to do, when there is too little. On Linux and WSL it reads `MemAvailable` from
`/proc/meminfo` (inside WSL that is the WSL VM, so its `.wslconfig` limit is what counts); on macOS it
sums the free, inactive and speculative pages of `vm_stat`. For an existing context it adds up the
allocatable memory of that cluster's nodes instead of the machine's. The numbers live in one place,
`QS_BASE_MEMORY_MIB` and `QS_CPU_MODEL_MIB` in [target.sh](target.sh):

| | Needs | What it is |
|---|---|---|
| Base, without a model | 3 GB (3072 MiB) | the kind node and its Kubernetes system pods, the operator, the placement service, the dashboard, NATS, CloudNativePG with the vector store and the starter crew. This is the number for an install whose model server runs outside the cluster; the script does not offer that today and requires the next row |
| With the CPU model (what the script requires) | 10 GB (3072 + 7168 MiB) | adds the Ollama Deployment, whose memory limit is 7 GiB. Measured with `granite4.1:3b` and `nomic-embed-text` both loaded (`ollama ps`, six questions, `OLLAMA_KEEP_ALIVE=1h`): 3.8 GB of process memory plus 2.0 GB of the model files in the page cache, a working set of 5.9 GB; the 7 GiB limit is that plus about 20%. The estimate in [models.yaml](models.yaml) (5.3 GB at the 32768-token window) leaves out the embedding model and the file cache |

How the base was measured (Linux under WSL2, Docker, kind, the quickstart and chart of a published release,
the node image kind ships): a new kind cluster on a throwaway `KUBECONFIG`, then the unmodified quickstart
through its question and answer, with a sampler running every 10 s for the whole run. Two readings per
sample: the kind node container's memory (`docker stats`, which includes reclaimable page cache) and each
container's working set inside the node (`crictl stats`). Results:

- Steady state after the answer: the node used 3.7 GiB, of which the Ollama container was 2.1 GiB, so
  the cluster without the model used 1.6 GiB: 0.9 GiB of container working sets (the largest are
  kube-apiserver 361 MiB, kube-controller-manager 100 MiB, the operator 86 MiB, etcd 65 MiB, the
  dashboard 60 MiB; the starter crew's agent 27 MiB and NATS 21 MiB) and 0.7 GiB of node processes
  (kubelet, containerd, the node's own systemd).
- Peak during the install: the node container reached 4.4 GiB, most of it page cache from unpacking
  images (the 1.5 GB Ollama image among them).
- The base of 3 GiB is the steady 1.6 GiB rounded up with headroom for the image pulls of an install
  and a second question. The CPU model is added at its limit, not its measured use, because a larger
  `QUICKSTART_MODEL` may use up to the limit.

Not measured: a Mac (Docker Desktop's VM has its own limit, which the script does not read today:
raise it in Docker Desktop, Settings > Resources, to at least the number above), and arm64 (the images
are amd64 only). A machine with exactly the minimum free will swap while the model loads; the
minimum is for a working install, not a fast one.

## Uninstall

```bash
./quickstart/uninstall.sh
```

The install writes a small record of what it created (`~/.config/kubemoot/quickstart/<context>.state`,
or under `XDG_CONFIG_HOME`; one `key=value` per line). The uninstall reads it and removes exactly that,
in this order: the starter crew, the Moot `hello` and its namespace (the operator's finalizers do the
work and the script waits for the deletion to finish), the Helm releases, the Ollama objects (and their models volume), the
NATS trust Secret, the Kubemoot CRDs (and CloudNativePG's, when the quickstart installed it), and the
namespaces the quickstart made. A kind cluster the quickstart created is deleted whole instead.

- It never deletes a cluster or context the quickstart did not create, and it leaves alone a
  namespace or a Helm release that existed before the install.
- It acts only on the cluster it installed into. The install records a fingerprint (the
  `kube-system` namespace UID and the API server URL); `uninstall.sh` and `--rerun` stop, naming the
  recorded and the live values, when a context name now points at another cluster.
- It reads a record only when every line is something the quickstart creates (its five namespaces,
  its three releases, the Moot `hello`, its CRD groups); any other value rejects the whole file and
  nothing is changed.
- It asks before it runs a plan; `--yes` answers for you, except in the two cases below.
- A kind cluster is deleted only when its context is `kind-NAME` for the recorded name and the
  fingerprint matches. The plan warns that this removes everything in the cluster, including
  workloads you added since. If the context is gone from your kubeconfig, `kind get clusters` must
  still list the cluster, and you are asked to confirm even with `--yes`.
- Another Moot in the cluster would be destroyed with the CRDs, so the script stops and names it;
  `--include-others` deletes those too.
- `--plan` prints the steps and stops. `--keep-cluster` empties a quickstart-made kind cluster
  without deleting it. `--context NAME` picks the install when several are recorded.
- With no record (the file was deleted), name the context: `uninstall.sh --context NAME`. The install
  labels everything it creates (namespaces, the Helm release Secrets, the Moot, the crew) with
  `kubemoot.ai/created-by=quickstart`, and with no record the script considers only objects that
  carry it: a namespace or release of the same name that is yours is left alone. It never deletes
  CRDs or the cluster in that case, and it always asks, even with `--yes`.

## What it downloads

| Download | Size | Pinned by |
|---|---|---|
| the Ollama image (`ollama/ollama`, the standard multi-arch image; Ollama ships no CPU-only variant) | 3.47 GB compressed on amd64 | tag and digest in [ollama.yaml](ollama.yaml) |
| the chat model `granite4.1:3b` (Apache-2.0) | 2.1 GB | the Ollama tag in [operator-values.yaml](operator-values.yaml) and [models.yaml](models.yaml) |
| the embedding model `nomic-embed-text` | 0.27 GB | |

The CPU default is `granite4.1:3b` because it gave the most correct answers without repeating the question back in a comparison of small CPU models on crew questions, measured on one laptop CPU; the table and reasoning are in [The CPU model](https://kubemoot.org/docs/introduction/install/#the-cpu-model) on the install page.

The sizes are held in [models.yaml](models.yaml) (`downloads:` and the chat model's `sizeGB`), which `kmctl install` reads to print its estimate; a test keeps this table in step with it.

## Troubleshooting

- **The answer says no agent contributed.** The small model sometimes stands aside.
  Rerun the question; the script is idempotent.
- **The NATS or Ollama pod stays `Pending`.** NATS keeps its stream, and Ollama its models,
  on a PersistentVolumeClaim, so the cluster needs a default StorageClass. `kind` provides one; the script checks this on an
  existing context before it installs.
- **"Kubemoot is already installed in context ..."** The script does not install over an
  existing install. Remove it with `uninstall.sh`, or pass `--rerun` if this quickstart made it.
- **Ollama restarts or is killed.** The node needs 10 GB free; on a smaller node the
  kernel kills Ollama while it loads the model.

## What it does not cover

RAG sources, MCP tool servers, GPU scheduling across servers, admission webhooks
(they need cert-manager), and publishing the dashboard on a hostname. Each has its own guide in `docs/`.
