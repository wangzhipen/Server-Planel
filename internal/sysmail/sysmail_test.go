package sysmail

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

type memorySettings map[string]string

func (m memorySettings) GetJSON(_ context.Context, key string, target any) (bool, error) {
	raw, ok := m[key]
	if !ok {
		return false, nil
	}
	return true, json.Unmarshal([]byte(raw), target)
}

func (m memorySettings) SetJSON(_ context.Context, key string, value any) error {
	raw, err := json.Marshal(value)
	m[key] = string(raw)
	return err
}

type sent struct{ channel, to, subject, plain, html string }

type recordingSender struct {
	mails []sent
	err   error
}

func (r *recordingSender) SendMailTo(_ context.Context, channel, to, subject, plain, html string) error {
	r.mails = append(r.mails, sent{channel, to, subject, plain, html})
	return r.err
}

func newMailer(t *testing.T) (*Mailer, *recordingSender, *[]Outcome) {
	t.Helper()
	sender := &recordingSender{}
	mailer := New(memorySettings{}, sender)
	outcomes := &[]Outcome{}
	mailer.Record = func(_ context.Context, outcome Outcome) { *outcomes = append(*outcomes, outcome) }
	if _, err := mailer.Save(context.Background(), Settings{ChannelID: "mail-1"}); err != nil {
		t.Fatal(err)
	}
	return mailer, sender, outcomes
}

func TestSendNeedsAChannel(t *testing.T) {
	mailer := New(memorySettings{}, &recordingSender{})
	err := mailer.Send(context.Background(), Mail{To: "a@example.com", Template: TemplateTest})
	if !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("unconfigured send: %v", err)
	}
	var nilMailer *Mailer
	if err := nilMailer.Send(context.Background(), Mail{To: "a@example.com", Template: TemplateTest}); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("nil mailer: %v", err)
	}
	if nilMailer.Configured(context.Background()) {
		t.Fatal("nil mailer reported configured")
	}
}

func TestSendPicksLanguageAndEscapes(t *testing.T) {
	mailer, sender, outcomes := newMailer(t)
	ctx := context.Background()
	link := "https://panel.example/verify-email?t=abc&x=1"
	if err := mailer.Send(ctx, Mail{To: "alice@example.com", Language: "en-US", Template: TemplateEmailVerify, Data: Data{Username: "<b>alice</b>", Link: link}}); err != nil {
		t.Fatal(err)
	}
	if err := mailer.Send(ctx, Mail{To: "bob@example.com", Language: "zh-CN", Template: TemplateEmailVerify, Data: Data{Username: "bob", Link: link}}); err != nil {
		t.Fatal(err)
	}
	english, chinese := sender.mails[0], sender.mails[1]
	if english.channel != "mail-1" || english.subject != "Verify your email" || chinese.subject != "验证你的邮箱" {
		t.Fatalf("subjects: %q %q", english.subject, chinese.subject)
	}
	if strings.Contains(english.html, "<b>alice</b>") || !strings.Contains(english.html, "&lt;b&gt;alice&lt;/b&gt;") {
		t.Fatal("user name not escaped in HTML")
	}
	if !strings.Contains(english.html, "t=abc&amp;x=1") || !strings.Contains(english.plain, link) {
		t.Fatal("link missing")
	}
	if len(*outcomes) != 2 || (*outcomes)[0].To != "a***@example.com" || (*outcomes)[0].Err != nil {
		t.Fatalf("outcomes: %+v", *outcomes)
	}
}

