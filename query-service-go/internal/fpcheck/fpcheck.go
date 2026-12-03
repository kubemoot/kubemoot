// Package fpcheck checks, for each source, that the embedding model the service embeds questions
// with is still the one that embedded the index. When the service starts and whenever its registry
// changes, it embeds the source's probe texts through the live endpoint and compares them, by cosine
// similarity, with the vectors recorded under the source's fingerprint id in its schema. A source
// whose live model no longer matches is not ready: a question is never compared with vectors of
// another model. The same weights give slightly different floats on another accelerator, batch size
// or kernel, so the comparison has a tolerance and is never a hash.
package fpcheck

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"sync"
	"time"

	"github.com/kubemoot/kubemoot/query-service-go/internal/registry"
)

// Tolerance is the least cosine similarity, per probe text, at which two measurements are of the
// same model. It is the operator's fingerprint.Tolerance: the two must stay equal.
const Tolerance = 0.9999

// RetryAfter is the safety net for a check that could not finish because the database or the
// embedding server did not answer; the normal path is a check on each registry change.
const RetryAfter = 15 * time.Second

// State is the outcome of the check of one source.
type State string

// The states.
const (
	// Pending: not checked yet; the source is served meanwhile.
	Pending State = "pending"
	// Matched: the live model embeds the probe texts as the index's model did.
	Matched State = "matched"
	// Mismatched: it does not; the source is not ready.
	Mismatched State = "mismatched"
	// Unverified: the check could not be made (the database or the embedding server did not answer,
	// or the fingerprint is missing); the source is served and the check is tried again.
	Unverified State = "unverified"
	// Unchecked: the source records no fingerprint, so there is nothing to compare.
	Unchecked State = "unchecked"
)

// Result is what the check of a source found.
type Result struct {
	State      State
	Similarity float64
	Reason     string
}

// Embedder embeds a text through a live endpoint.
type Embedder interface {
	Embed(ctx context.Context, endpoint, model, text string) ([]float64, error)
}

// Reader reads a fingerprint of the source's schema.
type Reader interface {
	Fingerprint(ctx context.Context, e *registry.Entry, id string) (probeSet string, vectors [][]float64,
		found bool, err error)
}

// Observer is told when a source's check mismatches, so it can be counted.
type Observer interface {
	Checked(source string, r Result)
}

// Verifier holds the result of the check of every source.
type Verifier struct {
	Embedder Embedder
	Reader   Reader
	Observer Observer
	Log      *slog.Logger
	// Retry is how long to wait before checking again what could not be checked; RetryAfter when zero.
	Retry time.Duration

	mu      sync.Mutex
	results map[string]entryResult
	gen     int
}

// entryResult is a result and what it was found for, so an unchanged entry is not checked again.
type entryResult struct {
	Result
	key string
}

// Status is the result for a source; Pending for one never checked.
func (v *Verifier) Status(name string) Result {
	v.mu.Lock()
	defer v.mu.Unlock()
	if r, ok := v.results[name]; ok {
		return r.Result
	}
	return Result{State: Pending}
}

// NotReady says why a source must not be served, empty when it may be.
func (v *Verifier) NotReady(name string) string {
	if r := v.Status(name); r.State == Mismatched {
		return r.Reason
	}
	return ""
}

// keyOf is what a result is for: the fingerprint, the model and where it is reached, and where the
// vectors are read.
func keyOf(e *registry.Entry) string {
	fp := e.Embedding.Fingerprint
	if fp == nil {
		return ""
	}
	return fmt.Sprintf("%s|%s|%s|%s|%s", fp.ID, fp.ProbeSet, e.Embedding.Endpoint, e.Embedding.Model, e.Conn)
}

// Verify checks every source of the snapshot whose entry changed since its last check. It returns
// when every source has a result other than Unverified, when a newer snapshot replaces this one, or
// when ctx ends; an Unverified source is checked again after Retry.
func (v *Verifier) Verify(ctx context.Context, snap *registry.Snapshot) {
	gen := v.begin(snap)
	for {
		pending := v.checkAll(ctx, snap, gen)
		if pending == 0 || ctx.Err() != nil {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(v.retry()):
		}
		if !v.current(gen) {
			return
		}
	}
}

func (v *Verifier) retry() time.Duration {
	if v.Retry > 0 {
		return v.Retry
	}
	return RetryAfter
}

