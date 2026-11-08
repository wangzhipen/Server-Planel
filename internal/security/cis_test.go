package security

import (
	"testing"
	"time"
)

func cisStatus(host CISHost, id string) CISResult {
	for _, result := range host.Results {
		if result.ID == id {
			return result
		}
	}
	return CISResult{}
}

func TestCISUncheckedControlsAreUnknownNotPassed(t *testing.T) {
	host := buildCISHost(HostRef{ID: "h1", Name: "web01", Enabled: true}, cisInputs{SecurityUpdates: -1})
	if host.Pass != 0 || host.Fail != 1 || host.Percent != 0 {
		// Only "integrity" fails without a check: no baseline means it is not enabled.
		t.Fatalf("pass=%d fail=%d percent=%d", host.Pass, host.Fail, host.Percent)
	}
	if got := cisStatus(host, "updates"); got.Status != CISUnknown {
		t.Fatalf("updates=%+v", got)
	}
	if len(host.Results) != len(CISControls) {
		t.Fatalf("results=%d", len(host.Results))
	}
}

func TestCISMapsStoredChecks(t *testing.T) {
	hardening := evaluateHardening(map[string]string{"kernel.randomize_va_space": "2", "net.ipv4.conf.all.accept_redirects": "0", "net.ipv4.conf.default.accept_redirects": "1", "net.ipv6.conf.all.accept_redirects": "0"}, map[string]string{"/etc/shadow": "640", "/etc/gshadow": "644"})
	ssh := SSHReport{Available: true, Settings: map[string]string{"permitrootlogin": "prohibit-password", "permitemptypasswords": "no", "maxauthtries": "6", "x11forwarding": "no", "loglevel": "INFO", "logingracetime": "120", "clientaliveinterval": "0"}, KeyList: []SSHKey{{User: "root", Type: "RSA", Bits: 1024, Weak: true}}}
	in := cisInputs{
		Hardening: &hardening, SSH: &ssh,
		Firewall:        &FirewallReport{Backend: "ufw", Default: "deny"},
		Fail2ban:        &Fail2banStatus{Installed: true},
		Integrity:       &IntegrityReport{BaselineAt: "2026-11-01"},
		SecurityUpdates: 3,
		CheckedAt:       time.Date(2026, 11, 9, 0, 0, 0, 0, time.UTC),
	}
	host := buildCISHost(HostRef{ID: "h1", Name: "web01", Enabled: true}, in)
	want := map[string]string{
		"aslr": CISPass, "redirects": CISFail, "shadow_perms": CISFail, "syncookies": CISUnknown,
		"ssh_root": CISPass, "ssh_empty": CISPass, "ssh_maxauthtries": CISFail, "ssh_x11": CISPass,
		"ssh_loglevel": CISPass, "ssh_grace": CISFail, "ssh_idle": CISFail, "ssh_weak_keys": CISFail,
		"firewall": CISPass, "brute_force": CISFail, "integrity": CISPass, "updates": CISFail,
	}
	for id, status := range want {
		if got := cisStatus(host, id); got.Status != status {
			t.Errorf("%s = %+v, want %s", id, got, status)
		}
	}
	if got := cisStatus(host, "redirects"); got.Current != "net.ipv4.conf.default.accept_redirects = 1" {
		t.Errorf("redirects current = %q", got.Current)
	}
	if host.CheckedAt == nil || host.Percent < 0 || host.Pass+host.Fail+host.Unknown != len(CISControls) {
		t.Fatalf("host=%+v", host)
	}
	open := buildCISHost(HostRef{ID: "h2", Enabled: true}, cisInputs{SecurityUpdates: -1, Firewall: &FirewallReport{Backend: "iptables", Default: "accept"}})
	if got := cisStatus(open, "firewall"); got.Status != CISFail {
		t.Fatalf("open iptables = %+v", got)
	}
	if cisLinux(HostRef{Enabled: true, OS: "Windows Server 2022"}) || cisLinux(HostRef{OS: "Ubuntu"}) || !cisLinux(HostRef{Enabled: true, OS: "Ubuntu 24.04"}) {
		t.Fatal("cisLinux")
	}
}
