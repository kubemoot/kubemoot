package natsstore

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/nats-io/nats.go/jetstream"

	"github.com/kubemoot/kubemoot/moot-store/internal/store"
)

type factRec struct {
	ID      string               `json:"id"`
	Text    string               `json:"text"`
	Attrs   map[string]string    `json:"attrs,omitempty"`
	Vector  []float32            `json:"vector,omitempty"`
	Sources []store.SourceRecord `json:"sources"`
	Created time.Time            `json:"created"`
	Updated time.Time            `json:"updated"`
	Used    time.Time            `json:"used"`
	Expires time.Time            `json:"expires"`
}

func (f factRec) stored(sc store.Scope) store.StoredFact {
	return store.StoredFact{ID: f.ID, Text: f.Text, Attributes: f.Attrs, Scope: sc, Sources: f.Sources,
		CreatedAt: f.Created, UpdatedAt: f.Updated, UsedAt: f.Used, ExpiresAt: f.Expires}
}

func (f factRec) searchText() string { return store.SearchText(f.Text, f.Attrs) }

func hasSource(list []store.SourceRecord, s store.SourceRecord) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func addSource(list []store.SourceRecord, s store.SourceRecord) []store.SourceRecord {
	if s == (store.SourceRecord{}) || hasSource(list, s) {
		return list
	}
	return append(list, s)
}

// Write applies the data rule, then creates, merges or replaces the fact. The
// index entries go in before the fact.
func (s *Store) Write(ctx context.Context, ref store.ScopeRef, f store.Fact) (store.Receipt, error) {
	if rc, done, err := store.Guard(s.cfg, ref, f); done {
		return rc, err
	}
	fs := s.scopeOf(ref)
	if gone, err := s.forgottenFor(ctx, fs, f); err != nil {
		return store.Receipt{}, err
	} else if gone {
		return store.RefuseForgotten(), nil
	}
	kv, err := s.bucket(ctx, fs)
	if err != nil {
		return store.Receipt{}, err
	}
	if err := s.modeEarly(ctx, kv, fs, f); err != nil {
		return store.Receipt{}, err
	}
	src := store.SourceRecord{ConversationID: f.Source.ConversationID, PrincipalHash: s.cfg.Hash(f.Source.Principal)}
	if err := s.putIndex(ctx, indexKeys([]store.SourceRecord{src}, fs, tok(f.ID))); err != nil {
		return store.Receipt{}, err
	}
	status, err := s.upsert(ctx, kv, fs, f, src)
	if err != nil {
		return store.Receipt{}, s.abandonWrite(ctx, kv, fs, f.ID, src, err)
	}
	// An erasure that raced this write may have removed the entries as it passed
	// the not yet written fact: put them back, so a later erasure still finds it.
	if err := s.putIndex(ctx, indexKeys([]store.SourceRecord{src}, fs, tok(f.ID))); err != nil {
		return store.Receipt{}, err
	}
	if status == store.Accepted {
		err = s.enforceCap(ctx, kv, fs)
	}
	return store.Receipt{Status: status}, err
}

// abandonWrite takes back the index entries a write put in before its fact when the mode's condition refused it
// (a racing add, edit or delete decided first), so a refusal leaves no entry behind that points at no fact. An
// entry the live fact itself holds for the same source is put back by delIndexKeepLive. It returns err, with
// any failure of the clean-up joined to it.
func (s *Store) abandonWrite(ctx context.Context, kv jetstream.KeyValue, fs fscope, id string, src store.SourceRecord,
	err error) error {
	if !errors.Is(err, store.ErrNotFound) && !errors.Is(err, store.ErrExists) {
		return err
	}
	keys := indexKeys([]store.SourceRecord{src}, fs, tok(id))
	return errors.Join(err, s.delIndexKeepLive(ctx, kv, fs, fs.factKey(id), keys))
}

