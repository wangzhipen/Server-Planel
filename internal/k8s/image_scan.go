package k8s

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/google/uuid"
)

// Image vulnerability scanning (design KA6): runs a non-privileged Trivy Job
// in the cluster's dedicated build/scan namespace, parses CVE findings, stores
// results per image, warns on critical vulnerabilities during Plan (never
// blocking deploys), and exposes cluster-wide image posture.

const (
	defaultTrivyImage = "aquasec/trivy:0.58.2"
	imageScanNS       = "server-panel-build"
)

func init() {
	schema = append(schema,
		`CREATE TABLE IF NOT EXISTS k8s_image_scans (
			id TEXT PRIMARY KEY,
			cluster_id TEXT NOT NULL,
			image TEXT NOT NULL,
			status TEXT NOT NULL,
			critical INTEGER NOT NULL DEFAULT 0,
			high INTEGER NOT NULL DEFAULT 0,
			medium INTEGER NOT NULL DEFAULT 0,
			low INTEGER NOT NULL DEFAULT 0,
			summary TEXT NOT NULL DEFAULT '',
			data TEXT NOT NULL DEFAULT '',
			scanned_at TEXT NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS k8s_image_scans_cluster_img ON k8s_image_scans (cluster_id, image, scanned_at DESC)`,
		`CREATE TABLE IF NOT EXISTS k8s_image_scan_settings (cluster_id TEXT PRIMARY KEY, data TEXT NOT NULL)`,
	)
}

type ImageScanSettings struct {
	WarnOnCritical bool   `json:"warnOnCritical"`
	DailyScan      bool   `json:"dailyScan"`
	TrivyImage     string `json:"trivyImage,omitempty"`
	DBRepository   string `json:"dbRepository,omitempty"`
	OfflineDB      bool   `json:"offlineDb,omitempty"`
}

type ImageVulnerability struct {
	CVE              string `json:"cve"`
	Package          string `json:"package"`
	InstalledVersion string `json:"installedVersion"`
	FixedVersion     string `json:"fixedVersion,omitempty"`
	Severity         string `json:"severity"` // CRITICAL | HIGH | MEDIUM | LOW
	Title            string `json:"title,omitempty"`
}

type ImageScanRecord struct {
	ID              string               `json:"id"`
	ClusterID       string               `json:"clusterId"`
	Image           string               `json:"image"`
	Status          string               `json:"status"` // running | done | failed
	Critical        int                  `json:"critical"`
	High            int                  `json:"high"`
	Medium          int                  `json:"medium"`
	Low             int                  `json:"low"`
	Summary         string               `json:"summary,omitempty"`
	Error           string               `json:"error,omitempty"`
	Vulnerabilities []ImageVulnerability `json:"vulnerabilities,omitempty"`
	Workloads       []string             `json:"workloads,omitempty"`
	ScannedAt       time.Time            `json:"scannedAt"`
}

type ImageScanOverview struct {
	ClusterID     string            `json:"clusterId"`
	Settings      ImageScanSettings `json:"settings"`
	Images        []ImageScanRecord `json:"images"`
	TotalImages   int               `json:"totalImages"`
	ScannedImages int               `json:"scannedImages"`
	CriticalTotal int               `json:"criticalTotal"`
	HighTotal     int               `json:"highTotal"`
}

type ImageScanInput struct {
	Image string `json:"image"`
}

func defaultImageScanSettings() ImageScanSettings {
	return ImageScanSettings{
		WarnOnCritical: true,
		DailyScan:      false,
		TrivyImage:     defaultTrivyImage,
	}
}

func (s Store) imageScanSettings(ctx context.Context, clusterID string) ImageScanSettings {
	cfg := defaultImageScanSettings()
	if s.DB == nil {
		return cfg
	}
	var raw string
	if err := s.DB.QueryRowContext(ctx, `SELECT data FROM k8s_image_scan_settings WHERE cluster_id=?`, clusterID).Scan(&raw); err == nil && raw != "" {
		_ = json.Unmarshal([]byte(raw), &cfg)
	}
	if strings.TrimSpace(cfg.TrivyImage) == "" {
		cfg.TrivyImage = defaultTrivyImage
	}
	return cfg
}

