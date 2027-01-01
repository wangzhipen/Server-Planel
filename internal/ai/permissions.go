package ai

import (
	"context"
	"errors"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
)

// Permissions (DA6): a mode chosen in the composer, a table of rules in
// three layers (system, the user, the workspace) and hooks (hooks.go).
//
// Modes:
//   - default: reading runs; changes follow the tools' own confirmation
//     (writable workspaces, commands trusted after the first card);
//   - acceptEdits: file edits in a workspace run without a card;
//   - plan: only reading tools, and plan_present to hand in a plan;
//   - auto: everything but L3 and rules that say "ask" runs without a card
//     (D7); an administrator may switch this mode off.
//
// Rules read tool(pattern): the pattern is matched against the call's main
// argument (a command, a path, an address). Deny wins over ask, ask over
// allow. A rule from a workspace file that allows something counts only once
// the user approved that workspace's settings (the folder may be someone
// else's); its deny and ask rules count at once.

const (
	PermissionDefault     = "default"
	PermissionAcceptEdits = "acceptEdits"
	PermissionPlan        = "plan"
	PermissionAuto        = "auto"

	RuleAllow = "allow"
	RuleAsk   = "ask"
	RuleDeny  = "deny"

	RuleFromSystem    = "system"
	RuleFromUser      = "user"
	RuleFromWorkspace = "workspace"
	RuleFromFile      = "file"

	maxRulesPerUser = 200
	planPresentName = "plan_present"
)

var (
	ErrRuleInvalid  = errorText("权限规则写法不对：用 工具名(模式)，例如 run_command(npm run *)")
	ErrRuleNotFound = errorText("permission rule not found")
	ErrRuleLimit    = errorText("权限规则太多了（每人最多 200 条），先删掉一些")

	errPlanModeChange = errors.New("现在是计划模式：只能调查，不能修改。调查完用 plan_present 提交方案，等用户批准后再动手")

	ruleText      = regexp.MustCompile(`^([A-Za-z0-9_*?]{1,64})(?:\((.{0,300})\))?$`)
	shellChaining = regexp.MustCompile("[;&|`<>\\n]|\\$\\(")
)

var permissionTables = []string{
	`CREATE TABLE IF NOT EXISTS ai_permission_rules (id TEXT PRIMARY KEY, user_id TEXT NOT NULL, workspace_id TEXT NOT NULL DEFAULT '', tool TEXT NOT NULL, pattern TEXT NOT NULL, action TEXT NOT NULL, created_at TEXT NOT NULL)`,
	`CREATE INDEX IF NOT EXISTS ai_permission_rules_user ON ai_permission_rules (user_id, workspace_id)`,
}

func init() { extensionTables = append(extensionTables, permissionTables...) }

// PermissionRule is one line of the rule table.
type PermissionRule struct {
	ID          string `json:"id,omitempty"`
	Tool        string `json:"tool"`
	Pattern     string `json:"pattern"`
	Action      string `json:"action"`
	Source      string `json:"source"`
	WorkspaceID string `json:"workspaceId,omitempty"`
	CreatedAt   string `json:"createdAt,omitempty"`
	// Inactive: a workspace file's allow rule waiting for the user's approval.
	Inactive bool `json:"inactive,omitempty"`
}

// Text is the rule as people write it: tool(pattern).
func (r PermissionRule) Text() string {
	if r.Pattern == "" {
		return r.Tool
	}
	return r.Tool + "(" + r.Pattern + ")"
}

// ParsePermissionRule reads "tool(pattern)" or a bare tool name.
func ParsePermissionRule(text, action string) (PermissionRule, error) {
	text = strings.TrimSpace(text)
	match := ruleText.FindStringSubmatch(text)
	if match == nil || strings.ContainsAny(match[2], "\r\n") {
		return PermissionRule{}, ErrRuleInvalid
	}
	action = strings.ToLower(strings.TrimSpace(action))
	if action != RuleAllow && action != RuleAsk && action != RuleDeny {
		return PermissionRule{}, ErrRuleInvalid
	}
	pattern := strings.TrimSpace(match[2])
	if pattern == "*" {
		pattern = ""
	}
	return PermissionRule{Tool: match[1], Pattern: pattern, Action: action}, nil
}

