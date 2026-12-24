package server

import (
	"context"

	publicapi "github.com/barzoj-co/verdict/gen/go/publicapi"
	"github.com/barzoj-co/verdict/internal/apiencode"
	"github.com/barzoj-co/verdict/internal/auth"
	"github.com/barzoj-co/verdict/internal/service"
)

// CreateTestCase creates a test case.
func (a *PublicAPI) CreateTestCase(ctx context.Context, request publicapi.CreateTestCaseRequestObject) (publicapi.CreateTestCaseResponseObject, error) {
	p, ok := auth.PrincipalFromContext(ctx)
	if !ok || p.Operator {
		return publicapi.CreateTestCase401JSONResponse(problem("Unauthorized", 401)), nil
	}
	if a.Catalog == nil || request.Body == nil {
		return publicapi.CreateTestCase400JSONResponse(problemWithDetail("Bad Request", 400, "request body is required")), nil
	}
	in := service.CreateTestCaseInput{
		Title:          request.Body.Title,
		SuiteRef:       request.Body.SuiteRef,
		Description:    request.Body.Description,
		Preconditions:  request.Body.Preconditions,
		ExpectedResult: request.Body.ExpectedResult,
		AutomationKey:  request.Body.AutomationKey,
	}
	if request.Body.Priority != nil {
		s := string(*request.Body.Priority)
		in.Priority = &s
	}
	if request.Body.Status != nil {
		s := string(*request.Body.Status)
		in.Status = &s
	}
	if request.Body.Steps != nil {
		steps := make([]service.TestStep, 0, len(*request.Body.Steps))
		for _, st := range *request.Body.Steps {
			steps = append(steps, service.TestStep{Action: st.Action, Expected: st.Expected})
		}
		in.Steps = steps
	}
	if request.Body.Tags != nil {
		in.Tags = append([]string(nil), (*request.Body.Tags)...)
	}
	out, err := a.Catalog.CreateTestCase(ctx, p, request.ProjectKey, in)

	if err != nil {
		if m, ok := MapError(err); ok {
			switch m.Status {
			case 401:
				return publicapi.CreateTestCase401JSONResponse(m.Public()), nil
			case 403:
				return publicapi.CreateTestCase403JSONResponse(m.Public()), nil
			case 400:
				return publicapi.CreateTestCase400JSONResponse(m.Public()), nil
			case 404:
				return publicapi.CreateTestCase404JSONResponse(m.Public()), nil
			case 409:
				return publicapi.CreateTestCase409JSONResponse(m.Public()), nil
			}
		}
		return nil, err
	}
	return publicapi.CreateTestCase201JSONResponse(apiencode.MapTestCase(*out)), nil
}

// ListTestCases lists cases in a project.
func (a *PublicAPI) ListTestCases(ctx context.Context, request publicapi.ListTestCasesRequestObject) (publicapi.ListTestCasesResponseObject, error) {
	p, ok := auth.PrincipalFromContext(ctx)
	if !ok || p.Operator {
		return publicapi.ListTestCases401JSONResponse(problem("Unauthorized", 401)), nil
	}
	if a.Catalog == nil {
		return publicapi.ListTestCases403JSONResponse(problem("Forbidden", 403)), nil
	}
	params := service.ListTestCasesParams{
		IncludeDescendants: request.Params.IncludeDescendants != nil && *request.Params.IncludeDescendants,
		IncludeDeleted:     request.Params.IncludeDeleted != nil && *request.Params.IncludeDeleted,
	}
	if request.Params.Status != nil {
		params.Status = string(*request.Params.Status)
	}
	if request.Params.Tags != nil {
		params.Tags = append([]string(nil), (*request.Params.Tags)...)
	}
	if request.Params.AutomationKey != nil {
		params.AutomationKey = *request.Params.AutomationKey
	}
	if request.Params.Limit != nil {
		params.Limit = int(*request.Params.Limit)
	}
	if request.Params.Cursor != nil {
		params.Cursor = *request.Params.Cursor
	}
	items, next, err := a.Catalog.ListTestCases(ctx, p, request.ProjectKey, params, request.Params.SuiteRef)

	if err != nil {
		if m, ok := MapError(err); ok {
			switch m.Status {
			case 401:
				return publicapi.ListTestCases401JSONResponse(m.Public()), nil
			case 403:
				return publicapi.ListTestCases403JSONResponse(m.Public()), nil
			case 400:
				return publicapi.ListTestCases400JSONResponse(m.Public()), nil
			case 404:
				return publicapi.ListTestCases404JSONResponse(m.Public()), nil
			}
		}
		return nil, err
	}
	out := make([]publicapi.VerdictCommonTestCase, 0, len(items))
	for _, it := range items {
		out = append(out, apiencode.MapTestCase(it))
	}
	resp := publicapi.ListTestCases200JSONResponse{Items: out}
	if next != "" {
		resp.NextCursor = &next
	}
	return resp, nil
}

