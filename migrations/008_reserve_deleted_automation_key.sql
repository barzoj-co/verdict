-- REQ-CAT-009 AC3: keep automation_key reserved after soft delete.
-- Soft-deleted rows still occupy (tenant_id, project_id, automation_key).
-- Clearing automation_key via PATCH (NULL) frees it for reuse (REQ-CAT-006 AC3).
-- Forward-only: do not edit 001..007.

DROP INDEX IF EXISTS test_cases_automation_key_active_uidx;

CREATE UNIQUE INDEX IF NOT EXISTS test_cases_automation_key_uidx
  ON test_cases (tenant_id, project_id, automation_key)
  WHERE automation_key IS NOT NULL;
