---
title: "Crew Lifecycle"
weight: 10
description: "Standing and ephemeral crews: how long a crew lives, how the operator knows an ephemeral crew is idle, how it retires with a write-up, and what the ledger keeps."
---

A crew lives for one of two lifetimes, set in `spec.lifecycle.mode` when the crew is made.

| Mode | Lifetime | Made by |
|------|----------|---------|
| `standing` (the default) | Kept until someone deletes it | An installer, from git or a chart |
| `ephemeral` | Formed for a purpose, retired with the conversation that asked for it (a sub-crew formed by a request for help), or when it has been idle for its window | The operator, for a request that passes the Moot's rules |

The mode cannot change after the crew exists. A crew that declares no `spec.lifecycle` is standing, so every crew an installer declares today behaves as it always has. An ephemeral crew needs a `spec.purpose`, one sentence on why it exists.

## Owners

A Moot owns its crews' lifecycle: it forms and retires ephemeral crews, adopts standing ones, and takes all of them with it when it is deleted.

| | Created by | Updated by | Deleted by |
|---|---|---|---|
| Ephemeral crew | The operator, for the Moot (the assembler forms it) | The operator | The operator at retirement, or garbage collection with the Moot |
| Standing crew | A person (kubectl apply, CrewForge) | A person | A person, or garbage collection with the Moot |

Like a ReplicaSet adopting Pods whose labels match, the Moot holds an owner reference to every crew in its namespace, so deleting the Moot cascades while each crew's finalizer still runs. Unlike a Deployment, a Moot keeps no template or replica count, and an ephemeral crew is made for one purpose and retired after its write-up, closer to a Job. A sub-crew formed by a request for help retires by the state of the conversation that asked for it, not by an idle window.

The Moot owns each crew in its namespace, so deleting the Moot removes its crews. A sub-crew names its parent in `spec.lifecycle.parent` (a crew of the same namespace), and the parent owns it next to the Moot: the sub-crew goes when its parent does. A parent that does not exist, or that names itself, leaves the Moot as the only owner. Nothing is deleted for a missing parent.

## Who forms an ephemeral crew

Only the operator forms an ephemeral crew, and only within its Moot's pool and limits (`spec.crews`): a chart `ValidatingAdmissionPolicy` refuses a person who writes one, and the operator's admission (`AdmitFormation`) refuses a formation when formation is off, the definition has no fitness baseline, the template is not in the pool, a limit is reached or the namespace's quota has no room. A limit never retires or stops a crew that already runs. See [Moot](../reference/moot/#pool-limits-and-the-budget).

## Asking for help

A crew that cannot settle a question can ask for help: its `request_help` specialist calls the `request_help` tool of the crew liaison, the Moot's door publishes the request on the crew's recruit stream, and the operator records it as a [Recruitment](../../reference/recruitment/). A request carries ids, one sentence of purpose and a digest of the person who asked, never the question, the brief or the person. Help comes in two forms: a **seat**, where copies of template Agents sit at the crew's table for the conversation, and an **independent sub-crew**, formed from a standing crew definition that has a fitness baseline, which the specialist asks through the door like any other crew, with the `ask_crew` tool.

The same admission that gates a formation gates a request, and approval comes last: a Moot whose approval is `asker` or `admin` holds the request in `NeedsApproval` until the person decides at the door (`GET /api/v1/recruitments`, `POST /api/v1/recruitments/{id}/decision`). A recruit's life has three states and no clock: active while its conversation is open, retired (the conversation ended, or a person retired it) or promoted (a person made it permanent). A request refused for lack of room stays refused with its reason; nothing is retired to make room. A request ends with its thread: when the thread settles, what the request made is removed. A refusal or failure reaches the coordinator as a message, and the crew answers best effort without the help.

## Idle is a state

An ephemeral crew is idle when it has no open discussion thread and its last turn settled, and has stayed that way for its idle window. The window is `spec.lifecycle.idleWindow`; a crew that sets none takes the operator's default of 15 minutes (the chart value `ephemeralCrews.idleWindow`, the operator flag `--ephemeral-idle-window`).

The operator reads the discussion stream of each ephemeral crew, through a durable consumer, and writes what it sees on the crew's status. The runtime and the discussion gateway write nothing for this.

| Message on the stream | Recorded on the Crew status |
|-----------------------|-----------------------------|
| `thread_start`, or a person's `reply` | The thread is added to `status.openThreads`, and `status.lastActivityTime` moves to the message's time |
| `thread_close` | The thread is removed from `status.openThreads`, and `status.lastActivityTime` moves to the message's time |

