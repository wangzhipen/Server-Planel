package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

// Invitations (account plan A3). Accounts are made by invitation only: an
// administrator names the email, the role and the hosts, and the panel
// makes a link (mailed, or copied by hand when there is no system mail).
// The person opening it picks a username and password; the address counts
// as verified, since the link reached it. A link works once, for 1–7 days
// (48 hours by default), can be revoked, and its token is stored as a hash.

const (
	InviteDefaultDays = 2
	InviteMaxDays     = 7
	inviteMaxHosts    = 200
)

// ErrInviteToken: the link is unknown, used, revoked or expired.
var ErrInviteToken = errors.New("邀请链接无效、已过期或已被使用")

// Invite is one invitation as administrators see it.
type Invite struct {
	ID          string    `json:"id"`
	Email       string    `json:"email"`
	Role        string    `json:"role"`
	Level       string    `json:"level"`
	HostIDs     []string  `json:"hostIds"`
	CreatedBy   string    `json:"createdBy"`
	CreatedAt   time.Time `json:"createdAt"`
	ExpiresAt   time.Time `json:"expiresAt"`
	UsedAt      time.Time `json:"usedAt,omitzero"`
	UsedBy      string    `json:"usedBy,omitempty"`
	RevokedAt   time.Time `json:"revokedAt,omitzero"`
	Status      string    `json:"status"`
	CreatorName string    `json:"createdByName,omitempty"`
}

// InviteInput is what an administrator fills in.
type InviteInput struct {
	Email   string
	Role    string
	Level   string
	HostIDs []string
	Days    int
}

// inviteStore is the durable part; stores without it fail closed.
type inviteStore interface {
	createInvite(ctx context.Context, invite Invite, tokenHash string) error
	listInvites(ctx context.Context) ([]Invite, error)
	revokeInvite(ctx context.Context, id string, now time.Time) (bool, error)
	inviteByToken(ctx context.Context, tokenHash string, now time.Time) (Invite, error)
	claimInvite(ctx context.Context, tokenHash string, now time.Time) (Invite, error)
	releaseInvite(ctx context.Context, id string) error
	finishInvite(ctx context.Context, id, userID string) error
	markEmailVerified(ctx context.Context, userID, email string, now time.Time) error
}

func (s *Service) invites() (inviteStore, error) {
	if s == nil {
		return nil, ErrUnavailable
	}
	store, ok := s.store.(inviteStore)
	if !ok {
		return nil, ErrUnavailable
	}
	return store, nil
}

func inviteTokenHash(token string) string {
	sum := sha256.Sum256([]byte("invite:" + token))
	return hex.EncodeToString(sum[:])
}

func randomID(prefix string, size int) (string, error) {
	raw := make([]byte, size)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return prefix + base64.RawURLEncoding.EncodeToString(raw), nil
}

// inviteStatus is pending, used, revoked or expired.
func inviteStatus(invite Invite, now time.Time) string {
	switch {
	case !invite.UsedAt.IsZero():
		return "used"
	case !invite.RevokedAt.IsZero():
		return "revoked"
	case !invite.ExpiresAt.After(now):
		return "expired"
	}
	return "pending"
}

