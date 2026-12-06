package aitools

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
)

// ui_link (plan I2): a button in the answer that opens a place in the panel
// — a page, an object's detail drawer, a table with filters, a monitoring
// time range, or a form filled in for the user to check and submit
// themselves. The tool only builds a "panel:" link; the browser accepts it
// only for pages of its route table and the parameters below
// (frontend/src/lib/panel-links.ts, kept equal by a test).

// panelPages are the first path segments of the panel's pages
// (frontend/src/app/routes.ts).
var panelPages = []string{"", "hosts", "search", "notifications", "alerts", "monitor", "terminal", "files", "transfers", "services", "accounts", "processes", "ports", "software", "cron", "network", "storage", "penetration", "docker", "compose", "websites", "database", "backups", "deployments", "apps", "k8s", "vmlab", "plugins", "ai", "remote-desktop", "diagnostic", "mcp", "tasks", "security", "probe", "audit", "users", "settings", "ide"}

// hostSections are the sections of a host's workspace.
var hostSections = []string{"overview", "monitoring", "terminal", "files", "transfers", "services", "accounts", "processes", "ports", "software", "cron", "network", "storage", "docker", "compose", "websites", "database", "backups", "apps", "diagnostic", "penetration", "desktop"}

// prefillForms are the forms a link may fill in, with the fields each takes.
var prefillForms = map[string][]string{
	"cron":    {"name", "schedule", "command", "scope"},
	"website": {"domain", "mode", "root", "proxy", "port"},
}

var (
	linkSegment = regexp.MustCompile(`^[A-Za-z0-9._~-]{1,128}$`)
	filterKey   = regexp.MustCompile(`^[A-Za-z0-9_-]{1,40}$`)
	linkRanges  = map[string]bool{"5m": true, "15m": true, "1h": true, "6h": true, "24h": true, "7d": true, "30d": true, "90d": true, "1y": true}
)

func contains(list []string, value string) bool {
	for _, item := range list {
		if item == value {
			return true
		}
	}
	return false
}

