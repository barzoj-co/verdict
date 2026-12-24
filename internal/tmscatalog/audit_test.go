package tmscatalog_test

import (
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/barzoj-co/verdict/internal/tmscatalog"
)

func TestActiveCatalogShape(t *testing.T) {
	const wantLen = 86
	if len(tmscatalog.Active) != wantLen {
		t.Fatalf("Active length: got %d want %d", len(tmscatalog.Active), wantLen)
	}
	r := tmscatalog.AuditActive()
	if !r.OK() {
		t.Fatal(r.Error())
	}
	for i := 0; i < 70; i++ {
		want := "TC-TMS-" + strconv.Itoa(i+1)
		if tmscatalog.Active[i].Code != want {
			t.Fatalf("Active[%d].Code=%q want %q", i, tmscatalog.Active[i].Code, want)
		}
	}
	for i, n := range []int{83, 84, 85, 86, 87, 88, 89, 90, 91, 92, 93, 94, 95, 96, 97, 98} {
		want := "TC-TMS-" + strconv.Itoa(n)
		got := tmscatalog.Active[70+i].Code
		if got != want {
			t.Fatalf("Active[%d].Code=%q want %q", 70+i, got, want)
		}
	}
}

func TestE2EDeclaresEveryActiveCatalogKey(t *testing.T) {
	dir := filepath.Join(moduleRoot(t), "test", "e2e")
	declared, err := tmscatalog.CollectDeclaredKeys(dir)
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	const wantLen = 86
	if len(declared) != wantLen {
		t.Fatalf("declared call sites %d; want exactly %d (strict 1:1 with Active)", len(declared), wantLen)
	}
	r := tmscatalog.AuditDeclarations(declared)
	if !r.OK() {
		t.Fatal(r.Error())
	}
	if r.DeclaredCount != wantLen {
		t.Fatalf("declared unique keys %d; want exactly %d (1:1 with Active)", r.DeclaredCount, wantLen)
	}
}

func TestAuditDeclarationsMissingCatalogKey(t *testing.T) {
	// Empty declared set → every Active key is missing.
	r := tmscatalog.AuditDeclarations(nil)
	if r.OK() {
		t.Fatal("expected failure for missing catalog keys")
	}
	if len(r.MissingCatalogKeys) == 0 {
		t.Fatal("expected MissingCatalogKeys")
	}
	if !strings.Contains(r.Error(), "missing catalog keys in E2E") {
		t.Fatalf("Error() missing section: %s", r.Error())
	}
}

func TestAuditDeclarationsOrphanDeclaredKey(t *testing.T) {
	declared := make([]string, 0, len(tmscatalog.Active)+1)
	for _, c := range tmscatalog.Active {
		declared = append(declared, c.Key)
	}
	declared = append(declared, "e2e.api.orphan_not_in_catalog")
	r := tmscatalog.AuditDeclarations(declared)
	if r.OK() {
		t.Fatal("expected failure for orphan declared key")
	}
	if len(r.OrphanDeclaredKeys) != 1 || r.OrphanDeclaredKeys[0] != "e2e.api.orphan_not_in_catalog" {
		t.Fatalf("OrphanDeclaredKeys: %+v", r.OrphanDeclaredKeys)
	}
	if !strings.Contains(r.Error(), "orphan declared keys") {
		t.Fatalf("Error() missing orphan section: %s", r.Error())
	}
}

func TestAuditDeclarationsDuplicateDeclaredKey(t *testing.T) {
	declared := make([]string, 0, len(tmscatalog.Active)+1)
	for _, c := range tmscatalog.Active {
		declared = append(declared, c.Key)
	}
	// Duplicate the first Active key in the input slice.
	declared = append(declared, tmscatalog.Active[0].Key)
	r := tmscatalog.AuditDeclarations(declared)
	if r.OK() {
		t.Fatal("expected failure for duplicate declared key")
	}
	if len(r.DuplicateDeclaredKeys) != 1 || r.DuplicateDeclaredKeys[0] != tmscatalog.Active[0].Key {
		t.Fatalf("DuplicateDeclaredKeys: %+v", r.DuplicateDeclaredKeys)
	}
	if !strings.Contains(r.Error(), "duplicate declared keys") {
		t.Fatalf("Error() missing duplicate declared section: %s", r.Error())
	}
}

