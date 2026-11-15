package security

import (
	"context"
	"strings"
	"testing"
)

func TestSSHLoginRemains(t *testing.T) {
	for name, item := range map[string]struct {
		root     string
		password bool
		keys     map[string]int
		want     bool
	}{
		"root only, root login off":         {"no", true, map[string]int{"root": 3}, false},
		"root only, keys only with a key":   {"prohibit-password", true, map[string]int{"root": 1}, true},
		"root only, keys only with no key":  {"prohibit-password", true, map[string]int{"root": 0}, false},
		"root by password":                  {"yes", true, map[string]int{"root": 0}, true},
		"another account by password":       {"no", true, map[string]int{"root": 0, "ops": 0}, true},
		"no passwords, only root has a key": {"no", false, map[string]int{"root": 2, "ops": 0}, false},
		"no passwords, another has a key":   {"no", false, map[string]int{"root": 0, "ops": 1}, true},
		"accounts unknown, passwords on":    {"no", true, nil, true},
		"accounts unknown, passwords off":   {"yes", false, nil, false},
	} {
		if got := sshLoginRemains(SSHPolicy{PermitRootLogin: item.root, PasswordAuthentication: item.password}, item.keys); got != item.want {
			t.Errorf("%s: got %v", name, got)
		}
	}
}

func TestSSHPolicyVersionsPreviewAndLockoutGuards(t *testing.T) {
	ctx := context.Background()
	service, _ := newTestService(t)
	service.Hosts = func(context.Context) []HostRef {
		return []HostRef{{ID: "agent", Mode: "agent", Enabled: true}, {ID: "direct", Mode: "direct", Enabled: true}}
	}
	if _, err := service.SaveSSHPolicy(ctx, SSHPolicy{PermitRootLogin: "maybe", MaxAuthTries: 4}, "", "admin"); err == nil {
		t.Fatal("invalid policy accepted")
	}
	first, err := service.SaveSSHPolicy(ctx, DefaultSSHPolicy(), "baseline", "admin")
	if err != nil || first.Version != 1 {
		t.Fatalf("first=%+v err=%v", first, err)
	}
	strict := DefaultSSHPolicy()
	strict.PasswordAuthentication = false
	second, _ := service.SaveSSHPolicy(ctx, strict, "keys only", "admin")
	if second.Version != 2 {
		t.Fatalf("second=%+v", second)
	}
	report := SSHReport{Settings: map[string]string{"permitrootlogin": "without-password", "passwordauthentication": "yes", "permitemptypasswords": "no", "maxauthtries": "6", "x11forwarding": "yes", "clientaliveinterval": "0"}, Keys: map[string]int{"root": 0}, Available: true}
	for _, host := range []string{"agent", "direct"} {
		if err := service.Store.SaveReport(ctx, host, "ssh", report, service.now()); err != nil {
			t.Fatal(err)
		}
	}
	changes, blockers, err := service.PreviewSSHPolicy(ctx, "agent", 1)
	if err != nil || len(blockers) != 0 {
		t.Fatalf("blockers=%v err=%v", blockers, err)
	}
	settings := map[string]bool{}
	for _, change := range changes {
		settings[change.Setting] = true
	}
	// without-password is the same as prohibit-password: not a change.
	if settings["PermitRootLogin"] || !settings["MaxAuthTries"] || !settings["X11Forwarding"] || !settings["ClientAliveInterval"] {
		t.Fatalf("changes=%+v", changes)
	}
	if _, blockers, _ = service.PreviewSSHPolicy(ctx, "agent", 2); len(blockers) == 0 || !strings.Contains(blockers[0], "登录密钥") {
		t.Fatalf("disabling passwords without any key must be blocked: %v", blockers)
	}
	if _, blockers, _ = service.PreviewSSHPolicy(ctx, "direct", 1); len(blockers) != 0 {
		t.Fatalf("a direct host keeping root/password settings must be allowed: %v", blockers)
	}
	report.Keys["root"] = 1
	_ = service.Store.SaveReport(ctx, "direct", "ssh", report, service.now())
	if _, blockers, _ = service.PreviewSSHPolicy(ctx, "direct", 2); len(blockers) == 0 || !strings.Contains(strings.Join(blockers, ""), "SSH 直连") {
		t.Fatalf("changing password login on a direct host must be blocked: %v", blockers)
	}
	script, err := sshApplyScript("ssh-abcdef0123456789", strict)
	if err != nil || len(script) > 3800 {
		t.Fatalf("script len=%d err=%v", len(script), err)
	}
	body := payloadNoT(script)
	for _, want := range []string{"PasswordAuthentication no", "PermitEmptyPasswords no", "sshd -t", "sleep 120", "__PENDING__"} {
		if !strings.Contains(body, want) {
			t.Fatalf("apply script lacks %q", want)
		}
	}
}

// Applying an older SSH version turned PermitRootLogin prohibit-password
// into yes without a word (found in acceptance, r390). Loosening changes are
// named; tightening ones are not.
func TestSSHLooseningIsNamed(t *testing.T) {
	warnings := SSHLoosening([]PolicyChange{
		{Setting: "PermitRootLogin", Current: "prohibit-password", Target: "yes"},
		{Setting: "PasswordAuthentication", Current: "no", Target: "yes"},
		{Setting: "MaxAuthTries", Current: "3", Target: "6"},
		{Setting: "PermitRootLogin", Current: "yes", Target: "no"},
		{Setting: "MaxAuthTries", Current: "6", Target: "3"},
		{Setting: "ClientAliveInterval", Current: "0", Target: "300"},
	})
	if len(warnings) != 3 || !strings.Contains(warnings[0], "prohibit-password 改为 yes") || !strings.Contains(warnings[1], "PasswordAuthentication") || !strings.Contains(warnings[2], "MaxAuthTries") {
		t.Fatalf("warnings %q", warnings)
	}
}