// forgottenFor is whether the write is refused because the scope forgot the id. An edit is not: a forgotten
// fact is not there to edit, and the edit says so.
func (s *Store) forgottenFor(ctx context.Context, fs fscope, f store.Fact) (bool, error) {
	if f.Mode == store.WriteEdit {
		return false, nil
	}
	return s.isForgotten(ctx, fs, f.ID)
}

func (s *Store) newRec(f store.Fact, fs fscope, src store.SourceRecord) factRec {
	now := s.now()
	rec := factRec{ID: f.ID, Text: f.Text, Attrs: f.Attributes, Vector: f.Vector,
		Created: now, Updated: now, Used: now, Expires: s.cfg.FactExpiry(fs.kind)}
	rec.Sources = addSource(nil, src)
	return rec
}

// modeEarly refuses an add of a live id and an edit of a missing one before any index entry is written, so
// the usual refusal leaves nothing behind. It is not the decision: upsert decides it by compare-and-set.
func (s *Store) modeEarly(ctx context.Context, kv jetstream.KeyValue, fs fscope, f store.Fact) error {
	if f.Mode == store.WriteAny {
		return nil
	}
	cur, _, err := getJSON[factRec](ctx, kv, fs.factKey(f.ID))
	if errors.Is(err, store.ErrNotFound) {
		cur = factRec{}
	} else if err != nil {
		return err
	}
	return modeAllows(f.Mode, cur.ID != "" && !expired(cur.Expires, s.now()))
}

// modeAllows is the write mode's condition on whether a live fact has the id.
func modeAllows(mode store.WriteMode, live bool) error {
	switch {
	case mode == store.WriteAdd && live:
		return store.ErrExists
	case mode == store.WriteEdit && !live:
		return store.ErrNotFound
	}
	return nil
}

// upsert creates the fact, or merges or replaces the one that is there, by compare-and-set. The write
// mode's condition is part of the same compare-and-set: an add creates (Create fails when the key is
// there) or takes over an expired record by revision, an edit updates the live record by revision.
func (s *Store) upsert(ctx context.Context, kv jetstream.KeyValue, fs fscope, f store.Fact,
	src store.SourceRecord) (store.ReceiptStatus, error) {
	key := fs.factKey(f.ID)
	for i := 0; i < maxCASAttempts; i++ {
		fresh := s.newRec(f, fs, src)
		if f.Mode != store.WriteEdit {
			status, done, err := s.create(ctx, kv, key, fresh)
			if done {
				return status, err
			}
		}
		status, done, err := s.takeOver(ctx, kv, fs, f, fresh)
		if done {
			return status, err
		}
	}
	return "", errContention
}

// takeOver merges or replaces the record that is there, by revision, under the write mode's condition. done
// is false when the record vanished or changed under it, so the caller reads it again.
func (s *Store) takeOver(ctx context.Context, kv jetstream.KeyValue, fs fscope, f store.Fact,
	fresh factRec) (store.ReceiptStatus, bool, error) {
	key := fs.factKey(f.ID)
	cur, rev, err := getJSON[factRec](ctx, kv, key)
	if errors.Is(err, store.ErrNotFound) && f.Mode == store.WriteEdit {
		return "", true, store.ErrNotFound
	} else if errors.Is(err, store.ErrNotFound) {
		return "", false, nil
	} else if err != nil {
		return "", true, err
	}
	if err := modeAllows(f.Mode, !expired(cur.Expires, s.now())); err != nil {
		return "", true, err
	}
	status, next := s.resolve(fs, cur, fresh)
	nb, err := json.Marshal(next)
	if err != nil {
		return "", true, err
	}
	if _, err := kv.Update(ctx, key, nb, rev); err != nil {
		if isConflict(err) {
			return "", false, nil
		}
		return "", true, wrap(err)
	}
	gone := indexKeys(droppedSources(cur.Sources, next.Sources), fs, tok(f.ID))
	return status, true, s.delIndexKeepLive(ctx, kv, fs, key, gone)
}

