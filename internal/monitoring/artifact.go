package monitoring

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const maxArtifactSize int64 = 256 << 20

var sha256Pattern = regexp.MustCompile(`^[a-fA-F0-9]{64}$`)

type ArtifactSource struct {
	URL    string `json:"url"`
	Region string `json:"region,omitempty"`
}

type ArtifactRequest struct {
	Component string
	Version   string
	OS        string
	Arch      string
	Filename  string
	Size      int64
	SHA256    string
	Sources   []ArtifactSource
}

// ArtifactManifest is the operator-owned, immutable identity of an artifact.
// Browser input never supplies a checksum or source list; managed callers
// select one of these records by component/version/OS/architecture.
type ArtifactManifest struct {
	Component string           `json:"component"`
	Version   string           `json:"version"`
	OS        string           `json:"os"`
	Arch      string           `json:"arch"`
	Filename  string           `json:"filename"`
	Size      int64            `json:"size"`
	SHA256    string           `json:"sha256"`
	Sources   []ArtifactSource `json:"sources"`
}

type ArtifactCatalog struct {
	items map[string]ArtifactManifest
}

func NewArtifactCatalog(manifests []ArtifactManifest) (*ArtifactCatalog, error) {
	catalog := &ArtifactCatalog{items: map[string]ArtifactManifest{}}
	for _, manifest := range manifests {
		request := manifest.request()
		if manifest.Version == "" || manifest.Size <= 0 || len(manifest.Sources) == 0 || validateArtifactRequest(request) != nil {
			return nil, errors.New("artifact manifest is invalid")
		}
		for _, source := range manifest.Sources {
			if err := validateSource(source); err != nil {
				return nil, err
			}
		}
		key := artifactManifestKey(manifest.Component, manifest.Version, manifest.OS, manifest.Arch)
		if _, exists := catalog.items[key]; exists {
			return nil, errors.New("duplicate artifact manifest")
		}
		catalog.items[key] = manifest
	}
	return catalog, nil
}

func (m ArtifactManifest) request() ArtifactRequest {
	return ArtifactRequest{Component: m.Component, Version: m.Version, OS: m.OS, Arch: m.Arch, Filename: m.Filename, Size: m.Size, SHA256: m.SHA256, Sources: append([]ArtifactSource(nil), m.Sources...)}
}

func artifactManifestKey(component, version, osName, arch string) string {
	return strings.Join([]string{strings.TrimSpace(component), strings.TrimSpace(version), strings.TrimSpace(osName), strings.TrimSpace(arch)}, "\x00")
}

func (c *ArtifactCatalog) request(component, version, osName, arch string) (ArtifactRequest, error) {
	if c == nil {
		return ArtifactRequest{}, errors.New("artifact catalog is unavailable")
	}
	manifest, ok := c.items[artifactManifestKey(component, version, osName, arch)]
	if !ok {
		return ArtifactRequest{}, errors.New("managed artifact manifest was not found")
	}
	return manifest.request(), nil
}

type ResolvedArtifact struct {
	Component string
	OS        string
	Arch      string
	Filename  string
	SHA256    string
	Path      string
	Source    ArtifactSource
	Cached    bool
}

type ArtifactFetcher interface {
	Fetch(context.Context, ArtifactSource, int64) (io.ReadCloser, error)
}

type HTTPArtifactFetcher struct{ Client *http.Client }

func (f HTTPArtifactFetcher) Fetch(ctx context.Context, source ArtifactSource, limit int64) (io.ReadCloser, error) {
	client := f.Client
	if client == nil {
		client = &http.Client{Timeout: 5 * time.Minute}
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, source.URL, nil)
	if err != nil {
		return nil, err
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		response.Body.Close()
		return nil, fmt.Errorf("source returned HTTP %d", response.StatusCode)
	}
	if limit > 0 && response.ContentLength > limit {
		response.Body.Close()
		return nil, errors.New("artifact exceeds size limit")
	}
	if limit > 0 {
		return &limitedReadCloser{ReadCloser: response.Body, remaining: limit}, nil
	}
	return response.Body, nil
}

type limitedReadCloser struct {
	io.ReadCloser
	remaining int64
}

func (l *limitedReadCloser) Read(p []byte) (int, error) {
	if l.remaining <= 0 {
		var probe [1]byte
		n, err := l.ReadCloser.Read(probe[:])
		if n > 0 {
			return 0, errors.New("artifact exceeds size limit")
		}
		return 0, err
	}
	if int64(len(p)) > l.remaining {
		p = p[:l.remaining]
	}
	n, err := l.ReadCloser.Read(p)
	l.remaining -= int64(n)
	return n, err
}

type ArtifactResolver struct {
	Root    string
	Fetcher ArtifactFetcher
}

func NewArtifactResolver(root string, fetcher ArtifactFetcher) (*ArtifactResolver, error) {
	root = filepath.Clean(strings.TrimSpace(root))
	if root == "." || root == "" || filepath.IsAbs(root) == false {
		return nil, errors.New("artifact cache root must be an absolute path")
	}
	if err := os.MkdirAll(root, 0700); err != nil {
		return nil, err
	}
	if fetcher == nil {
		fetcher = HTTPArtifactFetcher{}
	}
	return &ArtifactResolver{Root: root, Fetcher: fetcher}, nil
}

