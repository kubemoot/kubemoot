---
title: "Model Server Adapters"
description: "The contract an engine adapter fills so the scheduler can place calls on any model server: what it must publish, what it may leave unknown, how an opaque OpenAI-compatible server is treated, and the conformance test every adapter passes."
weight: 6
---

> **Audience:** contributors who add a model server type, and operator developers. You do not need to know how the scheduler works to write an adapter. This page is the whole contract.

Every scheduled call reaches a model server through the OpenAI-compatible chat API (`/v1/chat/completions`), so the call path is the same on every engine. What differs is how the operator sees a server and how it asks the server to load or free a model. An engine adapter supplies exactly those two things. Adding a model server type is one adapter, one registry line, and one row in the conformance test.

## The interface

The seam is `engine.Adapter` in `operator/internal/engine`:

```go
type Adapter interface {
    Probe(ctx context.Context, spec aiv1alpha1.ModelServerSpec) (Snapshot, error)
    Ready(ctx context.Context, spec aiv1alpha1.ModelServerSpec, model string) error
    Release(ctx context.Context, spec aiv1alpha1.ModelServerSpec, model string) error
}
```

An adapter is built by an `engine.Factory` over an HTTP client and registered by `ModelServer` `spec.type` in `DefaultEngines` (`operator/internal/controller/modelserver_engines.go`). The scheduler never reads an engine. It reads the server state the `ModelServer` reconciler publishes from the adapter's `Snapshot`, so nothing about vLLM, Ollama or any other engine reaches the placement code.

An adapter receives the server's whole spec, not one address, because a server is not a process: it may be one server, a pool behind one endpoint, or one server per model. Adapters are safe for concurrent use.

## What an adapter publishes

`Probe` returns a `Snapshot`. Each field is either read from the engine or unknown. An unknown field is a nil pointer, a nil map or a `false` "known" flag, and a reader treats it as unknown, never as zero.

| Group | Fields | Rule |
| --- | --- | --- |
| Models | `Loaded` with `LoadedKnown` and `LoadedSizesKnown`; `Available` with `AvailableKnown`; `ModelStates` (`awake`, `asleep`, `available`) | Publish what the engine lists. A model the server does not have never appears in any list and is never reported `awake`. |
| Slots and context | `ContextLengths` per model | The window each model gets per request. A model present with 0 was asked about and the engine gave no window. |
| Queue and load | `RequestsRunning`, `RequestsWaiting`, `KVCacheUsage`, `MetricsRead`, `GenerationTokens` | Only from the engine's own metrics. When the metrics cannot be read or parsed, leave them nil. |
| Switching | `SwitchCostMs`, `HostMemoryParkedMiB` | Only when measured. |
| Identity | `AcceleratorModel` | Only when the engine says. |

The operator fills `MetricsReadAt` and `GenerationTokensPerSecond` from consecutive probes. An adapter leaves them unset, and it never publishes `draining` (the operator publishes it while a model switch waits).

### Must

- **Fail only when the server gave no usable answer.** `Probe` returns an error when the server is down, answers an error status for everything, or answers nothing the adapter can read. A partial answer returns a `Snapshot` with the unread fields unknown.
- **Report a server that does not report the model faithfully.** Either refuse the probe or leave the model out. Never report a missing model as ready.
- **Treat unreadable metrics as unknown.** A malformed `/metrics` page must not become a count of zero.
- **Honor the caller's context.** A probe the caller cancels returns promptly with an error.
- **Act by state, not by time.** `Ready` returns when the engine accepted and the model is in the state asked for; the caller reads the result back through `Probe`. Do not add sleeps or timeouts to pace a switch.

### May leave unknown

Everything beyond the model list: loaded sizes, request counts, cache use, context windows, switch costs, accelerator name. A server that reports none of it still works. The scheduler places calls on it by its declared capacity instead of by live state.

## An opaque OpenAI-compatible server

An opaque server answers the OpenAI-compatible API and publishes no engine state the adapter reads: no usable metrics, no sleep or wake, no way to load or unload a model on request. llama.cpp's `llama-server`, LM Studio and LocalAI are in this class until an adapter of their own reads their metrics. The scheduler treats it as fixed capacity:

