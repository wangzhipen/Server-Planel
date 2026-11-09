package security

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

// payload decodes the script asRoot wrapped, so a fake host can answer it.
func payload(t *testing.T, script string) string {
	t.Helper()
	start := strings.Index(script, "printf '%s' '")
	if start < 0 {
		return script
	}
	rest := script[start+len("printf '%s' '"):]
	end := strings.Index(rest, "'")
	decoded, err := base64.StdEncoding.DecodeString(rest[:end])
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	return string(decoded)
}

func TestParseLynisReport(t *testing.T) {
	report, ok := parseLynisReport("noise\n__REPORT__\nlynis_version=3.1.1\nhardening_index=67\nwarning[]=SSH-7408|Weak setting|-|Use a stronger value|\nsuggestion[]=AUTH-9230|Configure rounds|-|-|\ntests_executed=A|B|C|\nos_name=Ubuntu\nos_version=24.04\n")
	if !ok || report.HardeningIndex != 67 || len(report.Warnings) != 1 || report.Warnings[0].Solution != "Use a stronger value" || report.Warnings[0].Details != "" || len(report.Suggestions) != 1 || report.Tests != 3 || report.OS != "Ubuntu 24.04" {
		t.Fatalf("report=%+v ok=%v", report, ok)
	}
	events := lynisEvents("h1", report)
	if len(events) != 1 || events[0].Fingerprint != "lynis|h1|SSH-7408" || !strings.Contains(events[0].Detail, "Use a stronger value") {
		t.Fatalf("events=%+v", events)
	}
}

func TestParseClamAVAndFail2ban(t *testing.T) {
	scan, ok := parseClamAV("__SCAN__ 1\nF\tEicar-Test-Signature\tabc\t68\t1700000000\t/tmp/a b.txt\nF\tbad\n", "quick")
	if !ok || len(scan.Detections) != 1 || scan.Detections[0].Path != "/tmp/a b.txt" || scan.Detections[0].Size != 68 {
		t.Fatalf("scan=%+v", scan)
	}
	status := parseFail2banStatus("J\tsshd\t2\t40\t2\t9\t198.51.100.7 not-an-ip 2001:db8::1\n")
	if !status.Installed || !status.Running || len(status.Jails) != 1 || len(status.Jails[0].Banned) != 2 || status.Jails[0].TotalFailed != 40 {
		t.Fatalf("status=%+v", status)
	}
	if parseFail2banStatus("__DOWN__").Running {
		t.Fatal("a stopped fail2ban must not be reported as running")
	}
}

func TestScriptsRejectUnsafeInput(t *testing.T) {
	if _, err := quarantineScript("not valid!", "/tmp/x"); err == nil {
		t.Fatal("bad id accepted")
	}
	for _, path := range []string{"relative", "/", "/tmp/../etc/passwd", "/tmp/a\nb"} {
		if _, err := quarantineScript("abcdefgh1234", path); err == nil {
			t.Fatalf("bad path accepted: %q", path)
		}
	}
	if _, err := fail2banBanScript("sshd; rm", "1.2.3.4", true); err == nil {
		t.Fatal("bad jail accepted")
	}
	if _, err := fail2banBanScript("sshd", "1.2.3.4; id", true); err == nil {
		t.Fatal("bad ip accepted")
	}
	if _, err := fail2banSetupScript(Fail2banSettings{}, []string{"not-an-ip"}, "files"); err == nil {
		t.Fatal("bad ignoreip accepted")
	}
	script, err := quarantineScript("abcdefgh1234", "/tmp/it's here")
	if err != nil || !strings.Contains(payloadNoT(script), `'/tmp/it'\''s here'`) {
		t.Fatalf("quoting: %v", err)
	}
}

func payloadNoT(script string) string {
	start := strings.Index(script, "printf '%s' '")
	rest := script[start+len("printf '%s' '"):]
	decoded, _ := base64.StdEncoding.DecodeString(rest[:strings.Index(rest, "'")])
	return string(decoded)
}

// fakeHost answers the engine's scripts.
type fakeHost struct {
	t         *testing.T
	lynis     bool
	jobOutput string
	jobsDone  bool
	commands  []string
	banned    string
}

func (f *fakeHost) run(_ context.Context, _ string, script string, _ time.Duration) (string, int, error) {
	body := payload(f.t, script)
	f.commands = append(f.commands, body)
	switch {
	case strings.Contains(body, "lynis show version"):
		if f.lynis {
			return "lynis\t1\t3.1.1\nclamav\t1\tClamAV 1.0\nfail2ban\t1\t1\t1\n", 0, nil
		}
		return "lynis\t0\t\nclamav\t0\t\nfail2ban\t0\t0\t0\n", 0, nil
	case strings.Contains(body, "__STARTED__"):
		return "__STARTED__\n", 0, nil
	case strings.Contains(body, "__DONE__"):
		if !f.jobsDone {
			return "__RUNNING__\n", 0, nil
		}
		return "__DONE__ 0\n" + f.jobOutput, 0, nil
	case strings.Contains(body, "Jail list"):
		return "J\tsshd\t0\t10\t1\t1\t" + f.banned + "\n", 0, nil
	case strings.Contains(body, "fail2ban-client set"):
		return "__OK__\n", 0, nil
	case strings.Contains(body, "mv -f --"):
		return "__OK__\n", 0, nil
	}
	return "", 1, errors.New("unexpected script")
}

