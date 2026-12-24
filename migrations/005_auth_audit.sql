-- T-02: Auth helpers, actor_type/project_ids, operator & token SECURITY DEFINER functions.
-- Forward-only. Does not weaken FORCE RLS or grant BYPASSRLS to verdict_app.
-- Roles verdict_auth / verdict_operator are NOLOGIN helpers created by EnsureRoles (admin bootstrap).

DO $$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'verdict_auth') THEN
    RAISE EXCEPTION 'role verdict_auth is required; create via bootstrap (VERDICT_ADMIN_DATABASE_URL / -bootstrap-roles) before migrating';
  END IF;
  IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'verdict_operator') THEN
    RAISE EXCEPTION 'role verdict_operator is required; create via bootstrap (VERDICT_ADMIN_DATABASE_URL / -bootstrap-roles) before migrating';
  END IF;
END $$;

-- ---------------------------------------------------------------------------
-- Evolve api_tokens
-- ---------------------------------------------------------------------------

ALTER TABLE api_tokens ADD COLUMN IF NOT EXISTS actor_type TEXT;
ALTER TABLE api_tokens ADD COLUMN IF NOT EXISTS project_ids UUID[];

-- FORCE RLS hides rows from the table owner; disable for backfill then restore.
ALTER TABLE api_tokens DISABLE ROW LEVEL SECURITY;

UPDATE api_tokens
SET actor_type = 'human'
WHERE actor_type IS NULL OR actor_type = '';

ALTER TABLE api_tokens ENABLE ROW LEVEL SECURITY;
ALTER TABLE api_tokens FORCE ROW LEVEL SECURITY;

ALTER TABLE api_tokens ALTER COLUMN actor_type SET NOT NULL;
ALTER TABLE api_tokens ALTER COLUMN actor_type SET DEFAULT 'human';

DO $$
BEGIN
  IF NOT EXISTS (
    SELECT 1 FROM pg_constraint
    WHERE conname = 'api_tokens_actor_type_check' AND conrelid = 'api_tokens'::regclass
  ) THEN
    ALTER TABLE api_tokens
      ADD CONSTRAINT api_tokens_actor_type_check
      CHECK (actor_type IN ('human', 'agent', 'ci', 'operator'));
  END IF;
END $$;

-- ---------------------------------------------------------------------------
-- Evolve audit_log (re-add actor_type dropped in 004)
-- ---------------------------------------------------------------------------

ALTER TABLE audit_log ADD COLUMN IF NOT EXISTS actor_type TEXT;

ALTER TABLE audit_log DISABLE ROW LEVEL SECURITY;

UPDATE audit_log
SET actor_type = CASE
  WHEN actor LIKE 'operator:%' OR actor = 'operator' THEN 'operator'
  WHEN actor LIKE 'agent:%' THEN 'agent'
  WHEN actor LIKE 'ci:%' THEN 'ci'
  ELSE 'human'
END
WHERE actor_type IS NULL OR actor_type = '';

ALTER TABLE audit_log ENABLE ROW LEVEL SECURITY;
ALTER TABLE audit_log FORCE ROW LEVEL SECURITY;

ALTER TABLE audit_log ALTER COLUMN actor_type SET NOT NULL;
ALTER TABLE audit_log ALTER COLUMN actor_type SET DEFAULT 'human';

DO $$
BEGIN
  IF NOT EXISTS (
    SELECT 1 FROM pg_constraint
    WHERE conname = 'audit_log_actor_type_check' AND conrelid = 'audit_log'::regclass
  ) THEN
    ALTER TABLE audit_log
      ADD CONSTRAINT audit_log_actor_type_check
      CHECK (actor_type IN ('human', 'agent', 'ci', 'operator'));
  END IF;
END $$;

-- ---------------------------------------------------------------------------
-- Auth lookup role: SELECT-only on api_tokens via FORCE RLS policy USING (true)
-- (NOLOGIN; never connect as this role). SECURITY DEFINER functions owned by it.
-- ---------------------------------------------------------------------------

-- Schema USAGE/CREATE for helpers is granted by admin bootstrap (EnsureRoles).
REVOKE ALL ON TABLE api_tokens FROM verdict_auth;
GRANT SELECT ON TABLE api_tokens TO verdict_auth;
REVOKE ALL ON TABLE tenants FROM verdict_auth;
GRANT SELECT ON TABLE tenants TO verdict_auth;

DROP POLICY IF EXISTS api_tokens_auth_select ON api_tokens;
CREATE POLICY api_tokens_auth_select ON api_tokens
  FOR SELECT TO verdict_auth
  USING (true);

DROP POLICY IF EXISTS tenants_auth_select ON tenants;
CREATE POLICY tenants_auth_select ON tenants
  FOR SELECT TO verdict_auth
  USING (true);

