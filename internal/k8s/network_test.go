package k8s

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hostexec"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

func TestAddonManifestsAreUsable(t *testing.T) {
	for _, addon := range Addons {
		objects, err := addonObjects(addon, 0)
		if err != nil {
			t.Fatalf("%s: %v", addon.ID, err)
		}
		if len(objects) < 5 {
			t.Fatalf("%s: only %d objects", addon.ID, len(objects))
		}
		images := 0
		for _, object := range objects {
			// Every object must be writable through the panel's resource map.
			if _, _, _, err := locate(object); err != nil {
				t.Fatalf("%s: %v", addon.ID, err)
			}
			if str(object, "metadata", "labels", AddonLabel) != addon.ID {
				t.Fatalf("%s: %s %s is not labeled", addon.ID, str(object, "kind"), str(object, "metadata", "name"))
			}
			if ManagedBy(object) != "" {
				t.Fatalf("%s: %s would be read-only (managed by %s)", addon.ID, str(object, "kind"), ManagedBy(object))
			}
			if namespace := str(object, "metadata", "namespace"); namespace != "" && namespace != addon.Namespace && namespace != "kube-system" {
				t.Fatalf("%s: object in namespace %s", addon.ID, namespace)
			}
			for _, spec := range podSpecs(object) {
				for _, entry := range anyList(spec["containers"]) {
					image := str(entry.(map[string]any), "image")
					images++
					if !strings.Contains(image, ".m.daocloud.io/") && !strings.HasPrefix(image, "quay.nju.edu.cn/") {
						t.Fatalf("%s: image %s is not on the first mirror", addon.ID, image)
					}
				}
			}
		}
		if images == 0 {
			t.Fatalf("%s: no images", addon.ID)
		}
		// The last mirror is the original registry.
		last, _ := addonObjects(addon, 99)
		data, _ := json.Marshal(last)
		if strings.Contains(string(data), "daocloud") || addonMirrors(addon) < 2 {
			t.Fatalf("%s: last mirror still rewrites images (mirrors=%d)", addon.ID, addonMirrors(addon))
		}
	}
	if _, ok := LookupResource("certificates"); !ok {
		t.Fatal("certificates must be readable")
	}
	for _, resource := range Resources {
		if resource.Name == "clusterissuers" {
			t.Fatal("add-on kinds must not be listed as browsable kinds")
		}
	}
}

func TestIssuerObject(t *testing.T) {
	issuer := IssuerObject("ops@example.com", "nginx")
	if _, _, _, err := locate(issuer); err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(issuer)
	for _, want := range []string{`"ingressClassName":"nginx"`, `"email":"ops@example.com"`, IssuerName} {
		if !strings.Contains(string(data), want) {
			t.Fatalf("issuer misses %s: %s", want, data)
		}
	}
	if data, _ := json.Marshal(IssuerObject("", "")); strings.Contains(string(data), "email") {
		t.Fatalf("empty email must be left out: %s", data)
	}
}

func TestControllersOf(t *testing.T) {
	services := []map[string]any{}
	_ = json.Unmarshal([]byte(`[
	 {"metadata":{"name":"traefik","namespace":"kube-system","labels":{"app.kubernetes.io/name":"traefik"}},"spec":{"type":"LoadBalancer","ports":[{"name":"web","port":80,"nodePort":31080},{"name":"websecure","port":443,"nodePort":31443}]},"status":{"loadBalancer":{"ingress":[{"ip":"10.0.0.5"}]}}},
	 {"metadata":{"name":"ingress-nginx-controller-admission","namespace":"ingress-nginx","labels":{"app.kubernetes.io/name":"ingress-nginx","app.kubernetes.io/component":"controller"}},"spec":{"type":"ClusterIP","ports":[{"name":"https-webhook","port":443}]}},
	 {"metadata":{"name":"ingress-nginx-controller","namespace":"ingress-nginx","labels":{"app.kubernetes.io/name":"ingress-nginx","app.kubernetes.io/component":"controller"}},"spec":{"type":"NodePort","ports":[{"name":"http","port":80,"nodePort":30080},{"name":"https","port":443,"nodePort":30443}]}},
	 {"metadata":{"name":"web","namespace":"default"},"spec":{"type":"NodePort","ports":[{"port":80,"nodePort":30001}]}}
	]`), &services)
	controllers := controllersOf(services)
	if len(controllers) != 2 || controllers[0].Class != "nginx" || controllers[0].HTTPNodePort != 30080 || controllers[1].Class != "traefik" || controllers[1].HTTPSNodePort != 31443 || controllers[1].External[0] != "10.0.0.5" {
		t.Fatalf("controllers=%+v", controllers)
	}
}

