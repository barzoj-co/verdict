package tmscatalog

import (
	"fmt"
	"io/fs"
	"os"
	"regexp"
	"sort"
	"strings"
)

var declareKeyRE = regexp.MustCompile(`declareAutomationKey\(\s*t\s*,\s*"([^"]+)"\s*\)`)

// AuditResult describes catalog ↔ E2E declareAutomationKey hygiene.
type AuditResult struct {
	MissingCatalogKeys []string // catalog keys never declared in E2E
	DuplicateCodes     []string // duplicate TC-TMS codes in Active
	DuplicateKeys      []string // duplicate automation_key values in Active
	InvalidKeys        []string // empty or non-e2e.* keys in Active
	DeclaredCount      int
}

// OK reports whether Active and declarations satisfy ENG-E2E-2.
func (r AuditResult) OK() bool {
	return len(r.MissingCatalogKeys) == 0 &&
		len(r.DuplicateCodes) == 0 &&
		len(r.DuplicateKeys) == 0 &&
		len(r.InvalidKeys) == 0
}

func (r AuditResult) Error() string {
	if r.OK() {
		return ""
	}
	var b strings.Builder
	b.WriteString("tmscatalog audit failed:")
	writeList(&b, "missing catalog keys in E2E", r.MissingCatalogKeys)
	writeList(&b, "duplicate TC-TMS codes", r.DuplicateCodes)
	writeList(&b, "duplicate automation_key values", r.DuplicateKeys)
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

// CollectDeclaredKeys walks Go sources under dir for declareAutomationKey markers.
// Reads are confined to dir via os.Root so paths from WalkDir cannot escape.
func CollectDeclaredKeys(dir string) ([]string, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close() //nolint:errcheck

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
		for _, m := range declareKeyRE.FindAllSubmatch(raw, -1) {
			key := string(m[1])
			if _, ok := seen[key]; ok {
				continue
			}
			seen[key] = struct{}{}
			keys = append(keys, key)
		}
		return nil
	})
	if walkErr != nil {
		return nil, walkErr
	}
	sort.Strings(keys)
	return keys, nil
}

// AuditDeclarations checks that every Active catalog key appears in declared.
func AuditDeclarations(declared []string) AuditResult {
	r := AuditActive()
	have := map[string]struct{}{}
	for _, k := range declared {
		have[k] = struct{}{}
	}
	r.DeclaredCount = len(have)
	for _, c := range Active {
		if _, ok := have[c.Key]; !ok {
			r.MissingCatalogKeys = append(r.MissingCatalogKeys, fmt.Sprintf("%s (%s)", c.Code, c.Key))
		}
	}
	sort.Strings(r.MissingCatalogKeys)
	return r
}

// KeySet returns the set of Active automation_key values.
func KeySet() map[string]struct{} {
	out := make(map[string]struct{}, len(Active))
	for _, c := range Active {
		out[c.Key] = struct{}{}
	}
	return out
}