func (s Store) saveImageScanSettings(ctx context.Context, clusterID string, cfg ImageScanSettings) error {
	if s.DB == nil {
		return ErrInvalid
	}
	if strings.TrimSpace(cfg.TrivyImage) == "" {
		cfg.TrivyImage = defaultTrivyImage
	}
	raw, _ := json.Marshal(cfg)
	_, err := s.DB.ExecContext(ctx, `INSERT INTO k8s_image_scan_settings (cluster_id, data) VALUES (?, ?) ON CONFLICT (cluster_id) DO UPDATE SET data=excluded.data`, clusterID, string(raw))
	return err
}

func (s Store) saveImageScan(ctx context.Context, rec ImageScanRecord) error {
	if s.DB == nil {
		return ErrInvalid
	}
	payload, _ := json.Marshal(struct {
		Error           string               `json:"error,omitempty"`
		Vulnerabilities []ImageVulnerability `json:"vulnerabilities,omitempty"`
	}{Error: rec.Error, Vulnerabilities: rec.Vulnerabilities})
	_, err := s.DB.ExecContext(ctx,
		`INSERT INTO k8s_image_scans (id, cluster_id, image, status, critical, high, medium, low, summary, data, scanned_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT (id) DO UPDATE SET status=excluded.status, critical=excluded.critical, high=excluded.high, medium=excluded.medium, low=excluded.low, summary=excluded.summary, data=excluded.data, scanned_at=excluded.scanned_at`,
		rec.ID, rec.ClusterID, rec.Image, rec.Status, rec.Critical, rec.High, rec.Medium, rec.Low, rec.Summary, string(payload), rec.ScannedAt.UTC().Format(time.RFC3339Nano),
	)
	return err
}

