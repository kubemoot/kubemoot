---
title: "Memory API"
description: "The operator's API for a Moot's and a crew's memory: export in the Open Memory Protocol format, and write, delete and clear for an administrator. The routes, their request shapes, who may call them, and what is recorded."
weight: 14
---

The operator serves a crew's and a Moot's memory to people who administer them: kmctl, the dashboard and CrewForge call these routes. The facts themselves live in the [Moot store](../moot-store/); the operator is the gate. Every route checks the caller's own token and authorizes it with a SubjectAccessReview before it asks the store anything.

A person's own memory is not served here. It belongs to the person, who exports it, and erases it, through the Moot's door (`GET /api/v1/memory/person/export` and `DELETE /api/v1/discussions/<crew>/memory/person`), which has authenticated them. Every route below refuses `scope=person` with 400 and says so.

## Two ways to call it

**Through the Kubernetes API server (kmctl).** The routes are an aggregated API, `reports.kubemoot.ai/v1alpha1`. It is served when the operator chart sets `reportsAPI.enabled: true` (off by default; see [the aggregated report API](../../operating/dashboard/#the-aggregated-report-api)). The API server forwards the caller as the person who made the request, so RBAC decides. A caller needs a rule on the aggregated resource too (the chart's ClusterRole `<release>-kubemoot-operator-reports-api` ships it, bound to `system:authenticated` by default) and then the operator's own check below.

| Route | Aggregated path under `/apis/reports.kubemoot.ai/v1alpha1` |
|-------|--------------------------------------------------------|
| Export | `GET /namespaces/{namespace}/crews/{crew}/memory-export` |
| Write | `PUT /namespaces/{namespace}/crews/{crew}/memory/{topic}/{key}` |
| Delete one fact | `DELETE /namespaces/{namespace}/crews/{crew}/memory/{topic}/{key}` |
| Clear a scope | `DELETE /namespaces/{namespace}/crews/{crew}/memory` |

**On the operator's report service (the dashboard).** The same handlers answer on the plain path with a bearer token: `GET /memory-export/{namespace}/{crew}`, `PUT` and `DELETE /memory/{namespace}/{crew}/facts/{topic}/{key}`, and `DELETE /memory/{namespace}/{crew}`.

`{crew}` is always the crew's name, also for the Moot's scope (it names the crew the request came through and must be a valid crew name). The scope is the query parameter `scope=crew` (the default) or `scope=moot`.

## Authorization

| Route | The caller must be allowed to |
|-------|-------------------------------|
| Export | `get` the Crew `{crew}` in `{namespace}` |
| Write, delete, clear, `scope=crew` | `update` the Crew `{crew}` in `{namespace}` |
| Write, delete, clear, `scope=moot` | `update` the Moot `moot` in `{namespace}` |

A request with no valid token is refused with 401, one without the access with 403, and a failed review with 503. An edit is stricter than an export because it changes what every agent of the scope recalls.

## Export

`GET .../memory-export?scope=crew|moot[&report=true]`

Answers a zip in the [Open Memory Protocol](https://the-ai-disclosures-project.github.io/Open-Memory-Protocol/) (OMPI) interchange format, working spec v0.6: `manifest.json` and one JSON memory object per fact under `memories/`. With `report=true` it answers JSON that says what the export holds and what it left out, never a fact's text: `{namespace, scope, crew, memories, leftOut: [{key, reason}]}`.

Each memory object carries `identifier` (a stable UUID of the fact's scope, topic and key), `media_type`, `body`, `created_at`, `updated_at`, `scope` (`crew:<namespace>/<crew>` or `moot:<namespace>`), `provenance` (the writer by a pseudonymous id: an agent by its name, `administrator` for a hand edit) and `valid_until` where the fact expires. The export is always screened: a fact whose topic, key or value looks like a credential is left out and listed, and `allowUnscreened` is refused with 400 (use `kmctl`, which runs with your own credentials). An export of a person's scope is the door's, for that person.

The export is pinned to the spec version by tests: every object and the manifest is checked against a schema derived from the spec's field table, and the spec's own examples are fixtures, so the feature cannot be broken or removed without a failing test.

## Write

`PUT .../memory/{topic}/{key}?scope=crew|moot[&mode=add|edit]`

```json
{"text": "RTX 5090, 32 GiB", "attributes": {"note": "rack 2"}}
```

Adds the fact `{topic}/{key}` or replaces the one that has it. `topic` and `key` are 1 to 64 letters, digits, dots, hyphens or underscores, starting with a letter or digit. `text` is required, and the request is at most 64 KiB; the store limits a fact to 8 KiB and refuses a larger one (422). `attributes` are extra labels; `topic`, `key` and `learnedBy` are set by the operator (`learnedBy` is `administrator`), so an administrator's edit is never taken for an agent's.

`mode=add` answers 409 when the fact exists and `mode=edit` answers 404 when it does not, and neither writes then. With no mode a write adds or replaces.

Answers `{"status": "accepted|merged|replaced", "reason": ""}`: `accepted` for a new fact, `merged` when the text was the same, `replaced` when it was not. A fact the store's data rule refuses (a credential) answers 422 with the reason.

## Delete one fact

`DELETE .../memory/{topic}/{key}?scope=crew|moot`

Answers `{"deleted": true}`, or 404 when there is no such fact.

## Clear a scope

`DELETE .../memory?scope=crew|moot`

Deletes every fact of the one scope, whatever its sources, and answers `{"facts": n}`. It cannot be undone: export first to keep a copy. It never reaches another scope.

## What is recorded

Each write, delete and clear that changed something is recorded in the store's content-free audit trail with the action (`memory.write`, `memory.delete`, `memory.clear`), the scope (`scope.crew.<crew>` or `scope.moot`), the fact's id for a write or a delete, and the asking person as a principal the store keeps only as a keyed hash. Never a fact's text. A refused or unchanged request records nothing. If the record cannot be written the answer is 502 `the change was made but could not be recorded`, so the gap is visible.

Other answers: 400 for a bad name, scope, mode or body; 502 when the store cannot be reached (the cause is logged redacted and never sent); 503 when no store serves the namespace.