func TestRegistryObjects(t *testing.T) {
	objects, err := RegistryObjects(RegistryInput{Name: "harbor", Namespaces: []string{"default", "shop", "default"}, Server: "https://Harbor.example.com/", Username: "robot", Password: "p@ss"})
	if err != nil || len(objects) != 2 {
		t.Fatalf("objects=%v err=%v", objects, err)
	}
	config := str(objects[0], "stringData", ".dockerconfigjson")
	var parsed struct {
		Auths map[string]map[string]string `json:"auths"`
	}
	if json.Unmarshal([]byte(config), &parsed) != nil || parsed.Auths["harbor.example.com"]["auth"] != base64.StdEncoding.EncodeToString([]byte("robot:p@ss")) {
		t.Fatalf("config=%s", config)
	}
	if str(objects[1], "metadata", "labels", RegistryLabel) != "true" || str(objects[1], "type") != "kubernetes.io/dockerconfigjson" {
		t.Fatalf("object=%v", objects[1])
	}
	// Annotations carry no secret.
	notes, _ := json.Marshal(dig(objects[0], "metadata", "annotations"))
	if strings.Contains(string(notes), "p@ss") {
		t.Fatalf("password in annotations: %s", notes)
	}
	for _, bad := range []RegistryInput{
		{Name: "x", Namespaces: []string{"default"}, Server: "bad server", Username: "u", Password: "p"},
		{Name: "x", Namespaces: []string{"default"}, Server: "r.io", Username: "u"},
		{Name: "x", Namespaces: []string{"../etc"}, Server: "r.io", Username: "u", Password: "p"},
		{Name: "x", Server: "r.io", Username: "u", Password: "p"},
	} {
		if _, err := RegistryObjects(bad); err == nil {
			t.Fatalf("accepted %+v", bad)
		}
	}
}

func TestPublishScript(t *testing.T) {
	content := routeMarker + "c1 shop/web\nserver {\n    proxy_pass http://__TARGET__:30080;\n}\n"
	script := publishScript("shop.example.com", "c1", "10.0.0.5 127.0.0.1", content)
	if strings.Contains(script, "\t") {
		t.Fatal("agent scripts must not contain tabs")
	}
	encoded := regexp.MustCompile(`echo '([A-Za-z0-9+/=]+)' \| base64 -d`).FindStringSubmatch(script)
	if encoded == nil {
		t.Fatalf("no payload in script:\n%s", script)
	}
	decoded, _ := base64.StdEncoding.DecodeString(encoded[1])
	if string(decoded) != content {
		t.Fatalf("payload=%q", decoded)
	}
	for _, want := range []string{"/etc/nginx/conf.d/server-panel-shop-example-com.conf", "'^# server-panel-k8s: c1 '", "nginx -t", "__PUBLISHED__", "for ip in 10.0.0.5 127.0.0.1;"} {
		if !strings.Contains(script, want) {
			t.Fatalf("script misses %q:\n%s", want, script)
		}
	}
}

type fakeExec struct {
	output  string
	scripts []string
}

func (f *fakeExec) Run(_ context.Context, _ hosts.User, _ string, command string, _ time.Duration) (hostexec.Result, error) {
	f.scripts = append(f.scripts, command)
	return hostexec.Result{Output: f.output}, nil
}

func TestPanelNginxRoutes(t *testing.T) {
	exec := &fakeExec{output: "nginx installed\nnginx owns80\nroute shop.example.com 1 http://10.0.0.5:30080 c1 shop/web\nroute other.example.com 0 http://10.0.0.5:30080 c9 x/y\n"}
	service := &Service{Exec: exec, CertStates: func(context.Context, string) map[string]string {
		return map[string]string{"shop.example.com": "active"}
	}}
	panel := service.panelNginx(context.Background(), hosts.User{ID: "u-admin", Role: RoleAdmin}, Cluster{ID: "c1", HostID: "node-1", Mode: "agent"})
	if panel == nil || !panel.Installed || !panel.Owns80 || len(panel.Routes) != 1 {
		t.Fatalf("panel=%+v", panel)
	}
	route := panel.Routes[0]
	if route.Domain != "shop.example.com" || !route.HTTPS || route.Namespace != "shop" || route.Ingress != "web" || route.Cert != "active" {
		t.Fatalf("route=%+v", route)
	}
	if strings.Contains(panelNginxScript, "\t") {
		t.Fatal("agent scripts must not contain tabs")
	}
}

func TestRouteChangesAreAdminOnly(t *testing.T) {
	service := &Service{Exec: &fakeExec{}}
	operator := hosts.User{ID: "u-op", Role: "operator"}
	if _, err := service.PublishRoute(context.Background(), operator, "c1", RouteInput{Domain: "a.example.com", Namespace: "x", Ingress: "y"}); err == nil {
		t.Fatal("operators must not change the panel's Nginx")
	}
	if err := service.UnpublishRoute(context.Background(), operator, "c1", "a.example.com"); err == nil {
		t.Fatal("operators must not change the panel's Nginx")
	}
	if _, err := service.StartAddon(context.Background(), operator, "c1", AddonParams{Addon: "cert-manager"}); err == nil {
		t.Fatal("operators must not install add-ons")
	}
}
