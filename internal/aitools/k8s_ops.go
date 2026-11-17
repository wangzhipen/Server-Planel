package aitools

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/k8s"
)

// Quick K8s operations for the assistant: the same Act and Delete the panel's
// buttons call, as the user, with the plan's diff on the confirmation card.
// Scaling to zero and deleting anything but a pod are destructive (L3).

var k8sWorkloadActions = map[string]bool{"scale": true, "restart": true, "image": true, "rollback": true, "suspend": true, "resume": true, "cordon": true, "uncordon": true}

func (d *Deps) k8sOpTools() []ai.LocalTool {
	return []ai.LocalTool{
		{
			Name: "k8s_workload_action", ReadOnly: false, Risk: "L2", RiskFor: k8sActionRisk,
			Description: "对集群里的一个对象做常用操作，和面板按钮走同一套预演与检查，确认卡片展示改动：" +
				"scale 调整副本数（Deployment/StatefulSet）、restart 滚动重启（Deployment/StatefulSet/DaemonSet）、image 更换容器镜像、" +
				"rollback 回滚到历史版本（revision）、suspend/resume 暂停或恢复 CronJob、trigger 让 CronJob 立即执行一次（按任务模板新建一个 Job，执行计划不变）、cordon/uncordon 节点停止或恢复调度（resource=nodes）。",
			Parameters: object(map[string]any{
				"clusterId": clusterIDHelp(), "resource": str("资源名（复数小写）：deployments、statefulsets、daemonsets、cronjobs、nodes"),
				"namespace": str("命名空间；nodes 不需要"), "name": str("对象名"),
				"action":   map[string]any{"type": "string", "enum": []string{"scale", "restart", "image", "rollback", "suspend", "resume", "trigger", "cordon", "uncordon"}},
				"replicas": integer("scale 的目标副本数（0–1000）"), "container": str("image 时要换镜像的容器名"), "image": str("image 时的新镜像，例如 nginx:1.27"),
				"revision": integer("rollback 的目标版本号（k8s_list 或面板历史里可见）"), "reason": str("操作原因，展示给用户"),
			}, "clusterId", "resource", "name", "action"),
			Prepare: d.k8sPrepareAction,
			Run:     d.k8sRunAction,
		},
		{
			Name: "k8s_delete", ReadOnly: false, Risk: "L3", RiskFor: k8sDeleteRisk,
			Description: "删除集群里的一个对象。删除由控制器管理的 Pod 会让它自动重建（常用于重启卡住的 Pod）；删除其他对象不可恢复。" +
				"会删除持久卷数据的删除（PVC、含 PVC 的命名空间）不能用它，请让用户在面板里确认数据丢失后操作。",
			Parameters: object(map[string]any{
				"clusterId": clusterIDHelp(), "resource": str("资源名（复数小写），例如 pods、deployments、services"),
				"namespace": str("命名空间；集群级对象不需要"), "name": str("对象名"), "reason": str("删除原因，展示给用户"),
			}, "clusterId", "resource", "name"),
			Prepare: d.k8sPrepareDelete,
			Run:     d.k8sRunDelete,
		},
		{
			Name: "k8s_node_manage", ReadOnly: false, Risk: "L2", RiskFor: k8sNodeRisk,
			Description: "调整集群节点：join 把另一台面板管理的 Linux 主机作为工作节点加入（安装与主节点同版本的 K3s Agent），" +
				"remove 先腾空再移出一个工作节点（可同时卸载该主机上的 K3s Agent）。drain 只腾空节点（停止调度并把 Pod 驱逐到其他节点，用于维护前），节点留在集群里。两者都是后台任务，返回任务 ID，进度在集群设置 › 节点里查看。" +
				"replace=true 会先卸载目标主机上已有的单节点 K3s（其中的负载和数据会丢失）。" +
				"upgrade 升级集群的 K3s 版本（version 为目标版本，一次只能升一个小版本；先备份集群数据，控制节点失败会自动回滚；agents 指定要一起升级的工作节点及其主机，不传则只升级控制节点）。不带 version 调用会返回可选版本。只支持面板主机上通过 Agent 接入的 K3s 集群。",
			Parameters: object(map[string]any{
				"clusterId": clusterIDHelp(),
				"action":    map[string]any{"type": "string", "enum": []string{"join", "remove", "drain", "upgrade"}},
				"version":   str("upgrade：目标版本，例如 v1.37.1+k3s1"),
				"agents":    map[string]any{"type": "array", "description": "upgrade：要一起升级的工作节点", "items": object(map[string]any{"node": str("节点名"), "hostId": str("该节点所在的面板主机 ID")}, "node", "hostId")},
				"hostId":    str("join：要加入的主机 ID（list_hosts）；remove：可选，同时卸载这台主机上的 K3s Agent"),
				"node":      str("remove：节点名（k8s_list resource=nodes）"),
				"address":   str("join：可选，新节点连接主节点用的地址，默认第一个可用地址"),
				"replace":   map[string]any{"type": "boolean", "description": "join：先卸载目标主机上已有的单节点 K3s"},
				"reason":    str("原因，展示给用户"),
			}, "clusterId", "action"),
			Prepare: d.k8sPrepareNode,
			Run:     d.k8sRunNode,
		},
	}
}

