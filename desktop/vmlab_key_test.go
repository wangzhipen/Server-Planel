//go:build windows

package main

import (
	"context"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

// V-05: machines created at once must all trust the one lab key on disk.
func TestLabKeyIsMadeOnceUnderConcurrency(t *testing.T) {
	lab := newLab(t.TempDir())
	const n = 8
	keys := make([]string, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			key, err := lab.publicKey()
			if err != nil {
				t.Error(err)
			}
			keys[i] = key
		}()
	}
	wg.Wait()
	disk, err := os.ReadFile(lab.keyPath() + ".pub")
	if err != nil {
		t.Fatal(err)
	}
	for i, key := range keys {
		if key == "" || key != strings.TrimSpace(string(disk)) {
			t.Fatalf("call %d got a key that is not the one on disk", i)
		}
	}
}

// V-01: a running download can be stopped and ends as cancelled.
func TestLabJobCancel(t *testing.T) {
	lab := newLab(t.TempDir())
	started := make(chan struct{})
	job, err := lab.startJob("image", "image:test", "Downloading", func(ctx context.Context, job *labJob) error {
		close(started)
		<-ctx.Done()
		return ctx.Err()
	})
	if err != nil {
		t.Fatal(err)
	}
	<-started
	if err := lab.cancelJob(job.ID); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if jobs := lab.jobList(); jobs[0].State != "running" {
			if jobs[0].State != "cancelled" || jobs[0].Error != "" {
				t.Fatalf("job=%+v", jobs[0])
			}
			if lab.isBusy("image:test") {
				t.Fatal("the target must be free again")
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the job did not end")
}

// V-04: the lab's own log turns into a reason the page can explain.
func TestFirstBootReason(t *testing.T) {
	if reason := firstBootReason("installing\nregistration failed: 401\n"); !strings.HasPrefix(reason, "the panel refused the Agent's registration") {
		t.Fatalf("reason=%q", reason)
	}
	if reason := firstBootReason("E: Unable to locate package curl"); !strings.HasPrefix(reason, "the machine could not reach the package mirror") {
		t.Fatalf("reason=%q", reason)
	}
	if reason := firstBootReason("all good"); reason != "" {
		t.Fatalf("reason=%q", reason)
	}
}
