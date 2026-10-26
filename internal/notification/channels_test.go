package notification

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

type channelSettings struct {
	mu     sync.Mutex
	values map[string]string
}

func (m *channelSettings) Get(_ context.Context, key string) (string, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	value, ok := m.values[key]
	return value, ok, nil
}

func (m *channelSettings) SetMany(_ context.Context, values map[string]string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for key, value := range values {
		m.values[key] = value
	}
	return nil
}

func reversibleSealer() Sealer {
	return Sealer{Seal: func(v string) (string, error) { return hex.EncodeToString([]byte(v)), nil }, Open: func(v string) (string, error) {
		raw, err := hex.DecodeString(v)
		return string(raw), err
	}}
}

func TestChannelsMaskSecretsAndKeepThemOnResave(t *testing.T) {
	store := &channelSettings{values: map[string]string{}}
	channels := NewChannels(store, reversibleSealer())
	ctx := context.Background()
	saved, err := channels.Replace(ctx, []Channel{{Type: "dingtalk", Name: "ops", Enabled: true, Events: []string{EventTaskFailed, "bogus"}, URL: "https://oapi.dingtalk.com/robot/send?access_token=SECRET-TOKEN", Secret: "SEC123"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(saved) != 1 || saved[0].URL != "" || saved[0].Secret != "" || !saved[0].HasURL || !saved[0].HasSecret || strings.Contains(saved[0].URLHint, "SECRET") {
		t.Fatalf("browser view leaks or lacks flags: %+v", saved[0])
	}
	if len(saved[0].Events) != 1 {
		t.Fatalf("unknown events must be dropped: %v", saved[0].Events)
	}
	if raw := store.values[channelsKey]; strings.Contains(raw, "SECRET-TOKEN") || strings.Contains(raw, "SEC123") {
		t.Fatal("secrets must be sealed at rest")
	}
	// Re-saving without secrets keeps the stored ones.
	again, err := channels.Replace(ctx, []Channel{{ID: saved[0].ID, Type: "dingtalk", Name: "ops-renamed", Enabled: true, Events: []string{EventAlertFiring}}})
	if err != nil || !again[0].HasURL || !again[0].HasSecret || again[0].Name != "ops-renamed" {
		t.Fatalf("resave: %+v %v", again, err)
	}
}

func TestChannelURLRules(t *testing.T) {
	channels := NewChannels(&channelSettings{values: map[string]string{}}, reversibleSealer())
	bad := []Channel{
		{Type: "dingtalk", Name: "a", URL: "https://evil.example.com/robot/send"},
		{Type: "wecom", Name: "b", URL: "http://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=1"},
		{Type: "email", Name: "c", SMTPHost: "smtp.example.com", SMTPPort: 587, From: "not-an-address", To: []string{"a@example.com"}},
		{Type: "pager", Name: "d", URL: "https://example.com"},
	}
	for _, item := range bad {
		if _, err := channels.Replace(context.Background(), []Channel{item}); !errors.Is(err, ErrInvalid) {
			t.Fatalf("%s accepted: %v", item.Name, err)
		}
	}
}

func TestRobotErrorCodeIsReported(t *testing.T) {
	var body map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &body)
		_, _ = w.Write([]byte(`{"errcode":310000,"errmsg":"keywords not in content"}`))
	}))
	defer server.Close()
	channels := NewChannels(&channelSettings{values: map[string]string{}}, reversibleSealer())
	channels.Client = server.Client()
	err := channels.postJSON(context.Background(), server.URL, map[string]any{"msgtype": "markdown"}, "errcode")
	if err == nil || !strings.Contains(err.Error(), "keywords not in content") {
		t.Fatalf("robot rejection should surface: %v", err)
	}
	if body["msgtype"] != "markdown" {
		t.Fatalf("payload not delivered: %v", body)
	}
}

func TestTelegramBarkAndNtfyDelivery(t *testing.T) {
	type hit struct {
		path, auth string
		body       map[string]any
	}
	hits := []hit{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		item := hit{path: r.URL.Path, auth: r.Header.Get("Authorization")}
		_ = json.Unmarshal(raw, &item.body)
		hits = append(hits, item)
		switch {
		case strings.HasPrefix(r.URL.Path, "/botbad"):
			_, _ = w.Write([]byte(`{"ok":false,"description":"chat not found"}`))
		case strings.HasPrefix(r.URL.Path, "/bot"):
			_, _ = w.Write([]byte(`{"ok":true}`))
		case strings.HasPrefix(r.URL.Path, "/bark"):
			_, _ = w.Write([]byte(`{"code":200,"message":"success"}`))
		default:
			_, _ = w.Write([]byte(`{"id":"x"}`))
		}
	}))
	defer server.Close()
	channels := NewChannels(&channelSettings{values: map[string]string{}}, reversibleSealer())
	seal := func(value string) string { sealed, _ := channels.seal(value); return sealed }
	// A bare transport: no proxy from the environment.
	channels.Client = &http.Client{Transport: &http.Transport{}}
	ctx := context.Background()
	message := Message{Title: "磁盘告警", Text: "web01 95%", Level: "critical"}
	if err := channels.send(ctx, Channel{Type: "telegram", URL: seal(server.URL), Secret: seal("123:abc"), ChatID: "42"}, message); err != nil {
		t.Fatal(err)
	}
	if err := channels.send(ctx, Channel{Type: "telegram", URL: seal(server.URL), Secret: seal("bad"), ChatID: "42"}, message); err == nil || !strings.Contains(err.Error(), "chat not found") {
		t.Fatalf("telegram rejection: %v", err)
	}
	if err := channels.send(ctx, Channel{Type: "bark", URL: seal(server.URL + "/bark/KEY")}, message); err != nil {
		t.Fatal(err)
	}
	if err := channels.send(ctx, Channel{Type: "ntfy", URL: seal(server.URL + "/alerts"), Secret: seal("tk_1")}, message); err != nil {
		t.Fatal(err)
	}
	if len(hits) != 4 || hits[0].path != "/bot123:abc/sendMessage" || hits[0].body["chat_id"] != "42" {
		t.Fatalf("telegram hit %+v", hits)
	}
	if hits[2].body["level"] != "timeSensitive" || hits[2].body["title"] == "" {
		t.Fatalf("bark hit %+v", hits[2])
	}
	if hits[3].path != "" && hits[3].path != "/" || hits[3].body["topic"] != "alerts" || hits[3].body["priority"] != float64(5) || hits[3].auth != "Bearer tk_1" {
		t.Fatalf("ntfy hit %+v", hits[3])
	}
	if err := channels.validate(Channel{Name: "n", Type: "ntfy", URL: seal("https://ntfy.sh/")}); err == nil {
		t.Fatal("ntfy URL without a topic accepted")
	}
	if err := channels.validate(Channel{Name: "t", Type: "telegram", Secret: seal("123:abc")}); err == nil {
		t.Fatal("telegram without a chat accepted")
	}
}

func TestChannelMinimumLevel(t *testing.T) {
	critical := Channel{MinLevel: "critical"}
	if loudEnough(critical, "warning") || !loudEnough(critical, "critical") || !loudEnough(critical, "resolved") || !loudEnough(Channel{}, "info") {
		t.Fatal("minimum level wrong")
	}
}