// create tries to make the record; done is true when that settled the write (made, or failed for a
// reason other than the key being there).
func (s *Store) create(ctx context.Context, kv jetstream.KeyValue, key string,
	fresh factRec) (store.ReceiptStatus, bool, error) {
	b, err := json.Marshal(fresh)
	if err != nil {
		return "", true, err
	}
	_, err = kv.Create(ctx, key, b)
	switch {
	case err == nil:
		return store.Accepted, true, nil
	case errors.Is(err, jetstream.ErrKeyExists):
		return "", false, nil
	}
	return "", true, wrap(err)
}

// resolve decides what a write of fresh does to the record cur that is there.
func (s *Store) resolve(fs fscope, cur, fresh factRec) (store.ReceiptStatus, factRec) {
	now := s.now()
	switch {
	case expired(cur.Expires, now):
		return store.Accepted, fresh
	case cur.Text == fresh.Text:
		cur.Sources = addSource(cur.Sources, firstSource(fresh))
		cur.Attrs, cur.Updated, cur.Used, cur.Expires = fresh.Attrs, now, now, s.cfg.FactExpiry(fs.kind)
		if len(cur.Vector) == 0 {
			cur.Vector = fresh.Vector
		}
		return store.Merged, cur
	}
	return store.Replaced, fresh
}

func firstSource(r factRec) store.SourceRecord {
	if len(r.Sources) == 0 {
		return store.SourceRecord{}
	}
	return r.Sources[0]
}

// droppedSources are the sources in before that are not in after.
func droppedSources(before, after []store.SourceRecord) []store.SourceRecord {
	var out []store.SourceRecord
	for _, b := range before {
		if !hasSource(after, b) {
			out = append(out, b)
		}
	}
	return out
}

// removeFact deletes a fact and its index entries, index last.
func (s *Store) removeFact(ctx context.Context, kv jetstream.KeyValue, fs fscope, key string, rec factRec) error {
	if err := purge(ctx, kv, key); err != nil {
		return err
	}
	return s.delIndexKeepLive(ctx, kv, fs, key, indexKeys(rec.Sources, fs, tok(rec.ID)))
}

// DeleteFact removes one fact by id from one scope.
func (s *Store) DeleteFact(ctx context.Context, ref store.ScopeRef, id string) (bool, error) {
	if err := store.ValidateScope(ref); err != nil {
		return false, err
	}
	if err := store.ValidateID(id); err != nil {
		return false, err
	}
	fs := s.scopeOf(ref)
	kv, err := s.existingBucket(ctx, fs)
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	key := fs.keyPrefix() + tok(id)
	rec, _, err := getJSON[factRec](ctx, kv, key)
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if err := s.recordForgotten(ctx, fs, rec.ID); err != nil {
		return false, err
	}
	return true, s.removeFact(ctx, kv, fs, key, rec)
}

// liveFacts reads every live fact of a scope. KV has no query, so recall,
// eviction and promotion read the scope.
func (s *Store) liveFacts(ctx context.Context, kv jetstream.KeyValue, fs fscope) (map[string]factRec, error) {
	keys, err := listKeys(ctx, kv, fs.listFilter())
	if err != nil {
		return nil, err
	}
	now := s.now()
	out := make(map[string]factRec, len(keys))
	for _, k := range keys {
		r, _, err := getJSON[factRec](ctx, kv, k)
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if !expired(r.Expires, now) {
			out[k] = r
		}
	}
	return out, nil
}

// enforceCap evicts the least recently used facts above the scope's cap. The
// key listing is cheap; the records are read only when the scope is over.
func (s *Store) enforceCap(ctx context.Context, kv jetstream.KeyValue, fs fscope) error {
	keys, err := listKeys(ctx, kv, fs.listFilter())
	if err != nil {
		return err
	}
	capacity := s.cfg.ScopeCap(fs.kind)
	if len(keys) <= capacity {
		return nil
	}
	facts, err := s.liveFacts(ctx, kv, fs)
	if err != nil {
		return err
	}
	order := make([]string, 0, len(facts))
	for k := range facts {
		order = append(order, k)
	}
	sort.Slice(order, func(i, j int) bool {
		a, b := facts[order[i]], facts[order[j]]
		if !a.Used.Equal(b.Used) {
			return a.Used.Before(b.Used)
		}
		return a.Created.Before(b.Created)
	})
	for i := 0; i < len(order)-capacity; i++ {
		if err := s.removeFact(ctx, kv, fs, order[i], facts[order[i]]); err != nil {
			return err
		}
	}
	return nil
}

