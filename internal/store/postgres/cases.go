package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

func (s *Store) CreateTestCase(ctx context.Context, tenantID uuid.UUID, in CreateTestCaseInput, actor, actorType string) (*TestCase, error) {
	var out TestCase
	err := s.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		var projectKey string
		var seq int64
		err := tx.QueryRow(ctx, `
			UPDATE projects
			SET case_seq = case_seq + 1, updated_at = now()
			WHERE tenant_id = $1 AND id = $2 AND deleted_at IS NULL
			RETURNING case_seq, key`, tenantID, in.ProjectID).Scan(&seq, &projectKey)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if in.SuiteID != nil {
			var suiteProject uuid.UUID
			var deleted *time.Time
			err := tx.QueryRow(ctx, `
				SELECT project_id, deleted_at FROM test_suites WHERE id = $1 FOR UPDATE`, *in.SuiteID).
				Scan(&suiteProject, &deleted)
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrNotFound
			}
			if err != nil {
				return err
			}
			if deleted != nil {
				return fmt.Errorf("%w: suite is deleted", ErrInvalidRef)
			}
			if suiteProject != in.ProjectID {
				return fmt.Errorf("%w: suite belongs to another project", ErrInvalidRef)
			}
		}
		stepsJSON, err := json.Marshal(in.Steps)
		if err != nil {
			return err
		}
		if in.Steps == nil {
			stepsJSON = []byte("[]")
		}
		tags := in.Tags
		if tags == nil {
			tags = []string{}
		}
		out.ID = uuid.New()
		out.TenantID = tenantID
		out.ProjectID = in.ProjectID
		out.ProjectKey = projectKey
		out.SuiteID = in.SuiteID
		out.Code = fmt.Sprintf("TC-%s-%d", projectKey, seq)
		out.Title = in.Title
		out.Description = in.Description
		out.Preconditions = in.Preconditions
		out.Steps = in.Steps
		if out.Steps == nil {
			out.Steps = []TestStep{}
		}
		out.ExpectedResult = in.ExpectedResult
		out.Priority = in.Priority
		out.Status = in.Status
		out.AutomationKey = in.AutomationKey
		out.Tags = tags
		out.Version = 1
		out.CreatedBy = in.CreatedBy
		out.UpdatedBy = in.CreatedBy
		err = tx.QueryRow(ctx, `
			INSERT INTO test_cases (
				tenant_id, id, project_id, suite_id, code, title, description, preconditions,
				steps, expected_result, priority, status, automation_key, tags, current_revision,
				created_by, updated_by
			) VALUES (
				$1,$2,$3,$4,$5,$6,$7,$8,$9::jsonb,$10,$11,$12,$13,$14,1,$15,$15
			)
			RETURNING created_at, updated_at`,
			tenantID, out.ID, in.ProjectID, in.SuiteID, out.Code, in.Title, in.Description, in.Preconditions,
			string(stepsJSON), in.ExpectedResult, in.Priority, in.Status, in.AutomationKey, tags, in.CreatedBy,
		).Scan(&out.CreatedAt, &out.UpdatedAt)
		if err != nil {
			if isUniqueViolation(err) {
				return ErrConflict
			}
			return err
		}
		snapshot, err := caseSnapshot(out)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO test_case_revisions (tenant_id, test_case_id, revision, snapshot, changed_by, change_reason)
			VALUES ($1, $2, 1, $3::jsonb, $4, 'create')`,
			tenantID, out.ID, string(snapshot), in.CreatedBy); err != nil {
			return err
		}
		return insertAudit(ctx, tx, tenantID, actor, actorType, "test_case.create", "test_case", out.ID.String(), map[string]any{
			"code": out.Code, "project_key": projectKey,
		})
	})
	if errors.Is(err, ErrNotFound) || errors.Is(err, ErrInvalidRef) || errors.Is(err, ErrConflict) {
		return nil, err
	}
	if err != nil {
		return nil, fmt.Errorf("postgres: create test case: %w", err)
	}
	return &out, nil
}

// ListTestCases lists cases in a project with filters and cursor pagination.
func (s *Store) ListTestCases(ctx context.Context, tenantID, projectID uuid.UUID, p ListTestCasesParams) ([]TestCase, string, error) {
	if p.Limit <= 0 || p.Limit > 100 {
		p.Limit = 50
	}
	var out []TestCase
	var next string
	err := s.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		args := []any{projectID, p.IncludeDeleted, p.Status, p.AutomationKey}
		filter := `
			FROM test_cases tc
			JOIN projects p ON p.tenant_id = tc.tenant_id AND p.id = tc.project_id
			WHERE tc.project_id = $1
			  AND ($2 OR tc.deleted_at IS NULL)
			  AND ($3 = '' OR tc.status = $3)
			  AND ($4 = '' OR tc.automation_key = $4)`
		if len(p.Tags) > 0 {
			args = append(args, p.Tags)
			filter += fmt.Sprintf(` AND tc.tags @> $%d::text[]`, len(args))
		}
		if p.SuiteID != nil {
			suiteIdx := len(args) + 1
			if p.IncludeDescendants {
				// Match GetSuiteSubtree / ListSuites: skip soft-deleted suites unless include_deleted.
				filter += fmt.Sprintf(`
			  AND tc.suite_id IN (
				WITH RECURSIVE tree AS (
					SELECT s.id FROM test_suites s
					WHERE s.id = $%d AND ($2 OR s.deleted_at IS NULL)
					UNION ALL
					SELECT c.id FROM test_suites c
					JOIN tree t ON c.parent_id = t.id
					WHERE ($2 OR c.deleted_at IS NULL)
				)
				SELECT id FROM tree
			  )`, suiteIdx)
			} else {
				filter += fmt.Sprintf(` AND tc.suite_id = $%d`, suiteIdx)
			}
			args = append(args, *p.SuiteID)
		}
		var code string
		id, ok, err := ResolveUUIDCursor(ctx, tx, p.Cursor, `SELECT code FROM test_cases WHERE id = $1`, &code)
		if err != nil {
			return err
		}
		if ok {
			codeIdx := len(args) + 1
			idIdx := len(args) + 2
			filter += fmt.Sprintf(` AND (tc.code, tc.id) > ($%d, $%d)`, codeIdx, idIdx)
			args = append(args, code, id)
		}
		limitIdx := len(args) + 1
		query := `
			SELECT tc.id, tc.project_id, p.key, tc.suite_id, tc.code, tc.title, tc.description,
			       tc.preconditions, tc.steps, tc.expected_result, tc.priority, tc.status,
			       tc.automation_key, tc.tags, tc.current_revision,
			       tc.created_at, tc.created_by, tc.updated_at, tc.updated_by, tc.deleted_at, tc.deleted_by
			` + filter + fmt.Sprintf(`
			ORDER BY tc.code ASC, tc.id ASC
			LIMIT $%d`, limitIdx)
		args = append(args, p.Limit+1)
		rows, err := tx.Query(ctx, query, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		if err := scanCases(rows, tenantID, &out); err != nil {
			return err
		}
		if len(out) > p.Limit {
			next = out[p.Limit-1].ID.String()
			out = out[:p.Limit]
		}
		return nil
	})
	if err != nil {
		return nil, "", fmt.Errorf("postgres: list test cases: %w", err)
	}
	return out, next, nil
}

// ListProjectTags returns distinct tags with usage counts over non-deleted cases.
// Sorted by count DESC, then name ASC. Optional prefix q matches with LIKE ESCAPE '\'
// (caller should pass an already-lowercased prefix; tag names are stored lowercase).
func (s *Store) ListProjectTags(ctx context.Context, tenantID, projectID uuid.UUID, p ListProjectTagsParams) ([]ProjectTag, error) {
	p.Limit = clampLimit(p.Limit, searchDefaultLimit, searchMaxLimit)
	prefix := ""
	if p.Q != "" {
		prefix = EscapeILIKE(p.Q) + "%"
	}
	var out []ProjectTag
	err := s.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT t.tag AS name, count(*)::int AS count
			FROM test_cases tc
			CROSS JOIN LATERAL unnest(tc.tags) AS t(tag)
			WHERE tc.project_id = $1
			  AND tc.deleted_at IS NULL
			  AND ($2 = '' OR t.tag LIKE $2 ESCAPE '\')
			GROUP BY t.tag
			ORDER BY count DESC, t.tag ASC
			LIMIT $3`, projectID, prefix, p.Limit)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var item ProjectTag
			if err := rows.Scan(&item.Name, &item.Count); err != nil {
				return err
			}
			out = append(out, item)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, fmt.Errorf("postgres: list project tags: %w", err)
	}
	if out == nil {
		out = []ProjectTag{}
	}
	return out, nil
}

