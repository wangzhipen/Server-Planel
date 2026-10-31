package k8s

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/goccy/go-yaml"
)

// ImageResult is one repository found by an image search.
type ImageResult struct {
	Name        string `json:"name"` // as written in a pod: registry/repo, or repo for Docker Hub
	Description string `json:"description,omitempty"`
	Source      string `json:"source"` // the registry searched
	Official    bool   `json:"official,omitempty"`
}

// ImageSearch is a search's results, with what could not be searched.
type ImageSearch struct {
	Images []ImageResult `json:"images"`
	Notes  []string      `json:"notes,omitempty"`
}

var imageQuery = regexp.MustCompile(`^[a-z0-9][a-z0-9._/-]{0,127}$`)

// registryAuth is one server of a dockerconfigjson Secret.
type registryAuth struct {
	server, username, password string
}

// pullCredentials reads a registry Secret as the user (its RBAC decides).
func (s *Service) pullCredentials(ctx context.Context, user hosts.User, client *Client, namespace, name string) ([]registryAuth, error) {
	if name == "" {
		return nil, nil
	}
	if !segment.MatchString(namespace) || !segment.MatchString(name) {
		return nil, ErrInvalid
	}
	secrets, _ := LookupResource("secrets")
	var secret map[string]any
	if err := client.Do(ctx, Request{Path: secrets.Path(namespace, name), As: s.Identity(ctx, user)}, &secret); err != nil {
		return nil, translate(err)
	}
	raw, err := base64.StdEncoding.DecodeString(str(secret, "data", ".dockerconfigjson"))
	if err != nil {
		return nil, fmt.Errorf("%w: %s is not a registry credential", ErrInvalid, name)
	}
	var config struct {
		Auths map[string]struct {
			Username string `json:"username"`
			Password string `json:"password"`
			Auth     string `json:"auth"`
		} `json:"auths"`
	}
	if json.Unmarshal(raw, &config) != nil {
		return nil, fmt.Errorf("%w: %s is not a registry credential", ErrInvalid, name)
	}
	var out []registryAuth
	for server, entry := range config.Auths {
		auth := registryAuth{server: registryHost(server), username: entry.Username, password: entry.Password}
		if auth.username == "" && entry.Auth != "" {
			if decoded, err := base64.StdEncoding.DecodeString(entry.Auth); err == nil {
				auth.username, auth.password, _ = strings.Cut(string(decoded), ":")
			}
		}
		if registryServer.MatchString(auth.server) {
			out = append(out, auth)
		}
	}
	return out, nil
}

// registryHost strips a scheme and path ("https://index.docker.io/v1/").
func registryHost(server string) string {
	server = strings.TrimPrefix(strings.TrimPrefix(strings.ToLower(strings.TrimSpace(server)), "https://"), "http://")
	host, _, _ := strings.Cut(server, "/")
	return host
}

func isDockerHub(host string) bool {
	return host == "docker.io" || host == "index.docker.io" || host == "registry-1.docker.io"
}

// SearchImages looks for repositories matching query: in the registries of
// a pull secret (their catalog) and on Docker Hub. A registry that cannot
// be reached is noted, not an error.
func (s *Service) SearchImages(ctx context.Context, user hosts.User, clusterID, namespace, secret, query string) (ImageSearch, error) {
	query = strings.ToLower(strings.TrimSpace(query))
	if !imageQuery.MatchString(query) {
		return ImageSearch{}, fmt.Errorf("%w: type at least one letter of the image name", ErrInvalid)
	}
	cluster, err := s.Cluster(ctx, user, clusterID)
	if err != nil {
		return ImageSearch{}, err
	}
	client, err := s.client(ctx, cluster)
	if err != nil {
		return ImageSearch{}, err
	}
	out := ImageSearch{Images: []ImageResult{}}
	auths, err := s.pullCredentials(ctx, user, client, namespace, secret)
	if err != nil {
		out.Notes = append(out.Notes, "credentials "+secret+": "+err.Error())
	}
	// A registry on the LAN (Harbor) is reachable for administrators only,
	// as for chart repositories.
	searchCtx, cancel := context.WithTimeout(withLAN(ctx, user.Role == RoleAdmin), 15*time.Second)
	defer cancel()
	for _, auth := range auths {
		if isDockerHub(auth.server) {
			continue
		}
		repositories, err := s.registryCatalog(searchCtx, auth)
		if err != nil {
			out.Notes = append(out.Notes, auth.server+": "+err.Error())
			continue
		}
		for _, repository := range repositories {
			if strings.Contains(repository, query) {
				out.Images = append(out.Images, ImageResult{Name: auth.server + "/" + repository, Source: auth.server})
			}
		}
	}
	results, err := s.dockerHubSearch(searchCtx, query)
	if err != nil {
		out.Notes = append(out.Notes, "Docker Hub: "+err.Error())
	}
	out.Images = append(out.Images, results...)
	if len(out.Images) > 50 {
		out.Images = out.Images[:50]
	}
	return out, nil
}

