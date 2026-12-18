---
title: "Models in Kubemoot"
description: "The Kubemoot model layer: the ModelServer, Model, and EmbeddingModel CRDs, how the scheduler binds agents to them, load on demand, the catalog, and accelerator fit on the reference hardware."
weight: 3
---

This document covers the model layer end to end: the CRDs (ModelServer, Model, EmbeddingModel), how Agents reach a `(model, server)` binding via the scheduler, the load-on-demand principle, the model catalog, and accelerator compatibility for a reference deployment.

For the framework behind these choices - why tool-calling fidelity outranks coding benchmarks, how to budget VRAM, and how to match model size to discussion role - see [Choosing a Model](../../concepts/choosing-a-model/).

## CRD Hierarchy

```
ModelServer (where - a model server endpoint)
    │
    ├── Model (what - labeled inference model on a server)
    │
    └── EmbeddingModel (what - embedding model for RAGSource indexing)
```

Agents declare **capabilities**; the scheduler matches them to a `Model` whose labels satisfy a `CrewSchedulingPolicy`'s `require` / `prefer` selectors. See [Scheduler](../../architecture/scheduler/) for the full algorithm.

## Adding a model to the catalog

The catalog, not the crews, is where a model change happens. A crew declares capabilities
and Kubemoot matches them against this catalog on every call, so adding, replacing, or
removing a model here changes what every crew runs on with no crew edited or redeployed. A
crew never names a model (see [Models & Scheduling](../../concepts/models-and-scheduling/)).

To add a model:

