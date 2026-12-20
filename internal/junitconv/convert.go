// Package junitconv converts `go test -json` streams into JUnit XML suitable
// for Verdict CI ingest with key_rule=name (testcase name = automation_key).
package junitconv

import (
	"bufio"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"
)

const dataRaceMarker = "DATA RACE"

// Event is one line from `go test -json`.
type Event struct {
	Time    time.Time
	Action  string
	Package string
	Test    string
	Output  string
	Elapsed float64 // seconds
}

type testNode struct {
	pkg     string
	name    string
	output  strings.Builder
	elapsed float64
	status  string // pass|fail|skip
	seen    bool
}

// Suites is the JUnit document root.
type Suites struct {
	XMLName  xml.Name `xml:"testsuites"`
	Tests    int      `xml:"tests,attr"`
	Failures int      `xml:"failures,attr"`
	Errors   int      `xml:"errors,attr"`
	Skipped  int      `xml:"skipped,attr"`
	Time     string   `xml:"time,attr"`
	Suites   []Suite  `xml:"testsuite"`
}

// Suite groups testcases by Go package.
type Suite struct {
	Name     string `xml:"name,attr"`
	Tests    int    `xml:"tests,attr"`
	Failures int    `xml:"failures,attr"`
	Errors   int    `xml:"errors,attr"`
	Skipped  int    `xml:"skipped,attr"`
	Time     string `xml:"time,attr"`
	Cases    []Case `xml:"testcase"`
}

// Case is one JUnit testcase. Name is the Verdict automation_key when known.
type Case struct {
	Classname string   `xml:"classname,attr"`
	Name      string   `xml:"name,attr"`
	Time      string   `xml:"time,attr"`
	Failure   *Failure `xml:"failure,omitempty"`
	Error     *Failure `xml:"error,omitempty"`
	Skipped   *Skipped `xml:"skipped,omitempty"`
}

// Failure holds failure/error detail.
type Failure struct {
	Message string `xml:"message,attr"`
	Body    string `xml:",chardata"`
}

// Skipped marks a skipped testcase.
type Skipped struct {
	Message string `xml:"message,attr,omitempty"`
}

