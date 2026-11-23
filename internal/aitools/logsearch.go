package aitools

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
)

// logSearchTools read the audit trail and the operational logs (log audit
// LA3). They are read-only (L0) and go through the panel API as the calling
// user, so members only see their own hosts.
func (d *Deps) logSearchTools() []ai.LocalTool {
	if !d.definitions && d.PanelAPI == nil {
		return nil
	}
	return []ai.LocalTool{
		{Name: "audit_search", ReadOnly: true,
			Description: "查审计：谁在什么时候做了什么。合并面板操作（登录、改配置、执行命令、删除等）和主机事件（SSH 登录、sudo、提权、服务变动、日志断档）。可按主机、用户、时间、层（panel 面板 / host 主机）和事件类型筛选；给 query 时按关键词搜主机事件。成员只能看到自己的操作和自己能看的主机。用户问“谁动了”“什么时候登录过”“昨晚发生了什么”时调用。",
			Parameters: object(map[string]any{
				"hostId": str("可选，主机 ID"),
				"userId": str("可选，用户 ID（仅管理员有效）"),
				"since":  str("可选，时间范围：如 24h、7d，或 RFC3339 时间；默认 7d"),
				"layer":  enum("可选，只看一层", "panel", "host"),
				"kind":   str("可选，主机事件类型，逗号分隔，如 ssh_login,sudo,service_change"),
				"query":  str("可选，关键词，搜主机事件的内容"),
				"limit":  map[string]any{"type": "integer", "description": "条数，默认 30，最多 100"},
			}),
			Run: d.auditSearch},
		{Name: "audit_trace", ReadOnly: true,
			Description: "顺着一次操作的 traceId 查完整链条：面板发出的命令、Agent 确认、主机上产生的事件、引起的配置变化和终端录像。traceId 来自 audit_search 结果里的 traceId 字段（不是记录的 id：p: / h: 开头的是审计记录 id，不能用来追踪）；只有带 traceId 的记录能追踪，主机上的事件需要管理员在审计页为主机开启采集才有。用来回答“这次改动是谁、从哪里、做了哪些步骤”。没有 traceId 时直接用 audit_search 的记录回答，不要反复重试。",
			Parameters:  object(map[string]any{"traceId": str("traceId（audit_search 返回）")}),
			Run:         d.auditTrace},
		{Name: "log_search", ReadOnly: true,
			Description: "检索主机的运行日志（服务 journal、日志文件、容器日志、网站访问日志；需要管理员先在审计页为主机开启采集）。按关键词（多个词都要包含，\"引号\"表示短语）、主机、来源（如 service:nginx、docker:web、file:/var/log/app.log）、级别和时间筛选，按时间倒序返回。cluster=true 时把匹配的行归并成几类消息并计数，适合先看“都报了什么错”。contextOf 给一行的 id 时返回它前后的行。mode=attacks 返回网站访问日志的攻击摘要（可疑 IP、命中的攻击特征、404 扫描）。",
			Parameters: object(map[string]any{
				"query":     str("可选，关键词"),
				"hostId":    str("可选，主机 ID"),
				"source":    str("可选，来源，逗号分隔"),
				"level":     enum("可选，最低级别", "warning", "error"),
				"since":     str("可选，时间范围：如 1h、24h、7d；默认 24h"),
				"cluster":   map[string]any{"type": "boolean", "description": "归并成消息类别"},
				"contextOf": str("可选，某一行的 id，返回它前后各 20 行"),
				"mode":      enum("可选，attacks 时返回攻击摘要", "lines", "attacks"),
				"limit":     map[string]any{"type": "integer", "description": "行数，默认 50，最多 200"},
			}),
			Run: d.logSearch},
	}
}

func (d *Deps) auditSearch(ctx context.Context, call ai.LocalCall) (any, error) {
	limit := intArg(call.Arguments, "limit", 30, 1, 100)
	hostID := strings.TrimSpace(arg(call.Arguments, "hostId"))
	if text := strings.TrimSpace(arg(call.Arguments, "query")); text != "" {
		query := url.Values{"q": {text}, "limit": {strconv.Itoa(limit)}}
		if hostID != "" {
			query.Set("hostId", hostID)
		}
		if kind := arg(call.Arguments, "kind"); kind != "" {
			query.Set("kind", kind)
		}
		if from := sinceTime(arg(call.Arguments, "since"), 7*24*time.Hour); !from.IsZero() {
			query.Set("from", from.Format(time.RFC3339))
		}
		out, _, err := d.blueprintAPI(ctx, call, http.MethodGet, "/api/v8/log-audit/events?"+query.Encode(), nil)
		if err != nil {
			return nil, err
		}
		return map[string]any{"hostEvents": out["events"], "total": out["total"]}, nil
	}
	query := url.Values{"limit": {strconv.Itoa(limit)}}
	for _, key := range []string{"hostId", "userId", "since", "layer", "kind"} {
		if value := strings.TrimSpace(arg(call.Arguments, key)); value != "" {
			query.Set(key, value)
		}
	}
	out, _, err := d.blueprintAPI(ctx, call, http.MethodGet, "/api/v8/audit/timeline?"+query.Encode(), nil)
	if err != nil {
		return nil, err
	}
	return map[string]any{"items": out["items"], "hasMore": out["hasMore"]}, nil
}

