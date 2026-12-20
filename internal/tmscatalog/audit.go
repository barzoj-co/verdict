package tmscatalog

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"sort"
	"strconv"
	"strings"
)

// AuditResult describes catalog ↔ E2E declareAutomationKey hygiene.
type AuditResult struct {
	MissingCatalogKeys    []string // Active keys never declared in E2E
	OrphanDeclaredKeys    []string // declared keys that are not in Active
	DuplicateCodes        []string // duplicate TC-TMS codes in Active
	DuplicateKeys         []string // duplicate automation_key values in Active
	DuplicateDeclaredKeys []string // duplicate keys in the declared slice
	InvalidKeys           []string // empty or non-e2e.* keys in Active
	DeclaredCount         int
}

// OK reports whether Active and declarations satisfy ENG-E2E-2 (bidirectional 1:1).
func (r AuditResult) OK() bool {
	return len(r.MissingCatalogKeys) == 0 &&
		len(r.OrphanDeclaredKeys) == 0 &&
		len(r.DuplicateCodes) == 0 &&
		len(r.DuplicateKeys) == 0 &&
		len(r.DuplicateDeclaredKeys) == 0 &&
		len(r.InvalidKeys) == 0
}

func (r AuditResult) Error() string {
	if r.OK() {
		return ""
	}
	var b strings.Builder
	b.WriteString("tmscatalog audit failed:")
	writeList(&b, "missing catalog keys in E2E", r.MissingCatalogKeys)
	writeList(&b, "orphan declared keys (not in Active)", r.OrphanDeclaredKeys)
	writeList(&b, "duplicate TC-TMS codes", r.DuplicateCodes)
	writeList(&b, "duplicate automation_key values", r.DuplicateKeys)
	writeList(&b, "duplicate declared keys", r.DuplicateDeclaredKeys)
	writeList(&b, "invalid automation_key values", r.InvalidKeys)
	return b.String()
}

func writeList(b *strings.Builder, label string, items []string) {
	if len(items) == 0 {
		return
	}
	b.WriteString("\n  ")
	b.WriteString(label)
	b.WriteString(":\n")
	for _, item := range items {
		b.WriteString("    - ")
		b.WriteString(item)
		b.WriteByte('\n')
	}
}

// AuditActive validates the embedded Active table alone.
func AuditActive() AuditResult {
	var r AuditResult
	codes := map[string]struct{}{}
	keys := map[string]struct{}{}
	for _, c := range Active {
		if _, ok := codes[c.Code]; ok {
			r.DuplicateCodes = append(r.DuplicateCodes, c.Code)
		}
		codes[c.Code] = struct{}{}
		if c.Key == "" || !strings.HasPrefix(c.Key, "e2e.") {
			r.InvalidKeys = append(r.InvalidKeys, fmt.Sprintf("%s=%q", c.Code, c.Key))
			continue
		}
		if _, ok := keys[c.Key]; ok {
			r.DuplicateKeys = append(r.DuplicateKeys, c.Key)
		}
		keys[c.Key] = struct{}{}
	}
	sort.Strings(r.DuplicateCodes)
	sort.Strings(r.DuplicateKeys)
	sort.Strings(r.InvalidKeys)
	return r
}

// CollectDeclaredKeys walks Go sources under dir for declareAutomationKey call
// expressions via go/parser + go/ast. Comments and non-call string literals never
// satisfy the gate. Returns unique keys sorted ascending.
func CollectDeclaredKeys(dir string) ([]string, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close() //nolint:errcheck

	fset := token.NewFileSet()
	seen := map[string]struct{}{}
	var keys []string
	walkErr := fs.WalkDir(root.FS(), ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		if !strings.HasSuffix(path, ".go") {
			return nil
		}
		raw, readErr := fs.ReadFile(root.FS(), path)
		if readErr != nil {
			return readErr
		}
		file, parseErr := parser.ParseFile(fset, path, raw, 0)
		if parseErr != nil {
			return fmt.Errorf("%s: %w", path, parseErr)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			ident, ok := call.Fun.(*ast.Ident)
			if !ok || ident.Name != "declareAutomationKey" {
				return true
			}
			if len(call.Args) < 2 {
				return true
			}
			lit, ok := call.Args[1].(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			key, unquoteErr := strconv.Unquote(lit.Value)
			if unquoteErr != nil || key == "" {
				return true
			}
			if _, ok := seen[key]; ok {
				return true
			}
			seen[key] = struct{}{}
			keys = append(keys, key)
			return true
		})
		return nil
	})
	if walkErr != nil {
		return nil, walkErr
	}
	sort.Strings(keys)
	return keys, nil
}

// AuditDeclarations checks bidirectional 1:1 Active ↔ declared coverage.
// declared may contain duplicates; they are reported in DuplicateDeclaredKeys.
func AuditDeclarations(declared []string) AuditResult {
	r := AuditActive()
	have := map[string]int{}
	for _, k := range declared {
		have[k]++
	}
	r.DeclaredCount = len(have)
	for k, n := range have {
		if n > 1 {
			r.DuplicateDeclaredKeys = append(r.DuplicateDeclaredKeys, k)
		}
	}
	sort.Strings(r.DuplicateDeclaredKeys)

	activeKeys := map[string]struct{}{}
	for _, c := range Active {
		activeKeys[c.Key] = struct{}{}
		if have[c.Key] == 0 {
			r.MissingCatalogKeys = append(r.MissingCatalogKeys, fmt.Sprintf("%s (%s)", c.Code, c.Key))
		}
	}
	sort.Strings(r.MissingCatalogKeys)

	for k := range have {
		if _, ok := activeKeys[k]; !ok {
			r.OrphanDeclaredKeys = append(r.OrphanDeclaredKeys, k)
		}
	}
	sort.Strings(r.OrphanDeclaredKeys)
	return r
}
