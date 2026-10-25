package k8s

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// A project is a namespace with a resource quota, default limits and
// members. Membership is a RoleBinding to the member's cluster identity
// (sp:<username>), so the cluster itself enforces it.

const (
	projectQuota    = "sp-quota"
	projectDefaults = "sp-defaults"
	memberLabel     = "server-panel.io/member"
	revealSecrets   = "server-panel.io/reveal-secrets"
)

// Quota limits a project (empty fields mean no limit).
type Quota struct {
	CPU     string `json:"cpu"`
	Memory  string `json:"memory"`
	Pods    string `json:"pods"`
	Storage string `json:"storage"`
}

// Defaults apply to containers that set no requests/limits.
type Defaults struct {
	CPURequest    string `json:"cpuRequest"`
	MemoryRequest string `json:"memoryRequest"`
	CPULimit      string `json:"cpuLimit"`
	MemoryLimit   string `json:"memoryLimit"`
}

// Member is a panel user with a role in the project.
type Member struct {
	Username string `json:"username"`
	Role     string `json:"role"` // operator | viewer
	// Secrets lets an operator reveal Secret values in this project (each
	// reveal is audited). Kept as an annotation on the member's binding.
	Secrets bool `json:"secrets,omitempty"`
}

// Project is a namespace as the projects page shows it.
type Project struct {
	Name     string            `json:"name"`
	Phase    string            `json:"phase"`
	System   bool              `json:"system"`
	Quota    Quota             `json:"quota"`
	Used     map[string]string `json:"used"`
	Hard     map[string]string `json:"hard"`
	Defaults Defaults          `json:"defaults"`
	Members  []Member          `json:"members"`
	Created  string            `json:"created"`
}

// Projects lists namespaces with their quota usage and members.
func (s *Service) Projects(ctx context.Context, user hosts.User, clusterID string) ([]Project, error) {
	cluster, err := s.Cluster(ctx, user, clusterID)
	if err != nil {
		return nil, err
	}
	client, err := s.client(ctx, cluster)
	if err != nil {
		return nil, err
	}
	as := s.Identity(ctx, user)
	var namespaces, quotas, limits, bindings list
	var namespacesErr error
	var visible []string
	concurrently(
		func() { namespacesErr = client.Do(ctx, Request{Path: "/api/v1/namespaces", As: as}, &namespaces) },
		func() {
			_ = client.Do(ctx, Request{Path: "/api/v1/resourcequotas", Query: url.Values{"limit": {"1000"}}, As: as}, &quotas)
		},
		func() {
			_ = client.Do(ctx, Request{Path: "/api/v1/limitranges", Query: url.Values{"limit": {"1000"}}, As: as}, &limits)
		},
		// Member bindings are read as the panel account: members cannot read
		// RoleBindings, but may see who else works in their projects.
		func() {
			_ = client.Do(ctx, Request{Path: "/apis/rbac.authorization.k8s.io/v1/rolebindings", Query: url.Values{"labelSelector": {memberLabel}, "limit": {"2000"}}}, &bindings)
		},
		func() {
			if user.Role == RoleMember {
				visible = s.memberNamespaces(ctx, cluster, s.username(ctx, user))
			}
		},
	)
	if namespacesErr != nil {
		return nil, translate(namespacesErr)
	}
	byName := map[string]*Project{}
	var out []Project
	for _, item := range namespaces.Items {
		name := str(item, "metadata", "name")
		if user.Role == RoleMember && !contains(visible, name) {
			continue // members see only their own projects
		}
		out = append(out, Project{Name: name, Phase: str(item, "status", "phase"), System: SystemNamespaces[name], Used: map[string]string{}, Hard: map[string]string{}, Members: []Member{}, Created: str(item, "metadata", "creationTimestamp")})
	}
	for index := range out {
		byName[out[index].Name] = &out[index]
	}
	for _, quota := range quotas.Items {
		project := byName[str(quota, "metadata", "namespace")]
		if project == nil {
			continue
		}
		for _, field := range []string{"hard", "used"} {
			values, _ := dig(quota, "status", field).(map[string]any)
			for key, value := range values {
				if field == "hard" {
					project.Hard[key] = fmt.Sprint(value)
				} else {
					project.Used[key] = fmt.Sprint(value)
				}
			}
		}
		if str(quota, "metadata", "name") == projectQuota {
			project.Quota = Quota{CPU: str(quota, "spec", "hard", "limits.cpu"), Memory: str(quota, "spec", "hard", "limits.memory"), Pods: str(quota, "spec", "hard", "pods"), Storage: str(quota, "spec", "hard", "requests.storage")}
		}
	}
	for _, limit := range limits.Items {
		project := byName[str(limit, "metadata", "namespace")]
		if project == nil || str(limit, "metadata", "name") != projectDefaults {
			continue
		}
		for _, entry := range anyList(dig(limit, "spec", "limits")) {
			item := entry.(map[string]any)
			if str(item, "type") == "Container" {
				project.Defaults = Defaults{CPURequest: str(item, "defaultRequest", "cpu"), MemoryRequest: str(item, "defaultRequest", "memory"), CPULimit: str(item, "default", "cpu"), MemoryLimit: str(item, "default", "memory")}
			}
		}
	}
	for _, binding := range bindings.Items {
		project := byName[str(binding, "metadata", "namespace")]
		if project == nil {
			continue
		}
		role := "viewer"
		if str(binding, "roleRef", "name") == "edit" {
			role = "operator"
		}
		for _, entry := range anyList(binding["subjects"]) {
			subject := entry.(map[string]any)
			if username, ok := strings.CutPrefix(str(subject, "name"), "sp:"); ok && str(subject, "kind") == "User" {
				project.Members = append(project.Members, Member{Username: username, Role: role, Secrets: role == "operator" && str(binding, "metadata", "annotations", revealSecrets) == "true"})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].System != out[j].System {
			return !out[i].System
		}
		return out[i].Name < out[j].Name
	})
	return out, nil
}

