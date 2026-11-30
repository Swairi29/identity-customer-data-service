-- source attribute permissions: schema delta for an existing CDS database.
--
-- Adds the source_attribute_permissions table of dbscripts/postgres.sql, and nothing
-- else. Purely additive, so it can run against a live database. Run it after
-- 004-sources-postgres.sql, which creates the sources table it references.
--
-- Existing sources get no rows, so they have no permissions until
-- PUT /sources/{sourceId}/permissions sets them.
--
-- Re-runnable. Every statement is guarded, so applying it twice is a no-op.

BEGIN;

-- What each source may do with each top-level attribute of identity_attributes or traits, through ?source=.
-- Permissions deny by default: an attribute without a row can be neither read nor written by the source.
-- can_write needs can_read. A PUT replaces the rows of a source, and deleting the source deletes them.
CREATE TABLE IF NOT EXISTS source_attribute_permissions
(
    source_id      VARCHAR(36)  NOT NULL REFERENCES sources (source_id) ON DELETE CASCADE,
    org_id         VARCHAR(255) NOT NULL,
    attribute_path VARCHAR(255) NOT NULL,
    can_read       BOOLEAN      NOT NULL,
    can_write      BOOLEAN      NOT NULL,
    PRIMARY KEY (source_id, attribute_path)
);
CREATE INDEX IF NOT EXISTS idx_source_attribute_permissions_org_id ON source_attribute_permissions (org_id);

COMMIT;
