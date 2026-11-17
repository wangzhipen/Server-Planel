package k8s

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// Fixes the trust ladder may run by itself (design KC2). Each answers one
// kind of K8s alert and works through the cluster's API (the node image
// prune through the Agent on the cluster's own node). A fix that cannot
// tell it is safe refuses and leaves the alert to a person.
const (
	FixPodRestart = "pod_restart" // POD_CRASHLOOP: delete the pod, its controller makes a new one
	FixRollback   = "rollback"    // REPLICAS_UNAVAILABLE / IMAGE_PULL right after a change: previous revision
	FixFailedPods = "failed_pods" // POD_FAILED: delete Failed and evicted pods
	FixImagePrune = "image_prune" // NODE_DISK: remove images no container uses
)

// fixCodes are the alerts each fix answers.
var fixCodes = map[string][]string{
	FixPodRestart: {"POD_CRASHLOOP"},
	FixRollback:   {"REPLICAS_UNAVAILABLE", "IMAGE_PULL"},
	FixFailedPods: {"POD_FAILED"},
	FixImagePrune: {"NODE_DISK"},
}

// Timings of the fixes (tests shorten them).
var (
	fixPoll   = 5 * time.Second
	fixWait   = 5 * time.Minute // for a new pod or a rollout
	fixSettle = 2 * time.Minute // a restarted pod must stay up this long
)

// freshChange: a rollback only undoes a revision this recent; an older one
// broke for another reason and is a person's call.
const freshChange = 2 * time.Hour

// Fix runs one fix for the firing alert with that alert-center key. say
// records what it does, step by step.
func (s *Service) Fix(ctx context.Context, user hosts.User, action, alertKey string, say func(string)) error {
	if say == nil {
		say = func(string) {}
	}
	cluster, alert, err := s.firingAlert(ctx, alertKey)
	if err != nil {
		return err
	}
	if !containsString(fixCodes[action], alert.Code) {
		return fmt.Errorf("%w: this fix does not answer %s", ErrInvalid, alert.Code)
	}
	client, err := s.client(ctx, cluster)
	if err != nil {
		return err
	}
	say(fmt.Sprintf("集群 %s：%s（%s）", cluster.Name, alert.Zh, alert.Subject))
	switch action {
	case FixPodRestart:
		err = s.fixPodRestart(ctx, client, alert, say)
	case FixRollback:
		err = s.fixRollback(ctx, user, cluster, client, alert, say)
	case FixFailedPods:
		err = s.fixFailedPods(ctx, client, alert, say)
	case FixImagePrune:
		err = s.fixImagePrune(ctx, user, cluster, alert, say)
	default:
		err = fmt.Errorf("%w: unknown fix %q", ErrInvalid, action)
	}
	outcome, message := "success", action+" "+alert.Subject
	if err != nil {
		outcome, message = "failure", message+": "+err.Error()
	}
	s.audit(ctx, user, "k8s.fix."+action, cluster, outcome, message)
	return err
}

// firingAlert finds a firing rule alert by its alert-center key.
func (s *Service) firingAlert(ctx context.Context, key string) (Cluster, Alert, error) {
	clusters, err := s.Store.List(ctx)
	if err != nil {
		return Cluster{}, Alert{}, err
	}
	for _, cluster := range clusters {
		items, err := s.Store.alerts(ctx, cluster.ID, false)
		if err != nil {
			return Cluster{}, Alert{}, err
		}
		for _, item := range items {
			if item.State == "firing" && alertID(cluster.ID, item.Code, item.Subject) == key {
				return cluster, item, nil
			}
		}
	}
	return Cluster{}, Alert{}, fmt.Errorf("%w: the alert is no longer firing", ErrConflict)
}

// podSubject reads "namespace/pod container".
func podSubject(subject string) (string, string) {
	namespace, rest, _ := strings.Cut(subject, "/")
	fields := strings.Fields(rest)
	if len(fields) == 0 {
		return namespace, ""
	}
	return namespace, fields[0]
}

