---
title: "Kubemoot Observability"
description: "What a Kubemoot crew exposes for observation: discussion signals, metrics, logs, and traces, the surfaces that render them, and the external stack they rely on."
weight: 3
---

How to observe what a Kubemoot crew is doing: the data it exposes, the surfaces that render it, and the external observability stack it depends on. For the dashboard UI itself see [dashboard.md](dashboard.md); for the consensus protocol that produces most of this data see [agentic-consensus.md](../architecture/agentic-consensus.md).

## What you can observe

| Domain | Signals | Where it comes from |
|--------|---------|---------------------|
| **Discussions / consensus** | Thread lifecycle, per-agent signals (`triaging`, `evaluating`, `waiting`, `agree`, `concern`, `stand_aside`, `failure`, `block`, `advisory`, `synthesis`), settle decisions, synthesis text | Coordinator + agents publish to NATS `kubemoot.discuss.<namespace>.<crew>.*` |
| **Agent activity** | Heartbeats while queued for an accelerator, triage vs evaluation phases, per-call server attribution (which model/server/accelerator served each call) | Agent runtime signals + metadata |
| **Accelerators & scheduling** | Loaded-model footprints, in-flight tickets, server readiness, total/used VRAM, scheduling decisions | Operator-published server state (NATS KV) + DCGM |
| **Quality** | MCP tool quality verdicts (hot/failing/out-of-norm) | MCP quality pipeline → `kubemoot.quality.*` |
| **RAG indexing** | Source indexing progress, chunk/embed status | RAGSource controller |
| **Fitness** | Per-scenario/iteration pass-rates, assertion results, durations, full conversation transcripts | `CrewFitness` / `CrewFitnessSuite` → XLSX in NATS Object Store |

## Surfaces

