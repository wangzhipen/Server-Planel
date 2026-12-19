package agent

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// NewPGXRepository runs hot Agent authentication, heartbeat, metric push, and
// 5-second liveness sweeps directly against pgxpool without going through the
// SQLite compatibility rewrite bridge.
func NewPGXRepository(pool *pgxpool.Pool, db *sql.DB) *Repository {
	repo := NewRepository(db)
	repo.pool = pool
	return repo
}

func (r *Repository) pgxAuthenticate(ctx context.Context, agentID, credential, hostID string) (Record, error) {
	record, err := r.pgxByAgent(ctx, agentID)
	if err != nil || record.HostID != hostID {
		return Record{}, ErrUnauthorized
	}
	var stored *string
	err = r.pool.QueryRow(ctx, `SELECT credential_hash FROM agents WHERE agent_id=$1`, agentID).Scan(&stored)
	if err != nil || stored == nil || *stored == "" || *stored != hash(credential) {
		return Record{}, ErrUnauthorized
	}
	return record, nil
}

func (r *Repository) pgxHeartbeat(ctx context.Context, request protocol.HeartbeatRequest) (Record, error) {
	if !validEnvelope(request.Envelope) {
		return Record{}, ErrUnauthorized
	}
	identity, _ := json.Marshal(request.Identity)
	now := r.now().UTC()
	if _, err := r.pool.Exec(ctx, `UPDATE agents SET version=$1,identity_json=$2,last_heartbeat_at=$3,status='online',updated_at=$4 WHERE agent_id=$5 AND host_id=$6`,
		request.AgentVersion, identity, now, now, request.AgentID, request.HostID); err != nil {
		return Record{}, err
	}
	if osName := strings.TrimSpace(request.Identity.OS); osName != "" {
		_, _ = r.pool.Exec(ctx, `UPDATE hosts SET os=$1,updated_at=$2 WHERE id=$3 AND (os IS NULL OR os='' OR os='unknown')`, osName, now, request.HostID)
	}
	return r.pgxByAgent(ctx, request.AgentID)
}

func (r *Repository) pgxSaveMetrics(ctx context.Context, request protocol.MetricsRequest) (Record, error) {
	if !validEnvelope(request.Envelope) {
		return Record{}, ErrUnauthorized
	}
	if len(request.Sample) == 0 || !json.Valid(request.Sample) {
		return Record{}, errors.New("agent metrics are invalid")
	}
	now := r.now().UTC()
	if _, err := r.pool.Exec(ctx, `UPDATE agents SET latest_sample_json=$1,last_heartbeat_at=$2,status='online',version=$3,updated_at=$4 WHERE agent_id=$5 AND host_id=$6`,
		[]byte(request.Sample), now, request.AgentVersion, now, request.AgentID, request.HostID); err != nil {
		return Record{}, err
	}
	return r.pgxByAgent(ctx, request.AgentID)
}

func (r *Repository) pgxByHost(ctx context.Context, hostID string) (Record, error) {
	var id string
	err := r.pool.QueryRow(ctx, `SELECT agent_id FROM agents WHERE host_id=$1`, hostID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Record{}, sql.ErrNoRows
	}
	if err != nil {
		return Record{}, err
	}
	return r.pgxByAgent(ctx, id)
}

func (r *Repository) pgxMarkOffline(ctx context.Context) ([]StatusTransition, error) {
	now := r.now().UTC()
	cutoff := now.Add(-OfflineAfter)
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	rows, err := tx.Query(ctx, `SELECT agent_id,host_id FROM agents WHERE status='online' AND last_heartbeat_at IS NOT NULL AND last_heartbeat_at < $1`, cutoff)
	if err != nil {
		return nil, err
	}
	type candidate struct{ agentID, hostID string }
	var candidates []candidate
	for rows.Next() {
		var item candidate
		if err = rows.Scan(&item.agentID, &item.hostID); err != nil {
			rows.Close()
			return nil, err
		}
		candidates = append(candidates, item)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()

	transitions := make([]StatusTransition, 0, len(candidates))
	for _, item := range candidates {
		tag, updateErr := tx.Exec(ctx, `UPDATE agents SET status='offline',updated_at=$1 WHERE agent_id=$2 AND status='online' AND last_heartbeat_at IS NOT NULL AND last_heartbeat_at < $3`,
			now, item.agentID, cutoff)
		if updateErr != nil {
			return nil, updateErr
		}
		if tag.RowsAffected() == 1 {
			transitions = append(transitions, StatusTransition{HostID: item.hostID, From: "online", To: "offline", At: now})
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	return transitions, nil
}

func (r *Repository) pgxByAgent(ctx context.Context, id string) (Record, error) {
	var record Record
	var heartbeat *time.Time
	var identity, raw []byte
	err := r.pool.QueryRow(ctx, `SELECT agent_id,host_id,version,status,last_heartbeat_at,identity_json,latest_sample_json FROM agents WHERE agent_id=$1`, id).
		Scan(&record.AgentID, &record.HostID, &record.Version, &record.Status, &heartbeat, &identity, &raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return Record{}, sql.ErrNoRows
	}
	if err != nil {
		return Record{}, err
	}
	if heartbeat != nil {
		record.LastHeartbeat = heartbeat.UTC()
		if r.now().Sub(record.LastHeartbeat) > OfflineAfter {
			record.Status = "offline"
		}
	}
	if len(identity) > 0 {
		_ = json.Unmarshal(identity, &record.Identity)
	}
	if len(raw) > 0 && json.Valid(raw) {
		record.LatestSample = json.RawMessage(append([]byte(nil), raw...))
	}
	return record, nil
}

func (r *Repository) pgxCredentialDigest(ctx context.Context, hostID string) ([]byte, error) {
	var stored *string
	err := r.pool.QueryRow(ctx, `SELECT credential_hash FROM agents WHERE host_id=$1`, hostID).Scan(&stored)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, sql.ErrNoRows
	}
	if err != nil {
		return nil, err
	}
	if stored == nil || *stored == "" {
		return nil, ErrUnauthorized
	}
	return base64.RawURLEncoding.DecodeString(*stored)
}
