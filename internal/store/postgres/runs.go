package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

// TestRun is a frozen-scope execution record.
type TestRun struct {
	TenantID    uuid.UUID
	ID          uuid.UUID
	ProjectID   uuid.UUID
	ProjectKey  string
	SuiteID     *uuid.UUID
	ScopeKind   string
	ScopeFilter map[string]any
	Name        string
	Source      string
	Status      string
	Branch      *string
	CommitSHA   *string
	Release     *string
	PipelineURL *string
	StartedAt   time.Time
	FinishedAt  *time.Time
	CreatedBy   string
	Summary     TestRunSummary
}

// TestRunSummary holds frozen expected counts vs current results.
type TestRunSummary struct {
	Expected      int32
	Passed        int32
	Failed        int32
	Skipped       int32
	Blocked       int32
	Error         int32
	Untested      int32
	NotRun        int32 // alias of Untested (REQ-VIS-001)
	UnmappedCount int32
	UntestedCases []UntestedCase
}

// TestResult is an append-only result revision for a run case.
type TestResult struct {
	TenantID        uuid.UUID
	ID              uuid.UUID
	RunID           uuid.UUID
	CaseID          uuid.UUID
	CaseCode        string
	Status          string
	DurationMs      *int64
	Notes           *string
	ErrorMessage    *string
	ArtifactURL     *string
	StepResults     []map[string]any
	Reporter        string
	Duplicate       bool
	OccurrenceCount int32
	IsCurrent       bool
	SupersededBy    *uuid.UUID
	CreatedAt       time.Time
}

// CreateTestRunInput is the persistence create payload.
type CreateTestRunInput struct {
	ProjectID   uuid.UUID
	SuiteID     *uuid.UUID
	ScopeKind   string
	ScopeFilter map[string]any
	Name        string
	Source      string
	Branch      *string
	CommitSHA   *string
	Release     *string
	PipelineURL *string
	// CaseIDs is set for scope_kind=cases (already validated active + same project).
	CaseIDs []uuid.UUID
	// FilterTags / FilterStatus apply when scope_kind=filter.
	FilterTags   []string
	FilterStatus string
}

// ListTestRunsParams filters project runs.
type ListTestRunsParams struct {
	Branch string
	Source string
	Status string
	Limit  int
	Cursor string
}

// SubmitTestResultInput is one result row to insert.
type SubmitTestResultInput struct {
	CaseID       *uuid.UUID
	CaseCode     string
	Status       string
	DurationMs   *int64
	Notes        *string
	ErrorMessage *string
	ArtifactURL  *string
	StepResults  []map[string]any
	Reporter     string
	Actor        string
	ActorType    string
}

// ListTestResultsParams lists result revisions for a run.
type ListTestResultsParams struct {
	IncludeSuperseded bool
	Limit             int
	Cursor            string
}

var (
	// ErrOutsideSnapshot indicates a result for a case not in the frozen run set.
	ErrOutsideSnapshot = errors.New("postgres: case not in run snapshot")
	// ErrInvalidResultStatus indicates an unsupported result status.
	ErrInvalidResultStatus = errors.New("postgres: invalid result status")
)

var validResultStatuses = map[string]struct{}{
	"passed": {}, "failed": {}, "skipped": {}, "blocked": {}, "error": {},
}

// CreateTestRun freezes matching active cases into test_run_expected_cases.
func (s *Store) CreateTestRun(ctx context.Context, tenantID uuid.UUID, in CreateTestRunInput, actor, actorType string) (*TestRun, error) {
	var out TestRun
	err := s.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		run, err := createTestRunTx(ctx, tx, tenantID, in, actor, actorType)
		if err != nil {
			return err
		}
		out = *run
		return nil
	})
	if errors.Is(err, ErrNotFound) || errors.Is(err, ErrInvalidRef) {
		return nil, err
	}
	if err != nil {
		return nil, fmt.Errorf("postgres: create test run: %w", err)
	}
	return &out, nil
}

