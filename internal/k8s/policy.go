package k8s

import (
	"fmt"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// Panel roles (internal/auth).
const (
	RoleAdmin    = "admin"
	RoleMember   = "member"
	RoleReadOnly = "readonly"
)

// systemUser is the panel itself, for background checks no user started
// (it acts as sp:server-panel in the administrators' group).
var systemUser = hosts.User{ID: ServiceAccount, Role: RoleAdmin}

// SystemNamespaces are read-only until an administrator unlocks one for a
// limited time.
var SystemNamespaces = map[string]bool{"kube-system": true, "kube-public": true, "kube-node-lease": true, SystemNamespace: true}

// memberKinds are what a member may change, inside the projects granted to it.
var memberKinds = map[string]bool{
	"Deployment": true, "StatefulSet": true, "DaemonSet": true, "Job": true, "CronJob": true, "Pod": true,
	"Service": true, "Ingress": true, "ConfigMap": true, "Secret": true, "PersistentVolumeClaim": true,
	"HorizontalPodAutoscaler": true,
}

// Finding is one policy result for one object of a submission.
type Finding struct {
	Index     int    `json:"index"`
	Kind      string `json:"kind"`
	Namespace string `json:"namespace,omitempty"`
	Name      string `json:"name"`
	Code      string `json:"code"`
	Zh        string `json:"zh"`
	En        string `json:"en"`
}

// Decision is the policy answer for a whole submission. A multi-document
// YAML is rejected as a whole when any one object is denied.
type Decision struct {
	Allowed bool `json:"allowed"`
	// Denials name every object that may not be submitted.
	Denials []Finding `json:"denials,omitempty"`
	// Confirmations must each be confirmed by an administrator.
	Confirmations []Finding `json:"confirmations,omitempty"`
}

// PolicyContext is who submits and what they were granted.
type PolicyContext struct {
	Role string
	// Projects a member may change; ignored for administrators.
	Projects []string
	// Unlocked system namespaces and when each unlock ends.
	Unlocked map[string]time.Time
	Now      time.Time
	// Current returns the object as it is in the cluster (nil when new), so
	// a submission cannot drop the Helm labels to escape the managed check.
	Current func(object map[string]any) map[string]any
	// PanelSystem lets an administrator's panel-built change write the
	// panel's own namespace (and only that one).
	PanelSystem bool
	// HelmRelease ("namespace/name") is set when the panel's Helm module
	// writes a release: objects of that release are not read-only for it.
	HelmRelease string
}

// helmReleaseOf names the Helm release an object belongs to ("ns/name").
func helmReleaseOf(object map[string]any) string {
	name := str(object, "metadata", "annotations", "meta.helm.sh/release-name")
	namespace := str(object, "metadata", "annotations", "meta.helm.sh/release-namespace")
	if name == "" {
		return ""
	}
	return namespace + "/" + name
}

// Evaluate applies the panel policy, the first line of defense in front of
// the cluster's RBAC.
func Evaluate(ctx PolicyContext, objects []map[string]any) Decision {
	decision := Decision{}
	now := ctx.Now
	if now.IsZero() {
		now = time.Now()
	}
	deny := func(f Finding) { decision.Denials = append(decision.Denials, f) }
	for index, object := range objects {
		kind, _ := object["kind"].(string)
		apiVersion, _ := object["apiVersion"].(string)
		metadata, _ := object["metadata"].(map[string]any)
		name, _ := metadata["name"].(string)
		namespace, _ := metadata["namespace"].(string)
		base := Finding{Index: index, Kind: kind, Namespace: namespace, Name: name}
		with := func(code, zh, en string) Finding {
			f := base
			f.Code, f.Zh, f.En = code, zh, en
			return f
		}
		resource, known := ResourceForKind(apiVersion, kind)
		switch ctx.Role {
		case RoleAdmin:
			if !known {
				decision.Confirmations = append(decision.Confirmations, with("UNKNOWN_KIND", "面板不认识的对象类型，请确认", "a kind the panel does not know"))
			} else if !resource.Namespaced {
				decision.Confirmations = append(decision.Confirmations, with("CLUSTER_SCOPED", "集群级对象，修改影响整个集群", "a cluster-wide object"))
			}
		case RoleMember:
			if !memberKinds[kind] {
				deny(with("KIND_DENIED", fmt.Sprintf("运维成员不能修改 %s", kind), fmt.Sprintf("members cannot change %s", kind)))
				continue
			}
			if namespace == "" || !contains(ctx.Projects, namespace) {
				deny(with("PROJECT_DENIED", fmt.Sprintf("没有项目 %s 的修改权限", namespace), fmt.Sprintf("no write access to project %s", namespace)))
				continue
			}
		default:
			deny(with("READ_ONLY", "只读用户不能修改", "read-only users cannot make changes"))
			continue
		}
		if SystemNamespaces[namespace] && !(ctx.PanelSystem && ctx.Role == RoleAdmin && namespace == SystemNamespace) {
			if until, ok := ctx.Unlocked[namespace]; !ok || !now.Before(until) || ctx.Role != RoleAdmin {
				deny(with("SYSTEM_NAMESPACE", fmt.Sprintf("系统命名空间 %s 只读；管理员可以临时解锁", namespace), fmt.Sprintf("system namespace %s is read-only; an administrator can unlock it for a while", namespace)))
				continue
			}
		}
		check := object
		if ctx.Current != nil {
			if current := ctx.Current(object); current != nil {
				check = current
			}
		}
		if tool := ManagedBy(check); tool != "" && !(tool == "Helm" && ctx.HelmRelease != "" && helmReleaseOf(check) == ctx.HelmRelease) {
			deny(with("MANAGED", fmt.Sprintf("该对象由 %s 管理，请在 %s 里修改", tool, tool), fmt.Sprintf("this object is managed by %s; change it there", tool)))
			continue
		}
		for _, risk := range PodRisks(object) {
			if ctx.Role != RoleAdmin {
				deny(with(risk.Code, risk.Zh+"（仅管理员）", risk.En+" (administrators only)"))
				continue
			}
			decision.Confirmations = append(decision.Confirmations, with(risk.Code, risk.Zh, risk.En))
		}
	}
	decision.Allowed = len(decision.Denials) == 0
	return decision
}

// ManagedBy names the tool that owns an object ("Helm", "Argo CD", "Flux"),
// or "" when the panel may change it.
func ManagedBy(object map[string]any) string {
	metadata, _ := object["metadata"].(map[string]any)
	labels, _ := metadata["labels"].(map[string]any)
	annotations, _ := metadata["annotations"].(map[string]any)
	if value, _ := labels["app.kubernetes.io/managed-by"].(string); strings.EqualFold(value, "Helm") {
		return "Helm"
	}
	if _, ok := annotations["meta.helm.sh/release-name"]; ok {
		return "Helm"
	}
	for key := range annotations {
		if strings.HasPrefix(key, "argocd.argoproj.io/") {
			return "Argo CD"
		}
	}
	for key := range labels {
		if strings.HasPrefix(key, "argocd.argoproj.io/") {
			return "Argo CD"
		}
		if strings.HasPrefix(key, "kustomize.toolkit.fluxcd.io/") || strings.HasPrefix(key, "helm.toolkit.fluxcd.io/") {
			return "Flux"
		}
	}
	return ""
}

// Risk is a Pod setting that gives a container power over its node.
type Risk struct{ Code, Zh, En string }

// PodRisks lists the node-level powers a workload asks for.
func PodRisks(object map[string]any) []Risk {
	var risks []Risk
	seen := map[string]bool{}
	add := func(risk Risk) {
		if !seen[risk.Code] {
			seen[risk.Code] = true
			risks = append(risks, risk)
		}
	}
	for _, spec := range podSpecs(object) {
		for _, field := range []struct{ key, code, zh, en string }{
			{"hostNetwork", "HOST_NETWORK", "使用宿主机网络", "uses the host network"},
			{"hostPID", "HOST_PID", "使用宿主机进程空间", "uses the host PID namespace"},
			{"hostIPC", "HOST_IPC", "使用宿主机进程间通信", "uses the host IPC namespace"},
		} {
			if on, _ := spec[field.key].(bool); on {
				add(Risk{field.code, field.zh, field.en})
			}
		}
		hostPath := false
		volumes, _ := spec["volumes"].([]any)
		for _, item := range volumes {
			if volume, ok := item.(map[string]any); ok && volume["hostPath"] != nil {
				hostPath = true
				add(Risk{"HOST_PATH", "挂载宿主机目录", "mounts a host directory"})
			}
		}
		podRoot := runsAsRoot(spec["securityContext"])
		for _, key := range []string{"containers", "initContainers", "ephemeralContainers"} {
			list, _ := spec[key].([]any)
			for _, item := range list {
				container, _ := item.(map[string]any)
				security, _ := container["securityContext"].(map[string]any)
				if on, _ := security["privileged"].(bool); on {
					add(Risk{"PRIVILEGED", "特权容器", "privileged container"})
				}
				if capabilities, ok := security["capabilities"].(map[string]any); ok {
					if added, _ := capabilities["add"].([]any); len(added) > 0 {
						add(Risk{"CAPABILITIES", "增加系统能力（" + joinAny(added) + "）", "adds capabilities (" + joinAny(added) + ")"})
					}
				}
				root := podRoot
				if value, ok := security["runAsUser"]; ok {
					root = isZero(value)
				}
				if root && hostPath {
					add(Risk{"ROOT_HOST_PATH", "以 root 身份运行并挂载宿主机目录", "runs as root with a host directory"})
				}
			}
		}
	}
	return risks
}

// podSpecs finds the pod specs inside Pods, workload templates and CronJobs.
func podSpecs(object map[string]any) []map[string]any {
	kind, _ := object["kind"].(string)
	spec, _ := object["spec"].(map[string]any)
	if spec == nil {
		return nil
	}
	switch kind {
	case "Pod":
		return []map[string]any{spec}
	case "CronJob":
		job, _ := spec["jobTemplate"].(map[string]any)
		jobSpec, _ := job["spec"].(map[string]any)
		template, _ := jobSpec["template"].(map[string]any)
		if inner, ok := template["spec"].(map[string]any); ok {
			return []map[string]any{inner}
		}
	default:
		template, _ := spec["template"].(map[string]any)
		if inner, ok := template["spec"].(map[string]any); ok {
			return []map[string]any{inner}
		}
	}
	return nil
}

func runsAsRoot(value any) bool {
	security, _ := value.(map[string]any)
	if user, ok := security["runAsUser"]; ok {
		return isZero(user)
	}
	return false
}

func isZero(value any) bool {
	switch number := value.(type) {
	case float64:
		return number == 0
	case int:
		return number == 0
	case int64:
		return number == 0
	}
	return false
}

func joinAny(values []any) string {
	parts := make([]string, 0, len(values))
	for _, value := range values {
		parts = append(parts, fmt.Sprint(value))
	}
	return strings.Join(parts, ", ")
}

func contains(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}
