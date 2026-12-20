package junitconv

import (
	"bytes"
	"strings"
	"testing"

	"github.com/barzoj-co/verdict/internal/ingest"
)

func TestResolveAutomationKeyPriority(t *testing.T) {
	t.Parallel()

	got := ResolveAutomationKey(
		"github.com/barzoj-co/verdict/test/e2e",
		"TestCIIngestJUnitRobotUnmappedAndLimits/TC-TMS-37_junit_variants_mapping",
		"    verdict:automation_key=e2e.custom.override\n",
	)
	if got != "e2e.custom.override" {
		t.Fatalf("declared marker: got %q", got)
	}

	// go test -json prefixes t.Logf with file:line:
	got = ResolveAutomationKey(
		"github.com/barzoj-co/verdict/test/e2e",
		"TestTenantStoreEnforcedIsolation",
		"    automation_key_test.go:15: verdict:automation_key=e2e.tenant.store_enforced_isolation\n",
	)
	if got != "e2e.tenant.store_enforced_isolation" {
		t.Fatalf("t.Logf-prefixed marker: got %q", got)
	}

	got = ResolveAutomationKey(
		"github.com/barzoj-co/verdict/test/e2e",
		"TestSearch/e2e.search.fts_ranking",
		"",
	)
	if got != "e2e.search.fts_ranking" {
		t.Fatalf("leaf e2e key: got %q", got)
	}

	got = ResolveAutomationKey(
		"github.com/barzoj-co/verdict/test/e2e",
		"TestCIIngestJUnitRobotUnmappedAndLimits/TC-TMS-37_junit_variants_mapping",
		"",
	)
	if got != "e2e.ingest.junit_variants_mapping" {
		t.Fatalf("TC-TMS map: got %q", got)
	}

	got = ResolveAutomationKey(
		"github.com/barzoj-co/verdict/test/e2e",
		"TestCrossTenantIsolationAndCompositeFK/cross_tenant_read_denied",
		"",
	)
	wantFallback := "e2e.TestCrossTenantIsolationAndCompositeFK.cross_tenant_read_denied"
	if got != wantFallback {
		t.Fatalf("fallback: got %q want %q", got, wantFallback)
	}
}

func TestConvertMapsLeafTCAndSkipsParents(t *testing.T) {
	t.Parallel()

	input := strings.Join([]string{
		`{"Action":"run","Package":"github.com/barzoj-co/verdict/test/e2e","Test":"TestCIIngestJUnitRobotUnmappedAndLimits"}`,
		`{"Action":"run","Package":"github.com/barzoj-co/verdict/test/e2e","Test":"TestCIIngestJUnitRobotUnmappedAndLimits/TC-TMS-37_junit_variants_mapping"}`,
		`{"Action":"output","Package":"github.com/barzoj-co/verdict/test/e2e","Test":"TestCIIngestJUnitRobotUnmappedAndLimits/TC-TMS-37_junit_variants_mapping","Output":"=== RUN   TestCIIngestJUnitRobotUnmappedAndLimits/TC-TMS-37_junit_variants_mapping\n"}`,
		`{"Action":"pass","Package":"github.com/barzoj-co/verdict/test/e2e","Test":"TestCIIngestJUnitRobotUnmappedAndLimits/TC-TMS-37_junit_variants_mapping","Elapsed":0.12}`,
		`{"Action":"run","Package":"github.com/barzoj-co/verdict/test/e2e","Test":"TestCIIngestJUnitRobotUnmappedAndLimits/helper_setup"}`,
		`{"Action":"pass","Package":"github.com/barzoj-co/verdict/test/e2e","Test":"TestCIIngestJUnitRobotUnmappedAndLimits/helper_setup","Elapsed":0.01}`,
		`{"Action":"pass","Package":"github.com/barzoj-co/verdict/test/e2e","Test":"TestCIIngestJUnitRobotUnmappedAndLimits","Elapsed":0.15}`,
		`{"Action":"run","Package":"github.com/barzoj-co/verdict/test/e2e","Test":"TestSearchFullTextFacets/e2e.search.fts_ranking"}`,
		`{"Action":"fail","Package":"github.com/barzoj-co/verdict/test/e2e","Test":"TestSearchFullTextFacets/e2e.search.fts_ranking","Elapsed":0.05}`,
		`{"Action":"output","Package":"github.com/barzoj-co/verdict/test/e2e","Test":"TestSearchFullTextFacets/e2e.search.fts_ranking","Output":"--- FAIL: TestSearchFullTextFacets/e2e.search.fts_ranking (0.05s)\n"}`,
	}, "\n") + "\n"

	var buf bytes.Buffer
	if err := Convert(strings.NewReader(input), &buf); err != nil {
		t.Fatal(err)
	}
	xmlOut := buf.String()
	if !strings.Contains(xmlOut, `name="e2e.ingest.junit_variants_mapping"`) {
		t.Fatalf("missing mapped key in XML:\n%s", xmlOut)
	}
	if !strings.Contains(xmlOut, `name="e2e.search.fts_ranking"`) {
		t.Fatalf("missing leaf e2e key in XML:\n%s", xmlOut)
	}
	if !strings.Contains(xmlOut, `name="e2e.TestCIIngestJUnitRobotUnmappedAndLimits.helper_setup"`) {
		t.Fatalf("missing fallback helper key in XML:\n%s", xmlOut)
	}
	// Parent TestCIIngest... is skipped unless it declares an automation_key.
	if strings.Contains(xmlOut, `name="e2e.TestCIIngestJUnitRobotUnmappedAndLimits"`) {
		t.Fatalf("parent testcase should not be emitted:\n%s", xmlOut)
	}
	if strings.Count(xmlOut, "<testcase ") != 3 {
		t.Fatalf("expected 3 leaf testcases, got XML:\n%s", xmlOut)
	}
	if !strings.Contains(xmlOut, "<failure") {
		t.Fatalf("expected failure element:\n%s", xmlOut)
	}

	// Round-trip through Verdict JUnit parser with key_rule=name.
	parsed, err := ingest.ParseJUnit(buf.Bytes(), ingest.KeyRuleName)
	if err != nil {
		t.Fatalf("ParseJUnit: %v\nxml:\n%s", err, xmlOut)
	}
	keys := map[string]string{}
	for _, e := range parsed.Entries {
		keys[e.AutomationKey] = e.Status
	}
	if keys["e2e.ingest.junit_variants_mapping"] != "passed" {
		t.Fatalf("ingest mapping: %+v", keys)
	}
	if keys["e2e.search.fts_ranking"] != "failed" {
		t.Fatalf("ingest failure status: %+v", keys)
	}
	if keys["e2e.TestCIIngestJUnitRobotUnmappedAndLimits.helper_setup"] != "passed" {
		t.Fatalf("ingest fallback: %+v", keys)
	}
}

