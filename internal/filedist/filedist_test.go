package filedist

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

type memoryStore struct {
	mu     sync.Mutex
	values map[string]string
}

func (m *memoryStore) Get(_ context.Context, key string) (string, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	value, ok := m.values[key]
	return value, ok, nil
}

func (m *memoryStore) SetMany(_ context.Context, values map[string]string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for key, value := range values {
		m.values[key] = value
	}
	return nil
}

// fakeHosts gives each host its own folder and runs the scripts there with
// absolute paths moved under it, so the real scripts are what is tested.
type fakeHosts struct {
	t      *testing.T
	root   string
	copies []string
	mu     sync.Mutex
}

func (f *fakeHosts) dir(hostID string) string { return filepath.Join(f.root, hostID) }

func (f *fakeHosts) exec(_ context.Context, hostID, script string, _ time.Duration) (string, error) {
	// The shell sees Git Bash paths on Windows (/c/Users/...).
	dir := filepath.ToSlash(f.dir(hostID))
	if runtime.GOOS == "windows" && len(dir) > 2 && dir[1] == ':' {
		dir = "/" + strings.ToLower(dir[:1]) + dir[2:]
	}
	script = strings.ReplaceAll(script, "'/srv", "'"+dir+"/srv")
	cmd := exec.Command("sh", "-c", script)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func (f *fakeHosts) copy(_ context.Context, _, sourceHost, sourcePath, targetHost, targetPath string, size int64, sum string) error {
	f.mu.Lock()
	f.copies = append(f.copies, targetHost+":"+strings.TrimPrefix(targetPath, "/srv/"))
	f.mu.Unlock()
	data, err := os.ReadFile(filepath.Join(f.dir(sourceHost), sourcePath))
	if err != nil {
		return err
	}
	if int64(len(data)) != size {
		return errors.New("size changed")
	}
	target := filepath.Join(f.dir(targetHost), targetPath)
	if _, err := os.Stat(target); err == nil {
		return errors.New("target already exists")
	}
	return os.WriteFile(target, data, 0o640)
}

func write(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func waitRun(t *testing.T, service *Service, id string) Job {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		jobs, _ := service.List(context.Background())
		for _, job := range jobs {
			if job.ID == id && job.LastRun != nil && job.LastRun.Status != "running" {
				return job
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("run did not finish")
	return Job{}
}

func TestDistributionCopiesOnlyWhatDiffers(t *testing.T) {
	for _, tool := range []string{"sh", "sha256sum", "stat", "find"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " not available")
		}
	}
	hosts := &fakeHosts{t: t, root: t.TempDir()}
	write(t, filepath.Join(hosts.dir("src"), "srv/site/index.html"), "<h1>new</h1>")
	write(t, filepath.Join(hosts.dir("src"), "srv/site/css/app.css"), "body{}")
	write(t, filepath.Join(hosts.dir("src"), "srv/site/it's here.txt"), "quote")
	// web1 has the old page and a file of its own; web2 has nothing yet.
	write(t, filepath.Join(hosts.dir("web1"), "srv/www/index.html"), "<h1>old</h1>")
	write(t, filepath.Join(hosts.dir("web1"), "srv/www/css/app.css"), "body{}")
	write(t, filepath.Join(hosts.dir("web1"), "srv/www/local.conf"), "keep")
	if err := os.MkdirAll(filepath.Join(hosts.dir("web2"), "srv"), 0o755); err != nil {
		t.Fatal(err)
	}
	var audited []string
	service := &Service{Store: &memoryStore{values: map[string]string{}}, Exec: hosts.exec, Copy: hosts.copy,
		Allowed: func(_ context.Context, _, hostID string) bool { return hostID != "secret" },
		Record: func(_, action, _, target string, err error) {
			audited = append(audited, action+" "+target+" "+errString(err))
		}}
	ctx := context.Background()
	job, err := service.Save(ctx, "u1", Job{Name: "site", SourceHostID: "src", SourcePath: "/srv/site/", Targets: []string{"web1", "web2", "web1"}, Destination: "/srv/www"})
	if err != nil {
		t.Fatal(err)
	}
	if job.SourcePath != "/srv/site" || len(job.Targets) != 2 {
		t.Fatalf("job = %+v", job)
	}
	if _, err := service.Start(ctx, job.ID, "manual"); err != nil {
		t.Fatal(err)
	}
	done := waitRun(t, service, job.ID)
	run := done.LastRun
	if run.Status != "done" || run.Files != 3 {
		t.Fatalf("run = %+v", run)
	}
	byHost := map[string]HostResult{}
	for _, result := range run.Hosts {
		byHost[result.HostID] = result
	}
	if byHost["web1"].Copied != 2 || byHost["web1"].Unchanged != 1 || byHost["web2"].Copied != 3 {
		t.Fatalf("hosts = %+v", run.Hosts)
	}
	for host, want := range map[string]map[string]string{
		"web1": {"index.html": "<h1>new</h1>", "css/app.css": "body{}", "local.conf": "keep", "it's here.txt": "quote"},
		"web2": {"index.html": "<h1>new</h1>", "css/app.css": "body{}"},
	} {
		for rel, body := range want {
			data, err := os.ReadFile(filepath.Join(hosts.dir(host), "srv/www", rel))
			if err != nil || string(data) != body {
				t.Errorf("%s %s = %q %v", host, rel, data, err)
			}
		}
	}
	// No temporary copies are left.
	_ = filepath.Walk(hosts.root, func(path string, _ os.FileInfo, _ error) error {
		if strings.Contains(path, ".sp-dist-") {
			t.Errorf("left %s", path)
		}
		return nil
	})
	if len(audited) != 1 || audited[0] != "file.distribute site " {
		t.Errorf("audit = %v", audited)
	}

	// A second run finds nothing to copy.
	hosts.copies = nil
	if _, err := service.Start(ctx, job.ID, "manual"); err != nil {
		t.Fatal(err)
	}
	again := waitRun(t, service, job.ID)
	if again.LastRun.Status != "done" || len(hosts.copies) != 0 || again.LastRun.Hosts[0].Unchanged != 3 {
		t.Fatalf("second run = %+v, copies %v", again.LastRun, hosts.copies)
	}
}

func TestDistributionOfOneFileAndFailures(t *testing.T) {
	for _, tool := range []string{"sh", "sha256sum", "stat"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " not available")
		}
	}
	hosts := &fakeHosts{t: t, root: t.TempDir()}
	write(t, filepath.Join(hosts.dir("src"), "srv/nginx.conf"), "worker 4;")
	if err := os.MkdirAll(filepath.Join(hosts.dir("ok"), "srv"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(hosts.dir("bad"), "srv"), 0o755); err != nil {
		t.Fatal(err)
	}
	service := &Service{Store: &memoryStore{values: map[string]string{}}, Exec: hosts.exec,
		Copy: func(ctx context.Context, userID, sourceHost, sourcePath, targetHost, targetPath string, size int64, sum string) error {
			if targetHost == "bad" {
				return errors.New("agent offline")
			}
			return hosts.copy(ctx, userID, sourceHost, sourcePath, targetHost, targetPath, size, sum)
		}}
	ctx := context.Background()
	job, err := service.Save(ctx, "u1", Job{Name: "conf", SourceHostID: "src", SourcePath: "/srv/nginx.conf", Targets: []string{"ok", "bad"}, Destination: "/srv/etc", IntervalMinutes: 30})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Start(ctx, job.ID, "schedule"); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Start(ctx, job.ID, "manual"); !errors.Is(err, ErrRunning) {
		t.Errorf("second start: %v", err)
	}
	done := waitRun(t, service, job.ID)
	if done.LastRun.Status != "partial" || done.LastRun.Trigger != "schedule" {
		t.Fatalf("run = %+v", done.LastRun)
	}
	if data, _ := os.ReadFile(filepath.Join(hosts.dir("ok"), "srv/etc/nginx.conf")); string(data) != "worker 4;" {
		t.Errorf("ok host got %q", data)
	}
	if bad := done.LastRun.Hosts[1]; bad.Status != "failed" || !strings.Contains(bad.Error, "agent offline") {
		t.Errorf("bad host = %+v", bad)
	}

	// A missing source fails the run without touching targets.
	missing, _ := service.Save(ctx, "u1", Job{Name: "gone", SourceHostID: "src", SourcePath: "/srv/nope", Targets: []string{"ok"}, Destination: "/srv/etc"})
	_, _ = service.Start(ctx, missing.ID, "manual")
	if run := waitRun(t, service, missing.ID).LastRun; run.Status != "failed" || run.Error != "来源路径不存在" {
		t.Errorf("missing source run = %+v", run)
	}
}

func TestDistributionChecksWhatItSaves(t *testing.T) {
	service := &Service{Store: &memoryStore{values: map[string]string{}}, Allowed: func(_ context.Context, _, hostID string) bool { return hostID != "secret" }}
	ctx := context.Background()
	for name, job := range map[string]Job{
		"no name":        {SourceHostID: "a", SourcePath: "/x", Targets: []string{"b"}, Destination: "/y"},
		"relative":       {Name: "n", SourceHostID: "a", SourcePath: "x", Targets: []string{"b"}, Destination: "/y"},
		"dot dot":        {Name: "n", SourceHostID: "a", SourcePath: "/x/../etc", Targets: []string{"b"}, Destination: "/y"},
		"root":           {Name: "n", SourceHostID: "a", SourcePath: "/x", Targets: []string{"b"}, Destination: "/"},
		"no targets":     {Name: "n", SourceHostID: "a", SourcePath: "/x", Destination: "/y"},
		"same place":     {Name: "n", SourceHostID: "a", SourcePath: "/x", Targets: []string{"a"}, Destination: "/x"},
		"short interval": {Name: "n", SourceHostID: "a", SourcePath: "/x", Targets: []string{"b"}, Destination: "/y", IntervalMinutes: 5},
		"no access":      {Name: "n", SourceHostID: "a", SourcePath: "/x", Targets: []string{"secret"}, Destination: "/y"},
	} {
		if _, err := service.Save(ctx, "u", job); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := service.Delete(ctx, "nope"); !errors.Is(err, ErrUnknown) {
		t.Errorf("delete unknown: %v", err)
	}
}

func TestDueFollowsTheInterval(t *testing.T) {
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	jobs := []Job{
		{ID: "manual", CreatedAt: now.Add(-48 * time.Hour)},
		{ID: "new", IntervalMinutes: 60, CreatedAt: now.Add(-61 * time.Minute)},
		{ID: "recent", IntervalMinutes: 60, CreatedAt: now.Add(-48 * time.Hour), LastRun: &Run{Status: "done", StartedAt: now.Add(-30 * time.Minute)}},
		{ID: "late", IntervalMinutes: 60, CreatedAt: now.Add(-48 * time.Hour), LastRun: &Run{Status: "failed", StartedAt: now.Add(-2 * time.Hour)}},
		{ID: "paused", IntervalMinutes: 60, Paused: true, CreatedAt: now.Add(-48 * time.Hour)},
		{ID: "busy", IntervalMinutes: 15, CreatedAt: now.Add(-48 * time.Hour), LastRun: &Run{Status: "running", StartedAt: now.Add(-2 * time.Hour)}},
	}
	ids := []string{}
	for _, job := range Due(jobs, now) {
		ids = append(ids, job.ID)
	}
	if strings.Join(ids, ",") != "new,late" {
		t.Errorf("due = %v", ids)
	}
}

func TestParseManifestRefusesOddPaths(t *testing.T) {
	sum := strings.Repeat("a", 64)
	files, kind, more, problem := parseManifest("KIND dir\nF|" + sum + "|3|./a/b.txt\nF|" + sum + "|3|../x\nF|" + sum + "|3|/etc/passwd\nF|" + sum + "|3|a/x.sp-dist-1\nF|short|3|c\nMORE\nDONE\n")
	if kind != "dir" || !more || problem != "" || len(files) != 1 || files[0].rel != "a/b.txt" {
		t.Errorf("files %+v kind %q more %v problem %q", files, kind, more, problem)
	}
	if _, _, _, problem := parseManifest("KIND dir\n"); problem == "" {
		t.Error("an unfinished script passed")
	}
}
