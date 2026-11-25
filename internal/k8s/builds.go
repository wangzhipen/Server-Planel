package k8s

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/gitdeploy"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// Code to image (design KA2): clone → Dockerfile or a built-in template →
// BuildKit rootless Job in server-panel-build → push → update the workload
// image through the pipeline. Builds are for administrators: the job runs
// in the panel's own namespace and pushes with stored credentials.

var newBuildID = func() string {
	buffer := make([]byte, 6)
	_, _ = rand.Read(buffer)
	return hex.EncodeToString(buffer)
}

func newWebhookSecret() string {
	buffer := make([]byte, 24)
	_, _ = rand.Read(buffer)
	return hex.EncodeToString(buffer)
}

// BuildSourceInput creates or changes a build source. GitToken "" keeps the
// stored token; ClearToken removes it.
type BuildSourceInput struct {
	BuildSource
	GitToken   string `json:"gitToken,omitempty"`
	ClearToken bool   `json:"clearToken,omitempty"`
}

// Builder is whether the cluster's nodes can run rootless BuildKit.
type Builder struct {
	// State: ready | limited | unsupported | unknown.
	State  string `json:"state"`
	Reason string `json:"reason,omitempty"`
}

// BuildsView is the build page.
type BuildsView struct {
	Sources  []BuildSource  `json:"sources"`
	Builds   []Build        `json:"builds"`
	Settings BuildSettings  `json:"settings"`
	Builder  Builder        `json:"builder"`
	Registry RegistryStatus `json:"registry"`
	// Templates are the built-in Dockerfiles by name, with their ports.
	Templates map[string]int `json:"templates"`
}

func (s *Service) adminCluster(ctx context.Context, user hosts.User, clusterID string) (Cluster, *Client, error) {
	if user.Role != RoleAdmin {
		return Cluster{}, nil, ErrDenied
	}
	cluster, err := s.Cluster(ctx, user, clusterID)
	if err != nil {
		return Cluster{}, nil, err
	}
	client, err := s.client(ctx, cluster)
	return cluster, client, err
}

// Builds reads the sources, the recent builds, the limits and what the
// cluster offers for building.
func (s *Service) Builds(ctx context.Context, user hosts.User, clusterID string) (BuildsView, error) {
	cluster, client, err := s.adminCluster(ctx, user, clusterID)
	if err != nil {
		return BuildsView{}, err
	}
	view := BuildsView{Sources: []BuildSource{}, Templates: TemplatePorts}
	sources, err := s.Store.buildSources(ctx, clusterID)
	if err != nil {
		return BuildsView{}, err
	}
	for _, source := range sources {
		view.Sources = append(view.Sources, source.view())
	}
	if view.Builds, err = s.Store.builds(ctx, clusterID, 50); err != nil {
		return BuildsView{}, err
	}
	view.Settings = s.Store.buildSettings(ctx, clusterID)
	concurrently(
		func() { view.Builder = s.builder(ctx, user, cluster, view.Settings) },
		func() { view.Registry = s.registryStatus(ctx, client) },
	)
	return view, nil
}

// builder asks the node (through the Agent) whether unprivileged user
// namespaces are allowed; a build that failed for that reason is remembered.
func (s *Service) builder(ctx context.Context, user hosts.User, cluster Cluster, settings BuildSettings) Builder {
	if settings.Unsupported {
		return Builder{State: "unsupported", Reason: settings.Reason}
	}
	if cluster.Mode != "agent" || cluster.HostID == "" || s.Exec == nil {
		return Builder{State: "unknown"}
	}
	probe, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	result, err := s.Exec.Run(probe, user, cluster.HostID, usernsProbe, 12*time.Second)
	if err != nil {
		return Builder{State: "unknown"}
	}
	state, reason := usernsVerdict(result.Output)
	return Builder{State: state, Reason: reason}
}

