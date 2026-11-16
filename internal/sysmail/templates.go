package sysmail

import (
	"fmt"
	"html"
	"strings"
	"time"
)

// Templates. Each has a Chinese and an English text; the recipient's
// interface language picks one.
const (
	TemplateTest         = "test"
	TemplateEmailVerify  = "email-verify"
	TemplateEmailChanged = "email-changed"
	// TemplatePasswordReset carries the reset link (account plan A4).
	TemplatePasswordReset = "password-reset"
	// TemplatePasswordWasReset tells the owner a reset went through.
	TemplatePasswordWasReset = "password-was-reset"
	// TemplateInvite carries an invitation link (account plan A3).
	TemplateInvite = "invite"
)

// roleName is the role as an invitation mail names it.
func roleName(role string, en bool) string {
	names := map[string][2]string{"admin": {"管理员", "administrator"}, "member": {"成员", "member"}, "readonly": {"只读成员", "read-only member"}}
	name, ok := names[role]
	if !ok {
		return role
	}
	if en {
		return name[1]
	}
	return name[0]
}

// Data fills a template. Every value is escaped in the HTML part.
type Data struct {
	Username string
	// Link is the one action in the mail (https or http only).
	Link string
	// NewEmail is the address an account changed to, already masked.
	NewEmail string
	// Address is where a request came from (an IP), shown as is.
	Address string
	// Role is the account role an invitation gives; Expires is when its
	// link stops working.
	Role    string
	Expires time.Time
}

type text struct {
	subject   string
	greeting  string
	lines     []string
	button    string
	afterLink []string
}

// Language picks "en" for English interfaces, "zh" otherwise.
func Language(value string) string {
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(value)), "en") {
		return "en"
	}
	return "zh"
}

func content(template, language string, data Data, now time.Time) (text, error) {
	en := Language(language) == "en"
	stamp := now.UTC().Format("2006-01-02 15:04 UTC")
	switch template {
	case TemplateTest:
		if en {
			return text{subject: "Server Panel system mail test", lines: []string{"This is a test message. Receiving it means system mail is set up, so the panel can send account verification links and security notices."}}, nil
		}
		return text{subject: "Server Panel 系统邮件测试", lines: []string{"这是一封测试邮件。收到它说明系统邮件设置正确，面板可以发送账号验证链接和安全通知。"}}, nil
	case TemplateEmailVerify:
		if en {
			return text{subject: "Verify your email", greeting: "Hello " + data.Username + ",", lines: []string{"You are changing the email of your Server Panel account to this address. Use the button below within 24 hours to verify it. The link works once."}, button: "Verify email", afterLink: []string{"If this wasn't you, ignore this message and the address stays unchanged."}}, nil
		}
		return text{subject: "验证你的邮箱", greeting: data.Username + "，你好：", lines: []string{"你正在把 Server Panel 账号的邮箱改为这个地址。请在 24 小时内点击下面的按钮完成验证，链接只能使用一次。"}, button: "验证邮箱", afterLink: []string{"如果不是你本人操作，忽略这封邮件即可，邮箱不会被修改。"}}, nil
	case TemplateEmailChanged:
		if en {
			return text{subject: "Your account email was changed", greeting: "Hello " + data.Username + ",", lines: []string{fmt.Sprintf("The email of your Server Panel account was changed to %s at %s.", data.NewEmail, stamp), "If this wasn't you, sign in and change your password now, and tell your administrator."}}, nil
		}
		return text{subject: "你的账号邮箱已修改", greeting: data.Username + "，你好：", lines: []string{fmt.Sprintf("你的 Server Panel 账号邮箱已在 %s 改为 %s。", stamp, data.NewEmail), "如果不是你本人操作，请立即登录面板修改密码，并告知管理员。"}}, nil
	case TemplatePasswordReset:
		if en {
			return text{subject: "Reset your password", greeting: "Hello " + data.Username + ",", lines: []string{fmt.Sprintf("Someone asked to reset the password of your Server Panel account (from %s at %s). Use the button below within 15 minutes to choose a new one. The link works once.", data.Address, stamp)}, button: "Reset password", afterLink: []string{"If this wasn't you, ignore this message: your password stays as it is. If two-factor authentication is on, the reset also needs your authenticator or a recovery code."}}, nil
		}
		return text{subject: "重置你的密码", greeting: data.Username + "，你好：", lines: []string{fmt.Sprintf("有人申请重置你的 Server Panel 账号密码（来源 %s，时间 %s）。请在 15 分钟内点击下面的按钮设置新密码，链接只能使用一次。", data.Address, stamp)}, button: "重置密码", afterLink: []string{"如果不是你本人操作，忽略这封邮件即可，密码不会改变。开启了两步验证的账号，重置时还需要验证码或恢复码。"}}, nil
	case TemplatePasswordWasReset:
		if en {
			return text{subject: "Your password was reset", greeting: "Hello " + data.Username + ",", lines: []string{fmt.Sprintf("The password of your Server Panel account was reset through an email link at %s (from %s). Every signed-in device was signed out.", stamp, data.Address), "If this wasn't you, contact your administrator at once."}}, nil
		}
		return text{subject: "你的密码已重置", greeting: data.Username + "，你好：", lines: []string{fmt.Sprintf("你的 Server Panel 账号密码已在 %s 通过邮件链接重置（来源 %s），所有已登录的设备都已退出。", stamp, data.Address), "如果不是你本人操作，请立即联系管理员。"}}, nil
	case TemplateInvite:
		expires := data.Expires.UTC().Format("2006-01-02 15:04 UTC")
		if en {
			return text{subject: "You're invited to Server Panel", lines: []string{fmt.Sprintf("%s invited you to their Server Panel as a %s. Use the button below to choose a username and password. The link works once, until %s.", data.Username, roleName(data.Role, true), expires)}, button: "Accept invitation", afterLink: []string{"If you weren't expecting this, ignore the message and no account is made."}}, nil
		}
		return text{subject: "邀请你加入 Server Panel", lines: []string{fmt.Sprintf("%s 邀请你以「%s」身份加入 Server Panel。点击下面的按钮设置用户名和密码。链接只能使用一次，有效期到 %s。", data.Username, roleName(data.Role, false), expires)}, button: "接受邀请", afterLink: []string{"如果你没有在等这封邀请，忽略即可，不会创建账号。"}}, nil
	}
	return text{}, fmt.Errorf("%w: unknown template %q", ErrInvalid, template)
}

