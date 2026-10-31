package security

import (
	"strings"
	"testing"
	"time"
)

func TestWindowsThreatFindings(t *testing.T) {
	facts := map[string]string{
		"logon.fail24h": "320", "logon.failips": "203.0.113.9:300;10.0.0.5:15;2001:db8::1:12;198.51.100.4:3",
		"threats.active": "1", "threats.30d": "2", "threats.names": "Trojan:Win32/Test", "wu.start": "Disabled",
		"execpolicy": "Unrestricted", "autorun.risky": "updater", "users.new7d": "hacker",
	}
	findings, _ := evaluateWindows(facts, time.Now())
	codes := map[string]WindowsFinding{}
	for _, item := range findings {
		codes[item.Code] = item
	}
	for _, code := range []string{"logon-bruteforce", "defender-threats", "wu-disabled", "execpolicy", "autorun", "new-users"} {
		if _, ok := codes[code]; !ok {
			t.Errorf("missing finding %s in %+v", code, findings)
		}
	}
	if !codes["logon-bruteforce"].Auto || codes["autorun"].Auto {
		t.Errorf("auto flags wrong: %+v", codes)
	}
	script, err := bruteforceBlockScript(facts, func(string) bool { return false })
	if err != nil {
		t.Fatal(err)
	}
	// Public addresses with ten or more failures only; private ones stay.
	if !strings.Contains(script, "'203.0.113.9','2001:db8::1'") || strings.Contains(script, "10.0.0.5") || strings.Contains(script, "198.51.100.4") {
		t.Fatalf("script: %s", script)
	}
	if _, err := bruteforceBlockScript(map[string]string{"logon.failips": "1.2.3.4;x:y"}, func(string) bool { return false }); err == nil {
		t.Fatal("expected no addresses")
	}
}
