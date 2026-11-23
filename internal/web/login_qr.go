package web

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"html/template"
	"math/big"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/auth"
	"github.com/dapenginfo/server-panel-v4/internal/security"
)

// QR sign-in: the sign-in page shows a QR code and a two-digit number; the
// operator scans it with a phone where they are already signed in, checks
// the requesting address and browser, picks the same number and approves.
// The waiting page then receives its own session. Number matching keeps a
// QR code someone else shows you from signing *them* in as you.

//go:embed loginassets/qrcode.js
var qrcodeScript []byte

const (
	qrLoginTTL      = 2 * time.Minute
	qrLoginMax      = 1000
	qrCookiePrefix  = "sp_qr_"
	qrStatusPending = "pending"
)

type qrLogin struct {
	browser  [32]byte // SHA-256 of the waiting browser's secret cookie
	number   int
	choices  []int
	created  time.Time
	ip       string
	agent    string
	status   string // pending | approved | denied | used
	userID   string
	approver string
}

type qrLoginStore struct {
	mu    sync.Mutex
	items map[string]*qrLogin
}

func (s *qrLoginStore) put(id string, item *qrLogin) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.items == nil {
		s.items = map[string]*qrLogin{}
	}
	now := time.Now()
	for key, value := range s.items {
		if now.Sub(value.created) > qrLoginTTL+time.Minute {
			delete(s.items, key)
		}
	}
	if len(s.items) >= qrLoginMax {
		return false
	}
	s.items[id] = item
	return true
}

// with runs fn on a live request under the lock.
func (s *qrLoginStore) with(id string, fn func(*qrLogin)) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	item, ok := s.items[id]
	if !ok || time.Since(item.created) > qrLoginTTL && item.status == qrStatusPending {
		return false
	}
	fn(item)
	return true
}

func randomHex(size int) string {
	raw := make([]byte, size)
	_, _ = rand.Read(raw)
	return hex.EncodeToString(raw)
}

func randomInt(low, high int) int {
	value, err := rand.Int(rand.Reader, big.NewInt(int64(high-low+1)))
	if err != nil {
		return low
	}
	return low + int(value.Int64())
}

func validQRID(id string) bool {
	if len(id) != 32 {
		return false
	}
	_, err := hex.DecodeString(id)
	return err == nil
}

func writeQRJSON(writer http.ResponseWriter, status int, value any) {
	writer.Header().Set("Content-Type", "application/json; charset=utf-8")
	writer.Header().Set("Cache-Control", "no-store")
	writer.WriteHeader(status)
	_ = json.NewEncoder(writer).Encode(value)
}

func (s *Server) qrLoginEnabled(request *http.Request) bool {
	page := s.loginSettings(request)
	return !page.QRLoginDisabled && s.services.Auth != nil
}

// panelBaseURL is the address a phone or email link should open: the configured
// public address, or a validated request host (checked against PANEL_ALLOWED_HOSTS
// when set).
func (s *Server) panelBaseURL(request *http.Request) string {
	if s.services.Settings != nil {
		if system, err := s.services.Settings.SystemSettings(request.Context()); err == nil && strings.TrimSpace(system.PublicURL) != "" {
			return strings.TrimRight(strings.TrimSpace(system.PublicURL), "/")
		}
	}
	host := sanitizePanelHost(request.Host)
	if host == "" {
		return ""
	}
	scheme := "http"
	if s.secureCookie(request) {
		scheme = "https"
	}
	return scheme + "://" + host
}

func sanitizePanelHost(raw string) string {
	host := strings.TrimSpace(raw)
	if host == "" || strings.ContainsAny(host, " \t\r\n/@\\") {
		return ""
	}
	parsed, err := url.Parse("http://" + host)
	if err != nil || parsed.Host != host || parsed.Hostname() == "" {
		return ""
	}
	if allowed := strings.TrimSpace(os.Getenv("PANEL_ALLOWED_HOSTS")); allowed != "" {
		hostname := strings.ToLower(parsed.Hostname())
		matched := false
		for _, item := range strings.Split(allowed, ",") {
			candidate := strings.ToLower(strings.TrimSpace(item))
			if candidate != "" && (candidate == hostname || candidate == strings.ToLower(host)) {
				matched = true
				break
			}
		}
		if !matched {
			return ""
		}
	}
	return host
}

func (s *Server) qrLoginScript(writer http.ResponseWriter, request *http.Request) {
	writer.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	writer.Header().Set("Cache-Control", "public, max-age=86400")
	writer.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = writer.Write(qrcodeScript)
}

