package k8s

import (
	"bytes"
	"compress/gzip"
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// The add-on manifests are the official static releases, embedded so an
// install does not depend on reaching GitHub from the panel or the cluster.
//
//go:embed addons/*.yaml.gz
var addonFiles embed.FS

// Addon is a cluster component the panel can install for the network step.
type Addon struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Version   string `json:"version"`
	Namespace string `json:"namespace"`
	Zh        string `json:"zh"`
	En        string `json:"en"`
	file      string
}

var Addons = []Addon{
	// Traefik first: ingress-nginx is no longer maintained upstream.
	{ID: "traefik", Name: "Traefik", Version: "v3.1.6", Namespace: "traefik", file: "addons/traefik-v3.1.6.yaml.gz",
		Zh: "推荐。Traefik Ingress 控制器，按域名把请求转给服务（节点端口方式，可由面板 Nginx 转发）", En: "Recommended. Traefik ingress controller routing requests by domain (node ports; the panel's Nginx can forward to it)"},
	{ID: "ingress-nginx", Name: "ingress-nginx", Version: "v1.11.3", Namespace: "ingress-nginx", file: "addons/ingress-nginx-v1.11.3.yaml.gz",
		Zh: "已停止维护（上游 2026 年 3 月起不再更新），新集群请用 Traefik；仅为已在用它的集群保留", En: "No longer maintained (upstream stopped in March 2026); use Traefik for new clusters. Kept for clusters already using it"},
	{ID: "cert-manager", Name: "cert-manager", Version: "v1.15.3", Namespace: "cert-manager", file: "addons/cert-manager-v1.15.3.yaml.gz",
		Zh: "在集群里自动申请和续期 HTTPS 证书（Let's Encrypt）", En: "Issues and renews HTTPS certificates inside the cluster (Let's Encrypt)"},
}

// AddonLabel marks every object the panel installed for an add-on;
// AddonVersionLabel records which version.
const (
	AddonLabel        = "server-panel.io/addon"
	AddonVersionLabel = "server-panel.io/addon-version"
)

// IssuerName is the ClusterIssuer the panel creates with cert-manager.
const IssuerName = "sp-letsencrypt"

func addonByID(id string) (Addon, bool) {
	for _, addon := range Addons {
		if addon.ID == id {
			return addon, true
		}
	}
	return Addon{}, false
}

// addonObjects reads an add-on's manifest, labels its objects and points
// its images at the given mirror (see imageMirrors).
func addonObjects(addon Addon, mirror int) ([]map[string]any, error) {
	compressed, err := addonFiles.ReadFile(addon.file)
	if err != nil {
		return nil, err
	}
	reader, err := gzip.NewReader(bytes.NewReader(compressed))
	if err != nil {
		return nil, err
	}
	text, err := io.ReadAll(reader)
	if err != nil {
		return nil, err
	}
	objects, err := ParseYAML(string(text))
	if err != nil {
		return nil, err
	}
	for _, object := range objects {
		metadata, _ := object["metadata"].(map[string]any)
		if metadata == nil {
			metadata = map[string]any{}
			object["metadata"] = metadata
		}
		labels, _ := metadata["labels"].(map[string]any)
		if labels == nil {
			labels = map[string]any{}
			metadata["labels"] = labels
		}
		labels[AddonLabel] = addon.ID
		labels[AddonVersionLabel] = addon.Version
		for _, spec := range podSpecs(object) {
			for _, key := range []string{"containers", "initContainers"} {
				for _, entry := range anyList(spec[key]) {
					if container, ok := entry.(map[string]any); ok {
						image, _ := container["image"].(string)
						container["image"] = mirrorImage(image, mirror)
					}
				}
			}
		}
	}
	return objects, nil
}

// mirrorImage moves an image from its registry to the mirror-th mirror of
// that registry (the last entry is the registry itself).
func mirrorImage(image string, mirror int) string {
	for registry, mirrors := range imageMirrors {
		if path, ok := strings.CutPrefix(image, registry+"/"); ok {
			if mirror >= len(mirrors) {
				mirror = len(mirrors) - 1
			}
			return mirrors[mirror] + "/" + path
		}
	}
	return image
}

