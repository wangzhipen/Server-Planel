package web

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
)

type previewStub struct {
	preview ai.Preview
	backend string
}

func (s previewStub) ResolvePreview(_ context.Context, token string) (ai.Preview, error) {
	if token != s.preview.Token {
		return ai.Preview{}, ai.ErrPreviewNotFound
	}
	return s.preview, nil
}

func (s previewStub) PreviewFile(_ context.Context, _ ai.Preview, rel string) ([]byte, string, error) {
	if rel == "app.js" {
		return []byte("console.log(1)"), "/srv/dist/app.js", nil
	}
	return []byte("<h1>shop</h1>"), "/srv/dist/index.html", nil
}

func (s previewStub) DialPreview(ctx context.Context, _ ai.Preview) (net.Conn, error) {
	var dialer net.Dialer
	return dialer.DialContext(ctx, "tcp", s.backend)
}

const previewToken = "0123456789abcdef0123456789abcdef"

func TestStaticPreviewIsSandboxed(t *testing.T) {
	server := &Server{services: Services{AIPreviews: previewStub{preview: ai.Preview{Token: previewToken, Kind: "static"}}}}
	record := httptest.NewRecorder()
	server.aiPreview(record, httptest.NewRequest(http.MethodGet, "/ai-preview/"+previewToken+"/app.js", nil))
	if record.Code != http.StatusOK || record.Body.String() != "console.log(1)" || !strings.Contains(record.Header().Get("Content-Type"), "javascript") {
		t.Fatalf("file: %d %q %q", record.Code, record.Header().Get("Content-Type"), record.Body.String())
	}
	if policy := record.Header().Get("Content-Security-Policy"); !strings.HasPrefix(policy, "sandbox ") || strings.Contains(policy, "allow-same-origin") {
		t.Fatalf("policy: %q", policy)
	}
	record = httptest.NewRecorder()
	server.aiPreview(record, httptest.NewRequest(http.MethodGet, "/ai-preview/ffffffffffffffffffffffffffffffff/", nil))
	if record.Code != http.StatusNotFound {
		t.Fatalf("unknown token: %d", record.Code)
	}
	record = httptest.NewRecorder()
	server.aiPreview(record, httptest.NewRequest(http.MethodGet, "/ai-preview/"+previewToken, nil))
	if record.Code != http.StatusFound || record.Header().Get("Location") != "/ai-preview/"+previewToken+"/" {
		t.Fatalf("no trailing slash: %d %q", record.Code, record.Header().Get("Location"))
	}
}

func TestDevPreviewProxy(t *testing.T) {
	var seen *http.Request
	backend := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		seen = request
		http.SetCookie(writer, &http.Cookie{Name: "panel_v4_session", Value: "stolen", Path: "/"})
		if request.URL.Path == "/login" {
			http.Redirect(writer, request, "/home", http.StatusFound)
			return
		}
		writer.Header().Set("Content-Security-Policy", "default-src *")
		_, _ = io.WriteString(writer, "dev "+request.URL.Path+"?"+request.URL.RawQuery)
	}))
	defer backend.Close()
	for _, keep := range []bool{false, true} {
		stub := previewStub{preview: ai.Preview{Token: previewToken, Kind: "dev", Port: 5173, KeepPrefix: keep}, backend: strings.TrimPrefix(backend.URL, "http://")}
		previewTransports.Delete(previewToken)
		server := &Server{services: Services{AIPreviews: stub}}
		request := httptest.NewRequest(http.MethodGet, "/ai-preview/"+previewToken+"/src/main.tsx?v=1", nil)
		request.Header.Set("Cookie", "panel_v4_session=secret")
		record := httptest.NewRecorder()
		server.aiPreview(record, request)
		want := "dev /src/main.tsx?v=1"
		if keep {
			want = "dev /ai-preview/" + previewToken + "/src/main.tsx?v=1"
		}
		if record.Code != http.StatusOK || record.Body.String() != want {
			t.Fatalf("keep=%v: %d %q", keep, record.Code, record.Body.String())
		}
		if seen.Header.Get("Cookie") != "" || seen.Host != "127.0.0.1:5173" {
			t.Fatalf("the panel cookie or host reached the app: %q %q", seen.Header.Get("Cookie"), seen.Host)
		}
		if record.Header().Get("Set-Cookie") != "" || !strings.HasPrefix(record.Header().Get("Content-Security-Policy"), "sandbox ") {
			t.Fatalf("headers: %v", record.Header())
		}
	}
	// A redirect to the app's root stays inside the preview.
	stub := previewStub{preview: ai.Preview{Token: previewToken, Kind: "dev", Port: 5173}, backend: strings.TrimPrefix(backend.URL, "http://")}
	previewTransports.Delete(previewToken)
	record := httptest.NewRecorder()
	(&Server{services: Services{AIPreviews: stub}}).aiPreview(record, httptest.NewRequest(http.MethodGet, "/ai-preview/"+previewToken+"/login", nil))
	if record.Code != http.StatusFound || record.Header().Get("Location") != "/ai-preview/"+previewToken+"/home" {
		t.Fatalf("redirect: %d %q", record.Code, record.Header().Get("Location"))
	}
	previewTransports.Delete(previewToken)
}