// Recall ranks by words shared with the question, then recency, and fills the
// remaining places with the most recently used facts. The vector is ignored. It
// reads every fact of the scope.
func (s *Store) Recall(ctx context.Context, ref store.ScopeRef, q store.RecallQuery) ([]store.Hit, error) {
	if err := store.CheckRecall(s.cfg, ref, q); err != nil {
		return nil, err
	}
	fs := s.scopeOf(ref)
	kv, err := s.bucket(ctx, fs)
	if err != nil {
		return nil, err
	}
	facts, err := s.liveFacts(ctx, kv, fs)
	if err != nil {
		return nil, err
	}
	hits := rank(facts, store.Words(q.Text), ref.Scope)
	if k := store.RecallK(q.K); len(hits) > k {
		hits = hits[:k]
	}
	s.touch(ctx, kv, fs, hits)
	return hits, nil
}

type candidate struct {
	hit store.Hit
	key string
}

// rank orders facts: relevant ones by score, then use time; the rest by use time.
func rank(facts map[string]factRec, words []string, scope store.Scope) []store.Hit {
	cands := make([]candidate, 0, len(facts))
	for k, f := range facts {
		sc := store.Overlap(words, f.searchText())
		cands = append(cands, candidate{key: k, hit: store.Hit{Fact: f.stored(scope), Score: sc, Relevant: sc > 0}})
	}
	sort.Slice(cands, func(i, j int) bool { return before(cands[i].hit, cands[j].hit) })
	out := make([]store.Hit, len(cands))
	for i, c := range cands {
		out[i] = c.hit
	}
	return out
}

func before(a, b store.Hit) bool {
	if a.Relevant != b.Relevant {
		return a.Relevant
	}
	if a.Score != b.Score {
		return a.Score > b.Score
	}
	if !a.Fact.UsedAt.Equal(b.Fact.UsedAt) {
		return a.Fact.UsedAt.After(b.Fact.UsedAt)
	}
	return a.Fact.ID < b.Fact.ID
}

// touch refreshes the use time of recalled facts that were last used before the
// touch interval, so least-recently-used eviction and the fact time to live
// follow use. A person's facts expire from their last write, so they are not
// touched. A failed touch never fails a recall.
func (s *Store) touch(ctx context.Context, kv jetstream.KeyValue, fs fscope, hits []store.Hit) {
	if fs.kind == store.ScopePerson {
		return
	}
	now := s.now()
	for _, h := range hits {
		if now.Sub(h.Fact.UsedAt) < s.cfg.TouchAfter {
			continue
		}
		_ = updateJSON(ctx, kv, fs.factKey(h.Fact.ID), func(r *factRec) bool {
			r.Used, r.Expires = now, s.cfg.FactExpiry(fs.kind)
			return true
		})
	}
}

