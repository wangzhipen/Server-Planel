package api

import (
	"context"
	"sort"
	"sync"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/auth"
	"github.com/dapenginfo/server-panel-v4/internal/secnotice"
	"github.com/dapenginfo/server-panel-v4/internal/sysmail"
)

type noticeMail struct {
	mu     sync.Mutex
	events []string
}

func (m *noticeMail) Send(_ context.Context, item sysmail.Mail) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.events = append(m.events, item.Data.Event+":"+item.Data.Detail)
	return nil
}

type noticeBook struct{}

func (noticeBook) VerifiedEmail(context.Context, string) (string, string, bool) {
	return "owner@example.com", "en", true
}

func TestAccountChangesTellTheOwner(t *testing.T) {
	ctx := context.Background()
	mail := &noticeMail{}
	notices := &secnotice.Notifier{Mail: mail, Accounts: noticeBook{}}
	active := auth.ManagedUser{ID: "u1", Username: "bob", Role: "member", Status: "active"}
	notifyAccountChange(ctx, notices, active, active, "admin")
	notifyAccountChange(ctx, notices, active, auth.ManagedUser{ID: "u1", Username: "bob", Role: "admin", Status: "disabled"}, "admin")
	// Enabling again, or a change whose before is unknown, says nothing.
	notifyAccountChange(ctx, notices, auth.ManagedUser{ID: "u1", Role: "member", Status: "disabled"}, active, "admin")
	notifyAccountChange(ctx, notices, auth.ManagedUser{}, active, "admin")
	notifyAccountChange(ctx, nil, active, auth.ManagedUser{ID: "u1", Status: "disabled"}, "admin")
	notices.Wait()
	sort.Strings(mail.events)
	if len(mail.events) != 2 || mail.events[0] != "account-disabled:admin" || mail.events[1] != "role-changed:member → admin" {
		t.Fatalf("events: %v", mail.events)
	}
}
