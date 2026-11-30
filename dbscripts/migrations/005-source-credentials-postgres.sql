-- source credentials: schema delta for an existing CDS database.
--
-- Adds the source_credentials table of dbscripts/postgres.sql, and nothing else.
-- Purely additive, so it can run against a live database. Run it after
-- 004-sources-postgres.sql, which creates the sources table it references.
--
-- Sources added before this table existed have no key: profile calls that name them
-- with ?source= get a 401 until POST /sources/{sourceId}/rotate-key gives them one.
--
-- Re-runnable. Every statement is guarded, so applying it twice is a no-op.

BEGIN;

-- The API key of each source, at most one row per source. key_hash is the SHA-256 of the key in
-- hex; the key itself is never stored. key_hint is "cds_sk_", an ellipsis (U+2026) and the last
-- 4 characters of the key, for display. Rotating the key replaces the row, and deleting the
-- source deletes it.
CREATE TABLE IF NOT EXISTS source_credentials
(
    source_id  VARCHAR(36)  PRIMARY KEY REFERENCES sources (source_id) ON DELETE CASCADE,
    org_id     VARCHAR(255) NOT NULL,
    key_hash   VARCHAR(64)  NOT NULL,
    key_hint   VARCHAR(16)  NOT NULL,
    created_at TIMESTAMPTZ  NOT NULL
);

COMMIT;
