package k8s

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/url"
	"sort"
	"time"

	"github.com/google/uuid"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// Hourly exports (log-audit design LA8): every panel-managed namespace's
// objects, as a namespace backup keeps them, are exported each hour,
// encrypted with the panel key and kept in the panel database: every one
// from the last day and the first of each day for a week. An export turns
// into a recovery point when someone wants it back. Volume data is not
// part of it.

// Export is one kept export of a namespace (the objects are read on
// demand).
type Export struct {
	ID        string    `json:"id"`
	ClusterID string    `json:"clusterId"`
	Namespace string    `json:"namespace"`
	At        time.Time `json:"at"`
	Objects   int       `json:"objects"`
	Size      int64     `json:"size"`
	Hash      string    `json:"-"`
}

const (
	ExportEvery    = time.Hour
	exportKeepDay  = 24 * time.Hour
	exportKeepWeek = 7 * 24 * time.Hour
	exportMaxBytes = 16 << 20
)

// Export errors.
var (
	ErrExportsOff     = errors.New("hourly exports are off for this cluster")
	ErrExportNotFound = errors.New("export not found")
)

func init() {
	schema = append(schema,
		`CREATE TABLE IF NOT EXISTS k8s_exports (id TEXT PRIMARY KEY, cluster_id TEXT NOT NULL, namespace TEXT NOT NULL, at TEXT NOT NULL, objects INTEGER NOT NULL DEFAULT 0, size BIGINT NOT NULL DEFAULT 0, hash TEXT NOT NULL DEFAULT '', payload TEXT NOT NULL)`,
		`CREATE INDEX IF NOT EXISTS k8s_exports_ns ON k8s_exports (cluster_id, namespace, at)`,
		`CREATE TABLE IF NOT EXISTS k8s_export_config (cluster_id TEXT PRIMARY KEY, disabled INTEGER NOT NULL DEFAULT 0)`)
}

const exportTime = "2006-01-02T15:04:05.000000000Z"

// ExportsEnabled reports whether a cluster's hourly exports are on (the
// default).
func (s *Service) ExportsEnabled(ctx context.Context, clusterID string) bool {
	if s.Store.DB == nil {
		return false
	}
	var disabled int
	err := s.Store.DB.QueryRowContext(ctx, `SELECT disabled FROM k8s_export_config WHERE cluster_id = ?`, clusterID).Scan(&disabled)
	return err != nil || disabled == 0
}

// SetExports turns a cluster's hourly exports on or off (admin).
func (s *Service) SetExports(ctx context.Context, user hosts.User, clusterID string, enabled bool) error {
	cluster, err := s.Cluster(ctx, user, clusterID)
	if err != nil {
		return err
	}
	if user.Role != "admin" {
		return ErrDenied
	}
	disabled := 1
	if enabled {
		disabled = 0
	}
	if _, err := s.Store.DB.ExecContext(ctx, `INSERT INTO k8s_export_config (cluster_id, disabled) VALUES (?, ?) ON CONFLICT (cluster_id) DO UPDATE SET disabled = excluded.disabled`, cluster.ID, disabled); err != nil {
		return err
	}
	state := "off"
	if enabled {
		state = "on"
	}
	s.audit(ctx, user, "k8s.exports", cluster, "success", "hourly namespace exports "+state)
	return nil
}

// Exports lists a cluster's kept exports, newest first (one namespace's
// when namespace is set).
func (s *Service) Exports(ctx context.Context, user hosts.User, clusterID, namespace string) ([]Export, error) {
	cluster, err := s.Cluster(ctx, user, clusterID)
	if err != nil {
		return nil, err
	}
	if user.Role == RoleMember {
		return nil, ErrDenied
	}
	return s.listExports(ctx, cluster.ID, namespace)
}

func (s *Service) listExports(ctx context.Context, clusterID, namespace string) ([]Export, error) {
	query, args := `SELECT id, cluster_id, namespace, at, objects, size, hash FROM k8s_exports WHERE cluster_id = ?`, []any{clusterID}
	if namespace != "" {
		query += ` AND namespace = ?`
		args = append(args, namespace)
	}
	rows, err := s.Store.DB.QueryContext(ctx, query+` ORDER BY at DESC LIMIT 1000`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Export{}
	for rows.Next() {
		var item Export
		var at string
		if err := rows.Scan(&item.ID, &item.ClusterID, &item.Namespace, &at, &item.Objects, &item.Size, &item.Hash); err != nil {
			return nil, err
		}
		item.At, _ = time.Parse(exportTime, at)
		out = append(out, item)
	}
	return out, rows.Err()
}

// ExportObjects returns one export and its objects.
func (s *Service) ExportObjects(ctx context.Context, user hosts.User, id string) (Export, []map[string]any, error) {
	var item Export
	var at, payload string
	err := s.Store.DB.QueryRowContext(ctx, `SELECT id, cluster_id, namespace, at, objects, size, payload FROM k8s_exports WHERE id = ?`, id).Scan(&item.ID, &item.ClusterID, &item.Namespace, &at, &item.Objects, &item.Size, &payload)
	if errors.Is(err, sql.ErrNoRows) {
		return Export{}, nil, ErrExportNotFound
	}
	if err != nil {
		return Export{}, nil, err
	}
	if _, err := s.Cluster(ctx, user, item.ClusterID); err != nil {
		return Export{}, nil, err
	}
	if user.Role == RoleMember {
		return Export{}, nil, ErrDenied
	}
	item.At, _ = time.Parse(exportTime, at)
	if s.Open == nil {
		return Export{}, nil, errors.New("the panel key is unavailable")
	}
	plain, err := s.Open(payload)
	if err != nil {
		return Export{}, nil, errors.New("the export could not be decrypted")
	}
	var objects []map[string]any
	if err := json.Unmarshal([]byte(plain), &objects); err != nil || len(objects) == 0 {
		return Export{}, nil, errors.New("the export is unreadable")
	}
	return item, objects, nil
}

// RunExports exports every hour until ctx ends.
func (s *Service) RunExports(ctx context.Context) {
	if s == nil || s.Store.DB == nil || s.Seal == nil {
		return
	}
	timer := time.NewTimer(3 * time.Minute)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		s.ExportAll(ctx)
		timer.Reset(ExportEvery)
	}
}

