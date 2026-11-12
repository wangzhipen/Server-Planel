package ai

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"testing"
	"time"

	core "github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	_ "modernc.org/sqlite"
)

type onlyHosts map[string]bool

func (o onlyHosts) AuthorizeHost(_ hosts.User, id string) (hosts.Host, error) {
	if !o[id] {
		return hosts.Host{}, hosts.ErrDenied
	}
	return hosts.Host{ID: id}, nil
}

func recordedEngine(t *testing.T, role string) *core.Service {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	engine := core.NewService(db, core.Config{ProviderID: "test", BaseURL: "http://127.0.0.1:1", Model: "m", APIKey: "k", AllowHTTP: true, AllowPrivate: true, ResolveUser: func(context.Context, string) (string, error) {
		if role == "" {
			return "", errors.New("user disabled")
		}
		return role, nil
	}})
	if err := core.EnsureExtensionSchema(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	engine.SetExtensionsReady(true)
	return engine
}

// pausedRun records a run on host and pauses it.
func pausedRun(t *testing.T, engine *core.Service, id, host string) {
	t.Helper()
	started := make(chan struct{})
	run, err := engine.StartRecordedRun(context.Background(), core.RunMeta{RunID: id, UserID: "u1", Role: "admin", HostID: host, Kind: "chat", Request: &core.ChatRequest{HostID: host, Messages: []core.ChatMessage{{Role: "user", Content: "检查"}}}}, false, nil, func(ctx context.Context, _ io.Writer) error {
		close(started)
		<-ctx.Done()
		return ctx.Err()
	})
	if err != nil {
		t.Fatal(err)
	}
	<-started
	if err := engine.PauseRun("u1", id); err != nil {
		t.Fatal(err)
	}
	waitCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = run.Wait(waitCtx)
	time.Sleep(20 * time.Millisecond)
}

func TestResumeChecksHostAccessAgain(t *testing.T) {
	engine := recordedEngine(t, "admin")
	pausedRun(t, engine, "r1", "h2")
	service := NewService(engine, nil, onlyHosts{"h1": true})
	actor := hosts.User{ID: "u1", Role: "admin"}
	if _, err := service.ResumeRun(context.Background(), actor, "r1", nil); !errors.Is(err, hosts.ErrDenied) {
		t.Fatalf("resume on a host no longer granted: %v", err)
	}
	if _, err := service.ResumeRun(context.Background(), hosts.User{ID: "u2", Role: "admin"}, "r1", nil); !errors.Is(err, core.ErrRunNotFound) {
		t.Fatalf("another user resumed the run: %v", err)
	}
	history, err := service.RunHistory(context.Background(), actor, 0)
	if err != nil || len(history) != 1 || history[0].Status != core.RunPaused {
		t.Fatalf("history %+v %v", history, err)
	}
	if _, _, err := service.RunDetail(context.Background(), hosts.User{ID: "u2"}, "r1"); !errors.Is(err, core.ErrRunNotFound) {
		t.Fatal("another user read the run detail")
	}
}

func TestStartupRecoveryLeavesPausedRunsAlone(t *testing.T) {
	engine := recordedEngine(t, "")
	pausedRun(t, engine, "r1", "")
	service := NewService(engine, nil, onlyHosts{})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	service.ResumeInterrupted(ctx, nil)
	record, _, err := engine.StoredRun(context.Background(), "u1", "r1")
	if err != nil || record.Status != core.RunPaused || record.Live {
		t.Fatalf("a paused run changed during recovery: %+v %v", record, err)
	}
}