// begin starts a generation and forgets the results of sources that are gone or changed.
func (v *Verifier) begin(snap *registry.Snapshot) int {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.gen++
	if v.results == nil {
		v.results = map[string]entryResult{}
	}
	for name, r := range v.results {
		e, ok := snap.Lookup(name)
		if !ok || keyOf(e) != r.key {
			delete(v.results, name)
		}
	}
	return v.gen
}

func (v *Verifier) current(gen int) bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.gen == gen
}

// checkAll checks the sources that have no settled result and returns how many are still unverified.
func (v *Verifier) checkAll(ctx context.Context, snap *registry.Snapshot, gen int) int {
	unsettled := 0
	for _, name := range snap.Names() {
		e, _ := snap.Lookup(name)
		if cur, ok := v.settled(name); ok && cur.State != Unverified {
			continue
		}
		res := v.check(ctx, e)
		if !v.store(name, keyOf(e), res, gen) {
			return 0
		}
		if res.State == Unverified {
			unsettled++
		}
	}
	return unsettled
}

func (v *Verifier) settled(name string) (Result, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	r, ok := v.results[name]
	return r.Result, ok
}

// store records a result unless a newer snapshot has begun; it reports whether it did.
func (v *Verifier) store(name, key string, res Result, gen int) bool {
	v.mu.Lock()
	if v.gen != gen {
		v.mu.Unlock()
		return false
	}
	v.results[name] = entryResult{Result: res, key: key}
	v.mu.Unlock()
	if v.Observer != nil {
		v.Observer.Checked(name, res)
	}
	return true
}

// check embeds the probe texts of one source and compares them with its recorded fingerprint.
func (v *Verifier) check(ctx context.Context, e *registry.Entry) Result {
	fp := e.Embedding.Fingerprint
	if fp == nil {
		return Result{State: Unchecked}
	}
	probeSet, recorded, found, err := v.Reader.Fingerprint(ctx, e, fp.ID)
	switch {
	case err != nil:
		return v.unverified(e, fmt.Sprintf("the recorded fingerprint cannot be read: %v", err))
	case !found:
		return v.unverified(e, fmt.Sprintf("fingerprint %s is not in the namespace's schema yet", fp.ID))
	case probeSet != fp.ProbeSet || len(recorded) != len(fp.Texts):
		return Result{State: Unchecked, Reason: "the recorded fingerprint is of another probe set"}
	}
	live := make([][]float64, 0, len(fp.Texts))
	for _, text := range fp.Texts {
		vec, err := v.Embedder.Embed(ctx, e.Embedding.Endpoint, e.Embedding.Model, text)
		if err != nil {
			return v.unverified(e, fmt.Sprintf("the embedding model cannot be probed: %v", err))
		}
		live = append(live, vec)
	}
	return compare(e, recorded, live)
}

func (v *Verifier) unverified(e *registry.Entry, reason string) Result {
	if v.Log != nil {
		v.Log.Warn("embedding fingerprint not checked yet", "source", e.Name, "reason", reason)
	}
	return Result{State: Unverified, Reason: reason}
}

// compare is Matched when every probe is at least Tolerance alike.
func compare(e *registry.Entry, recorded, live [][]float64) Result {
	lowest := 1.0
	for i := range recorded {
		if len(recorded[i]) == 0 || len(recorded[i]) != len(live[i]) {
			return Result{State: Mismatched, Reason: fmt.Sprintf(
				"embedding model %s makes vectors of another size than the index's", e.Embedding.Model)}
		}
		lowest = math.Min(lowest, cosine(recorded[i], live[i]))
	}
	if lowest < Tolerance {
		return Result{State: Mismatched, Similarity: lowest, Reason: fmt.Sprintf(
			"embedding model %s no longer embeds as it did when the index was built "+
				"(similarity %.5f, at least %.4f is the same model)",
			e.Embedding.Model, lowest, Tolerance)}
	}
	return Result{State: Matched, Similarity: lowest}
}

func cosine(a, b []float64) float64 {
	var dot, na, nb float64
	for i := range a {
		dot += a[i] * b[i]
		na += a[i] * a[i]
		nb += b[i] * b[i]
	}
	if na == 0 || nb == 0 {
		return 0
	}
	return dot / (math.Sqrt(na) * math.Sqrt(nb))
}
