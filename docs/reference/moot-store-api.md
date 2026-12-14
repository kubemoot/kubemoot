---
title: "Moot Store API"
description: "The Moot store's HTTP API: every operation, who may call it, and the errors it answers with."
weight: 14
---

The [Moot store](../moot-store/) serves JSON over HTTP. Every operation is a `POST` under `/v1` with a JSON body, except two `GET` probes and the capabilities read. Principals and questions travel in bodies, never in paths or query strings, so no access log or proxy records one.

## Authentication and authorization

Send the caller's projected ServiceAccount token, with the audience `kubemoot-moot-store`:

```
Authorization: Bearer <token>
```

The store checks it with a TokenReview and looks the ServiceAccount up in its callers list. What the caller may touch comes from that entry, never from the request. A request that names another crew's scope is refused.

| Status | Meaning |
|--------|---------|
| 200 | Done. A write the data rule refuses is still 200: the `status` in the body is `rejected` and says why |
| 400 | The body is not valid, or an id, scope, vector or text is not acceptable |
| 401 | No token, or one that is not valid |
| 403 | The token is valid but the ServiceAccount is not registered, or may not make this request |
| 404 | The record does not exist, or the caller does not own it. The two look the same, so an id cannot be probed |
| 413 | The body is over 1 MiB |
| 503 | The store, or the check of the caller, is unreachable. Callers fail closed |

Errors are `{"error": "..."}` with a fixed message. Nothing a request carried comes back in one.

## Probes

| Request | Answer |
|---------|--------|
| `GET /healthz` | 200 while the process is up. No token |
| `GET /readyz` | 200 while the backend is reachable, otherwise 503. No token |
| `GET /v1/capabilities` | `{"semanticRecall": bool, "vectorDim": int, "people": bool}` for any registered caller. `people` is the store's `people` switch: name a person as a fact's source only when it is true |

## Conversations (gateway)

An `owner` is an opaque string the gateway derives from a verified principal. The store keeps only its keyed hash.

| Request | Body | Answer |
|---------|------|--------|
| `POST /v1/conversations/claim` | `{id, owner, title}` | `{won, owned}`. Exactly one concurrent claimant wins. `owned` tells every caller whether it is the owner |
| `POST /v1/conversations/turns` | `{id, owner, role, text, crew}` | `{}`. 404 for a non-owner |
| `POST /v1/conversations/list` | `{owner, since, limit}` | `{conversations: [{id, title, createdAt, updatedAt}]}`, most recently updated first. Limit defaults to 50 and is at most 500 |
| `POST /v1/conversations/get` | `{id, owner}` | `{id, title, createdAt, updatedAt, turns: [{role, text, crew, at}]}`. 404 for a non-owner |

## Memory

