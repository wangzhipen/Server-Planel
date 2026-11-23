package k8s

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// BuildNamespace holds the panel's build jobs, their templates and the
// optional in-cluster registry.
const BuildNamespace = "server-panel-build"

// BuildLabel marks a build job (its value is the build ID).
const BuildLabel = "server-panel.io/build"

// The builder runs BuildKit rootless (design KA2: not Kaniko, which is no
// longer maintained). It needs user namespaces on the node and runs
// without privileges: no privileged flag, no added capabilities.
var (
	imageBuildKit = monitorImage{"docker.io", "moby/buildkit:v0.16.0-rootless"}
	imageGit      = monitorImage{"docker.io", "alpine/git:v2.45.2"}
)

// RegistryNodePort is where the optional in-cluster registry answers on
// every node; containerd pulls from localhost over plain HTTP.
const RegistryNodePort = 30500

// BuildTemplates are the Dockerfiles used when a repository has none. The
// base images come through the docker.io mirror unless the cluster pulls
// directly ({hub} is the prefix).
var BuildTemplates = map[string]string{
	"node": `FROM {hub}library/node:20-alpine
WORKDIR /app
COPY package*.json ./
RUN if [ -f package-lock.json ]; then npm ci --omit=dev; else npm install --omit=dev; fi
COPY . .
RUN if grep -q '"build"' package.json; then npm run build || true; fi
ENV NODE_ENV=production PORT=3000
EXPOSE 3000
CMD ["npm", "start"]
`,
	"python": `FROM {hub}library/python:3.12-slim
WORKDIR /app
ENV PYTHONDONTWRITEBYTECODE=1 PYTHONUNBUFFERED=1 PORT=8000
COPY . .
RUN if [ -f requirements.txt ]; then pip install --no-cache-dir -r requirements.txt; elif [ -f pyproject.toml ]; then pip install --no-cache-dir .; fi
EXPOSE 8000
CMD ["sh", "-c", "if [ -f main.py ]; then exec python main.py; elif [ -f manage.py ]; then exec python manage.py runserver 0.0.0.0:8000; else exec python app.py; fi"]
`,
	"go": `FROM {hub}library/golang:1.22-alpine AS build
WORKDIR /src
ENV CGO_ENABLED=0 GOPROXY=https://goproxy.cn,direct
COPY . .
RUN go build -o /out/server .
FROM {hub}library/alpine:3.20
COPY --from=build /out/server /app/server
EXPOSE 8080
CMD ["/app/server"]
`,
	"java": `FROM {hub}library/maven:3.9-eclipse-temurin-21 AS build
WORKDIR /src
COPY . .
RUN if [ -f pom.xml ]; then mvn -q -B -DskipTests package; elif [ -f gradlew ]; then sh gradlew -q build -x test; else echo "neither pom.xml nor gradlew found" && exit 1; fi \
 && cp "$(ls target/*.jar build/libs/*.jar 2>/dev/null | grep -v -e plain -e sources | head -n 1)" /app.jar
FROM {hub}library/eclipse-temurin:21-jre
COPY --from=build /app.jar /app/app.jar
EXPOSE 8080
CMD ["java", "-XX:MaxRAMPercentage=75", "-jar", "/app/app.jar"]
`,
	"static": `FROM {hub}library/nginx:1.27-alpine
COPY . /usr/share/nginx/html
EXPOSE 80
`,
}

// TemplatePorts is the port each template's image listens on.
var TemplatePorts = map[string]int{"node": 3000, "python": 8000, "go": 8080, "java": 8080, "static": 80, "dockerfile": 0}

