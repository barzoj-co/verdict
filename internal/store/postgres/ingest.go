package postgres

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// UnmappedResult is an append-only unknown automation_key revision for a run.
type UnmappedResult struct {
	TenantID        uuid.UUID
	ID              uuid.UUID
	RunID           uuid.UUID
	AutomationKey   string
	RawName         string
	Status          string
	DurationMs      *int64
	ErrorMessage    *string
	Duplicate       bool
	OccurrenceCount int32
	IsCurrent       bool
	SupersededBy    *uuid.UUID
	CreatedAt       time.Time
}

// IngestEntry is one collapsed report entry to persist.
type IngestEntry struct {
	AutomationKey   string
	RawName         string
	Status          string
	DurationMs      *int64
	ErrorMessage    *string
	Duplicate       bool
	OccurrenceCount int
}

// IngestReportInput is the persistence payload for a CI report.
type IngestReportInput struct {
	RunID     uuid.UUID
	Format    string // junit|robot
	Payload   []byte
	Entries   []IngestEntry
	Reporter  string
	Actor     string
	ActorType string
	Finish    bool
}

// IngestReportResult summarizes what was written.
type IngestReportResult struct {
	RunID           uuid.UUID
	IngestID        uuid.UUID
	MatchedCount    int32
	UnmappedCount   int32
	UnchangedCount  int32
	Finished        bool
	CurrentMatched  int32
	CurrentUnmapped int32
}

// ListUnmappedResultsParams lists unmapped revisions for a run.
type ListUnmappedResultsParams struct {
	IncludeSuperseded bool
	Limit             int
	Cursor            string
}

// CreateTestRunAndIngestReport creates a CI run (with frozen snapshot) and ingests
// report entries in a single tenant transaction. On any persistence error the whole
// unit rolls back so retries never leave an orphan empty source=ci run.
func (s *Store) CreateTestRunAndIngestReport(
	ctx context.Context,
	tenantID uuid.UUID,
	runIn CreateTestRunInput,
	ingestIn IngestReportInput,
	actor, actorType string,
) (*TestRun, *IngestReportResult, error) {
	if err := validateIngestFormat(ingestIn.Format); err != nil {
		return nil, nil, err
	}
	sum := sha256.Sum256(ingestIn.Payload)
	payloadHash := hex.EncodeToString(sum[:])

	var runOut TestRun
	var ingestOut IngestReportResult
	err := s.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		run, err := createTestRunTx(ctx, tx, tenantID, runIn, actor, actorType)
		if err != nil {
			return err
		}
		runOut = *run
		ingestIn.RunID = run.ID
		res, err := ingestReportTx(ctx, tx, tenantID, ingestIn, payloadHash)
		if err != nil {
			return err
		}
		ingestOut = *res
		return nil
	})
	if errors.Is(err, ErrNotFound) || errors.Is(err, ErrInvalidResultStatus) || errors.Is(err, ErrInvalidRef) {
		return nil, nil, err
	}
	if err != nil {
		return nil, nil, fmt.Errorf("postgres: create test run and ingest: %w", err)
	}
	return &runOut, &ingestOut, nil
}

// IngestReport applies collapsed report entries into matched results and unmapped rows.
// Identical current revisions are left unchanged (idempotent re-ingest).
func (s *Store) IngestReport(ctx context.Context, tenantID uuid.UUID, in IngestReportInput) (*IngestReportResult, error) {
	if err := validateIngestFormat(in.Format); err != nil {
		return nil, err
	}
	sum := sha256.Sum256(in.Payload)
	payloadHash := hex.EncodeToString(sum[:])

	var out IngestReportResult
	err := s.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		res, err := ingestReportTx(ctx, tx, tenantID, in, payloadHash)
		if err != nil {
			return err
		}
		out = *res
		return nil
	})
	if errors.Is(err, ErrNotFound) || errors.Is(err, ErrInvalidResultStatus) || errors.Is(err, ErrInvalidRef) {
		return nil, err
	}
	if err != nil {
		return nil, fmt.Errorf("postgres: ingest report: %w", err)
	}
	return &out, nil
}

func validateIngestFormat(format string) error {
	if format != "junit" && format != "robot" {
		return fmt.Errorf("%w: invalid ingest format", ErrInvalidRef)
	}
	return nil
}

