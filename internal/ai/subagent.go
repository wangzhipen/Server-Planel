package ai

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

// agent_task (DA5): the assistant hands a sub-task to sub-agents. Each runs
// headless with a context of its own and gives back only its conclusion.
// Three roles are built in (explore, general, review); a workspace can add
// its own in .server-panel/agents/*.md and the person in the same folder
// under their home on their computer. Several run at once (3 by default, 8
// at most, D6) and share what is left of the parent's token budget. One
// that changes files works in a git worktree of its own (DA10) when the
// workspace is a repository the person let the assistant change; otherwise
// those run one after another.
// A sub-agent never asks the person anything: a change that would need a
// confirmation is not made and comes back in its conclusion.
const (
	agentToolName        = "agent_task"
	agentContextType     = "ai-agent"
	agentMaxTasks        = 8
	agentDefaultParallel = 3
	agentMaxParallel     = 8
	agentDefaultBudget   = 150000
	agentMinBudget       = 20000
	agentTimeout         = 30 * time.Minute
	agentAnswerLimit     = 8000
	agentDefsMax         = 20
	agentDefMaxBytes     = 8 << 10
	agentKeep            = time.Hour
	agentRegistryMax     = 200
	agentDefsTTL         = 2 * time.Minute
)

// PurposeAgent marks a sub-agent's model calls in the usage records.
const PurposeAgent = "agent"

