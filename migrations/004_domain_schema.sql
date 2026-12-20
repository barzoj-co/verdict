-- T-01: Multi-tenant domain schema, RLS, and append-only grants.
-- Forward-only: evolves tenants/audit_log from 001 and adds catalog/run tables.
-- pg_trgm must already be installed by admin bootstrap (EnsureRoles / EnsureExtensions);
-- migrations run as non-superuser verdict_migrator and must not CREATE EXTENSION.

DO $$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM pg_extension WHERE extname = 'pg_trgm') THEN
    RAISE EXCEPTION 'extension pg_trgm is required; install via bootstrap (VERDICT_ADMIN_DATABASE_URL / -bootstrap-roles) before migrating';
  END IF;
END $$;

-- ---------------------------------------------------------------------------
-- Evolve tenants (operator-managed registry)
-- ---------------------------------------------------------------------------
-- FORCE RLS + policies TO verdict_app hide rows from the table owner.
-- Disable RLS for the duration of the backfill, then restore FORCE RLS.

ALTER TABLE tenants ADD COLUMN IF NOT EXISTS slug TEXT;
ALTER TABLE tenants ADD COLUMN IF NOT EXISTS status TEXT NOT NULL DEFAULT 'active';
ALTER TABLE tenants ADD COLUMN IF NOT EXISTS deleted_by TEXT;

ALTER TABLE tenants DISABLE ROW LEVEL SECURITY;

UPDATE tenants
SET slug = 'tenant-' || replace(id::text, '-', '')
WHERE slug IS NULL OR slug = '';

ALTER TABLE tenants ENABLE ROW LEVEL SECURITY;
ALTER TABLE tenants FORCE ROW LEVEL SECURITY;

ALTER TABLE tenants ALTER COLUMN slug SET NOT NULL;

DO $$
BEGIN
  IF NOT EXISTS (
    SELECT 1 FROM pg_constraint
    WHERE conname = 'tenants_status_check' AND conrelid = 'tenants'::regclass
  ) THEN
    ALTER TABLE tenants
      ADD CONSTRAINT tenants_status_check
      CHECK (status IN ('active', 'suspended', 'deleted'));
  END IF;
END $$;

DROP INDEX IF EXISTS tenants_slug_active_uidx;
CREATE UNIQUE INDEX tenants_slug_active_uidx
  ON tenants (slug)
  WHERE deleted_at IS NULL;

-- ---------------------------------------------------------------------------
-- Evolve audit_log to append-only shape with composite identity
-- ---------------------------------------------------------------------------

ALTER TABLE audit_log ADD COLUMN IF NOT EXISTS actor TEXT;

ALTER TABLE audit_log DISABLE ROW LEVEL SECURITY;

UPDATE audit_log
SET actor = CASE
  WHEN actor IS NOT NULL AND actor <> '' THEN actor
  WHEN actor_type IS NOT NULL OR actor_id IS NOT NULL THEN CONCAT_WS(':', actor_type, actor_id)
  ELSE 'system'
END
WHERE actor IS NULL OR actor = '';

ALTER TABLE audit_log ALTER COLUMN actor SET NOT NULL;

ALTER TABLE audit_log DROP COLUMN IF EXISTS actor_type;
ALTER TABLE audit_log DROP COLUMN IF EXISTS actor_id;

ALTER TABLE audit_log DROP CONSTRAINT IF EXISTS audit_log_pkey;
ALTER TABLE audit_log ADD PRIMARY KEY (tenant_id, id);

ALTER TABLE audit_log ENABLE ROW LEVEL SECURITY;
ALTER TABLE audit_log FORCE ROW LEVEL SECURITY;

-- ---------------------------------------------------------------------------
-- Domain tables
-- ---------------------------------------------------------------------------

