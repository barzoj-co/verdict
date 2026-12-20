package main

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWriteAtomicSuccess(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	out := filepath.Join(dir, "out.xml")
	if err := writeAtomic(out, func(w io.Writer) error {
		_, err := io.WriteString(w, "<testsuites/>\n")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "<testsuites/>\n" {
		t.Fatalf("got %q", got)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.Contains(e.Name(), ".junitconv-") && strings.HasSuffix(e.Name(), ".tmp") {
			t.Fatalf("temp file left behind: %s", e.Name())
		}
	}
}

func TestWriteAtomicCleansTempOnWriteError(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	out := filepath.Join(dir, "out.xml")
	boom := errors.New("write boom")
	err := writeAtomic(out, func(w io.Writer) error {
		_, _ = io.WriteString(w, "<partial")
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("want write boom, got %v", err)
	}
	if _, statErr := os.Stat(out); !os.IsNotExist(statErr) {
		t.Fatalf("destination must not exist after failed write, stat=%v", statErr)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.Contains(e.Name(), ".junitconv-") {
			t.Fatalf("temp file left behind after error: %s", e.Name())
		}
	}
}
