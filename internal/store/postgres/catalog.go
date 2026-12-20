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
)

// Project is a tenant-owned project row.
type Project struct {
	TenantID    uuid.UUID
	ID          uuid.UUID
	Key         string
	Name        string
	Description string
	CreatedAt   time.Time
	CreatedBy   string
	UpdatedAt   time.Time
	UpdatedBy   string
	DeletedAt   *time.Time
	DeletedBy   *string
}

// TestSuite is a nestable suite row.
type TestSuite struct {
	TenantID    uuid.UUID
	ID          uuid.UUID
	ProjectID   uuid.UUID
	ProjectKey  string
	ParentID    *uuid.UUID
	Code        string
	Name        string
	Description string
	CreatedAt   time.Time
	CreatedBy   string
	UpdatedAt   time.Time
	UpdatedBy   string
	DeletedAt   *time.Time
	DeletedBy   *string
}

// TestStep is one ordered step in a test case.
type TestStep struct {
	Action   string `json:"action"`
	Expected string `json:"expected"`
}

// TestCase is a catalog case row.
type TestCase struct {
	TenantID       uuid.UUID
	ID             uuid.UUID
	ProjectID      uuid.UUID
	ProjectKey     string
	SuiteID        *uuid.UUID
	Code           string
	Title          string
	Description    string
	Preconditions  string
	Steps          []TestStep
	ExpectedResult string
	Priority       string
	Status         string
	AutomationKey  *string
	Tags           []string
	Version        int
	CreatedAt      time.Time
	CreatedBy      string
	UpdatedAt      time.Time
	UpdatedBy      string
	DeletedAt      *time.Time
	DeletedBy      *string
}

// TestCaseRevision is an append-only revision snapshot.
type TestCaseRevision struct {
	ID           uuid.UUID
	TenantID     uuid.UUID
	TestCaseID   uuid.UUID
	Revision     int
	Snapshot     map[string]any
	ChangedAt    time.Time
	ChangedBy    string
	ChangeReason string
}

// CreateProjectInput is the create-project payload.
type CreateProjectInput struct {
	Key         string
	Name        string
	Description string
	CreatedBy   string
}

// UpdateProjectInput is the patch-project payload.
type UpdateProjectInput struct {
	Name        *string
	Description *string
	UpdatedBy   string
}

// CreateSuiteInput is the create-suite payload.
type CreateSuiteInput struct {
	ProjectID   uuid.UUID
	ParentID    *uuid.UUID
	Name        string
	Description string
	CreatedBy   string
}

// UpdateSuiteInput is the patch-suite payload.
type UpdateSuiteInput struct {
	Name        *string
	Description *string
	ParentID    **uuid.UUID // nil = leave; non-nil pointer to nil = clear; non-nil pointer to value = set
	UpdatedBy   string
}

// CreateTestCaseInput is the create-case payload.
type CreateTestCaseInput struct {
	ProjectID      uuid.UUID
	SuiteID        *uuid.UUID
	Title          string
	Description    string
	Preconditions  string
	Steps          []TestStep
	ExpectedResult string
	Priority       string
	Status         string
	AutomationKey  *string
	Tags           []string
	CreatedBy      string
}

// UpdateTestCaseInput is the patch-case payload.
type UpdateTestCaseInput struct {
	ExpectedVersion int
	Title           *string
	SuiteID         **uuid.UUID
	Description     *string
	Preconditions   *string
	Steps           *[]TestStep
	ExpectedResult  *string
	Priority        *string
	Status          *string
	AutomationKey   **string // nil leave; *nil clear; *string set
	Tags            *[]string
	UpdatedBy       string
	ChangeReason    string
}

// ListSuitesParams filters suite listing.
type ListSuitesParams struct {
	ParentID           *uuid.UUID
	FilterParent       bool // when true, filter by ParentID (nil = roots)
	IncludeDescendants bool
	IncludeDeleted     bool
}

// ListTestCasesParams filters case listing.
type ListTestCasesParams struct {
	SuiteID            *uuid.UUID
	IncludeDescendants bool
	Status             string
	Tag                string
	AutomationKey      string
	IncludeDeleted     bool
	Limit              int
	Cursor             string
}

