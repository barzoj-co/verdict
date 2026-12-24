package postgres

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Issue link roles persisted on issue_links.link_type.
const (
	IssueLinkTypeRequirement = "requirement"
	IssueLinkTypeBug         = "bug"
)

// IssueLink is an active external tracker link row.
type IssueLink struct {
	TenantID           uuid.UUID
	ID                 uuid.UUID
	TestCaseID         uuid.UUID
	TestCaseCode       string
	Provider           string
	IssueKey           string
	LinkType           string
	ACID               *string
	URL                *string
	VerificationStatus string
	CreatedAt          time.Time
	CreatedBy          string
}

// CreateIssueLinkInput is the persistence payload for attaching a link.
type CreateIssueLinkInput struct {
	TestCaseID         uuid.UUID
	Provider           string
	IssueKey           string
	LinkType           string
	ACID               *string
	URL                *string
	VerificationStatus string
	CreatedBy          string
}

// CreateIssueLinkResult is returned by CreateIssueLink.
type CreateIssueLinkResult struct {
	Link    IssueLink
	Created bool
}

// IssueCoverageParams filters coverage queries.
type IssueCoverageParams struct {
	IssueKey   string
	Provider   string // empty = resolve from active links
	LinkType   string // required; callers default to requirement
	ACID       *string
	Branch     string // empty = main|master
	LastN      int    // 0 = omit last_n_statuses
	Restrict   bool
	AllowedIDs []uuid.UUID
}

// IssueCoverageCase is one linked case with computed status.
type IssueCoverageCase struct {
	TestCaseID    uuid.UUID
	TestCaseCode  string
	ProjectKey    string
	Provider      string
	IssueKey      string
	ACID          *string
	LatestStatus  string
	LastNStatuses []string
}

// IssueCoverageSummary aggregates latest statuses.
type IssueCoverageSummary struct {
	TotalCases int
	Passed     int
	Failed     int
	Blocked    int
	Skipped    int
	Retest     int
	Error      int
	NotRun     int
}

// IssueCoverage is the store-level coverage payload.
type IssueCoverage struct {
	Provider string
	IssueKey string
	LinkType string
	ACID     *string
	Branch   string
	Cases    []IssueCoverageCase
	Summary  IssueCoverageSummary
}

// DistinctProvidersForIssue returns sorted distinct providers with active links
// for issue_key (and optional ac_id) within the caller's project visibility,
// filtered to the given link_type.
func (s *Store) DistinctProvidersForIssue(ctx context.Context, tenantID uuid.UUID, issueKey string, linkType string, acID *string, restrict bool, allowedIDs []uuid.UUID) ([]string, error) {
	var providers []string
	err := s.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		query := `
			SELECT DISTINCT il.provider
			FROM issue_links il
			JOIN test_cases tc ON tc.tenant_id = il.tenant_id AND tc.id = il.test_case_id
			JOIN projects p ON p.tenant_id = tc.tenant_id AND p.id = tc.project_id
			WHERE il.deleted_at IS NULL
			  AND tc.deleted_at IS NULL
			  AND p.deleted_at IS NULL
			  AND il.external_key = $1
			  AND il.link_type = $2
			  AND ($3::text IS NULL OR COALESCE(il.ac_id, '') = COALESCE($3, ''))`
		args := []any{issueKey, linkType, acID}
		if restrict {
			query += ` AND tc.project_id = ANY($4::uuid[])`
			args = append(args, allowedIDs)
		}
		query += ` ORDER BY il.provider ASC`
		rows, err := tx.Query(ctx, query, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var p string
			if err := rows.Scan(&p); err != nil {
				return err
			}
			providers = append(providers, p)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, fmt.Errorf("postgres: distinct issue providers: %w", err)
	}
	return providers, nil
}

// ListIssueLinks returns active links for a live test case (project not deleted).
// When linkType is non-empty, only that role is returned.
func (s *Store) ListIssueLinks(ctx context.Context, tenantID uuid.UUID, caseRef string, linkType string) ([]IssueLink, error) {
	var out []IssueLink
	err := s.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		var tc TestCase
		if err := loadLiveCaseByRef(ctx, tx, tenantID, caseRef, &tc); err != nil {
			return err
		}
		query := `
			SELECT il.id, il.test_case_id, tc.code, il.provider, il.external_key, il.link_type, il.ac_id,
			       il.external_url, il.verification_status, il.created_at, il.created_by
			FROM issue_links il
			JOIN test_cases tc ON tc.tenant_id = il.tenant_id AND tc.id = il.test_case_id
			WHERE il.test_case_id = $1 AND il.deleted_at IS NULL`
		args := []any{tc.ID}
		if linkType != "" {
			query += ` AND il.link_type = $2`
			args = append(args, linkType)
		}
		query += ` ORDER BY il.created_at ASC, il.id ASC`
		rows, err := tx.Query(ctx, query, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		return scanIssueLinks(rows, tenantID, &out)
	})
	if errorsIsNotFound(err) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("postgres: list issue links: %w", err)
	}
	return out, nil
}

