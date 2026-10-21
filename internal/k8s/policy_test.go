package k8s

import (
	"testing"
	"time"
)

func object(t *testing.T, text string) map[string]any { return decode(t, text) }

func TestPolicyRolesKindsAndNamespaces(t *testing.T) {
	deploy := `{"apiVersion":"apps/v1","kind":"Deployment","metadata":{"name":"web","namespace":"dev"},"spec":{"template":{"spec":{"containers":[{"name":"web","image":"nginx"}]}}}}`
	binding := `{"apiVersion":"rbac.authorization.k8s.io/v1","kind":"ClusterRoleBinding","metadata":{"name":"x"}}`
	cases := []struct {
		name    string
		ctx     PolicyContext
		objects []string
		allowed bool
		confirm int
	}{
		{"readonly cannot write", PolicyContext{Role: RoleReadOnly}, []string{deploy}, false, 0},
		{"member in granted project", PolicyContext{Role: RoleMember, Projects: []string{"dev"}}, []string{deploy}, true, 0},
		{"member outside project", PolicyContext{Role: RoleMember, Projects: []string{"prod"}}, []string{deploy}, false, 0},
		{"member cannot bind roles", PolicyContext{Role: RoleMember, Projects: []string{"dev"}}, []string{binding}, false, 0},
		{"a smuggled object rejects the whole YAML", PolicyContext{Role: RoleMember, Projects: []string{"dev"}}, []string{deploy, binding}, false, 0},
		{"admin confirms cluster objects", PolicyContext{Role: RoleAdmin}, []string{binding}, true, 1},
		{"admin plain deploy", PolicyContext{Role: RoleAdmin}, []string{deploy}, true, 0},
	}
	for _, c := range cases {
		var objects []map[string]any
		for _, text := range c.objects {
			objects = append(objects, object(t, text))
		}
		got := Evaluate(c.ctx, objects)
		if got.Allowed != c.allowed || len(got.Confirmations) != c.confirm {
			t.Errorf("%s: %+v", c.name, got)
		}
	}
}

func TestPolicySystemNamespaceAndManagedObjects(t *testing.T) {
	now := time.Date(2026, 10, 20, 12, 0, 0, 0, time.UTC)
	sys := object(t, `{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"c","namespace":"kube-system"}}`)
	if Evaluate(PolicyContext{Role: RoleAdmin, Now: now}, []map[string]any{sys}).Allowed {
		t.Error("kube-system must be locked")
	}
	unlocked := PolicyContext{Role: RoleAdmin, Now: now, Unlocked: map[string]time.Time{"kube-system": now.Add(time.Minute)}}
	if !Evaluate(unlocked, []map[string]any{sys}).Allowed {
		t.Error("unlocked kube-system must allow the admin")
	}
	unlocked.Now = now.Add(2 * time.Minute)
	if Evaluate(unlocked, []map[string]any{sys}).Allowed {
		t.Error("the unlock must expire")
	}
	helm := object(t, `{"apiVersion":"apps/v1","kind":"Deployment","metadata":{"name":"r","namespace":"dev","labels":{"app.kubernetes.io/managed-by":"Helm"}}}`)
	stripped := object(t, `{"apiVersion":"apps/v1","kind":"Deployment","metadata":{"name":"r","namespace":"dev"}}`)
	ctx := PolicyContext{Role: RoleAdmin, Current: func(map[string]any) map[string]any { return helm }}
	if got := Evaluate(ctx, []map[string]any{stripped}); got.Allowed || got.Denials[0].Code != "MANAGED" {
		t.Errorf("dropping the Helm label must not escape the check: %+v", got)
	}
}

func TestPodRisks(t *testing.T) {
	risky := object(t, `{"apiVersion":"apps/v1","kind":"DaemonSet","metadata":{"name":"d","namespace":"dev"},"spec":{"template":{"spec":{"hostNetwork":true,"securityContext":{"runAsUser":0},"volumes":[{"name":"h","hostPath":{"path":"/"}}],"containers":[{"name":"c","securityContext":{"privileged":true,"capabilities":{"add":["SYS_ADMIN"]}}}]}}}}`)
	codes := map[string]bool{}
	for _, risk := range PodRisks(risky) {
		codes[risk.Code] = true
	}
	for _, want := range []string{"HOST_NETWORK", "HOST_PATH", "PRIVILEGED", "CAPABILITIES", "ROOT_HOST_PATH"} {
		if !codes[want] {
			t.Errorf("missing %s in %v", want, codes)
		}
	}
	member := Evaluate(PolicyContext{Role: RoleMember, Projects: []string{"dev"}}, []map[string]any{risky})
	if member.Allowed {
		t.Error("members cannot submit node-level powers")
	}
	admin := Evaluate(PolicyContext{Role: RoleAdmin}, []map[string]any{risky})
	if !admin.Allowed || len(admin.Confirmations) != 5 {
		t.Errorf("admin must confirm each risk: %+v", admin)
	}
	cron := object(t, `{"apiVersion":"batch/v1","kind":"CronJob","metadata":{"name":"c","namespace":"dev"},"spec":{"jobTemplate":{"spec":{"template":{"spec":{"hostPID":true,"containers":[]}}}}}}`)
	if len(PodRisks(cron)) != 1 {
		t.Error("CronJob templates must be checked")
	}
}

