package server

import (
	"context"

	publicapi "github.com/barzoj-co/verdict/gen/go/publicapi"
	"github.com/barzoj-co/verdict/internal/apiencode"
	"github.com/barzoj-co/verdict/internal/auth"
	"github.com/barzoj-co/verdict/internal/service"
)

// CreateTestRun creates a run with a frozen expected-case snapshot.
func (a *PublicAPI) CreateTestRun(ctx context.Context, request publicapi.CreateTestRunRequestObject) (publicapi.CreateTestRunResponseObject, error) {
	p, ok := auth.PrincipalFromContext(ctx)
	if !ok || p.Operator {
		return publicapi.CreateTestRun401JSONResponse(problem("Unauthorized", 401)), nil
	}
	if a.Runs == nil || request.Body == nil {
		return publicapi.CreateTestRun400JSONResponse(problemWithDetail("Bad Request", 400, "request body is required")), nil
	}
	in := service.CreateTestRunInput{
		Name:        request.Body.Name,
		Source:      string(request.Body.Source),
		SuiteRef:    request.Body.SuiteRef,
		Branch:      request.Body.Branch,
		CommitSHA:   request.Body.CommitSha,
		Release:     request.Body.Release,
		PipelineURL: request.Body.PipelineUrl,
	}
	if request.Body.CaseIds != nil {
		in.CaseIDsSet = true
		in.CaseIDs = append(in.CaseIDs, (*request.Body.CaseIds)...)
	}
	if request.Body.Filter != nil {
		in.FilterSet = true
		if request.Body.Filter.Status != nil {
			st := string(*request.Body.Filter.Status)
			in.FilterStatus = &st
		}
		if request.Body.Filter.Tags != nil {
			in.FilterTags = *request.Body.Filter.Tags
		}
	}
	out, err := a.Runs.CreateTestRun(ctx, p, request.ProjectKey, in)

	if err != nil {
		if m, ok := MapError(err); ok {
			switch m.Status {
			case 401:
				return publicapi.CreateTestRun401JSONResponse(m.Public()), nil
			case 403:
				return publicapi.CreateTestRun403JSONResponse(m.Public()), nil
			case 400:
				return publicapi.CreateTestRun400JSONResponse(m.Public()), nil
			case 404:
				return publicapi.CreateTestRun404JSONResponse(m.Public()), nil
			}
		}
		return nil, err
	}
	return publicapi.CreateTestRun201JSONResponse(apiencode.MapTestRun(*out)), nil
}

// ListTestRuns lists runs for a project.
func (a *PublicAPI) ListTestRuns(ctx context.Context, request publicapi.ListTestRunsRequestObject) (publicapi.ListTestRunsResponseObject, error) {
	p, ok := auth.PrincipalFromContext(ctx)
	if !ok || p.Operator {
		return publicapi.ListTestRuns401JSONResponse(problem("Unauthorized", 401)), nil
	}
	if a.Runs == nil {
		return publicapi.ListTestRuns403JSONResponse(problem("Forbidden", 403)), nil
	}
	params := service.ListTestRunsParams{}
	if request.Params.Limit != nil {
		params.Limit = int(*request.Params.Limit)
	}
	if request.Params.Cursor != nil {
		params.Cursor = *request.Params.Cursor
	}
	if request.Params.Branch != nil {
		params.Branch = *request.Params.Branch
	}
	if request.Params.Source != nil {
		params.Source = string(*request.Params.Source)
	}
	if request.Params.Status != nil {
		params.Status = string(*request.Params.Status)
	}
	items, next, err := a.Runs.ListTestRuns(ctx, p, request.ProjectKey, params)

	if err != nil {
		if m, ok := MapError(err); ok {
			switch m.Status {
			case 401:
				return publicapi.ListTestRuns401JSONResponse(m.Public()), nil
			case 403:
				return publicapi.ListTestRuns403JSONResponse(m.Public()), nil
			case 400:
				return publicapi.ListTestRuns400JSONResponse(m.Public()), nil
			case 404:
				return publicapi.ListTestRuns404JSONResponse(m.Public()), nil
			}
		}
		return nil, err
	}
	out := make([]publicapi.VerdictCommonTestRun, 0, len(items))
	for _, it := range items {
		out = append(out, apiencode.MapTestRun(it))
	}
	resp := publicapi.ListTestRuns200JSONResponse{Items: out}
	if next != "" {
		resp.NextCursor = &next
	}
	return resp, nil
}

