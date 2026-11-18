package k8s

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// Change records who changed an object through the panel and what changed
// (the redacted diff the plan showed), so an object's history names the
// operator next to the cluster's own revisions.
type Change struct {
	ID        string    `json:"id"`
	ClusterID string    `json:"clusterId"`
	Kind      string    `json:"kind"`
	Namespace string    `json:"namespace,omitempty"`
	Name      string    `json:"name"`
	User      string    `json:"user"`
	Action    string    `json:"action"` // the panel action, such as k8s.apply or k8s.rollback
	Verb      string    `json:"verb"`   // create | update
	Summary   string    `json:"summary"`
	Diff      string    `json:"diff,omitempty"`
	At        time.Time `json:"at"`
}

const (
	changeKeep    = 90 * 24 * time.Hour
	changeDiffMax = 16 << 10
	changeListMax = 50
)

func init() {
	schema = append(schema,
		`CREATE TABLE IF NOT EXISTS k8s_changes (id TEXT PRIMARY KEY, cluster_id TEXT NOT NULL, object_key TEXT NOT NULL, data TEXT NOT NULL, created_at TEXT NOT NULL)`,
		`CREATE INDEX IF NOT EXISTS k8s_changes_object ON k8s_changes (cluster_id, object_key, created_at)`)
}

func changeKey(kind, namespace, name string) string {
	return kind + "/" + namespace + "/" + name
}

// changeSummary counts the diff's changed lines and names image changes.
func changeSummary(diff string, secretKeys []string) string {
	added, removed := 0, 0
	var images []string
	for _, line := range strings.Split(diff, "\n") {
		switch {
		case strings.HasPrefix(line, "+++") || strings.HasPrefix(line, "---"):
		case strings.HasPrefix(line, "+"):
			added++
			if value, ok := strings.CutPrefix(strings.TrimLeft(strings.TrimPrefix(line, "+"), " -"), "image:"); ok {
				images = append(images, strings.Trim(strings.TrimSpace(value), `"'`))
			}
		case strings.HasPrefix(line, "-"):
			removed++
		}
	}
	parts := []string{}
	if added > 0 || removed > 0 {
		parts = append(parts, fmt.Sprintf("+%d -%d", added, removed))
	}
	if len(images) > 0 {
		parts = append(parts, "image "+strings.Join(images, ", "))
	}
	if len(secretKeys) > 0 {
		parts = append(parts, "secret keys "+strings.Join(secretKeys, ", "))
	}
	return strings.Join(parts, "; ")
}

func (s Store) saveChange(ctx context.Context, change Change) error {
	if len(change.Diff) > changeDiffMax {
		change.Diff = change.Diff[:changeDiffMax] + "\n…"
	}
	data, _ := json.Marshal(change)
	_, err := s.DB.ExecContext(ctx, `INSERT INTO k8s_changes (id,cluster_id,object_key,data,created_at) VALUES (?,?,?,?,?)`,
		change.ID, change.ClusterID, changeKey(change.Kind, change.Namespace, change.Name), string(data), change.At.UTC().Format(time.RFC3339Nano))
	return err
}

func (s Store) changes(ctx context.Context, clusterID, kind, namespace, name string) ([]Change, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT data FROM k8s_changes WHERE cluster_id=? AND object_key=? ORDER BY created_at DESC LIMIT ?`,
		clusterID, changeKey(kind, namespace, name), changeListMax)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Change{}
	for rows.Next() {
		var data string
		if rows.Scan(&data) != nil {
			continue
		}
		var change Change
		if json.Unmarshal([]byte(data), &change) == nil {
			out = append(out, change)
		}
	}
	return out, rows.Err()
}

func (s Store) pruneChanges(ctx context.Context) {
	_, _ = s.DB.ExecContext(ctx, `DELETE FROM k8s_changes WHERE created_at<?`, time.Now().UTC().Add(-changeKeep).Format(time.RFC3339Nano))
}

// recordChange keeps one applied object's change (best effort: the change
// is already in the cluster and audited).
func (s *Service) recordChange(ctx context.Context, username string, cluster Cluster, action string, item ObjectPlan) {
	if item.Action == "unchanged" || s.Store.DB == nil {
		return
	}
	id := make([]byte, 12)
	_, _ = rand.Read(id)
	_ = s.Store.saveChange(ctx, Change{ID: hex.EncodeToString(id), ClusterID: cluster.ID, Kind: item.Kind, Namespace: item.Namespace, Name: item.Name,
		User: username, Action: action, Verb: item.Action, Summary: changeSummary(item.Diff, item.ChangedSecretKeys), Diff: item.Diff, At: s.now()})
}

// Changes lists the panel's records of one object, newest first, to users
// who may read the object.
func (s *Service) Changes(ctx context.Context, user hosts.User, clusterID string, target Target) ([]Change, error) {
	cluster, resource, client, err := s.resolve(ctx, user, clusterID, target.Resource)
	if err != nil {
		return nil, err
	}
	if !segment.MatchString(target.Name) || (resource.Namespaced && !segment.MatchString(target.Namespace)) {
		return nil, ErrInvalid
	}
	namespace := target.Namespace
	if !resource.Namespaced {
		namespace = ""
	}
	// Reading the object as the user proves they may see it.
	if err := client.Do(ctx, Request{Path: resource.Path(namespace, target.Name), As: s.Identity(ctx, user)}, nil); err != nil {
		return nil, translate(err)
	}
	list, err := s.Store.changes(ctx, cluster.ID, resource.Kind, namespace, target.Name)
	if err != nil || s.OutsideChanges == nil || cluster.Mode != "agent" || cluster.HostID == "" {
		return list, err
	}
	// Changes made with kubectl or another tool, from the servers' API
	// audit log (KC3 with LA6).
	path := resource.Name + "/" + target.Name
	if namespace != "" {
		path = namespace + "/" + path
	}
	for _, change := range s.OutsideChanges(ctx, serverHosts(cluster), path, time.Now().Add(-changeKeep)) {
		change.ClusterID, change.Kind, change.Namespace, change.Name, change.Action = cluster.ID, resource.Kind, namespace, target.Name, "outside"
		list = append(list, change)
	}
	sort.SliceStable(list, func(i, j int) bool { return list[i].At.After(list[j].At) })
	if len(list) > changeListMax {
		list = list[:changeListMax]
	}
	return list, nil
}