// ProjectInput creates or updates a project.
type ProjectInput struct {
	Name     string
	Quota    Quota
	Defaults Defaults
	Members  []Member
}

// quantitySyntax is a Kubernetes resource quantity without a sign: "500m",
// "0.5", "1", "256Mi", "1e3".
var quantitySyntax = regexp.MustCompile(`^(\d+(\.\d*)?|\.\d+)([KMGTPE]i|[numkMGTPE]|[eE][+-]?\d+)?$`)

// validQuantity accepts an empty value (no limit) or a quantity as the API
// server parses it. It used to borrow the storage byte parser, which knew
// no "m" suffix and truncated "0.5" to 0, so a CPU limit of "500m" (the
// form's own example) was refused.
func validQuantity(value string) bool {
	return value == "" || quantitySyntax.MatchString(value)
}

// tenthCPU is a tenth of a CPU quantity in millicores (at least 10m).
func tenthCPU(limit string) string {
	millis := quotaValue("cpu", limit) / 10
	if millis < 10 {
		millis = 10
	}
	return strconv.FormatInt(millis, 10) + "m"
}

// tenthMemory is a tenth of a memory quantity in MiB (at least 16Mi).
func tenthMemory(limit string) string {
	mib := quantityBytes(limit) / 10 / (1 << 20)
	if mib < 16 {
		mib = 16
	}
	return strconv.FormatInt(mib, 10) + "Mi"
}

