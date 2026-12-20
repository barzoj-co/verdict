package tmscatalog_test

import (
	"path/filepath"
	"runtime"
	"strconv"
	"testing"

	"github.com/barzoj-co/verdict/internal/tmscatalog"
)

func TestActiveCatalogShape(t *testing.T) {
	if len(tmscatalog.Active) != 70 {
		t.Fatalf("Active length: got %d want 70", len(tmscatalog.Active))
	}
	r := tmscatalog.AuditActive()
	if !r.OK() {
		t.Fatal(r.Error())
	}
	for i, c := range tmscatalog.Active {
		want := "TC-TMS-" + strconv.Itoa(i+1)
		if c.Code != want {
			t.Fatalf("Active[%d].Code=%q want %q", i, c.Code, want)
		}
	}
}

func TestE2EDeclaresEveryActiveCatalogKey(t *testing.T) {
	dir := filepath.Join(moduleRoot(t), "test", "e2e")
	declared, err := tmscatalog.CollectDeclaredKeys(dir)
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	r := tmscatalog.AuditDeclarations(declared)
	if !r.OK() {
		t.Fatal(r.Error())
	}
	if r.DeclaredCount < 70 {
		t.Fatalf("declared unique keys %d; want at least 70", r.DeclaredCount)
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