// ImageTags lists the tags of a repository (newest Docker Hub tags first;
// a registry's in its own order), using the pull secret when its registry
// is the image's.
func (s *Service) ImageTags(ctx context.Context, user hosts.User, clusterID, namespace, secret, image string) ([]string, error) {
	image = strings.ToLower(strings.TrimSpace(image))
	if !imageQuery.MatchString(image) && !registryServer.MatchString(image) {
		return nil, ErrInvalid
	}
	cluster, err := s.Cluster(ctx, user, clusterID)
	if err != nil {
		return nil, err
	}
	client, err := s.client(ctx, cluster)
	if err != nil {
		return nil, err
	}
	host, repository := splitImage(image)
	tagCtx, cancel := context.WithTimeout(withLAN(ctx, user.Role == RoleAdmin), 15*time.Second)
	defer cancel()
	if isDockerHub(host) {
		return s.dockerHubTags(tagCtx, repository)
	}
	auth := registryAuth{server: host}
	auths, _ := s.pullCredentials(ctx, user, client, namespace, secret)
	for _, candidate := range auths {
		if candidate.server == host {
			auth = candidate
		}
	}
	var tags struct {
		Tags []string `json:"tags"`
	}
	if err := s.registryGet(tagCtx, auth, "/v2/"+repository+"/tags/list", "repository:"+repository+":pull", &tags); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	if len(tags.Tags) > 100 {
		tags.Tags = tags.Tags[len(tags.Tags)-100:]
	}
	return tags.Tags, nil
}

// splitImage separates the registry from the repository ("nginx" is
// docker.io/library/nginx). A tag or digest is dropped.
func splitImage(image string) (string, string) {
	if at := strings.Index(image, "@"); at >= 0 {
		image = image[:at]
	}
	if colon := strings.LastIndex(image, ":"); colon > strings.LastIndex(image, "/") {
		image = image[:colon]
	}
	first, rest, found := strings.Cut(image, "/")
	if found && (strings.ContainsAny(first, ".:") || first == "localhost") {
		if isDockerHub(first) && !strings.Contains(rest, "/") {
			rest = "library/" + rest
		}
		return first, rest
	}
	if !found {
		return "docker.io", "library/" + image
	}
	return "docker.io", image
}

func (s *Service) registryCatalog(ctx context.Context, auth registryAuth) ([]string, error) {
	var catalog struct {
		Repositories []string `json:"repositories"`
	}
	if err := s.registryGet(ctx, auth, "/v2/_catalog?n=1000", "registry:catalog:*", &catalog); err != nil {
		return nil, err
	}
	return catalog.Repositories, nil
}

// registryGet reads a registry API path with basic auth, or the bearer
// token flow the registry asks for (Docker distribution, Harbor).
func (s *Service) registryGet(ctx context.Context, auth registryAuth, path, scope string, out any) error {
	address := "https://" + auth.server + path
	header := http.Header{}
	if auth.username != "" {
		header.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(auth.username+":"+auth.password)))
	}
	data, responseHeader, status, err := s.fetch(ctx, address, header, 4<<20)
	if err != nil {
		return err
	}
	if status == http.StatusUnauthorized {
		token, err := s.registryToken(ctx, auth, responseHeader.Get("Www-Authenticate"), scope)
		if err != nil {
			return err
		}
		header.Set("Authorization", "Bearer "+token)
		if data, _, status, err = s.fetch(ctx, address, header, 4<<20); err != nil {
			return err
		}
	}
	if status != http.StatusOK {
		return fmt.Errorf("HTTP %d", status)
	}
	return json.Unmarshal(data, out)
}

var bearerParam = regexp.MustCompile(`(\w+)="([^"]*)"`)

func (s *Service) registryToken(ctx context.Context, auth registryAuth, challenge, scope string) (string, error) {
	if !strings.HasPrefix(strings.ToLower(challenge), "bearer ") {
		return "", fmt.Errorf("the registry refused the credentials")
	}
	params := map[string]string{}
	for _, match := range bearerParam.FindAllStringSubmatch(challenge, -1) {
		params[strings.ToLower(match[1])] = match[2]
	}
	realm, err := url.Parse(params["realm"])
	if err != nil || realm.Scheme != "https" {
		return "", fmt.Errorf("the registry's token service is not https")
	}
	query := realm.Query()
	if params["service"] != "" {
		query.Set("service", params["service"])
	}
	query.Set("scope", scope)
	realm.RawQuery = query.Encode()
	header := http.Header{}
	if auth.username != "" {
		header.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(auth.username+":"+auth.password)))
	}
	data, _, status, err := s.fetch(ctx, realm.String(), header, 1<<20)
	if err != nil {
		return "", err
	}
	if status != http.StatusOK {
		return "", fmt.Errorf("the registry's token service answered HTTP %d", status)
	}
	var token struct {
		Token       string `json:"token"`
		AccessToken string `json:"access_token"`
	}
	if json.Unmarshal(data, &token) != nil || nonEmpty(token.Token, token.AccessToken) == "" {
		return "", fmt.Errorf("the registry issued no token")
	}
	return nonEmpty(token.Token, token.AccessToken), nil
}

