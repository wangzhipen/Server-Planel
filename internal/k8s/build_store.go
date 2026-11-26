package k8s

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Code to image (design KA2): the stored side. A build source is a repository
// the panel builds (with its webhook secret, sealed); a build is one run of
// it. Times are fixed-width UTC text so the same statements work on SQLite
// (tests) and PostgreSQL (production); see postgres_schema.sql.

func init() {
	schema = append(schema,
		`CREATE TABLE IF NOT EXISTS k8s_builds (id TEXT PRIMARY KEY, cluster_id TEXT NOT NULL, repo TEXT NOT NULL, ref TEXT NOT NULL, commit_sha TEXT NOT NULL DEFAULT '', image TEXT NOT NULL DEFAULT '', state TEXT NOT NULL, started_at TEXT NOT NULL, finished_at TEXT NOT NULL DEFAULT '', log_key TEXT NOT NULL DEFAULT '', source_id TEXT NOT NULL DEFAULT '', data TEXT NOT NULL DEFAULT '{}')`,
		`CREATE INDEX IF NOT EXISTS k8s_builds_cluster ON k8s_builds(cluster_id, started_at)`,
		`CREATE TABLE IF NOT EXISTS k8s_build_logs (log_key TEXT PRIMARY KEY, log TEXT NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS k8s_build_sources (id TEXT PRIMARY KEY, cluster_id TEXT NOT NULL, data TEXT NOT NULL, created_at TEXT NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS k8s_build_config (cluster_id TEXT PRIMARY KEY, data TEXT NOT NULL)`,
	)
}

// Build states.
const (
	BuildQueued      = "queued"
	BuildRunning     = "running"
	BuildSucceeded   = "succeeded"
	BuildFailed      = "failed"
	BuildCancelled   = "cancelled"
	BuildUnsupported = "unsupported" // the nodes' kernel refuses rootless BuildKit
)

// Build is one run of a build source.
type Build struct {
	ID        string `json:"id"`
	ClusterID string `json:"clusterId"`
	SourceID  string `json:"sourceId,omitempty"`
	Repo      string `json:"repo"`
	Ref       string `json:"ref"`
	Commit    string `json:"commit,omitempty"`
	Image     string `json:"image,omitempty"`
	State     string `json:"state"`
	// Trigger: manual | webhook.
	Trigger  string `json:"trigger"`
	UserID   string `json:"userId,omitempty"`
	TaskID   string `json:"taskId,omitempty"`
	Template string `json:"template,omitempty"` // dockerfile | node | python | go | java | static
	Digest   string `json:"digest,omitempty"`
	// Deployed names the workload whose image was updated.
	Deployed   string    `json:"deployed,omitempty"`
	Error      string    `json:"error,omitempty"`
	LogKey     string    `json:"logKey,omitempty"`
	StartedAt  time.Time `json:"startedAt"`
	FinishedAt time.Time `json:"finishedAt,omitempty"`
}

// Finished: the build will not change any more.
func (b Build) Finished() bool {
	return b.State != BuildQueued && b.State != BuildRunning
}

// BuildTarget is the workload whose image a successful build updates.
type BuildTarget struct {
	Namespace string `json:"namespace"`
	Kind      string `json:"kind"` // deployments | statefulsets | daemonsets | cronjobs
	Name      string `json:"name"`
	Container string `json:"container"`
}

// BuildSource is a repository the panel builds.
type BuildSource struct {
	ID        string `json:"id"`
	ClusterID string `json:"clusterId"`
	Name      string `json:"name"`
	Repo      string `json:"repo"`
	Ref       string `json:"ref"`
	// Context is the folder inside the repository to build ("" = root);
	// Dockerfile its Dockerfile name ("" = Dockerfile).
	Context    string `json:"context,omitempty"`
	Dockerfile string `json:"dockerfile,omitempty"`
	// Template is used when the repository has no Dockerfile: auto (by the
	// files found) or node | python | go | java | static.
	Template string `json:"template"`
	// Image is the repository pushed to, without a tag. Push is where:
	// "incluster" (the optional registry) or "secret:<namespace>/<name>"
	// (registry credentials the panel or another tool saved).
	Image  string       `json:"image"`
	Push   string       `json:"push"`
	Target *BuildTarget `json:"target,omitempty"`
	// Sealed values never leave the panel.
	SealedToken  string    `json:"sealedToken,omitempty"`
	SealedSecret string    `json:"sealedSecret,omitempty"`
	HasToken     bool      `json:"hasToken"`
	CreatedBy    string    `json:"createdBy"`
	CreatedAt    time.Time `json:"createdAt"`
	UpdatedAt    time.Time `json:"updatedAt"`
}

