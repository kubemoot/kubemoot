// Package natsstore implements the Moot store contract on NATS JetStream: KV
// buckets for records and indexes, streams for turns, audit and fitness. The
// store maintains its own secondary indexes because KV offers lookup by key
// and nothing else.
package natsstore

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"github.com/kubemoot/kubemoot/spikes/s2-store-contract/store"
)

type convRec struct {
	ID        string    `json:"id"`
	Owner     string    `json:"owner"`
	Title     string    `json:"title"`
	CreatedAt time.Time `json:"created"`
	UpdatedAt time.Time `json:"updated"`
	ExpiresAt time.Time `json:"expires"` // zero: never
}

type factRec struct {
	ID        string               `json:"id"`
	Text      string               `json:"text"`
	Vector    []float32            `json:"vector,omitempty"`
	Sources   []store.SourceRecord `json:"sources"`
	CreatedAt time.Time            `json:"created"`
	UpdatedAt time.Time            `json:"updated"`
	ExpiresAt time.Time            `json:"expires"`
}

type turnMsg struct {
	Role string    `json:"role"`
	Text string    `json:"text"`
	At   time.Time `json:"at"`
}

// Store is the NATS implementation.
type Store struct {
	cfg     store.Config
	nc      *nats.Conn
	js      jetstream.JetStream
	prefix  string
	conv    jetstream.KeyValue // conv.<id>: record; own.<owner>.<id>: list index
	facts   jetstream.KeyValue // <scope>.<ref>.<id>: fact; src.*: provenance index
	guards  jetstream.KeyValue // fit.<run>.<scenario>: idempotency guard
	turns   jetstream.Stream
	audit   jetstream.Stream
	fitness jetstream.Stream
}

// New opens the store on an existing connection. prefix isolates one Moot's
// buckets, streams and subjects from another's in the same account.
func New(ctx context.Context, nc *nats.Conn, prefix string, cfg store.Config) (*Store, error) {
	js, err := jetstream.New(nc)
	if err != nil {
		return nil, err
	}
	s := &Store{cfg: cfg, nc: nc, js: js, prefix: prefix}
	for name, dst := range map[string]*jetstream.KeyValue{"conv": &s.conv, "fact": &s.facts, "guard": &s.guards} {
		kv, err := js.CreateOrUpdateKeyValue(ctx, jetstream.KeyValueConfig{Bucket: prefix + "_" + name, Storage: jetstream.MemoryStorage})
		if err != nil {
			return nil, err
		}
		*dst = kv
	}
	mk := func(name string, deny bool) (jetstream.Stream, error) {
		return js.CreateOrUpdateStream(ctx, jetstream.StreamConfig{
			Name: prefix + "_" + name, Subjects: []string{prefix + "." + name + ".>"},
			Storage: jetstream.MemoryStorage, DenyDelete: deny, DenyPurge: deny,
		})
	}
	if s.turns, err = mk("turns", false); err != nil {
		return nil, err
	}
	if s.audit, err = mk("audit", true); err != nil { // append-only by stream config
		return nil, err
	}
	if s.fitness, err = mk("fit", false); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Store) now() time.Time { return s.cfg.Clock() }

// Capabilities declares word-overlap recall.
func (s *Store) Capabilities() store.Capabilities { return store.Capabilities{SemanticRecall: false} }

// Close closes the connection.
func (s *Store) Close() error { s.nc.Close(); return nil }

func tok(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:16])
}

func (s *Store) hash(p string) string { return store.HashPrincipal(s.cfg.HashKey, p) }

func wrap(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, nats.ErrConnectionClosed) || errors.Is(err, nats.ErrTimeout) || errors.Is(err, nats.ErrNoResponders) ||
		errors.Is(err, context.DeadlineExceeded) || errors.Is(err, jetstream.ErrJetStreamNotEnabled) {
		return errors.Join(store.ErrUnavailable, err)
	}
	return err
}

func expired(t, now time.Time) bool { return !t.IsZero() && !t.After(now) }

func getJSON[T any](ctx context.Context, kv jetstream.KeyValue, key string) (v T, rev uint64, err error) {
	e, err := kv.Get(ctx, key)
	if err != nil {
		if errors.Is(err, jetstream.ErrKeyNotFound) {
			return v, 0, store.ErrNotFound
		}
		return v, 0, wrap(err)
	}
	if err := json.Unmarshal(e.Value(), &v); err != nil {
		return v, 0, err
	}
	return v, e.Revision(), nil
}

