package k8s

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Diagnosis explains why something is not working and what to do. Action
// names the panel feature that fixes it (image, resources, logs-previous,
// storage, strategy, quota, probe, schedule, secret).
type Diagnosis struct {
	Code     string `json:"code"`
	Severity string `json:"severity"` // error | warning
	Subject  string `json:"subject"`  // pod/container the finding is about
	Zh       string `json:"zh"`
	En       string `json:"en"`
	FixZh    string `json:"fixZh"`
	FixEn    string `json:"fixEn"`
	Action   string `json:"action,omitempty"`
	Detail   string `json:"detail,omitempty"` // the cluster's own message
}

var (
	reInsufficient = regexp.MustCompile(`Insufficient (cpu|memory|nvidia\.com/gpu|ephemeral-storage)`)
	reQuota        = regexp.MustCompile(`exceeded quota: ([^,]+), requested: ([^,]+), used: ([^,]+), limited: ([^,\n]+)`)
	// Go's x509 error names the machine's clock: a wrong clock breaks every TLS pull.
	reClock = regexp.MustCompile(`current time (\S+) is (before|after) (\S+)`)
)

// Diagnose reads a Pod (or a workload with its pods) and the related events.
func Diagnose(object map[string]any, pods []map[string]any, events []map[string]any) []Diagnosis {
	var out []Diagnosis
	seen := map[string]bool{}
	add := func(d Diagnosis) {
		key := d.Code + "|" + d.Subject
		if !seen[key] {
			seen[key] = true
			out = append(out, d)
		}
	}
	if str(object, "kind") == "Pod" {
		pods = append([]map[string]any{object}, pods...)
	}
	for _, pod := range pods {
		diagnosePod(pod, add)
	}
	for _, event := range events {
		if str(event, "type") != "Warning" {
			continue
		}
		diagnoseEvent(str(event, "involvedObject", "name"), str(event, "reason"), str(event, "message"), add)
	}
	// Workload conditions carry quota and admission failures of pods that
	// were never created.
	conditions, _ := dig(object, "status", "conditions").([]any)
	for _, entry := range conditions {
		condition, _ := entry.(map[string]any)
		if str(condition, "type") == "ReplicaFailure" && str(condition, "status") == "True" {
			diagnoseEvent(str(object, "metadata", "name"), "FailedCreate", str(condition, "message"), add)
		}
	}
	// A wrong clock explains every failed pull of the same pod; the
	// generic "cannot reach the registry" next to it only misleads.
	clock := map[string]bool{}
	for _, d := range out {
		if d.Code == "CLOCK_SKEW" {
			clock[d.Subject] = true
		}
	}
	if len(clock) > 0 {
		kept := out[:0]
		for _, d := range out {
			if !(d.Code == "IMAGE_PULL" && clock[d.Subject]) {
				kept = append(kept, d)
			}
		}
		out = kept
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Severity == "error" && out[j].Severity != "error" })
	return out
}

