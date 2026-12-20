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
	// Multi-key expansion must not double-count suite/root elapsed (0.02+0.03).
	if !strings.Contains(xmlOut, `time="0.050"`) {
		t.Fatalf("expected root time 0.050 without multi-key double-count:\n%s", xmlOut)
	}
	if !strings.Contains(xmlOut, `<testsuite name="github.com/barzoj-co/verdict/test/e2e" tests="3" failures="0" errors="0" skipped="0" time="0.050"`) {
		t.Fatalf("expected suite time 0.050 without multi-key double-count:\n%s", xmlOut)
	}
}

func TestConvertPackageFailMaterializesFailure(t *testing.T) {
	t.Parallel()

	// Real go test -json shape: package-level output + Action=fail with Test=="".
	input := strings.Join([]string{
		`{"Time":"2026-01-01T00:00:00.000Z","Action":"start","Package":"github.com/barzoj-co/verdict/test/e2e"}`,
		`{"Time":"2026-01-01T00:00:00.010Z","Action":"output","Package":"github.com/barzoj-co/verdict/test/e2e","Output":"panic: setup failed before any test ran\n"}`,
		`{"Time":"2026-01-01T00:00:00.020Z","Action":"output","Package":"github.com/barzoj-co/verdict/test/e2e","Output":"\ngoroutine 1 [running]:\nmain.main()\n"}`,
		`{"Time":"2026-01-01T00:00:00.050Z","Action":"fail","Package":"github.com/barzoj-co/verdict/test/e2e","Elapsed":0.05}`,
	}, "\n") + "\n"

	var buf bytes.Buffer
	if err := Convert(strings.NewReader(input), &buf); err != nil {
		t.Fatal(err)
	}
	xmlOut := buf.String()
	if !strings.Contains(xmlOut, `name="e2e.ci.package_failure"`) {
		t.Fatalf("missing package failure case:\n%s", xmlOut)
	}
	if !strings.Contains(xmlOut, `failures="1"`) {
		t.Fatalf("expected failures=1:\n%s", xmlOut)
	}
	if !strings.Contains(xmlOut, "panic: setup failed") {
		t.Fatalf("expected captured package output in failure body:\n%s", xmlOut)
	}
	parsed, err := ingest.ParseJUnit(buf.Bytes(), ingest.KeyRuleName)
	if err != nil {
		t.Fatalf("ParseJUnit: %v\nxml:\n%s", err, xmlOut)
	}
	if len(parsed.Entries) != 1 || parsed.Entries[0].Status != "failed" {
		t.Fatalf("ingest package failure: %+v", parsed.Entries)
	}
	if parsed.Entries[0].AutomationKey != PackageFailureKey {
		t.Fatalf("automation key: %q", parsed.Entries[0].AutomationKey)
	}
}

func TestConvertBuildFailMaterializesFailure(t *testing.T) {
	t.Parallel()

	// Real go test -json build-fail / build-output NDJSON (no Test field).
	input := strings.Join([]string{
		`{"Time":"2026-01-01T00:00:00.000Z","Action":"build-output","Package":"github.com/barzoj-co/verdict/test/e2e","Output":"# github.com/barzoj-co/verdict/test/e2e\n"}`,
		`{"Time":"2026-01-01T00:00:00.001Z","Action":"build-output","Package":"github.com/barzoj-co/verdict/test/e2e","Output":"test/e2e/broken_test.go:10:2: undefined: MissingSymbol\n"}`,
		`{"Time":"2026-01-01T00:00:00.100Z","Action":"build-fail","Package":"github.com/barzoj-co/verdict/test/e2e","Elapsed":0.1}`,
	}, "\n") + "\n"

	var buf bytes.Buffer
	if err := Convert(strings.NewReader(input), &buf); err != nil {
		t.Fatal(err)
	}
	xmlOut := buf.String()
	if !strings.Contains(xmlOut, `name="e2e.ci.build_failure"`) {
		t.Fatalf("missing build failure case:\n%s", xmlOut)
	}
	if !strings.Contains(xmlOut, `failures="1"`) || strings.Contains(xmlOut, `tests="0"`) {
		t.Fatalf("build-fail must not emit empty green JUnit:\n%s", xmlOut)
	}
	if !strings.Contains(xmlOut, "undefined: MissingSymbol") {
		t.Fatalf("expected build-output in failure body:\n%s", xmlOut)
	}
	parsed, err := ingest.ParseJUnit(buf.Bytes(), ingest.KeyRuleName)
	if err != nil {
		t.Fatalf("ParseJUnit: %v\nxml:\n%s", err, xmlOut)
	}
	if len(parsed.Entries) != 1 || parsed.Entries[0].Status != "failed" {
		t.Fatalf("ingest build failure: %+v", parsed.Entries)
	}
	if parsed.Entries[0].AutomationKey != BuildFailureKey {
		t.Fatalf("automation key: %q", parsed.Entries[0].AutomationKey)
	}
}

