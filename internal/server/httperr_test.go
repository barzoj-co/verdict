package server

import (
	"fmt"
	"testing"

	"github.com/barzoj-co/verdict/internal/service"
)

func TestMapError(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name       string
		err        error
		ok         bool
		status     int32
		title      string
		detail     string
		candidates []string
	}{
		{name: "nil", err: nil, ok: false},
		{name: "unauthorized", err: service.ErrUnauthorized, ok: true, status: 401, title: "Unauthorized"},
		{name: "forbidden", err: service.ErrForbidden, ok: true, status: 403, title: "Forbidden"},
		{name: "not found", err: service.ErrNotFound, ok: true, status: 404, title: "Not Found"},
		{
			name:   "invalid with detail",
			err:    fmt.Errorf("%w: title is required", service.ErrInvalid),
			ok:     true,
			status: 400,
			title:  "Bad Request",
			detail: "title is required",
		},
		{
			name:   "conflict strips postgres prefix",
			err:    fmt.Errorf("%w: postgres: duplicate key", service.ErrConflict),
			ok:     true,
			status: 409,
			title:  "Conflict",
			detail: "duplicate key",
		},
		{name: "precondition", err: service.ErrPrecondition, ok: true, status: 412, title: "Precondition Failed"},
		{
			name:   "payload too large bare",
			err:    service.ErrPayloadTooLarge,
			ok:     true,
			status: 413,
			title:  "Payload Too Large",
			detail: "payload too large",
		},
		{
			name:   "payload too large with max bytes",
			err:    fmt.Errorf("%w: max %d bytes", service.ErrPayloadTooLarge, 1048576),
			ok:     true,
			status: 413,
			title:  "Payload Too Large",
			detail: "max 1048576 bytes",
		},
		{
			name:       "ambiguous providers",
			err:        &service.AmbiguousProvidersError{Candidates: []string{"jira", "github"}},
			ok:         true,
			status:     409,
			title:      "Conflict",
			candidates: []string{"jira", "github"},
		},
		{name: "unknown internal", err: fmt.Errorf("pq: relation does not exist"), ok: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, ok := MapError(tc.err)
			if ok != tc.ok {
				t.Fatalf("ok=%v want %v", ok, tc.ok)
			}
			if !ok {
				return
			}
			if got.Status != tc.status || got.Title != tc.title {
				t.Fatalf("got status/title %d/%q want %d/%q", got.Status, got.Title, tc.status, tc.title)
			}
			if got.Detail != tc.detail {
				t.Fatalf("detail %q want %q", got.Detail, tc.detail)
			}
			if len(got.CandidateProviders) != len(tc.candidates) {
				t.Fatalf("candidates %#v want %#v", got.CandidateProviders, tc.candidates)
			}
			for i := range tc.candidates {
				if got.CandidateProviders[i] != tc.candidates[i] {
					t.Fatalf("candidates %#v want %#v", got.CandidateProviders, tc.candidates)
				}
			}
			pub := got.Public()
			if pub.Status != tc.status || pub.Title != tc.title {
				t.Fatalf("Public() mismatch: %#v", pub)
			}
			if tc.detail == "" {
				if pub.Detail != nil {
					t.Fatalf("expected nil detail, got %v", *pub.Detail)
				}
			} else if pub.Detail == nil || *pub.Detail != tc.detail {
				t.Fatalf("Public detail %#v", pub.Detail)
			}
		})
	}
}

func TestClientSafeDetail(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		err  error
		want string
	}{
		{name: "nil", err: nil, want: ""},
		{name: "bare sentinel", err: service.ErrInvalid, want: "invalid"},
		{
			name: "wrapped validation",
			err:  fmt.Errorf("%w: invalid or unknown pagination cursor", service.ErrInvalid),
			want: "invalid or unknown pagination cursor",
		},
		{
			name: "strips postgres prefix",
			err:  fmt.Errorf("%w: postgres: invalid reference", service.ErrInvalid),
			want: "invalid reference",
		},
		{
			name: "unknown internal",
			err:  fmt.Errorf("pq: relation does not exist"),
			want: "",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := clientSafeDetail(tc.err)
			if got != tc.want {
				t.Fatalf("got %q want %q", got, tc.want)
			}
		})
	}
}

func TestProblemDetailPopulatesField(t *testing.T) {
	t.Parallel()
	err := fmt.Errorf("%w: title is required", service.ErrInvalid)
	p := problemDetail("Bad Request", 400, err)
	if p.Detail == nil || *p.Detail != "title is required" {
		t.Fatalf("detail: %#v", p.Detail)
	}
	if p.Title != "Bad Request" || p.Status != 400 {
		t.Fatalf("problem: %#v", p)
	}
}
