package web

import (
	"crypto/sha256"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/auth"
)

func TestSSOClientStartNeedsSingleSignOn(t *testing.T) {
	server := NewServer(NewTestServices())
	recorder := httptest.NewRecorder()
	server.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, ssoClientStartPath, nil))
	if recorder.Code != http.StatusNotFound || len(recorder.Result().Cookies()) != 0 {
		t.Fatalf("start while single sign-on is off: status=%d cookies=%v", recorder.Code, recorder.Result().Cookies())
	}
	// A provider link naming a hand-off that does not exist is refused
	// before the provider (here single sign-on is off, so 404 first).
	if server.pendingClient("0123456789abcdef0123456789abcdef") {
		t.Fatal("an unknown hand-off counts as pending")
	}
}

func seedSSOClient(t *testing.T, server *Server, ip string) (id, secret string, number int) {
	t.Helper()
	id, secret, number = randomHex(16), randomHex(32), 42
	if !server.ssoClients.put(id, &ssoClientLogin{waiting: sha256.Sum256([]byte(secret)), number: number, choices: []int{17, 42, 88}, created: time.Now(), ip: ip, status: qrStatusPending}) {
		t.Fatal("put")
	}
	return id, secret, number
}

func clientStatus(server *Server, id, secret string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodGet, ssoClientStatusPath+"?id="+id, nil)
	if secret != "" {
		request.AddCookie(&http.Cookie{Name: ssoClientCookie + id[:12], Value: secret})
	}
	recorder := httptest.NewRecorder()
	server.ssoClientStatus(recorder, request)
	return recorder
}

// approveToken reads the approval token the browser page carries.
func approveToken(t *testing.T, body string) string {
	t.Helper()
	marker := `name="t" value="`
	at := strings.Index(body, marker)
	if at < 0 {
		t.Fatalf("no approval token on the page: %s", body)
	}
	rest := body[at+len(marker):]
	return rest[:strings.Index(rest, `"`)]
}

func approve(server *Server, id, token, decision string, choice int) string {
	form := url.Values{"c": {id}, "t": {token}, "decision": {decision}, "choice": {strconv.Itoa(choice)}}
	request := httptest.NewRequest(http.MethodPost, ssoClientApprovePath, strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	recorder := httptest.NewRecorder()
	server.ssoClientApprove(recorder, request)
	return recorder.Body.String()
}

func TestSSOClientHandOff(t *testing.T) {
	server := NewServer(NewTestServices())
	probe := httptest.NewRequest(http.MethodGet, "/", nil)
	ip := server.services.ProxyPolicy.ClientAddress(probe)
	id, secret, number := seedSSOClient(t, server, ip)
	if !server.pendingClient(id) {
		t.Fatal("a fresh hand-off is not pending")
	}

	if got := clientStatus(server, id, ""); got.Code != http.StatusForbidden {
		t.Fatalf("status without the client's cookie: %d", got.Code)
	}
	if got := clientStatus(server, id, "wrong").Body.String(); !strings.Contains(got, `"invalid"`) {
		t.Fatalf("status with someone else's cookie: %s", got)
	}
	if got := clientStatus(server, id, secret).Body.String(); !strings.Contains(got, `"pending"`) {
		t.Fatalf("status before the provider: %s", got)
	}

	page := httptest.NewRecorder()
	server.ssoClientIdentified(page, httptest.NewRequest(http.MethodGet, ssoCallbackPath, nil), id, auth.ExternalIdentity{Username: "alice"}, auth.ExternalPolicy{})
	body := page.Body.String()
	if !strings.Contains(body, "alice") || !strings.Contains(body, `value="42"`) {
		t.Fatalf("number check page: %s", body)
	}
	if server.pendingClient(id) {
		t.Fatal("an identified hand-off can still be started again")
	}
	if got := clientStatus(server, id, secret).Body.String(); !strings.Contains(got, `"identified":true`) {
		t.Fatalf("status after the provider: %s", got)
	}
	token := approveToken(t, body)
	if got := approve(server, id, "forged", "approve", number); !strings.Contains(got, "已失效") {
		t.Fatalf("approval with a forged token: %s", got)
	}
	if got := approve(server, id, token, "approve", 17); !strings.Contains(got, "数字不匹配") {
		t.Fatalf("wrong number: %s", got)
	}
	if got := clientStatus(server, id, secret).Body.String(); !strings.Contains(got, `"denied"`) {
		t.Fatalf("status after a wrong number: %s", got)
	}
	// A refused hand-off cannot be approved afterwards.
	if got := approve(server, id, token, "approve", number); !strings.Contains(got, "已失效") {
		t.Fatalf("approval after refusal: %s", got)
	}
}

func TestSSOClientApprovedThenSignInRefused(t *testing.T) {
	// The memory auth store cannot link outside identities, so the waiting
	// client is told the sign-in failed and receives no session.
	server := NewServer(NewTestServices())
	ip := server.services.ProxyPolicy.ClientAddress(httptest.NewRequest(http.MethodGet, "/", nil))
	id, secret, number := seedSSOClient(t, server, ip)
	page := httptest.NewRecorder()
	server.ssoClientIdentified(page, httptest.NewRequest(http.MethodGet, ssoCallbackPath, nil), id, auth.ExternalIdentity{Username: "alice"}, auth.ExternalPolicy{})
	if got := approve(server, id, approveToken(t, page.Body.String()), "approve", number); !strings.Contains(got, "已确认") {
		t.Fatalf("approval: %s", got)
	}
	status := clientStatus(server, id, secret)
	if !strings.Contains(status.Body.String(), `"failed"`) {
		t.Fatalf("status: %s", status.Body.String())
	}
	for _, cookie := range status.Result().Cookies() {
		if cookie.MaxAge >= 0 {
			t.Fatalf("a refused sign-in set a cookie: %+v", cookie)
		}
	}
	// The hand-off is used up.
	if got := clientStatus(server, id, secret).Body.String(); !strings.Contains(got, `"used"`) {
		t.Fatalf("second status: %s", got)
	}
}

func TestSSOClientFailedAtProvider(t *testing.T) {
	server := NewServer(NewTestServices())
	ip := server.services.ProxyPolicy.ClientAddress(httptest.NewRequest(http.MethodGet, "/", nil))
	id, secret, _ := seedSSOClient(t, server, ip)
	server.ssoClientFailed(id, "你的账号所在的组没有分配面板角色，请联系管理员。")
	if got := clientStatus(server, id, secret).Body.String(); !strings.Contains(got, `"failed"`) || !strings.Contains(got, "没有分配面板角色") {
		t.Fatalf("status: %s", got)
	}
}

func TestSSOClientStatusOtherAddress(t *testing.T) {
	server := NewServer(NewTestServices())
	id, secret, _ := seedSSOClient(t, server, "203.0.113.9")
	if got := clientStatus(server, id, secret).Body.String(); !strings.Contains(got, `"invalid"`) {
		t.Fatalf("status from another address: %s", got)
	}
}
