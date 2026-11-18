package auditexport

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/logaudit"
	"github.com/dapenginfo/server-panel-v4/internal/oplog"
	_ "modernc.org/sqlite"
)

type plainSealer struct{}

func (plainSealer) EncryptSecret(s string) (string, error) { return "sealed:" + s, nil }
func (plainSealer) DecryptSecret(s string) (string, error) {
	if !strings.HasPrefix(s, "sealed:") {
		return "", errors.New("bad")
	}
	return strings.TrimPrefix(s, "sealed:"), nil
}

func TestFormatSyslog(t *testing.T) {
	line := FormatSyslog(Event{ID: "e1", Time: time.Date(2026, 11, 18, 1, 2, 3, 0, time.UTC), Host: "web 1", Source: "auth", Class: "audit", Kind: "login_failure", Severity: "warning", Actor: `ro"ot`, Origin: "198.51.100.4", Message: "Failed password"})
	want := `<84>1 2026-11-18T01:02:03.000000Z web_1 server-panel - login_failure [panel@32473 id="e1" class="audit" source="auth" actor="ro\"ot" origin="198.51.100.4"] ` + "\ufeff" + "Failed password"
	if line != want {
		t.Fatalf("syslog\n%s\n%s", line, want)
	}
	if ops := FormatSyslog(Event{Class: "ops", Severity: "error"}); !strings.HasPrefix(ops, "<131>1 ") {
		t.Fatalf("ops %s", ops)
	}
}

