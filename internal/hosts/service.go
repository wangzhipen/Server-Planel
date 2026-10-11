package hosts

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
)

var ErrInvalidHost = errors.New("host metadata is invalid")
var ErrHostNotFound = errors.New("host record was not found")
var ErrManagedHost = errors.New("host record is managed by VM Lab")

// Store is the write-capable persistence boundary for HostService. AccessResolver
// intentionally continues to use the smaller read-only Repository interface.
type Store interface {
	Repository
	Create(context.Context, Host) error
	Update(context.Context, Host) error
	Delete(context.Context, string) error
}

type Service struct {
	store Store
	now   func() time.Time
}

func NewService(store Store) *Service { return &Service{store: store, now: time.Now} }

func (s *Service) Create(ctx context.Context, host Host) (Host, error) {
	return s.CreateConfigured(ctx, host, nil)
}

// CreateConfigured distinguishes an omitted management state from explicit false.
func (s *Service) CreateConfigured(ctx context.Context, host Host, enabled *bool) (Host, error) {
	if s == nil || s.store == nil {
		return Host{}, ErrDenied
	}
	if strings.TrimSpace(host.ID) == "" {
		host.ID = "host-" + uuid.NewString()
	}
	if err := normalize(&host, true); err != nil {
		return Host{}, err
	}
	if enabled != nil {
		host.Enabled = *enabled
	}
	now := s.now().UTC()
	host.CreatedAt, host.UpdatedAt = now, now
	if err := s.store.Create(ctx, host); err != nil {
		return Host{}, err
	}
	return host, nil
}

func (s *Service) Update(ctx context.Context, id string, host Host) (Host, error) {
	return s.UpdateConfigured(ctx, id, host, &host.Enabled)
}

// UpdateConfigured preserves the stored state when the field is omitted.
func (s *Service) UpdateConfigured(ctx context.Context, id string, host Host, enabled *bool) (Host, error) {
	if s == nil || s.store == nil {
		return Host{}, ErrDenied
	}
	if id == "" || host.ID != "" && host.ID != id {
		return Host{}, ErrInvalidHost
	}
	if isVMLabManagedHostID(id) {
		return Host{}, ErrManagedHost
	}
	existing, err := s.store.Get(id)
	if err != nil {
		return Host{}, err
	}
	host.ID = id
	host.Enabled = existing.Enabled
	if enabled != nil {
		host.Enabled = *enabled
	}
	host.CreatedAt = existing.CreatedAt
	if strings.TrimSpace(host.CredentialID) == "" {
		host.CredentialID = existing.CredentialID
	}
	if err := normalize(&host, false); err != nil {
		return Host{}, err
	}
	host.UpdatedAt = s.now().UTC()
	if err := s.store.Update(ctx, host); err != nil {
		return Host{}, err
	}
	return host, nil
}

func (s *Service) Delete(ctx context.Context, id string) error {
	if !validID(id) {
		return ErrInvalidHost
	}
	if isVMLabManagedHostID(id) {
		return ErrManagedHost
	}
	return s.store.Delete(ctx, id)
}

func isVMLabManagedHostID(id string) bool {
	return strings.HasPrefix(id, "host-vm-")
}

// Get returns a single host from the host store for workflows that must
// coordinate an existing host record with an external resource lifecycle.
func (s *Service) Get(id string) (Host, error) {
	if s == nil || s.store == nil || !validID(id) {
		return Host{}, ErrInvalidHost
	}
	host, err := s.store.Get(id)
	if errors.Is(err, sql.ErrNoRows) {
		return Host{}, ErrHostNotFound
	}
	return host, err
}

// DeleteIfPresent is idempotent for recovery after a VM executor completed
// but the Panel process stopped before settling the VM task.
func (s *Service) DeleteIfPresent(ctx context.Context, id string) error {
	if s == nil || s.store == nil || !validID(id) {
		return ErrInvalidHost
	}
	if _, err := s.Get(id); errors.Is(err, ErrHostNotFound) {
		return nil
	} else if err != nil {
		return err
	}
	return s.store.Delete(ctx, id)
}

func normalize(host *Host, create bool) error {
	host.ID = strings.TrimSpace(host.ID)
	host.Name = strings.TrimSpace(host.Name)
	host.Address = strings.TrimSpace(host.Address)
	host.ConnectionMode = strings.ToLower(strings.TrimSpace(host.ConnectionMode))
	host.OS = strings.ToLower(strings.TrimSpace(host.OS))
	host.Environment = strings.ToLower(strings.TrimSpace(host.Environment))
	host.MonitorType = strings.ToLower(strings.TrimSpace(host.MonitorType))
	host.CredentialID = strings.TrimSpace(host.CredentialID)
	if !validID(host.ID) || host.Name == "" || len(host.Name) > 255 || host.Address == "" || len(host.Address) > 255 {
		return ErrInvalidHost
	}
	if host.ConnectionMode != "direct" && host.ConnectionMode != "agent" {
		return ErrInvalidHost
	}
	if host.SSHPort == 0 {
		host.SSHPort = 22
	}
	if host.RDPPort == 0 {
		host.RDPPort = 3389
	}
	if host.SSHPort < 1 || host.SSHPort > 65535 || host.RDPPort < 1 || host.RDPPort > 65535 {
		return ErrInvalidHost
	}
	if host.OS == "" {
		host.OS = "unknown"
	}
	if host.Environment == "" {
		host.Environment = "physical"
	}
	if host.MonitorType == "" {
		host.MonitorType = "auto"
	}
	if host.ConnectionMode == "direct" && host.CredentialID == "" {
		return fmt.Errorf("%w: direct hosts require a credential reference", ErrInvalidHost)
	}
	if create {
		host.Enabled = true
	}
	return nil
}

func validID(value string) bool {
	if value == "" || len(value) > 128 {
		return false
	}
	for _, item := range value {
		if !(item >= 'a' && item <= 'z' || item >= 'A' && item <= 'Z' || item >= '0' && item <= '9' || item == '-' || item == '_' || item == '.') {
			return false
		}
	}
	return true
}