// TemplateNames lists the templates in a fixed order.
func TemplateNames() []string {
	names := make([]string, 0, len(BuildTemplates))
	for name := range BuildTemplates {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// DetectTemplate picks a template from the repository's top-level files;
// it is the Go twin of the shell detection in the clone step (tests keep
// them in step).
func DetectTemplate(files []string) string {
	has := map[string]bool{}
	for _, file := range files {
		has[file] = true
	}
	switch {
	case has["Dockerfile"]:
		return "dockerfile"
	case has["package.json"]:
		return "node"
	case has["go.mod"]:
		return "go"
	case has["pom.xml"], has["build.gradle"], has["build.gradle.kts"], has["gradlew"]:
		return "java"
	case has["requirements.txt"], has["pyproject.toml"], has["manage.py"], has["app.py"], has["main.py"]:
		return "python"
	case has["index.html"]:
		return "static"
	}
	return ""
}

// detectScript is the shell version of DetectTemplate.
const detectScript = `if [ -f package.json ]; then T=node
elif [ -f go.mod ]; then T=go
elif [ -f pom.xml ] || [ -f build.gradle ] || [ -f build.gradle.kts ] || [ -f gradlew ]; then T=java
elif [ -f requirements.txt ] || [ -f pyproject.toml ] || [ -f manage.py ] || [ -f app.py ] || [ -f main.py ]; then T=python
elif [ -f index.html ]; then T=static
else T=; fi`

var (
	gitRepoPattern = regexp.MustCompile(`^(https://|http://)[A-Za-z0-9.-]+(:[0-9]{1,5})?/[A-Za-z0-9._~/-]+$|^git@[A-Za-z0-9.-]+:[A-Za-z0-9._~/-]+$`)
	gitRefPattern  = regexp.MustCompile(`^[A-Za-z0-9._/-]{1,200}$`)
	imageRepo      = regexp.MustCompile(`^[a-z0-9]([-a-z0-9.]*[a-z0-9])?(:[0-9]{1,5})?(/[a-z0-9]([-a-z0-9._]*[a-z0-9])?)+$|^[a-z0-9]([-a-z0-9._]*[a-z0-9])?(/[a-z0-9]([-a-z0-9._]*[a-z0-9])?)*$`)
	subPath        = regexp.MustCompile(`^[A-Za-z0-9._-]+(/[A-Za-z0-9._-]+)*$`)
)

// validateSource checks every field that reaches a shell or an object.
func validateSource(source BuildSource) error {
	problems := []string{}
	if !segment.MatchString(source.Name) || len(source.Name) > 63 || !dnsLabel.MatchString(source.Name) {
		problems = append(problems, "name")
	}
	if !gitRepoPattern.MatchString(source.Repo) || strings.Contains(source.Repo, "..") {
		problems = append(problems, "repo")
	}
	if !gitRefPattern.MatchString(source.Ref) || strings.Contains(source.Ref, "..") || strings.HasPrefix(source.Ref, "-") {
		problems = append(problems, "ref")
	}
	if source.Context != "" && (!subPath.MatchString(source.Context) || strings.Contains(source.Context, "..")) {
		problems = append(problems, "context")
	}
	if source.Dockerfile != "" && (!subPath.MatchString(source.Dockerfile) || strings.Contains(source.Dockerfile, "..")) {
		problems = append(problems, "dockerfile")
	}
	if source.Template != "auto" && BuildTemplates[source.Template] == "" {
		problems = append(problems, "template")
	}
	switch {
	case source.Push == "incluster":
		if source.Image != "" && !imageRepo.MatchString(source.Image) {
			problems = append(problems, "image")
		}
	case strings.HasPrefix(source.Push, "secret:"):
		namespace, name, ok := strings.Cut(strings.TrimPrefix(source.Push, "secret:"), "/")
		if !ok || !segment.MatchString(namespace) || !segment.MatchString(name) {
			problems = append(problems, "push")
		}
		if !imageRepo.MatchString(source.Image) || strings.Contains(source.Image, "@") {
			problems = append(problems, "image")
		}
	default:
		problems = append(problems, "push")
	}
	if target := source.Target; target != nil {
		switch target.Kind {
		case "deployments", "statefulsets", "daemonsets", "cronjobs":
		default:
			problems = append(problems, "target")
		}
		if !segment.MatchString(target.Namespace) || !segment.MatchString(target.Name) || !segment.MatchString(target.Container) {
			problems = append(problems, "target")
		}
	}
	if len(problems) > 0 {
		return fmt.Errorf("%w: build source fields not valid: %s", ErrInvalid, strings.Join(problems, ", "))
	}
	return nil
}

var dnsLabel = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`)

// pushName is the image a build pushes (inside the build pod) and pullName
// the one workloads use. The in-cluster registry is reached through the
// node's address while pushing and through localhost when pulling.
func pushName(source BuildSource, tag string) (push, pull string) {
	if source.Push == "incluster" {
		repo := source.Image
		if repo == "" {
			repo = source.Name
		}
		path := fmt.Sprintf(":%d/%s:%s", RegistryNodePort, repo, tag)
		return "${HOST_IP}" + path, "localhost" + path
	}
	return source.Image + ":" + tag, source.Image + ":" + tag
}


// cloneScript clones the repository at its ref, reports the commit and,
// without a Dockerfile, writes the template's.
func cloneScript(source BuildSource) string {
	dir := "/workspace/src"
	if source.Context != "" {
		dir += "/" + source.Context
	}
	dockerfile := nonEmpty(source.Dockerfile, "Dockerfile")
	template := source.Template
	if template == "" {
		template = "auto"
	}
	return strings.Join([]string{
		"set -eu",
		"export GIT_TERMINAL_PROMPT=0",
		`URL=` + shellQuote(source.Repo),
		// A token is handed over through the environment and never echoed.
		`if [ -n "${GIT_TOKEN:-}" ]; then case "$URL" in https://*) URL="https://oauth2:${GIT_TOKEN}@${URL#https://}";; esac; fi`,
		`echo "克隆 ` + source.Repo + ` (` + source.Ref + `)"`,
		`git clone --depth 1 --branch ` + shellQuote(source.Ref) + ` "$URL" /workspace/src 2>&1 | sed "s#oauth2:[^@]*@#oauth2:***@#g"`,
		`[ -d /workspace/src/.git ] || { echo "克隆失败"; exit 1; }`,
		`echo "SP_COMMIT=$(git -C /workspace/src rev-parse HEAD)"`,
		`chmod -R a+rwX /workspace/src`,
		`cd ` + shellQuote(dir),
		`if [ -f ` + shellQuote(dockerfile) + ` ]; then echo "SP_TEMPLATE=dockerfile"; exit 0; fi`,
		`T=` + shellQuote(template),
		`if [ "$T" = auto ]; then ` + strings.ReplaceAll(detectScript, "\n", "; ") + `; fi`,
		`if [ -z "$T" ] || [ ! -f "/templates/$T" ]; then echo "没有 Dockerfile，也认不出项目语言（Node / Python / Go / Java / 静态站点）；请在仓库里放一个 Dockerfile 或指定模板"; exit 1; fi`,
		`cp "/templates/$T" ` + shellQuote(dockerfile),
		`echo "SP_TEMPLATE=$T"`,
		`chmod a+r "$(pwd)/"* 2>/dev/null || true`,
	}, "\n")
}