var (
	errSubAgentChange = errors.New("子 Agent 不能请求用户确认，这一步没有执行：在结论里写明要做的修改和原因，交给主 Agent 处理")
	// ErrSubAgentMissing: no such sub-agent in the conversation, or it ended.
	ErrSubAgentMissing = errorText("这个子 Agent 不存在或已经结束")
	agentNamePattern   = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,39}$`)
)

// AgentDef is one kind of sub-agent.
type AgentDef struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Tools       []string `json:"tools,omitempty"`
	// Model is "" or "inherit" (the conversation's), "light" (the light
	// model in the AI settings) or a model of the conversation's provider.
	Model  string `json:"model,omitempty"`
	Prompt string `json:"-"`
	// Source is builtin, workspace or user.
	Source string `json:"source"`
	Writes bool   `json:"writes"`
}

var builtinAgents = []AgentDef{
	{Name: "explore", Source: "builtin", Model: "light", Description: "只读：快速搜索和阅读代码、配置和主机状态，回答「X 在哪 / 怎么实现的 / 有哪些地方用到」",
		Prompt: "你只读不改：用 ws_summary、code_tree、code_grep、code_outline、code_read 等工具搜索和阅读，尽快找到答案。回答时给出文件路径和行号。"},
	{Name: "general", Source: "builtin", Writes: true, Description: "能改文件、运行构建和测试，完成一块边界清楚的实现或修复",
		Prompt: "你可以改文件（code_edit / code_write 等），运行构建和测试。只改任务需要的地方，先读再改，改完运行相关的构建或测试确认通过。不要部署、不要提交 git、不要改与任务无关的文件。"},
	{Name: "review", Source: "builtin", Description: "只读审查：按清单检查一段改动或几个文件，列出问题和修改建议",
		Prompt: "你只读不改，审查交给你的改动或文件：正确性（边界、空值、错误处理、并发）、安全（注入、权限、密钥外泄）、是否符合项目约定、测试是否覆盖。每个问题给出 文件:行号、严重程度（高 / 中 / 低）和具体修改建议；没有问题就明确说没有发现问题。"},
}

// agentReadTools are tools a custom agent may list without counting as one
// that changes files.
var agentReadTools = map[string]bool{
	"ws_summary": true, "code_tree": true, "code_grep": true, "code_outline": true, "code_read": true, "code_find": true, "code_symbols": true,
	"ws_changes": true, "ws_diff": true, "git_status": true, "git_diff": true, "git_log": true, "server_inspect": true,
	"list_hosts": true, "panel_overview": true, "host_query": true, "host_metrics": true, "host_metrics_history": true,
	"host_service_logs": true, "host_diagnose": true, "config_read": true, "file_browse": true, "list_alerts": true,
	"knowledge_search": true, "web_search": true, "web_fetch": true, "project_read": true,
	// Reading code and the panel without changing anything (acceptance 2026-11-23).
	"code_glob": true, "code_find_def": true, "code_diff": true, "git_show": true, "git_blame": true, "ws_list": true, "ws_worktree_list": true,
	"lsp_definition": true, "lsp_references": true, "lsp_hover": true, "lsp_symbols": true, "lsp_diagnostics": true,
	"log_search": true, "manual_search": true, "recent_changes": true, "audit_search": true, "list_audit": true, "list_tasks": true,
	"host_profile": true, "host_docker": true, "server_app_map": true, "cert_list": true, "cron_list": true, "cron_history": true,
	"db_list": true, "db_query": true, "db_explain": true, "db_slow_queries": true, "site_list": true, "site_logs": true, "site_config_diff": true,
	"storage_overview": true, "security_overview": true, "probe_checks": true,
}

// agentBlocked are never given to a sub-agent: no nesting, nothing that
// speaks for the conversation, and nothing that goes live.
var agentBlocked = map[string]bool{
	agentToolName: true, fanoutToolName: true, "plan_submit": true, "memory_save": true, "ws_open": true,
	"ws_deploy": true, "service_setup": true, "site_proxy": true, "preview_start": true, "preview_stop": true,
	"project_deploy": true, "git_commit": true, "git_push": true,
	"term_open": true, "term_send": true, "term_read": true, "term_list": true, "term_close": true,
	"ws_worktree": true, "ws_worktree_merge": true, "ws_worktree_discard": true,
	"git_pr": true, "pr_comment": true, "review_findings": true,
}

// SubAgentRun is what a sub-agent's run carries (ChatRequest.SubAgent).
type SubAgentRun struct {
	Agent          string
	Writes         bool
	Tools          map[string]bool // nil: everything the role allows
	Prompt         string
	Workspaces     []Workspace
	ConversationID string
}

// subAgentTools keeps what a sub-agent may use.
func subAgentTools(tools []MCPTool, run *SubAgentRun) []MCPTool {
	kept := []MCPTool{}
	for _, tool := range headlessTools(tools, run.Writes) {
		if agentBlocked[tool.Name] || (run.Tools != nil && !run.Tools[tool.Name]) {
			continue
		}
		kept = append(kept, tool)
	}
	return kept
}

// subAgentPrompt is the system prompt's sub-agent section.
func subAgentPrompt(run *SubAgentRun) string {
	if run == nil {
		return ""
	}
	return "\n\n## 你是子 Agent（" + run.Agent + "）\n主 Agent 把下面这个任务交给了你。只完成这个任务；没有人会回答你的问题，也没有人能确认操作：需要用户确认的操作不会执行，把要做的修改和原因写进结论交给主 Agent。\n" +
		strings.TrimSpace(run.Prompt) +
		"\n完成后用简洁的 Markdown 给出结论：做了什么、发现了什么（带文件路径和行号）、改了哪些文件、没做完的和建议的下一步。结论是给主 Agent 看的，不要寒暄。"
}

// ParseAgentDef reads one agent file: optional front matter (name,
// description, tools, model) and the prompt after it.
func ParseAgentDef(fileName, text, source string) (AgentDef, bool) {
	def := AgentDef{Source: source}
	base := fileName
	if index := strings.LastIndexAny(base, "/\\"); index >= 0 {
		base = base[index+1:]
	}
	def.Name = strings.ToLower(strings.TrimSuffix(base, ".md"))
	body := strings.ReplaceAll(text, "\r\n", "\n")
	if strings.HasPrefix(body, "---\n") {
		if head, rest, ok := strings.Cut(body[4:], "\n---"); ok {
			body = strings.TrimPrefix(strings.TrimPrefix(rest, "\n"), "-")
			for _, line := range strings.Split(head, "\n") {
				key, value, ok := strings.Cut(line, ":")
				if !ok {
					continue
				}
				value = strings.Trim(strings.TrimSpace(value), `"'`)
				switch strings.ToLower(strings.TrimSpace(key)) {
				case "name":
					def.Name = strings.ToLower(value)
				case "description":
					def.Description = clipRunes(value, 300)
				case "model":
					def.Model = value
				case "tools":
					for _, name := range strings.FieldsFunc(strings.Trim(value, "[]"), func(r rune) bool { return r == ',' || r == ' ' }) {
						if name = strings.Trim(name, `"'`); name != "" && len(def.Tools) < 60 {
							def.Tools = append(def.Tools, name)
						}
					}
				}
			}
		}
	}
	def.Prompt = clipRunes(strings.TrimSpace(body), agentDefMaxBytes)
	if !agentNamePattern.MatchString(def.Name) || def.Prompt == "" || len(def.Model) > 160 {
		return AgentDef{}, false
	}
	for _, builtin := range builtinAgents {
		if builtin.Name == def.Name {
			return AgentDef{}, false
		}
	}
	for _, name := range def.Tools {
		if !agentReadTools[name] {
			def.Writes = true
		}
	}
	if def.Description == "" {
		def.Description = clipRunes(strings.SplitN(def.Prompt, "\n", 2)[0], 120)
	}
	return def, true
}

