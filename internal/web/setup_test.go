package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/auth"
	"github.com/dapenginfo/server-panel-v4/internal/migration"
	"github.com/dapenginfo/server-panel-v4/internal/settings"
)

// emptyPanel is a panel with a real account store and no account yet.
func emptyPanel(t *testing.T) (*Server, *auth.Service, *settings.Service) {
	t.Helper()
	db, err := migration.Open(filepath.Join(t.TempDir(), "setup.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	services := NewTestServices()
	services.Auth = auth.NewService(auth.NewSQLiteStore(db.Database()), time.Hour)
	services.Settings = settings.NewService(gateStore{})
	return NewServer(services), services.Auth, services.Settings
}

var setupFormField = regexp.MustCompile(`name="form" value="([A-Z0-9-]+)"`)

func openSetup(t *testing.T, server *Server, address string) (string, *http.Cookie, string) {
	t.Helper()
	request := httptest.NewRequest(http.MethodGet, "/setup", nil)
	request.RemoteAddr = address
	response := httptest.NewRecorder()
	server.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("setup page: %d", response.Code)
	}
	match := setupFormField.FindStringSubmatch(response.Body.String())
	if match == nil || len(response.Result().Cookies()) == 0 {
		t.Fatalf("setup page has no form token: %s", response.Body.String())
	}
	return response.Body.String(), response.Result().Cookies()[0], match[1]
}

func postSetup(server *Server, address string, cookie *http.Cookie, form url.Values) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodPost, "/setup", strings.NewReader(form.Encode()))
	request.RemoteAddr = address
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if cookie != nil {
		request.AddCookie(cookie)
	}
	response := httptest.NewRecorder()
	server.ServeHTTP(response, request)
	return response
}

func TestSignInSendsAnEmptyPanelToSetup(t *testing.T) {
	server, _, _ := emptyPanel(t)
	request := httptest.NewRequest(http.MethodGet, "/login", nil)
	response := httptest.NewRecorder()
	server.ServeHTTP(response, request)
	if response.Code != http.StatusFound || response.Header().Get("Location") != "/setup" {
		t.Fatalf("empty panel sign-in = %d %q, want redirect to /setup", response.Code, response.Header().Get("Location"))
	}
}

func TestLocalSetupCreatesTheAdministratorAndSignsIn(t *testing.T) {
	server, accounts, _ := emptyPanel(t)
	const local = "172.17.0.1:40000" // Docker Desktop's gateway
	page, cookie, token := openSetup(t, server, local)
	if strings.Contains(page, `name="code"`) {
		t.Fatal("a local browser must not be asked for the setup code")
	}
	form := url.Values{"form": {token}, "mode": {"personal"}, "username": {"owner"}, "password": {"Correct-horse-9"}, "confirm": {"Correct-horse-9"}}
	response := postSetup(server, local, cookie, form)
	if response.Code != http.StatusSeeOther || response.Header().Get("Location") != "/" {
		t.Fatalf("setup = %d %q: %s", response.Code, response.Header().Get("Location"), response.Body.String())
	}
	signedIn := false
	for _, c := range response.Result().Cookies() {
		if (c.Name == sessionCookie || c.Name == httpSessionCookie) && c.Value != "" {
			signedIn = true
		}
	}
	if !signedIn {
		t.Fatal("setup must sign the new administrator in")
	}
	if has, err := accounts.HasUsers(context.Background()); err != nil || !has {
		t.Fatalf("administrator not created: %v %v", has, err)
	}
	// The page is gone once an account exists.
	again := httptest.NewRequest(http.MethodGet, "/setup", nil)
	again.RemoteAddr = local
	done := httptest.NewRecorder()
	server.ServeHTTP(done, again)
	if done.Code != http.StatusFound || done.Header().Get("Location") != "/login" {
		t.Fatalf("setup after the first account = %d %q", done.Code, done.Header().Get("Location"))
	}
}

func TestRemoteSetupNeedsTheCodeFromTheLog(t *testing.T) {
	server, accounts, _ := emptyPanel(t)
	const remote = "203.0.113.50:1234"
	page, cookie, token := openSetup(t, server, remote)
	if !strings.Contains(page, `name="code"`) {
		t.Fatal("a browser from the internet must be asked for the setup code")
	}
	form := url.Values{"form": {token}, "username": {"owner"}, "password": {"Correct-horse-9"}, "confirm": {"Correct-horse-9"}, "code": {"WRONG-CODE"}}
	if response := postSetup(server, remote, cookie, form); response.Code != http.StatusForbidden {
		t.Fatalf("wrong code = %d", response.Code)
	}
	if has, _ := accounts.HasUsers(context.Background()); has {
		t.Fatal("a wrong code created an account")
	}
	form.Set("code", strings.ToLower(server.setupCode()))
	if response := postSetup(server, remote, cookie, form); response.Code != http.StatusSeeOther {
		t.Fatalf("right code = %d: %s", response.Code, response.Body.String())
	}
}

