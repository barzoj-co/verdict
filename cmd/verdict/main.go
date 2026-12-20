package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/barzoj-co/verdict/internal/server"
	"github.com/barzoj-co/verdict/internal/store/postgres"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	cfg := postgres.Config{
		AdminDSN:         envOr("VERDICT_ADMIN_DATABASE_URL", envOr("DATABASE_URL", "")),
		AppDSN:           envOr("VERDICT_APP_DATABASE_URL", envOr("DATABASE_URL", "")),
		AppPassword:      os.Getenv("VERDICT_APP_PASSWORD"),
		MigratorPassword: os.Getenv("VERDICT_MIGRATOR_PASSWORD"),
	}
	if cfg.AdminDSN == "" || cfg.AppDSN == "" {
		log.Fatal("VERDICT_ADMIN_DATABASE_URL and VERDICT_APP_DATABASE_URL (or DATABASE_URL) are required")
	}

	store, err := postgres.Open(ctx, cfg)
	if err != nil {
		log.Fatalf("open store: %v", err)
	}
	defer store.Close()

	addr := envOr("VERDICT_HTTP_ADDR", ":8080")
	mux := server.NewMux(&server.PublicAPI{DB: store}, &server.OperatorAPI{})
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