// PromoteCrew moves each fact of the crew to the Moot, keeping provenance. A
// fact the Moot already holds keeps its text and gains the sources.
func (s *Store) PromoteCrew(ctx context.Context, crew string) (int, error) {
	if !store.ValidCrew(crew) {
		return 0, store.ErrInvalid
	}
	from := fscope{kind: store.ScopeCrew, key: crew}
	kv, err := s.existingBucket(ctx, from)
	if errors.Is(err, store.ErrNotFound) {
		return 0, nil // a crew that never wrote has nothing to move, and gets no bucket
	}
	if err != nil {
		return 0, err
	}
	facts, err := s.liveFacts(ctx, kv, from)
	if err != nil {
		return 0, err
	}
	n := 0
	for key := range facts {
		if err := s.moveToMoot(ctx, kv, from, key); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

// moveToMoot moves one crew fact to the Moot. It works on the revision it read
// and deletes the crew fact only if that revision is still current, so a source
// a concurrent write added to the crew fact is carried over on the next pass
// and never lost with the delete.
func (s *Store) moveToMoot(ctx context.Context, kv jetstream.KeyValue, from fscope, key string) error {
	to := fscope{kind: store.ScopeMoot}
	for i := 0; i < maxCASAttempts; i++ {
		f, rev, err := getJSON[factRec](ctx, kv, key)
		if errors.Is(err, store.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		if err := s.putIndex(ctx, indexKeys(f.Sources, to, tok(f.ID))); err != nil {
			return err
		}
		if err := s.mergeIntoMoot(ctx, to.factKey(f.ID), f); err != nil {
			return err
		}
		err = kv.Purge(ctx, key, jetstream.LastRevision(rev))
		if err == nil {
			return s.delIndexKeepLive(ctx, kv, from, key, indexKeys(f.Sources, from, tok(f.ID)))
		}
		if !isConflict(err) {
			return wrap(err)
		}
	}
	return errContention
}

// mergeIntoMoot puts a promoted fact into the Moot. A fact the Moot already
// holds keeps its text, and gains the sources only when the promoted text is the
// same, so a conversation is never linked to words it did not produce. A target
// that is past its retention counts as absent.
func (s *Store) mergeIntoMoot(ctx context.Context, nk string, f factRec) error {
	for i := 0; i < maxCASAttempts; i++ {
		f.Expires = s.cfg.FactExpiry(store.ScopeMoot)
		b, err := json.Marshal(f)
		if err != nil {
			return err
		}
		if _, err = s.mfact.Create(ctx, nk, b); err == nil {
			return nil
		} else if !errors.Is(err, jetstream.ErrKeyExists) {
			return wrap(err)
		}
		done, err := s.mergeOrReplace(ctx, nk, f, b)
		if err != nil || done {
			return err
		}
	}
	return errContention
}

// mergeOrReplace updates the Moot's record at nk; false means the race moved
// and the caller tries again.
func (s *Store) mergeOrReplace(ctx context.Context, nk string, f factRec, replacement []byte) (bool, error) {
	cur, rev, err := getJSON[factRec](ctx, s.mfact, nk)
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	next := replacement
	if !expired(cur.Expires, s.now()) {
		if cur.Text != f.Text {
			return true, nil
		}
		for _, src := range f.Sources {
			cur.Sources = addSource(cur.Sources, src)
		}
		if next, err = json.Marshal(cur); err != nil {
			return false, err
		}
	}
	if _, err := s.mfact.Update(ctx, nk, next, rev); err != nil {
		if isConflict(err) {
			return false, nil
		}
		return false, wrap(err)
	}
	return true, nil
}

// Export returns the scope's live facts, oldest first, without sources or vectors.
func (s *Store) Export(ctx context.Context, ref store.ScopeRef) ([]store.StoredFact, error) {
	if err := store.ValidateScope(ref); err != nil {
		return nil, err
	}
	fs := s.scopeOf(ref)
	kv, err := s.existingBucket(ctx, fs)
	if errors.Is(err, store.ErrNotFound) {
		return []store.StoredFact{}, nil
	}
	if err != nil {
		return nil, err
	}
	facts, err := s.liveFacts(ctx, kv, fs)
	if err != nil {
		return nil, err
	}
	out := make([]store.StoredFact, 0, len(facts))
	for _, r := range facts {
		sf := r.stored(ref.Scope)
		sf.Sources = nil
		out = append(out, sf)
	}
	store.SortExport(out)
	return out, nil
}

// pendingFact is a live fact without a vector, with its creation time for the oldest-first order.
type pendingFact struct {
	p       store.Pending
	created time.Time
}

// unembeddedIn appends the live facts of one bucket that have no vector.
func (s *Store) unembeddedIn(ctx context.Context, kv jetstream.KeyValue, fs fscope, keys []string,
	all []pendingFact) ([]pendingFact, error) {
	for _, k := range keys {
		r, _, err := getJSON[factRec](ctx, kv, k)
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			return all, err
		}
		if len(r.Vector) == 0 && !expired(r.Expires, s.now()) {
			h := store.Handle{Scope: fs.kind, Key: fs.key, ID: r.ID}
			all = append(all, pendingFact{store.Pending{Handle: h.Encode(), Text: r.Text}, r.Created})
		}
	}
	return all, nil
}

// Unembedded lists live facts that have no vector, oldest first.
func (s *Store) Unembedded(ctx context.Context, limit int) ([]store.Pending, error) {
	var all []pendingFact
	collect := func(kv jetstream.KeyValue, fs fscope, keys []string) error {
		var err error
		all, err = s.unembeddedIn(ctx, kv, fs, keys, all)
		return err
	}
	if err := s.eachBucket(ctx, collect); err != nil {
		return nil, err
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].created.Before(all[j].created) })
	n := store.ListLimit(limit)
	out := make([]store.Pending, 0, n)
	for _, f := range all {
		if len(out) >= n {
			break
		}
		out = append(out, f.p)
	}
	return out, nil
}

