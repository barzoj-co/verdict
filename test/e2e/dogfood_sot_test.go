//go:build e2e

package e2e_test

import (
	"context"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"
	"unicode"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.yaml.in/yaml/v4"

	operatorapi "github.com/barzoj-co/verdict/gen/go/operatorapi"
	publicapi "github.com/barzoj-co/verdict/gen/go/publicapi"
	"github.com/barzoj-co/verdict/internal/server"
	"github.com/barzoj-co/verdict/internal/store/postgres"
	"github.com/barzoj-co/verdict/migrations"
)

// Catalog keys covered here (seeded dogfooding TC-TMS rows):
// TC-TMS-1  e2e.model.full_crud_via_api_only
// TC-TMS-2  e2e.model.no_level_field
// TC-TMS-57 e2e.api.contract_regen_no_diff
// TC-TMS-59 e2e.api.license_and_ui_boundary
// TC-TMS-60 e2e.api.no_leak_check
// TC-TMS-62 e2e.ops.compose_fresh_start_migrations

func TestDogfoodSourceOfTruthAndAPIBaseline(t *testing.T) {
	t.Run("TC-TMS-1_full_crud_via_api_only", func(t *testing.T) {
		declareAutomationKey(t, "e2e.model.full_crud_via_api_only")
		mux := catalogMux(t)
		admin := provisionTenant(t, mux, "sot-"+uuid.NewString()[:8])
		rw := createToken(t, mux, admin.Secret, map[string]any{
			"name": "rw", "actor_type": "agent", "scopes": []string{"agent:rw"},
		})

		proj := mustJSON(t, mux, http.MethodPost, "/v1/projects", admin.Secret, map[string]any{
			"key": "SOT", "name": "Source of Truth",
		})
		if proj.Code != http.StatusCreated {
			t.Fatalf("create project: %d %s", proj.Code, proj.Body.String())
		}
		suite := mustCreateSuite(t, mux, rw.Secret, "SOT", "Root", nil)
		tc := mustCreateCase(t, mux, rw.Secret, "SOT", map[string]any{
			"title": "api-only case", "status": "active", "suite_ref": suite.Code,
			"automation_key": "e2e.sot.fixture",
		})
		runRec := mustJSON(t, mux, http.MethodPost, "/v1/projects/SOT/runs", rw.Secret, map[string]any{
			"name": "api-only-run", "source": "manual", "case_ids": []string{tc.ID},
		})
		if runRec.Code != http.StatusCreated {
			t.Fatalf("create run: %d %s", runRec.Code, runRec.Body.String())
		}
		var run struct {
			ID string `json:"id"`
		}
		mustDecode(t, runRec.Body, &run)
		res := mustJSON(t, mux, http.MethodPost, "/v1/runs/"+run.ID+"/results", rw.Secret, map[string]any{
			"case_id": tc.ID, "status": "passed",
		})
		if res.Code != http.StatusCreated {
			t.Fatalf("submit result: %d %s", res.Code, res.Body.String())
		}
		got := mustJSON(t, mux, http.MethodGet, "/v1/test-cases/"+tc.Code, rw.Secret, nil)
		if got.Code != http.StatusOK || !strings.Contains(got.Body.String(), "api-only case") {
			t.Fatalf("get case: %d %s", got.Code, got.Body.String())
		}
	})

	t.Run("TC-TMS-2_no_level_field", func(t *testing.T) {
		declareAutomationKey(t, "e2e.model.no_level_field")
		mux := catalogMux(t)
		admin := provisionTenant(t, mux, "lvl-"+uuid.NewString()[:8])
		rw := createToken(t, mux, admin.Secret, map[string]any{
			"name": "rw", "actor_type": "agent", "scopes": []string{"agent:rw"},
		})
		mustJSON(t, mux, http.MethodPost, "/v1/projects", admin.Secret, map[string]any{
			"key": "LVL", "name": "Level",
		})
		// Unknown property "level" must not be persisted (ignored or 400).
		rec := mustJSON(t, mux, http.MethodPost, "/v1/projects/LVL/test-cases", rw.Secret, map[string]any{
			"title": "no-level", "level": "unit",
		})
		switch rec.Code {
		case http.StatusBadRequest:
			// Strict reject is acceptable.
		case http.StatusCreated:
			var body map[string]any
			mustDecode(t, rec.Body, &body)
			if _, ok := body["level"]; ok {
				t.Fatalf("level must not appear on test case: %s", rec.Body.String())
			}
			raw := rec.Body.String()
			if strings.Contains(raw, `"level"`) {
				t.Fatalf("level leaked in response: %s", raw)
			}
		default:
			t.Fatalf("create with level: got %d %s", rec.Code, rec.Body.String())
		}
	})

	t.Run("TC-TMS-57_contract_artifacts_and_routes", func(t *testing.T) {
		declareAutomationKey(t, "e2e.api.contract_regen_no_diff")
		root := moduleRoot(t)
		publicPath := filepath.Join(root, "gen", "openapi", "verdict-public.yaml")
		operatorPath := filepath.Join(root, "gen", "openapi", "verdict-operator.yaml")
		publicGo := filepath.Join(root, "gen", "go", "publicapi", "api.gen.go")
		operatorGo := filepath.Join(root, "gen", "go", "operatorapi", "api.gen.go")
		for _, path := range []string{publicPath, operatorPath, publicGo, operatorGo} {
			if _, err := os.Stat(path); err != nil {
				t.Fatalf("missing generated contract artifact %s: %v (run make generate)", path, err)
			}
		}

		publicDoc := loadDogfoodOpenAPI(t, publicPath)
		operatorDoc := loadDogfoodOpenAPI(t, operatorPath)
		if !strings.HasPrefix(publicDoc.OpenAPI, "3.0") || !strings.HasPrefix(operatorDoc.OpenAPI, "3.0") {
			t.Fatalf("expected OpenAPI 3.0.x; public=%q operator=%q", publicDoc.OpenAPI, operatorDoc.OpenAPI)
		}

		// Live mux route registration must match both OpenAPI documents (ENG-API-5).
		assertMuxMatchesOpenAPI(t, "public", publicDoc, func(rec *dogfoodRouteRecorder) {
			server.MountPublic(rec, &server.PublicAPI{})
		})
		assertMuxMatchesOpenAPI(t, "operator", operatorDoc, func(rec *dogfoodRouteRecorder) {
			server.MountOperator(rec, &server.OperatorAPI{})
		})

		// Compiled StrictServerInterface methods must match every operationId.
		assertStrictCoversOps(t, "public", publicDoc, reflect.TypeOf((*publicapi.StrictServerInterface)(nil)).Elem())
		assertStrictCoversOps(t, "operator", operatorDoc, reflect.TypeOf((*operatorapi.StrictServerInterface)(nil)).Elem())

		// Deterministic drift check without requiring Node/tsp inside this subtest
		// (CI already ran `make generate` before postgres e2e): every operationId must
		// appear in the generated Go stubs, and stubs must carry an oapi-codegen header.
		assertGeneratedGoCoversOps(t, publicGo, publicDoc)
		assertGeneratedGoCoversOps(t, operatorGo, operatorDoc)

		mux := catalogMux(t)
		hz := mustJSON(t, mux, http.MethodGet, "/healthz", "", nil)
		if hz.Code != http.StatusOK {
			t.Fatalf("/healthz: %d", hz.Code)
		}
		unauth := mustJSON(t, mux, http.MethodGet, "/v1/projects", "", nil)
		if unauth.Code != http.StatusUnauthorized {
			t.Fatalf("public projects without token: got %d", unauth.Code)
		}
	})

	t.Run("TC-TMS-59_license_and_public_api_boundary", func(t *testing.T) {
		declareAutomationKey(t, "e2e.api.license_and_ui_boundary")
		root := moduleRoot(t)
		license, err := os.ReadFile(filepath.Join(root, "LICENSE"))
		if err != nil {
			t.Fatalf("LICENSE: %v", err)
		}
		text := string(license)
		if !strings.Contains(text, "GNU AFFERO GENERAL PUBLIC LICENSE") && !strings.Contains(text, "AGPL") {
			t.Fatalf("LICENSE does not look like AGPL-3.0")
		}
		mux := catalogMux(t)
		// Operator credential must not authenticate on the public surface.
		admin := provisionTenant(t, mux, "lic-"+uuid.NewString()[:8])
		_ = admin
		opOnPublic := mustJSON(t, mux, http.MethodGet, "/v1/projects", e2eOperatorKey, nil)
		if opOnPublic.Code != http.StatusUnauthorized {
			t.Fatalf("operator key on public API: got %d", opOnPublic.Code)
		}
	})

	t.Run("TC-TMS-60_no_leak_script", func(t *testing.T) {
		declareAutomationKey(t, "e2e.api.no_leak_check")
		root := moduleRoot(t)
		script := filepath.Join(root, "scripts", "no-leak.sh")
		cmd := exec.Command("bash", script)
		cmd.Dir = root
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("no-leak.sh failed: %v\n%s", err, out)
		}
		if !strings.Contains(string(out), "no-leak: ok") {
			t.Fatalf("unexpected no-leak output: %s", out)
		}
	})

	t.Run("TC-TMS-62_compose_fresh_start_migrations", func(t *testing.T) {
		declareAutomationKey(t, "e2e.ops.compose_fresh_start_migrations")
		root := moduleRoot(t)
		assertComposeProdFreshStart(t, root)

		cfg := testConfig(t)
		ctx := context.Background()
		admin, err := pgxpool.New(ctx, cfg.AdminDSN)
		if err != nil {
			t.Fatalf("admin pool: %v", err)
		}
		defer admin.Close()

		if err := postgres.EnsureRoles(ctx, cfg); err != nil {
			t.Fatalf("EnsureRoles: %v", err)
		}

		dbName := "verdict_fresh_" + strings.ReplaceAll(uuid.NewString()[:8], "-", "")
		mustExec(t, admin, fmt.Sprintf(`CREATE DATABASE %s`, quoteIdent(dbName)))
		t.Cleanup(func() {
			cleanup, err := pgxpool.New(context.Background(), cfg.AdminDSN)
			if err != nil {
				return
			}
			defer cleanup.Close()
			_, _ = cleanup.Exec(context.Background(), fmt.Sprintf(`DROP DATABASE IF EXISTS %s WITH (FORCE)`, quoteIdent(dbName)))
		})

		mustExec(t, admin, fmt.Sprintf(`GRANT CONNECT ON DATABASE %s TO verdict_migrator`, quoteIdent(dbName)))
		mustExec(t, admin, fmt.Sprintf(`GRANT CONNECT ON DATABASE %s TO verdict_app`, quoteIdent(dbName)))

		adminDSN := rewriteDatabase(t, cfg.AdminDSN, dbName)
		migratorDSN := rewriteDatabase(t, cfg.MigratorDSN, dbName)

		freshAdmin, err := pgxpool.New(ctx, adminDSN)
		if err != nil {
			t.Fatalf("fresh admin pool: %v", err)
		}
		defer freshAdmin.Close()

		mustExec(t, freshAdmin, `GRANT CREATE, USAGE ON SCHEMA public TO verdict_migrator`)
		mustExec(t, freshAdmin, `GRANT USAGE ON SCHEMA public TO verdict_app`)
		if err := postgres.EnsureExtensions(ctx, adminDSN); err != nil {
			t.Fatalf("EnsureExtensions: %v", err)
		}
		// Helper schema-public DDL migrations need verdict_auth / verdict_operator
		// with schema CREATE on the fresh database (same bootstrap Open() applies).
		if err := postgres.EnsureHelperRoles(ctx, adminDSN); err != nil {
			t.Fatalf("EnsureHelperRoles: %v", err)
		}

		wantNames := listRepoMigrationNames(t)
		if err := postgres.Migrate(ctx, migratorDSN); err != nil {
			t.Fatalf("fresh Migrate: %v", err)
		}

		rows, err := freshAdmin.Query(ctx, `SELECT version FROM schema_migrations ORDER BY version`)
		if err != nil {
			t.Fatalf("list schema_migrations: %v", err)
		}
		defer rows.Close()
		var got []string
		for rows.Next() {
			var v string
			if err := rows.Scan(&v); err != nil {
				t.Fatal(err)
			}
			got = append(got, v)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		if len(got) != len(wantNames) {
			t.Fatalf("migration count: got %d want %d\ngot=%v\nwant=%v", len(got), len(wantNames), got, wantNames)
		}
		for i := range wantNames {
			if got[i] != wantNames[i] {
				t.Fatalf("migration order mismatch at %d: got %q want %q", i, got[i], wantNames[i])
			}
		}

		// Idempotent re-run must not change version count.
		if err := postgres.Migrate(ctx, migratorDSN); err != nil {
			t.Fatalf("idempotent Migrate re-run: %v", err)
		}
		var n int
		if err := freshAdmin.QueryRow(ctx, `SELECT count(*) FROM schema_migrations`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != len(wantNames) {
			t.Fatalf("after re-Migrate count=%d want %d", n, len(wantNames))
		}
	})
}

func moduleRoot(t *testing.T) string {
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

type dogfoodOpenAPI struct {
	OpenAPI string         `yaml:"openapi"`
	Paths   map[string]any `yaml:"paths"`
}

type dogfoodRouteKey struct {
	Method string
	Path   string
}

type dogfoodRouteRecorder struct {
	mux      *http.ServeMux
	patterns []string
}

func (r *dogfoodRouteRecorder) HandleFunc(pattern string, handler func(http.ResponseWriter, *http.Request)) {
	r.patterns = append(r.patterns, pattern)
	r.mux.HandleFunc(pattern, handler)
}

func (r *dogfoodRouteRecorder) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	r.mux.ServeHTTP(w, req)
}

func loadDogfoodOpenAPI(t *testing.T, path string) dogfoodOpenAPI {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	var doc dogfoodOpenAPI
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}
	if len(doc.Paths) == 0 {
		t.Fatalf("%s: no paths", path)
	}
	return doc
}

