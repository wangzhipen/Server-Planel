package web

import (
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/aiauto"
)

func TestAITaskWebhookRefusesTheSameWayAndAcceptsSigned(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	defer db.Close()
	automation := &aiauto.Service{AI: ai.NewService(db, ai.Config{})}
	ctx := context.Background()
	tasks, err := automation.SaveTasks(ctx, []aiauto.Task{{Name: "hook", Prompt: "check", Trigger: aiauto.TriggerWebhook, Enabled: true}}, "admin")
	if err != nil {
		t.Fatal(err)
	}
	secret, err := automation.RotateWebhook(ctx, tasks[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	server := &Server{services: Services{AIAutomation: automation}}
	send := func(method, path, timestamp, signature, body string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(method, path, strings.NewReader(body))
		request.Header.Set("X-Panel-Timestamp", timestamp)
		request.Header.Set("X-Panel-Signature", signature)
		record := httptest.NewRecorder()
		server.aiTaskWebhook(record, request)
		return record
	}
	now := strconv.FormatInt(time.Now().Unix(), 10)
	body := `{"event":"deploy failed"}`
	if record := send(http.MethodGet, "/hooks/ai/"+tasks[0].ID, now, "", ""); record.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET: %d", record.Code)
	}
	unknown := send(http.MethodPost, "/hooks/ai/task-unknown", now, "sha256="+aiauto.WebhookSignature(secret, now, []byte(body)), body)
	unsigned := send(http.MethodPost, "/hooks/ai/"+tasks[0].ID, now, "sha256=deadbeef", body)
	if unknown.Code != http.StatusForbidden || unsigned.Code != http.StatusForbidden || unknown.Body.String() != unsigned.Body.String() {
		t.Fatalf("refusals differ: %d %q / %d %q", unknown.Code, unknown.Body.String(), unsigned.Code, unsigned.Body.String())
	}
	if record := send(http.MethodPost, "/hooks/ai/"+tasks[0].ID, now, "sha256="+aiauto.WebhookSignature(secret, now, []byte(body)), body); record.Code != http.StatusAccepted {
		t.Fatalf("signed: %d %s", record.Code, record.Body.String())
	}
}
