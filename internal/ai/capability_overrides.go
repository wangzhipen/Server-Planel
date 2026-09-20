package ai

import (
	"context"
	"database/sql"
	"strings"
	"time"
)

const MaxProviderCapabilityOverrideTTL = 24 * time.Hour

// ProviderCapabilityOverride is a short-lived, server-side test control. It
// changes only the tools capability; all other capability values remain owned
// by the verified provider probe.
type ProviderCapabilityOverride struct {
	ProviderID            string    `json:"providerId"`
	Model                 string    `json:"model"`
	SupportsToolsOverride bool      `json:"supportsToolsOverride"`
	Reason                string    `json:"reason"`
	CreatedBy             string    `json:"createdBy"`
	ExpiresAt             time.Time `json:"expiresAt"`
	CreatedAt             time.Time `json:"createdAt"`
}

func ensureProviderCapabilityOverrideSchema(ctx context.Context, db *sql.DB) error {
	if db == nil {
		return ErrUnavailable
	}
	_, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS provider_capability_overrides (
		provider_id TEXT NOT NULL,
		model TEXT NOT NULL,
		supports_tools_override INTEGER NOT NULL,
		reason TEXT NOT NULL,
		created_by TEXT NOT NULL,
		expires_at TEXT NOT NULL,
		created_at TEXT NOT NULL,
		PRIMARY KEY (provider_id, model)
	);
	CREATE INDEX IF NOT EXISTS provider_capability_overrides_expires ON provider_capability_overrides(expires_at);`)
	return err
}

func readProviderCapabilityOverride(ctx context.Context, db *sql.DB, provider, model string) (ProviderCapabilityOverride, bool) {
	if db == nil || strings.TrimSpace(provider) == "" || strings.TrimSpace(model) == "" {
		return ProviderCapabilityOverride{}, false
	}
	var item ProviderCapabilityOverride
	var supportsTools int
	var expiresAt, createdAt string
	err := db.QueryRowContext(ctx, `SELECT provider_id,model,supports_tools_override,reason,created_by,expires_at,created_at FROM provider_capability_overrides WHERE provider_id=? AND model=?`, provider, model).Scan(
		&item.ProviderID, &item.Model, &supportsTools, &item.Reason, &item.CreatedBy, &expiresAt, &createdAt,
	)
	if err != nil {
		return ProviderCapabilityOverride{}, false
	}
	item.SupportsToolsOverride = supportsTools == 1
	item.ExpiresAt, _ = time.Parse(time.RFC3339Nano, expiresAt)
	item.CreatedAt, _ = time.Parse(time.RFC3339Nano, createdAt)
	return item, true
}

func readProviderCapabilityOverrideAt(ctx context.Context, db *sql.DB, provider, model string, now time.Time) (ProviderCapabilityOverride, bool) {
	item, found := readProviderCapabilityOverride(ctx, db, provider, model)
	if !found || !item.ExpiresAt.After(now.UTC()) {
		return ProviderCapabilityOverride{}, false
	}
	return item, true
}

// ProviderCapabilityOverride returns the active test override, if any. An
// expired row remains auditable in storage but has no runtime effect.
func (s *Service) ProviderCapabilityOverride(ctx context.Context, provider, model string) (ProviderCapabilityOverride, bool) {
	if s == nil || s.db == nil {
		return ProviderCapabilityOverride{}, false
	}
	return readProviderCapabilityOverrideAt(ctx, s.db, strings.TrimSpace(provider), strings.TrimSpace(model), s.cfg.Now())
}

// CreateProviderCapabilityOverride stores an admin-created, bounded override.
// The row is intentionally keyed by provider/model so a new override replaces
// the previous test state atomically.
func (s *Service) CreateProviderCapabilityOverride(ctx context.Context, provider, model string, supportsTools bool, reason, createdBy string, ttl time.Duration) (ProviderCapabilityOverride, error) {
	if s == nil || s.db == nil {
		return ProviderCapabilityOverride{}, ErrUnavailable
	}
	provider, model, reason, createdBy = strings.TrimSpace(provider), strings.TrimSpace(model), strings.TrimSpace(reason), strings.TrimSpace(createdBy)
	if provider == "" || model == "" || len(provider) > 160 || len(model) > 160 || reason == "" || len(reason) > 500 || createdBy == "" || len(createdBy) > 160 || ttl <= 0 || ttl > MaxProviderCapabilityOverrideTTL {
		return ProviderCapabilityOverride{}, ErrInvalid
	}
	if s.schemaBootstrap {
		if err := ensureProviderCapabilityOverrideSchema(ctx, s.db); err != nil {
			return ProviderCapabilityOverride{}, err
		}
	}
	now := s.cfg.Now().UTC()
	item := ProviderCapabilityOverride{
		ProviderID:            provider,
		Model:                 model,
		SupportsToolsOverride: supportsTools,
		Reason:                reason,
		CreatedBy:             createdBy,
		CreatedAt:             now,
		ExpiresAt:             now.Add(ttl),
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO provider_capability_overrides (provider_id,model,supports_tools_override,reason,created_by,expires_at,created_at) VALUES (?,?,?,?,?,?,?) ON CONFLICT(provider_id,model) DO UPDATE SET supports_tools_override=excluded.supports_tools_override,reason=excluded.reason,created_by=excluded.created_by,expires_at=excluded.expires_at,created_at=excluded.created_at`, item.ProviderID, item.Model, boolInt(item.SupportsToolsOverride), item.Reason, item.CreatedBy, item.ExpiresAt.Format(time.RFC3339Nano), item.CreatedAt.Format(time.RFC3339Nano))
	if err != nil {
		return ProviderCapabilityOverride{}, err
	}
	return item, nil
}

func (s *Service) DeleteProviderCapabilityOverride(ctx context.Context, provider, model string) error {
	if s == nil || s.db == nil {
		return ErrUnavailable
	}
	provider, model = strings.TrimSpace(provider), strings.TrimSpace(model)
	if provider == "" || model == "" || len(provider) > 160 || len(model) > 160 {
		return ErrInvalid
	}
	if s.schemaBootstrap {
		if err := ensureProviderCapabilityOverrideSchema(ctx, s.db); err != nil {
			return err
		}
	}
	result, err := s.db.ExecContext(ctx, `DELETE FROM provider_capability_overrides WHERE provider_id=? AND model=?`, provider, model)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Service) applyProviderCapabilityOverride(ctx context.Context, report CapabilityReport, known bool, provider, model string) (CapabilityReport, bool) {
	override, active := s.ProviderCapabilityOverride(ctx, provider, model)
	if !active {
		return report, known
	}
	if !known {
		report = CapabilityReport{Provider: provider, Model: model}
	}
	report.Provider, report.Model = provider, model
	report.Tools = override.SupportsToolsOverride
	report.Fallback = !report.Tools
	report.Known = true
	return report, true
}
