package postgres

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

const (
	searchDefaultLimit            = 50
	searchMaxLimit                = 200
	searchFuzzyMinRunes           = 3
	searchFuzzyMaxLenDelta        = 2
	searchWordSimilarityThreshold = "0.4"
)

// fuzzyWordMatchSQL is an indexable <% probe plus a token-vs-token recheck.
// Both $q and the column are split on non-alnum. Every non-empty query token
// must match some column token:
//   - len(qw) ≥ 3: |len(tw)-len(qw)| ≤ 2 and word_similarity(qw, tw) ≥ 0.4
//   - len(qw) < 3: case-insensitive exact token equality
//
// At least one query token must be len ≥ 3 (typos). That rejects issue-key
// queries (ANDR-17 → ANDR + 17) falsely matching "Android login" or "andr
// filler" (17 has nowhere to land), while still accepting 1-edit typos
// (tenat → tenant) and multi-token typos (tenat isolaton → tenant isolation).
func fuzzyWordMatchSQL(qIdx int, columnExpr string) string {
	return fmt.Sprintf(`(
				$%d <%% (%s)
				AND EXISTS (
					SELECT 1
					FROM regexp_split_to_table($%d::text, '[^[:alnum:]]+') AS _min(qw)
					WHERE char_length(_min.qw) >= %d
				)
				AND NOT EXISTS (
					SELECT 1
					FROM regexp_split_to_table($%d::text, '[^[:alnum:]]+') AS _qw(qw)
					WHERE char_length(_qw.qw) > 0
					  AND NOT EXISTS (
						SELECT 1
						FROM regexp_split_to_table(%s, '[^[:alnum:]]+') AS _tw(tw)
						WHERE char_length(_tw.tw) > 0
						  AND (
							(
								char_length(_qw.qw) >= %d
								AND abs(char_length(_tw.tw) - char_length(_qw.qw)) <= %d
								AND word_similarity(_qw.qw, _tw.tw) >= %s::float8
							)
							OR (
								char_length(_qw.qw) < %d
								AND lower(_tw.tw) = lower(_qw.qw)
							)
						  )
					  )
				)
			)`, qIdx, columnExpr, qIdx, searchFuzzyMinRunes, qIdx, columnExpr, searchFuzzyMinRunes, searchFuzzyMaxLenDelta, searchWordSimilarityThreshold, searchFuzzyMinRunes)
}

// SearchTestCasesParams filters cross-project test case search.
type SearchTestCasesParams struct {
	Q                  string
	ProjectID          *uuid.UUID
	SuiteID            *uuid.UUID
	IncludeDescendants bool
	Status             string
	IssueKey           string
	Provider           string
	Tags               []string // AND: case must contain all tags (exact, after service normalize)
	HasAutomation      *bool
	Restrict           bool
	AllowedIDs         []uuid.UUID
	Limit              int
	Cursor             string
}

// SearchSuitesParams filters cross-project suite search.
type SearchSuitesParams struct {
	Q          string
	ProjectID  *uuid.UUID
	Restrict   bool
	AllowedIDs []uuid.UUID
	Limit      int
	Cursor     string
}

type searchCursor struct {
	Rank      *float64  `json:"r,omitempty"`
	UpdatedAt time.Time `json:"u"`
	ID        uuid.UUID `json:"i"`
}

// clampLimit returns defaultVal when limit <= 0, maxVal when limit > maxVal, else limit.
func clampLimit(limit, defaultVal, maxVal int) int {
	if limit <= 0 {
		return defaultVal
	}
	if limit > maxVal {
		return maxVal
	}
	return limit
}

func clampSearchLimit(limit int) int {
	return clampLimit(limit, searchDefaultLimit, searchMaxLimit)
}

// EscapeILIKE escapes \, %, and _ for use with ILIKE ... ESCAPE '\'.
func EscapeILIKE(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `%`, `\%`)
	s = strings.ReplaceAll(s, `_`, `\_`)
	return s
}

