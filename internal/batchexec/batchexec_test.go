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
		Record: func(hosts.User, string, string, hostexec.Result, error) { recorded.Add(1) },
	}
	user := hosts.User{ID: "u1", Role: "admin"}
	if _, err := service.Start(user, []string{"a", "c"}, "uptime", 0); !errors.Is(err, ErrInvalid) {
		t.Fatalf("disabled host accepted: %v", err)
	}
	batch, err := service.Start(user, []string{"a", "b", "a"}, "uptime", 10)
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
