-- A forgotten record is what an erasure leaves of a fact: the keyed hash of its scope and identifier
-- (under the Moot's hash key) and the time. No text, no attributes, no source. It lives as long as the
-- Moot, is read by no recall, list or export, and makes a write of the same fact in the same scope
-- refuse (Open Memory Protocol section 3.3.6, anti-resurrection).
CREATE TABLE forgotten (
    key text PRIMARY KEY,
    at  timestamptz NOT NULL
);
