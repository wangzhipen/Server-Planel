package sitemove

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestScriptsAreValidShell(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no shell")
	}
	r := Request{Domain: "shop.example.com", Database: "shop_db"}
	for name, script := range map[string]string{"pack": PackScript(r), "unpack": UnpackScript(r, "/var/tmp/sp-move-shop-example-com-1.tar", strings.Repeat("a", 64)), "disable": DisableScript(r.Domain)} {
		if output, err := exec.Command(sh, "-n", "-c", script).CombinedOutput(); err != nil {
			t.Fatalf("%s: %v: %s", name, err, output)
		}
	}
}

func TestRequestsAreChecked(t *testing.T) {
	for _, bad := range []Request{
		{SourceHost: "a", TargetHost: "a", Domain: "x.com"},
		{SourceHost: "a", TargetHost: "b", Domain: "x"},
		{SourceHost: "a", TargetHost: "b", Domain: "x.com", Database: "a;b"},
		{SourceHost: "a", TargetHost: "b", Domain: "x.com", Database: "mysql"},
	} {
		if _, err := normalize(bad); !errors.Is(err, ErrInvalid) {
			t.Fatalf("%+v accepted", bad)
		}
	}
}

type fakeHosts struct {
	mu      sync.Mutex
	scripts map[string][]string
	unpack  string
}

func (f *fakeHosts) exec(_ context.Context, host, script string, _ time.Duration) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.scripts[host] = append(f.scripts[host], script)
	switch {
	case strings.Contains(script, "__PACK__"):
		return "__WARN__ note\n__PACK__ /var/tmp/sp-move-a-com-17 12 " + strings.Repeat("b", 64) + "\n", nil
	case strings.Contains(script, "__DONE__"):
		return f.unpack, nil
	}
	return "", nil
}

func wait(t *testing.T, s *Service, id string) Job {
	t.Helper()
	for range 200 {
		if job, _ := s.Get(id); job.State != "running" {
			return job
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the move did not finish")
	return Job{}
}

func TestMoveRunsEachStep(t *testing.T) {
	hosts := &fakeHosts{scripts: map[string][]string{}, unpack: "__SSL__\n__DONE__\n"}
	copied, adopted := "", false
	s := &Service{Exec: hosts.exec,
		Copy: func(_ context.Context, user, source, from, target, to string, size int64, sum string) error {
			copied = user + " " + source + ":" + from + " -> " + target + ":" + to
			return nil
		},
		Adopt: func(context.Context, string, string, string) error { adopted = true; return nil },
	}
	job, err := s.Start(Request{SourceHost: "h1", TargetHost: "h2", Domain: "a.com", DisableSource: true, UserID: "u1"})
	if err != nil {
		t.Fatal(err)
	}
	// The archive name does not match: the move fails at once, cleanly.
	if done := wait(t, s, job.ID); done.State != "failed" || done.Steps[0].State != "failed" {
		t.Fatalf("%+v", done)
	}
	hosts.scripts = map[string][]string{}
	s.Exec = func(ctx context.Context, host, script string, timeout time.Duration) (string, error) {
		output, err := hosts.exec(ctx, host, script, timeout)
		return strings.Replace(output, "sp-move-a-com-17 ", "sp-move-a-com-17.tar ", 1), err
	}
	job, _ = s.Start(Request{SourceHost: "h1", TargetHost: "h2", Domain: "a.com", DisableSource: true, UserID: "u1"})
	done := wait(t, s, job.ID)
	if done.State != "done" || !adopted || copied != "u1 h1:/var/tmp/sp-move-a-com-17.tar -> h2:/var/tmp/sp-move-a-com-17.tar" || len(done.Warnings) != 1 {
		t.Fatalf("%+v %q", done, copied)
	}
	for _, step := range done.Steps {
		if step.State != "done" {
			t.Fatalf("%+v", done.Steps)
		}
	}
	if len(hosts.scripts["h1"]) != 3 || len(hosts.scripts["h2"]) != 2 {
		t.Fatalf("pack, disable and cleanup on the source; unpack and cleanup on the target: %d %d", len(hosts.scripts["h1"]), len(hosts.scripts["h2"]))
	}
	hosts.unpack = "__FAILED__ 目标主机上已有这个网站\n"
	job, _ = s.Start(Request{SourceHost: "h1", TargetHost: "h2", Domain: "a.com"})
	if done = wait(t, s, job.ID); done.State != "failed" || done.Error != "目标主机上已有这个网站" {
		t.Fatalf("%+v", done)
	}
}
