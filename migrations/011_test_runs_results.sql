-- T-06 / REQ-RUN-001..007: evolve test_runs / test_results for unified run API.
-- Forward-only: do not edit 001..010.
-- FORCE RLS + policies TO verdict_app hide rows from the table owner.
-- Disable RLS for backfill UPDATEs, then restore FORCE RLS.
-- test_run_expected_cases stays append-only (SELECT/INSERT).
-- test_results gains column UPDATE on is_current/superseded_by only
-- (content of prior revision rows is never overwritten; no DELETE).

-- ---------------------------------------------------------------------------
-- test_runs: nullable suite scope, running/finished lifecycle, release metadata
-- ---------------------------------------------------------------------------

ALTER TABLE test_runs
  ALTER COLUMN suite_id DROP NOT NULL;

ALTER TABLE test_runs
  ADD COLUMN IF NOT EXISTS release TEXT,
  ADD COLUMN IF NOT EXISTS scope_kind TEXT NOT NULL DEFAULT 'suite',
  ADD COLUMN IF NOT EXISTS scope_filter JSONB NOT NULL DEFAULT '{}'::jsonb,
  ADD COLUMN IF NOT EXISTS started_at TIMESTAMPTZ;

-- Rename completed_at → finished_at (API field name).
DO $$
BEGIN
  IF EXISTS (
    SELECT 1 FROM information_schema.columns
    WHERE table_schema = 'public' AND table_name = 'test_runs' AND column_name = 'completed_at'
  ) AND NOT EXISTS (
    SELECT 1 FROM information_schema.columns
    WHERE table_schema = 'public' AND table_name = 'test_runs' AND column_name = 'finished_at'
  ) THEN
    ALTER TABLE test_runs RENAME COLUMN completed_at TO finished_at;
  END IF;
END $$;

ALTER TABLE test_runs
  DROP CONSTRAINT IF EXISTS test_runs_status_check;

ALTER TABLE test_runs
  DROP CONSTRAINT IF EXISTS test_runs_source_check;

ALTER TABLE test_runs DISABLE ROW LEVEL SECURITY;

UPDATE test_runs SET started_at = created_at WHERE started_at IS NULL;
UPDATE test_runs SET status = 'running' WHERE status = 'open';
UPDATE test_runs SET status = 'finished' WHERE status IN ('completed', 'cancelled');
UPDATE test_runs
SET finished_at = COALESCE(finished_at, created_at)
WHERE status = 'finished' AND finished_at IS NULL;
-- T-06 public contract is manual|ci; rewrite leftover T-01 mixed runs to ci.
UPDATE test_runs SET source = 'ci' WHERE source = 'mixed';

ALTER TABLE test_runs ENABLE ROW LEVEL SECURITY;
ALTER TABLE test_runs FORCE ROW LEVEL SECURITY;

ALTER TABLE test_runs
  ALTER COLUMN started_at SET DEFAULT now(),
  ALTER COLUMN started_at SET NOT NULL;

ALTER TABLE test_runs
  ALTER COLUMN status SET DEFAULT 'running';

ALTER TABLE test_runs
  ADD CONSTRAINT test_runs_status_check
  CHECK (status IN ('running', 'finished'));

ALTER TABLE test_runs
  ADD CONSTRAINT test_runs_source_check
  CHECK (source IN ('manual', 'ci'));

ALTER TABLE test_runs
  DROP CONSTRAINT IF EXISTS test_runs_scope_kind_check;

ALTER TABLE test_runs
  ADD CONSTRAINT test_runs_scope_kind_check
  CHECK (scope_kind IN ('suite', 'project', 'filter', 'cases'));

CREATE INDEX IF NOT EXISTS test_runs_project_list_idx
  ON test_runs (tenant_id, project_id, created_at DESC, id DESC)
  WHERE deleted_at IS NULL;

CREATE INDEX IF NOT EXISTS test_runs_branch_idx
  ON test_runs (tenant_id, project_id, git_branch)
  WHERE deleted_at IS NULL;

-- ---------------------------------------------------------------------------
-- test_results: revision flags, reporter, richer payload, error status
-- ---------------------------------------------------------------------------

