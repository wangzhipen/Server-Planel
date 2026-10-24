package k8s

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
)

// Names of what the panel creates in every cluster.
const (
	ServiceAccount = "server-panel"
	TokenSecret    = "server-panel-token"
	FieldManager   = "server-panel"
	GroupAdmin     = "sp:admin"
	GroupOperator  = "sp:operator"
	GroupReadOnly  = "sp:readonly"
	clusterReader  = "sp:cluster-reader"
	memberReader   = "sp:member-reader"
	impersonator   = "server-panel:impersonator"
	// RBACRevision changes whenever BootstrapObjects' roles or bindings do;
	// the health check re-applies them to clusters set up earlier.
	RBACRevision = "2"
)

// GroupForRole maps a panel role to its group in the cluster.
func GroupForRole(role string) string {
	switch role {
	case RoleAdmin:
		return GroupAdmin
	case RoleMember:
		return GroupOperator
	default:
		return GroupReadOnly
	}
}

// IdentityFor is the identity a panel user acts as in a cluster.
func IdentityFor(username, role string) *Identity {
	return &Identity{User: "sp:" + username, Groups: []string{GroupForRole(role)}}
}

var panelLabels = map[string]any{"app.kubernetes.io/managed-by": "server-panel"}

func meta(name, namespace string) map[string]any {
	m := map[string]any{"name": name, "labels": panelLabels}
	if namespace != "" {
		m["namespace"] = namespace
	}
	return m
}

func clusterRoleBinding(name, role string, subjects ...map[string]any) map[string]any {
	list := make([]any, len(subjects))
	for i, subject := range subjects {
		list[i] = subject
	}
	return map[string]any{"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "ClusterRoleBinding", "metadata": meta(name, ""),
		"roleRef": map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "ClusterRole", "name": role}, "subjects": list}
}

func group(name string) map[string]any {
	return map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "Group", "name": name}
}

var panelAccount = map[string]any{"kind": "ServiceAccount", "name": ServiceAccount, "namespace": SystemNamespace}