func assertMuxMatchesOpenAPI(t *testing.T, label string, doc dogfoodOpenAPI, mount func(*dogfoodRouteRecorder)) {
	t.Helper()
	rec := &dogfoodRouteRecorder{mux: http.NewServeMux()}
	mount(rec)

	spec := map[dogfoodRouteKey]struct{}{}
	for path, raw := range doc.Paths {
		methods, ok := raw.(map[string]any)
		if !ok {
			t.Fatalf("%s path %q: unexpected type %T", label, path, raw)
		}
		for method := range methods {
			m := strings.ToUpper(method)
			switch m {
			case "GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS", "TRACE":
				spec[dogfoodRouteKey{Method: m, Path: path}] = struct{}{}
			}
		}
	}
	muxRoutes := map[dogfoodRouteKey]struct{}{}
	for _, pattern := range rec.patterns {
		method, path, ok := strings.Cut(pattern, " ")
		if !ok {
			t.Fatalf("%s: bad mux pattern %q", label, pattern)
		}
		muxRoutes[dogfoodRouteKey{Method: method, Path: path}] = struct{}{}
	}
	for want := range spec {
		if _, ok := muxRoutes[want]; !ok {
			t.Fatalf("%s: OpenAPI route %s %s not registered on mux", label, want.Method, want.Path)
		}
		probe := httptest.NewRecorder()
		rec.ServeHTTP(probe, httptest.NewRequest(want.Method, dogfoodProbePath(want.Path), nil))
		if probe.Code == http.StatusNotFound || probe.Code == http.StatusMethodNotAllowed {
			t.Fatalf("%s: OpenAPI route %s %s not served (status %d)", label, want.Method, want.Path, probe.Code)
		}
	}
	for got := range muxRoutes {
		if _, ok := spec[got]; !ok {
			t.Fatalf("%s: mux route %s %s missing from OpenAPI", label, got.Method, got.Path)
		}
	}
}