Writing the status wakes the crew's reconcile. The reconcile reads the state and either waits or acts. It does nothing at all for a crew whose status has not caught up with its stream: the tracker's consumer for a crew starts at the crew's creation, so the first messages count, and the crew is marked caught up once the consumer has no message left to read. A message that cannot be recorded is redelivered and does not count as read, and a consumer deleted on the server is made again from the crew's creation. After an operator restart the status is as old as its last write and a backlog may be waiting, so the crew is not asked or retired until the backlog is read, and reading it wakes the reconcile. While a thread is open it does nothing. When none is open it requeues at `lastActivityTime` (or the crew's creation, when it has never been used) plus the window, and looks again then. Nothing polls and no timer decides the flow: the requeue is only when to look at the state again, and a new thread resets it.

A thread holds the crew only up to a maximum thread age (chart value `ephemeralCrews.maxThreadAge`, default 2 hours). This is a safety net for a thread whose close was lost: a thread older than it no longer holds the crew, and the operator records a Warning Event. More than 256 open threads do not make a busy crew look idle: the count past the list's bound is kept in `status.openThreadsOverflow`, and while it is above zero the crew is busy. A close for a thread the list does not hold changes no count, so the overflow ends by the maximum thread age after the crew's last activity. A thread dropped for its age is removed from the status, and the Warning Event is made once.

Without a bus the operator sees no thread, so it never calls a crew idle: an ephemeral crew is retired only where the operator can know it is unused.

## Retiring

When the window has passed the operator asks the crew to write up, then deletes the Crew.

1. **Ask.** The operator publishes a `thread_start` on the crew's coordinator channel (`broadcast`), sent by `kubemoot`, whose text is an ADL request: the crew is retiring, say what you learned that a colleague on this project should know, keep a fact you want kept in the crew's memory. The crew's coordinator takes it up like any thread started from outside. The request is recorded in `status.retirement` first, so it is never made twice.
2. **Wait for state.** The write-up is answered when the request's thread gets its synthesis (`status.retirement.writtenUpAt`). If the thread closes without one (`closedAt` with no `writtenUpAt`), the crew did not write up. The operator waits for either. A safety window (chart value `ephemeralCrews.writeupSafetyWindow`, default 30 minutes) ends a retirement whose thread neither answered nor closed. The normal path never reaches it. If the crew is used after the request (a thread opens or settles that is not the write-up's own), the retirement is cancelled: `status.retirement` is cleared and a `RetirementCancelled` Event records it. The write-up's own thread never counts as use.
3. **End.** The outcome is `writeup` when the thread was answered and `no-writeup` otherwise. `no-writeup` is a failure signal: it is kept in the ledger and raised as a warning Event. The operator writes the ledger entry, then deletes the Crew.

Retiring deletes the Crew and nothing else, so the finalizer's promotion of the crew's facts to the Moot's memory still runs, and a fact the crew kept in its memory during the write-up reaches the Moot. The write-up adds to that promotion and replaces nothing. The operator never deletes a crew's agents, Deployments or assets by hand.

If the Moot store cannot take the ledger entry, the crew is kept and the write is retried.

## The ledger

Each retired crew leaves one entry in the Moot store's audit trail, the records facet of the store, with the action `crew.retired`. The audit trail holds ids and never text, so the entry holds:

| Id | Content |
|----|---------|
| `crew:<name>` | The crew |
| `purpose-sha256:<hex>` | The SHA-256 digest of `spec.purpose` |
| `former-sha256:<hex>` | The SHA-256 digest of the principal that asked for the crew (`spec.lifecycle.formerHash`), left out when the crew has none. The principal is never stored in clear |
| `formed:<time>`, `retired:<time>` | RFC 3339 times, UTC |
| `outcome:<writeup or no-writeup>` | How the retirement ended |

The readable purpose is on the crew's retirement Event, which Kubernetes keeps for a short time. An install with no Moot store keeps the Event alone. The ledger is never written into a growing Crew status: the status holds the retirement in progress only.

## What the operator sets

| Setting | Where | Default |
|---------|-------|---------|
| `spec.lifecycle.idleWindow` | The Crew | The operator's default |
| `ephemeralCrews.idleWindow` / `--ephemeral-idle-window` | Chart value / operator flag | 15 minutes |
| `ephemeralCrews.writeupSafetyWindow` / `--ephemeral-writeup-safety-window` | Chart value / operator flag | 30 minutes |
| `ephemeralCrews.maxThreadAge` / `--ephemeral-max-thread-age` | Chart value / operator flag | 2 hours |

The Moot sets no default or cap for the idle window.

See [Crew](../../reference/crew/#lifecycle) for the fields and status, and [The Moot](../moot/) for what a Moot holds.
