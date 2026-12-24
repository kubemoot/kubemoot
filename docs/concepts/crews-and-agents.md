---
title: "Crews & Agents"
weight: 20
description: "Crews, coordinators, Toolers, Analysts, and how they compose."
---

A **crew** is a team of agents that deliberate together; an **agent** is one
participant in that team. Both are Kubernetes resources you declare and version like
any other workload.

## Crew

A `Crew` groups a set of `Agent`s - joined by the `kubemoot.ai/crew` label - into one
collaborating team, and configures crew-wide concerns: the discussion gateway (the
HTTP entry point external clients talk to) and the crew's **working memory**. Agents
are the workers; the crew is the team-level context they share.

The crew is also where the **domain** lives. Kubemoot is the orchestration substrate
and carries no domain knowledge of its own - an infrastructure crew, a Kafka crew, and
an oncology-research crew all run on the same machinery and differ only in the agents,
tools, and knowledge they declare. Because the domain belongs to the crew, a crew is
designed to be **portable** across clusters: nothing cluster-specific is baked into
agent prompts. What a crew learns about a particular cluster is discovered at runtime
and kept in working memory.

See the [Crew CRD reference](../../reference/crew/) for spec fields and the
working-memory policy.

### How a crew is grouped

Every resource that belongs to a crew (`Agent`, `MCPServer`,
`MCPGateway`, `RAGSource`, `PromptModule`, `Skill`) carries the label `kubemoot.ai/crew: <crew-name>`.
A label is the Kubernetes-native grouping primitive: queryable with selectors, additive
(an unlabeled resource keeps working), and already the mechanism an `MCPGateway` uses to
find its tool servers (`mcpServerSelector` matching `kubemoot.ai/crew`). The dashboard
builds its crew filter from the distinct label values. A `CrewSchedulingPolicy` is the other way round: the crew names its policy in `spec.schedulingPolicyRef` and the policy names no crew, so one policy can serve many crews (a crew that names none uses its archetype's default).

Shared infrastructure, such as a Kubernetes tool server, the vector store, or a model
server, stays unlabeled and serves every crew, with no duplication per crew. Giving each
crew its own namespace would force that duplication and cross-namespace plumbing for the
vector store and model servers.

Namespaces still separate crews that need separate names: message subjects and keys
carry the namespace before the crew name
(`kubemoot.discuss.<namespace>.<crew>.<channel>.<threadId>`), so two crews in different
namespaces never see each other's discussions. A namespace separates names; it is not a
security boundary today (see
[SECURITY.md](https://github.com/kubemoot/kubemoot/blob/main/SECURITY.md)).

## Agent

An `Agent` declares one participant as a thin, **capability-only** resource. The spec
carries no model name, no server, and no accelerator hint - an agent declares *what it can
do* (`spec.capabilities`, e.g. `tool-calling`, `reasoning`, `kubernetes`) and the
scheduler matches it to a concrete `(model, server, endpoint)` at decision time. An
agent composes five things:

- **Models** - resolved by the scheduler from the agent's capabilities, never named
  in the spec. See [Models & Scheduling](../models-and-scheduling/).
- **Knowledge** - RAG retrieval via `spec.ragSources`.
- **Tools** - MCP tool execution through the gateway, filtered by
  `spec.enabledTools` / `spec.disabledTools`. See [MCP Tools](../mcp-tools/).
- **Skills** - procedures the coordinator selects per discussion and loads just in
  time from `Skill` CRs. See the [Skill CRD reference](../../reference/skill/).
- **Prompts** - behavior composed from `PromptModule` CRs (written in
  [ADL](../agent-definition-language/)) referenced by `spec.promptRefs`. Prompt
  text always lives in PromptModules, never inline.

See the [Agent CRD reference](../../reference/agent/) for the full spec, and
[Agent Context](../agent-context/) for everything that reaches an agent's model
context: instructions, the discussion thread, tools, workspace, memory, and knowledge.

## Agent roles

Within a crew an agent plays a **role** (`spec.discussRole`):

- A **coordinator** receives the question, convenes the Toolers whose expertise
  fits it, and synthesizes the answer once the discussion settles. A crew has one
  coordinator.
- A **Tooler** (`discussRole: tooler`) acts in the EVALUATING phase with thinking
  OFF. It calls its domain MCP tools, surfaces live data, and contributes a finding
  carrying a consensus signal (`agree`, `concern`, `stand_aside`, `block`,
  `failure`). An agent with no `discussRole` set defaults to `generic` and
  participates as a general contributor without the Tooler contract (state what the calls found, then the stored results).
- An **Analyst** (`discussRole: analyst`) acts in the REVIEW phase with thinking ON.
  It carries RAG sources and reasons over the data Toolers gathered, weighing the
  evidence before synthesis. An Analyst can
  hold read-only tools to check a finding at its source; it does not gather the evidence. See the
  [agent patterns](https://kubemoot.org/docs/agent-patterns/) for worked examples.
- A **researcher** contributes to synthesis but is excluded from settle triggers and
  gap detection. Used for non-settle-gating augmentation such as internet search,
  where you want context without requiring a definitive answer.

A Tooler that reads through a read-only shell instead of one tool per question is a
[terminal agent](../terminal-agent/).

## How they compose

A question enters through the crew's discussion gateway, the coordinator selects a
subcommittee of relevant Toolers from the crew's resumes (and may add members while the thread runs, see
[How the subcommittee is chosen, and how it grows](../consensus-model/#how-the-subcommittee-is-chosen-and-how-it-grows)), each Tooler calls its domain tools and deliberates
over the message bus, Analysts self-select in the REVIEW phase to reason over the
Toolers' findings, and the coordinator composes the result. The crew is the unit you
deploy and operate; the agents are how it thinks. The deliberation itself, signals,
phases, and how a crew settles, is covered in [The Moot](../consensus-model/) and
[Signals & Protocol](../signals-and-protocol/).

## Building and designing a crew

For the mechanics of declaring the Kubernetes resources see
[Build a Crew](../../user-guides/build-a-crew/). For the design decisions inside
those resources, which Toolers and Analysts to include, how to write resumes the
coordinator reasons over, and how to ground the coordinator so it routes well and
writes helpful advisory briefs, see [Compose a Crew](../../user-guides/compose-a-crew/).

## The realm a crew draws on

A crew holds who sits at the table and how it behaves. The models, tools, and knowledge it
draws on are the realm, a separate layer that a platform team curates. See
[The realm and the crew](../the-realm-and-the-crew/).