// The whole matrix: every role against every kind of change. "ok" is
// allowed as is, "confirm:CODE" allowed after a confirmation, otherwise the
// denial code.
func TestPolicyMatrix(t *testing.T) {
	now := time.Date(2026, 10, 21, 12, 0, 0, 0, time.UTC)
	objects := map[string]string{
		"deploy-dev":   `{"apiVersion":"apps/v1","kind":"Deployment","metadata":{"name":"w","namespace":"dev"},"spec":{"template":{"spec":{"containers":[{"name":"w","image":"nginx"}]}}}}`,
		"deploy-prod":  `{"apiVersion":"apps/v1","kind":"Deployment","metadata":{"name":"w","namespace":"prod"},"spec":{"template":{"spec":{"containers":[{"name":"w","image":"nginx"}]}}}}`,
		"secret-dev":   `{"apiVersion":"v1","kind":"Secret","metadata":{"name":"s","namespace":"dev"}}`,
		"binding-dev":  `{"apiVersion":"rbac.authorization.k8s.io/v1","kind":"RoleBinding","metadata":{"name":"b","namespace":"dev"}}`,
		"clusterrole":  `{"apiVersion":"rbac.authorization.k8s.io/v1","kind":"ClusterRole","metadata":{"name":"r"}}`,
		"namespace":    `{"apiVersion":"v1","kind":"Namespace","metadata":{"name":"n"}}`,
		"kube-system":  `{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"c","namespace":"kube-system"}}`,
		"panel-system": `{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"c","namespace":"server-panel-system"}}`,
		"privileged":   `{"apiVersion":"v1","kind":"Pod","metadata":{"name":"p","namespace":"dev"},"spec":{"containers":[{"name":"c","securityContext":{"privileged":true}}]}}`,
		"helm-managed": `{"apiVersion":"apps/v1","kind":"Deployment","metadata":{"name":"h","namespace":"dev","labels":{"app.kubernetes.io/managed-by":"Helm"}}}`,
		"unknown-kind": `{"apiVersion":"example.com/v1","kind":"Widget","metadata":{"name":"x","namespace":"dev"}}`,
	}
	admin := PolicyContext{Role: RoleAdmin, Now: now}
	member := PolicyContext{Role: RoleMember, Projects: []string{"dev"}, Now: now}
	reader := PolicyContext{Role: RoleReadOnly, Now: now}
	expect := map[string][3]string{ // admin, member, read-only
		"deploy-dev":   {"ok", "ok", "READ_ONLY"},
		"deploy-prod":  {"ok", "PROJECT_DENIED", "READ_ONLY"},
		"secret-dev":   {"ok", "ok", "READ_ONLY"},
		"binding-dev":  {"ok", "KIND_DENIED", "READ_ONLY"},
		"clusterrole":  {"confirm:CLUSTER_SCOPED", "KIND_DENIED", "READ_ONLY"},
		"namespace":    {"confirm:CLUSTER_SCOPED", "KIND_DENIED", "READ_ONLY"},
		"kube-system":  {"SYSTEM_NAMESPACE", "PROJECT_DENIED", "READ_ONLY"},
		"panel-system": {"SYSTEM_NAMESPACE", "PROJECT_DENIED", "READ_ONLY"},
		"privileged":   {"confirm:PRIVILEGED", "PRIVILEGED", "READ_ONLY"},
		"helm-managed": {"MANAGED", "MANAGED", "READ_ONLY"},
		"unknown-kind": {"confirm:UNKNOWN_KIND", "KIND_DENIED", "READ_ONLY"},
	}
	outcome := func(decision Decision) string {
		switch {
		case len(decision.Denials) > 0:
			return decision.Denials[0].Code
		case len(decision.Confirmations) > 0:
			return "confirm:" + decision.Confirmations[0].Code
		case decision.Allowed:
			return "ok"
		}
		return "?"
	}
	for name, text := range objects {
		for i, ctx := range []PolicyContext{admin, member, reader} {
			got := outcome(Evaluate(ctx, []map[string]any{object(t, text)}))
			if want := expect[name][i]; got != want {
				t.Errorf("%s as %s: got %s, want %s", name, ctx.Role, got, want)
			}
		}
	}
	// Exceptions that widen the policy only for what they name.
	panelBuilt := admin
	panelBuilt.PanelSystem = true
	if got := outcome(Evaluate(panelBuilt, []map[string]any{object(t, objects["panel-system"])})); got != "ok" {
		t.Errorf("panel-built change in its namespace: %s", got)
	}
	if got := outcome(Evaluate(panelBuilt, []map[string]any{object(t, objects["kube-system"])})); got != "SYSTEM_NAMESPACE" {
		t.Errorf("the panel exception does not open kube-system: %s", got)
	}
	unlocked := member
	unlocked.Unlocked = map[string]time.Time{"kube-system": now.Add(time.Hour)}
	unlocked.Projects = []string{"kube-system"}
	if got := outcome(Evaluate(unlocked, []map[string]any{object(t, objects["kube-system"])})); got != "SYSTEM_NAMESPACE" {
		t.Errorf("an unlock is for administrators only: %s", got)
	}
	release := admin
	release.HelmRelease = "dev/h"
	helm := object(t, `{"apiVersion":"apps/v1","kind":"Deployment","metadata":{"name":"h","namespace":"dev","labels":{"app.kubernetes.io/managed-by":"Helm"},"annotations":{"meta.helm.sh/release-name":"h","meta.helm.sh/release-namespace":"dev"}}}`)
	if got := outcome(Evaluate(release, []map[string]any{helm})); got != "ok" {
		t.Errorf("the Helm module writes its own release: %s", got)
	}
	release.HelmRelease = "dev/other"
	if got := outcome(Evaluate(release, []map[string]any{helm})); got != "MANAGED" {
		t.Errorf("but not another release: %s", got)
	}
}
