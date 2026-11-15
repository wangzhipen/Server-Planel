package aitools

import (
	"os/exec"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/hostexec"
	"github.com/dapenginfo/server-panel-v4/internal/operations"
)

func TestFilePathsAndGuards(t *testing.T) {
	for raw, want := range map[string]string{"/var/www/../www/site/": "/var/www/site", "/": "/"} {
		if got, err := cleanFilePath(raw, false); err != nil || got != want {
			t.Fatalf("clean %q = %q, %v", raw, got, err)
		}
	}
	for raw, want := range map[string]string{`C:\inetpub\wwwroot\`: `C:\inetpub\wwwroot`, `D:/data/app`: `D:\data\app`, `C:\`: `C:\`} {
		if got, err := cleanFilePath(raw, true); err != nil || got != want {
			t.Fatalf("clean windows %q = %q, %v", raw, got, err)
		}
	}
	for _, raw := range []string{"", "relative/path", "/tmp/a\nb"} {
		if _, err := cleanFilePath(raw, false); err == nil {
			t.Fatalf("%q was accepted", raw)
		}
	}
	if _, err := cleanFilePath(`inetpub`, true); err == nil {
		t.Fatal("a relative Windows path was accepted")
	}
	for _, guarded := range []string{"/etc", "/usr", "/", "/home"} {
		if changeablePath(guarded, false, true) == nil {
			t.Fatalf("deleting %s was allowed", guarded)
		}
	}
	for _, guarded := range []string{"/proc/1", "/etc/server-panel/agent.json", "/var/lib/server-panel/panel.db"} {
		if changeablePath(guarded, false, false) == nil {
			t.Fatalf("changing %s was allowed", guarded)
		}
	}
	if changeablePath("/etc/nginx/conf.d/old.conf", false, true) != nil || changeablePath("/www/wwwroot/site", false, true) != nil {
		t.Fatal("an ordinary path was refused")
	}
	if changeablePath(`C:\Windows\System32`, true, true) == nil || changeablePath(`C:\`, true, true) == nil || changeablePath(`D:\sites\old`, true, true) != nil {
		t.Fatal("Windows guards")
	}
}

// Every Linux script the file tools generate must parse, including paths
// with quotes and spaces.
func TestFileScriptsParse(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh")
	}
	odd := "/srv/it's a dir/file.tar.gz"
	scripts := []string{}
	for _, action := range []string{"list", "stat", "find", "grep", "du", "tail"} {
		script, err := linuxBrowseScript(action, odd, "needle's", false, map[string]any{})
		if err != nil {
			t.Fatal(action, err)
		}
		scripts = append(scripts, script)
	}
	for _, action := range []string{"mkdir", "copy", "move", "delete", "chmod", "chown", "compress", "extract"} {
		arguments := map[string]any{"mode": "755", "owner": "www:www"}
		target := "/srv/out dir/x.tar.gz"
		script, err := linuxManageScript(action, odd, target, true, arguments)
		if err != nil {
			t.Fatal(action, err)
		}
		scripts = append(scripts, script)
	}
	for _, script := range scripts {
		if strings.Contains(script, "\t") {
			t.Fatalf("literal tab in %q", script)
		}
		command := exec.Command(sh, "-n")
		command.Stdin = strings.NewReader(script)
		if output, err := command.CombinedOutput(); err != nil {
			t.Fatalf("%q does not parse: %s", script, output)
		}
	}
	if _, err := linuxManageScript("chmod", "/srv/a", "", false, map[string]any{"mode": "755; rm -rf /"}); err == nil {
		t.Fatal("a mode with a command was accepted")
	}
	if _, err := linuxManageScript("chown", "/srv/a", "", false, map[string]any{"owner": "$(id)"}); err == nil {
		t.Fatal("an owner with a command was accepted")
	}
	for _, action := range []string{"list", "stat", "find", "grep", "du", "tail"} {
		if _, err := windowsBrowseScript(action, `C:\it's`, "x", true, map[string]any{}); err != nil {
			t.Fatal(action, err)
		}
	}
	if script, _ := windowsManageScript("delete", `C:\site's`, "", nil); !strings.Contains(script, `'C:\site''s'`) {
		t.Fatalf("PowerShell quoting: %s", script)
	}
}

