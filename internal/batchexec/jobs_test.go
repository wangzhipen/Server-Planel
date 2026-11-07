package batchexec

import (
	"context"
	"database/sql"
	"errors"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hostexec"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	_ "modernc.org/sqlite"
)

func TestWaves(t *testing.T) {
	if got := waves(5, 2); !reflect.DeepEqual(got, [][]int{{0, 1}, {2, 3}, {4}}) {
		t.Fatalf("waves(5,2)=%v", got)
	}
	if got := waves(3, 0); !reflect.DeepEqual(got, [][]int{{0, 1, 2}}) {
		t.Fatalf("waves(3,0)=%v", got)
	}
	if got := waves(3, 10); len(got) != 1 {
		t.Fatalf("waves(3,10)=%v", got)
	}
}

func TestPauseReason(t *testing.T) {
	cases := []struct {
		wave             int
		canary           bool
		failed, finished int
		percent          int
		want             string
	}{
		{0, true, 0, 2, 0, "canary"},
		{1, true, 0, 4, 0, ""},
		{0, false, 1, 4, 25, "failures"},
		{0, false, 1, 5, 25, ""},
		{0, false, 3, 3, 0, ""},
		{2, false, 0, 0, 10, ""},
	}
	for _, c := range cases {
		if got := pauseReason(c.wave, c.canary, c.failed, c.finished, c.percent); got != c.want {
			t.Fatalf("%+v: got %q", c, got)
		}
	}
}