func addonMirrors(addon Addon) int {
	most := 1
	objects, _ := addonObjects(addon, 0)
	for _, object := range objects {
		for _, spec := range podSpecs(object) {
			for _, entry := range anyList(spec["containers"]) {
				container, _ := entry.(map[string]any)
				image, _ := container["image"].(string)
				for _, mirrors := range imageMirrors {
					for _, mirror := range mirrors {
						if strings.HasPrefix(image, mirror+"/") && len(mirrors) > most {
							most = len(mirrors)
						}
					}
				}
			}
		}
	}
	return most
}

// AddonStatus is what the cluster says about one add-on.
type AddonStatus struct {
	Addon
	// State: missing | installing | ready | degraded | foreign (installed,
	// but not by the panel: it can be used but not removed here).
	State string `json:"state"`
	Ready string `json:"ready,omitempty"` // "2/3" deployments ready
	Task  string `json:"task,omitempty"`  // running install/remove task
	// Installed is the version in the cluster; Upgradable when the panel
	// ships a newer one (Version) for an add-on it installed.
	Installed  string `json:"installed,omitempty"`
	Upgradable bool   `json:"upgradable,omitempty"`
}

// installedAddonVersion reads the version label, or for installs older than
// the label, the tag of the add-on's first deployment image.
func installedAddonVersion(namespace map[string]any, deployments []map[string]any) string {
	if version := str(namespace, "metadata", "labels", AddonVersionLabel); version != "" {
		return version
	}
	for _, item := range deployments {
		for _, entry := range anyList(dig(item, "spec", "template", "spec", "containers")) {
			container, _ := entry.(map[string]any)
			image, _ := container["image"].(string)
			if at := strings.Index(image, "@"); at >= 0 {
				image = image[:at]
			}
			if colon := strings.LastIndex(image, ":"); colon > strings.LastIndex(image, "/") {
				tag := image[colon+1:]
				if !strings.HasPrefix(tag, "v") {
					tag = "v" + tag
				}
				return tag
			}
		}
	}
	return ""
}

// olderVersion reports whether version a ("v1.2.3") is below b.
func olderVersion(a, b string) bool {
	parse := func(value string) []int {
		parts := strings.FieldsFunc(strings.TrimPrefix(value, "v"), func(r rune) bool { return r == '.' || r == '-' || r == '+' })
		numbers := []int{}
		for _, part := range parts {
			number, err := strconv.Atoi(part)
			if err != nil {
				break
			}
			numbers = append(numbers, number)
		}
		return numbers
	}
	left, right := parse(a), parse(b)
	for index := 0; index < max(len(left), len(right)); index++ {
		l, r := 0, 0
		if index < len(left) {
			l = left[index]
		}
		if index < len(right) {
			r = right[index]
		}
		if l != r {
			return l < r
		}
	}
	return false
}

func (s *Service) addonStatus(ctx context.Context, client *Client, clusterID string, addon Addon) AddonStatus {
	status := AddonStatus{Addon: addon, State: "missing"}
	for _, task := range mustTasks(s.Store.tasks(ctx, clusterID, "running")) {
		if task.Kind == "addon" && strings.Contains(task.Title, addon.Name) {
			status.Task, status.State = task.ID, "installing"
		}
	}
	var namespace map[string]any
	if client.Do(ctx, Request{Path: "/api/v1/namespaces/" + addon.Namespace}, &namespace) != nil {
		// K3s ships Traefik in kube-system: one is enough.
		if addon.ID == "traefik" && status.Task == "" {
			var services list
			if client.Do(ctx, Request{Path: "/api/v1/services", Query: url.Values{"labelSelector": {"app.kubernetes.io/name=traefik"}}}, &services) == nil && len(services.Items) > 0 {
				status.State = "foreign"
			}
		}
		return status
	}
	var deployments list
	if client.Do(ctx, Request{Path: "/apis/apps/v1/namespaces/" + addon.Namespace + "/deployments"}, &deployments) != nil || len(deployments.Items) == 0 {
		if status.Task == "" {
			status.State = "degraded"
		}
		return status
	}
	ready := 0
	for _, item := range deployments.Items {
		if intOf(dig(item, "status", "availableReplicas"), 0) >= max(1, intOf(dig(item, "spec", "replicas"), 1)) {
			ready++
		}
	}
	status.Ready = fmt.Sprintf("%d/%d", ready, len(deployments.Items))
	status.Installed = installedAddonVersion(namespace, deployments.Items)
	if status.Task != "" {
		return status
	}
	switch {
	case str(namespace, "metadata", "labels", AddonLabel) != addon.ID:
		status.State = "foreign"
	case ready == len(deployments.Items):
		status.State = "ready"
	default:
		status.State = "degraded"
	}
	status.Upgradable = status.State != "foreign" && status.Installed != "" && olderVersion(status.Installed, addon.Version)
	return status
}

