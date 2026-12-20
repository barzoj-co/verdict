package postgres

import (
	"testing"
	"time"
)

func TestDefaultPoolSettings(t *testing.T) {
	t.Parallel()
	s := DefaultPoolSettings()
	if s.MaxConns != DefaultPoolMaxConns {
		t.Fatalf("MaxConns: got %d want %d", s.MaxConns, DefaultPoolMaxConns)
	}
	if s.ConnectTimeout != DefaultPoolConnectTimeout {
		t.Fatalf("ConnectTimeout: got %v want %v", s.ConnectTimeout, DefaultPoolConnectTimeout)
	}
	if s.StatementTimeout != DefaultPoolStatementTimeout {
		t.Fatalf("StatementTimeout: got %v want %v", s.StatementTimeout, DefaultPoolStatementTimeout)
	}
	if s.MaxConnIdleTime != DefaultPoolMaxConnIdleTime {
		t.Fatalf("MaxConnIdleTime: got %v want %v", s.MaxConnIdleTime, DefaultPoolMaxConnIdleTime)
	}
	if s.MaxConnLifetime != DefaultPoolMaxConnLifetime {
		t.Fatalf("MaxConnLifetime: got %v want %v", s.MaxConnLifetime, DefaultPoolMaxConnLifetime)
	}
	if s.HealthCheckPeriod != DefaultPoolHealthCheckPeriod {
		t.Fatalf("HealthCheckPeriod: got %v want %v", s.HealthCheckPeriod, DefaultPoolHealthCheckPeriod)
	}
}

func TestResolvePoolSettingsOverrides(t *testing.T) {
	t.Parallel()
	s := ResolvePoolSettings(Config{
		PoolMaxConns:          8,
		PoolConnectTimeout:    2 * time.Second,
		PoolStatementTimeout:  15 * time.Second,
		PoolMaxConnIdleTime:   time.Minute,
		PoolMaxConnLifetime:   30 * time.Minute,
		PoolHealthCheckPeriod: 10 * time.Second,
	})
	if s.MaxConns != 8 || s.ConnectTimeout != 2*time.Second || s.StatementTimeout != 15*time.Second {
		t.Fatalf("unexpected overrides: %+v", s)
	}
	if s.MaxConnIdleTime != time.Minute || s.MaxConnLifetime != 30*time.Minute || s.HealthCheckPeriod != 10*time.Second {
		t.Fatalf("unexpected idle/lifetime/health: %+v", s)
	}
	// Zero fields keep defaults.
	partial := ResolvePoolSettings(Config{PoolMaxConns: 4})
	if partial.MaxConns != 4 || partial.ConnectTimeout != DefaultPoolConnectTimeout {
		t.Fatalf("partial resolve: %+v", partial)
	}
}

func TestPoolSettingsFromEnvDefaults(t *testing.T) {
	t.Setenv("VERDICT_DB_MAX_CONNS", "")
	t.Setenv("VERDICT_DB_CONNECT_TIMEOUT", "")
	t.Setenv("VERDICT_DB_STATEMENT_TIMEOUT", "")
	t.Setenv("VERDICT_DB_MAX_CONN_IDLE_TIME", "")
	t.Setenv("VERDICT_DB_MAX_CONN_LIFETIME", "")
	t.Setenv("VERDICT_DB_HEALTH_CHECK_PERIOD", "")

	s, err := PoolSettingsFromEnv()
	if err != nil {
		t.Fatal(err)
	}
	want := DefaultPoolSettings()
	if s != want {
		t.Fatalf("got %+v want %+v", s, want)
	}
}

func TestPoolSettingsFromEnvOverrides(t *testing.T) {
	t.Setenv("VERDICT_DB_MAX_CONNS", "32")
	t.Setenv("VERDICT_DB_CONNECT_TIMEOUT", "3s")
	t.Setenv("VERDICT_DB_STATEMENT_TIMEOUT", "45")
	t.Setenv("VERDICT_DB_MAX_CONN_IDLE_TIME", "2m")
	t.Setenv("VERDICT_DB_MAX_CONN_LIFETIME", "90m")
	t.Setenv("VERDICT_DB_HEALTH_CHECK_PERIOD", "30s")

	s, err := PoolSettingsFromEnv()
	if err != nil {
		t.Fatal(err)
	}
	if s.MaxConns != 32 {
		t.Fatalf("MaxConns: got %d", s.MaxConns)
	}
	if s.ConnectTimeout != 3*time.Second {
		t.Fatalf("ConnectTimeout: got %v", s.ConnectTimeout)
	}
	if s.StatementTimeout != 45*time.Second {
		t.Fatalf("StatementTimeout: got %v", s.StatementTimeout)
	}
	if s.MaxConnIdleTime != 2*time.Minute {
		t.Fatalf("MaxConnIdleTime: got %v", s.MaxConnIdleTime)
	}
	if s.MaxConnLifetime != 90*time.Minute {
		t.Fatalf("MaxConnLifetime: got %v", s.MaxConnLifetime)
	}
	if s.HealthCheckPeriod != 30*time.Second {
		t.Fatalf("HealthCheckPeriod: got %v", s.HealthCheckPeriod)
	}
}

