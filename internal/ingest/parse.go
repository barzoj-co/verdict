// Package ingest parses CI report formats (JUnit XML, Robot Framework output.xml)
// without touching storage drivers.
package ingest

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
)

// DefaultMaxBytes is the default max report payload size (10 MiB).
const DefaultMaxBytes = 10 << 20

var (
	// ErrTooLarge indicates the payload exceeds the configured max size.
	ErrTooLarge = errors.New("ingest: payload too large")
	// ErrXXE indicates the payload contains a DTD / entity declaration.
	ErrXXE = errors.New("ingest: xml entity / DTD declarations are not allowed")
	// ErrMalformed indicates the XML could not be parsed as the requested format.
	ErrMalformed = errors.New("ingest: malformed report")
)

// KeyRule selects how a JUnit testcase maps to automation_key.
type KeyRule string

const (
	// KeyRuleClassnameName uses classname.name when classname is non-empty, else name.
	KeyRuleClassnameName KeyRule = "classname_name"
	// KeyRuleName always uses the testcase name attribute.
	KeyRuleName KeyRule = "name"
)

// Entry is one collapsed report entry before store mapping.
type Entry struct {
	AutomationKey   string
	RawName         string
	Status          string // passed|failed|skipped|error
	DurationMs      *int64
	ErrorMessage    *string
	Duplicate       bool
	OccurrenceCount int
}

// ParseIssue is a non-fatal parse warning (skipped entries, etc.).
type ParseIssue struct {
	Code    string
	Message string
}

// ParseResult is the grouped report payload ready for persistence.
type ParseResult struct {
	Entries  []Entry
	Warnings []ParseIssue
}

// RejectUnsafeXML returns ErrXXE when the payload declares a DTD or entity.
// Callers must invoke this before any XML decode so entities are never expanded.
func RejectUnsafeXML(payload []byte) error {
	upper := bytes.ToUpper(payload)
	if bytes.Contains(upper, []byte("<!DOCTYPE")) || bytes.Contains(upper, []byte("<!ENTITY")) {
		return ErrXXE
	}
	return nil
}

// CheckSize returns ErrTooLarge when n exceeds maxBytes (maxBytes <= 0 uses DefaultMaxBytes).
func CheckSize(n, maxBytes int64) error {
	limit := maxBytes
	if limit <= 0 {
		limit = DefaultMaxBytes
	}
	if n > limit {
		return ErrTooLarge
	}
	return nil
}

// ParseJUnit parses JUnit XML variants into grouped entries.
func ParseJUnit(payload []byte, rule KeyRule) (*ParseResult, error) {
	if err := RejectUnsafeXML(payload); err != nil {
		return nil, err
	}
	if rule == "" {
		rule = KeyRuleClassnameName
	}
	dec := xml.NewDecoder(bytes.NewReader(payload))
	dec.CharsetReader = charsetReader

	var root junitRoot
	if err := dec.Decode(&root); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrMalformed, err)
	}

	cases := collectJUnitCases(root)
	if len(cases) == 0 {
		return nil, fmt.Errorf("%w: no testcase elements found", ErrMalformed)
	}

	out := &ParseResult{}
	raw := make([]Entry, 0, len(cases))
	for i, tc := range cases {
		name := strings.TrimSpace(tc.Name)
		if name == "" {
			out.Warnings = append(out.Warnings, ParseIssue{
				Code:    "missing_name",
				Message: fmt.Sprintf("testcase at index %d missing name; skipped", i),
			})
			continue
		}
		key := junitAutomationKey(tc.Classname, name, rule)
		if key == "" {
			out.Warnings = append(out.Warnings, ParseIssue{
				Code:    "empty_automation_key",
				Message: fmt.Sprintf("testcase %q produced empty automation_key; skipped", name),
			})
			continue
		}
		st, msg := junitStatus(tc)
		var dur *int64
		if tc.Time != "" {
			if ms, ok := secondsToMs(tc.Time); ok {
				dur = &ms
			}
		}
		raw = append(raw, Entry{
			AutomationKey:   key,
			RawName:         name,
			Status:          st,
			DurationMs:      dur,
			ErrorMessage:    msg,
			OccurrenceCount: 1,
		})
	}
	out.Entries = CollapseDuplicates(raw)
	return out, nil
}