func encodeSearchCursor(c searchCursor) string {
	b, err := json.Marshal(c)
	if err != nil {
		return ""
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

func decodeSearchCursor(raw string) (searchCursor, error) {
	var c searchCursor
	if raw == "" {
		return c, nil
	}
	b, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return c, fmt.Errorf("%w", ErrInvalidCursor)
	}
	if err := json.Unmarshal(b, &c); err != nil {
		return c, fmt.Errorf("%w", ErrInvalidCursor)
	}
	if c.ID == uuid.Nil || c.UpdatedAt.IsZero() {
		return c, fmt.Errorf("%w", ErrInvalidCursor)
	}
	return c, nil
}

// SearchTestCases searches live cases with optional q + facets and cursor pagination.
func (s *Store) SearchTestCases(ctx context.Context, tenantID uuid.UUID, p SearchTestCasesParams) ([]TestCase, string, error) {
	p.Limit = clampSearchLimit(p.Limit)
	q := strings.TrimSpace(p.Q)
	escaped := EscapeILIKE(q)
	prefix := escaped + "%"
	substr := "%" + escaped + "%"

	var out []TestCase
	var next string
	useFuzzy := q != "" && utf8.RuneCountInString(q) >= searchFuzzyMinRunes
	err := s.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		if useFuzzy {
			// Prefer GIN-accelerated <% ; threshold is transaction-local so the
			// default 0.6 does not reject 1-edit typos on short words (~0.44).
			if _, err := tx.Exec(ctx,
				`SELECT set_config('pg_trgm.word_similarity_threshold', $1, true)`,
				searchWordSimilarityThreshold,
			); err != nil {
				return fmt.Errorf("postgres: set word_similarity_threshold: %w", err)
			}
		}

		args := []any{}
		add := func(v any) int {
			args = append(args, v)
			return len(args)
		}

		filter := `
			FROM test_cases tc
			JOIN projects p ON p.tenant_id = tc.tenant_id AND p.id = tc.project_id
			LEFT JOIN LATERAL (
				SELECT setweight(to_tsvector('simple', string_agg(il.external_key, ' ')), 'A') AS tsv
				FROM issue_links il
				WHERE il.tenant_id = tc.tenant_id
				  AND il.test_case_id = tc.id
				  AND il.deleted_at IS NULL
			) issue_keys ON true
			WHERE tc.deleted_at IS NULL
			  AND p.deleted_at IS NULL`

		if p.Restrict {
			idx := add(p.AllowedIDs)
			filter += fmt.Sprintf(` AND tc.project_id = ANY($%d::uuid[])`, idx)
		}
		if p.ProjectID != nil {
			idx := add(*p.ProjectID)
			filter += fmt.Sprintf(` AND tc.project_id = $%d`, idx)
		}
		if p.Status != "" {
			idx := add(p.Status)
			filter += fmt.Sprintf(` AND tc.status = $%d`, idx)
		}
		if len(p.Tags) > 0 {
			idx := add(p.Tags)
			filter += fmt.Sprintf(` AND tc.tags @> $%d::text[]`, idx)
		}
		if p.HasAutomation != nil {
			if *p.HasAutomation {
				filter += ` AND tc.automation_key IS NOT NULL AND tc.automation_key <> ''`
			} else {
				filter += ` AND (tc.automation_key IS NULL OR tc.automation_key = '')`
			}
		}
		if p.IssueKey != "" || p.Provider != "" {
			filter += `
			  AND EXISTS (
				SELECT 1 FROM issue_links ilf
				WHERE ilf.tenant_id = tc.tenant_id
				  AND ilf.test_case_id = tc.id
				  AND ilf.deleted_at IS NULL`
			if p.IssueKey != "" {
				idx := add(p.IssueKey)
				filter += fmt.Sprintf(` AND ilf.external_key = $%d`, idx)
			}
			if p.Provider != "" {
				idx := add(p.Provider)
				filter += fmt.Sprintf(` AND ilf.provider = $%d`, idx)
			}
			filter += `)`
		}
		if p.SuiteID != nil {
			suiteIdx := add(*p.SuiteID)
			if p.IncludeDescendants {
				filter += fmt.Sprintf(`
			  AND tc.suite_id IN (
				WITH RECURSIVE tree AS (
					SELECT s.id FROM test_suites s
					WHERE s.id = $%d AND s.deleted_at IS NULL
					UNION ALL
					SELECT c.id FROM test_suites c
					JOIN tree t ON c.parent_id = t.id
					WHERE c.deleted_at IS NULL
				)
				SELECT id FROM tree
			  )`, suiteIdx)
			} else {
				filter += fmt.Sprintf(` AND tc.suite_id = $%d`, suiteIdx)
			}
		}

		rankExpr := `0::float8`
		if q != "" {
			idx := caseSearchQIndexes{
				Q:      add(q),
				Prefix: add(prefix),
				Substr: add(substr),
			}
			filter += buildCaseSearchMatchSQL(idx, useFuzzy)
			rankExpr = buildCaseSearchRankSQL(idx, useFuzzy)
		}

		orderBy := `tc.updated_at DESC, tc.id DESC`
		if q != "" {
			orderBy = `rank DESC, tc.updated_at DESC, tc.id DESC`
		}

		if p.Cursor != "" {
			cur, err := decodeSearchCursor(p.Cursor)
			if err != nil {
				return err
			}
			if err := RequireVisibleID(ctx, tx, `SELECT id FROM test_cases WHERE id = $1`, cur.ID); err != nil {
				return err
			}
			uIdx := add(cur.UpdatedAt)
			iIdx := add(cur.ID)
			if q != "" && cur.Rank != nil {
				rIdx := add(*cur.Rank)
				filter += fmt.Sprintf(`
			  AND (
				(%s) < $%d
				OR ((%s) = $%d AND (tc.updated_at, tc.id) < ($%d, $%d))
			  )`, rankExpr, rIdx, rankExpr, rIdx, uIdx, iIdx)
			} else {
				filter += fmt.Sprintf(` AND (tc.updated_at, tc.id) < ($%d, $%d)`, uIdx, iIdx)
			}
		}

		limitIdx := add(p.Limit + 1)
		query := fmt.Sprintf(`
			SELECT tc.id, tc.project_id, p.key, tc.suite_id, tc.code, tc.title, tc.description,
			       tc.preconditions, tc.steps, tc.expected_result, tc.priority, tc.status,
			       tc.automation_key, tc.tags, tc.current_revision,
			       tc.created_at, tc.created_by, tc.updated_at, tc.updated_by, tc.deleted_at, tc.deleted_by,
			       (%s) AS rank
			%s
			ORDER BY %s
			LIMIT $%d`, rankExpr, filter, orderBy, limitIdx)

		rows, err := tx.Query(ctx, query, args...)
		if err != nil {
			return err
		}
		defer rows.Close()

		type ranked struct {
			tc   TestCase
			rank float64
		}
		var rankedOut []ranked
		for rows.Next() {
			var c TestCase
			var stepsJSON []byte
			var rank float64
			c.TenantID = tenantID
			if err := rows.Scan(
				&c.ID, &c.ProjectID, &c.ProjectKey, &c.SuiteID, &c.Code, &c.Title, &c.Description,
				&c.Preconditions, &stepsJSON, &c.ExpectedResult, &c.Priority, &c.Status,
				&c.AutomationKey, &c.Tags, &c.Version,
				&c.CreatedAt, &c.CreatedBy, &c.UpdatedAt, &c.UpdatedBy, &c.DeletedAt, &c.DeletedBy,
				&rank,
			); err != nil {
				return err
			}
			if err := json.Unmarshal(stepsJSON, &c.Steps); err != nil {
				c.Steps = []TestStep{}
			}
			if c.Tags == nil {
				c.Tags = []string{}
			}
			rankedOut = append(rankedOut, ranked{tc: c, rank: rank})
		}
		if err := rows.Err(); err != nil {
			return err
		}

		if len(rankedOut) > p.Limit {
			last := rankedOut[p.Limit-1]
			cur := searchCursor{UpdatedAt: last.tc.UpdatedAt, ID: last.tc.ID}
			if q != "" {
				r := last.rank
				cur.Rank = &r
			}
			next = encodeSearchCursor(cur)
			rankedOut = rankedOut[:p.Limit]
		}
		out = make([]TestCase, 0, len(rankedOut))
		for _, r := range rankedOut {
			out = append(out, r.tc)
		}
		return nil
	})
	if err != nil {
		return nil, "", fmt.Errorf("postgres: search test cases: %w", err)
	}
	return out, next, nil
}