// buildScript runs BuildKit without a daemon and reports the digest.
func buildScript(source BuildSource, push string, insecure bool) string {
	dir := "/workspace/src"
	if source.Context != "" {
		dir += "/" + source.Context
	}
	dockerfile := nonEmpty(source.Dockerfile, "Dockerfile")
	output := "type=image,name=" + push + ",push=true"
	if insecure {
		output += ",registry.insecure=true"
	}
	dockerDir, dockerName := dir, dockerfile
	if slash := strings.LastIndex(dockerfile, "/"); slash >= 0 {
		dockerDir, dockerName = dir+"/"+dockerfile[:slash], dockerfile[slash+1:]
	}
	return strings.Join([]string{
		"set -eu",
		`echo "构建并推送 ` + push + `"`,
		`buildctl-daemonless.sh build --progress=plain --frontend dockerfile.v0 --local context=` + shellQuote(dir) +
			` --local dockerfile=` + shellQuote(dockerDir) + ` --opt filename=` + shellQuote(dockerName) +
			` --output "` + output + `" --metadata-file /tmp/meta.json`,
		`echo "SP_DIGEST=$(grep -o '"containerimage.digest": *"[^"]*"' /tmp/meta.json | sed 's/.*"\(sha256:[^"]*\)"/\1/')"`,
	}, "\n")
}