// ParseRobot parses Robot Framework output.xml into grouped entries.
func ParseRobot(payload []byte) (*ParseResult, error) {
	if err := RejectUnsafeXML(payload); err != nil {
		return nil, err
	}
	dec := xml.NewDecoder(bytes.NewReader(payload))
	dec.CharsetReader = charsetReader

	var root robotRoot
	if err := dec.Decode(&root); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrMalformed, err)
	}
	if !strings.EqualFold(root.XMLName.Local, "robot") {
		return nil, fmt.Errorf("%w: root element must be robot", ErrMalformed)
	}

	out := &ParseResult{}
	raw := make([]Entry, 0, 64)
	var walk func(suite robotSuite, prefix []string)
	walk = func(suite robotSuite, prefix []string) {
		name := strings.TrimSpace(suite.Name)
		next := prefix
		if name != "" {
			next = append(append([]string{}, prefix...), name)
		}
		for _, child := range suite.Suites {
			walk(child, next)
		}
		for i, test := range suite.Tests {
			tname := strings.TrimSpace(test.Name)
			if tname == "" {
				out.Warnings = append(out.Warnings, ParseIssue{
					Code:    "missing_name",
					Message: fmt.Sprintf("robot test at suite %q index %d missing name; skipped", name, i),
				})
				continue
			}
			parts := append(append([]string{}, next...), tname)
			key := strings.Join(parts, ".")
			st, msg, dur := robotStatus(test.Status)
			raw = append(raw, Entry{
				AutomationKey:   key,
				RawName:         tname,
				Status:          st,
				DurationMs:      dur,
				ErrorMessage:    msg,
				OccurrenceCount: 1,
			})
		}
	}
	for _, s := range root.Suites {
		walk(s, nil)
	}
	if len(raw) == 0 && len(out.Warnings) == 0 {
		return nil, fmt.Errorf("%w: no test elements found", ErrMalformed)
	}
	out.Entries = CollapseDuplicates(raw)
	return out, nil
}

// CollapseDuplicates groups by automation_key; worst status wins; marks duplicates.
func CollapseDuplicates(entries []Entry) []Entry {
	if len(entries) == 0 {
		return nil
	}
	order := make([]string, 0, len(entries))
	grouped := map[string]*Entry{}
	counts := map[string]int{}
	for _, e := range entries {
		counts[e.AutomationKey]++
		cur, ok := grouped[e.AutomationKey]
		if !ok {
			cp := e
			cp.OccurrenceCount = 1
			cp.Duplicate = false
			grouped[e.AutomationKey] = &cp
			order = append(order, e.AutomationKey)
			continue
		}
		if statusSeverity(e.Status) > statusSeverity(cur.Status) {
			cur.Status = e.Status
			cur.ErrorMessage = e.ErrorMessage
			cur.DurationMs = e.DurationMs
			cur.RawName = e.RawName
		}
	}
	out := make([]Entry, 0, len(order))
	for _, key := range order {
		e := *grouped[key]
		n := counts[key]
		e.OccurrenceCount = n
		e.Duplicate = n > 1
		out = append(out, e)
	}
	return out
}

func statusSeverity(st string) int {
	switch st {
	case "error":
		return 5
	case "failed":
		return 4
	case "blocked":
		return 3
	case "skipped":
		return 2
	case "passed":
		return 1
	default:
		return 0
	}
}

func junitAutomationKey(classname, name string, rule KeyRule) string {
	classname = strings.TrimSpace(classname)
	name = strings.TrimSpace(name)
	switch rule {
	case KeyRuleName:
		return name
	default:
		if classname != "" {
			return classname + "." + name
		}
		return name
	}
}

func junitStatus(tc junitTestCase) (string, *string) {
	if tc.Error != nil {
		return "error", junitMessage(tc.Error.Message, tc.Error.Body)
	}
	if tc.Failure != nil {
		return "failed", junitMessage(tc.Failure.Message, tc.Failure.Body)
	}
	if tc.Skipped != nil {
		return "skipped", junitMessage(tc.Skipped.Message, tc.Skipped.Body)
	}
	return "passed", nil
}

func junitMessage(msg, body string) *string {
	msg = strings.TrimSpace(msg)
	body = strings.TrimSpace(body)
	switch {
	case msg != "" && body != "":
		s := msg + "\n" + body
		return &s
	case msg != "":
		return &msg
	case body != "":
		return &body
	default:
		return nil
	}
}