A scope is `{"scope": "moot"}`, `{"scope": "crew", "ref": "<crew>"}`, `{"scope": "person", "ref": "<principal>"}` or `{"scope": "trial", "ref": "<CrewFitness name>"}`. A crew is a DNS label. A trial scope is the memory of one [fitness trial](../crewfitnesssuite/#independent-trials): it starts empty, is erased when the trial ends, and is never the crew's own scope. It is owned by one crew, named by the optional `crew` member (`{"scope": "trial", "ref": "<CrewFitness name>", "crew": "<crew>"}`). An agent runtime leaves `crew` out and gets its own, and a request that names another crew's is refused with 403, so a runtime reaches the trials of its own crew only. The operator names the owner when it erases or exports a trial. The store keeps the owner as part of the scope's name, so the same CrewFitness name under two crews is two scopes, and a runtime that names another crew's CrewFitness reaches an empty scope of its own crew's and never the other crew's facts. A trial scope that names no owner, or a CrewFitness name that is not a DNS subdomain, is 400 or 403. Erasure, export and the audit entry (`scope.trial.<crew>.<name>`) work on a trial scope as on a crew scope, and an erased trial fact leaves the same forgotten record. See [Memory scopes](../moot-store/#memory-scopes).

An agent runtime's request that names a person (a person scope, or a `source.principal` on any fact) must carry the door's assertion for that person in the `X-Kubemoot-Person-Assertion` header, or it is refused with 403. The gateway and the operator authenticate people themselves and send none. The assertion lasts until the turn's deadline (at most 30 minutes from when the door signed it), so a long turn keeps its person memory and an ended turn's assertion is refused.

| Request | Body | Answer | Who |
|---------|------|--------|-----|
| `POST /v1/memory/write` | `{scope, fact: {id, text, attributes, vector, source: {conversationId, principal}}, mode}`. `mode` is optional: `add` fails with 409 when a live fact has the id, `edit` fails with 404 when none has, and each checks and writes in one atomic step; any other value is 400 | `{status, reason}` where status is `accepted`, `merged` (same id and text), `replaced` (same id, other text) or `rejected` | agent-runtime: its own crew, its own crew's trials, any person. operator: the Moot's and any crew's scope (an administrator's edit, which names the conversation `admin-edit`), never a person's. Nobody else writes the Moot's scope |
| `POST /v1/memory/delete` | `{scope, id}` | `{deleted}`: whether a fact of that id was in that scope, which is then removed with its links. A fact of another scope with the same id is untouched. A person's scope is refused (403) | operator (the Moot's and crews') |
| `POST /v1/memory/forgotten` | `{scope, ids}` (at most 5000 ids) | `{forgotten}`: the ids, of those asked about, that an erasure removed from that scope. A person's scope is refused (403). Answers only about ids the caller names | operator (the Moot's and crews') |
| `POST /v1/memory/recall` | `{scope, query: {text, vector, k}}` | `{hits: [{fact, score, relevant}]}` as [Recall](../moot-store/#recall) describes. `k` defaults to 5 and is at most 100 | agent-runtime: its own crew, its own crew's trials, the Moot, any person |
| `POST /v1/memory/promote` | `{crew}` | `{promoted}`. Moves a retiring crew's facts to the Moot, keeping their sources. A fact the Moot already holds keeps its text, and gains the sources only if its text is the same | operator |
| `POST /v1/memory/export` | `{scope}` (a person's scope is the gateway's alone, served to that person at `GET /api/v1/memory/person/export`) | `{facts: [{id, text, attributes, scope, createdAt, updatedAt, usedAt, expiresAt}]}` (`expiresAt` is absent for a fact that never expires), the scope's live facts, oldest first, with no sources and no vectors | gateway (any scope), operator (the Moot's, crews' and trials') |
| `POST /v1/memory/unembedded` | `{limit}` | `{pending: [{handle, text}]}`, facts with no vector, oldest first | operator |
| `POST /v1/memory/vector` | `{handle, vector}` | `{}`. 404 if the fact is gone | operator |

### Administrator's memory edits

