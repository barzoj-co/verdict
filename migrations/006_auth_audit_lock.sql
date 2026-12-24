-- T-02 follow-up: serialize tenant recovery / initial admin token issuance.
-- Forward-only. Replaces operator_create_tenant so concurrent callers cannot
-- mint multiple initial admin tokens for the same slug.

-- Migrator is NOINHERIT; act as the function owner to replace it.
-- Helper CREATE on schema public must still be granted (EnsureHelperRoles) until
-- every helper schema-public DDL migration is recorded (including later replaces
-- such as 015); afterwards admin bootstrap revokes CREATE.
SET LOCAL ROLE verdict_operator;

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
  WHERE slug = p_slug AND deleted_at IS NULL
  FOR UPDATE;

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
    BEGIN
      INSERT INTO tenants (id, slug, name, status, created_at)
      VALUES (v_tenant_id, p_slug, p_name, 'active', v_now);
    EXCEPTION
      WHEN unique_violation THEN
        -- Concurrent create/recovery: lock the winner and apply the same token check.
        SELECT * INTO v_existing
        FROM tenants
        WHERE slug = p_slug AND deleted_at IS NULL
        FOR UPDATE;
        IF NOT FOUND THEN
          RAISE;
        END IF;
        SELECT EXISTS(SELECT 1 FROM api_tokens AS tok WHERE tok.tenant_id = v_existing.id) INTO v_has_tokens;
        IF v_has_tokens THEN
          RAISE EXCEPTION 'tenant slug already exists' USING ERRCODE = '23505';
        END IF;
        v_tenant_id := v_existing.id;
        v_now := v_existing.created_at;
        v_created := false;
    END;

    IF v_created THEN
      INSERT INTO audit_log (
        tenant_id, actor, actor_type, action, entity_type, entity_id, details, created_at
      ) VALUES (
        v_tenant_id, 'operator', 'operator', 'tenant.create', 'tenant', v_tenant_id::text,
        jsonb_build_object('slug', p_slug, 'name', p_name), v_now
      );
    END IF;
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

-- SET LOCAL ROLE lasts for the rest of this transaction; restore migrator so
-- schema_migrations can be recorded.
RESET ROLE;