// AgentFile is one custom agent file as read (DA5).
type AgentFile struct {
	Path   string
	Text   string
	Source string // workspace or user
}

// AgentFilesLoader reads the custom agent files for a run: those of the
// workspaces, and the person's own on the computer the run came from.
type AgentFilesLoader func(ctx context.Context, userID, role string, workspaces []Workspace) ([]AgentFile, error)

// SetAgentFilesLoader wires the reader of custom agents.
func (s *Service) SetAgentFilesLoader(loader AgentFilesLoader) { s.agentFiles = loader }

var agentDefsCache = struct {
	sync.Mutex
	items map[string]agentDefsEntry
}{items: map[string]agentDefsEntry{}}

type agentDefsEntry struct {
	defs []AgentDef
	at   time.Time
}

// AgentCatalog is the built-in agents and the custom ones this run can use.
func (s *Service) AgentCatalog(ctx context.Context, userID, role string, workspaces []Workspace) []AgentDef {
	out := append([]AgentDef{}, builtinAgents...)
	if s == nil || s.agentFiles == nil {
		return out
	}
	ids := make([]string, 0, len(workspaces))
	for _, ws := range workspaces {
		ids = append(ids, ws.ID)
	}
	key := userID + "|" + ClientDeviceOf(ctx) + "|" + strings.Join(ids, ",")
	agentDefsCache.Lock()
	entry, ok := agentDefsCache.items[key]
	agentDefsCache.Unlock()
	if !ok || time.Since(entry.at) > agentDefsTTL {
		files, _ := s.agentFiles(ctx, userID, role, workspaces)
		entry = agentDefsEntry{at: time.Now(), defs: customAgents(files)}
		agentDefsCache.Lock()
		if len(agentDefsCache.items) > 500 {
			agentDefsCache.items = map[string]agentDefsEntry{}
		}
		agentDefsCache.items[key] = entry
		agentDefsCache.Unlock()
	}
	return append(out, entry.defs...)
}

// ForgetAgentDefs drops the cached custom agents (a file changed).
func ForgetAgentDefs() {
	agentDefsCache.Lock()
	agentDefsCache.items = map[string]agentDefsEntry{}
	agentDefsCache.Unlock()
}

