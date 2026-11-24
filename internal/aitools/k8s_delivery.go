package aitools

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/blueprint"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/k8s"
	"github.com/dapenginfo/server-panel-v4/internal/market"
)

// K8s delivery tools (design KC4): whether a cluster is ready to ship to,
// code-to-image builds, watched releases and cluster blueprints. They call
// the same service methods as the delivery page, as the user; changes show
// the plan on the confirmation card and are refused when the plan needs an
// administrator's confirmation in the panel.

var k8sBlueprintCatalog = blueprint.K8sBuiltin()

func (d *Deps) k8sDeliveryTools(admin bool) []ai.LocalTool {
	if d.K8s == nil {
		return nil
	}
	tools := []ai.LocalTool{
		{Name: "k8s_delivery", ReadOnly: true,
			Description: "查看集群的交付状态：readiness 集群能不能上线应用（入口、证书、存储、负载均衡、监控、日志、镜像仓库，各项的状态和修复办法）；" +
				"releases 最近的发布（金丝雀 / 蓝绿，当前流量比例、判定结果、原因）；release 一次发布的详情（releaseId）；" +
				"release_options 一个 Deployment 能用哪种发布策略（namespace、name）；blueprints 可用的集群蓝图和参数；" +
				"builds 构建源和最近的镜像构建（管理员）；build_log 一次构建的日志末尾（buildId，管理员）。",
			Parameters: object(map[string]any{
				"clusterId": clusterIDHelp(),
				"view":      map[string]any{"type": "string", "enum": []string{"readiness", "releases", "release", "release_options", "blueprints", "builds", "build_log"}},
				"releaseId": str("release：发布 ID"), "namespace": str("release_options：命名空间"), "name": str("release_options：Deployment 名"),
				"buildId": str("build_log：构建 ID"),
			}, "clusterId", "view"),
			Run: d.k8sDeliveryView},
		{Name: "k8s_release", ReadOnly: false, Risk: "L2",
			Description: "按发布策略给 Deployment 换新镜像，面板分步观察新版本（就绪、重启、5xx、拨测），变差自动切回旧版本：" +
				"start 开始发布（strategy=canary 金丝雀按 weights 分步加流量，需要 ingress-nginx 或 Traefik 入口；blue-green 蓝绿先起全量新版本再一次切换）；" +
				"promote 跳过剩下的步骤直接转正；revert 切回旧版本。开始前可以先用 k8s_delivery view=release_options 看能用哪种策略。",
			Parameters: object(map[string]any{
				"clusterId": clusterIDHelp(),
				"action":    map[string]any{"type": "string", "enum": []string{"start", "promote", "revert"}},
				"namespace": str("start：命名空间"), "name": str("start：Deployment 名"), "container": str("start：要换镜像的容器名"), "image": str("start：新镜像"),
				"strategy":    map[string]any{"type": "string", "enum": []string{k8s.StrategyCanary, k8s.StrategyBlueGreen}},
				"weights":     map[string]any{"type": "array", "items": map[string]any{"type": "integer"}, "description": "start canary：每一步新版本的流量百分比，默认 [10,50,100]"},
				"stepMinutes": integer("start：每一步观察几分钟（2–120，默认 10）"),
				"releaseId":   str("promote / revert：发布 ID"), "reason": str("原因，展示给用户"),
			}, "clusterId", "action"),
			Prepare: d.k8sPrepareRelease,
			Run:     d.k8sRunRelease},
	}
	if admin {
		tools = append(tools,
			ai.LocalTool{Name: "k8s_build_run", ReadOnly: false, Risk: "L2",
				Description: "按构建源立即构建一次镜像（在集群里用 rootless BuildKit，推到配置的镜像仓库；构建源设置了目标负载时，成功后更新它的镜像）。返回构建 ID，用 k8s_delivery view=build_log 看日志。",
				Parameters:  object(map[string]any{"clusterId": clusterIDHelp(), "sourceId": str("构建源 ID（k8s_delivery view=builds）"), "reason": str("原因，展示给用户")}, "clusterId", "sourceId"),
				Prepare:     d.k8sPrepareBuild,
				Run:         d.k8sRunBuild},
			ai.LocalTool{Name: "k8s_blueprint_apply", ReadOnly: false, Risk: "L2",
				Description: "按集群蓝图（k8s_delivery view=blueprints）创建一组对象：先预演，确认卡片展示每个对象的改动，确认后应用，只应用这份蓝图生成的对象。values 是蓝图参数。",
				Parameters: object(map[string]any{"clusterId": clusterIDHelp(), "blueprintId": str("蓝图 ID"),
					"values": map[string]any{"type": "object", "description": "蓝图参数，名称见 blueprints 的 params"}, "reason": str("原因，展示给用户")}, "clusterId", "blueprintId"),
				Prepare: d.k8sPrepareBlueprint,
				Run:     d.k8sRunBlueprint},
		)
	}
	tools = append(tools, d.k8sOpsABTools(admin)...)
	return tools
}

