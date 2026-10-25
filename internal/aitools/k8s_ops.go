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
				"rollback 回滚到历史版本（revision）、suspend/resume 暂停或恢复 CronJob、cordon/uncordon 节点停止或恢复调度（resource=nodes）。",
			Parameters: object(map[string]any{
				"clusterId": clusterIDHelp(), "resource": str("资源名（复数小写）：deployments、statefulsets、daemonsets、cronjobs、nodes"),
				"namespace": str("命名空间；nodes 不需要"), "name": str("对象名"),
				"action":    map[string]any{"type": "string", "enum": []string{"scale", "restart", "image", "rollback", "suspend", "resume", "cordon", "uncordon"}},
				"replicas":  integer("scale 的目标副本数（0–1000）"), "container": str("image 时要换镜像的容器名"), "image": str("image 时的新镜像，例如 nginx:1.27"),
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
	}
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
		return input, k8s.Plan{}, errors.New("不能通过 AI 执行：" + strings.Join(refusals, "；"))
	}
	return input, plan, nil
}

var k8sActionNames = map[string]string{"scale": "调整副本数", "restart": "滚动重启", "image": "更换镜像", "rollback": "回滚", "suspend": "暂停", "resume": "恢复", "cordon": "停止调度", "uncordon": "恢复调度"}

func (d *Deps) k8sPrepareAction(ctx context.Context, call ai.LocalCall) (string, map[string]any, error) {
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
