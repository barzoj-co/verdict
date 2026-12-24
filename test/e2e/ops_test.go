//go:build e2e

package e2e_test

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestOpsPerformance100kCases(t *testing.T) {
	declareAutomationKey(t, "e2e.ops.performance_100k_cases")
	// Default keeps CI fast. Full dogfooding benchmark:
	//   VERDICT_PERF_CASE_COUNT=100000 go test -tags=e2e -run TestOpsPerformance100kCases ./test/e2e/ -count=1
	n := perfCaseCount(t)
	cfg := testConfig(t)
	ctx := context.Background()

	admin, err := pgxpool.New(ctx, cfg.AdminDSN)
	if err != nil {
		t.Fatalf("admin pool: %v", err)
	}
	defer admin.Close()

	mux := catalogMux(t)
	adminTok := provisionTenant(t, mux, "perf-"+uuid.NewString()[:8])
	rwTok := createToken(t, mux, adminTok.Secret, map[string]any{
		"name": "rw", "actor_type": "agent", "scopes": []string{"agent:rw"},
	})
	roTok := createToken(t, mux, adminTok.Secret, map[string]any{
		"name": "ro", "actor_type": "agent", "scopes": []string{"agent:ro"},
	})

	mustJSON(t, mux, http.MethodPost, "/v1/projects", adminTok.Secret, map[string]any{"key": "PERF", "name": "Perf"})
	suite := mustCreateSuite(t, mux, rwTok.Secret, "PERF", "Perf root", nil)
	seed := mustCreateCase(t, mux, rwTok.Secret, "PERF", map[string]any{
		"title": "seed case for issue", "status": "active", "suite_ref": suite.Code,
		"automation_key": "perf.seed", "tags": []string{"perf"},
	})
	link := mustJSON(t, mux, http.MethodPost, "/v1/test-cases/"+seed.Code+"/issue-links", rwTok.Secret, map[string]any{
		"provider": "jira", "issue_key": "PERF-1", "link_type": "requirement",
	})
	if link.Code != http.StatusCreated && link.Code != http.StatusOK {
		t.Fatalf("issue link: %d %s", link.Code, link.Body.String())
	}

	projectID := projectID(t, mux, adminTok.Secret, "PERF")
	tenantID, err := uuid.Parse(adminTok.TenantID)
	if err != nil {
		t.Fatalf("tenant id: %v", err)
	}
	suiteID, err := uuid.Parse(suite.ID)
	if err != nil {
		t.Fatalf("suite id: %v", err)
	}
	projUUID, err := uuid.Parse(projectID)
	if err != nil {
		t.Fatalf("project id: %v", err)
	}

	t.Logf("bulk-loading %d cases via COPY (set VERDICT_PERF_CASE_COUNT=100000 for full benchmark)", n)
	bulkInsertCases(t, admin, tenantID, projUUID, suiteID, "PERF", n)

	// Warmup
	_ = mustJSON(t, mux, http.MethodGet, "/v1/search/test-cases?project=PERF&q=perf&limit=20", roTok.Secret, nil)
	_ = mustJSON(t, mux, http.MethodGet, "/v1/issues/coverage?issue_key=PERF-1&provider=jira", roTok.Secret, nil)

	searchSamples := make([]time.Duration, 0, 20)
	coverageSamples := make([]time.Duration, 0, 20)
	for i := 0; i < 20; i++ {
		start := time.Now()
		rec := mustJSON(t, mux, http.MethodGet, "/v1/search/test-cases?project=PERF&q=perf.case&limit=50", roTok.Secret, nil)
		searchSamples = append(searchSamples, time.Since(start))
		if rec.Code != http.StatusOK {
			t.Fatalf("search: %d %s", rec.Code, rec.Body.String())
		}

		start = time.Now()
		cov := mustJSON(t, mux, http.MethodGet, "/v1/issues/coverage?issue_key=PERF-1&provider=jira", roTok.Secret, nil)
		coverageSamples = append(coverageSamples, time.Since(start))
		if cov.Code != http.StatusOK {
			t.Fatalf("coverage: %d %s", cov.Code, cov.Body.String())
		}
	}

	searchP95 := percentile(searchSamples, 95)
	coverageP95 := percentile(coverageSamples, 95)
	t.Logf("search p95=%s coverage p95=%s (n=%d cases)", searchP95, coverageP95, n)

	// At full 100k scale enforce the REQ-OPS-004 budgets; smaller CI loads still
	// exercise the indexed paths with a looser ceiling so flakes stay rare.
	searchBudget := 200 * time.Millisecond
	coverageBudget := 300 * time.Millisecond
	if n < 100_000 {
		searchBudget = 2 * time.Second
		coverageBudget = 2 * time.Second
	}
	if searchP95 > searchBudget {
		t.Fatalf("search p95 %s exceeds budget %s", searchP95, searchBudget)
	}
	if coverageP95 > coverageBudget {
		t.Fatalf("coverage p95 %s exceeds budget %s", coverageP95, coverageBudget)
	}
}

