package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"strings"
)

const (
	// TokenPrefix is the public bearer token prefix.
	TokenPrefix = "vrd_"
	// tokenEntropyBytes is the number of random bytes used for secrets (>= 32).
	tokenEntropyBytes = 32
)

// GenerateSecret returns a high-entropy secret with the vrd_ prefix.
func GenerateSecret() (string, error) {
	buf := make([]byte, tokenEntropyBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("auth: generate secret: %w", err)
	}
	// URL-safe base64 without padding keeps secrets compact and path-safe.
	return TokenPrefix + base64.RawURLEncoding.EncodeToString(buf), nil
}

// HashSecret returns the SHA-256 hex digest of a bearer secret.
func HashSecret(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}

// LooksLikeAPIToken reports whether s has the public API token prefix.
func LooksLikeAPIToken(s string) bool {
	return strings.HasPrefix(s, TokenPrefix)
}

// ValidateOperatorKey rejects empty or vrd_-prefixed operator keys.
// Leading/trailing whitespace is trimmed before validation so a padded
// " vrd_..." value cannot bypass the prefix check.
// Callers (e.g. process startup) should fatal on a non-nil error so a
// misconfigured VERDICT_OPERATOR_KEY cannot leave both surfaces unusable.
func ValidateOperatorKey(key string) error {
	key = strings.TrimSpace(key)
	if key == "" {
		return fmt.Errorf("auth: operator key is required")
	}
	if LooksLikeAPIToken(key) {
		return fmt.Errorf("auth: operator key must not use the %s API token prefix", TokenPrefix)
	}
	return nil
}
