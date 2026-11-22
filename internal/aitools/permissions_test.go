package aitools

import (
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
)

func TestParseWorkspaceConfig(t *testing.T) {
	config := parseWorkspaceConfig(map[string]string{
		"settings.json": `{"permissions": {"allow": ["run_command(npm run *)"], "ask": ["code_edit(deploy/*)"], "deny": ["run_command(rm -rf *)", "bad rule("]}}`,
		"hooks.json":    `{"hooks": [{"event": "post_tool", "tools": "code_*", "command": "gofmt -w ."}, {"event": "nope", "command": "x"}]}`,
	})
	if len(config.Rules) != 3 || config.Rules[0].Action != ai.RuleAllow || config.Rules[0].Source != ai.RuleFromFile {
		t.Fatalf("rules: %+v", config.Rules)
	}
	if len(config.Hooks) != 1 || config.Hooks[0].Event != ai.HookPostTool || config.Hooks[0].Source != ai.RuleFromFile || config.Hooks[0].ID == "" {
		t.Fatalf("hooks: %+v", config.Hooks)
	}
	if len(config.Errors) != 2 {
		t.Fatalf("errors: %v", config.Errors)
	}
	if len(config.Hash) != 32 || len(config.Files) != 2 {
		t.Fatalf("hash %q files %v", config.Hash, config.Files)
	}
	changed := parseWorkspaceConfig(map[string]string{"settings.json": `{"permissions": {"allow": ["run_command(npm run *)"]}}`})
	if changed.Hash == config.Hash {
		t.Fatal("different content must hash differently")
	}
	if empty := parseWorkspaceConfig(nil); empty.Hash != "" || len(empty.Rules) != 0 {
		t.Fatalf("no files: %+v", empty)
	}
}

func TestParseHooksFileByEvent(t *testing.T) {
	hooks, problems := parseHooksFile(`{"pre_tool": [{"tools": "run_command", "command": "./check.sh"}], "run_end": [{"tools": "ignored", "command": "make lint"}]}`)
	if len(problems) != 0 || len(hooks) != 2 {
		t.Fatalf("hooks %+v problems %v", hooks, problems)
	}
	if hooks[0].Event != ai.HookPreTool || hooks[0].Tools != "run_command" || hooks[1].Event != ai.HookRunEnd || hooks[1].Tools != "" {
		t.Fatalf("hooks %+v", hooks)
	}
	if _, problems := parseHooksFile(`not json`); len(problems) != 1 {
		t.Fatalf("bad json: %v", problems)
	}
	many := `{"hooks": [` + strings.Repeat(`{"event": "run_end", "command": "true"},`, 31) + `{"event": "run_end", "command": "true"}]}`
	hooks, problems = parseHooksFile(many)
	if len(hooks) != 30 || len(problems) != 1 {
		t.Fatalf("limit: %d hooks, %v", len(hooks), problems)
	}
}

func TestWorkspaceConfigScriptHasNoTabs(t *testing.T) {
	if strings.Contains(workspaceConfigScript(), "\t") {
		t.Fatal("agent scripts must not contain tabs")
	}
}
