-- T-08 / REQ-VIS-002..004 + REQ-OPS-004: indexes for per-case history,
-- failing/flaky analytics, and not-run lookups at dogfooding scale.

-- History / failing / flaky: current results by case, newest first.
CREATE INDEX IF NOT EXISTS test_results_case_history_idx
  ON test_results (tenant_id, test_case_id, created_at DESC, id DESC)
  WHERE is_current;

-- Join helper for project-scoped analytics (run → current results).
CREATE INDEX IF NOT EXISTS test_results_run_case_current_idx
  ON test_results (tenant_id, run_id, test_case_id)
  WHERE is_current;

-- Not-run list: expected snapshot rows without a current result.
CREATE INDEX IF NOT EXISTS test_run_expected_cases_run_code_idx
  ON test_run_expected_cases (tenant_id, run_id, test_case_code);

-- Failing/flaky branch filter: project runs ordered by recency with branch.
CREATE INDEX IF NOT EXISTS test_runs_project_branch_started_idx
  ON test_runs (tenant_id, project_id, git_branch, started_at DESC, id DESC)
  WHERE deleted_at IS NULL;
