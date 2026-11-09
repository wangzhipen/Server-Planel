package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/dapenginfo/server-panel-v4/internal/ai"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

// rateLimiter allows each token a number of requests in any one minute.
type rateLimiter struct {
	mu      sync.Mutex
	windows map[string][]time.Time
	noted   map[string]time.Time
}

// note reports whether a refusal for key should be audited: once a minute,
// so a client hammering past its limit does not flood the log.
func (r *rateLimiter) note(key string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.noted == nil {
		r.noted = map[string]time.Time{}
	}
	if at, ok := r.noted[key]; ok && time.Since(at) < time.Minute {
		return false
	}
	r.noted[key] = time.Now()
	return true
}

// failureNote is the reason a call failed, short enough for the audit log.
func failureNote(err error) string {
	text := strings.Join(strings.Fields(err.Error()), " ")
	if runes := []rune(text); len(runes) > 200 {
		text = string(runes[:200]) + "…"
	}
	return text
}

func (r *rateLimiter) allow(key string, perMinute int) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := time.Now()
	recent := r.windows[key][:0]
	for _, at := range r.windows[key] {
		if now.Sub(at) < time.Minute {
			recent = append(recent, at)
		}
	}
	if len(recent) >= perMinute {
		r.windows[key] = recent
		return false
	}
	r.windows[key] = append(recent, now)
	return true
}

// A task is a tool call started with async=true. Tasks live in memory for
// an hour after they finish; only the token that started one can see it.
type task struct {
	mu       sync.Mutex
	id       string
	tokenID  string
	tool     string
	status   string // running | done | failed | canceled
	started  time.Time
	finished time.Time
	result   any
	err      string
	stop     context.CancelFunc
}

func (t *task) state() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.status
}

func (t *task) cancel() {
	t.mu.Lock()
	running := t.status == "running"
	t.mu.Unlock()
	if running {
		t.stop()
	}
}

func (t *task) view() map[string]any {
	t.mu.Lock()
	defer t.mu.Unlock()
	end := t.finished
	if end.IsZero() {
		end = time.Now()
	}
	view := map[string]any{"taskId": t.id, "tool": t.tool, "status": t.status, "startedAt": t.started, "elapsedSeconds": int(end.Sub(t.started).Seconds())}
	if t.status != "running" {
		view["finishedAt"] = t.finished
		if t.err != "" {
			view["error"] = t.err
		} else {
			view["result"] = envelope(t.result)
		}
	}
	return view
}

type taskStore struct {
	mu    sync.Mutex
	items map[string]*task
}

const (
	taskTimeout   = 30 * time.Minute
	taskRetention = time.Hour
	maxTasks      = 200
)

func (s *taskStore) start(tokenID, tool string, run func(context.Context) (any, error)) *task {
	ctx, cancel := context.WithTimeout(context.Background(), taskTimeout)
	item := &task{id: uuid.NewString(), tokenID: tokenID, tool: tool, status: "running", started: time.Now(), stop: cancel}
	s.mu.Lock()
	s.prune()
	if s.items == nil {
		s.items = map[string]*task{}
	}
	if len(s.items) >= maxTasks {
		oldestID := ""
		var oldest time.Time
		for id, t := range s.items {
			t.mu.Lock()
			done := t.status != "running"
			at := t.finished
			t.mu.Unlock()
			if done && (oldestID == "" || at.Before(oldest)) {
				oldestID, oldest = id, at
			}
		}
		if oldestID == "" {
			s.mu.Unlock()
			cancel()
			return nil
		}
		delete(s.items, oldestID)
	}
	s.items[item.id] = item
	s.mu.Unlock()
	go func() {
		defer cancel()
		result, err := run(ctx)
		item.mu.Lock()
		defer item.mu.Unlock()
		item.finished = time.Now()
		switch {
		case errors.Is(ctx.Err(), context.Canceled):
			item.status, item.err = "canceled", "canceled"
		case err != nil:
			item.status, item.err = "failed", err.Error()
		default:
			item.status, item.result = "done", result
		}
	}()
	return item
}

func (s *taskStore) prune() {
	for id, item := range s.items {
		item.mu.Lock()
		old := item.status != "running" && time.Since(item.finished) > taskRetention
		item.mu.Unlock()
		if old {
			delete(s.items, id)
		}
	}

}

func (s *taskStore) get(tokenID, id string) (*task, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	item, ok := s.items[strings.TrimSpace(id)]
	if !ok || item.tokenID != tokenID {
		return nil, false
	}
	return item, true
}

