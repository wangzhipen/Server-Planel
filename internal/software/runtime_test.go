package software

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestArtifactMetadataIsOfflineButDownloadStillRequiresSafeResolution(t *testing.T) {
	record := ArtifactRecord{SoftwareID: "nginx", Version: "1.20.1", SHA256: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Sources: []ArtifactSource{{URL: "https://catalogue-source.invalid/package", Kind: "OFFICIAL"}}}
	if err := validateArtifactRecord(record); err != nil {
		t.Fatalf("offline catalogue metadata consulted DNS: %v", err)
	}
	if err := ValidateArtifactURL(record.Sources[0].URL, false); !errors.Is(err, ErrArtifactSourceForbidden) {
		t.Fatalf("unresolvable download source permitted: %v", err)
	}
	for _, raw := range []string{"file:///etc/passwd", "https://127.0.0.1/package", "https://169.254.169.254/package", "https://localhost/package", "https://user:secret@example.com/package"} {
		record.Sources[0].URL = raw
		if err := validateArtifactRecord(record); !errors.Is(err, ErrArtifactSourceForbidden) {
			t.Fatalf("unsafe metadata URL accepted: %q, %v", raw, err)
		}
	}
}

func TestManifestRequiresRegisteredAdapterAndExposesPinnedVersion(t *testing.T) {
	manifest, ok := ManifestFor("nginx")
	if !ok {
		t.Fatal("nginx manifest missing")
	}
	if err := ValidateManifest(manifest); err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, version := range manifest.Versions {
		if version.Version == "1.20.1" {
			found = true
			if len(version.Artifacts) != 1 || version.Artifacts[0].SHA256 == "" {
				t.Fatalf("pinned artifact=%#v", version.Artifacts)
			}
		}
	}
	if !found {
		t.Fatal("pinned nginx version missing")
	}
}

func TestCompatibilityIsStructuredAndDoesNotGuessMissingFacts(t *testing.T) {
	manifest, _ := ManifestFor("nginx")
	blocked := EvaluateCompatibility(manifest, "1.20.1", HostFacts{OSFamily: "linux", Distribution: "ubuntu", PackageManager: "apt"})
	if blocked.Status != AvailabilityBlocked || len(blocked.Checks) == 0 {
		t.Fatalf("missing host facts were guessed: %#v", blocked)
	}
	ready := EvaluateCompatibility(manifest, "1.20.1", HostFacts{OSFamily: "linux", Distribution: "ubuntu", Architecture: "amd64", PackageManager: "apt"})
	if ready.Status != AvailabilityInstallable {
		t.Fatalf("complete package facts not installable: %#v", ready)
	}
	offline := EvaluateCompatibility(manifest, "system", HostFacts{OSFamily: "linux", Distribution: "ubuntu", Architecture: "amd64", PackageManager: "apt", NetworkMode: "OFFLINE"})
	if offline.Status != AvailabilityBlocked {
		t.Fatalf("offline package without artifact was not blocked: %#v", offline)
	}
}

func TestDependencyResolverDetectsCycleAndReportsMissing(t *testing.T) {
	graph := NewDependencyGraph()
	first, _ := ManifestFor("nginx")
	second, _ := ManifestFor("php")
	first.Dependencies = []DependencySpec{{SoftwareID: second.ID, VersionConstraint: "*", Type: DependencyRequired}}
	second.Dependencies = []DependencySpec{{SoftwareID: first.ID, VersionConstraint: "*", Type: DependencyRequired}}
	if err := graph.Add(first); err != nil {
		t.Fatal(err)
	}
	if err := graph.Add(second); err != nil {
		t.Fatal(err)
	}
	result, err := graph.Resolve(first.ID, "1.20.1", nil)
	if !errors.Is(err, ErrDependencyCycle) || len(result.Order) != 0 {
		t.Fatalf("cycle result=%#v err=%v", result, err)
	}
	graph = DefaultDependencyGraph()
	result, err = graph.Resolve("docker-compose", "system", map[string]string{})
	if err != nil || !result.Remediable {
		t.Fatalf("missing dependency result=%#v err=%v", result, err)
	}
}

func TestArtifactIdentityIncludesDigestAndVerifyRejectsCorruption(t *testing.T) {
	dir := t.TempDir()
	content := []byte("artifact")
	sum := sha256.Sum256(content)
	record := ArtifactRecord{SoftwareID: "nginx", Version: "1.20.1", Platform: "linux", Architecture: "amd64", Type: "ARCHIVE", SHA256: hex.EncodeToString(sum[:]), Size: int64(len(content))}
	path := filepath.Join(dir, "artifact")
	if err := os.WriteFile(path, content, 0o640); err != nil {
		t.Fatal(err)
	}
	if err := VerifyArtifactFile(path, record); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("tampered"), 0o640); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(VerifyArtifactFile(path, record), ErrArtifactChecksumMismatch) {
		t.Fatal("tampered artifact was accepted")
	}
	other := record
	other.SHA256 = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	if ArtifactCacheKey(record) == ArtifactCacheKey(other) {
		t.Fatal("cache identity ignored digest")
	}
	if err := ValidateArtifactURL("file:///etc/passwd", false); !errors.Is(err, ErrArtifactSourceForbidden) {
		t.Fatalf("file URL err=%v", err)
	}
	if err := ValidateArtifactURL("http://127.0.0.1/artifact", true); !errors.Is(err, ErrArtifactSourceForbidden) {
		t.Fatalf("private URL err=%v", err)
	}
	for _, name := range []string{"../escape", "/absolute", "C:/escape", "safe/../escape"} {
		if err := ValidateArchivePath(name); !errors.Is(err, ErrArtifactPathInvalid) {
			t.Fatalf("archive path %q err=%v", name, err)
		}
	}
	if _, err := NewArtifactManager(dir, 1<<20, 0); err != nil {
		t.Fatal(err)
	}
}

func TestWorkflowStagesAreMonotonicAndTerminalAware(t *testing.T) {
	if !StageTransitionAllowed(string(StageQueued), string(StagePreflight)) || !StageTransitionAllowed(string(StageVerifyingRuntime), string(StageSuccess)) {
		t.Fatal("valid stage transition rejected")
	}
	if StageTransitionAllowed(string(StageQueued), string(StageInstalling)) {
		t.Fatal("skipped stage transition accepted")
	}
	if ValidStage("arbitrary-shell") {
		t.Fatal("arbitrary stage accepted")
	}
	if !StageTransitionAllowed(string(StageInstalling), string(StageFailed)) || !StageTransitionAllowed(string(StageInstalling), string(StageCancelPending)) {
		t.Fatal("terminal failure/cancel transition rejected")
	}
}
