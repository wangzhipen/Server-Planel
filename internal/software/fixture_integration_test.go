//go:build integration

package software

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/migration"
)

type fixtureHostReader struct{ host hosts.Host }

func (r fixtureHostReader) AuthorizeHost(_ hosts.User, id string) (hosts.Host, error) {
	if id != r.host.ID {
		return hosts.Host{}, hosts.ErrDenied
	}
	return r.host, nil
}

type fixtureSoftwareExecutor struct {
	root     string
	mu       sync.Mutex
	failNext bool
}

func (e *fixtureSoftwareExecutor) Validate(host hosts.Host, softwareID, version, targetDir string) error {
	if host.ConnectionMode != "direct" || !host.Enabled || (softwareID != "nginx" && softwareID != "python") || version != "system" || targetDir != DefaultTargetDir {
		return ErrUnavailable
	}
	return nil
}

func (e *fixtureSoftwareExecutor) Execute(_ context.Context, _ hosts.User, _ hosts.Host, task Task, log func(string, string) error) error {
	e.mu.Lock()
	fail := e.failNext
	e.failNext = false
	e.mu.Unlock()
	if fail {
		return errors.New("fixture package download failed")
	}
	if log != nil {
		if err := log("stdout", task.Operation+" "+task.Software); err != nil {
			return err
		}
	}
	state := filepath.Join(e.root, task.Software+".version")
	switch task.Operation {
	case "install", "upgrade":
		return os.WriteFile(state, []byte(task.Version), 0600)
	case "uninstall":
		if err := os.Remove(state); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	default:
		return ErrInvalidTask
	}
}

func waitFixtureTask(t *testing.T, service *Service, actor hosts.User, id string) Task {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		value, err := service.Get(context.Background(), actor, id)
		if err == nil && value.Terminal() {
			return value
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("software fixture task %s did not reach a terminal state", id)
	return Task{}
}

// TestSoftwareFixtureLifecycle runs install, upgrade, uninstall and a failed
// retry through the durable SQLite task store and a real filesystem fixture.
func TestSoftwareFixtureLifecycle(t *testing.T) {
	root := t.TempDir()
	database, err := migration.Open(filepath.Join(root, "panel.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	actor := hosts.User{ID: "fixture-admin", Role: "admin"}
	host := hosts.Host{ID: "fixture-host", Name: "Linux fixture", OS: "fixture-linux", ConnectionMode: "direct", Enabled: true}
	executor := &fixtureSoftwareExecutor{root: root}
	service := NewService(fixtureHostReader{host: host}, NewSQLiteStore(database.Database()), executor)
	start := func(operation string) Task {
		task, createErr := service.Create(context.Background(), actor, host.ID, operation, "nginx", "system", DefaultTargetDir)
		if createErr != nil {
			t.Fatal(createErr)
		}
		if startErr := service.Start(context.Background(), actor, task.ID); startErr != nil {
			t.Fatal(startErr)
		}
		return waitFixtureTask(t, service, actor, task.ID)
	}
	if task := start("install"); task.Status != Success {
		t.Fatalf("install task=%+v", task)
	}
	if content, readErr := os.ReadFile(filepath.Join(root, "nginx.version")); readErr != nil || string(content) != "system" {
		t.Fatalf("installed fixture state=%q err=%v", content, readErr)
	}
	pythonTask, createErr := service.Create(context.Background(), actor, host.ID, "install", "python", "system", DefaultTargetDir)
	if createErr != nil {
		t.Fatal(createErr)
	}
	if startErr := service.Start(context.Background(), actor, pythonTask.ID); startErr != nil {
		t.Fatal(startErr)
	}
	if task := waitFixtureTask(t, service, actor, pythonTask.ID); task.Status != Success {
		t.Fatalf("python install task=%+v", task)
	}
	if task := start("upgrade"); task.Status != Success {
		t.Fatalf("upgrade task=%+v", task)
	}
	executor.mu.Lock()
	executor.failNext = true
	executor.mu.Unlock()
	failed := start("install")
	if failed.Status != Failed || failed.ErrorCode == "" {
		t.Fatalf("failed task=%+v", failed)
	}
	retried := start("install")
	if retried.Status != Success {
		t.Fatalf("retry task=%+v", retried)
	}
	removed := start("uninstall")
	if removed.Status != Success {
		t.Fatalf("uninstall task=%+v", removed)
	}
	if _, statErr := os.Stat(filepath.Join(root, "nginx.version")); !os.IsNotExist(statErr) {
		t.Fatalf("fixture package remains after uninstall: %v", statErr)
	}
	pythonRemove, createErr := service.Create(context.Background(), actor, host.ID, "uninstall", "python", "system", DefaultTargetDir)
	if createErr != nil {
		t.Fatal(createErr)
	}
	if startErr := service.Start(context.Background(), actor, pythonRemove.ID); startErr != nil {
		t.Fatal(startErr)
	}
	if task := waitFixtureTask(t, service, actor, pythonRemove.ID); task.Status != Success {
		t.Fatalf("python uninstall task=%+v", task)
	}
	items, total, listErr := service.List(context.Background(), actor, Filter{HostID: host.ID, Limit: 20})
	if listErr != nil || total != 7 || len(items) != 7 {
		t.Fatalf("durable lifecycle tasks=%d/%d err=%v", len(items), total, listErr)
	}
}
