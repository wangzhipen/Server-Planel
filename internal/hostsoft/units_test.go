package hostsoft

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

func TestServiceUnitNames(t *testing.T) {
	for in, want := range map[string]string{"nginx": "nginx.service", "app@1.service": "app@1.service", "getty@": "getty@.service"} {
		if got, err := serviceUnit(in); err != nil || got != want {
			t.Fatalf("%s: %s %v", in, got, err)
		}
	}
	for _, bad := range []string{"../etc", "a b", "x.socket", "", ".hidden", "a;rm"} {
		if _, err := serviceUnit(bad); err == nil {
			t.Fatalf("%q accepted", bad)
		}
	}
}

func TestPolicy(t *testing.T) {
	policy, err := Policy{Restart: "on-failure", RestartSec: "5s", MemoryMax: "512m", CPUQuota: "50"}.normalize()
	if err != nil || policy.CPUQuota != "50%" || policy.MemoryMax != "512M" {
		t.Fatalf("%+v %v", policy, err)
	}
	if !strings.Contains(policy.dropIn(), "MemoryMax=512M\nCPUQuota=50%") || (Policy{}).dropIn() != "" {
		t.Fatal(policy.dropIn())
	}
	for _, bad := range []Policy{{Restart: "sometimes"}, {RestartSec: "5 s"}, {MemoryMax: "lots"}, {CPUQuota: "0"}, {MemoryMax: "1G\nExecStart=/bin/sh"}} {
		if _, err := bad.normalize(); err == nil {
			t.Fatalf("%+v accepted", bad)
		}
	}
}

func TestParseUnit(t *testing.T) {
	output := "__PROPS__\nLoadState=loaded\nActiveState=active\nUnitFileState=enabled\nFragmentPath=/usr/lib/systemd/system/nginx.service\nDropInPaths=/etc/systemd/system/nginx.service.d/50-server-panel.conf\nRestart=on-failure\nRestartUSec=5s\nMemoryMax=536870912\nCPUQuotaPerSecUSec=500ms\nRequires=system.slice\nAfter=network.target remote-fs.target\nWantedBy=multi-user.target\n__CAT__\n# /usr/lib/systemd/system/nginx.service\n[Service]\nExecStart=/usr/sbin/nginx\n__PANEL__\n[Service]\nRestart=on-failure\nMemoryMax=512M\n__END__"
	unit := parseUnit("nginx.service", output)
	if !unit.Exists || unit.Override || unit.MemoryMax != "512M" || unit.CPUQuota != "50%" || unit.RestartSec != "5s" {
		t.Fatalf("%+v", unit)
	}
	if len(unit.Dependencies["After"]) != 2 || unit.Dependencies["WantedBy"][0] != "multi-user.target" || len(unit.DropIns) != 1 {
		t.Fatalf("%+v", unit.Dependencies)
	}
	if unit.Panel.MemoryMax != "512M" || unit.Panel.Restart != "on-failure" || !strings.Contains(unit.Content, "ExecStart") {
		t.Fatalf("%+v", unit.Panel)
	}
	if quotaText("2s") != "200%" || usecText("100000") != "100ms" || memoryText("infinity") != "" {
		t.Fatal("conversions")
	}
	if parseUnit("x.service", "__PROPS__\nLoadState=not-found\n__CAT__\n__PANEL__\n__END__").Exists {
		t.Fatal("missing unit exists")
	}
}

func TestSaveUnitRejectsBadContent(t *testing.T) {
	service := &Service{Run: func(context.Context, hosts.User, string, string, time.Duration) (string, int, error) {
		t.Fatal("ran a script")
		return "", 0, nil
	}}
	if _, err := service.SaveUnit(context.Background(), hosts.User{}, "h", "app", "[Unit]\nDescription=x\n", false); err == nil {
		t.Fatal("unit without [Service] accepted")
	}
	if _, err := service.SavePolicy(context.Background(), hosts.User{}, "h", "app", Policy{Restart: "maybe"}, false); err == nil {
		t.Fatal("bad policy accepted")
	}
}
