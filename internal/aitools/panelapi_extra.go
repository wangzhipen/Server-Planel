package aitools

import "strings"

// allowedRoute reopens routes of the excluded modules and paths that the AI
// may drive: panel users (roles, enabling, host grants, sessions), host
// groups and tags, and the panel security policy. Routes that carry a
// password, an MFA secret, a token or a stored credential (creating a user
// sets its password) stay out; every change still needs the administrator's
// confirmation and the gateway still checks the caller's role.
func allowedRoute(name string) bool {
	switch name {
	case "settings.heartbeat", "settings.heartbeat.update":
		return true
	case "users.create", "users.password", "users.mfa.reset", "users.batch", "users.invites.create":
		return false
	}
	for _, prefix := range []string{"users.", "hostgroups.", "hosttags.", "hostmeta.", "settings.security"} {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}

// routeModule files reopened routes under a module named for what they do.
func routeModule(name, module string) string {
	switch {
	case strings.HasPrefix(name, "users."):
		return "users"
	case strings.HasPrefix(name, "hostgroups."), strings.HasPrefix(name, "hosttags."), strings.HasPrefix(name, "hostmeta."):
		return "hostgroups"
	case strings.HasPrefix(name, "settings."):
		return "settings"
	}
	return module
}
