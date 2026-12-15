package security

import (
	"context"
	"encoding/base64"
	"errors"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestAgentUpgradeScriptsAreValidShell(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh")
	}
	body := agentUpgradeBody("D5fq-agent_1", AgentRelease{Version: "v1.1.0-abc-r73", AgentSHA: strings.Repeat("a", 64), BrokerSHA: strings.Repeat("b", 64)})
	poll, _ := agentUpgradePollScript("sec-0123456789")
	for name, script := range map[string]string{"body": body, "worker": agentUpgradeWorker, "poll": poll} {
		command := exec.Command(sh, "-n")
		command.Stdin = strings.NewReader(script)
		if output, err := command.CombinedOutput(); err != nil {
			t.Fatalf("%s: %v %s", name, err, output)
		}
	}
	// The worker is written through a quoted heredoc: its delimiter must not
	// appear inside it and the panel values travel as arguments only.
	if strings.Contains(agentUpgradeWorker, "SPAU_WORKER") || strings.Contains(agentUpgradeWorker, "v1.1.0-abc-r73") {
		t.Fatal("worker embeds the heredoc delimiter or a value")
	}
	for _, want := range []string{"sha256sum", "check-config", "version", "restore", "agent tunnel status: connected", "mv -f", "62-state.conf", "63-watchdog.conf", "WatchdogSec=300", "WATCHDOG_ADDED"} {
		if !strings.Contains(agentUpgradeWorker, want) {
			t.Fatalf("worker lacks %q", want)
		}
	}
}

func TestStartAgentUpgradeGuardsAndFollowsTheHost(t *testing.T) {
	ctx := context.Background()
	service, _ := newTestService(t)
	release := AgentRelease{Version: "v1.1.0-new-r73", AgentSHA: strings.Repeat("c", 64)}
	service.AgentRelease = func() AgentRelease { return release }
	agents := map[string]AgentInfo{
		"h1": {AgentID: "agent-1", Version: "v1.1.0-old-r40", Status: "online"},
		"h2": {AgentID: "agent-2", Version: release.Version, Status: "online"},
		"h3": {AgentID: "agent-3", Version: "v1.1.0-old-r40", Status: "offline"},
	}
	service.Agent = func(_ context.Context, id string) (AgentInfo, error) {
		if info, ok := agents[id]; ok {
			return info, nil
		}
		return AgentInfo{}, errors.New("no agent")
	}
	service.Hosts = func(context.Context) []HostRef {
		return []HostRef{{ID: "h1", Name: "web01", Mode: "agent", OS: "linux", Enabled: true}, {ID: "h2", Mode: "agent", Enabled: true}, {ID: "h3", Mode: "agent", Enabled: true}, {ID: "h4", Mode: "ssh", Enabled: true}}
	}
	hostState := "running"
	uploaded := ""
	service.Runner = func(_ context.Context, _ string, script string, _ time.Duration) (string, int, error) {
		switch {
		case strings.HasSuffix(script, "&& echo __OK__"):
			if strings.Contains(script, "cat > ") {
				uploaded = ""
			}
			uploaded += script[strings.Index(script, "printf '%s' '")+len("printf '%s' '") : strings.Index(script, "' | $S sh")]
			return "__OK__\n", 0, nil
		case strings.Contains(script, "base64 -d ") && strings.Contains(script, ".part"):
			decoded, _ := base64.StdEncoding.DecodeString(uploaded)
			return fwHelperSumOf(string(decoded)) + "\n", 0, nil
		case strings.Contains(payloadNoT(script), "__RC__"):
			switch hostState {
			case "running":
				return "__RUNNING__\n12:00:01 从 http://panel 下载\n", 0, nil
			case "ok":
				return "__RC__ 0\n__MSG__ 已升级到 v1.1.0-new-r73（重启：a b）\n", 0, nil
			default:
				return "__RC__ 41\n__MSG__ 新版本启动后没有连上面板，已自动恢复旧版本\n", 0, nil
			}
		}
		return "__STARTED__\n", 0, nil
	}
	rows, _, err := service.AgentVersions(ctx)
	if err != nil {
		t.Fatal(err)
	}
	upgradable := map[string]bool{}
	for _, row := range rows {
		upgradable[row.HostID] = row.Upgradable
	}
	if !upgradable["h1"] || upgradable["h2"] || upgradable["h3"] || upgradable["h4"] {
		t.Fatalf("rows=%+v", rows)
	}
	if _, err := service.StartAgentUpgrade(ctx, "h2", "admin"); !errors.Is(err, ErrAgentCurrent) {
		t.Fatalf("current: %v", err)
	}
	if _, err := service.StartAgentUpgrade(ctx, "h3", "admin"); !errors.Is(err, ErrAgentOffline) {
		t.Fatalf("offline: %v", err)
	}
	if _, err := service.StartAgentUpgrade(ctx, "h4", "admin"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("ssh: %v", err)
	}
	job, err := service.StartAgentUpgrade(ctx, "h1", "admin")
	if err != nil || job.Scope != release.Version {
		t.Fatalf("job=%+v err=%v", job, err)
	}
	if _, err := service.StartAgentUpgrade(ctx, "h1", "admin"); !errors.Is(err, ErrBusy) {
		t.Fatalf("second start: %v", err)
	}
	status := func() Job { current, _ := service.Store.Job(ctx, job.ID); return current }
	service.pollJob(ctx, job)
	if status().Status != "running" {
		t.Fatalf("running: %+v", status())
	}
	// The host finished, but the panel has not seen the new version yet.
	hostState = "ok"
	service.pollJob(ctx, job)
	if status().Status != "running" {
		t.Fatalf("waiting for heartbeat: %+v", status())
	}
	agents["h1"] = AgentInfo{AgentID: "agent-1", Version: release.Version, Status: "online"}
	service.pollJob(ctx, job)
	if current := status(); current.Status != "done" || jobSummaryText(current) != "已升级到 "+release.Version {
		t.Fatalf("done: %+v", current)
	}
	// A failure on the host is reported with the host's own message.
	agents["h3"] = AgentInfo{AgentID: "agent-3", Version: "v1.1.0-old-r40", Status: "online"}
	failed, err := service.StartAgentUpgrade(ctx, "h3", "admin")
	if err != nil {
		t.Fatal(err)
	}
	hostState = "rolled-back"
	service.pollJob(ctx, failed)
	if current, _ := service.Store.Job(ctx, failed.ID); current.Status != "failed" || !strings.Contains(current.Error, "已自动恢复旧版本") {
		t.Fatalf("failed: %+v", current)
	}
}

func TestSameAgentCodeComparesFingerprints(t *testing.T) {
	if !sameAgentCode("v1.1.0-aaa-r80+0123456789", "v1.1.0-bbb-r81+0123456789") {
		t.Fatal("same fingerprint must count as current")
	}
	for _, pair := range [][2]string{{"v1.1.0-aaa-r80+0123456789", "v1.1.0-bbb-r81+9876543210"}, {"v1.1.0-aaa-r73", "v1.1.0-bbb-r81+0123456789"}, {"v1.1.0-aaa-r80+", "v1.1.0-bbb-r81+"}} {
		if sameAgentCode(pair[0], pair[1]) {
			t.Fatalf("%v counted as the same code", pair)
		}
	}
}
