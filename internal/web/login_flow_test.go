package web

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestLoginRequiresOnlyUsernameAndPasswordAndSessionLifecycle(t *testing.T) {
	server := NewServer(NewTestServices())
	form := url.Values{"username": {"admin"}, "password": {"correct-password"}}
	request := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(form.Encode()))
	request.RemoteAddr = "198.51.100.25:1234"
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	response := httptest.NewRecorder()
	server.ServeHTTP(response, request)
	if response.Code != http.StatusFound || response.Header().Get("Location") != "/servers" || len(response.Result().Cookies()) != 1 {
		t.Fatalf("valid username/password login failed without captcha: status=%d location=%q cookies=%v body=%s", response.Code, response.Header().Get("Location"), response.Result().Cookies(), response.Body.String())
	}

	loggedIn := httptest.NewRequest(http.MethodGet, "/login", nil)
	loggedIn.AddCookie(response.Result().Cookies()[0])
	loggedIn.RemoteAddr = "198.51.100.25:1234"
	redirect := httptest.NewRecorder()
	server.ServeHTTP(redirect, loggedIn)
	if redirect.Code != http.StatusFound || redirect.Header().Get("Location") != "/servers" {
		t.Fatalf("authenticated user was sent back through login: status=%d location=%q", redirect.Code, redirect.Header().Get("Location"))
	}

	logout := httptest.NewRequest(http.MethodPost, "/logout", nil)
	logout.AddCookie(response.Result().Cookies()[0])
	logout.RemoteAddr = "198.51.100.25:1234"
	logoutResponse := httptest.NewRecorder()
	server.ServeHTTP(logoutResponse, logout)
	if logoutResponse.Code != http.StatusFound || logoutResponse.Header().Get("Location") != "/login" {
		t.Fatalf("logout did not return to login: status=%d location=%q", logoutResponse.Code, logoutResponse.Header().Get("Location"))
	}

	loginPage := httptest.NewRecorder()
	server.ServeHTTP(loginPage, httptest.NewRequest(http.MethodGet, "/login", nil))
	if loginPage.Code != http.StatusOK || strings.Contains(loginPage.Body.String(), "captcha") || strings.Contains(loginPage.Body.String(), "验证码") {
		t.Fatalf("login page after logout is unavailable or still contains captcha UI: status=%d", loginPage.Code)
	}

	loginAgain := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(form.Encode()))
	loginAgain.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	loginAgainResponse := httptest.NewRecorder()
	server.ServeHTTP(loginAgainResponse, loginAgain)
	if loginAgainResponse.Code != http.StatusFound || len(loginAgainResponse.Result().Cookies()) != 1 {
		t.Fatalf("login after logout failed: status=%d cookies=%v body=%s", loginAgainResponse.Code, loginAgainResponse.Result().Cookies(), loginAgainResponse.Body.String())
	}
}

func TestLoginWrongCredentialsPreserveUsernameAndNeverPassword(t *testing.T) {
	server := NewServer(NewTestServices())
	form := url.Values{"username": {"admin"}, "password": {"wrong-secret-value"}}
	request := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(form.Encode()))
	request.RemoteAddr = "198.51.100.25:1234"
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	response := httptest.NewRecorder()
	server.ServeHTTP(response, request)
	body := response.Body.String()
	if response.Code != http.StatusUnauthorized || !strings.Contains(body, `value="admin"`) || strings.Contains(body, "wrong-secret-value") || !strings.Contains(body, "用户名或密码错误") {
		t.Fatalf("credential failure feedback is incorrect: status=%d body=%s", response.Code, body)
	}
}

func TestLoginFailureDoesNotRevealWhetherUsernameExists(t *testing.T) {
	server := NewServer(NewTestServices())
	var messages []string
	for _, credentials := range []url.Values{
		{"username": {"admin"}, "password": {"wrong-password"}},
		{"username": {"unknown-user"}, "password": {"wrong-password"}},
	} {
		request := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(credentials.Encode()))
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		response := httptest.NewRecorder()
		server.ServeHTTP(response, request)
		if response.Code != http.StatusUnauthorized || len(response.Result().Cookies()) != 0 {
			t.Fatalf("invalid credentials produced a non-generic outcome: status=%d cookies=%v", response.Code, response.Result().Cookies())
		}
		body := response.Body.String()
		if !strings.Contains(body, `value="`+credentials.Get("username")+`"`) {
			t.Fatal("failed login did not retain the submitted username")
		}
		start := strings.Index(body, `<p id="password-error" class="form-error" role="alert" aria-live="polite">`)
		if start < 0 {
			t.Fatalf("generic credential feedback is missing: %s", body)
		}
		start += len(`<p id="password-error" class="form-error" role="alert" aria-live="polite">`)
		end := strings.Index(body[start:], "</p>")
		if end < 0 {
			t.Fatalf("credential feedback markup is incomplete: %s", body)
		}
		messages = append(messages, body[start:start+end])
	}
	if len(messages) != 2 || messages[0] != messages[1] {
		t.Fatalf("login feedback leaks whether an account exists: %q vs %q", messages[0], messages[1])
	}
}