// SaveBuildSource creates (empty ID) or changes a source. A new source gets
// its webhook secret, returned once.
func (s *Service) SaveBuildSource(ctx context.Context, user hosts.User, clusterID string, input BuildSourceInput) (BuildSource, string, error) {
	cluster, _, err := s.adminCluster(ctx, user, clusterID)
	if err != nil {
		return BuildSource{}, "", err
	}
	source := input.BuildSource
	source.Repo, source.Ref, source.Image = strings.TrimSpace(source.Repo), strings.TrimSpace(source.Ref), strings.TrimSpace(source.Image)
	source.Context, source.Dockerfile = strings.Trim(strings.TrimSpace(source.Context), "/"), strings.TrimSpace(source.Dockerfile)
	if source.Ref == "" {
		source.Ref = "main"
	}
	if source.Template == "" {
		source.Template = "auto"
	}
	if err := validateSource(source); err != nil {
		return BuildSource{}, "", err
	}
	now := s.now()
	secret := ""
	if source.ID == "" {
		source.ID, source.ClusterID, source.CreatedBy, source.CreatedAt = "bs"+newBuildID(), cluster.ID, user.ID, now
		secret = newWebhookSecret()
		if source.SealedSecret, err = s.Seal(secret); err != nil {
			return BuildSource{}, "", err
		}
		source.SealedToken = ""
	} else {
		stored, err := s.Store.buildSource(ctx, source.ID)
		if err != nil || stored.ClusterID != cluster.ID {
			return BuildSource{}, "", notFoundf("build source not found")
		}
		source.ClusterID, source.CreatedBy, source.CreatedAt = stored.ClusterID, stored.CreatedBy, stored.CreatedAt
		source.SealedSecret, source.SealedToken = stored.SealedSecret, stored.SealedToken
	}
	if input.ClearToken {
		source.SealedToken = ""
	}
	if token := strings.TrimSpace(input.GitToken); token != "" {
		if len(token) > 512 || strings.ContainsAny(token, " \t\r\n'\"`$\\@#/") {
			return BuildSource{}, "", fmt.Errorf("%w: the access token has characters a token never has", ErrInvalid)
		}
		if source.SealedToken, err = s.Seal(token); err != nil {
			return BuildSource{}, "", err
		}
	}
	source.UpdatedAt = now
	if err := s.Store.saveBuildSource(ctx, source); err != nil {
		return BuildSource{}, "", err
	}
	s.audit(ctx, user, "k8s.build.source", cluster, "success", source.Name+" "+source.Repo)
	return source.view(), secret, nil
}

// DeleteBuildSource removes a source; its builds stay in the history.
func (s *Service) DeleteBuildSource(ctx context.Context, user hosts.User, clusterID, id string) error {
	cluster, _, err := s.adminCluster(ctx, user, clusterID)
	if err != nil {
		return err
	}
	source, err := s.Store.buildSource(ctx, id)
	if err != nil || source.ClusterID != cluster.ID {
		return notFoundf("build source not found")
	}
	if err := s.Store.deleteBuildSource(ctx, id); err != nil {
		return err
	}
	s.audit(ctx, user, "k8s.build.source.delete", cluster, "success", source.Name)
	return nil
}

// RotateBuildSecret gives a source a new webhook secret (shown once).
func (s *Service) RotateBuildSecret(ctx context.Context, user hosts.User, clusterID, id string) (string, error) {
	cluster, _, err := s.adminCluster(ctx, user, clusterID)
	if err != nil {
		return "", err
	}
	source, err := s.Store.buildSource(ctx, id)
	if err != nil || source.ClusterID != cluster.ID {
		return "", notFoundf("build source not found")
	}
	secret := newWebhookSecret()
	if source.SealedSecret, err = s.Seal(secret); err != nil {
		return "", err
	}
	source.UpdatedAt = s.now()
	if err := s.Store.saveBuildSource(ctx, source); err != nil {
		return "", err
	}
	s.audit(ctx, user, "k8s.build.secret", cluster, "success", source.Name)
	return secret, nil
}