// BootstrapObjects are the account, roles and bindings the panel needs:
//   - server-panel may impersonate panel users and the three sp: groups, read
//     the cluster for the watch hub, and manage server-panel-system;
//   - sp:admin is cluster-admin; sp:readonly can read everything except
//     Secret values (built-in "view" plus cluster-scoped reads);
//   - sp:operator (members) reads only the shared cluster objects pages need
//     (nodes, namespaces, storage, ingress classes, CRDs). Everything inside a
//     project comes from that project's RoleBinding (edit or view), so a
//     member sees only the projects it was added to.
//
// The account can reach cluster-admin through sp:admin, so its token is a
// cluster-admin credential: it is stored encrypted and never leaves the panel.
func BootstrapObjects() []map[string]any {
	read := []any{"get", "list", "watch"}
	return []map[string]any{
		{"apiVersion": "v1", "kind": "Namespace", "metadata": meta(SystemNamespace, "")},
		{"apiVersion": "v1", "kind": "ServiceAccount", "metadata": meta(ServiceAccount, SystemNamespace)},
		{"apiVersion": "v1", "kind": "Secret", "type": "kubernetes.io/service-account-token", "metadata": map[string]any{
			"name": TokenSecret, "namespace": SystemNamespace, "labels": panelLabels,
			"annotations": map[string]any{"kubernetes.io/service-account.name": ServiceAccount}}},
		impersonatorRole(nil),
		{"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "ClusterRole", "metadata": meta(clusterReader, ""), "rules": []any{
			map[string]any{"apiGroups": []any{""}, "resources": []any{"nodes", "namespaces", "persistentvolumes", "events"}, "verbs": read},
			map[string]any{"apiGroups": []any{"storage.k8s.io"}, "resources": []any{"storageclasses", "csidrivers", "volumeattachments"}, "verbs": read},
			map[string]any{"apiGroups": []any{"networking.k8s.io"}, "resources": []any{"ingressclasses"}, "verbs": read},
			map[string]any{"apiGroups": []any{"apiextensions.k8s.io"}, "resources": []any{"customresourcedefinitions"}, "verbs": read},
			map[string]any{"apiGroups": []any{"rbac.authorization.k8s.io"}, "resources": []any{"clusterroles", "clusterrolebindings", "roles", "rolebindings"}, "verbs": read},
			map[string]any{"apiGroups": []any{"metrics.k8s.io"}, "resources": []any{"nodes", "pods"}, "verbs": read},
		}},
		clusterRoleBinding(impersonator, impersonator, panelAccount),
		clusterRoleBinding("server-panel:view", "view", panelAccount),
		clusterRoleBinding("server-panel:cluster-reader", clusterReader, panelAccount),
		clusterRoleBinding("sp:admin", "cluster-admin", group(GroupAdmin)),
		{"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "ClusterRole", "metadata": meta(memberReader, ""), "rules": []any{
			map[string]any{"apiGroups": []any{""}, "resources": []any{"nodes", "namespaces", "persistentvolumes"}, "verbs": read},
			map[string]any{"apiGroups": []any{"storage.k8s.io"}, "resources": []any{"storageclasses", "csidrivers"}, "verbs": read},
			map[string]any{"apiGroups": []any{"networking.k8s.io"}, "resources": []any{"ingressclasses"}, "verbs": read},
			map[string]any{"apiGroups": []any{"apiextensions.k8s.io"}, "resources": []any{"customresourcedefinitions"}, "verbs": read},
			map[string]any{"apiGroups": []any{"metrics.k8s.io"}, "resources": []any{"nodes"}, "verbs": read},
		}},
		clusterRoleBinding("sp:view", "view", group(GroupReadOnly)),
		clusterRoleBinding("sp:cluster-reader", clusterReader, group(GroupReadOnly)),
		clusterRoleBinding(memberReader, memberReader, group(GroupOperator)),
		{"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "RoleBinding", "metadata": meta("server-panel", SystemNamespace),
			"roleRef":  map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "ClusterRole", "name": "admin"},
			"subjects": []any{panelAccount}},
	}
}

const rbacRevisionKey = "server-panel.io/rbac-revision"

// impersonatorRole lets server-panel act as panel users and the three sp:
// groups. RBAC cannot match a "sp:" prefix, so the users are listed one by
// one (syncImpersonation keeps the list equal to the panel's accounts);
// nil, only while a cluster is being set up, allows any user.
func impersonatorRole(users []string) map[string]any {
	usersRule := map[string]any{"apiGroups": []any{""}, "resources": []any{"users"}, "verbs": []any{"impersonate"}}
	if users != nil {
		names := make([]any, len(users))
		for index, name := range users {
			names[index] = name
		}
		usersRule["resourceNames"] = names
	}
	return map[string]any{"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "ClusterRole",
		"metadata": map[string]any{"name": impersonator, "labels": panelLabels, "annotations": map[string]any{rbacRevisionKey: RBACRevision}},
		"rules": []any{usersRule,
			map[string]any{"apiGroups": []any{""}, "resources": []any{"groups"}, "verbs": []any{"impersonate"}, "resourceNames": []any{GroupAdmin, GroupOperator, GroupReadOnly}},
		}}
}

// panelIdentity is the panel's own identity for its maintenance writes.
var panelIdentity = &Identity{User: "sp:" + ServiceAccount, Groups: []string{GroupAdmin}}

// impersonationUsers are the cluster identities of the panel's accounts,
// plus the panel's own and the registration check's; nil when the account
// list cannot be read (the role is then left as it is, never emptied).
func (s *Service) impersonationUsers(ctx context.Context) []string {
	accounts := s.UserNames(ctx)
	if len(accounts) == 0 {
		return nil
	}
	names := []string{"sp:" + ServiceAccount, "sp:bootstrap-check"}
	for _, name := range accounts {
		if name = strings.TrimSpace(name); name != "" && !contains(names, "sp:"+name) {
			names = append(names, "sp:"+name)
		}
	}
	sort.Strings(names)
	return names
}

