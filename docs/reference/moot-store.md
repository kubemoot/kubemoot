---
title: "Moot Store"
description: "The Moot store is the one service that owns a Moot's durable data: conversations, memory and records. What it holds, the data rule it enforces, how erasure reaches a person's data, the two backends, and how to run one."
weight: 13
---

A Moot is the namespace-level resource that holds a namespace's door, who may ask, memory, retention and the crews that work there. The Moot store is the service that keeps what must outlive any one crew: the conversations people have, the facts the crews and the Moot learn, and the records of what happened (audit and fitness history).

There is one store per Moot, never one per install, and the operator runs it. It is a small Go service. The discussion gateway (conversations), the operator (fitness history and audit) and the agent runtime (memory) call it over an authenticated API, described in [the Moot store API](../moot-store-api/). Nothing else touches the data, so the schema and the rules about what may be kept are written once, in one place.

The store is new in 0.98, and it is where every crew's memory lives, because every crew has a Moot and every Moot has a store. The agent runtime recalls and writes through it, the operator calls it when a crew retires and for an administrator's memory edits, and the door reads, exports and erases through it. The earlier memory in NATS key-value buckets is gone.

## What it holds

| Facet | What it holds | Who calls it |
|-------|---------------|--------------|
| Conversations | A conversation's owner, title and turns, so a person can list their conversations, read one and continue it. The door authorizes against the owner on every request | The discussion gateway |
| Memory | Facts, in four scopes: the Moot's (shared by every crew), a crew's (its own working memory), a person's (shown only to them) and a fitness trial's (the memory of one run, erased when it ends) | The agent runtime (crew and person scope, and a read of the Moot's), the operator (promotion, and an administrator's edits to the Moot's and a crew's scope) |
| Records | An append-only audit trail and per-run, per-scenario fitness scores | The gateway and the operator |
| Erasure | Removing everything derived from a person or from a conversation | The gateway and the operator |

The store holds no credentials. A connected account's token stays in its own sealed store, and the token a caller presents to the store is checked and forgotten.

## Memory scopes

Every fact lives in exactly one scope, and the scope is part of the record, never a convention in a key. A crew called `moot` or `person`, or a person whose id equals a crew's name, shares nothing with another scope.

| Scope | Names | Lives | Written by | Read by |
|-------|-------|-------|------------|---------|
| Moot | nothing (one per Moot) | With the Moot, expiring after `factTTL` without use | Promotion only, when a crew retires | Every crew of the Moot |
| Crew | the crew (a DNS label) | While the crew lives, and until it retires | The crew's own agents | The crew |
| Person | the person (the id the door gave them) | Until they erase it or `personFactRetention` runs out. Off until you turn `people` on | The agent runtime, for a verified person | That person's turns, in any crew of the Moot |
| Trial | the crew that owns it and a CrewFitness name | From the first fact a fitness trial writes until the trial ends or its CrewFitness is deleted, when the operator erases it | The crew's own agents, in the turns of that trial | The same agents, in those turns |

