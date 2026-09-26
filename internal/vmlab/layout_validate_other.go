//go:build !linux

package vmlab

import "fmt"

func validateLinuxDataLayout(string) error {
	return fmt.Errorf("Linux VM data ownership validation is unavailable on this platform")
}
