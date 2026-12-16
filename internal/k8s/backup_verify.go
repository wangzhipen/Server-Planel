package k8s

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/google/uuid"
)

// Cluster backup restore verification (design KB7): verifies a cluster
// namespace backup/export by decoding every archived resource, validating
// structure & server-side dry-run compatibility in an isolated verification
// namespace, measuring duration, and recording the drill report.

func init() {
	schema = append(schema,
		`CREATE TABLE IF NOT EXISTS k8s_backup_verifications (
			id TEXT PRIMARY KEY,
			cluster_id TEXT NOT NULL,
			export_id TEXT NOT NULL DEFAULT '',
			namespace TEXT NOT NULL DEFAULT '',
			status TEXT NOT NULL,
			checked_objects INTEGER NOT NULL DEFAULT 0,
			failed_objects INTEGER NOT NULL DEFAULT 0,
			duration_ms INTEGER NOT NULL DEFAULT 0,
			summary TEXT NOT NULL DEFAULT '',
			data TEXT NOT NULL DEFAULT '',
			verified_at TEXT NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS k8s_backup_verifications_cluster ON k8s_backup_verifications (cluster_id, verified_at DESC)`,
	)
}

type BackupVerifyInput struct {
	ExportID  string `json:"exportId,omitempty"`
	Namespace string `json:"namespace,omitempty"`
}

type BackupVerifyIssue struct {
	Kind    string `json:"kind"`
	Name    string `json:"name"`
	Message string `json:"message"`
}

type BackupVerificationReport struct {
	ID             string              `json:"id"`
	ClusterID      string              `json:"clusterId"`
	ExportID       string              `json:"exportId,omitempty"`
	Namespace      string              `json:"namespace"`
	SandboxNS      string              `json:"sandboxNamespace"`
	Status         string              `json:"status"` // passed | failed
	CheckedObjects int                 `json:"checkedObjects"`
	FailedObjects  int                 `json:"failedObjects"`
	DurationMs     int64               `json:"durationMs"`
	CleanedUp      bool                `json:"cleanedUp"`
	SummaryZh      string              `json:"summaryZh"`
	SummaryEn      string              `json:"summaryEn"`
	Issues         []BackupVerifyIssue `json:"issues,omitempty"`
	VerifiedAt     time.Time           `json:"verifiedAt"`
}

// ListBackupVerifications lists recent cluster backup verification drill reports.
func (s *Service) ListBackupVerifications(ctx context.Context, user hosts.User, clusterID string) ([]BackupVerificationReport, error) {
	cluster, err := s.Cluster(ctx, user, clusterID)
	if err != nil {
		return nil, err
	}
	db := s.Store.DB
	if db == nil {
		return []BackupVerificationReport{}, nil
	}
	rows, err := db.QueryContext(ctx,
		`SELECT data FROM k8s_backup_verifications WHERE cluster_id = ? ORDER BY verified_at DESC LIMIT 30`,
		cluster.ID,
	)
	if err != nil {
		return []BackupVerificationReport{}, nil
	}
	defer rows.Close()
	out := []BackupVerificationReport{}
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			continue
		}
		var rep BackupVerificationReport
		if json.Unmarshal([]byte(raw), &rep) == nil {
			out = append(out, rep)
		}
	}
	return out, nil
}

