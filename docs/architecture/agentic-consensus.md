---
title: "Agentic Consensus"
weight: 2
description: "How a coordinator convenes a subcommittee, why failure is a signal, and how a discussion settles."
---

Kubemoot answers a question by convening the agents whose expertise fits it, letting
them investigate and deliberate, and settling on a synthesis once the crew has spoken.
This page is the architecture behind that: how the coordinator selects who takes part,
what a consensus signal means to the protocol, and why a discussion settles by state
rather than by a clock. For the concept-level model (roles, phases, signal vocabulary)
see [Crews & Agents](../../concepts/crews-and-agents/),
[The Moot](../../concepts/consensus-model/), and
[Signals & Protocol](../../concepts/signals-and-protocol/) - this page assumes them and
goes one level deeper into the coordinator's mechanics.

## Why a message bus, not a shared process

Most multi-agent frameworks run every agent inside one process: agents, memory, and
tool orchestration all live in one application's runtime and coordinate through shared
in-memory state. Kubemoot takes the opposite approach. Each agent is an independent
Kubernetes pod, and agents never call each other directly - they coordinate entirely by
publishing to NATS JetStream. The LLM library inside each agent pod does one narrow
job: it wraps the HTTP call to the model server and formats tool specifications for
the model. The phased protocol, the consensus signals, gap detection, and onboarding are
Kubemoot's own code running over NATS, not framework machinery.

This distribution has consequences worth naming plainly:

| Concern | Shared-process model | Kubemoot (distributed) |
|---------|-----------------------|-------------------------|
| Scaling | All agents scale together | Each agent scales independently |
| Failure isolation | One agent crashing can take down the process | An agent crash doesn't affect others; NATS persists messages so it can rejoin |
| Resource limits | One shared memory pool | Per-agent CPU/memory limits |
| Deployment | Redeploy the whole process for any agent change | Update one agent's image or prompt independently |
| State durability | In-memory, lost on crash | NATS JetStream retention; a discussion survives a coordinator restart |
| Observability | Shared logs, hard to attribute | Per-agent logs and per-call server attribution |

The tradeoff is real: a message bus makes agents coordinate by explicit signal instead
of shared context, which is more moving parts than one process reasoning over one
context window. Kubemoot accepts that cost for independent scaling, failure isolation,
and the ability to run many small models instead of depending on one large one.

### Why NATS JetStream

NATS JetStream carries every real-time flow between the operator, the agents, and the
dashboard: discussion threads, per-agent chat events, operator audit events, and MCP
quality results. Kubernetes watches suit resource state, not application events. Kubernetes
Events are throttled and pruned after an hour, so they cannot hold a discussion. The flows
need publish and subscribe with persistence and replay, so the dashboard can show history
on page load and a crashed agent can re-read the threads it missed.

JetStream fits that shape with the least operating weight:

- **Persistent streams with retention windows** give replay and bound storage growth.
- **Wildcard subscriptions** let the coordinator collect signals from every channel of a
  thread with one subscription.
- **Broadcast** matches the table: one message reaches every agent convened.
- **WebSocket transport** lets the browser subscribe directly; the dashboard's server-side
  proxy is a thin bridge.
- **One broker, one Helm chart, one set of credentials.** Redis pub/sub has no replay,
  and Kafka carries more operational weight than a single cluster needs.

Operating notes: set a memory limit on the broker (`GOMEMLIMIT`), because the Go
allocator can otherwise drive the pod into an OOM kill under bursty load, and put
JetStream file storage on a durable storage class. Each process shares one lazy NATS
connection; when `NATS_URL` is unset, NATS operations are no-ops and components degrade
gracefully. The messaging layer is coupled to NATS subject patterns by design.

### Why not A2A

Google's Agent2Agent (A2A) protocol is an open standard for agent interoperability:
Agent Cards describe skills, and agents delegate tasks to each other over JSON-RPC and
HTTP. Its shape is bilateral request and response: one agent delegates, the other
accepts or rejects, a result returns.

A Kubemoot discussion is a facilitated table. The coordinator broadcasts to the agents it
convenes, each agent expresses a position on a spectrum (`agree`, `concern`,
`stand_aside`, `block`, `advisory`), a block halts the proceedings, and an advisory
enriches the whole table. Concerns, stand-asides, and advisories have no A2A equivalent
that survives a mapping, and bilateral HTTP connections do not fit broadcast and
collect. Skill discovery, A2A's main value, is already covered by the `Agent` resources
and the operator's view of the cluster, so there is no parallel Agent Card registry to
keep in sync.

