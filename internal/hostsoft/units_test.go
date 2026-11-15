package hostsoft

import (
	"context"
	"errors"
	"os/exec"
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

type memFiles struct{ written map[string]string }

func (m *memFiles) Read(context.Context, hosts.User, string, string) ([]byte, bool, error) {
	return nil, false, nil
}

func (m *memFiles) Write(_ context.Context, _ hosts.User, _ string, path string, data []byte) error {
	m.written[path] = string(data)
	return nil
}

// unitHost answers the backup step with NEW and the save step with reply,
// and keeps every script it was given.
func unitHost(reply func(script string) (string, int)) (*Service, *[]string) {
	scripts := []string{}
	service := &Service{Files: &memFiles{written: map[string]string{}}, Run: func(_ context.Context, _ hosts.User, _ string, script string, _ time.Duration) (string, int, error) {
		scripts = append(scripts, script)
		if strings.Contains(script, "sp-bak-$(date") {
			return "NEW\n", 0, nil
		}
		output, code := reply(script)
		return output, code, nil
	}}
	return service, &scripts
}

// A service made with 新建守护服务 could not be removed from the panel at all
// (found in acceptance, r390). Only self-made units go, never packaged ones.
func TestDeleteUnitRemovesOnlySelfMadeUnitsAndKeepsACopy(t *testing.T) {
	service, scripts := unitHost(func(string) (string, int) {
		return "Removed /etc/systemd/system/multi-user.target.wants/acc-test.service.\n__DELETED__ /etc/systemd/system/acc-test.service.sp-deleted-20261115\n", 0
	})
	result, err := service.DeleteUnit(context.Background(), hosts.User{}, "h", "acc-test")
	if err != nil || result.Backup != "/etc/systemd/system/acc-test.service.sp-deleted-20261115" || result.Path != "/etc/systemd/system/acc-test.service" {
		t.Fatalf("delete: %+v %v", result, err)
	}
	script := (*scripts)[0]
	for _, want := range []string{`[ -L "$F" ]`, "dpkg -S", "rpm -qf", `cp -p "$F" "$B"`, "systemctl disable --now 'acc-test.service'", "daemon-reload"} {
		if !strings.Contains(script, want) {
			t.Fatalf("delete script lacks %q:\n%s", want, script)
		}
	}
	if bash, lookErr := exec.LookPath("bash"); lookErr == nil {
		check := exec.Command(bash, "-n")
		check.Stdin = strings.NewReader(script)
		if output, err := check.CombinedOutput(); err != nil {
			t.Fatalf("delete script does not parse: %v %s", err, output)
		}
	}

	for marker, message := range map[string]string{"__PACKAGED__": "软件包", "__NOTOWN__": "自建"} {
		service, _ = unitHost(func(string) (string, int) { return marker + "\n", 0 })
		if _, err := service.DeleteUnit(context.Background(), hosts.User{}, "h", "nginx"); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), message) {
			t.Fatalf("%s: %v", marker, err)
		}
	}
	// A script that stopped before the end is not reported as deleted.
	service, _ = unitHost(func(string) (string, int) { return "Failed to disable unit\n", 0 })
	if _, err := service.DeleteUnit(context.Background(), hosts.User{}, "h", "acc-test"); err == nil || !strings.Contains(err.Error(), "没有完成") {
		t.Fatalf("unfinished delete: %v", err)
	}
	if _, err := service.DeleteUnit(context.Background(), hosts.User{}, "h", "../etc/passwd"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("bad name accepted: %v", err)
	}
}

func TestSaveUnitScriptParsesAndFailuresPutTheFileBack(t *testing.T) {
	const unit = "[Service]\nExecStart=/usr/bin/python3 -m http.server 8099\n"
	// The script the host runs must be valid shell: a missing space before
	// the restore once made every save fail and left the new file behind.
	service, scripts := unitHost(func(string) (string, int) { return "__SAVED__\n__START__\n__STARTED__ 0 active\n", 0 })
	result, err := service.SaveUnit(context.Background(), hosts.User{}, "h", "acc-test", unit, true)
	if err != nil || !result.Started || result.State != "active" || strings.Contains(result.Check, "__SAVED__") {
		t.Fatalf("save: %+v %v", result, err)
	}
	if bash, lookErr := exec.LookPath("bash"); lookErr == nil {
		check := exec.Command(bash, "-n")
		check.Stdin = strings.NewReader((*scripts)[1])
		if output, err := check.CombinedOutput(); err != nil {
			t.Fatalf("save script does not parse: %v %s\n%s", err, output, (*scripts)[1])
		}
	}

	// A shell that cannot parse the script quotes the line, markers and all:
	// that is not systemd refusing the unit, and the file must go.
	service, scripts = unitHost(func(script string) (string, int) {
		if strings.HasPrefix(script, "F=") && strings.Contains(script, "rm -f") && !strings.Contains(script, "systemd-analyze") {
			return "", 0
		}
		return "sh: line 9: syntax error near unexpected token `fi'\nsh: line 9: `then rm -f \"$F\"; echo __INVALID__; exit 0; fi'\n", 2
	})
	_, err = service.SaveUnit(context.Background(), hosts.User{}, "h", "acc-test", unit, true)
	if err == nil || errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "退出码 2") {
		t.Fatalf("unfinished script: %v", err)
	}
	last := (*scripts)[len(*scripts)-1]
	if !strings.Contains(last, `rm -f "$F"`) || !strings.Contains(last, "daemon-reload") || strings.Contains(last, "systemd-analyze") {
		t.Fatalf("the new unit was not removed: %q", last)
	}

	// systemd refusing the unit is a short message the browser can show.
	service, _ = unitHost(func(string) (string, int) {
		return strings.Repeat("/etc/systemd/system/acc-test.service:3: Unknown lvalue 'Foo' in section 'Service'\n", 6) + "__INVALID__\n", 0
	})
	_, err = service.SaveUnit(context.Background(), hosts.User{}, "h", "acc-test", unit, false)
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("refused unit: %v", err)
	}
	if _, message, _ := strings.Cut(err.Error(), ": "); len([]rune(message)) > 180 {
		t.Fatalf("message too long for the browser (%d): %s", len([]rune(message)), message)
	}
}
