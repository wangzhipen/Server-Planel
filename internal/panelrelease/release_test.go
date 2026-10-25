package panelrelease

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestInfoAndRollbackRequest(t *testing.T) {
	base, dir := t.TempDir(), t.TempDir()
	releases := filepath.Join(base, "releases")
	store := Store{Base: base, Dir: dir, resolve: func(string) (string, error) { return filepath.Join(releases, "r216"), nil }}
	for index, name := range []string{"r214", "r215", "r216"} {
		path := filepath.Join(releases, name)
		if err := os.MkdirAll(path, 0o755); err != nil {
			t.Fatal(err)
		}
		_ = os.WriteFile(filepath.Join(path, "server-panel"), []byte("x"), 0o755)
		stamp := time.Now().Add(time.Duration(index-3) * time.Hour)
		_ = os.Chtimes(path, stamp, stamp)
	}
	info := store.Info()
	if info.Current != "r216" || info.Previous != "r215" || len(info.Releases) != 3 || info.Available {
		t.Fatalf("info=%+v", info)
	}
	if err := store.RequestRollback(false, "u1", time.Now()); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("err=%v", err)
	}
	_ = os.MkdirAll(filepath.Join(base, "libexec"), 0o755)
	_ = os.WriteFile(filepath.Join(base, "libexec", "panel-rollback.sh"), []byte("#!/bin/sh"), 0o755)
	if err := store.RequestRollback(true, "u1", time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := store.RequestRollback(true, "u1", time.Now()); !errors.Is(err, ErrBusy) {
		t.Fatalf("a second request while one is waiting: %v", err)
	}
	data, _ := os.ReadFile(filepath.Join(dir, "rollback.request"))
	if string(data) == "" || !store.Info().Pending {
		t.Fatal("request not written")
	}
}
