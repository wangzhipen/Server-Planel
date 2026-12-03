package web

import (
	"context"
	"net/http"
	"strings"

	v8server "github.com/dapenginfo/server-panel-v4/internal/server"
)

// reauthRequired lists the actions a browser session may only take within
// auth.ReauthWindow of signing in or confirming its owner: new API and MCP
// tokens, replacing the two-factor secret or its recovery codes, member
// management, the security policy and single sign-on, panel backups (they hold every secret),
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
		// Single sign-on decides who gets in; its test signs a person in.
		path == "/api/v8/settings/sso" && method == http.MethodPut,
		path == "/api/v8/settings/sso/test" && method == http.MethodPost,
		path == "/api/v8/settings/import" && method == http.MethodPost,
		// A changed address or mail server would receive reset links.
		path == "/api/v8/account/email" && method == http.MethodPost,
		path == "/api/v8/settings/mail" && method == http.MethodPut,
		path == "/api/v8/settings/panel-backups/download" && method == http.MethodPost,
		// Lets a computer fetch a backup every day without asking again.
		path == "/api/v8/settings/panel-backups/copies/enroll" && method == http.MethodPost,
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
			if drillDeletesItsMachine(request) {
				return nil
			}
			return v8server.ErrReauthRequired
		}
		if principal.AuthMethod == "apitoken" {
			// API tokens must not weaken security policy, steal panel backup
			// archives with secrets, or alter account MFA/passkeys/mail.
			switch {
			case request.URL.Path == "/api/v8/settings/security",
				strings.HasPrefix(request.URL.Path, "/api/v8/settings/sso"),
				request.URL.Path == "/api/v8/settings/mail",
				request.URL.Path == "/api/v8/settings/panel-backups/download",
				request.URL.Path == "/api/v8/settings/panel-backups/copies/enroll",
				request.URL.Path == "/api/v8/account/email",
				request.URL.Path == "/api/v8/mcp/tokens",
				strings.HasPrefix(request.URL.Path, "/api/v8/account/mfa/"),
				strings.HasPrefix(request.URL.Path, "/api/v8/account/passkeys/"):
				return v8server.ErrReauthRequired
			}
			return nil
		}
		cookie, err := request.Cookie(sessionCookie)
		if err != nil || s.services.Auth == nil || !s.services.Auth.RecentlyVerified(cookie.Value) {
			return v8server.ErrReauthRequired
		}
		return nil
	}
}
