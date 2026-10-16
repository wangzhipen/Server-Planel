package web

import (
	"bytes"
	"compress/gzip"
	"fmt"
	"io"
	"net/http"
	"path"
	"strings"
	"sync"
)

// gzipStatic serves text assets (JS, CSS, JSON, SVG, maps) gzip-compressed
// to clients that accept it. The bundle is ~600 KB of JavaScript per entry;
// compressed it is about a third, which on a small cloud server's uplink is
// the difference between a blank page for seconds and an instant one.
// Compressed bytes are cached per file version (size + modification time),
// and the ETag keeps browser revalidation (Cache-Control: no-cache) cheap.
type gzipStatic struct {
	files http.FileSystem
	next  http.Handler
	cache sync.Map // key -> []byte
}

var gzipTypes = map[string]string{
	".js":   "text/javascript; charset=utf-8",
	".mjs":  "text/javascript; charset=utf-8",
	".css":  "text/css; charset=utf-8",
	".json": "application/json",
	".svg":  "image/svg+xml",
	".map":  "application/json",
	".html": "text/html; charset=utf-8",
	".txt":  "text/plain; charset=utf-8",
	".wasm": "application/wasm",
}

const gzipMaxSize = 32 << 20

func withGzip(files http.FileSystem, next http.Handler) http.Handler {
	return &gzipStatic{files: files, next: next}
}

func (g *gzipStatic) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	contentType, ok := gzipTypes[strings.ToLower(path.Ext(request.URL.Path))]
	if !ok || (request.Method != http.MethodGet && request.Method != http.MethodHead) || !strings.Contains(request.Header.Get("Accept-Encoding"), "gzip") {
		g.next.ServeHTTP(writer, request)
		return
	}
	file, err := g.files.Open(path.Clean("/" + request.URL.Path))
	if err != nil {
		g.next.ServeHTTP(writer, request)
		return
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || info.IsDir() || info.Size() > gzipMaxSize {
		g.next.ServeHTTP(writer, request)
		return
	}
	tag := fmt.Sprintf(`"%x-%x-gz"`, info.Size(), info.ModTime().UnixNano())
	key := request.URL.Path + tag
	writer.Header().Set("Vary", "Accept-Encoding")
	writer.Header().Set("ETag", tag)
	if match := request.Header.Get("If-None-Match"); match != "" && strings.Contains(match, tag) {
		writer.WriteHeader(http.StatusNotModified)
		return
	}
	compressed, cached := g.cache.Load(key)
	if !cached {
		var buffer bytes.Buffer
		zw, _ := gzip.NewWriterLevel(&buffer, gzip.BestCompression)
		if _, err := io.Copy(zw, file.(io.Reader)); err != nil {
			g.next.ServeHTTP(writer, request)
			return
		}
		if err := zw.Close(); err != nil {
			g.next.ServeHTTP(writer, request)
			return
		}
		compressed = buffer.Bytes()
		g.cache.Store(key, compressed)
	}
	body := compressed.([]byte)
	writer.Header().Set("Content-Type", contentType)
	writer.Header().Set("Content-Encoding", "gzip")
	writer.Header().Set("Content-Length", fmt.Sprint(len(body)))
	if request.Method == http.MethodHead {
		return
	}
	_, _ = writer.Write(body)
}
