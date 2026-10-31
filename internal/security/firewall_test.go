package security

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"os/exec"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestParseFirewalldReportAndExposure(t *testing.T) {
	output := strings.Join([]string{
		"B\tfirewalld", "SSHPORT\t22", "Z\tpublic\tdefault",
		"P\t8080/tcp\t", "P\t22/tcp\tssh", "P\t6379/tcp\t",
		"RR\trule family=\"ipv4\" source address=\"203.0.113.5\" port port=\"3306\" protocol=\"tcp\" accept",
		"L\ttcp\t0.0.0.0:22\tsshd", "L\ttcp\t[::]:22\tsshd", "L\ttcp\t127.0.0.1:5432\tpostgres",
		"L\ttcp\t0.0.0.0:6379\tredis-server", "L\ttcp\t*:3306\tmysqld", "L\ttcp\t0.0.0.0:9000\tminio",
		"L\tudp\t[fe80::1%eth0]:546\tdhclient",
	}, "\n")
	report := parseFirewallReport(output)
	if report.Backend != "firewalld" || !report.Managed || report.SSHPort != 22 || report.Zone != "public" || len(report.Rules) != 4 {
		t.Fatalf("report=%+v", report)
	}
	byPort := map[int]ListenSocket{}
	for _, socket := range report.Listening {
		byPort[socket.Port] = socket
	}
	if !byPort[22].Allowed || byPort[5432].Public || !byPort[6379].Allowed || byPort[3306].Allowed || !byPort[3306].Limited || byPort[9000].Allowed || byPort[546].Public {
		t.Fatalf("listening=%+v", report.Listening)
	}
	keys := map[string]bool{}
	for _, finding := range report.Findings {
		keys[finding.Key] = true
	}
	// Redis is open to everyone; MySQL only to one source; MinIO is blocked.
	if !keys["fw.exposed.6379"] || keys["fw.exposed.3306"] || keys["fw.exposed.9000"] {
		t.Fatalf("findings=%+v", report.Findings)
	}
}

func TestParseUFWAndIptables(t *testing.T) {
	ufw := parseFirewallReport("B\tufw\nSSHPORT\t2222\nUD\tDefault: deny (incoming), allow (outgoing), disabled (routed)\nU\tufw allow 2222/tcp\nU\tufw allow from 198.51.100.0/24 to any port 8000:8100 proto tcp\nL\ttcp\t0.0.0.0:8050\tnode")
	if ufw.Default != "deny" || len(ufw.Rules) != 2 || ufw.Rules[1].Port != "8000-8100" || ufw.Rules[1].Source != "198.51.100.0/24" {
		t.Fatalf("ufw=%+v", ufw)
	}
	if socket := ufw.Listening[0]; socket.Allowed || !socket.Limited {
		t.Fatalf("8050 is only open to one network: %+v", socket)
	}
	ipt := parseFirewallReport(strings.Join([]string{"B\tiptables", "I\t-P INPUT ACCEPT",
		"I\t-A INPUT -m state --state RELATED,ESTABLISHED -j ACCEPT", "I\t-A INPUT -i lo -j ACCEPT",
		"I\t-A INPUT -p tcp -m state --state NEW -m tcp --dport 22 -j ACCEPT",
		"I\t-A INPUT -p tcp -m multiport --dports 80,443 -j ACCEPT",
		"I\t-A INPUT -s 10.0.0.0/8 -p tcp -m tcp --dport 3306 -j ACCEPT",
		"I\t-A INPUT -j REJECT --reject-with icmp-host-prohibited",
		"L\ttcp\t0.0.0.0:3306\tmysqld", "L\ttcp\t0.0.0.0:443\tnginx"}, "\n"))
	if ipt.Default != "reject" || len(ipt.Rules) != 4 {
		t.Fatalf("iptables=%+v", ipt)
	}
	if !ipt.Listening[0].Allowed || ipt.Listening[1].Allowed || !ipt.Listening[1].Limited {
		t.Fatalf("listening=%+v", ipt.Listening)
	}
	none := parseFirewallReport("B\tnone\nL\ttcp\t0.0.0.0:2375\tdockerd")
	if none.Managed || len(none.Findings) != 2 || none.Findings[1].Severity != Critical {
		t.Fatalf("none=%+v", none)
	}
}

