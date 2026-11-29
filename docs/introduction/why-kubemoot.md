---
title: "Why Kubemoot"
weight: 10
description: "Where Kubemoot fits, the problems it solves, and how it differs from other approaches."
---

Kubemoot runs agentic AI as a **committee of small, specialized models that
deliberate to consensus** - on your own Kubernetes cluster, declared as Kubernetes
resources, and measured by executable fitness functions. This page is about *where
that fits*, *what it solves*, and *how it differs*.

## Where it started, and where it can go

Kubemoot began as a small agent system to help with observability, security, and
administration on one homelab cluster, and grew into a general way to run crews of
agents on Kubernetes. Today it works well on local clusters with a couple of accelerators
or more, running open models you serve yourself.

The core does not change as it grows: agents around a table, each bringing its own
expertise and tools, deliberating until the crew settles on an answer. What can
change is who sits at the table and what powers them. The [Roadmap](../roadmap/)
describes directions such as rented cloud accelerators for capacity a cluster does not own,
and hosted frontier models joining local agents as voices in the same discussion.
Those are directions, not features; this page describes what Kubemoot is today.

## Who it's for

- **Platform and infrastructure teams** who want agentic AI to live where the rest
  of their workloads do - Kubernetes - with the same reconciliation, scheduling,
  RBAC, and observability they already operate.
- **Teams running on their own accelerators** (commodity or local), who would rather compose
  capability from many small open models than depend on a single hosted frontier
  model.
- **People who need answers they can trust and re-check** - where a crew's quality
  is something you measure over time, not assume.

If you want a hosted chatbot or a one-line SaaS call, Kubemoot is not the shortest
path. It earns its keep when the agents, their prompts, and their evaluation need to
be **operable infrastructure**.

## The problems it solves

1. **The orchestration gap.** Agent frameworks are excellent for prototyping but leave
   deployment, scaling, and operations to you. Kubemoot makes crews, agents, prompts,
   and models **first-class Kubernetes resources** - reconciled by an operator, with
   accelerator-aware scheduling, an MCP tool gateway, and live observability. See
   [The Orchestration Gap](../orchestration-gap/).
2. **Frontier-model dependency.** Instead of routing everything through one large
   hosted model, Kubemoot composes capability **horizontally** from many small models
   scheduled just-in-time across the accelerators you have - portable across clusters, no
   single-vendor dependency.
3. **Opaque quality.** Crew behavior is measured by **fitness functions** -
   reference-grounded, fabrication-aware scenarios - so you can track whether a change
   helped or hurt rather than eyeballing transcripts.
4. **Brittle single-model answers.** A lone model is confidently wrong in one voice.
   A Kubemoot crew **deliberates**: Toolers and Analysts raise `concern` or `block`,
   abstain with `stand_aside`, and a coordinator synthesizes. Failure is first-class
   signal, not silence.
5. **Hardware that changes.** A crew declares what its agents need and never which
   accelerators exist, so the same crew runs on one machine or a large cluster while
   accelerators come and go. See
   [Crews do not know the accelerator topology](../../concepts/models-and-scheduling/#crews-do-not-know-the-accelerator-topology).

## What differentiates it

- **vs. a single model or RAG chatbot** - Kubemoot is a *deliberating assembly*, not
  one model. Consensus signals make disagreement and abstention explicit; the answer
  is settled by the crew, not asserted by one voice.
- **vs. code-based agent frameworks** - agents, prompts (ADL), and models are
  **declarative Kubernetes objects** authored with `kubectl apply` and versioned with
  `git diff`, not code that must be recompiled and redeployed. Operations -
  scheduling, tool discovery, cleanup - are built into the operator.
- **vs. other Kubernetes-native agent projects such as kagent** - these also declare
  agents as Kubernetes resources. What Kubemoot adds today is a deliberation protocol
  between agents (consensus signals and a coordinator that synthesizes the answer),
  accelerator-aware scheduling that picks a model server per inference call, and executable
  fitness functions that score a crew over time. See
  [Related Projects](../related-projects/) for a fuller comparison.
- **vs. model-serving layers such as KServe, llm-d, and vLLM** - those serve models;
  Kubemoot sits above them: it schedules each inference call onto a model server it can
  read state from. It drives vLLM, the default engine, and Ollama, the engine of the quickstart; reading engine
  state from other servers is on the [Roadmap](../roadmap/). See [Related Projects](../related-projects/).
- **vs. hosted agent platforms** - it runs on **your** infrastructure and accelerators, stays
  portable across clusters, and keeps your data and models in your control.
- **vs. agent harnesses such as Claude Code** - not a competitor but a table they can
  use. A harness can ask a whole crew a question as one of its tools through the
  [crew liaison](../../integrations/crew-liaison/), and a crew is itself a harness made
  of harnesses; see [The Table and the Harnesses](../../concepts/the-table-and-the-harnesses/).

## What it builds, what it convenes

Kubemoot builds the parts nobody else does, and stands on open-source projects for the
rest, each behind a swappable seam.

**What Kubemoot builds**

1. **The moot.** Crews deliberate to one answer with agree, concern, block, and
   stand-aside signals; failure counts as a signal; a declared archetype sets how a crew
   decides.
2. **Governance as code.** ADL rules are Kubernetes resources applied to every agent.
3. **Scheduling across accelerators.** Each model call is placed on the accelerators the
   cluster offers, across all crews.
4. **Evidence.** Fitness suites with a judge, and every run records its realm so runs say
   whether they are comparable.

**What Kubemoot stands on** (each behind a swappable seam)

- Tools through MCP.
- The message bus on NATS.
- Model servers: vLLM by default, and Ollama, through the Model Server Protocol.
- Isolation: Kubernetes RBAC and network policies, with code run in a sandboxed pod.
- Other harnesses at the table: goose already holds a seat.
- Crew memory exported in the Open Memory Protocol (OMPI) format.

Other projects run an agent, serve a model, or sandbox code on Kubernetes. Kubemoot
convenes them into a crew that decides together. [Related Projects](../related-projects/)
says which of them Kubemoot builds on or can convene beside.

## When a crew is the wrong tool

A crew spends several times the tokens of one agent. Use one when a question benefits
from several specialists' views; for a single step-by-step task, one agent is the better
tool.

## What it is not

Kubemoot is a young, independent open-source project. It assumes Kubernetes and at
least one accelerator-backed model server, and it is built for multi-step, judgment-bearing
questions - not for trivial single-shot calls where a deliberating committee is
overkill.

Its goals and features are not fixed. As people run crews on their own clusters and
report what works and what gets in the way, Kubemoot will refine what it sets out to do
and how it does it. Share yours in
[Discussions](https://github.com/orgs/kubemoot/discussions) or open an issue; the
[Roadmap](../roadmap/) shows the directions under consideration today.

Next: the [Overview](../kubemoot-brief/) for what's in the box, or the
[Quickstart](../quickstart/) to run a crew.
