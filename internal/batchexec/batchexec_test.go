package batchexec

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hostexec"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

type fakeHosts []hosts.Host

func (f fakeHosts) AccessibleHosts(hosts.User) ([]hosts.Host, error) { return f, nil }

func TestBatchRunsOnEveryHost(t *testing.T) {
	var recorded atomic.Int32
	service := &Service{
		Hosts: fakeHosts{{ID: "a", Name: "web01", Enabled: true}, {ID: "b", Name: "web02", Enabled: true}, {ID: "c", Enabled: false}},
		Exec: func(_ context.Context, _ hosts.User, hostID, _ string, _ time.Duration) (hostexec.Result, error) {
			if hostID == "b" {
				return hostexec.Result{Output: "no such file", ExitCode: 2}, nil
			}
			return hostexec.Result{Output: "ok"}, nil
		},
		Record: func(hosts.User, string, string, bool, hostexec.Result, error) { recorded.Add(1) },
	}
	user := hosts.User{ID: "u1", Role: "admin"}
	if _, err := service.Start(user, []string{"a", "c"}, "uptime", 0, false); !errors.Is(err, ErrInvalid) {
		t.Fatalf("disabled host accepted: %v", err)
	}
	batch, err := service.Start(user, []string{"a", "b", "a"}, "uptime", 10, false)
	if err != nil || len(batch.Results) != 2 {
		t.Fatalf("batch=%+v err=%v", batch, err)
	}
	for i := 0; i < 100 && !batch.Done; i++ {
		time.Sleep(10 * time.Millisecond)
		batch, _ = service.Get(user, batch.ID)
	}
	if !batch.Done || batch.Results[0].State != "success" || batch.Results[1].State != "failed" || batch.Results[1].ExitCode != 2 || recorded.Load() != 2 {
		t.Fatalf("batch=%+v recorded=%d", batch, recorded.Load())
	}
	if _, err := service.Get(hosts.User{ID: "u2", Role: "member"}, batch.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("other user read the batch: %v", err)
	}
}

func TestBatchRunsAsRootOnlyWhenAsked(t *testing.T) {
	var plain, root atomic.Int32
	var audited atomic.Bool
	service := &Service{
		Hosts: fakeHosts{{ID: "a", Name: "web01", Enabled: true}},
		Exec: func(context.Context, hosts.User, string, string, time.Duration) (hostexec.Result, error) {
			plain.Add(1)
			return hostexec.Result{}, nil
		},
		Record: func(_ hosts.User, _, _ string, asRoot bool, _ hostexec.Result, _ error) { audited.Store(asRoot) },
	}
	user := hosts.User{ID: "u1", Role: "admin"}
	if _, err := service.Start(user, []string{"a"}, "id", 10, true); err == nil {
		t.Fatal("root accepted without a root runner")
	}
	service.ExecRoot = func(context.Context, hosts.User, string, string, time.Duration) (hostexec.Result, error) {
		root.Add(1)
		return hostexec.Result{}, nil
	}
	batch, err := service.Start(user, []string{"a"}, "id", 10, true)
	if err != nil || !batch.Root {
		t.Fatalf("batch=%+v err=%v", batch, err)
	}
	for i := 0; i < 100 && !batch.Done; i++ {
		time.Sleep(10 * time.Millisecond)
		batch, _ = service.Get(user, batch.ID)
	}
	if root.Load() != 1 || plain.Load() != 0 || !audited.Load() {
		t.Fatalf("root %d plain %d audited as root %v", root.Load(), plain.Load(), audited.Load())
	}
}
