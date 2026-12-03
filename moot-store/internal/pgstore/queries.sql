-- name: DeleteExpiredConversation :exec
DELETE FROM conversations WHERE id = $1 AND expires_at IS NOT NULL AND expires_at <= $2;

-- name: InsertConversation :execrows
INSERT INTO conversations (id, owner_hash, title, created_at, updated_at, expires_at)
VALUES ($1, $2, $3, $4, $4, $5)
ON CONFLICT (id) DO NOTHING;

-- name: ConversationOwnerHash :one
SELECT owner_hash FROM conversations WHERE id = $1;

-- name: GetLiveConversation :one
SELECT id, owner_hash, title, created_at, updated_at FROM conversations
WHERE id = $1 AND (expires_at IS NULL OR expires_at > $2);

-- name: TouchConversation :execrows
UPDATE conversations SET updated_at = GREATEST(updated_at, $3), expires_at = $4
WHERE id = $1 AND owner_hash = $2 AND (expires_at IS NULL OR expires_at > $3);

-- name: InsertTurn :exec
INSERT INTO turns (conversation_id, role, body, crew, at) VALUES ($1, $2, $3, $4, $5);

-- name: ListTurns :many
SELECT role, body, crew, at FROM turns WHERE conversation_id = $1 ORDER BY seq;

-- name: ListLiveConversations :many
SELECT id, title, created_at, updated_at FROM conversations
WHERE owner_hash = $1 AND updated_at >= $2 AND (expires_at IS NULL OR expires_at > $3)
ORDER BY updated_at DESC, id
LIMIT $4;

-- name: ConversationIDsByOwner :many
SELECT id FROM conversations WHERE owner_hash = $1;

-- name: DeleteConversation :execrows
DELETE FROM conversations WHERE id = $1;

-- name: SweepConversations :execrows
DELETE FROM conversations WHERE expires_at IS NOT NULL AND expires_at <= $1;

-- name: DeleteExpiredFact :exec
DELETE FROM facts WHERE scope = $1 AND scope_ref = $2 AND id = $3 AND expires_at IS NOT NULL AND expires_at <= $4;

-- name: InsertFact :execrows
INSERT INTO facts (scope, scope_ref, id, body, search, attrs, embedding, created_at, updated_at, used_at, expires_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $8, $8, $9)
ON CONFLICT (scope, scope_ref, id) DO NOTHING;

-- name: LockFactBody :one
SELECT body FROM facts WHERE scope = $1 AND scope_ref = $2 AND id = $3 FOR UPDATE;

-- name: MergeFact :exec
UPDATE facts
SET attrs = $4, search = $5, embedding = COALESCE(embedding, $6), updated_at = $7, used_at = $7, expires_at = $8
WHERE scope = $1 AND scope_ref = $2 AND id = $3;

-- name: ReplaceFact :exec
UPDATE facts
SET body = $4, search = $5, attrs = $6, embedding = $7, updated_at = $8, used_at = $8, expires_at = $9
WHERE scope = $1 AND scope_ref = $2 AND id = $3;

-- name: DeleteSources :exec
DELETE FROM fact_sources WHERE scope = $1 AND scope_ref = $2 AND fact_id = $3;

-- name: InsertSource :exec
INSERT INTO fact_sources (scope, scope_ref, fact_id, conversation_id, principal_hash)
VALUES ($1, $2, $3, $4, $5)
ON CONFLICT DO NOTHING;

-- name: EvictLeastRecentlyUsed :execrows
DELETE FROM facts WHERE (scope, scope_ref, id) IN (
    SELECT f.scope, f.scope_ref, f.id FROM facts f
    WHERE f.scope = $1 AND f.scope_ref = $2 AND (f.expires_at IS NULL OR f.expires_at > $3)
    ORDER BY f.used_at DESC, f.created_at DESC, f.id DESC
    OFFSET $4
);

-- name: RecallByWords :many
SELECT id, body, attrs, created_at, updated_at, used_at,
       ts_rank(to_tsvector('simple', search), to_tsquery('simple', $3))::float8 AS score
FROM facts
WHERE scope = $1 AND scope_ref = $2 AND (expires_at IS NULL OR expires_at > $4)
  AND to_tsvector('simple', search) @@ to_tsquery('simple', $3)
ORDER BY score DESC, used_at DESC, id
LIMIT $5;

-- name: RecallRecent :many
SELECT id, body, attrs, created_at, updated_at, used_at, expires_at FROM facts
WHERE scope = $1 AND scope_ref = $2 AND (expires_at IS NULL OR expires_at > $3)
ORDER BY used_at DESC, id
LIMIT $4;

-- name: SourcesOf :many
SELECT fact_id, conversation_id, principal_hash FROM fact_sources
WHERE scope = $1 AND scope_ref = $2 AND fact_id = ANY($3::text[]);

-- name: TouchFacts :exec
UPDATE facts SET used_at = sqlc.arg('now'), expires_at = sqlc.narg('new_expires')::timestamptz
WHERE scope = sqlc.arg('scope') AND scope_ref = sqlc.arg('scope_ref') AND id = ANY(sqlc.arg('ids')::text[])
  AND used_at <= sqlc.arg('stale_before');