CREATE TABLE IF NOT EXISTS api_tokens (
  tenant_id UUID NOT NULL REFERENCES tenants (id),
  id UUID NOT NULL DEFAULT gen_random_uuid(),
  name TEXT NOT NULL,
  prefix TEXT NOT NULL DEFAULT 'vrd_',
  token_hash TEXT NOT NULL,
  scopes TEXT[] NOT NULL,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  created_by TEXT NOT NULL DEFAULT '',
  expires_at TIMESTAMPTZ,
  revoked_at TIMESTAMPTZ,
  revoked_by TEXT,
  last_used_at TIMESTAMPTZ,
  PRIMARY KEY (tenant_id, id),
  CONSTRAINT api_tokens_token_hash_key UNIQUE (token_hash)
);

CREATE TABLE IF NOT EXISTS projects (
  tenant_id UUID NOT NULL REFERENCES tenants (id),
  id UUID NOT NULL DEFAULT gen_random_uuid(),
  key TEXT NOT NULL,
  name TEXT NOT NULL,
  description TEXT NOT NULL DEFAULT '',
  suite_seq BIGINT NOT NULL DEFAULT 0,
  case_seq BIGINT NOT NULL DEFAULT 0,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  created_by TEXT NOT NULL DEFAULT '',
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_by TEXT NOT NULL DEFAULT '',
  deleted_at TIMESTAMPTZ,
  deleted_by TEXT,
  PRIMARY KEY (tenant_id, id)
);

CREATE UNIQUE INDEX IF NOT EXISTS projects_tenant_key_active_uidx
  ON projects (tenant_id, key)
  WHERE deleted_at IS NULL;

CREATE TABLE IF NOT EXISTS test_suites (
  tenant_id UUID NOT NULL,
  id UUID NOT NULL DEFAULT gen_random_uuid(),
  project_id UUID NOT NULL,
  parent_id UUID,
  code TEXT NOT NULL,
  name TEXT NOT NULL,
  description TEXT NOT NULL DEFAULT '',
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  created_by TEXT NOT NULL DEFAULT '',
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_by TEXT NOT NULL DEFAULT '',
  deleted_at TIMESTAMPTZ,
  deleted_by TEXT,
  PRIMARY KEY (tenant_id, id),
  CONSTRAINT test_suites_project_fk
    FOREIGN KEY (tenant_id, project_id) REFERENCES projects (tenant_id, id),
  CONSTRAINT test_suites_parent_fk
    FOREIGN KEY (tenant_id, parent_id) REFERENCES test_suites (tenant_id, id),
  CONSTRAINT test_suites_tenant_code_key UNIQUE (tenant_id, code)
);

CREATE TABLE IF NOT EXISTS test_cases (
  tenant_id UUID NOT NULL,
  id UUID NOT NULL DEFAULT gen_random_uuid(),
  project_id UUID NOT NULL,
  suite_id UUID NOT NULL,
  code TEXT NOT NULL,
  title TEXT NOT NULL,
  description TEXT NOT NULL DEFAULT '',
  preconditions TEXT NOT NULL DEFAULT '',
  steps JSONB NOT NULL DEFAULT '[]'::jsonb,
  expected_result TEXT NOT NULL DEFAULT '',
  priority TEXT NOT NULL DEFAULT 'medium',
  status TEXT NOT NULL DEFAULT 'active',
  tags TEXT[] NOT NULL DEFAULT '{}',
  automation_key TEXT,
  current_revision INT NOT NULL DEFAULT 1,
  search_tsv TSVECTOR GENERATED ALWAYS AS (
    to_tsvector(
      'simple',
      coalesce(code, '') || ' ' ||
      coalesce(title, '') || ' ' ||
      coalesce(description, '') || ' ' ||
      coalesce(automation_key, '')
    )
  ) STORED,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  created_by TEXT NOT NULL DEFAULT '',
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_by TEXT NOT NULL DEFAULT '',
  deleted_at TIMESTAMPTZ,
  deleted_by TEXT,
  PRIMARY KEY (tenant_id, id),
  CONSTRAINT test_cases_project_fk
    FOREIGN KEY (tenant_id, project_id) REFERENCES projects (tenant_id, id),
  CONSTRAINT test_cases_suite_fk
    FOREIGN KEY (tenant_id, suite_id) REFERENCES test_suites (tenant_id, id),
  CONSTRAINT test_cases_tenant_code_key UNIQUE (tenant_id, code),
  CONSTRAINT test_cases_priority_check
    CHECK (priority IN ('low', 'medium', 'high', 'critical')),
  CONSTRAINT test_cases_status_check
    CHECK (status IN ('active', 'deprecated', 'draft'))
);