func robotStatus(st robotStatusEl) (string, *string, *int64) {
	status := strings.ToUpper(strings.TrimSpace(st.Status))
	mapped := "failed"
	switch status {
	case "PASS":
		mapped = "passed"
	case "FAIL":
		mapped = "failed"
	case "SKIP", "NOT_RUN":
		mapped = "skipped"
	}
	var msg *string
	text := strings.TrimSpace(st.Text)
	if text != "" {
		msg = &text
	}
	// Prefer modern elapsed (seconds); fall back to legacy elapsedtime (ms).
	// Leave duration unset when neither attribute yields a usable value.
	var dur *int64
	if ms, ok := robotDurationMs(st.Elapsed, st.ElapsedTime); ok {
		dur = &ms
	}
	return mapped, msg, dur
}

func robotDurationMs(elapsed, elapsedTime string) (int64, bool) {
	if ms, ok := secondsToMs(elapsed); ok {
		return ms, true
	}
	return millisAttrToMs(elapsedTime)
}

func secondsToMs(raw string) (int64, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, false
	}
	// Accept plain float seconds (JUnit) or Robot elapsed like "1.234".
	// ParseFloat rejects partial junk ("1.5 junk"); also reject NaN/Inf/overflow
	// so callers can fall back to legacy elapsedtime instead of storing MinInt64.
	f, err := strconv.ParseFloat(raw, 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, false
	}
	if f < 0 {
		f = 0
	}
	ms := f * 1000
	// float64(MaxInt64) rounds up to 2^63, so >= rejects any value that would
	// overflow int64 (including MaxInt64 itself, which is fine for durations).
	if math.IsInf(ms, 0) || ms >= float64(math.MaxInt64) {
		return 0, false
	}
	return int64(ms), true
}

// millisAttrToMs parses legacy Robot Framework elapsedtime (integer milliseconds).
func millisAttrToMs(raw string) (int64, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, false
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return 0, false
	}
	if n < 0 {
		n = 0
	}
	return n, true
}

func charsetReader(charset string, input io.Reader) (io.Reader, error) {
	// Ingest XML arrives as a JSON string, so the decoder already holds UTF-8
	// bytes regardless of any encoding= declaration in the XML prologue.
	// Accept declared charsets as a passthrough rather than rejecting them.
	_ = charset
	return input, nil
}

// --- JUnit XML shapes (testsuites or root testsuite) ---

type junitRoot struct {
	XMLName    xml.Name
	TestSuites []junitSuite    `xml:"testsuite"`
	TestCases  []junitTestCase `xml:"testcase"`
}

type junitSuite struct {
	TestSuites []junitSuite    `xml:"testsuite"`
	TestCases  []junitTestCase `xml:"testcase"`
}

type junitTestCase struct {
	Name      string       `xml:"name,attr"`
	Classname string       `xml:"classname,attr"`
	Time      string       `xml:"time,attr"`
	Failure   *junitDetail `xml:"failure"`
	Error     *junitDetail `xml:"error"`
	Skipped   *junitDetail `xml:"skipped"`
}

type junitDetail struct {
	Message string `xml:"message,attr"`
	Body    string `xml:",chardata"`
}

func collectJUnitCases(root junitRoot) []junitTestCase {
	var out []junitTestCase
	var walkSuite func(junitSuite)
	walkSuite = func(s junitSuite) {
		out = append(out, s.TestCases...)
		for _, child := range s.TestSuites {
			walkSuite(child)
		}
	}
	local := strings.ToLower(root.XMLName.Local)
	switch local {
	case "testsuites":
		for _, s := range root.TestSuites {
			walkSuite(s)
		}
	case "testsuite":
		// Root is a single suite: attributes land on root via nested decode.
		out = append(out, root.TestCases...)
		for _, s := range root.TestSuites {
			walkSuite(s)
		}
	default:
		// Fall back: collect whatever we found.
		out = append(out, root.TestCases...)
		for _, s := range root.TestSuites {
			walkSuite(s)
		}
	}
	return out
}

// --- Robot Framework output.xml ---

type robotRoot struct {
	XMLName xml.Name     `xml:"robot"`
	Suites  []robotSuite `xml:"suite"`
}

type robotSuite struct {
	Name   string       `xml:"name,attr"`
	Suites []robotSuite `xml:"suite"`
	Tests  []robotTest  `xml:"test"`
}

type robotTest struct {
	Name   string        `xml:"name,attr"`
	Status robotStatusEl `xml:"status"`
}

type robotStatusEl struct {
	Status      string `xml:"status,attr"`
	Start       string `xml:"starttime,attr"`
	End         string `xml:"endtime,attr"`
	Elapsed     string `xml:"elapsed,attr"`     // modern RF: seconds (float)
	ElapsedTime string `xml:"elapsedtime,attr"` // legacy RF: milliseconds (int)
	Text        string `xml:",chardata"`
}
