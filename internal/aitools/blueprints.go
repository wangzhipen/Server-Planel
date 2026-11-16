package aitools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
)

// Blueprints (design B): the assistant picks a recipe, fills its parameters
// from what the user said and asks once for whatever is missing; the panel
// runs the steps. blueprint_run always shows the plan card, even when the
// conversation is allowed to make changes by itself.

func (d *Deps) blueprintTools(operator bool) []ai.LocalTool {
	if !d.definitions && d.PanelAPI == nil {
		return nil
	}
	values := map[string]any{"type": "object", "description": "参数，如 {\"domain\":\"blog.example.com\"}；可选参数省略时用默认值", "additionalProperties": map[string]any{"type": "string"}}
	tools := []ai.LocalTool{
		{Name: "blueprint_list", ReadOnly: true, Description: "列出一句话上线的蓝图：静态站点、反向代理、WordPress、PHP 站点加数据库、项目型应用、市场应用加域名、仅数据库。返回每份的参数（必填、默认值、提问说明）和步骤。用户想“上线/建一个站点、应用或数据库”时先调用它选蓝图。", Parameters: object(map[string]any{}), Run: d.blueprintList},
		{Name: "blueprint_plan", ReadOnly: true, Description: "为一份蓝图生成计划（只读，不改动主机）：填默认值、校验参数、跑预检（在线、权限、系统、端口、磁盘、域名解析、同名站点与数据库），列出每步能否撤销。缺必填参数时返回 missing，把缺的一次问完。", Parameters: object(map[string]any{"hostId": str(hostIDHelp), "blueprint": str("蓝图 ID（blueprint_list 返回的 id）"), "values": values}, "blueprint"), Run: d.blueprintPlan},
		{Name: "blueprint_status", ReadOnly: true, Description: "查看一次蓝图运行：每步状态、失败原因、交付单（访问地址、后台、目录、数据库、凭据位置、证书、备份、拨测）。不给 runId 时列出这台主机最近的运行。", Parameters: object(map[string]any{"hostId": str("可选，按主机列出"), "runId": str("运行 ID")}), Run: d.blueprintStatus},
	}
	if operator {
		tools = append(tools, ai.LocalTool{Name: "blueprint_run", ReadOnly: false, Risk: "L2", AlwaysAsk: true,
			Description: "按蓝图一次配齐（环境、数据库、站点、证书、备份、拨测）。先调用 blueprint_plan，确认没有阻断后再调用；用户在计划卡片上确认后才执行，开了自动执行也一样。返回运行 ID，进度在任务中心，用 blueprint_status 查看。主机的 AI 访问级别必须是“完全”。",
			Parameters:  object(map[string]any{"hostId": str(hostIDHelp), "blueprint": str("蓝图 ID"), "values": values}, "blueprint"),
			Summary: func(arguments map[string]any) string {
				return "一句话上线：" + arg(arguments, "blueprint")
			},
			Prepare: d.blueprintPrepare, Run: d.blueprintRun})
	}
	return tools
}

func (d *Deps) blueprintAPI(ctx context.Context, call ai.LocalCall, method, path string, body any) (map[string]any, int, error) {
	var payload []byte
	if body != nil {
		payload, _ = json.Marshal(body)
	}
	var query url.Values
	if index := strings.IndexByte(path, '?'); index >= 0 {
		query, _ = url.ParseQuery(path[index+1:])
		path = path[:index]
	}
	status, response, err := d.PanelAPI(ctx, call.UserID, method, path, query, payload)
	if err != nil {
		return nil, status, err
	}
	out := map[string]any{}
	_ = json.Unmarshal(response, &out)
	if status >= 400 && status != http.StatusConflict {
		message, _ := out["message"].(string)
		if message == "" {
			message = fmt.Sprintf("HTTP %d", status)
		}
		return out, status, errors.New(message)
	}
	return out, status, nil
}

func (d *Deps) blueprintList(ctx context.Context, call ai.LocalCall) (any, error) {
	out, _, err := d.blueprintAPI(ctx, call, http.MethodGet, "/api/v8/blueprints", nil)
	if err != nil {
		return nil, err
	}
	return map[string]any{"blueprints": out["blueprints"]}, nil
}

func blueprintValues(arguments map[string]any) map[string]any {
	out := map[string]any{}
	if raw, ok := arguments["values"].(map[string]any); ok {
		for key, value := range raw {
			switch typed := value.(type) {
			case string:
				out[key] = strings.TrimSpace(typed)
			case float64:
				out[key] = fmt.Sprint(typed)
			}
		}
	}
	return out
}

func (d *Deps) blueprintPlanFor(ctx context.Context, call ai.LocalCall) (map[string]any, error) {
	hostID, err := hostArg(call)
	if err != nil {
		return nil, err
	}
	id := arg(call.Arguments, "blueprint")
	if id == "" {
		return nil, errors.New("blueprint is required; call blueprint_list first")
	}
	out, _, err := d.blueprintAPI(ctx, call, http.MethodPost, "/api/v8/blueprints/"+url.PathEscape(id)+"/plan", map[string]any{"hostId": hostID, "values": blueprintValues(call.Arguments)})
	return out, err
}