// GetTestRun returns a run with summary counts.
func (a *PublicAPI) GetTestRun(ctx context.Context, request publicapi.GetTestRunRequestObject) (publicapi.GetTestRunResponseObject, error) {
	p, ok := auth.PrincipalFromContext(ctx)
	if !ok || p.Operator {
		return publicapi.GetTestRun401JSONResponse(problem("Unauthorized", 401)), nil
	}
	if a.Runs == nil {
		return publicapi.GetTestRun403JSONResponse(problem("Forbidden", 403)), nil
	}
	out, err := a.Runs.GetTestRun(ctx, p, request.RunId)

	if err != nil {
		if m, ok := MapError(err); ok {
			switch m.Status {
			case 401:
				return publicapi.GetTestRun401JSONResponse(m.Public()), nil
			case 403:
				return publicapi.GetTestRun403JSONResponse(m.Public()), nil
			case 404:
				return publicapi.GetTestRun404JSONResponse(m.Public()), nil
			}
		}
		return nil, err
	}
	return publicapi.GetTestRun200JSONResponse(apiencode.MapTestRun(*out)), nil
}

// UpdateTestRun marks a run finished.
func (a *PublicAPI) UpdateTestRun(ctx context.Context, request publicapi.UpdateTestRunRequestObject) (publicapi.UpdateTestRunResponseObject, error) {
	p, ok := auth.PrincipalFromContext(ctx)
	if !ok || p.Operator {
		return publicapi.UpdateTestRun401JSONResponse(problem("Unauthorized", 401)), nil
	}
	if a.Runs == nil || request.Body == nil {
		return publicapi.UpdateTestRun400JSONResponse(problemWithDetail("Bad Request", 400, "request body is required")), nil
	}
	if request.Body.Status != publicapi.Finished {
		return publicapi.UpdateTestRun400JSONResponse(problemWithDetail("Bad Request", 400, "status must be finished")), nil
	}
	out, err := a.Runs.FinishTestRun(ctx, p, request.RunId)

	if err != nil {
		if m, ok := MapError(err); ok {
			switch m.Status {
			case 401:
				return publicapi.UpdateTestRun401JSONResponse(m.Public()), nil
			case 403:
				return publicapi.UpdateTestRun403JSONResponse(m.Public()), nil
			case 400:
				return publicapi.UpdateTestRun400JSONResponse(m.Public()), nil
			case 404:
				return publicapi.UpdateTestRun404JSONResponse(m.Public()), nil
			}
		}
		return nil, err
	}
	return publicapi.UpdateTestRun200JSONResponse(apiencode.MapTestRun(*out)), nil
}

// SubmitTestResult submits a single result.
func (a *PublicAPI) SubmitTestResult(ctx context.Context, request publicapi.SubmitTestResultRequestObject) (publicapi.SubmitTestResultResponseObject, error) {
	p, ok := auth.PrincipalFromContext(ctx)
	if !ok || p.Operator {
		return publicapi.SubmitTestResult401JSONResponse(problem("Unauthorized", 401)), nil
	}
	if a.Runs == nil || request.Body == nil {
		return publicapi.SubmitTestResult400JSONResponse(problemWithDetail("Bad Request", 400, "request body is required")), nil
	}
	item := mapSubmitBody(*request.Body)
	out, err := a.Runs.SubmitResults(ctx, p, request.RunId, []service.SubmitResultInput{item})

	if err != nil {
		if m, ok := MapError(err); ok {
			switch m.Status {
			case 401:
				return publicapi.SubmitTestResult401JSONResponse(m.Public()), nil
			case 403:
				return publicapi.SubmitTestResult403JSONResponse(m.Public()), nil
			case 400:
				return publicapi.SubmitTestResult400JSONResponse(m.Public()), nil
			case 404:
				return publicapi.SubmitTestResult404JSONResponse(m.Public()), nil
			}
		}
		return nil, err
	}
	if len(out) == 0 {
		return publicapi.SubmitTestResult400JSONResponse(problemWithDetail("Bad Request", 400, "no result returned")), nil
	}
	return publicapi.SubmitTestResult201JSONResponse(apiencode.MapTestResult(out[0])), nil
}

