package notification

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"html"
	"mime"
	"regexp"
	"strings"
	"time"
)

// Mail carries the whole alert: a summary, the diagnosis (kind of fault,
// likely cause, what to do), the alert's own details and a link back to the
// panel, laid out for mail clients (tables and inline styles only), with a
// plain-text part for clients that show no HTML.

var mailLevels = map[string]struct{ label, color, soft string }{
	"critical": {"严重 Critical", "#c0392b", "#fdecea"},
	"error":    {"错误 Error", "#c0392b", "#fdecea"},
	"failed":   {"失败 Failed", "#c0392b", "#fdecea"},
	"warning":  {"警告 Warning", "#b9770e", "#fef5e7"},
	"resolved": {"已恢复 Resolved", "#1e8449", "#e9f7ef"},
	"success":  {"成功 Success", "#1e8449", "#e9f7ef"},
	"info":     {"通知 Info", "#2e86c1", "#eaf2fb"},
}

var (
	// "主机 Host: web01" — a label of up to a few words, then the value.
	mailField = regexp.MustCompile(`^([^:：\n]{1,40}?)\s*[:：]\s*(.+)$`)
	mailLink  = regexp.MustCompile(`(?m)^\s*打开处理 / Open:\s*(\S+)\s*$`)
	mailURL   = regexp.MustCompile(`https?://[^\s<>"']+`)
)

type mailContent struct {
	Fields [][2]string
	Lines  []string
	Link   string
}

// splitMailText separates "label: value" lines from free text and pulls out
// the hub's "Open:" link.
func splitMailText(text, link string) mailContent {
	content := mailContent{Link: link}
	if found := mailLink.FindStringSubmatch(text); found != nil {
		if content.Link == "" {
			content.Link = found[1]
		}
		text = mailLink.ReplaceAllString(text, "")
	}
	// Only a web address becomes the button.
	if !strings.HasPrefix(content.Link, "https://") && !strings.HasPrefix(content.Link, "http://") {
		content.Link = ""
	}
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if field := mailField.FindStringSubmatch(line); field != nil && !strings.Contains(field[1], "http") && len(content.Fields) < 24 {
			content.Fields = append(content.Fields, [2]string{strings.TrimSpace(field[1]), strings.TrimSpace(field[2])})
			continue
		}
		content.Lines = append(content.Lines, line)
	}
	return content
}

func mailLevel(level string) (string, string, string) {
	if value, ok := mailLevels[level]; ok {
		return value.label, value.color, value.soft
	}
	return mailLevels["info"].label, mailLevels["info"].color, mailLevels["info"].soft
}