CREATE UNIQUE INDEX IF NOT EXISTS test_cases_automation_key_active_uidx
  ON test_cases (tenant_id, project_id, automation_key)
  WHERE automation_key IS NOT NULL AND deleted_at IS NULL;

CREATE INDEX IF NOT EXISTS test_cases_search_tsv_idx
  ON test_cases USING gin (search_tsv);

CREATE INDEX IF NOT EXISTS test_cases_title_trgm_idx
  ON test_cases USING gin (title gin_trgm_ops);

CREATE INDEX IF NOT EXISTS test_cases_code_trgm_idx
  ON test_cases USING gin (code gin_trgm_ops);

CREATE INDEX IF NOT EXISTS test_cases_automation_key_trgm_idx
  ON test_cases USING gin (automation_key gin_trgm_ops);

CREATE TABLE IF NOT EXISTS test_case_revisions (
  tenant_id UUID NOT NULL,
  id UUID NOT NULL DEFAULT gen_random_uuid(),
  test_case_id UUID NOT NULL,
  revision INT NOT NULL,
  snapshot JSONB NOT NULL,
  changed_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  changed_by TEXT NOT NULL DEFAULT '',
  change_reason TEXT NOT NULL DEFAULT '',
  PRIMARY KEY (tenant_id, id),
  CONSTRAINT test_case_revisions_case_fk
    FOREIGN KEY (tenant_id, test_case_id) REFERENCES test_cases (tenant_id, id),
  CONSTRAINT test_case_revisions_uniq UNIQUE (tenant_id, test_case_id, revision)
);

CREATE TABLE IF NOT EXISTS issue_links (
  tenant_id UUID NOT NULL,
  id UUID NOT NULL DEFAULT gen_random_uuid(),
  test_case_id UUID NOT NULL,
  provider TEXT NOT NULL,
  external_key TEXT NOT NULL,
  external_url TEXT,
  title_cache TEXT,
  status_cache TEXT,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  created_by TEXT NOT NULL DEFAULT '',
  deleted_at TIMESTAMPTZ,
  deleted_by TEXT,
  PRIMARY KEY (tenant_id, id),
  CONSTRAINT issue_links_case_fk
    FOREIGN KEY (tenant_id, test_case_id) REFERENCES test_cases (tenant_id, id),
  CONSTRAINT issue_links_provider_check
    CHECK (provider IN ('jira', 'github', 'bitbucket', 'asana', 'linear', 'custom'))
);

CREATE UNIQUE INDEX IF NOT EXISTS issue_links_active_uidx
  ON issue_links (tenant_id, test_case_id, provider, external_key)
  WHERE deleted_at IS NULL;

CREATE TABLE IF NOT EXISTS test_runs (
  tenant_id UUID NOT NULL,
  id UUID NOT NULL DEFAULT gen_random_uuid(),
  project_id UUID NOT NULL,
  suite_id UUID NOT NULL,
  name TEXT NOT NULL,
  source TEXT NOT NULL,
  status TEXT NOT NULL DEFAULT 'open',
  environment JSONB NOT NULL DEFAULT '{}'::jsonb,
  git_sha TEXT,
  git_branch TEXT,
  ci_url TEXT,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  created_by TEXT NOT NULL DEFAULT '',
  completed_at TIMESTAMPTZ,
  deleted_at TIMESTAMPTZ,
  deleted_by TEXT,
  PRIMARY KEY (tenant_id, id),
  CONSTRAINT test_runs_project_fk
    FOREIGN KEY (tenant_id, project_id) REFERENCES projects (tenant_id, id),
  CONSTRAINT test_runs_suite_fk
    FOREIGN KEY (tenant_id, suite_id) REFERENCES test_suites (tenant_id, id),
  CONSTRAINT test_runs_source_check
    CHECK (source IN ('manual', 'ci', 'mixed')),
  CONSTRAINT test_runs_status_check
    CHECK (status IN ('open', 'completed', 'cancelled'))
);

