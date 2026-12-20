-- T-07 / REQ-ING-001..007: CI ingest columns + append-only unmapped_results revisions.
-- Forward-only: do not edit 001..011.
-- FORCE RLS + policies TO verdict_app hide rows from the table owner.
-- Disable RLS for backfill UPDATEs, then restore FORCE RLS.
-- unmapped_results becomes revisioned like test_results:
--   SELECT/INSERT + column UPDATE (is_current, superseded_by); zero DELETE.

-- ---------------------------------------------------------------------------
-- test_results: duplicate grouping metadata for a single report
-- ---------------------------------------------------------------------------

ALTER TABLE test_results
  ADD COLUMN IF NOT EXISTS duplicate BOOLEAN NOT NULL DEFAULT false,
  ADD COLUMN IF NOT EXISTS occurrence_count INT NOT NULL DEFAULT 1;

ALTER TABLE test_results
  DROP CONSTRAINT IF EXISTS test_results_occurrence_count_check;

ALTER TABLE test_results
  ADD CONSTRAINT test_results_occurrence_count_check
  CHECK (occurrence_count >= 1);

-- Extend immutability guard to cover the new content columns.
CREATE OR REPLACE FUNCTION test_results_immutable_guard()
RETURNS trigger
LANGUAGE plpgsql
AS $$
BEGIN
  IF OLD.is_current IS FALSE AND NEW.is_current IS TRUE THEN
    RAISE EXCEPTION 'test_results: cannot resurrect a superseded row'
      USING ERRCODE = 'check_violation';
  END IF;
  IF NEW.tenant_id IS DISTINCT FROM OLD.tenant_id
     OR NEW.id IS DISTINCT FROM OLD.id
     OR NEW.run_id IS DISTINCT FROM OLD.run_id
     OR NEW.test_case_id IS DISTINCT FROM OLD.test_case_id
     OR NEW.ingest_id IS DISTINCT FROM OLD.ingest_id
     OR NEW.status IS DISTINCT FROM OLD.status
     OR NEW.duration_ms IS DISTINCT FROM OLD.duration_ms
     OR NEW.message IS DISTINCT FROM OLD.message
     OR NEW.stack_trace IS DISTINCT FROM OLD.stack_trace
     OR NEW.notes IS DISTINCT FROM OLD.notes
     OR NEW.error_message IS DISTINCT FROM OLD.error_message
     OR NEW.artifact_url IS DISTINCT FROM OLD.artifact_url
     OR NEW.step_results IS DISTINCT FROM OLD.step_results
     OR NEW.reporter IS DISTINCT FROM OLD.reporter
     OR NEW.actor IS DISTINCT FROM OLD.actor
     OR NEW.duplicate IS DISTINCT FROM OLD.duplicate
     OR NEW.occurrence_count IS DISTINCT FROM OLD.occurrence_count
     OR NEW.created_at IS DISTINCT FROM OLD.created_at
  THEN
    RAISE EXCEPTION 'test_results: content columns are immutable'
      USING ERRCODE = 'insufficient_privilege';
  END IF;
  RETURN NEW;
END;
$$;

-- ---------------------------------------------------------------------------
-- unmapped_results: evolve to automation_key + append-only revisions
-- ---------------------------------------------------------------------------

ALTER TABLE unmapped_results
  ADD COLUMN IF NOT EXISTS automation_key TEXT,
  ADD COLUMN IF NOT EXISTS error_message TEXT,
  ADD COLUMN IF NOT EXISTS duplicate BOOLEAN NOT NULL DEFAULT false,
  ADD COLUMN IF NOT EXISTS occurrence_count INT NOT NULL DEFAULT 1,
  ADD COLUMN IF NOT EXISTS is_current BOOLEAN NOT NULL DEFAULT true,
  ADD COLUMN IF NOT EXISTS superseded_by UUID;

ALTER TABLE unmapped_results DISABLE ROW LEVEL SECURITY;

-- Backfill automation_key from legacy raw_identifier when present.
UPDATE unmapped_results
SET automation_key = COALESCE(NULLIF(automation_key, ''), NULLIF(raw_identifier, ''), 'unknown')
WHERE automation_key IS NULL OR automation_key = '';

UPDATE unmapped_results
SET error_message = COALESCE(error_message, NULLIF(message, ''))
WHERE error_message IS NULL;

-- Collapse legacy duplicates per (run, automation_key) to one current row.
WITH ranked AS (
  SELECT tenant_id, id,
         ROW_NUMBER() OVER (
           PARTITION BY tenant_id, run_id, automation_key
           ORDER BY created_at DESC, id DESC
         ) AS rn,
         FIRST_VALUE(id) OVER (
           PARTITION BY tenant_id, run_id, automation_key
           ORDER BY created_at DESC, id DESC
         ) AS newest_id
  FROM unmapped_results
)
UPDATE unmapped_results AS ur
SET is_current = false,
    superseded_by = ranked.newest_id
