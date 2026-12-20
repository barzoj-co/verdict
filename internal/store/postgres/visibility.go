package postgres

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// UntestedCase is an expected snapshot case with no current result.
type UntestedCase struct {
	CaseID   uuid.UUID
	CaseCode string
}

// CaseHistoryEntry is one current result for a case across runs (newest-first).
type CaseHistoryEntry struct {
	RunID      uuid.UUID
	Source     string
	Branch     *string
	CommitSHA  *string
	Status     string
	Reporter   string
	RecordedAt time.Time
}

// FailingTestCase is a project case whose latest current result is failed/error.
type FailingTestCase struct {
	CaseID       uuid.UUID
	CaseCode     string
	Title        string
	LatestStatus string
	RunID        uuid.UUID
	Branch       *string
	RecordedAt   time.Time
}

// FlakyTestCase is a project case with both passed and failed/error in a window.
type FlakyTestCase struct {
	CaseID      uuid.UUID
	CaseCode    string
	Title       string
	Window      int32
	PassedCount int32
	FailedCount int32
	Statuses    []string
}

// ListCaseHistoryParams filters per-case history.
type ListCaseHistoryParams struct {
	Branch string
	Limit  int
}

// ListFailingTestsParams filters the failing-tests list.
type ListFailingTestsParams struct {
	Branch string
	Limit  int
}

// ListFlakyTestsParams filters the flaky-tests list.
type ListFlakyTestsParams struct {
	Branch string
	Window int
	Limit  int
}

// ListCaseHistory returns current results for a case across runs, newest first.
func (s *Store) ListCaseHistory(ctx context.Context, tenantID, caseID uuid.UUID, p ListCaseHistoryParams) ([]CaseHistoryEntry, error) {
	if p.Limit <= 0 || p.Limit > 100 {
		p.Limit = 20
	}
	var out []CaseHistoryEntry
	err := s.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT trs.run_id, tr.source, tr.git_branch, tr.git_sha,
			       trs.status, trs.reporter, trs.created_at
			FROM test_results trs
			JOIN test_runs tr
			  ON tr.tenant_id = trs.tenant_id AND tr.id = trs.run_id
			JOIN projects p
			  ON p.tenant_id = tr.tenant_id AND p.id = tr.project_id AND p.deleted_at IS NULL
			WHERE trs.test_case_id = $1
			  AND trs.is_current
			  AND tr.deleted_at IS NULL
			  AND ($2 = '' OR tr.git_branch = $2)
			ORDER BY trs.created_at DESC, trs.id DESC
			LIMIT $3`, caseID, p.Branch, p.Limit)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var e CaseHistoryEntry
			if err := rows.Scan(&e.RunID, &e.Source, &e.Branch, &e.CommitSHA, &e.Status, &e.Reporter, &e.RecordedAt); err != nil {
				return err
			}
			out = append(out, e)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, fmt.Errorf("postgres: list case history: %w", err)
	}
	if out == nil {
		out = []CaseHistoryEntry{}
	}
	return out, nil
}

// ListFailingTests lists project cases whose latest current result is failed or error.
func (s *Store) ListFailingTests(ctx context.Context, tenantID, projectID uuid.UUID, p ListFailingTestsParams) ([]FailingTestCase, error) {
	if p.Limit <= 0 || p.Limit > 200 {
		p.Limit = 50
	}
	var out []FailingTestCase
	err := s.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			WITH latest AS (
				SELECT DISTINCT ON (trs.test_case_id)
					trs.test_case_id,
					tc.code,
					tc.title,
					trs.status,
					trs.run_id,
					tr.git_branch,
					trs.created_at
				FROM test_results trs
				JOIN test_runs tr
				  ON tr.tenant_id = trs.tenant_id AND tr.id = trs.run_id
				JOIN test_cases tc
				  ON tc.tenant_id = trs.tenant_id AND tc.id = trs.test_case_id
				WHERE tr.project_id = $1
				  AND tr.deleted_at IS NULL
				  AND tc.deleted_at IS NULL
				  AND tc.project_id = $1
				  AND trs.is_current
				  AND ($2 = '' OR tr.git_branch = $2)
				ORDER BY trs.test_case_id, trs.created_at DESC, trs.id DESC
			)
			SELECT test_case_id, code, title, status, run_id, git_branch, created_at
			FROM latest
			WHERE status IN ('failed', 'error')
			ORDER BY created_at DESC, test_case_id DESC
			LIMIT $3`, projectID, p.Branch, p.Limit)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var e FailingTestCase
			if err := rows.Scan(&e.CaseID, &e.CaseCode, &e.Title, &e.LatestStatus, &e.RunID, &e.Branch, &e.RecordedAt); err != nil {
				return err
			}
			out = append(out, e)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, fmt.Errorf("postgres: list failing tests: %w", err)
	}
	if out == nil {
		out = []FailingTestCase{}
	}
	return out, nil
}

