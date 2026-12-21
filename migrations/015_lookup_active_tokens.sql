-- Equalize revoked/expired/unknown token lookup timing: the SECURITY DEFINER
-- helper returns no row for revoked or expired tokens so middleware takes the
-- same miss path as an unknown hash (401, no tenant existence hint).
-- Forward-only: do not edit 001..014.
-- Replace as verdict_auth (function owner); migrator is NOINHERIT member.
-- PostgreSQL 16 requires CREATE on schema public for CREATE OR REPLACE even when
-- replacing an owned function; EnsureHelperRoles keeps helper CREATE until this
-- migration is recorded, then revokes it.

SET LOCAL ROLE verdict_auth;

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
    AND t.revoked_at IS NULL
    AND (t.expires_at IS NULL OR t.expires_at > now())
    AND tn.status = 'active'
    AND tn.deleted_at IS NULL
  LIMIT 1;
$$;

-- REVOKE/GRANT while still the owner (verdict_auth). After RESET ROLE, migrator
-- only WARNINGs on privilege changes for helper-owned functions.
REVOKE ALL ON FUNCTION lookup_api_token_by_hash(TEXT) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION lookup_api_token_by_hash(TEXT) TO verdict_app;

RESET ROLE;
