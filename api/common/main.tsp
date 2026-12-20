import "@typespec/http";
import "@typespec/openapi";

using TypeSpec.Http;
using TypeSpec.OpenAPI;

namespace Verdict.Common;

@doc("UUID string (RFC 4122).")
@format("uuid")
scalar uuid extends string;

@doc("RFC 7807-inspired problem details returned for 4xx/5xx responses.")
@error
model ProblemDetails {
  @doc("URI reference identifying the problem type.")
  type: string;

  @doc("Short, human-readable summary of the problem type.")
  title: string;

  @doc("HTTP status code for this occurrence.")
  status: int32;

  @doc("Human-readable explanation specific to this occurrence.")
  detail?: string;

  @doc("URI reference identifying this specific occurrence.")
  instance?: string;
}

@doc("Standard health payload for liveness and readiness probes.")
model HealthStatus {
  @doc("Probe result status.")
  status: "ok" | "ready" | "not_ready";
}

@doc("Cursor pagination request parameters shared by list endpoints.")
model CursorPageParams {
  @query
  @doc("Opaque cursor from a previous page's next_cursor.")
  cursor?: string;

  @query
  @doc("Maximum items to return (server-enforced upper bound).")
  @maxValue(100)
  limit?: int32;
}

@doc("Cursor pagination envelope for list responses.")
model CursorPage<T> {
  @doc("Page of items.")
  items: T[];

  @doc("Cursor for the next page; omitted when no further pages exist.")
  next_cursor?: string;
}

@doc("Actor classification recorded on tokens and audit entries.")
union ActorType {
  human: "human",
  agent: "agent",
  ci: "ci",
  operator: "operator",
}

@doc("Bearer token scopes. Non-empty subset required on create.")
union TokenScope {
  ciIngest: "ci:ingest",
  agentRo: "agent:ro",
  agentRw: "agent:rw",
  admin: "admin",
}

@doc("Tenant registry row (operator-managed).")
model Tenant {
  @doc("Tenant identifier.")
  id: uuid;

  @doc("URL-safe unique slug (active tenants only).")
  slug: string;

  @doc("Display name.")
  name: string;

  @doc("Lifecycle status.")
  status: "active" | "suspended" | "deleted";

  @doc("Creation timestamp (RFC 3339).")
  created_at: utcDateTime;

  @doc("Soft-delete timestamp when present.")
  deleted_at?: utcDateTime;
}

@doc("API token metadata. Secret and token_hash are never included.")
model ApiToken {
  @doc("Token identifier.")
  id: uuid;

  @doc("Human-readable token name.")
  name: string;

  @doc("Actor classification for this token.")
  actor_type: ActorType;

  @doc("Granted scopes.")
  scopes: TokenScope[];

  @doc("Optional project restriction; omitted or null means unrestricted.")
  project_ids?: uuid[];

  @doc("Creation timestamp (RFC 3339).")
  created_at: utcDateTime;

  @doc("Optional expiry timestamp.")
  expires_at?: utcDateTime;

  @doc("Revocation timestamp when revoked.")
  revoked_at?: utcDateTime;

  @doc("Last successful authenticated use.")
  last_used_at?: utcDateTime;
}

@doc("Append-only audit log entry.")
model AuditEntry {
  @doc("Audit entry identifier.")
  id: uuid;

  @doc("Actor label (token name, operator, or system).")
  actor: string;

  @doc("Actor classification.")
  actor_type: ActorType;

  @doc("Action performed (e.g. tenant.create, token.create, token.revoke).")
  action: string;

  @doc("Entity type affected.")
  entity_type: string;

  @doc("Entity identifier.")
  entity_id: string;

  @doc("Optional structured details.")
  details?: Record<unknown>;

  @doc("When the action was recorded.")
  created_at: utcDateTime;
}