func TestOpsBackupRestore(t *testing.T) {
	declareAutomationKey(t, "e2e.ops.backup_restore")
	cfg := testConfig(t)
	ctx := context.Background()

	if _, err := exec.LookPath("pg_dump"); err != nil {
		t.Skip("pg_dump not available")
	}
	if _, err := exec.LookPath("psql"); err != nil {
		t.Skip("psql not available")
	}

	mux := catalogMux(t)
	adminTok := provisionTenant(t, mux, "bak-"+uuid.NewString()[:8])
	rwTok := createToken(t, mux, adminTok.Secret, map[string]any{
		"name": "rw", "actor_type": "agent", "scopes": []string{"agent:rw"},
	})
	mustJSON(t, mux, http.MethodPost, "/v1/projects", adminTok.Secret, map[string]any{"key": "BAK", "name": "Backup"})
	suite := mustCreateSuite(t, mux, rwTok.Secret, "BAK", "Bak root", nil)
	tc := mustCreateCase(t, mux, rwTok.Secret, "BAK", map[string]any{
		"title": "backup case", "status": "active", "suite_ref": suite.Code,
		"automation_key": "e2e.ops.backup_marker",
	})
	runRec := mustJSON(t, mux, http.MethodPost, "/v1/projects/BAK/runs", rwTok.Secret, map[string]any{
		"name": "bak-run", "source": "manual", "case_ids": []string{tc.ID},
	})
	if runRec.Code != http.StatusCreated {
		t.Fatalf("create run: %d %s", runRec.Code, runRec.Body.String())
	}
	var run runDTO
	mustDecode(t, runRec.Body, &run)
	mustJSON(t, mux, http.MethodPost, "/v1/runs/"+run.ID+"/results", rwTok.Secret, map[string]any{
		"case_id": tc.ID, "status": "passed",
	})

	dir := t.TempDir()
	dumpPath := filepath.Join(dir, "verdict-backup.sql")
	adminURL, err := url.Parse(cfg.AdminDSN)
	if err != nil {
		t.Fatalf("parse admin dsn: %v", err)
	}
	srcDB := strings.TrimPrefix(adminURL.Path, "/")
	if srcDB == "" {
		t.Fatal("admin DSN missing database name")
	}
	restoreDB := "verdict_restore_" + strings.ReplaceAll(uuid.NewString()[:8], "-", "")

	env := dumpEnv(adminURL)
	dump := exec.Command("pg_dump", "-d", cfg.AdminDSN, "--no-owner", "--no-acl", "-f", dumpPath)
	dump.Env = append(os.Environ(), env...)
	if out, err := dump.CombinedOutput(); err != nil {
		t.Fatalf("pg_dump: %v\n%s", err, out)
	}
	// Newer client pg_dump (PG 17+) may emit SET transaction_timeout, which
	// PostgreSQL 16 does not recognize. Strip unknown GUCs so restore into PG 16 works.
	if err := stripUnknownDumpGUCs(dumpPath); err != nil {
		t.Fatalf("sanitize dump: %v", err)
	}

	create := exec.Command("psql", cfg.AdminDSN, "-v", "ON_ERROR_STOP=1", "-c",
		fmt.Sprintf("CREATE DATABASE %s", restoreDB))
	create.Env = append(os.Environ(), env...)
	if out, err := create.CombinedOutput(); err != nil {
		t.Fatalf("create restore db: %v\n%s", out, err)
	}
	t.Cleanup(func() {
		drop := exec.Command("psql", cfg.AdminDSN, "-c", fmt.Sprintf("DROP DATABASE IF EXISTS %s WITH (FORCE)", restoreDB))
		drop.Env = append(os.Environ(), env...)
		_ = drop.Run()
	})

	restoreURL := *adminURL
	restoreURL.Path = "/" + restoreDB
	restoreDSN := restoreURL.String()
	restore := exec.Command("psql", restoreDSN, "-v", "ON_ERROR_STOP=1", "-f", dumpPath)
	restore.Env = append(os.Environ(), env...)
	if out, err := restore.CombinedOutput(); err != nil {
		t.Fatalf("psql restore: %v\n%s", err, out)
	}

	// Smoke against restored data using admin (schema owner) with tenant GUC.
	pool, err := pgxpool.New(ctx, restoreDSN)
	if err != nil {
		t.Fatalf("restore pool: %v", err)
	}
	defer pool.Close()

	tenantID, err := uuid.Parse(adminTok.TenantID)
	if err != nil {
		t.Fatalf("tenant: %v", err)
	}
	var caseCount int
	err = pool.QueryRow(ctx, `
		SELECT count(*) FROM test_cases
		WHERE tenant_id = $1 AND automation_key = 'e2e.ops.backup_marker' AND deleted_at IS NULL`,
		tenantID).Scan(&caseCount)
	if err != nil {
		t.Fatalf("restored case query: %v", err)
	}
	if caseCount != 1 {
		t.Fatalf("restored case count=%d", caseCount)
	}
	var resultCount int
	err = pool.QueryRow(ctx, `
		SELECT count(*) FROM test_results
		WHERE tenant_id = $1 AND is_current AND status = 'passed'`, tenantID).Scan(&resultCount)
	if err != nil {
		t.Fatalf("restored result query: %v", err)
	}
	if resultCount < 1 {
		t.Fatalf("restored results missing")
	}

	// Also verify the live API still serves the original instance (smoke subset).
	health := mustJSON(t, mux, http.MethodGet, "/healthz", "", nil)
	if health.Code != http.StatusOK {
		t.Fatalf("health after backup: %d", health.Code)
	}
	got := mustJSON(t, mux, http.MethodGet, "/v1/test-cases/"+tc.Code, rwTok.Secret, nil)
	if got.Code != http.StatusOK {
		t.Fatalf("original case after backup: %d %s", got.Code, got.Body.String())
	}
}

