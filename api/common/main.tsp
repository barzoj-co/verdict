import "@typespec/http";
import "@typespec/openapi";

using TypeSpec.Http;
using TypeSpec.OpenAPI;

namespace Verdict.Common;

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