// eachBucket calls fn with the keys of every fact bucket: the Moot's, the
// people's, the trials' and each crew's. A person or trial bucket is one scope per key.
func (s *Store) eachBucket(ctx context.Context, fn func(jetstream.KeyValue, fscope, []string) error) error {
	keys, err := listKeys(ctx, s.mfact, "f.*")
	if err != nil {
		return err
	}
	if err := fn(s.mfact, fscope{kind: store.ScopeMoot}, keys); err != nil {
		return err
	}
	if err := s.eachKeyed(ctx, s.pfact, store.ScopePerson, fn); err != nil {
		return err
	}
	if err := s.eachKeyed(ctx, s.tfact, store.ScopeTrial, fn); err != nil {
		return err
	}
	crews, err := s.crewNames(ctx)
	if err != nil {
		return err
	}
	for _, c := range crews {
		fs := fscope{kind: store.ScopeCrew, key: c}
		kv, err := s.crewFacts(ctx, c)
		if err != nil {
			return err
		}
		keys, err := listKeys(ctx, kv, fs.listFilter())
		if err != nil {
			return err
		}
		if err := fn(kv, fs, keys); err != nil {
			return err
		}
	}
	return nil
}

// eachKeyed walks a bucket that holds many scopes under <key>.f.<id>: the people's and the trials'.
func (s *Store) eachKeyed(ctx context.Context, kv jetstream.KeyValue, kind store.Scope,
	fn func(jetstream.KeyValue, fscope, []string) error) error {
	keys, err := listKeys(ctx, kv, "*.f.*")
	if err != nil {
		return err
	}
	byHash := map[string][]string{}
	for _, k := range keys {
		h, _, _ := strings.Cut(k, ".")
		byHash[h] = append(byHash[h], k)
	}
	for h, ks := range byHash {
		if err := fn(kv, fscope{kind: kind, key: h}, ks); err != nil {
			return err
		}
	}
	return nil
}

// SetVector gives a fact its vector.
func (s *Store) SetVector(ctx context.Context, handle string, v []float32) error {
	h, err := store.ParseHandle(handle)
	if err != nil {
		return err
	}
	if len(v) != s.cfg.VectorDim {
		return store.ErrBadVector
	}
	fs := fscope{kind: h.Scope, key: h.Key}
	kv, err := s.existingBucket(ctx, fs)
	if err != nil {
		return err
	}
	return updateJSON(ctx, kv, fs.factKey(h.ID), func(r *factRec) bool {
		r.Vector = v
		return true
	})
}