// Resources: read-only views a client can attach as context. Each goes
// through the same tool and policy checks as a tool call.
func (c caller) resources() []any {
	list := []any{
		map[string]any{"uri": "panel://overview", "name": "面板总览", "description": "Fleet health at a glance.", "mimeType": "application/json"},
		map[string]any{"uri": "panel://hosts", "name": "主机列表", "description": "Managed hosts with status.", "mimeType": "application/json"},
		map[string]any{"uri": "panel://alerts", "name": "当前告警", "description": "Open alerts.", "mimeType": "application/json"},
		map[string]any{"uri": "panel://runbooks", "name": "预案", "description": "Saved runbooks with their steps.", "mimeType": "application/json"},
	}
	if c.server.Knowledge != nil {
		list = append(list, map[string]any{"uri": "panel://knowledge", "name": "知识库", "description": "Recent solved problems and process records.", "mimeType": "application/json"})
	}
	if strings.EqualFold(c.role, "admin") {
		list = append(list, map[string]any{"uri": "panel://reports", "name": "报告", "description": "Recent reports and process records.", "mimeType": "application/json"})
	}
	return list
}

func jsonContents(uri string, value any) map[string]any {
	encoded, _ := json.MarshalIndent(value, "", "  ")
	return map[string]any{"uri": uri, "mimeType": "application/json", "text": string(encoded)}
}

func (c caller) readResource(ctx context.Context, uri string) (map[string]any, error) {
	resourceTool := ""
	switch {
	case uri == "panel://runbooks":
		resourceTool = "runbook_list"
	case uri == "panel://knowledge":
		resourceTool = "knowledge_search"
	case strings.HasPrefix(uri, "panel://reports"):
		resourceTool = "reports"
	}
	if resourceTool != "" && !c.token.AllowsGlobalResource(resourceTool) {
		return nil, ai.ErrToolNotExposed
	}

	viaTool := func(tool string, arguments map[string]any) (map[string]any, error) {
		value, err := c.server.AI.CallServerToolFor(ctx, c.token, c.username, c.role, tool, arguments)
		if err != nil {
			return nil, err
		}
		return jsonContents(uri, value), nil
	}
	switch {
	case uri == "panel://overview":
		return viaTool("panel_overview", nil)
	case uri == "panel://hosts":
		return viaTool("list_hosts", nil)
	case uri == "panel://alerts":
		return viaTool("list_alerts", nil)
	case uri == "panel://runbooks":
		return jsonContents(uri, c.server.AI.Runbooks(ctx)), nil
	case uri == "panel://knowledge" && c.server.Knowledge != nil:
		return jsonContents(uri, c.server.Knowledge.List(50)), nil
	case uri == "panel://reports" && strings.EqualFold(c.role, "admin"):
		reports, err := c.server.AI.Reports(ctx, "", 30)
		if err != nil {
			return nil, err
		}
		rows := make([]map[string]any, 0, len(reports))
		for _, report := range reports {
			rows = append(rows, map[string]any{"id": report.ID, "uri": "panel://reports/" + report.ID, "kind": report.Kind, "title": report.Title, "summary": report.Summary, "createdAt": report.CreatedAt})
		}
		return jsonContents(uri, rows), nil
	case strings.HasPrefix(uri, "panel://reports/") && strings.EqualFold(c.role, "admin"):
		report, err := c.server.AI.Report(ctx, strings.TrimPrefix(uri, "panel://reports/"))
		if err != nil {
			return nil, err
		}
		return map[string]any{"uri": uri, "mimeType": "text/markdown", "text": report.Content}, nil
	case strings.HasPrefix(uri, "panel://hosts/"):
		return viaTool("host_metrics", map[string]any{"hostId": strings.TrimPrefix(uri, "panel://hosts/")})
	}
	return nil, fmt.Errorf("unknown or unavailable resource: %s", uri)
}

// Prompts: ready-made troubleshooting flows, plus every saved runbook.
type promptSpec struct {
	name, title, description string
	arguments                []map[string]any
	text                     func(map[string]string) string
}