// customAgents parses the files; a workspace's agent wins over the person's
// of the same name.
func customAgents(files []AgentFile) []AgentDef {
	sort.SliceStable(files, func(i, j int) bool { return files[i].Source == "workspace" && files[j].Source != "workspace" })
	seen := map[string]bool{}
	out := []AgentDef{}
	for _, file := range files {
		def, ok := ParseAgentDef(file.Path, file.Text, file.Source)
		if !ok || seen[def.Name] || len(out) >= agentDefsMax {
			continue
		}
		seen[def.Name] = true
		out = append(out, def)
	}
	return out
}

// agentsPrompt lists the custom agents for the main assistant.
func agentsPrompt(defs []AgentDef) string {
	lines := []string{}
	for _, def := range defs {
		if def.Source != "builtin" {
			lines = append(lines, "- "+def.Name+"："+def.Description)
		}
	}
	if len(lines) == 0 {
		return ""
	}
	return "\n\n## 自定义子 Agent（agent_task 的 agent 参数可用）\n" + strings.Join(lines, "\n")
}

// SubAgentView is one sub-agent as the work panel shows it.
type SubAgentView struct {
	ID         string     `json:"id"`
	RunID      string     `json:"runId"`
	Agent      string     `json:"agent"`
	Title      string     `json:"title"`
	Status     string     `json:"status"`
	Writes     bool       `json:"writes"`
	Tools      int        `json:"tools"`
	LastTool   string     `json:"lastTool,omitempty"`
	Tokens     int64      `json:"tokens"`
	Budget     int64      `json:"budget"`
	StartedAt  time.Time  `json:"startedAt"`
	FinishedAt *time.Time `json:"finishedAt,omitempty"`
	Error      string     `json:"error,omitempty"`
	// Worktree is where a sub-agent that changes files worked (DA10).
	Worktree *AgentWorktree `json:"worktree,omitempty"`
}

// AgentWorktree names a sub-agent's worktree.
type AgentWorktree struct {
	WorkspaceID string `json:"workspaceId"`
	Branch      string `json:"branch"`
	Root        string `json:"root"`
}

type subAgentState struct {
	mu             sync.Mutex
	view           SubAgentView
	userID         string
	conversationID string
	cancel         context.CancelFunc
	meter          *usageMeter
	stopped        bool
}

func (a *subAgentState) snapshot() SubAgentView {
	a.mu.Lock()
	defer a.mu.Unlock()
	view := a.view
	if a.meter != nil && view.FinishedAt == nil {
		_, _, tokens, _ := a.meter.Totals()
		view.Tokens = tokens
	}
	return view
}

func (a *subAgentState) update(change func(view *SubAgentView)) {
	a.mu.Lock()
	change(&a.view)
	a.mu.Unlock()
}

type subAgentRegistry struct {
	mu    sync.Mutex
	items map[string]*subAgentState
}

func (r *subAgentRegistry) add(state *subAgentState) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.items == nil {
		r.items = map[string]*subAgentState{}
	}
	if len(r.items) >= agentRegistryMax {
		for id, item := range r.items {
			view := item.snapshot()
			if view.FinishedAt != nil && time.Since(*view.FinishedAt) > agentKeep/4 {
				delete(r.items, id)
			}
		}
	}
	for id, item := range r.items {
		if view := item.snapshot(); view.FinishedAt != nil && time.Since(*view.FinishedAt) > agentKeep {
			delete(r.items, id)
		}
	}
	r.items[state.view.ID] = state
}

func (r *subAgentRegistry) get(id string) *subAgentState {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.items[id]
}

