package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/barzoj-co/verdict/internal/auth"
	"github.com/barzoj-co/verdict/internal/ingest"
	"github.com/barzoj-co/verdict/internal/store/postgres"
)

// IngestIssue is a structured non-fatal warning/error for CI mode.
type IngestIssue struct {
	Code    string
	Message string
}

// IngestReportOutcome is the service response for bulk CI ingest.
type IngestReportOutcome struct {
	RunID          *uuid.UUID
	ProjectKey     string
	Format         string
	MatchedCount   int32
	UnmappedCount  int32
	UnchangedCount int32
	Finished       bool
	Warnings       []IngestIssue
	Errors         []IngestIssue
}

// IngestReportInput is the service-facing ingest request.
type IngestReportInput struct {
	Format      string
	XML         string
	Name        *string
	Branch      *string
	CommitSHA   *string
	Release     *string
	PipelineURL *string
	Finish      bool
	KeyRule     string
	NonFatal    bool
	MaxBytes    int64
}

// IngestProjectReport creates a CI run and ingests a report (REQ-ING-001..007).
func (s *RunService) IngestProjectReport(ctx context.Context, p *auth.Principal, projectKey string, in IngestReportInput) (*IngestReportOutcome, error) {
	if err := requireRunWrite(p); err != nil {
		return nil, err
	}
	out := &IngestReportOutcome{ProjectKey: projectKey, Warnings: []IngestIssue{}, Errors: []IngestIssue{}}
	if err := s.checkPayloadSize(in); err != nil {
		return nil, err
	}
	// Request validation runs before project lookup so unknown targets still
	// return 400 for unsupported format / key_rule, including in non-fatal mode.
	if err := validateIngestOptions(in); err != nil {
		return nil, err
	}

	proj, err := s.Store.GetProjectByKey(ctx, p.TenantID, projectKey, false)
	if err != nil {
		if errors.Is(err, postgres.ErrNotFound) {
			if in.NonFatal {
				out.Errors = append(out.Errors, IngestIssue{Code: "unknown_project", Message: "project not found"})
				return out, nil
			}
			return nil, ErrNotFound
		}
		return nil, mapStoreErr(err)
	}
	if !p.AllowedProject(proj.ID) {
		if in.NonFatal {
			out.Errors = append(out.Errors, IngestIssue{Code: "unknown_project", Message: "project not found"})
			return out, nil
		}
		return nil, ErrNotFound
	}

	parsed, perr := s.parseReport(in)
	if perr != nil {
		return s.mapParseErr(out, in.NonFatal, perr)
	}
	out.Warnings = append(out.Warnings, parseWarnings(parsed)...)
	out.Format = strings.ToLower(strings.TrimSpace(in.Format))

	name := fmt.Sprintf("ci-ingest-%s", time.Now().UTC().Format("20060102T150405Z"))
	if n := trimOpt(in.Name); n != nil {
		name = *n
	}

	// Atomic create+ingest so a persistence failure never leaves an empty source=ci run.
	runIn := postgres.CreateTestRunInput{
		ProjectID:   proj.ID,
		Name:        name,
		Source:      "ci",
		ScopeKind:   "project",
		ScopeFilter: map[string]any{},
		Branch:      trimOpt(in.Branch),
		CommitSHA:   trimOpt(in.CommitSHA),
		Release:     trimOpt(in.Release),
		PipelineURL: trimOpt(in.PipelineURL),
	}
	storeIn := postgres.IngestReportInput{
		Format:    out.Format,
		Payload:   []byte(in.XML),
		Entries:   toStoreEntries(parsed),
		Reporter:  reporterFromPrincipal(p),
		Actor:     p.Name,
		ActorType: string(p.ActorType),
		Finish:    in.Finish,
	}
	run, res, err := s.Store.CreateTestRunAndIngestReport(ctx, p.TenantID, runIn, storeIn, p.Name, string(p.ActorType))
	if err != nil {
		return nil, mapRunStoreErr(err)
	}
	id := run.ID
	out.RunID = &id
	out.MatchedCount = res.MatchedCount
	out.UnmappedCount = res.UnmappedCount
	out.UnchangedCount = res.UnchangedCount
	out.Finished = res.Finished
	return out, nil
}