// updateJSON does a compare-and-set read-modify-write on an existing key.
func updateJSON[T any](ctx context.Context, kv jetstream.KeyValue, key string, fn func(*T)) error {
	for i := 0; i < 20; i++ {
		v, rev, err := getJSON[T](ctx, kv, key)
		if err != nil {
			return err
		}
		fn(&v)
		b, _ := json.Marshal(v)
		if _, err = kv.Update(ctx, key, b, rev); err == nil {
			return nil
		} else if !errors.Is(err, jetstream.ErrKeyExists) && !strings.Contains(err.Error(), "wrong last sequence") {
			return wrap(err)
		}
	}
	return errors.New("natsstore: update contention")
}

func listKeys(ctx context.Context, kv jetstream.KeyValue, filter string) ([]string, error) {
	l, err := kv.ListKeysFiltered(ctx, filter)
	if err != nil {
		return nil, wrap(err)
	}
	var keys []string
	for k := range l.Keys() {
		keys = append(keys, k)
	}
	return keys, nil
}

// readSubject returns every message of a stream matching filter, oldest first.
func readSubject(ctx context.Context, st jetstream.Stream, filter string) ([]*jetstream.RawStreamMsg, error) {
	cons, err := st.CreateConsumer(ctx, jetstream.ConsumerConfig{
		FilterSubject: filter, AckPolicy: jetstream.AckNonePolicy, InactiveThreshold: 30 * time.Second,
	})
	if err != nil {
		return nil, wrap(err)
	}
	info, err := cons.Info(ctx)
	if err != nil {
		return nil, wrap(err)
	}
	var out []*jetstream.RawStreamMsg
	if info.NumPending == 0 {
		return out, nil
	}
	batch, err := cons.Fetch(int(info.NumPending), jetstream.FetchMaxWait(5*time.Second))
	if err != nil {
		return nil, wrap(err)
	}
	for m := range batch.Messages() {
		out = append(out, &jetstream.RawStreamMsg{Subject: m.Subject(), Data: m.Data()})
	}
	return out, wrap(batch.Error())
}

// ---- conversations ----

func convKey(id string) string               { return "conv." + tok(id) }
func ownKey(owner, id string) string         { return "own." + tok(owner) + "." + tok(id) }
func turnSubject(s *Store, id string) string { return s.prefix + ".turns." + tok(id) }

func (s *Store) expiry() time.Time {
	r := s.cfg.EffectiveConversationRetention()
	if r == 0 {
		return time.Time{}
	}
	return s.now().Add(r)
}

// Claim makes owner the owner if the id is free or its owner record expired.
func (s *Store) Claim(ctx context.Context, id, owner, title string) (store.ClaimResult, error) {
	for i := 0; i < 10; i++ {
		now := s.now()
		rec := convRec{ID: id, Owner: owner, Title: title, CreatedAt: now, UpdatedAt: now, ExpiresAt: s.expiry()}
		b, _ := json.Marshal(rec)
		_, err := s.conv.Create(ctx, convKey(id), b)
		if err == nil {
			return store.ClaimResult{Owner: owner, Won: true}, s.putOwnerIndex(ctx, rec)
		}
		if !errors.Is(err, jetstream.ErrKeyExists) {
			return store.ClaimResult{}, wrap(err)
		}
		cur, rev, err := getJSON[convRec](ctx, s.conv, convKey(id))
		if errors.Is(err, store.ErrNotFound) {
			continue // deleted between Create and Get: race again
		}
		if err != nil {
			return store.ClaimResult{}, err
		}
		if !expired(cur.ExpiresAt, now) {
			return store.ClaimResult{Owner: cur.Owner}, nil
		}
		// An expired owner record does not block a new claim: replace it by CAS.
		if _, err := s.conv.Update(ctx, convKey(id), b, rev); err != nil {
			continue
		}
		_ = s.dropTurnsAndIndex(ctx, cur)
		return store.ClaimResult{Owner: owner, Won: true}, s.putOwnerIndex(ctx, rec)
	}
	return store.ClaimResult{}, errors.New("natsstore: claim contention")
}

func (s *Store) putOwnerIndex(ctx context.Context, r convRec) error {
	b, _ := json.Marshal(r)
	_, err := s.conv.Put(ctx, ownKey(r.Owner, r.ID), b)
	return wrap(err)
}

