CREATE EXTENSION IF NOT EXISTS vector;

CREATE TABLE conversations (
    id          text PRIMARY KEY,
    owner       text NOT NULL,
    title       text NOT NULL,
    created_at  timestamptz NOT NULL,
    updated_at  timestamptz NOT NULL,
    expires_at  timestamptz
);
CREATE INDEX conversations_owner_updated ON conversations (owner, updated_at DESC);
CREATE INDEX conversations_expires ON conversations (expires_at) WHERE expires_at IS NOT NULL;

CREATE TABLE turns (
    seq             bigserial PRIMARY KEY,
    conversation_id text NOT NULL REFERENCES conversations (id) ON DELETE CASCADE,
    role            text NOT NULL,
    body            text NOT NULL,
    at              timestamptz NOT NULL
);
CREATE INDEX turns_conversation ON turns (conversation_id, seq);

CREATE TABLE facts (
    scope       text NOT NULL,
    scope_ref   text NOT NULL,
    id          text NOT NULL,
    body        text NOT NULL,
    embedding   vector(768),
    created_at  timestamptz NOT NULL,
    updated_at  timestamptz NOT NULL,
    expires_at  timestamptz,
    PRIMARY KEY (scope, scope_ref, id)
);
CREATE INDEX facts_embedding ON facts USING hnsw (embedding vector_cosine_ops);
CREATE INDEX facts_words ON facts USING gin (to_tsvector('simple', body));
CREATE INDEX facts_expires ON facts (expires_at) WHERE expires_at IS NOT NULL;

CREATE TABLE fact_sources (
    scope           text NOT NULL,
    scope_ref       text NOT NULL,
    fact_id         text NOT NULL,
    conversation_id text NOT NULL,
    principal_hash  text NOT NULL,
    PRIMARY KEY (scope, scope_ref, fact_id, conversation_id, principal_hash),
    FOREIGN KEY (scope, scope_ref, fact_id) REFERENCES facts (scope, scope_ref, id) ON DELETE CASCADE
);
CREATE INDEX fact_sources_conversation ON fact_sources (conversation_id) WHERE conversation_id <> '';
CREATE INDEX fact_sources_principal ON fact_sources (principal_hash) WHERE principal_hash <> '';

CREATE TABLE audit (
    seq            bigserial PRIMARY KEY,
    at             timestamptz NOT NULL,
    principal_hash text NOT NULL,
    action         text NOT NULL,
    objects        text[] NOT NULL
);
CREATE INDEX audit_principal ON audit (principal_hash, at DESC);
CREATE INDEX audit_action ON audit (action, at DESC);

CREATE FUNCTION audit_append_only() RETURNS trigger AS $$
BEGIN
    RAISE EXCEPTION 'audit is append-only';
END;
$$ LANGUAGE plpgsql;
CREATE TRIGGER audit_no_change BEFORE UPDATE OR DELETE ON audit
    FOR EACH ROW EXECUTE FUNCTION audit_append_only();

CREATE TABLE fitness_scores (
    run_id   text NOT NULL,
    scenario text NOT NULL,
    crew     text NOT NULL,
    suite    text NOT NULL,
    score    double precision NOT NULL,
    at       timestamptz NOT NULL,
    PRIMARY KEY (run_id, scenario)
);
CREATE INDEX fitness_crew_at ON fitness_scores (crew, at DESC);
