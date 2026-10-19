package hostexec

// WindowsConsoleSession exposes the Windows typing and parsing to tests that
// drive a real Agent console (agentclient's ConPTY terminal) the same way
// runAgent does.
type WindowsConsoleSession struct {
	marker string
	typer  *windowsTyper
}

func NewWindowsConsoleSession(command string) *WindowsConsoleSession {
	marker := newMarker()
	return &WindowsConsoleSession{marker: marker, typer: &windowsTyper{command: command, marker: marker}}
}

// Next returns what to type given everything the console printed so far, or
// "" while waiting for the next prompt.
func (s *WindowsConsoleSession) Next(raw string) string {
	text, _ := s.typer.next(raw, false)
	return text
}

func (s *WindowsConsoleSession) Parse(raw string) (output string, exitCode int, done bool) {
	return parse(stripPrompt(stripTerminalControl(raw), s.marker), s.marker)
}
