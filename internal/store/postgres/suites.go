package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

func (s *Store) CreateSuite(ctx context.Context, tenantID uuid.UUID, in CreateSuiteInput, actor, actorType string) (*TestSuite, error) {
	var out TestSuite
	err := s.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		var projectKey string
		var seq int64
		err := tx.QueryRow(ctx, `
			UPDATE projects
			SET suite_seq = suite_seq + 1, updated_at = now()
			WHERE tenant_id = $1 AND id = $2 AND deleted_at IS NULL
			RETURNING suite_seq, key`, tenantID, in.ProjectID).Scan(&seq, &projectKey)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if in.ParentID != nil {
			var parentProject uuid.UUID
			var deleted *time.Time
			err := tx.QueryRow(ctx, `
				SELECT project_id, deleted_at FROM test_suites WHERE id = $1 FOR UPDATE`, *in.ParentID).
				Scan(&parentProject, &deleted)
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrNotFound
			}
			if err != nil {
				return err
			}
			if deleted != nil {
				return fmt.Errorf("%w: parent suite is deleted", ErrInvalidRef)
			}
			if parentProject != in.ProjectID {
				return fmt.Errorf("%w: parent suite belongs to another project", ErrInvalidRef)
			}
		}
		out.ID = uuid.New()
		out.TenantID = tenantID
		out.ProjectID = in.ProjectID
		out.ProjectKey = projectKey
		out.ParentID = in.ParentID
		out.Code = fmt.Sprintf("TS-%s-%d", projectKey, seq)
		out.Name = in.Name
		out.Description = in.Description
		out.CreatedBy = in.CreatedBy
		out.UpdatedBy = in.CreatedBy
		err = tx.QueryRow(ctx, `
			INSERT INTO test_suites (
				tenant_id, id, project_id, parent_id, code, name, description, created_by, updated_by
			) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $8)
			RETURNING created_at, updated_at`,
			tenantID, out.ID, in.ProjectID, in.ParentID, out.Code, in.Name, in.Description, in.CreatedBy,
		).Scan(&out.CreatedAt, &out.UpdatedAt)
		if err != nil {
			if isUniqueViolation(err) {
				return ErrConflict
			}
			return err
		}
		return insertAudit(ctx, tx, tenantID, actor, actorType, "suite.create", "test_suite", out.ID.String(), map[string]any{
			"code": out.Code, "project_key": projectKey,
		})
	})
	if errors.Is(err, ErrNotFound) || errors.Is(err, ErrInvalidRef) || errors.Is(err, ErrConflict) {
		return nil, err
	}
	if err != nil {
		return nil, fmt.Errorf("postgres: create suite: %w", err)
	}
	return &out, nil
}
func (s *Store) ListSuites(ctx context.Context, tenantID, projectID uuid.UUID, p ListSuitesParams) ([]TestSuite, error) {
	var out []TestSuite
	err := s.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		if p.FilterParent && p.IncludeDescendants && p.ParentID != nil {
			rows, err := tx.Query(ctx, `
				WITH RECURSIVE tree AS (
					SELECT s.id FROM test_suites s
					WHERE s.id = $2 AND s.project_id = $1 AND ($3 OR s.deleted_at IS NULL)
					UNION ALL
					SELECT c.id FROM test_suites c
					JOIN tree t ON c.parent_id = t.id
					WHERE c.project_id = $1 AND ($3 OR c.deleted_at IS NULL)
				)
				SELECT s.id, s.project_id, p.key, s.parent_id, s.code, s.name, s.description,
				       s.created_at, s.created_by, s.updated_at, s.updated_by, s.deleted_at, s.deleted_by
				FROM test_suites s
				JOIN projects p ON p.tenant_id = s.tenant_id AND p.id = s.project_id
				WHERE s.project_id = $1 AND s.id IN (SELECT id FROM tree) AND s.id <> $2
				ORDER BY s.code ASC`, projectID, *p.ParentID, p.IncludeDeleted)
			if err != nil {
				return err
			}
			defer rows.Close()
			return scanSuites(rows, tenantID, &out)
		}

		query := `
			SELECT s.id, s.project_id, p.key, s.parent_id, s.code, s.name, s.description,
			       s.created_at, s.created_by, s.updated_at, s.updated_by, s.deleted_at, s.deleted_by
			FROM test_suites s
			JOIN projects p ON p.tenant_id = s.tenant_id AND p.id = s.project_id
			WHERE s.project_id = $1 AND ($2 OR s.deleted_at IS NULL)`
		args := []any{projectID, p.IncludeDeleted}
		if p.FilterParent {
			if p.ParentID == nil {
				query += ` AND s.parent_id IS NULL`
			} else {
				query += ` AND s.parent_id = $3`
				args = append(args, *p.ParentID)
			}
		}
		query += ` ORDER BY s.code ASC`
		rows, err := tx.Query(ctx, query, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		return scanSuites(rows, tenantID, &out)
	})
	if err != nil {
		return nil, fmt.Errorf("postgres: list suites: %w", err)
	}
	return out, nil
}

