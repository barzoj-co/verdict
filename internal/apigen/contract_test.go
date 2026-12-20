package apigen_test

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"go.yaml.in/yaml/v4"
)

type openAPIDoc struct {
	OpenAPI string         `yaml:"openapi"`
	Paths   map[string]any `yaml:"paths"`
}

func TestPublicOpenAPIHasNoAdminPaths(t *testing.T) {
	doc := loadPublicOpenAPI(t)
	if !strings.HasPrefix(doc.OpenAPI, "3.0") {
		t.Fatalf("expected OpenAPI 3.0.x, got %q", doc.OpenAPI)
	}
	for path := range doc.Paths {
		if strings.Contains(path, "/admin/") {
			t.Fatalf("public OpenAPI must not include admin path %q", path)
		}
	}
	if _, ok := doc.Paths["/healthz"]; !ok {
		t.Fatal("public OpenAPI missing /healthz")
	}
	if _, ok := doc.Paths["/readyz"]; !ok {
		t.Fatal("public OpenAPI missing /readyz")
	}
}

func TestPublicOpenAPIRoundTrip(t *testing.T) {
	raw, err := os.ReadFile(publicOpenAPIPath(t))
	if err != nil {
		t.Fatal(err)
	}
	var doc openAPIDoc
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	out, err := yaml.Marshal(&doc)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var again openAPIDoc
	if err := yaml.Unmarshal(out, &again); err != nil {
		t.Fatalf("re-unmarshal: %v", err)
	}
	if len(again.Paths) != len(doc.Paths) {
		t.Fatalf("path count changed after round-trip: %d -> %d", len(doc.Paths), len(again.Paths))
	}
}

func loadPublicOpenAPI(t *testing.T) openAPIDoc {
	t.Helper()
	raw, err := os.ReadFile(publicOpenAPIPath(t))
	if err != nil {
		t.Fatalf("read public openapi (run make generate): %v", err)
	}
	var doc openAPIDoc
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("parse public openapi: %v", err)
	}
	return doc
}

func publicOpenAPIPath(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	root := filepath.Clean(filepath.Join(filepath.Dir(file), "..", ".."))
	return filepath.Join(root, "gen", "openapi", "verdict-public.yaml")
}
