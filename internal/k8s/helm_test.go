package k8s

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/k8s/helmlite"
)

func chartArchive(t *testing.T, version string, withService bool) []byte {
	t.Helper()
	files := map[string]string{
		"shop/Chart.yaml":  "apiVersion: v2\nname: shop\nversion: " + version + "\nappVersion: \"1.0\"\n",
		"shop/values.yaml": "replicas: 1\nauth:\n  password: \"\"\n",
		"shop/templates/deploy.yaml": `apiVersion: apps/v1
kind: Deployment
metadata:
  name: {{ .Release.Name }}-web
  labels:
    app.kubernetes.io/managed-by: {{ .Release.Service }}
spec:
  replicas: {{ .Values.replicas }}
  selector:
    matchLabels: {app: web}
  template:
    metadata:
      labels: {app: web}
    spec:
      containers:
      - name: web
        image: nginx:1.27
`,
		"shop/templates/secret.yaml":  "apiVersion: v1\nkind: Secret\nmetadata:\n  name: {{ .Release.Name }}-auth\nstringData:\n  password: {{ required \"auth.password is required\" .Values.auth.password | quote }}\n",
		"shop/templates/migrate.yaml": "apiVersion: batch/v1\nkind: Job\nmetadata:\n  name: {{ .Release.Name }}-migrate\n  annotations:\n    helm.sh/hook: pre-install,pre-upgrade\n    helm.sh/hook-delete-policy: hook-succeeded\nspec:\n  template:\n    spec:\n      restartPolicy: Never\n      containers:\n      - name: m\n        image: busybox\n",
		"shop/templates/NOTES.txt":    "Shop {{ .Release.Name }} revision {{ .Release.Revision }}",
	}
	if withService {
		files["shop/templates/svc.yaml"] = "apiVersion: v1\nkind: Service\nmetadata:\n  name: {{ .Release.Name }}-web\nspec:\n  ports:\n  - port: 80\n"
	}
	var buffer bytes.Buffer
	gz := gzip.NewWriter(&buffer)
	tw := tar.NewWriter(gz)
	for name, body := range files {
		_ = tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg})
		_, _ = tw.Write([]byte(body))
	}
	_ = tw.Close()
	_ = gz.Close()
	return buffer.Bytes()
}

func confirmAll(plan Plan) []string {
	var out []string
	for _, need := range plan.Decision.Confirmations {
		out = append(out, fmt.Sprintf("%d:%s", need.Index, need.Code))
	}
	return out
}

func helmApply(t *testing.T, service *Service, user hosts.User, input HelmInput) (HelmPlanResult, HelmApplyResult) {
	t.Helper()
	plan, err := service.HelmPlan(context.Background(), user, "c1", input)
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	if plan.Plan.Blocked {
		t.Fatalf("blocked: %+v", plan.Plan.Decision)
	}
	input.Apply = ApplyInput{Digest: plan.Plan.Digest, Confirmed: confirmAll(plan.Plan)}
	result, err := service.HelmApply(context.Background(), user, "c1", input)
	if err != nil {
		t.Fatalf("apply: %v (%+v)", err, result.Results)
	}
	return plan, result
}

