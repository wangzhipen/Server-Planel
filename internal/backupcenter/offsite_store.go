package backupcenter

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"github.com/dapenginfo/server-panel-v4/internal/dbtime"
	"sort"
	"sync"
	"time"
)

// OffsiteStore keeps offsite targets and the copies made to them.
type OffsiteStore interface {
	ListTargets(ctx context.Context) ([]OffsiteTarget, error)
	GetTarget(ctx context.Context, id string) (OffsiteTarget, string, error) // target, sealed secret
	SaveTarget(ctx context.Context, target OffsiteTarget, sealedSecret string) error
	DeleteTarget(ctx context.Context, id string) error
	ListCopies(ctx context.Context, targetID string) ([]OffsiteCopy, error)
	SaveCopy(ctx context.Context, item OffsiteCopy) error
	EnsureCopy(ctx context.Context, item OffsiteCopy) (OffsiteCopy, error)
	SwapCopy(ctx context.Context, previous, next OffsiteCopy) (bool, error)
	DeleteCopy(ctx context.Context, id string) error
	DeleteCopyIf(ctx context.Context, item OffsiteCopy) (bool, error)
}

// ---- memory ----

type memoryOffsiteStore struct {
	mu      sync.Mutex
	targets map[string]OffsiteTarget
	secrets map[string]string
	copies  map[string]OffsiteCopy
}

func NewMemoryOffsiteStore() OffsiteStore {
	return &memoryOffsiteStore{targets: map[string]OffsiteTarget{}, secrets: map[string]string{}, copies: map[string]OffsiteCopy{}}
}

func (m *memoryOffsiteStore) ListTargets(context.Context) ([]OffsiteTarget, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	items := make([]OffsiteTarget, 0, len(m.targets))
	for _, item := range m.targets {
		items = append(items, item)
	}
	sort.Slice(items, func(i, j int) bool { return items[i].CreatedAt.Before(items[j].CreatedAt) })
	return items, nil
}

func (m *memoryOffsiteStore) GetTarget(_ context.Context, id string) (OffsiteTarget, string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	item, ok := m.targets[id]
	if !ok {
		return OffsiteTarget{}, "", ErrNotFound
	}
	return item, m.secrets[id], nil
}

func (m *memoryOffsiteStore) SaveTarget(_ context.Context, target OffsiteTarget, sealed string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.targets[target.ID], m.secrets[target.ID] = target, sealed
	return nil
}

func (m *memoryOffsiteStore) DeleteTarget(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.targets, id)
	delete(m.secrets, id)
	for key, item := range m.copies {
		if item.TargetID == id {
			delete(m.copies, key)
		}
	}
	return nil
}

func (m *memoryOffsiteStore) ListCopies(_ context.Context, targetID string) ([]OffsiteCopy, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	items := []OffsiteCopy{}
	for _, item := range m.copies {
		if targetID == "" || item.TargetID == targetID {
			items = append(items, item)
		}
	}
	sort.Slice(items, func(i, j int) bool { return items[i].CreatedAt.After(items[j].CreatedAt) })
	return items, nil
}

func (m *memoryOffsiteStore) SaveCopy(_ context.Context, item OffsiteCopy) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.copies[item.ID] = item
	return nil
}

func (m *memoryOffsiteStore) DeleteCopy(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.copies, id)
	return nil
}

// ---- PostgreSQL (tables in postgres_schema.sql) ----

type sqlOffsiteStore struct{ db *sql.DB }

func NewPostgresOffsiteStore(db *sql.DB) OffsiteStore { return &sqlOffsiteStore{db: db} }

