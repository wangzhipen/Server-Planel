package auth

import (
	"context"
	"errors"
	"testing"
	"time"
)

type expiryStore struct {
	Store
	accountStore
	role string
	got  *UserProfileUpdate
}

func (s *expiryStore) accountFlags(context.Context, string) (accountFlags, error) {
	return accountFlags{Role: s.role}, nil
}

func (s *expiryStore) updateProfile(_ context.Context, _ string, update UserProfileUpdate) error {
	s.got = &update
	return nil
}

func TestTemporaryAccountExpiryIsChecked(t *testing.T) {
	ctx := context.Background()
	text := func(value string) *string { return &value }
	member := &expiryStore{role: "member"}
	service := NewService(member, time.Hour)
	future := time.Now().Add(48 * time.Hour).In(time.FixedZone("CST", 8*3600)).Format(time.RFC3339)
	if err := service.UpdateProfile(ctx, "u1", UserProfileUpdate{ExpiresAt: text(future)}); err != nil {
		t.Fatal(err)
	}
	if at, err := time.Parse(time.RFC3339, *member.got.ExpiresAt); err != nil || at.Location() != time.UTC {
		t.Fatalf("stored %q, want UTC", *member.got.ExpiresAt)
	}
	if err := service.UpdateProfile(ctx, "u1", UserProfileUpdate{ExpiresAt: text("")}); err != nil || *member.got.ExpiresAt != "" {
		t.Fatalf("clearing: %v %q", err, *member.got.ExpiresAt)
	}
	for _, bad := range []string{"tomorrow", time.Now().Add(-time.Minute).Format(time.RFC3339)} {
		if err := service.UpdateProfile(ctx, "u1", UserProfileUpdate{ExpiresAt: text(bad)}); !errors.Is(err, ErrInvalidUserInput) {
			t.Errorf("%q: %v", bad, err)
		}
	}
	admin := NewService(&expiryStore{role: "admin"}, time.Hour)
	if err := admin.UpdateProfile(ctx, "u1", UserProfileUpdate{ExpiresAt: text(future)}); !errors.Is(err, ErrInvalidUserInput) {
		t.Fatalf("administrator made temporary: %v", err)
	}
	// Without the field the expiry is left alone.
	if err := service.UpdateProfile(ctx, "u1", UserProfileUpdate{Note: text("x")}); err != nil || member.got.ExpiresAt != nil {
		t.Fatalf("untouched expiry: %v %v", err, member.got.ExpiresAt)
	}
}