// ExportAll exports each cluster's panel-managed namespaces once.
func (s *Service) ExportAll(ctx context.Context) {
	clusters, err := s.Store.List(ctx)
	if err != nil {
		return
	}
	for _, cluster := range clusters {
		if !s.ExportsEnabled(ctx, cluster.ID) {
			continue
		}
		runCtx, cancel := context.WithTimeout(ctx, 10*time.Minute)
		if err := s.exportCluster(runCtx, cluster); err != nil && ctx.Err() == nil {
			log.Printf("k8s hourly export of %s: %v", cluster.Name, err)
		}
		cancel()
	}
}

// managedNamespaces lists a cluster's namespaces the panel made.
func managedNamespaces(ctx context.Context, client *Client) ([]string, error) {
	var namespaces list
	if err := client.Do(ctx, Request{Path: "/api/v1/namespaces", Query: url.Values{"labelSelector": {"app.kubernetes.io/managed-by=server-panel"}}}, &namespaces); err != nil {
		return nil, translate(err)
	}
	out := []string{}
	for _, item := range namespaces.Items {
		name := str(item, "metadata", "name")
		if name != "" && !SystemNamespaces[name] && name != BuildNamespace {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out, nil
}

func (s *Service) exportCluster(ctx context.Context, cluster Cluster) error {
	client, err := s.client(ctx, cluster)
	if err != nil {
		return err
	}
	namespaces, err := managedNamespaces(ctx, client)
	if err != nil {
		return err
	}
	namespaceResource, _ := LookupResource("namespaces")
	now := s.now()
	for _, namespace := range namespaces {
		objects, err := s.exportForRecovery(ctx, client, nil, namespaceResource, "", namespace)
		if err != nil {
			log.Printf("k8s hourly export of %s/%s: %v", cluster.Name, namespace, err)
			continue
		}
		if err := s.keepExport(ctx, cluster.ID, namespace, objects, now); err != nil {
			return err
		}
	}
	return s.pruneExports(ctx, cluster.ID, now)
}

func (s *Service) keepExport(ctx context.Context, clusterID, namespace string, objects []map[string]any, at time.Time) error {
	data, err := json.Marshal(objects)
	if err != nil {
		return err
	}
	if len(data) > exportMaxBytes {
		return fmt.Errorf("%s: the export is larger than %d MB", namespace, exportMaxBytes>>20)
	}
	sum := sha256.Sum256(data)
	hash := hex.EncodeToString(sum[:])
	sealed, err := s.Seal(string(data))
	if err != nil {
		return err
	}
	_, err = s.Store.DB.ExecContext(ctx, `INSERT INTO k8s_exports (id, cluster_id, namespace, at, objects, size, hash, payload) VALUES (?,?,?,?,?,?,?,?)`,
		uuid.NewString(), clusterID, namespace, at.UTC().Format(exportTime), len(objects), len(data), hash, sealed)
	return err
}

// pruneExports keeps every export of the last day and the first of each
// day for a week, per namespace; the newest always stays.
func (s *Service) pruneExports(ctx context.Context, clusterID string, now time.Time) error {
	items, err := s.listExports(ctx, clusterID, "")
	if err != nil {
		return err
	}
	for _, id := range exportsToDrop(items, now) {
		if _, err := s.Store.DB.ExecContext(ctx, `DELETE FROM k8s_exports WHERE id = ?`, id); err != nil {
			return err
		}
	}
	return nil
}

func exportsToDrop(items []Export, now time.Time) []string {
	byNamespace := map[string][]Export{}
	for _, item := range items {
		byNamespace[item.Namespace] = append(byNamespace[item.Namespace], item)
	}
	drop := []string{}
	for _, list := range byNamespace {
		sort.Slice(list, func(i, j int) bool { return list[i].At.Before(list[j].At) })
		days := map[string]bool{}
		for i, item := range list {
			age := now.Sub(item.At)
			keep := i == len(list)-1 || age <= exportKeepDay
			if !keep && age <= exportKeepWeek {
				day := item.At.Format(time.DateOnly)
				if !days[day] {
					days[day], keep = true, true
				}
			}
			if !keep {
				drop = append(drop, item.ID)
			}
		}
	}
	return drop
}

// ExportBefore returns the newest export of a namespace taken before at.
func (s *Service) ExportBefore(ctx context.Context, clusterID, namespace string, at time.Time) (Export, bool) {
	items, err := s.listExports(ctx, clusterID, namespace)
	if err != nil {
		return Export{}, false
	}
	for _, item := range items {
		if item.At.Before(at) {
			return item, true
		}
	}
	return Export{}, false
}

// ClusterOnHost returns the cluster whose server runs on a host (the host
// a K8s audit event came from).
func (s *Service) ClusterOnHost(ctx context.Context, hostID string) (Cluster, bool) {
	clusters, err := s.Store.List(ctx)
	if err != nil {
		return Cluster{}, false
	}
	for _, cluster := range clusters {
		for _, id := range append(serverHosts(cluster), cluster.HostID) {
			if id != "" && id == hostID {
				return cluster, true
			}
		}
	}
	return Cluster{}, false
}
