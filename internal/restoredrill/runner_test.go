package restoredrill

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/backupcenter"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

var admin = hosts.User{ID: "u-admin", Role: "admin"}

type fakeSandbox struct {
	mu        sync.Mutex
	info      SandboxInfo
	fit       string
	createErr error
	deleteErr error
	events    []string
	deleted   []string
}

func (f *fakeSandbox) Info(context.Context) SandboxInfo { return f.info }
func (f *fakeSandbox) Fit(context.Context, Need) (string, string) {
	return f.fit, ""
}
func (f *fakeSandbox) Create(_ context.Context, _ hosts.User, drillID string, _ Need) (backupcenter.DrillGuest, error) {
	f.record("create")
	if f.createErr != nil {
		return backupcenter.DrillGuest{}, f.createErr
	}
	return backupcenter.DrillGuest{Sandbox: f.info.ID, Ref: "vm-" + drillID, HostID: "host-drill", Name: "drill-1"}, nil
}
func (f *fakeSandbox) Egress(_ context.Context, _ hosts.User, _ backupcenter.DrillGuest, mode string, _ []string) (bool, error) {
	f.record("egress:" + mode)
	return true, nil
}
func (f *fakeSandbox) Delete(_ context.Context, _ hosts.User, guest backupcenter.DrillGuest) error {
	f.record("delete")
	if f.deleteErr != nil {
		return f.deleteErr
	}
	f.mu.Lock()
	f.deleted = append(f.deleted, guest.Ref)
	f.mu.Unlock()
	return nil
}
func (f *fakeSandbox) record(event string) {
	f.mu.Lock()
	f.events = append(f.events, event)
	f.mu.Unlock()
}
func (f *fakeSandbox) log() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return strings.Join(f.events, ",")
}

type fakePanel struct {
	mu      sync.Mutex
	scripts []string
	probe   string
	tables  string
	counts  string
	files   string
	status  string
	block   chan struct{} // the install step waits on it
	sites   []Site
}

func (p *fakePanel) Shell(ctx context.Context, _ hosts.User, hostID, script string, _ time.Duration) (string, int, error) {
	p.mu.Lock()
	p.scripts = append(p.scripts, script)
	p.mu.Unlock()
	switch {
	case strings.Contains(script, "apt-get"):
		if p.block != nil {
			select {
			case <-p.block:
			case <-ctx.Done():
				return "", -1, ctx.Err()
			}
		}
		return "", 0, nil
	case strings.Contains(script, "PROBE"):
		return "PROBE " + nonEmpty(p.probe, "no"), 0, nil
	case strings.Contains(script, "LOCKED"):
		return "LOCKED", 0, nil
	case strings.Contains(script, "RESTORED"):
		return "RESTORED", 0, nil
	case strings.Contains(script, "SHOW TABLES"), strings.Contains(script, "pg_tables"):
		return p.tables, 0, nil
	case strings.Contains(script, "SELECT COUNT"):
		return p.counts, 0, nil
	case strings.Contains(script, "find "):
		return p.files, 0, nil
	case strings.Contains(script, "STARTED"):
		return "STARTED", 0, nil
	case strings.Contains(script, "curl -s"):
		return nonEmpty(p.status, "200"), 0, nil
	}
	return "", 0, nil
}
func (p *fakePanel) Push(_ context.Context, _ hosts.User, _ string, _ string, name string) (string, error) {
	return "/var/tmp/" + name, nil
}
func (p *fakePanel) Family(context.Context, hosts.User, string) string { return "Ubuntu" }
func (p *fakePanel) Sites(context.Context, hosts.User, string) []Site  { return p.sites }
func (p *fakePanel) Deny(context.Context) []string                     { return []string{"113.44.208.126"} }
func (p *fakePanel) order() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	marks := []string{}
	for _, script := range p.scripts {
		switch {
		case strings.Contains(script, "apt-get"):
			marks = append(marks, "install")
		case strings.Contains(script, "PROBE"):
			marks = append(marks, "probe")
		case strings.Contains(script, "QUIET"):
			marks = append(marks, "cut")
		case strings.Contains(script, "LOCKED"):
			marks = append(marks, "lock")
		case strings.Contains(script, "RESTORED"):
			marks = append(marks, "restore")
		}
	}
	return strings.Join(marks, ",")
}