// SaveBuildSettings changes a cluster's build limits.
func (s *Service) SaveBuildSettings(ctx context.Context, user hosts.User, clusterID string, settings BuildSettings) (BuildSettings, error) {
	cluster, _, err := s.adminCluster(ctx, user, clusterID)
	if err != nil {
		return BuildSettings{}, err
	}
	if settings.CPU != "" && !quantityOK(settings.CPU) || settings.Memory != "" && !quantityOK(settings.Memory) {
		return BuildSettings{}, fmt.Errorf("%w: CPU or memory is not a Kubernetes quantity", ErrInvalid)
	}
	stored := s.Store.buildSettings(ctx, clusterID)
	// "Unsupported" is learned from a build; saving the limits clears it so
	// the next build tries again (after the kernel setting was changed).
	settings.Unsupported, settings.Reason = false, ""
	if stored.Unsupported && !settings.Unsupported {
		s.audit(ctx, user, "k8s.build.settings", cluster, "success", "cleared the unsupported mark")
	}
	if err := s.Store.saveBuildSettings(ctx, clusterID, settings); err != nil {
		return BuildSettings{}, err
	}
	s.audit(ctx, user, "k8s.build.settings", cluster, "success", fmt.Sprintf("concurrency %d, cpu %s, memory %s, %d min", settings.normalized().Concurrency, settings.normalized().CPU, settings.normalized().Memory, settings.normalized().TimeoutMinutes))
	return s.Store.buildSettings(ctx, clusterID), nil
}

// StartBuild queues a build of a source.
func (s *Service) StartBuild(ctx context.Context, user hosts.User, clusterID, sourceID, trigger string) (Build, error) {
	cluster, _, err := s.adminCluster(ctx, user, clusterID)
	if err != nil {
		return Build{}, err
	}
	source, err := s.Store.buildSource(ctx, sourceID)
	if err != nil || source.ClusterID != cluster.ID {
		return Build{}, notFoundf("build source not found")
	}
	settings := s.Store.buildSettings(ctx, clusterID)
	if settings.Unsupported {
		return Build{}, fmt.Errorf("%w: the nodes cannot run rootless BuildKit (%s); build outside the cluster and let the webhook or the image action update the workload", ErrNotReady, settings.Reason)
	}
	build := Build{ID: newBuildID(), ClusterID: cluster.ID, SourceID: source.ID, Repo: source.Repo, Ref: source.Ref, State: BuildQueued, Trigger: trigger, UserID: user.ID, StartedAt: s.now()}
	build.LogKey = "build/" + build.ID
	if err := s.Store.saveBuild(ctx, build); err != nil {
		return Build{}, err
	}
	task, err := s.startTask(ctx, user, cluster, "build", "构建 "+source.Name+" #"+build.ID, buildParams{Build: build.ID}, false)
	if err != nil {
		build.State, build.Error, build.FinishedAt = BuildFailed, err.Error(), s.now()
		_ = s.Store.saveBuild(ctx, build)
		return Build{}, err
	}
	// The task may already be saving a newer state (image, commit): only add
	// the task ID, atomically, so nothing the task wrote is lost.
	_ = s.Store.setBuildTaskID(ctx, build.ID, task.ID)
	if current, err := s.Store.build(ctx, build.ID); err == nil {
		build = current
	}
	build.TaskID = task.ID
	return build, nil
}

// CancelBuild stops a queued or running build.
func (s *Service) CancelBuild(ctx context.Context, user hosts.User, clusterID, buildID string) (Build, error) {
	cluster, _, err := s.adminCluster(ctx, user, clusterID)
	if err != nil {
		return Build{}, err
	}
	build, err := s.Store.build(ctx, buildID)
	if err != nil || build.ClusterID != cluster.ID {
		return Build{}, notFoundf("build not found")
	}
	if build.Finished() || build.TaskID == "" {
		return build, fmt.Errorf("%w: the build has finished", ErrInvalid)
	}
	if _, err := s.TaskAction(ctx, user, clusterID, build.TaskID, "cancel"); err != nil {
		return build, err
	}
	return s.Store.build(ctx, buildID)
}

