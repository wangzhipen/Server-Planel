package dockerbroker

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/netguard"
)

// Image updates: the digest the registry has for a tag, compared with the
// digests the local image was pulled with. Docker Hub is asked through the
// configured registry mirrors first, as pulls are.

type imageRef struct {
	Registry   string // registry host; "docker.io" for Docker Hub
	Repository string // library/nginx
	Tag        string
}

var tagPattern = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}$`)

// parseImageRef reads "nginx", "user/app:1" or "ghcr.io/a/b:tag". Digest
// references are pinned and have no update; they return false.
func parseImageRef(value string) (imageRef, bool) {
	value = strings.TrimSpace(value)
	if value == "" || strings.Contains(value, "@") || strings.HasPrefix(value, "sha256:") {
		return imageRef{}, false
	}
	name, tag := value, "latest"
	if slash, colon := strings.LastIndex(value, "/"), strings.LastIndex(value, ":"); colon > slash {
		name, tag = value[:colon], value[colon+1:]
	}
	if !tagPattern.MatchString(tag) || name == "" {
		return imageRef{}, false
	}
	ref := imageRef{Registry: "docker.io", Repository: name, Tag: tag}
	if first, rest, found := strings.Cut(name, "/"); found && (strings.ContainsAny(first, ".:") || first == "localhost") {
		ref.Registry, ref.Repository = first, rest
	}
	if ref.Registry == "docker.io" && !strings.Contains(ref.Repository, "/") {
		ref.Repository = "library/" + ref.Repository
	}
	return ref, true
}

const manifestAccept = "application/vnd.oci.image.index.v1+json, application/vnd.docker.distribution.manifest.list.v2+json, application/vnd.docker.distribution.manifest.v2+json, application/vnd.oci.image.manifest.v1+json"

var bearerParam = regexp.MustCompile(`(\w+)="([^"]*)"`)

// remoteDigest asks the registry (or a mirror) for the tag's digest.
func remoteDigest(ctx context.Context, client *http.Client, ref imageRef, mirrors []string) (string, error) {
	bases := []string{}
	if ref.Registry == "docker.io" {
		for _, mirror := range mirrors {
			bases = append(bases, strings.TrimRight(mirror, "/"))
		}
		bases = append(bases, "https://registry-1.docker.io")
	} else {
		bases = append(bases, "https://"+ref.Registry)
	}
	var last error
	for _, base := range bases {
		// One that hangs must leave time for the next.
		baseCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
		digest, err := manifestDigest(baseCtx, client, base+"/v2/"+ref.Repository+"/manifests/"+ref.Tag)
		cancel()
		if err == nil && digest != "" {
			return digest, nil
		}
		if err == nil {
			err = errors.New("the registry gave no digest")
		}
		last = err
	}
	return "", last
}

func manifestDigest(ctx context.Context, client *http.Client, target string) (string, error) {
	token := ""
	for attempt := 0; attempt < 2; attempt++ {
		for _, method := range []string{http.MethodHead, http.MethodGet} {
			request, err := http.NewRequestWithContext(ctx, method, target, nil)
			if err != nil {
				return "", err
			}
			request.Header.Set("Accept", manifestAccept)
			if token != "" {
				request.Header.Set("Authorization", "Bearer "+token)
			}
			response, err := client.Do(request)
			if err != nil {
				return "", err
			}
			_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 1<<20))
			response.Body.Close()
			if response.StatusCode == http.StatusUnauthorized && token == "" {
				token, err = registryToken(ctx, client, response.Header.Get("WWW-Authenticate"))
				if err != nil {
					return "", err
				}
				break
			}
			if response.StatusCode == http.StatusOK {
				if digest := response.Header.Get("Docker-Content-Digest"); digest != "" || method == http.MethodGet {
					return digest, nil
				}
				continue // some mirrors only send the digest on GET
			}
			if response.StatusCode == http.StatusNotFound {
				return "", errors.New("the tag is not in the registry")
			}
			if method == http.MethodGet {
				return "", errors.New("the registry answered " + response.Status)
			}
		}
		if token == "" {
			break
		}
	}
	return "", errors.New("the registry refused anonymous access")
}