func TestCollectDeclaredKeysIgnoresComments(t *testing.T) {
	dir := t.TempDir()
	src := `package e2e_test

import "testing"

func TestX(t *testing.T) {
	declareAutomationKey(t, "e2e.model.full_crud_via_api_only")
	// declareAutomationKey(t, "e2e.api.commented_out_key")
	/*
		declareAutomationKey(t, "e2e.api.block_comment_key")
	*/
	_ = "declareAutomationKey(t, \"e2e.api.string_literal_not_a_call\")"
}
`
	if err := os.WriteFile(filepath.Join(dir, "sample_test.go"), []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	keys, err := tmscatalog.CollectDeclaredKeys(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(keys) != 1 || keys[0] != "e2e.model.full_crud_via_api_only" {
		t.Fatalf("keys=%v; want only the live call", keys)
	}
}

func TestCollectDeclaredKeysDuplicateFeedsAudit(t *testing.T) {
	dir := t.TempDir()
	const dupKey = "e2e.api.duplicate_declared_key"
	src := `package e2e_test

import "testing"

func TestA(t *testing.T) {
	declareAutomationKey(t, "` + dupKey + `")
}

func TestB(t *testing.T) {
	declareAutomationKey(t, "` + dupKey + `")
}
`
	if err := os.WriteFile(filepath.Join(dir, "dup_a_test.go"), []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	// Second file with the same key to prove cross-file duplicates are preserved.
	src2 := `package e2e_test

import "testing"

func TestC(t *testing.T) {
	declareAutomationKey(t, "e2e.api.other_orphan_key")
	declareAutomationKey(t, "` + dupKey + `")
}
`
	if err := os.WriteFile(filepath.Join(dir, "dup_b_test.go"), []byte(src2), 0o600); err != nil {
		t.Fatal(err)
	}

	keys, err := tmscatalog.CollectDeclaredKeys(dir)
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	dupCount := 0
	for _, k := range keys {
		if k == dupKey {
			dupCount++
		}
	}
	if dupCount < 2 {
		t.Fatalf("CollectDeclaredKeys must preserve duplicate call sites; got keys=%v", keys)
	}

	r := tmscatalog.AuditDeclarations(keys)
	if r.OK() {
		t.Fatal("expected audit failure for duplicate declared keys")
	}
	found := false
	for _, k := range r.DuplicateDeclaredKeys {
		if k == dupKey {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("DuplicateDeclaredKeys missing %q: %+v", dupKey, r.DuplicateDeclaredKeys)
	}
}

func TestAuditActiveInvalidAndDuplicate(t *testing.T) {
	// AuditActive against the real Active table must be clean; exercise Error()
	// formatting via a synthetic AuditResult with invalid/duplicate fields.
	r := tmscatalog.AuditResult{
		DuplicateCodes: []string{"TC-TMS-1"},
		DuplicateKeys:  []string{"e2e.dup"},
		InvalidKeys:    []string{`TC-TMS-99="bad"`},
	}
	if r.OK() {
		t.Fatal("expected not OK")
	}
	msg := r.Error()
	for _, want := range []string{
		"duplicate TC-TMS codes",
		"duplicate automation_key values",
		"invalid automation_key values",
		"TC-TMS-1",
		"e2e.dup",
	} {
		if !strings.Contains(msg, want) {
			t.Fatalf("Error() missing %q:\n%s", want, msg)
		}
	}
	ok := tmscatalog.AuditResult{}
	if !ok.OK() || ok.Error() != "" {
		t.Fatalf("empty result should be OK with empty Error; got %q", ok.Error())
	}
}

func moduleRoot(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	// internal/tmscatalog/audit_test.go → repo root
	return filepath.Clean(filepath.Join(filepath.Dir(file), "..", ".."))
}
