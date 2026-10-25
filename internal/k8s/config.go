package k8s

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"sort"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

var configKey = regexp.MustCompile(`^[-._a-zA-Z0-9]{1,253}$`)

// RevealSecret returns one Secret value in clear text: administrators, and
// operators the project granted it to; read with the user's own cluster
// identity, and every reveal is audited.
func (s *Service) RevealSecret(ctx context.Context, user hosts.User, clusterID, namespace, name, key string) (string, error) {
	if user.Role != RoleAdmin && user.Role != RoleMember {
		return "", fmt.Errorf("%w: only administrators can reveal secret values", ErrDenied)
	}
	cluster, err := s.Cluster(ctx, user, clusterID)
	if err != nil {
		return "", err
	}
	if !segment.MatchString(namespace) || !segment.MatchString(name) || !configKey.MatchString(key) {
		return "", ErrInvalid
	}
	client, err := s.client(ctx, cluster)
	if err != nil {
		return "", err
	}
	if user.Role != RoleAdmin && !s.mayRevealSecrets(ctx, client, s.username(ctx, user), namespace) {
		s.audit(ctx, user, "k8s.secret.reveal", cluster, "denied", fmt.Sprintf("%s/%s key %s", namespace, name, key))
		return "", fmt.Errorf("%w: the project does not let you view secret values; ask an administrator", ErrDenied)
	}
	var secret struct {
		Data map[string]string `json:"data"`
	}
	secrets, _ := LookupResource("secrets")
	if err := client.Do(ctx, Request{Path: secrets.Path(namespace, name), As: s.Identity(ctx, user)}, &secret); err != nil {
		return "", translate(err)
	}
	encoded, ok := secret.Data[key]
	if !ok {
		return "", ErrNotFound
	}
	value, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return "", err
	}
	s.audit(ctx, user, "k8s.secret.reveal", cluster, "success", fmt.Sprintf("%s/%s key %s", namespace, name, key))
	return string(value), nil
}

// mayRevealSecrets reads the member's binding in the project (as the panel
// account, fresh each time): an operator with the reveal grant.
func (s *Service) mayRevealSecrets(ctx context.Context, client *Client, username, namespace string) bool {
	bindings, _ := LookupResource("rolebindings")
	var binding map[string]any
	if client.Do(ctx, Request{Path: bindings.Path(namespace, memberBinding(username))}, &binding) != nil {
		return false
	}
	subjectMatches := false
	for _, entry := range anyList(binding["subjects"]) {
		subject := entry.(map[string]any)
		subjectMatches = subjectMatches || str(subject, "kind") == "User" && str(subject, "name") == "sp:"+username
	}
	return subjectMatches && str(binding, "roleRef", "name") == "edit" && str(binding, "metadata", "labels", memberLabel) == "true" &&
		str(binding, "metadata", "annotations", revealSecrets) == "true"
}

// ConfigInput changes a ConfigMap or Secret. Secret values are only ever
// sent for keys that change; untouched keys keep their stored value.
type ConfigInput struct {
	Kind      string // ConfigMap | Secret
	Namespace string
	Name      string
	Type      string            // Secret type for new secrets
	Set       map[string]string // keys to add or change
	Remove    []string          // keys to delete
	// Redeploy restarts the workloads that use it, so they read the new
	// values (by changing an annotation on their pod template).
	Redeploy bool
}

// ConfigUser is a workload that uses a ConfigMap or Secret.
type ConfigUser struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
	How  string `json:"how"` // env | envFrom | volume
}

// ConfigUsers finds the workloads in a namespace that use a config.
func (s *Service) ConfigUsers(ctx context.Context, user hosts.User, clusterID, kind, namespace, name string) ([]ConfigUser, error) {
	cluster, err := s.Cluster(ctx, user, clusterID)
	if err != nil {
		return nil, err
	}
	client, err := s.client(ctx, cluster)
	if err != nil {
		return nil, err
	}
	return s.configUsers(ctx, client, s.Identity(ctx, user), kind, namespace, name), nil
}