func (s Store) latestImageScans(ctx context.Context, clusterID string) (map[string]ImageScanRecord, error) {
	out := map[string]ImageScanRecord{}
	if s.DB == nil {
		return out, nil
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT id, cluster_id, image, status, critical, high, medium, low, summary, data, scanned_at FROM k8s_image_scans WHERE cluster_id=? ORDER BY scanned_at DESC LIMIT 500`, clusterID)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var rec ImageScanRecord
		var rawData, scannedAt string
		if err := rows.Scan(&rec.ID, &rec.ClusterID, &rec.Image, &rec.Status, &rec.Critical, &rec.High, &rec.Medium, &rec.Low, &rec.Summary, &rawData, &scannedAt); err != nil {
			continue
		}
		if _, exists := out[rec.Image]; exists {
			continue
		}
		rec.ScannedAt, _ = time.Parse(time.RFC3339Nano, scannedAt)
		if rawData != "" {
			var extra struct {
				Error           string               `json:"error,omitempty"`
				Vulnerabilities []ImageVulnerability `json:"vulnerabilities,omitempty"`
			}
			if json.Unmarshal([]byte(rawData), &extra) == nil {
				rec.Error = extra.Error
				rec.Vulnerabilities = extra.Vulnerabilities
			}
		}
		out[rec.Image] = rec
	}
	return out, rows.Err()
}

func (s Store) latestImageScan(ctx context.Context, clusterID, image string) (ImageScanRecord, bool) {
	if s.DB == nil {
		return ImageScanRecord{}, false
	}
	var rec ImageScanRecord
	var rawData, scannedAt string
	err := s.DB.QueryRowContext(ctx, `SELECT id, cluster_id, image, status, critical, high, medium, low, summary, data, scanned_at FROM k8s_image_scans WHERE cluster_id=? AND image=? ORDER BY scanned_at DESC LIMIT 1`, clusterID, image).
		Scan(&rec.ID, &rec.ClusterID, &rec.Image, &rec.Status, &rec.Critical, &rec.High, &rec.Medium, &rec.Low, &rec.Summary, &rawData, &scannedAt)
	if errors.Is(err, sql.ErrNoRows) || err != nil {
		return ImageScanRecord{}, false
	}
	rec.ScannedAt, _ = time.Parse(time.RFC3339Nano, scannedAt)
	if rawData != "" {
		var extra struct {
			Error           string               `json:"error,omitempty"`
			Vulnerabilities []ImageVulnerability `json:"vulnerabilities,omitempty"`
		}
		if json.Unmarshal([]byte(rawData), &extra) == nil {
			rec.Error = extra.Error
			rec.Vulnerabilities = extra.Vulnerabilities
		}
	}
	return rec, true
}

// ListImageScans discovers all in-use container images in the cluster and merges
// them with the latest stored Trivy scan results.
func (s *Service) ListImageScans(ctx context.Context, user hosts.User, clusterID string) (ImageScanOverview, error) {
	cluster, err := s.Cluster(ctx, user, clusterID)
	if err != nil {
		return ImageScanOverview{}, err
	}
	client, err := s.client(ctx, cluster)
	if err != nil {
		return ImageScanOverview{}, err
	}
	as := s.Identity(ctx, user)
	q := url.Values{"limit": {"500"}}
	var deployments, statefulSets, daemonSets list
	concurrently(
		func() { _ = client.Do(ctx, Request{Path: "/apis/apps/v1/deployments", Query: q, As: as}, &deployments) },
		func() {
			_ = client.Do(ctx, Request{Path: "/apis/apps/v1/statefulsets", Query: q, As: as}, &statefulSets)
		},
		func() { _ = client.Do(ctx, Request{Path: "/apis/apps/v1/daemonsets", Query: q, As: as}, &daemonSets) },
	)

	workloadsByImage := map[string][]string{}
	collect := func(kind string, items []map[string]any) {
		for _, item := range items {
			meta := mapOf(item["metadata"])
			ns, name := str(meta, "namespace"), str(meta, "name")
			if isSystemNamespace(ns) {
				continue
			}
			ref := kind + "/" + ns + "/" + name
			for _, rawC := range anyList(dig(item, "spec", "template", "spec", "containers")) {
				img := strings.TrimSpace(str(mapOf(rawC), "image"))
				if img == "" {
					continue
				}
				if !containsString(workloadsByImage[img], ref) {
					workloadsByImage[img] = append(workloadsByImage[img], ref)
				}
			}
		}
	}
	collect("Deployment", deployments.Items)
	collect("StatefulSet", statefulSets.Items)
	collect("DaemonSet", daemonSets.Items)

	stored, _ := s.Store.latestImageScans(ctx, cluster.ID)
	seen := map[string]bool{}
	overview := ImageScanOverview{
		ClusterID: cluster.ID,
		Settings:  s.Store.imageScanSettings(ctx, cluster.ID),
		Images:    []ImageScanRecord{},
	}

	for img, wls := range workloadsByImage {
		seen[img] = true
		rec, ok := stored[img]
		if !ok {
			rec = ImageScanRecord{ClusterID: cluster.ID, Image: img, Status: "unscanned"}
		}
		sort.Strings(wls)
		rec.Workloads = wls
		overview.Images = append(overview.Images, rec)
	}
	for img, rec := range stored {
		if !seen[img] {
			overview.Images = append(overview.Images, rec)
		}
	}

	for _, rec := range overview.Images {
		overview.TotalImages++
		if rec.Status == "done" {
			overview.ScannedImages++
			overview.CriticalTotal += rec.Critical
			overview.HighTotal += rec.High
		}
	}
	sort.Slice(overview.Images, func(i, j int) bool {
		if overview.Images[i].Critical != overview.Images[j].Critical {
			return overview.Images[i].Critical > overview.Images[j].Critical
		}
		if overview.Images[i].High != overview.Images[j].High {
			return overview.Images[i].High > overview.Images[j].High
		}
		return overview.Images[i].Image < overview.Images[j].Image
	})
	return overview, nil
}

// SaveImageScanSettings updates per-cluster image scan preferences (admin only).
func (s *Service) SaveImageScanSettings(ctx context.Context, user hosts.User, clusterID string, cfg ImageScanSettings) (ImageScanSettings, error) {
	if user.Role != "admin" {
		return ImageScanSettings{}, ErrDenied
	}
	cluster, err := s.Cluster(ctx, user, clusterID)
	if err != nil {
		return ImageScanSettings{}, err
	}
	if err := s.Store.saveImageScanSettings(ctx, cluster.ID, cfg); err != nil {
		return ImageScanSettings{}, err
	}
	s.audit(ctx, user, "k8s.image_scan.settings", cluster, "success", "updated image scan settings")
	return s.Store.imageScanSettings(ctx, cluster.ID), nil
}

// StartImageScan launches an unprivileged Trivy Job in server-panel-build to
// scan one container image and persists the parsed vulnerability report.
func (s *Service) StartImageScan(ctx context.Context, user hosts.User, clusterID string, input ImageScanInput) (ImageScanRecord, error) {
	if user.Role != "admin" && user.Role != "member" {
		return ImageScanRecord{}, ErrDenied
	}
	image := strings.TrimSpace(input.Image)
	if image == "" || len(image) > 300 || strings.ContainsAny(image, " \t\r\n;|&$`'\"") {
		return ImageScanRecord{}, fmt.Errorf("%w: invalid image reference", ErrInvalid)
	}
	cluster, err := s.Cluster(ctx, user, clusterID)
	if err != nil {
		return ImageScanRecord{}, err
	}
	client, err := s.client(ctx, cluster)
	if err != nil {
		return ImageScanRecord{}, err
	}
	settings := s.Store.imageScanSettings(ctx, cluster.ID)
	rec := ImageScanRecord{
		ID:        uuid.NewString(),
		ClusterID: cluster.ID,
		Image:     image,
		Status:    "running",
		Summary:   "scanning image with Trivy",
		ScannedAt: s.now(),
	}
	if err := s.Store.saveImageScan(ctx, rec); err != nil {
		return ImageScanRecord{}, err
	}
	s.audit(ctx, user, "k8s.image_scan.start", cluster, "success", "scan "+image)

	go s.runTrivyScanJob(context.WithoutCancel(ctx), cluster, client, settings, rec)
	return rec, nil
}

