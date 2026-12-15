package web

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/auth"
	v8server "github.com/dapenginfo/server-panel-v4/internal/server"
)

func TestReauthRequiredRoutes(t *testing.T) {
	for _, item := range []struct {
		method, path string
		want         bool
	}{
		{http.MethodPost, "/api/v8/account/api-tokens", true},
		{http.MethodGet, "/api/v8/account/api-tokens", false},
		{http.MethodPost, "/api/v8/mcp/tokens", true},
		{http.MethodPut, "/api/v8/settings/security", true},
		{http.MethodPost, "/api/v8/users", true},
		{http.MethodGet, "/api/v8/users", false},
		{http.MethodPut, "/api/v8/users/u1/password", true},
		{http.MethodDelete, "/api/v8/hosts/h1", true},
		{http.MethodDelete, "/api/v8/hosts/h1/files/trash/x", false},
		{http.MethodPost, "/api/v8/account/reauth", false},
		{http.MethodPut, "/api/v8/account/password", false},
		{http.MethodPost, "/api/v8/account/email", true},
		{http.MethodPost, "/api/v8/account/mfa/recovery-codes", true},
		{http.MethodDelete, "/api/v8/account/email", false},
		{http.MethodPut, "/api/v8/settings/mail", true},
		{http.MethodPost, "/api/v8/settings/mail/test", false},
		{http.MethodPost, "/api/v8/account/passkeys/register", true},
		{http.MethodDelete, "/api/v8/account/passkeys/pk1", true},
		{http.MethodPost, "/api/v8/account/passkeys", false},
		{http.MethodPut, "/api/v8/account/passkeys/pk1", false},
		{http.MethodPost, "/api/v8/ai/remedy/ladder", true},
		{http.MethodGet, "/api/v8/ai/remedy/track", false},
	} {
		if got := reauthRequired(item.path, item.method); got != item.want {
			t.Errorf("%s %s: got %v", item.method, item.path, got)
		}
	}
}

func TestWithReauth(t *testing.T) {
	memory := auth.NewMemoryStore()
	memory.AddUser(auth.User{ID: "u1", Username: "owner", Password: "pw", Role: "admin", Enabled: true})
	service := auth.NewService(memory, time.Hour)
	session, _, err := service.Login(context.Background(), "owner", "pw")
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{}
	s.services.Auth = service
	allow := func(context.Context, v8server.Principal, *http.Request) error { return nil }
	check := s.withReauth(allow)
	principal := v8server.Principal{ID: "u1", Role: "admin"}
	request := func(cookie, bearer string) *http.Request {
		r := httptest.NewRequest(http.MethodPost, "/api/v8/account/api-tokens", nil)
		if cookie != "" {
			r.AddCookie(&http.Cookie{Name: sessionCookie, Value: cookie})
		}
		if bearer != "" {
			r.Header.Set("Authorization", "Bearer "+bearer)
		}
		return r
	}
	if err := check(context.Background(), principal, request(session.Token, "")); err != nil {
		t.Fatalf("fresh sign-in should pass: %v", err)
	}
	if err := check(context.Background(), principal, request("stale-token", "")); !errors.Is(err, v8server.ErrReauthRequired) {
		t.Fatalf("unverified session: %v", err)
	}
	if err := check(context.Background(), principal, request("", "")); !errors.Is(err, v8server.ErrReauthRequired) {
		t.Fatalf("no session: %v", err)
	}
	apiPrincipal := principal
	apiPrincipal.AuthMethod = "apitoken"
	if err := check(context.Background(), apiPrincipal, request("", "spk_example")); err != nil {
		t.Fatalf("API tokens are exempt: %v", err)
	}
	if err := check(context.Background(), principal, request("stale-token", "spk_spoofed")); !errors.Is(err, v8server.ErrReauthRequired) {
		t.Fatalf("spoofed Authorization header on session principal must not bypass reauth: %v", err)
	}
	ai := request(session.Token, "").WithContext(context.WithValue(context.Background(), aiCallerKey{}, inProcessCaller{principal: principal, via: "AI"}))
	if err := check(context.Background(), principal, ai); !errors.Is(err, v8server.ErrReauthRequired) {
		t.Fatalf("the assistant must send the user to the page: %v", err)
	}
	denied := s.withReauth(func(context.Context, v8server.Principal, *http.Request) error {
		return errors.New("admin access required")
	})
	if err := denied(context.Background(), principal, request("stale-token", "")); err == nil || errors.Is(err, v8server.ErrReauthRequired) {
		t.Fatalf("permission comes first: %v", err)
	}
}

func TestOnlyTheRestoreDrillDeletesItsOwnMachineWithoutReauth(t *testing.T) {
	s := &Server{}
	check := s.withReauth(func(context.Context, v8server.Principal, *http.Request) error { return nil })
	principal := v8server.Principal{ID: "u1", Role: "admin"}
	drillHosts.add("drill-host-1")
	defer drillHosts.remove("drill-host-1")
	call := func(via, hostID string) error {
		r := httptest.NewRequest(http.MethodDelete, "/api/v8/hosts/"+hostID, nil)
		r = r.WithContext(context.WithValue(context.Background(), aiCallerKey{}, inProcessCaller{principal: principal, via: via}))
		return check(context.Background(), principal, r)
	}
	if err := call(drillCaller, "drill-host-1"); err != nil {
		t.Fatalf("the drill removes its machine: %v", err)
	}
	if err := call(drillCaller, "web-1"); !errors.Is(err, v8server.ErrReauthRequired) {
		t.Fatalf("the drill may not delete another host: %v", err)
	}
	if err := call("AI", "drill-host-1"); !errors.Is(err, v8server.ErrReauthRequired) {
		t.Fatalf("the assistant still needs the owner: %v", err)
	}
}
