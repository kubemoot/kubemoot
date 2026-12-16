---
title: "RAGSource Guide"
description: "RAGSource manages a retrieval knowledge source end to end: cloning documents, chunking, embedding through a model server, storing in the installation's pgvector store, and verifying the index. It can also serve a source from an engine you run."
weight: 4
---

## Overview

RAGSource is a Kubemoot CRD that manages the complete lifecycle of Retrieval-Augmented Generation knowledge sources. It automates: cloning source documents, chunking, embedding through a model server, storing vectors in the installation's pgvector store, deploying a query service, and continuously verifying data integrity.

The operator follows the Kubernetes reconciler contract: compare desired state (the RAGSource spec) against observed state (what's actually in the vector store), and reconcile the difference.

## Architecture

```
RAGSource CR
    │
    ├─── Indexer Job (Java/Spring Boot)
    │       ├── Clone git repo / fetch documents
    │       ├── Chunk documents (TokenTextSplitter)
    │       ├── Generate embeddings (model server, /v1/embeddings)
    │       └── Store vectors in the namespace's schema of the installation's pgvector store (table data_{collection})
    │
    ├─── Query Service (Python/FastAPI, or Go: see Query service engines)
    │       ├── Deployment + Service (auto-deployed)
    │       ├── POST /query - semantic search
    │       └── GET /info - collection stats (used by verification)
    │
    └─── Docling Serve Sidecar (for document source type)
            └── Converts PDF/DOCX/PPTX/HTML/images → markdown
```

### Component Images

| Component | Image | Language |
|-----------|-------|----------|
| Indexer | `registry.example.com/kubemoot/indexer` | Java (Spring Boot) |
| Query Service | `registry.example.com/kubemoot/query-service` | Python (FastAPI) |
| Query Service (Go engine) | `registry.example.com/kubemoot/query-service-go` | Go |
| Docling Serve | `quay.io/docling-project/docling-serve-cpu` | Python |

All image versions are managed centrally via the KubemootConfig singleton - never hardcode image tags.

## The vector store

The vector store is an installation setting, never a crew choice. A RAGSource names no database, no
credentials and no collection. The installation has one PostgreSQL with the pgvector extension
(KubemootConfig `spec.vectorStore`, see the [KubemootConfig guide](../kubemootconfig-guide/#vector-store)); you
bring it, or let the operator chart run it as a CloudNativePG Cluster. Only that store is supported: no other
vector database is, and the RAGSource has no field to choose one.

The operator gives every namespace that has a RAGSource its own corner of the store:

- **A schema and a role.** The schema is named `kubemoot_<namespace>` (hyphens become underscores) and the role
  of the same name owns it and nothing else. The role cannot read another namespace's schema, create objects in
  `public`, or log in as anyone else. The operator holds the administrator login; a crew namespace never sees it.
  The role holds no `CREATE` on the database, so the operator creates the extensions the indexer's schema set-up
  names (`vector`, `hstore`, `uuid-ossp`) itself, once per namespace it provisions, and again for a namespace
  provisioned by an earlier release. The indexer makes its collection's table and index in the namespace's schema
  with Spring AI's own definition; it does not run the `CREATE SCHEMA` and `CREATE EXTENSION` statements Spring AI
  issues first, because PostgreSQL checks the right to create before it looks at `IF NOT EXISTS`, and the schema and
  the extensions are already there. The indexer's start-up against a real PostgreSQL, as a role the operator
  provisioned, is a test in CI.
- **A Secret.** `kubemoot-vectorstore` in the namespace holds the role's login (`username`, `password`) and where to
  reach its schema (`host`, `port`, `database`, `schema`, `sslmode`). Indexer Jobs and query services read that
  Secret and nothing else.
- **A collection per RAGSource.** The operator names it from the RAGSource's name (hyphens become underscores) and
  sizes it from its EmbeddingModel. The table is `data_<collection>` in the namespace's schema. A RAGSource waits
  in `Pending` while the installation has no vector store, and says so in `status.message`.

**Cleanup.** When the last RAGSource of a namespace is deleted (a gateway's tool index counts), the operator drops
the namespace's schema and role and deletes the Secret. A finalizer on the Secret holds it until the schema is
dropped, so the same happens when the whole namespace is deleted; a namespace that waits on a store it cannot reach
stays `Terminating` until the store answers. While other RAGSources of the namespace remain, a deleted
RAGSource's table stays; the schema goes with the last one. A namespace created again under an old name starts
empty.

A RAGSource indexed before the installation had a store of its own was written to a store the RAGSource named
itself. It is rebuilt in the namespace's schema, and the old collection is not touched.

## Static RAGSource Declarations

Static RAGSources are declared in Helm charts and deployed via GitOps. They define permanent knowledge bases that agents can query.

### Example

The Homelab Pilot crew declares 5 RAGSources in `homelab-pilot/charts/homelab-pilot/values.yaml`:

```yaml
ragSources:
  enabled: true
  sources:
    - name: kubectl-reference
      gitUrl: https://github.com/kubernetes/website
      branch: main
      paths:
        - "content/en/docs/reference/kubectl"

    - name: helm-reference
      gitUrl: https://github.com/helm/helm-www
      branch: main
      paths:
        - "docs"

    - name: talos-reference
      gitUrl: https://github.com/siderolabs/talos
      branch: main
      paths:
        - "website/content"

    - name: prometheus-reference
      gitUrl: https://github.com/prometheus/docs
      branch: main
      paths:
        - "docs"

    - name: proxmox-reference
      gitUrl: https://github.com/proxmox/pve-docs
      branch: master
      paths:
        - "."
```

The Helm template renders these into RAGSource CRs:

```yaml
apiVersion: kubemoot.ai/v1alpha1
kind: RAGSource
metadata:
  name: kubectl-reference
  namespace: homelab-pilot
spec:
  source:
    type: git
    git:
      url: https://github.com/kubernetes/website
      branch: main
      paths:
        - "content/en/docs/reference/kubectl"
  embeddingModelRef: nomic-embed
```

### Key Rules for Static Declarations

- **A RAGSource names no store and no collection.** The operator names the collection from the RAGSource and keeps it in the namespace's schema of the installation's vector store.
- **Never use glob patterns** (`/**`) in `spec.source.git.paths` - the indexer resolves them as literal directory paths. Use plain directory paths; file matching within directories is handled by `includePatterns`.
- **Always verify repo structure** before configuring paths. For example, `helm/helm-www` has docs at `/docs/` (Docusaurus), NOT `/content/en/docs`.

## RAGSources created by an agent

An agent running in RTFM mode can create RAGSources at runtime. The RTFM subscriber
listens for an onboarding-deployed event and creates a RAGSource that points at the
technology's documentation. The operator chart does not deploy an RTFM agent, and
nothing in the operator publishes that event today, so this path is wired by you. See the
[Onboarding Guide](../../operating/onboarding-guide/) for what ships. To index
documentation now, create the RAGSource yourself as described above.

### RTFM Agent Behavior

The RTFM agent (`RtfmSubscriber.java`) listens for deployed MCP servers with documentation URLs. When triggered, it:

- Uses the fetch-mcp and github-mcp tools to find documentation
- Creates a RAGSource CR in the same namespace as the agent

Dynamic RAGSources follow the same lifecycle as static ones - the controller manages indexing, query service deployment, and verification identically.

## Design

**Indexing is a Job; querying is a Deployment.** Indexing (clone, walk, split, embed,
write to pgvector) is a discrete, long-running operation that needs a filesystem and runs
once per spec or content change. Running it in the controller would tie up the controller
for tens of minutes. The operator therefore creates a Kubernetes `Job` per index run, with
the indexer image from `KubemootConfig.spec.images.indexer`, an `emptyDir` at `/data`,
and all configuration injected as environment variables, so the image carries nothing
environment-specific. Several RAGSources index concurrently, a long index survives an
operator restart, and a failed Job persists (with `ttlSecondsAfterFinished`) while the
failure is surfaced in `status.conditions`. Runtime search is a different shape, a
long-lived service, so each RAGSource also gets a query-service Deployment that scales and
probes like any other workload. Re-indexing is triggered two ways: `observedGeneration`
for spec changes and `lastIndexedChecksum` for content changes.

**Embedding models are their own resource.** Chat and embedding models share a server
but differ in everything else: chat models have load and accelerator-residency state and are
selected through `CrewSchedulingPolicy`; embedding models have dimensions and are
referenced by name. A single `Model` resource with a `kind` discriminator would make every
reconciler branch and mix two lifecycles. A dedicated `EmbeddingModel` gives each its own
small controller, makes `RAGSource.spec.embeddingModelRef` type-safe (a RAGSource cannot
point at a chat model), and lets you change the embedding model, and re-index, independently
of inference models. See [Models](../models/).

**Which EmbeddingModel a name resolves to.** The name in `embeddingModelRef` (or the KubemootConfig default)
is looked up in two places, in this order: the RAGSource's own namespace, then the operator's namespace.
Nothing else is searched. The installation owns its default embedding model: the operator chart creates it in
the operator's namespace (KubemootConfig `defaults.embeddingModel` names it), so the RAGSources the operator
makes itself, a gateway's tool index and a crew's resume index, find it from every namespace. A namespace that
wants a different model under that name creates its own EmbeddingModel; it wins for that namespace only, and
when it is not ready the RAGSource waits for it rather than using the operator's. When neither namespace has
the name, the RAGSource is in `Error` and the message names both namespaces. The gateway's tool index
resolves its model the same way.

This is a change made for namespace isolation. Earlier releases fell back to a model of that name in any other
namespace, which let a RAGSource silently use another tenant's EmbeddingModel. A RAGSource that relied on that
now needs the EmbeddingModel in its own namespace or in the operator's.

**An EmbeddingModel names the model, not the server.** Stored vectors match only the
model that made them, so the EmbeddingModel pins the model (and its dimensions). Leave
`serverRef` out and the operator binds it to a ModelServer that has the model; the
indexer Job and the query service take the bound server's endpoint from the
EmbeddingModel's `status.endpoint`. When the cluster owner moves the embedding model to
another server, the EmbeddingModel re-binds and no crew changes. The same model on another
engine can make slightly different vectors, so the RAGSource builds a new index beside the
old one and moves readers over when it is complete (see
[When the embedding model changes](#when-the-embedding-model-changes)).

## When the embedding model changes

`status.index` records what produced the index readers use: the collection it is stored in,
the embedding model, the server that served it, the endpoint and the vector size. The query
service reads that collection and embeds a question through that endpoint, so a reader never
compares vectors from two different embedding models.

When the EmbeddingModel is served another way (another model, another server or another
vector size, for example after a move from an Ollama server to a vLLM server), the operator
treats it like changed source data and rebuilds on its own:

1. It builds a new index in a new collection (`status.building`), indexing everything again,
   beside the current one. Readers stay on the current index and the RAGSource stays `Ready`.
2. When the build is complete, `status.index` becomes the new index and the query service
   moves to it.
3. When the query service reads only the new collection (its Deployment has finished replacing
   its pods or, under the Go engine, every pod reports the new collection on the current registry),
   a cleanup Job deletes the old collection (`status.retiredCollections` lists what waits).

A build that fails leaves the current index serving, says so in `status.message` and is
tried again. If the binding changes again while a build runs, the half-built index is
discarded and a new build starts. A server that only moves to another endpoint, with the
same model and vector size, does not rebuild. The tool index of an MCPGateway is a
RAGSource, so it follows the same rules. Keep the old embedding server running until the
RAGSource reports the new index, because the query service needs it to embed questions for
the old one.

A RAGSource indexed before the status carried `index` is recorded as produced by the
embedding model it uses now.

### The embedding follows its model

A model name alone does not say what produced the vectors: new weights under the same name, another
quantization, or another engine serving it make vectors that cannot be compared with the old ones. The operator
therefore records two more things, and rebuilds when either changes.

- **Identity** (`EmbeddingModel.status.identity`, copied into `status.index.identity`): where the weights come
  from and, where the server says, which exact weights they are. You declare the source in
  `EmbeddingModel.spec.source` (an Ollama tag, or a Hugging Face repository pinned to a commit, the same form as a
  Model's), and the operator adds what the server reports: Ollama's digest, quantization and format. A field one
  side does not know is not a difference.
- **Fingerprint** (`status.fingerprint`, copied into `status.index.fingerprint`): how the model embeds a fixed set
  of probe texts, measured through the live endpoint, so it works on any engine, including a hosted API that
  reports no checksum. The vectors of the probes are kept in the `kubemoot_fingerprints` table of the
  namespace's schema, and the status carries only their id and the version of the probe set. The same weights give
  slightly different floats on another accelerator, batch size or kernel, so two measurements are compared by
  cosine similarity, probe by probe, and are the same model when every probe is at least 0.9999 alike; the
  scheduler may move a model between accelerators without any rebuild. A measurement that is as alike as that
  keeps the id; a model that embeds differently gets a new one.

A new identity or a new fingerprint id is a changed producer, so the rebuild above starts.

The probes run when the state says they should, never on a timer: when an EmbeddingModel binds, when its server's
status changes (a restart, a rebind, a changed catalog), when its identity changes, and when a RAGSource asks
for another measurement. An index build checks the model before its Job starts (a model that no longer embeds as
it did when it was measured holds the build, and the EmbeddingModel is measured again) and after it ends (a Job
whose model changed while it ran is discarded, because its vectors are of two models). The Go query service
embeds the probe texts again when it starts and whenever its registry changes, and a source whose live model no
longer matches its index is not ready, so a question is never compared with vectors of another model. The
`kubemoot_embedding_fingerprint_probes_total` metric counts the probes by result.

A probe is one more thing the embedding server embeds, so it takes a slot in the queue the index builds wait in
(`maxIndexBuildsPerServer` builds at once per server): a model is measured, and probed after a build, only when the
server is not running its limit of builds, where it answers too slowly and a probe would time out. The
EmbeddingModel's `Fingerprinted` condition says `WaitingForSlot` until a build ends. A probe that cannot finish
(the server does not answer, the store cannot be read) says nothing about the model: it is not a change, so a
finished build is not discarded and no new measurement is asked for; the build waits and the probe is made again.
Only a probe that is answered and differs is a change. The probe after a build takes a slot too, so a finished build
waits to be confirmed while the server is running its limit of builds: its vectors stay written and the index
readers use stays the old one until it is confirmed, the probe is tried again every ten seconds, and builds already
queued start only when a slot is free, so the wait ends as soon as one build finishes. Every build is bounded (the
six-hour `activeDeadlineSeconds`), so the wait is too.

An EmbeddingModel with no store to keep its fingerprint in has an identity and no fingerprint
(`Fingerprinted` is `False`, reason `NoVectorStore`); its indexes are then guarded by the identity alone.

## Reranking

A RAGSource may have its candidates ordered by a cross-encoder before the best are returned:

```yaml
spec:
  rerank:
    modelRef: bge-reranker   # a RerankModel
    candidates: 20           # fetched from the vector store for the reranker to order
```

A [RerankModel](../models/#rerankmodel) is served through a ModelServer, like an EmbeddingModel, and is looked up
the same way: in the RAGSource's own namespace, then the operator's namespace, nothing else, so a RAGSource never
uses another tenant's reranker (a model in its own namespace that is not ready does not fall through to the
operator's). The Go query
service fetches `candidates` passages (or the query's `top_k` if that is more), sends them to the reranker and
returns the best `top_k` in the reranker's order. The passage's `score` is then the reranker's score, and the vector
search's stays beside it as `vector_score`; `threshold` applies to the vector search. A reranker that fails answers
the query `502`, like an embedding server that fails.

Only the Go query service reranks. With the Python engine (kept for one more release) the RAGSource is served in
vector order and says so in the `RerankUnsupported` condition. A RAGSource whose RerankModel is not found or not
ready is served in vector order too, and `RerankReady` says why and, when it is not found, names both namespaces. Choosing a default reranker and measuring what it
gains are not part of this feature.

## RAGSources the operator makes

The operator makes a RAGSource for three things: the tool index of an MCPServer (`<server>-tools`), the tool index of
an MCPGateway (`<gateway>-tools`) and the resume index of a crew (`crew-<crew>-resumes`). They are reconciled, not
made once and left: on every reconcile of their owner the operator sets the fields it owns, and writes nothing when
the object already has them. The fields it owns are the `source` it reads (the MCP server of a server's tool index, a
registry endpoint for a gateway's, or the resume's key-value key and content hash), the `embeddingModelRef` and, for a resume, its chunk size. Every other field
belongs to the RAGSource controller or to you, and is never overwritten.

The operator writes only a RAGSource it made: one controlled by the MCPServer, MCPGateway or coordinator Agent, or
carrying the operator's `managed-by` label and a generated component (`tool-index`, `mcp-tool-index`,
`resume-rag`). If you made a RAGSource under one of those names, the operator leaves it exactly as it is and puts a
`RAGSourceNotGenerated` Warning event on the MCPServer, MCPGateway or Agent; rename or delete yours to have the
operator manage the name.

A generated RAGSource lasts as long as its owner has the thing it indexes. When an MCPServer stops having a tool index
(its registry is turned off or removed, it moves to stdio with the proxy off, or it becomes an external server), the
operator deletes `<server>-tools` on the server's next reconcile, and its indexer Job and pods go with it. A
RAGSource of that name that you made is not touched.

The `embeddingModelRef` follows the installation: it is KubemootConfig `defaults.embeddingModel` (a gateway's
`toolIndex.embeddingModelRef` wins for its own index, and a crew's resume copies the model of a RAGSource you made
in the crew's namespace when there is one). When you change the default, every generated RAGSource moves to the new
model on its owner's next reconcile, which a change of the KubemootConfig triggers, and each builds a new index beside
the serving one and switches over when it is complete (see
[When the embedding model changes](#when-the-embedding-model-changes)). A RAGSource the operator generated is never
the source a resume copies its model from.

## Serving a RAGSource from your own engine

`spec.engine.external` serves a RAGSource from a retrieval engine you run, through the
[retrieval contract](../retrieval-contract/):

```yaml
spec:
  engine:
    external:
      url: https://retrieval.example.org/mcp
      tool: wiki_search          # optional: <name>_search
```

Kubemoot does not index, embed, chunk or rerank for it and runs no query service: the engine owns its content and
its embeddings, so `source`, `embeddingModelRef`, `indexer`, `chunking`, `rerank` and `queryService` are not set
(the CRD refuses them), and the EmbeddingModel and fingerprint rules do not apply. The operator checks that the
endpoint answers as an MCP server, lists the tool with a `query` input and answers one probe query with structured
passages; until it does, the RAGSource is `Pending` and says what is missing. When it does, `status.queryEndpoint`
is the engine's URL, and agents use the RAGSource through `ragSources` or the `<name>_search` tool as for any
other.

## Source Types

### Git (`type: git`)

The most common source type. Clones a git repository and indexes files from specified paths.

```yaml
spec:
  source:
    type: git
    git:
      url: https://github.com/kubernetes/website
      branch: main
      paths:
        - "content/en/docs/reference/kubectl"
      secretRef: github-token  # Optional: for private repos
```

The indexer (Java) uses JGit for cloning. Key constraints:
- Indexer runs as uid 1000 (non-root) - needs `/data` emptyDir volume
- JGit requires `HOME=/data` env var for config file writes
- Shallow clone (`--depth 1`) for efficiency

### Document (`type: document`) - Docling Integration

For rich documents (PDF, DOCX, PPTX, HTML, images) that need conversion before indexing. The operator automatically attaches a docling-serve sidecar to the indexer job.

```yaml
spec:
  source:
    type: document
    document:
      urls:
        - "https://example.com/technical-manual.pdf"
        - "https://example.com/architecture.docx"
      disableOcr: false  # Enable OCR for scanned PDFs
```

#### How Docling Works

1. Operator creates the indexer Job with a **docling-serve native sidecar** (init container with `restartPolicy: Always`)
2. Docling serve starts on `http://localhost:5001`
3. The indexer's `DocumentSourceLoader.java` calls docling's `/v1/convert/source` REST API for each URL
4. Docling converts the document to markdown, handling:
   - PDF text extraction + OCR for scanned pages
   - DOCX/PPTX structure preservation
   - HTML cleanup
   - Image OCR
5. The markdown output is then chunked and embedded like any other text source

#### Docling Sidecar Configuration

The docling-serve image (`quay.io/docling-project/docling-serve-cpu`) is managed via KubemootConfig. The operator configures:
- CPU resources (docling is CPU-intensive for OCR)
- Startup probe to gate indexer start until docling is ready
- Shared network (localhost) for HTTP communication

### Other Source Types

- **URL** (`type: url`): For web pages
- **MCP server** (`type: mcp-server`): indexes the tools of one MCP server by asking it for them with the protocol's
  `tools/list` (`source.mcpServer.url`, `transport` `streamable-http` or `sse`, optional `name`). A tool server is not
  a registry and has no catalog API, so the operator's tool index for an MCPServer uses this type: `sse` through the
  stdio bridge, `streamable-http` for an HTTP server, on the port the server's Service exposes. Each tool becomes one
  document with the same text and metadata a registry source gives it. The tools are listed once per run, sorted by name,
  and the listing is bounded: at most 50 pages and 2000 tools in two minutes, and a repeated page cursor ends it. A
  server that does not finish describing its tools, or an address that does not speak MCP, fails the build with a
  reason; it never indexes a partial list or nothing. A server that asks for a credential is read with the one its
  `spec.registry.authSecretRef` names (`source.mcpServer.authSecretRef` and `authHeader`: a `bearer-token` key is sent as
  `Authorization: Bearer`, an `api-key` key in the header, the bearer token first). Credentials in the URL are never
  written to a status or an event. `mcp-registry` remains the source of an MCPGateway's tool index, which reads external
  registries and is unchanged.
- **MCP Registry** (`type: mcp-registry`): For indexing MCP tool descriptions
- **NATS KV** (`type: nats-kv`): For a key of a NATS KV bucket, which the operator uses for a crew's agent resumes

`type: s3` is in the schema and the indexer reads it, but it is not supported: it has no tests and no
documented credentials flow. Use git, document or url until it is.

## Indexing Pipeline

### Job Lifecycle

```
RAGSource Created/Updated
        │
        ▼
  Resolve EmbeddingModel CR
        │
        ▼
  Check delay period (spec.indexer.delay)
        │ (not yet elapsed → requeue)
        ▼
  Check ObservedGeneration vs metadata.generation
        │ (same → skip to verification)
        ▼
  Create Indexer Job
        │
        ▼
  Phase: "Indexing" - requeue every 10s to check job status
        │
        ▼
  Job completes → handleJobSuccess()
        │ - Update IndexingStats
        │ - Set Phase: "Ready"
        │ - Clear LastJobName
        │ - Deploy/update query service
        │ - Calculate NextIndexTime
        ▼
  Requeue for next reconcile (5 min default or scheduled)
```

### Build slots per embedding server

Several RAGSources often share one embedding server, and a binding change rebuilds all of
them at once. A CPU server cannot embed that much in parallel: requests slow down until they
time out and the rebuilds never finish. The operator therefore runs at most
`spec.defaults.maxIndexBuildsPerServer` index builds at a time against one embedding server
(default `2`, a positive integer in the cluster `KubemootConfig`; a value below 1 is ignored).

A RAGSource that finds every slot taken goes to phase `Queued`, and `status.message` says how
many builds the server is running. A RAGSource that already serves an index stays `Ready`
while its new index waits. Whether a slot is free is decided from the indexing Jobs that
exist (each carries the label `kubemoot.ai/embedding-server`, the namespace and name of the
bound ModelServer): a Queued RAGSource starts as soon as fewer Jobs than the limit are
running on that server. A Job that completed or failed holds no slot. An EmbeddingModel with
no bound server is not limited.

```yaml
apiVersion: kubemoot.ai/v1alpha1
kind: KubemootConfig
metadata:
  name: default
spec:
  defaults:
    maxIndexBuildsPerServer: 2
```

### Embedding requests

The indexer sends the embedding server at most `batchSize` texts per request, taken from the
EmbeddingModel's `spec.batchSize` (default `8`; the operator passes it as
`KUBEMOOT_EMBEDDING_BATCH_SIZE`, and the indexer uses 8 when it is not set). Small requests keep
each call short on a slow server. The client waits up to `KUBEMOOT_EMBEDDING_TIMEOUT` for one
request (default `300s`, sized for CPU servers); the timeout is a safety net, not flow control.

### Resuming a rebuild

A run that fails starts the source over: the indexer embeds every chunk again, because it
writes all chunks in one transaction and does not check which chunk ids already exist.
Chunk ids are deterministic (`ChunkIds`), so a repeated run overwrites the same rows rather than
adding copies, but it does not skip the chunks already stored. Resuming from the chunks already
embedded is not implemented.

### Indexer Internals (Java)

The indexer (`kubemoot/indexer/`) is a Spring Boot application that:

1. **Clones** the git repository using JGit
2. **Loads** documents from configured paths, filtering by `includePatterns`
3. **Chunks** text using Spring AI's `TokenTextSplitter` (512 chars, 50 overlap default)
4. **Embeds** chunks by calling the OpenAI-compatible `/v1/embeddings` API of the EmbeddingModel's server (Ollama and vLLM both serve it) and scales each vector to unit length
5. **Stores** vectors in pgvector using Spring AI's `PgVectorStore` (table: `data_{collection}`)

For document source types, step 2 includes calling the docling-serve sidecar to convert rich documents to markdown first.

### Environment Variables

The controller passes configuration to the indexer job via environment variables:

| Variable | Description |
|----------|-------------|
| `KUBEMOOT_SOURCE_TYPE` | Source type (git, document, etc.) |
| `KUBEMOOT_GIT_URL` | Git URL (git sources) |
| `KUBEMOOT_GIT_BRANCH` | Git branch (git sources) |
| `KUBEMOOT_GIT_PATHS` | Comma-separated paths to index (git sources) |
| `KUBEMOOT_URL` | Document URL (URL sources) |
| `KUBEMOOT_VECTORSTORE_HOST`, `_PORT`, `_DATABASE`, `_SCHEMA`, `_SSLMODE`, `_USER`, `_PASSWORD` | The namespace's login and where its schema is, each read from the `kubemoot-vectorstore` Secret |
| `KUBEMOOT_VECTORSTORE_COLLECTION` | Collection name (becomes table `data_{name}` in the schema) |
| `KUBEMOOT_EMBEDDING_ENDPOINT` | Embedding server base URL (the EmbeddingModel's `status.endpoint`) |
| `KUBEMOOT_EMBEDDING_MODEL` | Embedding model name |
| `KUBEMOOT_EMBEDDING_BATCH_SIZE` | Texts per embedding request (the EmbeddingModel's `spec.batchSize`; indexer default 8) |
| `KUBEMOOT_EMBEDDING_TIMEOUT` | Time one embedding request may take (indexer default `300s`; not set by the operator) |
| `KUBEMOOT_CHUNK_SIZE` | Chunk size in characters |
| `KUBEMOOT_CHUNK_OVERLAP` | Chunk overlap in characters |
| `KUBEMOOT_FORCE_REINDEX` | Bypass checksum check |
| `KUBEMOOT_DROP_COLLECTIONS` | Collections to delete instead of indexing (the cleanup Job, see below) |

## Query Service

The controller automatically deploys a query service for the RAGSources of each namespace. This provides the HTTP API that agents use for semantic search. Which engine runs it, and how many pods, is the cluster's choice: see [Query service engines](#query-service-engines).

### API Endpoints

| Endpoint | Method | Description |
|----------|--------|-------------|
| `/query` | POST | Semantic search. Body: `{"query": "...", "top_k": 5}` |
| `/mcp` | POST | MCP (streamable HTTP) with one tool, `<ragsource>_search(query, top_k)`. Runs the same similarity query as `/query` and returns each passage with its source path and score |
| `/info` | GET | Collection stats including `document_count` |
| `/health` | GET | Health check |

### Query service engines

The cluster chooses how query services run with `queryService.engine` in the
[KubemootConfig](../kubemootconfig-guide/#query-service) (the operator chart value of the same name). The default is `go`. The `python` engine stays
selectable with `queryService.engine: python` for one more release, then it is removed.

| | `go` (the default) | `python` (one more release) |
|---|---|---|
| Runs | one Deployment and Service per namespace that has RAGSources, `<namespace>-query` | one Deployment and Service per RAGSource, `<ragsource>-query` |
| Image | `images.queryServiceGo` (the RAGSource's `image` is not read: it names a Python image) | `images.queryService`, or the RAGSource's `spec.queryService.image` |
| `status.queryEndpoint` | `http://<ragsource>-query.<namespace>:<port>` | `http://<namespace>-query.<namespace>:<port>/sources/<ragsource>` |
| Memory | about 90 MiB a pod, so a crew with ten RAGSources runs about 900 MiB | a pod of a few tens of MiB per namespace, however many RAGSources it has |
| Vector store | the installation's pgvector store | the same store |
| Reranking, embedding fingerprint check | yes | no: the RAGSource says `RerankUnsupported` and its index is not checked against the model at query time |
| The contract | `<source>_search` at `/sources/<name>/mcp` | `<source>_search` at `/mcp` |

Everything an agent, the MCP gateway or the operator's own check calls is the same: the routes
under the endpoint (`/query`, `/info`, `/health`, `/mcp`) answer the same way, so the endpoint is
the only thing that changes. Every place that builds an endpoint before a RAGSource reports one (an
agent whose RAGSource is not applied yet, a coordinator's resume search) builds it the same way.

#### How the Go engine runs

The operator writes a registry ConfigMap, `<namespace>-query-registry`, from every RAGSource of
the namespace that has a query service: its name, the vector store's endpoint and the namespace's schema,
the collection, vector size, credentials directory, default result count, the embedding endpoint and model of the
index readers use, its fingerprint and its reranker. The Deployment mounts it as a directory, so a change reaches the running pods in
about a minute with no restart, and the service swaps to the new registry in one step. A pod keeps
the registry it has when a new one is invalid or a connection in it cannot be opened.

- **Adding or removing a RAGSource** adds or removes its entry. Nothing restarts.
- **An index swap** (see [When the embedding model changes](#when-the-embedding-model-changes))
  changes the entry's collection. The old collection is deleted only after every pod's `/ready`
  reports the registry version the operator wrote and the new collection for the RAGSource, so a
  pod that has not yet picked up the registry never loses its collection.
- **Credentials**: the namespace's `kubemoot-vectorstore` Secret is mounted once as a directory
  (`/etc/kubemoot/credentials/kubemoot-vectorstore`, files `username` and `password`). The service reads it again
  on every rescan, so a rotated Secret takes effect with no restart. A RAGSource is not listed while the Secret
  is missing or has no `password`, and a RAGSource that was listed keeps its entry while the Secret is briefly
  missing. The registry holds no password.
- **A RAGSource that cannot be served yet** (its EmbeddingModel is not ready) keeps the entry it
  had, or is left out until it can be.

**Ownership.** The Deployment, Service and ConfigMap of a namespace are owned by every RAGSource of
the namespace that has a query service (owner references, none of them the controller). Kubernetes
deletes an object only when all its owners are gone, so deleting the last RAGSource removes the
service and deleting one of three removes only its entry. The operator does not wait for garbage
collection: it rewrites the registry when a RAGSource is deleted, and deletes the group when none
is left or the last one sets `spec.queryService.enabled: false`.

**Settings are per namespace.** One service serves the namespace, so the fields of
`spec.queryService` resolve across the namespace's RAGSources the same way every time:

| Field | Under the Go engine |
|---|---|
| `enabled` | per RAGSource: `false` leaves it out of the registry and gives it no endpoint |
| `topK` | per RAGSource: its default result count in the registry (cut to 100) |
| `replicas` | the largest any RAGSource asks for |
| `port` | not read: the service always listens on 8000, so every endpoint is known before the Service exists |
| `resources` | the first RAGSource by name that sets them; without any, 20m and 32Mi requested, 500m and 256Mi limited |
| `image` | not read |

**Switching engines.** Set `queryService.engine` to `python` (or back to `go`) and each RAGSource's `status.queryEndpoint`
changes at once. Moving to `go`, a RAGSource's own Deployment and Service stay until the
namespace's new Deployment has rolled out, then they are deleted. Moving to `python` does the
reverse: the namespace's Deployment, Service and registry are deleted once every RAGSource there
has its own Deployment rolled out. A RAGSource named exactly like its namespace has a Python Deployment that
shares the name `<namespace>-query` with the group's; the operator replaces it, and tells the two
apart by the `kubemoot.ai/query-group` label only the group's objects carry.

### Status Integration

The query service URL is stored in `status.queryEndpoint`:

```yaml
status:
  phase: Ready
  ready: true
  queryEndpoint: http://kubectl-reference-query.homelab-pilot:8000
  indexingStats:
    documentCount: 112
    chunkCount: 823
    lastIndexed: "2026-02-07T15:30:00Z"
```

Under the Go engine the endpoint names the namespace's service and the RAGSource: `http://homelab-pilot-query.homelab-pilot:8000/sources/kubectl-reference`.

Agents reference RAGSources by name. The agent runtime resolves the name → `queryEndpoint` → calls `/query` with the user's question → injects results into the system prompt.

### Search tool

Each RAGSource that runs a query service is also offered as a tool. The controller generates an `MCPServer` named `<ragsource>-search` (owned by the RAGSource, so deleting the RAGSource deletes it) with `externalEndpoint` set to `<queryEndpoint>/mcp` and transport `http`. It copies the RAGSource's labels except those Helm and Flux own, so a gateway whose `mcpServerSelector` matches the crew's `app.kubernetes.io/instance` label registers it, and the tool appears as `<ragsource>_search`. An MCPServer of that name that the controller did not generate is left alone. Set `spec.queryService.enabled: false` and the tool is removed. RAGSources the operator creates for itself get no tool.

The gateway reaches the query service without a network policy of its own: the query service pod is neither a tool server nor a tool gateway, so the namespace baseline (`km-crew-internal`) admits the pods of the namespace, the gateway included. See [Network policies](../../concepts/network-policies/).

`/mcp` has no authentication, like `/query`: anything that can reach the query service's port can search it. The namespace network policy is the access control, so keep the generated policies on (see [Network policies](../../concepts/network-policies/)) when the RAGSource holds text you do not want every pod in the namespace to read.

The tool returns each passage inside a `<passage n="..." source="..." score="...">` block, and a passage cannot close its own block. A search that fails because of the database or an unexpected error returns a fixed message (`Search failed; the reference store is unavailable.`) and the detail goes to the query service's log; a missing collection and an embedding service failure are reported with their reason.

An agent opts in by listing `<ragsource>_search` in `spec.enabledTools`. Neither the RAGSource nor the Agent has a field for it.

## Vector Store Verification

The controller probes the query service every 5 minutes to verify that pgvector actually contains the expected data. This detects scenarios like database wipes, table drops, or storage failures that the controller wouldn't otherwise notice.

### How It Works

During each reconciliation of a Ready RAGSource:

1. Controller calls `GET {queryEndpoint}/info`
2. Parses `stats.document_count` from the JSON response
3. If `document_count` is 0 (or null) but the RAGSource was previously indexed:
   - Logs: `"Vector store data loss detected, triggering re-index"`
   - Resets `status.indexingStats.lastIndexed` to nil
   - Resets `status.observedGeneration` to 0
   - Triggers a new indexing job
4. If the query service is unreachable or returns an error, verification is **skipped** (fail-open to avoid false re-indexes)

### Why This Matters

Without verification, the controller only checks its own status fields (`LastIndexed`, `ObservedGeneration`). If pgvector data is lost externally, the controller thinks everything is fine because the status says "Ready" with a recent `LastIndexed` timestamp. This violates the Kubernetes reconciler contract of comparing desired state vs. observed state.

### Example: Recovery from Data Loss

```bash
# Drop a pgvector collection manually
kubectl exec -n pgvector deploy/pgvector -- \
  psql -U clusteragent -d vectors -c "DROP TABLE data_kubectl_reference;"

# Within 5 minutes, the controller detects the loss:
# "Vector store data loss detected for kubectl-reference, triggering re-index"

# A new indexer job is created, re-indexes the data, and the RAGSource
# returns to Ready with all documents restored.
```

### Verification Timing

- Default reconcile interval: **5 minutes** (when no schedule is set)
- Scheduled RAGSources: verified at each scheduled reconcile
- HTTP timeout: **5 seconds** (fast fail if query service is down)
- Fail-open: network errors skip verification rather than triggering unnecessary re-indexes

## Scheduling and Re-indexing

### Cron Schedule

```yaml
spec:
  indexer:
    schedule: "0 2 * * *"  # Daily at 2am
```

### Staggered Startup

Use `spec.indexer.delay` to prevent all RAGSources from indexing simultaneously:

```yaml
# First source: immediate
- name: kubectl-reference
  indexer:
    delay: "0s"

# Second source: wait 5 minutes
- name: helm-reference
  indexer:
    delay: "5m"
```

### Force Re-index

```yaml
spec:
  indexer:
    forceReindex: true  # Bypass checksum, always re-index
```

### Generation Tracking

The controller tracks `status.observedGeneration` against `metadata.generation`. When the spec changes (e.g., paths updated), the generation increments, triggering automatic re-indexing without needing `forceReindex`.

## Agent Integration

Agents consume RAGSources via the `ragSources` field in their spec:

```yaml
apiVersion: kubemoot.ai/v1alpha1
kind: Agent
metadata:
  name: k8s-workloads
spec:
  ragSources:
    - name: kubectl-reference
      topK: 3
    - name: helm-reference
      topK: 2
```

To search on demand instead, leave the source out of `ragSources` and list its search tool:

```yaml
spec:
  enabledTools: [kubectl-reference_search]
```

The agent then calls the tool when it needs reference text, and nothing is added to its system prompt. See [Agent Context](../../concepts/agent-context/#retrieved) for when to choose which, and [Retrieval mode per agent](../agent/#retrieval-mode-per-agent) for what each mode declares. Both modes call the same MCP tool, [the retrieval contract](../retrieval-contract/).

With `ragSources`, the agent runtime:
1. Resolves each RAGSource name → its MCP endpoint and tool (`<name>_search`; an external engine's own)
2. On each chat message, calls the search tool of every RAG source with the user's question
3. Injects retrieved context into the system prompt before calling the LLM
4. Skips sources with `topK <= 0`
5. Sends the binding's optional `threshold` (a minimum similarity from 0 to 1) with the query when one is set, so weak chunks never reach the prompt; when it leaves nothing, the prompt says no documentation matched. See [Agent: ragSources](../agent/#ragsources-threshold)

### What the prompt receives per chunk

The retrieved context is grouped by source. Each chunk sits under one line that names the document it came from, so the agent (and anyone reading its answer) can check a claim against the document:

```text
## Retrieved Context

### From: kubectl-reference

Document: website/content/en/docs/reference/kubectl/_index.md (https://github.com/kubernetes/website/blob/main/content/en/docs/reference/kubectl/_index.md)
<the chunk text>
```

The line is built from the metadata the indexer stored with the chunk:

| Source type | Metadata used | Label |
|-------------|---------------|-------|
| `git` | `file_path`, `repo_url`, `repo_path`, `ref` | the file path, and a link to the file on the indexed branch (`<repo URL>/blob/<ref>/<path>`) |
| `url`, `document` | `file_path` (the address the indexer fetched) | the address, once |
| other | `file_path`, `key` or `full_tool_name` | that identifier |

Missing fields degrade without an error: an index built before `repo_path` and `ref` were recorded links to the repository instead of the file until its source is next re-indexed, a repository address that is not http(s) gives the path alone, and a chunk with no metadata gets no label line (the source heading only). Credentials, query strings and fragments in an address are never copied (a signed URL keeps its secret in the query, so a URL source links to the address without it), a long path keeps its tail (the file name), and a link too long to read is left out. The `/blob/` link form works on GitHub and compatible hosts. Control, separator and invisible characters in a path are replaced by a space, and a path that holds one links to the repository rather than the file.

**Important:** Keep total RAG context manageable. With 3 sources at `topK=5` each, the system prompt can bloat to 25K characters, which degrades tool calling reliability with models like qwen2.5:32b.

For guidance on which RAGSources to assign to which agents, the split between coordinator-wide and Analyst-specific knowledge, and how to size `topK` in the context of a full crew design, see [Compose a Crew](../../user-guides/compose-a-crew/).

## Troubleshooting

### RAGSource stuck in "Indexing"

Check the indexer job and pod logs:
```bash
kubectl get jobs -l kubemoot.ai/ragsource=kubectl-reference
kubectl logs job/kubectl-reference-indexer-<timestamp>
```

Common causes:
- Indexer image not pullable (check `imagePullSecrets`)
- Git clone fails (check URL, branch, credentials)
- Embedding server unreachable (check the EmbeddingModel's `status.endpoint`)
- Phase `Queued` is not stuck: the embedding server is running its limit of index builds (see Build slots per embedding server)
- A crew has no resume index: the operator makes `crew-<crew>-resumes` only for a crew that has a `Crew` resource,
  because the indexer Job dials the crew's bus account with a credential the operator mints only for such a crew. A
  draft crew with no Crew resource holds no discussions and gets no resume index; one an earlier release made is
  removed, with its Job and pod, on the coordinator's next reconcile.
- An indexing pod never starts (a Secret it mounts that does not exist, an image that cannot be pulled, no node that
  fits): a pod that cannot start never fails, so the operator reads the pod's own state. A Pending pod older than two
  minutes whose container cannot be made or whose image cannot be pulled, or that mounts a Secret or ConfigMap that does
  not exist, is a failed build, since waiting does not clear those. A pod that cannot be scheduled is the normal state
  while an autoscaler (cluster-autoscaler, Karpenter) adds a node, so it is a failed build only after it has had no node
  that fits for thirty minutes, measured from when it became unschedulable: the Job is deleted, the reason is on the RAGSource, and
  the next attempt waits out the backoff below. Every indexing Job also carries `activeDeadlineSeconds` (six hours) as a
  safety net for a Job that runs and makes no progress.
- The indexing job keeps failing: the RAGSource is `Error`, and its message and `status.indexFailures` say why (the
  indexer's own error line, taken from the last log lines Kubernetes keeps in the pod's termination message). The
  operator does not start a job every minute: it waits a minute after the first failure and twice as long after each
  one, up to 30 minutes (`status.indexFailures.retryAfter` is the earliest next attempt). The wait ends at once when
  the RAGSource's spec or the indexer image changes, and a job that completes clears the record. A new index that is discarded because the embedding model changed under it, or that the indexer reports as unchanged, counts as a failure of the run too, so a model that keeps changing is not retried every minute.
- The vector store cannot be reached or provisioned: the RAGSource is `Pending` with the reason; check KubemootConfig `spec.vectorStore`, its administrator Secret and `kubemoot_vectorstore_provisions_total`

### Query service returns null documents

The `/info` endpoint returning `"document_count": null` means the pgvector table doesn't exist. The vector store verification will detect this and trigger re-indexing automatically within 5 minutes.

### A RAGSource waits for the vector store

`status.message` reads `Waiting for the vector store: ...`. The installation has no `spec.vectorStore` in its
KubemootConfig, its endpoint cannot be read, its administrator Secret is missing or lacks `username` or `password`,
the database refuses the administrator, the extension `vector` is not available in it, or the namespace's store is
being removed (a namespace of that name was deleted a moment ago). The message carries the database's own reason.

### Indexer JGit HOME error

If you see `Creating directories for /.config/jgit failed`, the indexer container needs `HOME=/data`. The operator sets this automatically, but custom indexer images must ensure a writable home directory.

## Example Deployment

Measured on the reference homelab, which runs 5 active RAGSources. Document and chunk
counts are a live snapshot of that cluster's indexed sources at time of writing and
will drift as those upstream docs change and get re-indexed; treat the shape (how many
sources, roughly how dense the chunking is) as the useful signal, not the exact counts.

| Name | Source | Documents | Chunks |
|------|--------|-----------|--------|
| kubectl-reference | kubernetes/website | 112 | 823 |
| helm-reference | helm/helm-www | 96 | 235 |
| talos-reference | siderolabs/talos | 54 | 142 |
| prometheus-reference | prometheus/docs | ~100 | 334 |
| proxmox-reference | proxmox/pve-docs | ~10 | 5 |

All use the `nomic-embed-text` embedding model and the installation's pgvector store, with vector store verification running every 5 minutes.
