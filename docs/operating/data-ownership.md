---
title: "Data Ownership"
description: "NATS is where Kubemoot's data lives and where you, the installer, own it: every store Kubemoot creates, what it can hold, how long it is kept, how to encrypt it, and the other places data appears."
weight: 5
---

NATS is where data ownership happens in Kubemoot. Every question a person asks, every answer, every tool result and every fact a crew learns passes through or rests in NATS JetStream. Kubemoot runs on your cluster, so you are the one who keeps people's data, or does not keep it. The Kubemoot project does not hold it, and Kubemoot sends none of it anywhere.

You decide:

- what is kept, and for how long;
- whether crews remember facts and keep earlier turns of a conversation at all;
- where the NATS disks live, whether they are encrypted, and where backups go;
- how you answer a person who asks for their data to be erased.

Kubemoot gives you the switches for each of these. It does not make the decisions for you, and it does not make an install compliant with any law or standard. It gives you what you need to meet your own obligations. This page lists what exists and how to change it. For how retention policies work, see [Data retention and limits](../data-retention/).

## Facts about a person are off until you turn them on

A crew's memory has two scopes (see [the Crew reference](../../reference/crew/#two-scopes-the-crews-facts-and-a-persons)). **Crew scope** holds facts about the cluster and the domain, such as label mappings, and every turn of the crew recalls them. **Person scope** holds facts about the person asking: preferences, projects, how they like answers. Kubemoot keeps none of those by default. You opt in per crew with `spec.memory.personScope.enabled: true`, and from then on the crew keeps them for the verified people it talks to, for `personScope.retention` (30 days unless you set it). Keeping them is then your decision and your responsibility, like the NATS disks.

What is stored: the fact's text, which agent wrote it, when, and the thread it was learned in, under a key that holds the person's id (the keyed hash the door gave the person). The person's name, their subject at your identity provider and their token are never stored. A fact is recalled only into that person's own conversations. If you turn the opt-in off, the operator deletes every person's facts for the crew on its next reconcile.

## The Moot store keeps the durable data, behind rules

The [Moot store](../../reference/moot-store/) is the service that will hold a Moot's conversations, memory and records. It enforces the data rule in one place: nothing about people is kept unless you opt in, project facts are kept and never a credential, and audit holds no text. Its erasure rules are the ones to give a person who asks:

- Everything about a person is linked to them by a keyed hash, never by their name or subject. The key is yours (a Secret), and losing or rotating it ends the link and with it erasure by person.
- Erasing a person removes their conversations, their person facts and every fact only they produced, even after the 24 hour window and even after a crew promoted the fact to the Moot.
- A fact two people produced stays, with the erased person's link removed. Its text may still carry their words if a model wrote them in.
- A fact with no recorded source cannot be erased by person or by conversation. Erasing its whole scope reaches it.
- A scope can be erased or exported on its own: the Moot's memory, one crew's, or one person's. A retiring crew's facts are promoted to the Moot first, and nothing kept about a person is promoted. See [Memory scopes](../../reference/moot-store/#memory-scopes).
- Audit keeps the keyed hash of an erased person, with an action and ids and no content.

## Every store Kubemoot creates

The operator creates the stores below in each namespace's NATS account (the first group, one set for each crew, named `<kind>_<crew>`) and in the `KUBEMOOT` account (the cluster-wide group), and brings an existing store to these limits on every reconcile. A crew's own stores are removed with the crew, and a namespace's account with the namespace ([the bus](../bus-accounts/)). A KV bucket or object store that reaches its size limit refuses new writes until entries expire; a stream drops its oldest messages. "People's data" means questions, answers, tool output, or notes and facts derived from them. "System learning" means state about models, servers and crews, with no question text.

### Streams

| Stream | What it holds | Can it hold people's data | Default retention and size limit | Setting that changes it |
|--------|---------------|---------------------------|----------------------------------|-------------------------|
| `KUBEMOOT_DISCUSS_<crew>` | Every message of every discussion: the question, each agent's finding and reason, the synthesis, the closing receipt. The thread's first message carries the asking principal: its id, and a user-name label only on a crew that exposes the caller to its agents (erased with the conversation) | Yes | 24 hours, 5000 messages, 1 GiB | Chart values `nats.streams.discuss.maxAge`, `maxMessages`, `maxBytes` (`-1` for no limit); a crew may shorten it with `retention.other.window` |
| `KUBEMOOT_COORDINATOR_<crew>` | Each coordinator's decision log per thread, including the question, the brief and the synthesis | Yes | 24 hours, 100000 messages, 512 per thread, 256 MiB | Chart value `coordinator.eventLog` (`false` leaves it empty; it also turns off coordinator resume); a crew may shorten it with `retention.other.window`; the limits are in the bootstrap job |
| `KUBEMOOT_REQUEST_<crew>` | Questions waiting for a crew to pick them up, with the requester's time zone and local time, and the asking principal (its id; also a user-name label on a crew that exposes the caller to its agents). A work queue: a question is removed once a crew takes it | Yes | 24 hours, 1000 messages, 64 MiB | A crew may shorten it with `retention.other.window`; the limits are in the bootstrap job |
| `KUBEMOOT_CHAT` | Direct chat exchanges: the question cut to 500 characters, the answer cut to 2000 | Yes | 168 hours, 5000 messages, 64 MiB | The operator sets the limits |
| `KUBEMOOT_OPERATOR` | Onboarding progress of MCP servers | No, system learning | 168 hours, 10000 messages, 64 MiB | The operator sets the limits |
| `KUBEMOOT_CHRONICLE` | MCP server verdicts and trials | No, system learning | 720 hours, 10000 messages, 128 MiB | The operator sets the limits |
| `KUBEMOOT_QUALITY` | Reserved for quality events; nothing writes to it today | No | 720 hours, 10000 messages, 16 MiB | The operator sets the limits |

### KV buckets

| Bucket | What it holds | Can it hold people's data | Default retention and size limit | Setting that changes it |
|--------|---------------|---------------------------|----------------------------------|-------------------------|
| `kubemoot_conversation_owners` | Who owns each conversation: an owner id, one record per conversation of the namespace, however many crews answered it. Only the door and the operator reach it | Yes, an owner id | Removed when no crew holds the conversation's history any longer; 8 MiB | The operator sets the limits |
| `kubemoot_conversations_<crew>` | Earlier turns of each conversation (question and answer per turn), for follow-up questions | Yes | A crew keeps a conversation 30 days after its last turn; the bucket's own 5 year expiry is a backstop; 256 MiB | Crew `retention.conversations.window` and `retention.purgeUnused` |
| `kubemoot_crew_memory_<crew>` | Facts a crew learned, written by a model from conversations and tool results. Crew-scope facts are about the cluster and the domain. Person-scope facts are about one person and exist only when you opt in | Yes, derived | A crew removes a fact not written or recalled for 90 days; at most 5000 facts per crew; a person-scope fact is removed 30 days after it was last written, at most 200 per person; the bucket has no expiry of its own; 64 MiB | Crew `retention.memory.purgeUnused` (`never` keeps facts), `retention.purgeUnused`, `memory.maxFacts`, `memory.enabled` (`false` turns memory off), `memory.personScope.enabled` (default `false`) and `memory.personScope.retention` |
| `kubemoot_scheduled_<crew>` | Reminders and follow-ups an agent scheduled, with their text; a record is deleted when it fires | Yes | No record outlives 5 years; 16 MiB | The operator sets the limits |
| `kubemoot_scheduler_performance` | What the scheduler observed per model server, model and agent | No, system learning | No expiry; removed when its ModelServer is deleted; 64 MiB | The operator sets the limits |
| `kubemoot_model_quality` | How often each model build did each kind of work right, from fitness runs; kept by build, never by server | No, system learning | No expiry; 16 MiB | The operator sets the limits |
| `kubemoot_model_calibration` | What each model build was measured to cost (load time, generation and prompt speed) on each class of accelerator; kept by build and class, never by server | No, system learning | No expiry; 4 MiB | The operator sets the limits |
| `kubemoot_crew_resumes_<crew>` | What each crew's agents and skills offer | No, system learning | Deleted with its Crew; 64 MiB | The operator sets the limits |
| `kubemoot_server_state` | A ModelServer's probed capacity | No, system learning | Deleted with its ModelServer; 4 MiB | The operator sets the limits |
| `kubemoot_latency_<crew>` | Evaluation latencies per server | No, system learning | No expiry; 1 MiB | The operator sets the limits |
| `kubemoot_model_demand` | Which models crews wait for or used recently | No, system learning | 6 hours; 8 MiB | The operator sets the limits |
| `kubemoot_server_tickets` | Per-call reservations of accelerator memory | No, system learning | 10 minutes; 4 MiB | The operator sets the limits |
| `kubemoot_agent_state_<crew>` | Agent heartbeats | No | 300 seconds; 8 MiB | The operator sets the limits |
| `kubemoot_coordinator_leases_<crew>` | Which coordinator owns a thread (created only with `coordinator.lease`) | No | 15 seconds; 1 MiB | The operator sets the limits |
| `kubemoot_liaison_door` | The door's single-use marks, sealed: which codes and refresh tokens it has seen (created by the liaison, only when `liaison.state.backend` is `nats`) | No: an opaque id and an expiry | Each mark lasts until its code or sign-in would have expired; the bucket's backstop is the longer of a sign-in's absolute life and the 30 day refresh idle life, plus an hour | Chart value `liaison.state.backend`, `liaison.signIn.identity.refreshMaxHours` |
| `kubemoot_liaison_accounts` | A person's connected accounts, sealed (created by the liaison, only when `liaison.connectedAccounts.enabled` and the `nats` backend) | Yes: a token for a service as that person | 30 days unused; never longer than the service's own lifetime; the bucket's backstop is 30 days and an hour | Chart values `liaison.connectedAccounts.*` |
| `kubemoot_placement_leader` | The placement service's leader lease | No | `placementService.leaseSeconds` (15 seconds); 1 MiB | Chart value `placementService.leaseSeconds` |

### Object stores

| Object store | What it holds | Can it hold people's data | Default retention and size limit | Setting that changes it |
|--------------|---------------|---------------------------|----------------------------------|-------------------------|
| `kubemoot_workspace_<crew>` | Tool results and contributions agents spill during a thread, stored as the tool returned them | Yes: a tool can return anything | Deleted when the thread closes; 48 hours is the backstop; 2 GiB | Chart value `nats.stores.workspace.maxBytes`; the 48 hour age is in the bootstrap job |
| `kubemoot_fitness_artifacts_<crew>` | Fitness result spreadsheets and per-iteration transcripts | Test questions written by the crew's author; people's questions only if a suite replays real ones | 168 hours; 1 GiB | Chart values `nats.stores.fitnessArtifacts.maxAge` and `maxBytes`; a suite's `spec.artifactRetention` applies only when the suite creates the store first |

The [dashboard's NATS page](../dashboard/#nats) shows each of these stores live, with its use against its limit and each crew's share. Its list of stores, what each holds and whether it can hold people's data is one file in the dashboard that a test holds to these tables, so a change here is made in that file too.

A limit marked "in the bootstrap job" lives in `templates/nats-streams-job.yaml` of the operator chart and has no chart value. To change one, edit that template and upgrade, or alter the stream or bucket with the `nats` command line after the install; the next upgrade restores the chart's limit.

## What keeps people's data by default, and for how long

With no settings changed:

- **Conversations: 30 days** after the last turn, kept per crew so a follow-up question can see the earlier turns.
- **Crew memory: facts unused for 90 days are removed.** Memory is on for every crew. A fact is text a model wrote from a conversation or a tool result, and it is not screened on write.
- **Discussion messages: 24 hours**, up to 5000 messages and 1 GiB, shared by all crews. The coordinator's log and queued questions follow the same 24 hours; direct chat keeps its shortened exchanges for 168 hours.
- **Tool results in the workspace:** until the thread closes, and never past 48 hours.
- **Reminders:** until they fire.

### Shorten, extend or turn off

- **One crew's conversations and memory.** Set `spec.retention` on the Crew. A shorter `retention.conversations.window` keeps less; `retention.memory.purgeUnused` shortens or, set to `never`, extends how long facts live; `memory.enabled: false` stops the crew learning and recalling facts. A crew's policy can shorten what a shared stream keeps and never extend it past the stream's own limit. See [the Crew reference](../../reference/crew/#retention).
- **The discussion stream.** Set `nats.streams.discuss.maxAge`, `maxMessages` and `maxBytes` in the chart values and upgrade. A shorter `maxAge` keeps people's questions for less time, and the stream still has to hold a thread's messages for as long as a restarted coordinator needs to resume it.
- **The coordinator's log.** Set `coordinator.eventLog: false` to stop writing the second copy of each thread. A coordinator then cannot resume a thread after a restart.
- **The workspace and fitness artifacts.** Set `nats.stores.workspace.maxBytes`, `nats.stores.fitnessArtifacts.maxAge` and `nats.stores.fitnessArtifacts.maxBytes`.
- **Everything else.** Edit the limit in the bootstrap job as described above.

To keep nothing of a person's conversation beyond the thread, set `memory.enabled: false` on the crew, give `retention.conversations.window` a short value, and shorten the streams as above. Each store still holds data for its own age before it expires.

## Taking a conversation away

A person can take away everything Kubemoot still holds about a conversation as one zip. The operator builds it on request from the stores, sends it as it builds it, and keeps no copy. It follows the same pattern as the crew memory export: the operator's report service answers `GET /conversation-export/{namespace}/{crew}?id=<conversationId>`, behind the same bearer token check (a TokenReview, then a SubjectAccessReview that the caller may `get` the Crew). On a crew that accepts a service's token for its people, a token the API server does not know is tried against that crew's service token verifiers, so a person can export their own conversation with the token they use to talk to the crew. The file is named `<crew>-conversation-<id>.zip`. A caller whose kubeconfig has no bearer token (a client certificate, OIDC) reaches the same export through the [aggregated report API](../dashboard/#the-aggregated-report-api) when the chart turns it on: the API server vouches for the caller and RBAC decides, with the same owner rule.

| Part | What it holds |
|---|---|
| `conversation.md` | The turns, questions and answers, readable, with times in the asker's zone when the request names one (`timeZone=America/New_York`), else UTC |
| `conversation.json` | The same, structured: ids, the crew, each time in the asker's zone and in UTC, and each turn's discussion messages |
| `discussion.md` | The deliberation behind each turn: every message of the turn's discussion thread in the order the discussion stream held it, each with the agent, its signal and its time (in the asker's zone). The same messages are in `conversation.json` under each turn's `messages`. The text is screened like the memory part: a message whose text holds a credential keeps its place, agent, signal and time but not its text, and is listed in the manifest by its id and the credential's shape, never by its text. At most 8 MiB of message text is exported; later messages are left out and the manifest says so |
| `receipts/` | The receipt of each answer, as the stream held it, for the threads whose closing message is still stored |
| `artifacts/` | The workspace files of the conversation's threads that are still stored |
| `memory/` | The crew memory facts learned in this conversation, in the same OMPI files `kmctl memory export` writes, screened the same way: a fact that holds a credential is left out and listed by key or opaque id, never by its text. Facts from other conversations are never included, and neither is a fact whose thread was not recorded |
| `manifest.json` | What is included, what had expired or is not kept, what the screening left out, the time zone and the export's time |

Each part that is not in the zip is listed in the manifest with its status: `expired` (the workspace of a thread is deleted when the thread closes), `not-kept` (receipts the stream no longer holds or discussion messages the stream no longer holds), `empty` (no memory fact records this conversation as where it was learned) or `unavailable` (a store could not be read). A conversation whose history has expired answers 404.

Repeat `id` to export several conversations. The answer is then a zip of zips named `<crew>-conversations.zip`: one conversation zip per conversation, each exactly the zip a single export returns, plus a top-level `manifest.json` that lists every id asked for as `included`, `refused`, `expired` or `failed`. An id is never dropped silently. At most 50 ids are accepted, and an id is 1 to 128 letters, digits, `-` or `_`. Add `report=true` for the manifest as JSON without the zip.

Who may export: on a crew that verifies no one and says so (`allowAnonymous: true` with `tokenReview: false` and no other verifier; a crew that is closed, with `allowAnonymous` unset, keeps the owner rules), conversations have no owners, so the rule is the access the report service already checks for the crew, `get` on the Crew in that namespace; whoever holds it can export any conversation of the crew, as they could already read any of them. On a crew that verifies callers, a conversation belongs to the caller who started it ([who owns a conversation](../../concepts/conversations-turns-and-threads/#who-owns-a-conversation)): only that caller may export it, by presenting their own token to the report service: a Kubernetes token, or, for a person a service vouches for, the token that service issued them. A person verified by a service token is matched to the owner record with the crew's hash key (`access.hashKeySecretRef`), the same key the gateway used when it recorded the owner; when the crew's key cannot be read, the export is refused. An operator who may `get` `crews/conversations` may export another caller's conversation by giving a reason in the `Kubemoot-Access-Reason` header, and the export is audited. Anyone else is refused, and so is every export when the owner cannot be read. A conversation with no owner record belongs to no one, so only an operator may export it. On a crew that sets `allowAnonymous: true`, a conversation owned by the anonymous caller has no person to protect, so anyone with `get` on the Crew may export it. A person verified by a service token has no Kubernetes identity, so the report service never asks the API server what they may do: they may export only the conversations the owner record names them for, and they cannot give a reason to read another caller's. The endpoint stays the same. The crew liaison's `export_conversation` presents the caller's own Kubernetes token when the liaison verifies tokens, so the owner check applies to that caller; a caller with no token of their own is served as the liaison's service account, which is not an owner and is refused on such a crew. The crew liaison's `export_conversation` tool calls the same endpoint with the liaison's own service account.

From a terminal, `kmctl conversation export <crew> <id>...` downloads the same zip, or a manifest of what it would hold with `--report`, with your kubeconfig token ([reference](../../reference/kmctl/#kmctl-conversation-export)). It accepts a unique prefix of each ID and writes the file whole or not at all.

Memory facts are tied to a conversation by the thread each was learned in, which the agent runtime records on every fact it writes. A fact written before that was recorded is not attributable to any conversation, so it is never in a conversation export; take those with `kmctl memory export`.

## Answering an erasure request

A person's data has no account key in NATS; it is keyed by namespace, crew, and conversation or thread. The discussion gateway erases one conversation from every store that holds it: `DELETE /api/v1/discussions/{crew}/{conversationId}` ([the endpoint](../../concepts/conversations-turns-and-threads/#stopping-pausing-resuming-and-deleting-a-conversation)). The conversation's owner may call it; so may an operator who holds `delete` on `crews/conversations` (the ClusterRole `kubemoot-conversation-controller`), with a reason, and the use is audited (the record's fields are listed under [the operator role](../../concepts/conversations-turns-and-threads/#who-owns-a-conversation)). It finds the conversation's threads from the discussion stream and the history's turns, then removes:

| Store | What is removed |
|-------|-----------------|
| `kubemoot_conversation_owners` | The owner record of each conversation, `own.<namespace>.<id>`: one per conversation however many crews answered it. The record goes with the last crew's history of the conversation |
| `kubemoot_conversations_<crew>` | The history, `conv.<namespace>.<crew>.<id>`, every revision of each; with connected accounts, a note of the account names a tool call was refused for, `needs.<namespace>.<crew>.<id>` (names and times only, never a token or a person) |
| `KUBEMOOT_DISCUSS_<crew>` | Every message of each thread, `kubemoot.discuss.<namespace>.<crew>.*.<threadId>` |
| `KUBEMOOT_COORDINATOR_<crew>` | The coordinator's decision log of each thread, `kubemoot.coordinator.<namespace>.<crew>.<threadId>` |
| `kubemoot_workspace` (and the bucket it replaced) | Each thread's objects, `<namespace>/<crew>/<threadId>/...` |
| `kubemoot_scheduled_<crew>` | Reminders and follow-ups scheduled from the conversation's threads, so none fires into a deleted conversation |
| `kubemoot_crew_memory_<crew>` | The facts learned in the conversation's threads, as the conversation export attributes them |

`kmctl conversation delete <crew> <id>` calls it for you, asks first, and prints the report ([reference](../../reference/kmctl/#kmctl-conversation-delete)); CrewForge offers the same in its chat header. The answer lists the threads found and how many entries each store gave up, so you can show the person what was removed. It also lists what it cannot remove for one conversation: a question still waiting in `KUBEMOOT_REQUEST` (it expires within its stream's age) and your logs and backups. A conversation still running is refused until it is stopped (or `force=true`), since the coordinator would write its answer again. Facts written before the agent runtime recorded the thread cannot be tied to a conversation; find them with `kmctl memory export <crew>`. A thread whose messages the stream has already expired is still found through the history, but one that is in neither is not.

When the person asks for everything about them across conversations, or the endpoint is not reachable, remove the stores by hand:

1. Find the crew and the time window of the person's questions.
2. Remove the conversation keys from `kubemoot_conversations_<crew>` (`conv.<namespace>.<crew>.<id>` and the account note `needs.<namespace>.<crew>.<id>`), the owner record `own.<namespace>.<id>` from `kubemoot_conversation_owners` (one bucket for the namespace: a conversation belongs to the Moot, not to a crew) and the facts from `kubemoot_crew_memory` (`<namespace>.<crew>.<topic>.<key>`) with the `nats kv` command line. `kmctl memory export <crew>` lists a crew's facts so you can find those that mention the person.
3. Messages in the streams cannot be edited. They expire with the stream's age. If the request cannot wait, purge the stream by subject (`nats stream purge KUBEMOOT_DISCUSS_<crew> --subject 'kubemoot.discuss.<namespace>.<crew>.>'`, with a credential for the namespace from a [`BusAccess`](../bus-accounts/#break-glass-access)), which removes that crew's messages for everyone.
4. Check your backups of the NATS volumes and your log backend: erasing from NATS does not erase from them.

Shorter retention is the stronger answer: data that has already expired needs no erasure.


### A person's facts

To erase every fact a crew kept about one person, without erasing their conversations, use the crew's discussion gateway:

```sh
# the person erases their own, with the credential they use to talk to the crew
curl -X DELETE -H "Authorization: Bearer $TOKEN" \
  "$GATEWAY/api/v1/discussions/<crew>/memory/person"

# an operator who may delete the crew's conversations erases another person's, with a reason
curl -X DELETE -H "Authorization: Bearer $ADMIN_TOKEN" \
  -H "Kubemoot-Access-Reason: erasure request 42" \
  "$GATEWAY/api/v1/discussions/<crew>/memory/person?principal=<principalId>"
```

The answer is `{"deleted": n}`. A 500 with `"failed": true` means some facts remain: repeat the request. The gateway deletes by the person's key prefix (`<namespace>.<crew>.u.<principalId>.`), so no other person's fact is touched, and checks the prefix is empty before it answers. Without the gateway, `nats kv` can delete the same keys. A crew that verifies no one has no person facts to erase and answers 404. Deleting a conversation also removes the person facts learned in its threads. To export one person's facts first, run `ompi-export --person <principalId>`.

## Encryption at rest

Kubemoot does not configure the NATS server. The chart creates streams and buckets on a NATS you installed, and the server's disk, encryption and backups are yours. Two ways to encrypt what NATS writes:

**Filesystem encryption.** Run NATS on encrypted volumes, or on nodes whose disks are encrypted (Talos supports disk encryption, as do the major clouds' block storage). NATS recommends this route. It covers everything on the volume and needs no change to the server.

**JetStream encryption.** The server encrypts every stream it stores when the `jetstream` block of its configuration carries a `key`, read from an environment variable so the key lives in a Kubernetes Secret and not in the config:

```
jetstream {
  store_dir: "/data/jetstream"
  cipher: chachapoly   # or aes
  key: $JS_KEY
}
```

Kubemoot's chart does not deploy NATS, it points at the NATS you installed (`nats.url`), so this is set on your NATS install and not on the Kubemoot chart. With the upstream NATS Helm chart, put the `jetstream` block in its configuration and take `JS_KEY` from a Secret through its environment values; follow that chart's documentation for where each goes.

It applies to the whole server, not to a single crew or stream, and it is separate from TLS. Behavior of the server:

- Enable it on a fresh store when you can. Turning it on over a store that already holds data makes the server read the existing streams and rewrite them encrypted. Take a backup first, and check that your stream still holds its messages afterward.
- The key is then required. Restarting without it, or with another key, leaves the streams unreadable (they are not found) until the right key returns. Keep the key where you keep the volume's backups.
- To rotate the key, restart once with the new key as `key` and the old one as `prev_key` (`prev_encryption_key` is the same option), then remove `prev_key` on the next restart.

Read the NATS documentation on [encryption at rest](https://docs.nats.io/running-a-nats-service/nats_admin/jetstream_admin/encryption_at_rest) before you enable it.

Whichever you choose, encrypt before the install keeps people's data, and treat the NATS volume's snapshots and backups as holding the same data.

## In transit

NATS traffic between the operator, agents, gateways and the dashboard is plain by default: the quickstart and chart point at `nats://nats.nats.svc.cluster.local:4222`, and every component connects without authentication. [SECURITY.md](https://github.com/kubemoot/kubemoot/blob/main/SECURITY.md) states this. Anyone who can reach the NATS port can read and write every subject and key, so namespaces separate names and do not protect data.

- **TLS and credentials.** Configure TLS on your NATS server, then set `nats.url` to a `tls://` address and the chart value `nats.tls` (a CA bundle, and a client certificate for mutual TLS), each from a Secret. The credentials are made by the operator, one NATS account per namespace and one user per component. Every Kubemoot component that dials NATS reads them, and the operator passes them to the agents, gateways and jobs it creates. The options, the components they cover and the ones they do not are in [Connecting to NATS with TLS and credentials](../nats-connection/).
- **Limit who reaches NATS** with a NetworkPolicy on the NATS namespace that admits only the Kubemoot namespaces and the crews' namespaces.
- **A service mesh or CNI-level encryption** also encrypts the pod-to-pod path, with no change to Kubemoot.
- **Accounts.** Each namespace has its own NATS account and each component its own credential, so a namespace cannot read another's streams, buckets or messages, and a crew sees only its own inside its namespace (see [The bus](../bus-accounts/)). The NATS server's own volume, snapshots and backups hold every account's data together; they are yours to protect.

## A person's own token during a turn

A crew can call a service as the person who asked, using that person's own token for it. This is off unless you configure a service token verifier with `passToTools: true` ([Who is asking](../../concepts/who-is-asking/#subscribers)). When it is on:

- **What is held.** The bearer token the person asked with, together with the conversation id, the person's pseudonymous principal id and the name of the verifier. Never the refresh token, never the person's name or account id.
- **Where.** In the memory of the crew's discussion gateway, in a map of at most 1000 conversations (`ACCESS_MAX_GRANTS`). It is not written to a disk, a Secret, a log, a trace, the bus or any NATS store, and it is in no response except the lease the crew's MCP gateway asks for.
- **For how long.** Until the earliest of the token's own expiry and 30 minutes after it was written or renewed. It is dropped sooner when the conversation's answer is delivered on a stream, or the conversation is stopped or deleted. A gateway restart loses every grant; the person's next question or credential renewal restores it.
- **Who can read it.** The one ServiceAccount of the crew's MCP gateway, over a separate internal port, for a named conversation and the principal it was started for. Operators who read conversations get no lease.
- **A memory dump.** Go cannot wipe a string from memory, so the defense is the short life above. Do not enable heap or core dumps on the gateway, and encrypt the traffic between pods (your CNI or a mesh), because the token crosses the cluster network in plain HTTP between the liaison, the gateway and the MCP gateway.
- **Persistence is yours.** The store is an interface. Kubemoot ships only the in-memory one. A store that survives restarts would hold a refresh token under your key, retention and erasure; it is an opt-in you would install, and nothing in this install keeps one.

## A person's connected accounts

A crew can use an outside service as the person who asked, with a token the person connected themselves. **This keeps no one's data by default.** It is off unless
`liaison.connectedAccounts.enabled` is `true`, a crew declares the account, and the person presses Connect on a page that says what is kept and for how long.
How it works is in [Connected accounts](../../integrations/signing-in/#connected-accounts). What is kept, and where:

- **What.** One record per person and account: the service's refresh and access tokens, the scopes, when it was connected and the crews the person agreed to. Never the person's name: it is kept under the opaque id the crews' gateways give the person.
- **Where.** In the liaison's state backend: a NATS JetStream key-value bucket by default when it is on with several replicas, an OpenBao KV version 2 mount if you want a vault with its own audit log and policies, or the liaison's memory for a single replica. Not in a Kubernetes Secret.
- **How it is protected.** Each record is sealed with AES-GCM under keys only the liaison mounts, with the person and the account as additional authenticated data, so a value copied to another key does not open. A reader of the bucket or the vault sees ciphertext and hashed key names. Rotate by putting a new key first.
- **For how long.** Deleted when the person disconnects (the service is asked to revoke the token first, and the record goes whether or not it answers) or signs out of the door; deleted 30 days after it was last used; never kept past the service's own lifetime for the token; ignored the moment a crew stops declaring the account; and deleted 7 days after the last crew stopped declaring it (the liaison checks hourly and starts the 7 days when it first sees no crew declaring the account; the service is not asked to revoke, because the declaration with its revocation endpoint is gone; the log event names the account and a count, never a person).
- **Who can read it.** Only the liaison process, and a crew's gateway through the broker for the crew it serves and the person who owns the conversation, one lease at a time. No chat app, agent, bus subject or log carries it.
- **Erasure.** Signing out deletes every record of a person. For an erasure request, delete the person's records by their id in the store, or have them sign out.
- **In transit.** The broker is served on an internal port, plain HTTP inside the cluster, and the lease carries a token: encrypt pod traffic as for [a person's own token](#a-persons-own-token-during-a-turn). A NetworkPolicy the chart renders limits the port to the crews' discussion gateways, and the broker serves only a ServiceAccount the operator made for a crew.
- **Exporting your own conversations.** A person signed in at the door can export the conversations they own with the door's assertion, for as long as the crew trusts the door. The crew's askers rule decides who may ask, not who may take away their own past conversations: a person removed from the rule, or who disconnected an account, can still export what they already asked, and nothing else.

## Other places data appears

- **Logs** carry no content by default: no question, answer, prompt, tool argument or tool result, at any log level. `KUBEMOOT_LOG_CONTENT=true` on the agent runtime, the MCP gateway or the operator, with debug logging, writes content for a debugging session. Leave it unset on any cluster whose logs go to a shared backend, and your log backend then holds no question text. See [Observability](../observability/#2-logs-content-free-structured-stdout-aggregation-is-yours).
- **Traces.** Kubemoot does not emit traces today. The discussion span graph is rebuilt from NATS messages. If you add tracing around Kubemoot, check what your collector captures.
- **The dashboard** reads NATS and shows discussions, so whoever reaches it can read questions and answers. You sign in to it with a Kubernetes token and it acts as you, so your own RBAC decides what you see and change: it can ask a crew, act on conversations, and delete a crew or a fitness run, and nothing else. A visitor who has not signed in sees nothing unless the instance sets `auth.anonymousReadOnly`, which then shows the read views and can never change anything. See [Dashboard](../dashboard/).
- **Fitness evidence** is in `kubemoot_fitness_artifacts` (above) and in the CrewFitness and CrewFitnessSuite status, which lives in Kubernetes, under the cluster's retention. A suite of test questions carries no people's data; a suite that replays real questions does.
- **The workspace** (`kubemoot_workspace`) holds tool results whole. A tool that returns a token or personal record leaves it there until the thread closes. Choose tools and their scopes with that in mind; see [Secrets and tools](../../concepts/secrets-and-tools/) and the [crew threat model](../../concepts/crew-threat-model/).
- **Crew memory export.** `kmctl memory export <crew>` writes a crew's facts out. The file is yours to protect and to delete.
- **Your model servers.** A model server you run, or a hosted one a crew reaches, sees every prompt sent to it. Its logging and retention are outside Kubemoot.

## Keeping question text out

To keep a person's question out of everything beyond the answer:

1. Leave `KUBEMOOT_LOG_CONTENT` unset.
2. Set `memory.enabled: false` and a short `retention.conversations.window` on crews that should not remember.
3. Set `coordinator.eventLog: false` if you accept that a coordinator cannot resume a thread, and shorten `nats.streams.discuss.maxAge`.
4. Keep the dashboard behind your own authentication.
5. Encrypt the NATS volume and its backups.

Question text still passes through NATS while a thread runs: a crew cannot answer a question it does not receive.

## Related

- [Who is asking](../../concepts/who-is-asking/#subscribers) - the verifier that passes a person's token to tools.
- [Dashboard](../dashboard/#the-operator-report-service) - the operator report service that serves the conversation export.
- [Data retention and limits](../data-retention/) - how retention policies and store limits work.
- [Installation](../../introduction/installation/) - installing the operator and NATS.
- [Observability](../observability/) - logs, metrics and traces.
- [Crew threat model](../../concepts/crew-threat-model/) - what a crew's tools and memory can leak.
- [SECURITY.md](https://github.com/kubemoot/kubemoot/blob/main/SECURITY.md) - reporting vulnerabilities and the security notes.
