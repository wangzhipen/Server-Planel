package k8s

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

func TestDetectTemplateMatchesTheShellDetection(t *testing.T) {
	cases := map[string][]string{
		"dockerfile": {"Dockerfile", "package.json"},
		"node":       {"package.json", "index.html"},
		"go":         {"go.mod", "main.go"},
		"java":       {"pom.xml"},
		"python":     {"requirements.txt"},
		"static":     {"index.html", "style.css"},
		"":           {"README.md"},
	}
	for want, files := range cases {
		if got := DetectTemplate(files); got != want {
			t.Fatalf("%v: got %q want %q", files, got, want)
		}
	}
	// Every marker file of the Go detection is in the shell detection.
	for _, file := range []string{"package.json", "go.mod", "pom.xml", "build.gradle", "gradlew", "requirements.txt", "pyproject.toml", "manage.py", "app.py", "main.py", "index.html"} {
		if !strings.Contains(detectScript, "-f "+file+" ]") {
			t.Fatalf("shell detection misses %s", file)
		}
	}
	for _, name := range TemplateNames() {
		if _, ok := TemplatePorts[name]; !ok || !strings.Contains(BuildTemplates[name], "{hub}") {
			t.Fatalf("template %s has no port or does not use the mirror", name)
		}
	}
}

func TestValidateSourceRefusesShellAndFlagInjection(t *testing.T) {
	good := BuildSource{Name: "shop", Repo: "https://github.com/acme/shop.git", Ref: "main", Template: "auto", Push: "incluster"}
	if err := validateSource(good); err != nil {
		t.Fatal(err)
	}
	bad := []func(*BuildSource){
		func(s *BuildSource) { s.Repo = "https://github.com/acme/shop.git; rm -rf /" },
		func(s *BuildSource) { s.Repo = "file:///etc" },
		func(s *BuildSource) { s.Ref = "--upload-pack=touch /tmp/x" },
		func(s *BuildSource) { s.Ref = "main$(id)" },
		func(s *BuildSource) { s.Context = "../.." },
		func(s *BuildSource) { s.Dockerfile = "a b" },
		func(s *BuildSource) { s.Template = "ruby" },
		func(s *BuildSource) { s.Push = "secret:default" },
		func(s *BuildSource) { s.Push = "secret:default/reg"; s.Image = "Registry.example.com/App" },
		func(s *BuildSource) { s.Name = "Shop_1" },
		func(s *BuildSource) {
			s.Target = &BuildTarget{Namespace: "default", Kind: "pods", Name: "web", Container: "web"}
		},
	}
	for index, mutate := range bad {
		source := good
		mutate(&source)
		if err := validateSource(source); !errors.Is(err, ErrInvalid) {
			t.Fatalf("case %d accepted: %+v", index, source)
		}
	}
}

func TestBuildJobIsRootlessAndLimited(t *testing.T) {
	source := BuildSource{Name: "shop", Repo: "https://github.com/acme/shop.git", Ref: "main", Template: "auto", Push: "incluster"}
	build := Build{ID: "abc123", StartedAt: time.Date(2026, 11, 17, 8, 0, 0, 0, time.UTC)}
	push, pull := pushName(source, imageTag(build))
	if !strings.HasPrefix(push, "${HOST_IP}:30500/shop:20261117-080000-abc123") || pull != "localhost:30500/shop:20261117-080000-abc123" {
		t.Fatalf("push=%s pull=%s", push, pull)
	}
	objects := buildObjects(build, source, BuildSettings{}.normalized(), push, "", "sp-git-abc123")
	job := objects[1]
	if str(job, "metadata", "namespace") != BuildNamespace || intOf(dig(job, "spec", "activeDeadlineSeconds"), 0) != 1800 || intOf(dig(job, "spec", "backoffLimit"), 9) != 0 {
		t.Fatalf("job spec: %v", job["spec"])
	}
	container := anyList(dig(job, "spec", "template", "spec", "containers"))[0].(map[string]any)
	security := container["securityContext"].(map[string]any)
	if security["privileged"] != false || security["runAsUser"] != 1000 || security["capabilities"] != nil {
		t.Fatalf("builder must be rootless and unprivileged: %v", security)
	}
	if !strings.Contains(str(container, "image"), "buildkit") || !strings.Contains(str(container, "image"), "rootless") {
		t.Fatalf("builder image %s", str(container, "image"))
	}
	if str(container, "resources", "limits", "cpu") != "2" || str(container, "resources", "limits", "memory") != "2Gi" {
		t.Fatalf("limits: %v", container["resources"])
	}
	script := strings.Join(toStrings(container["command"]), " ")
	if !strings.Contains(script, "registry.insecure=true") || !strings.Contains(script, "buildctl-daemonless.sh") {
		t.Fatalf("build script: %s", script)
	}
	clone := anyList(dig(job, "spec", "template", "spec", "initContainers"))[0].(map[string]any)
	cloneScript := strings.Join(toStrings(clone["command"]), " ")
	if !strings.Contains(cloneScript, "GIT_TOKEN") || !strings.Contains(cloneScript, "oauth2:***@") || !strings.Contains(cloneScript, "'main'") {
		t.Fatalf("clone script: %s", cloneScript)
	}
	if len(anyList(clone["env"])) != 1 {
		t.Fatalf("token env: %v", clone["env"])
	}
	if _, _, _, err := locate(job); err != nil {
		t.Fatal(err)
	}
}