func (s *Service) configUsers(ctx context.Context, client *Client, as *Identity, kind, namespace, name string) []ConfigUser {
	var out []ConfigUser
	kinds := []string{"deployments", "statefulsets", "daemonsets", "cronjobs"}
	lists := make([]list, len(kinds))
	failed := make([]bool, len(kinds))
	fetches := make([]func(), len(kinds))
	for index, resourceName := range kinds {
		fetches[index] = func() {
			resource, _ := LookupResource(resourceName)
			failed[index] = client.Do(ctx, Request{Path: resource.Path(namespace, ""), Query: url.Values{"limit": {"500"}}, As: as}, &lists[index]) != nil
		}
	}
	concurrently(fetches...)
	for index, resourceName := range kinds {
		resource, _ := LookupResource(resourceName)
		if failed[index] {
			continue
		}
		for _, item := range lists[index].Items {
			item["kind"] = resource.Kind
			if how := usesConfig(item, kind, name); how != "" {
				out = append(out, ConfigUser{Kind: resource.Kind, Name: str(item, "metadata", "name"), How: how})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Kind+out[i].Name < out[j].Kind+out[j].Name })
	return out
}

func usesConfig(object map[string]any, kind, name string) string {
	refKey, volumeKey, volumeName := "configMapRef", "configMap", "name"
	keyRef := "configMapKeyRef"
	if kind == "Secret" {
		refKey, volumeKey, volumeName, keyRef = "secretRef", "secret", "secretName", "secretKeyRef"
	}
	for _, spec := range podSpecs(object) {
		for _, entry := range anyList(spec["volumes"]) {
			volume, _ := entry.(map[string]any)
			if str(volume, volumeKey, volumeName) == name {
				return "volume"
			}
			for _, source := range anyList(dig(volume, "projected", "sources")) {
				if str(source.(map[string]any), volumeKey, "name") == name {
					return "volume"
				}
			}
		}
		for _, key := range []string{"containers", "initContainers"} {
			for _, entry := range anyList(spec[key]) {
				container, _ := entry.(map[string]any)
				for _, from := range anyList(container["envFrom"]) {
					if str(from.(map[string]any), refKey, "name") == name {
						return "envFrom"
					}
				}
				for _, env := range anyList(container["env"]) {
					if str(env.(map[string]any), "valueFrom", keyRef, "name") == name {
						return "env"
					}
				}
			}
		}
	}
	return ""
}

// ConfigObjects builds the change: the config itself plus, with Redeploy,
// a pod-template annotation on each workload that uses it.
func (s *Service) ConfigObjects(ctx context.Context, user hosts.User, clusterID string, input ConfigInput) ([]map[string]any, error) {
	cluster, err := s.Cluster(ctx, user, clusterID)
	if err != nil {
		return nil, err
	}
	if (input.Kind != "ConfigMap" && input.Kind != "Secret") || !segment.MatchString(input.Namespace) || !segment.MatchString(input.Name) {
		return nil, ErrInvalid
	}
	for key := range input.Set {
		if !configKey.MatchString(key) {
			return nil, fmt.Errorf("%w: invalid key %q", ErrInvalid, key)
		}
	}
	object := map[string]any{"apiVersion": "v1", "kind": input.Kind, "metadata": map[string]any{"name": input.Name, "namespace": input.Namespace}}
	values := map[string]any{}
	for key, value := range input.Set {
		values[key] = value
	}
	// Server-side apply drops keys this field manager wrote before and no
	// longer sends, so every key that stays is sent: current values are
	// read here, as the user (Secret values never reach the browser).
	removed := map[string]bool{}
	for _, key := range input.Remove {
		removed[key] = true
	}
	kept := map[string]any{}
	if client, err := s.client(ctx, cluster); err == nil {
		resource, _ := ResourceForKind("v1", input.Kind)
		var current map[string]any
		if client.Do(ctx, Request{Path: resource.Path(input.Namespace, input.Name), As: s.Identity(ctx, user)}, &current) == nil {
			existing, _ := current["data"].(map[string]any)
			for key, value := range existing {
				if _, changed := values[key]; !changed && !removed[key] {
					kept[key] = value
				}
			}
		}
	}
	if input.Kind == "Secret" {
		if len(kept) > 0 {
			object["data"] = kept // already base64, as stored
		}
		if len(values) > 0 {
			object["stringData"] = values
		}
		if input.Type != "" {
			object["type"] = input.Type
		}
	} else {
		for key, value := range values {
			kept[key] = value
		}
		if len(kept) > 0 {
			object["data"] = kept
		}
	}
	objects := []map[string]any{object}
	if input.Redeploy {
		client, err := s.client(ctx, cluster)
		if err != nil {
			return nil, err
		}
		// The same change always gets the same stamp, so the applied objects
		// match the previewed ones.
		sum := sha256.Sum256([]byte(fmt.Sprint(input.Kind, input.Namespace, input.Name, input.Set, input.Remove)))
		stamp := hex.EncodeToString(sum[:6])
		for _, used := range s.configUsers(ctx, client, s.Identity(ctx, user), input.Kind, input.Namespace, input.Name) {
			resource, _ := ResourceForKind("", used.Kind)
			annotation := map[string]any{"metadata": map[string]any{"annotations": map[string]any{"server-panel.io/" + map[string]string{"ConfigMap": "configmap", "Secret": "secret"}[input.Kind] + "-" + trimName(input.Name, 40): stamp}}}
			spec := map[string]any{"template": annotation}
			if used.Kind == "CronJob" {
				spec = map[string]any{"jobTemplate": map[string]any{"spec": map[string]any{"template": annotation}}}
			}
			objects = append(objects, map[string]any{"apiVersion": resource.APIVersion(), "kind": used.Kind, "metadata": map[string]any{"name": used.Name, "namespace": input.Namespace}, "spec": spec})
		}
	}
	return objects, nil
}

// RemoveConfigKeys deletes keys from a ConfigMap or Secret (a JSON merge
// patch as the user, after the policy check).
func (s *Service) RemoveConfigKeys(ctx context.Context, user hosts.User, clusterID, kind, namespace, name string, keys []string) error {
	if len(keys) == 0 {
		return nil
	}
	cluster, err := s.Cluster(ctx, user, clusterID)
	if err != nil {
		return err
	}
	client, err := s.client(ctx, cluster)
	if err != nil {
		return err
	}
	object := map[string]any{"apiVersion": "v1", "kind": kind, "metadata": map[string]any{"name": name, "namespace": namespace}}
	if decision := Evaluate(s.PolicyFor(ctx, user, cluster, client), []map[string]any{object}); !decision.Allowed {
		return fmt.Errorf("%w: %s", ErrDenied, decision.Denials[0].En)
	}
	removed := map[string]any{}
	for _, key := range keys {
		if !configKey.MatchString(key) {
			return ErrInvalid
		}
		removed[key] = nil
	}
	patch := map[string]any{"data": removed}
	if kind == "ConfigMap" {
		patch["binaryData"] = removed
	}
	body, _ := json.Marshal(patch)
	resource, _ := ResourceForKind("v1", kind)
	err = client.Do(ctx, Request{Method: "PATCH", Path: resource.Path(namespace, name), Body: body, ContentType: "application/merge-patch+json", As: s.Identity(ctx, user)}, nil)
	outcome := "success"
	if err != nil {
		outcome = "failed"
	}
	s.audit(ctx, user, "k8s.config.remove-keys", cluster, outcome, fmt.Sprintf("%s %s/%s: %v", kind, namespace, name, keys))
	return translate(err)
}
