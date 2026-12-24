package postgres

import (
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Explicit runtime pool defaults. Zero values on Config mean "use these".
const (
	DefaultPoolMaxConns          int32         = 16
	DefaultPoolConnectTimeout    time.Duration = 5 * time.Second
	DefaultPoolStatementTimeout  time.Duration = 30 * time.Second
	DefaultPoolMaxConnIdleTime   time.Duration = 5 * time.Minute
	DefaultPoolMaxConnLifetime   time.Duration = time.Hour
	DefaultPoolHealthCheckPeriod time.Duration = time.Minute
)

// PoolSettings are explicit pgx pool timeouts and sizing for the runtime app pool.
type PoolSettings struct {
	MaxConns          int32
	ConnectTimeout    time.Duration
	StatementTimeout  time.Duration
	MaxConnIdleTime   time.Duration
	MaxConnLifetime   time.Duration
	HealthCheckPeriod time.Duration
}

// DefaultPoolSettings returns the built-in runtime pool defaults.
func DefaultPoolSettings() PoolSettings {
	return PoolSettings{
		MaxConns:          DefaultPoolMaxConns,
		ConnectTimeout:    DefaultPoolConnectTimeout,
		StatementTimeout:  DefaultPoolStatementTimeout,
		MaxConnIdleTime:   DefaultPoolMaxConnIdleTime,
		MaxConnLifetime:   DefaultPoolMaxConnLifetime,
		HealthCheckPeriod: DefaultPoolHealthCheckPeriod,
	}
}

// ResolvePoolSettings merges cfg overrides onto defaults. Zero fields keep defaults.
func ResolvePoolSettings(cfg Config) PoolSettings {
	s := DefaultPoolSettings()
	if cfg.PoolMaxConns > 0 {
		s.MaxConns = cfg.PoolMaxConns
	}
	if cfg.PoolConnectTimeout > 0 {
		s.ConnectTimeout = cfg.PoolConnectTimeout
	}
	if cfg.PoolStatementTimeout > 0 {
		s.StatementTimeout = cfg.PoolStatementTimeout
	}
	if cfg.PoolMaxConnIdleTime > 0 {
		s.MaxConnIdleTime = cfg.PoolMaxConnIdleTime
	}
	if cfg.PoolMaxConnLifetime > 0 {
		s.MaxConnLifetime = cfg.PoolMaxConnLifetime
	}
	if cfg.PoolHealthCheckPeriod > 0 {
		s.HealthCheckPeriod = cfg.PoolHealthCheckPeriod
	}
	return s
}

// PoolSettingsFromEnv parses optional VERDICT_DB_* overrides.
// Empty values keep defaults. Invalid non-empty values return an error.
func PoolSettingsFromEnv() (PoolSettings, error) {
	s := DefaultPoolSettings()

	if raw := strings.TrimSpace(os.Getenv("VERDICT_DB_MAX_CONNS")); raw != "" {
		n, err := strconv.ParseInt(raw, 10, 32)
		if err != nil || n <= 0 {
			return PoolSettings{}, fmt.Errorf("postgres: invalid VERDICT_DB_MAX_CONNS %q (want positive integer)", raw)
		}
		s.MaxConns = int32(n)
	}
	if raw := strings.TrimSpace(os.Getenv("VERDICT_DB_CONNECT_TIMEOUT")); raw != "" {
		d, err := parsePositiveDuration(raw)
		if err != nil {
			return PoolSettings{}, fmt.Errorf("postgres: invalid VERDICT_DB_CONNECT_TIMEOUT %q: %w", raw, err)
		}
		s.ConnectTimeout = d
	}
	if raw := strings.TrimSpace(os.Getenv("VERDICT_DB_STATEMENT_TIMEOUT")); raw != "" {
		d, err := parsePositiveDuration(raw)
		if err != nil {
			return PoolSettings{}, fmt.Errorf("postgres: invalid VERDICT_DB_STATEMENT_TIMEOUT %q: %w", raw, err)
		}
		s.StatementTimeout = d
	}
	if raw := strings.TrimSpace(os.Getenv("VERDICT_DB_MAX_CONN_IDLE_TIME")); raw != "" {
		d, err := parsePositiveDuration(raw)
		if err != nil {
			return PoolSettings{}, fmt.Errorf("postgres: invalid VERDICT_DB_MAX_CONN_IDLE_TIME %q: %w", raw, err)
		}
		s.MaxConnIdleTime = d
	}
	if raw := strings.TrimSpace(os.Getenv("VERDICT_DB_MAX_CONN_LIFETIME")); raw != "" {
		d, err := parsePositiveDuration(raw)
		if err != nil {
			return PoolSettings{}, fmt.Errorf("postgres: invalid VERDICT_DB_MAX_CONN_LIFETIME %q: %w", raw, err)
		}
		s.MaxConnLifetime = d
	}
	if raw := strings.TrimSpace(os.Getenv("VERDICT_DB_HEALTH_CHECK_PERIOD")); raw != "" {
		d, err := parsePositiveDuration(raw)
		if err != nil {
			return PoolSettings{}, fmt.Errorf("postgres: invalid VERDICT_DB_HEALTH_CHECK_PERIOD %q: %w", raw, err)
		}
		s.HealthCheckPeriod = d
	}
	return s, nil
}

func parsePositiveDuration(raw string) (time.Duration, error) {
	// Accept Go durations ("5s", "30s") or plain positive seconds ("5", "30").
	if d, err := time.ParseDuration(raw); err == nil {
		if d <= 0 {
			return 0, fmt.Errorf("must be positive")
		}
		return d, nil
	}
	secs, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		return 0, fmt.Errorf("want Go duration (e.g. 5s) or positive seconds")
	}
	if math.IsNaN(secs) || math.IsInf(secs, 0) || secs <= 0 {
		return 0, fmt.Errorf("want Go duration (e.g. 5s) or positive seconds")
	}
	// Reject values that overflow time.Duration when converted from seconds.
	maxSecs := float64(math.MaxInt64) / float64(time.Second)
	if secs > maxSecs {
		return 0, fmt.Errorf("want Go duration (e.g. 5s) or positive seconds")
	}
	d := time.Duration(secs * float64(time.Second))
	// Also rejects truncating-to-zero floats (e.g. 1e-10).
	if d <= 0 {
		return 0, fmt.Errorf("want Go duration (e.g. 5s) or positive seconds")
	}
	return d, nil
}

