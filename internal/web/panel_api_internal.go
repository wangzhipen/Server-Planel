package web

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
	v8server "github.com/dapenginfo/server-panel-v4/internal/server"
)

// aiCallerKey marks a request the panel makes to itself for the AI's
// panel_api tools. Only in-process code can put a value in a request
// context, so a remote client can never present one.
type aiCallerKey struct{}

type inProcessCaller struct {
	principal v8server.Principal
	via       string // who drives the call: "AI", "blueprint <run>"
}

func aiCaller(request *http.Request) (v8server.Principal, bool) {
	caller, ok := request.Context().Value(aiCallerKey{}).(inProcessCaller)
	return caller.principal, ok && caller.principal.ID != ""
}

// callerVia names what made an in-process call, for the audit row.
func callerVia(request *http.Request) string {
	caller, _ := request.Context().Value(aiCallerKey{}).(inProcessCaller)
	return caller.via
}

// CallAPIAs runs one /api/v8 request for a user through the whole gateway:
// route permissions, host authorization, read-only accounts, rate limits and
// the audit log treat it exactly like the same request from the browser.
func (s *Server) CallAPIAs(ctx context.Context, userID, method, path string, query url.Values, body []byte) (int, []byte, error) {
	return s.CallAPIVia(ctx, "AI", userID, method, path, query, body)
}

// CallAPIVia is CallAPIAs for another in-process driver (a blueprint run);
// the audit row names it. Like the AI it cannot pass an identity check.
func (s *Server) CallAPIVia(ctx context.Context, via, userID, method, path string, query url.Values, body []byte) (int, []byte, error) {
	if s.services.Auth == nil {
		return 0, nil, errors.New("authentication is unavailable")
	}
	if !strings.HasPrefix(path, "/api/v8/") {
		return 0, nil, errors.New("only /api/v8 routes can be called")
	}
	// Whose a change was is the person's own answer (design C): the AI
	// may not give it for them.
	if strings.EqualFold(method, http.MethodPost) && strings.HasPrefix(path, "/api/v8/hosts/") && strings.Contains(path, "/asset-changes/") && strings.HasSuffix(path, "/ack") {
		return http.StatusForbidden, []byte(`{"success":false,"message":"只有本人能确认这条改动是谁做的"}`), nil
	}
	// The account is read again on every call, so a disabled user or a
	// demoted administrator loses the AI's access at once.
	user, err := s.services.Auth.User(ctx, userID)
	if err != nil {
		return 0, nil, errors.New("this account can no longer use the panel")
	}
	principal := v8server.Principal{ID: user.ID, Username: user.Username, Role: user.Role}
	if user.MustChangePassword {
		principal.Restricted = "password"
	} else if user.MFASetupRequired {
		principal.Restricted = "mfa"
	}
	// A read-only MCP token reads the clusters as sp:readonly, like the
	// dedicated K8s tools, whatever the user's panel role.
	if scope, ok := ai.K8sScopeFrom(ctx); ok && scope.ReadOnly && strings.HasPrefix(path, "/api/v8/k8s/") {
		principal.Role = "readonly"
	}
	target := path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	request, err := http.NewRequestWithContext(context.WithValue(ctx, aiCallerKey{}, inProcessCaller{principal: principal, via: via}), method, target, bytes.NewReader(body))
	if err != nil {
		return 0, nil, err
	}
	request.RemoteAddr = "127.0.0.1:0"
	request.Header.Set("Accept", "application/json")
	if len(body) > 0 {
		request.Header.Set("Content-Type", "application/json")
	}
	response := &bufferedResponse{header: http.Header{}, status: http.StatusOK}
	s.ServeHTTP(response, request)
	return response.status, response.body.Bytes(), nil
}

// bufferedResponse collects an in-process response, keeping at most 4 MB.
type bufferedResponse struct {
	header http.Header
	body   bytes.Buffer
	status int
	wrote  bool
}

func (b *bufferedResponse) Header() http.Header { return b.header }

func (b *bufferedResponse) WriteHeader(status int) {
	if !b.wrote {
		b.status, b.wrote = status, true
	}
}

func (b *bufferedResponse) Write(data []byte) (int, error) {
	b.wrote = true
	if room := 4<<20 - b.body.Len(); room > 0 {
		if len(data) > room {
			b.body.Write(data[:room])
		} else {
			b.body.Write(data)
		}
	}
	return len(data), nil
}

func (b *bufferedResponse) Flush() {}
