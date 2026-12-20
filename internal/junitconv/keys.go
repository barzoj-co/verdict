package junitconv

import (
	"regexp"
	"strings"
)

// AutomationKeyMarker is the machine-readable log prefix E2E tests may emit
// (via t.Logf) so junitconv can set the JUnit testcase name for key_rule=name.
const AutomationKeyMarker = "verdict:automation_key="

var (
	tcTMSCodeRE = regexp.MustCompile(`(?:^|/)(TC-TMS-\d+)(?:_|$|/|\.)`)
	e2eKeyRE    = regexp.MustCompile(`^e2e\.[A-Za-z0-9._-]+$`)
)

// tcTMSAutomationKeys maps catalog case codes to deterministic automation_key
// values used by the dogfooding TMS project. Keys are the source of truth for
// CI ingest when tests have not logged an explicit marker.
var tcTMSAutomationKeys = map[string]string{
	// T-00 / model & API / ops
	"TC-TMS-1":  "e2e.model.full_crud_via_api_only",
	"TC-TMS-2":  "e2e.model.no_level_field",
	"TC-TMS-57": "e2e.api.contract_regen_no_diff",
	"TC-TMS-58": "e2e.api.error_shape_and_cursor",
	"TC-TMS-59": "e2e.api.license_and_ui_boundary",
	"TC-TMS-60": "e2e.api.no_leak_check",
	"TC-TMS-61": "e2e.api.secrets_never_logged",
	"TC-TMS-62": "e2e.ops.compose_fresh_start_migrations",
	"TC-TMS-63": "e2e.ops.health_endpoints",
	"TC-TMS-64": "e2e.ops.atomic_writes_fault_injection",
	"TC-TMS-65": "e2e.ops.performance_100k_cases",
	"TC-TMS-66": "e2e.ops.backup_restore",

	// T-01 / tenant + storage
	"TC-TMS-3":  "e2e.tenant.isolation_cross_tenant_read_denied",
	"TC-TMS-4":  "e2e.tenant.isolation_search_and_coverage_same_identifiers",
	"TC-TMS-5":  "e2e.tenant.isolation_cross_tenant_write_denied",
	"TC-TMS-6":  "e2e.tenant.store_enforced_isolation",
	"TC-TMS-7":  "e2e.tenant.deploy_single_and_multi_mode",
	"TC-TMS-68": "e2e.storage.audit_and_revisions_append_only",
	"TC-TMS-69": "e2e.storage.app_role_cannot_delete_or_update_audit",

	// T-02 / auth
	"TC-TMS-8":  "e2e.auth.operator_provision_tenant",
	"TC-TMS-9":  "e2e.auth.token_lifecycle_hash_only",
	"TC-TMS-10": "e2e.auth.project_restricted_token",
	"TC-TMS-11": "e2e.auth.scope_agent_ro_write_denied",
	"TC-TMS-12": "e2e.auth.scope_agent_rw_no_admin",
	"TC-TMS-13": "e2e.auth.scope_ci_ingest_limited",
	"TC-TMS-14": "e2e.auth.invalid_tokens_rejected",
	"TC-TMS-15": "e2e.auth.audit_log_records_writes",
	"TC-TMS-16": "e2e.auth.no_oidc_in_v1_contract",
	"TC-TMS-67": "e2e.storage.no_physical_delete_tombstones",

	// T-03 / catalog
	"TC-TMS-17": "e2e.catalog.project_create_validation",
	"TC-TMS-18": "e2e.catalog.suite_nesting_and_cycles",
	"TC-TMS-19": "e2e.catalog.case_create_full_fields",
	"TC-TMS-20": "e2e.catalog.case_code_sequential_concurrent",
	"TC-TMS-21": "e2e.catalog.case_status_values",
	"TC-TMS-22": "e2e.catalog.automation_key_unique_per_project",
	"TC-TMS-23": "e2e.catalog.tags_normalized",
	"TC-TMS-24": "e2e.catalog.case_concurrent_edit_conflict",
	"TC-TMS-25": "e2e.catalog.case_soft_delete_preserves_history",

	// T-04 / issue links (aligned with test/e2e/issue_links_test.go subtests)
	"TC-TMS-26": "e2e.issue.generic_link_model_and_validation",
	"TC-TMS-27": "e2e.issue.mn_links_idempotent_soft_unlink",
	"TC-TMS-28": "e2e.issue.cross_project_coverage",
	"TC-TMS-29": "e2e.issue.adapters_scopes_isolation",
	"TC-TMS-70": "e2e.mcp.issue_link_and_coverage_tools",

	// T-06 / runs
	"TC-TMS-30": "e2e.run.create_frozen_snapshot",
	"TC-TMS-31": "e2e.run.deprecated_after_creation_stays_in_snapshot",
	"TC-TMS-32": "e2e.run.submit_results_single_and_batch",
	"TC-TMS-33": "e2e.run.manual_and_ci_identical_history",
	"TC-TMS-34": "e2e.run.result_resubmit_last_write_wins",
	"TC-TMS-35": "e2e.run.result_for_case_outside_snapshot",
	"TC-TMS-36": "e2e.run.finish_and_late_results",

	// T-07 / ingest
	"TC-TMS-37": "e2e.ingest.junit_variants_mapping",
	"TC-TMS-38": "e2e.ingest.robot_output_xml",
	"TC-TMS-39": "e2e.ingest.unmapped_never_creates_cases",
	"TC-TMS-40": "e2e.ingest.duplicate_automation_key_worst_wins",
	"TC-TMS-41": "e2e.ingest.reingest_idempotent",
	"TC-TMS-42": "e2e.ingest.malformed_report_non_fatal",
	"TC-TMS-43": "e2e.ingest.oversize_and_xxe_rejected",

	// T-08 / visibility (planned)
	"TC-TMS-44": "e2e.visibility.run_summary_not_run",
	"TC-TMS-45": "e2e.visibility.history_branch_filter_limit",
	"TC-TMS-46": "e2e.visibility.failing_tests_latest",
	"TC-TMS-47": "e2e.visibility.flaky_window",

	// T-05 / search (aligned with test/e2e/search_test.go subtests)
	"TC-TMS-48": "e2e.search.ranking_and_isolation",
	"TC-TMS-49": "e2e.search.simple_tokenization",
	"TC-TMS-50": "e2e.search.substring_prefix_anti_collision",
	"TC-TMS-51": "e2e.search.facets_and_pagination",
	"TC-TMS-52": "e2e.search.read_your_writes_and_safety",

	// T-09 / MCP (planned)
	"TC-TMS-53": "e2e.mcp.initialize_and_list_tools",
	"TC-TMS-54": "e2e.mcp.tool_rest_parity",
	"TC-TMS-55": "e2e.mcp.scope_parity_ro_write_denied",
	"TC-TMS-56": "e2e.mcp.tenant_isolation_and_audit",
}

