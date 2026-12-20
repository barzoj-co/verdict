-- T-05 / REQ-SRCH-001..006: weighted full-text search + suite/issue trigram indexes.
-- Forward-only: do not edit 001..009.
-- Expands test_cases.search_tsv with setweight ranks using language-agnostic 'simple'.
-- Case codes and tags are intentionally omitted from search_tsv:
--   - codes match via prefix/exact ILIKE only (anti-collision vs issue keys)
--   - tags match via escaped ILIKE / exact facet filter (array_to_string/casts are not IMMUTABLE)
-- Issue keys are joined live from active issue_links (read-your-writes).
-- pg_trgm is already installed by bootstrap; this migration does not CREATE EXTENSION.

DROP INDEX IF EXISTS test_cases_search_tsv_idx;

ALTER TABLE test_cases DROP COLUMN IF EXISTS search_tsv;

ALTER TABLE test_cases
  ADD COLUMN search_tsv TSVECTOR GENERATED ALWAYS AS (
    setweight(
      to_tsvector('simple', coalesce(automation_key, '')),
      'A'
    )
    || setweight(
      to_tsvector('simple', coalesce(title, '')),
      'B'
    )
    || setweight(
      to_tsvector(
        'simple',
        coalesce(preconditions, '') || ' ' ||
        coalesce(expected_result, '') || ' ' ||
        coalesce(description, '')
      ),
      'C'
    )
    || setweight(
      to_tsvector('simple', coalesce(steps::text, '')),
      'D'
    )
  ) STORED;

CREATE INDEX IF NOT EXISTS test_cases_search_tsv_idx
  ON test_cases USING gin (search_tsv);

CREATE INDEX IF NOT EXISTS test_cases_tags_gin_idx
  ON test_cases USING gin (tags);

CREATE INDEX IF NOT EXISTS test_suites_code_trgm_idx
  ON test_suites USING gin (code gin_trgm_ops);

CREATE INDEX IF NOT EXISTS test_suites_name_trgm_idx
  ON test_suites USING gin (name gin_trgm_ops);

CREATE INDEX IF NOT EXISTS issue_links_external_key_trgm_idx
  ON issue_links USING gin (external_key gin_trgm_ops)
  WHERE deleted_at IS NULL;

-- Grants unchanged from 004 (SELECT/INSERT/UPDATE for verdict_app; no DELETE).
-- FORCE RLS already enabled on test_cases, test_suites, and issue_links.
