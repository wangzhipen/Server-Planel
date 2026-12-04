package dockerops

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// Image vulnerability scans on Docker hosts (plan P-24). A scan runs Trivy
// on the host: the installed trivy command when there is one, otherwise
// Trivy's own image through Docker. It runs in the background; the panel
// keeps the latest result for each image so the image list can show it.

// TrivyImage is the Trivy release used when the host has no trivy command.
const TrivyImage = "aquasec/trivy:0.58.1"

const (
	scanTimeout     = 25 * time.Minute
	scanKeepImages  = 100
	scanKeepFinding = 60 // per severity
	scanSettingKey  = "docker.imagescan."
)

var imagePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/:@+-]{0,254}$`)

// ImageFinding is one vulnerability Trivy reported.
type ImageFinding struct {
	ID        string `json:"id"`
	Package   string `json:"package"`
	Installed string `json:"installed"`
	Fixed     string `json:"fixed,omitempty"`
	Severity  string `json:"severity"`
}

// ImageScan is the latest scan of one image on one host.
type ImageScan struct {
	Image      string         `json:"image"`
	Status     string         `json:"status"` // running, done, failed
	Scanner    string         `json:"scanner,omitempty"`
	StartedAt  time.Time      `json:"startedAt"`
	FinishedAt *time.Time     `json:"finishedAt,omitempty"`
	StartedBy  string         `json:"startedBy,omitempty"`
	Critical   int            `json:"critical"`
	High       int            `json:"high"`
	Medium     int            `json:"medium"`
	Low        int            `json:"low"`
	Unknown    int            `json:"unknown"`
	Fixable    int            `json:"fixable"`
	Findings   []ImageFinding `json:"findings"`
	Truncated  bool           `json:"truncated,omitempty"`
	Error      string         `json:"error,omitempty"`
}

// ScanStore keeps scan results between restarts; it may be nil.
type ScanStore interface {
	Get(context.Context, string) (string, bool, error)
	SetMany(context.Context, map[string]string) error
}

type scanState struct {
	mu     sync.Mutex
	loaded map[string]bool
	byHost map[string]map[string]ImageScan
}

// ImageScanCommand scans one image and prints counts and the worst findings.
func ImageScanCommand(image string) (string, error) {
	if !imagePattern.MatchString(image) || strings.Contains(image, "..") {
		return "", fmt.Errorf("%w: image %q", ErrInvalid, image)
	}
	template := `{{range .}}{{range .Vulnerabilities}}{{.VulnerabilityID}}|{{.PkgName}}|{{.InstalledVersion}}|{{.FixedVersion}}|{{.Severity}}{{"\n"}}{{end}}{{end}}`
	args := `image --quiet --no-progress --scanners vuln --timeout 20m --format template --template "$TPL" "$IMG"`
	return prelude + `IMG=` + quote(image) + `; TPL=` + quote(template) + `
T=$(mktemp); trap 'rm -f "$T" "$T.err"' EXIT HUP INT TERM
LOW=""; command -v nice >/dev/null 2>&1 && LOW="nice -n 19"
if command -v trivy >/dev/null 2>&1; then
  echo "SCANNER trivy"
  $LOW trivy ` + args + ` > "$T" 2> "$T.err" || { echo FAILED; tail -n 5 "$T.err"; exit 0; }
else
  echo "SCANNER container"
  $LOW $D run --rm -v /var/run/docker.sock:/var/run/docker.sock:ro -v server-panel-trivy-cache:/root/.cache/ ` + TrivyImage + ` ` + args + ` > "$T" 2> "$T.err" || { echo FAILED; tail -n 5 "$T.err"; exit 0; }
