package aitools

// How each tool that changes something checks its own work and how one call
// is undone, or why it cannot be (plan A6). Toolset attaches these by name;
// TestEveryChangeToolDeclaresVerifyAndUndo fails when a new change tool has
// no entry.

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/aiauto"
	"github.com/dapenginfo/server-panel-v4/internal/alerts"
)

type changeContract struct {
	verify   func(ctx context.Context, call ai.LocalCall, result any) ai.Verification
	noVerify string
	undo     func(call ai.LocalCall, result any) ai.UndoPlan
	noUndo   string
	revert   func(ctx context.Context, call ai.LocalCall) (any, error)
}

func (d *Deps) changeContracts() map[string]changeContract {
	return map[string]changeContract{
		"config_edit":         {verify: resultVerified, undo: undoConfigEdit},
		"config_restore":      {verify: resultVerified, undo: undoConfigRestore},
		"file_manage":         {verify: fileManageVerified, undo: undoFileManage},
		"host_change":         {verify: d.verifyHostChange, undo: undoHostChange},
		"host_service_action": {verify: d.verifyServiceAction, undo: undoServiceAction},
		"host_exec": {verify: exitCodeVerified,
			noUndo: "任意命令无法自动撤销；需要时让 AI 写出反向操作，再逐条确认"},
		"host_job_start": {verify: fieldVerified("jobId", "后台任务已启动，结果用 host_job_status 查看"), undo: undoJobStart},
		"host_job_stop": {verify: jobStopVerified,
			noUndo: "停止的任务不能恢复运行；需要时重新启动"},
		"alert_rule_save":     {verify: d.verifyAlertRule, undo: undoAlertRule},
		"schedule_task":       {verify: d.verifyScheduledTask, undo: undoScheduledTask, revert: d.removeScheduledTask},
		"port_mapping_create": {verify: d.verifyPortMapping, undo: undoPortMapping, revert: d.removePortMapping},
		"k8s_apply_yaml": {verify: k8sResultsVerified,
			noUndo: "应用 YAML 前的对象没有单独保存；Deployment 等可以用 rollback 回到上一版本"},
		"k8s_workload_action": {verify: k8sResultsVerified, undo: undoK8sAction},
		"k8s_delete": {verify: fieldVerified("deleted", ""),
			noUndo: "删除的对象无法恢复（由控制器管理的 Pod 会自动重建）"},
		"k8s_node_manage": {verify: fieldVerified("taskId", "后台任务已开始，进度在集群设置 › 节点里查看"),
			noUndo: "节点加入、移出和升级是后台任务，不能一键撤销；需要时做反向操作"},
		"k8s_release": {verify: fieldVerified("id", "发布在后台按步骤观察，进度用 k8s_delivery view=release 查看"),
			noUndo: "观察中的发布用 k8s_release action=revert 切回旧版本；转正后用 k8s_workload_action rollback 回到上一版本"},
		"k8s_build_run": {verify: fieldVerified("buildId", "构建在后台进行，日志用 k8s_delivery view=build_log 查看"),
			noUndo: "构建只生成新镜像；它更新了负载镜像时用 k8s_workload_action rollback 回到上一版本"},
		"k8s_blueprint_apply": {verify: k8sResultsVerified,
			noUndo: "蓝图创建的对象没有一键撤销；需要时用 k8s_delete 逐个删除"},
		"market_install": {verify: startedVerified,
			noUndo: "安装不能一键撤销；需要时在主机的软件页卸载"},
		"blueprint_run": {verify: fieldVerified("runId", "蓝图在后台运行，进度在任务中心"),
			noUndo: "运行结束后可在任务里撤销本次创建的对象（站点、数据库、用户、备份策略、拨测）；已安装的软件不卸载"},
		ai.RecoveryRestoreTool: {verify: resultVerified,
			noUndo: "恢复在试运行里观察 10 分钟；不满意时在回收站或值班卡把试运行撤回"},
		"backup_drill_run": {verify: fieldVerified("drillId", "演练在后台进行，报告见备份中心和任务中心"),
			noUndo: "演练只在临时虚拟机里还原，结束后自动删除虚拟机；不改动原备份和任何现有主机"},
		"backup_run_policy": {verify: fieldVerified("artifactId", "备份在后台进行，结果见备份中心"),
			noUndo: "新建的备份不改动现有数据，无需撤销"},
		"security_scan": {verify: fieldVerified("jobId", "扫描在后台进行，结果用 security_report 读取"),
			noUndo: "扫描只读取主机，无需撤销"},
		"agent_upgrade": {verify: fieldVerified("taskId", "升级在后台进行，可用 agent_versions 查看"),
			noUndo: "升级失败会自动回滚；升级成功后不提供降级"},
		"panel_api_call": {verify: apiCallVerified,
			noUndo: "面板接口调用没有通用的撤销方式；需要时调用对应的反向接口"},
		"project_deploy": {verify: resultVerified, undo: undoProjectDeploy},
	}
}

