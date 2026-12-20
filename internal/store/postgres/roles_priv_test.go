package postgres

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

type fakePrivRow struct {
	vals []any
	err  error
}

func (r fakePrivRow) Scan(dest ...any) error {
	if r.err != nil {
		return r.err
	}
	if len(dest) != len(r.vals) {
		return errors.New("fakePrivRow: dest/vals length mismatch")
	}
	for i := range dest {
		switch d := dest[i].(type) {
		case *bool:
			v, ok := r.vals[i].(bool)
			if !ok {
				return errors.New("fakePrivRow: expected bool")
			}
			*d = v
		default:
			return errors.New("fakePrivRow: unsupported dest type")
		}
	}
	return nil
}

type fakePrivDB struct {
	execErr   error
	queryRows []fakePrivRow
	queryIdx  int
}

func (d *fakePrivDB) Exec(_ context.Context, _ string, _ ...any) (pgconn.CommandTag, error) {
	if d.execErr != nil {
		return pgconn.CommandTag{}, d.execErr
	}
	return pgconn.NewCommandTag("GRANT"), nil
}

func (d *fakePrivDB) QueryRow(_ context.Context, _ string, _ ...any) pgx.Row {
	if d.queryIdx >= len(d.queryRows) {
		return fakePrivRow{err: errors.New("fakePrivDB: unexpected QueryRow")}
	}
	row := d.queryRows[d.queryIdx]
	d.queryIdx++
	return row
}

func privDenied() error {
	return &pgconn.PgError{Code: "42501", Message: "permission denied"}
}

func TestIsInsufficientPrivilege(t *testing.T) {
	t.Parallel()
	if !isInsufficientPrivilege(privDenied()) {
		t.Fatal("expected 42501 to match")
	}
	if isInsufficientPrivilege(errors.New("other")) {
		t.Fatal("expected non-42501 to miss")
	}
	if isInsufficientPrivilege(nil) {
		t.Fatal("expected nil to miss")
	}
}

