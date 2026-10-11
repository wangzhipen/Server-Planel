//go:build !linux && !windows

package software

import "fmt"

func artifactAvailableBytes(path string) (int64, error) {
	return 0, fmt.Errorf("artifact filesystem capacity check is unavailable on this platform")
}
