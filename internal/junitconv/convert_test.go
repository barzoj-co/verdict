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
		"TestSearch/TC-TMS-50_substring_prefix_anti_collision",
		"    search_test.go:170: verdict:automation_key=e2e.search.mixed_en_ru_issue_key_partial_key\n",
	)
	if got != "e2e.search.mixed_en_ru_issue_key_partial_key" {
		t.Fatalf("file:line marker: got %q", got)
	}

	got = ResolveAutomationKey(
		"github.com/barzoj-co/verdict/test/e2e",
		"TestCIIngestJUnitRobotUnmappedAndLimits/TC-TMS-37_junit_variants_mapping",
		"",
	)
	wantUnmapped := "e2e.TestCIIngestJUnitRobotUnmappedAndLimits.TC-TMS-37_junit_variants_mapping"
	if got != wantUnmapped {
		t.Fatalf("TC-TMS name without marker must not use catalog number map: got %q", got)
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
		`{"Action":"output","Package":"github.com/barzoj-co/verdict/test/e2e","Test":"TestCIIngestJUnitRobotUnmappedAndLimits/TC-TMS-37_junit_variants_mapping","Output":"    ingest_test.go:107: verdict:automation_key=e2e.ingest.junit_variants_mapping\n"}`,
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

func TestConvertDeclaredKeyFromGoTestLogPrefix(t *testing.T) {
	t.Parallel()

	input := `{"Action":"run","Package":"github.com/barzoj-co/verdict/test/e2e","Test":"TestX"}
{"Action":"run","Package":"github.com/barzoj-co/verdict/test/e2e","Test":"TestX/child"}
{"Action":"output","Package":"github.com/barzoj-co/verdict/test/e2e","Test":"TestX","Output":"    domain_schema_test.go:53: verdict:automation_key=e2e.tenant.store_enforced_isolation\n"}
{"Action":"pass","Package":"github.com/barzoj-co/verdict/test/e2e","Test":"TestX/child","Elapsed":0.01}
{"Action":"pass","Package":"github.com/barzoj-co/verdict/test/e2e","Test":"TestX","Elapsed":0.02}
{"Action":"output","Package":"github.com/barzoj-co/verdict/test/e2e","Test":"TestMulti","Output":"    search_test.go:277: verdict:automation_key=e2e.search.read_your_writes\n"}
{"Action":"output","Package":"github.com/barzoj-co/verdict/test/e2e","Test":"TestMulti","Output":"    search_test.go:322: verdict:automation_key=e2e.search.special_characters_safe\n"}
{"Action":"pass","Package":"github.com/barzoj-co/verdict/test/e2e","Test":"TestMulti","Elapsed":0.03}
`
	var buf bytes.Buffer
	if err := Convert(strings.NewReader(input), &buf); err != nil {
		t.Fatal(err)
	}
	xmlOut := buf.String()
	if !strings.Contains(xmlOut, `name="e2e.tenant.store_enforced_isolation"`) {
		t.Fatalf("expected parent marker key:\n%s", xmlOut)
	}
	if strings.Contains(xmlOut, `name="e2e.TestX.child"`) {
		t.Fatalf("helper child under declared parent should be omitted:\n%s", xmlOut)
	}
	if !strings.Contains(xmlOut, `name="e2e.search.read_your_writes"`) || !strings.Contains(xmlOut, `name="e2e.search.special_characters_safe"`) {
		t.Fatalf("expected both declared keys:\n%s", xmlOut)
	}
}

func TestConvertRacePassEventIsFailure(t *testing.T) {
	t.Parallel()

	// go test -json -race emits DATA RACE on the test Output and may still
	// report Action=pass for that test (package-level Action=fail).
	input := `{"Action":"run","Package":"github.com/barzoj-co/verdict/test/e2e","Test":"TestRace"}
{"Action":"output","Package":"github.com/barzoj-co/verdict/test/e2e","Test":"TestRace","Output":"WARNING: DATA RACE\n"}
{"Action":"pass","Package":"github.com/barzoj-co/verdict/test/e2e","Test":"TestRace","Elapsed":0.01}
{"Action":"fail","Package":"github.com/barzoj-co/verdict/test/e2e","Elapsed":0.02}
`
	var buf bytes.Buffer
	if err := Convert(strings.NewReader(input), &buf); err != nil {
		t.Fatal(err)
	}
	xmlOut := buf.String()
	if !strings.Contains(xmlOut, `name="e2e.TestRace"`) {
		t.Fatalf("missing race testcase:\n%s", xmlOut)
	}
	if !strings.Contains(xmlOut, "<failure") {
		t.Fatalf("race pass event must become a JUnit failure:\n%s", xmlOut)
	}
	parsed, err := ingest.ParseJUnit(buf.Bytes(), ingest.KeyRuleName)
	if err != nil {
		t.Fatalf("ParseJUnit: %v\nxml:\n%s", err, xmlOut)
	}
	if len(parsed.Entries) != 1 || parsed.Entries[0].Status != "failed" {
		t.Fatalf("ingest race status: %+v", parsed.Entries)
	}
}

func TestPrintOutputs(t *testing.T) {
	t.Parallel()
	input := `{"Action":"output","Package":"p","Test":"TestA","Output":"boom\n"}` + "\n"
	var buf bytes.Buffer
	if err := PrintOutputs(strings.NewReader(input), &buf); err != nil {
		t.Fatal(err)
	}
	if buf.String() != "boom\n" {
		t.Fatalf("got %q", buf.String())
	}
}
