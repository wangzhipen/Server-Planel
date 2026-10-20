package ai

import (
	"context"
	"errors"
	"strings"
)

// K8sScope narrows what the K8s tools may touch for one call: the clusters
// and projects (namespaces) of an MCP token, and whether the token may only
// read. A read-only scope makes the tools act as the sp:readonly group in
// the cluster, whatever the user's panel role.
type K8sScope struct {
	Clusters []string `json:"clusters,omitempty"`
	Projects []string `json:"projects,omitempty"`
	ReadOnly bool     `json:"readOnly,omitempty"`
}

var ErrClusterNotAllowed = errors.New("this token is not allowed to use that cluster or project")

type k8sScopeKey struct{}

func WithK8sScope(ctx context.Context, scope K8sScope) context.Context {
	return context.WithValue(ctx, k8sScopeKey{}, scope)
}

// K8sScopeFrom returns the scope of the call, if it has one (MCP calls do;
// the panel's own assistant does not).
func K8sScopeFrom(ctx context.Context) (K8sScope, bool) {
	scope, ok := ctx.Value(k8sScopeKey{}).(K8sScope)
	return scope, ok
}

func (s K8sScope) bound() bool { return len(s.Clusters) > 0 || len(s.Projects) > 0 }

func (s K8sScope) AllowsCluster(id string) bool {
	return len(s.Clusters) == 0 || contains(s.Clusters, strings.TrimSpace(id))
}

// AllowsNamespace admits any namespace when no projects are set; with
// projects, only those (cluster-wide objects have no namespace and are
// refused).
func (s K8sScope) AllowsNamespace(namespace string) bool {
	return len(s.Projects) == 0 || contains(s.Projects, strings.TrimSpace(namespace))
}

func contains(list []string, value string) bool {
	for _, item := range list {
		if item == value {
			return true
		}
	}
	return false
}

// clusterParameter reports whether a tool's schema takes a clusterId.
func clusterParameter(parameters any) bool {
	schema, _ := parameters.(map[string]any)
	properties, _ := schema["properties"].(map[string]any)
	_, ok := properties["clusterId"]
	return ok
}

func (p MCPTokenPolicy) k8sScope(operate bool) K8sScope {
	return K8sScope{Clusters: p.Clusters, Projects: p.Projects, ReadOnly: !operate}
}
