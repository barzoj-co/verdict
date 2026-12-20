package cisummary

import (
	"encoding/json"
	"testing"
)

func TestIntFromBranches(t *testing.T) {
	cases := []struct {
		in   any
		want int
	}{
		{nil, 0},
		{json.Number("42"), 42},
		{json.Number("1.0"), 1},
		{json.Number("bad"), 0},
		{float64(3.9), 3},
		{int(7), 7},
		{int32(8), 8},
		{int64(9), 9},
		{"11", 11},
		{"nope", 0},
		{true, 0},
	}
	for _, tc := range cases {
		if got := intFrom(tc.in); got != tc.want {
			t.Fatalf("intFrom(%v %T)=%d want %d", tc.in, tc.in, got, tc.want)
		}
	}
}

func TestBoolFromBranches(t *testing.T) {
	if !boolFrom(true) || boolFrom(false) || boolFrom("true") || boolFrom(1) {
		t.Fatal("boolFrom mismatch")
	}
}

func TestSanitizeMarkdownCell(t *testing.T) {
	got := sanitizeMarkdownCell("a`b|c\nd\re")
	if got != "abcde" {
		t.Fatalf("got %q", got)
	}
	if sanitizeMarkdownCell("") != "" {
		t.Fatal("empty")
	}
}