// AddonParams starts an add-on install or removal.
type AddonParams struct {
	Addon  string `json:"addon"`
	Remove bool   `json:"remove,omitempty"`
	// Upgrade moves a panel-installed add-on to the version the panel ships.
	Upgrade bool `json:"upgrade,omitempty"`
	// Email is the ACME account contact for the cert-manager issuer.
	Email string `json:"email,omitempty"`
}

// StartAddon installs or removes an add-on as a task (administrators only:
// it writes cluster-wide objects).
func (s *Service) StartAddon(ctx context.Context, user hosts.User, clusterID string, params AddonParams) (Task, error) {
	if user.Role != RoleAdmin {
		return Task{}, ErrDenied
	}
	addon, ok := addonByID(params.Addon)
	if !ok {
		return Task{}, ErrInvalid
	}
	if params.Email != "" && !emailPattern.MatchString(params.Email) {
		return Task{}, fmt.Errorf("%w: invalid email", ErrInvalid)
	}
	cluster, err := s.Cluster(ctx, user, clusterID)
	if err != nil {
		return Task{}, err
	}
	client, err := s.client(ctx, cluster)
	if err != nil {
		return Task{}, err
	}
	status := s.addonStatus(ctx, client, clusterID, addon)
	if status.Task != "" {
		return Task{}, fmt.Errorf("%w: %s is already being changed", ErrInvalid, addon.Name)
	}
	title := "安装 " + addon.Name
	if params.Upgrade {
		if params.Remove || !status.Upgradable {
			return Task{}, fmt.Errorf("%w: %s has no newer version to upgrade to", ErrInvalid, addon.Name)
		}
		title = "升级 " + addon.Name + " " + status.Installed + " → " + addon.Version
		return s.startTask(ctx, user, cluster, "addon", title, params, false, "addon/"+addon.Name)
	}
	if params.Remove {
		if status.State == "foreign" {
			return Task{}, fmt.Errorf("%w: %s was not installed by the panel; remove it with the tool that installed it", ErrDenied, addon.Name)
		}
		if status.State == "missing" {
			return Task{}, ErrNotFound
		}
		title = "卸载 " + addon.Name
	} else if status.State == "foreign" {
		return Task{}, fmt.Errorf("%w: %s is already installed (not by the panel)", ErrInvalid, addon.Name)
	}
	return s.startTask(ctx, user, cluster, "addon", title, params, false, "addon/"+addon.Name)
}

type addonTask struct {
	params AddonParams
	addon  Addon
}

func init() {
	runners["addon"] = func(data json.RawMessage) (taskRunner, error) {
		var params AddonParams
		if err := json.Unmarshal(data, &params); err != nil {
			return nil, err
		}
		addon, ok := addonByID(params.Addon)
		if !ok {
			return nil, ErrInvalid
		}
		return &addonTask{params: params, addon: addon}, nil
	}
}

func (a *addonTask) steps() []string {
	if a.params.Remove {
		return []string{"删除 " + a.addon.Name + " 的全部对象"}
	}
	if a.params.Upgrade {
		return []string{"写入 " + a.addon.Name + " " + a.addon.Version + " 的对象（覆盖旧版本）", "等待新版本就绪（镜像拉取失败时自动换镜像源）"}
	}
	return []string{"写入 " + a.addon.Name + " " + a.addon.Version + " 的对象", "等待组件就绪（镜像拉取失败时自动换镜像源）", "收尾配置"}
}