func (s *Store) dropTurnsAndIndex(ctx context.Context, r convRec) error {
	if err := s.turns.Purge(ctx, jetstream.WithPurgeSubject(turnSubject(s, r.ID))); err != nil {
		return wrap(err)
	}
	return wrap(s.conv.Purge(ctx, ownKey(r.Owner, r.ID)))
}

func (s *Store) owned(ctx context.Context, id, owner string) (convRec, error) {
	r, _, err := getJSON[convRec](ctx, s.conv, convKey(id))
	if err != nil {
		return r, err
	}
	if r.Owner != owner || expired(r.ExpiresAt, s.now()) {
		return r, store.ErrNotFound
	}
	return r, nil
}

// AppendTurn publishes the turn to the conversation's subject and slides the
// record's window.
func (s *Store) AppendTurn(ctx context.Context, id, owner string, t store.Turn) error {
	if _, err := s.owned(ctx, id, owner); err != nil {
		return err
	}
	now := s.now()
	b, _ := json.Marshal(turnMsg{Role: t.Role, Text: t.Text, At: now})
	if _, err := s.js.Publish(ctx, turnSubject(s, id), b); err != nil {
		return wrap(err)
	}
	var updated convRec
	err := updateJSON(ctx, s.conv, convKey(id), func(r *convRec) {
		if now.After(r.UpdatedAt) {
			r.UpdatedAt = now
		}
		r.ExpiresAt = s.expiry()
		updated = *r
	})
	if err != nil {
		return err
	}
	return s.putOwnerIndex(ctx, updated)
}

// ListConversations reads the owner's index entries and sorts them here:
// KV has no ordering, no range and no limit.
func (s *Store) ListConversations(ctx context.Context, owner string, opts store.ListOptions) ([]store.ConversationSummary, error) {
	keys, err := listKeys(ctx, s.conv, "own."+tok(owner)+".>")
	if err != nil {
		return nil, err
	}
	now := s.now()
	var out []store.ConversationSummary
	for _, k := range keys {
		r, _, err := getJSON[convRec](ctx, s.conv, k)
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if expired(r.ExpiresAt, now) || r.UpdatedAt.Before(opts.Since) {
			continue
		}
		out = append(out, summary(r))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].UpdatedAt.After(out[j].UpdatedAt) })
	limit := opts.Limit
	if limit <= 0 {
		limit = 50
	}
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func summary(r convRec) store.ConversationSummary {
	return store.ConversationSummary{ID: r.ID, Owner: r.Owner, Title: r.Title, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt}
}

// GetConversation reads the record and replays its subject.
func (s *Store) GetConversation(ctx context.Context, id, owner string) (store.Conversation, error) {
	r, err := s.owned(ctx, id, owner)
	if err != nil {
		return store.Conversation{}, err
	}
	msgs, err := readSubject(ctx, s.turns, turnSubject(s, id))
	if err != nil {
		return store.Conversation{}, err
	}
	c := store.Conversation{ConversationSummary: summary(r)}
	for _, m := range msgs {
		var tm turnMsg
		if err := json.Unmarshal(m.Data, &tm); err != nil {
			return c, err
		}
		c.Turns = append(c.Turns, store.Turn{Role: tm.Role, Text: tm.Text, At: tm.At})
	}
	return c, nil
}

// ---- memory ----

func scopeKey(s *Store, ref store.ScopeRef) string {
	switch ref.Scope {
	case store.ScopeCrew:
		return "crew." + tok(ref.Ref)
	case store.ScopePerson:
		return "person." + s.hash(ref.Ref)
	}
	return "moot.-"
}

func factKey(scopeKey, id string) string { return scopeKey + "." + tok(id) }

func srcKeys(sources []store.SourceRecord, fk string) []string {
	var out []string
	for _, src := range sources {
		if src.ConversationID != "" {
			out = append(out, "src.c."+tok(src.ConversationID)+"."+fk)
		}
		if src.PrincipalHash != "" {
			out = append(out, "src.p."+src.PrincipalHash+"."+fk)
		}
	}
	return out
}

func (s *Store) putIndex(ctx context.Context, keys []string) error {
	for _, k := range keys {
		if _, err := s.facts.Put(ctx, k, []byte("1")); err != nil {
			return wrap(err)
		}
	}
	return nil
}

func (s *Store) delIndex(ctx context.Context, keys []string) error {
	for _, k := range keys {
		if err := s.facts.Purge(ctx, k); err != nil {
			return wrap(err)
		}
	}
	return nil
}