// controllerOf is the pod's managing owner (kind, name, uid).
func controllerOf(object map[string]any) (string, string, string) {
	for _, entry := range anyList(dig(object, "metadata", "ownerReferences")) {
		owner := mapOf(entry)
		if controller, _ := owner["controller"].(bool); controller {
			return str(owner, "kind"), str(owner, "name"), str(owner, "uid")
		}
	}
	return "", "", ""
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// fixPodRestart deletes a crash-looping pod its controller will remake,
// then checks the new pod comes up and stays up: a pod that restarts again
// was not the problem, and the fix says so (the alert stays a person's).
func (s *Service) fixPodRestart(ctx context.Context, client *Client, alert Alert, say func(string)) error {
	namespace, name := podSubject(alert.Subject)
	if !segment.MatchString(namespace) || !segment.MatchString(name) {
		return fmt.Errorf("%w: unexpected alert subject %q", ErrInvalid, alert.Subject)
	}
	path := "/api/v1/namespaces/" + namespace + "/pods/" + name
	var pod map[string]any
	if err := client.Do(ctx, Request{Path: path}, &pod); err != nil {
		return translate(err)
	}
	kind, owner, ownerUID := controllerOf(pod)
	if kind != "ReplicaSet" && kind != "StatefulSet" && kind != "DaemonSet" {
		return errors.New("这个 Pod 没有控制器管理，删掉后不会重建，留给你处理 / The pod has no controller that would remake it")
	}
	oldUID := str(pod, "metadata", "uid")
	if err := client.Do(ctx, Request{Method: "DELETE", Path: path}, nil); err != nil && !isNotFound(err) {
		return translate(err)
	}
	say(fmt.Sprintf("已删除 Pod %s/%s，等待 %s %s 重建", namespace, name, kind, owner))
	deadline := s.now().Add(fixWait)
	var upSince time.Time
	for {
		if err := sleepCtx(ctx, fixPoll); err != nil {
			return err
		}
		ready, restarts := false, 0
		var list struct {
			Items []map[string]any `json:"items"`
		}
		if err := client.Do(ctx, Request{Path: "/api/v1/namespaces/" + namespace + "/pods"}, &list); err != nil {
			return translate(err)
		}
		found := false
		for _, item := range list.Items {
			_, _, uid := controllerOf(item)
			if uid != ownerUID || str(item, "metadata", "uid") == oldUID || str(item, "metadata", "deletionTimestamp") != "" {
				continue
			}
			if kind == "StatefulSet" && str(item, "metadata", "name") != name {
				continue
			}
			if kind == "DaemonSet" && str(item, "spec", "nodeName") != str(pod, "spec", "nodeName") {
				continue
			}
			found = true
			ready = podReady(item)
			for _, entry := range anyList(dig(item, "status", "containerStatuses")) {
				restarts += intOf(mapOf(entry)["restartCount"], 0)
			}
		}
		switch {
		case found && restarts > 0:
			return fmt.Errorf("新 Pod 也在重启（%d 次），问题不在这个 Pod，留给你处理 / The new pod restarts too", restarts)
		case found && ready && upSince.IsZero():
			upSince = s.now()
			say("新 Pod 已就绪，观察是否还会重启")
		case found && ready && s.now().Sub(upSince) >= fixSettle:
			say("新 Pod 运行稳定")
			return nil
		case !ready:
			upSince = time.Time{}
		}
		if s.now().After(deadline) {
			return errors.New("新 Pod 在 5 分钟内没有稳定运行 / The new pod did not settle within 5 minutes")
		}
	}
}

func podReady(pod map[string]any) bool {
	for _, entry := range anyList(dig(pod, "status", "conditions")) {
		condition := mapOf(entry)
		if str(condition, "type") == "Ready" {
			return str(condition, "status") == "True"
		}
	}
	return false
}

// alertDeployment is the Deployment an alert is about.
func alertDeployment(ctx context.Context, client *Client, alert Alert) (string, string, error) {
	if alert.Code == "REPLICAS_UNAVAILABLE" {
		namespace, name, _ := strings.Cut(alert.Subject, "/")
		return namespace, name, nil
	}
	namespace, podName := podSubject(alert.Subject)
	if !segment.MatchString(namespace) || !segment.MatchString(podName) {
		return "", "", fmt.Errorf("%w: unexpected alert subject %q", ErrInvalid, alert.Subject)
	}
	var pod map[string]any
	if err := client.Do(ctx, Request{Path: "/api/v1/namespaces/" + namespace + "/pods/" + podName}, &pod); err != nil {
		return "", "", translate(err)
	}
	kind, owner, _ := controllerOf(pod)
	if kind != "ReplicaSet" || !segment.MatchString(owner) {
		return "", "", errors.New("这个 Pod 不属于 Deployment，留给你处理 / The pod does not belong to a Deployment")
	}
	var set map[string]any
	if err := client.Do(ctx, Request{Path: "/apis/apps/v1/namespaces/" + namespace + "/replicasets/" + owner}, &set); err != nil {
		return "", "", translate(err)
	}
	kind, owner, _ = controllerOf(set)
	if kind != "Deployment" {
		return "", "", errors.New("这个 Pod 不属于 Deployment，留给你处理 / The pod does not belong to a Deployment")
	}
	return namespace, owner, nil
}

// fixRollback goes back to the previous revision, but only when the
// current one is a change of the last two hours: an older revision that
// stops working broke for another reason.
func (s *Service) fixRollback(ctx context.Context, user hosts.User, cluster Cluster, client *Client, alert Alert, say func(string)) error {
	namespace, name, err := alertDeployment(ctx, client, alert)
	if err != nil {
		return err
	}
	if !segment.MatchString(namespace) || !segment.MatchString(name) {
		return fmt.Errorf("%w: unexpected alert subject %q", ErrInvalid, alert.Subject)
	}
	var deployment map[string]any
	if err := client.Do(ctx, Request{Path: "/apis/apps/v1/namespaces/" + namespace + "/deployments/" + name}, &deployment); err != nil {
		if isNotFound(err) {
			return errors.New("只有 Deployment 能自动回滚，留给你处理 / Only Deployments are rolled back automatically")
		}
		return translate(err)
	}
	if active, err := s.Store.activeRelease(ctx, cluster.ID, namespace, name); err != nil {
		return err
	} else if active != nil {
		return errors.New("这个负载正在按发布策略观察，由发布自己决定切回 / A release is watching this workload")
	}
	history, err := s.History(ctx, user, cluster.ID, Target{Resource: "deployments", Namespace: namespace, Name: name})
	if err != nil {
		return err
	}
	var current, previous *Revision
	for index := range history { // newest first
		item := &history[index]
		if item.Current {
			current = item
		} else if current != nil && previous == nil {
			previous = item
		}
	}
	if current == nil || previous == nil {
		return errors.New("没有可以回到的上一个版本，留给你处理 / There is no previous revision")
	}
	if age := s.now().Sub(current.Created); age > freshChange {
		return fmt.Errorf("当前版本发布于 %s 前，不是刚做的改动，回滚留给你决定 / The current revision is not a recent change", age.Round(time.Minute))
	}
	input := ActionInput{Target: Target{Resource: "deployments", Namespace: namespace, Name: name}, Action: "rollback", Revision: previous.Revision}
	if err := s.actConfirmed(ctx, user, cluster.ID, input); err != nil {
		return err
	}
	say(fmt.Sprintf("已把 %s/%s 回滚到第 %d 版（%s）", namespace, name, previous.Revision, strings.Join(previous.Images, ", ")))
	deadline := s.now().Add(fixWait)
	for {
		if err := sleepCtx(ctx, fixPoll); err != nil {
			return err
		}
		status := readDeployment(ctx, client, nil, namespace, name)
		if status.Done {
			say("回滚已完成，副本全部可用")
			return nil
		}
		if s.now().After(deadline) {
			return errors.New("回滚后 5 分钟内副本没有全部可用 / The rollback did not finish within 5 minutes")
		}
	}
}

// actConfirmed previews a quick edit and applies it with the confirmations
// the plan asks for; a blocked plan is refused.
func (s *Service) actConfirmed(ctx context.Context, user hosts.User, clusterID string, input ActionInput) error {
	input.Preview = true
	preview, err := s.Act(ctx, user, clusterID, input)
	if err != nil {
		return err
	}
	if preview.Plan == nil || preview.Plan.Blocked {
		return errors.New(blockedOrConfirm(preview.Plan))
	}
	input.Preview, input.Digest = false, preview.Plan.Digest
	for _, need := range preview.Plan.Decision.Confirmations {
		input.Confirmed = append(input.Confirmed, fmt.Sprintf("%d:%s", need.Index, need.Code))
	}
	_, err = s.Act(ctx, user, clusterID, input)
	return err
}

// fixFailedPods deletes a namespace's Failed pods (evicted ones included):
// they hold no running container, only their record.
func (s *Service) fixFailedPods(ctx context.Context, client *Client, alert Alert, say func(string)) error {
	namespace := strings.TrimSpace(alert.Subject)
	if !segment.MatchString(namespace) {
		return fmt.Errorf("%w: unexpected alert subject %q", ErrInvalid, alert.Subject)
	}
	var list struct {
		Items []map[string]any `json:"items"`
	}
	if err := client.Do(ctx, Request{Path: "/api/v1/namespaces/" + namespace + "/pods", Query: url.Values{"fieldSelector": {"status.phase=Failed"}, "limit": {"500"}}}, &list); err != nil {
		return translate(err)
	}
	removed := 0
	for _, pod := range list.Items {
		if str(pod, "status", "phase") != "Failed" {
			continue
		}
		name := str(pod, "metadata", "name")
		if err := client.Do(ctx, Request{Method: "DELETE", Path: "/api/v1/namespaces/" + namespace + "/pods/" + name}, nil); err != nil && !isNotFound(err) {
			return translate(err)
		}
		removed++
	}
	say(fmt.Sprintf("已清理命名空间 %s 里 %d 个失败或被驱逐的 Pod", namespace, removed))
	return nil
}

// fixImagePrune removes the images no container uses on the node, through
// the Agent. Only the cluster's own node can be reached that way.
func (s *Service) fixImagePrune(ctx context.Context, user hosts.User, cluster Cluster, alert Alert, say func(string)) error {
	fields := strings.Fields(alert.Subject)
	if len(fields) == 0 || !nodeName.MatchString(fields[0]) {
		return fmt.Errorf("%w: unexpected alert subject %q", ErrInvalid, alert.Subject)
	}
	node := fields[0]
	if s.Exec == nil || cluster.Mode != "agent" || cluster.HostID == "" {
		return errors.New("面板不能在这个集群的节点上执行命令，留给你处理 / The panel cannot run commands on this cluster's nodes")
	}
	script := "node='" + node + "'\n" +
		"h=$(hostname); hs=$(hostname -s 2>/dev/null)\n" +
		"if [ \"$h\" != \"$node\" ] && [ \"$hs\" != \"$node\" ]; then echo \"@@OTHER $h\"; exit 0; fi\n" +
		"df -h / /var/lib/rancher 2>/dev/null\n" +
		"if command -v k3s >/dev/null 2>&1; then k3s crictl rmi --prune; elif command -v crictl >/dev/null 2>&1; then crictl rmi --prune; else echo @@NOCRICTL; exit 0; fi\n" +
		"df -h / /var/lib/rancher 2>/dev/null\n" +
		"echo @@DONE\n"
	result, err := s.Exec.Run(ctx, hosts.User{ID: user.ID, Role: RoleAdmin}, cluster.HostID, script, 3*time.Minute)
	if err != nil {
		return err
	}
	switch {
	case strings.Contains(result.Output, "@@OTHER"):
		return fmt.Errorf("节点 %s 不是接入集群的那台主机，面板不能在它上面执行命令 / The node is not the cluster's own host", node)
	case strings.Contains(result.Output, "@@NOCRICTL"):
		return errors.New("节点上没有 crictl / crictl is missing on the node")
	case !strings.Contains(result.Output, "@@DONE"):
		return errors.New("清理没有完成 / The prune did not finish: " + lastLines(result.Output, 3))
	}
	say("已删除节点 " + node + " 上没有容器使用的镜像")
	say(lastLines(strings.ReplaceAll(result.Output, "@@DONE", ""), 4))
	return nil
}