// BuildWebhook checks a push notification for a source (the gitdeploy
// signature check) and queues a build when it is for the source's branch.
// It acts as the administrator who created the source.
func (s *Service) BuildWebhook(ctx context.Context, sourceID string, header func(string) string, body []byte) (Build, bool, error) {
	source, err := s.Store.buildSource(ctx, sourceID)
	if err != nil {
		return Build{}, false, ErrDenied
	}
	secret, err := s.Open(source.SealedSecret)
	if err != nil || !gitdeploy.VerifySignature(secret, header, body) {
		return Build{}, false, ErrDenied
	}
	for _, name := range []string{"X-GitHub-Event", "X-Gitea-Event", "X-Gogs-Event", "X-Gitlab-Event", "X-Gitee-Event"} {
		if event := strings.ToLower(header(name)); event != "" && event != "push" && event != "push hook" {
			return Build{}, false, nil
		}
	}
	var push struct {
		Ref string `json:"ref"`
	}
	if json.Unmarshal(body, &push) == nil && push.Ref != "" && push.Ref != "refs/heads/"+source.Ref {
		return Build{}, false, nil
	}
	role := RoleAdmin
	if s.UserRole != nil {
		role = s.UserRole(ctx, source.CreatedBy)
	}
	if role != RoleAdmin {
		return Build{}, false, fmt.Errorf("%w: the administrator who set up this build is no longer one", ErrDenied)
	}
	build, err := s.StartBuild(ctx, hosts.User{ID: source.CreatedBy, Role: role}, source.ClusterID, source.ID, "webhook")
	return build, err == nil, err
}

// ---- the task -------------------------------------------------------------

type buildParams struct {
	Build string `json:"build"`
}

type buildTask struct{ params buildParams }

func init() {
	runners["build"] = func(data json.RawMessage) (taskRunner, error) {
		var params buildParams
		if err := json.Unmarshal(data, &params); err != nil || params.Build == "" {
			return nil, ErrInvalid
		}
		return &buildTask{params: params}, nil
	}
}

func (b *buildTask) steps() []string {
	return []string{"等待构建名额，准备构建环境", "克隆代码并构建镜像（BuildKit 无根模式）", "更新工作负载镜像"}
}

// Everything before the workload update is undone on failure (the job and
// its temporary secrets are removed); the update itself goes forward.
func (b *buildTask) pointOfNoReturn() int { return 2 }

// buildSlots serializes taking a build slot.
var buildSlots sync.Mutex

// BuildPoll is how often a build checks its job (tests make it short).
var BuildPoll = 3 * time.Second

func (b *buildTask) load(ctx context.Context, t *taskContext) (Build, BuildSource, error) {
	build, err := t.service.Store.build(ctx, b.params.Build)
	if err != nil {
		return Build{}, BuildSource{}, err
	}
	source, err := t.service.Store.buildSource(ctx, build.SourceID)
	if err != nil {
		return build, BuildSource{}, fmt.Errorf("构建源已删除")
	}
	return build, source, nil
}

func (b *buildTask) run(ctx context.Context, t *taskContext, step int) error {
	build, source, err := b.load(ctx, t)
	if err != nil {
		return err
	}
	// Every save the task makes carries its own ID, so a save here never
	// drops the one StartBuild recorded.
	build.TaskID = t.task.ID
	switch step {
	case 0:
		return b.prepare(ctx, t, build, source)
	case 1:
		return b.runJob(ctx, t, build, source)
	default:
		return b.deploy(ctx, t, build, source)
	}
}

