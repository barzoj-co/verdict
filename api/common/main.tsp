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
  @doc("Opaque cursor from a previous page's next_cursor. A non-empty invalid or unknown cursor returns 400.")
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

@doc("Project key: uppercase letter then 1-9 uppercase letters/digits (2-10 chars total).")
@pattern("^[A-Z][A-Z0-9]{1,9}$")
scalar ProjectKey extends string;

@doc("Test case status lifecycle.")
union TestCaseStatus {
  active: "active",
  draft: "draft",
  deprecated: "deprecated",
}

@doc("Test case priority.")
union TestCasePriority {
  low: "low",
  medium: "medium",
  high: "high",
  critical: "critical",
}

@doc("Ordered test step with action and expected outcome.")
model TestStep {
  @doc("Action to perform.")
  action: string;

  @doc("Expected outcome for this step.")
  expected: string;
}

@doc("Tenant project identified by a unique key.")
model Project {
  @doc("Project identifier.")
  id: uuid;

  @doc("Unique project key within the tenant.")
  key: ProjectKey;

  @doc("Display name.")
  name: string;

  @doc("Optional description.")
  description: string;

  @doc("Creation timestamp.")
  created_at: utcDateTime;

  @doc("Creating actor.")
  created_by: string;

  @doc("Last update timestamp.")
  updated_at: utcDateTime;

  @doc("Last updating actor.")
  updated_by: string;

  @doc("Soft-delete timestamp when present.")
  deleted_at?: utcDateTime;

  @doc("Soft-delete actor when present.")
  deleted_by?: string;
}

@doc("Nestable test suite with server-assigned TS-<KEY>-<n> code.")
model TestSuite {
  @doc("Suite identifier.")
  id: uuid;

  @doc("Owning project identifier.")
  project_id: uuid;

  @doc("Owning project key.")
  project_key: ProjectKey;

  @doc("Optional parent suite identifier (root when omitted).")
  parent_id?: uuid;

  @doc("Server-assigned suite code (immutable).")
  code: string;

  @doc("Display name.")
  name: string;

  @doc("Optional description.")
  description: string;

  @doc("Creation timestamp.")
  created_at: utcDateTime;

  @doc("Creating actor.")
  created_by: string;

  @doc("Last update timestamp.")
  updated_at: utcDateTime;

  @doc("Last updating actor.")
  updated_by: string;

  @doc("Soft-delete timestamp when present.")
  deleted_at?: utcDateTime;

  @doc("Soft-delete actor when present.")
  deleted_by?: string;
}

@doc("Test case with server-assigned TC-<KEY>-<n> code and optimistic concurrency version.")
model TestCase {
  @doc("Case identifier.")
  id: uuid;

  @doc("Owning project identifier.")
  project_id: uuid;

  @doc("Owning project key.")
  project_key: ProjectKey;

  @doc("Optional suite identifier (at most one suite).")
  suite_id?: uuid;

  @doc("Server-assigned case code (immutable).")
  code: string;

  @doc("Case title.")
  title: string;

  @doc("Optional description.")
  description: string;

  @doc("Optional preconditions.")
  preconditions: string;

  @doc("Ordered steps; order is preserved exactly.")
  steps: TestStep[];

  @doc("Overall expected result.")
  expected_result: string;

  @doc("Priority.")
  priority: TestCasePriority;

  @doc("Lifecycle status.")
  status: TestCaseStatus;

  @doc("Optional automation key (unique per project when set; remains reserved after soft delete until cleared via PATCH).")
  automation_key?: string;

  @doc("Normalized tags (lowercase, trimmed, deduplicated; charset [a-z0-9:_./-], max 63 chars each, max 32 per case).")
  tags: string[];

  @doc("Current revision / optimistic concurrency version.")
  version: int32;

  @doc("Creation timestamp.")
  created_at: utcDateTime;

  @doc("Creating actor.")
  created_by: string;

  @doc("Last update timestamp.")
  updated_at: utcDateTime;

  @doc("Last updating actor.")
  updated_by: string;

  @doc("Soft-delete timestamp when present.")
  deleted_at?: utcDateTime;

  @doc("Soft-delete actor when present.")
  deleted_by?: string;
}

