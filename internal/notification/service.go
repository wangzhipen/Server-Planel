// Package notification stores durable, user-scoped notification read state.
// Notification records themselves are derived from domain resources; this
// package only owns the acknowledgement state so a refresh or restart cannot
// make a user's notifications unread again.
package notification

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

var (
	ErrUnavailable     = errors.New("notification store unavailable")
	ErrInvalid         = errors.New("notification input is invalid")
	ErrWebhookDisabled = errors.New("notification webhook is disabled")
)

const (
	maxNotificationID = 256
	maxBatchSize      = 1000
)

type ReadState struct {
	NotificationID string    `json:"notificationId"`
	ReadAt         time.Time `json:"readAt"`
}

type Store interface {
	List(context.Context, string) ([]ReadState, error)
	MarkRead(context.Context, string, string, time.Time) error
	MarkUnread(context.Context, string, string) error
	MarkAllRead(context.Context, string, []string, time.Time) error
}

type SettingStore interface {
	Get(context.Context, string) (string, bool, error)
	SetMany(context.Context, map[string]string) error
}

type Service struct {
	Store           Store
	WebhookSettings SettingStore
}

func NewService(store Store) *Service { return &Service{Store: store} }

func (s *Service) SetWebhookSettingsStore(store SettingStore) {
	if s != nil {
		s.WebhookSettings = store
	}
}

type WebhookConfig struct {
	Enabled            bool   `json:"enabled"`
	Endpoint           string `json:"endpoint"`
	LastDeliveryAt     string `json:"lastDeliveryAt,omitempty"`
	LastDeliveryStatus string `json:"lastDeliveryStatus,omitempty"`
	LastDeliveryError  string `json:"lastDeliveryError,omitempty"`
}

type WebhookTaskEvent struct {
	EventID   string    `json:"eventId"`
	EventType string    `json:"eventType"`
	CreatedAt time.Time `json:"createdAt"`
	TaskID    string    `json:"taskId"`
	HostID    string    `json:"hostId,omitempty"`
	Source    string    `json:"source"`
	Status    string    `json:"status"`
	Progress  int       `json:"progress"`
}

const webhookKeyPrefix = "notifications.webhook."

func (s *Service) Webhook(ctx context.Context) (WebhookConfig, error) {
	if s == nil || s.WebhookSettings == nil {
		return WebhookConfig{}, ErrUnavailable
	}
	var config WebhookConfig
	read := func(suffix string) (string, error) {
		value, _, err := s.WebhookSettings.Get(ctx, webhookKeyPrefix+suffix)
		return value, err
	}
	enabled, err := read("enabled")
	if err != nil {
		return config, err
	}
	config.Enabled = enabled == "true"
	if config.Endpoint, err = read("endpoint"); err != nil {
		return config, err
	}
	if config.LastDeliveryAt, err = read("lastDeliveryAt"); err != nil {
		return config, err
	}
	if config.LastDeliveryStatus, err = read("lastDeliveryStatus"); err != nil {
		return config, err
	}
	if config.LastDeliveryError, err = read("lastDeliveryError"); err != nil {
		return config, err
	}
	return config, nil
}

func (s *Service) SaveWebhook(ctx context.Context, enabled bool, endpoint string) (WebhookConfig, error) {
	if s == nil || s.WebhookSettings == nil {
		return WebhookConfig{}, ErrUnavailable
	}
	endpoint = strings.TrimSpace(endpoint)
	if enabled {
		if err := validateLocalWebhook(endpoint); err != nil {
			return WebhookConfig{}, err
		}
	} else if endpoint != "" {
		if err := validateLocalWebhook(endpoint); err != nil {
			return WebhookConfig{}, err
		}
	}
	flag := "false"
	if enabled {
		flag = "true"
	}
	if err := s.WebhookSettings.SetMany(ctx, map[string]string{
		webhookKeyPrefix + "enabled":            flag,
		webhookKeyPrefix + "endpoint":           endpoint,
		webhookKeyPrefix + "lastDeliveryAt":     "",
		webhookKeyPrefix + "lastDeliveryStatus": "",
		webhookKeyPrefix + "lastDeliveryError":  "",
	}); err != nil {
		return WebhookConfig{}, err
	}
	return s.Webhook(ctx)
}