- **Kubemoot Dashboard**: the primary real-time view (discussion threads & timeline, agent topology, NATS messages, fitness suites, accelerator and model activity). Updates push-style via NATS JetStream SSE and k8s watch→SSE. See [dashboard.md](dashboard.md).
- **NATS JetStream**: the event substrate. Streams: `KUBEMOOT_CHRONICLE`, `KUBEMOOT_QUALITY`, `KUBEMOOT_CHAT`, `KUBEMOOT_OPERATOR`, `KUBEMOOT_DISCUSS`. Anything the dashboard shows is reconstructable from these. How long each is kept, and who decides, is in [Data retention and limits](data-retention.md).
- **Prometheus metrics and Grafana dashboards** (optional): every Kubemoot component serves Prometheus metrics, and Kubemoot ships Grafana dashboards for them. See [Metrics: Prometheus and Grafana](#1-metrics-prometheus-and-grafana-optional).

## The three pillars of observability

Kubemoot leans on the cluster's existing observability stack rather than shipping its own. The three pillars (**metrics, logs, spans**) are at different stages.

### 1. Metrics: Prometheus and Grafana (optional)

Kubemoot runs without Prometheus or Grafana. They are recommended: with them you can
watch the scheduler place calls, discussions settle, and RAG sources answer, over time.

**What serves metrics.** Each component serves Prometheus metrics, and each metric
carries a description (its `# HELP` line):

| Component | Where | How |
|---|---|---|
| Agents in legacy mode (the default) | port `http` (8080), `/q/metrics` | plain HTTP |
| Agents with `spec.harness.mode: sidecar` | the sidecar, port `http` (8080), `/metrics` | plain HTTP |
| RAG query services | port `http` (8000), `/metrics` | plain HTTP |
| Operator | port `metrics` (8080), `/metrics` | HTTPS; the caller needs permission to `get` the non-resource URL `/metrics` |

**Seeing the metrics and what they mean.** Metrics change as Kubemoot grows, so read
the live list rather than a copy. Kubemoot's own metrics start with `kubemoot_`.

```bash
# From an agent, with descriptions: the # HELP lines
kubectl get --raw "/api/v1/namespaces/<crew-namespace>/pods/<agent-pod>:8080/proxy/q/metrics" \
  | grep '^# HELP kubemoot_'
```

With Prometheus scraping them, the same descriptions come from its metadata API
(`/api/v1/metadata?metric=<name>`), and Grafana's metrics browser shows them next to
each metric name. Every Kubemoot metric has a description. The operator's metrics
are served over HTTPS and need a token, so read their descriptions through
Prometheus or Grafana.

**Scraping.** With the Prometheus Operator (for example kube-prometheus-stack), the
operator chart creates PodMonitors for the agents, the query services, and the
operator (`metrics.podMonitor`, on by default). They render only when the cluster
serves the PodMonitor API, so a cluster without it gets nothing. Give them the labels
your Prometheus selects monitors by; kube-prometheus-stack selects
`release: <its Helm release name>` unless it is configured otherwise:

```yaml
metrics:
  podMonitor:
    labels:
      release: kube-prometheus-stack
```

The agents' PodMonitor adds a `crew` and an `agent` label to every series, from the
pod's `kubemoot.ai/crew` and `kubemoot.ai/agent` labels; the `namespace` label comes
from the scrape.

Every agent registers its `kubemoot_discussion_*` series when it starts, at zero, so the
Discussions dashboard shows each crew before its first question. The
`kubemoot_scheduler_*` series carry the server and model of a call, so they appear with
the agent's first call.

For the operator's HTTPS endpoint the chart also creates a metrics reader: a
ServiceAccount allowed to read `/metrics` only, whose token the operator's PodMonitor
presents. The operator serves its metrics with a self-signed certificate, so that
PodMonitor skips certificate verification; the token still has to pass the operator's
authentication and authorization. Without the Prometheus Operator, scrape the same
endpoints with your own scrape configuration.

Accelerator metrics (utilization, memory, temperature) come from the accelerator's own
exporter where one runs, such as NVIDIA's DCGM exporter; Kubemoot does not install it.

### Retrieval metrics

The vector store, the query services and the index builds export these. The names are stable; each has a
`# HELP` line. A query service's series carry the `ragsource` label; the operator's carry
`ragsource_namespace` (not `namespace`, which a scrape sets to the pod's own).

| Metric | Type | Labels | Served by | Meaning |
|---|---|---|---|---|
| `kubemoot_query_requests_total`, `kubemoot_query_success_total`, `kubemoot_query_errors_total` | counter | `ragsource` | query service | Queries received, answered and failed |
| `kubemoot_embedding_time_ms_total` | counter | `ragsource` | query service | Time spent embedding questions. Divide its rate by the rate of answered queries for the average |
| `kubemoot_search_time_ms_total` | counter | `ragsource` | query service | Time spent searching the vector store |
| `kubemoot_query_rerank_time_ms_total`, `kubemoot_query_rerank_errors_total` | counter | `ragsource` | Go query service | Time the reranker took, and reranks that failed. Only a source with `spec.rerank` reports them |
| `kubemoot_query_fingerprint_match` | gauge | `ragsource` | Go query service | 1 while the source's embedding model embeds as it did when its index was built, 0 while it does not (the source is then not ready). Absent while unchecked |
| `kubemoot_query_fingerprint_mismatch_total` | counter | `ragsource` | Go query service | Checks that found the model changed |
| `kubemoot_rag_index_builds_total` | counter | `ragsource_namespace`, `ragsource`, `outcome` | operator | Index builds by how they ended: `success`, `failed`, or `discarded` (the model changed while the build ran) |
| `kubemoot_rag_index_build_seconds` | histogram | `ragsource_namespace`, `ragsource`, `outcome` | operator | How long builds ran |
| `kubemoot_rag_rebuilds_started_total` | counter | `ragsource_namespace`, `ragsource`, `reason` | operator | Rebuilds beside a serving index, by why: `model` (another model, server or vector size), `identity` (other weights), `fingerprint` (the model embeds differently), `store` |
| `kubemoot_embedding_fingerprint_probes_total` | counter | `ragsource_namespace`, `embeddingmodel`, `where`, `result` | operator | Probes by where they ran (`bind`, `before_build`, `after_build`) and what they found (`ok`, `mismatch`, `error`) |
| `kubemoot_vectorstore_provisions_total` | counter | `result` | operator | Provisionings of a namespace's schema and role, `ok` or `error` |

The vector store's own health comes from CloudNativePG's metrics when the chart runs the store
(`kubemootConfig.vectorStore.cloudNativePG`): `cnpg_collector_up`, `cnpg_backends_total` and
`cnpg_pg_database_size_bytes`, scraped by the chart's `PodMonitor` for the Cluster. The chart adds one query to
them, `cnpg_vectorstore_schema_size_bytes{schema}`, the size of every namespace's schema (the schema is named
`kubemoot_<namespace>`, hyphens becoming underscores). The query services are scraped by the existing query
service `PodMonitor`. An index build's pod is gone before a scrape, so the operator measures builds from the Job
and exports the result; the indexer has no metrics endpoint of its own.

### Grafana dashboards

Kubemoot ships four dashboards, in a `Kubemoot` folder by default:

- **Kubemoot Overview**: model calls and their duration, agents evaluating, RAG query rates and timings, memory and CPU.
- **Kubemoot Discussions**: discussion threads, signals, phases, and tokens.
- **Kubemoot Retrieval**: the vector store (health, connections, the size of the database and of every namespace's schema), query rate, errors, search, embedding and rerank time per RAGSource, index build duration and outcome, rebuilds started and why, and the embedding fingerprint (mismatches and where they were found, and which sources are held back). See [Retrieval metrics](#retrieval-metrics).
- **Kubemoot Scheduler**: where agents' model calls run (by server, model, and kind), cold starts, waits for capacity, generation speed, the placement policy (how far each policy's predicted completion time was from the measured one, and, in shadow mode, how often the learned policy agrees), and each server's calibration, speeds, and drift.

They are agnostic of any one cluster: every panel picks its Prometheus through a
data source variable, and namespaces, crews, and servers are variables filled from
the metrics, so nothing names a cluster, crew, server, or model. The Overview,
Discussions, and Scheduler dashboards filter their agent panels by crew. Install them the way your
Grafana loads dashboards:

| Your Grafana | How |
|---|---|
| Runs the dashboard sidecar (the Grafana Helm chart, kube-prometheus-stack) | The operator chart creates a ConfigMap per dashboard that the sidecar loads (`grafana.dashboards`, on by default). Set `label`, `labelValue`, `folder`, and `namespace` to match the sidecar's configuration. |
| Is run by the Grafana Operator | Set `grafana.dashboards.grafanaOperator.enabled: true` and `instanceSelector` to match your Grafana; the chart creates a GrafanaDashboard per dashboard. |
| Anything else | Import each dashboard with Grafana's Import dashboard and pick your Prometheus data source. The JSON files are in the chart's `dashboards/` folder, and releases that list them carry them as assets of the [GitHub Release](https://github.com/kubemoot/kubemoot/releases), byte for byte the chart's files, which are signed with the chart. |

The chart also publishes the [dashboard map](../../reference/dashboard-map/), a ConfigMap that tells a UI which dashboard or panel shows a given Kubemoot object.

The dashboards fill as the metrics are scraped; the scheduler's server panels need
the operator's metrics, and its placement panels need the agents'.

### 2. Logs: content-free structured stdout; aggregation is yours

- The coordinator, agents, gateways, sidecar and operator write **structured logs** to stdout: phase transitions, signal publishes, `failure` causes, tool call names, scheduling decisions. Kubemoot logs to stdout and leaves the backend to you (Loki, Elasticsearch, your cloud's log service); it ships none.
- **Logs carry no content by default.** A log line names a thread, a crew, an agent or a tool and gives sizes (`84 chars`), counts, timings and outcomes. It does not carry the question a person asked, an answer or synthesis, prompt text, tool arguments, tool results, the body of a failed reply or a secret. With the switch off that holds at every log level, including debug.
- **Turning content on, for debugging.** Set the environment variable `KUBEMOOT_LOG_CONTENT=true` on the component and raise its log level to debug. The lines that carry content are then written, at debug, and only then. With the variable unset or `false` those lines are not written at all. One variable covers the three components that honor it: the agent runtime, the MCP gateway and the operator. The discussion gateway, the crew liaison, the agent sidecar and the dashboard server never log content, and the variable does nothing for them. Set it in the component's container environment; for an agent, that is the Agent's `spec.deployment.env`. Only Kubemoot's own lines are governed: a library's own wire logging is set by its own log category, so leave HTTP client and NATS client categories off debug when the logs go to a shared backend.
- **It is your decision.** Content in logs puts people's questions into your log backend, under that backend's access and retention. Turn it on for a bounded debugging session and turn it off after.
- **What logs let you observe:** per-pod debugging by `kubectl logs`, and, with a collector and a backend of your choice, central search and retention. Tracing a discussion across components uses the thread id, which every discussion line carries.

### 3. Spans / traces: OpenTelemetry, one trace per discussion

Agents and the coordinator emit OpenTelemetry traces with W3C trace context. One discussion is one trace, whichever harness its agents use: native agents (the agent runtime) and Moot Mesh sidecars write the same span names, the same resource attributes and the same `traceparent` on every bus message.

**Point it at a collector.** Export is off until you name an OTLP/HTTP collector, for example `http://otel-collector.observability:4318`.

| Where | How |
|---|---|
| Every agent | Set `defaults.otelCollectorEndpoint` in KubemootConfig. The operator gives sidecar agents the endpoint in their contract (`observability.otlpEndpoint`) and native agents the environment variable `KUBEMOOT_OTLP_ENDPOINT`. |
| One native agent | Set `KUBEMOOT_OTLP_ENDPOINT` in the Agent's `spec.deployment.env`. |

The runtime sends spans to `<endpoint>/v1/traces` over OTLP/HTTP. With no endpoint nothing is exported, but an incoming trace context still passes through an agent unchanged, so a trace is not cut by an agent that exports nothing. Any `QUARKUS_OTEL_*` setting on a native agent overrides these defaults, for example to add collector headers.

**What is traced.**

| Span | Made by | Carries |
|---|---|---|
| `discussion` | the coordinator, from the question to the answer | `kubemoot.thread`, `kubemoot.crew`, `kubemoot.origin`, `kubemoot.convened` (who was convened) and `kubemoot.outcome` |
| `phase <name>` | the coordinator, one per phase the discussion passes through | `kubemoot.phase`, `kubemoot.phase.reason` |
| `turn` | an agent, one pass over a message | `kubemoot.thread`, `kubemoot.trigger`, `kubemoot.agent` |
| `publish <signal>` | an agent, each signal it publishes | the trace context, also in the message's `traceparent` field and NATS header |
| `chat <model>` | an agent, each model call | `gen_ai.operation.name`, `gen_ai.provider.name`, `gen_ai.request.model`, token counts `gen_ai.usage.input_tokens` and `gen_ai.usage.output_tokens`; the native agent adds `gen_ai.response.model`, `gen_ai.response.id` and `gen_ai.response.finish_reasons`; the sidecar adds `kubemoot.server` |
| `execute_tool <name>` | a native agent, each tool call | `gen_ai.tool.name`, `gen_ai.tool.call.id`, `gen_ai.tool.type` |

Every span carries the resource attributes `kubemoot.namespace`, `kubemoot.crew`, `kubemoot.agent` and `kubemoot.harness` (`native`, or the sidecar harness). The agent runtime also produces the Quarkus extension's spans for its own HTTP server and client calls. The question's trace context arrives on the request message's `traceparent` header and parents the `discussion` span; the coordinator's messages carry the current phase's context, so every agent's `turn` hangs under it. A coordinator restart that hands a thread to another replica starts a new `discussion` span in the same trace.

**Content is off.** No prompt, answer, tool argument or tool result goes into a span by default. Set `KUBEMOOT_TRACE_CONTENT=true` on a native agent to add `gen_ai.input.messages` and `gen_ai.output.messages` to `chat` spans and `gen_ai.tool.call.arguments` and `gen_ai.tool.call.result` to `execute_tool` spans. This switch is separate from `KUBEMOOT_LOG_CONTENT`: a trace backend has its own retention and readers, so enabling content in logs for a debugging session never sends text to it. The sidecar never records content in spans. Leave the switch unset on any cluster whose collector feeds a shared backend. Subscriber identity, where Kubemoot has it, is only ever a hashed id on a span and never a metric label.

The dashboard keeps its live view from the bus; spans are an addition for your trace backend (Tempo, Jaeger, Phoenix and others).

The reference cluster runs an **otel-collector** (OTLP `4317`/`4318` to `tempo.observability:4317`) and **Grafana Tempo** as the trace backend.

One pillar (logs) still has a gap; see [Future work](#future-work).

## Conversation View and Debug Layer

The dashboard's Discussions page shows the conversation: the question, the coordinator's one-line subcommittee message (which agents it convened and a short reason each, taken from the crew capability catalog), the agents' positions, and the answer. The thread counts as complete for the person when the answer is delivered; the status reads Answered at the synthesis.

Token counts, per-message timings, the thread summary, the placement panel, the triage result, the `thread_close` message, and anything agents send after the answer (learning, memory journaling, metrics) sit in a debug layer. The bug button in the thread header turns it on; it is off by default and the choice is remembered in the browser. Nothing is removed from the thread, the debug layer only shows more of it. Messages after the answer carry an "after the answer" note.

The coordinator sends the `subcommittee` message once per thread, after it selects the agents; its `metadata.convened` lists each agent's `name` and `reason`.

## Agent Span Graph

The dashboard's span graph visualizes each agent's participation timeline with split bars showing overhead (queue/triage) vs inference time. Each agent's row names the server (or accelerator) its calls ran on and the model, in the row tooltip and in the badge shown on hover. Colors are assigned dynamically from message metadata. Legend:

| Element | Description |
|---------|-------------|
| **Agree** | Agent ran tools and found relevant data to contribute |
| **Advisory** | Coordinator identified relevant technologies and context for the query |
| **Concern** | Agent found a potential risk or caveat worth highlighting |
| **Block** | Agent raised a serious objection; synthesis is halted |
| **Stand Aside** | Query is outside this agent's domain; no contribution |
| **Proposal** | Onboarding agent proposed a new tool to fill a capability gap |
| **Synthesis** | Coordinator synthesized all agent contributions into a final answer |
| **Triaging** | Agent is queued on the triage accelerator deciding whether to contribute |
| **Evaluating** | Agent passed triage and is running full tool-calling inference |
| **Heartbeat** | Agent is alive, queued for or running LLM inference |
| **Inference** | Saturated bar portion: actual LLM inference time |
| **Overhead** | Faded bar portion: accelerator queue wait and triage time before inference |
| **Queue Depth** | Red circle on bar: number of other agents running inference on the same accelerator concurrently |

Signal markers (vertical ticks) appear on bars when an agent has multiple signal types, e.g., the coordinator bar shows purple advisory ticks within its amber synthesis bar. Bars start at each agent's actual first message timestamp, not at t=0.

The topology page (`/topology`) shows agent relationships as a graph, with real-time node pulsing when agents receive chat messages via `kubemoot.chat.>` SSE.

> The span graph **infers** its bars from NATS signal timestamps. The same discussion is also exported as true OpenTelemetry spans (see [Spans](#3-spans--traces-opentelemetry-one-trace-per-discussion)); rendering the graph from them is future work.

## Future work

Two items remain.

### Logs: a log aggregation backend

Stand up a log backend so the already-structured JSON logs are centrally searchable and retained, instead of per-pod `kubectl logs`.

- **Decision: Grafana Loki.** Completes the existing Grafana "LGTM" stack (Loki/Grafana/Tempo/Prometheus): one pane of glass, label-based indexing, lightweight (object-storage backed), and native **trace↔log correlation** (jump from a discussion span to that agent's logs by `trace_id` once traces land).
- *Considered and rejected:* Elasticsearch/ELK: stronger full-text search and analytics, but heavy (JVM, RAM/disk), a separate Kibana UI, and weaker trace correlation. A poor footprint trade on accelerator-saturated hardware.
- **Collection** is backend-agnostic: the existing otel-collector can ship pod logs via its `loki` or `elasticsearch` exporter (filelog receiver), so the choice is only the store. Do **not** route logs through NATS; keep app-events and logs separate, on the standard path.
- **Kubemoot side:** ensure structured logs carry `trace_id`/`thread_id` so logs correlate with the OTel spans below. Logs are content-free by default (see [Logs](#2-logs-content-free-structured-stdout-aggregation-is-yours)), so a backend that ingests them holds no question text unless you turn that on.

### Spans: the dashboard on OpenTelemetry spans

Agents and the coordinator now emit true spans (see [Spans](#3-spans--traces-opentelemetry-one-trace-per-discussion)). The dashboard's span graph still infers its bars from bus signal timestamps and keeps its live view. Rendering the graph from the spans, and replaying a past discussion from the trace backend, is the remaining work.