func (d *Deps) k8sDeliveryView(ctx context.Context, call ai.LocalCall) (any, error) {
	clusterID := arg(call.Arguments, "clusterId")
	if err := k8sAllows(ctx, clusterID, "", false); err != nil {
		return nil, err
	}
	user := d.k8sUser(ctx, call)
	switch arg(call.Arguments, "view") {
	case "readiness":
		return d.K8s.Readiness(ctx, user, clusterID)
	case "releases":
		list, err := d.K8s.Releases(ctx, user, clusterID)
		if err != nil {
			return nil, err
		}
		out := []map[string]any{}
		for _, item := range list {
			if k8sAllows(ctx, clusterID, item.Namespace, true) == nil {
				out = append(out, releaseSummary(item))
			}
		}
		return map[string]any{"releases": out}, nil
	case "release":
		release, err := d.K8s.GetRelease(ctx, user, clusterID, arg(call.Arguments, "releaseId"))
		if err != nil {
			return nil, err
		}
		if err := k8sAllows(ctx, clusterID, release.Namespace, true); err != nil {
			return nil, err
		}
		return releaseSummary(release), nil
	case "release_options":
		if err := k8sAllows(ctx, clusterID, arg(call.Arguments, "namespace"), true); err != nil {
			return nil, err
		}
		options, err := d.K8s.ReleaseOptions(ctx, user, clusterID, arg(call.Arguments, "namespace"), arg(call.Arguments, "name"))
		if err != nil && !errors.Is(err, k8s.ErrInvalid) {
			return nil, err
		}
		return options, nil
	case "blueprints":
		return map[string]any{"blueprints": k8sBlueprintCatalog.List()}, nil
	case "builds":
		view, err := d.K8s.Builds(ctx, user, clusterID)
		if err != nil {
			return nil, err
		}
		return map[string]any{"sources": view.Sources, "builds": view.Builds, "builder": view.Builder, "registry": view.Registry}, nil
	case "build_log":
		lines := []string{}
		err := d.K8s.BuildLog(ctx, user, clusterID, arg(call.Arguments, "buildId"), func(line string) bool {
			lines = append(lines, line)
			if len(lines) > 200 {
				lines = lines[1:]
			}
			return true
		})
		if err != nil {
			return nil, err
		}
		return map[string]any{"note": k8sExternal, "lines": lines}, nil
	}
	return nil, errors.New("unknown view")
}

// releaseSummary keeps what explains a release and drops the samples.
func releaseSummary(item k8s.Release) map[string]any {
	return map[string]any{"id": item.ID, "workload": item.Namespace + "/" + item.Workload, "container": item.Container, "image": item.Image, "oldImage": item.OldImage,
		"strategy": item.Strategy, "state": item.State, "step": item.Step, "weights": item.Weights, "weight": item.Weight, "stepMinutes": item.StepMinutes,
		"verdict": item.Verdict, "reason": item.Reason, "startedAt": item.StartedAt, "finishedAt": item.FinishedAt}
}

func intList(value any) []int {
	list, _ := value.([]any)
	out := []int{}
	for _, entry := range list {
		switch typed := entry.(type) {
		case float64:
			out = append(out, int(typed))
		case int:
			out = append(out, typed)
		}
	}
	return out
}

