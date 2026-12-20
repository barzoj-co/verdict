-- T-04 / REQ-ISS-001..005: extend issue_links for tracker-agnostic links.
-- Forward-only: do not edit 001..008.
-- Adds ac_id + verification_status, relaxes provider CHECK to slug regex,
-- and makes the active uniqueness key include COALESCE(ac_id, '').

ALTER TABLE issue_links
  ADD COLUMN IF NOT EXISTS ac_id TEXT,
  ADD COLUMN IF NOT EXISTS verification_status TEXT NOT NULL DEFAULT 'unverified';

ALTER TABLE issue_links
  DROP CONSTRAINT IF EXISTS issue_links_provider_check;

ALTER TABLE issue_links
  ADD CONSTRAINT issue_links_provider_check
  CHECK (provider ~ '^[a-z][a-z0-9-]{1,31}$');

ALTER TABLE issue_links
  DROP CONSTRAINT IF EXISTS issue_links_verification_status_check;

ALTER TABLE issue_links
  ADD CONSTRAINT issue_links_verification_status_check
  CHECK (verification_status IN ('verified', 'unverified', 'not_found'));

DROP INDEX IF EXISTS issue_links_active_uidx;

CREATE UNIQUE INDEX IF NOT EXISTS issue_links_active_uidx
  ON issue_links (tenant_id, test_case_id, provider, external_key, (COALESCE(ac_id, '')))
  WHERE deleted_at IS NULL;

CREATE INDEX IF NOT EXISTS issue_links_coverage_idx
  ON issue_links (tenant_id, provider, external_key)
  WHERE deleted_at IS NULL;

-- Grants unchanged from 004 (SELECT/INSERT/UPDATE for verdict_app; no DELETE).
-- FORCE RLS already enabled on issue_links.