ALTER TABLE test_results
  ADD COLUMN IF NOT EXISTS is_current BOOLEAN NOT NULL DEFAULT true,
  ADD COLUMN IF NOT EXISTS superseded_by UUID,
  ADD COLUMN IF NOT EXISTS reporter TEXT NOT NULL DEFAULT 'agent',
  ADD COLUMN IF NOT EXISTS notes TEXT,
  ADD COLUMN IF NOT EXISTS error_message TEXT,
  ADD COLUMN IF NOT EXISTS artifact_url TEXT,
  ADD COLUMN IF NOT EXISTS step_results JSONB NOT NULL DEFAULT '[]'::jsonb;

ALTER TABLE test_results
  DROP CONSTRAINT IF EXISTS test_results_status_check;

ALTER TABLE test_results
  ADD CONSTRAINT test_results_status_check
  CHECK (status IN ('passed', 'failed', 'blocked', 'skipped', 'retest', 'error'));

ALTER TABLE test_results
  DROP CONSTRAINT IF EXISTS test_results_reporter_check;

ALTER TABLE test_results
  ADD CONSTRAINT test_results_reporter_check
  CHECK (reporter IN ('human', 'agent', 'ci'));

ALTER TABLE test_results DISABLE ROW LEVEL SECURITY;

UPDATE test_results
SET notes = COALESCE(notes, NULLIF(message, '')),
    error_message = COALESCE(error_message, NULLIF(stack_trace, ''))
WHERE notes IS NULL OR error_message IS NULL;

-- T-01 allowed multiple result rows per (run, case). Keep the newest as current
-- and mark older rows superseded so the partial unique index can be created.
WITH ranked AS (
  SELECT tenant_id, id,
         ROW_NUMBER() OVER (
           PARTITION BY tenant_id, run_id, test_case_id
           ORDER BY created_at DESC, id DESC
         ) AS rn,
         FIRST_VALUE(id) OVER (
           PARTITION BY tenant_id, run_id, test_case_id
           ORDER BY created_at DESC, id DESC
         ) AS newest_id
  FROM test_results
)
UPDATE test_results AS tr
SET is_current = false,
    superseded_by = ranked.newest_id
FROM ranked
WHERE tr.tenant_id = ranked.tenant_id
  AND tr.id = ranked.id
  AND ranked.rn > 1;

ALTER TABLE test_results ENABLE ROW LEVEL SECURITY;
ALTER TABLE test_results FORCE ROW LEVEL SECURITY;

CREATE UNIQUE INDEX IF NOT EXISTS test_results_current_uidx
  ON test_results (tenant_id, run_id, test_case_id)
  WHERE is_current;

CREATE INDEX IF NOT EXISTS test_results_run_list_idx
  ON test_results (tenant_id, run_id, created_at DESC, id DESC);

ALTER TABLE test_results DROP CONSTRAINT IF EXISTS test_results_superseded_by_fk;
ALTER TABLE test_results
  ADD CONSTRAINT test_results_superseded_by_fk
  FOREIGN KEY (tenant_id, superseded_by) REFERENCES test_results (tenant_id, id)
  DEFERRABLE INITIALLY DEFERRED;

-- Drop any prior supersession trigger from earlier 011 drafts (idempotent).
DROP TRIGGER IF EXISTS test_results_mark_superseded_trg ON test_results;
DROP FUNCTION IF EXISTS test_results_mark_superseded();

-- ENG-STOR-1: forbid mutating content columns and resurrecting superseded rows
-- even if a role somehow holds broader UPDATE privileges.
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
     OR NEW.created_at IS DISTINCT FROM OLD.created_at
  THEN
    RAISE EXCEPTION 'test_results: content columns are immutable'
      USING ERRCODE = 'insufficient_privilege';
  END IF;
  RETURN NEW;
END;
$$;

DROP TRIGGER IF EXISTS test_results_immutable_guard_trg ON test_results;
CREATE TRIGGER test_results_immutable_guard_trg
  BEFORE UPDATE ON test_results
  FOR EACH ROW
  EXECUTE FUNCTION test_results_immutable_guard();

-- Column-level UPDATE so the app can flip is_current/superseded_by only.
REVOKE ALL ON TABLE test_results FROM PUBLIC, verdict_app;
GRANT SELECT, INSERT ON TABLE test_results TO verdict_app;
GRANT UPDATE (is_current, superseded_by) ON TABLE test_results TO verdict_app;
REVOKE DELETE ON TABLE test_results FROM verdict_app;

REVOKE DELETE ON TABLE test_runs FROM verdict_app;
REVOKE UPDATE, DELETE ON TABLE test_run_expected_cases FROM verdict_app;