// GetSuiteByRef fetches a suite by UUID or TS code.
func (s *Store) GetSuiteByRef(ctx context.Context, tenantID uuid.UUID, ref string, includeDeleted bool) (*TestSuite, error) {
	var out TestSuite
	err := s.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		return loadSuiteByRef(ctx, tx, tenantID, ref, includeDeleted, &out)
	})
	if errors.Is(err, ErrNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("postgres: get suite: %w", err)
	}
	return &out, nil
}

// GetSuiteSubtree returns descendant suites and cases under a suite.
func (s *Store) GetSuiteSubtree(ctx context.Context, tenantID, suiteID uuid.UUID, includeDeleted bool) ([]TestSuite, []TestCase, error) {
	var suites []TestSuite
	var cases []TestCase
	err := s.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			WITH RECURSIVE tree AS (
				SELECT id FROM test_suites WHERE id = $1 AND ($2 OR deleted_at IS NULL)
				UNION ALL
				SELECT c.id FROM test_suites c
				JOIN tree t ON c.parent_id = t.id
				WHERE ($2 OR c.deleted_at IS NULL)
			)
			SELECT s.id, s.project_id, p.key, s.parent_id, s.code, s.name, s.description,
			       s.created_at, s.created_by, s.updated_at, s.updated_by, s.deleted_at, s.deleted_by
			FROM test_suites s
			JOIN projects p ON p.tenant_id = s.tenant_id AND p.id = s.project_id
			WHERE s.id IN (SELECT id FROM tree) AND s.id <> $1
			ORDER BY s.code ASC`, suiteID, includeDeleted)
		if err != nil {
			return err
		}
		if err := scanSuites(rows, tenantID, &suites); err != nil {
			rows.Close()
			return err
		}
		rows.Close()

		crows, err := tx.Query(ctx, `
			WITH RECURSIVE tree AS (
				SELECT id FROM test_suites WHERE id = $1 AND ($2 OR deleted_at IS NULL)
				UNION ALL
				SELECT c.id FROM test_suites c
				JOIN tree t ON c.parent_id = t.id
				WHERE ($2 OR c.deleted_at IS NULL)
			)
			SELECT tc.id, tc.project_id, p.key, tc.suite_id, tc.code, tc.title, tc.description,
			       tc.preconditions, tc.steps, tc.expected_result, tc.priority, tc.status,
			       tc.automation_key, tc.tags, tc.current_revision,
			       tc.created_at, tc.created_by, tc.updated_at, tc.updated_by, tc.deleted_at, tc.deleted_by
			FROM test_cases tc
			JOIN projects p ON p.tenant_id = tc.tenant_id AND p.id = tc.project_id
			WHERE tc.suite_id IN (SELECT id FROM tree) AND ($2 OR tc.deleted_at IS NULL)
			ORDER BY tc.code ASC`, suiteID, includeDeleted)
		if err != nil {
			return err
		}
		defer crows.Close()
		return scanCases(crows, tenantID, &cases)
	})
	if err != nil {
		return nil, nil, fmt.Errorf("postgres: suite subtree: %w", err)
	}
	return suites, cases, nil
}

// UpdateSuite patches a suite and optionally reparents with cycle detection.
func (s *Store) UpdateSuite(ctx context.Context, tenantID uuid.UUID, suiteID uuid.UUID, in UpdateSuiteInput, actor, actorType string) (*TestSuite, error) {
	var out TestSuite
	err := s.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		if err := loadSuiteByID(ctx, tx, tenantID, suiteID, false, &out); err != nil {
			return err
		}
		if err := lockLiveProject(ctx, tx, out.ProjectID); err != nil {
			return err
		}
		if err := lockLiveSuite(ctx, tx, suiteID); err != nil {
			return err
		}
		if err := loadSuiteByID(ctx, tx, tenantID, suiteID, false, &out); err != nil {
			return err
		}
		name := out.Name
		desc := out.Description
		parent := out.ParentID
		if in.Name != nil {
			name = *in.Name
		}
		if in.Description != nil {
			desc = *in.Description
		}
		if in.ParentID != nil {
			parent = *in.ParentID
			if parent != nil {
				if *parent == suiteID {
					return fmt.Errorf("%w: suite cannot be its own parent", ErrInvalidRef)
				}
				var parentProject uuid.UUID
				var deleted *time.Time
				err := tx.QueryRow(ctx, `
					SELECT project_id, deleted_at FROM test_suites WHERE id = $1 FOR UPDATE`, *parent).
					Scan(&parentProject, &deleted)
				if errors.Is(err, pgx.ErrNoRows) {
					return ErrNotFound
				}
				if err != nil {
					return err
				}
				if deleted != nil {
					return fmt.Errorf("%w: parent suite is deleted", ErrInvalidRef)
				}
				if parentProject != out.ProjectID {
					return fmt.Errorf("%w: parent suite belongs to another project", ErrInvalidRef)
				}
				// Cycle: new parent must not be a descendant of this suite.
				var isCycle bool
				err = tx.QueryRow(ctx, `
					WITH RECURSIVE tree AS (
						SELECT id FROM test_suites WHERE id = $1
						UNION ALL
						SELECT c.id FROM test_suites c JOIN tree t ON c.parent_id = t.id
					)
					SELECT EXISTS(SELECT 1 FROM tree WHERE id = $2)`, suiteID, *parent).Scan(&isCycle)
				if err != nil {
					return err
				}
				if isCycle {
					return fmt.Errorf("%w: reparent would create a cycle", ErrInvalidRef)
				}
			}
		}
		err := tx.QueryRow(ctx, `
			UPDATE test_suites
			SET name = $2, description = $3, parent_id = $4, updated_at = now(), updated_by = $5
			WHERE id = $1 AND deleted_at IS NULL
			RETURNING parent_id, name, description, updated_at, updated_by`,
			suiteID, name, desc, parent, in.UpdatedBy,
		).Scan(&out.ParentID, &out.Name, &out.Description, &out.UpdatedAt, &out.UpdatedBy)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		return insertAudit(ctx, tx, tenantID, actor, actorType, "suite.update", "test_suite", suiteID.String(), map[string]any{
			"code": out.Code,
		})
	})
	if errors.Is(err, ErrNotFound) || errors.Is(err, ErrInvalidRef) {
		return nil, err
	}
	if err != nil {
		return nil, fmt.Errorf("postgres: update suite: %w", err)
	}
	return &out, nil
}

// DeleteSuite soft-deletes an empty suite (no non-deleted children or cases).
func (s *Store) DeleteSuite(ctx context.Context, tenantID, suiteID uuid.UUID, actor, actorType string) error {
	err := s.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		var projectID uuid.UUID
		err := tx.QueryRow(ctx, `
			SELECT project_id FROM test_suites WHERE id = $1 AND deleted_at IS NULL`, suiteID).Scan(&projectID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if err := lockLiveProject(ctx, tx, projectID); err != nil {
			return err
		}
		if err := lockLiveSuite(ctx, tx, suiteID); err != nil {
			return err
		}
		var childSuites, childCases int
		if err := tx.QueryRow(ctx, `
			SELECT
				(SELECT count(*) FROM test_suites WHERE parent_id = $1 AND deleted_at IS NULL),
				(SELECT count(*) FROM test_cases WHERE suite_id = $1 AND deleted_at IS NULL)`, suiteID).
			Scan(&childSuites, &childCases); err != nil {
			return err
		}
		if childSuites > 0 || childCases > 0 {
			return ErrConflict
		}
		tag, err := tx.Exec(ctx, `
			UPDATE test_suites
			SET deleted_at = now(), deleted_by = $2, updated_at = now(), updated_by = $2
			WHERE id = $1 AND deleted_at IS NULL`, suiteID, actor)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return insertAudit(ctx, tx, tenantID, actor, actorType, "suite.delete", "test_suite", suiteID.String(), nil)
	})
	if errors.Is(err, ErrNotFound) || errors.Is(err, ErrConflict) {
		return err
	}
	if err != nil {
		return fmt.Errorf("postgres: delete suite: %w", err)
	}
	return nil
}

// CreateTestCase inserts a case, revision 1, and audit in one transaction.