func TestHelmLifecycle(t *testing.T) {
	service, api, _ := newTestService(t)
	api.memory = newMemoryStore()
	admin := hosts.User{ID: "u-admin", Role: RoleAdmin}
	ctx := context.Background()

	install := HelmInput{Namespace: "apps", Release: "shop", Source: HelmSource{Upload: chartArchive(t, "1.0.0", true)}, Values: "auth:\n  password: s3cret\n"}
	plan, result := helmApply(t, service, admin, install)
	if plan.Upgrade || plan.Revision != 1 || plan.Notes != "Shop shop revision 1" || len(plan.Hooks) != 1 {
		t.Fatalf("install plan=%+v", plan)
	}
	if plan.Plan.Objects[0].Kind != "Namespace" {
		t.Fatalf("a missing namespace must be created first: %+v", plan.Plan.Objects)
	}
	if result.Revision != 1 {
		t.Fatalf("result=%+v", result)
	}
	deployment := api.memory.get("/apis/apps/v1/namespaces/apps/deployments/shop-web")
	if deployment == nil || str(deployment, "metadata", "annotations", "meta.helm.sh/release-name") != "shop" {
		t.Fatalf("deployment=%v", deployment)
	}
	if api.memory.get("/apis/batch/v1/namespaces/apps/jobs/shop-migrate") != nil {
		t.Fatal("a hook-succeeded hook must be deleted after it ran")
	}
	stored := api.memory.get("/api/v1/namespaces/apps/secrets/sh.helm.release.v1.shop.v1")
	if stored == nil || str(stored, "metadata", "labels", "owner") != "helm" || str(stored, "type") != "helm.sh/release.v1" {
		t.Fatalf("release record=%v", stored)
	}
	encoded, _ := base64.StdEncoding.DecodeString(str(stored, "data", "release"))
	record, err := helmlite.Decode(string(encoded))
	if err != nil || record.Info.Status != helmlite.StatusDeployed || !strings.Contains(record.Manifest, "kind: Deployment") || strings.Contains(record.Manifest, "kind: Job") {
		t.Fatalf("record=%+v err=%v", record, err)
	}

	// The release's objects are read-only to ordinary changes.
	changed := map[string]any{"apiVersion": "apps/v1", "kind": "Deployment", "metadata": map[string]any{"name": "shop-web", "namespace": "apps"}, "spec": map[string]any{"replicas": 5}}
	if plain, err := service.Plan(ctx, admin, "c1", []map[string]any{changed}); err != nil || !plain.Blocked {
		t.Fatalf("a Helm object must be read-only outside Helm: %+v %v", plain.Decision, err)
	}

	// Upgrade: a new chart version without the Service; the password stays
	// hidden in the values and is kept.
	detail, err := service.HelmReleaseInfo(ctx, admin, "c1", "apps", "shop")
	if err != nil || strings.Contains(detail.Values, "s3cret") || !strings.Contains(detail.Values, Hidden) {
		t.Fatalf("values must hide the password: %q %v", detail.Values, err)
	}
	upgrade := HelmInput{Namespace: "apps", Release: "shop", Source: HelmSource{Upload: chartArchive(t, "1.1.0", false)}, Values: detail.Values + "replicas: 2\n"}
	plan, _ = helmApply(t, service, admin, upgrade)
	if !plan.Upgrade || plan.Revision != 2 || len(plan.Removed) != 1 || plan.Removed[0].Kind != "Service" {
		t.Fatalf("upgrade plan=%+v", plan)
	}
	if api.memory.get("/api/v1/namespaces/apps/services/shop-web") != nil {
		t.Fatal("the removed Service must be deleted")
	}
	secret := api.memory.get("/api/v1/namespaces/apps/secrets/shop-auth")
	if str(secret, "stringData", "password") != "s3cret" {
		t.Fatalf("the hidden password must be kept: %v", secret)
	}
	releases, err := service.HelmReleases(ctx, admin, "c1", "")
	if err != nil || len(releases) != 1 || releases[0].Revision != 2 || releases[0].Version != "1.1.0" || releases[0].Status != helmlite.StatusDeployed {
		t.Fatalf("releases=%+v err=%v", releases, err)
	}
	encoded, _ = base64.StdEncoding.DecodeString(str(api.memory.get("/api/v1/namespaces/apps/secrets/sh.helm.release.v1.shop.v1"), "data", "release"))
	if old, _ := helmlite.Decode(string(encoded)); old == nil || old.Info.Status != helmlite.StatusSuperseded {
		t.Fatalf("revision 1 must be superseded: %+v", old)
	}

	// Rollback to revision 1 brings the Service back as revision 3.
	rollback := HelmRollbackInput{Namespace: "apps", Release: "shop", Revision: 1}
	rollbackPlan, err := service.HelmRollbackPlan(ctx, admin, "c1", rollback)
	if err != nil {
		t.Fatal(err)
	}
	rollback.Apply = ApplyInput{Digest: rollbackPlan.Plan.Digest, Confirmed: confirmAll(rollbackPlan.Plan)}
	if result, err := service.HelmRollback(ctx, admin, "c1", rollback); err != nil || result.Revision != 3 {
		t.Fatalf("rollback=%+v err=%v", result, err)
	}
	if api.memory.get("/api/v1/namespaces/apps/services/shop-web") == nil {
		t.Fatal("rollback must restore the Service")
	}

	// A required value that is missing stops the plan.
	if _, err := service.HelmPlan(ctx, admin, "c1", HelmInput{Namespace: "apps", Release: "other", Source: HelmSource{Upload: chartArchive(t, "1.0.0", true)}}); err == nil || !strings.Contains(err.Error(), "auth.password is required") {
		t.Fatalf("required: %v", err)
	}
	// Read-only users cannot install.
	if _, err := service.HelmPlan(ctx, hosts.User{ID: "u-ro", Role: RoleReadOnly}, "c1", install); !errors.Is(err, ErrDenied) {
		t.Fatalf("readonly: %v", err)
	}

	// Uninstall needs the name repeated, then removes objects and records.
	if _, err := service.HelmUninstall(ctx, admin, "c1", "apps", "shop", "wrong"); err == nil {
		t.Fatal("uninstall must be confirmed")
	}
	if _, err := service.HelmUninstall(ctx, admin, "c1", "apps", "shop", "shop"); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/apis/apps/v1/namespaces/apps/deployments/shop-web", "/api/v1/namespaces/apps/services/shop-web", "/api/v1/namespaces/apps/secrets/sh.helm.release.v1.shop.v3"} {
		if api.memory.get(path) != nil {
			t.Fatalf("%s survived the uninstall", path)
		}
	}
}