func k8sNodeRisk(arguments map[string]any) string {
	if replace, _ := arguments["replace"].(bool); arg(arguments, "action") == "remove" || arg(arguments, "action") == "drain" || arg(arguments, "action") == "upgrade" || replace {
		return "L3"
	}
	return "L2"
}

func (d *Deps) k8sPrepareNode(ctx context.Context, call ai.LocalCall) (string, map[string]any, error) {
	clusterID := arg(call.Arguments, "clusterId")
	if err := k8sAllows(ctx, clusterID, "", false); err != nil {
		return "", nil, err
	}
	// Draining works on any cluster; joining and removing need K3s on a host.
	if arg(call.Arguments, "action") == "drain" {
		if arg(call.Arguments, "node") == "" {
			return "", nil, errors.New("drain needs node")
		}
		return "腾空节点 " + arg(call.Arguments, "node") + "：停止调度，并把上面的 Pod 驱逐到其他节点（守护进程集和静态 Pod 保留）", nil, nil
	}
	if arg(call.Arguments, "action") == "upgrade" {
		return d.k8sPrepareUpgrade(ctx, call, clusterID)
	}
	info, err := d.K8s.NodeJoinInfo(ctx, d.k8sUser(ctx, call), clusterID)
	if err != nil {
		return "", nil, err
	}
	var summary strings.Builder
	switch arg(call.Arguments, "action") {
	case "join":
		if arg(call.Arguments, "hostId") == "" {
			return "", nil, errors.New("join needs hostId")
		}
		summary.WriteString(fmt.Sprintf("把主机 %s 作为工作节点加入集群（K3s %s，当前 %d 个节点）", arg(call.Arguments, "hostId"), info.Version, len(info.Nodes)))
		if replace, _ := call.Arguments["replace"].(bool); replace {
			summary.WriteString("\n会先卸载该主机上已有的单节点 K3s，其中的负载和数据会丢失")
		}
	case "remove":
		node := arg(call.Arguments, "node")
		found := false
		for _, item := range info.Nodes {
			if item.Name == node {
				if item.ControlPlane {
					return "", nil, errors.New("主节点不能移出")
				}
				found = true
			}
		}
		if !found {
			return "", nil, fmt.Errorf("集群里没有节点 %q", node)
		}
		summary.WriteString("腾空并移出节点 " + node + "（其上的 Pod 迁到其他节点）")
		if arg(call.Arguments, "hostId") != "" {
			summary.WriteString("，并卸载主机 " + arg(call.Arguments, "hostId") + " 上的 K3s Agent")
		}
	default:
		return "", nil, errors.New("action must be join or remove")
	}
	if reason := arg(call.Arguments, "reason"); reason != "" {
		summary.WriteString("\n原因：" + reason)
	}
	return summary.String(), nil, nil
}

func (d *Deps) k8sRunNode(ctx context.Context, call ai.LocalCall) (any, error) {
	clusterID := arg(call.Arguments, "clusterId")
	if err := k8sAllows(ctx, clusterID, "", false); err != nil {
		return nil, err
	}
	user := d.k8sUser(ctx, call)
	if arg(call.Arguments, "action") == "drain" {
		return d.K8s.Drain(ctx, user, clusterID, arg(call.Arguments, "node"))
	}
	if arg(call.Arguments, "action") == "upgrade" {
		return d.K8s.StartUpgrade(ctx, user, clusterID, k8s.UpgradeParams{Version: arg(call.Arguments, "version"), Agents: upgradeAgents(call.Arguments)})
	}
	var task k8s.Task
	var err error
	if arg(call.Arguments, "action") == "join" {
		address := arg(call.Arguments, "address")
		if address == "" {
			info, infoErr := d.K8s.NodeJoinInfo(ctx, user, clusterID)
			if infoErr != nil {
				return nil, infoErr
			}
			if len(info.Addresses) > 0 {
				address = info.Addresses[0]
			}
		}
		replace, _ := call.Arguments["replace"].(bool)
		task, err = d.K8s.StartNodeJoin(ctx, user, clusterID, k8s.JoinParams{HostID: arg(call.Arguments, "hostId"), Address: address, Replace: replace})
	} else {
		task, err = d.K8s.StartNodeRemove(ctx, user, clusterID, k8s.RemoveParams{Node: arg(call.Arguments, "node"), HostID: arg(call.Arguments, "hostId")})
	}
	if err != nil {
		return nil, err
	}
	return map[string]any{"taskId": task.ID, "state": task.State, "note": "后台任务已开始，进度在集群设置 › 节点里查看"}, nil
}

