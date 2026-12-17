---
title: "Recruitment CRD"
weight: 14
description: "The Recruitment resource: one request for help from a crew, admitted by the Moot and seated or formed by the operator. A v1alpha1 API."
---

## Overview

A `Recruitment` is one request for help from a crew, as the operator recorded it. The crew's `request_help` specialist asks through the Moot's door, the door publishes on the crew's recruit stream, and the operator's intake makes the object, named `<crew>-<requestId>` and owned by the crew that asked, so a request delivered twice is one object. A person does not write one: a chart `ValidatingAdmissionPolicy` admits a Recruitment, and the Agents it seats (labeled `kubemoot.ai/recruitment`), only from the operator. The concept is in [Crew lifecycle](../../concepts/crew-lifecycle/#asking-for-help).

> **Maturity.** `Recruitment` is `kubemoot.ai/v1alpha1`: expect the fields to change. The spec is immutable.

## Spec

| Field | Meaning |
|-------|---------|
| `requestId` | Unique within the crew; the names of what the request makes come from it |
| `threadId`, `conversationId` | The thread the request serves, and the conversation it belongs to. The request lives exactly as long as the thread |
| `crew` | The crew that asked, taken from the stream, never from the message |
| `scope` | `agent` seats copies of `templates` at the crew's table. `crew` forms an independent sub-crew from `definition` |
| `purpose` | One sentence, 1 to 512 characters. Not the question and not the brief |
| `requesterHash` | The SHA-256 digest of the person whose question caused the request |
| `memory` | `moot` (default) or `crew-only`: whether a sub-crew reads Moot memory or its own crew memory only |

## Status

`phase` is one of `Pending`, `NeedsApproval`, `Approved`, `Seating`, `Forming`, `Ready`, `Retired`, `Promoted`, `Refused` and `Failed`. Each move follows a state, never a time window.

- `Pending`: admission asks the Moot ([AdmitRecruitment](../moot/#pool-limits-and-the-budget)). A refusal records its reason (`Refused`). A read that fails defers the request.
- `NeedsApproval`: `status.approval` names who may decide (`asker` or `admin`) and the Moot. The door records `status.decision` (`approve` or `decline`, with the digest of who decided); once made it cannot change.
- `Seating` and `Forming`: the operator makes the Agents, or the ephemeral Crew with copies of its definition's Agents and scheduling policies. `Ready` holds when every Agent made is ready. An Agent that cannot be scheduled fails the request as `AgentUnschedulable`.
- `Ready`: the recruits stay while the conversation is open. A request refused for lack of room (a Moot limit or quota) stays `Refused` with its reason; no recruit is retired to make room.
- `Retired`: the conversation ended (its owner record is gone: a person deleted it or retention expired it), or a person set the annotation `kubemoot.ai/retire`. A seat's Agents are deleted. A sub-crew is retired through the crew lifecycle, with its write-up.
- `Promoted`: a person set the annotation `kubemoot.ai/promote` on a seat. Its Agents lose the owner reference, the recruitment label and the recruited-for annotation and stay as ordinary members of the crew.
- `Failed` with `ThreadSettled`: the thread settled before the help was ready. What the request made is removed.

`status` also holds `agents` (what the request made), `crew` (the sub-crew's name) and `conversationEnded`, which is true once the conversation ended. The door sets it when a person deletes the conversation, and the operator's retention cleanup sets it when the conversation's last record expires. A `Ready` request whose `conversationEnded` is true retires; nothing sets it back, and no idle time decides it.

## Upgrading

A `CrewFitnessSuite` that completed before the operator recorded `status.crewRevision` counts as `BaselineStale` for a sub-crew request until it is measured again.

## The request_help specialist

A crew asks for help through an ordinary agent, the `request_help` specialist, which any crew that enables recruitment can include. It holds two tools, `request_help` and `ask_crew`. Its own model looks at what the table has, decides whether to ask and for what, writes the brief as only what the receiver needs, and asks a Ready sub-crew through `ask_crew`. `request_help` posts to the door's `POST /api/v1/recruitments/request` with the crew's own token, which the door verifies as it does for `ask_crew`. The door takes the thread, the conversation and the requester's digest from the conversation, never from the tool's arguments, publishes the request, and returns as soon as the Recruitment's record exists, which it learns by watching that Recruitment, not by reading it on a timer. A watch the API server ends is opened again. The wait for a record that never appears ends after 20 seconds, below the 30 seconds the gateway proxy gives a tool call, and so does a watch that cannot begin or end: the answer is then `outcome: pending` with the phase `Unrecorded` and the `requestId`, and the agent reads the request later by that id and publishes no second one. The answer is structured facts: a final phase (`Ready`, `Refused`, `Failed`, `Retired` or `Promoted`) with its reason, crew and agents, or `outcome: pending` with the `phase` the request is in (`Pending`, `NeedsApproval`, `Approved`, `Seating` or `Forming`) and its `requestId`. A call never waits for a person's approval or for pods to start. The second call is `request_help` with only `requestId`: the door reads that Recruitment's state at once and answers in the same shape. The read is scoped to the crew and the person. The Recruitment is named from the caller's own crew, and the digest of the person who owns the request's conversation, derived as it was when the request was made, must equal `spec.requesterHash`. An id that names no request of this crew and person, an id of another crew, another person's request and a record that does not exist yet answer the same `NotFound`. The specialist says plainly when help was refused. A refusal for a template or crew definition that is not on offer names what is: the templates the pool selects and the standing crews a sub-crew can be formed from, each with its description. The specialist learns the options from the refusal, and there is no separate catalog tool. Kubemoot decides neither when to ask nor whom to recruit. A seat that joins the crew can be added to the thread's subcommittee, see [How the subcommittee is chosen, and how it grows](../../concepts/consensus-model/#how-the-subcommittee-is-chosen-and-how-it-grows).

## The door

The Moot's door lists the requests the caller may decide at `GET /api/v1/recruitments` and records a decision at `POST /api/v1/recruitments/{id}/decision` with `{"outcome": "approve"}` or `decline`. In `asker` mode the verified person's digest must equal `spec.requesterHash`. In `admin` mode the door asks the cluster, as the caller, whether the caller may `update` the Moot. A caller who may not decide gets `404`. The door holds `get`, `list` and `watch` on Recruitments and `patch` on their status in the Moot's namespace, and nothing else.

## What the ledger holds

The crew ledger records `crew.recruited`, `crew.formed`, `crew.recruitment-refused`, `crew.recruit-retired` and `crew.recruit-promoted`, with ids and digests only.
