package aitools

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
)

// recoveryTools read and restore the recycle bin (log-audit design LA7).
// They go through the panel API as the calling user, so the same host
// checks, trial and audit apply.
func (d *Deps) recoveryTools(operator bool) []ai.LocalTool {
	if !d.definitions && d.PanelAPI == nil {
		return nil
	}
	tools := []ai.LocalTool{
		{Name: "recovery_list", ReadOnly: true,
			Description: "查看回收站：删除前留下的恢复点（文件、网站配置、数据库、容器、Compose 项目、卷、计划任务、防火墙规则、系统账号、服务单元、K8s 对象、面板对象）。给 hostId 看这台主机的；不给时看面板和集群的（仅管理员）。返回每个恢复点的 id、类型、对象、大小、到期时间和状态，以及占用。用户问“刚才删掉的能找回吗”时先调用。",
			Parameters:  object(map[string]any{"hostId": str("可选，主机 ID"), "kind": str("可选，类型：file、website、database、db_user、container、compose、volume、cron、firewall、system_user、service_unit、nginx、k8s、panel、app_data")}),
			Run:         d.recoveryList},
	}
	if operator {
		tools = append(tools, ai.LocalTool{Name: ai.RecoveryRestoreTool, ReadOnly: false, Risk: "L2", AlwaysAsk: true,
			Description: "从回收站恢复一个或多个恢复点。默认不覆盖：原位置被占用时恢复到旁边（<路径>.restored-<时间>，数据库恢复成新名字），mode=overwrite 才覆盖（覆盖前会先留一份）。恢复作为试运行观察 10 分钟，变差时自动撤回；恢复后核对文件数、大小和哈希或表和行数。需要用户确认。",
			Parameters: object(map[string]any{
				"pointId":  str("恢复点 ID（recovery_list 返回）"),
				"pointIds": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "多个恢复点 ID（撤销一次删除时可能有多个）"},
				"mode":     enum("恢复方式：auto（默认，不覆盖）、side（恢复到旁边）、overwrite（覆盖）", "auto", "side", "overwrite"),
				"name":     str("可选，数据库恢复成的新名字"),
			}),
			Summary: func(arguments map[string]any) string {
				return "从回收站恢复：" + strings.Join(recoveryPointIDs(arguments), ", ") + modeText(arg(arguments, "mode"))
			},
			Run: d.recoveryRestore})
	}
	return tools
}

func modeText(mode string) string {
	switch mode {
	case "overwrite":
		return "（覆盖现有内容）"
	case "side":
		return "（恢复到旁边）"
	}
	return ""
}

func recoveryPointIDs(arguments map[string]any) []string {
	ids := []string{}
	if id := strings.TrimSpace(arg(arguments, "pointId")); id != "" {
		ids = append(ids, id)
	}
	if list, ok := arguments["pointIds"].([]any); ok {
		for _, item := range list {
			if id, ok := item.(string); ok && strings.TrimSpace(id) != "" {
				ids = append(ids, strings.TrimSpace(id))
			}
		}
	}
	if list, ok := arguments["pointIds"].([]string); ok {
		for _, id := range list {
			if strings.TrimSpace(id) != "" {
				ids = append(ids, strings.TrimSpace(id))
			}
		}
	}
	return ids
}

func (d *Deps) recoveryList(ctx context.Context, call ai.LocalCall) (any, error) {
	query := url.Values{}
	if hostID := arg(call.Arguments, "hostId"); hostID != "" {
		query.Set("hostId", hostID)
	}
	if kind := arg(call.Arguments, "kind"); kind != "" {
		query.Set("kind", kind)
	}
	path := "/api/v8/recovery-points"
	if len(query) > 0 {
		path += "?" + query.Encode()
	}
	out, _, err := d.blueprintAPI(ctx, call, http.MethodGet, path, nil)
	if err != nil {
		return nil, err
	}
	return map[string]any{"points": out["points"], "usage": out["usage"]}, nil
}

func (d *Deps) recoveryRestore(ctx context.Context, call ai.LocalCall) (any, error) {
	ids := recoveryPointIDs(call.Arguments)
	if len(ids) == 0 {
		return nil, errors.New("pointId is required")
	}
	body := map[string]string{"mode": arg(call.Arguments, "mode"), "name": arg(call.Arguments, "name")}
	restored, failures := []any{}, []string{}
	verified := true
	for _, id := range ids {
		out, _, err := d.blueprintAPI(ctx, call, http.MethodPost, "/api/v8/recovery-points/"+url.PathEscape(id)+"/restore", body)
		if err != nil {
			failures = append(failures, id+": "+err.Error())
			verified = false
			continue
		}
		point := asMap(out["point"])
		restored = append(restored, point)
		if ok, _ := boolField(asMap(point["restore"]), "verified"); !ok {
			verified = false
		}
	}
	result := map[string]any{"restored": restored, "verified": verified}
	if len(failures) > 0 {
		result["error"] = strings.Join(failures, "; ")
		if len(restored) == 0 {
			return nil, errors.New(result["error"].(string))
		}
	}
	return result, nil
}
