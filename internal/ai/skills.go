package ai

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"sort"
	"strings"
)

// Skills (DA9): a skill is a folder with SKILL.md (front matter name and
// description, then the instructions) and any scripts or references next to
// it. The prompt lists only each skill's name and one line; the assistant
// reads the whole text with skill_load when a task needs it. A workspace's
// skill wins over the person's of the same name, and theirs over a built-in.

const (
	skillToolName   = "skill_load"
	skillsMax       = 40
	skillBodyLimit  = 24 << 10
	skillPromptLine = 160
)

var skillNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

//go:embed skills/*/SKILL.md
var builtinSkillFiles embed.FS

// Skill is one skill as the catalog knows it.
type Skill struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Source      string `json:"source"` // builtin, user or workspace
	WorkspaceID string `json:"workspaceId,omitempty"`
	// Dir is the folder relative to the workspace root (workspace skills) or
	// to the person's .server-panel folder (their own).
	Dir       string   `json:"dir,omitempty"`
	Files     []string `json:"files,omitempty"`
	Body      string   `json:"-"`
	Truncated bool     `json:"truncated,omitempty"`
}

// parseSkill reads one SKILL.md; folder is the skill's folder name.
func parseSkill(folder, text string) (Skill, bool) {
	fields, body := frontMatter(text)
	skill := Skill{Name: strings.ToLower(strings.TrimSpace(folder))}
	if name := strings.ToLower(strings.TrimSpace(fields["name"])); name != "" {
		skill.Name = name
	}
	skill.Body = strings.TrimSpace(body)
	skill.Description = clipRunes(strings.TrimSpace(fields["description"]), 300)
	if skill.Description == "" {
		skill.Description = clipRunes(firstLine(skill.Body), 120)
	}
	if !skillNamePattern.MatchString(skill.Name) || skill.Body == "" {
		return Skill{}, false
	}
	if len(skill.Body) > skillBodyLimit {
		skill.Body = clipRunes(skill.Body, skillBodyLimit)
		skill.Truncated = true
	}
	return skill, true
}

// builtinSkills are the skills shipped with the panel.
func builtinSkills() []Skill {
	var out []Skill
	_ = fs.WalkDir(builtinSkillFiles, "skills", func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || path.Base(name) != "SKILL.md" {
			return nil
		}
		data, readErr := builtinSkillFiles.ReadFile(name)
		if readErr != nil {
			return nil
		}
		if skill, ok := parseSkill(path.Base(path.Dir(name)), string(data)); ok {
			skill.Source = "builtin"
			out = append(out, skill)
		}
		return nil
	})
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// SkillCatalog is every skill this run can load: the workspaces', the
// person's own and the built-in ones, a name used once.
func (s *Service) SkillCatalog(ctx context.Context, userID, role string, workspaces []Workspace) []Skill {
	files := s.ExtensionFiles(ctx, userID, role, workspaces)
	return skillCatalog(files)
}

func skillCatalog(files []ExtensionFile) []Skill {
	seen := map[string]bool{}
	out := []Skill{}
	add := func(skill Skill) {
		if seen[skill.Name] || len(out) >= skillsMax {
			return
		}
		seen[skill.Name] = true
		out = append(out, skill)
	}
	for _, source := range []string{"workspace", "user"} {
		for _, file := range files {
			if file.Kind != "skill" || file.Source != source {
				continue
			}
			skill, ok := parseSkill(file.Name, file.Text)
			if !ok {
				continue
			}
			skill.Source = source
			skill.WorkspaceID = file.WorkspaceID
			skill.Dir = ".server-panel/skills/" + file.Name
			skill.Files = file.Files
			skill.Truncated = skill.Truncated || file.Truncated
			add(skill)
		}
	}
	for _, skill := range builtinSkills() {
		add(skill)
	}
	return out
}

// skillsPrompt is the system prompt's list of skills: names and one line.
func skillsPrompt(skills []Skill) string {
	if len(skills) == 0 {
		return ""
	}
	var out strings.Builder
	out.WriteString("\n\n## 技能（skills）\n下面每个技能是一份做某类事的详细说明。任务用得上时先调用 skill_load 读入全文再照着做；用不上就不要读。\n")
	for _, skill := range skills {
		where := map[string]string{"builtin": "内置", "user": "个人", "workspace": "工作区"}[skill.Source]
		fmt.Fprintf(&out, "- %s：%s（%s）\n", skill.Name, strings.ReplaceAll(clipRunes(skill.Description, skillPromptLine), "\n", " "), where)
	}
	return out.String()
}

// runWorkspacesKey carries the run's workspaces to the tools.
type runWorkspacesKey struct{}

// WithRunWorkspaces names the workspaces a run works in.
func WithRunWorkspaces(ctx context.Context, workspaces []Workspace) context.Context {
	return context.WithValue(ctx, runWorkspacesKey{}, workspaces)
}

// RunWorkspacesOf are the run's workspaces; found is false outside a run
// (an approval, the undo button), where nothing names them.
func RunWorkspacesOf(ctx context.Context) ([]Workspace, bool) {
	value, found := ctx.Value(runWorkspacesKey{}).([]Workspace)
	return value, found
}

func (s *Service) skillTool() LocalTool {
	return LocalTool{
		Name:        skillToolName,
		ReadOnly:    true,
		Description: "读入一个技能的全文（系统提示的“技能”一节列出了可用的技能）。技能文件夹里的脚本和参考资料按返回的 dir 和 files 用 ws_read 读取、按说明运行。",
		Parameters: map[string]any{"type": "object", "properties": map[string]any{
			"name": map[string]any{"type": "string", "description": "技能名"},
		}, "required": []string{"name"}},
		Run: func(ctx context.Context, call LocalCall) (any, error) {
			name := strings.ToLower(strings.TrimSpace(stringArgument(call.Arguments, "name")))
			if !skillNamePattern.MatchString(name) {
				return nil, errors.New("技能名无效")
			}
			workspaces, found := RunWorkspacesOf(ctx)
			if !found {
				workspaces = s.conversationWorkspaces(ctx, call.UserID, runConversation(ctx))
			}
			for _, skill := range s.SkillCatalog(ctx, call.UserID, call.Role, workspaces) {
				if skill.Name != name {
					continue
				}
				out := map[string]any{"name": skill.Name, "source": skill.Source, "description": skill.Description, "text": skill.Body}
				if skill.Truncated {
					out["truncated"] = true
				}
				if skill.Source == "workspace" {
					out["workspaceId"] = skill.WorkspaceID
					out["dir"] = skill.Dir
					out["files"] = skill.Files
				} else if skill.Source == "user" {
					out["dir"] = "~/.server-panel/skills/" + skill.Name
					out["files"] = skill.Files
					out["note"] = "个人技能在用户自己的电脑上；文件夹里的其他文件只在本机工作区里能读到。"
				}
				return out, nil
			}
			return nil, fmt.Errorf("没有名为 %s 的技能", name)
		},
	}
}
