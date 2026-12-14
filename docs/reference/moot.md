---
title: "Moot CRD"
weight: 13
description: "The Moot resource: cluster scoped, named for the project, owning one namespace its pattern names, with the door, memory, store, bus, archetype and crews sections, and the status and conditions it reports. A v1alpha1 API."
---

## Overview

A `Moot` is a project's durable layer: the front door, memory, the archetype and the store that crews work inside. It owns one namespace, which the operator creates and deletes with it. The concept is in [The Moot](../../concepts/moot/). This page lists the fields.

> **Maturity.** `Moot` is `kubemoot.ai/v1alpha1`: expect the fields to change. The Moot is cluster scoped and owns its namespace, with no migration from the earlier form (a namespaced Moot named `moot`), which is not read: delete it and declare a Moot for the project.

A `Moot` is **cluster scoped** and named for the project (`pilot`, `hello`). It owns exactly one namespace, named by `spec.namespacePattern`: the one `*` in the pattern stands for the Moot's name, so `moot-*` gives `moot-pilot` for a Moot named `pilot`, and the install default `*` makes the namespace the Moot's name. A Moot and its namespace are one to one.

```yaml
apiVersion: kubemoot.ai/v1alpha1
kind: Moot
metadata:
  name: pilot
spec:
  namespacePattern: moot-*   # the namespace is moot-pilot
  namespaceMetadata:         # what the namespace needs, now that the operator makes it
    labels:
      pod-security.kubernetes.io/enforce: restricted   # baseline unless you set it
    annotations:
      kubemoot.ai/replicate-secrets: image-pull
```

