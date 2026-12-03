package pgstore

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	pgvector "github.com/pgvector/pgvector-go"

	"github.com/kubemoot/kubemoot/moot-store/internal/pgstore/db"
	"github.com/kubemoot/kubemoot/moot-store/internal/store"
)

// row is a recalled fact before its sources are read.
type row struct {
	id                    string
	body                  string
	attrs                 []byte
	created, updated, use time.Time
	score                 float64
	relevant              bool
	expires               *time.Time
}

// Recall returns up to K facts of one scope. Relevant facts come first: those
// whose vector is at least MinSimilarity close, then those that share a word
// with the question (which also finds facts stored without a vector). The rest
// of the places are the most recently used facts.
func (s *Store) Recall(ctx context.Context, ref store.ScopeRef, q store.RecallQuery) ([]store.Hit, error) {
	if err := store.CheckRecall(s.cfg, ref, q); err != nil {
		return nil, err
	}
	sc, k := s.scope(ref), store.RecallK(q.K)
	rows, err := s.gather(ctx, sc, q, k)
	if err != nil {
		return nil, wrap(err)
	}
	hits, err := s.hits(ctx, sc, ref.Scope, rows)
	if err != nil {
		return nil, wrap(err)
	}
	s.touch(ctx, sc, ref.Scope, hits)
	return hits, nil
}

// gather collects at most k rows: the relevant ones in order, then recency.
func (s *Store) gather(ctx context.Context, sc dbScope, q store.RecallQuery, k int) ([]row, error) {
	var out []row
	seen := map[string]bool{}
	add := func(rs []row) {
		for _, r := range rs {
			if !seen[r.id] && len(out) < k {
				seen[r.id] = true
				out = append(out, r)
			}
		}
	}
	if len(q.Vector) > 0 {
		rs, err := s.byVector(ctx, sc, q.Vector, k)
		if err != nil {
			return nil, err
		}
		add(rs)
	}
	rs, err := s.byWords(ctx, sc, q.Text, k)
	if err != nil {
		return nil, err
	}
	add(rs)
	recent, err := s.recent(ctx, sc, k+len(out))
	if err != nil {
		return nil, err
	}
	add(recent)
	return out, nil
}

func (s *Store) byWords(ctx context.Context, sc dbScope, text string, k int) ([]row, error) {
	words := store.Words(text)
	if len(words) == 0 {
		return nil, nil
	}
	now := s.now()
	rs, err := s.q.RecallByWords(ctx, db.RecallByWordsParams{
		Scope: sc.scope, ScopeRef: sc.ref, ToTsquery: strings.Join(words, " | "), ExpiresAt: &now, Limit: int32(k),
	})
	out := make([]row, len(rs))
	for i, r := range rs {
		out[i] = row{r.ID, r.Body, r.Attrs, r.CreatedAt, r.UpdatedAt, r.UsedAt, r.Score, true, nil}
	}
	return out, err
}

func (s *Store) recent(ctx context.Context, sc dbScope, k int) ([]row, error) {
	now := s.now()
	rs, err := s.q.RecallRecent(ctx, db.RecallRecentParams{Scope: sc.scope, ScopeRef: sc.ref, ExpiresAt: &now,
		Limit: int32(k)})
	out := make([]row, len(rs))
	for i, r := range rs {
		out[i] = row{r.ID, r.Body, r.Attrs, r.CreatedAt, r.UpdatedAt, r.UsedAt, 0, false, r.ExpiresAt}
	}
	return out, err
}

// byVectorSQL is formatted with the pinned dimension (an integer): the index is over
// embedding::vector(N), and the query must use the same expression to use it.
const byVectorSQL = "SELECT id, body, attrs, created_at, updated_at, used_at, " +
	"(1 - (embedding::vector(%[1]d) <=> $3))::float8 FROM facts " +
	"WHERE scope = $1 AND scope_ref = $2 AND embedding IS NOT NULL AND (expires_at IS NULL OR expires_at > $4) " +
	"ORDER BY embedding::vector(%[1]d) <=> $3 LIMIT $5"

// byVector is written by hand rather than in queries.sql: the index is over the
// pinned dimension (embedding::vector(N)), and the query must use the same
// expression to use it. N is the validated integer dimension.
func (s *Store) byVector(ctx context.Context, sc dbScope, v []float32, k int) ([]row, error) {
	sql := fmt.Sprintf(byVectorSQL, s.cfg.VectorDim)
	now := s.now()
	rs, err := s.pool.Query(ctx, sql, sc.scope, sc.ref, pgvector.NewVector(v), now, k)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rs, func(r pgx.CollectableRow) (row, error) {
		var x row
		err := r.Scan(&x.id, &x.body, &x.attrs, &x.created, &x.updated, &x.use, &x.score)
		x.relevant = x.score >= s.cfg.MinSimilarity
		return x, err
	})
	return relevantFirst(out), err
}

// relevantFirst keeps the vector order and drops the rows that are not close
// enough to count: they take their place among the recent facts instead.
func relevantFirst(rows []row) []row {
	out := rows[:0]
	for _, r := range rows {
		if r.relevant {
			out = append(out, r)
		}
	}
	return out
}

// hits reads the sources of the chosen facts and builds the answer.
func (s *Store) hits(ctx context.Context, sc dbScope, scope store.Scope, rows []row) ([]store.Hit, error) {
	ids := make([]string, len(rows))
	for i, r := range rows {
		ids[i] = r.id
	}
	srcs, err := s.q.SourcesOf(ctx, db.SourcesOfParams{Scope: sc.scope, ScopeRef: sc.ref, Column3: ids})
	if err != nil {
		return nil, err
	}
	byFact := map[string][]store.SourceRecord{}
	for _, x := range srcs {
		byFact[x.FactID] = append(byFact[x.FactID], store.SourceRecord{ConversationID: x.ConversationID,
			PrincipalHash: x.PrincipalHash})
	}
	out := make([]store.Hit, len(rows))
	for i, r := range rows {
		out[i] = store.Hit{Score: r.score, Relevant: r.relevant, Fact: store.StoredFact{
			ID: r.id, Text: r.body, Attributes: attrsOf(r.attrs), Scope: scope, Sources: byFact[r.id],
			CreatedAt: r.created, UpdatedAt: r.updated, UsedAt: r.use,
		}}
	}
	return out, nil
}

// touch refreshes the use time of recalled facts last used before the touch
// interval. A person's facts expire from their last write, so they are not
// touched. A failed touch never fails a recall.
func (s *Store) touch(ctx context.Context, sc dbScope, scope store.Scope, hits []store.Hit) {
	if scope == store.ScopePerson || len(hits) == 0 {
		return
	}
	ids := make([]string, len(hits))
	for i, h := range hits {
		ids[i] = h.Fact.ID
	}
	now := s.now()
	_ = s.q.TouchFacts(ctx, db.TouchFactsParams{
		Now: now, NewExpires: timePtr(s.cfg.FactExpiry(scope)), Scope: sc.scope, ScopeRef: sc.ref, Ids: ids,
		StaleBefore: now.Add(-s.cfg.TouchAfter),
	})
}