func (s *Store) factExpiry(ref store.ScopeRef) time.Time {
	if ref.Scope == store.ScopePerson && s.cfg.PersonFactRetention > 0 {
		return s.now().Add(s.cfg.PersonFactRetention)
	}
	return time.Time{}
}

// Write applies the data rule, then creates or merges the fact.
func (s *Store) Write(ctx context.Context, ref store.ScopeRef, f store.Fact) (store.Receipt, error) {
	if rc, err := store.CheckWrite(s.cfg, ref, f); rc != nil || err != nil {
		if rc != nil {
			return *rc, nil
		}
		return store.Receipt{}, err
	}
	src := store.SourceRecord{ConversationID: f.Source.ConversationID, PrincipalHash: s.hash(f.Source.Principal)}
	fk := factKey(scopeKey(s, ref), f.ID)
	now := s.now()
	rec := factRec{ID: f.ID, Text: f.Text, Vector: f.Vector, CreatedAt: now, UpdatedAt: now, ExpiresAt: s.factExpiry(ref)}
	if src != (store.SourceRecord{}) {
		rec.Sources = []store.SourceRecord{src}
	}
	status := store.Accepted
	for i := 0; i < 20; i++ {
		b, _ := json.Marshal(rec)
		_, err := s.facts.Create(ctx, fk, b)
		if err == nil {
			break
		}
		if !errors.Is(err, jetstream.ErrKeyExists) {
			return store.Receipt{}, wrap(err)
		}
		cur, rev, err := getJSON[factRec](ctx, s.facts, fk)
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			return store.Receipt{}, err
		}
		if expired(cur.ExpiresAt, now) { // replace an expired fact
			if _, err := s.facts.Update(ctx, fk, b, rev); err != nil {
				continue
			}
			_ = s.delIndex(ctx, srcKeys(cur.Sources, fk))
			break
		}
		status = store.Merged
		if !hasSource(cur.Sources, src) && src != (store.SourceRecord{}) {
			cur.Sources = append(cur.Sources, src)
		}
		cur.UpdatedAt = now
		b, _ = json.Marshal(cur)
		if _, err := s.facts.Update(ctx, fk, b, rev); err != nil {
			continue
		}
		break
	}
	return store.Receipt{Status: status}, s.putIndex(ctx, srcKeys([]store.SourceRecord{src}, fk))
}

func hasSource(list []store.SourceRecord, s store.SourceRecord) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func (f factRec) stored(sc store.Scope) store.StoredFact {
	return store.StoredFact{ID: f.ID, Text: f.Text, Scope: sc, Sources: f.Sources, CreatedAt: f.CreatedAt, UpdatedAt: f.UpdatedAt}
}

// Recall ranks by words shared with the question, then recency, which is
// today's behaviour. The vector is ignored. It loads every fact of the scope.
func (s *Store) Recall(ctx context.Context, ref store.ScopeRef, q store.RecallQuery) ([]store.Hit, error) {
	keys, err := listKeys(ctx, s.facts, scopeKey(s, ref)+".*")
	if err != nil {
		return nil, err
	}
	words := store.Words(q.Text)
	now := s.now()
	var hits []store.Hit
	for _, k := range keys {
		f, _, err := getJSON[factRec](ctx, s.facts, k)
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if expired(f.ExpiresAt, now) {
			continue
		}
		if sc := store.Overlap(words, f.Text); sc > 0 {
			hits = append(hits, store.Hit{Fact: f.stored(ref.Scope), Score: sc})
		}
	}
	sort.Slice(hits, func(i, j int) bool {
		a, b := hits[i], hits[j]
		if a.Score != b.Score {
			return a.Score > b.Score
		}
		if !a.Fact.UpdatedAt.Equal(b.Fact.UpdatedAt) {
			return a.Fact.UpdatedAt.After(b.Fact.UpdatedAt)
		}
		return a.Fact.ID < b.Fact.ID
	})
	k := q.K
	if k <= 0 {
		k = 5
	}
	if len(hits) > k {
		hits = hits[:k]
	}
	return hits, nil
}