type fakeBackups struct {
	policy   backupcenter.Policy
	item     backupcenter.Artifact
	none     bool
	local    bool
	manifest backupcenter.Manifest
	noMan    bool
	store    *backupcenter.MemoryDrillStore
}

func (b *fakeBackups) Policy(context.Context, hosts.User, string) (backupcenter.Policy, error) {
	return b.policy, nil
}
func (b *fakeBackups) Policies(context.Context) ([]backupcenter.Policy, error) {
	return []backupcenter.Policy{b.policy}, nil
}
func (b *fakeBackups) Latest(context.Context, hosts.User, string) (backupcenter.Artifact, bool, error) {
	return b.item, !b.none, nil
}
func (b *fakeBackups) Manifest(context.Context, backupcenter.Artifact) (backupcenter.Manifest, error) {
	if b.noMan {
		return backupcenter.Manifest{}, errors.New("unreadable")
	}
	return b.manifest, nil
}
func (b *fakeBackups) Open(context.Context, backupcenter.Artifact) (string, func(), error) {
	return "/backups/x", func() {}, nil
}
func (b *fakeBackups) Local(backupcenter.Artifact) bool { return b.local }
func (b *fakeBackups) Save(ctx context.Context, drill backupcenter.Drill) error {
	return b.store.SaveDrill(ctx, drill)
}
func (b *fakeBackups) Get(ctx context.Context, id string) (backupcenter.Drill, error) {
	return b.store.GetDrill(ctx, id)
}
func (b *fakeBackups) List(ctx context.Context, policyID string, limit int) ([]backupcenter.Drill, error) {
	return b.store.ListDrills(ctx, policyID, limit)
}

func databaseSetup() (*Runner, *fakeSandbox, *fakePanel, *fakeBackups) {
	sandbox := &fakeSandbox{info: SandboxInfo{ID: "server", Kind: "server", Name: "KVM", Ready: true}}
	panel := &fakePanel{tables: "T orders\nT users", counts: "C orders 100\nC users 10"}
	backups := &fakeBackups{
		policy:   backupcenter.Policy{ID: "p1", Name: "shop db", Enabled: true, Schedule: "daily", Source: backupcenter.Source{Kind: backupcenter.SourceDatabase, HostID: "web01", Engine: "mysql", Database: "shop"}},
		item:     backupcenter.Artifact{ID: "a1", Name: "shop-1.sql", Size: 1 << 20, Path: "/backups/a1.sql", State: backupcenter.ArtifactSucceeded},
		local:    true,
		manifest: backupcenter.Manifest{Kind: "database", Tables: map[string]int64{"orders": 102, "users": 10}},
		store:    backupcenter.NewMemoryDrillStore(),
	}
	runner := &Runner{Backups: backups, Panel: panel, Sandboxes: func(context.Context) []Sandbox { return []Sandbox{sandbox} }}
	return runner, sandbox, panel, backups
}