func TestFirewallPolicyPlanAndGuards(t *testing.T) {
	if err := (FirewallPolicy{Rules: []FirewallPolicyRule{{Port: "70000", Proto: "tcp", Action: "allow"}}}).Validate(); err == nil {
		t.Fatal("bad port accepted")
	}
	if err := (FirewallPolicy{Rules: []FirewallPolicyRule{{Port: "80", Proto: "tcp", Action: "allow", Source: "1.2.3.4; rm -rf /"}}}).Validate(); err == nil {
		t.Fatal("bad source accepted")
	}
	if err := (FirewallPolicy{Rules: []FirewallPolicyRule{{Port: "80", Proto: "tcp", Action: "allow"}, {Port: "80", Proto: "tcp", Action: "close"}}}).Validate(); err == nil {
		t.Fatal("duplicate rule accepted")
	}
	report := parseFirewallReport("B\tfirewalld\nSSHPORT\t22\nZ\tpublic\tdefault\nP\t22/tcp\tssh\nP\t6379/tcp\t")
	policy := FirewallPolicy{Rules: []FirewallPolicyRule{
		{Port: "8080", Proto: "tcp", Action: "allow", Enabled: true},
		{Port: "6379", Proto: "tcp", Action: "close", Enabled: true},
		{Port: "22", Proto: "tcp", Action: "allow", Enabled: true},    // already there: no op
		{Port: "9000", Proto: "tcp", Action: "allow", Enabled: false}, // disabled: no op
		{Port: "22", Proto: "tcp", Source: "203.0.113.0/24", Action: "allow", Enabled: true},
	}}
	changes, ops, blockers, _ := firewallPlan(policy, report, true)
	if len(blockers) != 0 || strings.Join(ops, ";") != "allow 8080 tcp -;close 6379 tcp -;allow 22 tcp 203.0.113.0/24" || len(changes) != 3 {
		t.Fatalf("changes=%+v ops=%v blockers=%v", changes, ops, blockers)
	}
	closeSSH := FirewallPolicy{Rules: []FirewallPolicyRule{{Port: "20-30", Proto: "tcp", Action: "close", Enabled: true}}}
	if _, _, blockers, _ := firewallPlan(closeSSH, report, true); len(blockers) == 0 || !strings.Contains(blockers[0], "SSH") {
		t.Fatalf("closing SSH on a direct host must be blocked: %v", blockers)
	}
	if _, _, blockers, warnings := firewallPlan(closeSSH, report, false); len(blockers) != 0 || len(warnings) == 0 {
		t.Fatalf("agent host: blockers=%v warnings=%v", blockers, warnings)
	}
	if _, _, blockers, _ := firewallPlan(policy, parseFirewallReport("B\tnone"), false); len(blockers) == 0 {
		t.Fatal("hosts without a managed firewall must be blocked")
	}
}

var (
	uploadChunk = regexp.MustCompile(`printf '%s' '([A-Za-z0-9+/=]*)' \| \$S sh -c 'mkdir -p \S+ && cat (>>?) (\S+)'`)
	uploadDone  = regexp.MustCompile(`base64 -d (\S+)\.part > `)
)

func fwHelperSum() string {
	sum := sha256.Sum256([]byte(fwHelper))
	return hex.EncodeToString(sum[:])
}

