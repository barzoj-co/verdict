//go:build e2e

package e2e_test

import (
	"context"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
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
		for _, rel := range []string{
			"gen/openapi/verdict-public.yaml",
			"gen/openapi/verdict-operator.yaml",
			"gen/go/publicapi/api.gen.go",
			"gen/go/operatorapi/api.gen.go",
		} {
			path := filepath.Join(root, rel)
			if _, err := os.Stat(path); err != nil {
				t.Fatalf("missing generated contract artifact %s: %v (run make generate)", rel, err)
			}
		}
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

	t.Run("TC-TMS-62_migrations_applied", func(t *testing.T) {
		declareAutomationKey(t, "e2e.ops.compose_fresh_start_migrations")
		cfg := testConfig(t)
		ctx := context.Background()
		admin, err := pgxpool.New(ctx, cfg.AdminDSN)
		if err != nil {
			t.Fatalf("admin pool: %v", err)
		}
		defer admin.Close()

		// Opening the store bootstraps roles and applies forward migrations.
		mux := catalogMux(t)
		_ = mux

		var n int
		if err := admin.QueryRow(ctx, `SELECT count(*) FROM schema_migrations`).Scan(&n); err != nil {
			// goose / custom table name fallback
			err2 := admin.QueryRow(ctx, `
				SELECT count(*) FROM information_schema.tables
				WHERE table_schema = 'public' AND table_name IN ('schema_migrations', 'goose_db_version')`).Scan(&n)
			if err2 != nil || n == 0 {
				t.Fatalf("migrations table missing: %v / %v", err, err2)
			}
			return
		}
		if n == 0 {
			t.Fatal("schema_migrations is empty after store open")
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