// ProjectObjects builds the namespace, quota, defaults and member bindings;
// they go through the normal pipeline (administrators only).
func (s *Service) ProjectObjects(ctx context.Context, user hosts.User, clusterID string, input ProjectInput) ([]map[string]any, []string, error) {
	if user.Role != RoleAdmin {
		return nil, nil, ErrDenied
	}
	if _, err := s.Cluster(ctx, user, clusterID); err != nil {
		return nil, nil, err
	}
	if !namespaceName.MatchString(input.Name) || SystemNamespaces[input.Name] {
		return nil, nil, fmt.Errorf("%w: invalid project name", ErrInvalid)
	}
	for _, value := range []string{input.Quota.CPU, input.Quota.Memory, input.Quota.Pods, input.Quota.Storage, input.Defaults.CPURequest, input.Defaults.MemoryRequest, input.Defaults.CPULimit, input.Defaults.MemoryLimit} {
		if !validQuantity(value) {
			return nil, nil, fmt.Errorf("%w: invalid quantity %q", ErrInvalid, value)
		}
	}
	labels := map[string]any{"app.kubernetes.io/managed-by": "server-panel"}
	objects := []map[string]any{{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": input.Name, "labels": labels}}}
	hard := map[string]any{}
	for key, value := range map[string]string{"limits.cpu": input.Quota.CPU, "limits.memory": input.Quota.Memory, "pods": input.Quota.Pods, "requests.storage": input.Quota.Storage} {
		if value != "" {
			hard[key] = value
		}
	}
	// Removing a quota or default is a delete, listed for the caller.
	var removals []string
	if len(hard) > 0 {
		objects = append(objects, map[string]any{"apiVersion": "v1", "kind": "ResourceQuota", "metadata": map[string]any{"name": projectQuota, "namespace": input.Name, "labels": labels}, "spec": map[string]any{"hard": hard}})
	} else {
		removals = append(removals, "resourcequotas/"+projectQuota)
	}
	defaults := map[string]any{"type": "Container"}
	// A limit without a request would make Kubernetes reserve the whole
	// limit for every container (it copies default to defaultRequest): a
	// default CPU limit of 1 let a 2-core node hold two pods. The request
	// defaults to a tenth of the limit instead.
	if input.Defaults.CPURequest == "" && input.Defaults.CPULimit != "" {
		input.Defaults.CPURequest = tenthCPU(input.Defaults.CPULimit)
	}
	if input.Defaults.MemoryRequest == "" && input.Defaults.MemoryLimit != "" {
		input.Defaults.MemoryRequest = tenthMemory(input.Defaults.MemoryLimit)
	}
	if input.Defaults.CPURequest != "" || input.Defaults.MemoryRequest != "" {
		request := map[string]any{}
		if input.Defaults.CPURequest != "" {
			request["cpu"] = input.Defaults.CPURequest
		}
		if input.Defaults.MemoryRequest != "" {
			request["memory"] = input.Defaults.MemoryRequest
		}
		defaults["defaultRequest"] = request
	}
	if input.Defaults.CPULimit != "" || input.Defaults.MemoryLimit != "" {
		limit := map[string]any{}
		if input.Defaults.CPULimit != "" {
			limit["cpu"] = input.Defaults.CPULimit
		}
		if input.Defaults.MemoryLimit != "" {
			limit["memory"] = input.Defaults.MemoryLimit
		}
		defaults["default"] = limit
	}
	if len(defaults) > 1 {
		objects = append(objects, map[string]any{"apiVersion": "v1", "kind": "LimitRange", "metadata": map[string]any{"name": projectDefaults, "namespace": input.Name, "labels": labels}, "spec": map[string]any{"limits": []any{defaults}}})
	} else {
		removals = append(removals, "limitranges/"+projectDefaults)
	}
	seen := map[string]bool{}
	for _, member := range input.Members {
		if !memberName.MatchString(member.Username) || seen[member.Username] {
			return nil, nil, fmt.Errorf("%w: invalid member %q", ErrInvalid, member.Username)
		}
		seen[member.Username] = true
		role := "view"
		if member.Role == "operator" {
			role = "edit"
		}
		metadata := map[string]any{"name": memberBinding(member.Username), "namespace": input.Name, "labels": map[string]any{"app.kubernetes.io/managed-by": "server-panel", memberLabel: "true"}}
		if member.Secrets && role == "edit" {
			metadata["annotations"] = map[string]any{revealSecrets: "true"}
		}
		objects = append(objects, map[string]any{"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "RoleBinding",
			"metadata": metadata,
			"roleRef":  map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "ClusterRole", "name": role},
			"subjects": []any{map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "User", "name": "sp:" + member.Username}}})
	}
	return objects, removals, nil
}

// SyncProjectRemovals deletes what a saved project no longer has: the
// quota or defaults that were cleared, and members that were removed.
func (s *Service) SyncProjectRemovals(ctx context.Context, user hosts.User, clusterID, namespace string, removals []string, members []Member) error {
	cluster, err := s.Cluster(ctx, user, clusterID)
	if err != nil {
		return err
	}
	client, err := s.client(ctx, cluster)
	if err != nil {
		return err
	}
	as := s.Identity(ctx, user)
	for _, removal := range removals {
		kind, name, _ := strings.Cut(removal, "/")
		resource, _ := LookupResource(kind)
		if err := client.Do(ctx, Request{Method: "DELETE", Path: resource.Path(namespace, name), As: as}, nil); err != nil && !IsStatus(err, 404) {
			return translate(err)
		}
	}
	keep := map[string]bool{}
	for _, member := range members {
		keep[memberBinding(member.Username)] = true
	}
	bindings, _ := LookupResource("rolebindings")
	var existing list
	if err := client.Do(ctx, Request{Path: bindings.Path(namespace, ""), Query: url.Values{"labelSelector": {memberLabel}}, As: as}, &existing); err != nil {
		return translate(err)
	}
	for _, binding := range existing.Items {
		name := str(binding, "metadata", "name")
		if !keep[name] {
			if err := client.Do(ctx, Request{Method: "DELETE", Path: bindings.Path(namespace, name), As: as}, nil); err != nil && !IsStatus(err, 404) {
				return translate(err)
			}
			s.audit(ctx, user, "k8s.project.member.remove", cluster, "success", namespace+"/"+name)
		}
	}
	forgetMembers(cluster.ID)
	return nil
}