@doc("Distinct project tag with usage count over non-soft-deleted test cases.")
model ProjectTag {
  @doc("Normalized tag name (lowercase).")
  name: string;

  @doc("Number of non-deleted test cases in the project that have this tag.")
  count: int32;
}

@doc("Append-only test case revision snapshot.")
model TestCaseRevision {
  @doc("Revision identifier.")
  id: uuid;

  @doc("Owning test case identifier.")
  test_case_id: uuid;

  @doc("Monotonic revision number.")
  revision: int32;

  @doc("JSON snapshot of the case at this revision.")
  snapshot: Record<unknown>;

  @doc("When the revision was recorded.")
  changed_at: utcDateTime;

  @doc("Actor who produced the revision.")
  changed_by: string;

  @doc("Optional change reason.")
  change_reason: string;
}

@doc("Tracker provider slug: lowercase letter then 1-31 lowercase letters, digits, or hyphens.")
@pattern("^[a-z][a-z0-9-]{1,31}$")
scalar IssueProviderSlug extends string;

@doc("Verification outcome from an optional provider adapter.")
union VerificationStatus {
  verified: "verified",
  unverified: "unverified",
  notFound: "not_found",
}

@doc("Internal link role for an external tracker item attached to a test case. Tracker ticket type is opaque; this is Verdict's relation only.")
union IssueLinkType {
  requirement: "requirement",
  bug: "bug",
}

@doc("Latest or historical result status for coverage, including not-run when absent.")
union CoverageResultStatus {
  passed: "passed",
  failed: "failed",
  blocked: "blocked",
  skipped: "skipped",
  retest: "retest",
  error: "error",
  notRun: "not-run",
}

@doc("External tracker link attached to a test case (REQ-ISS-001). link_type is Verdict's internal role (requirement coverage vs bug backlink); external ticket type is never inspected.")
model IssueLink {
  @doc("Link identifier.")
  id: uuid;

  @doc("Owning test case identifier.")
  test_case_id: uuid;

  @doc("Owning test case code (TC-<KEY>-<n>).")
  test_case_code: string;

  @doc("Tracker provider slug (jira, github, bitbucket, asana, linear, custom, ...).")
  provider: IssueProviderSlug;

  @doc("Issue key in the tracker's native format.")
  issue_key: string;

  @doc("Internal link role: requirement (coverage) or bug (defect backlink).")
  link_type: IssueLinkType;

  @doc("Optional acceptance-criteria identifier (e.g. AC2).")
  ac_id?: string;

  @doc("Optional absolute http(s) URL for the issue.")
  url?: string;

  @doc("Adapter verification outcome; never blocks persistence.")
  verification_status: VerificationStatus;

  @doc("Creation timestamp.")
  created_at: utcDateTime;

  @doc("Creating actor.")
  created_by: string;
}

@doc("Summary counts for issue coverage (REQ-ISS-003 / REQ-ISS-005).")
model IssueCoverageSummary {
  @doc("Total linked cases in the caller's visible scope.")
  total_cases: int32;

  @doc("Cases whose latest status is passed.")
  passed: int32;

  @doc("Cases whose latest status is failed.")
  failed: int32;

  @doc("Cases whose latest status is blocked.")
  blocked: int32;

  @doc("Cases whose latest status is skipped.")
  skipped: int32;

  @doc("Cases whose latest status is retest.")
  retest: int32;

  @doc("Cases whose latest status is error.")
  error: int32;

  @doc("Cases with no matching result on the requested branch.")
  not_run: int32;
}

