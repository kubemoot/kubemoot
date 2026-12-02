---
title: "The Moot"
weight: 8
description: "What a Moot is, how it differs from a namespace, a crew and a discussion, who creates it, and what it holds."
---

A **Moot** is the durable layer of a namespace. It is a Kubernetes resource, `kind: Moot`, and a namespace holds at most one. Where a crew is a team of agents that answers questions, the Moot is what stays when crews come and go: the front door and who may ask through it, what the namespace remembers, the archetype crews organize their deliberation by, and where durable state is stored.

## Namespace, Moot, crew, discussion

| Term | What it is | Lifetime |
|------|------------|----------|
| Namespace | The Kubernetes namespace. The boundary: RBAC, network policy, quotas, the NATS account | The project's |
| Moot | Kubemoot's resource inside the namespace, at most one. The door, memory, archetype and store | Created by the installer, kept until the installer deletes it |
| Crew | A team of agents with a coordinator, declared by an installer. Several crews share a namespace and its Moot | Kept until someone deletes it |
| Discussion | The multi-agent deliberation one question starts, run by one crew | One question |

Crews of one namespace share its Moot, so they share one audience, one memory and one trust domain. A different audience is a different namespace with its own Moot. See [Conversations, Turns and Threads](../conversations-turns-and-threads/) for the layers from a conversation down to a thread.

## Who creates it

The installer does, once per namespace, with Helm, GitOps or `kubectl apply`. A crew chart never renders a Moot, so two crew charts can share a namespace without fighting over it. The operator never creates one either: a Moot written by a controller would collide with the installer's own copy and silently replace its settings.

A namespace with no Moot is complete as it is. Its crews run on built-in defaults, exactly as crews run in any namespace. Create a Moot when you want to set the namespace's door, memory or store in one place.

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

A Moot reports its state and sets nothing yet. Its status lists the crews in the namespace, each as standing, and carries one condition for the Moot and one for each section of its spec: `Ready`, `Authentication`, `Store` and `Bus`. Each is `Unknown` with the reason `NotYetWired` until the Moot acts on that section.

Its spec reserves the sections below. They are declared, validated and documented, and crews do not read them yet: a crew still takes its access rules, memory and retention from its own spec.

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

Nothing blocks deleting a Moot. A finalizer lets the operator clean up first, and while the operator runs it waits for nothing, not even the namespace's crews, so deleting the namespace finishes. If the operator is not running, the Moot stays until it is. The store keeps its data by default (`spec.store.retainOnDelete: true`), so deleting a Moot by mistake, or through a GitOps prune, does not erase what the namespace learned. Set it to `false` to delete the data with the Moot.

Kubemoot keeps no data about people by default. Keeping any is the installer's opt-in, and the store's retention applies.

See the [Moot reference](../../reference/moot/) for every field.
