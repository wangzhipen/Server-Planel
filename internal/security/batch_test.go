package security

import (
	"context"
	"encoding/base64"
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

func waitTask(t *testing.T, tasks *taskcenter.Service, id string) taskcenter.Task {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		task, err := tasks.Get(context.Background(), "u1", "admin", id)
		if err == nil && task.Terminal() {
			return task
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("batch did not finish")
	return taskcenter.Task{}
}

func newBatchService(t *testing.T) (*Service, *taskcenter.Service) {
	t.Helper()
	ctx := context.Background()
	database, err := migration.Open(filepath.Join(t.TempDir(), "panel.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	db := database.Database()
	if _, err := db.Exec(`INSERT INTO users (id,username,role,password_salt,password_hash,enabled,created_at,updated_at) VALUES ('u1','u1','admin','salt','hash',1,'2026-01-01','2026-01-01')`); err != nil {
		t.Fatal(err)
	}
	// The legacy SQLite schema lists task sources in a CHECK constraint;
	// production PostgreSQL has none. Rebuild the test table with "security".
	var schema string
	if err := db.QueryRow(`SELECT sql FROM sqlite_master WHERE type='table' AND name='tasks'`).Scan(&schema); err != nil {
		t.Fatal(err)
	}
	schema = strings.Replace(schema, "'backup')", "'backup','security')", 1)
	for _, statement := range []string{`PRAGMA foreign_keys=OFF`, `PRAGMA legacy_alter_table=ON`, `ALTER TABLE tasks RENAME TO tasks_legacy`, schema, `DROP TABLE tasks_legacy`, `PRAGMA foreign_keys=ON`} {
		if _, err := db.Exec(statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
	store, err := NewStore(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	tasks := taskcenter.NewService(taskcenter.NewSQLiteStore(db))
	service := NewService(store, nil)
	service.Tasks = tasks
	tasks.RegisterSourceAdapter(taskcenter.SourceSecurity, TaskAdapter{Service: service})
	return service, tasks
}

func TestBatchRunsHostsIsolatesFailuresAndRetriesOnlyFailedHosts(t *testing.T) {
	ctx := context.Background()
	service, tasks := newBatchService(t)
	service.Hosts = func(context.Context) []HostRef {
		return []HostRef{{ID: "good", Name: "good", Enabled: true}, {ID: "bad", Name: "bad", Enabled: true}}
	}
	broken := true
	calls := map[string]int{}
	service.Runner = func(_ context.Context, hostID, script string, _ time.Duration) (string, int, error) {
		calls[hostID]++
		if hostID == "bad" && broken {
			return "", -1, errors.New("host unreachable")
		}
		return "lynis\t1\t3.1\nclamav\t0\t\nfail2ban\t0\t0\t0\n", 0, nil
	}
	actor := hosts.User{ID: "u1", Role: "admin"}
	if _, err := service.StartBatch(ctx, actor, "u1", "nope", "", []string{"good"}); err == nil {
		t.Fatal("unknown action accepted")
	}
	if _, err := service.StartBatch(ctx, actor, "u1", "tools", "", []string{"ghost"}); err == nil {
		t.Fatal("unknown host accepted")
	}
	task, err := service.StartBatch(ctx, actor, "u1", "tools", "", []string{"good", "bad", "good"})
	if err != nil {
		t.Fatal(err)
	}
	done := waitTask(t, tasks, task.ID)
	if done.Status != taskcenter.Failed || !strings.Contains(done.Message, "成功 1 · 失败 1") || done.Progress != 100 {
		t.Fatalf("task=%+v", done)
	}
	stages, err := tasks.Stages(ctx, "u1", "admin", task.ID)
	if err != nil || len(stages) != 2 || stages[0].Status != "success" || stages[1].Status != "failed" || !strings.Contains(stages[1].Message, "unreachable") {
		t.Fatalf("stages=%+v err=%v", stages, err)
	}
	broken = false
	before := calls["good"]
	retried, err := tasks.Retry(ctx, "u1", "admin", task.ID)
	if err != nil {
		t.Fatal(err)
	}
	again := waitTask(t, tasks, retried.ID)
	if again.Status != taskcenter.Success || calls["good"] != before {
		t.Fatalf("retry=%+v goodCalls=%d->%d", again, before, calls["good"])
	}
}

func TestAgentUpgradeBatchGoesOnPastAHostThatFailedBeforeAnyChange(t *testing.T) {
	ctx := context.Background()
	service, tasks := newBatchService(t)
	release := AgentRelease{Version: "v1.1.0-new-r73", AgentSHA: strings.Repeat("c", 64)}
	service.AgentRelease = func() AgentRelease { return release }
	service.Hosts = func(context.Context) []HostRef {
		return []HostRef{{ID: "off", Name: "off", Mode: "agent", Enabled: true}, {ID: "current", Name: "current", Mode: "agent", Enabled: true}}
	}
	service.Agent = func(_ context.Context, id string) (AgentInfo, error) {
		if id == "off" {
			return AgentInfo{AgentID: "agent-1", Version: "v1.1.0-old-r40", Status: "offline"}, nil
		}
		return AgentInfo{AgentID: "agent-2", Version: release.Version, Status: "online"}, nil
	}
	task, err := service.StartBatch(ctx, hosts.User{ID: "u1", Role: "admin"}, "u1", "agent-upgrade", "", []string{"off", "current"})
	if err != nil {
		t.Fatal(err)
	}
	done := waitTask(t, tasks, task.ID)
	stages, _ := tasks.Stages(ctx, "u1", "admin", task.ID)
	if done.Status != taskcenter.Failed || len(stages) != 2 || stages[0].Status != "failed" || stages[1].Status != "success" {
		t.Fatalf("task=%+v stages=%+v", done, stages)
	}
}

func TestClipKeepsWholeCharacters(t *testing.T) {
	if got := clip("升级失败", 5); got != "升" {
		t.Fatalf("clip=%q", got)
	}
}

func TestAHostWhoseUpgradeCouldNotStartSaysWhy(t *testing.T) {
	ctx := context.Background()
	service, tasks := newBatchService(t)
	release := AgentRelease{Version: "v1.1.0-new-r73", AgentSHA: strings.Repeat("c", 64), WindowsSHA: strings.Repeat("d", 64)}
	service.AgentRelease = func() AgentRelease { return release }
	service.Hosts = func(context.Context) []HostRef {
		return []HostRef{{ID: "win", Name: "win", Mode: "agent", OS: "Windows 11", Enabled: true}}
	}
	service.Agent = func(context.Context, string) (AgentInfo, error) {
		return AgentInfo{AgentID: "agent-1", Version: "v1.1.0-old-r40", Status: "online"}, nil
	}
	service.WindowsUpgrade = func(context.Context, string, string) error { return errors.New("agent tunnel session is unavailable") }
	task, err := service.StartBatch(ctx, hosts.User{ID: "u1", Role: "admin"}, "u1", "agent-upgrade", "", []string{"win"})
	if err != nil {
		t.Fatal(err)
	}
	waitTask(t, tasks, task.ID)
	rows, _, err := service.AgentVersions(ctx)
	if err != nil || len(rows) != 1 {
		t.Fatalf("rows=%+v err=%v", rows, err)
	}
	failure := rows[0].LastFailure
	if !rows[0].Upgradable || failure == nil || !failure.Unchanged || !strings.Contains(failure.Error, "tunnel") {
		t.Fatalf("row %+v failure %+v", rows[0], failure)
	}
}

func TestAgentRolloutPlanIsCheckedAndSplitIntoWaves(t *testing.T) {
	plan, err := ParseAgentRollout("")
	if err != nil || plan.staged() || len(plan.waves(3)) != 3 {
		t.Fatalf("plain plan=%+v err=%v", plan, err)
	}
	for _, bad := range []string{"x", `{"canary":-1}`, `{"batchSize":21}`, `{"soakSeconds":99999}`, `{"canary":1,"extra":1}`} {
		if _, err := ParseAgentRollout(bad); !errors.Is(err, ErrInvalid) {
			t.Fatalf("%s accepted: %v", bad, err)
		}
	}
	plan, err = ParseAgentRollout(`{"canary":1,"batchSize":2,"soakSeconds":30}`)
	if err != nil {
		t.Fatal(err)
	}
	waves := plan.waves(6)
	if len(waves) != 4 || len(waves[0]) != 1 || len(waves[1]) != 2 || len(waves[3]) != 1 || waves[3][0] != 5 {
		t.Fatalf("waves=%v", waves)
	}
	if plan.waveLabel(0, 4) != "金丝雀" || plan.waveLabel(2, 4) != "第 3/4 批" {
		t.Fatal("labels")
	}
	service, _ := newBatchService(t)
	service.Hosts = func(context.Context) []HostRef { return []HostRef{{ID: "a", Name: "a", Mode: "agent", Enabled: true}} }
	if _, err := service.StartBatch(context.Background(), hosts.User{ID: "u1", Role: "admin"}, "u1", "agent-upgrade", `{"batchSize":0.5}`, []string{"a"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("bad plan started: %v", err)
	}
}

// fakeFleet upgrades hosts instantly: the host worker reports success and
// the panel sees the new version on the next heartbeat, unless the host is
// set to break.
type fakeFleet struct {
	mu       sync.Mutex
	release  AgentRelease
	agents   map[string]AgentInfo
	jobs     map[string]string // job id -> host
	order    []string          // hosts in the order their upgrades started
	rollback map[string]bool   // the new version does not connect; the host restores
	sicken   map[string]bool   // the new version connects, then goes offline
	uploads  map[string]string
}

func newFakeFleet(service *Service, ids ...string) *fakeFleet {
	fleet := &fakeFleet{release: AgentRelease{Version: "v1.2.0-new-r80", AgentSHA: strings.Repeat("c", 64)}, agents: map[string]AgentInfo{}, jobs: map[string]string{}, rollback: map[string]bool{}, sicken: map[string]bool{}, uploads: map[string]string{}}
	refs := []HostRef{}
	for _, id := range ids {
		refs = append(refs, HostRef{ID: id, Name: id, Mode: "agent", OS: "linux", Enabled: true})
		fleet.agents[id] = AgentInfo{AgentID: "agent-" + id, Version: "v1.1.0-old-r40", Status: "online", LastHeartbeat: time.Now()}
	}
	service.AgentRelease = func() AgentRelease { return fleet.release }
	service.Hosts = func(context.Context) []HostRef { return refs }
	service.Agent = func(_ context.Context, id string) (AgentInfo, error) {
		fleet.mu.Lock()
		defer fleet.mu.Unlock()
		info, ok := fleet.agents[id]
		if !ok {
			return AgentInfo{}, errors.New("no agent")
		}
		return info, nil
	}
	service.Runner = func(_ context.Context, hostID, script string, _ time.Duration) (string, int, error) {
		fleet.mu.Lock()
		defer fleet.mu.Unlock()
		if strings.Contains(script, "printf '%s' '") && strings.Contains(payloadNoT(script), "__RC__") {
			if fleet.rollback[hostID] {
				return "__RC__ 41\n__MSG__ 新版本启动后没有连上面板，已自动恢复旧版本\n", 0, nil
			}
			info := fleet.agents[hostID]
			info.Version = fleet.release.Version
			if fleet.sicken[hostID] {
				info.Status = "offline"
			}
			fleet.agents[hostID] = info
			return "__RC__ 0\n__MSG__ 已升级\n", 0, nil
		}
		switch {
		case strings.HasSuffix(script, "&& echo __OK__"):
			if strings.Contains(script, "cat > ") {
				fleet.uploads[hostID] = ""
			}
			fleet.uploads[hostID] += script[strings.Index(script, "printf '%s' '")+len("printf '%s' '") : strings.Index(script, "' | $S sh")]
			return "__OK__\n", 0, nil
		case strings.Contains(script, "base64 -d ") && strings.Contains(script, ".part"):
			decoded, _ := base64.StdEncoding.DecodeString(fleet.uploads[hostID])
			return fwHelperSumOf(string(decoded)) + "\n", 0, nil
		}
		fleet.order = append(fleet.order, hostID)
		return "__STARTED__\n", 0, nil
	}
	return fleet
}

func fastRollout(t *testing.T) {
	t.Helper()
	poll, check := agentUpgradePollEvery, rolloutCheckEvery
	agentUpgradePollEvery, rolloutCheckEvery = 5*time.Millisecond, 5*time.Millisecond
	t.Cleanup(func() { agentUpgradePollEvery, rolloutCheckEvery = poll, check })
}

func stageStatuses(t *testing.T, tasks *taskcenter.Service, taskID string) []string {
	t.Helper()
	stages, err := tasks.Stages(context.Background(), "u1", "admin", taskID)
	if err != nil {
		t.Fatal(err)
	}
	out := make([]string, len(stages))
	for _, stage := range stages {
		out[stage.Sequence] = stage.Status
	}
	return out
}

func TestAgentRolloutUpgradesTheCanaryThenBatches(t *testing.T) {
	fastRollout(t)
	ctx := context.Background()
	service, tasks := newBatchService(t)
	fleet := newFakeFleet(service, "h1", "h2", "h3", "h4", "h5")
	task, err := service.StartBatch(ctx, hosts.User{ID: "u1", Role: "admin"}, "u1", "agent-upgrade", `{"canary":1,"batchSize":2,"soakSeconds":0}`, []string{"h1", "h2", "h3", "h4", "h5"})
	if err != nil {
		t.Fatal(err)
	}
	done := waitTask(t, tasks, task.ID)
	if done.Status != taskcenter.Success || !strings.Contains(done.Message, "成功 5") {
		t.Fatalf("task=%+v", done)
	}
	if len(fleet.order) != 5 || fleet.order[0] != "h1" {
		t.Fatalf("order=%v", fleet.order)
	}
	logs, _ := tasks.Logs(ctx, "u1", "admin", task.ID, 0, 100)
	text := ""
	for _, line := range logs {
		text += line.Message + "\n"
	}
	if !strings.Contains(text, "金丝雀：h1") || !strings.Contains(text, "第 2/3 批：h2、h3") || !strings.Contains(text, "开始下一批") {
		t.Fatalf("logs=%s", text)
	}
}

func TestAgentRolloutStopsWhenTheCanaryRollsBack(t *testing.T) {
	fastRollout(t)
	ctx := context.Background()
	service, tasks := newBatchService(t)
	fleet := newFakeFleet(service, "h1", "h2", "h3")
	fleet.rollback["h1"] = true
	task, err := service.StartBatch(ctx, hosts.User{ID: "u1", Role: "admin"}, "u1", "agent-upgrade", `{"canary":1,"batchSize":2}`, []string{"h1", "h2", "h3"})
	if err != nil {
		t.Fatal(err)
	}
	done := waitTask(t, tasks, task.ID)
	statuses := stageStatuses(t, tasks, task.ID)
	if done.Status != taskcenter.Failed || strings.Join(statuses, ",") != "failed,cancelled,cancelled" || len(fleet.order) != 1 {
		t.Fatalf("task=%+v stages=%v order=%v", done, statuses, fleet.order)
	}
	if !strings.Contains(done.Message, "金丝雀") || !strings.Contains(done.Message, "已自动恢复旧版本") {
		t.Fatalf("message=%q", done.Message)
	}
	stages, _ := tasks.Stages(ctx, "u1", "admin", task.ID)
	if !strings.Contains(stages[1].Message, "金丝雀有主机失败，已停止") {
		t.Fatalf("stage=%+v", stages[1])
	}
}

func TestAgentRolloutStopsWhenAnUpgradedHostTurnsUnhealthy(t *testing.T) {
	fastRollout(t)
	ctx := context.Background()
	service, tasks := newBatchService(t)
	fleet := newFakeFleet(service, "h1", "h2", "h3", "h4")
	fleet.sicken["h3"] = true
	task, err := service.StartBatch(ctx, hosts.User{ID: "u1", Role: "admin"}, "u1", "agent-upgrade", `{"canary":1,"batchSize":2,"soakSeconds":1}`, []string{"h1", "h2", "h3", "h4"})
	if err != nil {
		t.Fatal(err)
	}
	done := waitTask(t, tasks, task.ID)
	statuses := stageStatuses(t, tasks, task.ID)
	// h3 upgraded but went offline: h2 and h3 ran together, h4 never starts.
	if done.Status != taskcenter.Failed || strings.Join(statuses, ",") != "success,success,failed,cancelled" {
		t.Fatalf("task=%+v stages=%v", done, statuses)
	}
	if !strings.Contains(done.Message, "检查没有通过") || !strings.Contains(done.Message, "离线") {
		t.Fatalf("message=%q", done.Message)
	}
	for _, host := range fleet.order {
		if host == "h4" {
			t.Fatal("h4 upgraded after a failed batch")
		}
	}
}

func TestAgentRolloutCancelDuringSoakKeepsTheRestUntouched(t *testing.T) {
	fastRollout(t)
	ctx := context.Background()
	service, tasks := newBatchService(t)
	fleet := newFakeFleet(service, "h1", "h2")
	task, err := service.StartBatch(ctx, hosts.User{ID: "u1", Role: "admin"}, "u1", "agent-upgrade", `{"canary":1,"soakSeconds":600}`, []string{"h1", "h2"})
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		fleet.mu.Lock()
		started, upgraded := len(fleet.order), fleet.agents["h1"].Version == fleet.release.Version
		fleet.mu.Unlock()
		if started == 1 && upgraded {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond)
	if _, err := tasks.Cancel(ctx, "u1", "admin", task.ID); err != nil {
		t.Fatal(err)
	}
	done := waitTask(t, tasks, task.ID)
	statuses := stageStatuses(t, tasks, task.ID)
	if done.Status != taskcenter.Cancelled || statuses[1] != "cancelled" || len(fleet.order) != 1 {
		t.Fatalf("task=%+v stages=%v order=%v", done, statuses, fleet.order)
	}
}
