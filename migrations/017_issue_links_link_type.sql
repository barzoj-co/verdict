-- Typed issue links: requirement (coverage) vs bug (defect backlink).
-- Forward-only: do not edit 001..016.
-- Existing rows are requirement coverage; backfill under DISABLE RLS
-- (migrator has no BYPASSRLS). Uniqueness and coverage indexes include link_type.

ALTER TABLE issue_links DISABLE ROW LEVEL SECURITY;

ALTER TABLE issue_links
  ADD COLUMN IF NOT EXISTS link_type TEXT;

UPDATE issue_links
SET link_type = 'requirement'
WHERE link_type IS NULL;

ALTER TABLE issue_links
  ALTER COLUMN link_type SET DEFAULT 'requirement',
  ALTER COLUMN link_type SET NOT NULL;

ALTER TABLE issue_links
  DROP CONSTRAINT IF EXISTS issue_links_link_type_check;

ALTER TABLE issue_links
  ADD CONSTRAINT issue_links_link_type_check
  CHECK (link_type IN ('requirement', 'bug'));

DROP INDEX IF EXISTS issue_links_active_uidx;

CREATE UNIQUE INDEX IF NOT EXISTS issue_links_active_uidx
  ON issue_links (tenant_id, test_case_id, provider, external_key, link_type, (COALESCE(ac_id, '')))
  WHERE deleted_at IS NULL;

DROP INDEX IF EXISTS issue_links_coverage_idx;

-- Coverage lookups filter by link_type (default: requirement).
CREATE INDEX IF NOT EXISTS issue_links_coverage_idx
  ON issue_links (tenant_id, link_type, provider, external_key)
  WHERE deleted_at IS NULL;

ALTER TABLE issue_links ENABLE ROW LEVEL SECURITY;
ALTER TABLE issue_links FORCE ROW LEVEL SECURITY;

-- Grants unchanged from 004 (SELECT/INSERT/UPDATE for verdict_app; no DELETE).
