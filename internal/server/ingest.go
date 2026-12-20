package server

import (
	"context"
	"errors"

	publicapi "github.com/barzoj-co/verdict/gen/go/publicapi"
	"github.com/barzoj-co/verdict/internal/auth"
	"github.com/barzoj-co/verdict/internal/ingest"
	"github.com/barzoj-co/verdict/internal/service"
	"github.com/barzoj-co/verdict/internal/store/postgres"
)

func (a *PublicAPI) ingestMaxBytes() int64 {
	if a.IngestMaxBytes > 0 {
		return a.IngestMaxBytes
	}
	return ingest.DefaultMaxBytes
}

func ingestInputFromBody(body *publicapi.IngestReportRequest, nonFatal bool, maxBytes int64) service.IngestReportInput {
	in := service.IngestReportInput{
		NonFatal: nonFatal,
		MaxBytes: maxBytes,
	}
	if body == nil {
		return in
	}
	in.Format = string(body.Format)
	in.XML = body.Xml
	in.Name = body.Name
	in.Branch = body.Branch
	in.CommitSHA = body.CommitSha
	in.Release = body.Release
	in.PipelineURL = body.PipelineUrl
	if body.Finish != nil {
		in.Finish = *body.Finish
	}
	if body.KeyRule != nil {
		in.KeyRule = string(*body.KeyRule)
	}
	return in
}

func mapIngestOutcome(out *service.IngestReportOutcome) publicapi.VerdictCommonIngestReportResponse {
	resp := publicapi.VerdictCommonIngestReportResponse{
		MatchedCount:   out.MatchedCount,
		UnmappedCount:  out.UnmappedCount,
		UnchangedCount: out.UnchangedCount,
		Finished:       out.Finished,
		Warnings:       mapIngestIssues(out.Warnings),
		Errors:         mapIngestIssues(out.Errors),
	}
	if out.RunID != nil {
		id := *out.RunID
		resp.RunId = &id
	}
	if out.ProjectKey != "" {
		k := out.ProjectKey
		resp.ProjectKey = &k
	}
	if out.Format != "" {
		f := publicapi.VerdictCommonIngestFormat(out.Format)
		resp.Format = &f
	}
	return resp
}

func mapIngestIssues(items []service.IngestIssue) []publicapi.VerdictCommonIngestIssue {
	out := make([]publicapi.VerdictCommonIngestIssue, 0, len(items))
	for _, it := range items {
		out = append(out, publicapi.VerdictCommonIngestIssue{Code: it.Code, Message: it.Message})
	}
	return out
}

func mapUnmappedResult(r postgres.UnmappedResult) publicapi.VerdictCommonUnmappedResult {
	occ := r.OccurrenceCount
	if occ < 1 {
		occ = 1
	}
	out := publicapi.VerdictCommonUnmappedResult{
		Id:              r.ID,
		RunId:           r.RunID,
		AutomationKey:   r.AutomationKey,
		RawName:         r.RawName,
		Status:          publicapi.VerdictCommonTestResultStatus(r.Status),
		DurationMs:      r.DurationMs,
		ErrorMessage:    r.ErrorMessage,
		Duplicate:       r.Duplicate,
		OccurrenceCount: occ,
		IsCurrent:       r.IsCurrent,
		CreatedAt:       r.CreatedAt,
	}
	if r.SupersededBy != nil {
		id := *r.SupersededBy
		out.SupersededBy = &id
	}
	return out
}

// IngestProjectReport creates a CI run and ingests a JUnit/Robot report.
func (a *PublicAPI) IngestProjectReport(ctx context.Context, request publicapi.IngestProjectReportRequestObject) (publicapi.IngestProjectReportResponseObject, error) {
	p, ok := auth.PrincipalFromContext(ctx)
	if !ok || p.Operator {
		return publicapi.IngestProjectReport401JSONResponse(problem("Unauthorized", 401)), nil
	}
	if a.Runs == nil || request.Body == nil {
		return publicapi.IngestProjectReport400JSONResponse(problemWithDetail("Bad Request", 400, "request body is required")), nil
	}
	nonFatal := true
	if request.Params.NonFatal != nil {
		nonFatal = *request.Params.NonFatal
	}
	in := ingestInputFromBody(request.Body, nonFatal, a.ingestMaxBytes())
	out, err := a.Runs.IngestProjectReport(ctx, p, request.ProjectKey, in)
	return mapProjectIngestResponse(out, err)
}

