package ai

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
)

// The code editor (IDE) keeps, for each workspace a person opened, how they
// run it: named run configurations and the environment variables those runs
// get. It is stored on the workspace row, so forgetting the workspace
// forgets it too.

func init() {
	extensionColumns = append(extensionColumns, extensionColumn{"ai_workspaces", "ide TEXT NOT NULL DEFAULT ''"})
}

const (
	maxIDERuns    = 30
	maxIDEEnv     = 50
	maxIDECommand = 2000
)

// IDERun is one run configuration: a command run in a folder of the
// workspace (relative to its root; "" is the root).
type IDERun struct {
	Name    string `json:"name"`
	Command string `json:"command"`
	Cwd     string `json:"cwd,omitempty"`
}

// IDEEnv is an environment variable the runs and new terminals get.
type IDEEnv struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// IDESettings is what the editor keeps for a workspace.
type IDESettings struct {
	Runs []IDERun `json:"runs"`
	Env  []IDEEnv `json:"env"`
}

var (
	ideEnvName        = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,63}$`)
	errIDERunName     = errorText("每个运行配置都要有名字（最多 40 个字），名字不能重复")
	errIDERunCommand  = errorText("运行配置的命令不能为空，最多 2000 个字符，不能有换行以外的控制字符")
	errIDERunCwd      = errorText("运行目录要写工作区里的相对路径，不能用 .. 跳出去")
	errIDEEnvName     = errorText("环境变量名只能用字母、数字和下划线，不能以数字开头，不能重复")
	errIDEEnvValue    = errorText("环境变量的值最多 4000 个字符，不能有换行")
	errIDETooManyRuns = errorText("运行配置最多 30 个，环境变量最多 50 个")
)

// CleanIDESettings checks settings as the person saved them and returns
// them trimmed.
func CleanIDESettings(input IDESettings) (IDESettings, error) {
	out := IDESettings{Runs: []IDERun{}, Env: []IDEEnv{}}
	if len(input.Runs) > maxIDERuns || len(input.Env) > maxIDEEnv {
		return out, errIDETooManyRuns
	}
	names := map[string]bool{}
	for _, run := range input.Runs {
		run.Name = strings.TrimSpace(run.Name)
		run.Command = strings.TrimSpace(run.Command)
		run.Cwd = strings.Trim(strings.TrimSpace(strings.ReplaceAll(run.Cwd, "\\", "/")), "/")
		if run.Name == "" || len([]rune(run.Name)) > 40 || names[strings.ToLower(run.Name)] || strings.ContainsAny(run.Name, "\x00\r\n") {
			return out, errIDERunName
		}
		names[strings.ToLower(run.Name)] = true
		if run.Command == "" || len(run.Command) > maxIDECommand || hasControl(run.Command, true) {
			return out, errIDERunCommand
		}
		if run.Cwd == "." {
			run.Cwd = ""
		}
		if len(run.Cwd) > 500 || hasControl(run.Cwd, false) || strings.HasPrefix(run.Cwd, "~") {
			return out, errIDERunCwd
		}
		for _, part := range strings.Split(run.Cwd, "/") {
			if part == ".." {
				return out, errIDERunCwd
			}
		}
		out.Runs = append(out.Runs, run)
	}
	seen := map[string]bool{}
	for _, env := range input.Env {
		env.Name = strings.TrimSpace(env.Name)
		if !ideEnvName.MatchString(env.Name) || seen[env.Name] {
			return out, errIDEEnvName
		}
		seen[env.Name] = true
		if len(env.Value) > 4000 || hasControl(env.Value, false) {
			return out, errIDEEnvValue
		}
		out.Env = append(out.Env, env)
	}
	return out, nil
}

// hasControl reports control characters; newlines count only when lines is
// false (a command may span lines).
func hasControl(value string, lines bool) bool {
	for _, r := range value {
		if r == '\n' && lines {
			continue
		}
		if r == '\t' {
			continue
		}
		if r < 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}

// IDESettings reads what the editor keeps for one of the user's workspaces.
func (s *Service) IDESettings(ctx context.Context, userID, workspaceID string) (IDESettings, error) {
	if !s.extensions() {
		return IDESettings{}, ErrUnavailable
	}
	var raw string
	err := s.db.QueryRowContext(ctx, `SELECT ide FROM ai_workspaces WHERE id=? AND user_id=?`, strings.TrimSpace(workspaceID), userID).Scan(&raw)
	if err != nil {
		if isNoRows(err) {
			return IDESettings{}, ErrWorkspaceNotFound
		}
		return IDESettings{}, err
	}
	out := IDESettings{Runs: []IDERun{}, Env: []IDEEnv{}}
	if strings.TrimSpace(raw) != "" {
		_ = json.Unmarshal([]byte(raw), &out)
	}
	if out.Runs == nil {
		out.Runs = []IDERun{}
	}
	if out.Env == nil {
		out.Env = []IDEEnv{}
	}
	return out, nil
}

// SaveIDESettings stores the editor's settings of a workspace.
func (s *Service) SaveIDESettings(ctx context.Context, userID, workspaceID string, input IDESettings) (IDESettings, error) {
	if !s.extensions() {
		return IDESettings{}, ErrUnavailable
	}
	clean, err := CleanIDESettings(input)
	if err != nil {
		return IDESettings{}, err
	}
	data, err := json.Marshal(clean)
	if err != nil {
		return IDESettings{}, err
	}
	result, err := s.db.ExecContext(ctx, `UPDATE ai_workspaces SET ide=? WHERE id=? AND user_id=?`, string(data), strings.TrimSpace(workspaceID), userID)
	if err != nil {
		return IDESettings{}, err
	}
	if count, _ := result.RowsAffected(); count == 0 {
		return IDESettings{}, ErrWorkspaceNotFound
	}
	return clean, nil
}

func isNoRows(err error) bool { return errors.Is(err, sql.ErrNoRows) }