func TestTemplatesRefuseBadInput(t *testing.T) {
	now := time.Unix(0, 0)
	if _, _, _, err := Render("nope", "zh", Data{}, now); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unknown template: %v", err)
	}
	for _, link := range []string{"", "javascript:alert(1)", "ftp://x"} {
		if _, _, _, err := Render(TemplateEmailVerify, "zh", Data{Link: link}, now); !errors.Is(err, ErrInvalid) {
			t.Fatalf("link %q accepted: %v", link, err)
		}
	}
	mailer, sender, outcomes := newMailer(t)
	if err := mailer.Send(context.Background(), Mail{To: "not an address", Template: TemplateTest}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("bad recipient: %v", err)
	}
	if len(sender.mails) != 0 || len(*outcomes) != 1 || (*outcomes)[0].Err == nil {
		t.Fatalf("refused mail sent or not recorded: %d %+v", len(sender.mails), *outcomes)
	}
}

func TestRecipientRateLimit(t *testing.T) {
	mailer, sender, outcomes := newMailer(t)
	now := time.Date(2026, 11, 15, 8, 0, 0, 0, time.UTC)
	mailer.now = func() time.Time { return now }
	ctx := context.Background()
	for i := 0; i < burstMax; i++ {
		if err := mailer.Send(ctx, Mail{To: "Victim@example.com", Template: TemplateTest}); err != nil {
			t.Fatal(err)
		}
	}
	// Case does not open a new allowance.
	if err := mailer.Send(ctx, Mail{To: "victim@EXAMPLE.com", Template: TemplateTest}); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("sixth mail in ten minutes: %v", err)
	}
	if err := mailer.Send(ctx, Mail{To: "other@example.com", Template: TemplateTest}); err != nil {
		t.Fatalf("another address is limited too: %v", err)
	}
	now = now.Add(burstWindow)
	if err := mailer.Send(ctx, Mail{To: "victim@example.com", Template: TemplateTest}); err != nil {
		t.Fatalf("after the window: %v", err)
	}
	// The daily cap holds even when sends are spread out.
	for i := 0; i < dayMax; i++ {
		now = now.Add(burstWindow)
		_ = mailer.Send(ctx, Mail{To: "victim@example.com", Template: TemplateTest})
	}
	if err := mailer.Send(ctx, Mail{To: "victim@example.com", Template: TemplateTest}); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("daily cap: %v", err)
	}
	limited := 0
	for _, outcome := range *outcomes {
		if errors.Is(outcome.Err, ErrRateLimited) {
			limited++
		}
	}
	if limited < 2 || len(sender.mails)+limited != len(*outcomes) {
		t.Fatalf("refusals not recorded: sent=%d limited=%d outcomes=%d", len(sender.mails), limited, len(*outcomes))
	}
}

func TestSendFailureIsRecorded(t *testing.T) {
	mailer, sender, outcomes := newMailer(t)
	sender.err = errors.New("SMTP authentication failed")
	if err := mailer.Send(context.Background(), Mail{To: "a@example.com", Template: TemplateTest}); err == nil {
		t.Fatal("failure swallowed")
	}
	if len(*outcomes) != 1 || (*outcomes)[0].Err == nil || (*outcomes)[0].Template != TemplateTest {
		t.Fatalf("failure not recorded: %+v", *outcomes)
	}
}

func TestMask(t *testing.T) {
	for in, want := range map[string]string{"alice@example.com": "a***@example.com", "": "", "nobody": "***", "张三@例子.cn": "张***@例子.cn"} {
		if got := Mask(in); got != want {
			t.Errorf("Mask(%q)=%q want %q", in, got, want)
		}
	}
}

