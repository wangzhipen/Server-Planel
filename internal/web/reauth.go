package web

import (
	"context"
	"net/http"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/apitoken"
	v8server "github.com/dapenginfo/server-panel-v4/internal/server"
)

// reauthRequired lists the actions a browser session may only take within
// auth.ReauthWindow of signing in or confirming its owner: new API and MCP
// tokens, replacing the two-factor secret or its recovery codes, member
// management, the security policy, panel backups (they hold every secret),
// the account email and the system mail channel (where reset links go)
// and deleting hosts.
func reauthRequired(path, method string) bool {
	if method == http.MethodGet || method == http.MethodHead || method == http.MethodOptions {
		return false
	}
	switch {
	case path == "/api/v8/account/api-tokens" && method == http.MethodPost,
		path == "/api/v8/account/mfa/setup" && method == http.MethodPost,
		// A passkey is a way to sign in: adding or removing one needs the owner.
		path == "/api/v8/account/passkeys/register" && method == http.MethodPost,
		method == http.MethodDelete && strings.HasPrefix(path, "/api/v8/account/passkeys/"),
		// A new set of recovery codes is a way past two-factor.
		path == "/api/v8/account/mfa/recovery-codes" && method == http.MethodPost,
		path == "/api/v8/mcp/tokens" && method == http.MethodPost,
		path == "/api/v8/settings/security" && method == http.MethodPut,
		// A changed address or mail server would receive reset links.
		path == "/api/v8/account/email" && method == http.MethodPost,
		path == "/api/v8/settings/mail" && method == http.MethodPut,
		path == "/api/v8/settings/panel-backups/download" && method == http.MethodPost,
		// Letting the panel fix hosts by itself (trust ladder).
		path == "/api/v8/ai/remedy/ladder" && method == http.MethodPost,
		path == "/api/v8/users" || strings.HasPrefix(path, "/api/v8/users/"):
		return true
	}
	if method == http.MethodDelete && strings.HasPrefix(path, "/api/v8/hosts/") {
		rest := strings.Trim(strings.TrimPrefix(path, "/api/v8/hosts/"), "/")
		return rest != "" && !strings.Contains(rest, "/")
	}
	return false
}

// withReauth adds the identity check to route authorization. Personal API
// tokens are exempt: they cannot answer a prompt and are themselves a
// credential the owner made. The assistant acting for a user is not: it
// is told to have the user do the action on its page.
func (s *Server) withReauth(authorize v8server.PermissionChecker) v8server.PermissionChecker {
	return func(ctx context.Context, principal v8server.Principal, request *http.Request) error {
		if err := authorize(ctx, principal, request); err != nil {
			return err
		}
		if !reauthRequired(request.URL.Path, request.Method) {
			return nil
		}
		if _, ai := aiCaller(request); ai {
			// A restore drill removes the machine it made itself; nothing
			// else in-process may delete a host without its owner.
			if callerVia(request) == drillCaller && request.Method == http.MethodDelete && drillHosts.has(strings.Trim(strings.TrimPrefix(request.URL.Path, "/api/v8/hosts/"), "/")) {
				return nil
			}
			return v8server.ErrReauthRequired
		}
		if strings.HasPrefix(strings.TrimSpace(strings.TrimPrefix(request.Header.Get("Authorization"), "Bearer ")), apitoken.Prefix) {
			return nil
		}
		cookie, err := request.Cookie(sessionCookie)
		if err != nil || s.services.Auth == nil || !s.services.Auth.RecentlyVerified(cookie.Value) {
			return v8server.ErrReauthRequired
		}
		return nil
	}
}