CREATE TABLE IF NOT EXISTS test_run_expected_cases (
  tenant_id UUID NOT NULL,
  run_id UUID NOT NULL,
  test_case_id UUID NOT NULL,
  test_case_code TEXT NOT NULL,
  test_case_revision INT NOT NULL,
  automation_key TEXT,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  PRIMARY KEY (tenant_id, run_id, test_case_id),
  CONSTRAINT test_run_expected_cases_run_fk
    FOREIGN KEY (tenant_id, run_id) REFERENCES test_runs (tenant_id, id),
  CONSTRAINT test_run_expected_cases_case_fk
    FOREIGN KEY (tenant_id, test_case_id) REFERENCES test_cases (tenant_id, id)
);

CREATE TABLE IF NOT EXISTS ci_ingests (
  tenant_id UUID NOT NULL,
  id UUID NOT NULL DEFAULT gen_random_uuid(),
  run_id UUID NOT NULL,
  format TEXT NOT NULL,
  payload_sha256 TEXT NOT NULL,
  matched_count INT NOT NULL DEFAULT 0,
  unmapped_count INT NOT NULL DEFAULT 0,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  created_by TEXT NOT NULL DEFAULT '',
  PRIMARY KEY (tenant_id, id),
  CONSTRAINT ci_ingests_run_fk
    FOREIGN KEY (tenant_id, run_id) REFERENCES test_runs (tenant_id, id),
  CONSTRAINT ci_ingests_format_check
    CHECK (format IN ('junit', 'robot'))
);

CREATE TABLE IF NOT EXISTS test_results (
  tenant_id UUID NOT NULL,
  id UUID NOT NULL DEFAULT gen_random_uuid(),
  run_id UUID NOT NULL,
  test_case_id UUID NOT NULL,
  ingest_id UUID,
  status TEXT NOT NULL,
  duration_ms BIGINT,
  message TEXT,
  stack_trace TEXT,
  metadata JSONB NOT NULL DEFAULT '{}'::jsonb,
  actor TEXT NOT NULL,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  PRIMARY KEY (tenant_id, id),
  CONSTRAINT test_results_run_fk
    FOREIGN KEY (tenant_id, run_id) REFERENCES test_runs (tenant_id, id),
  CONSTRAINT test_results_case_fk
    FOREIGN KEY (tenant_id, test_case_id) REFERENCES test_cases (tenant_id, id),
  CONSTRAINT test_results_ingest_fk
    FOREIGN KEY (tenant_id, ingest_id) REFERENCES ci_ingests (tenant_id, id),
  CONSTRAINT test_results_status_check
    CHECK (status IN ('passed', 'failed', 'blocked', 'skipped', 'retest'))
);

CREATE TABLE IF NOT EXISTS unmapped_results (
  tenant_id UUID NOT NULL,
  id UUID NOT NULL DEFAULT gen_random_uuid(),
  run_id UUID NOT NULL,
  ingest_id UUID NOT NULL,
  raw_identifier TEXT NOT NULL,
  raw_name TEXT NOT NULL DEFAULT '',
  status TEXT NOT NULL,
  duration_ms BIGINT,
  message TEXT,
  resolved_test_case_id UUID,
  resolved_at TIMESTAMPTZ,
  resolved_by TEXT,
  deleted_at TIMESTAMPTZ,
  deleted_by TEXT,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  PRIMARY KEY (tenant_id, id),
  CONSTRAINT unmapped_results_run_fk
    FOREIGN KEY (tenant_id, run_id) REFERENCES test_runs (tenant_id, id),
  CONSTRAINT unmapped_results_ingest_fk
    FOREIGN KEY (tenant_id, ingest_id) REFERENCES ci_ingests (tenant_id, id),
  CONSTRAINT unmapped_results_case_fk
    FOREIGN KEY (tenant_id, resolved_test_case_id) REFERENCES test_cases (tenant_id, id),
  CONSTRAINT unmapped_results_status_check
    CHECK (status IN ('passed', 'failed', 'blocked', 'skipped', 'retest'))
);

