package software

import (
	"context"
	"errors"
	"testing"
)

func TestNginx1301ArtifactIsPinnedAndResolved(t *testing.T) {
	artifact, err := (ArtifactResolver{}).ResolveForHost(context.Background(), "ubuntu 24.04", "nginx", "1.30.1")
	if err != nil {
		t.Fatal(err)
	}
	if artifact.SHA256 != "99765000d974896b31ca5882d8c279ce3fe7ef6f5c6f9f0a967ed7fd3407f9cc" || artifact.ArtifactURL != "https://nginx.org/download/nginx-1.30.1.tar.gz" {
		t.Fatalf("unexpected pinned artifact: %#v", artifact)
	}
	if _, err := (ArtifactResolver{}).CheckCompatibility(context.Background(), "ubuntu 24.04", "x86_64", "nginx", "1.30.1"); err != nil {
		t.Fatalf("compatible architecture error = %v", err)
	}
	if _, err := (ArtifactResolver{}).CheckCompatibility(context.Background(), "ubuntu 24.04", "ppc64le", "nginx", "1.30.1"); !errors.Is(err, ErrArtifactUnsupported) {
		t.Fatalf("unsupported architecture error = %v, want ErrArtifactUnsupported", err)
	}
}

func TestArtifactResolverFailsClosedForUnsupportedOrUntrustedSources(t *testing.T) {
	if _, err := (ArtifactResolver{}).ResolveForHost(context.Background(), "centos 7", "nginx", "1.30.1"); !errors.Is(err, ErrArtifactUnsupported) {
		t.Fatalf("centos 7 error = %v, want ErrArtifactUnsupported", err)
	}
	if err := ValidateArtifact(Artifact{SupportedOS: []string{"linux"}, SupportedArch: []string{"x86_64"}, InstallMethod: "source", ArtifactURL: "http://evil.example/nginx.tar.gz", SHA256: "99765000d974896b31ca5882d8c279ce3fe7ef6f5c6f9f0a967ed7fd3407f9cc", ServiceName: "nginx", VersionCommand: "nginx -v", HealthCheck: "systemctl is-active nginx"}); !errors.Is(err, ErrArtifactUntrusted) {
		t.Fatalf("untrusted source error = %v, want ErrArtifactUntrusted", err)
	}
	if _, err := (ArtifactResolver{TrustedHosts: []string{"mirror.example"}, TrustedMirrorURL: "https://mirror.example/nginx.tar.gz"}).Resolve(context.Background(), "nginx", "1.30.1"); err != nil {
		t.Fatalf("trusted mirror error = %v", err)
	}
}
