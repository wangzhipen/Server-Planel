package server

import (
	"compress/gzip"
	"io"
	"net/http"
	"strings"
	"sync"

	"github.com/gin-gonic/gin"
)

var gzipWriterPool = sync.Pool{
	New: func() any {
		w, _ := gzip.NewWriterLevel(io.Discard, gzip.BestSpeed)
		return w
	},
}

// GzipMiddleware transparently compresses JSON and text API responses when the
// client advertises Accept-Encoding: gzip. Streaming (SSE), WebSocket upgrades,
// binary downloads, and already-encoded responses pass through untouched.
func GzipMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		if !shouldTryGzip(c.Request) {
			c.Next()
			return
		}
		orig := c.Writer
		gw := &gzipResponseWriter{ResponseWriter: orig, status: http.StatusOK}
		c.Writer = gw
		defer func() {
			gw.close()
			c.Writer = orig
		}()
		c.Next()
	}
}

func shouldTryGzip(r *http.Request) bool {
	if r == nil {
		return false
	}
	if r.Method == http.MethodHead || r.Method == http.MethodOptions {
		return false
	}
	if !strings.Contains(strings.ToLower(r.Header.Get("Accept-Encoding")), "gzip") {
		return false
	}
	if strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
		return false
	}
	if strings.Contains(strings.ToLower(r.Header.Get("Accept")), "text/event-stream") {
		return false
	}
	p := r.URL.Path
	if strings.HasSuffix(p, "/download") || strings.HasSuffix(p, "/stream") || strings.HasSuffix(p, "/events") || strings.HasSuffix(p, "/chat") {
		return false
	}
	return true
}

func isCompressibleContentType(ct string) bool {
	ct = strings.ToLower(strings.TrimSpace(ct))
	if semi := strings.IndexByte(ct, ';'); semi >= 0 {
		ct = strings.TrimSpace(ct[:semi])
	}
	switch ct {
	case "application/json", "text/plain", "text/csv", "text/html", "application/javascript", "text/javascript":
		return true
	default:
		return strings.HasSuffix(ct, "+json")
	}
}

type gzipResponseWriter struct {
	gin.ResponseWriter
	gz          *gzip.Writer
	status      int
	decided     bool
	compressing bool
}

// Unwrap lets http.NewResponseController reach the underlying ResponseWriter
// for read/write deadlines (e.g. long-running file downloads and streams).
func (w *gzipResponseWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

func (w *gzipResponseWriter) decide() {
	if w.decided {
		return
	}
	w.decided = true
	if w.status == http.StatusNoContent || w.status == http.StatusNotModified || (w.status >= 100 && w.status < 200) {
		return
	}
	h := w.Header()
	if h.Get("Content-Encoding") != "" {
		return
	}
	if !isCompressibleContentType(h.Get("Content-Type")) {
		return
	}
	h.Del("Content-Length")
	h.Set("Content-Encoding", "gzip")
	h.Add("Vary", "Accept-Encoding")
	gz := gzipWriterPool.Get().(*gzip.Writer)
	gz.Reset(w.ResponseWriter)
	w.gz = gz
	w.compressing = true
}

func (w *gzipResponseWriter) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

func (w *gzipResponseWriter) WriteHeaderNow() {
	w.decide()
	w.ResponseWriter.WriteHeaderNow()
}

func (w *gzipResponseWriter) Write(data []byte) (int, error) {
	if !w.decided {
		if w.Header().Get("Content-Type") == "" && len(data) > 0 {
			w.Header().Set("Content-Type", http.DetectContentType(data))
		}
		w.decide()
	}
	if w.compressing && w.gz != nil {
		return w.gz.Write(data)
	}
	return w.ResponseWriter.Write(data)
}

func (w *gzipResponseWriter) WriteString(s string) (int, error) {
	return w.Write([]byte(s))
}

func (w *gzipResponseWriter) Flush() {
	if w.compressing && w.gz != nil {
		_ = w.gz.Flush()
	}
	w.ResponseWriter.Flush()
}

func (w *gzipResponseWriter) close() {
	if w.gz != nil {
		_ = w.gz.Close()
		w.gz.Reset(io.Discard)
		gzipWriterPool.Put(w.gz)
		w.gz = nil
	}
}