// impersonationSynced remembers the last list written per cluster.
var impersonationSynced sync.Map

// syncImpersonation narrows the impersonator role to the panel's accounts,
// so a deleted account's identity can no longer be used at all. It reports
// whether the role changed.
func (s *Service) syncImpersonation(ctx context.Context, cluster Cluster, client *Client, force bool) bool {
	if s.UserNames == nil {
		return false
	}
	want := s.impersonationUsers(ctx)
	if want == nil {
		return false
	}
	key := strings.Join(want, ",")
	if last, ok := impersonationSynced.Load(cluster.ID); ok && last == key && !force {
		return false
	}
	roles, _ := LookupResource("clusterroles")
	var role map[string]any
	if err := client.Do(ctx, Request{Path: roles.Path("", impersonator)}, &role); err != nil {
		return false
	}
	var current []string
	for _, entry := range anyList(role["rules"]) {
		rule, _ := entry.(map[string]any)
		if contains(stringList(rule["resources"]), "users") {
			current = stringList(rule["resourceNames"])
		}
	}
	sort.Strings(current)
	if current != nil && strings.Join(current, ",") == key {
		impersonationSynced.Store(cluster.ID, key)
		return false
	}
	if err := ApplyAs(ctx, client, panelIdentity, impersonatorRole(want), false); err != nil {
		return false
	}
	impersonationSynced.Store(cluster.ID, key)
	return true
}

func stringList(value any) []string {
	var out []string
	for _, item := range anyList(value) {
		if text, ok := item.(string); ok {
			out = append(out, text)
		}
	}
	return out
}

// rbacUpgraded remembers the clusters whose roles were checked in this run.
var rbacUpgraded sync.Map

// upgradeRBAC re-applies the panel's roles and bindings to a cluster set up
// by an older version (its impersonator role carries an older revision).
// The server-panel account does it as an administrator identity.
func (s *Service) upgradeRBAC(ctx context.Context, cluster Cluster, client *Client) {
	if _, done := rbacUpgraded.Load(cluster.ID); done {
		return
	}
	roles, _ := LookupResource("clusterroles")
	var role map[string]any
	if err := client.Do(ctx, Request{Path: roles.Path("", impersonator)}, &role); err != nil {
		return
	}
	if str(role, "metadata", "annotations", rbacRevisionKey) == RBACRevision {
		rbacUpgraded.Store(cluster.ID, true)
		return
	}
	for _, object := range BootstrapObjects() {
		switch object["kind"] {
		case "ClusterRole", "ClusterRoleBinding", "RoleBinding":
			if err := ApplyAs(ctx, client, panelIdentity, object, false); err != nil {
				return
			}
		}
	}
	forgetMembers(cluster.ID)
	s.reviews.Range(func(key, _ any) bool { s.reviews.Delete(key); return true })
	impersonationSynced.Delete(cluster.ID) // the users rule was widened again
	rbacUpgraded.Store(cluster.ID, true)
}