// buildObjects are the Job (and the template ConfigMap it mounts).
func buildObjects(build Build, source BuildSource, settings BuildSettings, push, pushSecret, tokenSecret string) []map[string]any {
	mirror := 0
	if settings.Direct {
		mirror = 99
	}
	hub := mirrorHub(!settings.Direct)
	templates := map[string]any{}
	for name, text := range BuildTemplates {
		templates[name] = strings.ReplaceAll(text, "{hub}", hub)
	}
	labels := map[string]any{"app.kubernetes.io/managed-by": "server-panel", BuildLabel: build.ID}
	configMap := map[string]any{
		"apiVersion": "v1", "kind": "ConfigMap",
		"metadata": map[string]any{"name": "sp-build-templates", "namespace": BuildNamespace, "labels": map[string]any{"app.kubernetes.io/managed-by": "server-panel"}},
		"data":     templates,
	}
	cloneEnv := []any{}
	if tokenSecret != "" {
		cloneEnv = append(cloneEnv, map[string]any{"name": "GIT_TOKEN", "valueFrom": map[string]any{"secretKeyRef": map[string]any{"name": tokenSecret, "key": "token"}}})
	}
	volumes := []any{
		map[string]any{"name": "workspace", "emptyDir": map[string]any{}},
		map[string]any{"name": "templates", "configMap": map[string]any{"name": "sp-build-templates"}},
		map[string]any{"name": "buildkitd", "emptyDir": map[string]any{}},
	}
	buildMounts := []any{
		map[string]any{"name": "workspace", "mountPath": "/workspace"},
		map[string]any{"name": "buildkitd", "mountPath": "/home/user/.local/share/buildkit"},
	}
	buildEnv := []any{
		map[string]any{"name": "BUILDKITD_FLAGS", "value": "--oci-worker-no-process-sandbox"},
		map[string]any{"name": "HOST_IP", "valueFrom": map[string]any{"fieldRef": map[string]any{"fieldPath": "status.hostIP"}}},
	}
	if pushSecret != "" {
		volumes = append(volumes, map[string]any{"name": "docker-config", "secret": map[string]any{"secretName": pushSecret, "items": []any{map[string]any{"key": ".dockerconfigjson", "path": "config.json"}}}})
		buildMounts = append(buildMounts, map[string]any{"name": "docker-config", "mountPath": "/home/user/.docker", "readOnly": true})
		buildEnv = append(buildEnv, map[string]any{"name": "DOCKER_CONFIG", "value": "/home/user/.docker"})
	}
	unconfined := map[string]any{"type": "Unconfined"}
	job := map[string]any{
		"apiVersion": "batch/v1", "kind": "Job",
		"metadata": map[string]any{"name": "sp-build-" + build.ID, "namespace": BuildNamespace, "labels": labels},
		"spec": map[string]any{
			"backoffLimit":            0,
			"activeDeadlineSeconds":   settings.TimeoutMinutes * 60,
			"ttlSecondsAfterFinished": 3600,
			"template": map[string]any{
				"metadata": map[string]any{
					"labels": labels,
					// Kubernetes before 1.30 reads AppArmor from this annotation.
					"annotations": map[string]any{"container.apparmor.security.beta.kubernetes.io/build": "unconfined"},
				},
				"spec": map[string]any{
					"restartPolicy":                "Never",
					"automountServiceAccountToken": false,
					"enableServiceLinks":           false,
					"initContainers": []any{map[string]any{
						"name": "clone", "image": imageGit.at(mirror),
						"command":      []any{"sh", "-c", cloneScript(source)},
						"env":          cloneEnv,
						"volumeMounts": []any{map[string]any{"name": "workspace", "mountPath": "/workspace"}, map[string]any{"name": "templates", "mountPath": "/templates"}},
						"resources":    map[string]any{"limits": map[string]any{"cpu": "1", "memory": "512Mi"}, "requests": map[string]any{"cpu": "100m", "memory": "64Mi"}},
					}},
					"containers": []any{map[string]any{
						"name": "build", "image": imageBuildKit.at(mirror),
						"command":      []any{"sh", "-c", buildScript(source, push, source.Push == "incluster")},
						"env":          buildEnv,
						"volumeMounts": buildMounts,
						"resources":    map[string]any{"limits": map[string]any{"cpu": settings.CPU, "memory": settings.Memory}, "requests": map[string]any{"cpu": "250m", "memory": "256Mi"}},
						// Rootless: an ordinary user; seccomp and AppArmor are
						// relaxed only so the user namespace can be set up.
						"securityContext": map[string]any{
							"runAsUser": 1000, "runAsGroup": 1000, "privileged": false,
							"seccompProfile": unconfined, "appArmorProfile": unconfined,
						},
					}},
					"volumes": volumes,
				},
			},
		},
	}
	return []map[string]any{configMap, job}
}

