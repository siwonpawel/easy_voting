// Command server runs the Eurovision Easy Voting backend: a small HTTP service
// storing voting submissions in PostgreSQL, configured entirely via env vars.
package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"time"

	"eurovision-voting/backend/internal/api"
	"eurovision-voting/backend/internal/store"
)

func main() {
	addr := envOr("ADDR", ":8080")
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		log.Fatal("DATABASE_URL is required (e.g. postgres://user:pass@host:5432/dbname?sslmode=disable)")
	}
	origins := api.ParseOrigins(os.Getenv("ALLOWED_ORIGINS"))
	staticDir := os.Getenv("STATIC_DIR")
	publicBaseURL := os.Getenv("PUBLIC_BASE_URL")
	dashboardUser := os.Getenv("DASHBOARD_USER")
	dashboardPass := os.Getenv("DASHBOARD_PASS")
	if dashboardUser == "" || dashboardPass == "" {
		log.Printf("dashboard disabled (set DASHBOARD_USER and DASHBOARD_PASS to enable /dashboard)")
	} else {
		log.Printf("dashboard enabled at /dashboard (basic auth)")
	}

	ctx := context.Background()
	// The DB may still be booting on a home server: retry for a while.
	st, err := store.NewPostgresStore(ctx, dsn, 15, 2*time.Second)
	if err != nil {
		log.Fatalf("database: %v", err)
	}
	defer st.Close()

	srv := api.New(st, api.Config{
		AllowedOrigins: origins,
		StaticDir:      staticDir,
		DashboardUser:  dashboardUser,
		DashboardPass:  dashboardPass,
		PublicBaseURL:  publicBaseURL,
	})
	httpServer := &http.Server{
		Addr:              addr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
	}

	log.Printf("eurovision voting backend listening on %s", addr)
	if len(origins) > 0 {
		log.Printf("CORS allowed origins: %v", origins)
	}
	if staticDir != "" {
		log.Printf("serving static files from %s", staticDir)
	}
	if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatalf("server: %v", err)
	}
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