// registryToken gets an anonymous pull token from a Bearer challenge.
func registryToken(ctx context.Context, client *http.Client, challenge string) (string, error) {
	if !strings.HasPrefix(strings.ToLower(challenge), "bearer ") {
		return "", errors.New("the registry needs a login")
	}
	params := map[string]string{}
	for _, match := range bearerParam.FindAllStringSubmatch(challenge, -1) {
		params[strings.ToLower(match[1])] = match[2]
	}
	realm, err := url.Parse(params["realm"])
	if err != nil || realm.Scheme != "https" {
		return "", errors.New("the registry's login address is invalid")
	}
	query := realm.Query()
	if params["service"] != "" {
		query.Set("service", params["service"])
	}
	if params["scope"] != "" {
		query.Set("scope", params["scope"])
	}
	realm.RawQuery = query.Encode()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, realm.String(), nil)
	if err != nil {
		return "", err
	}
	response, err := client.Do(request)
	if err != nil {
		return "", err
	}
	defer response.Body.Close()
	var body struct {
		Token       string `json:"token"`
		AccessToken string `json:"access_token"`
	}
	if response.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(response.Body, 64<<10)).Decode(&body) != nil {
		return "", errors.New("the registry refused anonymous access")
	}
	if body.Token != "" {
		return body.Token, nil
	}
	return body.AccessToken, nil
}

// ImageUpdate is one local image and whether its registry has a newer one.
type ImageUpdate struct {
	Image  string `json:"image"`
	ID     string `json:"id"`
	Remote string `json:"remote,omitempty"`
	Update bool   `json:"update"`
	Error  string `json:"error,omitempty"`
}

// pulledFrom returns the mirrors a Docker Hub image was pulled from under
// their own name ("docker.m.daocloud.io/library/nginx") before it was tagged.
// Where the Hub cannot be reached they are the ones that answer.
func pulledFrom(ref imageRef, repoDigests []string) []string {
	out := []string{}
	if ref.Registry != "docker.io" {
		return out
	}
	for _, value := range repoDigests {
		name, _, _ := strings.Cut(value, "@")
		host, rest, found := strings.Cut(name, "/")
		if found && rest == ref.Repository && strings.Contains(host, ".") && host != "docker.io" {
			out = append(out, "https://"+host)
		}
	}
	return out
}

func hasDigest(repoDigests []string, digest string) bool {
	for _, entry := range repoDigests {
		if _, value, found := strings.Cut(entry, "@"); found && value == digest {
			return true
		}
	}
	return false
}

var registryClient = &http.Client{
	Timeout: 10 * time.Second,
	Transport: &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           netguard.Dialer(10*time.Second, true).DialContext,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 10 * time.Second,
		IdleConnTimeout:       60 * time.Second,
	},
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 || req.URL.Scheme != "https" {
			return http.ErrUseLastResponse
		}
		return nil
	},
}

// Recreating a container: the create request for the same container on a
// new image. Settings that came from the old image (its environment,
// command, labels…) are left out so the new image's own apply.

type containerInspect struct {
	ID              string                     `json:"Id"`
	Name            string                     `json:"Name"`
	Image           string                     `json:"Image"`
	Config          map[string]any             `json:"Config"`
	HostConfig      map[string]any             `json:"HostConfig"`
	NetworkSettings struct {
		Networks map[string]map[string]any `json:"Networks"`
	} `json:"NetworkSettings"`
	Mounts []struct {
		Type        string `json:"Type"`
		Name        string `json:"Name"`
		Destination string `json:"Destination"`
		RW          bool   `json:"RW"`
	} `json:"Mounts"`
	State struct {
		Running bool `json:"Running"`
	} `json:"State"`
}