// withChangeContracts attaches the declarations to the tools.
func (d *Deps) withChangeContracts(tools []ai.LocalTool) []ai.LocalTool {
	contracts := d.changeContracts()
	for name, contract := range d.moduleChangeContracts() {
		contracts[name] = contract
	}
	for name, contract := range workspaceChangeContracts() {
		contracts[name] = contract
	}
	for index := range tools {
		contract, ok := contracts[tools[index].Name]
		if !ok || tools[index].ReadOnly {
			continue
		}
		tools[index].Verify, tools[index].NoVerify = contract.verify, contract.noVerify
		tools[index].Undo, tools[index].NoUndo, tools[index].Revert = contract.undo, contract.noUndo, contract.revert
	}
	return tools
}

// jsonMap reads a result as plain JSON values all the way down.
func jsonMap(value any) map[string]any {
	data, err := json.Marshal(value)
	if err != nil {
		return map[string]any{}
	}
	out := map[string]any{}
	_ = json.Unmarshal(data, &out)
	return out
}

// asMap reads a tool result as a JSON object (structs included).
func asMap(value any) map[string]any {
	if object, ok := value.(map[string]any); ok {
		return object
	}
	data, err := json.Marshal(value)
	if err != nil {
		return map[string]any{}
	}
	out := map[string]any{}
	_ = json.Unmarshal(data, &out)
	return out
}

func field(value map[string]any, key string) string {
	switch item := value[key].(type) {
	case string:
		return strings.TrimSpace(item)
	case float64:
		return fmt.Sprint(int64(item))
	case int:
		return fmt.Sprint(item)
	case int64:
		return fmt.Sprint(item)
	}
	return ""
}

func boolField(value map[string]any, key string) (bool, bool) {
	item, ok := value[key].(bool)
	return item, ok
}

func cut(value string, limit int) string {
	return truncate(strings.TrimSpace(value), limit)
}

// resultVerified trusts the check the tool already made (config_edit
// validates and reloads, project_deploy requests the site).
func resultVerified(_ context.Context, _ ai.LocalCall, result any) ai.Verification {
	value := asMap(result)
	ok, found := boolField(value, "verified")
	if !found {
		return ai.Verification{OK: false, Detail: "结果里没有检查结论"}
	}
	detail := firstNonEmpty(field(value, "error"), field(value, "note"))
	if ok && detail == "" {
		detail = "已按工具自带的检查确认生效"
	}
	return ai.Verification{OK: ok, Detail: detail}
}

func exitCodeVerified(_ context.Context, _ ai.LocalCall, result any) ai.Verification {
	value := asMap(result)
	code := field(value, "exitCode")
	if timedOut, _ := boolField(value, "timedOut"); timedOut {
		return ai.Verification{OK: false, Detail: "命令超时"}
	}
	if code == "" || code == "0" {
		return ai.Verification{OK: true, Detail: "退出码 0"}
	}
	return ai.Verification{OK: false, Detail: "退出码 " + code}
}

