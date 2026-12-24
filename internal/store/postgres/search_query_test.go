package postgres

import (
	"strings"
	"testing"
)

func TestClampLimit(t *testing.T) {
	t.Parallel()
	const def, max = 50, 200
	cases := []struct {
		in, want int
	}{
		{0, def},
		{-1, def},
		{50, 50},
		{200, 200},
		{201, max},
		{1000, max},
	}
	for _, tc := range cases {
		if got := clampLimit(tc.in, def, max); got != tc.want {
			t.Fatalf("clampLimit(%d): got %d want %d", tc.in, got, tc.want)
		}
	}
	if got := clampSearchLimit(201); got != searchMaxLimit {
		t.Fatalf("clampSearchLimit(201): got %d want %d", got, searchMaxLimit)
	}
	if got := clampSearchLimit(0); got != searchDefaultLimit {
		t.Fatalf("clampSearchLimit(0): got %d want %d", got, searchDefaultLimit)
	}
}

func TestBuildCaseSearchMatchSQL_IndexedILIKEOnly(t *testing.T) {
	t.Parallel()
	idx := caseSearchQIndexes{Q: 1, Prefix: 2, Substr: 3}

	sql := buildCaseSearchMatchSQL(idx, false)

	// Body-wide ILIKE must not appear — those columns are unindexed and force seq scans.
	for _, banned := range []string{
		"preconditions ILIKE",
		"expected_result ILIKE",
		"description ILIKE",
		"steps::text ILIKE",
		"tc.steps ILIKE",
	} {
		if strings.Contains(sql, banned) {
			t.Fatalf("match SQL must not contain body ILIKE %q:\n%s", banned, sql)
		}
	}

	// Indexed / intended arms stay present.
	for _, want := range []string{
		"tc.search_tsv",
		"@@ plainto_tsquery('simple', $1)",
		"tc.code ILIKE $2 ESCAPE",
		"tc.automation_key ILIKE $3 ESCAPE",
		"tc.title ILIKE $3 ESCAPE",
		"array_to_string(tc.tags, ' ')",
		"ilm.external_key ILIKE $2 ESCAPE",
	} {
		if !strings.Contains(sql, want) {
			t.Fatalf("match SQL missing %q:\n%s", want, sql)
		}
	}

	if strings.Contains(sql, "word_similarity") || strings.Contains(sql, "<%") {
		t.Fatalf("useFuzzy=false must omit fuzzy arms:\n%s", sql)
	}
}

func TestBuildCaseSearchMatchSQL_FuzzyArms(t *testing.T) {
	t.Parallel()
	idx := caseSearchQIndexes{Q: 4, Prefix: 5, Substr: 6}
	sql := buildCaseSearchMatchSQL(idx, true)

	for _, want := range []string{
		"$4 <% (tc.title)",
		"$4 <% (tc.automation_key)",
		"$4 <% (ilz.external_key)",
		"word_similarity",
	} {
		if !strings.Contains(sql, want) {
			t.Fatalf("fuzzy match SQL missing %q:\n%s", want, sql)
		}
	}
	for _, banned := range []string{
		"preconditions ILIKE",
		"expected_result ILIKE",
		"description ILIKE",
		"steps::text ILIKE",
	} {
		if strings.Contains(sql, banned) {
			t.Fatalf("fuzzy match SQL must not revive body ILIKE %q", banned)
		}
	}
}

