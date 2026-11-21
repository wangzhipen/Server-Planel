package web

import (
	"context"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"net/http/httputil"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
)

// AIPreviews serves workspace previews (AG6, decision D4).
type AIPreviews interface {
	ResolvePreview(ctx context.Context, token string) (ai.Preview, error)
	PreviewFile(ctx context.Context, preview ai.Preview, rel string) ([]byte, string, error)
	DialPreview(ctx context.Context, preview ai.Preview) (net.Conn, error)
}

// previewPolicy keeps a preview in a sandbox of its own, framed or in a tab:
// an opaque origin, so the previewed app can't read the panel's pages or
// call its API, and the panel's session cookie (SameSite=Strict) never
// reaches its requests.
const previewPolicy = "sandbox allow-scripts allow-forms allow-modals allow-popups allow-downloads; frame-ancestors 'self'"

func setPreviewHeaders(header http.Header) {
	header.Del("Set-Cookie")
	header.Del("Content-Security-Policy-Report-Only")
	header.Set("Content-Security-Policy", previewPolicy)
	header.Set("X-Frame-Options", "SAMEORIGIN")
	header.Set("Referrer-Policy", "no-referrer")
	header.Set("X-Content-Type-Options", "nosniff")
	header.Set("Cache-Control", "no-store")
	header.Del("Strict-Transport-Security")
}

// aiPreview answers /ai-preview/{token}/...: the token is the key; the
// panel session is neither needed nor passed on.
func (s *Server) aiPreview(writer http.ResponseWriter, request *http.Request) {
	setPreviewHeaders(writer.Header())
	previews := s.services.AIPreviews
	rest := strings.TrimPrefix(request.URL.Path, "/ai-preview/")
	token, rel, found := strings.Cut(rest, "/")
	if previews == nil || len(token) != 32 {
		http.NotFound(writer, request)
		return
	}
	if !found {
		http.Redirect(writer, request, "/ai-preview/"+token+"/", http.StatusFound)
		return
	}
	preview, err := previews.ResolvePreview(request.Context(), token)
	if err != nil {
		writePreviewMessage(writer, http.StatusNotFound, "This preview has ended or its link is wrong. Start it again from the assistant. / 预览已结束或链接不对，请让助手重新开启。")
		return
	}
	if preview.Kind == "dev" {
		s.proxyPreview(writer, request, preview, rel)
		return
	}
	if request.Method != http.MethodGet && request.Method != http.MethodHead {
		writer.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	data, name, err := previews.PreviewFile(request.Context(), preview, rel)
	switch {
	case errors.Is(err, ai.ErrPreviewNotFound):
		writePreviewMessage(writer, http.StatusNotFound, "Not found / 文件不存在")
		return
	case err != nil:
		writePreviewMessage(writer, http.StatusBadGateway, "The host could not be read / 读取主机文件失败")
		return
	}
	contentType := mime.TypeByExtension(path.Ext(name))
	if contentType == "" {
		contentType = http.DetectContentType(data)
	}
	writer.Header().Set("Content-Type", contentType)
	writer.Header().Set("Content-Length", strconv.Itoa(len(data)))
	if request.Method == http.MethodHead {
		return
	}
	_, _ = writer.Write(data)
}

func writePreviewMessage(writer http.ResponseWriter, status int, message string) {
	writer.Header().Set("Content-Type", "text/plain; charset=utf-8")
	writer.WriteHeader(status)
	_, _ = io.WriteString(writer, message+"\n")
}

// previewTransports keeps one connection pool per dev preview, so a page's
// many requests reuse tunnel streams.
var previewTransports sync.Map

type previewTransport struct {
	transport *http.Transport
	expires   time.Time
}

func (s *Server) previewTransport(preview ai.Preview) *http.Transport {
	if value, ok := previewTransports.Load(preview.Token); ok {
		return value.(*previewTransport).transport
	}
	previews := s.services.AIPreviews
	transport := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return previews.DialPreview(ctx, preview)
		},
		MaxIdleConnsPerHost:   8,
		IdleConnTimeout:       60 * time.Second,
		ResponseHeaderTimeout: 2 * time.Minute,
	}
	actual, _ := previewTransports.LoadOrStore(preview.Token, &previewTransport{transport: transport, expires: preview.ExpiresAt})
	previewTransports.Range(func(key, value any) bool {
		if item := value.(*previewTransport); time.Now().After(item.expires) {
			item.transport.CloseIdleConnections()
			previewTransports.Delete(key)
		}
		return true
	})
	return actual.(*previewTransport).transport
}

// proxyPreview passes the request to the dev server on the host's loopback
// (WebSocket upgrades included, for hot reload).
func (s *Server) proxyPreview(writer http.ResponseWriter, request *http.Request, preview ai.Preview, rel string) {
	prefix := ai.PreviewPrefix(preview.Token)
	target := "127.0.0.1:" + strconv.Itoa(preview.Port)
	proxy := &httputil.ReverseProxy{
		Rewrite: func(out *httputil.ProxyRequest) {
			out.Out.URL.Scheme, out.Out.URL.Host, out.Out.Host = "http", target, target
			if !preview.KeepPrefix {
				out.Out.URL.Path, out.Out.URL.RawPath = "/"+rel, ""
			}
			// Nothing of the panel goes to the app.
			out.Out.Header.Del("Cookie")
			out.Out.Header.Del("Authorization")
			out.Out.Header.Del("Referer")
			out.Out.Header.Del("Origin")
		},
		Transport: s.previewTransport(preview),
		ModifyResponse: func(response *http.Response) error {
			setPreviewHeaders(response.Header)
			if location := response.Header.Get("Location"); !preview.KeepPrefix && strings.HasPrefix(location, "/") && !strings.HasPrefix(location, prefix) {
				response.Header.Set("Location", strings.TrimSuffix(prefix, "/")+location)
			}
			return nil
		},
		ErrorHandler: func(writer http.ResponseWriter, _ *http.Request, _ error) {
			setPreviewHeaders(writer.Header())
			writePreviewMessage(writer, http.StatusBadGateway, "The dev server is not answering on port "+strconv.Itoa(preview.Port)+" / 开发服务器没有应答")
		},
	}
	proxy.ServeHTTP(writer, request)
}