// CreateIssueLink inserts a link or returns the existing active duplicate.
// Soft-deleted prior rows are retained; re-linking always inserts a new row.
func (s *Store) CreateIssueLink(ctx context.Context, tenantID uuid.UUID, caseRef string, in CreateIssueLinkInput, actor, actorType string) (*CreateIssueLinkResult, error) {
	var result CreateIssueLinkResult
	err := s.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		var tc TestCase
		if err := loadLiveCaseByRef(ctx, tx, tenantID, caseRef, &tc); err != nil {
			return err
		}
		in.TestCaseID = tc.ID

		acKey := ""
		if in.ACID != nil {
			acKey = *in.ACID
		}
		var existing IssueLink
		err := tx.QueryRow(ctx, `
			SELECT il.id, il.test_case_id, tc.code, il.provider, il.external_key, il.link_type, il.ac_id,
			       il.external_url, il.verification_status, il.created_at, il.created_by
			FROM issue_links il
			JOIN test_cases tc ON tc.tenant_id = il.tenant_id AND tc.id = il.test_case_id
			WHERE il.test_case_id = $1
			  AND il.provider = $2
			  AND il.external_key = $3
			  AND il.link_type = $4
			  AND COALESCE(il.ac_id, '') = $5
			  AND il.deleted_at IS NULL
			LIMIT 1`,
			tc.ID, in.Provider, in.IssueKey, in.LinkType, acKey,
		).Scan(
			&existing.ID, &existing.TestCaseID, &existing.TestCaseCode, &existing.Provider, &existing.IssueKey,
			&existing.LinkType, &existing.ACID, &existing.URL, &existing.VerificationStatus, &existing.CreatedAt, &existing.CreatedBy,
		)
		if err == nil {
			existing.TenantID = tenantID
			result.Link = existing
			result.Created = false
			return nil
		}
		if err != nil && err != pgx.ErrNoRows {
			return err
		}

		status := in.VerificationStatus
		if status == "" {
			status = "unverified"
		}
		out := IssueLink{
			TenantID:           tenantID,
			ID:                 uuid.New(),
			TestCaseID:         tc.ID,
			TestCaseCode:       tc.Code,
			Provider:           in.Provider,
			IssueKey:           in.IssueKey,
			LinkType:           in.LinkType,
			ACID:               in.ACID,
			URL:                in.URL,
			VerificationStatus: status,
			CreatedBy:          in.CreatedBy,
		}
		if _, err := tx.Exec(ctx, `SAVEPOINT issue_link_insert`); err != nil {
			return err
		}
		err = tx.QueryRow(ctx, `
			INSERT INTO issue_links (
				tenant_id, id, test_case_id, provider, external_key, link_type, ac_id, external_url,
				verification_status, created_by
			) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
			RETURNING created_at`,
			tenantID, out.ID, tc.ID, in.Provider, in.IssueKey, in.LinkType, in.ACID, in.URL, status, in.CreatedBy,
		).Scan(&out.CreatedAt)
		if err != nil {
			if isUniqueViolation(err) {
				// Unique violation aborts the statement; roll back to the savepoint
				// so the follow-up SELECT can read the concurrent winner.
				if _, rbErr := tx.Exec(ctx, `ROLLBACK TO SAVEPOINT issue_link_insert`); rbErr != nil {
					return rbErr
				}
				err = tx.QueryRow(ctx, `
					SELECT il.id, il.test_case_id, tc.code, il.provider, il.external_key, il.link_type, il.ac_id,
					       il.external_url, il.verification_status, il.created_at, il.created_by
					FROM issue_links il
					JOIN test_cases tc ON tc.tenant_id = il.tenant_id AND tc.id = il.test_case_id
					WHERE il.test_case_id = $1
					  AND il.provider = $2
					  AND il.external_key = $3
					  AND il.link_type = $4
					  AND COALESCE(il.ac_id, '') = $5
					  AND il.deleted_at IS NULL
					LIMIT 1`,
					tc.ID, in.Provider, in.IssueKey, in.LinkType, acKey,
				).Scan(
					&existing.ID, &existing.TestCaseID, &existing.TestCaseCode, &existing.Provider, &existing.IssueKey,
					&existing.LinkType, &existing.ACID, &existing.URL, &existing.VerificationStatus, &existing.CreatedAt, &existing.CreatedBy,
				)
				if err != nil {
					return err
				}
				existing.TenantID = tenantID
				result.Link = existing
				result.Created = false
				return nil
			}
			_, _ = tx.Exec(ctx, `ROLLBACK TO SAVEPOINT issue_link_insert`)
			return err
		}
		if _, err := tx.Exec(ctx, `RELEASE SAVEPOINT issue_link_insert`); err != nil {
			return err
		}
		details := map[string]any{
			"provider": in.Provider, "issue_key": in.IssueKey, "link_type": in.LinkType,
			"test_case_id": tc.ID.String(), "verification_status": status,
		}
		if in.ACID != nil {
			details["ac_id"] = *in.ACID
		}
		if err := insertAudit(ctx, tx, tenantID, actor, actorType, "issue_link.create", "issue_link", out.ID.String(), details); err != nil {
			return err
		}
		result.Link = out
		result.Created = true
		return nil
	})
	if errorsIsNotFound(err) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("postgres: create issue link: %w", err)
	}
	return &result, nil
}