func diagnosePod(pod map[string]any, add func(Diagnosis)) {
	name := str(pod, "metadata", "name")
	if str(pod, "status", "reason") == "Evicted" {
		add(Diagnosis{Code: "EVICTED", Severity: "warning", Subject: name, Zh: "Pod 因节点资源不足被驱逐", En: "the pod was evicted because its node ran short of resources",
			FixZh: "检查节点的内存和磁盘，或给负载设置合理的资源预留", FixEn: "check node memory and disk, or set resource requests", Action: "resources", Detail: str(pod, "status", "message")})
	}
	for _, key := range []string{"initContainerStatuses", "containerStatuses"} {
		statuses, _ := dig(pod, "status", key).([]any)
		for _, entry := range statuses {
			status, _ := entry.(map[string]any)
			subject := name + "/" + str(status, "name")
			waiting := str(status, "state", "waiting", "reason")
			message := str(status, "state", "waiting", "message")
			last := str(status, "lastState", "terminated", "reason")
			exit := dig(status, "lastState", "terminated", "exitCode")
			switch waiting {
			case "ImagePullBackOff", "ErrImagePull", "InvalidImageName":
				add(imageDiagnosis(subject, message))
			case "CreateContainerConfigError":
				add(Diagnosis{Code: "CONFIG_MISSING", Severity: "error", Subject: subject, Zh: "容器引用的配置或密钥不存在", En: "a ConfigMap or Secret the container uses is missing",
					FixZh: "创建缺少的配置/密钥，或修改负载里的引用", FixEn: "create it or fix the reference", Action: "secret", Detail: message})
			case "CrashLoopBackOff":
				if last == "OOMKilled" {
					add(oomDiagnosis(subject))
				} else {
					add(Diagnosis{Code: "CRASH_LOOP", Severity: "error", Subject: subject, Zh: fmt.Sprintf("程序启动后反复退出（退出码 %v）", exitOr(exit)), En: fmt.Sprintf("the program keeps exiting (exit code %v)", exitOr(exit)),
						FixZh: "查看上次崩溃时的日志，通常是配置、依赖服务或启动参数的问题", FixEn: "read the log of the last crash: usually config, a dependency or arguments", Action: "logs-previous", Detail: message})
				}
			}
			if waiting == "" && last == "OOMKilled" {
				add(oomDiagnosis(subject))
			}
		}
	}
	if str(pod, "status", "phase") == "Pending" && str(pod, "spec", "nodeName") == "" {
		conditions, _ := dig(pod, "status", "conditions").([]any)
		for _, entry := range conditions {
			condition, _ := entry.(map[string]any)
			if str(condition, "type") == "PodScheduled" && str(condition, "status") == "False" {
				diagnoseEvent(name, "FailedScheduling", str(condition, "message"), add)
			}
		}
	}
}

func exitOr(value any) any {
	if value == nil {
		return "?"
	}
	return value
}

func oomDiagnosis(subject string) Diagnosis {
	return Diagnosis{Code: "OOM_KILLED", Severity: "error", Subject: subject, Zh: "容器内存超过上限被系统杀掉（OOMKilled）", En: "the container exceeded its memory limit and was killed (OOMKilled)",
		FixZh: "提高内存上限，或排查程序的内存占用", FixEn: "raise the memory limit or reduce the program's memory use", Action: "resources"}
}

// clockDiagnosis recognises a certificate rejected because the node's clock
// is wrong (not yet valid, or expired only by the node's reckoning), which no
// registry mirror or credential can fix.
func clockDiagnosis(subject, message string, now time.Time) (Diagnosis, bool) {
	match := reClock.FindStringSubmatch(message)
	if match == nil {
		return Diagnosis{}, false
	}
	host, err := time.Parse(time.RFC3339, match[1])
	if err != nil {
		return Diagnosis{}, false
	}
	skew := now.Sub(host)
	direction, en := "慢", "behind"
	if skew < 0 {
		skew, direction, en = -skew, "快", "ahead"
	}
	if skew < 10*time.Minute {
		return Diagnosis{}, false
	}
	amount := fmt.Sprintf("%d 天", int(skew.Hours()/24))
	if skew < 48*time.Hour {
		amount = fmt.Sprintf("%d 小时", int(skew.Hours()))
	}
	return Diagnosis{Code: "CLOCK_SKEW", Severity: "error", Subject: subject, Detail: message,
		Zh:    fmt.Sprintf("节点系统时间不对（%s，比实际%s %s），HTTPS 证书校验失败，镜像都拉不下来", match[1], direction, amount),
		En:    fmt.Sprintf("the node's clock is wrong (%s, %s by %s), so TLS certificates fail and no image can be pulled", match[1], en, skew.Round(time.Hour)),
		FixZh: "在该节点上开启时间同步：timedatectl set-ntp true && systemctl enable --now chronyd && chronyc makestep；时间对了之后 K3s 会自动重试",
		FixEn: "turn on time sync on the node: timedatectl set-ntp true && systemctl enable --now chronyd && chronyc makestep; K3s retries by itself"}, true
}