func (b *buildTask) prepare(ctx context.Context, t *taskContext, build Build, source BuildSource) error {
	settings := t.service.Store.buildSettings(ctx, build.ClusterID)
	waiting := false
	for {
		buildSlots.Lock()
		running, _ := t.service.Store.builds(ctx, build.ClusterID, 0, BuildRunning)
		busy := 0
		for _, other := range running {
			if other.ID != build.ID {
				busy++
			}
		}
		if busy < settings.Concurrency {
			build.State = BuildRunning
			err := t.service.Store.saveBuild(ctx, build)
			buildSlots.Unlock()
			if err != nil {
				return err
			}
			break
		}
		buildSlots.Unlock()
		if !waiting {
			waiting = true
			t.logf("同时构建上限 %d，排队等待", settings.Concurrency)
		}
		if t.cancelled() {
			return fmt.Errorf("已取消")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(BuildPoll):
		}
	}
	if _, err := applyObject(ctx, t.client, nil, buildNamespaceObject(), false, true); err != nil {
		return fmt.Errorf("创建命名空间 %s：%w", BuildNamespace, translate(err))
	}
	if strings.HasPrefix(source.Push, "secret:") {
		namespace, name, _ := strings.Cut(strings.TrimPrefix(source.Push, "secret:"), "/")
		var secret map[string]any
		// Read as the administrator who started the build.
		if err := t.client.Do(ctx, Request{Path: "/api/v1/namespaces/" + namespace + "/secrets/" + name, As: t.as}, &secret); err != nil {
			return fmt.Errorf("读取仓库凭据 %s/%s：%w", namespace, name, translate(err))
		}
		config := str(secret, "data", ".dockerconfigjson")
		if config == "" {
			return fmt.Errorf("仓库凭据 %s/%s 不是镜像仓库凭据（dockerconfigjson）", namespace, name)
		}
		copy := map[string]any{
			"apiVersion": "v1", "kind": "Secret", "type": "kubernetes.io/dockerconfigjson",
			"metadata": map[string]any{"name": "sp-push-" + build.ID, "namespace": BuildNamespace, "labels": map[string]any{"app.kubernetes.io/managed-by": "server-panel", BuildLabel: build.ID}},
			"data":     map[string]any{".dockerconfigjson": config},
		}
		if _, err := applyObject(ctx, t.client, nil, copy, false, true); err != nil {
			return fmt.Errorf("写入推送凭据：%w", translate(err))
		}
		t.task.Data["pushSecret"] = "sp-push-" + build.ID
	}
	if source.SealedToken != "" {
		token, err := t.service.Open(source.SealedToken)
		if err != nil {
			return fmt.Errorf("读取访问令牌：%w", err)
		}
		secret := map[string]any{
			"apiVersion": "v1", "kind": "Secret", "type": "Opaque",
			"metadata":   map[string]any{"name": "sp-git-" + build.ID, "namespace": BuildNamespace, "labels": map[string]any{"app.kubernetes.io/managed-by": "server-panel", BuildLabel: build.ID}},
			"stringData": map[string]any{"token": token},
		}
		if _, err := applyObject(ctx, t.client, nil, secret, false, true); err != nil {
			return fmt.Errorf("写入访问令牌：%w", translate(err))
		}
		t.task.Data["tokenSecret"] = "sp-git-" + build.ID
	}
	t.logf("构建环境就绪（命名空间 %s，CPU %s，内存 %s，最长 %d 分钟）", BuildNamespace, settings.CPU, settings.Memory, settings.TimeoutMinutes)
	return nil
}

