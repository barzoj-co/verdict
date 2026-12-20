package archtest_test

import (
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var forbiddenDriverImportPrefixes = []string{
	"github.com/jackc/pgx",
	"database/sql",
}

const storePostgresImport = "github.com/barzoj-co/verdict/internal/store/postgres"

// httpTransportPackageRoots are production packages that speak HTTP/MCP or encode
// API payloads. They must depend on internal/service (and auth), never the
// Postgres driver (ENG-PRIN-3). include any future internal/http/... here.
var httpTransportPackageRoots = []string{
	"internal/server",
	"internal/transport",
	"internal/apiencode",
	"internal/auth",
}

func TestPostgresDriverImportsAreConfined(t *testing.T) {
	root := repoRoot(t)
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			base := d.Name()
			if base == ".git" || base == "gen" || base == "node_modules" || base == "bin" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if allowedDriverPath(rel) {
			return nil
		}

		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		for _, imp := range f.Imports {
			pathLit := strings.Trim(imp.Path.Value, `"`)
			for _, prefix := range forbiddenDriverImportPrefixes {
				if importMatchesPrefix(pathLit, prefix) {
					t.Errorf("%s imports %q; Postgres drivers must stay in internal/store/postgres (or test/ harness)", rel, pathLit)
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func allowedDriverPath(rel string) bool {
	if strings.HasPrefix(rel, "internal/store/postgres/") {
		return true
	}
	if strings.HasPrefix(rel, "test/") {
		return true
	}
	return false
}

// TestHTTPTransportDoesNotImportPostgres keeps HTTP handlers, MCP transport,
// API encoders, and auth middleware depending on service rather than the
// storage driver (ENG-PRIN-3). Production sources only; *_test.go may use
// postgres types as fakes.
func TestHTTPTransportDoesNotImportPostgres(t *testing.T) {
	root := repoRoot(t)
	for _, relRoot := range httpTransportPackageRoots {
		dir := filepath.Join(root, filepath.FromSlash(relRoot))
		if _, err := os.Stat(dir); err != nil {
			if os.IsNotExist(err) {
				continue // optional roots such as internal/http/... when absent
			}
			t.Fatal(err)
		}
		violations := scanForbiddenImports(t, root, dir, true /* skipTestFiles */, append([]string{storePostgresImport}, forbiddenDriverImportPrefixes...))
		for _, v := range violations {
			t.Errorf("%s imports %q; HTTP/MCP transport, apiencode, and auth must not import the postgres store or DB drivers", v.rel, v.imp)
		}
	}
}

func TestScanForbiddenImportsNegative(t *testing.T) {
	dir := t.TempDir()
	src := `package bad

import (
	"database/sql"
	"github.com/barzoj-co/verdict/internal/store/postgres"
	"github.com/jackc/pgx/v5"
)

var (
	_ = sql.Drivers
	_ = postgres.ErrConflict
	_ = pgx.ErrNoRows
)
`
	if err := os.WriteFile(filepath.Join(dir, "bad.go"), []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	violations := scanForbiddenImports(t, dir, dir, true, append([]string{storePostgresImport}, forbiddenDriverImportPrefixes...))
	if len(violations) < 3 {
		t.Fatalf("expected >=3 forbidden imports from synthetic file, got %d (%+v)", len(violations), violations)
	}
	seen := map[string]bool{}
	for _, v := range violations {
		seen[v.imp] = true
	}
	for _, want := range []string{storePostgresImport, "database/sql", "github.com/jackc/pgx/v5"} {
		if !seen[want] {
			t.Fatalf("missing violation for %q in %+v", want, violations)
		}
	}
}

func TestHTTPTransportRootsCoverExpectedPackages(t *testing.T) {
	root := repoRoot(t)
	required := []string{
		"internal/server",
		"internal/transport",
		"internal/apiencode",
		"internal/auth",
	}
	for _, rel := range required {
		if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(rel))); err != nil {
			t.Fatalf("expected transport package root %s: %v", rel, err)
		}
	}
	// When present, internal/http must also be gated (future layout).
	httpRoot := filepath.Join(root, "internal", "http")
	if st, err := os.Stat(httpRoot); err == nil && st.IsDir() {
		found := false
		for _, rel := range httpTransportPackageRoots {
			if rel == "internal/http" {
				found = true
				break
			}
		}
		if !found {
			t.Fatal("internal/http exists but is missing from httpTransportPackageRoots")
		}
	}
}

type importViolation struct {
	rel string
	imp string
}

func scanForbiddenImports(t *testing.T, repoRoot, dir string, skipTestFiles bool, forbidden []string) []importViolation {
	t.Helper()
	var out []importViolation
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		if !strings.HasSuffix(path, ".go") {
			return nil
		}
		if skipTestFiles && strings.HasSuffix(path, "_test.go") {
			return nil
		}
		rel, err := filepath.Rel(repoRoot, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		for _, imp := range f.Imports {
			pathLit := strings.Trim(imp.Path.Value, `"`)
			for _, prefix := range forbidden {
				if importMatchesPrefix(pathLit, prefix) {
					out = append(out, importViolation{rel: rel, imp: pathLit})
					break
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func importMatchesPrefix(pathLit, prefix string) bool {
	return pathLit == prefix || strings.HasPrefix(pathLit, prefix+"/")
}

func repoRoot(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	dir := wd
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("go.mod not found from " + wd)
		}
		dir = parent
	}
}