// An install rolls back completely if it fails; a removal only goes forward,
// and so does an upgrade (the old version's manifest is not shipped any
// more): a failed upgrade stops and can be resumed.
func (a *addonTask) pointOfNoReturn() int {
	if a.params.Remove || a.params.Upgrade {
		return 0
	}
	return 3
}

func (a *addonTask) mirror(t *taskContext) int {
	mirror, _ := strconv.Atoi(t.task.Data["mirror"])
	return mirror
}

func (a *addonTask) run(ctx context.Context, t *taskContext, step int) error {
	if a.params.Remove {
		return a.remove(ctx, t)
	}
	switch step {
	case 0:
		return a.apply(ctx, t)
	case 1:
		return a.waitReady(ctx, t)
	default:
		if a.addon.ID == "cert-manager" && !a.params.Upgrade {
			return a.createIssuer(ctx, t)
		}
		return nil
	}
}

func (a *addonTask) apply(ctx context.Context, t *taskContext) error {
	objects, err := addonObjects(a.addon, a.mirror(t))
	if err != nil {
		return err
	}
	for _, object := range objects {
		if _, err := applyObject(ctx, t.client, t.as, object, false, true); err != nil {
			return fmt.Errorf("%s %s: %w", str(object, "kind"), str(object, "metadata", "name"), translate(err))
		}
	}
	t.logf("已写入 %d 个对象（镜像源 %s）", len(objects), mirrorName(a.mirror(t)))
	t.service.audit(ctx, t.user, "k8s.addon.install", t.cluster, "success", a.addon.Name+" "+a.addon.Version)
	return nil
}

func mirrorName(mirror int) string {
	names := []string{}
	for _, mirrors := range imageMirrors {
		if mirror < len(mirrors) {
			names = append(names, mirrors[mirror])
		} else {
			names = append(names, mirrors[len(mirrors)-1])
		}
	}
	return strings.Join(names, ", ")
}

// waitReady waits for every deployment and job of the add-on; an image
// that cannot be pulled for a minute moves the whole add-on to the next
// mirror.
func (a *addonTask) waitReady(ctx context.Context, t *taskContext) error {
	namespace := a.addon.Namespace
	stuck := time.Time{}
	return waitFor(ctx, 15*time.Minute, func() (bool, error) {
		var pods list
		if err := t.client.Do(ctx, Request{Path: "/api/v1/namespaces/" + namespace + "/pods", As: t.as}, &pods); err != nil {
			return false, nil
		}
		pulling := false
		for _, pod := range pods.Items {
			for _, entry := range append(anyList(dig(pod, "status", "initContainerStatuses")), anyList(dig(pod, "status", "containerStatuses"))...) {
				status, _ := entry.(map[string]any)
				if reason := str(status, "state", "waiting", "reason"); reason == "ImagePullBackOff" || reason == "ErrImagePull" {
					pulling = true
				}
			}
		}
		if pulling {
			if stuck.IsZero() {
				stuck = time.Now()
			} else if time.Since(stuck) > time.Minute {
				next := a.mirror(t) + 1
				if next >= addonMirrors(a.addon) {
					return false, fmt.Errorf("所有镜像源都拉不到 %s 的镜像，请检查节点的网络", a.addon.Name)
				}
				t.task.Data["mirror"] = strconv.Itoa(next)
				t.logf("镜像拉取失败，改用镜像源 %s", mirrorName(next))
				// Job templates cannot change: remove the jobs first.
				var jobs list
				if t.client.Do(ctx, Request{Path: "/apis/batch/v1/namespaces/" + namespace + "/jobs", As: t.as}, &jobs) == nil {
					for _, job := range jobs.Items {
						_ = t.client.Do(ctx, Request{Method: "DELETE", Path: "/apis/batch/v1/namespaces/" + namespace + "/jobs/" + str(job, "metadata", "name"), Query: url.Values{"propagationPolicy": {"Background"}}, As: t.as}, nil)
					}
				}
				if err := a.apply(ctx, t); err != nil {
					return false, err
				}
				stuck = time.Time{}
			}
		} else {
			stuck = time.Time{}
		}
		var deployments list
		if err := t.client.Do(ctx, Request{Path: "/apis/apps/v1/namespaces/" + namespace + "/deployments", As: t.as}, &deployments); err != nil || len(deployments.Items) == 0 {
			return false, nil
		}
		for _, item := range deployments.Items {
			if intOf(dig(item, "status", "availableReplicas"), 0) < max(1, intOf(dig(item, "spec", "replicas"), 1)) {
				return false, nil
			}
		}
		var jobs list
		if t.client.Do(ctx, Request{Path: "/apis/batch/v1/namespaces/" + namespace + "/jobs", As: t.as}, &jobs) == nil {
			for _, job := range jobs.Items {
				if intOf(dig(job, "status", "succeeded"), 0) < 1 {
					return false, nil
				}
			}
		}
		return true, nil
	}, a.addon.Name+" 没有在 15 分钟内就绪")
}