func (b *buildTask) runJob(ctx context.Context, t *taskContext, build Build, source BuildSource) error {
	settings := t.service.Store.buildSettings(ctx, build.ClusterID)
	defer b.cleanSecrets(context.Background(), t, build)
	push, pull := pushName(source, imageTag(build))
	build.Image = pull
	_ = t.service.Store.saveBuild(ctx, build)
	jobPath := "/apis/batch/v1/namespaces/" + BuildNamespace + "/jobs/sp-build-" + build.ID
	var existing map[string]any
	if t.client.Do(ctx, Request{Path: jobPath}, &existing) != nil {
		for _, object := range buildObjects(build, source, settings, push, t.task.Data["pushSecret"], t.task.Data["tokenSecret"]) {
			if _, err := applyObject(ctx, t.client, nil, object, false, true); err != nil {
				return fmt.Errorf("创建构建任务：%w", translate(err))
			}
		}
		t.logf("已创建构建任务 sp-build-%s，镜像 %s", build.ID, pull)
	}
	deadline := time.Now().Add(time.Duration(settings.TimeoutMinutes)*time.Minute + 5*time.Minute)
	var pulling time.Time
	outcome := ""
	for outcome == "" {
		if t.cancelled() {
			return fmt.Errorf("已取消")
		}
		var job map[string]any
		if err := t.client.Do(ctx, Request{Path: jobPath}, &job); err == nil {
			switch {
			case intOf(dig(job, "status", "succeeded"), 0) > 0:
				outcome = "succeeded"
			case intOf(dig(job, "status", "failed"), 0) > 0:
				outcome = "failed"
			}
			for _, entry := range anyList(dig(job, "status", "conditions")) {
				condition, _ := entry.(map[string]any)
				if str(condition, "type") == "Failed" && str(condition, "status") == "True" {
					outcome = "failed"
					if str(condition, "reason") == "DeadlineExceeded" {
						outcome = "timeout"
					}
				}
			}
		}
		if outcome == "" {
			if image := b.stuckImage(ctx, t, build); image != "" {
				if pulling.IsZero() {
					pulling = time.Now()
				} else if time.Since(pulling) > 3*time.Minute {
					outcome = "pull:" + image
				}
			} else {
				pulling = time.Time{}
			}
		}
		if outcome == "" && time.Now().After(deadline) {
			outcome = "timeout"
		}
		if outcome != "" {
			break
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(BuildPoll):
		}
	}
	log := b.collectLog(ctx, t, build)
	_ = t.service.Store.saveBuildLog(context.Background(), build.LogKey, log)
	markers := buildMarkers(log)
	build.Commit, build.Template, build.Digest = markers["SP_COMMIT"], markers["SP_TEMPLATE"], markers["SP_DIGEST"]
	_ = t.service.Store.saveBuild(ctx, build)
	switch {
	case outcome == "succeeded":
		t.logf("镜像已推送：%s %s", build.Image, build.Digest)
		// The finished job goes; its log is stored with the build.
		_ = t.client.Do(ctx, Request{Method: "DELETE", Path: jobPath, Query: url.Values{"propagationPolicy": {"Background"}}}, nil)
		return nil
	case outcome == "timeout":
		return fmt.Errorf("构建超过 %d 分钟，已停止", settings.TimeoutMinutes)
	case strings.HasPrefix(outcome, "pull:"):
		return fmt.Errorf("节点拉不到构建镜像 %s；检查节点网络或在构建设置里改用直连", strings.TrimPrefix(outcome, "pull:"))
	case usernsRefused(log):
		settings.Unsupported, settings.Reason = true, "BuildKit 无根模式需要用户命名空间，节点内核没有开放"
		_ = t.service.Store.saveBuildSettings(context.Background(), build.ClusterID, settings)
		t.task.Data["unsupported"] = "1"
		return fmt.Errorf("节点不支持 BuildKit 无根模式（用户命名空间未开放）：请在集群外构建镜像，再用 Webhook 或“改镜像”更新负载；面板不会提权构建")
	default:
		return fmt.Errorf("构建失败：%s", lastLines(log, 3))
	}
}

// stuckImage names an image the build pod cannot pull.
func (b *buildTask) stuckImage(ctx context.Context, t *taskContext, build Build) string {
	var pods list
	if t.client.Do(ctx, Request{Path: "/api/v1/namespaces/" + BuildNamespace + "/pods", Query: url.Values{"labelSelector": {BuildLabel + "=" + build.ID}}}, &pods) != nil {
		return ""
	}
	for _, pod := range pods.Items {
		for _, entry := range append(anyList(dig(pod, "status", "initContainerStatuses")), anyList(dig(pod, "status", "containerStatuses"))...) {
			status, _ := entry.(map[string]any)
			if reason := str(status, "state", "waiting", "reason"); reason == "ImagePullBackOff" || reason == "ErrImagePull" {
				return str(status, "image")
			}
		}
	}
	return ""
}

func (b *buildTask) buildPod(ctx context.Context, client *Client, build Build) map[string]any {
	var pods list
	if client.Do(ctx, Request{Path: "/api/v1/namespaces/" + BuildNamespace + "/pods", Query: url.Values{"labelSelector": {BuildLabel + "=" + build.ID}}}, &pods) != nil || len(pods.Items) == 0 {
		return nil
	}
	return pods.Items[len(pods.Items)-1]
}