1. Make it available on a server. An Ollama server downloads a model that a `Model` object
   names; a vLLM server serves what it was started with (see
   [vLLM models declared in the kubemoot-vllm chart](#vllm-models-declared-in-the-kubemoot-vllm-chart)).
2. Create a `Model` in the operator's namespace, next to the servers, when the engine cannot
   report everything. The model then carries these labels: a **size** derived from
   `spec.parameters` (small under 12 billion, medium up to 30 billion, large above), its
   **context window**, and its **abilities**.
3. Declare an ability in `spec.capabilities` only once it is verified on that server. A model
   labeled `tool-calling` is chosen for work that requires tool calling, so a wrong label sends
   work to a model that cannot do it.

The labels describe size, context, and abilities. They do not describe measured quality for a
kind of work, such as a model that reviews well compared with one that gathers well, and a crew
cannot yet ask for that.

## ModelServer

Declares an inference server. The operator discovers accelerator capacity (VRAM, loaded models, agent count) via DCGM metrics and the engine's own APIs (vLLM and Ollama). vLLM is the currently preferred engine; Ollama is the engine of the quickstart and remains supported.

### Spec

| Field | Type | Required | Description |
|-------|------|----------|-------------|
| `type` | string | Yes | The model server's engine type: `ollama` or `vllm`. Any other value, including `openai` and `anthropic`, is rejected at admission: those types are not supported yet. The operator publishes it as `engine` in the server state, and agents use it to pick the adapter that calls the server through the OpenAI-compatible chat API. See the [measured results](../../concepts/choosing-a-model/#measured-results) for how the two engines compare. |
| `endpoint` | string | For ollama | API endpoint URL. Allowed only on an `ollama` ModelServer: a `vllm` ModelServer names its servers with `serviceRef` or `servers`. |
| `serviceRef.name` | string | One of serviceRef or servers | For a `vllm` ModelServer: the Service that fronts the vLLM servers, for example the one the `kubemoot-vllm` chart installs. The operator reads the Service's ports and asks each port's `/v1/models` which model it serves, so you write no endpoints. Allowed only on a `vllm` ModelServer. See [vLLM servers](#vllm-servers). |
| `serviceRef.namespace` | string | No | The Service's namespace. Default: the ModelServer's namespace. |
| `servers` | list | One of serviceRef or servers | For a `vllm` ModelServer: the vLLM servers, one per served model (1 to 32), for vLLM deployed some other way than behind one Service. Allowed only on a `vllm` ModelServer; set exactly one of `serviceRef` and `servers`. |
| `servers[].model` | string | Yes, within an entry | The served name of the model the vLLM server answers to: the `model` of the `Model` on it, and the `--served-model-name` the vLLM server runs with. Unique within the ModelServer. |
| `servers[].endpoint` | string | Yes, within an entry | The vLLM server's OpenAI-compatible base URL without `/v1`, for example `http://vllm-qwen3-14b.models:8000`. Must start with `http://` or `https://`. |
| `sleepLevel` | int | No | For a `vllm` ModelServer: how a vLLM server is put to sleep when another model takes the accelerator. `1` parks the weights in host memory (fast to wake), `2` drops them and reloads from disk on wake (holds no host memory). Unset means `1`. It cannot change once the ModelServer exists, so it must be the level the vLLM servers were installed with. Allowed only on a `vllm` ModelServer. |
| `swappable` | bool | No | Whether Kubemoot may switch the models on this server. Default `true`. With `false` the server serves one fixed model, resident the whole time: Kubemoot keeps it resident, never sleeps or unloads it, never switches another model onto the server, and only the fixed model is offered for placement. Crew work on it is still scheduled and its quality is still recorded. Can change at any time. See [A server that serves a fixed model](#a-server-that-serves-a-fixed-model). |
| `pinnedModel` | string | Required when `swappable` is `false` and the server offers more than one model | The served name of the fixed model. Allowed only with `swappable: false`. Must name a model the server serves; otherwise the server's only model is the fixed one. |
| `secretRef` | string | No | Reserved for future engine types; not used by `ollama` or `vllm` |
| `scheduling.weight` | int | No | Preference between ModelServers for reasons other than capacity (higher is preferred); default 100 |
| `scheduling.memoryMiB` | int | No | Memory budget the fit gate spends when the operator cannot discover one; see below |
| `calibration.enabled` | bool | No | Whether this ModelServer may be calibrated (default `true`); see Calibration below |

### A server that serves a fixed model

By default Kubemoot switches the models on a server as calls need them (a vLLM model is put to
sleep and another woken, an Ollama model is loaded and unloaded). Set `swappable: false` to take
that decision yourself: the server serves one model, kept resident, and Kubemoot never changes it.

```yaml
apiVersion: kubemoot.ai/v1alpha1
kind: ModelServer
metadata:
  name: my-gpu
spec:
  type: ollama
  endpoint: http://ollama.ollama:11434
  swappable: false
  pinnedModel: qwen3:14b
```

- **`pinnedModel` is the fixed model.** It is required when the server offers more than one model
  and is otherwise the server's only model. Admission rejects a `pinnedModel` that names none of
  the `servers` of a vLLM server (a name without a tag is the same model as `name:latest`), and one set without `swappable: false`. For a server whose
  models are discovered (a vLLM `serviceRef`, or an Ollama server), the operator checks the name
  against the discovered models: an unknown name, or several models with none named, leave the
  server `Ready: False` with phase `InvalidPinnedModel` and the reason in `status.message`, and
  nothing is placed on it.
- **Only the fixed model is offered.** The server's other models stay where they are but are not in
  the catalog candidates of any crew, are not calibrated, and receive no calls.
- **The fixed model stays resident.** Kubemoot wakes a vLLM fixed model found asleep, once, and
  loads an Ollama one with `keep_alive: -1` so it stays loaded whatever the server's own
  keep-alive is (the runtime sets it again after every call, because Ollama's chat API resets the expiry on each call). It never sleeps or unloads it, and it never switches another model onto the
  server. While the fixed model is being made resident, or if that fails, the server is not ready
  (phase `FixedModelNotResident`, the reason in `status.message`) and nothing is placed on it.
  A request to put the fixed model to sleep is refused, and replies report the engine's real state.
- **Work is still scheduled.** Queueing, concurrency and which call goes next work as on any
  server, and the quality of the fixed model is recorded.
- **Crews do not change.** A crew never names a model or sees this field.
- **Changing it.** `swappable` and `pinnedModel` can change on a live server. Turning `swappable`
  to `false` is a transition: the other awake models are put to sleep once when the server becomes
  fixed, the fixed model is woken if it is asleep, and after that Kubemoot changes no model on it. Turning it
  to `true` offers the other models again and Kubemoot resumes switching them. `sleepLevel` stays
  immutable.

The operator publishes the fixed model as `fixedModel` in the server state, and lists only that
model in the state's loaded, available and per-model fields, so a reader that does not know
`fixedModel` still places nothing else there. The memory footprint of another model that is
still awake stays in the state until it is asleep, since it still holds the accelerator. It is absent for a server whose models are switched.
A failed attempt to make the fixed model resident is retried with a growing delay, and the
server's `status.message` shows the last failure while it waits.

### vLLM servers

vLLM serves one model per server process, and its sleep mode lets several processes share one accelerator: the processes that are not in use sleep and the one in use is awake. A `vllm` ModelServer therefore describes a set of vLLM servers, one OpenAI-compatible endpoint per served model, not one process. You install the vLLM servers first, the way you install Ollama, and then point a ModelServer at them. vLLM is the currently preferred engine for a model that several agents call at once; Ollama stays the engine of the quickstart.

The `kubemoot-vllm` chart installs the vLLM servers (see [Run vLLM on a GPU node](../../operating/gpu-worker-nodes/#run-vllm-on-a-gpu-node)); any other vLLM deployment works too. With the chart, the ModelServer names the chart's Service, and the operator finds the vLLM servers from its ports:

```yaml
apiVersion: kubemoot.ai/v1alpha1
kind: ModelServer
metadata:
  name: vllm-gpu
spec:
  type: vllm
  sleepLevel: 1
  serviceRef:
    name: vllm-gpu-kubemoot-vllm
    namespace: vllm
```

`helm install` prints this ModelServer for the release, with a Model for each model, so you copy it rather than type it. The operator records what it found in `status.vllmServers`: each served name and the URL of its port. It asks the TCP ports of the Service and keeps every name a vLLM server lists, so a vLLM server started with several served names is known by all of them. A port that has never answered is left out until it does, and the ModelServer is `Pending` until a port reports a model. A port that answered before and stops answering, for example while its vLLM server restarts, keeps the names last found there, so its Models are not reported as misnamed. If the Service itself cannot be read, the last known vLLM servers stay in the status and the ModelServer reports `Failed`.

For vLLM deployed another way, list the vLLM servers yourself with `servers`, one endpoint per model:

```yaml
apiVersion: kubemoot.ai/v1alpha1
kind: ModelServer
metadata:
  name: vllm-a
spec:
  type: vllm
  sleepLevel: 1
  servers:
    - model: qwen3:14b
      endpoint: http://vllm-qwen3-14b.models:8000
    - model: qwen3:8b
      endpoint: http://vllm-qwen3-8b.models:8000
```

In both forms you run the vLLM servers; the operator does not start, stop, or restart them. A vLLM server must run with `--enable-sleep-mode`, the environment variable `VLLM_SERVER_DEV_MODE=1` (vLLM serves its sleep endpoints only then), and `--served-model-name` set to the name its Model uses. A vLLM server without sleep mode answers 404 on the sleep endpoints and is treated as always awake: it still serves its model, but the operator cannot make it give up the accelerator, so switching to another model on the same accelerator fails. `sleepLevel` cannot be changed once the ModelServer exists, because a sleeping vLLM server wakes by the level the ModelServer names and that must be the level it slept at; delete and recreate the ModelServer to change it. When a call needs a model that is asleep, the agent runtime asks the operator to wake it, over NATS; the operator puts the awake vLLM server of the ModelServer to sleep first.

What the operator does with the vLLM servers:

- **Readiness.** The ModelServer is `Ready` while at least one vLLM server answers `/health` and lists its served name on `/v1/models`. The status message says how many answer, for example `1 of 2 vLLM servers answering`. A vLLM server that does not answer, or serves a different name than listed, is left out of the published state.
- **State.** Each vLLM server's `/is_sleeping` becomes the model's `modelStates` entry in the server state, `awake` or `asleep`. A vLLM server that answers 404 on the sleep endpoints counts as awake. The awake models are the ModelServer's `loadedModels`.
- **Load.** `/metrics` supplies `requestsRunning`, `requestsWaiting`, and `kvCacheUsage` (`vllm:num_requests_running`, `vllm:num_requests_waiting`, and the cache gauge `vllm:kv_cache_usage_perc`, or `vllm:gpu_cache_usage_perc` on older vLLM versions). The server state describes the whole ModelServer, so the request counts are summed over its vLLM servers and the cache use is the highest of them. A metric a vLLM server does not export stays absent; a reported 0 is published as 0. The state also carries `generationTokensPerSecond` and `healthReadAt` from the same reading (see [Engine health](#engine-health)).
- **Placement.** An agent places a call on a `vllm` ModelServer that hosts the model, awake or asleep. The ModelServer needs no accelerator memory total and no per-model footprint: each vLLM server reserved its memory when it started. It has room while it holds no waiting request and its key-value cache is not nearly full; the number of calls in flight does not limit it, because they join the engine's batch. `maxParallel` is published as the engine's ceiling on concurrent sequences rather than one slot. See [How placement treats each engine](../../architecture/scheduler/#how-placement-treats-each-engine).
- **Switching.** An agent asks the operator over NATS before a call to a model that is not awake (see [Waking and sleeping over NATS](../../architecture/scheduler/#waking-and-sleeping-over-nats)), and the operator replies when the ModelServer reports the state. The chart's launcher wakes nothing: every vLLM server starts asleep. To make a model ready, the adapter waits for any other awake vLLM server of the ModelServer to finish the requests it holds (read from `vllm:num_requests_running` and `vllm:num_requests_waiting` on its `/metrics`), puts it to sleep, then wakes the model's vLLM server. While it waits, the model's `modelStates` entry is `draining` and placement sends it no new call. A server that does not go idle within the safety limit, or whose request count cannot be read, stays awake and the switch fails with the reason. To release a model, it waits the same way, then puts that vLLM server to sleep. It never restarts a vLLM server, because a restart takes 34 to 47 seconds where a wake takes 0.7 to 4.9. At level 2 the wake restores the weight buffers, reloads the weights from disk, then restores the key-value cache, in that order.

An agent that uses a model on a `vllm` ModelServer calls that model's own vLLM server with the served name. `ModelServer.status.capacity` is filled from the same probe (loaded models, no accelerator memory per model); the accelerator total comes from `scheduling.memoryMiB` or DCGM. Storage and the Ollama version check do not apply to a `vllm` ModelServer; it is calibrated like an Ollama one (see Calibration below). A `vllm` ModelServer can also serve embedding models; see [Embedding models on any server](#binding).

### Status

| Field | Source | Description |
|-------|--------|-------------|
| `phase` | Operator | `Pending`, `Ready`, `Unavailable` or `Failed`; see [Phases and reasons](#phases-and-reasons) |
| `ready` | Operator probe | Endpoint reachable + API responding (for `vllm`, at least one server answering) |
| `health` | Operator, from the engine's metrics | The engine's own figures for a ready server; see [Engine health](#engine-health) |
| `vllmServers` | Operator, from `serviceRef` | For a `vllm` ModelServer with `serviceRef`: each server found, as its served name and URL. Empty with `servers`, where the spec says it. |
| `capacity.acceleratorMemoryTotalMiB` | DCGM Prometheus | Total accelerator memory, in MiB |
| `capacity.acceleratorMemoryUsedMiB` | The engine's report of its loaded models (Ollama `/api/ps`) | Accelerator memory the loaded models hold, in MiB |
| `capacity.acceleratorModel` | The first source that knows: the engine's own report, DCGM metrics, then the labels on the node the server runs on (`nvidia.com/gpu.product`, `amd.com/gpu.product-name`) | e.g., "NVIDIA GeForce RTX 5090"; empty on a host with no named accelerator |
| `capacity.loadedModels[].acceleratorMemory` | The engine's report (Ollama `/api/ps`) | Accelerator memory one loaded model holds, in bytes |
| `capacity.vramTotalMiB`, `capacity.vramUsedMiB`, `capacity.gpuModel`, `capacity.loadedModels[].sizeVram` | Operator | Deprecated old names of the four fields above. The operator writes both in this release; they are removed in the next. See [Upgrading](../../introduction/installation/#upgrading-to-accelerator-names). |
| `capacity.maxParallel` | Pod env `OLLAMA_NUM_PARALLEL` | Concurrent request slots |
| `capacity.contextLength` | Pod env `OLLAMA_CONTEXT_LENGTH` | Per-request context (tokens) each slot gives a model; unknown when the engine chooses its own default |
| `capacity.loadedModels[].contextLength` | Ollama `/api/ps` | Context the loaded model actually runs with; takes precedence over `capacity.contextLength` |
| `capacity.agentCount` | Operator | Agents currently bound to this server |
| `capacity.loadedModels` | Ollama `/api/ps` | Models currently resident |
| `capacity.availableModels` | Ollama `/api/tags` | Models downloaded on this server |
| `capacity.nodeName` | Kubernetes | Node hosting the Ollama pod |
| `capacity.lastProbed` | Operator | When capacity was last discovered |
| `storage.volume` | Ollama pod | The volume mounted at the models directory (`OLLAMA_MODELS`, default `/root/.ollama/models`), for example `pvc/ollama-data` |
| `storage.totalBytes` | PersistentVolumeClaim | Declared capacity of that volume (an `emptyDir` counts only when it has a size limit) |
| `storage.modelBytes` | Ollama `/api/tags` | Sum of the sizes of the downloaded models |
| `storage.partialBytes` | Operator | Disk held by downloads that have not finished: pulls in progress and the partial files a cancelled or failed pull left behind |
| `storage.freeBytes` | Operator | `totalBytes` minus `modelBytes` and `partialBytes`, an estimate of the free disk |

#### Phases and reasons

For a `vllm` ModelServer with `serviceRef`, the operator reads the Service's EndpointSlices before it probes. The phase and the `Ready` condition's reason say what it found. Only what Kubernetes and the engine show is stated: the endpoints, the pods and their nodes, the health checks. An Ollama ModelServer names an endpoint address, not a Service, so the operator cannot see what is behind it; see the Ollama rows below.

| Phase | `Ready` reason | When |
|-------|----------------|------|
| `Ready` | `Ready` | A server behind the Service answers its probe |
| `Unavailable` | `NoReadyEndpoints` | The Service has no ready endpoint and nothing behind it is broken: no pod matches its selector, a pod is `Pending`, a pod is still starting, or the node of a pod is not ready or is cordoned. The message says what Kubernetes shows. This is information, not a fault: the scheduler skips the server, the dashboard shows it in a neutral colour and does not list it under Needs attention, and an alert should not fire on it |
| `Failed` | `PodBroken` | The Service has no ready endpoint because a pod behind it is present and broken: a container is in `CrashLoopBackOff`, or its image cannot be pulled (`ImagePullBackOff`, `ErrImagePull`). The message names the pod and the container |
| `Failed` | `ProbeFailed` | An endpoint is ready but the probe fails, or no server answers or it serves a different model than the spec names. This is the phase an alert fires on |
| `Pending` | `Pending` | The Service has ready endpoints but no port reports a model yet |
| `Unavailable` | `NoAnswer` | An Ollama ModelServer whose address does not answer (no connection, a timeout). The message is `no answer at <address>`. Kubemoot cannot see behind an address, and an absent server is not a broken one |
| `Failed` | none | An Ollama ModelServer that answers wrongly (an error status, a reply that is not Ollama's) or has no address in its spec |

While the server is not `Ready`, the status drops `capacity.loadedModels`, the memory those models hold, the agent counts and `health`, so no reader takes them as live. Calibration and the accelerator facts stay, since they are still true when the server returns. The next successful probe writes the capacity again.

#### Engine health

For a ready `vllm` ModelServer the operator reads each vLLM server's own Prometheus `/metrics` page every time it reconciles the server (no Prometheus server is needed) and writes `status.health`. The same figures go into the published server state (`requestsRunning`, `requestsWaiting`, `kvCacheUsage`, `generationTokensPerSecond`, `healthReadAt`), which agents and the dashboard read, so the status and the state agree.

| Field | Meaning |
|-------|---------|
| `health.requestsRunning`, `health.requestsWaiting` | Requests the engine runs and holds in its queue, summed over the ModelServer's vLLM servers |
| `health.kvCacheUsagePercent` | How much of the key-value cache is in use, 0 to 100; with several vLLM servers, the fullest |
| `health.generationTokensPerSecond` | Tokens generated per second, averaged between this reading and the one before it, from each vLLM server's generated-token counter. A server that restarted or did not answer in either reading is left out of the rate, so it is never distorted by one server. Absent on the first reading, when no server has two readings to compare, and after a failed read |
| `health.observedAt` | When the figures were read |
| `health.unknownSince` | Set instead of the figures when the metrics page could not be read (no answer, a timeout, a page that does not parse): the time of the first failed read, kept while the reads keep failing. The server stays `Ready`; an unread engine is unknown, not faulty |
| `health.message` | Why there are no figures, when the engine reports none |

A metric the page does not carry is absent from the section, never 0; a reported 0 is shown as 0. An Ollama server reports `health.message` and no figures: its API lists the models it holds but not how busy the engine is. The figures are the latest reading, taken when the operator reconciles the server (every five minutes, or the probe interval the scheduler sets) and when it probes the server for a model switch, not a live feed; two readings less than five seconds apart keep the earlier rate.

For a `vllm` ModelServer the operator publishes each served model's window in the server state from `max_model_len` on `/v1/models`, using the calibrated `contextLength` only for a server that could not be asked; agents use it to stop a prompt the server would reject.

`storage` is reported whether or not the scheduler is enabled. It is absent when the
volume cannot be sized (for example a `hostPath` or an `emptyDir` without a limit).
`freeBytes` is an estimate: layers shared between models are counted once per model.
A pull whose remaining download exceeds `freeBytes`
stops and the Model reports `Error` with the amount it is short, instead of the server's
raw failure; the pull is tried again once `freeBytes` changes.

Ollama lists no partial download in `/api/tags`, and it has no call that removes the
partial files of a model that never finished: `DELETE /api/delete` answers "not found"
for a model without a manifest, and the server deletes unused partial files only when it
starts. The operator therefore does not reclaim them. It counts them instead: it adds
the bytes each pull downloaded to `partialBytes` while the pull runs, and keeps that
number when a pull is cancelled (the last Model or EmbeddingModel using the tag was
deleted or retargeted) or fails. The count is dropped when a later pull of the same tag
resumes from those files, when the model lands, and when the Ollama pod or container
restarts. An operator restart forgets the count, so partial files from before the
restart are not reported until the model server restarts.

A ModelServer stored with any type other than `ollama` (one created before the API server rejected them) reports `ready: false` with reason `Unsupported` and the same message the API server gives; Models and EmbeddingModels on it report the same message.

The scheduler refuses to place a call whose prompt exceeds a server's context for the
model, because the engine would silently drop the oldest messages instead of rejecting it
(see [Scheduler](../architecture/scheduler.md#the-context-window-is-a-hard-constraint)).
On Ollama the total KV cache scales with `OLLAMA_NUM_PARALLEL` times
`OLLAMA_CONTEXT_LENGTH`, so an accelerator trades parallel slots against per-request context.

Discovery always runs, because agents place every call against the models it finds; VRAM
needs DCGM metrics in Prometheus. A server the operator cannot measure (a CPU Ollama, or an accelerator host without DCGM)
declares its budget instead:

```yaml
spec:
  scheduling:
    memoryMiB: 6144   # accelerator memory on an accelerator host; host RAM the server may use on a CPU host
```

A discovered VRAM total always wins over the declaration. With neither, agents refuse
cold loads on that server because the fit gate has no budget to check against.

On a server without a discovered VRAM total, a loaded model whose `/api/ps`
`size_vram` is 0 (how a CPU server reports a model held in host RAM) counts at its
whole size against `memoryMiB`.

### Calibration

A `vllm` ModelServer is calibrated through the same path. The probes are streamed `/v1/chat/completions` requests: the prompt speed is the prompt tokens the server reports over the time to the first token, the generation speed is the tokens after the first over the time from the first token to the last, and the context is the `max_model_len` the server lists. The parallel probe sends four requests together, because a vLLM server batches without a fixed slot count. A model that is asleep is woken through the operator's lifecycle request, the same one agents use, never with a direct `/wake_up`; the time that took is the model's load time, and the model is put back to sleep through the operator when the calibration ends. Nothing is loaded ahead of a call that needs it. The models measured are the served names of the Models bound to the server.

`status.calibration` records what calibrating a server measured, for each model: how
long the engine takes to load it, how much accelerator memory it takes, the context the
engine gives it, how fast it processes a long prompt and generates, the total generation
speed with the server's parallel slots in use, and whether it fits or spills to the
CPU, with a `Calibrated` condition.

**When it runs.** The operator starts a calibration on its own when a server needs one:
it was never calibrated, a reset was requested, its engine version changed, or Models
were bound to it that the calibration has not measured. It asks once per need. It
resumes a calibration that paused as `Waiting` (crew calls took the server, or the
calibration server stopped mid-run) once no call holds the server, and retries one
that `Failed` once the server has become ready again after the failure. A need that
arrives while a calibration is already running is asked once that run ends. It
starts calibrations through the `accelerator-mcp` core server once that server is ready
(see [The scheduling crew](../architecture/scheduler.md#the-scheduling-crew)); the
scheduling crew's model-server-calibrator also starts them when asked. The scheduler
does not read `status.calibration` yet. A server never calibrated has no
`status.calibration`.

**What it measures.** The `calibrate_server` tool runs a fixed recipe in the
background, with no model making decisions: for each model, load it, send two short
requests, a long prompt, and, when the server runs requests together, a parallel batch.
Each number is copied from one probe: generation speed from the second (warm) short
request, prompt speed from the long prompt. Without a list of models it measures the
downloaded models that Model resources bind to the server together with the models the
server's catalog lists as present, else the three smallest that fit. A model that does
not fit is recorded with `fits: false` and its reason.

Each model is measured on its own, and every model gets a result in
`status.calibration.models[]`, with a `status`:

- `Measured`: the numbers below. This is the default when `status` is empty.
- `Skipped`: calibration does not apply. An embedding model (the engine lists
  `embedding` and not `completion` for it) cannot be asked to generate, so it is never
  loaded or sent a request, and it is not a failure. The `reason` says why.
- `Failed`: a model that chats could not be measured; the `reason` is the error.

One model's failure never stops the others. The phase follows the results: `Calibrated`
when every model that chats was measured (also when there is nothing to measure because
the server has only embedding models), `Failed` when a model that chats could not be
measured, with the others' results kept. A `Failed` run with results stays `Failed`
until the server, its Models or the reset annotation change, or the server becomes ready
again after the failure. A `Failed` record with no per-model results and the summary "no model
could be measured" stopped before it learned anything about the models (the recipe now
records every model it tries), and the operator asks again once the server is idle.

**Waiting for the bus.** Calibration reads and writes two NATS KV buckets: the server
tickets every probe claims and the performance history. On a fresh install the NATS
bootstrap job that creates them starts together with the operator, so they can be
missing for a few seconds, and NATS itself can be briefly unreachable. That is a state to
wait out, not a result about the models: the operator does not start the calibration
(see the `Calibrated` condition below), and a run that meets it mid-way is
recorded as `Waiting` with `status.calibration.reason: WaitingForBus`, never `Failed`.
The operator checks again every 30 seconds and starts or resumes the calibration on its
own when both buckets exist and the server is idle. The 30 seconds only set how soon the
next look happens; the calibration continues because the bus became ready.

The operator is the only writer of the `Calibrated` condition. It derives it on every
reconcile from `status.calibration` (which `accelerator-mcp` writes) and its own check
of the bus, so the condition and its message always follow the current cause.

| `Calibrated` condition | When |
|-------|-------|
| `True`, reason `Calibrated` | The last run measured every model that chats (embedding models are skipped) |
| `True`, reason `RecalibrationWaitingForBus` | The server was calibrated before and a newer calibration waits for the bus; the earlier results stand and stay in use |
| `Unknown`, reason `WaitingForBus` | The server was never calibrated and NATS is unreachable or a scheduler bucket does not exist yet; nothing is wrong with the server or its models |
| `False`, reason `Calibrating` or `Waiting` | A run is under way, or paused because crew calls hold the server |
| `False`, reason `Failed` | A model that chats could not be measured; it stays `Failed` until the server, its Models or the reset annotation change, or the server becomes ready again after the failure |

| `status.calibration` field | Description |
|-------|-------------|
| `phase` | `Calibrating`, `Calibrated`, `Waiting` (paused because crew calls were using the server), or `Failed` |
| `message` | What the run measured, or why it paused or failed |
| `reason` | What a `Waiting` run waits for when it is more than the server being idle: `WaitingForBus` |
| `engineVersion` | The engine version the results were measured on |
| `resetToken` | The last reset request acted on, set when the calibration it asked for starts |
| `completedAt` | When the last calibration finished |
| `updatedAt` | When the calibration was last recorded, in any phase |
| `models[]` | Per model: `status` (`Measured`, `Skipped` or `Failed`), `fits`, `reason`, `loadMs`, `residentMiB`, `contextLength`, `promptTokensPerSecond`, `generateTokensPerSecond`, `parallelRequests`, `parallelGenerateTokensPerSecond`, `calibratedAt` |

The tools keep calibration out of a crew's way. A probe sends nothing while other calls
hold the server, claims tickets for its own requests like any call, refuses a model the
server has not reported or one larger than its memory budget, and the models it loaded
are unloaded when the calibration is recorded (or after ten idle minutes), unless a crew
call is using one. Every probe request is kept in the scheduler's performance history as
kind `calibration`.

**Asking for a fresh calibration.** Set the annotation `kubemoot.ai/calibration-reset` on
the ModelServer to a new value. The next calibration that starts clears the earlier
results and records the value in `status.calibration.resetToken`, so each value resets
once. With `kubemoot.ai/calibration-reset-scope: all`, it also forgets the server's
recorded performance history, for a first-install test. With GitOps, set the annotations
in the ModelServer manifest in git; by hand:

```bash
kubectl annotate modelserver ollama-gpu -n kubemoot --overwrite \
  kubemoot.ai/calibration-reset="$(date +%s)" kubemoot.ai/calibration-reset-scope=all
```

Set `spec.calibration.enabled: false` to refuse probes on a server whose calls are not
wanted, such as a leased accelerator billed per request.

`status.calibrationRequest` is the operator's last request: `key` names the need it
asked about (`new`, `reset/<token>`, `engine/<version>`, or `models/<digest>`), `reason`
says it in words, and `requestedAt` says when.

`status.calibrationDrift` lists the models whose crew calls, running alone on the
server, generated much slower or faster than calibration measured (see
[Drift](../architecture/scheduler.md#drift)): per model, `calibratedTokensPerSecond`,
`observedTokensPerSecond`, and the `samples` behind the median as detected, with
`detectedAt` and, once the scheduling crew was asked to judge it, `askedAt`. It is
cleared once the speeds agree again or a new calibration replaces the one they drifted
from.

### Example

```yaml
apiVersion: kubemoot.ai/v1alpha1
kind: ModelServer
metadata:
  name: ollama-a
spec:
  type: ollama
  endpoint: http://ollama.ollama-a:11434
---
apiVersion: kubemoot.ai/v1alpha1
kind: ModelServer
metadata:
  name: ollama-b
spec:
  type: ollama
  endpoint: http://ollama.ollama-b:11434
```

`kubectl get mdls` (short name: `mdls`).

### The model catalog

The cluster's models form one catalog, kept by the cluster owner and discovered from the
model servers. Each ModelServer publishes its part of the catalog in `status.models`: every
chat model the server has (downloaded on Ollama, answering on vLLM), merged with the Model
objects in the ModelServer's namespace that name it. The cluster owner keeps those Models in the
operator's namespace, next to the servers; a crew's namespace holds none.

- A chat model the server reports joins the catalog without a Model object. A model that only
  embeds is never admitted.
- A Model with `spec.disabled: true` keeps its model out.
- A model created from another (`ollama create`, `FROM <parent>`) that sets its own context, in
  its Modelfile `num_ctx` or in a Model's `contextLength`, hides its parent from the catalog, so
  the copy is the one used. The parent returns when the copy is removed.
- Where a Model and the engine both speak, the Model wins: its `parameters`, `contextLength`,
  `capabilities` and labels replace what the engine reported.
- A Model written without a tag (`phi4-mini`) is the model Ollama lists as `phi4-mini:latest`: it
  finds its download, joins that entry, and reaches `Available` once pulled, instead of staying
  `Pulling` for a name Ollama never lists.
- An edit to a Model, or to the catalog it joins, reaches the agents that use it: the operator
  re-reconciles them and rewrites their model binding. While the edited model is still pulling
  the agents keep their current model, and they move to it when it is ready.
- A Model whose model the server does not have is listed with `present: false`. For an
  Ollama server the operator downloads it.

Each entry of `status.models`:

| Field | Description |
|-------|-------------|
| `name` | The model name on the server: the Ollama tag, or the vLLM served name |
| `present` | The server has the model now |
| `source` | Where the parameter count came from: `model`, `ollama-show`, `ollama-tags`, `service`, or `none` |
| `parameterCount` | Total parameters, 0 when unknown |
| `size` | The size class, empty when unknown |
| `contextLength` | Context window in tokens |
| `capabilities` | `tool-calling`, `reasoning`, `vision` |
| `modelRef` | The Model object that contributed, as `namespace/name` |
| `build` | Which weights the model is: see [Model builds](#model-builds). Absent when nothing declares or reports it |
| `labels` | The effective labels a scheduling rule matches: the derived ones above plus the Model's own |

#### Model builds

A model's build says which weights it is, the same on whichever server or accelerator serves
them, so evidence about a model (the receipt, a fitness run) can be kept by build and not by
the server it happened to run on. Accelerators come and go; the build stays.

| Field | Description |
|-------|-------------|
| `id` | The stable key: `hf:<repo>@<revision>` (with `#<quantization>` when one is declared) for Hugging Face weights, `ollama:<tag>@<digest>` for an Ollama model. A missing revision or digest leaves the part after `@` empty, so builds that differ in it are never taken for one |
| `repo`, `revision`, `quantization` | The Hugging Face repository, the commit it is pinned to, and the quantization as free text (`awq`, `q4_K_M`) |
| `tag`, `digest` | The Ollama tag and the digest the engine reported (`/api/tags`), when it reports one |

Where each part comes from:

- **vLLM:** the repository is what the server reports it loaded (the `root` of its
  `/v1/models` entry). A server cannot report the revision or the quantization, so they come
  from the declaration: the `kubemoot-vllm` chart's `repo`, `revision` and `quantization`
  (published on its Service, see below), or a Model's `spec.source.huggingFace`. A
  declaration only fills in the build while its repository is the one the server reports; a
  server that reports another repository gets that repository alone, with no revision or
  quantization, and the Model's `ServedRepoMatches` condition says it differs. A path that is
  not a repository (absolute or relative with dots, a trailing slash, extra segments) names
  no build. When the server reports no root at all, or is not answering, the declaration is
  trusted as written. The build id is normalized (repository and quantization lower-cased,
  quantization trimmed), so the same weights have one id whether the server or the
  declaration named them.
- **Ollama:** the tag, the digest and the quantization level the engine reports.
- A model with no declaration and nothing reported has no `build`; it is never guessed.

The ModelServer also publishes each model's build in its server state (`modelBuilds`, by
served name), which is where agents read it at call time. The build's quantization stays free text;
the structured form is in [How a model is served](#how-a-model-is-served).

The labels the catalog produces:

| Label | Values | Comes from |
|-------|--------|------------|
| `kubemoot.ai/size` | `small`, `medium`, `large` | the parameter count; a `kubemoot.ai/size` label on a Model overrides it |
| `kubemoot.ai/context-tokens` | integer string | the engine, or the Model's `contextLength` |
| `kubemoot.ai/family` | for example `qwen3` | Ollama's model details |
| `kubemoot.ai/engine` | `ollama`, `vllm` | the server type |
| `capability/tool-calling`, `capability/reasoning`, `capability/vision` | `"true"` | the engine, or the Model's `capabilities` |
| anything else | any | the Model's `metadata.labels` |

The size class is the same on every cluster: **small** is under 12 billion parameters,
**medium** is 12 billion up to but not including 30 billion, **large** is 30 billion and over.
It counts total parameters, so a mixture-of-experts model with few active parameters is large
and shows its speed in calibration instead. An entry whose parameter count is unknown has no
size: the server's `CatalogSizeKnown` condition is `False` and names the models, it contributes
no size score to `qualityBias`, and a rule that requires a size excludes it. Declare
`spec.parameters` on a Model to fix it. An Ollama server too old to list `capabilities` on
`/api/show` cannot say that an embedding-only model is one; keep such a model out with a
Model that sets `disabled: true`. Embedding-only models are never catalog entries; they are
listed in `status.embeddingModels` for [EmbeddingModel](#embeddingmodel) binding. Every
engine fills both lists the same way: a model is a chat model or an embedding model, and the
list it appears in says which. An Ollama server reads the kind from `capabilities` on
`/api/show`. A `vllm` server does not say which kind a served model is on `/v1/models`, so
the operator asks the model once for an embedding of a short text on `/v1/embeddings`: a
vector means an embedding model (and its length is the vector size), a refusal means a chat
model. A model that the Service's models annotation declares with the `embedding` ability is
an embedding model without being asked.

Where each fact comes from:

| Fact | Ollama | vLLM |
|------|--------|------|
| The model exists | `/api/tags` | the servers found through `serviceRef` or `servers` |
| Parameter count | `/api/show` (`model_info` `general.parameter_count`, else `details.parameter_size`), asked once per model digest | declared: the `kubemoot-vllm` chart's `parameters`, or a Model's `spec.parameters` |
| Context window | The window Ollama serves: the model's own `num_ctx` (`/api/show` `parameters`), else `capacity.contextLength` (`OLLAMA_CONTEXT_LENGTH`), else Ollama's default of 4096; never more than the native `<architecture>.context_length` | `max_model_len` on `/v1/models` |
| Abilities | `/api/show` `capabilities` (`tools`, `thinking`, `vision`) | declared: the chart's `capabilities`, or a Model's `spec.capabilities` |

Speed and fit are not catalog labels: calibration measures them per server (see
[Calibration](#calibration)), because the same model is fast on one accelerator and slow on
another. Calibration measures every present model in the catalog.

### From the operator chart

The operator chart can declare ModelServers from its `modelServers` values. The list is
empty by default, because a chart cannot point at a server that does not exist: install the
model server first, then list it. Each entry renders one ModelServer; `schedulingWeight` and
`memoryMiB` render under `spec.scheduling` when set. vLLM is the currently preferred engine,
so the examples lead with it.

A `vllm` ModelServer has no `endpoint`. Its `serviceRef` (the Service of a vLLM install such
as `kubemoot-vllm`) or its `servers`, and its `sleepLevel`, are copied into the spec as
they are:

```yaml
modelServers:
  - name: vllm-gpu
    type: vllm
    serviceRef: {name: kubemoot-vllm, namespace: vllm}   # a kubemoot-vllm release named kubemoot-vllm
  - name: vllm-external
    type: vllm
    sleepLevel: 1
    servers:
      - {model: "qwen3:14b", endpoint: "http://vllm-14b.models:8000"}
```

An `ollama` ModelServer names its `endpoint`. Ollama is the engine of the quickstart and
remains supported:

```yaml
modelServers:
  - name: ollama-gpu-a
    type: ollama
    endpoint: http://ollama.ollama-a:11434
    schedulingWeight: 100
  - name: ollama-cpu
    type: ollama
    endpoint: http://ollama.ollama-cpu:11434
    memoryMiB: 20480   # host RAM the CPU server may spend on models
```

`namespace` defaults to the release namespace.

The chart declares no Model for a `vllm` ModelServer: a vLLM server reports every model it
serves, and the `kubemoot-vllm` chart declares each model's parameters and abilities. The
scheduling crew the chart renders ships no Model either; like every crew it selects from the
catalog (see [The scheduling crew](../architecture/scheduler.md#the-scheduling-crew)).

A server entry may list `models`, the cluster's catalog entries for it. Each renders one
Model in the ModelServer's namespace, named for the server and the model (`ollama-gpu-qwen3-14b`).
An Ollama server downloads each model that is missing. Only `model` is needed for Ollama,
because the operator reads the size, context window and abilities from the server:

```yaml
modelServers:
  - name: ollama-gpu
    type: ollama
    endpoint: http://ollama.ollama:11434
    models:
      - model: qwen3:32b
      - model: qwen3:14b
      - model: gemma3:4b
        disabled: true          # keep it out of the catalog
```

An entry may also set `parameters`, `capabilities`, `contextLength`, `acceleratorMemoryMiB` and `labels`,
for what the server cannot report or the owner wants to add (a data-residency label, for
example). A vLLM model served by the `kubemoot-vllm` chart needs no entry: the chart declares
its parameters and capabilities (see below).

#### vLLM models declared in the kubemoot-vllm chart

A vLLM model is declared once, in the `kubemoot-vllm` chart that starts its server. Each
entry of the chart's `models` takes optional `quantization`, `parameters`, `capabilities`, `maxConcurrentSequences` and `kvCachePrecision`, beside the required `repo` and `revision`:

```yaml
models:
  - servedName: qwen3:14b
    repo: Qwen/Qwen3-14B-AWQ
    revision: 31c69efc
    quantization: awq
    parameters: 14B
    capabilities: [tool-calling, reasoning]
    maxConcurrentSequences: 4
    kvCachePrecision: fp8
    args: [--enable-auto-tool-choice, --tool-call-parser=hermes, --reasoning-parser=qwen3]
```

`maxConcurrentSequences` is passed to vLLM as `--max-num-seqs` and `kvCachePrecision` as
`--kv-cache-dtype` (`auto`, `bf16` or `fp8`; vLLM has no `fp16` cache setting, so the chart refuses it).
The chart refuses the same flag in `args`, so the declaration and the engine cannot differ.

The chart publishes them on its Service as the annotation `kubemoot.ai/models`, a JSON list
of `{name, repo, revision, quantization, parameters, capabilities, maxConcurrentSequences, kvCachePrecision}`: the model's build
(`repo` and `revision` are always there, `quantization` when declared) and what it declares.
A ModelServer whose `serviceRef` names that Service
reads the annotation, so the model joins the catalog with its size and abilities and no Model
object is needed. Changing them does not restart the servers. A server that lists its
`servers` has no Service to read; declare those models with a Model's `spec.parameters` and
`spec.capabilities`.

## Model

Declares a specific inference model on a server, **labeled** so the scheduler can select it. The operator pulls the model if needed and tracks its lifecycle.

### Spec

| Field | Type | Required | Description |
|-------|------|----------|-------------|
| `serverRef` | string | Yes | Name of the ModelServer CR |
| `model` | string | Yes | The served name: the name every request uses to ask for this model (e.g., `qwen3:32b`), whatever engine serves it. Where the weights come from is `source`. |
| `source` | object | No | Where the weights come from, as exactly one of `ollama` or `huggingFace`. Absent means an Ollama tag equal to `model`, so existing Models need no change. |
| `acceleratorMemoryMiB` | int32 | For accelerator servers | Accelerator memory the model needs, in MiB - used by the scheduler's filter step |
| `vramMib` | int32 | No | Deprecated old name of `acceleratorMemoryMiB`. It is still accepted in this release and removed in the next; set only `acceleratorMemoryMiB`, or give both the same value, because two different values are rejected. |
| `contextLength` | int | No | Override maximum context window |
| `quantization` | string | No | Quantization as free text (e.g., `q4_K_M`, `awq`, `awq-int4`). It keeps working as written and is read into `quantizationScheme` when it parses; see [How a model is served](#how-a-model-is-served) |
| `quantizationScheme` | object | No | The structured quantization: `method` (`awq`, `gptq`, `fp8`, `int4`, `int8`, `gguf`, `none`) and `bits` (1 to 32). When set it wins over the free text. `none` with fewer than 8 bits is rejected |
| `maxConcurrentSequences` | int32 | No | How many sequences the model serves at once (at least 1): its slot count. Placement reads it |
| `kvCachePrecision` | string | No | Precision of the key-value cache: `auto` (the engine's own), `fp16`, `bf16` or `fp8`. A narrower one holds more context in the same accelerator memory |
| `parameters` | string | No | The total parameter count, such as `14B`, `0.5B` or `751M`. Declare it where the engine cannot report it (vLLM does not) or to correct a wrong report. The size class in the [model catalog](#the-model-catalog) is derived from it. |
| `capabilities` | list | No | Abilities the engine cannot report: `tool-calling`, `reasoning`, `vision`. When set they replace what the engine reports. |
| `disabled` | bool | No | Keep the model out of the catalog. Its state is `Disabled`, the operator downloads nothing for it, no crew selects it, and calibration skips it. |

### How a model is served

Three optional fields say how a model is served, by what it can do and never by vendor. A Model
that sets none changes nothing.

| Field | What it changes |
|-------|-----------------|
| `maxConcurrentSequences` | The model's slot count. On an engine that batches requests (vLLM) the server has no fixed slots, so placement used to guess the engine's ceiling of 256. With it declared, a server counts as full when it runs that many sequences, and the wait for a slot in the learned placement is spread over those slots, not over every running request. A model that declares none keeps the engine's own queue and cache signals. It is also the server's published `maxParallel` when a server discovers none (the largest declared one) |
| `kvCachePrecision` | Published for fit and context. A narrower cache (`fp8`) roughly halves the cache, so the same accelerator holds about twice the context |
| `quantizationScheme` | How the weights are quantized, so a rule can compare ("at most 8 bits") where free text cannot |

The free-text `quantization` (and `source.huggingFace.quantization`) keeps its type and meaning. One
reader turns it into the structured form: `awq` is `{awq}` (no bits stated), `awq-int4` is `{awq, 4}`,
`fp8` is `{fp8, 8}`, `q4_K_M` is `{gguf, 4}`, `f16` is `{none, 16}`, `gptq-int8` is `{gptq, 8}`, and text that
names no known method (`garbage`) declares nothing. The structured field wins when both are
set. The model build's key (`#<quantization>`, see [Model builds](#model-builds)) uses the
same normalized text, so declared text keeps its key. A model declared only with `quantizationScheme` keys its build
with the scheme written as the same text: `{awq}` is `awq`, `{awq, 4}` is `awq-int4`, `{fp8, 8}` is `fp8`,
`{gptq, 8}` is `gptq-int8`, so text and structure that mean the same share one key. One exception: a gguf scheme
writes `q4`, because a suffix such as `_K_M` is not part of the structure.

The catalog entry (`status.models[].serving`) and the server state (`modelServing`, by served name)
publish the result: `maxConcurrentSequences`, `kvCachePrecision` and `quantization` as `{method, bits}`.
On a vLLM server the `kubemoot-vllm` chart declares the same fields per model and passes them to the engine
(see below); a Model's own fields win over the chart's, field by field.

### Source

`source` holds exactly one of these fields; setting none or both is rejected when the Model is created.

| Field | Type | Required | Description |
|-------|------|----------|-------------|
| `ollama.tag` | string | Yes, within `ollama` | The Ollama tag to pull. It must equal `model`, because Ollama serves a model only under its tag; a different value is rejected, and so is changing `model` while an `ollama` source is set. |
| `huggingFace.repo` | string | Yes, within `huggingFace` | The Hugging Face repository, for example `Qwen/Qwen3-14B-AWQ` |
| `huggingFace.revision` | string | Yes, within `huggingFace` | The commit sha the weights are pinned to, 7 to 40 hex characters. A branch or tag name is rejected. |
| `huggingFace.quantization` | string | No | The quantization of the repository's weights, for example `awq` or `gptq` |

The source must fit the engine of the server: `ollama` for an ollama server, `huggingFace` for a vLLM server. A Model on a `vllm` ModelServer needs no `source`: the server decides its weights. A `huggingFace` source on one is information about what the server runs, and an `ollama` source is a mismatch. The operator never guesses or falls back. A source that does not fit is reported on the Model's `SourceCompatible` condition (reason `SourceEngineMismatch`, with a message naming the mismatch), the Model's state is `Error`, and nothing is pulled. A source that fits sets the condition to `True`. `source` cannot be changed after the Model is created, with one exception: an `ollama` source (tag equal to `model`) may be added to a Model that has none, which keeps the same meaning and does not download the weights again. To change anything else, delete and recreate the Model.

### Labels (open string set, selected by `CrewSchedulingPolicy`)

| Label | Purpose | Examples |
|-------|---------|----------|
| `family` | Model family | `qwen3`, `mistral`, `glm`, `deepseek-r1`, `phi3` |
| `params` | Parameter count | `"3B"`, `"8B"`, `"14B"`, `"24B"`, `"32B"` |
| `capability/<name>` | What the model can do | `capability/tool-calling: "true"`, `capability/reasoning: "true"` |
| `contextWindow` | Max context tokens | `"32768"`, `"131072"`, `"200000"` |
| `latencyClass` | Retired. Read only for a crew's own Models, as `low` = small, `medium` = medium, `high` = large; the catalog carries `kubemoot.ai/size` instead | `low`, `medium`, `high` |

### Status

| Field | Description |
|-------|-------------|
| `state` | `Pending`, `Pulling`, `Available`, `Loaded`, `Error`, `Disabled` |
| `pull` | While `Pulling`: `completedBytes`, `totalBytes` and `percent` of the download. `totalBytes` grows as the registry announces layers. Cleared when the model is on the server. |
| `ready` | Model ready for inference |
| `conditions` | `Ready`; `SourceCompatible`: whether `source` fits the server's engine; on a `vllm` ModelServer also `ServedNameFound`: whether the ModelServer's servers report `model` as a served name, and `ServedRepoMatches`: whether the server reports the repository a `huggingFace` source names (present only when the server says) |
| `endpoint` | Inference endpoint (from server) |
| `modelInfo` | Size, parameters, family, quantization, context length, format, digest |

A Model whose `serverRef` is empty or names a ModelServer that does not exist is
`Error`. If the operator provisioned the Model (label `kubemoot.ai/auto-provisioned: "true"`),
it removes the Model, since nothing is left for it to run on. A Model you wrote is
kept and only reported in its status.

A model the server does not list is downloaded in the background, so the Model
reconcile returns at once and deleting or changing other Models is never held up by a
download. Models with the same tag on the same server share one download. Deleting
the last Model that uses a tag cancels its download in progress and removes the
model from the server. A server that is not Ready (its server is scaled to zero, say) cannot be asked, so
the Model is released without removing the file; the file stays on that server's disk for its
owner to remove. A Ready server whose delete fails keeps the Model until the delete works or
the server stops being Ready. The partial files of the cancelled download stay on the
server's disk and are counted in `storage.partialBytes` (see the ModelServer status). If the operator restarts mid-download, the Model
stays `Pulling`, the pull starts again, and the server resumes the partial files.
A failed download reports `Error` with the reason and is retried.

### Example

```yaml
apiVersion: kubemoot.ai/v1alpha1
kind: Model
metadata:
  name: qwen3-32b
  labels:
    family: qwen3
    params: "32B"
    capability/tool-calling: "true"
    capability/reasoning: "true"
    contextWindow: "32768"
spec:
  model: qwen3:32b
  serverRef: ollama-a
  acceleratorMemoryMiB: 20480
  quantization: q4_K_M
---
apiVersion: kubemoot.ai/v1alpha1
kind: Model
metadata:
  name: qwen3-8b
  labels:
    family: qwen3
    params: "8B"
    capability/tool-calling: "true"
    contextWindow: "131072"
spec:
  model: qwen3:8b
  serverRef: ollama-b
  acceleratorMemoryMiB: 5120
  quantization: q4_K_M
```

These labels are for a crew that still ships its own Models, which it uses instead of the catalog until it deletes them (see [Scheduler](../../architecture/scheduler/#crew-local-models-replace-the-catalog)). A crew that ships none selects from the catalog by the labels in [the model catalog](#the-model-catalog); the cluster owner's Models carry only what the engine cannot report and any labels of their own.

A Model for a vLLM server needs no source: the vLLM server decides its own weights, and the operator downloads and pulls nothing for it. What the Model must get right is its served name. `model` is the name the server is started with (`--served-model-name`), so crews and policies that select the Model by label do not change when the engine does. The name appears twice, in the install values of the server (`servedName` in the `kubemoot-vllm` chart) and in the Model, and the operator checks them against each other: it asks the ModelServer's servers which names they report, and a `model` no server reports is an `Error` whose `ServedNameFound` condition is `False` with the reason `ServedNameNotReported` and a message that lists the names reported. It never guesses. While the server has not found its servers yet the Model is `Pending`.

The Model is `Available` when its server answers (state `Loaded` while the server is awake, `Available` while it sleeps, since a sleeping server wakes on demand). Its `status.endpoint` is the server's URL. A `huggingFace` source is optional and informational: when the server reports where it loaded its weights from, the operator compares that repository with `source.huggingFace.repo` and sets the `ServedRepoMatches` condition (`True`, or `False` with the reason `ServedRepoDiffers`) without failing the Model. A server that does not say, or a Model with no source, has no such condition, and the revision cannot be read from the server, so it is never checked. The server is the `vllm-gpu` server from [vLLM servers](#vllm-servers):

```yaml
apiVersion: kubemoot.ai/v1alpha1
kind: Model
metadata:
  name: qwen3-14b
  labels:
    family: qwen3
    params: "14B"
    capability/tool-calling: "true"
spec:
  model: qwen3:14b
  serverRef: vllm-gpu
```

`kubectl get mdl` (short name: `mdl`).

## EmbeddingModel

Declares an embedding model for RAGSource indexing. Not consumed by chat agents; RAGSources reference EmbeddingModels via `spec.embeddingModelRef`. It is a separate resource from `Model` because its lifecycle and consumers differ (see the [RAGSource design notes](../ragsource-guide/#design)).

### Spec

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `model` | string | (required) | Model name (e.g., `nomic-embed-text`). A crew names the model, never the server: stored vectors match only the model that made them. |
| `dimensions` | int32 | 768 | Vector dimension size. A server that reports a different size for the model is not bound. |
| `serverRef` | string | (none) | Name of the ModelServer CR to pin the model to. Leave it out and the cluster's catalog supplies a server (see Binding below). |
| `batchSize` | int32 | 8 | Max texts per embedding request; the indexer splits larger inputs into requests of this size |
| `source` | ModelSource | (none) | Where the weights come from: an Ollama tag, or a Hugging Face repository pinned to a commit (the same form as a Model's `source`). Declaring it puts the exact weights in `status.identity`, so an index is rebuilt when they change |

### Status

| Field | Description |
|-------|-------------|
| `state` | `Pending`, `Pulling`, `Available`, `Error` |
| `pull` | While `Pulling`: `completedBytes`, `totalBytes` and `percent` of the download, as on a Model. Cleared when the model is on the server. |
| `ready` | Model ready for embedding |
| `boundServer` | The ModelServer that serves the model: `spec.serverRef` when set, otherwise the server the operator bound it to. Empty while none has it. |
| `endpoint` | Embedding API endpoint (from the bound server). RAGSource indexers, query services and the MCP gateway tool index read this, not the spec. |
| `conditions` | `Ready`, and `Bound`: `True` with the server named, or `False` with reason `NoServer` naming the model and what the cluster owner can add |
| `modelInfo` | Dimensions, max input tokens, family |
| `identity` | What serves the model now: `sourceKind`, `repo`, `revision`, `digest` (the server's checksum of the weights, Ollama), `quantization`, `format`. A RAGSource index records it and is rebuilt when it changes |
| `fingerprint` | `id` and `probeSet` of the measurement of how the model embeds a fixed set of probe texts. The vectors are in the `kubemoot_fingerprints` table of the namespace's schema in the vector store. Measured when the model binds, when its server or identity changes, and when a RAGSource asks; compared by cosine similarity (at least 0.9999 per probe is the same model), so the same weights on another accelerator keep the id. Condition `Fingerprinted` says whether it is measured (`NoVectorStore` when there is no store to keep it in) |

### Binding

An EmbeddingModel with no `serverRef` binds to a ready ModelServer of any engine whose
`status.embeddingModels` lists its model; no engine type is checked. An embedding model is a
model: the same ModelServer serves chat models and embedding models, and there is no
separate kind of server for either. Ollama reports the `embedding` capability from
`/api/show`; a `vllm` server is asked (see the catalog above). The operator keeps embedding
models out of `status.models` (the chat catalog that scheduling rules match) and lists them,
with the vector size the engine reports, in `status.embeddingModels`. When several servers
qualify, the operator chooses in this order:

1. a server that has the model now, before one that is only declared to hold it;
2. the server the model is already bound to, so a second server does not move it;
3. namespace, then name, so the choice does not depend on list order.

A server that reports a vector size other than `spec.dimensions` is skipped, and the
`NoServer` message names it. The model name stays in the crew; switching the embedding server is a change to the
cluster (add the model to another ModelServer, remove it from the old one), never to the
crew. The EmbeddingModel re-binds when the bound server is removed, is not ready, or stops
listing the model. A new binding reaches RAGSources through `status.boundServer` and
`status.endpoint`, and each RAGSource rebuilds its index when the model is served another
way (see [When the embedding model changes](../ragsource-guide/#when-the-embedding-model-changes)).

Every consumer embeds through the OpenAI-compatible `/v1/embeddings` API at
`status.endpoint`, which Ollama and vLLM both serve, and scales each vector to unit length,
because servers differ in whether they do (Ollama answers unit vectors, vLLM the raw model
output). The same model on two engines gives slightly different vectors, which is why a
binding change rebuilds the index.

A `vllm` server serves the models it was started with and has nothing to download. An
EmbeddingModel that names one explicitly (`serverRef`) waits in `Pending` until the server's
catalog lists the model as an embedding model; a chat-only server never binds.

If no server has the model, the `Bound` condition is `False` with reason `NoServer` and
says which model is missing. A model is downloaded only where the cluster owner asked for
it: a Model object (`kubectl kmoot model add`) in a ModelServer's namespace that names the model on
that server is the same request it is for a chat model, and the operator pulls it there and
binds to it. Without one, the condition tells the owner to pull the model onto a server or
add that Model. With `serverRef` set nothing changes: the model is looked up on that
server and downloaded there when missing, as for a crew-local Model.

An embedding model the server does not list is downloaded in the background on the
same pull a Model uses, so the reconcile returns at once, a Model and an EmbeddingModel
with the same tag on the same server share one download, and deleting the last one that
wants the tag cancels it.

### Example

```yaml
apiVersion: kubemoot.ai/v1alpha1
kind: EmbeddingModel
metadata:
  name: nomic-embed
spec:
  model: nomic-embed-text
  dimensions: 768
```

Pinned to one server (crew-local, like a crew's own Models):

```yaml
apiVersion: kubemoot.ai/v1alpha1
kind: EmbeddingModel
metadata:
  name: nomic-embed
spec:
  model: nomic-embed-text
  serverRef: ollama-a
```

`kubectl get emb` (short name: `emb`).

## How Agents Reach a Model

The Agent CR does **not** name a model or a server. It declares capabilities:

```yaml
apiVersion: kubemoot.ai/v1alpha1
kind: Agent
metadata:
  name: kubectl-agent
spec:
  capabilities: [tool-calling, kubernetes]
  discussRole: tooler
```

The crew's `CrewSchedulingPolicy` declares which models satisfy each discussion phase via Kubernetes-style label selectors:

The crew names this policy with `spec.schedulingPolicyRef: homelab-pilot-default`.

```yaml
apiVersion: kubemoot.ai/v1alpha1
kind: CrewSchedulingPolicy
metadata:
  name: homelab-pilot-default
  namespace: crew-homelab-pilot
spec:
  rules:
    - phase: mulling
      require:
        matchLabels: { capability/tool-calling: "true" }
        matchExpressions:
          - { key: params, operator: In, values: ["14B", "32B"] }
      prefer:
        - weight: 100
          selector:
            matchLabels: { family: qwen3, params: "32B" }
    - phase: triage
      require:
        matchLabels: { capability/tool-calling: "true" }
      prefer:
        - weight: 100
          selector:
            matchLabels: { kubemoot.ai/size: small }
```

The scheduler computes a `(model, server, endpoint)` per agent via filter → score → bind and writes the result to the agent's model binding (the `model-binding.json` key of its policy ConfigMap, under the names `KUBEMOOT_MODEL_MODEL`, `KUBEMOOT_MODEL_ENDPOINT`, `KUBEMOOT_TRIAGE_MODEL_MODEL_ID`, `KUBEMOOT_TRIAGE_MODEL_ENDPOINT`), never into its pod template, so a ModelServer joining or leaving restarts no agent. See [Scheduler](../../architecture/scheduler/) for the algorithm.

### The static endpoint

Every chat call goes through the OpenAI-compatible API (`/v1/chat/completions`), scheduled or not. The agent also keeps a static endpoint, the one the operator bound it to, for the calls the scheduler cannot place (the scheduler or NATS is unavailable). The operator writes it to the model binding as `KUBEMOOT_MODEL_ENDPOINT`; the agent-runtime reads the binding when a call needs it, and falls back to `kubemoot.model.endpoint` (the environment variable) where there is none.

A static endpoint is an OpenAI-compatible base URL. Ollama serves that API at `/v1`, vLLM and hosted servers at their own `/v1`. The runtime adds `/v1` when the URL does not end with it, so `http://ollama.ollama-a:11434` and `http://ollama.ollama-a:11434/v1` are the same endpoint.

| Setting | Environment variable | Default | Meaning |
|---|---|---|---|
| `kubemoot.model.endpoint` | `KUBEMOOT_MODEL_ENDPOINT` | `http://localhost:11434` | OpenAI-compatible base URL of the static endpoint |
| `kubemoot.model.model` | `KUBEMOOT_MODEL_MODEL` | `unset` | The model bound to the agent |
| `kubemoot.model.server` | `KUBEMOOT_MODEL_SERVER` | `openai` | Engine type of the static endpoint (`ollama`, `vllm`, `openai`); the operator sets it from the bound ModelServer, and it picks how thinking is turned off in the request |
| `kubemoot.model.timeout` | `KUBEMOOT_MODEL_TIMEOUT` | `120s` | Per-call timeout of the static fallback model; keep it below the tool-loop cap |

Temperature is not written here: it travels as `KUBEMOOT_MODEL_TEMPERATURE` and only when `Agent.spec.temperature` is set.

## Load on Demand - We Do Not Preload

Kubemoot loads a model into server VRAM **when an agent asks for it, not before**. Kubemoot has no preload field, no warm-up CRD, no eager-loading hook. This is intentional design, not a missing feature.

### The principle

> Load a model when an agent needs it. Do not tie up an accelerator with a model it's not needed.

Accelerator memory is shared capacity. Pinning model X in advance for a guess at what crew A will use starves model Y for whichever agent actually fires next. Any system that hand-declares preload intent is making predictions about future agent demand that the scheduler can - and should - make at request time.

### What handles the cold-load case

When the first inference of the session hits a cold server, Ollama loads the model from disk to VRAM. This takes **30-60s** for a 30B-class model on an RTX 5090 (and longer on the 4090). After that, the model is resident.

Two mechanisms make this cost acceptable:

1. **`OLLAMA_KEEP_ALIVE=1h`** - once loaded, the model stays in VRAM for an hour of inactivity. Every subsequent query within the session is warm.
2. **`CrewSchedulingPolicy` `prefer` weights** - steer the agent's default model toward the phase's latency profile; the runtime then prefers a copy that is already resident when it picks where each call runs.

The cold-load tax is paid once per `(model, server)` per session. If a user complains that "the first response was slow," the answer is **not** to add preload. The answer is to verify that subsequent queries are fast (they will be), and to consider session-shaping if the cold cost is unacceptable for the workload.

### When to push back on preload

Future requests in the form *"can we just preload model X on accelerator Y"* should be re-framed:

1. What problem is the preload solving? (Usually: "first query is slow.")
2. Is the slowness on the *first* query only, or on every query? (If only first: `KEEP_ALIVE` handles the rest - accept the cold cost.)
3. If genuinely needed, address at the *infrastructure* layer: increase `KEEP_ALIVE`, tune the scheduler, or admit that the workload pattern is wrong for shared accelerator capacity.
4. Pin VRAM only as a last resort, and never via a chart - manual `curl /api/generate keep_alive=-1` is fine for one-off debugging.

The architectural commitment: **the orchestrator decides what to load. The chart declares what's possible (Model CRs with labels), not what's resident.**

Calibration is not preload: it loads a model to measure it, never while other calls hold
the server, and unloads what it loaded when the calibration is recorded (see
Calibration above).

## Model Catalog

> Sizes below are approximate and move with each quantization release. Treat them as
> planning figures and validate the real footprint against
> `ModelServer.status.capacity` after a cold load.

### Tier 1: Frontier Models (Cloud-Routed, Not Locally Hostable)

These mixture-of-experts families are one to two orders of magnitude beyond a single consumer accelerator. On local runtimes they generally exist only as cloud-routed tags, which resolve to the vendor's hosted infrastructure rather than your hardware. Reaching them is a deliberate decision to move inference off the premises.

| Model | Org | Total Params | Active | Tool Calling | Ollama Tag | Self-Host Footprint |
|-------|-----|-------------|--------|--------------|------------|---------------------|
| Kimi K2 family (K2.6, K2.7-Code, K3) | Moonshot AI | 1T MoE | ~32B | Native | `kimi-k2.6:cloud`, `kimi-k3`, `kimi-k2.7-code` | ~630 GB full weights; ~240 GB at 1.8-bit dynamic quant; roughly 4x H200 to self-host |
| GLM-5.2 | Z.ai | MoE | - | Native | `glm-5.2:cloud` | ~223 GB at 1-bit; 256 GB+ at 2-bit |
| DeepSeek V4 Pro | DeepSeek | MoE | - | Native | `deepseek-v4-pro:cloud` | Data-centre class |
| MiniMax M3 | MiniMax | MoE | - | Yes | `minimax-m3` | Data-centre class |

For scale: four H200 class accelerators run roughly $120,000 to $160,000 to buy, or about $4 to $18 per hour to rent. That is the price of admission to this tier, which is why the practical homelab question is which 20B to 35B class model calls tools best.

These tiers are not reachable from Kubemoot today: hosted providers are on the [Roadmap](../../introduction/roadmap/#cloud-and-frontier-models-at-the-table).

### Tier 2: Locally Hostable Models (20B-35B Class)

The working range for a single accelerator with 24 GB to 48 GB of memory, which is roughly a $5,000 card. Comfortable on a 32 GB card at Q4; workable on a 24 GB card at Q4 with less KV cache headroom.

> **MoE caveat:** mixture-of-experts models load **all** expert weights into VRAM, so size follows *total* params. The active-param count buys **speed**, not VRAM savings. Validate the real cold-load footprint against server capacity, not the active-param number.

| Model | Org | Params | Tool Calling | Ollama Tag | Approx Q4 | Notes |
|-------|-----|--------|--------------|------------|-----------|-------|
| Qwen3.6 35B-A3B | Alibaba | 35B MoE (3B active) | Yes | `qwen3.6:35b` | ~20 GB | Strong reported agentic tool use for its class. MoE speed at 35B footprint. |
| Qwen3.6 27B | Alibaba | 27B dense | Yes | `qwen3.6:27b` | ~17 GB | Long context. Fits a 24 GB card with headroom. |
| Laguna XS 2.1 | - | 33B MoE (3B active) | Yes | `laguna-xs-2.1` | ~20 GB | Agentic-coding tuned. |
| Nemotron 3 | NVIDIA | 33B | Native (agentic) | `nemotron3:33b` | ~20 GB | Agentic-tuned. NVIDIA-Open license. |
| Gemma 4 26B / 31B | Google | 26B / 31B | Yes | `gemma4:26b`, `gemma4:31b` | ~16 / ~19 GB | Large install base, permissive. Reported tool use is weaker than the Qwen3.6 class; prefer elsewhere for Toolers. |
| Granite 4.1 30B | IBM | 30B | Yes | `granite4.1:30b` | ~18 GB | Built around function calling. Permissive license. |
| LFM2 24B | Liquid AI | 24B | Yes | `lfm2:24b` | ~14 GB | Fits both reference GPUs at Q4. |
| MiniMax M2.7 | MiniMax | - | Yes | `minimax-m2.7` | - | Validate footprint before committing a phase to it. |
| Qwen3 32B | Alibaba | 32B dense | Yes | `qwen3:32b` | ~20 GB | Long-standing default in the reference crew. Superseded by the Qwen3.6 class on tool use. |

### Tier 3: Small Models (3B-14B Class)

Suitable for Tooler agents, low-priority discussion participants, or a 24 GB card with room to spare.

| Model | Org | Params | Tool Calling | Ollama Tag | Approx Q4 | Notes |
|-------|-----|--------|--------------|------------|-----------|-------|
| Qwen3.5 9B | Alibaba | 9B | Yes | `qwen3.5:9b` | ~6 GB | Current small Qwen line. |
| Granite 4.1 8B | IBM | 8B | Yes | `granite4.1:8b` | ~5 GB | Function-calling focus at Tooler size. Permissive license. |
| Granite 4.1 3B | IBM | 3B | Yes | `granite4.1:3b` | ~2 GB | Large co-schedule headroom. |
| LFM2.5 8B | Liquid AI | 8B | Yes | `lfm2.5:8b` | ~5 GB | Low-latency Tooler candidate. |
| Gemma 4 12B | Google | 12B | Yes | `gemma4:12b` | ~8 GB | Permissive, widely available. |
| Qwen3 14B | Alibaba | 14B | Yes | `qwen3:14b` | ~9 GB | Dual-mode (thinking / non-thinking). |
| Qwen3 8B | Alibaba | 8B | Yes | `qwen3:8b` | ~5 GB | Dual-mode. Long-standing Tooler default in the reference crew. |

> A model with a toggleable thinking mode can regress badly in a Tooler slot when
> reasoning is disabled, because it stops planning which tool to call. Confirm the mode
> the runtime actually sends rather than assuming the default.

## Accelerator Compatibility

Measured on the reference homelab: an RTX 5090 node (`ollama-a`) and an RTX 4090 node
(`ollama-b`). The quantization, VRAM, and headroom figures below are specific to that
hardware; treat them as a worked example of the budgeting method in
[Choosing a Model](../../concepts/choosing-a-model/), not as universal numbers for a
different card.

### RTX 5090 - 32 GB VRAM (`ollama-a`)

| Model | Quantization | VRAM | KV Headroom | Fits? | Recommended Labels |
|-------|-------------|------|-------------|-------|--------------------|
| Qwen3.6:35b-a3b | Q4_K_M | ~20 GB | ~12 GB | Yes | `family=qwen3.6, params=35B, capability/tool-calling=true, capability/reasoning=true` |
| Qwen3.6:27b | Q4_K_M | ~17 GB | ~15 GB | Yes | `family=qwen3.6, params=27B, capability/tool-calling=true` |
| Qwen3:32b | Q4_K_M | ~20 GB | ~12 GB | Yes | `family=qwen3, params=32B, capability/tool-calling=true, capability/reasoning=true` |
| Laguna XS 2.1 | Q4_K_M | ~20 GB | ~12 GB | Yes | `family=laguna, params=33B, capability/tool-calling=true` |
| Nemotron3:33b | Q4_K_M | ~20 GB | ~12 GB | Yes | `family=nemotron3, params=33B, capability/tool-calling=true` |
| Granite4.1:30b | Q4_K_M | ~18 GB | ~14 GB | Yes | `family=granite4.1, params=30B, capability/tool-calling=true` |
| Gemma4:31b | Q4_K_M | ~19 GB | ~13 GB | Yes | `family=gemma4, params=31B, capability/tool-calling=true` |
| LFM2:24b | Q4_K_M | ~14 GB | ~18 GB | Yes | `family=lfm2, params=24B, capability/tool-calling=true` |
| Qwen3:14b | Q4_K_M | ~9 GB | ~23 GB | Yes | `family=qwen3, params=14B, capability/tool-calling=true` |
| Qwen3:8b | Q4_K_M | ~5 GB | ~27 GB | Yes | `family=qwen3, params=8B, capability/tool-calling=true` |
| Any 32B class | Q8_0 | ~35 GB | n/a | No | Exceeds VRAM |

### RTX 4090 - 24 GB VRAM (`ollama-b`)

> **Constraint:** `num_parallel=1` required - `num_parallel=2` causes page cache OOM preventing model reload.

| Model | Quantization | VRAM | KV Headroom | Fits? | Recommended Labels |
|-------|-------------|------|-------------|-------|--------------------|
| Qwen3.6:27b | Q4_K_M | ~17 GB | ~7 GB | Yes | `family=qwen3.6, params=27B, capability/tool-calling=true` |
| LFM2:24b | Q4_K_M | ~14 GB | ~10 GB | Yes | `family=lfm2, params=24B, capability/tool-calling=true` |
| Gemma4:12b | Q4_K_M | ~8 GB | ~16 GB | Yes | `family=gemma4, params=12B, capability/tool-calling=true` |
| Qwen3:14b | Q4_K_M | ~9 GB | ~15 GB | Yes | `family=qwen3, params=14B, capability/tool-calling=true` |
| Qwen3.5:9b | Q4_K_M | ~6 GB | ~18 GB | Yes | `family=qwen3.5, params=9B, capability/tool-calling=true` |
| Granite4.1:8b | Q4_K_M | ~5 GB | ~19 GB | Yes | `family=granite4.1, params=8B, capability/tool-calling=true` |
| LFM2.5:8b | Q4_K_M | ~5 GB | ~19 GB | Yes | `family=lfm2.5, params=8B, capability/tool-calling=true` |
| Qwen3:8b | Q4_K_M | ~5 GB | ~19 GB | Yes | `family=qwen3, params=8B, capability/tool-calling=true` |
| Granite4.1:3b | Q4_K_M | ~2 GB | ~22 GB | Yes | `family=granite4.1, params=3B, capability/tool-calling=true` |
| Any 32B class | Q4_K_M | ~20 GB | ~4 GB | Tight | Loads, but too little KV cache for long discussions |
| Any 24B class | Q8_0 | ~25 GB | n/a | No | Exceeds VRAM |

## Choosing Among These

The selection framework lives in [Choosing a Model](../../concepts/choosing-a-model/): rank on tool-call fidelity rather than coding benchmarks, budget VRAM with KV cache headroom, size mixture-of-experts models by total parameters, match model size to discussion role, and decide by fitness measurement rather than by leaderboard.

Prefer permissive licenses (Apache-2.0, MIT, and comparable) and avoid non-commercial terms.

## Troubleshooting

### Model stuck in Pending

The controller checks if the model exists on the server. For Ollama, it calls the `/api/tags` endpoint. If the model isn't pulled yet, pull it manually:
```bash
kubectl exec -n ollama deploy/ollama -- ollama pull qwen3:32b
```

### Agent not using the expected model

Check the agent's scheduling status:
```bash
kubectl get agent <name> -o jsonpath='{.status.phase}{"\n"}{.status.message}{"\n"}'
```

If the phase is `Unschedulable`, no Model can hold the agent's context window (a `require` on `kubemoot.ai/context-tokens`), or no Model is Ready on a Ready ModelServer. A missing capability or a smaller size than required does not cause it: the agent runs on the best available model and carries the `ModelDegraded` condition. Check Model labels:
```bash
kubectl get models --show-labels
```

Either relax the `require` selectors or add a Model that matches them. To meet a capability, add a Model that has it; the `ModelDegraded` condition then clears on its own. The agent's Crew shows the same condition as `CapacityAvailable=False` (phase `WaitingForCapacity`) and stays `Ready`, so an upgrade of the crew is not blocked while no model matches.

### Temperature and other inference settings

`temperature` and `maxTokens` live on the Agent CR. `temperature` is optional and unset by default: the request then carries no temperature, and the model server applies the model's own published sampling (vLLM from the model's `generation_config.json`, Ollama from the Modelfile). A value on the Agent is sent on every call and overrides the model for that agent. See [Choosing a model](../../concepts/choosing-a-model/#sampling-comes-from-the-model).

## Migrating from ModelProvider

The kind `ModelProvider` is now `ModelServer`. The rename is clean: there is no alias, no conversion, and the operator does not read a `ModelProvider` object, so the old kind does nothing once the new operator runs. "Provider" no longer names a model server anywhere in the API.

| Before | After |
|--------|-------|
| `kind: ModelProvider`, `kubectl get modelproviders` | `kind: ModelServer`, `kubectl get modelservers` |
| `spec.providerRef` on `Model` and `EmbeddingModel` | `spec.serverRef` |
| Operator chart value `modelProviders` | `modelServers` |
| Agent labels `kubemoot.ai/mulling-provider` and `kubemoot.ai/triage-provider` | `kubemoot.ai/mulling-server` and `kubemoot.ai/triage-server` |
| `topologyKey: provider` in a `CrewSchedulingPolicy` | `topologyKey: server` |
| NATS buckets `kubemoot_provider_state` and `kubemoot_provider_tickets` | `kubemoot_server_state` and `kubemoot_server_tickets` |
| NATS subject `kubemoot.provider.model.<name>` | `kubemoot.server.model.<name>` |
| Bus message fields named `provider` (server state, ticket, latency samples, scheduler performance, signal and discussion metadata, lifecycle messages) | `server` |
| Metrics `kubemoot_provider_*` and the `provider` metric label | `kubemoot_server_*` and `server` |
| `accelerator-mcp` tools `list_providers`, `provider_state`, `calibrate_provider` | `list_servers`, `server_state`, `calibrate_server` |
| Dashboard pages and API under `modelproviders` | `modelservers` |

The bus contract is a new major version because the bucket, subject and field names changed; the agent runtime and the operator must run the same release. The upgrade removes the retired NATS buckets `kubemoot_provider_state` and `kubemoot_provider_tickets` by itself: the chart's NATS bootstrap job deletes those two buckets when they exist and touches no other bucket. A cluster that uses an external NATS (`nats.enabled` false) keeps them until you run `nats kv del <bucket> -f` for each.

To move a cluster:

1. In your manifests and Helm values, rename the kind, `providerRef` to `serverRef`, and `modelProviders` to `modelServers`. Apply the `ModelServer` objects before the `Model` objects that name them.
2. Upgrade the operator chart. The chart applies the new CRDs. Leave the old `modelproviders.kubemoot.ai` CRD installed until the upgrade finishes, because Helm removes the `ModelProvider` objects an earlier release rendered by kind, and that needs the CRD.
3. After the upgrade completes, delete the old CRD once, which also deletes any `ModelProvider` object still in the cluster (none carries a finalizer): `kubectl delete crd modelproviders.kubemoot.ai`.

## Related

- [Scheduler](../../architecture/scheduler/) - Filter / score / bind algorithm and CrewSchedulingPolicy reference
- [Agent CRD](agent.md) - Agent CRD spec
- [KubemootConfig Guide](kubemootconfig-guide.md) - Image versioning and operator config

## RerankModel

Declares a cross-encoder a RAGSource may rerank its candidates with (`spec.rerank.modelRef`). It is served through a ModelServer like an EmbeddingModel, and shaped like one.

### Spec

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `model` | string | (required) | The reranker's name on the server, for example `BAAI/bge-reranker-v2-m3` |
| `serverRef` | string | (none) | Name of the ModelServer to pin the model to. Leave it out and the operator binds it to the first ready vLLM ModelServer, by name, that serves the model |
| `source` | ModelSource | (none) | Where the weights come from, as for an EmbeddingModel; recorded in `status.identity` |
| `protocol` | `vllm` or `tei` | by server | The rerank interface the server answers in: `vllm` for a vLLM server (`POST /v1/rerank`, answered with `results[].relevance_score`), `tei` for Hugging Face Text Embeddings Inference (`POST /rerank`, answered with `[{index, score}]`). Left out, a vLLM ModelServer means `vllm` and any other `tei` |

### Status

| Field | Description |
|-------|-------------|
| `state`, `ready` | `Pending` until a server serves the model, then `Available` |
| `boundServer`, `endpoint`, `protocol` | The server, the model's base URL and the protocol the query service speaks to it |
| `identity` | What serves the model, from `spec.source` |
| `conditions` | `Ready` |

A reranker leaves no vectors behind, so it has no fingerprint and a change of it rebuilds no index. It does not download models: a vLLM server serves the models it was started with. See [Reranking](../ragsource-guide/#reranking).
