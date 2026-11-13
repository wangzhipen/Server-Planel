package aitools

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/market"
	"github.com/dapenginfo/server-panel-v4/internal/marketrun"
)

// marketTools lets the assistant answer "can I install X here, which version,
// and install it": search the catalog, check a host's compatibility, list
// what the market installed, and (admins, with confirmation) start an install.
func (d *Deps) marketTools(admin bool) []ai.LocalTool {
	if !d.definitions && (d.Market == nil || d.Market.Catalog == nil) {
		return nil
	}
	tools := []ai.LocalTool{
		{Name: "market_search", ReadOnly: true, Description: "搜索软件市场（编程语言、Web 服务器、数据库、缓存、消息队列、监控、网络服务等 70+ 款软件）：返回软件 ID、分类、版本线与可装版本。", Parameters: object(map[string]any{"query": str("关键字，例如 redis、java、mysql、web；为空则按分类列出"), "category": enum("可选分类", append([]string{""}, categoryIDs()...)...)}), Run: d.marketSearch},
		{Name: "market_check", ReadOnly: true, Description: "检查一台主机能否安装市场中的软件：根据内核、glibc、发行版版本、架构、内存、磁盘、Java、gcc、端口占用、镜像可达性逐个版本线判定 ok/warn/blocked 并给出原因与推荐版本线。安装前必须先调用。", Parameters: object(map[string]any{"hostId": str(hostIDHelp), "appId": str("可选，只看某个软件（market_search 返回的 id）")}), Run: d.marketCheck},
		{Name: "market_installed", ReadOnly: true, Description: "列出软件市场在主机上安装的软件：版本、安装目录、systemd 服务与运行状态、端口。", Parameters: object(map[string]any{"hostId": str(hostIDHelp)}), Run: d.marketInstalled},
	}
	if admin {
		tools = append(tools, ai.LocalTool{Name: "market_install", ReadOnly: false, Risk: "L2", Description: "从软件市场一键安装软件到主机（下载、校验、安装、配置 systemd 服务并启动）。会先复核兼容性，不兼容时返回阻断原因。需要用户在界面确认。返回任务 ID，可用 list_tasks 跟踪。", Parameters: object(map[string]any{"hostId": str(hostIDHelp), "appId": str("软件 ID"), "version": str("具体版本号；省略时安装推荐版本线的最新版本")}, "appId"), Summary: func(arguments map[string]any) string {
			version := arg(arguments, "version")
			if version == "" {
				version = "推荐版本"
			}
			return fmt.Sprintf("安装软件：%s %s", arg(arguments, "appId"), version)
		}, Run: d.marketInstall})
	}
	return tools
}

func categoryIDs() []string {
	out := []string{}
	for _, item := range market.Categories {
		out = append(out, item.ID)
	}
	return out
}

func lineSummary(entry market.Entry) []map[string]any {
	lines := []map[string]any{}
	for _, line := range entry.Lines {
		versions := line.Versions
		if len(versions) > 3 {
			versions = versions[:3]
		}
		item := map[string]any{"line": line.ID, "versions": versions}
		if line.LTS {
			item["lts"] = true
		}
		if line.EOL {
			item["eol"] = true
		}
		lines = append(lines, item)
	}
	return lines
}

func (d *Deps) marketSearch(ctx context.Context, call ai.LocalCall) (any, error) {
	query, category := strings.ToLower(arg(call.Arguments, "query")), arg(call.Arguments, "category")
	state := d.Market.Catalog.Catalog(false)
	results := []map[string]any{}
	for _, entry := range state.Entries {
		if category != "" && entry.Category != category {
			continue
		}
		haystack := strings.ToLower(entry.ID + " " + entry.Name + " " + entry.Summary + " " + entry.SummaryEn + " " + entry.Category)
		if query != "" && !strings.Contains(haystack, query) {
			continue
		}
		results = append(results, map[string]any{"id": entry.ID, "name": entry.Name, "category": entry.Category, "kind": entry.Kind, "summary": entry.Summary, "lines": lineSummary(entry)})
		if len(results) >= 25 {
			break
		}
	}
	return map[string]any{"matches": len(results), "apps": results, "catalogUpdatedAt": state.Updated}, nil
}

