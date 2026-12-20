package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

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