func toStrings(value any) []string {
	out := []string{}
	for _, item := range anyList(value) {
		text, _ := item.(string)
		out = append(out, text)
	}
	return out
}

func TestBuildLogReading(t *testing.T) {
	markers := buildMarkers("── clone ──\nSP_COMMIT=0123abc\nSP_TEMPLATE=node\n── build ──\n#5 DONE\nSP_DIGEST=sha256:feed\n")
	if markers["SP_COMMIT"] != "0123abc" || markers["SP_TEMPLATE"] != "node" || markers["SP_DIGEST"] != "sha256:feed" {
		t.Fatalf("markers=%v", markers)
	}
	if !usernsRefused("[rootlesskit:parent] error: failed to setup UID/GID map: newuidmap 23 [0 1000 1]: operation not permitted") {
		t.Fatal("a userns refusal must be recognised")
	}
	if usernsRefused("ERROR: failed to solve: process \"/bin/sh -c npm ci\" did not complete successfully: exit code: 1") {
		t.Fatal("an ordinary build failure is not a userns refusal")
	}
	for output, want := range map[string]string{
		"max_user_namespaces=0\n":                                            "unsupported",
		"max_user_namespaces=63000\nunprivileged_userns_clone=0\n":           "unsupported",
		"max_user_namespaces=63000\napparmor_restrict_unprivileged_userns=1": "limited",
		"max_user_namespaces=63000\nunprivileged_userns_clone=1\n":           "ready",
		"": "unknown",
	} {
		if got, _ := usernsVerdict(output); got != want {
			t.Fatalf("%q: %s want %s", output, got, want)
		}
	}
}

func TestBuildRunsPushesAndUpdatesTheWorkload(t *testing.T) {
	service, api, _ := newTestService(t)
	api.memory = newMemoryStore()
	previous, previousPoll := newBuildID, BuildPoll
	newBuildID = func() string { return "b1b2b3" }
	BuildPoll = 20 * time.Millisecond
	t.Cleanup(func() { newBuildID, BuildPoll = previous, previousPoll })
	admin := hosts.User{ID: "u-admin", Role: RoleAdmin}
	member := hosts.User{ID: "u-m", Role: RoleMember}
	ctx := context.Background()

	input := BuildSourceInput{BuildSource: BuildSource{Name: "shop", Repo: "https://github.com/acme/shop.git", Push: "incluster",
		Target: &BuildTarget{Namespace: "default", Kind: "deployments", Name: "web", Container: "web"}}, GitToken: "ghp_secret"}
	if _, _, err := service.SaveBuildSource(ctx, member, "c1", input); !errors.Is(err, ErrDenied) {
		t.Fatalf("members may not build: %v", err)
	}
	source, secret, err := service.SaveBuildSource(ctx, admin, "c1", input)
	if err != nil || secret == "" || source.SealedSecret != "" || source.SealedToken != "" || !source.HasToken || source.Ref != "main" || source.Template != "auto" {
		t.Fatalf("source=%+v secret=%q err=%v", source, secret, err)
	}
	// The pod and its log, as the cluster would have them.
	podPath := "/api/v1/namespaces/" + BuildNamespace + "/pods/sp-build-b1b2b3-x"
	api.memory.objects[podPath] = map[string]any{"apiVersion": "v1", "kind": "Pod", "metadata": map[string]any{"name": "sp-build-b1b2b3-x", "namespace": BuildNamespace, "labels": map[string]any{BuildLabel: "b1b2b3"}}}
	api.memory.logs[podPath] = "SP_COMMIT=0123abc\nSP_TEMPLATE=node\nSP_DIGEST=sha256:feed\n"

	build, err := service.StartBuild(ctx, admin, "c1", source.ID, "manual")
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for !build.Finished() && time.Now().Before(deadline) {
		time.Sleep(30 * time.Millisecond)
		build, _ = service.Store.build(ctx, build.ID)
	}
	if build.State != BuildSucceeded || build.Commit != "0123abc" || build.Template != "node" || build.Deployed != "default/web" || !strings.HasPrefix(build.Image, "localhost:30500/shop:") {
		t.Fatalf("build=%+v", build)
	}
	if log := service.Store.buildLog(ctx, build.LogKey); !strings.Contains(log, "SP_DIGEST=sha256:feed") {
		t.Fatalf("log=%q", log)
	}
	// The token went into a temporary Secret that is gone again, and the
	// finished job was removed.
	if api.memory.get("/api/v1/namespaces/"+BuildNamespace+"/secrets/sp-git-b1b2b3") != nil {
		t.Fatal("the token secret must be removed after the build")
	}
	if api.memory.get("/apis/batch/v1/namespaces/"+BuildNamespace+"/jobs/sp-build-b1b2b3") != nil {
		t.Fatal("the finished job must be removed")
	}
	api.mu.Lock()
	applied := api.applied
	api.mu.Unlock()
	if len(applied) == 0 || !strings.Contains(str(anyList(dig(applied[len(applied)-1], "spec", "template", "spec", "containers"))[0].(map[string]any), "image"), "localhost:30500/shop:") {
		t.Fatalf("the workload image was not updated: %v", applied)
	}
	view, err := service.Builds(ctx, admin, "c1")
	if err != nil || len(view.Builds) != 1 || len(view.Sources) != 1 || view.Settings.Concurrency != 1 || view.Registry.State != "missing" {
		t.Fatalf("view=%+v err=%v", view, err)
	}
	lines := []string{}
	if err := service.BuildLog(ctx, admin, "c1", build.ID, func(line string) bool { lines = append(lines, line); return true }); err != nil || !strings.Contains(strings.Join(lines, "\n"), "SP_COMMIT=0123abc") {
		t.Fatalf("lines=%v err=%v", lines, err)
	}
}

