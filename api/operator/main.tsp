import "@typespec/http";
import "@typespec/rest";
import "@typespec/openapi";
import "../common/main.tsp";

using TypeSpec.Http;
using TypeSpec.Rest;
using TypeSpec.OpenAPI;
using Verdict.Common;

@service(#{
  title: "Verdict Operator API",
})
@doc("Operator HTTP API for Verdict (platform provisioning). Not part of the public contract.")
@info(#{
  version: "0.1.0",
})
@server("http://localhost:8080", "Local development")
@useAuth(BearerAuth)
namespace Verdict.Operator;

@route("/admin/v1/healthz")
@get
@operationId("getAdminHealthz")
@summary("Operator liveness probe")
@doc("Returns 200 when the process is running. Operator surface; absent from the public OpenAPI document. No authentication.")
@useAuth(NoAuth)
op getAdminHealthz(): {
  @statusCode statusCode: 200;
  @body body: HealthStatus;
};

@doc("Request body for creating a tenant.")
model CreateTenantRequest {
  @doc("URL-safe unique slug.")
  @minLength(1)
  @maxLength(64)
  @pattern("^[a-z0-9]([a-z0-9-]{0,62}[a-z0-9])?$")
  slug: string;

  @doc("Display name.")
  @minLength(1)
  @maxLength(256)
  name: string;
}

@doc("Tenant create response including the initial admin token secret (shown once).")
model CreateTenantResponse {
  @doc("Created tenant.")
  tenant: Tenant;

  @doc("Initial admin API token metadata.")
  token: ApiToken;

  @doc("Bearer secret with vrd_ prefix. Shown exactly once; never retrievable again.")
  secret: string;
}

@route("/admin/v1/tenants")
@post
@operationId("createTenant")
@summary("Create tenant")
@doc("Provision a tenant and return an initial admin API token shown exactly once.")
op createTenant(@body body: CreateTenantRequest): {
  @statusCode statusCode: 201;
  @body body: CreateTenantResponse;
} | {
  @statusCode statusCode: 401;
  @body body: ProblemDetails;
} | {
  @statusCode statusCode: 409;
  @body body: ProblemDetails;
} | {
  @statusCode statusCode: 400;
  @body body: ProblemDetails;
};

@route("/admin/v1/tenants")
@get
@operationId("listTenants")
@summary("List tenants")
@doc("List tenants. Soft-deleted tenants are excluded unless include_deleted=true.")
op listTenants(
  @query
  @doc("When true, include soft-deleted tenants.")
  include_deleted?: boolean,
): {
  @statusCode statusCode: 200;
  @body body: {
    items: Tenant[];
  };
} | {
  @statusCode statusCode: 401;
  @body body: ProblemDetails;
};

@route("/admin/v1/tenants/{tenantId}")
@get
@operationId("getTenant")
@summary("Get tenant")
@doc("Fetch a tenant by ID.")
op getTenant(
  @path
  @doc("Tenant identifier.")
  tenantId: uuid,
): {
  @statusCode statusCode: 200;
  @body body: Tenant;
} | {
  @statusCode statusCode: 401;
  @body body: ProblemDetails;
} | {
  @statusCode statusCode: 404;
  @body body: ProblemDetails;
};