func TestFirewallServiceFlow(t *testing.T) {
	ctx := context.Background()
	service, _ := newTestService(t)
	var bodies []string
	files := map[string]string{}
	confirmed, closes := true, true
	closed := false
	service.Hosts = func(context.Context) []HostRef { return []HostRef{{ID: "h1", Mode: "agent", Enabled: true}} }
	service.Runner = func(_ context.Context, _ string, script string, _ time.Duration) (string, int, error) {
		// A tiny fake file system for the chunked uploads.
		if match := uploadChunk.FindStringSubmatch(script); match != nil {
			if match[2] == ">" {
				files[match[3]] = ""
			}
			files[match[3]] += match[1]
			return "__OK__\n", 0, nil
		}
		if match := uploadDone.FindStringSubmatch(script); match != nil {
			data, _ := base64.StdEncoding.DecodeString(files[match[1]+".part"])
			files[match[1]] = string(data)
			sum := sha256.Sum256(data)
			return hex.EncodeToString(sum[:]) + "\n", 0, nil
		}
		if strings.Contains(script, "sha256sum") {
			return fwHelperSum() + "\n", 0, nil
		}
		body := payloadNoT(script)
		bodies = append(bodies, body)
		switch {
		case strings.Contains(body, " status"):
			if closed {
				return "B\tfirewalld\nSSHPORT\t22\nZ\tpublic\tdefault\nP\t22/tcp\tssh\nL\ttcp\t0.0.0.0:6379\tredis-server\n", 0, nil
			}
			return "B\tfirewalld\nSSHPORT\t22\nZ\tpublic\tdefault\nP\t22/tcp\tssh\nP\t6379/tcp\t\nL\ttcp\t0.0.0.0:6379\tredis-server\n", 0, nil
		case strings.Contains(body, " apply fw-"):
			closed = closes
			return "__PENDING__\n", 0, nil
		case strings.Contains(body, " abort fw-"):
			return "__ABORTED__\n", 0, nil
		case strings.Contains(body, " confirm fw-") && confirmed:
			return "__CONFIRMED__\n", 0, nil
		}
		return "", 1, nil
	}
	report, err := service.CollectFirewall(ctx, "h1")
	if err != nil || len(report.Findings) != 1 {
		t.Fatalf("report=%+v err=%v", report, err)
	}
	events, _ := service.Store.OpenEvents(ctx)
	if len(events) != 1 || events[0].Category != CategoryExposure || events[0].Severity != High {
		t.Fatalf("events=%+v", events)
	}
	version, err := service.SaveFirewallPolicy(ctx, FirewallPolicy{Rules: []FirewallPolicyRule{{Port: "6379", Proto: "tcp", Action: "close", Enabled: true}, {Port: "22", Proto: "tcp", Action: "allow", Enabled: true}}}, "", "admin")
	if err != nil {
		t.Fatal(err)
	}
	summary, err := service.ApplyFirewallPolicy(ctx, "h1", version.Version)
	if err != nil || !strings.Contains(summary, "1 项变更") {
		t.Fatalf("summary=%q err=%v", summary, err)
	}
	ops := ""
	for path, content := range files {
		if strings.HasSuffix(path, ".ops") {
			ops = content
		}
	}
	if ops != "close 6379 tcp -\n" {
		t.Fatalf("ops=%q files=%v", ops, len(files))
	}
	states, _ := service.Store.PolicyHosts(ctx, "firewall")
	if len(states) != 1 || states[0].Status != "applied" {
		t.Fatalf("states=%+v", states)
	}
	// The port is still reachable after the change: put back and reported.
	closed, closes = false, false
	if _, err := service.ApplyFirewallPolicy(ctx, "h1", version.Version); err == nil || !strings.Contains(err.Error(), "6379") {
		t.Fatalf("a close with no effect must fail: %v", err)
	}
	aborted := false
	for _, body := range bodies {
		aborted = aborted || strings.Contains(body, " abort fw-")
	}
	states, _ = service.Store.PolicyHosts(ctx, "firewall")
	if !aborted || states[0].Status != "failed" {
		t.Fatalf("aborted=%v states=%+v", aborted, states)
	}
	// No confirmation from a new session: reported as rolled back.
	closed, closes = false, true
	confirmed = false
	if _, err := service.ApplyFirewallPolicy(ctx, "h1", version.Version); err == nil {
		t.Fatal("expected an error without confirmation")
	}
	states, _ = service.Store.PolicyHosts(ctx, "firewall")
	if states[0].Status != "rolled_back" {
		t.Fatalf("states=%+v", states)
	}
}