func createTestRunTx(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, in CreateTestRunInput, actor, actorType string) (*TestRun, error) {
	if err := lockLiveProject(ctx, tx, in.ProjectID); err != nil {
		return nil, err
	}
	var liveKey string
	if err := tx.QueryRow(ctx, `SELECT key FROM projects WHERE id = $1 AND deleted_at IS NULL`, in.ProjectID).Scan(&liveKey); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	_ = liveKey

	cases, err := resolveRunScopeCases(ctx, tx, in)
	if err != nil {
		return nil, err
	}

	filterJSON, err := json.Marshal(in.ScopeFilter)
	if err != nil {
		return nil, err
	}
	if in.ScopeFilter == nil {
		filterJSON = []byte(`{}`)
	}

	var suiteID any
	if in.SuiteID != nil {
		suiteID = *in.SuiteID
	}
	row := tx.QueryRow(ctx, `
			INSERT INTO test_runs (
				tenant_id, project_id, suite_id, name, source, status,
				git_branch, git_sha, release, ci_url, scope_kind, scope_filter,
				started_at, created_by
			) VALUES (
				$1, $2, $3, $4, $5, 'running',
				$6, $7, $8, $9, $10, $11::jsonb,
				now(), $12
			)
			RETURNING id, started_at`,
		tenantID, in.ProjectID, suiteID, in.Name, in.Source,
		in.Branch, in.CommitSHA, in.Release, in.PipelineURL,
		in.ScopeKind, string(filterJSON), actor,
	)
	var runID uuid.UUID
	var startedAt time.Time
	if err := row.Scan(&runID, &startedAt); err != nil {
		return nil, err
	}

	for _, c := range cases {
		if _, err := tx.Exec(ctx, `
				INSERT INTO test_run_expected_cases (
					tenant_id, run_id, test_case_id, test_case_code, test_case_revision, automation_key
				) VALUES ($1, $2, $3, $4, $5, $6)`,
			tenantID, runID, c.id, c.code, c.revision, c.automationKey,
		); err != nil {
			return nil, err
		}
	}

	if err := insertAudit(ctx, tx, tenantID, actor, actorType, "test_run.create", "test_run", runID.String(), map[string]any{
		"project_id": in.ProjectID.String(),
		"scope_kind": in.ScopeKind,
		"expected":   len(cases),
		"source":     in.Source,
	}); err != nil {
		return nil, err
	}

	var out TestRun
	if err := loadTestRun(ctx, tx, tenantID, runID, &out, true); err != nil {
		return nil, err
	}
	return &out, nil
}

type scopedCase struct {
	id            uuid.UUID
	code          string
	revision      int
	automationKey *string
}