// SubmitTestResultsBatch submits results atomically.
func (a *PublicAPI) SubmitTestResultsBatch(ctx context.Context, request publicapi.SubmitTestResultsBatchRequestObject) (publicapi.SubmitTestResultsBatchResponseObject, error) {
	p, ok := auth.PrincipalFromContext(ctx)
	if !ok || p.Operator {
		return publicapi.SubmitTestResultsBatch401JSONResponse(problem("Unauthorized", 401)), nil
	}
	if a.Runs == nil || request.Body == nil || len(request.Body.Items) == 0 {
		return publicapi.SubmitTestResultsBatch400JSONResponse(problemWithDetail("Bad Request", 400, "items required")), nil
	}
	items := make([]service.SubmitResultInput, 0, len(request.Body.Items))
	for _, it := range request.Body.Items {
		items = append(items, mapSubmitBody(it))
	}
	out, err := a.Runs.SubmitResults(ctx, p, request.RunId, items)

	if err != nil {
		if m, ok := MapError(err); ok {
			switch m.Status {
			case 401:
				return publicapi.SubmitTestResultsBatch401JSONResponse(m.Public()), nil
			case 403:
				return publicapi.SubmitTestResultsBatch403JSONResponse(m.Public()), nil
			case 400:
				return publicapi.SubmitTestResultsBatch400JSONResponse(m.Public()), nil
			case 404:
				return publicapi.SubmitTestResultsBatch404JSONResponse(m.Public()), nil
			}
		}
		return nil, err
	}
	mapped := make([]publicapi.VerdictCommonTestResult, 0, len(out))
	for _, r := range out {
		mapped = append(mapped, apiencode.MapTestResult(r))
	}
	return publicapi.SubmitTestResultsBatch201JSONResponse{Items: mapped}, nil
}

// ListTestResults lists results for a run.
func (a *PublicAPI) ListTestResults(ctx context.Context, request publicapi.ListTestResultsRequestObject) (publicapi.ListTestResultsResponseObject, error) {
	p, ok := auth.PrincipalFromContext(ctx)
	if !ok || p.Operator {
		return publicapi.ListTestResults401JSONResponse(problem("Unauthorized", 401)), nil
	}
	if a.Runs == nil {
		return publicapi.ListTestResults403JSONResponse(problem("Forbidden", 403)), nil
	}
	params := service.ListTestResultsParams{}
	if request.Params.Limit != nil {
		params.Limit = int(*request.Params.Limit)
	}
	if request.Params.Cursor != nil {
		params.Cursor = *request.Params.Cursor
	}
	if request.Params.IncludeSuperseded != nil {
		params.IncludeSuperseded = *request.Params.IncludeSuperseded
	}
	items, next, err := a.Runs.ListTestResults(ctx, p, request.RunId, params)

	if err != nil {
		if m, ok := MapError(err); ok {
			switch m.Status {
			case 401:
				return publicapi.ListTestResults401JSONResponse(m.Public()), nil
			case 403:
				return publicapi.ListTestResults403JSONResponse(m.Public()), nil
			case 400:
				return publicapi.ListTestResults400JSONResponse(m.Public()), nil
			case 404:
				return publicapi.ListTestResults404JSONResponse(m.Public()), nil
			}
		}
		return nil, err
	}
	out := make([]publicapi.VerdictCommonTestResult, 0, len(items))
	for _, it := range items {
		out = append(out, apiencode.MapTestResult(it))
	}
	resp := publicapi.ListTestResults200JSONResponse{Items: out}
	if next != "" {
		resp.NextCursor = &next
	}
	return resp, nil
}

func mapSubmitBody(body publicapi.SubmitTestResultRequest) service.SubmitResultInput {
	in := service.SubmitResultInput{
		CaseID:       body.CaseId,
		CaseCode:     body.CaseCode,
		Status:       string(body.Status),
		DurationMs:   body.DurationMs,
		Notes:        body.Notes,
		ErrorMessage: body.ErrorMessage,
		ArtifactURL:  body.ArtifactUrl,
	}
	if body.StepResults != nil {
		steps := make([]map[string]any, 0, len(*body.StepResults))
		for _, st := range *body.StepResults {
			m := map[string]any{
				"index":  st.Index,
				"status": string(st.Status),
			}
			if st.Notes != nil {
				m["notes"] = *st.Notes
			}
			steps = append(steps, m)
		}
		in.StepResults = steps
	}
	return in
}
