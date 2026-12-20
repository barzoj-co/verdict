import "@typespec/http";
import "@typespec/rest";
import "@typespec/openapi";
import "../common/main.tsp";

using TypeSpec.Http;
using TypeSpec.Rest;
using TypeSpec.OpenAPI;
using Verdict.Common;

@service(#{
  title: "Verdict Public API",
})
@doc("Public HTTP API for Verdict (tenant-facing). Operator routes are published in a separate contract. v1 auth is bearer API tokens only (no OIDC).")
@info(#{
  version: "0.1.0",
})
@server("http://localhost:8080", "Local development")
@useAuth(BearerAuth)
namespace Verdict.Public;

@route("/healthz")
@get
@operationId("getHealthz")
@summary("Liveness probe")
@doc("Returns 200 when the process is running. No authentication. Exposes no tenant data.")
@useAuth(NoAuth)
op getHealthz(): {
  @statusCode statusCode: 200;
  @body body: HealthStatus;
};

@route("/readyz")
@get
@operationId("getReadyz")
@summary("Readiness probe")
@doc("Returns 200 when dependencies (PostgreSQL) are reachable; 503 otherwise. No authentication. Exposes no tenant data.")
@useAuth(NoAuth)
op getReadyz(): {
  @statusCode statusCode: 200;
  @body body: HealthStatus;
} | {
  @statusCode statusCode: 503;
  @body body: HealthStatus;
};

@doc("Request body for creating an API token (admin scope).")
model CreateTokenRequest {
  @doc("Human-readable token name.")
  @minLength(1)
  @maxLength(128)
  name: string;

  @doc("Actor classification for callers of this token.")
  actor_type: ActorType;

  @doc("Non-empty subset of allowed scopes.")
  @minItems(1)
  scopes: TokenScope[];

  @doc("Optional project restriction; omit or null for unrestricted.")
  project_ids?: uuid[];

  @doc("Optional expiry timestamp.")
  expires_at?: utcDateTime;
}

@doc("Token create response including the secret (shown once).")
model CreateTokenResponse {
  @doc("Token metadata (never includes secret or hash).")
  token: ApiToken;

  @doc("Bearer secret with vrd_ prefix. Shown exactly once; never retrievable again.")
  secret: string;
}

@route("/v1/tokens")
@post
@operationId("createToken")
@summary("Create API token")
@doc("Create a scoped API token. Requires admin scope. Secret is returned once.")
op createToken(@body body: CreateTokenRequest): {
  @statusCode statusCode: 201;
  @body body: CreateTokenResponse;
} | {
  @statusCode statusCode: 400;
  @body body: ProblemDetails;
} | {
  @statusCode statusCode: 401;
  @body body: ProblemDetails;
} | {
  @statusCode statusCode: 403;
  @body body: ProblemDetails;
};

@route("/v1/tokens")
@get
@operationId("listTokens")
@summary("List API tokens")
@doc("List tokens for the caller's tenant. Never returns secret or token_hash. Requires admin scope.")
op listTokens(
  @query
  @doc("When true, include revoked tokens.")
  include_revoked?: boolean,
): {
  @statusCode statusCode: 200;
  @body body: {
    items: ApiToken[];
  };
} | {
  @statusCode statusCode: 401;
  @body body: ProblemDetails;
} | {
  @statusCode statusCode: 403;
  @body body: ProblemDetails;
};

@route("/v1/tokens/{tokenId}")
@delete
@operationId("revokeToken")
@summary("Revoke API token")
@doc("Soft-revoke a token (sets revoked_at). Never physically deletes. Returns 404 if the token is not in the caller's tenant.")
op revokeToken(
  @path
  @doc("Token identifier.")
  tokenId: uuid,
): {
  @statusCode statusCode: 204;
} | {
  @statusCode statusCode: 401;
  @body body: ProblemDetails;
} | {
  @statusCode statusCode: 403;
  @body body: ProblemDetails;
} | {
  @statusCode statusCode: 404;
  @body body: ProblemDetails;
};

@route("/v1/audit-log")
@get
@operationId("listAuditLog")
@summary("List audit log")
@doc("Read-only paginated audit entries for the caller's tenant. Requires admin scope. No write/delete routes.")
op listAuditLog(
  ...CursorPageParams,

  @query
  @doc("Optional offset for offset-based pagination (alternative to cursor).")
  @minValue(0)
  offset?: int32,

  @query
  @doc("Filter by entity type.")
  entity_type?: string,

  @query
  @doc("Filter by action.")
  action?: string,
): {
  @statusCode statusCode: 200;
  @body body: CursorPage<AuditEntry>;
} | {
  @statusCode statusCode: 401;
  @body body: ProblemDetails;
} | {
  @statusCode statusCode: 403;
  @body body: ProblemDetails;
};