// DeleteIssueLink soft-unlinks a link belonging to caseRef.
func (s *Store) DeleteIssueLink(ctx context.Context, tenantID uuid.UUID, caseRef string, linkID uuid.UUID, actor, actorType string) error {
	err := s.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		var tc TestCase
		if err := loadLiveCaseByRef(ctx, tx, tenantID, caseRef, &tc); err != nil {
			return err
		}
		var linkType string
		err := tx.QueryRow(ctx, `
			UPDATE issue_links
			SET deleted_at = now(), deleted_by = $3
			WHERE id = $1 AND test_case_id = $2 AND deleted_at IS NULL
			RETURNING link_type`,
			linkID, tc.ID, actor).Scan(&linkType)
		if err != nil {
			if err == pgx.ErrNoRows {
				return ErrNotFound
			}
			return err
		}
		return insertAudit(ctx, tx, tenantID, actor, actorType, "issue_link.delete", "issue_link", linkID.String(), map[string]any{
			"test_case_id": tc.ID.String(),
			"link_type":    linkType,
		})
	})
	if errorsIsNotFound(err) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("postgres: delete issue link: %w", err)
	}
	return nil
}

// GetIssueCoverage returns linked cases and latest/last_n statuses for an issue.
func (s *Store) GetIssueCoverage(ctx context.Context, tenantID uuid.UUID, p IssueCoverageParams) (*IssueCoverage, error) {
	out := &IssueCoverage{
		Provider: p.Provider,
		IssueKey: p.IssueKey,
		LinkType: p.LinkType,
		ACID:     p.ACID,
		Branch:   p.Branch,
		Cases:    []IssueCoverageCase{},
	}
	err := s.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		query := `
			SELECT il.id, il.test_case_id, tc.code, p.key, il.provider, il.external_key, il.ac_id
			FROM issue_links il
			JOIN test_cases tc ON tc.tenant_id = il.tenant_id AND tc.id = il.test_case_id
			JOIN projects p ON p.tenant_id = tc.tenant_id AND p.id = tc.project_id
			WHERE il.deleted_at IS NULL
			  AND tc.deleted_at IS NULL
			  AND p.deleted_at IS NULL
			  AND il.external_key = $1
			  AND il.provider = $2
			  AND il.link_type = $3
			  AND ($4::text IS NULL OR COALESCE(il.ac_id, '') = COALESCE($4, ''))`
		args := []any{p.IssueKey, p.Provider, p.LinkType, p.ACID}
		if p.Restrict {
			query += ` AND tc.project_id = ANY($5::uuid[])`
			args = append(args, p.AllowedIDs)
		}
		query += ` ORDER BY p.key ASC, tc.code ASC, il.created_at ASC`
		rows, err := tx.Query(ctx, query, args...)
		if err != nil {
			return err
		}
		defer rows.Close()

		type linked struct {
			linkID uuid.UUID
			c      IssueCoverageCase
		}
		var linkedCases []linked
		for rows.Next() {
			var l linked
			if err := rows.Scan(&l.linkID, &l.c.TestCaseID, &l.c.TestCaseCode, &l.c.ProjectKey, &l.c.Provider, &l.c.IssueKey, &l.c.ACID); err != nil {
				return err
			}
			linkedCases = append(linkedCases, l)
		}
		if err := rows.Err(); err != nil {
			return err
		}

		seen := make(map[uuid.UUID]int, len(linkedCases))
		for i := range linkedCases {
			c := linkedCases[i].c
			if idx, ok := seen[c.TestCaseID]; ok {
				// Same case linked under multiple ac_id values: keep one coverage row.
				if !sameOptionalString(out.Cases[idx].ACID, c.ACID) {
					out.Cases[idx].ACID = nil
				}
				continue
			}
			statuses, err := loadCaseResultStatuses(ctx, tx, c.TestCaseID, p.Branch, p.LastN)
			if err != nil {
				return err
			}
			if len(statuses) == 0 {
				c.LatestStatus = "not-run"
			} else {
				c.LatestStatus = statuses[0]
				if p.LastN > 0 {
					c.LastNStatuses = statuses
				}
			}
			seen[c.TestCaseID] = len(out.Cases)
			out.Cases = append(out.Cases, c)
			out.Summary.TotalCases++
			switch c.LatestStatus {
			case "passed":
				out.Summary.Passed++
			case "failed":
				out.Summary.Failed++
			case "blocked":
				out.Summary.Blocked++
			case "skipped":
				out.Summary.Skipped++
			case "retest":
				out.Summary.Retest++
			case "error":
				out.Summary.Error++
			case "not-run":
				out.Summary.NotRun++
			default:
				out.Summary.NotRun++
			}
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("postgres: issue coverage: %w", err)
	}
	return out, nil
}