func (s *Service) runTrivyScanJob(parent context.Context, cluster Cluster, client *Client, cfg ImageScanSettings, rec ImageScanRecord) {
	ctx, cancel := context.WithTimeout(parent, 5*time.Minute)
	defer cancel()

	// Ensure server-panel-build namespace exists (impersonating panelIdentity so
	// the server-panel ServiceAccount uses its cluster-admin binding).
	nsRaw, _ := json.Marshal(map[string]any{
		"apiVersion": "v1",
		"kind":       "Namespace",
		"metadata":   map[string]any{"name": imageScanNS},
	})
	_ = client.Do(ctx, Request{Method: "POST", Path: "/api/v1/namespaces", Body: nsRaw, ContentType: "application/json", As: panelIdentity}, nil)

	sum := sha256.Sum256([]byte(rec.ID))
	jobName := "trivy-scan-" + hex.EncodeToString(sum[:5])
	args := []string{"image", "--format", "json", "--quiet", "--scanners", "vuln", "--no-progress"}
	if db := strings.TrimSpace(cfg.DBRepository); db != "" {
		args = append(args, "--db-repository", db)
	}
	if cfg.OfflineDB {
		args = append(args, "--skip-db-update")
	}
	args = append(args, rec.Image)

	jobObj := map[string]any{
		"apiVersion": "batch/v1",
		"kind":       "Job",
		"metadata": map[string]any{
			"name":      jobName,
			"namespace": imageScanNS,
			"labels":    map[string]any{"app.kubernetes.io/managed-by": "server-panel", "server-panel/scan-id": rec.ID},
		},
		"spec": map[string]any{
			"backoffLimit":            0,
			"activeDeadlineSeconds":   270,
			"ttlSecondsAfterFinished": 120,
			"template": map[string]any{
				"spec": map[string]any{
					"restartPolicy": "Never",
					"securityContext": map[string]any{
						"runAsNonRoot": true,
						"runAsUser":    65532,
					},
					"containers": []any{
						map[string]any{
							"name":  "trivy",
							"image": cfg.TrivyImage,
							"args":  args,
							"resources": map[string]any{
								"requests": map[string]any{"cpu": "100m", "memory": "256Mi"},
								"limits":   map[string]any{"cpu": "1", "memory": "1Gi"},
							},
						},
					},
				},
			},
		},
	}

	fail := func(msg string) {
		rec.Status = "failed"
		rec.Error = msg
		rec.Summary = msg
		rec.ScannedAt = s.now()
		_ = s.Store.saveImageScan(context.Background(), rec)
	}

	jobRaw, _ := json.Marshal(jobObj)
	if err := client.Do(ctx, Request{Method: "POST", Path: "/apis/batch/v1/namespaces/" + imageScanNS + "/jobs", Body: jobRaw, ContentType: "application/json", As: panelIdentity}, nil); err != nil {
		fail("failed to create Trivy scan Job: " + err.Error())
		return
	}
	defer func() {
		_ = client.Do(context.Background(), Request{
			Method: "DELETE",
			Path:   "/apis/batch/v1/namespaces/" + imageScanNS + "/jobs/" + jobName,
			Query:  url.Values{"propagationPolicy": {"Background"}},
			As:     panelIdentity,
		}, nil)
	}()

	// Poll Job completion.
	for {
		select {
		case <-ctx.Done():
			fail("image scan timed out")
			return
		case <-time.After(3 * time.Second):
		}
		var job map[string]any
		if err := client.Do(ctx, Request{Path: "/apis/batch/v1/namespaces/" + imageScanNS + "/jobs/" + jobName, As: panelIdentity}, &job); err != nil {
			continue
		}
		succeeded := int(num(dig(job, "status", "succeeded")))
		failed := int(num(dig(job, "status", "failed")))
		if succeeded == 0 && failed == 0 {
			continue
		}
		// Find the job pod and read its JSON stdout.
		var pods list
		_ = client.Do(ctx, Request{
			Path:  "/api/v1/namespaces/" + imageScanNS + "/pods",
			Query: url.Values{"labelSelector": {"job-name=" + jobName}},
			As:    panelIdentity,
		}, &pods)
		if len(pods.Items) == 0 {
			fail("scan pod not found")
			return
		}
		podName := str(mapOf(pods.Items[0]["metadata"]), "name")
		logStream, logErr := client.Stream(ctx, Request{Path: "/api/v1/namespaces/" + imageScanNS + "/pods/" + url.PathEscape(podName) + "/log", Query: url.Values{"container": {"trivy"}}, As: panelIdentity})
		if logErr != nil {
			fail("failed to read scan output: " + logErr.Error())
			return
		}
		rawLog, readErr := io.ReadAll(io.LimitReader(logStream, 16<<20))
		_ = logStream.Close()
		if readErr != nil {
			fail("failed to read scan output: " + readErr.Error())
			return
		}
		if failed > 0 {
			msg := strings.TrimSpace(string(rawLog))
			if len(msg) > 300 {
				msg = msg[:300]
			}
			if msg == "" {
				msg = "Trivy scan job failed"
			}
			fail(msg)
			return
		}
		parsed, parseErr := ParseTrivyReport(rawLog)
		if parseErr != nil {
			fail("could not parse Trivy report: " + parseErr.Error())
			return
		}
		rec.Status = "done"
		rec.Critical = parsed.Critical
		rec.High = parsed.High
		rec.Medium = parsed.Medium
		rec.Low = parsed.Low
		rec.Vulnerabilities = parsed.Vulnerabilities
		rec.Summary = fmt.Sprintf("Critical: %d, High: %d, Medium: %d, Low: %d", rec.Critical, rec.High, rec.Medium, rec.Low)
		rec.ScannedAt = s.now()
		_ = s.Store.saveImageScan(context.Background(), rec)
		return
	}
}