func (r *subAgentRegistry) list(userID, conversationID string) []SubAgentView {
	r.mu.Lock()
	states := make([]*subAgentState, 0, len(r.items))
	for _, item := range r.items {
		if item.userID == userID && item.conversationID == conversationID {
			states = append(states, item)
		}
	}
	r.mu.Unlock()
	out := make([]SubAgentView, 0, len(states))
	for _, item := range states {
		out = append(out, item.snapshot())
	}
	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].StartedAt.Equal(out[j].StartedAt) {
			return out[i].StartedAt.Before(out[j].StartedAt)
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// SubAgents are the conversation's sub-agents the panel still remembers.
func (s *Service) SubAgents(userID, conversationID string) []SubAgentView {
	return s.agents.list(userID, strings.TrimSpace(conversationID))
}

// StopSubAgent stops one of the person's sub-agents; its run carries on.
func (s *Service) StopSubAgent(userID, conversationID, id string) error {
	state := s.agents.get(strings.TrimSpace(id))
	if state == nil || state.userID != userID || state.conversationID != strings.TrimSpace(conversationID) {
		return ErrSubAgentMissing
	}
	state.mu.Lock()
	finished := state.view.FinishedAt != nil
	if !finished {
		state.stopped = true
	}
	cancel := state.cancel
	state.mu.Unlock()
	if finished {
		return ErrSubAgentMissing
	}
	if cancel != nil {
		cancel()
	}
	return nil
}

// Run conversation and parent run in the context, for the tools a turn runs.
type runConversationKey struct{}
type parentRunKey struct{}

func withRunConversation(ctx context.Context, conversationID string) context.Context {
	return context.WithValue(ctx, runConversationKey{}, strings.TrimSpace(conversationID))
}

func runConversation(ctx context.Context) string {
	value, _ := ctx.Value(runConversationKey{}).(string)
	return value
}

// ChangeRunID is the run a file change counts toward: a sub-agent's changes
// belong to the run that started it, so the work panel lists them.
func ChangeRunID(ctx context.Context) string {
	if parent, _ := ctx.Value(parentRunKey{}).(string); parent != "" {
		return parent
	}
	return requestID(ctx)
}

// AgentTask is one task given to agent_task.
type AgentTask struct {
	Agent string
	Title string
	Task  string
}

// AgentResult is one sub-agent's row in agent_task's result.
type AgentResult struct {
	ID        string   `json:"id"`
	Agent     string   `json:"agent"`
	Title     string   `json:"title"`
	Status    string   `json:"status"`
	Answer    string   `json:"answer,omitempty"`
	Tools     []string `json:"tools,omitempty"`
	Tokens    int64    `json:"tokens"`
	ElapsedMS int64    `json:"elapsedMs"`
	Error     string   `json:"error,omitempty"`
	// Worktree: the sub-agent's changes are on this branch, not in the
	// person's checkout, until ws_worktree_merge brings them over.
	Worktree *AgentWorktree `json:"worktree,omitempty"`
	Next     string         `json:"next,omitempty"`
}

// subAgentRunner runs one sub-agent; tests replace it.
type subAgentRunner func(ctx context.Context, userID string, request ChatRequest, observe func(streamEvent)) (string, []string, error)

func (s *Service) agentTool() LocalTool {
	return LocalTool{
		Name:     agentToolName,
		ReadOnly: true,
		Description: "把子任务交给子 Agent：每个子 Agent 用独立的上下文运行，只把结论交回给你，不占你的上下文。适合：大范围搜索和阅读（explore）、边界清楚的一块实现或修复（general）、改完后的独立审查（review）、几个互不相关的子任务并行。" +
			"内置 agent：explore（只读，快速搜索阅读）、general（能改文件、跑构建测试）、review（只读审查，列问题和建议）；工作区或用户定义的自定义 agent 见系统提示。" +
			"tasks 里的任务同时运行（默认 3 个，最多 8 个），会改文件的依次运行；子 Agent 不能请求用户确认：只在已允许 AI 直接修改的工作区里改文件，需要确认的修改会写进结论交给你。" +
			"task 要写完整：目标、范围（目录 / 文件）、已知信息、要交回什么。简单的一两步查询自己做，不要派子 Agent。",
		Parameters: map[string]any{"type": "object", "properties": map[string]any{
			"tasks": map[string]any{"type": "array", "description": fmt.Sprintf("要派出的子任务，最多 %d 个", agentMaxTasks), "items": map[string]any{"type": "object", "properties": map[string]any{
				"agent": map[string]any{"type": "string", "description": "explore、general、review 或自定义 agent 的名字，默认 explore"},
				"title": map[string]any{"type": "string", "description": "一句话标题，显示在工作面板"},
				"task":  map[string]any{"type": "string", "description": "完整的任务说明"},
			}, "required": []string{"task"}}},
			"concurrency": map[string]any{"type": "integer", "description": fmt.Sprintf("同时运行几个，默认 %d，最多 %d", agentDefaultParallel, agentMaxParallel)},
		}, "required": []string{"tasks"}},
		Run: func(ctx context.Context, call LocalCall) (any, error) {
			return s.runAgentTasks(ctx, call, s.runSubAgent)
		},
	}
}

func parseAgentTasks(arguments map[string]any) ([]AgentTask, error) {
	raw, _ := arguments["tasks"].([]any)
	if len(raw) == 0 {
		// A model that sends one task without the list.
		if task := strings.TrimSpace(stringArgument(arguments, "task")); task != "" {
			raw = []any{map[string]any{"agent": stringArgument(arguments, "agent"), "title": stringArgument(arguments, "title"), "task": task}}
		}
	}
	if len(raw) == 0 {
		return nil, errors.New("tasks is required")
	}
	if len(raw) > agentMaxTasks {
		return nil, fmt.Errorf("at most %d tasks at once", agentMaxTasks)
	}
	tasks := make([]AgentTask, 0, len(raw))
	for _, item := range raw {
		object, _ := item.(map[string]any)
		task := AgentTask{Agent: strings.ToLower(strings.TrimSpace(stringArgument(object, "agent"))), Title: clipRunes(strings.TrimSpace(stringArgument(object, "title")), 80), Task: strings.TrimSpace(stringArgument(object, "task"))}
		if task.Task == "" {
			return nil, errors.New("every task needs its task text")
		}
		if task.Agent == "" {
			task.Agent = "explore"
		}
		if task.Title == "" {
			task.Title = clipRunes(strings.SplitN(task.Task, "\n", 2)[0], 80)
		}
		tasks = append(tasks, task)
	}
	return tasks, nil
}

// agentBudget splits what is left of the parent's cap between the agents.
func agentBudget(parent *usageMeter, agents int) int64 {
	budget := int64(agentDefaultBudget)
	if parent != nil && agents > 0 {
		parent.mu.Lock()
		limit, used := parent.tokenCap, parent.total
		parent.mu.Unlock()
		if limit > 0 {
			if share := (limit - used) / int64(agents); share < budget {
				budget = share
			}
		}
	}
	if budget < agentMinBudget {
		budget = agentMinBudget
	}
	return budget
}

// runWorkspaces are the workspaces a sub-agent works in: the conversation's,
// and the folder picked for it.
func (s *Service) runWorkspaces(ctx context.Context, userID string) []Workspace {
	list := s.conversationWorkspaces(ctx, userID, runConversation(ctx))
	if active := ActiveWorkspace(ctx); active != "" {
		found := false
		for _, ws := range list {
			found = found || ws.ID == active
		}
		if !found {
			if ws, err := s.Workspace(ctx, userID, active); err == nil {
				list = append([]Workspace{ws}, list...)
			}
		}
	}
	return list
}

func (s *Service) runAgentTasks(ctx context.Context, call LocalCall, run subAgentRunner) (any, error) {
	tasks, err := parseAgentTasks(call.Arguments)
	if err != nil {
		return nil, err
	}
	workspaces := s.runWorkspaces(ctx, call.UserID)
	catalog := s.AgentCatalog(ctx, call.UserID, call.Role, workspaces)
	defs := make([]AgentDef, len(tasks))
	for index, task := range tasks {
		found := false
		for _, def := range catalog {
			if def.Name == task.Agent {
				defs[index], found = def, true
				break
			}
		}
		if !found {
			names := make([]string, 0, len(catalog))
			for _, def := range catalog {
				names = append(names, def.Name)
			}
			return nil, fmt.Errorf("unknown agent %q; available: %s", task.Agent, strings.Join(names, ", "))
		}
		if defs[index].Writes && inPlanMode(ctx) {
			return nil, errPlanModeAgent
		}
	}
	parallel := agentDefaultParallel
	if value, ok := call.Arguments["concurrency"].(float64); ok && value >= 1 {
		parallel = int(value)
	}
	parallel = min(parallel, agentMaxParallel)
	budget := agentBudget(meterFrom(ctx), len(tasks))
	parentRun := requestID(ctx)
	conversationID := runConversation(ctx)
	chosen := modelChoiceFrom(ctx)
	results := make([]AgentResult, len(tasks))
	states := make([]*subAgentState, len(tasks))
	now := time.Now().UTC()
	for index, task := range tasks {
		id := "a" + strings.ReplaceAll(uuid.NewString(), "-", "")[:11]
		states[index] = &subAgentState{userID: call.UserID, conversationID: conversationID, view: SubAgentView{ID: id, RunID: parentRun, Agent: defs[index].Name, Title: task.Title, Status: "queued", Writes: defs[index].Writes, Budget: budget, StartedAt: now}}
		s.agents.add(states[index])
	}
	// RunStatus lets the page refresh the work panel's sub-agent list.
	EmitRunStatus(ctx, "agents_started", map[string]any{"agents": len(tasks)})
	slots := make(chan struct{}, parallel)
	var writes sync.Mutex
	var wait sync.WaitGroup
	for index := range tasks {
		wait.Add(1)
		go func(index int) {
			defer wait.Done()
			state, def, task := states[index], defs[index], tasks[index]
			finish := func(result AgentResult) {
				finished := time.Now().UTC()
				state.update(func(view *SubAgentView) {
					view.Status, view.Error, view.FinishedAt = result.Status, result.Error, &finished
					if result.Tokens > 0 {
						view.Tokens = result.Tokens
					}
				})
				result.ID, result.Agent, result.Title = state.view.ID, def.Name, task.Title
				results[index] = result
			}
			select {
			case slots <- struct{}{}:
			case <-ctx.Done():
				finish(AgentResult{Status: "stopped", Error: ctx.Err().Error()})
				return
			}
			defer func() { <-slots }()
			agentWorkspaces := workspaces
			var tree *AgentWorktree
			if def.Writes {
				if made, ok := s.agentWorktree(ctx, call, workspaces, state.view.ID, task.Title); ok {
					tree = &AgentWorktree{WorkspaceID: made.ID, Branch: made.Branch, Root: made.Root}
					agentWorkspaces = append([]Workspace{made}, withoutWorkspace(workspaces, made.ParentID)...)
					state.update(func(view *SubAgentView) { view.Worktree = tree })
				} else {
					writes.Lock()
					defer writes.Unlock()
				}
			}
			// Each sub-agent has its own meter, retry budget and request id, as
			// fan-out sub-runs do; its file changes count toward the parent run.
			detached := context.WithValue(context.WithValue(ctx, usageMeterKey{}, nil), providerRetryBudgetKey{}, (*providerRetryBudget)(nil))
			detached = context.WithValue(detached, parentRunKey{}, parentRun)
			if tree != nil {
				detached = WithActiveWorkspace(detached, tree.WorkspaceID)
			}
			subCtx, cancel := context.WithTimeout(WithRequestID(detached, parentRun+"/agent-"+state.view.ID), agentTimeout)
			defer cancel()
			subCtx, meter := withUsageMeter(subCtx)
			meter.setCap(budget)
			state.mu.Lock()
			stopped := state.stopped
			state.cancel, state.meter = cancel, meter
			state.view.Status, state.view.StartedAt = "running", time.Now().UTC()
			state.mu.Unlock()
			if stopped {
				finish(AgentResult{Status: "stopped"})
				return
			}
			providerID, model := chosen.providerID, chosen.model
			switch strings.ToLower(strings.TrimSpace(def.Model)) {
			case "", "inherit":
				providerID, model = s.agentTarget(ctx, providerID, model)
			case "light":
				providerID, model = s.lightTarget(ctx, providerID, model)
			default:
				model = strings.TrimSpace(def.Model)
			}
			var allowed map[string]bool
			if len(def.Tools) > 0 {
				allowed = map[string]bool{}
				for _, name := range def.Tools {
					allowed[name] = true
				}
			}
			memory := false
			request := ChatRequest{
				ProviderID: providerID, Model: model, HostID: call.HostID, ContextType: agentContextType, Mode: ModeStandard,
				Memory: &memory, Headless: true, UserRole: call.Role,
				Messages: []ChatMessage{{Role: "user", Content: task.Task}},
				SubAgent: &SubAgentRun{Agent: def.Name, Writes: def.Writes, Tools: allowed, Prompt: def.Prompt + worktreeNote(tree), Workspaces: agentWorkspaces, ConversationID: conversationID},
			}
			started := time.Now()
			answer, tools, err := run(subCtx, call.UserID, request, func(event streamEvent) {
				if event.Type == "tool.started" && event.ToolName != "" {
					state.update(func(view *SubAgentView) { view.Tools++; view.LastTool = event.ToolName })
				}
			})
			_, _, tokens, _ := meter.Totals()
			result := AgentResult{Status: "done", Answer: clipRunes(strings.TrimSpace(answer), agentAnswerLimit), Tools: tools, Tokens: tokens, ElapsedMS: time.Since(started).Milliseconds(), Worktree: tree}
			if tree != nil {
				result.Next = "这个子 Agent 的改动在 worktree " + tree.WorkspaceID + "（分支 " + tree.Branch + "）里，还没进入用户的工作区：检查后用 ws_worktree_merge 合并，或用 ws_worktree_discard 丢弃。"
			}
			state.mu.Lock()
			stopped = state.stopped
			state.mu.Unlock()
			switch {
			case stopped:
				result.Status, result.Error = "stopped", "用户停止了这个子 Agent"
			case errors.Is(err, ErrRunBudget):
				result.Status, result.Error = "over_budget", "用完了分到的 Token 预算，结论可能不完整"
			case errors.Is(err, context.DeadlineExceeded):
				result.Status, result.Error = "timeout", "超时（30 分钟）"
			case errors.Is(err, context.Canceled):
				result.Status, result.Error = "stopped", "已停止"
			case err != nil:
				result.Status, result.Error = "failed", clipRunes(err.Error(), 300)
			case result.Answer == "":
				result.Status, result.Error = "failed", "没有给出结论"
			}
			finish(result)
		}(index)
	}
	wait.Wait()
	EmitRunStatus(ctx, "agents_finished", map[string]any{"agents": len(tasks)})
	var tokens int64
	counts := map[string]int{}
	for _, row := range results {
		tokens += row.Tokens
		counts[row.Status]++
	}
	out := map[string]any{"agents": results, "total": len(results), "statusCounts": counts, "tokens": tokens, "tokenBudgetEach": budget}
	if counts["done"] < len(results) {
		out["note"] = "有子 Agent 没有正常完成：看各自的 error；需要时自己接着做，或换个说法重新派出。"
	}
	return out, nil
}

// runSubAgent runs one sub-agent and returns its conclusion.
func (s *Service) runSubAgent(ctx context.Context, userID string, request ChatRequest, observe func(streamEvent)) (string, []string, error) {
	collector := &eventCollector{onEvent: observe}
	err := s.Stream(ctx, userID, request, collector)
	content := strings.TrimSpace(reasoningFilter{}.Strip(collector.content()))
	if err == nil {
		if message := collector.failure(); message != "" {
			err = errors.New(message)
		}
	}
	return content, collector.toolNames(), err
}

// subAgentConversation is the conversation a sub-agent's usage counts toward.
func subAgentConversation(input ChatRequest) string {
	if input.SubAgent != nil {
		return input.SubAgent.ConversationID
	}
	return ""
}
