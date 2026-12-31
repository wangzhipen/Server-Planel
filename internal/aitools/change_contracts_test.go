package aitools

import (
	"context"
	"net/url"
	"sort"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/aiauto"
	"github.com/dapenginfo/server-panel-v4/internal/aiops"
	"github.com/dapenginfo/server-panel-v4/internal/alerts"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/backupcenter"
	"github.com/dapenginfo/server-panel-v4/internal/docker"
	"github.com/dapenginfo/server-panel-v4/internal/hostexec"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/k8s"
	"github.com/dapenginfo/server-panel-v4/internal/market"
	"github.com/dapenginfo/server-panel-v4/internal/marketrun"
	"github.com/dapenginfo/server-panel-v4/internal/operations"
	"github.com/dapenginfo/server-panel-v4/internal/portmap"
	"github.com/dapenginfo/server-panel-v4/internal/probe"
	"github.com/dapenginfo/server-panel-v4/internal/security"
	"github.com/dapenginfo/server-panel-v4/internal/taskcenter"
)

// everyDeps wires every service so the full tool list is built; no tool
// runs here.
func everyDeps() *Deps {
	return &Deps{Hosts: &hosts.AccessResolver{}, Exec: &hostexec.Executor{}, Operations: &operations.Service{}, Alerts: &alerts.Service{}, Tasks: &taskcenter.Service{}, Audit: &audit.Service{}, Docker: &docker.Controller{},
		Memory: &ai.MemoryStore{}, Market: &marketrun.Service{Catalog: &market.Discoverer{}}, Security: &security.Service{}, Probe: &probe.Service{}, Backups: &backupcenter.Service{}, Knowledge: &aiops.KnowledgeStore{},
		Scheduled: &aiauto.Service{}, PortMap: &portmap.Service{}, K8s: &k8s.Service{}, AI: &ai.Service{},
		PanelAPI: func(context.Context, string, string, string, url.Values, []byte) (int, []byte, error) {
			return 200, nil, nil
		}}
}

func TestEveryChangeToolDeclaresVerifyAndUndo(t *testing.T) {
	deps := everyDeps()
	seen := map[string]bool{}
	missing := []string{}
	for _, tool := range deps.Toolset()(context.Background(), "u1", "admin", "", "") {
		if tool.ReadOnly {
			continue
		}
		seen[tool.Name] = true
		if tool.Verify == nil && strings.TrimSpace(tool.NoVerify) == "" {
			missing = append(missing, tool.Name+": no Verify or NoVerify")
		}
		if tool.Undo == nil && strings.TrimSpace(tool.NoUndo) == "" {
			missing = append(missing, tool.Name+": no Undo or NoUndo")
		}
	}
	for name := range deps.changeContracts() {
		if !seen[name] {
			missing = append(missing, name+": declared but not a change tool in the full toolset")
		}
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		t.Fatalf("change tools without a verify/undo declaration:\n%s", strings.Join(missing, "\n"))
	}
	if len(seen) < 20 {
		t.Fatalf("only %d change tools were built; the fixture lost some services", len(seen))
	}
}