// ListFlakyTests lists project cases with both passed and failed/error in the last N results.
func (s *Store) ListFlakyTests(ctx context.Context, tenantID, projectID uuid.UUID, p ListFlakyTestsParams) ([]FlakyTestCase, error) {
	if p.Window < 2 || p.Window > 50 {
		p.Window = 10
	}
	if p.Limit <= 0 || p.Limit > 200 {
		p.Limit = 50
	}
	var out []FlakyTestCase
	err := s.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			WITH ranked AS (
				SELECT
					trs.test_case_id,
					tc.code,
					tc.title,
					trs.status,
					ROW_NUMBER() OVER (
						PARTITION BY trs.test_case_id
						ORDER BY trs.created_at DESC, trs.id DESC
					) AS rn
				FROM test_results trs
				JOIN test_runs tr
				  ON tr.tenant_id = trs.tenant_id AND tr.id = trs.run_id
				JOIN test_cases tc
				  ON tc.tenant_id = trs.tenant_id AND tc.id = trs.test_case_id
				WHERE tr.project_id = $1
				  AND tr.deleted_at IS NULL
				  AND tc.deleted_at IS NULL
				  AND tc.project_id = $1
				  AND trs.is_current
				  AND ($2 = '' OR tr.git_branch = $2)
			),
			windowed AS (
				SELECT
					test_case_id,
					code,
					title,
					array_agg(status ORDER BY rn) AS statuses,
					count(*) FILTER (WHERE status = 'passed')::int AS passed_count,
					count(*) FILTER (WHERE status IN ('failed', 'error'))::int AS failed_count
				FROM ranked
				WHERE rn <= $3
				GROUP BY test_case_id, code, title
			)
			SELECT test_case_id, code, title, statuses, passed_count, failed_count
			FROM windowed
			WHERE passed_count > 0 AND failed_count > 0
			ORDER BY code
			LIMIT $4`, projectID, p.Branch, p.Window, p.Limit)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var e FlakyTestCase
			var statuses []string
			if err := rows.Scan(&e.CaseID, &e.CaseCode, &e.Title, &statuses, &e.PassedCount, &e.FailedCount); err != nil {
				return err
			}
			e.Window = int32(p.Window) // #nosec G115 -- window is clamped to 2..50
			e.Statuses = statuses
			if e.Statuses == nil {
				e.Statuses = []string{}
			}
			out = append(out, e)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, fmt.Errorf("postgres: list flaky tests: %w", err)
	}
	if out == nil {
		out = []FlakyTestCase{}
	}
	return out, nil
}

func loadUntestedCases(ctx context.Context, tx pgx.Tx, runID uuid.UUID) ([]UntestedCase, error) {
	rows, err := tx.Query(ctx, `
		SELECT exp.test_case_id, exp.test_case_code
		FROM test_run_expected_cases exp
		LEFT JOIN test_results trs
		  ON trs.tenant_id = exp.tenant_id
		 AND trs.run_id = exp.run_id
		 AND trs.test_case_id = exp.test_case_id
		 AND trs.is_current
		WHERE exp.run_id = $1
		  AND trs.id IS NULL
		ORDER BY exp.test_case_code, exp.test_case_id`, runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]UntestedCase, 0)
	for rows.Next() {
		var u UntestedCase
		if err := rows.Scan(&u.CaseID, &u.CaseCode); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}
