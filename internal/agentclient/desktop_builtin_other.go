//go:build !windows

package agentclient

import (
	"context"
	"errors"
	"net"
)

const builtinDesktopPort = 5901

func builtinDesktopAvailable() (bool, string) {
	return false, "built-in screen sharing is only available on Windows"
}

func dialBuiltinDesktop(context.Context) (net.Conn, error) {
	return nil, errors.New("built-in screen sharing is only available on Windows")
}

// RunDesktopHelper exists so the Agent CLI builds on every platform.
func RunDesktopHelper([]string) error {
	return errors.New("desktop-helper is only available on Windows")
}

func nativeClipboardFiles(context.Context, string, []string) ([]string, error) {
	return nil, errors.New("file clipboard is only available on Windows")
}