func (d *Deps) auditTrace(ctx context.Context, call ai.LocalCall) (any, error) {
	id := strings.TrimSpace(arg(call.Arguments, "traceId"))
	if id == "" {
		return nil, errors.New("traceId is required")
	}
	if strings.HasPrefix(id, "p:") || strings.HasPrefix(id, "h:") {
		return nil, errors.New("这是审计记录的 id，不是 traceId：用 audit_search 结果里的 traceId 字段；记录没有 traceId 时无法追踪，直接根据 audit_search 的记录回答")
	}
	out, _, err := d.blueprintAPI(ctx, call, http.MethodGet, "/api/v8/audit/trace/"+url.PathEscape(id), nil)
	if err != nil {
		if strings.Contains(err.Error(), "not found") {
			return nil, errors.New("没有找到这个 traceId 的链条：它可能不是 audit_search 返回的 traceId，或这台主机没有开启日志采集；不要换着 id 重试，直接根据 audit_search 的记录回答")
		}
		return nil, err
	}
	delete(out, "success")
	return out, nil
}

// sinceTime turns "24h", "7d" or an RFC 3339 time into a start time.
func sinceTime(value string, fallback time.Duration) time.Time {
	now := time.Now().UTC()
	value = strings.TrimSpace(value)
	if days, ok := strings.CutSuffix(value, "d"); ok {
		if n, err := strconv.Atoi(days); err == nil && n > 0 && n <= 90 {
			return now.Add(-time.Duration(n) * 24 * time.Hour)
		}
	}
	if duration, err := time.ParseDuration(value); err == nil && duration > 0 {
		return now.Add(-duration)
	}
	if at, err := time.Parse(time.RFC3339, value); err == nil {
		return at
	}
	return now.Add(-fallback)
}

func (d *Deps) logSearch(ctx context.Context, call ai.LocalCall) (any, error) {
	hostID := strings.TrimSpace(arg(call.Arguments, "hostId"))
	if id := strings.TrimSpace(arg(call.Arguments, "contextOf")); id != "" {
		out, _, err := d.blueprintAPI(ctx, call, http.MethodGet, "/api/v8/log-search/context/"+url.PathEscape(id)+"?n=20", nil)
		if err != nil {
			return nil, err
		}
		return map[string]any{"lines": out["lines"], "lineId": id}, nil
	}
	if arg(call.Arguments, "mode") == "attacks" {
		query := url.Values{"days": {"7"}}
		if hostID != "" {
			query.Set("hosts", hostID)
		}
		out, _, err := d.blueprintAPI(ctx, call, http.MethodGet, "/api/v8/log-search/attacks?"+query.Encode(), nil)
		if err != nil {
			return nil, err
		}
		return out["summary"], nil
	}
	query := url.Values{"limit": {strconv.Itoa(intArg(call.Arguments, "limit", 50, 1, 200))}}
	query.Set("from", sinceTime(arg(call.Arguments, "since"), 24*time.Hour).Format(time.RFC3339))
	if text := strings.TrimSpace(arg(call.Arguments, "query")); text != "" {
		query.Set("q", text)
	}
	if hostID != "" {
		query.Set("hosts", hostID)
	}
	if source := strings.TrimSpace(arg(call.Arguments, "source")); source != "" {
		query.Set("sources", source)
	}
	if level := arg(call.Arguments, "level"); level == "warning" || level == "error" {
		query.Set("level", level)
	}
	if clustered, _ := boolField(call.Arguments, "cluster"); clustered {
		query.Set("cluster", "1")
		out, _, err := d.blueprintAPI(ctx, call, http.MethodGet, "/api/v8/log-search?"+query.Encode(), nil)
		if err != nil {
			return nil, err
		}
		return map[string]any{"clusters": out["clusters"], "matched": out["clustered"], "partial": out["partial"]}, nil
	}
	out, _, err := d.blueprintAPI(ctx, call, http.MethodGet, "/api/v8/log-search?"+query.Encode(), nil)
	if err != nil {
		return nil, err
	}
	result := map[string]any{"lines": out["lines"], "partial": out["partial"]}
	if lines, _ := out["lines"].([]any); len(lines) == 0 {
		result["hint"] = "没有匹配的行。若主机没有开启运行日志采集，请管理员在 审计 → 日志检索 → 采集设置 中为主机添加来源。"
	}
	return result, nil
}