// ResolveAutomationKey picks the JUnit testcase name used with ingest key_rule=name.
// Priority: explicit log marker, leaf e2e.* name, TC-TMS catalog map, else pkg.TestName.
func ResolveAutomationKey(pkg, testName, output string) string {
	if key := extractDeclaredKey(output); key != "" {
		return key
	}
	leaf := testName
	if i := strings.LastIndexByte(testName, '/'); i >= 0 {
		leaf = testName[i+1:]
	}
	if e2eKeyRE.MatchString(leaf) {
		return leaf
	}
	if m := tcTMSCodeRE.FindStringSubmatch(testName); len(m) == 2 {
		if key, ok := tcTMSAutomationKeys[m[1]]; ok {
			return key
		}
	}
	return fallbackKey(pkg, testName)
}

func extractDeclaredKey(output string) string {
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		// t.Logf lines in go test -json are prefixed with "file:line: ".
		idx := strings.Index(line, AutomationKeyMarker)
		if idx < 0 {
			continue
		}
		key := strings.TrimSpace(line[idx+len(AutomationKeyMarker):])
		if key != "" {
			return key
		}
	}
	return ""
}

func fallbackKey(pkg, testName string) string {
	short := pkg
	if i := strings.LastIndexByte(pkg, '/'); i >= 0 {
		short = pkg[i+1:]
	}
	if short == "" {
		short = "unknown"
	}
	if testName == "" {
		return short
	}
	return short + "." + strings.ReplaceAll(testName, "/", ".")
}
