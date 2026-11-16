package secnotice

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/auth"
	"github.com/dapenginfo/server-panel-v4/internal/sysmail"
)

type sent struct {
	mu    sync.Mutex
	mails []sysmail.Mail
	err   error
}

func (s *sent) Send(_ context.Context, item sysmail.Mail) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.mails = append(s.mails, item)
	return s.err
}

type book map[string]string

func (b book) VerifiedEmail(_ context.Context, userID string) (string, string, bool) {
	to, ok := b[userID]
	return to, "en", ok
}
func (b book) Profile(_ context.Context, userID string) (auth.Profile, error) {
	if userID == "u2" {
		return auth.Profile{}, errors.New("gone")
	}
	return auth.Profile{ID: userID, Username: "looked-up"}, nil
}

func TestNotifierSendsOnlyToVerifiedAddresses(t *testing.T) {
	mail := &sent{}
	n := &Notifier{Mail: mail, Accounts: book{"u1": "u1@example.com", "u2": "u2@example.com"}}
	ctx, cancel := context.WithCancel(context.Background())
	n.Notify(ctx, "u1", "alice", sysmail.EventPasswordChanged, "192.0.2.1", "")
	cancel() // the request ending does not stop the notice
	n.Notify(context.Background(), "nobody", "bob", sysmail.EventNewSignIn, "", "")
	n.Notify(context.Background(), "u1", "", sysmail.EventMFAReset, "", "admin")
	n.Notify(context.Background(), "u2", "", sysmail.EventAccountDisabled, "", "admin")
	n.Notify(context.Background(), "", "x", sysmail.EventNewSignIn, "", "")
	n.Wait()
	if len(mail.mails) != 3 {
		t.Fatalf("mails: %+v", mail.mails)
	}
	byUser := map[string]sysmail.Mail{}
	for _, m := range mail.mails {
		byUser[m.Data.Event] = m
	}
	if m := byUser[sysmail.EventPasswordChanged]; m.To != "u1@example.com" || m.Data.Username != "alice" || m.Data.Address != "192.0.2.1" || m.Template != sysmail.TemplateSecurityNotice || m.Language != "en" {
		t.Fatalf("password notice: %+v", m)
	}
	if m := byUser[sysmail.EventMFAReset]; m.Data.Username != "looked-up" || m.Data.Detail != "admin" {
		t.Fatalf("an unnamed owner was not looked up: %+v", m)
	}
	if m := byUser[sysmail.EventAccountDisabled]; m.To != "u2@example.com" || m.Data.Username != "" {
		t.Fatalf("a failed lookup still sends: %+v", m)
	}
}

func TestNotifierWithoutMailSendsNothing(t *testing.T) {
	var none *Notifier
	none.Notify(context.Background(), "u1", "a", sysmail.EventNewSignIn, "", "")
	none.Wait()
	empty := New(nil, nil)
	empty.Notify(context.Background(), "u1", "a", sysmail.EventNewSignIn, "", "")
	empty.Wait()
	failing := &Notifier{Mail: &sent{err: sysmail.ErrNotConfigured}, Accounts: book{"u1": "u1@example.com"}}
	failing.Notify(context.Background(), "u1", "a", sysmail.EventNewSignIn, "", "")
	failing.Wait() // a failed send is only in the mail audit trail
}