CREATE OR REPLACE FUNCTION lookup_api_token_by_hash(p_token_hash TEXT)
RETURNS TABLE (
  tenant_id UUID,
  id UUID,
  name TEXT,
  actor_type TEXT,
  scopes TEXT[],
  project_ids UUID[],
  expires_at TIMESTAMPTZ,
  revoked_at TIMESTAMPTZ
)
LANGUAGE sql
STABLE
SECURITY DEFINER
SET search_path = pg_catalog, public
AS $$
  SELECT
    t.tenant_id,
    t.id,
    t.name,
    t.actor_type,
    t.scopes,
    t.project_ids,
    t.expires_at,
    t.revoked_at
  FROM api_tokens AS t
  INNER JOIN tenants AS tn ON tn.id = t.tenant_id
  WHERE t.token_hash = p_token_hash
    AND tn.status = 'active'
    AND tn.deleted_at IS NULL
  LIMIT 1;
$$;

-- REVOKE/GRANT must run while verdict_migrator still owns the function.
-- After OWNER TO a NOINHERIT helper, migrator only WARNINGs on privilege
-- changes ("no privileges could be revoked/granted") and PUBLIC EXECUTE remains.
REVOKE ALL ON FUNCTION lookup_api_token_by_hash(TEXT) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION lookup_api_token_by_hash(TEXT) TO verdict_app;
ALTER FUNCTION lookup_api_token_by_hash(TEXT) OWNER TO verdict_auth;
-- CREATE on public for helpers stays until every helper schema-public DDL
-- migration finishes (see helperSchemaPublicDDLMigrations), then admin
-- EnsureHelperRoles revokes it (migrator cannot revoke admin grants).

-- last_used_at is updated inside WithTenant once tenant_id is known (no cross-tenant UPDATE helper).

-- ---------------------------------------------------------------------------
-- Operator role: manage tenants + seed initial admin token + audit under FORCE RLS
-- ---------------------------------------------------------------------------

REVOKE ALL ON TABLE tenants FROM verdict_operator;
REVOKE ALL ON TABLE api_tokens FROM verdict_operator;
REVOKE ALL ON TABLE audit_log FROM verdict_operator;
GRANT SELECT, INSERT, UPDATE ON TABLE tenants TO verdict_operator;
GRANT SELECT, INSERT ON TABLE api_tokens TO verdict_operator;
GRANT SELECT, INSERT ON TABLE audit_log TO verdict_operator;

DROP POLICY IF EXISTS tenants_operator_all ON tenants;
CREATE POLICY tenants_operator_all ON tenants
  FOR ALL TO verdict_operator
  USING (true)
  WITH CHECK (true);

DROP POLICY IF EXISTS api_tokens_operator_insert ON api_tokens;
CREATE POLICY api_tokens_operator_insert ON api_tokens
  FOR INSERT TO verdict_operator
  WITH CHECK (true);

DROP POLICY IF EXISTS api_tokens_operator_select ON api_tokens;
CREATE POLICY api_tokens_operator_select ON api_tokens
  FOR SELECT TO verdict_operator
  USING (true);

DROP POLICY IF EXISTS audit_log_operator_insert ON audit_log;
CREATE POLICY audit_log_operator_insert ON audit_log
  FOR INSERT TO verdict_operator
  WITH CHECK (true);

DROP POLICY IF EXISTS audit_log_operator_select ON audit_log;
CREATE POLICY audit_log_operator_select ON audit_log
  FOR SELECT TO verdict_operator
  USING (true);

CREATE OR REPLACE FUNCTION operator_create_tenant(
  p_slug TEXT,
  p_name TEXT,
  p_token_hash TEXT,
  p_token_name TEXT
)
RETURNS TABLE (
  tenant_id UUID,
  tenant_slug TEXT,
  tenant_name TEXT,
  tenant_status TEXT,
  tenant_created_at TIMESTAMPTZ,
  tenant_deleted_at TIMESTAMPTZ,
  token_id UUID,
  token_name TEXT,
  token_actor_type TEXT,
  token_scopes TEXT[],
  token_project_ids UUID[],
  token_created_at TIMESTAMPTZ,
  token_expires_at TIMESTAMPTZ,
  token_revoked_at TIMESTAMPTZ,
  token_last_used_at TIMESTAMPTZ
)
LANGUAGE plpgsql
SECURITY DEFINER
SET search_path = pg_catalog, public
AS $$
DECLARE
  v_existing tenants%ROWTYPE;
  v_has_tokens BOOLEAN;
  v_tenant_id UUID := gen_random_uuid();
  v_token_id UUID := gen_random_uuid();
  v_now TIMESTAMPTZ := now();
  v_created BOOLEAN := true;
