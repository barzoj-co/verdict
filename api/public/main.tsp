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
@doc("Public HTTP API for Verdict (tenant-facing). Operator routes are published in a separate contract.")
@info(#{
  version: "0.1.0",
})
@server("http://localhost:8080", "Local development")
namespace Verdict.Public;

@route("/healthz")
@get
@operationId("getHealthz")
@summary("Liveness probe")
@doc("Returns 200 when the process is running. No authentication. Exposes no tenant data.")
op getHealthz(): {
  @statusCode statusCode: 200;
  @body body: HealthStatus;
};

@route("/readyz")
@get
@operationId("getReadyz")
@summary("Readiness probe")
@doc("Returns 200 when dependencies (PostgreSQL) are reachable; 503 otherwise. No authentication. Exposes no tenant data.")
op getReadyz(): {
  @statusCode statusCode: 200;
  @body body: HealthStatus;
} | {
  @statusCode statusCode: 503;
  @body body: HealthStatus;
};
