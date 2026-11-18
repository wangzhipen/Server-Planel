package web

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/duty"
	"github.com/dapenginfo/server-panel-v4/internal/security"
	_ "modernc.org/sqlite"
)

func TestAuditDetectionInvestigationAndPackages(t *testing.T) {
	t.Setenv("PANEL_CREDENTIAL_ENCRYPTION_KEY", "MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=")
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	defer db.Close()
	services := NewTestServices()
	services.Database = db
	server := NewServer(services)
	if server.services.AuditRules == nil || server.services.AuditCases == nil {
		t.Fatal("detection is not wired")
	}
	ctx := context.Background()
	at := time.Now().UTC().Add(-5 * time.Minute)
	events := []protocol.LogEvent{}
	for i := 0; i < 22; i++ {
		events = append(events, protocol.LogEvent{Source: "journald", Seq: int64(i + 1), Kind: "login_failure", Time: at.Add(time.Duration(i) * time.Second).Format(time.RFC3339Nano), Actor: "root", Origin: "198.51.100.4", Outcome: "failure"})
	}
	events = append(events, protocol.LogEvent{Source: "journald", Seq: 23, Kind: "login_success", Time: at.Add(time.Minute).Format(time.RFC3339Nano), Actor: "deploy", Origin: "198.51.100.4", Outcome: "success"})
	if _, err = server.services.LogAudit.Ingest(ctx, "host-1", []protocol.LogSourceState{{Source: "journald", Epoch: "e1"}}, events); err != nil {
		t.Fatal(err)
	}
	// An integrity change nobody made through the panel.
	server.services.Security.IntegrityChanged(ctx, "host-1", []security.IntegrityChange{{Kind: "file", Change: "changed", Item: "/etc/ssh/sshd_config"}}, at)

	session, _, err := services.Auth.Login(ctx, "admin", "correct-password")
	if err != nil {
		t.Fatal(err)
	}
	call := func(method, path string, body any) *httptest.ResponseRecorder {
		raw, _ := json.Marshal(body)
		request := httptest.NewRequest(method, path, bytes.NewReader(raw))
		request.Header.Set("Content-Type", "application/json")
		request.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
		response := httptest.NewRecorder()
		server.ServeHTTP(response, request)
		return response
	}
	response := call(http.MethodGet, "/api/v8/audit/findings?days=7", nil)
	var findings struct {
		Findings []struct {
			ID    string `json:"id"`
			Rule  string `json:"rule"`
			Route string `json:"route"`
		} `json:"findings"`
	}
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &findings) != nil {
		t.Fatalf("findings %d: %s", response.Code, response.Body.String())
	}
	rules := map[string]string{}
	for _, item := range findings.Findings {
		rules[item.Rule] = item.ID
	}
	for _, rule := range []string{"brute_force", "fail_then_success", "integrity_outside"} {
		if rules[rule] == "" {
			t.Fatalf("rule %s did not fire: %s", rule, response.Body.String())
		}
	}
	// Decide findings reach the duty card.
	items, err := auditFindingItems(ctx, server.services.AuditRules, func(id string) string { return id }, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[string]bool{}
	for _, item := range items {
		kinds[item.Kind] = true
	}
	if !kinds[duty.KindAuditFailSuccess] || !kinds[duty.KindAuditIntegrity] {
		t.Fatalf("duty items: %+v", items)
	}

	if response = call(http.MethodPut, "/api/v8/audit/rules", map[string]any{"rules": map[string]any{"brute_force": map[string]any{"enabled": true, "threshold": 0, "window": 10}}}); response.Code != http.StatusBadRequest {
		t.Fatalf("bad threshold %d", response.Code)
	}
	response = call(http.MethodPost, "/api/v8/audit/investigations", map[string]any{"name": "SSH brute force", "hostIds": []string{"host-1"}, "from": at.Add(-time.Hour).Format(time.RFC3339), "to": time.Now().Add(time.Hour).Format(time.RFC3339)})
	var created struct {
		Investigation struct {
			ID string `json:"id"`
		} `json:"investigation"`
	}
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &created) != nil {
		t.Fatalf("create %d: %s", response.Code, response.Body.String())
	}
	id := created.Investigation.ID
	response = call(http.MethodPost, "/api/v8/audit/investigations/"+id+"/items", map[string]any{"items": []map[string]any{{"layer": "finding", "refId": rules["brute_force"], "hostId": "host-1", "at": at.Format(time.RFC3339), "summary": "brute force"}}})
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"layer":"finding"`) {
		t.Fatalf("add items %d: %s", response.Code, response.Body.String())
	}
	response = call(http.MethodGet, "/api/v8/audit/investigations/"+id+"/evidence", nil)
	if response.Code != http.StatusOK || response.Header().Get("Content-Type") != "application/zip" {
		t.Fatalf("evidence %d %s", response.Code, response.Header().Get("Content-Type"))
	}
	pack := response.Body.Bytes()
	check := func(data []byte) string {
		var form bytes.Buffer
		writer := multipart.NewWriter(&form)
		part, _ := writer.CreateFormFile("file", "evidence.zip")
		_, _ = io.Copy(part, bytes.NewReader(data))
		writer.Close()
		request := httptest.NewRequest(http.MethodPost, "/api/v8/audit/evidence/verify", &form)
		request.Header.Set("Content-Type", writer.FormDataContentType())
		request.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
		response := httptest.NewRecorder()
		server.ServeHTTP(response, request)
		return strconv.Itoa(response.Code) + " " + response.Body.String()
	}
	if result := check(pack); !strings.HasPrefix(result, "200") || !strings.Contains(result, `"intact":true`) || !strings.Contains(result, `"signature":"valid"`) {
		t.Fatalf("verify: %s", result)
	}
	if result := check([]byte("not a zip")); !strings.HasPrefix(result, "400") {
		t.Fatalf("garbage: %s", result)
	}
	response = call(http.MethodGet, "/api/v8/audit/compliance-pack", nil)
	if response.Code != http.StatusOK || !bytes.Contains(response.Body.Bytes(), []byte("chain-verification.json")) {
		t.Fatalf("compliance %d", response.Code)
	}
	response = call(http.MethodGet, "/api/v8/audit/report", nil)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"failedOrigins"`) {
		t.Fatalf("report %d: %s", response.Code, response.Body.String())
	}
	response = call(http.MethodGet, "/api/v8/audit/report/html?lang=en", nil)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "Weekly audit report") {
		t.Fatalf("report html %d", response.Code)
	}
}