// buildAppPoolConfig parses AppDSN and applies explicit pool settings.
func buildAppPoolConfig(appDSN string, settings PoolSettings) (*pgxpool.Config, error) {
	pc, err := pgxpool.ParseConfig(appDSN)
	if err != nil {
		return nil, fmt.Errorf("postgres: parse app DSN: %w", err)
	}
	pc.MaxConns = settings.MaxConns
	pc.MaxConnIdleTime = settings.MaxConnIdleTime
	pc.MaxConnLifetime = settings.MaxConnLifetime
	pc.HealthCheckPeriod = settings.HealthCheckPeriod
	pc.ConnConfig.ConnectTimeout = settings.ConnectTimeout
	if pc.ConnConfig.RuntimeParams == nil {
		pc.ConnConfig.RuntimeParams = make(map[string]string)
	}
	// PostgreSQL accepts interval-style GUC values such as "30s".
	pc.ConnConfig.RuntimeParams["statement_timeout"] = formatPGInterval(settings.StatementTimeout)
	return pc, nil
}

func formatPGInterval(d time.Duration) string {
	if d < time.Millisecond {
		ms := d.Milliseconds()
		if ms < 1 {
			ms = 1
		}
		return strconv.FormatInt(ms, 10) + "ms"
	}
	if d%time.Second == 0 {
		return strconv.FormatInt(int64(d/time.Second), 10) + "s"
	}
	return strconv.FormatInt(d.Milliseconds(), 10) + "ms"
}