func (s *Service) TestWebhook(ctx context.Context) error {
	return s.DeliverWebhook(ctx, WebhookTaskEvent{EventID: "notification-test-" + strconv.FormatInt(time.Now().UTC().UnixNano(), 10), EventType: "notification.test", CreatedAt: time.Now().UTC(), Source: "settings", Status: "test"})
}

func (s *Service) DeliverTaskEvent(ctx context.Context, event WebhookTaskEvent) error {
	status := strings.ToLower(strings.TrimSpace(event.Status))
	switch status {
	case "success", "failed", "cancelled", "interrupted":
	default:
		return nil
	}
	if strings.TrimSpace(event.TaskID) == "" {
		return ErrInvalid
	}
	if event.CreatedAt.IsZero() {
		event.CreatedAt = time.Now().UTC()
	}
	event.EventType = "task." + status
	event.EventID = "task:" + event.TaskID + ":" + status
	return s.DeliverWebhook(ctx, event)
}

func (s *Service) DeliverWebhook(ctx context.Context, event WebhookTaskEvent) error {
	if ctx == nil {
		ctx = context.Background()
	}
	config, err := s.Webhook(ctx)
	if err != nil {
		return err
	}
	if !config.Enabled {
		return ErrWebhookDisabled
	}
	if err = validateLocalWebhook(config.Endpoint); err != nil {
		return err
	}
	if event.CreatedAt.IsZero() {
		event.CreatedAt = time.Now().UTC()
	}
	body, err := json.Marshal(event)
	if err != nil {
		return err
	}
	if len(body) > 16*1024 {
		return ErrInvalid
	}
	requestCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(requestCtx, http.MethodPost, config.Endpoint, bytes.NewReader(body))
	if err != nil {
		return ErrInvalid
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("User-Agent", "ServerPanel-V1.1-Webhook")
	transport := &http.Transport{Proxy: nil, DialContext: loopbackDialer().DialContext}
	defer transport.CloseIdleConnections()
	client := &http.Client{Timeout: 3 * time.Second, Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, requestErr := client.Do(request)
	if requestErr == nil {
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 1024))
		_ = response.Body.Close()
		if response.StatusCode < 200 || response.StatusCode >= 300 {
			requestErr = fmt.Errorf("receiver returned HTTP %d", response.StatusCode)
		}
	}
	status, failure := "success", ""
	if requestErr != nil {
		status, failure = "failed", safeWebhookError(requestErr)
	}
	if err := s.WebhookSettings.SetMany(ctx, map[string]string{webhookKeyPrefix + "lastDeliveryAt": time.Now().UTC().Format(time.RFC3339Nano), webhookKeyPrefix + "lastDeliveryStatus": status, webhookKeyPrefix + "lastDeliveryError": failure}); err != nil {
		return fmt.Errorf("persist webhook delivery status: %w", err)
	}
	return requestErr
}

func validateLocalWebhook(value string) error {
	parsed, err := url.Parse(strings.TrimSpace(value))
	if err != nil || parsed.Scheme != "http" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" || parsed.Opaque != "" || parsed.Host == "" || len(value) > 512 {
		return ErrInvalid
	}
	host := parsed.Hostname()
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		return ErrInvalid
	}
	port, err := strconv.Atoi(parsed.Port())
	if err != nil || port < 1 || port > 65535 {
		return ErrInvalid
	}
	if parsed.Path == "" {
		parsed.Path = "/"
	}
	return nil
}

func loopbackDialer() *net.Dialer { return &net.Dialer{Timeout: time.Second} }

func safeWebhookError(err error) string {
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return "receiver timed out"
	}
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		return "receiver connection failed"
	}
	return strings.TrimSpace(err.Error())
}

func (s *Service) List(ctx context.Context, userID string) ([]ReadState, error) {
	userID = strings.TrimSpace(userID)
	if err := validateUser(userID); err != nil {
		return nil, err
	}
	if s == nil || s.Store == nil {
		return nil, ErrUnavailable
	}
	return s.Store.List(ctx, userID)
}

