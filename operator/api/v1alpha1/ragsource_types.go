/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package v1alpha1

import (
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// RAGSourceType defines the type of source
type RAGSourceType string

const (
	// RAGSourceTypeGit is a git repository source
	RAGSourceTypeGit RAGSourceType = "git"
	// RAGSourceTypeS3 is an S3 bucket source
	RAGSourceTypeS3 RAGSourceType = "s3"
	// RAGSourceTypeURL is a URL source
	RAGSourceTypeURL RAGSourceType = "url"
	// RAGSourceTypeMCPRegistry is an MCP registry source for tool indexing
	RAGSourceTypeMCPRegistry RAGSourceType = "mcp-registry"
	// RAGSourceTypeMCPServer is an MCP server whose tools are indexed with the protocol's tools/list
	RAGSourceTypeMCPServer RAGSourceType = "mcp-server"
	// RAGSourceTypeDocument is a document source (PDF, DOCX, PPTX, images) converted via docling
	RAGSourceTypeDocument RAGSourceType = "document"
	// RAGSourceTypeNatsKV is a NATS KV bucket source
	RAGSourceTypeNatsKV RAGSourceType = "nats-kv"
)

// GitSource defines a git repository source
type GitSource struct {
	// URL is the git repository URL
	// +kubebuilder:validation:Required
	URL string `json:"url"`

	// Branch is the git branch to use
	// +kubebuilder:default=main
	// +optional
	Branch string `json:"branch,omitempty"`

	// Paths are glob patterns for files to include
	// +optional
	Paths []string `json:"paths,omitempty"`

	// SecretRef references a secret containing git credentials
	// +optional
	SecretRef string `json:"secretRef,omitempty"`
}

// S3Source defines an S3 bucket source
type S3Source struct {
	// Bucket is the S3 bucket name
	// +kubebuilder:validation:Required
	Bucket string `json:"bucket"`

	// Prefix is the S3 key prefix to use
	// +optional
	Prefix string `json:"prefix,omitempty"`

	// Region is the AWS region
	// +optional
	Region string `json:"region,omitempty"`

	// Endpoint is a custom S3 endpoint (for S3-compatible stores)
	// +optional
	Endpoint string `json:"endpoint,omitempty"`

	// SecretRef references a secret containing AWS credentials
	// +optional
	SecretRef string `json:"secretRef,omitempty"`
}

// URLSource defines a URL source
type URLSource struct {
	// URLs is a list of URLs to fetch
	// +kubebuilder:validation:Required
	URLs []string `json:"urls"`
}

// DocumentSource defines a document source for rich document conversion
// Documents are converted to markdown via docling-serve sidecar
type DocumentSource struct {
	// URLs of documents to convert (PDF, DOCX, PPTX, HTML, images)
	// +kubebuilder:validation:Required
	// +kubebuilder:validation:MinItems=1
	URLs []string `json:"urls"`

	// DisableOCR skips OCR for text-based PDFs (faster)
	// +kubebuilder:default=false
	// +optional
	DisableOCR bool `json:"disableOcr,omitempty"`
}

// NatsKVSource defines a NATS KV bucket source
type NatsKVSource struct {
	// Bucket is the NATS KV bucket name
	// +kubebuilder:validation:Required
	Bucket string `json:"bucket"`

	// Key is the key within the bucket
	// +kubebuilder:validation:Required
	Key string `json:"key"`

	// ContentHash is a SHA-256 hash of the NATS KV data content.
	// Updated by the agent controller when resume data changes,
	// causing spec generation to increment and triggering re-indexing.
	// +optional
	ContentHash string `json:"contentHash,omitempty"`
}

// RAGMCPRegistrySource defines an MCP registry source for tool indexing in RAGSource
// This is distinct from MCPRegistrySource in MCPGateway which includes a Name field
type RAGMCPRegistrySource struct {
	// URL is the MCP registry API endpoint (e.g., https://api.mcp.run)
	// +kubebuilder:validation:Required
	URL string `json:"url"`

	// Type is the registry protocol type (mcp-run, smithery, custom)
	// +kubebuilder:validation:Enum=mcp-run;smithery;custom
	// +kubebuilder:default=mcp-run
	// +optional
	Type string `json:"type,omitempty"`

	// AuthSecretRef references a secret for registry authentication
	// +optional
	AuthSecretRef string `json:"authSecretRef,omitempty"`

	// Filter restricts which servers/tools to index
	// +optional
	Filter *RAGMCPRegistryFilter `json:"filter,omitempty"`
}

// MCP transports an MCP server source can be read over.
const (
	// MCPServerTransportStreamableHTTP is streamable HTTP at the server's /mcp.
	MCPServerTransportStreamableHTTP = "streamable-http"
	// MCPServerTransportSSE is SSE at the server's /sse, which is what the stdio bridge serves.
	MCPServerTransportSSE = "sse"
)

// RAGMCPServerSource defines an MCP server whose tools a RAGSource indexes. The indexer asks the
// server for them with the MCP protocol's tools/list; a tool server is not a registry, and nothing
// calls a registry API on it.
type RAGMCPServerSource struct {
	// URL is the server's base address, for example http://fetch-mcp.tools.svc:8080
	// +kubebuilder:validation:Required
	URL string `json:"url"`

	// Transport is how the server speaks MCP: streamable-http (at /mcp) or sse (at /sse, the stdio bridge).
	// +kubebuilder:validation:Enum=streamable-http;sse
	// +kubebuilder:default=streamable-http
	// +optional
	Transport string `json:"transport,omitempty"`

	// Name is the server name its tools are filed under. The host of the URL when empty.
	// +optional
	Name string `json:"name,omitempty"`

	// AuthSecretRef references a Secret with the credential the server asks for: a "bearer-token" key
	// (sent as Authorization: Bearer) or an "api-key" key (sent in authHeader); a bearer token wins.
	// It is the same Secret, and the same keys, an MCPServer's registry names for the gateway.
	// +optional
	AuthSecretRef string `json:"authSecretRef,omitempty"`

	// AuthHeader names the header that carries the Secret's "api-key". X-API-Key when empty.
	// +optional
	AuthHeader string `json:"authHeader,omitempty"`
}

// RAGMCPRegistryFilter defines filters for MCP registry indexing in RAGSource
type RAGMCPRegistryFilter struct {
	// Categories limits to specific tool categories (e.g., ["kubernetes", "database"])
	// +optional
	Categories []string `json:"categories,omitempty"`

	// MinRating filters by minimum tool rating (as string, e.g., "4.0")
	// +optional
	MinRating string `json:"minRating,omitempty"`
}

// SourceConfig defines the document source configuration
type SourceConfig struct {
	// Type is the source type (git, s3, url, mcp-registry, mcp-server, document, nats-kv). It is required
	// unless the RAGSource uses an external engine, which owns its own content.
	// +kubebuilder:validation:Enum=git;s3;url;mcp-registry;mcp-server;document;nats-kv
	// +optional
	Type RAGSourceType `json:"type,omitempty"`

	// Git is the git source configuration
	// +optional
	Git *GitSource `json:"git,omitempty"`

	// S3 is the S3 source configuration
	// +optional
	S3 *S3Source `json:"s3,omitempty"`

	// URL is the URL source configuration
	// +optional
	URL *URLSource `json:"url,omitempty"`

	// MCPRegistry is the MCP registry source configuration for tool indexing
	// +optional
	MCPRegistry *RAGMCPRegistrySource `json:"mcpRegistry,omitempty"`

	// MCPServer is the MCP server whose tools are indexed (tool indexing of one server)
	// +optional
	MCPServer *RAGMCPServerSource `json:"mcpServer,omitempty"`

	// Document is the document source configuration for rich document conversion
	// +optional
	Document *DocumentSource `json:"document,omitempty"`

	// NatsKV is the NATS KV source configuration
	// +optional
	NatsKV *NatsKVSource `json:"natsKV,omitempty"`
}

// ChunkingConfig defines how documents are chunked
type ChunkingConfig struct {
	// ChunkSize is the target chunk size in characters
	// +kubebuilder:validation:Minimum=100
	// +kubebuilder:default=512
	// +optional
	ChunkSize int32 `json:"chunkSize,omitempty"`

	// ChunkOverlap is the overlap between chunks in characters
	// +kubebuilder:validation:Minimum=0
	// +kubebuilder:default=50
	// +optional
	ChunkOverlap int32 `json:"chunkOverlap,omitempty"`
}

// IndexerScriptSource defines where to get the indexer script from
type IndexerScriptSource struct {
	// ConfigMapRef references a ConfigMap containing the script
	// +optional
	ConfigMapRef *corev1.LocalObjectReference `json:"configMapRef,omitempty"`

	// Inline is the script content embedded in the RAGSource
	// +optional
	Inline string `json:"inline,omitempty"`

	// ScriptKey is the key in the ConfigMap (default: indexer.py)
	// +kubebuilder:default=indexer.py
	// +optional
	ScriptKey string `json:"scriptKey,omitempty"`
}

// QueryServiceConfig defines the query service deployment configuration
type QueryServiceConfig struct {
	// Enabled controls whether to auto-deploy a query service for this RAGSource
	// +kubebuilder:default=true
	// +optional
	Enabled *bool `json:"enabled,omitempty"`

	// Image overrides the query service container image for this RAGSource.
	// Empty means the KubemootConfig default (kept current by CI); no schema
	// default here, or every RAGSource would silently pin its own copy.
	// +optional
	Image string `json:"image,omitempty"`

	// Replicas is the number of query service replicas
	// +kubebuilder:default=1
	// +optional
	Replicas int32 `json:"replicas,omitempty"`

	// Port is the HTTP port for the query service
	// +kubebuilder:default=8000
	// +optional
	Port int32 `json:"port,omitempty"`

	// Resources defines resource requirements for the query service
	// +optional
	Resources *corev1.ResourceRequirements `json:"resources,omitempty"`

	// TopK is the default number of results to return
	// +kubebuilder:default=5
	// +optional
	TopK int32 `json:"topK,omitempty"`
}

// IndexerConfig defines the indexer job configuration
type IndexerConfig struct {
	// Image is the indexer container image. Leave empty to use the operator's
	// KubemootConfig image (Spec.Images.Indexer) — do NOT hardcode a default
	// here: a stale literal (was indexer:0.7.0) silently overrides KubemootConfig
	// because the Job-image priority is Spec.Indexer.Image > KubemootConfig, so a
	// CRD default makes the field always "set" and pins every RAGSource to a dead
	// tag. Empty → operator resolves the current indexer image.
	// +optional
	Image string `json:"image,omitempty"`

	// Script defines a custom indexer script (Mode 2 or 3)
	// If not specified, uses the default indexer (Mode 1: declarative)
	// +optional
	Script *IndexerScriptSource `json:"script,omitempty"`

	// Schedule is the cron schedule for re-indexing (optional)
	// +optional
	Schedule string `json:"schedule,omitempty"`

	// Delay is the duration to wait before first indexing (e.g., "5m", "1h", "30s")
	// This allows staggering of indexing jobs to avoid resource contention.
	// Format: Unix duration (1s, 5m, 2h, 1d)
	// +kubebuilder:validation:Pattern=`^(\d+[smhd])?$`
	// +optional
	Delay string `json:"delay,omitempty"`

	// ForceReindex bypasses checksum-based change detection and always runs indexing.
	// Default: false (use checksum to skip indexing if source unchanged)
	// +kubebuilder:default=false
	// +optional
	ForceReindex bool `json:"forceReindex,omitempty"`

	// Resources defines resource requirements for the indexer job
	// +optional
	Resources *corev1.ResourceRequirements `json:"resources,omitempty"`

	// Env is additional environment variables for the indexer
	// +optional
	Env []corev1.EnvVar `json:"env,omitempty"`

	// ServiceAccountName is the service account for the indexer job
	// +optional
	ServiceAccountName string `json:"serviceAccountName,omitempty"`

	// TTLSecondsAfterFinished is how long to keep completed jobs
	// +kubebuilder:default=3600
	// +optional
	TTLSecondsAfterFinished *int32 `json:"ttlSecondsAfterFinished,omitempty"`

	// BackoffLimit is the number of retries before marking as failed
	// +kubebuilder:default=3
	// +optional
	BackoffLimit *int32 `json:"backoffLimit,omitempty"`
}

// RAGEngineConfig chooses the engine that serves a RAGSource. Without it the operator indexes the
// source and runs a query service over the index.
type RAGEngineConfig struct {
	// External serves the RAGSource from a retrieval engine you run, through the retrieval
	// contract (docs/reference/retrieval-contract.md): an MCP server with the <source>_search tool.
	// Kubemoot does not index or embed for it, so the embedding model, the source, the indexer,
	// chunking, reranking and the query service do not apply: the engine owns its embeddings.
	// +optional
	External *ExternalEngine `json:"external,omitempty"`
}

// ExternalEngine is a retrieval engine outside Kubemoot.
type ExternalEngine struct {
	// URL is the engine's MCP endpoint (streamable HTTP).
	// +kubebuilder:validation:Required
	// +kubebuilder:validation:Pattern=`^https?://[^\s]+$`
	URL string `json:"url"`

	// Tool is the name of the engine's search tool. It defaults to <name>_search, the name the
	// contract gives it.
	// +optional
	Tool string `json:"tool,omitempty"`
}

// RAGSourceSpec defines the desired state of RAGSource
// +kubebuilder:validation:XValidation:rule="(has(self.engine) && has(self.engine.external)) || (has(self.source) && has(self.source.type) && has(self.embeddingModelRef))",message="source.type and embeddingModelRef are required unless engine.external is set"
// +kubebuilder:validation:XValidation:rule="!(has(self.engine) && has(self.engine.external)) || (!has(self.rerank) && !has(self.indexer) && !has(self.chunking) && !has(self.queryService))",message="an external engine owns its indexing, ranking and serving: set no rerank, indexer, chunking or queryService"
type RAGSourceSpec struct {
	// Engine chooses who serves the RAGSource. Leave it out for the Kubemoot engine.
	// +optional
	Engine *RAGEngineConfig `json:"engine,omitempty"`

	// Source defines where to get documents from. Its type is required unless the RAGSource
	// uses an external engine.
	// +optional
	Source SourceConfig `json:"source,omitempty"`

	// EmbeddingModelRef references the EmbeddingModel to use. It is required unless the
	// RAGSource uses an external engine, which owns its embeddings.
	// +optional
	EmbeddingModelRef string `json:"embeddingModelRef,omitempty"`

	// Rerank orders the candidates of every search with a cross-encoder. Only the Go query
	// service reranks; the Python one, kept for one more release, serves without it and says
	// so in the RerankUnsupported condition.
	// +optional
	Rerank *RerankConfig `json:"rerank,omitempty"`

	// Chunking defines how to chunk documents
	// +optional
	Chunking *ChunkingConfig `json:"chunking,omitempty"`

	// Indexer defines the indexer job configuration
	// If not specified, uses defaults (Kubemoot indexer image, declarative mode)
	// +optional
	Indexer *IndexerConfig `json:"indexer,omitempty"`

	// QueryService defines the query service deployment configuration
	// By default, a query service is auto-deployed for each RAGSource
	// +optional
	QueryService *QueryServiceConfig `json:"queryService,omitempty"`
}

// RerankConfig asks for the candidates of a search to be reranked by a cross-encoder before the
// best are returned.
type RerankConfig struct {
	// ModelRef references the RerankModel to rerank with, in the RAGSource's namespace, else
	// the operator's namespace, never another tenant's.
	// +kubebuilder:validation:Required
	// +kubebuilder:validation:MinLength=1
	ModelRef string `json:"modelRef"`

	// Candidates is how many passages the vector search fetches for the reranker to order. The
	// best topK of them are returned. A search asking for more than this fetches that many.
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=100
	// +kubebuilder:default=20
	// +optional
	Candidates int32 `json:"candidates,omitempty"`
}

// IndexingStats contains statistics from the last indexing run
type IndexingStats struct {
	// DocumentCount is the number of documents indexed
	DocumentCount int32 `json:"documentCount,omitempty"`

	// ChunkCount is the number of chunks created
	ChunkCount int32 `json:"chunkCount,omitempty"`

	// Duration is how long indexing took
	Duration string `json:"duration,omitempty"`

	// LastIndexed is when indexing last completed
	LastIndexed *metav1.Time `json:"lastIndexed,omitempty"`
}

// RAGSourceStatus defines the observed state of RAGSource
type RAGSourceStatus struct {
	// Phase is the current phase (Pending, Queued, Indexing, Ready, Error)
	Phase string `json:"phase,omitempty"`

	// Ready indicates if the RAG source is ready for queries
	Ready bool `json:"ready,omitempty"`

	// QueryEndpoint is the URL for the auto-deployed query service
	// Agents use this endpoint to perform semantic search
	// +optional
	QueryEndpoint string `json:"queryEndpoint,omitempty"`

	// IndexingStats contains statistics from the last indexing run
	// +optional
	IndexingStats *IndexingStats `json:"indexingStats,omitempty"`

	// LastJobName is the name of the last indexing job
	LastJobName string `json:"lastJobName,omitempty"`

	// NextIndexTime is when the next scheduled indexing will occur
	// +optional
	NextIndexTime *metav1.Time `json:"nextIndexTime,omitempty"`

	// DelayUntil is when the initial delay period ends
	// If set and in the future, indexing will not start until this time
	// +optional
	DelayUntil *metav1.Time `json:"delayUntil,omitempty"`

	// Topics are keywords extracted from the indexed content.
	// Used for automatic RAGSource-to-Agent matching via ragAutoDiscover.
	// Populated by the indexer during indexing.
	// +optional
	Topics []string `json:"topics,omitempty"`

	// ObservedGeneration is the generation of the spec that was last indexed.
	// Used to detect spec changes and trigger re-indexing automatically.
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// LastIndexedChecksum is the checksum of the source data from the last successful indexing
	// Used to skip re-indexing when source hasn't changed
	// +optional
	LastIndexedChecksum string `json:"lastIndexedChecksum,omitempty"`

	// Index is the index readers query: the collection it is stored in and what
	// produced its vectors. The query service reads this collection and embeds a
	// question with this model through this endpoint, so a reader never compares
	// vectors from two different embedding models.
	// +optional
	Index *IndexProvenance `json:"index,omitempty"`

	// Building is the index the operator is building beside Index because the
	// EmbeddingModel is now served another way. Readers stay on Index until this
	// one is complete, then Index takes its place.
	// +optional
	Building *IndexProvenance `json:"building,omitempty"`

	// RetiredCollections are collections no reader uses any more, waiting for the
	// operator to delete them once the query service reads Index.
	// +optional
	RetiredCollections []string `json:"retiredCollections,omitempty"`

	// IndexFailures records the indexing jobs that failed one after another, so the operator
	// waits longer before each new attempt instead of starting a job every minute. It is cleared
	// when a job succeeds, when the RAGSource's spec changes and when the indexer image changes.
	// +optional
	IndexFailures *IndexFailures `json:"indexFailures,omitempty"`

	// Message provides additional status information
	Message string `json:"message,omitempty"`

	// Conditions represent the latest available observations
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// IndexFailures describes the run of failed indexing jobs of a RAGSource.
type IndexFailures struct {
	// Count is the number of indexing jobs that failed in a row.
	Count int32 `json:"count"`

	// LastTime is when the latest of them failed.
	LastTime metav1.Time `json:"lastTime"`

	// Reason is why the latest one failed: the error the indexer reported, or the job's own
	// condition message when the indexer reported none.
	// +optional
	Reason string `json:"reason,omitempty"`

	// RetryAfter is the earliest time the next job may start.
	RetryAfter metav1.Time `json:"retryAfter"`

	// Generation is the RAGSource generation the jobs failed under; a changed spec is tried at once.
	Generation int64 `json:"generation"`

	// IndexerImage is the indexer image the jobs failed with; another image is tried at once.
	// +optional
	IndexerImage string `json:"indexerImage,omitempty"`
}

// IndexProvenance records what produced an index.
type IndexProvenance struct {
	// Collection is where the index is stored in the vector store.
	Collection string `json:"collection"`

	// Schema is the namespace's schema in the installation's vector store that
	// holds the collection. An index recorded without a schema was written to a
	// store the RAGSource named itself, which no longer exists, so it is rebuilt.
	// +optional
	Schema string `json:"schema,omitempty"`

	// Base is the collection name the operator derived from the RAGSource's name
	// when the index was built. A rebuild stores its index in a collection named
	// from it.
	// +optional
	Base string `json:"base,omitempty"`

	// Model is the embedding model name the vectors came from.
	Model string `json:"model"`

	// Server is the ModelServer that served the embedding model.
	// +optional
	Server string `json:"server,omitempty"`

	// Endpoint is where the embedding model was reached. It follows the server
	// if the server moves, without changing the index.
	// +optional
	Endpoint string `json:"endpoint,omitempty"`

	// Dimensions is the vector size.
	// +optional
	Dimensions int32 `json:"dimensions,omitempty"`

	// Identity is what served the embedding model when the index was built.
	// +optional
	Identity *ModelIdentity `json:"identity,omitempty"`

	// Fingerprint is the measurement of the embedding model the vectors came from. The query
	// service embeds the probe texts again and compares; a source whose live model no longer
	// matches is not ready, so a question is never compared with vectors of another model.
	// +optional
	Fingerprint *EmbeddingFingerprint `json:"fingerprint,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:shortName=rag
// +kubebuilder:printcolumn:name="Source",type=string,JSONPath=`.spec.source.type`
// +kubebuilder:printcolumn:name="Ready",type=boolean,JSONPath=`.status.ready`
// +kubebuilder:printcolumn:name="Documents",type=integer,JSONPath=`.status.indexingStats.documentCount`
// +kubebuilder:printcolumn:name="QueryEndpoint",type=string,JSONPath=`.status.queryEndpoint`,priority=1
// +kubebuilder:printcolumn:name="Phase",type=string,JSONPath=`.status.phase`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`

// RAGSource is the Schema for the ragsources API
type RAGSource struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   RAGSourceSpec   `json:"spec,omitempty"`
	Status RAGSourceStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true

// RAGSourceList contains a list of RAGSource
type RAGSourceList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []RAGSource `json:"items"`
}

func init() {
	registerTypes(&RAGSource{}, &RAGSourceList{})
}