func k8sActionRisk(arguments map[string]any) string {
	if arg(arguments, "action") == "scale" && intArg(arguments, "replicas", -1, -1, 1000) == 0 {
		return "L3"
	}
	return "L2"
}

func k8sDeleteRisk(arguments map[string]any) string {
	if strings.ToLower(arg(arguments, "resource")) == "pods" {
		return "L2"
	}
	return "L3"
}

func k8sActionInput(arguments map[string]any) (k8s.ActionInput, error) {
	input := k8s.ActionInput{
		Target: k8s.Target{Resource: strings.ToLower(arg(arguments, "resource")), Namespace: arg(arguments, "namespace"), Name: arg(arguments, "name")},
		Action: arg(arguments, "action"), Replicas: intArg(arguments, "replicas", -1, -1, 1000),
		Container: arg(arguments, "container"), Image: strings.TrimSpace(arg(arguments, "image")), Revision: int64(intArg(arguments, "revision", 0, 0, 1<<30)),
	}
	if !k8sWorkloadActions[input.Action] {
		return input, fmt.Errorf("unknown action %q", input.Action)
	}
	if input.Action == "scale" && input.Replicas < 0 {
		return input, errors.New("scale needs replicas (0–1000)")
	}
	return input, nil
}

// k8sActionPlan previews the action and refuses what the panel would make
// an administrator confirm on its own screen.
func (d *Deps) k8sActionPlan(ctx context.Context, call ai.LocalCall) (k8s.ActionInput, k8s.Plan, error) {
	input, err := k8sActionInput(call.Arguments)
	if err != nil {
		return input, k8s.Plan{}, err
	}
	if err := k8sAllows(ctx, arg(call.Arguments, "clusterId"), input.Namespace, input.Resource != "nodes"); err != nil {
		return input, k8s.Plan{}, err
	}
	preview := input
	preview.Preview = true
	result, err := d.K8s.Act(ctx, d.k8sUser(ctx, call), arg(call.Arguments, "clusterId"), preview)
	if err != nil {
		return input, k8s.Plan{}, err
	}
	if result.Plan == nil {
		return input, k8s.Plan{}, errors.New("no plan returned")
	}
	plan := *result.Plan
	if err := k8sPlanRefusal(plan); err != nil {
		return input, k8s.Plan{}, err
	}
	return input, plan, nil
}

// k8sPlanRefusal says why the assistant may not apply a plan: denials,
// confirmations only an administrator gives in the panel, fields other
// tools manage, failed checks.
func k8sPlanRefusal(plan k8s.Plan) error {
	var refusals []string
	for _, denial := range plan.Decision.Denials {
		refusals = append(refusals, denial.Kind+" "+denial.Name+": "+denial.Zh)
	}
	for _, confirmation := range plan.Decision.Confirmations {
		refusals = append(refusals, confirmation.Kind+" "+confirmation.Name+" 需要管理员在面板里确认："+confirmation.Zh)
	}
	for _, object := range plan.Objects {
		if len(object.Conflicts) > 0 {
			refusals = append(refusals, fmt.Sprintf("%s %s 的字段由其他工具管理（%s），请在面板里决定是否接管", object.Kind, object.Name, strings.Join(object.Conflicts, ", ")))
		}
	}
	if plan.Blocked {
		for _, check := range plan.Checks {
			refusals = append(refusals, check.Kind+" "+check.Name+": "+check.Zh)
		}
	}
	if plan.Blocked || len(refusals) > 0 {
		return errors.New("不能通过 AI 执行：" + strings.Join(refusals, "；"))
	}
	return nil
}

