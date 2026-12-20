package main

import (
	"net"
	"testing"
)

func TestHealthcheckURL(t *testing.T) {
	t.Parallel()
	cases := []struct {
		addr string
		want string
	}{
		{":8080", "http://localhost:8080/healthz"},
		{"localhost:9090", "http://localhost:9090/healthz"},
		{"bad", "http://localhost:8080/healthz"},
	}
	for _, tc := range cases {
		t.Run(tc.addr, func(t *testing.T) {
			t.Parallel()
			if got := healthcheckURL(tc.addr); got != tc.want {
				t.Fatalf("healthcheckURL(%q) = %q, want %q", tc.addr, got, tc.want)
			}
		})
	}

	// Unspecified bind addresses must rewrite to localhost for the probe.
	unspecified := net.JoinHostPort(net.IPv4zero.String(), "8080")
	if got := healthcheckURL(unspecified); got != "http://localhost:8080/healthz" {
		t.Fatalf("healthcheckURL(%q) = %q, want localhost rewrite", unspecified, got)
	}
}
