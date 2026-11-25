package deploy

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// The VERSION file is the one source of the product version
// (docs/versioning.md). These checks fail when a copy of it drifts.

var semanticVersion = regexp.MustCompile(`^(\d+)\.(\d+)\.(\d+)(-[0-9A-Za-z.-]+)?$`)

// deployedLine is the x.y.z of the build identities already running in
// production (v1.1.0-<commit>-r434). Build identities must never go back
// below it, so the product version must not either.
var deployedLine = [3]int{1, 1, 0}

func readRepoFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", filepath.FromSlash(path)))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func productVersion(t *testing.T) string {
	t.Helper()
	version := strings.TrimSpace(readRepoFile(t, "VERSION"))
	if !semanticVersion.MatchString(version) {
		t.Fatalf("VERSION holds %q, not a semantic version such as 1.1.0 or 1.2.0-rc.1", version)
	}
	return version
}

func TestProductVersionDoesNotGoBelowTheDeployedLine(t *testing.T) {
	match := semanticVersion.FindStringSubmatch(productVersion(t))
	for index := range deployedLine {
		part, _ := strconv.Atoi(match[index+1])
		if part != deployedLine[index] {
			if part < deployedLine[index] {
				t.Fatalf("VERSION %s is below %d.%d.%d, the line production already runs; build identities would go backwards", match[0], deployedLine[0], deployedLine[1], deployedLine[2])
			}
			return
		}
	}
}

func TestFrontendPackageVersionMatchesVERSION(t *testing.T) {
	want := productVersion(t)
	var pkg struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal([]byte(readRepoFile(t, "frontend/package.json")), &pkg); err != nil {
		t.Fatal(err)
	}
	if pkg.Version != want {
		t.Errorf("frontend/package.json version %q != VERSION %q; change both", pkg.Version, want)
	}
	var lock struct {
		Version  string `json:"version"`
		Packages map[string]struct {
			Version string `json:"version"`
		} `json:"packages"`
	}
	if err := json.Unmarshal([]byte(readRepoFile(t, "frontend/package-lock.json")), &lock); err != nil {
		t.Fatal(err)
	}
	if lock.Version != want || lock.Packages[""].Version != want {
		t.Errorf("frontend/package-lock.json version %q/%q != VERSION %q; run npm install --package-lock-only in frontend", lock.Version, lock.Packages[""].Version, want)
	}
}

// The desktop client shows the product version, which its builds read from
// VERSION; its own update version is desktop/VERSION plus the build number,
// and Windows file properties (app.rc) must carry that same desktop version.
func TestDesktopVersionsAgree(t *testing.T) {
	productVersion(t)
	for _, script := range []string{"desktop/build.sh", "deploy/build-release.sh"} {
		if !strings.Contains(readRepoFile(t, script), "../VERSION") {
			t.Errorf("%s no longer reads the product version from VERSION", script)
		}
	}
	desktop := strings.TrimSpace(readRepoFile(t, "desktop/VERSION"))
	if !regexp.MustCompile(`^\d+\.\d+$`).MatchString(desktop) {
		t.Fatalf("desktop/VERSION holds %q, want <major>.<minor> (the build number is appended)", desktop)
	}
	rc := readRepoFile(t, "desktop/app.rc")
	numeric := strings.ReplaceAll(desktop, ".", ",") + ","
	for _, want := range []string{"FILEVERSION " + numeric, "PRODUCTVERSION " + numeric, `"FileVersion", "` + desktop + `.`, `"ProductVersion", "` + desktop + `.`} {
		if !strings.Contains(rc, want) {
			t.Errorf("desktop/app.rc does not carry desktop version %s (missing %q)", desktop, want)
		}
	}
}

// The Deploy workflow builds its identity from VERSION, not from a second
// setting that could disagree with it.
func TestDeployWorkflowDerivesTheIdentityFromVERSION(t *testing.T) {
	workflow := readRepoFile(t, ".github/workflows/deploy.yml")
	if !strings.Contains(workflow, "deploy/ci/release-version.sh") {
		t.Error("deploy.yml does not take the release identity from deploy/ci/release-version.sh")
	}
	if !strings.Contains(readRepoFile(t, ".github/workflows/ci.yml"), "deploy/ci/release-version.sh") {
		t.Error("the CI package job does not name its package with deploy/ci/release-version.sh")
	}
	if !strings.Contains(readRepoFile(t, "deploy/ci/release-version.sh"), "< VERSION)") {
		t.Error("deploy/ci/release-version.sh does not read the VERSION file for the release identity")
	}
	if strings.Contains(workflow, "RELEASE_LINE") {
		t.Error("deploy.yml uses RELEASE_LINE again; the product version comes from VERSION")
	}
}
