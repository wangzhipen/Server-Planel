package security

import (
	"strings"
	"testing"
	"time"
)

func TestEvaluateWindows(t *testing.T) {
	now := time.Date(2026, 10, 17, 0, 0, 0, 0, time.UTC)
	facts := parseWindowsFacts("os=Microsoft Windows 10 Home China\r\nfw.Domain=1\r\nfw.Private=1\r\nfw.Public=0\r\nav.realtime=1\r\nav.sigage=12\r\nrdp.enabled=1\r\nrdp.nla=0\r\nrdp.port=3389\r\nuac=1\r\nsmb1=0\r\nguest=0\r\nusers.nopassword=demo\r\nautologon=0\r\npolicy.MinimumPasswordLength=0\r\npolicy.LockoutBadCount=0\r\nupdate.last=2026-06-01\r\nreboot.pending=0\r\nlisten=135,445,3389\r\n")
	findings, passed := evaluateWindows(facts, now)
	codes := []string{}
	for _, item := range findings {
		codes = append(codes, item.Code)
	}
	joined := strings.Join(codes, ",")
	for _, want := range []string{"firewall", "av-signatures", "rdp-nla", "rdp-port", "no-password", "password-length", "lockout", "updates", "exposed-ports"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing %s in %s", want, joined)
		}
	}
	for _, unwanted := range []string{"smb1", "guest", "uac", "autologon", "antivirus"} {
		if strings.Contains(joined, unwanted) {
			t.Fatalf("unexpected %s in %s", unwanted, joined)
		}
	}
	if len(passed) == 0 || !strings.Contains(findings[0].Title, "公用") {
		t.Fatalf("passed=%v first=%+v", passed, findings[0])
	}
	if strings.Contains(windowsCheckScript, "\t") {
		t.Fatal("agent scripts must not contain tab characters")
	}
}
