---
title: "Memory API"
description: "The operator's API for a Moot's and a crew's memory: export and import in the Open Memory Protocol format, and write, delete and clear for an administrator. The routes, their request shapes, who may call them, and what is recorded."
weight: 14
---

The operator serves a crew's and a Moot's memory to people who administer them: kmoot, the dashboard and CrewForge call these routes. The facts themselves live in the [Moot store](../moot-store/); the operator is the gate. Every route checks the caller's own token and authorizes it with a SubjectAccessReview before it asks the store anything.

A person's own memory is not served here. It belongs to the person, who exports it, and erases it, through the Moot's door (`GET /api/v1/memory/person/export` and `DELETE /api/v1/discussions/<crew>/memory/person`), which has authenticated them. Every route below refuses `scope=person` with 400 and says so.

## Two ways to call it

**Through the Kubernetes API server (kmoot).** The routes are an aggregated API, `reports.kubemoot.ai/v1alpha1`. It is served when the operator chart sets `reportsAPI.enabled: true` (off by default; see [the aggregated report API](../../operating/dashboard/#the-aggregated-report-api)). The API server forwards the caller as the person who made the request, so RBAC decides. A caller needs a rule on the aggregated resource too (the chart's ClusterRole `<release>-kubemoot-operator-reports-api` ships it, bound to `system:authenticated` by default) and then the operator's own check below.

| Route | Aggregated path under `/apis/reports.kubemoot.ai/v1alpha1` |
|-------|--------------------------------------------------------|
| Export | `GET /namespaces/{namespace}/crews/{crew}/memory-export` |
| Import | `POST /namespaces/{namespace}/crews/{crew}/memory-import` |
| Write | `PUT /namespaces/{namespace}/crews/{crew}/memory/{topic}/{key}` |
| Delete one fact | `DELETE /namespaces/{namespace}/crews/{crew}/memory/{topic}/{key}` |
| Clear a scope | `DELETE /namespaces/{namespace}/crews/{crew}/memory` |

**On the operator's report service (the dashboard).** The same handlers answer on the plain path with a bearer token: `GET /memory-export/{namespace}/{crew}`, `PUT` and `DELETE /memory/{namespace}/{crew}/facts/{topic}/{key}`, and `DELETE /memory/{namespace}/{crew}`, and `POST /memory-import/{namespace}/{crew}`.

`{crew}` is the crew's name, also for the Moot's scope on these routes (it names the crew the request came through and must be a valid crew name). The scope is the query parameter `scope=crew` (the default) or `scope=moot`. A Moot with no crews has no crew to name: it has its own routes, below.

### A Moot with no crews

The Moot's memory outlives every crew, so it is reachable by the Moot's namespace alone, with no crew in the path. The same handlers answer, on the same listeners, behind the same gate: a bearer token checked by TokenReview on the report service, or the caller the API server forwarded on the aggregated API, then a SubjectAccessReview. No new listener and no port: nothing here trusts a caller's network position. The scope is always the Moot's: a `scope` parameter may only repeat `moot`, and `scope=crew` or `scope=person` answers 400, so these routes never reach a crew's or a person's memory.

| Operation | Report service | Aggregated path under `/apis/reports.kubemoot.ai/v1alpha1` | Access checked |
|-----------|----------------|-------------------------------------------------------------|----------------|
| Export | `GET /moot-memory-export/{namespace}` | `GET /namespaces/{namespace}/moot-memory-export` | `get` Crews in `{namespace}`: the right that makes the Moot theirs in the Moot list, since a Moot with no crews has no Crew to get by name |
| Import | `POST /moot-memory-import/{namespace}` | `POST /namespaces/{namespace}/moot-memory-import` | `update` the one Moot that owns `{namespace}`, by name |
| Write | `PUT /moot-memory/{namespace}/facts/{topic}/{key}` | `PUT /namespaces/{namespace}/moot-memory/{topic}/{key}` | the same |
| Delete one fact | `DELETE /moot-memory/{namespace}/facts/{topic}/{key}` | `DELETE /namespaces/{namespace}/moot-memory/{topic}/{key}` | the same |
| Clear | `DELETE /moot-memory/{namespace}` | `DELETE /namespaces/{namespace}/moot-memory` | the same |

The query parameters, bodies, answers, receipts and audit entries are the crew routes' (`report=true`, `dryRun`, `mode`, and the rest). A namespace that no Moot owns answers 404 only to a caller who passed the access check, so an anonymous caller learns nothing about which namespaces hold a Moot; a Moot whose owner cannot be read answers 503. A client that renames a Moot with no crews exports with the first route, imports into the new Moot's with the second once that Moot is Ready, compares the counts of the receipt with the export's `memories`, and only then deletes the old Moot.

**Kubernetes verbs.** `moot-memory` is a namespaced resource with no stored objects, so discovery lists only `update` for it, and deleting a namespace never involves this API. The `DELETE` calls above are served. To clear the Moot's memory, send the `DELETE` on `.../moot-memory` with no body; the API server authorizes it as `deletecollection`, which the chart's ClusterRole grants. A `DELETE` there with any body, such as the `DeleteOptions` of a client library's `DeleteCollection` call, answers 405 for every caller.

The API server reads `.../moot-memory/{topic}/{key}` as the subresource `moot-memory/{key}`, which the chart's ClusterRole does not name. Writing or deleting a single Moot fact through the aggregated API therefore needs wider RBAC rights; the report service routes need no such rule.

## Authorization

| Route | The caller must be allowed to |
|-------|-------------------------------|
| Export | `get` the Crew `{crew}` in `{namespace}` |
| Write, delete, clear, import, `scope=crew` | `update` the Crew `{crew}` in `{namespace}` |
| Write, delete, clear, import, `scope=moot` | `update` the one cluster-scoped Moot that owns `{namespace}`, by its name (the "Moot owner" role grants it) |

A request with no valid token is refused with 401, one without the access with 403, and a failed review with 503. An edit or an import is stricter than an export because it changes what every agent of the scope recalls.

## Export

`GET .../memory-export?scope=crew|moot[&report=true]`

Answers a zip in the [Open Memory Protocol](https://the-ai-disclosures-project.github.io/Open-Memory-Protocol/) (OMPI) interchange format, working spec v0.6: `manifest.json` and one JSON memory object per fact under `memories/`. With `report=true` it answers JSON that says what the export holds and what it left out, never a fact's text: `{namespace, scope, crew, memories, leftOut: [{key, reason}]}`.

Each memory object carries `identifier` (a stable UUID of the fact's scope, topic and key), `media_type`, `body`, `created_at`, `updated_at`, `scope` (`crew:<namespace>/<crew>` or `moot:<namespace>`), `provenance` (the writer by a pseudonymous id: an agent by its name, `administrator` for a hand edit; the kind is `human` only for a fact the operator marked as a person's hand edit with the label `writerKind: human`, never because of a name, so an agent that happens to be called `administrator` is still exported as an agent) and `valid_until` where the fact expires. The export is always screened: a fact whose topic, key or value looks like a credential is left out and listed, and `allowUnscreened` is refused with 400 (use `kubectl kmoot`, which runs with your own credentials). An export of a person's scope is the door's, for that person.

The export is pinned to the spec version by tests: every object and the manifest is checked against a schema derived from the spec's field table, and the spec's own examples are fixtures, so the feature cannot be broken or removed without a failing test.

## Import

`POST .../memory-import?scope=crew|moot[&dryRun=true|false]`

Takes an [Open Memory Protocol](https://the-ai-disclosures-project.github.io/Open-Memory-Protocol/) (OMPI) export in the request body, at most 16 MiB: the zip the export route answers (`manifest.json` and `memories/*.json`; a Markdown projection is ignored), or JSON (`{"manifest": {...}, "memories": [...]}`, an array of memory objects, one memory object, or a manifest alone). It reads the spec version the export writes, v0.6, and the v0.5 the spec's own manifest example still carries, and refuses any other `protocol_version` with 422. A body that is not an export is 400 and one above the limits (16 MiB, 32 MiB unpacked, 5000 objects, the most a scope keeps) is 413. A person's scope is refused with 400, as on every route here: a person imports their own memory through the Moot's door, which has authenticated them.

Each object is judged on its own, and the answer is a receipt (OMPI section 3.5.4):

```json
{"namespace": "team", "scope": "crew", "crew": "pilot", "dryRun": false, "protocolVersion": "0.6",
 "counts": {"accepted": 2, "merged": 1, "replaced": 0, "refused": 1, "tombstones": 1},
 "results": [{"identifier": "9b2e...", "status": "accepted"},
             {"identifier": "7c1a...", "status": "refused", "reason": "forgotten: a tombstone in this import says it was forgotten, and a forgotten memory is not restored"}]}
```

| Status | Meaning |
|--------|---------|
| `accepted` | A new fact of the scope |
| `merged` | The scope already holds a fact with the same topic, key and text; nothing is written |
| `replaced` | The scope held that topic and key with other text, and the imported text now replaces it |
| `refused` | Not imported, with the reason: `invalid` (a required field of the spec is missing or wrong: `identifier`, `media_type`, `created_at`, `body`), `forgotten` (a tombstone below, or an erasure the store remembers), `credential`, `people`, `scope`, `media_type`, `body`, `expired` or `duplicate`, or the store's own refusal |

A reason never repeats a fact's text. The rules an object meets, in order:

- **Required fields.** Every memory object is checked against the same schema the export is checked against.
- **Forgotten stays forgotten.** A tombstone is an object with `stub: true` and `forgotten_at` (a date-time) and the identifier it forgets and no content. Any object of the same import with that identifier is refused, wherever it appears, because a receiver must not restore forgotten content from an older copy (spec section 3.3.6). Tombstones are counted and never written. The store also keeps a content-free forgotten record of every fact an erasure removed from the scope (by conversation, by person, by scope or by id), and the import asks it, in a dry run and in a real one: an archive taken before the erasure restores nothing, and each such memory is reported as `refused` with the reason `forgotten`, never with its text. An archive does not need to carry a tombstone for that. The records are per scope, and rotating the Moot's hash key makes them unmatchable ([the store](../moot-store/#erasure)).
- **The Moot's data rule.** A person named as a contributor (a `human` provenance entry other than `administrator`) is refused while the Moot keeps nothing about people (`spec.memory.personScope.enabled` off), as the store refuses a fact that names a person as its source. A text, topic or key that looks like a credential is refused (spec section 3.5.6), as are a body that is not text, a `person:` scope tag, an empty body, one above 8 KiB, and a `valid_until` that has passed. The store applies its own rule again when it writes.
- **Names.** An object that carries Kubemoot's own `x-kubemoot` topic and key (an export of Kubemoot's) is kept under them. Any other object becomes the fact `imported/<identifier>` (the identifier is hashed when it is not a valid name), with the origin's identifier kept in the label `ompiIdentifier`. Importing the same file twice therefore changes nothing: retries never duplicate (section 3.5.4).
- **Provenance is a claim.** An imported fact is written by the administrator who imports it, as an edit is (`learnedBy` is `administrator` and `writerKind` is `human`), so an import is never taken for an agent's own memory. Who the origin says wrote it is kept apart in the label `importedWriter`, the first `authored` contributor or the first one, as a pseudonymous id: an agent or a system by its id, the `administrator` role as it is, and a person only as `person-` and a hash of their id, never a name (section 3.5.7). Every imported fact carries the label `imported: ompi`. The expiry (`valid_until`) is not carried: the store's own time to live applies from the import.
- **References.** `links` and `evidence` are not carried, because the Moot's store has no place for them, and a reference that points at nothing never refuses a memory (section 3.5.5). An identifier is echoed in the receipt only when it is short and holds no credential; otherwise the receipt names the object by its place in the import.

`dryRun=true` reads the scope and reports what an import would do, and writes and records nothing. A real import writes one fact at a time, stops at the first failure of the store (502) and leaves what was written; the same import completes the rest.

Export then import into an empty scope gives the same facts, with the same topics, keys and texts (and the origin's writers in `importedWriter`). Tests with fixtures from the spec pin that to v0.6.

## Write

`PUT .../memory/{topic}/{key}?scope=crew|moot[&mode=add|edit]`

```json
{"text": "RTX 5090, 32 GiB", "attributes": {"note": "rack 2"}}
```

Adds the fact `{topic}/{key}` or replaces the one that has it. `topic` and `key` are 1 to 64 letters, digits, dots, hyphens or underscores, starting with a letter or digit. `text` is required, and the request is at most 64 KiB; the store limits a fact to 8 KiB and refuses a larger one (422). `attributes` are extra labels; `topic`, `key`, `learnedBy` and `writerKind` are set by the operator (`learnedBy` is `administrator`, `writerKind` is `human`) and win over any label in the body, so an administrator's edit is never taken for an agent's. A crew's memory is written only while the Crew exists and is not being deleted: a write or an import into the scope of a Crew that is not there answers 404, whatever the caller may update. The Crew is read from the API server, so one created a moment ago is found. The check is not atomic with the write: a write that passes it just before the Crew is deleted can land after the crew's facts were retired. The Crew's finalizer therefore erases the crew's scope once more as its last step, after the agents and the bus assets are gone, so such a write leaves nothing behind. Deleting a fact or clearing a scope stays allowed, so a stale scope can be cleaned.

`mode=add` answers 409 when the fact exists and `mode=edit` answers 404 when it does not, and neither writes then. The store checks the mode and writes in one atomic step, so of a concurrent add and edit of one fact only one can win. With no mode a write adds or replaces.

Answers `{"status": "accepted|merged|replaced", "reason": ""}`: `accepted` for a new fact, `merged` when the text was the same, `replaced` when it was not. A fact the store's data rule refuses (a credential) answers 422 with the reason.

## Delete one fact

`DELETE .../memory/{topic}/{key}?scope=crew|moot`

Answers `{"deleted": true}`, or 404 when there is no such fact.

## Clear a scope

`DELETE .../memory?scope=crew|moot`

Deletes every fact of the one scope, whatever its sources, and answers `{"facts": n}`. It cannot be undone: export first to keep a copy. It never reaches another scope.

## What is recorded

Each write, delete and clear that changed something is recorded in the store's content-free audit trail with the action (`memory.write`, `memory.delete`, `memory.clear`, `memory.import`), the scope (`scope.crew.<crew>` or `scope.moot`), the fact's id for a write or a delete (for an import, the counts as `count.accepted.N` and the like), and the asking person as a principal the store keeps only as a keyed hash. Never a fact's text. A refused or unchanged request, and a dry run, records nothing. If the record cannot be written the answer is 502 `the change was made but could not be recorded`, so the gap is visible.

Other answers: 400 for a bad name, scope, mode or body; 502 when the store cannot be reached (the cause is logged redacted and never sent); 503 when no store serves the namespace.
