//go:build !windows

package rfbserver

import "errors"

// NewScreen is only implemented for Windows; Linux hosts keep using a real
// VNC server (x11vnc, TigerVNC) on 5900/5901.
func NewScreen() (Screen, error) {
	return nil, errors.New("built-in screen capture is only available on Windows")
}