func TestParseListing(t *testing.T) {
	entries := parseListing("d|755|root:root|4096|2026-10-01 10:00|conf.d\nf|644|root:root|120|2026-10-01 10:01|a|b.conf\n")
	if len(entries) != 2 || entries[0]["type"] != "dir" || entries[1]["name"] != "a|b.conf" || entries[1]["size"].(int64) != 120 {
		t.Fatalf("entries = %v", entries)
	}
	if raw := parseListing("total 4\ndrwxr-xr-x 2 root root 4096 Oct 1 conf.d"); len(raw) != 1 || raw[0]["raw"] == nil {
		t.Fatalf("ls fallback = %v", raw)
	}
}

// The tools offer only actions the operations service accepts, and every
// change is one the service treats as a mutation (so it is confirmed and
// audited).
func TestHostOperationVocabulary(t *testing.T) {
	for area, actions := range hostChangeActions {
		for _, action := range actions {
			if !operations.IsMutatingOperation(hostOpRequest(map[string]any{"area": area, "action": action})) {
				t.Fatalf("%s %s is not a mutation", area, action)
			}
		}
	}
	for area, actions := range hostQueryActions {
		for _, action := range actions {
			if operations.IsMutatingOperation(hostOpRequest(map[string]any{"area": area, "action": action})) {
				t.Fatalf("%s %s is offered as a read", area, action)
			}
		}
	}
	if hostOpRisk(map[string]any{"area": "website", "action": "delete"}) != "L3" || hostOpRisk(map[string]any{"area": "cron", "action": "create"}) != "L2" {
		t.Fatal("risk grading")
	}
	request := hostOpRequest(map[string]any{"area": "cron", "action": "create", "name": "backup", "schedule": "0 3 * * *", "command": "/usr/local/bin/backup.sh", "confirm": true})
	request.Confirm = true
	if err := operations.ValidateRequest(request); err != nil {
		t.Fatalf("a well-formed cron task is refused: %v", err)
	}
}

func TestCatalogReopensUserAndGroupRoutes(t *testing.T) {
	catalog := panelCatalog()
	for _, name := range []string{"users.list", "users.update", "users.host.grant", "hostgroups.create", "hostmeta.set", "settings.security.update"} {
		if _, ok := catalog.operations[name]; !ok {
			t.Fatalf("%s is not reachable", name)
		}
	}
	for _, name := range []string{"users.create", "users.password", "users.mfa.reset", "account.password", "credentials.list", "settings.import"} {
		if _, ok := catalog.operations[name]; ok {
			t.Fatalf("%s must stay out of reach", name)
		}
	}
	if operationRisk(catalog.operations["users.update"], nil) != "L3" || operationRisk(catalog.operations["hostgroups.create"], nil) != "L2" {
		t.Fatal("risk grading of reopened routes")
	}
}

// The file manager's delete goes to a recycle folder and comes back with
// move, so it is a change (L2); a shell rm is a loss (L3). They were the other
// way round (O5 in acceptance, r390).
func TestRecoverableDeleteIsNotRiskierThanRm(t *testing.T) {
	var manage *ai.LocalTool
	for _, tool := range (&Deps{definitions: true}).fileTools(true) {
		if tool.Name == "file_manage" {
			tool := tool
			manage = &tool
		}
	}
	if manage == nil || manage.RiskFor == nil {
		t.Fatal("file_manage is not defined")
	}
	if got := manage.RiskFor(map[string]any{"action": "delete", "path": "/srv/a.txt"}); got != "L2" {
		t.Fatalf("recoverable delete = %s, want L2", got)
	}
	if got := manage.RiskFor(map[string]any{"action": "chmod", "path": "/srv", "recursive": true}); got != "L3" {
		t.Fatalf("recursive chmod = %s, want L3", got)
	}
	if got := hostexec.CommandRisk("rm /srv/a.txt"); got != "L3" {
		t.Fatalf("rm = %s, want L3", got)
	}
}
