package web

import (
	"bytes"
	"net/http"
	"strings"
)

// The React bundle keeps stable file names, so it is normally served with
// Cache-Control: no-cache and every page load or newly opened module costs a
// revalidation round trip. The application page instead references the
// bundle below /static/react/v/<token>/, where token is derived from the
// release's frontend hash: those URLs never change content and are cached
// for good, and a new release gets new URLs.
const versionedReactPrefix = "/static/react/v/"

func (s *Server) assetToken() string {
	hash := strings.TrimPrefix(strings.TrimSpace(s.runtimeMeta.FrontendHash), "sha256:")
	if len(hash) < 12 {
		return ""
	}
	return hash[:12]
}

// versionReactIndex points the page's entry script and stylesheet at the
// versioned prefix. Chunks are imported relative to the entry, so they
// follow it.
func (s *Server) versionReactIndex(content []byte) []byte {
	token := s.assetToken()
	if token == "" {
		return content
	}
	return bytes.ReplaceAll(content, []byte(`"/static/react/assets/`), []byte(`"`+versionedReactPrefix+token+`/assets/`))
}

func (s *Server) versionedReactAssets() http.Handler {
	var files http.FileSystem
	if s.staticFS != nil {
		files = http.FS(s.staticFS)
	} else if strings.TrimSpace(s.services.StaticDir) != "" {
		files = http.Dir(s.services.StaticDir)
	}
	if files == nil {
		return http.NotFoundHandler()
	}
	server := withGzip(files, http.FileServer(files))
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		rest := strings.TrimPrefix(request.URL.Path, versionedReactPrefix)
		token, file, ok := strings.Cut(rest, "/")
		// Another release's files are not served under its token: an old
		// page then fails to load the chunk and reloads itself.
		if !ok || token == "" || token != s.assetToken() || !strings.HasPrefix(file, "assets/") {
			http.NotFound(writer, request)
			return
		}
		inner := request.Clone(request.Context())
		inner.URL.Path = "/react/" + file
		inner.URL.RawPath = ""
		writer.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		server.ServeHTTP(writer, inner)
	})
}