// ParseTrivyReport parses Trivy's `--format json` stdout into structured counts
// and top vulnerabilities (capped at 100 entries, Critical/High first).
func ParseTrivyReport(raw []byte) (ImageScanRecord, error) {
	// Trivy may emit non-JSON log lines before `{`; locate first `{`.
	text := string(raw)
	if idx := strings.IndexByte(text, '{'); idx > 0 {
		text = text[idx:]
	}
	var doc struct {
		Results []struct {
			Vulnerabilities []struct {
				VulnerabilityID  string `json:"VulnerabilityID"`
				PkgName          string `json:"PkgName"`
				InstalledVersion string `json:"InstalledVersion"`
				FixedVersion     string `json:"FixedVersion"`
				Severity         string `json:"Severity"`
				Title            string `json:"Title"`
			} `json:"Vulnerabilities"`
		} `json:"Results"`
	}
	if err := json.Unmarshal([]byte(text), &doc); err != nil {
		return ImageScanRecord{}, err
	}
	var out ImageScanRecord
	var vulns []ImageVulnerability
	for _, r := range doc.Results {
		for _, v := range r.Vulnerabilities {
			sev := strings.ToUpper(strings.TrimSpace(v.Severity))
			switch sev {
			case "CRITICAL":
				out.Critical++
			case "HIGH":
				out.High++
			case "MEDIUM":
				out.Medium++
			case "LOW":
				out.Low++
			}
			vulns = append(vulns, ImageVulnerability{
				CVE:              v.VulnerabilityID,
				Package:          v.PkgName,
				InstalledVersion: v.InstalledVersion,
				FixedVersion:     v.FixedVersion,
				Severity:         sev,
				Title:            v.Title,
			})
		}
	}
	sevRank := map[string]int{"CRITICAL": 0, "HIGH": 1, "MEDIUM": 2, "LOW": 3}
	sort.Slice(vulns, func(i, j int) bool {
		ri, rj := sevRank[vulns[i].Severity], sevRank[vulns[j].Severity]
		if ri != rj {
			return ri < rj
		}
		return vulns[i].CVE < vulns[j].CVE
	})
	if len(vulns) > 100 {
		vulns = vulns[:100]
	}
	out.Vulnerabilities = vulns
	return out, nil
}