The operator writes and deletes facts of the Moot's and a crew's scope for an administrator who asks through [the operator's memory API](../memory-api/). It uses `POST /v1/memory/write` (with the source conversation `admin-edit`, and the attributes `topic`, `key`, `learnedBy: administrator` and `writerKind: human`), `POST /v1/memory/delete`, `POST /v1/erase/scope` for a whole scope, and `POST /v1/audit/append` with the action `memory.write`, `memory.delete`, `memory.clear` or `memory.import` (the scope and the counts of an [import](../memory-api/#import)), the scope and the fact's id, and the asking person as a principal the store keeps only as a keyed hash. No component can edit a person's scope; that is the person's, through the door.

A fact is at most 8 KiB, an id at most 256 bytes, and it has at most 16 attributes (a key of at most 64 bytes, a value of at most 512). A vector must have the Moot's pinned dimension. A Moot or crew fact must carry `source.conversationId`. A source's `principal` is raw on the way in and is stored only as a keyed hash. The `fact` in an answer carries `id`, `text`, `attributes`, `scope` and the created, updated and used times. Its sources stay in the store: a runtime reads facts, and a conversation id or a person's hash would be a handle to correlate people across crews.

## Records

| Request | Body | Answer | Who |
|---------|------|--------|-----|
| `POST /v1/audit/append` | `{principal, action, objects}` | `{}`. Content-free: an action name such as `crew.form` and ids, checked before it is written (400 otherwise), because audit cannot be erased | gateway, operator |
| `POST /v1/audit/list` | `{principal, action, since, limit}` | `{entries: [{at, principalHash, action, objects}]}`, newest first | operator |
| `POST /v1/fitness/append` | `{runId, crew, suite, scenario, score, at}` | `{inserted}`. Idempotent on (crew, run, scenario) | operator |
| `POST /v1/fitness/history` | `{crew, scenario, since, limit}` | `{scores: [...]}`, newest first | operator |

There is no request to change or delete an audit entry.

## Erasure

| Request | Body | Answer | Who |
|---------|------|--------|-----|
| `POST /v1/erase/conversation` | `{id}` | `{conversations, facts, sourcesDropped}` | gateway, operator |
| `POST /v1/erase/principal` | `{principal}` | `{conversations, facts, sourcesDropped}` | gateway, operator |
| `POST /v1/erase/scope` | `{scope}` | `{conversations, facts, sourcesDropped}`. Deletes every fact of one scope, whatever its sources. `facts` is how many | gateway (any scope), operator (the Moot's, crews' and trials') |

Every fact an erasure removes, by conversation, by person, by scope or by id (`POST /v1/memory/delete`), leaves a [forgotten record](../moot-store/#erasure): a keyed hash of its scope and identifier and the time, and nothing of the fact. `POST /v1/memory/write` rejects a fact whose identifier the scope has a record for, with `status: rejected` and `reason: forgotten`, and the operator's import reports the memory as refused with the reason `forgotten`. Eviction, expiry and promotion leave no record.

Erasing a scope deletes by the scope's prefix and follows no source into another scope. `facts` counts the facts deleted because no source remained, and `sourcesDropped` the links removed from facts that survive. Both write one audit entry. They are idempotent: a retry finishes an erasure that failed half way.

The `conversationId` a fact carries is whatever id the caller wrote. The agent runtime writes the discussion thread id, so a conversation is erased by the ids the gateway used when it recorded the facts.

## Conformance suite

The API is the seam that makes the store replaceable, so the same checks run over HTTP against any store URL: the Go package `moot-store/conformance`. It covers probes and capabilities, each component's operations, crew confinement and promotion, write statuses and modes, the data rule, recall, person scopes and the door's assertion, export per scope, erasure by conversation, person and scope, the forgotten record, conversations, audit, fitness history, trial scopes and the rules for a bad request. Each check is a sub-test, so a failure names the clause it breaks. A replacement or adopted memory service proves it works with Kubemoot by passing it.

Kubemoot runs the suite on each backend: the NATS store in the short tier (`moot-store/conformance`) and the PostgreSQL store in the medium tier (`TestAPIConformance` in `internal/pgstore`, which starts pgvector with testcontainers). `TestSuiteRejectsBrokenStores` proves the suite can fail: twenty stores, each wrong in one way (a refusal that became a success, an erasure that erased nothing, an erased id that can be written again, an export that carries sources, an error that echoes the request), each held to the check meant to catch it. The mutants prove each check can fail, not that the suite finds a bug in a backend.

To run it against a store that is already running, register four callers in it (an agent runtime for each of two crews, the gateway and the operator) and set:

| Variable | Meaning |
|----------|---------|
| `KUBEMOOT_CONFORMANCE_STORE_URL` | The store's base URL |
| `KUBEMOOT_CONFORMANCE_CREW_A`, `KUBEMOOT_CONFORMANCE_CREW_A_TOKEN` | The first crew and its runtime's token |
| `KUBEMOOT_CONFORMANCE_CREW_B`, `KUBEMOOT_CONFORMANCE_CREW_B_TOKEN` | The second crew and its runtime's token |
| `KUBEMOOT_CONFORMANCE_GATEWAY_TOKEN`, `KUBEMOOT_CONFORMANCE_OPERATOR_TOKEN` | The Moot-wide components' tokens |
| `KUBEMOOT_CONFORMANCE_ASSERTION_URL` | Optional. A service that answers `GET <url>?principal=<id>` with the door's assertion for that person. Without it the checks that need an assertion are skipped |

Then run `go test -run TestEndpoint ./conformance/` in `moot-store`. The checks that keep people data need the store's `people` switch on (they are skipped when `GET /v1/capabilities` says it is off). Every check names what it writes with an id of its own and starts from empty scopes for the two crews, so a store that holds earlier data is fine; the suite does erase the two named crews' scopes, so give it crews that hold nothing you need.