// offsiteConfig is the non-secret part of a target, kept as JSON so new
// settings do not need schema changes.
type offsiteConfig struct {
	EncryptionKeyID string   `json:"encryptionKeyId,omitempty"`
	Endpoint        string   `json:"endpoint,omitempty"`
	Region          string   `json:"region,omitempty"`
	Bucket          string   `json:"bucket,omitempty"`
	Prefix          string   `json:"prefix,omitempty"`
	PathStyle       bool     `json:"pathStyle,omitempty"`
	AccessKey       string   `json:"accessKey,omitempty"`
	Host            string   `json:"host,omitempty"`
	Port            int      `json:"port,omitempty"`
	Username        string   `json:"username,omitempty"`
	Path            string   `json:"path,omitempty"`
	HostKey         string   `json:"hostKey,omitempty"`
	Cloud           string   `json:"cloud,omitempty"`
	Tenant          string   `json:"tenant,omitempty"`
	ClientID        string   `json:"clientId,omitempty"`
	Account         string   `json:"account,omitempty"`
	Encrypt         bool     `json:"encrypt"`
	Scope           string   `json:"scope,omitempty"`
	PolicyIDs       []string `json:"policyIds,omitempty"`
	PanelBackups    bool     `json:"panelBackups,omitempty"`
	KeepDays        int      `json:"keepDays,omitempty"`
	LockDays        int      `json:"lockDays,omitempty"`
	LockMode        string   `json:"lockMode,omitempty"`
	HasSecret       bool     `json:"hasSecret,omitempty"`
	HasPass         bool     `json:"hasPassphrase,omitempty"`
}

func configOf(t OffsiteTarget) offsiteConfig {
	return offsiteConfig{EncryptionKeyID: t.EncryptionKeyID, Endpoint: t.Endpoint, Region: t.Region, Bucket: t.Bucket, Prefix: t.Prefix, PathStyle: t.PathStyle, AccessKey: t.AccessKey, Host: t.Host, Port: t.Port, Username: t.Username, Path: t.Path, HostKey: t.HostKey, Cloud: t.Cloud, Tenant: t.Tenant, ClientID: t.ClientID, Account: t.Account, Encrypt: t.Encrypt, Scope: t.Scope, PolicyIDs: t.PolicyIDs, PanelBackups: t.PanelBackups, KeepDays: t.KeepDays, LockDays: t.LockDays, LockMode: t.LockMode, HasSecret: t.HasSecret, HasPass: t.HasPassphrase}
}

func (c offsiteConfig) apply(t *OffsiteTarget) {
	t.EncryptionKeyID = c.EncryptionKeyID
	t.Endpoint, t.Region, t.Bucket, t.Prefix, t.PathStyle, t.AccessKey = c.Endpoint, c.Region, c.Bucket, c.Prefix, c.PathStyle, c.AccessKey
	t.Host, t.Port, t.Username, t.Path, t.HostKey = c.Host, c.Port, c.Username, c.Path, c.HostKey
	t.Cloud, t.Tenant, t.ClientID, t.Account = c.Cloud, c.Tenant, c.ClientID, c.Account
	t.Encrypt, t.Scope, t.PolicyIDs, t.PanelBackups, t.KeepDays = c.Encrypt, c.Scope, c.PolicyIDs, c.PanelBackups, c.KeepDays
	t.LockDays, t.LockMode = c.LockDays, c.LockMode
	t.HasSecret, t.HasPassphrase = c.HasSecret, c.HasPass
}

const offsiteTargetColumns = `id,name,kind,config,secret,enabled,last_check_at,last_error,created_at,updated_at`

func scanTarget(row interface{ Scan(...any) error }) (OffsiteTarget, string, error) {
	var target OffsiteTarget
	var config, secret string
	var checked dbtime.Time
	if err := row.Scan(&target.ID, &target.Name, &target.Kind, &config, &secret, &target.Enabled, &checked, &target.LastError, dbtime.Into{Target: &target.CreatedAt}, dbtime.Into{Target: &target.UpdatedAt}); err != nil {
		return OffsiteTarget{}, "", err
	}
	var parsed offsiteConfig
	_ = json.Unmarshal([]byte(config), &parsed)
	parsed.apply(&target)
	target.LastCheckAt = checked.Ptr()
	return target, secret, nil
}