func TestUndoPlansReverseTheCall(t *testing.T) {
	call := func(arguments map[string]any) ai.LocalCall {
		return ai.LocalCall{UserID: "u1", Role: "admin", HostID: "h1", Arguments: arguments}
	}
	cases := []struct {
		name   string
		plan   ai.UndoPlan
		tool   string
		expect map[string]any
	}{
		{"config edit restores its backup", undoConfigEdit(call(map[string]any{"reload": "nginx"}), map[string]any{"verified": true, "hostId": "h1", "path": "/etc/a.conf", "backup": "/var/backups/x/etc/a.conf"}), "config_restore", map[string]any{"path": "/etc/a.conf", "backup": "/var/backups/x/etc/a.conf", "reload": "nginx"}},
		{"config edit removes a file it created", undoConfigEdit(call(nil), map[string]any{"verified": true, "hostId": "h1", "path": "/etc/new.conf", "created": true}), "config_restore", map[string]any{"remove": true}},
		{"restore goes back to what it replaced", undoConfigRestore(call(nil), map[string]any{"verified": true, "hostId": "h1", "path": "/etc/a.conf", "backup": "/var/backups/y/etc/a.conf"}), "config_restore", map[string]any{"backup": "/var/backups/y/etc/a.conf"}},
		{"move goes back", undoFileManage(call(map[string]any{"action": "move", "target": "/srv/b"}), map[string]any{"ok": true, "hostId": "h1", "path": "/srv/a"}), "file_manage", map[string]any{"action": "move", "path": "/srv/b", "target": "/srv/a"}},
		{"delete comes back from the trash", undoFileManage(call(map[string]any{"action": "delete"}), map[string]any{"ok": true, "hostId": "h1", "path": "/srv/a.txt", "output": "moved to /var/lib/server-panel-trash/20261113-1-9/a.txt"}), "file_manage", map[string]any{"action": "move", "path": "/var/lib/server-panel-trash/20261113-1-9/a.txt", "target": "/srv/a.txt"}},
		{"windows delete comes back from the trash", undoFileManage(call(map[string]any{"action": "delete"}), map[string]any{"ok": true, "hostId": "h1", "path": `C:\data\a.txt`, "output": `moved to C:\ProgramData\ServerPanel\ai-trash\20261113-1`}), "file_manage", map[string]any{"path": `C:\ProgramData\ServerPanel\ai-trash\20261113-1\a.txt`, "target": `C:\data\a.txt`}},
		{"port opened is closed", undoHostChange(call(map[string]any{"area": "firewall", "action": "open", "name": "8080/tcp"}), map[string]any{"hostId": "h1"}), "host_change", map[string]any{"area": "firewall", "action": "close", "name": "8080/tcp"}},
		{"new site is deleted", undoHostChange(call(map[string]any{"area": "website", "action": "create", "domain": "a.test"}), map[string]any{"hostId": "h1"}), "host_change", map[string]any{"action": "delete", "domain": "a.test"}},
		{"started service is stopped", undoServiceAction(call(map[string]any{"service": "nginx", "action": "start"}), map[string]any{"hostId": "h1"}), "host_service_action", map[string]any{"service": "nginx", "action": "stop"}},
		{"background job is stopped", undoJobStart(call(nil), map[string]any{"hostId": "h1", "jobId": "j1"}), "host_job_stop", map[string]any{"jobId": "j1"}},
		{"new alert rule is deleted", undoAlertRule(call(map[string]any{"action": "create"}), map[string]any{"ruleId": "r1"}), "alert_rule_save", map[string]any{"action": "delete", "ruleId": "r1"}},
		{"cordon is lifted", undoK8sAction(call(map[string]any{"action": "cordon", "clusterId": "c1", "resource": "nodes", "name": "n1"}), nil), "k8s_workload_action", map[string]any{"action": "uncordon", "clusterId": "c1", "name": "n1"}},
		{"deployed site is deleted", undoProjectDeploy(call(nil), map[string]any{"hostId": "h1", "domain": "app.test"}), "host_change", map[string]any{"area": "website", "action": "delete", "domain": "app.test"}},
	}
	for _, item := range cases {
		if item.plan.Reason != "" || item.plan.Tool != item.tool || item.plan.Summary == "" {
			t.Errorf("%s: %+v", item.name, item.plan)
			continue
		}
		for key, want := range item.expect {
			if item.plan.Arguments[key] != want {
				t.Errorf("%s: %s = %v, want %v", item.name, key, item.plan.Arguments[key], want)
			}
		}
		if host, ok := item.plan.Arguments["hostId"]; ok && host != "h1" {
			t.Errorf("%s: undo moved to host %v", item.name, host)
		}
	}
}

func TestUndoPlansRefuseWhatTheyCannotReverse(t *testing.T) {
	call := func(arguments map[string]any) ai.LocalCall { return ai.LocalCall{HostID: "h1", Arguments: arguments} }
	for name, plan := range map[string]ai.UndoPlan{
		"edit that was rolled back": undoConfigEdit(call(nil), map[string]any{"verified": false, "path": "/etc/a"}),
		"restore that deleted":      undoConfigRestore(call(nil), map[string]any{"removed": true}),
		"failed file action":        undoFileManage(call(map[string]any{"action": "move", "target": "/b"}), map[string]any{"ok": false, "path": "/a"}),
		"chmod":                     undoFileManage(call(map[string]any{"action": "chmod"}), map[string]any{"ok": true, "path": "/a"}),
		"deleted site":              undoHostChange(call(map[string]any{"area": "website", "action": "delete", "domain": "a"}), nil),
		"killed process":            undoHostChange(call(map[string]any{"area": "processes", "action": "terminate", "pid": 9}), nil),
		"restart":                   undoServiceAction(call(map[string]any{"service": "nginx", "action": "restart"}), nil),
		"scale":                     undoK8sAction(call(map[string]any{"action": "scale"}), nil),
		"updated rule":              undoAlertRule(call(map[string]any{"action": "update"}), nil),
	} {
		if plan.Reason == "" || plan.Tool != "" {
			t.Errorf("%s: %+v", name, plan)
		}
	}
}