// AgentBootstrapScript runs as root on a cluster node. It finds the local
// admin kubeconfig (which never leaves the node), tightens it to 600,
// applies BootstrapObjects and prints the server-panel token, CA and the API
// server address. Lines stay short: the script is typed into a terminal.
func AgentBootstrapScript() (string, error) {
	list := map[string]any{"apiVersion": "v1", "kind": "List", "items": BootstrapObjects()}
	data, err := json.Marshal(list)
	if err != nil {
		return "", err
	}
	var packed bytes.Buffer
	writer := gzip.NewWriter(&packed)
	_, _ = writer.Write(data)
	_ = writer.Close()
	encoded := base64.StdEncoding.EncodeToString(packed.Bytes())
	var lines []string
	for len(encoded) > 76 {
		lines = append(lines, encoded[:76])
		encoded = encoded[76:]
	}
	lines = append(lines, encoded)
	return strings.Join([]string{
		`KC=/etc/rancher/k3s/k3s.yaml`,
		`if [ "$(id -u)" != 0 ]; then echo "@@ERROR root"; exit 3; fi`,
		// A K3s that was just installed or restarted writes its kubeconfig
		// and opens the API a little later: wait for both.
		`if [ -x /usr/local/bin/k3s ]; then systemctl is-active -q k3s 2>/dev/null || systemctl start k3s 2>/dev/null; i=0; while [ ! -f $KC ] && [ $i -lt 60 ]; do sleep 2; i=$((i+2)); done; fi`,
		`if [ -x /usr/local/bin/k3s ] && [ -f $KC ]; then K="/usr/local/bin/k3s kubectl --kubeconfig $KC"`,
		`elif [ -f /etc/kubernetes/admin.conf ] && command -v kubectl >/dev/null 2>&1; then KC=/etc/kubernetes/admin.conf; K="kubectl --kubeconfig $KC"`,
		`else echo "@@ERROR nocluster"; exit 3; fi`,
		`chmod 600 $KC`,
		`i=0; until $K get --raw /readyz >/dev/null 2>&1; do i=$((i+3)); if [ $i -ge 90 ]; then echo "@@ERROR notready $($K get --raw /readyz 2>&1 | tail -n 1 | cut -c1-300)"; exit 4; fi; sleep 3; done`,
		`U=/etc/systemd/system/k3s.service`,
		`if [ -f $U ] && grep -q "'--write-kubeconfig-mode'" $U; then sed -i "/'--write-kubeconfig-mode'/{n;s/'644'/'600'/}" $U; systemctl daemon-reload; fi`,
		`F=$(mktemp); base64 -d <<'SPB' | gunzip > $F`,
		strings.Join(lines, "\n"),
		`SPB`,
		`O=$($K apply -f $F 2>&1 >/dev/null); R=$?; rm -f $F`,
		`if [ $R != 0 ]; then echo "@@ERROR apply $(echo "$O" | tail -n 2 | tr '\n' ' ' | cut -c1-400)"; exit 4; fi`,
		`T=""; i=0`,
		`while [ $i -lt 30 ]; do T=$($K -n ` + SystemNamespace + ` get secret ` + TokenSecret + ` -o jsonpath='{.data.token}' 2>/dev/null); [ -n "$T" ] && break; sleep 1; i=$((i+1)); done`,
		`[ -n "$T" ] || { echo "@@ERROR token"; exit 4; }`,
		`echo "@@SERVER $($K config view --minify -o jsonpath='{.clusters[0].cluster.server}')"`,
		`echo "@@CA $($K -n ` + SystemNamespace + ` get secret ` + TokenSecret + ` -o jsonpath='{.data.ca\.crt}')"`,
		`echo "@@TOKEN $T"`,
	}, "\n"), nil
}

// Credentials are what the panel keeps for a cluster.
type Credentials struct {
	Server string
	CA     []byte
	Token  string
}

