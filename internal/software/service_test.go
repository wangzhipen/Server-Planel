package software

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/migration"
	"github.com/dapenginfo/server-panel-v4/internal/taskcenter"
)

func TestCatalogAndBundlePlanAreAllowlisted(t *testing.T) {
	if len(ListCatalog()) < 10 || len(ListBundles()) < 5 {
		t.Fatalf("catalog is incomplete: software=%d bundles=%d", len(ListCatalog()), len(ListBundles()))
	}
	plan, err := BuildBundlePlan("lnmp", "common-lts", nil, "/opt/server-panel/software")
	if err != nil || len(plan.Steps) != 3 || plan.Steps[0].Software != "nginx" || plan.Steps[0].Version != "1.24" {
		t.Fatalf("bundle plan=%#v err=%v", plan, err)
	}
	if _, err := BuildBundlePlan("lnmp", "custom", map[string]string{"nginx": "'; rm -rf /"}, "/opt/server-panel/software"); !errors.Is(err, ErrInvalidVersion) {
		t.Fatalf("unsafe component version err=%v", err)
	}
	if _, err := ValidateTargetDir("/tmp/../etc"); err != nil {
		t.Fatalf("clean absolute target should be accepted: %v", err)
	}
	if _, err := ValidateTargetDir("relative/path"); !errors.Is(err, ErrInvalidTargetDir) {
		t.Fatalf("relative target err=%v", err)
	}
}