-- ---------------------------------------------------------------------------
-- Ownership (migrator owns schema objects)
-- ---------------------------------------------------------------------------

ALTER TABLE api_tokens OWNER TO verdict_migrator;
ALTER TABLE projects OWNER TO verdict_migrator;
ALTER TABLE test_suites OWNER TO verdict_migrator;
ALTER TABLE test_cases OWNER TO verdict_migrator;
ALTER TABLE test_case_revisions OWNER TO verdict_migrator;
ALTER TABLE issue_links OWNER TO verdict_migrator;
ALTER TABLE test_runs OWNER TO verdict_migrator;
ALTER TABLE test_run_expected_cases OWNER TO verdict_migrator;
ALTER TABLE ci_ingests OWNER TO verdict_migrator;
ALTER TABLE test_results OWNER TO verdict_migrator;
ALTER TABLE unmapped_results OWNER TO verdict_migrator;
ALTER TABLE audit_log OWNER TO verdict_migrator;
ALTER TABLE tenants OWNER TO verdict_migrator;

-- ---------------------------------------------------------------------------
-- RLS + FORCE RLS on every tenant-owned table
-- ---------------------------------------------------------------------------

ALTER TABLE api_tokens ENABLE ROW LEVEL SECURITY;
ALTER TABLE api_tokens FORCE ROW LEVEL SECURITY;
ALTER TABLE projects ENABLE ROW LEVEL SECURITY;
ALTER TABLE projects FORCE ROW LEVEL SECURITY;
ALTER TABLE test_suites ENABLE ROW LEVEL SECURITY;
ALTER TABLE test_suites FORCE ROW LEVEL SECURITY;
ALTER TABLE test_cases ENABLE ROW LEVEL SECURITY;
ALTER TABLE test_cases FORCE ROW LEVEL SECURITY;
ALTER TABLE test_case_revisions ENABLE ROW LEVEL SECURITY;
ALTER TABLE test_case_revisions FORCE ROW LEVEL SECURITY;
ALTER TABLE issue_links ENABLE ROW LEVEL SECURITY;
ALTER TABLE issue_links FORCE ROW LEVEL SECURITY;
ALTER TABLE test_runs ENABLE ROW LEVEL SECURITY;
ALTER TABLE test_runs FORCE ROW LEVEL SECURITY;
ALTER TABLE test_run_expected_cases ENABLE ROW LEVEL SECURITY;
ALTER TABLE test_run_expected_cases FORCE ROW LEVEL SECURITY;
ALTER TABLE ci_ingests ENABLE ROW LEVEL SECURITY;
ALTER TABLE ci_ingests FORCE ROW LEVEL SECURITY;
ALTER TABLE test_results ENABLE ROW LEVEL SECURITY;
ALTER TABLE test_results FORCE ROW LEVEL SECURITY;
ALTER TABLE unmapped_results ENABLE ROW LEVEL SECURITY;
ALTER TABLE unmapped_results FORCE ROW LEVEL SECURITY;
ALTER TABLE audit_log ENABLE ROW LEVEL SECURITY;
ALTER TABLE audit_log FORCE ROW LEVEL SECURITY;

DROP POLICY IF EXISTS api_tokens_isolation ON api_tokens;
CREATE POLICY api_tokens_isolation ON api_tokens
  FOR ALL TO verdict_app
  USING (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid)
  WITH CHECK (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid);

DROP POLICY IF EXISTS projects_isolation ON projects;
CREATE POLICY projects_isolation ON projects
  FOR ALL TO verdict_app
  USING (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid)
  WITH CHECK (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid);

DROP POLICY IF EXISTS test_suites_isolation ON test_suites;
CREATE POLICY test_suites_isolation ON test_suites
  FOR ALL TO verdict_app
  USING (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid)
  WITH CHECK (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid);

DROP POLICY IF EXISTS test_cases_isolation ON test_cases;
CREATE POLICY test_cases_isolation ON test_cases
  FOR ALL TO verdict_app
  USING (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid)
  WITH CHECK (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid);

DROP POLICY IF EXISTS test_case_revisions_isolation ON test_case_revisions;
CREATE POLICY test_case_revisions_isolation ON test_case_revisions
  FOR ALL TO verdict_app
  USING (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid)
  WITH CHECK (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid);