// IngestRunReport appends a report to an existing run.
func (s *RunService) IngestRunReport(ctx context.Context, p *auth.Principal, runID uuid.UUID, in IngestReportInput) (*IngestReportOutcome, error) {
	if err := requireRunWrite(p); err != nil {
		return nil, err
	}
	out := &IngestReportOutcome{Warnings: []IngestIssue{}, Errors: []IngestIssue{}}
	if err := s.checkPayloadSize(in); err != nil {
		return nil, err
	}
	// Request validation runs before run lookup so unknown targets still
	// return 400 for unsupported format / key_rule, including in non-fatal mode.
	if err := validateIngestOptions(in); err != nil {
		return nil, err
	}

	run, err := s.Store.GetTestRun(ctx, p.TenantID, runID)
	if err != nil {
		if errors.Is(err, postgres.ErrNotFound) {
			if in.NonFatal {
				out.Errors = append(out.Errors, IngestIssue{Code: "unknown_run", Message: "run not found"})
				return out, nil
			}
			return nil, ErrNotFound
		}
		return nil, mapStoreErr(err)
	}
	if !p.AllowedProject(run.ProjectID) {
		if in.NonFatal {
			out.Errors = append(out.Errors, IngestIssue{Code: "unknown_run", Message: "run not found"})
			return out, nil
		}
		return nil, ErrNotFound
	}
	if auth.HasScope(p.Scopes, auth.ScopeCIIngest) && !auth.HasAnyScope(p.Scopes, auth.ScopeAgentRW, auth.ScopeAdmin) {
		if run.Source != "ci" {
			return nil, ErrForbidden
		}
	}
	out.ProjectKey = run.ProjectKey

	parsed, perr := s.parseReport(in)
	if perr != nil {
		return s.mapParseErr(out, in.NonFatal, perr)
	}
	out.Warnings = append(out.Warnings, parseWarnings(parsed)...)
	out.Format = strings.ToLower(strings.TrimSpace(in.Format))
	return s.applyIngest(ctx, p, run, parsed, in)
}

// ListUnmappedResults lists unmapped CI entries for a run.
func (s *RunService) ListUnmappedResults(ctx context.Context, p *auth.Principal, runID uuid.UUID, params postgres.ListUnmappedResultsParams) ([]postgres.UnmappedResult, string, error) {
	if err := requireRunRead(p); err != nil {
		return nil, "", err
	}
	run, err := s.Store.GetTestRun(ctx, p.TenantID, runID)
	if err != nil {
		return nil, "", mapStoreErr(err)
	}
	if !p.AllowedProject(run.ProjectID) {
		return nil, "", ErrNotFound
	}
	items, next, err := s.Store.ListUnmappedResults(ctx, p.TenantID, runID, params)
	return items, next, mapStoreErr(err)
}