func (s *Service) dockerHubSearch(ctx context.Context, query string) ([]ImageResult, error) {
	data, _, status, err := s.fetch(ctx, "https://hub.docker.com/v2/search/repositories/?page_size=25&query="+url.QueryEscape(query), nil, 2<<20)
	if err != nil {
		return nil, fmt.Errorf("unreachable (%v)", err)
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", status)
	}
	var page struct {
		Results []struct {
			Name        string `json:"repo_name"`
			Description string `json:"short_description"`
			Official    bool   `json:"is_official"`
		} `json:"results"`
	}
	if err := json.Unmarshal(data, &page); err != nil {
		return nil, err
	}
	var out []ImageResult
	for _, result := range page.Results {
		out = append(out, ImageResult{Name: result.Name, Description: result.Description, Source: "Docker Hub", Official: result.Official})
	}
	return out, nil
}

func (s *Service) dockerHubTags(ctx context.Context, repository string) ([]string, error) {
	segments := strings.Split(repository, "/")
	for index, segment := range segments {
		if segment == "" || segment == "." || segment == ".." {
			return nil, ErrInvalid
		}
		segments[index] = url.PathEscape(segment)
	}
	data, _, status, err := s.fetch(ctx, "https://hub.docker.com/v2/repositories/"+strings.Join(segments, "/")+"/tags?page_size=50&ordering=last_updated", nil, 4<<20)
	if err != nil {
		return nil, fmt.Errorf("%w: Docker Hub is unreachable (%v)", ErrUnavailable, err)
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("%w: Docker Hub answered HTTP %d", ErrUnavailable, status)
	}
	var page struct {
		Results []struct {
			Name string `json:"name"`
		} `json:"results"`
	}
	if err := json.Unmarshal(data, &page); err != nil {
		return nil, err
	}
	var tags []string
	for _, result := range page.Results {
		tags = append(tags, result.Name)
	}
	return tags, nil
}

// Mirrors is the cluster's registry mirror configuration, as far as the
// panel can read it (K3s registries.yaml on an Agent cluster).
type Mirrors struct {
	Known bool `json:"known"`
	// Registries maps a registry ("docker.io") to its first mirror host.
	Registries map[string]string `json:"registries"`
	// Suggested is the mirror prefix the wizard completes Docker Hub images
	// with when the cluster has none configured.
	Suggested string `json:"suggested"`
}

type mirrorsEntry struct {
	mirrors Mirrors
	at      time.Time
}

var mirrorsCache sync.Map // cluster ID -> mirrorsEntry

// RegistryMirrors reads where the cluster pulls images from (cached ten
// minutes). Imported clusters are unknown: their nodes are not reachable.
func (s *Service) RegistryMirrors(ctx context.Context, user hosts.User, clusterID string) (Mirrors, error) {
	cluster, err := s.Cluster(ctx, user, clusterID)
	if err != nil {
		return Mirrors{}, err
	}
	out := Mirrors{Registries: map[string]string{}, Suggested: "docker.m.daocloud.io"}
	if cluster.Mode != "agent" || cluster.HostID == "" || s.Exec == nil {
		return out, nil
	}
	if cached, ok := mirrorsCache.Load(cluster.ID); ok && time.Since(cached.(mirrorsEntry).at) < 10*time.Minute {
		return cached.(mirrorsEntry).mirrors, nil
	}
	runCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	// Reading the node's mirror list is a harmless read the panel does for
	// any user who may open the cluster.
	result, err := s.Exec.Run(runCtx, hosts.User{ID: user.ID, Role: RoleAdmin}, cluster.HostID, "cat /etc/rancher/k3s/registries.yaml 2>/dev/null; echo @@END", 25*time.Second)
	if err != nil || !strings.Contains(result.Output, "@@END") {
		return out, nil
	}
	out.Known = true
	var config struct {
		Mirrors map[string]struct {
			Endpoint []string `yaml:"endpoint"`
		} `yaml:"mirrors"`
	}
	if yaml.Unmarshal([]byte(strings.Split(result.Output, "@@END")[0]), &config) == nil {
		for registry, mirror := range config.Mirrors {
			if len(mirror.Endpoint) > 0 {
				out.Registries[registry] = registryHost(mirror.Endpoint[0])
			}
		}
	}
	mirrorsCache.Store(cluster.ID, mirrorsEntry{mirrors: out, at: time.Now()})
	return out, nil
}
