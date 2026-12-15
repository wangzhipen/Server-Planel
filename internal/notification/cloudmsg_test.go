package notification

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestPhoneChannelsAreChecked(t *testing.T) {
	channels := NewChannels(&channelSettings{values: map[string]string{}}, reversibleSealer())
	ctx := context.Background()
	good := Channel{Type: "sms", Name: "sms", Enabled: true, Provider: "aliyun", AccessKeyID: "LTAI", Secret: "s", SignName: "面板", TemplateID: "SMS_1", Phones: []string{"13800000000"}}
	if _, err := channels.Replace(ctx, []Channel{good}); err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*Channel){
		func(c *Channel) { c.Provider = "other" },
		func(c *Channel) { c.SignName = "" },
		func(c *Channel) { c.Phones = []string{"12ab"} },
		func(c *Channel) { c.Phones = nil },
		func(c *Channel) { c.Provider = "tencent" },
		func(c *Channel) { c.ID = "fresh"; c.Secret = "" },
	} {
		item := good
		change(&item)
		if _, err := channels.Replace(ctx, []Channel{item}); !errors.Is(err, ErrInvalid) {
			t.Fatalf("%+v accepted: %v", item, err)
		}
	}
	voice := Channel{Type: "voice", Name: "call", Enabled: true, Provider: "tencent", AccessKeyID: "AK", Secret: "s", TemplateID: "1", AppID: "14000", Phones: []string{"+8613800000000"}}
	if _, err := channels.Replace(ctx, []Channel{voice}); err != nil {
		t.Fatal(err)
	}
}

func TestShortText(t *testing.T) {
	if got := shortText("CPU high\n\n打开处理 / Open: https://x/y\nline two", 30); got != "CPU high line two" {
		t.Fatal(got)
	}
	if got := shortText(strings.Repeat("长", 40), 10); got != strings.Repeat("长", 9)+"…" {
		t.Fatal(got)
	}
}