func (d *Deps) releaseInput(call ai.LocalCall) k8s.ReleaseInput {
	return k8s.ReleaseInput{Namespace: arg(call.Arguments, "namespace"), Name: arg(call.Arguments, "name"), Container: arg(call.Arguments, "container"),
		Image: arg(call.Arguments, "image"), Strategy: arg(call.Arguments, "strategy"), Weights: intList(call.Arguments["weights"]),
		StepMinutes: intArg(call.Arguments, "stepMinutes", 0, 0, 120)}
}

// planSummary lists a plan's object changes with their diffs.
func planSummary(summary *strings.Builder, plan k8s.Plan) {
	for _, object := range plan.Objects {
		summary.WriteString(fmt.Sprintf("\n%s %s %s", object.Action, object.Kind, strings.Trim(object.Namespace+"/"+object.Name, "/")))
		if object.Diff != "" {
			diff := object.Diff
			if len(diff) > 3000 {
				diff = diff[:3000] + "\n…"
			}
			summary.WriteString("\n" + diff)
		}
	}
}

func (d *Deps) k8sPrepareRelease(ctx context.Context, call ai.LocalCall) (string, map[string]any, error) {
	clusterID, user := arg(call.Arguments, "clusterId"), d.k8sUser(ctx, call)
	var summary strings.Builder
	switch arg(call.Arguments, "action") {
	case "start":
		input := d.releaseInput(call)
		if err := k8sAllows(ctx, clusterID, input.Namespace, true); err != nil {
			return "", nil, err
		}
		input.Preview = true
		preview, err := d.K8s.StartRelease(ctx, user, clusterID, input)
		if err != nil {
			return "", nil, err
		}
		if preview.Plan == nil {
			return "", nil, errors.New("no plan returned")
		}
		if err := k8sPlanRefusal(*preview.Plan); err != nil {
			return "", nil, err
		}
		strategy := "金丝雀"
		if input.Strategy == k8s.StrategyBlueGreen {
			strategy = "蓝绿"
		}
		summary.WriteString(fmt.Sprintf("%s发布 %s/%s：容器 %s 换成 %s", strategy, input.Namespace, input.Name, input.Container, input.Image))
		if input.Strategy == k8s.StrategyCanary {
			weights := input.Weights
			if len(weights) == 0 {
				weights = []int{10, 50, 100}
			}
			parts := []string{}
			for _, weight := range weights {
				parts = append(parts, strconv.Itoa(weight)+"%")
			}
			summary.WriteString("，流量分步 " + strings.Join(parts, " → "))
		}
		summary.WriteString("。每一步观察新版本，变差自动切回旧版本。")
		planSummary(&summary, *preview.Plan)
		arguments := copyArguments(call.Arguments)
		arguments["releaseId"], arguments["digest"] = preview.ID, preview.Plan.Digest
		return withReason(&summary, call), arguments, nil
	case "promote", "revert":
		release, err := d.K8s.GetRelease(ctx, user, clusterID, arg(call.Arguments, "releaseId"))
		if err != nil {
			return "", nil, err
		}
		if err := k8sAllows(ctx, clusterID, release.Namespace, true); err != nil {
			return "", nil, err
		}
		if arg(call.Arguments, "action") == "promote" {
			summary.WriteString(fmt.Sprintf("发布转正：%s/%s 直接全部换成 %s（当前新版本 %d%% 流量，跳过剩下的观察）", release.Namespace, release.Workload, release.Image, release.Weight))
		} else {
			summary.WriteString(fmt.Sprintf("切回旧版本：%s/%s 的流量全部回到 %s，新版本停止", release.Namespace, release.Workload, release.OldImage))
		}
		return withReason(&summary, call), nil, nil
	}
	return "", nil, errors.New("unknown action")
}

