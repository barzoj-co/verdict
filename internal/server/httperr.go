package server

import (
	"errors"
	"strings"

	operatorapi "github.com/barzoj-co/verdict/gen/go/operatorapi"
	publicapi "github.com/barzoj-co/verdict/gen/go/publicapi"
	"github.com/barzoj-co/verdict/internal/service"
)

// Problem is the HTTP mapping of a known domain/service error to RFC 9457 fields.
type Problem struct {
	Status             int32
	Title              string
	Detail             string
	CandidateProviders []string
}

// Public returns the public API ProblemDetails shape.
func (p Problem) Public() publicapi.VerdictCommonProblemDetails {
	out := publicapi.VerdictCommonProblemDetails{
		Type:   "about:blank",
		Title:  p.Title,
		Status: p.Status,
	}
	if p.Detail != "" {
		d := p.Detail
		out.Detail = &d
	}
	return out
}

// Operator returns the operator API ProblemDetails shape.
func (p Problem) Operator() operatorapi.VerdictCommonProblemDetails {
	out := operatorapi.VerdictCommonProblemDetails{
		Type:   "about:blank",
		Title:  p.Title,
		Status: p.Status,
	}
	if p.Detail != "" {
		d := p.Detail
		out.Detail = &d
	}
	return out
}

// MapError translates known service/domain errors to ProblemDetails fields.
// ok is false for unknown errors: callers must not leak err.Error() to clients
// (pass through for ResponseErrorHandlerFunc sanitized 500, or return nil, err).
func MapError(err error) (Problem, bool) {
	if err == nil {
		return Problem{}, false
	}
	var ambiguous *service.AmbiguousProvidersError
	if errors.As(err, &ambiguous) {
		return Problem{
			Status:             409,
			Title:              "Conflict",
			CandidateProviders: append([]string(nil), ambiguous.Candidates...),
		}, true
	}
	switch {
	case errors.Is(err, service.ErrUnauthorized):
		return Problem{Status: 401, Title: "Unauthorized"}, true
	case errors.Is(err, service.ErrForbidden):
		return Problem{Status: 403, Title: "Forbidden"}, true
	case errors.Is(err, service.ErrNotFound):
		return Problem{Status: 404, Title: "Not Found"}, true
	case errors.Is(err, service.ErrInvalid):
		return Problem{Status: 400, Title: "Bad Request", Detail: clientSafeDetail(err)}, true
	case errors.Is(err, service.ErrConflict):
		return Problem{Status: 409, Title: "Conflict", Detail: clientSafeDetail(err)}, true
	case errors.Is(err, service.ErrPrecondition):
		return Problem{Status: 412, Title: "Precondition Failed"}, true
	case errors.Is(err, service.ErrPayloadTooLarge):
		return Problem{Status: 413, Title: "Payload Too Large", Detail: clientSafeDetail(err)}, true
	default:
		return Problem{}, false
	}
}

// clientSafeDetail extracts a short, actionable message from known client errors.
// It never returns raw SQL, driver, or stack internals.
func clientSafeDetail(err error) string {
	if err == nil {
		return ""
	}
	sentinels := []error{
		service.ErrInvalid,
		service.ErrConflict,
		service.ErrPrecondition,
		service.ErrNotFound,
		service.ErrForbidden,
		service.ErrUnauthorized,
		service.ErrPayloadTooLarge,
	}
	for _, s := range sentinels {
		if !errors.Is(err, s) {
			continue
		}
		msg := err.Error()
		prefix := s.Error() + ": "
		if strings.HasPrefix(msg, prefix) {
			msg = strings.TrimPrefix(msg, prefix)
		} else if msg == s.Error() {
			msg = ""
		}
		msg = strings.ReplaceAll(msg, "postgres: ", "")
		msg = strings.TrimSpace(msg)
		if msg == "" {
			return s.Error()
		}
		return msg
	}
	return ""
}

func problem(title string, status int32) publicapi.VerdictCommonProblemDetails {
	return publicapi.VerdictCommonProblemDetails{
		Type:   "about:blank",
		Title:  title,
		Status: status,
	}
}

func problemDetail(title string, status int32, err error) publicapi.VerdictCommonProblemDetails {
	p := problem(title, status)
	if d := clientSafeDetail(err); d != "" {
		p.Detail = &d
	}
	return p
}

func problemWithDetail(title string, status int32, detail string) publicapi.VerdictCommonProblemDetails {
	p := problem(title, status)
	if detail != "" {
		p.Detail = &detail
	}
	return p
}

func operatorProblem(title string, status int32) operatorapi.VerdictCommonProblemDetails {
	return operatorapi.VerdictCommonProblemDetails{
		Type:   "about:blank",
		Title:  title,
		Status: status,
	}
}

func operatorProblemWithDetail(title string, status int32, detail string) operatorapi.VerdictCommonProblemDetails {
	p := operatorProblem(title, status)
	if detail != "" {
		p.Detail = &detail
	}
	return p
}
