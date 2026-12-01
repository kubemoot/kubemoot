-- name: DeleteExpiredConversation :exec
DELETE FROM conversations WHERE id = $1 AND expires_at IS NOT NULL AND expires_at <= $2;

-- name: InsertConversation :execrows
INSERT INTO conversations (id, owner, title, created_at, updated_at, expires_at)
VALUES ($1, $2, $3, $4, $4, $5)
ON CONFLICT (id) DO NOTHING;

-- name: ConversationOwner :one
SELECT owner FROM conversations WHERE id = $1;

-- name: GetLiveConversation :one
SELECT id, owner, title, created_at, updated_at FROM conversations
WHERE id = $1 AND (expires_at IS NULL OR expires_at > $2);

-- name: TouchConversation :execrows
UPDATE conversations SET updated_at = GREATEST(updated_at, $3), expires_at = $4
WHERE id = $1 AND owner = $2 AND (expires_at IS NULL OR expires_at > $3);

-- name: InsertTurn :exec
INSERT INTO turns (conversation_id, role, body, at) VALUES ($1, $2, $3, $4);

-- name: ListTurns :many
SELECT role, body, at FROM turns WHERE conversation_id = $1 ORDER BY seq;

-- name: ListLiveConversations :many
SELECT id, owner, title, created_at, updated_at FROM conversations
WHERE owner = $1 AND updated_at >= $2 AND (expires_at IS NULL OR expires_at > $3)
ORDER BY updated_at DESC, id
LIMIT $4;

-- name: ConversationIDsByOwner :many
SELECT id FROM conversations WHERE owner = $1;

-- name: DeleteConversation :execrows
DELETE FROM conversations WHERE id = $1;

-- name: SweepConversations :execrows
DELETE FROM conversations WHERE expires_at IS NOT NULL AND expires_at <= $1;

-- name: DeleteExpiredFact :exec
DELETE FROM facts WHERE scope = $1 AND scope_ref = $2 AND id = $3 AND expires_at IS NOT NULL AND expires_at <= $4;

-- name: InsertFact :execrows
INSERT INTO facts (scope, scope_ref, id, body, embedding, created_at, updated_at, expires_at)
VALUES ($1, $2, $3, $4, $5, $6, $6, $7)
ON CONFLICT (scope, scope_ref, id) DO NOTHING;

-- name: TouchFact :exec
UPDATE facts SET updated_at = $4 WHERE scope = $1 AND scope_ref = $2 AND id = $3;

-- name: InsertSource :exec
INSERT INTO fact_sources (scope, scope_ref, fact_id, conversation_id, principal_hash)
VALUES ($1, $2, $3, $4, $5)
ON CONFLICT DO NOTHING;

-- name: RecallByVector :many
SELECT id, body, created_at, updated_at, (1 - (embedding <=> $3))::float8 AS score
FROM facts
WHERE scope = $1 AND scope_ref = $2 AND embedding IS NOT NULL AND (expires_at IS NULL OR expires_at > $4)
ORDER BY embedding <=> $3
LIMIT $5;

-- name: RecallByWords :many
SELECT id, body, created_at, updated_at,
       ts_rank(to_tsvector('simple', body), to_tsquery('simple', $3))::float8 AS score
FROM facts
WHERE scope = $1 AND scope_ref = $2 AND (expires_at IS NULL OR expires_at > $4)
  AND to_tsvector('simple', body) @@ to_tsquery('simple', $3)
ORDER BY score DESC, updated_at DESC, id
LIMIT $5;

-- name: SourcesOf :many
SELECT fact_id, conversation_id, principal_hash FROM fact_sources
WHERE scope = $1 AND scope_ref = $2 AND fact_id = ANY($3::text[]);

-- name: CountScope :one
SELECT count(*) FROM facts WHERE scope = $1 AND scope_ref = $2;

-- name: PromoteFacts :exec
INSERT INTO facts (scope, scope_ref, id, body, embedding, created_at, updated_at, expires_at)
SELECT 'moot', '-', f.id, f.body, f.embedding, f.created_at, f.updated_at, f.expires_at
FROM facts f WHERE f.scope = 'crew' AND f.scope_ref = $1
ON CONFLICT (scope, scope_ref, id) DO NOTHING;

-- name: PromoteSources :exec
INSERT INTO fact_sources (scope, scope_ref, fact_id, conversation_id, principal_hash)
SELECT 'moot', '-', s.fact_id, s.conversation_id, s.principal_hash
FROM fact_sources s WHERE s.scope = 'crew' AND s.scope_ref = $1
ON CONFLICT DO NOTHING;

-- name: DeleteScope :execrows
DELETE FROM facts WHERE scope = $1 AND scope_ref = $2;

-- name: DropSourcesByConversation :many
DELETE FROM fact_sources WHERE conversation_id = $1 RETURNING scope, scope_ref, fact_id;

-- name: DropSourcesByPrincipal :many
DELETE FROM fact_sources WHERE principal_hash = $1 RETURNING scope, scope_ref, fact_id;

-- name: CountSources :one
SELECT count(*) FROM fact_sources WHERE scope = $1 AND scope_ref = $2 AND fact_id = $3;

-- name: DeleteFact :exec
DELETE FROM facts WHERE scope = $1 AND scope_ref = $2 AND id = $3;

-- name: SweepPersonFacts :execrows
DELETE FROM facts WHERE scope = 'person' AND expires_at IS NOT NULL AND expires_at <= $1;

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
INSERT INTO fitness_scores (run_id, scenario, crew, suite, score, at)
VALUES ($1, $2, $3, $4, $5, $6)
ON CONFLICT (run_id, scenario) DO NOTHING;

-- name: ListFitness :many
SELECT run_id, scenario, crew, suite, score, at FROM fitness_scores
WHERE crew = sqlc.arg('crew')
  AND (sqlc.narg('scenario')::text IS NULL OR scenario = sqlc.narg('scenario'))
  AND at >= sqlc.arg('since')
ORDER BY at DESC, run_id DESC
LIMIT sqlc.arg('max');