// checkImageScanWarnings returns non-blocking Plan warnings when any workload
// object references an image with known Critical vulnerabilities.
func (s *Service) checkImageScanWarnings(ctx context.Context, clusterID string, objects []map[string]any) []Finding {
	cfg := s.Store.imageScanSettings(ctx, clusterID)
	if !cfg.WarnOnCritical {
		return nil
	}
	var findings []Finding
	seen := map[string]bool{}
	for idx, obj := range objects {
		containers := anyList(dig(obj, "spec", "template", "spec", "containers"))
		if len(containers) == 0 {
			containers = anyList(dig(obj, "spec", "containers"))
		}
		for _, rawC := range containers {
			img := strings.TrimSpace(str(mapOf(rawC), "image"))
			if img == "" || seen[img] {
				continue
			}
			seen[img] = true
			rec, ok := s.Store.latestImageScan(ctx, clusterID, img)
			if !ok || rec.Status != "done" || rec.Critical == 0 {
				continue
			}
			var cves []string
			for _, v := range rec.Vulnerabilities {
				if v.Severity == "CRITICAL" && len(cves) < 5 {
					cves = append(cves, v.CVE)
				}
			}
			findings = append(findings, Finding{
				Index:     idx,
				Kind:      str(obj, "kind"),
				Namespace: str(obj, "metadata", "namespace"),
				Name:      str(obj, "metadata", "name"),
				Code:      "WARN_IMAGE_CRITICAL",
				Zh:        fmt.Sprintf("镜像 %s 存在 %d 个严重漏洞（%s），建议升级镜像后再部署（仅警告，不阻止部署）。", img, rec.Critical, strings.Join(cves, ", ")),
				En:        fmt.Sprintf("Image %s has %d critical vulnerabilities (%s); consider upgrading (warning only).", img, rec.Critical, strings.Join(cves, ", ")),
			})
		}
	}
	return findings
}
