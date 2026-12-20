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

var forbiddenImportPrefixes = []string{
	"github.com/jackc/pgx",
	"database/sql",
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
			for _, prefix := range forbiddenImportPrefixes {
				if pathLit == prefix || strings.HasPrefix(pathLit, prefix+"/") {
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

const storePostgresImport = "github.com/barzoj-co/verdict/internal/store/postgres"

// TestHTTPTransportDoesNotImportPostgres keeps HTTP handlers and API encoders
// depending on service rather than the storage driver (ENG-PRIN-3).
func TestHTTPTransportDoesNotImportPostgres(t *testing.T) {
	root := repoRoot(t)
	roots := []string{
		filepath.Join(root, "internal", "server"),
		filepath.Join(root, "internal", "transport"),
		filepath.Join(root, "internal", "apiencode"),
	}
	for _, dir := range roots {
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				return nil
			}
			if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			rel, err := filepath.Rel(root, path)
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
				if pathLit == storePostgresImport {
					t.Errorf("%s imports %q; HTTP/MCP transport and apiencode must use internal/service, not the postgres store", rel, pathLit)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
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
