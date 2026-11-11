package web

import (
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
)

func (s *Server) reactApp(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet && request.Method != http.MethodHead {
		writer.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if s.services.Auth == nil {
		http.Error(writer, "authentication is unavailable", http.StatusServiceUnavailable)
		return
	}
	cookie, err := request.Cookie(sessionCookie)
	if err != nil {
		http.Redirect(writer, request, "/login", http.StatusFound)
		return
	}
	if _, err = s.services.Auth.CurrentUser(request.Context(), cookie.Value); err != nil {
		http.Redirect(writer, request, "/login", http.StatusFound)
		return
	}
	content, err := s.reactIndex()
	if err != nil {
		http.Error(writer, "React release bundle is unavailable", http.StatusNotFound)
		return
	}
	writer.Header().Set("Content-Type", "text/html; charset=utf-8")
	writer.Header().Set("Cache-Control", "no-cache")
	nonce := setPagePolicy(writer, request)
	if request.Method == http.MethodHead {
		return
	}
	_, _ = writer.Write(withNonce(s.versionReactIndex(content), nonce))
}

func (s *Server) reactIndex() ([]byte, error) {
	if s.staticFS != nil {
		return fs.ReadFile(s.staticFS, "react/index.html")
	}
	return os.ReadFile(filepath.Join(s.services.StaticDir, "react", "index.html"))
}