@doc("One linked test case in an issue coverage response.")
model IssueCoverageCase {
  @doc("Test case identifier.")
  test_case_id: uuid;

  @doc("Test case code.")
  test_case_code: string;

  @doc("Owning project key.")
  project_key: ProjectKey;

  @doc("Provider of the matching link.")
  provider: IssueProviderSlug;

  @doc("Issue key of the matching link.")
  issue_key: string;

  @doc("Optional AC id on the matching link.")
  ac_id?: string;

  @doc("Latest status on the requested branch, or not-run.")
  latest_status: CoverageResultStatus;

  @doc("Up to last_n most recent statuses newest-first when last_n was requested (includes latest_status).")
  last_n_statuses?: CoverageResultStatus[];
}

@doc("Cross-project coverage for an external issue.")
model IssueCoverage {
  @doc("Resolved provider slug.")
  provider?: IssueProviderSlug;

  @doc("Requested issue key.")
  issue_key: string;

  @doc("Link role used for this coverage query (default requirement). Bug links are excluded from requirement coverage.")
  link_type: IssueLinkType;

  @doc("Optional AC filter applied.")
  ac_id?: string;

  @doc("Branch used for latest/last_n status (default main/master).")
  branch?: string;

  @doc("Linked cases in visible scope.")
  cases: IssueCoverageCase[];

  @doc("Aggregate counts for PR/CI summaries.")
  summary: IssueCoverageSummary;
}

@doc("Test run source (manual UI/agent vs CI ingest).")
union TestRunSource {
  manual: "manual",
  ci: "ci",
}

@doc("Test run lifecycle status.")
union TestRunStatus {
  running: "running",
  finished: "finished",
}

@doc("How the frozen expected case set was selected at run creation.")
union TestRunScopeKind {
  suite: "suite",
  project: "project",
  filter: "filter",
  cases: "cases",
}

@doc("Result status for a case within a run (REQ-RUN-003). Invalid values return 400.")
union TestResultStatus {
  passed: "passed",
  failed: "failed",
  skipped: "skipped",
  blocked: "blocked",
  error: "error",
}

@doc("Reporter classification derived from the authenticated token (never from the request body).")
union TestResultReporter {
  human: "human",
  agent: "agent",
  ci: "ci",
}

@doc("Optional filter applied when scope_kind is filter.")
model TestRunScopeFilter {
  @doc("Match cases that have all of these tags (AND; after lowercase/trim normalization).")
  tags?: string[];

  @doc("Match cases with this lifecycle status (typically active).")
  status?: TestCaseStatus;
}

@doc("An expected case in a run that has no current result yet (not-run / untested).")
model UntestedCase {
  @doc("Case identifier from the frozen snapshot.")
  case_id: uuid;

  @doc("Case code snapshotted at run creation.")
  case_code: string;
}

@doc("Summary counts for a run's frozen snapshot vs current results (REQ-RUN-007, REQ-VIS-001).")
model TestRunSummary {
  @doc("Number of cases frozen into the run snapshot at creation.")
  expected: int32;

  @doc("Current results with status passed.")
  passed: int32;

  @doc("Current results with status failed.")
  failed: int32;

  @doc("Current results with status skipped.")
  skipped: int32;

  @doc("Current results with status blocked.")
  blocked: int32;

  @doc("Current results with status error.")
  error: int32;

  @doc("Expected cases with no current result yet (not-run count). Always populated; equals untested_cases.length on getTestRun. On listTestRuns pages untested_cases may be empty while this count remains set.")
  untested: int32;

  @doc("Alias of untested for callers that prefer not_run naming (REQ-VIS-001).")
  not_run: int32;

  @doc("Current unmapped CI report entries (unknown automation_key) for this run.")
  unmapped_count: int32;

  @doc("Expected cases with no current result (not-run list). Populated on getTestRun; may be empty on listTestRuns pages.")
  untested_cases: UntestedCase[];
}

