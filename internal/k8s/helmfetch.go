package k8s

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/k8s/helmlite"
	"github.com/dapenginfo/server-panel-v4/internal/netguard"
	"github.com/goccy/go-yaml"
)

// ChartRef names a chart: an HTTP repository and a chart name, or an OCI
// reference ("oci://registry/path/chart", Chart empty).
type ChartRef struct {
	Repo    string `json:"repo"`
	Chart   string `json:"chart"`
	Version string `json:"version"`
}

var chartName = regexp.MustCompile(`^[a-z0-9]([-a-z0-9_.]*[a-z0-9])?$`)

func (r ChartRef) validate() error {
	parsed, err := url.Parse(r.Repo)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "https" && parsed.Scheme != "http" && parsed.Scheme != "oci") || parsed.User != nil {
		return fmt.Errorf("%w: the chart repository must be an https:// or oci:// address", ErrInvalid)
	}
	if parsed.Scheme != "oci" && !chartName.MatchString(r.Chart) {
		return fmt.Errorf("%w: invalid chart name", ErrInvalid)
	}
	if r.Version != "" && !regexp.MustCompile(`^v?[0-9A-Za-z.+-]{1,64}$`).MatchString(r.Version) {
		return fmt.Errorf("%w: invalid chart version", ErrInvalid)
	}
	return nil
}

// ociMirrors are tried before the registry itself (pulls from Docker Hub
// are often blocked from mainland China).
var ociMirrors = map[string][]string{
	"registry-1.docker.io": {"docker.m.daocloud.io"},
	"docker.io":            {"docker.m.daocloud.io"},
}

type cachedChart struct {
	data    []byte
	version string
	at      time.Time
}

var chartCache sync.Map // "repo|chart|version" -> cachedChart

type lanKey struct{}

// withLAN lets a chart fetch reach private addresses (administrators
// only: a repository on the LAN, such as Harbor).
func withLAN(ctx context.Context, allowed bool) context.Context {
	return context.WithValue(ctx, lanKey{}, allowed)
}

func allowLAN(ctx context.Context) bool {
	lan, _ := ctx.Value(lanKey{}).(bool)
	return lan
}

// guardedDial refuses loopback, link-local (cloud metadata), unspecified
// and multicast addresses, and private ones unless allowed: chart
// addresses come from users.
func guardedDial(ctx context.Context, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	addresses, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return nil, err
	}
	lan, _ := ctx.Value(lanKey{}).(bool)
	for _, ip := range addresses {
		ip = ip.Unmap()
		if candidate := net.IP(ip.AsSlice()); ip.IsLoopback() || !netguard.Allowed(candidate, lan) {
			return nil, fmt.Errorf("the address %s of %s may not be used for charts", ip, host)
		}
	}
	var dialer net.Dialer
	return dialer.DialContext(ctx, network, net.JoinHostPort(addresses[0].Unmap().String(), port))
}

// Charts are fetched directly (a proxy would hide the target from the
// address check).
var chartTransport = &http.Transport{DialContext: guardedDial, TLSHandshakeTimeout: 15 * time.Second, ResponseHeaderTimeout: 30 * time.Second}

func (s *Service) httpClient() *http.Client {
	if s.HTTP != nil {
		return s.HTTP
	}
	return &http.Client{Timeout: 90 * time.Second, Transport: chartTransport}
}

func (s *Service) fetch(ctx context.Context, address string, header http.Header, limit int64) ([]byte, http.Header, int, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, nil, 0, err
	}
	for key, values := range header {
		request.Header[key] = values
	}
	response, err := s.httpClient().Do(request)
	if err != nil {
		return nil, nil, 0, err
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
	if err != nil {
		return nil, nil, response.StatusCode, err
	}
	if int64(len(data)) > limit {
		return nil, nil, response.StatusCode, fmt.Errorf("%s is larger than %d MB", address, limit>>20)
	}
	return data, response.Header, response.StatusCode, nil
}

// ChartVersions lists a chart's versions, newest first.
func (s *Service) ChartVersions(ctx context.Context, ref ChartRef) ([]string, error) {
	if err := ref.validate(); err != nil {
		return nil, err
	}
	if strings.HasPrefix(ref.Repo, "oci://") {
		return s.ociTags(ctx, ref.Repo)
	}
	entries, err := s.repoIndex(ctx, ref)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, entry := range entries {
		out = append(out, entry.Version)
	}
	return sortVersions(out), nil
}