fi
awk -F'|' 'NF>=5 {f="nofix"; if ($4 != "") f="fix"; print "COUNT " $5 " " f}' "$T" | sort | uniq -c
for s in CRITICAL HIGH MEDIUM LOW UNKNOWN; do grep "|$s\$" "$T" | sort -u | head -n ` + strconv.Itoa(scanKeepFinding+1) + ` | sed 's/^/V|/'; done
echo SCANDONE
`, nil
}

// ParseImageScan reads ImageScanCommand's output into scan.
func ParseImageScan(output string, scan *ImageScan) {
	scan.Findings = []ImageFinding{}
	perSeverity := map[string]int{}
	done := false
	var failure []string
	failed := false
	for _, line := range strings.Split(strings.ReplaceAll(output, "\r", ""), "\n") {
		trimmed := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(trimmed, "SCANNER "):
			scan.Scanner = strings.TrimPrefix(trimmed, "SCANNER ")
		case trimmed == "FAILED":
			failed = true
		case trimmed == "SCANDONE":
			done = true
		case failed:
			if trimmed != "" {
				failure = append(failure, trimmed)
			}
		case strings.HasPrefix(trimmed, "V|"):
			parts := strings.Split(strings.TrimPrefix(trimmed, "V|"), "|")
			if len(parts) < 5 {
				continue
			}
			severity := strings.ToUpper(parts[4])
			perSeverity[severity]++
			if perSeverity[severity] > scanKeepFinding {
				scan.Truncated = true
				continue
			}
			scan.Findings = append(scan.Findings, ImageFinding{ID: parts[0], Package: parts[1], Installed: parts[2], Fixed: parts[3], Severity: severity})
		default:
			fields := strings.Fields(trimmed)
			if len(fields) == 4 && fields[1] == "COUNT" {
				n, err := strconv.Atoi(fields[0])
				if err != nil {
					continue
				}
				switch strings.ToUpper(fields[2]) {
				case "CRITICAL":
					scan.Critical += n
				case "HIGH":
					scan.High += n
				case "MEDIUM":
					scan.Medium += n
				case "LOW":
					scan.Low += n
				default:
					scan.Unknown += n
				}
				if fields[3] == "fix" {
					scan.Fixable += n
				}
			}
		}
	}
	switch {
	case failed:
		scan.Status = "failed"
		scan.Error = scanFailure(scan.Scanner, failure)
	case !done:
		scan.Status = "failed"
		scan.Error = "扫描没有完成，输出不完整"
	default:
		scan.Status = "done"
	}
}

func scanFailure(scanner string, lines []string) string {
	detail := clip(strings.Join(lines, " "), 600)
	hint := ""
	lower := strings.ToLower(detail)
	switch {
	case scanner == "container" && (strings.Contains(lower, "pull") || strings.Contains(lower, "manifest") || strings.Contains(lower, "registry") || strings.Contains(lower, "timeout") || strings.Contains(lower, "tls")):
		hint = "主机拉取 Trivy 镜像失败：请给 Docker 配置镜像加速，或在主机上安装 trivy 命令后再扫描。"
	case strings.Contains(lower, "db") && (strings.Contains(lower, "download") || strings.Contains(lower, "fetch")):
		hint = "Trivy 下载漏洞库失败：主机需要能访问 ghcr.io，或在主机上配置 Trivy 的漏洞库镜像。"
	case strings.Contains(lower, "no such image") || strings.Contains(lower, "unable to find"):
		hint = "主机上找不到这个镜像。"
	}
	if hint == "" {
		return detail
	}
	if detail == "" {
		return hint
	}
	return hint + " " + detail
}

func (s *Service) scans() *scanState {
	s.scanOnce.Do(func() {
		s.scanState = &scanState{loaded: map[string]bool{}, byHost: map[string]map[string]ImageScan{}}
	})
	return s.scanState
}

// hostScans returns the host's scans, loading them from the store once.
// The caller holds state.mu.
func (s *Service) hostScans(ctx context.Context, state *scanState, hostID string) map[string]ImageScan {
	if state.byHost[hostID] == nil {
		state.byHost[hostID] = map[string]ImageScan{}
	}
	if !state.loaded[hostID] && s.ScanStore != nil {
		state.loaded[hostID] = true
		if raw, ok, err := s.ScanStore.Get(ctx, scanSettingKey+hostID); err == nil && ok {
			var saved []ImageScan
			if json.Unmarshal([]byte(raw), &saved) == nil {
				for _, scan := range saved {
					if scan.Status == "running" {
						// The panel restarted during the scan.
						scan.Status, scan.Error = "failed", "面板重启，扫描中断，请重新扫描"
					}
					state.byHost[hostID][scan.Image] = scan
				}
			}
		}
	}
	return state.byHost[hostID]
}

func (s *Service) saveScans(hostID string, scans map[string]ImageScan) {
	if s.ScanStore == nil {
		return
	}
	list := make([]ImageScan, 0, len(scans))
	for _, scan := range scans {
		list = append(list, scan)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].StartedAt.After(list[j].StartedAt) })
	if len(list) > scanKeepImages {
		list = list[:scanKeepImages]
	}
	raw, err := json.Marshal(list)
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = s.ScanStore.SetMany(ctx, map[string]string{scanSettingKey + hostID: string(raw)})
}

// ImageScans lists the latest scan of each image on the host, newest first.
func (s *Service) ImageScans(ctx context.Context, user hosts.User, hostID string) ([]ImageScan, error) {
	if err := s.host(user, hostID, hosts.LevelView); err != nil {
		return nil, err
	}
	state := s.scans()
	state.mu.Lock()
	defer state.mu.Unlock()
	list := []ImageScan{}
	for _, scan := range s.hostScans(ctx, state, hostID) {
		list = append(list, scan)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].StartedAt.After(list[j].StartedAt) })
	return list, nil
}

// ErrScanRunning means the image is already being scanned.
var ErrScanRunning = errors.New("this image is already being scanned")

// StartImageScan scans the image in the background. It needs manage access:
// without a trivy command the host pulls Trivy's image.
func (s *Service) StartImageScan(ctx context.Context, user hosts.User, hostID, image string) (ImageScan, error) {
	image = strings.TrimSpace(image)
	command, err := ImageScanCommand(image)
	if err != nil {
		return ImageScan{}, err
	}
	if err := s.host(user, hostID, hosts.LevelManage); err != nil {
		return ImageScan{}, err
	}
	state := s.scans()
	state.mu.Lock()
	scans := s.hostScans(ctx, state, hostID)
	if current, ok := scans[image]; ok && current.Status == "running" {
		state.mu.Unlock()
		return current, ErrScanRunning
	}
	scan := ImageScan{Image: image, Status: "running", StartedAt: s.now().UTC(), StartedBy: user.ID, Findings: []ImageFinding{}}
	scans[image] = scan
	s.saveScans(hostID, scans)
	state.mu.Unlock()
	if s.Record != nil {
		s.Record(user, hostID, "docker.image.scan", image, nil)
	}
	go s.runImageScan(user, hostID, command, scan)
	return scan, nil
}

func (s *Service) runImageScan(user hosts.User, hostID, command string, scan ImageScan) {
	ctx, cancel := context.WithTimeout(context.Background(), scanTimeout+time.Minute)
	defer cancel()
	result, err := s.Exec(ctx, user, hostID, command, scanTimeout)
	switch {
	case err != nil:
		scan.Status, scan.Error = "failed", clip(err.Error(), 600)
	case result.TimedOut:
		scan.Status, scan.Error = "failed", "扫描超时（25 分钟）。第一次扫描要下载 Trivy 和漏洞库，主机网络慢时可能超时，可以再试一次。"
	case result.ExitCode != 0:
		scan.Status, scan.Error = "failed", clip(lastLine(result.Output), 600)
	default:
		ParseImageScan(result.Output, &scan)
	}
	finished := s.now().UTC()
	scan.FinishedAt = &finished
	state := s.scans()
	state.mu.Lock()
	scans := s.hostScans(context.Background(), state, hostID)
	if current, ok := scans[scan.Image]; !ok || current.StartedAt.Equal(scan.StartedAt) {
		scans[scan.Image] = scan
		s.saveScans(hostID, scans)
	}
	state.mu.Unlock()
}
