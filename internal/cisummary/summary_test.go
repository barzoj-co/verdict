package cisummary_test

import (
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

func TestParseJUnitCounts(t *testing.T) {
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

func TestFormatMarkdown(t *testing.T) {
	s := cisummary.Combine(
		cisummary.JUnitCounts{Passed: 10, Failed: 1, Errors: 1, Skipped: 2, Total: 14},
		cisummary.IngestCounts{RunID: "abcd", UnmappedCount: 3, MatchedCount: 11, Finished: true},
	)
	md := cisummary.FormatMarkdown(s)
	if !strings.HasPrefix(md, cisummary.Marker) {
		t.Fatalf("missing marker: %s", md)
	}
	if strings.Contains(md, "http://") || strings.Contains(md, "https://") || strings.Contains(md, "Bearer") {
		t.Fatalf("summary leaked URL/token material: %s", md)
	}
	for _, want := range []string{"| 10 |", "| 2 |", "| 2 |", "| 3 |", "| 14 |", "`abcd`"} {
		if !strings.Contains(md, want) {
			t.Fatalf("missing %q in:\n%s", want, md)
		}
	}
	// Failed column should be failures+errors = 2
	if !strings.Contains(md, "| 10 | 2 | 2 | 3 | 14 |") {
		t.Fatalf("table row mismatch:\n%s", md)
	}
}