var k8sActionNames = map[string]string{"scale": "调整副本数", "restart": "滚动重启", "image": "更换镜像", "rollback": "回滚", "suspend": "暂停", "resume": "恢复", "cordon": "停止调度", "uncordon": "恢复调度"}

func (d *Deps) k8sPrepareAction(ctx context.Context, call ai.LocalCall) (string, map[string]any, error) {
	if arg(call.Arguments, "action") == "trigger" {
		if strings.ToLower(arg(call.Arguments, "resource")) != "cronjobs" {
			return "", nil, errors.New("trigger only works on cronjobs")
		}
		if err := k8sAllows(ctx, arg(call.Arguments, "clusterId"), arg(call.Arguments, "namespace"), true); err != nil {
			return "", nil, err
		}
		summary := "立即执行一次：cronjobs " + arg(call.Arguments, "namespace") + "/" + arg(call.Arguments, "name") + "（按任务模板新建一个 Job，执行计划不变）"
		if reason := arg(call.Arguments, "reason"); reason != "" {
			summary += "\n原因：" + reason
		}
		return summary, nil, nil
	}
	input, plan, err := d.k8sActionPlan(ctx, call)
	if err != nil {
		return "", nil, err
	}
	target := input.Resource + " " + input.Name
	if input.Namespace != "" && input.Resource != "nodes" {
		target = input.Resource + " " + input.Namespace + "/" + input.Name
	}
	var summary strings.Builder
	summary.WriteString(k8sActionNames[input.Action] + "：" + target)
	switch input.Action {
	case "scale":
		summary.WriteString(fmt.Sprintf(" → %d 个副本", input.Replicas))
	case "image":
		summary.WriteString(" → " + input.Container + " 使用 " + input.Image)
	case "rollback":
		summary.WriteString(fmt.Sprintf(" → 版本 %d", input.Revision))
	}
	if reason := arg(call.Arguments, "reason"); reason != "" {
		summary.WriteString("\n原因：" + reason)
	}
	changed := false
	for _, object := range plan.Objects {
		if object.Action != "unchanged" {
			changed = true
		}
		if object.Diff != "" {
			diff := object.Diff
			if len(diff) > 4000 {
				diff = diff[:4000] + "\n…"
			}
			summary.WriteString("\n\n" + diff)
		}
	}
	if !changed && input.Action != "restart" {
		return "", nil, errors.New("对象已经是这个状态，不需要修改")
	}
	arguments := map[string]any{}
	for key, value := range call.Arguments {
		arguments[key] = value
	}
	arguments["digest"] = plan.Digest
	return summary.String(), arguments, nil
}

func (d *Deps) k8sRunAction(ctx context.Context, call ai.LocalCall) (any, error) {
	if arg(call.Arguments, "action") == "trigger" {
		if err := k8sAllows(ctx, arg(call.Arguments, "clusterId"), arg(call.Arguments, "namespace"), true); err != nil {
			return nil, err
		}
		job, err := d.K8s.Trigger(ctx, d.k8sUser(ctx, call), arg(call.Arguments, "clusterId"), arg(call.Arguments, "namespace"), arg(call.Arguments, "name"))
		if err != nil {
			return nil, err
		}
		return map[string]any{"action": "trigger", "job": job}, nil
	}
	input, plan, err := d.k8sActionPlan(ctx, call)
	if err != nil {
		return nil, err
	}
	// A restart stamps the current time, so its digest changes on every
	// plan; other actions must still match what the card showed.
	if digest := arg(call.Arguments, "digest"); digest != "" && digest != plan.Digest && input.Action != "restart" {
		return nil, errors.New("the change is different from the one that was confirmed; prepare it again")
	}
	input.Digest = plan.Digest
	result, err := d.K8s.Act(ctx, d.k8sUser(ctx, call), arg(call.Arguments, "clusterId"), input)
	if err != nil {
		return nil, err
	}
	return map[string]any{"action": input.Action, "results": result.Results}, nil
}

func k8sDeleteTarget(arguments map[string]any) k8s.Target {
	return k8s.Target{Resource: strings.ToLower(arg(arguments, "resource")), Namespace: arg(arguments, "namespace"), Name: arg(arguments, "name")}
}