// ParseAgentBootstrap reads the script output.
func ParseAgentBootstrap(output string) (Credentials, error) {
	var credentials Credentials
	for _, line := range strings.Split(strings.ReplaceAll(output, "\r", ""), "\n") {
		key, value, _ := strings.Cut(strings.TrimSpace(line), " ")
		value = strings.TrimSpace(value)
		switch key {
		case "@@ERROR":
			code, detail, _ := strings.Cut(value, " ")
			if detail = strings.TrimSpace(detail); detail != "" {
				detail = "：" + detail
			}
			switch code {
			case "root":
				return credentials, errors.New("需要以 root 身份执行（Agent 需要安装 root 代理，直连主机需要 root 账号） / root is required")
			case "nocluster":
				return credentials, errors.New("这台主机上没有找到 K3s 或 kubeadm 集群，可以先在软件市场一键安装 K3s / no K3s or kubeadm cluster on this host")
			case "apply":
				return credentials, errors.New("在集群里创建面板账号失败" + detail + " / creating the panel account failed")
			case "notready":
				return credentials, errors.New("K3s 的 API 在 90 秒内没有就绪（刚安装或重启时稍后再试，仍失败请看 journalctl -u k3s）" + detail + " / the API server is not ready")
			default:
				return credentials, errors.New("集群没有生成面板账号的令牌 / the cluster did not issue the account token")
			}
		case "@@SERVER":
			credentials.Server = value
		case "@@CA":
			ca, err := base64.StdEncoding.DecodeString(value)
			if err != nil {
				return credentials, errors.New("invalid cluster CA")
			}
			credentials.CA = ca
		case "@@TOKEN":
			token, err := base64.StdEncoding.DecodeString(value)
			if err != nil {
				return credentials, errors.New("invalid token")
			}
			credentials.Token = strings.TrimSpace(string(token))
		}
	}
	if credentials.Server == "" || credentials.Token == "" || len(credentials.CA) == 0 {
		return credentials, errors.New("初始化脚本没有返回完整的连接信息 / the bootstrap output is incomplete")
	}
	return credentials, nil
}

// BootstrapDirect applies BootstrapObjects with an administrator's
// credentials (an imported kubeconfig) and returns the server-panel
// credentials; the administrator's credentials are not kept.
func BootstrapDirect(ctx context.Context, admin *Client, server string, ca []byte) (Credentials, error) {
	for _, object := range BootstrapObjects() {
		if err := ApplyAs(ctx, admin, nil, object, false); err != nil {
			return Credentials{}, fmt.Errorf("创建面板账号失败（导入的凭据需要集群管理员权限）：%w", err)
		}
	}
	secrets, _ := LookupResource("secrets")
	deadline := time.Now().Add(30 * time.Second)
	for {
		var secret struct {
			Data map[string]string `json:"data"`
		}
		err := admin.Do(ctx, Request{Path: secrets.Path(SystemNamespace, TokenSecret)}, &secret)
		if err == nil && secret.Data["token"] != "" {
			token, decodeErr := base64.StdEncoding.DecodeString(secret.Data["token"])
			if decodeErr != nil {
				return Credentials{}, decodeErr
			}
			if len(ca) == 0 {
				ca, _ = base64.StdEncoding.DecodeString(secret.Data["ca.crt"])
			}
			return Credentials{Server: server, CA: ca, Token: string(token)}, nil
		}
		if time.Now().After(deadline) {
			return Credentials{}, errors.New("集群没有生成面板账号的令牌 / the cluster did not issue the account token")
		}
		select {
		case <-ctx.Done():
			return Credentials{}, ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

// ApplyAs server-side-applies one object as the panel field manager.
func ApplyAs(ctx context.Context, client *Client, as *Identity, object map[string]any, dryRun bool) error {
	apiVersion, _ := object["apiVersion"].(string)
	kind, _ := object["kind"].(string)
	resource, ok := ResourceForKind(apiVersion, kind)
	if !ok {
		return fmt.Errorf("unsupported kind %s", kind)
	}
	metadata, _ := object["metadata"].(map[string]any)
	name, _ := metadata["name"].(string)
	namespace, _ := metadata["namespace"].(string)
	body, err := json.Marshal(object)
	if err != nil {
		return err
	}
	query := url.Values{"fieldManager": {FieldManager}, "force": {"true"}}
	if dryRun {
		query.Set("dryRun", "All")
	}
	return client.Do(ctx, Request{Method: "PATCH", Path: resource.Path(namespace, name), Query: query, Body: body, ContentType: "application/apply-patch+yaml", As: as}, nil)
}
