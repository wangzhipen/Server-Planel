package helmlite

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"strings"
	"testing"
)

func archive(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buffer bytes.Buffer
	gz := gzip.NewWriter(&buffer)
	tw := tar.NewWriter(gz)
	for name, body := range files {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		_, _ = tw.Write([]byte(body))
	}
	_ = tw.Close()
	_ = gz.Close()
	return buffer.Bytes()
}

func demoChart(t *testing.T) *Chart {
	t.Helper()
	db := archive(t, map[string]string{
		"db/Chart.yaml":             "apiVersion: v2\nname: db\nversion: 1.0.0\n",
		"db/values.yaml":            "port: 5432\nglobal:\n  tier: default\n",
		"db/templates/svc.yaml":     "apiVersion: v1\nkind: Service\nmetadata:\n  name: {{ .Release.Name }}-{{ .Chart.Name }}\n  labels:\n    tier: {{ .Values.global.tier }}\nspec:\n  ports:\n  - port: {{ .Values.port }}\n",
		"db/templates/_helpers.tpl": "{{- define \"db.x\" -}}x{{- end -}}",
	})
	files := map[string]string{
		"app/Chart.yaml":             "apiVersion: v2\nname: app\nversion: 0.1.0\nappVersion: \"2.0\"\ndependencies:\n- name: db\n  version: 1.0.0\n  repository: https://example.com\n  condition: db.enabled\n- name: db\n  alias: cache\n  version: 1.0.0\n  repository: https://example.com\n  condition: cache.enabled\n",
		"app/values.yaml":            "replicas: 2\nimage: nginx\nport: 80\nlabels:\n  a: \"1\"\n  b: \"2\"\nglobal:\n  tier: gold\ndb:\n  enabled: true\ncache:\n  enabled: false\n",
		"app/templates/_helpers.tpl": "{{- define \"app.name\" -}}{{ .Release.Name }}-{{ .Chart.Name }}{{- end -}}",
		"app/templates/deploy.yaml": `apiVersion: apps/v1
kind: Deployment
metadata:
  name: {{ include "app.name" . }}
  labels: {{- toYaml .Values.labels | nindent 4 }}
spec:
  replicas: {{ .Values.replicas }}
  template:
    spec:
      containers:
      - name: web
        image: {{ required "image is required" .Values.image }}
        args: [{{ tpl "{{ .Values.port }}" . | quote }}]
{{- if .Capabilities.APIVersions.Has "policy/v1" }}
---
apiVersion: policy/v1
kind: PodDisruptionBudget
metadata:
  name: {{ include "app.name" . }}
spec:
  minAvailable: 1
{{- end }}
`,
		"app/templates/config.yaml": "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: cfg\ndata:\n{{ (.Files.Glob \"files/*\").AsConfig | indent 2 }}\n",
		"app/templates/hook.yaml":   "apiVersion: batch/v1\nkind: Job\nmetadata:\n  name: migrate\n  annotations:\n    helm.sh/hook: pre-install,pre-upgrade\n    helm.sh/hook-weight: \"-5\"\nspec: {}\n",
		"app/templates/NOTES.txt":   "Open {{ .Release.Name }} on port {{ .Values.port }}",
		"app/files/app.conf":        "listen 80\n",
		"app/charts/db-1.0.0.tgz":   string(db),
	}
	chart, err := LoadArchive(archive(t, files))
	if err != nil {
		t.Fatal(err)
	}
	return chart
}