// qrLoginStart opens a request for the waiting browser.
func (s *Server) qrLoginStart(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost {
		writer.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if !s.qrLoginEnabled(request) {
		writeQRJSON(writer, http.StatusNotFound, map[string]any{"success": false, "message": "扫码登录未开启"})
		return
	}
	clientAddress := s.services.ProxyPolicy.ClientAddress(request)
	if s.loginRateLimit != nil && !s.loginRateLimit.AllowKey(request, "qr:"+clientAddress) {
		writeQRJSON(writer, http.StatusTooManyRequests, map[string]any{"success": false, "message": "请求过于频繁，请稍后再试"})
		return
	}
	id, secret := randomHex(16), randomHex(32)
	number := randomInt(10, 99)
	choices := []int{number}
	for len(choices) < 3 {
		candidate := randomInt(10, 99)
		duplicate := false
		for _, existing := range choices {
			duplicate = duplicate || existing == candidate
		}
		if !duplicate {
			choices = append(choices, candidate)
		}
	}
	for i := len(choices) - 1; i > 0; i-- {
		j := randomInt(0, i)
		choices[i], choices[j] = choices[j], choices[i]
	}
	agent := request.UserAgent()
	if len(agent) > 300 {
		agent = agent[:300]
	}
	item := &qrLogin{browser: sha256.Sum256([]byte(secret)), number: number, choices: choices, created: time.Now(), ip: clientAddress, agent: agent, status: qrStatusPending}
	if !s.qrLogins.put(id, item) {
		writeQRJSON(writer, http.StatusServiceUnavailable, map[string]any{"success": false, "message": "当前扫码请求过多，请稍后再试"})
		return
	}
	http.SetCookie(writer, &http.Cookie{Name: qrCookiePrefix + id[:12], Value: secret, Path: "/login/qr", HttpOnly: true, Secure: s.secureCookie(request), SameSite: http.SameSiteStrictMode, MaxAge: int((qrLoginTTL + time.Minute).Seconds())})
	writeQRJSON(writer, http.StatusOK, map[string]any{"success": true, "id": id, "url": s.panelBaseURL(request) + "/login/qr/approve?c=" + id, "number": number, "expiresIn": int(qrLoginTTL.Seconds())})
}

// qrLoginStatus is polled by the waiting browser; once approved it receives
// its session here.
func (s *Server) qrLoginStatus(writer http.ResponseWriter, request *http.Request) {
	id := request.URL.Query().Get("id")
	if !validQRID(id) {
		writeQRJSON(writer, http.StatusBadRequest, map[string]any{"success": false, "status": "invalid"})
		return
	}
	cookie, err := request.Cookie(qrCookiePrefix + id[:12])
	if err != nil {
		writeQRJSON(writer, http.StatusForbidden, map[string]any{"success": false, "status": "invalid"})
		return
	}
	presented := sha256.Sum256([]byte(cookie.Value))
	clientAddress := s.services.ProxyPolicy.ClientAddress(request)
	var status, userID, approver string
	found := s.qrLogins.with(id, func(item *qrLogin) {
		if subtle.ConstantTimeCompare(presented[:], item.browser[:]) != 1 || item.ip != clientAddress {
			status = "invalid"
			return
		}
		status, userID, approver = item.status, item.userID, item.approver
		if item.status == "approved" {
			item.status = "used"
		}
	})
	switch {
	case !found:
		writeQRJSON(writer, http.StatusOK, map[string]any{"success": true, "status": "expired"})
		return
	case status != "approved":
		writeQRJSON(writer, http.StatusOK, map[string]any{"success": true, "status": status})
		return
	}
	session, user, err := s.services.Auth.SignInApproved(request.Context(), userID, clientAddress, request.UserAgent())
	observe := func(success bool, reason string) {
		if s.services.Security != nil {
			s.services.Security.ObserveLogin(request.Context(), security.LoginObservation{Username: user.Username, UserID: user.ID, IP: clientAddress, UserAgent: request.UserAgent(), DeviceID: request.URL.Query().Get("fp"), Success: success, Reason: reason})
		}
	}
	if err != nil {
		message := "无法完成登录，请改用账号密码登录。"
		switch {
		case errors.Is(err, auth.ErrAddressDenied):
			message = "当前网络地址不在允许登录的范围内，请联系管理员。"
		case errors.Is(err, auth.ErrLocked):
			message = "账号已被临时锁定，请稍后再试或联系管理员解锁。"
		}
		s.recordAudit(request.Context(), auth.User{ID: userID, Role: "unknown"}, "auth.login", "", clientAddress, "failed", "QR sign-in refused")
		observe(false, "qr")
		writeQRJSON(writer, http.StatusOK, map[string]any{"success": false, "status": "failed", "message": message})
		return
	}
	s.recordAudit(request.Context(), user, "auth.login", "", clientAddress, "success", "login succeeded (QR, approved from session "+approver+")")
	observe(true, "")
	s.signedIn(request, user, clientAddress, -1)
	remember := request.URL.Query().Get("remember") == "1" && !s.loginSettings(request).RememberDisabled
	s.setSessionCookie(writer, request, session, remember)
	http.SetCookie(writer, &http.Cookie{Name: cookie.Name, Value: "", Path: "/login/qr", HttpOnly: true, Secure: s.secureCookie(request), SameSite: http.SameSiteStrictMode, MaxAge: -1})
	writeQRJSON(writer, http.StatusOK, map[string]any{"success": true, "status": "approved", "redirect": "/servers"})
}

type qrApprovePage struct {
	State    string // signin | expired | ask | approved | denied | mismatch
	ID       string
	IP       string
	Browser  string
	Created  string
	Username string
	Choices  []int
	CSRF     string
	Theme    string
	Nonce    string
}

func qrCSRF(sessionToken, id string) string {
	sum := sha256.Sum256([]byte("qr-approve:" + sessionToken + ":" + id))
	return hex.EncodeToString(sum[:16])
}

// browserLabel turns a user agent into "Chrome · Windows".
func browserLabel(agent string) string {
	lower := strings.ToLower(agent)
	browser := "浏览器"
	for _, item := range [][2]string{{"edg/", "Edge"}, {"firefox/", "Firefox"}, {"chrome/", "Chrome"}, {"safari/", "Safari"}} {
		if strings.Contains(lower, item[0]) {
			browser = item[1]
			break
		}
	}
	system := ""
	for _, item := range [][2]string{{"windows", "Windows"}, {"android", "Android"}, {"iphone", "iPhone"}, {"ipad", "iPad"}, {"mac os", "macOS"}, {"linux", "Linux"}} {
		if strings.Contains(lower, item[0]) {
			system = item[1]
			break
		}
	}
	if system == "" {
		return browser
	}
	return browser + " · " + system
}

// qrLoginApprove shows (GET) and records (POST) the decision on the phone.
func (s *Server) qrLoginApprove(writer http.ResponseWriter, request *http.Request) {
	page := qrApprovePage{Theme: s.loginSettings(request).Theme}
	render := func(status int) {
		writer.Header().Set("Content-Type", "text/html; charset=utf-8")
		writer.Header().Set("Cache-Control", "no-store")
		writer.Header().Set("X-Frame-Options", "DENY")
		writer.Header().Set("Referrer-Policy", "no-referrer")
		page.Nonce = setPagePolicy(writer, request)
		writer.WriteHeader(status)
		_ = qrApproveTemplate.Execute(writer, page)
	}
	if request.Method != http.MethodGet && request.Method != http.MethodPost {
		writer.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if request.Method == http.MethodPost {
		request.Body = http.MaxBytesReader(writer, request.Body, 4<<10)
		if request.ParseForm() != nil {
			http.Error(writer, "invalid request", http.StatusBadRequest)
			return
		}
		// Same-origin form posts only; reject Origin: null (e.g. sandboxed iframes).
		if origin := request.Header.Get("Origin"); origin != "" {
			if origin == "null" {
				http.Error(writer, "cross-origin request refused", http.StatusForbidden)
				return
			}
			if parsed, err := url.Parse(origin); err != nil || parsed.Host != request.Host {
				http.Error(writer, "cross-origin request refused", http.StatusForbidden)
				return
			}
		}
	}
	id := request.FormValue("c")
	page.ID = id
	cookie, err := request.Cookie(sessionCookie)
	if err != nil || s.services.Auth == nil {
		page.State = "signin"
		render(http.StatusOK)
		return
	}
	user, err := s.services.Auth.CurrentUser(request.Context(), cookie.Value)
	if err != nil {
		page.State = "signin"
		render(http.StatusOK)
		return
	}
	page.Username = user.Username
	if !validQRID(id) || !s.qrLoginEnabled(request) {
		page.State = "expired"
		render(http.StatusOK)
		return
	}
	csrf := qrCSRF(cookie.Value, id)
	approverID := auth.TokenSessionID(cookie.Value)
	clientAddress := s.services.ProxyPolicy.ClientAddress(request)
	found := s.qrLogins.with(id, func(item *qrLogin) {
		page.IP, page.Browser, page.Created, page.Choices = item.ip, browserLabel(item.agent), item.created.Local().Format("15:04:05"), item.choices
		if item.status != qrStatusPending {
			page.State = "expired"
			return
		}
		if request.Method == http.MethodGet {
			page.State, page.CSRF = "ask", csrf
			return
		}
		if subtle.ConstantTimeCompare([]byte(request.FormValue("csrf")), []byte(csrf)) != 1 {
			page.State = "expired"
			return
		}
		switch {
		case request.FormValue("decision") != "approve":
			item.status, page.State = "denied", "denied"
		case request.FormValue("choice") != strconv.Itoa(item.number):
			// A wrong number usually means the code came from someone else's screen.
			item.status, page.State = "denied", "mismatch"
		default:
			item.status, item.userID, item.approver, page.State = "approved", user.ID, approverID, "approved"
		}
	})
	if !found {
		page.State = "expired"
	}
	if request.Method == http.MethodPost && page.State != "expired" {
		outcome, message := "success", "approved a QR sign-in from "+page.IP
		if page.State != "approved" {
			outcome, message = "failed", "refused a QR sign-in from "+page.IP+" ("+page.State+")"
		}
		s.recordAudit(request.Context(), user, "auth.qr.approve", "", clientAddress, outcome, message)
		if page.State == "mismatch" {
			s.notifySecurity("扫码登录数字不匹配 / QR sign-in number mismatch", "用户 "+user.Username+" 拒绝了来自 "+page.IP+" 的扫码登录（数字不匹配），可能有人试图冒用其登录。")
		}
	}
	render(http.StatusOK)
}

var qrApproveTemplate = template.Must(template.New("qr-approve").Parse(loginHead("确认登录") + qrApproveBody))
