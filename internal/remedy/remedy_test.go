package remedy

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/aiops"
	"github.com/dapenginfo/server-panel-v4/internal/alerthub"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/runbook"
	"github.com/dapenginfo/server-panel-v4/internal/taskcenter"
)

type fakeRunner struct{ started []string }

func (f *fakeRunner) Start(_ context.Context, _ hosts.User, name, hostID string, _ []runbook.Step) (taskcenter.Task, error) {
	f.started = append(f.started, name+"@"+hostID)
	return taskcenter.Task{ID: "task-1", Status: taskcenter.Running}, nil
}

type fakeTasks struct {
	mu     sync.Mutex
	status taskcenter.Status
}

func (f *fakeTasks) Get(context.Context, string, string, string) (taskcenter.Task, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return taskcenter.Task{ID: "task-1", Status: f.status}, nil
}

var diskBook = ai.Runbook{ID: "rb-disk", Name: "磁盘空间不足清理", Description: "disk full: clean journal and docker cache", Steps: "清理日志", Actions: []runbook.Step{{Title: "清理 journal", Command: "journalctl --vacuum-size=200M"}, {Title: "清理构建缓存", Command: "docker builder prune -f"}}}

func setup(t *testing.T) (*Service, *alerthub.Hub, alerthub.Event, *fakeTasks) {
	t.Helper()
	hub := &alerthub.Hub{Store: alerthub.NewMemoryStore()}
	ctx := context.Background()
	decision := hub.Fire(ctx, alerthub.Signal{Source: "monitor", Key: "disk:h1", Level: "warning", Title: "web01 磁盘空间不足 disk full", Text: "根分区使用 93%", HostID: "h1"})
	event, err := hub.Get(ctx, decision.EventID)
	if err != nil {
		t.Fatal(err)
	}
	tasks := &fakeTasks{status: taskcenter.Running}
	service := &Service{
		Hub:       hub,
		Runbooks:  func(context.Context) []ai.Runbook { return []ai.Runbook{diskBook, {ID: "rb-cert", Name: "证书续期", Description: "renew certificates"}} },
		Reports: func(context.Context, string, int) ([]ai.Report, error) {
			return []ai.Report{{ID: "r1", Kind: "incident", Title: event.Title, HostID: "h1", Summary: "Docker 镜像占满了磁盘", Status: "success", CreatedAt: event.FirstAt.Add(time.Minute)}}, nil
		},
		Knowledge: aiops.NewKnowledgeStore(),
		Runner:    &fakeRunner{},
		Tasks:     tasks,
		Poll:      5 * time.Millisecond,
		VerifyFor: 2 * time.Second,
	}
	return service, hub, event, tasks
}

func TestSuggestFindsTheAnalysisAndTheRunbookThatFit(t *testing.T) {
	service, _, event, _ := setup(t)
	got := service.Suggest(context.Background(), event, true)
	if got.Analysis == nil || got.Analysis.Summary != "Docker 镜像占满了磁盘" {
		t.Fatalf("analysis %+v", got.Analysis)
	}
	if len(got.Runbooks) != 2 || got.Runbooks[0].ID != "rb-disk" || len(got.Runbooks[0].Steps) != 2 || got.Runbooks[1].ID != "builtin:disk-cleanup" || !got.Runbooks[1].Builtin {
		t.Fatalf("runbooks %+v", got.Runbooks)
	}
	if limited := service.Suggest(context.Background(), event, false); len(limited.Runbooks) != 0 {
		t.Fatal("runbooks shown to a non-administrator")
	}
}

func waitStatus(t *testing.T, hub *alerthub.Hub, id, want string) alerthub.Event {
	t.Helper()
	for i := 0; i < 400; i++ {
		event, _ := hub.Get(context.Background(), id)
		if event.Remediation != nil && event.Remediation.Status == want {
			return event
		}
		time.Sleep(5 * time.Millisecond)
	}
	event, _ := hub.Get(context.Background(), id)
	t.Fatalf("remediation never became %s: %+v", want, event.Remediation)
	return event
}

func TestAFixAfterWhichTheAlertClearsIsVerifiedAndLearned(t *testing.T) {
	service, hub, event, tasks := setup(t)
	ctx := context.Background()
	user := hosts.User{ID: "admin", Role: "admin"}
	if _, _, err := service.Remediate(ctx, user, event, "rb-disk", "h1", 1); !errors.Is(err, ErrConflict) {
		t.Fatalf("changed step count accepted: %v", err)
	}
	updated, task, err := service.Remediate(ctx, user, event, "rb-disk", "h1", 2)
	if err != nil || task.ID != "task-1" || updated.Remediation == nil || updated.Remediation.Status != "running" {
		t.Fatalf("event %+v task %+v err %v", updated.Remediation, task, err)
	}
	if _, _, err := service.Remediate(ctx, user, updated, "rb-disk", "h1", 2); !errors.Is(err, ErrConflict) {
		t.Fatalf("second fix accepted while one runs: %v", err)
	}
	tasks.mu.Lock()
	tasks.status = taskcenter.Success
	tasks.mu.Unlock()
	waitStatus(t, hub, event.ID, "verifying")
	hub.Fire(ctx, alerthub.Signal{Source: "monitor", Key: "disk:h1", Resolved: true, Title: "resolved"})
	done := waitStatus(t, hub, event.ID, "verified")
	if !done.Remediation.Learned {
		t.Fatal("verified fix not learned")
	}
	hits := service.Knowledge.Search(event.Title, 3)
	if len(hits) != 1 || !hits[0].Confirmed || !strings.Contains(hits[0].Solution, "磁盘空间不足清理") {
		t.Fatalf("knowledge %+v", hits)
	}
}

func TestAFailedRunIsRecorded(t *testing.T) {
	service, hub, event, tasks := setup(t)
	if _, _, err := service.Remediate(context.Background(), hosts.User{ID: "admin", Role: "admin"}, event, "rb-disk", "h1", 2); err != nil {
		t.Fatal(err)
	}
	tasks.mu.Lock()
	tasks.status = taskcenter.Failed
	tasks.mu.Unlock()
	waitStatus(t, hub, event.ID, "failed")
}
