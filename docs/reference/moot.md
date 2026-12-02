---
title: "Moot CRD"
weight: 13
description: "The Moot resource: one per namespace, named moot, with the door, memory, store, bus, archetype and crews sections, and the status and conditions it reports. A v1alpha1 API."
---

## Overview

A `Moot` is the durable layer of a namespace: the front door, memory, the archetype and the store that crews work inside. The concept is in [The Moot](../../concepts/moot/). This page lists the fields.

> **Maturity.** `Moot` is `kubemoot.ai/v1alpha1`: expect the fields to change. The sections below are declared and validated, and nothing acts on them yet. Crews still take their access rules, memory and retention from their own spec.

A `Moot` is namespaced and its name must be `moot`. A namespace holds at most one, because the API server refuses any other name. The installer creates it; a crew chart never renders it and the operator never creates it. A namespace with no Moot runs on built-in defaults.

```yaml
apiVersion: kubemoot.ai/v1alpha1
kind: Moot
metadata:
  name: moot
  namespace: my-team
spec:
  store:
    retainOnDelete: true
```

`kubectl get moot` lists the Moot in the current namespace with its store backend and `Ready` status.

## Spec

Every section is optional. Absent means the built-in defaults.

| Field | Type | Meaning |
|-------|------|---------|
| `door.access` | `DiscussionAccess` | Who may call the namespace's gateway. The same shape as a crew's `spec.discussion.access`, with the same validation, so moving the rule from the crew reshapes nothing |
| `memory.scopes` | list of `moot`, `crew` | The scopes of memory kept at the namespace. Unset keeps both |
| `memory.personScope` | object | The opt-in for facts about people: `enabled` (default `false`) and `retention` (default `30d`, finite). The same shape as a crew's `spec.memory.personScope` |
| `memory.retention` | object | How long the namespace's data is kept. The same shape as a crew's `spec.retention` |
| `store.backend` | `nats` | Where durable state lives. Default `nats`, the try-out store: short history and recall by shared words |
| `store.retainOnDelete` | bool | Keep the stored data when the Moot is deleted. Default `true` |
| `bus.storageCap` | quantity | The JetStream storage the namespace's NATS account may use |
| `bus.accountPolicy` | object | Reserved. No fields yet |
| `archetype.name` | string | The `MootArchetype` crews use unless they name their own |
| `crews` | object | Reserved for policy over the namespace's crews. No fields yet |

The `store` section is always present: a Moot with an empty spec has `store.backend: nats` and `store.retainOnDelete: true`.

## Status

| Field | Meaning |
|-------|---------|
| `observedGeneration` | The Moot generation the status describes |
| `crews` | The crews in the namespace: `name` and `lifetime`. A crew declared by an installer is `standing`, kept until someone deletes it |
| `conditions` | `Ready`, and one for each section: `Authentication`, `Store`, `Bus` |

Each condition is `Unknown` with the reason `NotYetWired` until the Moot acts on that section.

## Deleting

Nothing blocks deleting a Moot. The operator holds a finalizer, `kubemoot.ai/moot-finalizer`, so it can clean up first, and while the operator runs the finalizer waits for nothing, so a namespace with a Moot in it deletes normally. If the operator is not running, the Moot stays until it is. With `store.retainOnDelete` true, data in the store is kept.