@doc("One historical result for a test case across runs (REQ-VIS-002). Manual and CI share this shape.")
model CaseHistoryEntry {
  @doc("Run that recorded this result.")
  run_id: uuid;

  @doc("Run source (manual or ci).")
  source: TestRunSource;

  @doc("Optional git branch on the run.")
  branch?: string;

  @doc("Optional commit SHA on the run.")
  commit_sha?: string;

  @doc("Result status.")
  status: TestResultStatus;

  @doc("Reporter derived from the token that submitted the result.")
  reporter: TestResultReporter;

  @doc("When this result revision was recorded.")
  recorded_at: utcDateTime;
}

@doc("A project case whose latest result on the requested branch is failed or error (REQ-VIS-003). Informational only — not a CI gate.")
model FailingTestCase {
  @doc("Test case identifier.")
  case_id: uuid;

  @doc("Test case code.")
  case_code: string;

  @doc("Test case title.")
  title: string;

  @doc("Latest status (failed or error).")
  latest_status: TestResultStatus;

  @doc("Run that holds the latest current result.")
  run_id: uuid;

  @doc("Optional git branch on that run.")
  branch?: string;

  @doc("When the latest result was recorded.")
  recorded_at: utcDateTime;
}

@doc("A project case with both passed and failed/error among its last N current results (REQ-VIS-004). Informational only — not a CI gate.")
model FlakyTestCase {
  @doc("Test case identifier.")
  case_id: uuid;

  @doc("Test case code.")
  case_code: string;

  @doc("Test case title.")
  title: string;

  @doc("Window size (number of most recent current results considered).")
  window: int32;

  @doc("Count of passed statuses in the window.")
  passed_count: int32;

  @doc("Count of failed + error statuses in the window.")
  failed_count: int32;

  @doc("Statuses in the window, newest first.")
  statuses: TestResultStatus[];
}

@doc("Unified test run with frozen expected-case snapshot (REQ-RUN-001..007).")
model TestRun {
  @doc("Run identifier.")
  id: uuid;

  @doc("Owning project identifier.")
  project_id: uuid;

  @doc("Owning project key.")
  project_key: ProjectKey;

  @doc("Optional suite that rooted the frozen subtree (scope_kind=suite).")
  suite_id?: uuid;

  @doc("How the expected set was selected.")
  scope_kind: TestRunScopeKind;

  @doc("Filter used when scope_kind is filter.")
  scope_filter?: TestRunScopeFilter;

  @doc("Display name.")
  name: string;

  @doc("manual or ci.")
  source: TestRunSource;

  @doc("running or finished.")
  status: TestRunStatus;

  @doc("Optional git branch.")
  branch?: string;

  @doc("Optional commit SHA.")
  commit_sha?: string;

  @doc("Optional release label.")
  release?: string;

  @doc("Optional CI pipeline URL.")
  pipeline_url?: string;

  @doc("When the run started (creation time).")
  started_at: utcDateTime;

  @doc("When the run was marked finished.")
  finished_at?: utcDateTime;

  @doc("Creating actor label.")
  created_by: string;

  @doc("Frozen expected count and current result tallies.")
  summary: TestRunSummary;
}

@doc("Optional per-step outcome inside a result payload.")
model TestStepResult {
  @doc("Zero-based step index into the case steps snapshot.")
  @minValue(0)
  index: int32;

  @doc("Step outcome.")
  status: TestResultStatus;

  @doc("Optional step notes.")
  notes?: string;
}

