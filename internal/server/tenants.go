package server

import (
	"context"
	"errors"

	operatorapi "github.com/barzoj-co/verdict/gen/go/operatorapi"
	"github.com/barzoj-co/verdict/internal/auth"
	"github.com/barzoj-co/verdict/internal/service"
	"github.com/barzoj-co/verdict/internal/store/postgres"
)

// CreateTenant provisions a tenant and initial admin token (operator).
func (a *OperatorAPI) CreateTenant(ctx context.Context, request operatorapi.CreateTenantRequestObject) (operatorapi.CreateTenantResponseObject, error) {
	p, ok := auth.PrincipalFromContext(ctx)
	if !ok || !p.Operator {
		return operatorapi.CreateTenant401JSONResponse(operatorProblem("Unauthorized", 401)), nil
	}
	if a.Auth == nil || request.Body == nil {
		return operatorapi.CreateTenant400JSONResponse(operatorProblemWithDetail("Bad Request", 400, "request body is required")), nil
	}
	res, err := a.Auth.CreateTenant(ctx, service.CreateTenantInput{
		Slug: request.Body.Slug,
		Name: request.Body.Name,
	})
	if errors.Is(err, postgres.ErrConflict) {
		return operatorapi.CreateTenant409JSONResponse(operatorProblemWithDetail("Conflict", 409, "tenant slug already exists")), nil
	}
	if errors.Is(err, service.ErrInvalid) {
		return operatorapi.CreateTenant400JSONResponse(operatorProblemDetail("Bad Request", 400, err)), nil
	}
	if err != nil {
		return nil, err
	}
	return operatorapi.CreateTenant201JSONResponse{
		Secret: res.Secret,
		Tenant: mapOperatorTenant(res.Tenant),
		Token:  mapOperatorAPIToken(res.Token),
	}, nil
}

// ListTenants lists tenants (operator).
func (a *OperatorAPI) ListTenants(ctx context.Context, request operatorapi.ListTenantsRequestObject) (operatorapi.ListTenantsResponseObject, error) {
	p, ok := auth.PrincipalFromContext(ctx)
	if !ok || !p.Operator {
		return operatorapi.ListTenants401JSONResponse(operatorProblem("Unauthorized", 401)), nil
	}
	if a.Auth == nil {
		return operatorapi.ListTenants401JSONResponse(operatorProblem("Unauthorized", 401)), nil
	}
	includeDeleted := request.Params.IncludeDeleted != nil && *request.Params.IncludeDeleted
	items, err := a.Auth.ListTenants(ctx, includeDeleted)
	if err != nil {
		return nil, err
	}
	out := make([]operatorapi.VerdictCommonTenant, 0, len(items))
	for _, t := range items {
		out = append(out, mapOperatorTenant(t))
	}
	return operatorapi.ListTenants200JSONResponse{Items: out}, nil
}

// GetTenant fetches a tenant by ID (operator).
func (a *OperatorAPI) GetTenant(ctx context.Context, request operatorapi.GetTenantRequestObject) (operatorapi.GetTenantResponseObject, error) {
	p, ok := auth.PrincipalFromContext(ctx)
	if !ok || !p.Operator {
		return operatorapi.GetTenant401JSONResponse(operatorProblem("Unauthorized", 401)), nil
	}
	if a.Auth == nil {
		return operatorapi.GetTenant401JSONResponse(operatorProblem("Unauthorized", 401)), nil
	}
	t, err := a.Auth.GetTenant(ctx, request.TenantId)
	if errors.Is(err, postgres.ErrNotFound) {
		return operatorapi.GetTenant404JSONResponse(operatorProblem("Not Found", 404)), nil
	}
	if err != nil {
		return nil, err
	}
	return operatorapi.GetTenant200JSONResponse(mapOperatorTenant(*t)), nil
}