func TestFirewallHelperSyntaxAndSize(t *testing.T) {
	if path, err := exec.LookPath("sh"); err == nil {
		command := exec.Command(path, "-n")
		command.Stdin = strings.NewReader(fwHelper)
		if output, err := command.CombinedOutput(); err != nil {
			t.Fatalf("fw.sh: %v %s", err, output)
		}
	}
	// Large files (the helper, a 100-rule operation list) travel in chunks;
	// every command stays within one terminal line and the file arrives intact.
	service, _ := newTestService(t)
	files := map[string]string{}
	longest := 0
	service.Runner = func(_ context.Context, _ string, script string, _ time.Duration) (string, int, error) {
		longest = max(longest, len(script))
		if match := uploadChunk.FindStringSubmatch(script); match != nil {
			if match[2] == ">" {
				files[match[3]] = ""
			}
			files[match[3]] += match[1]
			return "__OK__\n", 0, nil
		}
		if match := uploadDone.FindStringSubmatch(script); match != nil {
			data, _ := base64.StdEncoding.DecodeString(files[match[1]+".part"])
			files[match[1]] = string(data)
			sum := sha256.Sum256(data)
			return hex.EncodeToString(sum[:]) + "\n", 0, nil
		}
		return "", 1, nil
	}
	ops := strings.Repeat("allow 65000-65535 udp 2001:db8:ffff:ffff::/64\n", 100)
	for path, content := range map[string]string{fwHelperPath: fwHelper, workDir + "/fw-0123456789abcdef.ops": ops} {
		if err := service.putFile(context.Background(), "h1", path, content); err != nil || files[path] != content {
			t.Fatalf("%s: err=%v intact=%v", path, err, files[path] == content)
		}
	}
	if err := service.putFile(context.Background(), "h1", "/etc/passwd", "x"); err == nil {
		t.Fatal("writes outside the work directory must be refused")
	}
	apply := asRoot("sh " + fwHelperPath + " apply fw-0123456789abcdef01234567")
	if longest > 3800 || len(apply) > 3800 {
		t.Fatalf("longest upload command %d, apply %d", longest, len(apply))
	}
}

// Output captured from fw.sh on a real iptables host after applying a policy:
// planning the same policy again must find nothing to do.
func TestFirewallPlanIsIdempotentOnRealOutput(t *testing.T) {
	after := "B\tiptables\nSSHPORT\t22\nI\t-P INPUT ACCEPT\n" +
		"I\t-A INPUT -s 203.0.113.0/24 -p tcp -m tcp --dport 8000:8100 -j ACCEPT\n" +
		"I\t-A INPUT -p tcp -m tcp --dport 8080 -j ACCEPT\n" +
		"I\t-A INPUT -m state --state RELATED,ESTABLISHED -j ACCEPT\n" +
		"I\t-A INPUT -p tcp -m state --state NEW -m tcp --dport 22 -j ACCEPT\n" +
		"I\t-A INPUT -j REJECT --reject-with icmp-host-prohibited\n" +
		"L\ttcp\t0.0.0.0:8080\tnginx\nL\ttcp\t[::]:8080\tnginx\nL\ttcp\t0.0.0.0:6379\tredis-server\n"
	report := parseFirewallReport(after)
	policy := FirewallPolicy{Rules: []FirewallPolicyRule{
		{Port: "8080", Proto: "tcp", Action: "allow", Enabled: true},
		{Port: "8000-8100", Proto: "tcp", Source: "203.0.113.0/24", Action: "allow", Enabled: true},
		{Port: "6379", Proto: "tcp", Action: "close", Enabled: true},
	}}
	if _, ops, blockers, _ := firewallPlan(policy, report, true); len(ops) != 0 || len(blockers) != 0 {
		t.Fatalf("ops=%v blockers=%v", ops, blockers)
	}
	if summary := firewallSummary(report); !strings.Contains(summary, "对外可达端口 1 个") {
		t.Fatalf("summary=%q (8080 over IPv4 and IPv6 is one port; 6379 is blocked)", summary)
	}
}