// FetchChart downloads a chart archive (the newest stable version when no
// version is given). Charts are cached for a while so a preview and the
// apply that follows render the same archive.
func (s *Service) FetchChart(ctx context.Context, ref ChartRef) ([]byte, string, error) {
	if err := ref.validate(); err != nil {
		return nil, "", err
	}
	lanFlag := "0"
	if allowLAN(ctx) {
		lanFlag = "1"
	}
	key := lanFlag + "|" + ref.Repo + "|" + ref.Chart + "|" + ref.Version
	if cached, ok := chartCache.Load(key); ok && time.Since(cached.(cachedChart).at) < 30*time.Minute {
		return cached.(cachedChart).data, cached.(cachedChart).version, nil
	}
	var data []byte
	var version string
	var err error
	if strings.HasPrefix(ref.Repo, "oci://") {
		data, version, err = s.ociChart(ctx, ref)
	} else {
		data, version, err = s.repoChart(ctx, ref)
	}
	if err != nil {
		return nil, "", err
	}
	// Evict expired entries and bound cache size to prevent unbounded growth.
	count := 0
	chartCache.Range(func(k, v any) bool {
		if time.Since(v.(cachedChart).at) >= 30*time.Minute {
			chartCache.Delete(k)
		} else {
			count++
		}
		return true
	})
	if count >= 64 {
		chartCache.Range(func(k, _ any) bool {
			chartCache.Delete(k)
			return false
		})
	}
	chartCache.Store(key, cachedChart{data: data, version: version, at: time.Now()})
	return data, version, nil
}

type indexEntry struct {
	Version string   `json:"version"`
	URLs    []string `json:"urls"`
	Digest  string   `json:"digest"`
}

func (s *Service) repoIndex(ctx context.Context, ref ChartRef) ([]indexEntry, error) {
	base := strings.TrimSuffix(ref.Repo, "/")
	data, _, status, err := s.fetch(ctx, base+"/index.yaml", nil, 64<<20)
	if err != nil {
		return nil, fmt.Errorf("%w: cannot read the repository index: %v", ErrUnavailable, err)
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("%w: the repository index answered HTTP %d", ErrUnavailable, status)
	}
	var index struct {
		Entries map[string][]indexEntry `json:"entries"`
	}
	var parsed any
	if err := yaml.Unmarshal(data, &parsed); err != nil {
		return nil, fmt.Errorf("%w: the repository index is not valid YAML", ErrInvalid)
	}
	encoded, _ := json.Marshal(parsed)
	_ = json.Unmarshal(encoded, &index)
	entries := index.Entries[ref.Chart]
	if len(entries) == 0 {
		return nil, notFoundf("the repository has no chart %s", ref.Chart)
	}
	return entries, nil
}

func (s *Service) repoChart(ctx context.Context, ref ChartRef) ([]byte, string, error) {
	entries, err := s.repoIndex(ctx, ref)
	if err != nil {
		return nil, "", err
	}
	versions := []string{}
	for _, entry := range entries {
		versions = append(versions, entry.Version)
	}
	version := pickVersion(sortVersions(versions), ref.Version)
	for _, entry := range entries {
		if entry.Version != version || len(entry.URLs) == 0 {
			continue
		}
		address, err := url.Parse(entry.URLs[0])
		if err != nil {
			return nil, "", ErrInvalid
		}
		if !address.IsAbs() {
			base, _ := url.Parse(strings.TrimSuffix(ref.Repo, "/") + "/")
			address = base.ResolveReference(address)
		}
		if address.Scheme != "https" && address.Scheme != "http" {
			return nil, "", ErrInvalid
		}
		data, _, status, err := s.fetch(ctx, address.String(), nil, helmlite.MaxArchive)
		if err != nil || status != http.StatusOK {
			return nil, "", fmt.Errorf("%w: cannot download the chart (HTTP %d) %v", ErrUnavailable, status, err)
		}
		if entry.Digest != "" {
			sum := sha256.Sum256(data)
			if hex.EncodeToString(sum[:]) != strings.TrimPrefix(entry.Digest, "sha256:") {
				return nil, "", fmt.Errorf("%w: the chart archive does not match the repository's digest", ErrInvalid)
			}
		}
		return data, version, nil
	}
	return nil, "", notFoundf("version %s of %s", nonEmpty(ref.Version, "latest"), ref.Chart)
}

