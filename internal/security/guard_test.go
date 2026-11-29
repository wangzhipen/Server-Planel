package security

import (
	"context"
	"encoding/base64"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestGuardHelperBuildsRules runs guard.sh against a fake iptables that
// records its calls, so the list handling and the rules it produces are
// checked without touching a real firewall.
func TestGuardHelperBuildsRules(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("no sh")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	work := filepath.Join(dir, "work")
	_ = os.MkdirAll(bin, 0o755)
	calls := filepath.Join(dir, "calls")
	fake := "#!/bin/sh\necho \"$(basename $0) $*\" >> '" + filepath.ToSlash(calls) + "'\ncase \"$*\" in *-C*|*-D*|*\"-L DOCKER-USER\"*) exit 1;; esac\nexit 0\n"
	for _, name := range []string{"iptables", "ip6tables"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(fake), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// sshd -T reports port 2222; systemctl is absent so cron is used.
	_ = os.WriteFile(filepath.Join(bin, "sshd"), []byte("#!/bin/sh\necho 'port 2222'\n"), 0o755)
	script := filepath.Join(dir, "guard.sh")
	_ = os.WriteFile(script, []byte(guardHelper), 0o755)
	run := func(args ...string) string {
		cmd := exec.Command("sh", append([]string{filepath.ToSlash(script)}, args...)...)
		sh, _ := exec.LookPath("sh")
		command := testShellPath(t, bin, filepath.Dir(sh)) + "exec sh \"$@\""
		cmd = exec.Command(sh, append([]string{"-c", command, "guard-test", filepath.ToSlash(script)}, args...)...)
		cmd.Env = append(os.Environ(), "GUARD_DIR="+filepath.ToSlash(work), "GUARD_UNITS="+filepath.ToSlash(filepath.Join(dir, "units")), "SSH_CLIENT=203.0.113.9 50000 22")
		out, _ := cmd.CombinedOutput()
		return string(out)
	}
	if out := run("block", "198.51.100.7", "web", "0", "sqli"); !strings.Contains(out, "__OK__") {
		t.Fatalf("block: %s", out)
	}
	if out := run("block", "203.0.113.9", "all", "0", "x"); !strings.Contains(out, "protected address") {
		t.Fatalf("the panel's own session must be protected: %s", out)
	}
	if out := run("close", "2222", "tcp", "x"); !strings.Contains(out, "SSH port") {
		t.Fatalf("the SSH port must stay open: %s", out)
	}
	if out := run("close", "11211", "tcp", "memcached"); !strings.Contains(out, "__OK__") {
		t.Fatalf("close: %s", out)
	}
	if out := run("block", "2001:db8::5", "all", "1", "expired"); !strings.Contains(out, "__OK__") {
		t.Fatalf("block v6: %s", out)
	}
	recorded, _ := os.ReadFile(calls)
	text := string(recorded)
	for _, want := range []string{
		"iptables -A SP_GUARD -s 198.51.100.7 -p tcp -m multiport --dports 80,443 -j DROP",
		"iptables -A SP_GUARD ! -i lo -p tcp --dport 11211 -j DROP",
		"iptables -I INPUT 1 -j SP_GUARD",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q in\n%s", want, text)
		}
	}
	// The IPv6 block expired at once (expiry 1): it never reaches ip6tables
	// and leaves the list.
	if strings.Contains(text, "2001:db8::5") {
		t.Fatalf("expired block applied:\n%s", text)
	}
	status := run("status")
	if !strings.Contains(status, "R\tB\t198.51.100.7\tweb\t0\tsqli") || !strings.Contains(status, "R\tC\t11211\ttcp\tmemcached") || strings.Contains(status, "2001:db8::5") {
		t.Fatalf("status:\n%s", status)
	}
	events := run("events", "0")
	if !strings.Contains(events, "blocked\t198.51.100.7") || !strings.Contains(events, "unblocked\t2001:db8::5\texpired") {
		t.Fatalf("events:\n%s", events)
	}
	if out := run("unblock", "198.51.100.7"); !strings.Contains(out, "__OK__") || strings.Contains(run("status"), "198.51.100.7") {
		t.Fatalf("unblock: %s", out)
	}
}

func TestGuardLoginAlertsLearnThenReportNewAddresses(t *testing.T) {
	ctx := t.Context()
	service, _ := newTestService(t)
	logins := "L\t1700000000\tpassword\troot\t192.0.2.10\n__END__\n"
	service.Runner = func(_ context.Context, _ string, script string, _ time.Duration) (string, int, error) {
		if start := strings.Index(script, "printf '%s' '"); start >= 0 {
			rest := script[start+len("printf '%s' '"):]
			if decoded, err := base64.StdEncoding.DecodeString(rest[:strings.Index(rest, "'")]); err == nil {
				script = string(decoded)
			}
		}
		switch {
		case strings.Contains(script, "guard.sh events"):
			return "SIZE\t0\n", 0, nil
		case strings.Contains(script, "guard.sh logins"):
			return logins, 0, nil
		case strings.Contains(script, "guard.sh watch-on"), strings.Contains(script, "guard.sh status"):
			return "IPT\tyes\nTIMER\tactive\nWATCH\tactive\nLOGSIZE\t0\n__OK__\n", 0, nil
		case strings.Contains(script, "sha256sum "+workDir):
			return scriptDigest(guardHelper), 0, nil
		}
		return "", 0, nil
	}
	if _, err := service.SetGuardMonitoring(ctx, "h1", true); err != nil {
		t.Fatal(err)
	}
	// First poll learns 192.0.2.10 without an alert.
	if err := service.PollGuard(ctx, "h1", true); err != nil {
		t.Fatal(err)
	}
	events, _, _ := service.List(ctx, Filter{HostID: "h1"})
	if len(events) != 0 {
		t.Fatalf("learning must not alert: %+v", events)
	}
	// A known address again, then a new one as root.
	now := service.now().Unix()
	logins = fmt.Sprintf("L\t%d\tpassword\troot\t192.0.2.10\nL\t%d\tpublickey\troot\t198.51.100.20\n__END__\n", now, now+1)
	if err := service.PollGuard(ctx, "h1", true); err != nil {
		t.Fatal(err)
	}
	events, _, _ = service.List(ctx, Filter{HostID: "h1"})
	if len(events) != 1 || events[0].Rule != "host.ssh.newip" || events[0].SourceIP != "198.51.100.20" || events[0].Severity != High {
		t.Fatalf("events = %+v", events)
	}
}

// A file missing from a snapshot that still exists was not removed, and
// concurrent runs leave one whole snapshot.
func TestGuardWatchReportsOnlyFilesThatAreGone(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh")
	}
	dir := filepath.ToSlash(t.TempDir())
	kept, gone := dir+"/kept", dir+"/gone"
	_ = os.WriteFile(kept, nil, 0o600)
	state := "x\t" + kept + "\ny\t" + gone + "\n"
	_ = os.WriteFile(dir+"/guard.watch", []byte(state), 0o600)
	body := strings.Replace(guardHelper, "\nchanged() {", "\nsnapshot() { :; }\nchanged() {", 1)
	_ = os.WriteFile(dir+"/guard.sh", []byte(body), 0o600)
	cmd := exec.Command(sh, dir+"/guard.sh", "changed")
	cmd.Env = append(os.Environ(), "GUARD_DIR="+dir, "PATH="+filepath.Dir(sh)+string(os.PathListSeparator)+os.Getenv("PATH"))
	out, _ := cmd.CombinedOutput()
	text, _ := os.ReadFile(dir + "/guard.log")
	if strings.Contains(string(text), kept) || !strings.Contains(string(text), "removed\t"+gone) {
		t.Fatalf("%s\n%s", out, text)
	}
	if left, _ := filepath.Glob(dir + "/guard.watch.new*"); len(left) != 0 {
		t.Fatalf("left behind: %v", left)
	}
}