// NormalizePermissionMode is the mode a request runs in. The old autonomy
// switch ("auto") still means auto; auto is refused when switched off.
func NormalizePermissionMode(mode, autonomy string) string {
	switch mode {
	case PermissionAcceptEdits, PermissionPlan, PermissionDefault:
	case PermissionAuto:
	default:
		mode = PermissionDefault
		if autonomy == "auto" {
			mode = PermissionAuto
		}
	}
	if mode == PermissionAuto && AutoModeDisabled() {
		mode = PermissionDefault
	}
	return mode
}

var autoModeOff atomic.Bool

// SetAutoModeDisabled switches the auto mode off for everyone (system
// settings, D7).
func SetAutoModeDisabled(off bool) { autoModeOff.Store(off) }

// AutoModeDisabled says whether an administrator switched auto mode off.
func AutoModeDisabled() bool { return autoModeOff.Load() }

var systemRules atomic.Value // []PermissionRule

// SetSystemRules sets the administrator's rules (system settings); lines
// that do not parse are skipped.
func SetSystemRules(lines []SystemRuleLine) {
	rules := []PermissionRule{}
	for _, line := range lines {
		rule, err := ParsePermissionRule(line.Rule, line.Action)
		if err != nil {
			continue
		}
		rule.Source = RuleFromSystem
		rules = append(rules, rule)
	}
	systemRules.Store(rules)
}

// SystemRuleLine is a system rule as settings keep it.
type SystemRuleLine struct {
	Rule   string `json:"rule"`
	Action string `json:"action"`
}

func currentSystemRules() []PermissionRule {
	if rules, ok := systemRules.Load().([]PermissionRule); ok {
		return rules
	}
	return nil
}

// editTools are the workspace file tools the accept-edits mode lets through.
var editTools = map[string]bool{"code_write": true, "code_edit": true, "code_multi_edit": true, "code_delete": true, "code_move": true, "project_write": true}

// commandTools take a shell command as their main argument.
var commandTools = map[string]bool{"run_command": true, "host_exec": true, "host_job_start": true, "term_send": true}

// ruleSubject is the part of a call a rule's pattern is matched against.
func ruleSubject(tool string, arguments map[string]any) string {
	for _, key := range []string{"command", "path", "file", "from", "url", "target", "name", "query"} {
		if value := strings.TrimSpace(stringArgument(arguments, key)); value != "" {
			return value
		}
	}
	return ""
}

// globMatch matches * (any run of characters) and ? (one character).
func globMatch(pattern, value string) bool {
	p, v := []rune(pattern), []rune(value)
	star, mark := -1, 0
	i, j := 0, 0
	for j < len(v) {
		switch {
		case i < len(p) && (p[i] == '?' || p[i] == v[j]):
			i++
			j++
		case i < len(p) && p[i] == '*':
			star, mark = i, j
			i++
		case star >= 0:
			i = star + 1
			mark++
			j = mark
		default:
			return false
		}
	}
	for i < len(p) && p[i] == '*' {
		i++
	}
	return i == len(p)
}

// ruleMatches says whether rule covers this call. A wildcard never allows a
// command that chains another (npm run * must not let "npm run x; rm -rf ~"
// through); deny and ask rules still catch it.
func ruleMatches(rule PermissionRule, tool string, arguments map[string]any) bool {
	if !globMatch(rule.Tool, tool) {
		return false
	}
	if rule.Pattern == "" {
		return true
	}
	subject := ruleSubject(tool, arguments)
	if rule.Action == RuleAllow && commandTools[tool] && strings.ContainsAny(rule.Pattern, "*?") && shellChaining.MatchString(subject) {
		return false
	}
	return globMatch(rule.Pattern, subject)
}