// pickVersion is the wanted version, or the newest without a pre-release.
func pickVersion(sorted []string, wanted string) string {
	if wanted != "" {
		return wanted
	}
	for _, version := range sorted {
		if !strings.Contains(version, "-") {
			return version
		}
	}
	if len(sorted) > 0 {
		return sorted[0]
	}
	return ""
}

// sortVersions orders semantic versions newest first (others last).
func sortVersions(versions []string) []string {
	parse := func(version string) []int {
		core, _, _ := strings.Cut(strings.TrimPrefix(version, "v"), "-")
		core, _, _ = strings.Cut(core, "+")
		var out []int
		for _, part := range strings.Split(core, ".") {
			number, err := strconv.Atoi(part)
			if err != nil {
				return nil
			}
			out = append(out, number)
		}
		return out
	}
	sort.SliceStable(versions, func(i, j int) bool {
		a, b := parse(versions[i]), parse(versions[j])
		if a == nil || b == nil {
			return a != nil
		}
		for index := 0; index < len(a) && index < len(b); index++ {
			if a[index] != b[index] {
				return a[index] > b[index]
			}
		}
		if len(a) != len(b) {
			return len(a) > len(b)
		}
		// 1.0.0 before 1.0.0-rc1
		return !strings.Contains(versions[i], "-") && strings.Contains(versions[j], "-")
	})
	return versions
}

// ociRef splits "oci://host/path/chart".
func ociRef(reference string) (string, string, error) {
	rest := strings.TrimPrefix(reference, "oci://")
	host, repository, ok := strings.Cut(rest, "/")
	if !ok || host == "" || repository == "" || strings.Contains(repository, "..") || strings.ContainsAny(repository, "?#@: ") {
		return "", "", fmt.Errorf("%w: invalid OCI reference", ErrInvalid)
	}
	return host, repository, nil
}

// ociHosts are the hosts to try for a registry, mirrors first.
func ociHosts(host string) []string {
	return append(append([]string{}, ociMirrors[host]...), host)
}

// ociGet reads a registry path with anonymous bearer authentication.
func (s *Service) ociGet(ctx context.Context, host, repository, path, accept string, limit int64) ([]byte, error) {
	address := "https://" + host + "/v2/" + repository + path
	header := http.Header{}
	if accept != "" {
		header.Set("Accept", accept)
	}
	data, responseHeader, status, err := s.fetch(ctx, address, header, limit)
	if err != nil {
		return nil, err
	}
	if status == http.StatusUnauthorized {
		token, err := s.ociToken(ctx, responseHeader.Get("Www-Authenticate"), repository)
		if err != nil {
			return nil, err
		}
		header.Set("Authorization", "Bearer "+token)
		data, _, status, err = s.fetch(ctx, address, header, limit)
		if err != nil {
			return nil, err
		}
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("%s answered HTTP %d", host, status)
	}
	return data, nil
}

var challengeParam = regexp.MustCompile(`(\w+)="([^"]*)"`)

func (s *Service) ociToken(ctx context.Context, challenge, repository string) (string, error) {
	params := map[string]string{}
	for _, match := range challengeParam.FindAllStringSubmatch(challenge, -1) {
		params[match[1]] = match[2]
	}
	realm, err := url.Parse(params["realm"])
	if err != nil || realm.Scheme != "https" {
		return "", fmt.Errorf("the registry asked for an unsupported login")
	}
	query := realm.Query()
	if params["service"] != "" {
		query.Set("service", params["service"])
	}
	query.Set("scope", "repository:"+repository+":pull")
	realm.RawQuery = query.Encode()
	data, _, status, err := s.fetch(ctx, realm.String(), nil, 1<<20)
	if err != nil || status != http.StatusOK {
		return "", fmt.Errorf("cannot get a registry token (HTTP %d)", status)
	}
	var token struct {
		Token       string `json:"token"`
		AccessToken string `json:"access_token"`
	}
	_ = json.Unmarshal(data, &token)
	return nonEmpty(token.Token, token.AccessToken), nil
}

