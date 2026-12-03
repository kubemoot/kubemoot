// Package registry reads the per-crew source registry the operator writes, resolves
// each source's connection, and swaps the whole set atomically when the file changes.
package registry

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
)

// The result counts a query may ask for, and the count it gets when it names none and the
// source sets no default.
const (
	MinTopK     = 1
	MaxTopK     = 100
	DefaultTopK = 5
)

// ClampTopK keeps a configured result count inside what a query accepts.
func ClampTopK(n int) int { return max(MinTopK, min(n, MaxTopK)) }

// identifierRE is a schema name that is safe to put in a search path: an unquoted
// PostgreSQL identifier.
var identifierRE = regexp.MustCompile(`^[a-z_][a-z0-9_]{0,62}$`)

// nameRE is a source name that is safe in a URL path segment (a Kubernetes name).
var nameRE = regexp.MustCompile(`^[a-z0-9]([a-z0-9.-]*[a-z0-9])?$`)

// VectorStore says where a source's vectors live.
type VectorStore struct {
	Type     string `json:"type"`
	Endpoint string `json:"endpoint"`
	// Schema is the PostgreSQL schema the collection's table is in; the connection's
	// search path is set to it. Empty leaves the role's own search path.
	Schema string `json:"schema,omitempty"`
	// SSLMode is the PostgreSQL sslmode of the connection; empty leaves the driver's default.
	SSLMode    string `json:"sslMode,omitempty"`
	Collection string `json:"collection"`
	Dimensions int    `json:"dimensions"`
	// CredentialsDir is a mounted Secret directory holding the files "username" and
	// "password". Registry files carry no secrets.
	CredentialsDir string `json:"credentialsDir,omitempty"`
}

// Embedding says how to embed a question for a source: the OpenAI-compatible
// embeddings endpoint and the model the source's vectors were made with.
type Embedding struct {
	Endpoint string `json:"endpoint"`
	Model    string `json:"model"`
	// Fingerprint is how the model embedded the probe texts when the index was built: the
	// service embeds the texts again and compares with the vectors of its schema's fingerprint
	// table, and a source whose model no longer matches is not ready. Nil leaves the source
	// unchecked.
	Fingerprint *Fingerprint `json:"fingerprint,omitempty"`
}

// Fingerprint names a measurement of an embedding model and carries the probe texts it embedded.
type Fingerprint struct {
	ID       string   `json:"id"`
	ProbeSet string   `json:"probeSet"`
	Texts    []string `json:"texts"`
}

// The rerank protocols a source may name.
const (
	RerankProtocolVLLM = "vllm"
	RerankProtocolTEI  = "tei"
)

// Rerank says how the candidates of a search are reordered by a cross-encoder.
type Rerank struct {
	Endpoint string `json:"endpoint"`
	Model    string `json:"model"`
	Protocol string `json:"protocol"`
	// Candidates is how many passages the vector search fetches for the reranker to order.
	Candidates int `json:"candidates"`
}

// Source is one RAGSource a crew's query service serves.
type Source struct {
	Name        string      `json:"name"`
	Namespace   string      `json:"namespace"`
	VectorStore VectorStore `json:"vectorStore"`
	Embedding   Embedding   `json:"embedding"`
	DefaultTopK int         `json:"defaultTopK,omitempty"`
	// Rerank reorders the candidates of a search; nil serves vector order.
	Rerank *Rerank `json:"rerank,omitempty"`
}

// File is the registry file's content.
type File struct {
	Sources []Source `json:"sources"`
}

// Parse reads and validates a registry file. Unknown fields are an error, so a
// misspelled key cannot silently leave a default in place.
func Parse(data []byte) (*File, error) {
	var f File
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&f); err != nil {
		return nil, fmt.Errorf("registry: %w", err)
	}
	seen := map[string]bool{}
	for i := range f.Sources {
		if err := validate(&f.Sources[i], seen); err != nil {
			return nil, err
		}
	}
	return &f, nil
}

func validate(s *Source, seen map[string]bool) error {
	if err := validateShape(s, seen); err != nil {
		return err
	}
	if s.VectorStore.Type == "" {
		s.VectorStore.Type = "pgvector"
	}
	if s.VectorStore.Type != "pgvector" {
		return fmt.Errorf("registry: source %q has unsupported vector store %q", s.Name, s.VectorStore.Type)
	}
	seen[s.Name] = true
	return nil
}