func TestPasswordResetMails(t *testing.T) {
	now := time.Date(2026, 11, 16, 8, 0, 0, 0, time.UTC)
	if _, _, _, err := Render(TemplatePasswordReset, "zh", Data{Username: "alice", Address: "192.0.2.1"}, now); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a reset mail without a link: %v", err)
	}
	if _, _, _, err := Render(TemplatePasswordReset, "zh", Data{Username: "alice", Link: "javascript:alert(1)"}, now); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a reset mail with a script link: %v", err)
	}
	subject, plain, page, err := Render(TemplatePasswordReset, "en-US", Data{Username: "<b>alice</b>", Link: "https://panel.example/reset-password?t=abc", Address: "192.0.2.1"}, now)
	if err != nil || subject != "Reset your password" || !strings.Contains(plain, "https://panel.example/reset-password?t=abc") || !strings.Contains(plain, "15 minutes") || !strings.Contains(plain, "192.0.2.1") {
		t.Fatalf("reset mail: %q %q %v", subject, plain, err)
	}
	if strings.Contains(page, "<b>alice</b>") {
		t.Fatal("the username is not escaped in the HTML part")
	}
	subject, plain, _, err = Render(TemplatePasswordWasReset, "zh", Data{Username: "alice", Address: "192.0.2.1"}, now)
	if err != nil || subject != "你的密码已重置" || !strings.Contains(plain, "所有已登录的设备都已退出") {
		t.Fatalf("notice: %q %q %v", subject, plain, err)
	}
}

func TestInviteMail(t *testing.T) {
	now := time.Date(2026, 11, 16, 8, 0, 0, 0, time.UTC)
	if _, _, _, err := Render(TemplateInvite, "zh", Data{Username: "admin", Role: "member"}, now); !errors.Is(err, ErrInvalid) {
		t.Fatalf("an invitation without a link: %v", err)
	}
	expires := now.Add(48 * time.Hour)
	subject, plain, page, err := Render(TemplateInvite, "en", Data{Username: "<i>admin</i>", Role: "readonly", Link: "https://panel.example/invite?t=abc", Expires: expires}, now)
	if err != nil || subject != "You're invited to Server Panel" || !strings.Contains(plain, "read-only member") || !strings.Contains(plain, "2026-11-18 08:00 UTC") || !strings.Contains(plain, "https://panel.example/invite?t=abc") {
		t.Fatalf("invite mail: %q %q %v", subject, plain, err)
	}
	if strings.Contains(page, "<i>admin</i>") {
		t.Fatal("the inviter's name is not escaped in the HTML part")
	}
	if _, plain, _, _ := Render(TemplateInvite, "zh", Data{Username: "admin", Role: "admin", Link: "https://p/invite?t=x", Expires: expires}, now); !strings.Contains(plain, "「管理员」") {
		t.Fatalf("zh invite: %q", plain)
	}
}

func TestSecurityNotices(t *testing.T) {
	now := time.Date(2026, 11, 16, 8, 0, 0, 0, time.UTC)
	if _, _, _, err := Render(TemplateSecurityNotice, "zh", Data{Username: "alice", Event: "made-up"}, now); !errors.Is(err, ErrInvalid) {
		t.Fatalf("an unknown event rendered: %v", err)
	}
	for event := range securityEvents {
		for _, language := range []string{"zh", "en"} {
			subject, plain, _, err := Render(TemplateSecurityNotice, language, Data{Username: "alice", Event: event, Address: "192.0.2.7", Detail: "x"}, now)
			if err != nil || subject == "" || !strings.Contains(plain, "192.0.2.7") || !strings.Contains(plain, "2026-11-16 08:00 UTC") {
				t.Fatalf("%s/%s: %q %q %v", event, language, subject, plain, err)
			}
		}
	}
	_, plain, page, _ := Render(TemplateSecurityNotice, "en", Data{Username: "<b>a</b>", Event: EventRecoveryCodeUsed, Detail: "2"}, now)
	if !strings.Contains(plain, "(2 left)") || strings.Contains(page, "<b>a</b>") || strings.Contains(plain, "from ") {
		t.Fatalf("recovery notice: %q", plain)
	}
	_, plain, _, _ = Render(TemplateSecurityNotice, "zh", Data{Username: "a", Event: EventAccountDisabled, Detail: "admin"}, now)
	if !strings.Contains(plain, "（操作人 admin）") || !strings.Contains(plain, "无法关闭") {
		t.Fatalf("disabled notice: %q", plain)
	}
}
