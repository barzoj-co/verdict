package main

import (
	"context"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/barzoj-co/verdict/internal/server"
	"github.com/barzoj-co/verdict/internal/service"
	"github.com/barzoj-co/verdict/internal/store/postgres"
)

func main() {
	bootstrapRoles := flag.Bool("bootstrap-roles", false, "create verdict_migrator/verdict_app and install required extensions (pg_trgm) using VERDICT_ADMIN_DATABASE_URL")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	mode, err := postgres.ParseMode(os.Getenv("VERDICT_MODE"))
	if err != nil {
		log.Fatal(err)
	}
	cfg := postgres.Config{
		AdminDSN:          os.Getenv("VERDICT_ADMIN_DATABASE_URL"),
		MigratorDSN:       os.Getenv("VERDICT_MIGRATOR_DATABASE_URL"),
		AppDSN:            os.Getenv("VERDICT_APP_DATABASE_URL"),
		AppPassword:       os.Getenv("VERDICT_APP_PASSWORD"),
		MigratorPassword:  os.Getenv("VERDICT_MIGRATOR_PASSWORD"),
		BootstrapRoles:    *bootstrapRoles,
		Mode:              mode,
		DefaultTenantSlug: os.Getenv("VERDICT_DEFAULT_TENANT_SLUG"),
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
	if operatorKey == "" {
		log.Fatal("VERDICT_OPERATOR_KEY is required")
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
	public := &server.PublicAPI{DB: store, Auth: authSvc, Catalog: catalogSvc, IssueLinks: issueLinkSvc, Search: searchSvc}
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
	_ = srv.Shutdown(shutdownCtx)
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