func resolveRunScopeCases(ctx context.Context, tx pgx.Tx, in CreateTestRunInput) ([]scopedCase, error) {
	switch in.ScopeKind {
	case "suite":
		if in.SuiteID == nil {
			return nil, fmt.Errorf("%w: suite scope requires suite_id", ErrInvalidRef)
		}
		rows, err := tx.Query(ctx, `
			WITH RECURSIVE tree AS (
				SELECT id FROM test_suites
				WHERE id = $1 AND project_id = $2 AND deleted_at IS NULL
				UNION ALL
				SELECT c.id FROM test_suites c
				JOIN tree t ON c.parent_id = t.id
				WHERE c.project_id = $2 AND c.deleted_at IS NULL
			)
			SELECT tc.id, tc.code, tc.current_revision, tc.automation_key
			FROM test_cases tc
			WHERE tc.project_id = $2
			  AND tc.suite_id IN (SELECT id FROM tree)
			  AND tc.status = 'active'
			  AND tc.deleted_at IS NULL
			ORDER BY tc.code ASC`, *in.SuiteID, in.ProjectID)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		return scanScopedCases(rows)
	case "project":
		rows, err := tx.Query(ctx, `
			SELECT tc.id, tc.code, tc.current_revision, tc.automation_key
			FROM test_cases tc
			WHERE tc.project_id = $1
			  AND tc.status = 'active'
			  AND tc.deleted_at IS NULL
			ORDER BY tc.code ASC`, in.ProjectID)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		return scanScopedCases(rows)
	case "filter":
		// REQ-RUN-001: only active, non-deleted cases are snapshotted.
		if in.FilterStatus != "" && in.FilterStatus != "active" {
			return nil, fmt.Errorf("%w: filter status must be active for run snapshots", ErrInvalidRef)
		}
		args := []any{in.ProjectID}
		q := `
			SELECT tc.id, tc.code, tc.current_revision, tc.automation_key
			FROM test_cases tc
			WHERE tc.project_id = $1
			  AND tc.status = 'active'
			  AND tc.deleted_at IS NULL`
		for _, tag := range in.FilterTags {
			args = append(args, tag)
			q += fmt.Sprintf(` AND $%d = ANY(tc.tags)`, len(args))
		}
		q += ` ORDER BY tc.code ASC`
		rows, err := tx.Query(ctx, q, args...)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		return scanScopedCases(rows)
	case "cases":
		if len(in.CaseIDs) == 0 {
			return nil, fmt.Errorf("%w: case_ids must be non-empty", ErrInvalidRef)
		}
		seen := make(map[uuid.UUID]struct{}, len(in.CaseIDs))
		var out []scopedCase
		for _, id := range in.CaseIDs {
			if _, ok := seen[id]; ok {
				continue
			}
			seen[id] = struct{}{}
			var c scopedCase
			var projectID uuid.UUID
			var status string
			var deletedAt pgtype.Timestamptz
			err := tx.QueryRow(ctx, `
				SELECT id, code, current_revision, automation_key, project_id, status, deleted_at
				FROM test_cases WHERE id = $1`, id).Scan(
				&c.id, &c.code, &c.revision, &c.automationKey, &projectID, &status, &deletedAt,
			)
			if errors.Is(err, pgx.ErrNoRows) {
				return nil, ErrNotFound
			}
			if err != nil {
				return nil, err
			}
			if projectID != in.ProjectID || status != "active" || deletedAt.Valid {
				return nil, ErrNotFound
			}
			out = append(out, c)
		}
		return out, nil
	default:
		return nil, fmt.Errorf("%w: unknown scope_kind %q", ErrInvalidRef, in.ScopeKind)
	}
}

func scanScopedCases(rows pgx.Rows) ([]scopedCase, error) {
	var out []scopedCase
	for rows.Next() {
		var c scopedCase
		if err := rows.Scan(&c.id, &c.code, &c.revision, &c.automationKey); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// GetTestRun loads a run with summary counts and the not-run (untested) case list.
func (s *Store) GetTestRun(ctx context.Context, tenantID, runID uuid.UUID) (*TestRun, error) {
	var out TestRun
	err := s.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		return loadTestRun(ctx, tx, tenantID, runID, &out, true)
	})
	if errors.Is(err, ErrNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("postgres: get test run: %w", err)
	}
	return &out, nil
}

