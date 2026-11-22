package aitools

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// A workspace's permission settings (DA6): .server-panel/settings.json holds
// rules, .server-panel/hooks.json hooks. Both are read with one script, on a
// host or on the person's computer; links that lead outside the workspace
// are not followed.
//
//	settings.json  {"permissions": {"allow": ["run_command(npm run *)"], "ask": [...], "deny": [...]}}
//	hooks.json     {"hooks": [{"event": "post_tool", "tools": "code_*", "command": "gofmt -w ."}]}
//	               or {"post_tool": [{"tools": "code_*", "command": "..."}], ...}

const (
	workspaceConfigLimit = 32 << 10
	hookSeconds          = 60
)

var workspaceConfigFiles = []string{"settings.json", "hooks.json"}

func workspaceConfigScript() string {
	var script strings.Builder
	for _, name := range workspaceConfigFiles {
		script.WriteString("p=\"$R\"/.server-panel/" + name + "\n")
		script.WriteString("if [ -f \"$p\" ]; then\n")
		script.WriteString("  Q=$(realpath -m -- \"$p\" 2>/dev/null || readlink -f -- \"$p\" 2>/dev/null || echo \"$p\")\n")
		script.WriteString("  case \"$Q\" in \"$R\"/*)\n")
		script.WriteString("    s=$(wc -c < \"$Q\" | tr -d ' ')\n")
		script.WriteString("    printf '\\n" + instructionMarker + "%s %s\\n' '" + name + "' \"$s\"\n")
		script.WriteString("    head -c " + strconv.Itoa(workspaceConfigLimit) + " -- \"$Q\";;\n")
		script.WriteString("  esac\n")
		script.WriteString("fi\n")
	}
	return script.String()
}

// LoadWorkspaceConfig reads a workspace's settings files.
func (d *Deps) LoadWorkspaceConfig(ctx context.Context, userID, role string, ws ai.Workspace) (ai.WorkspaceConfig, error) {
	w := newWorkspaceCall(ws, ai.LocalCall{UserID: userID, Role: role})
	if err := backendOf(ws).authorize(ctx, d, w.call, ws); err != nil {
		return ai.WorkspaceConfig{}, err
	}
	output, _, err := d.runInWorkspace(ctx, w, workspaceConfigScript(), 15*time.Second)
	if err != nil {
		return ai.WorkspaceConfig{}, err
	}
	files := map[string]string{}
	for _, file := range parseInstructions(output, 2*workspaceConfigLimit) {
		files[file.Path] = file.Text
	}
	return parseWorkspaceConfig(files), nil
}

// parseWorkspaceConfig reads the two files' contents (by file name).
func parseWorkspaceConfig(files map[string]string) ai.WorkspaceConfig {
	config := ai.WorkspaceConfig{Rules: []ai.PermissionRule{}, Hooks: []ai.Hook{}, Files: []string{}}
	if len(files) == 0 {
		return config
	}
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	digest := sha256.New()
	for _, name := range names {
		config.Files = append(config.Files, ".server-panel/"+name)
		digest.Write([]byte(name + "\n" + files[name] + "\n"))
	}
	config.Hash = hex.EncodeToString(digest.Sum(nil))[:32]
	if text, ok := files["settings.json"]; ok {
		var settings struct {
			Permissions map[string][]string `json:"permissions"`
		}
		if err := json.Unmarshal([]byte(text), &settings); err != nil {
			config.Errors = append(config.Errors, ".server-panel/settings.json: "+err.Error())
		}
		for _, action := range []string{ai.RuleAllow, ai.RuleAsk, ai.RuleDeny} {
			for _, line := range settings.Permissions[action] {
				rule, err := ai.ParsePermissionRule(line, action)
				if err != nil {
					config.Errors = append(config.Errors, ".server-panel/settings.json: "+line)
					continue
				}
				rule.Source = ai.RuleFromFile
				config.Rules = append(config.Rules, rule)
			}
		}
	}
	if text, ok := files["hooks.json"]; ok {
		hooks, problems := parseHooksFile(text)
		config.Hooks = append(config.Hooks, hooks...)
		config.Errors = append(config.Errors, problems...)
	}
	return config
}

func parseHooksFile(text string) ([]ai.Hook, []string) {
	var list struct {
		Hooks []ai.Hook `json:"hooks"`
	}
	var byEvent map[string]json.RawMessage
	if err := json.Unmarshal([]byte(text), &byEvent); err != nil {
		return nil, []string{".server-panel/hooks.json: " + err.Error()}
	}
	candidates := []ai.Hook{}
	if raw, ok := byEvent["hooks"]; ok {
		if err := json.Unmarshal([]byte(`{"hooks":`+string(raw)+`}`), &list); err != nil {
			return nil, []string{".server-panel/hooks.json: " + err.Error()}
		}
		candidates = list.Hooks
	} else {
		events := make([]string, 0, len(byEvent))
		for event := range byEvent {
			events = append(events, event)
		}
		sort.Strings(events)
		for _, event := range events {
			var items []ai.Hook
			if err := json.Unmarshal(byEvent[event], &items); err != nil {
				return nil, []string{".server-panel/hooks.json: " + event + ": " + err.Error()}
			}
			for _, item := range items {
				item.Event = event
				candidates = append(candidates, item)
			}
		}
	}
	hooks, problems := []ai.Hook{}, []string{}
	for index, candidate := range candidates {
		if index >= 30 {
			problems = append(problems, ".server-panel/hooks.json: 最多 30 个 hook，其余没有读")
			break
		}
		hook, err := ai.ValidHook(candidate)
		if err != nil {
			problems = append(problems, ".server-panel/hooks.json: "+candidate.Event+" "+truncate(candidate.Command, 60))
			continue
		}
		hook.Source = ai.RuleFromFile
		hook.ID = "file-" + strconv.Itoa(index+1)
		hooks = append(hooks, hook)
	}
	return hooks, problems
}

var errHookNotAllowed = errors.New("只有能管理这台主机的用户可以在上面运行 hook")

// RunHook runs one hook command in the workspace root as its owner, with the
// event's details in SP_* variables, for at most a minute.
func (d *Deps) RunHook(ctx context.Context, userID, role string, ws ai.Workspace, command string, env map[string]string) (ai.HookResult, error) {
	w := newWorkspaceCall(ws, ai.LocalCall{UserID: userID, Role: role})
	if err := backendOf(ws).authorize(ctx, d, w.call, ws); err != nil {
		return ai.HookResult{}, err
	}
	if !w.onClient() {
		if d.requireLevel(w.call, ws.HostID, hosts.LevelManage) != nil || d.hostAccess(ctx, ws.HostID) == ai.HostAIReadOnly {
			return ai.HookResult{}, errHookNotAllowed
		}
	}
	keys := make([]string, 0, len(env))
	for key := range env {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	var full strings.Builder
	for _, key := range keys {
		full.WriteString("export " + key + "=" + shQuote(env[key]) + "; ")
	}
	full.WriteString(command)
	result, err := d.runWorkspaceCommand(ctx, w, w.ws.Root, full.String(), hookSeconds)
	if err != nil {
		return ai.HookResult{}, err
	}
	return ai.HookResult{Output: result.output, ExitCode: result.exitCode, TimedOut: result.timedOut}, nil
}
