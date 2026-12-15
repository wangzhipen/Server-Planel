package k8s

import (
	"context"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// Readiness (design KA1): can this cluster take an app from code to a
// public HTTPS address? Seven items, each ready / missing / broken with the
// fix the panel offers. Logs and the registry are optional. The cluster is
// read as the panel itself: the answer is about the cluster's components,
// the same for every user, and holds nothing from inside a project.

const (
	ReadyState   = "ready"
	MissingState = "missing"
	BrokenState  = "broken"
)

// ReadinessFix is what the page offers for an item.
type ReadinessFix struct {
	// Kind: addon (install Addon) | section (open Section of the cluster)
	// | registry (install the in-cluster registry).
	Kind    string `json:"kind"`
	Addon   string `json:"addon,omitempty"`
	Section string `json:"section,omitempty"`
	Zh      string `json:"zh"`
	En      string `json:"en"`
	// Admin: only an administrator may do it.
	Admin bool `json:"admin"`
}

// ReadinessItem is one of the seven items.
type ReadinessItem struct {
	ID       string        `json:"id"` // ingress | certificates | storage | loadBalancer | metrics | logs | registry
	Zh       string        `json:"zh"`
	En       string        `json:"en"`
	Optional bool          `json:"optional,omitempty"`
	State    string        `json:"state"`
	DetailZh string        `json:"detailZh"`
	DetailEn string        `json:"detailEn"`
	Fix      *ReadinessFix `json:"fix,omitempty"`
}

// Readiness is the whole answer.
type Readiness struct {
	Items []ReadinessItem `json:"items"`
	// Ready counts the required items that are ready, of Required.
	Ready     int       `json:"ready"`
	Required  int       `json:"required"`
	CheckedAt time.Time `json:"checkedAt"`
}

// readinessFacts is what the items are judged from; gathering and judging
// are apart so the rules are tested without a cluster.
type readinessFacts struct {
	Addons      map[string]AddonStatus
	Controllers []IngressController
	Issuers     []IssuerStatus
	IssuersRead bool
	Classes     []StorageClass
	ClassesRead bool
	// LoadBalancer providers: K3s ServiceLB, MetalLB, a cloud (providerID).
	ServiceLB, MetalLB, Cloud bool
	// LBServices with and without an address.
	LBWithAddress, LBPending int
	PanelNginx               bool // agent mode: the panel's Nginx can take the traffic
	Monitoring               MonitorConfig
	PromReachable            bool
	MetricsAPI               bool
	LogStack                 string
	Registry                 RegistryStatus
	PushCredentials          int
	Builder                  Builder
}

func fix(kind, target, zh, en string, admin bool) *ReadinessFix {
	out := &ReadinessFix{Kind: kind, Zh: zh, En: en, Admin: admin}
	switch kind {
	case "addon":
		out.Addon = target
	case "section":
		out.Section = target
	}
	return out
}

func judgeReadiness(f readinessFacts) []ReadinessItem {
	items := []ReadinessItem{}
	add := func(item ReadinessItem) { items = append(items, item) }

	// 1. Ingress.
	ingress := ReadinessItem{ID: "ingress", Zh: "入口（Ingress）", En: "Ingress"}
	installing := false
	for _, id := range []string{"traefik", "ingress-nginx"} {
		if status, ok := f.Addons[id]; ok && status.State == "installing" {
			installing = true
		}
	}
	degraded := ""
	for _, id := range []string{"traefik", "ingress-nginx"} {
		if status, ok := f.Addons[id]; ok && status.State == "degraded" {
			degraded = status.Name
		}
	}
	switch {
	case degraded != "":
		ingress.State, ingress.DetailZh, ingress.DetailEn = BrokenState, degraded+" 有组件没有就绪", degraded+" has components that are not ready"
		ingress.Fix = fix("section", "network", "查看网络", "Open Network", false)
	case len(f.Controllers) > 0:
		names := []string{}
		for _, controller := range f.Controllers {
			names = append(names, controller.Namespace+"/"+controller.Name)
		}
		ingress.State, ingress.DetailZh, ingress.DetailEn = ReadyState, "入口控制器："+strings.Join(names, "、"), "Ingress controller: "+strings.Join(names, ", ")
	case installing:
		ingress.State, ingress.DetailZh, ingress.DetailEn = MissingState, "入口控制器正在安装", "The ingress controller is being installed"
	default:
		ingress.State, ingress.DetailZh, ingress.DetailEn = MissingState, "没有入口控制器：按域名访问的应用无法对外", "No ingress controller: apps cannot be reached by domain"
		ingress.Fix = fix("addon", "traefik", "安装 Traefik", "Install Traefik", true)
	}
	add(ingress)

	// 2. Certificates.
	certs := ReadinessItem{ID: "certificates", Zh: "证书签发", En: "Certificates"}
	manager := f.Addons["cert-manager"]
	readyIssuer, brokenIssuer := "", ""
	for _, issuer := range f.Issuers {
		if issuer.Ready {
			readyIssuer = issuer.Name
		} else if brokenIssuer == "" {
			brokenIssuer = issuer.Name + "：" + issuer.Message
		}
	}
	switch {
	case manager.State == "degraded":
		certs.State, certs.DetailZh, certs.DetailEn = BrokenState, "cert-manager 有组件没有就绪", "cert-manager has components that are not ready"
		certs.Fix = fix("section", "network", "查看网络", "Open Network", false)
	case (manager.State == "ready" || manager.State == "foreign") && readyIssuer != "":
		certs.State, certs.DetailZh, certs.DetailEn = ReadyState, "cert-manager，签发方 "+readyIssuer, "cert-manager with issuer "+readyIssuer
	case manager.State == "ready" || manager.State == "foreign":
		certs.State = BrokenState
		certs.DetailZh, certs.DetailEn = "cert-manager 已安装，但没有可用的签发方", "cert-manager is installed but no issuer is ready"
		if brokenIssuer != "" {
			certs.DetailZh, certs.DetailEn = "签发方没有就绪："+brokenIssuer, "The issuer is not ready: "+brokenIssuer
		}
		certs.Fix = fix("section", "network", "查看签发方", "Open the issuers", false)
	case f.PanelNginx:
		certs.State, certs.DetailZh, certs.DetailEn = ReadyState, "由面板 Nginx 申请证书（经面板发布的域名）", "The panel's Nginx issues certificates (domains published through the panel)"
	case manager.State == "installing":
		certs.State, certs.DetailZh, certs.DetailEn = MissingState, "cert-manager 正在安装", "cert-manager is being installed"
	default:
		certs.State, certs.DetailZh, certs.DetailEn = MissingState, "没有证书组件：HTTPS 证书要手动准备", "No certificate component: HTTPS certificates must be made by hand"
		certs.Fix = fix("addon", "cert-manager", "安装 cert-manager", "Install cert-manager", true)
	}
	add(certs)

	// 3. Default storage class.
	storage := ReadinessItem{ID: "storage", Zh: "默认存储类", En: "Default storage class"}
	defaults := []string{}
	for _, class := range f.Classes {
		if class.Default {
			defaults = append(defaults, class.Name)
		}
	}
	switch {
	case !f.ClassesRead:
		storage.State, storage.DetailZh, storage.DetailEn = BrokenState, "读不到存储类", "The storage classes cannot be read"
	case len(defaults) == 1:
		storage.State, storage.DetailZh, storage.DetailEn = ReadyState, "默认存储类："+defaults[0], "Default storage class: "+defaults[0]
	case len(defaults) > 1:
		storage.State, storage.DetailZh, storage.DetailEn = BrokenState, "有多个默认存储类（"+strings.Join(defaults, "、")+"），新数据卷会落到哪个不确定", "Several default classes ("+strings.Join(defaults, ", ")+"): new volumes land on either"
		storage.Fix = fix("section", "storage", "调整存储类", "Open Storage", true)
	case len(f.Classes) > 0:
		storage.State, storage.DetailZh, storage.DetailEn = BrokenState, "有存储类但没有默认的：不写存储类的数据卷会一直等待", "Storage classes exist but none is the default: volumes without a class wait for ever"
		storage.Fix = fix("section", "storage", "设一个默认存储类", "Set a default class", true)
	default:
		storage.State, storage.DetailZh, storage.DetailEn = MissingState, "没有存储类：有数据的应用无法申请数据卷", "No storage class: apps with data cannot claim volumes"
		storage.Fix = fix("section", "storage", "查看存储", "Open Storage", true)
	}
	add(storage)

	// 4. Load balancer.
	balancer := ReadinessItem{ID: "loadBalancer", Zh: "负载均衡", En: "Load balancer"}
	provider := ""
	switch {
	case f.ServiceLB:
		provider = "K3s ServiceLB"
	case f.MetalLB:
		provider = "MetalLB"
	case f.Cloud:
		provider = "云厂商 / cloud provider"
	}
	switch {
	case f.LBPending > 0 && f.LBWithAddress == 0:
		balancer.State = BrokenState
		balancer.DetailZh, balancer.DetailEn = "有 LoadBalancer 服务一直拿不到地址", "LoadBalancer services get no address"
		balancer.Fix = fix("section", "network", "查看网络", "Open Network", false)
	case provider != "":
		balancer.State, balancer.DetailZh, balancer.DetailEn = ReadyState, "由 "+provider+" 分配地址", "Addresses from "+provider
	case f.LBWithAddress > 0:
		balancer.State, balancer.DetailZh, balancer.DetailEn = ReadyState, "LoadBalancer 服务已有地址", "LoadBalancer services have addresses"
	case f.PanelNginx:
		balancer.State, balancer.DetailZh, balancer.DetailEn = ReadyState, "没有负载均衡组件；由面板 Nginx 把 80/443 转给入口的节点端口", "No load balancer; the panel's Nginx forwards 80/443 to the ingress node ports"
	default:
		balancer.State, balancer.DetailZh, balancer.DetailEn = MissingState, "没有负载均衡组件：只能用节点端口对外", "No load balancer: only node ports reach the cluster"
		balancer.Fix = fix("section", "network", "查看对外方式", "Open Network", false)
	}
	add(balancer)

	// 5. Metrics.
	metrics := ReadinessItem{ID: "metrics", Zh: "指标", En: "Metrics"}
	switch {
	case f.Monitoring.Mode != "" && f.PromReachable:
		metrics.State = ReadyState
		metrics.DetailZh, metrics.DetailEn = "Prometheus 可用（"+map[string]string{"deployed": "面板部署", "external": "已接入"}[f.Monitoring.Mode]+"）", "Prometheus answers ("+f.Monitoring.Mode+")"
	case f.Monitoring.Mode != "":
		metrics.State, metrics.DetailZh, metrics.DetailEn = BrokenState, "Prometheus 没有响应", "Prometheus does not answer"
		metrics.Fix = fix("section", "monitoring", "查看监控", "Open Monitoring", false)
	default:
		metrics.State = MissingState
		metrics.DetailZh, metrics.DetailEn = "没有监控：资源曲线、告警和发布后的自动判断都不可用", "No monitoring: charts, alerts and release checks are unavailable"
		if f.MetricsAPI {
			metrics.DetailZh += "（metrics-server 只有实时用量）"
			metrics.DetailEn += " (metrics-server gives current usage only)"
		}
		metrics.Fix = fix("section", "monitoring", "部署监控", "Deploy monitoring", true)
	}
	add(metrics)

	// 6. Logs (optional).
	logs := ReadinessItem{ID: "logs", Zh: "日志留存", En: "Log retention", Optional: true}
	if f.LogStack != "" {
		logs.State, logs.DetailZh, logs.DetailEn = ReadyState, "发现日志组件："+f.LogStack, "Log stack found: "+f.LogStack
	} else {
		logs.State, logs.DetailZh, logs.DetailEn = MissingState, "可选：实时日志可直接查看；已删除 Pod 的日志不保留", "Optional: live logs work; logs of deleted pods are not kept"
	}
	add(logs)

	// 7. Registry (optional).
	registry := ReadinessItem{ID: "registry", Zh: "镜像仓库", En: "Image registry", Optional: true}
	builderZh, builderEn := "", ""
	switch f.Builder.State {
	case "unsupported":
		builderZh, builderEn = "；节点不支持 BuildKit 无根模式，请在集群外构建（"+f.Builder.Reason+"）", "; the nodes cannot run rootless BuildKit, build outside the cluster ("+f.Builder.Reason+")"
	case "limited":
		builderZh, builderEn = "；节点限制了用户命名空间，构建可能失败（"+f.Builder.Reason+"）", "; the nodes restrict user namespaces, builds may fail ("+f.Builder.Reason+")"
	}
	switch {
	case f.Registry.State == "broken":
		registry.State, registry.DetailZh, registry.DetailEn = BrokenState, "集群内仓库没有就绪："+f.Registry.Problem+builderZh, "The in-cluster registry is not ready: "+f.Registry.Problem+builderEn
		registry.Fix = fix("section", "delivery", "查看构建", "Open Delivery", true)
	case f.Registry.State == "ready" || f.Registry.State == "installing":
		storage := f.Registry.Storage
		if storage == "" {
			storage = "Pod 本地（重建即丢）"
		}
		registry.State = ReadyState
		if f.Registry.State == "installing" {
			registry.State = MissingState
		}
		registry.DetailZh = "集群内仓库 " + f.Registry.Address + "，占用存储 " + storage + "、内存约 " + itoa(f.Registry.MemoryMB) + " MB" + builderZh
		registry.DetailEn = "In-cluster registry " + f.Registry.Address + ", storage " + nonEmpty(f.Registry.Storage, "on the pod") + ", about " + itoa(f.Registry.MemoryMB) + " MB memory" + builderEn
	case f.PushCredentials > 0:
		registry.State = ReadyState
		registry.DetailZh, registry.DetailEn = "使用你自己的仓库（已保存 "+itoa(f.PushCredentials)+" 份仓库凭据）"+builderZh, "Your own registry ("+itoa(f.PushCredentials)+" saved credentials)"+builderEn
	default:
		registry.State = MissingState
		registry.DetailZh, registry.DetailEn = "可选：保存仓库凭据，或安装集群内仓库（约 "+registryStorage+" 存储、"+itoa(registryMemoryMB)+" MB 内存）"+builderZh, "Optional: save registry credentials or install the in-cluster registry (about "+registryStorage+" storage, "+itoa(registryMemoryMB)+" MB memory)"+builderEn
		registry.Fix = fix("registry", "", "安装集群内仓库", "Install the in-cluster registry", true)
	}
	add(registry)
	return items
}

func itoa(value int) string { return strconv.Itoa(value) }

// Readiness reads the cluster and judges the seven items.
func (s *Service) Readiness(ctx context.Context, user hosts.User, clusterID string) (Readiness, error) {
	cluster, err := s.Cluster(ctx, user, clusterID)
	if err != nil {
		return Readiness{}, err
	}
	client, err := s.client(ctx, cluster)
	if err != nil {
		return Readiness{}, err
	}
	facts := readinessFacts{Addons: map[string]AddonStatus{}}
	addons := make([]AddonStatus, len(Addons))
	var services, classes, issuers, daemonsets, nodes, namespaces list
	var classesErr, issuersErr error
	fetches := []func(){
		func() {
			_ = client.Do(ctx, Request{Path: "/api/v1/services", Query: url.Values{"limit": {"2000"}}}, &services)
		},
		func() {
			classesErr = client.Do(ctx, Request{Path: "/apis/storage.k8s.io/v1/storageclasses"}, &classes)
		},
		func() {
			issuersErr = client.Do(ctx, Request{Path: "/apis/cert-manager.io/v1/clusterissuers"}, &issuers)
		},
		func() {
			_ = client.Do(ctx, Request{Path: "/apis/apps/v1/namespaces/kube-system/daemonsets"}, &daemonsets)
		},
		func() { _ = client.Do(ctx, Request{Path: "/api/v1/nodes"}, &nodes) },
		func() { _ = client.Do(ctx, Request{Path: "/api/v1/namespaces"}, &namespaces) },
		func() {
			facts.Monitoring, _ = s.Store.monitorConfig(ctx, clusterID)
			if facts.Monitoring.Mode != "" {
				if facts.Monitoring.Mode == "external" {
					client.AllowPrometheus(facts.Monitoring.Namespace + "/" + facts.Monitoring.Service + ":" + itoa(facts.Monitoring.Port))
				}
				var info map[string]any
				facts.PromReachable = client.Do(ctx, Request{Path: promPath(facts.Monitoring, "api/v1/status/buildinfo")}, &info) == nil
			}
		},
		func() {
			var group map[string]any
			facts.MetricsAPI = client.Do(ctx, Request{Path: "/apis/metrics.k8s.io/v1beta1"}, &group) == nil
		},
		func() { facts.Registry = s.registryStatus(ctx, client) },
		func() {
			var secrets list
			if client.Do(ctx, Request{Path: "/api/v1/secrets", Query: url.Values{"labelSelector": {RegistryLabel + "=true"}, "limit": {"500"}}}, &secrets) == nil {
				facts.PushCredentials = len(secrets.Items)
			}
		},
	}
	for index, addon := range Addons {
		fetches = append(fetches, func() { addons[index] = s.addonStatus(ctx, client, clusterID, addon) })
	}
	if cluster.Mode == "agent" && cluster.HostID != "" && s.Exec != nil && user.Role == RoleAdmin {
		fetches = append(fetches, func() {
			if panel := s.panelNginx(ctx, user, cluster); panel != nil && panel.Installed {
				facts.PanelNginx = true
			}
		})
	}
	if user.Role == RoleAdmin {
		fetches = append(fetches, func() { facts.Builder = s.builder(ctx, user, cluster, s.Store.buildSettings(ctx, clusterID)) })
	}
	concurrently(fetches...)
	for _, status := range addons {
		facts.Addons[status.ID] = status
	}
	facts.Controllers = controllersOf(services.Items)
	for _, item := range services.Items {
		if str(item, "spec", "type") != "LoadBalancer" {
			continue
		}
		if len(lbAddresses(item)) > 0 {
			facts.LBWithAddress++
		} else {
			facts.LBPending++
		}
	}
	facts.ClassesRead = classesErr == nil
	for _, item := range classes.Items {
		facts.Classes = append(facts.Classes, StorageClass{Name: str(item, "metadata", "name"), Provisioner: str(item, "provisioner"),
			Default: str(item, "metadata", "annotations", "storageclass.kubernetes.io/is-default-class") == "true"})
	}
	facts.IssuersRead = issuersErr == nil
	for _, item := range issuers.Items {
		issuer := IssuerStatus{Name: str(item, "metadata", "name")}
		for _, entry := range anyList(dig(item, "status", "conditions")) {
			condition, _ := entry.(map[string]any)
			if str(condition, "type") == "Ready" {
				issuer.Ready, issuer.Message = str(condition, "status") == "True", str(condition, "message")
			}
		}
		facts.Issuers = append(facts.Issuers, issuer)
	}
	for _, item := range daemonsets.Items {
		if strings.HasPrefix(str(item, "metadata", "name"), "svclb-") {
			facts.ServiceLB = true
		}
	}
	for _, item := range nodes.Items {
		if provider := str(item, "spec", "providerID"); provider != "" && !strings.HasPrefix(provider, "k3s://") && !strings.HasPrefix(provider, "kind://") {
			facts.Cloud = true
		}
	}
	for _, item := range namespaces.Items {
		name := str(item, "metadata", "name")
		switch {
		case name == "metallb-system":
			facts.MetalLB = true
		case strings.Contains(name, "loki"), strings.Contains(name, "victoria-logs"), strings.Contains(name, "victorialogs"), strings.Contains(name, "elastic"), strings.Contains(name, "opensearch"):
			facts.LogStack = name
		}
	}
	// K3s ServiceLB pods live in kube-system as svclb-* DaemonSets created
	// per LoadBalancer service; with none yet, the K3s platform still has it
	// unless it was disabled, which shows as a pending service.
	if !facts.ServiceLB && cluster.Platform == "K3s" && facts.LBPending == 0 && !facts.MetalLB {
		facts.ServiceLB = true
	}
	out := Readiness{Items: judgeReadiness(facts), CheckedAt: s.now()}
	for _, item := range out.Items {
		if item.Optional {
			continue
		}
		out.Required++
		if item.State == ReadyState {
			out.Ready++
		}
	}
	return out, nil
}

// ReadyIssuer is the panel's certificate issuer when it is ready ("" when
// the cluster has none), for blueprints that ask for a certificate.
func (s *Service) ReadyIssuer(ctx context.Context, user hosts.User, clusterID string) string {
	cluster, err := s.Cluster(ctx, user, clusterID)
	if err != nil {
		return ""
	}
	client, err := s.client(ctx, cluster)
	if err != nil {
		return ""
	}
	var issuer map[string]any
	if client.Do(ctx, Request{Path: "/apis/cert-manager.io/v1/clusterissuers/" + IssuerName}, &issuer) != nil {
		return ""
	}
	for _, entry := range anyList(dig(issuer, "status", "conditions")) {
		condition, _ := entry.(map[string]any)
		if str(condition, "type") == "Ready" && str(condition, "status") == "True" {
			return IssuerName
		}
	}
	return ""
}