func (d *Deps) blueprintPlan(ctx context.Context, call ai.LocalCall) (any, error) {
	out, err := d.blueprintPlanFor(ctx, call)
	if err != nil {
		return nil, err
	}
	if missing, _ := out["missing"].([]any); len(missing) > 0 {
		return map[string]any{"missing": missing, "next": "把缺的参数一次问完，再调用 blueprint_plan"}, nil
	}
	return map[string]any{"plan": out["plan"], "next": "没有阻断时，调用 blueprint_run（同样的 hostId、blueprint、values），用户会在计划卡片上确认"}, nil
}

// blueprintPrepare re-plans right before the card: the card is the plan
// (what will be installed and created, what can be undone, the warnings).
// A missing parameter, a blocking check or an AI access level other than
// "full" stops here.
func (d *Deps) blueprintPrepare(ctx context.Context, call ai.LocalCall) (string, map[string]any, error) {
	hostID, err := hostArg(call)
	if err != nil {
		return "", nil, err
	}
	if d.HostAccess != nil && d.HostAccess(ctx, hostID) != "full" {
		return "", nil, errors.New("这台主机的 AI 访问级别不是“完全”，不能一句话上线；请用户在主机设置里调整，或在建站向导里手动操作")
	}
	out, err := d.blueprintPlanFor(ctx, call)
	if err != nil {
		return "", nil, err
	}
	if missing, _ := out["missing"].([]any); len(missing) > 0 {
		names := []string{}
		for _, item := range missing {
			if param, ok := item.(map[string]any); ok {
				if ask, ok := param["ask"].(map[string]any); ok {
					names = append(names, fmt.Sprint(ask["zh"]))
				}
			}
		}
		return "", nil, errors.New("还缺参数：" + strings.Join(names, "、") + "；一次问完再调用")
	}
	plan, _ := out["plan"].(map[string]any)
	if plan == nil {
		return "", nil, errors.New("没有拿到计划")
	}
	lines := []string{}
	name, _ := plan["name"].(map[string]any)
	values, _ := plan["values"].(map[string]any)
	subject := fmt.Sprint(name["zh"])
	for _, key := range []string{"domain", "database", "app"} {
		if value, ok := values[key].(string); ok && value != "" {
			subject += " · " + value
			break
		}
	}
	lines = append(lines, "一句话上线："+subject+"（风险 L2，一次确认覆盖全部步骤）")
	blocked := []string{}
	checks, _ := plan["checks"].([]any)
	for _, item := range checks {
		check, _ := item.(map[string]any)
		message, _ := check["message"].(map[string]any)
		switch check["level"] {
		case "block":
			blocked = append(blocked, fmt.Sprint(message["zh"]))
		case "warn":
			lines = append(lines, "⚠ "+fmt.Sprint(message["zh"]))
		}
	}
	if len(blocked) > 0 {
		return "", nil, errors.New("预检阻断：" + strings.Join(blocked, "；"))
	}
	steps, _ := plan["steps"].([]any)
	for index, item := range steps {
		step, _ := item.(map[string]any)
		title, _ := step["title"].(map[string]any)
		line := fmt.Sprintf("%d. %s", index+1, title["zh"])
		switch {
		case step["skipped"] == true:
			why, _ := step["why"].(map[string]any)
			line += "（跳过：" + fmt.Sprint(why["zh"]) + "）"
		case step["undoable"] == true:
			line += "（可撤销）"
		default:
			line += "（不撤销）"
		}
		if step["later"] == true {
			line += "（域名未解析时稍后自动补）"
		}
		lines = append(lines, line)
	}
	arguments := map[string]any{"hostId": hostID, "blueprint": arg(call.Arguments, "blueprint"), "values": values}
	return strings.Join(lines, "\n"), arguments, nil
}

func (d *Deps) blueprintRun(ctx context.Context, call ai.LocalCall) (any, error) {
	hostID, err := hostArg(call)
	if err != nil {
		return nil, err
	}
	if d.HostAccess != nil && d.HostAccess(ctx, hostID) != "full" {
		return nil, errors.New("这台主机的 AI 访问级别不是“完全”")
	}
	out, status, err := d.blueprintAPI(ctx, call, http.MethodPost, "/api/v8/blueprints/"+url.PathEscape(arg(call.Arguments, "blueprint"))+"/run", map[string]any{"hostId": hostID, "values": blueprintValues(call.Arguments), "confirm": true})
	if err != nil {
		return nil, err
	}
	if status == http.StatusConflict {
		message, _ := out["message"].(string)
		return nil, errors.New(message)
	}
	run, _ := out["run"].(map[string]any)
	runID, _ := run["id"].(string)
	return map[string]any{"runId": runID, "taskId": out["taskId"], "status": run["status"], "next": "进度在任务中心；用 blueprint_status 查看，完成后把交付单给用户"}, nil
}

func (d *Deps) blueprintStatus(ctx context.Context, call ai.LocalCall) (any, error) {
	if runID := arg(call.Arguments, "runId"); runID != "" {
		out, _, err := d.blueprintAPI(ctx, call, http.MethodGet, "/api/v8/blueprints/runs/"+url.PathEscape(runID), nil)
		if err != nil {
			return nil, err
		}
		return map[string]any{"run": out["run"], "taskId": out["taskId"]}, nil
	}
	path := "/api/v8/blueprints/runs?limit=10"
	if hostID := firstNonEmpty(arg(call.Arguments, "hostId"), call.HostID); hostID != "" {
		path += "&hostId=" + url.QueryEscape(hostID)
	}
	out, _, err := d.blueprintAPI(ctx, call, http.MethodGet, path, nil)
	if err != nil {
		return nil, err
	}
	return map[string]any{"runs": out["runs"]}, nil
}
