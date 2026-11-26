package cloudsync

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

var (
	ErrInvalid  = errors.New("invalid cloud sync account")
	ErrNotFound = errors.New("cloud sync account not found")
	ErrNoSealer = errors.New("credential encryption unavailable")
)

const (
	ProviderAliyun     = "aliyun"
	ProviderTencent    = "tencent"
	ProviderCloudflare = "cloudflare"
)

// Sealer encrypts and decrypts cloud API secrets using the panel's credential cipher.
type Sealer struct {
	Seal func(string) (string, error)
	Open func(string) (string, error)
}

// Account is the safe, redacted view of a saved cloud read-only account.
type Account struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Provider      string `json:"provider"`
	Region        string `json:"region,omitempty"`
	AccessKeyHint string `json:"accessKeyHint,omitempty"`
	HasSecret     bool   `json:"hasSecret"`
	LastSyncAt    string `json:"lastSyncAt,omitempty"`
	LastStatus    string `json:"lastStatus,omitempty"`
	LastError     string `json:"lastError,omitempty"`
	InstanceCount int    `json:"instanceCount"`
	DNSCount      int    `json:"dnsCount"`
	UpdatedAt     string `json:"updatedAt"`
}

// AccountInput is the admin payload for creating or updating a cloud account.
type AccountInput struct {
	ID           string `json:"id,omitempty"`
	Name         string `json:"name"`
	Provider     string `json:"provider"`
	Region       string `json:"region,omitempty"`
	AccessKeyID  string `json:"accessKeyId,omitempty"`
	AccessSecret string `json:"accessSecret,omitempty"`
}

type storedAccount struct {
	Account
	AccessKeyEnc    string
	AccessSecretEnc string
}

// CloudInstance represents one cloud VM returned by a read-only sync.
type CloudInstance struct {
	InstanceID      string `json:"instanceId"`
	Name            string `json:"name"`
	Provider        string `json:"provider"`
	Region          string `json:"region"`
	PublicIP        string `json:"publicIp,omitempty"`
	PrivateIP       string `json:"privateIp,omitempty"`
	Spec            string `json:"spec,omitempty"`
	Status          string `json:"status"`
	ExpiresOn       string `json:"expiresOn,omitempty"`
	MatchedHostID   string `json:"matchedHostId,omitempty"`
	MatchedHostName string `json:"matchedHostName,omitempty"`
}

// DNSRecord represents one DNS record returned by a read-only sync.
type DNSRecord struct {
	Zone    string `json:"zone"`
	Name    string `json:"name"`
	Type    string `json:"type"`
	Content string `json:"content"`
	TTL     int    `json:"ttl"`
	Proxied bool   `json:"proxied,omitempty"`
}

// SyncResult is returned after syncing one cloud account.
type SyncResult struct {
	AccountID          string          `json:"accountId"`
	Provider           string          `json:"provider"`
	SyncedAt           string          `json:"syncedAt"`
	Instances          []CloudInstance `json:"instances"`
	DNSRecords         []DNSRecord     `json:"dnsRecords"`
	MatchedHosts       int             `json:"matchedHosts"`
	BackfilledProfiles int             `json:"backfilledProfiles"`
}

// Store persists cloud sync accounts with encrypted secrets.
type Store struct {
	db     *sql.DB
	Sealer Sealer
	once   sync.Once
	ready  error
	now    func() time.Time
	mu     sync.RWMutex
	mem    map[string]storedAccount
}

func NewStore(db *sql.DB, sealer Sealer) *Store {
	return &Store{
		db:     db,
		Sealer: sealer,
		now:    time.Now,
		mem:    map[string]storedAccount{},
	}
}