// CreateProject inserts a project and audit row.
func (s *Store) CreateProject(ctx context.Context, tenantID uuid.UUID, in CreateProjectInput, actor, actorType string) (*Project, error) {
	var out Project
	err := s.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		out.ID = uuid.New()
		out.TenantID = tenantID
		out.Key = in.Key
		out.Name = in.Name
		out.Description = in.Description
		out.CreatedBy = in.CreatedBy
		out.UpdatedBy = in.CreatedBy
		var suiteSeq, caseSeq int64
		if err := tx.QueryRow(ctx, `
			SELECT COALESCE(MAX(suite_seq), 0), COALESCE(MAX(case_seq), 0)
			FROM projects WHERE key = $1`, in.Key).Scan(&suiteSeq, &caseSeq); err != nil {
			return err
		}
		err := tx.QueryRow(ctx, `
			INSERT INTO projects (tenant_id, id, key, name, description, created_by, updated_by, suite_seq, case_seq)
			VALUES ($1, $2, $3, $4, $5, $6, $6, $7, $8)
			RETURNING created_at, updated_at`,
			tenantID, out.ID, in.Key, in.Name, in.Description, in.CreatedBy, suiteSeq, caseSeq,
		).Scan(&out.CreatedAt, &out.UpdatedAt)
		if err != nil {
			if isUniqueViolation(err) {
				return ErrConflict
			}
			return err
		}
		return insertAudit(ctx, tx, tenantID, actor, actorType, "project.create", "project", out.ID.String(), map[string]any{
			"key": in.Key, "name": in.Name,
		})
	})
	if errors.Is(err, ErrConflict) {
		return nil, ErrConflict
	}
	if err != nil {
		return nil, fmt.Errorf("postgres: create project: %w", err)
	}
	return &out, nil
}