// createBody builds the Docker API create request. imageConfig is the old
// image's Config. It returns the networks to connect after creating (the API
// takes one at create time on older daemons).
func createBody(old containerInspect, imageConfig map[string]any, image string) ([]byte, []string, error) {
	config := map[string]any{}
	for key, value := range old.Config {
		config[key] = value
	}
	config["Image"] = image
	if hostname, _ := config["Hostname"].(string); hostname != "" && strings.HasPrefix(old.ID, hostname) {
		delete(config, "Hostname")
	}
	config["Env"] = withoutImageValues(config["Env"], imageConfig["Env"])
	for _, key := range []string{"Cmd", "Entrypoint", "WorkingDir", "User", "StopSignal", "Healthcheck", "ExposedPorts", "Volumes"} {
		if same(config[key], imageConfig[key]) {
			delete(config, key)
		}
	}
	if labels, ok := config["Labels"].(map[string]any); ok {
		imageLabels, _ := imageConfig["Labels"].(map[string]any)
		kept := map[string]any{}
		for key, value := range labels {
			if imageValue, found := imageLabels[key]; !found || imageValue != value {
				kept[key] = value
			}
		}
		config["Labels"] = kept
	}
	host := map[string]any{}
	for key, value := range old.HostConfig {
		host[key] = value
	}
	// Anonymous volumes keep their data: they are mounted again by name.
	binds, _ := host["Binds"].([]any)
	covered := map[string]bool{}
	for _, bind := range binds {
		if parts := strings.Split(bind.(string), ":"); len(parts) >= 2 {
			covered[parts[1]] = true
		}
	}
	if mounts, ok := host["Mounts"].([]any); ok {
		for _, mount := range mounts {
			if entry, ok := mount.(map[string]any); ok {
				target, _ := entry["Target"].(string)
				covered[target] = true
			}
		}
	}
	for _, mount := range old.Mounts {
		if mount.Type == "volume" && mount.Name != "" && !covered[mount.Destination] {
			bind := mount.Name + ":" + mount.Destination
			if !mount.RW {
				bind += ":ro"
			}
			binds = append(binds, bind)
		}
	}
	if len(binds) > 0 {
		host["Binds"] = binds
	}
	body := map[string]any{}
	for key, value := range config {
		body[key] = value
	}
	body["HostConfig"] = host
	mode, _ := host["NetworkMode"].(string)
	extra := []string{}
	if mode != "host" && mode != "none" && !strings.HasPrefix(mode, "container:") {
		names := make([]string, 0, len(old.NetworkSettings.Networks))
		for name := range old.NetworkSettings.Networks {
			names = append(names, name)
		}
		first := mode
		if _, found := old.NetworkSettings.Networks[first]; !found && len(names) > 0 {
			first = names[0]
		}
		endpoints := map[string]any{}
		if settings, found := old.NetworkSettings.Networks[first]; found {
			endpoints[first] = endpointConfig(settings, old.ID)
		}
		body["NetworkingConfig"] = map[string]any{"EndpointsConfig": endpoints}
		for _, name := range names {
			if name != first {
				extra = append(extra, name)
			}
		}
	}
	data, err := json.Marshal(body)
	return data, extra, err
}

func endpointConfig(settings map[string]any, id string) map[string]any {
	out := map[string]any{}
	if ipam, ok := settings["IPAMConfig"].(map[string]any); ok && len(ipam) > 0 {
		out["IPAMConfig"] = ipam
	}
	aliases := []any{}
	if list, ok := settings["Aliases"].([]any); ok {
		for _, alias := range list {
			if text, _ := alias.(string); text != "" && !strings.HasPrefix(id, text) {
				aliases = append(aliases, text)
			}
		}
	}
	if len(aliases) > 0 {
		out["Aliases"] = aliases
	}
	if links, ok := settings["Links"].([]any); ok && len(links) > 0 {
		out["Links"] = links
	}
	return out
}

func withoutImageValues(value, image any) any {
	list, ok := value.([]any)
	if !ok {
		return value
	}
	fromImage := map[string]bool{}
	if imageList, ok := image.([]any); ok {
		for _, entry := range imageList {
			fromImage[entry.(string)] = true
		}
	}
	kept := []any{}
	for _, entry := range list {
		if text, _ := entry.(string); !fromImage[text] {
			kept = append(kept, entry)
		}
	}
	return kept
}

func same(a, b any) bool {
	left, _ := json.Marshal(a)
	right, _ := json.Marshal(b)
	return string(left) == string(right)
}