func TestHelmValueMasking(t *testing.T) {
	values := map[string]any{"auth": map[string]any{"rootPassword": "x", "user": "app"}, "apiToken": "t", "replicas": 2.0}
	masked := maskValues(values)
	if masked["apiToken"] != Hidden || masked["auth"].(map[string]any)["rootPassword"] != Hidden || masked["auth"].(map[string]any)["user"] != "app" {
		t.Fatalf("masked=%v", masked)
	}
	edited := map[string]any{"auth": map[string]any{"rootPassword": Hidden}, "apiToken": "new"}
	if err := unmaskValues(edited, values, ""); err != nil || edited["auth"].(map[string]any)["rootPassword"] != "x" || edited["apiToken"] != "new" {
		t.Fatalf("edited=%v err=%v", edited, err)
	}
	if err := unmaskValues(map[string]any{"other": Hidden}, values, ""); err == nil {
		t.Fatal("a placeholder without a stored value must be rejected")
	}
}

func TestChartRefValidation(t *testing.T) {
	for _, bad := range []ChartRef{{Repo: "file:///etc", Chart: "x"}, {Repo: "https://user:pw@example.com", Chart: "x"}, {Repo: "https://example.com", Chart: "../x"}, {Repo: "ftp://example.com", Chart: "x"}} {
		if bad.validate() == nil {
			t.Fatalf("accepted %+v", bad)
		}
	}
	if (ChartRef{Repo: "oci://registry-1.docker.io/bitnamicharts/mysql", Version: "14.0.3"}).validate() != nil {
		t.Fatal("rejected an OCI reference")
	}
	if got := sortVersions([]string{"1.2.0", "1.10.0", "1.10.0-rc1", "0.9.1", "latest"}); strings.Join(got, ",") != "1.10.0,1.10.0-rc1,1.2.0,0.9.1,latest" {
		t.Fatalf("sorted=%v", got)
	}
	if pickVersion([]string{"2.0.0-beta", "1.9.0"}, "") != "1.9.0" {
		t.Fatal("the newest stable version must be picked")
	}
	if _, err := guardedDial(context.Background(), "tcp", "127.0.0.1:80"); err == nil {
		t.Fatal("loopback must be refused for chart fetches")
	}
	if _, err := guardedDial(context.Background(), "tcp", "169.254.169.254:80"); err == nil {
		t.Fatal("metadata addresses must be refused")
	}
	if _, err := guardedDial(context.Background(), "tcp", "10.0.0.1:80"); err == nil {
		t.Fatal("private addresses need the LAN permission")
	}
}
