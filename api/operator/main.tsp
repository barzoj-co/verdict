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
namespace Verdict.Operator;

@route("/admin/v1/healthz")
@get
@operationId("getAdminHealthz")
@summary("Operator liveness probe")
@doc("Returns 200 when the process is running. Operator surface; absent from the public OpenAPI document.")
op getAdminHealthz(): {
  @statusCode statusCode: 200;
  @body body: HealthStatus;
};
