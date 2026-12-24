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

@doc("Actor types accepted when minting a public API token. Excludes operator (operator credentials are not mintable on the public surface).")
union PublicActorType {
  human: "human",
  agent: "agent",
  ci: "ci",
}

@doc("Request body for creating an API token (admin scope).")
model CreateTokenRequest {
  @doc("Human-readable token name.")
  @minLength(1)
  @maxLength(128)
  name: string;

  @doc("Actor classification for callers of this token. Public mint rejects operator; ApiToken and audit responses still use the full ActorType union.")
  actor_type: PublicActorType;

  @doc("Non-empty subset of allowed scopes.")
  @minItems(1)
  scopes: TokenScope[];

  @doc("Optional project restriction; omit or null for unrestricted. Empty array is rejected (400). Project-restricted callers may only mint a non-empty subset of their allowlist (403 otherwise).")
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
@doc("Create a scoped API token. Requires admin scope. Secret is returned once. Rejects actor_type=operator (400), empty project_ids: [] (400), and any mint that widens beyond the caller's project allowlist when the caller is project-restricted (403).")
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
@doc("List tokens for the caller's tenant. Never returns secret or token_hash. Requires a tenant-wide admin (admin scope and project_ids absent/NULL); project-scoped admin tokens receive 403.")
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
@doc("Soft-revoke a token (sets revoked_at). Never physically deletes. Returns 404 if the token is not in the caller's tenant. Requires a tenant-wide admin (admin scope and project_ids absent/NULL); project-scoped admin tokens receive 403.")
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
@doc("Read-only paginated audit entries for the caller's tenant. Requires a tenant-wide admin (admin scope and project_ids absent/NULL); project-scoped admin tokens receive 403. No write/delete routes.")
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
  @statusCode statusCode: 400;
  @body body: ProblemDetails;
} | {
  @statusCode statusCode: 401;
  @body body: ProblemDetails;
} | {
  @statusCode statusCode: 403;
  @body body: ProblemDetails;
};

// ---------------------------------------------------------------------------
// Projects (REQ-CAT-001)
// ---------------------------------------------------------------------------

@doc("Request body for creating a project.")
model CreateProjectRequest {
  @doc("Unique project key within the tenant.")
  key: ProjectKey;

  @doc("Display name.")
  @minLength(1)
  name: string;

  @doc("Optional description.")
  description?: string;
}

@doc("Request body for updating a project.")
model UpdateProjectRequest {
  @doc("Display name.")
  @minLength(1)
  name?: string;

  @doc("Description.")
  description?: string;
}

@route("/v1/projects")
@post
@operationId("createProject")
@summary("Create project")
@doc("Create a project. Requires admin scope with no project_ids restriction (project-scoped tokens return 403). Duplicate key in the same tenant returns 409.")
op createProject(@body body: CreateProjectRequest): {
  @statusCode statusCode: 201;
  @body body: Project;
} | {
  @statusCode statusCode: 400;
  @body body: ProblemDetails;
} | {
  @statusCode statusCode: 401;
  @body body: ProblemDetails;
} | {
  @statusCode statusCode: 403;
  @body body: ProblemDetails;
} | {
  @statusCode statusCode: 409;
  @body body: ProblemDetails;
};

@route("/v1/projects")
@get
@operationId("listProjects")
@summary("List projects")
@doc("List projects visible to the caller. Project-restricted tokens only see allowed projects. Requires agent:ro, agent:rw, or admin.")
op listProjects(
  @query
  @doc("When true (admin only), include soft-deleted projects.")
  include_deleted?: boolean,
): {
  @statusCode statusCode: 200;
  @body body: {
    items: Project[];
  };
} | {
  @statusCode statusCode: 401;
  @body body: ProblemDetails;
} | {
  @statusCode statusCode: 403;
  @body body: ProblemDetails;
};