var builtinPrompts = []promptSpec{
	{"troubleshoot_website", "网站打不开 / 502 排查", "Find why a site returns errors or does not load.", []map[string]any{{"name": "hostId", "description": "Host the site runs on", "required": true}, {"name": "site", "description": "Domain or site name", "required": false}},
		func(a map[string]string) string {
			return fmt.Sprintf("主机 %s 上的网站 %s 打不开或返回 502/504。请按顺序排查：1) 先 knowledge_search 查相似案例；2) 检查 Web 服务（nginx/apache）状态与错误日志；3) 检查上游应用/PHP-FPM/容器是否在运行、端口是否监听；4) 检查磁盘、内存和连接数；5) 找到根因后给出修复方案，修改前说明影响。最后总结原因、处理和验证方式。", a["hostId"], firstNonEmpty(a["site"], "（未指定）"))
		}},
	{"disk_full", "磁盘空间不足", "Find what fills a disk and what is safe to clean.", []map[string]any{{"name": "hostId", "description": "Host to check", "required": true}},
		func(a map[string]string) string {
			return fmt.Sprintf("主机 %s 磁盘空间告急。请：1) 查看各分区使用率；2) 找出占用最大的目录与文件（日志、备份、Docker 镜像与卷、临时文件）；3) 区分可以安全清理和需要确认的内容；4) 给出清理方案和预计释放空间，执行前列出将删除的路径；5) 建议日志轮转或告警阈值等长期措施。", a["hostId"])
		}},
	{"service_down", "服务停止 / 启动失败", "Why a service stopped or will not start.", []map[string]any{{"name": "hostId", "description": "Host", "required": true}, {"name": "service", "description": "Service name", "required": true}},
		func(a map[string]string) string {
			return fmt.Sprintf("主机 %s 上的服务 %s 停止或无法启动。请：1) 查看服务状态和最近日志；2) 检查配置文件语法、端口占用、依赖服务和权限；3) 检查磁盘与内存；4) 定位根因后给出修复与重启方案；5) 修复后验证服务健康。", a["hostId"], a["service"])
		}},
	{"security_check", "安全检查", "A security review of one host.", []map[string]any{{"name": "hostId", "description": "Host", "required": true}},
		func(a map[string]string) string {
			return fmt.Sprintf("对主机 %s 做一次安全检查：登录与 SSH 配置、异常登录、开放端口、防火墙、待更新的软件、可疑进程与定时任务、安全中心的最新事件。按风险高低列出发现，给出可执行的加固建议（修改需确认）。", a["hostId"])
		}},
	{"fleet_inspection", "全量巡检", "Health inspection of every host.", nil,
		func(map[string]string) string {
			return "对所有受管主机做一次健康巡检：在线状态、CPU/内存/磁盘、关键服务、告警、备份是否按时成功、证书到期。按严重程度汇总问题，每项给出主机、现象和建议处理。"
		}},
}

func (c caller) prompts(ctx context.Context) []any {
	list := []any{}
	for _, spec := range builtinPrompts {
		list = append(list, map[string]any{"name": spec.name, "title": spec.title, "description": spec.description, "arguments": spec.arguments})
	}
	for _, runbook := range c.allowedRunbooks(ctx) {
		list = append(list, map[string]any{"name": "runbook:" + runbook.Name, "title": "预案：" + runbook.Name, "description": firstNonEmpty(runbook.Description, "Saved runbook"), "arguments": []map[string]any{{"name": "hostId", "description": "Host to run it on", "required": false}}})
	}
	return list
}

func (c caller) prompt(ctx context.Context, name string, arguments map[string]string) (map[string]any, bool) {
	if arguments == nil {
		arguments = map[string]string{}
	}
	message := func(text string) map[string]any {
		return map[string]any{"messages": []any{map[string]any{"role": "user", "content": map[string]any{"type": "text", "text": text}}}}
	}
	for _, spec := range builtinPrompts {
		if spec.name == name {
			result := message(spec.text(arguments))
			result["description"] = spec.title
			return result, true
		}
	}
	if runbookName, ok := strings.CutPrefix(name, "runbook:"); ok {
		for _, runbook := range c.allowedRunbooks(ctx) {
			if runbook.Name == runbookName {
				host := firstNonEmpty(arguments["hostId"], "（请先确认目标主机）")
				result := message(fmt.Sprintf("按预案「%s」在主机 %s 上执行。逐步进行，每步说明结果；修改主机的步骤需要确认。\n\n预案步骤：\n%s", runbook.Name, host, runbook.Steps))
				result["description"] = "预案：" + runbook.Name
				return result, true
			}
		}
	}
	return nil, false
}

func (c caller) allowedRunbooks(ctx context.Context) []ai.Runbook {
	if !c.token.AllowsGlobalResource("runbook_list") {
		return nil
	}
	return c.server.AI.Runbooks(ctx)
}
