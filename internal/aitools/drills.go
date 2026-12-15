package aitools

import (
	"context"
	"errors"
	"net/http"
	"net/url"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
)

// Restore drills (design V): the assistant can say whether a backup was
// really restored and came back, and start a drill. Administrators only,
// like the routes. backup_drill_run always shows its card: it makes and
// removes a virtual machine.

func (d *Deps) drillTools(admin bool) []ai.LocalTool {
	if !admin || (!d.definitions && d.PanelAPI == nil) {
		return nil
	}
	return []ai.LocalTool{
		{Name: "backup_drill_status", ReadOnly: true, Description: "查看备份的还原验证（演练）：每个策略最近一次真实还原到虚拟机是否通过、几天前、实测恢复用时，以及有没有可用的沙箱。给 policyId 时列出该策略最近的演练和每个验证项；给 drillId 时看一次演练的完整报告。用户问“我的备份可靠吗/能恢复吗”时先调用，引用最近的演练结果回答。",
			Parameters: object(map[string]any{"policyId": str("可选，备份策略 ID"), "drillId": str("可选，演练 ID")}), Run: d.drillStatus},
		{Name: "backup_drill_run", ReadOnly: false, Risk: "L2", AlwaysAsk: true,
			Description: "对一个备份策略做一次还原验证。mode=vm（默认）：在服务器 KVM 或客户端实验室里建一台临时虚拟机，切断外网后还原最新备份并检查表、行数、文件哈希和站点首页，结束后删除虚拟机；一次只跑一个，最长 60 分钟，进度在任务中心。mode=archive：只检查归档文件，不写入任何主机。需要用户确认；不能运行时会返回跳过原因。",
			Parameters:  object(map[string]any{"policyId": str("备份策略 ID（backup_status 返回）"), "mode": enum("演练方式", "vm", "archive")}, "policyId"),
			Summary: func(arguments map[string]any) string {
				if arg(arguments, "mode") == "archive" {
					return "归档演练（不写入主机）：" + arg(arguments, "policyId")
				}
				return "还原到临时虚拟机验证（建好后删除）：" + arg(arguments, "policyId")
			},
			Prepare: d.prepareDrill, Run: d.drillRun},
	}
}

func (d *Deps) drillStatus(ctx context.Context, call ai.LocalCall) (any, error) {
	if id := arg(call.Arguments, "drillId"); id != "" {
		out, _, err := d.blueprintAPI(ctx, call, http.MethodGet, "/api/v8/backups/drills/"+url.PathEscape(id), nil)
		if err != nil {
			return nil, err
		}
		return map[string]any{"drill": out["drill"]}, nil
	}
	if id := arg(call.Arguments, "policyId"); id != "" {
		out, _, err := d.blueprintAPI(ctx, call, http.MethodGet, "/api/v8/backups/policies/"+url.PathEscape(id)+"/drills", nil)
		if err != nil {
			return nil, err
		}
		drills, _ := out["drills"].([]any)
		if len(drills) > 5 {
			drills = drills[:5]
		}
		return map[string]any{"drills": drills}, nil
	}
	protection, _, err := d.blueprintAPI(ctx, call, http.MethodGet, "/api/v8/backups/protection", nil)
	if err != nil {
		return nil, err
	}
	rows := []map[string]any{}
	items, _ := protection["protection"].([]any)
	for _, item := range items {
		entry, _ := item.(map[string]any)
		if entry == nil {
			continue
		}
		row := map[string]any{"policyId": entry["policyId"], "name": entry["name"], "state": entry["state"]}
		if real, ok := entry["lastRealRestore"].(map[string]any); ok {
			row["lastRealRestore"] = map[string]any{"at": real["at"], "recoveryMs": real["recoveryMs"], "sandbox": real["sandbox"], "id": real["id"]}
		}
		if drill, ok := entry["lastDrill"].(map[string]any); ok {
			row["lastArchiveDrill"] = map[string]any{"ok": drill["ok"], "at": drill["at"]}
		}
		rows = append(rows, row)
	}
	result := map[string]any{"policies": rows}
	if sandboxes, _, err := d.blueprintAPI(ctx, call, http.MethodGet, "/api/v8/backups/drill-sandboxes", nil); err == nil {
		result["sandboxes"], result["running"] = sandboxes["sandboxes"], sandboxes["running"]
	}
	return result, nil
}

func (d *Deps) drillRun(ctx context.Context, call ai.LocalCall) (any, error) {
	policyID := arg(call.Arguments, "policyId")
	if policyID == "" {
		return nil, errors.New("policyId is required; call backup_status first")
	}
	mode := arg(call.Arguments, "mode")
	if mode != "archive" {
		mode = "vm"
	}
	out, status, err := d.blueprintAPI(ctx, call, http.MethodPost, "/api/v8/backups/policies/"+url.PathEscape(policyID)+"/drills", map[string]any{"mode": mode})
	if err != nil {
		return nil, err
	}
	if status == http.StatusConflict {
		message, _ := out["message"].(string)
		return nil, errors.New(message)
	}
	drill, _ := out["drill"].(map[string]any)
	result := map[string]any{"drillId": drill["id"], "mode": mode, "status": drill["status"], "ok": drill["ok"]}
	if skip, _ := drill["skip"].(string); skip != "" {
		result["skipped"], result["detail"] = skip, drill["skipDetail"]
		result["next"] = "这次没有运行：把跳过原因告诉用户"
		return result, nil
	}
	if mode == "archive" {
		result["steps"] = drill["steps"]
		return result, nil
	}
	result["next"] = "演练在后台进行，最长 60 分钟，进度在任务中心；之后用 backup_drill_status 查看报告"
	return result, nil
}

// prepareDrill names the policy on the card instead of its ID.
func (d *Deps) prepareDrill(ctx context.Context, call ai.LocalCall) (string, map[string]any, error) {
	if d.Backups == nil {
		return "", nil, nil
	}
	policy, err := d.findPolicy(ctx, call)
	if err != nil {
		return "", nil, err
	}
	name := "「" + firstNonEmpty(policy.Name, policy.ID) + "」"
	if arg(call.Arguments, "mode") == "archive" {
		return "归档演练（不写入主机）：备份策略" + name + "最近一次成功的备份", nil, nil
	}
	return "还原到临时虚拟机验证（建好后删除）：备份策略" + name + "最近一次成功的备份", nil, nil
}