func TestSetupRefusesAPostWithoutItsFormCookie(t *testing.T) {
	server, accounts, _ := emptyPanel(t)
	_, _, token := openSetup(t, server, "127.0.0.1:1")
	form := url.Values{"form": {token}, "username": {"owner"}, "password": {"Correct-horse-9"}, "confirm": {"Correct-horse-9"}}
	// Another site posting from the person's browser has no same-site cookie.
	if response := postSetup(server, "127.0.0.1:1", nil, form); response.Code != http.StatusBadRequest {
		t.Fatalf("post without the form cookie = %d", response.Code)
	}
	if has, _ := accounts.HasUsers(context.Background()); has {
		t.Fatal("a cross-site post created an account")
	}
}

func TestTeamSetupTurnsOnTeamSignIn(t *testing.T) {
	server, _, config := emptyPanel(t)
	_, cookie, token := openSetup(t, server, "10.0.0.5:1")
	form := url.Values{"form": {token}, "mode": {"team"}, "username": {"lead"}, "password": {"Correct-horse-9"}, "confirm": {"Correct-horse-9"}}
	if response := postSetup(server, "10.0.0.5:1", cookie, form); response.Code != http.StatusSeeOther {
		t.Fatalf("team setup = %d: %s", response.Code, response.Body.String())
	}
	login, _ := config.LoginPageSettings(context.Background())
	modules, _ := config.Modules(context.Background())
	if !login.QRLogin || !modules.SSO || !modules.AuditKeep {
		t.Fatalf("team use: qr=%v sso=%v auditKeep=%v", login.QRLogin, modules.SSO, modules.AuditKeep)
	}
}

func TestSetupChecksPasswordsAndNames(t *testing.T) {
	server, accounts, _ := emptyPanel(t)
	_, cookie, token := openSetup(t, server, "127.0.0.1:1")
	for _, form := range []url.Values{
		{"form": {token}, "username": {"owner"}, "password": {"Correct-horse-9"}, "confirm": {"Other-horse-9"}},
		{"form": {token}, "username": {"bad name!"}, "password": {"Correct-horse-9"}, "confirm": {"Correct-horse-9"}},
		{"form": {token}, "username": {"owner"}, "password": {"short"}, "confirm": {"short"}},
	} {
		if response := postSetup(server, "127.0.0.1:1", cookie, form); response.Code != http.StatusBadRequest {
			t.Errorf("%v = %d, want 400", form, response.Code)
		}
	}
	if has, _ := accounts.HasUsers(context.Background()); has {
		t.Fatal("an invalid form created an account")
	}
}

func TestSetupBehindAProxyNeedsTheCodeForInternetVisitors(t *testing.T) {
	server, _, _ := emptyPanel(t)
	for header, value := range map[string]string{"X-Forwarded-For": "203.0.113.7", "X-Real-IP": "198.51.100.2", "Forwarded": "for=\"[2001:db8::1]:443\";proto=https"} {
		request := httptest.NewRequest(http.MethodGet, "/setup", nil)
		request.RemoteAddr = "172.18.0.3:5000" // the Compose nginx
		request.Header.Set(header, value)
		if server.setupFromLocal(request) {
			t.Errorf("%s: %s counted as local", header, value)
		}
	}
	request := httptest.NewRequest(http.MethodGet, "/setup", nil)
	request.RemoteAddr = "172.18.0.3:5000"
	request.Header.Set("X-Forwarded-For", "192.168.65.1")
	if !server.setupFromLocal(request) {
		t.Error("Docker Desktop's host address behind nginx must count as local")
	}
	t.Setenv("PANEL_SETUP_REQUIRE_CODE", "1")
	if server.setupFromLocal(request) {
		t.Error("PANEL_SETUP_REQUIRE_CODE=1 must ask for the code everywhere")
	}
}

func TestSetupCodeShape(t *testing.T) {
	code := newSetupCode()
	if !regexp.MustCompile(`^[A-Z2-9]{4}-[A-Z2-9]{4}$`).MatchString(code) {
		t.Fatalf("setup code %q", code)
	}
	if normaliseSetupCode(" abcd-efgh ") != "ABCDEFGH" {
		t.Fatal("setup code is compared without case, spaces or the dash")
	}
	for address, local := range map[string]bool{"127.0.0.1": true, "::1": true, "192.168.1.9": true, "100.100.1.1": true, "203.0.113.5": false, "8.8.8.8": false} {
		if setupLocal(address) != local {
			t.Errorf("setupLocal(%s) = %v", address, !local)
		}
	}
}