func (s *RunService) checkPayloadSize(in IngestReportInput) error {
	n := int64(len(in.XML))
	if err := ingest.CheckSize(n, in.MaxBytes); err != nil {
		if errors.Is(err, ingest.ErrTooLarge) {
			return fmt.Errorf("%w: max %d bytes", ErrPayloadTooLarge, effectiveMax(in.MaxBytes))
		}
		return fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	return nil
}

func effectiveMax(maxBytes int64) int64 {
	if maxBytes <= 0 {
		return ingest.DefaultMaxBytes
	}
	return maxBytes
}

func validateIngestOptions(in IngestReportInput) error {
	format := strings.ToLower(strings.TrimSpace(in.Format))
	switch strings.TrimSpace(in.KeyRule) {
	case "", string(ingest.KeyRuleClassnameName), string(ingest.KeyRuleName):
		// Robot ignores the value, but unsupported key_rule values are still 400.
	default:
		return fmt.Errorf("%w: invalid key_rule", ErrInvalid)
	}
	switch format {
	case "junit", "robot":
		return nil
	default:
		return fmt.Errorf("%w: format must be junit or robot", ErrInvalid)
	}
}

func (s *RunService) parseReport(in IngestReportInput) (*ingest.ParseResult, error) {
	if err := validateIngestOptions(in); err != nil {
		return nil, err
	}
	format := strings.ToLower(strings.TrimSpace(in.Format))
	payload := []byte(in.XML)
	if format == "robot" {
		return ingest.ParseRobot(payload)
	}
	rule := ingest.KeyRuleClassnameName
	if strings.TrimSpace(in.KeyRule) == string(ingest.KeyRuleName) {
		rule = ingest.KeyRuleName
	}
	return ingest.ParseJUnit(payload, rule)
}

func (s *RunService) mapParseErr(out *IngestReportOutcome, nonFatal bool, err error) (*IngestReportOutcome, error) {
	// Unsupported format / key_rule are request validation errors (HTTP 400),
	// never softened by non_fatal.
	if errors.Is(err, ErrInvalid) {
		return nil, err
	}
	code := "malformed_xml"
	switch {
	case errors.Is(err, ingest.ErrXXE):
		code = "xxe_rejected"
	case errors.Is(err, ingest.ErrMalformed):
		code = "malformed_xml"
	}
	if nonFatal {
		out.Errors = append(out.Errors, IngestIssue{Code: code, Message: err.Error()})
		return out, nil
	}
	return nil, fmt.Errorf("%w: %v", ErrInvalid, err)
}

func toStoreEntries(parsed *ingest.ParseResult) []postgres.IngestEntry {
	if parsed == nil {
		return nil
	}
	entries := make([]postgres.IngestEntry, 0, len(parsed.Entries))
	for _, e := range parsed.Entries {
		entries = append(entries, postgres.IngestEntry{
			AutomationKey:   e.AutomationKey,
			RawName:         e.RawName,
			Status:          e.Status,
			DurationMs:      e.DurationMs,
			ErrorMessage:    e.ErrorMessage,
			Duplicate:       e.Duplicate,
			OccurrenceCount: e.OccurrenceCount,
		})
	}
	return entries
}

func parseWarnings(parsed *ingest.ParseResult) []IngestIssue {
	if parsed == nil {
		return nil
	}
	out := make([]IngestIssue, 0, len(parsed.Warnings))
	for _, w := range parsed.Warnings {
		out = append(out, IngestIssue{Code: w.Code, Message: w.Message})
	}
	return out
}

func (s *RunService) applyIngest(ctx context.Context, p *auth.Principal, run *postgres.TestRun, parsed *ingest.ParseResult, in IngestReportInput) (*IngestReportOutcome, error) {
	out := &IngestReportOutcome{
		ProjectKey: run.ProjectKey,
		Format:     strings.ToLower(strings.TrimSpace(in.Format)),
		Warnings:   parseWarnings(parsed),
		Errors:     []IngestIssue{},
	}
	id := run.ID
	out.RunID = &id

	storeIn := postgres.IngestReportInput{
		RunID:     run.ID,
		Format:    out.Format,
		Payload:   []byte(in.XML),
		Entries:   toStoreEntries(parsed),
		Reporter:  reporterFromPrincipal(p),
		Actor:     p.Name,
		ActorType: string(p.ActorType),
		Finish:    in.Finish,
	}

	res, err := s.Store.IngestReport(ctx, p.TenantID, storeIn)
	if err != nil {
		return nil, mapRunStoreErr(err)
	}
	out.MatchedCount = res.MatchedCount
	out.UnmappedCount = res.UnmappedCount
	out.UnchangedCount = res.UnchangedCount
	out.Finished = res.Finished
	return out, nil
}