func imageDiagnosis(subject, message string) Diagnosis {
	if d, ok := clockDiagnosis(subject, message, time.Now()); ok {
		return d
	}
	lower := strings.ToLower(message)
	d := Diagnosis{Code: "IMAGE_PULL", Severity: "error", Subject: subject, Action: "image", Detail: message}
	switch {
	case strings.Contains(lower, "not found") || strings.Contains(lower, "manifest unknown") || strings.Contains(lower, "invalid reference"):
		d.Zh, d.En = "镜像或标签不存在", "the image or tag does not exist"
		d.FixZh, d.FixEn = "检查镜像名和标签是否写对", "check the image name and tag"
	case strings.Contains(lower, "unauthorized") || strings.Contains(lower, "denied") || strings.Contains(lower, "authentication required") || strings.Contains(lower, "403"):
		d.Zh, d.En = "镜像仓库拒绝访问（私有镜像需要拉取凭据）", "the registry denied access (a private image needs pull credentials)"
		d.FixZh, d.FixEn = "在负载里配置镜像拉取凭据（imagePullSecrets）", "add an image pull secret to the workload"
	case strings.Contains(lower, "timeout") || strings.Contains(lower, "dial tcp") || strings.Contains(lower, "tls") || strings.Contains(lower, "connection reset") || strings.Contains(lower, "eof"):
		d.Zh, d.En = "节点连不上镜像仓库（国内网络常见）", "the node cannot reach the registry (common in mainland China)"
		d.FixZh, d.FixEn = "换用国内镜像地址，或给集群配置镜像加速（K3s：/etc/rancher/k3s/registries.yaml）", "use a mirror or configure registry mirrors (K3s: /etc/rancher/k3s/registries.yaml)"
	default:
		d.Zh, d.En = "镜像拉取失败", "pulling the image failed"
		d.FixZh, d.FixEn = "检查镜像地址、网络和拉取凭据", "check the image, the network and pull credentials"
	}
	return d
}