// SearchSuites searches live suites by code prefix and name substring.
func (s *Store) SearchSuites(ctx context.Context, tenantID uuid.UUID, p SearchSuitesParams) ([]TestSuite, string, error) {
	p.Limit = clampSearchLimit(p.Limit)
	q := strings.TrimSpace(p.Q)
	escaped := EscapeILIKE(q)
	prefix := escaped + "%"
	substr := "%" + escaped + "%"

	var out []TestSuite
	var next string
	err := s.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		args := []any{}
		add := func(v any) int {
			args = append(args, v)
			return len(args)
		}

		filter := `
			FROM test_suites ts
			JOIN projects p ON p.tenant_id = ts.tenant_id AND p.id = ts.project_id
			WHERE ts.deleted_at IS NULL
			  AND p.deleted_at IS NULL`
		if p.Restrict {
			idx := add(p.AllowedIDs)
			filter += fmt.Sprintf(` AND ts.project_id = ANY($%d::uuid[])`, idx)
		}
		if p.ProjectID != nil {
			idx := add(*p.ProjectID)
			filter += fmt.Sprintf(` AND ts.project_id = $%d`, idx)
		}
		if q != "" {
			filter += buildSuiteSearchMatchSQL(add(prefix), add(substr))
		}

		if p.Cursor != "" {
			cur, err := decodeSearchCursor(p.Cursor)
			if err != nil {
				return err
			}
			if err := RequireVisibleID(ctx, tx, `SELECT id FROM test_suites WHERE id = $1`, cur.ID); err != nil {
				return err
			}
			uIdx := add(cur.UpdatedAt)
			iIdx := add(cur.ID)
			filter += fmt.Sprintf(` AND (ts.updated_at, ts.id) < ($%d, $%d)`, uIdx, iIdx)
		}

		limitIdx := add(p.Limit + 1)
		query := `
			SELECT ts.id, ts.project_id, p.key, ts.parent_id, ts.code, ts.name, ts.description,
			       ts.created_at, ts.created_by, ts.updated_at, ts.updated_by, ts.deleted_at, ts.deleted_by
			` + filter + fmt.Sprintf(`
			ORDER BY ts.updated_at DESC, ts.id DESC
			LIMIT $%d`, limitIdx)

		rows, err := tx.Query(ctx, query, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var suite TestSuite
			suite.TenantID = tenantID
			if err := rows.Scan(
				&suite.ID, &suite.ProjectID, &suite.ProjectKey, &suite.ParentID, &suite.Code, &suite.Name, &suite.Description,
				&suite.CreatedAt, &suite.CreatedBy, &suite.UpdatedAt, &suite.UpdatedBy, &suite.DeletedAt, &suite.DeletedBy,
			); err != nil {
				return err
			}
			out = append(out, suite)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		if len(out) > p.Limit {
			last := out[p.Limit-1]
			next = encodeSearchCursor(searchCursor{UpdatedAt: last.UpdatedAt, ID: last.ID})
			out = out[:p.Limit]
		}
		return nil
	})
	if err != nil {
		return nil, "", fmt.Errorf("postgres: search suites: %w", err)
	}
	return out, next, nil
}
