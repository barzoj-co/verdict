// Package issueprovider defines optional, read-only external tracker adapters.
// Adapters never write back to trackers (REQ-ISS-005) and never fail link writes
// (REQ-ISS-004): missing adapters/credentials/outages yield unverified.
package issueprovider

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
)

// VerificationStatus is the outcome of an optional adapter Verify call.
type VerificationStatus string

const (
	StatusVerified   VerificationStatus = "verified"
	StatusUnverified VerificationStatus = "unverified"
	StatusNotFound   VerificationStatus = "not_found"
)

// VerificationResult is returned by IssueProvider.Verify.
type VerificationResult struct {
	Status VerificationStatus
}

// IssueProvider is a read-only tracker adapter. Implementations must not
// mutate remote trackers.
type IssueProvider interface {
	Name() string
	ValidateKey(issueKey string) error
	Verify(ctx context.Context, issueKey string) (VerificationResult, error)
}

var (
	providerSlugPattern = regexp.MustCompile(`^[a-z][a-z0-9-]{1,31}$`)
	jiraKeyPattern      = regexp.MustCompile(`^[A-Z][A-Z0-9]+-[0-9]+$`)
	githubKeyPattern    = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+#[1-9][0-9]*$`)
)

// ErrInvalidProviderSlug indicates a malformed provider slug.
var ErrInvalidProviderSlug = errors.New("invalid provider slug")

// ErrInvalidIssueKey indicates a malformed issue key for a provider.
var ErrInvalidIssueKey = errors.New("invalid issue key")

// ValidateProviderSlug checks the generic slug regex (REQ-ISS-001 AC2).
func ValidateProviderSlug(provider string) error {
	provider = strings.TrimSpace(provider)
	if !providerSlugPattern.MatchString(provider) {
		return fmt.Errorf("%w: %q", ErrInvalidProviderSlug, provider)
	}
	return nil
}

// ValidateGenericKey accepts any non-empty trimmed key up to 256 chars.
func ValidateGenericKey(issueKey string) error {
	key := strings.TrimSpace(issueKey)
	if key == "" || len(key) > 256 {
		return fmt.Errorf("%w: empty or longer than 256 chars", ErrInvalidIssueKey)
	}
	return nil
}

// Registry maps provider slugs to adapters.
type Registry struct {
	mu        sync.RWMutex
	providers map[string]IssueProvider
}

// NewRegistry returns a registry with built-in jira and github key validators.
// Verify defaults to unverified unless a richer adapter is registered.
func NewRegistry() *Registry {
	r := &Registry{providers: make(map[string]IssueProvider)}
	r.Register(&staticProvider{name: "jira", keyPattern: jiraKeyPattern})
	r.Register(&staticProvider{name: "github", keyPattern: githubKeyPattern})
	return r
}

// Register adds or replaces an adapter for its Name() slug.
func (r *Registry) Register(p IssueProvider) {
	if r == nil || p == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.providers[p.Name()] = p
}

// Get returns the adapter for provider, if any.
func (r *Registry) Get(provider string) (IssueProvider, bool) {
	if r == nil {
		return nil, false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	p, ok := r.providers[provider]
	return p, ok
}

// ValidateKey validates provider slug and issue key. Unknown well-formed
// providers use the generic key rule.
func (r *Registry) ValidateKey(provider, issueKey string) error {
	provider = strings.TrimSpace(provider)
	if err := ValidateProviderSlug(provider); err != nil {
		return err
	}
	if p, ok := r.Get(provider); ok {
		return p.ValidateKey(issueKey)
	}
	return ValidateGenericKey(issueKey)
}

// Verify runs the adapter when present. No adapter, credentials absence,
// Verify errors, or outages all map to unverified and never return an error
// that should fail a write.
func (r *Registry) Verify(ctx context.Context, provider, issueKey string) VerificationResult {
	if p, ok := r.Get(provider); ok {
		res, err := p.Verify(ctx, issueKey)
		if err != nil {
			return VerificationResult{Status: StatusUnverified}
		}
		switch res.Status {
		case StatusVerified, StatusNotFound, StatusUnverified:
			return res
		default:
			return VerificationResult{Status: StatusUnverified}
		}
	}
	return VerificationResult{Status: StatusUnverified}
}

type staticProvider struct {
	name       string
	keyPattern *regexp.Regexp
	verifyFn   func(ctx context.Context, issueKey string) (VerificationResult, error)
}

func (p *staticProvider) Name() string { return p.name }

func (p *staticProvider) ValidateKey(issueKey string) error {
	key := strings.TrimSpace(issueKey)
	if key == "" || len(key) > 256 {
		return fmt.Errorf("%w: empty or longer than 256 chars", ErrInvalidIssueKey)
	}
	if p.keyPattern != nil && !p.keyPattern.MatchString(key) {
		return fmt.Errorf("%w: %s key %q", ErrInvalidIssueKey, p.name, key)
	}
	return nil
}

func (p *staticProvider) Verify(ctx context.Context, issueKey string) (VerificationResult, error) {
	if p.verifyFn != nil {
		return p.verifyFn(ctx, issueKey)
	}
	return VerificationResult{Status: StatusUnverified}, nil
}

// NewAdapter builds a custom read-only adapter (for tests or pluggable verifiers).
func NewAdapter(name string, keyPattern *regexp.Regexp, verify func(ctx context.Context, issueKey string) (VerificationResult, error)) IssueProvider {
	return &staticProvider{name: name, keyPattern: keyPattern, verifyFn: verify}
}