// CreateInvite records an invitation and returns it with the raw token for
// the link (never stored).
func (s *Service) CreateInvite(ctx context.Context, actorID string, input InviteInput) (Invite, string, error) {
	store, err := s.invites()
	if err != nil {
		return Invite{}, "", err
	}
	email, err := cleanProfileField(&input.Email, 254, true)
	if err != nil {
		return Invite{}, "", err
	}
	if *email == "" {
		return Invite{}, "", fmt.Errorf("%w: email address required", ErrInvalidUserInput)
	}
	if !validRole(input.Role) || input.Role == RoleUser {
		return Invite{}, "", fmt.Errorf("%w: unknown role", ErrInvalidUserInput)
	}
	if input.Days == 0 {
		input.Days = InviteDefaultDays
	}
	if input.Days < 1 || input.Days > InviteMaxDays {
		return Invite{}, "", fmt.Errorf("%w: a link lasts 1 to %d days", ErrInvalidUserInput, InviteMaxDays)
	}
	hostIDs := []string{}
	level := ""
	if input.Role != RoleAdmin {
		level = input.Level
		if level == "" {
			level = "operate"
		}
		if input.Role == RoleReadOnly || input.Role == RoleAuditor {
			level = "view"
		}
		if !grantLevels[level] {
			return Invite{}, "", fmt.Errorf("%w: unknown access level", ErrInvalidUserInput)
		}
		seen := map[string]bool{}
		for _, id := range input.HostIDs {
			if id = strings.TrimSpace(id); id != "" && !seen[id] {
				seen[id] = true
				hostIDs = append(hostIDs, id)
			}
		}
		if len(hostIDs) > inviteMaxHosts {
			return Invite{}, "", fmt.Errorf("%w: at most %d hosts", ErrInvalidUserInput, inviteMaxHosts)
		}
	}
	if emails, err := s.emails(); err == nil {
		if taken, err := emails.emailTaken(ctx, *email, ""); err != nil {
			return Invite{}, "", err
		} else if taken {
			return Invite{}, "", ErrEmailTaken
		}
	}
	id, err := randomID("inv_", 9)
	if err != nil {
		return Invite{}, "", err
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return Invite{}, "", err
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	now := s.now().UTC()
	invite := Invite{ID: id, Email: *email, Role: input.Role, Level: level, HostIDs: hostIDs, CreatedBy: actorID, CreatedAt: now, ExpiresAt: now.Add(time.Duration(input.Days) * 24 * time.Hour)}
	if err := store.createInvite(ctx, invite, inviteTokenHash(token)); err != nil {
		return Invite{}, "", err
	}
	invite.Status = "pending"
	return invite, token, nil
}

// ListInvites returns every invitation, newest first, with its status.
func (s *Service) ListInvites(ctx context.Context) ([]Invite, error) {
	store, err := s.invites()
	if err != nil {
		return nil, err
	}
	items, err := store.listInvites(ctx)
	if err != nil {
		return nil, err
	}
	now := s.now()
	for i := range items {
		items[i].Status = inviteStatus(items[i], now)
		if items[i].HostIDs == nil {
			items[i].HostIDs = []string{}
		}
	}
	return items, nil
}

// RevokeInvite stops a pending link.
func (s *Service) RevokeInvite(ctx context.Context, id string) error {
	store, err := s.invites()
	if err != nil {
		return err
	}
	revoked, err := store.revokeInvite(ctx, id, s.now())
	if err != nil {
		return err
	}
	if !revoked {
		return ErrInviteToken
	}
	return nil
}

// inviteUsername is the shape an invited person may pick: 3-32 letters,
// digits, dots, dashes and underscores, starting with a letter or digit.
var inviteUsername = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{2,31}$`)

func cleanInviteToken(token string) (string, bool) {
	token = strings.TrimSpace(token)
	return token, token != "" && len(token) <= 128
}

// InviteInfo checks a link without using it, for the invitation page.
func (s *Service) InviteInfo(ctx context.Context, token string) (Invite, error) {
	store, err := s.invites()
	if err != nil {
		return Invite{}, err
	}
	token, ok := cleanInviteToken(token)
	if !ok {
		return Invite{}, ErrInviteToken
	}
	invite, err := store.inviteByToken(ctx, inviteTokenHash(token), s.now())
	if err != nil {
		return Invite{}, err
	}
	invite.Status = "pending"
	return invite, nil
}

// AcceptInvite makes the account: the username and password follow the
// usual rules, the address is verified, the hosts are granted, and the
// link is used up. The link is claimed first, so two submits cannot both
// make an account; a refused account gives the link back.
func (s *Service) AcceptInvite(ctx context.Context, token, username, password string) (ManagedUser, Invite, error) {
	store, err := s.invites()
	if err != nil {
		return ManagedUser{}, Invite{}, err
	}
	token, ok := cleanInviteToken(token)
	if !ok {
		return ManagedUser{}, Invite{}, ErrInviteToken
	}
	username = strings.TrimSpace(username)
	if !inviteUsername.MatchString(username) {
		return ManagedUser{}, Invite{}, fmt.Errorf("%w: username must be 3 to 32 letters, digits, dots, dashes or underscores", ErrInvalidUserInput)
	}
	if err := s.Policy(ctx).CheckPassword(password); err != nil {
		return ManagedUser{}, Invite{}, err
	}
	invite, err := store.claimInvite(ctx, inviteTokenHash(token), s.now())
	if err != nil {
		return ManagedUser{}, Invite{}, err
	}
	user, err := s.CreateUserWith(ctx, username, password, invite.Role, false, UserProfileUpdate{})
	if err != nil && user.ID != "" {
		// The account exists although a later step failed: the link is spent.
		_ = store.finishInvite(ctx, invite.ID, user.ID)
		return user, invite, err
	}
	if err != nil {
		_ = store.releaseInvite(ctx, invite.ID)
		return ManagedUser{}, Invite{}, err
	}
	if err := store.markEmailVerified(ctx, user.ID, invite.Email, s.now()); err != nil {
		_ = store.finishInvite(ctx, invite.ID, user.ID)
		return user, invite, err
	}
	for _, hostID := range invite.HostIDs {
		// A host removed since the invitation is simply skipped.
		_, _ = s.SetHostGrant(ctx, user.ID, hostID, invite.Level, "")
	}
	if err := store.finishInvite(ctx, invite.ID, user.ID); err != nil {
		return user, invite, err
	}
	invite.Status = "used"
	return user, invite, nil
}
