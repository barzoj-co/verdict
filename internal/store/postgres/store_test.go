package postgres

import (
	"context"
	"testing"

	"github.com/google/uuid"
)

func TestQuoteLiteral(t *testing.T) {
	t.Parallel()
	if got := quoteLiteral(`o'reilly`); got != `'o''reilly'` {
		t.Fatalf("quoteLiteral: got %q", got)
	}
}

func TestParseMode(t *testing.T) {
	t.Parallel()
	cases := map[string]Mode{
		"":         ModeMulti,
		"multi":    ModeMulti,
		"MULTI":    ModeMulti,
		"single":   ModeSingle,
		"Single":   ModeSingle,
		" single ": ModeSingle,
	}
	for in, want := range cases {
		got, err := ParseMode(in)
		if err != nil {
			t.Fatalf("ParseMode(%q): unexpected error: %v", in, err)
		}
		if got != want {
			t.Fatalf("ParseMode(%q)=%q want %q", in, got, want)
		}
	}
}

func TestParseModeInvalid(t *testing.T) {
	t.Parallel()
	for _, in := range []string{"other", "dual", "1", "multi-tenant"} {
		got, err := ParseMode(in)
		if err == nil {
			t.Fatalf("ParseMode(%q): expected error, got %q", in, got)
		}
		if got != "" {
			t.Fatalf("ParseMode(%q): expected empty mode on error, got %q", in, got)
		}
	}
}

func TestDefaultTenantIDStable(t *testing.T) {
	t.Parallel()
	a := DefaultTenantID("default")
	b := DefaultTenantID("default")
	c := DefaultTenantID("other")
	if a != b {
		t.Fatal("DefaultTenantID must be stable for the same slug")
	}
	if a == c {
		t.Fatal("different slugs must not collide")
	}
	if a == uuid.Nil {
		t.Fatal("unexpected nil uuid")
	}
}

func TestEnsureDefaultTenantMultiNoop(t *testing.T) {
	t.Parallel()
	s := &Store{}
	id, err := s.EnsureDefaultTenant(context.Background(), ModeMulti, "default")
	if err != nil {
		t.Fatal(err)
	}
	if id != uuid.Nil {
		t.Fatalf("expected nil id in multi mode, got %s", id)
	}
}

func TestEnsureDefaultTenantRequiresSlug(t *testing.T) {
	t.Parallel()
	s := &Store{pool: nil}
	if _, err := s.EnsureDefaultTenant(context.Background(), ModeSingle, ""); err == nil {
		t.Fatal("expected error for empty slug")
	}
	if _, err := s.EnsureDefaultTenant(context.Background(), ModeSingle, "default"); err == nil {
		t.Fatal("expected error for nil pool")
	}
}

func TestDatabaseName(t *testing.T) {
	t.Parallel()
	name, err := databaseName("postgres://verdict_app:secret@localhost:5432/verdict?sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	if name != "verdict" {
		t.Fatalf("database name: got %q", name)
	}
}

func TestPasswordFromDSN(t *testing.T) {
	t.Parallel()
	if got := passwordFromDSN("postgres://verdict_app:s3cret@localhost:5432/verdict"); got != "s3cret" {
		t.Fatalf("passwordFromDSN: got %q", got)
	}
}

func TestNilStoreGuards(t *testing.T) {
	t.Parallel()
	var s *Store
	s.Close()
	if err := s.Ping(context.Background()); err == nil {
		t.Fatal("expected ping error on nil store")
	}
	s = &Store{}
	if err := s.Ping(context.Background()); err == nil {
		t.Fatal("expected ping error on empty store")
	}
}

func TestReadyzNilDBPath(t *testing.T) {
	// Covered in server tests; keep store Open failure path here.
	t.Parallel()
	_, err := Open(context.Background(), Config{
		MigratorDSN: "postgres://verdict_migrator:x@127.0.0.1:1/nope?sslmode=disable",
		AppDSN:      "postgres://verdict_app:x@127.0.0.1:1/nope?sslmode=disable",
	})
	if err == nil {
		t.Fatal("expected open failure against closed port")
	}
}
