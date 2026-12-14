---
title: "Crew Lifecycle"
weight: 10
description: "Standing and ephemeral crews: how long a crew lives, how the operator knows an ephemeral crew is idle, how it retires with a write-up, and what the ledger keeps."
---

A crew lives for one of two lifetimes, set in `spec.lifecycle.mode` when the crew is made.

| Mode | Lifetime | Made by |
|------|----------|---------|
| `standing` (the default) | Kept until someone deletes it | An installer, from git or a chart |
| `ephemeral` | Formed for a purpose, retired when it has been idle for its window | The operator, for a request that passes the Moot's rules |

The mode cannot change after the crew exists. A crew that declares no `spec.lifecycle` is standing, so every crew an installer declares today behaves as it always has. An ephemeral crew needs a `spec.purpose`, one sentence on why it exists.

## Owners

The Moot owns each crew in its namespace, so deleting the Moot removes its crews. A sub-crew names its parent in `spec.lifecycle.parent` (a crew of the same namespace), and the parent owns it next to the Moot: the sub-crew goes when its parent does. A parent that does not exist, or that names itself, leaves the Moot as the only owner. Nothing is deleted for a missing parent.

## Idle is a state

An ephemeral crew is idle when it has no open discussion thread and its last turn settled, and has stayed that way for its idle window. The window is `spec.lifecycle.idleWindow`; a crew that sets none takes the operator's default of 15 minutes (the chart value `ephemeralCrews.idleWindow`, the operator flag `--ephemeral-idle-window`).

The operator reads the discussion stream of each ephemeral crew, through a durable consumer, and writes what it sees on the crew's status. The runtime and the discussion gateway write nothing for this.

| Message on the stream | Recorded on the Crew status |
|-----------------------|-----------------------------|
| `thread_start`, or a person's `reply` | The thread is added to `status.openThreads`, and `status.lastActivityTime` moves to the message's time |
| `thread_close` | The thread is removed from `status.openThreads`, and `status.lastActivityTime` moves to the message's time |

Writing the status wakes the crew's reconcile. The reconcile reads the state and either waits or acts. While a thread is open it does nothing. When none is open it requeues at `lastActivityTime` (or the crew's creation, when it has never been used) plus the window, and looks again then. Nothing polls and no timer decides the flow: the requeue is only when to look at the state again, and a new thread resets it.

Without a bus the operator sees no thread, so it never calls a crew idle: an ephemeral crew is retired only where the operator can know it is unused.

## Retiring

When the window has passed the operator asks the crew to write up, then deletes the Crew.

1. **Ask.** The operator publishes a `thread_start` on the crew's coordinator channel (`broadcast`), sent by `kubemoot`, whose text is an ADL request: the crew is retiring, say what you learned that a colleague on this project should know, keep a fact you want kept in the crew's memory. The crew's coordinator takes it up like any thread started from outside. The request is recorded in `status.retirement` first, so it is never made twice.
2. **Wait for state.** The write-up is answered when the request's thread gets its synthesis (`status.retirement.writtenUpAt`). If the thread closes without one (`closedAt` with no `writtenUpAt`), the crew did not write up. The operator waits for either. A safety window (chart value `ephemeralCrews.writeupSafetyWindow`, default 30 minutes) ends a retirement whose thread neither answered nor closed. The normal path never reaches it.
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

The Moot sets no default or cap for the idle window.

See [Crew](../../reference/crew/#lifecycle) for the fields and status, and [The Moot](../moot/) for what a Moot holds.
