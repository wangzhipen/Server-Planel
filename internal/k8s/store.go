package k8s

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

var ErrNotFound = errors.New("kubernetes cluster not found")

// Cluster is a registered cluster. The panel keeps only how to reach it and
// the server-panel token (encrypted, in its own column); everything else is
// read from the cluster.
type Cluster struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Mode "agent": reached through the Agent on HostID (the API server is
	// local to that node). Mode "direct": the panel connects to Server, or
	// through the Agent on RelayHostID when only that host can reach it.
	Mode        string    `json:"mode"`
	HostID      string    `json:"hostId,omitempty"`
	RelayHostID string    `json:"relayHostId,omitempty"`
	Server      string    `json:"server"`
	CA          string    `json:"ca"`
	Version     string    `json:"version,omitempty"`
	Platform    string    `json:"platform,omitempty"`
	Status      string    `json:"status"`
	Message     string    `json:"message,omitempty"`
	CheckedAt   time.Time `json:"checkedAt,omitempty"`
	CreatedBy   string    `json:"createdBy"`
	CreatedAt   time.Time `json:"createdAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
	// Credential lifetimes (see credentials.go); zero when unknown or, for
	// the token, when it does not expire.
	CAExpires            time.Time `json:"caExpires,omitempty"`
	ServerCertExpires    time.Time `json:"serverCertExpires,omitempty"`
	TokenExpires         time.Time `json:"tokenExpires,omitempty"`
	TokenIssued          time.Time `json:"tokenIssued,omitempty"`
	TokenSecret          string    `json:"tokenSecret,omitempty"` // after a renewal
	CredentialsCheckedAt time.Time `json:"credentialsCheckedAt,omitempty"`
	// High availability (ha.go): servers on embedded etcd behind VIP; the
	// panel reaches the cluster through the Agent of HostID or, while it is
	// away, of the next of ServerHosts.
	HA          bool     `json:"ha,omitempty"`
	VIP         string   `json:"vip,omitempty"`
	ServerHosts []string `json:"serverHosts,omitempty"`
}

// Status values.
const (
	StatusOnline  = "online"
	StatusOffline = "offline"
	StatusFailed  = "error"
)

var schema = []string{
	`CREATE TABLE IF NOT EXISTS k8s_clusters (id TEXT PRIMARY KEY, data TEXT NOT NULL, secret TEXT NOT NULL, created_at TEXT NOT NULL)`,
}

// EnsureSchema creates the module's tables once at startup.
func EnsureSchema(ctx context.Context, db *sql.DB) error {
	if db == nil {
		return ErrUnavailable
	}
	for _, statement := range schema {
		if _, err := db.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	return nil
}

// Store keeps registered clusters.
type Store struct{ DB *sql.DB }

func (s Store) List(ctx context.Context) ([]Cluster, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT data FROM k8s_clusters ORDER BY created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Cluster{}
	for rows.Next() {
		var data string
		if err := rows.Scan(&data); err != nil {
			return nil, err
		}
		var cluster Cluster
		if json.Unmarshal([]byte(data), &cluster) == nil {
			out = append(out, cluster)
		}
	}
	return out, rows.Err()
}

func (s Store) Get(ctx context.Context, id string) (Cluster, string, error) {
	var data, secret string
	err := s.DB.QueryRowContext(ctx, `SELECT data, secret FROM k8s_clusters WHERE id=?`, id).Scan(&data, &secret)
	if errors.Is(err, sql.ErrNoRows) {
		return Cluster{}, "", ErrNotFound
	}
	if err != nil {
		return Cluster{}, "", err
	}
	var cluster Cluster
	if err := json.Unmarshal([]byte(data), &cluster); err != nil {
		return Cluster{}, "", err
	}
	return cluster, secret, nil
}

// Save inserts or replaces a cluster. An empty secret keeps the stored one.
func (s Store) Save(ctx context.Context, cluster Cluster, secret string) error {
	data, err := json.Marshal(cluster)
	if err != nil {
		return err
	}
	if secret == "" {
		result, err := s.DB.ExecContext(ctx, `UPDATE k8s_clusters SET data=? WHERE id=?`, string(data), cluster.ID)
		if err != nil {
			return err
		}
		if count, _ := result.RowsAffected(); count == 0 {
			return ErrNotFound
		}
		return nil
	}
	_, err = s.DB.ExecContext(ctx, `INSERT INTO k8s_clusters (id,data,secret,created_at) VALUES (?,?,?,?) ON CONFLICT (id) DO UPDATE SET data=excluded.data, secret=excluded.secret`,
		cluster.ID, string(data), secret, cluster.CreatedAt.UTC().Format(time.RFC3339Nano))
	return err
}

func (s Store) Delete(ctx context.Context, id string) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM k8s_clusters WHERE id=?`, id)
	return err
}

// notFound reads as its own message but still matches ErrNotFound (a 404),
// whose text is about clusters and would mislead for a chart or a backup.
type notFound string

func (e notFound) Error() string        { return string(e) }
func (e notFound) Is(target error) bool { return target == ErrNotFound }

func notFoundf(format string, args ...any) error { return notFound(fmt.Sprintf(format, args...)) }