BEGIN
  SELECT * INTO v_existing
  FROM tenants
  WHERE slug = p_slug AND deleted_at IS NULL;

  IF FOUND THEN
    SELECT EXISTS(SELECT 1 FROM api_tokens AS tok WHERE tok.tenant_id = v_existing.id) INTO v_has_tokens;
    IF v_has_tokens THEN
      RAISE EXCEPTION 'tenant slug already exists' USING ERRCODE = '23505';
    END IF;
    -- Single-mode bootstrap (and recovery) may seed a tenant with no tokens.
    v_tenant_id := v_existing.id;
    v_now := v_existing.created_at;
    v_created := false;
  ELSE
    INSERT INTO tenants (id, slug, name, status, created_at)
    VALUES (v_tenant_id, p_slug, p_name, 'active', v_now);

    INSERT INTO audit_log (
      tenant_id, actor, actor_type, action, entity_type, entity_id, details, created_at
    ) VALUES (
      v_tenant_id, 'operator', 'operator', 'tenant.create', 'tenant', v_tenant_id::text,
      jsonb_build_object('slug', p_slug, 'name', p_name), v_now
    );
  END IF;

  INSERT INTO api_tokens (
    tenant_id, id, name, prefix, token_hash, scopes, actor_type,
    created_at, created_by, project_ids
  ) VALUES (
    v_tenant_id, v_token_id, p_token_name, 'vrd_', p_token_hash, ARRAY['admin']::TEXT[], 'operator',
    now(), 'operator', NULL
  );

  INSERT INTO audit_log (
    tenant_id, actor, actor_type, action, entity_type, entity_id, details, created_at
  ) VALUES (
    v_tenant_id, 'operator', 'operator', 'token.create', 'api_token', v_token_id::text,
    jsonb_build_object('name', p_token_name, 'scopes', ARRAY['admin'], 'initial', true), now()
  );

  RETURN QUERY
  SELECT
    v_tenant_id,
    CASE WHEN v_created THEN p_slug ELSE v_existing.slug END,
    CASE WHEN v_created THEN p_name ELSE v_existing.name END,
    CASE WHEN v_created THEN 'active'::TEXT ELSE v_existing.status END,
    v_now,
    CASE WHEN v_created THEN NULL::TIMESTAMPTZ ELSE v_existing.deleted_at END,
    v_token_id,
    p_token_name,
    'operator'::TEXT,
    ARRAY['admin']::TEXT[],
    NULL::UUID[],
    now(),
    NULL::TIMESTAMPTZ,
    NULL::TIMESTAMPTZ,
    NULL::TIMESTAMPTZ;
END;
$$;

REVOKE ALL ON FUNCTION operator_create_tenant(TEXT, TEXT, TEXT, TEXT) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION operator_create_tenant(TEXT, TEXT, TEXT, TEXT) TO verdict_app;
ALTER FUNCTION operator_create_tenant(TEXT, TEXT, TEXT, TEXT) OWNER TO verdict_operator;

CREATE OR REPLACE FUNCTION operator_list_tenants(p_include_deleted BOOLEAN DEFAULT false)
RETURNS TABLE (
  id UUID,
  slug TEXT,
  name TEXT,
  status TEXT,
  created_at TIMESTAMPTZ,
  deleted_at TIMESTAMPTZ
)
LANGUAGE sql
STABLE
SECURITY DEFINER
SET search_path = pg_catalog, public
AS $$
  SELECT t.id, t.slug, t.name, t.status, t.created_at, t.deleted_at
  FROM tenants AS t
  WHERE p_include_deleted OR t.deleted_at IS NULL
  ORDER BY t.created_at ASC, t.id ASC;
$$;

REVOKE ALL ON FUNCTION operator_list_tenants(BOOLEAN) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION operator_list_tenants(BOOLEAN) TO verdict_app;
ALTER FUNCTION operator_list_tenants(BOOLEAN) OWNER TO verdict_operator;

CREATE OR REPLACE FUNCTION operator_get_tenant(p_tenant_id UUID)
RETURNS TABLE (
  id UUID,
  slug TEXT,
  name TEXT,
  status TEXT,
  created_at TIMESTAMPTZ,
  deleted_at TIMESTAMPTZ
)
LANGUAGE sql
STABLE
SECURITY DEFINER
SET search_path = pg_catalog, public
AS $$
  SELECT t.id, t.slug, t.name, t.status, t.created_at, t.deleted_at
  FROM tenants AS t
  WHERE t.id = p_tenant_id
  LIMIT 1;
$$;

REVOKE ALL ON FUNCTION operator_get_tenant(UUID) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION operator_get_tenant(UUID) TO verdict_app;
ALTER FUNCTION operator_get_tenant(UUID) OWNER TO verdict_operator;

-- verdict_app must remain non-superuser / no BYPASSRLS with zero cross-tenant table SELECT.
-- Cross-tenant auth/operator access is only via the EXECUTE grants above.