@route("/v1/projects/{projectKey}")
@get
@operationId("getProject")
@summary("Get project")
@doc("Get a project by key. Project-restricted tokens receive 404 outside their project_ids. Requires agent:ro, agent:rw, or admin.")
op getProject(
  @path
  @doc("Project key.")
  projectKey: ProjectKey,

  @query
  @doc("When true (admin only), include soft-deleted projects.")
  include_deleted?: boolean,
): {
  @statusCode statusCode: 200;
  @body body: Project;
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

@route("/v1/projects/{projectKey}")
@patch
@operationId("updateProject")
@summary("Update project")
@doc("Update project name/description. Requires admin scope.")
op updateProject(
  @path
  @doc("Project key.")
  projectKey: ProjectKey,

  @body body: UpdateProjectRequest,
): {
  @statusCode statusCode: 200;
  @body body: Project;
} | {
  @statusCode statusCode: 400;
  @body body: ProblemDetails;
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

@route("/v1/projects/{projectKey}")
@delete
@operationId("deleteProject")
@summary("Soft-delete project")
@doc("Soft-delete a project (deleted_at/deleted_by). Requires admin scope.")
op deleteProject(
  @path
  @doc("Project key.")
  projectKey: ProjectKey,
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

// ---------------------------------------------------------------------------
// Test suites (REQ-CAT-002)
// ---------------------------------------------------------------------------

@doc("Request body for creating a nestable test suite.")
model CreateSuiteRequest {
  @doc("Display name.")
  @minLength(1)
  name: string;

  @doc("Optional description.")
  description?: string;

  @doc("Optional parent suite UUID or TS-<KEY>-<n> code.")
  parent_ref?: string;
}

@doc("Request body for updating a suite (code is immutable).")
model UpdateSuiteRequest {
  @doc("Display name.")
  @minLength(1)
  name?: string;

  @doc("Description.")
  description?: string;

  @doc("Reparent: suite UUID or TS-<KEY>-<n> code; empty string clears parent to root.")
  parent_ref?: string;
}

@doc("Suite detail optionally including descendant suites and cases.")
model SuiteDetail {
  @doc("The suite.")
  suite: TestSuite;

  @doc("Descendant suites when include_descendants=true.")
  descendants?: TestSuite[];

  @doc("Cases in the suite subtree when include_descendants=true.")
  cases?: TestCase[];
}

@route("/v1/projects/{projectKey}/suites")
@post
@operationId("createSuite")
@summary("Create test suite")
@doc("Create a nestable suite with server-assigned TS-<KEY>-<n> code. Requires agent:rw or admin.")
op createSuite(
  @path
  @doc("Project key.")
  projectKey: ProjectKey,

  @body body: CreateSuiteRequest,
): {
  @statusCode statusCode: 201;
  @body body: TestSuite;
} | {
  @statusCode statusCode: 400;
  @body body: ProblemDetails;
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

@route("/v1/projects/{projectKey}/suites")
@get
@operationId("listSuites")
@summary("List test suites")
@doc("List suites in a project. Supports parent_ref filter and include_descendants. Requires agent:ro, agent:rw, or admin.")
op listSuites(
  @path
  @doc("Project key.")
  projectKey: ProjectKey,

  @query
  @doc("Filter by parent suite UUID or TS-<KEY>-<n> code; omit for all; empty for roots only.")
  parent_ref?: string,

  @query
  @doc("When true with parent_ref, include the full subtree under that parent.")
  include_descendants?: boolean,

  @query
  @doc("When true (admin only), include soft-deleted suites.")
  include_deleted?: boolean,
): {
  @statusCode statusCode: 200;
  @body body: {
    items: TestSuite[];
  };
} | {
  @statusCode statusCode: 400;
  @body body: ProblemDetails;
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

@route("/v1/suites/{suiteRef}")
@get
@operationId("getSuite")
@summary("Get test suite")
@doc("Get a suite by UUID or TS-<KEY>-<n> code. Optionally returns descendant suites and cases.")
op getSuite(
  @path
  @doc("Suite UUID or TS-<KEY>-<n> code.")
  suiteRef: string,

  @query
  @doc("When true, include descendant suites and cases in the subtree.")
  include_descendants?: boolean,

  @query
  @doc("When true (admin only), include soft-deleted suites.")
  include_deleted?: boolean,
): {
  @statusCode statusCode: 200;
  @body body: SuiteDetail;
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

@route("/v1/suites/{suiteRef}")
@patch
@operationId("updateSuite")
@summary("Update test suite")
@doc("Update suite name/description or reparent. Cycle detection returns 400. Code is immutable. Requires agent:rw or admin.")
op updateSuite(
  @path
  @doc("Suite UUID or TS-<KEY>-<n> code.")
  suiteRef: string,

  @body body: UpdateSuiteRequest,
): {
  @statusCode statusCode: 200;
  @body body: TestSuite;
} | {
  @statusCode statusCode: 400;
  @body body: ProblemDetails;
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

@route("/v1/suites/{suiteRef}")
@delete
@operationId("deleteSuite")
@summary("Soft-delete test suite")
@doc("Soft-delete an empty suite. Returns 409 if non-deleted child suites or cases exist. Requires agent:rw or admin.")
op deleteSuite(
  @path
  @doc("Suite UUID or TS-<KEY>-<n> code.")
  suiteRef: string,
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
} | {
  @statusCode statusCode: 409;
  @body body: ProblemDetails;
};

// ---------------------------------------------------------------------------
// Test cases (REQ-CAT-003..009)
// ---------------------------------------------------------------------------

@doc("Request body for creating a test case.")
model CreateTestCaseRequest {
  @doc("Case title (required, non-empty).")
  @minLength(1)
  title: string;

  @doc("Optional suite UUID or TS-<KEY>-<n> code in the same project.")
  suite_ref?: string;

  @doc("Optional description.")
  description?: string;

  @doc("Optional preconditions.")
  preconditions?: string;

  @doc("Ordered steps; order is preserved exactly.")
  steps?: TestStep[];

  @doc("Overall expected result.")
  expected_result?: string;

  @doc("Priority (default medium).")
  priority?: TestCasePriority;

  @doc("Status (default active).")
  status?: TestCaseStatus;

  @doc("Optional automation key (unique per project while set). Soft delete keeps the key reserved; only clearing via PATCH frees it.")
  automation_key?: string;

  @doc("Tags: trimmed, lowercased, empty dropped, deduplicated (first-seen order). Charset [a-z0-9:_./-], max 63 chars each, max 32 tags. Invalid → 400.")
  tags?: string[];
}

@doc("Request body for updating a test case (optimistic concurrency via version / If-Match).")
model UpdateTestCaseRequest {
  @doc("Expected current version; required for optimistic concurrency when If-Match is absent.")
  version?: int32;

  @doc("Case title.")
  @minLength(1)
  title?: string;

  @doc("Suite UUID or TS-<KEY>-<n> code; empty string clears suite membership.")
  suite_ref?: string;

  @doc("Description.")
  description?: string;

  @doc("Preconditions.")
  preconditions?: string;

  @doc("Ordered steps.")
  steps?: TestStep[];

  @doc("Overall expected result.")
  expected_result?: string;

  @doc("Priority.")
  priority?: TestCasePriority;

  @doc("Status.")
  status?: TestCaseStatus;

  @doc("Automation key; empty string clears to NULL and frees the key for reuse (REQ-CAT-006). Soft delete alone does not free a set key (REQ-CAT-009).")
  automation_key?: string;

  @doc("Tags: when present, replace-all after normalize (trim/lowercase/dedupe); [] clears. Same charset and limits as create. Omit leaves unchanged.")
  tags?: string[];
}

@route("/v1/projects/{projectKey}/test-cases")
@post
@operationId("createTestCase")
@summary("Create test case")
@doc("Create a test case with server-assigned TC-<KEY>-<n> code, revision 1, and audit entry. Requires agent:rw or admin.")
op createTestCase(
  @path
  @doc("Project key.")
  projectKey: ProjectKey,

  @body body: CreateTestCaseRequest,
): {
  @statusCode statusCode: 201;
  @body body: TestCase;
} | {
  @statusCode statusCode: 400;
  @body body: ProblemDetails;
} | {
  @statusCode statusCode: 401;
  @body body: ProblemDetails;
} | {
  @statusCode statusCode: 403;
  @body body: ProblemDetails;
} | {
  @statusCode statusCode: 404;
  @body body: ProblemDetails;
} | {
  @statusCode statusCode: 409;
  @body body: ProblemDetails;
};

@route("/v1/projects/{projectKey}/test-cases")
@get
@operationId("listTestCases")
@summary("List test cases")
@doc("List test cases in a project with optional filters. Requires agent:ro, agent:rw, or admin.")
op listTestCases(
  @path
  @doc("Project key.")
  projectKey: ProjectKey,

  ...CursorPageParams,

  @query
  @doc("Filter by suite UUID or TS-<KEY>-<n> code.")
  suite_ref?: string,

  @query
  @doc("When true with suite_ref, include cases in descendant suites.")
  include_descendants?: boolean,

  @query
  @doc("Filter by status.")
  status?: TestCaseStatus,

  @query(#{explode: true})
  @doc("Filter by tags (AND): case must have all listed tags after lowercase/trim normalization. Invalid tag → 400. Repeated query param: tags=a&tags=b.")
  tags?: string[],

  @query
  @doc("Filter by automation_key (case-sensitive).")
  automation_key?: string,

  @query
  @doc("When true (admin only), include soft-deleted cases.")
  include_deleted?: boolean,
): {
  @statusCode statusCode: 200;
  @body body: CursorPage<TestCase>;
} | {
  @statusCode statusCode: 400;
  @body body: ProblemDetails;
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

@route("/v1/projects/{projectKey}/tags")
@get
@operationId("listProjectTags")
@summary("List project tags")
@doc("Distinct tags with usage counts over non-soft-deleted test cases in the project. Optional case-insensitive prefix filter q. Sorted by count descending, then name ascending. Requires agent:ro, agent:rw, or admin (ci:ingest → 403). Project-restricted tokens receive 404 outside their allowlist.")
op listProjectTags(
  @path
  @doc("Project key.")
  projectKey: ProjectKey,

  @query
  @doc("Optional case-insensitive prefix filter on tag name.")
  q?: string,

  @query
  @doc("Maximum items to return (default 50, max 200). Values above 200 are clamped to 200; omitted or non-positive values use 50 (same clamp as search; no request-validator 400).")
  @minValue(1)
  @maxValue(200)
  limit?: int32,
): {
  @statusCode statusCode: 200;
  @body body: {
    items: ProjectTag[];
  };
} | {
  @statusCode statusCode: 400;
  @body body: ProblemDetails;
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

@route("/v1/test-cases/{caseRef}")
@get
@operationId("getTestCase")
@summary("Get test case")
@doc("Get a test case by UUID or TC-<KEY>-<n> code. Returns version and ETag. Requires agent:ro, agent:rw, or admin.")
op getTestCase(
  @path
  @doc("Case UUID or TC-<KEY>-<n> code.")
  caseRef: string,

  @query
  @doc("When true (admin only), include soft-deleted cases.")
  include_deleted?: boolean,
): {
  @statusCode statusCode: 200;
  @header
  @doc("Entity tag matching the current version (e.g. \\\"1\\\").")
  etag: string;

  @body body: TestCase;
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

@route("/v1/test-cases/{caseRef}/revisions")
@get
@operationId("listTestCaseRevisions")
@summary("List test case revisions")
@doc("Read-only ordered list of append-only test_case_revisions. Remains available after the case is soft-deleted. Requires agent:ro, agent:rw, or admin.")
op listTestCaseRevisions(
  @path
  @doc("Case UUID or TC-<KEY>-<n> code.")
  caseRef: string,
): {
  @statusCode statusCode: 200;
  @body body: {
    items: TestCaseRevision[];
  };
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

@route("/v1/test-cases/{caseRef}")
@patch
@operationId("updateTestCase")
@summary("Update test case")
@doc("Optimistic-concurrency update. Provide version in body and/or If-Match. Stale version returns 409/412. Requires agent:rw or admin.")
op updateTestCase(
  @path
  @doc("Case UUID or TC-<KEY>-<n> code.")
  caseRef: string,

  @header
  @doc("Optional If-Match entity tag (quoted version).")
  ifMatch?: string,

  @body body: UpdateTestCaseRequest,
): {
  @statusCode statusCode: 200;
  @header
  @doc("Updated entity tag.")
  etag: string;

  @body body: TestCase;
} | {
  @statusCode statusCode: 400;
  @body body: ProblemDetails;
} | {
  @statusCode statusCode: 401;
  @body body: ProblemDetails;
} | {
  @statusCode statusCode: 403;
  @body body: ProblemDetails;
} | {
  @statusCode statusCode: 404;
  @body body: ProblemDetails;
} | {
  @statusCode statusCode: 409;
  @body body: ProblemDetails;
} | {
  @statusCode statusCode: 412;
  @body body: ProblemDetails;
};

@route("/v1/test-cases/{caseRef}")
@delete
@operationId("deleteTestCase")
@summary("Soft-delete test case")
@doc("Soft-delete a test case. Code is never reused; revisions remain readable. Requires agent:rw or admin.")
op deleteTestCase(
  @path
  @doc("Case UUID or TC-<KEY>-<n> code.")
  caseRef: string,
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

@doc("Request body for attaching an external issue link to a test case.")
model CreateIssueLinkRequest {
  @doc("Tracker provider slug (validated; unknown well-formed slugs are accepted as generic).")
  provider: IssueProviderSlug;

  @doc("Issue key in the tracker's native format.")
  @minLength(1)
  @maxLength(256)
  issue_key: string;

  @doc("Internal link role: requirement (coverage) or bug (defect backlink). Required. External ticket type is never inspected.")
  link_type: IssueLinkType;

  @doc("Optional acceptance-criteria id; empty string is treated as absent.")
  ac_id?: string;

  @doc("Optional absolute http(s) URL.")
  url?: string;
}

@route("/v1/test-cases/{caseRef}/issue-links")
@get
@operationId("listIssueLinks")
@summary("List issue links for a test case")
@doc("List active (non-soft-deleted) external issue links for a test case. Optional link_type filters to requirement or bug. Requires agent:ro, agent:rw, or admin. ci:ingest is denied.")
op listIssueLinks(
  @path
  @doc("Case UUID or TC-<KEY>-<n> code.")
  caseRef: string,

  @query
  @doc("Optional filter by internal link role.")
  link_type?: IssueLinkType,
): {
  @statusCode statusCode: 200;
  @body body: {
    items: IssueLink[];
  };
} | {
  @statusCode statusCode: 400;
  @body body: ProblemDetails;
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

@route("/v1/test-cases/{caseRef}/issue-links")
@post
@operationId("createIssueLink")
@summary("Attach an issue link")
@doc("Create or re-attach an external issue link. Idempotent among active links on (provider, issue_key, link_type, ac_id). Soft-unlinked rows are retained; re-linking inserts a fresh active row. A case may hold both a requirement and a bug link to the same external key. Optional provider adapters set verification_status but never fail the write. Requires agent:rw or admin.")
op createIssueLink(
  @path
  @doc("Case UUID or TC-<KEY>-<n> code.")
  caseRef: string,

  @body body: CreateIssueLinkRequest,
): {
  @statusCode statusCode: 201;
  @body body: IssueLink;
} | {
  @statusCode statusCode: 200;
  @body body: IssueLink;
} | {
  @statusCode statusCode: 400;
  @body body: ProblemDetails;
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

@route("/v1/test-cases/{caseRef}/issue-links/{linkId}")
@delete
@operationId("deleteIssueLink")
@summary("Soft-unlink an issue link")
@doc("Soft-unlink by setting deleted_at (and deleted_by) and writing an audit_log entry in the same transaction. The row is retained. Requires agent:rw or admin.")
op deleteIssueLink(
  @path
  @doc("Case UUID or TC-<KEY>-<n> code.")
  caseRef: string,

  @path
  @doc("Issue link UUID.")
  linkId: uuid,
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

@doc("Cursor pagination for search endpoints (higher max than catalog lists).")
model SearchCursorPageParams {
  @query
  @doc("Opaque cursor from a previous page's next_cursor. A non-empty invalid or unknown cursor returns 400.")
  cursor?: string;

  @query
  @doc("Maximum items to return (default 50, max 200). Values above 200 are clamped to 200; omitted or non-positive values use 50.")
  @minValue(1)
  @maxValue(200)
  limit?: int32;
}

@route("/v1/search/test-cases")
@get
@operationId("searchTestCases")
@summary("Full-text and faceted test case search")
@doc("Search live test cases in the caller's tenant with optional full-text query and facets. Uses PostgreSQL simple text search and pg_trgm; identifier/title matches rank above step-body matches. Soft-deleted projects, cases, and issue links are excluded. Requires agent:ro, agent:rw, or admin (ci:ingest -> 403). Project-restricted tokens never see disallowed projects.")
op searchTestCases(
  ...SearchCursorPageParams,

  @query
  @doc("Optional search string (full-text + prefix/substring). Special characters are escaped safely.")
  q?: string,

  @query
  @doc("Optional project key or project UUID filter.")
  project?: string,

  @query
  @doc("Optional suite code (TS-...) or suite UUID. With include_descendants (default true), matches the suite subtree.")
  suite?: string,

  @query
  @doc("When filtering by suite, include descendant suites (default true).")
  include_descendants?: boolean,

  @query
  @doc("Optional lifecycle status filter.")
  status?: TestCaseStatus,

  @query
  @doc("Optional external issue key filter (active links only).")
  issue_key?: string,

  @query
  @doc("Optional issue provider slug filter (active links only).")
  provider?: IssueProviderSlug,

  @query(#{explode: true})
  @doc("Optional tags filter (AND): case must have all listed tags after lowercase/trim normalization. Invalid tag → 400. Repeated query param: tags=a&tags=b.")
  tags?: string[],

  @query
  @doc("When true, only cases with a non-empty automation_key; when false, only cases without one.")
  has_automation?: boolean,
): {
  @statusCode statusCode: 200;
  @body body: CursorPage<TestCase>;
} | {
  @statusCode statusCode: 400;
  @body body: ProblemDetails;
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

@route("/v1/search/suites")
@get
@operationId("searchSuites")
@summary("Search test suites by code or name")
@doc("Search live suites by code prefix (e.g. TS-TMS-2) or name substring within the caller's tenant. Soft-deleted projects and suites are excluded. Requires agent:ro, agent:rw, or admin (ci:ingest -> 403). Project-restricted tokens never see disallowed projects.")
op searchSuites(
  ...SearchCursorPageParams,

  @query
  @doc("Optional search string matched against suite code (prefix) and name (substring).")
  q?: string,

  @query
  @doc("Optional project key or project UUID filter.")
  project?: string,
): {
  @statusCode statusCode: 200;
  @body body: CursorPage<TestSuite>;
} | {
  @statusCode statusCode: 400;
  @body body: ProblemDetails;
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

// ---------------------------------------------------------------------------
// Test runs & results (REQ-RUN-001..007)
// ---------------------------------------------------------------------------

@doc("Create a run and freeze its expected case set (REQ-RUN-001). Exactly one scope form is used: suite_ref, case_ids, filter, or project-wide when all are omitted.")
model CreateTestRunRequest {
  @doc("Display name.")
  @minLength(1)
  @maxLength(256)
  name: string;

  @doc("Run source. ci:ingest tokens may only create source=ci.")
  source: TestRunSource;

  @doc("Optional suite UUID or TS-<KEY>-<n> code; freezes that suite and all descendant suites' active cases.")
  suite_ref?: string;

  @doc("Optional explicit case UUID list (same project, active, not deleted). Empty list → 400. Cross-project/tenant/missing → 400/404.")
  case_ids?: uuid[];

  @doc("Optional filter (tags and/or status) over active cases in the project. Empty filter object → 400.")
  filter?: TestRunScopeFilter;

  @doc("Optional git branch.")
  branch?: string;

  @doc("Optional commit SHA.")
  commit_sha?: string;

  @doc("Optional release label.")
  release?: string;

  @doc("Optional CI pipeline URL.")
  pipeline_url?: string;
}

@doc("Mark a run finished (REQ-RUN-007). Late results remain accepted.")
model UpdateTestRunRequest {
  @doc("Target status; only finished is accepted in v1.")
  status: TestRunStatus;
}

@doc("Single result submission body (REQ-RUN-003). reporter is never accepted from the client.")
model SubmitTestResultRequest {
  @doc("Case UUID from the frozen snapshot (preferred).")
  case_id?: uuid;

  @doc("Case code from the frozen snapshot (alternative to case_id).")
  case_code?: string;

  @doc("Result status.")
  status: TestResultStatus;

  @doc("Optional duration in milliseconds.")
  @minValue(0)
  duration_ms?: int64;

  @doc("Optional notes.")
  notes?: string;

  @doc("Optional error / failure message.")
  error_message?: string;

  @doc("Optional artifact URL.")
  artifact_url?: string;

  @doc("Optional per-step results.")
  step_results?: TestStepResult[];
}

@doc("Atomic batch result submission (all-or-nothing on any validation error).")
model SubmitTestResultsBatchRequest {
  @doc("Non-empty list of results to submit in one transaction.")
  @minItems(1)
  items: SubmitTestResultRequest[];
}

@route("/v1/projects/{projectKey}/runs")
@post
@operationId("createTestRun")
@summary("Create test run with frozen scope")
@doc("Create a run and freeze the matching active (status=active, deleted_at IS NULL) case set into test_run_expected_cases. Suite scope includes the entire descendant subtree via recursive CTE. Cases created or activated later are not added (REQ-RUN-001). Writes require agent:rw, admin, or ci:ingest (ci:ingest only for source=ci).")
op createTestRun(
  @path
  @doc("Project key.")
  projectKey: ProjectKey,

  @body body: CreateTestRunRequest,
): {
  @statusCode statusCode: 201;
  @body body: TestRun;
} | {
  @statusCode statusCode: 400;
  @body body: ProblemDetails;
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

@route("/v1/projects/{projectKey}/runs")
@get
@operationId("listTestRuns")
@summary("List test runs")
@doc("List runs for a project with optional branch/source/status filters and cursor pagination. Requires agent:ro, agent:rw, or admin.")
op listTestRuns(
  @path
  @doc("Project key.")
  projectKey: ProjectKey,

  ...CursorPageParams,

  @query
  @doc("Filter by git branch.")
  branch?: string,

  @query
  @doc("Filter by source.")
  source?: TestRunSource,

  @query
  @doc("Filter by status.")
  status?: TestRunStatus,
): {
  @statusCode statusCode: 200;
  @body body: CursorPage<TestRun>;
} | {
  @statusCode statusCode: 400;
  @body body: ProblemDetails;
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

@route("/v1/runs/{runId}")
@get
@operationId("getTestRun")
@summary("Get test run")
@doc("Get a run with summary counts (expected/passed/failed/skipped/blocked/error/untested/not_run) and the list of expected cases with no current result (untested_cases / not-run). Counts sum to the frozen expected set size. Informational only — not a CI gate (REQ-VIS-001, REQ-VIS-005). Requires agent:ro, agent:rw, or admin.")
op getTestRun(
  @path
  @doc("Run UUID.")
  runId: uuid,
): {
  @statusCode statusCode: 200;
  @body body: TestRun;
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

@route("/v1/runs/{runId}")
@patch
@operationId("updateTestRun")
@summary("Finish test run")
@doc("Mark a run finished (sets finished_at). Late result submissions remain accepted, audited, and reflected in summary counts (REQ-RUN-007). Requires agent:rw, admin, or ci:ingest.")
op updateTestRun(
  @path
  @doc("Run UUID.")
  runId: uuid,

  @body body: UpdateTestRunRequest,
): {
  @statusCode statusCode: 200;
  @body body: TestRun;
} | {
  @statusCode statusCode: 400;
  @body body: ProblemDetails;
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

@route("/v1/runs/{runId}/results")
@post
@operationId("submitTestResult")
@summary("Submit a single test result")
@doc("Submit one result for a case in the run's frozen snapshot. Invalid status → 400. Case not in snapshot → 400 Problem Details (REQ-RUN-006). Resubmission inserts a new revision, marks the prior is_current=false/superseded_by, and writes an audit entry (REQ-RUN-005). reporter is taken from the token, never the body. Requires agent:rw, admin, or ci:ingest.")
op submitTestResult(
  @path
  @doc("Run UUID.")
  runId: uuid,

  @body body: SubmitTestResultRequest,
): {
  @statusCode statusCode: 201;
  @body body: TestResult;
} | {
  @statusCode statusCode: 400;
  @body body: ProblemDetails;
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

@route("/v1/runs/{runId}/results/batch")
@post
@operationId("submitTestResultsBatch")
@summary("Submit test results atomically")
@doc("Atomic batch submission: any validation error rolls back the entire batch (REQ-RUN-003). Same rules as single submit for snapshot membership, status, reporter, and append-only resubmission. Requires agent:rw, admin, or ci:ingest.")
op submitTestResultsBatch(
  @path
  @doc("Run UUID.")
  runId: uuid,

  @body body: SubmitTestResultsBatchRequest,
): {
  @statusCode statusCode: 201;
  @body body: {
    items: TestResult[];
  };
} | {
  @statusCode statusCode: 400;
  @body body: ProblemDetails;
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

@route("/v1/runs/{runId}/results")
@get
@operationId("listTestResults")
@summary("List results for a run")
@doc("List results for a run. By default only current revisions (is_current=true). Set include_superseded=true for full revision history. Requires agent:ro, agent:rw, or admin.")
op listTestResults(
  @path
  @doc("Run UUID.")
  runId: uuid,

  ...CursorPageParams,

  @query
  @doc("When true, include superseded revisions as well as current ones.")
  include_superseded?: boolean,
): {
  @statusCode statusCode: 200;
  @body body: CursorPage<TestResult>;
} | {
  @statusCode statusCode: 400;
  @body body: ProblemDetails;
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

// ---------------------------------------------------------------------------
// CI ingest & unmapped results (REQ-ING-001..007)
// ---------------------------------------------------------------------------

@doc("Bulk CI report ingest body. XML is provided as a string; max payload size is enforced server-side (default 10 MiB, configurable via VERDICT_INGEST_MAX_BYTES).")
model IngestReportRequest {
  @doc("Report format.")
  format: IngestFormat;

  @doc("Raw JUnit XML or Robot Framework output.xml document.")
  @minLength(1)
  xml: string;

  @doc("Optional display name when creating a new CI run (project-level ingest). Defaults to a generated name.")
  @maxLength(256)
  name?: string;

  @doc("Optional git branch metadata for a newly created run.")
  branch?: string;

  @doc("Optional commit SHA metadata for a newly created run.")
  commit_sha?: string;

  @doc("Optional release label for a newly created run.")
  release?: string;

  @doc("Optional CI pipeline URL for a newly created run.")
  pipeline_url?: string;

  @doc("When true, mark the run finished after a successful ingest that stored at least one entry.")
  finish?: boolean;

  @doc("JUnit automation_key mapping rule. Ignored for Robot (long name is always used). Default classname_name.")
  key_rule?: AutomationKeyRule;
}

@route("/v1/projects/{projectKey}/ingests")
@post
@operationId("ingestProjectReport")
@summary("One-shot CI ingest into a new project run")
@doc("Create a source=ci project-scoped run and ingest a JUnit or Robot Framework report (REQ-ING-001/002). Matched automation_keys update frozen snapshot results; unknown keys go to unmapped_results and never create cases (REQ-ING-003). Duplicate keys in one report collapse with worst-status-wins (REQ-ING-004). Re-ingest into the same run is idempotent on unchanged current rows (REQ-ING-005). When non_fatal is true (default for this one-shot endpoint), malformed XML, XXE/DTD payloads, partially invalid reports, or an unknown project return 200 with structured errors/warnings while still storing all valid entries; auth failures remain 401/403 (REQ-ING-006). Payloads over the configured max size return 413 and store nothing (REQ-ING-007). Requires ci:ingest, agent:rw, or admin (agent:ro → 403). reporter is derived from the token.")
op ingestProjectReport(
  @path
  @doc("Project key.")
  projectKey: ProjectKey,

  @query
  @doc("When true (default), ingest errors are non-fatal and return 200 with an errors/warnings summary. When false, malformed/XXE/unknown project use 400/404. Oversized payloads always return 413. Auth failures always return 401/403.")
  non_fatal?: boolean,

  @body body: IngestReportRequest,
): {
  @statusCode statusCode: 200;
  @body body: IngestReportResponse;
} | {
  @statusCode statusCode: 400;
  @body body: ProblemDetails;
} | {
  @statusCode statusCode: 401;
  @body body: ProblemDetails;
} | {
  @statusCode statusCode: 403;
  @body body: ProblemDetails;
} | {
  @statusCode statusCode: 404;
  @body body: ProblemDetails;
} | {
  @statusCode statusCode: 413;
  @body body: ProblemDetails;
};

@route("/v1/runs/{runId}/ingests")
@post
@operationId("ingestRunReport")
@summary("Append a CI report to an existing run")
@doc("Ingest a JUnit or Robot Framework report into an existing run (REQ-ING-001/002). Same mapping, unmapped, duplicate, idempotency, non-fatal, and size/XXE rules as project ingest. non_fatal defaults to false on this endpoint (set true for CI-friendly 200 summaries). Requires ci:ingest, agent:rw, or admin; ci:ingest may only append to source=ci runs. agent:ro → 403.")
op ingestRunReport(
  @path
  @doc("Run UUID.")
  runId: uuid,

  @query
  @doc("When true, ingest errors are non-fatal and return 200 with an errors/warnings summary. Defaults to false. Oversized payloads always return 413. Auth failures always return 401/403.")
  non_fatal?: boolean,

  @body body: IngestReportRequest,
): {
  @statusCode statusCode: 200;
  @body body: IngestReportResponse;
} | {
  @statusCode statusCode: 400;
  @body body: ProblemDetails;
} | {
  @statusCode statusCode: 401;
  @body body: ProblemDetails;
} | {
  @statusCode statusCode: 403;
  @body body: ProblemDetails;
} | {
  @statusCode statusCode: 404;
  @body body: ProblemDetails;
} | {
  @statusCode statusCode: 413;
  @body body: ProblemDetails;
};

@route("/v1/runs/{runId}/unmapped-results")
@get
@operationId("listUnmappedResults")
@summary("List unmapped CI results for a run")
@doc("List current (or all) unmapped results for a run — unknown automation_keys with status and raw name (REQ-ING-003). Requires agent:ro, agent:rw, or admin (ci:ingest → 403).")
op listUnmappedResults(
  @path
  @doc("Run UUID.")
  runId: uuid,

  ...CursorPageParams,

  @query
  @doc("When true, include superseded revisions as well as current ones.")
  include_superseded?: boolean,
): {
  @statusCode statusCode: 200;
  @body body: CursorPage<UnmappedResult>;
} | {
  @statusCode statusCode: 400;
  @body body: ProblemDetails;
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

// ---------------------------------------------------------------------------
// Visibility, history, failing & flaky analytics (REQ-VIS-001..005)
// ---------------------------------------------------------------------------

@route("/v1/test-cases/{caseRef}/history")
@get
@operationId("listTestCaseHistory")
@summary("Per-case result history across runs")
@doc("List current results for a test case across runs, newest first (REQ-VIS-002). Manual and CI results share the same shape (TC-TMS-33). Optional branch filter and limit (default 20, max 100). Informational only — not a CI gate (REQ-VIS-005). Requires agent:ro, agent:rw, or admin.")
op listTestCaseHistory(
  @path
  @doc("Test case UUID or code (TC-<KEY>-<n>).")
  caseRef: string,

  @query
  @doc("Optional git branch filter (exact match on run.git_branch).")
  branch?: string,

  @query
  @doc("Maximum history entries to return (default 20, max 100).")
  @minValue(1)
  @maxValue(100)
  limit?: int32,
): {
  @statusCode statusCode: 200;
  @body body: {
    items: CaseHistoryEntry[];
  };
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

@route("/v1/projects/{projectKey}/failing-tests")
@get
@operationId("listFailingTests")
@summary("Cases whose latest result is failed or error")
@doc("List project cases whose latest current result (optionally on a branch) is failed or error (REQ-VIS-003). A case that failed then passed is omitted; one that passed then failed is included. Informational only — not a CI gate (REQ-VIS-005). Requires agent:ro, agent:rw, or admin.")
op listFailingTests(
  @path
  @doc("Project key.")
  projectKey: ProjectKey,

  @query
  @doc("Optional git branch filter. When omitted, latest is taken across all branches.")
  branch?: string,

  @query
  @doc("Maximum items to return (default 50, max 200).")
  @minValue(1)
  @maxValue(200)
  limit?: int32,
): {
  @statusCode statusCode: 200;
  @body body: {
    items: FailingTestCase[];
  };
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

@route("/v1/projects/{projectKey}/flaky-tests")
@get
@operationId("listFlakyTests")
@summary("Cases with both passed and failed/error in a recent window")
@doc("Flag project cases that have both passed and (failed or error) among their last N current results (default window 10) (REQ-VIS-004). Cases with only skipped/blocked flips are not flaky. Strictly tenant- and project-scoped. Optional branch filter. Informational only — not a CI gate (REQ-VIS-005). Requires agent:ro, agent:rw, or admin.")
op listFlakyTests(
  @path
  @doc("Project key.")
  projectKey: ProjectKey,

  @query
  @doc("Number of most recent current results per case to consider (default 10, max 50).")
  @minValue(2)
  @maxValue(50)
  window?: int32,

  @query
  @doc("Optional git branch filter (exact match on run.git_branch).")
  branch?: string,

  @query
  @doc("Maximum items to return (default 50, max 200).")
  @minValue(1)
  @maxValue(200)
  limit?: int32,
): {
  @statusCode statusCode: 200;
  @body body: {
    items: FlakyTestCase[];
  };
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

@route("/v1/issues/coverage")
@get
@operationId("getIssueCoverage")
@summary("Cross-project issue coverage")
@doc("Coverage by (provider, issue_key, link_type) across the caller's visible projects. Defaults to link_type=requirement so bug backlinks never pollute requirement coverage. Bare issue_key resolves when a single provider matches for that link_type; otherwise 409 lists candidate_providers. Readable by agent:ro, agent:rw, admin, and ci:ingest.")
op getIssueCoverage(
  @query
  @doc("Issue key to resolve (required).")
  @minLength(1)
  issue_key: string,

  @query
  @doc("Optional provider slug. When omitted, bare issue_key must match a single provider in scope for the requested link_type.")
  provider?: IssueProviderSlug,

  @query
  @doc("Internal link role to cover. Defaults to requirement. Pass bug to summarize defect backlinks only.")
  link_type?: IssueLinkType,

  @query
  @doc("Optional acceptance-criteria filter.")
  ac_id?: string,

  @query
  @doc("Git branch for latest/last_n status. When omitted, matches runs on main or master.")
  branch?: string,

  @query
  @doc("When set (1..50), include up to last_n most recent statuses newest-first per case.")
  @minValue(1)
  @maxValue(50)
  last_n?: int32,
): {
  @statusCode statusCode: 200;
  @body body: IssueCoverage;
} | {
  @statusCode statusCode: 400;
  @body body: ProblemDetails;
} | {
  @statusCode statusCode: 401;
  @body body: ProblemDetails;
} | {
  @statusCode statusCode: 403;
  @body body: ProblemDetails;
} | {
  @statusCode statusCode: 409;
  @body body: AmbiguousIssueProvidersProblem;
};
