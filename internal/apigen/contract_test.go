package apigen_test

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"unicode"

	"go.yaml.in/yaml/v4"

	operatorapi "github.com/barzoj-co/verdict/gen/go/operatorapi"
	publicapi "github.com/barzoj-co/verdict/gen/go/publicapi"
	"github.com/barzoj-co/verdict/internal/server"
)

// Compile-time fidelity: handlers satisfy generated strict-server interfaces.
var (
	_ publicapi.StrictServerInterface   = (*server.PublicAPI)(nil)
	_ operatorapi.StrictServerInterface = (*server.OperatorAPI)(nil)
)

type openAPIDoc struct {
	OpenAPI    string         `yaml:"openapi"`
	Paths      map[string]any `yaml:"paths"`
	Components map[string]any `yaml:"components"`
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

// TestOpenAPIGeneratedStubFidelity replaces a tautological YAML round-trip with
// meaningful contract checks against both OpenAPI 3.0 documents and the
// generated Go strict-server interfaces (ENG-API-5).
func TestOpenAPIGeneratedStubFidelity(t *testing.T) {
	publicDoc := loadOpenAPI(t, "verdict-public.yaml")
	operatorDoc := loadOpenAPI(t, "verdict-operator.yaml")

	t.Run("public_spec_shape", func(t *testing.T) {
		assertOpenAPI30(t, publicDoc)
		assertBearerAuth(t, publicDoc)
		assertProblemDetailsSchema(t, publicDoc)
		assertPathsHaveMethods(t, publicDoc, map[string][]string{
			"/healthz":                       {"GET"},
			"/readyz":                        {"GET"},
			"/v1/projects":                   {"GET", "POST"},
			"/v1/projects/{projectKey}":      {"GET", "PATCH", "DELETE"},
			"/v1/test-cases/{caseRef}":       {"GET", "PATCH", "DELETE"},
			"/v1/tokens":                     {"GET", "POST"},
			"/v1/search/test-cases":          {"GET"},
			"/v1/projects/{projectKey}/runs": {"GET", "POST"},
		})
		for path := range publicDoc.Paths {
			if strings.Contains(path, "/admin/") {
				t.Fatalf("public OpenAPI leaked operator path %q", path)
			}
		}
	})

	t.Run("operator_spec_shape", func(t *testing.T) {
		assertOpenAPI30(t, operatorDoc)
		assertBearerAuth(t, operatorDoc)
		assertProblemDetailsSchema(t, operatorDoc)
		assertPathsHaveMethods(t, operatorDoc, map[string][]string{
			"/admin/v1/healthz":            {"GET"},
			"/admin/v1/tenants":            {"GET", "POST"},
			"/admin/v1/tenants/{tenantId}": {"GET"},
		})
		for path := range operatorDoc.Paths {
			if !strings.HasPrefix(path, "/admin/") {
				t.Fatalf("operator OpenAPI must only publish /admin/* paths, got %q", path)
			}
		}
	})

	t.Run("strict_interface_matches_operation_ids", func(t *testing.T) {
		assertStrictInterfaceCoversOperations(t, "public", publicDoc, reflect.TypeOf((*publicapi.StrictServerInterface)(nil)).Elem())
		assertStrictInterfaceCoversOperations(t, "operator", operatorDoc, reflect.TypeOf((*operatorapi.StrictServerInterface)(nil)).Elem())
	})
}

func assertOpenAPI30(t *testing.T, doc openAPIDoc) {
	t.Helper()
	if !strings.HasPrefix(doc.OpenAPI, "3.0") {
		t.Fatalf("expected OpenAPI 3.0.x, got %q", doc.OpenAPI)
	}
	if len(doc.Paths) == 0 {
		t.Fatal("OpenAPI document declares no paths")
	}
}

func assertBearerAuth(t *testing.T, doc openAPIDoc) {
	t.Helper()
	components, _ := doc.Components["securitySchemes"].(map[string]any)
	if components == nil {
		t.Fatal("missing components.securitySchemes")
	}
	bearer, _ := components["BearerAuth"].(map[string]any)
	if bearer == nil {
		t.Fatal("missing securitySchemes.BearerAuth")
	}
	if typ, _ := bearer["type"].(string); typ != "http" {
		t.Fatalf("BearerAuth.type: got %v want http", bearer["type"])
	}
	scheme, _ := bearer["scheme"].(string)
	if !strings.EqualFold(scheme, "bearer") {
		t.Fatalf("BearerAuth.scheme: got %q want bearer", scheme)
	}
}

func assertProblemDetailsSchema(t *testing.T, doc openAPIDoc) {
	t.Helper()
	schemas, _ := doc.Components["schemas"].(map[string]any)
	if schemas == nil {
		t.Fatal("missing components.schemas")
	}
	var found map[string]any
	for name, raw := range schemas {
		if name == "Verdict.Common.ProblemDetails" || strings.HasSuffix(name, "ProblemDetails") {
			found, _ = raw.(map[string]any)
			break
		}
	}
	if found == nil {
		t.Fatal("missing ProblemDetails schema")
	}
	required, _ := found["required"].([]any)
	need := map[string]bool{"type": false, "title": false, "status": false}
	for _, r := range required {
		s, _ := r.(string)
		if _, ok := need[s]; ok {
			need[s] = true
		}
	}
	for field, ok := range need {
		if !ok {
			t.Fatalf("ProblemDetails.required missing %q", field)
		}
	}
}

func assertPathsHaveMethods(t *testing.T, doc openAPIDoc, want map[string][]string) {
	t.Helper()
	for path, methods := range want {
		raw, ok := doc.Paths[path]
		if !ok {
			t.Fatalf("missing path %q", path)
		}
		ops, ok := raw.(map[string]any)
		if !ok {
			t.Fatalf("path %q: unexpected node type %T", path, raw)
		}
		for _, method := range methods {
			if _, ok := ops[strings.ToLower(method)]; !ok {
				t.Fatalf("path %q missing method %s", path, method)
			}
		}
	}
}

func assertStrictInterfaceCoversOperations(t *testing.T, label string, doc openAPIDoc, iface reflect.Type) {
	t.Helper()
	methods := map[string]struct{}{}
	for i := 0; i < iface.NumMethod(); i++ {
		methods[iface.Method(i).Name] = struct{}{}
	}
	ops := operationIDs(t, doc)
	if len(ops) == 0 {
		t.Fatalf("%s: no operationIds in OpenAPI", label)
	}
	for _, opID := range ops {
		goName := exportOperationID(opID)
		if _, ok := methods[goName]; !ok {
			t.Fatalf("%s: StrictServerInterface missing method %s for operationId %q", label, goName, opID)
		}
	}
	if len(methods) != len(ops) {
		t.Fatalf("%s: interface method count %d != operationId count %d", label, len(methods), len(ops))
	}
}

func operationIDs(t *testing.T, doc openAPIDoc) []string {
	t.Helper()
	var out []string
	seen := map[string]struct{}{}
	for path, raw := range doc.Paths {
		ops, ok := raw.(map[string]any)
		if !ok {
			t.Fatalf("path %q: unexpected node type %T", path, raw)
		}
		for method, node := range ops {
			m := strings.ToUpper(method)
			switch m {
			case "GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS", "TRACE":
			default:
				continue
			}
			op, ok := node.(map[string]any)
			if !ok {
				t.Fatalf("%s %s: unexpected operation node %T", m, path, node)
			}
			id, _ := op["operationId"].(string)
			if id == "" {
				t.Fatalf("%s %s: missing operationId", m, path)
			}
			if _, dup := seen[id]; dup {
				t.Fatalf("duplicate operationId %q", id)
			}
			seen[id] = struct{}{}
			out = append(out, id)
		}
	}
	return out
}

func exportOperationID(opID string) string {
	if opID == "" {
		return ""
	}
	runes := []rune(opID)
	runes[0] = unicode.ToUpper(runes[0])
	return string(runes)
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
	for path, raw := range doc.Paths {
		methods, ok := raw.(map[string]any)
		if !ok {
			t.Fatalf("path %q: unexpected node type %T", path, raw)
		}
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