func perfCaseCount(t *testing.T) int {
	t.Helper()
	raw := strings.TrimSpace(os.Getenv("VERDICT_PERF_CASE_COUNT"))
	if raw == "" {
		return 1000
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 {
		t.Fatalf("VERDICT_PERF_CASE_COUNT must be a positive integer, got %q", raw)
	}
	return n
}

func bulkInsertCases(t *testing.T, admin *pgxpool.Pool, tenantID, projectID, suiteID uuid.UUID, projectKey string, n int) {
	t.Helper()
	ctx := context.Background()
	// Reserve case_seq so codes stay unique with API-created rows.
	var start int
	if err := admin.QueryRow(ctx, `
		UPDATE projects SET case_seq = case_seq + $1
		WHERE tenant_id = $2 AND id = $3
		RETURNING case_seq - $1`, n, tenantID, projectID).Scan(&start); err != nil {
		t.Fatalf("reserve case_seq: %v", err)
	}

	rows := make([][]any, 0, n)
	now := time.Now().UTC()
	for i := 1; i <= n; i++ {
		seq := start + i
		id := uuid.New()
		code := fmt.Sprintf("TC-%s-%d", projectKey, seq)
		rows = append(rows, []any{
			tenantID, id, projectID, suiteID, code,
			fmt.Sprintf("perf case %d", i),
			"bulk loaded for REQ-OPS-004",
			"",
			`[]`,
			"",
			"medium",
			"active",
			fmt.Sprintf("perf.case.%d", i),
			[]string{"perf"},
			1,
			now, "operator:e2e", now, "operator:e2e",
		})
	}
	_, err := admin.CopyFrom(ctx,
		pgx.Identifier{"test_cases"},
		[]string{
			"tenant_id", "id", "project_id", "suite_id", "code",
			"title", "description", "preconditions", "steps", "expected_result",
			"priority", "status", "automation_key", "tags", "current_revision",
			"created_at", "created_by", "updated_at", "updated_by",
		},
		pgx.CopyFromRows(rows),
	)
	if err != nil {
		t.Fatalf("COPY test_cases: %v", err)
	}
}

func percentile(samples []time.Duration, p int) time.Duration {
	if len(samples) == 0 {
		return 0
	}
	sorted := append([]time.Duration(nil), samples...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	idx := (p * len(sorted) / 100) - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= len(sorted) {
		idx = len(sorted) - 1
	}
	return sorted[idx]
}

func stripUnknownDumpGUCs(path string) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	lines := strings.Split(string(raw), "\n")
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		trim := strings.TrimSpace(line)
		if strings.HasPrefix(trim, "SET transaction_timeout") {
			continue
		}
		out = append(out, line)
	}
	return os.WriteFile(path, []byte(strings.Join(out, "\n")), 0o600)
}

func dumpEnv(u *url.URL) []string {
	var out []string
	if u.User != nil {
		if user := u.User.Username(); user != "" {
			out = append(out, "PGUSER="+user)
		}
		if pass, ok := u.User.Password(); ok {
			out = append(out, "PGPASSWORD="+pass)
		}
	}
	if u.Hostname() != "" {
		out = append(out, "PGHOST="+u.Hostname())
	}
	if u.Port() != "" {
		out = append(out, "PGPORT="+u.Port())
	}
	return out
}