func (s *Store) ensure(ctx context.Context) error {
	if s == nil || s.db == nil {
		return nil
	}
	s.once.Do(func() {
		_, s.ready = s.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS cloud_sync_accounts (
			id TEXT PRIMARY KEY,
			name TEXT NOT NULL,
			provider TEXT NOT NULL,
			region TEXT NOT NULL DEFAULT '',
			access_key_hint TEXT NOT NULL DEFAULT '',
			access_key_enc TEXT NOT NULL DEFAULT '',
			access_secret_enc TEXT NOT NULL DEFAULT '',
			last_sync_at TEXT NOT NULL DEFAULT '',
			last_status TEXT NOT NULL DEFAULT '',
			last_error TEXT NOT NULL DEFAULT '',
			instance_count INTEGER NOT NULL DEFAULT 0,
			dns_count INTEGER NOT NULL DEFAULT 0,
			updated_at TEXT NOT NULL
		)`)
	})
	return s.ready
}

func validProvider(p string) bool {
	return p == ProviderAliyun || p == ProviderTencent || p == ProviderCloudflare
}

func maskKey(raw string) string {
	raw = strings.TrimSpace(raw)
	if len(raw) <= 6 {
		if raw == "" {
			return ""
		}
		return "***"
	}
	return raw[:4] + "…" + raw[len(raw)-3:]
}

func (s *Store) Save(ctx context.Context, input AccountInput) (Account, error) {
	if s == nil {
		return Account{}, ErrInvalid
	}
	if err := s.ensure(ctx); err != nil {
		return Account{}, err
	}
	name := strings.TrimSpace(input.Name)
	provider := strings.ToLower(strings.TrimSpace(input.Provider))
	region := strings.TrimSpace(input.Region)
	if name == "" || len(name) > 120 || !validProvider(provider) || len(region) > 64 {
		return Account{}, ErrInvalid
	}
	if provider != ProviderCloudflare && region == "" {
		return Account{}, ErrInvalid
	}
	id := strings.TrimSpace(input.ID)
	var prev storedAccount
	var hasPrev bool
	if id != "" {
		if existing, err := s.getStored(ctx, id); err == nil {
			prev = existing
			hasPrev = true
		}
	} else {
		id = "cloud-" + uuid.NewString()[:8]
	}

	keyEnc := prev.AccessKeyEnc
	keyHint := prev.AccessKeyHint
	secretEnc := prev.AccessSecretEnc

	accessKey := strings.TrimSpace(input.AccessKeyID)
	accessSecret := strings.TrimSpace(input.AccessSecret)

	if accessKey != "" || accessSecret != "" {
		if s.Sealer.Seal == nil {
			return Account{}, ErrNoSealer
		}
		if accessKey != "" {
			enc, err := s.Sealer.Seal(accessKey)
			if err != nil {
				return Account{}, err
			}
			keyEnc = enc
			keyHint = maskKey(accessKey)
		}
		if accessSecret != "" {
			enc, err := s.Sealer.Seal(accessSecret)
			if err != nil {
				return Account{}, err
			}
			secretEnc = enc
		}
	}

	if !hasPrev {
		if provider == ProviderCloudflare && secretEnc == "" {
			return Account{}, ErrInvalid
		}
		if provider != ProviderCloudflare && (keyEnc == "" || secretEnc == "") {
			return Account{}, ErrInvalid
		}
	}

	now := s.now().UTC().Format(time.RFC3339)
	rec := storedAccount{
		Account: Account{
			ID:            id,
			Name:          name,
			Provider:      provider,
			Region:        region,
			AccessKeyHint: keyHint,
			HasSecret:     secretEnc != "",
			LastSyncAt:    prev.LastSyncAt,
			LastStatus:    prev.LastStatus,
			LastError:     prev.LastError,
			InstanceCount: prev.InstanceCount,
			DNSCount:      prev.DNSCount,
			UpdatedAt:     now,
		},
		AccessKeyEnc:    keyEnc,
		AccessSecretEnc: secretEnc,
	}

	if s.db == nil {
		s.mu.Lock()
		s.mem[id] = rec
		s.mu.Unlock()
		return rec.Account, nil
	}

	_, err := s.db.ExecContext(ctx, `INSERT INTO cloud_sync_accounts(
		id, name, provider, region, access_key_hint, access_key_enc, access_secret_enc,
		last_sync_at, last_status, last_error, instance_count, dns_count, updated_at
	) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)
	ON CONFLICT(id) DO UPDATE SET
		name=excluded.name,
		provider=excluded.provider,
		region=excluded.region,
		access_key_hint=excluded.access_key_hint,
		access_key_enc=excluded.access_key_enc,
		access_secret_enc=excluded.access_secret_enc,
		updated_at=excluded.updated_at`,
		rec.ID, rec.Name, rec.Provider, rec.Region, rec.AccessKeyHint, rec.AccessKeyEnc, rec.AccessSecretEnc,
		rec.LastSyncAt, rec.LastStatus, rec.LastError, rec.InstanceCount, rec.DNSCount, rec.UpdatedAt,
	)
	if err != nil {
		return Account{}, err
	}
	return rec.Account, nil
}

func (s *Store) List(ctx context.Context) ([]Account, error) {
	if s == nil {
		return []Account{}, nil
	}
	if err := s.ensure(ctx); err != nil {
		return nil, err
	}
	if s.db == nil {
		s.mu.RLock()
		defer s.mu.RUnlock()
		out := make([]Account, 0, len(s.mem))
		for _, item := range s.mem {
			out = append(out, item.Account)
		}
		return out, nil
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, provider, region, access_key_hint, access_secret_enc, last_sync_at, last_status, last_error, instance_count, dns_count, updated_at FROM cloud_sync_accounts ORDER BY updated_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Account{}
	for rows.Next() {
		var a Account
		var secretEnc string
		if err := rows.Scan(&a.ID, &a.Name, &a.Provider, &a.Region, &a.AccessKeyHint, &secretEnc, &a.LastSyncAt, &a.LastStatus, &a.LastError, &a.InstanceCount, &a.DNSCount, &a.UpdatedAt); err != nil {
			continue
		}
		a.HasSecret = secretEnc != ""
		out = append(out, a)
	}
	return out, nil
}

func (s *Store) Delete(ctx context.Context, id string) error {
	if s == nil || strings.TrimSpace(id) == "" {
		return ErrNotFound
	}
	if err := s.ensure(ctx); err != nil {
		return err
	}
	if s.db == nil {
		s.mu.Lock()
		defer s.mu.Unlock()
		if _, ok := s.mem[id]; !ok {
			return ErrNotFound
		}
		delete(s.mem, id)
		return nil
	}
	res, err := s.db.ExecContext(ctx, `DELETE FROM cloud_sync_accounts WHERE id=?`, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) getStored(ctx context.Context, id string) (storedAccount, error) {
	if s.db == nil {
		s.mu.RLock()
		defer s.mu.RUnlock()
		rec, ok := s.mem[id]
		if !ok {
			return storedAccount{}, ErrNotFound
		}
		return rec, nil
	}
	var rec storedAccount
	err := s.db.QueryRowContext(ctx, `SELECT id, name, provider, region, access_key_hint, access_key_enc, access_secret_enc, last_sync_at, last_status, last_error, instance_count, dns_count, updated_at FROM cloud_sync_accounts WHERE id=?`, id).
		Scan(&rec.ID, &rec.Name, &rec.Provider, &rec.Region, &rec.AccessKeyHint, &rec.AccessKeyEnc, &rec.AccessSecretEnc, &rec.LastSyncAt, &rec.LastStatus, &rec.LastError, &rec.InstanceCount, &rec.DNSCount, &rec.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return storedAccount{}, ErrNotFound
	}
	if err != nil {
		return storedAccount{}, err
	}
	rec.HasSecret = rec.AccessSecretEnc != ""
	return rec, nil
}

func (s *Store) RecordSyncStatus(ctx context.Context, id, status, errMsg string, instanceCount, dnsCount int) {
	if s == nil {
		return
	}
	now := s.now().UTC().Format(time.RFC3339)
	if s.db == nil {
		s.mu.Lock()
		if rec, ok := s.mem[id]; ok {
			rec.LastSyncAt = now
			rec.LastStatus = status
			rec.LastError = errMsg
			rec.InstanceCount = instanceCount
			rec.DNSCount = dnsCount
			s.mem[id] = rec
		}
		s.mu.Unlock()
		return
	}
	_, _ = s.db.ExecContext(ctx, `UPDATE cloud_sync_accounts SET last_sync_at=?, last_status=?, last_error=?, instance_count=?, dns_count=? WHERE id=?`,
		now, status, errMsg, instanceCount, dnsCount, id)
}

func (s *Store) openCredentials(ctx context.Context, id string) (storedAccount, string, string, error) {
	rec, err := s.getStored(ctx, id)
	if err != nil {
		return storedAccount{}, "", "", err
	}
	if s.Sealer.Open == nil {
		return storedAccount{}, "", "", ErrNoSealer
	}
	var key, secret string
	if rec.AccessKeyEnc != "" {
		key, err = s.Sealer.Open(rec.AccessKeyEnc)
		if err != nil {
			return storedAccount{}, "", "", err
		}
	}
	if rec.AccessSecretEnc != "" {
		secret, err = s.Sealer.Open(rec.AccessSecretEnc)
		if err != nil {
			return storedAccount{}, "", "", err
		}
	}
	return rec, key, secret, nil
}
