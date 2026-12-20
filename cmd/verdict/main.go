package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/barzoj-co/verdict/internal/auth"
	"github.com/barzoj-co/verdict/internal/ingest"
	"github.com/barzoj-co/verdict/internal/server"
	"github.com/barzoj-co/verdict/internal/service"
	"github.com/barzoj-co/verdict/internal/store/postgres"
)

func main() {
	bootstrapRoles := flag.Bool("bootstrap-roles", false, "create verdict_migrator/verdict_app and install required extensions (pg_trgm) using VERDICT_ADMIN_DATABASE_URL")
	healthcheck := flag.Bool("healthcheck", false, "probe local /healthz and exit 0 on success (container healthchecks)")
	flag.Parse()

	if *healthcheck {
		if err := runHealthcheck(); err != nil {
			fmt.Fprintf(os.Stderr, "healthcheck: %v\n", err)
			os.Exit(1)
		}
		os.Exit(0)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	mode, err := postgres.ParseMode(os.Getenv("VERDICT_MODE"))
	if err != nil {
		log.Fatal(err)
	}
	poolSettings, err := postgres.PoolSettingsFromEnv()
	if err != nil {
		log.Fatal(err)
	}
	cfg := postgres.Config{
		AdminDSN:              os.Getenv("VERDICT_ADMIN_DATABASE_URL"),
		MigratorDSN:           os.Getenv("VERDICT_MIGRATOR_DATABASE_URL"),
		AppDSN:                os.Getenv("VERDICT_APP_DATABASE_URL"),
		AppPassword:           os.Getenv("VERDICT_APP_PASSWORD"),
		MigratorPassword:      os.Getenv("VERDICT_MIGRATOR_PASSWORD"),
		BootstrapRoles:        *bootstrapRoles,
		Mode:                  mode,
		DefaultTenantSlug:     os.Getenv("VERDICT_DEFAULT_TENANT_SLUG"),
		PoolMaxConns:          poolSettings.MaxConns,
		PoolConnectTimeout:    poolSettings.ConnectTimeout,
		PoolStatementTimeout:  poolSettings.StatementTimeout,
		PoolMaxConnIdleTime:   poolSettings.MaxConnIdleTime,
		PoolMaxConnLifetime:   poolSettings.MaxConnLifetime,
		PoolHealthCheckPeriod: poolSettings.HealthCheckPeriod,
	}
	if cfg.AppDSN == "" || cfg.MigratorDSN == "" {
		log.Fatal("VERDICT_APP_DATABASE_URL and VERDICT_MIGRATOR_DATABASE_URL are required")
	}
	if cfg.BootstrapRoles && cfg.AdminDSN == "" {
		log.Fatal("VERDICT_ADMIN_DATABASE_URL is required with -bootstrap-roles")
	}
	if mode == postgres.ModeSingle && cfg.DefaultTenantSlug == "" {
		log.Fatal("VERDICT_DEFAULT_TENANT_SLUG is required when VERDICT_MODE=single")
	}

	operatorKey := os.Getenv("VERDICT_OPERATOR_KEY")
	if err := auth.ValidateOperatorKey(operatorKey); err != nil {
		log.Fatal(err)
	}

	store, err := postgres.Open(ctx, cfg)
	if err != nil {
		log.Fatalf("open store: %v", err)
	}
	defer store.Close()
	if store.DefaultAdminSecret != "" {
		log.Printf("single-mode initial admin token (shown once): %s", store.DefaultAdminSecret)
		store.DefaultAdminSecret = ""
	}

	authSvc := &service.AuthService{Store: store}
	catalogSvc := &service.CatalogService{Store: store}
	issueLinkSvc := &service.IssueLinkService{Store: store}
	searchSvc := &service.SearchService{Store: store}
	runSvc := &service.RunService{Store: store}
	public := &server.PublicAPI{
		DB: store, Auth: authSvc, Catalog: catalogSvc, IssueLinks: issueLinkSvc, Search: searchSvc, Runs: runSvc,
		IngestMaxBytes: ingestMaxBytesFromEnv(),
	}
	operator := &server.OperatorAPI{Auth: authSvc}

	addr := envOr("VERDICT_HTTP_ADDR", ":8080")
	mux := server.NewMuxWithAuth(public, operator, server.Options{
		OperatorKey: operatorKey,
		Tokens:      store,
	})
	srv := server.NewServer(addr, mux)

	go func() {
		log.Printf("verdict listening on %s", addr)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("listen: %v", err)
		}
	}()

	<-ctx.Done()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		slog.Error("http server shutdown", "err", err)
	}
}

func runHealthcheck() error {
	url := healthcheckURL(envOr("VERDICT_HTTP_ADDR", ":8080"))
	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get(url) //nolint:gosec // local loopback probe only
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("status %d", resp.StatusCode)
	}
	return nil
}

func healthcheckURL(addr string) string {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return "http://localhost:8080/healthz"
	}
	if host == "" {
		host = "localhost"
	} else if ip := net.ParseIP(host); ip != nil && ip.IsUnspecified() {
		host = "localhost"
	}
	return "http://" + net.JoinHostPort(host, port) + "/healthz"
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func ingestMaxBytesFromEnv() int64 {
	raw := strings.TrimSpace(os.Getenv("VERDICT_INGEST_MAX_BYTES"))
	if raw == "" {
		return ingest.DefaultMaxBytes
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n <= 0 {
		log.Printf("invalid VERDICT_INGEST_MAX_BYTES %q; using default %d", raw, ingest.DefaultMaxBytes)
		return ingest.DefaultMaxBytes
	}
	return n
}
