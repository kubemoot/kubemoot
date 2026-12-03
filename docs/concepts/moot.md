---
title: "The Moot"
weight: 8
description: "What a Moot is, how it differs from a namespace, a crew and a discussion, who creates it, and what it holds."
---

A **Moot** is the durable layer of a namespace. It is a Kubernetes resource, `kind: Moot`, and a namespace holds exactly one while it holds a crew. Where a crew is a team of agents that answers questions, the Moot is what stays when crews come and go: the front door and who may ask through it, what the namespace remembers, the archetype crews organize their deliberation by, and where durable state is stored.

## Namespace, Moot, crew, discussion

| Term | What it is | Lifetime |
|------|------------|----------|
| Namespace | The Kubernetes namespace. The boundary: RBAC, network policy, quotas, the NATS account | The project's |
| Moot | Kubemoot's resource inside the namespace, one per namespace. The door, memory, archetype and store | Declared by the installer, or made by the operator when the first crew appears. It cannot be deleted while the namespace has crews |
| Crew | A team of agents with a coordinator, declared by an installer. Several crews share a namespace and its Moot | Kept until someone deletes it |
| Discussion | The multi-agent deliberation one question starts, run by one crew | One question |

Crews of one namespace share its Moot, so they share one audience, one memory and one trust domain. A different audience is a different namespace with its own Moot. See [Conversations, Turns and Threads](../conversations-turns-and-threads/) for the layers from a conversation down to a thread.

## Who creates it

Every crew has a Moot. A crew manifest never names its Moot, as a Kubernetes manifest need not name its namespace, so one crew definition can run in different Moots: the crew lands in the Moot of the namespace it is created in.

**An installer may declare the Moot**, with Helm, GitOps or `kubectl apply`. A crew chart never renders one, so two crew charts can share a namespace without fighting over it.

**Otherwise the operator makes it.** When a crew appears in a namespace with no Moot, the operator creates the namespace's `moot` with secure defaults, like Kubernetes' `default` namespace: identity required, no anonymous callers, nothing kept about people, its own NATS account and its own store. It carries the label `kubemoot.ai/made-by: operator`, and the crew's `Moot` condition says so. The operator only fills the gap: it never changes or replaces a Moot that exists, declared or made. To set the rules yourself, declare a Moot named `moot`: apply it before the first crew, or over the one the operator made.

The Moot is always named `moot`. The API server refuses any other name, which is how it enforces one per namespace without a webhook.

```yaml
apiVersion: kubemoot.ai/v1alpha1
kind: Moot
metadata:
  name: moot
  namespace: my-team
spec: {}
```

## What it holds today

A Moot runs the namespace's door and its store. Its status lists the crews in the namespace, each as standing, and carries one condition for the Moot and one for each section of its spec: `Ready`, `Authentication`, `Store` and `Bus`. The door and the store are described below; a section the Moot does not act on yet is `Unknown` with the reason `NotYetWired`.

**The store.** The operator runs one [Moot store](../../reference/moot-store/) per Moot, in the Moot's namespace: a Deployment and Service, a ServiceAccount that may only check callers' tokens, the list of who may call it, the key that pseudonymizes people (made once, never rotated by the operator), and its credential in the namespace's NATS account. Its callers are the Moot's own door, the operator and the agents of each crew in the namespace, and the list follows the crews as they come and go. The `Store` condition is `True` when the store is ready. An installer sets what every store shares (image, resources, retention, limits) in the operator chart, and a Moot's own choice, whether it keeps data about people, is `spec.memory.personScope.enabled`.

Its spec has the sections below. They are declared, validated and documented, and crews do not read them yet: a crew still takes its access rules, memory and retention from its own spec.

| Section | Holds |
|---------|-------|
| `door` | Who may ask: the sign-in and asker rules, in the form a crew declares them today |
| `memory` | Which scopes the namespace remembers, the opt-in for facts about people, and retention |
| `store` | Where durable state lives, and whether it outlives the Moot |
| `bus` | The namespace's NATS account: storage cap and account policy |
| `archetype` | The consensus archetype crews use unless they name their own |
| `crews` | Policy over the crews that form in the namespace |

As each section is wired, the setting moves from the crew to the Moot and the crew keeps only what narrows it.

## Deleting a Moot

A Moot cannot be deleted while it serves crews, as the `default` namespace cannot be deleted while it serves workloads. A finalizer, `kubemoot.ai/moot-finalizer`, holds the deletion until the namespace has no crew: the door and the store keep serving, and a crew that retires still moves what it learned to the Moot's memory through the store. When the last crew has gone the operator takes the door and the store down. Deleting the namespace finishes: its crews go with it, and the Moot goes after them. If the operator is not running, the Moot stays until it is. The store keeps its data by default (`spec.store.retainOnDelete: true`), so deleting a Moot by mistake, or through a GitOps prune, does not erase what the namespace learned. Set it to `false` to delete the data with the Moot.

Kubemoot keeps no data about people by default. Keeping any is the installer's opt-in, and the store's retention applies.

See the [Moot reference](../../reference/moot/) for every field.
