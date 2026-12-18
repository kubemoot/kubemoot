---
title: "Crew CRD"
description: "The Crew CRD groups Agents into one team and configures crew-wide settings such as the discussion gateway and the shared working memory the agents use."
weight: 2
---

## Overview

A `Crew` groups a set of `Agent`s (joined by the `kubemoot.ai/crew` label) into one collaborating team, and configures crew-wide concerns: the discussion gateway and the crew's **working memory**. Agents are the workers; the Crew is the team-level context they share.

**Who may put an Agent in a Crew.** The label decides which crew's memory an Agent's pods reach in the Moot store, so the operator's admission check ties it to the Crew: creating an Agent with the label, or changing the label, is allowed only to someone who may `update` that Crew (checked with a SubjectAccessReview), and the Crew need not exist yet. An Agent also may not name, in `spec.deployment.serviceAccountName`, the ServiceAccount `<crew>-agents` of a Crew it is not in. The same holds the other way round: a new Crew is refused while an Agent outside it already runs as its `<crew>-agents` account. Both webhooks refuse every request when they are not wired to the cluster, rather than skipping the rule. An update that leaves the label and the account as they are, such as the operator adding its owner reference, is not checked again.

```yaml
apiVersion: kubemoot.ai/v1alpha1
kind: Crew
metadata:
  name: homelab-pilot
  namespace: crew-homelab-pilot
spec:
  description: "Homelab infrastructure crew"
  discussion:
    enabled: true
  memory:
    enabled: true
    injectLimit: 8
  retention:
    conversations:
      window: 14d
```