// fieldVerified: a background job counts as checked once the panel accepted
// it; its own result is followed in the task center.
func fieldVerified(key, detail string) func(context.Context, ai.LocalCall, any) ai.Verification {
	return func(_ context.Context, _ ai.LocalCall, result any) ai.Verification {
		if field(asMap(result), key) == "" {
			return ai.Verification{OK: false, Detail: "结果里没有 " + key}
		}
		return ai.Verification{OK: true, Detail: detail}
	}
}

func startedVerified(_ context.Context, _ ai.LocalCall, result any) ai.Verification {
	value := asMap(result)
	if started, _ := boolField(value, "started"); started {
		return ai.Verification{OK: true, Detail: "安装在后台进行，结果见任务中心"}
	}
	return ai.Verification{OK: false, Detail: firstNonEmpty(field(value, "reason"), "安装没有开始")}
}

func jobStopVerified(_ context.Context, _ ai.LocalCall, result any) ai.Verification {
	status := field(asMap(result), "status")
	return ai.Verification{OK: status == "stopped" || status == "finished", Detail: "任务状态：" + status}
}

func apiCallVerified(_ context.Context, _ ai.LocalCall, result any) ai.Verification {
	value := asMap(result)
	ok, _ := boolField(value, "ok")
	status := fmt.Sprint(value["status"])
	if status == "202" && value["taskStatus"] == nil {
		return ai.Verification{OK: false, Detail: "后台受理，需查询任务终态"}
	}
	if !ok {
		return ai.Verification{OK: false, Detail: "接口未确认成功，HTTP " + status}
	}
	if check := arg(value, "readBack"); check != "" {
		return ai.Verification{OK: value["verified"] == true, Detail: "回读：" + check}
	}
	return ai.Verification{OK: true, Detail: "接口返回 " + status}
}

func k8sResultsVerified(_ context.Context, _ ai.LocalCall, result any) ai.Verification {
	// The results are typed structs inside the map; read them as JSON.
	value := jsonMap(result)
	if job, ok := value["job"]; ok && job != nil {
		return ai.Verification{OK: true, Detail: "已新建 Job"}
	}
	items, _ := value["results"].([]any)
	failed := []string{}
	for _, item := range items {
		entry := asMap(item)
		if message := field(entry, "error"); message != "" {
			failed = append(failed, field(entry, "kind")+" "+field(entry, "name")+": "+message)
		}
	}
	if len(failed) > 0 {
		return ai.Verification{OK: false, Detail: cut(strings.Join(failed, "；"), 500)}
	}
	return ai.Verification{OK: true, Detail: fmt.Sprintf("%d 个对象已按计划应用", len(items))}
}

func undoConfigEdit(call ai.LocalCall, result any) ai.UndoPlan {
	if result == nil {
		return ai.UndoPlan{}
	}
	value := asMap(result)
	if ok, _ := boolField(value, "verified"); !ok {
		return ai.UndoPlan{Reason: "修改没有生效，原文件已自动恢复，无需撤销"}
	}
	arguments := map[string]any{"hostId": field(value, "hostId"), "path": field(value, "path")}
	for _, key := range []string{"check", "reload"} {
		if item := arg(call.Arguments, key); item != "" {
			arguments[key] = item
		}
	}
	if backup := field(value, "backup"); backup != "" {
		arguments["backup"] = backup
		return ai.UndoPlan{Tool: "config_restore", Arguments: arguments, Summary: "用备份恢复 " + field(value, "path")}
	}
	if created, _ := boolField(value, "created"); created {
		arguments["remove"] = true
		return ai.UndoPlan{Tool: "config_restore", Arguments: arguments, Summary: "删除 AI 新建的 " + field(value, "path")}
	}
	return ai.UndoPlan{Reason: "修改前没有留下备份"}
}

