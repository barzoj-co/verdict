// Package cisummary formats a non-blocking Verdict CI PR summary from ingest JSON
// and JUnit XML. It never embeds API URLs or tokens.
package cisummary

import (
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"strings"
	"unicode"
)

// Marker is the HTML comment used for idempotent PR comment create-or-update.
const Marker = "<!-- verdict-ci-summary -->"

// IngestCounts are the fields we surface from IngestReportResponse (+ JUnit).
type IngestCounts struct {
	RunID          string `json:"run_id"`
	MatchedCount   int    `json:"matched_count"`
	UnmappedCount  int    `json:"unmapped_count"`
	UnchangedCount int    `json:"unchanged_count"`
	Finished       bool   `json:"finished"`
}

// JUnitCounts are status tallies from a JUnit document.
type JUnitCounts struct {
	Passed  int
	Failed  int
	Errors  int
	Skipped int
	Total   int
}

// Summary is the combined table model for the PR comment.
type Summary struct {
	Passed   int
	Failed   int
	Skipped  int
	Unmapped int
	Total    int
	RunID    string
	Matched  int
	Finished bool
}

type junitSuites struct {
	XMLName  xml.Name     `xml:"testsuites"`
	Tests    int          `xml:"tests,attr"`
	Failures int          `xml:"failures,attr"`
	Errors   int          `xml:"errors,attr"`
	Skipped  int          `xml:"skipped,attr"`
	Suites   []junitSuite `xml:"testsuite"`
}

type junitSuite struct {
	Tests    int         `xml:"tests,attr"`
	Failures int         `xml:"failures,attr"`
	Errors   int         `xml:"errors,attr"`
	Skipped  int         `xml:"skipped,attr"`
	Cases    []junitCase `xml:"testcase"`
}

type junitCase struct {
	Failure *struct{} `xml:"failure"`
	Error   *struct{} `xml:"error"`
	Skipped *struct{} `xml:"skipped"`
}

// ParseIngestJSON decodes an ingest API response body into counts.
func ParseIngestJSON(r io.Reader) (IngestCounts, error) {
	var raw map[string]any
	dec := json.NewDecoder(r)
	dec.UseNumber()
	if err := dec.Decode(&raw); err != nil {
		return IngestCounts{}, fmt.Errorf("ingest json: %w", err)
	}
	out := IngestCounts{
		MatchedCount:   intFrom(raw["matched_count"]),
		UnmappedCount:  intFrom(raw["unmapped_count"]),
		UnchangedCount: intFrom(raw["unchanged_count"]),
		Finished:       boolFrom(raw["finished"]),
	}
	if v, ok := raw["run_id"]; ok && v != nil {
		out.RunID = fmt.Sprint(v)
	}
	return out, nil
}

// ParseJUnitCounts tallies testcase outcomes from JUnit XML.
func ParseJUnitCounts(r io.Reader) (JUnitCounts, error) {
	raw, err := io.ReadAll(r)
	if err != nil {
		return JUnitCounts{}, err
	}
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		return JUnitCounts{}, fmt.Errorf("empty junit xml")
	}

	// Prefer walking testcase elements for accurate status counts.
	var suites junitSuites
	if err := xml.Unmarshal(raw, &suites); err != nil {
		// Some emitters use a bare <testsuite> root.
		var one junitSuite
		if err2 := xml.Unmarshal(raw, &one); err2 != nil {
			return JUnitCounts{}, fmt.Errorf("junit xml: %w", err)
		}
		suites.Suites = []junitSuite{one}
		suites.Tests = one.Tests
		suites.Failures = one.Failures
		suites.Errors = one.Errors
		suites.Skipped = one.Skipped
	}

	var c JUnitCounts
	cases := 0
	for _, s := range suites.Suites {
		for _, tc := range s.Cases {
			cases++
			switch {
			case tc.Error != nil:
				c.Errors++
			case tc.Failure != nil:
				c.Failed++
			case tc.Skipped != nil:
				c.Skipped++
			default:
				c.Passed++
			}
		}
	}
	if cases == 0 {
		// Fall back to suite attributes when no testcase children were decoded.
		c.Total = suites.Tests
		c.Failed = suites.Failures
		c.Errors = suites.Errors
		c.Skipped = suites.Skipped
		for _, s := range suites.Suites {
			if suites.Tests == 0 {
				c.Total += s.Tests
				c.Failed += s.Failures
				c.Errors += s.Errors
				c.Skipped += s.Skipped
			}
		}
		c.Passed = c.Total - c.Failed - c.Errors - c.Skipped
		if c.Passed < 0 {
			c.Passed = 0
		}
		return c, nil
	}
	c.Total = cases
	return c, nil
}

// Combine merges JUnit status tallies with ingest unmapped/run metadata.
// Failed in the PR table includes JUnit failures and errors.
func Combine(j JUnitCounts, in IngestCounts) Summary {
	total := j.Total
	if total == 0 && (in.MatchedCount > 0 || in.UnmappedCount > 0) {
		total = in.MatchedCount + in.UnmappedCount
	}
	return Summary{
		Passed:   j.Passed,
		Failed:   j.Failed + j.Errors,
		Skipped:  j.Skipped,
		Unmapped: in.UnmappedCount,
		Total:    total,
		RunID:    in.RunID,
		Matched:  in.MatchedCount,
		Finished: in.Finished,
	}
}

// FormatMarkdown renders an idempotent PR comment body (marker + table).
// Never includes API URLs or tokens.
func FormatMarkdown(s Summary) string {
	runID := sanitizeMarkdownCell(s.RunID)
	if runID == "" {
		runID = "—"
	}
	var b strings.Builder
	b.WriteString(Marker)
	b.WriteByte('\n')
	b.WriteString("## Verdict CI summary\n\n")
	b.WriteString("| Passed | Failed | Skipped | Unmapped | Total | Run ID |\n")
	b.WriteString("|---:|---:|---:|---:|---:|---|\n")
	fmt.Fprintf(&b, "| %d | %d | %d | %d | %d | `%s` |\n",
		s.Passed, s.Failed, s.Skipped, s.Unmapped, s.Total, runID)
	b.WriteString("\n_Non-blocking dogfooding ingest (`non_fatal=true`). Counts come from E2E JUnit + ingest response; no secret URLs._\n")
	return b.String()
}

// sanitizeMarkdownCell strips characters that would break a Markdown table cell
// or nested backticks when a run_id is rendered.
func sanitizeMarkdownCell(s string) string {
	if s == "" {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case r == '`' || r == '|' || r == '\n' || r == '\r':
			continue
		case unicode.IsControl(r):
			continue
		default:
			b.WriteRune(r)
		}
	}
	return strings.TrimSpace(b.String())
}

func intFrom(v any) int {
	switch x := v.(type) {
	case nil:
		return 0
	case json.Number:
		if n, err := x.Int64(); err == nil {
			return int(n)
		}
		if f, err := x.Float64(); err == nil {
			return int(f)
		}
		return 0
	case float64:
		return int(x)
	case int:
		return x
	case int32:
		return int(x)
	case int64:
		return int(x)
	default:
		var n int
		_, _ = fmt.Sscan(fmt.Sprint(x), &n)
		return n
	}
}

func boolFrom(v any) bool {
	switch x := v.(type) {
	case bool:
		return x
	default:
		return false
	}
}