// GetTestCase returns a case by UUID or code.
func (a *PublicAPI) GetTestCase(ctx context.Context, request publicapi.GetTestCaseRequestObject) (publicapi.GetTestCaseResponseObject, error) {
	p, ok := auth.PrincipalFromContext(ctx)
	if !ok || p.Operator {
		return publicapi.GetTestCase401JSONResponse(problem("Unauthorized", 401)), nil
	}
	if a.Catalog == nil {
		return publicapi.GetTestCase403JSONResponse(problem("Forbidden", 403)), nil
	}
	includeDeleted := request.Params.IncludeDeleted != nil && *request.Params.IncludeDeleted
	out, err := a.Catalog.GetTestCase(ctx, p, request.CaseRef, includeDeleted)

	if err != nil {
		if m, ok := MapError(err); ok {
			switch m.Status {
			case 401:
				return publicapi.GetTestCase401JSONResponse(m.Public()), nil
			case 403:
				return publicapi.GetTestCase403JSONResponse(m.Public()), nil
			case 404:
				return publicapi.GetTestCase404JSONResponse(m.Public()), nil
			}
		}
		return nil, err
	}
	return publicapi.GetTestCase200JSONResponse{
		Body:    apiencode.MapTestCase(*out),
		Headers: publicapi.GetTestCase200ResponseHeaders{Etag: service.ETagForVersion(out.Version)},
	}, nil
}

// ListTestCaseRevisions lists append-only revisions.
func (a *PublicAPI) ListTestCaseRevisions(ctx context.Context, request publicapi.ListTestCaseRevisionsRequestObject) (publicapi.ListTestCaseRevisionsResponseObject, error) {
	p, ok := auth.PrincipalFromContext(ctx)
	if !ok || p.Operator {
		return publicapi.ListTestCaseRevisions401JSONResponse(problem("Unauthorized", 401)), nil
	}
	if a.Catalog == nil {
		return publicapi.ListTestCaseRevisions403JSONResponse(problem("Forbidden", 403)), nil
	}
	items, err := a.Catalog.ListTestCaseRevisions(ctx, p, request.CaseRef)

	if err != nil {
		if m, ok := MapError(err); ok {
			switch m.Status {
			case 401:
				return publicapi.ListTestCaseRevisions401JSONResponse(m.Public()), nil
			case 403:
				return publicapi.ListTestCaseRevisions403JSONResponse(m.Public()), nil
			case 404:
				return publicapi.ListTestCaseRevisions404JSONResponse(m.Public()), nil
			}
		}
		return nil, err
	}
	out := make([]publicapi.VerdictCommonTestCaseRevision, 0, len(items))
	for _, it := range items {
		out = append(out, apiencode.MapRevision(it))
	}
	return publicapi.ListTestCaseRevisions200JSONResponse{Items: out}, nil
}

