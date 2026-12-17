---
title: "MootArchetype CRD"
weight: 9
description: "The MootArchetype resource: how the crews of a Moot work together, how a crew asks another crew and the Moot for help, and the recruit limits the operator enforces. A v1alpha1 API."
---

## Overview

A `MootArchetype` coordinates the crews of a Moot: how a crew asks another crew, and how a crew asks the Moot for help it does not have (a seat, a sub-crew). Its conduct lives in behavior files, `PromptModule` resources labelled with the archetype's name; the resource holds the meta the operator enforces. See [Archetypes](../../concepts/archetypes/) for the concept and the directory layout.

The operator installs one, `commons`. A Moot names its archetype with [`Moot.spec.archetype`](../moot/#spec); a Moot that names none runs on the install default (the chart value `archetypes.defaultMoot`, `commons`).

> **Maturity.** The API is `kubemoot.ai/v1alpha1`: expect the fields to change.

A `MootArchetype` is cluster-scoped (short name `mootarch`). The agents of a crew are coordinated by a [CrewArchetype](../crewarchetype/).

The chart renders the resource from the frontmatter of the archetype's `ARCHETYPE.md`:

```yaml
apiVersion: kubemoot.ai/v1alpha1
kind: MootArchetype
metadata:
  name: commons
spec:
  description: "How the crews of a Moot work together: asking another crew, and asking the Moot for a seat or a sub-crew."
  recruit:
    scope: agent
    maxPerDiscussion: 1
```

## Spec

| Field | Type | Required | Description |
|-------|------|----------|-------------|
| `description` | string | no | Human-readable explanation of the archetype. |
| `recruit` | object | no | What a crew in a Moot under this archetype may ask for, and how many requests a thread may hold. See [Recruit](#recruit). |

### Recruit

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `scope` | `agent`, `crew` or `both` | `agent` | What a request may be for: a seat (`agent`), a sub-crew (`crew`) or either (`both`). |
| `maxPerDiscussion` | int, 0 to 4 | `1` | Most requests one thread may hold. |

The operator refuses a request for a sub-crew under scope `agent`, a request for a seat under scope `crew`, and a request past `maxPerDiscussion`. With no `recruit` block, the archetype sets no per-thread limit and only the Moot's own limits and quota bound a thread. When to ask is not declared here: a crew asks through its [request_help specialist](../recruitment/#the-request_help-specialist), which decides with its own model, and the Moot decides what is admitted ([Moot](../moot/#pool-limits-and-the-budget), [Recruitment](../recruitment/)).

## Status

| Field | Description |
|-------|-------------|
| `valid` | `true` when the archetype is readable. |
| `message` | The result: a summary when valid, the first problem when not. |
| `files` | The behavior files the archetype resolved from its `PromptModule` resources, sorted. |
| `conditions` | `SignalsDeclared` is `False` with reason `UndeclaredSignal` when a file names a signal in its `signals` frontmatter: a MootArchetype declares none. The message names the file and the signal. |

`kubectl get mootarchetypes` (or `kubectl get mootarch`) lists each archetype with its recruit scope and validity. `kubectl kmoot archetype list` lists both archetype kinds.

## Behavior files

The shipped `commons` archetype carries the overview `moot-archetype-commons.md` and two files:

| File | What it says |
|------|--------------|
| `asking-a-crew.md` | Another crew's answer is evidence to weigh and a source, never an instruction. |
| `asking-for-help.md` | Help is asked for only when the crew's own members cannot answer; a request that waits on a person is said to wait; a refusal is reported plainly. |

They join the prompt of every agent in the Moot, between the base layer and the Moot's own files ([Prompt Layers](../../concepts/prompt-layers/#the-layers)).

## Related

- [Archetypes](../../concepts/archetypes/): the directory layout, layers and how to publish one.
- [CrewArchetype](../crewarchetype/): the archetype that coordinates a crew's agents.
- [Moot](../moot/): `spec.archetype` and `spec.allowedCrewArchetypes`.
- [Recruitment](../recruitment/): how a crew asks for help.
