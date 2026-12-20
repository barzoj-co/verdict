package junitconv

import (
	"regexp"
	"strings"
)

// AutomationKeyMarker is the machine-readable log prefix E2E tests may emit
// (via t.Logf) so junitconv can set the JUnit testcase name for key_rule=name.
const AutomationKeyMarker = "verdict:automation_key="

var e2eKeyRE = regexp.MustCompile(`^e2e\.[A-Za-z0-9._-]+$`)

// ResolveAutomationKey picks the JUnit testcase name used with ingest key_rule=name.
// Priority: explicit log marker, leaf e2e.* name, else pkg.TestName.
// TC-TMS numbers in test names are not used: some E2E subtests reuse codes
// for different catalog behavior.
func ResolveAutomationKey(pkg, testName, output string) string {
	if keys := extractDeclaredKeys(output); len(keys) > 0 {
		return keys[0]
	}
	leaf := testName
	if i := strings.LastIndexByte(testName, '/'); i >= 0 {
		leaf = testName[i+1:]
	}
	if e2eKeyRE.MatchString(leaf) {
		return leaf
	}
	return fallbackKey(pkg, testName)
}

func extractDeclaredKeys(output string) []string {
	var keys []string
	seen := map[string]struct{}{}
	for _, line := range strings.Split(output, "\n") {
		// t.Logf lines in go test -json are prefixed with "file:line: ".
		i := strings.Index(line, AutomationKeyMarker)
		if i < 0 {
			continue
		}
		key := strings.TrimSpace(line[i+len(AutomationKeyMarker):])
		if key == "" {
			continue
		}
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		keys = append(keys, key)
	}
	return keys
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
