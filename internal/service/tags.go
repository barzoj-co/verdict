package service

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

// Tag validation limits (REQ / issue #50).
const (
	maxTagRunes    = 63
	maxTagsPerCase = 32
)

// After trim + lowercase: first rune alnum, then alnum / : _ . / - ; max 63 runes.
var tagPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9:_./-]{0,62}$`)

// normalizeTags trims, lowercases, drops empties, validates charset/length,
// deduplicates preserving first-seen order, and enforces maxTagsPerCase.
// Used for create/update writes and for list/search/run filter inputs.
func normalizeTags(in []string) ([]string, error) {
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, raw := range in {
		t := strings.ToLower(strings.TrimSpace(raw))
		if t == "" {
			continue
		}
		if utf8.RuneCountInString(t) > maxTagRunes || !tagPattern.MatchString(t) {
			return nil, fmt.Errorf("%w: invalid tag %q (max %d chars, charset [a-z0-9:_./-], must start with alnum)", ErrInvalid, t, maxTagRunes)
		}
		if _, ok := seen[t]; ok {
			continue
		}
		seen[t] = struct{}{}
		out = append(out, t)
	}
	if len(out) > maxTagsPerCase {
		return nil, fmt.Errorf("%w: at most %d tags per test case", ErrInvalid, maxTagsPerCase)
	}
	return out, nil
}
