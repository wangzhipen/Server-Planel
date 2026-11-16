package web

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
)

// Content Security Policy for the panel's own pages (delivery plan 1.4).
// Scripts run only from the panel itself or with this response's nonce, so
// injected markup can't run code; connections go only back to the panel.
// PANEL_CSP picks the mode: "enforce" (the default since the account plan:
// production ran it with no violation logged), "report-only" (violations are
// only reported to /csp-report and logged; the fallback if a page breaks) or
// "off". Anything else enforces, so a typo can't weaken the policy.

const cspReportPath = "/csp-report"

func cspMode() string {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("PANEL_CSP"))) {
	case "off":
		return "off"
	case "report-only":
		return "report-only"
	default:
		return "enforce"
	}
}

func cspNonce() string {
	raw := make([]byte, 18)
	if _, err := rand.Read(raw); err != nil {
		return ""
	}
	// URL-safe letters only: templates would escape "+" in the attribute.
	return base64.RawURLEncoding.EncodeToString(raw)
}

var cspHostPattern = regexp.MustCompile(`^[A-Za-z0-9.\-]+(:[0-9]{1,5})?$|^\[[0-9A-Fa-f:.]+\](:[0-9]{1,5})?$`)

// pagePolicy is the policy of a panel page. Styles stay 'unsafe-inline': the
// interface sets style attributes everywhere and a style can't run code.
func pagePolicy(host, nonce string) string {
	scripts := "script-src 'self' 'wasm-unsafe-eval'"
	if nonce != "" {
		scripts += " 'nonce-" + nonce + "'"
	}
	connect := "connect-src 'self'"
	if cspHostPattern.MatchString(host) {
		connect += " ws://" + host + " wss://" + host
	}
	return strings.Join([]string{
		"default-src 'self'", scripts, "style-src 'self' 'unsafe-inline'",
		"img-src 'self' data: blob:", "font-src 'self' data:", "media-src 'self' blob:",
		connect, "worker-src 'self' blob:", "frame-src 'self'", "object-src 'none'",
		"base-uri 'none'", "form-action 'self'", "frame-ancestors 'none'",
	}, "; ")
}

// setPagePolicy sets the page policy and returns the nonce its inline
// scripts must carry. Report-only mode still enforces frame-ancestors.
func setPagePolicy(writer http.ResponseWriter, request *http.Request) string {
	header := writer.Header()
	mode := cspMode()
	if mode == "off" {
		header.Set("Content-Security-Policy", "frame-ancestors 'none'")
		return ""
	}
	nonce := cspNonce()
	policy := pagePolicy(request.Host, nonce) + "; report-uri " + cspReportPath
	if mode == "report-only" {
		header.Set("Content-Security-Policy", "frame-ancestors 'none'")
		header.Set("Content-Security-Policy-Report-Only", policy)
	} else {
		header.Set("Content-Security-Policy", policy)
	}
	return nonce
}

var scriptTagPattern = regexp.MustCompile(`<script(\s|>)`)

// withNonce gives every script tag of a static page the nonce.
func withNonce(page []byte, nonce string) []byte {
	if nonce == "" {
		return page
	}
	return scriptTagPattern.ReplaceAll(page, []byte(`<script nonce="`+nonce+`"$1`))
}

// cspReports logs each distinct violation once, so one broken page can't
// flood the log; the set is bounded.
type cspReports struct {
	mu   sync.Mutex
	seen map[string]bool
}

var reportedViolations = &cspReports{seen: map[string]bool{}}

func (r *cspReports) first(key string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.seen[key] || len(r.seen) >= 500 {
		return false
	}
	r.seen[key] = true
	return true
}

// cspReport receives the browser's violation reports. It is public (a
// report carries no session) and only ever writes one bounded log line.
func (s *Server) cspReport(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost {
		writer.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	raw, err := io.ReadAll(io.LimitReader(request.Body, 16<<10))
	if err != nil {
		writer.WriteHeader(http.StatusBadRequest)
		return
	}
	var body struct {
		Report struct {
			DocumentURI        string `json:"document-uri"`
			ViolatedDirective  string `json:"violated-directive"`
			EffectiveDirective string `json:"effective-directive"`
			BlockedURI         string `json:"blocked-uri"`
			SourceFile         string `json:"source-file"`
			LineNumber         int    `json:"line-number"`
		} `json:"csp-report"`
	}
	if json.Unmarshal(raw, &body) != nil {
		writer.WriteHeader(http.StatusBadRequest)
		return
	}
	report := body.Report
	directive := report.EffectiveDirective
	if directive == "" {
		directive = report.ViolatedDirective
	}
	page := reportPath(report.DocumentURI)
	blocked := reportOrigin(report.BlockedURI)
	key := directive + " " + blocked + " " + page
	if directive != "" && reportedViolations.first(key) {
		log.Printf("csp violation: %s blocked %s on %s (%s:%d)", clip(directive, 60), clip(blocked, 120), clip(page, 120), clip(reportPath(report.SourceFile), 120), report.LineNumber)
	}
	writer.WriteHeader(http.StatusNoContent)
}

// reportPath keeps the path of a reported address: queries can hold tokens.
func reportPath(raw string) string {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Path == "" {
		return clip(raw, 40)
	}
	return parsed.Path
}

// reportOrigin keeps the scheme and host of a blocked address, or the
// keyword the browser gives ("inline", "eval", "data").
func reportOrigin(raw string) string {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" {
		if index := strings.IndexAny(raw, ":?#"); index > 0 {
			return raw[:index]
		}
		return clip(raw, 40)
	}
	return parsed.Scheme + "://" + parsed.Host
}

func clip(value string, limit int) string {
	value = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, value)
	if len(value) > limit {
		return value[:limit]
	}
	return value
}

// previewFramePage hosts model-written pages from the AI assistant. It is
// its own document with its own policy: sandboxed without same-origin, so
// the page gets a unique origin and can't reach the session or the API, but
// its scripts (inline or from a CDN) run, which a srcdoc frame under the
// panel's policy would block. The parent posts the HTML after "ready".
const previewFramePage = `<!doctype html><meta charset="utf-8"><title>Preview</title><body><script>
addEventListener("message",function(e){if(e.source!==parent||!e.data||typeof e.data.spPreviewHTML!=="string")return;document.open();document.write(e.data.spPreviewHTML);document.close()});
parent.postMessage({spPreviewReady:true},"*");
</script></body>`

func (s *Server) previewFrame(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet && request.Method != http.MethodHead {
		writer.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	header := writer.Header()
	header.Set("Content-Type", "text/html; charset=utf-8")
	header.Set("Cache-Control", "no-store")
	header.Set("Content-Security-Policy", "sandbox allow-scripts allow-forms allow-modals allow-popups; frame-ancestors 'self'")
	header.Del("X-Frame-Options")
	header.Set("X-Frame-Options", "SAMEORIGIN")
	if request.Method == http.MethodHead {
		return
	}
	_, _ = io.WriteString(writer, previewFramePage)
}