// collectLog reads the clone and build containers' logs.
func (b *buildTask) collectLog(ctx context.Context, t *taskContext, build Build) string {
	pod := b.buildPod(ctx, t.client, build)
	if pod == nil {
		return "（没有找到构建 Pod 的日志）"
	}
	var out strings.Builder
	for _, container := range []string{"clone", "build"} {
		body, err := t.client.Stream(ctx, Request{Path: "/api/v1/namespaces/" + BuildNamespace + "/pods/" + str(pod, "metadata", "name") + "/log", Query: url.Values{"container": {container}, "limitBytes": {fmt.Sprint(buildLogLimit)}}})
		if err != nil {
			continue
		}
		data, _ := io.ReadAll(io.LimitReader(body, buildLogLimit))
		body.Close()
		out.WriteString("── " + container + " ──\n")
		out.Write(data)
		if len(data) > 0 && data[len(data)-1] != '\n' {
			out.WriteByte('\n')
		}
	}
	return out.String()
}

func (b *buildTask) cleanSecrets(ctx context.Context, t *taskContext, build Build) {
	for _, key := range []string{"pushSecret", "tokenSecret"} {
		if name := t.task.Data[key]; name != "" {
			_ = t.client.Do(ctx, Request{Method: "DELETE", Path: "/api/v1/namespaces/" + BuildNamespace + "/secrets/" + name}, nil)
		}
	}
}

func (b *buildTask) deploy(ctx context.Context, t *taskContext, build Build, source BuildSource) error {
	if source.Target == nil {
		t.logf("没有指定要更新的负载，镜像已就绪：%s", build.Image)
		return nil
	}
	target := *source.Target
	image := build.Image
	if build.Digest != "" && source.Push != "incluster" {
		// Pin the exact image that was built.
		image += "@" + build.Digest
	}
	input := ActionInput{Target: Target{Resource: target.Kind, Namespace: target.Namespace, Name: target.Name}, Action: "image", Container: target.Container, Image: image, Preview: true}
	preview, err := t.service.Act(ctx, t.user, build.ClusterID, input)
	if err != nil {
		return fmt.Errorf("更新 %s/%s 的镜像：%w", target.Namespace, target.Name, err)
	}
	if preview.Plan == nil || preview.Plan.Blocked || len(preview.Plan.Decision.Confirmations) > 0 {
		return fmt.Errorf("更新 %s/%s 需要人工确认（%s），镜像已推送，请在负载页用“改镜像”完成", target.Namespace, target.Name, blockedOrConfirm(preview.Plan))
	}
	input.Preview, input.Digest = false, preview.Plan.Digest
	if _, err := t.service.Act(ctx, t.user, build.ClusterID, input); err != nil {
		return fmt.Errorf("更新 %s/%s 的镜像：%w", target.Namespace, target.Name, err)
	}
	build.Deployed = target.Namespace + "/" + target.Name
	_ = t.service.Store.saveBuild(ctx, build)
	t.logf("已更新 %s %s/%s 的容器 %s 为 %s", strings.TrimSuffix(target.Kind, "s"), target.Namespace, target.Name, target.Container, image)
	t.service.audit(ctx, t.user, "k8s.build.deploy", t.cluster, "success", build.Deployed+" "+image)
	return nil
}

func blockedOrConfirm(plan *Plan) string {
	if plan == nil {
		return "无法预览"
	}
	if plan.Blocked {
		return blockedReason(*plan)
	}
	codes := []string{}
	for _, item := range plan.Decision.Confirmations {
		codes = append(codes, item.Zh)
	}
	return strings.Join(codes, "；")
}