func TestRender(t *testing.T) {
	out, err := Render("systemctl restart {{service}} && echo {{ service }} {{n}}", map[string]string{"service": "nginx", "n": "2"})
	if err != nil || out != "systemctl restart nginx && echo nginx 2" {
		t.Fatalf("out=%q err=%v", out, err)
	}
	if _, err := Render("echo {{a}} {{b}}", map[string]string{"a": "x"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("missing param accepted: %v", err)
	}
	if _, err := Render("echo {{a}}", map[string]string{"a": "x\nrm -rf /"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("multi-line value accepted: %v", err)
	}
	if got := Placeholders("{{b}} {{a}} {{b}} {{ 1x }}"); !reflect.DeepEqual(got, []string{"b", "a"}) {
		t.Fatalf("placeholders=%v", got)
	}
}

func TestScriptStore(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	defer db.Close()
	store := NewScriptStore(db)
	ctx := context.Background()
	if _, err := store.Save(ctx, Script{Name: " ", Body: "x"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("empty name accepted: %v", err)
	}
	saved, err := store.Save(ctx, Script{Name: "Restart", Body: "systemctl restart {{unit}}", Params: []Param{{Name: "unit", Label: "Unit", Default: "nginx"}, {Name: "stale"}}, HostTags: []string{"t1", " t1 ", "", "t2"}})
	if err != nil || saved.ID == "" || len(saved.Params) != 1 || saved.Params[0].Default != "nginx" || len(saved.HostTags) != 2 {
		t.Fatalf("saved=%+v err=%v", saved, err)
	}
	saved.Name = "Restart unit"
	if _, err = store.Save(ctx, saved); err != nil {
		t.Fatal(err)
	}
	list, err := store.List(ctx)
	if err != nil || len(list) != 1 || list[0].Name != "Restart unit" || list[0].Params[0].Label != "Unit" || len(list[0].HostTags) != 2 {
		t.Fatalf("list=%+v err=%v", list, err)
	}
	if _, err = store.Save(ctx, Script{ID: "missing", Name: "x", Body: "y"}); !errors.Is(err, ErrScriptNotFound) {
		t.Fatalf("update of a missing script: %v", err)
	}
	if err = store.Delete(ctx, saved.ID); err != nil {
		t.Fatal(err)
	}
	if err = store.Delete(ctx, saved.ID); !errors.Is(err, ErrScriptNotFound) {
		t.Fatalf("second delete: %v", err)
	}
}

func waitFor(t *testing.T, service *Service, user hosts.User, id string, ok func(Batch) bool) Batch {
	t.Helper()
	for i := 0; i < 300; i++ {
		batch, err := service.Get(user, id)
		if err == nil && ok(batch) {
			return batch
		}
		time.Sleep(10 * time.Millisecond)
	}
	batch, _ := service.Get(user, id)
	t.Fatalf("condition never held: %+v", batch)
	return Batch{}
}

func TestJobPausesAfterCanaryAndResumes(t *testing.T) {
	var mu sync.Mutex
	ran := []string{}
	service := &Service{
		Hosts: fakeHosts{{ID: "a", Name: "a", Enabled: true}, {ID: "b", Name: "b", Enabled: true}, {ID: "c", Name: "c", Enabled: true}},
		Exec: func(_ context.Context, _ hosts.User, hostID, command string, _ time.Duration) (hostexec.Result, error) {
			mu.Lock()
			ran = append(ran, hostID+":"+command)
			mu.Unlock()
			return hostexec.Result{Output: "ok"}, nil
		},
	}
	user := hosts.User{ID: "u1", Role: "admin"}
	if _, err := service.StartJob(user, Job{HostIDs: []string{"a"}, Command: "echo {{x}}"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("missing param accepted: %v", err)
	}
	batch, err := service.StartJob(user, Job{HostIDs: []string{"a", "b", "c"}, Command: "echo {{x}}", Params: map[string]string{"x": "hi"}, WaveSize: 1, Canary: true})
	if err != nil || batch.Waves != 3 || batch.Command != "echo hi" {
		t.Fatalf("batch=%+v err=%v", batch, err)
	}
	batch = waitFor(t, service, user, batch.ID, func(b Batch) bool { return b.Paused })
	if batch.PauseReason != "canary" || batch.Results[0].State != "success" || batch.Results[1].State != "queued" {
		t.Fatalf("paused batch=%+v", batch)
	}
	if _, err = service.Resume(hosts.User{ID: "u2", Role: "member"}, batch.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another user resumed: %v", err)
	}
	if _, err = service.Resume(user, batch.ID); err != nil {
		t.Fatal(err)
	}
	batch = waitFor(t, service, user, batch.ID, func(b Batch) bool { return b.Done })
	if batch.Results[2].State != "success" || len(ran) != 3 || ran[0] != "a:echo hi" {
		t.Fatalf("batch=%+v ran=%v", batch, ran)
	}
	if _, err = service.Resume(user, batch.ID); !errors.Is(err, ErrNotPaused) {
		t.Fatalf("resumed a finished batch: %v", err)
	}
}

func TestJobPausesOnFailuresAndCancels(t *testing.T) {
	service := &Service{
		Hosts: fakeHosts{{ID: "a", Name: "a", Enabled: true}, {ID: "b", Name: "b", Enabled: true}, {ID: "c", Name: "c", Enabled: true}, {ID: "d", Name: "d", Enabled: true}},
		Exec: func(_ context.Context, _ hosts.User, hostID, _ string, _ time.Duration) (hostexec.Result, error) {
			if hostID == "a" {
				return hostexec.Result{ExitCode: 1}, nil
			}
			return hostexec.Result{}, nil
		},
	}
	user := hosts.User{ID: "u1", Role: "admin"}
	batch, err := service.StartJob(user, Job{HostIDs: []string{"a", "b", "c", "d"}, Command: "true", WaveSize: 2, FailurePercent: 50})
	if err != nil {
		t.Fatal(err)
	}
	batch = waitFor(t, service, user, batch.ID, func(b Batch) bool { return b.Paused })
	if batch.PauseReason != "failures" {
		t.Fatalf("batch=%+v", batch)
	}
	service.cancel(batch.ID)
	batch = waitFor(t, service, user, batch.ID, func(b Batch) bool { return b.Done })
	if !batch.Cancelled || batch.Results[2].State != "cancelled" || batch.Results[3].State != "cancelled" {
		t.Fatalf("batch=%+v", batch)
	}
}
