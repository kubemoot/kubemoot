CREATE TABLE forgotten (
    key text PRIMARY KEY,
    at  timestamptz NOT NULL,
    body text NOT NULL
);