func finished(t *testing.T, runner *Runner, backups *fakeBackups, id string) backupcenter.Drill {
	t.Helper()
	runner.Drain()
	drill, err := backups.store.GetDrill(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return drill
}

func TestDatabaseDrillPassesAndLeavesNothing(t *testing.T) {
	runner, sandbox, panel, backups := databaseSetup()
	started, err := runner.Start(context.Background(), admin, "p1", "manual")
	if err != nil || started.Status != backupcenter.DrillRunning {
		t.Fatalf("start: %+v %v", started, err)
	}
	drill := finished(t, runner, backups, started.ID)
	if drill.Status != backupcenter.DrillPassed || !drill.OK || drill.Cleanup != "done" || drill.Guest != nil {
		t.Fatalf("drill: %+v", drill)
	}
	if got := sandbox.log(); got != "create,egress:internet,egress:none,delete" {
		t.Fatalf("sandbox events: %s", got)
	}
	// Outbound is cut and checked before anything restored runs.
	if got := panel.order(); got != "lock,install,cut,probe,restore" {
		t.Fatalf("script order: %s", got)
	}
	for _, step := range drill.Steps {
		if !step.OK || step.Pending {
			t.Fatalf("step: %+v", step)
		}
	}
	if drill.SandboxKind != "server" || drill.Mode != backupcenter.DrillModeVM {
		t.Fatalf("report: %+v", drill)
	}
}

func TestDatabaseDrillNamesMissingTableAndRows(t *testing.T) {
	runner, sandbox, panel, backups := databaseSetup()
	panel.tables, panel.counts = "T orders", "C orders 50"
	started, _ := runner.Start(context.Background(), admin, "p1", "manual")
	drill := finished(t, runner, backups, started.ID)
	if drill.Status != backupcenter.DrillFailed || drill.Cleanup != "done" || len(sandbox.deleted) != 1 {
		t.Fatalf("drill: %+v", drill)
	}
	text := ""
	for _, step := range drill.Steps {
		if !step.OK {
			text += step.Key + ":" + step.Detail + ";"
		}
	}
	if !strings.Contains(text, "tablesMissing:") || !strings.Contains(text, "users") || !strings.Contains(text, "orders 102 → 50") {
		t.Fatalf("failures: %s", text)
	}
}

func TestFilesDrillHashMismatchAndSite(t *testing.T) {
	runner, _, panel, backups := databaseSetup()
	backups.policy.Source = backupcenter.Source{Kind: backupcenter.SourceFiles, HostID: "web01", Path: "/var/www/site"}
	backups.manifest = backupcenter.Manifest{Kind: "files", Files: 2, Samples: []backupcenter.FileSample{{Path: "site/index.html", SHA256: "aa"}, {Path: "site/b.txt", SHA256: "bb"}}}
	panel.files = "N 2\nH aa site/index.html\nH bb site/b.txt"
	panel.sites = []Site{{Domain: "www.example.com", Root: "/var/www/site"}, {Domain: "other.example.com", Root: "/srv/other"}, {Domain: "bad;name", Root: "/var/www/site"}}
	started, _ := runner.Start(context.Background(), admin, "p1", "manual")
	drill := finished(t, runner, backups, started.ID)
	if drill.Status != backupcenter.DrillPassed {
		t.Fatalf("drill: %+v", drill.Steps)
	}
	sites := 0
	for _, step := range drill.Steps {
		if step.Key == "siteHome" {
			sites++
		}
	}
	if sites != 1 {
		t.Fatalf("only the site under the backed-up directory is checked: %+v", drill.Steps)
	}
	panel.files = "N 2\nH aa site/index.html\nH XX site/b.txt"
	started, _ = runner.Start(context.Background(), admin, "p1", "manual")
	drill = finished(t, runner, backups, started.ID)
	if drill.Status != backupcenter.DrillFailed {
		t.Fatalf("hash mismatch passed: %+v", drill.Steps)
	}
	found := false
	for _, step := range drill.Steps {
		found = found || (step.Key == "hashesOff" && strings.Contains(step.Detail, "site/b.txt"))
	}
	if !found {
		t.Fatalf("hash failure not named: %+v", drill.Steps)
	}
}

// A PHP home page that needs a database outside this drill passes when a
// static file from the backup is served; otherwise it fails.
func TestPHPSiteFallsBackToStaticFile(t *testing.T) {
	runner, _, panel, backups := databaseSetup()
	backups.policy.Source = backupcenter.Source{Kind: backupcenter.SourceFiles, HostID: "web01", Path: "/var/www/wp"}
	backups.manifest = backupcenter.Manifest{Kind: "files", Files: 1, Samples: []backupcenter.FileSample{{Path: "wp/readme.html", SHA256: "aa"}}}
	panel.files = "N 1\nH aa wp/readme.html"
	panel.sites = []Site{{Domain: "blog.example.com", Root: "/var/www/wp", PHP: true}}
	panel.status = "500"
	started, _ := runner.Start(context.Background(), admin, "p1", "manual")
	drill := finished(t, runner, backups, started.ID)
	if drill.Status != backupcenter.DrillFailed {
		t.Fatalf("500 everywhere passed: %+v", drill.Steps)
	}
}

func TestOutboundStillOpenStopsBeforeRestore(t *testing.T) {
	runner, sandbox, panel, backups := databaseSetup()
	panel.probe = "yes"
	started, _ := runner.Start(context.Background(), admin, "p1", "manual")
	drill := finished(t, runner, backups, started.ID)
	if drill.Status != backupcenter.DrillFailed || strings.Contains(panel.order(), "restore") || len(sandbox.deleted) != 1 {
		t.Fatalf("drill %+v order %s", drill.Status, panel.order())
	}
}

func TestCancelTimeoutAndCleanupFailure(t *testing.T) {
	runner, sandbox, panel, backups := databaseSetup()
	panel.block = make(chan struct{})
	started, _ := runner.Start(context.Background(), admin, "p1", "manual")
	for deadline := time.Now().Add(5 * time.Second); !strings.Contains(sandbox.log(), "egress:internet"); {
		if time.Now().After(deadline) {
			t.Fatal("drill did not reach the install step")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := runner.Start(context.Background(), admin, "p1", "manual"); !errors.Is(err, ErrBusy) {
		t.Fatalf("second drill: %v", err)
	}
	if err := runner.Cancel(context.Background(), hosts.User{ID: "m", Role: "member"}, started.ID); !errors.Is(err, ErrForbidden) {
		t.Fatalf("member cancel: %v", err)
	}
	if err := runner.Cancel(context.Background(), admin, started.ID); err != nil {
		t.Fatal(err)
	}
	drill := finished(t, runner, backups, started.ID)
	if drill.Status != backupcenter.DrillCancelled || drill.Cleanup != "done" || len(sandbox.deleted) != 1 {
		t.Fatalf("cancelled: %+v", drill)
	}
	if err := runner.Cancel(context.Background(), admin, started.ID); !errors.Is(err, ErrFinished) {
		t.Fatalf("cancel twice: %v", err)
	}

	runner.Timeout = 50 * time.Millisecond
	started, _ = runner.Start(context.Background(), admin, "p1", "manual")
	drill = finished(t, runner, backups, started.ID)
	if drill.Status != backupcenter.DrillFailed || drill.Cleanup != "done" || len(sandbox.deleted) != 2 {
		t.Fatalf("timeout: %+v", drill)
	}
	if drill.Steps[len(drill.Steps)-1].Key != "timeout" || drill.Steps[len(drill.Steps)-2].Pending {
		t.Fatalf("timeout step: %+v", drill.Steps)
	}

	runner.Timeout = 0
	close(panel.block)
	sandbox.deleteErr = errors.New("libvirt refused")
	started, _ = runner.Start(context.Background(), admin, "p1", "manual")
	drill = finished(t, runner, backups, started.ID)
	if drill.Cleanup != "failed" || drill.Guest == nil || !strings.Contains(drill.CleanupDetail, "libvirt") {
		t.Fatalf("cleanup failure: %+v", drill)
	}
	sandbox.deleteErr = nil
	retried, err := runner.RetryCleanup(context.Background(), admin, drill.ID)
	if err != nil || retried.Cleanup != "done" || retried.Guest != nil {
		t.Fatalf("retry cleanup: %+v %v", retried, err)
	}
}

func TestRestartRecoveryRemovesTheMachine(t *testing.T) {
	runner, sandbox, _, backups := databaseSetup()
	_ = backups.store.SaveDrill(context.Background(), backupcenter.Drill{ID: "d-old", PolicyID: "p1", Mode: backupcenter.DrillModeVM, Status: backupcenter.DrillRunning, UserID: "u-admin", At: time.Now(), Guest: &backupcenter.DrillGuest{Sandbox: "server", Ref: "vm-old", HostID: "h"}, Steps: []backupcenter.DrillStep{{Key: "software", Pending: true}}})
	runner.Recover(context.Background(), func(id string) hosts.User { return hosts.User{ID: id, Role: "admin"} })
	drill, _ := backups.store.GetDrill(context.Background(), "d-old")
	if drill.Status != backupcenter.DrillFailed || drill.Cleanup != "done" || len(sandbox.deleted) != 1 || sandbox.deleted[0] != "vm-old" {
		t.Fatalf("recovered: %+v deleted %v", drill, sandbox.deleted)
	}
	for _, step := range drill.Steps {
		if step.Pending {
			t.Fatalf("pending step left: %+v", step)
		}
	}
	if last := drill.Steps[len(drill.Steps)-1]; len(drill.Steps) != 1 || last.Key != "restart" {
		t.Fatalf("the restart must be the reason: %+v", drill.Steps)
	}
}

func TestSkipReasons(t *testing.T) {
	cases := map[string]func(*Runner, *fakeSandbox, *fakeBackups){
		SkipNoSandbox: func(r *Runner, _ *fakeSandbox, _ *fakeBackups) {
			r.Sandboxes = func(context.Context) []Sandbox { return nil }
		},
		SkipCapacity:    func(_ *Runner, s *fakeSandbox, _ *fakeBackups) { s.fit = SkipCapacity },
		SkipNoTemplate:  func(_ *Runner, s *fakeSandbox, _ *fakeBackups) { s.fit = SkipNoTemplate },
		SkipBattery:     func(_ *Runner, s *fakeSandbox, _ *fakeBackups) { s.info.Ready, s.info.Reason = false, SkipBattery },
		SkipTooLarge:    func(_ *Runner, _ *fakeSandbox, b *fakeBackups) { b.item.Size = DefaultMaxBytes + 1 },
		SkipNotLocal:    func(_ *Runner, _ *fakeSandbox, b *fakeBackups) { b.local = false },
		SkipUnsupported: func(_ *Runner, _ *fakeSandbox, b *fakeBackups) { b.policy.Source.Kind = backupcenter.SourceApplication },
		SkipNoBackup:    func(_ *Runner, _ *fakeSandbox, b *fakeBackups) { b.none = true },
	}
	for reason, setup := range cases {
		runner, sandbox, _, backups := databaseSetup()
		setup(runner, sandbox, backups)
		drill, err := runner.Start(context.Background(), admin, "p1", "scheduled")
		if err != nil || drill.Status != backupcenter.DrillSkipped || drill.Skip != reason {
			t.Fatalf("%s: %+v %v", reason, drill, err)
		}
		if strings.Contains(sandbox.log(), "create") {
			t.Fatalf("%s: a machine was made", reason)
		}
	}
	runner, _, _, _ := databaseSetup()
	if _, err := runner.Start(context.Background(), hosts.User{ID: "m", Role: "member"}, "p1", "manual"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("member: %v", err)
	}
}

func TestMonthlyScheduleAndSkipStreak(t *testing.T) {
	runner, _, _, backups := databaseSetup()
	day := time.Date(2026, 11, 16, 14, 0, 0, 0, time.Local)
	runner.Now = func() time.Time { return day }
	if _, ran := runner.RunDue(context.Background(), admin); ran {
		t.Fatal("ran in the afternoon")
	}
	night := time.Date(2026, 11, 17, 3, 0, 0, 0, time.Local)
	runner.Now = func() time.Time { return night }
	drill, ran := runner.RunDue(context.Background(), admin)
	if !ran || drill.Trigger != "scheduled" {
		t.Fatalf("night run: %+v %v", drill, ran)
	}
	runner.Drain()
	if _, ran := runner.RunDue(context.Background(), admin); ran {
		t.Fatal("ran twice in a month")
	}
	runner.Now = func() time.Time { return night.Add(31 * 24 * time.Hour) }
	if _, ran := runner.RunDue(context.Background(), admin); !ran {
		t.Fatal("not due after a month")
	}
	runner.Drain()
	drills := []backupcenter.Drill{
		{Mode: backupcenter.DrillModeVM, Status: backupcenter.DrillSkipped},
		{Mode: backupcenter.DrillModeArchive, Status: backupcenter.DrillPassed},
		{Mode: backupcenter.DrillModeVM, Status: backupcenter.DrillSkipped},
		{Mode: backupcenter.DrillModeVM, Status: backupcenter.DrillSkipped},
		{Mode: backupcenter.DrillModeVM, Status: backupcenter.DrillPassed},
	}
	if got := SkipStreak(drills); got != 3 {
		t.Fatalf("streak: %d", got)
	}
	_ = backups
}

func TestScriptsQuoteAndUseNoTabs(t *testing.T) {
	scripts := []string{
		installScript(Software{Engine: "postgresql", Web: true, PHP: true}),
		lockScript("internet", []string{"113.44.208.126"}), lockScript("none", nil), probeScript(), quietScript(),
		restoreFilesScript("/var/tmp/it's.tgz", "/var/www/site"),
		filesCheckScript("/var/www/site", []backupcenter.FileSample{{Path: "site/x'y.txt"}}),
		restoreDatabaseScript("mysql", "shop", "/var/tmp/d.sql"), restoreDatabaseScript("postgresql", "shop", "/var/tmp/d.sql"),
		listTablesScript("mysql", "shop"), countScript("postgresql", "shop", []string{"orders", "bad name;"}),
		siteScript([]Site{{Domain: "a.example.com", Root: "/var/www/a"}}), requestScript("a.example.com", "/"),
	}
	for _, script := range scripts {
		if strings.Contains(script, "\t") {
			t.Fatalf("tab in script:\n%s", script)
		}
	}
	if !strings.Contains(scripts[5], `'/var/tmp/it'"'"'s.tgz'`) {
		t.Fatalf("quote: %s", scripts[5])
	}
	if strings.Contains(scripts[10], "bad name") {
		t.Fatalf("unsafe table name counted: %s", scripts[10])
	}
	count, hashes := parseFilesCheck("N 12\r\nH abc site/a b.txt\nM site/gone")
	if count != 12 || hashes["site/a b.txt"] != "abc" || hashes["site/gone"] != "" {
		t.Fatalf("parse: %d %v", count, hashes)
	}
	if family("Ubuntu 22.04") != "debian" || family("Rocky Linux 9") != "rhel" || family("") != "" {
		t.Fatal("family")
	}
	if staticSample("/var/www/wp", "/var/www/wp", []backupcenter.FileSample{{Path: "wp/index.php"}, {Path: "wp/css/a.css"}}) != "/css/a.css" {
		t.Fatal("static sample")
	}
}

// Retrying a stranded machine's cleanup after a restart keeps the drill's
// own duration and clears the old failure.
func TestRestartCleanupKeepsTheDuration(t *testing.T) {
	runner, sandbox, _, backups := databaseSetup()
	_ = backups.store.SaveDrill(context.Background(), backupcenter.Drill{ID: "d-stuck", PolicyID: "p1", Mode: backupcenter.DrillModeVM, Status: backupcenter.DrillFailed, UserID: "u-admin", At: time.Now().Add(-2 * time.Hour), DurationMs: 900000, Cleanup: "failed", CleanupDetail: "offline", Guest: &backupcenter.DrillGuest{Sandbox: "server", Ref: "vm-stuck", HostID: "h"}, Steps: []backupcenter.DrillStep{{Key: "rowsOff"}}})
	runner.Recover(context.Background(), func(id string) hosts.User { return hosts.User{ID: id, Role: "admin"} })
	drill, _ := backups.store.GetDrill(context.Background(), "d-stuck")
	if drill.DurationMs != 900000 || drill.Cleanup != "done" || drill.CleanupDetail != "" || drill.Guest != nil || len(sandbox.deleted) != 1 {
		t.Fatalf("recovered: %+v deleted %v", drill, sandbox.deleted)
	}
}

func TestRetryCleanupForgetsAMachineWhoseSandboxIsGone(t *testing.T) {
	runner, _, _, backups := databaseSetup()
	admin := hosts.User{ID: "u-admin", Role: "admin"}
	_ = backups.store.SaveDrill(context.Background(), backupcenter.Drill{ID: "d-gone", PolicyID: "p1", Mode: backupcenter.DrillModeVM, Status: backupcenter.DrillFailed, Cleanup: "failed", UserID: "u-admin", At: time.Now(), Guest: &backupcenter.DrillGuest{Sandbox: "client:gone", Ref: "vm-1", HostID: "h-drill", Name: "drill-x"}})
	if _, err := runner.RetryCleanup(context.Background(), admin, "d-gone"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("without Forget: %v", err)
	}
	forgotten := ""
	runner.Forget = func(_ context.Context, _ hosts.User, hostID, _ string) error { forgotten = hostID; return nil }
	drill, err := runner.RetryCleanup(context.Background(), admin, "d-gone")
	if err != nil || drill.Cleanup != "done" || drill.Guest != nil || forgotten != "h-drill" {
		t.Fatalf("forgot: %+v %v %q", drill, err, forgotten)
	}
}