func TestRenderChart(t *testing.T) {
	chart := demoChart(t)
	user, _ := ParseValues("replicas: 3\nlabels:\n  b: null\ndb:\n  port: 6000\n")
	values, warnings, err := Prepare(chart, user)
	if err != nil || len(warnings) != 0 {
		t.Fatalf("prepare: %v %v", err, warnings)
	}
	if len(chart.Dependencies) != 1 || chart.Dependencies[0].Name() != "db" {
		t.Fatalf("the disabled alias must be dropped: %d deps", len(chart.Dependencies))
	}
	rendered, err := Render(chart, values, Options{Release: ReleaseInfo{Name: "shop", Namespace: "apps", Revision: 1, IsInstall: true}, APIVersions: []string{"v1", "apps/v1", "policy/v1"}})
	if err != nil {
		t.Fatal(err)
	}
	manifests, notes, err := Split(rendered, "apps", func(string, string) bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	if notes != "Open shop on port 80" {
		t.Fatalf("notes=%q", notes)
	}
	kinds := []string{}
	for _, manifest := range manifests {
		kinds = append(kinds, manifest.Kind)
	}
	// Helm's install order.
	if strings.Join(kinds, ",") != "PodDisruptionBudget,ConfigMap,Service,Deployment,Job" {
		t.Fatalf("order: %v", kinds)
	}
	var deploy, service, config, hook map[string]any
	for _, manifest := range manifests {
		switch manifest.Kind {
		case "Deployment":
			deploy = manifest.Object
		case "Service":
			service = manifest.Object
		case "ConfigMap":
			config = manifest.Object
		case "Job":
			hook = manifest.Object
			if !manifest.HasHook("pre-upgrade") || manifest.Weight != -5 {
				t.Fatalf("hook=%+v", manifest)
			}
		}
	}
	text := ManifestText(manifests)
	if strings.Contains(text, "kind: Job") || !strings.Contains(text, "# Source: app/templates/deploy.yaml") {
		t.Fatalf("manifest text:\n%s", text)
	}
	if hook == nil || deploy == nil || service == nil || config == nil {
		t.Fatalf("missing objects: %v", kinds)
	}
	meta := deploy["metadata"].(map[string]any)
	if meta["name"] != "shop-app" || meta["namespace"] != "apps" {
		t.Fatalf("deploy meta=%v", meta)
	}
	if labels := meta["labels"].(map[string]any); labels["a"] != "1" || labels["b"] != nil {
		t.Fatalf("null must remove a default: %v", labels)
	}
	spec := deploy["spec"].(map[string]any)
	if spec["replicas"] != int64(3) {
		t.Fatalf("replicas=%#v", spec["replicas"])
	}
	container := spec["template"].(map[string]any)["spec"].(map[string]any)["containers"].([]any)[0].(map[string]any)
	if container["args"].([]any)[0] != "80" {
		t.Fatalf("tpl: %v", container["args"])
	}
	svcMeta := service["metadata"].(map[string]any)
	if svcMeta["name"] != "shop-db" || svcMeta["labels"].(map[string]any)["tier"] != "gold" {
		t.Fatalf("subchart values/globals: %v", svcMeta)
	}
	if port := service["spec"].(map[string]any)["ports"].([]any)[0].(map[string]any)["port"]; port != int64(6000) {
		t.Fatalf("subchart override port=%#v", port)
	}
	if config["data"].(map[string]any)["app.conf"] != "listen 80\n" {
		t.Fatalf("files: %v", config["data"])
	}

	// required fails with its message.
	user["image"] = ""
	values, _, _ = Prepare(demoChart(t), user)
	if _, err := Render(demoChart(t), values, Options{}); err == nil || !strings.Contains(err.Error(), "image is required") {
		t.Fatalf("required: %v", err)
	}
}

func TestReleaseRecord(t *testing.T) {
	chart := demoChart(t)
	release := &Release{Name: "shop", Namespace: "apps", Version: 2, Chart: chart, Config: map[string]any{"replicas": 3.0}, Manifest: "---\nkind: x\n", Info: &Info{Status: StatusDeployed, Description: "Upgrade complete"}}
	secret, err := Secret(release)
	if err != nil {
		t.Fatal(err)
	}
	metadata := secret["metadata"].(map[string]any)
	if metadata["name"] != "sh.helm.release.v1.shop.v2" || metadata["labels"].(map[string]any)["owner"] != "helm" || secret["type"] != "helm.sh/release.v1" {
		t.Fatalf("secret=%v", metadata)
	}
	encoded, _ := Encode(release)
	decoded, err := Decode(encoded)
	if err != nil || decoded.Name != "shop" || decoded.Version != 2 || decoded.Info.Status != StatusDeployed || decoded.Chart.Metadata.AppVersion != "2.0" || len(decoded.Chart.Templates) == 0 {
		t.Fatalf("decoded=%+v err=%v", decoded, err)
	}
	// Helm writes a zero time as "".
	if _, err := Decode(mustEncodeJSON(t, `{"name":"x","info":{"first_deployed":"","last_deployed":"2024-01-02T03:04:05Z","deleted":"","status":"deployed"},"version":1}`)); err != nil {
		t.Fatal(err)
	}
}

func mustEncodeJSON(t *testing.T, text string) string {
	t.Helper()
	var buffer bytes.Buffer
	gz := gzip.NewWriter(&buffer)
	_, _ = gz.Write([]byte(text))
	_ = gz.Close()
	return base64Std(buffer.Bytes())
}

func TestArchiveSafety(t *testing.T) {
	if _, err := LoadArchive(archive(t, map[string]string{"../evil/Chart.yaml": "name: x"})); err == nil {
		t.Fatal("path traversal accepted")
	}
	if _, err := LoadArchive([]byte("not a tgz")); err == nil {
		t.Fatal("garbage accepted")
	}
	missing := archive(t, map[string]string{"app/Chart.yaml": "apiVersion: v2\nname: app\nversion: 1.0.0\ndependencies:\n- name: db\n  version: 1.0.0\n  repository: https://example.com\n"})
	chart, err := LoadArchive(missing)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := Prepare(chart, nil); err == nil {
		t.Fatal("a dependency missing from charts/ must be reported")
	}
}