func loadCaseResultStatuses(ctx context.Context, tx pgx.Tx, caseID uuid.UUID, branch string, lastN int) ([]string, error) {
	limit := lastN
	if limit <= 0 {
		limit = 1
	}
	var rows pgx.Rows
	var err error
	if strings.TrimSpace(branch) == "" {
		rows, err = tx.Query(ctx, `
			SELECT trs.status
			FROM test_results trs
			JOIN test_runs tr ON tr.tenant_id = trs.tenant_id AND tr.id = trs.run_id
			WHERE trs.test_case_id = $1
			  AND trs.is_current
			  AND tr.deleted_at IS NULL
			  AND tr.git_branch IN ('main', 'master')
			ORDER BY trs.created_at DESC, trs.id DESC
			LIMIT $2`, caseID, limit)
	} else {
		rows, err = tx.Query(ctx, `
			SELECT trs.status
			FROM test_results trs
			JOIN test_runs tr ON tr.tenant_id = trs.tenant_id AND tr.id = trs.run_id
			WHERE trs.test_case_id = $1
			  AND trs.is_current
			  AND tr.deleted_at IS NULL
			  AND tr.git_branch = $2
			ORDER BY trs.created_at DESC, trs.id DESC
			LIMIT $3`, caseID, branch, limit)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var st string
		if err := rows.Scan(&st); err != nil {
			return nil, err
		}
		out = append(out, st)
	}
	return out, rows.Err()
}

func loadLiveCaseByRef(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, ref string, out *TestCase) error {
	if err := loadCaseByRef(ctx, tx, tenantID, ref, false, out); err != nil {
		return err
	}
	var projectDeleted *time.Time
	if err := tx.QueryRow(ctx, `SELECT deleted_at FROM projects WHERE id = $1`, out.ProjectID).Scan(&projectDeleted); err != nil {
		if err == pgx.ErrNoRows {
			return ErrNotFound
		}
		return err
	}
	if projectDeleted != nil {
		return ErrNotFound
	}
	return nil
}

func scanIssueLinks(rows pgx.Rows, tenantID uuid.UUID, out *[]IssueLink) error {
	for rows.Next() {
		var l IssueLink
		l.TenantID = tenantID
		if err := rows.Scan(
			&l.ID, &l.TestCaseID, &l.TestCaseCode, &l.Provider, &l.IssueKey, &l.LinkType,
			&l.ACID, &l.URL, &l.VerificationStatus, &l.CreatedAt, &l.CreatedBy,
		); err != nil {
			return err
		}
		*out = append(*out, l)
	}
	return rows.Err()
}

func errorsIsNotFound(err error) bool {
	return errors.Is(err, ErrNotFound)
}

func sameOptionalString(a, b *string) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}

// CountIssueLinksIncludingDeleted is a test helper surface for soft-unlink retention.
func (s *Store) CountIssueLinksIncludingDeleted(ctx context.Context, tenantID, caseID uuid.UUID) (active, total int, err error) {
	err = s.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx, `
			SELECT
				count(*) FILTER (WHERE deleted_at IS NULL),
				count(*)
			FROM issue_links
			WHERE test_case_id = $1`, caseID).Scan(&active, &total)
	})
	if err != nil {
		return 0, 0, fmt.Errorf("postgres: count issue links: %w", err)
	}
	return active, total, nil
}