// PromoteCrew moves each fact of the crew to the Moot, keeping provenance.
func (s *Store) PromoteCrew(ctx context.Context, crew string) (int, error) {
	from := scopeKey(s, store.ScopeRef{Scope: store.ScopeCrew, Ref: crew})
	keys, err := listKeys(ctx, s.facts, from+".*")
	if err != nil {
		return 0, err
	}
	n := 0
	for _, k := range keys {
		f, _, err := getJSON[factRec](ctx, s.facts, k)
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			return n, err
		}
		if err := s.moveToMoot(ctx, k, f); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

func (s *Store) moveToMoot(ctx context.Context, oldKey string, f factRec) error {
	nk := factKey("moot.-", f.ID)
	for i := 0; i < 20; i++ {
		b, _ := json.Marshal(f)
		if _, err := s.facts.Create(ctx, nk, b); err == nil {
			break
		} else if !errors.Is(err, jetstream.ErrKeyExists) {
			return wrap(err)
		}
		cur, rev, err := getJSON[factRec](ctx, s.facts, nk)
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			return err
		}
		for _, src := range f.Sources {
			if !hasSource(cur.Sources, src) {
				cur.Sources = append(cur.Sources, src)
			}
		}
		b, _ = json.Marshal(cur)
		if _, err := s.facts.Update(ctx, nk, b, rev); err == nil {
			break
		}
	}
	if err := s.putIndex(ctx, srcKeys(f.Sources, nk)); err != nil {
		return err
	}
	if err := s.delIndex(ctx, srcKeys(f.Sources, oldKey)); err != nil {
		return err
	}
	return wrap(s.facts.Purge(ctx, oldKey))
}

// ---- records ----

func (s *Store) AppendAudit(ctx context.Context, e store.AuditEntry) error {
	h := s.hash(e.Principal)
	b, _ := json.Marshal(store.AuditRecord{At: s.now(), PrincipalHash: h, Action: e.Action, Objects: e.Objects})
	subjectHash := h
	if subjectHash == "" {
		subjectHash = "_"
	}
	_, err := s.js.Publish(ctx, s.prefix+".audit."+subjectHash+"."+tok(e.Action), b)
	return wrap(err)
}

func (s *Store) ListAudit(ctx context.Context, q store.AuditQuery) ([]store.AuditRecord, error) {
	ph, ac := "*", "*"
	if q.Principal != "" {
		ph = s.hash(q.Principal)
	}
	if q.Action != "" {
		ac = tok(q.Action)
	}
	msgs, err := readSubject(ctx, s.audit, s.prefix+".audit."+ph+"."+ac)
	if err != nil {
		return nil, err
	}
	var out []store.AuditRecord
	for i := len(msgs) - 1; i >= 0; i-- { // newest first
		var r store.AuditRecord
		if err := json.Unmarshal(msgs[i].Data, &r); err != nil {
			return nil, err
		}
		if r.At.Before(q.Since) {
			continue
		}
		out = append(out, r)
	}
	return limit(out, q.Limit), nil
}

func limit[T any](in []T, n int) []T {
	if n <= 0 {
		n = 50
	}
	if len(in) > n {
		return in[:n]
	}
	return in
}

func (s *Store) AppendFitness(ctx context.Context, f store.FitnessScore) (bool, error) {
	if f.At.IsZero() {
		f.At = s.now()
	}
	if _, err := s.guards.Create(ctx, "fit."+tok(f.RunID)+"."+tok(f.Scenario), []byte("1")); err != nil {
		if errors.Is(err, jetstream.ErrKeyExists) {
			return false, nil
		}
		return false, wrap(err)
	}
	b, _ := json.Marshal(f)
	_, err := s.js.Publish(ctx, s.prefix+".fit."+tok(f.Crew)+"."+tok(f.Scenario), b)
	return err == nil, wrap(err)
}

func (s *Store) FitnessHistory(ctx context.Context, q store.FitnessQuery) ([]store.FitnessScore, error) {
	sc := "*"
	if q.Scenario != "" {
		sc = tok(q.Scenario)
	}
	msgs, err := readSubject(ctx, s.fitness, s.prefix+".fit."+tok(q.Crew)+"."+sc)
	if err != nil {
		return nil, err
	}
	var out []store.FitnessScore
	for _, m := range msgs {
		var r store.FitnessScore
		if err := json.Unmarshal(m.Data, &r); err != nil {
			return nil, err
		}
		if !r.At.Before(q.Since) {
			out = append(out, r)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].At.After(out[j].At) })
	return limit(out, q.Limit), nil
}

// ---- erasure ----

