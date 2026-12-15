# Installer manifests

The manifests `kubectl kmoot install` applies to take an empty Kubernetes cluster to a crew of agents
answering a question. There is one install path:

```bash
curl -fsSL https://kubemoot.org/get-kmoot | sh -
```

The download script installs `kubectl kmoot` and runs `kubectl kmoot install`. Publish Release attaches this
directory's manifests to the GitHub Release as `installer-manifests.tar.gz`, with `checksums.txt` and
its keyless signature, so `kubectl kmoot install` installs the manifests that belong to the chart it installs.
`kubectl kmoot install --manifests quickstart` uses this checkout's copy instead (air-gapped installs and
unreleased testing).

| File | What |
|---|---|
| `nats-chart/Chart.yaml` | the one place that names the NATS chart version `kubectl kmoot install` installs (a dependency pin Dependabot bumps; `nats-pin-check.sh` fails a bump whose server minor differs from the `nats-server` in the `go.mod` files) |
| `nats-values.yaml` | values of the upstream NATS chart: JetStream on, one replica, operator mode |
| `operator-values.yaml` | the operator chart's values for the trial: placement service, dashboard with no route, a `ModelServer` for Ollama and one model, `granite4.1:3b`, in the catalog |
| `ollama.yaml` | the CPU Ollama Deployment, used when no model server runs on the machine. Its models live on a 10 Gi PersistentVolumeClaim (`ollama-models`, the cluster's default StorageClass), so a restart of its pod, the operator or the node does not download them again; the Deployment uses the `Recreate` strategy because that volume can be held by one pod at a time, and `kubectl kmoot uninstall` deletes the volume. Rerunning `kubectl kmoot install --rerun` over an install from before this volume existed replaces the Ollama Deployment and downloads the models once more, onto the new volume |
| `crew/` | the Moot `hello`, the six `PromptModule`s, the agents and the Crew: a coordinator and one Tooler, no `Model`s (agents are scheduled from the catalog) |
| `fetch-chart.sh` | downloads a chart from a repository with retries (the chaos and identity test scripts use it) |

What `kubectl kmoot install` creates, step by step: NATS with JetStream (release `nats`), a CPU Ollama (when
no host server is found) and the CloudNativePG operator for the vector store (a Cluster with pgvector,
`kubemootConfig.vectorStore.cloudNativePG` in `operator-values.yaml`; it needs Kubernetes 1.35 or later,
because the extension is mounted as an image volume), the operator chart with `operator-values.yaml`,
the model download, the `hello` crew, and one question through the crew's discussion gateway. See the
[Quickstart](https://kubemoot.org/docs/introduction/install/) for the walkthrough.

## CI

[quickstart.yaml](../.github/workflows/quickstart.yaml) checks the path on every release: on a fresh
kind cluster it runs `kubectl kmoot install --plain` with flags and `--manifests quickstart` (this checkout's
files, so the files and the chart are tested together), using a kmoot built from source by
`test/quickstart/kmoot-ref.sh newest` (the newest kmoot release candidate while one is newer than the last
final, otherwise the final), because Kubemoot publishes before kmoot. The download script is tested in the
kmoot repository. Then
`test/quickstart/ask-crew.sh`, which asks the crew a question, checks the answer (Paris) and has
`check-placement.sh` prove the scheduler placed every model call (no server, or a reason that says
"static", fails). A second install must refuse the cluster, and `kubectl kmoot uninstall` must leave no CRD, Helm
release or namespace. Publish Release runs the same job on the release candidate, then
`test/quickstart/test-scaffolded-crew.sh`, which scaffolds the crew `kubectl kmoot crew init` writes (with the kmoot
release candidate built by `kmoot-ref.sh`), installs it, asks which pods run in its namespace and checks
the answer against `kubectl get pods`. On every change to these manifests, the chart or the CRDs, CI also
installs the checkout's CRDs on a kind cluster and has the API server validate the manifests and the
chart's rendering, so the manifests and the chart on `main` cannot drift apart.

To test images you built yourself, load them into the cluster under the chart's registry prefix and
install with `--chart operator/chart/kubemoot-operator --manifests quickstart` and `--set image.tag=<your tag>`
(see `test/chaos/coordinator/kind.sh` for the full set of values).

## One model on one machine

The quickstart declares one server with one model, so there is nothing for Kubemoot to switch.
On your own GPU you can keep it that way: set `swappable: false` and `pinnedModel: <the model>`
on your `ModelServer` and that model stays loaded, with no model scheduling involved. As you add
accelerators you may find Kubemoot schedules them better, and you can turn swapping on for any
one of them by removing `swappable: false`. See
[Taking charge as an owner](../docs/concepts/models-and-scheduling.md#taking-charge-as-an-owner).

## The files `kubectl kmoot install` downloads

| File | What it is |
|---|---|
| `nats-values.yaml`, `operator-values.yaml`, `ollama.yaml` | the values and manifests of the install |
| `models.yaml` | the models `kubectl kmoot install` suggests by accelerator memory; `tested` marks a model measured with Kubemoot's fitness suite on this release |
| `crew/` | the starter crew |

They ship with each release as `installer-manifests.tar.gz` beside a signed `checksums.txt`.

## Then

```bash
kubectl get modelservers,models -n kubemoot
kubectl get agents,crew -n hello
kubectl edit promptmodule hello-guide-system -n hello   # change a rule, ask again
```

The starter crew carries the annotation `kubemoot.ai/example-questions` on its Crew: a literal block with one question per line, the questions a new user can try first. `kubectl kmoot` reads it and picks one at random after the install; a crew without it suggests none.

Ask another question with `kubectl kmoot conversation ask hello "..." -n hello`.

## How much memory it needs

`kubectl kmoot install` reads the memory before it changes anything and stops, saying how much is free, how much
it needs and what to do, when there is too little. On Linux and WSL it reads `MemAvailable` from
`/proc/meminfo` (inside WSL that is the WSL VM, so its `.wslconfig` limit is what counts); on macOS it
sums the free, inactive and speculative pages of `vm_stat`. For an existing context it adds up the
allocatable memory of that cluster's nodes instead of the machine's. The numbers live in one place in kmoot,
`BaseMemoryMiB` and `CPUModelMemoryMiB` in its `internal/install` package:

| | Needs | What it is |
|---|---|---|
| Base, without a model | 3 GB (3072 MiB) | the kind node and its Kubernetes system pods, the operator, the placement service, the dashboard, NATS, CloudNativePG with the vector store and the starter crew. This is the number for an install whose model server runs on the machine (Ollama or vLLM, which `kubectl kmoot install` finds and registers) |
| With the CPU model | 10 GB (3072 + 7168 MiB) | adds the Ollama Deployment, whose memory limit is 7 GiB. Measured with `granite4.1:3b` and `nomic-embed-text` both loaded (`ollama ps`, six questions, `OLLAMA_KEEP_ALIVE=1h`): 3.8 GB of process memory plus 2.0 GB of the model files in the page cache, a working set of 5.9 GB; the 7 GiB limit is that plus about 20%. The estimate in [models.yaml](models.yaml) (5.3 GB at the 32768-token window) leaves out the embedding model and the file cache |

How the base was measured (Linux under WSL2, Docker, kind, the quickstart and chart of a published release,
the node image kind ships): a new kind cluster on a throwaway `KUBECONFIG`, then the shell installer that `kubectl kmoot install` replaced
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
  model may use up to the limit.

Not measured: a Mac (Docker Desktop's VM has its own limit, which the script does not read today:
raise it in Docker Desktop, Settings > Resources, to at least the number above), and arm64 (the images
are amd64 only). A machine with exactly the minimum free will swap while the model loads; the
minimum is for a working install, not a fast one.

## What it downloads

| Download | Size | Pinned by |
|---|---|---|
| the Ollama image (`ollama/ollama`, the standard multi-arch image; Ollama ships no CPU-only variant) | 3.47 GB compressed on amd64 | tag and digest in [ollama.yaml](ollama.yaml) |
| the chat model `granite4.1:3b` (Apache-2.0) | 2.1 GB | the Ollama tag in [operator-values.yaml](operator-values.yaml) and [models.yaml](models.yaml) |
| the embedding model `nomic-embed-text` | 0.27 GB | |

The CPU default is `granite4.1:3b` because it gave the most correct answers without repeating the question back in a comparison of small CPU models on crew questions, measured on one laptop CPU; the table and reasoning are in [The CPU model](https://kubemoot.org/docs/introduction/install/#the-cpu-model) on the install page.

The sizes are held in [models.yaml](models.yaml) (`downloads:` and the chat model's `sizeGB`), which `kubectl kmoot install` reads to print its estimate; a test keeps this table in step with it.

## Troubleshooting

- **The answer says no agent contributed.** The small model sometimes stands aside. Ask again.
- **The NATS or Ollama pod stays `Pending`.** NATS keeps its stream, and Ollama its models,
  on a PersistentVolumeClaim, so the cluster needs a default StorageClass. `kind` provides one; `kubectl kmoot install` checks this on an
  existing context before it installs.
- **"Kubemoot is already installed in context ..."** `kubectl kmoot install` does not install over an
  existing install. Remove it with `kubectl kmoot uninstall`, or pass `--rerun` if kmoot made it.
- **Ollama restarts or is killed.** The node needs 10 GB free; on a smaller node the
  kernel kills Ollama while it loads the model.

## What it does not cover

RAG sources, MCP tool servers, GPU scheduling across servers, admission webhooks
(they need cert-manager), and publishing the dashboard on a hostname. Each has its own guide in `docs/`.