func TestGrantConnectOrOK(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	t.Run("grant succeeds", func(t *testing.T) {
		db := &fakePrivDB{queryRows: []fakePrivRow{{vals: []any{true}}}}
		if err := grantConnectOrOK(ctx, db, "verdict", "verdict_app"); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("grant warns but connect missing", func(t *testing.T) {
		db := &fakePrivDB{queryRows: []fakePrivRow{{vals: []any{false}}}}
		if err := grantConnectOrOK(ctx, db, "verdict", "verdict_app"); err == nil {
			t.Fatal("expected error when CONNECT is still missing")
		}
	})

	t.Run("42501 but connect already present", func(t *testing.T) {
		db := &fakePrivDB{
			execErr:   privDenied(),
			queryRows: []fakePrivRow{{vals: []any{true}}},
		}
		if err := grantConnectOrOK(ctx, db, "verdict", "verdict_app"); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("42501 and connect missing", func(t *testing.T) {
		db := &fakePrivDB{
			execErr:   privDenied(),
			queryRows: []fakePrivRow{{vals: []any{false}}},
		}
		err := grantConnectOrOK(ctx, db, "verdict", "verdict_app")
		if err == nil {
			t.Fatal("expected error")
		}
		if !strings.Contains(err.Error(), "database ownership") {
			t.Fatalf("error: %v", err)
		}
	})

	t.Run("non-privilege error", func(t *testing.T) {
		db := &fakePrivDB{execErr: errors.New("boom")}
		if err := grantConnectOrOK(ctx, db, "verdict", "verdict_app"); err == nil {
			t.Fatal("expected error")
		}
	})
}

func TestGrantSchemaOrOK(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	t.Run("grant succeeds", func(t *testing.T) {
		db := &fakePrivDB{queryRows: []fakePrivRow{
			{vals: []any{true}},
			{vals: []any{true}},
		}}
		if err := grantSchemaOrOK(ctx, db, "verdict_auth", true); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("grant warns but create missing", func(t *testing.T) {
		db := &fakePrivDB{queryRows: []fakePrivRow{
			{vals: []any{true}},
			{vals: []any{false}},
		}}
		if err := grantSchemaOrOK(ctx, db, "verdict_migrator", true); err == nil {
			t.Fatal("expected error when CREATE is still missing")
		}
	})

	t.Run("42501 usage+create already present", func(t *testing.T) {
		db := &fakePrivDB{
			execErr: privDenied(),
			queryRows: []fakePrivRow{
				{vals: []any{true}},
				{vals: []any{true}},
			},
		}
		if err := grantSchemaOrOK(ctx, db, "verdict_auth", true); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("42501 usage only when create not required", func(t *testing.T) {
		db := &fakePrivDB{
			execErr:   privDenied(),
			queryRows: []fakePrivRow{{vals: []any{true}}},
		}
		if err := grantSchemaOrOK(ctx, db, "verdict_app", false); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("42501 missing usage", func(t *testing.T) {
		db := &fakePrivDB{
			execErr:   privDenied(),
			queryRows: []fakePrivRow{{vals: []any{false}}},
		}
		err := grantSchemaOrOK(ctx, db, "verdict_app", false)
		if err == nil {
			t.Fatal("expected error")
		}
		if !strings.Contains(err.Error(), "schema public ownership") {
			t.Fatalf("error: %v", err)
		}
	})

	t.Run("42501 missing create when required", func(t *testing.T) {
		db := &fakePrivDB{
			execErr: privDenied(),
			queryRows: []fakePrivRow{
				{vals: []any{true}},
				{vals: []any{false}},
			},
		}
		if err := grantSchemaOrOK(ctx, db, "verdict_migrator", true); err == nil {
			t.Fatal("expected error")
		}
	})
}

func TestRevokeSchemaCreateOrOK(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	t.Run("revoke succeeds", func(t *testing.T) {
		db := &fakePrivDB{queryRows: []fakePrivRow{{vals: []any{false}}}}
		if err := revokeSchemaCreateOrOK(ctx, db, "verdict_auth"); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("revoke warns but create still present", func(t *testing.T) {
		db := &fakePrivDB{queryRows: []fakePrivRow{{vals: []any{true}}}}
		if err := revokeSchemaCreateOrOK(ctx, db, "verdict_auth"); err == nil {
			t.Fatal("expected error when CREATE is still present")
		}
	})

	t.Run("42501 but create already absent", func(t *testing.T) {
		db := &fakePrivDB{
			execErr:   privDenied(),
			queryRows: []fakePrivRow{{vals: []any{false}}},
		}
		if err := revokeSchemaCreateOrOK(ctx, db, "verdict_auth"); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("42501 and create still present", func(t *testing.T) {
		db := &fakePrivDB{
			execErr:   privDenied(),
			queryRows: []fakePrivRow{{vals: []any{true}}},
		}
		err := revokeSchemaCreateOrOK(ctx, db, "verdict_auth")
		if err == nil {
			t.Fatal("expected error")
		}
		if !strings.Contains(err.Error(), "schema public ownership") {
			t.Fatalf("error: %v", err)
		}
	})
}

func TestGrantRoleMembershipOrOK(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	t.Run("grant succeeds", func(t *testing.T) {
		db := &fakePrivDB{queryRows: []fakePrivRow{{vals: []any{true}}}}
		if err := grantRoleMembershipOrOK(ctx, db, "verdict_migrator", "verdict_auth"); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("42501 but membership already present", func(t *testing.T) {
		db := &fakePrivDB{
			execErr:   privDenied(),
			queryRows: []fakePrivRow{{vals: []any{true}}},
		}
		if err := grantRoleMembershipOrOK(ctx, db, "verdict_migrator", "verdict_auth"); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("42501 and membership missing", func(t *testing.T) {
		db := &fakePrivDB{
			execErr:   privDenied(),
			queryRows: []fakePrivRow{{vals: []any{false}}},
		}
		err := grantRoleMembershipOrOK(ctx, db, "verdict_migrator", "verdict_auth")
		if err == nil {
			t.Fatal("expected error")
		}
		if !strings.Contains(err.Error(), "role admin option") {
			t.Fatalf("error: %v", err)
		}
	})
}
