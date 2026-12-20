package server

import (
	"context"
	"errors"

	publicapi "github.com/barzoj-co/verdict/gen/go/publicapi"
	"github.com/barzoj-co/verdict/internal/apiencode"
	"github.com/barzoj-co/verdict/internal/auth"
	"github.com/barzoj-co/verdict/internal/service"
	"github.com/barzoj-co/verdict/internal/store/postgres"
)

// ListTestCaseHistory returns per-case results across runs (REQ-VIS-002).
func (a *PublicAPI) ListTestCaseHistory(ctx context.Context, request publicapi.ListTestCaseHistoryRequestObject) (publicapi.ListTestCaseHistoryResponseObject, error) {
	p, ok := auth.PrincipalFromContext(ctx)
	if !ok || p.Operator {
		return publicapi.ListTestCaseHistory401JSONResponse(problem("Unauthorized", 401)), nil
	}
	if a.Runs == nil {
		return publicapi.ListTestCaseHistory403JSONResponse(problem("Forbidden", 403)), nil
	}
	params := postgres.ListCaseHistoryParams{}
	if request.Params.Branch != nil {
		params.Branch = *request.Params.Branch
	}
	if request.Params.Limit != nil {
		params.Limit = int(*request.Params.Limit)
	}
	items, err := a.Runs.ListCaseHistory(ctx, p, request.CaseRef, params)
	if errors.Is(err, service.ErrUnauthorized) {
		return publicapi.ListTestCaseHistory401JSONResponse(problem("Unauthorized", 401)), nil
	}
	if errors.Is(err, service.ErrForbidden) {
		return publicapi.ListTestCaseHistory403JSONResponse(problem("Forbidden", 403)), nil
	}
	if errors.Is(err, service.ErrNotFound) {
		return publicapi.ListTestCaseHistory404JSONResponse(problem("Not Found", 404)), nil
	}
	if err != nil {
		return nil, err
	}
	out := make([]publicapi.VerdictCommonCaseHistoryEntry, 0, len(items))
	for _, e := range items {
		out = append(out, apiencode.MapCaseHistoryEntry(e))
	}
	return publicapi.ListTestCaseHistory200JSONResponse{Items: out}, nil
}

// ListFailingTests lists cases whose latest result is failed or error (REQ-VIS-003).
func (a *PublicAPI) ListFailingTests(ctx context.Context, request publicapi.ListFailingTestsRequestObject) (publicapi.ListFailingTestsResponseObject, error) {
	p, ok := auth.PrincipalFromContext(ctx)
	if !ok || p.Operator {
		return publicapi.ListFailingTests401JSONResponse(problem("Unauthorized", 401)), nil
	}
	if a.Runs == nil {
		return publicapi.ListFailingTests403JSONResponse(problem("Forbidden", 403)), nil
	}
	params := postgres.ListFailingTestsParams{}
	if request.Params.Branch != nil {
		params.Branch = *request.Params.Branch
	}
	if request.Params.Limit != nil {
		params.Limit = int(*request.Params.Limit)
	}
	items, err := a.Runs.ListFailingTests(ctx, p, request.ProjectKey, params)
	if errors.Is(err, service.ErrUnauthorized) {
		return publicapi.ListFailingTests401JSONResponse(problem("Unauthorized", 401)), nil
	}
	if errors.Is(err, service.ErrForbidden) {
		return publicapi.ListFailingTests403JSONResponse(problem("Forbidden", 403)), nil
	}
	if errors.Is(err, service.ErrNotFound) {
		return publicapi.ListFailingTests404JSONResponse(problem("Not Found", 404)), nil
	}
	if err != nil {
		return nil, err
	}
	out := make([]publicapi.VerdictCommonFailingTestCase, 0, len(items))
	for _, e := range items {
		out = append(out, apiencode.MapFailingTestCase(e))
	}
	return publicapi.ListFailingTests200JSONResponse{Items: out}, nil
}

// ListFlakyTests lists cases with both passed and failed/error in a window (REQ-VIS-004).
func (a *PublicAPI) ListFlakyTests(ctx context.Context, request publicapi.ListFlakyTestsRequestObject) (publicapi.ListFlakyTestsResponseObject, error) {
	p, ok := auth.PrincipalFromContext(ctx)
	if !ok || p.Operator {
		return publicapi.ListFlakyTests401JSONResponse(problem("Unauthorized", 401)), nil
	}
	if a.Runs == nil {
		return publicapi.ListFlakyTests403JSONResponse(problem("Forbidden", 403)), nil
	}
	params := postgres.ListFlakyTestsParams{}
	if request.Params.Branch != nil {
		params.Branch = *request.Params.Branch
	}
	if request.Params.Window != nil {
		params.Window = int(*request.Params.Window)
	}
	if request.Params.Limit != nil {
		params.Limit = int(*request.Params.Limit)
	}
	items, err := a.Runs.ListFlakyTests(ctx, p, request.ProjectKey, params)
	if errors.Is(err, service.ErrUnauthorized) {
		return publicapi.ListFlakyTests401JSONResponse(problem("Unauthorized", 401)), nil
	}
	if errors.Is(err, service.ErrForbidden) {
		return publicapi.ListFlakyTests403JSONResponse(problem("Forbidden", 403)), nil
	}
	if errors.Is(err, service.ErrNotFound) {
		return publicapi.ListFlakyTests404JSONResponse(problem("Not Found", 404)), nil
	}
	if err != nil {
		return nil, err
	}
	out := make([]publicapi.VerdictCommonFlakyTestCase, 0, len(items))
	for _, e := range items {
		out = append(out, apiencode.MapFlakyTestCase(e))
	}
	return publicapi.ListFlakyTests200JSONResponse{Items: out}, nil
}
