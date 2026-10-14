package security

import "testing"

func TestParseSSHReport(t *testing.T) {
	output := "__SSHD__\npermitrootlogin yes\npasswordauthentication yes\nmaxauthtries 10\npermitemptypasswords no\nport 22\n__KEYS__\nK\troot\t2\nK\tdeploy\t0\n__AUTH__\nA\t2026-10-14T10:00:00+0800\tpublickey\troot\t198.51.100.4\nA\tbad\tline\nF\t203.0.113.9\t250\nF\t192.0.2.1\t3\nF\tnot-ip\t9\n"
	report := parseSSHReport(output)
	if !report.Available || report.Settings["port"] != "22" || report.Keys["root"] != 2 || report.Keys["deploy"] != 0 {
		t.Fatalf("report=%+v", report)
	}
	if len(report.Logins) != 1 || report.Logins[0].User != "root" || len(report.Failures) != 2 || report.Failures[0].IP != "203.0.113.9" {
		t.Fatalf("logins=%+v failures=%+v", report.Logins, report.Failures)
	}
	settings := map[string]bool{}
	for _, finding := range report.Findings {
		settings[finding.Setting] = true
	}
	if !settings["permitrootlogin"] || !settings["passwordauthentication"] || !settings["maxauthtries"] || settings["permitemptypasswords"] {
		t.Fatalf("findings=%+v", report.Findings)
	}
	events := sshEvents("h1", report)
	high := 0
	for _, event := range events {
		if event.Rule == "ssh.failed_logins" && event.Severity == High && event.SourceIP == "203.0.113.9" {
			high++
		}
	}
	if high != 1 {
		t.Fatalf("a 250-failure source must be a high event: %+v", events)
	}
}
