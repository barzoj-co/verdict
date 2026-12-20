package server

import (
	"fmt"
	"testing"

	"github.com/barzoj-co/verdict/internal/service"
)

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