func (d *Deps) k8sRunRelease(ctx context.Context, call ai.LocalCall) (any, error) {
	clusterID, user := arg(call.Arguments, "clusterId"), d.k8sUser(ctx, call)
	switch arg(call.Arguments, "action") {
	case "start":
		input := d.releaseInput(call)
		if err := k8sAllows(ctx, clusterID, input.Namespace, true); err != nil {
			return nil, err
		}
		input.ID, input.Digest = arg(call.Arguments, "releaseId"), arg(call.Arguments, "digest")
		if input.ID == "" || input.Digest == "" {
			return nil, errors.New("prepare the release first")
		}
		started, err := d.K8s.StartRelease(ctx, user, clusterID, input)
		if err != nil {
			return nil, err
		}
		if started.Release == nil {
			return nil, errors.New("the release did not start")
		}
		return releaseSummary(*started.Release), nil
	case "promote", "revert":
		release, err := d.K8s.GetRelease(ctx, user, clusterID, arg(call.Arguments, "releaseId"))
		if err != nil {
			return nil, err
		}
		if err := k8sAllows(ctx, clusterID, release.Namespace, true); err != nil {
			return nil, err
		}
		if arg(call.Arguments, "action") == "promote" {
			release, err = d.K8s.PromoteRelease(ctx, user, clusterID, release.ID)
		} else {
			release, err = d.K8s.RevertRelease(ctx, user, clusterID, release.ID)
		}
		if err != nil {
			return nil, err
		}
		return releaseSummary(release), nil
	}
	return nil, errors.New("unknown action")
}

func (d *Deps) k8sPrepareBuild(ctx context.Context, call ai.LocalCall) (string, map[string]any, error) {
	clusterID := arg(call.Arguments, "clusterId")
	if err := k8sAllows(ctx, clusterID, "", false); err != nil {
		return "", nil, err
	}
	view, err := d.K8s.Builds(ctx, d.k8sUser(ctx, call), clusterID)
	if err != nil {
		return "", nil, err
	}
	for _, source := range view.Sources {
		if source.ID == arg(call.Arguments, "sourceId") {
			var summary strings.Builder
			summary.WriteString(fmt.Sprintf("构建镜像：%s（%s）→ %s", source.Repo, source.Ref, source.Image))
			if source.Target != nil {
				summary.WriteString(fmt.Sprintf("，成功后更新 %s %s/%s 的容器 %s", source.Target.Kind, source.Target.Namespace, source.Target.Name, source.Target.Container))
			}
			return withReason(&summary, call), nil, nil
		}
	}
	return "", nil, errors.New("no such build source")
}

func (d *Deps) k8sRunBuild(ctx context.Context, call ai.LocalCall) (any, error) {
	clusterID := arg(call.Arguments, "clusterId")
	if err := k8sAllows(ctx, clusterID, "", false); err != nil {
		return nil, err
	}
	build, err := d.K8s.StartBuild(ctx, d.k8sUser(ctx, call), clusterID, arg(call.Arguments, "sourceId"), "manual")
	if err != nil {
		return nil, err
	}
	return map[string]any{"buildId": build.ID, "state": build.State, "repo": build.Repo, "ref": build.Ref}, nil
}

// k8sBlueprintEnv is what a cluster blueprint is planned against (the same
// as the delivery page's).
func (d *Deps) k8sBlueprintEnv(ctx context.Context, user hosts.User, clusterID string) blueprint.K8sEnv {
	return blueprint.K8sEnv{
		ClusterID: clusterID,
		Issuer:    d.K8s.ReadyIssuer(ctx, user, clusterID),
		Convert: func(app, namespace string, mirror bool) ([]map[string]any, []blueprint.Text, []blueprint.Text) {
			compose, ok := market.ComposeAppByID(app)
			if !ok {
				return nil, nil, []blueprint.Text{blueprint.T("市场里没有这个应用："+app, "No such market app: "+app)}
			}
			result := k8s.ConvertApp(compose, namespace, mirror, nil)
			notes, problems := []blueprint.Text{}, []blueprint.Text{}
			for _, note := range result.Notes {
				notes = append(notes, blueprint.T(note.Zh, note.En))
			}
			for _, problem := range result.Problems {
				problems = append(problems, blueprint.T(problem.Zh, problem.En))
			}
			return result.Objects(), notes, problems
		},
	}
}

