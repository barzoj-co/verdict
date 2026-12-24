-- P1 / ENG-STOR-1: harden api_tokens UPDATE surface, block physical deletes,
-- and add immutability triggers on audit_log / test_case_revisions.
-- Forward-only: do not edit 001..012.
-- Pattern matches 011/012: CREATE OR REPLACE guards + DROP TRIGGER IF EXISTS,
-- column-level UPDATE grants for verdict_app, and DO $$ role existence checks
-- so CI (role already present) and fresh prod bootstrap both apply cleanly.

-- ---------------------------------------------------------------------------
-- api_tokens: only revoked_at / revoked_by / last_used_at may change
-- ---------------------------------------------------------------------------

CREATE OR REPLACE FUNCTION api_tokens_immutable_guard()
RETURNS trigger
LANGUAGE plpgsql
AS $$
BEGIN
  IF TG_OP = 'DELETE' THEN
    RAISE EXCEPTION 'api_tokens: physical DELETE is forbidden'
      USING ERRCODE = 'insufficient_privilege';
  END IF;

  -- Soft-revoke is one-way: once revoked_at is set it cannot change (or clear).
  IF OLD.revoked_at IS NOT NULL AND NEW.revoked_at IS DISTINCT FROM OLD.revoked_at THEN
    RAISE EXCEPTION 'api_tokens: cannot un-revoke or change revoked_at'
      USING ERRCODE = 'check_violation';
  END IF;

  -- revoked_by may only be set together with the initial revoke; never without
  -- revoked_at, and never overwritten after revoke.
  IF OLD.revoked_at IS NOT NULL AND NEW.revoked_by IS DISTINCT FROM OLD.revoked_by THEN
    RAISE EXCEPTION 'api_tokens: cannot change revoked_by after revoke'
      USING ERRCODE = 'check_violation';
  END IF;
  IF NEW.revoked_by IS DISTINCT FROM OLD.revoked_by AND NEW.revoked_at IS NULL THEN
    RAISE EXCEPTION 'api_tokens: cannot set revoked_by without revoked_at'
      USING ERRCODE = 'check_violation';
  END IF;

  -- last_used_at is monotonic: once set it cannot clear or move backward.
  IF OLD.last_used_at IS NOT NULL
     AND (NEW.last_used_at IS NULL OR NEW.last_used_at < OLD.last_used_at)
  THEN
    RAISE EXCEPTION 'api_tokens: last_used_at cannot clear or move backward'
      USING ERRCODE = 'check_violation';
  END IF;

  IF NEW.tenant_id IS DISTINCT FROM OLD.tenant_id
     OR NEW.id IS DISTINCT FROM OLD.id
     OR NEW.name IS DISTINCT FROM OLD.name
     OR NEW.prefix IS DISTINCT FROM OLD.prefix
     OR NEW.token_hash IS DISTINCT FROM OLD.token_hash
     OR NEW.scopes IS DISTINCT FROM OLD.scopes
     OR NEW.project_ids IS DISTINCT FROM OLD.project_ids
     OR NEW.actor_type IS DISTINCT FROM OLD.actor_type
     OR NEW.created_at IS DISTINCT FROM OLD.created_at
     OR NEW.created_by IS DISTINCT FROM OLD.created_by
     OR NEW.expires_at IS DISTINCT FROM OLD.expires_at
  THEN
    RAISE EXCEPTION 'api_tokens: identity and credential columns are immutable'
      USING ERRCODE = 'insufficient_privilege';
  END IF;

  RETURN NEW;
END;
$$;

DROP TRIGGER IF EXISTS api_tokens_immutable_guard_trg ON api_tokens;
CREATE TRIGGER api_tokens_immutable_guard_trg
  BEFORE UPDATE OR DELETE ON api_tokens
  FOR EACH ROW
  EXECUTE FUNCTION api_tokens_immutable_guard();

-- Column-level UPDATE: soft-revoke + last_used touch only.
-- revoked_by is required by RevokeToken; last_used_at by TouchTokenLastUsed.
DO $$
BEGIN
  IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'verdict_app') THEN
    REVOKE UPDATE ON TABLE api_tokens FROM verdict_app;
    GRANT SELECT, INSERT ON TABLE api_tokens TO verdict_app;
    GRANT UPDATE (revoked_at, revoked_by, last_used_at) ON TABLE api_tokens TO verdict_app;
    REVOKE DELETE ON TABLE api_tokens FROM verdict_app;
  END IF;
END $$;

-- ---------------------------------------------------------------------------
-- audit_log / test_case_revisions: no role may UPDATE or DELETE history rows
-- ---------------------------------------------------------------------------

CREATE OR REPLACE FUNCTION audit_log_immutable_guard()
RETURNS trigger
LANGUAGE plpgsql
AS $$
BEGIN
  RAISE EXCEPTION 'audit_log: rows are immutable'
    USING ERRCODE = 'insufficient_privilege';
END;
$$;

DROP TRIGGER IF EXISTS audit_log_immutable_guard_trg ON audit_log;
CREATE TRIGGER audit_log_immutable_guard_trg
  BEFORE UPDATE OR DELETE ON audit_log
  FOR EACH ROW
  EXECUTE FUNCTION audit_log_immutable_guard();

CREATE OR REPLACE FUNCTION test_case_revisions_immutable_guard()
RETURNS trigger
LANGUAGE plpgsql
AS $$
BEGIN
  RAISE EXCEPTION 'test_case_revisions: rows are immutable'
    USING ERRCODE = 'insufficient_privilege';
END;
$$;

DROP TRIGGER IF EXISTS test_case_revisions_immutable_guard_trg ON test_case_revisions;
CREATE TRIGGER test_case_revisions_immutable_guard_trg
  BEFORE UPDATE OR DELETE ON test_case_revisions
  FOR EACH ROW
  EXECUTE FUNCTION test_case_revisions_immutable_guard();
