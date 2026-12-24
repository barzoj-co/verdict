package server

import (
	"context"

	"github.com/google/uuid"

	publicapi "github.com/barzoj-co/verdict/gen/go/publicapi"
	"github.com/barzoj-co/verdict/internal/apiencode"
	"github.com/barzoj-co/verdict/internal/auth"
	"github.com/barzoj-co/verdict/internal/service"
)

// CreateToken creates a scoped API token (admin).
func (a *PublicAPI) CreateToken(ctx context.Context, request publicapi.CreateTokenRequestObject) (publicapi.CreateTokenResponseObject, error) {
	p, ok := auth.PrincipalFromContext(ctx)
	if !ok || p.Operator {
		return publicapi.CreateToken401JSONResponse(problem("Unauthorized", 401)), nil
	}
	if a.Auth == nil || request.Body == nil {
		return publicapi.CreateToken400JSONResponse(problemWithDetail("Bad Request", 400, "request body is required")), nil
	}
	scopes := make([]string, 0, len(request.Body.Scopes))
	for _, s := range request.Body.Scopes {
		scopes = append(scopes, string(s))
	}
	var projectIDs *[]uuid.UUID
	if request.Body.ProjectIds != nil {
		ids := append([]uuid.UUID(nil), (*request.Body.ProjectIds)...)
		projectIDs = &ids
	}
	res, err := a.Auth.CreateToken(ctx, p, service.CreateTokenInput{
		Name:       request.Body.Name,
		ActorType:  string(request.Body.ActorType),
		Scopes:     scopes,
		ProjectIDs: projectIDs,
		ExpiresAt:  request.Body.ExpiresAt,
	})

	if err != nil {
		if m, ok := MapError(err); ok {
			switch m.Status {
			case 403:
				return publicapi.CreateToken403JSONResponse(m.Public()), nil
			case 400:
				return publicapi.CreateToken400JSONResponse(m.Public()), nil
			}
		}
		return nil, err
	}
	return publicapi.CreateToken201JSONResponse{
		Secret: res.Secret,
		Token:  apiencode.MapAPIToken(res.Token),
	}, nil
}

// ListTokens lists tokens for the caller's tenant (admin).
func (a *PublicAPI) ListTokens(ctx context.Context, request publicapi.ListTokensRequestObject) (publicapi.ListTokensResponseObject, error) {
	p, ok := auth.PrincipalFromContext(ctx)
	if !ok || p.Operator {
		return publicapi.ListTokens401JSONResponse(problem("Unauthorized", 401)), nil
	}
	if a.Auth == nil {
		return publicapi.ListTokens403JSONResponse(problem("Forbidden", 403)), nil
	}
	includeRevoked := request.Params.IncludeRevoked != nil && *request.Params.IncludeRevoked
	items, err := a.Auth.ListTokens(ctx, p, includeRevoked)

	if err != nil {
		if m, ok := MapError(err); ok {
			switch m.Status {
			case 403:
				return publicapi.ListTokens403JSONResponse(m.Public()), nil
			}
		}
		return nil, err
	}
	out := make([]publicapi.VerdictCommonApiToken, 0, len(items))
	for _, t := range items {
		out = append(out, apiencode.MapAPIToken(t))
	}
	return publicapi.ListTokens200JSONResponse{Items: out}, nil
}

// RevokeToken soft-revokes a token (admin).
func (a *PublicAPI) RevokeToken(ctx context.Context, request publicapi.RevokeTokenRequestObject) (publicapi.RevokeTokenResponseObject, error) {
	p, ok := auth.PrincipalFromContext(ctx)
	if !ok || p.Operator {
		return publicapi.RevokeToken401JSONResponse(problem("Unauthorized", 401)), nil
	}
	if a.Auth == nil {
		return publicapi.RevokeToken403JSONResponse(problem("Forbidden", 403)), nil
	}
	err := a.Auth.RevokeToken(ctx, p, request.TokenId)

	if err != nil {
		if m, ok := MapError(err); ok {
			switch m.Status {
			case 403:
				return publicapi.RevokeToken403JSONResponse(m.Public()), nil
			case 404:
				return publicapi.RevokeToken404JSONResponse(m.Public()), nil
			}
		}
		return nil, err
	}
	return publicapi.RevokeToken204Response{}, nil
}

// ListAuditLog returns append-only audit entries (admin).
func (a *PublicAPI) ListAuditLog(ctx context.Context, request publicapi.ListAuditLogRequestObject) (publicapi.ListAuditLogResponseObject, error) {
	p, ok := auth.PrincipalFromContext(ctx)
	if !ok || p.Operator {
		return publicapi.ListAuditLog401JSONResponse(problem("Unauthorized", 401)), nil
	}
	if a.Auth == nil {
		return publicapi.ListAuditLog403JSONResponse(problem("Forbidden", 403)), nil
	}
	params := service.ListAuditLogParams{}
	if request.Params.Limit != nil {
		params.Limit = int(*request.Params.Limit)
	}
	if request.Params.Offset != nil {
		params.Offset = int(*request.Params.Offset)
	}
	if request.Params.Cursor != nil {
		params.Cursor = *request.Params.Cursor
	}
	if request.Params.EntityType != nil {
		params.EntityType = *request.Params.EntityType
	}
	if request.Params.Action != nil {
		params.Action = *request.Params.Action
	}
	items, next, err := a.Auth.ListAuditLog(ctx, p, params)

	if err != nil {
		if m, ok := MapError(err); ok {
			switch m.Status {
			case 403:
				return publicapi.ListAuditLog403JSONResponse(m.Public()), nil
			case 400:
				return publicapi.ListAuditLog400JSONResponse(m.Public()), nil
			}
		}
		return nil, err
	}
	out := make([]publicapi.VerdictCommonAuditEntry, 0, len(items))
	for _, e := range items {
		out = append(out, apiencode.MapAuditEntry(e))
	}
	resp := publicapi.ListAuditLog200JSONResponse{Items: out}
	if next != "" {
		resp.NextCursor = &next
	}
	return resp, nil
}
