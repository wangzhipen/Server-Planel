package notification

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestQuietHoursLetOnlyCriticalThrough(t *testing.T) {
	night := Channel{QuietFrom: "22:00", QuietTo: "07:00", QuietZone: "Asia/Shanghai"}
	zone, _ := time.LoadLocation("Asia/Shanghai")
	late := time.Date(2026, 11, 8, 23, 30, 0, 0, zone)
	noon := time.Date(2026, 11, 8, 12, 0, 0, 0, zone)
	early := time.Date(2026, 11, 8, 6, 59, 0, 0, zone)
	if !quiet(night, late) || !quiet(night, early) || quiet(night, noon) {
		t.Fatal("overnight range wrong")
	}
	if admits(night, Message{Level: "warning"}, late) || !admits(night, Message{Level: "critical"}, late) || !admits(night, Message{Kind: "test", Level: "info"}, late) || !admits(night, Message{Level: "warning"}, noon) {
		t.Fatal("quiet hours admission wrong")
	}
	day := Channel{QuietFrom: "12:00", QuietTo: "13:00"}
	if !quiet(day, time.Date(2026, 1, 1, 12, 30, 0, 0, time.Local)) || quiet(day, time.Date(2026, 1, 1, 13, 0, 0, 0, time.Local)) {
		t.Fatal("daytime range wrong")
	}
	if quiet(Channel{}, late) || quiet(Channel{QuietFrom: "08:00", QuietTo: "08:00"}, late) {
		t.Fatal("empty range is quiet")
	}
	if validateExtras(Channel{QuietFrom: "25:00", QuietTo: "07:00"}) == nil || validateExtras(Channel{QuietFrom: "22:00"}) == nil || validateExtras(Channel{QuietZone: "Mars/Base"}) == nil || validateExtras(night) != nil {
		t.Fatal("validation wrong")
	}
}

func TestTemplateFillsFields(t *testing.T) {
	out := applyTemplate(Channel{Template: "[{level}] {title}\n{text}\n{kind} {unknown}"}, Message{Title: "Disk", Text: "95%", Level: "warning", Kind: "alert"}, time.Now())
	if out.Text != "[warning] Disk\n95%\nalert {unknown}" || out.Title != "Disk" {
		t.Fatalf("template %q", out.Text)
	}
	if applyTemplate(Channel{}, Message{Text: "x"}, time.Now()).Text != "x" {
		t.Fatal("empty template changed text")
	}
}

func TestServerChanAndGotify(t *testing.T) {
	type hit struct {
		path, key string
		body      map[string]any
	}
	hits := []hit{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		item := hit{path: r.URL.Path, key: r.Header.Get("X-Gotify-Key")}
		_ = json.Unmarshal(raw, &item.body)
		hits = append(hits, item)
		if strings.Contains(r.URL.Path, "BAD") {
			_, _ = w.Write([]byte(`{"code":40001,"message":"bad key"}`))
			return
		}
		_, _ = w.Write([]byte(`{"code":0}`))
	}))
	defer server.Close()
	channels := NewChannels(&channelSettings{values: map[string]string{}}, reversibleSealer())
	seal := func(value string) string { sealed, _ := channels.seal(value); return sealed }
	channels.Client = &http.Client{Transport: &http.Transport{}}
	ctx := context.Background()
	message := Message{Title: "CPU", Text: "web01 99%", Level: "critical"}
	if err := channels.send(ctx, Channel{Type: "serverchan", URL: seal(server.URL), Secret: seal("SCT1")}, message); err != nil {
		t.Fatal(err)
	}
	if err := channels.send(ctx, Channel{Type: "serverchan", URL: seal(server.URL), Secret: seal("BAD")}, message); err == nil || !strings.Contains(err.Error(), "bad key") {
		t.Fatalf("server chan rejection: %v", err)
	}
	if err := channels.send(ctx, Channel{Type: "gotify", URL: seal(server.URL + "/"), Secret: seal("AppTok")}, message); err != nil {
		t.Fatal(err)
	}
	if hits[0].path != "/SCT1.send" || hits[0].body["desp"] != "web01 99%" {
		t.Fatalf("server chan hit %+v", hits[0])
	}
	if hits[2].path != "/message" || hits[2].key != "AppTok" || hits[2].body["priority"] != float64(8) {
		t.Fatalf("gotify hit %+v", hits[2])
	}
	if channels.validate(Channel{Name: "g", Type: "gotify", URL: seal(server.URL)}) == nil || channels.validate(Channel{Name: "s", Type: "serverchan"}) == nil {
		t.Fatal("missing secrets accepted")
	}
}

func TestDeliveryLogKeepsFailuresForResend(t *testing.T) {
	channels := NewChannels(&channelSettings{values: map[string]string{}}, reversibleSealer())
	ctx := context.Background()
	payload, _ := channels.seal(`{"Kind":"alert","Title":"Disk","Text":"95%","Level":"warning"}`)
	channels.logDelivery(ctx, Delivery{ChannelID: "c1", Status: "sent", Title: "ok", Payload: payload})
	channels.logDelivery(ctx, Delivery{ChannelID: "c1", Status: "failed", Title: "Disk", Payload: payload})
	log := channels.Deliveries(ctx)
	if len(log) != 2 || log[0].Status != "failed" || log[1].Status != "sent" {
		t.Fatalf("log %+v", log)
	}
	if err := channels.Resend(ctx, log[1].ID); err == nil {
		t.Fatal("sent entry resent")
	}
	// The channel is gone, so nothing can be queued.
	if err := channels.Resend(ctx, log[0].ID); err == nil || !strings.Contains(err.Error(), "missing") {
		t.Fatalf("resend to a missing channel: %v", err)
	}
	for i := 0; i < deliveryLogLimit+5; i++ {
		channels.logDelivery(ctx, Delivery{ChannelID: "c1", Status: "sent"})
	}
	if len(channels.Deliveries(ctx)) != deliveryLogLimit {
		t.Fatal("log not bounded")
	}
}