// Render returns the subject, plain text and HTML of a template.
func Render(template, language string, data Data, now time.Time) (string, string, string, error) {
	body, err := content(template, language, data, now)
	if err != nil {
		return "", "", "", err
	}
	if body.button != "" && !(strings.HasPrefix(data.Link, "https://") || strings.HasPrefix(data.Link, "http://")) {
		return "", "", "", fmt.Errorf("%w: %s needs a web link", ErrInvalid, template)
	}
	en := Language(language) == "en"
	footer := "这封邮件由 Server Panel 自动发送，请勿直接回复。"
	if en {
		footer = "Sent automatically by Server Panel. Please don't reply."
	}

	var plain strings.Builder
	if body.greeting != "" {
		plain.WriteString(body.greeting + "\n\n")
	}
	for _, line := range body.lines {
		plain.WriteString(line + "\n\n")
	}
	if body.button != "" {
		plain.WriteString(body.button + ": " + data.Link + "\n\n")
	}
	for _, line := range body.afterLink {
		plain.WriteString(line + "\n\n")
	}
	plain.WriteString("—— " + footer + "\n")

	esc := html.EscapeString
	paragraph := func(value string) string {
		return `<p style="margin:0 0 14px;font-size:14.5px;line-height:1.75;color:#1f2a33">` + esc(value) + `</p>`
	}
	var page strings.Builder
	page.WriteString(`<!doctype html><html><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>` + esc(body.subject) + `</title></head>`)
	page.WriteString(`<body style="margin:0;padding:0;background:#f3f1ec;font-family:-apple-system,'PingFang SC','Microsoft YaHei','Segoe UI',Arial,sans-serif;color:#1f2a33">`)
	page.WriteString(`<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="background:#f3f1ec;padding:28px 12px"><tr><td align="center">`)
	page.WriteString(`<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="max-width:560px;background:#ffffff;border-radius:14px;border:1px solid #e4e0d6">`)
	page.WriteString(`<tr><td style="padding:24px 28px 6px"><div style="font-size:12px;letter-spacing:.08em;color:#7c786e">SERVER PANEL</div><div style="font-size:19px;font-weight:700;line-height:1.4;margin-top:6px;color:#2b2a26">` + esc(body.subject) + `</div></td></tr>`)
	page.WriteString(`<tr><td style="padding:14px 28px 0">`)
	if body.greeting != "" {
		page.WriteString(paragraph(body.greeting))
	}
	for _, line := range body.lines {
		page.WriteString(paragraph(line))
	}
	if body.button != "" {
		page.WriteString(`<p style="margin:6px 0 18px"><a href="` + esc(data.Link) + `" style="display:inline-block;background:#5b7f6a;color:#ffffff;text-decoration:none;font-size:14px;font-weight:600;padding:11px 24px;border-radius:8px">` + esc(body.button) + `</a></p>`)
		hint := "按钮打不开时，把这个地址复制到浏览器："
		if en {
			hint = "If the button doesn't work, copy this address into your browser:"
		}
		page.WriteString(`<p style="margin:0 0 16px;font-size:12.5px;line-height:1.6;color:#7c786e">` + esc(hint) + `<br><span style="word-break:break-all;color:#2e6fb7">` + esc(data.Link) + `</span></p>`)
	}
	for _, line := range body.afterLink {
		page.WriteString(paragraph(line))
	}
	page.WriteString(`</td></tr>`)
	page.WriteString(`<tr><td style="padding:6px 28px 22px"><div style="border-top:1px solid #eeebe4;padding-top:14px;font-size:12px;line-height:1.7;color:#8a857a">` + esc(footer) + `</div></td></tr>`)
	page.WriteString(`</table></td></tr></table></body></html>`)
	return body.subject, plain.String(), page.String(), nil
}
