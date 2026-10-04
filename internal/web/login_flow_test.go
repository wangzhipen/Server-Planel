package web

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

type failingLoginCaptcha struct{}

func (failingLoginCaptcha) Issue(string) (LoginCaptchaChallenge, error) {
	return LoginCaptchaChallenge{}, errors.New("captcha backing service failed")
}
func (failingLoginCaptcha) Image(string, string) ([]byte, error) {
	return nil, errors.New("captcha backing service failed")
}
func (failingLoginCaptcha) Verify(string, string, string) error {
	return errors.New("captcha backing service failed")
}

func TestLoginRequiresServerIssuedSingleUseCaptchaBeforeAuthentication(t *testing.T) {
	server := NewServer(NewTestServices())
	form := validLoginForm(t, server, "198.51.100.25:1234", "")
	form.Del("captcha_challenge")
	form.Del("captcha_answer")
	request := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(form.Encode()))
	request.RemoteAddr = "198.51.100.25:1234"
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	response := httptest.NewRecorder()
	server.ServeHTTP(response, request)
	if response.Code != http.StatusUnauthorized || len(response.Result().Cookies()) != 0 || !strings.Contains(response.Body.String(), "验证码错误") {
		t.Fatalf("login without captcha was not rejected: status=%d cookies=%v body=%s", response.Code, response.Result().Cookies(), response.Body.String())
	}
}

func TestLoginSuccessConsumesCaptchaAndExistingSessionSkipsChallenge(t *testing.T) {
	server := NewServer(NewTestServices())
	form := validLoginForm(t, server, "198.51.100.25:1234", "")
	request := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(form.Encode()))
	request.RemoteAddr = "198.51.100.25:1234"
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	response := httptest.NewRecorder()
	server.ServeHTTP(response, request)
	if response.Code != http.StatusFound || response.Header().Get("Location") != "/servers" || len(response.Result().Cookies()) != 1 {
		t.Fatalf("valid login failed: status=%d location=%q cookies=%v body=%s", response.Code, response.Header().Get("Location"), response.Result().Cookies(), response.Body.String())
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
	loginAgain := httptest.NewRequest(http.MethodGet, "/login", nil)
	loginAgain.RemoteAddr = "198.51.100.25:1234"
	loginAgainResponse := httptest.NewRecorder()
	server.ServeHTTP(loginAgainResponse, loginAgain)
	if loginAgainResponse.Code != http.StatusOK || !captchaChallengePattern.Match(loginAgainResponse.Body.Bytes()) {
		t.Fatalf("login form did not become available after logout: status=%d", loginAgainResponse.Code)
	}
}

func TestLoginWrongCredentialsPreserveUsernameAndNeverPassword(t *testing.T) {
	server := NewServer(NewTestServices())
	form := validLoginForm(t, server, "198.51.100.25:1234", "")
	form.Set("password", "wrong-secret-value")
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

func TestLoginCaptchaRefreshReturnsImageAndOpaqueChallengeHeader(t *testing.T) {
	server := NewServer(NewTestServices())
	request := httptest.NewRequest(http.MethodGet, "/login/captcha/new", nil)
	request.RemoteAddr = "198.51.100.25:1234"
	response := httptest.NewRecorder()
	server.ServeHTTP(response, request)
	challenge := response.Header().Get("X-Captcha-Challenge")
	if response.Code != http.StatusOK || response.Header().Get("Content-Type") != "image/png" || challenge == "" || response.Header().Get("Cache-Control") == "" {
		t.Fatalf("captcha refresh response is incomplete: status=%d headers=%v", response.Code, response.Header())
	}

	imageRequest := httptest.NewRequest(http.MethodGet, "/login/captcha?id="+url.QueryEscape(challenge), nil)
	imageRequest.RemoteAddr = "198.51.100.25:1234"
	imageResponse := httptest.NewRecorder()
	server.ServeHTTP(imageResponse, imageRequest)
	if imageResponse.Code != http.StatusOK || !strings.HasPrefix(string(imageResponse.Body.Bytes()), "\x89PNG\r\n\x1a\n") {
		t.Fatalf("issued captcha image cannot be loaded: status=%d content-type=%q", imageResponse.Code, imageResponse.Header().Get("Content-Type"))
	}
}

func TestLoginFailsClosedWhenCaptchaServiceFails(t *testing.T) {
	services := NewTestServices()
	services.LoginCaptcha = failingLoginCaptcha{}
	server := NewServer(services)
	form := url.Values{"username": {"admin"}, "password": {"correct-password"}, "captcha_challenge": {"fake"}, "captcha_answer": {"ABCDE"}}
	request := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	response := httptest.NewRecorder()
	server.ServeHTTP(response, request)
	if response.Code != http.StatusServiceUnavailable || len(response.Result().Cookies()) != 0 || !strings.Contains(response.Body.String(), "验证码服务暂不可用") {
		t.Fatalf("captcha failure did not fail closed: status=%d cookies=%v body=%s", response.Code, response.Result().Cookies(), response.Body.String())
	}
}

func TestLoginPageHasAccessibleResponsiveFormAndNoPasswordPersistence(t *testing.T) {
	server := NewServer(NewTestServices())
	request := httptest.NewRequest(http.MethodGet, "/login", nil)
	response := httptest.NewRecorder()
	server.ServeHTTP(response, request)
	body, _ := io.ReadAll(response.Result().Body)
	text := string(body)
	for _, expected := range []string{`autocomplete="username"`, `autocomplete="current-password"`, `id="password-toggle"`, `aria-label="刷新验证码"`, `prefers-color-scheme:dark`, `@media(max-width:680px)`, `name="captcha_challenge"`, `name="captcha_answer"`, `.captcha-image{display:block;width:150px;height:44px;object-fit:fill`, `.captcha-unavailable[hidden]{display:none}`, `grid-template-columns:minmax(88px,1fr) 116px 36px`} {
		if !strings.Contains(text, expected) {
			t.Errorf("login page missing %q", expected)
		}
	}
	if strings.Contains(text, "ABCDE") || strings.Contains(text, "localStorage") || strings.Contains(text, "sessionStorage") {
		t.Fatalf("login page exposed a captcha answer or persisted credentials: %s", text)
	}
}