// ListTestRuns lists runs for a project with filters and cursor pagination.
func (s *Store) ListTestRuns(ctx context.Context, tenantID, projectID uuid.UUID, p ListTestRunsParams) ([]TestRun, string, error) {
	if p.Limit <= 0 || p.Limit > 100 {
		p.Limit = 50
	}
	var out []TestRun
	var next string
	err := s.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		args := []any{projectID, p.Branch, p.Source, p.Status}
		filter := `
			FROM test_runs tr
			JOIN projects p ON p.tenant_id = tr.tenant_id AND p.id = tr.project_id AND p.deleted_at IS NULL
			WHERE tr.project_id = $1
			  AND tr.deleted_at IS NULL
			  AND ($2 = '' OR tr.git_branch = $2)
			  AND ($3 = '' OR tr.source = $3)
			  AND ($4 = '' OR tr.status = $4)`
		if p.Cursor != "" {
			if id, err := uuid.Parse(p.Cursor); err == nil {
				var createdAt time.Time
				if err := tx.QueryRow(ctx, `SELECT created_at FROM test_runs WHERE id = $1`, id).Scan(&createdAt); err == nil {
					args = append(args, createdAt, id)
					filter += fmt.Sprintf(` AND (tr.created_at, tr.id) < ($%d, $%d)`, len(args)-1, len(args))
				}
			}
		}
		limitIdx := len(args) + 1
		query := `
			SELECT tr.id
			` + filter + fmt.Sprintf(`
			ORDER BY tr.created_at DESC, tr.id DESC
			LIMIT $%d`, limitIdx)
		args = append(args, p.Limit+1)
		rows, err := tx.Query(ctx, query, args...)
		if err != nil {
			return err
		}
		ids := make([]uuid.UUID, 0, p.Limit+1)
		for rows.Next() {
			var id uuid.UUID
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return err
			}
			ids = append(ids, id)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		if len(ids) > p.Limit {
			next = ids[p.Limit-1].String()
			ids = ids[:p.Limit]
		}
		for _, id := range ids {
			var run TestRun
			// List pages omit the untested_cases list (empty) to keep pagination cheap.
			if err := loadTestRun(ctx, tx, tenantID, id, &run, false); err != nil {
				return err
			}
			out = append(out, run)
		}
		return nil
	})
	if err != nil {
		return nil, "", fmt.Errorf("postgres: list test runs: %w", err)
	}
	return out, next, nil
}

// finishRunTx atomically transitions a run from running → finished and writes
// a single test_run.finish audit row only when that transition occurs.
// Returns true when the status changed. Already-finished runs return false
// without inserting a duplicate audit entry.
func finishRunTx(ctx context.Context, tx pgx.Tx, tenantID, runID uuid.UUID, actor, actorType string, details map[string]any) (bool, error) {
	tag, err := tx.Exec(ctx, `
		UPDATE test_runs
		SET status = 'finished', finished_at = COALESCE(finished_at, now())
		WHERE tenant_id = $1
		  AND id = $2
		  AND status = 'running'
		  AND deleted_at IS NULL`, tenantID, runID)
	if err != nil {
		return false, err
	}
	if tag.RowsAffected() == 0 {
		return false, nil
	}
	if err := insertAudit(ctx, tx, tenantID, actor, actorType, "test_run.finish", "test_run", runID.String(), details); err != nil {
		return false, err
	}
	return true, nil
}

// FinishTestRun marks a run finished and sets finished_at.
// Calling finish on an already-finished run is idempotent and does not
// append a second test_run.finish audit row.
func (s *Store) FinishTestRun(ctx context.Context, tenantID, runID uuid.UUID, actor, actorType string) (*TestRun, error) {
	var out TestRun
	err := s.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		if _, err := finishRunTx(ctx, tx, tenantID, runID, actor, actorType, nil); err != nil {
			return err
		}
		// loadTestRun requires a live (non-deleted) project; missing/deleted → ErrNotFound.
		if err := loadTestRun(ctx, tx, tenantID, runID, &out, true); err != nil {
			return err
		}
		if out.Status != "finished" {
			return ErrNotFound
		}
		return nil
	})
	if errors.Is(err, ErrNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("postgres: finish test run: %w", err)
	}
	return &out, nil
}

