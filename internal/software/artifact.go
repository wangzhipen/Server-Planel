package software

import (
	"context"
	"errors"
	"net"
	"net/url"
	"strings"
)

var (
	ErrArtifactUnavailable = errors.New("software artifact is unavailable")
	ErrArtifactUntrusted   = errors.New("software artifact source is not trusted")
	ErrArtifactInvalid     = errors.New("software artifact metadata is invalid")
	ErrArtifactUnsupported = errors.New("software artifact is unsupported on this host")
)

// ArtifactResolver applies the source order required by the V8 catalog. It
// only selects metadata; downloading and executing remain executor-owned.
type ArtifactResolver struct {
	PanelCacheURL    string
	TrustedMirrorURL string
	TrustedHosts     []string
}

func (r ArtifactResolver) Resolve(ctx context.Context, softwareID, version string) (Artifact, error) {
	if err := contextErr(ctx); err != nil {
		return Artifact{}, err
	}
	item, ok := GetSoftware(softwareID)
	if !ok {
		return Artifact{}, ErrUnsupportedSoftware
	}
	artifact, ok := item.Artifacts[strings.TrimSpace(version)]
	if !ok {
		return Artifact{}, ErrArtifactUnavailable
	}
	artifact = cloneArtifact(artifact)
	for _, source := range []string{r.PanelCacheURL, r.TrustedMirrorURL, artifact.ArtifactURL} {
		if strings.TrimSpace(source) == "" {
			continue
		}
		if err := validateArtifactURL(source, r.TrustedHosts); err != nil {
			if source == artifact.ArtifactURL {
				return Artifact{}, err
			}
			continue
		}
		artifact.ArtifactURL = strings.TrimSpace(source)
		if err := validateArtifactMetadata(artifact); err != nil {
			return Artifact{}, err
		}
		return artifact, nil
	}
	return Artifact{}, ErrArtifactUnavailable
}

func (r ArtifactResolver) ResolveForHost(ctx context.Context, hostOS, softwareID, version string) (Artifact, error) {
	artifact, err := r.Resolve(ctx, softwareID, version)
	if err != nil {
		return Artifact{}, err
	}
	if len(artifact.SupportedOS) > 0 && !matchesPlatform(hostOS, artifact.SupportedOS) {
		return Artifact{}, ErrArtifactUnsupported
	}
	return artifact, nil
}

// CheckCompatibility is the explicit preflight used by an installer plan.
// Empty architecture means the host did not report it and is handled by the
// caller as an unknown capability; a reported value must match the catalog.
func (r ArtifactResolver) CheckCompatibility(ctx context.Context, hostOS, hostArch, softwareID, version string) (Artifact, error) {
	artifact, err := r.ResolveForHost(ctx, hostOS, softwareID, version)
	if err != nil {
		return Artifact{}, err
	}
	if strings.TrimSpace(hostArch) != "" && !matchesPlatform(hostArch, artifact.SupportedArch) {
		return Artifact{}, ErrArtifactUnsupported
	}
	return artifact, nil
}

func ValidateArtifact(artifact Artifact) error {
	if err := validateArtifactMetadata(artifact); err != nil {
		return err
	}
	return validateArtifactURL(artifact.ArtifactURL, nil)
}

func validateArtifactMetadata(artifact Artifact) error {
	if len(artifact.SupportedOS) == 0 || len(artifact.SupportedArch) == 0 || strings.TrimSpace(artifact.InstallMethod) == "" || strings.TrimSpace(artifact.ServiceName) == "" || strings.TrimSpace(artifact.VersionCommand) == "" || strings.TrimSpace(artifact.HealthCheck) == "" || len(artifact.SHA256) != 64 {
		return ErrArtifactInvalid
	}
	for _, char := range strings.ToLower(strings.TrimSpace(artifact.SHA256)) {
		if !(char >= '0' && char <= '9' || char >= 'a' && char <= 'f') {
			return ErrArtifactInvalid
		}
	}
	return nil
}

func validateArtifactURL(raw string, trustedHosts []string) error {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Scheme != "https" || parsed.Hostname() == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return ErrArtifactUntrusted
	}
	hostname := strings.ToLower(parsed.Hostname())
	if hostname == "localhost" || strings.HasSuffix(hostname, ".localhost") || hostname == "metadata.google.internal" {
		return ErrArtifactUntrusted
	}
	if ip := net.ParseIP(hostname); ip != nil && (ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsUnspecified()) {
		return ErrArtifactUntrusted
	}
	if len(trustedHosts) == 0 {
		if strings.TrimSpace(raw) == ManagedComposeURL {
			return nil
		}
		trustedHosts = []string{"nginx.org"}
	}
	host := hostname
	for _, allowed := range trustedHosts {
		allowed = strings.ToLower(strings.TrimSpace(allowed))
		if allowed != "" && (host == allowed || strings.HasSuffix(host, "."+allowed)) {
			return nil
		}
	}
	return ErrArtifactUntrusted
}

func matchesPlatform(value string, supported []string) bool {
	value = strings.ToLower(strings.TrimSpace(value))
	if value == "" {
		return true
	}
	for _, candidate := range supported {
		candidate = strings.ToLower(strings.TrimSpace(candidate))
		if candidate != "" && strings.Contains(value, candidate) {
			return true
		}
	}
	return false
}

func cloneArtifact(value Artifact) Artifact {
	value.SupportedOS = append([]string(nil), value.SupportedOS...)
	value.SupportedArch = append([]string(nil), value.SupportedArch...)
	value.Steps = append([]string(nil), value.Steps...)
	value.ConfigureFlags = append([]string(nil), value.ConfigureFlags...)
	value.Ports = append([]int(nil), value.Ports...)
	return value
}

func contextErr(ctx context.Context) error {
	if ctx == nil {
		return nil
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	default:
		return nil
	}
}

// validateCatalogVersion accepts either a pinned artifact or a catalog-owned
// signed system-package version. It keeps version selection in the catalog;
// callers cannot turn this into a free-form package or URL input.
func validateCatalogVersion(hostOS, softwareID, version string, resolver ArtifactResolver) error {
	item, ok := GetSoftware(softwareID)
	if !ok {
		return ErrUnsupportedSoftware
	}
	if _, ok := item.Artifacts[strings.TrimSpace(version)]; ok {
		_, err := resolver.ResolveForHost(context.Background(), hostOS, softwareID, version)
		return err
	}
	valid := false
	for _, candidate := range item.Versions {
		if candidate == strings.TrimSpace(version) {
			valid = true
			break
		}
	}
	if !valid {
		return ErrInvalidVersion
	}
	if !strings.Contains(item.InstallMethod, "system-package") {
		return ErrArtifactUnavailable
	}
	if len(item.SupportedOS) > 0 && !matchesPlatform(hostOS, item.SupportedOS) {
		return ErrArtifactUnsupported
	}
	return nil
}
