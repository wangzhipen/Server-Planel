package security

import "testing"

// Agent hosts receive commands through a terminal, whose line discipline
// cuts a single input line at 4096 bytes; every script must stay below it.
func TestScriptsFitOneTerminalLine(t *testing.T) {
	scripts := map[string]string{}
	for name, body := range map[string]string{"lynis": lynisJobBody, "clamav-quick": clamavJobBody(false), "clamav-full": clamavJobBody(true)} {
		script, err := startJobScript("sec-0123456789abcdef01234567", body)
		if err != nil {
			t.Fatal(err)
		}
		scripts[name] = script
	}
	for _, tool := range []string{"lynis", "clamav", "fail2ban"} {
		body, err := installJobBody(tool)
		if err != nil {
			t.Fatal(err)
		}
		script, _ := startJobScript("sec-0123456789abcdef01234567", body)
		scripts["install-"+tool] = script
	}
	for _, tool := range []string{"lynis", "clamav", "fail2ban"} {
		for _, action := range []string{"upgrade", "repair", "uninstall"} {
			body, err := lifecycleJobBody(tool, action)
			if err != nil {
				t.Fatal(err)
			}
			script, _ := startJobScript("sec-0123456789abcdef01234567", body)
			scripts[action+"-"+tool] = script
		}
	}
	scripts["precheck"] = asRoot(precheckScript)
	scripts["ssh"] = asRoot(sshCollectScript)
	setup, _ := fail2banSetupScript(Fail2banSettings{}, []string{"203.0.113.0/24", "198.51.100.10", "2001:db8::/32"}, "logfile")
	scripts["fail2ban-setup"] = setup
	scripts["fail2ban-status"] = asRoot(fail2banStatusScript)
	scripts["fail2ban-logs"] = asRoot(fail2banLogScript)
	scripts["tools"] = asRoot(toolStatusScript)
	poll, _ := pollJobScript("sec-0123456789abcdef01234567")
	scripts["poll"] = poll
	for name, script := range scripts {
		t.Logf("%s: %d bytes", name, len(script))
		if len(script) > 3800 {
			t.Errorf("%s is %d bytes; it must stay under one terminal line", name, len(script))
		}
	}
}
