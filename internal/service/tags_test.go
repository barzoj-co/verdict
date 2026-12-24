package service

import (
	"errors"
	"strings"
	"testing"
)

func TestNormalizeTags(t *testing.T) {
	t.Parallel()

	t.Run("trim_lowercase_dedupe_order", func(t *testing.T) {
		t.Parallel()
		got, err := normalizeTags([]string{" Auth ", "", "smoke", "auth", "SMOKE", "api"})
		if err != nil {
			t.Fatal(err)
		}
		want := []string{"auth", "smoke", "api"}
		if len(got) != len(want) {
			t.Fatalf("got %#v want %#v", got, want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("got %#v want %#v", got, want)
			}
		}
	})

	t.Run("nil_and_empty", func(t *testing.T) {
		t.Parallel()
		got, err := normalizeTags(nil)
		if err != nil || len(got) != 0 {
			t.Fatalf("nil: %#v err=%v", got, err)
		}
		got, err = normalizeTags([]string{"", "  "})
		if err != nil || len(got) != 0 {
			t.Fatalf("empty: %#v err=%v", got, err)
		}
	})

	t.Run("charset_and_length", func(t *testing.T) {
		t.Parallel()
		ok, err := normalizeTags([]string{"a", "b1", "c:d", "e_f", "g.h", "i/j", "k-l"})
		if err != nil || len(ok) != 7 {
			t.Fatalf("valid charset: %#v err=%v", ok, err)
		}
		maxOK := strings.Repeat("a", maxTagRunes)
		if _, err := normalizeTags([]string{maxOK}); err != nil {
			t.Fatalf("63 runes should pass: %v", err)
		}
		for _, bad := range []string{
			"Auth!", "has space", "-leading", ".dot", ":colon", "_us", "/slash",
			strings.Repeat("a", maxTagRunes+1), "UPPER SPACE",
		} {
			if _, err := normalizeTags([]string{bad}); !errors.Is(err, ErrInvalid) {
				t.Fatalf("expected ErrInvalid for %q, got %v", bad, err)
			}
		}
	})

	t.Run("max_count", func(t *testing.T) {
		t.Parallel()
		in := make([]string, maxTagsPerCase)
		for i := range in {
			in[i] = string(rune('a'+i%26)) + strings.Repeat("x", i/26+1)
		}
		if _, err := normalizeTags(in); err != nil {
			t.Fatalf("32 tags should pass: %v", err)
		}
		in = append(in, "overflow")
		_, err := normalizeTags(in)
		if !errors.Is(err, ErrInvalid) {
			t.Fatalf("33 tags write: %v", err)
		}
		if !strings.Contains(err.Error(), "at most 32 tags per test case") {
			t.Fatalf("write wording: %v", err)
		}
		_, err = normalizeFilterTags(in)
		if !errors.Is(err, ErrInvalid) {
			t.Fatalf("33 tags filter: %v", err)
		}
		if !strings.Contains(err.Error(), "at most 32 tags per filter") {
			t.Fatalf("filter wording: %v", err)
		}
	})
}
