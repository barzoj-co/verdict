-- T-03: allow unsuited test cases (REQ-CAT-002: a case belongs to at most one suite).
-- Forward-only: drop NOT NULL on test_cases.suite_id. Never modify 001..006.

ALTER TABLE test_cases
  ALTER COLUMN suite_id DROP NOT NULL;
