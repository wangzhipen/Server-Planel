package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/auth"
	"github.com/dapenginfo/server-panel-v4/internal/notification"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/dapenginfo/server-panel-v4/internal/settings"
	"github.com/dapenginfo/server-panel-v4/internal/sysmail"
	"github.com/gin-gonic/gin"
)

type fixedChannels []notification.PublicChannel

func (f fixedChannels) List(context.Context) ([]notification.PublicChannel, error) { return f, nil }

type nopSender struct{ sent int }

func (n *nopSender) SendMailTo(context.Context, string, string, string, string, string) error {
	n.sent++
	return nil
}

func mailCaller(t *testing.T, configured bool) (func(method, path, body string) (int, map[string]any), *nopSender) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	store := settings.NewService(memorySettings{})
	sender := &nopSender{}
	handler := NewAccountHandler(&auth.Service{}, nil, nil, store, nil, nil, nil)
	handler.Mail = sysmail.New(store, sender)
	handler.MailChannels = fixedChannels{
		{Channel: notification.Channel{ID: "mail", Type: "email", Enabled: true}},
		{Channel: notification.Channel{ID: "off", Type: "email", Enabled: false}},
		{Channel: notification.Channel{ID: "robot", Type: "dingtalk", Enabled: true}},
	}
	if configured {
		if _, err := handler.Mail.Save(context.Background(), sysmail.Settings{ChannelID: "mail"}); err != nil {
			t.Fatal(err)
		}
	}
	return func(method, path, body string) (int, map[string]any) {
		engine := gin.New()
		group := engine.Group("/api/v8")
		group.Use(func(c *gin.Context) {
			c.Set("server.panel.principal", server.Principal{ID: "admin-1", Username: "admin", Role: "admin"})
			c.Next()
		})
		RegisterAccountRoutes(group, handler)
		record := httptest.NewRecorder()
		request := httptest.NewRequest(method, path, strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		engine.ServeHTTP(record, request)
		out := map[string]any{}
		_ = json.Unmarshal(record.Body.Bytes(), &out)
		return record.Code, out
	}, sender
}

func TestSystemMailOnlyUsesAnEnabledMailChannel(t *testing.T) {
	call, _ := mailCaller(t, false)
	if code, out := call(http.MethodGet, "/api/v8/settings/mail", ""); code != 200 || out["configured"] != false {
		t.Fatalf("initial: %d %v", code, out)
	}
	for _, id := range []string{"robot", "off", "missing"} {
		if code, out := call(http.MethodPut, "/api/v8/settings/mail", `{"channelId":"`+id+`"}`); code != http.StatusBadRequest {
			t.Fatalf("channel %s accepted: %d %v", id, code, out)
		}
	}
	if code, out := call(http.MethodPut, "/api/v8/settings/mail", `{"channelId":"mail"}`); code != 200 || out["configured"] != true {
		t.Fatalf("save: %d %v", code, out)
	}
	if code, out := call(http.MethodPut, "/api/v8/settings/mail", `{"channelId":""}`); code != 200 || out["configured"] != false {
		t.Fatalf("turn off: %d %v", code, out)
	}
}

func TestEmailChangeNeedsSystemMail(t *testing.T) {
	call, sender := mailCaller(t, false)
	if code, out := call(http.MethodPost, "/api/v8/account/email", `{"email":"new@example.com"}`); code != http.StatusConflict || out["message"] != sysmail.ErrNotConfigured.Error() {
		t.Fatalf("without system mail: %d %v", code, out)
	}
	// The test mail needs a channel too, and an address.
	if code, _ := call(http.MethodPost, "/api/v8/settings/mail/test", `{"to":"a@example.com"}`); code != http.StatusConflict {
		t.Fatalf("test without a channel: %d", code)
	}
	if sender.sent != 0 {
		t.Fatal("mail sent without a channel")
	}
}

func TestSystemMailTestSendsToTheGivenAddress(t *testing.T) {
	call, sender := mailCaller(t, true)
	if code, out := call(http.MethodPost, "/api/v8/settings/mail/test", `{"to":"a@example.com"}`); code != 200 {
		t.Fatalf("test: %d %v", code, out)
	}
	if code, _ := call(http.MethodPost, "/api/v8/settings/mail/test", `{"to":"nonsense"}`); code != http.StatusBadRequest {
		t.Fatalf("bad address: %d", code)
	}
	if sender.sent != 1 {
		t.Fatalf("sent=%d", sender.sent)
	}
}
