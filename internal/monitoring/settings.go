package monitoring

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
	"strings"
	"time"
)

type Settings struct {
	Enabled       bool `json:"enabled"`
	RetentionDays int  `json:"retentionDays"`
	// PrometheusURL is backend-only configuration. It must never be serialized
	// into a browser response or accepted from a browser request.
	PrometheusURL  string         `json:"-"`
	GrafanaEnabled bool           `json:"grafanaEnabled"`
	GrafanaURL     string         `json:"grafanaURL,omitempty"`
	CollectionMode CollectionMode `json:"collectionMode"`
}

var DefaultSettings = Settings{RetentionDays: 15, CollectionMode: CollectionAgent}

type SettingsStore interface {
	Load(context.Context) (Settings, bool, error)
	Save(context.Context, Settings) error
}

type MonitoringSettingsService struct{ Store SettingsStore }

func NewMonitoringSettingsService(store SettingsStore) *MonitoringSettingsService {
	return &MonitoringSettingsService{Store: store}
}
func (s *MonitoringSettingsService) Get(ctx context.Context) (Settings, error) {
	if s == nil || s.Store == nil {
		return DefaultSettings, nil
	}
	value, exists, err := s.Store.Load(ctx)
	if err != nil {
		return Settings{}, err
	}
	if !exists {
		return DefaultSettings, nil
	}
	if err := ValidateSettings(value); err != nil {
		return Settings{}, err
	}
	return value, nil
}
func (s *MonitoringSettingsService) Save(ctx context.Context, value Settings) (Settings, error) {
	if err := ValidateSettings(value); err != nil {
		return Settings{}, err
	}
	if s == nil || s.Store == nil {
		return Settings{}, errors.New("monitoring settings store is unavailable")
	}
	if err := s.Store.Save(ctx, value); err != nil {
		return Settings{}, err
	}
	return value, nil
}
func ValidateSettings(value Settings) error {
	if value.RetentionDays != 7 && value.RetentionDays != 15 && value.RetentionDays != 30 {
		return errors.New("retention must be 7, 15, or 30 days")
	}
	if value.CollectionMode != CollectionAgent && value.CollectionMode != CollectionDirect {
		return errors.New("unsupported monitoring collection mode")
	}
	if err := validateOptionalURL(value.PrometheusURL); err != nil {
		return err
	}
	if err := validateOptionalURL(value.GrafanaURL); err != nil {
		return err
	}
	if value.GrafanaEnabled && strings.TrimSpace(value.GrafanaURL) == "" {
		return errors.New("Grafana URL is required when Grafana is enabled")
	}
	return nil
}
func validateOptionalURL(raw string) error {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return errors.New("monitoring endpoint URL is invalid or contains credentials")
	}
	return nil
}

type SQLiteSettingsStore struct {
	DB  *sql.DB
	Now func() time.Time
}

func NewSQLiteSettingsStore(db *sql.DB) *SQLiteSettingsStore {
	return &SQLiteSettingsStore{DB: db, Now: time.Now}
}
func (s *SQLiteSettingsStore) Load(ctx context.Context) (Settings, bool, error) {
	if s == nil || s.DB == nil {
		return Settings{}, false, errors.New("monitoring settings database is unavailable")
	}
	var value Settings
	var enabled, grafana int
	var mode, updated string
	err := s.DB.QueryRowContext(ctx, `SELECT enabled,retention_days,prometheus_url,grafana_enabled,grafana_url,collection_mode,updated_at FROM monitoring_settings WHERE id=1`).Scan(&enabled, &value.RetentionDays, &value.PrometheusURL, &grafana, &value.GrafanaURL, &mode, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return Settings{}, false, nil
	}
	if err != nil {
		return Settings{}, false, err
	}
	value.Enabled, value.GrafanaEnabled, value.CollectionMode = enabled != 0, grafana != 0, CollectionMode(mode)
	return value, true, nil
}
func (s *SQLiteSettingsStore) Save(ctx context.Context, value Settings) error {
	if s == nil || s.DB == nil {
		return errors.New("monitoring settings database is unavailable")
	}
	now := time.Now()
	if s.Now != nil {
		now = s.Now()
	}
	_, err := s.DB.ExecContext(ctx, `INSERT INTO monitoring_settings (id,enabled,retention_days,prometheus_url,grafana_enabled,grafana_url,collection_mode,updated_at) VALUES (1,?,?,?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET enabled=excluded.enabled,retention_days=excluded.retention_days,prometheus_url=excluded.prometheus_url,grafana_enabled=excluded.grafana_enabled,grafana_url=excluded.grafana_url,collection_mode=excluded.collection_mode,updated_at=excluded.updated_at`, boolInt(value.Enabled), value.RetentionDays, value.PrometheusURL, boolInt(value.GrafanaEnabled), value.GrafanaURL, string(value.CollectionMode), now.UTC().Format(time.RFC3339Nano))
	return err
}
func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}
