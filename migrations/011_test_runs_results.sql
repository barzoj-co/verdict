-- T-06 / REQ-RUN-001..007: evolve test_runs / test_results for unified run API.
-- Forward-only: do not edit 001..010.
-- Keeps FORCE RLS. test_run_expected_cases stays append-only (SELECT/INSERT).
-- test_results gains UPDATE so the app can flip is_current/superseded_by on
-- resubmit (content columns of prior rows are never overwritten; no DELETE).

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

UPDATE test_runs SET started_at = created_at WHERE started_at IS NULL;

ALTER TABLE test_runs
  ALTER COLUMN started_at SET DEFAULT now(),
  ALTER COLUMN started_at SET NOT NULL;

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

UPDATE test_runs SET status = 'running' WHERE status = 'open';
UPDATE test_runs SET status = 'finished' WHERE status = 'completed';

ALTER TABLE test_runs
  ALTER COLUMN status SET DEFAULT 'running';

ALTER TABLE test_runs
  ADD CONSTRAINT test_runs_status_check
  CHECK (status IN ('running', 'finished', 'cancelled'));

ALTER TABLE test_runs
  DROP CONSTRAINT IF EXISTS test_runs_source_check;

ALTER TABLE test_runs
  ADD CONSTRAINT test_runs_source_check
  CHECK (source IN ('manual', 'ci', 'mixed'));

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

UPDATE test_results
SET notes = COALESCE(notes, NULLIF(message, '')),
    error_message = COALESCE(error_message, NULLIF(stack_trace, ''))
WHERE notes IS NULL OR error_message IS NULL;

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

-- Grant UPDATE so the app can flip is_current/superseded_by (never DELETE; never
-- overwrite status/notes of prior revision rows).
REVOKE ALL ON TABLE test_results FROM PUBLIC, verdict_app;
GRANT SELECT, INSERT, UPDATE ON TABLE test_results TO verdict_app;
REVOKE DELETE ON TABLE test_results FROM verdict_app;

REVOKE DELETE ON TABLE test_runs FROM verdict_app;
REVOKE UPDATE, DELETE ON TABLE test_run_expected_cases FROM verdict_app;
