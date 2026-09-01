package monitoring

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"strings"
	"testing"
)

type artifactFetcher struct {
	bodies   map[string][]byte
	failures map[string]error
}

func (f artifactFetcher) Fetch(_ context.Context, source ArtifactSource, _ int64) (io.ReadCloser, error) {
	if err := f.failures[source.URL]; err != nil {
		return nil, err
	}
	return io.NopCloser(strings.NewReader(string(f.bodies[source.URL]))), nil
}

func TestArtifactResolverFallsBackAndVerifiesChecksum(t *testing.T) {
	body := []byte("prometheus-binary")
	digest := sha256.Sum256(body)
	resolver, err := NewArtifactResolver(t.TempDir(), artifactFetcher{bodies: map[string][]byte{"https://official.example/prometheus": body}, failures: map[string]error{"https://cn.example/prometheus": errors.New("timeout")}})
	if err != nil {
		t.Fatal(err)
	}
	artifact, err := resolver.Resolve(context.Background(), ArtifactRequest{Component: "prometheus", OS: "linux", Arch: "amd64", Filename: "prometheus.tar.gz", SHA256: hex.EncodeToString(digest[:]), Sources: []ArtifactSource{{URL: "https://cn.example/prometheus", Region: "cn"}, {URL: "https://official.example/prometheus", Region: "official"}}})
	if err != nil {
		t.Fatal(err)
	}
	if artifact.Source.Region != "official" || artifact.Path == "" {
		t.Fatalf("artifact = %#v", artifact)
	}
}

func TestArtifactResolverRejectsTraversalWrongArchAndChecksum(t *testing.T) {
	resolver, err := NewArtifactResolver(t.TempDir(), artifactFetcher{})
	if err != nil {
		t.Fatal(err)
	}
	cases := []ArtifactRequest{
		{Component: "prometheus", OS: "linux", Arch: "mips", Filename: "x"},
		{Component: "prometheus", OS: "linux", Arch: "amd64", Filename: "../x"},
		{Component: "prometheus", OS: "linux", Arch: "amd64", Filename: "x", SHA256: "not-a-sha"},
	}
	for _, request := range cases {
		if _, err := resolver.Resolve(context.Background(), request); err == nil {
			t.Fatalf("request %#v must fail", request)
		}
	}
}

func TestArtifactCatalogPinsSourceChecksumAndSize(t *testing.T) {
	body := []byte("node-exporter")
	digest := sha256.Sum256(body)
	catalog, err := NewArtifactCatalog([]ArtifactManifest{{
		Component: "node_exporter", Version: "1.0.0", OS: "linux", Arch: "amd64", Filename: "node-exporter.tar.gz", Size: int64(len(body)), SHA256: hex.EncodeToString(digest[:]),
		Sources: []ArtifactSource{{URL: "https://mirror.example/node-exporter", Region: "cn"}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	resolver, err := NewArtifactResolver(t.TempDir(), artifactFetcher{bodies: map[string][]byte{"https://mirror.example/node-exporter": body}})
	if err != nil {
		t.Fatal(err)
	}
	artifact, err := resolver.ResolveManaged(context.Background(), catalog, "node_exporter", "1.0.0", "linux", "amd64")
	if err != nil || artifact.Source.Region != "cn" || artifact.SHA256 != hex.EncodeToString(digest[:]) {
		t.Fatalf("managed artifact = %#v, %v", artifact, err)
	}
	if _, err = resolver.ResolveManaged(context.Background(), catalog, "node_exporter", "1.0.0", "linux", "arm64"); err == nil {
		t.Fatal("wrong architecture must not reuse an artifact manifest")
	}
}