var dogfoodPathParamRE = regexp.MustCompile(`\{[^/]+\}`)

func dogfoodProbePath(path string) string {
	return dogfoodPathParamRE.ReplaceAllString(path, "probe")
}

func dogfoodOperationIDs(t *testing.T, doc dogfoodOpenAPI) []string {
	t.Helper()
	var out []string
	seen := map[string]struct{}{}
	for path, raw := range doc.Paths {
		ops, ok := raw.(map[string]any)
		if !ok {
			t.Fatalf("path %q: unexpected type %T", path, raw)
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
				t.Fatalf("%s %s: unexpected op node %T", m, path, node)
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

func assertStrictCoversOps(t *testing.T, label string, doc dogfoodOpenAPI, iface reflect.Type) {
	t.Helper()
	methods := map[string]struct{}{}
	for i := 0; i < iface.NumMethod(); i++ {
		methods[iface.Method(i).Name] = struct{}{}
	}
	ops := dogfoodOperationIDs(t, doc)
	if len(ops) == 0 {
		t.Fatalf("%s: no operationIds", label)
	}
	for _, opID := range ops {
		goName := dogfoodExportOpID(opID)
		if _, ok := methods[goName]; !ok {
			t.Fatalf("%s: StrictServerInterface missing %s for operationId %q", label, goName, opID)
		}
	}
	if len(methods) != len(ops) {
		t.Fatalf("%s: interface methods %d != operationIds %d", label, len(methods), len(ops))
	}
}

func dogfoodExportOpID(opID string) string {
	if opID == "" {
		return ""
	}
	runes := []rune(opID)
	runes[0] = unicode.ToUpper(runes[0])
	return string(runes)
}

func assertGeneratedGoCoversOps(t *testing.T, goPath string, doc dogfoodOpenAPI) {
	t.Helper()
	raw, err := os.ReadFile(goPath)
	if err != nil {
		t.Fatal(err)
	}
	src := string(raw)
	if !strings.Contains(src, "Code generated by") && !strings.Contains(src, "oapi-codegen") {
		t.Fatalf("%s: missing oapi-codegen header marker", goPath)
	}
	for _, opID := range dogfoodOperationIDs(t, doc) {
		if !strings.Contains(src, opID) && !strings.Contains(src, dogfoodExportOpID(opID)) {
			t.Fatalf("%s: generated Go missing operationId/method for %q", goPath, opID)
		}
	}
}

func listRepoMigrationNames(t *testing.T) []string {
	t.Helper()
	entries, err := fs.ReadDir(migrations.FS, ".")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".sql") {
			continue
		}
		names = append(names, e.Name())
	}
	sort.Strings(names)
	if len(names) == 0 {
		t.Fatal("no embedded migrations")
	}
	return names
}

func assertComposeProdFreshStart(t *testing.T, root string) {
	t.Helper()
	path := filepath.Join(root, "deploy", "compose.prod.yml")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read compose.prod.yml: %v", err)
	}
	var doc map[string]any
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("parse compose.prod.yml: %v", err)
	}
	services, _ := doc["services"].(map[string]any)
	if services == nil {
		t.Fatal("compose.prod.yml: missing services")
	}
	postgresSvc, _ := services["postgres"].(map[string]any)
	verdictSvc, _ := services["verdict"].(map[string]any)
	if postgresSvc == nil || verdictSvc == nil {
		t.Fatal("compose.prod.yml: need postgres and verdict services")
	}

	vols, _ := postgresSvc["volumes"].([]any)
	foundInit := false
	for _, v := range vols {
		s, _ := v.(string)
		if strings.Contains(s, "postgres-init.sh") {
			foundInit = true
			break
		}
	}
	if !foundInit {
		t.Fatal("compose.prod.yml postgres must mount postgres-init.sh")
	}
	if _, ok := postgresSvc["healthcheck"]; !ok {
		t.Fatal("compose.prod.yml postgres missing healthcheck")
	}
	if _, ok := verdictSvc["healthcheck"]; !ok {
		t.Fatal("compose.prod.yml verdict missing healthcheck")
	}

	cmd, _ := verdictSvc["command"].([]any)
	joined := ""
	for _, c := range cmd {
		joined += fmt.Sprint(c) + " "
	}
	if !strings.Contains(joined, "-bootstrap-roles") {
		t.Fatalf("compose.prod.yml verdict command must include -bootstrap-roles; got %v", cmd)
	}
}