// GetTestCaseByRef fetches a case by UUID or TC code.
func (s *Store) GetTestCaseByRef(ctx context.Context, tenantID uuid.UUID, ref string, includeDeleted bool) (*TestCase, error) {
	var out TestCase
	err := s.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		return loadCaseByRef(ctx, tx, tenantID, ref, includeDeleted, &out)
	})
	if errors.Is(err, ErrNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("postgres: get test case: %w", err)
	}
	return &out, nil
}

// ListTestCaseRevisions returns append-only revisions ordered by revision.
func (s *Store) ListTestCaseRevisions(ctx context.Context, tenantID uuid.UUID, caseRef string) ([]TestCaseRevision, error) {
	var out []TestCaseRevision
	err := s.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		var tc TestCase
		if err := loadCaseByRef(ctx, tx, tenantID, caseRef, true, &tc); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `
			SELECT id, test_case_id, revision, snapshot, changed_at, changed_by, change_reason
			FROM test_case_revisions
			WHERE test_case_id = $1
			ORDER BY revision ASC`, tc.ID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var r TestCaseRevision
			var snap []byte
			r.TenantID = tenantID
			if err := rows.Scan(&r.ID, &r.TestCaseID, &r.Revision, &snap, &r.ChangedAt, &r.ChangedBy, &r.ChangeReason); err != nil {
				return err
			}
			_ = json.Unmarshal(snap, &r.Snapshot)
			out = append(out, r)
		}
		return rows.Err()
	})
	if errors.Is(err, ErrNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("postgres: list revisions: %w", err)
	}
	return out, nil
}