func undoConfigRestore(call ai.LocalCall, result any) ai.UndoPlan {
	if result == nil {
		if truthyArg(call.Arguments, "remove") {
			return ai.UndoPlan{Reason: "删除的文件没有备份"}
		}
		return ai.UndoPlan{}
	}
	value := asMap(result)
	if removed, _ := boolField(value, "removed"); removed {
		return ai.UndoPlan{Reason: "删除的文件没有备份"}
	}
	plan := undoConfigEdit(call, result)
	if plan.Tool != "" {
		plan.Summary = "回到恢复之前的内容：" + field(value, "path")
	}
	return plan
}

func fileManageVerified(_ context.Context, _ ai.LocalCall, result any) ai.Verification {
	value := asMap(result)
	if ok, _ := boolField(value, "ok"); !ok {
		return ai.Verification{OK: false, Detail: firstNonEmpty(cut(field(value, "output"), 300), "命令没有成功")}
	}
	return ai.Verification{OK: true, Detail: firstNonEmpty(cut(field(value, "output"), 300), "命令成功")}
}

var movedTo = regexp.MustCompile(`moved to (\S.*)$`)

func undoFileManage(call ai.LocalCall, result any) ai.UndoPlan {
	if result == nil {
		switch arg(call.Arguments, "action") {
		case "move", "delete", "copy", "compress":
			return ai.UndoPlan{}
		}
		return undoFileManage(call, map[string]any{"ok": true})
	}
	value := asMap(result)
	if ok, _ := boolField(value, "ok"); !ok {
		return ai.UndoPlan{Reason: "操作没有成功，无需撤销"}
	}
	hostID, source, target := firstNonEmpty(field(value, "hostId"), call.HostID), field(value, "path"), arg(call.Arguments, "target")
	plan := func(action, from, to, summary string) ai.UndoPlan {
		arguments := map[string]any{"hostId": hostID, "action": action, "path": from, "reason": "撤销 AI 的文件操作"}
		if to != "" {
			arguments["target"] = to
		}
		return ai.UndoPlan{Tool: "file_manage", Arguments: arguments, Summary: summary}
	}
	switch arg(call.Arguments, "action") {
	case "move":
		if target != "" {
			return plan("move", target, source, "把 "+target+" 移回 "+source)
		}
	case "delete":
		lines := strings.Split(strings.TrimSpace(field(value, "output")), "\n")
		match := movedTo.FindStringSubmatch(strings.TrimSpace(lines[len(lines)-1]))
		if match != nil {
			trashed := strings.TrimSpace(match[1])
			base := path.Base(strings.ReplaceAll(source, `\`, "/"))
			if !strings.HasSuffix(strings.ReplaceAll(trashed, `\`, "/"), "/"+base) {
				trashed += `\` + base
			}
			return plan("move", trashed, source, "从回收目录把 "+source+" 移回原处")
		}
		return ai.UndoPlan{Reason: "没有找到回收目录里的位置"}
	case "copy", "compress":
		if target != "" {
			return plan("delete", target, "", "把新生成的 "+target+" 移到回收目录")
		}
	case "mkdir":
		return ai.UndoPlan{Reason: "新建的目录可能已经放了文件；需要时在文件页删除"}
	case "extract":
		return ai.UndoPlan{Reason: "解压出的文件可能覆盖或混入原有文件，不能一键撤销"}
	case "chmod", "chown":
		return ai.UndoPlan{Reason: "原来的权限和属主没有记录"}
	}
	return ai.UndoPlan{Reason: "这个文件操作不能一键撤销"}
}

func (d *Deps) verifyHostChange(ctx context.Context, call ai.LocalCall, result any) ai.Verification {
	value := asMap(result)
	if code := field(value, "exitCode"); code != "" && code != "0" {
		return ai.Verification{OK: false, Detail: "命令返回 " + code + "：" + cut(field(value, "output"), 300)}
	}
	request := hostOpRequest(call.Arguments)
	hostID := firstNonEmpty(field(value, "hostId"), call.HostID)
	query := func(area, action, name string) (string, bool) {
		if d.Operations == nil {
			return "", false
		}
		out, err := d.Operations.Run(ctx, d.user(call), hostID, protocol.OperationRequest{Area: area, Action: action, Name: name, Domain: request.Domain})
		if err != nil || out.ExitCode != 0 {
			return "", false
		}
		return out.Output, true
	}
	switch request.Area + "." + request.Action {
	case "firewall.open", "firewall.close":
		output, ok := query("firewall", "status", "")
		if !ok {
			return ai.Verification{OK: false, Detail: "读不到防火墙状态"}
		}
		listed := portListed(output, request.Name)
		if listed == (request.Action == "open") {
			return ai.Verification{OK: true, Detail: "防火墙状态已确认：" + request.Name}
		}
		return ai.Verification{OK: false, Detail: "防火墙状态里" + map[bool]string{true: "仍有 ", false: "没有 "}[listed] + request.Name}
	case "cron.create", "cron.update", "cron.enable", "cron.disable", "cron.delete":
		output, ok := query("cron", "list", "")
		if !ok {
			return ai.Verification{OK: false, Detail: "读不到计划任务列表"}
		}
		listed := strings.Contains(output, request.Name)
		if listed == (request.Action != "delete") {
			return ai.Verification{OK: true, Detail: "计划任务列表已确认：" + request.Name}
		}
		return ai.Verification{OK: false, Detail: "计划任务列表与预期不符：" + request.Name}
	case "website.create", "website.update", "website.enable", "website.disable":
		if _, ok := query("website", "status", ""); !ok {
			return ai.Verification{OK: false, Detail: "读不到网站 " + request.Domain + " 的状态"}
		}
		return ai.Verification{OK: true, Detail: "网站 " + request.Domain + " 状态已读取"}
	case "processes.terminate":
		output, ok := query("processes", "list", "")
		if !ok {
			return ai.Verification{OK: false, Detail: "读不到进程列表"}
		}
		if pidListed(output, request.PID) {
			return ai.Verification{OK: false, Detail: fmt.Sprintf("进程 %d 仍在运行", request.PID)}
		}
		return ai.Verification{OK: true, Detail: fmt.Sprintf("进程 %d 已结束", request.PID)}
	}
	return ai.Verification{OK: true, Detail: "命令成功返回"}
}

func pidListed(output string, pid int) bool {
	if pid <= 0 {
		return false
	}
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Fields(line)
		if slices.Contains(fields, fmt.Sprint(pid)) {
			return true
		}
	}
	return false
}

func undoHostChange(call ai.LocalCall, result any) ai.UndoPlan {
	request := hostOpRequest(call.Arguments)
	hostID := firstNonEmpty(field(asMap(result), "hostId"), call.HostID)
	inverse := func(action, summary string) ai.UndoPlan {
		arguments := map[string]any{"hostId": hostID, "area": request.Area, "action": action}
		for key, item := range map[string]string{"name": request.Name, "domain": request.Domain} {
			if item != "" {
				arguments[key] = item
			}
		}
		return ai.UndoPlan{Tool: "host_change", Arguments: arguments, Summary: summary}
	}
	switch request.Area + "." + request.Action {
	case "website.create":
		return inverse("delete", "删除新建的网站 "+request.Domain)
	case "website.enable":
		return inverse("disable", "停用网站 "+request.Domain)
	case "website.disable":
		return inverse("enable", "启用网站 "+request.Domain)
	case "firewall.open":
		return inverse("close", "关闭端口 "+request.Name)
	case "firewall.close":
		return inverse("open", "重新打开端口 "+request.Name)
	case "cron.create":
		return inverse("delete", "删除新建的计划任务 "+request.Name)
	case "cron.enable":
		return inverse("disable", "停用计划任务 "+request.Name)
	case "cron.disable":
		return inverse("enable", "启用计划任务 "+request.Name)
	case "website.update", "cron.update":
		return ai.UndoPlan{Reason: "修改前的设置没有记录"}
	case "website.delete", "cron.delete":
		// The delete keeps a recovery point; the change record undoes it
		// from the recycle bin (ai.RecoveryRestoreTool).
		return ai.UndoPlan{Reason: "删除时没有留下恢复点"}
	case "processes.terminate":
		return ai.UndoPlan{Reason: "结束的进程不能恢复；需要时重新启动对应服务"}
	case "cron.run":
		return ai.UndoPlan{Reason: "已经执行的任务不能撤销"}
	case "website.install":
		return ai.UndoPlan{Reason: "安装 nginx 不能一键撤销"}
	}
	return ai.UndoPlan{Reason: "这个操作不能一键撤销"}
}

func verifyDatabaseBackup(_ context.Context, call ai.LocalCall, result any) ai.Verification {
	reply := asMap(result)
	body := asMap(reply["result"])
	item := asMap(body["backup"])
	host, hostErr := hostArg(call)
	engine, engineErr := dbEngineArg(call.Arguments)
	database := arg(call.Arguments, "database")
	digest, err := hex.DecodeString(field(item, "SHA256"))
	if reply["ok"] != true || field(reply, "status") != "200" || body["success"] != true ||
		hostErr != nil || host != field(item, "HostID") || engineErr != nil || engine != field(item, "Engine") ||
		database == "" || database != field(item, "Database") || field(item, "ID") == "" || err != nil || len(digest) != 32 {
		return ai.Verification{Detail: "数据库备份回执缺失或与请求不符"}
	}
	return ai.Verification{OK: true, Detail: database + " · SHA256 " + field(item, "SHA256")}
}

func (d *Deps) verifyServiceAction(ctx context.Context, call ai.LocalCall, result any) ai.Verification {
	service, action := arg(call.Arguments, "service"), strings.ToLower(arg(call.Arguments, "action"))
	if d.Exec == nil || !serviceName.MatchString(service) {
		return ai.Verification{OK: false, Detail: "无法检查服务状态"}
	}
	query, want := "is-active", "active"
	switch action {
	case "stop":
		want = "inactive"
	case "enable":
		query, want = "is-enabled", "enabled"
	case "disable":
		query, want = "is-enabled", "disabled"
	}
	hostID := firstNonEmpty(field(asMap(result), "hostId"), call.HostID)
	out, err := d.Exec.Run(ctx, d.user(call), hostID, "sleep 1; systemctl "+query+" "+service+" 2>/dev/null", 30*time.Second)
	if err != nil {
		return ai.Verification{OK: false, Detail: "读不到服务状态"}
	}
	return serviceActionReceipt(service, want, out.Output, asMap(result))
}

func serviceActionReceipt(service, want, output string, result map[string]any) ai.Verification {
	state := strings.TrimSpace(output)
	if result != nil {
		result["statusAfter"] = truncate(state, 2000)
	}
	return ai.Verification{OK: state == want, Detail: service + "：" + firstNonEmpty(cut(state, 200), "无输出")}
}

func undoServiceAction(call ai.LocalCall, result any) ai.UndoPlan {
	service, action := arg(call.Arguments, "service"), strings.ToLower(arg(call.Arguments, "action"))
	inverse := map[string]string{"start": "stop", "stop": "start", "enable": "disable", "disable": "enable"}[action]
	if inverse == "" {
		return ai.UndoPlan{Reason: "重启和重载没有可撤销的状态"}
	}
	hostID := firstNonEmpty(field(asMap(result), "hostId"), call.HostID)
	return ai.UndoPlan{Tool: "host_service_action", Arguments: map[string]any{"hostId": hostID, "service": service, "action": inverse}, Summary: inverse + " " + service}
}

func undoJobStart(call ai.LocalCall, result any) ai.UndoPlan {
	if result == nil {
		return ai.UndoPlan{}
	}
	value := asMap(result)
	if field(value, "jobId") == "" {
		return ai.UndoPlan{Reason: "任务没有启动"}
	}
	return ai.UndoPlan{Tool: "host_job_stop", Arguments: map[string]any{"hostId": firstNonEmpty(field(value, "hostId"), call.HostID), "jobId": field(value, "jobId")}, Summary: "停止后台任务 " + field(value, "jobId") + "（已经做完的部分不会还原）"}
}

func (d *Deps) verifyAlertRule(ctx context.Context, call ai.LocalCall, result any) ai.Verification {
	value := asMap(result)
	id := firstNonEmpty(field(value, "ruleId"), arg(call.Arguments, "ruleId"))
	if d.Alerts == nil || id == "" {
		return ai.Verification{OK: false, Detail: "无法读取告警规则"}
	}
	rules, err := d.Alerts.ListRules(ctx, d.user(call), "")
	if err != nil {
		return ai.Verification{OK: false, Detail: "读不到告警规则"}
	}
	found := slices.ContainsFunc(rules, func(rule alerts.Rule) bool { return rule.ID == id })
	if found == (arg(call.Arguments, "action") != "delete") {
		return ai.Verification{OK: true, Detail: "告警规则已确认"}
	}
	return ai.Verification{OK: false, Detail: "告警规则列表与预期不符"}
}

func undoAlertRule(call ai.LocalCall, result any) ai.UndoPlan {
	switch arg(call.Arguments, "action") {
	case "create":
		if result == nil {
			return ai.UndoPlan{}
		}
		id := field(asMap(result), "ruleId")
		if id == "" {
			return ai.UndoPlan{Reason: "没有拿到新规则的 ID"}
		}
		return ai.UndoPlan{Tool: "alert_rule_save", Arguments: map[string]any{"action": "delete", "ruleId": id}, Summary: "删除新建的告警规则"}
	case "update":
		return ai.UndoPlan{Reason: "修改前的规则没有记录；可在告警规则页改回"}
	}
	return ai.UndoPlan{Reason: "删除的规则不能恢复"}
}

func (d *Deps) verifyScheduledTask(ctx context.Context, _ ai.LocalCall, result any) ai.Verification {
	id := field(asMap(result), "id")
	if d.Scheduled == nil || id == "" {
		return ai.Verification{OK: false, Detail: "无法读取定时任务"}
	}
	if slices.ContainsFunc(d.Scheduled.Tasks(ctx), func(task aiauto.Task) bool { return task.ID == id }) {
		return ai.Verification{OK: true, Detail: "定时任务已保存"}
	}
	return ai.Verification{OK: false, Detail: "定时任务列表里没有这个任务"}
}

func undoScheduledTask(_ ai.LocalCall, result any) ai.UndoPlan {
	if result == nil {
		return ai.UndoPlan{}
	}
	value := asMap(result)
	if field(value, "id") == "" {
		return ai.UndoPlan{Reason: "没有拿到任务 ID"}
	}
	return ai.UndoPlan{Arguments: map[string]any{"id": field(value, "id")}, Summary: "删除定时任务 " + field(value, "name")}
}

func (d *Deps) removeScheduledTask(ctx context.Context, call ai.LocalCall) (any, error) {
	id := arg(call.Arguments, "id")
	if d.Scheduled == nil || id == "" {
		return nil, fmt.Errorf("the scheduled task is unavailable")
	}
	tasks := d.Scheduled.Tasks(ctx)
	kept := slices.DeleteFunc(slices.Clone(tasks), func(task aiauto.Task) bool { return task.ID == id })
	if len(kept) == len(tasks) {
		return nil, fmt.Errorf("the scheduled task no longer exists")
	}
	if _, err := d.Scheduled.SaveTasks(ctx, kept, call.UserID); err != nil {
		return nil, err
	}
	return map[string]any{"deleted": true, "id": id}, nil
}

func (d *Deps) verifyPortMapping(_ context.Context, call ai.LocalCall, result any) ai.Verification {
	id := field(asMap(asMap(result)["mapping"]), "id")
	if d.PortMap == nil || id == "" {
		return ai.Verification{OK: false, Detail: "无法读取端口映射"}
	}
	for _, item := range d.PortMap.List(d.user(call)) {
		if item.ID == id {
			if item.Listening {
				return ai.Verification{OK: true, Detail: fmt.Sprintf("面板端口 %d 正在监听", item.ListenPort)}
			}
			return ai.Verification{OK: false, Detail: firstNonEmpty(item.ListenError, "映射已保存但没有在监听")}
		}
	}
	return ai.Verification{OK: false, Detail: "端口映射列表里没有这条映射"}
}

func undoPortMapping(_ ai.LocalCall, result any) ai.UndoPlan {
	if result == nil {
		return ai.UndoPlan{}
	}
	mapping := asMap(asMap(result)["mapping"])
	if field(mapping, "id") == "" {
		return ai.UndoPlan{Reason: "没有拿到映射 ID"}
	}
	return ai.UndoPlan{Arguments: map[string]any{"mappingId": field(mapping, "id"), "hostId": field(mapping, "hostId")}, Summary: "删除端口映射（面板端口 " + field(mapping, "listenPort") + "）"}
}

func (d *Deps) removePortMapping(_ context.Context, call ai.LocalCall) (any, error) {
	if d.PortMap == nil {
		return nil, fmt.Errorf("port mappings are unavailable")
	}
	id := arg(call.Arguments, "mappingId")
	if err := d.PortMap.Delete(d.user(call), id); err != nil {
		return nil, err
	}
	return map[string]any{"deleted": true, "mappingId": id}, nil
}

func undoK8sAction(call ai.LocalCall, _ any) ai.UndoPlan {
	action := arg(call.Arguments, "action")
	inverse := map[string]string{"suspend": "resume", "resume": "suspend", "cordon": "uncordon", "uncordon": "cordon"}[action]
	if inverse == "" {
		reasons := map[string]string{"scale": "原来的副本数没有记录；需要时再调整一次", "image": "可以用 rollback 回到上一版本", "rollback": "可以再次 rollback 到需要的版本", "restart": "滚动重启没有可撤销的状态", "trigger": "已经新建的 Job 不能撤销"}
		return ai.UndoPlan{Reason: firstNonEmpty(reasons[action], "这个操作不能一键撤销")}
	}
	arguments := map[string]any{}
	for _, key := range []string{"clusterId", "resource", "namespace", "name"} {
		if item := arg(call.Arguments, key); item != "" {
			arguments[key] = item
		}
	}
	arguments["action"] = inverse
	return ai.UndoPlan{Tool: "k8s_workload_action", Arguments: arguments, Summary: k8sActionNames[inverse] + "：" + arg(call.Arguments, "resource") + " " + arg(call.Arguments, "name")}
}

func undoProjectDeploy(call ai.LocalCall, result any) ai.UndoPlan {
	if result == nil {
		return ai.UndoPlan{}
	}
	value := asMap(result)
	domain := field(value, "domain")
	if domain == "" {
		return ai.UndoPlan{Reason: "没有拿到网站域名"}
	}
	return ai.UndoPlan{Tool: "host_change", Arguments: map[string]any{"hostId": firstNonEmpty(field(value, "hostId"), call.HostID), "area": "website", "action": "delete", "domain": domain}, Summary: "删除部署的网站 " + domain}
}

// portListed: a firewall status lists a port as 65001/tcp (firewalld, ufw),
// 65001:tcp or dpt:65001 (iptables); name is either form.
func portListed(output, name string) bool {
	port, proto, found := strings.Cut(strings.Replace(strings.TrimSpace(name), "/", ":", 1), ":")
	if port == "" {
		return false
	}
	if !found || proto == "" {
		proto = "tcp"
	}
	pattern := `(^|[^0-9])` + regexp.QuoteMeta(port) + `\s*[/:]\s*` + regexp.QuoteMeta(proto) + `\b`
	if regexp.MustCompile(`(?im)` + pattern).MatchString(output) {
		return true
	}
	return regexp.MustCompile(`(?im)\b` + regexp.QuoteMeta(proto) + `\b.*\bdpts?:` + regexp.QuoteMeta(port) + `([^0-9]|$)`).MatchString(output)
}