func (s *sqlOffsiteStore) ListTargets(ctx context.Context) ([]OffsiteTarget, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+offsiteTargetColumns+` FROM v88_backup_offsite_targets ORDER BY created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []OffsiteTarget{}
	for rows.Next() {
		item, _, err := scanTarget(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *sqlOffsiteStore) GetTarget(ctx context.Context, id string) (OffsiteTarget, string, error) {
	item, secret, err := scanTarget(s.db.QueryRowContext(ctx, `SELECT `+offsiteTargetColumns+` FROM v88_backup_offsite_targets WHERE id=$1`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return OffsiteTarget{}, "", ErrNotFound
	}
	return item, secret, err
}

func (s *sqlOffsiteStore) SaveTarget(ctx context.Context, t OffsiteTarget, sealed string) error {
	config, err := json.Marshal(configOf(t))
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO v88_backup_offsite_targets(`+offsiteTargetColumns+`) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)
ON CONFLICT(id) DO UPDATE SET name=EXCLUDED.name, kind=EXCLUDED.kind, config=EXCLUDED.config, secret=EXCLUDED.secret, enabled=EXCLUDED.enabled, last_check_at=EXCLUDED.last_check_at, last_error=EXCLUDED.last_error, updated_at=EXCLUDED.updated_at`,
		t.ID, t.Name, t.Kind, string(config), sealed, t.Enabled, nullTime(t.LastCheckAt), t.LastError, t.CreatedAt.UTC(), t.UpdatedAt.UTC())
	return err
}

func (s *sqlOffsiteStore) DeleteTarget(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM v88_backup_offsite_targets WHERE id=$1`, id)
	return err
}

const offsiteCopyColumns = `id,target_id,kind,ref,name,remote_key,size,encrypted,state,attempts,error,created_at,updated_at,uploaded_at,next_attempt_at`

func (s *sqlOffsiteStore) ListCopies(ctx context.Context, targetID string) ([]OffsiteCopy, error) {
	query, args := `SELECT `+offsiteCopyColumns+` FROM v88_backup_offsite_copies`, []any{}
	if targetID != "" {
		query, args = query+` WHERE target_id=$1`, append(args, targetID)
	}
	rows, err := s.db.QueryContext(ctx, query+` ORDER BY created_at DESC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []OffsiteCopy{}
	for rows.Next() {
		var item OffsiteCopy
		var uploaded, next dbtime.Time
		if err := rows.Scan(&item.ID, &item.TargetID, &item.Kind, &item.Ref, &item.Name, &item.RemoteKey, &item.Size, &item.Encrypted, &item.State, &item.Attempts, &item.Error, dbtime.Into{Target: &item.CreatedAt}, dbtime.Into{Target: &item.UpdatedAt}, &uploaded, &next); err != nil {
			return nil, err
		}
		item.UploadedAt, item.NextAttemptAt = uploaded.Ptr(), next.Ptr()
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *sqlOffsiteStore) SaveCopy(ctx context.Context, c OffsiteCopy) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO v88_backup_offsite_copies(`+offsiteCopyColumns+`) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)
ON CONFLICT(id) DO UPDATE SET name=EXCLUDED.name, remote_key=EXCLUDED.remote_key, size=EXCLUDED.size, encrypted=EXCLUDED.encrypted, state=EXCLUDED.state, attempts=EXCLUDED.attempts, error=EXCLUDED.error, updated_at=EXCLUDED.updated_at, uploaded_at=EXCLUDED.uploaded_at, next_attempt_at=EXCLUDED.next_attempt_at`,
		c.ID, c.TargetID, c.Kind, c.Ref, c.Name, c.RemoteKey, c.Size, c.Encrypted, c.State, c.Attempts, c.Error, c.CreatedAt.UTC(), c.UpdatedAt.UTC(), nullTime(c.UploadedAt), nullTime(c.NextAttemptAt))
	return err
}

func (s *sqlOffsiteStore) DeleteCopy(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM v88_backup_offsite_copies WHERE id=$1`, id)
	return err
}

func nullTime(value *time.Time) any {
	if value == nil {
		return nil
	}
	return value.UTC()
}