func TestBuildWebhookChecksTheSignatureAndBranch(t *testing.T) {
	service, api, _ := newTestService(t)
	api.memory = newMemoryStore()
	previousPoll := BuildPoll
	BuildPoll = 20 * time.Millisecond
	t.Cleanup(func() { BuildPoll = previousPoll })
	admin := hosts.User{ID: "u-admin", Role: RoleAdmin}
	source, secret, err := service.SaveBuildSource(context.Background(), admin, "c1", BuildSourceInput{BuildSource: BuildSource{Name: "shop", Repo: "https://github.com/acme/shop.git", Ref: "release", Push: "incluster"}})
	if err != nil {
		t.Fatal(err)
	}
	sign := func(body string) func(string) string {
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write([]byte(body))
		signature := "sha256=" + hex.EncodeToString(mac.Sum(nil))
		return func(name string) string {
			switch name {
			case "X-Hub-Signature-256":
				return signature
			case "X-GitHub-Event":
				return "push"
			}
			return ""
		}
	}
	body := `{"ref":"refs/heads/release"}`
	if _, _, err := service.BuildWebhook(context.Background(), source.ID, sign("tampered"), []byte(body)); !errors.Is(err, ErrDenied) {
		t.Fatalf("bad signature: %v", err)
	}
	if _, _, err := service.BuildWebhook(context.Background(), "bs-nope", sign(body), []byte(body)); !errors.Is(err, ErrDenied) {
		t.Fatalf("unknown source: %v", err)
	}
	other := `{"ref":"refs/heads/main"}`
	if _, started, err := service.BuildWebhook(context.Background(), source.ID, sign(other), []byte(other)); err != nil || started {
		t.Fatalf("other branch started=%v err=%v", started, err)
	}
	build, started, err := service.BuildWebhook(context.Background(), source.ID, sign(body), []byte(body))
	if err != nil || !started || build.Trigger != "webhook" {
		t.Fatalf("build=%+v started=%v err=%v", build, started, err)
	}
	// Let the task finish (no pod: it fails on the missing log, or succeeds
	// on the fake job) before the test service closes.
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if current, _ := service.Store.build(context.Background(), build.ID); current.Finished() {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
}

func TestBuildSettingsAreBounded(t *testing.T) {
	settings := BuildSettings{Concurrency: 9, TimeoutMinutes: 999}.normalized()
	if settings.Concurrency != 4 || settings.TimeoutMinutes != 180 || settings.CPU != "2" || settings.Memory != "2Gi" {
		t.Fatalf("settings=%+v", settings)
	}
	if quantityOK("2; rm") || !quantityOK("1500m") || !quantityOK("4Gi") {
		t.Fatal("quantity check")
	}
}

func TestJudgeReadiness(t *testing.T) {
	ready := readinessFacts{
		Addons:      map[string]AddonStatus{"traefik": {Addon: Addon{ID: "traefik", Name: "Traefik"}, State: "ready"}, "cert-manager": {Addon: Addon{ID: "cert-manager", Name: "cert-manager"}, State: "ready"}},
		Controllers: []IngressController{{Name: "traefik", Namespace: "traefik", Class: "traefik"}},
		Issuers:     []IssuerStatus{{Name: IssuerName, Ready: true}},
		ClassesRead: true, Classes: []StorageClass{{Name: "local-path", Default: true}},
		ServiceLB: true, Monitoring: MonitorConfig{Mode: "deployed"}, PromReachable: true,
		Registry: RegistryStatus{State: "missing"},
	}
	items := judgeReadiness(ready)
	if len(items) != 7 {
		t.Fatalf("items=%d", len(items))
	}
	for _, item := range items {
		if !item.Optional && item.State != ReadyState {
			t.Fatalf("%s: %s %s", item.ID, item.State, item.DetailZh)
		}
		if item.State != ReadyState && item.Fix == nil && item.ID != "logs" {
			t.Fatalf("%s has no fix", item.ID)
		}
	}
	empty := judgeReadiness(readinessFacts{Addons: map[string]AddonStatus{}, ClassesRead: true})
	states := map[string]string{}
	for _, item := range empty {
		states[item.ID] = item.State
	}
	want := map[string]string{"ingress": MissingState, "certificates": MissingState, "storage": MissingState, "loadBalancer": MissingState, "metrics": MissingState, "logs": MissingState, "registry": MissingState}
	for id, state := range want {
		if states[id] != state {
			t.Fatalf("%s: %s want %s", id, states[id], state)
		}
	}
	if empty[0].Fix == nil || empty[0].Fix.Addon != "traefik" || !empty[0].Fix.Admin {
		t.Fatalf("ingress fix: %+v", empty[0].Fix)
	}
	broken := ready
	broken.Classes = []StorageClass{{Name: "a"}, {Name: "b"}}
	broken.Issuers = []IssuerStatus{{Name: IssuerName, Message: "ACME account not registered"}}
	broken.Monitoring, broken.PromReachable = MonitorConfig{Mode: "external"}, false
	broken.LBPending, broken.ServiceLB = 1, false
	broken.Registry = RegistryStatus{State: "broken", Problem: "镜像拉取失败"}
	broken.Builder = Builder{State: "unsupported", Reason: "user.max_user_namespaces=0"}
	states = map[string]string{}
	details := map[string]string{}
	for _, item := range judgeReadiness(broken) {
		states[item.ID], details[item.ID] = item.State, item.DetailZh
	}
	for _, id := range []string{"certificates", "storage", "loadBalancer", "metrics", "registry"} {
		if states[id] != BrokenState {
			t.Fatalf("%s: %s", id, states[id])
		}
	}
	if !strings.Contains(details["registry"], "集群外构建") || !strings.Contains(details["certificates"], "ACME") {
		t.Fatalf("details=%v", details)
	}
	// The panel's Nginx stands in for a load balancer and for certificates.
	panel := judgeReadiness(readinessFacts{Addons: map[string]AddonStatus{}, ClassesRead: true, PanelNginx: true})
	if panel[1].State != ReadyState || panel[3].State != ReadyState {
		t.Fatalf("panel nginx: %+v %+v", panel[1], panel[3])
	}
}

func TestReadinessReadsTheCluster(t *testing.T) {
	service, api, _ := newTestService(t)
	api.memory = newMemoryStore()
	api.memory.objects["/apis/storage.k8s.io/v1/storageclasses/local-path"] = map[string]any{"metadata": map[string]any{"name": "local-path", "annotations": map[string]any{"storageclass.kubernetes.io/is-default-class": "true"}}, "provisioner": "rancher.io/local-path"}
	api.memory.objects["/api/v1/namespaces/kube-system/services/traefik"] = map[string]any{"metadata": map[string]any{"name": "traefik", "namespace": "kube-system", "labels": map[string]any{"app.kubernetes.io/name": "traefik"}}, "spec": map[string]any{"type": "LoadBalancer"}, "status": map[string]any{"loadBalancer": map[string]any{"ingress": []any{map[string]any{"ip": "10.0.0.5"}}}}}
	readiness, err := service.Readiness(context.Background(), hosts.User{ID: "u-ro", Role: RoleReadOnly}, "c1")
	if err != nil {
		t.Fatal(err)
	}
	states := map[string]string{}
	for _, item := range readiness.Items {
		states[item.ID] = item.State
	}
	if states["ingress"] != ReadyState || states["storage"] != ReadyState || states["loadBalancer"] != ReadyState || states["metrics"] != MissingState || readiness.Required != 5 || readiness.Ready != 3 {
		t.Fatalf("readiness=%+v", readiness)
	}
}