// DeleteProject deletes a namespace and everything in it; the caller
// must repeat the name.
func (s *Service) DeleteProject(ctx context.Context, user hosts.User, clusterID, name, confirmName string) error {
	if user.Role != RoleAdmin {
		return ErrDenied
	}
	if name != confirmName || SystemNamespaces[name] || name == "default" {
		return fmt.Errorf("%w: type the project name to confirm (system projects and default cannot be deleted)", ErrInvalid)
	}
	defer forgetMembers(clusterID)
	return s.Delete(ctx, user, clusterID, Target{Resource: "namespaces", Name: name}, DeleteConfirm{DataLoss: true, Name: confirmName})
}

func memberBinding(username string) string {
	return trimName("sp-member-"+strings.ToLower(strings.NewReplacer("_", "-", ".", "-", "@", "-").Replace(username)), 63)
}

var (
	namespaceName = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$`)
	memberName    = regexp.MustCompile(`^[A-Za-z0-9._@-]{1,64}$`)
)

type membership struct {
	// namespaces of each member (username -> projects it is bound to).
	namespaces map[string][]string
	at         time.Time
}

var memberships sync.Map // cluster ID -> membership

// forgetMembers drops a cluster's cached memberships after a project's
// members changed.
func forgetMembers(clusterID string) { memberships.Delete(clusterID) }

// memberNamespaces lists the projects a panel user is bound to in the
// cluster (read as the panel account, cached for two minutes).
func (s *Service) memberNamespaces(ctx context.Context, cluster Cluster, username string) []string {
	if cached, ok := memberships.Load(cluster.ID); ok && time.Since(cached.(membership).at) < 2*time.Minute {
		return cached.(membership).namespaces[username]
	}
	if cluster.Status == StatusOffline {
		return nil
	}
	client, err := s.client(ctx, cluster)
	if err != nil {
		return nil
	}
	checkCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var bindings list
	if client.Do(checkCtx, Request{Path: "/apis/rbac.authorization.k8s.io/v1/rolebindings", Query: url.Values{"labelSelector": {memberLabel}, "limit": {"2000"}}}, &bindings) != nil {
		return nil
	}
	namespaces := map[string][]string{}
	for _, binding := range bindings.Items {
		namespace := str(binding, "metadata", "namespace")
		for _, entry := range anyList(binding["subjects"]) {
			if username, ok := strings.CutPrefix(str(entry.(map[string]any), "name"), "sp:"); ok && !contains(namespaces[username], namespace) {
				namespaces[username] = append(namespaces[username], namespace)
			}
		}
	}
	for username := range namespaces {
		sort.Strings(namespaces[username])
	}
	memberships.Store(cluster.ID, membership{namespaces: namespaces, at: time.Now()})
	return namespaces[username]
}

// isMember reports whether the user is bound to any project of the cluster.
func (s *Service) isMember(ctx context.Context, user hosts.User, cluster Cluster) bool {
	return len(s.memberNamespaces(ctx, cluster, s.username(ctx, user))) > 0
}

// username is the panel user's name (its cluster identity is sp:<name>).
func (s *Service) username(ctx context.Context, user hosts.User) string {
	if s.UserName != nil {
		if resolved := strings.TrimSpace(s.UserName(ctx, user.ID)); resolved != "" {
			return resolved
		}
	}
	return user.ID
}

// visibleNamespaces is what a user may see of the data the panel reads as
// its own account (monitoring, alerts, volumes): everything (all) for
// administrators and read-only users, a member's projects otherwise.
func (s *Service) visibleNamespaces(ctx context.Context, user hosts.User, cluster Cluster) (all bool, namespaces []string) {
	if user.Role != RoleMember {
		return true, nil
	}
	return false, s.memberNamespaces(ctx, cluster, s.username(ctx, user))
}

// scopeFor tells the cluster's client which namespaces a member may read:
// members have no cluster-wide read, only their projects.
func (s *Service) scopeFor(cluster Cluster) func(context.Context, *Identity) ([]string, bool) {
	return func(ctx context.Context, as *Identity) ([]string, bool) {
		if !contains(as.Groups, GroupOperator) {
			return nil, false
		}
		return s.memberNamespaces(ctx, cluster, strings.TrimPrefix(as.User, "sp:")), true
	}
}