The Moot CRD is cluster scoped, which Kubernetes cannot change in place: see [Upgrading](../../introduction/installation/#the-moot-is-cluster-scoped-delete-the-moot-crd-first).

`kubectl get moots` lists the Moots with their namespace, store backend and `Ready` status. A person who holds no cluster-wide grant on `moots` lists them through the operator's reports API, which returns only the Moots whose namespace they may `get crews` in (see [Listing Moots as a person](#listing-moots-as-a-person)).

Every crew has a Moot. An installer may declare it; a crew chart never renders it. When a crew appears in a namespace no Moot owns, the operator creates a default Moot named after the namespace, with `namespacePattern: "*"`, secure defaults (identity required, `allowAnonymous: false`, `memory.personScope.enabled: false`) and the label `kubemoot.ai/made-by: operator`. A Moot that exists is never changed or replaced by the operator. The default Moot **uses** the namespace and never deletes it: it labels the namespace `kubemoot.ai/moot=<name>` only, never `app.kubernetes.io/managed-by=kubemoot`, and `status.namespaceOrigin` is `used`. A Moot already named like the namespace that owns another namespace stops the default one: the crew's reconcile reports it.

## The namespace

The operator creates the namespace and owns it.

- **Created.** The namespace is created with two labels: `app.kubernetes.io/managed-by: kubemoot` and `kubemoot.ai/moot: <the Moot's name>`. `status.namespace` records it and `status.namespaceOrigin` is `created`. The pattern is resolved once: `status.namespace` never changes after, so a changed install default moves nothing.
- **Refused, not taken.** A pattern that resolves to a namespace that already exists and that this Moot did not create reports `NamespaceAvailable=False` with the reason `AlreadyExists`, and nothing is taken. A namespace that another Moot owns is `OwnedByAnotherMoot`, a namespace being deleted is `Terminating` (the Moot takes it when it is gone), and a pattern whose result is not a namespace name is `InvalidName`.
- **Adopted, only when asked.** `spec.adoptNamespace: true` lets the Moot take an existing namespace it did not create. It then carries the two labels and `status.namespaceOrigin` is `adopted`. An adopted namespace is deleted with the Moot, like a created one, so set it only for a namespace the Moot is meant to own. A namespace another Moot owns is never adopted, and neither is `kube-system`, `kube-public` or `kube-node-lease` (`NamespaceAvailable=False`, reason `Protected`). Creating a Moot, and setting `adoptNamespace`, are cluster-level decisions: a person who may create a Moot or update one that is refused can have it take over an unlabelled namespace of the same name, so grant those as you would grant rights on namespaces. The default Moot never adopts: it only uses the namespace a crew is in, so deleting it leaves that namespace and its other workloads alone.
- **Used, by a default Moot.** A Moot the operator made for a namespace with crews labels the namespace `kubemoot.ai/moot=<name>` and nothing else (`status.namespaceOrigin` is `used`), so the deletion gate, which needs both labels, never fires for it.

**Pull secrets.** The registry pull secrets `KubemootConfig` names (`defaults.imagePullSecrets`) are copied into the namespace as soon as the Moot has it, so the door and the store pull their images at once, with no crew needed first. The copy follows the namespace existing, never a timer.

The operator owns the namespace by those two labels, not by an owner reference: one rule covers a created and an adopted namespace, and the deletion stays an ordered step of the finalizer. It deletes a namespace only when both labels are on it and name this Moot, never a system namespace (`kube-system`, `kube-public`, `kube-node-lease`, `default`) and never its own.

**Namespace metadata.** `spec.namespaceMetadata` (`labels` and `annotations`) is put on the namespace the Moot created or adopted, so an install keeps what its namespace needs (a Pod Security level, `kubemoot.ai/replicate-secrets`). The operator keeps it in sync: a key you remove is removed from the namespace only if the operator applied it (`status.appliedNamespaceMetadata` lists those keys), and a key it did not set is never touched. `pod-security.kubernetes.io/enforce` is `baseline` unless you set it (an adopted namespace that already has its own value keeps it). The two ownership labels, `app.kubernetes.io/managed-by` and `kubemoot.ai/moot`, cannot be set here: the CRD refuses them. A default Moot applies nothing of it, only its `kubemoot.ai/moot` label.

`spec.namespacePattern` is checked when the Moot is created (lowercase letters, digits and hyphens, exactly one `*`) and cannot change afterwards: a change would move the namespace, so the API server refuses it. The install-wide default is `moot.namespacePattern` in [KubemootConfig](../kubemootconfig-guide/), `*` unless an installer changes it.

## The door

A Moot runs one discussion gateway, the door, in its namespace. It serves every crew there: a client asks `POST /api/v1/discussions/<crew>` and names the crew, and `GET /api/v1/crews` lists the crews the caller may ask, each with its description and readiness. The door is the Deployment, Service and ServiceAccount named `moot-door`, and `status.doorAddress` is its in-cluster address. A conversation belongs to the Moot and its owner, not to a crew: one person's conversation may continue with another crew, is hers through both, and is never visible to anyone else. `GET /api/v1/conversations` lists a caller's conversations with every crew of the namespace, each with the crews that answered it.

Who may ask is the Moot's rule alone. A crew can only narrow it with `spec.discussion.restrictTo` (see the [Who is asking](../../concepts/who-is-asking/#what-a-caller-may-do)): the door admits a person when the Moot's rule admits them and the crew's rule does too.

A crew runs no gateway of its own. Its `Moot` condition is `True` with the reason `InMoot`; when the operator made the Moot, the message says so. A crew with `spec.discussion.enabled: false` reports `DiscussionDisabled` and is not served.

The Moot reports `Authentication` (who the door accepts), `ConnectedAccounts` and `CallerCredentials` (when its tools take a person's token), and `GatewayTLSReady`.

## Spec

Every field is optional. Absent means the secure defaults.

| Field | Type | Meaning |
|-------|------|---------|
| `namespacePattern` | string | Names the Moot's namespace: exactly one `*` stands for the Moot's name. Unset, the install default applies. The result must be a valid namespace name (a DNS-1123 label of at most 63 characters), which the CRD enforces when the pattern is set. Immutable after creation |
| `namespaceMetadata` | `labels`, `annotations` | Metadata put on the namespace the Moot created or adopted and kept in sync; the Pod Security default is `baseline`; the ownership labels are refused |
| `adoptNamespace` | bool | Take over an existing namespace the Moot did not create. Default `false`: an existing namespace is reported and nothing is taken |
| `door.access` | `DiscussionAccess` | Who may call the namespace's door, and how callers sign in. Identity is required by default; `allowAnonymous: true` accepts a caller with no token. See [Who is asking](../../concepts/who-is-asking/) |
| `door.identity` | object | `exposeToAgents` (default `false`) puts the caller in each agent's turn context |
| `door.connectedAccounts` | list | The outside services whose accounts a person connects so the namespace's tools act as them. Each name is unique in the Moot; see [Connected accounts](../connected-accounts/) |
| `door.network` | object | `allowedIngress`: namespace selectors whose pods may reach the door when the operator generates network policies |
| `door.resources` | object | Resource requirements of the door's pod |
| `memory.scopes` | list of `moot`, `crew` | The scopes of memory kept at the namespace. Unset keeps both |
| `memory.personScope` | object | The opt-in for facts about people: `enabled` (default `false`). It turns on the Moot's store's `people` switch: person memory, and conversations kept beyond 24 hours. The same shape as a crew's `spec.memory.personScope` |
| `memory.retention` | object | How long the namespace's data is kept. The same shape as a crew's `spec.retention` |
| `store.backend` | `nats` | Where durable state lives. Default `nats`, the try-out store: short history and recall by shared words. It is the only backend the operator deploys |
| `bus.storageCap` | quantity | The JetStream storage the namespace's NATS account may use, counting what each stream and bucket may grow to, used or not. Default: the install's `nats.bus.defaultStorageCap` (4GiB) |
| `bus.accountPolicy` | object | Reserved. No fields yet |
| `archetype.name` | string | The `MootArchetype` crews use unless they name their own |
| `crews` | object | Reserved for policy over the namespace's crews. No fields yet |

The `store` section is always present: a Moot with an empty spec has `store.backend: nats`. There is no `store.retainOnDelete`: deleting a Moot deletes its data.

## Status

| Field | Meaning |
|-------|---------|
| `observedGeneration` | The Moot generation the status describes |
| `namespace` | The namespace the Moot owns, the result of its pattern. Empty until the operator has taken it. The reports API, the door, the store and every lookup find a namespace's Moot by this field |
| `appliedNamespaceMetadata` | The label and annotation keys the operator put on the namespace from `spec.namespaceMetadata` (and the Pod Security default): the only keys it removes again |
| `namespaceOrigin` | `created`, `adopted` (on purpose, by `adoptNamespace`) or `used` (a default Moot). Only a `created` or `adopted` namespace carrying both labels is deleted with the Moot |
| `crews` | The crews in the namespace: `name` and `lifetime`. A crew declared by an installer is `standing`, kept until someone deletes it, and one the operator formed for a purpose is `ephemeral`, retired when idle |
| `bus` | The namespace's NATS account: `account` (its public key, the name the server knows it by), `storageCap` and `storageReserved` (what the namespace's crews may grow to, which the cap counts). Present while the account is ready |
| `conditions` | `Ready`, `NamespaceAvailable`, and one for each section: `Authentication`, `Store`, `Bus` |

The `Ready` condition is `True` while the door has a ready replica. While it does not, it is `False` with the reason `Starting`, and its message names why a pod of the door does not start when its pod reports one: `The door is starting, but container gateway is ImagePullBackOff.` The causes it names are a container waiting as `ImagePullBackOff`, `ErrImagePull`, `CrashLoopBackOff`, `InvalidImageName`, `CreateContainerConfigError` or `CreateContainerError`, and a pod that is `Unschedulable` with the scheduler's message. The `Store` condition's `Starting` message does the same for the store. A pod that is only starting adds nothing: the message is `The door is starting.` The Moot's status follows the pod: it updates when a pod enters or leaves such a state.

The `Bus` condition is `True` with the reason `Isolated` while the namespace has its own NATS account and its crews' streams and buckets exist. It is `False` with the cause when the account is not ready: `Pending` while something the account needs does not exist yet (the account's key, a stream or bucket, the NATS server answering; the message says which, and the next pass finds it changed, with no timer), `TrustMissing` (the `kubemoot-nats-trust` Secret does not exist; see [the bus](../../operating/bus-accounts/)) or `AccountFailed` for a cause waiting does not cure (for example, the cap does not hold the crews, or the NATS server has no room for it). The door's Deployment is made only once its NATS credential exists, so its pod never starts without the Secret it mounts and the kubelet reports no `FailedMount`; until then the Moot's `Ready` condition is `False` with the reason `WaitingForBus`. The Moot reconciles when that Secret is created or deleted, and when the bus state changes, so the door proceeds, or returns to waiting, on the state and not on a timer. A namespace's account exists as soon as it holds a crew, with or without a Moot; the Moot sets its cap and reports it. The `Store` condition is `True` with the reason `Ready` while the Moot's store has a ready replica, and `False` with `Starting`, `WaitingForBus` (its NATS credential is not minted yet), `BackendNotDeployed` or `ServiceAccountShared` (two crews name the same agent ServiceAccount, so only the first has memory; give each crew's agents their own) otherwise. The other conditions are `Unknown` with the reason `NotYetWired` until the Moot acts on that section.

## Listing Moots as a person

A Moot is cluster scoped, and a person needs no cluster-wide `get` or `list` on `moots`. The operator's [reports API](../../operating/dashboard/#the-aggregated-report-api) lists them as the caller:

```
GET /apis/reports.kubemoot.ai/v1alpha1/moots        (kubectl get --raw /apis/reports.kubemoot.ai/v1alpha1/moots)
```

The answer is a `MootList` (`apiVersion: reports.kubemoot.ai/v1alpha1`) whose `items` are Moots as the operator holds them, with `spec` and `status`. The operator asks the API server, as the caller, whether they may `get crews` in each Moot's `status.namespace` (a SubjectAccessReview for each namespace) and lists a Moot only when they may. A person with rights in one namespace sees one Moot; a person with none sees an empty list, not a refusal. A Moot that has no namespace yet (refused, or just created) is not listed, because there is no namespace to check the caller against. The aggregated API is off by default (`reportsAPI.enabled`); the chart grants `list` on `reports.kubemoot.ai` `moots` to every authenticated caller when `reportsAPI.rbac.bindAuthenticated` is on, which is only the door: what a caller sees is decided per namespace.

## Deleting

The Moot owns each crew in its namespace, standing or ephemeral, by an owner reference the operator sets on the crew. A crew with a parent crew has that owner too. The owner reference is the garbage collector's backstop: a crew the finalizer's first step has not yet deleted goes with its Moot, and each crew's own finalizer still runs. That finalizer retires the crew's agents, promotes its facts to the Moot's memory when the Moot is live and its store is up (it skips the promotion, and says so in an Event, when the Moot or namespace is going or the store is gone), removes the crew's streams and buckets, and releases the crew.

Deleting a project is RBAC on its Moot: whoever may `delete` the Moot resource deletes the project, and the operator carries it out in the finalizer `kubemoot.ai/moot-finalizer`, in order, each step waiting on state:

1. It deletes the namespace's crews and waits until none is left (`Ready` is `False` with the reason `DeletingCrews`). A retiring crew promotes its facts through the store, so the door and the store keep serving until the last crew has gone.
2. It takes the door and the store down.
3. It deletes the Moot's data outside the namespace: every stream, KV bucket and object store of the Moot's NATS account (so no JetStream file stays on the server's disk), then the account. The store's forgotten records, audit and conversation records are among them, and the hash key is deleted with the store.
4. It deletes the namespace, only if it carries both ownership labels naming this Moot (created or adopted) and is not a system namespace or the operator's own. A namespace the Moot did not create or adopt on purpose, a default Moot's included, is kept.
5. It records one content-free Kubernetes Event and log line, `Moot <name> deleted`, with the user and the time, and releases the Moot.

The API server does not record who made a request on the object, so the Event names the user only when the client stamped the annotation `kubemoot.ai/deleted-by` before deleting; otherwise it says `unknown`, and the cluster's audit log holds the request. The chart can render a "Moot owner" ClusterRole for a named Moot (`mootOwners` in the chart values): `get`, `update` and `delete` on that one Moot by `resourceNames`, which an installer binds to a person or group.

Deleting a Moot deletes its data: there is no `store.retainOnDelete`, and nothing a Moot stored outlives it. Export what you want to keep first (the memory export, [OMPI](../../reference/memory-api/)), because there is no way back. If the operator is not running, the Moot stays until it is.