// validateShape checks what a source must carry.
func validateShape(s *Source, seen map[string]bool) error {
	if err := validateIdentity(s, seen); err != nil {
		return err
	}
	switch {
	case badSchema(s.VectorStore.Schema):
		return fmt.Errorf("registry: source %q has an invalid schema %q", s.Name, s.VectorStore.Schema)
	case badRerank(s.Rerank):
		return fmt.Errorf("registry: source %q has a rerank without an endpoint, a model, a known protocol "+
			"or 1 to %d candidates", s.Name, MaxTopK)
	case badFingerprint(s.Embedding.Fingerprint):
		return fmt.Errorf("registry: source %q has a fingerprint without an id or probe texts", s.Name)
	case s.DefaultTopK < 0 || s.DefaultTopK > MaxTopK:
		return fmt.Errorf("registry: source %q defaultTopK must be 0 to %d", s.Name, MaxTopK)
	}
	return nil
}

// validateIdentity checks the name, the collection and the embedding a source cannot work without.
func validateIdentity(s *Source, seen map[string]bool) error {
	switch {
	case !nameRE.MatchString(s.Name):
		return fmt.Errorf("registry: source name %q is not a valid name", s.Name)
	case seen[s.Name]:
		return fmt.Errorf("registry: source %q is listed twice", s.Name)
	case s.VectorStore.Collection == "":
		return fmt.Errorf("registry: source %q has no collection", s.Name)
	case s.Embedding.Endpoint == "" || s.Embedding.Model == "":
		return fmt.Errorf("registry: source %q needs an embedding endpoint and model", s.Name)
	}
	return nil
}

func badRerank(r *Rerank) bool {
	if r == nil {
		return false
	}
	known := r.Protocol == RerankProtocolVLLM || r.Protocol == RerankProtocolTEI
	return r.Endpoint == "" || r.Model == "" || !known || r.Candidates < MinTopK || r.Candidates > MaxTopK
}

func badSchema(schema string) bool { return schema != "" && !identifierRE.MatchString(schema) }

func badFingerprint(fp *Fingerprint) bool {
	return fp != nil && (fp.ID == "" || len(fp.Texts) == 0)
}

// Table is the table the Java indexer writes a collection to.
func (s *Source) Table() string { return "data_" + s.VectorStore.Collection }

// TopK is the result count for a query that names none.
func (s *Source) TopK(fallback int) int {
	if s.DefaultTopK > 0 {
		return s.DefaultTopK
	}
	return fallback
}

// Entry is a source with its database connection resolved.
type Entry struct {
	Source
	Conn Conn
}

// Snapshot is one immutable generation of the registry. Readers hold a snapshot for a
// whole request, so a swap never changes a request in flight.
type Snapshot struct {
	// Version identifies the registry file's content (a short digest).
	Version string
	Entries map[string]*Entry
	order   []string
	// resolved is the entries as JSON, in file order; with the passwords (kept out of the
	// JSON) it tells whether two snapshots differ, so a rotated Secret makes a new snapshot
	// even when the file is unchanged. Neither is hashed or exposed.
	resolved  []byte
	passwords []string
}

// Same reports whether two snapshots resolve to the same sources and credentials.
func (s *Snapshot) Same(o *Snapshot) bool {
	if s == nil || o == nil || s.Version != o.Version || !bytes.Equal(s.resolved, o.resolved) {
		return false
	}
	return slices.Equal(s.passwords, o.passwords)
}

// Names lists the source names in file order.
func (s *Snapshot) Names() []string { return append([]string(nil), s.order...) }

// Lookup finds a source by name.
func (s *Snapshot) Lookup(name string) (*Entry, bool) {
	e, ok := s.Entries[name]
	return e, ok
}

// Build resolves a parsed file into a snapshot.
func Build(data []byte, env Env) (*Snapshot, error) {
	f, err := Parse(data)
	if err != nil {
		return nil, err
	}
	snap := &Snapshot{Version: digest(data), Entries: map[string]*Entry{}}
	for _, src := range f.Sources {
		conn, err := ResolveConn(src.VectorStore, env)
		if err != nil {
			return nil, fmt.Errorf("registry: source %q: %w", src.Name, err)
		}
		snap.Entries[src.Name] = &Entry{Source: src, Conn: conn}
		snap.order = append(snap.order, src.Name)
	}
	return snap, snap.resolve()
}

// resolve records what Same compares: the entries' JSON and their passwords, in file order.
func (s *Snapshot) resolve() error {
	var buf bytes.Buffer
	for _, name := range s.order {
		e := s.Entries[name]
		b, err := json.Marshal(e)
		if err != nil {
			return errors.New("registry: resolving the entries failed")
		}
		buf.Write(b)
		buf.WriteByte(0)
		s.passwords = append(s.passwords, e.Conn.Password)
	}
	s.resolved = buf.Bytes()
	return nil
}

func digest(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])[:12]
}
