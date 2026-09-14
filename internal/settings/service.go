// Package settings owns the server-side allowlisted panel configuration.
package settings

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"strconv"
	"strings"
)

var (
	ErrUnavailable = errors.New("settings service unavailable")
	ErrInvalid     = errors.New("settings are invalid")
)

type Store interface {
	Get(context.Context, string) (string, bool, error)
	SetMany(context.Context, map[string]string) error
}

type Service struct{ Store Store }

func NewService(store Store) *Service { return &Service{Store: store} }

var defaults = Panel{DefaultDir: "/opt/server-panel/uploads", TerminalFontSize: 14, ToastDuration: 3500, MonitorInterval: 10000, MonitorSampleIntervalSeconds: 60, MonitorRetentionDays: 7, MonitorMaxConcurrency: 5, AlertHistoryRetentionDays: 90, NotificationHistoryRetentionDays: 30, AuditHistoryRetentionDays: 0, SoftwareTaskMaxConcurrency: 2, SoftwareTaskTimeoutSeconds: 1800, SoftwareTaskRetentionDays: 90, SoftwareTaskLogRetentionDays: 30}

func (s *Service) Panel(ctx context.Context) (Panel, error) {
	if s == nil || s.Store == nil {
		return Panel{}, ErrUnavailable
	}
	value := defaults
	if raw, exists, err := s.Store.Get(ctx, "ui.defaultDir"); err != nil {
		return Panel{}, err
	} else if exists {
		value.DefaultDir = raw
	}
	values := map[string]*int{
		"ui.terminalFontSize": &value.TerminalFontSize, "ui.toastDuration": &value.ToastDuration, "monitor.refreshInterval": &value.MonitorInterval, "monitor.sampleIntervalSeconds": &value.MonitorSampleIntervalSeconds, "monitor.retentionDays": &value.MonitorRetentionDays, "monitor.maxConcurrency": &value.MonitorMaxConcurrency, "alert.historyRetentionDays": &value.AlertHistoryRetentionDays, "alert.notificationRetentionDays": &value.NotificationHistoryRetentionDays, "audit.historyRetentionDays": &value.AuditHistoryRetentionDays, "software.taskMaxConcurrency": &value.SoftwareTaskMaxConcurrency, "software.taskTimeoutSeconds": &value.SoftwareTaskTimeoutSeconds, "software.taskRetentionDays": &value.SoftwareTaskRetentionDays, "software.taskLogRetentionDays": &value.SoftwareTaskLogRetentionDays,
	}
	for key, target := range values {
		raw, exists, err := s.Store.Get(ctx, key)
		if err != nil {
			return Panel{}, err
		}
		if exists {
			parsed, parseErr := strconv.Atoi(strings.TrimSpace(raw))
			if parseErr != nil {
				return Panel{}, fmt.Errorf("%w: %s", ErrInvalid, key)
			}
			*target = parsed
		}
	}
	if err := validate(value); err != nil {
		return Panel{}, err
	}
	return value, nil
}

func (s *Service) SavePanel(ctx context.Context, value Panel) (Panel, error) {
	if s == nil || s.Store == nil {
		return Panel{}, ErrUnavailable
	}
	if err := validate(value); err != nil {
		return Panel{}, err
	}
	values := map[string]string{"ui.defaultDir": value.DefaultDir, "ui.terminalFontSize": itoa(value.TerminalFontSize), "ui.toastDuration": itoa(value.ToastDuration), "monitor.refreshInterval": itoa(value.MonitorInterval), "monitor.sampleIntervalSeconds": itoa(value.MonitorSampleIntervalSeconds), "monitor.retentionDays": itoa(value.MonitorRetentionDays), "monitor.maxConcurrency": itoa(value.MonitorMaxConcurrency), "alert.historyRetentionDays": itoa(value.AlertHistoryRetentionDays), "alert.notificationRetentionDays": itoa(value.NotificationHistoryRetentionDays), "audit.historyRetentionDays": itoa(value.AuditHistoryRetentionDays), "software.taskMaxConcurrency": itoa(value.SoftwareTaskMaxConcurrency), "software.taskTimeoutSeconds": itoa(value.SoftwareTaskTimeoutSeconds), "software.taskRetentionDays": itoa(value.SoftwareTaskRetentionDays), "software.taskLogRetentionDays": itoa(value.SoftwareTaskLogRetentionDays)}
	if err := s.Store.SetMany(ctx, values); err != nil {
		return Panel{}, err
	}
	return value, nil
}

func validate(value Panel) error {
	dir := strings.TrimSpace(value.DefaultDir)
	if dir == "" || len(dir) > 1024 || !strings.HasPrefix(dir, "/") || strings.Contains(dir, "\x00") {
		return ErrInvalid
	}
	if clean := path.Clean(dir); clean == "." || clean == ".." {
		return ErrInvalid
	}
	if value.TerminalFontSize < 12 || value.TerminalFontSize > 20 || value.ToastDuration < 1000 || value.ToastDuration > 60000 || value.MonitorInterval < 5000 || value.MonitorInterval > 120000 || value.MonitorSampleIntervalSeconds < 30 || value.MonitorSampleIntervalSeconds > 3600 || value.MonitorRetentionDays < 1 || value.MonitorRetentionDays > 90 || value.MonitorMaxConcurrency < 1 || value.MonitorMaxConcurrency > 20 || value.AlertHistoryRetentionDays < 1 || value.AlertHistoryRetentionDays > 365 || value.NotificationHistoryRetentionDays < 1 || value.NotificationHistoryRetentionDays > 365 || value.AuditHistoryRetentionDays < 0 || value.AuditHistoryRetentionDays > 3650 || value.SoftwareTaskMaxConcurrency < 1 || value.SoftwareTaskMaxConcurrency > 10 || value.SoftwareTaskTimeoutSeconds < 60 || value.SoftwareTaskTimeoutSeconds > 7200 || value.SoftwareTaskRetentionDays < 1 || value.SoftwareTaskRetentionDays > 365 || value.SoftwareTaskLogRetentionDays < 1 || value.SoftwareTaskLogRetentionDays > 365 {
		return ErrInvalid
	}
	return nil
}

func itoa(value int) string { return fmt.Sprintf("%d", value) }

// JSON remains useful for tests and future scoped settings adapters without
// allowing arbitrary keys into the store.
func marshal(value Panel) string { body, _ := json.Marshal(value); return string(body) }
