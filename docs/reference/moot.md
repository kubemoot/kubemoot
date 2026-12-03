---
title: "Moot CRD"
weight: 13
description: "The Moot resource: one per namespace, named moot, with the door, memory, store, bus, archetype and crews sections, and the status and conditions it reports. A v1alpha1 API."
---

## Overview

A `Moot` is the durable layer of a namespace: the front door, memory, the archetype and the store that crews work inside. The concept is in [The Moot](../../concepts/moot/). This page lists the fields.

> **Maturity.** `Moot` is `kubemoot.ai/v1alpha1`: expect the fields to change. The sections below are declared and validated, and nothing acts on them yet. Crews still take their access rules, memory and retention from their own spec.

A `Moot` is namespaced and its name must be `moot`. A namespace holds at most one, because the API server refuses any other name. Every crew has a Moot. An installer may declare it; a crew chart never renders it. When a crew appears in a namespace with no Moot, the operator creates it with secure defaults (identity required, `allowAnonymous: false`, `memory.personScope.enabled: false`) and the label `kubemoot.ai/made-by: operator`. A Moot that exists is never changed or replaced by the operator.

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

## The door

A Moot runs one discussion gateway, the door, in its namespace. It serves every crew there: a client asks `POST /api/v1/discussions/<crew>` and names the crew, and `GET /api/v1/crews` lists the crews the caller may ask, each with its description and readiness. The door is the Deployment, Service and ServiceAccount named `moot-door`, and `status.doorAddress` is its in-cluster address. A conversation belongs to the Moot and its owner, not to a crew: one person's conversation may continue with another crew, is hers through both, and is never visible to anyone else. `GET /api/v1/conversations` lists a caller's conversations with every crew of the namespace, each with the crews that answered it.

Who may ask is the Moot's rule alone. A crew can only narrow it with `spec.discussion.restrictTo` (see the [Crew reference](../crew/#narrowing-who-may-ask-a-crew)): the door admits a person when the Moot's rule admits them and the crew's rule does too.

A crew runs no gateway of its own. Its `Moot` condition is `True` with the reason `InMoot`; when the operator made the Moot, the message says so. A crew with `spec.discussion.enabled: false` reports `DiscussionDisabled` and is not served.

The Moot reports `Authentication` (who the door accepts), `ConnectedAccounts` and `CallerCredentials` (when its tools take a person's token), and `GatewayTLSReady`.

## Spec

Every section is optional. Absent means the secure defaults.

| Field | Type | Meaning |
|-------|------|---------|
| `door.access` | `DiscussionAccess` | Who may call the namespace's door, and how callers sign in. Identity is required by default; `allowAnonymous: true` accepts a caller with no token. See [Who is asking](../../concepts/who-is-asking/) |
| `door.identity` | object | `exposeToAgents` (default `false`) puts the caller in each agent's turn context |
| `door.connectedAccounts` | list | The outside services whose accounts a person connects so the namespace's tools act as them. Each name is unique in the Moot; see [Connected accounts](../connected-accounts/) |
| `door.network` | object | `allowedIngress`: namespace selectors whose pods may reach the door when the operator generates network policies |
| `door.resources` | object | Resource requirements of the door's pod |
| `memory.scopes` | list of `moot`, `crew` | The scopes of memory kept at the namespace. Unset keeps both |
| `memory.personScope` | object | The opt-in for facts about people: `enabled` (default `false`). It turns on the Moot's store's `people` switch: person memory, and conversations kept beyond 24 hours. The same shape as a crew's `spec.memory.personScope` |
| `memory.retention` | object | How long the namespace's data is kept. The same shape as a crew's `spec.retention` |
| `store.backend` | `nats` | Where durable state lives. Default `nats`, the try-out store: short history and recall by shared words. It is the only backend the operator deploys |
| `store.retainOnDelete` | bool | Keep the stored data when the Moot is deleted. Default `true` |
| `bus.storageCap` | quantity | The JetStream storage the namespace's NATS account may use, counting what each stream and bucket may grow to, used or not. Default: the install's `nats.bus.defaultStorageCap` (4GiB) |
| `bus.accountPolicy` | object | Reserved. No fields yet |
| `archetype.name` | string | The `MootArchetype` crews use unless they name their own |
| `crews` | object | Reserved for policy over the namespace's crews. No fields yet |

The `store` section is always present: a Moot with an empty spec has `store.backend: nats` and `store.retainOnDelete: true`.

## Status

| Field | Meaning |
|-------|---------|
| `observedGeneration` | The Moot generation the status describes |
| `crews` | The crews in the namespace: `name` and `lifetime`. A crew declared by an installer is `standing`, kept until someone deletes it |
| `bus` | The namespace's NATS account: `account` (its public key, the name the server knows it by), `storageCap` and `storageReserved` (what the namespace's crews may grow to, which the cap counts). Present while the account is ready |
| `conditions` | `Ready`, and one for each section: `Authentication`, `Store`, `Bus` |

The `Bus` condition is `True` with the reason `Isolated` while the namespace has its own NATS account and its crews' streams and buckets exist. It is `False` with the cause when the account cannot be made: `TrustMissing` (the `kubemoot-nats-trust` Secret does not exist; see [the bus](../../operating/bus-accounts/)) or `AccountFailed` (for example, the cap does not hold the crews, or the NATS server has no room for it). A namespace's account exists as soon as it holds a crew, with or without a Moot; the Moot sets its cap and reports it. The `Store` condition is `True` with the reason `Ready` while the Moot's store has a ready replica, and `False` with `Starting`, `WaitingForBus` (its NATS credential is not minted yet), `BackendNotDeployed` or `ServiceAccountShared` (two crews name the same agent ServiceAccount, so only the first has memory; give each crew's agents their own) otherwise. The other conditions are `Unknown` with the reason `NotYetWired` until the Moot acts on that section.

## Deleting

A Moot cannot be deleted while its namespace has crews. The operator holds a finalizer, `kubemoot.ai/moot-finalizer`: it holds the deletion, with the `Ready` condition `False` and the reason `DeletionHeld`, until the last crew has gone, and then takes the door and the store down. A namespace being deleted converges, since its crews go with it. If the operator is not running, the Moot stays until it is. With `store.retainOnDelete` true (the default), the data in the store and the key that pseudonymizes people are kept; with it `false` they are deleted with the Moot.