// IssuerObject is the panel's Let's Encrypt issuer (HTTP-01 through the
// cluster's ingress controller).
func IssuerObject(email, ingressClass string) map[string]any {
	solver := map[string]any{}
	if ingressClass != "" {
		solver["ingressClassName"] = ingressClass
	}
	acme := map[string]any{
		"server":              "https://acme-v02.api.letsencrypt.org/directory",
		"privateKeySecretRef": map[string]any{"name": IssuerName + "-account"},
		"solvers":             []any{map[string]any{"http01": map[string]any{"ingress": solver}}},
	}
	if email != "" {
		acme["email"] = email
	}
	return map[string]any{
		"apiVersion": "cert-manager.io/v1", "kind": "ClusterIssuer",
		"metadata": map[string]any{"name": IssuerName, "labels": map[string]any{AddonLabel: "cert-manager"}},
		"spec":     map[string]any{"acme": acme},
	}
}

func defaultIngressClass(ctx context.Context, client *Client, as *Identity) string {
	var classes list
	if client.Do(ctx, Request{Path: "/apis/networking.k8s.io/v1/ingressclasses", As: as}, &classes) != nil || len(classes.Items) == 0 {
		return ""
	}
	for _, item := range classes.Items {
		if str(item, "metadata", "annotations", "ingressclass.kubernetes.io/is-default-class") == "true" {
			return str(item, "metadata", "name")
		}
	}
	return str(classes.Items[0], "metadata", "name")
}

func (a *addonTask) createIssuer(ctx context.Context, t *taskContext) error {
	issuer := IssuerObject(a.params.Email, defaultIngressClass(ctx, t.client, t.as))
	// The webhook may need a few more seconds after its pod is ready.
	return waitFor(ctx, 3*time.Minute, func() (bool, error) {
		if _, err := applyObject(ctx, t.client, t.as, issuer, false, true); err != nil {
			t.logf("等待证书组件接受签发方：%v", translate(err))
			return false, nil
		}
		t.logf("已创建证书签发方 %s（Let's Encrypt）", IssuerName)
		return true, nil
	}, "证书组件没有接受签发方")
}

func (a *addonTask) rollback(ctx context.Context, t *taskContext) error {
	if a.params.Upgrade {
		return nil
	}
	return a.remove(ctx, t)
}

// remove deletes the add-on's objects in reverse order; objects that are
// already gone are fine.
func (a *addonTask) remove(ctx context.Context, t *taskContext) error {
	objects, err := addonObjects(a.addon, 0)
	if err != nil {
		return err
	}
	if a.addon.ID == "cert-manager" {
		objects = append(objects, IssuerObject("", ""))
	}
	failed := 0
	for index := len(objects) - 1; index >= 0; index-- {
		object := objects[index]
		resource, namespace, name, err := locate(object)
		if err != nil {
			continue
		}
		err = t.client.Do(ctx, Request{Method: "DELETE", Path: resource.Path(namespace, name), Query: url.Values{"propagationPolicy": {"Background"}}, As: t.as}, nil)
		if err != nil && !IsStatus(err, 404) {
			failed++
			t.logf("删除 %s %s 失败：%v", resource.Kind, name, translate(err))
		}
	}
	if failed > 0 {
		return fmt.Errorf("%d 个对象没有删除", failed)
	}
	t.logf("已删除 %s", a.addon.Name)
	t.service.audit(ctx, t.user, "k8s.addon.remove", t.cluster, "success", a.addon.Name)
	return nil
}