// buildNamespaceObject is the build namespace.
func buildNamespaceObject() map[string]any {
	return map[string]any{
		"apiVersion": "v1", "kind": "Namespace",
		"metadata": map[string]any{"name": BuildNamespace, "labels": map[string]any{"app.kubernetes.io/managed-by": "server-panel"}},
	}
}

// buildMarkers reads SP_COMMIT, SP_TEMPLATE and SP_DIGEST from a log.
func buildMarkers(log string) map[string]string {
	out := map[string]string{}
	for _, line := range strings.Split(log, "\n") {
		line = strings.TrimSpace(line)
		for _, key := range []string{"SP_COMMIT", "SP_TEMPLATE", "SP_DIGEST"} {
			if value, ok := strings.CutPrefix(line, key+"="); ok && value != "" {
				out[key] = value
			}
		}
	}
	return out
}

// usernsRefused recognises the errors rootless BuildKit gives when the node
// does not allow unprivileged user namespaces.
func usernsRefused(log string) bool {
	lower := strings.ToLower(log)
	for _, marker := range []string{
		"newuidmap", "user namespaces are not enabled", "operation not permitted: unshare",
		"failed to start the child: fork/exec /proc/self/exe: operation not permitted",
		"rootlesskit", "max_user_namespaces",
	} {
		if strings.Contains(lower, marker) && (strings.Contains(lower, "operation not permitted") || strings.Contains(lower, "not enabled") || strings.Contains(lower, "permission denied")) {
			return true
		}
	}
	return false
}

// imageTag is the tag of a build: its start time and ID.
func imageTag(build Build) string {
	return build.StartedAt.UTC().Format("20060102-150405") + "-" + build.ID[:min(6, len(build.ID))]
}

var quantityPattern = regexp.MustCompile(`^[0-9]+(\.[0-9]+)?(m|Mi|Gi|Ki)?$`)

func quantityOK(value string) bool { return len(value) <= 16 && quantityPattern.MatchString(value) }

// usernsVerdict reads the node's user-namespace settings (from the Agent):
// "ready", "unsupported" or "limited" with the reason.
func usernsVerdict(output string) (string, string) {
	values := map[string]string{}
	for _, line := range strings.Split(output, "\n") {
		key, value, ok := strings.Cut(strings.TrimSpace(line), "=")
		if ok {
			values[key] = strings.TrimSpace(value)
		}
	}
	if count, err := strconv.Atoi(values["max_user_namespaces"]); err == nil && count == 0 {
		return "unsupported", "user.max_user_namespaces=0"
	}
	if values["unprivileged_userns_clone"] == "0" {
		return "unsupported", "kernel.unprivileged_userns_clone=0"
	}
	if values["apparmor_restrict_unprivileged_userns"] == "1" {
		return "limited", "kernel.apparmor_restrict_unprivileged_userns=1"
	}
	if values["max_user_namespaces"] == "" {
		return "unknown", ""
	}
	return "ready", ""
}

const usernsProbe = `echo "max_user_namespaces=$(cat /proc/sys/user/max_user_namespaces 2>/dev/null)"
echo "unprivileged_userns_clone=$(cat /proc/sys/kernel/unprivileged_userns_clone 2>/dev/null)"
echo "apparmor_restrict_unprivileged_userns=$(cat /proc/sys/kernel/apparmor_restrict_unprivileged_userns 2>/dev/null)"`