// view hides the sealed values.
func (b BuildSource) view() BuildSource {
	b.HasToken = b.SealedToken != ""
	b.SealedToken, b.SealedSecret = "", ""
	return b
}

// BuildSettings are a cluster's build limits.
type BuildSettings struct {
	Concurrency    int    `json:"concurrency"`
	CPU            string `json:"cpu"`
	Memory         string `json:"memory"`
	TimeoutMinutes int    `json:"timeoutMinutes"`
	// Direct pulls the builder and base images from their own registries
	// instead of the mirrors.
	Direct bool `json:"direct,omitempty"`
	// Unsupported is set when a build found that the nodes cannot run
	// rootless BuildKit (no user namespaces); Reason says what was seen.
	Unsupported bool   `json:"unsupported,omitempty"`
	Reason      string `json:"reason,omitempty"`
}

func (b BuildSettings) normalized() BuildSettings {
	if b.Concurrency < 1 {
		b.Concurrency = 1
	}
	if b.Concurrency > 4 {
		b.Concurrency = 4
	}
	if b.CPU == "" {
		b.CPU = "2"
	}
	if b.Memory == "" {
		b.Memory = "2Gi"
	}
	if b.TimeoutMinutes <= 0 {
		b.TimeoutMinutes = 30
	}
	if b.TimeoutMinutes > 180 {
		b.TimeoutMinutes = 180
	}
	return b
}

func stampText(at time.Time) string {
	if at.IsZero() {
		return ""
	}
	return at.UTC().Format("2006-01-02T15:04:05.000000000Z")
}

func (s Store) saveBuild(ctx context.Context, build Build) error {
	data, _ := json.Marshal(build)
	_, err := s.DB.ExecContext(ctx, `INSERT INTO k8s_builds (id,cluster_id,repo,ref,commit_sha,image,state,started_at,finished_at,log_key,source_id,data) VALUES (?,?,?,?,?,?,?,?,?,?,?,?)
ON CONFLICT (id) DO UPDATE SET commit_sha=excluded.commit_sha, image=excluded.image, state=excluded.state, finished_at=excluded.finished_at, log_key=excluded.log_key, data=excluded.data`,
		build.ID, build.ClusterID, build.Repo, build.Ref, build.Commit, build.Image, build.State, stampText(build.StartedAt), stampText(build.FinishedAt), build.LogKey, build.SourceID, string(data))
	return err
}

// setBuildTaskID records a build's task without touching anything else: the
// task may already be saving the build (its image, commit, state), and a plain
// read-then-save here could write an older copy over those fields.
func (s Store) setBuildTaskID(ctx context.Context, id, taskID string) error {
	for range 20 {
		var data string
		if err := s.DB.QueryRowContext(ctx, `SELECT data FROM k8s_builds WHERE id=?`, id).Scan(&data); err != nil {
			return err
		}
		var build Build
		if err := json.Unmarshal([]byte(data), &build); err != nil {
			return err
		}
		if build.TaskID == taskID {
			return nil
		}
		build.TaskID = taskID
		next, _ := json.Marshal(build)
		result, err := s.DB.ExecContext(ctx, `UPDATE k8s_builds SET data=? WHERE id=? AND data=?`, string(next), id, data)
		if err != nil {
			return err
		}
		if n, err := result.RowsAffected(); err == nil && n == 1 {
			return nil
		}
	}
	return fmt.Errorf("build %s kept changing while recording its task", id)
}