func diagnoseEvent(subject, reason, message string, add func(Diagnosis)) {
	lower := strings.ToLower(message)
	switch {
	case reason == "FailedScheduling":
		d := Diagnosis{Code: "UNSCHEDULABLE", Severity: "error", Subject: subject, Action: "schedule", Detail: message}
		switch {
		case reInsufficient.MatchString(message):
			resource := reInsufficient.FindStringSubmatch(message)[1]
			d.Code = "INSUFFICIENT_" + strings.ToUpper(strings.SplitN(resource, ".", 2)[0])
			d.Zh, d.En = fmt.Sprintf("没有节点有足够的 %s 可以分配", resourceName(resource)), fmt.Sprintf("no node has enough %s", resource)
			d.FixZh, d.FixEn = "降低资源预留、减少副本，或增加节点", "lower requests, reduce replicas or add nodes"
			d.Action = "resources"
		case strings.Contains(lower, "unbound") && strings.Contains(lower, "persistentvolumeclaim") || strings.Contains(lower, "persistentvolumeclaim") && strings.Contains(lower, "not found"):
			d.Code, d.Action = "CLAIM_UNBOUND", "storage"
			d.Zh, d.En = "Pod 要用的存储申请还没有绑定到存储卷", "the pod's volume claim is not bound to a volume"
			d.FixZh, d.FixEn = "检查存储申请的状态和存储类型（是否有默认存储类型、容量是否足够）", "check the claim and its storage class"
		case strings.Contains(lower, "volume node affinity conflict"):
			d.Code, d.Action = "VOLUME_NODE", "storage"
			d.Zh, d.En = "存储所在的节点和 Pod 能调度到的节点不一致", "the volume lives on a node the pod cannot use"
			d.FixZh, d.FixEn = "调整节点选择，或把数据迁移到可用节点上的存储", "adjust node selection or migrate the data"
		case strings.Contains(lower, "affinity") || strings.Contains(lower, "selector"):
			d.Code = "NODE_SELECTOR"
			d.Zh, d.En = "没有节点满足 Pod 的节点选择或亲和规则", "no node matches the pod's node selector or affinity"
			d.FixZh, d.FixEn = "检查负载的节点选择条件和节点标签", "check the selector against node labels"
		case strings.Contains(lower, "taint"):
			d.Code = "TAINT"
			d.Zh, d.En = "节点有污点，Pod 没有对应的容忍", "nodes are tainted and the pod has no matching toleration"
			d.FixZh, d.FixEn = "给负载添加容忍，或去掉节点上的污点", "add a toleration or remove the taint"
		default:
			d.Zh, d.En = "Pod 无法被调度到任何节点", "the pod cannot be scheduled"
			d.FixZh, d.FixEn = "查看集群返回的原因", "see the cluster's message"
		}
		add(d)
	case reason == "FailedAttachVolume" && strings.Contains(lower, "multi-attach") || reason == "FailedMount" && strings.Contains(lower, "multi-attach"):
		add(Diagnosis{Code: "MULTI_ATTACH", Severity: "error", Subject: subject, Action: "strategy", Detail: message,
			Zh: "存储只能挂在一个节点上，正被另一个节点上的 Pod 占用", En: "the volume mounts on one node only and is in use on another node",
			FixZh: "把更新方式改为「先停旧的再起新的」（Recreate），或改用支持多节点挂载的存储", FixEn: "switch the update strategy to Recreate or use shared storage"})
	case reason == "FailedMount" || reason == "FailedAttachVolume":
		add(Diagnosis{Code: "MOUNT_FAILED", Severity: "error", Subject: subject, Action: "storage", Detail: message,
			Zh: "存储挂载失败", En: "mounting a volume failed", FixZh: "检查存储申请是否已绑定、引用的配置或密钥是否存在", FixEn: "check the claim and referenced ConfigMaps/Secrets"})
	case strings.Contains(lower, "exceeded quota"):
		d := Diagnosis{Code: "QUOTA", Severity: "error", Subject: subject, Action: "quota", Detail: message,
			Zh: "项目的资源配额不够，Pod 没有被创建", En: "the project's resource quota is exhausted; pods were not created",
			FixZh: "降低资源预留或副本数，或调高项目配额", FixEn: "lower requests or replicas, or raise the quota"}
		if match := reQuota.FindStringSubmatch(message); match != nil {
			d.Zh = fmt.Sprintf("项目配额 %s 不够：本次需要 %s，已用 %s，上限 %s", match[1], match[2], match[3], strings.TrimSpace(match[4]))
		}
		add(d)
	case strings.Contains(lower, "violates podsecurity"):
		add(Diagnosis{Code: "POD_SECURITY", Severity: "error", Subject: subject, Detail: message,
			Zh: "被命名空间的 Pod 安全策略拒绝", En: "rejected by the namespace's Pod Security level",
			FixZh: "去掉特权、宿主机网络/目录等设置，或由管理员调整该命名空间的安全级别", FixEn: "drop privileged/host settings, or have an admin relax the namespace level"})
	case reason == "Unhealthy":
		kind := "健康"
		if strings.Contains(lower, "readiness") {
			kind = "就绪"
		} else if strings.Contains(lower, "liveness") {
			kind = "存活"
		}
		add(Diagnosis{Code: "PROBE_FAILED", Severity: "warning", Subject: subject, Action: "probe", Detail: message,
			Zh: kind + "检查失败", En: "a health check is failing",
			FixZh: "确认检查的路径和端口正确、程序启动时间是否超过初始等待时间", FixEn: "check the probe path/port and the initial delay"})
	case reason == "BackOff" && strings.Contains(lower, "pulling image"):
		add(imageDiagnosis(subject, message))
	case reason == "FailedCreatePodSandBox":
		// Every pod starts from the "pause" image: when it cannot be pulled no
		// pod on the node starts at all.
		if strings.Contains(lower, "pull") || strings.Contains(lower, "sandbox image") {
			d := imageDiagnosis(subject, message)
			if d.Code == "IMAGE_PULL" {
				d.Zh, d.En = "节点拉不到 Pod 基础镜像（pause）："+d.Zh, "the node cannot pull the pod sandbox (pause) image: "+d.En
			}
			add(d)
			return
		}
		add(Diagnosis{Code: "SANDBOX_FAILED", Severity: "error", Subject: subject, Detail: message,
			Zh: "节点无法为 Pod 创建运行环境（网络插件或容器运行时异常）", En: "the node cannot create the pod sandbox (network plugin or container runtime)",
			FixZh: "查看节点上 K3s 的日志（journalctl -u k3s），检查网络插件和磁盘空间", FixEn: "check the K3s log on the node (journalctl -u k3s), the network plugin and disk space"})
	case reason == "Evicted":
		add(Diagnosis{Code: "EVICTED", Severity: "warning", Subject: subject, Action: "resources", Detail: message,
			Zh: "Pod 因节点资源不足被驱逐", En: "the pod was evicted", FixZh: "检查节点的内存和磁盘", FixEn: "check node memory and disk"})
	}
}

func resourceName(resource string) string {
	switch resource {
	case "cpu":
		return "CPU"
	case "memory":
		return "内存"
	case "ephemeral-storage":
		return "临时存储"
	}
	return resource
}