A trial scope is how a [fitness run](../crewfitnesssuite/#independent-trials) gets cold memory without touching the crew's own: the turns of a trial read and write the trial's scope in place of the crew's, and nothing else changes. The store keeps the owning crew as part of the scope's name, so only the runtime of that crew reaches it. It has the crew's limits (`factTTL`, the fact cap) and the same erase, export and forgotten-record paths.

**Retirement promotes what the crew learned about the project.** When a crew is deleted, the operator moves every fact of its crew scope to the Moot's, keeping each fact's link to the conversation that produced it, and then forgets what is left of the crew's scope. Nothing about a person is promoted: the person scope is never read, so a fact someone asked to be remembered stays theirs. A promotion that fails keeps the crew and is tried again, so a crew never retires with what only it knew.

**This is a clean cut (a breaking change).** The scopes replace the earlier memory keys and the `kubemoot_crew_memory_<crew>` buckets, and nothing is migrated: a crew that kept memory in the earlier layout starts with empty memory in the store, and that layout is no longer read. An install that runs no store keeps no memory.

**Edits by an administrator.** The operator can write a fact into the Moot's scope or a crew's, delete one by id and clear a scope, for an administrator who asks through [the memory edit routes](../moot-store-api/#administrators-memory-edits). A fact written this way names the conversation `admin-edit`, the writer `administrator` and the writer kind `human`, and is audited content-free. A person's scope is never edited: it belongs to the person. The same route imports an OMPI export (the [memory API](../memory-api/#import)): each object becomes a write, after the data rule and the spec's checks.

**Export by scope.** The gateway also serves a person their own: `GET /api/v1/memory/person/export`, for every crew of the Moot, with the person taken from the verified caller and never from the request. `memory/export` returns every live fact of one scope, oldest first: its id, text, attributes and times. It carries when each fact expires (`expiresAt`, absent for one that never does) and no sources and no vectors, because the pseudonymous links stay in the store, and it names exactly one scope, so exporting a person never includes another person's facts, the Moot's or a crew's. The Moot's and a crew's export are the gateway's and the operator's. A person's export is the gateway's alone, which has authenticated that person.

**Erasure by scope.** `erase/scope` deletes every fact of one scope by its prefix, whatever its sources, even one past its retention that no sweep has removed. It forgets the Moot's, a crew's, one trial's or one person's scope and nothing outside it. It does not follow sources into other scopes: erasing a person (below) does.

## The data rule

Three classes, enforced once in the store above both backends, so a third backend inherits them:

1. **Nothing about people is kept unless you opt in.** With `people` off (the default) a conversation and its owner record live for at most 24 hours, person memory is refused, and a fact is not allowed to name a person as its source. Turning `people` on keeps conversations for the retention you set and allows person memory and person-linked facts. Keeping them is then your decision and your responsibility, as it is for the NATS disks (see [Data ownership](../../operating/data-ownership/)).
2. **Facts about the project are kept, and never a credential.** Moot and crew facts persist, expiring after `factTTL` without being used. A fact text or label that looks like a credential (a token, a key, a password assignment, a URL with a password) is refused, and the caller is told. A Moot or crew fact must name the conversation it came from, and the store refuses one that does not, so erasing the conversation erases the facts only it produced.
3. **Audit is content-free, and telemetry is never stored.** The audit trail holds a keyed hash of a person, an action name and object ids, never text. Because it is the one record that cannot be erased, the store checks an entry before writing it: an action is a lower-case name such as `crew.form`, an object is an id of printable characters with no spaces (at most 32 of them, 256 bytes each) and nothing shaped like a credential.

If you turn `people` off after it was on, nothing about people is added from then on, and the next sweep removes the conversations idle for more than 24 hours and every person's facts, which their longer retention had not yet run out. Erasure by person removes a person's data at once, whatever the switch says.

## Erasure

A person can ask for everything derived from them to go. The store reaches it for the whole life of a fact, not only inside the 24 hour window, because it keeps a pseudonymous link from a fact to the people and conversations that produced it.

- **The link is a keyed hash.** The store never keeps a raw principal anywhere: not as a conversation owner, not as a fact source, not in the audit trail, not in a person scope. It keeps a keyed hash of it (HMAC-SHA-256 with the Moot's key, shortened to 32 hex characters). The hash is still data about a person, so treat it as such.
- **The key is the forget-everyone lever.** The per-Moot hash key lives in a Secret you control. Losing or rotating it ends every link between a person and what they produced, and with it erasure by person. Rotate it only when that is what you want.
- **A fact two people produced survives one person's erasure.** Its text stays and the erased person's link is removed. The text may still carry that person's words if a model wrote them in, which is why the credential screen exists and why no classifier can promise a fact is free of personal content.
- **A Moot or crew fact names its conversation, so erasing the conversation reaches it.** The store refuses one that does not. A person's own fact is reached through the person. Erasure also reaches a fact that is past its retention but not yet swept.
- **Writing different text over a fact replaces it.** The earlier writer's link goes with their words, and the new writer alone is linked. Promoting a crew's fact to a Moot that already holds one with other text keeps the Moot's text and links nothing, so a conversation is never tied to words it did not produce.
- **Audit keeps an erased person's hash.** It is content-free and append-only, and erasure does not touch it. Each erasure writes one audit entry that names no content.
- **A fact with no recorded source cannot be erased by person.** A Moot or crew fact always names its conversation, so erasing the conversation, or the whole scope, reaches it. A person's own fact is reached through the person.
- **Erasure is final: the store keeps a forgotten record.** Every fact an erasure removes (by conversation, by person, by scope, or one fact deleted by id) leaves a forgotten record. It holds a keyed hash of the fact's scope and identifier (under the same per-Moot key that hashes people) and the time, and nothing else: no text, no attributes, no source, no conversation, no person. Its purpose is the Open Memory Protocol's anti-resurrection rule (section 3.3.6): a write or an import of a fact whose identifier the scope has forgotten is refused with the reason `forgotten`, so an older export or copy cannot bring an erased fact back, and the refusal never echoes the fact's text. The record is per scope, so the same identifier in another crew, in the Moot or in another person's scope is a different fact and is not refused. This holds for an agent's or an administrator's write of a new fact that reuses an erased identifier too: to write it again, choose another topic or key. Records are kept for as long as the Moot, with no expiry, count toward nothing a person can read, are never recalled, listed or exported, and are checked by hash only. They are not left by eviction (a full scope dropping its least recently used fact), by a fact aging out, by the sweep that clears every person's scope when you turn `people` off, or by a crew's retirement moving its facts to the Moot, because none of those is an erasure. Erasing a person still leaves a fact two people produced, as above, and leaves no record for it.
- **Rotating the hash key makes the forgotten records unmatchable.** A record is only a keyed hash, so a Moot opened with another key cannot match the old ones, and an erased identifier can be written again. That is the same forget-everyone lever working as it does for people, and it is acceptable: rotate the key only when you want every link, and every record of what was erased, to end.
- **Erasing a person removes** their conversations, their person-scope facts, every fact only they produced (in the Moot or any crew, including facts a retiring crew promoted to the Moot), and their link from facts others also produced.

## Recall

Recall asks for up to K facts of one scope for a question. The result is best first:

- Relevant facts come first. A fact is relevant when it shares a word with the question, or, on a backend that ranks by meaning, when its vector is at least `minSimilarity` close.
- When nothing is relevant, the answer is the scope's most recently used facts, all marked not relevant. Relevant facts and recency fill the rest of the places, so a caller that wants only relevant facts filters on the `relevant` flag.
- Recall refreshes the use time of the facts it returns, at most once per six hours, which feeds the least-recently-used eviction and the fact time to live. A person's facts expire from their last write instead, and recall does not extend them.
- A fact stored without a vector is still found by its words. A reindexer lists such facts (`unembedded`), embeds them through the cluster's model servers and gives each its vector (`vector`). The store receives vectors and never picks or calls a model.
- The embedding dimension is pinned for the Moot when the store first opens. A different dimension at a later start is refused. Changing the embedding model is a re-embedding migration.

## Backends

One contract, two implementations, and one test suite that runs against both.

| | NATS (default, and the only one deployed in 0.98) | PostgreSQL with pgvector (built and tested, not deployed yet) |
|---|---|---|
| Recall | Words shared with the question, then recency. The vector is ignored | Cosine similarity of the vector, words (a full-text search) for facts without one, then recency |
| Scale | Fine for a try-out. Recall, list and fitness history are scans, linear in what a scope holds | Indexed. Ordering, filters and limits are in the database |
| Retention | Soft: reads hide an expired record and a scheduled sweep removes it | Soft in the same way, removed by the same sweep |
| Multi-record writes | Not atomic, so the store writes index entries before records and the sweep repairs a crash | Transactions. Erasure and its audit entry are one transaction |
| Layout | A bucket per crew for crew facts, a stream per crew for fitness history (`<prefix>_cfact_<crew>`, `<prefix>_fit_<crew>`), one bucket each for the Moot's facts, people's facts and conversations, an append-only audit stream | Plain tables, versioned migrations shipped with the service |

The NATS backend declares word-overlap recall in the API (`semanticRecall: false`), so a client can tell. A Moot that wants search by meaning waits for the PostgreSQL backend to be wired.

## What it never promises

- A model may write personal content into a fact. Linkage is not content: erasure removes facts only the person produced, and the credential screen refuses what looks like a secret, but neither can find a name a model wrote into a fact two people produced.
- A NATS backend whose disks are not encrypted holds the text in the clear. Encrypt them as [Data ownership](../../operating/data-ownership/) describes.

## How it runs

You do not run a Moot store by hand. The operator runs one for every Moot, in the Moot's namespace, and wires it. For each Moot it makes:

- a Deployment and a ClusterIP Service on port 8080, named `moot-store`;
- a ServiceAccount, `moot-store`, whose only permission is to create TokenReviews (checking a caller's token);
- a ConfigMap with the callers, `moot-store-callers`, built from the Moot's own door, the operator and each crew's agents, and kept in step as crews come and go (the pods restart to read a change);
- the hash key Secret, `moot-store-hash-key`, generated once and never rotated by the operator. It has no owner, so deleting the Moot keeps it unless the Moot's `spec.store.retainOnDelete` is `false`;
- the store's NATS credential, the Secret `nats.s.<namespace>` the operator mints in its own namespace and copies into the Moot's namespace. The store only binds the streams and buckets the operator made in the namespace's account (and one set for each crew), creates nothing, and its user holds grants on those and nothing else.

The pod runs as a non-root user with a read-only root file system and keeps nothing on disk: the durable data is in NATS. The Moot's `Store` condition is `True` when the Deployment has a ready replica.

What every Moot's store shares is the operator chart's `mootStore` block:

```yaml
mootStore:
  image: moot-store:0.0.0
  replicaCount: 1
  backend: nats                     # the only backend the operator deploys
  conversationRetention: ""         # for a Moot that keeps data about people, such as 720h; empty keeps it
  personFactRetention: 720h
  factTTL: 8760h
  maxFacts: 5000
  maxPersonFacts: 200
  vectorDim: 768                    # pinned for a Moot when its store first opens
  sweepInterval: 10m
  resources: {}
  nodeSelector: {}
  tolerations: []
```

There is nothing per namespace to set: no namespace, no callers list, no key Secret. The one choice that is a Moot's own, whether it keeps anything about people, is on the Moot: `spec.memory.personScope.enabled`, off by default. A Moot that keeps nothing about people holds a conversation for at most 24 hours, refuses person memory, and refuses a fact that names a person as its source.

### Network policy

Where the operator generates network policies, the namespace's baseline admits the pods of the namespace and the operator to every pod that is not a tool server or tool gateway, and the store is one of those: the namespace's agents and its door reach their store, and no other namespace does. Where egress is declared, each agent's policy allows its namespace's store on port 8080.

Create no hash key and no callers file. If you want to keep the key out of the cluster's reach of the operator's namespace, note that it lives in the Moot's namespace under the name above, and back it up there: losing it ends every link between a person and what they produced, and with it erasure by person.

### Callers

A caller presents its projected ServiceAccount token, with the audience `kubemoot-moot-store`, as a bearer token. The store verifies it with a TokenReview and looks the ServiceAccount up in the callers list. A ServiceAccount that is not listed is refused, whatever its token. What a caller may touch comes from its entry, never from what its request says.

| Component | May do |
|-----------|--------|
| `agent-runtime` (names its one crew) | Read and write its own crew's facts. Read the Moot's facts. Read and write the person memory of the person a turn is answering |
| `gateway` | The conversation operations, erasure, export and erase any scope (a person's included), append to the audit trail |
| `operator` | Fitness history, the audit trail, promote a crew's facts to the Moot (a retiring crew's), write the Moot's or a crew's facts, delete one fact of those scopes by id, export and erase the Moot's, a crew's or a trial's scope, reindex, erasure |

The operator makes the list. Each crew's agents run as their own ServiceAccount, `<crew>-agents`, which the operator creates (with no API token mounted) unless an Agent names its own in `spec.deployment.serviceAccountName`. A ServiceAccount two crews name can be registered for only one of them, so the Moot's `Store` condition says `ServiceAccountShared` and the first crew by name has memory: give each crew's agents their own.

Crew confinement is the registry: a runtime reaches its own crew's facts and no other crew's, whatever its request names.

**The door signs who a turn is for.** A runtime cannot be trusted to name a person, because a compromised one could name anyone. For each question a person asks, the Moot's door signs an assertion (ES256, with a key the operator makes for the Moot) that names the person, the conversation and the namespace and lasts as long as the turn may run: its expiry is the turn's own deadline, never more than 30 minutes, so a turn that runs for many minutes keeps writing person memory and the assertion of a turn that is over is refused. The coordinator and the runtime forward it unchanged, and the runtime sends it to the store in the `X-Kubemoot-Person-Assertion` header. The store gives a runtime a person's scope, and lets it link a fact to a person, only with a valid assertion for that person. Without one, or with another person's, the request is refused with 403, and a store with no door key configured gives its runtimes no person scope at all. A runtime holds no key, so it can replay an assertion it was handed, for that person and that conversation until the turn's deadline, and cannot make another.

An assertion that has expired when a late write arrives is refused too, and the person's fact is not kept: memory never fails a turn. The operator makes the key in a Secret in the Moot's namespace (`kubemoot-person-key`), mounts the private half into the door and publishes the public half in a ConfigMap beside it, `kubemoot-person-key-public`, which the store's pod mounts. The door restarts when its key is replaced, and a refused assertion is logged by its class (no assertion, invalid, or for another person) with no token and no person in the log.

### Settings

The service reads its settings from the environment. The chart sets them from the `mootStore` values.

The operator sets these from the chart's `mootStore` values and the Moot; they are listed for anyone who runs the service on its own, as the development server does.

| Environment variable | Default | What it sets |
|----------------------|---------|--------------|
| `MOOT_STORE_BACKEND` | `nats` | `nats` or `postgres` |
| `MOOT_STORE_PEOPLE` | `false` | The `people` switch |
| `MOOT_STORE_NAMESPACE` | none | The Moot's namespace, which a person assertion must name. Required with the door's key |
| `MOOT_STORE_PERSON_KEYS_FILE` | `/etc/moot-store/person-keys/public.pem` | The PEM public key or keys (up to four, so a key can rotate) the door signs assertions with. The store follows the file, so a key the operator publishes or repairs after the store started is picked up. A missing or unusable file means no runtime has a person scope |
| `MOOT_STORE_CONVERSATION_RETENTION` | keep (24 hours when `people` is off) | How long a conversation is kept after its last turn |
| `MOOT_STORE_PERSON_FACT_RETENTION` | `720h` | How long a person fact is kept after it was written |
| `MOOT_STORE_FACT_TTL` | `8760h` | How long a Moot or crew fact is kept after it was last used |
| `MOOT_STORE_MAX_FACTS`, `MOOT_STORE_MAX_PERSON_FACTS` | `5000`, `200` | The most facts one scope holds. The least recently used go first |
| `MOOT_STORE_TOUCH_AFTER` | `6h` | How stale a fact's use time must be before a recall refreshes it |
| `MOOT_STORE_MIN_SIMILARITY` | `0.5` | The cosine similarity at which a vector match counts as relevant. Depends on the embedding model |
| `MOOT_STORE_VECTOR_DIM` | `768` | The embedding dimension, pinned at first open |
| `MOOT_STORE_SWEEP_INTERVAL` | `10m` | How often expired records are removed and indexes repaired |
| `MOOT_STORE_HASH_KEY_FILE` | `/etc/moot-store/hash-key` | The file holding the pseudonym key |
| `MOOT_STORE_CALLERS_FILE` | `/etc/moot-store/callers.json` | The callers list |
| `MOOT_STORE_POSTGRES_DSN_FILE` | none | The connection string, for the `postgres` backend |
| `MOOT_STORE_TLS_CERT_FILE`, `MOOT_STORE_TLS_KEY_FILE` | none | Serve HTTPS. Both or neither |

The sweep is a safety net, not flow control: reads never return an expired record whether or not a sweep has run.

### The agent runtime's client

The agent runtime keeps crew memory in NATS from its own process unless you turn the store client on:

| Environment variable | Default | What it sets |
|----------------------|---------|--------------|
| `KUBEMOOT_MEMORY_STORE_ENABLED` | `false` | Use the Moot store for crew memory |
| `KUBEMOOT_MEMORY_STORE_URL` | none | The store's base URL. Required when enabled |
| `KUBEMOOT_MEMORY_STORE_TOKEN_FILE` | `/var/run/secrets/kubemoot/moot-store/token` | The projected ServiceAccount token |
| `KUBEMOOT_MEMORY_STORE_TIMEOUT_MILLIS` | `5000` | Per request |

With the client on, the store's own settings replace `memory.maxFacts`, `memory.ttlDays` and `memory.verifyOnAdd` of the Crew: the store caps, expires and supersedes. Memory never fails a turn. An unreachable store, or one that refuses the pod, means no recall and no writes for that turn.