FROM ranked
WHERE ur.tenant_id = ranked.tenant_id
  AND ur.id = ranked.id
  AND ranked.rn > 1;

ALTER TABLE unmapped_results ENABLE ROW LEVEL SECURITY;
ALTER TABLE unmapped_results FORCE ROW LEVEL SECURITY;

ALTER TABLE unmapped_results
  ALTER COLUMN automation_key SET NOT NULL;

ALTER TABLE unmapped_results
  DROP CONSTRAINT IF EXISTS unmapped_results_status_check;

ALTER TABLE unmapped_results
  ADD CONSTRAINT unmapped_results_status_check
  CHECK (status IN ('passed', 'failed', 'blocked', 'skipped', 'retest', 'error'));

ALTER TABLE unmapped_results
  DROP CONSTRAINT IF EXISTS unmapped_results_occurrence_count_check;

ALTER TABLE unmapped_results
  ADD CONSTRAINT unmapped_results_occurrence_count_check
  CHECK (occurrence_count >= 1);

CREATE UNIQUE INDEX IF NOT EXISTS unmapped_results_current_uidx
  ON unmapped_results (tenant_id, run_id, automation_key)
  WHERE is_current;

CREATE INDEX IF NOT EXISTS unmapped_results_run_list_idx
  ON unmapped_results (tenant_id, run_id, created_at DESC, id DESC);

ALTER TABLE unmapped_results DROP CONSTRAINT IF EXISTS unmapped_results_superseded_by_fk;
ALTER TABLE unmapped_results
  ADD CONSTRAINT unmapped_results_superseded_by_fk
  FOREIGN KEY (tenant_id, superseded_by) REFERENCES unmapped_results (tenant_id, id)
  DEFERRABLE INITIALLY DEFERRED;

-- ENG-STOR-1: forbid mutating content columns and resurrecting superseded rows.
CREATE OR REPLACE FUNCTION unmapped_results_immutable_guard()
RETURNS trigger
LANGUAGE plpgsql
AS $$
BEGIN
  IF OLD.is_current IS FALSE AND NEW.is_current IS TRUE THEN
    RAISE EXCEPTION 'unmapped_results: cannot resurrect a superseded row'
      USING ERRCODE = 'check_violation';
  END IF;
  IF NEW.tenant_id IS DISTINCT FROM OLD.tenant_id
     OR NEW.id IS DISTINCT FROM OLD.id
     OR NEW.run_id IS DISTINCT FROM OLD.run_id
     OR NEW.ingest_id IS DISTINCT FROM OLD.ingest_id
     OR NEW.automation_key IS DISTINCT FROM OLD.automation_key
     OR NEW.raw_identifier IS DISTINCT FROM OLD.raw_identifier
     OR NEW.raw_name IS DISTINCT FROM OLD.raw_name
     OR NEW.status IS DISTINCT FROM OLD.status
     OR NEW.duration_ms IS DISTINCT FROM OLD.duration_ms
     OR NEW.message IS DISTINCT FROM OLD.message
     OR NEW.error_message IS DISTINCT FROM OLD.error_message
     OR NEW.duplicate IS DISTINCT FROM OLD.duplicate
     OR NEW.occurrence_count IS DISTINCT FROM OLD.occurrence_count
     OR NEW.resolved_test_case_id IS DISTINCT FROM OLD.resolved_test_case_id
     OR NEW.resolved_at IS DISTINCT FROM OLD.resolved_at
     OR NEW.resolved_by IS DISTINCT FROM OLD.resolved_by
     OR NEW.deleted_at IS DISTINCT FROM OLD.deleted_at
     OR NEW.deleted_by IS DISTINCT FROM OLD.deleted_by
     OR NEW.created_at IS DISTINCT FROM OLD.created_at
  THEN
    RAISE EXCEPTION 'unmapped_results: content columns are immutable'
      USING ERRCODE = 'insufficient_privilege';
  END IF;
  RETURN NEW;
END;
$$;

DROP TRIGGER IF EXISTS unmapped_results_immutable_guard_trg ON unmapped_results;
CREATE TRIGGER unmapped_results_immutable_guard_trg
  BEFORE UPDATE ON unmapped_results
  FOR EACH ROW
  EXECUTE FUNCTION unmapped_results_immutable_guard();

-- Column-level UPDATE so the app can flip is_current/superseded_by only.
REVOKE ALL ON TABLE unmapped_results FROM PUBLIC, verdict_app;
GRANT SELECT, INSERT ON TABLE unmapped_results TO verdict_app;
GRANT UPDATE (is_current, superseded_by) ON TABLE unmapped_results TO verdict_app;
REVOKE DELETE ON TABLE unmapped_results FROM verdict_app;
