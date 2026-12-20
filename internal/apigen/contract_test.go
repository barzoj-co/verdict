package apigen_test

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"go.yaml.in/yaml/v4"

	"github.com/barzoj-co/verdict/internal/server"
)

type openAPIDoc struct {
	OpenAPI string                    `yaml:"openapi"`
	Paths   map[string]map[string]any `yaml:"paths"`
}

type routeKey struct {
	Method string
	Path   string
}

func TestPublicOpenAPIHasNoAdminPaths(t *testing.T) {
	doc := loadOpenAPI(t, "verdict-public.yaml")
	if !strings.HasPrefix(doc.OpenAPI, "3.0") {
		t.Fatalf("expected OpenAPI 3.0.x, got %q", doc.OpenAPI)
	}
	for path := range doc.Paths {
		if strings.Contains(path, "/admin/") {
			t.Fatalf("public OpenAPI must not include admin path %q", path)
		}
	}
}

func TestPublicContractBidirectional(t *testing.T) {
	doc := loadOpenAPI(t, "verdict-public.yaml")
	rec := newRouteRecorder()
	server.MountPublic(rec, &server.PublicAPI{})
	assertBidirectional(t, "public", doc, rec, server.NewPublicMux(&server.PublicAPI{}))
}

func TestOperatorContractBidirectional(t *testing.T) {
	doc := loadOpenAPI(t, "verdict-operator.yaml")
	rec := newRouteRecorder()
	server.MountOperator(rec, &server.OperatorAPI{})
	assertBidirectional(t, "operator", doc, rec, server.NewOperatorMux(&server.OperatorAPI{}))
}

func TestPublicOpenAPIRoundTrip(t *testing.T) {
	raw, err := os.ReadFile(openAPIPath(t, "verdict-public.yaml"))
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

func assertBidirectional(t *testing.T, label string, doc openAPIDoc, rec *routeRecorder, mux http.Handler) {
	t.Helper()

	specRoutes := routesFromOpenAPI(t, doc)
	muxRoutes := routesFromPatterns(t, rec.patterns)

	for want := range specRoutes {
		if _, ok := muxRoutes[want]; !ok {
			t.Fatalf("%s: OpenAPI route %s %s is not registered on the mux", label, want.Method, want.Path)
		}
		probe := httptest.NewRecorder()
		mux.ServeHTTP(probe, httptest.NewRequest(want.Method, probePath(want.Path), nil))
		if probe.Code == http.StatusNotFound || probe.Code == http.StatusMethodNotAllowed {
			t.Fatalf("%s: OpenAPI route %s %s not served by mux (status %d)", label, want.Method, want.Path, probe.Code)
		}
	}

	for got := range muxRoutes {
		if _, ok := specRoutes[got]; !ok {
			t.Fatalf("%s: mux route %s %s is missing from OpenAPI", label, got.Method, got.Path)
		}
	}
}

type routeRecorder struct {
	mux      *http.ServeMux
	patterns []string
}

func newRouteRecorder() *routeRecorder {
	return &routeRecorder{mux: http.NewServeMux()}
}

func (r *routeRecorder) HandleFunc(pattern string, handler func(http.ResponseWriter, *http.Request)) {
	r.patterns = append(r.patterns, pattern)
	r.mux.HandleFunc(pattern, handler)
}

func (r *routeRecorder) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	r.mux.ServeHTTP(w, req)
}

func routesFromOpenAPI(t *testing.T, doc openAPIDoc) map[routeKey]struct{} {
	t.Helper()
	out := make(map[routeKey]struct{})
	for path, methods := range doc.Paths {
		for method := range methods {
			m := strings.ToUpper(method)
			switch m {
			case "GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS", "TRACE":
				out[routeKey{Method: m, Path: path}] = struct{}{}
			}
		}
	}
	if len(out) == 0 {
		t.Fatal("OpenAPI document declares no HTTP operations")
	}
	return out
}

func routesFromPatterns(t *testing.T, patterns []string) map[routeKey]struct{} {
	t.Helper()
	out := make(map[routeKey]struct{})
	for _, pattern := range patterns {
		method, path, ok := strings.Cut(pattern, " ")
		if !ok || method == "" || path == "" {
			t.Fatalf("unexpected mux pattern %q", pattern)
		}
		out[routeKey{Method: method, Path: path}] = struct{}{}
	}
	if len(out) == 0 {
		t.Fatal("mux registered no routes")
	}
	return out
}

var pathParamPattern = regexp.MustCompile(`\{[^/]+\}`)

func probePath(path string) string {
	return pathParamPattern.ReplaceAllString(path, "probe")
}

func loadOpenAPI(t *testing.T, name string) openAPIDoc {
	t.Helper()
	raw, err := os.ReadFile(openAPIPath(t, name))
	if err != nil {
		t.Fatalf("read openapi %s (run make generate): %v", name, err)
	}
	var doc openAPIDoc
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("parse openapi %s: %v", name, err)
	}
	return doc
}

func openAPIPath(t *testing.T, name string) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	root := filepath.Clean(filepath.Join(filepath.Dir(file), "..", ".."))
	return filepath.Join(root, "gen", "openapi", name)
}