- **Capacity is declared, not read.** The memory and parallelism the scheduler uses come from the `ModelServer`'s `scheduling` settings, as for any server Kubemoot cannot measure. The adapter reports no accelerator memory in use. `TestOpaqueServerIsPlacedByDeclaredCapacity` (`operator/internal/controller/modelserver_opaque_capacity_test.go`) shows it: a probe with `LoadedKnown` false leaves the capacity untouched, and `buildServerState` publishes `spec.scheduling.memoryMiB` as the budget with no loaded models.
- **Every listed model is awake.** `GET /v1/models` is the model list, and each model it lists is ready to answer now.
- **No load or unload.** `Ready` and `Release` do nothing and send no request. A model switch never waits on it.
- **No engine state.** Request counts, cache use and sleep state stay unknown. The agents' placement tickets, which count the calls each agent has in flight, keep the live counts.

`enginetest.OpaqueAdapter` is the reference for this class. It is test support, not registered for any type. A generic OpenAI-compatible server type ([kubemoot issue 729](https://github.com/kubemoot/kubemoot/issues/729)) starts from it and adds what a deployment needs, such as the API key.

An engine that is OpenAI-compatible and also reports state, such as OpenVINO Model Server on `/metrics`, is not opaque. Its adapter publishes the counts it can read and passes the same conformance test as a full engine.

## Alignment with the Model Server Protocol

The Kubernetes Gateway API Inference Extension defines a Model Server Protocol: the metrics a model server exposes (queued requests, running requests, key-value cache utilization, and the like) so a picker can route by live state. vLLM implements it natively, SGLang and Triton are supported, and llama.cpp's server exposes Prometheus metrics. The `Snapshot` follows the same idea. Queue depth, running requests and cache utilization are the same signals, so an adapter for a server that already speaks the protocol mostly maps its metric names onto `Snapshot` fields. Kubemoot goes further only where scheduling needs more than routing: per-model state (`awake`, `asleep`, `available`), context windows, and switch costs. The protocol is a reference for what to read. The `Snapshot` is Kubemoot's own contract, and no adapter is required to implement the protocol.

## The conformance test

`operator/internal/engine/conformance_test.go` runs `enginetest.Run` over a table of adapters against a fake server (`operator/internal/engine/enginetest`). Each row names the adapter factory, the fake's profile, a spec builder, and two capabilities: whether the engine publishes request counts, and whether `Ready` and `Release` act on it. Every adapter passes every check:

| Check | Input | Expectation |
| --- | --- | --- |
| Lists the served model | healthy server | the snapshot names the model |
| Server down | closed listener | error |
| Server error | every path answers 500 | error |
| Model missing | server lacks the model | error, or a snapshot without the model |
| Malformed metrics | unparseable `/metrics` | error, or the counts unknown |
| Engine state | counts 3 running, 2 waiting, cache 0.25 | read exactly when the row says the engine publishes them, unknown otherwise |
| Slow response | the probe's request is held | cancelling the caller ends the probe with an error |
| Probe is read-only | any server | every request a probe sends is a GET |
| Lifecycle | `Ready`, `Release`, then a model that is missing | state follows `awake` then not awake and a missing model fails, or a fixed-capacity adapter sends no request at all, even for a model it does not list |

The fake server serves `/v1/models` and `/v1/chat/completions` (text, tool calls and server-sent-event streaming) for every profile. `ProfileVLLM` adds the health, sleep and metrics endpoints, `ProfileOllama` adds `/api/ps`, `/api/tags` and `/api/generate`, and `ProfileOpaque` adds nothing. `TestConformanceRejectsBrokenAdapters` proves the suite can fail: it runs each check against small broken adapters (zero counts on malformed metrics, a missing model reported awake, a probe that ignores its context, a fixed-capacity adapter that calls the server, an empty snapshot, a probe that writes) and against cases that declare `Lifecycle` or `RequestCounts` wrongly, and asserts each fails for its own reason. `enginetest` is test support only: `TestEnginetestIsNotImportedByProductionCode` fails when any non-test file imports it (the linter configuration does not enable depguard, so this test is the enforcement).

A test changes the engine state with `Update`, injects a failure for a path or for all paths, makes a request slow with `Hold`, and waits on a state with `WaitFor`. Nothing paces a test with a sleep.

## Adding an engine

See [Add a model server](../../community/development/#add-a-model-server) in the development guide for the steps. The scheduler's own treatment of each engine is in [Kubemoot Scheduler](../scheduler/#the-engine-adapter-seam).