func TestPoolSettingsFromEnvInvalid(t *testing.T) {
	cases := []struct {
		key, val string
	}{
		{"VERDICT_DB_MAX_CONNS", "0"},
		{"VERDICT_DB_MAX_CONNS", "-1"},
		{"VERDICT_DB_MAX_CONNS", "abc"},
		{"VERDICT_DB_CONNECT_TIMEOUT", "0"},
		{"VERDICT_DB_CONNECT_TIMEOUT", "-5s"},
		{"VERDICT_DB_CONNECT_TIMEOUT", "nope"},
		{"VERDICT_DB_CONNECT_TIMEOUT", "NaN"},
		{"VERDICT_DB_CONNECT_TIMEOUT", "Inf"},
		{"VERDICT_DB_CONNECT_TIMEOUT", "1e20"},
		{"VERDICT_DB_CONNECT_TIMEOUT", "1e-10"},
		{"VERDICT_DB_STATEMENT_TIMEOUT", "0s"},
		{"VERDICT_DB_STATEMENT_TIMEOUT", "NaN"},
		{"VERDICT_DB_STATEMENT_TIMEOUT", "+Inf"},
		{"VERDICT_DB_STATEMENT_TIMEOUT", "1e20"},
		{"VERDICT_DB_STATEMENT_TIMEOUT", "1e-10"},
		{"VERDICT_DB_MAX_CONN_IDLE_TIME", "bogus"},
		{"VERDICT_DB_MAX_CONN_LIFETIME", "0"},
		{"VERDICT_DB_HEALTH_CHECK_PERIOD", "xyz"},
	}
	for _, tc := range cases {
		t.Run(tc.key+"="+tc.val, func(t *testing.T) {
			// Clear all pool env keys, then set one invalid value.
			for _, k := range []string{
				"VERDICT_DB_MAX_CONNS",
				"VERDICT_DB_CONNECT_TIMEOUT",
				"VERDICT_DB_STATEMENT_TIMEOUT",
				"VERDICT_DB_MAX_CONN_IDLE_TIME",
				"VERDICT_DB_MAX_CONN_LIFETIME",
				"VERDICT_DB_HEALTH_CHECK_PERIOD",
			} {
				t.Setenv(k, "")
			}
			t.Setenv(tc.key, tc.val)
			if _, err := PoolSettingsFromEnv(); err == nil {
				t.Fatal("expected error")
			}
		})
	}
}

func TestBuildAppPoolConfig(t *testing.T) {
	t.Parallel()
	settings := DefaultPoolSettings()
	settings.MaxConns = 7
	settings.ConnectTimeout = 4 * time.Second
	settings.StatementTimeout = 12 * time.Second

	pc, err := buildAppPoolConfig(
		"postgres://verdict_app:secret@localhost:5432/verdict?sslmode=disable",
		settings,
	)
	if err != nil {
		t.Fatal(err)
	}
	if pc.MaxConns != 7 {
		t.Fatalf("MaxConns: got %d", pc.MaxConns)
	}
	if pc.ConnConfig.ConnectTimeout != 4*time.Second {
		t.Fatalf("ConnectTimeout: got %v", pc.ConnConfig.ConnectTimeout)
	}
	if got := pc.ConnConfig.RuntimeParams["statement_timeout"]; got != "12s" {
		t.Fatalf("statement_timeout: got %q", got)
	}
	if pc.MaxConnIdleTime != DefaultPoolMaxConnIdleTime {
		t.Fatalf("MaxConnIdleTime: got %v", pc.MaxConnIdleTime)
	}
	if pc.MaxConnLifetime != DefaultPoolMaxConnLifetime {
		t.Fatalf("MaxConnLifetime: got %v", pc.MaxConnLifetime)
	}
	if pc.HealthCheckPeriod != DefaultPoolHealthCheckPeriod {
		t.Fatalf("HealthCheckPeriod: got %v", pc.HealthCheckPeriod)
	}
}

func TestBuildAppPoolConfigBadDSN(t *testing.T) {
	t.Parallel()
	if _, err := buildAppPoolConfig("://bad", DefaultPoolSettings()); err == nil {
		t.Fatal("expected parse error")
	}
}

func TestFormatPGInterval(t *testing.T) {
	t.Parallel()
	cases := map[time.Duration]string{
		30 * time.Second:        "30s",
		1500 * time.Millisecond: "1500ms",
		time.Millisecond:        "1ms",
	}
	for in, want := range cases {
		if got := formatPGInterval(in); got != want {
			t.Fatalf("formatPGInterval(%v)=%q want %q", in, got, want)
		}
	}
}

func TestParsePositiveDuration(t *testing.T) {
	t.Parallel()
	ok := map[string]time.Duration{
		"5s":  5 * time.Second,
		"5":   5 * time.Second,
		"1.5": 1500 * time.Millisecond,
		"2m":  2 * time.Minute,
	}
	for raw, want := range ok {
		got, err := parsePositiveDuration(raw)
		if err != nil || got != want {
			t.Fatalf("parsePositiveDuration(%q)=%v err=%v want %v", raw, got, err, want)
		}
	}
	for _, raw := range []string{"", "0", "-1s", "abc", "0s", "NaN", "Inf", "+Inf", "-Inf", "1e20", "1e-10"} {
		if _, err := parsePositiveDuration(raw); err == nil {
			t.Fatalf("parsePositiveDuration(%q): expected error", raw)
		}
	}
}