func (s *Service) MarkRead(ctx context.Context, userID, id string, now time.Time) error {
	userID, id = strings.TrimSpace(userID), strings.TrimSpace(id)
	if err := validateUser(userID); err != nil {
		return err
	}
	if err := validateID(id); err != nil {
		return err
	}
	if s == nil || s.Store == nil {
		return ErrUnavailable
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	return s.Store.MarkRead(ctx, userID, id, now.UTC())
}

func (s *Service) MarkUnread(ctx context.Context, userID, id string) error {
	userID, id = strings.TrimSpace(userID), strings.TrimSpace(id)
	if err := validateUser(userID); err != nil {
		return err
	}
	if err := validateID(id); err != nil {
		return err
	}
	if s == nil || s.Store == nil {
		return ErrUnavailable
	}
	return s.Store.MarkUnread(ctx, userID, id)
}

func (s *Service) MarkAllRead(ctx context.Context, userID string, ids []string, now time.Time) error {
	userID = strings.TrimSpace(userID)
	if err := validateUser(userID); err != nil {
		return err
	}
	if len(ids) > maxBatchSize {
		return ErrInvalid
	}
	normalized := make([]string, 0, len(ids))
	seen := make(map[string]struct{}, len(ids))
	for _, rawID := range ids {
		id := strings.TrimSpace(rawID)
		if err := validateID(id); err != nil {
			return err
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		normalized = append(normalized, id)
	}
	if s == nil || s.Store == nil {
		return ErrUnavailable
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	return s.Store.MarkAllRead(ctx, userID, normalized, now.UTC())
}

func validateUser(value string) error {
	value = strings.TrimSpace(value)
	if value == "" || len(value) > maxNotificationID {
		return ErrInvalid
	}
	return nil
}

func validateID(value string) error {
	value = strings.TrimSpace(value)
	if value == "" || len(value) > maxNotificationID || strings.ContainsRune(value, 0) {
		return ErrInvalid
	}
	return nil
}

// SQLiteStore is intentionally idempotent: marking a missing/expired source
// notification is still safe and simply records the acknowledgement.
type SQLiteStore struct{ DB *sql.DB }

func NewSQLiteStore(db *sql.DB) *SQLiteStore { return &SQLiteStore{DB: db} }

func (s *SQLiteStore) List(ctx context.Context, userID string) ([]ReadState, error) {
	if s == nil || s.DB == nil {
		return nil, ErrUnavailable
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT notification_id, read_at FROM notification_read_state WHERE user_id=? ORDER BY read_at DESC, notification_id ASC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []ReadState{}
	for rows.Next() {
		var item ReadState
		var raw string
		if err := rows.Scan(&item.NotificationID, &raw); err != nil {
			return nil, err
		}
		item.ReadAt, err = time.Parse(time.RFC3339Nano, raw)
		if err != nil {
			return nil, err
		}
		result = append(result, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return result, nil
}

func (s *SQLiteStore) MarkRead(ctx context.Context, userID, id string, now time.Time) error {
	if s == nil || s.DB == nil {
		return ErrUnavailable
	}
	_, err := s.DB.ExecContext(ctx, `INSERT INTO notification_read_state(user_id, notification_id, read_at) VALUES (?,?,?) ON CONFLICT(user_id, notification_id) DO UPDATE SET read_at=excluded.read_at`, userID, id, now.Format(time.RFC3339Nano))
	return err
}

func (s *SQLiteStore) MarkUnread(ctx context.Context, userID, id string) error {
	if s == nil || s.DB == nil {
		return ErrUnavailable
	}
	_, err := s.DB.ExecContext(ctx, `DELETE FROM notification_read_state WHERE user_id=? AND notification_id=?`, userID, id)
	return err
}

func (s *SQLiteStore) MarkAllRead(ctx context.Context, userID string, ids []string, now time.Time) error {
	if s == nil || s.DB == nil {
		return ErrUnavailable
	}
	if len(ids) == 0 {
		return nil
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, id := range ids {
		if _, err := tx.ExecContext(ctx, `INSERT INTO notification_read_state(user_id, notification_id, read_at) VALUES (?,?,?) ON CONFLICT(user_id, notification_id) DO UPDATE SET read_at=excluded.read_at`, userID, id, now.Format(time.RFC3339Nano)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func SortedIDs(states []ReadState) []string {
	ids := make([]string, 0, len(states))
	for _, state := range states {
		ids = append(ids, state.NotificationID)
	}
	sort.Strings(ids)
	return ids
}