func (s *Service) ociTags(ctx context.Context, reference string) ([]string, error) {
	host, repository, err := ociRef(reference)
	if err != nil {
		return nil, err
	}
	var lastErr error
	for index, candidate := range ociHosts(host) {
		// Mirrors in China disable tag listing (they still serve a tag by
		// name) and Docker Hub itself is often unreachable from there: the
		// Bitnami charts' versions also come from Artifact Hub, asked before
		// the registry so a blocked Docker Hub does not cost a timeout.
		if index == len(ociMirrors[host]) {
			if name, ok := strings.CutPrefix(repository, "bitnamicharts/"); ok {
				if tags, err := s.artifactHubVersions(ctx, "bitnami", name); err == nil && len(tags) > 0 {
					return tags, nil
				}
			}
		}
		data, err := s.ociGet(ctx, candidate, repository, "/tags/list?n=2000", "", 8<<20)
		if err != nil {
			lastErr = err
			continue
		}
		var list struct {
			Tags []string `json:"tags"`
		}
		_ = json.Unmarshal(data, &list)
		// A mirror may answer with an empty or partial list (it only knows
		// what it has cached): ask the next host instead.
		if tags := sortVersions(list.Tags); pickVersion(tags, "") != "" {
			return tags, nil
		}
		lastErr = fmt.Errorf("%s lists no versions", candidate)
	}
	return nil, fmt.Errorf("%w: %v", ErrUnavailable, lastErr)
}

func (s *Service) ociChart(ctx context.Context, ref ChartRef) ([]byte, string, error) {
	host, repository, err := ociRef(ref.Repo)
	if err != nil {
		return nil, "", err
	}
	version := ref.Version
	if version == "" {
		tags, err := s.ociTags(ctx, ref.Repo)
		if err != nil {
			return nil, "", err
		}
		version = pickVersion(tags, "")
		if version == "" {
			return nil, "", notFoundf("the registry lists no versions")
		}
	}
	var lastErr error
	for _, candidate := range ociHosts(host) {
		data, err := s.ociGet(ctx, candidate, repository, "/manifests/"+url.PathEscape(version), "application/vnd.oci.image.manifest.v1+json", 4<<20)
		if err != nil {
			lastErr = err
			continue
		}
		var manifest struct {
			Layers []struct {
				MediaType string `json:"mediaType"`
				Digest    string `json:"digest"`
			} `json:"layers"`
		}
		_ = json.Unmarshal(data, &manifest)
		digest := ""
		for _, layer := range manifest.Layers {
			if layer.MediaType == "application/vnd.cncf.helm.chart.content.v1.tar+gzip" || layer.MediaType == "application/tar+gzip" {
				digest = layer.Digest
			}
		}
		if !regexp.MustCompile(`^sha256:[0-9a-f]{64}$`).MatchString(digest) {
			lastErr = fmt.Errorf("%s:%s is not a Helm chart", ref.Repo, version)
			continue
		}
		blob, err := s.ociGet(ctx, candidate, repository, "/blobs/"+digest, "", helmlite.MaxArchive)
		if err != nil {
			lastErr = err
			continue
		}
		sum := sha256.Sum256(blob)
		if "sha256:"+hex.EncodeToString(sum[:]) != digest {
			lastErr = fmt.Errorf("the chart from %s does not match its digest", candidate)
			continue
		}
		return blob, version, nil
	}
	return nil, "", fmt.Errorf("%w: cannot download %s:%s: %v", ErrUnavailable, ref.Repo, version, lastErr)
}

// artifactHubVersions lists a chart's versions from Artifact Hub, newest first.
func (s *Service) artifactHubVersions(ctx context.Context, repository, chart string) ([]string, error) {
	address := "https://artifacthub.io/api/v1/packages/helm/" + url.PathEscape(repository) + "/" + url.PathEscape(chart)
	data, _, status, err := s.fetch(ctx, address, http.Header{"Accept": {"application/json"}}, 4<<20)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("artifacthub.io answered HTTP %d", status)
	}
	var body struct {
		Versions []struct {
			Version string `json:"version"`
		} `json:"available_versions"`
	}
	if err := json.Unmarshal(data, &body); err != nil {
		return nil, err
	}
	tags := []string{}
	for _, item := range body.Versions {
		tags = append(tags, item.Version)
	}
	return sortVersions(tags), nil
}