// SubmitTestResults inserts one or more results atomically (all-or-nothing).
func (s *Store) SubmitTestResults(ctx context.Context, tenantID, runID uuid.UUID, items []SubmitTestResultInput) ([]TestResult, error) {
	if len(items) == 0 {
		return nil, fmt.Errorf("%w: empty batch", ErrInvalidRef)
	}
	var out []TestResult
	err := s.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		if err := requireLiveRun(ctx, tx, runID); err != nil {
			return err
		}
		// Serialize supersession for the run.
		if _, err := tx.Exec(ctx, `SELECT id FROM test_runs WHERE id = $1 FOR UPDATE`, runID); err != nil {
			return err
		}

		for _, in := range items {
			if _, ok := validResultStatuses[in.Status]; !ok {
				return ErrInvalidResultStatus
			}
			caseID, caseCode, err := resolveSnapshotCase(ctx, tx, runID, in.CaseID, in.CaseCode)
			if err != nil {
				return err
			}

			stepsJSON, err := json.Marshal(in.StepResults)
			if err != nil {
				return err
			}
			if in.StepResults == nil {
				stepsJSON = []byte(`[]`)
			}

			resultID := uuid.New()

			var priorID uuid.UUID
			hasPrior := false
			err = tx.QueryRow(ctx, `
				SELECT id FROM test_results
				WHERE run_id = $1 AND test_case_id = $2 AND is_current
				LIMIT 1
				FOR UPDATE`, runID, caseID).Scan(&priorID)
			if err == nil {
				hasPrior = true
				if _, err := tx.Exec(ctx, `
					UPDATE test_results
					SET is_current = false, superseded_by = $1
					WHERE id = $2 AND is_current`, resultID, priorID); err != nil {
					return err
				}
			} else if !errors.Is(err, pgx.ErrNoRows) {
				return err
			}

			var createdAt time.Time
			var isCurrent bool
			var supersededBy *uuid.UUID
			err = tx.QueryRow(ctx, `
				INSERT INTO test_results (
					tenant_id, id, run_id, test_case_id, status, duration_ms,
					notes, error_message, artifact_url, step_results,
					reporter, actor, is_current, message, stack_trace,
					duplicate, occurrence_count
				) VALUES (
					$1, $2, $3, $4, $5, $6,
					$7, $8, $9, $10::jsonb,
					$11, $12, true, $7, $8,
					false, 1
				)
				RETURNING created_at, is_current, superseded_by`,
				tenantID, resultID, runID, caseID, in.Status, in.DurationMs,
				in.Notes, in.ErrorMessage, in.ArtifactURL, string(stepsJSON),
				in.Reporter, in.Actor,
			).Scan(&createdAt, &isCurrent, &supersededBy)
			if err != nil {
				return err
			}

			action := "test_result.create"
			details := map[string]any{
				"run_id":   runID.String(),
				"case_id":  caseID.String(),
				"status":   in.Status,
				"reporter": in.Reporter,
			}
			if hasPrior {
				action = "test_result.supersede"
				details["superseded_id"] = priorID.String()
			}
			if err := insertAudit(ctx, tx, tenantID, in.Actor, in.ActorType, action, "test_result", resultID.String(), details); err != nil {
				return err
			}

			out = append(out, TestResult{
				TenantID:        tenantID,
				ID:              resultID,
				RunID:           runID,
				CaseID:          caseID,
				CaseCode:        caseCode,
				Status:          in.Status,
				DurationMs:      in.DurationMs,
				Notes:           in.Notes,
				ErrorMessage:    in.ErrorMessage,
				ArtifactURL:     in.ArtifactURL,
				StepResults:     in.StepResults,
				Reporter:        in.Reporter,
				Duplicate:       false,
				OccurrenceCount: 1,
				IsCurrent:       isCurrent,
				SupersededBy:    supersededBy,
				CreatedAt:       createdAt,
			})
		}
		// A later item in the same batch may supersede an earlier revision;
		// reload flags so the response matches the committed current set.
		for i := range out {
			if err := tx.QueryRow(ctx, `
				SELECT is_current, superseded_by FROM test_results WHERE id = $1`, out[i].ID,
			).Scan(&out[i].IsCurrent, &out[i].SupersededBy); err != nil {
				return err
			}
		}
		return nil
	})
	if errors.Is(err, ErrNotFound) || errors.Is(err, ErrOutsideSnapshot) || errors.Is(err, ErrInvalidResultStatus) || errors.Is(err, ErrInvalidRef) {
		return nil, err
	}
	if err != nil {
		return nil, fmt.Errorf("postgres: submit test results: %w", err)
	}
	return out, nil
}

