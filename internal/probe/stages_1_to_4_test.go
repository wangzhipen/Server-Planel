package probe

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestStages1To4ProtocolsForensicsHeartbeatBatchAndBadges(t *testing.T) {
	svc := newTestService(t)
	ctx := context.Background()

	// 1. WebSocket probe with message echo & keyword assertion
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	wsSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		mt, msg, err := conn.ReadMessage()
		if err == nil {
			_ = conn.WriteMessage(mt, append([]byte("pong:"), msg...))
		}
	}))
	defer wsSrv.Close()
	wsURL := "ws" + strings.TrimPrefix(wsSrv.URL, "http")
	wsRes := RunLocal(ctx, Spec{Kind: KindWebSocket, Target: wsURL, Body: "ping", Keyword: "pong:ping", Timeout: 5, AllowPrivate: true})
	if !wsRes.OK {
		t.Fatalf("WebSocket probe failed: %+v", wsRes)
	}

	// 2. HTTP PUT + failure forensic snippet
	httpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut {
			w.Header().Set("Server", "TestGateway")
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte("upstream redis timeout on node-3"))
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer httpSrv.Close()
	putSpec, err := Spec{Kind: KindHTTP, Target: httpSrv.URL, Method: "PUT", Body: `{"ok":true}`, ExpectStatus: "200", AllowPrivate: true}.Normalize()
	if err != nil {
		t.Fatalf("PUT spec normalize failed: %v", err)
	}
	putRes := RunLocal(ctx, putSpec)
	if putRes.OK || putRes.Code != 502 {
		t.Fatalf("expected 502 failure, got %+v", putRes)
	}
	snippet, _ := putRes.Detail["snippet"].(string)
	if !strings.Contains(snippet, "HTTP 502") || !strings.Contains(snippet, "upstream redis timeout") {
		t.Fatalf("expected forensic snippet, got %q", snippet)
	}

	// 3. RDAP Domain expiry check
	rdapSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ldhName": "example.com",
			"status":  []string{"client transfer prohibited"},
			"events": []map[string]string{
				{"eventAction": "expiration", "eventDate": time.Now().UTC().AddDate(0, 0, 90).Format(time.RFC3339)},
			},
		})
	}))
	defer rdapSrv.Close()
	oldRDAP := rdapBaseURL
	rdapBaseURL = rdapSrv.URL + "/"
	defer func() { rdapBaseURL = oldRDAP }()
	domRes := RunLocal(ctx, Spec{Kind: KindDomain, Target: "example.com", Timeout: 5})
	if !domRes.OK || domRes.CertDays == nil || *domRes.CertDays < 85 {
		t.Fatalf("RDAP domain probe failed: %+v", domRes)
	}

	// 4. Heartbeat push monitor + BatchAction + Status Page SVG Badge & JSON Summary
	hbCheck, err := svc.Save(ctx, Check{
		Name:     "Nightly Backup Cron",
		Spec:     Spec{Kind: KindHeartbeat, GraceSec: 60},
		Interval: 300,
		Enabled:  true,
		Tags:     []string{"prod", "backup"},
	})
	if err != nil || hbCheck.HeartbeatToken == "" {
		t.Fatalf("Save heartbeat check failed: err=%v check=%+v", err, hbCheck)
	}
	if _, err := svc.RecordHeartbeat(ctx, hbCheck.HeartbeatToken, "10.0.0.5", "ok"); err != nil {
		t.Fatalf("RecordHeartbeat failed: %v", err)
	}
	n, err := svc.BatchAction(ctx, BatchInput{IDs: []string{hbCheck.ID}, Action: "set_tags", Tags: []string{"prod", "core"}})
	if err != nil || n != 1 {
		t.Fatalf("BatchAction set_tags failed: n=%d err=%v", n, err)
	}
	page, err := svc.SaveStatusPage(ctx, StatusPage{Title: "Core Status", Checks: []string{hbCheck.ID}, Enabled: true}, false)
	if err != nil {
		t.Fatalf("SaveStatusPage failed: %v", err)
	}
	svg, err := svc.RenderBadgeSVG(ctx, page.Token)
	if err != nil || !strings.Contains(string(svg), "<svg") || !strings.Contains(string(svg), "Core Status") {
		t.Fatalf("RenderBadgeSVG failed: err=%v svg=%s", err, string(svg))
	}
	pub, err := svc.PublicSummary(ctx, page.Token)
	if err != nil || pub.Overall != "operational" || len(pub.Checks) != 1 {
		t.Fatalf("PublicSummary failed: err=%v pub=%+v", err, pub)
	}

	// 5. P95 / P99 summary calculation
	sum := summarize([]Result{
		{NodeName: "a", OK: true, Latency: 10},
		{NodeName: "b", OK: true, Latency: 20},
		{NodeName: "c", OK: true, Latency: 30},
		{NodeName: "d", OK: true, Latency: 200},
	})
	if sum.P95Ms < 30 || sum.P99Ms != 200 {
		t.Fatalf("unexpected P95/P99: %+v", sum)
	}
}
