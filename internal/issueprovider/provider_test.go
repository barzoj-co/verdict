package issueprovider_test

import (
	"context"
	"errors"
	"regexp"
	"testing"

	"github.com/barzoj-co/verdict/internal/issueprovider"
)

func TestValidateProviderSlug(t *testing.T) {
	for _, ok := range []string{"jira", "github", "bitbucket", "asana", "linear", "custom", "my-tracker", "a1"} {
		if err := issueprovider.ValidateProviderSlug(ok); err != nil {
			t.Fatalf("%q: %v", ok, err)
		}
	}
	for _, bad := range []string{"", "Jira", "1jira", "-x", "a", "this-slug-is-way-too-long-for-the-limit"} {
		if err := issueprovider.ValidateProviderSlug(bad); err == nil {
			t.Fatalf("expected error for %q", bad)
		}
	}
}

func TestValidateKeysBuiltInAndGeneric(t *testing.T) {
	r := issueprovider.NewRegistry()
	if err := r.ValidateKey("jira", "BCKND-426"); err != nil {
		t.Fatal(err)
	}
	if err := r.ValidateKey("github", "acme-co/core#42"); err != nil {
		t.Fatal(err)
	}
	if err := r.ValidateKey("jira", "bcknd-426"); err == nil {
		t.Fatal("expected malformed jira key")
	}
	if err := r.ValidateKey("github", "not-a-github-key"); err == nil {
		t.Fatal("expected malformed github key")
	}
	for _, p := range []string{"bitbucket", "asana", "linear", "custom", "other"} {
		if err := r.ValidateKey(p, "ANY-1"); err != nil {
			t.Fatalf("%s: %v", p, err)
		}
		if err := r.ValidateKey(p, ""); err == nil {
			t.Fatalf("%s: empty key should fail", p)
		}
		if err := r.ValidateKey(p, string(make([]byte, 257))); err == nil {
			t.Fatalf("%s: overlong key should fail", p)
		}
	}
	if err := r.ValidateKey("Bad!", "X"); err == nil {
		t.Fatal("expected invalid slug")
	}
}

func TestVerifyNoAdapterUnverified(t *testing.T) {
	r := issueprovider.NewRegistry()
	res := r.Verify(context.Background(), "custom", "ANY-1")
	if res.Status != issueprovider.StatusUnverified {
		t.Fatalf("got %s", res.Status)
	}
	// Built-in jira/github without verifyFn also unverified.
	res = r.Verify(context.Background(), "jira", "BCKND-426")
	if res.Status != issueprovider.StatusUnverified {
		t.Fatalf("got %s", res.Status)
	}
}

func TestVerifyAdapterOutcomes(t *testing.T) {
	r := issueprovider.NewRegistry()
	r.Register(issueprovider.NewAdapter("jira", regexp.MustCompile(`^[A-Z][A-Z0-9]+-[0-9]+$`), func(_ context.Context, key string) (issueprovider.VerificationResult, error) {
		switch key {
		case "OK-1":
			return issueprovider.VerificationResult{Status: issueprovider.StatusVerified}, nil
		case "MISS-1":
			return issueprovider.VerificationResult{Status: issueprovider.StatusNotFound}, nil
		case "BOOM-1":
			return issueprovider.VerificationResult{}, errors.New("tracker down")
		default:
			return issueprovider.VerificationResult{Status: issueprovider.StatusUnverified}, nil
		}
	}))

	cases := []struct {
		key    string
		status issueprovider.VerificationStatus
	}{
		{"OK-1", issueprovider.StatusVerified},
		{"MISS-1", issueprovider.StatusNotFound},
		{"BOOM-1", issueprovider.StatusUnverified},
	}
	for _, tc := range cases {
		res := r.Verify(context.Background(), "jira", tc.key)
		if res.Status != tc.status {
			t.Fatalf("%s: got %s want %s", tc.key, res.Status, tc.status)
		}
	}
}

func TestCustomAdapterRequiresNoSchemaChange(t *testing.T) {
	r := issueprovider.NewRegistry()
	r.Register(issueprovider.NewAdapter("figma", nil, func(_ context.Context, _ string) (issueprovider.VerificationResult, error) {
		return issueprovider.VerificationResult{Status: issueprovider.StatusVerified}, nil
	}))
	if err := r.ValidateKey("figma", "file-123"); err != nil {
		t.Fatal(err)
	}
	res := r.Verify(context.Background(), "figma", "file-123")
	if res.Status != issueprovider.StatusVerified {
		t.Fatalf("got %s", res.Status)
	}
}