// mailBodies renders a message as HTML and as plain text.
func mailBodies(subject string, message Message, now time.Time) (string, string) {
	content := splitMailText(message.Text, message.Link)
	diag, faulty := Diagnose(message)
	label, color, soft := mailLevel(message.Level)
	esc := html.EscapeString

	var plain strings.Builder
	plain.WriteString(subject + "\n\n")
	plain.WriteString("级别 Level: " + label + "\n")
	if faulty {
		plain.WriteString("错误类型 Type: " + diag.Type + "\n")
	}
	plain.WriteString("时间 Time: " + now.Format("2006-01-02 15:04:05 MST") + "\n\n")
	if faulty {
		plain.WriteString("【故障原因 Cause】\n" + diag.Cause + "\n\n")
	}
	plain.WriteString("【报错内容 Details】\n")
	for _, field := range content.Fields {
		plain.WriteString(field[0] + ": " + field[1] + "\n")
	}
	for _, line := range content.Lines {
		plain.WriteString(line + "\n")
	}
	if faulty {
		plain.WriteString("\n【修复建议 What to do】\n")
		for index, fix := range diag.Fixes {
			plain.WriteString(fmt.Sprintf("%d. %s\n", index+1, fix))
		}
	}
	if content.Link != "" {
		plain.WriteString("\n打开处理 Open: " + content.Link + "\n")
	}
	plain.WriteString("\n—— Server Panel 自动发送，请勿直接回复 / Sent by Server Panel\n")

	section := func(title, body string) string {
		return `<tr><td style="padding:18px 28px 0"><div style="font-size:13px;font-weight:700;color:#5f6b76;letter-spacing:.04em;margin:0 0 8px">` + title + `</div>` + body + `</td></tr>`
	}
	linkify := func(value string) string {
		escaped := esc(value)
		return mailURL.ReplaceAllStringFunc(escaped, func(url string) string {
			return `<a href="` + url + `" style="color:#2e6fb7;word-break:break-all">` + url + `</a>`
		})
	}
	var body strings.Builder
	body.WriteString(`<!doctype html><html><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>` + esc(subject) + `</title></head>`)
	body.WriteString(`<body style="margin:0;padding:0;background:#f2f4f6;font-family:-apple-system,'PingFang SC','Microsoft YaHei','Segoe UI',Arial,sans-serif;color:#1f2a33">`)
	body.WriteString(`<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="background:#f2f4f6;padding:24px 12px"><tr><td align="center">`)
	body.WriteString(`<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="max-width:640px;background:#ffffff;border-radius:12px;overflow:hidden;border:1px solid #e3e7eb">`)
	// Header band in the level's colour.
	body.WriteString(`<tr><td style="background:` + color + `;padding:18px 28px;color:#ffffff"><div style="font-size:12px;opacity:.9;letter-spacing:.06em">SERVER PANEL · ` + esc(label) + `</div><div style="font-size:19px;font-weight:700;line-height:1.4;margin-top:4px">` + esc(message.Title) + `</div></td></tr>`)
	// Summary.
	summary := [][2]string{{"级别 Level", label}}
	if faulty {
		summary = append(summary, [2]string{"错误类型 Type", diag.Type})
	}
	summary = append(summary, [2]string{"时间 Time", now.Format("2006-01-02 15:04:05 MST")})
	body.WriteString(`<tr><td style="padding:18px 28px 0"><table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="background:` + soft + `;border-radius:8px">`)
	for _, row := range summary {
		body.WriteString(`<tr><td style="padding:8px 14px;font-size:13px;color:#5f6b76;white-space:nowrap;width:110px">` + esc(row[0]) + `</td><td style="padding:8px 14px;font-size:14px;font-weight:600;color:#1f2a33">` + esc(row[1]) + `</td></tr>`)
	}
	body.WriteString(`</table></td></tr>`)
	if faulty {
		body.WriteString(section("故障原因 · CAUSE", `<div style="font-size:14px;line-height:1.75;color:#1f2a33">`+esc(diag.Cause)+`</div>`))
	}
	// The alert's own details: fields as a table, the rest as a log block.
	var details strings.Builder
	if len(content.Fields) > 0 {
		details.WriteString(`<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="border:1px solid #e3e7eb;border-radius:8px;border-collapse:separate">`)
		for index, field := range content.Fields {
			border := ""
			if index > 0 {
				border = "border-top:1px solid #eef1f4;"
			}
			details.WriteString(`<tr><td style="` + border + `padding:8px 12px;font-size:13px;color:#5f6b76;white-space:nowrap;vertical-align:top;width:120px">` + esc(field[0]) + `</td><td style="` + border + `padding:8px 12px;font-size:13.5px;color:#1f2a33;word-break:break-word">` + linkify(field[1]) + `</td></tr>`)
		}
		details.WriteString(`</table>`)
	}
	if len(content.Lines) > 0 {
		margin := ""
		if len(content.Fields) > 0 {
			margin = "margin-top:10px;"
		}
		details.WriteString(`<div style="` + margin + `background:#1f2a33;color:#e8edf1;border-radius:8px;padding:12px 14px;font-family:Consolas,'SFMono-Regular',Menlo,monospace;font-size:12.5px;line-height:1.65;white-space:pre-wrap;word-break:break-word">`)
		for index, line := range content.Lines {
			if index > 0 {
				details.WriteString("\n")
			}
			details.WriteString(linkify(line))
		}
		details.WriteString(`</div>`)
	}
	if details.Len() > 0 {
		body.WriteString(section("报错内容 · DETAILS", details.String()))
	}
	if faulty && len(diag.Fixes) > 0 {
		var fixes strings.Builder
		fixes.WriteString(`<table role="presentation" width="100%" cellpadding="0" cellspacing="0">`)
		for index, fix := range diag.Fixes {
			fixes.WriteString(fmt.Sprintf(`<tr><td style="vertical-align:top;padding:4px 10px 4px 0;width:22px"><div style="width:22px;height:22px;line-height:22px;border-radius:11px;background:%s;color:#ffffff;font-size:12px;font-weight:700;text-align:center">%d</div></td><td style="padding:5px 0;font-size:14px;line-height:1.65;color:#1f2a33">%s</td></tr>`, color, index+1, esc(fix)))
		}
		fixes.WriteString(`</table>`)
		body.WriteString(section("修复建议 · WHAT TO DO", fixes.String()))
	}
	if content.Link != "" {
		body.WriteString(`<tr><td style="padding:22px 28px 0"><a href="` + esc(content.Link) + `" style="display:inline-block;background:` + color + `;color:#ffffff;text-decoration:none;font-size:14px;font-weight:600;padding:10px 22px;border-radius:8px">在面板中处理 / Open in the panel</a></td></tr>`)
	}
	body.WriteString(`<tr><td style="padding:24px 28px 22px"><div style="border-top:1px solid #eef1f4;padding-top:14px;font-size:12px;line-height:1.7;color:#8a96a1">这封邮件由 Server Panel 根据告警规则自动发送，修复建议按告警类型给出，仅供参考。恢复后会再发送一封恢复通知。<br>Sent automatically by Server Panel. Suggestions are general advice for this kind of alert.</div></td></tr>`)
	body.WriteString(`</table></td></tr></table></body></html>`)
	return body.String(), plain.String()
}