-- name: CountScope :one
SELECT count(*) FROM facts WHERE scope = 'crew' AND scope_ref = sqlc.arg('crew') AND (expires_at IS NULL OR expires_at > sqlc.arg('now'));

-- name: PromoteFacts :exec
INSERT INTO facts (scope, scope_ref, id, body, search, attrs, embedding, created_at, updated_at, used_at, expires_at)
SELECT 'moot', '-', f.id, f.body, f.search, f.attrs, f.embedding, f.created_at, f.updated_at, f.used_at, sqlc.narg('new_expires')::timestamptz
FROM facts f WHERE f.scope = 'crew' AND f.scope_ref = sqlc.arg('crew') AND (f.expires_at IS NULL OR f.expires_at > sqlc.arg('now'))
ON CONFLICT (scope, scope_ref, id) DO NOTHING;

-- The Moot keeps its own text: sources move only to a Moot fact with the same text, so a
-- conversation is never linked to words it did not produce.
-- name: PromoteSources :exec
INSERT INTO fact_sources (scope, scope_ref, fact_id, conversation_id, principal_hash)
SELECT 'moot', '-', s.fact_id, s.conversation_id, s.principal_hash
FROM fact_sources s
JOIN facts f ON f.scope = s.scope AND f.scope_ref = s.scope_ref AND f.id = s.fact_id
JOIN facts m ON m.scope = 'moot' AND m.scope_ref = '-' AND m.id = f.id AND m.body = f.body
WHERE s.scope = 'crew' AND s.scope_ref = sqlc.arg('crew') AND (f.expires_at IS NULL OR f.expires_at > sqlc.arg('now'))
ON CONFLICT DO NOTHING;

-- A Moot fact past its retention counts as absent when a crew fact with its id is promoted.
-- name: DropExpiredPromotionTargets :exec
DELETE FROM facts m
WHERE m.scope = 'moot' AND m.scope_ref = '-' AND m.expires_at IS NOT NULL AND m.expires_at <= sqlc.arg('now')
  AND m.id IN (SELECT c.id FROM facts c WHERE c.scope = 'crew' AND c.scope_ref = sqlc.arg('crew'));

-- name: DeleteScope :many
DELETE FROM facts WHERE scope = $1 AND scope_ref = $2 RETURNING id;

-- name: InsertForgotten :exec
INSERT INTO forgotten (key, at) VALUES ($1, $2) ON CONFLICT (key) DO NOTHING;

-- name: ForgottenKeys :many
SELECT key FROM forgotten WHERE key = ANY($1::text[]);

-- name: DropSourcesByConversation :many
DELETE FROM fact_sources WHERE conversation_id = $1 RETURNING scope, scope_ref, fact_id;

-- name: DropSourcesByPrincipal :many
DELETE FROM fact_sources WHERE principal_hash = $1 RETURNING scope, scope_ref, fact_id;

-- name: CountSources :one
SELECT count(*) FROM fact_sources WHERE scope = $1 AND scope_ref = $2 AND fact_id = $3;

-- name: DeleteFact :execrows
DELETE FROM facts WHERE scope = $1 AND scope_ref = $2 AND id = $3;

-- name: SweepFacts :execrows
DELETE FROM facts WHERE expires_at IS NOT NULL AND expires_at <= $1;

-- name: Unembedded :many
SELECT scope, scope_ref, id, body FROM facts
WHERE embedding IS NULL AND (expires_at IS NULL OR expires_at > $1)
ORDER BY created_at, scope, scope_ref, id
LIMIT $2;

-- name: SetVector :execrows
UPDATE facts SET embedding = $4
WHERE scope = $1 AND scope_ref = $2 AND id = $3 AND (expires_at IS NULL OR expires_at > $5);

-- name: InsertAudit :exec
INSERT INTO audit (at, principal_hash, action, objects) VALUES ($1, $2, $3, $4);

-- name: ListAudit :many
SELECT at, principal_hash, action, objects FROM audit
WHERE (sqlc.narg('principal_hash')::text IS NULL OR principal_hash = sqlc.narg('principal_hash'))
  AND (sqlc.narg('action')::text IS NULL OR action = sqlc.narg('action'))
  AND at >= sqlc.arg('since')
ORDER BY at DESC, seq DESC
LIMIT sqlc.arg('max');

-- name: InsertFitness :execrows
INSERT INTO fitness_scores (crew, run_id, scenario, suite, score, at)
VALUES ($1, $2, $3, $4, $5, $6)
ON CONFLICT (crew, run_id, scenario) DO NOTHING;

-- name: ListFitness :many
SELECT run_id, scenario, crew, suite, score, at FROM fitness_scores
WHERE crew = sqlc.arg('crew')
  AND (sqlc.narg('scenario')::text IS NULL OR scenario = sqlc.narg('scenario'))
  AND at >= sqlc.arg('since')
ORDER BY at DESC, run_id DESC
LIMIT sqlc.arg('max');

-- A conversation idle past the hot window, for a Moot that keeps no people data.
-- name: SweepIdleConversations :execrows
DELETE FROM conversations WHERE updated_at <= $1;

-- A Moot that keeps no people data keeps no person scope.
-- name: SweepPersonScope :execrows
DELETE FROM facts WHERE scope = 'person';