func resolveSnapshotCase(ctx context.Context, tx pgx.Tx, runID uuid.UUID, caseID *uuid.UUID, caseCode string) (uuid.UUID, string, error) {
	caseCode = strings.TrimSpace(caseCode)
	switch {
	case caseID != nil && *caseID != uuid.Nil:
		var code string
		err := tx.QueryRow(ctx, `
			SELECT test_case_code FROM test_run_expected_cases
			WHERE run_id = $1 AND test_case_id = $2`, runID, *caseID).Scan(&code)
		if errors.Is(err, pgx.ErrNoRows) {
			return uuid.Nil, "", ErrOutsideSnapshot
		}
		if err != nil {
			return uuid.Nil, "", err
		}
		return *caseID, code, nil
	case caseCode != "":
		var id uuid.UUID
		err := tx.QueryRow(ctx, `
			SELECT test_case_id FROM test_run_expected_cases
			WHERE run_id = $1 AND test_case_code = $2`, runID, caseCode).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			return uuid.Nil, "", ErrOutsideSnapshot
		}
		if err != nil {
			return uuid.Nil, "", err
		}
		return id, caseCode, nil
	default:
		return uuid.Nil, "", fmt.Errorf("%w: case_id or case_code required", ErrInvalidRef)
	}
}

// ListTestResults lists current (or all) result revisions for a run.
func (s *Store) ListTestResults(ctx context.Context, tenantID, runID uuid.UUID, p ListTestResultsParams) ([]TestResult, string, error) {
	if p.Limit <= 0 || p.Limit > 100 {
		p.Limit = 50
	}
	var out []TestResult
	var next string
	err := s.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		if err := requireLiveRun(ctx, tx, runID); err != nil {
			return err
		}
		args := []any{runID, p.IncludeSuperseded}
		filter := `
			FROM test_results trs
			JOIN test_run_expected_cases exp
			  ON exp.tenant_id = trs.tenant_id AND exp.run_id = trs.run_id AND exp.test_case_id = trs.test_case_id
			WHERE trs.run_id = $1
			  AND ($2 OR trs.is_current)`
		if p.Cursor != "" {
			if id, err := uuid.Parse(p.Cursor); err == nil {
				var createdAt time.Time
				if err := tx.QueryRow(ctx, `SELECT created_at FROM test_results WHERE id = $1`, id).Scan(&createdAt); err == nil {
					args = append(args, createdAt, id)
					filter += fmt.Sprintf(` AND (trs.created_at, trs.id) < ($%d, $%d)`, len(args)-1, len(args))
				}
			}
		}
		limitIdx := len(args) + 1
		query := `
			SELECT trs.id, trs.run_id, trs.test_case_id, exp.test_case_code, trs.status, trs.duration_ms,
			       trs.notes, trs.error_message, trs.artifact_url, trs.step_results, trs.reporter,
			       trs.duplicate, trs.occurrence_count,
			       trs.is_current, trs.superseded_by, trs.created_at
			` + filter + fmt.Sprintf(`
			ORDER BY trs.created_at DESC, trs.id DESC
			LIMIT $%d`, limitIdx)
		args = append(args, p.Limit+1)
		rows, err := tx.Query(ctx, query, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var r TestResult
			var steps []byte
			if err := rows.Scan(
				&r.ID, &r.RunID, &r.CaseID, &r.CaseCode, &r.Status, &r.DurationMs,
				&r.Notes, &r.ErrorMessage, &r.ArtifactURL, &steps, &r.Reporter,
				&r.Duplicate, &r.OccurrenceCount,
				&r.IsCurrent, &r.SupersededBy, &r.CreatedAt,
			); err != nil {
				return err
			}
			r.TenantID = tenantID
			if len(steps) > 0 {
				_ = json.Unmarshal(steps, &r.StepResults)
			}
			out = append(out, r)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		if len(out) > p.Limit {
			next = out[p.Limit-1].ID.String()
			out = out[:p.Limit]
		}
		return nil
	})
	if errors.Is(err, ErrNotFound) {
		return nil, "", ErrNotFound
	}
	if err != nil {
		return nil, "", fmt.Errorf("postgres: list test results: %w", err)
	}
	return out, next, nil
}

