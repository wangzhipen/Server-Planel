package postgres

import (
	"errors"
	"testing"
)

func TestValidateDSNRequiresLocalNonSuperuserRuntime(t *testing.T) {
	if err := ValidateDSN("postgresql://panel_user:secret@127.0.0.1:5432/server_panel", PoolOptions{}); err != nil {
		t.Fatalf("local runtime rejected: %v", err)
	}
	if !errors.Is(ValidateDSN("postgresql://postgres:secret@127.0.0.1:5432/server_panel", PoolOptions{}), ErrSuperuserDenied) {
		t.Fatal("postgres superuser was accepted")
	}
	if !errors.Is(ValidateDSN("postgresql://panel_user:secret@10.20.30.40:5432/server_panel", PoolOptions{}), ErrRemoteHostDenied) {
		t.Fatal("remote database was accepted without explicit opt-in")
	}
	if err := ValidateDSN("postgresql://panel_user:secret@10.20.30.40:5432/server_panel", PoolOptions{AllowRemote: true}); err != nil {
		t.Fatalf("explicit remote database rejected: %v", err)
	}
}

func TestConnectionSummaryNeverIncludesSecrets(t *testing.T) {
	summary := ConnectionSummary("postgresql://panel_user:s3cret@localhost:5432/server_panel")
	if summary["database"] != "server_panel" || summary["user"] != "panel_user" {
		t.Fatalf("summary=%v", summary)
	}
	if _, ok := summary["password"]; ok {
		t.Fatal("password leaked")
	}
}