func TestLoginRateLimitsRepeatedCredentialFailures(t *testing.T) {
	server := NewServer(NewTestServices())
	form := url.Values{"username": {"admin"}, "password": {"wrong-password"}}
	for attempt := 1; attempt <= 15; attempt++ {
		request := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(form.Encode()))
		request.RemoteAddr = "198.51.100.25:1234"
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		response := httptest.NewRecorder()
		server.ServeHTTP(response, request)
		if response.Code != http.StatusUnauthorized || len(response.Result().Cookies()) != 0 {
			t.Fatalf("credential failure %d returned status=%d cookies=%v", attempt, response.Code, response.Result().Cookies())
		}
	}

	limited := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(form.Encode()))
	limited.RemoteAddr = "198.51.100.25:1234"
	limited.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	limitedResponse := httptest.NewRecorder()
	server.ServeHTTP(limitedResponse, limited)
	if limitedResponse.Code != http.StatusTooManyRequests || len(limitedResponse.Result().Cookies()) != 0 || !strings.Contains(limitedResponse.Body.String(), "登录请求过于频繁") {
		t.Fatalf("repeated credential failures were not rate limited: status=%d cookies=%v body=%s", limitedResponse.Code, limitedResponse.Result().Cookies(), limitedResponse.Body.String())
	}
}

func TestLoginRateLimitSeparatesTrustedForwardedClients(t *testing.T) {
	services := NewTestServices()
	policy, err := ParseTrustedProxyPolicy("10.0.0.0/8")
	if err != nil {
		t.Fatal(err)
	}
	services.ProxyPolicy = policy
	server := NewServer(services)
	form := url.Values{"username": {"admin"}, "password": {"wrong-password"}}
	for attempt := 0; attempt < 15; attempt++ {
		request := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(form.Encode()))
		request.RemoteAddr = "10.0.0.2:443"
		request.Header.Set("X-Forwarded-For", "198.51.100.25, 10.0.0.2")
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		response := httptest.NewRecorder()
		server.ServeHTTP(response, request)
		if response.Code != http.StatusUnauthorized {
			t.Fatalf("forwarded client attempt %d returned status=%d", attempt+1, response.Code)
		}
	}

	otherClient := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(form.Encode()))
	otherClient.RemoteAddr = "10.0.0.2:443"
	otherClient.Header.Set("X-Forwarded-For", "198.51.100.26, 10.0.0.2")
	otherClient.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	response := httptest.NewRecorder()
	server.ServeHTTP(response, otherClient)
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("trusted proxy clients shared one login rate bucket: status=%d body=%s", response.Code, response.Body.String())
	}
}

func TestCaptchaEndpointsAreNoLongerExposed(t *testing.T) {
	server := NewServer(NewTestServices())
	for _, endpoint := range []string{"/login/captcha", "/login/captcha/new"} {
		response := httptest.NewRecorder()
		server.ServeHTTP(response, httptest.NewRequest(http.MethodGet, endpoint, nil))
		if response.Header().Get("Content-Type") == "image/png" || response.Header().Get("X-Captcha-Challenge") != "" {
			t.Errorf("removed captcha endpoint still issued a challenge: endpoint=%s headers=%v", endpoint, response.Header())
		}
	}
}

func TestLoginPageHasAccessibleResponsiveFormWithoutCaptchaOrCredentialPersistence(t *testing.T) {
	server := NewServer(NewTestServices())
	request := httptest.NewRequest(http.MethodGet, "/login", nil)
	response := httptest.NewRecorder()
	server.ServeHTTP(response, request)
	body, _ := io.ReadAll(response.Result().Body)
	page := string(body)
	for _, expected := range []string{`autocomplete="username"`, `autocomplete="current-password"`, `id="password-toggle"`, `prefers-color-scheme: dark`, `@media(max-width:880px)`, `id="login-submit"`, `CapsLock`, `name="remember"`, `/login/qrcode.js`} {
		if !strings.Contains(page, expected) {
			t.Errorf("login page missing %q", expected)
		}
	}
	// QR sign-in is off until turned on (team use or Settings).
	if strings.Contains(page, `id="tab-qr"`) {
		t.Error("QR sign-in tab shown although it is off by default")
	}
	for _, forbidden := range []string{"captcha", "验证码", "sessionStorage", "password.value"} {
		if strings.Contains(strings.ToLower(page), strings.ToLower(forbidden)) {
			t.Errorf("login page contains removed challenge or credential persistence marker %q", forbidden)
		}
	}
	// The page remembers preferences and, on request, the username - never
	// a password: every storage key it names is one of these.
	allowed := map[string]bool{"server-panel-panel-palette": true, "server-panel-theme": true, "server-panel-language": true, "server-panel-preferences": true, "server-panel-last-username": true, "server-panel-keep-signed-in": true,
		// Not a storage key: the recovery program the help text names.
		"server-panel-admin": true}
	for _, key := range regexp.MustCompile(`server-panel-[a-z-]+`).FindAllString(page, -1) {
		if !allowed[key] {
			t.Errorf("login page stores %q", key)
		}
	}
	if !strings.Contains(page, "if(sending){event.preventDefault();return}") || !strings.Contains(page, "submit.disabled=true") {
		t.Fatal("login form no longer prevents duplicate submissions")
	}
}

func TestNginxLoginRateLimitRemainsConfigured(t *testing.T) {
	config, err := os.ReadFile(filepath.Join("..", "..", "deploy", "nginx", "server-panel.conf"))
	if err != nil {
		t.Fatal(err)
	}
	for _, expected := range []string{"limit_req_zone $binary_remote_addr zone=panel_login:10m rate=10r/m;", "limit_req zone=panel_login burst=5 nodelay;"} {
		if !strings.Contains(string(config), expected) {
			t.Errorf("Nginx login failure protection missing %q", expected)
		}
	}
	if strings.Count(string(config), "proxy_set_header X-Forwarded-For $remote_addr;") != strings.Count(string(config), "proxy_pass ") || strings.Contains(string(config), "$proxy_add_x_forwarded_for") {
		t.Fatal("Nginx must replace caller-supplied forwarded-for values with the observed client address")
	}
}