func TestPhoneSends(t *testing.T) {
	var mu sync.Mutex
	var seen []*http.Request
	var bodies []string
	reply := `{"Code":"OK"}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		mu.Lock()
		seen = append(seen, r)
		bodies = append(bodies, string(raw))
		mu.Unlock()
		_, _ = io.WriteString(w, reply)
	}))
	defer server.Close()
	channels := NewChannels(&channelSettings{values: map[string]string{}}, reversibleSealer())
	channels.Client = server.Client()
	sealed := func(v string) string { s, _ := channels.seal(v); return s }
	ctx := context.Background()
	message := Message{Title: "CPU 过高", Text: "web01 的 CPU 95%\n\n打开处理 / Open: https://panel/x", Level: "critical"}

	sms := Channel{Type: "sms", Provider: "aliyun", AccessKeyID: "LTAI", Secret: sealed("secret"), SignName: "面板", TemplateID: "SMS_1", Phones: []string{"+8613800000000", "13900000000"}, URL: sealed(server.URL)}
	if err := channels.sendPhone(ctx, sms, message); err != nil {
		t.Fatal(err)
	}
	query := seen[0].URL.Query()
	if query.Get("Action") != "SendSms" || query.Get("PhoneNumbers") != "13800000000,13900000000" || query.Get("Signature") == "" || strings.Contains(query.Get("TemplateParam"), "https") {
		t.Fatal(seen[0].URL.String())
	}
	reply = `{"Code":"isv.BUSINESS_LIMIT_CONTROL","Message":"limit"}`
	if err := channels.sendPhone(ctx, sms, message); err == nil || !strings.Contains(err.Error(), "BUSINESS_LIMIT_CONTROL") {
		t.Fatal(err)
	}

	reply = `{"Response":{"SendStatusSet":[{"Code":"Ok"}],"RequestId":"r"}}`
	tencent := Channel{Type: "sms", Provider: "tencent", AccessKeyID: "AKID", Secret: sealed("secret"), SignName: "面板", TemplateID: "123", AppID: "1400", Phones: []string{"13800000000"}, URL: sealed(server.URL)}
	if err := channels.sendPhone(ctx, tencent, message); err != nil {
		t.Fatal(err)
	}
	last := seen[len(seen)-1]
	if last.Header.Get("X-TC-Action") != "SendSms" || !strings.HasPrefix(last.Header.Get("Authorization"), "TC3-HMAC-SHA256 Credential=AKID/") || !strings.Contains(last.Header.Get("Authorization"), "/sms/tc3_request") {
		t.Fatal(last.Header)
	}
	var payload map[string]any
	_ = json.Unmarshal([]byte(bodies[len(bodies)-1]), &payload)
	if phones, _ := payload["PhoneNumberSet"].([]any); len(phones) != 1 || phones[0] != "+8613800000000" {
		t.Fatal(payload)
	}
	reply = `{"Response":{"SendStatusSet":[{"Code":"LimitExceeded.PhoneNumberDailyLimit","Message":"limit"}]}}`
	if err := channels.sendPhone(ctx, tencent, message); err == nil || !strings.Contains(err.Error(), "PhoneNumberDailyLimit") {
		t.Fatal(err)
	}

	reply = `{"Response":{"Error":{"Code":"AuthFailure","Message":"bad"}}}`
	voice := Channel{Type: "voice", Provider: "tencent", AccessKeyID: "AKID", Secret: sealed("secret"), TemplateID: "9", AppID: "1400", Phones: []string{"13800000000", "13900000000"}, URL: sealed(server.URL)}
	if err := channels.sendPhone(ctx, voice, message); err == nil || !strings.Contains(err.Error(), "AuthFailure") {
		t.Fatal(err)
	}
	reply = `{"Code":"OK"}`
	before := len(seen)
	aliVoice := Channel{Type: "voice", Provider: "aliyun", AccessKeyID: "LTAI", Secret: sealed("secret"), TemplateID: "TTS_1", Phones: []string{"13800000000", "13900000000"}, CallerNumber: "0571000", URL: sealed(server.URL)}
	if err := channels.sendPhone(ctx, aliVoice, message); err != nil {
		t.Fatal(err)
	}
	if len(seen)-before != 2 || seen[before].URL.Query().Get("Action") != "SingleCallByTts" || seen[before].URL.Query().Get("CalledShowNumber") != "0571000" {
		t.Fatal(seen[before].URL.String())
	}
}

func TestTelegramAckButton(t *testing.T) {
	var mu sync.Mutex
	calls := map[string][]map[string]any{}
	served := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		method := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
		mu.Lock()
		calls[method] = append(calls[method], body)
		first := !served && method == "getUpdates"
		if first {
			served = true
		}
		mu.Unlock()
		if method == "getUpdates" {
			if !first {
				_, _ = io.WriteString(w, `{"ok":true,"result":[]}`)
				return
			}
			_, _ = io.WriteString(w, `{"ok":true,"result":[
{"update_id":7,"callback_query":{"id":"q1","data":"ack:alert-1","from":{"username":"ops","id":5},"message":{"message_id":11,"chat":{"id":-100}}}},
{"update_id":8,"callback_query":{"id":"q2","data":"ack:alert-2","from":{"username":"x","id":6},"message":{"message_id":12,"chat":{"id":-999}}}}]}`)
			return
		}
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	defer server.Close()
	store := &channelSettings{values: map[string]string{}}
	channels := NewChannels(store, reversibleSealer())
	channels.Client = server.Client()
	if _, err := channels.Replace(context.Background(), []Channel{{Type: "telegram", Name: "tg", Enabled: true, Secret: "TOKEN", ChatID: "-100", URL: server.URL, AckButton: true}}); err != nil {
		t.Fatal(err)
	}
	items, _ := channels.load(context.Background())
	if err := channels.send(context.Background(), items[0], Message{Title: "t", Text: "x", Level: "critical", EventID: "alert-1"}); err != nil {
		t.Fatal(err)
	}
	if markup, _ := calls["sendMessage"][0]["reply_markup"].(map[string]any); markup == nil {
		t.Fatal(calls["sendMessage"])
	}
	_ = channels.send(context.Background(), items[0], Message{Title: "t", Text: "x", Level: "resolved", EventID: "alert-1"})
	if _, has := calls["sendMessage"][1]["reply_markup"]; has {
		t.Fatal("a recovery has no button")
	}
	acked := make(chan string, 4)
	stop := make(chan struct{})
	go channels.RunTelegramAck(stop, func(_ context.Context, id, user string) error { acked <- id + " " + user; return nil })
	select {
	case got := <-acked:
		if got != "alert-1 telegram:@ops" {
			t.Fatal(got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no acknowledgement")
	}
	for range 50 {
		mu.Lock()
		done := len(calls["answerCallbackQuery"]) == 2 && len(calls["editMessageReplyMarkup"]) == 1
		mu.Unlock()
		if done {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	close(stop)
	select {
	case got := <-acked:
		t.Fatalf("another chat's press was accepted: %s", got)
	default:
	}
	mu.Lock()
	defer mu.Unlock()
	if len(calls["answerCallbackQuery"]) != 2 || len(calls["editMessageReplyMarkup"]) != 1 {
		t.Fatal(calls)
	}
}

func TestTelegramAckSharesOnePollPerBot(t *testing.T) {
	var mu sync.Mutex
	polls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
		if method != "getUpdates" {
			_, _ = io.WriteString(w, `{"ok":true}`)
			return
		}
		mu.Lock()
		polls++
		first := polls == 1
		mu.Unlock()
		if first {
			// A press in the second channel's chat, read by the one poll.
			_, _ = io.WriteString(w, `{"ok":true,"result":[{"update_id":3,"callback_query":{"id":"q","data":"ack:alert-9","from":{"username":"ops","id":5},"message":{"message_id":1,"chat":{"id":-200}}}}]}`)
			return
		}
		w.WriteHeader(http.StatusConflict)
		_, _ = io.WriteString(w, `{"ok":false,"error_code":409,"description":"Conflict: can't use getUpdates method while webhook is active; use deleteWebhook to delete the webhook first"}`)
	}))
	defer server.Close()
	channels := NewChannels(&channelSettings{values: map[string]string{}}, reversibleSealer())
	channels.Client = server.Client()
	if _, err := channels.Replace(context.Background(), []Channel{
		{Type: "telegram", Name: "a", Enabled: true, Secret: "TOKEN", ChatID: "-100", URL: server.URL, AckButton: true},
		{Type: "telegram", Name: "b", Enabled: true, Secret: "TOKEN", ChatID: "-200", URL: server.URL, AckButton: true},
	}); err != nil {
		t.Fatal(err)
	}
	items, _ := channels.load(context.Background())
	if groups := telegramAckGroups(items, channels.open); len(groups) != 1 {
		t.Fatalf("two channels of one bot should share a poll: %d groups", len(groups))
	}
	acked := make(chan string, 2)
	stop := make(chan struct{})
	defer close(stop)
	go channels.RunTelegramAck(stop, func(_ context.Context, id, _ string) error { acked <- id; return nil })
	select {
	case got := <-acked:
		if got != "alert-9" {
			t.Fatal(got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the second channel's press was not handled")
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		listed, _ := channels.List(context.Background())
		if len(listed) == 2 && strings.Contains(listed[0].AckError, "webhook") && listed[1].AckError == listed[0].AckError {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("the webhook conflict was not reported on the channels")
}

func TestPhoneRepeatHeldBackAndCounted(t *testing.T) {
	var mu sync.Mutex
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls++
		mu.Unlock()
		_, _ = io.WriteString(w, `{"Code":"OK"}`)
	}))
	defer server.Close()
	channels := NewChannels(&channelSettings{values: map[string]string{}}, reversibleSealer())
	channels.Client = server.Client()
	ctx := context.Background()
	if _, err := channels.Replace(ctx, []Channel{{Type: "sms", Name: "sms", Enabled: true, Provider: "aliyun", AccessKeyID: "LTAI", Secret: "s", SignName: "面板", TemplateID: "SMS_1", Phones: []string{"13800000000", "13900000000"}, URL: server.URL}}); err != nil {
		t.Fatal(err)
	}
	items, _ := channels.load(ctx)
	alert := Message{Kind: "monitor", Title: "CPU high", Level: "critical", EventID: "e-1"}
	if err := channels.send(ctx, items[0], alert); err != nil {
		t.Fatal(err)
	}
	if err := channels.send(ctx, items[0], alert); !errors.Is(err, ErrPhoneRepeat) {
		t.Fatalf("a repeat within 10 minutes went out: %v", err)
	}
	if err := channels.send(ctx, items[0], Message{Kind: "monitor", Title: "CPU high", Level: "resolved", EventID: "e-1"}); err != nil {
		t.Fatalf("the recovery is a different message: %v", err)
	}
	if err := channels.send(ctx, items[0], Message{Kind: "test", Title: "t", Level: "info"}); err != nil {
		t.Fatal(err)
	}
	if err := channels.send(ctx, items[0], Message{Kind: "test", Title: "t", Level: "info"}); err != nil {
		t.Fatalf("tests are never held back: %v", err)
	}
	mu.Lock()
	sent := calls
	mu.Unlock()
	if sent != 4 {
		t.Fatalf("provider calls %d, want 4", sent)
	}
	listed, _ := channels.List(ctx)
	if listed[0].MonthSent != 8 {
		t.Fatalf("month count %d, want 8 (4 sends x 2 numbers)", listed[0].MonthSent)
	}
}