func ingestReportTx(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, in IngestReportInput, payloadHash string) (*IngestReportResult, error) {
	if err := requireLiveRun(ctx, tx, in.RunID); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `SELECT id FROM test_runs WHERE id = $1 FOR UPDATE`, in.RunID); err != nil {
		return nil, err
	}

	keyToCase, err := loadExpectedAutomationKeys(ctx, tx, in.RunID)
	if err != nil {
		return nil, err
	}

	type pending struct {
		matched bool
		entry   IngestEntry
		caseID  uuid.UUID
		occ     int
	}
	var matchedWritten, unmappedWritten, unchanged int32
	pendingRows := make([]pending, 0, len(in.Entries))
	for _, e := range in.Entries {
		if _, ok := validResultStatuses[e.Status]; !ok {
			return nil, ErrInvalidResultStatus
		}
		occ := e.OccurrenceCount
		if occ < 1 {
			occ = 1
		}
		if caseID, ok := keyToCase[e.AutomationKey]; ok {
			same, err := currentMatchedUnchanged(ctx, tx, in.RunID, caseID, e, occ)
			if err != nil {
				return nil, err
			}
			if same {
				unchanged++
				continue
			}
			pendingRows = append(pendingRows, pending{matched: true, entry: e, caseID: caseID, occ: occ})
			matchedWritten++
			continue
		}
		same, err := currentUnmappedUnchanged(ctx, tx, in.RunID, e, occ)
		if err != nil {
			return nil, err
		}
		if same {
			unchanged++
			continue
		}
		pendingRows = append(pendingRows, pending{matched: false, entry: e, occ: occ})
		unmappedWritten++
	}

	ingestID := uuid.New()
	if _, err := tx.Exec(ctx, `
			INSERT INTO ci_ingests (tenant_id, id, run_id, format, payload_sha256, matched_count, unmapped_count, created_by)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
		tenantID, ingestID, in.RunID, in.Format, payloadHash, matchedWritten, unmappedWritten, in.Actor,
	); err != nil {
		return nil, err
	}

	for _, p := range pendingRows {
		if p.matched {
			if err := insertMatchedResult(ctx, tx, tenantID, in, ingestID, p.caseID, p.entry, p.occ); err != nil {
				return nil, err
			}
		} else {
			if err := insertUnmappedResult(ctx, tx, tenantID, in, ingestID, p.entry, p.occ); err != nil {
				return nil, err
			}
		}
	}

	if err := insertAudit(ctx, tx, tenantID, in.Actor, in.ActorType, "ci_ingest.create", "ci_ingest", ingestID.String(), map[string]any{
		"run_id":         in.RunID.String(),
		"format":         in.Format,
		"matched_count":  matchedWritten,
		"unmapped_count": unmappedWritten,
		"unchanged":      unchanged,
	}); err != nil {
		return nil, err
	}

	// Finish only when the ingest had at least one valid entry (newly stored or
	// idempotent unchanged). Reports with only skipped/invalid entries stay running.
	storedOrPresent := matchedWritten + unmappedWritten + unchanged
	finished := false
	if in.Finish && storedOrPresent > 0 {
		tag, err := tx.Exec(ctx, `
				UPDATE test_runs
				SET status = 'finished', finished_at = COALESCE(finished_at, now())
				WHERE id = $1 AND deleted_at IS NULL`, in.RunID)
		if err != nil {
			return nil, err
		}
		if tag.RowsAffected() > 0 {
			finished = true
			if err := insertAudit(ctx, tx, tenantID, in.Actor, in.ActorType, "test_run.finish", "test_run", in.RunID.String(), map[string]any{
				"via": "ci_ingest",
			}); err != nil {
				return nil, err
			}
		}
	}

	var currentMatched, currentUnmapped int32
	if err := tx.QueryRow(ctx, `
			SELECT count(*)::int FROM test_results WHERE run_id = $1 AND is_current`, in.RunID).Scan(&currentMatched); err != nil {
		return nil, err
	}
	if err := tx.QueryRow(ctx, `
			SELECT count(*)::int FROM unmapped_results WHERE run_id = $1 AND is_current`, in.RunID).Scan(&currentUnmapped); err != nil {
		return nil, err
	}

	return &IngestReportResult{
		RunID:           in.RunID,
		IngestID:        ingestID,
		MatchedCount:    matchedWritten,
		UnmappedCount:   unmappedWritten,
		UnchangedCount:  unchanged,
		Finished:        finished,
		CurrentMatched:  currentMatched,
		CurrentUnmapped: currentUnmapped,
	}, nil
}

func loadExpectedAutomationKeys(ctx context.Context, tx pgx.Tx, runID uuid.UUID) (map[string]uuid.UUID, error) {
	rows, err := tx.Query(ctx, `
		SELECT test_case_id, automation_key
		FROM test_run_expected_cases
		WHERE run_id = $1 AND automation_key IS NOT NULL AND automation_key <> ''`, runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]uuid.UUID{}
	for rows.Next() {
		var id uuid.UUID
		var key string
		if err := rows.Scan(&id, &key); err != nil {
			return nil, err
		}
		out[key] = id
	}
	return out, rows.Err()
}

func currentMatchedUnchanged(ctx context.Context, tx pgx.Tx, runID, caseID uuid.UUID, e IngestEntry, occ int) (bool, error) {
	var status string
	var durationMs *int64
	var errMsg *string
	var dup bool
	var occurrence int32
	err := tx.QueryRow(ctx, `
		SELECT status, duration_ms, error_message, duplicate, occurrence_count
		FROM test_results
		WHERE run_id = $1 AND test_case_id = $2 AND is_current
		LIMIT 1`, runID, caseID).Scan(&status, &durationMs, &errMsg, &dup, &occurrence)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return sameIngestPayload(status, durationMs, errMsg, dup, occurrence, e, occ), nil
}

func currentUnmappedUnchanged(ctx context.Context, tx pgx.Tx, runID uuid.UUID, e IngestEntry, occ int) (bool, error) {
	var status string
	var durationMs *int64
	var errMsg *string
	var rawName string
	var dup bool
	var occurrence int32
	err := tx.QueryRow(ctx, `
		SELECT status, duration_ms, error_message, raw_name, duplicate, occurrence_count
		FROM unmapped_results
		WHERE run_id = $1 AND automation_key = $2 AND is_current
		LIMIT 1`, runID, e.AutomationKey).Scan(&status, &durationMs, &errMsg, &rawName, &dup, &occurrence)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if rawName != e.RawName {
		return false, nil
	}
	return sameIngestPayload(status, durationMs, errMsg, dup, occurrence, e, occ), nil
}

func sameIngestPayload(status string, durationMs *int64, errMsg *string, dup bool, occurrence int32, e IngestEntry, occ int) bool {
	if status != e.Status || dup != e.Duplicate || int(occurrence) != occ {
		return false
	}
	if (durationMs == nil) != (e.DurationMs == nil) {
		return false
	}
	if durationMs != nil && e.DurationMs != nil && *durationMs != *e.DurationMs {
		return false
	}
	if (errMsg == nil) != (e.ErrorMessage == nil) {
		return false
	}
	if errMsg != nil && e.ErrorMessage != nil && *errMsg != *e.ErrorMessage {
		return false
	}
	return true
}

func insertMatchedResult(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, in IngestReportInput, ingestID, caseID uuid.UUID, e IngestEntry, occ int) error {
	resultID := uuid.New()
	var priorID uuid.UUID
	hasPrior := false
	err := tx.QueryRow(ctx, `
		SELECT id FROM test_results
		WHERE run_id = $1 AND test_case_id = $2 AND is_current
		LIMIT 1 FOR UPDATE`, in.RunID, caseID).Scan(&priorID)
	if err == nil {
		hasPrior = true
		if _, err := tx.Exec(ctx, `
			UPDATE test_results SET is_current = false, superseded_by = $1
			WHERE id = $2 AND is_current`, resultID, priorID); err != nil {
			return err
		}
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return err
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO test_results (
			tenant_id, id, run_id, test_case_id, ingest_id, status, duration_ms,
			notes, error_message, step_results, reporter, actor, is_current,
			message, stack_trace, duplicate, occurrence_count
		) VALUES (
			$1, $2, $3, $4, $5, $6, $7,
			NULL, $8, '[]'::jsonb, $9, $10, true,
			$8, $8, $11, $12
		)`,
		tenantID, resultID, in.RunID, caseID, ingestID, e.Status, e.DurationMs,
		e.ErrorMessage, in.Reporter, in.Actor, e.Duplicate, occ,
	); err != nil {
		return err
	}

	action := "test_result.create"
	details := map[string]any{
		"run_id":           in.RunID.String(),
		"case_id":          caseID.String(),
		"status":           e.Status,
		"reporter":         in.Reporter,
		"via":              "ci_ingest",
		"automation_key":   e.AutomationKey,
		"duplicate":        e.Duplicate,
		"occurrence_count": occ,
	}
	if hasPrior {
		action = "test_result.supersede"
		details["superseded_id"] = priorID.String()
	}
	return insertAudit(ctx, tx, tenantID, in.Actor, in.ActorType, action, "test_result", resultID.String(), details)
}