func loadTestRun(ctx context.Context, tx pgx.Tx, tenantID, runID uuid.UUID, out *TestRun, includeUntestedCases bool) error {
	var filter []byte
	var suiteID *uuid.UUID
	err := tx.QueryRow(ctx, `
		SELECT tr.id, tr.project_id, p.key, tr.suite_id, tr.scope_kind, tr.scope_filter,
		       tr.name, tr.source, tr.status, tr.git_branch, tr.git_sha, tr.release, tr.ci_url,
		       tr.started_at, tr.finished_at, tr.created_by
		FROM test_runs tr
		JOIN projects p ON p.tenant_id = tr.tenant_id AND p.id = tr.project_id AND p.deleted_at IS NULL
		WHERE tr.id = $1 AND tr.deleted_at IS NULL`, runID).Scan(
		&out.ID, &out.ProjectID, &out.ProjectKey, &suiteID, &out.ScopeKind, &filter,
		&out.Name, &out.Source, &out.Status, &out.Branch, &out.CommitSHA, &out.Release, &out.PipelineURL,
		&out.StartedAt, &out.FinishedAt, &out.CreatedBy,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	out.TenantID = tenantID
	out.SuiteID = suiteID
	if len(filter) > 0 && string(filter) != "{}" && string(filter) != "null" {
		_ = json.Unmarshal(filter, &out.ScopeFilter)
	}

	var expected int32
	if err := tx.QueryRow(ctx, `
		SELECT count(*)::int FROM test_run_expected_cases WHERE run_id = $1`, runID).Scan(&expected); err != nil {
		return err
	}
	out.Summary.Expected = expected

	rows, err := tx.Query(ctx, `
		SELECT trs.status, count(*)::int
		FROM test_results trs
		JOIN test_run_expected_cases exp
		  ON exp.tenant_id = trs.tenant_id
		 AND exp.run_id = trs.run_id
		 AND exp.test_case_id = trs.test_case_id
		WHERE trs.run_id = $1 AND trs.is_current
		GROUP BY trs.status`, runID)
	if err != nil {
		return err
	}
	defer rows.Close()
	var tested int32
	for rows.Next() {
		var st string
		var n int32
		if err := rows.Scan(&st, &n); err != nil {
			return err
		}
		tested += n
		switch st {
		case "passed":
			out.Summary.Passed = n
		case "failed":
			out.Summary.Failed = n
		case "skipped":
			out.Summary.Skipped = n
		case "blocked":
			out.Summary.Blocked = n
		case "error", "retest":
			out.Summary.Error += n
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	out.Summary.Untested = expected - tested
	if out.Summary.Untested < 0 {
		out.Summary.Untested = 0
	}
	out.Summary.NotRun = out.Summary.Untested
	out.Summary.UntestedCases = []UntestedCase{}
	if includeUntestedCases {
		cases, err := loadUntestedCases(ctx, tx, runID)
		if err != nil {
			return err
		}
		out.Summary.UntestedCases = cases
		// Prefer the listed not-run count so getTestRun stays consistent with the list.
		out.Summary.Untested = int32(len(cases)) // #nosec G115 -- snapshot sizes stay within int32
		out.Summary.NotRun = out.Summary.Untested
	}
	if err := tx.QueryRow(ctx, `
		SELECT count(*)::int FROM unmapped_results WHERE run_id = $1 AND is_current`, runID,
	).Scan(&out.Summary.UnmappedCount); err != nil {
		return err
	}
	return nil
}

func requireLiveRun(ctx context.Context, tx pgx.Tx, runID uuid.UUID) error {
	var exists bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS(
			SELECT 1
			FROM test_runs tr
			JOIN projects p ON p.tenant_id = tr.tenant_id AND p.id = tr.project_id
			WHERE tr.id = $1
			  AND tr.deleted_at IS NULL
			  AND p.deleted_at IS NULL
		)`, runID).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return ErrNotFound
	}
	return nil
}
