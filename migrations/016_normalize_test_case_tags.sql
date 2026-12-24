-- Fold live test_cases.tags to lowercase and dedupe (first-seen order).
-- Forward-only data fix for pre-release lowercase-on-write tag policy.
-- Does NOT rewrite test_case_revisions (append-only / immutable history).
-- Does NOT drop or truncate tags that still violate charset/length/count;
-- residuals remain readable via the project tag catalog; writes/filters enforce rules.
-- Pattern: DISABLE RLS → UPDATE → ENABLE + FORCE (migrator has no BYPASSRLS).

ALTER TABLE test_cases DISABLE ROW LEVEL SECURITY;

UPDATE test_cases tc
SET tags = sub.normalized
FROM (
  SELECT
    tc2.id,
    COALESCE((
      SELECT array_agg(x.tag ORDER BY x.ord)
      FROM (
        SELECT DISTINCT ON (lower(btrim(t.tag)))
          lower(btrim(t.tag)) AS tag,
          t.ord
        FROM unnest(tc2.tags) WITH ORDINALITY AS t(tag, ord)
        WHERE btrim(t.tag) <> ''
        ORDER BY lower(btrim(t.tag)), t.ord
      ) x
    ), '{}'::text[]) AS normalized
  FROM test_cases tc2
) sub
WHERE tc.id = sub.id
  AND tc.tags IS DISTINCT FROM sub.normalized;

ALTER TABLE test_cases ENABLE ROW LEVEL SECURITY;
ALTER TABLE test_cases FORCE ROW LEVEL SECURITY;