// decideRules is the strongest action among the rules covering the call.
func decideRules(rules []PermissionRule, tool string, arguments map[string]any) (string, PermissionRule) {
	var found PermissionRule
	action := ""
	rank := map[string]int{RuleAllow: 1, RuleAsk: 2, RuleDeny: 3}
	for _, rule := range rules {
		if rule.Inactive || !ruleMatches(rule, tool, arguments) {
			continue
		}
		if rank[rule.Action] > rank[action] {
			action, found = rule.Action, rule
		}
	}
	return action, found
}

// permissionDecision is what the rule table says about a call: "", allow,
// ask or deny, and the rule that decided.
func (s *Service) permissionDecision(ctx context.Context, input ChatRequest, tool string, arguments map[string]any) (string, PermissionRule) {
	rules := append([]PermissionRule{}, currentSystemRules()...)
	if s.extensions() && input.UserID != "" {
		workspaceID := ActiveWorkspace(ctx)
		if stored, err := s.storedRules(ctx, input.UserID, workspaceID); err == nil {
			rules = append(rules, stored...)
		}
		if workspaceID != "" {
			if config, ok := s.workspaceConfig(ctx, input.UserID, input.UserRole, workspaceID); ok {
				rules = append(rules, config.effectiveRules()...)
			}
		}
	}
	return decideRules(rules, tool, arguments)
}