func blueprintArgs(raw any) blueprint.Values {
	out := blueprint.Values{}
	values, _ := raw.(map[string]any)
	for key, value := range values {
		switch typed := value.(type) {
		case string:
			out[key] = typed
		case float64:
			out[key] = strconv.FormatFloat(typed, 'f', -1, 64)
		case bool:
			out[key] = strconv.FormatBool(typed)
		}
	}
	return out
}

// k8sBlueprintPlan lays the blueprint out and plans its objects as the user.
func (d *Deps) k8sBlueprintPlan(ctx context.Context, call ai.LocalCall) (blueprint.K8sBlueprint, blueprint.K8sPlan, k8s.Plan, error) {
	clusterID, user := arg(call.Arguments, "clusterId"), d.k8sUser(ctx, call)
	if err := k8sAllows(ctx, clusterID, "", false); err != nil {
		return blueprint.K8sBlueprint{}, blueprint.K8sPlan{}, k8s.Plan{}, err
	}
	item, err := k8sBlueprintCatalog.Get(arg(call.Arguments, "blueprintId"))
	if err != nil {
		return item, blueprint.K8sPlan{}, k8s.Plan{}, err
	}
	if _, err := d.K8s.Cluster(ctx, user, clusterID); err != nil {
		return item, blueprint.K8sPlan{}, k8s.Plan{}, err
	}
	layout, err := item.Plan(blueprintArgs(call.Arguments["values"]), d.k8sBlueprintEnv(ctx, user, clusterID))
	if err != nil {
		return item, layout, k8s.Plan{}, err
	}
	for _, object := range layout.Objects {
		metadata, _ := object["metadata"].(map[string]any)
		namespace, _ := metadata["namespace"].(string)
		if namespace != "" {
			if err := k8sAllows(ctx, clusterID, namespace, true); err != nil {
				return item, layout, k8s.Plan{}, err
			}
		}
	}
	plan, err := d.K8s.Plan(ctx, user, clusterID, layout.Objects)
	if err != nil {
		return item, layout, plan, err
	}
	return item, layout, plan, k8sPlanRefusal(plan)
}

func (d *Deps) k8sPrepareBlueprint(ctx context.Context, call ai.LocalCall) (string, map[string]any, error) {
	item, layout, plan, err := d.k8sBlueprintPlan(ctx, call)
	if err != nil {
		return "", nil, err
	}
	var summary strings.Builder
	summary.WriteString(fmt.Sprintf("按蓝图「%s」创建 %d 个对象", item.Name.Zh, len(layout.Objects)))
	for _, note := range layout.Notes {
		summary.WriteString("\n· " + note.Zh)
	}
	planSummary(&summary, plan)
	arguments := copyArguments(call.Arguments)
	arguments["digest"] = plan.Digest
	return withReason(&summary, call), arguments, nil
}

func (d *Deps) k8sRunBlueprint(ctx context.Context, call ai.LocalCall) (any, error) {
	item, layout, plan, err := d.k8sBlueprintPlan(ctx, call)
	if err != nil {
		return nil, err
	}
	if digest := arg(call.Arguments, "digest"); digest == "" || digest != plan.Digest {
		return nil, errors.New("the change is different from the one that was confirmed; prepare it again")
	}
	results, err := d.K8s.Apply(ctx, d.k8sUser(ctx, call), arg(call.Arguments, "clusterId"), k8s.ApplyInput{Objects: layout.Objects, Digest: plan.Digest, Action: "k8s.blueprint." + item.ID})
	if err != nil {
		return nil, err
	}
	return map[string]any{"blueprint": item.ID, "results": results, "sheet": layout.Sheet}, nil
}

func copyArguments(arguments map[string]any) map[string]any {
	out := map[string]any{}
	for key, value := range arguments {
		out[key] = value
	}
	return out
}

func withReason(summary *strings.Builder, call ai.LocalCall) string {
	if reason := arg(call.Arguments, "reason"); reason != "" {
		summary.WriteString("\n原因：" + reason)
	}
	return summary.String()
}