// Convert reads a go test -json NDJSON stream and writes JUnit XML.
func Convert(r io.Reader, w io.Writer) error {
	nodes := map[string]*testNode{}
	parents := map[string]struct{}{}
	scanner := bufio.NewScanner(r)
	// go test output lines can be large (stack traces).
	scanner.Buffer(make([]byte, 0, 64*1024), 10*1024*1024)

	for scanner.Scan() {
		line := scanner.Bytes()
		if len(strings.TrimSpace(string(line))) == 0 {
			continue
		}
		var ev Event
		if err := json.Unmarshal(line, &ev); err != nil {
			continue // ignore non-JSON noise
		}
		if ev.Test == "" {
			continue
		}
		key := ev.Package + "\x00" + ev.Test
		n := nodes[key]
		if n == nil {
			n = &testNode{pkg: ev.Package, name: ev.Test}
			nodes[key] = n
		}
		n.seen = true
		switch ev.Action {
		case "output":
			n.output.WriteString(ev.Output)
		case "pass", "fail", "skip":
			n.status = ev.Action
			n.elapsed = ev.Elapsed
		case "run":
			// mark parent path segments
			if i := strings.LastIndexByte(ev.Test, '/'); i >= 0 {
				parents[ev.Package+"\x00"+ev.Test[:i]] = struct{}{}
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return fmt.Errorf("junitconv: read: %w", err)
	}

	byPkg := map[string][]Case{}
	var totalElapsed float64
	for key, n := range nodes {
		if n.status == "" {
			continue
		}
		out := n.output.String()
		// `go test -json -race` writes the race report as test Output and may
		// still emit Action=pass for that test (package-level Action=fail).
		if strings.Contains(out, dataRaceMarker) && n.status != "fail" {
			n.status = "fail"
		}
		_, isParent := parents[key]
		declared := extractDeclaredKeys(out)
		if isParent && len(declared) == 0 {
			// Parents are skipped unless they declare automation_key markers
			// (one Go test covering one or more catalog cases).
			continue
		}
		if len(declared) == 0 && ancestorDeclared(nodes, n.pkg, n.name) {
			// Helper subtests under a parent that declared catalog keys.
			continue
		}
		names := declared
		if len(names) == 0 {
			names = []string{ResolveAutomationKey(n.pkg, n.name, out)}
		}
		for _, autoKey := range names {
			c := Case{
				Classname: shortPkg(n.pkg),
				Name:      autoKey,
				Time:      fmt.Sprintf("%.3f", n.elapsed),
			}
			switch n.status {
			case "fail":
				msg, body := failureFromOutput(out)
				c.Failure = &Failure{Message: msg, Body: body}
			case "skip":
				c.Skipped = &Skipped{Message: "skipped"}
			}
			byPkg[n.pkg] = append(byPkg[n.pkg], c)
		}
		totalElapsed += n.elapsed
	}

	pkgs := make([]string, 0, len(byPkg))
	for p := range byPkg {
		pkgs = append(pkgs, p)
	}
	sort.Strings(pkgs)

	doc := Suites{Time: fmt.Sprintf("%.3f", totalElapsed)}
	for _, p := range pkgs {
		cases := byPkg[p]
		sort.Slice(cases, func(i, j int) bool { return cases[i].Name < cases[j].Name })
		s := Suite{
			Name:  p,
			Tests: len(cases),
			Time:  "0.000",
			Cases: cases,
		}
		var suiteElapsed float64
		for _, c := range cases {
			var t float64
			_, _ = fmt.Sscanf(c.Time, "%f", &t)
			suiteElapsed += t
			if c.Failure != nil {
				s.Failures++
			}
			if c.Error != nil {
				s.Errors++
			}
			if c.Skipped != nil {
				s.Skipped++
			}
		}
		s.Time = fmt.Sprintf("%.3f", suiteElapsed)
		doc.Suites = append(doc.Suites, s)
		doc.Tests += s.Tests
		doc.Failures += s.Failures
		doc.Errors += s.Errors
		doc.Skipped += s.Skipped
	}

	enc := xml.NewEncoder(w)
	enc.Indent("", "  ")
	if _, err := io.WriteString(w, xml.Header); err != nil {
		return err
	}
	if err := enc.Encode(doc); err != nil {
		return fmt.Errorf("junitconv: encode: %w", err)
	}
	if _, err := io.WriteString(w, "\n"); err != nil {
		return err
	}
	return nil
}

func ancestorDeclared(nodes map[string]*testNode, pkg, testName string) bool {
	name := testName
	for {
		i := strings.LastIndexByte(name, '/')
		if i < 0 {
			return false
		}
		name = name[:i]
		parent := nodes[pkg+"\x00"+name]
		if parent != nil && len(extractDeclaredKeys(parent.output.String())) > 0 {
			return true
		}
	}
}

func shortPkg(pkg string) string {
	if i := strings.LastIndexByte(pkg, '/'); i >= 0 {
		return pkg[i+1:]
	}
	return pkg
}

func failureFromOutput(out string) (message, body string) {
	body = strings.TrimSpace(out)
	message = "failed"
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if strings.Contains(line, dataRaceMarker) {
			message = line
			break
		}
		if strings.HasPrefix(line, "--- FAIL:") {
			message = line
			break
		}
		if strings.Contains(line, "Error:") || strings.Contains(line, "error:") {
			message = line
			break
		}
	}
	if len(message) > 512 {
		message = message[:512]
	}
	return message, body
}

// PrintOutputs writes the human-readable Output fields from a go test -json
// stream so CI logs still show assertion failures.
func PrintOutputs(r io.Reader, w io.Writer) error {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64*1024), 10*1024*1024)
	for scanner.Scan() {
		line := scanner.Bytes()
		if len(strings.TrimSpace(string(line))) == 0 {
			continue
		}
		var ev Event
		if err := json.Unmarshal(line, &ev); err != nil {
			if _, werr := w.Write(append(append([]byte{}, line...), '\n')); werr != nil {
				return werr
			}
			continue
		}
		if ev.Action == "output" && ev.Output != "" {
			if _, err := io.WriteString(w, ev.Output); err != nil {
				return err
			}
		}
	}
	return scanner.Err()
}
