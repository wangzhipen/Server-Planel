package backupcenter

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

type memoryKV struct {
	mu   sync.Mutex
	data map[string]string
}

func (m *memoryKV) Get(_ context.Context, key string) (string, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	value, ok := m.data[key]
	return value, ok, nil
}

func (m *memoryKV) SetMany(_ context.Context, values map[string]string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for key, value := range values {
		m.data[key] = value
	}
	return nil
}

func TestEvaluateRecoveryPoint(t *testing.T) {
	now := time.Date(2026, 11, 8, 12, 0, 0, 0, time.Local)
	daily := Policy{ID: "p1", Schedule: "daily", Enabled: true, CreatedAt: now.AddDate(0, 0, -30)}
	at := func(hours int, state ArtifactState) Artifact {
		return Artifact{PolicyID: "p1", CreatedAt: now.Add(-time.Duration(hours) * time.Hour), State: state}
	}
	cases := []struct {
		name      string
		policy    Policy
		artifacts []Artifact
		state     string
		failed    bool
	}{
		{"fresh", daily, []Artifact{at(10, ArtifactSucceeded)}, "ok", false},
		{"within grace", daily, []Artifact{at(28, ArtifactSucceeded)}, "ok", false},
		{"overdue", daily, []Artifact{at(40, ArtifactSucceeded), at(5, ArtifactFailed)}, "overdue", true},
		{"never", daily, []Artifact{at(3, ArtifactFailed)}, "never", true},
		{"new policy", Policy{ID: "p1", Schedule: "daily", Enabled: true, CreatedAt: now.Add(-time.Hour)}, nil, "pending", false},
		{"manual", Policy{ID: "p1", Schedule: "manual", Enabled: true}, []Artifact{at(500, ArtifactSucceeded)}, "unscheduled", false},
		{"disabled", Policy{ID: "p1", Schedule: "daily", CreatedAt: now.AddDate(0, 0, -30)}, nil, "unscheduled", false},
	}
	for _, item := range cases {
		got := evaluate(item.policy, append(item.artifacts, Artifact{PolicyID: "other", CreatedAt: now, State: ArtifactSucceeded}), now)
		if got.State != item.state || got.LastFailed != item.failed {
			t.Fatalf("%s: %+v", item.name, got)
		}
	}
	weekly := evaluate(Policy{ID: "p1", Schedule: "weekly", Enabled: true}, []Artifact{at(24*8, ArtifactSucceeded)}, now)
	if weekly.State != "ok" || weekly.IntervalSeconds != 7*24*3600 {
		t.Fatalf("weekly %+v", weekly)
	}
	if got := grace(7 * 24 * time.Hour); got != 24*time.Hour {
		t.Fatalf("weekly grace %v", got)
	}
}

func TestRestoreDrill(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "source")
	storage := filepath.Join(root, "storage")
	if err := os.MkdirAll(source, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "index.html"), []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	service := NewService(NewMemoryRepository(storage), storage, []string{root}, nil)
	service.Settings = &memoryKV{data: map[string]string{}}
	actor := hosts.User{ID: "admin", Role: "admin"}
	ctx := context.Background()
	backupSource := Source{Kind: SourceFiles, Name: "site", Path: source}
	policy := Policy{ID: "pol-1", Name: "site daily", Source: backupSource, StorageID: "local", Schedule: "daily", Enabled: true, CreatedAt: time.Now().AddDate(0, 0, -3)}
	if err := service.Repository.SavePolicy(ctx, policy); err != nil {
		t.Fatal(err)
	}
	drill, err := service.RunDrill(ctx, actor, policy.ID, "manual")
	if err != nil || drill.OK || len(drill.Steps) != 1 {
		t.Fatalf("drill without backups: %+v %v", drill, err)
	}
	item, _, err := service.CreateBackup(ctx, actor, CreateRequest{Source: backupSource, PlanID: testPlanID(t, service, backupSource, ""), Confirm: true})
	if err != nil {
		t.Fatal(err)
	}
	item.PolicyID = policy.ID
	if err := service.Repository.SaveArtifact(ctx, item); err != nil {
		t.Fatal(err)
	}
	drill, err = service.RunDrill(ctx, actor, policy.ID, "manual")
	if err != nil || !drill.OK || drill.ArtifactID != item.ID || len(drill.Steps) != 4 {
		t.Fatalf("drill: %+v %v", drill, err)
	}
	protection, err := service.ProtectionForActor(ctx, actor)
	if err != nil || len(protection) != 1 || protection[0].State != "ok" || protection[0].LastDrill == nil || !protection[0].LastDrill.OK {
		t.Fatalf("protection %+v %v", protection, err)
	}
	// A damaged archive fails the drill at the checksum step.
	file, err := os.OpenFile(item.Path, os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = file.WriteAt([]byte("x"), 0)
	_ = file.Close()
	drill, _ = service.RunDrill(ctx, actor, policy.ID, "manual")
	if drill.OK || drill.Steps[len(drill.Steps)-1].OK || drill.Steps[len(drill.Steps)-1].Name != "校验和与归档完整性" {
		t.Fatalf("damaged: %+v", drill)
	}
	history, _ := service.Drills(ctx, actor, policy.ID)
	if len(history) != 3 || history[0].OK || !history[1].OK {
		t.Fatalf("history %+v", history)
	}
	// Without a policy the list covers every visible policy, newest first,
	// instead of answering 404.
	all, err := service.Drills(ctx, actor, "")
	if err != nil || len(all) != 3 || all[0].At.Before(all[2].At) {
		t.Fatalf("all drills %+v %v", all, err)
	}
	// A missing archive is reported as such.
	_ = os.Remove(item.Path)
	drill, _ = service.RunDrill(ctx, actor, policy.ID, "manual")
	if drill.OK || drill.Steps[1].Name != "备份文件存在" || drill.Steps[1].OK {
		t.Fatalf("missing: %+v", drill)
	}
	// Scheduled drills skip policies drilled within the week.
	notified := 0
	service.runDueDrills(ctx, func(context.Context, Policy, Drill) { notified++ })
	if notified != 0 {
		t.Fatalf("drilled again within a week: %d", notified)
	}
}