func (s *Store) dropSources(ctx context.Context, idxPrefix string, match func(store.SourceRecord) bool, rep *store.EraseReport) error {
	keys, err := listKeys(ctx, s.facts, idxPrefix+".>")
	if err != nil {
		return err
	}
	skip := len(strings.Split(idxPrefix, "."))
	for _, ik := range keys {
		fk := strings.Join(strings.Split(ik, ".")[skip:], ".")
		f, _, err := getJSON[factRec](ctx, s.facts, fk)
		if errors.Is(err, store.ErrNotFound) {
			if err := s.delIndex(ctx, []string{ik}); err != nil {
				return err
			}
			continue
		}
		if err != nil {
			return err
		}
		var keep []store.SourceRecord
		for _, src := range f.Sources {
			if !match(src) {
				keep = append(keep, src)
			}
		}
		dropped := len(f.Sources) - len(keep)
		if len(keep) == 0 {
			if err := s.facts.Purge(ctx, fk); err != nil {
				return wrap(err)
			}
			rep.Facts++
		} else if dropped > 0 {
			if err := updateJSON(ctx, s.facts, fk, func(r *factRec) { r.Sources = keep }); err != nil {
				return err
			}
			rep.SourcesDropped += dropped
		}
		if err := s.delIndex(ctx, srcKeys(f.Sources, fk)); err != nil {
			return err
		}
		if len(keep) > 0 {
			if err := s.putIndex(ctx, srcKeys(keep, fk)); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Store) eraseConversation(ctx context.Context, id string, rep *store.EraseReport) error {
	if err := s.dropSources(ctx, "src.c."+tok(id), func(x store.SourceRecord) bool { return x.ConversationID == id }, rep); err != nil {
		return err
	}
	r, _, err := getJSON[convRec](ctx, s.conv, convKey(id))
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := s.dropTurnsAndIndex(ctx, r); err != nil {
		return err
	}
	rep.Conversations++
	return wrap(s.conv.Purge(ctx, convKey(id)))
}

func (s *Store) EraseConversation(ctx context.Context, id string) (store.EraseReport, error) {
	var rep store.EraseReport
	if err := s.eraseConversation(ctx, id, &rep); err != nil {
		return rep, err
	}
	return rep, s.AppendAudit(ctx, store.AuditEntry{Action: "erase.conversation", Objects: []string{id}})
}

func (s *Store) ErasePrincipal(ctx context.Context, principal string) (store.EraseReport, error) {
	var rep store.EraseReport
	h := s.hash(principal)
	keys, err := listKeys(ctx, s.conv, "own."+tok(principal)+".>")
	if err != nil {
		return rep, err
	}
	for _, k := range keys {
		r, _, err := getJSON[convRec](ctx, s.conv, k)
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			return rep, err
		}
		if err := s.eraseConversation(ctx, r.ID, &rep); err != nil {
			return rep, err
		}
	}
	if err := s.dropSources(ctx, "src.p."+h, func(x store.SourceRecord) bool { return x.PrincipalHash == h }, &rep); err != nil {
		return rep, err
	}
	rest, err := listKeys(ctx, s.facts, "person."+h+".*")
	if err != nil {
		return rep, err
	}
	for _, k := range rest {
		if err := s.facts.Purge(ctx, k); err != nil {
			return rep, wrap(err)
		}
		rep.Facts++
	}
	return rep, s.AppendAudit(ctx, store.AuditEntry{Principal: principal, Action: "erase.principal"})
}

// Sweep removes expired conversations and person facts. KV has no TTL per
// record, so the store scans for them.
func (s *Store) Sweep(ctx context.Context) (int, error) {
	now := s.now()
	n := 0
	keys, err := listKeys(ctx, s.conv, "conv.*")
	if err != nil {
		return 0, err
	}
	for _, k := range keys {
		r, _, err := getJSON[convRec](ctx, s.conv, k)
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			return n, err
		}
		if expired(r.ExpiresAt, now) {
			if err := s.dropTurnsAndIndex(ctx, r); err != nil {
				return n, err
			}
			if err := s.conv.Purge(ctx, k); err != nil {
				return n, wrap(err)
			}
			n++
		}
	}
	fkeys, err := listKeys(ctx, s.facts, "person.*.*")
	if err != nil {
		return n, err
	}
	for _, k := range fkeys {
		f, _, err := getJSON[factRec](ctx, s.facts, k)
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			return n, err
		}
		if expired(f.ExpiresAt, now) {
			if err := s.delIndex(ctx, srcKeys(f.Sources, k)); err != nil {
				return n, err
			}
			if err := s.facts.Purge(ctx, k); err != nil {
				return n, wrap(err)
			}
			n++
		}
	}
	return n, nil
}
