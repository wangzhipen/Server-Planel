package logship

import (
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

// K8s API Server audit (LA6). k3s servers the panel installed write the
// audit log at K8sAuditLogPath under the policy in K8sAuditPolicy; the node
// Agent follows the file and ships one event per recorded request.
const (
	KindK8sWrite      = "k8s_write"
	KindK8sDelete     = "k8s_delete"
	KindK8sSecretRead = "k8s_secret_read"
	KindK8sRBAC       = "k8s_rbac"
	KindK8sExec       = "k8s_exec"

	SourceK8sAudit = "k8s-audit"

	K8sAuditDir        = "/var/lib/rancher/k3s/server/logs"
	K8sAuditLogPath    = K8sAuditDir + "/audit.log"
	K8sAuditPolicyPath = "/var/lib/rancher/k3s/server/audit-policy.yaml"
	// K8sAuditDropIn is the k3s config drop-in that turns auditing on.
	K8sAuditDropIn = "/etc/rancher/k3s/config.yaml.d/60-server-panel-audit.yaml"
)

// K8sAuditPolicy records writes, Secret and RBAC reads and exec/attach at
// Metadata level (never request bodies, so no Secret value reaches the log),
// and drops watch traffic, health probes, leases, events and the cluster's
// own controllers.
const K8sAuditPolicy = `apiVersion: audit.k8s.io/v1
kind: Policy
omitStages: ["RequestReceived"]
rules:
  - level: None
    verbs: ["watch"]
  - level: None
    nonResourceURLs: ["/healthz*", "/livez*", "/readyz*", "/version", "/metrics", "/openapi*", "/api*"]
  - level: None
    users: ["system:kube-proxy", "system:kube-scheduler", "system:kube-controller-manager", "system:apiserver", "system:k3s-controller", "system:k3s-supervisor", "system:cloud-controller-manager"]
  - level: None
    userGroups: ["system:nodes"]
  - level: None
    resources:
      - group: "coordination.k8s.io"
        resources: ["leases"]
      - group: ""
        resources: ["events"]
      - group: "events.k8s.io"
        resources: ["events"]
      - group: "authentication.k8s.io"
        resources: ["tokenreviews"]
      - group: "authorization.k8s.io"
  - level: None
    userGroups: ["system:serviceaccounts:kube-system"]
  - level: Metadata
    resources:
      - group: ""
        resources: ["secrets"]
      - group: "rbac.authorization.k8s.io"
  - level: Metadata
    resources:
      - group: ""
        resources: ["pods/exec", "pods/attach", "pods/portforward"]
  - level: Metadata
    verbs: ["create", "update", "patch", "delete", "deletecollection"]
  - level: None
`

// K8sAuditDropInBody is the k3s config drop-in that points kube-apiserver at
// the policy and keeps 7 days / 5 files of 100 MiB.
const K8sAuditDropInBody = `# server-panel: Kubernetes API audit log (LA6)
kube-apiserver-arg+:
  - "audit-policy-file=` + K8sAuditPolicyPath + `"
  - "audit-log-path=` + K8sAuditLogPath + `"
  - "audit-log-maxage=7"
  - "audit-log-maxbackup=5"
  - "audit-log-maxsize=100"
`

// K8sAuditEnableScript writes the policy and the drop-in (POSIX sh, no
// tabs). It runs before a k3s install or a k3s restart.
func K8sAuditEnableScript() string {
	return strings.Join([]string{
		"mkdir -p /etc/rancher/k3s/config.yaml.d " + K8sAuditDir,
		"cat > " + K8sAuditPolicyPath + " <<'SPEOF'",
		strings.TrimRight(K8sAuditPolicy, "\n"),
		"SPEOF",
		"cat > " + K8sAuditDropIn + " <<'SPEOF'",
		strings.TrimRight(K8sAuditDropInBody, "\n"),
		"SPEOF",
		"chmod 600 " + K8sAuditPolicyPath + " " + K8sAuditDropIn,
	}, "\n")
}

type k8sAuditLine struct {
	Level      string `json:"level"`
	AuditID    string `json:"auditID"`
	Stage      string `json:"stage"`
	RequestURI string `json:"requestURI"`
	Verb       string `json:"verb"`
	User       struct {
		Username string   `json:"username"`
		Groups   []string `json:"groups"`
	} `json:"user"`
	ImpersonatedUser *struct {
		Username string `json:"username"`
	} `json:"impersonatedUser"`
	SourceIPs []string `json:"sourceIPs"`
	UserAgent string   `json:"userAgent"`
	ObjectRef *struct {
		Resource    string `json:"resource"`
		Namespace   string `json:"namespace"`
		Name        string `json:"name"`
		APIGroup    string `json:"apiGroup"`
		Subresource string `json:"subresource"`
	} `json:"objectRef"`
	ResponseStatus *struct {
		Code int `json:"code"`
	} `json:"responseStatus"`
	StageTimestamp string `json:"stageTimestamp"`
}

// K8sPanelAccount reports whether username is the panel's own service
// account (server-panel in server-panel-system).
func K8sPanelAccount(username string) bool {
	return username == "system:serviceaccount:server-panel-system:server-panel"
}

// k8sSystemActor is the cluster acting on itself: nodes, controllers and
// kube-system service accounts.
func k8sSystemActor(username string) bool {
	if strings.HasPrefix(username, "system:serviceaccount:kube-system:") || strings.HasPrefix(username, "system:node:") {
		return true
	}
	return strings.HasPrefix(username, "system:") && !strings.HasPrefix(username, "system:serviceaccount:") && username != "system:admin" && username != "system:anonymous"
}

// K8sAuditLine parses one line of the API Server audit log.
func K8sAuditLine(line string, now time.Time) (protocol.LogEvent, bool) {
	line = strings.TrimSpace(line)
	if !strings.HasPrefix(line, "{") {
		return protocol.LogEvent{}, false
	}
	var entry k8sAuditLine
	if json.Unmarshal([]byte(line), &entry) != nil || entry.Stage == "RequestReceived" || entry.ObjectRef == nil || entry.ObjectRef.Resource == "" {
		return protocol.LogEvent{}, false
	}
	ref := entry.ObjectRef
	resource := ref.Resource
	if ref.Subresource != "" {
		resource += "/" + ref.Subresource
	}
	verb := strings.ToLower(entry.Verb)
	var kind string
	switch {
	case resource == "pods/exec" || resource == "pods/attach" || resource == "pods/portforward":
		kind = KindK8sExec
	case ref.APIGroup == "rbac.authorization.k8s.io" && verb != "get" && verb != "list":
		kind = KindK8sRBAC
	case verb == "delete" || verb == "deletecollection":
		kind = KindK8sDelete
	case resource == "secrets" && (verb == "get" || verb == "list"):
		kind = KindK8sSecretRead
	case verb == "create" || verb == "update" || verb == "patch":
		kind = KindK8sWrite
	default:
		return protocol.LogEvent{}, false
	}
	user := entry.User.Username
	if k8sSystemActor(user) {
		return protocol.LogEvent{}, false
	}
	actor := user
	fields := map[string]string{"verb": verb, "resource": resource, "user": user}
	if entry.ImpersonatedUser != nil && entry.ImpersonatedUser.Username != "" {
		actor = entry.ImpersonatedUser.Username
		fields["impersonated"] = actor
	}
	if K8sPanelAccount(user) {
		fields["via"] = "panel"
		// The panel impersonates as "sp:<user>"; show the panel user.
		actor = strings.TrimPrefix(actor, "sp:")
	} else {
		fields["via"] = "outside"
	}
	if ref.APIGroup != "" {
		fields["group"] = ref.APIGroup
	}
	if ref.Namespace != "" {
		fields["namespace"] = ref.Namespace
	}
	if ref.Name != "" {
		fields["name"] = ref.Name
	}
	if entry.AuditID != "" {
		fields["auditId"] = entry.AuditID
	}
	if entry.UserAgent != "" {
		fields["userAgent"] = clipText(entry.UserAgent, 120)
	}
	outcome := success
	if entry.ResponseStatus != nil && entry.ResponseStatus.Code != 0 {
		fields["code"] = strconv.Itoa(entry.ResponseStatus.Code)
		if entry.ResponseStatus.Code >= 400 {
			outcome = failure
		}
	}
	target := resource
	if ref.Name != "" {
		target += "/" + ref.Name
	}
	if ref.Namespace != "" {
		target = ref.Namespace + "/" + target
	}
	origin := ""
	if len(entry.SourceIPs) > 0 {
		origin = entry.SourceIPs[0]
	}
	message := verb + " " + target
	event := ev(kind, actor, origin, target, outcome, message, fields)
	event.Time = now.UTC().Format(time.RFC3339Nano)
	if at, err := time.Parse(time.RFC3339Nano, entry.StageTimestamp); err == nil {
		event.Time = at.UTC().Format(time.RFC3339Nano)
	}
	return event, true
}

func clipText(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	return value[:limit]
}

// K8sAuditCollector follows the API Server audit log on a k3s server.
func K8sAuditCollector() *FileCollector {
	return &FileCollector{Name: SourceK8sAudit, Paths: []string{K8sAuditLogPath}, Parse: K8sAuditLine, MaxRead: 4 << 20, StartBack: 256 << 10}
}
