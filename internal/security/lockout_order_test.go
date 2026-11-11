package security

import (
	"encoding/base64"
	"regexp"
	"strings"
	"testing"
)

// Every change that can cut the panel off a host (firewall, isolation, SSH
// policy) starts the host-side restore timer before the first command that
// could cut it: once the channel is gone nothing else can start the timer.
// Delivery plan 1.10; the timers themselves were checked on a lab VM.

func section(t *testing.T, script, start, end string) string {
	t.Helper()
	i := strings.Index(script, start)
	if i < 0 {
		t.Fatalf("no %q", start)
	}
	rest := script[i:]
	if j := strings.Index(rest, end); j > 0 {
		rest = rest[:j]
	}
	return rest
}

func timerFirst(t *testing.T, name, body string, cuts ...string) {
	t.Helper()
	timer := strings.Index(body, "nohup setsid sh -c")
	if timer < 0 || !strings.Contains(body[timer:], "sleep 120") {
		t.Fatalf("%s: no 2-minute restore timer", name)
	}
	for _, cut := range cuts {
		at := strings.Index(body, cut)
		if at < 0 {
			t.Fatalf("%s: no %q", name, cut)
		}
		if at < timer {
			t.Errorf("%s: %q runs before the restore timer starts", name, cut)
		}
	}
}

func TestFirewallTimerStartsBeforeTheRulesChange(t *testing.T) {
	timerFirst(t, "fw.sh apply", section(t, fwHelper, "apply() {", "\ncase $1 in"), `op "$1"`, "persist")
}

func TestIsolationTimerStartsBeforeTheDropRules(t *testing.T) {
	timerFirst(t, "iso.sh on", section(t, isoHelper, "on() {", "\ncase $1 in"), "iptables -I INPUT", "iptables -I OUTPUT", "ip6tables -I INPUT")
}

func TestSSHPolicyTimerStartsBeforeTheReload(t *testing.T) {
	wrapped, err := sshApplyScript("lockout-order-1", DefaultSSHPolicy())
	if err != nil {
		t.Fatal(err)
	}
	payload := regexp.MustCompile(`printf '%s' '([A-Za-z0-9+/=]+)'`).FindStringSubmatch(wrapped)
	if payload == nil {
		t.Fatal("no payload")
	}
	script, err := base64.StdEncoding.DecodeString(payload[1])
	if err != nil {
		t.Fatal(err)
	}
	body := string(script)
	// The new config is written before the timer, but only a reload makes
	// sshd use it; sshd -t refusing it puts the old file straight back.
	timerFirst(t, "ssh apply", body, "\nreload; sleep 1")
	if !strings.Contains(body, `sshd -t`) || strings.Index(body, "sshd -t") > strings.Index(body, "nohup setsid") {
		t.Error("ssh apply: the config is not validated before the timer and reload")
	}
}

// A confirmation that arrives after the host restored itself must fail, so
// the panel never records a change the host no longer has.
func TestLateConfirmationsReportTheRollback(t *testing.T) {
	if !strings.Contains(section(t, fwHelper, "confirm)", ";;"), "__ROLLEDBACK__") && !strings.Contains(fwHelper, `.rb" ] && { echo __ROLLEDBACK__`) {
		t.Error("fw.sh confirm does not report a rollback")
	}
	if !strings.Contains(section(t, isoHelper, "\nconfirm)", ";;"), "__ROLLEDBACK__") {
		t.Error("iso.sh confirm does not report a rollback")
	}
	confirm, _ := sshConfirmScript("lockout-order-1")
	payload := regexp.MustCompile(`printf '%s' '([A-Za-z0-9+/=]+)'`).FindStringSubmatch(confirm)
	script, _ := base64.StdEncoding.DecodeString(payload[1])
	if !strings.Contains(string(script), "__ROLLEDBACK__") {
		t.Error("ssh confirm does not report a rollback")
	}
}