func TestVerifiersReadTheResult(t *testing.T) {
	ctx := context.Background()
	if check := exitCodeVerified(ctx, ai.LocalCall{}, hostexec.Result{ExitCode: 2}); check.OK {
		t.Fatal("exit 2 passed")
	}
	if check := exitCodeVerified(ctx, ai.LocalCall{}, hostexec.Result{TimedOut: true}); check.OK {
		t.Fatal("a timeout passed")
	}
	if check := resultVerified(ctx, ai.LocalCall{}, map[string]any{"path": "/a"}); check.OK {
		t.Fatal("a result without a conclusion passed")
	}
	if check := k8sResultsVerified(ctx, ai.LocalCall{}, map[string]any{"results": []k8s.Result{{Kind: "Deployment", Name: "a"}, {Kind: "Service", Name: "b", Error: "forbidden"}}}); check.OK || !strings.Contains(check.Detail, "forbidden") {
		t.Fatalf("k8s partial failure: %+v", check)
	}
	if check := startedVerified(ctx, ai.LocalCall{}, map[string]any{"started": false, "blocked": true}); check.OK {
		t.Fatal("a blocked install passed")
	}
	if check := apiCallVerified(ctx, ai.LocalCall{}, map[string]any{"status": 409, "ok": false}); check.OK {
		t.Fatal("a 409 passed")
	}
	if !pidListed("  PID USER\n 4242 root nginx", 4242) || pidListed(" 14242 root x", 4242) {
		t.Fatal("pid matching")
	}
}

// Before a change runs, the card says whether it can be undone: the
// arguments alone decide for some, the result for the others.
func TestUndoPreviewBeforeTheChangeRuns(t *testing.T) {
	call := func(arguments map[string]any) ai.LocalCall { return ai.LocalCall{HostID: "h1", Arguments: arguments} }
	expectUndoable := map[string]ai.UndoPlan{
		"config edit":       undoConfigEdit(call(nil), nil),
		"file move":         undoFileManage(call(map[string]any{"action": "move", "target": "/b"}), nil),
		"file delete":       undoFileManage(call(map[string]any{"action": "delete"}), nil),
		"background job":    undoJobStart(call(nil), nil),
		"new alert rule":    undoAlertRule(call(map[string]any{"action": "create"}), nil),
		"scheduled task":    undoScheduledTask(call(nil), nil),
		"port mapping":      undoPortMapping(call(nil), nil),
		"project deploy":    undoProjectDeploy(call(nil), nil),
		"port opened":       undoHostChange(call(map[string]any{"area": "firewall", "action": "open", "name": "80/tcp"}), nil),
		"service started":   undoServiceAction(call(map[string]any{"service": "nginx", "action": "start"}), nil),
		"restore of backup": undoConfigRestore(call(map[string]any{"backup": "/x"}), nil),
	}
	for name, plan := range expectUndoable {
		if plan.Reason != "" {
			t.Errorf("%s says it cannot be undone before running: %s", name, plan.Reason)
		}
	}
	expectPermanent := map[string]ai.UndoPlan{
		"chmod":          undoFileManage(call(map[string]any{"action": "chmod"}), nil),
		"extract":        undoFileManage(call(map[string]any{"action": "extract"}), nil),
		"site delete":    undoHostChange(call(map[string]any{"area": "website", "action": "delete", "domain": "a"}), nil),
		"restart":        undoServiceAction(call(map[string]any{"service": "nginx", "action": "restart"}), nil),
		"restore remove": undoConfigRestore(call(map[string]any{"remove": true}), nil),
		"rule update":    undoAlertRule(call(map[string]any{"action": "update"}), nil),
	}
	for name, plan := range expectPermanent {
		if plan.Reason == "" {
			t.Errorf("%s is not marked permanent before running", name)
		}
	}
}