func insertUnmappedResult(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, in IngestReportInput, ingestID uuid.UUID, e IngestEntry, occ int) error {
	resultID := uuid.New()
	var priorID uuid.UUID
	hasPrior := false
	err := tx.QueryRow(ctx, `
		SELECT id FROM unmapped_results
		WHERE run_id = $1 AND automation_key = $2 AND is_current
		LIMIT 1 FOR UPDATE`, in.RunID, e.AutomationKey).Scan(&priorID)
	if err == nil {
		hasPrior = true
		if _, err := tx.Exec(ctx, `
			UPDATE unmapped_results SET is_current = false, superseded_by = $1
			WHERE id = $2 AND is_current`, resultID, priorID); err != nil {
			return err
		}
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return err
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO unmapped_results (
			tenant_id, id, run_id, ingest_id, automation_key, raw_identifier, raw_name,
			status, duration_ms, message, error_message, duplicate, occurrence_count, is_current
		) VALUES (
			$1, $2, $3, $4, $5, $5, $6,
			$7, $8, $9, $9, $10, $11, true
		)`,
		tenantID, resultID, in.RunID, ingestID, e.AutomationKey, e.RawName,
		e.Status, e.DurationMs, e.ErrorMessage, e.Duplicate, occ,
	); err != nil {
		return err
	}

	action := "unmapped_result.create"
	details := map[string]any{
		"run_id":           in.RunID.String(),
		"automation_key":   e.AutomationKey,
		"status":           e.Status,
		"duplicate":        e.Duplicate,
		"occurrence_count": occ,
	}
	if hasPrior {
		action = "unmapped_result.supersede"
		details["superseded_id"] = priorID.String()
	}
	return insertAudit(ctx, tx, tenantID, in.Actor, in.ActorType, action, "unmapped_result", resultID.String(), details)
}

// ListUnmappedResults lists current (or all) unmapped revisions for a run.
func (s *Store) ListUnmappedResults(ctx context.Context, tenantID, runID uuid.UUID, p ListUnmappedResultsParams) ([]UnmappedResult, string, error) {
	if p.Limit <= 0 || p.Limit > 100 {
		p.Limit = 50
	}
	var out []UnmappedResult
	var next string
	err := s.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		if err := requireLiveRun(ctx, tx, runID); err != nil {
			return err
		}
		args := []any{runID, p.IncludeSuperseded}
		filter := `
			FROM unmapped_results ur
			WHERE ur.run_id = $1
			  AND ($2 OR ur.is_current)`
		if p.Cursor != "" {
			if id, err := uuid.Parse(p.Cursor); err == nil {
				var createdAt time.Time
				if err := tx.QueryRow(ctx, `SELECT created_at FROM unmapped_results WHERE id = $1`, id).Scan(&createdAt); err == nil {
					args = append(args, createdAt, id)
					filter += fmt.Sprintf(` AND (ur.created_at, ur.id) < ($%d, $%d)`, len(args)-1, len(args))
				}
			}
		}
		limitIdx := len(args) + 1
		query := `
			SELECT ur.id, ur.run_id, ur.automation_key, ur.raw_name, ur.status, ur.duration_ms,
			       ur.error_message, ur.duplicate, ur.occurrence_count, ur.is_current, ur.superseded_by, ur.created_at
			` + filter + fmt.Sprintf(`
			ORDER BY ur.created_at DESC, ur.id DESC
			LIMIT $%d`, limitIdx)
		args = append(args, p.Limit+1)
		rows, err := tx.Query(ctx, query, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var r UnmappedResult
			if err := rows.Scan(
				&r.ID, &r.RunID, &r.AutomationKey, &r.RawName, &r.Status, &r.DurationMs,
				&r.ErrorMessage, &r.Duplicate, &r.OccurrenceCount, &r.IsCurrent, &r.SupersededBy, &r.CreatedAt,
			); err != nil {
				return err
			}
			r.TenantID = tenantID
			out = append(out, r)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		if len(out) > p.Limit {
			next = out[p.Limit-1].ID.String()
			out = out[:p.Limit]
		}
		return nil
	})
	if errors.Is(err, ErrNotFound) {
		return nil, "", ErrNotFound
	}
	if err != nil {
		return nil, "", fmt.Errorf("postgres: list unmapped results: %w", err)
	}
	return out, next, nil
}