func (b *buildTask) rollback(ctx context.Context, t *taskContext) error {
	build, err := t.service.Store.build(ctx, b.params.Build)
	if err != nil {
		return nil
	}
	b.cleanSecrets(ctx, t, build)
	_ = t.client.Do(ctx, Request{Method: "DELETE", Path: "/apis/batch/v1/namespaces/" + BuildNamespace + "/jobs/sp-build-" + build.ID, Query: url.Values{"propagationPolicy": {"Background"}}}, nil)
	return nil
}

// buildTaskSaved moves a build to its task's final state.
func (s *Service) buildTaskSaved(task Task) {
	if task.Kind != "build" || task.State == "running" {
		return
	}
	var params buildParams
	if json.Unmarshal(task.Params, &params) != nil {
		return
	}
	ctx := context.Background()
	build, err := s.Store.build(ctx, params.Build)
	if err != nil || build.Finished() {
		return
	}
	switch task.State {
	case "succeeded":
		build.State = BuildSucceeded
	case "cancelled":
		build.State = BuildCancelled
	default:
		build.State = BuildFailed
		if task.Data["unsupported"] == "1" {
			build.State = BuildUnsupported
		}
		if task.Cancel {
			build.State = BuildCancelled
		}
	}
	build.Error, build.FinishedAt, build.TaskID = task.Error, s.now(), task.ID
	_ = s.Store.saveBuild(ctx, build)
}

// BuildLog sends a build's log line by line: the stored log of a finished
// build, or the live containers of a running one (then the stored log).
func (s *Service) BuildLog(ctx context.Context, user hosts.User, clusterID, buildID string, emit func(string) bool) error {
	_, client, err := s.adminCluster(ctx, user, clusterID)
	if err != nil {
		return err
	}
	build, err := s.Store.build(ctx, buildID)
	if err != nil || build.ClusterID != clusterID {
		return notFoundf("build not found")
	}
	sendText := func(text string) bool {
		for _, line := range strings.Split(strings.TrimRight(text, "\n"), "\n") {
			if !emit(line) {
				return false
			}
		}
		return true
	}
	if build.Finished() {
		sendText(nonEmpty(s.Store.buildLog(ctx, build.LogKey), "（没有日志）"))
		return nil
	}
	if build.State == BuildQueued && !emit("排队中，等待构建名额… / Queued: waiting for a build slot…") {
		return nil
	}
	streamed := map[string]bool{}
	runner := &buildTask{}
	waiting := false
	for {
		build, err = s.Store.build(ctx, buildID)
		if err != nil {
			return nil
		}
		pod := runner.buildPod(ctx, client, build)
		if pod == nil && !waiting && build.State == BuildRunning {
			waiting = true
			if !emit("等待构建 Pod 启动… / Waiting for the build pod to start…") {
				return nil
			}
		}
		if pod != nil {
			for _, container := range []string{"clone", "build"} {
				if streamed[container] || !containerStarted(pod, container) {
					continue
				}
				streamed[container] = true
				if !emit("── " + container + " ──") {
					return nil
				}
				body, err := client.Stream(ctx, Request{Path: "/api/v1/namespaces/" + BuildNamespace + "/pods/" + str(pod, "metadata", "name") + "/log", Query: url.Values{"container": {container}, "follow": {"true"}}})
				if err != nil {
					continue
				}
				scanner := bufio.NewScanner(body)
				scanner.Buffer(make([]byte, 64<<10), 256<<10)
				for scanner.Scan() {
					if !emit(scanner.Text()) {
						body.Close()
						return nil
					}
				}
				body.Close()
			}
		}
		if build.Finished() {
			if !streamed["build"] {
				sendText(s.Store.buildLog(ctx, build.LogKey))
			}
			emit("— " + build.State + " —")
			return nil
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(BuildPoll):
		}
	}
}

func containerStarted(pod map[string]any, name string) bool {
	for _, entry := range append(anyList(dig(pod, "status", "initContainerStatuses")), anyList(dig(pod, "status", "containerStatuses"))...) {
		status, _ := entry.(map[string]any)
		if str(status, "name") != name {
			continue
		}
		state, _ := status["state"].(map[string]any)
		_, running := state["running"]
		_, terminated := state["terminated"]
		return running || terminated
	}
	return false
}

