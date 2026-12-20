package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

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
