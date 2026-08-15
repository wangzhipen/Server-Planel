// panel starts the isolated V4 server-rendered control plane.
package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/auth"
	"github.com/dapenginfo/server-panel-v4/internal/credentials"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/migration"
	"github.com/dapenginfo/server-panel-v4/internal/web"
)

func main() {
	databasePath := env("PANEL_V4_DB_PATH", filepath.Join("data", "v4-panel.db"))
	staticDir := env("PANEL_V4_STATIC_DIR", filepath.Join("web", "static"))
	if err := web.ValidateStaticDir(staticDir); err != nil {
		log.Fatalf("configure static assets: %v", err)
	}
	migrations, err := migration.Open(databasePath)
	if err != nil {
		log.Fatalf("open V4 storage: %v", err)
	}
	defer migrations.Close()
	if source := os.Getenv("PANEL_V3_DB_PATH"); source != "" {
		result, err := migrations.MigrateV3(context.Background(), source)
		if err != nil {
			log.Fatalf("migrate V3 database: %v", err)
		}
		if result.Migrated {
			log.Printf("V3 core migration completed: users=%d credentials=%d hosts=%d access=%d", result.Users, result.Credentials, result.Hosts, result.Assignments)
		}
	}
	credentialResolver, err := credentials.NewResolver(credentials.NewSQLiteRepository(migrations.Database()), os.Getenv("PANEL_CREDENTIAL_ENCRYPTION_KEY"))
	if err != nil {
		log.Fatalf("configure credential resolver: %v", err)
	}
	services := web.Services{Auth: auth.NewService(auth.NewSQLiteStore(migrations.Database()), 2*time.Hour), Credentials: credentialResolver, Hosts: hosts.NewSQLiteAccessResolver(migrations.Database()), StaticDir: staticDir, SecureCookies: secureCookies()}
	address := env("PANEL_V4_BIND", "127.0.0.1:8084")
	server := &http.Server{Addr: address, Handler: web.NewServer(services), ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second}
	log.Printf("V4 Phase 1 panel listening on %s", address)
	log.Fatal(server.ListenAndServe())
}
func secureCookies() bool {
	if os.Getenv("PANEL_V4_INSECURE_COOKIES") != "1" {
		return true
	}
	if os.Getenv("PANEL_V4_ENV") != "development" {
		log.Fatal("PANEL_V4_INSECURE_COOKIES=1 is allowed only when PANEL_V4_ENV=development")
	}
	log.Print("development-only insecure session cookies enabled")
	return false
}
func env(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}