DROP POLICY IF EXISTS issue_links_isolation ON issue_links;
CREATE POLICY issue_links_isolation ON issue_links
  FOR ALL TO verdict_app
  USING (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid)
  WITH CHECK (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid);

DROP POLICY IF EXISTS test_runs_isolation ON test_runs;
CREATE POLICY test_runs_isolation ON test_runs
  FOR ALL TO verdict_app
  USING (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid)
  WITH CHECK (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid);

DROP POLICY IF EXISTS test_run_expected_cases_isolation ON test_run_expected_cases;
CREATE POLICY test_run_expected_cases_isolation ON test_run_expected_cases
  FOR ALL TO verdict_app
  USING (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid)
  WITH CHECK (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid);

DROP POLICY IF EXISTS ci_ingests_isolation ON ci_ingests;
CREATE POLICY ci_ingests_isolation ON ci_ingests
  FOR ALL TO verdict_app
  USING (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid)
  WITH CHECK (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid);

DROP POLICY IF EXISTS test_results_isolation ON test_results;
CREATE POLICY test_results_isolation ON test_results
  FOR ALL TO verdict_app
  USING (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid)
  WITH CHECK (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid);

DROP POLICY IF EXISTS unmapped_results_isolation ON unmapped_results;
CREATE POLICY unmapped_results_isolation ON unmapped_results
  FOR ALL TO verdict_app
  USING (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid)
  WITH CHECK (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid);

DROP POLICY IF EXISTS audit_log_isolation ON audit_log;
CREATE POLICY audit_log_isolation ON audit_log
  FOR ALL TO verdict_app
  USING (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid)
  WITH CHECK (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid);

-- ---------------------------------------------------------------------------
-- Privileges: verdict_app has zero DELETE / TRUNCATE everywhere
-- ---------------------------------------------------------------------------

REVOKE ALL ON TABLE api_tokens FROM PUBLIC, verdict_app;
REVOKE ALL ON TABLE projects FROM PUBLIC, verdict_app;
REVOKE ALL ON TABLE test_suites FROM PUBLIC, verdict_app;
REVOKE ALL ON TABLE test_cases FROM PUBLIC, verdict_app;
REVOKE ALL ON TABLE test_case_revisions FROM PUBLIC, verdict_app;
REVOKE ALL ON TABLE issue_links FROM PUBLIC, verdict_app;
REVOKE ALL ON TABLE test_runs FROM PUBLIC, verdict_app;
REVOKE ALL ON TABLE test_run_expected_cases FROM PUBLIC, verdict_app;
REVOKE ALL ON TABLE ci_ingests FROM PUBLIC, verdict_app;
REVOKE ALL ON TABLE test_results FROM PUBLIC, verdict_app;
REVOKE ALL ON TABLE unmapped_results FROM PUBLIC, verdict_app;
REVOKE ALL ON TABLE audit_log FROM PUBLIC, verdict_app;
REVOKE ALL ON TABLE tenants FROM PUBLIC, verdict_app;

-- Mutable domain + tenants: SELECT, INSERT, UPDATE (no DELETE).
GRANT SELECT, INSERT, UPDATE ON TABLE tenants TO verdict_app;
GRANT SELECT, INSERT, UPDATE ON TABLE api_tokens TO verdict_app;
GRANT SELECT, INSERT, UPDATE ON TABLE projects TO verdict_app;
GRANT SELECT, INSERT, UPDATE ON TABLE test_suites TO verdict_app;
GRANT SELECT, INSERT, UPDATE ON TABLE test_cases TO verdict_app;
GRANT SELECT, INSERT, UPDATE ON TABLE issue_links TO verdict_app;
GRANT SELECT, INSERT, UPDATE ON TABLE test_runs TO verdict_app;
GRANT SELECT, INSERT, UPDATE ON TABLE unmapped_results TO verdict_app;

