package agenttunnel

import (
	"net/http"
	"net/url"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/auth"
	"github.com/dapenginfo/server-panel-v4/internal/remote"
)

// DesktopPathHandler exposes only an opaque, owner-bound session id. It
// translates that id into the existing purpose-bound Agent tunnel so browser
// clients never receive credentials or loopback targets.
type DesktopPathHandler struct {
	Browser *BrowserHandler
	Auth    *auth.Service
	Desktop interface {
		Get(string, string) (remote.Session, error)
	}
}

func (h *DesktopPathHandler) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet {
		writer.WriteHeader(http.StatusNotFound)
		return
	}
	if h == nil || h.Browser == nil || h.Auth == nil || h.Desktop == nil {
		http.Error(writer, "desktop gateway unavailable", http.StatusServiceUnavailable)
		return
	}
	prefix := "/ws/v8/desktop/"
	if !strings.HasPrefix(request.URL.Path, prefix) {
		writer.WriteHeader(http.StatusNotFound)
		return
	}
	sessionID := strings.TrimPrefix(request.URL.Path, prefix)
	if sessionID == "" || strings.ContainsAny(sessionID, "/\r\n") {
		writer.WriteHeader(http.StatusBadRequest)
		return
	}
	cookie, err := request.Cookie(browserSessionCookie)
	if err != nil {
		http.Error(writer, "authentication required", http.StatusUnauthorized)
		return
	}
	user, err := h.Auth.CurrentUser(request.Context(), cookie.Value)
	if err != nil {
		http.Error(writer, "authentication required", http.StatusUnauthorized)
		return
	}
	session, err := h.Desktop.Get(user.ID, sessionID)
	if err != nil {
		http.Error(writer, "desktop session unavailable", http.StatusNotFound)
		return
	}
	query := request.URL.Query()
	query.Set("hostId", session.HostID)
	query.Set("purpose", string(session.Protocol))
	query.Set("desktopSessionId", session.ID)
	clone := request.Clone(request.Context())
	clone.URL = &url.URL{Path: "/ws/v8/agent", RawQuery: query.Encode()}
	h.Browser.ServeHTTP(writer, clone)
}
