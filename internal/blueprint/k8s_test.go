package blueprint

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestK8sBlueprintsLint(t *testing.T) {
	catalog := K8sBuiltin()
	if len(catalog.List()) != 4 {
		t.Fatalf("want 4 K8s blueprints, have %d", len(catalog.List()))
	}
	for _, item := range catalog.All() {
		if err := item.Lint(); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := catalog.Get("nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err=%v", err)
	}
}

func kinds(objects []map[string]any) string {
	out := []string{}
	for _, object := range objects {
		out = append(out, object["kind"].(string))
	}
	return strings.Join(out, ",")
}

func TestK8sWebAppWithDatabase(t *testing.T) {
	item, _ := K8sBuiltin().Get("k8s-web-db")
	env := K8sEnv{ClusterID: "c1", Issuer: "sp-letsencrypt"}
	plan, err := item.Plan(Values{"name": "shop", "image": "registry.example.com/shop:1.2", "port": "8080", "domain": "Shop.Example.com"}, env)
	if err != nil {
		t.Fatal(err)
	}
	if got := kinds(plan.Objects); got != "Namespace,Secret,StatefulSet,Service,Deployment,Service,Ingress" {
		t.Fatalf("objects: %s", got)
	}
	if plan.Values["namespace"] != "shop" || plan.Values["database"] != "postgres" || plan.Values["domain"] != "shop.example.com" || len(plan.Steps) != len(plan.Objects) {
		t.Fatalf("values=%v steps=%d", plan.Values, len(plan.Steps))
	}
	data, _ := json.Marshal(plan.Objects)
	text := string(data)
	for _, want := range []string{`"DB_PASSWORD"`, `"key":"password","name":"shop-db"`, `"cert-manager.io/cluster-issuer":"sp-letsencrypt"`, `docker.m.daocloud.io/library/postgres:16-alpine`, `"storage":"5Gi"`, `"replicas":2`} {
		if !strings.Contains(text, want) {
			t.Fatalf("objects miss %s: %s", want, text)
		}
	}
	// The password never shows on the delivery sheet.
	secret := plan.Objects[1]["stringData"].(map[string]any)["password"].(string)
	sheet, _ := json.Marshal(plan.Sheet)
	if strings.Contains(string(sheet), secret) || !strings.Contains(string(sheet), "https://shop.example.com/") || !strings.Contains(string(sheet), "回滚") || !strings.Contains(string(sheet), "/k8s/c1/workloads") {
		t.Fatalf("sheet=%s", sheet)
	}
	// The same values make the same objects (passwords aside).
	again, _ := item.Plan(Values{"name": "shop", "image": "registry.example.com/shop:1.2", "port": "8080", "domain": "shop.example.com"}, env)
	if strings.Join(Identities(again.Objects), "|") != strings.Join(Identities(plan.Objects), "|") {
		t.Fatal("identities must be stable")
	}
}

func TestK8sBlueprintValidation(t *testing.T) {
	web, _ := K8sBuiltin().Get("k8s-web-app")
	for _, values := range []Values{
		{"name": "shop", "image": "nginx; rm -rf /"},
		{"name": "Shop", "image": "nginx"},
		{"name": "shop", "image": "nginx", "replicas": "50"},
		{"name": "shop", "image": "nginx", "size": "xl"},
		{"name": "shop"},
	} {
		if _, err := web.Plan(values, K8sEnv{}); err == nil {
			t.Fatalf("accepted %v", values)
		}
	}
	plan, err := web.Plan(Values{"name": "shop", "image": "nginx:1.27", "domain": "shop.example.com"}, K8sEnv{ClusterID: "c1"})
	if err != nil {
		t.Fatal(err)
	}
	// Without an issuer: HTTP, and a note says so.
	data, _ := json.Marshal(plan.Objects)
	if strings.Contains(string(data), "cert-manager") || len(plan.Notes) == 0 || !strings.Contains(plan.Notes[0].Zh, "HTTP") {
		t.Fatalf("notes=%v", plan.Notes)
	}
	cron, _ := K8sBuiltin().Get("k8s-cronjob")
	if _, err := cron.Plan(Values{"name": "report", "image": "busybox", "schedule": "every day"}, K8sEnv{}); err == nil {
		t.Fatal("a bad schedule must be refused")
	}
	plan, err = cron.Plan(Values{"name": "report", "image": "busybox:1.36", "command": "echo hi"}, K8sEnv{ClusterID: "c1"})
	if err != nil || kinds(plan.Objects) != "Namespace,CronJob" {
		t.Fatalf("plan=%v err=%v", plan, err)
	}
	data, _ = json.Marshal(plan.Objects)
	if !strings.Contains(string(data), `"timeZone":"Asia/Shanghai"`) || !strings.Contains(string(data), `"concurrencyPolicy":"Forbid"`) || !strings.Contains(string(data), `"schedule":"0 3 * * *"`) {
		t.Fatalf("cronjob=%s", data)
	}
}

func TestK8sComposeBlueprint(t *testing.T) {
	compose, _ := K8sBuiltin().Get("k8s-compose")
	env := K8sEnv{ClusterID: "c1", Convert: func(app, namespace string, mirror bool) ([]map[string]any, []Text, []Text) {
		if app == "broken" {
			return nil, nil, []Text{T("不能转换", "cannot convert")}
		}
		return []map[string]any{
			{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": namespace}},
			{"apiVersion": "v1", "kind": "Service", "metadata": map[string]any{"name": "web", "namespace": namespace}},
		}, []Text{T("提示", "note")}, nil
	}}
	if _, err := compose.Plan(Values{"app": "broken"}, env); err == nil {
		t.Fatal("conversion problems must stop the plan")
	}
	if _, err := compose.Plan(Values{"app": "gitea", "domain": "git.example.com"}, env); err == nil {
		t.Fatal("a domain needs the service and port")
	}
	if _, err := compose.Plan(Values{"app": "gitea", "domain": "git.example.com", "service": "db", "port": "3000"}, env); err == nil {
		t.Fatal("an unknown service must be refused")
	}
	plan, err := compose.Plan(Values{"app": "gitea", "domain": "git.example.com", "service": "web", "port": "3000"}, env)
	if err != nil || kinds(plan.Objects) != "Namespace,Service,Ingress" || plan.Values["namespace"] != "gitea" || len(plan.Notes) != 1 {
		t.Fatalf("plan=%+v err=%v", plan, err)
	}
}
