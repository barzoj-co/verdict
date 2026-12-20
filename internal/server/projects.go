package server

import (
	"context"
	"errors"

	publicapi "github.com/barzoj-co/verdict/gen/go/publicapi"
	"github.com/barzoj-co/verdict/internal/apiencode"
	"github.com/barzoj-co/verdict/internal/auth"
	"github.com/barzoj-co/verdict/internal/service"
)

// CreateProject creates a project (admin).
func (a *PublicAPI) CreateProject(ctx context.Context, request publicapi.CreateProjectRequestObject) (publicapi.CreateProjectResponseObject, error) {
	p, ok := auth.PrincipalFromContext(ctx)
	if !ok || p.Operator {
		return publicapi.CreateProject401JSONResponse(problem("Unauthorized", 401)), nil
	}
	if a.Catalog == nil || request.Body == nil {
		return publicapi.CreateProject400JSONResponse(problemWithDetail("Bad Request", 400, "request body is required")), nil
	}
	out, err := a.Catalog.CreateProject(ctx, p, request.Body.Key, request.Body.Name, request.Body.Description)
	if errors.Is(err, service.ErrUnauthorized) {
		return publicapi.CreateProject401JSONResponse(problem("Unauthorized", 401)), nil
	}
	if errors.Is(err, service.ErrForbidden) {
		return publicapi.CreateProject403JSONResponse(problem("Forbidden", 403)), nil
	}
	if errors.Is(err, service.ErrInvalid) {
		return publicapi.CreateProject400JSONResponse(problemDetail("Bad Request", 400, err)), nil
	}
	if errors.Is(err, service.ErrConflict) {
		return publicapi.CreateProject409JSONResponse(problemDetail("Conflict", 409, err)), nil
	}
	if err != nil {
		return nil, err
	}
	return publicapi.CreateProject201JSONResponse(apiencode.MapProject(*out)), nil
}

// ListProjects lists projects visible to the caller.
func (a *PublicAPI) ListProjects(ctx context.Context, request publicapi.ListProjectsRequestObject) (publicapi.ListProjectsResponseObject, error) {
	p, ok := auth.PrincipalFromContext(ctx)
	if !ok || p.Operator {
		return publicapi.ListProjects401JSONResponse(problem("Unauthorized", 401)), nil
	}
	if a.Catalog == nil {
		return publicapi.ListProjects403JSONResponse(problem("Forbidden", 403)), nil
	}
	includeDeleted := request.Params.IncludeDeleted != nil && *request.Params.IncludeDeleted
	items, err := a.Catalog.ListProjects(ctx, p, includeDeleted)
	if errors.Is(err, service.ErrUnauthorized) {
		return publicapi.ListProjects401JSONResponse(problem("Unauthorized", 401)), nil
	}
	if errors.Is(err, service.ErrForbidden) {
		return publicapi.ListProjects403JSONResponse(problem("Forbidden", 403)), nil
	}
	if err != nil {
		return nil, err
	}
	out := make([]publicapi.VerdictCommonProject, 0, len(items))
	for _, it := range items {
		out = append(out, apiencode.MapProject(it))
	}
	return publicapi.ListProjects200JSONResponse{Items: out}, nil
}

// GetProject returns a project by key.
func (a *PublicAPI) GetProject(ctx context.Context, request publicapi.GetProjectRequestObject) (publicapi.GetProjectResponseObject, error) {
	p, ok := auth.PrincipalFromContext(ctx)
	if !ok || p.Operator {
		return publicapi.GetProject401JSONResponse(problem("Unauthorized", 401)), nil
	}
	if a.Catalog == nil {
		return publicapi.GetProject403JSONResponse(problem("Forbidden", 403)), nil
	}
	includeDeleted := request.Params.IncludeDeleted != nil && *request.Params.IncludeDeleted
	out, err := a.Catalog.GetProject(ctx, p, request.ProjectKey, includeDeleted)
	if errors.Is(err, service.ErrUnauthorized) {
		return publicapi.GetProject401JSONResponse(problem("Unauthorized", 401)), nil
	}
	if errors.Is(err, service.ErrForbidden) {
		return publicapi.GetProject403JSONResponse(problem("Forbidden", 403)), nil
	}
	if errors.Is(err, service.ErrNotFound) {
		return publicapi.GetProject404JSONResponse(problem("Not Found", 404)), nil
	}
	if err != nil {
		return nil, err
	}
	return publicapi.GetProject200JSONResponse(apiencode.MapProject(*out)), nil
}

// UpdateProject patches a project.
func (a *PublicAPI) UpdateProject(ctx context.Context, request publicapi.UpdateProjectRequestObject) (publicapi.UpdateProjectResponseObject, error) {
	p, ok := auth.PrincipalFromContext(ctx)
	if !ok || p.Operator {
		return publicapi.UpdateProject401JSONResponse(problem("Unauthorized", 401)), nil
	}
	if a.Catalog == nil || request.Body == nil {
		return publicapi.UpdateProject400JSONResponse(problemWithDetail("Bad Request", 400, "request body is required")), nil
	}
	out, err := a.Catalog.UpdateProject(ctx, p, request.ProjectKey, request.Body.Name, request.Body.Description)
	if errors.Is(err, service.ErrUnauthorized) {
		return publicapi.UpdateProject401JSONResponse(problem("Unauthorized", 401)), nil
	}
	if errors.Is(err, service.ErrForbidden) {
		return publicapi.UpdateProject403JSONResponse(problem("Forbidden", 403)), nil
	}
	if errors.Is(err, service.ErrInvalid) {
		return publicapi.UpdateProject400JSONResponse(problemDetail("Bad Request", 400, err)), nil
	}
	if errors.Is(err, service.ErrNotFound) {
		return publicapi.UpdateProject404JSONResponse(problem("Not Found", 404)), nil
	}
	if err != nil {
		return nil, err
	}
	return publicapi.UpdateProject200JSONResponse(apiencode.MapProject(*out)), nil
}

// DeleteProject soft-deletes a project.
func (a *PublicAPI) DeleteProject(ctx context.Context, request publicapi.DeleteProjectRequestObject) (publicapi.DeleteProjectResponseObject, error) {
	p, ok := auth.PrincipalFromContext(ctx)
	if !ok || p.Operator {
		return publicapi.DeleteProject401JSONResponse(problem("Unauthorized", 401)), nil
	}
	if a.Catalog == nil {
		return publicapi.DeleteProject403JSONResponse(problem("Forbidden", 403)), nil
	}
	err := a.Catalog.DeleteProject(ctx, p, request.ProjectKey)
	if errors.Is(err, service.ErrUnauthorized) {
		return publicapi.DeleteProject401JSONResponse(problem("Unauthorized", 401)), nil
	}
	if errors.Is(err, service.ErrForbidden) {
		return publicapi.DeleteProject403JSONResponse(problem("Forbidden", 403)), nil
	}
	if errors.Is(err, service.ErrNotFound) {
		return publicapi.DeleteProject404JSONResponse(problem("Not Found", 404)), nil
	}
	if err != nil {
		return nil, err
	}
	return publicapi.DeleteProject204Response{}, nil
}
