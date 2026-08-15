package auth

import (
	"context"
	"testing"
	"time"
)

func TestLoginCreatesServerSessionAndLogoutRevokesIt(t *testing.T) {
	store := NewMemoryStore()
	store.AddUser(User{ID: "u-admin", Username: "admin", Role: "admin", Password: "correct-password", Enabled: true})
	service := NewService(store, time.Hour)

	session, user, err := service.Login(context.Background(), "admin", "correct-password")
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	if user.Username != "admin" || session.Token == "" {
		t.Fatalf("unexpected login result: %#v %#v", user, session)
	}
	if _, err := service.CurrentUser(context.Background(), session.Token); err != nil {
		t.Fatalf("session should resolve: %v", err)
	}
	if err := service.Logout(context.Background(), session.Token); err != nil {
		t.Fatalf("logout: %v", err)
	}
	if _, err := service.CurrentUser(context.Background(), session.Token); err == nil {
		t.Fatal("revoked session must not authenticate")
	}
}
