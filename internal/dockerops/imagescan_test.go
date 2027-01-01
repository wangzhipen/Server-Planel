package dockerops

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hostexec"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

const trivyLines = `CVE-2024-0001|openssl|3.0.1|3.0.2|CRITICAL
CVE-2024-0002|zlib|1.2.11||HIGH
CVE-2024-0003|curl|7.80|7.81|HIGH
CVE-2024-0003|curl|7.80|7.81|HIGH
CVE-2024-0004|bash|5.1||LOW
`

// runScript runs the scan command with fake docker and trivy commands.
func runScript(t *testing.T, withTrivy bool, image string) string {
	t.Helper()
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not available")
	}
	dir := t.TempDir()
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	args := filepath.Join(dir, "args")
	// The shell sees Git Bash paths on Windows (/c/Users/...).
	shellDir := filepath.ToSlash(dir)
	if runtime.GOOS == "windows" && len(shellDir) > 2 && shellDir[1] == ':' {
		shellDir = "/" + strings.ToLower(shellDir[:1]) + shellDir[2:]
	}
	shellArgs := "'" + shellDir + "/args'"
	write("docker", `[ "$1" = info ] && exit 0
echo "$@" > `+shellArgs+`
cat <<'EOF'
`+trivyLines+`EOF
`)
	if withTrivy {
		write("trivy", `echo "$@" > `+shellArgs+`
cat <<'EOF'
`+trivyLines+`EOF
`)
	}
	command, err := ImageScanCommand(image)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", "-c", command)
	cmd.Env = []string{"PATH=" + shellDir + ":/usr/bin:/bin", "HOME=" + dir, "TMPDIR=" + shellDir}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	used, _ := os.ReadFile(args)
	return string(out) + "\nARGS " + string(used)
}

func TestImageScanWithTrivyOnTheHost(t *testing.T) {
	output := runScript(t, true, "nginx:1.25")
	if !strings.Contains(output, "ARGS image --quiet") || !strings.Contains(output, "nginx:1.25") || strings.Contains(output, "aquasec/trivy") {
		t.Fatalf("trivy was not run on the image:\n%s", output)
	}
	var scan ImageScan
	ParseImageScan(output, &scan)
	if scan.Status != "done" || scan.Scanner != "trivy" {
		t.Fatalf("scan = %+v", scan)
	}
	// The duplicate curl line counts once in findings but twice in totals,
	// as Trivy reports it for two layers.
	if scan.Critical != 1 || scan.High != 3 || scan.Low != 1 || scan.Fixable != 3 {
		t.Fatalf("counts = %+v", scan)
	}
	if len(scan.Findings) != 4 || scan.Findings[0].ID != "CVE-2024-0001" || scan.Findings[0].Fixed != "3.0.2" || scan.Findings[1].ID != "CVE-2024-0002" || scan.Findings[1].Fixed != "" {
		t.Fatalf("findings = %+v", scan.Findings)
	}
}

func TestImageScanFallsBackToTrivysImage(t *testing.T) {
	output := runScript(t, false, "registry.example.com/team/app@sha256:abc")
	if !strings.Contains(output, "ARGS run --rm") || !strings.Contains(output, TrivyImage) || !strings.Contains(output, "registry.example.com/team/app@sha256:abc") {
		t.Fatalf("Trivy's image was not used:\n%s", output)
	}
	var scan ImageScan
	ParseImageScan(output, &scan)
	if scan.Status != "done" || scan.Scanner != "container" || scan.Critical != 1 {
		t.Fatalf("scan = %+v", scan)
	}
}

func TestImageScanRefusesOddNames(t *testing.T) {
	for _, image := range []string{"", "-x", "a b", "a;rm -rf /", "$(id)", "a/../b", strings.Repeat("a", 300)} {
		if _, err := ImageScanCommand(image); !errors.Is(err, ErrInvalid) {
			t.Errorf("%q accepted", image)
		}
	}
}

func TestImageScanFailureSaysWhatToDo(t *testing.T) {
	var scan ImageScan
	ParseImageScan("SCANNER container\nFAILED\nUnable to find image 'aquasec/trivy:0.58.1' locally\nError response from daemon: Get \"https://registry-1.docker.io/v2/\": net/http: request canceled (Client.Timeout exceeded)\n", &scan)
	if scan.Status != "failed" || !strings.Contains(scan.Error, "镜像加速") {
		t.Fatalf("scan = %+v", scan)
	}
	scan = ImageScan{}
	ParseImageScan("SCANNER trivy\nCOUNT", &scan)
	if scan.Status != "failed" {
		t.Fatalf("an unfinished scan passed: %+v", scan)
	}
}

type memoryStore struct {
	mu     sync.Mutex
	values map[string]string
}

func (m *memoryStore) Get(_ context.Context, key string) (string, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	value, ok := m.values[key]
	return value, ok, nil
}

func (m *memoryStore) SetMany(_ context.Context, values map[string]string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for key, value := range values {
		m.values[key] = value
	}
	return nil
}

func TestImageScanRunsInTheBackgroundAndIsKept(t *testing.T) {
	store := &memoryStore{values: map[string]string{}}
	release := make(chan struct{})
	var audited []string
	service := &Service{Hosts: fakeHosts{}, ScanStore: store, Exec: func(_ context.Context, _ hosts.User, _ string, command string, _ time.Duration) (hostexec.Result, error) {
		<-release
		return hostexec.Result{Output: "SCANNER trivy\n      2 COUNT HIGH fix\nV|CVE-1|a|1|2|HIGH\nV|CVE-2|b|1|2|HIGH\nSCANDONE\n"}, nil
	}, Record: func(_ hosts.User, _ string, action, target string, _ error) {
		audited = append(audited, action+" "+target)
	}}
	user := hosts.User{ID: "u", Role: "admin"}
	ctx := context.Background()

	scan, err := service.StartImageScan(ctx, user, "h", "nginx:1.25")
	if err != nil || scan.Status != "running" {
		t.Fatalf("%+v %v", scan, err)
	}
	if _, err := service.StartImageScan(ctx, user, "h", "nginx:1.25"); !errors.Is(err, ErrScanRunning) {
		t.Fatalf("a second scan of the same image started: %v", err)
	}
	if len(audited) != 1 || audited[0] != "docker.image.scan nginx:1.25" {
		t.Fatalf("audit = %v", audited)
	}
	close(release)
	deadline := time.Now().Add(5 * time.Second)
	var list []ImageScan
	for time.Now().Before(deadline) {
		list, _ = service.ImageScans(ctx, user, "h")
		if len(list) == 1 && list[0].Status != "running" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if len(list) != 1 || list[0].Status != "done" || list[0].High != 2 || len(list[0].Findings) != 2 || list[0].FinishedAt == nil {
		t.Fatalf("scans = %+v", list)
	}

	// A new panel process reads the result back.
	again := &Service{Hosts: fakeHosts{}, ScanStore: store, Exec: service.Exec}
	if list, _ := again.ImageScans(ctx, user, "h"); len(list) != 1 || list[0].High != 2 {
		t.Fatalf("result not kept: %+v", list)
	}
	if _, err := again.ImageScans(ctx, user, "win"); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("windows host: %v", err)
	}
}