// UpdateTestCase patches a case with optimistic concurrency.
func (a *PublicAPI) UpdateTestCase(ctx context.Context, request publicapi.UpdateTestCaseRequestObject) (publicapi.UpdateTestCaseResponseObject, error) {
	p, ok := auth.PrincipalFromContext(ctx)
	if !ok || p.Operator {
		return publicapi.UpdateTestCase401JSONResponse(problem("Unauthorized", 401)), nil
	}
	if a.Catalog == nil || request.Body == nil {
		return publicapi.UpdateTestCase400JSONResponse(problemWithDetail("Bad Request", 400, "request body is required")), nil
	}
	in := service.UpdateTestCaseInput{
		IfMatch:        request.Params.IfMatch,
		Title:          request.Body.Title,
		SuiteRef:       request.Body.SuiteRef,
		Description:    request.Body.Description,
		Preconditions:  request.Body.Preconditions,
		ExpectedResult: request.Body.ExpectedResult,
		AutomationKey:  request.Body.AutomationKey,
	}
	if request.Body.Version != nil {
		v := int(*request.Body.Version)
		in.Version = &v
	}
	if request.Body.Priority != nil {
		s := string(*request.Body.Priority)
		in.Priority = &s
	}
	if request.Body.Status != nil {
		s := string(*request.Body.Status)
		in.Status = &s
	}
	if request.Body.Steps != nil {
		steps := make([]service.TestStep, 0, len(*request.Body.Steps))
		for _, st := range *request.Body.Steps {
			steps = append(steps, service.TestStep{Action: st.Action, Expected: st.Expected})
		}
		in.Steps = &steps
	}
	if request.Body.Tags != nil {
		tags := append([]string(nil), (*request.Body.Tags)...)
		in.Tags = &tags
	}
	out, err := a.Catalog.UpdateTestCase(ctx, p, request.CaseRef, in)

	if err != nil {
		if m, ok := MapError(err); ok {
			switch m.Status {
			case 401:
				return publicapi.UpdateTestCase401JSONResponse(m.Public()), nil
			case 403:
				return publicapi.UpdateTestCase403JSONResponse(m.Public()), nil
			case 400:
				return publicapi.UpdateTestCase400JSONResponse(m.Public()), nil
			case 404:
				return publicapi.UpdateTestCase404JSONResponse(m.Public()), nil
			case 409:
				return publicapi.UpdateTestCase409JSONResponse(m.Public()), nil
			case 412:
				return publicapi.UpdateTestCase412JSONResponse(m.Public()), nil
			}
		}
		return nil, err
	}
	return publicapi.UpdateTestCase200JSONResponse{
		Body:    apiencode.MapTestCase(*out),
		Headers: publicapi.UpdateTestCase200ResponseHeaders{Etag: service.ETagForVersion(out.Version)},
	}, nil
}

// DeleteTestCase soft-deletes a case.
func (a *PublicAPI) DeleteTestCase(ctx context.Context, request publicapi.DeleteTestCaseRequestObject) (publicapi.DeleteTestCaseResponseObject, error) {
	p, ok := auth.PrincipalFromContext(ctx)
	if !ok || p.Operator {
		return publicapi.DeleteTestCase401JSONResponse(problem("Unauthorized", 401)), nil
	}
	if a.Catalog == nil {
		return publicapi.DeleteTestCase403JSONResponse(problem("Forbidden", 403)), nil
	}
	err := a.Catalog.DeleteTestCase(ctx, p, request.CaseRef)

	if err != nil {
		if m, ok := MapError(err); ok {
			switch m.Status {
			case 401:
				return publicapi.DeleteTestCase401JSONResponse(m.Public()), nil
			case 403:
				return publicapi.DeleteTestCase403JSONResponse(m.Public()), nil
			case 404:
				return publicapi.DeleteTestCase404JSONResponse(m.Public()), nil
			}
		}
		return nil, err
	}
	return publicapi.DeleteTestCase204Response{}, nil
}