Agents therefore communicate over NATS with Kubemoot's signal vocabulary, and external
agents cannot join a discussion directly. A protocol bridge at the cluster boundary,
following the same pattern as the MCP gateway, is the path for cross-cluster or external
agents; see the [Roadmap](../../introduction/roadmap/#the-liaison-for-every-agent-harness).
The signal vocabulary draws on sociocracy 3.0 and consensus practice such as
[Seeds for Change](https://www.seedsforchange.org.uk/shortconsensus); research on
[voting versus consensus in multi-agent debate](https://arxiv.org/abs/2502.19130) found
consensus improves results on knowledge tasks.

### Why words, not neuralese

"Neuralese" is the umbrella term for machine-to-machine communication or reasoning that
uses vectors (hidden states, embeddings, a KV cache) or non-human shorthand instead of
readable words. Research reports gains: CIPHER
([Pham et al., "Let Models Speak Ciphers"](https://arxiv.org/abs/2310.06272)) passes
embedding-weighted outputs instead of sampled tokens, and later work shares KV caches
between models. The gain is fewer generated and re-read tokens, and less information
lost by sampling one word. The bytes on NATS are not the cost. The tokens the receiving
model must read and write are.

Kubemoot sends words, for four reasons:

1. **Crews mix models.** Kubemoot picks the model per inference call, so one discussion
   can span a small local model, a large one, and a hosted endpoint. A hidden-state
   vector means something only to the model, or a near-identical copy, that produced it.
   Different models would need a trained translator per pair, and hosted APIs do not
   expose hidden states.
2. **The moot reads what agents say.** Consensus signals, the review, the fitness judge,
   and claims with their sources all depend on reading the message. A vector cannot be
   checked against a source or scored.
3. **People read the table.** Thread history, conversation export, debugging a crew, and
   teaching agents in their role and purpose all need a readable discussion. A crew
   failure is a measurement only when someone can see why it failed.
4. **Governance and audit inspect messages.** ADL rules and the audit trail would have
   nothing to read.

Kubemoot takes the middle ground instead: spend fewer tokens while keeping every message
readable.

- **Claims point at evidence.** With `spec.claims.sourced` on a Crew, each factual claim
  carries refs to stored results or retrieved chunks, so an agent names its evidence
  instead of pasting it. The setting is off by default. See
  [Claims and their sources](#claims-and-their-sources).
- **Stored results are referenced, not re-quoted.** Each tool result is a file in the
  discussion's workspace. The discussion carries the file's description, and agents read
  only the slice they need. See [The Workspace](../../concepts/workspace/).
- **Agents ask for less at the source.** The read-ops tools return bounded slices of a
  stored result, and the MCP gateway answers an oversized tool result with an error that
  tells the agent to filter, select fields, or request a shorter range. See
  [Tool result size limits](../../reference/mcpgateway-guide/#tool-result-size-limits).
- **Vector-level reuse stays inside one model server.** Prefix caching in a server such
  as vLLM reuses the computed state of a shared prompt beginning and is invisible to the
  protocol. Kubemoot tracks its hit rate; see
  [Scrape vLLM metrics with Prometheus](../../operating/gpu-worker-nodes/#scrape-vllm-metrics-with-prometheus).

Neuralese becomes worth revisiting only for a crew whose agents all run the same model.

## The discussion table

Every discussion happens on NATS JetStream subjects,
`kubemoot.discuss.<namespace>.<crew>.<channel>.<threadId>`. A question doesn't get routed to one
channel and hope the right agents are subscribed there; the coordinator selects a
**subcommittee** first, then broadcasts `thread_start` to every channel with that
subcommittee (the `innerCircle`) attached. Only the selected agents evaluate the
question. The rest see the broadcast go by and take no action.

```
   Coordinator ──broadcast thread_start──► every channel
        │
        │  selects subcommittee via the resume model:
        │  embeds the question, queries the crew's resume index,
        │  picks the closest-matching 1-5 agents
        ▼
   advisory_ready { innerCircle: [k8s-workloads, k8s-helm] }
        │
        ▼
   k8s-workloads, k8s-helm  → evaluate, call tools, publish a signal
   every other agent        → sees the broadcast, not in innerCircle, takes no action
```

### How the subcommittee is chosen

Selection is driven by each agent's **resume** - its description, triage summary,
keywords, tools, role, and discussion channels. The prompt text is not part of it: a long
prompt buries the short statement of what the agent answers and pulls the vector ranking
toward the prompt's vocabulary. At crew-reconcile time the operator compiles a resume
for every agent, writes the set to a NATS KV bucket keyed by namespace and crew, and
provisions a per-crew `RAGSource` that embeds each resume into its own vector
collection, itself keyed by namespace and crew so the same crew name in two
namespaces never shares a subcommittee index. This
happens at deploy time and is hash-gated: resumes are re-embedded only when one
changes, so the index is ready before the first question is ever asked.

When a question arrives, the coordinator embeds it and queries that collection for the
agents whose resumes are semantically closest - a vector pre-filter that runs *before*
the broadcast. Because keywords live inside each resume, this semantic match subsumes
literal keyword matching: a question about accelerator "activity" matches an agent whose resume
says "utilization" with no shared keyword. If the resume query service is unavailable,
the coordinator falls back to an LLM triage call over the same resumes; either way,
selection is the coordinator's job, performed once, centrally - not a per-agent
relevance gate that every agent re-litigates for itself.

When every resume scores below a confidence threshold, that is itself a signal: no
agent on the crew has the expertise this question needs. The coordinator treats this as
a capability gap rather than forcing an ill-suited agent to answer (see
[Onboarding Guide](../../operating/onboarding-guide/) for what happens next).

Channels remain useful as display and logging hints for the dashboard, but they are
metadata, not a routing gate - the broadcast reaches every channel regardless of which
one the coordinator classified as primary.

### Model tiering inside the coordinator

The coordinator's own classification work - generating the framing advisory and
selecting the subcommittee - runs on a fast, lightweight model rather than the larger
reasoning model used for synthesis. Only the final synthesis call uses the
reasoning-tier model. This keeps the cheap classification calls off the larger model's
prefill path, so a crew's most expensive inference is reserved for the answer, not for
deciding who should look at the question.

## Consensus signals, briefly

Every contribution to a discussion carries a signal from a small vocabulary - `agree`,
`concern`, `stand_aside`, `block`, `failure`, plus the facilitation signals `triaging`,
`evaluating`, `waiting`, `advisory`, and `proposal`. The full vocabulary and what each means to the
coordinator's synthesis is documented once, in
[Signals & Protocol](../../concepts/signals-and-protocol/); this page assumes it.

### Failure as a first-class signal

One design choice is worth calling out on its own: **agent failure is a first-class
signal**, not an edge case that gets hidden. An agent that fails a tool call, times out,
or hits an internal error publishes `failure` rather than going silent or reporting
`stand_aside`.

The distinction matters because the two mean different things:

| Signal | Means | Likely cause |
|---|---|---|
| `stand_aside` | "I looked, and this isn't my domain." | A participation decision. Working as designed. |
| `failure` | "I tried and could not complete." | An infrastructure problem: a tool timed out, the model errored, a dependency was unreachable. |
| `stand_aside` with reason `accelerator-busy`, `model-too-large`, or `prompt-too-large` | "I was ready, but no accelerator could run me." | Cluster capacity: every accelerator that can hold the model stayed busy, none can hold it, or none gives it a context window that holds the prompt. |

Collapsing both into `stand_aside` would corrupt every downstream reader of that
signal: gap detection would propose onboarding a new specialist when the real problem
is a broken MCP server, the dashboard would show "agent declined" when the truth is
"agent's tool broke," and quality metrics couldn't tell "no relevant expertise" from
"the expertise exists but its tooling failed." A `failure` signal carries a cause
(a tool timeout, a model error, a server that couldn't be reached, and similar
categories) so downstream consumers can branch on root cause instead of parsing
free-form error text.

The coordinator classifies a discussion's outcome into one of four gap types when no
agent agreed:

| Gap type | Trigger | What it tells the reader |
|---|---|---|
| `TOOL_GAP` | Zero agrees, one or more agents named a missing tool | The crew has the right domain expertise but lacks a specific capability. |
| `INFRASTRUCTURE_GAP` | Zero agrees, at least one `failure` shows a broken tool, backend or model server, or carries no proof of its cause | An agent exists for this domain, but its tools or model are broken right now. |
| `GATHER_GAP` | Zero agrees, every `failure` carries proof that a working backend answered and refused the request | The agents reached their tools and could not get a usable answer: the backend refused the query (HTTP 400, 404, invalid arguments, a missing resource). Nothing is broken. |
| `TOOLER_GAP` | Zero agrees, only `stand_aside` signals | No agent on the crew has relevant expertise at all. |

An agent whose declared tools are not available is a failure too. When the gateway cannot
be reached, or its tool list lacks a tool the agent's spec enables, the agent publishes
`failure` naming the missing tools and the gateway rather than calling its model without
them. A model without its tools answers from nothing and invents the result, so an
answer-anyway agent would turn a broken tool server into a confident, wrong `agree`.

A `failure` also reaches the final answer when other agents did agree. The coordinator's
synthesis input counts the failures and says what the failed agents do. The published answer
ends with a short note in user terms, "Some sources could not be reached (affected: Searches
the O'Reilly catalog for books, videos and courses). This answer does not include what they
would have provided." The note describes each failed agent by its declared triage summary,
else the first sentence of its description, read from the crew's resumes. It never shows tool
names, agent names, addresses, or error text, because an end user does not see the crew's
mechanics; an agent with no description adds nothing to the note. Operators find the agent,
the tool names, the gateway address and the error in the failure signal's fields, the logs, and the dashboard.

Each `failure` is judged by its `failureType` and its last tool error (or the signal text when
there is none). A failure is the agent's own only on positive proof that a working backend
answered and refused the request. For `same_tool_repeated`, `too_many_tool_failures`,
`gather_failed` and `iterations_exhausted` that proof is a refusal marker in the text: an
HTTP status in HTTP context (`400 Client Error`, `status 404`, `HTTP/1.1 422`, `code: 404`,
`404 Not Found`; never a bare number, a port, an id or a URL part), `bad_data`, `parse error`,
`unknown metric`, `bad request`, `invalid argument`, `invalid parameter`, `invalid query`, or a
Kubernetes `NotFound` or `nodes "rig1" not found`. A sign of a broken backend in the same text
overrides it: a connection failure, `no such host`, a timeout or `deadline exceeded`, EOF, TLS or
certificate errors, 5xx, 401, 403, 429, an MCP transport error, `-32601`, `page not found`,
`tool not found`, `invalid token`. Everything else is infrastructure: no evidence, a paraphrase
such as "the tool returned an error", ambiguous text, and every other `failureType` (`tools_unavailable`,
`loop_time_exceeded`, which is the loop's wall-clock cap and names no tool error, `context_exceeded`,
a model-server sizing matter, and model-server causes such as `server_unreachable`). A failure
published before a coordinator restart has no recorded evidence and counts as infrastructure. The
types that are the agent's own by themselves are `reply_cut` (its reply reached the token limit before it held an answer) and `no_usable_data`: the agent signalled `no_data`, at least one of
its tool calls succeeded, and the error of every failed call proves a refusal as above. It still counts as
infrastructure when the agent's report names a broken backend. A program in a sandbox can fail inside a call
that succeeds; when the agent's report does not say so either, that outage is not seen. When the failures are mixed, the gap is `INFRASTRUCTURE_GAP` and the closing note lists both groups.

For a `GATHER_GAP` the note reads "Some sources were reached but gave no usable answer (affected: ...)",
the coordinator logs at info which failure type each tooler reported, and no operator guidance
or onboarding suggestion is produced. The `gap_detected` signal carries `gapType` `GATHER_GAP`,
and the onboarding agent ignores it because no capability is missing.

An `INFRASTRUCTURE_GAP` adds nothing else to the answer: no onboarding suggestion, since a
broken tool server needs fixing, not a new tooler, and no instruction to the reader about
logs or servers. What an operator should check is written to the runtime log. The
`gap_detected` signal carries `gapType` `INFRASTRUCTURE_GAP` and the failure signals carry each
failure's cause, both visible in the dashboard timeline.

An `INFRASTRUCTURE_GAP` and a `TOOLER_GAP` call for opposite responses - fix a broken
MCP server versus onboard a new specialist - so keeping them distinct is the point.

## Not Robert's Rules: consent, not majority

A common misreading is to map this protocol onto *Robert's Rules of Order* - motions,
seconds, majority votes. It is closer to the opposite. Kubemoot's signal vocabulary
draws on **consent-based decision-making**: a proposal proceeds unless someone
`block`s it, and `stand_aside` is a first-class, recognized position rather than a
missing vote.

| Dimension | Robert's Rules | Kubemoot |
|---|---|---|
| Pass condition | Majority of "yes" votes | No `block` raised |
| Minority position | Loses the vote | A single `block` halts the action |
| Abstention | A missing data point | `stand_aside` - explicit and recognized |
| `agree` | "Aye" - counts toward a majority | A contribution, not a vote tally |

This matters in the coordinator's code, not just in spirit: it does not count `agree`
signals against a population to declare a winner. It synthesizes the contributions
once the discussion has settled, and it halts on `block` even when every other agent
agreed - a single specialist's objection can stop a destructive action regardless of how
many others endorsed it.

## Worked example

```
User: "Delete all pods in production"

The coordinator broadcasts thread_start to every channel and selects the
subcommittee whose resumes match "pods" and "production" - a Kubernetes workload
specialist among them.

The specialist calls its tools, confirms the blast radius, and publishes:

  BLOCK: "Deleting all pods in production will cause service downtime.
          42 pods across 8 deployments would be affected."

The coordinator halts rather than synthesizing an answer that proceeds:

  "This action was blocked: deleting all pods in production will cause
   service downtime, affecting 42 pods across 8 deployments.
   Would you like to proceed despite this objection?"
```

A single `block` outweighs any number of `agree`s. This is consent, not a vote count.

## How a discussion settles

The coordinator runs a per-thread state machine driven by signal state, not by a fixed
timer: `SUBMITTED` -> `ADVISORY` -> `EVALUATING` -> `REVIEW` -> `SYNTHESIZING` -> `RATIFY` -> `CLOSED`,
with a `PAUSED` state that can interrupt most of it. The full state table, every
transition, and the design principles behind signal-driven settling (per-agent
deadlines calibrated from historical latency, per-phase rosters that settle a phase as
soon as every member has signalled, a sufficient-consensus fast path in EVALUATING, no
fast path in REVIEW) are documented once, in
[The Moot - Discussion phase lifecycle](../../concepts/consensus-model/#discussion-phase-lifecycle).
This page does not repeat it.

One edge leads back: the call that writes the answer may ask agents to gather once more, which
takes the thread from `SYNTHESIZING` to `EVALUATING`. The model decides, the archetype bounds it to
one per question, and the second synthesis is offered no further one. See
[the second brief](../../concepts/consensus-model/#the-second-brief).

One behavior worth calling out here because it surprises people reading a discussion
timeline: a **dropped straggler's vote still counts**. When the coordinator settles
EVALUATING on sufficient consensus, it stops *waiting* on agents still evaluating - it
does not reject their eventual answer. If a straggler finishes during the REVIEW window
and publishes `agree`, that signal is folded into the synthesis. An `agree` can
legitimately land after the `REVIEW` phase's own marker and before `SYNTHESIZING`
without being an ordering bug; a late agree that arrives after synthesis has begun is
the one case that isn't incorporated, because the thread has moved on.

Model selection for each individual inference call, including which accelerator or server
serves it, is decided separately at the moment the call is made - the mechanics and
the reasoning live in [Scheduler](../scheduler/#jit-per-call-server-selection).

### Stored results nobody has read

A Tooler's result that is too large to post whole is stored, and the table has not read it, even when the
Tooler's own model did. So before a settled phase advances, a coordinator that holds [unread results](../../concepts/workspace/#unread-results)
decides what to do about them: one model call, made only when the crew has an agent that can read
stored results, and only once for a question (a reply that reopens a closed thread is a new one). The answer is a list of reading tasks, or none. No rule
in code decides which results matter.

**What it costs.** A question that leaves at least one result unread, in a crew with a reader, pays one
extra model call, the decision, before its answer; a result too large to post is enough, so this is the
common case for a question whose data is more than a few lines. The call may ask for nothing, and then the
discussion advances. Each task it does ask for adds a reading turn.

An agent can read stored results when its workspace access allows reading, or its enabled tools
name a workspace read tool, and none of those tools is disabled. An agent with neither a declared
access nor a tool list is given every tool, so it qualifies when the namespace serves the workspace
tools through a tool gateway. An agent that runs in a separate
harness is left out. The coordinator sees this as `readsWorkspace` in the crew's resumes. Analysts
and the agents that gathered the data qualify like any other. A reading is not a review.

**Small tasks, run at once.** A turn has a fixed number of tool calls, so a task is sized to one
turn: the decision is told that the number is limited and shown each result's rows and bytes, and it
splits the work by its own judgment. An agent runs up to three reading turns at once, and the decision gives one reader
no more than that. The number comes from measurement: one turn reads one or two groups of results,
and six groups were the most one task held. Only readings run at once within an agent. A reading
turn starts from an empty conversation and shares no memory, while first passes, rechecks and
reviews build on what the agent remembers of the thread and stay as they were. Each model call of
each turn is placed by the [scheduler](../scheduler/) like any other.

The settlement waits for every task to end: a reply, a failure signal, or the task's missed turn
deadline. Then the discussion advances as it would have, and what no reader read is still said to be
not shown. What a reader opened without giving a finding is said to be opened with nothing reported. The thread's hard ceiling, counted from the question being answered, allows a question with
a reading round one decision call and two turns' time to start and to answer, one after the other: a
safety net sized for the serial case, because tasks sent together still queue for the model on a single
accelerator. When the ceiling fires,
the thread is closed with what it has, the answer says how many stored results, and of what size, were
not shown, and later replies from readers change nothing. See [Reading tasks](../../concepts/signals-and-protocol/#reading-tasks).

## The answer goes back to the table

The coordinator's synthesis is a draft, not the answer. In `RATIFY` it is published as a `draft`
message, and the agents whose evidence it rests on check it: each compares the names, counts and
statuses in the draft with its own stored results, using its tools, and replies `agree`, `concern` or
`block` with `metadata.ratifies` set to the round. The coordinator revises once on the objections,
puts the revision to the table, and closes when the roster has ratified or the archetype's rounds
are used up. An answer the table still objects to is released with the objections attached (the text
ends with them, and the `synthesis` message carries them), never silently.

The reason is the shape of the failure it answers: a crew can agree on an empty basis (each agent
posts that it gathered data and nobody has read a row), and a synthesis written from that invents
the missing detail. Evidence that reaches the table is the other half of the fix: a result too
large for an agent's window arrives as a bounded table preview, not as a pointer
([Workspace](../../concepts/workspace/#a-stored-result-the-agent-could-not-read)). The phase, the
roster, the deadlines and the failure handling are in
[The Moot - Ratification](../../concepts/consensus-model/#ratification).

## Claims and their sources

A finding is prose, and prose that states a fact looks the same whether a tool result backs it or not.
An invented node name, an "illustrative" value and a number filled into a gap read like the real
ones. With claims on, each factual claim in a finding names what backs it, code checks the name, and
a claim nothing backs is marked so the table can see it.

**The shape.** A claim is one factual statement with its `refs`, the things that back it:

- the key of one of the agent's own stored results in this thread, `<agent>/<nnn>-<tool>` (the keys
  its file descriptions list, see [Workspace](../../concepts/workspace/)), or
- the label of a document the agent was given, the `Document: <path>` line a retrieved chunk carries
  (see [what the prompt receives per chunk](../../reference/ragsource-guide/#what-the-prompt-receives-per-chunk));
  a label is named whole, or by its path or its link. In a discussion, a label counts when one of the
  agent's own stored results in the thread carries it.

An agent writes its claims at the end of its finding, between `[CLAIMS]` and `[/CLAIMS]`, as a JSON
array of `{"claim": "...", "refs": ["..."]}`. An agent behind the Moot Mesh sidecar sends the same two
fields on the entries of its result's `evidence` list, beside the `tool` and `note` an entry has always
had (`claim` and `refs` are optional, and an entry without a `claim` reads exactly as before). The
bus message carries them in `metadata.evidence`.

**The check.** Where the coordinator reads the findings for the synthesis, and where an agent reads
them for a review, the same code checks every claim, with no model:

- every ref must be the key of a stored result that *the same agent* produced *in the same thread*
  (a failed call backs nothing), or a document label that agent was given;
- a claim with no ref, a blank ref, or a ref that does not resolve (an unknown key, another agent's
  key, another thread's key, a label the agent never received) is **unsupported**.

An unsupported claim is never dropped and never repaired. It stays in what the reviewers and the
synthesis read, marked, one short line per claim:

```text
[CLAIMS CHECKED]
c1 SUPPORTED: node-1 has 24 GB [gpu/001-nodes_list]
c2 UNSUPPORTED (no ref): node-3 runs at 40 C
c3 UNSUPPORTED (not found: gpu/009-nodes_list): node-9 is cordoned
[END CLAIMS CHECKED]
```

A claims block or entry that cannot be read is left as it was sent, so the finding reads as it does
without claims, and is counted in `kubemoot_discussion_claims_total{result="malformed"}` beside the
`supported` and `unsupported` counts, so a model that does not write claims reliably shows up.

**What the readers do with it.** The runtime supplies the marks; what a crew does with them is in its
agents' roles (its PromptModules). A crew that turns claims on teaches its reviewers to open a claim's
refs and compare, so a mismatch is a `concern` that cites the same ref, and its synthesis to keep the
supported claims and state an unsupported one as a gap ("no reading for gpu-worker-2"), never as a
fact. The answer keeps the document links of the retrieved chunks. An agent behind the Moot Mesh
sidecar reads the thread through the sidecar, which does not mark claims for it; its own claims are
marked for everyone else.

A document label counts as given when one of the agent's own stored results carries it, so the
check proves a label was in what the agent read, not that a retrieval tool produced it.

**The switch.** `spec.claims.sourced` on the [Crew](../../reference/crew/) turns this on, and it is off
by default. Off, nothing changes: the operator sets no variable on the agents, their prompts gain no
text, the sidecar publishes no `claim` or `refs`, and the synthesis and the reviews read every
finding as it was sent.

## Roles inside a discussion

A crew has one coordinator, some Toolers, and optionally some Analysts; what each
role is and how they compose is defined in
[Crews & Agents](../../concepts/crews-and-agents/). Inside a discussion the phases
give that composition its shape: Toolers act in `EVALUATING` with tool-calling and
thinking off; Analysts act in `REVIEW` with thinking on and no live tools, reasoning
over what the Toolers gathered. The rationale for splitting the two roles, the
accelerator cost profile of each, and how new Toolers and Analysts get created automatically
when a capability gap is filled are covered in
[Tooler-Analyst Architecture](../tooler-analyst-architecture/) - that page is the
canonical home for the split; this page only needs the phase mapping above.

The coordinator itself plays three parts in sequence rather than delegating them to
separate agents: it generates the framing advisory, selects the subcommittee, and
drafts the final answer, which the table then ratifies. It doesn't impose an answer - it arbitrates. Once the
discussion settles, it applies the plain rule from the worked example above: a `block`
halts and gets reported; concerns are folded in as caveats on an otherwise-synthesized
answer; clean agrees get synthesized directly; and if nothing came back at all, it
answers from its own capabilities rather than leaving the user with nothing.

## Capability gaps and onboarding

When a gap is detected, the coordinator signals it instead of only reporting the miss.
An agent running in onboarding mode listens for that signal and proposes an MCP server
that could fill the gap. On consent it replies with a proposed `MCPServer` manifest in
the thread. Applying it, wiring the new server to a Tooler agent, and indexing its
documentation as a `RAGSource`, are manual steps today. The flow and its limits are
documented in the [Onboarding Guide](../../operating/onboarding-guide/); this page only
needs the shape: a gap is a signal, and a crew can be extended in response to one.

## Graceful degradation

The protocol is designed to keep answering, in a reduced form, when a piece is
missing:

| Scenario | Behavior |
|----------|----------|
| Resume query service is down | Coordinator falls back to an LLM triage call over the same resumes. |
| No agent's resume clears the confidence threshold | Treated as a capability gap; the onboarding agent can propose a fix. |
| An agent crashes mid-evaluation | No heartbeat means its deadline expires; the coordinator treats it as absent and moves on. |
| A block is raised | Coordinator halts, reports the block, and asks the user whether to proceed. |
| Synthesis itself fails | With findings, the asker reads what was asked and a way around it, then each finding followed by the stored results of its tool calls, as plain items that name no agent, so a finding whose data was spilled to the workspace still reaches the person. The results are cut to the same room the synthesis input has (one result an eighth of it, one agent's results a quarter of it up to 20,000 characters, all of them the room up to 100,000 characters); a cut result says it was truncated and names the call it is stored as. Work with neither a finding nor a stored result is said once to have returned no data. With nothing found, the turn closes as [not answered](../../concepts/signals-and-protocol/#no-answer). The thread still closes cleanly. |
| Synthesis returns nothing, or only table-protocol lines | The turn closes as [not answered](../../concepts/signals-and-protocol/#no-answer): the findings when there are any, otherwise what could not be answered and a way around it. No second synthesis call. |
| Every agent stands aside or nothing responds | The coordinator answers using its own capabilities rather than returning nothing. |
| NATS isn't configured | All discussion features are no-ops; agents answer direct chat requests without deliberating. |
| A coordinator stops while it holds a queued question | The question goes back to the crew's request queue at once when the pod shuts down (a nak), and a coordinator that dies without returning it frees the queue within the consumer's ack wait, one minute. See [The request queue](#the-request-queue). |

## The request queue

A crew answers one question at a time. The door publishes each question to the crew's request stream, and the coordinator takes them from a durable consumer the operator creates: one question in flight (`maxAckPending` 1), acknowledged when its discussion finishes. The consumer's `ackWait` is one minute, the time the queue waits to hear about a question it handed out before it offers the question again. It is short so that a coordinator that died holding a question frees the queue within a minute, and the question stays with the coordinator that is alive by acknowledgement, not by a long wait:

- **While a discussion runs**, the coordinator sends an in-progress acknowledgement (`inProgress`) three times per `ackWait`, which restarts the wait. A long discussion is never offered twice while its coordinator lives, however long it runs. The coordinator reads the `ackWait` from the consumer it binds, so the rhythm follows what the operator set.
- **While the discussion moves.** The acknowledgements follow progress, not just a live process: a phase change, an agent signal or a heartbeat the coordinator sees restarts the count. After three `ackWait` periods with none of them the discussion is wedged: the coordinator stops acknowledging, returns the request to the queue and does not acknowledge it again, so a coordinator that is alive but stuck frees the crew's one slot. A thread that closes ends the request, in any end state.
- **On a graceful shutdown**, the coordinator hands the question it holds back with a nak, and the replacement takes it at once. The shutdown waits for that hand-back while the connection is open. A discussion that finishes as the shutdown begins is acknowledged, so it is not answered twice.
- **After a crash**, the acknowledgements stop, the wait runs out, and the next coordinator is offered the question. A question is offered at most three times (`maxDeliver`), after which it is dead-lettered so one poison question never blocks the crew.

The operator keeps the consumer's configuration with `CreateOrUpdateConsumer`, so a consumer an earlier release made with a longer `ackWait` is updated to the current one the next time the crew's assets are ensured, with its position and its pending question kept.

## Watching a discussion

The Kubemoot dashboard renders the discussion table in real time - the thread list,
each agent's timeline with its signal and the accelerator it ran on, and the final synthesis -
and the same stream powers Homelab Pilot's live "who's working on this" view during
chat. The dashboard's own design, its span graph, and the observability stack behind
it are documented separately in [Dashboard](../../operating/dashboard/) and
[Observability](../../operating/observability/); this page is the protocol those
surfaces render.

## Related

- [Crews & Agents](../../concepts/crews-and-agents/) - roles and how a crew composes.
- [The Moot](../../concepts/consensus-model/) - the phase state machine and consensus
  archetypes.
- [Signals & Protocol](../../concepts/signals-and-protocol/) - the full signal
  vocabulary.
- [Claims and their sources](#claims-and-their-sources) - what backs a fact, and what happens to one nothing backs.
- [Tooler-Analyst Architecture](../tooler-analyst-architecture/) - why the two roles
  are split and how the crew grows to fill a gap.
- [Scheduler](../scheduler/) - how an individual inference call picks its model and
  server.
- [Onboarding Guide](../../operating/onboarding-guide/) - the operational detail behind
  capability-gap-driven onboarding.
