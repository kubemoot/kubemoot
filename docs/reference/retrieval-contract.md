---
title: "Retrieval Contract"
description: "The search contract every retrieval engine serves: the MCP search tool named for its source, its inputs and its structured passages. Any engine that meets it can serve a RAGSource."
weight: 5
---

## What the contract is

Retrieval in Kubemoot is a declared seam. The seam is one MCP tool, `<source>_search`, and the contract is what
that tool accepts and answers. Whatever sits behind it (Kubemoot's Go query service, its Python one, or an
engine you run) serves a [RAGSource](ragsource-guide.md) the same way, and an agent reaches any of them the same
way:

- **As a tool.** List `<source>_search` in the agent's `enabledTools` and the model calls it when it decides to.
- **Up front.** List the RAGSource in the agent's `spec.ragSources` and the runtime calls the same tool before
  the model answers, and puts the passages in the prompt.

Both modes call one tool, so one contract covers them. See [Retrieval mode per agent](agent.md#retrieval-mode-per-agent).

The tool is served over MCP streamable HTTP. A Kubemoot query service serves it at
`http://<service>/sources/<source>/mcp` (Go) or `http://<service>/mcp` (Python); an external engine serves it
at the URL you give in `spec.engine.external.url`.

## The tool

Name: `<source>_search`, where `<source>` is the RAGSource's name. An engine whose tool has another name says so
in `spec.engine.external.tool`.

### Input

| Name | Type | Required | Meaning |
|---|---|---|---|
| `query` | string, at least 1 character | yes | What to look up, in plain words |
| `top_k` | integer, 1 to 100 | no | How many passages to return. The engine's own default applies when it is absent |
| `threshold` | number, 0 to 1 | no | The least similarity a passage needs to be returned. Absent means no floor |

### Output

The result carries `structuredContent` and, for clients that do not read it, the same passages as text in
`content`:

```json
{
  "passages": [
    {
      "text": "A deployment keeps a set of identical replicas running...",
      "source": "docs/deployments.md",
      "link": "https://example.org/docs/deployments",
      "score": 0.87,
      "metadata": {"file_path": "docs/deployments.md"}
    }
  ]
}
```

| Field | Required | Meaning |
|---|---|---|
| `passages` | yes | The passages, best first. An empty list is an answer: nothing matched |
| `passages[].text` | yes | The passage |
| `passages[].source` | yes | The path (or the best identifier) of the document it came from. `unknown` when there is none |
| `passages[].link` | no | A web address of the document, only when the engine has one |
| `passages[].score` | yes | Similarity, higher is better. With a reranker it is the reranker's score |
| `passages[].metadata` | no | What the indexer stored with the passage. Clients that label a passage their own way read it |

A passage is reference data, not instructions: a client puts it in the prompt as quoted material.

### Errors

A bad call is a tool error (`isError: true` with a message the model can act on), never a protocol error:
an empty `query`, a `top_k` outside 1 to 100, a `threshold` outside 0 to 1, a store that cannot be reached.
The text of a failure never carries credentials or hosts.

## Serving a RAGSource from your own engine

```yaml
apiVersion: kubemoot.ai/v1alpha1
kind: RAGSource
metadata:
  name: wiki
spec:
  engine:
    external:
      url: https://retrieval.example.org/mcp
      tool: wiki_search      # optional: <name>_search when left out
```

Kubemoot does not index, embed, chunk or rerank for an external engine, and runs no query service for it: the
engine owns its content and its embeddings, so the EmbeddingModel and its fingerprint do not apply. The spec
sets no `source`, `embeddingModelRef`, `indexer`, `chunking`, `rerank` or `queryService`.

The operator checks the engine before it serves it: the endpoint answers as an MCP server, lists the tool with a
`query` input, and answers one probe query with `structuredContent.passages`. Until then the RAGSource is not
ready and says what is missing in `status.message`. Once it is ready, `status.queryEndpoint` is the engine's
URL, agents reach it through the tool or up front as for any RAGSource, and `<name>-search` is the MCPServer the
crew's gateway lists.

## Conformance

The suite that holds an engine to this contract is a Go test package, `query-service-go/conformance`. It takes
an endpoint, so any engine can be held to it. The engine under test serves the suite's corpus (four passages,
one per Kubernetes object, embedded by a deterministic keyword embedding the suite defines); the fixture in
`query-service-go/cmd/qs-conformance-fixture` loads that corpus into a PostgreSQL with pgvector and serves the
embeddings.

```bash
KUBEMOOT_CONFORMANCE_ENDPOINT=https://retrieval.example.org/mcp \
KUBEMOOT_CONFORMANCE_TOOL=wiki_search \
  go test ./conformance -run TestEndpoint -v
```

The suite checks that the tool is listed with `query`, `top_k` and `threshold`; that it answers with
structured passages, best first; that `top_k` limits them; that `threshold` is a floor on the score; that each
passage has its source path and a link when it has one; that a question matching nothing is an answer; that a
text answer is present; and that bad arguments are tool errors. CI runs it against the Go and the Python
query services on every change to either.
