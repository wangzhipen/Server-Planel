// Package secnotice mails an account's owner about security events on it
// (account plan A5): a sign-in from a new device, a password change or
// reset, two-factor turned off, a recovery code used, an API token made,
// the account disabled or its role changed. Notices go only to a verified
// address, cannot be turned off, and never hold up the request that caused
// them: they are sent in the background and their outcome is in the
// system mail audit trail.
package secnotice

import (
	"context"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/auth"
	"github.com/dapenginfo/server-panel-v4/internal/sysmail"
)

// Sender is the system mailer.
type Sender interface {
	Send(ctx context.Context, item sysmail.Mail) error
}

// Recipients looks up an account's verified address and mail language.
type Recipients interface {
	VerifiedEmail(ctx context.Context, userID string) (string, string, bool)
}

// profiler names an account when the caller only knows its ID.
type profiler interface {
	Profile(ctx context.Context, userID string) (auth.Profile, error)
}

// Notifier sends security notices. A nil Notifier, or one without a mailer
// or address book, sends nothing.
type Notifier struct {
	Mail     Sender
	Accounts Recipients
	// Timeout bounds one background send (30 seconds when zero).
	Timeout time.Duration
	wg      sync.WaitGroup
}

// New returns a notifier over the system mailer and the account service.
func New(mail *sysmail.Mailer, accounts *auth.Service) *Notifier {
	n := &Notifier{}
	if mail != nil {
		n.Mail = mail
	}
	if accounts != nil {
		n.Accounts = accounts
	}
	return n
}

// Notify sends one notice in the background. username greets the owner
// (looked up when empty); address is where the event came from (may be empty); detail adds what
// the event was about (a device, a token name, a role).
func (n *Notifier) Notify(ctx context.Context, userID, username, event, address, detail string) {
	if n == nil || n.Mail == nil || n.Accounts == nil || userID == "" {
		return
	}
	timeout := n.Timeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	background := context.WithoutCancel(ctx)
	n.wg.Add(1)
	go func() {
		defer n.wg.Done()
		sendCtx, cancel := context.WithTimeout(background, timeout)
		defer cancel()
		to, language, ok := n.Accounts.VerifiedEmail(sendCtx, userID)
		if !ok {
			return
		}
		if profiles, can := n.Accounts.(profiler); username == "" && can {
			if profile, err := profiles.Profile(sendCtx, userID); err == nil {
				username = profile.Username
			}
		}
		_ = n.Mail.Send(sendCtx, sysmail.Mail{To: to, Language: language, Template: sysmail.TemplateSecurityNotice, Data: sysmail.Data{Username: username, Event: event, Address: address, Detail: detail}})
	}()
}

// Wait blocks until every notice started so far was sent or gave up (for
// tests and shutdown).
func (n *Notifier) Wait() {
	if n != nil {
		n.wg.Wait()
	}
}
