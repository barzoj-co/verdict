//go:build e2e

package e2e_test

import (
	"testing"

	"github.com/barzoj-co/verdict/internal/junitconv"
)

// declareAutomationKey logs a machine-readable marker so cmd/junitconv emits
// the exact Verdict automation_key as the JUnit testcase name (key_rule=name).
func declareAutomationKey(t *testing.T, key string) {
	t.Helper()
	t.Logf("%s%s", junitconv.AutomationKeyMarker, key)
}