The namespace separates names. The same crew name can run in many namespaces side by
side: the discussion, request, artifact, and memory subjects and keys a crew uses carry its
namespace and crew name after a fixed prefix (some operator subjects carry no namespace), so two crews named
`homelab-pilot` in two different namespaces do not collide. Each namespace also has a NATS
account of its own, which is the security boundary between namespaces; inside a namespace each
component is a user limited to its own crew's streams and buckets. See
[Security model and known limitations](https://github.com/kubemoot/kubemoot/blob/main/SECURITY.md#security-model-and-known-limitations).

## Domain-Agnostic by Design

Kubemoot is the orchestration substrate; the **domain** comes from the crew, not from Kubemoot. A crew declares its own Toolers (live data via MCP) and Analysts (reasoning via RAG) in its Helm chart, points them at the operator, and gets a panel of experts with consensus collaboration. The same machinery serves any domain:

| Application | Toolers (MCP Tools) | Analysts (RAG Knowledge) |
|---|---|---|
| **Infrastructure ops** (homelab-pilot) | kubectl, Helm, Proxmox, Prometheus, k8sgpt | Kubernetes/Proxmox/Talos docs |
| **Kafka operations** | Kafka MCP tools (topics, consumer groups, configs) | Kafka / Confluent docs |
| **Oncology research** | (discussion-only) | PubMed papers, trial data, protocols |
| **Security operations** | SIEM / scanner tools | CVE databases, compliance frameworks, playbooks |

Because the domain is the crew's, a crew must be **portable** across clusters - which is exactly why nothing cluster-specific is baked into prompts and why working memory (below) is learned at runtime, per cluster.

## Spec Fields

| Field | Type | Description |
|-------|------|-------------|
| `description` | string | Human-readable purpose |
| `purpose` | string | Why the crew exists, in a sentence (1 to 512 characters). The operator sets it when it forms an ephemeral crew, and an ephemeral crew needs one. The ledger keeps its digest |
| `archetype.name` | string | The [`CrewArchetype`](../crewarchetype/) that coordinates the crew's agents: their discussion, roles and craft. Unset, the Moot's default applies (the install default, chart value `archetypes.defaultCrew`, `panel`). See [Archetypes](../../concepts/archetypes/) |
| `schedulingPolicyRef` | string | The [`CrewSchedulingPolicy`](../../architecture/scheduler/#crewschedulingpolicy---the-affinity-class-crd), in the crew's namespace, whose rules place the crew's model calls. Any number of crews may name one policy; the policy names no crew. Unset, the scheduling block of the crew's CrewArchetype applies, else the install default (no per-phase rules). A name that matches no policy falls back the same way, and `SchedulingPolicyResolved` says so |
| `lifecycle` | object | How long the crew lives: `mode`, `idleWindow`, `parent`, `formerHash`. Left out, the crew is standing. See [Lifecycle](#lifecycle) |
| `discussion` | object | Discussion gateway config (`enabled`, `resources`, `access`) - the HTTP entry point for external clients. Left out, `resources` asks for 5m CPU and 48Mi, may use 128Mi, and has no CPU limit; the operator sets `GOMEMLIMIT` to 90 percent of whatever memory limit applies. See [The door](../moot/#the-door) |
| `memory` | object | Crew working-memory policy - see below |
| `workspace.defaultAccess` | enum | The workspace access of every agent in the crew that declares none of its own: `none`, `read`, `write` or `readWrite`. An Agent's `spec.workspace.access` overrides it; left out, the KubemootConfig's `workspace.defaultAccess` applies, and with none declared agents behave as they always have. See [Agent](../../reference/agent/#specworkspaceaccess) |
| `defaultTimeZone` | string | The IANA time zone (such as `America/New_York`) in which the crew states today's date when the asker's client sent no zone. Left out, or a name that is not an IANA zone, the crew uses UTC. See [the turn context line](../../concepts/agent-context/#the-turn-context-line) |
| `claims.sourced` | bool | Each factual claim in an agent's finding names what backs it (a stored-result key of its own calls in the thread, or the label of a document it was given), code checks every name before the reviewers and the synthesis read the claim, and a claim with no name or one that does not resolve is marked unsupported, never dropped. Default `false`: nothing about the agents changes. See [Claims and their sources](../../architecture/agentic-consensus/#claims-and-their-sources) |
| `connectedAccounts` | []object | The outside services whose accounts the crew needs: name, displayName, purpose, usage, scopes, authorizeURL, tokenURL, revocationURL, tokenHosts. See [Connected accounts](../connected-accounts/) |
| `network.allowedIngress` | []LabelSelector | Namespace selectors whose pods may reach the crew's discussion gateway when the operator generates network policies, for example the namespace of the web server that fronts the crew. See [Network policies](../../concepts/network-policies/) |

## Lifecycle

`spec.lifecycle` says how long the crew lives. See [Crew Lifecycle](../../concepts/crew-lifecycle/) for the idea, and this section for the fields.

| Field | Type | Description |
|-------|------|-------------|
| `lifecycle.mode` | enum | `standing` (the default): kept until someone deletes it. `ephemeral`: the operator retires it when it is idle. It cannot change after the crew is made, and an ephemeral crew needs `spec.purpose` |
| `lifecycle.idleWindow` | duration | Ephemeral only. How long the crew has no open thread and its last turn settled before it retires. Left out, the operator's default applies (15 minutes) |
| `lifecycle.parent` | string | Ephemeral only. The crew of the same namespace that formed this one as a sub-crew. It owns the sub-crew next to the Moot |
| `lifecycle.formerHash` | string | Ephemeral only. The SHA-256 digest, in hexadecimal, of the principal that asked for the crew. The operator sets it. The principal is never stored |

The Moot owns every crew of its namespace. The status of an ephemeral crew adds:

| Field | Description |
|-------|-------------|
| `status.lastActivityTime` | When its last discussion thread settled, as the operator saw it on the bus |
| `status.openThreads` | The threads it started and has not closed: `id` and `since`. A thread older than the operator's maximum thread age no longer holds the crew busy |
| `status.openThreadsOverflow` | Open threads past the list's 256 bound. While above zero the crew is busy |
| `status.retirement` | The retirement in progress: `threadId` of the write-up request, `requestedAt`, `writtenUpAt`, `closedAt`, `ledgerRecordedAt` and the `outcome` (`writeup` or `no-writeup`). Absent while the crew works |

A standing crew records none of these.

## Working Memory

The crew learns facts about *its* environment at runtime and recalls them later, so it stops re-discovering what it already figured out. This is what lets a crew be **portable**: nothing about a specific cluster (node names, label schemes, topology) is baked into agent prompts - the crew discovers those at runtime and remembers them per-cluster.

### The discover → remember → recall loop

1. **Discover, never assume.** When a query names a logical resource (e.g. a GPU "gpu-a"), agents do NOT assume how it's labeled. They run a discovery query (e.g. the bare metric to read its real labels), map the logical name to a real label value, then query. (See the `tool-using-specialist-discipline` PromptModule.)
2. **Remember.** When an agent resolves a durable fact, it emits a directive in its response:
   ```
   REMEMBER: <topic> | <key> | <value>
   example: REMEMBER: gpu-topology | gpu-a | DCGM label exported_namespace="ollama-a", RTX 5090
   ```
   The runtime persists it to crew memory and strips the line from the user-facing answer (same structured-output convention as `TOOL_GAP:`).
3. **Recall (auto-injection).** On every query, the runtime injects the crew's *relevant* facts into the agent's system context under `## Crew Working Memory`. The agent starts already knowing - it does not have to choose to look it up. Discovery becomes a one-time cost **per cluster**, amortized across all later queries.

### Where memory lives

Memory is kept in the namespace's [Moot store](../moot-store/), not in the crew's own NATS buckets. This is a clean cut: facts a crew kept in a `kubemoot_crew_memory_<crew>` bucket before are not migrated, and the bucket is gone. A crew starts with empty memory in the store.

Every crew has memory, because every crew has a Moot and every Moot has a store. The operator gives the crew's agents the store's address and a projected ServiceAccount token (audience `kubemoot-moot-store`), runs the agents as the crew's own ServiceAccount, `<crew>-agents` (unless an Agent names its own), and lists that ServiceAccount as the crew's caller of the store. Nothing needs configuring per crew or per namespace. If the store is not ready the turn is never failed for it: recall is empty and nothing is kept until it is.

Storage is cheap (facts are a few hundred bytes); injection into LLM context is expensive (tokens and tool-calling degradation). They are separate:

- **Storage** belongs to the store: how long a fact lives (`factTTL`), how many a scope holds (`maxFacts`), which is evicted first, what counts as a credential and who may be named as a source are the store's settings and its [data rule](../moot-store/#the-data-rule). Recall refreshes a fact's use time, at most once per six hours.
- **Injection** (`injectLimit`) is small and **relevance-filtered**: facts that share a word with the query rank first, then the most recently used, capped at `injectLimit`. An accelerator query surfaces accelerator facts, not the whole memory.

### Three scopes: the Moot's, the crew's and a person's

Every fact lives in exactly one [scope](../moot-store/#memory-scopes), and the scope is part of the record, never a convention in a key.

- **Moot scope** holds what every crew of the namespace shares. A crew only reads it. Facts get there by promotion when a crew retires: the operator moves what the crew learned about the project to the Moot's scope. A turn recalls the Moot's facts after the crew's.
- **Crew scope** holds facts about the cluster and the domain: label mappings, topology, what a tool returns. Every turn of the crew recalls them, whoever asks. `REMEMBER:` writes here.
- **Person scope** holds facts about the person asking: their preferences, their projects, how they like answers. `REMEMBER_PERSON: <topic> | <key> | <value>` writes here. It is off unless you opt in with `spec.memory.personScope`, and the store keeps it only when its own `people` setting is on. A fact is kept only when the turn has a person the door verified.

```yaml
spec:
  memory:
    personScope:
      enabled: true     # default false: the agents are told to keep nothing about a person
```

A person's fact is kept in the person scope under the id the door gave the person, a keyed hash. The person's name, their subject at the identity provider and their token are never stored. The runtime, not the model, names the person: it takes the id from the turn's verified principal, and the store accepts person scope only with the [door's signed assertion](../moot-store-api/) for that person and conversation. The assertion lasts as long as the turn may run, not 60 seconds, and names one person and one conversation, so a compromised agent cannot read or write another person's memory.

| Situation | What happens |
|-----------|--------------|
| `personScope` is off or absent | A `REMEMBER_PERSON:` line is dropped and nothing is stored. The next turn's memory context says "This crew does not keep facts about people." |
| On, and the turn has no verified person (anonymous caller, or no assertion) | The line is dropped. The memory context says the conversation has no verified person |
| On, and the turn has a verified person | The fact is stored in that person's scope. The turn recalls that person's facts and the crew's, and never another person's |
| Anonymous turn | Recalls the crew's scope (and the Moot's) only |

**Retention.** The store keeps person facts for its `personFactRetention` after they were last written; writing one again starts another window, and recalling it does not. The crew's `personScope.retention` is no longer read. A person keeps at most as many facts as the store's `maxPersonFacts`.

**Turning it off.** The `PersonMemory` condition on the Crew says whether the crew's agents are told to keep facts about people (`True` Enabled, `False` Disabled). The operator deletes nothing: the store refuses person memory while its `people` switch is off and removes what was kept at its next sweep. A person's own erasure is immediate.

**Erasing one person.** A person erases their own facts with `DELETE /api/v1/discussions/{crew}/memory/person` on the Moot's door, using the credential they use to talk to the crew. An operator who may `delete` the crew's conversations erases another person's with `?principal=<id>` and a reason in the `Kubemoot-Access-Reason` header; the access is audited like any operator access to a person's data. The door asks the store to erase the person's scope and everything else derived from them. Deleting a conversation also removes the facts only it produced. [Data ownership](../../operating/data-ownership/#a-persons-facts) has the procedure.

**Export.** The [OMPI export](../kmoot/#kubectl-kmoot-memory-export) writes each fact's real scope: `crew:<namespace>/<crew>` for a crew fact, `moot:<namespace>` for the Moot's and `person:<namespace>/<principalId>` for a person's. The operator's [memory API](../memory-api/#export) exports the crew's scope (`scope=crew`, the default) or the Moot's (`scope=moot`) and never a person's. A person exports their own memory through the Moot's door, which has authenticated them. A conversation export lists no facts: the store names no conversation, so it says memory is exported by scope.

### Dedup and conflict

Writing a fact under the same topic and key as an existing one replaces it when the text differs and only refreshes it when the text is the same. The store applies this, not the runtime. Cross-key semantic duplication and conflict is handled by the LLM itself: it sees the relevant memory through injection and is directed (ADL) not to re-`REMEMBER` known facts and to emit a correcting `REMEMBER` when it finds a contradiction. No extra inference.

### Lifecycle

- **Crew update** keeps memory.
- **Crew delete** promotes the crew's facts to the Moot's scope and forgets the rest of its crew scope (the operator's finalizer; a failure keeps the crew and is retried, so a crew never retires with what only it knew. While the Moot's store is starting or restarting the operator waits and promotes once it is available. When the Moot or its namespace is going, the store Deployment is missing, or its rollout exceeded its progress deadline (for example an image that cannot be pulled), there is nowhere to promote to: the facts are not promoted, the crew's status message and a `MemoryPromotionSkipped` event say so and why, and the crew is deleted).
- **How long a fact is kept** is the store's `factTTL` (and `personFactRetention` for a person's), not the crew's [retention](#retention).

### `spec.memory` fields

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `enabled` | bool | `true` | Turn working memory on/off (recall + persist) |
| `injectLimit` | int32 | `8` | Max facts injected into context per query (small - context budget, not storage) |
| `personScope.enabled` | bool | `false` | Tell the crew's agents to keep facts about the people the crew talks to. The store's `people` switch decides whether it does |
| `maxFacts`, `ttlDays`, `verifyOnAdd`, `personScope.retention` | | | No longer read. The store's settings replace them (`maxFacts`, `factTTL`, `personFactRetention`) and it always replaces a same-key fact. The fields stay in the schema until the Moot declares them |

## Retention

`spec.retention` says how long the crew's data is kept in NATS and when the operator removes what has expired. Kubemoot keeps no one's data by default beyond what a crew needs to answer, so a crew that declares nothing still has a policy: the API server fills the defaults from the Crew schema, which is the one place they are written (`kubectl explain crew.spec.retention`).

| Field | Governs |
|-------|---------|
| `retention.schedule` | When the cleanup runs, in UTC: a five-field cron expression, or `@hourly`, `@daily`, `@weekly`, `@monthly`, `@yearly` |
| `retention.purgeUnused` | Anything with no activity for this long is removed. Applies to conversations. Memory is the Moot store's: its `factTTL` |
| `retention.conversations.window` | Conversations rotate first in, first out: one is kept this long after its last turn, and the oldest go first |
| `retention.memory.purgeUnused` | No longer read: the Moot store expires a fact `factTTL` after it was last used |
| `retention.other.window` | The crew's discussion messages and coordinator logs. Unset leaves them to the age and size limits of their streams; set, it can only shorten what those streams keep |

**Durations** use the form Prometheus uses for its retention: a number and a unit (`s`, `m`, `h`, `d`, `w`, `y`), several combined from the largest unit down with each unit at most once (`36h`, `90d`, `1y6w`), or `never`. The API server refuses anything else: a missing unit, zero, a fraction, a unit written twice or out of order (`1d1y`), spaces, capitals. `never` is accepted for memory and for `purgeUnused`; conversations and other data always age out, with a longest window the shared stores can hold.

**The cleanup** runs in the operator, per crew, on `retention.schedule`. It removes conversations and messages, and only what carries the crew's own key prefix (`<namespace>.<crew>`) from the shared buckets and streams, so a crew's policy never touches another crew's data. Retention is only as fine as the schedule: with a daily schedule, a 12-hour window removes data within a day of its expiry, not at 12 hours. The Crew reports a duration finer than its schedule (see below). A crew whose policy has an invalid value has nothing removed until it is fixed.

Conversation history has no wall-clock expiry in its bucket beyond a backstop as long as the longest window a crew may declare, so the crew's window decides. Scheduler performance history is not a crew's data and follows its ModelServer: it is removed when the server is deleted.

### What the Crew reports

| Where | What |
|-------|------|
| `status.retention.lastRunTime` | When the last cleanup finished |
| `status.retention.removed` | Counts of what it removed: `conversations`, `memory`, `other` |
| `status.retention.error` | Why the last run did not finish; empty when it did. The next scheduled run tries again |
| condition `RetentionValid` | `True` when the policy was read, with reason `FinerThanSchedule` when a duration is finer than the schedule (the message names it); `False` with reason `Invalid` and the field and reason when a value could not be read. A warning event is sent when the reason changes |

## What the Crew reports about its context

Each agent reports what its context costs in its heartbeat (see [Liveness Heartbeat](../agent/#liveness-heartbeat)), and the operator copies it into the Crew status. The meaning of each figure and why tokens come only from the model server is on [Agent Context](../../concepts/agent-context/#what-the-context-costs).

```yaml
status:
  agents:
    - name: coordinator
      context:
        promptChars: 3120
        toolChars: 0
        tools: 0
        models:
          - name: qwen3:32b
            lastPromptTokens: 2410
            avgPromptTokens: 2388
            samples: 12
    - name: k8s
      context:
        promptChars: 3020
        toolChars: 18455
        tools: 12
    - name: indexer        # has not reported: listed by name, no context
  context:
    promptChars: 6140
    toolChars: 18455
    reportingAgents: 2
```

| Where | What |
|-------|------|
| `status.agents[].name` | The agent. Every agent of the crew is listed |
| `status.agents[].context` | What the agent reported. Absent for an agent that has not reported, including one whose heartbeat has expired, so a missing block means unknown, never zero |
| `context.promptChars` | Characters of the system prompt the agent sends, all its PromptModules as rendered |
| `context.toolChars`, `context.tools` | Characters of the tool definitions sent with a call (name, description and JSON schema, serialized), and how many tools that counts. `0` and `0` is an agent that has no tools |
| `context.models[]` | The prompt tokens each model's server counted for this agent: `lastPromptTokens` for the latest call, `avgPromptTokens` the mean over the latest calls (a window of 20) and `samples` how many calls the mean covers. A model whose server returned no usage is absent, and an agent that has called no model, or only servers that return none, has no `models` |
| `status.context.promptChars`, `status.context.toolChars` | The sums over the agents that reported |
| `status.context.reportingAgents` | How many agents the sums cover. The block is absent while no agent has reported |

The operator reads the heartbeats when it reconciles the crew and again every minute while the bus is configured. A figure is as current as the agent's last heartbeat, and an agent that stops loses its block when its heartbeat expires from the bucket (300 seconds).

## Status and conditions

A Crew reports two separate things: whether it is reconciled as declared, and whether a model can run its agents now.

| Condition | `True` | `False` |
|-----------|--------|---------|
| `Ready` | The crew is reconciled as declared: its coordinator `Agent` runs, and its agents, gateways and policies exist as specified. Reason `Reconciled`. | A real failure or an unfinished start: a reconcile step failed (reason `Error`, for example an invalid spec or a failed apply), or the crew has no coordinator or its coordinator is not running yet (reason `Pending`). |
| `CapacityAvailable` | A model in the cluster catalog can run the coordinator (reason `ModelAvailable`). The message names any specialist that has no model. A coordinator that runs on a model lacking a capability it asked for still counts: its `Agent` carries `ModelDegraded`, and the crew keeps its capacity. | No model in the catalog can run the coordinator, or none can run any specialist (reason `NoModelAvailable`): no model is available at all, or none can hold the agent's context window (a required `kubemoot.ai/context-tokens`). The message carries the scheduler's reason, for example `coordinator homelab-coordinator is unschedulable: the cluster's model catalog has no available model for phase=mulling`. `False` with reason `SchedulerUnavailable` while the KubemootConfig's `SchedulerAvailable` condition is `False`: no placement service answers, so no model call is placed whatever the agents' phases say, and this answer replaces the others. `Ready` and the phase are unchanged. `Unknown` (reason `CoordinatorNotRunning`) while the crew has no running coordinator and the scheduler is not known to be missing, so there is nothing to assess. |

The Crew also reports `ArchetypeResolved`, which says which CrewArchetype it runs on:

| Status | Reason | Meaning |
|--------|--------|---------|
| `True` | `ArchetypeNamed` | `spec.archetype` names an installed CrewArchetype the Moot allows. |
| `True` | `ArchetypeDefaulted` | `spec.archetype` is unset and the default applies. The message recommends naming one. |
| `False` | `ArchetypeNotAllowed` | The Moot's `allowedCrewArchetypes` does not list the archetype the crew names; the crew runs on the Moot's default. |
| `False` | `ArchetypeNotFound` | The archetype the crew resolves to is not installed. |

The Crew reports `SchedulingPolicyResolved`, which says which scheduling policy places its model calls:

| Status | Reason | Meaning |
|--------|--------|---------|
| `True` | `NamedPolicy` | `spec.schedulingPolicyRef` names a policy in the crew's namespace. |
| `True` | `ArchetypeDefault` | The crew names none and its CrewArchetype carries a `scheduling` block, which applies. |
| `True` | `InstallDefault` | The crew names none and its archetype carries none: no per-phase rules, and the realm's placement policy. |
| `False` | `PolicyNotFound` | The name matches no policy in the namespace; the archetype default or the install default applies, and the message says which. |

`status.archetype` is the name of the CrewArchetype that applies (the one the crew names, or the Moot's default when it names none or names one the Moot does not allow). It is empty when that archetype is not installed, and on an operator that does not report it. `kubectl get crews -o wide` shows it as `Archetype`.

`status.phase` is what `kubectl get crews` shows next to `Capacity`:

| Phase | Meaning |
|-------|---------|
| `Pending` | The coordinator is missing, in `Error`, or not running yet. `Ready` is `False`. |
| `Ready` | Reconciled, and a model can run the crew's agents. |
| `WaitingForCapacity` | Reconciled, but no model in the catalog can run the coordinator or any specialist now, so the crew cannot answer. `Ready` stays `True` and `CapacityAvailable` is `False`. |
| `Error` | A reconcile step failed. `Ready` is `False`. |

`status.ready` mirrors the `Ready` condition, so it is `true` in `WaitingForCapacity`. To ask whether a crew can answer now, read the phase or `CapacityAvailable`, not `status.ready` alone. `status.observedGeneration` is the Crew generation the status describes.

**Why capacity is not part of `Ready`.** Models are picked from the cluster catalog, and capacity comes and goes: leased accelerators stop, an accelerator node goes down, the accelerators are lent to another workload. A crew declared correctly is still declared correctly while that happens, as a Deployment's spec is applied while its pods are Pending. Helm's wait and Flux's health checks judge a custom resource with kstatus, which reads `metadata.generation` against `status.observedGeneration` and the `Reconciling`, `Stalled` and `Ready` conditions, and never `status.phase`. A `Ready` condition of `False` is `InProgress` to kstatus and a `True` one is `Current`, so a GitOps upgrade of a crew succeeds while accelerators are away, and the crew answers once a model returns: the operator keeps retrying, and no one re-applies anything. An `Agent` that no model can run carries no `Ready` condition (its `phase` is `Unschedulable`), so kstatus reads it as current and a wait on it does not block either.

Genuine failures still hold a wait: a reconcile error or an invalid spec leaves the crew not `Ready`, and an image that cannot be pulled keeps the agent's Deployment unavailable, which the wait on that Deployment catches. The crew's `Ready` does not read pod readiness.

## Namespace lifecycle

Deleting a Crew never deletes its namespace, and a Crew cannot ask for it: the annotation
`kubemoot.ai/manage-namespace` and the label `kubemoot.ai/managed-namespace` mean nothing.
A namespace's lifecycle belongs to its [Moot](../moot/#the-namespace): the operator deletes a
namespace only when its Moot is deleted, and only one the Moot created or was explicitly told to
adopt. The operator never deletes `kube-system`, `default`, `kube-public`, `kube-node-lease`,
or its own namespace.

## What deleting a Crew removes

Deleting a Crew deletes every Agent in its namespace that carries the label
`kubemoot.ai/crew: <crew name>`, and Kubernetes then removes each Agent's Deployment, Service,
and pods. The operator does this two ways: it adds the Crew as an owner of each member Agent,
so garbage collection cascades, and the Crew finalizer deletes any member Agents still
present, which covers Agents created before the owner reference existed. Agents of another
Crew and Agents without the label are left alone. The finalizer also removes the Crew's
cluster RBAC and working memory.

The finalizer also closes the Crew's discussions by purging every message under
`kubemoot.discuss.<namespace>.<crew>.>` from the `KUBEMOOT_DISCUSS` stream and deleting the
liveness heartbeats of its Agents from `kubemoot_agent_state`. The subjects are namespace
scoped, so a Crew of the same name in another namespace keeps its threads. If NATS is
unreachable the finalizer stays, the Crew shows a `DiscussionPurgeFailed` warning event, and
the operator retries until the purge succeeds. This includes Agents a Helm release manages: they return on
the next Helm upgrade.

## Storage

Working memory lives in the Moot store (see [Where memory lives](#where-memory-lives)); the agent runtime calls its API with an explicit scope, native-safe via `readTree`, and degrades to a no-op when the store is not configured or cannot be reached. Existing memory in the earlier `kubemoot_crew_memory_<crew>` KV buckets is not migrated.

## Related

- [Agent CRD](../reference/agent.md) - the workers a crew groups
- [Agentic Consensus](../architecture/agentic-consensus.md) - how the crew discusses