// ListProjects lists projects. When restrict is true, only IDs in allowedIDs are returned
// (an empty allowedIDs set yields an empty list). When restrict is false, all visible projects
// are returned (token is unrestricted).
func (s *Store) ListProjects(ctx context.Context, tenantID uuid.UUID, includeDeleted, restrict bool, allowedIDs []uuid.UUID) ([]Project, error) {
	var out []Project
	err := s.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT id, key, name, description, created_at, created_by, updated_at, updated_by, deleted_at, deleted_by
			FROM projects
			WHERE ($1 OR deleted_at IS NULL)
			  AND (NOT $2 OR id = ANY($3::uuid[]))
			ORDER BY key ASC`, includeDeleted, restrict, allowedIDs)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var p Project
			p.TenantID = tenantID
			if err := rows.Scan(
				&p.ID, &p.Key, &p.Name, &p.Description,
				&p.CreatedAt, &p.CreatedBy, &p.UpdatedAt, &p.UpdatedBy,
				&p.DeletedAt, &p.DeletedBy,
			); err != nil {
				return err
			}
			out = append(out, p)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, fmt.Errorf("postgres: list projects: %w", err)
	}
	return out, nil
}

// GetProjectByKey fetches a project by key.
func (s *Store) GetProjectByKey(ctx context.Context, tenantID uuid.UUID, key string, includeDeleted bool) (*Project, error) {
	var out Project
	err := s.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		return scanProject(ctx, tx, tenantID, `
			SELECT id, key, name, description, created_at, created_by, updated_at, updated_by, deleted_at, deleted_by
			FROM projects
			WHERE key = $1 AND ($2 OR deleted_at IS NULL)
			ORDER BY (deleted_at IS NULL) DESC, deleted_at DESC NULLS LAST
			LIMIT 1`, &out, key, includeDeleted)
	})
	if errors.Is(err, ErrNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("postgres: get project: %w", err)
	}
	return &out, nil
}

// GetProjectByID fetches a project by id.
func (s *Store) GetProjectByID(ctx context.Context, tenantID, projectID uuid.UUID, includeDeleted bool) (*Project, error) {
	var out Project
	err := s.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		return scanProject(ctx, tx, tenantID, `
			SELECT id, key, name, description, created_at, created_by, updated_at, updated_by, deleted_at, deleted_by
			FROM projects
			WHERE id = $1 AND ($2 OR deleted_at IS NULL)`, &out, projectID, includeDeleted)
	})
	if errors.Is(err, ErrNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("postgres: get project by id: %w", err)
	}
	return &out, nil
}

// UpdateProject patches a project by id.
func (s *Store) UpdateProject(ctx context.Context, tenantID, projectID uuid.UUID, in UpdateProjectInput, actor, actorType string) (*Project, error) {
	var out Project
	err := s.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		if err := scanProject(ctx, tx, tenantID, `
			SELECT id, key, name, description, created_at, created_by, updated_at, updated_by, deleted_at, deleted_by
			FROM projects WHERE id = $1 AND deleted_at IS NULL`, &out, projectID); err != nil {
			return err
		}
		name := out.Name
		desc := out.Description
		if in.Name != nil {
			name = *in.Name
		}
		if in.Description != nil {
			desc = *in.Description
		}
		err := tx.QueryRow(ctx, `
			UPDATE projects
			SET name = $2, description = $3, updated_at = now(), updated_by = $4
			WHERE id = $1 AND deleted_at IS NULL
			RETURNING name, description, updated_at, updated_by`,
			out.ID, name, desc, in.UpdatedBy,
		).Scan(&out.Name, &out.Description, &out.UpdatedAt, &out.UpdatedBy)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		return insertAudit(ctx, tx, tenantID, actor, actorType, "project.update", "project", out.ID.String(), map[string]any{
			"key": out.Key, "name": name,
		})
	})
	if errors.Is(err, ErrNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("postgres: update project: %w", err)
	}
	return &out, nil
}

// DeleteProject soft-deletes a project by id.
func (s *Store) DeleteProject(ctx context.Context, tenantID, projectID uuid.UUID, actor, actorType string) error {
	err := s.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		var id uuid.UUID
		var key string
		err := tx.QueryRow(ctx, `
			UPDATE projects
			SET deleted_at = now(), deleted_by = $2, updated_at = now(), updated_by = $2
			WHERE id = $1 AND deleted_at IS NULL
			RETURNING id, key`, projectID, actor).Scan(&id, &key)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		return insertAudit(ctx, tx, tenantID, actor, actorType, "project.delete", "project", id.String(), map[string]any{
			"key": key,
		})
	})
	if errors.Is(err, ErrNotFound) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("postgres: delete project: %w", err)
	}
	return nil
}

// CreateSuite inserts a suite with an atomically assigned TS-<KEY>-<n> code.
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

// ErrInvalidRef indicates a bad parent/suite/case reference (map to 400).
var ErrInvalidRef = errors.New("postgres: invalid reference")

// ListSuites lists suites in a project.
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
		args := []any{projectID, p.IncludeDeleted, p.Status, p.Tag, p.AutomationKey}
		filter := `
			FROM test_cases tc
			JOIN projects p ON p.tenant_id = tc.tenant_id AND p.id = tc.project_id
			WHERE tc.project_id = $1
			  AND ($2 OR tc.deleted_at IS NULL)
			  AND ($3 = '' OR tc.status = $3)
			  AND ($4 = '' OR $4 = ANY(tc.tags))
			  AND ($5 = '' OR tc.automation_key = $5)`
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
		if p.Cursor != "" {
			if id, err := uuid.Parse(p.Cursor); err == nil {
				var code string
				if err := tx.QueryRow(ctx, `SELECT code FROM test_cases WHERE id = $1`, id).Scan(&code); err == nil {
					codeIdx := len(args) + 1
					idIdx := len(args) + 2
					filter += fmt.Sprintf(` AND (tc.code, tc.id) > ($%d, $%d)`, codeIdx, idIdx)
					args = append(args, code, id)
				}
			}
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

func lockLiveProject(ctx context.Context, tx pgx.Tx, projectID uuid.UUID) error {
	var id uuid.UUID
	err := tx.QueryRow(ctx, `
		SELECT id FROM projects WHERE id = $1 AND deleted_at IS NULL FOR UPDATE`, projectID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

func lockLiveSuite(ctx context.Context, tx pgx.Tx, suiteID uuid.UUID) error {
	var id uuid.UUID
	err := tx.QueryRow(ctx, `
		SELECT id FROM test_suites WHERE id = $1 AND deleted_at IS NULL FOR UPDATE`, suiteID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

func insertAudit(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, actor, actorType, action, entityType, entityID string, details map[string]any) error {
	var detailsJSON any
	if details != nil {
		b, err := json.Marshal(details)
		if err != nil {
			return err
		}
		detailsJSON = string(b)
	}
	_, err := tx.Exec(ctx, `
		INSERT INTO audit_log (tenant_id, actor, actor_type, action, entity_type, entity_id, details)
		VALUES ($1, $2, $3, $4, $5, $6, COALESCE($7::jsonb, '{}'::jsonb))`,
		tenantID, actor, actorType, action, entityType, entityID, detailsJSON,
	)
	return err
}

func scanProject(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, query string, out *Project, args ...any) error {
	out.TenantID = tenantID
	err := tx.QueryRow(ctx, query, args...).Scan(
		&out.ID, &out.Key, &out.Name, &out.Description,
		&out.CreatedAt, &out.CreatedBy, &out.UpdatedAt, &out.UpdatedBy,
		&out.DeletedAt, &out.DeletedBy,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

func scanSuites(rows pgx.Rows, tenantID uuid.UUID, out *[]TestSuite) error {
	for rows.Next() {
		var s TestSuite
		s.TenantID = tenantID
		if err := rows.Scan(
			&s.ID, &s.ProjectID, &s.ProjectKey, &s.ParentID, &s.Code, &s.Name, &s.Description,
			&s.CreatedAt, &s.CreatedBy, &s.UpdatedAt, &s.UpdatedBy, &s.DeletedAt, &s.DeletedBy,
		); err != nil {
			return err
		}
		*out = append(*out, s)
	}
	return rows.Err()
}

func scanCases(rows pgx.Rows, tenantID uuid.UUID, out *[]TestCase) error {
	for rows.Next() {
		var c TestCase
		c.TenantID = tenantID
		var steps []byte
		var tags []string
		if err := rows.Scan(
			&c.ID, &c.ProjectID, &c.ProjectKey, &c.SuiteID, &c.Code, &c.Title, &c.Description,
			&c.Preconditions, &steps, &c.ExpectedResult, &c.Priority, &c.Status,
			&c.AutomationKey, &tags, &c.Version,
			&c.CreatedAt, &c.CreatedBy, &c.UpdatedAt, &c.UpdatedBy, &c.DeletedAt, &c.DeletedBy,
		); err != nil {
			return err
		}
		if len(steps) > 0 {
			_ = json.Unmarshal(steps, &c.Steps)
		}
		if c.Steps == nil {
			c.Steps = []TestStep{}
		}
		c.Tags = tags
		if c.Tags == nil {
			c.Tags = []string{}
		}
		*out = append(*out, c)
	}
	return rows.Err()
}

func loadSuiteByRef(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, ref string, includeDeleted bool, out *TestSuite) error {
	ref = strings.TrimSpace(ref)
	if id, err := uuid.Parse(ref); err == nil {
		return loadSuiteByID(ctx, tx, tenantID, id, includeDeleted, out)
	}
	return loadSuiteByCode(ctx, tx, tenantID, ref, includeDeleted, out)
}

func loadSuiteByID(ctx context.Context, tx pgx.Tx, tenantID, id uuid.UUID, includeDeleted bool, out *TestSuite) error {
	out.TenantID = tenantID
	err := tx.QueryRow(ctx, `
		SELECT s.id, s.project_id, p.key, s.parent_id, s.code, s.name, s.description,
		       s.created_at, s.created_by, s.updated_at, s.updated_by, s.deleted_at, s.deleted_by
		FROM test_suites s
		JOIN projects p ON p.tenant_id = s.tenant_id AND p.id = s.project_id
		WHERE s.id = $1 AND ($2 OR s.deleted_at IS NULL)`, id, includeDeleted).Scan(
		&out.ID, &out.ProjectID, &out.ProjectKey, &out.ParentID, &out.Code, &out.Name, &out.Description,
		&out.CreatedAt, &out.CreatedBy, &out.UpdatedAt, &out.UpdatedBy, &out.DeletedAt, &out.DeletedBy,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

func loadSuiteByCode(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, code string, includeDeleted bool, out *TestSuite) error {
	out.TenantID = tenantID
	err := tx.QueryRow(ctx, `
		SELECT s.id, s.project_id, p.key, s.parent_id, s.code, s.name, s.description,
		       s.created_at, s.created_by, s.updated_at, s.updated_by, s.deleted_at, s.deleted_by
		FROM test_suites s
		JOIN projects p ON p.tenant_id = s.tenant_id AND p.id = s.project_id
		WHERE s.code = $1 AND ($2 OR s.deleted_at IS NULL)`, code, includeDeleted).Scan(
		&out.ID, &out.ProjectID, &out.ProjectKey, &out.ParentID, &out.Code, &out.Name, &out.Description,
		&out.CreatedAt, &out.CreatedBy, &out.UpdatedAt, &out.UpdatedBy, &out.DeletedAt, &out.DeletedBy,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

func loadCaseByRef(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, ref string, includeDeleted bool, out *TestCase) error {
	ref = strings.TrimSpace(ref)
	if id, err := uuid.Parse(ref); err == nil {
		return loadCaseByID(ctx, tx, tenantID, id, includeDeleted, out)
	}
	return loadCaseByCode(ctx, tx, tenantID, ref, includeDeleted, out)
}

func loadCaseByID(ctx context.Context, tx pgx.Tx, tenantID, id uuid.UUID, includeDeleted bool, out *TestCase) error {
	rows, err := tx.Query(ctx, `
		SELECT tc.id, tc.project_id, p.key, tc.suite_id, tc.code, tc.title, tc.description,
		       tc.preconditions, tc.steps, tc.expected_result, tc.priority, tc.status,
		       tc.automation_key, tc.tags, tc.current_revision,
		       tc.created_at, tc.created_by, tc.updated_at, tc.updated_by, tc.deleted_at, tc.deleted_by
		FROM test_cases tc
		JOIN projects p ON p.tenant_id = tc.tenant_id AND p.id = tc.project_id
		WHERE tc.id = $1 AND ($2 OR tc.deleted_at IS NULL)`, id, includeDeleted)
	if err != nil {
		return err
	}
	defer rows.Close()
	var list []TestCase
	if err := scanCases(rows, tenantID, &list); err != nil {
		return err
	}
	if len(list) == 0 {
		return ErrNotFound
	}
	*out = list[0]
	return nil
}

func loadCaseByCode(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, code string, includeDeleted bool, out *TestCase) error {
	rows, err := tx.Query(ctx, `
		SELECT tc.id, tc.project_id, p.key, tc.suite_id, tc.code, tc.title, tc.description,
		       tc.preconditions, tc.steps, tc.expected_result, tc.priority, tc.status,
		       tc.automation_key, tc.tags, tc.current_revision,
		       tc.created_at, tc.created_by, tc.updated_at, tc.updated_by, tc.deleted_at, tc.deleted_by
		FROM test_cases tc
		JOIN projects p ON p.tenant_id = tc.tenant_id AND p.id = tc.project_id
		WHERE tc.code = $1 AND ($2 OR tc.deleted_at IS NULL)`, code, includeDeleted)
	if err != nil {
		return err
	}
	defer rows.Close()
	var list []TestCase
	if err := scanCases(rows, tenantID, &list); err != nil {
		return err
	}
	if len(list) == 0 {
		return ErrNotFound
	}
	*out = list[0]
	return nil
}

func caseSnapshot(c TestCase) ([]byte, error) {
	m := map[string]any{
		"id":              c.ID.String(),
		"project_id":      c.ProjectID.String(),
		"project_key":     c.ProjectKey,
		"code":            c.Code,
		"title":           c.Title,
		"description":     c.Description,
		"preconditions":   c.Preconditions,
		"steps":           c.Steps,
		"expected_result": c.ExpectedResult,
		"priority":        c.Priority,
		"status":          c.Status,
		"tags":            c.Tags,
		"version":         c.Version,
	}
	if c.SuiteID != nil {
		m["suite_id"] = c.SuiteID.String()
	}
	if c.AutomationKey != nil {
		m["automation_key"] = *c.AutomationKey
	}
	return json.Marshal(m)
}