// UpdateTestCase applies an optimistic-concurrency update and appends a revision.
func (s *Store) UpdateTestCase(ctx context.Context, tenantID uuid.UUID, caseID uuid.UUID, in UpdateTestCaseInput, actor, actorType string) (*TestCase, error) {
	var out TestCase
	err := s.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		if err := loadCaseByID(ctx, tx, tenantID, caseID, false, &out); err != nil {
			return err
		}
		if err := lockLiveProject(ctx, tx, out.ProjectID); err != nil {
			return err
		}
		if out.Version != in.ExpectedVersion {
			return ErrVersionConflict
		}
		if in.Title != nil {
			out.Title = *in.Title
		}
		if in.Description != nil {
			out.Description = *in.Description
		}
		if in.Preconditions != nil {
			out.Preconditions = *in.Preconditions
		}
		if in.Steps != nil {
			out.Steps = *in.Steps
			if out.Steps == nil {
				out.Steps = []TestStep{}
			}
		}
		if in.ExpectedResult != nil {
			out.ExpectedResult = *in.ExpectedResult
		}
		if in.Priority != nil {
			out.Priority = *in.Priority
		}
		if in.Status != nil {
			out.Status = *in.Status
		}
		if in.Tags != nil {
			out.Tags = *in.Tags
			if out.Tags == nil {
				out.Tags = []string{}
			}
		}
		if in.AutomationKey != nil {
			out.AutomationKey = *in.AutomationKey
		}
		if in.SuiteID != nil {
			sid := *in.SuiteID
			if sid != nil {
				var suiteProject uuid.UUID
				var deleted *time.Time
				err := tx.QueryRow(ctx, `
					SELECT project_id, deleted_at FROM test_suites WHERE id = $1 FOR UPDATE`, *sid).
					Scan(&suiteProject, &deleted)
				if errors.Is(err, pgx.ErrNoRows) {
					return ErrNotFound
				}
				if err != nil {
					return err
				}
				if deleted != nil {
					return fmt.Errorf("%w: suite is deleted", ErrInvalidRef)
				}
				if suiteProject != out.ProjectID {
					return fmt.Errorf("%w: suite belongs to another project", ErrInvalidRef)
				}
			}
			out.SuiteID = sid
		}
		stepsJSON, err := json.Marshal(out.Steps)
		if err != nil {
			return err
		}
		newRev := out.Version + 1
		err = tx.QueryRow(ctx, `
			UPDATE test_cases
			SET title = $2, description = $3, preconditions = $4, steps = $5::jsonb,
			    expected_result = $6, priority = $7, status = $8, automation_key = $9,
			    tags = $10, suite_id = $11, current_revision = $12,
			    updated_at = now(), updated_by = $13
			WHERE id = $1 AND deleted_at IS NULL AND current_revision = $14
			RETURNING current_revision, updated_at, updated_by, suite_id, automation_key`,
			caseID, out.Title, out.Description, out.Preconditions, string(stepsJSON),
			out.ExpectedResult, out.Priority, out.Status, out.AutomationKey, out.Tags, out.SuiteID,
			newRev, in.UpdatedBy, in.ExpectedVersion,
		).Scan(&out.Version, &out.UpdatedAt, &out.UpdatedBy, &out.SuiteID, &out.AutomationKey)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrVersionConflict
		}
		if err != nil {
			if isUniqueViolation(err) {
				return ErrConflict
			}
			return err
		}
		snapshot, err := caseSnapshot(out)
		if err != nil {
			return err
		}
		reason := in.ChangeReason
		if reason == "" {
			reason = "update"
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO test_case_revisions (tenant_id, test_case_id, revision, snapshot, changed_by, change_reason)
			VALUES ($1, $2, $3, $4::jsonb, $5, $6)`,
			tenantID, caseID, out.Version, string(snapshot), in.UpdatedBy, reason); err != nil {
			return err
		}
		return insertAudit(ctx, tx, tenantID, actor, actorType, "test_case.update", "test_case", caseID.String(), map[string]any{
			"code": out.Code, "version": out.Version,
		})
	})
	if errors.Is(err, ErrNotFound) || errors.Is(err, ErrInvalidRef) || errors.Is(err, ErrConflict) || errors.Is(err, ErrVersionConflict) {
		return nil, err
	}
	if err != nil {
		return nil, fmt.Errorf("postgres: update test case: %w", err)
	}
	return &out, nil
}

// DeleteTestCase soft-deletes a case.
func (s *Store) DeleteTestCase(ctx context.Context, tenantID, caseID uuid.UUID, actor, actorType string) error {
	err := s.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		var projectID uuid.UUID
		err := tx.QueryRow(ctx, `
			SELECT project_id FROM test_cases WHERE id = $1 AND deleted_at IS NULL`, caseID).Scan(&projectID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if err := lockLiveProject(ctx, tx, projectID); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `
			UPDATE test_cases
			SET deleted_at = now(), deleted_by = $2, updated_at = now(), updated_by = $2
			WHERE id = $1 AND deleted_at IS NULL`, caseID, actor)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			var exists bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM test_cases WHERE id = $1)`, caseID).Scan(&exists); err != nil {
				return err
			}
			if !exists {
				return ErrNotFound
			}
			return ErrNotFound
		}
		return insertAudit(ctx, tx, tenantID, actor, actorType, "test_case.delete", "test_case", caseID.String(), nil)
	})
	if errors.Is(err, ErrNotFound) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("postgres: delete test case: %w", err)
	}
	return nil
}

// ResolveSuiteRef resolves a UUID or TS code to a suite id within a project (optional project filter).
func (s *Store) ResolveSuiteRef(ctx context.Context, tenantID uuid.UUID, projectID *uuid.UUID, ref string, includeDeleted bool) (*TestSuite, error) {
	var out TestSuite
	err := s.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		if err := loadSuiteByRef(ctx, tx, tenantID, ref, includeDeleted, &out); err != nil {
			return err
		}
		if projectID != nil && out.ProjectID != *projectID {
			return ErrNotFound
		}
		return nil
	})
	if errors.Is(err, ErrNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("postgres: resolve suite: %w", err)
	}
	return &out, nil
}
