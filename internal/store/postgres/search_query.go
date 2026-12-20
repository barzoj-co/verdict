package postgres

import "fmt"

// caseSearchQIndexes holds $n positions for a non-empty q clause.
type caseSearchQIndexes struct {
	Q      int // raw trimmed q
	Prefix int // EscapeILIKE(q) + "%"
	Substr int // "%" + EscapeILIKE(q) + "%"
}

// buildCaseSearchMatchSQL builds the AND ( ... ) match predicate for q.
//
// Arms:
//  1. Weighted FTS on search_tsv (+ live issue keys) — covers body fields
//     (preconditions / expected_result / description / steps) without ILIKE.
//  2. Indexed ILIKE only: code (prefix), automation_key / title / tags (substring),
//     active issue keys (exact or prefix).
//  3. Optional word-level pg_trgm fuzzy arms on indexed title / automation_key /
//     issue keys when useFuzzy is true.
//
// Body-wide ILIKE on unindexed text/JSONB columns is intentionally omitted so
// Postgres can satisfy q via GIN (search_tsv / gin_trgm_ops) without forcing
// sequential scans over large catalogs.
func buildCaseSearchMatchSQL(idx caseSearchQIndexes, useFuzzy bool) string {
	fuzzyArm := ""
	if useFuzzy {
		fuzzyArm = buildCaseFuzzyMatchArms(idx.Q)
	}
	return fmt.Sprintf(`
			  AND (
				(
				  length(plainto_tsquery('simple', $%d)::text) > 0
				  AND (tc.search_tsv || COALESCE(issue_keys.tsv, ''::tsvector)) @@ plainto_tsquery('simple', $%d)
				)
				OR tc.code ILIKE $%d ESCAPE '\'
				OR (tc.automation_key IS NOT NULL AND tc.automation_key ILIKE $%d ESCAPE '\')
				OR tc.title ILIKE $%d ESCAPE '\'
				OR COALESCE(array_to_string(tc.tags, ' '), '') ILIKE $%d ESCAPE '\'
				OR EXISTS (
					SELECT 1 FROM issue_links ilm
					WHERE ilm.tenant_id = tc.tenant_id
					  AND ilm.test_case_id = tc.id
					  AND ilm.deleted_at IS NULL
					  AND (
						lower(ilm.external_key) = lower($%d)
						OR ilm.external_key ILIKE $%d ESCAPE '\'
					  )
				)
				%s
			  )`,
		idx.Q, idx.Q,
		idx.Prefix,
		idx.Substr,
		idx.Substr,
		idx.Substr,
		idx.Q, idx.Prefix,
		fuzzyArm,
	)
}

// buildCaseSearchRankSQL builds the rank expression for a non-empty q.
// Discrete identifier / ILIKE floors dominate; ts_rank_cd adds continuous FTS
// score; fuzzy-only hits stay well below those floors.
func buildCaseSearchRankSQL(idx caseSearchQIndexes, useFuzzy bool) string {
	fuzzyRank := ""
	if useFuzzy {
		fuzzyRank = buildCaseFuzzyRankAdd(idx.Q)
	}
	return fmt.Sprintf(`(
				COALESCE(
					ts_rank_cd(
						tc.search_tsv || COALESCE(issue_keys.tsv, ''::tsvector),
						plainto_tsquery('simple', $%d)
					),
					0
				)
				+ CASE
					WHEN lower(tc.code) = lower($%d) THEN 100
					WHEN tc.code ILIKE $%d ESCAPE '\' THEN 80
					ELSE 0
				  END
				+ CASE
					WHEN tc.automation_key IS NOT NULL AND lower(tc.automation_key) = lower($%d) THEN 70
					WHEN tc.automation_key IS NOT NULL AND tc.automation_key ILIKE $%d ESCAPE '\' THEN 50
					ELSE 0
				  END
				+ CASE
					WHEN EXISTS (
						SELECT 1 FROM issue_links ilr
						WHERE ilr.tenant_id = tc.tenant_id
						  AND ilr.test_case_id = tc.id
						  AND ilr.deleted_at IS NULL
						  AND (
							lower(ilr.external_key) = lower($%d)
							OR ilr.external_key ILIKE $%d ESCAPE '\'
						  )
					) THEN 70
					ELSE 0
				  END
				+ CASE WHEN tc.title ILIKE $%d ESCAPE '\' THEN 40 ELSE 0 END
				+ CASE WHEN COALESCE(array_to_string(tc.tags, ' '), '') ILIKE $%d ESCAPE '\' THEN 20 ELSE 0 END
				%s
			)`,
		idx.Q,
		idx.Q, idx.Prefix,
		idx.Q, idx.Substr,
		idx.Q, idx.Prefix,
		idx.Substr,
		idx.Substr,
		fuzzyRank,
	)
}

// buildCaseFuzzyMatchArms returns OR arms for word-level pg_trgm on indexed
// title / automation_key / issue keys. Empty when the caller disables fuzzy.
func buildCaseFuzzyMatchArms(qIdx int) string {
	titleFuzzy := fuzzyWordMatchSQL(qIdx, "tc.title")
	autoFuzzy := fuzzyWordMatchSQL(qIdx, "tc.automation_key")
	issueFuzzy := fuzzyWordMatchSQL(qIdx, "ilz.external_key")
	return fmt.Sprintf(`
				OR %s
				OR (tc.automation_key IS NOT NULL AND %s)
				OR EXISTS (
					SELECT 1 FROM issue_links ilz
					WHERE ilz.tenant_id = tc.tenant_id
					  AND ilz.test_case_id = tc.id
					  AND ilz.deleted_at IS NULL
					  AND %s
				)`, titleFuzzy, autoFuzzy, issueFuzzy)
}

// buildCaseFuzzyRankAdd returns small continuous rank additives for fuzzy-only
// hits so exact/FTS/ILIKE floors stay above them.
func buildCaseFuzzyRankAdd(qIdx int) string {
	titleFuzzy := fuzzyWordMatchSQL(qIdx, "tc.title")
	autoFuzzy := fuzzyWordMatchSQL(qIdx, "tc.automation_key")
	issueRankFuzzy := fuzzyWordMatchSQL(qIdx, "ilzr.external_key")
	return fmt.Sprintf(`
				+ CASE
					WHEN %s THEN word_similarity($%d, tc.title) * 0.05
					ELSE 0
				  END
				+ CASE
					WHEN tc.automation_key IS NOT NULL AND %s
					THEN word_similarity($%d, tc.automation_key) * 0.04
					ELSE 0
				  END
				+ CASE
					WHEN EXISTS (
						SELECT 1 FROM issue_links ilzr
						WHERE ilzr.tenant_id = tc.tenant_id
						  AND ilzr.test_case_id = tc.id
						  AND ilzr.deleted_at IS NULL
						  AND %s
					) THEN 0.04
					ELSE 0
				  END`, titleFuzzy, qIdx, autoFuzzy, qIdx, issueRankFuzzy)
}

// buildSuiteSearchMatchSQL builds the AND ( ... ) match predicate for suite q
// (code prefix + name substring; both covered by gin_trgm indexes).
func buildSuiteSearchMatchSQL(prefixIdx, substrIdx int) string {
	return fmt.Sprintf(`
			  AND (
				ts.code ILIKE $%d ESCAPE '\'
				OR ts.name ILIKE $%d ESCAPE '\'
			  )`, prefixIdx, substrIdx)
}