func (r *ArtifactResolver) Resolve(ctx context.Context, request ArtifactRequest) (ResolvedArtifact, error) {
	if r == nil || r.Fetcher == nil || strings.TrimSpace(r.Root) == "" {
		return ResolvedArtifact{}, errors.New("artifact resolver is unavailable")
	}
	if err := validateArtifactRequest(request); err != nil {
		return ResolvedArtifact{}, err
	}
	checksum := strings.ToLower(request.SHA256)
	path := filepath.Join(r.Root, checksum+"-"+safeArtifactName(request.Filename))
	if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() && info.Size() <= maxArtifactSize {
		if (request.Size <= 0 || info.Size() == request.Size) && verifyFile(path, checksum) == nil {
			return ResolvedArtifact{Component: request.Component, OS: request.OS, Arch: request.Arch, Filename: request.Filename, SHA256: checksum, Path: path, Cached: true}, nil
		}
	}
	for _, source := range request.Sources {
		if err := validateSource(source); err != nil {
			continue
		}
		body, err := r.Fetcher.Fetch(ctx, source, maxArtifactSize)
		if err != nil {
			continue
		}
		resolved, writeErr := r.writeAndVerify(body, path, request, source)
		body.Close()
		if writeErr == nil {
			return resolved, nil
		}
	}
	return ResolvedArtifact{}, errors.New("no artifact source produced a verified artifact")
}

func (r *ArtifactResolver) ResolveManaged(ctx context.Context, catalog *ArtifactCatalog, component, version, osName, arch string) (ResolvedArtifact, error) {
	request, err := catalog.request(component, version, osName, arch)
	if err != nil {
		return ResolvedArtifact{}, err
	}
	return r.Resolve(ctx, request)
}

func (r *ArtifactResolver) writeAndVerify(body io.Reader, path string, request ArtifactRequest, source ArtifactSource) (ResolvedArtifact, error) {
	if body == nil {
		return ResolvedArtifact{}, errors.New("artifact source body is empty")
	}
	part, err := os.CreateTemp(r.Root, ".artifact-*.part")
	if err != nil {
		return ResolvedArtifact{}, err
	}
	partPath := part.Name()
	keep := false
	defer func() {
		part.Close()
		if !keep {
			_ = os.Remove(partPath)
		}
	}()
	hasher := sha256.New()
	written, err := io.Copy(io.MultiWriter(part, hasher), io.LimitReader(body, maxArtifactSize+1))
	if err != nil {
		return ResolvedArtifact{}, err
	}
	if written > maxArtifactSize {
		return ResolvedArtifact{}, errors.New("artifact exceeds size limit")
	}
	if request.Size > 0 && written != request.Size {
		return ResolvedArtifact{}, errors.New("artifact size mismatch")
	}
	if err := part.Close(); err != nil {
		return ResolvedArtifact{}, err
	}
	digest := hex.EncodeToString(hasher.Sum(nil))
	if !strings.EqualFold(digest, request.SHA256) {
		return ResolvedArtifact{}, errors.New("artifact checksum mismatch")
	}
	if err := os.Rename(partPath, path); err != nil {
		return ResolvedArtifact{}, err
	}
	keep = true
	return ResolvedArtifact{Component: request.Component, OS: request.OS, Arch: request.Arch, Filename: request.Filename, SHA256: strings.ToLower(request.SHA256), Path: path, Source: source}, nil
}

func validateArtifactRequest(request ArtifactRequest) error {
	if request.Component != "prometheus" && request.Component != "node_exporter" && request.Component != "cadvisor" && request.Component != "grafana" {
		return errors.New("unsupported monitoring artifact")
	}
	if request.OS != "linux" {
		return errors.New("unsupported monitoring OS")
	}
	if request.Arch != "amd64" && request.Arch != "arm64" {
		return errors.New("unsupported monitoring architecture")
	}
	if request.Filename == "" || filepath.Base(request.Filename) != request.Filename || strings.ContainsAny(request.Filename, "\\/\x00") {
		return errors.New("artifact filename is unsafe")
	}
	if request.Size < 0 || request.Size > maxArtifactSize {
		return errors.New("artifact size is invalid")
	}
	if !sha256Pattern.MatchString(request.SHA256) {
		return errors.New("artifact SHA256 is required")
	}
	return nil
}

func validateSource(source ArtifactSource) error {
	parsed, err := url.Parse(strings.TrimSpace(source.URL))
	if err != nil || parsed.Host == "" || parsed.User != nil || parsed.Scheme != "https" || parsed.RawQuery != "" || parsed.Fragment != "" {
		return errors.New("artifact source must be a controlled HTTPS URL")
	}
	return nil
}

func safeArtifactName(name string) string {
	return strings.NewReplacer("/", "_", "\\", "_", "..", "_").Replace(name)
}

func verifyFile(path, expected string) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	digest := sha256.New()
	written, err := io.Copy(digest, io.LimitReader(file, maxArtifactSize+1))
	if err != nil {
		return err
	}
	if written > maxArtifactSize {
		return errors.New("artifact exceeds size limit")
	}
	if !strings.EqualFold(hex.EncodeToString(digest.Sum(nil)), expected) {
		return errors.New("checksum mismatch")
	}
	return nil
}
