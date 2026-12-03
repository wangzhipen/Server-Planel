package auth

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"strings"
	"time"

	"golang.org/x/crypto/scrypt"
)

// ErrLastAdmin is returned when an operation would remove the final active admin.
var ErrLastAdmin = errors.New("cannot remove the last active admin")

// ErrUserNotFound is returned when a user id does not exist or is deleted.
var ErrUserNotFound = errors.New("user not found")

// ErrUnavailable is returned when the store does not support user management.
var ErrUnavailable = errors.New("user management unavailable")

// ErrInvalidUserInput marks caller mistakes (missing fields, unknown role) so
// handlers can answer 400 with the reason instead of a generic 500.
var ErrInvalidUserInput = errors.New("invalid user input")

// ManagedUser is the browser-safe user projection: no password material.
type ManagedUser struct {
	ID          string `json:"id"`
	Username    string `json:"username"`
	Role        string `json:"role"`
	Status      string `json:"status"`
	LastLoginAt string `json:"lastLoginAt,omitempty"`
	CreatedAt   string `json:"createdAt,omitempty"`
	// Account details filled by the PostgreSQL store.
	DisplayName        string   `json:"displayName"`
	Email              string   `json:"email"`
	Note               string   `json:"note"`
	MFAEnabled         bool     `json:"mfaEnabled"`
	MustChangePassword bool     `json:"mustChangePassword"`
	LockedUntil        string   `json:"lockedUntil,omitempty"`
	HostCount          int      `json:"hostCount"`
	GroupIDs           []string `json:"groupIds"`
	SessionCount       int      `json:"sessionCount"`
	// ExpiresAt is when a temporary account stops working (RFC 3339).
	ExpiresAt string `json:"expiresAt,omitempty"`
	// EmailVerified: the address was confirmed through its link.
	EmailVerified bool `json:"emailVerified"`
	// AuthSource is "oidc" or "ldap" for an account that signs in through
	// single sign-on or the directory, empty for a local account.
	AuthSource string `json:"authSource,omitempty"`
}

// userManager is implemented by the durable store. The in-memory store used by
// unit tests does not implement it; management then fails closed.
type userManager interface {
	listUsers(ctx context.Context) ([]ManagedUser, error)
	createUserManaged(ctx context.Context, username, password, role string) (ManagedUser, error)
	updateUser(ctx context.Context, id, role, status string) (ManagedUser, error)
	setPassword(ctx context.Context, id, password string) error
	resetAdminPassword(ctx context.Context, id, password, expiresAt string) (ManagedUser, error)
	softDeleteUser(ctx context.Context, id string) error
	countActiveAdmins(ctx context.Context) (int, error)
	grantHost(ctx context.Context, userID, hostID string) error
	revokeHost(ctx context.Context, userID, hostID string) error
	listUserHosts(ctx context.Context, userID string) ([]string, error)
	touchLogin(ctx context.Context, id string) error
}

// Manager exposes user management on the Service, failing closed when the
// underlying store does not support it.
func (s *Service) Manager() (userManager, error) {
	if s == nil {
		return nil, ErrUnavailable
	}
	manager, ok := s.store.(userManager)
	if !ok {
		return nil, ErrUnavailable
	}
	return manager, nil
}

func (s *Service) ListUsers(ctx context.Context) ([]ManagedUser, error) {
	m, err := s.Manager()
	if err != nil {
		return nil, err
	}
	users, err := m.listUsers(ctx)
	if err != nil {
		return nil, err
	}
	if store, idErr := s.identities(); idErr == nil {
		if sources, srcErr := store.identityProviders(ctx); srcErr == nil {
			for i := range users {
				users[i].AuthSource = sources[users[i].ID]
			}
		}
	}
	return users, nil
}

func (s *Service) CreateUser(ctx context.Context, username, password, role string) (ManagedUser, error) {
	m, err := s.Manager()
	if err != nil {
		return ManagedUser{}, err
	}
	return m.createUserManaged(ctx, username, password, role)
}

func (s *Service) UpdateUser(ctx context.Context, id, role, status string) (ManagedUser, error) {
	m, err := s.Manager()
	if err != nil {
		return ManagedUser{}, err
	}
	updated, err := m.updateUser(ctx, id, role, status)
	if err == nil && updated.Status != "active" && s.OnRevokeTokens != nil {
		s.OnRevokeTokens(ctx, id)
	}
	return updated, err
}

func (s *Service) SetPassword(ctx context.Context, id, password string) error {
	m, err := s.Manager()
	if err != nil {
		return err
	}
	return m.setPassword(ctx, id, password)
}

// ResetAdminPassword changes an existing active administrator credential for a
// short-lived local recovery flow. The durable store consumes the recovery
// marker on the first successful authentication.
func (s *Service) ResetAdminPassword(ctx context.Context, username, password string, expiresAt time.Time) (ManagedUser, error) {
	if strings.TrimSpace(username) == "" || password == "" || !expiresAt.After(time.Now().UTC()) {
		return ManagedUser{}, ErrUserNotFound
	}
	m, err := s.Manager()
	if err != nil {
		return ManagedUser{}, err
	}
	user, err := s.store.UserByUsername(ctx, username)
	if err != nil || user.Role != "admin" || !user.Enabled {
		return ManagedUser{}, ErrUserNotFound
	}
	return m.resetAdminPassword(ctx, user.ID, password, expiresAt.UTC().Format(time.RFC3339Nano))
}

func (s *Service) SoftDeleteUser(ctx context.Context, id string) error {
	m, err := s.Manager()
	if err != nil {
		return err
	}
	if err := m.softDeleteUser(ctx, id); err != nil {
		return err
	}
	// Deleting lets the person start afresh: their next single sign-on
	// makes a new account (when automatic creation is on). Disabling the
	// account is how to keep them out.
	if store, idErr := s.identities(); idErr == nil {
		_ = store.unlinkUser(ctx, id)
	}
	if s.OnRevokeTokens != nil {
		s.OnRevokeTokens(ctx, id)
	}
	return nil
}

func (s *Service) GrantHost(ctx context.Context, userID, hostID string) error {
	m, err := s.Manager()
	if err != nil {
		return err
	}
	return m.grantHost(ctx, userID, hostID)
}

func (s *Service) RevokeHost(ctx context.Context, userID, hostID string) error {
	m, err := s.Manager()
	if err != nil {
		return err
	}
	return m.revokeHost(ctx, userID, hostID)
}

func (s *Service) ListUserHosts(ctx context.Context, userID string) ([]string, error) {
	m, err := s.Manager()
	if err != nil {
		return nil, err
	}
	return m.listUserHosts(ctx, userID)
}

// CheckPassword verifies a plaintext password for a username without creating a
// session; used for self password changes.
func (s *Service) CheckPassword(ctx context.Context, username, password string) error {
	if _, err := s.store.Authenticate(ctx, username, password); err != nil {
		return ErrUnauthorized
	}
	return nil
}

func hashPassword(password string) (salt, hash string, err error) {
	saltBytes := make([]byte, 16)
	if _, err = rand.Read(saltBytes); err != nil {
		return "", "", err
	}
	derived, err := scrypt.Key([]byte(password), saltBytes, 16384, 8, 1, 64)
	if err != nil {
		return "", "", err
	}
	return base64.StdEncoding.EncodeToString(saltBytes), base64.StdEncoding.EncodeToString(derived), nil
}

func nowISO() string { return time.Now().UTC().Format(time.RFC3339Nano) }
