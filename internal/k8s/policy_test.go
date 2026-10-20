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
