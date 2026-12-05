// Command server runs the Easy Voting backend: a small HTTP service
// storing voting submissions in PostgreSQL, configured entirely via env vars.
//
//	ADDR             listen address (":8080")
//	DATABASE_URL     PostgreSQL DSN (required)
//	ALLOWED_ORIGINS  comma-separated CORS origins, or "*"
//	STATIC_DIR       serve the SPA from this directory at "/"
//	PUBLIC_BASE_URL  base URL for the generated short links
//	ADMIN_USERS      accounts allowed into the /admin catalog editor
//	APP_TIMEZONE     IANA zone (e.g. "Europe/Warsaw") the organizer-entered
//	                 dates are read in and the pages show them in; empty
//	                 keeps the process zone, i.e. UTC in the deployed image
package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"strings"
	"time"
	// The zone database is embedded in the binary: the deployed image is a
	// bare alpine without /usr/share/zoneinfo, so APP_TIMEZONE names must
	// resolve without it.
	_ "time/tzdata"

	"github.com/jackc/pgx/v5/pgxpool"

	"easy-voting/backend/internal/api"
	"easy-voting/backend/internal/store"
)

// version is the release version, injected at build time from the repository's
// VERSION file:
//
//	go build -ldflags "-X main.version=$(cat VERSION)" ./cmd/server
//
// Untouched by a plain `go build`/`go run`, it stays "dev"; the value is
// reported on /healthz.
var version = "dev"

func main() {
	addr := envOr("ADDR", ":8080")
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		log.Fatal("DATABASE_URL is required (e.g. postgres://user:pass@host:5432/dbname?sslmode=disable)")
	}
	location := appLocation(os.Getenv("APP_TIMEZONE"))
	effectiveZone := time.Local
	if location != nil {
		effectiveZone = location
	}
	origins := api.ParseOrigins(os.Getenv("ALLOWED_ORIGINS"))
	adminUsers := api.ParseAdminUsers(os.Getenv("ADMIN_USERS"))
	staticDir := os.Getenv("STATIC_DIR")
	publicBaseURL := os.Getenv("PUBLIC_BASE_URL")

	ctx := context.Background()
	pool, err := openPool(ctx, dsn, 15, 2*time.Second)
	if err != nil {
		log.Fatalf("database: %v", err)
	}
	defer pool.Close()

	// Apply the embedded golang-migrate files before anything else uses
	// the schema; the pool above only proves the database is reachable.
	if err := store.Migrate(dsn); err != nil {
		log.Fatalf("migrate: %v", err)
	}

	st := store.New(pool)
	srv := api.New(st, api.Config{
		AllowedOrigins: origins,
		StaticDir:      staticDir,
		PublicBaseURL:  publicBaseURL,
		// The same store serves the Eurovision reference data imported by
		// cmd/escimport (empty tables simply answer with no hits).
		ESCStore: st,
		// Who may edit the catalog in /admin. Empty keeps the panel at 404.
		AdminUsers: adminUsers,
		Version:    version,
		// Nil = time.Local, i.e. the zone the process runs in.
		Location: location,
	})
	httpServer := &http.Server{
		Addr:              addr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
	}

	log.Printf("easy voting backend %s listening on %s", version, addr)
	log.Printf("app timezone: %s (%s)", effectiveZone, time.Now().In(effectiveZone).Format("MST"))
	if len(origins) > 0 {
		log.Printf("CORS allowed origins: %v", origins)
	}
	if len(adminUsers) > 0 {
		log.Printf("admin panel enabled for: %v", adminUsers)
	}
	if staticDir != "" {
		log.Printf("serving static files from %s", staticDir)
	}
	if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatalf("server: %v", err)
	}
}

// appLocation resolves APP_TIMEZONE to the zone the API reads and renders
// organizer-entered times in. Empty (or blank) returns nil, which the api
// package treats as time.Local — the behaviour the server had before the
// variable existed, so an unset variable changes nothing. A name the embedded
// zone database does not know stops the boot instead of silently writing every
// date in UTC.
func appLocation(name string) *time.Location {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil
	}
	loc, err := time.LoadLocation(name)
	if err != nil {
		log.Fatalf("APP_TIMEZONE: %q is not an IANA timezone name (expected e.g. Europe/Warsaw): %v", name, err)
	}
	return loc
}

// openPool waits for the database to accept connections (home servers may
// start the app before the DB is up), retrying up to attempts times with
// the given pause between attempts.
func openPool(ctx context.Context, dsn string, attempts int, pause time.Duration) (*pgxpool.Pool, error) {
	if attempts < 1 {
		attempts = 1
	}
	var lastErr error
	for i := 1; i <= attempts; i++ {
		pool, err := pgxpool.New(ctx, dsn)
		if err == nil {
			err = pool.Ping(ctx)
			if err == nil {
				return pool, nil
			}
			pool.Close()
		}
		lastErr = err
		if i == attempts {
			break
		}
		log.Printf("database not ready (%v), retrying in %s (attempt %d/%d)", lastErr, pause, i, attempts)
		select {
		case <-time.After(pause):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return nil, lastErr
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
