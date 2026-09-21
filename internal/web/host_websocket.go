package web

import (
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/auth"
	"github.com/dapenginfo/server-panel-v4/internal/hostconnection"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// hostWebSocket is the common browser entrypoint for terminal and files.  The
// browser names only a host and capability; HostConnectionManager is the sole
// place that decides whether its configured V8 transport is Direct SSH/SFTP
// or Agent Tunnel.
type hostWebSocket struct {
	Auth        *auth.Service
	Connections *hostconnection.Manager
	Direct      http.Handler
	Agent       http.Handler
	Purpose     string
}

func (h *hostWebSocket) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	if h == nil || h.Auth == nil || h.Connections == nil || h.Direct == nil || h.Agent == nil {
		http.Error(writer, "host connection is unavailable", http.StatusServiceUnavailable)
		return
	}
	cookie, err := request.Cookie(sessionCookie)
	if err != nil {
		http.Error(writer, "authentication is required", http.StatusUnauthorized)
		return
	}
	user, err := h.Auth.CurrentUser(request.Context(), cookie.Value)
	if err != nil {
		http.Error(writer, "authentication is required", http.StatusUnauthorized)
		return
	}
	hostID := strings.TrimSpace(request.URL.Query().Get("hostId"))
	selected, err := h.Connections.Select(request.Context(), hosts.User{ID: user.ID, Role: user.Role}, hostID)
	if err != nil {
		status := http.StatusConflict
		if errors.Is(err, hosts.ErrDenied) {
			status = http.StatusForbidden
		}
		http.Error(writer, "host connection is unavailable", status)
		return
	}
	if selected.Transport == hostconnection.TransportDirectSSH {
		h.Direct.ServeHTTP(writer, request)
		return
	}
	clone := request.Clone(request.Context())
	copyURL := *request.URL
	query := url.Values{}
	for key, values := range request.URL.Query() {
		query[key] = append([]string(nil), values...)
	}
	query.Set("purpose", h.Purpose)
	copyURL.RawQuery = query.Encode()
	clone.URL = &copyURL
	h.Agent.ServeHTTP(writer, clone)
}