func TestLynisJobLifecycleRecordsAndResolvesWarnings(t *testing.T) {
	ctx := context.Background()
	service, _ := newTestService(t)
	host := &fakeHost{t: t}
	service.Runner = host.run
	if _, err := service.StartScan(ctx, "h1", "lynis", "", "admin"); !errors.Is(err, ErrToolAbsent) {
		t.Fatalf("missing tool must be reported, err=%v", err)
	}
	host.lynis = true
	job, err := service.StartScan(ctx, "h1", "lynis", "", "admin")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.StartScan(ctx, "h1", "lynis", "", "admin"); !errors.Is(err, ErrBusy) {
		t.Fatalf("a second Lynis run must be refused, err=%v", err)
	}
	service.PollJobs(ctx) // still running
	if current, _ := service.Job(ctx, job.ID); current.Status != "running" {
		t.Fatalf("job=%+v", current)
	}
	host.jobsDone = true
	host.jobOutput = "__REPORT__\nhardening_index=60\nwarning[]=SSH-7408|Weak|-|-|\nwarning[]=FIRE-4512|No firewall|-|-|\n"
	service.PollJobs(ctx)
	if current, _ := service.Job(ctx, job.ID); current.Status != "done" || !strings.Contains(string(current.Summary), `"warnings":2`) {
		t.Fatalf("job=%+v", current)
	}
	if _, total, _ := service.List(ctx, Filter{Status: "open", HostID: "h1"}); total != 2 {
		t.Fatalf("open events=%d", total)
	}
	// A later run without one warning closes it.
	host.jobsDone = false
	second, err := service.StartScan(ctx, "h1", "lynis", "", "admin")
	if err != nil {
		t.Fatal(err)
	}
	host.jobsDone = true
	host.jobOutput = "__REPORT__\nhardening_index=70\nwarning[]=SSH-7408|Weak|-|-|\n"
	service.PollJobs(ctx)
	if current, _ := service.Job(ctx, second.ID); current.Status != "done" {
		t.Fatalf("second=%+v", current)
	}
	events, _, _ := service.List(ctx, Filter{Status: "open", HostID: "h1"})
	if len(events) != 1 || events[0].Rule != "lynis.SSH-7408" {
		t.Fatalf("events=%+v", events)
	}
	if report, _, err := service.Report(ctx, "h1", "lynis"); err != nil || !strings.Contains(string(report.(json.RawMessage)), `"hardeningIndex":70`) {
		t.Fatalf("report=%v err=%v", report, err)
	}
}

func TestBansRespectWhitelistAndClamAVQuarantine(t *testing.T) {
	ctx := context.Background()
	service, _ := newTestService(t)
	host := &fakeHost{t: t, lynis: true, banned: "198.51.100.7"}
	service.Runner = host.run
	if _, err := service.AddWhitelist(ctx, WhitelistEntry{Kind: WhitelistIP, Value: "203.0.113.0/24"}); err != nil {
		t.Fatal(err)
	}
	if err := service.SetBan(ctx, "h1", "sshd", "203.0.113.9", true); !errors.Is(err, ErrProtected) {
		t.Fatalf("whitelisted ban must be refused, err=%v", err)
	}
	status, err := service.RefreshBans(ctx, "h1")
	if err != nil || len(status.Jails) != 1 {
		t.Fatalf("status=%+v err=%v", status, err)
	}
	if events, _, _ := service.List(ctx, Filter{Status: "open"}); len(events) != 1 || events[0].SourceIP != "198.51.100.7" {
		t.Fatalf("events=%+v", events)
	}
	host.banned = ""
	_, _ = service.RefreshBans(ctx, "h1")
	if _, total, _ := service.List(ctx, Filter{Status: "open"}); total != 0 {
		t.Fatalf("an unbanned IP must close its event, open=%d", total)
	}
	job, err := service.StartScan(ctx, "h1", "clamav", "quick", "admin")
	if err != nil {
		t.Fatal(err)
	}
	host.jobsDone = true
	host.jobOutput = "__SCAN__ 1\nF\tEicar-Test-Signature\tabc\t68\t1700000000\t/tmp/eicar.txt\n"
	service.PollJobs(ctx)
	if current, _ := service.Job(ctx, job.ID); current.Status != "done" {
		t.Fatalf("job=%+v", current)
	}
	events, _, _ := service.List(ctx, Filter{Status: "open", Category: CategoryMalware})
	if len(events) != 1 || events[0].Severity != Critical || events[0].Evidence["path"] != "/tmp/eicar.txt" {
		t.Fatalf("events=%+v", events)
	}
	handled, err := service.FileAction(ctx, events[0].ID, "quarantine", "admin")
	if err != nil || handled.Status != Resolved || handled.Evidence["quarantine"] != "quarantine" {
		t.Fatalf("handled=%+v err=%v", handled, err)
	}
}
