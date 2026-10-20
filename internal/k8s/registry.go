package k8s

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// RegistryLabel marks image registry credentials the panel manages; the
// create wizard offers them as image pull secrets.
const (
	RegistryLabel      = "server-panel.io/registry"
	registryServerNote = "server-panel.io/registry-server"
	registryUserNote   = "server-panel.io/registry-user"
)

var registryServer = regexp.MustCompile(`^[a-z0-9]([-a-z0-9.]*[a-z0-9])?(:[0-9]{1,5})?(/[-a-z0-9._/]*)?$`)

// Registry is one dockerconfigjson Secret (the panel's or another tool's);
// only the server and user name are shown, never the password.
type Registry struct {
	Namespace string   `json:"namespace"`
	Name      string   `json:"name"`
	Servers   []string `json:"servers"`
	Username  string   `json:"username,omitempty"`
	Managed   bool     `json:"managed"`
}

// Registries lists the image registry credentials the user can read.
func (s *Service) Registries(ctx context.Context, user hosts.User, clusterID, namespace string) ([]Registry, error) {
	cluster, err := s.Cluster(ctx, user, clusterID)
	if err != nil {
		return nil, err
	}
	client, err := s.client(ctx, cluster)
	if err != nil {
		return nil, err
	}
	secrets, _ := LookupResource("secrets")
	var items list
	query := url.Values{"fieldSelector": {"type=kubernetes.io/dockerconfigjson"}, "limit": {"500"}}
	if err := client.Do(ctx, Request{Path: secrets.Path(namespace, ""), Query: query, As: s.Identity(ctx, user)}, &items); err != nil {
		return nil, translate(err)
	}
	out := []Registry{}
	for _, item := range items.Items {
		registry := Registry{Namespace: str(item, "metadata", "namespace"), Name: str(item, "metadata", "name"), Servers: []string{},
			Managed: str(item, "metadata", "labels", RegistryLabel) == "true", Username: str(item, "metadata", "annotations", registryUserNote)}
		// Only the server names are read from the credentials.
		encoded := str(item, "data", ".dockerconfigjson")
		if raw, err := base64.StdEncoding.DecodeString(encoded); err == nil {
			var config struct {
				Auths map[string]json.RawMessage `json:"auths"`
			}
			if json.Unmarshal(raw, &config) == nil {
				for server := range config.Auths {
					registry.Servers = append(registry.Servers, server)
				}
			}
		}
		sort.Strings(registry.Servers)
		out = append(out, registry)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Namespace+"/"+out[i].Name < out[j].Namespace+"/"+out[j].Name })
	return out, nil
}

// RegistryInput creates or updates registry credentials in one or more
// namespaces.
type RegistryInput struct {
	Name       string   `json:"name"`
	Namespaces []string `json:"namespaces"`
	Server     string   `json:"server"`
	Username   string   `json:"username"`
	Password   string   `json:"password"`
}

// RegistryObjects builds the dockerconfigjson Secrets; the password only
// travels inside the Secret.
func RegistryObjects(input RegistryInput) ([]map[string]any, error) {
	input.Server = strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(strings.ToLower(strings.TrimSpace(input.Server)), "https://"), "http://"), "/")
	input.Username = strings.TrimSpace(input.Username)
	if !segment.MatchString(input.Name) || len(input.Namespaces) == 0 || len(input.Namespaces) > 50 || !registryServer.MatchString(input.Server) ||
		input.Username == "" || len(input.Username) > 256 || input.Password == "" || len(input.Password) > 4096 {
		return nil, ErrInvalid
	}
	auth := base64.StdEncoding.EncodeToString([]byte(input.Username + ":" + input.Password))
	config, _ := json.Marshal(map[string]any{"auths": map[string]any{input.Server: map[string]any{"username": input.Username, "password": input.Password, "auth": auth}}})
	seen := map[string]bool{}
	var objects []map[string]any
	for _, namespace := range input.Namespaces {
		if !segment.MatchString(namespace) {
			return nil, fmt.Errorf("%w: invalid namespace %q", ErrInvalid, namespace)
		}
		if seen[namespace] {
			continue
		}
		seen[namespace] = true
		objects = append(objects, map[string]any{
			"apiVersion": "v1", "kind": "Secret", "type": "kubernetes.io/dockerconfigjson",
			"metadata": map[string]any{
				"name": input.Name, "namespace": namespace,
				"labels":      map[string]any{RegistryLabel: "true"},
				"annotations": map[string]any{registryServerNote: input.Server, registryUserNote: input.Username},
			},
			"stringData": map[string]any{".dockerconfigjson": string(config)},
		})
	}
	return objects, nil
}