func (d *Deps) k8sPrepareDelete(ctx context.Context, call ai.LocalCall) (string, map[string]any, error) {
	target := k8sDeleteTarget(call.Arguments)
	clusterID := arg(call.Arguments, "clusterId")
	detail, err := d.K8s.Get(ctx, d.k8sUser(ctx, call), clusterID, target.Resource, target.Namespace, target.Name)
	if err != nil {
		return "", nil, err
	}
	if err := k8sAllows(ctx, clusterID, target.Namespace, detail.Resource.Namespaced); err != nil {
		return "", nil, err
	}
	name := target.Name
	if detail.Resource.Namespaced {
		name = target.Namespace + "/" + target.Name
	}
	var summary strings.Builder
	summary.WriteString("删除 " + detail.Resource.Kind + " " + name)
	owners, _ := dig(detail.Object, "metadata", "ownerReferences").([]any)
	if target.Resource == "pods" && len(owners) > 0 {
		owner, _ := owners[0].(map[string]any)
		summary.WriteString(fmt.Sprintf("\n由 %v %v 管理，删除后会自动重建", owner["kind"], owner["name"]))
	} else if target.Resource == "pods" {
		summary.WriteString("\n这个 Pod 没有控制器管理，删除后不会重建")
	} else {
		summary.WriteString("\n删除后不可恢复")
	}
	if reason := arg(call.Arguments, "reason"); reason != "" {
		summary.WriteString("\n原因：" + reason)
	}
	return summary.String(), nil, nil
}

func (d *Deps) k8sRunDelete(ctx context.Context, call ai.LocalCall) (any, error) {
	target := k8sDeleteTarget(call.Arguments)
	clusterID := arg(call.Arguments, "clusterId")
	if err := k8sAllows(ctx, clusterID, target.Namespace, target.Namespace != ""); err != nil {
		return nil, err
	}
	// The card was the typed confirmation; data loss is never confirmed here.
	if err := d.K8s.Delete(ctx, d.k8sUser(ctx, call), clusterID, target, k8s.DeleteConfirm{Name: target.Name}); err != nil {
		return nil, err
	}
	return map[string]any{"deleted": target.Resource + " " + strings.Trim(target.Namespace+"/"+target.Name, "/")}, nil
}

func dig(object map[string]any, path ...string) any {
	var node any = object
	for _, key := range path {
		next, ok := node.(map[string]any)
		if !ok {
			return nil
		}
		node = next[key]
	}
	return node
}

func upgradeAgents(arguments map[string]any) []k8s.UpgradeAgent {
	list, _ := arguments["agents"].([]any)
	out := []k8s.UpgradeAgent{}
	for _, entry := range list {
		item, _ := entry.(map[string]any)
		node, _ := item["node"].(string)
		hostID, _ := item["hostId"].(string)
		out = append(out, k8s.UpgradeAgent{Node: node, HostID: hostID})
	}
	return out
}

// k8sPrepareUpgrade shows the versions and refuses a jump the task would
// refuse anyway, so the card only offers a real upgrade.
func (d *Deps) k8sPrepareUpgrade(ctx context.Context, call ai.LocalCall, clusterID string) (string, map[string]any, error) {
	info, err := d.K8s.UpgradeInfo(ctx, d.k8sUser(ctx, call), clusterID)
	if err != nil {
		return "", nil, err
	}
	choices := []string{}
	for _, channel := range info.Channels {
		if channel.Allowed {
			choices = append(choices, channel.Name+"="+channel.Version)
		}
	}
	version := arg(call.Arguments, "version")
	if version == "" {
		return "", nil, fmt.Errorf("需要 version。当前 %s，可升级到：%s", info.Current, strings.Join(choices, "，"))
	}
	allowed := false
	for _, channel := range info.Channels {
		allowed = allowed || channel.Allowed && channel.Version == version
	}
	if !allowed {
		return "", nil, fmt.Errorf("不能升级到 %s（当前 %s，可选：%s）", version, info.Current, strings.Join(choices, "，"))
	}
	agents := upgradeAgents(call.Arguments)
	var summary strings.Builder
	summary.WriteString(fmt.Sprintf("把 K3s 从 %s 升级到 %s（数据存储 %s，先备份；控制节点重启期间集群接口中断约 1 分钟，失败自动回滚）", info.Current, version, info.Datastore))
	workers := 0
	for _, node := range info.Nodes {
		if !node.ControlPlane {
			workers++
		}
	}
	summary.WriteString(fmt.Sprintf("\n一起升级 %d 个工作节点", len(agents)))
	if workers > len(agents) {
		summary.WriteString(fmt.Sprintf("，另有 %d 个工作节点保持旧版本", workers-len(agents)))
	}
	if reason := arg(call.Arguments, "reason"); reason != "" {
		summary.WriteString("\n原因：" + reason)
	}
	return summary.String(), nil, nil
}
