package notification

import (
	"bufio"
	"context"
	"encoding/base64"
	"errors"
	"net"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// fakeSMTP accepts one plain (no TLS, no auth) session per connection and
// keeps what it was given.
type fakeSMTP struct {
	listener net.Listener
	mu       sync.Mutex
	rcpt     []string
	data     []string
}

func startFakeSMTP(t *testing.T) *fakeSMTP {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := &fakeSMTP{listener: listener}
	t.Cleanup(func() { listener.Close() })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go server.serve(conn)
		}
	}()
	return server
}

func (s *fakeSMTP) port() int { return s.listener.Addr().(*net.TCPAddr).Port }

func (s *fakeSMTP) serve(conn net.Conn) {
	defer conn.Close()
	reader := bufio.NewReader(conn)
	write := func(line string) { _, _ = conn.Write([]byte(line + "\r\n")) }
	write("220 fake ESMTP")
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			return
		}
		command := strings.ToUpper(strings.TrimSpace(line))
		switch {
		case strings.HasPrefix(command, "EHLO"), strings.HasPrefix(command, "HELO"):
			write("250 fake")
		case strings.HasPrefix(command, "MAIL FROM"):
			write("250 ok")
		case strings.HasPrefix(command, "RCPT TO"):
			s.mu.Lock()
			s.rcpt = append(s.rcpt, strings.TrimSpace(line[len("RCPT TO:"):]))
			s.mu.Unlock()
			write("250 ok")
		case command == "DATA":
			write("354 go ahead")
			var body strings.Builder
			for {
				part, err := reader.ReadString('\n')
				if err != nil {
					return
				}
				if part == ".\r\n" {
					break
				}
				body.WriteString(part)
			}
			s.mu.Lock()
			s.data = append(s.data, body.String())
			s.mu.Unlock()
			write("250 queued")
		case command == "QUIT":
			write("221 bye")
			return
		default:
			write("250 ok")
		}
	}
}

func emailChannel(t *testing.T, channels *Channels, port int, enabled bool) string {
	t.Helper()
	saved, err := channels.Replace(context.Background(), []Channel{{Type: "email", Name: "mail", Enabled: enabled, Events: []string{EventTaskFailed}, SMTPHost: "127.0.0.1", SMTPPort: port, SMTPSecurity: "none", From: "Panel <panel@example.com>", To: []string{"ops@example.com"}}})
	if err != nil {
		t.Fatal(err)
	}
	return saved[0].ID
}

// decodedParts returns the base64 bodies of a multipart message.
func decodedParts(raw string) string {
	var out strings.Builder
	for _, block := range strings.Split(raw, "\r\n\r\n") {
		compact := strings.ReplaceAll(strings.TrimSpace(strings.Split(block, "\r\n--")[0]), "\r\n", "")
		if decoded, err := base64.StdEncoding.DecodeString(compact); err == nil {
			out.Write(decoded)
		}
	}
	return out.String()
}

func TestSendMailToReachesOnlyTheOneRecipient(t *testing.T) {
	server := startFakeSMTP(t)
	channels := NewChannels(&channelSettings{values: map[string]string{}}, reversibleSealer())
	id := emailChannel(t, channels, server.port(), true)
	if err := channels.SendMailTo(context.Background(), id, "alice@example.com", "Verify\r\nBcc: evil@example.com", "plain body https://panel/x", "<p>html body</p>"); err != nil {
		t.Fatal(err)
	}
	server.mu.Lock()
	defer server.mu.Unlock()
	if len(server.rcpt) != 1 || !strings.Contains(server.rcpt[0], "alice@example.com") {
		t.Fatalf("recipients=%v, want only alice (not the channel's own list)", server.rcpt)
	}
	raw := server.data[0]
	if strings.Contains(raw, "\r\nBcc:") {
		t.Fatal("a line break in the subject added a header")
	}
	if body := decodedParts(raw); !strings.Contains(body, "plain body https://panel/x") || !strings.Contains(body, "<p>html body</p>") {
		t.Fatalf("bodies missing from message: %q", body)
	}
}

func TestSendMailToRefusesWrongChannels(t *testing.T) {
	server := startFakeSMTP(t)
	ctx := context.Background()
	channels := NewChannels(&channelSettings{values: map[string]string{}}, reversibleSealer())
	off := emailChannel(t, channels, server.port(), false)
	if err := channels.SendMailTo(ctx, off, "alice@example.com", "s", "p", "h"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("disabled channel: %v", err)
	}
	if err := channels.SendMailTo(ctx, "missing", "alice@example.com", "s", "p", "h"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unknown channel: %v", err)
	}
	if err := channels.SendMailTo(ctx, off, "not an address", "s", "p", "h"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("bad recipient: %v", err)
	}
	robot, err := channels.Replace(ctx, []Channel{{Type: "ntfy", Name: "push", Enabled: true, Events: []string{EventTaskFailed}, URL: "https://ntfy.sh/topic-" + strconv.Itoa(server.port())}})
	if err != nil {
		t.Fatal(err)
	}
	if err := channels.SendMailTo(ctx, robot[0].ID, "alice@example.com", "s", "p", "h"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("non-mail channel: %v", err)
	}
	server.mu.Lock()
	defer server.mu.Unlock()
	if len(server.data) != 0 {
		t.Fatalf("refused sends reached the server: %d", len(server.data))
	}
}
