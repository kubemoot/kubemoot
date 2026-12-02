---
title: "Moot Store"
description: "The Moot store is the one service that owns a Moot's durable data: conversations, memory and records. What it holds, the data rule it enforces, how erasure reaches a person's data, the two backends, and how to run one."
weight: 13
---

A Moot is the namespace-level resource that holds a namespace's door, who may ask, memory, retention and the crews that work there. The Moot store is the service that keeps what must outlive any one crew: the conversations people have, the facts the crews and the Moot learn, and the records of what happened (audit and fitness history).

There is one store per Moot, never one per install. It is a small Go service. The discussion gateway (conversations), the operator (fitness history and audit) and the agent runtime (memory) call it over an authenticated API, described in [the Moot store API](../moot-store-api/). Nothing else touches the data, so the schema and the rules about what may be kept are written once, in one place.

The store is new in 0.98 and nothing calls it yet. The agent runtime has a client for its memory, off by default. The Moot wiring that creates a store per Moot and turns the clients on comes after it. Until then every running crew keeps its memory where it always did.

## What it holds

| Facet | What it holds | Who calls it |
|-------|---------------|--------------|
| Conversations | A conversation's owner, title and turns, so a person can list their conversations, read one and continue it. The door authorizes against the owner on every request | The discussion gateway |
| Memory | Facts, in three scopes: the Moot's (shared by every crew), a crew's (its own working memory) and a person's (shown only to them) | The agent runtime (crew and person scope, and a read of the Moot's), the operator (promotion) |
| Records | An append-only audit trail and per-run, per-scenario fitness scores | The gateway and the operator |
| Erasure | Removing everything derived from a person or from a conversation | The gateway and the operator |

The store holds no credentials. A connected account's token stays in its own sealed store, and the token a caller presents to the store is checked and forgotten.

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

## Running one

The operator chart renders one standalone store when `mootStore.enabled` is set. It is for tests, and for the Moot wiring to copy. It is off by default.

```yaml
mootStore:
  enabled: true
  namespace: moot-a                 # the namespace of the Moot this store serves
  hashKey:
    existingSecret: moot-hash       # at least 16 random bytes under the key "hash-key"
  people: false                     # keep nothing about people unless you turn this on
  callers:
    - {namespace: moot-a, serviceAccount: gateway,       component: gateway}
    - {namespace: moot-a, serviceAccount: pilot-agents,  component: agent-runtime, crew: pilot}
    - {namespace: kubemoot, serviceAccount: kubemoot-operator, component: operator}
```

The store serves one Moot: set `mootStore.namespace` to the Moot's namespace. The operator makes the store's streams and buckets in that namespace's NATS account (and one set for each crew), and mints the store's credential in its own namespace as the Secret `nats.s.<namespace>`, which the chart mounts. The store only binds what the operator made and creates nothing, and its user holds grants on those assets and nothing else. `mootStore.nats.credsSecret` names a Secret of your own instead.

Create the hash key once and keep it:

```sh
kubectl create secret generic moot-hash -n kubemoot --from-literal=hash-key="$(openssl rand -hex 32)"
```

The pod has a ServiceAccount whose only permission is to create TokenReviews, a ConfigMap with the callers, a Deployment and a ClusterIP Service on port 8080. It runs as a non-root user with a read-only root file system and keeps nothing on disk: the durable data is in NATS.

### Callers

A caller presents its projected ServiceAccount token, with the audience `kubemoot-moot-store`, as a bearer token. The store verifies it with a TokenReview and looks the ServiceAccount up in the callers list. A ServiceAccount that is not listed is refused, whatever its token. What a caller may touch comes from its entry, never from what its request says.

| Component | May do |
|-----------|--------|
| `agent-runtime` (names its one crew) | Read and write its own crew's facts. Read the Moot's facts. Read and write the person memory of the person a turn is answering |
| `gateway` | The conversation operations, erasure, append to the audit trail |
| `operator` | Fitness history, the audit trail, promote a crew's facts to the Moot (a retiring crew's), reindex, erasure |

A ServiceAccount shared by two crews can be registered for only one of them, so give each crew's agents their own.

Crew confinement is the registry: a runtime reaches its own crew's facts and no other crew's, whatever its request names. Person memory is not confined that way. The person a turn is answering is the runtime's assertion (it comes from the verified principal of the turn, never from the model's text), so a runtime that is compromised could name another person. Person memory is off until you turn `people` on, and a signed assertion from the door is the planned answer.

### Settings

The service reads its settings from the environment. The chart sets them from the `mootStore` values.

| Environment variable | Default | What it sets |
|----------------------|---------|--------------|
| `MOOT_STORE_BACKEND` | `nats` | `nats` or `postgres` |
| `MOOT_STORE_PEOPLE` | `false` | The `people` switch |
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