// mailMessage is the whole message: headers and a multipart/alternative body
// with the plain text first and the HTML last (the one clients prefer).
func mailMessage(from string, to []string, subject string, message Message, now time.Time) []byte {
	htmlBody, plainBody := mailBodies(subject, message, now)
	return mimeMessage(from, to, subject, plainBody, htmlBody, now)
}

// mimeMessage wraps a plain and an HTML body in the message headers. The
// subject is encoded, so a line break in it cannot add a header.
func mimeMessage(from string, to []string, subject, plainBody, htmlBody string, now time.Time) []byte {
	raw := make([]byte, 12)
	_, _ = rand.Read(raw)
	boundary := "sp-" + hex.EncodeToString(raw)
	const crlf = "\r\n"
	var out strings.Builder
	out.WriteString("From: " + from + crlf + "To: " + strings.Join(to, ", ") + crlf + "Subject: " + mime.BEncoding.Encode("utf-8", subject) + crlf)
	out.WriteString("MIME-Version: 1.0" + crlf + "Date: " + now.Format(time.RFC1123Z) + crlf)
	out.WriteString(`Content-Type: multipart/alternative; boundary="` + boundary + `"` + crlf + crlf)
	for _, part := range []struct{ kind, body string }{{"text/plain", plainBody}, {"text/html", htmlBody}} {
		out.WriteString("--" + boundary + crlf + "Content-Type: " + part.kind + "; charset=utf-8" + crlf + "Content-Transfer-Encoding: base64" + crlf + crlf)
		encoded := base64.StdEncoding.EncodeToString([]byte(part.body))
		for len(encoded) > 76 {
			out.WriteString(encoded[:76] + crlf)
			encoded = encoded[76:]
		}
		out.WriteString(encoded + crlf)
	}
	out.WriteString("--" + boundary + "--" + crlf)
	return []byte(out.String())
}
