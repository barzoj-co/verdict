package cisummary_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/barzoj-co/verdict/internal/cisummary"
)

func TestParseIngestJSON(t *testing.T) {
	raw := `{
		"run_id": "11111111-2222-3333-4444-555555555555",
		"matched_count": 60,
		"unmapped_count": 5,
		"unchanged_count": 2,
		"finished": true
	}`
	got, err := cisummary.ParseIngestJSON(strings.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	if got.RunID != "11111111-2222-3333-4444-555555555555" {
		t.Fatalf("run_id: %q", got.RunID)
	}
	if got.MatchedCount != 60 || got.UnmappedCount != 5 || got.UnchangedCount != 2 || !got.Finished {
		t.Fatalf("counts: %+v", got)
	}
}

func TestParseIngestJSONMalformed(t *testing.T) {
	_, err := cisummary.ParseIngestJSON(strings.NewReader(`{not-json`))
	if err == nil {
		t.Fatal("expected error")
	}
}

func TestParseJUnitCountsTestsuites(t *testing.T) {
	xml := `<?xml version="1.0"?>
<testsuites tests="4" failures="1" errors="1" skipped="1">
  <testsuite name="e2e" tests="4" failures="1" errors="1" skipped="1">
    <testcase classname="e2e" name="e2e.a" time="0.1"/>
    <testcase classname="e2e" name="e2e.b" time="0.1"><failure message="boom">x</failure></testcase>
    <testcase classname="e2e" name="e2e.c" time="0.1"><error message="err">y</error></testcase>
    <testcase classname="e2e" name="e2e.d" time="0.1"><skipped/></testcase>
  </testsuite>
</testsuites>`
	got, err := cisummary.ParseJUnitCounts(strings.NewReader(xml))
	if err != nil {
		t.Fatal(err)
	}
	if got.Passed != 1 || got.Failed != 1 || got.Errors != 1 || got.Skipped != 1 || got.Total != 4 {
		t.Fatalf("junit counts: %+v", got)
	}
}

func TestParseJUnitCountsBareTestsuite(t *testing.T) {
	xml := `<testsuite name="e2e" tests="2" failures="0" errors="0" skipped="0">
  <testcase classname="e2e" name="e2e.a"/>
  <testcase classname="e2e" name="e2e.b"/>
</testsuite>`
	got, err := cisummary.ParseJUnitCounts(strings.NewReader(xml))
	if err != nil {
		t.Fatal(err)
	}
	if got.Passed != 2 || got.Total != 2 || got.Failed != 0 {
		t.Fatalf("bare testsuite: %+v", got)
	}
}

func TestParseJUnitCountsAttributeFallback(t *testing.T) {
	// No <testcase> children — fall back to suite attributes.
	xml := `<testsuites tests="10" failures="2" errors="1" skipped="3">
  <testsuite name="empty" tests="10" failures="2" errors="1" skipped="3"/>
</testsuites>`
	got, err := cisummary.ParseJUnitCounts(strings.NewReader(xml))
	if err != nil {
		t.Fatal(err)
	}
	if got.Total != 10 || got.Failed != 2 || got.Errors != 1 || got.Skipped != 3 || got.Passed != 4 {
		t.Fatalf("attr fallback: %+v", got)
	}
}

func TestParseJUnitCountsEmptyAndMalformed(t *testing.T) {
	if _, err := cisummary.ParseJUnitCounts(strings.NewReader("")); err == nil {
		t.Fatal("expected empty xml error")
	}
	if _, err := cisummary.ParseJUnitCounts(strings.NewReader(`<notjunit>`)); err == nil {
		t.Fatal("expected malformed xml error")
	}
}

func TestCombineZeroAndNonZeroTotal(t *testing.T) {
	zero := cisummary.Combine(
		cisummary.JUnitCounts{},
		cisummary.IngestCounts{MatchedCount: 7, UnmappedCount: 3, RunID: "r1"},
	)
	if zero.Total != 10 || zero.Unmapped != 3 || zero.Matched != 7 || zero.RunID != "r1" {
		t.Fatalf("zero-total path: %+v", zero)
	}

	nonzero := cisummary.Combine(
		cisummary.JUnitCounts{Passed: 5, Failed: 1, Errors: 1, Skipped: 1, Total: 8},
		cisummary.IngestCounts{MatchedCount: 99, UnmappedCount: 2, RunID: "r2", Finished: true},
	)
	if nonzero.Total != 8 || nonzero.Failed != 2 || nonzero.Unmapped != 2 || !nonzero.Finished {
		t.Fatalf("non-zero path: %+v", nonzero)
	}
}

func TestFormatMarkdownSanitizesRunID(t *testing.T) {
	s := cisummary.Combine(
		cisummary.JUnitCounts{Passed: 10, Failed: 1, Errors: 1, Skipped: 2, Total: 14},
		cisummary.IngestCounts{RunID: "ab`cd|ef\ngh", UnmappedCount: 3, MatchedCount: 11, Finished: true},
	)
	md := cisummary.FormatMarkdown(s)
	if !strings.HasPrefix(md, cisummary.Marker) {
		t.Fatalf("missing marker: %s", md)
	}
	if strings.Contains(md, "http://") || strings.Contains(md, "https://") || strings.Contains(md, "Bearer") {
		t.Fatalf("summary leaked URL/token material: %s", md)
	}
	if strings.Contains(md, "ab`cd") || strings.Contains(md, "|ef") || strings.Contains(md, "ef\n") {
		t.Fatalf("run_id sanitization failed:\n%s", md)
	}
	if !strings.Contains(md, "`abcdefgh`") {
		t.Fatalf("expected sanitized run_id in:\n%s", md)
	}
	if !strings.Contains(md, "| 10 | 2 | 2 | 3 | 14 |") {
		t.Fatalf("table row mismatch:\n%s", md)
	}

	empty := cisummary.FormatMarkdown(cisummary.Summary{})
	if !strings.Contains(empty, "`—`") {
		t.Fatalf("empty run_id should render em dash:\n%s", empty)
	}
}

func TestIntFromViaParseIngestJSON(t *testing.T) {
	// Exercise intFrom branches through ParseIngestJSON (UseNumber → json.Number)
	// and a second decode path with raw float/string-ish values via map rebuild.
	raw := `{"run_id":"x","matched_count":1.0,"unmapped_count":"2","unchanged_count":3,"finished":false}`
	got, err := cisummary.ParseIngestJSON(strings.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	if got.MatchedCount != 1 || got.UnmappedCount != 2 || got.UnchangedCount != 3 {
		t.Fatalf("intFrom via json: %+v", got)
	}

	// Directly cover float64 / int / string / invalid via a crafted JSON number-less object
	// by round-tripping through encoding/json without UseNumber (float64).
	payload := map[string]any{
		"matched_count":   float64(4),
		"unmapped_count":  5,
		"unchanged_count": "nope",
		"finished":        true,
		"run_id":          "y",
	}
	b, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	got2, err := cisummary.ParseIngestJSON(strings.NewReader(string(b)))
	if err != nil {
		t.Fatal(err)
	}
	if got2.MatchedCount != 4 || got2.UnmappedCount != 5 || got2.UnchangedCount != 0 {
		t.Fatalf("intFrom float/int/invalid: %+v", got2)
	}
}
