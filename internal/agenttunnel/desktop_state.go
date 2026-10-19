package agenttunnel

// A real protocol payload has reached the browser. An open acknowledgement
// alone is not proof of a working remote desktop stream.
func activateDesktopStream(desktop any, userID, sessionID string) {
	if sessionID == "" {
		return
	}
	if active, ok := desktop.(interface{ Activate(string, string) }); ok {
		active.Activate(userID, sessionID)
	}
}