// VerifyClusterBackup validates a stored export (or live namespace snapshot)
// via manifest integrity checks and server-side dry-run in an isolated
// verification namespace, then records the report.
func (s *Service) VerifyClusterBackup(ctx context.Context, user hosts.User, clusterID string, in BackupVerifyInput) (BackupVerificationReport, error) {
	if user.Role == "readonly" {
		return BackupVerificationReport{}, ErrDenied
	}
	cluster, err := s.Cluster(ctx, user, clusterID)
	if err != nil {
		return BackupVerificationReport{}, err
	}
	started := time.Now().UTC()
	shortID := uuid.NewString()[:8]
	sandboxNS := "sp-verify-" + shortID
	ns := strings.TrimSpace(in.Namespace)
	if ns != "" && !segment.MatchString(ns) {
		return BackupVerificationReport{}, ErrInvalid
	}

	var objects []map[string]any
	exportID := strings.TrimSpace(in.ExportID)
	if exportID != "" {
		exp, loaded, err := s.loadExportObjects(ctx, cluster.ID, exportID)
		if err != nil {
			return BackupVerificationReport{}, err
		}
		objects = loaded
		if ns == "" {
			ns = exp.Namespace
		}
	} else {
		if ns == "" {
			ns = "default"
		}
		// Snapshot current namespace workloads & services for dry-run restore verification.
		client, err := s.client(ctx, cluster)
		if err != nil {
			return BackupVerificationReport{}, err
		}
		as := s.Identity(ctx, user)
		for _, ep := range []struct{ api, res string }{
			{"/apis/apps/v1", "deployments"},
			{"/api/v1", "services"},
			{"/api/v1", "configmaps"},
		} {
			var list struct {
				Items []map[string]any `json:"items"`
			}
			if client.Do(ctx, Request{Path: ep.api + "/namespaces/" + ns + "/" + ep.res, As: as}, &list) == nil {
				objects = append(objects, list.Items...)
			}
		}
	}

	issues := verifyManifestObjects(objects, sandboxNS)
	client, err := s.client(ctx, cluster)
	if err != nil {
		return BackupVerificationReport{}, err
	}
	cleaned, dryRunIssues, err := s.dryRunInSandbox(ctx, client, s.Identity(ctx, user), sandboxNS, objects, issues)
	if err != nil {
		return BackupVerificationReport{}, err
	}
	issues = append(issues, dryRunIssues...)
	failed := len(issues)
	status := "passed"
	summaryZh := fmt.Sprintf("已在隔离演练命名空间 %s 完成 %d 个备份对象的完整性与还原预检，全部通过并已清理现场。", sandboxNS, len(objects))
	summaryEn := fmt.Sprintf("Verified %d backup objects in isolated namespace %s; all checks passed and cleaned up.", len(objects), sandboxNS)
	if failed > 0 {
		status = "failed"
		summaryZh = fmt.Sprintf("共检查 %d 个对象，发现 %d 项还原风险，已清理演练现场。", len(objects), failed)
		summaryEn = fmt.Sprintf("Checked %d objects and found %d restore issue(s); sandbox cleaned up.", len(objects), failed)
	}
	if !cleaned {
		summaryZh = strings.Replace(summaryZh, "已清理", "但演练命名空间 "+sandboxNS+" 没能删除，请手动删除；未清理", 1)
		summaryEn = strings.Replace(summaryEn, "cleaned up", "NOT cleaned up (delete namespace "+sandboxNS+" by hand)", 1)
	}

	report := BackupVerificationReport{
		ID:             uuid.NewString(),
		ClusterID:      cluster.ID,
		ExportID:       exportID,
		Namespace:      ns,
		SandboxNS:      sandboxNS,
		Status:         status,
		CheckedObjects: len(objects),
		FailedObjects:  failed,
		DurationMs:     time.Since(started).Milliseconds(),
		CleanedUp:      cleaned,
		SummaryZh:      summaryZh,
		SummaryEn:      summaryEn,
		Issues:         issues,
		VerifiedAt:     time.Now().UTC(),
	}
	s.saveBackupVerification(ctx, report)
	return report, nil
}

func verifyManifestObjects(objects []map[string]any, sandboxNS string) []BackupVerifyIssue {
	issues := []BackupVerifyIssue{}
	for _, obj := range objects {
		kind, _ := obj["kind"].(string)
		apiVersion, _ := obj["apiVersion"].(string)
		name := stringAt(obj, "metadata", "name")
		if strings.TrimSpace(kind) == "" || strings.TrimSpace(apiVersion) == "" {
			issues = append(issues, BackupVerifyIssue{Kind: kind, Name: name, Message: "missing apiVersion or kind"})
			continue
		}
		if strings.TrimSpace(name) == "" {
			issues = append(issues, BackupVerifyIssue{Kind: kind, Name: "(unnamed)", Message: "missing metadata.name"})
			continue
		}
		if kind == "PersistentVolumeClaim" {
			if sc := stringAt(obj, "spec", "storageClassName"); sc == "" {
				issues = append(issues, BackupVerifyIssue{Kind: kind, Name: name, Message: "PVC has no explicit storageClassName (depends on target default StorageClass in " + sandboxNS + ")"})
			}
		}
	}
	return issues
}