func TestExportToSyslogAndWebhook(t *testing.T) {
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "panel.db"))
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	defer db.Close()
	ctx := context.Background()

	// A syslog server that collects octet-counted messages.
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	var mu sync.Mutex
	received := []string{}
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				reader := bufio.NewReader(conn)
				for {
					size, err := reader.ReadString(' ')
					if err != nil {
						return
					}
					n, _ := strconv.Atoi(strings.TrimSpace(size))
					buffer := make([]byte, n)
					if _, err := io.ReadFull(reader, buffer); err != nil {
						return
					}
					mu.Lock()
					received = append(received, string(buffer))
					mu.Unlock()
				}
			}(conn)
		}
	}()
	// A webhook that checks the signature, failing the first call.
	calls := 0
	hookEvents := []Event{}
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		calls++
		if r.Header.Get(SignatureHeader) != WebhookSignature("s3cret", r.Header.Get(TimestampHeader), body) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if calls == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		var payload struct {
			Events []Event `json:"events"`
		}
		_ = json.Unmarshal(body, &payload)
		hookEvents = append(hookEvents, payload.Events...)
	}))
	defer hook.Close()

	panel := []audit.SeqEvent{}
	for i := 1; i <= 3; i++ {
		panel = append(panel, audit.SeqEvent{Seq: int64(i), Event: audit.Event{ID: "p" + strconv.Itoa(i), UserID: "u", Username: "admin", Action: "host.delete", Outcome: "success", CreatedAt: time.Now()}})
	}
	head := int64(1)
	at := time.Now().UTC()
	hostEvents := []logaudit.Event{{ID: "h1", HostID: "host-1", Source: "auth", Kind: "login_success", Severity: "info", At: at, ReceivedAt: at.Add(time.Second)}}
	exporter := &Exporter{DB: db, Sealer: plainSealer{}, SpoolDir: filepath.Join(t.TempDir(), "spool"), Client: hook.Client(),
		Panel: func(_ context.Context, after int64, limit int) ([]audit.SeqEvent, error) {
			out := []audit.SeqEvent{}
			for _, item := range panel {
				if item.Seq > after {
					out = append(out, item)
				}
			}
			return out, nil
		},
		PanelHead: func(context.Context) (int64, error) { return head, nil },
		Hosts: func(_ context.Context, after time.Time, afterID string, limit int) ([]logaudit.Event, error) {
			out := []logaudit.Event{}
			for _, item := range hostEvents {
				if item.ReceivedAt.After(after) {
					out = append(out, item)
				}
			}
			return out, nil
		}}
	if _, err := exporter.SaveSettings(ctx, Settings{Webhook: WebhookSettings{Enabled: true, URL: hook.URL}}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("webhook without secret: %v", err)
	}
	if _, err := exporter.SaveSettings(ctx, Settings{Syslog: SyslogSettings{Enabled: true, Address: "nohost"}}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("bad address: %v", err)
	}
	saved, err := exporter.SaveSettings(ctx, Settings{Syslog: SyslogSettings{Enabled: true, Address: listener.Addr().String()}, Webhook: WebhookSettings{Enabled: true, URL: hook.URL, Secret: "s3cret", AuditOnly: true}})
	if err != nil || saved.Webhook.Secret != "" || !saved.Webhook.HasSecret {
		t.Fatalf("save %+v %v", saved, err)
	}
	// Turned on at panel seq 1 and "now": only what comes later is sent.
	exporter.Shipped("host-1", []oplog.ShippedLine{{Source: "service:app", Seq: 1, At: at, Level: "error", Message: "boom"}})
	exporter.Pass(ctx)
	status := exporter.Statuses(ctx)
	if status[Webhook].LastError == "" {
		t.Fatalf("first webhook call should fail: %+v", status)
	}
	mu.Lock()
	gotSyslog := len(received)
	mu.Unlock()
	if gotSyslog == 0 {
		time.Sleep(200 * time.Millisecond)
	}
	exporter.backoff = map[string]time.Time{}
	exporter.Pass(ctx)
	time.Sleep(200 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	joined := strings.Join(received, "\n")
	if len(received) != 4 || !strings.Contains(joined, `id="p2"`) || strings.Contains(joined, `id="p1"`) || !strings.Contains(joined, "boom") || !strings.Contains(joined, "login_success") {
		t.Fatalf("syslog got %d:\n%s", len(received), joined)
	}
	if len(hookEvents) != 3 { // p2, p3, h1; the ops line is not sent (audit only)
		t.Fatalf("webhook got %+v", hookEvents)
	}
	status = exporter.Statuses(ctx)
	if status[Syslog].Sent != 4 || status[Webhook].LastError != "" || status[Syslog].Buffered != 0 {
		t.Fatalf("status %+v", status)
	}
	if err := exporter.Test(ctx, Webhook); err != nil {
		t.Fatal(err)
	}
	// Turning a destination off drops its buffer.
	exporter.Shipped("host-1", []oplog.ShippedLine{{Source: "service:app", Seq: 2, At: at, Message: "later"}})
	if _, err := exporter.SaveSettings(ctx, Settings{Syslog: SyslogSettings{Address: listener.Addr().String()}, Webhook: WebhookSettings{Enabled: true, URL: hook.URL, AuditOnly: true}}); err != nil {
		t.Fatal(err)
	}
	if buffered, _ := exporter.spool(Syslog).Size(); buffered != 0 {
		t.Fatalf("buffer kept %d", buffered)
	}
}

func TestSpoolCapDropsOldest(t *testing.T) {
	sp := newSpool(t.TempDir())
	sp.capBytes, sp.fileBytes = 2000, 500
	t.Cleanup(func() { _ = sp.Clear() })
	for i := 0; i < 40; i++ {
		if err := sp.Append([]Event{{ID: strconv.Itoa(i), Message: strings.Repeat("x", 80)}}); err != nil {
			t.Fatal(err)
		}
	}
	size, dropped := sp.Size()
	if size > 2600 || dropped == 0 {
		t.Fatalf("size %d dropped %d", size, dropped)
	}
	total := 0
	for i := 0; i < 50; i++ {
		events, commit := sp.Peek(7)
		total += len(events)
		commit()
		if len(events) == 0 {
			break
		}
	}
	if int64(total)+dropped != 40 {
		t.Fatalf("read %d dropped %d", total, dropped)
	}
}