func TestBuildCaseSearchRankSQL(t *testing.T) {
	t.Parallel()
	idx := caseSearchQIndexes{Q: 1, Prefix: 2, Substr: 3}

	rank := buildCaseSearchRankSQL(idx, false)
	for _, want := range []string{
		"ts_rank_cd(",
		"plainto_tsquery('simple', $1)",
		"WHEN lower(tc.code) = lower($1) THEN 100",
		"WHEN tc.code ILIKE $2 ESCAPE '\\' THEN 80",
		"WHEN tc.automation_key IS NOT NULL AND lower(tc.automation_key) = lower($1) THEN 70",
		"WHEN tc.automation_key IS NOT NULL AND tc.automation_key ILIKE $3 ESCAPE '\\' THEN 50",
		"THEN 70",
		"WHEN tc.title ILIKE $3 ESCAPE '\\' THEN 40",
		"WHEN COALESCE(array_to_string(tc.tags, ' '), '') ILIKE $3 ESCAPE '\\' THEN 20",
	} {
		if !strings.Contains(rank, want) {
			t.Fatalf("rank SQL missing %q:\n%s", want, rank)
		}
	}
	if strings.Contains(rank, "word_similarity") {
		t.Fatalf("useFuzzy=false rank must omit fuzzy additives:\n%s", rank)
	}

	fuzzyRank := buildCaseSearchRankSQL(idx, true)
	for _, want := range []string{
		"word_similarity($1, tc.title) * 0.05",
		"word_similarity($1, tc.automation_key) * 0.04",
		"THEN 0.04",
	} {
		if !strings.Contains(fuzzyRank, want) {
			t.Fatalf("fuzzy rank SQL missing %q:\n%s", want, fuzzyRank)
		}
	}
}

func TestBuildCaseFuzzyHelpers(t *testing.T) {
	t.Parallel()
	arms := buildCaseFuzzyMatchArms(7)
	if !strings.Contains(arms, "$7 <% (tc.title)") {
		t.Fatalf("fuzzy arms missing title probe:\n%s", arms)
	}
	add := buildCaseFuzzyRankAdd(7)
	if !strings.Contains(add, "word_similarity($7, tc.title) * 0.05") {
		t.Fatalf("fuzzy rank add missing title term:\n%s", add)
	}
}

func TestBuildSuiteSearchMatchSQL(t *testing.T) {
	t.Parallel()
	sql := buildSuiteSearchMatchSQL(8, 9)
	want := []string{
		"ts.code ILIKE $8 ESCAPE '\\'",
		"ts.name ILIKE $9 ESCAPE '\\'",
	}
	for _, w := range want {
		if !strings.Contains(sql, w) {
			t.Fatalf("suite match missing %q:\n%s", w, sql)
		}
	}
}

func TestCaseSearchSQL_IndexFriendlyShape(t *testing.T) {
	t.Parallel()
	// Structure guard (avoids flaky EXPLAIN on tiny tables): q match must be
	// expressible via GIN search_tsv + gin_trgm on title/code/automation_key
	// and must not OR in unindexed body columns.
	idx := caseSearchQIndexes{Q: 1, Prefix: 2, Substr: 3}
	match := buildCaseSearchMatchSQL(idx, true)
	rank := buildCaseSearchRankSQL(idx, true)

	combined := match + "\n" + rank
	if strings.Count(combined, "ILIKE") == 0 {
		t.Fatal("expected indexed ILIKE arms")
	}
	bodyCols := []string{"tc.preconditions", "tc.expected_result", "tc.description", "tc.steps"}
	for _, col := range bodyCols {
		// FTS covers body via search_tsv; the generated column expression is
		// not inlined here. Body columns must not appear in match/rank SQL.
		if strings.Contains(combined, col) {
			t.Fatalf("match/rank must not reference body column %s directly:\n%s", col, combined)
		}
	}
	if !strings.Contains(match, "tc.search_tsv") {
		t.Fatal("match must use weighted search_tsv for body/FTS coverage")
	}
}

func TestFuzzyWordMatchSQL_Shape(t *testing.T) {
	t.Parallel()
	got := fuzzyWordMatchSQL(3, "tc.title")
	for _, want := range []string{
		"$3 <% (tc.title)",
		"regexp_split_to_table($3::text, '[^[:alnum:]]+')",
		"char_length(_min.qw) >= 3",
		"abs(char_length(_tw.tw) - char_length(_qw.qw)) <= 2",
		"word_similarity(_qw.qw, _tw.tw) >= 0.4::float8",
		"lower(_tw.tw) = lower(_qw.qw)",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("fuzzyWordMatchSQL missing %q:\n%s", want, got)
		}
	}
}