// dryRunInSandbox creates the verification namespace, asks the API server
// to apply every well-formed namespaced object there as a dry run (nothing
// is stored), and deletes the namespace again. It reports the objects the
// server refused and whether the namespace is gone.
func (s *Service) dryRunInSandbox(ctx context.Context, client *Client, as *Identity, sandboxNS string, objects []map[string]any, known []BackupVerifyIssue) (bool, []BackupVerifyIssue, error) {
	bad := map[string]bool{}
	for _, issue := range known {
		bad[issue.Kind+"/"+issue.Name] = true
	}
	namespace := map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": sandboxNS, "labels": panelLabels}}
	if _, err := applyObject(ctx, client, as, namespace, false, true); err != nil {
		return true, nil, fmt.Errorf("无法创建演练命名空间 %s：%w", sandboxNS, translate(err))
	}
	issues := []BackupVerifyIssue{}
	for _, object := range objects {
		kind, name := str(object, "kind"), str(object, "metadata", "name")
		if bad[kind+"/"+name] || name == "" || kind == "" || str(object, "apiVersion") == "" || kind == "Namespace" {
			continue
		}
		resource, ok := ResourceForKind(str(object, "apiVersion"), kind)
		if !ok {
			issues = append(issues, BackupVerifyIssue{Kind: kind, Name: name, Message: "the cluster does not know this kind (" + str(object, "apiVersion") + ")"})
			continue
		}
		if !resource.Namespaced {
			continue
		}
		trial := cleanForBackup(deepCopy(object).(map[string]any))
		trial["metadata"].(map[string]any)["namespace"] = sandboxNS
		// The original still holds its node ports.
		for _, entry := range anyList(dig(trial, "spec", "ports")) {
			if port, ok := entry.(map[string]any); ok {
				delete(port, "nodePort")
			}
		}
		if _, err := applyObject(ctx, client, as, trial, true, true); err != nil {
			issues = append(issues, BackupVerifyIssue{Kind: kind, Name: name, Message: translate(err).Error()})
		}
	}
	namespaces, _ := LookupResource("namespaces")
	err := client.Do(ctx, Request{Method: "DELETE", Path: namespaces.Path("", sandboxNS), As: as}, nil)
	return err == nil || IsStatus(err, 404), issues, nil
}

func (s *Service) loadExportObjects(ctx context.Context, clusterID, exportID string) (Export, []map[string]any, error) {
	db := s.Store.DB
	if db == nil {
		return Export{}, nil, ErrExportNotFound
	}
	var exp Export
	var atRaw, payload string
	err := db.QueryRowContext(ctx,
		`SELECT id, cluster_id, namespace, at, objects, size, payload FROM k8s_exports WHERE id = ? AND cluster_id = ?`,
		exportID, clusterID,
	).Scan(&exp.ID, &exp.ClusterID, &exp.Namespace, &atRaw, &exp.Objects, &exp.Size, &payload)
	if err != nil {
		return Export{}, nil, ErrExportNotFound
	}
	if s.Open != nil {
		if plain, decErr := s.Open(payload); decErr == nil {
			payload = plain
		}
	}
	var objects []map[string]any
	if err := json.Unmarshal([]byte(payload), &objects); err != nil {
		return exp, nil, fmt.Errorf("%w: corrupt export archive", ErrInvalid)
	}
	return exp, objects, nil
}

func (s *Service) saveBackupVerification(ctx context.Context, report BackupVerificationReport) {
	db := s.Store.DB
	if db == nil {
		return
	}
	raw, _ := json.Marshal(report)
	_, _ = db.ExecContext(ctx,
		`INSERT INTO k8s_backup_verifications (id, cluster_id, export_id, namespace, status, checked_objects, failed_objects, duration_ms, summary, data, verified_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		report.ID, report.ClusterID, report.ExportID, report.Namespace, report.Status,
		report.CheckedObjects, report.FailedObjects, report.DurationMs,
		report.SummaryEn, string(raw), report.VerifiedAt.Format(time.RFC3339),
	)
}