// buildPanelLink turns the tool's arguments into a link, or says what is
// wrong with them.
func buildPanelLink(arguments map[string]any) (string, error) {
	page := strings.Trim(strings.ToLower(arg(arguments, "page")), "/")
	hostID := arg(arguments, "hostId")
	path := ""
	switch {
	case hostID != "":
		if !linkSegment.MatchString(hostID) {
			return "", errors.New("hostId 无效")
		}
		if page == "" || page == "dashboard" {
			page = "overview"
		}
		if page == "monitor" {
			page = "monitoring"
		}
		if page == "remote-desktop" {
			page = "desktop"
		}
		if !contains(hostSections, page) {
			return "", fmt.Errorf("主机页面没有 %q；可用：%s", page, strings.Join(hostSections, "、"))
		}
		path = "/hosts/" + hostID + "/" + page
	default:
		first := strings.SplitN(page, "/", 2)[0]
		if !contains(panelPages, first) || strings.Count(page, "/") > 1 {
			return "", fmt.Errorf("没有 %q 这个页面；可用：%s", page, strings.Join(panelPages[1:], "、"))
		}
		for _, part := range strings.Split(page, "/") {
			if part != "" && !linkSegment.MatchString(part) {
				return "", fmt.Errorf("页面路径 %q 无效", page)
			}
		}
		path = "/" + page
	}
	query := url.Values{}
	if search := arg(arguments, "search"); search != "" {
		query.Set("q", truncate(search, 200))
	}
	if open := arg(arguments, "open"); open != "" {
		query.Set("open", truncate(open, 200))
	}
	if table := arg(arguments, "table"); table != "" {
		query.Set("table", truncate(table, 80))
	}
	if tab := arg(arguments, "tab"); tab != "" {
		query.Set("tab", truncate(tab, 80))
	}
	for key, value := range stringMapArg(arguments, "filters") {
		if !filterKey.MatchString(key) {
			return "", fmt.Errorf("筛选项 %q 无效", key)
		}
		query.Set("f."+key, truncate(value, 200))
	}
	if value := arg(arguments, "range"); value != "" {
		if !linkRanges[value] {
			return "", fmt.Errorf("时间范围 %q 无效；可用 5m、15m、1h、6h、24h、7d、30d、90d、1y", value)
		}
		query.Set("range", value)
	}
	if form := strings.ToLower(arg(arguments, "form")); form != "" {
		fields, ok := prefillForms[form]
		if !ok {
			return "", fmt.Errorf("没有可预填的表单 %q；可用：cron、website", form)
		}
		values := map[string]string{}
		for key, value := range stringMapArg(arguments, "values") {
			if !contains(fields, key) {
				return "", fmt.Errorf("%s 表单没有字段 %q；可用：%s", form, key, strings.Join(fields, "、"))
			}
			values[key] = truncate(value, 2000)
		}
		data, _ := json.Marshal(map[string]any{"form": form, "values": values})
		query.Set("prefill", base64.RawURLEncoding.EncodeToString(data))
	}
	if len(query) > 0 {
		// Keys in a fixed order, so the same link reads the same.
		keys := make([]string, 0, len(query))
		for key := range query {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		parts := make([]string, 0, len(keys))
		for _, key := range keys {
			parts = append(parts, url.QueryEscape(key)+"="+url.QueryEscape(query.Get(key)))
		}
		path += "?" + strings.Join(parts, "&")
	}
	return "panel:" + path, nil
}

func (d *Deps) uiLink(ctx context.Context, call ai.LocalCall) (any, error) {
	link, err := buildPanelLink(call.Arguments)
	if err != nil {
		return nil, err
	}
	if hostID := arg(call.Arguments, "hostId"); hostID != "" && d.hostAccess(ctx, hostID) == ai.HostAIOff {
		return nil, errors.New("这台主机已关闭 AI 访问")
	}
	label := strings.NewReplacer("[", "", "]", "", "\n", " ", "(", "（", ")", "）").Replace(arg(call.Arguments, "label"))
	if label == "" {
		label = "打开"
	}
	label = truncate(label, 40)
	return map[string]any{
		"link":     link,
		"markdown": "[" + label + "](" + link + ")",
		"note":     "把 markdown 原样写进回答，用户看到的是一个按钮。点击只会打开页面或填好表单，不会替用户提交",
	}, nil
}

func (d *Deps) uiLinkTool() ai.LocalTool {
	return ai.LocalTool{
		Name: "ui_link", ReadOnly: true,
		Description: "生成回答里的按钮：打开面板的某个页面、某个对象的详情、带筛选的列表、某个时间范围的监控，或者预填好一个表单让用户检查后自己提交。" +
			"建议用户去某处操作或查看时调用，然后把返回的 markdown 原样写进回答。不能替用户点击或提交。",
		Parameters: object(map[string]any{
			"label":   str("按钮文字，简短，如「打开 nginx 容器」"),
			"page":    str("页面：全局页面如 alerts、tasks、k8s、settings/general；带 hostId 时为主机页面如 docker、websites、cron、monitoring、files、terminal。ide（代码编辑器）只在 Windows 桌面客户端里有，网页和手机上打开只会看到安装客户端的提示"),
			"hostId":  str("主机页面的主机 ID"),
			"search":  str("可选，列表的搜索词"),
			"filters": map[string]any{"type": "object", "description": "可选，列表筛选，键为筛选项（如 status），值为选项值，多个用逗号", "additionalProperties": map[string]any{"type": "string"}},
			"open":    str("可选，要打开详情的对象 ID（列表的行 ID，如容器 ID）"),
			"table":   str("可选，页面有多个列表时指定哪一个"),
			"tab":     str("可选，详情或页面的标签"),
			"range":   enum("可选，监控时间范围", "5m", "15m", "1h", "6h", "24h", "7d", "30d", "90d", "1y"),
			"form":    enum("可选，预填的表单（需配合对应 page）：cron=新建计划任务，website=新建网站", "cron", "website"),
			"values":  map[string]any{"type": "object", "description": "预填的字段。cron：name、schedule、command、scope(user/system)；website：domain、mode(static/proxy/php)、root、proxy、port", "additionalProperties": map[string]any{"type": "string"}},
		}, "label", "page"),
		Run: d.uiLink,
	}
}