// storedRules are the user's own rules and those of the workspace.
func (s *Service) storedRules(ctx context.Context, userID, workspaceID string) ([]PermissionRule, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, workspace_id, tool, pattern, action, created_at FROM ai_permission_rules WHERE user_id=? AND (workspace_id='' OR workspace_id=?) ORDER BY created_at`, userID, workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	rules := []PermissionRule{}
	for rows.Next() {
		var rule PermissionRule
		if err := rows.Scan(&rule.ID, &rule.WorkspaceID, &rule.Tool, &rule.Pattern, &rule.Action, &rule.CreatedAt); err != nil {
			return nil, err
		}
		rule.Source = RuleFromUser
		if rule.WorkspaceID != "" {
			rule.Source = RuleFromWorkspace
		}
		rules = append(rules, rule)
	}
	return rules, rows.Err()
}

// PermissionRules lists the rules that apply to the user (and, given one, a
// workspace): system, the user's, the workspace's, and its settings file.
func (s *Service) PermissionRules(ctx context.Context, userID, role, workspaceID string) ([]PermissionRule, error) {
	if !s.extensions() {
		return nil, ErrUnavailable
	}
	if workspaceID != "" {
		if _, err := s.Workspace(ctx, userID, workspaceID); err != nil {
			return nil, err
		}
	}
	rules := append([]PermissionRule{}, currentSystemRules()...)
	stored, err := s.storedRules(ctx, userID, workspaceID)
	if err != nil {
		return nil, err
	}
	rules = append(rules, stored...)
	if workspaceID != "" {
		if config, ok := s.workspaceConfig(ctx, userID, role, workspaceID); ok {
			rules = append(rules, config.listedRules()...)
		}
	}
	return rules, nil
}

// AddPermissionRule keeps a rule for the user, or for one of the user's
// workspaces when workspaceID is set.
func (s *Service) AddPermissionRule(ctx context.Context, userID, workspaceID, text, action string) (PermissionRule, error) {
	if !s.extensions() {
		return PermissionRule{}, ErrUnavailable
	}
	rule, err := ParsePermissionRule(text, action)
	if err != nil {
		return PermissionRule{}, err
	}
	workspaceID = strings.TrimSpace(workspaceID)
	if workspaceID != "" {
		if _, err := s.Workspace(ctx, userID, workspaceID); err != nil {
			return PermissionRule{}, err
		}
	}
	existing, err := s.storedRules(ctx, userID, workspaceID)
	if err != nil {
		return PermissionRule{}, err
	}
	for _, item := range existing {
		if item.WorkspaceID == workspaceID && item.Tool == rule.Tool && item.Pattern == rule.Pattern && item.Action == rule.Action {
			return item, nil
		}
	}
	var count int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM ai_permission_rules WHERE user_id=?`, userID).Scan(&count); err != nil {
		return PermissionRule{}, err
	}
	if count >= maxRulesPerUser {
		return PermissionRule{}, ErrRuleLimit
	}
	rule.ID = uuid.NewString()
	rule.WorkspaceID = workspaceID
	rule.CreatedAt = formatTime(time.Now())
	rule.Source = RuleFromUser
	if workspaceID != "" {
		rule.Source = RuleFromWorkspace
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO ai_permission_rules (id, user_id, workspace_id, tool, pattern, action, created_at) VALUES (?,?,?,?,?,?,?)`, rule.ID, userID, workspaceID, rule.Tool, rule.Pattern, rule.Action, rule.CreatedAt)
	return rule, err
}

// DeletePermissionRule removes one of the user's rules.
func (s *Service) DeletePermissionRule(ctx context.Context, userID, id string) error {
	if !s.extensions() {
		return ErrUnavailable
	}
	result, err := s.db.ExecContext(ctx, `DELETE FROM ai_permission_rules WHERE id=? AND user_id=?`, strings.TrimSpace(id), userID)
	if err != nil {
		return err
	}
	if count, _ := result.RowsAffected(); count == 0 {
		return ErrRuleNotFound
	}
	return nil
}

// suggestRule is the rule "always allow things like this" on a card would
// keep: the command's program (and subcommand), the file's folder, the
// address's site. A command that chains others is kept exactly.
func suggestRule(tool string, arguments map[string]any) string {
	subject := ruleSubject(tool, arguments)
	if subject == "" {
		return tool
	}
	if commandTools[tool] {
		if shellChaining.MatchString(subject) || strings.ContainsAny(subject, "*?()") {
			if strings.ContainsAny(subject, "*?()\r\n") {
				return ""
			}
			return tool + "(" + subject + ")"
		}
		fields := strings.Fields(subject)
		subcommands := map[string]bool{"npm": true, "pnpm": true, "yarn": true, "npx": true, "bun": true, "go": true, "cargo": true, "make": true, "python": true, "python3": true, "pip": true, "pip3": true, "docker": true, "git": true, "mvn": true, "gradle": true, "dotnet": true, "kubectl": true, "systemctl": true, "composer": true, "php": true, "node": true, "uv": true}
		if len(fields) >= 2 && subcommands[fields[0]] {
			return tool + "(" + fields[0] + " " + fields[1] + " *)"
		}
		if len(fields) == 1 {
			return tool + "(" + fields[0] + ")"
		}
		return tool + "(" + fields[0] + " *)"
	}
	if strings.ContainsAny(subject, "()*?\r\n") {
		return ""
	}
	if parsed, err := url.Parse(subject); err == nil && parsed.Scheme != "" && parsed.Host != "" {
		return tool + "(" + parsed.Scheme + "://" + parsed.Host + "/*)"
	}
	if strings.Contains(subject, "/") || strings.Contains(subject, ".") {
		dir := path.Dir(strings.ReplaceAll(subject, "\\", "/"))
		if dir == "." || dir == "/" {
			// A file at the root: that file only, not the whole workspace.
			if strings.ContainsAny(subject, "*?") {
				return ""
			}
			return tool + "(" + subject + ")"
		}
		return tool + "(" + dir + "/*)"
	}
	return tool
}

// ruleOffer is what a card carries so "always allow things like this" can
// keep the rule: where it would go and what it says.
func ruleOffer(ctx context.Context, tool string, arguments map[string]any) map[string]any {
	text := suggestRule(tool, arguments)
	if text == "" {
		return nil
	}
	offer := map[string]any{"rule": text, "scope": RuleFromUser}
	if id := ActiveWorkspace(ctx); id != "" {
		offer["scope"], offer["workspaceId"] = RuleFromWorkspace, id
	}
	return offer
}

/* ---------- workspace settings files ---------- */

// WorkspaceConfig is what a workspace's .server-panel/settings.json and
// hooks.json say. Hash covers both files, for the user's approval.
type WorkspaceConfig struct {
	Rules []PermissionRule
	Hooks []Hook
	Hash  string
	Files []string
	// Approved: the user approved this exact content (hash).
	Approved bool
	// Errors are problems reading the files, for the settings page.
	Errors []string
}

// effectiveRules are the file's rules that count now: deny and ask always,
// allow once approved.
func (c WorkspaceConfig) effectiveRules() []PermissionRule {
	rules := []PermissionRule{}
	for _, rule := range c.Rules {
		if rule.Action == RuleAllow && !c.Approved {
			continue
		}
		rules = append(rules, rule)
	}
	return rules
}

// listedRules are all the file's rules, an unapproved allow marked inactive.
func (c WorkspaceConfig) listedRules() []PermissionRule {
	rules := make([]PermissionRule, 0, len(c.Rules))
	for _, rule := range c.Rules {
		rule.Inactive = rule.Action == RuleAllow && !c.Approved
		rules = append(rules, rule)
	}
	return rules
}

// WorkspaceConfigLoader reads a workspace's settings files (aitools).
type WorkspaceConfigLoader func(ctx context.Context, userID, role string, ws Workspace) (WorkspaceConfig, error)

// SetWorkspaceConfigLoader wires the reader of workspace settings files.
func (s *Service) SetWorkspaceConfigLoader(loader WorkspaceConfigLoader) {
	if s != nil {
		s.workspaceConfigs = loader
	}
}

type cachedWorkspaceConfig struct {
	config WorkspaceConfig
	at     time.Time
}

var (
	workspaceConfigCache   sync.Map // workspace id -> cachedWorkspaceConfig
	workspaceConfigTTL     = 2 * time.Minute
	workspaceConfigTimeout = 15 * time.Second
)

// ForgetWorkspaceConfig drops the cached settings of a workspace whose
// settings files changed.
func ForgetWorkspaceConfig(workspaceID string) { workspaceConfigCache.Delete(workspaceID) }

// IsWorkspaceConfigFile says whether a workspace path is one of its settings files.
func IsWorkspaceConfigFile(relative string) bool {
	clean := path.Clean(strings.TrimPrefix(strings.ReplaceAll(relative, "\\", "/"), "./"))
	return clean == ".server-panel/settings.json" || clean == ".server-panel/hooks.json"
}

// workspaceConfig is the workspace's settings (cached), with whether the user
// approved them.
func (s *Service) workspaceConfig(ctx context.Context, userID, role, workspaceID string) (WorkspaceConfig, bool) {
	if s.workspaceConfigs == nil || workspaceID == "" {
		return WorkspaceConfig{}, false
	}
	var config WorkspaceConfig
	if cached, ok := workspaceConfigCache.Load(workspaceID); ok && time.Since(cached.(cachedWorkspaceConfig).at) < workspaceConfigTTL {
		config = cached.(cachedWorkspaceConfig).config
	} else {
		ws, err := s.Workspace(ctx, userID, workspaceID)
		if err != nil {
			return WorkspaceConfig{}, false
		}
		loadCtx, cancel := context.WithTimeout(ctx, workspaceConfigTimeout)
		config, err = s.workspaceConfigs(loadCtx, userID, role, ws)
		cancel()
		if err != nil {
			return WorkspaceConfig{}, false
		}
		workspaceConfigCache.Store(workspaceID, cachedWorkspaceConfig{config: config, at: time.Now()})
	}
	config.Approved = config.Hash != "" && s.workspaceConfigApproved(ctx, userID, workspaceID, config.Hash)
	return config, true
}

/* ---------- plan mode ---------- */

// planModeTools are the tools offered in plan mode: reading tools, the two
// command tools (which refuse anything but reading there) and plan_present.
// planModeKey marks a run in plan mode, for the tools that need to know.
type planModeKey struct{}

func withPlanMode(ctx context.Context) context.Context {
	return context.WithValue(ctx, planModeKey{}, true)
}

func inPlanMode(ctx context.Context) bool {
	on, _ := ctx.Value(planModeKey{}).(bool)
	return on
}

// errPlanModeAgent refuses a writing sub-agent while planning.
var errPlanModeAgent = errors.New("现在是计划模式：只能派只读的子 Agent（如 explore、review）调查；会改文件的子 Agent 等方案批准后再派")

func planModeTools(tools []MCPTool) []MCPTool {
	kept := slices.DeleteFunc(slices.Clone(tools), func(tool MCPTool) bool {
		switch tool.Name {
		case "run_command", "host_exec":
			return false
		case "agent_task":
			// Read-only sub-agents investigate for the plan; writing ones
			// are refused in runAgentTasks.
			return false
		case "task_fanout", planToolName, panelBatchName, "memory_save":
			return true
		}
		return !tool.ReadOnly
	})
	present := LocalTool{
		Name:        planPresentName,
		ReadOnly:    true,
		Description: "计划模式下调查完以后提交方案给用户批准。方案用 Markdown：目标、要改的文件或主机、分步做法、风险和怎么验证。提交后停止，等用户批准后才开始修改。",
		Parameters: map[string]any{"type": "object", "properties": map[string]any{
			"title": map[string]any{"type": "string", "description": "方案标题，一句话"},
			"plan":  map[string]any{"type": "string", "description": "方案正文（Markdown）"},
		}, "required": []string{"title", "plan"}},
		Run: func(_ context.Context, call LocalCall) (any, error) {
			title, plan := strings.TrimSpace(stringArgument(call.Arguments, "title")), strings.TrimSpace(stringArgument(call.Arguments, "plan"))
			if plan == "" {
				return nil, errors.New("plan 不能为空")
			}
			return map[string]any{"status": "presented", "title": clipRunes(title, 120), "plan": clipRunes(plan, 20000), "message": "方案已交给用户。停止调用工具，用一两句话说明方案要点，等用户批准。"}, nil
		},
	}
	return append(kept, MCPTool{Name: present.Name, Description: present.Description, Parameters: present.Parameters, ReadOnly: true, Risk: "L1", Status: "AVAILABLE", local: &present})
}

// planModePrompt tells the model what plan mode allows.
const planModePrompt = "\n\n## 当前是计划模式\n只调查、不修改：可以读文件、搜索、看日志、运行只读命令，不能写文件、改配置或执行有副作用的命令。调查清楚后调用 plan_present 提交方案（目标、涉及的文件或主机、分步做法、风险和验证方法），然后停下等用户批准。"

// modePrompt is the system prompt's note on the current mode.
func modePrompt(mode string) string {
	switch mode {
	case PermissionPlan:
		return planModePrompt
	case PermissionAcceptEdits:
		return "\n\n## 当前是接受编辑模式\n工作区里的文件改动会直接写入（都有快照可撤销），命令和主机改动仍按平常的确认规则。"
	case PermissionAuto:
		return "\n\n## 当前是全自动模式\n符合策略的操作直接调用，不要再口头询问批准。管理员可将同类变更合并为一次批次。高危、受保护操作和要求询问的规则仍由系统出卡。完成后读回核实，待核实或失败时不要重复提交。"
	}
	return ""
}