@doc("A submitted (or historical) result for one case in a run. Append-only with is_current revisions.")
model TestResult {
  @doc("Result revision identifier.")
  id: uuid;

  @doc("Owning run identifier.")
  run_id: uuid;

  @doc("Case identifier from the frozen snapshot.")
  case_id: uuid;

  @doc("Case code snapshotted at run creation.")
  case_code: string;

  @doc("Result status.")
  status: TestResultStatus;

  @doc("Optional duration in milliseconds.")
  duration_ms?: int64;

  @doc("Optional free-form notes.")
  notes?: string;

  @doc("Optional error / failure message.")
  error_message?: string;

  @doc("Optional artifact URL.")
  artifact_url?: string;

  @doc("Optional per-step results.")
  step_results?: TestStepResult[];

  @doc("Reporter derived from the authenticated token (human|agent|ci).")
  reporter: TestResultReporter;

  @doc("True when multiple entries in one report shared this automation_key (worst status kept).")
  duplicate: boolean;

  @doc("Number of report entries collapsed into this result (1 when not a duplicate group).")
  @minValue(1)
  occurrence_count: int32;

  @doc("True when this revision is the current result for (run_id, case_id).")
  is_current: boolean;

  @doc("When superseded, the id of the newer current revision.")
  superseded_by?: uuid;

  @doc("When this revision was recorded.")
  created_at: utcDateTime;
}

@doc("CI report format for bulk ingest (REQ-ING-001, REQ-ING-002).")
union IngestFormat {
  junit: "junit",
  robot: "robot",
}

@doc("How a JUnit testcase maps to automation_key (REQ-ING-001).")
union AutomationKeyRule {
  @doc("Default: classname.name when classname is non-empty, otherwise name.")
  classnameName: "classname_name",

  @doc("Always use the testcase name attribute.")
  name: "name",
}

@doc("Unmapped CI report entry (unknown automation_key). Never auto-creates cases (REQ-ING-003).")
model UnmappedResult {
  @doc("Unmapped result revision identifier.")
  id: uuid;

  @doc("Owning run identifier.")
  run_id: uuid;

  @doc("Computed automation_key that did not match a live case in the run snapshot.")
  automation_key: string;

  @doc("Raw display name from the report (testcase name / Robot test name).")
  raw_name: string;

  @doc("Mapped result status.")
  status: TestResultStatus;

  @doc("Optional duration in milliseconds.")
  duration_ms?: int64;

  @doc("Optional failure/error message body.")
  error_message?: string;

  @doc("True when multiple entries in one report shared this automation_key.")
  duplicate: boolean;

  @doc("Number of report entries collapsed into this unmapped row.")
  @minValue(1)
  occurrence_count: int32;

  @doc("True when this revision is current for (run_id, automation_key).")
  is_current: boolean;

  @doc("When superseded, the id of the newer current revision.")
  superseded_by?: uuid;

  @doc("When this revision was recorded.")
  created_at: utcDateTime;
}

@doc("Structured warning or non-fatal error from CI ingest (REQ-ING-006).")
model IngestIssue {
  @doc("Machine-oriented issue code (e.g. malformed_xml, unknown_project, xxe_rejected).")
  code: string;

  @doc("Human-readable explanation.")
  message: string;
}

@doc("Bulk CI ingest response with counts and optional non-fatal issue summary.")
model IngestReportResponse {
  @doc("Run that received the ingest (created or existing).")
  run_id?: uuid;

  @doc("Owning project key when known.")
  project_key?: ProjectKey;

  @doc("Report format that was processed.")
  format?: IngestFormat;

  @doc("Entries matched to frozen snapshot cases and stored/updated as results.")
  matched_count: int32;

  @doc("Entries stored as current unmapped results.")
  unmapped_count: int32;

  @doc("Entries skipped because an identical current revision already existed.")
  unchanged_count: int32;

  @doc("True when the run was marked finished as part of this request.")
  finished: boolean;

  @doc("Non-fatal warnings (partial parse issues, etc.).")
  warnings: IngestIssue[];

  @doc("Non-fatal errors when non_fatal=true (malformed XML, unknown project, XXE). Empty on strict success.")
  errors: IngestIssue[];
}

@doc("409 when a bare issue_key matches active links from more than one provider.")
model AmbiguousIssueProvidersProblem {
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

  @doc("Sorted distinct providers that have active links for the issue_key.")
  candidate_providers: string[];
}
