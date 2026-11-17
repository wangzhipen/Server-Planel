package remedy

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/alerthub"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/taskcenter"
)

func TestBuiltinRunbookCommandsAreValidShell(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("no sh")
	}
	for _, item := range Templates() {
		if !strings.HasPrefix(item.ID, builtinPrefix) || item.Category == "" || len(item.Actions) == 0 {
			t.Fatalf("template %s is incomplete", item.ID)
		}
		for _, step := range item.Actions {
			for _, script := range []string{step.Command, step.Check, step.Rollback} {
				if script == "" {
					continue
				}
				if strings.Contains(script, "\t") {
					t.Fatalf("%s: tab in %q", item.ID, script)
				}
				if out, err := exec.Command("sh", "-n", "-c", script).CombinedOutput(); err != nil {
					t.Fatalf("%s: %q: %v %s", item.ID, script, err, out)
				}
			}
		}
	}
}

func TestStrongMatchPicksTheBuiltinForAnAlert(t *testing.T) {
	cases := map[string][2]string{
		"builtin:disk-cleanup":            {"monitor", "告警触发 · 磁盘使用率 · web01"},
		"builtin:clock-sync":              {"clock", "web03 的系统时间慢了约 7 分钟"},
		"builtin:restart-failed-services": {"monitor", "告警触发 · 失败的服务数 · web01"},
	}
	for want, alert := range cases {
		if got, ok := strongMatch(alert[0], alert[1]); !ok || got.ID != want {
			t.Fatalf("%v: %s %v", alert, got.ID, ok)
		}
	}
	if _, ok := strongMatch("security", "磁盘被篡改"); ok {
		t.Fatal("a builtin matched an alert from a source it is not for")
	}
}

func TestAutoFixesOnlyWhatTheSettingsAllow(t *testing.T) {
	service, hub, _, tasks := setup(t)
	ctx := context.Background()
	settings := Autonomy{Actions: map[string]string{CategoryDisk: "auto"}, Hosts: []string{"h1"}}
	service.Autonomy = func(context.Context) Autonomy { return settings }
	fire := func(host string) alerthub.Event {
		decision := hub.Fire(ctx, alerthub.Signal{Source: "monitor", Key: "disk-percent:" + host, Level: "warning", Title: "告警触发 · 磁盘使用率 · " + host, HostID: host})
		event, _ := hub.Get(ctx, decision.EventID)
		return event
	}
	other := fire("h2")
	service.Auto(other)
	if got, _ := hub.Get(ctx, other.ID); got.Remediation != nil {
		t.Fatal("fixed a host not in the list")
	}
	event := fire("h1")
	service.Auto(event)
	got, _ := hub.Get(ctx, event.ID)
	if got.Remediation == nil || !got.Remediation.Auto || got.Remediation.RunbookID != "builtin:disk-cleanup" {
		t.Fatalf("remediation %+v", got.Remediation)
	}
	tasks.mu.Lock()
	tasks.status = "failed"
	tasks.mu.Unlock()
	waitStatus(t, hub, event.ID, "failed")
	// After an automatic fix failed, the next alert is recorded as skipped
	// with the reason, not tried again.
	hub.Fire(ctx, alerthub.Signal{Source: "monitor", Key: "disk-percent:h1", Resolved: true})
	again := fire("h1")
	service.Auto(again)
	if got, _ := hub.Get(ctx, again.ID); got.Remediation == nil || got.Remediation.Status != "skipped" || !strings.Contains(got.Remediation.Note, "24") {
		t.Fatalf("same fix retried after a failure: %+v", got.Remediation)
	}
	if len(service.Runner.(*fakeRunner).started) != 1 {
		t.Fatalf("runs: %v", service.Runner.(*fakeRunner).started)
	}
	settings.Actions[CategoryDisk] = "suggest"
	service.auto, service.failed = nil, nil
	service.Now = func() time.Time { return time.Now().Add(25 * time.Hour) }
	hub.Fire(ctx, alerthub.Signal{Source: "monitor", Key: "disk-percent:h1", Resolved: true})
	third := fire("h1")
	service.Auto(third)
	if got, _ := hub.Get(ctx, third.ID); got.Remediation != nil {
		t.Fatal("fixed although the category is suggest-only")
	}
}

func TestAutoFixHardLimits(t *testing.T) {
	service, hub, _, _ := setup(t)
	ctx := context.Background()
	settings := Autonomy{Actions: map[string]string{CategoryDisk: ModeAuto}, Hosts: []string{"h1", "h2"}, MaxPerHour: 1}
	service.Autonomy = func(context.Context) Autonomy { return settings }
	held := map[string]string{"h2": "主机已隔离"}
	service.Hold = func(_ context.Context, hostID string) string { return held[hostID] }
	n := 0
	fire := func(host, title string) alerthub.Event {
		n++
		decision := hub.Fire(ctx, alerthub.Signal{Source: "monitor", Key: fmt.Sprintf("k%d:%s", n, host), Level: "warning", Title: title, HostID: host})
		event, _ := hub.Get(ctx, decision.EventID)
		return event
	}
	runner := service.Runner.(*fakeRunner)

	// An isolated host (or one whose AI access is not full) is skipped.
	isolated := fire("h2", "磁盘使用率 · h2")
	service.Auto(isolated)
	if got, _ := hub.Get(ctx, isolated.ID); got.Remediation == nil || got.Remediation.Status != "skipped" || got.Remediation.Note != "主机已隔离" || len(runner.started) != 0 {
		t.Fatalf("held host: %+v %v", got.Remediation, runner.started)
	}
	// One fix an hour on h1: the second alert of another kind is skipped.
	first := fire("h1", "磁盘使用率 · h1")
	service.Auto(first)
	if len(runner.started) != 1 {
		t.Fatalf("first fix: %v", runner.started)
	}
	settings.Actions[CategoryServices] = ModeAuto
	second := fire("h1", "失败的服务 · h1")
	service.Auto(second)
	if got, _ := hub.Get(ctx, second.ID); got.Remediation == nil || got.Remediation.Status != "skipped" || !strings.Contains(got.Remediation.Note, "上限") || len(runner.started) != 1 {
		t.Fatalf("hourly limit: %+v %v", got.Remediation, runner.started)
	}
	// The same alert is never fixed twice by itself.
	current, _ := hub.Get(ctx, first.ID)
	service.auto, service.starts = nil, nil
	service.Auto(current)
	if len(runner.started) != 1 {
		t.Fatalf("the same alert ran twice: %v", runner.started)
	}
}

