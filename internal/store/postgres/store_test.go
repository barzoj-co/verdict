package postgres

import (
	"context"
	"testing"
)

func TestQuoteLiteral(t *testing.T) {
	t.Parallel()
	if got := quoteLiteral(`o'reilly`); got != `'o''reilly'` {
		t.Fatalf("quoteLiteral: got %q", got)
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