func (d *Deps) marketCheck(ctx context.Context, call ai.LocalCall) (any, error) {
	hostID, err := hostArg(call)
	if err != nil {
		return nil, err
	}
	check, err := d.Market.Check(ctx, d.user(call), hostID, false)
	if err != nil {
		return nil, err
	}
	only := arg(call.Arguments, "appId")
	counts := map[string]int{}
	apps := []map[string]any{}
	for _, app := range check.Apps {
		counts[app.Status]++
		if only != "" && app.ID != only {
			continue
		}
		if only == "" && app.Status == "ok" {
			continue
		}
		lines := []map[string]any{}
		for _, line := range app.Lines {
			reasons := []string{}
			for _, reason := range line.Reasons {
				if reason.Level != "info" {
					reasons = append(reasons, reason.Zh)
				}
			}
			lines = append(lines, map[string]any{"line": line.Line, "status": line.Status, "recommended": line.Recommended, "reasons": reasons})
		}
		apps = append(apps, map[string]any{"id": app.ID, "status": app.Status, "installed": app.Installed, "lines": lines})
	}
	note := "未列出的软件均可安装（ok）"
	if only != "" {
		note = ""
	}
	return map[string]any{"hostId": hostID, "mode": check.Mode, "facts": check.Facts, "statusCounts": counts, "apps": apps, "note": note}, nil
}

func (d *Deps) marketInstalled(ctx context.Context, call ai.LocalCall) (any, error) {
	hostID, err := hostArg(call)
	if err != nil {
		return nil, err
	}
	items, err := d.Market.Installed(ctx, d.user(call), hostID)
	if err != nil {
		return nil, err
	}
	return map[string]any{"hostId": hostID, "installed": items}, nil
}

func (d *Deps) marketInstall(ctx context.Context, call ai.LocalCall) (any, error) {
	hostID, err := hostArg(call)
	if err != nil {
		return nil, err
	}
	appID, version := arg(call.Arguments, "appId"), arg(call.Arguments, "version")
	entry, ok := d.Market.Catalog.Entry(appID)
	if !ok {
		return nil, fmt.Errorf("unknown appId %q; call market_search first", appID)
	}
	if version == "" {
		check, checkErr := d.Market.Check(ctx, d.user(call), hostID, false)
		if checkErr != nil {
			return nil, checkErr
		}
		version = recommendedVersion(entry, check)
		if version == "" {
			return map[string]any{"started": false, "reason": "没有可安装的版本线，请先用 market_check 查看阻断原因"}, nil
		}
	}
	task, err := d.Market.Start(ctx, d.user(call), hostID, "install", appID, version)
	var blocked *marketrun.BlockedError
	if errors.As(err, &blocked) {
		reasons := []string{}
		for _, reason := range blocked.Reasons {
			reasons = append(reasons, reason.Zh)
		}
		return map[string]any{"started": false, "blocked": true, "reasons": reasons}, nil
	}
	if err != nil {
		return nil, err
	}
	return map[string]any{"started": true, "taskId": task.ID, "app": appID, "version": version, "hint": "安装在后台进行；用 list_tasks 查看进度，完成后用 market_installed 查看安装目录与服务状态"}, nil
}

func recommendedVersion(entry market.Entry, check marketrun.CheckResult) string {
	for _, app := range check.Apps {
		if app.ID != entry.ID {
			continue
		}
		for _, preferRecommended := range []bool{true, false} {
			for _, line := range app.Lines {
				if line.Status == "blocked" || line.Recommended != preferRecommended {
					continue
				}
				for _, candidate := range entry.Lines {
					if candidate.ID == line.Line && len(candidate.Versions) > 0 {
						return candidate.Versions[0]
					}
				}
			}
		}
	}
	return ""
}
