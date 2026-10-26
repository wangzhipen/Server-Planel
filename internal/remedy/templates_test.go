package remedy

import (
	"context"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/alerthub"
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
	// Within the cooldown the same fix is not tried again.
	hub.Fire(ctx, alerthub.Signal{Source: "monitor", Key: "disk-percent:h1", Resolved: true})
	again := fire("h1")
	service.Auto(again)
	if got, _ := hub.Get(ctx, again.ID); got.Remediation != nil {
		t.Fatal("same fix retried within the cooldown")
	}
	settings.Actions[CategoryDisk] = "suggest"
	service.auto = nil
	service.Now = func() time.Time { return time.Now().Add(7 * time.Hour) }
	service.Auto(again)
	if got, _ := hub.Get(ctx, again.ID); got.Remediation != nil {
		t.Fatal("fixed although the category is suggest-only")
	}
}
