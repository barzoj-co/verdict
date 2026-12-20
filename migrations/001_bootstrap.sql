-- Verdict T-00 bootstrap: tenants, audit_log, RLS, append-only grants.
-- Roles are ensured by the migrator (Go) before this script runs.
-- Runtime role verdict_app is intentionally non-superuser with restricted privileges.

-- gen_random_uuid() is built into PostgreSQL 13+; no extension required.

CREATE TABLE IF NOT EXISTS schema_migrations (
  version TEXT PRIMARY KEY,
  applied_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS tenants (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  name TEXT NOT NULL,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  deleted_at TIMESTAMPTZ NULL
);

CREATE TABLE IF NOT EXISTS audit_log (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  tenant_id UUID NOT NULL REFERENCES tenants (id),
  actor_type TEXT NOT NULL,
  actor_id TEXT NOT NULL,
  action TEXT NOT NULL,
  entity_type TEXT NOT NULL,
  entity_id TEXT NOT NULL,
  details JSONB NULL,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS audit_log_tenant_created_idx
  ON audit_log (tenant_id, created_at DESC);

ALTER TABLE tenants ENABLE ROW LEVEL SECURITY;
ALTER TABLE tenants FORCE ROW LEVEL SECURITY;
ALTER TABLE audit_log ENABLE ROW LEVEL SECURITY;
ALTER TABLE audit_log FORCE ROW LEVEL SECURITY;

DROP POLICY IF EXISTS tenants_isolation ON tenants;
CREATE POLICY tenants_isolation ON tenants
  FOR ALL
  TO verdict_app
  USING (
    id = NULLIF(current_setting('app.tenant_id', true), '')::uuid
  )
  WITH CHECK (
    id = NULLIF(current_setting('app.tenant_id', true), '')::uuid
  );

DROP POLICY IF EXISTS audit_log_isolation ON audit_log;
CREATE POLICY audit_log_isolation ON audit_log
  FOR ALL
  TO verdict_app
  USING (
    tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid
  )
  WITH CHECK (
    tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid
  );

GRANT USAGE ON SCHEMA public TO verdict_app;
GRANT USAGE ON SCHEMA public TO verdict_migrator;

-- Storage-level append-only / no physical deletes for the runtime role.
REVOKE ALL ON TABLE tenants FROM PUBLIC;
REVOKE ALL ON TABLE audit_log FROM PUBLIC;
REVOKE ALL ON TABLE tenants FROM verdict_app;
REVOKE ALL ON TABLE audit_log FROM verdict_app;

GRANT SELECT, INSERT, UPDATE ON TABLE tenants TO verdict_app;
GRANT SELECT, INSERT ON TABLE audit_log TO verdict_app;

-- Explicitly ensure forbidden privileges stay revoked.
REVOKE DELETE ON TABLE tenants FROM verdict_app;
REVOKE UPDATE, DELETE ON TABLE audit_log FROM verdict_app;

GRANT SELECT, INSERT, UPDATE, DELETE ON TABLE tenants TO verdict_migrator;
GRANT SELECT, INSERT, UPDATE, DELETE ON TABLE audit_log TO verdict_migrator;
GRANT SELECT, INSERT, UPDATE, DELETE ON TABLE schema_migrations TO verdict_migrator;
REVOKE TRUNCATE ON TABLE tenants FROM verdict_migrator;
REVOKE TRUNCATE ON TABLE audit_log FROM verdict_migrator;
REVOKE TRUNCATE ON TABLE schema_migrations FROM verdict_migrator;

-- Later starts may migrate as verdict_migrator; that role must own these objects.
GRANT CREATE, USAGE ON SCHEMA public TO verdict_migrator;
ALTER TABLE schema_migrations OWNER TO verdict_migrator;
ALTER TABLE tenants OWNER TO verdict_migrator;
ALTER TABLE audit_log OWNER TO verdict_migrator;