func (s Store) build(ctx context.Context, id string) (Build, error) {
	var data string
	err := s.DB.QueryRowContext(ctx, `SELECT data FROM k8s_builds WHERE id=?`, id).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return Build{}, notFoundf("build not found")
	}
	if err != nil {
		return Build{}, err
	}
	var build Build
	return build, json.Unmarshal([]byte(data), &build)
}

// builds lists a cluster's builds, newest first; states filters ("" = all).
func (s Store) builds(ctx context.Context, clusterID string, limit int, states ...string) ([]Build, error) {
	query, args := `SELECT data FROM k8s_builds WHERE cluster_id=?`, []any{clusterID}
	if len(states) > 0 {
		query += ` AND state IN (?` + strings.Repeat(",?", len(states)-1) + `)`
		for _, state := range states {
			args = append(args, state)
		}
	}
	query += ` ORDER BY started_at DESC`
	if limit > 0 {
		query += ` LIMIT ?`
		args = append(args, limit)
	}
	rows, err := s.DB.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Build{}
	for rows.Next() {
		var data string
		if rows.Scan(&data) != nil {
			continue
		}
		var build Build
		if json.Unmarshal([]byte(data), &build) == nil {
			out = append(out, build)
		}
	}
	return out, rows.Err()
}

// buildLogLimit keeps the end of a long log.
const buildLogLimit = 512 << 10

func (s Store) saveBuildLog(ctx context.Context, key, text string) error {
	if len(text) > buildLogLimit {
		text = "…\n" + text[len(text)-buildLogLimit:]
	}
	_, err := s.DB.ExecContext(ctx, `INSERT INTO k8s_build_logs (log_key,log) VALUES (?,?) ON CONFLICT (log_key) DO UPDATE SET log=excluded.log`, key, text)
	return err
}

func (s Store) buildLog(ctx context.Context, key string) string {
	var text string
	_ = s.DB.QueryRowContext(ctx, `SELECT log FROM k8s_build_logs WHERE log_key=?`, key).Scan(&text)
	return text
}

func (s Store) saveBuildSource(ctx context.Context, source BuildSource) error {
	data, _ := json.Marshal(source)
	_, err := s.DB.ExecContext(ctx, `INSERT INTO k8s_build_sources (id,cluster_id,data,created_at) VALUES (?,?,?,?) ON CONFLICT (id) DO UPDATE SET data=excluded.data`,
		source.ID, source.ClusterID, string(data), stampText(source.CreatedAt))
	return err
}

func (s Store) buildSource(ctx context.Context, id string) (BuildSource, error) {
	var data string
	err := s.DB.QueryRowContext(ctx, `SELECT data FROM k8s_build_sources WHERE id=?`, id).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return BuildSource{}, notFoundf("build source not found")
	}
	if err != nil {
		return BuildSource{}, err
	}
	var source BuildSource
	return source, json.Unmarshal([]byte(data), &source)
}

func (s Store) buildSources(ctx context.Context, clusterID string) ([]BuildSource, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT data FROM k8s_build_sources WHERE cluster_id=? ORDER BY created_at`, clusterID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []BuildSource{}
	for rows.Next() {
		var data string
		if rows.Scan(&data) != nil {
			continue
		}
		var source BuildSource
		if json.Unmarshal([]byte(data), &source) == nil {
			out = append(out, source)
		}
	}
	return out, rows.Err()
}

func (s Store) deleteBuildSource(ctx context.Context, id string) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM k8s_build_sources WHERE id=?`, id)
	return err
}

func (s Store) buildSettings(ctx context.Context, clusterID string) BuildSettings {
	var data string
	var settings BuildSettings
	if s.DB.QueryRowContext(ctx, `SELECT data FROM k8s_build_config WHERE cluster_id=?`, clusterID).Scan(&data) == nil {
		_ = json.Unmarshal([]byte(data), &settings)
	}
	return settings.normalized()
}

func (s Store) saveBuildSettings(ctx context.Context, clusterID string, settings BuildSettings) error {
	data, _ := json.Marshal(settings.normalized())
	_, err := s.DB.ExecContext(ctx, `INSERT INTO k8s_build_config (cluster_id,data) VALUES (?,?) ON CONFLICT (cluster_id) DO UPDATE SET data=excluded.data`, clusterID, string(data))
	return err
}