-- Append-only: SELECT, INSERT only (no UPDATE, no DELETE).
GRANT SELECT, INSERT ON TABLE audit_log TO verdict_app;
GRANT SELECT, INSERT ON TABLE test_case_revisions TO verdict_app;
GRANT SELECT, INSERT ON TABLE test_run_expected_cases TO verdict_app;
GRANT SELECT, INSERT ON TABLE ci_ingests TO verdict_app;
GRANT SELECT, INSERT ON TABLE test_results TO verdict_app;

REVOKE DELETE ON TABLE tenants FROM verdict_app;
REVOKE DELETE ON TABLE api_tokens FROM verdict_app;
REVOKE DELETE ON TABLE projects FROM verdict_app;
REVOKE DELETE ON TABLE test_suites FROM verdict_app;
REVOKE DELETE ON TABLE test_cases FROM verdict_app;
REVOKE DELETE ON TABLE issue_links FROM verdict_app;
REVOKE DELETE ON TABLE test_runs FROM verdict_app;
REVOKE DELETE ON TABLE unmapped_results FROM verdict_app;
REVOKE UPDATE, DELETE ON TABLE audit_log FROM verdict_app;
REVOKE UPDATE, DELETE ON TABLE test_case_revisions FROM verdict_app;
REVOKE UPDATE, DELETE ON TABLE test_run_expected_cases FROM verdict_app;
REVOKE UPDATE, DELETE ON TABLE ci_ingests FROM verdict_app;
REVOKE UPDATE, DELETE ON TABLE test_results FROM verdict_app;

-- Migrator may mutate schema/data for forward migrations; never TRUNCATE.
GRANT SELECT, INSERT, UPDATE, DELETE ON TABLE api_tokens TO verdict_migrator;
GRANT SELECT, INSERT, UPDATE, DELETE ON TABLE projects TO verdict_migrator;
GRANT SELECT, INSERT, UPDATE, DELETE ON TABLE test_suites TO verdict_migrator;
GRANT SELECT, INSERT, UPDATE, DELETE ON TABLE test_cases TO verdict_migrator;
GRANT SELECT, INSERT, UPDATE, DELETE ON TABLE test_case_revisions TO verdict_migrator;
GRANT SELECT, INSERT, UPDATE, DELETE ON TABLE issue_links TO verdict_migrator;
GRANT SELECT, INSERT, UPDATE, DELETE ON TABLE test_runs TO verdict_migrator;
GRANT SELECT, INSERT, UPDATE, DELETE ON TABLE test_run_expected_cases TO verdict_migrator;
GRANT SELECT, INSERT, UPDATE, DELETE ON TABLE ci_ingests TO verdict_migrator;
GRANT SELECT, INSERT, UPDATE, DELETE ON TABLE test_results TO verdict_migrator;
GRANT SELECT, INSERT, UPDATE, DELETE ON TABLE unmapped_results TO verdict_migrator;
GRANT SELECT, INSERT, UPDATE, DELETE ON TABLE audit_log TO verdict_migrator;
GRANT SELECT, INSERT, UPDATE, DELETE ON TABLE tenants TO verdict_migrator;

REVOKE TRUNCATE ON TABLE api_tokens FROM verdict_migrator;
REVOKE TRUNCATE ON TABLE projects FROM verdict_migrator;
REVOKE TRUNCATE ON TABLE test_suites FROM verdict_migrator;
REVOKE TRUNCATE ON TABLE test_cases FROM verdict_migrator;
REVOKE TRUNCATE ON TABLE test_case_revisions FROM verdict_migrator;
REVOKE TRUNCATE ON TABLE issue_links FROM verdict_migrator;
REVOKE TRUNCATE ON TABLE test_runs FROM verdict_migrator;
REVOKE TRUNCATE ON TABLE test_run_expected_cases FROM verdict_migrator;
REVOKE TRUNCATE ON TABLE ci_ingests FROM verdict_migrator;
REVOKE TRUNCATE ON TABLE test_results FROM verdict_migrator;
REVOKE TRUNCATE ON TABLE unmapped_results FROM verdict_migrator;
REVOKE TRUNCATE ON TABLE audit_log FROM verdict_migrator;
REVOKE TRUNCATE ON TABLE tenants FROM verdict_migrator;
