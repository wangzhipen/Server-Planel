package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/settings"
)

func qrSignIn(t *testing.T, server *Server, address string, remember bool) *http.Cookie {
	t.Helper()
	form := url.Values{"username": {"admin"}, "password": {"correct-password"}}
	if remember {
		form.Set("remember", "1")
	}
	request := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(form.Encode()))
	request.RemoteAddr = address
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	response := httptest.NewRecorder()
	server.ServeHTTP(response, request)
	if response.Code != http.StatusFound || len(response.Result().Cookies()) != 1 {
		t.Fatalf("sign-in failed: %d %s", response.Code, response.Body.String())
	}
	return response.Result().Cookies()[0]
}

func TestRememberMeChoosesThePersistentCookie(t *testing.T) {
	server := NewServer(NewTestServices())
	if cookie := qrSignIn(t, server, "198.51.100.30:1", true); cookie.Expires.IsZero() {
		t.Fatal("keep me signed in must set a persistent cookie")
	}
	if cookie := qrSignIn(t, server, "198.51.100.31:1", false); !cookie.Expires.IsZero() || cookie.MaxAge != 0 {
		t.Fatalf("without keep me signed in the cookie must end with the browser: %+v", cookie)
	}
}

type qrStart struct {
	ID     string `json:"id"`
	URL    string `json:"url"`
	Number int    `json:"number"`
}

func startQR(t *testing.T, server *Server, address string) (qrStart, *http.Cookie) {
	t.Helper()
	request := httptest.NewRequest(http.MethodPost, "/login/qr/start", nil)
	request.RemoteAddr = address
	response := httptest.NewRecorder()
	server.ServeHTTP(response, request)
	var started qrStart
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &started) != nil || started.ID == "" || len(response.Result().Cookies()) != 1 {
		t.Fatalf("start: %d %s", response.Code, response.Body.String())
	}
	if !strings.HasSuffix(started.URL, "/login/qr/approve?c="+started.ID) || started.Number < 10 || started.Number > 99 {
		t.Fatalf("start = %+v", started)
	}
	return started, response.Result().Cookies()[0]
}

func pollQR(t *testing.T, server *Server, address string, id string, cookie *http.Cookie) (map[string]any, *httptest.ResponseRecorder) {
	t.Helper()
	request := httptest.NewRequest(http.MethodGet, "/login/qr/status?id="+id+"&remember=1", nil)
	request.RemoteAddr = address
	if cookie != nil {
		request.AddCookie(cookie)
	}
	response := httptest.NewRecorder()
	server.ServeHTTP(response, request)
	var body map[string]any
	_ = json.Unmarshal(response.Body.Bytes(), &body)
	return body, response
}

var csrfField = regexp.MustCompile(`name="csrf" value="([0-9a-f]+)"`)

func approveQR(t *testing.T, server *Server, session *http.Cookie, id string, choice int, decision string) string {
	t.Helper()
	page := httptest.NewRequest(http.MethodGet, "/login/qr/approve?c="+id, nil)
	page.RemoteAddr = "203.0.113.9:1"
	page.AddCookie(session)
	shown := httptest.NewRecorder()
	server.ServeHTTP(shown, page)
	match := csrfField.FindStringSubmatch(shown.Body.String())
	if match == nil {
		t.Fatalf("approval page has no form: %s", shown.Body.String())
	}
	form := url.Values{"c": {id}, "csrf": {match[1]}, "choice": {strconv.Itoa(choice)}, "decision": {decision}}
	post := httptest.NewRequest(http.MethodPost, "/login/qr/approve", strings.NewReader(form.Encode()))
	post.RemoteAddr = "203.0.113.9:1"
	post.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	post.AddCookie(session)
	result := httptest.NewRecorder()
	server.ServeHTTP(result, post)
	return result.Body.String()
}

// qrServices turns QR sign-in on; it is off by default.
func qrServices(t *testing.T) Services {
	t.Helper()
	services := NewTestServices()
	services.Settings = settings.NewService(gateStore{})
	if _, err := services.Settings.SaveLoginPageSettings(context.Background(), settings.LoginPage{QRLogin: true}); err != nil {
		t.Fatal(err)
	}
	return services
}

func TestQRSignIn(t *testing.T) {
	server := NewServer(qrServices(t))
	phone := qrSignIn(t, server, "203.0.113.9:1", true)
	const desktop = "198.51.100.40:5000"

	// A wrong number refuses the request.
	started, browser := startQR(t, server, desktop)
	if status, _ := pollQR(t, server, desktop, started.ID, browser); status["status"] != "pending" {
		t.Fatalf("status = %v", status)
	}
	wrong := started.Number + 1
	if wrong > 99 {
		wrong = 10
	}
	if page := approveQR(t, server, phone, started.ID, wrong, "approve"); !strings.Contains(page, "数字不匹配") {
		t.Fatalf("mismatch page: %s", page)
	}
	if status, _ := pollQR(t, server, desktop, started.ID, browser); status["status"] != "denied" {
		t.Fatalf("after a mismatch: %v", status)
	}

	// The right number signs the waiting browser in - only that browser.
	started, browser = startQR(t, server, desktop)
	if page := approveQR(t, server, phone, started.ID, started.Number, "approve"); !strings.Contains(page, "已确认") {
		t.Fatalf("approval page: %s", page)
	}
	if status, _ := pollQR(t, server, desktop, started.ID, nil); status["status"] == "approved" {
		t.Fatal("a browser without the request cookie was signed in")
	}
	if status, _ := pollQR(t, server, "192.0.2.1:1", started.ID, browser); status["status"] == "approved" {
		t.Fatal("another address was signed in")
	}
	status, response := pollQR(t, server, desktop, started.ID, browser)
	if status["status"] != "approved" {
		t.Fatalf("approved status: %v", status)
	}
	var session *http.Cookie
	for _, cookie := range response.Result().Cookies() {
		if cookie.Name == server.sessionCookieName(httptest.NewRequest(http.MethodGet, "/", nil)) && cookie.Value != "" {
			session = cookie
		}
	}
	if session == nil {
		t.Fatalf("no session cookie: %v", response.Result().Cookies())
	}
	if _, err := server.services.Auth.CurrentUser(httptest.NewRequest(http.MethodGet, "/", nil).Context(), session.Value); err != nil {
		t.Fatalf("issued session is not valid: %v", err)
	}
	if again, _ := pollQR(t, server, desktop, started.ID, browser); again["status"] == "approved" {
		t.Fatal("an approval was used twice")
	}

	// Without a session the phone is asked to sign in first.
	started, _ = startQR(t, server, desktop)
	anonymous := httptest.NewRecorder()
	server.ServeHTTP(anonymous, httptest.NewRequest(http.MethodGet, "/login/qr/approve?c="+started.ID, nil))
	if !strings.Contains(anonymous.Body.String(), "请先在这台设备上登录") {
		t.Fatalf("anonymous approval page: %s", anonymous.Body.String())
	}
}
