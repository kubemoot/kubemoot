---
title: "The Moot"
weight: 8
description: "What a Moot is, how it differs from a namespace, a crew and a discussion, who creates it, and what it holds."
---

A **Moot** is the durable layer of a project. It is a cluster-scoped Kubernetes resource, `kind: Moot`, named for the project (`pilot`), and it owns exactly one namespace, which the operator creates for it, holds every crew of the project and deletes with it. Where a crew is a team of agents that answers questions, the Moot is what stays when crews come and go: the front door and who may ask through it, what the namespace remembers, the archetype crews organize their deliberation by, and where durable state is stored.

## Namespace, Moot, crew, discussion

| Term | What it is | Lifetime |
|------|------------|----------|
| Namespace | The Kubernetes namespace the Moot owns. The boundary: RBAC, network policy, quotas, the NATS account | The Moot's: created with it, deleted with it |
| Moot | Kubemoot's cluster-scoped resource, named for the project, one to one with its namespace. The door, memory, archetype and store | Declared by the installer, or made by the operator when a crew appears in a namespace no Moot owns. Deleting it deletes its crews, its data and its namespace |
| Crew | A team of agents with a coordinator. Several crews share a namespace and its Moot, and the Moot owns each of them | Standing, kept until someone deletes it, or ephemeral, retired when idle (see [Crew Lifecycle](../crew-lifecycle/)) |
| Discussion | The multi-agent deliberation one question starts, run by one crew | One question |

Crews of one namespace share its Moot, so they share one audience, one memory and one trust domain. A different audience is a different Moot, with a namespace of its own. See [Conversations, Turns and Threads](../conversations-turns-and-threads/) for the layers from a conversation down to a thread.

## Who creates it

Every crew has a Moot. A crew manifest never names its Moot, as a Kubernetes manifest need not name its namespace, so one crew definition can run in different Moots: the crew lands in the Moot that owns the namespace it is created in.

**An installer may declare the Moot**, with Helm, GitOps or `kubectl apply`. The operator then creates its namespace. A crew chart never renders a Moot, so two crew charts can share a namespace without fighting over it.

**The namespace comes from the Moot's name.** `spec.namespacePattern` has exactly one `*`, which stands for the Moot's name: `moot-*` gives `moot-pilot` for a Moot named `pilot`. The install default, `moot.namespacePattern` in KubemootConfig, is `*`, so the namespace is the Moot's name. The pattern cannot change once the Moot exists, because that would move the namespace, and `status.namespace` records the result.

**No takeover.** A pattern that resolves to an existing namespace the Moot did not create is reported (`NamespaceAvailable=False`) and nothing is taken, unless the Moot sets `spec.adoptNamespace: true`. The namespace of another Moot is never taken.

**Otherwise the operator makes the Moot.** When a crew appears in a namespace no Moot owns, the operator creates a Moot named after the namespace (pattern `*`) that uses it, with secure defaults, like Kubernetes' `default` namespace: identity required, no anonymous callers, nothing kept about people, its own NATS account and its own store. It carries the label `kubemoot.ai/made-by: operator`, and the crew's `Moot` condition says so. The operator only fills the gap: it never changes or replaces a Moot that exists, declared or made. To set the rules yourself, declare a Moot for the namespace before the first crew, or over the one the operator made.

```yaml
apiVersion: kubemoot.ai/v1alpha1
kind: Moot
metadata:
  name: pilot
spec:
  namespacePattern: moot-*
```

A person lists the Moots they may see through the operator's reports API, which returns only the Moots whose namespace they may `get crews` in, so no one needs a cluster-wide grant on `moots`.

## What it holds today

A Moot runs the namespace's door and its store. Its status lists the crews in the namespace, each as standing, and carries one condition for the Moot and one for each section of its spec: `Ready`, `Authentication`, `Store` and `Bus`. The door and the store are described below; a section the Moot does not act on yet is `Unknown` with the reason `NotYetWired`.

**The store.** The operator runs one [Moot store](../../reference/moot-store/) per Moot, in the Moot's namespace: a Deployment and Service, a ServiceAccount that may only check callers' tokens, the list of who may call it, the key that pseudonymizes people (made once, never rotated by the operator), and its credential in the namespace's NATS account. Its callers are the Moot's own door, the operator and the agents of each crew in the namespace, and the list follows the crews as they come and go. The `Store` condition is `True` when the store is ready. An installer sets what every store shares (image, resources, retention, limits) in the operator chart, and a Moot's own choice, whether it keeps data about people, is `spec.memory.personScope.enabled`.

Its spec has the sections below. They are declared, validated and documented, and crews do not read them yet: a crew still takes its access rules, memory and retention from its own spec.

| Field or section | Holds |
|---------|-------|
| `namespacePattern`, `adoptNamespace` | The namespace the Moot owns, and whether it may take one that exists and delete it with the Moot |
| `door` | Who may ask: the sign-in and asker rules, in the form a crew declares them today |
| `memory` | Which scopes the namespace remembers, the opt-in for facts about people, and retention |
| `store` | Where durable state lives |
| `bus` | The namespace's NATS account: storage cap and account policy |
| `archetype` | The consensus archetype crews use unless they name their own |
| `peers` | Whether crews may call other crews of the Moot, and which pairs: off until a pair is listed. See [Crews as Peers](../crews-as-peers/) |
| `crews` | The pool of agent templates, the limits on crews, agents, depth and budget, and whether the Moot forms crews on its own. A limit decides what may form next and never stops a running crew. See [Moot](../../reference/moot/#pool-limits-and-the-budget) |

As each section is wired, the setting moves from the crew to the Moot and the crew keeps only what narrows it.

## Deleting a Moot

Deleting a project is RBAC on its Moot: whoever may `delete` the Moot deletes the project, and the operator carries it out in a finalizer, `kubemoot.ai/moot-finalizer`. It deletes the namespace's crews first (a crew that retires still moves what it learned to the Moot's memory through the store), then takes the door and the store down, deletes the Moot's data outside the namespace (every stream, bucket and object store of its NATS account, then the account), and last deletes the namespace, only if both ownership labels (`app.kubernetes.io/managed-by: kubemoot` and `kubemoot.ai/moot: <name>`) are on it. A namespace the Moot did not create or adopt on purpose is never deleted (the namespace a default Moot uses stays, labelled for the Moot only), and neither is a system namespace or the operator's own. The store's data goes with the Moot: there is no retain option, so export what you want to keep first. If the operator is not running, the Moot stays until it is.

Kubemoot keeps no data about people by default. Keeping any is the installer's opt-in, and the store's retention applies.

See the [Moot reference](../../reference/moot/) for every field.