func TestConvertDeclaredKeyOverridesMap(t *testing.T) {
	t.Parallel()

	input := `{"Action":"run","Package":"github.com/barzoj-co/verdict/test/e2e","Test":"TestX/TC-TMS-37_ignored"}
{"Action":"output","Package":"github.com/barzoj-co/verdict/test/e2e","Test":"TestX/TC-TMS-37_ignored","Output":"    keys_test.go:12: verdict:automation_key=e2e.ingest.from_log\n"}
{"Action":"pass","Package":"github.com/barzoj-co/verdict/test/e2e","Test":"TestX/TC-TMS-37_ignored","Elapsed":0.01}
`
	var buf bytes.Buffer
	if err := Convert(strings.NewReader(input), &buf); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), `name="e2e.ingest.from_log"`) {
		t.Fatalf("expected declared key:\n%s", buf.String())
	}
}

func TestResolveAutomationKeySearchAndIssueMaps(t *testing.T) {
	t.Parallel()

	cases := map[string]string{
		"TestSearchFullTextFacets/TC-TMS-48_ranking_and_isolation":              "e2e.search.ranking_and_isolation",
		"TestSearchFullTextFacets/TC-TMS-49_simple_tokenization":                "e2e.search.simple_tokenization",
		"TestSearchFullTextFacets/TC-TMS-50_substring_prefix_anti_collision":    "e2e.search.substring_prefix_anti_collision",
		"TestSearchFullTextFacets/TC-TMS-51_facets_and_pagination":              "e2e.search.facets_and_pagination",
		"TestSearchFullTextFacets/TC-TMS-52_read_your_writes_and_safety":        "e2e.search.read_your_writes_and_safety",
		"TestIssueLinksAndCoverage/TC-TMS-26_generic_link_model_and_validation": "e2e.issue.generic_link_model_and_validation",
		"TestIssueLinksAndCoverage/TC-TMS-27_mn_links_idempotent_soft_unlink":   "e2e.issue.mn_links_idempotent_soft_unlink",
		"TestIssueLinksAndCoverage/TC-TMS-28_cross_project_coverage":            "e2e.issue.cross_project_coverage",
		"TestIssueLinksAndCoverage/TC-TMS-29_adapters_scopes_isolation":         "e2e.issue.adapters_scopes_isolation",
	}
	for name, want := range cases {
		got := ResolveAutomationKey("github.com/barzoj-co/verdict/test/e2e", name, "")
		if got != want {
			t.Fatalf("%s: got %q want %q", name, got, want)
		}
	}
}