func TestConvertSkipOnlyStream(t *testing.T) {
	t.Parallel()

	input := strings.Join([]string{
		`{"Action":"run","Package":"github.com/barzoj-co/verdict/test/e2e","Test":"TestOptional"}`,
		`{"Action":"output","Package":"github.com/barzoj-co/verdict/test/e2e","Test":"TestOptional","Output":"    skip_test.go:12: verdict:automation_key=e2e.ci.optional_feature\n"}`,
		`{"Action":"skip","Package":"github.com/barzoj-co/verdict/test/e2e","Test":"TestOptional","Elapsed":0.001}`,
		`{"Action":"pass","Package":"github.com/barzoj-co/verdict/test/e2e","Elapsed":0.002}`,
	}, "\n") + "\n"

	var buf bytes.Buffer
	if err := Convert(strings.NewReader(input), &buf); err != nil {
		t.Fatal(err)
	}
	xmlOut := buf.String()
	if !strings.Contains(xmlOut, `name="e2e.ci.optional_feature"`) {
		t.Fatalf("missing skipped case:\n%s", xmlOut)
	}
	if !strings.Contains(xmlOut, "<skipped") {
		t.Fatalf("expected skipped element:\n%s", xmlOut)
	}
	if strings.Contains(xmlOut, "<failure") || strings.Contains(xmlOut, `name="e2e.ci.package_failure"`) {
		t.Fatalf("skip-only stream must not invent package failures:\n%s", xmlOut)
	}
	if !strings.Contains(xmlOut, `failures="0"`) || !strings.Contains(xmlOut, `skipped="1"`) {
		t.Fatalf("expected failures=0 skipped=1:\n%s", xmlOut)
	}
	parsed, err := ingest.ParseJUnit(buf.Bytes(), ingest.KeyRuleName)
	if err != nil {
		t.Fatalf("ParseJUnit: %v\nxml:\n%s", err, xmlOut)
	}
	if len(parsed.Entries) != 1 || parsed.Entries[0].Status != "skipped" {
		t.Fatalf("ingest skip status: %+v", parsed.Entries)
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
	input := strings.Join([]string{
		`{"Action":"output","Package":"p","Test":"TestA","Output":"boom\n"}`,
		`{"Action":"build-output","Package":"p","Output":"undefined: MissingSymbol\n"}`,
	}, "\n") + "\n"
	var buf bytes.Buffer
	if err := PrintOutputs(strings.NewReader(input), &buf); err != nil {
		t.Fatal(err)
	}
	got := buf.String()
	if !strings.Contains(got, "boom\n") {
		t.Fatalf("missing output: %q", got)
	}
	if !strings.Contains(got, "undefined: MissingSymbol\n") {
		t.Fatalf("missing build-output: %q", got)
	}
}

func TestConvertEmptyStreamTestExitZero(t *testing.T) {
	t.Parallel()

	var buf bytes.Buffer
	if err := ConvertWithOptions(strings.NewReader(""), &buf, Options{TestExit: 0}); err != nil {
		t.Fatal(err)
	}
	xmlOut := buf.String()
	if !strings.Contains(xmlOut, `tests="0"`) || !strings.Contains(xmlOut, `failures="0"`) {
		t.Fatalf("empty stream with testExit=0 must be green empty:\n%s", xmlOut)
	}
	if strings.Contains(xmlOut, TestRunnerFailureKey) {
		t.Fatalf("must not invent runner failure when exit is 0:\n%s", xmlOut)
	}
}

func TestConvertEmptyStreamTestExitNonZero(t *testing.T) {
	t.Parallel()

	var buf bytes.Buffer
	opts := Options{TestExit: 2, Stderr: "fatal: tool crashed before emitting events\n"}
	if err := ConvertWithOptions(strings.NewReader(""), &buf, opts); err != nil {
		t.Fatal(err)
	}
	xmlOut := buf.String()
	if !strings.Contains(xmlOut, `name="e2e.ci.test_runner_failure"`) {
		t.Fatalf("missing synthetic runner failure:\n%s", xmlOut)
	}
	if !strings.Contains(xmlOut, `failures="1"`) {
		t.Fatalf("expected failures=1:\n%s", xmlOut)
	}
	if !strings.Contains(xmlOut, "go test exited with code 2") {
		t.Fatalf("expected exit message:\n%s", xmlOut)
	}
	if !strings.Contains(xmlOut, "tool crashed before emitting events") {
		t.Fatalf("expected stderr tail in failure body:\n%s", xmlOut)
	}
	parsed, err := ingest.ParseJUnit(buf.Bytes(), ingest.KeyRuleName)
	if err != nil {
		t.Fatalf("ParseJUnit: %v\nxml:\n%s", err, xmlOut)
	}
	if len(parsed.Entries) != 1 || parsed.Entries[0].Status != "failed" {
		t.Fatalf("ingest runner failure: %+v", parsed.Entries)
	}
	if parsed.Entries[0].AutomationKey != TestRunnerFailureKey {
		t.Fatalf("automation key: %q", parsed.Entries[0].AutomationKey)
	}
}

func TestConvertMalformedLinesDoNotHideRealFailure(t *testing.T) {
	t.Parallel()

	input := strings.Join([]string{
		`not json at all`,
		`{"Action":"run","Package":"github.com/barzoj-co/verdict/test/e2e","Test":"TestReal"}`,
		`{{{{broken`,
		`{"Action":"output","Package":"github.com/barzoj-co/verdict/test/e2e","Test":"TestReal","Output":"    real_test.go:10: verdict:automation_key=e2e.ci.real_failure\n"}`,
		`{"Action":"output","Package":"github.com/barzoj-co/verdict/test/e2e","Test":"TestReal","Output":"--- FAIL: TestReal (0.01s)\n"}`,
		`garbage line before fail event`,
		`{"Action":"fail","Package":"github.com/barzoj-co/verdict/test/e2e","Test":"TestReal","Elapsed":0.01}`,
		`{"Action":"fail","Package":"github.com/barzoj-co/verdict/test/e2e","Elapsed":0.02}`,
	}, "\n") + "\n"

	var buf bytes.Buffer
	if err := ConvertWithOptions(strings.NewReader(input), &buf, Options{TestExit: 1}); err != nil {
		t.Fatal(err)
	}
	xmlOut := buf.String()
	if !strings.Contains(xmlOut, `name="e2e.ci.real_failure"`) {
		t.Fatalf("malformed lines must not hide real failure:\n%s", xmlOut)
	}
	if !strings.Contains(xmlOut, "<failure") {
		t.Fatalf("expected failure element:\n%s", xmlOut)
	}
	if strings.Contains(xmlOut, TestRunnerFailureKey) {
		t.Fatalf("real failure already present; must not also invent runner failure:\n%s", xmlOut)
	}
	parsed, err := ingest.ParseJUnit(buf.Bytes(), ingest.KeyRuleName)
	if err != nil {
		t.Fatalf("ParseJUnit: %v\nxml:\n%s", err, xmlOut)
	}
	if len(parsed.Entries) != 1 || parsed.Entries[0].Status != "failed" {
		t.Fatalf("ingest real failure: %+v", parsed.Entries)
	}
	if parsed.Entries[0].AutomationKey != "e2e.ci.real_failure" {
		t.Fatalf("automation key: %q", parsed.Entries[0].AutomationKey)
	}
}