// IngestRunReport appends a report to an existing run.
func (a *PublicAPI) IngestRunReport(ctx context.Context, request publicapi.IngestRunReportRequestObject) (publicapi.IngestRunReportResponseObject, error) {
	p, ok := auth.PrincipalFromContext(ctx)
	if !ok || p.Operator {
		return publicapi.IngestRunReport401JSONResponse(problem("Unauthorized", 401)), nil
	}
	if a.Runs == nil || request.Body == nil {
		return publicapi.IngestRunReport400JSONResponse(problemWithDetail("Bad Request", 400, "request body is required")), nil
	}
	nonFatal := false
	if request.Params.NonFatal != nil {
		nonFatal = *request.Params.NonFatal
	}
	in := ingestInputFromBody(request.Body, nonFatal, a.ingestMaxBytes())
	out, err := a.Runs.IngestRunReport(ctx, p, request.RunId, in)
	return mapRunIngestResponse(out, err)
}

// ListUnmappedResults lists unmapped CI results for a run.
func (a *PublicAPI) ListUnmappedResults(ctx context.Context, request publicapi.ListUnmappedResultsRequestObject) (publicapi.ListUnmappedResultsResponseObject, error) {
	p, ok := auth.PrincipalFromContext(ctx)
	if !ok || p.Operator {
		return publicapi.ListUnmappedResults401JSONResponse(problem("Unauthorized", 401)), nil
	}
	if a.Runs == nil {
		return publicapi.ListUnmappedResults403JSONResponse(problem("Forbidden", 403)), nil
	}
	params := postgres.ListUnmappedResultsParams{}
	if request.Params.Limit != nil {
		params.Limit = int(*request.Params.Limit)
	}
	if request.Params.Cursor != nil {
		params.Cursor = *request.Params.Cursor
	}
	if request.Params.IncludeSuperseded != nil {
		params.IncludeSuperseded = *request.Params.IncludeSuperseded
	}
	items, next, err := a.Runs.ListUnmappedResults(ctx, p, request.RunId, params)
	if errors.Is(err, service.ErrUnauthorized) {
		return publicapi.ListUnmappedResults401JSONResponse(problem("Unauthorized", 401)), nil
	}
	if errors.Is(err, service.ErrForbidden) {
		return publicapi.ListUnmappedResults403JSONResponse(problem("Forbidden", 403)), nil
	}
	if errors.Is(err, service.ErrInvalid) {
		return publicapi.ListUnmappedResults400JSONResponse(problemDetail("Bad Request", 400, err)), nil
	}
	if errors.Is(err, service.ErrNotFound) {
		return publicapi.ListUnmappedResults404JSONResponse(problem("Not Found", 404)), nil
	}
	if err != nil {
		return nil, err
	}
	out := make([]publicapi.VerdictCommonUnmappedResult, 0, len(items))
	for _, it := range items {
		out = append(out, mapUnmappedResult(it))
	}
	resp := publicapi.ListUnmappedResults200JSONResponse{Items: out}
	if next != "" {
		resp.NextCursor = &next
	}
	return resp, nil
}

func mapProjectIngestResponse(out *service.IngestReportOutcome, err error) (publicapi.IngestProjectReportResponseObject, error) {
	if errors.Is(err, service.ErrUnauthorized) {
		return publicapi.IngestProjectReport401JSONResponse(problem("Unauthorized", 401)), nil
	}
	if errors.Is(err, service.ErrForbidden) {
		return publicapi.IngestProjectReport403JSONResponse(problem("Forbidden", 403)), nil
	}
	if errors.Is(err, service.ErrPayloadTooLarge) {
		return publicapi.IngestProjectReport413JSONResponse(problemDetail("Payload Too Large", 413, err)), nil
	}
	if errors.Is(err, service.ErrInvalid) {
		return publicapi.IngestProjectReport400JSONResponse(problemDetail("Bad Request", 400, err)), nil
	}
	if errors.Is(err, service.ErrNotFound) {
		return publicapi.IngestProjectReport404JSONResponse(problem("Not Found", 404)), nil
	}
	if err != nil {
		return nil, err
	}
	return publicapi.IngestProjectReport200JSONResponse(mapIngestOutcome(out)), nil
}

func mapRunIngestResponse(out *service.IngestReportOutcome, err error) (publicapi.IngestRunReportResponseObject, error) {
	if errors.Is(err, service.ErrUnauthorized) {
		return publicapi.IngestRunReport401JSONResponse(problem("Unauthorized", 401)), nil
	}
	if errors.Is(err, service.ErrForbidden) {
		return publicapi.IngestRunReport403JSONResponse(problem("Forbidden", 403)), nil
	}
	if errors.Is(err, service.ErrPayloadTooLarge) {
		return publicapi.IngestRunReport413JSONResponse(problemDetail("Payload Too Large", 413, err)), nil
	}
	if errors.Is(err, service.ErrInvalid) {
		return publicapi.IngestRunReport400JSONResponse(problemDetail("Bad Request", 400, err)), nil
	}
	if errors.Is(err, service.ErrNotFound) {
		return publicapi.IngestRunReport404JSONResponse(problem("Not Found", 404)), nil
	}
	if err != nil {
		return nil, err
	}
	return publicapi.IngestRunReport200JSONResponse(mapIngestOutcome(out)), nil
}