func TestAutoFixDryRunRunsNothing(t *testing.T) {
	service, hub, _, _ := setup(t)
	ctx := context.Background()
	service.Autonomy = func(context.Context) Autonomy {
		return Autonomy{Actions: map[string]string{CategoryDisk: ModeDryRun}, Hosts: []string{"h1"}}
	}
	decision := hub.Fire(ctx, alerthub.Signal{Source: "monitor", Key: "dry:h1", Level: "warning", Title: "磁盘使用率 · h1", HostID: "h1"})
	event, _ := hub.Get(ctx, decision.EventID)
	service.Auto(event)
	got, _ := hub.Get(ctx, event.ID)
	if got.Remediation == nil || got.Remediation.Status != "dryrun" || !strings.Contains(got.Remediation.Note, "清理") || len(service.Runner.(*fakeRunner).started) != 0 {
		t.Fatalf("dry run: %+v %v", got.Remediation, service.Runner.(*fakeRunner).started)
	}
}

func TestOnlyL2RunbooksRunByThemselves(t *testing.T) {
	for _, item := range Templates() {
		if item.Risk != "L2" {
			t.Fatalf("%s: built-in runbooks that may run by themselves must be L2, got %q", item.ID, item.Risk)
		}
	}
	service, hub, _, _ := setup(t)
	ctx := context.Background()
	service.Autonomy = func(context.Context) Autonomy {
		return Autonomy{Actions: map[string]string{CategoryDisk: ModeAuto}, Hosts: []string{"h1"}}
	}
	saved := templates[0].Risk
	templates[0].Risk = "L3"
	defer func() { templates[0].Risk = saved }()
	decision := hub.Fire(ctx, alerthub.Signal{Source: "monitor", Key: "l3:h1", Level: "warning", Title: "磁盘使用率 · h1", HostID: "h1"})
	event, _ := hub.Get(ctx, decision.EventID)
	service.Auto(event)
	if got, _ := hub.Get(ctx, event.ID); got.Remediation != nil || len(service.Runner.(*fakeRunner).started) != 0 {
		t.Fatalf("an L3 runbook ran by itself: %+v", got.Remediation)
	}
}

type fakeK8s struct{ started []string }

func (f *fakeK8s) Start(_ context.Context, _ hosts.User, _, action string, event alerthub.Event) (taskcenter.Task, error) {
	f.started = append(f.started, action+"@"+event.Key)
	return taskcenter.Task{ID: "task-k8s", Status: taskcenter.Running}, nil
}

func TestK8sAlertsRunTheClusterFixAutomatically(t *testing.T) {
	service, hub, _, _ := setup(t)
	ctx := context.Background()
	clusters := &fakeK8s{}
	service.K8s = clusters
	runner := service.Runner.(*fakeRunner)
	service.Autonomy = func(context.Context) Autonomy {
		return Autonomy{Actions: map[string]string{CategoryK8sPodRestart: ModeAuto, CategoryDocker: ModeAuto}, Hosts: []string{"k1"}}
	}
	decision := hub.Fire(ctx, alerthub.Signal{Source: "k8s", Key: "0123456789abcdef01234567", Level: "warning", Title: "[K8s prod] Pod 反复崩溃", Text: "shop/web-1 web", HostID: "k1"})
	event, _ := hub.Get(ctx, decision.EventID)
	if got, ok := strongMatch("k8s", event.Title); !ok || got.Category != CategoryK8sPodRestart {
		t.Fatalf("strong match %s %v", got.ID, ok)
	}
	service.Auto(event)
	if len(clusters.started) != 1 || clusters.started[0] != "pod_restart@0123456789abcdef01234567" || len(runner.started) != 0 {
		t.Fatalf("k8s %v host %v", clusters.started, runner.started)
	}
	// A host alert never gets a cluster fix, by hand either.
	_, _, host, _ := setup(t)
	if _, _, err := service.Remediate(ctx, hosts.User{ID: "admin", Role: "admin"}, host, builtinPrefix+"k8s-pod-restart", "h1", 3); err == nil {
		t.Fatal("a cluster fix ran for a host alert")
	}
	for _, item := range service.Suggest(ctx, host, true).Runbooks {
		if tpl, ok := template(item.ID); ok && tpl.K8s != "" {
			t.Fatalf("suggested %s for a host alert", item.ID)
		}
	}
}
