// Command panel-admin bootstraps an administrator in the PostgreSQL runtime.
// Credentials are read from the environment so they never appear in argv or
// command output. It is intended for isolated acceptance/bootstrap hosts.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/auth"
	"github.com/dapenginfo/server-panel-v4/internal/postgres"
)

func main() {
	dsn := strings.TrimSpace(os.Getenv("PANEL_DATABASE_URL"))
	username := strings.TrimSpace(os.Getenv("PANEL_ADMIN_USER"))
	password := os.Getenv("PANEL_ADMIN_PASSWORD")
	if dsn == "" || username == "" || password == "" {
		fatal(errors.New("PANEL_DATABASE_URL, PANEL_ADMIN_USER and PANEL_ADMIN_PASSWORD are required"))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	runtime, err := postgres.OpenRuntime(ctx, dsn, os.Getenv("PANEL_POSTGRES_SCHEMA_PATH"), false)
	if err != nil {
		fatal(err)
	}
	defer runtime.Close()
	service := auth.NewService(auth.NewPostgresStore(runtime.DB), 2*time.Hour)
	created, err := service.BootstrapAdmin(ctx, username, password)
	if err != nil {
		fatal(err)
	}
	if created {
		fmt.Println("admin bootstrapped")
	} else {
		fmt.Println("admin already exists")
	}
}

func fatal(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
	}
	os.Exit(1)
}