func TestServiceUsesTaskCenterAsTheLifecycleRecord(t *testing.T) {
	repository := hosts.NewMemoryRepository(hosts.Host{ID: "linux", Name: "Linux", OS: "linux", ConnectionMode: "agent", Enabled: true})
	migrations, err := migration.Open(filepath.Join(t.TempDir(), "software-task-center.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer migrations.Close()
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err = migrations.Database().Exec(`INSERT INTO users (id,username,role,password_salt,password_hash,enabled,created_at,updated_at) VALUES (?,?,?,?,?,?,?,?)`, "admin", "admin", "admin", "salt", "hash", 1, now, now); err != nil {
		t.Fatal(err)
	}
	if _, err = migrations.Database().Exec(`INSERT INTO hosts (id,name,address,ssh_port,rdp_port,os,environment,monitor_type,connection_mode,credential_id,enabled,created_at,updated_at) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)`, "linux", "Linux", "192.0.2.10", 22, 3389, "linux", "test", "agent", "agent", nil, 1, now, now); err != nil {
		t.Fatal(err)
	}
	center := taskcenter.NewService(taskcenter.NewSQLiteStore(migrations.Database()))
	service := NewService(hosts.NewAccessResolver(repository, nil), NewSQLiteStore(migrations.Database()), preflightExecutor{})
	service.TaskCenter = center
	item, err := service.Create(context.Background(), hosts.User{ID: "admin", Role: "admin"}, "linux", "install", "python", "system", DefaultTargetDir)
	if err != nil {
		t.Fatal(err)
	}
	central, err := center.Get(context.Background(), "admin", "admin", item.ID)
	if err != nil || central.Source != taskcenter.SourceSoftware || central.Status != taskcenter.Queued {
		t.Fatalf("central create=%+v err=%v", central, err)
	}
	if err := service.Start(context.Background(), hosts.User{ID: "admin", Role: "admin"}, item.ID); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		central, err = center.Get(context.Background(), "admin", "admin", item.ID)
		if err == nil && central.Terminal() {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err != nil || central.Status != taskcenter.Success || central.Progress != 100 {
		t.Fatalf("central finish=%+v err=%v", central, err)
	}
}

func TestCatalogJSONUsesCoreContractFieldNames(t *testing.T) {
	payload, err := json.Marshal(ListCatalog()[0])
	if err != nil {
		t.Fatal(err)
	}
	text := string(payload)
	if !strings.Contains(text, `"id":"apache"`) || strings.Contains(text, `"ID"`) {
		t.Fatalf("catalog JSON=%s", text)
	}
}

func TestSearchCatalogFiltersAndMarksExecutorSupport(t *testing.T) {
	result := SearchCatalog(CatalogFilter{Query: "nginx", Page: 1, PageSize: 10})
	if result.Total < 1 || len(result.Items) < 1 || result.Items[0].ID != "nginx" || !result.Items[0].Installable {
		t.Fatalf("catalog search=%+v", result)
	}
	result = SearchCatalog(CatalogFilter{Category: "数据库", Page: 1, PageSize: 2})
	if result.Total < 3 || len(result.Items) != 2 {
		t.Fatalf("database pagination=%+v", result)
	}
}

func TestTaskLifecycleAndRecovery(t *testing.T) {
	migrations, err := migration.Open(filepath.Join(t.TempDir(), "software.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer migrations.Close()
	store := NewSQLiteStore(migrations.Database())
	now := time.Date(2026, 8, 17, 12, 0, 0, 0, time.UTC)
	task, err := store.Create(context.Background(), Task{UserID: "u", HostID: "h", HostName: "Linux", HostAddress: "192.0.2.10", Operation: "install", Software: "nginx", Version: "system", TargetDir: "/opt/server-panel/software", CreatedAt: now})
	if err != nil || task.Status != Pending {
		t.Fatalf("created task=%#v err=%v", task, err)
	}
	running, err := store.MarkRunning(context.Background(), task.ID, now)
	if err != nil || running.Status != Running || running.Attempt != 1 {
		t.Fatalf("running task=%#v err=%v", running, err)
	}
	if _, err := store.UpdateProgress(context.Background(), task.ID, "executing", 45, now); err != nil {
		t.Fatal(err)
	}
	if err := store.AppendLog(context.Background(), task.ID, "stdout", "safe output", now); err != nil {
		t.Fatal(err)
	}
	logs, err := store.Logs(context.Background(), task.ID, 0, 10)
	if err != nil || len(logs) != 1 || logs[0].Message != "safe output" {
		t.Fatalf("logs=%#v err=%v", logs, err)
	}
	if _, err := store.Finish(context.Background(), task.ID, Success, "completed", "", "", "done", nil, now); err != nil {
		t.Fatal(err)
	}
	finished, err := store.Get(context.Background(), task.ID)
	if err != nil || !finished.Terminal() || finished.Progress != 100 {
		t.Fatalf("finished=%#v err=%v", finished, err)
	}

	interrupted, err := store.Create(context.Background(), Task{UserID: "u", HostID: "h", HostName: "Linux", HostAddress: "192.0.2.10", Operation: "install", Software: "redis", Version: "system", TargetDir: "/opt/server-panel/software", CreatedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.MarkRunning(context.Background(), interrupted.ID, now); err != nil {
		t.Fatal(err)
	}
	count, err := store.RecoverInterrupted(context.Background(), now.Add(time.Minute))
	if err != nil || count != 1 {
		t.Fatalf("recovered=%d err=%v", count, err)
	}
}

func TestServiceEnforcesHostAccessAndDirectCommandVocabulary(t *testing.T) {
	repository := hosts.NewMemoryRepository(hosts.Host{ID: "linux", Name: "Linux", Address: "192.0.2.10", OS: "linux", ConnectionMode: "direct", Enabled: true}, hosts.Host{ID: "windows", Name: "Windows", Address: "192.0.2.20", OS: "windows", ConnectionMode: "agent", Enabled: true})
	access := hosts.NewAccessResolver(repository, map[string][]string{"member": {"linux"}})
	migrations, err := migration.Open(filepath.Join(t.TempDir(), "service.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer migrations.Close()
	service := NewService(access, NewSQLiteStore(migrations.Database()), nil)
	task, err := service.Create(context.Background(), hosts.User{ID: "member", Role: "member"}, "linux", "install", "nginx", "system", "")
	if err != nil || task.HostID != "linux" {
		t.Fatalf("create=%#v err=%v", task, err)
	}
	if _, err := service.Create(context.Background(), hosts.User{ID: "member", Role: "member"}, "windows", "install", "nginx", "system", ""); !errors.Is(err, hosts.ErrDenied) {
		t.Fatalf("unauthorized host err=%v", err)
	}
	if _, err := service.Create(context.Background(), hosts.User{ID: "member", Role: "member"}, "linux", "install", "nginx", "latest", ""); !errors.Is(err, ErrInvalidVersion) {
		t.Fatalf("invalid version err=%v", err)
	}
	command, err := packageCommand("install", "nginx")
	if err != nil || !strings.Contains(command, "apt-get") || !strings.Contains(command, "sudo -n") || strings.Contains(command, "rm -rf") {
		t.Fatalf("package command=%q err=%v", command, err)
	}
	if _, err := packageCommand("install", "arbitrary-command"); !errors.Is(err, ErrUnsupportedSoftware) {
		t.Fatalf("arbitrary package err=%v", err)
	}
	upgrade, err := packageCommand("upgrade", "nginx")
	if err != nil || !strings.Contains(upgrade, "--only-upgrade") {
		t.Fatalf("upgrade command=%q err=%v", upgrade, err)
	}
	postgresql, err := packageCommand("install", "postgresql")
	if err != nil || !strings.Contains(postgresql, "postgresql-server") || !strings.Contains(postgresql, "postgresql-setup initdb") {
		t.Fatalf("postgresql package command=%q err=%v", postgresql, err)
	}
	prometheus, err := packageCommand("install", "prometheus")
	if err != nil || !strings.Contains(prometheus, "golang-github-prometheus") || !strings.Contains(prometheus, "yumdownloader") || !strings.Contains(prometheus, "rpm -Uvh --replacepkgs --nodeps") || !strings.Contains(prometheus, "useradd --system") || !strings.Contains(prometheus, "systemctl enable --now prometheus") {
		t.Fatalf("prometheus package command=%q err=%v", prometheus, err)
	}
	composeInstall, err := packageCommand("install", "docker-compose")
	if err != nil || !strings.Contains(composeInstall, "apt-get update") || !strings.Contains(composeInstall, "docker-compose-plugin docker-compose-v2 docker-compose") || !strings.Contains(composeInstall, "apt-get install -y -- \"$selected\"") {
		t.Fatalf("Compose install command=%q err=%v", composeInstall, err)
	}
	composeUpgrade, err := packageCommand("upgrade", "docker-compose")
	if err != nil || !strings.Contains(composeUpgrade, "dpkg-query") || !strings.Contains(composeUpgrade, "apt-get install --only-upgrade") {
		t.Fatalf("Compose upgrade command=%q err=%v", composeUpgrade, err)
	}
	composeRemove, err := packageCommand("uninstall", "docker-compose")
	if err != nil || !strings.Contains(composeRemove, "dpkg-query") || !strings.Contains(composeRemove, "apt-get remove -y") {
		t.Fatalf("Compose removal command=%q err=%v", composeRemove, err)
	}
	composeInventory, err := directInventoryCommand("docker-compose")
	if err != nil || !strings.Contains(composeInventory, "docker-compose-v2") {
		t.Fatalf("Compose inventory command=%q err=%v", composeInventory, err)
	}
}

type blockingExecutor struct{}

type progressExecutor struct{}

func (progressExecutor) Execute(ctx context.Context, _ hosts.User, _ hosts.Host, _ Task, _ func(string, string) error) error {
	for _, value := range []artifactProgress{
		{Stage: string(StageDownloading), DownloadedBytes: 4096, TotalBytes: 8192, Attempt: 1},
		{Stage: string(StageVerifyingArtifact), DownloadedBytes: 8192, TotalBytes: 8192},
		{Stage: string(StageInstalling)},
	} {
		if err := reportArtifactProgress(ctx, value); err != nil {
			return err
		}
	}
	return errors.New("fixture: installer failed after verified download")
}

func TestSoftwareProgressPersistsRealBytesWithoutClaimingInstallSuccess(t *testing.T) {
	db, err := migration.Open(filepath.Join(t.TempDir(), "progress.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	repository := hosts.NewMemoryRepository(hosts.Host{ID: "linux", Enabled: true, OS: "linux", ConnectionMode: "agent"})
	service := NewService(hosts.NewAccessResolver(repository, nil), NewSQLiteStore(db.Database()), progressExecutor{})
	actor := hosts.User{ID: "admin", Role: "admin"}
	task, err := service.Create(context.Background(), actor, "linux", "install", "python", "system", "")
	if err != nil {
		t.Fatal(err)
	}
	if err = service.Start(context.Background(), actor, task.ID); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		task, err = service.Store.Get(context.Background(), task.ID)
		if err != nil {
			t.Fatal(err)
		}
		if task.Status == Failed {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if task.Status != Failed || task.Progress == 100 {
		t.Fatalf("download promoted to install success: %+v", task)
	}
	logs, err := service.Store.Logs(context.Background(), task.ID, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, entry := range logs {
		if entry.Stream != "progress" {
			continue
		}
		var progress artifactProgress
		if json.Unmarshal([]byte(entry.Message), &progress) != nil {
			t.Fatal("invalid structured progress")
		}
		if progress.Stage == string(StageDownloading) && progress.DownloadedBytes == 4096 && progress.TotalBytes == 8192 {
			found = true
		}
	}
	if !found {
		t.Fatal("durable actual byte checkpoint missing")
	}
}

func (blockingExecutor) Execute(ctx context.Context, _ hosts.User, _ hosts.Host, _ Task, _ func(string, string) error) error {
	<-ctx.Done()
	return ctx.Err()
}

type preflightExecutor struct{}

func (preflightExecutor) Execute(context.Context, hosts.User, hosts.Host, Task, func(string, string) error) error {
	return nil
}

func (preflightExecutor) Validate(host hosts.Host, softwareID, version, targetDir string) error {
	if targetDir != DefaultTargetDir || version != "system" {
		return ErrUnsupportedTarget
	}
	if host.ConnectionMode != "agent" || softwareID != "python" {
		return ErrUnsupportedSoftware
	}
	return nil
}

type livePlatformExecutor struct {
	preflightExecutor
	platform Platform
}

func (e livePlatformExecutor) ResolvePlatform(context.Context, hosts.User, hosts.Host) (Platform, error) {
	return e.platform, nil
}

func TestSoftwareCompatibilityUsesAuthorizedLivePlatformFacts(t *testing.T) {
	repository := hosts.NewMemoryRepository(hosts.Host{ID: "direct-ubuntu", Name: "VM", OS: "ubuntu", ConnectionMode: "direct", Enabled: true})
	access := hosts.NewAccessResolver(repository, nil)
	executor := livePlatformExecutor{platform: Platform{OSFamily: "linux", Distribution: "ubuntu", DistributionVersion: "24.04", Architecture: "amd64", PackageManager: "apt", InitSystem: "systemd", Source: "ssh"}}
	service := NewService(access, nil, executor)
	result, err := service.Compatibility(context.Background(), hosts.User{ID: "admin", Role: "admin"}, "direct-ubuntu", "git", "system")
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != AvailabilityInstallable || !result.Supported || result.Platform.Architecture != "amd64" || result.Platform.DistributionVersion != "24.04" {
		t.Fatalf("live platform compatibility=%+v, want installable Ubuntu amd64", result)
	}
}

func TestPreflightUsesHostAccessAndClosedCapabilities(t *testing.T) {
	repository := hosts.NewMemoryRepository(
		hosts.Host{ID: "allowed", Name: "Allowed", OS: "linux", ConnectionMode: "agent", Enabled: true},
		hosts.Host{ID: "denied", Name: "Denied", OS: "linux", ConnectionMode: "agent", Enabled: true},
	)
	access := hosts.NewAccessResolver(repository, map[string][]string{"member": {"allowed"}})
	migrations, err := migration.Open(filepath.Join(t.TempDir(), "preflight.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer migrations.Close()
	service := NewService(access, NewSQLiteStore(migrations.Database()), preflightExecutor{})
	result, err := service.Preflight(context.Background(), hosts.User{ID: "member", Role: "member"}, "allowed", DefaultTargetDir)
	if err != nil || !result.Available || len(result.Software) != 1 || result.Software[0] != "python" {
		t.Fatalf("preflight=%#v err=%v", result, err)
	}
	if _, err := service.Preflight(context.Background(), hosts.User{ID: "member", Role: "member"}, "denied", DefaultTargetDir); !errors.Is(err, hosts.ErrDenied) {
		t.Fatalf("denied preflight err=%v", err)
	}
	result, err = service.Preflight(context.Background(), hosts.User{ID: "member", Role: "member"}, "allowed", DefaultTargetDir, "python", "3.14")
	if err != nil || result.Available || result.Reason == "" {
		t.Fatalf("unsupported selected version preflight=%#v err=%v", result, err)
	}
	result, err = service.Preflight(context.Background(), hosts.User{ID: "member", Role: "member"}, "allowed", "/tmp/other")
	if err != nil || result.Available || result.Reason == "" {
		t.Fatalf("unsupported target preflight=%#v err=%v", result, err)
	}
	withoutStore := NewService(access, nil, preflightExecutor{})
	if _, err := withoutStore.Preflight(context.Background(), hosts.User{ID: "member", Role: "member"}, "allowed", DefaultTargetDir, "python", "system"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("preflight without store err=%v", err)
	}
}

func TestSQLiteStoreCreateBatchRollsBackAllTasks(t *testing.T) {
	migrations, err := migration.Open(filepath.Join(t.TempDir(), "batch.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer migrations.Close()
	store := NewSQLiteStore(migrations.Database())
	task := Task{ID: "duplicate", UserID: "admin", HostID: "linux", HostName: "Linux", Operation: "install", Software: "nginx", Version: "system", TargetDir: DefaultTargetDir}
	if _, err := store.CreateBatch(context.Background(), []Task{task, task}); err == nil {
		t.Fatal("duplicate batch unexpectedly succeeded")
	}
	items, total, err := store.List(context.Background(), Filter{})
	if err != nil || total != 0 || len(items) != 0 {
		t.Fatalf("rolled back batch items=%#v total=%d err=%v", items, total, err)
	}
}

func TestSQLiteStoreCreateRollsBackTaskWhenCreatedEventFails(t *testing.T) {
	migrations, err := migration.Open(filepath.Join(t.TempDir(), "event-failure.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer migrations.Close()
	db := migrations.Database()
	if _, err := db.Exec(`CREATE TRIGGER reject_created_event BEFORE INSERT ON software_task_events BEGIN SELECT RAISE(ABORT, 'injected event failure'); END`); err != nil {
		t.Fatal(err)
	}
	store := NewSQLiteStore(db)
	if _, err := store.Create(context.Background(), Task{ID: "event-rejected", UserID: "admin", HostID: "linux", Operation: "install", Software: "nginx", Version: "system"}); err == nil {
		t.Fatal("created event failure was ignored")
	}
	if _, err := store.Get(context.Background(), "event-rejected"); !errors.Is(err, ErrTaskNotFound) {
		t.Fatalf("failed create left an orphan task: %v", err)
	}
	if _, err := db.Exec(`DROP TRIGGER reject_created_event`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Create(context.Background(), Task{ID: "event-rejected", UserID: "admin", HostID: "linux", Operation: "install", Software: "nginx", Version: "system"}); err != nil {
		t.Fatalf("recovery create: %v", err)
	}
	events, err := store.Events(context.Background(), "event-rejected")
	if err != nil || len(events) != 1 {
		t.Fatalf("created task/event mismatch: %v %v", events, err)
	}
}

type bundleExecutor struct {
	mu       sync.Mutex
	called   []string
	failOn   string
	finished chan string
}

func (e *bundleExecutor) Execute(_ context.Context, _ hosts.User, _ hosts.Host, task Task, _ func(string, string) error) error {
	e.mu.Lock()
	e.called = append(e.called, task.Software)
	e.mu.Unlock()
	e.finished <- task.Software
	if task.Software == e.failOn {
		return errors.New("simulated bundle step failure")
	}
	return nil
}

func (e *bundleExecutor) Validate(_ hosts.Host, _ string, version, targetDir string) error {
	if version != "system" || targetDir != DefaultTargetDir {
		return ErrInvalidVersion
	}
	return nil
}

func TestDeployBundleRunsAllowlistedTasksInPlanOrder(t *testing.T) {
	repository := hosts.NewMemoryRepository(hosts.Host{ID: "linux", Name: "Linux", OS: "linux", ConnectionMode: "agent", Enabled: true})
	migrations, err := migration.Open(filepath.Join(t.TempDir(), "bundle.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer migrations.Close()
	executor := &bundleExecutor{finished: make(chan string, 3)}
	service := NewService(hosts.NewAccessResolver(repository, nil), NewSQLiteStore(migrations.Database()), executor)
	deployment, err := service.DeployBundle(context.Background(), hosts.User{ID: "admin", Role: "admin"}, "linux", "lnmp", "stable", nil, DefaultTargetDir)
	if err != nil || len(deployment.Tasks) != 3 {
		t.Fatalf("deployment=%#v err=%v", deployment, err)
	}
	order := make([]string, 0, 3)
	for range deployment.Tasks {
		select {
		case item := <-executor.finished:
			order = append(order, item)
		case <-time.After(3 * time.Second):
			t.Fatal("bundle deployment did not execute")
		}
	}
	if got, want := strings.Join(order, ","), "nginx,php,mysql"; got != want {
		t.Fatalf("bundle execution order=%q want=%q", got, want)
	}
	deadline := time.Now().Add(10 * time.Second)
	for _, task := range deployment.Tasks {
		for {
			current, readErr := service.Store.Get(context.Background(), task.ID)
			if readErr == nil && current.Status == Success {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("task=%#v err=%v", current, readErr)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
}

func TestDeployBundleCancelsRemainingTasksAfterFailure(t *testing.T) {
	repository := hosts.NewMemoryRepository(hosts.Host{ID: "linux", Name: "Linux", OS: "linux", ConnectionMode: "agent", Enabled: true})
	migrations, err := migration.Open(filepath.Join(t.TempDir(), "bundle-failure.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer migrations.Close()
	executor := &bundleExecutor{failOn: "php", finished: make(chan string, 3)}
	service := NewService(hosts.NewAccessResolver(repository, nil), NewSQLiteStore(migrations.Database()), executor)
	deployment, err := service.DeployBundle(context.Background(), hosts.User{ID: "admin", Role: "admin"}, "linux", "lnmp", "stable", nil, DefaultTargetDir)
	if err != nil || len(deployment.Tasks) != 3 {
		t.Fatalf("deployment=%#v err=%v", deployment, err)
	}
	for index := 0; index < 2; index++ {
		select {
		case <-executor.finished:
		case <-time.After(3 * time.Second):
			t.Fatal("bundle failure path did not execute")
		}
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		current, readErr := service.Store.Get(context.Background(), deployment.Tasks[2].ID)
		if readErr == nil && current.Status == Cancelled {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	current, _ := service.Store.Get(context.Background(), deployment.Tasks[2].ID)
	t.Fatalf("remaining task was not cancelled: %#v", current)
}

func TestServiceMarksTimedOutDeployment(t *testing.T) {
	repository := hosts.NewMemoryRepository(hosts.Host{ID: "linux", Name: "Linux", Address: "192.0.2.10", OS: "linux", ConnectionMode: "direct", Enabled: true})
	access := hosts.NewAccessResolver(repository, nil)
	migrations, err := migration.Open(filepath.Join(t.TempDir(), "timeout.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer migrations.Close()
	service := NewService(access, NewSQLiteStore(migrations.Database()), blockingExecutor{})
	service.Timeout = 20 * time.Millisecond
	task, err := service.Create(context.Background(), hosts.User{ID: "admin", Role: "admin"}, "linux", "install", "nginx", "system", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := service.Start(context.Background(), hosts.User{ID: "admin", Role: "admin"}, task.ID); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		current, readErr := service.Store.Get(context.Background(), task.ID)
		if readErr == nil && current.Terminal() {
			if current.Status != Failed || current.ErrorCode != "TASK_TIMEOUT" {
				t.Fatalf("terminal task=%#v", current)
			}
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	current, _ := service.Store.Get(context.Background(), task.ID)
	t.Fatalf("deployment did not reach timeout: %#v", current)
}

func TestServiceRejectsExecutorUnsupportedCapabilitiesBeforePersisting(t *testing.T) {
	repository := hosts.NewMemoryRepository(hosts.Host{ID: "windows", Name: "Windows", Address: "192.0.2.20", OS: "windows", ConnectionMode: "agent", Enabled: true})
	access := hosts.NewAccessResolver(repository, nil)
	migrations, err := migration.Open(filepath.Join(t.TempDir(), "capability.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer migrations.Close()
	service := NewService(access, NewSQLiteStore(migrations.Database()), &RouterExecutor{Agent: &AgentExecutor{}})
	user := hosts.User{ID: "admin", Role: "admin"}
	if _, err := service.Create(context.Background(), user, "windows", "install", "apache", "system", ""); !errors.Is(err, ErrUnsupportedSoftware) {
		t.Fatalf("unsupported Windows catalog item err=%v", err)
	}
	if _, err := service.Create(context.Background(), user, "windows", "install", "python", "system", "/tmp/custom"); !errors.Is(err, ErrUnsupportedTarget) {
		t.Fatalf("unsupported target err=%v", err)
	}
}

type resumingMarket struct{ replay chan int }

func (resumingMarket) ExecuteMarket(context.Context, hosts.User, hosts.Host, Task, func(string, string) error, func(string) error) (string, error) {
	return "", errors.New("must not launch again")
}

func (m resumingMarket) ResumeMarket(_ context.Context, _ hosts.User, _ hosts.Host, _ Task, replay int, log func(string, string) error, _ func(string) error) (string, error) {
	_ = log("stdout", "after restart")
	m.replay <- replay
	return "resumed", nil
}

func TestRecoverInterruptedResumesMarketTasks(t *testing.T) {
	repository := hosts.NewMemoryRepository(hosts.Host{ID: "h", Name: "Linux", OS: "linux", ConnectionMode: "agent", Enabled: true})
	migrations, err := migration.Open(filepath.Join(t.TempDir(), "resume.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer migrations.Close()
	store := NewSQLiteStore(migrations.Database())
	now := time.Now().UTC()
	market, err := store.Create(context.Background(), Task{UserID: "u", HostID: "h", Operation: "install", Software: "market:redis", Version: "7", TargetDir: "/opt/server-panel/apps", CreatedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	other, err := store.Create(context.Background(), Task{UserID: "u", HostID: "h", Operation: "install", Software: "redis", Version: "system", TargetDir: "/opt/server-panel/software", CreatedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{market.ID, other.ID} {
		if _, err := store.MarkRunning(context.Background(), id, now); err != nil {
			t.Fatal(err)
		}
	}
	for _, line := range []struct{ stream, message string }{{"system", "start"}, {"stage", "downloading"}, {"stdout", "a"}, {"system", "poll failed"}, {"warning", "WARN: b"}} {
		if err := store.AppendLog(context.Background(), market.ID, line.stream, line.message, now); err != nil {
			t.Fatal(err)
		}
	}
	replay := make(chan int, 1)
	service := NewService(hosts.NewAccessResolver(repository, nil), store, preflightExecutor{})
	service.Market = resumingMarket{replay: replay}
	count, err := service.RecoverInterrupted(context.Background())
	if err != nil || count != 1 {
		t.Fatalf("interrupted=%d err=%v", count, err)
	}
	select {
	case got := <-replay:
		if got != 3 {
			t.Fatalf("replay=%d, want 3", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("market task was not resumed")
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		current, _ := store.Get(context.Background(), market.ID)
		if current.Status == Success && current.Message == "resumed" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("resumed task = %+v", current)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if stopped, _ := store.Get(context.Background(), other.ID); stopped.Status != Failed || stopped.Phase != "interrupted" {
		t.Fatalf("other task = %+v", stopped)
	}
}
